//go:build linux

package hostclient

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const brokerProgram = "/srv/drivecloud-worker-v2/worker-broker-v5"
const workerProgram = "/srv/drivecloud-worker-v2/worker-supervisor-linux-v7.py"
const workerSocketUnit = "drivecloud-worker-v2.socket"
const workerBrokerUnit = "drivecloud-worker-v2.service"
const workerSupervisorUnit = "drivecloud-worker-supervisor-v2.service"

type WorkerHookPins struct {
	// These six reviewed digests are provisioned only after exact gated worker
	// binaries/units/verifier pass a native rehearsal. Never bootstrap from live.
	Broker, Supervisor, SocketUnit, BrokerUnit, SupervisorUnit, Verifier string
}

func (p WorkerHookPins) paths() map[string]string {
	return map[string]string{brokerProgram: p.Broker, workerProgram: p.Supervisor, "/srv/drivecloud-worker-v2/provision-worker-v2.py": p.Verifier, "/etc/systemd/system/" + workerSocketUnit: p.SocketUnit, "/etc/systemd/system/" + workerBrokerUnit: p.BrokerUnit, "/etc/systemd/system/" + workerSupervisorUnit: p.SupervisorUnit}
}
func trustedHookFile(path, digest string) (os.FileInfo, error) {
	if !hexID.MatchString(digest) {
		return nil, ErrRuntime
	}
	for d := filepath.Dir(path); ; d = filepath.Dir(d) {
		x, e := os.Lstat(d)
		if e != nil || !x.IsDir() || x.Sys().(*syscall.Stat_t).Uid != 0 || x.Mode().Perm()&0022 != 0 {
			return nil, ErrRuntime
		}
		if d == "/" {
			break
		}
	}
	fd, e := syscall.Open(path, syscall.O_RDONLY|syscall.O_CLOEXEC|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if e != nil {
		return nil, ErrRuntime
	}
	f := os.NewFile(uintptr(fd), path)
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0022 != 0 || st.Size() < 1 || st.Size() > 64<<20 || st.Sys().(*syscall.Stat_t).Uid != 0 || st.Sys().(*syscall.Stat_t).Nlink != 1 {
		return nil, ErrRuntime
	}
	h := sha256.New()
	n, e := io.Copy(h, io.LimitReader(f, st.Size()+1))
	again, e2 := os.Lstat(path)
	if e != nil || n != st.Size() || hex.EncodeToString(h.Sum(nil)) != digest || e2 != nil || !os.SameFile(st, again) || again.Sys().(*syscall.Stat_t).Ctim != st.Sys().(*syscall.Stat_t).Ctim {
		return nil, ErrRuntime
	}
	return st, nil
}

type workerUnitState struct {
	PID      int
	active   bool
	identity string
}

func currentUnit(ctx context.Context, name string) (workerUnitState, error) {
	var out workerUnitState
	if name != workerBrokerUnit && name != workerSocketUnit && name != workerSupervisorUnit {
		return out, ErrRuntime
	}
	sub, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(sub, "/usr/bin/systemctl", "show", name, "--property=Id,LoadState,ActiveState,SubState,NeedDaemonReload,FragmentPath,DropInPaths,MainPID,InvocationID")
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C", "LC_ALL=C", "SYSTEMD_PAGER="}
	var b bytes.Buffer
	cmd.Stdout = &capWrite{w: &b, remaining: 16384}
	cmd.Stderr = io.Discard
	if cmd.Run() != nil {
		return out, ErrRuntime
	}
	m := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(b.String()), "\n") {
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			return out, ErrRuntime
		}
		if _, dupe := m[k]; dupe {
			return out, ErrRuntime
		}
		m[k] = v
	}
	if m["Id"] != name || m["LoadState"] != "loaded" || m["FragmentPath"] != "/etc/systemd/system/"+name || m["NeedDaemonReload"] != "no" {
		return out, ErrRuntime
	}
	drop, ok := m["DropInPaths"]
	if !ok || drop != "" {
		return out, ErrRuntime
	}
	state := m["ActiveState"] + "/" + m["SubState"]
	if name == workerSocketUnit {
		if state != "active/listening" && state != "active/running" {
			return out, ErrRuntime
		}
		out.active = true
	} else {
		p, e := strconv.Atoi(m["MainPID"])
		if e != nil {
			return out, ErrRuntime
		}
		if state == "inactive/dead" && p == 0 && name == workerBrokerUnit {
			return out, nil
		}
		if state != "active/running" || p < 2 {
			return out, ErrRuntime
		}
		out.PID = p
		out.active = true
	}
	out.identity = m["InvocationID"]
	if !jobRE.MatchString(out.identity) {
		return workerUnitState{}, ErrRuntime
	}
	return out, nil
}
func hookProcess(s workerUnitState, name string, prog os.FileInfo, programSHA string) error {
	if !s.active || s.PID < 2 {
		return ErrRuntime
	}
	base := "/proc/" + strconv.Itoa(s.PID)
	cg, e := os.ReadFile(base + "/cgroup")
	if e != nil || len(cg) > 8192 || !strings.Contains(string(cg), "/system.slice/"+name+"\n") {
		return ErrRuntime
	}
	ex, e := os.Stat(base + "/exe")
	if e != nil {
		return ErrRuntime
	}
	if name == workerBrokerUnit {
		if !os.SameFile(ex, prog) {
			return ErrRuntime
		}
		return nil
	}
	py, e := os.Stat("/usr/bin/python3")
	if e != nil || !os.SameFile(ex, py) {
		return ErrRuntime
	}
	a, e := os.ReadFile(base + "/cmdline")
	if e != nil || len(a) > 4096 || string(a) != "/usr/bin/python3\x00-I\x00-B\x00"+workerProgram+"\x00--config\x00/srv/drivecloud-worker-v2/config.json\x00--run\x00" {
		return ErrRuntime
	}
	fd, e := os.Open(base + "/fd")
	if e != nil {
		return ErrRuntime
	}
	defer fd.Close()
	items, e := fd.Readdirnames(4097)
	if e != nil && !os.IsNotExist(e) && e != io.EOF || len(items) > 4096 {
		return ErrRuntime
	}
	foundSource, foundDigest := false, false
	for _, n := range items {
		if _, e = strconv.Atoi(n); e != nil {
			continue
		}
		p := base + "/fd/" + n
		held, e := os.Stat(p)
		if e == nil && os.SameFile(held, prog) {
			foundSource = true
		}
		link, e := os.Readlink(p)
		if e != nil || link != "/memfd:dc-worker-loaded-v1 (deleted)" {
			continue
		}
		f, e := os.Open(p)
		if e != nil {
			return ErrRuntime
		}
		fi, e := f.Stat()
		seals, _, er := syscall.Syscall(syscall.SYS_FCNTL, f.Fd(), 1034, 0)
		b, e2 := io.ReadAll(io.LimitReader(f, 65))
		f.Close()
		if e != nil || fi.Size() != 64 || fi.Sys().(*syscall.Stat_t).Uid != 0 || e2 != nil || er != 0 || seals&15 != 15 || string(b) != programSHA || foundDigest {
			return ErrRuntime
		}
		foundDigest = true
	}
	if foundSource && foundDigest {
		return nil
	}
	return ErrRuntime
}

// Check validates the systemd manager's actual loaded units, their checked
// future socket activation code AND the running executable / held script inode.
// Root-owned deployment paths must be immutable while host update is in flight.
func (p WorkerHookPins) Check(ctx context.Context) error {
	if ctx == nil || ctx.Err() != nil || os.Geteuid() != 0 {
		return ErrRuntime
	}
	files := map[string]os.FileInfo{}
	for path, sha := range p.paths() {
		s, e := trustedHookFile(path, sha)
		if e != nil {
			return e
		}
		files[path] = s
	}
	seen := map[string]workerUnitState{}
	for _, n := range []string{workerSocketUnit, workerBrokerUnit, workerSupervisorUnit} {
		s, e := currentUnit(ctx, n)
		if e != nil {
			return e
		}
		seen[n] = s
		if n == workerSocketUnit || !s.active {
			continue
		}
		path := brokerProgram
		if n == workerSupervisorUnit {
			path = workerProgram
		}
		if hookProcess(s, n, files[path], p.paths()[path]) != nil {
			return ErrRuntime
		}
	}
	for n, s := range seen {
		again, e := currentUnit(ctx, n)
		if e != nil || again != s {
			return ErrRuntime
		}
	}
	for path, a := range files {
		b, e := os.Lstat(path)
		if e != nil || !os.SameFile(a, b) || a.Sys().(*syscall.Stat_t).Ctim != b.Sys().(*syscall.Stat_t).Ctim {
			return ErrRuntime
		}
	}
	return ctx.Err()
}
