//go:build linux

package hostclient

import (
	"encoding/json"
	"strings"
	"testing"
)

func mockB() CandidatePlan {
	p := testCandidate(true)
	p.Backup = CandidateBackupCaps{Enabled: true, ArtifactSHA: p.ArtifactSHA, StageDev: 4, StageInode: 5, StageMountID: 6, CapacityBytes: 1 << 30, DBMaxBytes: 8 << 20, WALReserveBytes: 72 << 20, ChunkBytes: 1 << 20, PolicyDev: 3, PolicyInode: 100}
	return p
}
func TestPrivateAdminUpdaterProfile(t *testing.T) {
	a, b, trial := testCandidate(true), mockB(), testCandidate(false)
	for i, p := range []CandidatePlan{a, b, trial} {
		r, e := p.body()
		if e != nil {
			t.Fatal(i, e)
		}
		var c struct{ Env []string }
		if json.Unmarshal(r, &c) != nil || !p.envOK(c.Env) {
			t.Fatal(i, "env")
		}
		mounts := map[string]candidateMount{}
		for _, m := range p.mounts() {
			mounts[m.Target] = m
		}
		s, sok := mounts[updatePeerSocket]
		sp, pol := mounts["/run/drivecloud-backup-policy"]
		sg, stg := mounts["/run/drivecloud-backup-stage"]
		if sok != p.Private || sok && (!s.ReadOnly || s.Source != updatePeerSocket) || pol != p.Backup.Enabled || stg != p.Backup.Enabled || pol && (!sp.ReadOnly || sg.ReadOnly) {
			t.Fatal(i, "capability scope")
		}
		if _, bad := mounts["/run/drivecloud-updater"]; bad {
			t.Fatal("whole root runtime exposed")
		}
		if p.Private {
			dup := append(append([]string{}, c.Env...), "DRIVE_WRITER_CONTROL=1")
			if p.envOK(dup) || p.envOK([]string{"DRIVE_WRITER_CONTROL=1"}) {
				t.Fatal("duplicate/missing origin")
			}
		} else if p.envOK(append(c.Env, "DRIVECLOUD_BACKUP_V2_ENROLLMENT=1")) {
			t.Fatal("trial privileges")
		}
	}
	for _, o := range []string{"http://example.invalid", "https://*.invalid", "https://example.invalid/path", "https://user@example.invalid", "https://x.invalid#f", "https://x.invalid?", "//x.invalid"} {
		p := a
		p.PublicOrigin = o
		if p.valid() {
			t.Fatal("bad origin")
		}
	}
	trial.Backup = b.Backup
	if trial.valid() {
		t.Fatal("offline enrollment")
	}
	for _, kind := range []string{"wrong-elf", "allow-proxy", "unbounded", "rootfs", "db-large", "no-reserve", "partial"} {
		p := b
		switch kind {
		case "wrong-elf":
			p.Backup.ArtifactSHA = strings.Repeat("f", 64)
		case "allow-proxy":
			p.Backup.VerifiedLoopbackTLS = true
		case "unbounded":
			p.Backup.CapacityBytes = ^uint64(0)
		case "rootfs":
			p.Backup.StageDev = p.DataDevice
		case "db-large":
			p.Backup.DBMaxBytes = 33 << 30
		case "no-reserve":
			p.Backup.WALReserveBytes = 64 << 20
		case "partial":
			p.Backup.Enabled = false
		}
		if p.valid() {
			t.Fatal(kind)
		}
	}
}
func TestBackupCapacityAndMountBoundaries(t *testing.T) {
	p := mockB()
	b := p.Backup
	min := 3*b.DBMaxBytes + (64 << 20)
	for _, x := range []struct {
		total, free, db uint64
		start, ok       bool
	}{{b.CapacityBytes, min, b.WALReserveBytes, true, true}, {b.CapacityBytes, min - 1, b.WALReserveBytes, true, false}, {b.CapacityBytes, 64 << 20, b.WALReserveBytes, false, true}, {b.CapacityBytes, (64 << 20) - 1, b.WALReserveBytes, false, false}, {b.CapacityBytes, min, b.WALReserveBytes - 1, true, false}, {b.CapacityBytes + 1, min, b.WALReserveBytes, true, false}} {
		if stageSpace(b, x.total, x.free, x.db, x.start) != x.ok {
			t.Fatal("capacity boundary")
		}
	}
	m := "42 10 8:4 / /stage rw,nosuid,nodev,noexec - ext4 /dev/x rw"
	if !backupMount(m, "/stage", 42) {
		t.Fatal("valid stage")
	}
	for _, bad := range []string{strings.Replace(m, "8:4 / ", "8:4 /sub ", 1), strings.Replace(m, "noexec", "exec", 1), strings.Replace(m, "ext4", "tmpfs", 1), m + "\n" + m} {
		if backupMount(bad, "/stage", 42) {
			t.Fatal("unsafe mount")
		}
	}
	for _, x := range []struct {
		s  []string
		ok bool
	}{{nil, true}, {[]string{"probe.json"}, true}, {[]string{"redemption.json", "probe.json"}, true}, {[]string{"activation.json"}, false}, {[]string{"probe.json", "probe.json"}, false}, {[]string{"host-ledger.json"}, false}} {
		if policyShape(x.s) != x.ok {
			t.Fatal("policy exposure")
		}
	}
}
