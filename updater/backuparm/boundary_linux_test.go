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

func fixtureID() tx.Identity {
	return tx.Identity{Version: "2.2.3", Sequence: 3, Commit: strings.Repeat("3", 40), ManifestSHA256: strings.Repeat("b", 64), ArtifactSHA256: strings.Repeat("a", 64), ArtifactBytes: 108, Schema: 1}
}
func TestExplicitReleaseClass(t *testing.T) {
	n := fixtureID()
	if _, e := New(Config{}); e == nil {
		t.Fatal("absent selector")
	}
	b, _ := New(Config{Select: func(context.Context, tx.Identity) (Selection, error) {
		return Selection{Standard: true, Target: n}, nil
	}})
	if b.Preflight(context.Background(), n) != nil {
		t.Fatal("standard preflight")
	}
	if caps, e := b.PreparePrivate(context.Background(), hc.RuntimeIntent{Next: n}); e != nil || caps.Enabled {
		t.Fatal("standard backup disabled")
	}
	b.cfg.Select = func(context.Context, tx.Identity) (Selection, error) { return Selection{Target: n}, nil }
	if b.Preflight(context.Background(), n) == nil {
		t.Fatal("missing B reservation")
	}
}
func TestNativeHeldPreflightVolume(t *testing.T) {
	base := os.Getenv("DC_TEST_BVOLUME")
	if base == "" {
		t.Skip("scoped native fixture only")
	}
	if os.Geteuid() != 0 || !strings.HasPrefix(base, "/run/drivecloud-bvol-") {
		t.Fatal("fixture")
	}
	a, _ := os.Readlink("/proc/self/ns/mnt")
	bns, _ := os.Readlink("/proc/1/ns/mnt")
	net, _ := os.Readlink("/proc/self/ns/net")
	hostnet, _ := os.Readlink("/proc/1/ns/net")
	if a == bns || net == hostnet {
		t.Fatal("isolation")
	}
	n := fixtureID()
	job := strings.Repeat("d", 32)
	other := strings.Repeat("e", 32)
	data := filepath.Join(base, "db")
	rr := roots{filepath.Join(base, "reserve"), filepath.Join(base, "jobs")}
	env := filepath.Join(rr.res, n.ManifestSHA256)
	vol := filepath.Join(env, "volume")
	os.MkdirAll(filepath.Join(rr.jobs, job), 0700)
	os.MkdirAll(filepath.Join(rr.jobs, other), 0700)
	var ns, ss, ds unix.Stat_t
	if unix.Stat("/proc/self/ns/mnt", &ns) != nil || unix.Stat(vol, &ss) != nil || unix.Stat(data, &ds) != nil {
		t.Fatal("fixture metadata")
	}
	raw, e := mi()
	if e != nil {
		t.Fatal(e)
	}
	mid, e := mountID(raw, vol)
	if e != nil {
		t.Fatal("bad fixture volume")
	}
	fd, e := unix.Open(vol, unix.O_DIRECTORY|unix.O_RDONLY, 0)
	if e != nil {
		t.Fatal(e)
	}
	total, _, _, e := fspace(fd)
	unix.Close(fd)
	if e != nil {
		t.Fatal(e)
	}
	now := time.Now().Unix()
	g := Provision{Version: 1, Purpose: "dedicated-release-B-staging", Target: n, DBPath: data, DBDev: uint64(ds.Dev), DBInode: ds.Ino, StageDev: uint64(ss.Dev), StageInode: ss.Ino, StageMountID: mid, NamespaceDev: uint64(ns.Dev), NamespaceInode: ns.Ino, CapacityBytes: total, DBMaxBytes: 2 << 20, WALReserveBytes: 66 << 20, ChunkBytes: 1 << 20, Issued: now - 1, Expires: now + 150}
	v, _ := json.Marshal(g)
	h := sha256.Sum256(v)
	s := Selection{Target: n, ProvisionSHA: hex.EncodeToString(h[:])}
	peer := daemonFixture(t, base, false)
	invisible := daemonFixture(t, base, true)
	makeB := func() *Boundary {
		b, _ := New(Config{Select: func(context.Context, tx.Identity) (Selection, error) { return s, nil }})
		b.cfg.Daemon = peer
		b.roots = rr
		return b
	}
	b := makeB()
	defer b.Close()
	c := context.Background()
	if b.Preflight(c, n) == nil {
		t.Fatal("missing root provision accepted")
	}
	if os.WriteFile(filepath.Join(env, "provision.json"), v, 0400) != nil || os.WriteFile(filepath.Join(env, "lease.lock"), nil, 0600) != nil {
		t.Fatal("fixture files")
	}
	b.cfg.Daemon = invisible
	if e = b.Preflight(c, n); e == nil {
		t.Fatal("a different private mount namespace cannot consume dynamic mounts")
	}
	b.cfg.Daemon = peer
	if e = b.Preflight(c, n); e != nil {
		t.Fatalf("valid preflight denied: %v", e)
	}
	b2 := makeB()
	if b2.Preflight(c, n) == nil {
		t.Fatal("parallel claim allowed")
	}
	b2.Close()
	x := hc.RuntimeIntent{Job: job, Next: n}
	x.Artifact.SHA256 = n.ArtifactSHA256
	x.Artifact.Transaction = job
	x.Old.Data.Path = data
	x.Old.Data.Dev = g.DBDev
	x.Old.Data.Ino = g.DBInode
	caps, e := b.PreparePrivate(c, x)
	if e != nil || !caps.Enabled || caps.StageDev != g.StageDev || caps.StageInode != g.StageInode || caps.StageMountID == mid || caps.VerifiedLoopbackTLS {
		t.Fatalf("no dedicated bind: %v", e)
	}
	if again, e := b.PreparePrivate(c, x); e != nil || again != caps {
		t.Fatal("repeat mismatched")
	}
	b.Close()
	b = makeB()
	defer b.Close()
	if again, e := b.PreparePrivate(c, x); e != nil || again != caps {
		t.Fatal("restart failed to recover exact bind")
	}
	y := x
	y.Job = other
	y.Artifact.Transaction = other
	if _, e := b.PreparePrivate(c, y); e == nil {
		t.Fatal("reservation reused by a different job")
	}
	yes, _ := claimRead(env)
	if yes != job {
		t.Fatal("ledger lost")
	}
	t.Log("missing preflight denies before downtime; detached held filesystem, separate reservation lock and same-job restart verified; no remote route/credentials")
}
