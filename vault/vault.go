// Package vault implements an isolated SQLite Base64 asset inventory.
// It never inserts or resolves ordinary Drive files or task records.
package vault

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/google/uuid"
)

const (
	MaxBytes        int64 = 50 * 1024 * 1024
	OwnerQuota      int64 = 500 * 1024 * 1024
	GlobalQuota     int64 = 1024 * 1024 * 1024
	MaxOwnerAssets        = 20
	MaxGlobalAssets       = 100
	MaxTransfers          = 2
	transferTimeout       = 15 * time.Minute
	reserveTimeout        = 10 * time.Minute
)
const (
	Reserved      = "reserved"
	Receiving     = "receiving"
	Storing       = "storing"
	Ready         = "ready"
	Failed        = "failed"
	Uncertain     = "uncertain"
	Cancelled     = "cancelled"
	DeletePending = "delete_pending"
)

var (
	ErrNotFound      = errors.New("asset_not_found")
	ErrBadInput      = errors.New("invalid_input")
	ErrLimit         = errors.New("vault_limit")
	ErrBusy          = errors.New("vault_busy")
	ErrConflict      = errors.New("vault_state_conflict")
	ErrStorage       = errors.New("storage_unavailable")
	ErrIntegrity     = errors.New("integrity_mismatch")
	ErrReconcile     = errors.New("reconciliation_required")
	ErrDisk          = errors.New("staging_capacity")
	ErrNoSend        = errors.New("storage_send_not_attempted")
	ErrDeleteBlocked = errors.New("recovered_filename_deletion_blocked")
)

type Part struct {
	MessageID  int
	DocumentID int64
	Size       int64
	// Private, populated only by an explicitly verified known-send recovery.
	RecoveryFingerprint string `json:"-"`
}

func ValidRecoveryFingerprint(value string) bool {
	if len(value) != 64 || value != strings.ToLower(value) {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

// Storage is scoped to an exact verified Telegram account+peer. A Put error
// *after* an attempted send may be ambiguous: callers retain the job and marker.
type Storage interface {
	Scope(context.Context) (string, error)
	Put(context.Context, string, string, io.Reader, int64, func(int64)) (Part, error)
	Fetch(context.Context, string, string, Part, io.Writer) error
	Delete(context.Context, string, string, Part) error
}
type Asset struct {
	ID              string
	Name            string
	Mime            string
	Size            int64
	SHA             string
	State           string
	Received        int64
	Stored          int64
	Created         int64
	Updated         int64
	Cancel          bool
	Owner           string
	Scope           string
	Marker          string
	DeletionBlocked bool
}

// PublicAsset intentionally omits owner/scope/marker/message IDs.
type PublicAsset struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Mime            string `json:"mime"`
	Size            int64  `json:"size"`
	SHA             string `json:"sha256"`
	State           string `json:"state"`
	Received        int64  `json:"received"`
	Stored          int64  `json:"stored"`
	Created         int64  `json:"created_unix"`
	Updated         int64  `json:"updated_unix"`
	DeletionBlocked bool   `json:"deletion_blocked"`
}

func (a Asset) Public() PublicAsset {
	return PublicAsset{a.ID, a.Name, a.Mime, a.Size, a.SHA, a.State, a.Received, a.Stored, a.Created, a.Updated, a.DeletionBlocked}
}

type Service struct {
	db             *sql.DB
	storage        Storage
	stageDir       string
	stageLock      *os.File
	stageDirectory *os.File
	diskFree       func(string) (uint64, error)
	mu             sync.Mutex
	active         map[string]context.CancelFunc
	slots          chan struct{}
	now            func() time.Time
}

func New(db *sql.DB, storage Storage, stageDir string, diskFree func(string) (uint64, error)) (*Service, error) {
	if db == nil || storage == nil || stageDir == "" || diskFree == nil {
		return nil, ErrBadInput
	}
	// This release requires SQLite with serialized write transactions; use one service per DB.
	s := &Service{db: db, storage: storage, stageDir: stageDir, diskFree: diskFree, active: make(map[string]context.CancelFunc), slots: make(chan struct{}, MaxTransfers), now: time.Now}
	canonical, e := prepareStageDirectory(stageDir)
	if e != nil {
		return nil, e
	}
	s.stageDir = canonical
	lock, e := acquireStageLock(canonical)
	if e != nil {
		return nil, e
	}
	s.stageLock = lock
	dirHandle, e := os.Open(canonical)
	if e != nil {
		releaseStageLock(lock)
		return nil, ErrDisk
	}
	s.stageDirectory = dirHandle
	if err := s.init(); err != nil {
		releaseStageLock(lock)
		_ = dirHandle.Close()
		return nil, err
	}
	return s, nil
}
func (s *Service) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.active) != 0 {
		return ErrBusy
	}
	releaseStageLock(s.stageLock)
	s.stageLock = nil
	if s.stageDirectory != nil {
		_ = s.stageDirectory.Close()
		s.stageDirectory = nil
	}
	return nil
}
func (s *Service) init() error {
	for _, q := range []string{
		"CREATE TABLE IF NOT EXISTS base64_vault_admin (singleton INTEGER PRIMARY KEY CHECK(singleton=1), name_hash TEXT NOT NULL, generation TEXT NOT NULL)",
		"CREATE TABLE IF NOT EXISTS base64_vault_assets (id TEXT PRIMARY KEY, owner_scope TEXT NOT NULL, storage_scope TEXT NOT NULL, marker TEXT NOT NULL UNIQUE, name TEXT NOT NULL, mime TEXT NOT NULL, size INTEGER NOT NULL, sha256 TEXT NOT NULL DEFAULT '', state TEXT NOT NULL, received INTEGER NOT NULL DEFAULT 0, stored INTEGER NOT NULL DEFAULT 0, cancel_requested INTEGER NOT NULL DEFAULT 0, created_unix INTEGER NOT NULL, updated_unix INTEGER NOT NULL)",
		"CREATE TABLE IF NOT EXISTS base64_vault_parts (asset_id TEXT NOT NULL, part_index INTEGER NOT NULL, storage_scope TEXT NOT NULL, message_id INTEGER NOT NULL, document_id INTEGER NOT NULL, size INTEGER NOT NULL, recovery_fingerprint TEXT NOT NULL DEFAULT '', PRIMARY KEY(asset_id,part_index), UNIQUE(storage_scope,message_id))",
		"CREATE INDEX IF NOT EXISTS idx_base64_vault_owner ON base64_vault_assets(owner_scope,created_unix)",
	} {
		if _, err := s.db.Exec(q); err != nil {
			return err
		}
	}
	// Additive migration for inventories created before safe known-send recovery.
	// Keep all existing message references; no asset/part is rewritten or deleted.
	if err := s.ensureRecoveryColumn(); err != nil {
		return err
	}
	// One server is permitted for this SQLite inventory. A restart cannot safely
	// guess whether a Telegram send completed; retain uncertain markers.
	if _, err := s.db.Exec("UPDATE base64_vault_assets SET state=?,updated_unix=? WHERE state=?", Failed, s.now().Unix(), Receiving); err != nil {
		return err
	}
	if _, err := s.db.Exec("UPDATE base64_vault_assets SET state=?,updated_unix=? WHERE state=?", Uncertain, s.now().Unix(), Storing); err != nil {
		return err
	}
	return nil
}

func (s *Service) ensureRecoveryColumn() error {
	rows, err := s.db.Query("PRAGMA table_info(base64_vault_parts)")
	if err != nil {
		return err
	}
	found := false
	for rows.Next() {
		var cid, notnull, pk int
		var name, typ string
		var defaultValue sql.NullString
		if err = rows.Scan(&cid, &name, &typ, &notnull, &defaultValue, &pk); err != nil {
			_ = rows.Close()
			return err
		}
		found = found || name == "recovery_fingerprint"
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return err
	}
	if !found {
		_, err = s.db.Exec("ALTER TABLE base64_vault_parts ADD COLUMN recovery_fingerprint TEXT NOT NULL DEFAULT ''")
	}
	return err
}

type queryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func ownerScope(ctx context.Context, q queryer, user string) (string, error) {
	if user == "" {
		return "", ErrNotFound
	}
	var admin string
	err := q.QueryRowContext(ctx, "SELECT value FROM settings WHERE key='admin_username'").Scan(&admin)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	if admin != "" && admin == user {
		h := sha256.Sum256([]byte(user))
		nameHash := hex.EncodeToString(h[:])
		if _, err = q.ExecContext(ctx, "INSERT OR IGNORE INTO base64_vault_admin(singleton,name_hash,generation) VALUES(1,?,?)", nameHash, uuid.NewString()); err != nil {
			return "", err
		}
		var storedHash, generation string
		if err = q.QueryRowContext(ctx, "SELECT name_hash,generation FROM base64_vault_admin WHERE singleton=1").Scan(&storedHash, &generation); err != nil {
			return "", err
		}
		if storedHash != nameHash {
			return "", ErrNotFound
		} // never inherit a different administrator's assets
		return "admin:" + generation, nil
	}
	var childID int64
	if err = q.QueryRowContext(ctx, "SELECT id FROM child_accounts WHERE username=?", user).Scan(&childID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", ErrNotFound
		}
		return "", err
	}
	if childID <= 0 {
		return "", ErrNotFound
	}
	return fmt.Sprintf("child:%d", childID), nil
}

const columns = "id,owner_scope,storage_scope,marker,name,mime,size,sha256,state,received,stored,cancel_requested,created_unix,updated_unix,EXISTS(SELECT 1 FROM base64_vault_parts p WHERE p.asset_id=base64_vault_assets.id AND p.storage_scope=base64_vault_assets.storage_scope AND p.recovery_fingerprint<>'')"

type scanner interface{ Scan(...any) error }

func scanAsset(row scanner) (Asset, error) {
	var a Asset
	err := row.Scan(&a.ID, &a.Owner, &a.Scope, &a.Marker, &a.Name, &a.Mime, &a.Size, &a.SHA, &a.State, &a.Received, &a.Stored, &a.Cancel, &a.Created, &a.Updated, &a.DeletionBlocked)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return a, err
}
func validID(id string) bool { u, e := uuid.Parse(id); return e == nil && u.String() == id }
func fetchAsset(ctx context.Context, q queryer, owner, id string) (Asset, error) {
	if !validID(id) {
		return Asset{}, ErrNotFound
	}
	return scanAsset(q.QueryRowContext(ctx, "SELECT "+columns+" FROM base64_vault_assets WHERE id=? AND owner_scope=?", id, owner))
}

var mimePattern = regexp.MustCompile("^[a-zA-Z0-9!#$&^_.+-]{1,127}/[a-zA-Z0-9!#$&^_.+-]{1,127}$")
var reservedName = regexp.MustCompile("(?i)^(con|prn|aux|nul|com[1-9¹²³]|lpt[1-9¹²³])([.]|$)")

func safeName(name string) string {
	var b strings.Builder
	count := 0
	for _, r := range name {
		if count >= 150 {
			break
		}
		count++
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || strings.ContainsRune("<>:\"/\\|?*", r) {
			r = '_'
		}
		b.WriteRune(r)
	}
	clean := strings.TrimRight(strings.TrimSpace(b.String()), ". ")
	if clean == "" || clean == "." || clean == ".." {
		return "file.bin"
	}
	if reservedName.MatchString(clean) {
		return "_" + clean
	}
	return clean
}
func saneMime(m string) string {
	if !mimePattern.MatchString(m) {
		return "application/octet-stream"
	}
	return strings.ToLower(m)
}
func (s *Service) Reserve(ctx context.Context, user, name, mime string, size int64) (PublicAsset, error) {
	if size < 0 || size > MaxBytes || len(name) > 4096 {
		return PublicAsset{}, ErrBadInput
	}
	scope, err := s.storage.Scope(ctx)
	if err != nil || scope == "" {
		return PublicAsset{}, ErrStorage
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return PublicAsset{}, err
	}
	defer tx.Rollback()
	owner, err := ownerScope(ctx, tx, user)
	if err != nil {
		return PublicAsset{}, err
	}
	now := s.now().Unix()
	// Only expired reservation metadata (never a sent object) is marked failed.
	if _, err = tx.ExecContext(ctx, "UPDATE base64_vault_assets SET state=?,updated_unix=? WHERE owner_scope=? AND state=? AND created_unix<?", Failed, now, owner, Reserved, now-int64(reserveTimeout/time.Second)); err != nil {
		return PublicAsset{}, err
	}
	var ownerTotal, globalTotal int64
	var ownerCount, globalCount, pending int
	if err = tx.QueryRowContext(ctx, "SELECT COALESCE(SUM(size),0),COUNT(*) FROM base64_vault_assets WHERE owner_scope=?", owner).Scan(&ownerTotal, &ownerCount); err != nil {
		return PublicAsset{}, err
	}
	if err = tx.QueryRowContext(ctx, "SELECT COALESCE(SUM(size),0),COUNT(*) FROM base64_vault_assets").Scan(&globalTotal, &globalCount); err != nil {
		return PublicAsset{}, err
	}
	if err = tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM base64_vault_assets WHERE owner_scope=? AND state IN (?,?,?)", owner, Reserved, Receiving, Storing).Scan(&pending); err != nil {
		return PublicAsset{}, err
	}
	if pending > 0 {
		return PublicAsset{}, ErrBusy
	}
	if ownerCount >= MaxOwnerAssets || globalCount >= MaxGlobalAssets || size > OwnerQuota-ownerTotal || size > GlobalQuota-globalTotal {
		return PublicAsset{}, ErrLimit
	}
	a := Asset{ID: uuid.NewString(), Name: safeName(name), Mime: saneMime(mime), Size: size, State: Reserved, Owner: owner, Scope: scope, Created: now, Updated: now}
	a.Marker = "drivecloud-base64-vault-v1-" + uuid.NewString() + ".bin"
	if _, err = tx.ExecContext(ctx, "INSERT INTO base64_vault_assets(id,owner_scope,storage_scope,marker,name,mime,size,state,created_unix,updated_unix) VALUES(?,?,?,?,?,?,?,?,?,?)", a.ID, owner, scope, a.Marker, a.Name, a.Mime, size, Reserved, now, now); err != nil {
		return PublicAsset{}, err
	}
	if err = tx.Commit(); err != nil {
		return PublicAsset{}, err
	}
	return a.Public(), nil
}
func (s *Service) Get(ctx context.Context, user, id string) (PublicAsset, error) {
	owner, err := ownerScope(ctx, s.db, user)
	if err != nil {
		return PublicAsset{}, err
	}
	a, err := fetchAsset(ctx, s.db, owner, id)
	return a.Public(), err
}
func (s *Service) List(ctx context.Context, user string) ([]PublicAsset, error) {
	owner, err := ownerScope(ctx, s.db, user)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, "SELECT "+columns+" FROM base64_vault_assets WHERE owner_scope=? ORDER BY created_unix DESC,id", owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]PublicAsset, 0)
	for rows.Next() {
		a, e := scanAsset(rows)
		if e != nil {
			return nil, e
		}
		out = append(out, a.Public())
	}
	return out, rows.Err()
}
func (s *Service) begin(ctx context.Context, user, id, state string) (Asset, context.Context, func(), error) {
	owner, err := ownerScope(ctx, s.db, user)
	if err != nil {
		return Asset{}, nil, nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	a, err := fetchAsset(ctx, s.db, owner, id)
	if err != nil {
		return Asset{}, nil, nil, err
	}
	if a.State != state {
		return Asset{}, nil, nil, ErrConflict
	}
	if _, ok := s.active[id]; ok {
		return Asset{}, nil, nil, ErrBusy
	}
	select {
	case s.slots <- struct{}{}:
	default:
		return Asset{}, nil, nil, ErrBusy
	}
	work, cancel := context.WithTimeout(ctx, transferTimeout)
	s.active[id] = cancel
	cleanup := func() { cancel(); s.mu.Lock(); delete(s.active, id); s.mu.Unlock(); <-s.slots }
	return a, work, cleanup, nil
}
func (s *Service) stage() (*os.File, error) {
	if s.stageDirectory == nil {
		return nil, ErrDisk
	}
	held, e := s.stageDirectory.Stat()
	if e != nil {
		return nil, ErrDisk
	}
	current, e := os.Lstat(s.stageDir)
	if e != nil || !current.IsDir() || !os.SameFile(held, current) {
		return nil, ErrDisk
	}
	canonical, e := prepareStageDirectory(s.stageDir)
	if e != nil || !strings.EqualFold(canonical, s.stageDir) {
		return nil, ErrDisk
	}
	current, e = os.Lstat(s.stageDir)
	if e != nil || !os.SameFile(held, current) {
		return nil, ErrDisk
	}
	free, err := s.diskFree(s.stageDir)
	if err != nil || free < uint64(MaxBytes*MaxTransfers+128*1024*1024) {
		return nil, ErrDisk
	}
	list, err := os.ReadDir(s.stageDir)
	if err != nil {
		return nil, ErrDisk
	}
	var total int64
	for _, entry := range list {
		if entry.IsDir() || !strings.HasPrefix(entry.Name(), "vault-stage-") {
			continue
		}
		info, e := entry.Info()
		if e != nil {
			return nil, ErrDisk
		}
		total += info.Size()
		if total > MaxBytes*MaxTransfers {
			return nil, ErrDisk
		}
	}
	if total > MaxBytes*(MaxTransfers-1) {
		return nil, ErrDisk
	}
	f, err := os.CreateTemp(s.stageDir, "vault-stage-")
	if err != nil {
		return nil, ErrDisk
	}
	return f, nil
}
func dropStage(f *os.File) {
	if f != nil {
		path := f.Name()
		_ = f.Close()
		_ = os.Remove(path)
	}
}

type boundedWriter struct {
	w         io.Writer
	remaining int64
	n         int64
	ctx       context.Context
	progress  func(int64)
}

func (w *boundedWriter) Write(p []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	if int64(len(p)) > w.remaining {
		return 0, ErrIntegrity
	}
	n, err := w.w.Write(p)
	w.n += int64(n)
	w.remaining -= int64(n)
	if w.progress != nil {
		w.progress(w.n)
	}
	if n < len(p) && err == nil {
		err = io.ErrShortWrite
	}
	return n, err
}
func (s *Service) progress(id, field string, total int64) func(int64) {
	var lastTime time.Time
	var last int64
	var mu sync.Mutex
	return func(n int64) {
		mu.Lock()
		defer mu.Unlock()
		if n < last || n > total {
			return
		}
		now := s.now()
		if n != total && now.Sub(lastTime) < time.Second {
			return
		}
		last = n
		lastTime = now
		var q string
		if field == "received" {
			q = "UPDATE base64_vault_assets SET received=?,updated_unix=? WHERE id=? AND state='receiving'"
		} else {
			q = "UPDATE base64_vault_assets SET stored=?,updated_unix=? WHERE id=? AND state='storing'"
		}
		_, _ = s.db.Exec(q, n, now.Unix(), id)
	}
}
func (s *Service) setState(id, from, to string) (bool, error) {
	r, e := s.db.Exec("UPDATE base64_vault_assets SET state=?,updated_unix=? WHERE id=? AND state=?", to, s.now().Unix(), id, from)
	if e != nil {
		return false, e
	}
	n, e := r.RowsAffected()
	return n == 1, e
}
func (s *Service) Upload(ctx context.Context, user, id string, body io.Reader) (PublicAsset, error) {
	a, work, finish, e := s.begin(ctx, user, id, Reserved)
	if e != nil {
		return PublicAsset{}, e
	}
	defer finish()
	if closer, ok := body.(io.Closer); ok {
		stop := context.AfterFunc(work, func() { _ = closer.Close() })
		defer stop()
	}
	if body == nil {
		return PublicAsset{}, ErrBadInput
	}
	if s.now().Unix()-a.Created > int64(reserveTimeout/time.Second) {
		_, _ = s.setState(id, Reserved, Failed)
		return PublicAsset{}, ErrConflict
	}
	if ok, e := s.setState(id, Reserved, Receiving); e != nil || !ok {
		return PublicAsset{}, ErrConflict
	}
	// A receiving state guarantees no remote send has begun.
	failed := true
	defer func() {
		if failed {
			_, _ = s.db.Exec("UPDATE base64_vault_assets SET state=CASE WHEN cancel_requested=1 THEN ? ELSE ? END,updated_unix=? WHERE id=? AND state=?", Cancelled, Failed, s.now().Unix(), id, Receiving)
		}
	}()
	f, e := s.stage()
	if e != nil {
		return PublicAsset{}, e
	}
	defer dropStage(f)
	sum := sha256.New()
	w := &boundedWriter{w: io.MultiWriter(f, sum), remaining: a.Size, ctx: work, progress: s.progress(id, "received", a.Size)}
	if _, e = io.CopyBuffer(w, io.LimitReader(body, a.Size+1), make([]byte, 128*1024)); e != nil || w.n != a.Size {
		return PublicAsset{}, ErrIntegrity
	}
	hash := hex.EncodeToString(sum.Sum(nil))
	if work.Err() != nil {
		return PublicAsset{}, ErrConflict
	}
	scope, e := s.storage.Scope(work)
	if e != nil || scope != a.Scope {
		return PublicAsset{}, ErrStorage
	}
	if _, e = f.Seek(0, io.SeekStart); e != nil {
		return PublicAsset{}, e
	}
	// Persist SHA and storage intent before *any* remote operation.
	r, e := s.db.Exec("UPDATE base64_vault_assets SET state=?,sha256=?,received=?,updated_unix=? WHERE id=? AND state=? AND cancel_requested=0", Storing, hash, a.Size, s.now().Unix(), id, Receiving)
	if e != nil {
		return PublicAsset{}, e
	}
	n, e := r.RowsAffected()
	if e != nil || n != 1 {
		return PublicAsset{}, ErrConflict
	}
	failed = false
	var part Part
	var putErr error
	if a.Size > 0 {
		part, putErr = s.storage.Put(work, a.Scope, a.Marker, f, a.Size, s.progress(id, "stored", a.Size))
	}
	// Finalization uses a local DB transaction even when the HTTP context was
	// cancelled, to retain every positively identified remote reference.
	tx, e := s.db.Begin()
	if e != nil {
		return PublicAsset{}, ErrReconcile
	}
	defer tx.Rollback()
	var cancel bool
	if e = tx.QueryRow("SELECT cancel_requested FROM base64_vault_assets WHERE id=? AND owner_scope=? AND state=?", a.ID, a.Owner, Storing).Scan(&cancel); e != nil {
		return PublicAsset{}, ErrReconcile
	}
	if part.MessageID > 0 {
		if part.Size != a.Size || part.Size <= 0 || part.RecoveryFingerprint != "" {
			return PublicAsset{}, ErrReconcile
		}
		if _, e = tx.Exec("INSERT INTO base64_vault_parts(asset_id,part_index,storage_scope,message_id,document_id,size) VALUES(?,0,?,?,?,?)", a.ID, a.Scope, part.MessageID, part.DocumentID, part.Size); e != nil {
			return PublicAsset{}, ErrReconcile
		}
	}
	state := Ready
	if errors.Is(putErr, ErrNoSend) && part.MessageID <= 0 {
		state = Failed
		if cancel {
			state = Cancelled
		}
	} else if putErr != nil || (a.Size > 0 && (part.MessageID <= 0 || part.DocumentID <= 0)) {
		state = Uncertain
	}
	if cancel && state == Ready {
		state = Cancelled
	}
	currentScope, scopeErr := s.storage.Scope(context.Background())
	if (scopeErr != nil || currentScope != a.Scope) && !(errors.Is(putErr, ErrNoSend) && part.MessageID <= 0) {
		state = Uncertain
	}
	stored := int64(0)
	if part.MessageID > 0 {
		stored = a.Size
	}
	if _, e = tx.Exec("UPDATE base64_vault_assets SET state=?,stored=?,updated_unix=? WHERE id=? AND state=?", state, stored, s.now().Unix(), a.ID, Storing); e != nil {
		return PublicAsset{}, ErrReconcile
	}
	if e = tx.Commit(); e != nil {
		return PublicAsset{}, ErrReconcile
	}
	if state == Uncertain {
		return PublicAsset{}, ErrReconcile
	}
	if state == Failed {
		return PublicAsset{}, ErrStorage
	}
	a.State = state
	a.SHA = hash
	a.Received = a.Size
	a.Stored = stored
	a.Updated = s.now().Unix()
	return a.Public(), nil
}
func (s *Service) Cancel(ctx context.Context, user, id string) error {
	owner, e := ownerScope(ctx, s.db, user)
	if e != nil {
		return e
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	a, e := fetchAsset(ctx, s.db, owner, id)
	if e != nil {
		return e
	}
	var result sql.Result
	switch a.State {
	case Reserved:
		result, e = s.db.ExecContext(ctx, "UPDATE base64_vault_assets SET state=?,cancel_requested=1,updated_unix=? WHERE id=? AND owner_scope=? AND state=?", Cancelled, s.now().Unix(), id, owner, Reserved)
	case Receiving, Storing:
		result, e = s.db.ExecContext(ctx, "UPDATE base64_vault_assets SET cancel_requested=1,updated_unix=? WHERE id=? AND owner_scope=? AND state IN (?,?)", s.now().Unix(), id, owner, Receiving, Storing)
	default:
		return ErrConflict
	}
	if e != nil {
		return e
	}
	n, e := result.RowsAffected()
	if e != nil {
		return e
	}
	if n != 1 {
		return ErrConflict
	}
	if cancel := s.active[id]; cancel != nil {
		cancel()
	}
	return nil
}
func (s *Service) part(ctx context.Context, a Asset) (Part, error) {
	var p Part
	e := s.db.QueryRowContext(ctx, "SELECT message_id,document_id,size,recovery_fingerprint FROM base64_vault_parts WHERE asset_id=? AND storage_scope=? AND part_index=0", a.ID, a.Scope).Scan(&p.MessageID, &p.DocumentID, &p.Size, &p.RecoveryFingerprint)
	return p, e
}

// Delete revokes ready-state access first, then attempts only a verified part.
// Unknown-send records cannot be removed until reconciled; retain evidence.
func (s *Service) Delete(ctx context.Context, user, id string) error {
	owner, e := ownerScope(ctx, s.db, user)
	if e != nil {
		return e
	}
	s.mu.Lock()
	a, e := fetchAsset(ctx, s.db, owner, id)
	if e != nil {
		s.mu.Unlock()
		return e
	}
	if _, ok := s.active[id]; ok {
		s.mu.Unlock()
		return ErrBusy
	}
	if a.State == Receiving || a.State == Storing {
		s.mu.Unlock()
		return ErrBusy
	}
	if a.DeletionBlocked {
		s.mu.Unlock()
		return ErrDeleteBlocked
	}
	select {
	case s.slots <- struct{}{}:
	default:
		s.mu.Unlock()
		return ErrBusy
	}
	work, cancel := context.WithTimeout(ctx, transferTimeout)
	s.active[id] = cancel
	s.mu.Unlock()
	defer func() { cancel(); s.mu.Lock(); delete(s.active, id); s.mu.Unlock(); <-s.slots }()
	part, e := s.part(work, a)
	if e != nil && !errors.Is(e, sql.ErrNoRows) {
		return e
	}
	if errors.Is(e, sql.ErrNoRows) && (a.State == Uncertain || a.State == DeletePending || a.State == Ready && a.Size > 0) {
		return ErrReconcile
	}
	if part.MessageID > 0 {
		if part.RecoveryFingerprint != "" {
			return ErrDeleteBlocked
		}
		if part.Size != a.Size || part.Size <= 0 {
			return ErrReconcile
		}
		if part.DocumentID <= 0 {
			return ErrReconcile
		}
		// Check that the dedicated message has not been referenced by ordinary Drive.
		var refs int
		e = s.db.QueryRowContext(work, "SELECT (SELECT COUNT(*) FROM files WHERE message_id=?)+(SELECT COUNT(*) FROM file_parts WHERE message_id=?)+(SELECT COUNT(*) FROM base64_vault_parts WHERE message_id=? AND storage_scope=? AND asset_id<>?)", part.MessageID, part.MessageID, part.MessageID, a.Scope, a.ID).Scan(&refs)
		if e != nil || refs != 0 {
			return ErrReconcile
		}
		if _, e = s.db.ExecContext(work, "UPDATE base64_vault_assets SET state=?,updated_unix=? WHERE id=? AND owner_scope=?", DeletePending, s.now().Unix(), id, owner); e != nil {
			return e
		}
		scope, e := s.storage.Scope(work)
		if e != nil || scope != a.Scope {
			return ErrStorage
		}
		if e = s.storage.Delete(work, a.Scope, a.Marker, part); e != nil {
			return ErrStorage
		}
	}
	tx, e := s.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if _, e = tx.Exec("DELETE FROM base64_vault_parts WHERE asset_id=? AND storage_scope=?", a.ID, a.Scope); e != nil {
		return e
	}
	if _, e = tx.Exec("DELETE FROM base64_vault_assets WHERE id=? AND owner_scope=?", a.ID, owner); e != nil {
		return e
	}
	return tx.Commit()
}

// Reconciler performs read-only exact-marker discovery, never deletion.
// expected.MessageID is used for a known send response; a zero ID requires
// independently proven outgoing authorship and one exact marker match.
type Reconciler interface {
	Find(context.Context, string, string, int64, int64, Part) (Part, error)
}

func (s *Service) Reconcile(ctx context.Context, user, id string) (PublicAsset, error) {
	a0, e := s.Get(ctx, user, id)
	if e != nil {
		return PublicAsset{}, e
	}
	if a0.State != Uncertain && a0.State != DeletePending {
		return PublicAsset{}, ErrConflict
	}
	a, work, finish, e := s.begin(ctx, user, id, a0.State)
	if e != nil {
		return PublicAsset{}, e
	}
	defer finish()
	if a.Size <= 0 || len(a.SHA) != 64 {
		return PublicAsset{}, ErrReconcile
	}
	prior, e := s.part(work, a)
	if e != nil && !errors.Is(e, sql.ErrNoRows) {
		return PublicAsset{}, e
	}
	known := prior.MessageID > 0 // only the authorized exact prior reference
	scope, e := s.storage.Scope(work)
	if e != nil {
		if known {
			return PublicAsset{}, WithDiagnostic(ErrReconcile, "scope_unavailable")
		}
		return PublicAsset{}, ErrStorage
	}
	if scope != a.Scope {
		if known {
			return PublicAsset{}, WithDiagnostic(ErrReconcile, "scope_mismatch")
		}
		return PublicAsset{}, ErrStorage
	}
	p := prior
	if p.MessageID <= 0 || p.DocumentID <= 0 {
		// A deletion-in-progress cannot switch to an alternate discovered message.
		if a.State == DeletePending {
			return PublicAsset{}, reconcileDiagnostic(known, nil, "invalid_reference")
		}
		finder, ok := s.storage.(Reconciler)
		if !ok {
			return PublicAsset{}, ErrReconcile
		}
		p, e = finder.Find(work, a.Scope, a.Marker, a.Size, a.Created, prior)
		if e != nil {
			return PublicAsset{}, reconcileDiagnostic(known, e, "reconcile_lookup_failed")
		}
		if p.MessageID <= 0 || p.DocumentID <= 0 {
			return PublicAsset{}, reconcileDiagnostic(known, nil, "invalid_reference")
		}
		if p.Size != a.Size {
			return PublicAsset{}, reconcileDiagnostic(known, nil, "size_mismatch")
		}
		if prior.MessageID > 0 && prior.MessageID != p.MessageID {
			return PublicAsset{}, reconcileDiagnostic(known, nil, "message_id_mismatch")
		}
	}
	if p.Size != a.Size {
		return PublicAsset{}, reconcileDiagnostic(known, nil, "size_mismatch")
	}
	// Only this authorized exact prior message may gain a recovery fingerprint.
	// Unknown search cannot opt into it. No previously verified fingerprint is
	// replaced and no deletion-pending record can acquire an exception.
	if p.RecoveryFingerprint != "" && (!ValidRecoveryFingerprint(p.RecoveryFingerprint) ||
		!known || a.State != Uncertain || prior.DocumentID > 0 || prior.RecoveryFingerprint != "") {
		return PublicAsset{}, reconcileDiagnostic(known, nil, "invalid_reference")
	}
	f, e := s.stage()
	if e != nil {
		return PublicAsset{}, e
	}
	defer dropStage(f)
	hash := sha256.New()
	w := &boundedWriter{w: io.MultiWriter(f, hash), remaining: a.Size, ctx: work}
	if e = s.storage.Fetch(work, a.Scope, a.Marker, p, w); e != nil {
		return PublicAsset{}, reconcileDiagnostic(known, e, "download_failed")
	}
	if w.n != a.Size {
		return PublicAsset{}, reconcileDiagnostic(known, nil, "downloaded_size_mismatch")
	}
	if hex.EncodeToString(hash.Sum(nil)) != a.SHA {
		return PublicAsset{}, reconcileDiagnostic(known, nil, "hash_mismatch")
	}
	if scope, e = s.storage.Scope(work); e != nil || scope != a.Scope {
		if known {
			return PublicAsset{}, WithDiagnostic(ErrReconcile, "scope_changed")
		}
		return PublicAsset{}, ErrStorage
	}
	tx, e := s.db.BeginTx(work, nil)
	if e != nil {
		return PublicAsset{}, e
	}
	defer tx.Rollback()
	// Reconciliation never releases quota or deletes remote data. It attaches only
	// positively identified bytes with the original hash, preserving cancellation.
	var state string
	var cancel bool
	if e = tx.QueryRowContext(work, "SELECT state,cancel_requested FROM base64_vault_assets WHERE id=? AND owner_scope=?", a.ID, a.Owner).Scan(&state, &cancel); e != nil || state != a.State {
		return PublicAsset{}, ErrConflict
	}
	if prior.MessageID <= 0 {
		if _, e = tx.ExecContext(work, "INSERT INTO base64_vault_parts(asset_id,part_index,storage_scope,message_id,document_id,size) VALUES(?,0,?,?,?,?)", a.ID, a.Scope, p.MessageID, p.DocumentID, p.Size); e != nil {
			return PublicAsset{}, ErrReconcile
		}
	} else if prior.DocumentID <= 0 {
		result, e := tx.ExecContext(work, "UPDATE base64_vault_parts SET document_id=?,recovery_fingerprint=? WHERE asset_id=? AND part_index=0 AND storage_scope=? AND message_id=? AND document_id=0 AND recovery_fingerprint=''", p.DocumentID, p.RecoveryFingerprint, a.ID, a.Scope, p.MessageID)
		if e != nil {
			return PublicAsset{}, e
		}
		n, e := result.RowsAffected()
		if e != nil || n != 1 {
			return PublicAsset{}, ErrReconcile
		}
	} else if prior != p {
		return PublicAsset{}, ErrReconcile
	}
	to := Ready
	if cancel {
		to = Cancelled
	}
	if state == DeletePending {
		to = DeletePending
	}
	res, e := tx.ExecContext(work, "UPDATE base64_vault_assets SET state=?,stored=?,received=?,updated_unix=? WHERE id=? AND owner_scope=? AND state=?", to, a.Size, a.Size, s.now().Unix(), a.ID, a.Owner, state)
	if e != nil {
		return PublicAsset{}, e
	}
	n, e := res.RowsAffected()
	if e != nil || n != 1 {
		return PublicAsset{}, ErrConflict
	}
	if e = tx.Commit(); e != nil {
		return PublicAsset{}, ErrReconcile
	}
	a.State = to
	a.Stored = a.Size
	a.Received = a.Size
	a.DeletionBlocked = p.RecoveryFingerprint != ""
	a.Updated = s.now().Unix()
	return a.Public(), nil
}

type Prepared struct {
	Asset   PublicAsset
	File    *os.File
	cleanup func()
	once    sync.Once
}

func (p *Prepared) Close() { p.once.Do(func() { dropStage(p.File); p.cleanup() }) }
func (s *Service) Prepare(ctx context.Context, user, id string) (*Prepared, error) {
	a, work, finish, e := s.begin(ctx, user, id, Ready)
	if e != nil {
		return nil, e
	}
	var f *os.File
	success := false
	defer func() {
		if !success {
			dropStage(f)
			finish()
		}
	}()
	scope, e := s.storage.Scope(work)
	if e != nil || scope != a.Scope {
		return nil, ErrStorage
	}
	f, e = s.stage()
	if e != nil {
		return nil, e
	}
	sum := sha256.New()
	w := &boundedWriter{w: io.MultiWriter(f, sum), remaining: a.Size, ctx: work}
	if a.Size > 0 {
		part, e := s.part(work, a)
		if e != nil || part.MessageID <= 0 || part.DocumentID <= 0 || part.Size != a.Size {
			return nil, ErrIntegrity
		}
		if e = s.storage.Fetch(work, a.Scope, a.Marker, part, w); e != nil {
			return nil, ErrStorage
		}
	}
	if w.n != a.Size || hex.EncodeToString(sum.Sum(nil)) != a.SHA {
		return nil, ErrIntegrity
	}
	if _, e = f.Seek(0, io.SeekStart); e != nil {
		return nil, e
	}
	success = true
	return &Prepared{Asset: a.Public(), File: f, cleanup: finish}, nil
}
func Header(a PublicAsset) string {
	return fmt.Sprintf("-----FILE-BASE64-----\nname: %s\ntype: %s\nsize: %d\nsha256: %s\n-----DATA-----\n", safeName(a.Name), saneMime(a.Mime), a.Size, a.SHA)
}

const Footer = "\n-----END FILE-BASE64-----"

func OutputLength(a PublicAsset, format string) (int64, error) {
	if a.Size < 0 || a.Size > MaxBytes {
		return 0, ErrBadInput
	}
	n := int64(base64.StdEncoding.EncodedLen(int(a.Size)))
	switch format {
	case "raw":
		return n, nil
	case "dataurl":
		return n + int64(len("data:"+saneMime(a.Mime)+";base64,")), nil
	case "packet":
		return n + int64(len(Header(a))+len(Footer)), nil
	default:
		return 0, ErrBadInput
	}
}

type contextWriter struct {
	ctx context.Context
	w   io.Writer
}

func (w contextWriter) Write(p []byte) (int, error) {
	if e := w.ctx.Err(); e != nil {
		return 0, e
	}
	return w.w.Write(p)
}
func WriteBase64(ctx context.Context, a PublicAsset, src io.Reader, dst io.Writer, format string) error {
	if _, e := OutputLength(a, format); e != nil {
		return e
	}
	w := contextWriter{ctx: ctx, w: dst}
	if format == "packet" {
		if _, e := io.WriteString(w, Header(a)); e != nil {
			return e
		}
	}
	if format == "dataurl" {
		if _, e := io.WriteString(w, "data:"+saneMime(a.Mime)+";base64,"); e != nil {
			return e
		}
	}
	enc := base64.NewEncoder(base64.StdEncoding, w)
	n, e := io.CopyBuffer(enc, io.LimitReader(src, a.Size+1), make([]byte, 128*1024)) // arbitrary, non-3-aligned reads
	if e != nil {
		return e
	}
	if n != a.Size {
		return ErrIntegrity
	}
	if e = enc.Close(); e != nil {
		return e
	}
	if format == "packet" {
		_, e = io.WriteString(w, Footer)
	}
	return e
}
func OutputName(a PublicAsset, format string) string {
	suffix := ".b64"
	if format == "raw" {
		suffix = ".base64.txt"
	} else if format == "dataurl" {
		suffix = ".dataurl.txt"
	}
	return safeName(filepath.Base(a.Name)) + suffix
}
