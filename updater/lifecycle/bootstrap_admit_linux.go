//go:build linux

package lifecycle

import (
	"context"
	"telecloud/updater/gateway"
	hc "telecloud/updater/hostclient"
	tx "telecloud/updater/transaction"
	"time"
)

// AdmitGenesis is an explicit one-time operator action AFTER enrollment, not an update
// button, a default open, or a replay path. The caller holds the journal lock and
// has persisted a separate nonrepeatable intent. Never install a fallback release.
func AdmitGenesis(ctx context.Context, st *tx.DiskStore, i tx.Identity, job string) error {
	if ctx == nil || ctx.Err() != nil || st == nil || !hexN(job, 32) {
		return errProof
	}
	p, e := loadProfile()
	if e != nil || routeConfig(p) != nil {
		return errProof
	}
	d, e := hc.NewDocker()
	if e != nil {
		return e
	}
	r := hc.Router{Call: hc.ProductionWire, Now: time.Now}
	b := hc.WorkerBarrier{Docker: d, Paths: p.WorkerPaths, Pins: p.WorkerPins}
	gate := func(c context.Context, id, target string) error {
		s, e := st.Load()
		_, first, ge := installedGenesis(i)
		if ge != nil || !first || c.Err() != nil || e != nil || !p.unchanged() || s.Revision != 1 || s.Job != nil || s.Installed != i || s.Highest != i || id != job || target != i.ArtifactSHA256 {
			return errProof
		}
		return nil
	}
	if gate(ctx, job, i.ArtifactSHA256) != nil || ProveBootstrap(ctx, i) != nil || b.ProveAvailable(ctx) != nil {
		return errProof
	}
	g, e := genesis()
	if e != nil || g.Identity != i || d.ProveSingleRuntime(ctx, hc.RuntimeIntent{Old: g.Runtime}, g.Runtime.Seen) != nil {
		return errProof
	}
	// Expensive predecessor seal was checked above; immediately recheck private runtime,
	// exact socket/worker/chain and HTML before the first admission and issuing any grant.
	prove := func(c context.Context) (hc.PrivateAdmission, error) {
		var bad hc.PrivateAdmission
		peerProof := func() error {
			if g.Format == 2 && g.Enrollment != nil {
				return d.ProveForwardGenesisUpdater(c, g.Runtime, p.Origin, *g.Enrollment)
			}
			return d.ProveGenesisUpdater(c, g.Runtime, p.Origin)
		}
		if gate(c, job, i.ArtifactSHA256) != nil || peerProof() != nil || b.Preflight(c) != nil {
			return bad, errProof
		}
		cur, e := anchored(c, d, i)
		if e != nil || cur != g.Runtime {
			return bad, errProof
		}
		wr, e := d.WriterCall(c, cur.Run, cur.Seen, "discover", hc.WriterJob{})
		if e != nil || wr.Fenced || wr.Job != "" || wr.SHA != "" || !wr.OK {
			return bad, errProof
		}
		if sites(c, p.Origin, p.Upstream, g.Admission.LoginSHA, true, "") != nil {
			return bad, errProof
		}
		return g.Admission, nil
	}
	if _, e = prove(ctx); e != nil {
		return e
	}
	v, e := hc.ProductionWire(ctx, gateway.ControlRequest{Protocol: 1, Command: "status"})
	if e != nil || !v.OK || v.Status.Open || v.Status.Epoch != 0 || !hexN(v.Boot, 32) {
		return errProof
	}
	pin := hc.RoutePin{Job: job, Old: i.ArtifactSHA256, Boot: v.Boot, OpenEpoch: 1}
	// Only close our exact observed generation (never rebase a stale boot/epoch).
	hold := func() {
		c, end := context.WithTimeout(context.Background(), 20*time.Second)
		defer end()
		z, e := r.Prepare(c, job, i.ArtifactSHA256)
		if e == nil && z == pin {
			_ = r.FenceAndDrain(c, pin)
		}
	}
	if e = r.BootstrapOpen(ctx, job, i.ArtifactSHA256, prove, gate, hc.PublishAdmissionGrant); e != nil {
		hold()
		return errProof
	}
	if sites(ctx, p.Origin, p.Upstream, g.Admission.LoginSHA, false, p.PublicLoginBeaconSHA) != nil {
		hold()
		return errProof
	}
	if _, e = prove(ctx); e != nil {
		hold()
		return errProof
	}
	v, e = hc.ProductionWire(ctx, gateway.ControlRequest{Protocol: 1, Command: "status"})
	if e != nil || !v.OK || v.Boot != pin.Boot || !v.Status.Open || v.Status.Epoch != 1 || v.Status.ReleaseSHA != i.ArtifactSHA256 {
		hold()
		return errProof
	}
	return nil
}
