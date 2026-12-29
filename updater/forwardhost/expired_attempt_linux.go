//go:build linux

package forwardhost

import (
	"bytes"
	"golang.org/x/sys/unix"
	"io"
	"os"
	"path/filepath"
	up "telecloud/updater"
	ba "telecloud/updater/bootstrapauth"
	hc "telecloud/updater/hostclient"
	"telecloud/updater/startup"
	tx "telecloud/updater/transaction"
	"time"
)

const (
	compatibilityFileV5    = "/etc/drivecloud-bootstrap-operator/forward-2.0.2-host-compatibility-v5.json"
	seventhArtifactRoot    = "/var/lib/drivecloud-bootstrap-operator/forward-2.0.7-host-signed-input"
	sixthSupervisorArchive = "/var/lib/drivecloud-bootstrap-operator/forward-2.0.7-host-history/drivecloud-update-supervisor.original-inode"
	expiredAttemptFile     = "/etc/drivecloud-bootstrap-operator/forward-2.0.2-expired-attempt-v3.json"
	privatePlanV3          = etc + "/forward-enrollment-context-v3.json"
	planPinV3              = etc + "/forward-enrollment-context-v3.sha256"
	expiredPurpose         = "drivecloud_private_primary_admin_forward_2_0_2_expired_challenge_successor_v1"
)

type expiredAttempt struct {
	AuthSocket          [4]uint64 `json:"auth_socket"`
	BootID              string    `json:"boot_id"`
	ChallengeBytes      int64     `json:"challenge_bytes"`
	ChallengeCtimeNS    int64     `json:"challenge_ctime_ns"`
	ChallengeDevice     uint64    `json:"challenge_device"`
	ChallengeInode      uint64    `json:"challenge_inode"`
	ChallengeMtimeNS    int64     `json:"challenge_mtime_ns"`
	CompatibilityV4SHA  string    `json:"compatibility_v4_sha256"`
	CompatibilityV5SHA  string    `json:"compatibility_v5_sha256"`
	ContextExpiresUnix  int64     `json:"context_expires_unix"`
	Format              int       `json:"format"`
	LedgerDevice        uint64    `json:"ledger_device"`
	LedgerInode         uint64    `json:"ledger_inode"`
	NoActorReceipt      bool      `json:"no_actor_receipt"`
	NormalSocket        [4]uint64 `json:"normal_socket"`
	Phase               string    `json:"phase"`
	PriorContextSHA     string    `json:"prior_context_sha256"`
	PriorForwardPlanSHA string    `json:"prior_forward_plan_sha256"`
	PriorTopologySHA    string    `json:"prior_topology_sha256"`
	RuntimeSHA          string    `json:"runtime_sha256"`
	SocketRenewalV2SHA  string    `json:"socket_renewal_v2_sha256"`
	TransitionPlanSHA   string    `json:"transition_plan_sha256"`
	TransitionSHA       string    `json:"transition_sha256"`
	Unix                int64     `json:"unix"`
}

func stripV4(c EnrollmentContext) EnrollmentContext {
	c.HostCompatibilityV5SHA = ""
	c.ExpiredAttemptSHA = ""
	c.PriorContextV2SHA = ""
	c.PriorForwardPlanV2SHA = ""
	c.PriorTopologySHA = ""
	c.Format = 3
	c.Purpose = renewedPurposeV2
	return c
}
func validExpiredShape(c EnrollmentContext) bool {
	if c.Format != 4 || c.Purpose != expiredPurpose || !validSuccessorShape(stripV4(c)) {
		return false
	}
	seen := map[string]bool{}
	for _, p := range []string{c.HostCompatibilityV3SHA, c.SocketRenewalSHA, c.TransitionPlanSHA, c.TransitionSHA, c.HostCompatibilityV4SHA, c.SocketRenewalV2SHA, c.PriorContextSHA, c.PriorForwardPlanSHA, c.HostCompatibilityV5SHA, c.ExpiredAttemptSHA, c.PriorContextV2SHA, c.PriorForwardPlanV2SHA, c.PriorTopologySHA} {
		if !validSHA(p) || seen[p] {
			return false
		}
		seen[p] = true
	}
	return true
}

// Inspect only protected metadata. Never open/read the prior nonce.
func retiredLedgerMatches(p ba.Plan, r expiredAttempt) bool {
	dir := ba.LedgerDir(p)
	if dir == "" || r.LedgerDevice == 0 || r.LedgerInode == 0 || r.ChallengeDevice == 0 || r.ChallengeInode == 0 || r.ChallengeBytes <= 0 || r.ChallengeBytes > 4096 || r.ChallengeCtimeNS <= 0 || r.ChallengeMtimeNS <= 0 {
		return false
	}
	for x := filepath.Dir(dir); ; x = filepath.Dir(x) {
		var s unix.Stat_t
		if unix.Lstat(x, &s) != nil || s.Mode&unix.S_IFMT != unix.S_IFDIR || s.Mode&0022 != 0 || s.Uid != 0 || s.Gid != 0 {
			return false
		}
		if x == "/" {
			break
		}
	}
	var d, a, b unix.Stat_t
	if unix.Lstat(dir, &d) != nil || d.Mode&0177777 != unix.S_IFDIR|0700 || d.Uid != 0 || d.Gid != 0 || uint64(d.Dev) != r.LedgerDevice || d.Ino != r.LedgerInode {
		return false
	}
	fd, e := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if e != nil {
		return false
	}
	f := os.NewFile(uintptr(fd), "retired-ledger")
	defer f.Close()
	if unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB) != nil || unix.Fstat(fd, &b) != nil || d.Dev != b.Dev || d.Ino != b.Ino {
		return false
	}
	names, e := f.Readdirnames(2)
	if e != nil && e != io.EOF || len(names) != 1 || names[0] != "challenge.json" {
		return false
	}
	if unix.Fstatat(fd, "challenge.json", &a, unix.AT_SYMLINK_NOFOLLOW) != nil || a.Mode&0177777 != unix.S_IFREG|0400 || a.Uid != 0 || a.Gid != 0 || a.Nlink != 1 || uint64(a.Dev) != r.ChallengeDevice || a.Ino != r.ChallengeInode || a.Size != r.ChallengeBytes || a.Ctim.Nano() != r.ChallengeCtimeNS || a.Mtim.Nano() != r.ChallengeMtimeNS {
		return false
	}
	return unix.Fstatat(fd, "challenge.json", &b, unix.AT_SYMLINK_NOFOLLOW) == nil && a == b && unix.Lstat(dir, &b) == nil && d.Dev == b.Dev && d.Ino == b.Ino && d.Ctim == b.Ctim
}

// Derive the exact predecessor from its protected on-disk context pin and
// canonical bytes. Shape alone confers no authority, and no caller can select
// a historical receipt that differs from the fixed actual root context.
func matchesExpiredPredecessor(c, old EnrollmentContext, pin, raw []byte, at time.Time) bool {
	if !validExpiredShape(c) || !validContextFormat(old) || old.Format != 3 ||
		string(pin) != c.PriorContextV2SHA+"\n" || sha(raw) != c.PriorContextV2SHA ||
		old.IssuedUnix <= 0 || old.ExpiresUnix <= old.IssuedUnix || old.ExpiresUnix-old.IssuedUnix > 300 ||
		c.IssuedUnix < old.ExpiresUnix || old.ExpiresUnix > at.Unix() || c.IssuedUnix > at.Unix() {
		return false
	}
	var actual EnrollmentContext
	if up.CanonicalDecode(raw, &actual) != nil || actual != old {
		return false
	}
	sameOld := stripV4(c)
	sameOld.IssuedUnix = old.IssuedUnix
	sameOld.ExpiresUnix = old.ExpiresUnix
	return sameOld == old
}
func expiredEvidence(c EnrollmentContext, at time.Time) (EnrollmentContext, socketRenewalReceiptV2, socketRenewalReceipt, expiredAttempt, error) {
	var old EnrollmentContext
	var r socketRenewalReceiptV2
	var first socketRenewalReceipt
	var v expiredAttempt
	if !validExpiredShape(c) {
		return old, r, first, v, refusal
	}
	pin, e := protected(planPinV2, 65)
	if e != nil || string(pin) != c.PriorContextV2SHA+"\n" {
		return old, r, first, v, refusal
	}
	raw, e := exact(privatePlanV2, c.PriorContextV2SHA, 65536)
	if e != nil || up.CanonicalDecode(raw, &old) != nil || !matchesExpiredPredecessor(c, old, pin, raw, at) {
		return old, r, first, v, refusal
	}
	p := ba.Plan{BootID: old.BootID, PlanSHA: c.PriorContextV2SHA, RuntimeSHA: ba.RuntimeSHA(old.Runtime), ReleaseSHA: old.Runtime.Identity.ArtifactSHA256, CID: old.Runtime.Run.CID, Version: old.Runtime.Identity.Version, ExpiresUnix: old.ExpiresUnix}
	var q startup.ForwardPlan
	raw, e = exact(startup.ForwardPlanFileV2, c.PriorForwardPlanV2SHA, 32768)
	if e != nil || up.CanonicalDecode(raw, &q) != nil || q.Format != 1 || !same(q, old, p) {
		return old, r, first, v, refusal
	}
	var topo hc.ForwardTopologyProof
	path := etc + "/forward-mount-topology-" + c.PriorContextV2SHA
	pin, e = protected(path+".sha256", 65)
	if e != nil || string(pin) != c.PriorTopologySHA+"\n" {
		return old, r, first, v, refusal
	}
	raw, e = exact(path+".json", c.PriorTopologySHA, 65536)
	if e != nil || up.CanonicalDecode(raw, &topo) != nil || topo.Format != 1 || topo.ContextSHA != p.PlanSHA || topo.PlanSHA != c.PriorForwardPlanV2SHA || topo.RuntimeSHA != p.RuntimeSHA || topo.IssuedUnix != old.IssuedUnix || topo.ExpiresUnix != old.ExpiresUnix || !validSHA(topo.InventorySHA) || !validSHA(topo.AliasSHA) {
		return old, r, first, v, refusal
	}
	r, first, e = readRenewalV2(old, time.Unix(old.IssuedUnix, 0))
	if e != nil {
		return old, r, first, v, e
	}
	raw, e = exact(expiredAttemptFile, c.ExpiredAttemptSHA, 65536)
	if e != nil || up.CanonicalDecode(raw, &v) != nil || v.Format != 3 || v.Phase != "expired_forward_challenge_retired_no_actor_v1" || !v.NoActorReceipt || v.BootID != c.BootID || v.AuthSocket != r.AuthNew || v.NormalSocket != r.NormalSocket || v.CompatibilityV4SHA != c.HostCompatibilityV4SHA || v.CompatibilityV5SHA != c.HostCompatibilityV5SHA || v.ContextExpiresUnix != old.ExpiresUnix || v.PriorContextSHA != c.PriorContextV2SHA || v.PriorForwardPlanSHA != c.PriorForwardPlanV2SHA || v.PriorTopologySHA != c.PriorTopologySHA || v.RuntimeSHA != p.RuntimeSHA || v.SocketRenewalV2SHA != c.SocketRenewalV2SHA || v.TransitionPlanSHA != c.TransitionPlanSHA || v.TransitionSHA != c.TransitionSHA || v.Unix < old.ExpiresUnix || v.Unix > at.Unix() || v.Unix > c.IssuedUnix || !retiredLedgerMatches(p, v) {
		return old, r, first, v, refusal
	}
	return old, r, first, v, nil
}
func VerifyHostExpiredAttemptSuccessor(c EnrollmentContext, priorInstallSHA, oldCompatibilityV2SHA string, at time.Time) (hc.ForwardEnrollmentMount, error) {
	var zero hc.ForwardEnrollmentMount
	if os.Geteuid() != 0 || os.Getegid() != 0 || !startup.UseForwardPlanV3() {
		return zero, refusal
	}
	old, r, first, v, e := expiredEvidence(c, at)
	if e != nil {
		return zero, e
	}
	id := c.Runtime.Identity
	if first.CompatibilityV2SHA != oldCompatibilityV2SHA {
		return zero, refusal
	}
	if _, e = verifyHostRenewalCompatibilityV2(old, priorInstallSHA, oldCompatibilityV2SHA, at, true); e != nil {
		return zero, refusal
	}
	raw, e := exact(compatibilityFileV5, c.HostCompatibilityV5SHA, 65536)
	var next compatibilityReceiptV2
	if e != nil || up.CanonicalDecode(raw, &next) != nil || next.Format != 1 || next.Phase != "signed_host_compatibility_v5_installed_not_activated" || next.ManagerReload || next.NormalServiceStarted || next.AuthServiceStarted || next.Unix < old.ExpiresUnix || next.Unix > v.Unix || next.PriorStageSHA != priorInstallSHA || next.PriorActivationSHA != first.PriorActivationSHA || next.PrecedingCompatibilitySHA != c.HostCompatibilityV4SHA || next.AuthSocket != first.AuthOld || next.NormalSocket != r.NormalSocket {
		return zero, refusal
	}
	b, e := exact(compatibilityFileV4, c.HostCompatibilityV4SHA, 65536)
	var prior compatibilityReceiptV2
	if e != nil || up.CanonicalDecode(b, &prior) != nil || next.Previous != prior.Current || next.Unix < prior.Unix || next.PriorStageSHA != prior.PriorStageSHA || next.PriorActivationSHA != prior.PriorActivationSHA || next.AuthSocket != prior.AuthSocket || next.NormalSocket != prior.NormalSocket {
		return zero, refusal
	}
	archive := prior.Installed[0]
	archive.Path = sixthSupervisorArchive
	if next.PriorSupervisor != archive || matchInstalled(archive, next.Previous.Members[0], sixthSupervisorArchive, 0500) != nil {
		return zero, refusal
	}
	floor := tx.Identity{Sequence: next.Previous.Sequence, Version: next.Previous.Version, Commit: next.Previous.Commit, Schema: id.Schema, ManifestSHA256: next.Previous.ManifestSHA, ArtifactSHA256: next.Previous.ArtifactSHA, ArtifactBytes: next.Previous.ArtifactBytes}
	if !floor.Valid() || floor.Sequence != 6 || floor.Version != "2.0.6" {
		return zero, refusal
	}
	b, e = protected(etc+"/policy.json", 16384)
	if e != nil {
		return zero, e
	}
	pol, e := up.DecodePolicy(b)
	if e != nil || pol.InstalledSequence != 1 || pol.InstalledVersion != "2.0.0" {
		return zero, refusal
	}
	if _, e = validateCompatRelease(pol, floor, next.Current, seventhArtifactRoot, "2.0.7", 7, at); e != nil {
		return zero, refusal
	}
	if next.Current.Members[0] == next.Previous.Members[0] || next.Installed[0].Dev == archive.Dev && next.Installed[0].Ino == archive.Ino {
		return zero, refusal
	}
	for i, path := range memberPaths {
		if i > 0 && (next.Current.Members[i] != prior.Current.Members[i] || next.Installed[i] != prior.Installed[i]) {
			return zero, refusal
		}
		if matchInstalled(next.Installed[i], next.Current.Members[i], path, memberModes[i]) != nil {
			return zero, refusal
		}
	}
	latest, e := exact(compatibilityFileV5, c.HostCompatibilityV5SHA, 65536)
	if e != nil || !bytes.Equal(raw, latest) {
		return zero, refusal
	}
	first.AuthNew = r.AuthNew
	if !mountedRenewedSocket(c.Runtime, first) {
		return zero, refusal
	}
	_, _, _, check, e := expiredEvidence(c, at)
	if e != nil || check != v {
		return zero, refusal
	}
	return hc.ForwardEnrollmentMount{ArtifactSHA: id.ArtifactSHA256, Device: r.AuthNew[0], Inode: r.AuthNew[1]}, nil
}
func renewedCapV3(c EnrollmentContext) (socketRenewalReceipt, hc.ForwardEnrollmentMount, error) {
	var zero hc.ForwardEnrollmentMount
	_, r, first, _, e := expiredEvidence(c, time.Unix(c.IssuedUnix, 0))
	if e != nil {
		return first, zero, e
	}
	first.AuthNew = r.AuthNew
	if !mountedRenewedSocket(c.Runtime, first) {
		return first, zero, refusal
	}
	return first, hc.ForwardEnrollmentMount{ArtifactSHA: c.Runtime.Identity.ArtifactSHA256, Device: r.AuthNew[0], Inode: r.AuthNew[1]}, nil
}
