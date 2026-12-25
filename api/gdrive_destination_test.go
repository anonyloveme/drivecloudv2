package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func driveDestinationRequest(t *testing.T, user string, admin bool, dest string, want int) (string, map[string]any) {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"destination_only": true, "path": dest})
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/gdrive/import", strings.NewReader(string(body)))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("username", user)
	c.Set("is_admin", admin)
	h := &Handler{}
	h.handlePostGDriveImport(c)
	if w.Code != want {
		t.Fatalf("destination %s status=%d want=%d body=%s", dest, w.Code, want, w.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return w.Body.String(), out
}
func TestGoogleDestinationEmptyFolderOwnerMetadata(t *testing.T) {
	homeFixture(t)
	homeExec(t, "INSERT INTO files (filename,path,owner,is_folder,size) VALUES ('Empty','/','admin',1,0),('Owned','/','admin',1,0),('Nested','/Owned','admin',1,0),('Foreign','/','bob',1,0),('AliceFolder','/alice','alice',1,0),('Other','/alice','bob',1,0),('alice','/','admin',1,0),('orphan-child','/alice/missing','alice',1,0)")
	homeExec(t, "INSERT INTO files (filename,path,owner,is_folder,size,message_id,share_token) VALUES ('fixture-private.bin','/Owned','admin',0,4,101,'fixture-private-token')")
	homeExec(t, "INSERT INTO files (filename,path,owner,is_folder,size,deleted_at) VALUES ('Deleted','/','admin',1,0,CURRENT_TIMESTAMP)")
	// Reproduce the old JSON contract from the actual generic endpoint.
	oldW := httptest.NewRecorder()
	oldC, _ := gin.CreateTestContext(oldW)
	oldC.Request = httptest.NewRequest(http.MethodGet, "/api/files?path=%2FEmpty", nil)
	oldC.Set("username", "admin")
	oldC.Set("is_admin", true)
	(&Handler{}).handleGetFiles(oldC)
	if oldW.Code != 200 || !strings.Contains(oldW.Body.String(), `"files":null`) {
		t.Fatalf("expected legacy empty-array/null reproduction: %d %s", oldW.Code, oldW.Body.String())
	}
	raw, out := driveDestinationRequest(t, "admin", true, "/Empty", 200)
	if out["path"] != "/Empty" || !strings.Contains(raw, `"folders":[]`) {
		t.Fatalf("existing empty folder not valid: %s", raw)
	}
	raw, out = driveDestinationRequest(t, "admin", true, "/", 200)
	if out["path"] != "/" || !strings.Contains(raw, `"filename":"Empty"`) || strings.Contains(raw, `"filename":"Foreign"`) || strings.Contains(raw, `"filename":"alice"`) {
		t.Fatalf("admin folder projection incorrect: %s", raw)
	}
	raw, out = driveDestinationRequest(t, "admin", true, "/Owned", 200)
	if !strings.Contains(raw, `"filename":"Nested"`) || strings.Contains(raw, "fixture-private") || strings.Contains(raw, "share_token") {
		t.Fatalf("ordinary file metadata leaked: %s", raw)
	}
	raw, out = driveDestinationRequest(t, "alice", false, "/AliceFolder", 200)
	if out["path"] != "/AliceFolder" || !strings.Contains(raw, `"folders":[]`) {
		t.Fatalf("child empty root not mapped to visible path: %s", raw)
	}
	raw, _ = driveDestinationRequest(t, "bob", false, "/", 200)
	if !strings.Contains(raw, `"folders":[]`) {
		t.Fatalf("empty account root not valid: %s", raw)
	}
	for _, p := range []string{"/missing", "/Deleted", "/Foreign", "/Owned/fixture-private.bin"} {
		driveDestinationRequest(t, "admin", true, p, 404)
	}
	driveDestinationRequest(t, "admin", true, "/alice", 403)
	driveDestinationRequest(t, "alice", false, "/Other", 404)
	driveDestinationRequest(t, "alice", false, "/missing/orphan-child", 404)
	driveDestinationRequest(t, "admin", true, "/../Empty", 400)
	driveDestinationRequest(t, "", false, "/", 401)
}
func TestGoogleEmptySourceRootAndTruthfulCompletion(t *testing.T) {
	d := mockDrive(func(r *http.Request) (int, string, string) {
		if strings.HasSuffix(r.URL.Path, "/"+rootID) {
			return 200, `{"id":"` + rootID + `","name":"Empty","mimeType":"application/vnd.google-apps.folder"}`, "application/json"
		}
		return 200, `{"files":[]}`, "application/json"
	})
	plan, err := d.plan(context.Background(), driveRef{ID: rootID}, 10)
	if err != nil || plan.Kind != "folder" || len(plan.Folders) != 1 || len(plan.Files) != 0 || plan.Skipped != 0 {
		t.Fatalf("empty root plan missing: %+v %v", plan, err)
	}
	if status, _, _ := driveFinalResult(driveImportCounts{Folders: 1}, 1, false); status != "done" {
		t.Fatal("created empty source root should be complete")
	}
	if status, _, _ := driveFinalResult(driveImportCounts{}, 1, false); status == "done" {
		t.Fatal("unprocessed empty root falsely complete")
	}
	if status, _, _ := driveFinalResult(driveImportCounts{}, 0, false); status == "done" {
		t.Fatal("empty no-op falsely complete")
	}
	if status, _, _ := driveFinalResult(driveImportCounts{Folders: 1}, 1, true); status == "done" {
		t.Fatal("cancelled import falsely complete")
	}
}
