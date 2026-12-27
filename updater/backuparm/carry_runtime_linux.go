//go:build linux

package backuparm

import (
	"context"
	"path/filepath"
	"telecloud/hostbackup"
	hc "telecloud/updater/hostclient"
	tx "telecloud/updater/transaction"
)

// Signed returns already validated canonical release envelope receipts, never
// booleans or signing identities populated by the UI. Previous resolves only
// the actual prior installed generation from the canonical root index/journal.
type NoSendRuntime struct {
	Docker   *hc.Docker
	Store    *tx.DiskStore
	Evidence hc.BackupBoundaryReader
	Signed   func(context.Context, tx.Identity) (hostbackup.Trust, hostbackup.ReleaseReceipt, error)
	Previous func(context.Context, tx.Identity) (hc.RuntimeIntent, hc.CandidatePin, hc.Observed, hc.PromotionReceipt, error)
}

func (s NoSendRuntime) previous(ctx context.Context, cf CarryFacts) (hc.RuntimeIntent, hc.CandidatePin, hc.Observed, hostbackup.Policy, string, string, error) {
	var x hc.RuntimeIntent
	var p hc.CandidatePin
	var o hc.Observed
	var old hostbackup.Policy
	if s.Docker == nil || s.Previous == nil {
		return x, p, o, old, "", "", ErrUnavailable
	}
	x, p, o, r, e := s.Previous(ctx, cf.Current.Identity)
	if e != nil || x.Job != cf.PreviousJob || x.Next != cf.Current.Identity || p.CID != o.CID || o != cf.Current.Seen || p.Plan.Job != x.Job || r.CID != o.CID || r.Job != x.Job || !p.Plan.Backup.Enabled || p.Plan.Backup.StageDev != cf.InstalledStageDev || p.Plan.Backup.StageInode != cf.InstalledStageIno {
		return x, p, o, old, "", "", ErrUnavailable
	}
	dir := filepath.Join(jobsBase, x.Job, "backup-policy")
	old, h, nonce, e := hostbackup.ReadCarrySource(dir)
	if e != nil || old.ContainerID != p.CID || old.ArtifactSHA != x.Next.ArtifactSHA256 || old.SpecSHA != o.SpecSHA {
		return x, p, o, old, "", "", ErrUnavailable
	}
	return x, p, o, old, h, nonce, nil
}

// PinCurrentQualification must be called during preflight, while prior process
// still has its authenticated session. No Telegram network call; inspect uses
// local pinned main-client identity and a read-only backup-control transaction.
func (s NoSendRuntime) PinCurrentQualification(ctx context.Context, f CarryFacts) (CarryFacts, error) {
	if s.Previous == nil || s.Docker == nil {
		return f, ErrUnavailable
	}
	px, pp, po, pr, e := s.Previous(ctx, f.Current.Identity)
	if e != nil || px.Next != f.Current.Identity || px.Job != f.PreviousJob || po != f.Current.Seen || pp.CID != po.CID || pr.CID != po.CID {
		return f, ErrUnavailable
	}
	state, e := s.Docker.ReadBackupOperatorState(ctx, pp, po)
	if e != nil {
		return f, e
	}
	if state == "ready" {
		if f.PreviousArmed || !hostbackup.NoPriorBackupGrant(filepath.Join(jobsBase, px.Job, "backup-policy")) {
			return f, ErrUnavailable
		}
		return f, nil
	}
	if state != "armed" {
		return f, ErrUnavailable
	}
	f.PreviousArmed = true
	_, p, o, old, h, n, e := s.previous(ctx, f)
	if e != nil {
		return f, e
	}
	q, e := s.Docker.InspectBackupScope(ctx, p, o)
	if e != nil || !q.Valid() || q.Account != old.Account || q.Kind != old.PeerKind || q.Peer != old.Peer {
		return f, ErrUnavailable
	}
	f.PastScope = q
	f.PreviousPolicySHA = h
	f.OriginNonce = n
	return f, nil
}
func (s NoSendRuntime) CarryQualified(ctx context.Context, pool Pool, f CarryFacts, x hc.RuntimeIntent, p hc.CandidatePin, o hc.Observed, r hc.PromotionReceipt) error {
	if !f.PreviousArmed || !f.PastScope.Valid() || s.Signed == nil || s.Store == nil || s.Evidence == nil || x.Old != f.Current || r.CID != p.CID || r.Job != x.Job || r.Process != o.Process || r.Artifact != x.Next.ArtifactSHA256 {
		return ErrUnavailable
	}
	oldx, oldpin, oldseen, old, hash, nonce, e := s.previous(ctx, f)
	if e != nil || hash != f.PreviousPolicySHA || nonce != f.OriginNonce {
		return ErrUnavailable
	}
	t, rel, e := s.Signed(ctx, x.Next)
	if e != nil {
		return e
	}
	ot, prev, e := s.Signed(ctx, x.Old.Identity)
	if e != nil || t != ot || t.Repository != pool.Repository || t.SignerSHA != pool.SignerSHA {
		return ErrUnavailable
	}
	v := hc.BackupPromotion{Intent: x, Pin: p, Seen: o, Store: s.Store, Trust: t, Release: rel, Boundary: s.Evidence}
	link := hostbackup.ContinuityInput{AnchorSHA: f.AnchorFromInstalledPolicySHA, ScopeSealSHA: f.ScopeSealSHA, ExistingScopeSHA: f.PastScope.Digest(), ObservedScopeSHA: "", PreviousPolicySHA: hash, InitialNonce: nonce, NextManifestSHA: x.Next.ManifestSHA256, PolicyMatchSHA: f.LocalProfileEvidenceSHA}
	return s.Docker.InheritBackupWithoutTransfer(ctx, hc.InheritedBackup{Promotion: v, Prior: oldx, PriorPin: oldpin, PriorSeen: oldseen, PriorRelease: prev, OldPolicy: old, Account: f.PastScope.Account, Peer: f.PastScope.Peer, Kind: f.PastScope.Kind, Expected: f.PastScope, Link: link, CandidateScope: s.Docker.InspectBackupScope})
}
