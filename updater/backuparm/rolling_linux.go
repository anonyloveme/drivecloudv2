//go:build linux

package backuparm

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"golang.org/x/sys/unix"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"telecloud/backupwire"
	"telecloud/hostbackup"
	hc "telecloud/updater/hostclient"
	ht "telecloud/updater/hosttransition"
	tx "telecloud/updater/transaction"
	"time"
)

const poolDir = "/var/lib/drivecloud-updater/backup-v2/pools"

type Slot struct{ Dev, Ino, MountID, Capacity uint64 }
type Pool struct {
	Version                                                                       int
	Purpose, ID, Repository, SignerSHA, PrivilegesSHA, BackupABISHA, ScopeSealSHA string
	Schema, DBMax, Chunk, WALReserve, NSDev, NSIno                                uint64
	Slots                                                                         [2]Slot
}
type CarrySelection struct {
	Target                                                              tx.Identity
	PoolID, PoolSHA, Repository, SignerSHA, PrivilegesSHA, BackupABISHA string
}
type CarryFacts struct {
	PastScope                                                                                        hostbackup.ScopeStamp
	PreviousPolicySHA, OriginNonce                                                                   string
	Current                                                                                          hc.RuntimeBinding
	PreviousJob                                                                                      string
	InstalledStageDev, InstalledStageIno                                                             uint64
	AnchorFromInstalledPolicySHA, ScopeSealSHA, PrivilegesSHA, BackupABISHA, LocalProfileEvidenceSHA string
	PreviousSlot, NextSlot                                                                           uint8
	PreviousBackupEnabled, PreviousArmed                                                             bool
	// Required if the alternate slot was used previously. Returned only after
	// positively resolving its last registered owner and observing it stopped,
	// fenced and free of any live external claim. Never inferred from an idle timer.
	RetiredJob, RetirementReceiptSHA string
}
type CarryConfig struct {
	HostMount    func(context.Context, HostMountRequest) error
	ObservePrior func(context.Context, CarryFacts) (CarryFacts, error)
	Daemon       func(context.Context) (DockerMountPeer, error)
	// Routes must reject an unknown target. Resolve must derive target privileges
	// and ABI from the authenticated Release manifest, NEVER a front-end flag.
	Resolve func(context.Context, tx.Identity) (CarrySelection, error)
	// Before must pin the active installed binding from the root index + actual
	// process kernel identity. After sealing use RootObservation, not live.Current.
	Before func(context.Context, CarrySelection, Pool) (CarryFacts, error)
	// Rebind decides only a *no-send* continuation in the exact sealed job.
	// This callable has no synthetic-probe or transport authority.
	Rebind NoSendCarry
}
type NoSendCarry interface {
	CarryQualified(context.Context, Pool, CarryFacts, hc.RuntimeIntent, hc.CandidatePin, hc.Observed, hc.PromotionReceipt) error
}
type CarryBoundary struct {
	mu        sync.Mutex
	Cfg       CarryConfig
	roots     roots
	poolRoot  string
	base      *Boundary
	selection Selection
	pending   CarrySelection
	facts     CarryFacts
	pool      Pool
	slotLock  *os.File
}

func NewCarry(c CarryConfig) (*CarryBoundary, error) {
	return newCarryDomain(c, stockMount())
}
func NewDirectCarry(c CarryConfig, h *ht.HostAuthority) (*CarryBoundary, error) {
	if h == nil || c.HostMount == nil || h.RequireHost(context.Background(), ht.GateBackupSelection) != nil {
		return nil, ErrUnavailable
	}
	return newCarryDomain(c, mountDomain{kind: 3, host: h})
}
func newCarryDomain(c CarryConfig, md mountDomain) (*CarryBoundary, error) {
	if c.Resolve == nil || c.Before == nil || c.ObservePrior == nil {
		return nil, ErrUnavailable
	}
	w := &CarryBoundary{Cfg: c, roots: roots{operatorBase, jobsBase}, poolRoot: poolDir}
	b, e := New(Config{Daemon: c.Daemon, HostMount: c.HostMount, Select: func(_ context.Context, n tx.Identity) (Selection, error) {
		if w.selection.Target != n {
			return Selection{}, ErrUnavailable
		}
		return w.selection, nil
	}})
	if e != nil {
		return nil, e
	}
	b.domain = md
	w.base = b
	return w, e
}
func (w *CarryBoundary) release() {
	if w.slotLock != nil {
		w.slotLock.Close()
		w.slotLock = nil
	}
	w.base.Close()
	w.pending = CarrySelection{}
	w.selection = Selection{}
	w.facts = CarryFacts{}
	w.pool = Pool{}
}
func (w *CarryBoundary) Close() { w.mu.Lock(); defer w.mu.Unlock(); w.release() }
func (w *CarryBoundary) rootCheck(c context.Context, n tx.Identity) (p Pool, s CarrySelection, r string, e error) {
	if c == nil || c.Err() != nil || !n.Valid() {
		e = ErrUnavailable
		return
	}
	s, e = w.Cfg.Resolve(c, n)
	if e != nil || s.Target != n || !digest(s.PoolSHA, 32) || !digest(s.PoolID, 16) {
		e = ErrUnavailable
		return
	}
	r = filepath.Join(w.poolRoot, s.PoolID)
	d, _, e := checkedDir(r, 0, 0, 0700)
	if e != nil {
		return
	}
	d.Close()
	b, e := readFixed(r, "pool.json", 16384)
	h := sha256.Sum256(b)
	if e != nil || hex.EncodeToString(h[:]) != s.PoolSHA || json.Unmarshal(b, &p) != nil || !backupwire.CanonicalJSON(b, p) || !p.compat(s) {
		e = ErrUnavailable
		return
	}
	return
}
func (p Pool) compat(s CarrySelection) bool {
	v, w := p.Slots[0], p.Slots[1]
	return p.Version == 1 && p.Purpose == "reusable-two-slot-backup" && s.Target.Valid() && p.ID == s.PoolID && p.Repository != "" && p.Repository == s.Repository && digest(p.SignerSHA, 32) && p.SignerSHA == s.SignerSHA && digest(p.PrivilegesSHA, 32) && p.PrivilegesSHA == s.PrivilegesSHA && digest(p.BackupABISHA, 32) && p.BackupABISHA == s.BackupABISHA && digest(p.ScopeSealSHA, 32) && p.Schema == s.Target.Schema && p.NSDev > 0 && p.NSIno > 0 && v.Dev > 0 && w.Dev > 0 && v.Dev != w.Dev && v.Ino > 0 && w.Ino > 0 && v.MountID != w.MountID && v.MountID > 0 && w.MountID > 0 && v.Capacity == w.Capacity && v.Capacity >= 64<<20 && v.Capacity <= 128<<30 && p.DBMax >= 1<<20 && p.DBMax <= 32<<30 && p.Chunk >= 1024 && p.Chunk <= 32<<20 && p.DBMax <= p.Chunk*4096 && p.DBMax <= (v.Capacity-(64<<20))/3 && p.WALReserve >= p.DBMax+(64<<20) && p.WALReserve <= 1<<40
}
func (p Pool) accept(s CarrySelection, f CarryFacts) bool {
	o := f.Current
	return (!f.PreviousArmed || f.PastScope.Valid() && digest(f.PreviousPolicySHA, 32) && digest(f.OriginNonce, 16)) && p.compat(s) && f.PreviousBackupEnabled && o.Identity.Valid() && o.Identity.Sequence < s.Target.Sequence && o.Identity.ArtifactSHA256 != s.Target.ArtifactSHA256 && o.Identity.Schema == s.Target.Schema && o.Seen.ArtifactSHA == o.Identity.ArtifactSHA256 && digest(o.Seen.CID, 32) && digest(o.Seen.SpecSHA, 32) && len(o.Seen.Process) > 8 && digest(f.PreviousJob, 16) && f.AnchorFromInstalledPolicySHA == s.PoolSHA && f.ScopeSealSHA == p.ScopeSealSHA && f.PrivilegesSHA == p.PrivilegesSHA && f.BackupABISHA == p.BackupABISHA && digest(f.LocalProfileEvidenceSHA, 32) && f.PreviousSlot < 2 && f.NextSlot == 1-f.PreviousSlot && f.InstalledStageDev == p.Slots[f.PreviousSlot].Dev && f.InstalledStageIno == p.Slots[f.PreviousSlot].Ino && o.Data.Dev != 0 && o.Data.Ino != 0 && o.Data.Dev != p.Slots[0].Dev && o.Data.Dev != p.Slots[1].Dev && filepath.IsAbs(o.Data.Path) && filepath.Clean(o.Data.Path) == o.Data.Path
}
func sameSlotFact(p Pool, s CarrySelection, f CarryFacts) bool {
	return p.accept(s, f) && (f.RetiredJob == "" && f.RetirementReceiptSHA == "" || digest(f.RetiredJob, 16) && f.RetiredJob != f.PreviousJob && digest(f.RetirementReceiptSHA, 32))
}
func storedRoot(base, name string, data []byte) error {
	if b, e := readFixed(base, name, 16384); e == nil {
		if bytes.Equal(b, data) {
			return nil
		}
		return ErrUnavailable
	} else if !os.IsNotExist(e) {
		return ErrUnavailable
	}
	d, _, e := checkedDir(base, 0, 0, 0700)
	if e != nil {
		return e
	}
	defer d.Close()
	f, e := os.CreateTemp(base, ".stage-")
	if e != nil {
		return ErrUnavailable
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if len(data) == 0 || len(data) > 16384 {
		return ErrUnavailable
	}
	if n, e := f.Write(data); e != nil || n != len(data) || f.Chmod(0400) != nil || f.Sync() != nil || os.Link(f.Name(), filepath.Join(base, name)) != nil || os.Remove(f.Name()) != nil || d.Sync() != nil {
		return ErrUnavailable
	}
	return nil
}
func pinfile(base, name string) (*os.File, error) {
	f, e := os.OpenFile(filepath.Join(base, name), os.O_RDWR|unix.O_NOFOLLOW, 0)
	if e != nil {
		return nil, ErrUnavailable
	}
	var z unix.Stat_t
	if unix.Fstat(int(f.Fd()), &z) != nil || z.Mode&unix.S_IFMT != unix.S_IFREG || z.Mode&07777 != 0600 || z.Uid != 0 || z.Gid != 0 || z.Nlink != 1 || unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB) != nil {
		f.Close()
		return nil, ErrUnavailable
	}
	return f, nil
}

type slotOwner struct {
	Sequence                uint64
	Job, Manifest, Artifact string
}

func soOK(o slotOwner) bool {
	return o.Sequence > 0 && o.Sequence <= 1<<53-1 && digest(o.Job, 16) && digest(o.Manifest, 32) && digest(o.Artifact, 32)
}
func ownerName(o slotOwner) string { return "owner-" + strconv.FormatUint(o.Sequence, 10) + ".json" }
func ownSlot(dir string, o slotOwner) error {
	if !soOK(o) {
		return ErrUnavailable
	}
	v, _ := json.Marshal(o)
	return storedRoot(dir, ownerName(o), v)
}
func slotTail(dir string) (slotOwner, error) {
	var last slotOwner
	fd, _, e := checkedDir(dir, 0, 0, 0700)
	if e != nil {
		return last, e
	}
	defer fd.Close()
	v, e := fd.Readdirnames(4097)
	if len(v) > 4096 || e != nil && e != io.EOF {
		return last, ErrUnavailable
	}
	for _, k := range v {
		if !strings.HasPrefix(k, "owner-") {
			continue
		}
		b, e := readFixed(dir, k, 1536)
		var o slotOwner
		if e != nil || json.Unmarshal(b, &o) != nil || !backupwire.CanonicalJSON(b, o) || !soOK(o) || ownerName(o) != k {
			return last, ErrUnavailable
		}
		if last.Sequence < o.Sequence {
			last = o
		}
	}
	return last, nil
}
func eligibleTail(f CarryFacts, t slotOwner) bool {
	return t == (slotOwner{}) && f.RetiredJob == "" || t.Job == f.RetiredJob && t.Job != "" && t.Sequence < f.Current.Identity.Sequence && digest(f.RetirementReceiptSHA, 32)
}

// successorMark uses the same canonical bytes for advisory Preview, locked
// Preflight and the later immutable private claim.
func successorMark(s CarrySelection, f CarryFacts) (string, []byte) {
	mark := struct{ OldArtifact, TargetManifest, TargetArtifact, Pool, PreviousJob, RetiredJob, Retirement string }{f.Current.Identity.ArtifactSHA256, s.Target.ManifestSHA256, s.Target.ArtifactSHA256, s.PoolSHA, f.PreviousJob, f.RetiredJob, f.RetirementReceiptSHA}
	b, _ := json.Marshal(mark)
	return "from-" + f.Current.Identity.ManifestSHA256 + ".json", b
}
func checkSuccessorMark(slot string, s CarrySelection, f CarryFacts) error {
	name, want := successorMark(s, f)
	b, e := readFixed(slot, name, 4096)
	if os.IsNotExist(e) {
		return nil
	}
	if e != nil || !bytes.Equal(b, want) {
		return ErrUnavailable
	}
	return nil
}

type carryRecord struct {
	Target  tx.Identity
	PoolSHA string
	Facts   CarryFacts
	Slot    uint8
	Source  Slot
}

func (w *CarryBoundary) stage(c context.Context, p Pool, s CarrySelection, f CarryFacts, pr string) (retErr error) {
	if !sameSlotFact(p, s, f) || f.PreviousArmed && w.Cfg.Rebind == nil {
		return ErrUnavailable
	}
	sr := filepath.Join(pr, "slot"+strconv.Itoa(int(f.NextSlot)))
	sd, _, e := checkedDir(sr, 0, 0, 0700)
	if e != nil {
		return e
	}
	defer sd.Close()
	defer func() {
		if retErr != nil {
			w.release()
		}
	}()
	if w.slotLock == nil {
		w.slotLock, e = pinfile(sr, "reserve.lock")
		if e != nil {
			return e
		}
	} else if w.slotLock.Name() != filepath.Join(sr, "reserve.lock") {
		return ErrUnavailable
	}
	// Do not trust a stale or bypassed UI Preview. An aborted private
	// Prepare can have committed this mark before publishing a slot owner.
	// Reject that conflict under the held lock before any new reservation,
	// dynamic mount, or public maintenance.
	if e := checkSuccessorMark(sr, s, f); e != nil {
		return e
	}
	newDir := filepath.Join(w.roots.res, s.Target.ManifestSHA256)
	rd, _, e := checkedDir(w.roots.res, 0, 0, 0700)
	if e != nil {
		return e
	}
	defer rd.Close()
	e = unix.Mkdirat(int(rd.Fd()), s.Target.ManifestSHA256, 0700)
	if e != nil && e != unix.EEXIST {
		return ErrUnavailable
	}
	nd, _, e := checkedDir(newDir, 0, 0, 0700)
	if e != nil {
		return e
	}
	defer nd.Close()
	if rd.Sync() != nil {
		return ErrUnavailable
	}
	currentDir := filepath.Join(pr, "slot"+strconv.Itoa(int(f.PreviousSlot)))
	currentOwner := slotOwner{f.Current.Identity.Sequence, f.PreviousJob, f.Current.Identity.ManifestSHA256, f.Current.Identity.ArtifactSHA256}
	nowOwner, oe := slotTail(currentDir)
	if oe != nil || nowOwner.Sequence > currentOwner.Sequence || ownSlot(currentDir, currentOwner) != nil {
		return ErrUnavailable
	}
	tail, te := slotTail(sr)
	if te != nil || !eligibleTail(f, tail) {
		return ErrUnavailable
	}
	pin := p.Slots[f.NextSlot]
	src, st, e := checkedDir(filepath.Join(sr, "volume"), 65532, 65532, 0700)
	if e != nil {
		return e
	}
	defer src.Close()
	if uint64(st.Dev) != pin.Dev || st.Ino != pin.Ino || !cleanVolume(int(src.Fd())) {
		return ErrUnavailable
	}
	// Lease ownership is monotonic: one following selection per installed
	// release/slot, plus independently proved retirement of any older claimant.
	// A current generation may not be supplanted by a competing manifest/job.
	named := filepath.Join(newDir, "volume")
	if e = unix.Mkdirat(int(nd.Fd()), "volume", 0700); e != nil && e != unix.EEXIST {
		return ErrUnavailable
	}
	now := time.Now().Unix()
	gp := Provision{Version: 1, Purpose: "dedicated-release-B-staging", Target: s.Target, DBPath: f.Current.Data.Path, DBDev: f.Current.Data.Dev, DBInode: f.Current.Data.Ino, StageDev: pin.Dev, StageInode: pin.Ino, StageMountID: pin.MountID, NamespaceDev: p.NSDev, NamespaceInode: p.NSIno, CapacityBytes: pin.Capacity, DBMaxBytes: p.DBMax, WALReserveBytes: p.WALReserve, ChunkBytes: p.Chunk, Issued: now - 1, Expires: now + 23*3600}
	// Check actual originating volume/quota/WAL reserve, not configuration alone.
	if !gp.valid(s.Target, now) || checkDataStrict(gp, int(src.Fd()), true, sr) != nil {
		return ErrUnavailable
	}
	raw, e := mi()
	if e != nil {
		return e
	}
	mid, me := mountID(raw, named)
	if me != nil {
		for _, ln := range strings.Split(string(raw), "\n") {
			z := strings.Fields(ln)
			if len(z) > 4 && z[4] == named {
				return ErrUnavailable
			}
		}
		dst, _, ex := checkedDir(named, 0, 0, 0700)
		if ex != nil {
			return ex
		}
		defer dst.Close()
		names, er := dst.Readdirnames(1)
		if er != io.EOF || len(names) > 0 {
			return ErrUnavailable
		}
		if w.Cfg.HostMount != nil {
			// Write the same canonical carry facts before the host helper.
			// If this record exists but the mount is absent, an interruption
			// is ambiguous: retain the evidence and refuse automatic replay.
			_, readErr := readFixed(newDir, "carry.json", 16384)
			if !os.IsNotExist(readErr) {
				return ErrUnavailable
			}
			rec, _ := json.Marshal(carryRecord{s.Target, s.PoolSHA, f, f.NextSlot, pin})
			if storedRoot(newDir, "carry.json", rec) != nil ||
				w.Cfg.HostMount(c, HostMountRequest{Kind: HostMountCarry, Target: s.Target}) != nil || c.Err() != nil {
				return ErrUnavailable
			}
		} else {
			tree, ex := unix.OpenTree(int(src.Fd()), "", unix.OPEN_TREE_CLONE|unix.OPEN_TREE_CLOEXEC|unix.AT_EMPTY_PATH)
			if ex != nil {
				return ErrUnavailable
			}
			defer unix.Close(tree)
			if unix.MoveMount(tree, "", int(dst.Fd()), "", unix.MOVE_MOUNT_F_EMPTY_PATH|unix.MOVE_MOUNT_T_EMPTY_PATH) != nil {
				return ErrUnavailable
			}
		}
		raw, e = mi()
		if e != nil {
			return e
		}
		mid, me = mountID(raw, named)
	}
	dst, ds, e := checkedDir(named, 65532, 65532, 0700)
	if e != nil || me != nil {
		return ErrUnavailable
	}
	dst.Close()
	if uint64(ds.Dev) != pin.Dev || ds.Ino != pin.Ino || mid == pin.MountID ||
		(w.Cfg.HostMount != nil && (!w.base.finalView(c, named, pin.Dev, pin.Ino) || checkDataStrict(gp, int(src.Fd()), true, sr) != nil)) {
		return ErrUnavailable
	}
	if w.Cfg.HostMount != nil {
		// Before creating a provision, independently re-read the unchanged
		// write-ahead authority; never bless an unaccounted existing mount.
		rec, _ := json.Marshal(carryRecord{s.Target, s.PoolSHA, f, f.NextSlot, pin})
		saved, err := readFixed(newDir, "carry.json", 16384)
		if err != nil || !bytes.Equal(saved, rec) {
			return ErrUnavailable
		}
	}
	gp.StageMountID = mid
	old, ex := readFixed(newDir, "provision.json", 8192)
	if ex == nil {
		var last Provision
		if json.Unmarshal(old, &last) != nil || !backupwire.CanonicalJSON(old, last) {
			return ErrUnavailable
		}
		gp.Issued = last.Issued
		gp.Expires = last.Expires
		if gp != last || !last.valid(s.Target, now) {
			return ErrUnavailable
		}
	} else if !os.IsNotExist(ex) {
		return ErrUnavailable
	}
	gf, _ := json.Marshal(gp)
	if storedRoot(newDir, "provision.json", gf) != nil {
		return ErrUnavailable
	}
	rec, _ := json.Marshal(carryRecord{s.Target, s.PoolSHA, f, f.NextSlot, pin})
	if storedRoot(newDir, "carry.json", rec) != nil {
		return ErrUnavailable
	}
	lf, e := os.OpenFile(filepath.Join(newDir, "lease.lock"), os.O_CREATE|os.O_EXCL|os.O_RDWR|unix.O_NOFOLLOW, 0600)
	if e != nil && !os.IsExist(e) {
		return ErrUnavailable
	}
	if e == nil {
		if lf.Sync() != nil {
			lf.Close()
			return ErrUnavailable
		}
		lf.Close()
		if nd.Sync() != nil {
			return ErrUnavailable
		}
	}
	hs := sha256.Sum256(gf)
	w.selection = Selection{Target: s.Target, ProvisionSHA: hex.EncodeToString(hs[:])}
	w.pool = p
	w.pending = s
	w.facts = f
	w.base.roots = w.roots
	return w.base.Preflight(c, s.Target)
}
func (w *CarryBoundary) Preflight(c context.Context, n tx.Identity) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	p, s, pr, e := w.rootCheck(c, n)
	if e != nil {
		return e
	}
	if w.pending.Target.Valid() && w.pending != s {
		return ErrUnavailable
	}
	f, e := w.Cfg.Before(c, s, p)
	if e != nil {
		return e
	}
	f, e = w.Cfg.ObservePrior(c, f)
	if e != nil {
		return e
	}
	return w.stage(c, p, s, f, pr)
}
func (w *CarryBoundary) restored(c context.Context, x hc.RuntimeIntent) error {
	p, s, _, e := w.rootCheck(c, x.Next)
	if e != nil {
		return e
	}
	dir := filepath.Join(w.roots.res, x.Next.ManifestSHA256)
	d, _, e := checkedDir(dir, 0, 0, 0700)
	if e != nil {
		return e
	}
	d.Close()
	b, e := readFixed(dir, "carry.json", 16384)
	var r carryRecord
	if e != nil || json.Unmarshal(b, &r) != nil || !backupwire.CanonicalJSON(b, r) || r.Target != x.Next || r.PoolSHA != s.PoolSHA || !sameSlotFact(p, s, r.Facts) || r.Facts.Current != x.Old || r.Slot != r.Facts.NextSlot || r.Source != p.Slots[r.Slot] {
		return ErrUnavailable
	}
	if r.Facts.PreviousArmed && w.Cfg.Rebind == nil {
		return ErrUnavailable
	}
	raw, e := readFixed(dir, "provision.json", 8192)
	if e != nil {
		return e
	}
	h := sha256.Sum256(raw)
	sel := Selection{Target: x.Next, ProvisionSHA: hex.EncodeToString(h[:])}
	q, _, e := loadGrant(w.roots.res, sel)
	slot := p.Slots[r.Slot]
	if e != nil || q.StageDev != slot.Dev || q.StageInode != slot.Ino || q.CapacityBytes != slot.Capacity || q.DBDev != x.Old.Data.Dev || q.DBInode != x.Old.Data.Ino || q.DBPath != x.Old.Data.Path || q.DBMaxBytes != p.DBMax || q.ChunkBytes != p.Chunk || q.WALReserveBytes != p.WALReserve || q.NamespaceDev != p.NSDev || q.NamespaceInode != p.NSIno {
		return ErrUnavailable
	}
	if w.slotLock == nil {
		sr := filepath.Join(w.poolRoot, s.PoolID, "slot"+strconv.Itoa(int(r.Slot)))
		sd, _, e := checkedDir(sr, 0, 0, 0700)
		if e != nil {
			return e
		}
		sd.Close()
		w.slotLock, e = pinfile(sr, "reserve.lock")
		if e != nil {
			return e
		}
	}
	w.base.roots = w.roots
	w.selection = sel
	w.pool = p
	w.facts = r.Facts
	w.pending = s
	return nil
}
func (w *CarryBoundary) PreparePrivate(c context.Context, x hc.RuntimeIntent) (hc.CandidateBackupCaps, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if e := w.restored(c, x); e != nil {
		return hc.CandidateBackupCaps{}, e
	}
	// Only once private dispatch begins, never consume a successor choice on preflight failure.
	f, s := w.facts, w.pending
	sr := filepath.Join(w.poolRoot, s.PoolID, "slot"+strconv.Itoa(int(f.NextSlot)))
	name, mb := successorMark(s, f)
	if w.slotLock == nil || w.slotLock.Name() != filepath.Join(sr, "reserve.lock") || storedRoot(sr, name, mb) != nil {
		return hc.CandidateBackupCaps{}, ErrUnavailable
	}
	caps, e := w.base.PreparePrivate(c, x)
	if e != nil {
		return hc.CandidateBackupCaps{}, e
	}
	tail, e := slotTail(sr)
	owner := slotOwner{x.Next.Sequence, x.Job, x.Next.ManifestSHA256, x.Next.ArtifactSHA256}
	if e != nil || tail != owner && !eligibleTail(w.facts, tail) || ownSlot(sr, owner) != nil {
		return hc.CandidateBackupCaps{}, ErrUnavailable
	}
	return caps, nil
}
func (w *CarryBoundary) AfterPromotion(c context.Context, x hc.RuntimeIntent, pin hc.CandidatePin, o hc.Observed, r hc.PromotionReceipt) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if e := w.restored(c, x); e != nil {
		return e
	}
	defer w.release()
	// No Review callback, probe or send is reachable from this route.
	if e := w.base.AfterPromotion(c, x, pin, o, r); e != nil {
		return e
	}
	if !w.facts.PreviousArmed {
		return nil
	}
	if w.Cfg.Rebind == nil {
		return ErrUnavailable
	}
	return w.Cfg.Rebind.CarryQualified(c, w.pool, w.facts, x, pin, o, r)
}
