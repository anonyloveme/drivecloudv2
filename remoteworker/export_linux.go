//go:build linux

package remoteworker

import (
	"golang.org/x/sys/unix"
	"os"
	"syscall"
)

func uniqueRegular(fi os.FileInfo) bool {
	if fi == nil || !fi.Mode().IsRegular() {
		return false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && st.Nlink == 1
}
func openExport(r *os.Root, p string) (*os.File, error) {
	return r.OpenFile(p, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
}
