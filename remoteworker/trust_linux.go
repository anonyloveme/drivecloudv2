//go:build linux

package remoteworker

import (
	"golang.org/x/sys/unix"
	"net"
	"os"
	"path/filepath"
	"syscall"
)

func ownedUID(fi os.FileInfo, uid uint32) bool {
	if fi == nil {
		return false
	}
	s, ok := fi.Sys().(*syscall.Stat_t)
	return ok && s.Uid == uid
}
func trustedControlParents(dir string) bool {
	for {
		fi, e := os.Lstat(dir)
		if e != nil || !fi.IsDir() || fi.Mode().Perm()&0022 != 0 || !ownedUID(fi, 0) {
			return false
		}
		next := filepath.Dir(dir)
		if next == dir {
			return true
		}
		dir = next
	}
}
func trustedBrokerSocket(fi os.FileInfo) bool {
	return fi != nil && fi.Mode()&os.ModeSocket != 0 && fi.Mode().Perm()&0007 == 0 && ownedUID(fi, 0)
}
func trustedTokenFile(fi os.FileInfo, uid uint32) bool {
	return uniqueRegular(fi) && fi.Mode().Perm()&0027 == 0 && ownedUID(fi, uid)
}
func trustedExportRoot(dir string, fi os.FileInfo) bool {
	if fi == nil || !fi.IsDir() || fi.Mode().Perm()&0022 != 0 || !ownedUID(fi, 0) {
		return false
	}
	var st unix.Statfs_t
	return unix.Statfs(dir, &st) == nil && st.Flags&unix.ST_RDONLY != 0
}
func verifyBrokerPeer(c net.Conn, uid uint32) bool {
	uc, ok := c.(*net.UnixConn)
	if !ok {
		return false
	}
	raw, e := uc.SyscallConn()
	if e != nil {
		return false
	}
	var peer *unix.Ucred
	var pe error
	e = raw.Control(func(fd uintptr) { peer, pe = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED) })
	return e == nil && pe == nil && peer != nil && peer.Uid == uid
}

func openTrustedToken(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
}
