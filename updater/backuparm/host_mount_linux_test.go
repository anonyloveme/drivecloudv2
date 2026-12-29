//go:build linux

package backuparm

import (
	"golang.org/x/sys/unix"
	"testing"
)

func TestHostMountExactFlock(t *testing.T) {
	z := unix.Stat_t{Dev: unix.Mkdev(8, 1), Ino: 42}
	for _, tt := range []struct {
		raw  string
		want bool
	}{
		{"4: FLOCK ADVISORY WRITE 101 08:01:42 0 EOF\n", true},
		{"4: FLOCK ADVISORY WRITE 102 08:01:42 0 EOF\n", false},
		{"4: FLOCK ADVISORY READ 101 08:01:42 0 EOF\n", false},
		{"4: POSIX ADVISORY WRITE 101 08:01:42 0 EOF\n", false},
		{"4: FLOCK ADVISORY WRITE 101 08:02:42 0 EOF\n", false},
		{"4: FLOCK ADVISORY WRITE 101 08:01:43 0 EOF\n", false},
		{"4: -> FLOCK ADVISORY WRITE 101 08:01:42 0 EOF\n", false},
	} {
		if exactFlock([]byte(tt.raw), 101, z) != tt.want {
			t.Fatalf("unexpected lock decision: %q", tt.raw)
		}
	}
}
func TestHostMountNoNestedOrExisting(t *testing.T) {
	path := "/var/lib/drivecloud-updater/jobs/abc/backup-stage"
	for _, tt := range []struct {
		target string
		want   bool
	}{{path, false}, {path + "/nested", false}, {path + "-other", true}, {"/var/lib/drivecloud-updater/jobs", true}} {
		raw := []byte("90 20 8:1 / " + tt.target + " rw,nodev,nosuid,noexec - ext4 /dev/example rw\n")
		if exactNoMount(raw, path) != tt.want {
			t.Fatalf("unexpected mount decision %q", tt.target)
		}
	}
}
func TestHostMountSameDirectory(t *testing.T) {
	x := unix.Stat_t{Dev: 2, Ino: 3, Uid: 65532, Gid: 65532, Mode: unix.S_IFDIR | 0700}
	if !sameDir(x, x, 65532, 65532, 0700) {
		t.Fatal("same exact dir rejected")
	}
	for _, mut := range []func(*unix.Stat_t){func(z *unix.Stat_t) { z.Ino++ }, func(z *unix.Stat_t) { z.Dev++ }, func(z *unix.Stat_t) { z.Mode = unix.S_IFLNK | 0700 }, func(z *unix.Stat_t) { z.Mode = unix.S_IFDIR | 0770 }, func(z *unix.Stat_t) { z.Uid = 0 }} {
		z := x
		mut(&z)
		if sameDir(x, z, 65532, 65532, 0700) {
			t.Fatal("mutated identity accepted")
		}
	}
}
