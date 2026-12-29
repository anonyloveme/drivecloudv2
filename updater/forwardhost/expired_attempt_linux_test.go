//go:build linux

package forwardhost

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestExpiredAttemptOnlyExactPrior(t *testing.T) {
	c := EnrollmentContext{Format: 4, Purpose: expiredPurpose, PriorContextSHA: priorContextSHA206, PriorForwardPlanSHA: priorPlanSHA206, HostCompatibilityV3SHA: priorHostSHA206, SocketRenewalSHA: priorRenewalSHA206, HostCompatibilityV4SHA: strings.Repeat("a", 64), SocketRenewalV2SHA: strings.Repeat("b", 64), PriorContextV2SHA: strings.Repeat("c", 64), PriorForwardPlanV2SHA: strings.Repeat("d", 64), PriorTopologySHA: strings.Repeat("e", 64), HostCompatibilityV5SHA: strings.Repeat("1", 64), ExpiredAttemptSHA: strings.Repeat("2", 64), TransitionPlanSHA: strings.Repeat("3", 64), TransitionSHA: strings.Repeat("4", 64)}
	if !validContextFormat(c) {
		t.Fatal("exact fresh shape refused")
	}
	for _, mut := range []func(*EnrollmentContext){
		func(x *EnrollmentContext) { x.Format = 3; x.Purpose = renewedPurposeV2 },
		func(x *EnrollmentContext) { x.PriorContextV2SHA = x.PriorContextSHA },
		func(x *EnrollmentContext) { x.PriorTopologySHA = x.PriorForwardPlanV2SHA },
		func(x *EnrollmentContext) { x.HostCompatibilityV5SHA = x.HostCompatibilityV4SHA },
		func(x *EnrollmentContext) { x.ExpiredAttemptSHA = "" },
		func(x *EnrollmentContext) { x.SocketRenewalV2SHA = x.SocketRenewalSHA },
	} {
		x := c
		mut(&x)
		if validContextFormat(x) {
			t.Fatal("old attempt or mutated predecessor accepted")
		}
	}
}

func TestExpiredPredecessorRequiresExactRootPinAndCanonicalContext(t *testing.T) {
	old := EnrollmentContext{Format: 3, Purpose: renewedPurposeV2, PriorContextSHA: priorContextSHA206, PriorForwardPlanSHA: priorPlanSHA206, HostCompatibilityV3SHA: priorHostSHA206, SocketRenewalSHA: priorRenewalSHA206, HostCompatibilityV4SHA: strings.Repeat("a", 64), SocketRenewalV2SHA: strings.Repeat("b", 64), TransitionPlanSHA: strings.Repeat("3", 64), TransitionSHA: strings.Repeat("4", 64), IssuedUnix: 100, ExpiresUnix: 395}
	raw, e := json.Marshal(old)
	if e != nil {
		t.Fatal(e)
	}
	c := old
	c.Format = 4
	c.Purpose = expiredPurpose
	c.IssuedUnix = 396
	c.ExpiresUnix = 691
	c.PriorContextV2SHA = sha(raw)
	c.PriorForwardPlanV2SHA = strings.Repeat("d", 64)
	c.PriorTopologySHA = strings.Repeat("e", 64)
	c.HostCompatibilityV5SHA = strings.Repeat("1", 64)
	c.ExpiredAttemptSHA = strings.Repeat("2", 64)
	pin := []byte(c.PriorContextV2SHA + "\n")
	now := time.Unix(397, 0)
	if !matchesExpiredPredecessor(c, old, pin, raw, now) {
		t.Fatal("exact expired predecessor refused")
	}
	if matchesExpiredPredecessor(c, old, []byte(strings.Repeat("f", 64)+"\n"), raw, now) {
		t.Fatal("substitute root pin")
	}
	if matchesExpiredPredecessor(c, old, pin, append([]byte{' '}, raw...), now) {
		t.Fatal("substitute predecessor bytes")
	}
	if matchesExpiredPredecessor(c, old, pin, raw, time.Unix(394, 0)) {
		t.Fatal("accepted non-expired predecessor")
	}
	x := c
	x.HostCompatibilityV4SHA = strings.Repeat("f", 64)
	if matchesExpiredPredecessor(x, old, pin, raw, now) {
		t.Fatal("accepted substituted signed predecessor")
	}
}
