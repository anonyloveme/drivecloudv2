package main

import (
	"context"
	"database/sql"
	"golang.org/x/crypto/bcrypt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStoppedAuthChecksClosedWALAndUncheckpointedRevocation(t *testing.T) {
	p := filepath.Join(t.TempDir(), "database.db")
	db, e := sql.Open("sqlite", p)
	if e != nil {
		t.Fatal(e)
	}
	db.SetMaxOpenConns(1)
	_, e = db.Exec("PRAGMA journal_mode=WAL;PRAGMA wal_autocheckpoint=0;CREATE TABLE settings(key TEXT PRIMARY KEY,value TEXT); CREATE TABLE sessions(token TEXT PRIMARY KEY,username TEXT,expires_at TIMESTAMP)")
	if e != nil {
		t.Fatal(e)
	}
	ph, e := bcrypt.GenerateFromPassword([]byte("synthetic-only"), bcrypt.DefaultCost)
	if e != nil {
		t.Fatal(e)
	}
	token := strings.Repeat("a", 40)
	_, e = db.Exec("INSERT INTO settings VALUES('admin_username','owner'),('admin_password_hash',?)", string(ph))
	if e != nil {
		t.Fatal(e)
	}
	_, e = db.Exec("INSERT INTO sessions VALUES(?,?,?)", token, "owner", time.Now().UTC().Add(time.Hour))
	if e != nil {
		t.Fatal(e)
	}
	if e = db.Close(); e != nil {
		t.Fatal(e)
	}
	for _, s := range []string{"-wal", "-shm"} {
		if _, e = os.Stat(p + s); !os.IsNotExist(e) {
			t.Fatal("not a closed WAL fixture")
		}
	}
	if got, e := lookupMode(context.Background(), p, token, false, true); e != nil || got.ActorSHA != digest("owner") {
		t.Fatal("closed source not readable", e)
	}
	if _, e = lookupMode(context.Background(), p, token, true, true); e == nil {
		t.Fatal("sealed source was used to issue new reauth")
	}
	db, e = sql.Open("sqlite", p)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	if _, e = db.Exec("PRAGMA wal_autocheckpoint=0;DELETE FROM sessions WHERE token=?", token); e != nil {
		t.Fatal(e)
	}
	w, e := os.Stat(p + "-wal")
	if e != nil || w.Size() == 0 {
		t.Fatal("fixture failed to retain uncheckpointed WAL")
	}
	if _, e = lookupMode(context.Background(), p, token, false, true); e == nil {
		t.Fatal("ignored committed WAL revocation")
	}
}
