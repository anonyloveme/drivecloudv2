//go:build linux

// Package mountprojection recognizes only the stock ReadWritePaths propagation
// topology. It never mounts, repairs or selects a directory based on row order.
package mountprojection

import (
	"errors"
	"golang.org/x/sys/unix"
	"path/filepath"
	"strconv"
	"strings"
)

const State = "/var/lib/drivecloud-updater"

var hold = errors.New("backup mount projection unproved")

type point struct{ m, d, i uint64 }
type pair struct{ leaf, parent point }
type row struct {
	id, parent, dev, shared, master          uint64
	root, at, opts, fs, src, super, optional string
}
type table map[uint64]row
type Pin struct{ Dev, Ino, Mount uint64 }

func num(s string) (uint64, bool) {
	n, e := strconv.ParseUint(s, 10, 64)
	return n, e == nil && strconv.FormatUint(n, 10) == s
}
func parse(raw []byte) (table, error) {
	if len(raw) == 0 || len(raw) > 2<<20 {
		return nil, hold
	}
	t := table{}
	for _, line := range strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n") {
		a, b, ok := strings.Cut(line, " - ")
		l, r := strings.Fields(a), strings.Fields(b)
		if !ok || len(l) < 6 || len(r) != 3 {
			return nil, hold
		}
		id, v := num(l[0])
		parent, w := num(l[1])
		maj, min, ok := strings.Cut(l[2], ":")
		j, x := num(maj)
		n, y := num(min)
		if !v || !w || !ok || !x || !y || id == 0 || parent == 0 || j > 1<<32-1 || n > 1<<32-1 || t[id].id != 0 {
			return nil, hold
		}
		z := row{id: id, parent: parent, dev: unix.Mkdev(uint32(j), uint32(n)), root: l[3], at: l[4], opts: l[5], fs: r[0], src: r[1], super: r[2], optional: strings.Join(l[6:], " ")}
		for _, f := range l[6:] {
			k, val, _ := strings.Cut(f, ":")
			switch k {
			case "shared", "master":
				g, ok := num(val)
				if !ok || g == 0 {
					return nil, hold
				}
				if k == "shared" {
					if z.shared != 0 {
						return nil, hold
					}
					z.shared = g
				} else {
					if z.master != 0 {
						return nil, hold
					}
					z.master = g
				}
			}
		}
		t[id] = z
	}
	return t, nil
}
func (r row) flags(readonly bool) bool {
	m := map[string]bool{}
	for _, s := range strings.Split(r.opts, ",") {
		if s == "" || m[s] {
			return false
		}
		m[s] = true
	}
	return m["ro"] == readonly && m["rw"] != readonly
}
func (r row) group(slave bool) bool {
	s := "shared:" + strconv.FormatUint(r.shared, 10)
	if r.shared == 0 {
		return false
	}
	if slave {
		if r.master == 0 || r.master == r.shared {
			return false
		}
		s += " master:" + strconv.FormatUint(r.master, 10)
	}
	return r.optional == s
}
func source(s string) bool {
	if filepath.Clean(s) != s || strings.ContainsAny(s, "\\ \n\r\t") {
		return false
	}
	if strings.HasPrefix(s, "/dev/") {
		return true
	}
	rest, ok := strings.CutPrefix(s, "/proc/self/fd/")
	if !ok {
		return false
	}
	_, ok = num(rest)
	return ok
}
func (r row) leaf() bool {
	s := "," + r.opts + ","
	return r.root == "/" && (r.fs == "ext4" || r.fs == "xfs") && r.flags(false) && source(r.src) && strings.Contains(s, ",nosuid,") && strings.Contains(s, ",nodev,") && strings.Contains(s, ",noexec,") && !strings.Contains(s, ",exec,") && !strings.Contains(s, ",suid,") && !strings.Contains(s, ",dev,")
}
func phys(a, b row) bool {
	return a.dev == b.dev && a.fs == b.fs && a.src == b.src && a.super == b.super
}
func sameLeaf(a, b row) bool {
	return phys(a, b) && a.at == b.at && a.root == b.root && a.opts == b.opts
}
func expectedRows(t table, path string) (v []row) {
	for _, r := range t {
		if strings.HasPrefix(r.at, path+"/") {
			return nil
		}
		if r.at == path {
			v = append(v, r)
		}
	}
	return
}
func onlyAt(t table, p string, id uint64) bool {
	for _, r := range t {
		if r.at == p && r.id != id {
			return false
		}
	}
	return true
}

// prove uses held O_PATH leaf and parent descriptors from each process root.
// There is exactly one host mount, two direct children of distinct supervisor
// parents, and only the ReadWritePaths child is visible. No target stack.
func prove(host, svc table, p string, h, s pair, pin Pin) (uint64, error) {
	if !strings.HasPrefix(p, State+"/") || filepath.Clean(p) != p || pin.Dev == 0 || pin.Ino == 0 || h.leaf.d != pin.Dev || h.leaf.i != pin.Ino || s.leaf.d != pin.Dev || s.leaf.i != pin.Ino || h.parent.i == 0 || h.parent.i != s.parent.i || h.parent.d != s.parent.d || h.parent.d == h.leaf.d {
		return 0, hold
	}
	hh, ss := expectedRows(host, p), expectedRows(svc, p)
	if len(hh) != 1 || len(ss) != 2 {
		return 0, hold
	}
	a := hh[0]
	v, b := ss[0], ss[1]
	if b.id == s.leaf.m {
		v, b = b, v
	}
	if a.id != h.leaf.m || a.parent != h.parent.m || a.dev != pin.Dev || !a.leaf() || !a.group(false) || v.id != s.leaf.m || pin.Mount != 0 && v.id != pin.Mount || v.parent != s.parent.m || v.parent == b.parent || !v.group(true) || !b.group(true) || v.shared == b.shared || v.master != a.shared || b.master != a.shared || !sameLeaf(v, a) || !sameLeaf(b, a) {
		return 0, hold
	}
	hp, vp, bp := host[a.parent], svc[v.parent], svc[b.parent]
	if hp.dev != h.parent.d || hp.id == 0 || vp.id == 0 || bp.id == 0 || hp.root != "/" || hp.at != "/" || host[hp.parent].id != 0 || svc[bp.parent].id != 0 || hp.fs != "ext4" || !strings.HasPrefix(hp.src, "/dev/") || !source(hp.src) || hp.opts != "rw,relatime" || !hp.group(false) || bp.root != "/" || bp.at != "/" || bp.opts != "ro,nosuid,relatime" || vp.at != State || vp.root != State || vp.opts != "rw,nosuid,relatime" || vp.parent != bp.id || !phys(vp, hp) || !phys(bp, hp) || !vp.group(true) || !bp.group(true) || vp.master != hp.shared || bp.master != hp.shared || vp.shared == bp.shared || !onlyAt(host, "/", hp.id) || !onlyAt(svc, "/", bp.id) || !onlyAt(svc, State, vp.id) {
		return 0, hold
	}
	return v.id, nil
}

// aliases enforces the complete same-device set. Allowed paths come from
// immutable slot/reservation pins and a root-authored exact job claim.
func aliases(h, s table, dev uint64, allow map[string]Pin) ([]string, error) {
	paths := map[string]bool{}
	for _, t := range []table{h, s} {
		for _, r := range t {
			if r.dev == dev {
				v, ok := allow[r.at]
				if !ok || v.Dev != dev {
					return nil, hold
				}
				paths[r.at] = true
			}
		}
	}
	var out []string
	for p := range paths {
		out = append(out, p)
	}
	return out, nil
}
