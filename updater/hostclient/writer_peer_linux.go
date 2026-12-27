//go:build linux

package hostclient

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const appUID = 65532

type writerEndpoint struct {
	dir, path string
	ds, ss    os.FileInfo
	pid       int
}

func protectedWriterEndpoint(c dcInspect, p OptionsPin, old Observed) (writerEndpoint, error) {
	if !c.matches(p) || old.CID != p.CID || old.SpecSHA != p.SpecSHA || old.ArtifactSHA != p.ArtifactSHA {
		return writerEndpoint{}, errWriter
	}
	idx := strings.IndexByte(old.Process, '/')
	if idx < 1 {
		return writerEndpoint{}, errWriter
	}
	pid, e := strconv.Atoi(old.Process[:idx])
	if e != nil || pid < 2 || c.State.Pid != pid || !c.State.Running {
		return writerEndpoint{}, errWriter
	}
	var dir string
	for _, m := range c.Mounts {
		if m.Destination == "/app/control" {
			if dir != "" || !m.RW || m.Type != "bind" || m.Propagation != "rprivate" || m.Source == "/" || !filepath.IsAbs(m.Source) || m.Source != filepath.Clean(m.Source) {
				return writerEndpoint{}, errWriter
			}
			dir = m.Source
		}
	}
	if dir == "" || dir == p.Data || strings.HasPrefix(dir, p.Data+"/") || strings.HasPrefix(p.Data, dir+"/") {
		return writerEndpoint{}, errWriter
	}
	ds, e := os.Lstat(dir)
	if e != nil || !ds.IsDir() || ds.Mode().Perm() != 0770 {
		return writerEndpoint{}, errWriter
	}
	st, ok := ds.Sys().(*syscall.Stat_t)
	if !ok || st.Uid != 0 || st.Gid != appUID {
		return writerEndpoint{}, errWriter
	}
	for a := filepath.Dir(dir); ; a = filepath.Dir(a) {
		s, e := os.Lstat(a)
		if e != nil || !s.IsDir() || s.Mode().Perm()&0022 != 0 {
			return writerEndpoint{}, errWriter
		}
		t, ok := s.Sys().(*syscall.Stat_t)
		if !ok || t.Uid != 0 {
			return writerEndpoint{}, errWriter
		}
		if a == "/" {
			break
		}
	}
	path := filepath.Join(dir, "writers.sock")
	ss, e := os.Lstat(path)
	if e != nil || ss.Mode()&os.ModeSocket == 0 || ss.Mode().Perm() != 0660 {
		return writerEndpoint{}, errWriter
	}
	st, ok = ss.Sys().(*syscall.Stat_t)
	if !ok || st.Nlink != 1 || st.Uid != appUID || st.Gid != appUID {
		return writerEndpoint{}, errWriter
	}
	return writerEndpoint{dir, path, ds, ss, pid}, nil
}

// WriterCall is single-shot. On an uncertain write the caller must reconcile
// the durable job by status; it must never automatically repeat a release.
func (d *Docker) WriterCall(ctx context.Context, p OptionsPin, old Observed, kind string, j WriterJob) (WriterState, error) {
	if os.Geteuid() != 0 || !writerOperation(kind, j) {
		return WriterState{}, errWriter
	}
	obs, e := d.Observe(ctx, p)
	if e != nil || obs != old {
		return WriterState{}, errWriter
	}
	observePeer := func() (writerEndpoint, error) {
		c, e := d.inspect(ctx, p.CID)
		if e != nil {
			return writerEndpoint{}, errWriter
		}
		return protectedWriterEndpoint(c, p, old)
	}
	ep, e := observePeer()
	if e != nil {
		return WriterState{}, errWriter
	}
	alive := func() bool {
		ep2, e := observePeer()
		return e == nil && ep2.pid == ep.pid && ep.path == ep2.path && os.SameFile(ep.ds, ep2.ds) && os.SameFile(ep.ss, ep2.ss)
	}
	ctx, cancel := context.WithTimeout(ctx, 7*time.Second)
	defer cancel()
	var dial net.Dialer
	conn, e := dial.DialContext(ctx, "unix", ep.path)
	if e != nil {
		return WriterState{}, errWriter
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	if conn.SetDeadline(deadline) != nil {
		return WriterState{}, errWriter
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	sock, ok := conn.(*net.UnixConn)
	if !ok {
		return WriterState{}, errWriter
	}
	fd, e := sock.SyscallConn()
	if e != nil {
		return WriterState{}, errWriter
	}
	good := false
	e = fd.Control(func(v uintptr) {
		cr, e := syscall.GetsockoptUcred(int(v), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
		good = e == nil && cr != nil && cr.Uid == appUID && cr.Gid == appUID && int(cr.Pid) == ep.pid
	})
	if e != nil || !good || !alive() {
		return WriterState{}, errWriter
	}
	if obs, e = d.Observe(ctx, p); e != nil || obs != old {
		return WriterState{}, errWriter
	}
	state, e := writerExchange(sock, kind, j)
	if e != nil || !alive() {
		return WriterState{}, errWriter
	}
	obs, e = d.Observe(ctx, p)
	if e != nil || obs != old {
		return WriterState{}, errWriter
	}
	return state, nil
}
