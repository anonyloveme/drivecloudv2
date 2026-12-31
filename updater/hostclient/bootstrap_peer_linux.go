//go:build linux

package hostclient

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strconv"
)

func (d *Docker) ProveGenesisUpdater(ctx context.Context, b RuntimeBinding, origin string) error {
	if b.Identity.Sequence != 1 || b.Identity.Version != "2.0.0" {
		return ErrRuntime
	}
	return d.proveEnrollmentUpdater(ctx, b, origin, ForwardEnrollmentMount{})
}
func (d *Docker) ProveForwardGenesisUpdater(ctx context.Context, b RuntimeBinding, origin string, cap ForwardEnrollmentMount) error {
	if b.Identity.Sequence != 2 || b.Identity.Version != "2.0.2" || !cap.enabled() || cap.ArtifactSHA != b.Identity.ArtifactSHA256 {
		return ErrRuntime
	}
	return d.proveEnrollmentUpdater(ctx, b, origin, cap)
}
func (d *Docker) proveEnrollmentUpdater(ctx context.Context, b RuntimeBinding, origin string, cap ForwardEnrollmentMount) error {
	if d == nil || d.proc != "/proc" || !b.basic(b.Identity) || !canonOrigin(origin) {
		return ErrRuntime
	}
	v, e := d.Observe(ctx, b.Run)
	if e != nil || v != b.Seen {
		return ErrRuntime
	}
	f, e := SocketPin()
	if e != nil {
		return ErrRuntime
	}
	p := CandidatePlan{Private: true, ArtifactSHA: b.Identity.ArtifactSHA256, Forward: cap, PublicOrigin: origin, UpdatePeerDevice: f.Dev, UpdatePeerInode: f.Ino}
	c, e := d.inspect(ctx, b.Run.CID)
	if e != nil || c.State.Pid < 2 {
		return ErrRuntime
	}
	var cfg struct{ Env []string }
	if json.Unmarshal(c.Config, &cfg) != nil || !p.envOK(cfg.Env) || !p.profileFiles(ctx, d) {
		return ErrRuntime
	}
	found, forwardFound := false, false
	for _, m := range c.Mounts {
		if m.Destination == forwardPeerDir {
			if !cap.enabled() || forwardFound || m.Type != "bind" || m.Source != forwardPeerDir || m.RW || m.Propagation != "rprivate" {
				return ErrRuntime
			}
			forwardFound = true
		}
		if m.Destination == updatePeerSocket {
			if found || m.Type != "bind" || m.Source != updatePeerSocket || m.RW {
				return ErrRuntime
			}
			found = true
		}
	}
	pid := filepath.Join(d.proc, strconv.Itoa(c.State.Pid))
	mi, e := boundedText(filepath.Join(pid, "mountinfo"), 2<<20)
	if e != nil || !found || forwardFound != cap.enabled() || !p.profileRuntime(ctx, d, pid) || !exactBindFlags(mi, updatePeerSocket, true) {
		return ErrRuntime
	}
	again, e := d.Observe(ctx, b.Run)
	if e != nil || again != v {
		return ErrRuntime
	}
	return nil
}
