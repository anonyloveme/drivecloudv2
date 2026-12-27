package main

import (
	"bytes"
	"context"
	"database/sql"
	"golang.org/x/crypto/bcrypt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAuthReadRealSQLiteRejectsRevokedOrOtherOwner(t *testing.T) {
	// Use a relative fixture path as well as the absolute production path. On
	// Windows a local file URI needs a leading slash before the drive letter.
	dir := t.TempDir()
	p := filepath.Join(dir, "database.db")
	db, e := sql.Open("sqlite", p)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	_, e = db.Exec("CREATE TABLE settings(key TEXT PRIMARY KEY,value TEXT);CREATE TABLE sessions(token TEXT PRIMARY KEY,username TEXT,expires_at TIMESTAMP)")
	if e != nil {
		t.Fatal(e)
	}
	hash, _ := bcrypt.GenerateFromPassword([]byte("fixture-only"), bcrypt.DefaultCost)
	_, e = db.Exec("INSERT INTO settings VALUES('admin_username','owner'),('admin_password_hash',?)", string(hash))
	if e != nil {
		t.Fatal(e)
	}
	tok := strings.Repeat("a", 40)
	other := strings.Repeat("b", 40)
	for k, user := range map[string]string{tok: "owner", other: "child"} {
		_, e = db.Exec("INSERT INTO sessions VALUES(?,?,?)", k, user, time.Now().UTC().Add(time.Hour))
		if e != nil {
			t.Fatal(e)
		}
	}
	ctx := context.Background()
	read := func(proof string, re bool) (binding, error) { return lookup(ctx, p, proof, re) }
	x, e := read(tok, false)
	if e != nil || x.ActorSHA != digest("owner") || x.CredentialSHA != digest(string(hash)) || len(x.Verifier) != 0 {
		t.Fatal("missing safe identity", e)
	}
	y, e := read(tok, true)
	if e != nil || !bytes.Equal(y.Verifier, hash) {
		t.Fatal("private reauth pipe did not receive correct verifier", e)
	}
	if _, e = read(other, false); e == nil {
		t.Fatal("child admitted")
	}
	if _, e = db.Exec("DELETE FROM sessions WHERE token=?", tok); e != nil {
		t.Fatal(e)
	}
	if _, e = read(tok, false); e == nil {
		t.Fatal("revoked session admitted")
	}
	if _, e = os.Stat(p); e != nil {
		t.Fatal(e)
	}
}
