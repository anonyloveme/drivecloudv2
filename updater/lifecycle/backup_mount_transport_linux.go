//go:build linux

package lifecycle

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	up "telecloud/updater"
	b "telecloud/updater/backuparm"
	hc "telecloud/updater/hostclient"
	ht "telecloud/updater/hosttransition"
	"telecloud/updater/startup"
	tx "telecloud/updater/transaction"
	"time"
)

const backupMountPrefix = "drivecloud-update-backup-mount-"

type backupMountParent struct {
	PID                      int
	StartTicks, NSDev, NSIno uint64
}
type backupMountTransportRequest struct {
	Format          int
	Binding         projectionBinding
	Parent          backupMountParent
	Request         b.HostMountRequest
	Nonce           string
	Issued, Expires int64
}
type backupMountTransportReply struct {
	Request backupMountTransportRequest
	OK      bool
}

func backupMountRequestOK(r backupMountTransportRequest, now int64) bool {
	return backupMountRequestFor(r, now, 1)
}
func backupMountRequestFor(r backupMountTransportRequest, now int64, format uint8) bool {
	x := projectionRequest{int(format), r.Binding, r.Request.Target.ArtifactSHA256, r.Nonce, r.Issued, r.Expires}
	if r.Format != int(format) || !validProjectionFor(x, now, format) || r.Parent.PID <= 1 || r.Parent.StartTicks == 0 || r.Parent.NSDev == 0 || r.Parent.NSIno == 0 || !r.Request.Target.Valid() || !hexN(r.Request.Job, 32) || r.Request.Job != r.Binding.Job {
		return false
	}
	switch r.Request.Kind {
	case b.HostMountVisibility:
		return r.Binding.Phase == string(tx.Preparing)
	case b.HostMountCarry:
		return r.Binding.Phase == string(tx.Preparing)
	case b.HostMountStage:
		return r.Binding.Phase == string(tx.TrialPending)
	}
	return false
}
func mountParent(pid int, binding projectionBinding) (backupMountParent, error) {
	var no backupMountParent
	if pid <= 1 {
		return no, errProof
	}
	base := "/proc/" + strconv.Itoa(pid)
	c, e := os.ReadFile(base + "/cgroup")
	if e != nil || !strings.Contains(string(c), "0::/system.slice/drivecloud-update.service\n") {
		return no, errProof
	}
	exe, e := os.Stat(base + "/exe")
	if e != nil {
		return no, errProof
	}
	p, ok := exe.Sys().(*syscall.Stat_t)
	if !ok || p.Uid != 0 || p.Gid != 0 || uint64(p.Dev) != binding.SupervisorDev || p.Ino != binding.SupervisorIno {
		return no, errProof
	}
	st, e := os.ReadFile(base + "/stat")
	if e != nil {
		return no, errProof
	}
	i := strings.LastIndexByte(string(st), ')')
	if i < 0 {
		return no, errProof
	}
	f := strings.Fields(string(st[i+1:]))
	if len(f) < 20 {
		return no, errProof
	}
	ticks, e := strconv.ParseUint(f[19], 10, 64)
	if e != nil || ticks == 0 {
		return no, errProof
	}
	ns, e := os.Stat(base + "/ns/mnt")
	if e != nil {
		return no, errProof
	}
	u, ok := ns.Sys().(*syscall.Stat_t)
	if !ok {
		return no, errProof
	}
	status, e := os.ReadFile(base + "/status")
	if e != nil {
		return no, errProof
	}
	root := false
	for _, l := range strings.Split(string(status), "\n") {
		if strings.HasPrefix(l, "Uid:") {
			a := strings.Fields(l)
			root = len(a) == 5 && a[1] == "0" && a[2] == "0" && a[3] == "0" && a[4] == "0"
			break
		}
	}
	if !root {
		return no, errProof
	}
	return backupMountParent{pid, ticks, uint64(u.Dev), u.Ino}, nil
}
func actualMountJob(st *tx.DiskStore, r backupMountTransportRequest) error {
	s, e := st.Load()
	if e != nil || hash(s) != r.Binding.StateSHA || s.Revision != r.Binding.Revision || s.Job == nil || s.Job.ID != r.Request.Job || s.Job.Next != r.Request.Target || s.Job.Old != s.Installed || string(s.Job.Phase) != r.Binding.Phase || s.Job.Irreversible {
		return errProof
	}
	if r.Format == 2 && s.Job.ApplyReceipt == nil {
		return errProof
	}
	if a := s.Job.ApplyReceipt; a != nil && (!a.ValidFor(*s.Job) || a.ActorSHA != r.Binding.ActorSHA || a.CredentialSHA != r.Binding.CredentialSHA) {
		return errProof
	}
	return nil
}
func hostBackupMountProvider(st *tx.DiskStore) func(context.Context, b.HostMountRequest) error {
	return legacyDomain().hostBackupMountProvider(st)
}
func (dm recoveryDomain) hostBackupMountProvider(st *tx.DiskStore) func(context.Context, b.HostMountRequest) error {
	return func(ctx context.Context, req b.HostMountRequest) error {
		if ctx == nil || ctx.Err() != nil || !trustedProjectionRunner() {
			return errProof
		}
		ctx, cancel := context.WithTimeout(ctx, projectionTTL*time.Second)
		defer cancel()
		binding, e := dm.binding(ctx, st)
		if e != nil {
			return errProof
		}
		if req.Job != "" && req.Job != binding.Job {
			return errProof
		}
		req.Job = binding.Job
		p, e := mountParent(os.Getpid(), binding)
		if e != nil {
			return errProof
		}
		nonce, e := fresh()
		if e != nil {
			return errProof
		}
		now := time.Now().Unix()
		r := backupMountTransportRequest{int(dm.kind), binding, p, req, nonce, now, now + projectionTTL}
		if !backupMountRequestFor(r, now, dm.kind) || actualMountJob(st, r) != nil {
			return errProof
		}
		raw, e := json.Marshal(r)
		if e != nil {
			return errProof
		}
		args := []string{"--system", "--quiet", "--pipe", "--wait", "--collect", "--service-type=exec", "--unit=" + backupMountPrefix + nonce + ".service", "-p", "RuntimeMaxSec=15s", "-p", "TimeoutStopSec=1s", "-p", "KillMode=control-group", "-p", "User=root", "-p", "Group=root", "-p", "NoNewPrivileges=yes", "-p", "RestrictAddressFamilies=AF_UNIX", "-p", "RestrictSUIDSGID=yes", "-p", "CapabilityBoundingSet=CAP_SYS_ADMIN CAP_DAC_OVERRIDE CAP_DAC_READ_SEARCH CAP_FOWNER CAP_CHOWN CAP_SYS_PTRACE", "-p", "MemoryMax=256M", "-p", "TasksMax=32", "-p", "LimitCORE=0", "-p", "UMask=0077", "--", projectionExecutable, "mount-transaction-backup"}
		cmd := exec.CommandContext(ctx, "/usr/bin/systemd-run", args...)
		cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C"}
		cmd.Stdin = bytes.NewReader(raw)
		cmd.Stderr = io.Discard
		out := &projectionBuffer{}
		cmd.Stdout = out
		cmd.WaitDelay = time.Second
		if cmd.Run() != nil || ctx.Err() != nil {
			return errProof
		}
		var reply backupMountTransportReply
		if up.CanonicalDecode(out.buffer.Bytes(), &reply) != nil || reply.Request != r || !reply.OK || !backupMountRequestFor(r, time.Now().Unix(), dm.kind) {
			return errProof
		}
		after, e := dm.binding(ctx, st)
		if e != nil || after != binding || actualMountJob(st, r) != nil {
			return errProof
		}
		return nil
	}
}
func sameHostNamespace(peer b.DockerMountPeer) bool {
	s, e := os.Stat("/proc/self/ns/mnt")
	if e != nil {
		return false
	}
	p, e := os.Stat("/proc/1/ns/mnt")
	if e != nil || !os.SameFile(s, p) {
		return false
	}
	d, e := os.Stat("/proc/" + strconv.Itoa(peer.PID) + "/ns/mnt")
	return e == nil && os.SameFile(s, d)
}
func MountTransactionBackup(ctx context.Context, in io.Reader, out io.Writer) error {
	return legacyDomain().mountTransactionBackup(ctx, in, out)
}
func MountDirectTransactionBackup(ctx context.Context, in io.Reader, out io.Writer) error {
	dm, close, e := directHelper(ctx, ht.GateMountHelper)
	if e != nil {
		return errProof
	}
	defer close()
	return dm.mountTransactionBackup(ctx, in, out)
}
func (dm recoveryDomain) mountTransactionBackup(ctx context.Context, in io.Reader, out io.Writer) error {
	if ctx == nil || ctx.Err() != nil || os.Geteuid() != 0 || os.Getegid() != 0 {
		return errProof
	}
	raw, e := io.ReadAll(io.LimitReader(in, 8193))
	var r backupMountTransportRequest
	if e != nil || len(raw) > 8192 || up.CanonicalDecode(raw, &r) != nil || !backupMountRequestFor(r, time.Now().Unix(), dm.kind) {
		return errProof
	}
	cg, e := os.ReadFile("/proc/self/cgroup")
	if e != nil || !strings.Contains(string(cg), "0::/system.slice/"+backupMountPrefix+r.Nonce+".service\n") {
		return errProof
	}
	if !dm.allowed(ctx, ht.GateMountHelper) {
		return errProof
	}
	st, e := tx.OpenDiskStore(startup.TransactionDir)
	if e != nil {
		return errProof
	}
	defer st.Close()
	before, e := dm.binding(ctx, st)
	if e != nil || before != r.Binding || actualMountJob(st, r) != nil {
		return errProof
	}
	parent, e := mountParent(r.Parent.PID, before)
	if e != nil || parent != r.Parent {
		return errProof
	}
	peer, e := approvedDockerMountPeer(ctx)
	if e != nil || !sameHostNamespace(peer) {
		return errProof
	}
	sel, carry, e := dm.mountAuthority(ctx, st, r.Request)
	if e != nil {
		return errProof
	}
	switch dm.kind {
	case 1:
		e = b.ExecuteHostMount(ctx, r.Request, r.Parent.PID, peer, sel, carry)
	case 2:
		scope, er := ht.ReadFirstB9Scope(ctx, dm.host)
		if er != nil {
			return errProof
		}
		state, er := st.Load()
		if er != nil || state.Job == nil || state.Job.Next != r.Request.Target || !projectionStateAccepted(state, scope.Base(), scope.Target(), func(i tx.Identity) (tx.Identity, string, error) { return completedProjectionParent(st, i) }) {
			return errProof
		}
		if state.Installed == scope.Base() {
			e = b.ExecuteDirectHostMount(ctx, r.Request, r.Parent.PID, peer, sel, carry, dm.host)
		} else {
			// Only the independently qualified post-firstB9 lineage, never
			// a structurally plausible future sequence or a foreign history.
			e = b.ExecuteQualifiedCarryMount(ctx, r.Request, r.Parent.PID, peer, sel, carry, dm.host, scope)
		}
	default:
		return errProof
	}
	if e != nil {
		return errProof
	}
	after, e := dm.binding(ctx, st)
	if e != nil || after != before || actualMountJob(st, r) != nil || !backupMountRequestFor(r, time.Now().Unix(), dm.kind) {
		return errProof
	}
	p, e := mountParent(r.Parent.PID, before)
	if e != nil || p != parent {
		return errProof
	}
	data, e := json.Marshal(backupMountTransportReply{r, true})
	if e != nil {
		return errProof
	}
	n, e := out.Write(data)
	if e != nil || n != len(data) {
		return errProof
	}
	return nil
}

// stageGrantMatches independently binds the protected stock runtime intent to
// the exact grant's old data directory. The helper does not read data contents.
func stageGrantMatches(intent hc.RuntimeIntent, grant b.Provision) bool {
	d := intent.Old.Data
	return intent.Next.Valid() && grant.Target == intent.Next &&
		filepath.IsAbs(d.Path) && filepath.Clean(d.Path) == d.Path &&
		d.Path != "/" && d.Dev != 0 && d.Ino != 0 &&
		grant.DBPath == d.Path && grant.DBDev == d.Dev && grant.DBInode == d.Ino
}

// Independently resolve stock signed target and protected pool/carry grants.
func backupMountAuthority(ctx context.Context, st *tx.DiskStore, req b.HostMountRequest) (b.Selection, *b.HostMountCarryAuthority, error) {
	return legacyDomain().mountAuthority(ctx, st, req)
}
func (dm recoveryDomain) mountAuthority(ctx context.Context, st *tx.DiskStore, req b.HostMountRequest) (b.Selection, *b.HostMountCarryAuthority, error) {
	var no b.Selection
	if !dm.allowed(ctx, ht.GateMountHelper) {
		return no, nil, errProof
	}
	s, e := st.Load()
	if e != nil || s.Job == nil || s.Job.ID != req.Job || s.Job.Next != req.Target || s.Job.Old != s.Installed {
		return no, nil, errProof
	}
	p, e := loadProfile()
	if e != nil {
		return no, nil, errProof
	}
	var base, first tx.Identity
	var cap approvedCapability
	switch dm.kind {
	case 1:
		ext, a, on, er := firstBExtension(p)
		if er != nil || !on {
			return no, nil, errProof
		}
		base, first, cap = ext.Base, ext.FirstB, a
	case 2:
		pol, er := up.LoadTrustedPolicy(etc + "/policy.json")
		if er != nil {
			return no, nil, errProof
		}
		a, scope, er := dm.capability(ctx, p, dm.host.Base(), pol)
		if er != nil || scope == nil || s.Installed == scope.Base() && !scope.CurrentFirstB(ctx, req.Target) {
			return no, nil, errProof
		}
		base, first, cap = scope.Base(), scope.Target(), a
	default:
		return no, nil, errProof
	}
	var intent hc.RuntimeIntent
	if req.Kind == b.HostMountStage {
		raw, e := readFirstBProtected(filepath.Join(varRoot, "jobs", req.Job, "runtime-intent.json"), 65536)
		if e != nil || up.CanonicalDecode(raw, &intent) != nil || intent.Job != req.Job || intent.Next != s.Job.Next || intent.Old.Identity != s.Job.Old || intent.Artifact.Transaction != req.Job || intent.Artifact.SHA256 != req.Target.ArtifactSHA256 {
			return no, nil, errProof
		}
	}
	if s.Installed == base {
		if req.Target != first || req.Kind == b.HostMountCarry {
			return no, nil, errProof
		}
		if req.Kind == b.HostMountStage {
			raw, err := readFirstBRoot(filepath.Join(varRoot, "backup-v2", "reserved", req.Target.ManifestSHA256, "provision.json"), cap.ProvisionSHA, 8192)
			var grant b.Provision
			if err != nil || up.CanonicalDecode(raw, &grant) != nil || !stageGrantMatches(intent, grant) {
				return no, nil, errProof
			}
		}
		return b.Selection{Target: req.Target, ProvisionSHA: cap.ProvisionSHA}, nil, nil
	}
	// Construct the stock manager only for its read-only qualified selection and
	// carry observation. Never enter engine/apply; explicitly refuse any fetch.
	_, h, e := newDomainFactory(ctx, st, dm)
	if e != nil {
		return no, nil, errProof
	}
	h.Docker.MountProjectionProvider = nil
	h.Fetch = func(context.Context, tx.Identity, tx.Identity, io.Writer) error { return errProof }
	m, ok := h.Candidate.(*Manager)
	if !ok || m.Backup == nil {
		return no, nil, errProof
	}
	defer m.Backup.Close()
	_, sel, e := m.profileSource(ctx, s.Installed, req.Target)
	if e != nil || sel.Target != req.Target || !hexN(sel.PoolID, 32) || !hexN(sel.PoolSHA, 64) {
		return no, nil, errProof
	}
	raw, e := readFirstBRoot(filepath.Join(varRoot, "backup-v2", "pools", sel.PoolID, "pool.json"), sel.PoolSHA, 16384)
	var pool b.Pool
	if e != nil || up.CanonicalDecode(raw, &pool) != nil || pool.ID != sel.PoolID || pool.ScopeSealSHA != cap.ScopeSealSHA || pool.PrivilegesSHA != sel.PrivilegesSHA || pool.BackupABISHA != sel.BackupABISHA {
		return no, nil, errProof
	}
	if req.Kind == b.HostMountCarry {
		r, ok := m.Backup.(*profileRouter)
		if !ok || r.later == nil {
			return no, nil, errProof
		}
		facts, e := r.later.Cfg.Before(ctx, sel, pool)
		if e != nil {
			return no, nil, errProof
		}
		facts, e = r.later.Cfg.ObservePrior(ctx, facts)
		if e != nil {
			return no, nil, errProof
		}
		return no, &b.HostMountCarryAuthority{Selection: sel, Facts: facts}, nil
	}
	dir := filepath.Join(varRoot, "backup-v2", "reserved", req.Target.ManifestSHA256)
	raw, e = readFirstBProtected(filepath.Join(dir, "carry.json"), 16384)
	var carry struct {
		Target  tx.Identity
		PoolSHA string
		Facts   b.CarryFacts
		Slot    uint8
		Source  b.Slot
	}
	if e != nil || up.CanonicalDecode(raw, &carry) != nil || carry.Target != req.Target || carry.PoolSHA != sel.PoolSHA || carry.Facts.Current.Identity != s.Installed || carry.Facts.AnchorFromInstalledPolicySHA != sel.PoolSHA || carry.Facts.ScopeSealSHA != pool.ScopeSealSHA || carry.Facts.PrivilegesSHA != sel.PrivilegesSHA || carry.Facts.BackupABISHA != sel.BackupABISHA || carry.Slot > 1 || carry.Slot != carry.Facts.NextSlot || carry.Facts.PreviousSlot > 1 || carry.Slot != 1-carry.Facts.PreviousSlot || carry.Source != pool.Slots[carry.Slot] {
		return no, nil, errProof
	}
	prior, pin, _, _, _, e := h.CompletedHistory(st, s.Installed)
	if e != nil || prior.Job != carry.Facts.PreviousJob || !pin.Plan.Backup.Enabled || pin.Plan.Backup.StageDev != pool.Slots[carry.Facts.PreviousSlot].Dev || pin.Plan.Backup.StageInode != pool.Slots[carry.Facts.PreviousSlot].Ino {
		return no, nil, errProof
	}
	raw, e = readFirstBProtected(filepath.Join(dir, "provision.json"), 8192)
	var grant b.Provision
	if e != nil || up.CanonicalDecode(raw, &grant) != nil || grant.Target != req.Target || grant.StageDev != carry.Source.Dev || grant.StageInode != carry.Source.Ino || grant.CapacityBytes != carry.Source.Capacity || grant.DBPath != carry.Facts.Current.Data.Path || grant.DBDev != carry.Facts.Current.Data.Dev || grant.DBInode != carry.Facts.Current.Data.Ino || grant.DBMaxBytes != pool.DBMax || grant.ChunkBytes != pool.Chunk || grant.WALReserveBytes != pool.WALReserve || grant.NamespaceDev != pool.NSDev || grant.NamespaceInode != pool.NSIno {
		return no, nil, errProof
	}
	if req.Kind == b.HostMountStage && !stageGrantMatches(intent, grant) {
		return no, nil, errProof
	}
	return b.Selection{Target: req.Target, ProvisionSHA: digestFirstB(raw)}, nil, nil
}
