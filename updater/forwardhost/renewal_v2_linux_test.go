//go:build linux

package forwardhost

import (
	"strings"
	"testing"
)

func TestSuccessorContextShapeRetiresLegacyPins(t *testing.T) {
	c := EnrollmentContext{Format: 3, Purpose: renewedPurposeV2, PriorContextSHA: priorContextSHA206, PriorForwardPlanSHA: priorPlanSHA206, HostCompatibilityV3SHA: priorHostSHA206, SocketRenewalSHA: priorRenewalSHA206, HostCompatibilityV4SHA: strings.Repeat("a", 64), SocketRenewalV2SHA: strings.Repeat("b", 64), TransitionPlanSHA: strings.Repeat("c", 64), TransitionSHA: strings.Repeat("d", 64)}
	if !validContextFormat(c) {
		t.Fatal("exact successor shape refused")
	}
	for _, mut := range []func(*EnrollmentContext){
		func(x *EnrollmentContext) { x.Format = 2; x.Purpose = renewedPurpose },
		func(x *EnrollmentContext) { x.SocketRenewalV2SHA = x.SocketRenewalSHA },
		func(x *EnrollmentContext) { x.HostCompatibilityV4SHA = x.HostCompatibilityV3SHA },
		func(x *EnrollmentContext) { x.PriorContextSHA = strings.Repeat("e", 64) },
		func(x *EnrollmentContext) { x.PriorForwardPlanSHA = "" },
		func(x *EnrollmentContext) { x.TransitionPlanSHA = x.TransitionSHA },
		func(x *EnrollmentContext) { x.HostCompatibilityV4SHA = strings.Repeat("0", 64) },
	} {
		x := c
		mut(&x)
		if validContextFormat(x) {
			t.Fatal("stale, aliased or mutated lineage accepted")
		}
	}
}
func TestTerminalV2MustBindFailedContextNoActor(t *testing.T) {
	r := socketRenewalReceiptV2{AuthOld: [4]uint64{29, 25701960, 10, 556474122}, NormalSocket: [4]uint64{29, 25211735, 10, 545140431}, Parent: [2]uint64{29, 25653028}, LedgerDevice: 11, LedgerInode: 25, BootID: "boot", CompatibilityV3SHA: "seq5", CompatibilityV4SHA: "seq6", PriorContextSHA: "context", PriorForwardPlanSHA: "plan", PriorRenewalSHA: "renew1", RuntimeSHA: "rt", TransitionPlanSHA: "tp", TransitionSHA: "tr", Unix: 20}
	v := terminalSocketReceiptV2{Format: 2, Phase: "dedicated_auth_socket_terminal_context_no_actor_v2", AuthOld: r.AuthOld, AuthListenerAbsent: true, AuthPathAbsent: true, AuthOldResult: "service-start-limit-hit", AuthServiceActive: "failed", AuthServiceSub: "failed", AuthServiceResult: "exit-code", AuthServiceStatus: 2, LedgerEmpty: true, LedgerDevice: r.LedgerDevice, LedgerInode: r.LedgerInode, BootID: r.BootID, CompatibilityV3SHA: r.CompatibilityV3SHA, CompatibilityV4SHA: r.CompatibilityV4SHA, NormalSocket: r.NormalSocket, Parent: r.Parent, PriorContextSHA: r.PriorContextSHA, PriorForwardPlanSHA: r.PriorForwardPlanSHA, PriorRenewalSHA: r.PriorRenewalSHA, RuntimeSHA: r.RuntimeSHA, TransitionPlanSHA: r.TransitionPlanSHA, TransitionSHA: r.TransitionSHA, Unix: 19}
	if !terminalMatchesV2(v, r) {
		t.Fatal("actual distinct terminal shape refused")
	}
	for _, mut := range []func(*terminalSocketReceiptV2){
		func(x *terminalSocketReceiptV2) { x.AuthOldResult = "trigger-limit-hit" },
		func(x *terminalSocketReceiptV2) { x.AuthServiceActive = "inactive" },
		func(x *terminalSocketReceiptV2) { x.AuthServiceStatus = 0 },
		func(x *terminalSocketReceiptV2) { x.AuthServiceMainPID = 1 },
		func(x *terminalSocketReceiptV2) { x.AuthListenerAbsent = false },
		func(x *terminalSocketReceiptV2) { x.AuthPathAbsent = false },
		func(x *terminalSocketReceiptV2) { x.LedgerEmpty = false },
		func(x *terminalSocketReceiptV2) { x.LedgerInode++ },
		func(x *terminalSocketReceiptV2) { x.LedgerDevice = 0 },
		func(x *terminalSocketReceiptV2) { x.PriorContextSHA = "other" },
		func(x *terminalSocketReceiptV2) { x.PriorForwardPlanSHA = "other" },
		func(x *terminalSocketReceiptV2) { x.PriorRenewalSHA = "other" },
		func(x *terminalSocketReceiptV2) { x.Unix = r.Unix + 1 },
	} {
		x := v
		mut(&x)
		if terminalMatchesV2(x, r) {
			t.Fatal("nonterminal, wrong context or actor-bearing lineage accepted")
		}
	}
}
