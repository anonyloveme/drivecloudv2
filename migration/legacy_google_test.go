package migration

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func googleEncrypt(t *testing.T, key []byte, s string) string {
	t.Helper()
	g, e := aead(key)
	if e != nil {
		t.Fatal("fixture aead")
	}
	n := make([]byte, g.NonceSize())
	if _, e = rand.Read(n); e != nil {
		t.Fatal("fixture random")
	}
	return "enc:v1:" + base64.RawStdEncoding.EncodeToString(g.Seal(n, n, []byte(s), nil))
}
func googleSettings(t *testing.T, db *sql.DB, key []byte) {
	t.Helper()
	for k, v := range map[string]string{
		"gdrive_oauth_client_id":     "123-synthetic.apps.googleusercontent.com",
		"gdrive_oauth_redirect_uri":  "https://example.invalid/api/gdrive/oauth/callback",
		"gdrive_oauth_client_secret": googleEncrypt(t, key, "fake-client-secret"),
		"gdrive_oauth_refresh_token": googleEncrypt(t, key, "fake-refresh-token"),
		"gdrive_oauth_access_token":  googleEncrypt(t, key, "fake-access-token"),
		"gdrive_oauth_token_expiry":  googleEncrypt(t, key, time.Now().Add(-time.Hour).Format(time.RFC3339)),
		"gdrive_api_key":             googleEncrypt(t, key, "fake-public-key"),
	} {
		must(t, db, "INSERT INTO settings(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", k, v)
	}
}
func googleMini(t *testing.T) (*sql.DB, []byte) {
	t.Helper()
	db, e := sql.Open("sqlite", ":memory:")
	if e != nil {
		t.Fatal("fixture DB")
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	must(t, db, "CREATE TABLE settings(key TEXT PRIMARY KEY,value TEXT NOT NULL)")
	must(t, db, "CREATE TABLE child_accounts(username TEXT PRIMARY KEY)")
	must(t, db, "CREATE TABLE schema_version(id TEXT PRIMARY KEY,version INTEGER NOT NULL)")
	must(t, db, "INSERT INTO schema_version VALUES('encryption',1)")
	h, e := bcrypt.GenerateFromPassword([]byte("fake admin password"), bcrypt.MinCost)
	if e != nil {
		t.Fatal("fixture bcrypt")
	}
	must(t, db, "INSERT INTO settings VALUES('admin_username','qa-admin'),('admin_password_hash',?)", string(h))
	key := make([]byte, 32)
	if _, e = rand.Read(key); e != nil {
		t.Fatal("fixture key")
	}
	googleSettings(t, db, key)
	return db, key
}
func TestLegacyGoogleMetadataOnlyAndNegativeCases(t *testing.T) {
	db, key := googleMini(t)
	p, e := inspectLegacyGoogle(context.Background(), db, key)
	if e != nil || p.audit.Status != "eligible_verified_admin_binding" || !p.audit.AdminVerified || !p.audit.CredentialsAuthenticated || !p.audit.PublicAPIKeyPresent || !p.audit.OwnerFieldsAbsent {
		t.Fatalf("metadata verification: %+v", p.audit)
	}
	b, e := json.Marshal(p.audit)
	if e != nil {
		t.Fatal("marshal")
	}
	for _, secret := range []string{"qa-admin", "fake-", "example.invalid", "123-synthetic", "enc:v1:", "owner_id", "grant_id"} {
		if strings.Contains(string(b), secret) {
			t.Fatal("private metadata exposed")
		}
	}
	for _, tc := range []struct {
		name, status, q string
		args            []any
	}{
		{"child collision", "admin_identity_requires_review", "INSERT INTO child_accounts VALUES('QA-ADMIN')", nil},
		{"bad admin hash", "admin_identity_requires_review", "UPDATE settings SET value='bad' WHERE key='admin_password_hash'", nil},
		{"empty owner row", "owner_binding_requires_review", "INSERT INTO settings VALUES('gdrive_oauth_owner','')", nil},
		{"wrong owner", "owner_binding_requires_review", "INSERT INTO settings VALUES('gdrive_oauth_owner','qa-child'),('gdrive_oauth_grant_id','" + uuid.NewString() + "')", nil},
		{"already bound", "existing_binding_preserved", "INSERT INTO settings VALUES('gdrive_oauth_owner','qa-admin'),('gdrive_oauth_grant_id','" + uuid.NewString() + "')", nil},
		{"state pending", "legacy_oauth_pending_requires_review", "INSERT INTO settings VALUES('gdrive_oauth_state','pending')", nil},
		{"no redirect", "configuration_requires_review", "DELETE FROM settings WHERE key='gdrive_oauth_redirect_uri'", nil},
		{"bad client id", "configuration_requires_review", "UPDATE settings SET value='not-a-google-client' WHERE key='gdrive_oauth_client_id'", nil},
		{"bad refresh envelope", "encrypted_credentials_invalid", "UPDATE settings SET value='plaintext' WHERE key='gdrive_oauth_refresh_token'", nil},
		{"access only", "access_only_preserved", "DELETE FROM settings WHERE key='gdrive_oauth_refresh_token'", nil},
		{"no private grant", "no_private_grant", "DELETE FROM settings WHERE key IN ('gdrive_oauth_refresh_token','gdrive_oauth_access_token')", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, k := googleMini(t)
			must(t, db, tc.q, tc.args...)
			p, e := inspectLegacyGoogle(ctx, db, k)
			if e != nil || p.audit.Status != tc.status {
				t.Fatalf("unexpected result %+v", p.audit)
			}
			if p.audit.AddedSettings != 0 {
				t.Fatal("metadata call changed DB")
			}
		})
	}
	t.Run("wrong key", func(t *testing.T) {
		bad := make([]byte, 32)
		p, e := inspectLegacyGoogle(ctx, db, bad)
		if e != nil || p.audit.Status != "encrypted_credentials_invalid" {
			t.Fatal("wrong key allowed")
		}
	})
	t.Run("bad expiry", func(t *testing.T) {
		db, k := googleMini(t)
		must(t, db, "UPDATE settings SET value=? WHERE key='gdrive_oauth_token_expiry'", googleEncrypt(t, k, "bad expiry"))
		p, e := inspectLegacyGoogle(ctx, db, k)
		if e != nil || p.audit.Status != "encrypted_credentials_invalid" {
			t.Fatal("bad expiry allowed")
		}
	})
}
func TestLegacyGoogleAdditiveOfflineClonePreservesOriginalBytes(t *testing.T) {
	p, kp := fixture(t)
	raw, key, e := keyFile(kp)
	if e != nil {
		t.Fatal("fixture key")
	}
	defer clear(raw)
	defer clear(key)
	d := rw(t, p)
	googleSettings(t, d, key)
	if e = d.Close(); e != nil {
		t.Fatal(e)
	}
	beforeDB, beforeKey := fileHash(t, p), fileHash(t, kp)
	pre, e := InspectLegacyGoogleGrantPath(ctx, p, kp)
	if e != nil || pre.Status != "eligible_verified_admin_binding" {
		t.Fatalf("preflight %+v", pre)
	}
	stage := filepath.Join(filepath.Dir(p), "google-stage")
	r, e := RehearseWithVerifiedLegacyGoogleGrant(ctx, p, kp, stage)
	if e != nil || r.Status != "offline_clone_verified_no_cutover" || !r.Comparison.Equal || !r.KeyBytesEqual || r.GoogleGrant == nil || r.GoogleGrant.AddedSettings != 2 || !r.GoogleGrant.OriginalRowsEqual || r.GoogleGrant.Status != "bound_verified_original_admin" {
		t.Fatalf("clone %v %+v", e, r.GoogleGrant)
	}
	if fileHash(t, p) != beforeDB || fileHash(t, kp) != beforeKey {
		t.Fatal("source mutated")
	}
	src, e := OpenOffline(p)
	if e != nil {
		t.Fatal(e)
	}
	defer src.Close()
	before, e := Capture(ctx, src)
	if e != nil {
		t.Fatal(e)
	}
	d = rw(t, filepath.Join(stage, "database.db"))
	defer d.Close()
	var owner, id string
	if d.QueryRow("SELECT value FROM settings WHERE key=?", legacyGoogleOwnerKey).Scan(&owner) != nil || d.QueryRow("SELECT value FROM settings WHERE key=?", legacyGoogleGrantKey).Scan(&id) != nil || owner != "qa-admin" {
		t.Fatal("binding not admin")
	}
	if parsed, e := uuid.Parse(id); e != nil || parsed == uuid.Nil {
		t.Fatal("invalid grant id")
	}
	// Strict comparator still rejects additions unless exact explicit policy is supplied.
	strict, e := Compare(ctx, d, before)
	if e != nil || strict.Equal {
		t.Fatal("generic comparator weakened")
	}
	plan := legacyGooglePlan{owner: owner, grant: id, audit: LegacyGoogleGrantAudit{AddedSettings: 2}}
	eq, e := compareWithLegacyGoogle(ctx, d, before, &plan)
	if e != nil || !eq.Equal {
		t.Fatal("original rows not preserved")
	}
	for _, q := range []string{"INSERT INTO settings VALUES('unexpected_new','1')", "UPDATE settings SET value='changed' WHERE key='gdrive_oauth_refresh_token'", "DELETE FROM settings WHERE key='gdrive_oauth_access_token'", "UPDATE settings SET value='qa-child' WHERE key='gdrive_oauth_owner'", "DELETE FROM settings WHERE key='gdrive_oauth_grant_id'"} {
		tx, e := d.Begin()
		if e != nil {
			t.Fatal(e)
		}
		if _, e = tx.Exec(q); e != nil {
			t.Fatal("fixture tamper")
		}
		res, e := compareWithLegacyGoogle(ctx, tx, before, &plan)
		if e == nil && res.Equal {
			t.Fatal("original mutation accepted")
		}
		tx.Rollback()
	}
	// App's existing startup/ledger verifier accepts additive settings;
	// normal schema digest and old settings/sessions remain valid.
	if e = ApplySQLite(ctx, d); e != nil {
		t.Fatal("new app rejected compatible clone")
	}
	out, e := os.ReadFile(filepath.Join(stage, "master.key"))
	if e != nil || string(out) != string(raw) {
		t.Fatal("key mismatch")
	}
	clear(out)
}
func TestLegacyGoogleNoImplicitBindingAndTransactionalRollback(t *testing.T) {
	db, key := googleMini(t)
	before, e := Capture(ctx, db)
	if e != nil {
		t.Fatal(e)
	}
	p, e := inspectLegacyGoogle(ctx, db, key)
	if e != nil || p.audit.Status != "eligible_verified_admin_binding" {
		t.Fatal("fixture eligibility")
	}
	// Source metadata discovery itself has no effect.
	same, e := Compare(ctx, db, before)
	if e != nil || !same.Equal {
		t.Fatal("implicit modification")
	}
	must(t, db, "CREATE TRIGGER unexpected_google_setting AFTER INSERT ON settings WHEN NEW.key='gdrive_oauth_owner' BEGIN UPDATE settings SET value='changed' WHERE key='gdrive_oauth_access_token'; END")
	before, e = Capture(ctx, db)
	if e != nil {
		t.Fatal(e)
	}
	failed, e := bindLegacyGoogle(ctx, db, key, before, p)
	if e == nil || failed.audit.AddedSettings != 0 {
		t.Fatal("trigger tampering accepted or falsely marked committed")
	}
	same, e = Compare(ctx, db, before)
	if e != nil || !same.Equal {
		t.Fatal("transaction failed to roll back")
	}
}
