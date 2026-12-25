package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"telecloud/tgclient"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestTaskSnapshotKnownIDsOwnerBoundary(t *testing.T) {
	const owner = "qa-owned-task-endpoint"
	const done, failed, other, active = "qa-endpoint-done", "qa-endpoint-failed", "qa-endpoint-other", "qa-endpoint-active"
	tgclient.TaskMutex.Lock()
	tgclient.UploadTasks[done] = &tgclient.UploadStatus{Owner: owner, Status: "done", Phase: "telegram_upload", FileID: 42}
	tgclient.UploadTasks[failed] = &tgclient.UploadStatus{Owner: owner, Status: "error"}
	tgclient.UploadTasks[other] = &tgclient.UploadStatus{Owner: "other-qa", Status: "done", FileID: 99}
	tgclient.UploadTasks[active] = &tgclient.UploadStatus{Owner: owner, Status: "telegram"}
	tgclient.TaskMutex.Unlock()
	t.Cleanup(func() {
		tgclient.TaskMutex.Lock()
		defer tgclient.TaskMutex.Unlock()
		for _, id := range []string{done, failed, other, active} {
			delete(tgclient.UploadTasks, id)
		}
	})
	r := gin.New()
	h := &Handler{}
	r.GET("/api/tasks", func(c *gin.Context) { c.Set("username", owner); h.handleGetTasks(c) })
	request := func(url string, expected int) map[string]*tgclient.UploadStatus {
		t.Helper()
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, url, nil))
		if w.Code != expected {
			t.Fatalf("%s = %d: %s", url, w.Code, w.Body.String())
		}
		if expected != 200 {
			return nil
		}
		if w.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatal("task status can be cached")
		}
		var data struct {
			Tasks map[string]*tgclient.UploadStatus
		}
		if err := json.Unmarshal(w.Body.Bytes(), &data); err != nil {
			t.Fatal(err)
		}
		return data.Tasks
	}
	if got := request("/api/tasks", 200); len(got) != 1 || got[active] == nil {
		t.Fatal("active-only compatibility lost")
	}
	if got := request("/api/tasks?known="+done+","+other, 200); len(got) != 2 || got[done] == nil || got[done].FileID != 42 || got[active] == nil || got[other] != nil || got[failed] != nil {
		t.Fatal("known task scope/terminal snapshot incorrect")
	}
	request("/api/tasks?known=invalid%2Fid", 400)
	request("/api/tasks?known="+strings.Repeat("id,", 32)+"id", 400)
}

func TestGeneratedUploadExpectedOwnerRejectsBeforeMultipartParsing(t *testing.T) {
	r := gin.New()
	h := &Handler{}
	r.POST("/api/upload", func(c *gin.Context) { c.Set("username", "qa-tài-khoản"); h.handlePostUpload(c) })
	cases := []struct {
		name   string
		values []string
		want   int
	}{
		{"ordinary legacy", nil, 400},
		{"matching encoded owner", []string{"qa-t%C3%A0i-kho%E1%BA%A3n"}, 400},
		{"other session", []string{"other-owner"}, 403},
		{"duplicate header", []string{"qa-t%C3%A0i-kho%E1%BA%A3n", "other-owner"}, 403},
		{"malformed encoding", []string{"%ZZ"}, 403},
		{"empty header", []string{""}, 403},
		{"oversized header", []string{strings.Repeat("x", 1025)}, 403},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/api/upload", nil) // no multipart body on purpose
			for _, value := range tt.values {
				req.Header.Add("X-DriveCloud-Upload-Owner", value)
			}
			r.ServeHTTP(w, req)
			if w.Code != tt.want {
				t.Fatalf("status=%d, want %d, %s", w.Code, tt.want, w.Body.String())
			}
			if tt.want == 403 && !strings.Contains(w.Body.String(), "upload_owner_changed") {
				t.Fatal("wrong error")
			}
		})
	}
}
