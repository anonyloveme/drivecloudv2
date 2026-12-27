package api

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"telecloud/backupv2"
	"telecloud/config"
	"telecloud/hostbackup"
	"telecloud/tgclient"
	"telecloud/writers"
	"time"
)

var errProbe = errors.New("synthetic backup acceptance failed closed")

const maxProbeDocs = 8
const probeChunk = 64 << 10
const probeDBLimit = 6 * probeChunk

func probeHash(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

func probeReadURI(path string) string {
	p := filepath.ToSlash(path)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	u := url.URL{Scheme: "file", Path: p, RawQuery: "mode=ro&immutable=1&_pragma=trusted_schema(OFF)"}
	return u.String()
}
func probeSeal(key, plain []byte) ([]byte, error) {
	b, e := aes.NewCipher(key)
	if e != nil {
		return nil, errProbe
	}
	a, e := cipher.NewGCM(b)
	if e != nil {
		return nil, errProbe
	}
	nonce := make([]byte, a.NonceSize())
	if _, e = io.ReadFull(rand.Reader, nonce); e != nil {
		return nil, errProbe
	}
	return a.Seal(nonce, nonce, plain, nil), nil
}

type probeFixture struct {
	db                     *sql.DB
	master, recovery, wrap []byte
	payloadSHA             string
	docs                   int
	file                   string
}

func (f *probeFixture) close() {
	if f.db != nil {
		_ = f.db.Close()
	}
	clear(f.master)
	clear(f.recovery)
	clear(f.wrap)
}
func newProbeFixture(ctx context.Context, privateParent string) (*probeFixture, error) {
	f := &probeFixture{file: filepath.Join(privateParent, "synthetic-only.sqlite")}
	bad := func() (*probeFixture, error) { f.close(); return nil, errProbe }
	for _, k := range []*[]byte{&f.master, &f.recovery, &f.wrap} {
		b, e := backupv2.GenerateRecoveryKey()
		if e != nil {
			return bad()
		}
		*k = b
	}
	// Make a brand-new exclusive file; never accepts a caller-supplied DB path.
	file, e := os.OpenFile(f.file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return bad()
	}
	if e = file.Close(); e != nil {
		return bad()
	}
	db, e := sql.Open("sqlite", f.file+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(3000)")
	if e != nil {
		return bad()
	}
	f.db = db
	ddl := `CREATE TABLE settings(key TEXT PRIMARY KEY,value TEXT NOT NULL);
 CREATE TABLE schema_version(id TEXT PRIMARY KEY,version INTEGER);INSERT INTO schema_version VALUES('encryption',1);
 CREATE TABLE tg_sessions(session_id TEXT PRIMARY KEY,data BLOB NOT NULL);
 CREATE TABLE files(id INTEGER PRIMARY KEY,filename TEXT,path TEXT,owner TEXT,message_id INTEGER,size INTEGER,is_folder INTEGER,deleted_at TEXT);
 CREATE TABLE file_parts(id INTEGER PRIMARY KEY,file_id INTEGER REFERENCES files(id),message_id INTEGER,part_index INTEGER,size INTEGER);
 CREATE TABLE child_accounts(username TEXT,password_hash TEXT);
 CREATE TABLE sessions(token TEXT,username TEXT,expires_at TEXT);
 CREATE TABLE upload_tasks(id TEXT,owner TEXT);
 CREATE TABLE synthetic_payload(id INTEGER PRIMARY KEY,payload BLOB);
 INSERT INTO files VALUES(1,'qa-only-synthetic.txt','/','synthetic-test-owner',10,70,0,NULL);
 INSERT INTO file_parts VALUES(1,1,10,0,70);`
	if _, e = db.ExecContext(ctx, ddl); e != nil {
		return bad()
	}
	a, e := probeSeal(f.master, []byte("synthetic-only-fake-setting-not-a-credential"))
	if e != nil {
		return bad()
	}
	b, e := probeSeal(f.master, []byte("synthetic-only-fake-session-not-an-auth-key"))
	if e != nil {
		return bad()
	}
	if _, e = db.ExecContext(ctx, "INSERT INTO settings VALUES('api_id',?)", "enc:v1:"+base64.RawStdEncoding.EncodeToString(a)); e != nil {
		return bad()
	}
	if _, e = db.ExecContext(ctx, "INSERT INTO tg_sessions VALUES('synthetic',?)", b); e != nil {
		return bad()
	}
	payload := make([]byte, 120<<10)
	if _, e = io.ReadFull(rand.Reader, payload); e != nil {
		return bad()
	}
	f.payloadSHA = probeHash(payload)
	if _, e = db.ExecContext(ctx, "INSERT INTO synthetic_payload VALUES(1,?)", payload); e != nil {
		return bad()
	}
	clear(payload)
	var pages, pageSize int64
	if e = db.QueryRowContext(ctx, "PRAGMA page_count").Scan(&pages); e != nil {
		return bad()
	}
	if e = db.QueryRowContext(ctx, "PRAGMA page_size").Scan(&pageSize); e != nil || pageSize <= 0 || pages <= 0 || pages > probeDBLimit/pageSize {
		return bad()
	}
	n := pages * pageSize
	f.docs = int((n+probeChunk-1)/probeChunk) + 1
	if f.docs < 3 || f.docs >= maxProbeDocs {
		return bad()
	}
	return f, nil
}

type probeBoundedStore struct {
	remote                   backupv2.Store
	scope                    backupv2.Scope
	max, attempts, readbacks int
}

func (s *probeBoundedStore) CurrentScope(ctx context.Context) (backupv2.Scope, error) {
	x, e := s.remote.CurrentScope(ctx)
	if e != nil || x != s.scope {
		return backupv2.Scope{}, errProbe
	}
	return x, nil
}
func (s *probeBoundedStore) Put(ctx context.Context, scope backupv2.Scope, name string, data []byte) (backupv2.Ref, error) {
	// Count every application-level attempt, even definite-no-write, to keep
	// authorized synthetic append upper bound conservative. No Finder exposed.
	if scope != s.scope || s.attempts >= s.max || len(data) < 28 || len(data) > probeChunk+28 {
		return backupv2.Ref{}, errProbe
	}
	s.attempts++
	return s.remote.Put(ctx, scope, name, data)
}
func (s *probeBoundedStore) Get(ctx context.Context, scope backupv2.Scope, r backupv2.Ref, name string, size int) ([]byte, error) {
	if scope != s.scope || size < 28 || size > probeChunk+28 {
		return nil, errProbe
	}
	b, e := s.remote.Get(ctx, scope, r, name, size)
	if e == nil {
		s.readbacks++
	}
	return b, e
}

type probeResult struct {
	Status                 string `json:"status"`
	Phase                  string `json:"phase"`
	PlannedDocs            int    `json:"planned_ciphertext_documents"`
	Attempts               int    `json:"ciphertext_send_attempts"`
	Readbacks              int    `json:"verified_readback_calls"`
	Parts                  int    `json:"parts"`
	DatabaseBytes          int64  `json:"synthetic_database_bytes"`
	MetadataFiles          int64  `json:"synthetic_metadata_files"`
	ReferencedBytes        int64  `json:"synthetic_referenced_bytes"`
	RestoreVerified        bool   `json:"restore_verified"`
	SyntheticRowMatches    bool   `json:"synthetic_row_matches"`
	SyntheticMasterMatches bool   `json:"synthetic_master_matches"`
	NoLiveApply            bool   `json:"no_live_apply"`
}

func probeExercise(ctx context.Context, f *probeFixture, parent string, control *backupv2.Control, st backupv2.Store, scope backupv2.Scope, docs int) (out probeResult, e error) {
	out = probeResult{Status: "failed_closed", Phase: "reserve", PlannedDocs: f.docs, NoLiveApply: true}
	if docs <= 0 || docs > maxProbeDocs || f.docs > docs || scope.OwnerID != control.OwnerID() {
		return out, errProbe
	}
	b := &probeBoundedStore{remote: st, scope: scope, max: docs}
	defer func() { out.Attempts = b.attempts; out.Readbacks = b.readbacks }()
	l := backupv2.Limits{ChunkBytes: probeChunk, DatabaseBytes: probeDBLimit, Timeout: 6 * time.Minute, CallTimeout: 45 * time.Second}
	job, e := control.RunBackup(ctx, f.db, parent, f.master, b, l, time.Now(), false)
	if e != nil {
		out.Phase = "backup_or_reconciliation_required"
		return out, errProbe
	}
	out.Phase = "catalog"
	if job.Summary == nil || job.Summary.MetadataFiles != 1 || job.Summary.ReferencedFileBytes != 70 || job.Summary.PartCount+1 != f.docs {
		return out, errProbe
	}
	out.Parts = job.Summary.PartCount
	out.DatabaseBytes = job.Summary.DatabaseBytes
	out.MetadataFiles = job.Summary.MetadataFiles
	out.ReferencedBytes = job.Summary.ReferencedFileBytes
	receipt, e := control.ExportReceipt(ctx, job.ID)
	if e != nil {
		return out, errProbe
	}
	out.Phase = "restore_stage"
	stage, e := backupv2.NewStage(parent)
	if e != nil {
		return out, errProbe
	}
	defer stage.Close()
	restored, e := backupv2.Restore(ctx, b, scope, receipt, f.recovery, stage, l)
	if e != nil {
		return out, errProbe
	}
	out.SyntheticMasterMatches = bytes.Equal(restored, f.master)
	clear(restored)
	if !out.SyntheticMasterMatches {
		return out, errProbe
	}
	path, e := stage.VerifiedRestorePath()
	if e != nil {
		return out, errProbe
	}
	db, e := sql.Open("sqlite", probeReadURI(path))
	if e != nil {
		return out, errProbe
	}
	var payload []byte
	e = db.QueryRowContext(ctx, "SELECT payload FROM synthetic_payload WHERE id=1").Scan(&payload)
	defer clear(payload)
	closeErr := db.Close()
	out.SyntheticRowMatches = e == nil && closeErr == nil && probeHash(payload) == f.payloadSHA
	if !out.SyntheticRowMatches {
		return out, errProbe
	}
	if e = stage.Close(); e != nil {
		return out, errProbe
	}
	out.Phase = "restore_preview_receipt"
	s, e := control.PreviewRestore(ctx, job.ID, b, parent, l)
	if e != nil || s.ID != job.ID {
		return out, errProbe
	}
	item, e := control.Entry(ctx, job.ID)
	if e != nil || item.ValidatedAt <= 0 {
		return out, errProbe
	}
	out.RestoreVerified = true
	out.Status = "verified_synthetic_roundtrip"
	out.Phase = "completed"
	return out, nil
}

// BackupProbeGrant is an operator-local capability, not a JSON or UI input.
// The supervisor must consume its root-only durable nonce BEFORE calling and
// bind the short-lived proof to this exact binary, process generation, stage
// and scope. Validation failure or uncertain send is never an automatic retry.
type BackupProbeGrant interface {
	ConsumeOnce(context.Context) (release func(), err error)
	Valid() bool
	Scope() (account int64, kind string, peer int64)
	StageParent() string
	MaxDocuments() int
	Expires() time.Time
}
type probeReport struct {
	Run             hostbackup.RunProof `json:"run_proof"`
	Transport       string              `json:"transport"`
	Info            probeResult         `json:"info"`
	SourceUnchanged bool                `json:"source_unchanged"`
}

var usedProbe atomic.Bool

// ProbeRedeemer is the authenticated operator channel; it must call
// hostbackup.RedeemPrivateProbe for the actual peer and return its newly
// durable reply. A retained answer will not match the fresh random challenge.
type ProbeRedeemer func(context.Context, hostbackup.Charge, hostbackup.RuntimeID, string) (hostbackup.Redemption, error)
type runningProbe struct {
	b        *hostbackup.ProbeBinding
	redeem   ProbeRedeemer
	redeemed hostbackup.Redemption
	started  int64
	runtime  hostbackup.RuntimeID
}

func (g *runningProbe) Valid() bool { _, ok := g.b.Check(false); return ok }
func (g *runningProbe) Scope() (int64, string, int64) {
	p := g.b.Ticket().Target
	return p.Account, p.PeerKind, p.Peer
}
func (g *runningProbe) StageParent() string { return g.b.Ticket().Target.StagePath }
func (g *runningProbe) MaxDocuments() int   { return g.b.Ticket().Charge.MaxDocs }
func (g *runningProbe) Expires() time.Time  { return time.Unix(g.b.Ticket().Charge.Expires, 0) }
func (g *runningProbe) ConsumeOnce(c context.Context) (func(), error) {
	id, ok := g.b.Check(true)
	if !ok || g.redeem == nil {
		return nil, errProbe
	}
	var v [16]byte
	if _, e := io.ReadFull(rand.Reader, v[:]); e != nil {
		return nil, errProbe
	}
	challenge := hex.EncodeToString(v[:])
	ticket := g.b.Ticket()
	red, e := g.redeem(c, ticket.Charge, id, challenge)
	if e != nil || !red.Matches(ticket.Charge, challenge) || red.At > time.Now().Unix() {
		return nil, errProbe
	}
	durable, readErr := g.b.RootRedemption(challenge)
	if readErr != nil || durable != red {
		return nil, errProbe
	}
	g.redeemed = red
	g.runtime = id
	g.started = time.Now().Unix()
	return func() {}, nil
}

// Non-HTTP. The fixed read-only ticket, kernel identity and the concrete
// Telegram adapter are loaded here; production callers cannot supply a fake
// binding, fake store, data path, keys, destination or previous grant reply.
func RunBackupSyntheticOnce(ctx context.Context, cfg *config.Config, redeem ProbeRedeemer) (probeReport, error) {
	if cfg == nil || ctx == nil || redeem == nil {
		return probeReport{}, errProbe
	}
	b, e := hostbackup.OpenProbe(cfg.DatabasePath)
	if e != nil {
		return probeReport{}, errProbe
	}
	g := &runningProbe{b: b, redeem: redeem}
	out, e := runProbeFixture(ctx, g, func(c context.Context, owner string) (backupv2.Store, error) {
		return tgclient.NewBackupTelegramStore(c, cfg, owner)
	}, &usedProbe, func() (func(), bool) { return writers.Acquire(writers.Backup) })
	if e != nil {
		return probeReport{}, e
	}
	id, ok := b.Check(false)
	if !ok || id != g.runtime || out.Run.ActualAccount != b.Ticket().Target.Account || out.Run.ActualPeer != b.Ticket().Target.Peer || out.Run.ActualPeerKind != b.Ticket().Target.PeerKind {
		return probeReport{}, errProbe
	}
	out.Transport = "pinned_existing_main_session_telegram"
	out.Run.Charge = b.Ticket().Charge
	out.Run.Redeemed = g.redeemed
	out.Run.ActualRuntime = id
	out.Run.Started = g.started
	out.Run.Finished = time.Now().Unix()
	if out.Run.Finished >= g.Expires().Unix() {
		return probeReport{}, errProbe
	}
	return out, nil
}

type probeStorage struct {
	backupv2.Store
	guard func() bool
}

func (p *probeStorage) CurrentScope(c context.Context) (backupv2.Scope, error) {
	if !p.guard() {
		return backupv2.Scope{}, errProbe
	}
	return p.Store.CurrentScope(c)
}
func (p *probeStorage) Put(c context.Context, s backupv2.Scope, n string, b []byte) (backupv2.Ref, error) {
	if !p.guard() {
		return backupv2.Ref{}, errProbe
	}
	return p.Store.Put(c, s, n, b)
}
func (p *probeStorage) Get(c context.Context, s backupv2.Scope, r backupv2.Ref, n string, z int) ([]byte, error) {
	if !p.guard() {
		return nil, errProbe
	}
	return p.Store.Get(c, s, r, n, z)
}
func runProbeFixture(ctx context.Context, g BackupProbeGrant, newStore func(context.Context, string) (backupv2.Store, error), used *atomic.Bool, take func() (func(), bool)) (report probeReport, err error) {
	if ctx == nil || g == nil || used == nil || newStore == nil || take == nil || !g.Valid() {
		return report, errProbe
	}
	account, kind, peer := g.Scope()
	expires := g.Expires()
	cap := g.MaxDocuments()
	parent := g.StageParent()
	deadline := time.Until(expires)
	if account <= 0 || peer <= 0 || (kind != "channel" && kind != "chat") || cap <= 0 || cap > maxProbeDocs || deadline <= 0 || deadline > 8*time.Minute || !filepath.IsAbs(parent) {
		return report, errProbe
	}
	release, ok := take()
	if !ok || release == nil {
		return report, errProbe
	}
	defer release()
	if !used.CompareAndSwap(false, true) {
		return report, errProbe
	}
	d, e := g.ConsumeOnce(ctx)
	if e != nil || d == nil {
		return report, errProbe
	}
	defer d()
	c, cancel := context.WithDeadline(ctx, expires)
	defer cancel()
	valid := func() bool { return c.Err() == nil && g.Valid() && time.Now().Before(expires) }
	if !valid() {
		return report, errProbe
	}
	dir, e := os.MkdirTemp(parent, "synthetic-encrypted-probe-")
	if e != nil {
		return report, errProbe
	}
	// Only this newly allocated private subtree; never a caller-supplied original.
	defer os.RemoveAll(dir)
	f, e := newProbeFixture(c, dir)
	if e != nil {
		return report, errProbe
	}
	defer f.close()
	if f.docs > cap {
		return report, errProbe
	}
	ctrl, e := backupv2.OpenControl(dir, f.wrap)
	if e != nil {
		return report, errProbe
	}
	defer ctrl.Close()
	if ctrl.ConfigureRecovery(c, f.recovery, true) != nil || ctrl.ConfirmRecovery(c, f.recovery) != nil {
		return report, errProbe
	}
	remote, e := newStore(c, ctrl.OwnerID())
	if e != nil || remote == nil || !valid() {
		return report, errProbe
	}
	scope, e := remote.CurrentScope(c)
	if e != nil || scope.OwnerID != ctrl.OwnerID() || scope.AccountID != account || scope.PeerKind != kind || scope.PeerID != peer {
		return report, errProbe
	}
	r, e := probeExercise(c, f, dir, ctrl, &probeStorage{remote, valid}, scope, cap)
	if e != nil {
		return probeReport{Info: r}, errProbe
	}
	var payload []byte
	var rows, parts int
	if f.db.QueryRowContext(c, "SELECT payload FROM synthetic_payload WHERE id=1").Scan(&payload) != nil {
		return report, errProbe
	}
	defer clear(payload)
	if !valid() || f.db.QueryRowContext(c, "SELECT count(*) FROM files").Scan(&rows) != nil || f.db.QueryRowContext(c, "SELECT count(*) FROM file_parts").Scan(&parts) != nil || rows != 1 || parts != 1 || probeHash(payload) != f.payloadSHA || r.Attempts != f.docs || r.Readbacks < r.Attempts || !r.SyntheticMasterMatches || !r.SyntheticRowMatches || !r.RestoreVerified {
		return report, errProbe
	}
	actual, e := remote.CurrentScope(c)
	if e != nil || actual != scope || !valid() {
		return report, errProbe
	}
	return probeReport{Info: r, SourceUnchanged: true, Run: hostbackup.RunProof{ActualAccount: actual.AccountID, ActualPeer: actual.PeerID, ActualPeerKind: actual.PeerKind}}, nil
}
