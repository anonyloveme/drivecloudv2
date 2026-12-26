package api

import (
	"github.com/gin-gonic/gin"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"telecloud/database"
	"testing"
	"time"
)

func childFixtureOwner(t *testing.T, token string) workerOwner {
	t.Helper()
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("GET", "/", nil)
	c.Request.AddCookie(&http.Cookie{Name: "session_token", Value: token})
	c.Set("username", "alice")
	c.Set("is_admin", false)
	a, e := captureWorkerOwner(c)
	if e != nil {
		t.Fatal(e)
	}
	return a
}
func TestIsolatedWorkerCookieScopedRecreatedAccount(t *testing.T) {
	_ = workerFixture(t)
	old := childFixtureOwner(t, "fixture-alice")
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	legacy := filepath.Join(dir, "user_alice.txt")
	raw := []byte("# Netscape HTTP Cookie File\n# synthetic test\n")
	if e := os.WriteFile(legacy, raw, 0600); e != nil {
		t.Fatal(e)
	}
	root, name, e := openWorkerCookieStore(dir, old, true)
	if e != nil {
		t.Fatal(e)
	}
	if name == filepath.Base(legacy) || !strings.HasPrefix(name, old.scope) {
		t.Fatal("not owner-scoped")
	}
	if e = writeWorkerCookie(root, name, raw, func() error { return old.check(database.RODB) }); e != nil {
		t.Fatal(e)
	}
	b, e := readWorkerCookie(root, name)
	if e != nil || string(b) != string(raw) {
		t.Fatal("old account could not retrieve scoped cookie")
	}
	root.Close()
	homeExec(t, "DELETE FROM sessions WHERE username='alice'")
	homeExec(t, "DELETE FROM child_accounts WHERE username='alice'")
	homeExec(t, "INSERT INTO child_accounts(username,password_hash) VALUES('alice','new-fixture')")
	homeExec(t, "INSERT INTO sessions(token,username,expires_at) VALUES('recreated','alice',?)", time.Now().Add(time.Hour))
	current := childFixtureOwner(t, "recreated")
	if current.scope == old.scope || current.childID == old.childID || old.check(database.RODB) == nil {
		t.Fatal("old owner identity reused")
	}
	root, name, e = openWorkerCookieStore(dir, current, false)
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	if _, e = readWorkerCookie(root, name); !os.IsNotExist(e) {
		t.Fatal("recreated account saw previous or legacy cookie", e)
	}
	if b, e = os.ReadFile(legacy); e != nil || string(b) != string(raw) {
		t.Fatal("legacy jar modified")
	}
	if b, e = root.ReadFile(old.scope + ".txt"); e != nil || string(b) != string(raw) {
		t.Fatal("prior scoped file was changed")
	}
}
