//go:build linux

package lifecycle

import (
	"context"
	"net/url"
	up "telecloud/updater"
	"telecloud/updater/admission"
	ae "telecloud/updater/authevidence"
	"telecloud/updater/gateway"
	hc "telecloud/updater/hostclient"
	ht "telecloud/updater/hosttransition"
	tx "telecloud/updater/transaction"
	"time"
)

func routeConfig(p Profile) error {
	var g gateway.GatewayConfigFile
	if decoded(gateway.GatewayConfig, &g) != nil {
		return errProof
	}
	u, e := url.Parse(p.Origin)
	if e != nil || g.Protocol != 1 || g.Host != u.Host || g.Ingress != p.GatewayIngress || g.Upstream != p.Upstream {
		return errProof
	}
	return nil
}
func bootstrapReceipt(ctx context.Context, p Profile, d *hc.Docker, id tx.Identity) (GenesisRuntime, error) {
	z := GenesisRuntime{}
	g, e := genesis()
	if e != nil || g.Identity != id || g.Admission.Upstream != p.Upstream || d.SealBootstrapSource(ctx, g.Prior, g.PriorVolume.Data, g.PriorVolume.DB) != nil {
		return z, errProof
	}
	a, e := anchored(ctx, d, id)
	if e != nil || a != g.Runtime {
		return z, errProof
	}
	// No assumption that predecessor has signed metadata. The enrolled CID,
	// prior file tree, clean exit and the independent worker implementation matter.
	if g.Runtime.Run.Data == g.Prior.Data || g.Runtime.DB == g.PriorVolume.DB || g.Runtime.Data.Dev == g.PriorVolume.Data.Dev && g.Runtime.Data.Ino == g.PriorVolume.Data.Ino {
		return z, errProof
	}
	if sites(ctx, p.Origin, p.Upstream, g.Admission.LoginSHA, true, "") != nil {
		return z, errProof
	}
	return g, nil
}

// Never called implicitly at service launch. The external signed genesis +
// operator bootstrap receipt independently choose exactly one runtime. Normal
// service startup cannot reset an anti-rollback floor.
func ProveBootstrap(c context.Context, id tx.Identity) error {
	p, e := loadProfile()
	if e != nil || routeConfig(p) != nil {
		return errProof
	}
	d, e := hc.NewDocker()
	if e != nil {
		return errProof
	}
	if _, e = bootstrapReceipt(c, p, d, id); e != nil {
		return e
	}
	y, e := hc.ProductionWire(c, gateway.ControlRequest{Protocol: 1, Command: "status"})
	if e != nil || !y.OK || y.Protocol != 1 || !hexN(y.Boot, 32) || y.Status.Open || y.Status.Epoch != 0 || y.Status.ReleaseSHA != "" || y.Status.Active != 0 || y.Status.Realtime != 0 {
		return errProof
	}
	return nil
}
func New(c context.Context, st *tx.DiskStore) (admission.Config, *hc.HostDriver, error) {
	return newDomainFactory(c, st, legacyDomain())
}

// NewDirectRecovery is the only factory passed by the direct9 service entry.
func NewDirectRecovery(c context.Context, st *tx.DiskStore, h *ht.HostAuthority) (admission.Config, *hc.HostDriver, error) {
	if h == nil || h.RequireHost(c, ht.GateFactory) != nil {
		return admission.Config{}, nil, errProof
	}
	return newDomainFactory(c, st, recoveryDomain{kind: 2, host: h})
}
func newDomainFactory(c context.Context, st *tx.DiskStore, dm recoveryDomain) (admission.Config, *hc.HostDriver, error) {
	fail := func() (admission.Config, *hc.HostDriver, error) { return admission.Config{}, nil, errProof }
	if c == nil || st == nil || c.Err() != nil || !dm.allowed(c, ht.GateFactory) {
		return fail()
	}
	p, e := loadProfile()
	if e != nil || routeConfig(p) != nil {
		return fail()
	}
	pol, e := up.LoadTrustedPolicy(etc + "/policy.json")
	if e != nil || pol.UIOrigin != p.Origin || pol.StateDir != varRoot+"/metadata" {
		return fail()
	}
	d, e := dm.docker(c)
	if e != nil {
		return fail()
	}
	if enabled, er := dm.projectionConfigured(c, p, st, pol); er != nil {
		return fail()
	} else if enabled {
		d.MountProjectionProvider = dm.projectionProvider(st)
	}
	a, e := hc.NewArtifactStore()
	if e != nil {
		return fail()
	}
	b := &hc.WorkerBarrier{Docker: d, Paths: p.WorkerPaths, Pins: p.WorkerPins}
	h := &hc.HostDriver{Docker: d, Artifacts: a, Route: hc.Router{Call: hc.ProductionWire, Now: time.Now}, Broker: b, VerifyNoAliases: d.SealNoAliases}
	m := &Manager{domain: dm, Policy: p, Store: st, H: h, Broker: b}
	h.Candidate = m
	m.Recovery, e = protectedRecovery(c, m)
	if e != nil {
		return fail()
	}
	m.Backup, e = protectedBackup(c, m)
	if e != nil {
		return fail()
	}
	current := func(ctx context.Context, i tx.Identity) (hc.RuntimeBinding, error) {
		state, e := st.Load()
		if e != nil || state.Installed != i {
			return hc.RuntimeBinding{}, errProof
		}
		if state.Job != nil && state.Job.Phase == tx.RolledBack {
			rt, e := hc.LoadRestoredRuntime(state.Job.ID, i)
			if e != nil {
				return hc.RuntimeBinding{}, e
			}
			actual, e := d.BindLiveDB(ctx, i, rt.Run, rt.Data, rt.DB)
			if e != nil || actual != rt {
				return hc.RuntimeBinding{}, errProof
			}
			return rt, nil
		}
		direct, e := anchored(ctx, d, i)
		if e == nil {
			return direct, nil
		}
		var initial hc.RuntimeBinding
		g, first, e := installedGenesis(i)
		if e != nil {
			return hc.RuntimeBinding{}, errProof
		}
		if first {
			initial = g.Runtime
		} else {
			var e error
			initial, e = hc.PriorRuntime(i)
			if e != nil {
				return hc.RuntimeBinding{}, errProof
			}
		}
		obs, e := d.Observe(ctx, initial.Run)
		if e != nil {
			return hc.RuntimeBinding{}, errProof
		}
		restored, e := hc.LoadRestoredGeneration(obs, i, st.WasRolledBack)
		if e != nil || restored.Run != initial.Run || restored.DB != initial.DB || restored.Data != initial.Data {
			return hc.RuntimeBinding{}, errProof
		}
		live, e := d.BindLiveDB(ctx, i, restored.Run, restored.Data, restored.DB)
		if e != nil || live != restored {
			return hc.RuntimeBinding{}, errProof
		}
		return live, nil
	}
	h.Current = current
	cfg := admission.Config{RequireApplyRoute: m.requireApplyRoute, RouteOrigin: p.Origin, PolicyFile: etc + "/policy.json", ReadyFor: func(c context.Context, id, n tx.Identity) error {
		b, e := current(c, id)
		if e != nil {
			return errProof
		}
		return m.Preview(c, b, n)
	}, ActorSHA: p.ActorSHA, CredentialSHA: p.CredentialSHA, RateDir: varRoot + "/admission", Current: func(ctx context.Context) (tx.Identity, error) {
		s, e := st.Load()
		if e != nil {
			return tx.Identity{}, errProof
		}
		rt, e := current(ctx, s.Installed)
		if e != nil {
			return tx.Identity{}, errProof
		}
		return rt.Identity, nil
	}, StoppedAuth: func(ctx context.Context, id tx.Identity) (bool, error) {
		s, e := st.Load()
		if e != nil || s.Installed != id {
			return false, errProof
		}
		j := s.Job
		if j != nil && j.ID != "" && j.Old == id && j.Phase == tx.TrialPending && !j.Irreversible {
			_, _, e = h.OldAuth(ctx, j.ID, id)
			return e == nil, e
		}
		return false, nil
	}, AuthEvidence: func(ctx context.Context, id tx.Identity) (ae.Source, error) {
		var no ae.Source
		state, e := st.Load()
		if e != nil || state.Installed != id {
			return no, errProof
		}
		j := state.Job
		if j != nil && j.Old == id && j.Phase == tx.TrialPending && !j.Irreversible {
			v, e := h.OldEvidence(ctx, j.ID, id)
			if e != nil {
				return no, e
			}
			after, e := st.Load()
			if e != nil || after.Revision != state.Revision || after.Installed != id {
				return no, errProof
			}
			return v, nil
		}
		b, e := current(ctx, id)
		if e != nil {
			return no, e
		}
		v, e := d.FreshAuthEvidence(ctx, id, b, false, nil)
		if e != nil {
			return no, e
		}
		after, e := st.Load()
		if e != nil || after.Revision != state.Revision || after.Installed != id {
			return no, errProof
		}
		return v, nil
	}, AuthData: func(ctx context.Context, id tx.Identity) (string, string, error) {
		s, e := st.Load()
		if e != nil || s.Installed != id {
			return "", "", errProof
		}
		if j := s.Job; j != nil && j.Old == id && j.Phase == tx.TrialPending && !j.Irreversible {
			return h.OldAuth(ctx, j.ID, id)
		}
		rt, e := current(ctx, id)
		if e != nil {
			return "", "", errProof
		}
		return d.ResolveAuthData(ctx, id, rt, nil)
	}}
	return cfg, h, nil
}
