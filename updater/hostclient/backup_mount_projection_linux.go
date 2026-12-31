//go:build linux

package hostclient

import (
	"bytes"
	"context"
	ht "telecloud/updater/hosttransition"
	"telecloud/updater/mountprojection"
	tx "telecloud/updater/transaction"
	"time"
)

// ProjectedMountID is a fallback only for the service's two propagated rows.
// It cannot be used to relax the unique host, dockerd or container mount check.
func ProjectedMountID(raw []byte, path string, pid int, expected tx.Identity) (uint64, error) {
	if !mountprojection.FirstBTarget(expected) {
		return 0, ErrRuntime
	}
	return projectedDaemonMountID(context.Background(), raw, path, pid, func(ctx context.Context, d int) (uint64, error) {
		return mountprojection.Duplicate(raw, path, pid, d, expected)
	})
}

func ProjectedMountIDFirstB9(ctx context.Context, raw []byte, path string, pid int, expected tx.Identity, a *ht.FirstB9ScopeAuthority) (uint64, error) {
	if ctx == nil || a == nil || expected != a.Target() || !ht.DirectFirstB9Target(expected) || a.Require(ctx) != nil {
		return 0, ErrRuntime
	}
	return projectedDaemonMountID(ctx, raw, path, pid, func(ctx context.Context, d int) (uint64, error) {
		return mountprojection.DuplicateFirstB9(ctx, raw, path, pid, d, expected, a)
	})
}

func projectedDaemonMountID(parent context.Context, raw []byte, path string, pid int, duplicate func(context.Context, int) (uint64, error)) (uint64, error) {
	count := 0
	for _, l := range bytes.Split(raw, []byte{'\n'}) {
		f := bytes.Fields(l)
		if len(f) > 4 && string(f[4]) == path {
			count++
		}
	}
	if count != 2 {
		return 0, ErrRuntime
	}
	ctx, end := context.WithTimeout(parent, 10*time.Second)
	defer end()
	sha, e := mountprojection.DaemonDigest()
	if e != nil {
		return 0, ErrRuntime
	}
	d, e := DockerDaemonPeer(ctx, sha)
	if e != nil {
		return 0, ErrRuntime
	}
	id, e := duplicate(ctx, d.PID)
	if e != nil {
		return 0, ErrRuntime
	}
	d2, e := DockerDaemonPeer(ctx, sha)
	if e != nil || d2 != d {
		return 0, ErrRuntime
	}
	return id, nil
}
func (p CandidatePlan) supervisorBackupMount(ctx context.Context, d *Docker, raw []byte, path string, id uint64, pid int, scope *ht.FirstB9ScopeAuthority, target tx.Identity) bool {
	if !d.hostReady(ctx) {
		return false
	}
	// In recovery mode even the unique row is no shortcut: actual scope and
	// exact durable intent were verified by this client's directBackupScope.
	if d.direct {
		if scope == nil || !target.Valid() || scope.Require(ctx) != nil {
			return false
		}
		if backupMount(string(raw), path, id) {
			return true
		}
		if target != scope.Target() {
			return false
		} // later carry never uses first-B duplicate allowance
		n, e := ProjectedMountIDFirstB9(ctx, raw, path, pid, target, scope)
		return e == nil && id > 0 && n == id
	}
	if scope != nil || target.Valid() {
		return false
	}
	if backupMount(string(raw), path, id) {
		return true
	}
	// The exact existing runtime intent binds this private job to the whole signed identity.
	var x RuntimeIntent
	if !jobRE.MatchString(p.Job) || readOnce(p.root(), "runtime-intent.json", &x) != nil || x.Job != p.Job || !x.Next.Valid() || !x.Old.basic(x.Old.Identity) || x.Artifact.Transaction != p.Job || x.Artifact.SHA256 != p.ArtifactSHA || x.Artifact.Bytes != p.Bytes || x.Next.ArtifactSHA256 != p.ArtifactSHA || x.Next.ArtifactBytes != p.Bytes {
		return false
	}
	n, e := ProjectedMountID(raw, path, pid, x.Next)
	return e == nil && id > 0 && n == id
}
