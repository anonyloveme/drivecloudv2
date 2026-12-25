package migration

// Explicit offline-only compatibility for a proven V1 global Google Drive
// grant. V1's authorization/configuration entry points were sole-admin-only;
// storage had no per-owner attribution. The operator must independently
// verify that provenance before selecting the opt-in CLI flag. Never auto-bind
// at ordinary application startup, from a child session, or on a live DB.
import (
	"context"
	"crypto/cipher"
	"database/sql"
	"encoding/base64"
	"errors"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
)

const legacyGoogleOwnerKey = "gdrive_oauth_owner"
const legacyGoogleGrantKey = "gdrive_oauth_grant_id"

type LegacyGoogleGrantAudit struct {
	Status                   string `json:"status"`
	PublicAPIKeyPresent      bool   `json:"public_api_key_present"`
	RefreshPresent           bool   `json:"refresh_present"`
	AccessPresent            bool   `json:"access_present"`
	ConfigComplete           bool   `json:"config_complete"`
	CredentialsAuthenticated bool   `json:"credentials_authenticated"`
	AdminVerified            bool   `json:"sole_admin_verified"`
	OwnerFieldsAbsent        bool   `json:"owner_fields_absent"`
	ExistingOwnerBinding     bool   `json:"existing_owner_binding"`
	AddedSettings            int    `json:"added_settings"`
	OriginalRowsEqual        bool   `json:"original_rows_equal_after_binding"`
}

type legacyGooglePlan struct {
	audit        LegacyGoogleGrantAudit
	owner, grant string // private; never serialized or included in errors
}

type legacySetting struct {
	value  string
	exists bool
}

func legacyGoogleSetting(ctx context.Context, q queryer, k string) (legacySetting, error) {
	n, e := count(ctx, q, "SELECT count(*) FROM settings WHERE key=?", k)
	if e != nil || n > 1 {
		return legacySetting{}, errors.New("google_legacy_setting_unreadable")
	}
	if n == 0 {
		return legacySetting{}, nil
	}
	var s string
	// Bounded/select exact keys only. No token or row data in reports.
	e = q.QueryRowContext(ctx, "SELECT CASE WHEN typeof(value)='text' AND length(CAST(value AS BLOB))<=131072 THEN value ELSE NULL END FROM settings WHERE key=?", k).Scan(&s)
	if errors.Is(e, sql.ErrNoRows) {
		return legacySetting{}, nil
	}
	if e != nil {
		return legacySetting{}, errors.New("google_legacy_setting_unreadable")
	}
	return legacySetting{s, true}, nil
}

func legacyGoogleText(s string, limit int) bool {
	if len(s) == 0 || len(s) > limit || !utf8.ValidString(s) || strings.TrimSpace(s) != s {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}
func legacyGoogleSecret(g cipher.AEAD, s string, expiry bool) bool {
	if !strings.HasPrefix(s, "enc:v1:") {
		return false
	}
	enc, e := base64.RawStdEncoding.DecodeString(strings.TrimPrefix(s, "enc:v1:"))
	if e != nil || len(enc) < g.NonceSize()+g.Overhead() {
		return false
	}
	plain, e := g.Open(nil, enc[:g.NonceSize()], enc[g.NonceSize():], nil)
	if e != nil {
		return false
	}
	defer clear(plain)
	if len(plain) == 0 || len(plain) > 65536 || !utf8.Valid(plain) {
		return false
	}
	if expiry {
		_, e := time.Parse(time.RFC3339, string(plain))
		return e == nil
	}
	for _, b := range plain {
		if b <= 32 || b == 127 {
			return false
		}
	}
	return true
}
func legacyGoogleClientID(s string) bool {
	if !legacyGoogleText(s, 1024) || !strings.HasSuffix(s, ".apps.googleusercontent.com") {
		return false
	}
	prefix := strings.TrimSuffix(s, ".apps.googleusercontent.com")
	if prefix == "" {
		return false
	}
	for _, r := range prefix {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.') {
			return false
		}
	}
	return true
}
func legacyGoogleCallback(s string) bool {
	if !legacyGoogleText(s, 4096) {
		return false
	}
	u, e := url.Parse(s)
	return e == nil && u.Hostname() != "" && u.User == nil && u.Path == "/api/gdrive/oauth/callback" &&
		u.RawQuery == "" && u.Fragment == "" && (u.Scheme == "https" || u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1"))
}

func inspectLegacyGoogle(ctx context.Context, q queryer, key []byte) (legacyGooglePlan, error) {
	p := legacyGooglePlan{}
	p.audit.Status = "requires_review"
	keys := []string{"gdrive_api_key", "gdrive_oauth_refresh_token", "gdrive_oauth_access_token", "gdrive_oauth_token_expiry",
		"gdrive_oauth_client_id", "gdrive_oauth_client_secret", "gdrive_oauth_redirect_uri",
		"gdrive_oauth_state", legacyGoogleOwnerKey, legacyGoogleGrantKey, "admin_username", "admin_password_hash"}
	values := map[string]legacySetting{}
	for _, k := range keys {
		v, e := legacyGoogleSetting(ctx, q, k)
		if e != nil {
			return p, e
		}
		values[k] = v
	}
	val := func(k string) string { return values[k].value }
	p.audit.PublicAPIKeyPresent = val("gdrive_api_key") != ""
	p.audit.RefreshPresent = val("gdrive_oauth_refresh_token") != ""
	p.audit.AccessPresent = val("gdrive_oauth_access_token") != ""
	p.audit.OwnerFieldsAbsent = !values[legacyGoogleOwnerKey].exists && !values[legacyGoogleGrantKey].exists
	p.audit.ConfigComplete = val("gdrive_oauth_client_id") != "" && val("gdrive_oauth_client_secret") != "" && val("gdrive_oauth_redirect_uri") != ""
	if !p.audit.RefreshPresent {
		// Preserve all existing settings, including an access-only historical
		// token; never claim a durable grant without a refresh token.
		if p.audit.AccessPresent {
			p.audit.Status = "access_only_preserved"
		} else {
			p.audit.Status = "no_private_grant"
		}
		return p, nil
	}
	var vers int
	if e := q.QueryRowContext(ctx, "SELECT version FROM schema_version WHERE id='encryption'").Scan(&vers); e != nil || vers != 1 {
		p.audit.Status = "encryption_requires_review"
		return p, nil
	}
	g, e := aead(key)
	if e != nil {
		return p, errors.New("google_legacy_key_invalid")
	}
	p.audit.CredentialsAuthenticated = legacyGoogleSecret(g, val("gdrive_oauth_refresh_token"), false) &&
		legacyGoogleSecret(g, val("gdrive_oauth_client_secret"), false) &&
		(!p.audit.AccessPresent || legacyGoogleSecret(g, val("gdrive_oauth_access_token"), false)) &&
		(val("gdrive_oauth_token_expiry") == "" || legacyGoogleSecret(g, val("gdrive_oauth_token_expiry"), true))
	if !p.audit.CredentialsAuthenticated {
		p.audit.Status = "encrypted_credentials_invalid"
		return p, nil
	}
	if !p.audit.ConfigComplete || !legacyGoogleClientID(val("gdrive_oauth_client_id")) || !legacyGoogleCallback(val("gdrive_oauth_redirect_uri")) {
		p.audit.Status = "configuration_requires_review"
		return p, nil
	}
	admin := val("admin_username")
	_, passErr := bcrypt.Cost([]byte(val("admin_password_hash")))
	n, e := count(ctx, q, "SELECT count(*) FROM child_accounts WHERE lower(username)=lower(?)", admin)
	if e != nil {
		return p, errors.New("google_legacy_admin_unreadable")
	}
	p.audit.AdminVerified = legacyGoogleText(admin, 255) && passErr == nil && n == 0
	if !p.audit.AdminVerified {
		p.audit.Status = "admin_identity_requires_review"
		return p, nil
	}
	if !p.audit.OwnerFieldsAbsent {
		oldOwner, id := val(legacyGoogleOwnerKey), val(legacyGoogleGrantKey)
		parsed, err := uuid.Parse(id)
		if oldOwner == admin && err == nil && parsed.String() == id && parsed != uuid.Nil {
			p.audit.ExistingOwnerBinding = true
			p.audit.Status = "existing_binding_preserved"
			return p, nil
		}
		// Even existing empty rows are original metadata; refuse rewriting
		// or taking over a possibly older V2 grant. Preserve unchanged.
		p.audit.Status = "owner_binding_requires_review"
		return p, nil
	}
	if val("gdrive_oauth_state") != "" {
		// V1 had no owner/expiry for an in-flight state. Preserve and stop
		// rather than attributing an uncertain changed grant.
		p.audit.Status = "legacy_oauth_pending_requires_review"
		return p, nil
	}
	p.owner = admin
	p.audit.Status = "eligible_verified_admin_binding"
	return p, nil
}

// InspectLegacyGoogleGrantPath examines ONLY the protected closed offline DB
// copy. Returns booleans/enums, never any account names or stored secret bytes.
func InspectLegacyGoogleGrantPath(ctx context.Context, dbPath, keyPath string) (LegacyGoogleGrantAudit, error) {
	raw, key, e := keyFile(keyPath)
	if e != nil {
		return LegacyGoogleGrantAudit{}, e
	}
	defer clear(raw)
	defer clear(key)
	db, e := OpenOffline(dbPath)
	if e != nil {
		return LegacyGoogleGrantAudit{}, e
	}
	defer db.Close()
	p, e := inspectLegacyGoogle(ctx, db, key)
	return p.audit, e
}

func (p legacyGooglePlan) canProceed() bool {
	switch p.audit.Status {
	case "eligible_verified_admin_binding", "existing_binding_preserved", "no_private_grant", "access_only_preserved":
		return true
	default:
		return false
	}
}
func (p legacyGooglePlan) verifyAdded(ctx context.Context, q queryer) error {
	if p.grant == "" || p.owner == "" || p.audit.AddedSettings != 2 {
		return errors.New("google_legacy_binding_invalid")
	}
	for k, v := range map[string]string{legacyGoogleOwnerKey: p.owner, legacyGoogleGrantKey: p.grant} {
		got, e := legacyGoogleSetting(ctx, q, k)
		if e != nil || !got.exists || got.value != v {
			return errors.New("google_legacy_binding_invalid")
		}
	}
	return nil
}
func bindLegacyGoogle(ctx context.Context, db *sql.DB, key []byte, before snapshot, p legacyGooglePlan) (legacyGooglePlan, error) {
	if p.audit.Status != "eligible_verified_admin_binding" {
		return p, nil
	}
	tx, e := db.BeginTx(ctx, nil)
	if e != nil {
		return p, errors.New("google_legacy_binding_begin_failed")
	}
	defer tx.Rollback()
	fresh, e := inspectLegacyGoogle(ctx, tx, key)
	if e != nil || fresh.audit.Status != "eligible_verified_admin_binding" || fresh.owner != p.owner {
		return p, errors.New("google_legacy_binding_changed")
	}
	g, e := uuid.NewRandom()
	if e != nil {
		return p, errors.New("google_legacy_binding_id_failed")
	}
	attempt := p
	attempt.grant = g.String()
	attempt.audit.AddedSettings = 2
	// INSERT, never UPDATE/UPSERT. Ownership and grant id committed together.
	if _, e = tx.ExecContext(ctx, "INSERT INTO settings(key,value) VALUES(?,?),(?,?)", legacyGoogleOwnerKey, p.owner, legacyGoogleGrantKey, attempt.grant); e != nil {
		return p, errors.New("google_legacy_binding_insert_failed")
	}
	result, e := compareWithLegacyGoogle(ctx, tx, before, &attempt)
	if e != nil || !result.Equal {
		return p, errors.New("google_legacy_original_rows_changed")
	}
	if e = tx.Commit(); e != nil {
		p.audit.Status = "binding_commit_requires_review"
		return p, errors.New("google_legacy_binding_commit_failed")
	}
	attempt.audit.Status = "bound_verified_original_admin"
	attempt.audit.OriginalRowsEqual = true
	return attempt, nil
}
