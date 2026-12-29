//go:build linux

package forwardhost

import (
	"strings"
	"testing"
)

func TestRenewedContextRejectsLegacyAndPartialPins(t *testing.T) {
	a, b, c := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64)
	legacy := EnrollmentContext{Format: 1, Purpose: "drivecloud_private_primary_admin_forward_2_0_2"}
	if !validContextFormat(legacy) {
		t.Fatal("legacy context rejected")
	}
	legacy.SocketRenewalSHA = a
	if validContextFormat(legacy) {
		t.Fatal("legacy context accepted renewal evidence")
	}
	r := EnrollmentContext{Format: 2, Purpose: renewedPurpose, HostCompatibilityV3SHA: a, SocketRenewalSHA: b, TransitionPlanSHA: c, TransitionSHA: a}
	if !validContextFormat(r) {
		t.Fatal("exact renewal shape rejected")
	}
	for _, f := range []func(*EnrollmentContext){
		func(v *EnrollmentContext) { v.SocketRenewalSHA = "" }, func(v *EnrollmentContext) { v.Purpose = legacy.Purpose },
		func(v *EnrollmentContext) { v.TransitionPlanSHA = v.TransitionSHA }, func(v *EnrollmentContext) { v.HostCompatibilityV3SHA = v.SocketRenewalSHA },
		func(v *EnrollmentContext) { v.HostCompatibilityV3SHA = strings.Repeat("0", 64) },
	} {
		v := r
		f(&v)
		if validContextFormat(v) {
			t.Fatal("invalid renewal accepted")
		}
	}
}
func TestRenewedSocketLineageKeepsParentNormalAndDistinctInode(t *testing.T) {
	old := [4]uint64{29, 10, 10, 100}
	cur := [4]uint64{29, 12, 10, 102}
	normal := [4]uint64{29, 20, 10, 200}
	parent := [2]uint64{29, 9}
	if !newSocketLineage(old, cur, normal, parent) {
		t.Fatal("valid distinct same-parent replacement rejected")
	}
	for _, bad := range [][4]uint64{old, {29, 10, 10, 102}, {29, 12, 10, 100}, {30, 12, 10, 102}, {29, 12, 11, 102}, {29, 0, 10, 102}, normal} {
		if newSocketLineage(old, bad, normal, parent) {
			t.Fatal("ambiguous/aliased new socket accepted")
		}
	}
	if newSocketLineage(old, cur, normal, [2]uint64{29, 12}) {
		t.Fatal("parent aliases socket")
	}
}
func TestTerminalReceiptBoundToSameRenewal(t *testing.T) {
	r := socketRenewalReceipt{AuthOld: [4]uint64{29, 10, 10, 100}, NormalSocket: [4]uint64{29, 20, 10, 105}, Parent: [2]uint64{29, 9}, BootID: "boot", CompatibilityV2SHA: "v2", CompatibilityV3SHA: "v3", PriorActivationSHA: "activation", RuntimeSHA: "runtime", TransitionPlanSHA: "plan", TransitionSHA: "transition", Unix: 12}
	v := terminalSocketReceipt{Format: 1, Phase: "dedicated_auth_socket_terminal_no_actor", AuthOld: r.AuthOld, NormalSocket: r.NormalSocket, Parent: r.Parent, AuthOldResult: "trigger-limit-hit", AuthPathAbsent: true, AuthListenerAbsent: true, AuthServiceActive: "inactive", AuthServiceSub: "dead", BootID: r.BootID, CompatibilityV2SHA: r.CompatibilityV2SHA, CompatibilityV3SHA: r.CompatibilityV3SHA, PriorActivationSHA: r.PriorActivationSHA, RuntimeSHA: r.RuntimeSHA, TransitionPlanSHA: r.TransitionPlanSHA, TransitionSHA: r.TransitionSHA, Unix: 11}
	if !terminalMatches(v, r) {
		t.Fatal("exact terminal rejected")
	}
	for _, f := range []func(*terminalSocketReceipt){func(x *terminalSocketReceipt) { x.AuthPathAbsent = false }, func(x *terminalSocketReceipt) { x.AuthListenerAbsent = false }, func(x *terminalSocketReceipt) { x.AuthServiceMainPID = 2 }, func(x *terminalSocketReceipt) { x.AuthOldResult = "success" }, func(x *terminalSocketReceipt) { x.RuntimeSHA = "other" }, func(x *terminalSocketReceipt) { x.Unix = 13 }} {
		x := v
		f(&x)
		if terminalMatches(x, r) {
			t.Fatal("invalid terminal accepted")
		}
	}
}
