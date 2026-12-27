//go:build linux

package backuparm

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"golang.org/x/sys/unix"
	"os"
	"path/filepath"
	"strings"
	hc "telecloud/updater/hostclient"
	tx "telecloud/updater/transaction"
	"testing"
	"time"
)

func token(x string, n int) string { return strings.Repeat(x, n) }
func TestNativeInheritedTwoSlots(t *testing.T) {
	base := os.Getenv("DC_TEST_TWO")
	if base == "" {
		t.Skip("scoped two-volume native fixture only")
	}
	if !strings.HasPrefix(base, "/run/drivecloud-brot-") || os.Geteuid() != 0 {
		t.Fatal("not isolated")
	}
	ns, _ := os.Readlink("/proc/self/ns/mnt")
	sys, _ := os.Readlink("/proc/1/ns/mnt")
	net, _ := os.Readlink("/proc/self/ns/net")
	hn, _ := os.Readlink("/proc/1/ns/net")
	if ns == sys || net == hn {
		t.Fatal("isolation")
	}
	ctx := context.Background()
	peer := daemonFixture(t, base, false)
	old := fixtureID()
	old.Sequence = 1
	old.Version = "2.0.1"
	old.ManifestSHA256 = token("1", 64)
	old.ArtifactSHA256 = token("2", 64)
	first := fixtureID()
	first.Sequence = 2
	first.Version = "2.0.2"
	next := fixtureID()
	next.Sequence = 3
	next.Version = "2.0.3"
	next.ManifestSHA256 = token("c", 64)
	next.ArtifactSHA256 = token("d", 64)
	bj, cj := token("b", 32), token("c", 32)
	rr := roots{base + "/reserve", base + "/jobs"}
	poolDir := base + "/pools/" + token("3", 32)
	for _, p := range []string{rr.jobs + "/" + bj, rr.jobs + "/" + cj, rr.jobs + "/" + bj + "/snapshot/candidate"} {
		if os.MkdirAll(p, 0700) != nil {
			t.Fatal("dirs")
		}
	}
	var nsid, db, cdb unix.Stat_t
	unix.Stat("/proc/self/ns/mnt", &nsid)
	unix.Stat(base+"/db", &db)
	unix.Stat(rr.jobs+"/"+bj+"/snapshot/candidate", &cdb)
	p := Pool{Version: 1, Purpose: "reusable-two-slot-backup", ID: token("3", 32), Repository: "fixture/drive", SignerSHA: token("3", 64), PrivilegesSHA: token("4", 64), BackupABISHA: token("5", 64), ScopeSealSHA: token("6", 64), Schema: next.Schema, DBMax: 2 << 20, Chunk: 1 << 20, WALReserve: 66 << 20, NSDev: uint64(nsid.Dev), NSIno: nsid.Ino}
	for i, n := range []string{"slot0", "slot1"} {
		dir := poolDir + "/" + n
		path := dir + "/volume"
		f, s, e := checkedDir(path, 65532, 65532, 0700)
		if e != nil {
			t.Fatal(e)
		}
		total, _, _, e := fspace(int(f.Fd()))
		f.Close()
		raw, _ := mi()
		mid, ee := mountID(raw, path)
		if e != nil || ee != nil {
			t.Fatal("slot")
		}
		p.Slots[i] = Slot{uint64(s.Dev), s.Ino, mid, total}
		if os.WriteFile(dir+"/reserve.lock", nil, 0600) != nil {
			t.Fatal("lock")
		}
	}
	if p.Slots[0].Dev == p.Slots[1].Dev {
		t.Fatal("not separate filesystems")
	}
	pb, _ := json.Marshal(p)
	if os.WriteFile(poolDir+"/pool.json", pb, 0400) != nil {
		t.Fatal("pool")
	}
	h := sha256.Sum256(pb)
	anchor := hex.EncodeToString(h[:])
	// A -> B uses bootstrap target-specific provisioning for slot0, once.
	bdir := rr.res + "/" + first.ManifestSHA256
	raw, _ := mi()
	mid, e := mountID(raw, bdir+"/volume")
	if e != nil {
		t.Fatal("B bootstrap mount")
	}
	sl := p.Slots[0]
	now := time.Now().Unix()
	g := Provision{Version: 1, Purpose: "dedicated-release-B-staging", Target: first, DBPath: base + "/db", DBDev: uint64(db.Dev), DBInode: db.Ino, StageDev: sl.Dev, StageInode: sl.Ino, StageMountID: mid, NamespaceDev: p.NSDev, NamespaceInode: p.NSIno, CapacityBytes: sl.Capacity, DBMaxBytes: p.DBMax, WALReserveBytes: p.WALReserve, ChunkBytes: p.Chunk, Issued: now - 1, Expires: now + 180}
	gb, _ := json.Marshal(g)
	gh := sha256.Sum256(gb)
	os.WriteFile(bdir+"/provision.json", gb, 0400)
	os.WriteFile(bdir+"/lease.lock", nil, 0600)
	boot, _ := New(Config{Daemon: peer, Select: func(context.Context, tx.Identity) (Selection, error) {
		return Selection{Target: first, ProvisionSHA: hex.EncodeToString(gh[:])}, nil
	}})
	boot.roots = rr
	defer boot.Close()
	if e = boot.Preflight(ctx, first); e != nil {
		t.Fatal("A->B preflight", e)
	}
	bx := hc.RuntimeIntent{Job: bj, Next: first}
	bx.Old.Identity = old
	bx.Old.Data.Path = g.DBPath
	bx.Old.Data.Dev = g.DBDev
	bx.Old.Data.Ino = g.DBInode
	bx.Artifact.SHA256 = first.ArtifactSHA256
	bx.Artifact.Transaction = bj
	bCaps, e := boot.PreparePrivate(ctx, bx)
	if e != nil || bCaps.StageDev != sl.Dev {
		t.Fatal("A->B prepare", e)
	}
	boot.Close()
	f := CarryFacts{PreviousJob: bj, InstalledStageDev: bCaps.StageDev, InstalledStageIno: bCaps.StageInode, AnchorFromInstalledPolicySHA: anchor, ScopeSealSHA: p.ScopeSealSHA, PrivilegesSHA: p.PrivilegesSHA, BackupABISHA: p.BackupABISHA, LocalProfileEvidenceSHA: token("7", 64), PreviousSlot: 0, NextSlot: 1, PreviousBackupEnabled: true}
	f.Current.Identity = first
	f.Current.Seen = hc.Observed{CID: token("8", 64), SpecSHA: token("9", 64), Process: "99/123/boot", ArtifactSHA: first.ArtifactSHA256}
	f.Current.Data.Path = rr.jobs + "/" + bj + "/snapshot/candidate"
	f.Current.Data.Dev = uint64(cdb.Dev)
	f.Current.Data.Ino = cdb.Ino
	sel := CarrySelection{Target: next, PoolID: p.ID, PoolSHA: anchor, Repository: p.Repository, SignerSHA: p.SignerSHA, PrivilegesSHA: p.PrivilegesSHA, BackupABISHA: p.BackupABISHA}
	store := CarryConfig{ObservePrior: func(_ context.Context, f CarryFacts) (CarryFacts, error) { return f, nil }, Daemon: peer, Resolve: func(_ context.Context, n tx.Identity) (CarrySelection, error) {
		if n != sel.Target {
			return CarrySelection{}, ErrUnavailable
		}
		return sel, nil
	}, Before: func(context.Context, CarrySelection, Pool) (CarryFacts, error) { return f, nil }}
	makeW := func() *CarryBoundary {
		w, _ := NewCarry(store)
		w.roots = rr
		w.poolRoot = filepath.Dir(poolDir)
		return w
	}
	w := makeW()
	defer w.Close()
	if _, e := os.Lstat(rr.res + "/" + next.ManifestSHA256); !os.IsNotExist(e) {
		t.Fatal("C must be unprovisioned initially")
	}
	original := sel.PrivilegesSHA
	sel.PrivilegesSHA = token("0", 64)
	if w.Preflight(ctx, next) == nil {
		t.Fatal("raised privileges")
	}
	sel.PrivilegesSHA = original
	f.PreviousArmed = true
	if w.Preflight(ctx, next) == nil {
		t.Fatal("cannot discard prior active backup if rebind unavailable")
	}
	f.PreviousArmed = false
	beforeNames, _ := os.ReadDir(poolDir + "/slot1")
	if e = w.Preview(ctx, next); e != nil {
		t.Fatal("read-only C preview", e)
	}
	afterNames, _ := os.ReadDir(poolDir + "/slot1")
	if len(beforeNames) != len(afterNames) {
		t.Fatal("preview changed claims")
	}
	if _, e := os.Lstat(rr.res + "/" + next.ManifestSHA256); !os.IsNotExist(e) {
		t.Fatal("preview created C reservation")
	}
	firstSel := sel
	firstSel.Target = first
	if e = boot.bootstrapPool(ctx, first, firstSel, filepath.Dir(poolDir)); e != nil {
		t.Fatal("first B physical match to slot 0", e)
	}
	bad := firstSel
	bad.PrivilegesSHA = token("9", 64)
	if boot.bootstrapPool(ctx, first, bad, filepath.Dir(poolDir)) == nil {
		t.Fatal("incompatible pool for first B")
	}
	if e = w.Preflight(ctx, next); e != nil {
		t.Fatal("B->C protected preflight", e)
	}
	if _, er := os.Lstat(poolDir + "/slot1/from-" + first.ManifestSHA256 + ".json"); !os.IsNotExist(er) {
		t.Fatal("preflight consumed successor selection")
	}
	// A valid preview can predate an irreversible mark that did not yet
	// append an owner. Simulate that state explicitly, without taking a
	// service offline or claiming the new target.
	w.Close()
	originalSelection := sel
	alt := sel
	alt.Target.ManifestSHA256 = token("e", 64)
	alt.Target.ArtifactSHA256 = token("f", 64)
	sel = alt
	if e := w.Preview(ctx, alt.Target); e != nil {
		t.Fatal("stale preview should be positive before the claim", e)
	}
	slot1 := poolDir + "/slot1"
	markName, markBytes := successorMark(originalSelection, f)
	if e := storedRoot(slot1, markName, markBytes); e != nil {
		t.Fatal("fixture partial private claim", e)
	}
	if tail, e := slotTail(slot1); e != nil || tail != (slotOwner{}) {
		t.Fatal("conflict must exist before any next-slot owner", tail, e)
	}
	if e := w.Preflight(ctx, alt.Target); e == nil {
		t.Fatal("actual click accepted a conflicting immutable successor")
	}
	if w.slotLock != nil || w.pending.Target.Valid() {
		t.Fatal("conflicting click retained lock/target")
	}
	if _, e := os.Lstat(rr.res + "/" + alt.Target.ManifestSHA256); !os.IsNotExist(e) {
		t.Fatal("conflicting click created reservation")
	}
	if e := w.Preview(ctx, alt.Target); e == nil {
		t.Fatal("preview accepted conflicting successor")
	}
	if b, e := readFixed(slot1, markName, 4096); e != nil || string(b) != string(markBytes) {
		t.Fatal("existing mark changed")
	}
	sel = originalSelection
	if e := w.Preflight(ctx, next); e != nil {
		t.Fatal("exact existing successor should resume", e)
	}
	t.Log("stale preview, conflict under held lock, no target reservation, exact existing mark: PASS")
	cx := hc.RuntimeIntent{Job: cj, Next: next, Old: f.Current}
	cx.Artifact.Transaction = cj
	cx.Artifact.SHA256 = next.ArtifactSHA256
	cap, e := w.PreparePrivate(ctx, cx)
	if e != nil || cap.StageDev != p.Slots[1].Dev || cap.StageDev == bCaps.StageDev {
		t.Fatal("B->C without manual allocation", e)
	}
	w.Close()
	w = makeW()
	defer w.Close()
	if again, e := w.PreparePrivate(ctx, cx); e != nil || again != cap {
		t.Fatal("same job resume", e)
	}
	tail, te := slotTail(poolDir + "/slot1")
	if te != nil || tail.Job != cj || tail.Manifest != next.ManifestSHA256 {
		t.Fatal("claimed slot history")
	}
	if eligibleTail(CarryFacts{Current: f.Current}, tail) {
		t.Fatal("unreleased slot treated as unused")
	}
	if _, e := os.Stat(rr.res + "/" + next.ManifestSHA256 + "/provision.json"); e != nil {
		t.Fatal("automatic C provision")
	}
	t.Log("A->B bootstrap and B->C signed-identities fixture, two distinct physical devices, no per-C manual reservation/synthetic-transfer; no Telegram or production operations")
}
