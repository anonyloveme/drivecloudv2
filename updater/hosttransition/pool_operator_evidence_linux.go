//go:build linux

package hosttransition

import (
	"context"
	"fmt"
	"golang.org/x/sys/unix"
	"io"
	"os/exec"
	"strconv"
	"strings"
	tx "telecloud/updater/transaction"
	"time"
)

// Read-only independently reviewed pool operator support. This does not
// produce HostAuthority and is not a runtime or pool operation grant.
// PID comes only from actual systemd normal unit, never caller input.
type operatorSupervisor struct {
	proc       *procGuard
	pid, pidfd int
}

func normalServicePID(ctx context.Context) (int, error) {
	if ctx == nil || ctx.Err() != nil {
		return 0, errRefused
	}
	c, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(c, "/usr/bin/systemctl", "--no-pager", "show", "--property=MainPID", "--value", "drivecloud-update.service")
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C", "SYSTEMD_PAGER=cat", "SYSTEMD_COLORS=0"}
	out := &limitedSystemdOutput{}
	cmd.Stdout = out
	cmd.Stderr = io.Discard
	if cmd.Run() != nil || c.Err() != nil {
		return 0, errRefused
	}
	s := string(out.b)
	if !strings.HasSuffix(s, "\n") {
		return 0, errRefused
	}
	s = strings.TrimSuffix(s, "\n")
	n, e := strconv.Atoi(s)
	if e != nil || n <= 1 || strconv.Itoa(n) != s {
		return 0, errRefused
	}
	return n, nil
}
func (o *operatorSupervisor) close() {
	if o != nil && o.pidfd >= 0 {
		unix.Close(o.pidfd)
		o.pidfd = -1
	}
}
func (o *operatorSupervisor) current(ctx context.Context) bool {
	if o == nil || o.proc == nil || !o.proc.stable() || !alivePIDFD(o.pidfd) {
		return false
	}
	pid, e := normalServicePID(ctx)
	if e != nil || pid != o.pid {
		return false
	}
	var a, b unix.Stat_t
	// PID/user/net namespaces must be actual PID1's, not caller-provided views.
	for i, kind := range []string{"pid", "user", "net"} {
		name := fmt.Sprintf("%d/ns/%s", pid, kind)
		fd, e := unix.Openat(o.proc.root, name, unix.O_RDONLY|unix.O_CLOEXEC, 0)
		if e != nil {
			return false
		}
		ok := procFS(fd, unix.NSFS_MAGIC) && unix.Fstat(fd, &a) == nil &&
			sameObject(a, o.proc.namespaces[2*i].pin) && unix.Fstatat(o.proc.root, name, &b, 0) == nil && sameObject(a, b)
		unix.Close(fd)
		if !ok {
			return false
		}
	}
	name := fmt.Sprintf("%d/root", pid)
	fd, e := unix.Openat(o.proc.root, name, unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if e != nil {
		return false
	}
	ok := unix.Fstat(fd, &a) == nil && sameObject(a, o.proc.rootViews[0].pin) && unix.Fstatat(o.proc.root, name, &b, 0) == nil && sameObject(a, b)
	unix.Close(fd)
	return ok && alivePIDFD(o.pidfd) && o.proc.stable()
}
func openOperatorSupervisor(ctx context.Context, g *procGuard) (*operatorSupervisor, error) {
	n, e := normalServicePID(ctx)
	if e != nil || g == nil || !g.stable() {
		return nil, errRefused
	}
	fd, e := unix.PidfdOpen(n, 0)
	if e != nil {
		return nil, errRefused
	}
	o := &operatorSupervisor{proc: g, pid: n, pidfd: fd}
	if !o.current(ctx) {
		o.close()
		return nil, errRefused
	}
	return o, nil
}
func (o *operatorSupervisor) executableMatches(ctx context.Context, live *protectedFile, r fileRecord) bool {
	if !o.current(ctx) || live == nil {
		return false
	}
	// This path is derived from fixed normal service's independently pinned
	// actual PIDFD/MainPID, not selected by the standalone operator.
	return executingImageMatches(fmt.Sprintf("/proc/%d/exe", o.pid), live, r) && o.current(ctx)
}

// Immutable read-only authenticated host evidence; the caller cannot serialize
// this as a runtime capability or pass it to admission/projection/backup.
// The separate pool operator MUST independently prove real allocation, stock
// namespace/physical/preflight/approval, then freshly compare evidence again.
type PoolHostEvidence struct {
	receipt             completionReceipt
	hostSHA, restoreSHA string
}

func (p PoolHostEvidence) Base() tx.Identity         { return p.receipt.Base }
func (p PoolHostEvidence) Target() tx.Identity       { return p.receipt.Current.identity() }
func (p PoolHostEvidence) HostInstallSHA() string    { return p.hostSHA }
func (p PoolHostEvidence) RestoreIntentSHA() string  { return p.restoreSHA }
func (p PoolHostEvidence) OldHostSHA() string        { return p.receipt.OldReceiptSHA }
func (p PoolHostEvidence) ForwardRecordSHA() string  { return p.receipt.ForwardRecordSHA }
func (p PoolHostEvidence) ForwardOpenSHA() string    { return p.receipt.ForwardOpenSHA }
func (p PoolHostEvidence) HostProfileSHA() string    { return p.receipt.HostProfileSHA }
func (p PoolHostEvidence) GenesisRuntimeSHA() string { return p.receipt.GenesisRuntimeSHA }
func (p PoolHostEvidence) BootID() string            { return p.receipt.BootID }
func (p PoolHostEvidence) ObservedUnix() int64       { return p.receipt.CommittedUnix }
func (p PoolHostEvidence) NormalSupervisorFile() (uint64, uint64, string) {
	f := p.receipt.Installed[0]
	return f.Dev, f.Ino, f.SHA
}
func (p PoolHostEvidence) SignerSHA() string {
	if p.hostSHA == "" {
		return ""
	}
	return publicKeySHA
}
func (p PoolHostEvidence) ProfileMarker() (string, string) {
	return p.receipt.PrivilegesSHA, p.receipt.BackupABISHA
}
func InspectCommittedHostForPoolOperator(ctx context.Context) (PoolHostEvidence, error) {
	if ctx == nil || ctx.Err() != nil {
		return PoolHostEvidence{}, errRefused
	}
	c, e := inspectProtectedCandidateMode(ctx, true)
	if e != nil {
		return PoolHostEvidence{}, errRefused
	}
	defer c.close()
	if c.subject == nil || finishProtectedCandidate(ctx, c) != nil || !c.liveGenerationStable(ctx) {
		return PoolHostEvidence{}, errRefused
	}
	// Scope issuance is NEW, never historical installed-host eligibility.
	candidate := c.pair.Candidate()
	issued, expires := candidate.Validity()
	now := time.Now().Unix()
	if candidate.Identity() != c.observation.completion.Current.identity() || issued <= 0 || now < issued || now >= expires {
		return PoolHostEvidence{}, errRefused
	}
	return PoolHostEvidence{receipt: c.observation.completion, hostSHA: sha(c.observation.completionRaw), restoreSHA: sha(c.observation.restoreRaw)}, nil
}
