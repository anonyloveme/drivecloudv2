//go:build linux

package forwardanchor

// Source copy of reviewed Stage B v2b private descriptor reader; new stock prior proof bounded up to 1 MiB, no arbitrary public reader.
import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

type owner struct{ uid, gid uint32 }
type stamp struct {
	dev, ino       uint64
	mode, uid, gid uint32
	nlink          uint64
	size           int64
	mtime, ctime   syscall.Timespec
}

func statStamp(s *syscall.Stat_t) stamp {
	return stamp{uint64(s.Dev), s.Ino, s.Mode, s.Uid, s.Gid, uint64(s.Nlink), s.Size, s.Mtim, s.Ctim}
}
func fdStamp(fd int) (stamp, error) {
	var s syscall.Stat_t
	if e := syscall.Fstat(fd, &s); e != nil {
		return stamp{}, errRefused
	}
	return statStamp(&s), nil
}
func pathStamp(p string) (stamp, error) {
	var s syscall.Stat_t
	if e := syscall.Lstat(p, &s); e != nil {
		return stamp{}, errRefused
	}
	return statStamp(&s), nil
}
func regularPin(s stamp, o owner, mode uint32, max int64) bool {
	return s.dev != 0 && s.ino != 0 && s.mode == syscall.S_IFREG|mode && s.uid == o.uid && s.gid == o.gid &&
		s.nlink == 1 && s.size > 0 && s.size <= max
}
func secureDirectory(s stamp, o owner) bool {
	return s.dev != 0 && s.ino != 0 && s.mode&syscall.S_IFMT == syscall.S_IFDIR && s.uid == o.uid && s.gid == o.gid && s.mode&0022 == 0
}

// Linux UAPI O_PATH and procfs magic (same on amd64 and arm64). O_PATH
// obtains a reference without opening the underlying device/input stream.
// The proc-fd reopen below is restricted to a proven regular pinned inode.
const linuxOPath = 0x200000
const linuxProcSuperMagic = 0x9fa0

type heldDir struct {
	path string
	file *os.File
	pin  stamp
}
type protectedFile struct {
	path    string
	file    *os.File
	pin     stamp
	parents []heldDir
	max     int64
}

// Close only releases read descriptors.
func (p *protectedFile) Close() error {
	var es []error
	if p.file != nil {
		es = append(es, p.file.Close())
		p.file = nil
	}
	for i := len(p.parents) - 1; i >= 0; i-- {
		es = append(es, p.parents[i].file.Close())
	}
	p.parents = nil
	return errors.Join(es...)
}

// Checks descriptor/path identity again, including exact stable metadata and
// parent generations. Conservative refusal on unrelated root entry churn is
// preferable to assuming a path is still pinned. No symlink traversal.
func (p *protectedFile) parentsStable() bool {
	if p == nil || len(p.parents) == 0 {
		return false
	}
	for _, d := range p.parents {
		a, e := fdStamp(int(d.file.Fd()))
		b, f := pathStamp(d.path)
		if e != nil || f != nil || a != d.pin || b != d.pin {
			return false
		}
	}
	return true
}
func (p *protectedFile) stable() bool {
	if p == nil || p.file == nil || !p.parentsStable() {
		return false
	}
	a, e := fdStamp(int(p.file.Fd()))
	b, f := pathStamp(p.path)
	return e == nil && f == nil && a == p.pin && b == p.pin
}
func validRelative(rel string) bool {
	// fs.ValidPath rejects absolute, dot/dotdot components, empty components;
	// reject backslash/NUL as well. Root must have at least one file component.
	return rel != "." && fs.ValidPath(rel) && !strings.ContainsAny(rel, "\\\x00")
}

// dataFromRegularPathPin intentionally reopens only a known regular O_PATH
// descriptor through the verified local procfs fd directory. No later pathname
// data-open can race to a device/FIFO/symlink. The O_PATH fd stays held.
func dataFromRegularPathPin(probe int, want stamp) (int, error) {
	a, e := fdStamp(probe)
	if e != nil || a != want || a.mode&syscall.S_IFMT != syscall.S_IFREG || a.nlink != 1 || a.size <= 0 {
		return -1, errRefused
	}
	proc, e := syscall.Open("/proc/self/fd", syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if e != nil {
		return -1, errRefused
	}
	defer syscall.Close(proc)
	var fs syscall.Statfs_t
	if syscall.Fstatfs(proc, &fs) != nil || fs.Type != linuxProcSuperMagic {
		return -1, errRefused
	}
	// Only the generated numeric fd under held genuine procfs directory;
	// deliberately follow its kernel link to the still-held O_PATH object.
	d, e := syscall.Openat(proc, strconv.Itoa(probe), syscall.O_RDONLY|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if e != nil {
		return -1, errRefused
	}
	z, e := fdStamp(d)
	again, f := fdStamp(probe)
	if e != nil || f != nil || z != want || again != want {
		_ = syscall.Close(d)
		return -1, errRefused
	}
	return d, nil
}

// openUnder is PRIVATE. Production calls it with '/' and exact fixed relative
// names/root owner. Pure tests use their own isolated temporary directory and
// expected uid/gid only; fixture access is not a production constructor.
func openUnder(root, rel string, o owner, mode uint32, max int64) (result *protectedFile, err error) {
	if !filepath.IsAbs(root) || filepath.Clean(root) != root || !validRelative(rel) || max < 1 || mode > 0777 {
		return nil, errRefused
	}
	const dirFlags = syscall.O_RDONLY | syscall.O_DIRECTORY | syscall.O_NOFOLLOW | syscall.O_CLOEXEC
	fd, e := syscall.Open(root, dirFlags, 0)
	if e != nil {
		return nil, errRefused
	}
	p := &protectedFile{path: filepath.Join(root, rel), max: max}
	defer func() {
		if err != nil {
			_ = p.Close()
		}
	}()
	f := os.NewFile(uintptr(fd), root)
	s, e := fdStamp(fd)
	q, qe := pathStamp(root)
	p.parents = append(p.parents, heldDir{root, f, s})
	if e != nil || qe != nil || q != s || !secureDirectory(s, o) {
		return nil, errRefused
	}
	parts := strings.Split(rel, "/")
	current := root
	for _, component := range parts[:len(parts)-1] {
		current = filepath.Join(current, component)
		n, e := syscall.Openat(int(p.parents[len(p.parents)-1].file.Fd()), component, dirFlags, 0)
		if e != nil {
			return nil, errRefused
		}
		f := os.NewFile(uintptr(n), current)
		a, e := fdStamp(n)
		q, qe := pathStamp(current)
		p.parents = append(p.parents, heldDir{current, f, a})
		if e != nil || qe != nil || a != q || !secureDirectory(a, o) {
			return nil, errRefused
		}
	}
	probe, e := syscall.Openat(int(p.parents[len(p.parents)-1].file.Fd()), parts[len(parts)-1], linuxOPath|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if e != nil {
		return nil, errRefused
	}
	defer syscall.Close(probe)
	p.pin, e = fdStamp(probe)
	actual, ae := pathStamp(p.path)
	if e != nil || ae != nil || actual != p.pin || !regularPin(p.pin, o, mode, max) || !p.parentsStable() {
		return nil, errRefused
	}
	n, e := dataFromRegularPathPin(probe, p.pin)
	if e != nil {
		return nil, errRefused
	}
	p.file = os.NewFile(uintptr(n), p.path)
	if !p.stable() {
		return nil, errRefused
	}
	return p, nil
}
func (p *protectedFile) readSmall() ([]byte, error) {
	if p == nil || !p.stable() || p.pin.size > p.max || p.pin.size > 1<<20 {
		return nil, errRefused
	}
	b, e := io.ReadAll(io.NewSectionReader(p.file, 0, p.pin.size))
	if e != nil || int64(len(b)) != p.pin.size || !p.stable() {
		return nil, errRefused
	}
	return b, nil
}
func (p *protectedFile) digest() (string, error) {
	if p == nil || !p.stable() || p.pin.size > p.max {
		return "", errRefused
	}
	h := sha256.New()
	n, e := io.Copy(h, io.NewSectionReader(p.file, 0, p.pin.size))
	if e != nil || n != p.pin.size || !p.stable() {
		return "", errRefused
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
