//go:build linux

package bootstrapauth

import (
	"context"
	"golang.org/x/sys/unix"
	"net"
	"os"
	"syscall"
	"time"
)

func peer(c *net.UnixConn) (Peer, error) {
	var no Peer
	if c == nil {
		return no, ErrUnavailable
	}
	raw, e := c.SyscallConn()
	if e != nil {
		return no, ErrUnavailable
	}
	var u *unix.Ucred
	var op error
	e = raw.Control(func(fd uintptr) { u, op = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED) })
	if e != nil || op != nil || u == nil {
		return no, ErrUnavailable
	}
	return Peer{u.Pid, u.Uid, u.Gid}, nil
}
func socketPin() (os.FileInfo, error) {
	var result os.FileInfo
	for _, p := range []string{"/", "/run", "/run/drivecloud-bootstrap-auth", Socket} {
		f, e := os.Lstat(p)
		if e != nil {
			return nil, ErrUnavailable
		}
		u, ok := f.Sys().(*syscall.Stat_t)
		if !ok || u.Uid != 0 {
			return nil, ErrUnavailable
		}
		if p == Socket {
			if f.Mode()&os.ModeSocket == 0 || f.Mode().Perm() != 0660 || u.Gid != 65532 || u.Nlink != 1 {
				return nil, ErrUnavailable
			}
			result = f
		} else if !f.IsDir() || f.Mode().Perm()&0022 != 0 {
			return nil, ErrUnavailable
		}
	}
	return result, nil
}
func exchange(ctx context.Context, q request) (response, error) {
	var no response
	if ctx == nil || ctx.Err() != nil || !q.valid() {
		return no, ErrUnavailable
	}
	before, e := socketPin()
	if e != nil {
		return no, ErrUnavailable
	}
	cctx, end := context.WithTimeout(ctx, 15*time.Second)
	defer end()
	x, e := (&net.Dialer{}).DialContext(cctx, "unix", Socket)
	if e != nil {
		return no, ErrUnavailable
	}
	defer x.Close()
	c, ok := x.(*net.UnixConn)
	if !ok {
		return no, ErrUnavailable
	}
	p, e := peer(c)
	if e != nil || p.UID != 0 || p.GID != 0 {
		return no, ErrUnavailable
	}
	t, _ := cctx.Deadline()
	if c.SetDeadline(t) != nil {
		return no, ErrUnavailable
	}
	stop := context.AfterFunc(cctx, func() { c.Close() })
	defer stop()
	same := func() bool { a, e := socketPin(); return e == nil && os.SameFile(before, a) && cctx.Err() == nil }
	if !same() || writeMessage(c, q) != nil || c.CloseWrite() != nil {
		return no, ErrUnavailable
	}
	var r response
	if readMessage(c, &r) != nil || !same() {
		return no, ErrUnavailable
	}
	return r, nil
}
