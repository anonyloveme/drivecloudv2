package hosttransition

// Pure non-signing marker calculation for the protected release-control reviewer.
// The controller MUST build/use THIS verifier from reviewed control code, never
// run code or tools from the candidate. The bytes never authorize publication.
import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"strings"

	up "telecloud/updater"
)

const public9EnvelopeSHA = "92bcb240470dd6c70804fb0b20df4288e2d526fddde3b058d7f66baac46efbda"

type BuildReviewSelection struct {
	SourceCommit                                        string
	SourceTree                                          string
	ControlCommit                                       string
	CandidateRunID                                      uint64
	CandidateArtifactID                                 uint64
	PreviousPublishedEnvelopeSHA                        string
	ReviewedArtifact                                    up.Artifact
	ApprovedLocalWitnessSHA, IndependentSourceReviewSHA string
}
type BuildReviewInputs struct {
	Selected                                                                   BuildReviewSelection
	IndependentSourceReview                                                    []byte
	PublicBaseEnvelope, PublicBaseOuter, PublicHost7Envelope, PublicHost7Outer []byte
	PublicPrivilegesContract, PublicBackupABIContract                          []byte
	CandidateOuter, ReviewedSupervisor                                         io.ReaderAt
	CandidateSize, ReviewedSupervisorSize                                      int64
}
type BuildComparison struct {
	// Diagnostic values ONLY. Never sign merely because this object is nonzero.
	Selector   BuildReviewSelection
	Claim      Claim
	Members    [4]Member
	ReviewNote string
}

// The independent review is deliberately PRE-manifest. A receipt that already
// contains the new manifest/envelope/proposal hash would create a cycle.
// Producer must be a trusted review lane, never the candidate build itself.
type sourceReviewRecord struct {
	Format                 int         `json:"format"`
	Purpose                string      `json:"purpose"`
	Repository             string      `json:"repository"`
	Commit                 string      `json:"source_commit"`
	Tree                   string      `json:"source_tree"`
	Control                string      `json:"control_commit"`
	CandidateRunID         uint64      `json:"candidate_run_id"`
	CandidateArtifactID    uint64      `json:"candidate_artifact_id"`
	SignedPredecessor      string      `json:"host7_envelope_sha256"`
	PublicationPredecessor string      `json:"published9_envelope_sha256"`
	Artifact               up.Artifact `json:"candidate_artifact"`
	Members                [4]Member   `json:"member_inventory"`
	Privileges             string      `json:"privileges_doc_sha256"`
	ABI                    string      `json:"backup_abi_doc_sha256"`
}

func uniqueReviewedNote(notes []string, want string) bool {
	n := 0
	for _, x := range notes {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(x)), "drivecloud-host-review") {
			if x != want {
				return false
			}
			n++
		}
	}
	return n == 1
}

// InspectUnsignedBuild derives the proposed marker from the exact packed
// candidate and rejects it unless a *separate*, reviewed source build's
// supervisor bytes give the same digest. The caller supplies that reproducible
// comparison artifact from the protected review channel; this pure comparison
// cannot attest where its own inputs came from.
type presealPair struct {
	old, next [4]Member
	selected  BuildReviewSelection
}

func compareBeforeLocalReview(x BuildReviewInputs) (presealPair, error) {
	var bad presealPair
	s := x.Selected
	if !nonzeroHex(s.SourceCommit, 20) || !nonzeroHex(s.SourceTree, 20) || !nonzeroHex(s.ControlCommit, 20) ||
		s.SourceCommit == oldCommit || s.SourceCommit == public8Commit || s.SourceCommit == public9Commit || s.SourceCommit == base2().Commit || s.SourceCommit == host6().Commit ||
		s.SourceCommit == s.ControlCommit || s.CandidateRunID == 0 || s.CandidateArtifactID == 0 || s.CandidateRunID >= 1<<53 || s.CandidateArtifactID >= 1<<53 ||
		s.PreviousPublishedEnvelopeSHA != public9EnvelopeSHA || !nonzeroHex(s.IndependentSourceReviewSHA, 32) || len(x.IndependentSourceReview) == 0 || len(x.IndependentSourceReview) > 32768 || sha(x.IndependentSourceReview) != s.IndependentSourceReviewSHA ||
		x.ReviewedSupervisor == nil || x.ReviewedSupervisorSize < 64 || x.ReviewedSupervisorSize > maxHost ||
		sha(x.PublicPrivilegesContract) != approvedPrivilegesSHA || sha(x.PublicBackupABIContract) != approvedBackupABISHA {
		return bad, errRefused
	}
	base, e := inspectPublicBase2(x.PublicBaseEnvelope, x.PublicBaseOuter)
	if e != nil {
		return bad, e
	}
	prior, e := inspectPublicHost7(x.PublicHost7Envelope, x.PublicHost7Outer)
	if e != nil {
		return bad, e
	}
	next, e := inspectSignedHostPackReader(x.CandidateOuter, x.CandidateSize, s.ReviewedArtifact, "2.0.10", s.SourceCommit)
	if e != nil || !preinstallMembersMatch(base, prior, next) || x.ReviewedSupervisorSize != next[0].Bytes ||
		executableShapeReader(x.ReviewedSupervisor, x.ReviewedSupervisorSize, "telecloud/cmd/drivecloud-update-supervisor") != nil {
		return bad, errRefused
	}
	h := sha256.New()
	n, e := io.Copy(h, io.NewSectionReader(x.ReviewedSupervisor, 0, x.ReviewedSupervisorSize))
	if e != nil || n != next[0].Bytes || hex.EncodeToString(h.Sum(nil)) != next[0].SHA {
		return bad, errRefused
	}
	var review sourceReviewRecord
	expected := sourceReviewRecord{2, "independent_direct_host7_to_host10_build_review_v2", repository, s.SourceCommit, s.SourceTree, s.ControlCommit, s.CandidateRunID, s.CandidateArtifactID, oldEnvelopeSHA, public9EnvelopeSHA, s.ReviewedArtifact, next, approvedPrivilegesSHA, approvedBackupABISHA}
	if up.CanonicalDecode(x.IndependentSourceReview, &review) != nil || review != expected {
		return bad, errRefused
	}
	return presealPair{prior, next, s}, nil
}
func InspectUnsignedBuild(x BuildReviewInputs) (BuildComparison, error) {
	var bad BuildComparison
	p, e := compareBeforeLocalReview(x)
	if e != nil {
		return bad, e
	}
	s, next := p.selected, p.next
	if !distinctHashes(s.ApprovedLocalWitnessSHA, s.IndependentSourceReviewSHA) {
		return bad, errRefused
	}
	rn := hostReviewNote(s.ApprovedLocalWitnessSHA, s.IndependentSourceReviewSHA)
	note := transitionNote(next[0].SHA)
	c, e := ParseClaim([]string{profilePrefix + approvedPrivilegesSHA + ":" + approvedBackupABISHA, note, rn})
	if e != nil {
		return bad, e
	}
	return BuildComparison{s, c, next, rn}, nil
}

// VerifyUnsignedProposal independently rereads the artifacts, not a comparison
// object supplied by a proposal author. Signature/publish/environment protection,
// GitHub provenance, review receipt and public immutable feed readback stay in
// their original protected controller. No candidate code execution/key access.
func VerifyUnsignedProposal(raw []byte, x BuildReviewInputs) error {
	var m up.Manifest
	if len(raw) == 0 || len(raw) > 49152 || up.CanonicalDecode(raw, &m) != nil {
		return errRefused
	}
	s := x.Selected
	if m.Commit != s.SourceCommit || len(m.Artifacts) != 1 || m.Artifacts[0] != s.ReviewedArtifact {
		return errRefused
	}
	_, claim, e := shape9(m, s.ReviewedArtifact, sha(raw))
	if e != nil {
		return e
	}
	expected, e := InspectUnsignedBuild(x)
	if e != nil || expected.Claim != claim || !uniqueReviewedNote(m.Notes, expected.ReviewNote) {
		return errRefused
	}
	// Use stock validation again in the real signer; no fabricated expiry.
	if m.IssuedUnix <= 0 || m.ExpiresUnix <= m.IssuedUnix || strings.TrimSpace(claim.Note) != claim.Note {
		return errRefused
	}
	return nil
}
