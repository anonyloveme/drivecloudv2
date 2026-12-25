package api

import (
	"encoding/json"
	"errors"
	"github.com/gin-gonic/gin"
	"net/http"
	"net/http/httptest"
	"telecloud/tgclient"
	"testing"
)

type rejectBackupBody struct{ reads int }

func (b *rejectBackupBody) Read(_ []byte) (int, error) {
	b.reads++
	return 0, errors.New("body must not be parsed")
}
func (b *rejectBackupBody) Close() error { return nil }
func TestLegacyBackupRoutesRejectBeforeBody(t *testing.T) {
	h := &Handler{}
	for _, admin := range []bool{false, true} {
		r := gin.New()
		r.Use(func(c *gin.Context) { c.Set("is_admin", admin); c.Next() })
		r.GET("/backup", h.handleGetBackupStatus)
		r.POST("/backup", h.handlePostBackup)
		r.POST("/backup/toggle", h.handlePostBackupToggle)
		r.POST("/restore", h.handlePostRestore)
		for _, path := range []string{"/backup", "/backup/toggle", "/restore"} {
			body := &rejectBackupBody{}
			req := httptest.NewRequest(http.MethodPost, path, body)
			req.Header.Set("Content-Type", "multipart/form-data; boundary=test")
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			want := http.StatusForbidden
			if admin {
				want = http.StatusServiceUnavailable
			}
			if w.Code != want || body.reads != 0 || w.Header().Get("Cache-Control") != "private, no-store" {
				t.Fatalf("route %s status %d body reads %d", path, w.Code, body.reads)
			}
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/backup", nil))
		if admin {
			var s tgclient.BackupInfo
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &s) != nil || s.Enabled || s.SafeAvailable || s.Status != tgclient.BackupSafetyStatus {
				t.Fatal("wrong admin disabled status")
			}
		} else if w.Code != 403 {
			t.Fatal("non-admin status leaked")
		}
	}
}
