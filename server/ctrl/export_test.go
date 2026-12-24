package ctrl

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gorilla/mux"
	. "github.com/mickael-kerjean/filestash/server/common"
)

type exportBackend struct {
	body []byte
}

func (b *exportBackend) Init(map[string]string, *App) (IBackend, error) { return b, nil }
func (b *exportBackend) Ls(string) ([]os.FileInfo, error)               { return nil, nil }
func (b *exportBackend) Cat(string) (io.ReadCloser, error) {
	return io.NopCloser(bytes.NewReader(b.body)), nil
}
func (b *exportBackend) Mkdir(string) error           { return nil }
func (b *exportBackend) Rm(string) error              { return nil }
func (b *exportBackend) Mv(string, string) error      { return nil }
func (b *exportBackend) Save(string, io.Reader) error { return nil }
func (b *exportBackend) Touch(string) error           { return nil }
func (b *exportBackend) LoginForm() Form              { return Form{} }

func TestExportContentSecurityPolicy(t *testing.T) {
	html := exportContentSecurityPolicy("text/html")
	if !cspBlocksInlineScript(html) {
		t.Errorf("text/html export policy allows inline script: %q", html)
	}
	if !strings.Contains(html, "sandbox") {
		t.Errorf("text/html export policy is not sandboxed: %q", html)
	}
	for _, mimeType := range []string{"application/pdf", "text/plain", "text/markdown", "text/org"} {
		if csp := exportContentSecurityPolicy(mimeType); !cspBlocksInlineScript(csp) {
			t.Errorf("%s export policy allows inline script: %q", mimeType, csp)
		}
	}
}

func TestFileExportOrgToHTMLWithRawHTMLBlock(t *testing.T) {
	if _, err := exec.LookPath("emacs"); err != nil {
		t.Skip("emacs is not installed")
	}
	el, err := os.ReadFile(filepath.Join("..", "..", "config", "emacs.el"))
	if err != nil {
		t.Fatal(err)
	}
	prevDir, prevEl, prevMime := MOCK_CURRENT_DIR, EmacsElConfig, MimeTypes["org"]
	MOCK_CURRENT_DIR, EmacsElConfig, MimeTypes["org"] = t.TempDir(), string(el), "text/org"
	t.Cleanup(func() { MOCK_CURRENT_DIR, EmacsElConfig, MimeTypes["org"] = prevDir, prevEl, prevMime })
	if err := os.MkdirAll(GetAbsolutePath(CONFIG_PATH), os.ModePerm); err != nil {
		t.Fatal(err)
	}

	org := "* notes\n\n#+BEGIN_EXPORT html\n<script>rawBlockScript()</script>\n<img src=x onerror=\"rawBlockHandler()\">\n#+END_EXPORT\n"
	ctx := &App{
		Backend: &exportBackend{body: []byte(org)},
		Session: map[string]string{"path": "/"},
	}
	req := httptest.NewRequest(http.MethodGet, "/api/export/private/text/html/notes.org", nil)
	req = mux.SetURLVars(req, map[string]string{"share": "private", "mtype0": "text", "mtype1": "html"})
	rec := httptest.NewRecorder()

	FileExport(ctx, rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "rawBlockScript()") {
		t.Fatalf("raw html block missing from export, the policy check below would be vacuous")
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/html" {
		t.Fatalf("Content-Type = %q", ct)
	}
	csp := rec.Header().Get("Content-Security-Policy")
	if !cspBlocksInlineScript(csp) || !strings.Contains(csp, "sandbox") {
		t.Fatalf("org html export served with a policy that runs embedded markup: %q", csp)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q", rec.Header().Get("X-Content-Type-Options"))
	}
}

// cspBlocksInlineScript reports whether the effective script-src (or default-src
// fallback) of a policy forbids inline scripts and event handlers.
func cspBlocksInlineScript(csp string) bool {
	scriptSrc, defaultSrc := "", ""
	for _, directive := range strings.Split(csp, ";") {
		fields := strings.Fields(strings.ToLower(directive))
		if len(fields) == 0 {
			continue
		}
		switch fields[0] {
		case "script-src":
			scriptSrc = directive
		case "default-src":
			defaultSrc = directive
		}
	}
	effective := scriptSrc
	if effective == "" {
		effective = defaultSrc
	}
	if effective == "" {
		return false
	}
	return !strings.Contains(effective, "'unsafe-inline'") && !strings.Contains(effective, "'unsafe-eval'")
}
