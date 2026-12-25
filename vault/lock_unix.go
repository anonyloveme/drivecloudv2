//go:build !windows

package vault

import (
	"golang.org/x/sys/unix"
	"os"
)

func lockFile(f *os.File) error   { return unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB) }
func unlockFile(f *os.File) error { return unix.Flock(int(f.Fd()), unix.LOCK_UN) }

func reparsePath(path string) (bool, error) {
	info, e := os.Lstat(path)
	if e != nil {
		return false, e
	}
	return info.Mode()&os.ModeSymlink != 0, nil
}
func privateDirectory(path string) error {
	var stat unix.Stat_t
	if e := unix.Stat(path, &stat); e != nil {
		return e
	}
	if stat.Uid != uint32(os.Geteuid()) {
		return ErrDisk
	}
	if e := os.Chmod(path, 0700); e != nil {
		return e
	}
	info, e := os.Stat(path)
	if e != nil || info.Mode().Perm() != 0700 {
		return ErrDisk
	}
	return nil
}
