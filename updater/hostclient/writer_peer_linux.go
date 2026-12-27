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

const writerWireTimeout = 7 * time.Second
const writerPostProofTimeout = 15 * time.Second

// Keep the public error text unchanged. Only the explicitly tagged QA
// provisioner extracts these private stage/duration values for diagnostics.
type writerCallFailure struct {
	stage   string
	elapsed time.Duration
}

func (e *writerCallFailure) Error() string { return errWriter.Error() }
func (e *writerCallFailure) Unwrap() error { return errWriter }
func writerFailure(stage string, start time.Time) error {
	return &writerCallFailure{stage, time.Since(start)}
}

// The authenticated frame is not an acknowledgement to our caller. Close its
// single-shot wire first, then freshly prove the exact same runtime and socket
// again under a distinct bounded host context. No dispatch path here, no retry.
// Keep the received-state deadline as strict as before; the slow final ELF
// checksum must not consume the already completed wire's timeout.
func finishWriterResponse(ctx, wire context.Context, state WriterState, closeWire func(), prove func(context.Context) error) (WriterState, error) {
	started := time.Now()
	if ctx == nil || wire == nil || closeWire == nil || prove == nil || ctx.Err() != nil || wire.Err() != nil {
		return WriterState{}, writerFailure("wire_deadline_after_frame", started)
	}
	closeWire()
	post, cancel := context.WithTimeout(ctx, writerPostProofTimeout)
	defer cancel()
	if post.Err() != nil || prove(post) != nil || post.Err() != nil || ctx.Err() != nil {
		return WriterState{}, writerFailure("post_identity_unverified", started)
	}
	return state, nil
}

// WriterCall is single-shot. On an uncertain write the caller must reconcile
// the durable job by status; it must never automatically repeat a release.
func (d *Docker) WriterCall(ctx context.Context, p OptionsPin, old Observed, kind string, j WriterJob) (WriterState, error) {
	started := time.Now()
	if ctx == nil || ctx.Err() != nil || os.Geteuid() != 0 || !writerOperation(kind, j) {
		return WriterState{}, writerFailure("input", started)
	}
	obs, e := d.Observe(ctx, p)
	if e != nil || obs != old {
		return WriterState{}, writerFailure("initial_observe", started)
	}
	observePeer := func(cctx context.Context) (writerEndpoint, error) {
		c, e := d.inspect(cctx, p.CID)
		if e != nil {
			return writerEndpoint{}, errWriter
		}
		return protectedWriterEndpoint(c, p, old)
	}
	ep, e := observePeer(ctx)
	if e != nil {
		return WriterState{}, writerFailure("initial_peer", started)
	}
	alive := func(cctx context.Context) bool {
		ep2, e := observePeer(cctx)
		return e == nil && ep2.pid == ep.pid && ep.path == ep2.path && os.SameFile(ep.ds, ep2.ds) && os.SameFile(ep.ss, ep2.ss)
	}
	// Same wire timeout, same pre-send full Observe and SO_PEERCRED checks.
	wireStarted := time.Now()
	wire, cancel := context.WithTimeout(ctx, writerWireTimeout)
	defer cancel()
	var dial net.Dialer
	conn, e := dial.DialContext(wire, "unix", ep.path)
	if e != nil {
		return WriterState{}, writerFailure("wire_dial", wireStarted)
	}
	defer conn.Close()
	deadline, _ := wire.Deadline()
	if conn.SetDeadline(deadline) != nil {
		return WriterState{}, writerFailure("wire_deadline", wireStarted)
	}
	stop := context.AfterFunc(wire, func() { _ = conn.Close() })
	defer stop()
	sock, ok := conn.(*net.UnixConn)
	if !ok {
		return WriterState{}, writerFailure("wire_socket", wireStarted)
	}
	fd, e := sock.SyscallConn()
	if e != nil {
		return WriterState{}, writerFailure("wire_fd", wireStarted)
	}
	good := false
	e = fd.Control(func(v uintptr) {
		cr, e := syscall.GetsockoptUcred(int(v), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
		good = e == nil && cr != nil && cr.Uid == appUID && cr.Gid == appUID && int(cr.Pid) == ep.pid
	})
	if e != nil || !good || !alive(wire) {
		return WriterState{}, writerFailure("wire_peer", wireStarted)
	}
	if obs, e = d.Observe(wire, p); e != nil || obs != old || wire.Err() != nil {
		return WriterState{}, writerFailure("wire_presend_observe", wireStarted)
	}
	state, e := writerExchange(sock, kind, j)
	if e != nil || wire.Err() != nil {
		return WriterState{}, writerFailure("wire_frame_unverified", wireStarted)
	}
	return finishWriterResponse(ctx, wire, state, func() {
		// This closes only the already-received single-shot exchange, not
		// application admission or the durable writer fence.
		stop()
		_ = conn.Close()
		cancel()
	}, func(post context.Context) error {
		if !alive(post) {
			return errWriter
		}
		seen, e := d.Observe(post, p)
		if e != nil || seen != old || !alive(post) {
			return errWriter
		}
		return nil
	})
}
