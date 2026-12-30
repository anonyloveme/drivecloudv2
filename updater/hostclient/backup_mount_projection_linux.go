//go:build linux

package hostclient

import (
	"bytes"
	"context"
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
	ctx, end := context.WithTimeout(context.Background(), 10*time.Second)
	defer end()
	sha, e := mountprojection.DaemonDigest()
	if e != nil {
		return 0, ErrRuntime
	}
	d, e := DockerDaemonPeer(ctx, sha)
	if e != nil {
		return 0, ErrRuntime
	}
	id, e := mountprojection.Duplicate(raw, path, pid, d.PID, expected)
	if e != nil {
		return 0, ErrRuntime
	}
	d2, e := DockerDaemonPeer(ctx, sha)
	if e != nil || d2 != d {
		return 0, ErrRuntime
	}
	return id, nil
}
func (p CandidatePlan) supervisorBackupMount(raw []byte, path string, id uint64, pid int) bool {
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
