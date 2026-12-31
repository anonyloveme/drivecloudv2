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
	"strings"
	"syscall"
	up "telecloud/updater"
	hc "telecloud/updater/hostclient"
	ht "telecloud/updater/hosttransition"
	"telecloud/updater/startup"
	tx "telecloud/updater/transaction"
	"time"
)

const projectionExecutable = "/usr/libexec/drivecloud-update-supervisor"
const projectionPrefix = "drivecloud-update-mount-proof-"
const projectionTTL = 20
const projectionMax = 4 << 20

type projectionBinding struct {
	HostInstallSHA                                                                                 string `json:",omitempty"`
	OldHostSHA                                                                                     string `json:",omitempty"`
	ScopeSHA                                                                                       string `json:",omitempty"`
	StateSHA, ProfileSHA, ExtensionSHA, ActorSHA, CredentialSHA, BootID, Job, Phase, SupervisorSHA string
	Revision, SupervisorDev, SupervisorIno                                                         uint64
}
type projectionRequest struct {
	Format              int
	Binding             projectionBinding
	InventorySHA, Nonce string
	Issued, Expires     int64
}
type projectionReply struct {
	Request    projectionRequest
	Projection hc.MountProjection
}

func validProjectionRequest(r projectionRequest, now int64) bool {
	return validProjectionFor(r, now, 1)
}
func validProjectionFor(r projectionRequest, now int64, format uint8) bool {
	b := r.Binding
	switch format {
	case 1:
		if b.HostInstallSHA != "" || b.OldHostSHA != "" || b.ScopeSHA != "" {
			return false
		}
	case 2:
		if !validSHA(b.HostInstallSHA) || !validSHA(b.OldHostSHA) || !validSHA(b.ScopeSHA) {
			return false
		}
	default:
		return false
	}
	for _, p := range []string{b.StateSHA, b.ProfileSHA, b.ExtensionSHA, b.ActorSHA, b.CredentialSHA, b.SupervisorSHA, r.InventorySHA, r.Nonce} {
		if !hexN(p, 64) {
			return false
		}
	}
	if len(b.BootID) != 36 || b.Revision == 0 || b.SupervisorDev == 0 || b.SupervisorIno == 0 || r.Format != int(format) || r.Issued <= 0 || r.Issued > now || now >= r.Expires || r.Expires-r.Issued != projectionTTL {
		return false
	}
	if b.Job == "" {
		return b.Phase == ""
	}
	if !hexN(b.Job, 32) {
		return false
	}
	switch tx.Phase(b.Phase) {
	case tx.Accepted, tx.Preparing, tx.MaintPending, tx.Draining, tx.StopPending, tx.SnapshotPending, tx.TrialPending, tx.ActivatePending, tx.OpenPending, tx.Complete, tx.RollbackPending, tx.RolledBack, tx.ManualRecovery, tx.ManualForward, tx.Blocked:
		return true
	}
	return false
}

// The stock promoted-runtime index and hash-chained Complete record anchor
// each subsequent generation. Neither an input identity nor a version label
// alone is sufficient. Read only the protected runtime intent metadata.
func completedProjectionParent(st *tx.DiskStore, i tx.Identity) (tx.Identity, string, error) {
	var no tx.Identity
	b, e := hc.PriorRuntime(i)
	if e != nil || b.Identity != i {
		return no, "", errProof
	}
	const jobs = "/var/lib/drivecloud-updater/jobs"
	job := filepath.Base(filepath.Dir(filepath.Dir(b.Data.Path)))
	if !hexN(job, 32) || b.Data.Path != filepath.Join(jobs, job, "snapshot", "candidate") {
		return no, "", errProof
	}
	raw, e := readFirstBProtected(filepath.Join(jobs, job, "runtime-intent.json"), 65536)
	var v hc.RuntimeIntent
	if e != nil || up.CanonicalDecode(raw, &v) != nil || v.Job != job || v.Next != i || !v.Old.Identity.Valid() || v.Artifact.Transaction != job || v.Artifact.SHA256 != i.ArtifactSHA256 || st.WasCompleted(job, v.Old.Identity, i) != nil {
		return no, "", errProof
	}
	return v.Old.Identity, job, nil
}
func projectionStateAccepted(s tx.State, base, first tx.Identity, completed func(tx.Identity) (tx.Identity, string, error)) bool {
	if !s.Installed.Valid() || !s.Highest.Valid() || !base.Valid() || !first.Valid() || base.Schema != first.Schema || base.Sequence >= first.Sequence || s.Installed.Schema != base.Schema || s.Highest.Schema != base.Schema {
		return false
	}
	if s.Job != nil {
		j := s.Job
		if !hexN(j.ID, 32) || !j.Old.Valid() || !j.Next.Valid() || j.Old.Schema != base.Schema || j.Next.Schema != base.Schema || j.Next.Sequence <= j.Old.Sequence || j.Next != s.Highest {
			return false
		}
		if j.Phase == tx.Complete {
			if s.Installed != j.Next {
				return false
			}
		} else if s.Installed != j.Old {
			return false
		}
		if j.Old == base {
			if j.Next != first {
				return false
			}
		} else if j.Old.Sequence < first.Sequence || j.Old.Sequence == first.Sequence && j.Old != first {
			return false
		}
	} else if s.Highest != s.Installed {
		return false
	}
	if s.Installed == base {
		return s.Job == nil || s.Job.Old == base && s.Job.Next == first && s.Job.Phase != tx.Complete
	}
	if s.Installed.Sequence < first.Sequence || s.Installed.Sequence == first.Sequence && s.Installed != first || completed == nil {
		return false
	}
	i := s.Installed
	for n := 0; n < 4096; n++ {
		old, job, e := completed(i)
		if e != nil || !old.Valid() || !hexN(job, 32) || old.Schema != base.Schema || old.Sequence >= i.Sequence {
			return false
		}
		if n == 0 && s.Job != nil && s.Job.Phase == tx.Complete && (s.Job.ID != job || s.Job.Old != old) {
			return false
		}
		if i == first {
			return old == base
		}
		if old.Sequence < first.Sequence || old.Sequence == first.Sequence && old != first {
			return false
		}
		i = old
	}
	return false
}

// The permanent process can start before pool/provision pin publication.
// This only installs the fail-closed callback; its actual invocation still
// requires the full extension via currentProjectionBinding every time.
func projectionConfiguration(extension func() (bool, error), pending func() (bool, error)) (bool, error) {
	enabled, e := extension()
	if e != nil || enabled {
		return enabled, e
	}
	return pending()
}
func mountProjectionConfigured(p Profile, st *tx.DiskStore, pol up.Policy) (bool, error) {
	return projectionConfiguration(func() (bool, error) { _, _, on, e := firstBExtension(p); return on, e }, func() (bool, error) {
		if _, e := os.Lstat(firstBHostReceipt); os.IsNotExist(e) {
			return false, nil
		} else if e != nil {
			return false, errProof
		}
		raw, e := readFirstBProtected(firstBHostReceipt, 65536)
		var r compatibilityReceiptV2
		if e != nil || up.CanonicalDecode(raw, &r) != nil || r.Format != 1 || r.Phase != "signed_first_b_host_compatibility_installed_not_activated" || r.Unix <= 0 || r.Unix > time.Now().Unix() || !validSHA(r.PrecedingCompatibilitySHA) {
			return false, errProof
		}
		now := time.Now().Unix()
		anchor, recordSHA, openSHA, e := startup.ForwardCapabilityAnchor(r.PrecedingCompatibilitySHA, now)
		if e != nil || anchor.Target.Sequence != 2 || anchor.Target.Version != "2.0.2" || r.Unix < anchor.ObservedUnix || !p.unchanged() {
			return false, errProof
		}
		profile, e := readFirstBRoot(etc+"/host-profile.json", anchor.HostProfileSHA, 65536)
		var q Profile
		if e != nil || up.CanonicalDecode(profile, &q) != nil || q != p {
			return false, errProof
		}
		next := compatIdentity(r.Current, anchor.Target.Schema)
		if !next.Valid() || next.Sequence != 8 || next.Version != "2.0.8" {
			return false, errProof
		}
		s, e := st.Load()
		if e != nil || s.Installed != anchor.Target || s.Highest != anchor.Target || s.Job != nil {
			return false, errProof
		}
		// Only validate signed host ancestry and actual installed files. The
		// pending descriptor never persists or supplies missing capability pins.
		x := firstBCapabilityExtension{Base: anchor.Target, FirstB: next, ForwardRecordSHA: recordSHA, ForwardOpenSHA: openSHA, HostProfileSHA: anchor.HostProfileSHA, GenesisRuntimeSHA: anchor.GenesisRuntimeSHA, PrecedingHostSHA: r.PrecedingCompatibilitySHA, HostInstallSHA: digestFirstB(raw), ObservedUnix: now}
		if _, e = matchFirstBHostExtension(x, pol); e != nil {
			return false, errProof
		}
		fi, e := os.Lstat(projectionExecutable)
		if e != nil {
			return false, errProof
		}
		running, e := os.Stat("/proc/self/exe")
		if e != nil || !os.SameFile(fi, running) {
			return false, errProof
		}
		again, e := readFirstBRoot(firstBHostReceipt, x.HostInstallSHA, 65536)
		if e != nil || !bytes.Equal(raw, again) {
			return false, errProof
		}
		return true, nil
	})
}

// No request may supply a filesystem path, executable, identity or command.
// The root extension and stock hash-chained transaction store supply authority.
func currentProjectionBinding(st *tx.DiskStore) (projectionBinding, error) {
	var no projectionBinding
	if os.Geteuid() != 0 || st == nil {
		return no, errProof
	}
	p, e := loadProfile()
	if e != nil {
		return no, errProof
	}
	x, _, enabled, e := firstBExtension(p)
	if e != nil || !enabled {
		return no, errProof
	}
	s, e := st.Load()
	if e != nil {
		return no, errProof
	}
	if !projectionStateAccepted(s, x.Base, x.FirstB, func(i tx.Identity) (tx.Identity, string, error) { return completedProjectionParent(st, i) }) {
		return no, errProof
	}
	raw, e := readFirstBProtected(firstBExtensionPath, 65536)
	var rechecked firstBCapabilityExtension
	if e != nil || up.CanonicalDecode(raw, &rechecked) != nil || rechecked != x {
		return no, errProof
	}
	boot, e := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if e != nil {
		return no, errProof
	}
	fi, e := os.Lstat(projectionExecutable)
	if e != nil || !fi.Mode().IsRegular() || fi.Mode().Perm() != 0500 {
		return no, errProof
	}
	exe, e := os.Stat("/proc/self/exe")
	if e != nil || !os.SameFile(fi, exe) {
		return no, errProof
	}
	ss, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || ss.Uid != 0 || ss.Gid != 0 || ss.Nlink != 1 {
		return no, errProof
	}
	f, e := os.Open(projectionExecutable)
	if e != nil {
		return no, errProof
	}
	defer f.Close()
	v, e := f.Stat()
	if e != nil || !os.SameFile(fi, v) {
		return no, errProof
	}
	sh, e := hashReader(f, fi.Size())
	if e != nil {
		return no, errProof
	}
	receipt, e := readFirstBRoot(firstBHostReceipt, x.HostInstallSHA, 65536)
	var host compatibilityReceiptV2
	if e != nil || up.CanonicalDecode(receipt, &host) != nil || host.Current.Members[0].SHA != sh {
		return no, errProof
	}
	after, e := os.Lstat(projectionExecutable)
	if e != nil || !os.SameFile(fi, after) {
		return no, errProof
	}
	b := projectionBinding{StateSHA: hash(s), ProfileSHA: x.HostProfileSHA, ExtensionSHA: digestFirstB(raw), ActorSHA: p.ActorSHA, CredentialSHA: p.CredentialSHA, BootID: strings.TrimSpace(string(boot)), Revision: s.Revision, SupervisorSHA: sh, SupervisorDev: uint64(ss.Dev), SupervisorIno: ss.Ino}
	if s.Job != nil {
		b.Job = s.Job.ID
		b.Phase = string(s.Job.Phase)
	}
	return b, nil
}

type projectionBuffer struct{ buffer bytes.Buffer }

func (b *projectionBuffer) Write(p []byte) (int, error) {
	if len(p) > projectionMax-b.buffer.Len() {
		return 0, errProof
	}
	return b.buffer.Write(p)
}

func trustedProjectionRunner() bool {
	for p := "/usr/bin/systemd-run"; ; p = filepath.Dir(p) {
		i, e := os.Lstat(p)
		if e != nil || i.Mode().Perm()&0022 != 0 {
			return false
		}
		s, ok := i.Sys().(*syscall.Stat_t)
		if !ok || s.Uid != 0 || s.Gid != 0 {
			return false
		}
		if p == "/usr/bin/systemd-run" {
			if !i.Mode().IsRegular() || i.Mode().Perm()&0111 == 0 {
				return false
			}
		} else if !i.IsDir() {
			return false
		}
		if p == "/" {
			return true
		}
	}
}
func mountProjectionProvider(st *tx.DiskStore) hc.MountProjectionProvider {
	return legacyDomain().projectionProvider(st)
}
func (dm recoveryDomain) projectionProvider(st *tx.DiskStore) hc.MountProjectionProvider {
	return func(ctx context.Context, inv string) (hc.MountProjection, error) {
		var no hc.MountProjection
		if ctx == nil || ctx.Err() != nil || !trustedProjectionRunner() {
			return no, errProof
		}
		ctx, cancel := context.WithTimeout(ctx, projectionTTL*time.Second)
		defer cancel()
		b, e := dm.binding(ctx, st)
		if e != nil {
			return no, e
		}
		nonce, e := fresh()
		if e != nil {
			return no, e
		}
		now := time.Now().Unix()
		r := projectionRequest{int(dm.kind), b, inv, nonce, now, now + projectionTTL}
		if !validProjectionFor(r, now, dm.kind) {
			return no, errProof
		}
		raw, e := json.Marshal(r)
		if e != nil {
			return no, e
		}
		args := []string{"--system", "--quiet", "--pipe", "--wait", "--collect", "--service-type=exec", "--unit=" + projectionPrefix + nonce + ".service", "-p", "RuntimeMaxSec=12s", "-p", "TimeoutStopSec=1s", "-p", "KillMode=control-group", "-p", "User=root", "-p", "Group=root", "-p", "ProtectSystem=strict", "-p", "ProtectHome=read-only", "-p", "PrivateTmp=no", "-p", "PrivateNetwork=yes", "-p", "NoNewPrivileges=yes", "-p", "RestrictAddressFamilies=AF_UNIX", "-p", "RestrictSUIDSGID=yes", "-p", "RestrictNamespaces=yes", "-p", "MemoryMax=256M", "-p", "TasksMax=32", "-p", "LimitCORE=0", "-p", "UMask=0077", "--", projectionExecutable, "prove-transaction-mounts"}
		cmd := exec.CommandContext(ctx, "/usr/bin/systemd-run", args...)
		cmd.Env = []string{"LANG=C", "PATH=/usr/bin:/bin"}
		cmd.Stdin = bytes.NewReader(raw)
		cmd.Stderr = io.Discard
		out := &projectionBuffer{}
		cmd.Stdout = out
		cmd.WaitDelay = time.Second
		if cmd.Run() != nil || ctx.Err() != nil {
			return no, errProof
		}
		var reply projectionReply
		if up.CanonicalDecode(out.buffer.Bytes(), &reply) != nil || reply.Request != r || reply.Projection.Format != 1 || reply.Projection.InventorySHA != r.InventorySHA || !validProjectionFor(r, time.Now().Unix(), dm.kind) {
			return no, errProof
		}
		after, e := dm.binding(ctx, st)
		if e != nil || after != b {
			return no, errProof
		}
		return reply.Projection, nil
	}
}

// ProveTransactionMounts only runs in the exact transient root helper unit.
func ProveTransactionMounts(ctx context.Context, in io.Reader, out io.Writer) error {
	return legacyDomain().proveTransactionMounts(ctx, in, out)
}
func ProveDirectTransactionMounts(ctx context.Context, in io.Reader, out io.Writer) error {
	dm, close, e := directHelper(ctx, ht.GateProofHelper)
	if e != nil {
		return errProof
	}
	defer close()
	return dm.proveTransactionMounts(ctx, in, out)
}
func (dm recoveryDomain) proveTransactionMounts(ctx context.Context, in io.Reader, out io.Writer) error {
	if ctx == nil || ctx.Err() != nil || os.Geteuid() != 0 || os.Getegid() != 0 {
		return errProof
	}
	raw, e := io.ReadAll(io.LimitReader(in, 8193))
	var r projectionRequest
	if e != nil || len(raw) > 8192 || up.CanonicalDecode(raw, &r) != nil || !validProjectionFor(r, time.Now().Unix(), dm.kind) {
		return errProof
	}
	cg, e := os.ReadFile("/proc/self/cgroup")
	if e != nil || !strings.Contains(string(cg), "0::/system.slice/"+projectionPrefix+r.Nonce+".service\n") {
		return errProof
	}
	if !dm.allowed(ctx, ht.GateProofHelper) {
		return errProof
	}
	st, e := tx.OpenDiskStore(startup.TransactionDir)
	if e != nil {
		return errProof
	}
	defer st.Close()
	b, e := dm.binding(ctx, st)
	if e != nil || b != r.Binding {
		return errProof
	}
	d, e := dm.docker(ctx)
	if e != nil {
		return errProof
	}
	proj, e := d.CollectMountProjection(ctx, r.InventorySHA)
	if e != nil {
		return errProof
	}
	after, e := dm.binding(ctx, st)
	if e != nil || after != b || !validProjectionFor(r, time.Now().Unix(), dm.kind) {
		return errProof
	}
	data, e := json.Marshal(projectionReply{r, proj})
	if e != nil || len(data) > projectionMax {
		return errProof
	}
	n, e := out.Write(data)
	if e != nil || n != len(data) {
		return errProof
	}
	return nil
}
