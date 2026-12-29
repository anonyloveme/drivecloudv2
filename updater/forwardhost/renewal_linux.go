//go:build linux

package forwardhost

// The original dedicated listener was genuinely retired before any context or
// actor existed. Only the explicitly signed successor and append-only terminal
// plus renewal receipts may authorize its replacement. The application, its
// immutable runtime/data binding, normal socket and original proof remain fixed.

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
	up "telecloud/updater"
	ba "telecloud/updater/bootstrapauth"
	hc "telecloud/updater/hostclient"
	tx "telecloud/updater/transaction"
)

const (
	terminalFile           = "/etc/drivecloud-bootstrap-operator/forward-2.0.2-auth-socket-terminal-v1.json"
	renewalFile            = "/etc/drivecloud-bootstrap-operator/forward-2.0.2-auth-socket-renewal-v1.json"
	originalTransitionPlan = "/etc/drivecloud-bootstrap-operator/forward-2.0.2/plan.json"
	dedicatedParent        = "/run/drivecloud-bootstrap-auth"
	renewedPurpose         = "drivecloud_private_primary_admin_forward_2_0_2_renewed_socket_v1"
)

// Canonical compact JSON key order is the immutable operator receipt contract.
type terminalSocketReceipt struct {
	AuthListenerAbsent bool      `json:"auth_listener_absent"`
	AuthOld            [4]uint64 `json:"auth_old"`
	AuthOldResult      string    `json:"auth_old_result"`
	AuthPathAbsent     bool      `json:"auth_path_absent"`
	AuthServiceActive  string    `json:"auth_service_active"`
	AuthServiceMainPID int       `json:"auth_service_main_pid"`
	AuthServiceSub     string    `json:"auth_service_sub"`
	BootID             string    `json:"boot_id"`
	CompatibilityV2SHA string    `json:"compatibility_v2_sha256"`
	CompatibilityV3SHA string    `json:"compatibility_v3_sha256"`
	Format             int       `json:"format"`
	NormalSocket       [4]uint64 `json:"normal_socket"`
	Parent             [2]uint64 `json:"parent"`
	Phase              string    `json:"phase"`
	PriorActivationSHA string    `json:"prior_activation_sha256"`
	RuntimeSHA         string    `json:"runtime_sha256"`
	TransitionPlanSHA  string    `json:"transition_plan_sha256"`
	TransitionSHA      string    `json:"transition_sha256"`
	Unix               int64     `json:"unix"`
}

type socketRenewalReceipt struct {
	AuthNew              [4]uint64 `json:"auth_new"`
	AuthOld              [4]uint64 `json:"auth_old"`
	AuthOldResult        string    `json:"auth_old_result"`
	AuthServiceStarted   bool      `json:"auth_service_started"`
	BootID               string    `json:"boot_id"`
	CompatibilityV2SHA   string    `json:"compatibility_v2_sha256"`
	CompatibilityV3SHA   string    `json:"compatibility_v3_sha256"`
	Format               int       `json:"format"`
	ManagerReload        bool      `json:"manager_reload"`
	NormalServiceStarted bool      `json:"normal_service_started"`
	NormalSocket         [4]uint64 `json:"normal_socket"`
	Parent               [2]uint64 `json:"parent"`
	Phase                string    `json:"phase"`
	PriorActivationSHA   string    `json:"prior_activation_sha256"`
	ResetCount           int       `json:"reset_count"`
	RuntimeSHA           string    `json:"runtime_sha256"`
	StartCount           int       `json:"start_count"`
	TerminalSHA          string    `json:"terminal_sha256"`
	TransitionPlanSHA    string    `json:"transition_plan_sha256"`
	TransitionSHA        string    `json:"transition_sha256"`
	Unix                 int64     `json:"unix"`
}

func validContextFormat(c EnrollmentContext) bool {
	if c.Format == 4 {
		return validExpiredShape(c)
	}
	if c.HostCompatibilityV5SHA != "" || c.ExpiredAttemptSHA != "" || c.PriorContextV2SHA != "" || c.PriorForwardPlanV2SHA != "" || c.PriorTopologySHA != "" {
		return false
	}
	if c.Format == 3 {
		return validSuccessorShape(c)
	}
	if c.HostCompatibilityV4SHA != "" || c.SocketRenewalV2SHA != "" || c.PriorContextSHA != "" || c.PriorForwardPlanSHA != "" {
		return false
	}
	if c.Format == 1 {
		return c.Purpose == "drivecloud_private_primary_admin_forward_2_0_2" && c.HostCompatibilityV3SHA == "" && c.SocketRenewalSHA == "" && c.TransitionPlanSHA == ""
	}
	return c.Format == 2 && c.Purpose == renewedPurpose && validSHA(c.HostCompatibilityV3SHA) && validSHA(c.SocketRenewalSHA) && validSHA(c.TransitionPlanSHA) && c.HostCompatibilityV3SHA != c.SocketRenewalSHA && c.TransitionPlanSHA != c.TransitionSHA
}

func nonzeroSocket(s [4]uint64) bool {
	return s[0] != 0 && s[1] != 0 && s[2] != 0 && s[3] != 0
}
func newSocketLineage(old, cur, normal [4]uint64, parent [2]uint64) bool {
	return nonzeroSocket(old) && nonzeroSocket(cur) && nonzeroSocket(normal) && parent[0] != 0 && parent[1] != 0 &&
		old[0] == parent[0] && cur[0] == parent[0] && old[1] != cur[1] && old[2] == cur[2] && old[3] != cur[3] &&
		normal != old && normal != cur && parent[1] != old[1] && parent[1] != cur[1]
}
func terminalMatches(t terminalSocketReceipt, r socketRenewalReceipt) bool {
	return t.Format == 1 && t.Phase == "dedicated_auth_socket_terminal_no_actor" && t.AuthPathAbsent && t.AuthListenerAbsent &&
		t.AuthOldResult == "trigger-limit-hit" && t.AuthServiceActive == "inactive" && t.AuthServiceSub == "dead" && t.AuthServiceMainPID == 0 &&
		t.BootID == r.BootID && t.CompatibilityV2SHA == r.CompatibilityV2SHA && t.CompatibilityV3SHA == r.CompatibilityV3SHA &&
		t.AuthOld == r.AuthOld && t.NormalSocket == r.NormalSocket && t.Parent == r.Parent && t.PriorActivationSHA == r.PriorActivationSHA &&
		t.RuntimeSHA == r.RuntimeSHA && t.TransitionPlanSHA == r.TransitionPlanSHA && t.TransitionSHA == r.TransitionSHA &&
		t.Unix > 0 && t.Unix <= r.Unix
}

func readRenewal(want string, rt hc.RuntimeBinding, at time.Time) (socketRenewalReceipt, error) {
	var r socketRenewalReceipt
	b, e := exact(renewalFile, want, 65536)
	if e != nil || up.CanonicalDecode(b, &r) != nil || r.Format != 1 || r.Phase != "dedicated_auth_socket_renewed_no_actor" ||
		r.AuthOldResult != "trigger-limit-hit" || r.AuthServiceStarted || r.ManagerReload || r.NormalServiceStarted || r.ResetCount != 1 || r.StartCount != 1 ||
		!validSHA(r.CompatibilityV2SHA) || !validSHA(r.CompatibilityV3SHA) || !validSHA(r.TerminalSHA) || !validSHA(r.PriorActivationSHA) ||
		!validSHA(r.TransitionSHA) || !validSHA(r.TransitionPlanSHA) || r.RuntimeSHA != ba.RuntimeSHA(rt) || r.Unix <= 0 || r.Unix > at.Unix() ||
		!newSocketLineage(r.AuthOld, r.AuthNew, r.NormalSocket, r.Parent) {
		return socketRenewalReceipt{}, refusal
	}
	boot, e := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if e != nil || strings.TrimSpace(string(boot)) != r.BootID {
		return socketRenewalReceipt{}, refusal
	}
	tb, e := exact(terminalFile, r.TerminalSHA, 65536)
	var t terminalSocketReceipt
	if e != nil || up.CanonicalDecode(tb, &t) != nil || !terminalMatches(t, r) {
		return socketRenewalReceipt{}, refusal
	}
	return r, nil
}

func mountedRenewedSocket(rt hc.RuntimeBinding, r socketRenewalReceipt) bool {
	parts := strings.SplitN(rt.Seen.Process, "/", 3)
	if len(parts) != 3 {
		return false
	}
	pid, e := strconv.Atoi(parts[0])
	if e != nil || pid < 2 || strconv.Itoa(pid) != parts[0] {
		return false
	}
	mounted := filepath.Join("/proc", parts[0], "root", strings.TrimPrefix(dedicatedParent, "/"))
	var p, q unix.Stat_t
	if unix.Lstat(dedicatedParent, &p) != nil || p.Mode&0177777 != unix.S_IFDIR|0755 || p.Uid != 0 || p.Gid != 0 ||
		uint64(p.Dev) != r.Parent[0] || p.Ino != r.Parent[1] || unix.Lstat(mounted, &q) != nil || q.Dev != p.Dev || q.Ino != p.Ino || q.Mode != p.Mode || q.Uid != p.Uid || q.Gid != p.Gid {
		return false
	}
	entries, e := os.ReadDir(dedicatedParent)
	if e != nil || len(entries) != 1 || entries[0].Name() != "control.sock" {
		return false
	}
	for _, path := range []string{dedicatedParent + "/control.sock", mounted + "/control.sock"} {
		var s unix.Stat_t
		if unix.Lstat(path, &s) != nil || s.Mode&0177777 != unix.S_IFSOCK|0660 || s.Uid != 0 || s.Gid != 65532 ||
			uint64(s.Dev) != r.AuthNew[0] || s.Ino != r.AuthNew[1] {
			return false
		}
	}
	return actualSocket(dedicatedParent+"/control.sock", r.AuthNew) && actualSocket("/run/drivecloud-updater/control.sock", r.NormalSocket)
}

func renewedCap(c EnrollmentContext) (socketRenewalReceipt, hc.ForwardEnrollmentMount, error) {
	if c.Format == 4 {
		return renewedCapV3(c)
	}
	if c.Format == 3 {
		return renewedCapV2(c)
	}
	var zero hc.ForwardEnrollmentMount
	if c.Format != 2 || !validContextFormat(c) {
		return socketRenewalReceipt{}, zero, refusal
	}
	r, e := readRenewal(c.SocketRenewalSHA, c.Runtime, time.Unix(c.IssuedUnix, 0))
	if e != nil || r.CompatibilityV3SHA != c.HostCompatibilityV3SHA || r.TransitionSHA != c.TransitionSHA || r.TransitionPlanSHA != c.TransitionPlanSHA || !mountedRenewedSocket(c.Runtime, r) {
		return socketRenewalReceipt{}, zero, refusal
	}
	return r, hc.ForwardEnrollmentMount{ArtifactSHA: c.Runtime.Identity.ArtifactSHA256, Device: r.AuthNew[0], Inode: r.AuthNew[1]}, nil
}

// VerifyHostRenewalCompatibility is the sole explicit successor path. It pins
// the historical original plan and transition; it never edits them or accepts
// arbitrary replacement evidence, and it checks the actual new dedicated
// listener and original normal listener against immutable signed host bytes.
func VerifyHostRenewalCompatibility(runtimeID tx.Identity, priorInstallSHA, oldCompatibilityV2SHA, signedHostV3SHA, socketRenewalSHA, transitionPlanSHA, transitionSHA string, rt hc.RuntimeBinding, at time.Time) (hc.ForwardEnrollmentMount, error) {
	var zero hc.ForwardEnrollmentMount
	if os.Geteuid() != 0 || os.Getegid() != 0 || rt.Identity != runtimeID || !runtimeID.Valid() || runtimeID.Sequence != 2 || runtimeID.Version != "2.0.2" {
		return zero, refusal
	}
	r, e := readRenewal(socketRenewalSHA, rt, at)
	if e != nil || r.CompatibilityV2SHA != oldCompatibilityV2SHA || r.CompatibilityV3SHA != signedHostV3SHA || r.TransitionPlanSHA != transitionPlanSHA || r.TransitionSHA != transitionSHA {
		return zero, refusal
	}
	var p struct {
		BootID                                    string
		Format                                    int
		HostCompatibilitySHA, SignedHostBundleSHA string
		Target                                    tx.Identity
		Enrollment                                hc.ForwardEnrollmentMount
	}
	b, e := exact(originalTransitionPlan, transitionPlanSHA, 65536)
	if e != nil || json.Unmarshal(b, &p) != nil || p.Format != 1 || p.BootID != r.BootID || p.Target != runtimeID || p.HostCompatibilitySHA != oldCompatibilityV2SHA || p.SignedHostBundleSHA != priorInstallSHA ||
		p.Enrollment.ArtifactSHA != runtimeID.ArtifactSHA256 || p.Enrollment.Device != r.AuthOld[0] || p.Enrollment.Inode != r.AuthOld[1] {
		return zero, refusal
	}
	b, e = exact(operator+"/forward-2.0.2-transition.json", transitionSHA, 1<<20)
	var t transitionProof
	if e != nil || json.Unmarshal(b, &t) != nil || t.Format != 1 || t.Phase != "forward_2_0_2_promoted_private" || t.BootID != r.BootID || t.TargetRuntime != rt ||
		t.HostCompatibilitySHA != oldCompatibilityV2SHA || t.SignedHostBundleSHA != priorInstallSHA || t.TimeUnix <= 0 || t.TimeUnix > r.Unix {
		return zero, refusal
	}
	b, e = exact(compatibilityFileV3, signedHostV3SHA, 65536)
	var v compatibilityReceiptV2
	if e != nil || up.CanonicalDecode(b, &v) != nil || v.PriorActivationSHA != r.PriorActivationSHA || v.AuthSocket != r.AuthOld || v.NormalSocket != r.NormalSocket || v.Unix > r.Unix {
		return zero, refusal
	}
	if verifyRenewedCompatibility(runtimeID, priorInstallSHA, oldCompatibilityV2SHA, signedHostV3SHA, r.AuthOld, r.AuthNew, at) != nil || !mountedRenewedSocket(rt, r) {
		return zero, refusal
	}
	after, e := readRenewal(socketRenewalSHA, rt, at)
	if e != nil || after != r {
		return zero, refusal
	}
	return hc.ForwardEnrollmentMount{ArtifactSHA: runtimeID.ArtifactSHA256, Device: r.AuthNew[0], Inode: r.AuthNew[1]}, nil
}

func listenerMatchesRenewal(l *net.UnixListener, want [4]uint64) bool {
	if l == nil || !nonzeroSocket(want) {
		return false
	}
	raw, e := l.SyscallConn()
	if e != nil {
		return false
	}
	ok := false
	e = raw.Control(func(fd uintptr) {
		var s unix.Stat_t
		ok = unix.Fstat(int(fd), &s) == nil && s.Mode&unix.S_IFMT == unix.S_IFSOCK && uint64(s.Dev) == want[2] && s.Ino == want[3]
	})
	return e == nil && ok
}
