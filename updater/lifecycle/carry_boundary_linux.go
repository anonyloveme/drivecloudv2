//go:build linux

package lifecycle

import (
	"context"
	b "telecloud/updater/backuparm"
	hc "telecloud/updater/hostclient"
	tx "telecloud/updater/transaction"
)

// This authority must attest the precise admin Apply traversed the trusted
// external TLS ingress and immutable authenticated job. Never synthesize it
// from an Origin header, a successful anonymous TLS handshake or a policy flag.
type CarryAuthority interface {
	Available(context.Context, tx.Identity) error
	Accepted(context.Context, string, tx.Identity, tx.Identity) error
	Boundary(context.Context, hc.RuntimeIntent, hc.CandidatePin, hc.Observed) (hc.PrivateBackupBoundary, error)
}

func (m *Manager) inheritedEvidence(c context.Context, x hc.RuntimeIntent, p hc.CandidatePin, o hc.Observed) (hc.PrivateBackupBoundary, error) {
	if m.CarryAuthority == nil || m.CarryAuthority.Accepted(c, x.Job, x.Old.Identity, x.Next) != nil {
		return hc.PrivateBackupBoundary{}, errProof
	}
	return m.CarryAuthority.Boundary(c, x, p, o)
}
func (m *Manager) retiredSlot(c context.Context, current hc.RuntimeIntent, slot b.Slot) (string, string, error) {
	st, ok := m.Store.(*tx.DiskStore)
	if !ok {
		return "", "", errProof
	}
	prior, p, o, rr, _, e := m.H.CompletedHistory(st, current.Old.Identity)
	if e != nil || !p.Plan.Backup.Enabled || p.Plan.Backup.StageDev != slot.Dev || p.Plan.Backup.StageInode != slot.Ino || p.Plan.Backup.CapacityBytes != slot.Capacity || o.CID != rr.CID || current.Old.Seen != o || m.H.Docker.ProveRetiredBackupStage(c, prior, current, p) != nil {
		return "", "", errProof
	}
	return prior.Job, hash(struct {
		Prior, Successor string
		Instance         hc.Observed
		Stage            b.Slot
	}{prior.Job, current.Job, o, slot}), nil
}
