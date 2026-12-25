package migration

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestStartupEncryptionBeforeAnyWrite(t *testing.T) {
	p, k := fixture(t)
	beforeDB, beforeKey := fileHash(t, p), fileHash(t, k)
	freshCalls := 0
	fresh := func() ([]byte, error) { freshCalls++; return nil, errors.New("unexpected generation") }
	good := func() ([]byte, error) { _, key, e := keyFile(k); return key, e }
	if err := prepareStartupEncryption(ctx, "sqlite", p, good, fresh); err != nil {
		t.Fatalf("valid legacy startup blocked: %v", err)
	}
	// The same guard must accept the exact additive, already-versioned clone
	// without mutating it before InitDB's idempotent migration step.
	clone := filepath.Join(filepath.Dir(p), "guard-clone")
	if _, e := Rehearse(ctx, p, k, clone); e != nil {
		t.Fatalf("offline rehearsal: %v", e)
	}
	cloneDB := filepath.Join(clone, "database.db")
	cloneKey := filepath.Join(clone, "master.key")
	cloneBefore, cloneKeyBefore := fileHash(t, cloneDB), fileHash(t, cloneKey)
	cloneLoader := func() ([]byte, error) { _, key, e := keyFile(cloneKey); return key, e }
	if e := prepareStartupEncryption(ctx, "sqlite", cloneDB, cloneLoader, fresh); e != nil {
		t.Fatalf("migrated clone startup guard: %v", e)
	}
	if fileHash(t, cloneDB) != cloneBefore || fileHash(t, cloneKey) != cloneKeyBefore {
		t.Fatal("startup guard modified the migrated clone")
	}
	db := rw(t, cloneDB)
	if e := ApplySQLite(ctx, db); e != nil {
		t.Fatalf("already-versioned database not idempotent: %v", e)
	}
	db.Close()

	// Matching application key required. A different key must prevent startup.
	wrong := func() ([]byte, error) {
		_, key, e := keyFile(k)
		if e == nil {
			key[0] ^= 0x80
		}
		return key, e
	}
	if err := prepareStartupEncryption(ctx, "sqlite", p, wrong, fresh); err == nil {
		t.Fatal("wrong key accepted")
	}
	missing := func() ([]byte, error) {
		_, key, e := keyFile(filepath.Join(filepath.Dir(k), "missing.key"))
		return key, e
	}
	if err := prepareStartupEncryption(ctx, "sqlite", p, missing, fresh); err == nil {
		t.Fatal("missing key accepted")
	}
	invalidPath := filepath.Join(filepath.Dir(k), "invalid.key")
	if err := os.WriteFile(invalidPath, []byte("bad-synthetic-key"), 0600); err != nil {
		t.Fatal(err)
	}
	invalid := func() ([]byte, error) { _, key, e := keyFile(invalidPath); return key, e }
	if err := prepareStartupEncryption(ctx, "sqlite", p, invalid, fresh); err == nil {
		t.Fatal("invalid key accepted")
	}
	if freshCalls != 0 || fileHash(t, p) != beforeDB || fileHash(t, k) != beforeKey {
		t.Fatal("startup guard changed the source or attempted generation")
	}
	if actual, e := os.ReadFile(invalidPath); e != nil || string(actual) != "bad-synthetic-key" {
		t.Fatal("invalid key overwritten")
	}
	// Reject orphan journal/WAL rather than consider the missing file fresh.
	absent := filepath.Join(t.TempDir(), "new.db")
	newCalls := 0
	newKey := func() ([]byte, error) { newCalls++; return make([]byte, 32), nil }
	if err := os.WriteFile(absent+"-wal", []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := prepareStartupEncryption(ctx, "sqlite", absent, missing, newKey); err == nil || newCalls != 0 {
		t.Fatal("orphan sidecar accepted")
	}
	if err := os.Remove(absent + "-wal"); err != nil {
		t.Fatal(err)
	}
	if err := prepareStartupEncryption(ctx, "sqlite", absent, missing, newKey); err != nil || newCalls != 1 {
		t.Fatalf("fresh initialization not allowed: %v", err)
	}
	if _, err := os.Lstat(absent); !os.IsNotExist(err) {
		t.Fatal("guard created DB")
	}
}

func TestStartupCryptoExistingIncompleteAndUnversioned(t *testing.T) {
	d := filepath.Join(t.TempDir(), "incomplete.db")
	db, e := sql.Open("sqlite", dbURL(d, "mode=rwc"))
	if e != nil {
		t.Fatal(e)
	}
	db.SetMaxOpenConns(1)
	if e = ApplySQLite(context.Background(), db); e != nil {
		t.Fatal(e)
	}
	good := func() ([]byte, error) { return make([]byte, 32), nil }
	forbidden := func() ([]byte, error) {
		t.Error("existing DB attempted generation")
		return nil, errors.New("generation")
	}
	must(t, db, "CREATE TABLE schema_version(id TEXT PRIMARY KEY,version INTEGER NOT NULL)")
	must(t, db, "INSERT INTO schema_version VALUES('encryption',1)")
	db.Close()
	if e = prepareStartupEncryption(ctx, "sqlite", d, good, forbidden); e != nil {
		t.Fatalf("empty staged setup refused: %v", e)
	}
	db = rw(t, d)
	must(t, db, "INSERT INTO settings VALUES('admin_username','synthetic-existing')")
	db.Close()
	if e = prepareStartupEncryption(ctx, "sqlite", d, good, forbidden); e == nil {
		t.Fatal("established DB without authentication witness accepted")
	}
	db = rw(t, d)
	must(t, db, "DELETE FROM schema_version")
	must(t, db, "INSERT INTO settings VALUES('api_hash','enc:v1:unknown')")
	db.Close()
	if e = prepareStartupEncryption(ctx, "sqlite", d, good, forbidden); e == nil {
		t.Fatal("ambiguous legacy data accepted")
	}
}
