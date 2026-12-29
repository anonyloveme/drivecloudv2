package api

import (
	"context"
	"telecloud/config"
	"testing"
	"testing/fstest"
)

func TestBackupRuntimeDefaultNoEffectsAndExplicitEnrollmentGate(t *testing.T) {
	t.Setenv("DRIVECLOUD_BACKUP_V2_ENROLLMENT", "")
	if s, e := NewSecureBackupRuntime(context.Background(), nil); e != nil || s != nil {
		t.Fatal("disabled runtime touched dependencies")
	}
	t.Setenv("DRIVECLOUD_BACKUP_V2_ENROLLMENT", "1")
	if s, e := NewSecureBackupRuntime(context.Background(), nil); e == nil || s != nil {
		t.Fatal("enrollment enabled without verified local config")
	}
}
func TestBackupCandidateRegisteredProtectedRoutesNoApplyRoute(t *testing.T) {
	dist := fstest.MapFS{"index.html": {Data: []byte("<html></html>")}, "assets/synthetic.js": {Data: []byte("")}}
	legacy := fstest.MapFS{"templates/synthetic.html": {Data: []byte("<html></html>")}}
	r := SetupRouter(&config.Config{}, dist, legacy, func(*config.Config) {}, func() {})
	required := map[string]bool{
		"GET /api/settings/backup-v2/status":         false,
		"GET /api/settings/backup-v2/catalog":        false,
		"POST /api/settings/backup-v2/key/configure": false,
		"POST /api/settings/backup-v2/key/confirm":   false,
		"POST /api/settings/backup-v2/start":         false,
		"POST /api/settings/backup-v2/automatic":     false,
		"POST /api/settings/backup-v2/:id/preview":   false,
		"POST /api/settings/backup-v2/:id/reconcile": false,
		"POST /api/settings/backup-v2/:id/locator":   false,
		"POST /api/settings/restore":                 false,
	}
	for _, route := range r.Routes() {
		k := route.Method + " " + route.Path
		if _, ok := required[k]; ok {
			required[k] = true
		}
		if route.Path == "/api/settings/backup-v2/:id/apply" || route.Path == "/api/settings/backup-v2/restore" {
			t.Fatal("live apply route registered")
		}
	}
	for k, v := range required {
		if !v {
			t.Fatalf("route missing %s", k)
		}
	}
}
