// Package transaction implements the privileged supervisor's release state machine.
// This package does not accept requests from a browser. Only a fixed, locally
// provisioned authenticator, verifier and service adapter can be composed with it.
package transaction

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	ErrBusy     = errors.New("update_busy")
	ErrState    = errors.New("update_state_invalid")
	ErrApproval = errors.New("update_approval_invalid")
	ErrRelease  = errors.New("update_release_invalid")
	ErrControl  = errors.New("update_control_failed")
)
var hex64 = regexp.MustCompile("^[0-9a-f]{64}$")
var hex40 = regexp.MustCompile("^[0-9a-f]{40}$")
var hex32 = regexp.MustCompile("^[0-9a-f]{32}$")
var semver = regexp.MustCompile("^2[.](0|[1-9][0-9]{0,5})[.](0|[1-9][0-9]{0,5})$")

func hashOK(s string) bool { return hex64.MatchString(s) && s != strings.Repeat("0", 64) }
func digest(v any) string {
	b, e := json.Marshal(v)
	if e != nil {
		panic(e)
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

type Identity struct {
	Sequence       uint64
	Version        string
	Commit         string
	Schema         uint64
	ManifestSHA256 string
	ArtifactSHA256 string
	ArtifactBytes  int64
}

func (i Identity) Valid() bool {
	return i.Sequence > 0 && i.Sequence <= 1<<53-1 && semver.MatchString(i.Version) && hex40.MatchString(i.Commit) && i.Commit != strings.Repeat("0", 40) && i.Schema > 0 && i.Schema <= 1<<53-1 && hashOK(i.ManifestSHA256) && hashOK(i.ArtifactSHA256) && i.ArtifactBytes >= 64 && i.ArtifactBytes <= 256<<20
}
func newer(a, b Identity) bool {
	if !a.Valid() || !b.Valid() || a.Sequence <= b.Sequence || a.Schema != b.Schema {
		return false
	}
	x, y := strings.Split(a.Version, "."), strings.Split(b.Version, ".")
	for j := 1; j < 3; j++ {
		p, _ := strconv.Atoi(x[j])
		q, _ := strconv.Atoi(y[j])
		if p != q {
			return p > q
		}
	}
	return false
}

type Selection struct{ ReleaseID, ManifestSHA256, ArtifactSHA256 string }

func (i Identity) Selection() Selection {
	return Selection{fmt.Sprintf("drivecloud-v2-%d-%s", i.Sequence, i.Version), i.ManifestSHA256, i.ArtifactSHA256}
}

type Credentials struct{ SessionProof, Approval string } // ephemeral; NEVER persisted, logged or returned
type Authority interface {
	// Resolve verifies the current admin session and consumes the one-time
	// reauthentication ticket bound to this release. Must re-fetch/re-verify
	// signatures, expiry, anti-rollback ledger, schema and installed identity.
	Resolve(context.Context, Credentials, Selection, Identity) (Identity, error)
	// StillEligible revalidates the signature, expiry, anti-rollback floor, authorized
	// actor/approval scope and exact staged binary immediately before closure.
	StillEligible(context.Context, Identity, string) error
}

// Gate is the result of independently fencing actual sources. HTTP alone is
// not proof of quiescence. Each true flag means its admission is blocked AND
// all related application operations have drained, including write-only WebDAV/S3.
// Telegram here means intake closed, all app jobs ended; library-owned final
// session flush during graceful stop may occur until independently proven stopped.
type Gate struct {
	Public, API, WebDAV, S3, Vault, Upload, RemoteWorker, Google, Telegram, MaintenanceJobs bool
	Active                                                                                  int
	Service                                                                                 string
}

func (g Gate) OK(old Identity) bool {
	return g.Active == 0 && g.Public && g.API && g.WebDAV && g.S3 && g.Vault && g.Upload && g.RemoteWorker && g.Google && g.Telegram && g.MaintenanceJobs && g.Service == old.ArtifactSHA256
}

// SnapshotProof is not derived from row counts alone. Each digest commits
// to the full offline, descriptor-safe snapshot or manifest, including metadata.
type SnapshotProof struct{ App, Database, Schema, Rows, Key, Assets, Sessions, Worker, Config string }

func (p SnapshotProof) OK(old Identity) bool {
	return p.App == old.ArtifactSHA256 && hashOK(p.Database) && hashOK(p.Schema) && hashOK(p.Rows) && hashOK(p.Key) && hashOK(p.Assets) && hashOK(p.Sessions) && hashOK(p.Worker) && hashOK(p.Config)
}

type Health struct {
	Identity                                               Identity
	SnapshotSHA256                                         string
	Ready, Maintenance, Offline, NoWrites, NoSetup, NoJobs bool
}

func (h Health) OK(i Identity, proof string) bool {
	return h.Identity == i && h.SnapshotSHA256 == proof && h.Ready && h.Maintenance && h.Offline && h.NoWrites && h.NoSetup && h.NoJobs
}

type Driver interface {
	// Stage does not change the live service. Pin repository/architecture/artifact
	// and install data on a new private path; never run candidate code as root.
	Stage(context.Context, string, Identity, Identity) error
	Maintenance(context.Context, string, Identity) error
	Drain(context.Context, string, Identity) (Gate, error)
	StopOld(context.Context, string, Identity) error
	// Independently verify exact clean process exit, no writable app volume or old Telegram client,
	// closed ingress, fenced external broker, preserved original and correct source. Recheck while cloning.
	SealStopped(context.Context, string, Identity) error
	// SnapshotClone runs only after independently proving the old runtime stopped;
	// preserve the immutable original and use an owned clone for this transaction.
	SnapshotClone(context.Context, string, Identity) (SnapshotProof, error)
	// TrialOffline and repeated Probe must enforce no egress, no reusable Telegram
	// session activity, no automated jobs and read-only original/worker volumes.
	TrialOffline(context.Context, string, Identity, SnapshotProof) error
	ProbeOffline(context.Context, string, Identity, SnapshotProof) (Health, error)
	// RestoreBeforeActivation may only start the exact old service after proving
	// candidate stopped, maintenance closed, original intact and no side effects.
	// It MUST handle "not stopped yet"/partially completed preactivation paths
	// idempotently, safely release the old gate, and verify old public health.
	RestoreBeforeActivation(context.Context, string, Identity, Phase) error
	// ActivatePrivate may create real Telegram/session writes. Journal the
	// irreversible boundary BEFORE calling this. No automatic rollback thereafter.
	ActivatePrivate(context.Context, string, Identity, SnapshotProof) error
	VerifyPrivate(context.Context, string, Identity, SnapshotProof) error
	OpenPublic(context.Context, string, Identity) error
	VerifyPublic(context.Context, string, Identity) error
	// QuarantinePublic closes routing only; never destroys a possibly advanced clone
	// or reopens the old service. Must be idempotent even if admission is ambiguous.
	QuarantinePublic(context.Context, string, Identity) error
}
type Phase string

const (
	Accepted        Phase = "accepted"
	Preparing       Phase = "preparing"
	MaintPending    Phase = "maintenance_pending"
	Draining        Phase = "draining"
	StopPending     Phase = "stop_pending"
	SnapshotPending Phase = "snapshot_pending"
	TrialPending    Phase = "trial_pending"
	ActivatePending Phase = "activate_pending"
	OpenPending     Phase = "open_pending"
	Complete        Phase = "complete"
	RollbackPending Phase = "rollback_pending"
	RolledBack      Phase = "rolled_back"
	ManualRecovery  Phase = "manual_recovery"
	ManualForward   Phase = "manual_forward"
	Blocked         Phase = "blocked"
)

type Job struct {
	ID             string
	Old, Next      Identity
	Phase          Phase
	SnapshotSHA256 string
	Irreversible   bool
	Reason         string
	UpdatedUnix    int64
	ApplyReceipt   *ApplyReceipt `json:",omitempty"` // absent in legacy/unqualified jobs
}
type State struct {
	Format    int
	Revision  uint64
	Installed Identity
	Highest   Identity
	Job       *Job
}

func (s State) valid() bool {
	if s.Format != 1 || s.Revision == 0 || !s.Installed.Valid() || !s.Highest.Valid() || s.Highest.Sequence < s.Installed.Sequence {
		return false
	}
	j := s.Job
	if j == nil {
		return s.Installed == s.Highest
	}
	if !hex32.MatchString(j.ID) || !newer(j.Next, j.Old) || j.Next != s.Highest || j.UpdatedUnix < 1 || (j.ApplyReceipt != nil && !j.ApplyReceipt.ValidFor(*j)) {
		return false
	}
	switch j.Phase {
	case ActivatePending, OpenPending, Complete, ManualForward:
		if !j.Irreversible || !hashOK(j.SnapshotSHA256) {
			return false
		}
	case TrialPending:
		if !hashOK(j.SnapshotSHA256) || j.Irreversible {
			return false
		}
	case Accepted, Preparing, MaintPending, Draining, StopPending, SnapshotPending, RollbackPending, RolledBack, ManualRecovery, Blocked:
		if j.Irreversible {
			return false
		}
	default:
		return false
	}
	if j.Phase == Complete {
		return s.Installed == j.Next
	}
	return s.Installed == j.Old
}
func (s State) AllowsNew() bool {
	return s.valid() && (s.Job == nil || s.Job.Phase == Complete || s.Job.Phase == RolledBack || s.Job.Phase == Blocked)
}

type Store interface {
	Lock() (func(), error)
	Load() (State, error)
	Save(State) error
}
type Engine struct {
	store Store
	auth  Authority
	drv   Driver
	pause time.Duration
	now   func() time.Time
}

func New(store Store, auth Authority, drv Driver) (*Engine, error) {
	if store == nil || auth == nil || drv == nil {
		return nil, ErrState
	}
	return &Engine{store, auth, drv, 750 * time.Millisecond, time.Now}, nil
}

// Status returns bounded typed state, never trust credentials or progress from
// an earlier web session. Restrict detailed progress to authenticated admins.
func (e *Engine) Status() (State, error) {
	s, err := e.store.Load()
	if err != nil || !s.valid() {
		return State{}, ErrState
	}
	return s, nil
}

// Start returns an id only after a durable acceptance record. A lost response
// must be resolved using Status; never POST twice to "make sure". The runner is
// detached from the HTTP request and serializes all releases across processes.
func (e *Engine) Start(ctx context.Context, c Credentials, sel Selection) (string, error) {
	if ctx == nil || len(c.SessionProof) < 32 || len(c.SessionProof) > 256 || len(c.Approval) < 32 || len(c.Approval) > 256 || len(sel.ReleaseID) > 64 || !hashOK(sel.ManifestSHA256) || !hashOK(sel.ArtifactSHA256) {
		return "", ErrApproval
	}
	unlock, err := e.store.Lock()
	if err != nil {
		return "", err
	}
	owned := true
	defer func() {
		if owned {
			unlock()
		}
	}()
	s, err := e.Status()
	if err != nil {
		return "", err
	}
	if !s.AllowsNew() {
		return "", ErrBusy
	}
	v, err := e.auth.Resolve(ctx, c, sel, s.Installed)
	if err != nil {
		return "", ErrApproval
	}
	if v.Selection() != sel || !newer(v, s.Installed) || v.Sequence < s.Highest.Sequence || (v.Sequence == s.Highest.Sequence && v != s.Highest) || (v.Sequence > s.Highest.Sequence && !newer(v, s.Highest)) {
		return "", ErrRelease
	}
	b := make([]byte, 16)
	if _, err = rand.Read(b); err != nil {
		return "", ErrState
	}
	j := &Job{ID: hex.EncodeToString(b), Old: s.Installed, Next: v, Phase: Accepted, UpdatedUnix: e.now().Unix()}
	if a, ok := e.auth.(ApplyReceiptAuthority); ok {
		r, x := a.ApplyReceiptFor(ctx, c, *j)
		if x != nil || (r != nil && !r.ValidFor(*j)) || ctx.Err() != nil {
			return "", ErrApproval
		}
		if r != nil {
			copy := *r
			j.ApplyReceipt = &copy
		}
	}
	s.Job = j
	s.Highest = v
	s.Revision++
	if err = e.store.Save(s); err != nil {
		return "", ErrState
	}
	owned = false
	go func() {
		defer unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		e.run(ctx, s, c.SessionProof)
	}()
	return j.ID, nil
}
func (e *Engine) run(ctx context.Context, s State, session string) {
	if d, ok := e.drv.(interface{ ReleaseTransient(string) }); ok {
		defer d.ReleaseTransient(s.Job.ID)
	}
	// Any journal error halts immediately; the preceding write-ahead state is
	// the recovery authority. Never silently clear an uncertain journal.
	j := s.Job
	record := func(p Phase, reason string) bool {
		j.Phase = p
		j.Reason = reason
		j.UpdatedUnix = e.now().Unix()
		s.Revision++
		return e.store.Save(s) == nil
	}
	rollback := func(reason string) {
		if j.Irreversible {
			record(ManualForward, reason)
			return
		}
		from := j.Phase
		if !record(RollbackPending, reason) {
			return
		}
		r, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		if e.drv.RestoreBeforeActivation(r, j.ID, j.Old, from) != nil {
			record(ManualRecovery, "rollback_uncertain")
			return
		}
		record(RolledBack, reason)
	}
	id, old, next := j.ID, j.Old, j.Next
	if !record(Preparing, "") {
		return
	}
	if e.drv.Stage(ctx, id, old, next) != nil {
		record(Blocked, "stage_failed")
		return
	}
	if e.auth.StillEligible(ctx, next, session) != nil {
		record(Blocked, "approval_expired")
		return
	}
	if !record(MaintPending, "") {
		return
	}
	if e.drv.Maintenance(ctx, id, old) != nil {
		rollback("maintenance_uncertain")
		return
	}
	if !record(Draining, "") {
		return
	}
	g, er := e.drv.Drain(ctx, id, old)
	if er != nil || !g.OK(old) {
		rollback("writers_not_drained")
		return
	}
	if !record(StopPending, "") {
		return
	}
	if e.drv.StopOld(ctx, id, old) != nil {
		rollback("old_stop_uncertain")
		return
	}
	if e.drv.SealStopped(ctx, id, old) != nil {
		rollback("old_source_not_sealed")
		return
	}
	if !record(SnapshotPending, "") {
		return
	}
	p, er := e.drv.SnapshotClone(ctx, id, old)
	if er != nil || !p.OK(old) {
		rollback("snapshot_unverified")
		return
	}
	j.SnapshotSHA256 = digest(p)
	if !record(TrialPending, "") {
		return
	}
	if e.drv.TrialOffline(ctx, id, next, p) != nil {
		rollback("offline_trial_failed")
		return
	}
	for n := 0; n < 2; n++ {
		if n == 1 {
			select {
			case <-ctx.Done():
				rollback("offline_timeout")
				return
			case <-time.After(e.pause):
			}
		}
		h, er := e.drv.ProbeOffline(ctx, id, next, p)
		if er != nil || !h.OK(next, j.SnapshotSHA256) {
			rollback("offline_trial_unverified")
			return
		}
	}
	// Recheck envelope/asset/actor before the first real side-effect. This may
	// run with old app stopped; the verifier must read the sealed local proof.
	if e.auth.StillEligible(ctx, next, session) != nil {
		rollback("approval_expired")
		return
	}
	j.Irreversible = true
	if !record(ActivatePending, "") {
		return
	}
	if e.drv.ActivatePrivate(ctx, id, next, p) != nil {
		record(ManualForward, "private_activation_uncertain")
		return
	}
	if e.drv.VerifyPrivate(ctx, id, next, p) != nil {
		record(ManualForward, "private_health_failed")
		return
	}
	if !record(OpenPending, "") {
		return
	}
	quarantine := func(reason string) {
		qc, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if e.drv.QuarantinePublic(qc, id, next) != nil {
			reason = "public_quarantine_uncertain"
		}
		record(ManualForward, reason)
	}
	if e.drv.OpenPublic(ctx, id, next) != nil {
		quarantine("public_admission_uncertain")
		return
	}
	if e.drv.VerifyPublic(ctx, id, next) != nil {
		quarantine("public_health_failed")
		return
	}
	s.Installed = next
	record(Complete, "")
}

// CrashDisposition is read-only. An operator must reconcile a nonterminal
// record against actual container/data/gate state; NEVER replay a command or
// restore an old TG session solely from this journal after process restart.
func CrashDisposition(s State) string {
	if !s.valid() {
		return "hold_untrusted"
	}
	if s.AllowsNew() {
		return "settled"
	}
	if s.Job.Irreversible {
		return "hold_forward_only"
	}
	return "hold_pre_activation_reconcile"
}
