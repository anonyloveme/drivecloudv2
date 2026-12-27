//go:build linux

package hostclient

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// CandidateControl transports only the two compiled internal protocols over
// the exact candidate's mounted socket. It is never exposed over HTTP. The
// irreversible stage promotion requires a distinct root-journal proof.
func (d *Docker) CandidateControl(ctx context.Context, p CandidatePin, prior Observed, op string, req []byte, verify func(context.Context) error) ([]byte, error) {
	if os.Geteuid() != 0 || verify == nil || len(req) < 2 || len(req) > 4096 || !json.Valid(req) || bytes.ContainsAny(req, "\r\n") || verify(ctx) != nil {
		return nil, ErrRuntime
	}
	base := "trial.sock"
	switch op {
	case "trial-status":
		if p.Plan.Private {
			return nil, ErrRuntime
		}
	case "stage-status", "stage-promote":
		if !p.Plan.Private {
			return nil, ErrRuntime
		}
		base = "stage.sock"
		var v struct {
			Command string `json:"command"`
		}
		if json.Unmarshal(req, &v) != nil || v.Command != strings.TrimPrefix(op, "stage-") {
			return nil, ErrRuntime
		}
	default:
		return nil, ErrRuntime
	}
	obs, e := d.ObserveCandidate(ctx, p)
	if e != nil || obs != prior {
		return nil, ErrRuntime
	}
	parts := strings.SplitN(obs.Process, "/", 3)
	if len(parts) != 3 {
		return nil, ErrRuntime
	}
	pid, e := strconv.Atoi(parts[0])
	if e != nil || pid < 2 {
		return nil, ErrRuntime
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
		return nil, e
	}
	stable := func() bool {
		ad, as, e := files()
		if e != nil || !os.SameFile(dir, ad) || !os.SameFile(s, as) {
			return false
		}
		z, e := d.ObserveCandidate(ctx, p)
		return e == nil && z == obs
	}
	limit := 45 * time.Second
	if op == "stage-promote" {
		limit = 190 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	var nd net.Dialer
	cc, e := nd.DialContext(ctx, "unix", path)
	if e != nil {
		return nil, ErrRuntime
	}
	defer cc.Close()
	c, ok := cc.(*net.UnixConn)
	if !ok {
		return nil, ErrRuntime
	}
	dl, _ := ctx.Deadline()
	if c.SetDeadline(dl) != nil {
		return nil, ErrRuntime
	}
	closeOnCancel := context.AfterFunc(ctx, func() { c.Close() })
	defer closeOnCancel()
	fd, e := c.SyscallConn()
	if e != nil {
		return nil, ErrRuntime
	}
	peer := false
	e = fd.Control(func(x uintptr) {
		u, e := syscall.GetsockoptUcred(int(x), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
		peer = e == nil && u != nil && u.Uid == 65532 && u.Gid == 65532 && int(u.Pid) == pid
	})
	if e != nil || !peer || !stable() || verify(ctx) != nil {
		return nil, ErrRuntime
	}
	msg := append(append([]byte(nil), req...), '\n')
	if n, e := c.Write(msg); e != nil || n != len(msg) {
		return nil, ErrRuntime
	}
	rd := bufio.NewReaderSize(c, 8193)
	reply, e := rd.ReadSlice('\n')
	if e != nil || len(reply) < 3 || len(reply) > 8193 || !stable() {
		return nil, ErrRuntime
	}
	reply = reply[:len(reply)-1]
	if !json.Valid(reply) {
		return nil, ErrRuntime
	}
	return append([]byte(nil), reply...), nil
}
