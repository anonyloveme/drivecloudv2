//go:build linux

package lifecycle

import (
	"context"
	"telecloud/stageguard"
	hc "telecloud/updater/hostclient"
	tx "telecloud/updater/transaction"
	"time"
)

func (m *Manager) Admission(c context.Context, x hc.RuntimeIntent) (hc.PrivateAdmission, error) {
	a := hc.PrivateAdmission{}
	guard := func(c context.Context) error {
		if !m.Policy.unchanged() {
			return errProof
		}
		s, e := m.Store.Load()
		if e != nil || s.Job == nil {
			return errProof
		}
		if _, e = journal(s, x.Job, x.Old.Identity, x.Next, s.Job.SnapshotSHA256, tx.OpenPending, time.Now()); e != nil {
			return e
		}
		return c.Err()
	}
	if guard(c) != nil {
		return a, errProof
	}
	p, o, e := hc.CandidateIdentity(c, m.H.Docker, x, true)
	if e != nil {
		return a, e
	}
	rr, e := hc.LoadPromotion(x)
	if e != nil || rr.CID != p.CID || rr.Process != o.Process {
		return a, errProof
	}
	_, e = m.stage(c, x, p, o, stageguard.Request{Command: "status"}, true, rr.Boundary, guard)
	if e != nil {
		return a, errProof
	}
	b, e := hc.LoadPromotedRuntime(x.Job, x.Next)
	if e != nil || b.Seen != o {
		return a, errProof
	}
	actual, e := m.H.Docker.BindLiveDB(c, x.Next, b.Run, b.Data, b.DB)
	if e != nil || actual != b {
		return a, errProof
	}
	login, e := hc.OfflineLogin(x)
	if e != nil || sites(c, m.Policy.Origin, m.Policy.Upstream, login, true, "") != nil {
		return a, errProof
	}
	live, e := m.H.Docker.ObserveCandidate(c, p)
	if e != nil || live != o || guard(c) != nil {
		return a, errProof
	}
	proof := hash(struct {
		ID    tx.Identity
		P     hc.CandidatePin
		O     hc.Observed
		R     hc.PromotionReceipt
		B     hc.RuntimeBinding
		Login string
	}{x.Next, p, o, rr, b, login})
	return hc.PrivateAdmission{Target: x.Next.ArtifactSHA256, Upstream: m.Policy.Upstream, LoginSHA: login, AttestationSHA: proof}, nil
}
func (m *Manager) Public(c context.Context, x hc.RuntimeIntent) error {
	a, e := m.Admission(c, x)
	if e != nil || sites(c, m.Policy.Origin, m.Policy.Upstream, a.LoginSHA, false, m.Policy.PublicLoginBeaconSHA) != nil {
		return errProof
	}
	b, e := m.Admission(c, x)
	if e != nil || a != b {
		return errProof
	}
	return nil
}

var _ hc.CandidateLifecycle = (*Manager)(nil)
