//go:build linux

package writers

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"golang.org/x/sys/unix"
	"io"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

const Dir = "/app/control"
const Socket = Dir + "/writers.sock"
const StatePath = Dir + "/writers-state.json"

func validateDir() error {
	if os.Geteuid() != 65532 || os.Getegid() != 65532 {
		return errors.New("writer_uid_invalid")
	}
	for p := Dir; ; p = filepath.Dir(p) {
		s, e := os.Lstat(p)
		if e != nil || !s.IsDir() || s.Mode()&os.ModeSymlink != 0 {
			return errors.New("writer_control_dir_invalid")
		}
		st, ok := s.Sys().(*syscall.Stat_t)
		if !ok || st.Uid != 0 {
			return errors.New("writer_control_owner_invalid")
		}
		if p == Dir {
			if st.Gid != 65532 || s.Mode().Perm() != 0770 {
				return errors.New("writer_control_dir_invalid")
			}
		} else if s.Mode().Perm()&0022 != 0 {
			return errors.New("writer_control_ancestor_invalid")
		}
		if filepath.Dir(p) == p {
			break
		}
	}
	return nil
}
func stateFrom(raw []byte) (marker, error) {
	var m marker
	if len(raw) > 128*1024 || json.Unmarshal(raw, &m) != nil || m.Protocol != 1 || m.Consumed == nil || len(m.Consumed) > 512 {
		return m, errors.New("writer_state_invalid")
	}
	b, e := json.Marshal(m)
	if e != nil || string(raw) != string(b) {
		return m, errors.New("writer_state_invalid")
	}
	seen := map[string]bool{}
	if m.Current != (identity{}) {
		if !validID(m.Current) {
			return m, errors.New("writer_current_invalid")
		}
		seen[m.Current.Job] = true
	}
	for _, x := range m.Consumed {
		if !validID(x) || seen[x.Job] {
			return m, errors.New("writer_history_invalid")
		}
		seen[x.Job] = true
	}
	return m, nil
}
func readState() (marker, error) {
	var m marker
	s, e := os.Lstat(StatePath)
	if e != nil || !s.Mode().IsRegular() || s.Size() > 128*1024 || (s.Mode().Perm() != 0600 && s.Mode().Perm() != 0660) {
		return m, errors.New("writer_state_missing_or_invalid")
	}
	st, ok := s.Sys().(*syscall.Stat_t)
	if !ok || st.Nlink != 1 || (st.Uid != 0 && st.Uid != 65532) || st.Gid != 65532 {
		return m, errors.New("writer_state_owner_invalid")
	}
	f, e := os.OpenFile(StatePath, os.O_RDONLY|unix.O_NOFOLLOW, 0)
	if e != nil {
		return m, e
	}
	defer f.Close()
	t, e := f.Stat()
	if e != nil || !os.SameFile(s, t) {
		return m, errors.New("writer_state_changed")
	}
	b, e := io.ReadAll(io.LimitReader(f, 128*1024+1))
	if e != nil {
		return m, e
	}
	return stateFrom(b)
}
func persist(expected, m marker) error {
	if e := validateDir(); e != nil {
		return e
	}
	raw, e := json.Marshal(m)
	if e != nil {
		return e
	}
	old, e := readState()
	oldRaw, _ := json.Marshal(old)
	expectedRaw, _ := json.Marshal(expected)
	if e != nil || string(oldRaw) != string(expectedRaw) {
		return errors.New("writer_state_prior_unverifiable")
	}
	f, e := os.CreateTemp(Dir, ".writers-state-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if _, e = f.Write(raw); e != nil {
		f.Close()
		return e
	}
	if e = f.Sync(); e != nil {
		f.Close()
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	if e = os.Rename(f.Name(), StatePath); e != nil {
		return e
	}
	d, e := os.Open(Dir)
	if e != nil {
		return e
	}
	defer d.Close()
	return d.Sync()
}

// InitFromEnv must be called before app opens storage or starts any background
// work. Missing or invalid durable state means fail closed, never recreate.
func InitFromEnv() error {
	v := os.Getenv("DRIVE_WRITER_CONTROL")
	if v == "" {
		return nil
	}
	if v != "1" {
		return errors.New("writer_control_flag_invalid")
	}
	if e := validateDir(); e != nil {
		return e
	}
	m, e := readState()
	if e != nil {
		return e
	}
	if _, e = os.Lstat(Socket); !os.IsNotExist(e) {
		return errors.New("writer_control_socket_exists")
	}
	current.mu.Lock()
	defer current.mu.Unlock()
	current.configured = true
	current.state = m
	current.persist = persist
	return nil
}
func rootPeer(c *net.UnixConn) bool {
	raw, e := c.SyscallConn()
	if e != nil {
		return false
	}
	var u *unix.Ucred
	var ce error
	if raw.Control(func(fd uintptr) { u, ce = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED) }) != nil || ce != nil || u == nil {
		return false
	}
	// A root host peer outside this PID namespace has pid=0 as seen by the kernel. PID is diagnostic, never an authentication principal here. Caller verification in the other direction still pins exact app PID and mount identity on the host.
	return u.Uid == 0 && u.Gid == 0 && u.Pid >= 0
}
func serve(c *net.UnixConn) {
	defer c.Close()
	if !rootPeer(c) {
		return
	}
	_ = c.SetDeadline(time.Now().Add(8 * time.Second))
	var n [4]byte
	if _, e := io.ReadFull(c, n[:]); e != nil {
		return
	}
	size := binary.BigEndian.Uint32(n[:])
	if size == 0 || size > 4096 {
		return
	}
	b := make([]byte, size)
	if _, e := io.ReadFull(c, b); e != nil {
		return
	}
	r, e := decode(b)
	if e != nil {
		return
	}
	resp := current.Handle(r)
	data, e := json.Marshal(resp)
	if e != nil || len(data) > 4096 {
		return
	}
	binary.BigEndian.PutUint32(n[:], uint32(len(data)))
	_, _ = c.Write(append(n[:], data...))
}
func StartControl(ctx context.Context) error {
	current.mu.Lock()
	enable := current.configured
	current.mu.Unlock()
	if !enable {
		return nil
	}
	if e := validateDir(); e != nil {
		return e
	}
	if _, e := os.Lstat(Socket); !os.IsNotExist(e) {
		return errors.New("writer_socket_exists")
	}
	l, e := net.ListenUnix("unix", &net.UnixAddr{Name: Socket, Net: "unix"})
	if e != nil {
		return e
	}
	l.SetUnlinkOnClose(false)
	ident, e := os.Lstat(Socket)
	if e != nil || ident.Mode()&os.ModeSocket == 0 {
		l.Close()
		return errors.New("writer_socket_identity")
	}
	if e = os.Chmod(Socket, 0660); e != nil {
		l.Close()
		return e
	}
	newInfo, e := os.Lstat(Socket)
	if e != nil || !os.SameFile(ident, newInfo) || newInfo.Mode().Perm() != 0660 {
		l.Close()
		return errors.New("writer_socket_mode")
	}
	go func() {
		<-ctx.Done()
		l.Close()
		if s, e := os.Lstat(Socket); e == nil && os.SameFile(ident, s) {
			_ = os.Remove(Socket)
		}
	}()
	go func() {
		workers := make(chan struct{}, 4)
		for {
			c, e := l.AcceptUnix()
			if e != nil {
				return
			}
			select {
			case workers <- struct{}{}:
				go func() { defer func() { <-workers }(); serve(c) }()
			default:
				c.Close()
			}
		}
	}()
	return nil
}
