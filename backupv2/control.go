package backupv2

// Durable separate installation catalog and send intent journal. It never
// stores plaintext recovery/master keys, DB bytes, raw Telegram error strings,
// or user filenames. This package does not register routes or schedule work.
import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const controlDirName = "drivecloud-backup-control-v2"
const controlFile = "control.db"
const controlLock = "control.lock"

var ErrBusy = errors.New("backup_job_busy")
var ErrKeyUnverified = errors.New("backup_recovery_unverified")
var ErrJournal = errors.New("backup_journal_unavailable")
var ErrNoManifest = errors.New("backup_incomplete_no_manifest")

type Control struct {
	db                        *sql.DB
	root                      *os.Root
	lock                      *os.File
	releaseDir, releaseParent func()
	wrapKey                   []byte
	ownerID                   string
	mu                        sync.Mutex // process-local job/restore operation gate
}
type KeyState struct {
	Configured       bool
	Verified         bool
	Automatic        bool
	LastAutomaticDay int64
}
type Job struct {
	ValidatedAt int64
	ID          string
	Scope       Scope
	Created     int64
	Phase       string
	Summary     *Summary
	Receipt     *Receipt
}
type CatalogEntry struct {
	ValidatedAt int64    `json:"restore_verified_at,omitempty"`
	ID          string   `json:"id"`
	Created     int64    `json:"created_at"`
	Phase       string   `json:"phase"`
	Summary     *Summary `json:"summary,omitempty"`
}
type sendIntent struct {
	Marker                string
	Index, Size, Attempts int
	SHA, Phase            string
	Ref                   Ref
}

func OpenControl(parent string, wrappingKey []byte) (*Control, error) {
	if !keyOK(wrappingKey) {
		return nil, ErrKey
	}
	p, e := filepath.Abs(parent)
	if e != nil {
		return nil, ErrDisk
	}
	p = filepath.Clean(p)
	releaseParent, e := holdRealParent(p)
	if e != nil {
		return nil, ErrDisk
	}
	dir := filepath.Join(p, controlDirName)
	fail := func() { releaseParent() }
	if _, e = os.Lstat(dir); os.IsNotExist(e) {
		if e = createPrivateDirectory(dir); e != nil {
			fail()
			return nil, ErrDisk
		}
	} else if e != nil {
		fail()
		return nil, ErrDisk
	}
	releaseDir, e := holdRealDirectory(dir)
	if e != nil {
		fail()
		return nil, ErrDisk
	}
	if e = verifyPrivateDirectory(dir); e != nil {
		releaseDir()
		fail()
		return nil, ErrDisk
	}
	root, e := os.OpenRoot(dir)
	if e != nil {
		releaseDir()
		fail()
		return nil, ErrDisk
	}
	c := &Control{root: root, releaseDir: releaseDir, releaseParent: releaseParent, wrapKey: bytes.Clone(wrappingKey)}
	bad := func() (*Control, error) { _ = c.Close(); return nil, ErrJournal }
	// State is private. Reject non-regular or reparse entries before opening
	// SQLite or lock files by pathname. Never use an arbitrary filename.
	for _, n := range []string{controlFile, controlFile + "-journal", controlFile + "-wal", controlFile + "-shm", controlLock} {
		if info, e := root.Lstat(n); e == nil {
			if !info.Mode().IsRegular() || isReparse(filepath.Join(dir, n)) || !singleLinkRegular(filepath.Join(dir, n)) {
				return bad()
			}
		} else if !os.IsNotExist(e) {
			return bad()
		}
	}
	c.lock, e = root.OpenFile(controlLock, os.O_CREATE|os.O_RDWR, 0600)
	if e != nil || lockCatalog(c.lock) != nil {
		return bad()
	}
	c.db, e = sql.Open("sqlite", sqliteURI(filepath.Join(dir, controlFile), false))
	if e != nil {
		return bad()
	}
	c.db.SetMaxOpenConns(1)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	const schema = `CREATE TABLE IF NOT EXISTS control_meta(
 id INTEGER PRIMARY KEY CHECK(id=1),
 owner_id TEXT NOT NULL,
 wrapped_recovery BLOB,
 recovery_verified INTEGER NOT NULL DEFAULT 0,
 automatic INTEGER NOT NULL DEFAULT 0,
 last_automatic_day INTEGER NOT NULL DEFAULT -1);
 CREATE TABLE IF NOT EXISTS backup_jobs(
 id TEXT PRIMARY KEY, account_id INTEGER NOT NULL, peer_kind TEXT NOT NULL,
 peer_id INTEGER NOT NULL, created INTEGER NOT NULL, phase TEXT NOT NULL,
 summary BLOB, receipt BLOB, validated_at INTEGER NOT NULL DEFAULT 0);
 CREATE TABLE IF NOT EXISTS backup_intents(
 job_id TEXT NOT NULL REFERENCES backup_jobs(id), marker TEXT NOT NULL,
 seq INTEGER NOT NULL, size INTEGER NOT NULL, sha TEXT NOT NULL,
 attempts INTEGER NOT NULL, phase TEXT NOT NULL,
 message_id INTEGER NOT NULL DEFAULT 0, document_id INTEGER NOT NULL DEFAULT 0,
 PRIMARY KEY(job_id,marker));
 CREATE TABLE IF NOT EXISTS backup_qualification(job_id TEXT PRIMARY KEY REFERENCES backup_jobs(id),proof TEXT NOT NULL,restored INTEGER NOT NULL DEFAULT 0);
 CREATE TABLE IF NOT EXISTS backup_daily_target(id INTEGER PRIMARY KEY CHECK(id=1),account_id INTEGER NOT NULL,peer_kind TEXT NOT NULL,peer_id INTEGER NOT NULL,proof TEXT NOT NULL);
 CREATE INDEX IF NOT EXISTS backup_job_catalog ON backup_jobs(created DESC,id DESC);`
	if _, e = c.db.ExecContext(ctx, schema); e != nil {
		return bad()
	}
	var validatedColumn int
	if e = c.db.QueryRowContext(ctx, "SELECT count(*) FROM pragma_table_info('backup_jobs') WHERE name='validated_at'").Scan(&validatedColumn); e != nil {
		return bad()
	}
	if validatedColumn == 0 {
		if _, e = c.db.ExecContext(ctx, "ALTER TABLE backup_jobs ADD COLUMN validated_at INTEGER NOT NULL DEFAULT 0"); e != nil {
			return bad()
		}
	} else if validatedColumn != 1 {
		return bad()
	}
	id, e := newID()
	if e != nil {
		return bad()
	}
	if _, e = c.db.ExecContext(ctx, "INSERT OR IGNORE INTO control_meta(id,owner_id) VALUES(1,?)", id); e != nil {
		return bad()
	}
	if e = c.db.QueryRowContext(ctx, "SELECT owner_id FROM control_meta WHERE id=1").Scan(&c.ownerID); e != nil || !validHex(c.ownerID, 16) {
		return bad()
	}
	// Any interrupted operation may have transmitted data before process exit.
	// No restart can auto-repeat or falsely declare it complete.
	if _, e = c.db.ExecContext(ctx, "UPDATE backup_jobs SET phase='needs_reconciliation' WHERE phase IN ('reserved','uploading','verifying')"); e != nil {
		return bad()
	}
	return c, nil
}
func (c *Control) Close() error {
	if c == nil {
		return nil
	}
	bad := false
	if c.db != nil {
		if c.db.Close() != nil {
			bad = true
		}
		c.db = nil
	}
	if c.lock != nil {
		_ = unlockCatalog(c.lock)
		if c.lock.Close() != nil {
			bad = true
		}
		c.lock = nil
	}
	if c.root != nil {
		if c.root.Close() != nil {
			bad = true
		}
		c.root = nil
	}
	if c.releaseDir != nil {
		c.releaseDir()
		c.releaseDir = nil
	}
	if c.releaseParent != nil {
		c.releaseParent()
		c.releaseParent = nil
	}
	clear(c.wrapKey)
	if bad {
		return ErrJournal
	}
	return nil
}
func (c *Control) OwnerID() string { return c.ownerID }
func (c *Control) KeyStatus(ctx context.Context) (KeyState, error) {
	var s KeyState
	var wrapped int
	var v, a int
	if e := c.db.QueryRowContext(ctx, "SELECT COALESCE(length(wrapped_recovery),0),recovery_verified,automatic,last_automatic_day FROM control_meta WHERE id=1").Scan(&wrapped, &v, &a, &s.LastAutomaticDay); e != nil {
		return s, ErrJournal
	}
	s.Configured = wrapped > 0
	s.Verified = s.Configured && v == 1
	s.Automatic = s.Verified && a == 1
	if s.Configured {
		key, e := c.recovery(ctx, false)
		if e != nil {
			return KeyState{}, e
		}
		clear(key)
	}
	return s, nil
}
func (c *Control) wrapAEAD() (cipher.AEAD, error) {
	b, e := aes.NewCipher(c.wrapKey)
	if e != nil {
		return nil, ErrKey
	}
	return cipher.NewGCM(b)
}
func (c *Control) wrapAAD() []byte {
	return []byte("drivecloud/backup/control/recovery/v2/" + c.ownerID)
}

// ConfigureRecovery is one-time; rotation requires a separate explicit
// multi-version key migration (not present). User must independently save key.
func (c *Control) ConfigureRecovery(ctx context.Context, key []byte, saved bool) error {
	if !saved || !keyOK(key) || hmac.Equal(key, c.wrapKey) {
		return ErrKey
	}
	a, e := c.wrapAEAD()
	if e != nil {
		return ErrKey
	}
	wrapped, e := encrypt(a, key, c.wrapAAD())
	if e != nil {
		return ErrKey
	}
	res, e := c.db.ExecContext(ctx, "UPDATE control_meta SET wrapped_recovery=?,recovery_verified=0,automatic=0 WHERE id=1 AND wrapped_recovery IS NULL", wrapped)
	if e != nil {
		return ErrJournal
	}
	n, e := res.RowsAffected()
	if e != nil || n != 1 {
		return ErrKey
	}
	return nil
}
func (c *Control) recovery(ctx context.Context, requireVerified bool) ([]byte, error) {
	var wrapped []byte
	var verified int
	if e := c.db.QueryRowContext(ctx, "SELECT wrapped_recovery,recovery_verified FROM control_meta WHERE id=1").Scan(&wrapped, &verified); e != nil {
		return nil, ErrJournal
	}
	if len(wrapped) != 60 || requireVerified && verified != 1 {
		return nil, ErrKeyUnverified
	}
	a, e := c.wrapAEAD()
	if e != nil {
		return nil, ErrKey
	}
	key, e := decrypt(a, wrapped, c.wrapAAD())
	if e != nil || !keyOK(key) {
		clear(key)
		return nil, ErrKey
	}
	return key, nil
}
func (c *Control) ConfirmRecovery(ctx context.Context, key []byte) error {
	if !keyOK(key) {
		return ErrKey
	}
	current, e := c.recovery(ctx, false)
	if e != nil {
		return e
	}
	defer clear(current)
	if !hmac.Equal(key, current) {
		return ErrKey
	}
	res, e := c.db.ExecContext(ctx, "UPDATE control_meta SET recovery_verified=1 WHERE id=1 AND wrapped_recovery IS NOT NULL")
	if e != nil {
		return ErrJournal
	}
	n, e := res.RowsAffected()
	if e != nil || n != 1 {
		return ErrJournal
	}
	return nil
}
func (c *Control) Reserve(ctx context.Context, s Scope, now time.Time, automatic bool) (Job, error) {
	var j Job
	if !s.valid() || s.OwnerID != c.ownerID || now.Unix() <= 0 {
		return j, ErrScope
	}
	key, e := c.recovery(ctx, true)
	if e != nil {
		return j, e
	}
	clear(key)
	id, e := newID()
	if e != nil {
		return j, e
	}
	tx, e := c.db.BeginTx(ctx, nil)
	if e != nil {
		return j, ErrJournal
	}
	defer tx.Rollback()
	var count int
	if e = tx.QueryRowContext(ctx, "SELECT count(*) FROM backup_jobs WHERE phase IN ('reserved','uploading','verifying','needs_reconciliation')").Scan(&count); e != nil {
		return j, ErrJournal
	}
	if count != 0 {
		return j, ErrBusy
	}
	if automatic {
		proof := deploymentProof(ctx)
		if proof == "" {
			return j, ErrBusy
		}
		var matched int
		if e = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM backup_daily_target WHERE id=1 AND proof=? AND account_id=? AND peer_kind=? AND peer_id=?)", proof, s.AccountID, s.PeerKind, s.PeerID).Scan(&matched); e != nil {
			return j, ErrJournal
		}
		if matched != 1 {
			return j, ErrBusy
		}
		if e = tx.QueryRowContext(ctx, qualifiedDailySQL, proof, s.AccountID, s.PeerKind, s.PeerID).Scan(&matched); e != nil {
			return j, ErrJournal
		}
		if matched != 1 {
			return j, ErrBusy
		}
		day := now.UTC().Unix() / 86400
		res, e := tx.ExecContext(ctx, "UPDATE control_meta SET last_automatic_day=? WHERE id=1 AND automatic=1 AND recovery_verified=1 AND last_automatic_day<?", day, day)
		if e != nil {
			return j, ErrJournal
		}
		n, e := res.RowsAffected()
		if e != nil || n != 1 {
			return j, ErrBusy
		}
	}
	if _, e = tx.ExecContext(ctx, "INSERT INTO backup_jobs(id,account_id,peer_kind,peer_id,created,phase) VALUES(?,?,?,?,?,'reserved')", id, s.AccountID, s.PeerKind, s.PeerID, now.Unix()); e != nil {
		return j, ErrJournal
	}
	if proof := deploymentProof(ctx); !automatic && proof != "" {
		if _, e = tx.ExecContext(ctx, "INSERT INTO backup_qualification(job_id,proof) VALUES(?,?)", id, proof); e != nil {
			return j, ErrJournal
		}
	}
	if e = tx.Commit(); e != nil {
		return j, ErrJournal
	}
	return Job{ID: id, Scope: s, Created: now.Unix(), Phase: "reserved"}, nil
}
func (c *Control) job(ctx context.Context, id string) (Job, error) {
	var j Job
	var summary, receipt []byte
	if !validHex(id, 16) {
		return j, ErrInvalid
	}
	j.ID = id
	j.Scope.OwnerID = c.ownerID
	e := c.db.QueryRowContext(ctx, "SELECT account_id,peer_kind,peer_id,created,phase,summary,receipt,validated_at FROM backup_jobs WHERE id=?", id).Scan(&j.Scope.AccountID, &j.Scope.PeerKind, &j.Scope.PeerID, &j.Created, &j.Phase, &summary, &receipt, &j.ValidatedAt)
	if errors.Is(e, sql.ErrNoRows) {
		return Job{}, ErrInvalid
	}
	if e != nil || !j.Scope.valid() {
		return Job{}, ErrJournal
	}
	if len(summary) > 0 {
		var x Summary
		if json.Unmarshal(summary, &x) != nil || x.ID != id {
			return Job{}, ErrJournal
		}
		j.Summary = &x
	}
	if len(receipt) > 0 {
		var x Receipt
		if json.Unmarshal(receipt, &x) != nil || x.ID != id || x.Scope != j.Scope || !x.Ref.valid() {
			return Job{}, ErrJournal
		}
		j.Receipt = &x
	}
	return j, nil
}
func (c *Control) List(ctx context.Context, before int64, beforeID string, limit int) ([]CatalogEntry, error) {
	if limit <= 0 || limit > 100 {
		return nil, ErrInvalid
	}
	query := "SELECT id,created,phase,summary,validated_at FROM backup_jobs"
	var args []any
	if before > 0 {
		if !validHex(beforeID, 16) {
			return nil, ErrInvalid
		}
		query += " WHERE (created<? OR (created=? AND id<?))"
		args = append(args, before, before, beforeID)
	} else if beforeID != "" {
		return nil, ErrInvalid
	}
	query += " ORDER BY created DESC,id DESC LIMIT ?"
	args = append(args, limit)
	rows, e := c.db.QueryContext(ctx, query, args...)
	if e != nil {
		return nil, ErrJournal
	}
	defer rows.Close()
	out := make([]CatalogEntry, 0, limit)
	for rows.Next() {
		var j CatalogEntry
		var summary []byte
		if e = rows.Scan(&j.ID, &j.Created, &j.Phase, &summary, &j.ValidatedAt); e != nil || !validHex(j.ID, 16) {
			return nil, ErrJournal
		}
		if len(summary) > 0 {
			var x Summary
			if json.Unmarshal(summary, &x) != nil || x.ID != j.ID {
				return nil, ErrJournal
			}
			j.Summary = &x
		}
		if j.Phase != "committed" {
			j.Summary = nil
			j.ValidatedAt = 0
		}
		out = append(out, j)
	}
	if rows.Err() != nil {
		return nil, ErrJournal
	}
	return out, nil
}
func (c *Control) ExportReceipt(ctx context.Context, id string) (Receipt, error) {
	j, e := c.job(ctx, id)
	if e != nil || j.Phase != "committed" || j.Receipt == nil {
		return Receipt{}, ErrInvalid
	}
	return *j.Receipt, nil
}
func markerIndex(id, name string) (int, bool) {
	if name == marker(id, -1) {
		return -1, true
	}
	prefix := "drivecloud-backup-v2-" + id + "-part-"
	if !strings.HasPrefix(name, prefix) {
		return 0, false
	}
	i, e := strconv.Atoi(strings.TrimPrefix(name, prefix))
	return i, e == nil && i >= 0 && i < maxParts && marker(id, i) == name
}
func (c *Control) intent(ctx context.Context, id, name string) (sendIntent, error) {
	var x sendIntent
	x.Marker = name
	e := c.db.QueryRowContext(ctx, "SELECT seq,size,sha,attempts,phase,message_id,document_id FROM backup_intents WHERE job_id=? AND marker=?", id, name).Scan(&x.Index, &x.Size, &x.SHA, &x.Attempts, &x.Phase, &x.Ref.MessageID, &x.Ref.DocumentID)
	if errors.Is(e, sql.ErrNoRows) {
		return x, sql.ErrNoRows
	}
	if e != nil {
		return x, ErrJournal
	}
	return x, nil
}
func (c *Control) beginIntent(ctx context.Context, j Job, name string, data []byte) error {
	i, ok := markerIndex(j.ID, name)
	if !ok || len(data) < 28 || len(data) > maxChunk+28 || i == -1 && len(data) > maxManifest+28 {
		return ErrInvalid
	}
	sha := hash(data)
	tx, e := c.db.BeginTx(ctx, nil)
	if e != nil {
		return ErrJournal
	}
	defer tx.Rollback()
	var phase string
	if e = tx.QueryRowContext(ctx, "SELECT phase FROM backup_jobs WHERE id=? AND account_id=? AND peer_kind=? AND peer_id=?", j.ID, j.Scope.AccountID, j.Scope.PeerKind, j.Scope.PeerID).Scan(&phase); e != nil || phase != "reserved" && phase != "uploading" {
		return ErrBusy
	}
	// First manifest may only be attempted after all earlier part intents have
	// verified readbacks. This is independent of app-memory Create checks.
	if i == -1 {
		var total, verified int
		if e = tx.QueryRowContext(ctx, "SELECT count(*),COALESCE(sum(CASE WHEN phase='verified' THEN 1 ELSE 0 END),0) FROM backup_intents WHERE job_id=? AND seq>=0", j.ID).Scan(&total, &verified); e != nil || total == 0 || total != verified {
			return ErrIntegrity
		}
	}
	var attempts, size int
	var oldSHA, oldPhase string
	e = tx.QueryRowContext(ctx, "SELECT attempts,size,sha,phase FROM backup_intents WHERE job_id=? AND marker=?", j.ID, name).Scan(&attempts, &size, &oldSHA, &oldPhase)
	if errors.Is(e, sql.ErrNoRows) {
		if i >= 0 {
			var prior int
			if e = tx.QueryRowContext(ctx, "SELECT count(*) FROM backup_intents WHERE job_id=? AND seq>=0 AND phase='verified'", j.ID).Scan(&prior); e != nil || prior != i {
				return ErrIntegrity
			}
			var m int
			if e = tx.QueryRowContext(ctx, "SELECT count(*) FROM backup_intents WHERE job_id=? AND seq=-1", j.ID).Scan(&m); e != nil || m != 0 {
				return ErrIntegrity
			}
		}
		if _, e = tx.ExecContext(ctx, "INSERT INTO backup_intents(job_id,marker,seq,size,sha,attempts,phase) VALUES(?,?,?,?,?,1,'sending')", j.ID, name, i, len(data), sha); e != nil {
			return ErrJournal
		}
	} else if e != nil {
		return ErrJournal
	} else {
		if oldPhase != "not_written" || attempts != 1 || size != len(data) || oldSHA != sha {
			return ErrBusy
		}
		if _, e = tx.ExecContext(ctx, "UPDATE backup_intents SET attempts=2,phase='sending' WHERE job_id=? AND marker=? AND phase='not_written'", j.ID, name); e != nil {
			return ErrJournal
		}
	}
	if _, e = tx.ExecContext(ctx, "UPDATE backup_jobs SET phase='uploading' WHERE id=?", j.ID); e != nil {
		return ErrJournal
	}
	if e = tx.Commit(); e != nil {
		return ErrJournal
	}
	return nil
}
func (c *Control) recordSend(ctx context.Context, id, name string, r Ref, sendErr error) error {
	phase := "sent"
	if errors.Is(sendErr, ErrNotWritten) && r.MessageID == 0 && r.DocumentID == 0 {
		phase = "not_written"
	} else if sendErr != nil || !r.valid() {
		phase = "uncertain"
	}
	// Context may have expired after a send; recording uncertainty must use a
	// fresh bounded local context (no network, preserve durable intent).
	w, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res, e := c.db.ExecContext(w, "UPDATE backup_intents SET phase=?,message_id=?,document_id=? WHERE job_id=? AND marker=? AND phase='sending'", phase, max(r.MessageID, 0), max(r.DocumentID, 0), id, name)
	if e != nil {
		return ErrJournal
	}
	n, e := res.RowsAffected()
	if e != nil || n != 1 {
		return ErrJournal
	}
	return nil
}
func (c *Control) markVerified(ctx context.Context, id, name string, r Ref) error {
	res, e := c.db.ExecContext(ctx, "UPDATE backup_intents SET phase='verified' WHERE job_id=? AND marker=? AND phase IN ('sent','verified') AND message_id=? AND document_id=?", id, name, r.MessageID, r.DocumentID)
	if e != nil {
		return ErrJournal
	}
	n, e := res.RowsAffected()
	if e != nil || n != 1 {
		return ErrJournal
	}
	return nil
}
func (c *Control) failJob(id string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// No remote delete; also keep all explicit send intent rows even if failed.
	// A job with any possible send is blocked until explicit reconciliation.
	_, _ = c.db.ExecContext(ctx, `UPDATE backup_jobs SET phase=CASE
 WHEN EXISTS(SELECT 1 FROM backup_intents i WHERE i.job_id=backup_jobs.id AND i.phase<>'not_written') THEN 'needs_reconciliation' ELSE 'failed' END
 WHERE id=? AND phase IN ('reserved','uploading','verifying')`, id)
}
func (c *Control) commit(ctx context.Context, j Job, r Receipt, s Summary, validatedAt int64, guard func() bool) error {
	if r.ID != j.ID || r.Scope != j.Scope || s.ID != j.ID || !r.Ref.valid() || s.PartCount <= 0 || s.PartCount > maxParts {
		return ErrIntegrity
	}
	tx, e := c.db.BeginTx(ctx, nil)
	if e != nil {
		return ErrJournal
	}
	defer tx.Rollback()
	var count, verified int
	if e = tx.QueryRowContext(ctx, "SELECT count(*),COALESCE(sum(CASE WHEN phase='verified' THEN 1 ELSE 0 END),0) FROM backup_intents WHERE job_id=?", j.ID).Scan(&count, &verified); e != nil || count != s.PartCount+1 || count != verified {
		return ErrIntegrity
	}
	var found int
	if e = tx.QueryRowContext(ctx, "SELECT count(*) FROM backup_intents WHERE job_id=? AND seq=-1 AND size=? AND sha=? AND message_id=? AND document_id=? AND phase='verified'", j.ID, r.Bytes, r.SHA256, r.Ref.MessageID, r.Ref.DocumentID).Scan(&found); e != nil || found != 1 {
		return ErrIntegrity
	}
	summary, er := json.Marshal(s)
	if er != nil {
		return ErrJournal
	}
	receipt, er := json.Marshal(r)
	if er != nil {
		return ErrJournal
	}
	res, e := tx.ExecContext(ctx, "UPDATE backup_jobs SET phase='committed',summary=?,receipt=?,validated_at=? WHERE id=? AND phase IN ('uploading','verifying','needs_reconciliation')", summary, receipt, validatedAt, j.ID)
	if e != nil {
		return ErrJournal
	}
	n, e := res.RowsAffected()
	if e != nil || n != 1 {
		return ErrJournal
	}
	if !leaseOK(guard) {
		return ErrBusy
	}
	if e = tx.Commit(); e != nil {
		return ErrJournal
	}
	return nil
}

type journalStore struct {
	ctrl   *Control
	job    Job
	remote Store
	guard  func() bool
}

func (s *journalStore) CurrentScope(ctx context.Context) (Scope, error) {
	if !leaseOK(s.guard) {
		return Scope{}, ErrBusy
	}
	actual, e := s.remote.CurrentScope(ctx)
	if !leaseOK(s.guard) {
		return Scope{}, ErrBusy
	}
	if e != nil || actual != s.job.Scope {
		return Scope{}, ErrScope
	}
	return actual, nil
}
func (s *journalStore) Put(ctx context.Context, scope Scope, name string, data []byte) (Ref, error) {
	if s.guard != nil && !s.guard() {
		return Ref{}, ErrBusy
	}
	if scope != s.job.Scope {
		return Ref{}, ErrScope
	}
	if e := s.ctrl.beginIntent(ctx, s.job, name, data); e != nil {
		return Ref{}, e
	}
	if !leaseOK(s.guard) {
		if er := s.ctrl.recordSend(ctx, s.job.ID, name, Ref{}, ErrNotWritten); er != nil {
			return Ref{}, ErrJournal
		}
		return Ref{}, ErrNotWritten
	}
	r, e := s.remote.Put(ctx, scope, name, data)
	if !leaseOK(s.guard) {
		e = ErrUncertainCommit
	}
	if er := s.ctrl.recordSend(ctx, s.job.ID, name, r, e); er != nil {
		return r, ErrStorage
	}
	return r, e
}
func (s *journalStore) Get(ctx context.Context, scope Scope, r Ref, name string, size int) ([]byte, error) {
	if scope != s.job.Scope {
		return nil, ErrScope
	}
	i, e := s.ctrl.intent(ctx, s.job.ID, name)
	if e != nil || i.Ref != r || i.Size != size || i.Phase != "sent" && i.Phase != "verified" {
		return nil, ErrJournal
	}
	if !leaseOK(s.guard) {
		return nil, ErrBusy
	}
	b, e := s.remote.Get(ctx, scope, r, name, size)
	if !leaseOK(s.guard) {
		clear(b)
		return nil, ErrBusy
	}
	if e != nil || len(b) != size || hash(b) != i.SHA {
		return nil, ErrIntegrity
	}
	if e = s.ctrl.markVerified(ctx, s.job.ID, name, r); e != nil {
		return nil, e
	}
	return b, nil
}

// RunBackup coordinates trusted source + private stage + one durable job. All
// web/API callers must separately enforce admin auth, storage readiness,
// actual traffic/disk admission, and lifecycle cancellation. No scheduler
// or real-source binding is registered in this candidate.
func (c *Control) RunBackup(ctx context.Context, source *sql.DB, stageParent string, master []byte, st Store, limits Limits, now time.Time, automatic bool) (CatalogEntry, error) {
	return c.RunBackupChecked(ctx, source, stageParent, master, st, limits, now, automatic, nil)
}
func (c *Control) RunBackupChecked(ctx context.Context, source *sql.DB, stageParent string, master []byte, st Store, limits Limits, now time.Time, automatic bool, guard func() bool, onAdmitted ...func(Job)) (CatalogEntry, error) {
	if !c.mu.TryLock() {
		return CatalogEntry{}, ErrBusy
	}
	defer c.mu.Unlock()
	if guard != nil && !guard() {
		return CatalogEntry{}, ErrBusy
	}
	if !limits.valid() || !keyOK(master) || st == nil {
		return CatalogEntry{}, ErrInvalid
	}
	key, e := c.recovery(ctx, true)
	if e != nil {
		return CatalogEntry{}, e
	}
	defer clear(key)
	if hmac.Equal(key, master) {
		return CatalogEntry{}, ErrKey
	}
	ctx, cancel := context.WithTimeout(ctx, limits.Timeout)
	defer cancel()
	s, e := st.CurrentScope(ctx)
	if e != nil || s.OwnerID != c.ownerID {
		return CatalogEntry{}, ErrScope
	}
	if !leaseOK(guard) {
		return CatalogEntry{}, ErrBusy
	}
	j, e := c.Reserve(ctx, s, now, automatic)
	if e != nil {
		return CatalogEntry{}, e
	}
	for _, fn := range onAdmitted {
		if fn != nil {
			fn(j)
		}
	}
	committed := false
	defer func() {
		if !committed {
			c.failJob(j.ID)
		}
	}()
	stage, e := NewStage(stageParent)
	if e != nil {
		return CatalogEntry{}, e
	}
	defer stage.Close()
	if e = stage.snapshotChecked(ctx, source, master, limits, guard); e != nil {
		return CatalogEntry{}, e
	}
	checked := &journalStore{ctrl: c, job: j, remote: st, guard: guard}
	r, e := createWithID(ctx, checked, s, stage, master, key, limits, j.ID)
	if e != nil {
		return CatalogEntry{}, e
	}
	if !leaseOK(guard) {
		return CatalogEntry{}, ErrBusy
	}
	summary, e := InspectManifest(ctx, checked, s, r, key, limits)
	if e != nil {
		return CatalogEntry{}, e
	}
	if e = stage.Close(); e != nil {
		return CatalogEntry{}, e
	}
	if e = c.commit(ctx, j, r, summary, 0, guard); e != nil {
		return CatalogEntry{}, e
	}
	committed = true
	return CatalogEntry{ID: j.ID, Created: j.Created, Phase: "committed", Summary: &summary}, nil
}

// Finder is optional read-only exact opaque-marker reconciliation. It must
// prove full exact identity (including author, scope and document) and hash.
// No general search/list or destructive method is exposed.
type Finder interface {
	FindExact(context.Context, Scope, string, int, string, int64, Ref) (Ref, error)
}

func (c *Control) Reconcile(ctx context.Context, id string, st Store, stageParent string, limits Limits) (CatalogEntry, error) {
	return c.ReconcileChecked(ctx, id, st, stageParent, limits, nil)
}
func (c *Control) ReconcileChecked(ctx context.Context, id string, st Store, stageParent string, limits Limits, guard func() bool) (CatalogEntry, error) {
	if !leaseOK(guard) {
		return CatalogEntry{}, ErrBusy
	}
	if !c.mu.TryLock() {
		return CatalogEntry{}, ErrBusy
	}
	defer c.mu.Unlock()
	if !limits.valid() || st == nil {
		return CatalogEntry{}, ErrInvalid
	}
	j, e := c.job(ctx, id)
	if e != nil || j.Phase != "needs_reconciliation" {
		return CatalogEntry{}, ErrInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, limits.Timeout)
	defer cancel()
	i, e := c.intent(ctx, id, marker(id, -1))
	if errors.Is(e, sql.ErrNoRows) || e == nil && i.Phase == "not_written" {
		// Durable absence of any manifest send intent proves no *complete* backup.
		// Incomplete remote ciphertext parts are retained, never deleted.
		if !leaseOK(guard) {
			return CatalogEntry{}, ErrBusy
		}
		if _, e = c.db.ExecContext(ctx, "UPDATE backup_jobs SET phase='incomplete' WHERE id=? AND phase='needs_reconciliation'", id); e != nil {
			return CatalogEntry{}, ErrJournal
		}
		return CatalogEntry{ID: id, Created: j.Created, Phase: "incomplete"}, ErrNoManifest
	}
	if e != nil {
		return CatalogEntry{}, e
	}
	if e = scoped(ctx, st, j.Scope, limits); e != nil {
		return CatalogEntry{}, e
	}
	r := i.Ref
	if !r.valid() {
		finder, ok := st.(Finder)
		if !ok {
			return CatalogEntry{}, ErrUncertainCommit
		}
		fc, cc := context.WithTimeout(ctx, limits.CallTimeout)
		r, e = finder.FindExact(fc, j.Scope, i.Marker, i.Size, i.SHA, j.Created, i.Ref)
		cc()
		if e != nil || !r.valid() || i.Ref.MessageID > 0 && i.Ref.MessageID != r.MessageID {
			return CatalogEntry{}, ErrUncertainCommit
		}
	}
	receipt := Receipt{Version: Version, ID: id, Scope: j.Scope, Ref: r, Bytes: i.Size, SHA256: i.SHA}
	key, e := c.recovery(ctx, true)
	if e != nil {
		return CatalogEntry{}, e
	}
	defer clear(key)
	m, e := readManifest(ctx, st, j.Scope, receipt, key, limits)
	if e != nil {
		return CatalogEntry{}, e
	}
	defer clear(m.MasterKey)
	// Manifest was written only when preceding part intents verified. Check
	// every authenticated ordered reference against the durable journal.
	for _, p := range m.Parts {
		x, e := c.intent(ctx, id, marker(id, p.Index))
		if e != nil || x.Phase != "verified" || x.Ref != p.Ref || x.SHA != p.CipherSHA256 || x.Size != p.CipherBytes {
			return CatalogEntry{}, ErrIntegrity
		}
	}
	stage, e := NewStage(stageParent)
	if e != nil {
		return CatalogEntry{}, e
	}
	defer stage.Close()
	original, e := Restore(ctx, st, j.Scope, receipt, key, stage, limits)
	if e != nil {
		return CatalogEntry{}, e
	}
	clear(original)
	if e = stage.Close(); e != nil {
		return CatalogEntry{}, e
	}
	if !leaseOK(guard) {
		return CatalogEntry{}, ErrBusy
	}
	// Only after a full isolated restore do we promote the previously uncertain manifest.
	res, e := c.db.ExecContext(ctx, "UPDATE backup_intents SET phase='verified',message_id=?,document_id=? WHERE job_id=? AND marker=? AND sha=? AND size=?", r.MessageID, r.DocumentID, id, i.Marker, i.SHA, i.Size)
	if e != nil {
		return CatalogEntry{}, ErrJournal
	}
	n, e := res.RowsAffected()
	if e != nil || n != 1 {
		return CatalogEntry{}, ErrJournal
	}
	s := Summary{ID: id, SnapshotTime: m.CreatedAt, DatabaseBytes: m.TotalBytes, MetadataFiles: m.FileCount, ReferencedFileBytes: m.ReferencedFileBytes, PartCount: len(m.Parts)}
	validatedAt := time.Now().UTC().Unix()
	if e = c.commit(ctx, j, receipt, s, validatedAt, guard); e != nil {
		return CatalogEntry{}, e
	}
	return CatalogEntry{ID: id, Created: j.Created, Phase: "committed", Summary: &s, ValidatedAt: validatedAt}, nil
}

// PreviewRestore authenticates a catalogued snapshot and validates a fresh
// isolated restore; all plaintext is cleaned before returning a summary.
// No file, key, active DB path, or restart capability is returned.
func (c *Control) PreviewRestore(ctx context.Context, id string, st Store, stageParent string, limits Limits) (Summary, error) {
	return c.PreviewRestoreChecked(ctx, id, st, stageParent, limits, nil)
}
func (c *Control) PreviewRestoreChecked(ctx context.Context, id string, st Store, stageParent string, limits Limits, guard func() bool) (Summary, error) {
	if !leaseOK(guard) {
		return Summary{}, ErrBusy
	}
	if !c.mu.TryLock() {
		return Summary{}, ErrBusy
	}
	defer c.mu.Unlock()
	if !limits.valid() || st == nil {
		return Summary{}, ErrInvalid
	}
	j, e := c.job(ctx, id)
	if e != nil || j.Phase != "committed" || j.Receipt == nil {
		return Summary{}, ErrInvalid
	}
	key, e := c.recovery(ctx, true)
	if e != nil {
		return Summary{}, e
	}
	defer clear(key)
	stage, e := NewStage(stageParent)
	if e != nil {
		return Summary{}, e
	}
	defer stage.Close()
	k, e := Restore(ctx, st, j.Scope, *j.Receipt, key, stage, limits)
	if e != nil {
		return Summary{}, e
	}
	clear(k)
	s, e := InspectManifest(ctx, st, j.Scope, *j.Receipt, key, limits)
	if e != nil {
		return Summary{}, e
	}
	if e = stage.Close(); e != nil {
		return Summary{}, e
	}
	if !leaseOK(guard) {
		return Summary{}, ErrBusy
	}
	tx, e := c.db.BeginTx(ctx, nil)
	if e != nil {
		return Summary{}, ErrJournal
	}
	defer tx.Rollback()
	if proof := deploymentProof(ctx); proof != "" {
		if _, e = tx.ExecContext(ctx, "UPDATE backup_qualification SET restored=1 WHERE job_id=? AND proof=?", id, proof); e != nil {
			return Summary{}, ErrJournal
		}
	}
	res, e := tx.ExecContext(ctx, "UPDATE backup_jobs SET validated_at=? WHERE id=? AND phase='committed'", time.Now().UTC().Unix(), id)
	if e != nil {
		return Summary{}, ErrJournal
	}
	n, e := res.RowsAffected()
	if e != nil || n != 1 {
		return Summary{}, ErrJournal
	}
	if !leaseOK(guard) {
		return Summary{}, ErrBusy
	}
	if e = tx.Commit(); e != nil {
		return Summary{}, ErrJournal
	}
	return s, nil
}

func (c *Control) Entry(ctx context.Context, id string) (CatalogEntry, error) {
	j, e := c.job(ctx, id)
	if e != nil {
		return CatalogEntry{}, e
	}
	if j.Phase != "committed" {
		j.Summary = nil
	}
	return CatalogEntry{ID: j.ID, Created: j.Created, Phase: j.Phase, Summary: j.Summary, ValidatedAt: j.ValidatedAt}, nil
}
