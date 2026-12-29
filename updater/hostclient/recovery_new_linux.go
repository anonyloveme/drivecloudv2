//go:build linux

package hostclient

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"telecloud/updater/gateway"
	tx "telecloud/updater/transaction"
	"time"
)

type OldStageIdentity struct {
	Version         string `json:"version"`
	Commit          string `json:"commit"`
	MigrationDigest string `json:"migration_digest"`
}
type oldStageRequest struct {
	Command   string           `json:"command"`
	Identity  OldStageIdentity `json:"identity"`
	Challenge string           `json:"challenge"`
	Boundary  string           `json:"external_irreversible_boundary_sha256"`
}
type oldStageEvidence struct {
	AdminConfigured             bool `json:"admin_configured"`
	AdminHashValid              bool `json:"admin_hash_valid"`
	SchemaVerified              bool `json:"schema_verified"`
	EmbeddedAssetsVerified      bool `json:"embedded_assets_verified"`
	ReceiptQuarantineVerified   bool `json:"receipt_quarantine_verified"`
	NoUnquarantinedTaskRows     bool `json:"no_unquarantined_task_rows"`
	NoPendingCleanupJobs        bool `json:"no_pending_cleanup_jobs"`
	CleanupHeld                 bool `json:"cleanup_held"`
	BackupHeld                  bool `json:"backup_held"`
	MainTelegramAuthorized      bool `json:"main_telegram_authorized"`
	MainTelegramRunning         bool `json:"main_telegram_running"`
	MainStorageIdentityVerified bool `json:"main_storage_identity_verified"`
	LogGroupVerified            bool `json:"log_group_verified"`
	MainSessionBuffered         bool `json:"main_session_buffered"`
	BotPoolParked               bool `json:"bot_pool_parked"`
	RemoteWorkerParked          bool `json:"remote_worker_parked"`
}

func (e oldStageEvidence) ready() bool {
	return e.AdminConfigured && e.AdminHashValid && e.SchemaVerified && e.EmbeddedAssetsVerified && e.ReceiptQuarantineVerified && e.NoUnquarantinedTaskRows && e.NoPendingCleanupJobs && e.CleanupHeld && e.BackupHeld && e.MainTelegramAuthorized && e.MainTelegramRunning && e.MainStorageIdentityVerified && e.LogGroupVerified && e.MainSessionBuffered && e.BotPoolParked && e.RemoteWorkerParked
}

type oldStageStatus struct {
	Phase     string           `json:"phase"`
	Identity  OldStageIdentity `json:"identity"`
	Challenge string           `json:"challenge,omitempty"`
	Ready     bool             `json:"ready_for_private_promotion"`
	Public    bool             `json:"public_http_admitted"`
	Writes    bool             `json:"possible_writes_boundary"`
	Boundary  string           `json:"external_irreversible_boundary_sha256,omitempty"`
	Evidence  oldStageEvidence `json:"evidence"`
}
type oldStageResponse struct {
	OK     bool           `json:"ok"`
	Error  string         `json:"error,omitempty"`
	Status oldStageStatus `json:"status"`
}

func freshOldStage(s oldStageStatus, i OldStageIdentity) bool {
	return i.Version != "" && i.Commit != "" && canonHex(i.MigrationDigest, 64) && s.Identity == i && s.Phase == "staged_closed" && s.Ready && s.Evidence.ready() && !s.Public && !s.Writes && s.Boundary == "" && canonHex(s.Challenge, 64)
}
func promotedOldStage(s oldStageStatus, i OldStageIdentity, boundary string) bool {
	return s.Identity == i && s.Phase == "promoted" && s.Public && s.Writes && !s.Ready && s.Challenge == "" && canonHex(boundary, 64) && s.Boundary == boundary
}

// Restrict old stage control to a previously verified running signed original,
// never a supplied socket path. Both the socket and its mounted directory are
// checked in the old process root, and the kernel authenticates the listener.
func (d *Docker) oldStageCall(ctx context.Context, x RuntimeIntent, o Observed, req oldStageRequest, check CandidateCheckPortable) (oldStageStatus, error) {
	var zero oldStageStatus
	if ctx == nil || os.Geteuid() != 0 || check == nil || check(ctx) != nil || (req.Command != "status" && req.Command != "promote") {
		return zero, ErrRuntime
	}
	if req.Command == "status" && (req.Identity != (OldStageIdentity{}) || req.Challenge != "" || req.Boundary != "") {
		return zero, ErrRuntime
	}
	if req.Command == "promote" && (!canonHex(req.Challenge, 64) || !canonHex(req.Boundary, 64)) {
		return zero, ErrRuntime
	}
	observe := func() (writerEndpoint, os.FileInfo, error) {
		b, e := d.BindLiveDB(ctx, x.Old.Identity, x.Old.Run, x.Old.Data, x.Old.DB)
		if e != nil || b.Seen != o {
			return writerEndpoint{}, nil, ErrRuntime
		}
		c, e := d.inspect(ctx, x.Old.Run.CID)
		if e != nil {
			return writerEndpoint{}, nil, e
		}
		ep, e := protectedWriterEndpoint(c, x.Old.Run, o)
		if e != nil {
			return ep, nil, e
		}
		live := filepath.Join(d.proc, strconv.Itoa(ep.pid), "root/app/control")
		info, e := os.Stat(live)
		if e != nil || !os.SameFile(info, ep.ds) {
			return ep, nil, ErrRuntime
		}
		ep.path = filepath.Join(ep.dir, "stage.sock")
		st, e := os.Lstat(ep.path)
		if e != nil || st.Mode()&os.ModeSocket == 0 || st.Mode().Perm() != 0660 {
			return ep, nil, ErrRuntime
		}
		u := st.Sys().(*syscall.Stat_t)
		if u.Uid != appUID || u.Gid != appUID || u.Nlink != 1 {
			return ep, nil, ErrRuntime
		}
		info, e = os.Lstat(filepath.Join(live, "stage.sock"))
		if e != nil || !os.SameFile(info, st) {
			return ep, nil, ErrRuntime
		}
		return ep, st, nil
	}
	a, st, e := observe()
	if e != nil {
		return zero, e
	}
	stable := func() bool {
		b, s, e := observe()
		return e == nil && a.pid == b.pid && a.path == b.path && os.SameFile(a.ds, b.ds) && os.SameFile(st, s)
	}
	ctx, cancel := context.WithTimeout(ctx, 200*time.Second)
	defer cancel()
	var nd net.Dialer
	c, e := nd.DialContext(ctx, "unix", a.path)
	if e != nil {
		return zero, e
	}
	defer c.Close()
	sock, ok := c.(*net.UnixConn)
	if !ok {
		return zero, ErrRuntime
	}
	fd, e := sock.SyscallConn()
	if e != nil {
		return zero, e
	}
	peer := false
	e = fd.Control(func(v uintptr) {
		u, e := syscall.GetsockoptUcred(int(v), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
		peer = e == nil && u != nil && u.Uid == appUID && u.Gid == appUID && int(u.Pid) == a.pid
	})
	if e != nil || !peer || !stable() || check(ctx) != nil {
		return zero, ErrRuntime
	}
	dl, _ := ctx.Deadline()
	if c.SetDeadline(dl) != nil {
		return zero, ErrRuntime
	}
	done := context.AfterFunc(ctx, func() { c.Close() })
	defer done()
	b, e := json.Marshal(req)
	if e != nil || len(b) > 4096 {
		return zero, ErrRuntime
	}
	b = append(b, '\n')
	if n, e := c.Write(b); e != nil || n != len(b) {
		return zero, ErrRuntime
	}
	raw, e := bufio.NewReaderSize(c, 8193).ReadSlice('\n')
	if e != nil || len(raw) > 8193 || !stable() || check(ctx) != nil {
		return zero, ErrRuntime
	}
	raw = bytes.TrimSuffix(raw, []byte("\n"))
	var out oldStageResponse
	if json.Unmarshal(raw, &out) != nil {
		return zero, ErrRuntime
	}
	exact, e := json.Marshal(out)
	if e != nil || !bytes.Equal(exact, raw) || !out.OK || out.Error != "" {
		return zero, ErrRuntime
	}
	return out.Status, nil
}

type Recovery struct {
	Docker              *Docker
	Route               Router
	Broker              *WorkerBarrier
	Store               tx.Store
	VerifyNoAliases     func(context.Context, RuntimeBinding) error
	VerifyLiveIsolation func(context.Context, RuntimeIntent, Observed) error
	// Enrollment must be verified independently from the observed candidate.
	PrepareOldRestart func(context.Context, RuntimeIntent) error
	ExpectedStage     func(context.Context, RuntimeIntent, Observed) (OldStageIdentity, error)
	ProveOld          func(context.Context, RuntimeIntent, Observed) (PrivateAdmission, error)
	ProveOldPublic    func(context.Context, RuntimeIntent, Observed) error
}

func (r *Recovery) ready() bool {
	return r != nil && r.Docker != nil && r.Route.Call != nil && r.Route.Now != nil && r.Broker != nil && r.Store != nil && r.VerifyNoAliases != nil && r.VerifyLiveIsolation != nil && r.ProveOld != nil && r.ProveOldPublic != nil
}
func (r *Recovery) journal(ctx context.Context, x RuntimeIntent, irreversible bool) error {
	if ctx == nil || ctx.Err() != nil || (r == nil || r.Store == nil || r.Route.Call == nil) || !x.Old.basic(x.Old.Identity) || x.Artifact.Transaction != x.Job || x.Artifact.SHA256 != x.Next.ArtifactSHA256 {
		return ErrRuntime
	}
	s, e := r.Store.Load()
	if e != nil || !recoveryJournal(s, x.Job, x.Old.Identity, x.Next, irreversible) {
		return ErrRuntime
	}
	return nil
}
func missingAt(root, name string) bool {
	_, e := os.Lstat(filepath.Join(root, name))
	return os.IsNotExist(e)
}
func (r *Recovery) before(ctx context.Context, x RuntimeIntent) error {
	if r.journal(ctx, x, false) != nil {
		return ErrRuntime
	}
	root, e := jobDir(x.Job)
	if e != nil {
		return e
	}
	entries, e := os.ReadDir(root)
	if e != nil || len(entries) > 4096 {
		return ErrRuntime
	}
	for _, v := range entries {
		n := v.Name()
		if strings.HasPrefix(n, "private-") && n != "private-control" || n == "promoted-runtime.json" {
			return ErrRuntime
		}
	}
	return nil
}
func (r *Recovery) Quarantine(ctx context.Context, x RuntimeIntent) error {
	if r.journal(ctx, x, true) != nil {
		return ErrRuntime
	}
	p, e := LoadMaintenanceIntent(x.Job, x.Old.Identity.ArtifactSHA256)
	if e != nil {
		return e
	}
	return r.Route.QuarantineNext(ctx, p, x.Next.ArtifactSHA256, func(c context.Context) error { return r.journal(c, x, true) })
}

// Enumerate exact job-related Docker objects, without using mutable names to
// select a signal target. Unknown or private candidates cannot be rolled back.
func (r *Recovery) related(ctx context.Context, x RuntimeIntent) (string, error) {
	body, e := r.Docker.req(ctx, "GET", "/v1.41/containers/json?all=1", 200, 4<<20, nil)
	if e != nil {
		return "", e
	}
	var rows []struct {
		ID     string
		Names  []string
		Labels map[string]string
	}
	if json.Unmarshal(body, &rows) != nil || rows == nil || len(rows) > 1024 {
		return "", ErrRuntime
	}
	trial := ""
	want := "/drivecloud-v2-trial-" + x.Job
	for _, v := range rows {
		if !canonHex(v.ID, 64) {
			return "", ErrRuntime
		}
		isTrial, private := false, false
		for _, n := range v.Names {
			isTrial = isTrial || n == want
			private = private || n == "/drivecloud-v2-private-"+x.Job
		}
		label := v.Labels["io.drivecloud.update.job"] == x.Job
		if private || label && !isTrial || isTrial && (!label || v.Labels["io.drivecloud.update.artifact"] != x.Next.ArtifactSHA256 || trial != "") {
			return "", ErrRuntime
		}
		if isTrial {
			trial = v.ID
		}
	}
	return trial, nil
}

// Never remove a disposable trial or repeat an ambiguous stop. Verified exited
// or never-started offline containers are safe to keep for diagnosis.
func (r *Recovery) trial(ctx context.Context, x RuntimeIntent, closed CandidateCheckPortable, canStop bool) error {
	if r.before(ctx, x) != nil || closed(ctx) != nil {
		return ErrRuntime
	}
	root, e := jobDir(x.Job)
	if e != nil {
		return e
	}
	cid, e := r.related(ctx, x)
	if e != nil {
		return e
	}
	if missingAt(root, "trial-create-intent.json") {
		if cid != "" || !missingAt(root, "trial-candidate.json") || !missingAt(root, "trial-start-intent.json") || !missingAt(root, "trial-observed.json") {
			return ErrRuntime
		}
		return nil
	}
	p, e := LoadCandidatePin(x.Job, x.Next.ArtifactSHA256, false)
	if e != nil || p.CID != cid || p.Plan.Private || p.Plan.Original != x.Old.Data.Path {
		return ErrRuntime
	}
	c, e := r.Docker.inspect(ctx, p.CID)
	if e != nil || !p.matches(c) || !p.Plan.inode() {
		return ErrRuntime
	}
	if candidateCreated(c.State) {
		if !missingAt(root, "trial-start-intent.json") {
			return ErrRuntime
		}
		return r.Docker.others(ctx, p.CID, p.Plan.data())
	}
	if !c.State.Running {
		return r.Docker.SealCandidate(ctx, p)
	}
	if !canStop || !missingAt(root, "trial-stop-intent.json") || !missingAt(root, "trial-rollback-stop-intent.json") {
		return ErrRuntime
	}
	var prior Observed
	if readOnce(root, "trial-observed.json", &prior) != nil {
		return ErrRuntime
	}
	live, e := r.Docker.ObserveCandidate(ctx, p)
	if e != nil || live != prior || closed(ctx) != nil || writeOnce(root, "trial-rollback-stop-intent.json", prior) != nil {
		return ErrRuntime
	}
	proof := func(c context.Context) error {
		if r.before(c, x) != nil || closed(c) != nil {
			return ErrRuntime
		}
		return nil
	}
	if r.Docker.StopCandidate(ctx, p, prior, proof) != nil {
		return ErrRuntime
	}
	return r.Docker.SealCandidate(ctx, p)
}
func (r *Recovery) old(ctx context.Context, x RuntimeIntent, o Observed) error {
	b, e := r.Docker.BindLiveDB(ctx, x.Old.Identity, x.Old.Run, x.Old.Data, x.Old.DB)
	if e != nil || b.Seen != o {
		return ErrRuntime
	}
	if r.Docker.others(ctx, x.Old.Run.CID, x.Old.Data.Path) != nil {
		return ErrRuntime
	}
	return r.VerifyLiveIsolation(ctx, x, o)
}
func (r *Recovery) workerState(ctx context.Context, x RuntimeIntent) (bool, error) {
	if r.Broker.Pins.Check(ctx) != nil {
		return false, ErrRuntime
	}
	var closed bool
	e := (workerFence{WorkerFenceDir, 0, true}).locked(ctx, false, func(s fenceRecord) error {
		if s.Closed && (s.Job != x.Job || s.Artifact != x.Next.ArtifactSHA256) {
			return ErrRuntime
		}
		closed = s.Closed
		return nil
	})
	return closed, e
}
func (r *Recovery) writerState(ctx context.Context, x RuntimeIntent, o Observed) (WriterState, error) {
	if r.old(ctx, x, o) != nil {
		return WriterState{}, ErrRuntime
	}
	s, e := r.Docker.WriterCall(ctx, x.Old.Run, o, "discover", WriterJob{})
	if e != nil || s.Fenced && (s.Job != x.Job || s.SHA != x.Next.ArtifactSHA256) {
		return WriterState{}, ErrRuntime
	}
	return s, nil
}
func (r *Recovery) oldUp(ctx context.Context, x RuntimeIntent) (Observed, error) {
	root, e := jobDir(x.Job)
	if e != nil {
		return Observed{}, e
	}
	b, e := r.Docker.BindLiveDB(ctx, x.Old.Identity, x.Old.Run, x.Old.Data, x.Old.DB)
	if e != nil {
		return Observed{}, e
	}
	if b.Seen == x.Old.Seen {
		if !missingAt(root, "old-restore-start-intent.json") {
			return Observed{}, ErrRuntime
		}
		return b.Seen, nil
	}
	var started RuntimeBinding
	var seen Observed
	if readOnce(root, "old-restore-start-intent.json", &started) != nil || started != x.Old || readOnce(root, "old-restore-observed.json", &seen) != nil || seen != b.Seen {
		return Observed{}, ErrRuntime
	}
	return seen, nil
}
func (r *Recovery) stageIdentity(ctx context.Context, x RuntimeIntent, o Observed) (OldStageIdentity, error) {
	if r.ExpectedStage == nil {
		return OldStageIdentity{}, ErrRuntime
	}
	v, e := r.ExpectedStage(ctx, x, o)
	if e != nil || v.Version != x.Old.Identity.Version || v.Commit != x.Old.Identity.Commit || !canonHex(v.MigrationDigest, 64) {
		return OldStageIdentity{}, ErrRuntime
	}
	return v, nil
}

type oldPromoteIntent struct {
	Job, Artifact string
	Source        Observed
	Stage         OldStageIdentity
	Challenge     string
}

func (r *Recovery) promoteOld(ctx context.Context, x RuntimeIntent, o Observed, check CandidateCheckPortable) error {
	id, e := r.stageIdentity(ctx, x, o)
	if e != nil {
		return e
	}
	root, e := jobDir(x.Job)
	if e != nil {
		return e
	}
	status, e := r.Docker.oldStageCall(ctx, x, o, oldStageRequest{Command: "status"}, check)
	if e != nil {
		return e
	}
	var receipt oldPromoteIntent
	name := "old-restore-promotion-intent.json"
	if !missingAt(root, name) {
		if readOnce(root, name, &receipt) != nil || receipt.Job != x.Job || receipt.Artifact != x.Old.Identity.ArtifactSHA256 || receipt.Source != o || receipt.Stage != id || !canonHex(receipt.Challenge, 64) {
			return ErrRuntime
		}
		raw, _ := json.Marshal(receipt)
		if promotedOldStage(status, id, sha(raw)) {
			return nil
		}
		return ErrRuntime
	}
	if !freshOldStage(status, id) {
		return ErrRuntime
	}
	receipt = oldPromoteIntent{x.Job, x.Old.Identity.ArtifactSHA256, o, id, status.Challenge}
	if writeOnce(root, name, receipt) != nil || check(ctx) != nil {
		return ErrRuntime
	}
	raw, _ := json.Marshal(receipt)
	boundary := sha(raw)
	s, e := r.Docker.oldStageCall(ctx, x, o, oldStageRequest{"promote", id, receipt.Challenge, boundary}, check)
	if e != nil || !promotedOldStage(s, id, boundary) {
		return ErrRuntime
	}
	return nil
}
func (r *Recovery) canReleaseWorker(ctx context.Context, x RuntimeIntent, o Observed, check CandidateCheckPortable) (bool, error) {
	state, e := r.writerState(ctx, x, o)
	if e != nil {
		return false, e
	}
	if !state.Fenced || state.ReadyToRelease {
		return true, nil
	}
	// Staged restart is still closed and has not flushed session state. Broker
	// must be healthy before a private stage can activate its worker client.
	if o == x.Old.Seen {
		return false, ErrRuntime
	}
	id, e := r.stageIdentity(ctx, x, o)
	if e != nil {
		return false, e
	}
	s, e := r.Docker.oldStageCall(ctx, x, o, oldStageRequest{Command: "status"}, check)
	return e == nil && freshOldStage(s, id), e
}

func (r *Recovery) Restore(ctx context.Context, x RuntimeIntent, from tx.Phase) error {
	if !r.ready() || !recoveryFrom(from) || r.before(ctx, x) != nil {
		return ErrRuntime
	}
	root, e := jobDir(x.Job)
	if e != nil {
		return e
	}
	p, e := LoadMaintenanceIntent(x.Job, x.Old.Identity.ArtifactSHA256)
	noRoute := e != nil && missingAt(root, "route-intent.json") && from == tx.MaintPending
	if e != nil && !noRoute {
		return ErrRuntime
	}
	// Read-only settle path: the route never closed, or old open ack was lost.
	checkOldOpen := func(c context.Context, phase recoveryRoute) (Observed, error) {
		if r.before(c, x) != nil {
			return Observed{}, ErrRuntime
		}
		v, e := r.Route.status(c)
		if e != nil {
			return Observed{}, e
		}
		if noRoute {
			if !v.Status.Open || v.Status.ReleaseSHA != x.Old.Identity.ArtifactSHA256 {
				return Observed{}, ErrRuntime
			}
		} else if routeObservation(p, x.Next.ArtifactSHA256, v) != phase {
			return Observed{}, ErrRuntime
		}
		o, e := r.oldUp(c, x)
		if e != nil || r.old(c, x, o) != nil {
			return Observed{}, ErrRuntime
		}
		if phase == routeOldOpen && o != x.Old.Seen || o == x.Old.Seen && !recoveryMayReopenRunning(from, !missingAt(root, "old-stop-intent.json")) {
			return Observed{}, ErrRuntime
		}
		return o, nil
	}
	status, e := r.Route.status(ctx)
	if e != nil {
		return e
	}
	phase := routeObservation(p, x.Next.ArtifactSHA256, status)
	if noRoute || phase == routeOldOpen || phase == routeRestoredOld {
		if !noRoute && phase == routeOldOpen && from != tx.MaintPending {
			return ErrRuntime
		}
		if noRoute {
			phase = routeOldOpen
		}
		proof := func(c context.Context) error { _, e := checkOldOpen(c, phase); return e }
		o, e := checkOldOpen(ctx, phase)
		if e != nil || r.trial(ctx, x, proof, false) != nil {
			return ErrRuntime
		}
		s, e := r.writerState(ctx, x, o)
		if e != nil || s.Fenced {
			return ErrRuntime
		}
		f, e := r.workerState(ctx, x)
		if e != nil || f {
			return ErrRuntime
		}
		a, e := r.ProveOld(ctx, x, o)
		if e != nil || !validAdmission(a) || a.Target != x.Old.Identity.ArtifactSHA256 || r.ProveOldPublic(ctx, x, o) != nil {
			return ErrRuntime
		}
		if r.saveRestored(ctx, x, o) != nil {
			return ErrRuntime
		}
		return proof(ctx)
	}
	if phase != routeClosedOld {
		return ErrRuntime
	}
	closed := func(c context.Context) error {
		if r.before(c, x) != nil {
			return ErrRuntime
		}
		return r.Route.ProveClosed(c, p)
	}
	sealedTrial := func(c context.Context) error { return r.trial(c, x, closed, false) }
	var o Observed
	var stageRestart bool
	live := func(c context.Context) error {
		if closed(c) != nil || sealedTrial(c) != nil || r.old(c, x, o) != nil {
			return ErrRuntime
		}
		return nil
	}
	restoreOld := func(c context.Context) error {
		var e error
		o, e = r.oldUp(c, x)
		if e == nil {
			if o == x.Old.Seen && !recoveryMayReopenRunning(from, !missingAt(root, "old-stop-intent.json")) {
				return ErrRuntime
			}
			return live(c)
		}
		if from != tx.StopPending && from != tx.SnapshotPending && from != tx.TrialPending {
			return ErrRuntime
		}
		var stop Observed
		if readOnce(root, "old-stop-intent.json", &stop) != nil || stop != x.Old.Seen {
			return ErrRuntime
		}
		if r.PrepareOldRestart == nil || !missingAt(root, "old-restore-start-intent.json") || r.PrepareOldRestart(c, x) != nil {
			return ErrRuntime
		}
		// Prove old stopped and private candidate never existed before any start.
		canStart := func(c context.Context) error {
			if closed(c) != nil || sealedTrial(c) != nil || r.Broker.ProveFrozen(c, x.writer()) != nil || r.Docker.Seal(c, x.Old.Run) != nil || r.VerifyNoAliases(c, x.Old) != nil || r.Docker.proveNoAppBeforeRestart(c, x) != nil {
				return ErrRuntime
			}
			return nil
		}
		if canStart(c) != nil {
			return ErrRuntime
		}
		obj, e := r.Docker.inspect(c, x.Old.Run.CID)
		if e != nil || !obj.matches(x.Old.Run) {
			return ErrRuntime
		}
		for _, a := range obj.Args {
			if strings.TrimLeft(a, "-") == "staged-readiness" {
				stageRestart = true
			}
		}
		if stageRestart && r.ExpectedStage == nil {
			return ErrRuntime
		}
		startErr := r.Docker.StartSealedOriginal(c, x, canStart)
		if !startMayObserve(c, startErr) {
			return ErrRuntime
		}
		uncertain := startErr == errStartAckUnknown
		timer := time.NewTimer(35 * time.Second)
		defer timer.Stop()
		ticker := time.NewTicker(200 * time.Millisecond)
		defer ticker.Stop()
		for {
			b, e := r.Docker.BindLiveDB(c, x.Old.Identity, x.Old.Run, x.Old.Data, x.Old.DB)
			if e == nil && b.Seen != x.Old.Seen {
				if uncertain {
					var exact RuntimeBinding
					if readOnce(root, "old-restore-start-intent.json", &exact) != nil || exact != x.Old ||
						closed(c) != nil || sealedTrial(c) != nil || r.old(c, x, b.Seen) != nil || c.Err() != nil {
						return ErrRuntime
					}
					select {
					case <-timer.C:
						return ErrRuntime
					default:
					}
				}
				if writeOnce(root, "old-restore-observed.json", b.Seen) != nil {
					return ErrRuntime
				}
				o = b.Seen
				return live(c)
			}
			select {
			case <-c.Done():
				return ErrRuntime
			case <-timer.C:
				return ErrRuntime
			case <-ticker.C:
			}
		}
	}
	worker := func(c context.Context) error {
		if live(c) != nil {
			return ErrRuntime
		}
		yes, e := r.workerState(c, x)
		if e != nil {
			return e
		}
		if o != x.Old.Seen {
			wait, cancel := context.WithTimeout(c, 110*time.Second)
			defer cancel()
			t := time.NewTicker(500 * time.Millisecond)
			defer t.Stop()
			for {
				allowed, e := r.canReleaseWorker(wait, x, o, live)
				if e == nil && allowed {
					break
				}
				select {
				case <-wait.Done():
					return ErrRuntime
				case <-t.C:
				}
			}
		} else {
			allowed, e := r.canReleaseWorker(c, x, o, live)
			if e != nil || !allowed {
				return ErrRuntime
			}
		}

		if !yes {
			return nil
		}
		return r.Broker.Release(c, x.writer(), func(c context.Context) error {
			if live(c) != nil {
				return ErrRuntime
			}
			ok, e := r.canReleaseWorker(c, x, o, live)
			if e != nil || !ok {
				return ErrRuntime
			}
			return nil
		})
	}
	// Restore of a staged earlier release needs a new old-only promotion. Its
	// receipt is written before dispatch; ambiguous acknowledgement never replays.
	writers := func(c context.Context) error {
		if live(c) != nil {
			return ErrRuntime
		}
		f, e := r.workerState(c, x)
		if e != nil || f {
			return ErrRuntime
		}
		s, e := r.writerState(c, x, o)
		if e != nil {
			return e
		}
		if o != x.Old.Seen {
			obj, e := r.Docker.inspect(c, x.Old.Run.CID)
			if e != nil || !obj.matches(x.Old.Run) {
				return ErrRuntime
			}
			for _, a := range obj.Args {
				if strings.TrimLeft(a, "-") == "staged-readiness" {
					stageRestart = true
				}
			}
			if stageRestart && r.promoteOld(c, x, o, live) != nil {
				return ErrRuntime
			}
		}
		if s, e = r.writerState(c, x, o); e != nil {
			return e
		}
		if !s.Fenced {
			return nil
		}
		if !s.ReadyToRelease {
			return ErrRuntime
		}
		_, e = r.Docker.WriterCall(c, x.Old.Run, o, "release", x.writer())
		if e != nil {
			return e
		}
		s, e = r.writerState(c, x, o)
		if e != nil || s.Fenced {
			return ErrRuntime
		}
		return nil
	}
	private := func(c context.Context) (PrivateAdmission, error) {
		if live(c) != nil {
			return PrivateAdmission{}, ErrRuntime
		}
		s, e := r.writerState(c, x, o)
		if e != nil || s.Fenced {
			return PrivateAdmission{}, ErrRuntime
		}
		f, e := r.workerState(c, x)
		if e != nil || f {
			return PrivateAdmission{}, ErrRuntime
		}
		a, e := r.ProveOld(c, x, o)
		if e != nil || !validAdmission(a) || a.Target != x.Old.Identity.ArtifactSHA256 {
			return PrivateAdmission{}, ErrRuntime
		}
		return a, nil
	}
	steps := recoverySteps{
		prove: func(c context.Context) error { return r.before(c, x) },
		trial: func(c context.Context) error { return r.trial(c, x, closed, true) },
		old:   restoreOld, worker: worker, writers: writers,
		private: func(c context.Context) error {
			if _, e := private(c); e != nil {
				return e
			}
			return r.saveRestored(c, x, o)
		},
		open: func(c context.Context) error {
			return r.Route.Open(c, p, x.Old.Identity.ArtifactSHA256, private, PublishAdmissionGrant)
		},
		public: func(c context.Context) error {
			if r.Route.ProveOpen(c, p, x.Old.Identity.ArtifactSHA256) != nil || r.old(c, x, o) != nil {
				return ErrRuntime
			}
			return r.ProveOldPublic(c, x, o)
		},
	}
	// A failed reopen/probe remains manual recovery. If exact route just reopened
	// old, close it by this same transaction/epoch, no mutation of either data tree.
	if e := steps.run(ctx); e != nil {
		q, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if r.before(q, x) == nil {
			if v, e := r.Route.status(q); e == nil && routeObservation(p, x.Next.ArtifactSHA256, v) == routeRestoredOld {
				if v, e = r.Route.q(q, gateReq("fence", p, p.OpenEpoch+2, p.Old)); e == nil && !v.Status.Open && v.Status.Epoch == p.OpenEpoch+3 && v.Status.ReleaseSHA == p.Old {
					_, _ = r.Route.q(q, gateReq("drain", p, p.OpenEpoch+3, p.Old))
				}
			}
		}
		return ErrRuntime
	}
	return nil
}

func gateReq(cmd string, p RoutePin, epoch uint64, sha string) gateway.ControlRequest {
	return gateway.ControlRequest{Protocol: 1, Command: cmd, Boot: p.Boot, Transaction: p.Job, Epoch: epoch, ReleaseSHA: sha}
}

// Persist an exact signed OLD runtime rebinding before route admission. The
// supervisor must consume this only under the matching RolledBack ledger.
func (r *Recovery) saveRestored(ctx context.Context, x RuntimeIntent, o Observed) error {
	if r.before(ctx, x) != nil || r.old(ctx, x, o) != nil {
		return ErrRuntime
	}
	b, e := r.Docker.BindLiveDB(ctx, x.Old.Identity, x.Old.Run, x.Old.Data, x.Old.DB)
	if e != nil || b.Seen != o {
		return ErrRuntime
	}
	root, e := jobDir(x.Job)
	if e != nil {
		return e
	}
	if !missingAt(root, "restored-runtime.json") {
		var saved RuntimeBinding
		if readOnce(root, "restored-runtime.json", &saved) != nil || saved != b {
			return ErrRuntime
		}
	} else if writeOnce(root, "restored-runtime.json", b) != nil {
		return ErrRuntime
	}
	// Preserve the first NEW process birth generation only; an untouched old
	// generation already has its signed enrollment or previous restore index.
	if b.Seen == x.Old.Seen {
		return nil
	}
	v := restoredIndex{x.Job, b}
	name := restoredGenerationName(b.Seen)
	if !missingAt(jobRoot, name) {
		var old restoredIndex
		if readOnce(jobRoot, name, &old) != nil || old != v {
			return ErrRuntime
		}
		return nil
	}
	return writeOnce(jobRoot, name, v)
}
func LoadRestoredRuntime(job string, id tx.Identity) (RuntimeBinding, error) {
	var b RuntimeBinding
	var x RuntimeIntent
	root, e := jobDir(job)
	if e != nil || readOnce(root, "runtime-intent.json", &x) != nil || x.Job != job || !x.Old.basic(id) || readOnce(root, "restored-runtime.json", &b) != nil || !b.basic(id) || b.Run != x.Old.Run || b.Data != x.Old.Data || b.DB != x.Old.DB {
		return RuntimeBinding{}, ErrRuntime
	}
	if b.Seen != x.Old.Seen {
		var started RuntimeBinding
		var seen Observed
		if readOnce(root, "old-restore-start-intent.json", &started) != nil || started != x.Old || readOnce(root, "old-restore-observed.json", &seen) != nil || seen != b.Seen {
			return RuntimeBinding{}, ErrRuntime
		}
	}
	return b, nil
}

// Revalidate running source storage against kernel mount identities and
// reject any other known DriveCloud process/candidate, including a detached
// process whose executable has the application's fixed name. Only process
// metadata and SQLite inode identities are touched; no session or file bytes.
func (d *Docker) ProveSingleRuntime(ctx context.Context, x RuntimeIntent, o Observed) error {
	if ctx == nil || ctx.Err() != nil || os.Geteuid() != 0 || d.proc != "/proc" || !x.Old.basic(x.Old.Identity) {
		return ErrRuntime
	}
	observed, e := d.BindLiveDB(ctx, x.Old.Identity, x.Old.Run, x.Old.Data, x.Old.DB)
	if e != nil || observed.Seen != o {
		return ErrRuntime
	}
	if d.MountProjectionProvider != nil {
		if e := d.projectedMountAliases(ctx, x.Old.Run.CID, x.Old.Data.Path, "running", &x.Old.Data, true, false); e != nil {
			return e
		}
		return d.proveSingleRuntimeProcessWriters(ctx, x, o)
	}
	source, e := liveMounts()
	if e != nil {
		return e
	}
	dev, path, e := kernelPath(x.Old.Data.Path, source)
	if e != nil {
		return e
	}
	raw, e := d.req(ctx, "GET", "/v1.41/containers/json?all=1", 200, 4<<20, nil)
	if e != nil {
		return e
	}
	raw, e = d.resolveListVolumeSources(ctx, raw)
	if e != nil {
		return e
	}
	var rows []struct {
		ID, State string
		Names     []string
		Mounts    []dcMount
	}
	if json.Unmarshal(raw, &rows) != nil || rows == nil || len(rows) > 1024 {
		return ErrRuntime
	}
	found := false
	for _, v := range rows {
		if ctx.Err() != nil || !canonHex(v.ID, 64) {
			return ErrRuntime
		}
		if v.ID == x.Old.Run.CID {
			if found || v.State != "running" {
				return ErrRuntime
			}
			found = true
			continue
		}
		switch v.State {
		case "exited", "created":
			continue
		case "running", "paused", "restarting", "removing", "dead":
		default:
			return ErrRuntime
		}
		for _, n := range v.Names {
			if strings.HasPrefix(n, "/drivecloud-v1") || strings.HasPrefix(n, "/drivecloud-v2-") {
				obj, e := d.inspect(ctx, v.ID)
				if e != nil {
					return e
				}
				if obj.Path == "/app/telecloud" {
					return ErrRuntime
				}
			}
		}
		for _, m := range v.Mounts {
			if m.Type == "tmpfs" {
				continue
			}
			if !filepath.IsAbs(m.Source) || filepath.Clean(m.Source) != m.Source {
				return ErrRuntime
			}
			dd, p, e := kernelPath(m.Source, source)
			if e != nil || dd == dev && overlaps(path, p) {
				return ErrRuntime
			}
		}
	}
	if !found {
		return ErrRuntime
	}
	return d.proveSingleRuntimeProcessWriters(ctx, x, o)
}

// Independently prove live DB writer exclusion in the protected service as
// well as the host operator. The mount-alias topology is separately sealed.
func (d *Docker) proveSingleRuntimeProcessWriters(ctx context.Context, x RuntimeIntent, o Observed) error {
	if ctx == nil || ctx.Err() != nil || d == nil || d.proc != "/proc" || os.Geteuid() != 0 || !x.Old.basic(x.Old.Identity) {
		return ErrRuntime
	}
	// SQLite stores Telegram session state in this baseline. No unrelated host
	// process may retain a writable descriptor/shared mapping to those inodes.
	ids, e := idsFrom(x.Old.Data.Path)
	if e != nil || ids[0] != x.Old.DB {
		return ErrRuntime
	}
	set := map[FileID]bool{}
	for _, v := range ids {
		if v.Ino != 0 {
			set[v] = true
		}
	}
	ps, e := os.ReadDir("/proc")
	if e != nil {
		return e
	}
	for _, p := range ps {
		if !p.IsDir() {
			continue
		}
		n, e := strconv.Atoi(p.Name())
		if e != nil || n < 1 {
			continue
		}
		if ctx.Err() != nil {
			return ErrRuntime
		}
		base := "/proc/" + p.Name()
		cg, e := boundedText(base+"/cgroup", 32<<10)
		if vanished(e) {
			continue
		}
		if e != nil {
			return ErrRuntime
		}
		exact := strings.Contains(cg, "/docker-"+x.Old.Run.CID+".scope\n") || strings.Contains(cg, "/docker/"+x.Old.Run.CID+"\n")
		if exact {
			continue
		}
		exe, e := os.Readlink(base + "/exe")
		if e == nil {
			name := filepath.Base(strings.TrimSuffix(exe, " (deleted)"))
			if name == "telecloud" || name == "drivecloud" {
				return ErrRuntime
			}
		} else if !vanished(e) {
			return ErrRuntime
		}
		if scanProcess(p.Name(), set) != nil {
			return ErrRuntime
		}
	}
	final, e := d.BindLiveDB(ctx, x.Old.Identity, x.Old.Run, x.Old.Data, x.Old.DB)
	if e != nil || final.Seen != o {
		return ErrRuntime
	}
	return nil
}

type restoredIndex struct {
	Job     string
	Binding RuntimeBinding
}

func restoredGenerationName(o Observed) string {
	raw, _ := json.Marshal(o)
	return "restored-" + sha(raw) + ".json"
}

// A receipt established before public opening is not proof the engine finally
// committed rollback. The caller must verify that exact historical job reached
// RolledBack in the hash-chained state history; current state alone is insufficient.
func LoadRestoredGeneration(o Observed, id tx.Identity, settled func(string, tx.Identity) error) (RuntimeBinding, error) {
	var v restoredIndex
	if settled == nil || !id.Valid() || o.ArtifactSHA != id.ArtifactSHA256 || !canonHex(o.CID, 64) || !canonHex(o.SpecSHA, 64) || o.Process == "" || readOnce(jobRoot, restoredGenerationName(o), &v) != nil || !canonHex(v.Job, 32) || v.Binding.Seen != o || !v.Binding.basic(id) || settled(v.Job, id) != nil {
		return RuntimeBinding{}, ErrRuntime
	}
	b, e := LoadRestoredRuntime(v.Job, id)
	if e != nil || b != v.Binding {
		return RuntimeBinding{}, ErrRuntime
	}
	return b, nil
}

// Before restarting the original, assert that none of the known application
// runtimes or detached application executables are alive. The old-volume seal
// separately rules out alternate mounts and writable descriptors. Do NOT wait
// until post-start observation to discover a second Telegram runtime.
func (d *Docker) proveNoAppBeforeRestart(ctx context.Context, x RuntimeIntent) error {
	if ctx == nil || ctx.Err() != nil || os.Geteuid() != 0 || d.proc != "/proc" || d.Seal(ctx, x.Old.Run) != nil {
		return ErrRuntime
	}
	raw, e := d.req(ctx, "GET", "/v1.41/containers/json?all=1", 200, 4<<20, nil)
	if e != nil {
		return e
	}
	var rows []struct {
		ID, State string
		Names     []string
		Labels    map[string]string
	}
	if json.Unmarshal(raw, &rows) != nil || rows == nil || len(rows) > 1024 {
		return ErrRuntime
	}
	for _, v := range rows {
		if !canonHex(v.ID, 64) || ctx.Err() != nil {
			return ErrRuntime
		}
		switch v.State {
		case "created", "exited":
			continue
		case "running", "paused", "restarting", "removing", "dead":
		default:
			return ErrRuntime
		}
		if v.ID == x.Old.Run.CID || v.Labels["io.drivecloud.update.job"] == x.Job {
			return ErrRuntime
		}
		for _, n := range v.Names {
			if strings.HasPrefix(n, "/drivecloud-v1") || strings.HasPrefix(n, "/drivecloud-v2-") {
				obj, e := d.inspect(ctx, v.ID)
				if e != nil {
					return ErrRuntime
				}
				if obj.Path == "/app/telecloud" {
					return ErrRuntime
				}
			}
		}
	}
	ps, e := os.ReadDir("/proc")
	if e != nil {
		return e
	}
	for _, p := range ps {
		if !p.IsDir() {
			continue
		}
		n, e := strconv.Atoi(p.Name())
		if e != nil || n < 1 {
			continue
		}
		if ctx.Err() != nil {
			return ErrRuntime
		}
		exe, e := os.Readlink("/proc/" + p.Name() + "/exe")
		if vanished(e) {
			continue
		}
		if e != nil {
			return ErrRuntime
		}
		name := filepath.Base(strings.TrimSuffix(exe, " (deleted)"))
		if name == "telecloud" || name == "drivecloud" {
			return ErrRuntime
		}
	}
	return d.Seal(ctx, x.Old.Run)
}
