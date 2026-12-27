//go:build linux

package lifecycle

import (
	"context"
	"path/filepath"
	"telecloud/hostbackup"
	hc "telecloud/updater/hostclient"
	tx "telecloud/updater/transaction"
)

// requireApplyRoute never substitutes ordinary HTTPS status for a user's
// authenticated request. For a stopped B, read only its identical, still-sealed
// installation and root-owned positive prior qualification. An empty policy is
// unqualified only for a positively known owner directory and retired/ready B.
func (m *Manager) requireApplyRoute(ctx context.Context, old, next tx.Identity) (bool, error) {
	if ctx == nil || ctx.Err() != nil || !old.Valid() || !next.Valid() || old.Sequence >= next.Sequence || old.Schema != next.Schema {
		return true, errProof
	}
	st, ok := m.Store.(*tx.DiskStore)
	if !ok {
		return true, errProof
	}
	s, e := st.Load()
	if e != nil || s.Installed != old {
		return true, errProof
	}
	if old.Sequence == 1 {
		a, e := genesis()
		if e != nil || a.Identity != old || old.Version != "2.0.0" {
			return true, errProof
		}
		return false, nil
	}
	x, p, o, rr, _, e := m.H.CompletedHistory(st, old)
	if e != nil || !p.Plan.Private || !p.Plan.Backup.Enabled || p.CID != o.CID || rr.Process != o.Process || rr.Artifact != old.ArtifactSHA256 {
		return true, errProof
	}
	dir := filepath.Join(varRoot, "jobs", x.Job, "backup-policy")
	if !hc.MatchPolicyDirectory(dir, p.Plan.Backup.PolicyDev, p.Plan.Backup.PolicyInode) {
		return true, errProof
	}
	unarmed := hostbackup.NoPriorBackupGrant(dir)
	if !unarmed {
		policy, _, _, e := hostbackup.ReadCarrySource(dir)
		if e != nil || policy.ArtifactSHA != old.ArtifactSHA256 || policy.ContainerID != p.CID {
			return true, errProof
		}
	}
	j := s.Job
	if j != nil && j.Old == old && j.Next == next && j.Phase == tx.TrialPending && !j.Irreversible {
		if _, e = m.H.OldEvidence(ctx, j.ID, old); e != nil {
			return true, e
		}
	} else {
		rt, e := m.H.Current(ctx, old)
		if e != nil || rt.Seen != o {
			return true, errProof
		}
		v, e := m.H.Docker.ReadBackupOperatorState(ctx, p, o)
		if e != nil || unarmed && v != "ready" || !unarmed && v != "armed" {
			return true, errProof
		}
	}
	after, e := st.Load()
	if e != nil || after.Revision != s.Revision || after.Installed != old || hostbackup.NoPriorBackupGrant(dir) != unarmed {
		return true, errProof
	}
	return !unarmed, nil
}
