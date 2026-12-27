//go:build linux

package hostclient

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	tx "telecloud/updater/transaction"
	"time"
)

// RuntimeIntent is private root-owned evidence about the exact OLD signed
// release and the staged NEW executable. No API request supplies a filesystem
// pathname, CID, process, environment or command to this adapter.
type RuntimeIntent struct {
	Job      string
	Old      RuntimeBinding
	Next     tx.Identity
	Artifact StagedArtifact
}
type ExternalBroker interface {
	Freeze(context.Context, WriterJob) error
	ProveFrozen(context.Context, WriterJob) error
}
type CandidateLifecycle interface {
	// Must preflight all fixed/capability-bounded host integrations before the
	// maintenance window (including exact worker implementation, not legacy idle).
	Preflight(context.Context, RuntimeBinding, tx.Identity) error
	PreserveRelease(context.Context, RuntimeIntent) error
	Trial(context.Context, RuntimeIntent, tx.SnapshotProof) error
	Probe(context.Context, RuntimeIntent, tx.SnapshotProof) (tx.Health, error)
	Restore(context.Context, RuntimeIntent, tx.Phase) error
	Activate(context.Context, RuntimeIntent, tx.SnapshotProof) error
	Private(context.Context, RuntimeIntent, tx.SnapshotProof) error
	Admission(context.Context, RuntimeIntent) (PrivateAdmission, error)
	Public(context.Context, RuntimeIntent) error
	Quarantine(context.Context, RuntimeIntent) error
}
type HostDriver struct {
	Docker          *Docker
	Artifacts       *ArtifactStore
	Route           Router
	Broker          ExternalBroker
	Candidate       CandidateLifecycle
	Fetch           FetchSelected
	Current         func(context.Context, tx.Identity) (RuntimeBinding, error)
	VerifyNoAliases func(context.Context, RuntimeBinding) error
}

var _ tx.Driver = (*HostDriver)(nil)

// Releases only detached/advisory test staging handles; never changes live routes, claims or a running clone.
func (h *HostDriver) ReleaseTransient(job string) {
	if d, ok := h.Candidate.(interface{ ReleaseTransient(string) }); ok {
		d.ReleaseTransient(job)
	}
}

func (h *HostDriver) ready() bool {
	return h != nil && h.Docker != nil && h.Artifacts != nil && h.Route.Call != nil && h.Route.Now != nil && h.Broker != nil && h.Candidate != nil && h.Fetch != nil && h.Current != nil && h.VerifyNoAliases != nil
}
func (h *HostDriver) Stage(c context.Context, job string, old, next tx.Identity) error {
	if !h.ready() || !canonHex(job, 32) || !old.Valid() || !next.Valid() || old.Schema != next.Schema || old.Sequence >= next.Sequence {
		return ErrRuntime
	}
	b, e := h.Current(c, old)
	if e != nil || !b.basic(old) {
		return ErrRuntime
	}
	current, e := h.Docker.BindLiveDB(c, old, b.Run, b.Data, b.DB)
	if e != nil || current != b || h.Candidate.Preflight(c, b, next) != nil {
		return ErrRuntime
	}
	a, e := h.Artifacts.Stage(c, job, old, next, h.Fetch)
	if e != nil {
		return ErrRuntime
	}
	dir, e := jobDir(job)
	if e != nil {
		return e
	}
	x := RuntimeIntent{job, b, next, a}
	if h.Candidate.PreserveRelease(c, x) != nil {
		return ErrRuntime
	}
	return writeOnce(dir, "runtime-intent.json", x)
}
func (h *HostDriver) intent(job string, i tx.Identity, next bool) (RuntimeIntent, error) {
	var x RuntimeIntent
	dir, e := jobDir(job)
	if !h.ready() || e != nil || readOnce(dir, "runtime-intent.json", &x) != nil || x.Job != job || x.Artifact.Transaction != job || !x.Old.basic(x.Old.Identity) || !x.Next.Valid() || x.Artifact.SHA256 != x.Next.ArtifactSHA256 || (!next && x.Old.Identity != i) || (next && x.Next != i) {
		return RuntimeIntent{}, ErrRuntime
	}
	return x, nil
}
func (x RuntimeIntent) writer() WriterJob { return WriterJob{x.Job, x.Next.ArtifactSHA256} }
func (h *HostDriver) Maintenance(c context.Context, j string, old tx.Identity) error {
	x, e := h.intent(j, old, false)
	if e != nil || h.Artifacts.Check(x.Artifact, x.Next) != nil {
		return ErrRuntime
	}
	p, e := h.Route.SaveMaintenanceIntent(c, j, old.ArtifactSHA256)
	if e != nil {
		return e
	}
	return h.Route.FenceAndDrain(c, p)
}
func (h *HostDriver) closed(c context.Context, x RuntimeIntent) error {
	p, e := LoadMaintenanceIntent(x.Job, x.Old.Identity.ArtifactSHA256)
	if e != nil {
		return e
	}
	return h.Route.ProveClosed(c, p)
}
func (h *HostDriver) appReady(c context.Context, x RuntimeIntent) bool {
	s, e := h.Docker.WriterCall(c, x.Old.Run, x.Old.Seen, "status", x.writer())
	return e == nil && s.GracefulStopReady(x.writer())
}
func (h *HostDriver) readyToStop(c context.Context, x RuntimeIntent) bool {
	return c.Err() == nil && h.closed(c, x) == nil && h.Broker.ProveFrozen(c, x.writer()) == nil && h.appReady(c, x)
}
func (h *HostDriver) Drain(c context.Context, j string, old tx.Identity) (tx.Gate, error) {
	x, e := h.intent(j, old, false)
	if e != nil || h.closed(c, x) != nil {
		return tx.Gate{}, ErrRuntime
	}
	if _, e = h.Docker.WriterCall(c, x.Old.Run, x.Old.Seen, "fence", x.writer()); e != nil {
		return tx.Gate{}, ErrRuntime
	}
	c, cancel := context.WithTimeout(c, 5*time.Minute)
	defer cancel()
	t := time.NewTicker(800 * time.Millisecond)
	defer t.Stop()
	for {
		s, e := h.Docker.WriterCall(c, x.Old.Run, x.Old.Seen, "status", x.writer())
		if e != nil || h.closed(c, x) != nil {
			return tx.Gate{}, ErrRuntime
		}
		if s.GracefulStopReady(x.writer()) {
			break
		}
		select {
		case <-c.Done():
			return tx.Gate{}, ErrRuntime
		case <-t.C:
		}
	}
	// Never block the external broker before the app's accepted jobs can finish.
	if h.Broker.Freeze(c, x.writer()) != nil || !h.readyToStop(c, x) {
		return tx.Gate{}, ErrRuntime
	}
	return tx.Gate{Public: true, API: true, WebDAV: true, S3: true, Vault: true, Upload: true, RemoteWorker: true, Google: true, Telegram: true, MaintenanceJobs: true, Active: 0, Service: old.ArtifactSHA256}, nil
}
func (h *HostDriver) StopOld(c context.Context, j string, old tx.Identity) error {
	x, e := h.intent(j, old, false)
	if e != nil || !h.readyToStop(c, x) {
		return ErrRuntime
	}
	dir, e := jobDir(j)
	if e != nil {
		return e
	}
	return stopExactOnce(c, x.Old.Seen, func(c context.Context) bool { return h.readyToStop(c, x) }, func(o Observed) error { return writeOnce(dir, "old-stop-intent.json", o) }, func(proof func() bool) error { return h.Docker.Stop(c, x.Old.Run, x.Old.Seen, proof) })
}
func (h *HostDriver) sealed(c context.Context, x RuntimeIntent) error {
	if h.closed(c, x) != nil || h.Broker.ProveFrozen(c, x.writer()) != nil || h.Docker.Seal(c, x.Old.Run) != nil || h.VerifyNoAliases(c, x.Old) != nil {
		return ErrRuntime
	}
	return nil
}
func (h *HostDriver) SealStopped(c context.Context, j string, old tx.Identity) error {
	x, e := h.intent(j, old, false)
	if e != nil {
		return e
	}
	return h.sealed(c, x)
}
func (h *HostDriver) SnapshotClone(c context.Context, j string, old tx.Identity) (tx.SnapshotProof, error) {
	x, e := h.intent(j, old, false)
	if e != nil || h.sealed(c, x) != nil {
		return tx.SnapshotProof{}, ErrRuntime
	}
	dir, e := jobDir(j)
	if e != nil {
		return tx.SnapshotProof{}, e
	}
	name := filepath.Join(dir, "snapshot")
	if os.Mkdir(name, 0700) != nil || syncDir(dir) != nil {
		return tx.SnapshotProof{}, ErrRuntime
	}
	st, e := os.Lstat(name)
	if e != nil {
		return tx.SnapshotProof{}, e
	}
	s := st.Sys().(*syscall.Stat_t)
	dest := DirPin{name, uint64(s.Dev), s.Ino}
	p, e := SnapshotClonePipe(c, x.Old.Data, dest, old, func(c context.Context) error { return h.sealed(c, x) })
	if e != nil || writeOnce(dir, "snapshot-proof.json", p) != nil {
		return tx.SnapshotProof{}, ErrRuntime
	}
	return p, nil
}
func (h *HostDriver) withSnapshot(j string, i tx.Identity, p tx.SnapshotProof) (RuntimeIntent, error) {
	x, e := h.intent(j, i, true)
	dir, de := jobDir(j)
	var q tx.SnapshotProof
	if e != nil || de != nil || !p.OK(x.Old.Identity) || readOnce(dir, "snapshot-proof.json", &q) != nil || q != p || h.Artifacts.Check(x.Artifact, x.Next) != nil {
		return RuntimeIntent{}, ErrRuntime
	}
	return x, nil
}
func (h *HostDriver) TrialOffline(c context.Context, j string, i tx.Identity, p tx.SnapshotProof) error {
	x, e := h.withSnapshot(j, i, p)
	if e != nil || h.sealed(c, x) != nil {
		return ErrRuntime
	}
	return h.Candidate.Trial(c, x, p)
}
func (h *HostDriver) ProbeOffline(c context.Context, j string, i tx.Identity, p tx.SnapshotProof) (tx.Health, error) {
	x, e := h.withSnapshot(j, i, p)
	if e != nil || h.sealed(c, x) != nil {
		return tx.Health{}, ErrRuntime
	}
	return h.Candidate.Probe(c, x, p)
}
func (h *HostDriver) RestoreBeforeActivation(c context.Context, j string, old tx.Identity, phase tx.Phase) error {
	x, e := h.intent(j, old, false)
	if e != nil {
		return e
	}
	return h.Candidate.Restore(c, x, phase)
}
func (h *HostDriver) ActivatePrivate(c context.Context, j string, i tx.Identity, p tx.SnapshotProof) error {
	x, e := h.withSnapshot(j, i, p)
	if e != nil || h.sealed(c, x) != nil {
		return ErrRuntime
	}
	return h.Candidate.Activate(c, x, p)
}
func (h *HostDriver) VerifyPrivate(c context.Context, j string, i tx.Identity, p tx.SnapshotProof) error {
	x, e := h.withSnapshot(j, i, p)
	if e != nil || h.closed(c, x) != nil {
		return ErrRuntime
	}
	return h.Candidate.Private(c, x, p)
}
func (h *HostDriver) OpenPublic(c context.Context, j string, i tx.Identity) error {
	x, e := h.intent(j, i, true)
	if e != nil {
		return e
	}
	p, e := LoadMaintenanceIntent(j, x.Old.Identity.ArtifactSHA256)
	if e != nil {
		return e
	}
	return h.Route.Open(c, p, i.ArtifactSHA256, func(c context.Context) (PrivateAdmission, error) { return h.Candidate.Admission(c, x) }, PublishAdmissionGrant)
}
func (h *HostDriver) VerifyPublic(c context.Context, j string, i tx.Identity) error {
	x, e := h.intent(j, i, true)
	if e != nil {
		return e
	}
	p, e := LoadMaintenanceIntent(j, x.Old.Identity.ArtifactSHA256)
	if e != nil || h.Route.ProveOpen(c, p, i.ArtifactSHA256) != nil {
		return ErrRuntime
	}
	return h.Candidate.Public(c, x)
}
func (h *HostDriver) QuarantinePublic(c context.Context, j string, i tx.Identity) error {
	x, e := h.intent(j, i, true)
	if e != nil {
		return e
	}
	return h.Candidate.Quarantine(c, x)
}
