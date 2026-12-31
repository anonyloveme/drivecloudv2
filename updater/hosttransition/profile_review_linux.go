//go:build linux

package hosttransition

import (
	"encoding/json"

	up "telecloud/updater"
	fa "telecloud/updater/forwardanchor"
	"time"
)

// A scoped independent local review of unchanged contracts, not an enrolled
// backup capability. Never build this witness from the incoming envelope.
// Keep its host-specific details outside the public manifest/repository.
type reviewedProfileV2 struct {
	Format        int       `json:"format"`
	SourceReview  string    `json:"source_review_sha256"`
	SourceCommit  string    `json:"reviewed_source_commit"`
	Purpose       string    `json:"purpose"`
	OldReceipt    string    `json:"old_host_receipt_sha256"`
	ForwardRecord string    `json:"forward_record_sha256"`
	ForwardOpen   string    `json:"forward_open_sha256"`
	Profile       string    `json:"host_profile_sha256"`
	Genesis       string    `json:"genesis_runtime_sha256"`
	OldHostMember string    `json:"signed7_supervisor_sha256"`
	NewHostMember string    `json:"signed10_supervisor_sha256"`
	UnitMembers   [3]Member `json:"unchanged_units"`
	Privileges    string    `json:"reviewed_privileges_doc_sha256"`
	ABI           string    `json:"reviewed_backup_abi_doc_sha256"`
}

// Exact byte comparisons only. Callers must obtain reviewRaw on the independently
// reviewed protected lane; validity of a self-created witness cannot authorize
// anything. fa.Inspection has no public constructor for valid V3 records.
func checkProfileContinuity(f fa.Inspection, o *protectedObservation, p PairInspection, actualProfile, actualGenesis, reviewRaw, privDoc, abiDoc []byte) error {
	if o == nil || !o.stable() || len(reviewRaw) > 32768 {
		return errRefused
	}
	r := o.completion
	a := f.Record()
	c := p.Candidate()
	if a.Target != base2() || f.OldHostSHA() != r.OldReceiptSHA || f.RecordSHA() != r.ForwardRecordSHA || f.OpenSHA() != r.ForwardOpenSHA ||
		a.HostProfileSHA != sha(actualProfile) || a.HostProfileSHA != r.HostProfileSHA || a.GenesisRuntimeSHA != sha(actualGenesis) || a.GenesisRuntimeSHA != r.GenesisRuntimeSHA ||
		f.EnrollmentBootID() != r.BootID || a.ObservedUnix < o.old.Unix || a.ObservedUnix >= old7Expiry || f.OpenIssuedUnix() < a.ObservedUnix || r.CommittedUnix < f.OpenIssuedUnix() ||
		f.ReadbackUnix() < r.CommittedUnix || f.ReadbackUnix() > time.Now().Unix() || sha(o.oldRaw) != r.OldReceiptSHA ||
		p.PredecessorMembers() != o.old.Current.Members || c.Members() != r.Current.Members || c.Identity() != r.Current.identity() || c.EnvelopeSHA() != r.Current.EnvelopeSHA ||
		!sameUnits(p.PredecessorMembers(), c.Members()) || sha(privDoc) != approvedPrivilegesSHA || sha(abiDoc) != approvedBackupABISHA {
		return errRefused
	}
	var x reviewedProfileV2
	if up.CanonicalDecode(reviewRaw, &x) != nil || !nonzeroHex(x.SourceReview, 32) || x.SourceCommit != c.Identity().Commit {
		return errRefused
	}
	expected := reviewedProfileV2{2, x.SourceReview, c.Identity().Commit, "local_unchanged_contract_review_no_backup_authority_v2", f.OldHostSHA(), f.RecordSHA(), f.OpenSHA(),
		a.HostProfileSHA, a.GenesisRuntimeSHA, p.PredecessorMembers()[0].SHA, c.Members()[0].SHA,
		[3]Member{r.Previous.Members[1], r.Previous.Members[2], r.Previous.Members[3]}, approvedPrivilegesSHA, approvedBackupABISHA}
	if x != expected || sha(reviewRaw) != c.Claim().ReviewWitnessSHA || x.SourceReview != c.Claim().SourceReviewSHA || c.Claim().PrivilegesSHA != x.Privileges || c.Claim().BackupABISHA != x.ABI {
		return errRefused
	}
	return nil
}

// This private input must come from a path independent of the installer and
// candidate (e.g. authenticated owner control-plan object in the operator's
// reviewed trust chain). It has deliberately NO production constructor yet.
// Do not set it to the digest of the review file that is about to be checked.
type separateProfileDecision struct {
	digest, sourceReviewSHA, reviewedSourceCommit string
}

const profileReviewPath = "/etc/drivecloud-bootstrap-operator/forward-2.0.10-local-contract-review-v2.json"

func readSeparateProfileReview(o *protectedObservation, d separateProfileDecision) ([]byte, error) {
	if o == nil || !o.stable() || !distinctHashes(d.digest, d.sourceReviewSHA) || d.reviewedSourceCommit != o.completion.Current.Commit {
		return nil, errRefused
	}
	for _, p := range o.files {
		if p.path == profileReviewPath {
			return nil, errRefused
		}
	}
	p, e := openUnder("/", profileReviewPath[1:], owner{0, 0}, 0400, 32768)
	if e != nil {
		return nil, e
	}
	o.files = append(o.files, p)
	raw, e := p.readSmall()
	var x reviewedProfileV2
	if e != nil || sha(raw) != d.digest || up.CanonicalDecode(raw, &x) != nil || x.SourceReview != d.sourceReviewSHA || x.SourceCommit != d.reviewedSourceCommit || !o.stable() {
		return nil, errRefused
	}
	return raw, nil
}

// Private PRE-sign observation builder. No target envelope, approval note,
// completion receipt, signed10 inspection or new manifest hash exists yet.
// Returns private canonical witness bytes for the operator; send only their
// digest to the independently authenticated owner review path. Never publish
// these bytes or form locally trusted live authority from the result.
func prepareLocalWitness(f fa.Inspection, oldRaw, actualProfile, actualGenesis []byte, x BuildReviewInputs) ([]byte, error) {
	a := f.Record()
	old, e := decodeOld(oldRaw)
	if e != nil || sha(oldRaw) != f.OldHostSHA() || a.Target != base2() || a.TargetEnvelopeSHA != base2EnvelopeSHA || !bootUUID(f.EnrollmentBootID()) ||
		a.HostProfileSHA != sha(actualProfile) || a.GenesisRuntimeSHA != sha(actualGenesis) || !distinctHashes(f.RecordSHA(), f.OpenSHA(), f.OldHostSHA(), a.HostProfileSHA, a.GenesisRuntimeSHA) ||
		a.ObservedUnix < old.Unix || a.ObservedUnix >= old7Expiry || f.OpenIssuedUnix() < a.ObservedUnix || f.ReadbackUnix() < f.OpenIssuedUnix() || f.ReadbackUnix() > time.Now().Unix() {
		return nil, errRefused
	}
	// Only the genuinely anchored original host receipt's time, NOT an arbitrary old clock.
	if _, e := checkOldEnvelopeAt(x.PublicHost7Envelope, time.Unix(old.Unix, 0)); e != nil {
		return nil, e
	}
	p, e := compareBeforeLocalReview(x)
	if e != nil || p.old != old.Current.Members || !sameUnits(p.old, p.next) {
		return nil, errRefused
	}
	r := reviewedProfileV2{2, p.selected.IndependentSourceReviewSHA, p.selected.SourceCommit,
		"local_unchanged_contract_review_no_backup_authority_v2", f.OldHostSHA(), f.RecordSHA(), f.OpenSHA(),
		a.HostProfileSHA, a.GenesisRuntimeSHA, p.old[0].SHA, p.next[0].SHA, [3]Member{p.old[1], p.old[2], p.old[3]}, approvedPrivilegesSHA, approvedBackupABISHA}
	return json.Marshal(r)
}
