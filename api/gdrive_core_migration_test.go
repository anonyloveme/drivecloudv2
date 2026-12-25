package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"telecloud/database"
)

func fixtureDriveStatus(t *testing.T, user string, admin bool, handler func(*gin.Context)) map[string]any {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/gdrive/status", nil)
	c.Set("username", user)
	c.Set("is_admin", admin)
	handler(c)
	if w.Code != 200 {
		t.Fatalf("status %d", w.Code)
	}
	for _, secret := range []string{"fixture-client-secret", "fixture-refresh-token", "fixture-access-token", "fixture-grant-id", "fixture-public-key"} {
		if strings.Contains(w.Body.String(), secret) {
			t.Fatal("private provider setting leaked")
		}
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestGoogleLegacyGrantNeedsOwnerReconnect(t *testing.T) {
	homeFixture(t)
	// Fake credentials in an isolated database only. No Google requests.
	for k, v := range map[string]string{"gdrive_oauth_client_id": "fixture-client-id", "gdrive_oauth_client_secret": "fixture-client-secret", "gdrive_oauth_redirect_uri": "http://localhost:8197/api/gdrive/oauth/callback", "gdrive_oauth_refresh_token": "fixture-refresh-token", "gdrive_oauth_access_token": "fixture-access-token", "gdrive_api_key": "fixture-public-key"} {
		if err := database.SetSetting(k, v); err != nil {
			t.Fatal(err)
		}
	}
	h := &Handler{}
	old := fixtureDriveStatus(t, "admin", true, h.handleGetGDriveStatus)
	if old["oauth_connected"] != false || old["needs_reconnect"] != true || old["can_connect"] != true || old["api_key_set"] != true {
		t.Fatalf("legacy status incorrect: %v", old)
	}
	oldOAuth := fixtureDriveStatus(t, "admin", true, h.handleGDriveOAuthStatus)
	if oldOAuth["needs_reconnect"] != true || oldOAuth["connected"] != false || oldOAuth["config_complete"] != true {
		t.Fatal("legacy OAuth was reused or config lost")
	}
	nonadmin := fixtureDriveStatus(t, "alice", false, h.handleGetGDriveStatus)
	if nonadmin["oauth_connected"] != false || nonadmin["needs_reconnect"] != false || nonadmin["can_connect"] != false {
		t.Fatal("nonadmin could discover or use private grant")
	}
	if err := database.SetSetting("gdrive_oauth_owner", "admin"); err != nil {
		t.Fatal(err)
	}
	if err := database.SetSetting("gdrive_oauth_grant_id", "fixture-grant-id"); err != nil {
		t.Fatal(err)
	}
	connected := fixtureDriveStatus(t, "admin", true, h.handleGetGDriveStatus)
	if connected["oauth_connected"] != true || connected["needs_reconnect"] != false {
		t.Fatal("owner grant not recognized")
	}
	other := fixtureDriveStatus(t, "another-admin", true, h.handleGetGDriveStatus)
	if other["oauth_connected"] != false {
		t.Fatal("different admin reused grant")
	}
	client := &driveReadClient{grantOwner: "admin", grantID: "fixture-grant-id", token: func(context.Context) string { t.Fatal("actual token getter invoked"); return "" }}
	if err := checkDriveClientGrant(database.RODB, client); err != nil {
		t.Fatal(err)
	}
	if err := database.SetSetting("gdrive_oauth_grant_id", "new-fixture-grant"); err != nil {
		t.Fatal(err)
	}
	if err := checkDriveClientGrant(database.RODB, client); err == nil {
		t.Fatal("old operation accepted after reconnection")
	}
	if err := createEmptyDriveFile("/", "old.bin", "application/octet-stream", "admin", true, client); err == nil {
		t.Fatal("old grant written after reconnection")
	}
}

func TestGoogleFolderAndEmptyFileAreOwnerAtomic(t *testing.T) {
	homeFixture(t)
	p, err := createDriveFolder("/alice", "Photos", "alice", false, nil)
	if err != nil || p != "/alice/Photos" {
		t.Fatalf("folder creation failed: %s %v", p, err)
	}
	p2, err := createDriveFolder("/alice", "Photos", "alice", false, nil)
	if err != nil || p2 == p {
		t.Fatalf("existing folder overwritten: %s %v", p2, err)
	}
	if _, err := createDriveFolder("/alice", "Forbidden", "admin", true, nil); err == nil {
		t.Fatal("admin import written inside child account")
	}
	if err := createEmptyDriveFile(p, "empty.bin", "application/octet-stream", "alice", false, nil); err != nil {
		t.Fatal(err)
	}
	if err := createEmptyDriveFile("/alice/missing", "wrong.bin", "application/octet-stream", "alice", false, nil); err == nil {
		t.Fatal("deleted or missing destination recreated")
	}
	var n int
	if err := database.RODB.Get(&n, "SELECT COUNT(*) FROM drive_activity WHERE filename IN ('Photos','Photos (1)','empty.bin')"); err != nil || n != 3 {
		t.Fatalf("activity not recorded atomically; count %d %v", n, err)
	}
	if err := database.RODB.Get(&n, "SELECT COUNT(*) FROM files WHERE owner='alice' AND filename='empty.bin' AND path='/alice/Photos' AND size=0"); err != nil || n != 1 {
		t.Fatalf("zero-byte file not owner-scoped; %d %v", n, err)
	}
}
