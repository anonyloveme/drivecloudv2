//go:build linux

package hostclient

import (
	"context"
	"path/filepath"
	ht "telecloud/updater/hosttransition"
	tx "telecloud/updater/transaction"
)

// Explicit direct host mode is fixed when constructing the trusted Docker
// client. No caller can put the authority in a serialized CandidatePlan or
// use nil as an implicit recovery fallback. Ordinary NewDocker remains stock.
func NewDockerDirect(ctx context.Context, h *ht.HostAuthority) (*Docker, error) {
	if h == nil || h.RequireHost(ctx, ht.GateFactory) != nil {
		return nil, ErrRuntime
	}
	d, e := NewDocker()
	if e != nil {
		return nil, e
	}
	d.direct = true
	d.directHost = h
	if !d.hostReady(ctx) {
		return nil, ErrRuntime
	}
	return d, nil
}
func (d *Docker) hostReady(ctx context.Context) bool {
	if d == nil || ctx == nil || ctx.Err() != nil {
		return false
	}
	if !d.direct {
		return true
	}
	return d.directHost != nil && d.directHost.RequireHost(ctx, ht.GateProjectionBinding) == nil
}
func (d *Docker) DirectRecovery() bool { return d != nil && d.direct }
func (d *Docker) DirectHost() *ht.HostAuthority {
	if d == nil || !d.direct {
		return nil
	}
	return d.directHost
}
func planRuntimeIntent(p CandidatePlan) (RuntimeIntent, bool) {
	var x RuntimeIntent
	if !jobRE.MatchString(p.Job) || readOnce(p.root(), "runtime-intent.json", &x) != nil ||
		x.Job != p.Job || !x.Next.Valid() || !x.Old.basic(x.Old.Identity) || x.Artifact.Transaction != p.Job ||
		x.Artifact.SHA256 != p.ArtifactSHA || x.Artifact.Bytes != p.Bytes ||
		x.Next.ArtifactSHA256 != p.ArtifactSHA || x.Next.ArtifactBytes != p.Bytes {
		return RuntimeIntent{}, false
	}
	return x, true
}

// A recovery plan must bind the current protected root transaction and exact
// stock completed ancestry, not merely a version number or user supplied
// runtime intent. No transaction mutation or store initialization.
func completeFirstBHistory(s *tx.DiskStore, old, base, first tx.Identity) bool {
	if old == base {
		return true
	}
	for n := 0; n < 4096; n++ {
		if old.Sequence < first.Sequence || old.Schema != base.Schema || old.Sequence == first.Sequence && old != first {
			return false
		}
		b, e := PriorRuntime(old)
		if e != nil || b.Identity != old {
			return false
		}
		job := filepath.Base(filepath.Dir(filepath.Dir(b.Data.Path)))
		if !jobRE.MatchString(job) || b.Data.Path != filepath.Join("/var/lib/drivecloud-updater/jobs", job, "snapshot", "candidate") {
			return false
		}
		var x RuntimeIntent
		if readOnce(filepath.Join("/var/lib/drivecloud-updater/jobs", job), "runtime-intent.json", &x) != nil ||
			x.Job != job || x.Next != old || !x.Old.Identity.Valid() || x.Old.Identity.Sequence >= old.Sequence ||
			x.Artifact.Transaction != job || x.Artifact.SHA256 != old.ArtifactSHA256 || s.WasCompleted(job, x.Old.Identity, old) != nil {
			return false
		}
		if old == first {
			return x.Old.Identity == base
		}
		old = x.Old.Identity
	}
	return false
}
func (d *Docker) directBackupScope(ctx context.Context, p CandidatePlan, newJob bool) (*ht.FirstB9ScopeAuthority, tx.Identity, error) {
	if d == nil || !d.direct || !p.Backup.Enabled || !d.hostReady(ctx) {
		return nil, tx.Identity{}, ErrRuntime
	}
	x, ok := planRuntimeIntent(p)
	if !ok {
		return nil, tx.Identity{}, ErrRuntime
	}
	host := d.directHost
	scope, e := ht.ReadFirstB9Scope(ctx, host)
	if e != nil {
		return nil, tx.Identity{}, ErrRuntime
	}
	// Exact stock durable state, reached only after actual host proof.
	st, e := tx.OpenDiskStore("/var/lib/drivecloud-updater/transactions")
	if e != nil {
		return nil, tx.Identity{}, ErrRuntime
	}
	defer st.Close()
	q, e := st.Load()
	if e != nil {
		return nil, tx.Identity{}, ErrRuntime
	}
	active := q.Job != nil && q.Job.ID == x.Job && q.Job.Old == x.Old.Identity && q.Job.Next == x.Next && q.Highest == x.Next &&
		((q.Job.Phase == tx.Complete && q.Installed == x.Next) || (q.Job.Phase != tx.Complete && q.Installed == x.Old.Identity))
	// During a later carry, the original currently installed plan may be
	// observed as stock completed historical runtime while the new job has a
	// distinct durable ID. Require exact completed record and still-installed
	// identity; never authorize creation/mutation as that completed plan.
	completed := !newJob && q.Installed == x.Next && st.WasCompleted(x.Job, x.Old.Identity, x.Next) == nil
	if !active && !completed {
		return nil, tx.Identity{}, ErrRuntime
	}
	if x.Old.Identity == scope.Base() {
		if x.Next != scope.Target() || newJob && !scope.CurrentFirstB(ctx, x.Next) {
			return nil, tx.Identity{}, ErrRuntime
		}
	} else {
		if x.Old.Identity.Sequence < scope.Target().Sequence || x.Next.Sequence <= x.Old.Identity.Sequence ||
			!completeFirstBHistory(st, x.Old.Identity, scope.Base(), scope.Target()) {
			return nil, tx.Identity{}, ErrRuntime
		}
	}
	if scope.Require(ctx) != nil {
		return nil, tx.Identity{}, ErrRuntime
	}
	return scope, x.Next, nil
}
