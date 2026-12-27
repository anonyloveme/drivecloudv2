//go:build linux

package hostclient

import (
	"os"
	"path/filepath"
	"syscall"
)

func MatchPolicyDirectory(p string, dev, ino uint64) bool {
	if !filepath.IsAbs(p) || filepath.Clean(p) != p || dev == 0 || ino == 0 {
		return false
	}
	resolved, e := filepath.EvalSymlinks(p)
	if e != nil || resolved != p {
		return false
	}
	st, e := os.Lstat(p)
	if e != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 || st.Mode().Perm()&0022 != 0 {
		return false
	}
	t, ok := st.Sys().(*syscall.Stat_t)
	return ok && t.Uid == 0 && uint64(t.Dev) == dev && t.Ino == ino
}
