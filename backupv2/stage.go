package backupv2

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"database/sql"
	"database/sql/driver"
	"encoding/base64"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"telecloud/database"
	"time"

	"modernc.org/sqlite"
)

const snapshotName = "snapshot.db"
const restoreName = "restore.db"
const osCreateExclusive = os.O_WRONLY | os.O_CREATE | os.O_EXCL
const maxEncryptedSetting = 16 << 20

// Stage is a fresh, private, disposable directory. It must be supplied a real
// service-owned staging parent; it never accepts paths from a remote manifest.
// One operation at a time. Close removes only its known files, never a tree.
type Stage struct {
	path          string
	root          *os.Root
	releaseParent func()
	releaseDir    func()
	snapshotReady bool
	snapshotAt    int64
	restoreReady  bool
}

func NewStage(parent string) (*Stage, error) {
	abs, e := filepath.Abs(parent)
	if e != nil {
		return nil, ErrDisk
	}
	abs = filepath.Clean(abs)
	releaseParent, e := holdRealParent(abs)
	if e != nil {
		return nil, ErrDisk
	}
	id, e := newID()
	if e != nil {
		releaseParent()
		return nil, e
	}
	p := filepath.Join(abs, "backup-stage-"+id)
	if e = createPrivateDirectory(p); e != nil {
		releaseParent()
		return nil, ErrDisk
	}
	releaseDir, e := holdRealDirectory(p)
	if e != nil {
		_ = os.Remove(p)
		releaseParent()
		return nil, ErrDisk
	}
	r, e := os.OpenRoot(p)
	if e != nil {
		releaseDir()
		_ = os.Remove(p)
		releaseParent()
		return nil, ErrDisk
	}
	return &Stage{path: p, root: r, releaseParent: releaseParent, releaseDir: releaseDir}, nil
}
func (s *Stage) Close() error {
	if s == nil || s.root == nil {
		return nil
	}
	failed := false
	for _, name := range []string{snapshotName, restoreName, snapshotName + "-wal", snapshotName + "-shm", snapshotName + "-journal", restoreName + "-wal", restoreName + "-shm", restoreName + "-journal"} {
		info, e := s.root.Lstat(name)
		if os.IsNotExist(e) {
			continue
		}
		if e != nil || !info.Mode().IsRegular() {
			failed = true
			continue
		}
		if e = s.root.Remove(name); e != nil {
			failed = true
		}
	}
	if s.root.Close() != nil {
		failed = true
	}
	s.root = nil
	s.releaseDir()
	// No recursive deletion, unexpected files => preserve and report.
	if e := os.Remove(s.path); e != nil {
		failed = true
	}
	s.releaseParent()
	s.snapshotReady = false
	s.restoreReady = false
	if failed {
		return ErrDisk
	}
	return nil
}
func (s *Stage) VerifiedRestorePath() (string, error) {
	if s == nil || s.root == nil || !s.restoreReady {
		return "", ErrInvalid
	}
	return filepath.Join(s.path, restoreName), nil
}
func sqliteURI(path string, readOnly bool) string {
	p := filepath.ToSlash(path)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	u := url.URL{Scheme: "file", Path: p}
	if readOnly {
		u.RawQuery = "mode=ro&immutable=1&_pragma=trusted_schema(OFF)"
	} else {
		u.RawQuery = "mode=rwc&_pragma=journal_mode(DELETE)&_pragma=synchronous(FULL)"
	}
	return u.String()
}

// Snapshot uses SQLite's online-backup API from a stable read transaction;
// never reads a raw live database file or copies WAL/SHM. The pinned source page
// count and page size cap the destination. A caller must schedule this while
// active transfers are quiescent (SQLite's read transaction delays checkpoint).
// Future deployment additionally needs OS quota/free-space reservation for WAL
// and SQLite temporary storage. There is no fallback.
func (s *Stage) Snapshot(ctx context.Context, source *sql.DB, masterKey []byte, l Limits) error {
	return s.snapshotChecked(ctx, source, masterKey, l, nil)
}
func (s *Stage) snapshotChecked(ctx context.Context, source *sql.DB, masterKey []byte, l Limits, guard func() bool) error {
	if s == nil || s.root == nil || s.restoreReady || s.snapshotReady || source == nil || !keyOK(masterKey) || !l.valid() {
		return ErrInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, min(l.Timeout, 10*time.Minute))
	defer cancel()
	if _, e := s.root.Lstat(snapshotName); !os.IsNotExist(e) {
		return ErrDisk
	}
	c, e := source.Conn(ctx)
	if e != nil {
		return ErrDisk
	}
	defer c.Close()
	if _, e = c.ExecContext(ctx, "BEGIN"); e != nil {
		return ErrDisk
	}
	rollback := func() error {
		b, bc := context.WithTimeout(context.Background(), 5*time.Second)
		defer bc()
		_, e := c.ExecContext(b, "ROLLBACK")
		if e != nil {
			_ = c.Raw(func(any) error { return driver.ErrBadConn })
			return ErrDisk
		}
		return nil
	}
	// Explicit read establishes the same database read snapshot as page_count.
	var tables, pages, pageSize int64
	if e = c.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master").Scan(&tables); e != nil {
		rollback()
		return ErrDisk
	}
	if e = c.QueryRowContext(ctx, "PRAGMA page_count").Scan(&pages); e != nil {
		rollback()
		return ErrDisk
	}
	if e = c.QueryRowContext(ctx, "PRAGMA page_size").Scan(&pageSize); e != nil || tables <= 0 || pages <= 0 || pageSize < 512 || pageSize > 65536 || pages > l.DatabaseBytes/pageSize {
		rollback()
		return ErrDisk
	}
	expected := pages * pageSize
	if e = s.checkCapacity(expected); e != nil {
		rollback()
		return e
	}
	if guard != nil && !guard() {
		rollback()
		return ErrBusy
	}
	snapshotAt := time.Now().UTC().Unix()
	good := false
	defer func() {
		if !good {
			_ = s.root.Remove(snapshotName)
		}
	}()
	path := filepath.Join(s.path, snapshotName)
	e = c.Raw(func(conn any) (result error) {
		bconn, ok := conn.(interface {
			NewBackup(string) (*sqlite.Backup, error)
		})
		if !ok {
			return ErrDisk
		}
		b, e := bconn.NewBackup(sqliteURI(path, false))
		if e != nil {
			return ErrDisk
		}
		defer func() {
			if b.Finish() != nil {
				result = ErrDisk
			}
		}()
		for {
			if e := ctx.Err(); e != nil {
				return e
			}
			if guard != nil && !guard() {
				return ErrBusy
			}
			more, e := b.Step(128)
			if e != nil {
				return ErrDisk
			}
			if !more {
				return nil
			}
		}
	})
	rbErr := rollback()
	if e == ErrBusy {
		return e
	}
	if e != nil || rbErr != nil || ctx.Err() != nil {
		return ErrDisk
	}
	f, e := s.root.Open(snapshotName)
	if e != nil {
		return ErrDisk
	}
	info, e := f.Stat()
	_ = f.Close()
	if e != nil || !info.Mode().IsRegular() || info.Size() != expected {
		return ErrDisk
	}
	if e = s.validate(ctx, snapshotName, masterKey, l.DatabaseBytes); e != nil {
		return e
	}
	s.snapshotReady = true
	s.snapshotAt = snapshotAt
	good = true
	return nil
}

func (s *Stage) validate(ctx context.Context, name string, key []byte, limit int64) error {
	if s == nil || s.root == nil || !keyOK(key) || (name != snapshotName && name != restoreName) {
		return ErrKey
	}
	f, e := s.root.Open(name)
	if e != nil {
		return ErrDisk
	}
	info, e := f.Stat()
	if e != nil || !info.Mode().IsRegular() || info.Size() < 512 || info.Size() > limit {
		_ = f.Close()
		return ErrDisk
	}
	var header [16]byte
	_, e = io.ReadFull(f, header[:])
	_ = f.Close()
	if e != nil || string(header[:]) != "SQLite format 3\x00" {
		return ErrIntegrity
	}
	// An isolated committed snapshot must not rely on any WAL/SHM sidecars.
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, e := s.root.Lstat(name + suffix); !os.IsNotExist(e) {
			return ErrIntegrity
		}
	}
	db, e := sql.Open("sqlite", sqliteURI(filepath.Join(s.path, name), true))
	if e != nil {
		return ErrIntegrity
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	var integrity string
	if e = db.QueryRowContext(ctx, "PRAGMA integrity_check(1)").Scan(&integrity); e != nil || integrity != "ok" {
		return ErrIntegrity
	}
	rows, e := db.QueryContext(ctx, "PRAGMA foreign_key_check")
	if e != nil {
		return ErrIntegrity
	}
	anyFK := rows.Next()
	rowErr := rows.Err()
	_ = rows.Close()
	if anyFK || rowErr != nil {
		return ErrIntegrity
	}
	// Require the expected physical tables and known encryption schema, not
	// just existence of a table named settings. No migrations/scripts executed.
	for _, table := range []string{"settings", "schema_version", "tg_sessions", "files", "file_parts", "child_accounts", "sessions", "upload_tasks"} {
		var count int
		if e = db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE type='table' AND name=? AND upper(sql) LIKE 'CREATE TABLE%'", table).Scan(&count); e != nil || count != 1 {
			return ErrIntegrity
		}
	}
	for _, q := range []string{
		"SELECT key,value FROM settings LIMIT 0", "SELECT session_id,data FROM tg_sessions LIMIT 0",
		"SELECT id,filename,path,owner,message_id,size,is_folder,deleted_at FROM files LIMIT 0",
		"SELECT file_id,message_id,part_index,size FROM file_parts LIMIT 0",
		"SELECT username,password_hash FROM child_accounts LIMIT 0",
		"SELECT token,username,expires_at FROM sessions LIMIT 0",
		"SELECT id,owner FROM upload_tasks LIMIT 0",
	} {
		rows, e := db.QueryContext(ctx, q)
		if e != nil {
			return ErrIntegrity
		}
		_ = rows.Close()
	}
	var schema int
	if e = db.QueryRowContext(ctx, "SELECT version FROM schema_version WHERE id='encryption'").Scan(&schema); e != nil || schema != 1 {
		return ErrKey
	}
	return validateDBKey(ctx, db, key)
}
func validateDBKey(ctx context.Context, db *sql.DB, key []byte) error {
	b, e := aes.NewCipher(key)
	if e != nil {
		return ErrKey
	}
	a, e := cipher.NewGCM(b)
	if e != nil {
		return ErrKey
	}
	count := 0
	verify := func(raw []byte) error {
		n := a.NonceSize()
		if len(raw) < n+a.Overhead() || len(raw) > maxEncryptedSetting {
			return ErrKey
		}
		out, e := a.Open(nil, raw[:n], raw[n:], nil)
		if e != nil {
			return ErrKey
		}
		clear(out)
		count++
		return nil
	}
	sensitive := database.SensitiveSettingKeys()
	if len(sensitive) == 0 {
		return ErrKey
	}
	args := make([]any, len(sensitive))
	for i, k := range sensitive {
		args[i] = k
	}
	placeholders := strings.TrimRight(strings.Repeat("?,", len(args)), ",")
	q := " FROM settings WHERE key IN (" + placeholders + ") AND value<>''"
	var tooLarge int
	if e = db.QueryRowContext(ctx, "SELECT count(*)"+q+" AND length(value)>?", append(args, maxEncryptedSetting)...).Scan(&tooLarge); e != nil || tooLarge != 0 {
		return ErrKey
	}
	rows, e := db.QueryContext(ctx, "SELECT value"+q, args...)
	if e != nil {
		return ErrKey
	}
	for rows.Next() {
		if e := ctx.Err(); e != nil {
			_ = rows.Close()
			return ErrKey
		}
		var text string
		if e = rows.Scan(&text); e != nil || !strings.HasPrefix(text, "enc:v1:") {
			_ = rows.Close()
			return ErrKey
		}
		raw, e := base64.RawStdEncoding.DecodeString(strings.TrimPrefix(text, "enc:v1:"))
		if e != nil || verify(raw) != nil {
			_ = rows.Close()
			return ErrKey
		}
		clear(raw)
	}
	e = rows.Err()
	_ = rows.Close()
	if e != nil {
		return ErrKey
	}
	if e = db.QueryRowContext(ctx, "SELECT count(*) FROM tg_sessions WHERE length(data)>?", maxEncryptedSetting).Scan(&tooLarge); e != nil || tooLarge != 0 {
		return ErrKey
	}
	rows, e = db.QueryContext(ctx, "SELECT data FROM tg_sessions WHERE length(data)>0")
	if e != nil {
		return ErrKey
	}
	for rows.Next() {
		if ctx.Err() != nil {
			_ = rows.Close()
			return ErrKey
		}
		var raw []byte
		if e = rows.Scan(&raw); e != nil || verify(raw) != nil {
			_ = rows.Close()
			return ErrKey
		}
		clear(raw)
	}
	e = rows.Err()
	_ = rows.Close()
	if e != nil || count == 0 {
		return ErrKey
	}
	return nil
}

func (s *Stage) counts(ctx context.Context, name string) (files, bytes int64, e error) {
	if s == nil || s.root == nil || (name != snapshotName && name != restoreName) {
		return 0, 0, ErrInvalid
	}
	db, err := sql.Open("sqlite", sqliteURI(filepath.Join(s.path, name), true))
	if err != nil {
		return 0, 0, ErrIntegrity
	}
	defer db.Close()
	// Counts only metadata references of active stored files, not remote-data copies.
	err = db.QueryRowContext(ctx, "SELECT count(*),COALESCE(sum(size),0) FROM files WHERE is_folder=0 AND deleted_at IS NULL AND COALESCE(message_id,0)>0").Scan(&files, &bytes)
	if err != nil || files < 0 || bytes < 0 {
		return 0, 0, ErrIntegrity
	}
	return files, bytes, nil
}

func (s *Stage) checkCapacity(bytes int64) error {
	if s == nil || s.root == nil || bytes <= 0 || bytes > maxDatabase {
		return ErrDisk
	}
	n, e := freeAvailable(s.path)
	// Include one snapshot/restore, temporary journal headroom, and fixed
	// reserve. This includes caller quota on Windows. OS-wide concurrent
	// writers remain outside these bounds, so do not claim hard volume quota.
	need := uint64(bytes)*3 + (64 << 20)
	if e != nil || n < need {
		return ErrDisk
	}
	return nil
}
