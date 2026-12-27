package hostclient

import (
	"context"
	"errors"
	"net"
	"strconv"
	"telecloud/updater/gateway"
	"time"
)

var errRoute = errors.New("gateway_identity_unverified")

type RouteWire func(context.Context, gateway.ControlRequest) (gateway.ControlResponse, error)
type RoutePin struct {
	Job, Old, Boot string
	OpenEpoch      uint64
}

func (p RoutePin) valid() bool {
	return canonHex(p.Job, 32) && canonHex(p.Old, 64) && canonHex(p.Boot, 32) && p.OpenEpoch > 0 && p.OpenEpoch < ^uint64(0)-2
}

type Router struct {
	Call RouteWire
	Now  func() time.Time
}

func (r Router) q(ctx context.Context, q gateway.ControlRequest) (gateway.ControlResponse, error) {
	if r.Call == nil || ctx.Err() != nil {
		return gateway.ControlResponse{}, errRoute
	}
	v, e := r.Call(ctx, q)
	if e != nil || v.Protocol != 1 || !v.OK || v.Error != "" || !canonHex(v.Boot, 32) || v.Status.Active < 0 || v.Status.Realtime < 0 || v.Status.Realtime > v.Status.Active {
		return gateway.ControlResponse{}, errRoute
	}
	if q.Command != "status" && q.Boot != v.Boot {
		return gateway.ControlResponse{}, errRoute
	}
	return v, nil
}
func (r Router) status(ctx context.Context) (gateway.ControlResponse, error) {
	return r.q(ctx, gateway.ControlRequest{Protocol: 1, Command: "status"})
}
func (r Router) Prepare(ctx context.Context, job, old string) (RoutePin, error) {
	v, e := r.status(ctx)
	p := RoutePin{job, old, v.Boot, v.Status.Epoch}
	if e != nil || !p.valid() || !v.Status.Open || v.Status.ReleaseSHA != old {
		return RoutePin{}, errRoute
	}
	return p, nil
}

// The root-owned durable intent containing p MUST be fsynced before this call.
// A lost ack is reconciled by querying and using drain, which verifies the
// transaction holder. Never invent a replacement epoch from a fresh gateway.
func (r Router) FenceAndDrain(ctx context.Context, p RoutePin) error {
	if !p.valid() {
		return errRoute
	}
	v, e := r.status(ctx)
	if e != nil || v.Boot != p.Boot || v.Status.ReleaseSHA != p.Old {
		return errRoute
	}
	if v.Status.Open {
		if v.Status.Epoch != p.OpenEpoch {
			return errRoute
		}
		v, e = r.q(ctx, gateway.ControlRequest{Protocol: 1, Command: "fence", Boot: p.Boot, Transaction: p.Job, Epoch: p.OpenEpoch, ReleaseSHA: p.Old})
		if e != nil {
			return errRoute
		}
	}
	if v.Status.Open || v.Status.Epoch != p.OpenEpoch+1 || v.Status.ReleaseSHA != p.Old {
		return errRoute
	}
	return r.ProveClosed(ctx, p)
}
func (r Router) ProveClosed(ctx context.Context, p RoutePin) error {
	if !p.valid() {
		return errRoute
	}
	v, e := r.q(ctx, gateway.ControlRequest{Protocol: 1, Command: "drain", Boot: p.Boot, Transaction: p.Job, Epoch: p.OpenEpoch + 1, ReleaseSHA: p.Old})
	if e != nil || v.Status.Open || v.Status.Epoch != p.OpenEpoch+1 || v.Status.Active != 0 || v.Status.Realtime != 0 || v.Status.ReleaseSHA != p.Old {
		return errRoute
	}
	return nil
}

type PrivateAdmission struct{ Target, Upstream, LoginSHA, AttestationSHA string }

func validAdmission(a PrivateAdmission) bool {
	h, p, e := net.SplitHostPort(a.Upstream)
	n, e2 := strconv.Atoi(p)
	return e == nil && h == "127.0.0.1" && e2 == nil && n >= 1024 && n <= 65535 && strconv.Itoa(n) == p && canonHex(a.Target, 64) && canonHex(a.LoginSHA, 64) && canonHex(a.AttestationSHA, 64)
}

type GrantWriter func(gateway.AdmissionGrant) error
type PrivateProof func(context.Context) (PrivateAdmission, error)

func (r Router) Open(ctx context.Context, p RoutePin, target string, proof PrivateProof, save GrantWriter) error {
	if !p.valid() || !canonHex(target, 64) || proof == nil || save == nil || r.Now == nil || r.ProveClosed(ctx, p) != nil {
		return errRoute
	}
	a, e := proof(ctx)
	if e != nil || !validAdmission(a) || a.Target != target {
		return errRoute
	}
	ts := r.Now().Unix()
	g := gateway.AdmissionGrant{Protocol: 1, Boot: p.Boot, Transaction: p.Job, ReleaseSHA: target, Upstream: a.Upstream, LoginSHA: a.LoginSHA, AttestationSHA: a.AttestationSHA, Epoch: p.OpenEpoch + 1, Issued: ts, Expires: ts + 30}
	if save(g) != nil {
		return errRoute
	}
	b, e := proof(ctx)
	if e != nil || b != a || r.Now().Unix() >= g.Expires || r.ProveClosed(ctx, p) != nil {
		return errRoute
	}
	v, e := r.q(ctx, gateway.ControlRequest{Protocol: 1, Command: "open", Boot: p.Boot, Transaction: p.Job, ReleaseSHA: target, Epoch: p.OpenEpoch + 1})
	if e != nil || !v.Status.Open || v.Status.Epoch != p.OpenEpoch+2 || v.Status.ReleaseSHA != target {
		return errRoute
	}
	return r.ProveOpen(ctx, p, target)
}
func (r Router) ProveOpen(ctx context.Context, p RoutePin, target string) error {
	if !p.valid() || !canonHex(target, 64) {
		return errRoute
	}
	v, e := r.status(ctx)
	if e != nil || v.Boot != p.Boot || !v.Status.Open || v.Status.Epoch != p.OpenEpoch+2 || v.Status.ReleaseSHA != target {
		return errRoute
	}
	return nil
}
