package api

import (
	"bytes"
	"encoding/json"
	"github.com/gin-gonic/gin"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"telecloud/config"
	"telecloud/database"
	"telecloud/tgclient"
	"testing"
	"time"
)

func TestSetupQRLeasePrivacy(t *testing.T) {
	dir := t.TempDir()
	if e := database.InitDB("sqlite", filepath.Join(dir, "db"), ""); e != nil {
		t.Fatal(e)
	}
	defer database.CloseDB()
	gin.SetMode(gin.TestMode)
	h := NewHandler(&config.Config{}, nil, nil, nil)
	router := gin.New()
	owner := setupAuthMiddleware()
	csrf := csrfMiddleware()
	// Actual lease policy, status and PNG rendering. Telegram token supplied
	// from a synthetic stub, no network or credentials are used.
	router.POST("/config", csrf, owner, h.setupLease.gate(true, false, false), func(c *gin.Context) { c.Status(200) })
	router.POST("/qr", csrf, owner, h.setupLease.gate(true, true, false), func(c *gin.Context) {
		wa := tgclient.NewWebAuth()
		wa.SetState("qr_ready")
		wa.SetQRURL("tg://login?token=synthetic-never-log")
		tgclient.ActiveWebAuth = wa
		c.Status(200)
	})
	router.GET("/status", owner, h.setupLease.gate(false, false, true), h.handleSetupTGStatus)
	router.GET("/image", owner, h.setupLease.gate(false, false, true), h.handleSetupTGQRImage)
	router.POST("/cancel", csrf, owner, h.setupLease.gate(false, false, true), h.handleSetupTGCancel)
	router.POST("/admin", csrf, h.setupLease.guardAdminCreation(), func(c *gin.Context) { c.Status(200) })
	defer func() { tgclient.ActiveWebAuth = nil }()
	request := func(method, url, lease, account string, withCSRF bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, url, nil)
		if lease != "" {
			req.AddCookie(&http.Cookie{Name: setupCookieName, Value: lease})
		}
		if account != "" {
			req.AddCookie(&http.Cookie{Name: "session_token", Value: account})
		}
		if withCSRF {
			req.AddCookie(&http.Cookie{Name: csrfCookieName, Value: "fixture"})
			req.Header.Set(csrfHeaderName, "fixture")
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	checks := 0
	expect := func(rec *httptest.ResponseRecorder, n int) {
		t.Helper()
		checks++
		if rec.Code != n {
			t.Fatalf("status: got %d want %d", rec.Code, n)
		}
	}
	getLease := func(rec *httptest.ResponseRecorder) string {
		t.Helper()
		for _, c := range rec.Result().Cookies() {
			if c.Name == setupCookieName {
				if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || len(c.Value) < 64 {
					t.Fatal("insecure lease")
				}
				return c.Value
			}
		}
		t.Fatal("no lease")
		return ""
	}
	expect(request("GET", "/status", "", "", false), 403)
	expect(request("GET", "/image", "", "", false), 403)
	expect(request("POST", "/config", "", "", false), 403)
	rec := request("POST", "/config", "", "", true)
	expect(rec, 200)
	lease := getLease(rec)
	expect(request("GET", "/status", lease, "", false), 403) // not begun
	expect(request("POST", "/qr", "", "", true), 403)
	expect(request("POST", "/config", "", "", true), 403)
	expect(request("POST", "/admin", "", "", true), 403)
	expect(request("POST", "/qr", lease, "", true), 200)
	expect(request("GET", "/status", "", "", false), 403)
	expect(request("GET", "/image", "", "", false), 403)
	expect(request("GET", "/image", "forged", "", false), 403)
	expect(request("POST", "/cancel", "", "", true), 403)
	rec = request("GET", "/status", lease, "", false)
	expect(rec, 200)
	if strings.Contains(rec.Body.String(), "synthetic-never-log") || strings.Contains(rec.Body.String(), "tg://") || !strings.Contains(rec.Body.String(), `"qr_url":"1"`) {
		t.Fatal("status exposed secret or incorrect revision")
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("status cache policy")
	}
	rec = request("GET", "/image", lease, "", false)
	expect(rec, 200)
	if !bytes.HasPrefix(rec.Body.Bytes(), []byte{0x89, 'P', 'N', 'G'}) || rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Cross-Origin-Resource-Policy") != "same-origin" {
		t.Fatal("invalid QR PNG or cache/CORP")
	}
	// QR success status from same setup browser.
	tgclient.ActiveWebAuth.SetState("success")
	rec = request("GET", "/status", lease, "", false)
	expect(rec, 200)
	var status map[string]any
	json.Unmarshal(rec.Body.Bytes(), &status)
	if status["authorized"] != true {
		t.Fatal("success not recognized")
	}
	// Owner admin created after setup; lease still must be presented with admin session.
	if e := database.SetSetting("admin_username", "owner"); e != nil {
		t.Fatal(e)
	}
	s1, _ := database.CreateSession("owner")
	expect(request("GET", "/image", lease, "", false), 403)
	expect(request("GET", "/status", "", s1, false), 403)
	expect(request("GET", "/status", lease, s1, false), 200)
	// Once admin exists a new setup lease is bound to one exact owner login.
	h.setupLease.mu.Lock()
	h.setupLease.expires = time.Now().Add(-time.Second)
	h.setupLease.mu.Unlock()
	rec = request("POST", "/config", "", s1, true)
	expect(rec, 200)
	lease2 := getLease(rec)
	expect(request("GET", "/status", lease2, s1, false), 403)
	s2, _ := database.CreateSession("owner")
	expect(request("POST", "/qr", lease2, s2, true), 403)
	expect(request("POST", "/qr", lease2, s1, true), 200)
	expect(request("POST", "/cancel", lease2, s1, true), 200)
	rec = request("GET", "/status", lease2, s1, false)
	expect(rec, 200)
	if !strings.Contains(rec.Body.String(), "USER_CANCELLED") || strings.Contains(rec.Body.String(), "tg://") {
		t.Fatal("cancel status unsafe")
	}
	expect(request("GET", "/image", lease2, s1, false), 404)
	t.Logf("PASS %d explicit HTTP checks + lease cookies, PNG and no raw token", checks)
}
