//go:build backupe2e

package api

import (
	"context"
	"database/sql"
	"github.com/gin-gonic/gin"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"telecloud/backupv2"
	"testing"
	"time"
)

func TestBackupBrowserFullFixture(t *testing.T) {
	if os.Getenv("BACKUP_TEST_CHROME") == "" {
		t.Skip("requires an explicit Chrome path for isolated QA")
	}
	driver, err := filepath.Abs(filepath.Join("..", "web-next", "test-support", "secure-backup-browser.cjs"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("BACKUP_TEST_PROFILE", filepath.Join(t.TempDir(), "profile"))
	src := syntheticAPISource(t)
	control, e := backupv2.OpenControl(t.TempDir(), backupTestKey(90))
	if e != nil {
		t.Fatal(e)
	}
	l := backupv2.DefaultLimits()
	l.ChunkBytes = 64 << 10
	l.DatabaseBytes = 4 << 20
	l.Timeout = 50 * time.Second
	l.CallTimeout = 3 * time.Second
	ts := httptest.NewUnstartedServer(nil)
	if h, _, err := net.SplitHostPort(ts.Listener.Addr().String()); err != nil || !net.ParseIP(h).IsLoopback() {
		t.Fatal("not loopback")
	}
	origin := "http://" + ts.Listener.Addr().String()
	st := &apiFakeStore{scope: backupv2.Scope{OwnerID: control.OwnerID(), AccountID: 1, PeerKind: "channel", PeerID: 2}, objects: map[backupv2.Ref]apiFakeObject{}}
	svc, e := NewSecureBackupService(context.Background(), SecureBackupOptions{Control: control, DeploymentProof: strings.Repeat("ab", 32), ExpectedScope: st.scope, StageParent: t.TempDir(), Source: func() *sql.DB { return src }, MasterKey: func() ([]byte, error) { return backupTestKey(19), nil }, Storage: func(context.Context, string) (backupv2.Store, error) { return st, nil }, AcquireLease: testSyntheticPermit, Admitted: func() bool { return true }, Limits: l, TransfersApproved: true, SiteOrigin: origin})
	if e != nil {
		t.Fatal(e)
	}
	defer svc.Close()
	if e = svc.StartAfterPromotion(); e != nil {
		t.Fatal(e)
	}
	r := gin.New()
	g := r.Group("/api")
	gate := func(c *gin.Context) bool { v, _ := c.Cookie("qa_fixture"); return v == "admin" }
	registerDatabaseOverview(g, func() (*sql.DB, bool) { return src, true }, gate)
	registerSecureBackupRoutes(g, svc, gate)
	g.GET("/system/status", func(c *gin.Context) {
		c.JSON(200, gin.H{"admin_exists": true, "ready": true, "authenticated": true, "is_admin": true, "setup_complete": true})
	})
	g.GET("/settings/user", func(c *gin.Context) {
		c.JSON(200, gin.H{"username": "fixture", "is_admin": true, "theme": "light", "language": "vi"})
	})
	g.GET("/settings/admin", func(c *gin.Context) { c.JSON(200, gin.H{"admin_username": "fixture"}) })
	g.GET("/tasks", func(c *gin.Context) { c.JSON(200, gin.H{"tasks": gin.H{}}) })
	dist, _ := filepath.Abs(filepath.Join("..", "web-next", "dist"))
	r.Static("/assets", filepath.Join(dist, "assets"))
	r.NoRoute(func(c *gin.Context) {
		if c.Request.URL.Path != "/settings" && c.Request.URL.Path != "/v2/settings" {
			c.Status(404)
			return
		}
		http.SetCookie(c.Writer, &http.Cookie{Name: "qa_fixture", Value: "admin", Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
		http.SetCookie(c.Writer, &http.Cookie{Name: csrfCookieName, Value: "synthetic", Path: "/", SameSite: http.SameSiteStrictMode})
		c.File(filepath.Join(dist, "index.html"))
	})
	ts.Config.Handler = r
	ts.Start()
	defer ts.Close()
	u, _ := url.Parse(ts.URL)
	if u.Host != ts.Listener.Addr().String() {
		t.Fatal("fixture origin")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", driver, origin)
	out, e := cmd.CombinedOutput()
	if e != nil {
		t.Fatalf("browser failed %s: %s", e, out)
	}
	t.Log(string(out))
	k, e := control.KeyStatus(ctx)
	if e != nil || !k.Verified || k.Automatic {
		t.Fatal("enrollment or auto state invalid")
	}
	rows, e := control.List(ctx, 0, "", 5)
	if e != nil || len(rows) != 1 || rows[0].Phase != "committed" || rows[0].Summary == nil || rows[0].Summary.PartCount < 2 || rows[0].ValidatedAt <= 0 || len(st.objects) < 3 {
		t.Fatal("no real encrypted multipart backup and independent restore evidence")
	}
}
