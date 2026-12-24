package ctrl_test

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	routes "github.com/mickael-kerjean/filestash/server"
	. "github.com/mickael-kerjean/filestash/server/common"
	"github.com/mickael-kerjean/filestash/server/model"
	_ "github.com/mickael-kerjean/filestash/server/plugin/plg_backend_local"
)

const (
	sharePasswordPlaceholder = "placeholder-share-password"
	publishedFileBody        = "published-for-reading\n"
	guestRecipient           = "guest@example.com"
	shareExpireMillis        = int64(4102444800000)
	publishedFileName        = "note.txt"
)

func TestMain(m *testing.M) {
	InitLogger()
	InitConfig()
	Config.Get("email.server").Set("127.0.0.1")
	Config.Get("email.port").Set(1)
	Config.Get("general.host").Set("")
	for _, fn := range Hooks.Get.Onload() {
		fn()
	}
	os.Exit(m.Run())
}

// A guest who was only allowed to re-share a read-only link must not be able
// to grant write or upload, drop the password, recipient allowlist, or expiry,
// or change the files the owner published.
func TestGuestReshareCannotWidenShareOrChangePublishedFiles(t *testing.T) {
	env := newShareFixture(t)
	published := env.publishedPath("shared")
	sibling := env.publishedPath("sibling")

	owner := env.login(t)
	shareID := RandomString(12)
	siblingID := RandomString(12)
	env.createShare(t, owner, shareID, "shared/", true)
	env.createShare(t, owner, siblingID, "sibling/", false)

	if err := os.WriteFile(published, []byte(publishedFileBody), 0644); err != nil {
		t.Fatalf("seed published file: %v", err)
	}
	if err := os.WriteFile(sibling, []byte(publishedFileBody), 0644); err != nil {
		t.Fatalf("seed sibling file: %v", err)
	}

	proof := env.proveAccess(t, shareID)
	before := mustShare(t, shareID)
	if before.CanWrite || before.CanUpload || !before.CanRead || !before.CanShare {
		t.Fatalf("fixture share is not a read-only re-share, got %+v", shareView(before))
	}

	status, body := env.do(t, http.MethodGet, "/api/files/ls?path=/&share="+shareID, nil, proof)
	if status != http.StatusOK || !bytes.Contains(body, []byte(publishedFileName)) {
		t.Fatalf("guest could not read the shared folder before the update: %d %s", status, body)
	}
	env.attemptWrite(t, shareID, proof)
	assertPublishedIntact(t, published)
	assertPublishedIntact(t, sibling)

	status, body = env.do(t, http.MethodPost, "/api/share/"+shareID, bytes.NewReader(mustJSON(t, map[string]interface{}{
		"can_read":       true,
		"can_write":      true,
		"can_upload":     true,
		"can_share":      true,
		"can_manage_own": false,
	})), proof)
	if status != http.StatusForbidden {
		t.Errorf("guest share update: expected 403, got %d %s", status, body)
	}

	after := mustShare(t, shareID)
	untouched := mustShare(t, siblingID)
	if after.CanWrite || after.CanUpload {
		t.Errorf("guest re-share stored write=%v upload=%v on a read-only share", after.CanWrite, after.CanUpload)
	}
	if _, ok := model.ShareProofVerifierPassword(deref(after.Password), sharePasswordPlaceholder); !ok {
		t.Errorf("guest re-share changed or cleared the share password")
	}
	if deref(after.Users) != guestRecipient {
		t.Errorf("guest re-share changed or cleared the recipient allowlist")
	}
	if !sameExpire(before.Expire, after.Expire) {
		t.Errorf("guest re-share changed or cleared the share expiry")
	}
	if untouched.CanWrite || untouched.CanUpload || deref(untouched.Users) != guestRecipient || !sameExpire(before.Expire, untouched.Expire) {
		t.Errorf("guest update changed a share the guest was not updating")
	}

	env.attemptWrite(t, shareID, proof)
	assertPublishedIntact(t, published)
	assertPublishedIntact(t, sibling)
}

func TestGuestWithoutReshareCannotUpdateShare(t *testing.T) {
	env := newShareFixture(t)
	published := env.publishedPath("locked")
	if err := os.WriteFile(published, []byte(publishedFileBody), 0644); err != nil {
		t.Fatalf("seed file: %v", err)
	}
	owner := env.login(t)
	shareID := RandomString(12)
	env.createShare(t, owner, shareID, "locked/", false)
	proof := env.proveAccess(t, shareID)
	before := mustShare(t, shareID)

	env.do(t, http.MethodPost, "/api/share/"+shareID, bytes.NewReader(mustJSON(t, map[string]interface{}{
		"can_read":   true,
		"can_write":  true,
		"can_upload": true,
		"can_share":  true,
	})), proof)

	after := mustShare(t, shareID)
	if after.CanWrite || after.CanUpload || after.CanShare {
		t.Errorf("guest without re-share widened the link: %+v", shareView(after))
	}
	if !sameSecret(before.Password, after.Password) || !sameSecret(before.Users, after.Users) || !sameExpire(before.Expire, after.Expire) {
		t.Errorf("guest without re-share changed share protections")
	}
	env.attemptWrite(t, shareID, proof)
	assertPublishedIntact(t, published)
}

func TestOwnerCanWidenOwnShare(t *testing.T) {
	env := newShareFixture(t)
	owner := env.login(t)
	shareID := RandomString(12)
	env.createShare(t, owner, shareID, "owned/", true)

	status, body := env.do(t, http.MethodPost, "/api/share/"+shareID, bytes.NewReader(mustJSON(t, map[string]interface{}{
		"path":           "owned/",
		"password":       sharePasswordPlaceholder,
		"users":          guestRecipient,
		"expire":         shareExpireMillis,
		"can_read":       true,
		"can_write":      true,
		"can_upload":     true,
		"can_share":      true,
		"can_manage_own": false,
	})), owner)
	if status != http.StatusOK {
		t.Fatalf("owner share update: %d %s", status, body)
	}
	after := mustShare(t, shareID)
	if !after.CanWrite || !after.CanUpload {
		t.Fatalf("owner was not able to widen their own share: write=%v upload=%v", after.CanWrite, after.CanUpload)
	}
	if _, ok := model.ShareProofVerifierPassword(deref(after.Password), sharePasswordPlaceholder); !ok {
		t.Fatalf("owner update did not keep the share password")
	}
	if deref(after.Users) != guestRecipient || !sameExpire(after.Expire, &[]int64{shareExpireMillis}[0]) {
		t.Fatalf("owner update did not keep allowlist or expiry")
	}
}

func TestGuestNarrowingUpdateKeepsShareProtections(t *testing.T) {
	env := newShareFixture(t)
	owner := env.login(t)
	shareID := RandomString(12)
	env.createShare(t, owner, shareID, "shared/", true)
	proof := env.proveAccess(t, shareID)
	before := mustShare(t, shareID)

	for _, password := range []interface{}{nil, "", PASSWORD_DUMMY} {
		req := map[string]interface{}{
			"path":      "../",
			"users":     "",
			"can_read":  true,
			"can_share": true,
		}
		if password != nil {
			req["password"] = password
		}
		status, body := env.do(t, http.MethodPost, "/api/share/"+shareID, bytes.NewReader(mustJSON(t, req)), proof)
		if status != http.StatusOK {
			t.Fatalf("guest update (password=%v): %d %s", password, status, body)
		}
		after := mustShare(t, shareID)
		if !sameSecret(before.Password, after.Password) || deref(after.Users) != guestRecipient || !sameExpire(before.Expire, after.Expire) {
			t.Errorf("guest update (password=%v) changed share protections", password)
		}
		if after.Path != before.Path {
			t.Errorf("guest update moved the share from %q to %q", before.Path, after.Path)
		}
	}

	status, body := env.do(t, http.MethodPost, "/api/share/"+shareID, bytes.NewReader(mustJSON(t, map[string]interface{}{
		"can_read": true,
	})), proof)
	if status != http.StatusOK {
		t.Fatalf("guest narrowing update: %d %s", status, body)
	}
	if after := mustShare(t, shareID); after.CanShare || after.CanWrite || after.CanUpload || !after.CanRead {
		t.Errorf("narrowing update stored %+v", shareView(after))
	}
}

func TestGuestReshareIsLimitedToTheirLink(t *testing.T) {
	env := newShareFixture(t)
	owner := env.login(t)
	shareID := RandomString(12)
	env.createShare(t, owner, shareID, "shared/", true)
	proof := env.proveAccess(t, shareID)
	parent := mustShare(t, shareID)

	newID := RandomString(12)
	status, body := env.do(t, http.MethodPost, "/api/share/"+newID+"?share="+shareID, bytes.NewReader(mustJSON(t, map[string]interface{}{
		"path":       "/",
		"can_read":   true,
		"can_write":  true,
		"can_upload": true,
	})), proof)
	if status != http.StatusForbidden {
		t.Errorf("guest created a writable re-share of a read-only link: %d %s", status, body)
	}
	if _, err := model.ShareGet(newID); err != ErrNotFound {
		t.Errorf("rejected re-share was stored: %v", err)
	}

	status, body = env.do(t, http.MethodPost, "/api/share/"+newID+"?share="+shareID, bytes.NewReader(mustJSON(t, map[string]interface{}{
		"path":     "../sibling/",
		"can_read": true,
	})), proof)
	if status != http.StatusForbidden {
		t.Errorf("guest created a re-share outside their link: %d %s", status, body)
	}

	status, body = env.do(t, http.MethodPost, "/api/share/"+newID+"?share="+shareID, bytes.NewReader(mustJSON(t, map[string]interface{}{
		"path":     "/",
		"can_read": true,
	})), proof)
	if status != http.StatusOK {
		t.Fatalf("guest read-only re-share: %d %s", status, body)
	}
	reshare := mustShare(t, newID)
	if reshare.Path != parent.Path || reshare.Backend != parent.Backend {
		t.Errorf("re-share points to %q, expected %q", reshare.Path, parent.Path)
	}
	if !reshare.CanRead || reshare.CanWrite || reshare.CanUpload || reshare.CanShare {
		t.Errorf("re-share stored %+v", shareView(reshare))
	}
	if !sameExpire(reshare.Expire, parent.Expire) {
		t.Errorf("re-share without expiry outlives the link it was made from")
	}
}

func TestGuestCannotManageOtherShares(t *testing.T) {
	env := newShareFixture(t)
	owner := env.login(t)
	readOnlyID := RandomString(12)
	reshareID := RandomString(12)
	siblingID := RandomString(12)
	env.createShare(t, owner, readOnlyID, "locked/", false)
	env.createShare(t, owner, reshareID, "shared/", true)
	env.createShare(t, owner, siblingID, "sibling/", true)

	for _, from := range []string{readOnlyID, reshareID} {
		proof := env.proveAccess(t, from)
		before := mustShare(t, siblingID)
		status, body := env.do(t, http.MethodPost, "/api/share/"+siblingID+"?share="+from, bytes.NewReader(mustJSON(t, map[string]interface{}{
			"can_read": true,
		})), proof)
		if status != http.StatusForbidden {
			t.Errorf("guest of %s updated another share: %d %s", from, status, body)
		}
		after := mustShare(t, siblingID)
		if after.CanShare != before.CanShare || after.Path != before.Path || !sameSecret(before.Password, after.Password) {
			t.Errorf("guest of %s changed another share", from)
		}
	}
}

func TestOwnerUpdateWithPasswordPlaceholderKeepsPassword(t *testing.T) {
	env := newShareFixture(t)
	owner := env.login(t)
	shareID := RandomString(12)
	env.createShare(t, owner, shareID, "owned/", false)

	status, body := env.do(t, http.MethodPost, "/api/share/"+shareID, bytes.NewReader(mustJSON(t, map[string]interface{}{
		"path":     "owned/",
		"password": PASSWORD_DUMMY,
		"users":    guestRecipient,
		"can_read": true,
	})), owner)
	if status != http.StatusOK {
		t.Fatalf("owner share update: %d %s", status, body)
	}
	if _, ok := model.ShareProofVerifierPassword(deref(mustShare(t, shareID).Password), sharePasswordPlaceholder); !ok {
		t.Errorf("owner update with the password placeholder did not keep the share password")
	}
}

type shareFixture struct {
	srv     *httptest.Server
	client  *http.Client
	root    string
	storage string
}

func newShareFixture(t *testing.T) *shareFixture {
	t.Helper()
	root := t.TempDir()
	storage := filepath.Join(root, "storage")
	for _, dir := range []string{"shared", "sibling", "locked", "owned"} {
		if err := os.MkdirAll(filepath.Join(storage, dir), 0755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
	}
	Config.Conn = []map[string]interface{}{
		{"type": "local", "label": "local", "path": storage},
	}
	srv := httptest.NewServer(routes.Build(App{}))
	t.Cleanup(srv.Close)
	return &shareFixture{
		srv:     srv,
		client:  srv.Client(),
		root:    root,
		storage: storage,
	}
}

func (f *shareFixture) login(t *testing.T) []*http.Cookie {
	t.Helper()
	status, body, cookies := f.roundTrip(t, http.MethodPost, "/api/session", bytes.NewReader(mustJSON(t, map[string]interface{}{
		"type":     "local",
		"password": Config.Get("general.secret_key").String(),
		"path":     f.storage,
	})), nil)
	if status != http.StatusOK {
		t.Fatalf("owner login: %d %s", status, body)
	}
	if len(cookies) == 0 {
		t.Fatal("owner login did not set a session cookie")
	}
	return cookies
}

func (f *shareFixture) createShare(t *testing.T, owner []*http.Cookie, id, rel string, canShare bool) {
	t.Helper()
	status, body, _ := f.roundTrip(t, http.MethodPost, "/api/share/"+id, bytes.NewReader(mustJSON(t, map[string]interface{}{
		"path":           rel,
		"password":       sharePasswordPlaceholder,
		"users":          guestRecipient,
		"expire":         shareExpireMillis,
		"can_manage_own": false,
		"can_share":      canShare,
		"can_read":       true,
		"can_write":      false,
		"can_upload":     false,
	})), owner)
	if status != http.StatusOK {
		t.Fatalf("create share %s: %d %s", id, status, body)
	}
	got := mustShare(t, id)
	if got.CanWrite || got.CanUpload || got.CanShare != canShare {
		t.Fatalf("created share %s flags = %+v", id, shareView(got))
	}
	if _, ok := model.ShareProofVerifierPassword(deref(got.Password), sharePasswordPlaceholder); !ok {
		t.Fatalf("created share %s did not store the password", id)
	}
}

func (f *shareFixture) proveAccess(t *testing.T, id string) []*http.Cookie {
	t.Helper()
	status, body, cookies := f.roundTrip(t, http.MethodPost, "/api/share/"+id+"/proof", bytes.NewReader(mustJSON(t, map[string]interface{}{
		"type":  "password",
		"value": sharePasswordPlaceholder,
	})), nil)
	if status != http.StatusOK {
		t.Fatalf("password proof: %d %s", status, body)
	}
	if proofCookie(cookies) == nil {
		t.Fatal("password proof did not set a proof cookie")
	}

	status, body, _ = f.roundTrip(t, http.MethodPost, "/api/share/"+id+"/proof", bytes.NewReader(mustJSON(t, map[string]interface{}{
		"type":  "email",
		"value": guestRecipient,
	})), cookies)
	var code string
	err := model.DB.QueryRow(
		"SELECT code FROM Verification WHERE key = ? AND expire > datetime('now')",
		"email::"+guestRecipient,
	).Scan(&code)
	if err == sql.ErrNoRows || code == "" {
		t.Fatalf("email proof did not leave a verification code, status=%d", status)
	}
	if err != nil {
		t.Fatalf("verification lookup: %v", err)
	}

	status, body, next := f.roundTrip(t, http.MethodPost, "/api/share/"+id+"/proof", bytes.NewReader(mustJSON(t, map[string]interface{}{
		"type":  "code",
		"value": code,
	})), cookies)
	if status != http.StatusOK {
		t.Fatalf("code proof: %d %s", status, body)
	}
	merged := mergeCookies(cookies, next)
	if proofCookie(merged) == nil {
		t.Fatal("code proof did not keep a proof cookie")
	}
	return merged
}

func (f *shareFixture) attemptWrite(t *testing.T, id string, proof []*http.Cookie) {
	t.Helper()
	f.do(t, http.MethodPost, "/api/files/cat?path="+publishedFileName+"&share="+id, strings.NewReader("overwritten-by-guest\n"), proof)
	f.do(t, http.MethodPost, "/api/files/rm?path="+publishedFileName+"&share="+id, nil, proof)
	f.do(t, http.MethodPost, "/api/files/touch?path=guest-created.txt&share="+id, nil, proof)
}

func (f *shareFixture) publishedPath(dir string) string {
	return filepath.Join(f.storage, dir, publishedFileName)
}

func (f *shareFixture) do(t *testing.T, method, path string, body io.Reader, cookies []*http.Cookie) (int, []byte) {
	t.Helper()
	status, resp, _ := f.roundTrip(t, method, path, body, cookies)
	return status, resp
}

func (f *shareFixture) roundTrip(t *testing.T, method, path string, body io.Reader, cookies []*http.Cookie) (int, []byte, []*http.Cookie) {
	t.Helper()
	req, err := http.NewRequest(method, f.srv.URL+path, body)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	req.Header.Set("X-Requested-With", "XmlHttpRequest")
	if strings.Contains(path, "/api/files/cat") && method == http.MethodPost {
		req.Header.Set("Content-Type", "application/octet-stream")
	} else if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	res, err := f.client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer res.Body.Close()
	resp, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return res.StatusCode, resp, res.Cookies()
}

func mustShare(t *testing.T, id string) Share {
	t.Helper()
	got, err := model.ShareGet(id)
	if err != nil {
		t.Fatalf("load share %s: %v", id, err)
	}
	return got
}

func assertPublishedIntact(t *testing.T, path string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Errorf("published file in %s is no longer readable: %v", filepath.Base(filepath.Dir(path)), err)
	} else if string(got) != publishedFileBody {
		t.Errorf("published file in %s was modified", filepath.Base(filepath.Dir(path)))
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(path), "guest-created.txt")); err == nil {
		t.Errorf("guest created a file in %s", filepath.Base(filepath.Dir(path)))
	}
}

func mustJSON(t *testing.T, v interface{}) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("json: %v", err)
	}
	return b
}

func proofCookie(cookies []*http.Cookie) *http.Cookie {
	for _, c := range cookies {
		if c.Name == COOKIE_NAME_PROOF && c.Value != "" {
			return c
		}
	}
	return nil
}

func mergeCookies(base, extra []*http.Cookie) []*http.Cookie {
	out := append([]*http.Cookie{}, base...)
	for _, c := range extra {
		replaced := false
		for i := range out {
			if out[i].Name == c.Name {
				out[i] = c
				replaced = true
				break
			}
		}
		if !replaced {
			out = append(out, c)
		}
	}
	return out
}

func sameSecret(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func sameExpire(a, b *int64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func deref(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}

func shareView(s Share) map[string]bool {
	return map[string]bool{
		"can_read":   s.CanRead,
		"can_write":  s.CanWrite,
		"can_upload": s.CanUpload,
		"can_share":  s.CanShare,
	}
}
