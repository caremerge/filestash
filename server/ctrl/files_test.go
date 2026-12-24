package ctrl_test

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mickael-kerjean/filestash/server"
	. "github.com/mickael-kerjean/filestash/server/common"
	"github.com/mickael-kerjean/filestash/server/ctrl"
	"github.com/mickael-kerjean/filestash/server/model"
	"github.com/mickael-kerjean/filestash/server/plugin/plg_backend_local"
)

const testSecretKey = "test-secret-0000"

func TestMain(m *testing.M) {
	Config = NewConfiguration()
	Config.Get("general.secret_key").Debug().Value = testSecretKey
	if el := Config.Get("log.enable").Debug(); el != nil {
		el.Value = false
	}
	InitSecretDerivate(testSecretKey)
	Config.Conn = []map[string]interface{}{
		{"type": "local", "label": "local"},
	}
	os.Exit(m.Run())
}

func TestFileExtractUploadOnlyShareCannotReplaceFiles(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "keep.txt"), "original")
	writeFile(t, filepath.Join(root, "nested", "keep.txt"), "original")
	share := Share{Id: "extract-upload-only", Path: root + "/", CanRead: true, CanUpload: true}
	router := shareRouter(t, share, root)

	res := shareRequest(router, "/api/files/cat", share.Id, "keep.txt", strings.NewReader("replaced"))
	if res.Code == http.StatusOK {
		t.Fatalf("save over an existing file succeeded: %s", res.Body.String())
	}
	res = shareRequest(router, "/api/files/cat", share.Id, "archive.zip", zipArchive(t, map[string]string{
		"keep.txt":        "replaced",
		"nested/keep.txt": "replaced",
		"fresh.txt":       "replaced",
	}))
	if res.Code != http.StatusOK {
		t.Fatalf("upload of a new archive failed: %d %s", res.Code, res.Body.String())
	}

	res = shareRequest(router, "/api/files/unzip", share.Id, "archive.zip", nil)
	if res.Code == http.StatusOK {
		t.Errorf("unzip succeeded on an upload-only share: %s", res.Body.String())
	}
	assertContent(t, filepath.Join(root, "keep.txt"), "original")
	assertContent(t, filepath.Join(root, "nested", "keep.txt"), "original")
	assertMissing(t, filepath.Join(root, "fresh.txt"))
}

func TestFileExtractReadOnlyShareCannotWrite(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "keep.txt"), "original")
	writeArchive(t, filepath.Join(root, "archive.zip"), map[string]string{
		"keep.txt":  "replaced",
		"fresh.txt": "replaced",
	})
	share := Share{Id: "extract-read-only", Path: root + "/", CanRead: true}
	router := shareRouter(t, share, root)

	res := shareRequest(router, "/api/files/unzip", share.Id, "archive.zip", nil)
	if res.Code == http.StatusOK {
		t.Errorf("unzip succeeded on a read-only share: %s", res.Body.String())
	}
	assertContent(t, filepath.Join(root, "keep.txt"), "original")
	assertMissing(t, filepath.Join(root, "fresh.txt"))
}

func TestFileExtractEditableShareReplacesFiles(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "keep.txt"), "original")
	writeArchive(t, filepath.Join(root, "archive.zip"), map[string]string{
		"keep.txt":        "replaced",
		"nested/deep.txt": "created",
	})
	share := Share{Id: "extract-editor", Path: root + "/", CanRead: true, CanWrite: true, CanUpload: true}
	router := shareRouter(t, share, root)

	res := shareRequest(router, "/api/files/unzip", share.Id, "archive.zip", nil)
	if res.Code != http.StatusOK {
		t.Fatalf("unzip failed: %d %s", res.Code, res.Body.String())
	}
	assertContent(t, filepath.Join(root, "keep.txt"), "replaced")
	assertContent(t, filepath.Join(root, "nested", "deep.txt"), "created")
}

func TestFileExtractAuthorisesEveryOutputPath(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "keep.txt"), "original")
	writeArchive(t, filepath.Join(root, "archive.zip"), map[string]string{
		"a-first.txt": "created",
		"keep.txt":    "replaced",
	})
	ctx := extractContext(t, root, "extract-hook-save", filepath.Join(root, "keep.txt"))

	rec := extract(ctx, "archive.zip")
	if rec.Code == http.StatusOK {
		t.Errorf("unzip succeeded although an output path was refused: %s", rec.Body.String())
	}
	assertContent(t, filepath.Join(root, "keep.txt"), "original")
	assertMissing(t, filepath.Join(root, "a-first.txt"))
}

func TestFileExtractAuthorisesEveryOutputFolder(t *testing.T) {
	root := t.TempDir()
	writeArchive(t, filepath.Join(root, "archive.zip"), map[string]string{
		"locked/inner/file.txt": "created",
	})
	ctx := extractContext(t, root, "extract-hook-mkdir", filepath.Join(root, "locked"))

	rec := extract(ctx, "archive.zip")
	if rec.Code == http.StatusOK {
		t.Errorf("unzip succeeded although a folder was refused: %s", rec.Body.String())
	}
	assertMissing(t, filepath.Join(root, "locked"))
}

func TestFileExtractRejectsEntriesOutsideArchiveFolder(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "share")
	writeArchive(t, filepath.Join(root, "archive.zip"), map[string]string{
		"../share-sibling/file.txt": "escaped",
		"../file.txt":               "escaped",
	})
	ctx := extractContext(t, root, "extract-chroot", "")

	rec := extract(ctx, "archive.zip")
	if rec.Code == http.StatusOK {
		t.Errorf("unzip accepted entries outside the archive folder: %s", rec.Body.String())
	}
	assertMissing(t, filepath.Join(parent, "share-sibling"))
	assertMissing(t, filepath.Join(parent, "file.txt"))
}

// pathGuard refuses one path for a single share, letting tests check that
// extraction consults the authorisation hooks for each path it writes.
type pathGuard struct {
	shareID string
	denied  string
}

func (g pathGuard) check(ctx *App, path string) error {
	if g.denied == "" || ctx.Share.Id != g.shareID {
		return nil
	}
	if filepath.Clean(path) == filepath.Clean(g.denied) {
		return ErrNotAuthorized
	}
	return nil
}

func (g pathGuard) Ls(ctx *App, path string) error    { return g.check(ctx, path) }
func (g pathGuard) Cat(ctx *App, path string) error   { return g.check(ctx, path) }
func (g pathGuard) Mkdir(ctx *App, path string) error { return g.check(ctx, path) }
func (g pathGuard) Rm(ctx *App, path string) error    { return g.check(ctx, path) }
func (g pathGuard) Save(ctx *App, path string) error  { return g.check(ctx, path) }
func (g pathGuard) Touch(ctx *App, path string) error { return g.check(ctx, path) }
func (g pathGuard) Mv(ctx *App, from, to string) error {
	if err := g.check(ctx, from); err != nil {
		return err
	}
	return g.check(ctx, to)
}

func extractContext(t *testing.T, root, shareID, denied string) *App {
	t.Helper()
	Hooks.Register.AuthorisationMiddleware(pathGuard{shareID: shareID, denied: denied})
	return &App{
		Backend: &plg_backend_local.Local{},
		Session: map[string]string{"path": root + "/"},
		Share:   Share{Id: shareID, Path: root + "/", CanRead: true, CanWrite: true, CanUpload: true},
		Context: context.Background(),
	}
}

func extract(ctx *App, path string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/files/unzip?path="+url.QueryEscape(path), nil)
	rec := httptest.NewRecorder()
	ctrl.FileExtract(ctx, rec, req)
	return rec
}

func shareRouter(t *testing.T, share Share, root string) http.Handler {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "share.sql"))
	if err != nil {
		t.Fatalf("sqlite: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	for _, stmt := range []string{
		`CREATE TABLE Location(backend VARCHAR(16), path VARCHAR(512), CONSTRAINT pk_location PRIMARY KEY(backend, path))`,
		`CREATE TABLE Share(id VARCHAR(64) PRIMARY KEY, related_backend VARCHAR(16), related_path VARCHAR(512), params JSON, auth VARCHAR(4093) NOT NULL, FOREIGN KEY (related_backend, related_path) REFERENCES Location(backend, path) ON UPDATE CASCADE ON DELETE CASCADE)`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("schema: %v", err)
		}
	}
	model.DB = db

	// the local backend accepts the instance secret key as its admin password
	session, err := json.Marshal(map[string]string{"type": "local", "password": testSecretKey, "path": root + "/"})
	if err != nil {
		t.Fatalf("session: %v", err)
	}
	if share.Auth, err = EncryptString(SECRET_KEY_DERIVATE_FOR_USER, string(session)); err != nil {
		t.Fatalf("encrypt session: %v", err)
	}
	share.Backend = "local-test"
	if err := model.ShareUpsert(&share); err != nil {
		t.Fatalf("share upsert: %v", err)
	}
	return routes.Build(App{})
}

func shareRequest(router http.Handler, route, shareID, path string, body io.Reader) *httptest.ResponseRecorder {
	if body == nil {
		body = strings.NewReader("")
	}
	target := route + "?share=" + url.QueryEscape(shareID) + "&path=" + url.QueryEscape(path)
	req := httptest.NewRequest(http.MethodPost, target, body)
	req.Header.Set("X-Requested-With", "XmlHttpRequest")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func zipArchive(t *testing.T, files map[string]string) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip entry %s: %v", name, err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatalf("zip write %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return &buf
}

func writeArchive(t *testing.T, path string, files map[string]string) {
	t.Helper()
	writeFile(t, path, zipArchive(t, files).String())
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func assertContent(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if string(got) != want {
		t.Errorf("%s contains %q, want %q", path, got, want)
	}
}

func assertMissing(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); err == nil {
		t.Errorf("%s was created", path)
	}
}
