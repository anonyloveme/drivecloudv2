package api

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync/atomic"
	"telecloud/remoteworker"
	"testing"
	"time"
)

type stageCapabilityWorker struct {
	fakeWorker
	calls atomic.Int32
	caps  remoteworker.Capabilities
	err   error
	wait  bool
}

func (s *stageCapabilityWorker) Capabilities(ctx context.Context, scope string) (remoteworker.Capabilities, error) {
	s.calls.Add(1)
	if len(scope) != 64 {
		return remoteworker.Capabilities{}, remoteworker.ErrDenied
	}
	if s.wait {
		<-ctx.Done()
		return remoteworker.Capabilities{}, ctx.Err()
	}
	return s.caps, s.err
}
func healthyStageCaps() remoteworker.Capabilities {
	return remoteworker.Capabilities{Protocol: 1, DurableAdmission: true, MediaInfo: true, MediaDownload: true, Torrent: true, ArtifactExport: true, TorrentUpload: true, OwnerCookies: true}
}
func newStageCapabilityWorker() *stageCapabilityWorker {
	return &stageCapabilityWorker{caps: healthyStageCaps()}
}

func TestDeferredWorkerConstructorZeroLifecycleBeforePromotion(t *testing.T) {
	h := NewHandlerWithWorkerMode(nil, nil, nil, nil, true)
	if !h.IsolatedWorkerParked() || h.worker != nil || h.workerJobs == nil || h.workerJobs.journal != nil || h.workerAttempted || h.workerJobs.recovering {
		t.Fatal("deferred constructor accessed worker/journal")
	}
	var calls atomic.Int32
	worker := newStageCapabilityWorker()
	h.workerFactory = func(context.Context) (workerGateway, *remoteworker.Journal, []remoteworker.JournalRecord, error) {
		calls.Add(1)
		return worker, &remoteworker.Journal{}, nil, nil
	}
	if worker.calls.Load() != 0 {
		t.Fatal("prepromotion capability probe")
	}
	if e := h.ActivateIsolatedWorker(context.Background()); e != nil || calls.Load() != 1 || h.IsolatedWorkerParked() || worker.calls.Load() != 1 {
		t.Fatal(e, calls.Load())
	}
	if e := h.ActivateIsolatedWorker(context.Background()); e == nil || calls.Load() != 1 || worker.calls.Load() != 1 {
		t.Fatal("worker activation replay")
	}
}
func TestDeferredWorkerDrainBeforePromotionNoBrokerOrJournal(t *testing.T) {
	h := NewHandlerWithWorkerMode(nil, nil, nil, nil, true)
	var calls atomic.Int32
	h.workerFactory = func(context.Context) (workerGateway, *remoteworker.Journal, []remoteworker.JournalRecord, error) {
		calls.Add(1)
		return nil, nil, nil, nil
	}
	h.DrainIsolatedWorker(context.Background())
	if e := h.ActivateIsolatedWorker(context.Background()); e == nil || calls.Load() != 0 || h.worker != nil || h.workerJobs.journal != nil {
		t.Fatal(e, calls.Load())
	}
}
func TestDeferredWorkerConcurrentActivationDrainOneShot(t *testing.T) {
	h := NewHandlerWithWorkerMode(nil, nil, nil, nil, true)
	var calls atomic.Int32
	worker := newStageCapabilityWorker()
	started, release := make(chan struct{}), make(chan struct{})
	h.workerFactory = func(context.Context) (workerGateway, *remoteworker.Journal, []remoteworker.JournalRecord, error) {
		calls.Add(1)
		close(started)
		<-release
		return worker, &remoteworker.Journal{}, nil, nil
	}
	done := make(chan error, 1)
	go func() { done <- h.ActivateIsolatedWorker(context.Background()) }()
	<-started
	drained := make(chan struct{})
	go func() { h.DrainIsolatedWorker(context.Background()); close(drained) }()
	select {
	case <-drained:
		t.Fatal("drain raced factory")
	case <-time.After(20 * time.Millisecond):
	}
	close(release)
	if e := <-done; e != nil {
		t.Fatal(e)
	}
	select {
	case <-drained:
	case <-time.After(time.Second):
		t.Fatal("drain hung")
	}
	if e := h.ActivateIsolatedWorker(context.Background()); e == nil || calls.Load() != 1 || worker.calls.Load() != 1 {
		t.Fatal(e, calls.Load())
	}
}
func TestDeferredWorkerConfiguredErrorAndUnknownJournalFailClosed(t *testing.T) {
	for _, mode := range []string{"failure", "unknown-record", "cancel", "absent"} {
		t.Run(mode, func(t *testing.T) {
			h := NewHandlerWithWorkerMode(nil, nil, nil, nil, true)
			var calls atomic.Int32
			h.workerFactory = func(ctx context.Context) (workerGateway, *remoteworker.Journal, []remoteworker.JournalRecord, error) {
				calls.Add(1)
				if mode == "failure" {
					return nil, nil, nil, errors.New("synthetic factory error")
				}
				if mode == "unknown-record" {
					return nil, nil, []remoteworker.JournalRecord{{}}, nil
				}
				return nil, nil, nil, ctx.Err()
			}
			ctx, cancel := context.WithCancel(context.Background())
			if mode == "cancel" {
				cancel()
			} else {
				defer cancel()
			}
			if e := h.ActivateIsolatedWorker(ctx); e == nil || h.worker != nil || h.workerJobs.journal != nil {
				t.Fatal(e)
			}
			if mode == "cancel" && calls.Load() != 0 {
				t.Fatal("canceled activation called factory")
			}
		})
	}
}
func TestDeferredWorkerPublishOnlyAfterOneShotActivationAndNormalWrapper(t *testing.T) {
	h := NewHandlerWithWorkerMode(nil, nil, nil, nil, true)
	// Synthetic inert holder, no OpenJournal, no broker and no IO. Publish
	// gateway/journal only after exact deferred factory succeeds.
	worker := newStageCapabilityWorker()
	journal := &remoteworker.Journal{}
	var count atomic.Int32
	h.workerFactory = func(context.Context) (workerGateway, *remoteworker.Journal, []remoteworker.JournalRecord, error) {
		count.Add(1)
		return worker, journal, nil, nil
	}
	if h.worker != nil || h.workerJobs.journal != nil {
		t.Fatal("worker prematurely published")
	}
	if e := h.ActivateIsolatedWorker(context.Background()); e != nil || h.worker != worker || h.workerJobs.journal != journal || count.Load() != 1 || worker.calls.Load() != 1 {
		t.Fatal(e)
	}
	if e := h.ActivateIsolatedWorker(context.Background()); e == nil || count.Load() != 1 {
		t.Fatal("duplicate activation")
	}
	for _, name := range []string{"DRIVE_WORKER_SOCKET", "DRIVE_WORKER_TOKEN_FILE", "DRIVE_WORKER_EXPORT_ROOT", "DRIVE_WORKER_PEER_UID", "DRIVE_WORKER_TOKEN_UID", "DRIVE_WORKER_LEDGER_ROOT"} {
		t.Setenv(name, "")
	}
	normal := NewHandler(nil, nil, nil, nil)
	if !normal.workerAttempted || normal.workerDeferred {
		t.Fatal("ordinary startup behavior not preserved")
	}
}

func TestDeferredWorkerExistingUnresolvedJournalPreserved(t *testing.T) {
	dir, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	j, _, e := remoteworker.OpenJournal(dir)
	if e != nil {
		t.Fatal(e)
	}
	record := remoteworker.JournalRecord{Admission: strings.Repeat("b", 32), Owner: strings.Repeat("a", 64), Task: "rw_11111111-1111-1111-1111-111111111111", Kind: remoteworker.Torrent, Phase: "reserved"}
	if e = j.Save(record); e != nil {
		j.Close()
		t.Fatal(e)
	}
	j.Close()
	h := NewHandlerWithWorkerMode(nil, nil, nil, nil, true)
	h.workerFactory = func(context.Context) (workerGateway, *remoteworker.Journal, []remoteworker.JournalRecord, error) {
		actual, old, err := remoteworker.OpenJournal(dir)
		return &fakeWorker{}, actual, old, err
	}
	if err := h.ActivateIsolatedWorker(context.Background()); !errors.Is(err, errStagedWorkerRecoveryReview) || h.worker != nil || h.workerJobs.journal != nil {
		t.Fatal(err)
	}
	preserved, old, e := remoteworker.OpenJournal(dir)
	if e != nil || len(old) != 1 || old[0].Admission != record.Admission || old[0].Phase != "reserved" {
		t.Fatal(e)
	}
	preserved.Close()
}

func TestDeferredWorkerRequiresAuthenticatedCompleteCapabilities(t *testing.T) {
	for _, mode := range []string{"wrong-peer", "timeout", "protocol", "durable", "media-info", "media-download", "torrent", "artifact", "torrent-upload", "cookies"} {
		t.Run(mode, func(t *testing.T) {
			dir, e := filepath.EvalSymlinks(t.TempDir())
			if e != nil {
				t.Fatal(e)
			}
			journal, _, e := remoteworker.OpenJournal(dir)
			if e != nil {
				t.Fatal(e)
			}
			h := NewHandlerWithWorkerMode(nil, nil, nil, nil, true)
			worker := newStageCapabilityWorker()
			switch mode {
			case "wrong-peer":
				worker.err = remoteworker.ErrUnavailable
			case "timeout":
				worker.wait = true
			case "protocol":
				worker.caps.Protocol = 2
			case "durable":
				worker.caps.DurableAdmission = false
			case "media-info":
				worker.caps.MediaInfo = false
			case "media-download":
				worker.caps.MediaDownload = false
			case "torrent":
				worker.caps.Torrent = false
			case "artifact":
				worker.caps.ArtifactExport = false
			case "torrent-upload":
				worker.caps.TorrentUpload = false
			case "cookies":
				worker.caps.OwnerCookies = false
			}
			h.workerFactory = func(context.Context) (workerGateway, *remoteworker.Journal, []remoteworker.JournalRecord, error) {
				return worker, journal, nil, nil
			}
			ctx := context.Background()
			if mode == "timeout" {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, 100*time.Millisecond)
				defer cancel()
			}
			if worker.calls.Load() != 0 || !h.IsolatedWorkerParked() {
				t.Fatal("prepromotion probe")
			}
			if e := h.ActivateIsolatedWorker(ctx); e == nil || h.worker != nil || h.workerJobs.journal != nil || worker.calls.Load() != 1 || !h.workerJobs.blocked {
				t.Fatal("partial capability admitted", mode, e)
			}
			if e := h.ActivateIsolatedWorker(context.Background()); e == nil || worker.calls.Load() != 1 {
				t.Fatal("replayed probe")
			}
			reopened, old, e := remoteworker.OpenJournal(dir)
			if e != nil || len(old) != 0 {
				t.Fatal("failed admission retained lock or created record", e)
			}
			reopened.Close()
		})
	}
}
