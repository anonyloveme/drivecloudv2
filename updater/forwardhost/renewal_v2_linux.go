//go:build linux

package forwardhost

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"
	up "telecloud/updater"
	ba "telecloud/updater/bootstrapauth"
	hc "telecloud/updater/hostclient"
	"telecloud/updater/startup"
	tx "telecloud/updater/transaction"
)

const (
	compatibilityFileV4    = "/etc/drivecloud-bootstrap-operator/forward-2.0.2-host-compatibility-v4.json"
	sixthArtifactRoot      = "/var/lib/drivecloud-bootstrap-operator/forward-2.0.6-host-signed-input"
	fifthSupervisorArchive = "/var/lib/drivecloud-bootstrap-operator/forward-2.0.6-host-history/drivecloud-update-supervisor.original-inode"
	terminalFileV2         = "/etc/drivecloud-bootstrap-operator/forward-2.0.2-auth-socket-terminal-v2.json"
	renewalFileV2          = "/etc/drivecloud-bootstrap-operator/forward-2.0.2-auth-socket-renewal-v2.json"
	privatePlanV2          = etc + "/forward-enrollment-context-v2.json"
	planPinV2              = etc + "/forward-enrollment-context-v2.sha256"
	renewedPurposeV2       = "drivecloud_private_primary_admin_forward_2_0_2_renewed_socket_v2"
	priorContextSHA206     = "140091579e9c6b052c6858f380c2dd1b8fe18092b6c4d9204a5a61d9fbfa9da5"
	priorPlanSHA206        = "ef9e8c9ba1645b6dde73f99dc9e0f318ca2283281e7b6209b31c58fbd56718b5"
	priorRenewalSHA206     = "86c709b57ac959f0182282636e165c0f1552f91d23dda001524310523eadc929"
	priorHostSHA206        = "37543521554d0730ddfbf305a145e5fa2d4943b320bc9968e22d6e128a797f50"
)

// Fixed, versioned root paths only. A partial successor must refuse, never
// resurrect the expired failed enrollment. Startup shares the same selection.
func activeContextPaths() (string, string, bool) {
	if startup.UseForwardPlanV3() {
		return privatePlanV3, planPinV3, true
	}
	if startup.UseForwardPlanV2() {
		return privatePlanV2, planPinV2, true
	}
	return privatePlan, planPin, false
}

// Sorted JSON key order, matching the append-only operator receipts.
type terminalSocketReceiptV2 struct {
	AuthListenerAbsent  bool      `json:"auth_listener_absent"`
	AuthOld             [4]uint64 `json:"auth_old"`
	AuthOldResult       string    `json:"auth_old_result"`
	AuthPathAbsent      bool      `json:"auth_path_absent"`
	AuthServiceActive   string    `json:"auth_service_active"`
	AuthServiceMainPID  int       `json:"auth_service_main_pid"`
	AuthServiceResult   string    `json:"auth_service_result"`
	AuthServiceStatus   int       `json:"auth_service_status"`
	AuthServiceSub      string    `json:"auth_service_sub"`
	BootID              string    `json:"boot_id"`
	CompatibilityV3SHA  string    `json:"compatibility_v3_sha256"`
	CompatibilityV4SHA  string    `json:"compatibility_v4_sha256"`
	Format              int       `json:"format"`
	LedgerDevice        uint64    `json:"ledger_device"`
	LedgerEmpty         bool      `json:"ledger_empty"`
	LedgerInode         uint64    `json:"ledger_inode"`
	NormalSocket        [4]uint64 `json:"normal_socket"`
	Parent              [2]uint64 `json:"parent"`
	Phase               string    `json:"phase"`
	PriorContextSHA     string    `json:"prior_context_sha256"`
	PriorForwardPlanSHA string    `json:"prior_forward_plan_sha256"`
	PriorRenewalSHA     string    `json:"prior_renewal_sha256"`
	RuntimeSHA          string    `json:"runtime_sha256"`
	TransitionPlanSHA   string    `json:"transition_plan_sha256"`
	TransitionSHA       string    `json:"transition_sha256"`
	Unix                int64     `json:"unix"`
}
type socketRenewalReceiptV2 struct {
	AuthNew              [4]uint64 `json:"auth_new"`
	AuthOld              [4]uint64 `json:"auth_old"`
	AuthServiceStarted   bool      `json:"auth_service_started"`
	BootID               string    `json:"boot_id"`
	CompatibilityV3SHA   string    `json:"compatibility_v3_sha256"`
	CompatibilityV4SHA   string    `json:"compatibility_v4_sha256"`
	Format               int       `json:"format"`
	LedgerDevice         uint64    `json:"ledger_device"`
	LedgerInode          uint64    `json:"ledger_inode"`
	ManagerReload        bool      `json:"manager_reload"`
	NormalServiceStarted bool      `json:"normal_service_started"`
	NormalSocket         [4]uint64 `json:"normal_socket"`
	Parent               [2]uint64 `json:"parent"`
	Phase                string    `json:"phase"`
	PriorContextSHA      string    `json:"prior_context_sha256"`
	PriorForwardPlanSHA  string    `json:"prior_forward_plan_sha256"`
	PriorRenewalSHA      string    `json:"prior_renewal_sha256"`
	ResetCount           int       `json:"reset_count"`
	RuntimeSHA           string    `json:"runtime_sha256"`
	ServiceResetCount    int       `json:"service_reset_count"`
	StartCount           int       `json:"start_count"`
	TerminalSHA          string    `json:"terminal_sha256"`
	TransitionPlanSHA    string    `json:"transition_plan_sha256"`
	TransitionSHA        string    `json:"transition_sha256"`
	Unix                 int64     `json:"unix"`
}

func validSuccessorShape(c EnrollmentContext) bool {
	if c.Format != 3 || c.Purpose != renewedPurposeV2 || c.PriorContextSHA != priorContextSHA206 || c.PriorForwardPlanSHA != priorPlanSHA206 || c.HostCompatibilityV3SHA != priorHostSHA206 || c.SocketRenewalSHA != priorRenewalSHA206 {
		return false
	}
	seen := make(map[string]bool)
	for _, p := range []string{c.HostCompatibilityV3SHA, c.SocketRenewalSHA, c.TransitionPlanSHA, c.TransitionSHA, c.HostCompatibilityV4SHA, c.SocketRenewalV2SHA, c.PriorContextSHA, c.PriorForwardPlanSHA} {
		if !validSHA(p) || seen[p] {
			return false
		}
		seen[p] = true
	}
	return true
}
func exactOldEmptyLedger(p ba.Plan, dev, ino uint64) bool {
	dir := ba.LedgerDir(p)
	if dir == "" || (dev == 0) != (ino == 0) {
		return false
	}
	for p := filepath.Dir(dir); ; p = filepath.Dir(p) {
		var s unix.Stat_t
		if unix.Lstat(p, &s) != nil || s.Mode&unix.S_IFMT != unix.S_IFDIR || s.Mode&0022 != 0 || s.Uid != 0 || s.Gid != 0 {
			return false
		}
		if p == "/" {
			break
		}
	}
	var before, after unix.Stat_t
	if unix.Lstat(dir, &before) != nil || before.Mode&0177777 != unix.S_IFDIR|0700 || before.Uid != 0 || before.Gid != 0 || dev != 0 && (uint64(before.Dev) != dev || before.Ino != ino) {
		return false
	}
	fd, e := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if e != nil {
		return false
	}
	f := os.NewFile(uintptr(fd), "prior-ledger")
	defer f.Close()
	// No amount of expired or rejected actor evidence is equivalent to zero
	// files. Never open a challenge, nonce, actor or receipt from this directory.
	if e = unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); e != nil {
		return false
	}
	if unix.Fstat(fd, &after) != nil || before.Dev != after.Dev || before.Ino != after.Ino {
		return false
	}
	names, e := f.Readdirnames(1)
	return e == io.EOF && len(names) == 0 && unix.Lstat(dir, &after) == nil && before.Dev == after.Dev && before.Ino == after.Ino && before.Ctim == after.Ctim && before.Mode == after.Mode && before.Uid == after.Uid && before.Gid == after.Gid
}

func predecessorContext(c EnrollmentContext) (EnrollmentContext, error) {
	var old EnrollmentContext
	pin, e := protected(planPin, 65)
	if e != nil || string(pin) != c.PriorContextSHA+"\n" {
		return old, refusal
	}
	raw, e := exact(privatePlan, c.PriorContextSHA, 65536)
	if e != nil || up.CanonicalDecode(raw, &old) != nil || !validContextFormat(old) || old.Format != 2 || old.IssuedUnix <= 0 || old.ExpiresUnix <= old.IssuedUnix || old.ExpiresUnix-old.IssuedUnix > 300 || c.IssuedUnix < old.ExpiresUnix {
		return old, refusal
	}
	compare := c
	compare.Format = old.Format
	compare.Purpose = old.Purpose
	compare.IssuedUnix = old.IssuedUnix
	compare.ExpiresUnix = old.ExpiresUnix
	compare.HostCompatibilityV4SHA = ""
	compare.SocketRenewalV2SHA = ""
	compare.PriorContextSHA = ""
	compare.PriorForwardPlanSHA = ""
	if compare != old {
		return old, refusal
	}
	var q startup.ForwardPlan
	raw, e = exact(startup.ForwardPlanFile, c.PriorForwardPlanSHA, 32768)
	p := ba.Plan{BootID: old.BootID, PlanSHA: c.PriorContextSHA, RuntimeSHA: ba.RuntimeSHA(old.Runtime), ReleaseSHA: old.Runtime.Identity.ArtifactSHA256, CID: old.Runtime.Run.CID, Version: old.Runtime.Identity.Version, ExpiresUnix: old.ExpiresUnix}
	if e != nil || up.CanonicalDecode(raw, &q) != nil || q.Format != 1 || !same(q, old, p) || !exactOldEmptyLedger(p, 0, 0) {
		return old, refusal
	}
	return old, nil
}
func terminalMatchesV2(t terminalSocketReceiptV2, r socketRenewalReceiptV2) bool {
	return t.Format == 2 && t.Phase == "dedicated_auth_socket_terminal_context_no_actor_v2" && t.AuthListenerAbsent && t.AuthPathAbsent && t.LedgerEmpty && t.LedgerDevice != 0 && t.LedgerInode != 0 && t.LedgerDevice == r.LedgerDevice && t.LedgerInode == r.LedgerInode && t.AuthOldResult == "service-start-limit-hit" && t.AuthServiceActive == "failed" && t.AuthServiceSub == "failed" && t.AuthServiceResult == "exit-code" && t.AuthServiceStatus == 2 && t.AuthServiceMainPID == 0 &&
		t.BootID == r.BootID && t.CompatibilityV3SHA == r.CompatibilityV3SHA && t.CompatibilityV4SHA == r.CompatibilityV4SHA && t.AuthOld == r.AuthOld && t.NormalSocket == r.NormalSocket && t.Parent == r.Parent && t.PriorContextSHA == r.PriorContextSHA && t.PriorForwardPlanSHA == r.PriorForwardPlanSHA && t.PriorRenewalSHA == r.PriorRenewalSHA &&
		t.RuntimeSHA == r.RuntimeSHA && t.TransitionPlanSHA == r.TransitionPlanSHA && t.TransitionSHA == r.TransitionSHA && t.Unix > 0 && t.Unix <= r.Unix
}

func readRenewalV2(c EnrollmentContext, at time.Time) (socketRenewalReceiptV2, socketRenewalReceipt, error) {
	var r socketRenewalReceiptV2
	var first socketRenewalReceipt
	if !validSuccessorShape(c) {
		return r, first, refusal
	}
	old, e := predecessorContext(c)
	if e != nil {
		return r, first, e
	}
	first, e = readRenewal(c.SocketRenewalSHA, c.Runtime, time.Unix(old.IssuedUnix, 0))
	if e != nil {
		return r, first, e
	}
	raw, e := exact(renewalFileV2, c.SocketRenewalV2SHA, 65536)
	if e != nil || up.CanonicalDecode(raw, &r) != nil || r.Format != 2 || r.Phase != "dedicated_auth_socket_renewed_no_actor_v2" || r.AuthServiceStarted || r.ManagerReload || r.NormalServiceStarted || r.ResetCount != 1 || r.ServiceResetCount != 1 || r.StartCount != 1 || !validSHA(r.TerminalSHA) || r.Unix < old.IssuedUnix || r.Unix > at.Unix() || r.Unix > c.IssuedUnix ||
		r.BootID != c.BootID || r.CompatibilityV3SHA != c.HostCompatibilityV3SHA || r.CompatibilityV4SHA != c.HostCompatibilityV4SHA || r.PriorContextSHA != c.PriorContextSHA || r.PriorForwardPlanSHA != c.PriorForwardPlanSHA || r.PriorRenewalSHA != c.SocketRenewalSHA || r.TransitionPlanSHA != c.TransitionPlanSHA || r.TransitionSHA != c.TransitionSHA || r.RuntimeSHA != ba.RuntimeSHA(c.Runtime) || first.AuthNew != r.AuthOld || first.Parent != r.Parent || first.NormalSocket != r.NormalSocket || first.BootID != r.BootID || first.RuntimeSHA != r.RuntimeSHA || first.CompatibilityV3SHA != r.CompatibilityV3SHA || first.TransitionPlanSHA != r.TransitionPlanSHA || first.TransitionSHA != r.TransitionSHA || !newSocketLineage(r.AuthOld, r.AuthNew, r.NormalSocket, r.Parent) || !newSocketLineage(first.AuthOld, r.AuthNew, r.NormalSocket, r.Parent) {
		return r, first, refusal
	}
	var t terminalSocketReceiptV2
	raw, e = exact(terminalFileV2, r.TerminalSHA, 65536)
	if e != nil || up.CanonicalDecode(raw, &t) != nil || !terminalMatchesV2(t, r) || t.Unix < old.IssuedUnix || t.Unix < first.Unix {
		return r, first, refusal
	}
	oldPlan := ba.Plan{BootID: old.BootID, PlanSHA: c.PriorContextSHA, RuntimeSHA: ba.RuntimeSHA(old.Runtime), ReleaseSHA: old.Runtime.Identity.ArtifactSHA256, CID: old.Runtime.Run.CID, Version: old.Runtime.Identity.Version, ExpiresUnix: old.ExpiresUnix}
	if r.LedgerDevice == 0 || r.LedgerInode == 0 || !exactOldEmptyLedger(oldPlan, r.LedgerDevice, r.LedgerInode) {
		return r, first, refusal
	}
	return r, first, nil
}

func verifySixthCompatibilityAt(runtimeID tx.Identity, priorInstallSHA, oldCompatibilityV2SHA string, c EnrollmentContext, first socketRenewalReceipt, r socketRenewalReceiptV2, at time.Time, archived bool) error {
	if verifyRenewedCompatibilityAt(runtimeID, priorInstallSHA, oldCompatibilityV2SHA, c.HostCompatibilityV3SHA, first.AuthOld, r.AuthNew, at, true) != nil {
		return refusal
	}
	raw, e := exact(compatibilityFileV4, c.HostCompatibilityV4SHA, 65536)
	var v compatibilityReceiptV2
	if e != nil || up.CanonicalDecode(raw, &v) != nil || v.Format != 1 || v.Phase != "signed_host_compatibility_v4_installed_not_activated" || v.ManagerReload || v.NormalServiceStarted || v.AuthServiceStarted || v.Unix <= 0 || v.Unix > r.Unix || v.Unix > at.Unix() || v.PriorStageSHA != priorInstallSHA || v.PriorActivationSHA != first.PriorActivationSHA || v.PrecedingCompatibilitySHA != c.HostCompatibilityV3SHA || v.AuthSocket != first.AuthOld || v.NormalSocket != r.NormalSocket {
		return refusal
	}
	priorRaw, e := exact(compatibilityFileV3, c.HostCompatibilityV3SHA, 65536)
	var prior compatibilityReceiptV2
	if e != nil || up.CanonicalDecode(priorRaw, &prior) != nil || v.Previous != prior.Current || v.Unix < prior.Unix || v.PriorStageSHA != prior.PriorStageSHA || v.PriorActivationSHA != prior.PriorActivationSHA || v.NormalSocket != prior.NormalSocket || v.AuthSocket != prior.AuthSocket {
		return refusal
	}
	old := prior.Installed[0]
	old.Path = fifthSupervisorArchive
	if v.PriorSupervisor != old || matchInstalled(old, v.Previous.Members[0], fifthSupervisorArchive, 0500) != nil {
		return refusal
	}
	floor := tx.Identity{Sequence: v.Previous.Sequence, Version: v.Previous.Version, Commit: v.Previous.Commit, Schema: runtimeID.Schema, ManifestSHA256: v.Previous.ManifestSHA, ArtifactSHA256: v.Previous.ArtifactSHA, ArtifactBytes: v.Previous.ArtifactBytes}
	if !floor.Valid() || floor.Sequence != 5 || floor.Version != "2.0.5" {
		return refusal
	}
	polRaw, e := protected(etc+"/policy.json", 16384)
	if e != nil {
		return refusal
	}
	pol, e := up.DecodePolicy(polRaw)
	if e != nil || pol.InstalledSequence != 1 || pol.InstalledVersion != "2.0.0" {
		return refusal
	}
	if _, e = validateCompatRelease(pol, floor, v.Current, sixthArtifactRoot, "2.0.6", 6, at); e != nil {
		return refusal
	}
	if v.Current.Members[0] == v.Previous.Members[0] || v.Installed[0].Dev == v.PriorSupervisor.Dev && v.Installed[0].Ino == v.PriorSupervisor.Ino {
		return refusal
	}
	for i, path := range memberPaths {
		if i > 0 && (v.Current.Members[i] != v.Previous.Members[i] || v.Installed[i] != prior.Installed[i]) {
			return refusal
		}
		observed := v.Installed[i]
		if archived && i == 0 {
			path = sixthSupervisorArchive
			observed.Path = path
		}
		if matchInstalled(observed, v.Current.Members[i], path, memberModes[i]) != nil {
			return refusal
		}
	}
	latest, e := exact(compatibilityFileV4, c.HostCompatibilityV4SHA, 65536)
	if e != nil || !bytes.Equal(latest, raw) || !actualSocket("/run/drivecloud-updater/control.sock", r.NormalSocket) || !actualSocket(dedicatedParent+"/control.sock", r.AuthNew) {
		return refusal
	}
	return nil
}

// VerifyHostRenewalCompatibilityV2 accepts only the actual failed context's
// append-only successor. No fallback to old auth listener, old context or
// earlier signed host receipt, no policy or application runtime replacement.
func VerifyHostRenewalCompatibilityV2(c EnrollmentContext, priorInstallSHA, oldCompatibilityV2SHA string, at time.Time) (hc.ForwardEnrollmentMount, error) {
	if startup.UseForwardPlanV3() {
		return hc.ForwardEnrollmentMount{}, refusal
	}
	return verifyHostRenewalCompatibilityV2(c, priorInstallSHA, oldCompatibilityV2SHA, at, false)
}
func verifyHostRenewalCompatibilityV2(c EnrollmentContext, priorInstallSHA, oldCompatibilityV2SHA string, at time.Time, archived bool) (hc.ForwardEnrollmentMount, error) {
	var zero hc.ForwardEnrollmentMount
	rt := c.Runtime
	id := rt.Identity
	if os.Geteuid() != 0 || os.Getegid() != 0 || !id.Valid() || id.Sequence != 2 || id.Version != "2.0.2" || !startup.UseForwardPlanV2() {
		return zero, refusal
	}
	r, first, e := readRenewalV2(c, at)
	if e != nil || first.CompatibilityV2SHA != oldCompatibilityV2SHA {
		return zero, refusal
	}
	var p struct {
		BootID                                    string
		Format                                    int
		HostCompatibilitySHA, SignedHostBundleSHA string
		Target                                    tx.Identity
		Enrollment                                hc.ForwardEnrollmentMount
	}
	b, e := exact(originalTransitionPlan, c.TransitionPlanSHA, 65536)
	if e != nil || json.Unmarshal(b, &p) != nil || p.Format != 1 || p.BootID != first.BootID || p.Target != id || p.HostCompatibilitySHA != oldCompatibilityV2SHA || p.SignedHostBundleSHA != priorInstallSHA || p.Enrollment.ArtifactSHA != id.ArtifactSHA256 || p.Enrollment.Device != first.AuthOld[0] || p.Enrollment.Inode != first.AuthOld[1] {
		return zero, refusal
	}
	b, e = exact(operator+"/forward-2.0.2-transition.json", c.TransitionSHA, 1<<20)
	var t transitionProof
	if e != nil || json.Unmarshal(b, &t) != nil || t.Format != 1 || t.Phase != "forward_2_0_2_promoted_private" || t.BootID != first.BootID || t.TargetRuntime != rt || t.HostCompatibilitySHA != oldCompatibilityV2SHA || t.SignedHostBundleSHA != priorInstallSHA || t.TimeUnix <= 0 || t.TimeUnix > first.Unix {
		return zero, refusal
	}
	b, e = exact(compatibilityFileV3, c.HostCompatibilityV3SHA, 65536)
	var prev compatibilityReceiptV2
	if e != nil || up.CanonicalDecode(b, &prev) != nil || prev.PriorActivationSHA != first.PriorActivationSHA || prev.AuthSocket != first.AuthOld || prev.NormalSocket != first.NormalSocket || prev.Unix > first.Unix {
		return zero, refusal
	}
	if verifySixthCompatibilityAt(id, priorInstallSHA, oldCompatibilityV2SHA, c, first, r, at, archived) != nil {
		return zero, refusal
	}
	first.AuthNew = r.AuthNew
	if !mountedRenewedSocket(rt, first) {
		return zero, refusal
	}
	check, _, e := readRenewalV2(c, at)
	if e != nil || check != r {
		return zero, refusal
	}
	return hc.ForwardEnrollmentMount{ArtifactSHA: id.ArtifactSHA256, Device: r.AuthNew[0], Inode: r.AuthNew[1]}, nil
}

func renewedCapV2(c EnrollmentContext) (socketRenewalReceipt, hc.ForwardEnrollmentMount, error) {
	var zero hc.ForwardEnrollmentMount
	r, first, e := readRenewalV2(c, time.Unix(c.IssuedUnix, 0))
	if e != nil {
		return first, zero, e
	}
	first.AuthNew = r.AuthNew
	if !mountedRenewedSocket(c.Runtime, first) {
		return first, zero, refusal
	}
	return first, hc.ForwardEnrollmentMount{ArtifactSHA: c.Runtime.Identity.ArtifactSHA256, Device: r.AuthNew[0], Inode: r.AuthNew[1]}, nil
}
