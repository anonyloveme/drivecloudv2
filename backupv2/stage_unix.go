//go:build !windows

package backupv2

import (
	"golang.org/x/sys/unix"
	"os"
	"path/filepath"
)

func holdRealDirectory(path string) (func(), error) {
	f, e := os.Open(path)
	if e != nil {
		return nil, ErrDisk
	}
	a, e := os.Lstat(path)
	b, be := f.Stat()
	if e != nil || be != nil || !a.IsDir() || a.Mode()&os.ModeSymlink != 0 || !os.SameFile(a, b) {
		_ = f.Close()
		return nil, ErrDisk
	}
	return func() { _ = f.Close() }, nil
}
func holdRealParent(path string) (func(), error) {
	// Only trust a service-owned parent with no group/other write permission.
	// Ancestors must be ordinary dirs; sticky system temp is allowed above
	// the service-owned parent. Same-UID/privileged local compromise out of scope.
	var stat unix.Stat_t
	if e := unix.Lstat(path, &stat); e != nil || stat.Uid != uint32(os.Geteuid()) || stat.Mode&0022 != 0 {
		return nil, ErrDisk
	}
	var rel []func()
	release := func() {
		for i := len(rel) - 1; i >= 0; i-- {
			rel[i]()
		}
	}
	for p := path; ; p = filepath.Dir(p) {
		f, e := holdRealDirectory(p)
		if e != nil {
			release()
			return nil, e
		}
		rel = append(rel, f)
		if filepath.Dir(p) == p {
			break
		}
	}
	return release, nil
}
func createPrivateDirectory(path string) error {
	if e := os.Mkdir(path, 0700); e != nil {
		return ErrDisk
	}
	i, e := os.Lstat(path)
	if e != nil || !i.IsDir() || i.Mode().Perm() != 0700 {
		_ = os.Remove(path)
		return ErrDisk
	}
	return nil
}

func verifyPrivateDirectory(path string) error {
	i, e := os.Lstat(path)
	if e != nil || !i.IsDir() || i.Mode().Perm() != 0700 {
		return ErrDisk
	}
	var stat unix.Stat_t
	if e = unix.Lstat(path, &stat); e != nil || stat.Uid != uint32(os.Geteuid()) {
		return ErrDisk
	}
	return nil
}
func isReparse(path string) bool {
	i, e := os.Lstat(path)
	return e != nil || i.Mode()&os.ModeSymlink != 0
}
func lockCatalog(f *os.File) error {
	if f == nil {
		return ErrDisk
	}
	return unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
}
func unlockCatalog(f *os.File) error {
	if f == nil {
		return ErrDisk
	}
	return unix.Flock(int(f.Fd()), unix.LOCK_UN)
}

func freeAvailable(path string) (uint64, error) {
	var st unix.Statfs_t
	if e := unix.Statfs(path, &st); e != nil || st.Bsize <= 0 {
		return 0, ErrDisk
	}
	return uint64(st.Bavail) * uint64(st.Bsize), nil
}

func singleLinkRegular(path string) bool {
	var st unix.Stat_t
	return unix.Lstat(path, &st) == nil && st.Nlink == 1 && st.Mode&unix.S_IFMT == unix.S_IFREG
}
