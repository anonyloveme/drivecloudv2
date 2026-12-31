//go:build linux

package mountprojection

import (
	"bytes"
	"fmt"
	"golang.org/x/sys/unix"
	"io"
	"os"
	"path/filepath"
	"strings"
	tx "telecloud/updater/transaction"
)

const dirs = unix.O_PATH | unix.O_CLOEXEC | unix.O_DIRECTORY

func bounded(path string, max int64) ([]byte, error) {
	f, e := os.Open(path)
	if e != nil {
		return nil, hold
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, max+1))
	if e != nil || int64(len(b)) > max {
		return nil, hold
	}
	return b, nil
}

type view struct {
	pid, pidfd, root, ns int
	raw                  []byte
	tab                  table
}

func (v view) close()                  { unix.Close(v.ns); unix.Close(v.root); unix.Close(v.pidfd) }
func proc(pid int, name string) string { return fmt.Sprintf("/proc/%d/%s", pid, name) }
func viewOf(pid int) (v view, err error) {
	if pid < 1 {
		return v, hold
	}
	v = view{pid: pid, pidfd: -1, root: -1, ns: -1}
	defer func() {
		if err != nil {
			v.close()
		}
	}()
	var e error
	v.pidfd, e = unix.PidfdOpen(pid, 0)
	if e != nil {
		return v, hold
	}
	v.root, e = unix.Open(proc(pid, "root"), dirs, 0)
	if e != nil {
		return v, hold
	}
	v.ns, e = unix.Open(proc(pid, "ns/mnt"), unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if e != nil {
		return v, hold
	}
	v.raw, e = bounded(proc(pid, "mountinfo"), 2<<20)
	if e != nil {
		return v, hold
	}
	v.tab, e = parse(v.raw)
	return v, e
}
func (dir view) current() bool {
	var a, b unix.Stat_t
	raw, e := bounded(proc(dir.pid, "mountinfo"), 2<<20)
	if e != nil || !bytes.Equal(dir.raw, raw) || unix.PidfdSendSignal(dir.pidfd, 0, nil, 0) != nil {
		return false
	}
	for _, p := range []struct {
		f    int
		path string
	}{{dir.root, "root"}, {dir.ns, "ns/mnt"}} {
		if unix.Fstat(p.f, &a) != nil || unix.Stat(proc(dir.pid, p.path), &b) != nil || a.Dev != b.Dev || a.Ino != b.Ino {
			return false
		}
	}
	return true
}
func safeAt(fd int, p string, flags uint64) (int, error) {
	return unix.Openat2(fd, p, &unix.OpenHow{Flags: flags, Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_MAGICLINKS | unix.RESOLVE_NO_SYMLINKS})
}
func dirpoint(fd int, leaf bool) (point, error) {
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Ino == 0 || st.Mode&unix.S_IFMT != unix.S_IFDIR || st.Mode&07777 != 0700 {
		return point{}, hold
	}
	uid := uint32(0)
	if leaf {
		uid = 65532
	}
	if st.Uid != uid || st.Gid != uid {
		return point{}, hold
	}
	b, e := bounded(fmt.Sprintf("/proc/self/fdinfo/%d", fd), 4096)
	if e != nil {
		return point{}, hold
	}
	var id uint64
	for _, l := range strings.Split(string(b), "\n") {
		k, v, ok := strings.Cut(l, ":")
		if k != "mnt_id" || !ok {
			continue
		}
		n, ok := num(strings.TrimSpace(v))
		if !ok || n == 0 || id != 0 {
			return point{}, hold
		}
		id = n
	}
	if id == 0 {
		return point{}, hold
	}
	return point{id, uint64(st.Dev), st.Ino}, nil
}

type held struct {
	view view
	path string
	f, p int
	x    pair
}

func (h held) close() { unix.Close(h.f); unix.Close(h.p) }
func (v view) pin(path string) (h held, err error) {
	h = held{view: v, path: path, p: -1, f: -1}
	defer func() {
		if err != nil {
			h.close()
		}
	}()
	var e error
	h.p, e = safeAt(v.root, strings.TrimPrefix(filepath.Dir(path), "/"), dirs)
	if e != nil {
		return h, hold
	}
	h.f, e = safeAt(h.p, filepath.Base(path), dirs)
	if e != nil {
		return h, hold
	}
	h.x.parent, e = dirpoint(h.p, false)
	if e != nil {
		return h, hold
	}
	h.x.leaf, e = dirpoint(h.f, true)
	if e != nil {
		return h, hold
	}
	return h, nil
}
func (h held) current() bool {
	b, e := h.view.pin(h.path)
	if e != nil {
		return false
	}
	defer b.close()
	return h.x == b.x
}

type scope struct {
	nsDev, nsIno uint64
	pins         map[string]Pin
	required     []string
}

func sameFD(a, b int) bool {
	var x, y unix.Stat_t
	return unix.Fstat(a, &x) == nil && unix.Fstat(b, &y) == nil && x.Dev == y.Dev && x.Ino == y.Ino
}

// Duplicate accepts no caller-supplied allowlist. The protected stock capability
// determines every permitted path; the dockerd PID/generation is attested by caller.
func Duplicate(raw []byte, path string, supervisor, docker int, expected tx.Identity) (uint64, error) {
	if !FirstBTarget(expected) {
		return 0, hold
	}
	return reconcile(raw, path, supervisor, docker, func(root int, p string) (scope, error) { return stockScope(root, p, expected) })
}

// reconcile is the shared kernel for live mount reconciliation. Production
// always binds it to stockScope; no caller can choose a scope at runtime.
// A source-pinned private native test can exercise this exact function with
// isolated scratch pins, without minting a production capability.
func reconcile(raw []byte, path string, supervisor, docker int, readScope func(int, string) (scope, error)) (uint64, error) {
	return reconcileRetained(raw, path, supervisor, docker, func(h, d, v int, p string) (scope, error) { return readScope(h, p) })
}

func reconcileRetained(raw []byte, path string, supervisor, docker int, readScope func(int, int, int, string) (scope, error)) (uint64, error) {
	if !strings.HasPrefix(path, State+"/") || filepath.Clean(path) != path || docker < 2 || supervisor < 2 || docker == supervisor {
		return 0, hold
	}
	var count int
	for _, line := range strings.Split(string(raw), "\n") {
		a := strings.Fields(line)
		if len(a) > 4 && a[4] == path {
			count++
		}
	}
	if count != 2 {
		return 0, hold
	}
	h, e := viewOf(1)
	if e != nil {
		return 0, hold
	}
	defer h.close()
	d, e := viewOf(docker)
	if e != nil {
		return 0, hold
	}
	defer d.close()
	v, e := viewOf(supervisor)
	if e != nil {
		return 0, hold
	}
	defer v.close()
	if !bytes.Equal(raw, v.raw) || !bytes.Equal(h.raw, d.raw) || !sameFD(h.ns, d.ns) || !sameFD(h.root, d.root) || sameFD(h.ns, v.ns) {
		return 0, hold
	}
	o, e := readScope(h.root, d.root, v.root, path)
	if e != nil {
		return 0, hold
	}
	var z unix.Stat_t
	if unix.Fstat(v.ns, &z) != nil || uint64(z.Dev) != o.nsDev || z.Ino != o.nsIno {
		return 0, hold
	}
	target, ok := o.pins[path]
	if !ok {
		return 0, hold
	}
	paths, e := aliases(h.tab, v.tab, target.Dev, o.pins)
	if e != nil {
		return 0, hold
	}
	var id uint64
	seen := map[string]bool{}
	var open []held
	defer func() {
		for _, x := range open {
			x.close()
		}
	}()
	for _, p := range paths {
		seen[p] = true
		hh, e := h.pin(p)
		if e != nil {
			return 0, hold
		}
		open = append(open, hh)
		dd, e := d.pin(p)
		if e != nil {
			return 0, hold
		}
		open = append(open, dd)
		ss, e := v.pin(p)
		if e != nil {
			return 0, hold
		}
		open = append(open, ss)
		if hh.x != dd.x {
			return 0, hold
		}
		mid, e := prove(h.tab, v.tab, p, hh.x, ss.x, o.pins[p])
		if e != nil {
			return 0, hold
		}
		if p == path {
			id = mid
		}
	}
	for _, p := range o.required {
		if o.pins[p].Dev == target.Dev && !seen[p] {
			return 0, hold
		}
	}
	if id == 0 {
		return 0, hold
	}
	for _, x := range open {
		if !x.current() {
			return 0, hold
		}
	}
	again, e := readScope(h.root, d.root, v.root, path)
	if e != nil || !o.equal(again) || !h.current() || !d.current() || !v.current() {
		return 0, hold
	}
	return id, nil
}
func (a scope) equal(b scope) bool {
	if a.nsDev != b.nsDev || a.nsIno != b.nsIno || len(a.pins) != len(b.pins) || len(a.required) != len(b.required) {
		return false
	}
	for p, x := range a.pins {
		if b.pins[p] != x {
			return false
		}
	}
	for i, x := range a.required {
		if b.required[i] != x {
			return false
		}
	}
	return true
}
