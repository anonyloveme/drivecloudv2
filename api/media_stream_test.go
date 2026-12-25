package api

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"telecloud/config"
	"telecloud/database"
)

func TestMediaOwnerStreamCommittedScopeAndRange(t *testing.T) {
	initShareScopeTestDB(t)
	msg, zero := 123, 0
	own := addShareScopeFixture(t, "fixture.mp4", "/", "alice", false, 10, &msg, nil)
	foreign := addShareScopeFixture(t, "foreign.mp4", "/", "bob", false, 10, &msg, nil)
	deleted := addShareScopeFixture(t, "deleted.mp4", "/", "alice", false, 10, &msg, nil)
	pending := addShareScopeFixture(t, "pending.mp4", "/", "alice", false, 10, nil, nil)
	uncommitted := addShareScopeFixture(t, "uncommitted.mp4", "/", "alice", false, 10, &zero, nil)
	folder := addShareScopeFixture(t, "folder", "/", "alice", true, 0, &msg, nil)
	if _, e := database.DB.Exec("UPDATE files SET deleted_at=? WHERE id=?", time.Now(), deleted); e != nil {
		t.Fatal(e)
	}
	h := &Handler{}
	r := gin.New()
	calls := 0
	r.GET("/api/files/:id/stream", func(c *gin.Context) {
		c.Set("username", c.GetHeader("X-Synthetic-Owner"))
		h.streamOwnedMedia(c, func(req *http.Request, w http.ResponseWriter, f database.File, _ *config.Config) error {
			calls++
			if f.ID != own || f.Owner != "alice" {
				t.Fatal("unauthorized file reached storage")
			}
			http.ServeContent(w, req, f.Filename, f.CreatedAt, bytes.NewReader([]byte("0123456789")))
			return nil
		})
	})
	req := func(id int, owner, rg string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		q := httptest.NewRequest("GET", "/api/files/"+strconv.Itoa(id)+"/stream", nil)
		q.Header.Set("X-Synthetic-Owner", owner)
		if rg != "" {
			q.Header.Set("Range", rg)
		}
		r.ServeHTTP(w, q)
		return w
	}
	for _, id := range []int{foreign, deleted, pending, uncommitted, folder} {
		if w := req(id, "alice", "bytes=0-1"); w.Code != 404 {
			t.Fatalf("uncommitted/deleted/foreign %d status %d", id, w.Code)
		}
	}
	if w := req(own, "bob", ""); w.Code != 404 {
		t.Fatal("other account received owner file")
	}
	if w := req(own, "", ""); w.Code != 401 {
		t.Fatal("missing auth context accepted")
	}
	if calls != 0 {
		t.Fatal("denied requests attempted storage")
	}
	w := req(own, "alice", "bytes=3-6")
	if w.Code != 206 || w.Body.String() != "3456" || w.Header().Get("Content-Range") != "bytes 3-6/10" || w.Header().Get("Content-Type") != "video/mp4" || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") || !strings.Contains(strings.Join(w.Header().Values("Vary"), ","), "Cookie") || calls != 1 {
		t.Fatalf("owner range failed status=%d", w.Code)
	}
}

func TestMediaStorageFailureBeforeResponseIsSanitized(t *testing.T) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("GET", "/", nil)
	ownerMediaHeaders(c)
	c.Header("Content-Type", "video/mp4")
	c.Header("Content-Length", "100")
	c.Header("Content-Range", "bytes 0-99/100")
	c.Header("Content-Disposition", "inline; filename=fixture")
	c.Writer.Header().Add("Set-Cookie", "dl_started=1; Path=/")
	c.Writer.Header().Add("Set-Cookie", "other=retained; Path=/")
	serveMediaResponse(c, database.File{}, nil, func(*http.Request, http.ResponseWriter, database.File, *config.Config) error {
		return errors.New("secret remote location")
	})
	if w.Code != 503 || w.Header().Get("Content-Range") != "" || w.Header().Get("Content-Disposition") != "" || strings.Join(w.Header().Values("Set-Cookie"), ",") != "other=retained; Path=/" || strings.Contains(w.Body.String(), "secret") || !strings.Contains(w.Body.String(), "media_storage_unavailable") || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
		t.Fatal("unsafe error response")
	}
}

func TestMediaPublicStreamExpiryPasswordAndStorageFailure(t *testing.T) {
	initShareScopeTestDB(t)
	msg := 123
	normal, protected, expired, deleted := "normal-fixture", "protected-fixture", "expired-fixture", "deleted-fixture"
	addShareScopeFixture(t, "fixture.mkv", "/", "alice", false, 10, &msg, &normal)
	protectedID := addShareScopeFixture(t, "protected.mp4", "/", "alice", false, 10, &msg, &protected)
	expiredID := addShareScopeFixture(t, "expired.mp4", "/", "alice", false, 10, &msg, &expired)
	deletedID := addShareScopeFixture(t, "deleted.mp4", "/", "alice", false, 10, &msg, &deleted)
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{"UPDATE files SET share_password=? WHERE id=?", []any{"opaque-hash", protectedID}},
		{"UPDATE files SET share_expires_at=? WHERE id=?", []any{time.Now().Add(-time.Hour), expiredID}},
		{"UPDATE files SET deleted_at=? WHERE id=?", []any{time.Now(), deletedID}},
	} {
		if _, e := database.DB.Exec(q.sql, q.args...); e != nil {
			t.Fatal(e)
		}
	}
	r := gin.New()
	h := &Handler{}
	r.GET("/s/:token/stream", h.handleStreamSharedFile)
	for _, tt := range []struct {
		token  string
		status int
	}{{normal, 503}, {protected, 403}, {expired, 410}, {deleted, 404}} {
		w := httptest.NewRecorder()
		q := httptest.NewRequest("GET", "/s/"+tt.token+"/stream", nil)
		q.Header.Set("Range", "bytes=0-5")
		r.ServeHTTP(w, q)
		if w.Code != tt.status || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") || strings.Contains(w.Body.String(), tt.token) {
			t.Fatalf("public guard failed status=%d want=%d", w.Code, tt.status)
		}
	}
}
func TestMediaActivePrivateDocumentSandbox(t *testing.T) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	ownerMediaHeaders(c)
	streamDocumentSecurity(c, database.File{Filename: "synthetic.svg"})
	if !strings.Contains(w.Header().Get("Content-Security-Policy"), "sandbox") || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") || w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("active stream not sandboxed")
	}
}
