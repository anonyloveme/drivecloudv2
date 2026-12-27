package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"github.com/gin-gonic/gin"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"telecloud/config"
	"testing"
)

func TestDatabaseOverviewUsesReadOnlyAggregateNoSensitiveDetails(t *testing.T) {
	db := syntheticAPISource(t)
	r := gin.New()
	g := r.Group("/api")
	var calls atomic.Int64
	registerDatabaseOverview(g, func() (*sql.DB, bool) { calls.Add(1); return db, true }, func(c *gin.Context) bool { return c.GetHeader("X-Test-Role") == "admin" })
	type testcase struct {
		method, path, role string
		csrf               bool
		want               int
	}
	for _, c := range []testcase{{"GET", "status", "child", false, 403}, {"POST", "check", "", true, 403}, {"POST", "check", "admin", false, 403}, {"GET", "status", "admin", false, 200}, {"POST", "check", "admin", true, 200}} {
		req := httptest.NewRequest(c.method, "http://localhost/api/settings/database/"+c.path, nil)
		req.Header.Set("X-Test-Role", c.role)
		if c.csrf {
			req.AddCookie(&http.Cookie{Name: csrfCookieName, Value: "synthetic"})
			req.Header.Set(csrfHeaderName, "synthetic")
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != c.want || w.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("%s %s status %d", c.method, c.path, w.Code)
		}
		if w.Code == 200 {
			var data map[string]any
			if json.Unmarshal(w.Body.Bytes(), &data) != nil {
				t.Fatal("invalid result")
			}
			if c.path == "check" && data["result"] != "ok" {
				t.Fatal("no verified check")
			}
			if c.path == "status" && (data["connected"] != true || data["engine"] != "sqlite" || data["database_bytes"].(float64) <= 0) {
				t.Fatal("missing aggregate")
			}
		}
		if strings.Contains(w.Body.String(), "fake-") || strings.Contains(w.Body.String(), "settings") || strings.Contains(w.Body.String(), "Temp") {
			t.Fatal("sensitive data or paths in reply")
		}
	}
	if calls.Load() != 2 {
		t.Fatal("unauthorized request consulted database")
	}
}
func TestSecureBackupRuntimeRefLazyClose(t *testing.T) {
	ref := NewSecureBackupRuntimeRef(context.Background(), nil)
	var calls atomic.Int64
	ref.create = func(context.Context, *config.Config) (*SecureBackupService, error) { calls.Add(1); return nil, nil }
	if calls.Load() != 0 {
		t.Fatal("touched before first request")
	}
	if ref.get() != nil || calls.Load() != 1 {
		t.Fatal("unexpected reference")
	}
	if e := ref.Close(); e != nil {
		t.Fatal(e)
	}
	ref.get()
	if calls.Load() != 1 {
		t.Fatal("reopened after drain")
	}
}
