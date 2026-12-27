//go:build linux

package hostclient

import (
	ae "telecloud/updater/authevidence"
	"testing"
)

func TestAuthSourceNeverSubstitutesSameDeviceDBOrSidecar(t *testing.T) {
	b := RuntimeBinding{Data: DirPin{Path: "/isolated/data", Dev: 9, Ino: 20}, DB: FileID{9, 22}}
	v := DBFiles{b.DB, {9, 30}, {9, 31}, {}}
	a := ae.Source{Dir: b.Data.Path, Name: "database.db", Directory: ae.FileID{Dev: 9, Ino: 20}}
	for i, f := range v {
		a.Files[i] = ae.FileID{Dev: f.Dev, Ino: f.Ino}
	}
	if !sameAuthSource(a, b, v, false) {
		t.Fatal("legitimate mount snapshot denied")
	}
	for i := 0; i < 4; i++ {
		q := a
		q.Files[i].Ino++
		if sameAuthSource(q, b, v, false) {
			t.Fatal("substitution permitted", i)
		}
	}
	if sameAuthSource(a, b, v, true) {
		t.Fatal("stopped/active confusion")
	}
	b.DB.Ino++
	if sameAuthSource(a, b, v, false) {
		t.Fatal("unapproved main inode")
	}
}
