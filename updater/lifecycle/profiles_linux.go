//go:build linux

package lifecycle

import (
	"context"
	"telecloud/hostbackup"
	up "telecloud/updater"
	b "telecloud/updater/backuparm"
	hc "telecloud/updater/hostclient"
	ht "telecloud/updater/hosttransition"
	tx "telecloud/updater/transaction"
	"time"
)

type profileRouter struct {
	m     *Manager
	st    *tx.DiskStore
	first *b.Boundary
	later *b.CarryBoundary
}

func (p *profileRouter) Close() {
	if p.first != nil {
		p.first.Close()
	}
	if p.later != nil {
		p.later.Close()
	}
}
func (m *Manager) profileSource(c context.Context, old, next tx.Identity) (approvedCapability, b.CarrySelection, error) {
	var a approvedCapability
	var nilsel b.CarrySelection
	if c == nil || c.Err() != nil || !m.Policy.unchanged() || !old.Valid() || !next.Valid() || old.Schema != next.Schema || old.Sequence >= next.Sequence {
		return a, nilsel, errProof
	}
	g, e := genesis()
	if e != nil {
		return a, nilsel, errProof
	}
	pol, e := up.LoadTrustedPolicy(etc + "/policy.json")
	if e != nil {
		return a, nilsel, e
	}
	if m.domain.kind == 2 {
		var scope *ht.FirstB9ScopeAuthority
		a, scope, e = m.domain.capability(c, m.Policy, g.Identity, pol)
		if e != nil || scope == nil || old == g.Identity && !scope.CurrentFirstB(c, next) {
			return approvedCapability{}, nilsel, errProof
		}
		if old != g.Identity {
			st, ok := m.Store.(*tx.DiskStore)
			if !ok {
				return approvedCapability{}, nilsel, errProof
			}
			state, er := st.Load()
			if er != nil || state.Installed != old || !projectionStateAccepted(state, scope.Base(), scope.Target(), func(i tx.Identity) (tx.Identity, string, error) { return completedProjectionParent(st, i) }) {
				return approvedCapability{}, nilsel, errProof
			}
		}
	} else if m.domain.kind == 1 {
		var extended bool
		a, extended, e = capabilityFor(m.Policy, g.Identity)
		if e != nil || a.Format != 1 || a.Repository != pol.Repository || a.Channel != pol.Channel || a.SignerSHA != trustKey(pol.PublicKey) || !hexN(a.SignerSHA, 64) || !a.FirstB.Valid() || (!firstBackupVersion(g.Identity, a.FirstB) && !extended) || a.FirstB.Schema != old.Schema || !hexN(a.PoolID, 32) || !hexN(a.PoolSHA, 64) || !hexN(a.ScopeSealSHA, 64) || !hexN(a.PrivilegesSHA, 64) || !hexN(a.BackupABISHA, 64) {
			return a, nilsel, errProof
		}
	} else {
		return approvedCapability{}, nilsel, errProof
	}
	first, e := classifyGenesis(old, g.Identity)
	if e != nil {
		return a, nilsel, errProof
	}
	if first {
		if next != a.FirstB {
			return a, nilsel, errProof
		}
	} else if old.Sequence < a.FirstB.Sequence || old.Sequence == a.FirstB.Sequence && old != a.FirstB {
		return a, nilsel, errProof
	}
	v, _, e := selected(pol, old, next, time.Now())
	if e != nil {
		return a, nilsel, e
	}
	priv, abi, ok := profileClaim(v.Manifest().Notes)
	if !ok || priv != a.PrivilegesSHA || abi != a.BackupABISHA {
		return a, nilsel, errProof
	}
	return a, b.CarrySelection{Target: next, PoolID: a.PoolID, PoolSHA: a.PoolSHA, Repository: a.Repository, SignerSHA: a.SignerSHA, PrivilegesSHA: priv, BackupABISHA: abi}, nil
}
func (p *profileRouter) track(c context.Context, n tx.Identity) (bool, b.CarrySelection, error) {
	s, e := p.st.Load()
	if e != nil {
		return false, b.CarrySelection{}, e
	}
	_, sel, e := p.m.profileSource(c, s.Installed, n)
	if e != nil {
		return false, sel, e
	}
	_, first, e := installedGenesis(s.Installed)
	return first, sel, e
}
func (p *profileRouter) Preview(c context.Context, n tx.Identity) error {
	first, sel, e := p.track(c, n)
	if e != nil {
		return e
	}
	if first {
		if p.first.VerifyBootstrapPool(c, n, sel) != nil {
			return errProof
		}
		return p.first.Preview(c, n)
	}
	return p.later.Preview(c, n)
}
func (p *profileRouter) Preflight(c context.Context, n tx.Identity) error {
	first, sel, e := p.track(c, n)
	if e != nil {
		return e
	}
	if first {
		if p.first.VerifyBootstrapPool(c, n, sel) != nil {
			return errProof
		}
		return p.first.Preflight(c, n)
	}
	return p.later.Preflight(c, n)
}
func (p *profileRouter) PreparePrivate(c context.Context, x hc.RuntimeIntent) (hc.CandidateBackupCaps, error) {
	_, first, e := installedGenesis(x.Old.Identity)
	if e != nil {
		return hc.CandidateBackupCaps{}, errProof
	}
	if first {
		return p.first.PreparePrivate(c, x)
	}
	return p.later.PreparePrivate(c, x)
}
func (p *profileRouter) AfterPromotion(c context.Context, x hc.RuntimeIntent, pin hc.CandidatePin, o hc.Observed, r hc.PromotionReceipt) error {
	_, first, e := installedGenesis(x.Old.Identity)
	if e != nil {
		return errProof
	}
	if first {
		return p.first.AfterPromotion(c, x, pin, o, r)
	}
	return p.later.AfterPromotion(c, x, pin, o, r)
}
func newProfiles(m *Manager, st *tx.DiskStore, cfg b.Config) (BackupBoundary, error) {
	var first *b.Boundary
	var e error
	switch m.domain.kind {
	case 1:
		first, e = b.New(cfg)
	case 2:
		first, e = b.NewDirect(cfg, m.domain.host)
	default:
		return nil, errProof
	}
	if e != nil {
		return nil, e
	}
	r := &profileRouter{m: m, st: st, first: first}
	prior := func(c context.Context, id tx.Identity) (hc.RuntimeIntent, hc.CandidatePin, hc.Observed, hc.PromotionReceipt, error) {
		x, p, o, rr, _, e := m.H.CompletedHistory(st, id)
		return x, p, o, rr, e
	}
	signature := func(c context.Context, id tx.Identity) (hostbackup.Trust, hostbackup.ReleaseReceipt, error) {
		var t hostbackup.Trust
		var rr hostbackup.ReleaseReceipt
		pol, e := up.LoadTrustedPolicy(etc + "/policy.json")
		if e != nil || c.Err() != nil {
			return t, rr, errProof
		}
		s, e := st.Load()
		if e != nil {
			return t, rr, e
		}
		if s.Installed == id {
			_, _, _, _, a, e := m.H.CompletedHistory(st, id)
			if e != nil {
				return t, rr, e
			}
			if _, e = verifiedTarget(pol, a.Old, id, a.Envelope, time.Unix(a.Observed, 0)); e != nil {
				return t, rr, e
			}
		} else {
			if s.Job == nil || s.Job.Next != id || !s.Job.Irreversible || s.Job.Phase != tx.ActivatePending {
				return t, rr, errProof
			}
			if _, _, e = selected(pol, s.Installed, id, time.Now()); e != nil {
				return t, rr, e
			}
		}
		t = hostbackup.Trust{Repository: pol.Repository, SignerSHA: trustKey(pol.PublicKey)}
		rr = hostbackup.ReleaseReceipt{Repository: t.Repository, SignerSHA: t.SignerSHA, ArtifactSHA: id.ArtifactSHA256, Authenticated: true}
		return t, rr, nil
	}
	ns := b.NoSendRuntime{Docker: m.H.Docker, Store: st, Previous: prior, Signed: signature, Evidence: m.inheritedEvidence}
	carryConfig := b.CarryConfig{Daemon: approvedDockerMountPeer, HostMount: cfg.HostMount, ObservePrior: func(ctx context.Context, f b.CarryFacts) (b.CarryFacts, error) {
		v, e := ns.PinCurrentQualification(ctx, f)
		if e != nil || !v.PreviousArmed {
			return v, e
		}
		s, e := st.Load()
		if e != nil || s.Installed != v.Current.Identity || m.CarryAuthority == nil {
			return v, errProof
		}
		if s.Job != nil && s.Job.Old == s.Installed && s.Job.Phase == tx.Preparing {
			if m.CarryAuthority.Accepted(ctx, s.Job.ID, s.Installed, s.Job.Next) != nil {
				return v, errProof
			}
		} else {
			if m.CarryAuthority.Available(ctx, s.Installed) != nil {
				return v, errProof
			}
		}
		return v, nil
	}, Rebind: ns, Resolve: func(c context.Context, id tx.Identity) (b.CarrySelection, error) {
		s, e := st.Load()
		if e != nil {
			return b.CarrySelection{}, e
		}
		_, sel, e := m.profileSource(c, s.Installed, id)
		return sel, e
	}, Before: func(c context.Context, sel b.CarrySelection, pool b.Pool) (b.CarryFacts, error) {
		var fail b.CarryFacts
		s, e := st.Load()
		if e != nil {
			return fail, e
		}
		rt, e := m.H.Current(c, s.Installed)
		if e != nil {
			return fail, e
		}
		x, p, o, rr, a, e := m.H.CompletedHistory(st, s.Installed)
		if e != nil || rt.Seen != o || rt.Identity != x.Next || !p.Plan.Backup.Enabled {
			return fail, errProof
		}
		pol, e := up.LoadTrustedPolicy(etc + "/policy.json")
		if e != nil {
			return fail, e
		}
		v, e := verifiedTarget(pol, a.Old, a.Next, a.Envelope, time.Unix(a.Observed, 0))
		if e != nil {
			return fail, e
		}
		priv, abi, ok := profileClaim(v.Manifest().Notes)
		hp, e := hc.ReadProfileHistory(x.Job, x.Next)
		if e != nil || !ok || hp.PoolID != sel.PoolID || hp.PoolSHA != sel.PoolSHA || priv != hp.PrivilegesSHA || abi != hp.ABISHA || hp.ScopeSHA != pool.ScopeSealSHA {
			return fail, errProof
		}
		bd := p.Plan.Backup
		ix := -1
		for k, slot := range pool.Slots {
			if bd.StageDev == slot.Dev && bd.StageInode == slot.Ino && bd.CapacityBytes == slot.Capacity {
				if ix != -1 {
					return fail, errProof
				}
				ix = k
			}
		}
		if ix < 0 || bd.DBMaxBytes != pool.DBMax || bd.WALReserveBytes != pool.WALReserve || bd.ChunkBytes != pool.Chunk || p.Plan.ArtifactSHA != s.Installed.ArtifactSHA256 {
			return fail, errProof
		}
		f := b.CarryFacts{Current: rt, PreviousJob: x.Job, InstalledStageDev: bd.StageDev, InstalledStageIno: bd.StageInode, AnchorFromInstalledPolicySHA: hp.PoolSHA, ScopeSealSHA: hp.ScopeSHA, PrivilegesSHA: priv, BackupABISHA: abi, LocalProfileEvidenceSHA: hash(struct {
			History   hc.ProfileHistory
			Live      hc.RuntimeBinding
			Signed    tx.Identity
			Promotion hc.PromotionReceipt
		}{hp, rt, s.Installed, rr}), PreviousSlot: uint8(ix), NextSlot: uint8(1 - ix), PreviousBackupEnabled: true}
		_, first, e := installedGenesis(x.Old.Identity)
		if e != nil {
			return fail, errProof
		}
		if !first {
			j, d, e := m.retiredSlot(c, x, pool.Slots[1-ix])
			if e != nil {
				return fail, e
			}
			f.RetiredJob = j
			f.RetirementReceiptSHA = d
		}
		return f, nil
	}}
	var carry *b.CarryBoundary
	switch m.domain.kind {
	case 1:
		carry, e = b.NewCarry(carryConfig)
	case 2:
		carry, e = b.NewDirectCarry(carryConfig, m.domain.host)
	default:
		e = errProof
	}
	if e != nil {
		first.Close()
		return nil, e
	}
	r.later = carry
	return r, nil
}
