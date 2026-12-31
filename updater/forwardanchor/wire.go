// Package forwardanchor is a read-only historical proof inspection draft.
// It is not an enrollment, supervisor/admission authority or operational gate.
// Additive copy of stock exact wire predicates; no current executable imports it.
package forwardanchor

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	up "telecloud/updater"
	tx "telecloud/updater/transaction"
	"time"
)

const Repository = "anonyloveme/drivecloudv2"

var errStartup = errors.New("historical V3 anchor refused")
var errRefused = errStartup

type bootstrapRecord struct {
	Format            uint64      `json:"format"`
	PolicyID          string      `json:"policy_id"`
	PolicyDigest      string      `json:"policy_sha256"`
	PublicFingerprint string      `json:"public_key_sha256"`
	EnvelopeDigest    string      `json:"envelope_sha256"`
	Identity          tx.Identity `json:"identity"`
	ObservedUnix      int64       `json:"observed_unix"`
}
type ForwardPlan struct {
	Format                                                                    int
	Prior, Target                                                             tx.Identity
	PriorPromotionUnix                                                        int64
	PriorOperatorPlanSHA, PriorPromotionSHA, PriorParitySHA, PriorBoundarySHA string
	TransitionSHA, TargetRuntimeSHA, TargetEnvelopeSHA, EnrollmentPlanSHA     string
}
type ForwardRecord struct {
	Format                                                                                     int
	PlanSHA, EnrollmentReceiptSHA, PolicyID, PolicyDigest, PriorEnvelopeSHA, TargetEnvelopeSHA string
	HostProfileSHA, GenesisRuntimeSHA                                                          string
	Prior, Target                                                                              tx.Identity
	ObservedUnix                                                                               int64
}
type openIntent struct {
	Format   int
	Job      string
	Identity tx.Identity
	Issued   int64
}

func digest(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
func recordFor(p up.Policy, envelope []byte, fp, approvedSHA string, now time.Time) (bootstrapRecord, error) {
	if p.Validate() != nil || p.Repository != Repository || p.Channel != up.Channel || p.Architecture != "arm64" ||
		p.InstalledSequence != 1 || p.InstalledVersion != "2.0.0" || now.Unix() <= 0 || p.InstalledManifestSHA != approvedSHA {
		return bootstrapRecord{}, errStartup
	}
	pub, e := base64.StdEncoding.Strict().DecodeString(p.PublicKey)
	if e != nil || digest(pub) != fp {
		return bootstrapRecord{}, errStartup
	}
	v, e := up.VerifyEnvelope(envelope, p, up.Floor{Sequence: 1, Hash: approvedSHA, Version: "2.0.0"}, now)
	if e != nil {
		return bootstrapRecord{}, errStartup
	}
	m, a := v.Manifest(), v.Artifact()
	if m.Sequence != 1 || m.ReleaseID != "drivecloud-v2-1-2.0.0" || m.Version != "2.0.0" || m.MinimumSequence != 1 ||
		m.Commit != p.InstalledCommit || m.FromSchema != p.InstalledSchema || m.ToSchema != p.InstalledSchema ||
		m.MigrationSHA != "" || !m.BackwardCompatible || len(m.Artifacts) != 1 ||
		a.OS != "linux" || a.Arch != "arm64" || !v.Compatible(p) || v.Hash() != approvedSHA {
		return bootstrapRecord{}, errStartup
	}
	identity := tx.Identity{Sequence: m.Sequence, Version: m.Version, Commit: m.Commit, Schema: m.ToSchema,
		ManifestSHA256: v.Hash(), ArtifactSHA256: a.SHA256, ArtifactBytes: a.Bytes}
	if !identity.Valid() {
		return bootstrapRecord{}, errStartup
	}
	raw, _ := json.Marshal(p)
	return bootstrapRecord{1, p.ID(), digest(raw), fp, digest(envelope), identity, now.Unix()}, nil
}
func hash64(s string) bool {
	b, e := hex.DecodeString(s)
	return e == nil && len(b) == 32 && hex.EncodeToString(b) == s && s != "0000000000000000000000000000000000000000000000000000000000000000"
}
func forwardPlanValid(q ForwardPlan) bool {
	if q.Format != 1 || !q.Prior.Valid() || !q.Target.Valid() || q.Prior.Sequence != 1 || q.Prior.Version != "2.0.0" ||
		q.Target.Sequence != 2 || q.Target.Version != "2.0.2" || q.Target.Commit == q.Prior.Commit || q.Target.ArtifactSHA256 == q.Prior.ArtifactSHA256 ||
		q.Target.Schema != q.Prior.Schema || q.PriorPromotionUnix <= 0 {
		return false
	}
	for _, s := range []string{q.PriorOperatorPlanSHA, q.PriorPromotionSHA, q.PriorParitySHA, q.PriorBoundarySHA, q.TransitionSHA, q.TargetRuntimeSHA, q.TargetEnvelopeSHA, q.EnrollmentPlanSHA} {
		if !hash64(s) {
			return false
		}
	}
	return true
}
func forwardRecordFor(p up.Policy, prior, target []byte, q ForwardPlan, planSHA, receiptSHA string, now time.Time) (ForwardRecord, error) {
	bad := ForwardRecord{}
	body, e := json.Marshal(q)
	if e != nil || !forwardPlanValid(q) || !hash64(planSHA) || digest(body) != planSHA || !hash64(receiptSHA) ||
		q.PriorPromotionUnix > now.Unix() || digest(target) != q.TargetEnvelopeSHA {
		return bad, errStartup
	}
	key, e := base64.StdEncoding.Strict().DecodeString(p.PublicKey)
	if e != nil {
		return bad, errStartup
	}
	a, e := recordFor(p, prior, digest(key), q.Prior.ManifestSHA256, time.Unix(q.PriorPromotionUnix, 0))
	if e != nil || a.Identity != q.Prior {
		return bad, errStartup
	}
	v, e := up.VerifyEnvelope(target, p, up.Floor{Sequence: q.Prior.Sequence, Hash: q.Prior.ManifestSHA256, Version: q.Prior.Version}, now)
	if e != nil || !v.Compatible(p) || v.Hash() != q.Target.ManifestSHA256 {
		return bad, errStartup
	}
	m, f := v.Manifest(), v.Artifact()
	if m.Sequence != 2 || m.Version != "2.0.2" || m.ReleaseID != "drivecloud-v2-2-2.0.2" ||
		m.MinimumSequence != 1 || m.FromSchema != q.Prior.Schema || m.ToSchema != q.Prior.Schema ||
		m.MigrationSHA != "" || !m.BackwardCompatible || len(m.Artifacts) != 1 || f.OS != "linux" || f.Arch != "arm64" {
		return bad, errStartup
	}
	b := tx.Identity{Sequence: m.Sequence, Version: m.Version, Commit: m.Commit, Schema: m.ToSchema, ManifestSHA256: v.Hash(), ArtifactSHA256: f.SHA256, ArtifactBytes: f.Bytes}
	if b != q.Target {
		return bad, errStartup
	}
	pb, e := json.Marshal(p)
	if e != nil {
		return bad, errStartup
	}
	return ForwardRecord{Format: 1, PlanSHA: planSHA, EnrollmentReceiptSHA: receiptSHA, PolicyID: p.ID(), PolicyDigest: digest(pb), PriorEnvelopeSHA: digest(prior), TargetEnvelopeSHA: digest(target), Prior: q.Prior, Target: q.Target, ObservedUnix: now.Unix()}, nil
}
