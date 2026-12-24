package middleware

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	. "github.com/mickael-kerjean/filestash/server/common"
)

func TestMain(m *testing.M) {
	root, err := os.MkdirTemp("", "filestash-middleware-")
	if err != nil {
		panic(err)
	}
	CONFIG_PATH = filepath.Join(root, "config") + string(filepath.Separator)
	os.MkdirAll(CONFIG_PATH, 0o755)
	Config = NewConfiguration()
	InitSecretDerivate("placeholder-secret-key-000000000")
	code := m.Run()
	os.RemoveAll(root)
	os.Exit(code)
}

func castSession() map[string]string {
	return map[string]string{
		"type":      "local",
		"path":      "/srv/",
		"timestamp": time.Now().Format(time.RFC3339),
	}
}

func userAuthorization(t *testing.T, session map[string]string) string {
	t.Helper()
	b, _ := json.Marshal(session)
	token, err := EncryptString(SECRET_KEY_DERIVATE_FOR_USER, string(b))
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func catRequest(method, endpoint, path string, query url.Values) *http.Request {
	if query == nil {
		query = url.Values{}
	}
	query.Set("path", path)
	return httptest.NewRequest(method, endpoint+"?"+query.Encode(), nil)
}

func extractSession(req *http.Request) (map[string]string, error) {
	ctx := &App{}
	ctx.Authorization = _extractAuthorization(req)
	return _extractSession(req, ctx)
}

func TestCastTokenReadsOnlyItsFile(t *testing.T) {
	Config.Get("features.protection.enable_chromecast").Set(true)
	session := castSession()
	token, err := NewCastToken(session, "/photo.jpg")
	if err != nil {
		t.Fatal(err)
	}

	t.Run("bound file", func(t *testing.T) {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			s, err := extractSession(catRequest(method, "/api/files/cat", "/photo.jpg", url.Values{"cast": {token}}))
			if err != nil {
				t.Fatalf("%s: %s", method, err)
			}
			if s["type"] != session["type"] || s["path"] != session["path"] {
				t.Fatalf("%s: unexpected session %+v", method, s)
			}
		}
	})

	rejected := map[string]*http.Request{
		"other file":     catRequest(http.MethodGet, "/api/files/cat", "/notes.txt", url.Values{"cast": {token}}),
		"traversal":      catRequest(http.MethodGet, "/api/files/cat", "/photo.jpg/../notes.txt", url.Values{"cast": {token}}),
		"other endpoint": catRequest(http.MethodGet, "/api/files/ls", "/photo.jpg", url.Values{"cast": {token}}),
		"write":          catRequest(http.MethodPost, "/api/files/cat", "/photo.jpg", url.Values{"cast": {token}}),
		"zip":            catRequest(http.MethodGet, "/api/files/zip", "/photo.jpg", url.Values{"cast": {token}}),
	}
	for name, req := range rejected {
		t.Run(name, func(t *testing.T) {
			if s, err := extractSession(req); err == nil || len(s) != 0 {
				t.Fatalf("expected the cast token to be refused, got session=%+v err=%v", s, err)
			}
		})
	}

	t.Run("not a session as bearer", func(t *testing.T) {
		req := catRequest(http.MethodGet, "/api/files/cat", "/notes.txt", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		if s, err := extractSession(req); err == nil || len(s) != 0 {
			t.Fatalf("expected the cast token to be refused, got session=%+v err=%v", s, err)
		}
	})

	t.Run("not a session as query authorization", func(t *testing.T) {
		req := catRequest(http.MethodGet, "/api/files/cat", "/notes.txt", url.Values{"authorization": {token}})
		if s, _ := extractSession(req); len(s) != 0 {
			t.Fatalf("expected no session, got %+v", s)
		}
	})
}

func TestCastTokenExpires(t *testing.T) {
	Config.Get("features.protection.enable_chromecast").Set(true)
	b, _ := json.Marshal(castToken{
		Session: castSession(),
		Path:    "/photo.jpg",
		Expire:  time.Now().Add(-time.Minute).Unix(),
	})
	token, err := EncryptString(SECRET_KEY_DERIVATE_FOR_CAST, string(b))
	if err != nil {
		t.Fatal(err)
	}
	req := catRequest(http.MethodGet, "/api/files/cat", "/photo.jpg", url.Values{"cast": {token}})
	if _, err := extractSession(req); err != ErrNotAuthorized {
		t.Fatalf("expected an expired cast token to be refused, got %v", err)
	}
}

func TestCastTokenRequiresChromecast(t *testing.T) {
	Config.Get("features.protection.enable_chromecast").Set(true)
	token, err := NewCastToken(castSession(), "/photo.jpg")
	if err != nil {
		t.Fatal(err)
	}
	Config.Get("features.protection.enable_chromecast").Set(false)
	t.Cleanup(func() { Config.Get("features.protection.enable_chromecast").Set(true) })
	req := catRequest(http.MethodGet, "/api/files/cat", "/photo.jpg", url.Values{"cast": {token}})
	if _, err := extractSession(req); err != ErrNotAuthorized {
		t.Fatalf("expected the cast token to be refused, got %v", err)
	}
}

func TestSessionIsNotAcceptedFromQueryString(t *testing.T) {
	authorization := userAuthorization(t, castSession())

	req := catRequest(http.MethodGet, "/api/files/cat", "/notes.txt", url.Values{"authorization": {authorization}})
	if s, _ := extractSession(req); len(s) != 0 {
		t.Fatalf("expected no session from the query string, got %+v", s)
	}

	req = catRequest(http.MethodGet, "/api/files/cat", "/notes.txt", nil)
	req.Header.Set("Authorization", "Bearer "+authorization)
	if s, err := extractSession(req); err != nil || s["type"] != "local" {
		t.Fatalf("expected the bearer session to be accepted, got session=%+v err=%v", s, err)
	}
}

func TestLoggerRedactsCastToken(t *testing.T) {
	req := catRequest(http.MethodGet, "/api/files/cat", "/photo.jpg", url.Values{"cast": {"placeholder-cast-token"}})
	got := redactRequestURI(req)
	if want := "/api/files/cat?cast=%2A%2A%2A%2A%2A&path=%2Fphoto.jpg"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	req = catRequest(http.MethodGet, "/api/files/cat", "/photo.jpg", nil)
	if got := redactRequestURI(req); got != req.RequestURI {
		t.Fatalf("got %q, want %q", got, req.RequestURI)
	}
}
