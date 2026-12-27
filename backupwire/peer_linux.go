//go:build linux

package backupwire

import (
	"net"
	"syscall"
)

func credentials(c *net.UnixConn) (*syscall.Ucred, bool) {
	if c == nil {
		return nil, false
	}
	raw, e := c.SyscallConn()
	if e != nil {
		return nil, false
	}
	var u *syscall.Ucred
	var ce error
	if raw.Control(func(n uintptr) { u, ce = syscall.GetsockoptUcred(int(n), syscall.SOL_SOCKET, syscall.SO_PEERCRED) }) != nil || ce != nil || u == nil {
		return nil, false
	}
	return u, true
}
func RootPeer(c *net.UnixConn) bool { u, ok := credentials(c); return ok && u.Uid == 0 && u.Gid == 0 }
func ExactServicePeer(c *net.UnixConn, pid int, uid, gid uint32) bool {
	u, ok := credentials(c)
	return ok && pid > 1 && u.Uid == uid && u.Gid == gid && int(u.Pid) == pid
}
