package ctrl

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	. "github.com/mickael-kerjean/filestash/server/common"
	"github.com/mickael-kerjean/filestash/server/middleware"
	_ "github.com/mickael-kerjean/filestash/server/plugin/plg_authenticate_htpasswd"
	_ "github.com/mickael-kerjean/filestash/server/plugin/plg_backend_nop"
)

const (
	testUser     = "alice"
	testPassword = "placeholder-password"
	testLabel    = "staff"
)

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "filestash-ctrl")
	if err != nil {
		panic(err)
	}
	MOCK_CURRENT_DIR = dir
	for _, path := range []string{LOG_PATH, CONFIG_PATH, DB_PATH, TMP_PATH} {
		if err := os.MkdirAll(GetAbsolutePath(path), 0o755); err != nil {
			panic(err)
		}
	}
	InitLogger()
	InitConfig()
	Config.Get("middleware.identity_provider.type").Set("htpasswd")
	Config.Get("middleware.identity_provider.params").Set(
		`{"users":"` + testUser + `:` + testPassword + `"}`,
	)
	Config.Get("middleware.attribute_mapping.params").Set(
		`{"` + testLabel + `":{"type":"blackhole","user":"{{ .user }}","password":"{{ .password }}"}}`,
	)
	Config.Conn = []map[string]interface{}{{"type": "blackhole"}}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

func TestSessionAuthMiddlewareRedirect(t *testing.T) {
	handler := middleware.NewMiddlewareChain(
		SessionAuthMiddleware,
		[]Middleware{middleware.ApiHeaders, middleware.SecureHeaders, middleware.PluginInjector},
		App{},
	)
	cases := []struct {
		name     string
		next     string
		expected string
	}{
		{"local path", "/files/docs/", "/files/docs/"},
		{"absolute url", "https://example.org/collect", "/"},
		{"protocol relative", "//example.org/collect", "/"},
		{"backslash", "/\\example.org/collect", "/"},
		{"tab", "/\t/example.org/collect", "/"},
		{"javascript scheme", "javascript:alert(1)", "/"},
		{"userinfo", "https://user@example.org/", "/"},
		{"relative path", "files/docs/", "/"},
		{"api route", "/api/session/auth/dropbox", "/"},
	}
	for _, via := range []string{"cookie", "query"} {
		for _, iframe := range []string{"", "https://embed.example"} {
			for _, tc := range cases {
				t.Run(via+"/iframe="+iframe+"/"+tc.name, func(t *testing.T) {
					Config.Get("features.protection.iframe").Set(iframe)
					defer Config.Get("features.protection.iframe").Set("")

					rec := signOn(t, handler, tc.next, via)
					if rec.Code != http.StatusTemporaryRedirect {
						t.Fatalf("expected redirect, got status %d", rec.Code)
					}
					if !hasSessionCookie(rec) {
						t.Fatal("sign-on did not set a session cookie")
					}
					location, fragment, _ := strings.Cut(rec.Header().Get("Location"), "#")
					if location != tc.expected {
						t.Fatalf("expected redirect to %q, got %q", tc.expected, location)
					}
					if iframe == "" && fragment != "" {
						t.Fatalf("unexpected fragment on redirect without iframe embedding")
					}
					if iframe != "" && !strings.HasPrefix(fragment, "bearer=") {
						t.Fatalf("expected bearer fragment on local redirect with iframe embedding")
					}
				})
			}
		}
	}
}

func TestIsLocalRedirect(t *testing.T) {
	for _, next := range []string{"/", "/files/", "/files/a%20b/?share=abc", "/s/abc?next=/files/"} {
		if !isLocalRedirect(next) {
			t.Errorf("expected %q to be accepted", next)
		}
	}
	for _, next := range []string{
		"", "files/", "https://example.org", "//example.org", "/\\example.org",
		"\\\\example.org", "/\n/example.org", "/\r/example.org", "javascript:alert(1)",
		"http:/example.org", "https://user@example.org/",
		"/api/session/auth/dropbox", "/./api/session/auth/dropbox", "/%61pi/session/auth/dropbox", "/api",
	} {
		if isLocalRedirect(next) {
			t.Errorf("expected %q to be refused", next)
		}
	}
}

func signOn(t *testing.T, handler http.Handler, next string, via string) *httptest.ResponseRecorder {
	t.Helper()
	state, err := json.Marshal(map[string]string{"next": next})
	if err != nil {
		t.Fatalf("state: %v", err)
	}
	encodedState := base64.StdEncoding.EncodeToString(state)
	ref := url.Values{}
	ref.Set("label", testLabel)
	ref.Set("state", encodedState)

	var cookies []*http.Cookie
	target := "/api/session/auth/"
	if via == "cookie" {
		start := httptest.NewRequest(http.MethodGet, target+"?action=redirect&"+ref.Encode(), nil)
		started := httptest.NewRecorder()
		handler.ServeHTTP(started, start)
		if started.Code != http.StatusOK {
			t.Fatalf("entrypoint status %d", started.Code)
		}
		cookies = started.Result().Cookies()
		if len(cookies) == 0 {
			t.Fatal("entrypoint did not store the sign-on state")
		}
	} else {
		target += "?" + ref.Encode()
	}

	form := url.Values{}
	form.Set("user", testUser)
	form.Set("password", testPassword)
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for _, cookie := range cookies {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func hasSessionCookie(rec *httptest.ResponseRecorder) bool {
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name != COOKIE_NAME_AUTH || cookie.Value == "" {
			continue
		}
		if _, err := DecryptString(SECRET_KEY_DERIVATE_FOR_USER, cookie.Value); err == nil {
			return true
		}
	}
	return false
}
