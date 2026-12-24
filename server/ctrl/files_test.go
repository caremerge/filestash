package ctrl

import (
	"archive/zip"
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	. "github.com/mickael-kerjean/filestash/server/common"
	"github.com/mickael-kerjean/filestash/server/plugin/plg_backend_local"
)

func TestMain(m *testing.M) {
	Config = NewConfiguration()
	os.Exit(m.Run())
}

// newLocalApp mirrors the session a user or a directory share gets: the
// session path always ends with a slash.
func newLocalApp(root, name string, asShare bool) *App {
	sessionPath := filepath.Join(root, name) + "/"
	app := &App{
		Backend: plg_backend_local.Local{},
		Session: map[string]string{"path": sessionPath},
		Context: context.Background(),
	}
	if asShare {
		app.Share = Share{
			Id:        "share",
			Path:      sessionPath,
			CanRead:   true,
			CanWrite:  true,
			CanUpload: true,
		}
	}
	return app
}

func writeZip(t *testing.T, path string, entries map[string]string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for name, body := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func extract(app *App, archive string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/files/unzip?path="+url.QueryEscape(archive), nil)
	rec := httptest.NewRecorder()
	FileExtract(app, rec, req)
	return rec
}

func listTree(t *testing.T, root string) map[string]string {
	t.Helper()
	tree := map[string]string{}
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			tree[path] = "<dir>"
			return nil
		}
		b, err := os.ReadFile(path)
		tree[path] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

func TestFileExtractInsideArchiveDirectory(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "alice", "inbox"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeZip(t, filepath.Join(root, "alice", "inbox", "docs.zip"), map[string]string{
		"notes/hello.txt":         "hello",
		"notes/drafts/../todo.md": "todo",
	})

	rec := extract(newLocalApp(root, "alice", false), "inbox/docs.zip")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
	}
	for path, want := range map[string]string{
		filepath.Join(root, "alice", "inbox", "notes", "hello.txt"): "hello",
		filepath.Join(root, "alice", "inbox", "notes", "todo.md"):   "todo",
	} {
		got, err := os.ReadFile(path)
		if err != nil || string(got) != want {
			t.Fatalf("%s = %q, %v; want %q", path, got, err, want)
		}
	}
}

func TestFileExtractStaysInsideArchiveDirectory(t *testing.T) {
	entries := []string{
		"../alice_backup/report.txt",
		"notes/../../alice_backup/report.txt",
		"../alice_backup/nested/../../other/report.txt",
		"../../alice_backup/report.txt",
		"../inbox_old/report.txt",
		"/../alice_backup/report.txt",
	}
	for _, asShare := range []bool{false, true} {
		for _, entry := range entries {
			name := "session/" + entry
			if asShare {
				name = "share/" + entry
			}
			t.Run(name, func(t *testing.T) {
				root := t.TempDir()
				for _, dir := range []string{"alice/inbox", "alice/inbox_old", "alice_backup"} {
					if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
						t.Fatal(err)
					}
				}
				for _, file := range []string{"alice_backup/report.txt", "alice/inbox_old/report.txt"} {
					if err := os.WriteFile(filepath.Join(root, file), []byte("original"), 0o644); err != nil {
						t.Fatal(err)
					}
				}
				writeZip(t, filepath.Join(root, "alice", "inbox", "archive.zip"), map[string]string{
					entry: "replaced",
				})
				before := listTree(t, root)

				extract(newLocalApp(root, "alice", asShare), "inbox/archive.zip")

				archiveDir := filepath.Join(root, "alice", "inbox")
				after := listTree(t, root)
				for path, content := range after {
					if strings.HasPrefix(path, archiveDir+string(filepath.Separator)) {
						continue
					}
					if prev, ok := before[path]; !ok || prev != content {
						t.Errorf("extract changed %s to %q", path, content)
					}
				}
			})
		}
	}
}

func TestIsPathInside(t *testing.T) {
	for _, tc := range []struct {
		path, dir string
		want      bool
	}{
		{"/home/alice", "/home/alice/", true},
		{"/home/alice/notes/a.txt", "/home/alice", true},
		{"/home/alice/notes/a.txt", "/home/alice/", true},
		{"/home/alice_backup/a.txt", "/home/alice", false},
		{"/home/alice_backup/a.txt", "/home/alice/", false},
		{"/home", "/home/alice/", false},
		{"/etc/passwd", "/", true},
		{"/etc/passwd", "/home/", false},
		{"..hidden/a.txt", ".", true},
		{"/home/alice/a.txt", "", false},
	} {
		if got := isPathInside(tc.path, tc.dir); got != tc.want {
			t.Errorf("isPathInside(%q, %q) = %v, want %v", tc.path, tc.dir, got, tc.want)
		}
	}
}
