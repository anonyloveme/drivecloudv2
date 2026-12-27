//go:build linux

package hostclient

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
)

// Bootstrap ONLY in the independently verified no-writer installation window.
// Missing or partially provisioned state is NEVER treated as open on restart.
func ProvisionFreshWorkerFence(ctx context.Context, oldQuiesced func(context.Context) error) error {
	if os.Geteuid() != 0 || ctx == nil || oldQuiesced == nil || ctx.Err() != nil || oldQuiesced(ctx) != nil {
		return ErrRuntime
	}
	for d := filepath.Dir(WorkerFenceDir); ; d = filepath.Dir(d) {
		s, e := os.Lstat(d)
		if e != nil || !s.IsDir() || s.Sys().(*syscall.Stat_t).Uid != 0 || s.Mode().Perm()&0022 != 0 {
			return ErrRuntime
		}
		if d == "/" {
			break
		}
	}
	if os.Mkdir(WorkerFenceDir, 0755) != nil || os.Chmod(WorkerFenceDir, 0755) != nil || syncDir(filepath.Dir(WorkerFenceDir)) != nil {
		return ErrRuntime
	}
	v := workerFence{WorkerFenceDir, 0, true}
	if v.checkDir() != nil {
		return ErrRuntime
	}
	l, e := os.OpenFile(filepath.Join(WorkerFenceDir, "lock"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0444)
	if e != nil {
		return ErrRuntime
	}
	if e = l.Chmod(0444); e == nil {
		e = l.Sync()
	}
	ec := l.Close()
	if e != nil || ec != nil || syncDir(v.dir) != nil || ctx.Err() != nil || oldQuiesced(ctx) != nil {
		return ErrRuntime
	}
	return v.write(fenceRecord{V: 1})
}
