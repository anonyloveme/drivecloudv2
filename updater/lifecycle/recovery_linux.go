//go:build linux

package lifecycle

import (
	"context"
	"path/filepath"
	hc "telecloud/updater/hostclient"
	tx "telecloud/updater/transaction"
)

func priorLogin(i tx.Identity) (string, error) {
	g, first, e := installedGenesis(i)
	if e != nil {
		return "", errProof
	}
	if first {
		return g.Admission.LoginSHA, nil
	}
	prior, e := hc.PriorRuntime(i)
	if e != nil {
		return "", errProof
	}
	job := filepath.Base(filepath.Dir(filepath.Dir(prior.Data.Path)))
	if !hexN(job, 32) || prior.Data.Path != filepath.Join(varRoot, "jobs", job, "snapshot", "candidate") {
		return "", errProof
	}
	return hc.OfflineLogin(hc.RuntimeIntent{Job: job, Next: i})
}
func protectedRecovery(ctx context.Context, m *Manager) (Recovery, error) {
	if m == nil || ctx.Err() != nil {
		return nil, errProof
	}
	d := m.H.Docker
	r := &hc.Recovery{Docker: d, Route: m.H.Route, Broker: m.Broker, Store: m.Store, VerifyNoAliases: d.SealNoAliases, VerifyLiveIsolation: d.ProveSingleRuntime}
	r.PrepareOldRestart = func(c context.Context, x hc.RuntimeIntent) error {
		s, e := m.Store.Load()
		if e != nil || s.Job == nil || s.Job.ID != x.Job || s.Job.Phase != tx.RollbackPending || s.Job.Irreversible || s.Installed != x.Old.Identity || !m.Policy.unchanged() || d.SealNoAliases(c, x.Old) != nil {
			return errProof
		}
		if _, e := priorLogin(x.Old.Identity); e != nil {
			return errProof
		}
		g, first, e := installedGenesis(x.Old.Identity)
		if e != nil {
			return errProof
		}
		if first {
			if g.Runtime.Run != x.Old.Run || g.Runtime.DB != x.Old.DB || g.Runtime.Data != x.Old.Data || d.SealBootstrapSource(c, g.Prior, g.PriorVolume.Data, g.PriorVolume.DB) != nil {
				return errProof
			}
		} else {
			b, e := hc.PriorRuntime(x.Old.Identity)
			if e != nil || b.Run != x.Old.Run || b.DB != x.Old.DB || b.Data != x.Old.Data {
				return errProof
			}
		}
		return nil
	}
	r.ExpectedStage = func(c context.Context, x hc.RuntimeIntent, o hc.Observed) (hc.OldStageIdentity, error) {
		i := x.Old.Identity
		if c.Err() != nil || !m.Policy.unchanged() || o.CID != x.Old.Run.CID || o.SpecSHA != x.Old.Run.SpecSHA || o.ArtifactSHA != i.ArtifactSHA256 {
			return hc.OldStageIdentity{}, errProof
		}
		if _, e := priorLogin(i); e != nil {
			return hc.OldStageIdentity{}, e
		}
		return hc.OldStageIdentity{Version: i.Version, Commit: i.Commit, MigrationDigest: m.Policy.SchemaDigest}, nil
	}
	r.ProveOld = func(c context.Context, x hc.RuntimeIntent, o hc.Observed) (hc.PrivateAdmission, error) {
		var fail hc.PrivateAdmission
		login, e := priorLogin(x.Old.Identity)
		if e != nil || !m.Policy.unchanged() {
			return fail, errProof
		}
		v, e := d.BindLiveDB(c, x.Old.Identity, x.Old.Run, x.Old.Data, x.Old.DB)
		if e != nil || v.Seen != o || d.ProveSingleRuntime(c, x, o) != nil || sites(c, m.Policy.Origin, m.Policy.Upstream, login, true, "") != nil {
			return fail, errProof
		}
		return hc.PrivateAdmission{Target: x.Old.Identity.ArtifactSHA256, Upstream: m.Policy.Upstream, LoginSHA: login, AttestationSHA: hash(struct {
			Job   string
			Old   hc.RuntimeBinding
			Login string
		}{x.Job, v, login})}, nil
	}
	r.ProveOldPublic = func(c context.Context, x hc.RuntimeIntent, o hc.Observed) error {
		a, e := r.ProveOld(c, x, o)
		if e != nil || sites(c, m.Policy.Origin, m.Policy.Upstream, a.LoginSHA, false, m.Policy.PublicLoginBeaconSHA) != nil {
			return errProof
		}
		b, e := r.ProveOld(c, x, o)
		if e != nil || b != a {
			return errProof
		}
		return nil
	}
	return r, nil
}
