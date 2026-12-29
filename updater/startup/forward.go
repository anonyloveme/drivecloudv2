package startup

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	up "telecloud/updater"
	tx "telecloud/updater/transaction"
	"time"
)

// ForwardPlan is a separate, explicitly approved bootstrap of an already
// promoted but never enrolled A. The original policy/envelope remain immutable.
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

// ForwardRecordFor accepts only independently signed A and 2.0.2; target is
// verified against A's high-water mark, not against an empty floor.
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
