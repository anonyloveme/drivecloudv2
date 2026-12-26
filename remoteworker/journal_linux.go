//go:build linux

package remoteworker

import (
	"golang.org/x/sys/unix"
	"os"
	"syscall"
)

func ledgerDirectory(fi os.FileInfo) bool {
	if fi == nil || !fi.IsDir() || fi.Mode().Perm() != 0700 || fi.Mode()&os.ModeSymlink != 0 {
		return false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && st.Uid == uint32(os.Geteuid())
}
func ledgerFile(fi os.FileInfo) bool {
	if !uniqueRegular(fi) || fi.Mode().Perm() != 0600 {
		return false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && st.Uid == uint32(os.Geteuid())
}
func lockJournal(f *os.File) error { return unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB) }
func openJournalRecord(r *os.Root, p string) (*os.File, error) {
	return r.OpenFile(p, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
}
func syncJournalDir(r *os.Root) error {
	d, e := r.Open(".")
	if e != nil {
		return e
	}
	defer d.Close()
	return d.Sync()
}

func openJournalLock(r *os.Root) (*os.File, error) {
	return r.OpenFile(".lock", os.O_RDWR|os.O_CREATE|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0600)
}
