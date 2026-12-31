//go:build linux

package lifecycle

import (
	"context"
	"encoding/json"
	"path/filepath"
	"telecloud/releaseprobe"
	"telecloud/stageguard"
	hc "telecloud/updater/hostclient"
	tx "telecloud/updater/transaction"
	"time"
)

type Recovery interface {
	Restore(context.Context, hc.RuntimeIntent, tx.Phase) error
	Quarantine(context.Context, hc.RuntimeIntent) error
}
type BackupBoundary interface {
	Close()
	Preview(context.Context, tx.Identity) error
	// Capability must be provisioned and independently tested BEFORE service interruption.
	Preflight(context.Context, tx.Identity) error
	PreparePrivate(context.Context, hc.RuntimeIntent) (hc.CandidateBackupCaps, error)
	AfterPromotion(context.Context, hc.RuntimeIntent, hc.CandidatePin, hc.Observed, hc.PromotionReceipt) error
}
type Manager struct {
	domain         recoveryDomain
	Policy         Profile
	Store          tx.Store
	H              *hc.HostDriver
	Broker         *hc.WorkerBarrier
	Recovery       Recovery
	CarryAuthority CarryAuthority
	Backup         BackupBoundary
}

func (m *Manager) ReleaseTransient(job string) {
	if m.Backup != nil {
		m.Backup.Close()
	}
}
func (m *Manager) Preview(c context.Context, b hc.RuntimeBinding, n tx.Identity) error {
	bound, e := protectedBackup(c, m)
	if e != nil {
		return e
	}
	defer bound.Close()
	private := *m
	private.Backup = bound
	if e := private.platformReady(c, b, n); e != nil {
		return e
	}
	return bound.Preview(c, n)
}
func (m *Manager) platformReady(c context.Context, b hc.RuntimeBinding, n tx.Identity) error {
	if c.Err() != nil || m.H == nil || m.H.Docker == nil || m.Store == nil || m.Recovery == nil || m.Broker == nil || !m.Policy.unchanged() || !b.Identity.Valid() || !n.Valid() || b.Identity.Schema != n.Schema || m.Broker.Preflight(c) != nil {
		return errProof
	}
	if _, e := hc.SocketPin(); e != nil {
		return errProof
	}
	if _, _, e := m.domain.gold(c, m.Policy, false, false); e != nil {
		return errProof
	}
	if _, _, e := m.domain.gold(c, m.Policy, true, false); e != nil {
		return errProof
	}
	if m.Backup == nil {
		return errProof
	}
	if _, _, e := m.domain.gold(c, m.Policy, true, true); e != nil {
		return errProof
	}
	return nil
}
func (m *Manager) Preflight(c context.Context, b hc.RuntimeBinding, n tx.Identity) error {
	if e := m.platformReady(c, b, n); e != nil {
		return e
	}
	return m.Backup.Preflight(c, n)
}
func (m *Manager) state(x hc.RuntimeIntent, p tx.SnapshotProof, phase tx.Phase) (string, error) {
	s, e := m.Store.Load()
	if e != nil {
		return "", errProof
	}
	return journal(s, x.Job, x.Old.Identity, x.Next, hash(p), phase, time.Now())
}
func (m *Manager) hold(c context.Context, x hc.RuntimeIntent, p tx.SnapshotProof, phase tx.Phase, broker bool) error {
	if !m.Policy.unchanged() || !p.OK(x.Old.Identity) || m.H.Artifacts.Check(x.Artifact, x.Next) != nil {
		return errProof
	}
	if _, e := m.state(x, p, phase); e != nil {
		return e
	}
	return m.H.ProveClosedOriginal(c, x, broker)
}
func (m *Manager) plan(c context.Context, x hc.RuntimeIntent, private bool) (hc.CandidatePlan, error) {
	z, e := hc.CandidateDataPin(x, private)
	if e != nil {
		return hc.CandidatePlan{}, e
	}
	p := hc.CandidatePlan{Job: x.Job, Image: m.Policy.Image, Original: x.Old.Data.Path, Control: hc.PredictedControl(x, private), ArtifactSHA: x.Next.ArtifactSHA256, NetworkID: m.Policy.OfflineNetwork, Bytes: x.Next.ArtifactBytes, DataDevice: z.Dev, DataInode: z.Ino, Private: private}
	if private {
		p.NetworkID = m.Policy.PrivateNetwork
		p.LoopbackPort = localPort(m.Policy.Upstream)
		p.DenyCIDRs = m.Policy.DenyCIDRs
		p.DenyHosts = m.Policy.DenyHosts
		p.PublicOrigin = m.Policy.Origin
		socket, e := hc.SocketPin()
		if e != nil {
			return hc.CandidatePlan{}, e
		}
		p.UpdatePeerDevice = socket.Dev
		p.UpdatePeerInode = socket.Ino
		p.Backup, e = m.Backup.PreparePrivate(c, x)
		if e != nil {
			return hc.CandidatePlan{}, errProof
		}
	}
	body, sha, e := m.domain.gold(c, m.Policy, private, p.Backup.Enabled)
	if e != nil {
		return hc.CandidatePlan{}, e
	}
	return hc.RenderCandidateSpec(p, body, sha)
}
func (m *Manager) Trial(c context.Context, x hc.RuntimeIntent, s tx.SnapshotProof) error {
	guard := func(c context.Context) error { return m.hold(c, x, s, tx.TrialPending, true) }
	if guard(c) != nil || hc.InitCandidateControls(x) != nil || hc.CheckDormantClone(c, x, s, false, guard) != nil {
		return errProof
	}
	p, e := m.plan(c, x, false)
	if e != nil {
		return e
	}
	_, _, e = m.H.Docker.CreateStartFenced(c, p, guard)
	return e
}
func (m *Manager) Probe(c context.Context, x hc.RuntimeIntent, s tx.SnapshotProof) (tx.Health, error) {
	guard := func(c context.Context) error { return m.hold(c, x, s, tx.TrialPending, true) }
	return m.probe(c, x, s, guard)
}
func (m *Manager) probe(c context.Context, x hc.RuntimeIntent, s tx.SnapshotProof, guard hc.CandidateCheck) (tx.Health, error) {
	pin, obs, e := hc.CandidateIdentity(c, m.H.Docker, x, false)
	if e != nil || guard(c) != nil {
		return tx.Health{}, errProof
	}
	nonce, e := fresh()
	if e != nil {
		return tx.Health{}, e
	}
	q := releaseprobe.Request{Protocol: 1, Job: x.Job, ArtifactSHA: x.Next.ArtifactSHA256, SnapshotSHA: hash(s), Nonce: nonce}
	raw, _ := json.Marshal(q)
	body, e := m.H.Docker.CandidateControl(c, pin, obs, "trial-status", raw, guard)
	if e != nil {
		return tx.Health{}, e
	}
	hh, e := offlineReply(body, q, x.Next, m.Policy.SchemaDigest, pin.Plan.DataDevice, pin.Plan.DataInode)
	var resp releaseprobe.Response
	if e != nil || !fixed(body, &resp) || hc.BindOfflineLogin(x, pin, resp.LoginSHA) != nil {
		return tx.Health{}, errProof
	}
	return hh, nil
}
func (m *Manager) Activate(c context.Context, x hc.RuntimeIntent, s tx.SnapshotProof) error {
	guard := func(c context.Context) error { return m.hold(c, x, s, tx.ActivatePending, true) }
	if guard(c) != nil {
		return errProof
	}
	if _, e := m.probe(c, x, s, guard); e != nil {
		return e
	}
	if m.H.Docker.FinishAcceptedTrial(c, x, guard) != nil || hc.CheckDormantClone(c, x, s, true, guard) != nil {
		return errProof
	}
	trial, e := hc.LoadCandidatePin(x.Job, x.Next.ArtifactSHA256, false)
	if e != nil {
		return e
	}
	sealed := func(c context.Context) error {
		if guard(c) != nil {
			return errProof
		}
		return m.H.Docker.SealCandidate(c, trial)
	}
	p, e := m.plan(c, x, true)
	if e != nil {
		return e
	}
	pin, obs, e := m.H.Docker.CreateStartExclusive(c, x, p, sealed)
	if e != nil {
		return e
	}
	return m.singlePrivate(c, x, pin, obs)
}
func (m *Manager) singlePrivate(c context.Context, x hc.RuntimeIntent, p hc.CandidatePin, o hc.Observed) error {
	if !p.Plan.Private || p.CID != o.CID || p.Plan.Job != x.Job || p.Plan.ArtifactSHA != x.Next.ArtifactSHA256 {
		return errProof
	}
	rt, e := hc.CandidateRuntime(c, m.H.Docker, x, p, o)
	if e != nil {
		return errProof
	}
	return m.H.Docker.ProveSingleRuntime(c, hc.RuntimeIntent{Old: rt}, o)
}
func stageID(m *Manager, x hc.RuntimeIntent) stageguard.Identity {
	return stageguard.Identity{Version: x.Next.Version, Commit: x.Next.Commit, MigrationDigest: m.Policy.SchemaDigest}
}
func (m *Manager) stage(c context.Context, x hc.RuntimeIntent, p hc.CandidatePin, o hc.Observed, q stageguard.Request, positive bool, boundary string, guard hc.CandidateCheck) (stageguard.Status, error) {
	raw, _ := json.Marshal(q)
	r, e := m.H.Docker.CandidateControl(c, p, o, "stage-"+q.Command, raw, guard)
	if e != nil {
		return stageguard.Status{}, e
	}
	return stageReply(r, stageID(m, x), positive, boundary)
}
func (m *Manager) Private(c context.Context, x hc.RuntimeIntent, s tx.SnapshotProof) error {
	p, o, e := hc.CandidateIdentity(c, m.H.Docker, x, true)
	if e != nil {
		return e
	}
	trial, e := hc.LoadCandidatePin(x.Job, x.Next.ArtifactSHA256, false)
	if e != nil {
		return e
	}
	// Do not re-enter broker flock from a proof invoked INSIDE Release().
	guard := func(c context.Context) error {
		if m.hold(c, x, s, tx.ActivatePending, false) != nil {
			return errProof
		}
		return m.H.Docker.SealCandidate(c, trial)
	}
	if guard(c) != nil {
		return errProof
	}
	j := hc.WriterJob{ID: x.Job, ArtifactSHA: x.Next.ArtifactSHA256}
	if m.Broker.ProveFrozen(c, j) != nil {
		return errProof
	}
	// Nonmutating status can be retried during private startup. The promote RPC may NOT.
	var before stageguard.Status
	deadline, done := context.WithTimeout(c, 120*time.Second)
	defer done()
	for {
		before, e = m.stage(deadline, x, p, o, stageguard.Request{Command: "status"}, false, "", guard)
		if e == nil {
			break
		}
		select {
		case <-deadline.Done():
			return errProof
		case <-time.After(time.Second):
		}
	}
	// Broker is opened only for the observed irreversible private generation,
	// behind closed public ingress AND an exact persistent application gate.
	op, e := hc.PrivateOptions(p)
	if e != nil {
		return e
	}
	beforeAdmission := func(c context.Context) error {
		if guard(c) != nil || m.singlePrivate(c, x, p, o) != nil {
			return errProof
		}
		live, e := m.H.Docker.ObserveCandidate(c, p)
		if e != nil || live != o {
			return errProof
		}
		w, e := m.H.Docker.WriterCall(c, op, o, "status", j)
		if e != nil || !w.Fenced || w.Active != 0 || w.Job != j.ID || w.SHA != j.ArtifactSHA {
			return errProof
		}
		return nil
	}
	if m.Broker.Release(c, j, beforeAdmission) != nil {
		return errProof
	}
	if m.Broker.ProveReleasedAvailable(c, j) != nil || beforeAdmission(c) != nil {
		return errProof
	}
	checked, e := m.stage(c, x, p, o, stageguard.Request{Command: "status"}, false, "", guard)
	if e != nil || checked.Challenge != before.Challenge {
		return errProof
	}
	boundary, e := m.state(x, s, tx.ActivatePending)
	if e != nil {
		return e
	}
	v := hc.PromotionReceipt{Job: x.Job, Artifact: x.Next.ArtifactSHA256, CID: p.CID, Process: o.Process, Challenge: checked.Challenge, Boundary: boundary}
	if hc.SavePromotion(x, v) != nil {
		return errProof
	}
	approve := func(c context.Context) error {
		persisted, e := hc.LoadPromotion(x)
		if e != nil || persisted != v || beforeAdmission(c) != nil {
			return errProof
		}
		return m.Broker.ProveReleasedAvailable(c, j)
	}
	_, e = m.stage(c, x, p, o, stageguard.Request{Command: "promote", Identity: stageID(m, x), Challenge: v.Challenge, ExternalBoundarySHA: v.Boundary}, true, v.Boundary, approve)
	if e != nil {
		return errProof
	}
	_, e = m.stage(c, x, p, o, stageguard.Request{Command: "status"}, true, v.Boundary, guard)
	if e != nil {
		return errProof
	}
	if _, e = m.H.Docker.WriterCall(c, op, o, "release", j); e != nil {
		return errProof
	}
	if m.Backup.AfterPromotion(c, x, p, o, v) != nil {
		return errProof
	}
	rt, e := hc.CandidateRuntime(c, m.H.Docker, x, p, o)
	if e != nil || rt.Data.Path != filepath.Join("/var/lib/drivecloud-updater/jobs", x.Job, "snapshot", "candidate") || hc.SavePromotedRuntime(x, rt) != nil || hc.StoreCurrentIndex(x.Job, x.Next) != nil {
		return errProof
	}
	return nil
}
func (m *Manager) Restore(c context.Context, x hc.RuntimeIntent, phase tx.Phase) error {
	return m.Recovery.Restore(c, x, phase)
}
func (m *Manager) Quarantine(c context.Context, x hc.RuntimeIntent) error {
	return m.Recovery.Quarantine(c, x)
}
