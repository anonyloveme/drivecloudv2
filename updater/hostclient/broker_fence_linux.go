//go:build linux

package hostclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

// WorkerFenceDir is an administrator-provisioned directory on durable local
// storage. Never recreate its lock inode on restart or use a runtime tmpfs.
const WorkerFenceDir = "/var/lib/drivecloud-worker-fence"

var ErrWorkerFrozen = errors.New("worker_fenced_or_busy")

type fenceRecord struct {
	V             int
	Closed        bool
	Job, Artifact string
}
type workerFence struct {
	dir    string
	owner  uint32
	strict bool
}

func (v workerFence) checkDir() error {
	if !filepath.IsAbs(v.dir) || filepath.Clean(v.dir) != v.dir || v.dir == "/" {
		return ErrRuntime
	}
	for p := v.dir; ; p = filepath.Dir(p) {
		s, e := os.Lstat(p)
		if e != nil || !s.IsDir() || s.Sys().(*syscall.Stat_t).Uid != v.owner || s.Mode().Perm()&0022 != 0 {
			return ErrRuntime
		}
		if !v.strict || p == "/" {
			break
		}
	}
	if v.strict {
		var fs syscall.Statfs_t
		if syscall.Statfs(v.dir, &fs) != nil {
			return ErrRuntime
		}
		switch uint64(fs.Type) {
		case 0xef53, 0x58465342, 0x9123683e:
		default:
			return ErrRuntime
		}
	}
	return nil
}
func (v workerFence) file(name string) (*os.File, error) {
	fd, e := syscall.Open(filepath.Join(v.dir, name), syscall.O_RDONLY|syscall.O_CLOEXEC|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if e != nil {
		return nil, ErrRuntime
	}
	f := os.NewFile(uintptr(fd), name)
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Mode().Perm() != 0444 || st.Sys().(*syscall.Stat_t).Uid != v.owner || st.Sys().(*syscall.Stat_t).Nlink != 1 {
		f.Close()
		return nil, ErrRuntime
	}
	return f, nil
}
func (v workerFence) load() (fenceRecord, error) {
	var st fenceRecord
	f, e := v.file("state")
	if e != nil {
		return st, e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, 1025))
	if e != nil || len(b) > 1024 {
		return st, ErrRuntime
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if dec.Decode(&st) != nil || dec.Decode(new(any)) != io.EOF || st.V != 1 {
		return st, ErrRuntime
	}
	canon, _ := json.Marshal(st)
	if !bytes.Equal(bytes.TrimSuffix(b, []byte("\n")), canon) {
		return st, ErrRuntime
	}
	if (st.Closed || st.Job != "" || st.Artifact != "") && (!jobRE.MatchString(st.Job) || !hexID.MatchString(st.Artifact)) {
		return st, ErrRuntime
	}
	return st, nil
}
func (v workerFence) write(st fenceRecord) error {
	b, e := json.Marshal(st)
	if e != nil {
		return ErrRuntime
	}
	f, e := os.CreateTemp(v.dir, ".new-state-")
	if e != nil {
		return ErrRuntime
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, e = f.Write(append(b, '\n')); e == nil {
		e = f.Chmod(0444)
	}
	if e == nil {
		e = f.Sync()
	}
	ec := f.Close()
	if e != nil || ec != nil || os.Rename(tmp, filepath.Join(v.dir, "state")) != nil || syncDir(v.dir) != nil {
		return ErrRuntime
	}
	return nil
}
func (v workerFence) locked(ctx context.Context, exclusive bool, fn func(fenceRecord) error) error {
	if ctx == nil || ctx.Err() != nil || v.checkDir() != nil {
		return ErrRuntime
	}
	l, e := v.file("lock")
	if e != nil {
		return e
	}
	defer l.Close()
	mode := syscall.LOCK_SH
	if exclusive {
		mode = syscall.LOCK_EX
	}
	if e = syscall.Flock(int(l.Fd()), mode|syscall.LOCK_NB); e != nil {
		return ErrWorkerFrozen
	}
	// The root provisioning contract prohibits replacing the inode. Verify that
	// our fd still names it before trusting the persisted state.
	a, e := l.Stat()
	b, e2 := os.Lstat(filepath.Join(v.dir, "lock"))
	if e != nil || e2 != nil || !os.SameFile(a, b) || a.Size() != 0 {
		return ErrRuntime
	}
	s, e := v.load()
	if e != nil {
		return e
	}
	return fn(s)
}

// WithWorkerAdmission must cover the lifetime of each writer, including daemon
// initialization, worker execution/finalization, acknowledgement and reaping.
// A binary without verified gate hooks is never evidence of a fence.
func WithWorkerAdmission(dir string, fn func() error) error {
	if dir != WorkerFenceDir || fn == nil {
		return ErrRuntime
	}
	v := workerFence{dir, 0, true}
	return v.locked(context.Background(), false, func(s fenceRecord) error {
		if s.Closed {
			return ErrWorkerFrozen
		}
		return fn()
	})
}
func (v workerFence) transition(ctx context.Context, job, artifact string, closeGate bool, idle func(context.Context) error) error {
	if !jobRE.MatchString(job) || !hexID.MatchString(artifact) || closeGate && idle == nil {
		return ErrRuntime
	}
	return v.locked(ctx, true, func(s fenceRecord) error {
		same := s.Job == job && s.Artifact == artifact
		if closeGate {
			if s.Closed && !same || !s.Closed && s.Job == job {
				return ErrWorkerFrozen
			}
			if e := idle(ctx); e != nil {
				return e
			}
			if ctx.Err() != nil {
				return ErrRuntime
			}
			if s.Closed {
				return nil
			}
		} else if !same {
			return ErrWorkerFrozen
		} else if !s.Closed {
			return nil
		}
		return v.write(fenceRecord{1, closeGate, job, artifact})
	})
}

// idle must independently attest exact hook binaries, both systemd units,
// durable ledger, scratch/exports, and worker-labelled containers/networks
// while exclusive lock is held. Do not substitute /caps or an empty queue.
func acquireWorkerFence(ctx context.Context, dir, job, artifact string, idle func(context.Context) error) error {
	if dir != WorkerFenceDir || os.Geteuid() != 0 {
		return ErrRuntime
	}
	return (workerFence{dir, 0, true}).transition(ctx, job, artifact, true, idle)
}

// Production release is deliberately only available through WorkerBarrier.Release,
// which requires checked transaction, admission and resource evidence.
