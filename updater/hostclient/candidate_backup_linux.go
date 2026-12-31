//go:build linux

package hostclient

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"telecloud/hostbackup"
	ht "telecloud/updater/hosttransition"
	tx "telecloud/updater/transaction"
)

var backupPolicies = []string{"probe.json", "redemption.json", "acceptance.json", "activation.json"}

func policyShape(names []string) bool {
	if len(names) > len(backupPolicies) {
		return false
	}
	for _, p := range backupPolicies[:len(names)] {
		found := 0
		for _, q := range names {
			if q == p {
				found++
			}
		}
		if found != 1 {
			return false
		}
	}
	return true
}
func stageSpace(b CandidateBackupCaps, total, free, dbFree uint64, newJob bool) bool {
	if total != b.CapacityBytes || free > total || dbFree < b.WALReserveBytes || free < 64<<20 {
		return false
	}
	return !newJob || free >= 3*b.DBMaxBytes+(64<<20)
}
func systemSpace(path string) (uint64, uint64, int64, bool) {
	var f syscall.Statfs_t
	if syscall.Statfs(path, &f) != nil || f.Bsize <= 0 {
		return 0, 0, 0, false
	}
	unit := uint64(f.Bsize)
	if f.Blocks > ^uint64(0)/unit || f.Bavail > f.Blocks {
		return 0, 0, 0, false
	}
	return f.Blocks * unit, f.Bavail * unit, int64(f.Type), true
}

type backupLoopbackReceipt struct {
	Job, ArtifactSHA, PublicOrigin, AuditSHA string
	Port                                     uint16
	ObservedLoopback, HTTPS                  bool
}

func (p CandidatePlan) backupHostReady(ctx context.Context, d *Docker, newJob bool) bool {
	if !d.hostReady(ctx) {
		return false
	}
	var scope *ht.FirstB9ScopeAuthority
	var target tx.Identity
	if d.direct {
		var e error
		scope, target, e = d.directBackupScope(ctx, p, newJob)
		if e != nil {
			return false
		}
	}
	b := p.Backup
	if !b.Enabled || !b.valid(p) {
		return false
	}
	root := p.root()
	dest := filepath.Join(root, "backup-policy")
	stage := filepath.Join(root, "backup-stage")
	for i, path := range []string{dest, stage} {
		s, e := os.Lstat(path)
		if e != nil || !s.IsDir() {
			return false
		}
		u := s.Sys().(*syscall.Stat_t)
		if i == 0 {
			if u.Uid != 0 || u.Gid != 65532 || s.Mode().Perm() != 0750 || uint64(u.Dev) != b.PolicyDev || u.Ino != b.PolicyInode {
				return false
			}
		} else if u.Uid != 65532 || u.Gid != 65532 || s.Mode().Perm() != 0700 || uint64(u.Dev) != b.StageDev || u.Ino != b.StageInode {
			return false
		}
	}
	f, e := os.Open(dest)
	if e != nil {
		return false
	}
	names, e := f.Readdirnames(5)
	f.Close()
	inherited := len(names) == 2 && ((names[0] == "acceptance.json" && names[1] == "activation.json") || (names[1] == "acceptance.json" && names[0] == "activation.json")) && hostbackup.VerifiedCarryPublication(backupLedger, dest, b.ArtifactSHA, 65532)
	if e != nil && e != io.EOF || !inherited && !policyShape(names) {
		return false
	}
	for _, n := range names {
		s, e := os.Lstat(filepath.Join(dest, n))
		if e != nil || !s.Mode().IsRegular() || s.Mode().Perm() != 0440 || s.Size() < 2 || s.Size() > 1<<20 {
			return false
		}
		u := s.Sys().(*syscall.Stat_t)
		if u.Uid != 0 || u.Gid != 65532 || u.Nlink != 1 || uint64(u.Dev) != b.PolicyDev {
			return false
		}
	}
	if b.VerifiedLoopbackTLS {
		var r backupLoopbackReceipt
		if readOnce(root, "backup-loopback-https.json", &r) != nil || r.Job != p.Job || r.ArtifactSHA != p.ArtifactSHA || r.PublicOrigin != p.PublicOrigin || r.Port != p.LoopbackPort || r.AuditSHA != b.LoopbackProof || !r.ObservedLoopback || !r.HTTPS {
			return false
		}
	}
	s, e := os.Stat("/")
	if e != nil || uint64(s.Sys().(*syscall.Stat_t).Dev) == b.StageDev {
		return false
	}
	data, e := os.Stat(p.data())
	if e != nil || uint64(data.Sys().(*syscall.Stat_t).Dev) == b.StageDev {
		return false
	}
	mi, e := os.Open("/proc/self/mountinfo")
	if e != nil {
		return false
	}
	raw, e := io.ReadAll(io.LimitReader(mi, 2<<20+1))
	mi.Close()
	if e != nil || len(raw) > 2<<20 || !p.supervisorBackupMount(ctx, d, raw, stage, b.StageMountID, os.Getpid(), scope, target) {
		return false
	}
	total, free, fsType, ok := systemSpace(stage)
	if !ok || fsType != 0xef53 && fsType != 0x58465342 {
		return false
	}
	_, dbFree, _, ok := systemSpace(p.data())
	return ok && stageSpace(b, total, free, dbFree, newJob)
}
