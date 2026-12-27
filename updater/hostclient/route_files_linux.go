//go:build linux

package hostclient

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"telecloud/updater/gateway"
)

const jobRoot = "/var/lib/drivecloud-updater/jobs"

func ProductionWire(ctx context.Context, r gateway.ControlRequest) (gateway.ControlResponse, error) {
	if os.Geteuid() != 0 {
		return gateway.ControlResponse{}, ErrRuntime
	}
	// Socket is bound by the systemd system manager; the peer seen by the host
	// client on a socket-activated listener is the creator, not DynamicUser.
	return gateway.ClientCall(ctx, "/run/drivecloud-updater/gate-control.sock", 0, r)
}
func jobDir(job string) (string, error) {
	if !canonHex(job, 32) {
		return "", ErrRuntime
	}
	p := filepath.Join(jobRoot, job)
	if !trustedDirectory(p, 0, true) {
		return "", ErrRuntime
	}
	return p, nil
}

// Immutable evidence is published once, never overwritten and never trusted
// from a marker created by the application or the request sender.
func writeOnce(dir, name string, v any) error {
	if filepath.Base(name) != name || !trustedDirectory(dir, 0, true) {
		return ErrRuntime
	}
	raw, e := json.Marshal(v)
	if e != nil || len(raw) < 2 || len(raw) > 65536 {
		return ErrRuntime
	}
	f, e := os.CreateTemp(dir, ".evidence-")
	if e != nil {
		return ErrRuntime
	}
	fn := f.Name()
	defer os.Remove(fn)
	defer f.Close()
	if f.Chmod(0400) != nil {
		return ErrRuntime
	}
	if n, e := f.Write(raw); e != nil || n != len(raw) || f.Sync() != nil {
		return ErrRuntime
	}
	// link, not rename: a destination that already exists is never replaced.
	if os.Link(fn, filepath.Join(dir, name)) != nil {
		return ErrRuntime
	}
	if os.Remove(fn) != nil || syncDir(dir) != nil {
		return ErrRuntime
	}
	return nil
}
func readOnce(dir, name string, v any) error {
	if filepath.Base(name) != name || !trustedDirectory(dir, 0, true) {
		return ErrRuntime
	}
	p := filepath.Join(dir, name)
	fd, e := syscall.Open(p, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if e != nil {
		return ErrRuntime
	}
	f := os.NewFile(uintptr(fd), "evidence")
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Mode().Perm() != 0400 || st.Size() < 2 || st.Size() > 65536 {
		return ErrRuntime
	}
	u := st.Sys().(*syscall.Stat_t)
	if u.Uid != 0 || u.Gid != 0 || u.Nlink != 1 {
		return ErrRuntime
	}
	b, e := io.ReadAll(io.LimitReader(f, 65537))
	if e != nil || int64(len(b)) != st.Size() || json.Unmarshal(b, v) != nil {
		return ErrRuntime
	}
	exact, e := json.Marshal(v)
	if e != nil || !bytes.Equal(exact, b) {
		return ErrRuntime
	}
	s, e := os.Lstat(p)
	if e != nil || !os.SameFile(s, st) {
		return ErrRuntime
	}
	return nil
}
func (r Router) SaveMaintenanceIntent(ctx context.Context, job, sha string) (RoutePin, error) {
	dir, e := jobDir(job)
	if e != nil {
		return RoutePin{}, e
	}
	p, e := r.Prepare(ctx, job, sha)
	if e != nil || writeOnce(dir, "route-intent.json", p) != nil {
		return RoutePin{}, ErrRuntime
	}
	return p, nil
}
func LoadMaintenanceIntent(job, sha string) (RoutePin, error) {
	dir, e := jobDir(job)
	var p RoutePin
	if e != nil || readOnce(dir, "route-intent.json", &p) != nil || !p.valid() || p.Job != job || p.Old != sha {
		return RoutePin{}, ErrRuntime
	}
	return p, nil
}
func PublishAdmissionGrant(g gateway.AdmissionGrant) error {
	path := gateway.PublicGrant
	dir := filepath.Dir(path)
	for p := dir; ; p = filepath.Dir(p) {
		st, e := os.Lstat(p)
		if e != nil || !st.IsDir() || st.Mode().Perm()&0022 != 0 || st.Sys().(*syscall.Stat_t).Uid != 0 {
			return ErrRuntime
		}
		if p == "/" {
			break
		}
	}
	// Dedicated root-owned path readable by the gateway's DynamicUser, no secrets.
	if g.Protocol != 1 || !canonHex(g.Boot, 32) || !canonHex(g.Transaction, 32) || !validAdmission(PrivateAdmission{g.ReleaseSHA, g.Upstream, g.LoginSHA, g.AttestationSHA}) || g.Expires-g.Issued < 1 || g.Expires-g.Issued > 60 {
		return ErrRuntime
	}
	b, e := json.Marshal(g)
	if e != nil {
		return ErrRuntime
	}
	f, e := os.CreateTemp(dir, ".gate-grant-")
	if e != nil {
		return ErrRuntime
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if n, e := f.Write(b); e != nil || n != len(b) || f.Chmod(0444) != nil || f.Sync() != nil {
		return ErrRuntime
	}
	prev, e := os.Lstat(path)
	if e == nil {
		u := prev.Sys().(*syscall.Stat_t)
		if !prev.Mode().IsRegular() || prev.Mode().Perm() != 0444 || u.Uid != 0 || u.Gid != 0 || u.Nlink != 1 {
			return ErrRuntime
		}
	} else if !os.IsNotExist(e) {
		return ErrRuntime
	}
	if os.Rename(f.Name(), path) != nil || syncDir(dir) != nil {
		return ErrRuntime
	}
	return nil
}
