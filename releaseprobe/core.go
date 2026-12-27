// Package releaseprobe is the no-network, no-application-startup acceptance
// path of the SAME signed Go executable used by a real private installation.
package releaseprobe

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	_ "modernc.org/sqlite"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"telecloud/migration"
)

var Err = errors.New("offline_release_probe_failed")

func valid(s string, n int) bool {
	if len(s) != n || s == strings.Repeat("0", n) {
		return false
	}
	b, e := hex.DecodeString(s)
	return e == nil && hex.EncodeToString(b) == s
}

type Request struct {
	Protocol                             int
	Job, ArtifactSHA, SnapshotSHA, Nonce string
}
type Response struct {
	Protocol                                                             int
	Ready                                                                bool
	Job, ArtifactSHA, SnapshotSHA, Nonce, Commit, SchemaDigest, LoginSHA string
	DataDev, DataIno                                                     uint64
}

func Decode(b []byte) (Request, error) {
	var q Request
	if len(b) > 1024 || json.Unmarshal(b, &q) != nil {
		return q, Err
	}
	r, _ := json.Marshal(q)
	if !bytes.Equal(b, r) || q.Protocol != 1 || !valid(q.Job, 32) || !valid(q.ArtifactSHA, 64) || !valid(q.SnapshotSHA, 64) || !valid(q.Nonce, 64) {
		return Request{}, Err
	}
	return q, nil
}
func CheckDB(ctx context.Context, name string) error {
	n := filepath.ToSlash(name)
	if !strings.HasPrefix(n, "/") {
		n = "/" + n
	}
	// This function is called only on the proven read-only disposable trial.
	// SQLite WAL-mode headers can outlive the -wal and -shm files. immutable=1
	// is safe ONLY when no committed WAL or hot rollback journal can be hidden.
	immutable := true
	for _, suffix := range []string{"-wal", "-journal"} {
		z, e := os.Lstat(name + suffix)
		if os.IsNotExist(e) {
			continue
		}
		if e != nil || !z.Mode().IsRegular() {
			return Err
		}
		if z.Size() > 0 {
			immutable = false
		}
	}
	opt := "mode=ro"
	if immutable {
		opt += "&immutable=1"
	}
	u := url.URL{Scheme: "file", Path: n, RawQuery: opt}
	db, e := sql.Open("sqlite", u.String())
	if e != nil {
		return Err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	con, e := db.Conn(ctx)
	if e != nil {
		return Err
	}
	defer con.Close()
	for _, s := range []string{"PRAGMA query_only=ON", "PRAGMA trusted_schema=OFF", "PRAGMA temp_store=MEMORY"} {
		if _, e = con.ExecContext(ctx, s); e != nil {
			return Err
		}
	}
	rows, e := con.QueryContext(ctx, "PRAGMA integrity_check(1)")
	if e != nil {
		return Err
	}
	var ok string
	if !rows.Next() || rows.Scan(&ok) != nil || ok != "ok" || rows.Next() || rows.Err() != nil {
		rows.Close()
		return Err
	}
	if rows.Close() != nil {
		return Err
	}
	var count int
	var nameV, sha string
	if con.QueryRowContext(ctx, "SELECT count(*) FROM drive_schema_migrations").Scan(&count) != nil || count != 1 || con.QueryRowContext(ctx, "SELECT name,checksum FROM drive_schema_migrations WHERE version=?", migration.Version).Scan(&nameV, &sha) != nil || nameV != migration.Name || sha != migration.Digest() {
		return Err
	}
	for _, k := range []string{"files", "settings", "sessions", "tg_sessions", "child_accounts", "file_parts", "upload_tasks", "drive_migration_quarantine"} {
		if con.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema WHERE type='table' AND name=?", k).Scan(&count) != nil || count != 1 {
			return Err
		}
	}
	return nil
}
