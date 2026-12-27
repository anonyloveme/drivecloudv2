//go:build linux

package hostclient

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const workerEndpoint = "/run/drive-worker/broker.sock"
const workerTokenFile = "/run/drive-worker/app.token"

var errWorkerWarming = errors.New("worker_capabilities_not_yet_ready")

// Use only the existing local socket activation ABI. SO_PEERCRED identifies
// the root systemd listener; independently verify the broker holds the same
// kernel listening socket, and its approved code/unit/spool generation.
func listenerInode(table []byte, path string) (uint64, error) {
	var out uint64
	if len(table) == 0 || len(table) > 4<<20 || len(path) == 0 {
		return 0, ErrRuntime
	}
	for _, line := range strings.Split(string(table), "\n") {
		f := strings.Fields(line)
		if len(f) == 0 || f[len(f)-1] != path {
			continue
		}
		if len(f) != 8 {
			return 0, ErrRuntime
		}
		// Connected/request sockets may also carry the filesystem name.
		if f[3] != "00010000" {
			continue
		}
		if out != 0 || f[4] != "0001" || f[5] != "01" {
			return 0, ErrRuntime
		}
		n, e := strconv.ParseUint(f[6], 10, 64)
		if e != nil || n == 0 {
			return 0, ErrRuntime
		}
		out = n
	}
	if out == 0 {
		return 0, ErrRuntime
	}
	return out, nil
}
func holdsListener(pid int, ino uint64) bool {
	if pid <= 0 || ino == 0 {
		return false
	}
	dir := filepath.Join("/proc", strconv.Itoa(pid), "fd")
	f, e := os.Open(dir)
	if e != nil {
		return false
	}
	names, e := f.Readdirnames(65537)
	f.Close()
	if e != nil && e != io.EOF || len(names) > 65536 {
		return false
	}
	want := "socket:[" + strconv.FormatUint(ino, 10) + "]"
	for _, n := range names {
		if _, e := strconv.Atoi(n); e != nil {
			return false
		}
		v, e := os.Readlink(filepath.Join(dir, n))
		if e == nil && v == want {
			return true
		}
	}
	return false
}

type readyIdentity struct {
	Socket   FileID
	Listener uint64
	Actors   workerActors
}

func checkReadyEndpoint() (os.FileInfo, error) {
	for p := filepath.Dir(workerEndpoint); ; p = filepath.Dir(p) {
		d, e := os.Lstat(p)
		if e != nil || !d.IsDir() || d.Sys().(*syscall.Stat_t).Uid != 0 || d.Mode().Perm()&0022 != 0 {
			return nil, ErrRuntime
		}
		if p == filepath.Dir(workerEndpoint) && (d.Mode().Perm() != 0750 || d.Sys().(*syscall.Stat_t).Gid != 65532) {
			return nil, ErrRuntime
		}
		if p == "/" {
			break
		}
	}
	s, e := os.Lstat(workerEndpoint)
	if e != nil || s.Mode().Type() != os.ModeSocket || s.Mode().Perm() != 0660 {
		return nil, ErrRuntime
	}
	u := s.Sys().(*syscall.Stat_t)
	if u.Uid != 0 || u.Gid != 65532 || u.Nlink != 1 {
		return nil, ErrRuntime
	}
	return s, nil
}
func (b *WorkerBarrier) readyIdentity(ctx context.Context) (readyIdentity, error) {
	var x readyIdentity
	if b == nil || b.Docker == nil || !b.Paths.valid() || ctx == nil || ctx.Err() != nil || b.Pins.Check(ctx) != nil {
		return x, ErrRuntime
	}
	a, e := captureWorkerActors(ctx, b.Paths)
	if e != nil || !a[0].Unit.active || a[0].Unit.PID < 2 {
		return x, ErrRuntime
	}
	st, e := checkReadyEndpoint()
	if e != nil {
		return x, e
	}
	table, e := boundedText("/proc/net/unix", 4<<20)
	if e != nil {
		return x, ErrRuntime
	}
	ino, e := listenerInode([]byte(table), workerEndpoint)
	if e != nil || !holdsListener(1, ino) || !holdsListener(a[0].Unit.PID, ino) {
		return x, ErrRuntime
	}
	u := st.Sys().(*syscall.Stat_t)
	return readyIdentity{FileID{Dev: uint64(u.Dev), Ino: u.Ino}, ino, a}, nil
}
func verifiedToken() ([]byte, error) {
	fd, e := syscall.Open(workerTokenFile, syscall.O_RDONLY|syscall.O_CLOEXEC|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if e != nil {
		return nil, ErrRuntime
	}
	f := os.NewFile(uintptr(fd), workerTokenFile)
	defer f.Close()
	s, e := f.Stat()
	if e != nil || !s.Mode().IsRegular() || s.Mode().Perm() != 0440 || s.Size() < 64 || s.Size() > 65 {
		return nil, ErrRuntime
	}
	u := s.Sys().(*syscall.Stat_t)
	if u.Uid != 0 || u.Gid != 65532 || u.Nlink != 1 {
		return nil, ErrRuntime
	}
	v, e := io.ReadAll(io.LimitReader(f, 66))
	again, se := os.Lstat(workerTokenFile)
	if e != nil || int64(len(v)) != s.Size() || se != nil || !os.SameFile(s, again) || again.Sys().(*syscall.Stat_t).Ctim != u.Ctim {
		clear(v)
		return nil, ErrRuntime
	}
	v = bytes.TrimSuffix(v, []byte{'\n'})
	if !hexID.Match(v) {
		clear(v)
		return nil, ErrRuntime
	}
	return v, nil
}
func capsJSON(b []byte) (bool, error) {
	if len(b) > 4096 || !workerUnambiguous(b) {
		return false, ErrRuntime
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(b, &m) != nil || len(m) != 8 || string(m["protocol"]) != "1" {
		return false, ErrRuntime
	}
	ready := true
	for _, key := range []string{"durable_admission", "media_info", "media_download", "torrent", "artifact_export", "torrent_upload", "owner_cookies"} {
		switch string(m[key]) {
		case "true":
		case "false":
			ready = false
		default:
			return false, ErrRuntime
		}
	}
	return ready, nil
}
func readCapsResponse(r io.Reader) (bool, error) {
	// No redirect, upgrade, cookie, compression, redirect-follow or web fallback.
	br := bufio.NewReader(io.LimitReader(r, 16385))
	res, e := http.ReadResponse(br, &http.Request{Method: "GET"})
	if e != nil {
		return false, ErrRuntime
	}
	defer res.Body.Close()
	if res.StatusCode != 200 || res.ProtoMajor != 1 || res.Header.Get("Content-Encoding") != "" || len(res.Header.Values("Location")) != 0 || len(res.Header.Values("Set-Cookie")) != 0 || res.ContentLength > 4096 {
		return false, ErrRuntime
	}
	tt := res.Header.Values("Content-Type")
	if len(tt) != 1 || strings.TrimSpace(strings.SplitN(strings.ToLower(tt[0]), ";", 2)[0]) != "application/json" {
		return false, ErrRuntime
	}
	body, e := io.ReadAll(io.LimitReader(res.Body, 4097))
	if e != nil {
		return false, ErrRuntime
	}
	return capsJSON(body)
}
func exchangeWorkerCaps(ctx context.Context, expected readyIdentity) (bool, error) {
	t, end := context.WithTimeout(ctx, 3*time.Second)
	defer end()
	raw, e := (&net.Dialer{}).DialContext(t, "unix", workerEndpoint)
	if e != nil {
		return false, ErrRuntime
	}
	defer raw.Close()
	u, ok := raw.(*net.UnixConn)
	if !ok {
		return false, ErrRuntime
	}
	deadline, _ := t.Deadline()
	if u.SetDeadline(deadline) != nil {
		return false, ErrRuntime
	}
	rc, e := u.SyscallConn()
	if e != nil {
		return false, ErrRuntime
	}
	peer := false
	e = rc.Control(func(fd uintptr) {
		c, ce := syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
		peer = ce == nil && c.Pid == 1 && c.Uid == 0 && c.Gid == 0
	})
	if e != nil || !peer {
		return false, ErrRuntime
	}
	st, e := checkReadyEndpoint()
	if e != nil {
		return false, ErrRuntime
	}
	s := st.Sys().(*syscall.Stat_t)
	if expected.Socket != (FileID{Dev: uint64(s.Dev), Ino: s.Ino}) {
		return false, ErrRuntime
	}
	token, e := verifiedToken()
	if e != nil {
		return false, ErrRuntime
	}
	defer clear(token)
	// Mirror the staged app's synthetic owner, never an account or a submitted job.
	owner := sha256.Sum256([]byte("drivecloud-staged-worker-readiness-v1"))
	packet := make([]byte, 0, 320)
	packet = append(packet, "GET /v1/capabilities HTTP/1.1\r\nHost: broker.invalid\r\nAuthorization: Bearer "...)
	packet = append(packet, token...)
	packet = append(packet, "\r\nX-Owner-Scope: "...)
	packet = hex.AppendEncode(packet, owner[:])
	packet = append(packet, "\r\nConnection: close\r\n\r\n"...)
	defer clear(packet)
	if n, e := u.Write(packet); e != nil || n != len(packet) {
		return false, ErrRuntime
	}
	return readCapsResponse(u)
}
func readyGate(s fenceRecord, j *WriterJob) bool {
	return !s.Closed && (j == nil || (j.valid() && s.Job == j.ID && s.Artifact == j.ArtifactSHA))
}
func (b *WorkerBarrier) readyOnce(ctx context.Context, j *WriterJob, needCaps bool) error {
	if ctx == nil || ctx.Err() != nil || os.Geteuid() != 0 {
		return ErrRuntime
	}
	return (workerFence{WorkerFenceDir, 0, true}).locked(ctx, false, func(s fenceRecord) error {
		if !readyGate(s, j) {
			return ErrRuntime
		}
		before, e := b.readyIdentity(ctx)
		if e != nil {
			return e
		}
		ready, e := exchangeWorkerCaps(ctx, before)
		if e != nil {
			return e
		}
		after, e := b.readyIdentity(ctx)
		if e != nil || before != after || ctx.Err() != nil {
			return ErrRuntime
		}
		if needCaps && !ready {
			return errWorkerWarming
		}
		return nil
	})
}

// Preflight verifies an open gate and an already-running, authenticated broker;
// no job census/no requirement that existing work is idle. Never starts a unit.
func (b *WorkerBarrier) Preflight(ctx context.Context) error { return b.readyOnce(ctx, nil, false) }
func (b *WorkerBarrier) waitCaps(ctx context.Context, j *WriterJob) error {
	if ctx == nil {
		return ErrRuntime
	}
	c, end := context.WithTimeout(ctx, 35*time.Second)
	defer end()
	for {
		e := b.readyOnce(c, j, true)
		if !errors.Is(e, errWorkerWarming) {
			return e
		}
		timer := time.NewTimer(time.Second)
		select {
		case <-timer.C:
		case <-c.Done():
			timer.Stop()
			return c.Err()
		}
	}
}

// ProveAvailable checks the active approved broker and all capabilities; use the
// transaction-bound variant between irreversible Release and private promote.
func (b *WorkerBarrier) ProveAvailable(ctx context.Context) error { return b.waitCaps(ctx, nil) }
func (b *WorkerBarrier) ProveReleasedAvailable(ctx context.Context, j WriterJob) error {
	if !j.valid() {
		return ErrRuntime
	}
	return b.waitCaps(ctx, &j)
}
