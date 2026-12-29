//go:build linux

package forwardhost

import (
	"strings"
	ba "telecloud/updater/bootstrapauth"
	"telecloud/updater/startup"
	tx "telecloud/updater/transaction"
	"testing"
)

func TestForwardScopeRequiresEveryApprovedBinding(t *testing.T) {
	h := func(ch string) string { return strings.Repeat(ch, 64) }
	prior := tx.Identity{Sequence: 1, Version: "2.0.0", Commit: strings.Repeat("1", 40), Schema: 1, ManifestSHA256: h("a"), ArtifactSHA256: h("b"), ArtifactBytes: 128}
	current := tx.Identity{Sequence: 2, Version: "2.0.2", Commit: strings.Repeat("2", 40), Schema: 1, ManifestSHA256: h("c"), ArtifactSHA256: h("d"), ArtifactBytes: 256}
	c := EnrollmentContext{Prior: prior, PriorPromotionUnix: 1, PriorOperatorPlanSHA: h("1"), PriorPromotionSHA: h("2"), PriorParitySHA: h("3"), PriorBoundarySHA: h("4"), TransitionSHA: h("5"), TargetEnvelopeSHA: h("6")}
	c.Runtime.Identity = current
	p := ba.Plan{PlanSHA: h("7"), RuntimeSHA: h("8")}
	q := startup.ForwardPlan{Format: 1, Prior: prior, Target: current, PriorPromotionUnix: 1, PriorOperatorPlanSHA: h("1"), PriorPromotionSHA: h("2"), PriorParitySHA: h("3"), PriorBoundarySHA: h("4"), TransitionSHA: h("5"), TargetEnvelopeSHA: h("6"), EnrollmentPlanSHA: h("7"), TargetRuntimeSHA: h("8")}
	if !same(q, c, p) {
		t.Fatal("matching protected plan rejected")
	}
	for _, change := range []func(*startup.ForwardPlan){
		func(s *startup.ForwardPlan) { s.Prior = s.Target }, func(s *startup.ForwardPlan) { s.Target = s.Prior }, func(s *startup.ForwardPlan) { s.PriorPromotionUnix++ },
		func(s *startup.ForwardPlan) { s.PriorOperatorPlanSHA = h("0") }, func(s *startup.ForwardPlan) { s.PriorPromotionSHA = h("0") }, func(s *startup.ForwardPlan) { s.PriorParitySHA = h("0") }, func(s *startup.ForwardPlan) { s.PriorBoundarySHA = h("0") }, func(s *startup.ForwardPlan) { s.TransitionSHA = h("0") }, func(s *startup.ForwardPlan) { s.TargetEnvelopeSHA = h("0") }, func(s *startup.ForwardPlan) { s.EnrollmentPlanSHA = h("0") }, func(s *startup.ForwardPlan) { s.TargetRuntimeSHA = h("0") },
	} {
		x := q
		change(&x)
		if same(x, c, p) {
			t.Fatal("mismatch accepted")
		}
	}
}
