//go:build linux

package hostbackup

import "testing"

func TestMountPin(t *testing.T) {
	for _, r := range []struct {
		in string
		ok bool
	}{{"12 2 8:1 / /stage rw,nodev - ext4 /dev/loop10 rw", true}, {"12 2 8:1 / /staged rw - ext4 x rw", false}, {"12 2 8:1 /sub /stage rw - ext4 x rw", false}, {"12 2 8:1 / /stage rw - tmpfs x rw", false}, {"12 2 8:1 / /stage rw - ext4 x rw\n13 2 8:1 / /stage rw - ext4 x rw", false}} {
		n, ok := mountID([]byte(r.in), "/stage")
		if ok != r.ok || ok && n != 12 {
			t.Fatalf("mount case %q", r.in)
		}
	}
}
