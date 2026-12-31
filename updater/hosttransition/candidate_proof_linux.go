//go:build linux

package hosttransition

import (
	"context"
	"telecloud/updater/forwardanchor"
	"time"
)

// privateCandidate is an exact protected candidate/history and ongoing live-host
// observation. It is deliberately NOT HostAuthority: D transition exclusions,
// protected state/actor profile and C scope must still be composed before any
// runtime permission is granted. No exported constructor or callback.
type privateCandidate struct {
	observation *protectedObservation
	proc        *procGuard
	anchor      forwardanchor.Inspection
	pair        PairInspection
	journal     journalFrame
	subject     *operatorSupervisor
}

func (c *privateCandidate) close() {
	if c == nil {
		return
	}
	if c.observation != nil {
		c.observation.Close()
	}
	if c.subject != nil {
		c.subject.close()
	}
	if c.proc != nil {
		c.proc.close()
	}
}
func fixedHeld(o *protectedObservation, path string) *protectedFile {
	for _, p := range o.files {
		if p.path == path {
			return p
		}
	}
	return nil
}
func anchoredCompletion(o *protectedObservation, a forwardanchor.Inspection) bool {
	if o == nil {
		return false
	}
	r := o.completion
	f := a.Record()
	return f.Target == base2() && f.TargetEnvelopeSHA == base2EnvelopeSHA &&
		a.OldHostSHA() == sha(o.oldRaw) && a.OldHostSHA() == r.OldReceiptSHA &&
		a.RecordSHA() == r.ForwardRecordSHA && a.OpenSHA() == r.ForwardOpenSHA &&
		f.HostProfileSHA == r.HostProfileSHA && f.GenesisRuntimeSHA == r.GenesisRuntimeSHA &&
		f.ObservedUnix >= o.old.Unix && f.ObservedUnix < old7Expiry && a.OpenIssuedUnix() >= f.ObservedUnix &&
		r.CommittedUnix >= a.OpenIssuedUnix() && a.ReadbackUnix() >= r.CommittedUnix &&
		a.EnrollmentBootID() == r.BootID && actualBootMatches(r.BootID)
}
func sameAnchor(a, b forwardanchor.Inspection) bool {
	return a.Record() == b.Record() && a.OldHostSHA() == b.OldHostSHA() && a.RecordSHA() == b.RecordSHA() &&
		a.OpenSHA() == b.OpenSHA() && a.OpenIssuedUnix() == b.OpenIssuedUnix() && a.EnrollmentBootID() == b.EnrollmentBootID() &&
		b.ReadbackUnix() >= a.ReadbackUnix()
}
func verifiedPairFromHeld(o *protectedObservation) (PairInspection, error) {
	var bad PairInspection
	if !o.stable() {
		return bad, errRefused
	}
	bEnv := fixedHeld(o, base2SignedRoot+"/envelope.json")
	bArt := fixedHeld(o, base2SignedRoot+"/telecloud")
	oldEnv := fixedHeld(o, oldSignedRoot+"/envelope.json")
	oldArt := fixedHeld(o, oldSignedRoot+"/telecloud")
	nEnv := fixedHeld(o, newSignedRoot+"/envelope.json")
	nArt := fixedHeld(o, newSignedRoot+"/telecloud")
	if bEnv == nil || bArt == nil || oldEnv == nil || oldArt == nil || nEnv == nil || nArt == nil {
		return bad, errRefused
	}
	b, e := bEnv.readSmall()
	if e != nil {
		return bad, errRefused
	}
	base, e := inspectPublicBase2Reader(b, bArt.file, bArt.pin.size)
	if e != nil {
		return bad, errRefused
	}
	b, e = oldEnv.readSmall()
	if e != nil {
		return bad, errRefused
	}
	v, e := checkOldEnvelopeAt(b, time.Unix(o.old.Unix, 0))
	if e != nil {
		return bad, errRefused
	}
	old, e := inspectSignedHostPackReader(oldArt.file, oldArt.pin.size, v.Artifact(), host7().Version, oldCommit)
	if e != nil || old != o.old.Current.Members {
		return bad, errRefused
	}
	b, e = nEnv.readSmall()
	if e != nil {
		return bad, errRefused
	}
	// A committed, actual historical transition may be accepted only at its
	// genuinely pinned original commit observation; current provisioning/Apply
	// is a separate current-valid signed-envelope check.
	i, e := inspectNewReaderAt(b, nArt.file, nArt.pin.size, time.Unix(o.completion.CommittedUnix, 0))
	r := o.completion
	if e != nil || !preinstallMembersMatch(base, old, i.members) || i.id != r.Current.identity() ||
		i.envelopeSHA != r.Current.EnvelopeSHA || i.members != r.Current.Members ||
		i.claim.Note != r.TransitionNote || i.claim.PrivilegesSHA != r.PrivilegesSHA || i.claim.BackupABISHA != r.BackupABISHA ||
		!o.stable() {
		return bad, errRefused
	}
	// Old7 is deliberately host-only, does not have a historical profile note.
	// Approved contract digests and old/new signed unit preservation are
	// checked above; actual protected profile/ABI compatibility is a separate
	// authority prerequisite, not inferred from these candidate claim copies.
	return PairInspection{i, base[0].SHA, old}, nil
}
func inspectProtectedCandidate(ctx context.Context) (*privateCandidate, error) {
	return inspectProtectedCandidateMode(ctx, false)
}
func inspectProtectedCandidateMode(ctx context.Context, operator bool) (result *privateCandidate, err error) {
	if ctx == nil || ctx.Err() != nil {
		return nil, errRefused
	}
	c := &privateCandidate{}
	defer func() {
		if err != nil {
			c.close()
		}
	}()
	c.proc, err = openProcGuard()
	if err != nil {
		return nil, errRefused
	}
	if operator {
		c.subject, err = openOperatorSupervisor(ctx, c.proc)
		if err != nil {
			return nil, errRefused
		}
	}
	c.observation, err = openFixedObservationMode(ctx, c.subject)
	if err != nil {
		return nil, errRefused
	}
	c.anchor, err = forwardanchor.ReadV3()
	if err != nil || !anchoredCompletion(c.observation, c.anchor) {
		return nil, errRefused
	}
	c.pair, err = verifiedPairFromHeld(c.observation)
	if err != nil {
		return nil, errRefused
	}
	if err = verifyProtectedApplicationAnchor(c); err != nil {
		return nil, errRefused
	}
	// Read V3 again at the end after separate protected package inspection.
	// Every retained signed outer and local inode remains pinned and stable.
	again, e := forwardanchor.ReadV3()
	if e != nil || !sameAnchor(c.anchor, again) || !anchoredCompletion(c.observation, again) ||
		!c.proc.stable() || c.subject != nil && !c.subject.current(ctx) || !c.observation.stable() || ctx.Err() != nil {
		return nil, errRefused
	}
	return c, nil
}
