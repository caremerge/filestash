package ctrl_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	routes "github.com/mickael-kerjean/filestash/server"
	. "github.com/mickael-kerjean/filestash/server/common"
	"github.com/mickael-kerjean/filestash/server/ctrl"
)

type memoryBackend struct{}

var memoryFiles = map[string][]byte{}

func (memoryBackend) Init(map[string]string, *App) (IBackend, error) { return memoryBackend{}, nil }
func (memoryBackend) Ls(string) ([]os.FileInfo, error)               { return nil, nil }
func (memoryBackend) Cat(path string) (io.ReadCloser, error) {
	b, ok := memoryFiles[path]
	if !ok {
		return nil, ErrNotFound
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}
func (memoryBackend) Mkdir(string) error      { return nil }
func (memoryBackend) Rm(string) error         { return nil }
func (memoryBackend) Mv(string, string) error { return nil }
func (memoryBackend) Save(path string, r io.Reader) error {
	b, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	memoryFiles[path] = b
	return nil
}
func (memoryBackend) Touch(string) error { return nil }
func (memoryBackend) LoginForm() Form    { return Form{} }

const serverFileContent = "SERVER_ONLY_CONTENT"

var exportSetup sync.Once

func setupOrgExport(t *testing.T) (http.Handler, []*http.Cookie, string) {
	t.Helper()
	if _, err := exec.LookPath("emacs"); err != nil {
		t.Skip("emacs is required for org export")
	}
	exportSetup.Do(func() {
		Log.Enable(false)
		MimeTypes["org"] = "text/org"
		_, here, _, _ := runtime.Caller(0)
		el, err := os.ReadFile(filepath.Join(filepath.Dir(here), "..", "..", "config", "emacs.el"))
		if err != nil {
			t.Fatal(err)
		}
		ctrl.EmacsElConfig = string(el)
		os.Remove(GetAbsolutePath(CONFIG_PATH + "emacs.el"))
		InitConfig()
		Backend.Register("memory", memoryBackend{})
		Config.Conn = append(Config.Conn, map[string]interface{}{
			"type":  "memory",
			"label": "Memory",
		})
	})
	memoryFiles = map[string][]byte{}

	serverFile := GetAbsolutePath(CONFIG_PATH, "server_only.txt")
	if err := os.MkdirAll(filepath.Dir(serverFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(serverFile, []byte(serverFileContent+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(serverFile) })

	router := routes.Build(App{})
	return router, login(t, router), serverFile
}

func TestFileExportOrgToPDFIsNotAvailable(t *testing.T) {
	router, session, serverFile := setupOrgExport(t)
	saveFile(t, router, session, "/notes.org",
		"#+TITLE: notes\n\n#+BEGIN_EXPORT latex\n\\lstinputlisting{"+serverFile+"}\n#+END_EXPORT\n")

	for _, url := range []string{
		"/api/export/private/application/pdf/notes.org",
		"/api/export/private/application/pdf/notes.org?mode=beamer",
	} {
		rec := export(router, session, url)
		if rec.Code != http.StatusNotImplemented {
			t.Errorf("%s: status %d, want %d", url, rec.Code, http.StatusNotImplemented)
		}
		if strings.Contains(rec.Body.String(), serverFileContent) {
			t.Errorf("%s: response contains a server file", url)
		}
	}
}

func TestFileExportOrgDoesNotEvaluateDocumentCode(t *testing.T) {
	router, session, serverFile := setupOrgExport(t)
	sideEffect := filepath.Join(t.TempDir(), "created")

	docs := map[string]string{
		"eval macro":                 "#+MACRO: content (eval (with-temp-buffer (insert-file-contents \"" + serverFile + "\") (buffer-string)))\n{{{content}}}\n",
		"eval macro uppercase":       "#+MACRO: content (EVAL (with-temp-buffer (insert-file-contents \"" + serverFile + "\") (buffer-string)))\n{{{content}}}\n",
		"link abbreviation function": "#+LINK: run %(shell-command-to-string)\n[[run:touch " + sideEffect + "; echo https://example.com/$(cat " + serverFile + ")]]\n",
	}
	for name, doc := range docs {
		saveFile(t, router, session, "/notes.org", "#+TITLE: notes\n\n"+doc)
		for _, mime := range []string{"text/html", "text/plain", "text/markdown", "text/x-latex"} {
			rec := export(router, session, "/api/export/private/"+mime+"/notes.org")
			if strings.Contains(rec.Body.String(), serverFileContent) {
				t.Errorf("%s exported as %s contains a server file", name, mime)
			}
		}
	}
	if _, err := os.Stat(sideEffect); err == nil {
		t.Error("org export ran a shell command from the document")
	}
}

func TestFileExportOrgToHTML(t *testing.T) {
	router, session, _ := setupOrgExport(t)
	saveFile(t, router, session, "/notes.org", "#+TITLE: notes\n#+MACRO: greet Hello $1\n\n* Section\n{{{greet(world)}}}\n")

	rec := export(router, session, "/api/export/private/text/html/notes.org")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "Hello world") {
		t.Error("html export did not expand a plain macro")
	}
}

func login(t *testing.T, router http.Handler) []*http.Cookie {
	t.Helper()
	body, err := json.Marshal(map[string]string{"type": "memory", "path": "/"})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/session", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Requested-With", "XmlHttpRequest")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("session status %d", rec.Code)
	}
	cookies := rec.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatal("session did not issue a cookie")
	}
	return cookies
}

func saveFile(t *testing.T, router http.Handler, cookies []*http.Cookie, path, content string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/files/cat?path="+path, strings.NewReader(content))
	req.Header.Set("X-Requested-With", "XmlHttpRequest")
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("save status %d", rec.Code)
	}
}

func export(router http.Handler, cookies []*http.Cookie, url string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, url, nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}
