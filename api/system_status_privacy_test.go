package api

import (
	"encoding/json"
	"html/template"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"telecloud/config"
	"telecloud/database"
	"telecloud/tgclient"
	"testing"
	"testing/fstest"
	"time"

	"github.com/gin-gonic/gin"
)

// Synthetic values deliberately differ from real configuration. Never open a
// production database or contact Telegram in these tests.
const privateSetupFixtureGroup = "-1009999000012345"
const privateSetupFixtureAPIID = "987650001"

func setupPrivacyRequest(r http.Handler, method, path, account, lease string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	if account != "" {
		req.AddCookie(&http.Cookie{Name: "session_token", Value: account})
	}
	if lease != "" {
		req.AddCookie(&http.Cookie{Name: setupCookieName, Value: lease})
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}
func setupStatusBody(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	if rec.Code != 200 {
		t.Fatalf("status response code=%d", rec.Code)
	}
	var result map[string]any
	if json.Unmarshal(rec.Body.Bytes(), &result) != nil {
		t.Fatal("status not JSON")
	}
	if !strings.Contains(rec.Header().Get("Cache-Control"), "no-store") ||
		!strings.Contains(rec.Header().Get("Cache-Control"), "private") ||
		!strings.Contains(strings.Join(rec.Header().Values("Vary"), ","), "Cookie") ||
		rec.Header().Get("Cross-Origin-Resource-Policy") != "same-origin" {
		t.Fatal("metadata caching/origin policy missing")
	}
	for _, k := range []string{"authorized", "ready", "running", "admin_exists", "authenticated", "is_admin", "setup_complete", "has_default_api"} {
		if _, ok := result[k].(bool); !ok {
			t.Fatalf("required public boolean missing: %s", k)
		}
	}
	return result
}
func assertNoPrivateStatus(t *testing.T, body map[string]any) {
	t.Helper()
	// Explicit allowlist, rather than testing one previously exposed field.
	if len(body) != 8 {
		t.Fatal("public status contains non-public fields")
	}
	for _, k := range []string{"log_group_id", "storage_total", "storage_free", "api_id", "api_hash", "bot_tokens", "admin_username", "s3_secret_key", "upload_api_key"} {
		if _, ok := body[k]; ok {
			t.Fatal("private status metadata exposed")
		}
	}
}
func openSyntheticSetupPrivacyDB(t *testing.T) {
	t.Helper()
	if err := database.InitDB("sqlite", filepath.Join(t.TempDir(), "db"), ""); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.CloseDB() })
	// Plain synthetic API ID fixture avoids invoking the real master key loader.
	if _, err := database.DB.Exec("INSERT INTO settings(key,value) VALUES(?,?)", "api_id", privateSetupFixtureAPIID); err != nil {
		t.Fatal(err)
	}
}

func TestPublicSystemStatusAndLegacySetupPrivacy(t *testing.T) {
	openSyntheticSetupPrivacyDB(t)
	previousReady := tgclient.IsSystemReady()
	tgclient.SetSystemReady(false)
	t.Cleanup(func() { tgclient.SetSystemReady(previousReady) })
	if err := database.SetSetting("admin_username", "fixture-owner"); err != nil {
		t.Fatal(err)
	}
	owner, err := database.CreateSession("fixture-owner")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = database.DB.Exec("INSERT INTO child_accounts(username,password_hash) VALUES('fixture-child','fixture-hash')"); err != nil {
		t.Fatal(err)
	}
	child, err := database.CreateSession("fixture-child")
	if err != nil {
		t.Fatal(err)
	}
	expired, err := database.CreateSession("fixture-owner")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = database.DB.Exec("UPDATE sessions SET expires_at=? WHERE token=?", time.Now().Add(-time.Hour), expired); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{LogGroupID: privateSetupFixtureGroup, Version: "fixture"}
	// Exercise the actual registered routes and actual legacy template sources.
	r := SetupRouter(cfg, fstest.MapFS{"index.html": {Data: []byte("<html>synthetic SPA</html>")}}, os.DirFS("../web"), nil, nil)
	for _, tc := range []struct {
		name, session string
		authed        bool
	}{
		{"anonymous", "", false}, {"forged", "forged-fixture", false}, {"expired", expired, false}, {"child", child, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := setupStatusBody(t, setupPrivacyRequest(r, "GET", "/api/system/status", tc.session, "forged-lease"))
			assertNoPrivateStatus(t, body)
			if body["admin_exists"] != true || body["authenticated"] != tc.authed || body["is_admin"] != false {
				t.Fatal("public auth/routing contract incorrect")
			}
			page := setupPrivacyRequest(r, "GET", "/setup", tc.session, "forged-lease")
			if page.Code != http.StatusFound || page.Header().Get("Location") != "/v2/login" ||
				strings.Contains(page.Body.String(), privateSetupFixtureGroup) || strings.Contains(page.Body.String(), privateSetupFixtureAPIID) {
				t.Fatal("legacy setup leaked private input or failed permission gate")
			}
			if !strings.Contains(page.Header().Get("Cache-Control"), "no-store") {
				t.Fatal("legacy response cacheable")
			}
		})
	}
	ownerStatus := setupStatusBody(t, setupPrivacyRequest(r, "GET", "/api/system/status", owner, ""))
	if ownerStatus["is_admin"] != true || ownerStatus["log_group_id"] != privateSetupFixtureGroup {
		t.Fatal("admin metadata contract lost")
	}
	if _, ok := ownerStatus["storage_total"].(float64); !ok {
		t.Fatal("admin disk stats missing")
	}
	if _, ok := ownerStatus["storage_free"].(float64); !ok {
		t.Fatal("admin disk stats missing")
	}
	page := setupPrivacyRequest(r, "GET", "/setup", owner, "")
	if page.Code != 200 || !strings.Contains(page.Body.String(), privateSetupFixtureGroup) || !strings.Contains(page.Body.String(), privateSetupFixtureAPIID) {
		t.Fatalf("admin legacy setup resume unavailable (status=%d)", page.Code)
	}
}

func TestFreshSetupStatusMetadataBoundToExactLease(t *testing.T) {
	openSyntheticSetupPrivacyDB(t)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.SetHTMLTemplate(template.Must(template.ParseFS(os.DirFS("../web"), "templates/*")))
	r.Use(setupCheckMiddleware())
	h := NewHandler(&config.Config{LogGroupID: privateSetupFixtureGroup}, nil, nil, nil)
	r.GET("/api/system/status", h.handleSystemStatus)
	r.GET("/setup", h.handleGetSetup)
	const ownGroup = "-1009988000054321"
	const ownAPIID = "987650002"
	const otherGroup = "-1009977000098765"
	// Stub only the actual Telegram calls; lease gate/header/token recording
	// and metadata endpoints are the real implementation.
	claim := h.setupLease.gate(true, false, false)
	write := h.setupLease.gate(false, false, false)
	r.POST("/api/setup/test-claim", setupAuthMiddleware(), claim, func(c *gin.Context) { c.Status(200) })
	r.POST("/api/setup/test-own-values", setupAuthMiddleware(), write, func(c *gin.Context) {
		api, group := ownAPIID, ownGroup
		h.setupLease.rememberSetupMetadata(c, &api, &group)
		c.Status(200)
	})
	r.POST("/api/setup/test-new-value", setupAuthMiddleware(), write, func(c *gin.Context) {
		group := otherGroup
		h.setupLease.rememberSetupMetadata(c, nil, &group)
		c.Status(200)
	})
	getLease := func() string {
		rec := setupPrivacyRequest(r, "POST", "/api/setup/test-claim", "", "")
		if rec.Code != 200 {
			t.Fatal("fresh lease not granted")
		}
		for _, c := range rec.Result().Cookies() {
			if c.Name == setupCookieName {
				return c.Value
			}
		}
		t.Fatal("missing setup cookie")
		return ""
	}
	denied := func(lease string) {
		t.Helper()
		b := setupStatusBody(t, setupPrivacyRequest(r, "GET", "/api/system/status", "", lease))
		assertNoPrivateStatus(t, b)
		page := setupPrivacyRequest(r, "GET", "/setup", "", lease)
		if page.Code != 200 || !strings.Contains(page.Header().Get("Cache-Control"), "no-store") {
			t.Fatal("fresh legacy wizard unavailable")
		}
		for _, s := range []string{privateSetupFixtureAPIID, privateSetupFixtureGroup, ownGroup, ownAPIID, otherGroup} {
			if strings.Contains(page.Body.String(), s) {
				t.Fatal("fresh unrelated lease learned stored/other lease metadata")
			}
		}
	}
	denied("")
	denied("forged")
	lease := getLease()
	// A newly claimed lease has no access to stale values from an earlier run.
	denied(lease)
	if rec := setupPrivacyRequest(r, "POST", "/api/setup/test-own-values", "", lease); rec.Code != 200 {
		t.Fatal("record own metadata failed")
	}
	own := setupStatusBody(t, setupPrivacyRequest(r, "GET", "/api/system/status", "", lease))
	if own["log_group_id"] != ownGroup || len(own) != 9 {
		t.Fatal("same-browser lease does not resume group")
	}
	page := setupPrivacyRequest(r, "GET", "/setup", "", lease)
	if page.Code != 200 || !strings.Contains(page.Body.String(), ownGroup) || !strings.Contains(page.Body.String(), ownAPIID) || strings.Contains(page.Body.String(), privateSetupFixtureGroup) || strings.Contains(page.Body.String(), privateSetupFixtureAPIID) {
		t.Fatal("legacy own lease metadata not correctly scoped")
	}
	denied("")
	denied("forged")
	h.setupLease.mu.Lock()
	h.setupLease.expires = time.Now().Add(-time.Second)
	h.setupLease.mu.Unlock()
	denied(lease)
	lease2 := getLease()
	denied(lease2)
	if rec := setupPrivacyRequest(r, "POST", "/api/setup/test-new-value", "", lease); rec.Code != 403 {
		t.Fatal("stale lease can overwrite new lease")
	}
	if rec := setupPrivacyRequest(r, "POST", "/api/setup/test-new-value", "", lease2); rec.Code != 200 {
		t.Fatal("new lease could not set own value")
	}
	own2 := setupStatusBody(t, setupPrivacyRequest(r, "GET", "/api/system/status", "", lease2))
	if own2["log_group_id"] != otherGroup || len(own2) != 9 {
		t.Fatal("new lease own metadata incorrect")
	}
	denied(lease)
	// Once an admin exists, even the pre-admin setup lease ceases to authorize
	// anonymous metadata reads.
	if err := database.SetSetting("admin_username", "fixture-owner"); err != nil {
		t.Fatal(err)
	}
	assertNoPrivateStatus(t, setupStatusBody(t, setupPrivacyRequest(r, "GET", "/api/system/status", "", lease2)))
	if rec := setupPrivacyRequest(r, "GET", "/setup", "", lease2); rec.Code != 302 {
		t.Fatal("pre-admin lease bypassed new admin gate")
	}
	if _, err := database.DB.Exec("DROP TABLE settings"); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/system/status", "/setup"} {
		rec := setupPrivacyRequest(r, "GET", path, "", lease2)
		if rec.Code != 503 || strings.Contains(rec.Body.String(), otherGroup) || strings.Contains(rec.Body.String(), privateSetupFixtureGroup) {
			t.Fatal("database failure did not fail closed")
		}
	}
}
