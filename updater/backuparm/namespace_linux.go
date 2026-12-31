//go:build linux

package backuparm

import (
	"context"
	"fmt"
	"golang.org/x/sys/unix"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// DockerMountPeer must come from the supervisor's protected runtime discovery:
// it pins the root Docker daemon itself, not systemd's socket-activation PID.
type DockerMountPeer struct {
	PID                                        int
	StartTicks, ExecutableDev, ExecutableInode uint64
}

func checkPeer(p DockerMountPeer) bool {
	if p.PID <= 1 || p.StartTicks == 0 || p.ExecutableDev == 0 || p.ExecutableInode == 0 {
		return false
	}
	d := "/proc/" + strconv.Itoa(p.PID)
	z, e := os.Readlink(d + "/exe")
	if e != nil || filepath.Base(z) != "dockerd" {
		return false
	}
	var x unix.Stat_t
	if unix.Stat(d+"/exe", &x) != nil || x.Uid != 0 || x.Mode&0022 != 0 || uint64(x.Dev) != p.ExecutableDev || x.Ino != p.ExecutableInode {
		return false
	}
	u, e := os.ReadFile(d + "/status")
	if e != nil {
		return false
	}
	ok := false
	for _, l := range strings.Split(string(u), "\n") {
		if strings.HasPrefix(l, "Uid:") {
			a := strings.Fields(l)
			ok = len(a) == 5 && a[1] == "0" && a[2] == "0" && a[3] == "0" && a[4] == "0"
			break
		}
	}
	if !ok {
		return false
	}
	b, e := os.ReadFile(d + "/stat")
	if e != nil {
		return false
	}
	i := strings.LastIndexByte(string(b), ')')
	if i < 0 {
		return false
	}
	f := strings.Fields(string(b[i+1:]))
	if len(f) < 20 {
		return false
	}
	ticks, e := strconv.ParseUint(f[19], 10, 64)
	return e == nil && ticks == p.StartTicks
}
func peerView(p DockerMountPeer, path string, dev, ino uint64) bool {
	if !checkPeer(p) {
		return false
	}
	d := "/proc/" + strconv.Itoa(p.PID)
	f, e := os.Open(d + "/mountinfo")
	if e != nil {
		return false
	}
	raw, e := io.ReadAll(io.LimitReader(f, (2<<20)+1))
	f.Close()
	if e != nil || len(raw) > 2<<20 {
		return false
	}
	if _, e = mountID(raw, path); e != nil {
		return false
	}
	var st unix.Stat_t
	return unix.Lstat(filepath.Join(d, "root", path), &st) == nil && uint64(st.Dev) == dev && st.Ino == ino
}

// A successful private mount elsewhere is insufficient; verify the daemon's
// live namespace can see a newly created mount in the exact job-root tree.
// The synthetic marker is an empty mount of the held bounded filesystem,
// NOT a real application container, service or data operation.
func peerRestored(p DockerMountPeer, path string, old unix.Stat_t) bool {
	if !checkPeer(p) {
		return false
	}
	d := "/proc/" + strconv.Itoa(p.PID)
	f, e := os.Open(d + "/mountinfo")
	if e != nil {
		return false
	}
	b, e := io.ReadAll(io.LimitReader(f, (2<<20)+1))
	f.Close()
	if e != nil || len(b) > 2<<20 {
		return false
	}
	for _, line := range strings.Split(string(b), "\n") {
		a := strings.Fields(line)
		if len(a) > 4 && a[4] == path {
			return false
		}
	}
	var z unix.Stat_t
	return unix.Lstat(filepath.Join(d, "root", path), &z) == nil && z.Dev == old.Dev && z.Ino == old.Ino && z.Uid == 0 && z.Gid == 0 && z.Mode&unix.S_IFMT == unix.S_IFDIR && z.Mode&07777 == 0700
}

// peerAbsent confirms marker removal against the same Docker peer as the
// positive host-side probe; absence of a local mount alone does not suffice.
func peerAbsent(p DockerMountPeer, path string) bool {
	if !checkPeer(p) {
		return false
	}
	d := "/proc/" + strconv.Itoa(p.PID)
	f, err := os.Open(d + "/mountinfo")
	if err != nil {
		return false
	}
	raw, err := io.ReadAll(io.LimitReader(f, (2<<20)+1))
	f.Close()
	if err != nil || len(raw) > 2<<20 {
		return false
	}
	for _, line := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) > 4 && fields[4] == path {
			return false
		}
	}
	_, err = os.Lstat(filepath.Join(d, "root", path))
	return os.IsNotExist(err) && checkPeer(p)
}
func (w *Boundary) visible(ctx context.Context, l *lease) (res error) {
	if w.cfg.Daemon == nil || ctx == nil || ctx.Err() != nil {
		return ErrUnavailable
	}
	peer, e := w.cfg.Daemon(ctx)
	if e != nil || !checkPeer(peer) {
		return ErrUnavailable
	}
	pid, e := unix.PidfdOpen(peer.PID, 0)
	if e != nil {
		return ErrUnavailable
	}
	defer unix.Close(pid)
	root, _, e := checkedDir(w.roots.jobs, 0, 0, 0700)
	if e != nil {
		return e
	}
	defer root.Close()
	if w.cfg.HostMount != nil {
		// A fixed, root-owned marker is wholly managed by the host helper.
		// A leftover marker or mount is an ambiguous interrupted operation:
		// do not reuse or clean it from the protected namespace.
		path := filepath.Join(w.roots.jobs, ".backup-view-"+l.grant.Target.ManifestSHA256)
		absent := func() bool {
			if _, err := os.Lstat(path); !os.IsNotExist(err) {
				return false
			}
			raw, err := mi()
			if err != nil {
				return false
			}
			for _, line := range strings.Split(string(raw), "\n") {
				fields := strings.Fields(line)
				if len(fields) > 4 && fields[4] == path {
					return false
				}
			}
			return true
		}
		if !absent() || !peerAbsent(peer, path) || checkDataMode(ctx, w.domain, l.grant, int(l.vol.Fd()), true, l.base, true) != nil ||
			w.cfg.HostMount(ctx, HostMountRequest{Kind: HostMountVisibility, Target: l.grant.Target}) != nil ||
			ctx.Err() != nil || !absent() || !peerAbsent(peer, path) ||
			unix.PidfdSendSignal(pid, 0, nil, 0) != nil || checkDataMode(ctx, w.domain, l.grant, int(l.vol.Fd()), true, l.base, true) != nil {
			return ErrUnavailable
		}
		return nil
	}
	probe, e := os.MkdirTemp(w.roots.jobs, ".backup-view-")
	if e != nil {
		return ErrUnavailable
	}
	var under unix.Stat_t
	exposed := false
	mounted := false
	defer func() {
		if mounted {
			var z unix.Stat_t
			if unix.Lstat(probe, &z) != nil || uint64(z.Dev) != l.grant.StageDev || z.Ino != l.grant.StageInode || unix.Unmount(probe, 0) != nil {
				res = fmt.Errorf("%w: retained probe for root cleanup", ErrUnavailable)
				return
			}
		}
		if mounted && (!peerRestored(peer, probe, under) || unix.PidfdSendSignal(pid, 0, nil, 0) != nil) {
			res = fmt.Errorf("%w: daemon removal unconfirmed; retain scratch", ErrUnavailable)
			return
		}
		var local unix.Stat_t
		if under.Ino == 0 || unix.Lstat(probe, &local) != nil || local.Dev != under.Dev || local.Ino != under.Ino || local.Uid != 0 || local.Gid != 0 || local.Mode&unix.S_IFMT != unix.S_IFDIR || local.Mode&07777 != 0700 {
			res = ErrUnavailable
			return
		}
		if e := os.Remove(probe); e != nil {
			res = ErrUnavailable
		}
	}()
	dst, original, e := checkedDir(probe, 0, 0, 0700)
	if e != nil {
		return e
	}
	under = original
	defer dst.Close()
	tree, e := unix.OpenTree(int(l.vol.Fd()), "", unix.OPEN_TREE_CLONE|unix.OPEN_TREE_CLOEXEC|unix.AT_EMPTY_PATH)
	if e != nil {
		return ErrUnavailable
	}
	defer unix.Close(tree)
	if unix.MoveMount(tree, "", int(dst.Fd()), "", unix.MOVE_MOUNT_F_EMPTY_PATH|unix.MOVE_MOUNT_T_EMPTY_PATH) != nil {
		return ErrUnavailable
	}
	mounted = true
	exposed = peerView(peer, probe, l.grant.StageDev, l.grant.StageInode)
	if !exposed || unix.PidfdSendSignal(pid, 0, nil, 0) != nil || ctx.Err() != nil {
		return ErrUnavailable
	}
	return nil
}
func (w *Boundary) finalView(ctx context.Context, path string, capDev, ino uint64) bool {
	if w.cfg.Daemon == nil || ctx == nil || ctx.Err() != nil {
		return false
	}
	p, e := w.cfg.Daemon(ctx)
	if e != nil || !checkPeer(p) {
		return false
	}
	h, e := unix.PidfdOpen(p.PID, 0)
	if e != nil {
		return false
	}
	defer unix.Close(h)
	return peerView(p, path, capDev, ino) && unix.PidfdSendSignal(h, 0, nil, 0) == nil
}
