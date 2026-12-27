package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"sync"
	"telecloud/config"
	"telecloud/remoteworker"
	"telecloud/tgclient"
	"telecloud/writers"
	"time"
)

type workerActivationFactory func(context.Context) (workerGateway, *remoteworker.Journal, []remoteworker.JournalRecord, error)
type Handler struct {
	worker            workerGateway
	workerJobs        *workerJobRegistry
	workerUpload      workerUploadFunc
	workerLifecycleMu sync.Mutex
	workerDeferred    bool
	workerAttempted   bool
	workerFactory     workerActivationFactory
	setupLease        setupLease
	cfg               *config.Config
	distFS            fs.FS
	startTG           func(cfg *config.Config)
	restartApp        func()
	processUpload     func(context.Context, string, string, string, string, string, *config.Config, bool, string)
}

// Normal mode preserves prior init and async old-record recovery. Staged mode
// constructs an inert registry without any environment, token, socket,
// journal, recovery or broker access until root private promotion.
func NewHandler(cfg *config.Config, distFS fs.FS, startTG func(cfg *config.Config), restartApp func()) *Handler {
	return NewHandlerWithWorkerMode(cfg, distFS, startTG, restartApp, false)
}
func NewHandlerWithWorkerMode(cfg *config.Config, distFS fs.FS, startTG func(cfg *config.Config), restartApp func(), deferred bool) *Handler {
	h := &Handler{workerJobs: newWorkerJobs(), workerUpload: tgclient.ProcessFileRequestUpload, workerDeferred: deferred, workerFactory: openWorkerLifecycle, cfg: cfg, distFS: distFS, startTG: startTG, restartApp: restartApp, processUpload: tgclient.ProcessCompleteUpload}
	if !deferred {
		_ = h.activateIsolatedWorker(context.Background(), false)
	}
	return h
}
func openWorkerLifecycle(ctx context.Context) (workerGateway, *remoteworker.Journal, []remoteworker.JournalRecord, error) {
	if ctx.Err() != nil {
		return nil, nil, nil, remoteworker.ErrUnavailable
	}
	// Check only at activation. Completely absent config intentionally means
	// disabled in normal mode; staged initial upgrade requires a complete worker.
	configured := false
	for _, name := range []string{"DRIVE_WORKER_SOCKET", "DRIVE_WORKER_TOKEN_FILE", "DRIVE_WORKER_EXPORT_ROOT", "DRIVE_WORKER_PEER_UID", "DRIVE_WORKER_TOKEN_UID", "DRIVE_WORKER_LEDGER_ROOT"} {
		if os.Getenv(name) != "" {
			configured = true
		}
	}
	if !configured {
		return nil, nil, nil, nil
	}
	c, e := remoteworker.NewFromEnv()
	if e != nil || c == nil {
		return nil, nil, nil, remoteworker.ErrUnavailable
	}
	j, old, e := remoteworker.JournalFromEnv()
	if e != nil || j == nil {
		return nil, nil, nil, remoteworker.ErrUnavailable
	}
	return c, j, old, nil
}

var errStagedWorkerRecoveryReview = errors.New("staged_worker_existing_journal_requires_review")

// Called only from root staged promotion AFTER externally durable
// irreversible marker and checked TG activation, BEFORE public HTTP gate
// opens. Publication is one-shot and immutable; all HTTP readers begin
// after the staged gate's mutex release. Drain takes same lifecycle lock
// so abort/drain winning before activation means zero factory calls.
func (h *Handler) ActivateIsolatedWorker(ctx context.Context) error {
	if !h.workerDeferred {
		return remoteworker.ErrUnavailable
	}
	return h.activateIsolatedWorker(ctx, true)
}
func (h *Handler) activateIsolatedWorker(ctx context.Context, staged bool) error {
	h.workerLifecycleMu.Lock()
	defer h.workerLifecycleMu.Unlock()
	r := h.workerJobs
	if r == nil || h.workerAttempted || h.workerFactory == nil || ctx.Err() != nil {
		return remoteworker.ErrUnavailable
	}
	r.mu.Lock()
	blocked := r.draining || r.blocked || r.recovering
	r.mu.Unlock()
	if blocked {
		return remoteworker.ErrUnavailable
	}
	h.workerAttempted = true
	worker, journal, old, e := h.workerFactory(ctx)
	fail := func(err error) error {
		if journal != nil {
			journal.Close()
		}
		r.mu.Lock()
		r.blocked = true
		r.mu.Unlock()
		return err
	}
	if e != nil || ctx.Err() != nil {
		return fail(remoteworker.ErrUnavailable)
	}
	if worker == nil && journal == nil && len(old) == 0 {
		if staged {
			return fail(remoteworker.ErrUnavailable)
		}
		return nil
	}
	if worker == nil || journal == nil {
		return fail(remoteworker.ErrUnavailable)
	}
	// Existing unresolved records are FOR REVIEW in initial staged migration;
	// don't replay, cancel, ack or mutate them merely to permit promotion.
	// Fresh empty journal can activate; normal runtime retains existing
	// asynchronous safe recovery behavior.
	if staged && len(old) != 0 {
		return fail(errStagedWorkerRecoveryReview)
	}
	// A path check and open journal cannot attest an actual broker or worker.
	// Probe its authenticated read-only capabilities once using a synthetic
	// owner scope that carries no account identity, records, cookies or job.
	// This is after the externally persisted irreversible marker, and the
	// supervisor must independently test actual worker readiness before that
	// marker. The app's real transport validates peer credentials and framing.
	if staged {
		probe, cancel := context.WithTimeout(ctx, 5*time.Second)
		scope := sha256.Sum256([]byte("drivecloud-staged-worker-readiness-v1"))
		caps, err := worker.Capabilities(probe, hex.EncodeToString(scope[:]))
		expired := probe.Err() != nil
		cancel()
		if err != nil || expired || !caps.MediaReady() || !caps.TorrentReady() || !caps.TorrentUpload || !caps.OwnerCookies {
			return fail(remoteworker.ErrUnavailable)
		}
	}
	r.mu.Lock()
	r.journal = journal
	r.recovering = len(old) > 0
	r.mu.Unlock()
	h.worker = worker
	if len(old) > 0 {
		// Recovery writes the broker ledger and may stop orphaned remote work.
		// If launching while fenced, leave the unresolved journal blocked rather
		// than silently auto-recover before the new deployment is admitted.
		done, ok := writers.Acquire(writers.RemoteWorker)
		if !ok {
			r.mu.Lock()
			r.recovering = false
			r.blocked = true
			r.mu.Unlock()
			return errStagedWorkerRecoveryReview
		}
		go func() { defer done(); r.recover(worker, old) }()
	}
	return nil
}

// IsolatedWorkerIdleForUpdate is a conservative app-side registry probe.
// The host must separately establish that no broker/export workers remain.
func (h *Handler) IsolatedWorkerIdleForUpdate() bool {
	h.workerLifecycleMu.Lock()
	defer h.workerLifecycleMu.Unlock()
	r := h.workerJobs
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.draining || r.recovering || r.blocked {
		return false
	}
	for _, j := range r.jobs {
		if j.terminal == "" {
			return false
		}
	}
	return true
}
func (h *Handler) IsolatedWorkerParked() bool {
	h.workerLifecycleMu.Lock()
	defer h.workerLifecycleMu.Unlock()
	if !h.workerDeferred || h.workerAttempted || h.worker != nil || h.workerJobs == nil {
		return false
	}
	r := h.workerJobs
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.journal == nil && !r.recovering && !r.draining && !r.blocked && len(r.jobs) == 0
}
