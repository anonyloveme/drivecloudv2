//go:build linux

package authevidence

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCaptureDBSidecarsAndReplacement(t *testing.T) {
	dir := t.TempDir()
	name := "database.db"
	db := filepath.Join(dir, name)
	owner := uint32(os.Geteuid())
	write := func(p string) {
		t.Helper()
		if os.WriteFile(p, []byte("fixture only"), 0600) != nil {
			t.Fatal("write fixture")
		}
	}
	read := func() Source {
		t.Helper()
		s, e := capture(dir, name, true, owner)
		if e != nil {
			t.Fatal("capture", e)
		}
		return s
	}
	write(db)
	a := read()
	if a.Files[1] != (FileID{}) || !a.Stopped {
		t.Fatal("missing sidecars")
	}
	write(db + "-wal")
	b := read()
	if b.Files[1] == (FileID{}) || a == b {
		t.Fatal("sidecar omitted")
	}
	// Replace and then restore the same inode, which a naive pre/post FileID-only
	// comparison would miss. The directory change stamp must differ.
	time.Sleep(2 * time.Millisecond)
	hold := db + ".hold"
	if os.Rename(db, hold) != nil {
		t.Fatal("fixture rename")
	}
	write(db)
	c := read()
	if c.Files[0] == b.Files[0] {
		t.Fatal("replacement accepted as same file")
	}
	if os.Remove(db) != nil || os.Rename(hold, db) != nil {
		t.Fatal("fixture restore")
	}
	d := read()
	if d.Files != b.Files || d.Directory != b.Directory || d.DirectoryStamp == b.DirectoryStamp {
		t.Fatal("rename-revert not detected")
	}
	if os.Remove(db+"-wal") != nil {
		t.Fatal("fixture remove WAL")
	}
	if _, e := capture(dir, name, true, owner); e != nil {
		t.Fatal(e)
	}
	alias := db + ".alias"
	if os.Link(db, alias) != nil {
		t.Fatal("fixture hardlink")
	}
	if _, e := capture(dir, name, true, owner); e == nil {
		t.Fatal("hardlinked DB accepted")
	}
	if os.Remove(alias) != nil {
		t.Fatal("fixture unlink alias")
	}
	if os.Symlink(db, db+"-wal") != nil {
		t.Fatal("fixture symlink")
	}
	if _, e := capture(dir, name, true, owner); e == nil {
		t.Fatal("symlink WAL accepted")
	}
	if os.Remove(db+"-wal") != nil {
		t.Fatal("fixture unlink symlink")
	}
	if os.Chmod(db, 0666) != nil {
		t.Fatal("fixture chmod")
	}
	if _, e := capture(dir, name, true, owner); e == nil {
		t.Fatal("world-writable DB accepted")
	}
}
