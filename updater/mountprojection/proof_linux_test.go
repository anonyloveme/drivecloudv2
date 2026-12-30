//go:build linux

package mountprojection

import (
	"golang.org/x/sys/unix"
	"os"
	"strings"
	"testing"
)

const target = State + "/backup-v2/reserved/exact/volume"
const hr = "35 2 8:1 / / rw,relatime shared:1 - ext4 /dev/sda1 rw,discard,errors=remount-ro\n"
const sr = "2143 175 8:1 / / ro,nosuid,relatime shared:1272 master:1 - ext4 /dev/sda1 rw,discard,errors=remount-ro\n2400 2143 8:1 " + State + " " + State + " rw,nosuid,relatime shared:1430 master:1 - ext4 /dev/sda1 rw,discard,errors=remount-ro\n"
const leaf = " 7:0 / " + target + " rw,nosuid,nodev,noexec,relatime "
const ls = " - ext4 /proc/self/fd/11 rw\n"
const ha = hr + "265 35" + leaf + "shared:1262" + ls
const sa = sr + "266 2143" + leaf + "shared:1263 master:1262" + ls + "267 2400" + leaf + "shared:1264 master:1262" + ls

var hp = pair{point{265, 1792, 2}, point{35, 2049, 11237789}}
var sp = pair{point{267, 1792, 2}, point{2400, 2049, 11237789}}
var pp = Pin{1792, 2, 267}

func run(h, s string, hp, sp pair, pin Pin) (uint64, error) {
	a, e := parse([]byte(h))
	if e != nil {
		return 0, e
	}
	b, e := parse([]byte(s))
	if e != nil {
		return 0, e
	}
	return prove(a, b, target, hp, sp, pin)
}
func TestNativeShapeAndPin(t *testing.T) {
	for _, s := range []string{sa, sr + "267 2400" + leaf + "shared:1264 master:1262" + ls + "266 2143" + leaf + "shared:1263 master:1262" + ls} {
		if id, e := run(ha, s, hp, sp, pp); e != nil || id != 267 {
			t.Fatalf("stock shape: %d %v", id, e)
		}
	}
}
func TestRejectUnsupportedTopology(t *testing.T) {
	both := func(s, a, b string) string { return strings.ReplaceAll(s, a, b) }
	cases := map[string][2]string{
		"host duplicate":              {ha + "268 35" + leaf + "shared:1265" + ls, sa},
		"third projection":            {ha, sa + "268 2400" + leaf + "shared:1265 master:1262" + ls},
		"stack instead of projection": {ha, both(sa, "267 2400", "267 266")},
		"one parent":                  {ha, both(sa, "266 2143", "266 2400")},
		"wrong group":                 {ha, both(sa, "shared:1263 master:1262", "shared:1263 master:1261")},
		"peer not slave":              {ha, both(sa, "shared:1263 master:1262", "shared:1263")},
		"extra optional":              {ha, both(sa, "shared:1263 master:1262", "shared:1263 master:1262 unbindable")},
		"duplicate peer groups":       {ha, both(sa, "shared:1264", "shared:1263")},
		"unexpected filesystem":       {ha, both(sa, " - ext4 /proc", " - xfs /proc")},
		"source differs":              {ha, both(sa, "/proc/self/fd/11", "/proc/self/fd/12")},
		"not stock source":            {both(ha, "/proc/self/fd/11", "/var/tmp/x"), both(sa, "/proc/self/fd/11", "/var/tmp/x")},
		"super option differs":        {ha, both(sa, "/fd/11 rw", "/fd/11 rw,extra")},
		"writable hidden root":        {ha, both(sa, "/ / ro,", "/ / rw,")},
		"not state bind":              {ha, both(sa, "8:1 "+State+" ", "8:1 / ")},
		"unknown ancestor":            {ha, both(sa, "2400 2143", "2400 175")},
		"noexec missing":              {both(ha, ",noexec", ""), both(sa, ",noexec", "")},
		"descendant":                  {ha, sa + "300 267 7:1 / " + target + "/child rw shared:5 - ext4 /dev/test rw\n"},
		"nested host mount":           {ha + "300 265 8:1 / " + target + "/child rw shared:5 - ext4 /dev/test rw\n", sa},
		"malformed id":                {ha, both(sa, "267 2400", "0267 2400")},
		"host parent options changed": {both(ha, "rw,relatime", "rw,noexec,relatime"), sa},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if _, e := run(c[0], c[1], hp, sp, pp); e == nil {
				t.Fatal("accepted")
			}
		})
	}
	for name, v := range map[string]pair{"hidden leaf": {point{266, 1792, 2}, sp.parent}, "orig host id": {point{265, 1792, 2}, sp.parent}, "wrong parent": {sp.leaf, point{2143, 2049, 11237789}}, "wrong inode": {sp.leaf, point{2400, 2049, 3}}} {
		t.Run(name, func(t *testing.T) {
			if _, e := run(ha, sa, hp, v, pp); e == nil {
				t.Fatal("accepted mismatched descriptor pin")
			}
		})
	}
	if _, e := run(ha, sa, hp, sp, Pin{1792, 2, 266}); e == nil {
		t.Fatal("accepted stale receipt mount ID")
	}
}
func TestWholeDeviceInventory(t *testing.T) {
	h, _ := parse([]byte(ha))
	s, _ := parse([]byte(sa))
	a := map[string]Pin{target: pp}
	if p, e := aliases(h, s, 1792, a); e != nil || len(p) != 1 {
		t.Fatal("missing registered leaf")
	}
	for _, bad := range []string{"/unrelated", State + "/jobs/11111111111111111111111111111111/backup-stage", target + "/child"} {
		s[400] = row{id: 400, dev: 1792, at: bad}
		if _, e := aliases(h, s, 1792, a); e == nil {
			t.Fatal("accepted alias", bad)
		}
	}
}
func TestKernelPinFDInfo(t *testing.T) {
	// Read-only local smoke for the stock kernel descriptor reader: deliberately
	// uses no real operator state, mount or allocated pool.
	if os.Geteuid() != 0 {
		t.Skip("root-owned fixture not available")
	}
	d := t.TempDir()
	if os.Chmod(d, 0700) != nil {
		t.Fatal("chmod")
	}
	f, e := unix.Open(d, dirs, 0)
	if e != nil {
		t.Fatal(e)
	}
	defer unix.Close(f)
	a, e := dirpoint(f, false)
	if e != nil || a.m == 0 || a.i == 0 {
		t.Fatal(a, e)
	}
}
