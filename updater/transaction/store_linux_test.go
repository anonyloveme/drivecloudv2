//go:build linux

package transaction

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNativeImmutableJournal(t *testing.T) {
	// Under root, the harness must supply a private, root-owned canonical TMPDIR
	// whose ancestors are not world-writable. Unprivileged tests use their temp.
	dir := t.TempDir()
	if e := os.Chmod(dir, 0700); e != nil {
		t.Fatal(e)
	}
	uid := uint32(os.Geteuid())
	s, e := openStore(dir, uid)
	if e != nil {
		t.Fatalf("trusted synthetic root required: %v", e)
	}
	defer s.Close()
	if e := s.Initialize(id(1)); e != nil {
		t.Fatal(e)
	}
	second, e := openStore(dir, uid)
	if e != nil {
		t.Fatal(e)
	}
	defer second.Close()
	unlock, e := s.Lock()
	if e != nil {
		t.Fatal(e)
	}
	if _, e := second.Lock(); e != ErrBusy {
		t.Fatal("two process descriptions acquired same global lock", e)
	}
	base, e := s.Load()
	if e != nil {
		t.Fatal(e)
	}
	j := Job{ID: "1234567890abcdef0123456789abcdef", Old: id(1), Next: id(2), Phase: Accepted, UpdatedUnix: 3}
	n := base
	n.Job = &j
	n.Highest = j.Next
	n.Revision++
	if e = s.Save(n); e != nil {
		t.Fatal(e)
	}
	j.Phase = Preparing
	n.Revision++
	if e = s.Save(n); e != nil {
		t.Fatal(e)
	}
	if e = s.Save(n); e == nil {
		t.Fatal("duplicate revision accepted")
	}
	unlock()
	obs, e := second.Load()
	if e != nil || obs.Job.Phase != Preparing || CrashDisposition(obs) != "hold_pre_activation_reconcile" {
		t.Fatal(obs, e)
	}
	if e = second.Initialize(id(2)); e == nil {
		t.Fatal("cannot reset highwater")
	}
	// Truncated or replaced historical state cannot be ignored with a valid tip.
	early := filepath.Join(dir, name(1))
	if e = os.Chmod(early, 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(early, []byte("{}"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = second.Load(); e == nil {
		t.Fatal("accepted broken immutable history")
	}
}
func TestNativeSymlinkRecordRejected(t *testing.T) {
	dir := t.TempDir()
	if e := os.Chmod(dir, 0700); e != nil {
		t.Fatal(e)
	}
	s, e := openStore(dir, uint32(os.Geteuid()))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	if e = s.Initialize(id(1)); e != nil {
		t.Fatal(e)
	}
	if e = os.Symlink(name(1), filepath.Join(dir, name(2))); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Load(); e == nil {
		t.Fatal("read hostile symlink")
	}
}
