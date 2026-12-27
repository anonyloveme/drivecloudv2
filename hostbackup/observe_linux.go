//go:build linux

package hostbackup

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

type kernel struct{}

func Open(db string) (*Bound, error) {
	if db == "" || os.Geteuid() == 0 {
		return nil, ErrDenied
	}
	a, e := filepath.Abs(db)
	if e != nil {
		return nil, ErrDenied
	}
	return open(a, kernel{})
}
func secureAncestors(path string, stage bool) bool {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return false
	}
	for p := path; ; p = filepath.Dir(p) {
		fi, e := os.Lstat(p)
		if e != nil || !fi.IsDir() || fi.Mode().Perm()&0022 != 0 {
			return false
		}
		st, ok := fi.Sys().(*syscall.Stat_t)
		if !ok {
			return false
		}
		if p == path && stage {
			if st.Uid != uint32(os.Geteuid()) || fi.Mode().Perm() != 0700 {
				return false
			}
		} else if st.Uid != 0 {
			return false
		}
		if p == "/" {
			return true
		}
	}
}
func fixedFile(dir, name string) ([]byte, error) {
	p := filepath.Join(dir, name)
	f, e := os.OpenFile(p, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if e != nil {
		return nil, ErrDenied
	}
	defer f.Close()
	i, e := f.Stat()
	if e != nil || !i.Mode().IsRegular() || i.Mode().Perm()&022 != 0 || i.Size() < 2 || i.Size() > 16384 {
		return nil, ErrDenied
	}
	st, ok := i.Sys().(*syscall.Stat_t)
	if !ok || st.Uid != 0 || st.Nlink != 1 {
		return nil, ErrDenied
	}
	b, e := io.ReadAll(io.LimitReader(f, 16385))
	if e != nil || len(b) > 16384 {
		return nil, ErrDenied
	}
	return b, nil
}
func (kernel) policy() ([]byte, []byte, error) { return readOperatorEvidenceDir(proofDir) }
func readOperatorEvidenceDir(dir string) ([]byte, []byte, error) {
	if !secureAncestors(dir, false) {
		return nil, nil, ErrDenied
	}
	var s syscall.Statfs_t
	if syscall.Statfs(dir, &s) != nil || s.Flags&1 == 0 {
		return nil, nil, ErrDenied
	}
	p, e := fixedFile(dir, "activation.json")
	if e != nil {
		return nil, nil, e
	}
	a, e := fixedFile(dir, "acceptance.json")
	return p, a, e
}
func (kernel) executable() (string, error) {
	f, e := os.Open("/proc/self/exe")
	if e != nil {
		return "", e
	}
	defer f.Close()
	h := sha256.New()
	_, e = io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil)), e
}
func cleanPath(s string) bool {
	return filepath.IsAbs(s) && filepath.Clean(s) == s && !strings.ContainsAny(s, " \t\n\\")
}
func blocks(n uint64, sz int64) (uint64, bool) {
	if sz <= 0 || n > ^uint64(0)/uint64(sz) {
		return 0, false
	}
	return n * uint64(sz), true
}
func mountID(raw []byte, path string) (uint64, bool) {
	var id uint64
	for _, l := range strings.Split(string(raw), "\n") {
		left, right, ok := strings.Cut(l, " - ")
		if !ok {
			continue
		}
		f, r := strings.Fields(left), strings.Fields(right)
		if len(f) < 6 || len(r) < 3 || f[4] != path {
			continue
		}
		if id != 0 || f[3] != "/" || (r[0] != "ext4" && r[0] != "xfs") {
			return 0, false
		}
		var e error
		id, e = strconv.ParseUint(f[0], 10, 64)
		if e != nil || id == 0 {
			return 0, false
		}
	}
	return id, id != 0
}
func (kernel) observe(db, stage string) (o observed, e error) {
	if !cleanPath(db) || !cleanPath(stage) || !secureAncestors(stage, true) {
		return o, ErrDenied
	}
	var d, sd, root, ns syscall.Stat_t
	var v, s syscall.Statfs_t
	if syscall.Lstat(db, &d) != nil || d.Mode&syscall.S_IFMT != syscall.S_IFREG || syscall.Stat(stage, &sd) != nil || syscall.Stat("/", &root) != nil || sd.Dev == root.Dev || sd.Dev == d.Dev || syscall.Stat("/proc/self/ns/mnt", &ns) != nil || syscall.Statfs(stage, &v) != nil || syscall.Statfs(db, &s) != nil || v.Flags&1 != 0 {
		return o, ErrDenied
	}
	data, e := os.ReadFile("/proc/self/mountinfo")
	if e != nil {
		return o, ErrDenied
	}
	id, ok := mountID(data, stage)
	if !ok {
		return o, ErrDenied
	}
	x, e := os.ReadFile("/proc/self/stat")
	if e != nil {
		return o, ErrDenied
	}
	i := strings.LastIndex(string(x), ") ")
	if i < 0 {
		return o, ErrDenied
	}
	fld := strings.Fields(string(x[i+2:]))
	if len(fld) < 20 {
		return o, ErrDenied
	}
	ticks, e := strconv.ParseUint(fld[19], 10, 64)
	if e != nil {
		return o, ErrDenied
	}
	boot, e := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if e != nil {
		return o, ErrDenied
	}
	c, ok := blocks(v.Blocks, int64(v.Bsize))
	if !ok {
		return o, ErrDenied
	}
	free, ok := blocks(v.Bavail, int64(v.Bsize))
	if !ok {
		return o, ErrDenied
	}
	src, ok := blocks(s.Bavail, int64(s.Bsize))
	if !ok {
		return o, ErrDenied
	}
	return observed{boot: strings.TrimSpace(string(boot)), ns: ns.Ino, ticks: ticks, srcDev: uint64(d.Dev), srcIno: d.Ino, stageDev: uint64(sd.Dev), stageMount: id, capacity: c, free: free, srcFree: src}, nil
}
