//go:build linux

package hostclient

import (
	"context"
	"encoding/json"
	"io"
	"reflect"
	"telecloud/backupwire"
	"telecloud/hostbackup"
	tx "telecloud/updater/transaction"
)

type InheritedBackup struct {
	Promotion     BackupPromotion // Review must be empty: this method has no transfer authority.
	Prior         RuntimeIntent
	PriorPin      CandidatePin
	PriorSeen     Observed
	PriorRelease  hostbackup.ReleaseReceipt
	OldPolicy     hostbackup.Policy
	Account, Peer int64
	Kind          string
	Link          hostbackup.ContinuityInput
	// Exact authenticated local scope projection, freshly read from C's private
	// pinned operator using only local SQLite and already authenticated client state.
	CandidateScope func(context.Context, CandidatePin, Observed) (hostbackup.ScopeStamp, error)
	Expected       hostbackup.ScopeStamp
}

func (d *Docker) InheritBackupWithoutTransfer(ctx context.Context, x InheritedBackup) error {
	v := x.Promotion
	if d == nil || ctx == nil || ctx.Err() != nil || v.Store == nil || v.Boundary == nil || v.Review != (ExplicitBackupReview{}) || x.CandidateScope == nil || !x.Expected.Valid() || x.Account != x.Expected.Account || x.Peer != x.Expected.Peer || x.Kind != x.Expected.Kind || !trustedDirectory(backupLedger, 0, true) {
		return ErrRuntime
	}
	caps := v.Pin.Plan.Backup
	next := v.Intent.Next
	prior := v.Intent.Old.Identity
	ver := func() (hostbackup.RootObservation, error) {
		var no hostbackup.RootObservation
		state, e := v.Store.Load()
		if e != nil || state.Job == nil || !state.Job.Irreversible || (state.Job.Phase != tx.ActivatePending && state.Job.Phase != tx.OpenPending) || state.Job.ID != v.Intent.Job || state.Job.Next != next || state.Job.Old != prior || !next.Valid() || !prior.Valid() || prior.Schema != next.Schema || next.Sequence <= prior.Sequence || x.Prior.Next != prior || x.PriorPin.Plan.Job != x.Prior.Job || x.PriorPin.CID != x.PriorSeen.CID || x.PriorSeen != v.Intent.Old.Seen || v.Pin.Plan.Job != v.Intent.Job || !v.Pin.Plan.Private || !caps.Enabled || caps.ArtifactSHA != next.ArtifactSHA256 {
			return no, ErrRuntime
		}
		q, e := LoadCandidatePin(x.Prior.Job, prior.ArtifactSHA256, true)
		if e != nil || !reflect.DeepEqual(q, x.PriorPin) {
			return no, ErrRuntime
		}
		before, e := LoadPromotedRuntime(x.Prior.Job, prior)
		if e != nil || before != v.Intent.Old {
			return no, ErrRuntime
		}
		if !v.Release.Authenticated || !x.PriorRelease.Authenticated || v.Trust.Repository != v.Release.Repository || v.Trust.SignerSHA != v.Release.SignerSHA || v.Release.Repository != x.PriorRelease.Repository || v.Release.SignerSHA != x.PriorRelease.SignerSHA || v.Release.ArtifactSHA != next.ArtifactSHA256 || x.PriorRelease.ArtifactSHA != prior.ArtifactSHA256 || x.OldPolicy.ArtifactSHA != prior.ArtifactSHA256 || x.OldPolicy.ContainerID != x.PriorPin.CID || x.OldPolicy.SpecSHA != x.PriorSeen.SpecSHA || x.OldPolicy.Account != x.Account || x.OldPolicy.Peer != x.Peer || x.OldPolicy.PeerKind != x.Kind || x.Link.NextManifestSHA != next.ManifestSHA256 {
			return no, ErrRuntime
		}
		a := BackupApproval{Account: x.Account, Peer: x.Peer, PeerKind: x.Kind, Chunk: int(caps.ChunkBytes), DatabaseBytes: int64(caps.DBMaxBytes), StageBytes: int64(caps.CapacityBytes)}
		o, e := d.physicalBackupGeneration(ctx, v, a)
		if e != nil {
			return no, e
		}
		cur, e := x.CandidateScope(ctx, v.Pin, v.Seen)
		if e != nil || cur != x.Expected {
			return no, ErrRuntime
		}
		return o, nil
	}
	if x.Link.ExistingScopeSHA != x.Expected.Digest() || x.Link.ObservedScopeSHA != "" {
		return ErrRuntime
	}
	o, e := ver()
	if e != nil {
		return e
	}
	fresh, e := x.CandidateScope(ctx, v.Pin, v.Seen)
	if e != nil || fresh != x.Expected {
		return ErrRuntime
	}
	x.Link.ObservedScopeSHA = fresh.Digest()
	old := hostbackup.RootObservation{Target: x.OldPolicy}
	_, e = hostbackup.CarryQualified(backupLedger, x.PriorPin.Plan.root()+"/backup-policy", v.Pin.Plan.root()+"/backup-policy", 65532, v.Trust, x.PriorRelease, v.Release, old, o, x.Link)
	if e != nil {
		return e
	}
	guard := func(context.Context) error {
		o2, er := ver()
		if er != nil || o2 != o {
			return ErrRuntime
		}
		return nil
	}
	return d.withPrivateBackupPeer(ctx, v.Pin, v.Seen, guard, func(ch io.ReadWriter, g func() bool) error { return backupwire.Arm(ch, g) })
}

// Local-only operator path; contains no URL, external transport or write command.
func (d *Docker) InspectBackupScope(ctx context.Context, p CandidatePin, o Observed) (hostbackup.ScopeStamp, error) {
	var stamp hostbackup.ScopeStamp
	guard := func(context.Context) error {
		n, e := d.ObserveCandidate(ctx, p)
		if e != nil || n != o {
			return ErrRuntime
		}
		return nil
	}
	e := d.withPrivateBackupPeer(ctx, p, o, guard, func(ch io.ReadWriter, g func() bool) error {
		raw, e := backupwire.Inspect(ch, g)
		if e != nil || json.Unmarshal(raw, &stamp) != nil || !stamp.Valid() {
			return ErrRuntime
		}
		return nil
	})
	return stamp, e
}

// Operator-private read used by the pre-maintenance gate. Never produces a write.
func (d *Docker) ReadBackupOperatorState(ctx context.Context, p CandidatePin, o Observed) (string, error) {
	state := ""
	guard := func(context.Context) error {
		v, e := d.ObserveCandidate(ctx, p)
		if e != nil || v != o {
			return ErrRuntime
		}
		return nil
	}
	e := d.withPrivateBackupPeer(ctx, p, o, guard, func(ch io.ReadWriter, g func() bool) error {
		var err error
		state, err = backupwire.State(ch, g)
		return err
	})
	return state, e
}
