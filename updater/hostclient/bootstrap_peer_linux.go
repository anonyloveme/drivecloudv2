//go:build linux

package hostclient

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strconv"
)

func (d *Docker) ProveGenesisUpdater(ctx context.Context, b RuntimeBinding, origin string) error {
	if d == nil || d.proc != "/proc" || !b.basic(b.Identity) || b.Identity.Sequence != 1 || !canonOrigin(origin) {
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
	p := CandidatePlan{Private: true, PublicOrigin: origin, UpdatePeerDevice: f.Dev, UpdatePeerInode: f.Ino}
	c, e := d.inspect(ctx, b.Run.CID)
	if e != nil || c.State.Pid < 2 {
		return ErrRuntime
	}
	var cfg struct{ Env []string }
	if json.Unmarshal(c.Config, &cfg) != nil || !p.envOK(cfg.Env) || !p.profileFiles() {
		return ErrRuntime
	}
	found := false
	for _, m := range c.Mounts {
		if m.Destination == updatePeerSocket {
			if found || m.Type != "bind" || m.Source != updatePeerSocket || m.RW {
				return ErrRuntime
			}
			found = true
		}
	}
	pid := filepath.Join(d.proc, strconv.Itoa(c.State.Pid))
	mi, e := boundedText(filepath.Join(pid, "mountinfo"), 2<<20)
	if e != nil || !found || !p.profileRuntime(pid) || !exactBindFlags(mi, updatePeerSocket, true) {
		return ErrRuntime
	}
	again, e := d.Observe(ctx, b.Run)
	if e != nil || again != v {
		return ErrRuntime
	}
	return nil
}
