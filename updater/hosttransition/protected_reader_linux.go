//go:build linux

package hosttransition

// Stage B read-only descriptor foundation, not wired into any executable.
// No operational authority is produced. The historical forward enrollment
// authenticator must be factored/reviewed separately before the gate can pass.
import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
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
	if p == nil || !p.stable() || p.pin.size > p.max || p.pin.size > 128<<10 {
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
func (p *protectedFile) matchFile(r fileRecord) bool {
	if p == nil || p.path != r.Path || p.pin.dev != r.Dev || p.pin.ino != r.Ino ||
		p.pin.mode != syscall.S_IFREG|r.Mode || p.pin.uid != r.Uid || p.pin.gid != r.Gid ||
		p.pin.size != r.Bytes || p.pin.nlink != 1 {
		return false
	}
	h, e := p.digest()
	return e == nil && h == r.SHA
}

// Fixed root protected files, only the exact allowed evidence/layout names.
// No user/caller-supplied path or credential. Never runs a protected binary.
type fileSpec struct {
	path string
	mode uint32
	max  int64
}

var fixedFiles = []fileSpec{
	{"/etc/drivecloud-updater/policy.json", 0400, 16384},
	{stockForwardProfilePath, 0400, 65536},
	{stockForwardRuntimePath, 0400, 65536},
	{reviewedPrivilegesPath, 0400, 65536},
	{reviewedABIPath, 0400, 65536},
	{oldReceiptPath, 0400, 65536},
	{completedReceiptPath, 0400, 65536},
	{restoreIntentPath, 0400, 65536},
	{"/var/lib/drivecloud-bootstrap-operator/forward-2.0.2-signed-input/envelope.json", 0400, 65536},
	{"/var/lib/drivecloud-bootstrap-operator/forward-2.0.2-signed-input/telecloud", 0400, maxOuter},
	{oldSignedRoot + "/envelope.json", 0400, 65536},
	{oldSignedRoot + "/telecloud", 0400, maxOuter},
	{newSignedRoot + "/envelope.json", 0400, 65536},
	{newSignedRoot + "/telecloud", 0400, maxOuter},
	{archivePath, 0500, maxHost},
	{"/usr/libexec/drivecloud-update-supervisor", 0500, maxHost},
	{"/etc/systemd/system/drivecloud-bootstrap-auth.socket", 0644, maxUnit},
	{"/etc/systemd/system/drivecloud-bootstrap-auth.service", 0644, maxUnit},
	{"/etc/systemd/system/drivecloud-update.service", 0644, maxUnit},
}

func exactFixedSpec(path string) (fileSpec, error) {
	for _, s := range fixedFiles {
		if s.path == path {
			return s, nil
		}
	}
	return fileSpec{}, errRefused
}
func openFixed(path string) (*protectedFile, error) {
	if os.Geteuid() != 0 || os.Getegid() != 0 || runtime.GOARCH != "arm64" {
		return nil, errRefused
	}
	s, e := exactFixedSpec(path)
	if e != nil {
		return nil, e
	}
	return openUnder("/", strings.TrimPrefix(s.path, "/"), owner{0, 0}, s.mode, s.max)
}
