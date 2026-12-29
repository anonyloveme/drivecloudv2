//go:build linux

package forwardhost

import (
	"bytes"
	"context"
	"encoding/json"
	"golang.org/x/sys/unix"
	"os"
	up "telecloud/updater"
	ba "telecloud/updater/bootstrapauth"
	hc "telecloud/updater/hostclient"
	"telecloud/updater/lifecycle"
	"telecloud/updater/startup"
	"time"
)

const preProfile = etc + "/bootstrap-forward-profile-template.json"
const profileFile = etc + "/host-profile.json"

// MaterializeProfile is a dedicated, no-overwrite operator command. An
// unconfirmed browser context cannot choose a principal, filenames or policy.
// Missing/ambiguous state is not considered permission to reset anything.
func MaterializeProfile(ctx context.Context, planSHA, receiptSHA string) error {
	if os.Geteuid() != 0 || os.Getegid() != 0 || ctx == nil || ctx.Err() != nil || !validSHA(planSHA) || !validSHA(receiptSHA) {
		return refusal
	}
	for _, f := range []string{profileFile, startup.BootstrapClaim, startup.BootstrapReceipt, startup.ForwardClaim, startup.ForwardReceipt, startup.ForwardOpenIntent, startup.ForwardOpenReceipt} {
		if _, e := os.Lstat(f); !os.IsNotExist(e) {
			return refusal
		}
	}
	q, e := startup.ReadForwardPlan(planSHA)
	if e != nil {
		return refusal
	}
	c, p, e := SameContext(q.EnrollmentPlanSHA)
	if e != nil || !same(q, c, p) {
		return refusal
	}
	r, e := ba.LoadReceipt(p, ba.LedgerDir(p))
	if e != nil || ba.ReceiptSHA(r) != receiptSHA || r.Plan != p {
		return refusal
	}
	d, e := hc.NewDocker()
	if e != nil || checkCurrent(ctx, d, c, p) != nil {
		return refusal
	}
	raw, e := exact(preProfile, c.ProfileTemplateSHA, 65536)
	if e != nil {
		return refusal
	}
	var pf lifecycle.Profile
	if up.CanonicalDecode(raw, &pf) != nil || pf.ActorSHA != "" || pf.CredentialSHA != "" {
		return refusal
	}
	policyraw, e := exact(etc+"/policy.json", c.PolicySHA, 16384)
	if e != nil {
		return refusal
	}
	policy, e := up.DecodePolicy(policyraw)
	if e != nil || pf.Origin != policy.UIOrigin {
		return refusal
	}
	pf.ActorSHA = r.ActorSHA
	pf.CredentialSHA = r.CredentialSHA
	if !pf.ValidForwardTemplate() {
		return refusal
	}
	out, e := json.Marshal(pf)
	if e != nil {
		return refusal
	}
	// Recheck canonical materials immediately before publication. In particular,
	// template generation never reads or copies a user's password or bearer.
	rp, e := ba.LoadReceipt(p, ba.LedgerDir(p))
	if e != nil || rp != r || ctx.Err() != nil || time.Now().Unix() >= p.ExpiresUnix {
		return refusal
	}
	fd, e := unix.Open(profileFile, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0400)
	if e != nil {
		return refusal
	}
	f := os.NewFile(uintptr(fd), "first-party-profile")
	n, e := f.Write(out)
	if e != nil || n != len(out) || f.Chmod(0400) != nil || f.Sync() != nil {
		f.Close()
		return refusal
	}
	if f.Close() != nil {
		return refusal
	}
	dir, e := os.Open(etc)
	if e != nil {
		return refusal
	}
	e = dir.Sync()
	ce := dir.Close()
	if e != nil || ce != nil {
		return refusal
	}
	v, e := protected(profileFile, 65536)
	if e != nil || !bytes.Equal(out, v) {
		return refusal
	}
	return nil
}

func same(q startup.ForwardPlan, c EnrollmentContext, p ba.Plan) bool {
	return q.EnrollmentPlanSHA == p.PlanSHA && q.Prior == c.Prior && q.Target == c.Runtime.Identity && q.PriorPromotionUnix == c.PriorPromotionUnix && q.PriorOperatorPlanSHA == c.PriorOperatorPlanSHA && q.PriorPromotionSHA == c.PriorPromotionSHA && q.PriorBoundarySHA == c.PriorBoundarySHA && q.PriorParitySHA == c.PriorParitySHA && q.TransitionSHA == c.TransitionSHA && q.TargetEnvelopeSHA == c.TargetEnvelopeSHA && q.TargetRuntimeSHA == p.RuntimeSHA
}
