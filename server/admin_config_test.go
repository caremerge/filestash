package routes

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"

	. "github.com/mickael-kerjean/filestash/server/common"

	"golang.org/x/crypto/bcrypt"
)

const (
	testPassword  = "placeholder-password"
	testSecretKey = "placeholder-secret"
	testHost      = "files.example.com"
	testRemote    = "203.0.113.10:51515"
)

var xhrHeader = http.Header{"X-Requested-With": []string{"XmlHttpRequest"}}

func TestAdminConfigOnFreshInstall(t *testing.T) {
	t.Run("rejects an unverified api key", func(t *testing.T) {
		router, before := newFreshInstall(t)
		rec := request(router, http.MethodPost, "/admin/api/config?key=1", configBody(t), nil)
		assertConfigUnchanged(t, before, rec)
		assertNoAdminSession(t, request(router, http.MethodPost, "/admin/api/session?key=1", loginBody(t, testPassword), nil))
	})

	t.Run("rejects a browser request without the setup token", func(t *testing.T) {
		router, before := newFreshInstall(t)
		rec := request(router, http.MethodPost, "/admin/api/config", configBody(t), xhrHeader)
		assertConfigUnchanged(t, before, rec)
		assertNoAdminSession(t, request(router, http.MethodPost, "/admin/api/session", loginBody(t, testPassword), xhrHeader))
	})

	t.Run("rejects a request without origin header", func(t *testing.T) {
		router, before := newFreshInstall(t)
		rec := request(router, http.MethodPost, "/admin/api/config", configBody(t), nil)
		assertConfigUnchanged(t, before, rec)
	})

	t.Run("rejects a forged setup cookie", func(t *testing.T) {
		router, before := newFreshInstall(t)
		header := withCookie(xhrHeader, COOKIE_NAME_SETUP, "not-the-setup-token")
		rec := request(router, http.MethodPost, "/admin/api/config", configBody(t), header)
		assertConfigUnchanged(t, before, rec)
	})

	t.Run("does not expose the config without the setup token", func(t *testing.T) {
		router, before := newFreshInstall(t)
		rec := request(router, http.MethodGet, "/admin/api/config", nil, xhrHeader)
		if rec.Code != http.StatusForbidden {
			t.Errorf("expected 403, got %d", rec.Code)
		}
		if strings.Contains(rec.Body.String(), before.secretKey) {
			t.Error("response contains the secret key")
		}
	})

	t.Run("accepts the setup link printed in the server log", func(t *testing.T) {
		router, _ := newFreshInstall(t)
		token := setupTokenFromLog(t)

		rec := request(router, http.MethodGet, "/admin/setup?token="+token, nil, nil)
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != URL_SETUP {
			t.Fatalf("expected redirect to %s, got %d %q", URL_SETUP, rec.Code, rec.Header().Get("Location"))
		}
		var setupCookie *http.Cookie
		for _, c := range rec.Result().Cookies() {
			if c.Name == COOKIE_NAME_SETUP {
				setupCookie = c
			}
		}
		if setupCookie == nil || setupCookie.HttpOnly == false || setupCookie.Path != COOKIE_PATH_ADMIN {
			t.Fatalf("expected an http only setup cookie on %s, got %+v", COOKIE_PATH_ADMIN, setupCookie)
		}

		header := withCookie(xhrHeader, COOKIE_NAME_SETUP, setupCookie.Value)
		if rec := request(router, http.MethodPost, "/admin/api/config", configBody(t), header); rec.Code != http.StatusOK {
			t.Fatalf("expected config update to succeed, got %d: %s", rec.Code, rec.Body.String())
		}
		if bcrypt.CompareHashAndPassword([]byte(Config.Get("auth.admin").String()), []byte(testPassword)) != nil {
			t.Fatal("admin password was not saved")
		}
		if rec := request(router, http.MethodPost, "/admin/api/config", configBody(t), header); rec.Code != http.StatusForbidden {
			t.Errorf("setup cookie still accepted once an admin password exists, got %d", rec.Code)
		}
	})
}

func TestAdminConfigOnConfiguredInstall(t *testing.T) {
	router, _ := newFreshInstall(t)
	Config.Get("auth.admin").Set(hashPassword(t, testPassword))
	before := snapshotConfig(t)

	rec := request(router, http.MethodPost, "/admin/api/config?key=1", configBody(t), nil)
	assertConfigUnchanged(t, before, rec)
	assertNoAdminSession(t, request(router, http.MethodPost, "/admin/api/session?key=1", loginBody(t, testPassword+"-other"), nil))
}

type configSnapshot struct {
	admin       string
	secretKey   string
	host        string
	connections string
	console     bool
	file        []byte
}

func newFreshInstall(t *testing.T) (http.Handler, configSnapshot) {
	t.Helper()
	t.Setenv("ADMIN_PASSWORD", "")
	t.Setenv("APPLICATION_URL", "")

	prev := MOCK_CURRENT_DIR
	MOCK_CURRENT_DIR = t.TempDir()
	t.Cleanup(func() { MOCK_CURRENT_DIR = prev })
	if err := os.MkdirAll(GetAbsolutePath(LOG_PATH), os.ModePerm); err != nil {
		t.Fatal(err)
	}
	InitLogger()
	t.Cleanup(Log.Close)

	InitConfig()
	if Config.Get("auth.admin").String() != "" || Config.Get("general.host").String() != "" {
		t.Fatal("expected a fresh install")
	}
	return Build(App{}), snapshotConfig(t)
}

func snapshotConfig(t *testing.T) configSnapshot {
	t.Helper()
	file, err := os.ReadFile(GetAbsolutePath(CONFIG_PATH, "config.json"))
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	return configSnapshot{
		admin:       Config.Get("auth.admin").String(),
		secretKey:   Config.Get("general.secret_key").String(),
		host:        Config.Get("general.host").String(),
		connections: string(mustJSON(t, Config.Conn)),
		console:     Config.Get("features.server.console_enable").Bool(),
		file:        file,
	}
}

func assertConfigUnchanged(t *testing.T, before configSnapshot, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code < 400 {
		t.Errorf("expected config update to be rejected, got %d", rec.Code)
	}
	if after := snapshotConfig(t); after.admin != before.admin || after.secretKey != before.secretKey ||
		after.host != before.host || after.connections != before.connections ||
		after.console != before.console || bytes.Equal(after.file, before.file) == false {
		t.Errorf("config changed after status %d", rec.Code)
	}
}

func assertNoAdminSession(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code < 400 {
		t.Errorf("expected admin login to be rejected, got %d", rec.Code)
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == COOKIE_NAME_ADMIN && c.Value != "" && c.MaxAge >= 0 {
			t.Error("admin session cookie was issued")
		}
	}
}

func setupTokenFromLog(t *testing.T) string {
	t.Helper()
	logs, err := os.ReadFile(GetAbsolutePath(LOG_PATH, "access.log"))
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	m := regexp.MustCompile(regexp.QuoteMeta(URL_SETUP) + `\?token=(\S+)`).FindSubmatch(logs)
	if m == nil {
		t.Fatal("setup link not found in the server log")
	}
	return string(m[1])
}

func configBody(t *testing.T) []byte {
	return mustJSON(t, map[string]interface{}{
		"auth":    map[string]interface{}{"admin": hashPassword(t, testPassword)},
		"general": map[string]interface{}{"secret_key": testSecretKey, "host": testHost},
		"connections": []map[string]interface{}{
			{"type": "s3", "label": "S3", "endpoint": "https://" + testHost + "/bucket"},
		},
		"features": map[string]interface{}{
			"server": map[string]interface{}{"console_enable": true},
		},
	})
}

func loginBody(t *testing.T, password string) []byte {
	return mustJSON(t, map[string]string{"password": password})
}

func hashPassword(t *testing.T, password string) string {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	return string(hash)
}

func withCookie(h http.Header, name, value string) http.Header {
	out := h.Clone()
	out.Add("Cookie", (&http.Cookie{Name: name, Value: value}).String())
	return out
}

func request(router http.Handler, method, target string, body []byte, header http.Header) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, bytes.NewReader(body))
	req.Host = testHost
	req.RemoteAddr = testRemote
	for key, values := range header {
		for _, value := range values {
			req.Header.Add(key, value)
		}
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func mustJSON(t *testing.T, v interface{}) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
