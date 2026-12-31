//go:build linux

package hosttransition

import (
	"os"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// procGuard pins genuine procfs, the actual supervisor and PID1 in the same
// PID/user/network namespaces (mount namespace may differ by stock systemd
// hardening). It is not an exclusion lock or permission token. No external
// caller path, PID or callback. Do not invoke on a test/production host here.
type procGuard struct {
	root         int
	rootIdentity unix.Stat_t
	selfPID      int
	pidfd        [2]int
	namespaces   []procNamespace
	rootViews    []procView
}
type procNamespace struct {
	path string
	fd   int
	pin  unix.Stat_t
}
type procView struct {
	path string
	fd   int
	pin  unix.Stat_t
}

func procFS(fd int, magic int64) bool {
	var s unix.Statfs_t
	return unix.Fstatfs(fd, &s) == nil && int64(s.Type) == magic
}
func sameObject(a, b unix.Stat_t) bool {
	return a.Dev == b.Dev && a.Ino == b.Ino && a.Mode&unix.S_IFMT == b.Mode&unix.S_IFMT
}
func (g *procGuard) close() {
	if g == nil {
		return
	}
	for _, x := range g.namespaces {
		_ = unix.Close(x.fd)
	}
	for _, x := range g.rootViews {
		_ = unix.Close(x.fd)
	}
	for _, fd := range g.pidfd {
		if fd >= 0 {
			_ = unix.Close(fd)
		}
	}
	if g.root >= 0 {
		_ = unix.Close(g.root)
	}
}
func alivePIDFD(fd int) bool {
	if fd < 0 {
		return false
	}
	q := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN | unix.POLLHUP | unix.POLLERR}}
	n, e := unix.Poll(q, 0)
	return e == nil && n == 0 && q[0].Revents == 0
}
func gself(g *procGuard) bool {
	buf := make([]byte, 64)
	n, e := unix.Readlinkat(g.root, "self", buf)
	return e == nil && n > 0 && n < len(buf) && string(buf[:n]) == strconv.Itoa(g.selfPID) && os.Getpid() == g.selfPID
}
func (g *procGuard) stable() bool {
	if g == nil || g.root < 0 || !procFS(g.root, unix.PROC_SUPER_MAGIC) || !gself(g) || !alivePIDFD(g.pidfd[0]) || !alivePIDFD(g.pidfd[1]) {
		return false
	}
	var a, b unix.Stat_t
	if unix.Fstat(g.root, &a) != nil || unix.Lstat("/proc", &b) != nil || !sameObject(a, g.rootIdentity) || !sameObject(b, g.rootIdentity) {
		return false
	}
	for _, x := range g.namespaces {
		if !procFS(x.fd, unix.NSFS_MAGIC) || unix.Fstat(x.fd, &a) != nil || unix.Fstatat(g.root, x.path, &b, 0) != nil || !sameObject(a, x.pin) || !sameObject(b, x.pin) {
			return false
		}
	}
	for _, x := range g.rootViews {
		if unix.Fstat(x.fd, &a) != nil || unix.Fstatat(g.root, x.path, &b, 0) != nil || !sameObject(a, x.pin) || !sameObject(b, x.pin) {
			return false
		}
	}
	// Require the actual protected process view and PID1 root to be same inode.
	if len(g.rootViews) != 2 || unix.Lstat("/", &a) != nil || !sameObject(g.rootViews[0].pin, a) || !sameObject(g.rootViews[1].pin, a) {
		return false
	}
	return true
}
func openProcGuard() (result *procGuard, err error) {
	if os.Geteuid() != 0 || os.Getegid() != 0 || os.Getpid() <= 1 {
		return nil, errRefused
	}
	g := &procGuard{root: -1, selfPID: os.Getpid(), pidfd: [2]int{-1, -1}}
	defer func() {
		if err != nil {
			g.close()
		}
	}()
	fd, e := unix.Open("/proc", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if e != nil {
		return nil, errRefused
	}
	g.root = fd
	if !procFS(fd, unix.PROC_SUPER_MAGIC) || unix.Fstat(fd, &g.rootIdentity) != nil || !gself(g) {
		return nil, errRefused
	}
	for i, pid := range []int{1, g.selfPID} {
		fd, e := unix.PidfdOpen(pid, 0)
		if e != nil {
			return nil, errRefused
		}
		g.pidfd[i] = fd
		if !alivePIDFD(fd) {
			return nil, errRefused
		}
	}
	// Namespace symlinks intentionally resolved only by exact local proc path,
	// validated as namespace fs and held across all later observations.
	for _, kind := range []string{"pid", "user", "net"} {
		start := len(g.namespaces)
		for _, p := range []string{"1/ns/" + kind, "self/ns/" + kind} {
			fd, e := unix.Openat(g.root, p, unix.O_RDONLY|unix.O_CLOEXEC, 0)
			if e != nil {
				return nil, errRefused
			}
			x := procNamespace{path: p, fd: fd}
			g.namespaces = append(g.namespaces, x)
			if !procFS(fd, unix.NSFS_MAGIC) || unix.Fstat(fd, &x.pin) != nil {
				return nil, errRefused
			}
			g.namespaces[len(g.namespaces)-1] = x
		}
		if !sameObject(g.namespaces[start].pin, g.namespaces[start+1].pin) {
			return nil, errRefused
		}
	}
	for _, p := range []string{"1/root", "self/root"} {
		fd, e := unix.Openat(g.root, p, unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		if e != nil {
			return nil, errRefused
		}
		x := procView{path: p, fd: fd}
		g.rootViews = append(g.rootViews, x)
		if unix.Fstat(fd, &x.pin) != nil {
			return nil, errRefused
		}
		g.rootViews[len(g.rootViews)-1] = x
	}
	// Same genuine PID1 metadata namespace and exact expected system-manager
	// process name. The listener inode and PID1 held FD are separately proved.
	b, e := readBoundedProc("/proc/1/comm", 128)
	if e != nil || strings.TrimSpace(string(b)) != "systemd" || !g.stable() {
		return nil, errRefused
	}
	return g, nil
}
