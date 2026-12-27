package hostclient

import (
	"context"
	"telecloud/updater/gateway"
)

// BootstrapOpen performs only the initial fail-closed gateway admission, not
// a release upgrade. The caller must prove a signed/enrolled, privately healthy
// installed identity, closed old ingress and a transaction-free durable ledger.
// A daemon restart or lost ack is never interpreted as bootstrap authorization.
func (r Router) BootstrapOpen(ctx context.Context, job, target string, prove func(context.Context) (PrivateAdmission, error), approve func(context.Context, string, string) error, publish GrantWriter) error {
	if !canonHex(job, 32) || !canonHex(target, 64) || prove == nil || approve == nil || publish == nil || r.Now == nil || approve(ctx, job, target) != nil {
		return errRoute
	}
	v, e := r.status(ctx)
	if e != nil || v.Status.Open || v.Status.Epoch != 0 || v.Status.Active != 0 || v.Status.Realtime != 0 || v.Status.ReleaseSHA != "" {
		return errRoute
	}
	a, e := prove(ctx)
	if e != nil || !validAdmission(a) || a.Target != target {
		return errRoute
	}
	ts := r.Now().Unix()
	g := gateway.AdmissionGrant{Protocol: 1, Boot: v.Boot, Transaction: job, ReleaseSHA: target, Upstream: a.Upstream, LoginSHA: a.LoginSHA, AttestationSHA: a.AttestationSHA, Epoch: 0, Issued: ts, Expires: ts + 30}
	if publish(g) != nil {
		return errRoute
	}
	b, e := prove(ctx)
	if e != nil || a != b || approve(ctx, job, target) != nil || r.Now().Unix() >= g.Expires {
		return errRoute
	}
	s, e := r.q(ctx, gateway.ControlRequest{Protocol: 1, Command: "open", Boot: v.Boot, Transaction: job, ReleaseSHA: target, Epoch: 0})
	if e != nil || s.Status.Epoch != 1 || !s.Status.Open || s.Status.ReleaseSHA != target {
		return errRoute
	}
	s, e = r.status(ctx)
	if e != nil || s.Boot != v.Boot || s.Status.Epoch != 1 || !s.Status.Open || s.Status.ReleaseSHA != target {
		return errRoute
	}
	return nil
}
