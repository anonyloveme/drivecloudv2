//go:build linux

package hostclient

import (
	"context"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

const updatePeerSocket = "/run/drivecloud-updater/control.sock"

type CandidateBackupCaps struct {
	Enabled, VerifiedLoopbackTLS                                                               bool
	ArtifactSHA                                                                                string // only the exact approved B release, never A
	StageDev, StageInode, StageMountID, CapacityBytes, DBMaxBytes, WALReserveBytes, ChunkBytes uint64
	LoopbackProof                                                                              string
	PolicyDev, PolicyInode                                                                     uint64
}

func (b CandidateBackupCaps) valid(p CandidatePlan) bool {
	if !b.Enabled {
		return b == (CandidateBackupCaps{})
	}
	if !p.Private || b.ArtifactSHA != p.ArtifactSHA || !hexID.MatchString(b.ArtifactSHA) || b.PolicyDev == 0 || b.PolicyInode == 0 || b.StageDev == 0 || b.StageInode == 0 || b.StageMountID == 0 || b.CapacityBytes < 64<<20 || b.CapacityBytes > 1<<40 || b.ChunkBytes < 1024 || b.ChunkBytes > 32<<20 || b.DBMaxBytes > 32<<30 || b.DBMaxBytes > b.ChunkBytes*4096 || b.DBMaxBytes < 1<<20 || b.DBMaxBytes > (b.CapacityBytes-(64<<20))/3 || b.WALReserveBytes < b.DBMaxBytes+(64<<20) || b.VerifiedLoopbackTLS != hexID.MatchString(b.LoopbackProof) || !b.VerifiedLoopbackTLS && b.LoopbackProof != "" || b.WALReserveBytes > 1<<40 {
		return false
	}
	return b.StageDev != p.DataDevice
}
func canonOrigin(s string) bool {
	if len(s) < 9 || len(s) > 512 || strings.ToLower(s) != s || strings.ContainsAny(s, "*?#@\\ \t\n\r\x00%") {
		return false
	}
	u, e := url.Parse(s)
	return e == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.Path == "" && u.Opaque == "" && u.RawQuery == "" && u.Fragment == "" && !u.ForceQuery && s == "https://"+u.Host
}
func (p CandidatePlan) profileOK() bool {
	if !p.Backup.valid(p) || !p.Forward.valid(p) {
		return false
	}
	if !p.Private {
		return p.PublicOrigin == "" && p.UpdatePeerDevice == 0 && p.UpdatePeerInode == 0
	}
	return canonOrigin(p.PublicOrigin) && p.UpdatePeerDevice != 0 && p.UpdatePeerInode != 0
}
func (p CandidatePlan) profileEnv() []string {
	if !p.Private {
		return nil
	}
	a := []string{"DRIVE_WRITER_CONTROL=1", "DRIVECLOUD_UPDATE_ADMIN_ORIGIN=" + p.PublicOrigin}
	if p.Forward.enabled() {
		a = append(a, "DRIVECLOUD_BOOTSTRAP_ENROLLMENT_ORIGIN=http://localhost:18191")
	}
	if p.Backup.Enabled {
		a = append(a, "DRIVECLOUD_BACKUP_V2_ENROLLMENT=1", "DRIVECLOUD_BACKUP_V2_ORIGIN="+p.PublicOrigin)
		if p.Backup.VerifiedLoopbackTLS {
			a = append(a, "DRIVECLOUD_BACKUP_V2_LOOPBACK_TLS_PROXY=1")
		}
	}
	return a
}
func (p CandidatePlan) envOK(env []string) bool {
	want := map[string]string{}
	for _, v := range p.profileEnv() {
		k, s, _ := strings.Cut(v, "=")
		want[k] = s
	}
	for _, v := range env {
		k, s, ok := strings.Cut(v, "=")
		if !ok {
			return false
		}
		if k != "DRIVE_WRITER_CONTROL" && !strings.HasPrefix(k, "DRIVECLOUD_UPDATE_") && !strings.HasPrefix(k, "DRIVECLOUD_BACKUP_") && !strings.HasPrefix(k, "DRIVECLOUD_BOOTSTRAP_") {
			continue
		}
		if value, ok := want[k]; !ok || value != s {
			return false
		}
		delete(want, k)
	}
	return len(want) == 0
}
func peerSocket(st os.FileInfo, dev, ino uint64) bool {
	if st == nil || st.Mode()&os.ModeSocket == 0 || st.Mode().Perm() != 0660 {
		return false
	}
	u := st.Sys().(*syscall.Stat_t)
	return u.Uid == 0 && u.Gid == 65532 && u.Nlink == 1 && uint64(u.Dev) == dev && u.Ino == ino
}
func (p CandidatePlan) profileFiles(ctx context.Context, d *Docker) bool {
	if !d.hostReady(ctx) {
		return false
	}
	if !p.Private {
		return true
	}
	for _, d := range []string{"/run", "/run/drivecloud-updater"} {
		x, e := os.Lstat(d)
		if e != nil || !x.IsDir() || x.Sys().(*syscall.Stat_t).Uid != 0 || x.Mode().Perm()&0022 != 0 {
			return false
		}
	}
	x, e := os.Lstat(updatePeerSocket)
	if e != nil || !peerSocket(x, p.UpdatePeerDevice, p.UpdatePeerInode) {
		return false
	}
	return (!p.Backup.Enabled || p.backupHostReady(ctx, d, false)) && (!p.Forward.enabled() || p.Forward.file("/"))
}
func (p CandidatePlan) profileRuntime(ctx context.Context, d *Docker, pid string) bool {
	if !d.hostReady(ctx) {
		return false
	}
	if d.direct && p.Backup.Enabled {
		if _, _, e := d.directBackupScope(ctx, p, false); e != nil {
			return false
		}
	}
	if !p.Private {
		for _, n := range []string{"run/drivecloud-updater/control.sock", "run/drivecloud-bootstrap-auth/control.sock", "run/drivecloud-backup-policy", "run/drivecloud-backup-stage"} {
			if _, e := os.Lstat(filepath.Join(pid, "root", n)); !os.IsNotExist(e) {
				return false
			}
		}
		return true
	}
	root := filepath.Join(pid, "root")
	dir := filepath.Join(root, "run", "drivecloud-updater")
	info, e := os.Lstat(dir)
	if e != nil || !info.IsDir() || info.Mode().Perm()&0022 != 0 || info.Sys().(*syscall.Stat_t).Uid != 0 {
		return false
	}
	f, e := os.Open(dir)
	if e != nil {
		return false
	}
	names, e := f.Readdirnames(2)
	f.Close()
	if e != nil && e != io.EOF || len(names) != 1 || names[0] != "control.sock" {
		return false
	}
	x, e := os.Lstat(filepath.Join(dir, "control.sock"))
	if e != nil || !peerSocket(x, p.UpdatePeerDevice, p.UpdatePeerInode) {
		return false
	}
	if p.Forward.enabled() {
		mi, e := boundedText(filepath.Join(pid, "mountinfo"), 2<<20)
		if e != nil || !p.Forward.file(root) || !exactBindFlags(mi, forwardPeerDir, true) {
			return false
		}
	}
	if !p.Backup.Enabled {
		return true
	}
	data, e := os.ReadFile(filepath.Join(pid, "mountinfo"))
	if e != nil || len(data) > 2<<20 {
		return false
	}
	return backupMount(string(data), "/run/drivecloud-backup-stage", 0) && exactBindFlags(string(data), "/run/drivecloud-backup-policy", true)
}
func exactBindFlags(raw, target string, ro bool) bool {
	found := 0
	for _, l := range strings.Split(raw, "\n") {
		a := strings.Fields(l)
		if len(a) < 7 || a[4] != target {
			continue
		}
		found++
		opts := "," + a[5] + ","
		if strings.Contains(opts, ",ro,") != ro || strings.Contains(opts, ",rw,") == ro {
			return false
		}
	}
	return found == 1
}
func backupMount(raw, target string, id uint64) bool {
	found := 0
	for _, l := range strings.Split(raw, "\n") {
		left, right, ok := strings.Cut(l, " - ")
		a, b := strings.Fields(left), strings.Fields(right)
		if !ok || len(a) < 6 || len(b) < 3 || a[4] != target {
			continue
		}
		found++
		i, e := strconv.ParseUint(a[0], 10, 64)
		if e != nil || i == 0 || id > 0 && id != i || a[3] != "/" || b[0] != "ext4" && b[0] != "xfs" {
			return false
		}
		opts := "," + a[5] + ","
		for _, flag := range []string{"rw", "nosuid", "nodev", "noexec"} {
			if !strings.Contains(opts, ","+flag+",") {
				return false
			}
		}
	}
	return found == 1
}
