//go:build linux

package stageguard

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"golang.org/x/sys/unix"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

const ControlDir = "/app/control"
const ControlSocket = "/app/control/stage.sock"

// This fixed bind mount must be provisioned by root outside the app. The
// service UID can create only its socket in this directory. No symlink,
// root:65532 0770, no world access, no configurable endpoint.
func ValidatePlatformAndControlDir() error {
	if os.Geteuid() != 65532 || os.Getegid() != 65532 {
		return errors.New("stage_guard_service_uid_invalid")
	}
	st, e := os.Lstat(ControlDir)
	if e != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 || st.Mode().Perm() != 0770 {
		return errors.New("stage_guard_control_dir_invalid")
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok || sys.Uid != 0 || sys.Gid != 65532 {
		return errors.New("stage_guard_control_dir_invalid")
	}
	resolved, e := filepath.EvalSymlinks(ControlDir)
	if e != nil || resolved != ControlDir {
		return errors.New("stage_guard_control_dir_invalid")
	}
	for dir := filepath.Dir(ControlDir); ; {
		st, e = os.Lstat(dir)
		if e != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 || st.Mode().Perm()&0022 != 0 {
			return errors.New("stage_guard_control_ancestor_invalid")
		}
		v, ok := st.Sys().(*syscall.Stat_t)
		if !ok || v.Uid != 0 {
			return errors.New("stage_guard_control_ancestor_invalid")
		}
		p := filepath.Dir(dir)
		if p == dir {
			break
		}
		dir = p
	}
	if _, e = os.Lstat(ControlSocket); !os.IsNotExist(e) {
		return errors.New("stage_guard_socket_exists")
	}
	return nil
}
func rootPeer(c *net.UnixConn) bool {
	raw, e := c.SyscallConn()
	if e != nil {
		return false
	}
	var cred *unix.Ucred
	var ce error
	if raw.Control(func(fd uintptr) { cred, ce = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED) }) != nil || ce != nil || cred == nil {
		return false
	}
	// The host controller root PID is not visible inside the app PID namespace.
	// UID/GID authenticate the kernel peer; host pins the exact listener separately.
	return cred.Uid == 0 && cred.Gid == 0 && cred.Pid >= 0
}

type ControlServer struct {
	listener *net.UnixListener
	identity os.FileInfo
	wg       sync.WaitGroup
	closed   chan struct{}
	once     sync.Once
}

func StartControl(ctx context.Context, g *Gate) (*ControlServer, error) {
	if g == nil || ValidatePlatformAndControlDir() != nil {
		return nil, errors.New("stage_guard_control_preflight_failed")
	}
	l, e := net.ListenUnix("unix", &net.UnixAddr{Name: ControlSocket, Net: "unix"})
	if e != nil {
		return nil, errors.New("stage_guard_socket_open_failed")
	}
	l.SetUnlinkOnClose(false)
	identity, e := os.Lstat(ControlSocket)
	if e != nil || identity.Mode()&os.ModeSocket == 0 {
		l.Close()
		return nil, errors.New("stage_guard_socket_identity_failed")
	}
	s := &ControlServer{listener: l, identity: identity, closed: make(chan struct{})}
	if os.Chmod(ControlSocket, 0660) != nil {
		s.Close()
		return nil, errors.New("stage_guard_socket_mode_failed")
	}
	actual, e := os.Lstat(ControlSocket)
	if e != nil || !os.SameFile(identity, actual) || actual.Mode().Perm() != 0660 {
		s.Close()
		return nil, errors.New("stage_guard_socket_mode_failed")
	}
	workers := make(chan struct{}, 4)
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		for {
			c, e := l.AcceptUnix()
			if e != nil {
				return
			}
			if !rootPeer(c) {
				c.Close()
				continue
			}
			select {
			case workers <- struct{}{}:
				s.wg.Add(1)
				go func() { defer s.wg.Done(); defer func() { <-workers }(); s.serveConn(ctx, g, c) }()
			default:
				c.Close()
			}
		}
	}()
	go func() {
		select {
		case <-ctx.Done():
			s.Close()
		case <-s.closed:
		}
	}()
	return s, nil
}
func (s *ControlServer) serveConn(ctx context.Context, g *Gate, c *net.UnixConn) {
	defer c.Close()
	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	// One newline framed canonical JSON message, <=4096 bytes; no arbitrary
	// path, command, HTTP route or request identity supplied by untrusted peer.
	reader := bufio.NewReaderSize(c, 4097)
	raw, e := reader.ReadSlice('\n')
	if e != nil || len(raw) < 2 || len(raw) > 4097 {
		return
	}
	req, e := decodeRequest(raw[:len(raw)-1])
	if e != nil {
		return
	}
	out := g.HandlePrivate(ctx, req)
	data, e := json.Marshal(out)
	if e != nil || len(data) > 8192 {
		return
	}
	_ = c.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_, _ = io.WriteString(c, string(data)+"\n")
}
func (s *ControlServer) Close() {
	if s == nil {
		return
	}
	s.once.Do(func() {
		close(s.closed)
		_ = s.listener.Close()
		// Remove only own socket identity, not an unknown stale or substituted path.
		if st, e := os.Lstat(ControlSocket); e == nil && st.Mode()&os.ModeSocket != 0 && os.SameFile(st, s.identity) {
			_ = os.Remove(ControlSocket)
		}
	})
}
func (s *ControlServer) Wait(ctx context.Context) error {
	if s == nil {
		return nil
	}
	done := make(chan struct{})
	go func() { s.wg.Wait(); close(done) }()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return errors.New("stage_guard_control_shutdown_pending")
	}
}
