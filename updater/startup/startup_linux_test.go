//go:build linux

package startup

import (
	"context"
	"crypto/ed25519"
	"net"
	"os"
	"path/filepath"
	"strings"
	tx "telecloud/updater/transaction"
	"testing"
)

func TestActivationEnvelope(t *testing.T) {
	v := map[string]string{"LISTEN_PID": "4321", "LISTEN_FDS": "1", "LISTEN_FDNAMES": socketName}
	get := func(k string) string { return v[k] }
	if !activatedEnv(4321, get) {
		t.Fatal("correct envelope")
	}
	for k, x := range map[string]string{"LISTEN_PID": "4322", "LISTEN_FDS": "2", "LISTEN_FDNAMES": "dc-gate-control"} {
		old := v[k]
		v[k] = x
		if activatedEnv(4321, get) {
			t.Fatalf("accepted %s", k)
		}
		v[k] = old
	}
}

func TestProtectedFixtureStorage(t *testing.T) {
	// Run only in an explicitly selected isolated native QA directory on a
	// supported local disk. Never write fixed production paths in a test.
	base := os.Getenv("DC_STARTUP_QA_DIR")
	if base == "" {
		t.Skip("explicit root-owned native fixture directory required")
	}
	if os.Geteuid() != 0 || strings.Contains(base, "drivecloud-updater") || localStateDir(base, true) != nil {
		t.Fatal("unsafe fixture base")
	}
	path := filepath.Join(base, "claim")
	if e := writeNew(path, []byte("first"), 0400); e != nil {
		t.Fatal(e)
	}
	if e := writeNew(path, []byte("second"), 0400); e == nil {
		t.Fatal("overwrote claim")
	}
	raw, e := rootRead(path, 64, 0400)
	if e != nil || string(raw) != "first" {
		t.Fatal("claim changed")
	}
	link := filepath.Join(base, "alias")
	if e = os.Link(path, link); e != nil {
		t.Fatal(e)
	}
	if _, e = rootRead(path, 64, 0400); e == nil {
		t.Fatal("hardlink accepted")
	}
	if e = os.Remove(link); e != nil {
		t.Fatal(e)
	}
	sym := filepath.Join(base, "symlink")
	if e = os.Symlink(path, sym); e != nil {
		t.Fatal(e)
	}
	if _, e = rootRead(sym, 64, 0400); e == nil {
		t.Fatal("symlink accepted")
	}
	if e = os.Chmod(path, 0644); e != nil {
		t.Fatal(e)
	}
	if _, e = rootRead(path, 64, 0400); e == nil {
		t.Fatal("unexpected mode accepted")
	}
	if localStateDir(base, true) == nil {
		t.Fatal("existing state passed empty-dir bootstrap")
	}
}

func TestNativeUnixListenerIdentity(t *testing.T) {
	base := os.Getenv("DC_STARTUP_QA_DIR")
	if base == "" {
		t.Skip("explicit protected fixture base required")
	}
	if os.Geteuid() != 0 || strings.Contains(base, "drivecloud-updater") {
		t.Fatal("unsafe native test")
	}
	dir := filepath.Join(base, "socket-fixture")
	if e := os.Mkdir(dir, 0700); e != nil {
		t.Fatal(e)
	}
	defer os.Remove(dir)
	path := filepath.Join(dir, "qa.sock")
	ln, e := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if e != nil {
		t.Fatal(e)
	}
	defer ln.Close()
	if e = os.Chown(path, 0, 65532); e != nil {
		t.Fatal(e)
	}
	if e = os.Chmod(path, 0660); e != nil {
		t.Fatal(e)
	}
	f, e := ln.File()
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	if checkListeningFD(int(f.Fd()), path) != nil || checkSocketPath(path) != nil {
		t.Fatal("actual Unix listener refused")
	}
	if checkListeningFD(int(f.Fd()), path+".wrong") == nil {
		t.Fatal("wrong socket path accepted")
	}
	if e = os.Chmod(path, 0666); e != nil {
		t.Fatal(e)
	}
	if checkSocketPath(path) == nil {
		t.Fatal("world-accessible socket accepted")
	}
	tcp, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer tcp.Close()
	tf, e := tcp.(*net.TCPListener).File()
	if e != nil {
		t.Fatal(e)
	}
	defer tf.Close()
	if checkListeningFD(int(tf.Fd()), path) == nil {
		t.Fatal("TCP listener accepted")
	}
}

func TestNativeOneTimeSignedBootstrap(t *testing.T) {
	base := os.Getenv("DC_STARTUP_QA_DIR")
	if base == "" {
		t.Skip("explicit protected fixture base required")
	}
	if os.Geteuid() != 0 || strings.Contains(base, "drivecloud-updater") {
		t.Fatal("unsafe native test")
	}
	dir := filepath.Join(base, "enroll-fixture")
	if e := os.Mkdir(dir, 0700); e != nil {
		t.Fatal(e)
	}
	d := stateLayout{dir, filepath.Join(dir, "metadata"), filepath.Join(dir, "transactions"), filepath.Join(dir, "admission"), filepath.Join(dir, "claim"), filepath.Join(dir, "receipt")}
	for _, p := range []string{d.metadata, d.transactions, d.admission} {
		if e := os.Mkdir(p, 0700); e != nil {
			t.Fatal(e)
		}
	}
	p, m, key, now := signedFixture(t)
	defer clear(key)
	p.StateDir = d.metadata
	raw, sha := envelope(m, key)
	p.InstalledManifestSHA = sha
	fp := digest(key.Public().(ed25519.PublicKey))
	rec, e := recordFor(p, raw, fp, sha, now)
	if e != nil {
		t.Fatal(e)
	}
	calls := 0
	prove := func(_ context.Context, i tx.Identity) error {
		calls++
		if i != rec.Identity {
			return errStartup
		}
		return nil
	}
	if e = initialize(context.Background(), d, p, raw, strings.Repeat("0", 64), sha, prove); e == nil || calls != 0 || !notExist(d.claim) {
		t.Fatal("wrong fingerprint affected state")
	}
	if e = initialize(context.Background(), d, p, raw, fp, sha, prove); e != nil || calls != 2 {
		t.Fatal(e, calls)
	}
	store, st, e := openState(d, p, raw)
	if e != nil || st.Installed != rec.Identity || st.Highest != rec.Identity || st.Job != nil {
		t.Fatal(e, st)
	}
	if e = store.Close(); e != nil {
		t.Fatal(e)
	}
	if e = initialize(context.Background(), d, p, raw, fp, sha, prove); e == nil {
		t.Fatal("reinitialized trusted state")
	}
	// Missing ledger must fail startup and re-init. Only fixture contents are
	// removed to demonstrate that the external durable claim is never reset.
	if e = os.Remove(filepath.Join(d.metadata, "ledger.json")); e != nil {
		t.Fatal(e)
	}
	if store, _, e = openState(d, p, raw); e == nil {
		store.Close()
		t.Fatal("accepted missing signed ledger")
	}
	if initialize(context.Background(), d, p, raw, fp, sha, prove) == nil {
		t.Fatal("reinitialized after removal")
	}
	// Remove only known synthetic files and directories created by this test.
	for _, p := range []string{filepath.Join(d.transactions, "state-00000000000000000001.json"), filepath.Join(d.admission, "admission-rate.json"), d.claim, d.receipt, d.metadata, d.transactions, d.admission, dir} {
		if e = os.Remove(p); e != nil {
			t.Fatal(e)
		}
	}
}
