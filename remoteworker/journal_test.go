package remoteworker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkerJournalRestartPreservesUncertainReceipt(t *testing.T) {
	dir, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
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
	dir, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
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
