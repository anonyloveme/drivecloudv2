//go:build linux

package hostclient

import (
	"os"
	"path/filepath"
	"syscall"
)

const forwardPeerDir = "/run/drivecloud-bootstrap-auth"

// ForwardEnrollmentMount is an operator-pinned, read-only directory containing only the enrollment socket.
// It is never requested through a browser or selected by a release manifest.
type ForwardEnrollmentMount struct {
	ArtifactSHA   string
	Device, Inode uint64
}

func (f ForwardEnrollmentMount) enabled() bool { return f != (ForwardEnrollmentMount{}) }
func (f ForwardEnrollmentMount) valid(p CandidatePlan) bool {
	return !f.enabled() || p.Private && !p.Backup.Enabled && hexID.MatchString(f.ArtifactSHA) && f.ArtifactSHA == p.ArtifactSHA && f.Device != 0 && f.Inode != 0
}
func (f ForwardEnrollmentMount) file(root string) bool {
	for _, n := range []string{"run", "run/drivecloud-bootstrap-auth"} {
		d, e := os.Lstat(filepath.Join(root, n))
		if e != nil || !d.IsDir() || d.Mode().Perm()&0022 != 0 || d.Sys().(*syscall.Stat_t).Uid != 0 {
			return false
		}
	}
	entries, e := os.ReadDir(filepath.Join(root, "run", "drivecloud-bootstrap-auth"))
	if e != nil || len(entries) != 1 || entries[0].Name() != "control.sock" {
		return false
	}
	z, e := os.Lstat(filepath.Join(root, "run", "drivecloud-bootstrap-auth", "control.sock"))
	if e != nil || !peerSocket(z, f.Device, f.Inode) {
		return false
	}
	return true
}
