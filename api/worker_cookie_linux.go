//go:build linux

package api

import (
	"golang.org/x/sys/unix"
	"os"
	"syscall"
)

func cookieDirectorySafe(fi os.FileInfo, private bool) bool {
	if fi == nil || !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
		return false
	}
	stat, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Geteuid()) {
		return false
	}
	if private {
		return fi.Mode().Perm() == 0700
	}
	return fi.Mode().Perm()&0022 == 0
}
func cookieFileSafe(fi os.FileInfo) bool {
	if fi == nil || !fi.Mode().IsRegular() || fi.Mode().Perm() != 0600 {
		return false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && st.Uid == uint32(os.Geteuid()) && st.Nlink == 1
}
func openCookieFile(r *os.Root, name string) (*os.File, error) {
	return r.OpenFile(name, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
}
