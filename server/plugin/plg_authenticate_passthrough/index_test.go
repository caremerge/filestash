package plg_authenticate_passthrough

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	. "github.com/mickael-kerjean/filestash/server/common"

	"golang.org/x/net/html"
)

var entryPointQueryValues = []string{
	"ok",
	"",
	`";</script><script>probe()</script>`,
	`";probe();//`,
	`\";probe();//`,
	`"><img src=x onerror=probe()>`,
	`"><script>probe()</script>`,
	`' onmouseover='probe()`,
	`&quot;><img src=x onerror=probe()>`,
	"\u2028probe()\n</script ><script>probe()</script>",
	`<!--<script>probe()</script>`,
	"javascript:probe()",
	"a&state=b#c",
}

func TestEntryPointKeepsQueryValuesAsData(t *testing.T) {
	InitLogger()
	InitConfig()

	for _, strategy := range []string{"direct", "password_only", "username_and_password"} {
		for _, label := range entryPointQueryValues {
			for _, state := range []string{"ok", label} {
				query := url.Values{}
				query.Set("action", "redirect")
				query.Set("label", label)
				query.Set("state", state)
				req := httptest.NewRequest(http.MethodGet, "/api/session/auth/?"+query.Encode(), nil)
				res := httptest.NewRecorder()
				if err := (Admin{}).EntryPoint(map[string]string{"strategy": strategy}, req, res); err != nil {
					t.Fatalf("EntryPoint: %v", err)
				}
				if res.Code != http.StatusOK {
					t.Fatalf("status = %d, want %d", res.Code, http.StatusOK)
				}

				doc, err := html.Parse(strings.NewReader(res.Body.String()))
				if err != nil {
					t.Fatalf("html.Parse: %v", err)
				}
				scripts, forms := inspectEntryPage(t, doc)

				var target string
				switch strategy {
				case "direct":
					if len(scripts) != 1 || len(forms) != 0 {
						t.Fatalf("[%s] label=%q state=%q: got %d scripts and %d forms\n%s", strategy, label, state, len(scripts), len(forms), res.Body.String())
					}
					literal, ok := strings.CutPrefix(scripts[0], `location.href = `)
					if !ok {
						t.Fatalf("[%s] unexpected script: %s", strategy, scripts[0])
					}
					if target, err = strconv.Unquote(literal); err != nil {
						t.Fatalf("[%s] label=%q state=%q: redirect is not a single string literal: %s", strategy, label, state, scripts[0])
					}
				default:
					if len(scripts) != 0 || len(forms) != 1 {
						t.Fatalf("[%s] label=%q state=%q: got %d scripts and %d forms\n%s", strategy, label, state, len(scripts), len(forms), res.Body.String())
					}
					target = forms[0]
				}

				u, err := url.Parse(target)
				if err != nil {
					t.Fatalf("[%s] url.Parse(%q): %v", strategy, target, err)
				}
				if u.Path != WithBase("/api/session/auth/") || u.Fragment != "" {
					t.Fatalf("[%s] target = %q, want the session auth endpoint", strategy, target)
				}
				if got := u.Query().Get("label"); got != label {
					t.Fatalf("[%s] label = %q, want %q", strategy, got, label)
				}
				if got := u.Query().Get("state"); got != state {
					t.Fatalf("[%s] state = %q, want %q", strategy, got, state)
				}
			}
		}
	}
}

// inspectEntryPage returns the text of every script element and the action
// of every form, and fails on markup that only an injected value could add.
func inspectEntryPage(t *testing.T, doc *html.Node) (scripts []string, forms []string) {
	t.Helper()
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.CommentNode {
			t.Fatalf("unexpected comment in entry page: %q", n.Data)
		}
		if n.Type == html.ElementNode {
			switch n.Data {
			case "script":
				var text strings.Builder
				for c := n.FirstChild; c != nil; c = c.NextSibling {
					text.WriteString(c.Data)
				}
				scripts = append(scripts, text.String())
			case "form":
				for _, attr := range n.Attr {
					if attr.Key == "action" {
						forms = append(forms, attr.Val)
					}
				}
			case "img":
				t.Fatalf("unexpected <img> in entry page")
			}
			for _, attr := range n.Attr {
				if strings.HasPrefix(attr.Key, "on") {
					t.Fatalf("unexpected event handler %s=%q in entry page", attr.Key, attr.Val)
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return scripts, forms
}
