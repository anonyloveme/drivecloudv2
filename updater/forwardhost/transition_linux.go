//go:build linux

package forwardhost

import (
	"encoding/hex"
	"encoding/json"
	"strings"
	hc "telecloud/updater/hostclient"
	"time"
)

type transitionProof struct {
	LoginSHA, AttestationSHA                                                                                                             string
	Format                                                                                                                               int
	Phase, BootID                                                                                                                        string
	TimeUnix                                                                                                                             int64
	PriorOperatorPlanSHA, PriorPromotionSHA, PriorParitySHA, PriorBoundarySHA                                                            string
	PriorRuntime, TargetRuntime                                                                                                          hc.RuntimeBinding
	TargetEnvelopeSHA, PolicySHA, SignedHostBundleSHA, HostCompatibilitySHA                                                              string
	DrainSHA, CleanStopSHA, SnapshotSHA, ParitySHA, WorkerTransitionSHA, BoundarySHA, PromotionSHA, PrivateWriterReleaseSHA, GatewayBoot string
}

func (p transitionProof) valid(c EnrollmentContext, old hc.RuntimeBinding) bool {
	if !validSHA(p.LoginSHA) || p.Format != 1 || p.Phase != "forward_2_0_2_promoted_private" || p.BootID != c.BootID || p.TimeUnix < c.PriorPromotionUnix || p.TimeUnix > c.IssuedUnix || p.PriorOperatorPlanSHA != c.PriorOperatorPlanSHA || p.PriorPromotionSHA != c.PriorPromotionSHA || p.PriorParitySHA != c.PriorParitySHA || p.PriorBoundarySHA != c.PriorBoundarySHA || p.PriorRuntime != old || p.TargetRuntime != c.Runtime || p.PriorRuntime.Identity != c.Prior || p.PolicySHA != c.PolicySHA || p.TargetEnvelopeSHA != c.TargetEnvelopeSHA {
		return false
	}
	gw, e := hex.DecodeString(p.GatewayBoot)
	if e != nil || len(gw) != 16 || hex.EncodeToString(gw) != p.GatewayBoot || p.GatewayBoot == strings.Repeat("0", 32) {
		return false
	}
	pins := map[string]bool{}
	for _, v := range []string{p.SignedHostBundleSHA, p.HostCompatibilitySHA, p.DrainSHA, p.CleanStopSHA, p.SnapshotSHA, p.ParitySHA, p.WorkerTransitionSHA, p.BoundarySHA, p.PromotionSHA, p.PrivateWriterReleaseSHA, p.AttestationSHA} {
		if !validSHA(v) || pins[v] {
			return false
		}
		pins[v] = true
	}
	return true
}
func transition(c EnrollmentContext, old hc.RuntimeBinding) error {
	raw, e := exact(operator+"/forward-2.0.2-transition.json", c.TransitionSHA, 1<<20)
	if e != nil {
		return refusal
	}
	// Other operator-only fields may be added to the independently pinned
	// evidence; only these exact product-contract fields are interpreted here.
	var p transitionProof
	if json.Unmarshal(raw, &p) != nil || !p.valid(c, old) {
		return refusal
	}
	const child = operator + "/forward-2.0.2/"
	for fname, src := range map[string]string{
		"drained.json": p.DrainSHA, "clean-stop.json": p.CleanStopSHA, "snapshot.json": p.SnapshotSHA,
		"parity.json": p.ParitySHA, "worker-transition.json": p.WorkerTransitionSHA, "irreversible.json": p.BoundarySHA,
		"promotion.json": p.PromotionSHA, "writer-release.json": p.PrivateWriterReleaseSHA, "private-readiness.json": p.AttestationSHA,
	} {
		if _, e := exact(child+fname, src, 4<<20); e != nil {
			return refusal
		}
	}
	if _, e := exact("/etc/drivecloud-bootstrap-operator/forward-2.0.2/signed-host-bundle-receipt.json", p.SignedHostBundleSHA, 1<<20); e != nil {
		return refusal
	}
	if c.Format == 4 {
		_, e := VerifyHostExpiredAttemptSuccessor(c, p.SignedHostBundleSHA, p.HostCompatibilitySHA, time.Unix(c.IssuedUnix, 0))
		return e
	}
	if c.Format == 3 {
		_, e := VerifyHostRenewalCompatibilityV2(c, p.SignedHostBundleSHA, p.HostCompatibilitySHA, time.Unix(c.IssuedUnix, 0))
		return e
	}
	if c.Format == 2 {
		_, e := VerifyHostRenewalCompatibility(c.Runtime.Identity, p.SignedHostBundleSHA, p.HostCompatibilitySHA, c.HostCompatibilityV3SHA, c.SocketRenewalSHA, c.TransitionPlanSHA, c.TransitionSHA, c.Runtime, time.Unix(c.IssuedUnix, 0))
		return e
	}
	return VerifyHostCompatibility(c.Runtime.Identity, p.SignedHostBundleSHA, p.HostCompatibilitySHA, time.Unix(c.IssuedUnix, 0))
}
