//go:build linux

package hostclient

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
)

// The broker holds an os.Root FD; the Python supervisor holds one FD per
// control/output root. Host pathname checks alone cannot see a private
// systemd mount namespace or stale directory FD. Inspect metadata only;
// never open spool contents or read credentials via the actors' descriptors.
type workerActorStamp struct {
	Unit workerUnitState
	Host [3]FileID
}
type workerActors [2]workerActorStamp

func workerDirID(s os.FileInfo) FileID {
	if s == nil || !s.IsDir() {
		return FileID{}
	}
	u := s.Sys().(*syscall.Stat_t)
	return FileID{Dev: uint64(u.Dev), Ino: u.Ino}
}
func allWorkerRootsHeld(want, through, held []FileID) bool {
	if len(want) == 0 || len(want) != len(through) {
		return false
	}
	need := map[FileID]bool{}
	for i, v := range want {
		if v.Ino == 0 || v.Dev == 0 || want[i] != through[i] || need[v] {
			return false
		}
		need[v] = true
	}
	for _, v := range held {
		delete(need, v)
	}
	return len(need) == 0
}
func captureWorkerActors(ctx context.Context, p WorkerPaths) (workerActors, error) {
	var all workerActors
	if !p.valid() || ctx == nil || ctx.Err() != nil {
		return all, ErrRuntime
	}
	for i, unit := range []string{workerBrokerUnit, workerSupervisorUnit} {
		s, e := currentUnit(ctx, unit)
		if e != nil {
			return all, e
		}
		all[i].Unit = s
		if !s.active {
			if i != 0 || s.PID != 0 {
				return all, ErrRuntime
			}
			continue
		}
		pid := filepath.Join("/proc", strconv.Itoa(s.PID))
		paths := []string{p.Spool}
		if i == 1 {
			paths = append(paths, p.Scratch, p.Export)
		}
		var want, via, held []FileID
		for j, raw := range paths {
			if ctx.Err() != nil {
				return all, ErrRuntime
			}
			a, e := os.Lstat(raw)
			if e != nil || !a.IsDir() {
				return all, ErrRuntime
			}
			b, e := os.Stat(filepath.Join(pid, "root", raw[1:]))
			if e != nil || !b.IsDir() || !os.SameFile(a, b) {
				return all, ErrRuntime
			}
			id := workerDirID(a)
			all[i].Host[j] = id
			want = append(want, id)
			via = append(via, workerDirID(b))
		}
		fdDir := filepath.Join(pid, "fd")
		f, e := os.Open(fdDir)
		if e != nil {
			return all, ErrRuntime
		}
		names, e := f.Readdirnames(4097)
		f.Close()
		if e != nil && e != io.EOF || len(names) > 4096 {
			return all, ErrRuntime
		}
		for _, n := range names {
			if ctx.Err() != nil {
				return all, ErrRuntime
			}
			if _, e := strconv.Atoi(n); e != nil {
				return all, ErrRuntime
			}
			st, e := os.Stat(filepath.Join(fdDir, n))
			if e != nil {
				if os.IsNotExist(e) {
					continue
				}
				return all, ErrRuntime
			}
			if st.IsDir() {
				held = append(held, workerDirID(st))
			}
		}
		if !allWorkerRootsHeld(want, via, held) {
			return all, ErrRuntime
		}
		q, e := currentUnit(ctx, unit)
		if e != nil || q != s {
			return all, ErrRuntime
		}
	}
	return all, nil
}
