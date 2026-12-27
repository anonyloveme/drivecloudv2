//go:build linux

package transaction

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNativeApplyReceiptJournalImmutable(t *testing.T) {
	dir := t.TempDir()
	if e := os.Chmod(dir, 0700); e != nil {
		t.Fatal(e)
	}
	store, e := openStore(dir, uint32(os.Geteuid()))
	if e != nil {
		t.Fatal(e)
	}
	defer store.Close()
	old, next := id(1), id(2)
	if e = store.Initialize(old); e != nil {
		t.Fatal(e)
	}
	unlock, e := store.Lock()
	if e != nil {
		t.Fatal(e)
	}
	defer unlock()
	s, e := store.Load()
	if e != nil {
		t.Fatal(e)
	}
	j := Job{ID: "1234567890abcdef0123456789abcdef", Old: old, Next: next, Phase: Accepted, UpdatedUnix: 100}
	route := RouteEvidence{"direct_tls_https_v1", "https://fixture.example", strings.Repeat("a", 64), 98, 120}
	j.ApplyReceipt, e = NewApplyReceipt(j, strings.Repeat("b", 64), strings.Repeat("c", 64), route)
	if e != nil {
		t.Fatal(e)
	}
	s.Revision++
	s.Job = &j
	s.Highest = next
	if e = store.Save(s); e != nil {
		t.Fatal(e)
	}
	raw, e := os.ReadFile(filepath.Join(dir, name(s.Revision)))
	if e != nil || !strings.Contains(string(raw), j.ApplyReceipt.ReceiptSHA) {
		t.Fatal("receipt not actually written")
	}
	s.Revision++
	j.Phase = Preparing
	j.UpdatedUnix = 900
	original := j.ApplyReceipt
	j.ApplyReceipt = nil
	if e = store.Save(s); e == nil {
		t.Fatal("receipt removal accepted")
	}
	j.ApplyReceipt = original
	if e = store.Save(s); e != nil {
		t.Fatal(e)
	}
	loaded, e := store.Load()
	if e != nil || loaded.Job == nil || !sameApplyReceipt(loaded.Job.ApplyReceipt, original) || !loaded.Job.ApplyReceipt.ValidFor(*loaded.Job) {
		t.Fatal("durable receipt invalid")
	}
}
