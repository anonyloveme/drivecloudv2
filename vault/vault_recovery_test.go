package vault

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"strings"
	"testing"
)

func TestVaultRecoveryMigrationRetainsExistingReference(t *testing.T) {
	db, e := sql.Open("sqlite", ":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, e = db.Exec("CREATE TABLE base64_vault_parts (asset_id TEXT NOT NULL, part_index INTEGER NOT NULL, storage_scope TEXT NOT NULL, message_id INTEGER NOT NULL, document_id INTEGER NOT NULL, size INTEGER NOT NULL, PRIMARY KEY(asset_id,part_index),UNIQUE(storage_scope,message_id)); INSERT INTO base64_vault_parts VALUES('synthetic',0,'scope',17,0,70)"); e != nil {
		t.Fatal(e)
	}
	s := &Service{db: db}
	for i := 0; i < 2; i++ {
		if e = s.ensureRecoveryColumn(); e != nil {
			t.Fatal(e)
		}
	}
	var mid int
	var did, size int64
	var fp string
	if e = db.QueryRow("SELECT message_id,document_id,size,recovery_fingerprint FROM base64_vault_parts WHERE asset_id='synthetic'").Scan(&mid, &did, &size, &fp); e != nil || mid != 17 || did != 0 || size != 70 || fp != "" {
		t.Fatal("existing reference changed", e)
	}
}

func TestVaultKnownFilenameRecoveryRequiresHashAndBlocksDeletion(t *testing.T) {
	s, f, db := fixture(t)
	ctx := context.Background()
	a := reserve(t, s, "alice", 3)
	f.ambiguous = true
	_, e := s.Upload(ctx, "alice", a.ID, strings.NewReader("abc"))
	wantErr(t, e, ErrReconcile)
	// Synthetic storage supplies a candidate with a fingerprint even to an
	// unknown search. The service must reject that before fetching.
	const fp = "1234567890abcdef1234567890abcdef1234567890abcdef1234567890abcdef"
	f.mu.Lock()
	d := f.docs[1]
	d.part.RecoveryFingerprint = fp
	f.docs[1] = d
	f.mu.Unlock()
	_, e = s.Reconcile(ctx, "alice", a.ID)
	wantErr(t, e, ErrReconcile)
	if count(t, db, "SELECT COUNT(*) FROM base64_vault_parts WHERE asset_id=?", a.ID) != 0 {
		t.Fatal("unknown fingerprint persisted")
	}
	if _, e = db.Exec("INSERT INTO base64_vault_parts(asset_id,part_index,storage_scope,message_id,document_id,size) VALUES(?,0,?,1,0,3)", a.ID, d.scope); e != nil {
		t.Fatal(e)
	}
	for _, user := range []string{"bob", "admin"} {
		_, e = s.Reconcile(ctx, user, a.ID)
		wantErr(t, e, ErrNotFound)
	}
	f.corrupt = true
	_, e = s.Reconcile(ctx, "alice", a.ID)
	wantErr(t, e, ErrReconcile)
	if DiagnosticFrom(e) != "hash_mismatch" {
		t.Fatal("wrong hash accepted or wrong diagnostic")
	}
	var doc int64
	var stored string
	if e = db.QueryRow("SELECT document_id,recovery_fingerprint FROM base64_vault_parts WHERE asset_id=?", a.ID).Scan(&doc, &stored); e != nil || doc != 0 || stored != "" {
		t.Fatal("fingerprint persisted before verification")
	}
	f.corrupt = false
	a, e = s.Reconcile(ctx, "alice", a.ID)
	if e != nil || a.State != Ready || !a.DeletionBlocked {
		t.Fatal("safe recovery failed", e)
	}
	if e = db.QueryRow("SELECT document_id,recovery_fingerprint FROM base64_vault_parts WHERE asset_id=?", a.ID).Scan(&doc, &stored); e != nil || doc != d.part.DocumentID || stored != fp {
		t.Fatal("verified fingerprint missing", e)
	}
	public, e := json.Marshal(a)
	if e != nil || strings.Contains(string(public), fp) || strings.Contains(string(public), "recovery_fingerprint") || !strings.Contains(string(public), "deletion_blocked") {
		t.Fatal("private fingerprint exposed")
	}
	list, e := s.List(ctx, "alice")
	if e != nil || len(list) != 1 || !list[0].DeletionBlocked {
		t.Fatal("inventory failed to show deletion block")
	}
	prep, e := s.Prepare(ctx, "alice", a.ID)
	if e != nil {
		t.Fatal("recovered download failed", e)
	}
	data, e := io.ReadAll(prep.File)
	prep.Close()
	if e != nil || string(data) != "abc" {
		t.Fatal("wrong verified original")
	}
	f.corrupt = true
	_, e = s.Prepare(ctx, "alice", a.ID)
	wantErr(t, e, ErrIntegrity)
	f.corrupt = false
	// Changing the recovered filename fingerprint on remote storage rejects
	// even matching bytes. Its stored fingerprint is never overwritten.
	f.mu.Lock()
	changed := d
	changed.part.RecoveryFingerprint = strings.Repeat("f", 64)
	f.docs[1] = changed
	f.mu.Unlock()
	_, e = s.Prepare(ctx, "alice", a.ID)
	wantErr(t, e, ErrStorage)
	f.mu.Lock()
	f.docs[1] = d
	f.mu.Unlock()
	wantErr(t, s.Delete(ctx, "alice", a.ID), ErrDeleteBlocked)
	got, e := s.Get(ctx, "alice", a.ID)
	if e != nil || got.State != Ready || !got.DeletionBlocked || f.deletes != 0 || f.puts != 1 {
		t.Fatal("blocked delete changed state, sends or remote data")
	}
	if count(t, db, "SELECT size FROM base64_vault_assets WHERE id=?", a.ID) != 3 {
		t.Fatal("quota released")
	}
}
