package remoteworker

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func journalFixtureDir(t *testing.T, mode os.FileMode) string {
	t.Helper()
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(parent, "ledger")
	if err = os.Mkdir(dir, mode); err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(dir, mode); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestWorkerJournalRestartPreservesUncertainReceipt(t *testing.T) {
	dir := journalFixtureDir(t, 0700)
	j, old, e := OpenJournal(dir)
	if e != nil || len(old) != 0 {
		t.Fatal(e)
	}
	record := JournalRecord{Admission: fixtureID, Owner: fixtureOwner, Task: "rw_11111111-1111-1111-1111-111111111111", Kind: Torrent, Phase: "importing", Worker: fixtureID, Pending: 2, Receipts: []Receipt{{PathHash: strings.Repeat("a", 64), SHA256: digest([]byte("one")), Bytes: 3, FileID: 17}, {PathHash: strings.Repeat("b", 64), SHA256: digest([]byte("two")), Bytes: 3}}}
	if e = j.Save(record); e != nil {
		t.Fatal(e)
	}
	j.Close()
	reopened, old, e := OpenJournal(dir)
	if e != nil || len(old) != 1 || old[0].Committed() != 1 || old[0].Pending != 2 {
		t.Fatalf("receipt lost: %v %v", old, e)
	}
	if old[0].Resolved() {
		t.Fatal("ambiguous receipt considered terminal")
	}
	record.Phase = "done"
	if e = reopened.Save(record); e == nil {
		t.Fatal("partial receipt accepted as done")
	}
	reopened.Close()
	if e = os.WriteFile(filepath.Join(dir, fixtureID+".json"), []byte("{}"), 0600); e != nil {
		t.Fatal(e)
	}
	if j, _, e = OpenJournal(dir); e == nil {
		j.Close()
		t.Fatal("corrupt journal admitted")
	}
}

func TestWorkerJournalCapAtAdmission(t *testing.T) {
	dir := journalFixtureDir(t, 0700)
	j, _, e := OpenJournal(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer j.Close()
	j.count = maxJournalEntries
	r := JournalRecord{Admission: fixtureID, Owner: fixtureOwner, Task: "rw_11111111-1111-1111-1111-111111111111", Kind: Torrent, Phase: "reserved"}
	if e = j.Save(r); e == nil {
		t.Fatal("journal admission cap bypassed")
	}
}

func TestWorkerJournalRejectsNonPrivateDirectory(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the production strict Unix permission check is Linux-only")
	}
	dir := journalFixtureDir(t, 0755)
	if j, _, err := OpenJournal(dir); err == nil {
		j.Close()
		t.Fatal("non-private ledger directory admitted")
	}
	if _, err := os.Lstat(filepath.Join(dir, ".lock")); !os.IsNotExist(err) {
		t.Fatal("invalid ledger directory had startup side effects", err)
	}
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	j, old, err := OpenJournal(dir)
	if err != nil || len(old) != 0 {
		t.Fatal("valid explicitly private ledger rejected", err)
	}
	j.Close()
}
