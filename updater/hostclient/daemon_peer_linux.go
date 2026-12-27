//go:build linux

package hostclient

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

type DaemonGeneration struct {
	PID                                        int
	StartTicks, ExecutableDev, ExecutableInode uint64
}
type daemonFile struct {
	Dev, Ino uint64
	Size     int64
	CTime    syscall.Timespec
	SHA      string
}

var cachedDaemon struct {
	sync.Mutex
	stat daemonFile
}

func approvedDaemonFile(sha string) (FileID, error) {
	if !hexID.MatchString(sha) {
		return FileID{}, ErrRuntime
	}
	const path = "/usr/bin/dockerd"
	for _, dir := range []string{"/", "/usr", "/usr/bin"} {
		f, e := os.Lstat(dir)
		if e != nil || !f.IsDir() || f.Sys().(*syscall.Stat_t).Uid != 0 || f.Mode().Perm()&0022 != 0 {
			return FileID{}, ErrRuntime
		}
	}
	fd, e := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC|syscall.O_NONBLOCK, 0)
	if e != nil {
		return FileID{}, ErrRuntime
	}
	f := os.NewFile(uintptr(fd), "docker-package")
	defer f.Close()
	z, e := f.Stat()
	if e != nil || !z.Mode().IsRegular() || z.Mode().Perm()&0022 != 0 || z.Size() < 1<<20 || z.Size() > 512<<20 {
		return FileID{}, ErrRuntime
	}
	s := z.Sys().(*syscall.Stat_t)
	if s.Uid != 0 || s.Gid != 0 || s.Nlink != 1 {
		return FileID{}, ErrRuntime
	}
	pin := daemonFile{uint64(s.Dev), s.Ino, z.Size(), s.Ctim, sha}
	cachedDaemon.Lock()
	defer cachedDaemon.Unlock()
	if cachedDaemon.stat != pin {
		h := sha256.New()
		n, e := io.Copy(h, io.LimitReader(f, z.Size()+1))
		if e != nil || n != z.Size() || hex.EncodeToString(h.Sum(nil)) != sha {
			return FileID{}, ErrRuntime
		}
	}
	a, e := os.Lstat(path)
	if e != nil || !os.SameFile(a, z) || a.Sys().(*syscall.Stat_t).Ctim != s.Ctim {
		return FileID{}, ErrRuntime
	}
	cachedDaemon.stat = pin
	return FileID{pin.Dev, pin.Ino}, nil
}
func daemonUnit(b string) (int, string, error) {
	vals := map[string]string{}
	for _, s := range strings.Split(strings.TrimSpace(b), "\n") {
		k, v, ok := strings.Cut(s, "=")
		if !ok {
			return 0, "", ErrRuntime
		}
		if _, old := vals[k]; old {
			return 0, "", ErrRuntime
		}
		vals[k] = v
	}
	pid, e := strconv.Atoi(vals["MainPID"])
	if e != nil || pid < 2 || vals["MainPID"] != strconv.Itoa(pid) || len(vals) != 7 || vals["Id"] != "docker.service" || vals["LoadState"] != "loaded" || vals["ActiveState"] != "active" || vals["SubState"] != "running" || vals["NeedDaemonReload"] != "no" || !jobRE.MatchString(vals["InvocationID"]) {
		return 0, "", ErrRuntime
	}
	return pid, vals["InvocationID"], nil
}
func daemonState(c context.Context, pin FileID) (DaemonGeneration, string, error) {
	var no DaemonGeneration
	t, end := context.WithTimeout(c, 4*time.Second)
	defer end()
	cmd := exec.CommandContext(t, "/usr/bin/systemctl", "show", "docker.service", "--property=Id,LoadState,ActiveState,SubState,NeedDaemonReload,MainPID,InvocationID")
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C", "LC_ALL=C", "SYSTEMD_PAGER="}
	var out bytes.Buffer
	cmd.Stdout = &capWrite{w: &out, remaining: 4096}
	cmd.Stderr = io.Discard
	if cmd.Run() != nil {
		return no, "", ErrRuntime
	}
	pid, inv, e := daemonUnit(out.String())
	if e != nil {
		return no, "", ErrRuntime
	}
	base := "/proc/" + strconv.Itoa(pid)
	cg, e := boundedText(filepath.Join(base, "cgroup"), 8192)
	if e != nil || !strings.Contains(cg, "/system.slice/docker.service\n") {
		return no, "", ErrRuntime
	}
	z, e := os.Stat(filepath.Join(base, "exe"))
	if e != nil {
		return no, "", ErrRuntime
	}
	s := z.Sys().(*syscall.Stat_t)
	if s.Uid != 0 || uint64(s.Dev) != pin.Dev || s.Ino != pin.Ino {
		return no, "", ErrRuntime
	}
	status, e := boundedText(filepath.Join(base, "status"), 16384)
	if e != nil || !strings.Contains(status, "\nUid:\t0\t0\t0\t0\n") {
		return no, "", ErrRuntime
	}
	stats, e := boundedText(filepath.Join(base, "stat"), 8192)
	at := strings.LastIndex(stats, ") ")
	if e != nil || at < 1 {
		return no, "", ErrRuntime
	}
	fields := strings.Fields(stats[at+2:])
	if len(fields) < 20 {
		return no, "", ErrRuntime
	}
	ticks, e := strconv.ParseUint(fields[19], 10, 64)
	if e != nil || ticks == 0 {
		return no, "", ErrRuntime
	}
	return DaemonGeneration{pid, ticks, pin.Dev, pin.Ino}, inv, nil
}
func daemonListener() (os.FileInfo, uint64, error) {
	const path = "/run/docker.sock"
	if !securedSocket(path) {
		return nil, 0, ErrRuntime
	}
	s, e := os.Lstat(path)
	if e != nil {
		return nil, 0, ErrRuntime
	}
	table, e := boundedText("/proc/net/unix", 4<<20)
	if e != nil {
		return nil, 0, ErrRuntime
	}
	ino, err := listenerInode([]byte(table), path)
	if err != nil {
		alias, e := os.Stat("/var/run/docker.sock")
		if e != nil || !os.SameFile(s, alias) {
			return nil, 0, ErrRuntime
		}
		ino, err = listenerInode([]byte(table), "/var/run/docker.sock")
	}
	if err != nil || ino == 0 {
		return nil, 0, ErrRuntime
	}
	return s, ino, nil
}

// Pin the daemon that handles the installed socket, not PID1 (which created its
// inherited listener) or a process having a similar display name.
func DockerDaemonPeer(c context.Context, trustedSHA string) (DaemonGeneration, error) {
	var no DaemonGeneration
	if c == nil || c.Err() != nil || os.Geteuid() != 0 {
		return no, ErrRuntime
	}
	file, e := approvedDaemonFile(trustedSHA)
	if e != nil {
		return no, e
	}
	gen, inv, e := daemonState(c, file)
	if e != nil {
		return no, e
	}
	s, ino, e := daemonListener()
	if e != nil || !holdsListener(gen.PID, ino) {
		return no, ErrRuntime
	}
	ctx, end := context.WithTimeout(c, 4*time.Second)
	defer end()
	conn, e := (&net.Dialer{}).DialContext(ctx, "unix", "/run/docker.sock")
	if e != nil {
		return no, e
	}
	defer conn.Close()
	u, ok := conn.(*net.UnixConn)
	if !ok {
		return no, ErrRuntime
	}
	deadline, _ := ctx.Deadline()
	if u.SetDeadline(deadline) != nil {
		return no, ErrRuntime
	}
	fd, e := u.SyscallConn()
	if e != nil {
		return no, ErrRuntime
	}
	peer := false
	e = fd.Control(func(f uintptr) {
		v, e := syscall.GetsockoptUcred(int(f), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
		peer = e == nil && v != nil && v.Uid == 0 && v.Gid == 0 && (int(v.Pid) == gen.PID || v.Pid == 1 && holdsListener(1, ino))
	})
	if e != nil || !peer {
		return no, ErrRuntime
	}
	if _, e = io.WriteString(u, "GET /_ping HTTP/1.1\r\nHost: docker\r\nConnection: close\r\n\r\n"); e != nil {
		return no, ErrRuntime
	}
	resp, e := http.ReadResponse(bufio.NewReader(io.LimitReader(u, 16385)), &http.Request{Method: "GET"})
	if e != nil {
		return no, ErrRuntime
	}
	body, e := io.ReadAll(io.LimitReader(resp.Body, 3))
	resp.Body.Close()
	if e != nil || resp.StatusCode != 200 || string(body) != "OK" {
		return no, ErrRuntime
	}
	after, ii, e := daemonListener()
	if e != nil || ii != ino || !os.SameFile(s, after) || !holdsListener(gen.PID, ino) {
		return no, ErrRuntime
	}
	final, fi, e := daemonState(c, file)
	if e != nil || fi != inv || final != gen {
		return no, ErrRuntime
	}
	return final, nil
}
