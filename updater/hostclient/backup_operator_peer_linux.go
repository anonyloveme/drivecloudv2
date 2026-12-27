//go:build linux

package hostclient

import (
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"telecloud/backupwire"
	"time"
)

// Private exact B-only transport, adapted from CandidateControl, but only for backupwire duplex.
func (d *Docker) withPrivateBackupPeer(ctx context.Context, p CandidatePin, prior Observed, verify func(context.Context) error, exchange func(io.ReadWriter, func() bool) error) error {
	if os.Geteuid() != 0 || !p.Plan.Private || verify == nil || exchange == nil || verify(ctx) != nil {
		return ErrRuntime
	}
	const base = "backup-operator.sock"
	obs, e := d.ObserveCandidate(ctx, p)
	if e != nil || obs != prior {
		return ErrRuntime
	}
	parts := strings.SplitN(obs.Process, "/", 3)
	if len(parts) != 3 {
		return ErrRuntime
	}
	pid, e := strconv.Atoi(parts[0])
	if e != nil || pid < 2 {
		return ErrRuntime
	}
	path := filepath.Join(p.Plan.Control, base)
	containerDir := filepath.Join(d.proc, strconv.Itoa(pid), "root/app/control")
	files := func() (os.FileInfo, os.FileInfo, error) {
		for a := filepath.Dir(p.Plan.Control); ; a = filepath.Dir(a) {
			s, e := os.Lstat(a)
			if e != nil || !s.IsDir() || s.Mode().Perm()&0022 != 0 || s.Sys().(*syscall.Stat_t).Uid != 0 {
				return nil, nil, ErrRuntime
			}
			if a == "/" {
				break
			}
		}
		dir, e := os.Lstat(p.Plan.Control)
		if e != nil || !dir.IsDir() || dir.Mode().Perm() != 0770 {
			return nil, nil, ErrRuntime
		}
		u := dir.Sys().(*syscall.Stat_t)
		if u.Uid != 0 || u.Gid != 65532 {
			return nil, nil, ErrRuntime
		}
		in, e := os.Stat(containerDir)
		if e != nil || !os.SameFile(dir, in) {
			return nil, nil, ErrRuntime
		}
		s, e := os.Lstat(path)
		if e != nil || s.Mode()&os.ModeSocket == 0 || (s.Mode().Perm() != 0660 && s.Mode().Perm() != 0600) {
			return nil, nil, ErrRuntime
		}
		u = s.Sys().(*syscall.Stat_t)
		if u.Uid != 65532 || u.Gid != 65532 || u.Nlink != 1 {
			return nil, nil, ErrRuntime
		}
		in, e = os.Lstat(filepath.Join(containerDir, base))
		if e != nil || !os.SameFile(s, in) {
			return nil, nil, ErrRuntime
		}
		return dir, s, nil
	}
	dir, s, e := files()
	if e != nil {
		return e
	}
	stable := func() bool {
		ad, as, e := files()
		if e != nil || !os.SameFile(dir, ad) || !os.SameFile(s, as) {
			return false
		}
		z, e := d.ObserveCandidate(ctx, p)
		return e == nil && z == obs
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Minute)
	defer cancel()
	var nd net.Dialer
	cc, e := nd.DialContext(ctx, "unix", path)
	if e != nil {
		return ErrRuntime
	}
	defer cc.Close()
	c, ok := cc.(*net.UnixConn)
	if !ok {
		return ErrRuntime
	}
	dl, _ := ctx.Deadline()
	if c.SetDeadline(dl) != nil {
		return ErrRuntime
	}
	closeOnCancel := context.AfterFunc(ctx, func() { c.Close() })
	defer closeOnCancel()
	if !backupwire.ExactServicePeer(c, pid, 65532, 65532) || !stable() || verify(ctx) != nil {
		return ErrRuntime
	}
	guard := func() bool { return ctx.Err() == nil && stable() && verify(ctx) == nil }
	if e := exchange(c, guard); e != nil || !guard() {
		return ErrRuntime
	}
	return nil
}
