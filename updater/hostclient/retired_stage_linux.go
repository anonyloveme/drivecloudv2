//go:build linux

package hostclient

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

func devInMap(line string, dev uint64) (bool, error) {
	f := strings.Fields(line)
	if len(f) < 5 {
		return false, ErrRuntime
	}
	d := strings.Split(f[3], ":")
	if len(d) != 2 {
		return false, ErrRuntime
	}
	a, e := strconv.ParseUint(d[0], 16, 32)
	if e != nil {
		return false, ErrRuntime
	}
	b, e := strconv.ParseUint(d[1], 16, 32)
	if e != nil {
		return false, ErrRuntime
	}
	return linuxDev(a, b) == dev, nil
}

// The stage is a dedicated, otherwise empty filesystem. It may remain mounted
// under root-only job/slot paths; an active Docker bind, outstanding file/dir
// handle or any file mapping on it is NOT evidence of retirement. No contents,
// names from user directories or process args are returned or logged.
func (d *Docker) ProveRetiredBackupStage(ctx context.Context, x RuntimeIntent, now RuntimeIntent, p CandidatePin) error {
	if ctx == nil || ctx.Err() != nil || os.Geteuid() != 0 || d.proc != "/proc" || !p.Plan.Backup.Enabled || p.Plan.ArtifactSHA != x.Next.ArtifactSHA256 || p.Plan.Job != x.Job || now.Old.Identity != x.Next || now.Old.Run.CID != p.CID || !p.Plan.Private || p.Plan.Backup.StageDev == now.Old.Data.Dev {
		return ErrRuntime
	}
	if e := d.SealNoAliases(ctx, now.Old); e != nil {
		return e
	}
	stage := filepath.Join(jobRoot, x.Job, "backup-stage")
	vol, e := os.Lstat(stage)
	if e != nil || !vol.IsDir() {
		return ErrRuntime
	}
	st := vol.Sys().(*syscall.Stat_t)
	dev := uint64(st.Dev)
	if dev != p.Plan.Backup.StageDev || st.Ino != p.Plan.Backup.StageInode {
		return ErrRuntime
	}
	sb := now.Old
	sb.Data.Path = stage
	sb.Data.Dev = dev
	sb.Data.Ino = st.Ino
	if d.mountAliases(ctx, sb) != nil {
		return ErrRuntime
	}
	ps, e := os.ReadDir("/proc")
	if e != nil || len(ps) > 65536 {
		return ErrRuntime
	}
	for _, proc := range ps {
		if _, e := strconv.ParseUint(proc.Name(), 10, 32); e != nil {
			continue
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		base := filepath.Join("/proc", proc.Name())
		fds, e := os.ReadDir(filepath.Join(base, "fd"))
		if vanished(e) {
			continue
		}
		if e != nil || len(fds) > 65536 {
			return ErrRuntime
		}
		for _, fd := range fds {
			q, e := os.Stat(filepath.Join(base, "fd", fd.Name()))
			if vanished(e) {
				continue
			}
			if e != nil {
				return ErrRuntime
			}
			if uint64(q.Sys().(*syscall.Stat_t).Dev) == dev {
				return ErrRuntime
			}
		}
		maps, e := boundedText(filepath.Join(base, "maps"), 32<<20)
		if vanished(e) {
			continue
		}
		if e != nil {
			return ErrRuntime
		}
		for _, l := range strings.Split(strings.TrimSpace(maps), "\n") {
			if l == "" {
				continue
			}
			yes, e := devInMap(l, dev)
			if e != nil || yes {
				return ErrRuntime
			}
		}
	}
	q, e := os.Lstat(stage)
	if e != nil || !os.SameFile(vol, q) || d.mountAliases(ctx, sb) != nil || d.Seal(ctx, now.Old.Run) != nil {
		return ErrRuntime
	}
	return nil
}
