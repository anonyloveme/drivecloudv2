//go:build linux

package updater

import (
	"os"
	"path/filepath"
	"syscall"
)

func reparse(info os.FileInfo) bool { return info.Mode()&os.ModeSymlink != 0 }
func rootOwnedUnwritable(info os.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && st.Uid == 0 && info.Mode().Perm()&0022 == 0
}
func trustedPolicyPath(path string) bool {
	if plainPath(path, false) != nil {
		return false
	}
	st, e := os.Lstat(path)
	if e != nil || !rootOwnedUnwritable(st) {
		return false
	}
	for current := filepath.Dir(filepath.Clean(path)); ; {
		st, e = os.Lstat(current)
		if e != nil || !rootOwnedUnwritable(st) {
			return false
		}
		p := filepath.Dir(current)
		if p == current {
			return true
		}
		current = p
	}
}
func privateStateDir(info os.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && info.IsDir() && !reparse(info) && info.Mode().Perm()&0077 == 0 && int(st.Uid) == os.Geteuid()
}
func privateStateFile(info os.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && info.Mode().IsRegular() && !reparse(info) && info.Mode().Perm()&0077 == 0 && int(st.Uid) == os.Geteuid() && st.Nlink == 1
}

func trustedStateAncestors(path string) bool {
	for current := filepath.Dir(filepath.Clean(path)); ; {
		st, e := os.Lstat(current)
		if e != nil || !st.IsDir() {
			return false
		}
		sys, ok := st.Sys().(*syscall.Stat_t)
		if !ok || (sys.Uid != 0 && int(sys.Uid) != os.Geteuid()) {
			return false
		}
		if st.Mode().Perm()&0022 != 0 && !(sys.Uid == 0 && st.Mode()&os.ModeSticky != 0) {
			return false
		}
		parent := filepath.Dir(current)
		if parent == current {
			return true
		}
		current = parent
	}
}
