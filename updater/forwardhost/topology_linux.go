//go:build linux

package forwardhost

import (
	"context"
	"strings"
	"time"

	up "telecloud/updater"
	ba "telecloud/updater/bootstrapauth"
	hc "telecloud/updater/hostclient"
	"telecloud/updater/startup"
)

// The protected service uses a single detached host-produced topology
// certificate, bound to its exact immutable context and successor plan.
// The proof is unavailable for every other enrollment format and path.
func protectedTopology(c EnrollmentContext, p ba.Plan, full bool) (hc.ForwardTopologyProof, string, error) {
	var no hc.ForwardTopologyProof
	if c.Format != 3 || !validSHA(p.PlanSHA) || p.RuntimeSHA != ba.RuntimeSHA(c.Runtime) || p.ExpiresUnix != c.ExpiresUnix {
		return no, "", refusal
	}
	raw, e := protected(startup.ForwardPlanFileV2, 32768)
	if e != nil {
		return no, "", refusal
	}
	planSHA := sha(raw)
	var q startup.ForwardPlan
	if full {
		q, e = startup.ReadForwardPlan(planSHA)
	} else {
		e = up.CanonicalDecode(raw, &q)
	}
	if e != nil || q.EnrollmentPlanSHA != p.PlanSHA || q.TargetRuntimeSHA != p.RuntimeSHA || q.Target != c.Runtime.Identity {
		return no, "", refusal
	}
	base := etc + "/forward-mount-topology-" + p.PlanSHA
	pin, e := protected(base+".sha256", 65)
	if e != nil || len(pin) != 65 || pin[64] != '\n' {
		return no, "", refusal
	}
	want := strings.TrimSuffix(string(pin), "\n")
	if !validSHA(want) {
		return no, "", refusal
	}
	raw, e = exact(base+".json", want, 65536)
	if e != nil || up.CanonicalDecode(raw, &no) != nil || no.IssuedUnix != c.IssuedUnix || no.ExpiresUnix != c.ExpiresUnix {
		return hc.ForwardTopologyProof{}, "", refusal
	}
	return no, planSHA, nil
}

func checkCurrentServe(ctx context.Context, d *hc.Docker, c EnrollmentContext, p ba.Plan) error {
	if c.Format != 3 {
		return refusal
	}
	now := time.Now()
	a, plan, e := load(now)
	if e != nil || a != c || plan != p {
		return refusal
	}
	r, cap, e := renewedCap(c)
	if e != nil || r.RuntimeSHA != p.RuntimeSHA {
		return refusal
	}
	raw, e := exact(etc+"/policy.json", c.PolicySHA, 16384)
	if e != nil {
		return refusal
	}
	pol, e := up.DecodePolicy(raw)
	if e != nil || d.ProveForwardGenesisUpdater(ctx, c.Runtime, pol.UIOrigin, cap) != nil {
		return refusal
	}
	proof, ps, e := protectedTopology(c, p, true)
	if e != nil || hc.VerifyForwardTopologyProof(ctx, d, c.Runtime, p.PlanSHA, ps, proof, now) != nil {
		return refusal
	}
	return nil
}

// Revalidate current detached proof and Docker namespace topology on each
// protected peer guard before stock RuntimeVerifier authenticates the PID,
// uid/gid, read-only mount, exact signed process and one-use challenge.
func checkProtectedTopologyPeer(ctx context.Context, d *hc.Docker, c EnrollmentContext, p ba.Plan) error {
	now := time.Now()
	if ctx == nil || ctx.Err() != nil || c.Format != 3 || c.IssuedUnix > now.Unix() || now.Unix() >= c.ExpiresUnix || p.ExpiresUnix != c.ExpiresUnix {
		return refusal
	}
	pin, e := protected(planPinV2, 65)
	if e != nil || string(pin) != p.PlanSHA+"\n" {
		return refusal
	}
	raw, e := exact(privatePlanV2, p.PlanSHA, 65536)
	var actual EnrollmentContext
	if e != nil || up.CanonicalDecode(raw, &actual) != nil || actual != c || p.RuntimeSHA != ba.RuntimeSHA(c.Runtime) {
		return refusal
	}
	r, _, e := renewedCap(c)
	if e != nil || r.RuntimeSHA != p.RuntimeSHA {
		return refusal
	}
	proof, ps, e := protectedTopology(c, p, false)
	if e != nil || hc.VerifyForwardTopologyPeer(ctx, d, c.Runtime, p.PlanSHA, ps, proof, now) != nil {
		return refusal
	}
	return nil
}
