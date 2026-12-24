package ctrl_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	routes "github.com/mickael-kerjean/filestash/server"
	"github.com/mickael-kerjean/filestash/server/common"
	"github.com/mickael-kerjean/filestash/server/model"
	"github.com/mickael-kerjean/filestash/server/plugin/plg_search_sqlitefts"
)

// localBackend serves a directory on disk and records every folder it lists,
// applying no session directory of its own, like most storage backends.
type localBackend struct {
	root   string
	mu     sync.Mutex
	listed []string
}

func (b *localBackend) Init(map[string]string, *common.App) (common.IBackend, error) {
	return b, nil
}

func (b *localBackend) LoginForm() common.Form {
	return common.Form{Elmnts: []common.FormElement{{Name: "type", Type: "hidden", Value: "local"}}}
}

func (b *localBackend) Ls(path string) ([]os.FileInfo, error) {
	b.mu.Lock()
	b.listed = append(b.listed, path)
	b.mu.Unlock()
	f, err := os.Open(b.hostPath(path))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return f.Readdir(-1)
}

func (b *localBackend) Cat(path string) (io.ReadCloser, error) {
	return os.Open(b.hostPath(path))
}

func (b *localBackend) Mkdir(string) error           { return os.ErrPermission }
func (b *localBackend) Rm(string) error              { return os.ErrPermission }
func (b *localBackend) Mv(string, string) error      { return os.ErrPermission }
func (b *localBackend) Save(string, io.Reader) error { return os.ErrPermission }
func (b *localBackend) Touch(string) error           { return os.ErrPermission }

func (b *localBackend) hostPath(path string) string {
	return filepath.Join(b.root, filepath.FromSlash(filepath.Clean("/"+path)))
}

func (b *localBackend) listedSince(n int) []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string{}, b.listed[n:]...)
}

func TestMain(m *testing.M) {
	root, err := os.MkdirTemp("", "filestash-ctrl-")
	if err != nil {
		panic(err)
	}
	for _, dir := range []string{"config", "db", "search", "log", "cache"} {
		if err = os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			panic(err)
		}
	}
	common.CONFIG_PATH = filepath.Join(root, "config") + "/"
	common.DB_PATH = filepath.Join(root, "db") + "/"
	common.FTS_PATH = filepath.Join(root, "search") + "/"
	common.LOG_PATH = filepath.Join(root, "log") + "/"
	common.TMP_PATH = filepath.Join(root, "cache") + "/"
	common.InitLogger()
	common.InitConfig()
	common.Config.Conn = append(common.Config.Conn, map[string]interface{}{"type": "local", "label": "Local"})
	common.MimeTypes["txt"] = "text/plain"
	for _, fn := range common.Hooks.Get.Onload() {
		fn()
	}
	code := m.Run()
	os.RemoveAll(root)
	os.Exit(code)
}

func TestFileSearchStaysInSessionDirectory(t *testing.T) {
	plg_search_sqlitefts.SProc.Reset()
	backend := &localBackend{root: t.TempDir()}
	common.Backend.Register("local", backend)
	for name, content := range map[string]string{
		"shared/notes/public-note.txt":  "note",
		"shared-archive/ledger-old.txt": "ledger archive",
		"private/ledger.txt":            "ledger zephyr",
		"root-marker.txt":               "marker",
	} {
		host := filepath.Join(backend.root, name)
		if err := os.MkdirAll(filepath.Dir(host), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(host, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	account := map[string]string{"type": "local", "username": "storage-account", "timestamp": time.Now().UTC().Format(time.RFC3339)}
	session := func(path string) string {
		s := map[string]string{"path": path}
		for k, v := range account {
			s[k] = v
		}
		raw, _ := json.Marshal(s)
		token, err := common.EncryptString(common.SECRET_KEY_DERIVATE_FOR_USER, string(raw))
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	ownerToken := session("/")
	for id, path := range map[string]string{"sharedfolder": "/shared/", "sharedfile": "/shared/notes/public-note.txt"} {
		if err := model.ShareUpsert(&common.Share{
			Id: id, Auth: ownerToken, Backend: common.GenerateID(account), Path: path, CanRead: true,
		}); err != nil {
			t.Fatal(err)
		}
	}

	router := routes.Build(common.App{})
	search := func(url, token string) []common.File {
		req := httptest.NewRequest(http.MethodGet, url, nil)
		req.Header.Set("X-Requested-With", "XmlHttpRequest")
		if token != "" {
			req.AddCookie(&http.Cookie{Name: common.COOKIE_NAME_AUTH, Value: token})
		}
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		var body struct {
			Results []common.File `json:"results"`
		}
		json.Unmarshal(res.Body.Bytes(), &body)
		return body.Results
	}
	names := func(files []common.File) []string {
		out := []string{}
		for _, f := range files {
			out = append(out, f.Name())
		}
		return out
	}
	indexer := func() *plg_search_sqlitefts.SearchIndexer {
		idx := plg_search_sqlitefts.SProc.Peek()
		if idx == nil {
			t.Fatal("search did not create an indexer")
		}
		return idx
	}
	// crawl lists the folders searches queued, without the maintenance phase
	// that revisits everything the owner already indexed
	crawl := func() {
		idx := indexer()
		tx, err := idx.DB.Begin()
		if err != nil {
			t.Fatal(err)
		}
		for idx.FoldersUnknown.Len() > 0 {
			idx.Discover(tx)
		}
		if err = tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}

	search("/api/files/search?path=/&q=ledger", ownerToken)
	indexer().Execute()
	indexer().Execute()
	if got := names(search("/api/files/search?path=/&q=zephyr", ownerToken)); len(got) != 1 || got[0] != "ledger.txt" {
		t.Fatalf("owner search over the whole storage returned %v", got)
	}

	folderToken := session("/shared/")
	if got := names(search("/api/files/search?path=/notes/&q=public&share=sharedfolder", "")); len(got) != 1 || got[0] != "public-note.txt" {
		t.Fatalf("search inside the shared folder returned %v", got)
	}
	if got := names(search("/api/files/search?path=/&q=public", folderToken)); len(got) != 1 || got[0] != "public-note.txt" {
		t.Fatalf("search inside the session folder returned %v", got)
	}

	crawl()
	listedBefore := len(backend.listedSince(0))
	for i := 0; i < 2; i++ {
		for _, tc := range []struct{ url, token string }{
			{"/api/files/search?q=ledger&share=sharedfolder", ""},
			{"/api/files/search?q=zephyr&share=sharedfolder", ""},
			{"/api/files/search?q=marker&share=sharedfolder", ""},
			{"/api/files/search?path=.&q=ledger&share=sharedfolder", ""},
			{"/api/files/search?path=../&q=ledger&share=sharedfolder", ""},
			{"/api/files/search?path=../private/&q=ledger&share=sharedfolder", ""},
			{"/api/files/search?path=/../shared-archive/&q=ledger&share=sharedfolder", ""},
			{"/api/files/search?path=/&q=ledger&share=sharedfolder", ""},
			{"/api/files/search?q=ledger&share=sharedfile", ""},
			{"/api/files/search?path=/shared/notes/public-note.txt&q=ledger&share=sharedfile", ""},
			{"/api/files/search?path=public-note.txt&q=ledger&share=sharedfile", ""},
			{"/api/files/search?q=ledger", folderToken},
			{"/api/files/search?path=..&q=ledger", folderToken},
			{"/api/files/search?path=/&q=ledger", folderToken},
		} {
			if got := search(tc.url, tc.token); len(got) != 0 {
				t.Errorf("GET %s returned files outside the shared folder: %v", tc.url, names(got))
			}
		}
		crawl()
	}
	for _, path := range backend.listedSince(listedBefore) {
		if strings.HasPrefix(path, "/shared/") == false {
			t.Errorf("search queued a crawl of %q outside the shared folder", path)
		}
	}
}
