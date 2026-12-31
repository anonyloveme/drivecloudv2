//go:build linux

package hosttransition

import (
	"context"
	"golang.org/x/sys/unix"
	"sync"
	tx "telecloud/updater/transaction"
	"time"
)

// HostAuthority is the host-side prerequisite for direct recovery, not
// application, backup, session, job, projection or Apply authority. Fields
// cannot be supplied from JSON/caller bytes or callbacks. The
// concrete OpenHostAuthority constructor authenticates all protected
// installation journals and independently signed profile review first.
type HostAuthority struct {
	mu        sync.Mutex
	candidate *privateCandidate
}

func (h *HostAuthority) Close() {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.candidate != nil {
		h.candidate.close()
		h.candidate = nil
	}
}
func (h *HostAuthority) record() (completionReceipt, bool) {
	if h == nil {
		return completionReceipt{}, false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.candidate == nil || h.candidate.observation == nil {
		return completionReceipt{}, false
	}
	return h.candidate.observation.completion, true
}
func (h *HostAuthority) Base() tx.Identity         { r, _ := h.record(); return r.Base }
func (h *HostAuthority) Target() tx.Identity       { r, _ := h.record(); return r.Current.identity() }
func (h *HostAuthority) OldHostSHA() string        { r, _ := h.record(); return r.OldReceiptSHA }
func (h *HostAuthority) ForwardRecordSHA() string  { r, _ := h.record(); return r.ForwardRecordSHA }
func (h *HostAuthority) ForwardOpenSHA() string    { r, _ := h.record(); return r.ForwardOpenSHA }
func (h *HostAuthority) HostProfileSHA() string    { r, _ := h.record(); return r.HostProfileSHA }
func (h *HostAuthority) GenesisRuntimeSHA() string { r, _ := h.record(); return r.GenesisRuntimeSHA }
func (h *HostAuthority) BootID() string            { r, _ := h.record(); return r.BootID }
func (h *HostAuthority) ObservedUnix() int64       { r, _ := h.record(); return r.CommittedUnix }
func (h *HostAuthority) ProfileMarker() (string, string) {
	r, _ := h.record()
	return r.PrivilegesSHA, r.BackupABISHA
}
func (h *HostAuthority) SignerSHA() string {
	if _, ok := h.record(); ok {
		return publicKeySHA
	}
	return ""
}
func (h *HostAuthority) HostInstallSHA() string {
	if h == nil {
		return ""
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.candidate == nil {
		return ""
	}
	return sha(h.candidate.observation.completionRaw)
}
func (h *HostAuthority) RestoreIntentSHA() string {
	if h == nil {
		return ""
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.candidate == nil {
		return ""
	}
	return sha(h.candidate.observation.restoreRaw)
}

// Protected file generation checks for ongoing host authority. During the
// actual installation/readback all ancestor timestamps were compared by
// stable(); long-lived checks preserve exact parent inode/ownership/mode, but
// sibling entries (e.g. actual capability publication) can legally change a
// directory timestamp. Final evidence file descriptor/path remains exact
// complete metadata including mtime/ctime; no content or inode replacement.
func (p *protectedFile) generationStable() bool {
	if p == nil || p.file == nil || len(p.parents) == 0 {
		return false
	}
	for _, d := range p.parents {
		a, e := fdStamp(int(d.file.Fd()))
		b, f := pathStamp(d.path)
		if e != nil || f != nil || !secureDirectory(a, owner{0, 0}) || !secureDirectory(b, owner{0, 0}) ||
			a.dev != d.pin.dev || a.ino != d.pin.ino || a.mode != d.pin.mode || b.dev != a.dev || b.ino != a.ino || b.mode != a.mode {
			return false
		}
	}
	a, e := fdStamp(int(p.file.Fd()))
	b, f := pathStamp(p.path)
	return e == nil && f == nil && a == p.pin && b == p.pin
}
func (c *privateCandidate) liveGenerationStable(ctx context.Context) bool {
	if c == nil || c.observation == nil || c.proc == nil || !c.proc.stable() || c.subject != nil && !c.subject.current(ctx) {
		return false
	}
	o := c.observation
	for _, p := range o.files {
		if !p.generationStable() {
			return false
		}
	}
	return actualBootMatches(o.completion.BootID) && actualListenerMatches(o.completion.LiveNormal.Tuple) &&
		verifyStockFirstRow() == nil && currentManagerMatches(ctx, c, c.journal) && c.proc.stable()
}
func knownGate(point GatePoint) bool {
	switch point {
	case GateDaemon, GateRunBeforeOpen, GateFactory, GateAdmissionHandle, GateCheckLedger,
		GateIssueApproval, GateEngineStart, GateResolve, GateStillEligible, GateFetchSelected,
		GateProofHelper, GateMountHelper, GateProjectionBinding, GateBackupSelection:
		return true
	default:
		return false
	}
}

// RequireHost is only a necessary host proof guard, NOT authorization for
// the named action. The caller must retain the stock session/state/selection,
// current signed eligibility and actual separately validated C scope gates.
func (h *HostAuthority) RequireHost(ctx context.Context, point GatePoint) error {
	if h == nil || ctx == nil || ctx.Err() != nil || !knownGate(point) {
		return errRefused
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.candidate == nil || !h.candidate.liveGenerationStable(ctx) || ctx.Err() != nil {
		return errRefused
	}
	return nil
}

// CurrentFirstBValid checks the original signed candidate's exact identity and
// current window for a NEW first-B operation. It does not confer app/pool/job
// authority and does not reinterpret expired genuinely committed history.
func (h *HostAuthority) CurrentFirstBValid(ctx context.Context, target tx.Identity) bool {
	if h == nil || ctx == nil || ctx.Err() != nil {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.candidate == nil || !h.candidate.liveGenerationStable(ctx) {
		return false
	}
	v := h.candidate.pair.candidate
	now := time.Now().Unix()
	return target == v.id && v.issued > 0 && now >= v.issued && now < v.expires
}

// ActivatedListenerMatches validates the actual FD inherited from the exact
// stock systemd socket, not a caller-specified path or a captured pseudo tuple.
// Helpers without inherited FD use the independently pinned PID1 listener.
func (h *HostAuthority) ActivatedListenerMatches(ctx context.Context, fd int) bool {
	if h == nil || ctx == nil || ctx.Err() != nil || fd != 3 {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.candidate == nil || !h.candidate.liveGenerationStable(ctx) {
		return false
	}
	v := h.candidate.observation.completion.LiveNormal.Tuple
	var s unix.Stat_t
	if unix.Fstat(fd, &s) != nil || s.Mode&unix.S_IFMT != unix.S_IFSOCK || s.Uid != 0 || uint64(s.Dev) != v[2] || s.Ino != v[3] {
		return false
	}
	for opt, want := range map[int]int{unix.SO_DOMAIN: unix.AF_UNIX, unix.SO_TYPE: unix.SOCK_STREAM, unix.SO_ACCEPTCONN: 1} {
		got, e := unix.GetsockoptInt(fd, unix.SOL_SOCKET, opt)
		if e != nil || got != want {
			return false
		}
	}
	addr, e := unix.Getsockname(fd)
	a, ok := addr.(*unix.SockaddrUnix)
	return e == nil && ok && a.Name == normalSocketPath && h.candidate.liveGenerationStable(ctx) && ctx.Err() == nil
}
