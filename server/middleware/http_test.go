package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	. "github.com/mickael-kerjean/filestash/server/common"
)

func TestIndexHeadersBlockInlineEventHandlers(t *testing.T) {
	Config = NewConfiguration()
	req := httptest.NewRequest(http.MethodGet, "/view/docs/report.bin", nil)
	rec := httptest.NewRecorder()
	IndexHeaders(func(_ *App, res http.ResponseWriter, _ *http.Request) {
		res.WriteHeader(http.StatusOK)
	})(&App{}, rec, req)

	policy := rec.Header().Get("Content-Security-Policy")
	if inlineEventHandlersAllowed(policy) {
		t.Fatalf("Content-Security-Policy %q allows inline event handlers", policy)
	}
}

// inlineEventHandlersAllowed follows the CSP fallback for attribute handlers:
// script-src-attr, then script-src, then default-src. A nonce or hash in
// script-src makes 'unsafe-inline' ineffective.
func inlineEventHandlersAllowed(policy string) bool {
	directives := map[string][]string{}
	for _, part := range strings.Split(policy, ";") {
		if fields := strings.Fields(strings.ToLower(part)); len(fields) > 0 {
			directives[fields[0]] = fields[1:]
		}
	}
	name := ""
	for _, candidate := range []string{"script-src-attr", "script-src", "default-src"} {
		if _, ok := directives[candidate]; ok {
			name = candidate
			break
		}
	}
	if name == "" {
		return true
	}
	unsafeInline, nonceOrHash := false, false
	for _, source := range directives[name] {
		switch {
		case source == "'unsafe-inline'":
			unsafeInline = true
		case strings.HasPrefix(source, "'nonce-"), strings.HasPrefix(source, "'sha"):
			nonceOrHash = true
		}
	}
	if name == "script-src-attr" {
		return unsafeInline
	}
	return unsafeInline && !nonceOrHash
}
