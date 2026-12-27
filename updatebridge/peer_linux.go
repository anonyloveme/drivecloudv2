//go:build linux

package updatebridge

import (
	"context"
	"golang.org/x/sys/unix"
	"net"
	"os"
	"syscall"
)

func peerUID(c *net.UnixConn) (uint32, error) {
	raw, e := c.SyscallConn()
	if e != nil {
		return 0, e
	}
	var cred *unix.Ucred
	var sockErr error
	e = raw.Control(func(fd uintptr) { cred, sockErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED) })
	if e != nil || sockErr != nil || cred == nil {
		return 0, ErrUnavailable
	}
	return cred.Uid, nil
}

// Server-side peer check for system-provisioned Unix listener.
func IsAppPeer(c *net.UnixConn, expected uint32) bool {
	if expected == 0 || c == nil {
		return false
	}
	id, e := peerUID(c)
	return e == nil && id == expected
}

// DialRoot has NO environment, HTTP or caller-URL fallback. Only root may own
// and write ancestors; the provisioned socket may grant group-connect rights.
func DialRoot(ctx context.Context) (net.Conn, error) {
	for _, p := range []string{"/", "/run", "/run/drivecloud-updater", Socket} {
		s, e := os.Lstat(p)
		if e != nil {
			return nil, ErrUnavailable
		}
		u, ok := s.Sys().(*syscall.Stat_t)
		if !ok || u.Uid != 0 {
			return nil, ErrUnavailable
		}
		if p == Socket {
			if s.Mode()&os.ModeSocket == 0 || s.Mode().Perm()&7 != 0 {
				return nil, ErrUnavailable
			}
		} else if !s.IsDir() || s.Mode().Perm()&022 != 0 {
			return nil, ErrUnavailable
		}
	}
	c, e := (&net.Dialer{}).DialContext(ctx, "unix", Socket)
	if e != nil {
		return nil, ErrUnavailable
	}
	u, ok := c.(*net.UnixConn)
	if !ok {
		c.Close()
		return nil, ErrUnavailable
	}
	id, e := peerUID(u)
	if e != nil || id != 0 {
		c.Close()
		return nil, ErrUnavailable
	}
	return c, nil
}
