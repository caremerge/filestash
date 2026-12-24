package plg_search_sqlitefts

import (
	"testing"

	. "github.com/mickael-kerjean/filestash/server/common"
)

func TestInSessionDirectory(t *testing.T) {
	for _, tc := range []struct {
		session string
		path    string
		want    bool
	}{
		{"", "/", true},
		{"/", "/private/", true},
		{"/shared/", "/shared/", true},
		{"/shared/", "/shared/notes/", true},
		{"/shared/", "/shared/notes/file.txt", true},
		{"/shared/", "", false},
		{"/shared/", "/", false},
		{"/shared/", "/shared", false},
		{"/shared/", "/shared-archive/", false},
		{"/shared/", "/shared/../private/", false},
		{"/shared/", "/shared/./", false},
		{"/shared/", "shared/notes/", false},
	} {
		app := &App{Session: map[string]string{"path": tc.session}}
		if got := inSessionDirectory(app, tc.path); got != tc.want {
			t.Errorf("inSessionDirectory(session=%q, %q) = %v, want %v", tc.session, tc.path, got, tc.want)
		}
	}
}

func TestQueryRejectsPathOutsideSessionDirectory(t *testing.T) {
	app := App{Session: map[string]string{"path": "/shared/"}}
	for _, path := range []string{"", "/", "/private/", "/shared-archive/", "/shared/../private/"} {
		if _, err := (SqliteSearch{}).Query(app, path, "ledger"); err != ErrPermissionDenied {
			t.Errorf("Query(%q) error = %v, want %v", path, err, ErrPermissionDenied)
		}
		if SProc.HintLs(&app, path) != nil {
			t.Errorf("HintLs(%q) queued a crawl outside the session directory", path)
		}
	}
}
