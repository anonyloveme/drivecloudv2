package releaseprobe

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"telecloud/migration"
	"testing"
)

func TestProbeBoundRequest(t *testing.T) {
	x := Request{1, strings.Repeat("1", 32), strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64)}
	b, _ := json.Marshal(x)
	if _, e := Decode(b); e != nil {
		t.Fatal(e)
	}
	if _, e := Decode(append(b, ' ')); e == nil {
		t.Fatal("trailing")
	}
	x.Nonce = strings.Repeat("0", 64)
	b, _ = json.Marshal(x)
	if _, e := Decode(b); e == nil {
		t.Fatal("empty nonce")
	}
}
func TestProbeChecksFrozenSchemaReadOnly(t *testing.T) {
	p := filepath.Join(t.TempDir(), "database.db")
	db, e := sql.Open("sqlite", p)
	if e != nil {
		t.Fatal(e)
	}
	for _, n := range []string{"files", "settings", "sessions", "tg_sessions", "child_accounts", "file_parts", "upload_tasks", "drive_migration_quarantine"} {
		if _, e = db.Exec("CREATE TABLE " + n + " (id INTEGER PRIMARY KEY)"); e != nil {
			t.Fatal(e)
		}
	}
	if _, e = db.Exec("CREATE TABLE drive_schema_migrations(version INTEGER,name TEXT,checksum TEXT)"); e != nil {
		t.Fatal(e)
	}
	db.Close()
	if CheckDB(context.Background(), p) == nil {
		t.Fatal("missing ledger")
	}
	db, e = sql.Open("sqlite", p)
	if e != nil {
		t.Fatal(e)
	}
	_, e = db.Exec("INSERT INTO drive_schema_migrations VALUES(?,?,?)", migration.Version, migration.Name, migration.Digest())
	if e != nil {
		t.Fatal(e)
	}
	db.Close()
	if CheckDB(context.Background(), p) != nil {
		t.Fatal("valid fixture rejected")
	}
}

func TestCleanClosedWALNoSidecars(t *testing.T) {
	p := filepath.Join(t.TempDir(), "wal.db")
	db, e := sql.Open("sqlite", p)
	if e != nil {
		t.Fatal(e)
	}
	var mode string
	if e = db.QueryRow("PRAGMA journal_mode=WAL").Scan(&mode); e != nil || mode != "wal" {
		t.Fatal("WAL unavailable")
	}
	for _, n := range []string{"files", "settings", "sessions", "tg_sessions", "child_accounts", "file_parts", "upload_tasks", "drive_migration_quarantine"} {
		if _, e = db.Exec("CREATE TABLE " + n + " (id INTEGER PRIMARY KEY)"); e != nil {
			t.Fatal(e)
		}
	}
	if _, e = db.Exec("CREATE TABLE drive_schema_migrations(version INTEGER,name TEXT,checksum TEXT)"); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec("INSERT INTO drive_schema_migrations VALUES(?,?,?)", migration.Version, migration.Name, migration.Digest()); e != nil {
		t.Fatal(e)
	}
	if db.Close() != nil {
		t.Fatal("close")
	}
	for _, s := range []string{"-wal", "-shm", "-journal"} {
		if _, e := os.Lstat(p + s); !os.IsNotExist(e) {
			t.Fatal("unexpected sidecar")
		}
	}
	if CheckDB(context.Background(), p) != nil {
		t.Fatal("clean closed WAL refused")
	}
	for _, s := range []string{"-wal", "-shm", "-journal"} {
		if _, e := os.Lstat(p + s); !os.IsNotExist(e) {
			t.Fatal("probe created a sidecar")
		}
	}
}
