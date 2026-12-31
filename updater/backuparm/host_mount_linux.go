//go:build linux

package backuparm

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"telecloud/backupwire"
	ht "telecloud/updater/hosttransition"
	tx "telecloud/updater/transaction"
	"time"

	"golang.org/x/sys/unix"
)

// HostMountCarryAuthority is independently resolved by the trusted stock
// lifecycle dispatcher, not deserialized from the requesting supervisor.
type HostMountCarryAuthority struct {
	Selection CarrySelection
	Facts     CarryFacts
}

type hostMountScope struct {
	domain           mountDomain
	ctx              context.Context
	supervisor       int
	parentNS, hostNS unix.Stat_t
	peer             DockerMountPeer
	parentFD, peerFD int
}

func nsIdentity(pid int) (z unix.Stat_t, err error) {
	err = unix.Stat(fmt.Sprintf("/proc/%d/ns/mnt", pid), &z)
	return
}
func sameNS(a, b unix.Stat_t) bool { return a.Dev == b.Dev && a.Ino == b.Ino && a.Ino != 0 }
func (s hostMountScope) current() bool {
	a, ea := nsIdentity(1)
	b, eb := nsIdentity(os.Getpid())
	c, ec := nsIdentity(s.peer.PID)
	d, ed := nsIdentity(s.supervisor)
	return ea == nil && eb == nil && ec == nil && ed == nil && sameNS(a, s.hostNS) && sameNS(b, a) && sameNS(c, a) && sameNS(d, s.parentNS) && !sameNS(d, a) && checkPeer(s.peer) && unix.PidfdSendSignal(s.peerFD, 0, nil, 0) == nil && unix.PidfdSendSignal(s.parentFD, 0, nil, 0) == nil
}
func hostMountInfo(pid int) ([]byte, error) {
	f, e := os.Open(fmt.Sprintf("/proc/%d/mountinfo", pid))
	if e != nil {
		return nil, ErrUnavailable
	}
	defer f.Close()
	raw, e := io.ReadAll(io.LimitReader(f, (2<<20)+1))
	if e != nil || len(raw) > 2<<20 {
		return nil, ErrUnavailable
	}
	return raw, nil
}
func exactNoMount(raw []byte, path string) bool {
	for _, ln := range strings.Split(string(raw), "\n") {
		z := strings.Fields(ln)
		if len(z) > 4 && (z[4] == path || strings.HasPrefix(z[4], path+"/")) {
			return false
		}
	}
	return true
}
func (s hostMountScope) parentStat(path string) (z unix.Stat_t, e error) {
	e = unix.Lstat(filepath.Join("/proc", strconv.Itoa(s.supervisor), "root", path), &z)
	return
}
func sameDir(a, b unix.Stat_t, uid, gid uint32, mode uint32) bool {
	return a.Dev == b.Dev && a.Ino == b.Ino && a.Ino != 0 && a.Mode&unix.S_IFMT == unix.S_IFDIR && b.Mode&unix.S_IFMT == unix.S_IFDIR && a.Uid == uid && b.Uid == uid && a.Gid == gid && b.Gid == gid && a.Mode&07777 == mode && b.Mode&07777 == mode
}
func (s hostMountScope) boundDir(path string, uid, gid uint32, mode os.FileMode) (*os.File, unix.Stat_t, error) {
	f, z, e := checkedDir(path, uid, gid, mode)
	if e != nil {
		return nil, z, e
	}
	p, e := s.parentStat(path)
	if e != nil || !sameDir(z, p, uid, gid, uint32(mode)) {
		f.Close()
		return nil, z, ErrUnavailable
	}
	return f, z, nil
}
func (s hostMountScope) locked(path string) bool {
	// A separate helper must not acquire the supervisor's held flock.
	// Verify the kernel reports the exact supervisor's exclusive write lock.
	f, e := os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW, 0)
	if e != nil {
		return false
	}
	defer f.Close()
	var z unix.Stat_t
	if unix.Fstat(int(f.Fd()), &z) != nil || z.Uid != 0 || z.Gid != 0 || z.Nlink != 1 || z.Mode&unix.S_IFMT != unix.S_IFREG || z.Mode&07777 != 0600 {
		return false
	}
	q, e := os.Open("/proc/locks")
	if e != nil {
		return false
	}
	defer q.Close()
	raw, e := io.ReadAll(io.LimitReader(q, (2<<20)+1))
	if e != nil || len(raw) > 2<<20 {
		return false
	}
	return exactFlock(raw, s.supervisor, z)
}
func exactFlock(raw []byte, pid int, z unix.Stat_t) bool {
	for _, ln := range strings.Split(string(raw), "\n") {
		a := strings.Fields(ln)
		if len(a) != 8 || a[1] != "FLOCK" || a[2] != "ADVISORY" || a[3] != "WRITE" || a[4] != strconv.Itoa(pid) || a[6] != "0" || a[7] != "EOF" {
			continue
		}
		key := strings.Split(a[5], ":")
		if len(key) != 3 {
			continue
		}
		maj, e := strconv.ParseUint(key[0], 16, 32)
		min, e2 := strconv.ParseUint(key[1], 16, 32)
		ino, e3 := strconv.ParseUint(key[2], 10, 64)
		if e == nil && e2 == nil && e3 == nil && uint32(maj) == unix.Major(uint64(z.Dev)) && uint32(min) == unix.Minor(uint64(z.Dev)) && ino == z.Ino {
			return true
		}
	}
	return false
}
func (s hostMountScope) volume(base string, p Provision, fresh, allowProjection bool) (*os.File, error) {
	if p.NamespaceDev != uint64(s.parentNS.Dev) || p.NamespaceInode != s.parentNS.Ino {
		return nil, ErrUnavailable
	}
	path := filepath.Join(base, "volume")
	raw, e := hostMountInfo(s.supervisor)
	if e != nil {
		return nil, e
	}
	id, e := mountID(raw, path)
	if allowProjection && (e != nil || s.domain.kind != 1) {
		id, e = s.domain.mount(s.ctx, raw, path, s.supervisor, p.Target)
	}
	if e != nil || id != p.StageMountID {
		return nil, ErrUnavailable
	}
	f, z, e := s.boundDir(path, 65532, 65532, 0700)
	if e != nil {
		return nil, e
	}
	if uint64(z.Dev) != p.StageDev || z.Ino != p.StageInode || fresh && !cleanVolume(int(f.Fd())) {
		f.Close()
		return nil, ErrUnavailable
	}
	host, e := mi()
	if e != nil {
		f.Close()
		return nil, e
	}
	id, e = mountID(host, path)
	if e != nil {
		f.Close()
		return nil, e
	}
	// Re-use exact stock capacity/data/flags checks, deriving only the observed
	// host-local mount ID and namespace from the same pinned volume inode.
	hp := p
	hp.NamespaceDev = uint64(s.hostNS.Dev)
	hp.NamespaceInode = s.hostNS.Ino
	hp.StageMountID = id
	if checkDataStrict(hp, int(f.Fd()), fresh, base) != nil {
		f.Close()
		return nil, ErrUnavailable
	}
	return f, nil
}
func (s hostMountScope) noMount(path string) bool {
	raw, e := mi()
	p, pe := hostMountInfo(s.supervisor)
	return e == nil && pe == nil && exactNoMount(raw, path) && exactNoMount(p, path)
}
func (s hostMountScope) mounted(path string, src unix.Stat_t, expected tx.Identity) (uint64, bool) {
	raw, e := mi()
	p, pe := hostMountInfo(s.supervisor)
	if e != nil || pe != nil {
		return 0, false
	}
	id, e := mountID(raw, path)
	_, pe = s.domain.mount(s.ctx, p, path, s.supervisor, expected)
	var z unix.Stat_t
	a, ae := s.parentStat(path)
	return id, e == nil && pe == nil && ae == nil && unix.Lstat(path, &z) == nil && sameDir(z, src, 65532, 65532, 0700) && sameDir(a, src, 65532, 65532, 0700) && s.current() && peerView(s.peer, path, uint64(src.Dev), src.Ino)
}
func (s hostMountScope) restored(path string, old unix.Stat_t) bool {
	var z unix.Stat_t
	a, e := s.parentStat(path)
	return e == nil && unix.Lstat(path, &z) == nil && sameDir(z, old, 0, 0, 0700) && sameDir(a, old, 0, 0, 0700) && s.noMount(path) && peerRestored(s.peer, path, old) && s.current()
}
func (s hostMountScope) move(ctx context.Context, src *os.File, path string, probe bool, lockPath string, expected tx.Identity) (ret error) {
	var orig unix.Stat_t
	if !s.current() || !s.noMount(path) || !s.locked(lockPath) || ctx.Err() != nil || unix.Fstat(int(src.Fd()), &orig) != nil {
		return ErrUnavailable
	}
	if probe {
		if e := os.Mkdir(path, 0700); e != nil {
			return ErrUnavailable
		}
	}
	target, old, e := s.boundDir(path, 0, 0, 0700)
	if e != nil {
		return e
	}
	defer target.Close()
	mounted := false
	var ownID uint64
	defer func() {
		if !probe {
			return
		} // Durable stock stage/slot remains for stock recovery.
		if mounted {
			raw, e := mi()
			id, ie := mountID(raw, path)
			var z unix.Stat_t
			if e != nil || ie != nil || ownID == 0 || id != ownID || unix.Lstat(path, &z) != nil || !sameDir(z, orig, 65532, 65532, 0700) || unix.Unmount(path, 0) != nil {
				ret = ErrUnavailable
				return
			}
		}
		if !s.restored(path, old) || os.Remove(path) != nil {
			ret = ErrUnavailable
			return
		}
		_, peerErr := s.parentStat(path)
		if _, e := os.Lstat(path); !os.IsNotExist(e) || !os.IsNotExist(peerErr) || !s.noMount(path) {
			ret = ErrUnavailable
		}
	}()
	names, e := target.Readdirnames(1)
	if e != io.EOF || len(names) != 0 {
		return ErrUnavailable
	}
	tree, e := unix.OpenTree(int(src.Fd()), "", unix.OPEN_TREE_CLONE|unix.OPEN_TREE_CLOEXEC|unix.AT_EMPTY_PATH)
	if e != nil {
		return ErrUnavailable
	}
	defer unix.Close(tree)
	var localTarget, localSource unix.Stat_t
	otherTarget, te := s.parentStat(path)
	otherSource, se := s.parentStat(src.Name())
	if ctx.Err() != nil || s.domain.check(ctx, expected) != nil || !s.current() || !s.noMount(path) || !s.locked(lockPath) || te != nil || se != nil || unix.Lstat(path, &localTarget) != nil || unix.Lstat(src.Name(), &localSource) != nil || !sameDir(localTarget, old, 0, 0, 0700) || !sameDir(otherTarget, old, 0, 0, 0700) || !sameDir(localSource, orig, 65532, 65532, 0700) || !sameDir(otherSource, orig, 65532, 65532, 0700) {
		return ErrUnavailable
	}
	if unix.MoveMount(tree, "", int(target.Fd()), "", unix.MOVE_MOUNT_F_EMPTY_PATH|unix.MOVE_MOUNT_T_EMPTY_PATH) != nil {
		return ErrUnavailable
	}
	mounted = true
	var ok bool
	ownID, ok = s.mounted(path, orig, expected)
	if !ok || ctx.Err() != nil || !s.locked(lockPath) {
		return ErrUnavailable
	}
	return nil
}
func (s hostMountScope) carryVolume(req HostMountRequest, a *HostMountCarryAuthority) (*os.File, string, error) {
	if a == nil || a.Selection.Target != req.Target || !digest(a.Selection.PoolID, 16) || !digest(a.Selection.PoolSHA, 32) {
		return nil, "", ErrUnavailable
	}
	sel, f := a.Selection, a.Facts
	pr := filepath.Join(poolDir, sel.PoolID)
	dir, _, e := s.boundDir(pr, 0, 0, 0700)
	if e != nil {
		return nil, "", e
	}
	dir.Close()
	raw, e := readFixed(pr, "pool.json", 16384)
	h := sha256.Sum256(raw)
	var p Pool
	if e != nil || hex.EncodeToString(h[:]) != sel.PoolSHA || json.Unmarshal(raw, &p) != nil || !backupwire.CanonicalJSON(raw, p) || !sameSlotFact(p, sel, f) {
		return nil, "", ErrUnavailable
	}
	sr := filepath.Join(pr, "slot"+strconv.Itoa(int(f.NextSlot)))
	current := filepath.Join(pr, "slot"+strconv.Itoa(int(f.PreviousSlot)))
	if !s.locked(filepath.Join(sr, "reserve.lock")) || checkSuccessorMark(sr, sel, f) != nil {
		return nil, "", ErrUnavailable
	}
	owner, e := slotTail(current)
	if e != nil || owner != (slotOwner{f.Current.Identity.Sequence, f.PreviousJob, f.Current.Identity.ManifestSHA256, f.Current.Identity.ArtifactSHA256}) {
		return nil, "", ErrUnavailable
	}
	tail, e := slotTail(sr)
	if e != nil || !eligibleTail(f, tail) {
		return nil, "", ErrUnavailable
	}
	nd := filepath.Join(operatorBase, req.Target.ManifestSHA256)
	d, _, e := s.boundDir(nd, 0, 0, 0700)
	if e != nil {
		return nil, "", e
	}
	d.Close()
	pin := p.Slots[f.NextSlot]
	want, _ := json.Marshal(carryRecord{req.Target, sel.PoolSHA, f, f.NextSlot, pin})
	rec, e := readFixed(nd, "carry.json", 65536)
	if e != nil || !bytes.Equal(want, rec) {
		return nil, "", ErrUnavailable
	}
	now := time.Now().Unix()
	gp := Provision{Version: 1, Purpose: "dedicated-release-B-staging", Target: req.Target, DBPath: f.Current.Data.Path, DBDev: f.Current.Data.Dev, DBInode: f.Current.Data.Ino, StageDev: pin.Dev, StageInode: pin.Ino, StageMountID: pin.MountID, NamespaceDev: p.NSDev, NamespaceInode: p.NSIno, CapacityBytes: pin.Capacity, DBMaxBytes: p.DBMax, WALReserveBytes: p.WALReserve, ChunkBytes: p.Chunk, Issued: now - 1, Expires: now + 23*3600}
	if !gp.valid(req.Target, now) {
		return nil, "", ErrUnavailable
	}
	src, e := s.volume(sr, gp, true, false)
	return src, filepath.Join(nd, "volume"), e
}

// ExecuteHostMount is the fixed root namespace endpoint. The dispatcher MUST
// authenticate the exact supervisor process and re-derive the durable phase,
// job and target from the stock store, plus its signed release policy and (for
// Carry) full completed predecessor evidence. No arbitrary path or mount flags.
func ExecuteHostMount(ctx context.Context, req HostMountRequest, supervisorPID int, peer DockerMountPeer, selection Selection, carry *HostMountCarryAuthority) error {
	return executeHostMount(ctx, req, supervisorPID, peer, selection, carry, stockMount())
}
func ExecuteDirectHostMount(ctx context.Context, req HostMountRequest, supervisorPID int, peer DockerMountPeer, selection Selection, carry *HostMountCarryAuthority, host *ht.HostAuthority) error {
	if host == nil || host.RequireHost(ctx, ht.GateMountHelper) != nil {
		return ErrUnavailable
	}
	md := mountDomain{kind: 2, host: host}
	sc, e := md.source(ctx, req.Target)
	if e != nil || req.Kind == HostMountCarry || carry != nil || selection.Standard || selection.Target != sc.Target() || selection.ProvisionSHA != sc.ProvisionSHA() {
		return ErrUnavailable
	}
	return executeHostMount(ctx, req, supervisorPID, peer, selection, carry, md)
}

// For the independently qualified completed lineage only. This entry does
// not authorize a future candidate: its only caller re-reads actual stock
// job, real prior promotion, protected exact carry/selection, and proof.
// It cannot install or infer a firstB9 grant and it cannot project two rows.
func ExecuteQualifiedCarryMount(ctx context.Context, req HostMountRequest, supervisorPID int, peer DockerMountPeer, selection Selection, carry *HostMountCarryAuthority, host *ht.HostAuthority, scope *ht.FirstB9ScopeAuthority) error {
	if host == nil || scope == nil || host.RequireHost(ctx, ht.GateMountHelper) != nil || scope.Require(ctx) != nil ||
		scope.Target() != host.Target() || scope.Base() != host.Base() || scope.HostInstallSHA() != host.HostInstallSHA() ||
		!req.Target.Valid() || req.Target.Sequence <= scope.Target().Sequence || req.Target.Schema != scope.Target().Schema {
		return ErrUnavailable
	}
	return executeHostMount(ctx, req, supervisorPID, peer, selection, carry, mountDomain{kind: 3, host: host})
}
func executeHostMount(ctx context.Context, req HostMountRequest, supervisorPID int, peer DockerMountPeer, selection Selection, carry *HostMountCarryAuthority, md mountDomain) error {
	if ctx == nil || ctx.Err() != nil || md.check(ctx, req.Target) != nil || os.Geteuid() != 0 || supervisorPID <= 1 || !req.Target.Valid() || !digest(req.Job, 16) || !checkPeer(peer) {
		return ErrUnavailable
	}
	host, e := nsIdentity(1)
	if e != nil {
		return ErrUnavailable
	}
	parent, e := nsIdentity(supervisorPID)
	if e != nil {
		return ErrUnavailable
	}
	pfd, e := unix.PidfdOpen(supervisorPID, 0)
	if e != nil {
		return ErrUnavailable
	}
	defer unix.Close(pfd)
	dfd, e := unix.PidfdOpen(peer.PID, 0)
	if e != nil {
		return ErrUnavailable
	}
	defer unix.Close(dfd)
	s := hostMountScope{md, ctx, supervisorPID, parent, host, peer, pfd, dfd}
	if !s.current() {
		return ErrUnavailable
	}
	root, _, e := s.boundDir(jobsBase, 0, 0, 0700)
	if e != nil {
		return e
	}
	defer root.Close()
	if req.Kind == HostMountCarry {
		src, path, e := s.carryVolume(req, carry)
		if e != nil {
			return e
		}
		defer src.Close()
		var carryExpected tx.Identity
		if md.kind == 3 {
			carryExpected = req.Target
		}
		return s.move(ctx, src, path, false, filepath.Join(filepath.Dir(src.Name()), "reserve.lock"), carryExpected)
	}
	if req.Kind != HostMountVisibility && req.Kind != HostMountStage {
		return ErrUnavailable
	}
	if selection.Standard || selection.Target != req.Target || !digest(selection.ProvisionSHA, 32) {
		return ErrUnavailable
	}
	p, base, e := loadGrant(operatorBase, selection)
	if e != nil {
		return e
	}
	if !s.locked(filepath.Join(base, "lease.lock")) {
		return ErrUnavailable
	}
	claimed, e := claimRead(base)
	if e != nil {
		return e
	}
	fresh := req.Kind == HostMountVisibility
	if fresh && claimed != "" || !fresh && claimed != req.Job {
		return ErrUnavailable
	}
	src, e := s.volume(base, p, fresh, true)
	if e != nil {
		return e
	}
	defer src.Close()
	if fresh {
		return s.move(ctx, src, filepath.Join(jobsBase, ".backup-view-"+req.Target.ManifestSHA256), true, filepath.Join(base, "lease.lock"), p.Target)
	}
	jobdir := filepath.Join(jobsBase, req.Job)
	d, _, e := s.boundDir(jobdir, 0, 0, 0700)
	if e != nil {
		return e
	}
	defer d.Close()
	return s.move(ctx, src, filepath.Join(jobdir, "backup-stage"), false, filepath.Join(base, "lease.lock"), p.Target)
}
