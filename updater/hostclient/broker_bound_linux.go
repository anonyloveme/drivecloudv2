//go:build linux

package hostclient

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

// Startup lease is specifically for the socket-activated broker: cover inode
// creation, receipt reconciliation and listener setup; other requests and BOTH
// background writers use WithWorkerAdmission directly. No additional socket.
func BeginWorkerStartup() (func(), error) {
	ready := make(chan error, 1)
	stop := make(chan struct{})
	done := make(chan struct{})
	var once sync.Once
	go func() {
		entered := false
		e := WithWorkerAdmission(WorkerFenceDir, func() error { entered = true; ready <- nil; <-stop; return nil })
		if !entered {
			ready <- e
		}
		close(done)
	}()
	if e := <-ready; e != nil {
		return nil, e
	}
	return func() { once.Do(func() { close(stop); <-done }) }, nil
}

type WorkerPaths struct {
	Spool, Scratch, Export string
	BrokerUID              uint32
}

func (p WorkerPaths) valid() bool {
	return p.Spool == "/srv/drivecloud-worker-v2/spool" && p.Scratch == "/srv/drivecloud-worker-v2/scratch" && p.Export == "/srv/drivecloud-worker-v2/export" && p.BrokerUID > 0 && p.BrokerUID != 65532
}

// Pins open snapshots at directory inodes. Re-check against the named live
// roots after verification; do not read cookie input, broker token or exports.
func workerRoot(src string, uid uint32, mode os.FileMode) (*os.Root, os.FileInfo, error) {
	st, e := os.Lstat(src)
	if e != nil || !st.IsDir() || st.Sys().(*syscall.Stat_t).Uid != uid || st.Mode().Perm() != mode {
		return nil, nil, ErrRuntime
	}
	for p := filepath.Dir(src); ; p = filepath.Dir(p) {
		x, e := os.Lstat(p)
		if e != nil || !x.IsDir() || x.Sys().(*syscall.Stat_t).Uid != 0 || x.Mode().Perm()&0022 != 0 {
			return nil, nil, ErrRuntime
		}
		if p == "/" {
			break
		}
	}
	r, e := os.OpenRoot(src)
	if e != nil {
		return nil, nil, ErrRuntime
	}
	now, e := r.Stat(".")
	if e != nil || !os.SameFile(st, now) {
		r.Close()
		return nil, nil, ErrRuntime
	}
	return r, st, nil
}
func (d *Docker) checkWorkerResources(ctx context.Context, p WorkerPaths) error {
	if !p.valid() {
		return ErrRuntime
	}
	for i, sp := range []struct {
		s    string
		uid  uint32
		mode os.FileMode
	}{{p.Spool, p.BrokerUID, 0700}, {p.Scratch, 0, 0700}, {p.Export, 0, 0750}} {
		root, a, e := workerRoot(sp.s, sp.uid, sp.mode)
		if e != nil {
			return e
		}
		if i == 0 {
			e = ProveWorkerLedgerIdle(ctx, root.FS())
		} else {
			_, e = workerEntries(root.FS(), ".", 0)
		}
		b, e2 := os.Lstat(sp.s)
		root.Close()
		if e != nil || e2 != nil || !os.SameFile(a, b) {
			return ErrWorkerLedger
		}
	}
	q := url.QueryEscape(`{"label":["io.drivecloud.worker.job"]}`)
	for _, ep := range []string{"containers/json?all=1&filters=", "networks?filters="} {
		body, e := d.req(ctx, "GET", "/v1.41/"+ep+q, 200, 1<<20, nil)
		var a []json.RawMessage
		if e != nil || json.Unmarshal(body, &a) != nil || a == nil || len(a) != 0 {
			return ErrWorkerLedger
		}
	}
	return nil
}

// PinnedHookProof must check both running generations/unit configs, or the
// exact socket activation path when the nonroot broker is not running.
// File presence/SHA alone cannot attest code loaded by an older Python PID.
type WorkerBarrier struct {
	Docker *Docker
	Paths  WorkerPaths
	Pins   WorkerHookPins
}

var _ ExternalBroker = (*WorkerBarrier)(nil)

func (b *WorkerBarrier) idle(ctx context.Context) error {
	if b == nil || b.Docker == nil || b.Pins.Check(ctx) != nil {
		return ErrRuntime
	}
	before, e := captureWorkerActors(ctx, b.Paths)
	if e != nil {
		return e
	}
	if e = b.Docker.checkWorkerResources(ctx, b.Paths); e != nil {
		return e
	}
	after, e := captureWorkerActors(ctx, b.Paths)
	if e != nil || before != after {
		return ErrRuntime
	}
	return nil
}
func (b *WorkerBarrier) Freeze(ctx context.Context, j WriterJob) error {
	if !j.valid() || ctx == nil {
		return ErrRuntime
	}
	wait := time.NewTicker(200 * time.Millisecond)
	defer wait.Stop()
	for {
		e := acquireWorkerFence(ctx, WorkerFenceDir, j.ID, j.ArtifactSHA, b.idle)
		if !errors.Is(e, ErrWorkerFrozen) && !errors.Is(e, ErrWorkerLedger) {
			return e
		}
		select {
		case <-wait.C:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
func (b *WorkerBarrier) ProveFrozen(ctx context.Context, j WriterJob) error {
	if ctx == nil || !j.valid() || os.Geteuid() != 0 {
		return ErrRuntime
	}
	v := workerFence{WorkerFenceDir, 0, true}
	return v.locked(ctx, true, func(s fenceRecord) error {
		if !s.Closed || s.Job != j.ID || s.Artifact != j.ArtifactSHA {
			return ErrRuntime
		}
		return b.idle(ctx)
	})
}

// Call only upon successful transaction-bound private/public admission, or
// positively verified rollback to old service before irreversible activation.
func (b *WorkerBarrier) Release(ctx context.Context, j WriterJob, admit func(context.Context) error) error {
	if ctx == nil || !j.valid() || admit == nil || os.Geteuid() != 0 {
		return ErrRuntime
	}
	v := workerFence{WorkerFenceDir, 0, true}
	return v.locked(ctx, true, func(s fenceRecord) error {
		if s.Job != j.ID || s.Artifact != j.ArtifactSHA || admit(ctx) != nil {
			return ErrRuntime
		}
		if !s.Closed {
			return nil
		}
		if b.idle(ctx) != nil || ctx.Err() != nil {
			return ErrRuntime
		}
		return v.write(fenceRecord{1, false, j.ID, j.ArtifactSHA})
	})
}
