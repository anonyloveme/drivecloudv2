//go:build linux

package bootstrapauth

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"telecloud/updater/hostclient"
)

func RuntimeSHA(b hostclient.RuntimeBinding) string { return digest(encode(b)) }

// The enrollment-specific directory must be the exact host bind seen read-only
// by the signed app. No nested socket replacement or alternate path.
func appSocketMount(base string) bool {
	d := filepath.Dir(Socket)
	h, e := os.Lstat(d)
	if e != nil || !h.IsDir() {
		return false
	}
	host, e := socketPin()
	if e != nil {
		return false
	}
	through := filepath.Join(base, "root", strings.TrimPrefix(d, "/"))
	td, e := os.Lstat(through)
	if e != nil || !os.SameFile(h, td) {
		return false
	}
	z, e := os.Lstat(filepath.Join(through, filepath.Base(Socket)))
	if e != nil || !os.SameFile(host, z) {
		return false
	}
	f, e := os.Open(filepath.Join(base, "mountinfo"))
	if e != nil {
		return false
	}
	b, e := io.ReadAll(io.LimitReader(f, 2<<20+1))
	ce := f.Close()
	if e != nil || ce != nil || len(b) > 2<<20 {
		return false
	}
	n := 0
	for _, line := range strings.Split(string(b), "\n") {
		v := strings.Fields(line)
		if len(v) < 6 {
			continue
		}
		if strings.HasPrefix(v[4], d+"/") {
			return false
		}
		if v[4] == d {
			if !strings.Contains(","+v[5]+",", ",ro,") {
				return false
			}
			n++
		}
	}
	return n == 1
}

// RuntimeVerifier binds each socket request to the exact live signed app
// process, not just to a UID that unrelated processes could share. Observe
// revalidates immutable container spec, PID/start ticks, running state, cgroup
// and ELF bytes. The procfs checks additionally require PID 1 of the expected
// private container namespace and the stock unprivileged app UID/GID.
func RuntimeVerifier(d *hostclient.Docker, b hostclient.RuntimeBinding) VerifyPeer {
	expected := RuntimeSHA(b)
	return func(ctx context.Context, p Peer, plan Plan) error {
		if d == nil || ctx == nil || ctx.Err() != nil || !livePlan(plan) || !b.Identity.Valid() || b.Identity.Version != Version || b.Identity.Sequence != 2 ||
			b.Identity.ArtifactSHA256 != plan.ReleaseSHA || b.Run.ArtifactSHA != plan.ReleaseSHA || b.Run.CID != plan.CID || b.Seen.CID != plan.CID ||
			p.PID <= 1 || p.UID != 65532 || p.GID != 65532 || expected != plan.RuntimeSHA {
			return ErrUnavailable
		}
		parts := strings.SplitN(b.Seen.Process, "/", 3)
		if len(parts) != 3 || parts[0] != strconv.Itoa(int(p.PID)) {
			return ErrUnavailable
		}
		if obs, e := d.Observe(ctx, b.Run); e != nil || obs != b.Seen {
			return ErrUnavailable
		}
		base := filepath.Join("/proc", parts[0])
		status := filepath.Join(base, "status")
		f, e := os.Open(status)
		if e != nil {
			return ErrUnavailable
		}
		raw, e := io.ReadAll(io.LimitReader(f, 32769))
		ce := f.Close()
		if e != nil || ce != nil || len(raw) > 32768 {
			return ErrUnavailable
		}
		seen := map[string]bool{}
		for _, l := range strings.Split(string(raw), "\n") {
			k, v, ok := strings.Cut(l, ":")
			if !ok {
				continue
			}
			switch k {
			case "Uid", "Gid":
				if seen[k] || strings.Join(strings.Fields(v), " ") != "65532 65532 65532 65532" {
					return ErrUnavailable
				}
				seen[k] = true
			case "NSpid":
				if seen[k] || strings.Join(strings.Fields(v), " ") != parts[0]+" 1" {
					return ErrUnavailable
				}
				seen[k] = true
			}
		}
		if len(seen) != 3 || !appSocketMount(base) {
			return ErrUnavailable
		}
		ns := filepath.Join(base, "ns/pid")
		a, e := os.Stat(ns)
		if e != nil {
			return ErrUnavailable
		}
		h, e := os.Stat("/proc/self/ns/pid")
		if e != nil || os.SameFile(a, h) {
			return ErrUnavailable
		}
		if obs, e := d.Observe(ctx, b.Run); e != nil || obs != b.Seen {
			return ErrUnavailable
		}
		after, e := os.Stat(ns)
		if e != nil || !os.SameFile(a, after) || !appSocketMount(base) || ctx.Err() != nil {
			return ErrUnavailable
		}
		return nil
	}
}
