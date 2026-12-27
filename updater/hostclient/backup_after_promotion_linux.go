//go:build linux

package hostclient

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"telecloud/backupwire"
	"telecloud/hostbackup"
	tx "telecloud/updater/transaction"
	"time"
)

const backupLedger = "/var/lib/drivecloud-updater/backup-v2/ledger"
const backupReviews = "/var/lib/drivecloud-updater/backup-v2/approvals"
const appStage = "/run/drivecloud-backup-stage"
const appPolicy = "/run/drivecloud-backup-policy"

type ExplicitBackupReview struct{ Nonce, ReviewSHA string }
type BackupApproval struct {
	Version                                                                      int
	Purpose, Nonce, Job, Repository, SignerSHA, ManifestSHA, ArtifactSHA, Commit string
	Sequence                                                                     uint64
	Account, Peer                                                                int64
	PeerKind                                                                     string
	MaxDocs, Chunk                                                               int
	DatabaseBytes, StageBytes, Issued, Expires                                   int64
}
type PrivateBackupBoundary struct {
	Job, CID, SpecSHA, ArtifactSHA, Process, PrivateIngressReceipt, SingleSessionReceipt, TLSReceipt, WriterFenceReceipt string
	MainAuthorized, PrivateOriginHeld, AuthenticatedAdminTLS, WriterFenceReady                                           bool
}

// Source independent real gateway/session/TLS receipts from the running supervisor;
// not a browser/request, config toggle, API health response or worker self-report.
type BackupBoundaryReader func(context.Context, RuntimeIntent, CandidatePin, Observed) (PrivateBackupBoundary, error)
type BackupPromotion struct {
	Intent   RuntimeIntent
	Pin      CandidatePin
	Seen     Observed
	Store    *tx.DiskStore
	Trust    hostbackup.Trust
	Release  hostbackup.ReleaseReceipt
	Boundary BackupBoundaryReader
	Review   ExplicitBackupReview
}
type BackupPromotionResult struct {
	State     string
	ReportSHA string
}

func backupHex(s string, n int) bool {
	b, e := hex.DecodeString(s)
	return e == nil && len(b) == n && s == strings.ToLower(s) && !bytes.Equal(b, make([]byte, n))
}
func backupDigest(b []byte) string { x := sha256.Sum256(b); return hex.EncodeToString(x[:]) }
func readBackupApproval(pin ExplicitBackupReview) (BackupApproval, error) {
	var a BackupApproval
	if !backupHex(pin.Nonce, 16) || !backupHex(pin.ReviewSHA, 32) || !trustedDirectory(backupReviews, 0, true) {
		return a, ErrRuntime
	}
	name := filepath.Join(backupReviews, pin.Nonce+".json")
	f, e := os.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if e != nil {
		return a, ErrRuntime
	}
	defer f.Close()
	i, e := f.Stat()
	if e != nil || !i.Mode().IsRegular() || i.Mode().Perm() != 0400 || i.Sys().(*syscall.Stat_t).Uid != 0 || i.Sys().(*syscall.Stat_t).Nlink != 1 || i.Size() < 2 || i.Size() > 8192 {
		return a, ErrRuntime
	}
	b, e := io.ReadAll(io.LimitReader(f, 8193))
	if e != nil || len(b) > 8192 || backupDigest(b) != pin.ReviewSHA {
		return a, ErrRuntime
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(&a) != nil || d.Decode(new(any)) != io.EOF || !backupwire.CanonicalJSON(b, a) || a.Nonce != pin.Nonce {
		return BackupApproval{}, ErrRuntime
	}
	return a, nil
}
func validBackupBoundary(b PrivateBackupBoundary, in RuntimeIntent, p CandidatePin, seen Observed) bool {
	return b.Job == in.Job && b.CID == p.CID && b.SpecSHA == seen.SpecSHA && b.ArtifactSHA == in.Next.ArtifactSHA256 && b.Process == seen.Process && backupHex(b.PrivateIngressReceipt, 32) && backupHex(b.SingleSessionReceipt, 32) && backupHex(b.TLSReceipt, 32) && backupHex(b.WriterFenceReceipt, 32) && b.WriterFenceReady && b.MainAuthorized && b.PrivateOriginHeld && b.AuthenticatedAdminTLS
}
func approvedJob(a BackupApproval, v BackupPromotion, j *tx.Job) bool {
	n := v.Intent.Next
	now := time.Now().Unix()
	caps := v.Pin.Plan.Backup
	if !caps.Enabled || caps.ArtifactSHA != n.ArtifactSHA256 || a.DatabaseBytes < 1 || a.StageBytes < 1 || a.Chunk < 1 || uint64(a.DatabaseBytes) != caps.DBMaxBytes || uint64(a.StageBytes) != caps.CapacityBytes || uint64(a.Chunk) != caps.ChunkBytes {
		return false
	}
	return j != nil && j.Irreversible && (j.Phase == tx.ActivatePending || j.Phase == tx.OpenPending) && j.ID == v.Intent.Job && j.Next == n && j.Old == v.Intent.Old.Identity && n.Valid() && a.Version == 1 && a.Purpose == "single-existing-session-synthetic-backup" && a.Job == j.ID && a.Repository == v.Trust.Repository && a.SignerSHA == v.Trust.SignerSHA && a.ManifestSHA == n.ManifestSHA256 && a.ArtifactSHA == n.ArtifactSHA256 && a.Commit == n.Commit && a.Sequence == n.Sequence && a.Account > 0 && a.Peer > 0 && (a.PeerKind == "chat" || a.PeerKind == "channel") && a.MaxDocs >= 1 && a.MaxDocs <= 8 && a.Issued > 0 && now >= a.Issued && now < a.Expires && a.Expires-a.Issued <= 480 && v.Release.Authenticated && v.Release.Repository == a.Repository && v.Release.ArtifactSHA == a.ArtifactSHA && v.Release.SignerSHA == a.SignerSHA && v.Pin.Plan.Job == j.ID && v.Pin.Plan.Private && v.Pin.CID == v.Seen.CID && v.Seen.SpecSHA == v.Pin.Plan.SpecSHA && v.Seen.ArtifactSHA == a.ArtifactSHA
}
func checkedBytes(n uint64, size int64) (uint64, bool) {
	if size <= 0 || n > ^uint64(0)/uint64(size) {
		return 0, false
	}
	return n * uint64(size), true
}
func sameBackupObject(host, inside string, dir bool) (*syscall.Stat_t, error) {
	a, e := os.Lstat(host)
	if e != nil || a.Mode()&os.ModeSymlink != 0 || a.IsDir() != dir {
		return nil, ErrRuntime
	}
	b, e := os.Lstat(inside)
	if e != nil || !os.SameFile(a, b) || b.Mode()&os.ModeSymlink != 0 || (!dir && !a.Mode().IsRegular()) {
		return nil, ErrRuntime
	}
	return a.Sys().(*syscall.Stat_t), nil
}
func mountedBackup(raw []byte, want string, stage bool) (uint64, error) {
	var id uint64
	for _, l := range strings.Split(string(raw), "\n") {
		s, r, ok := strings.Cut(l, " - ")
		if !ok {
			continue
		}
		a, b := strings.Fields(s), strings.Fields(r)
		if len(a) < 6 || len(b) < 3 || a[4] != want {
			continue
		}
		if id != 0 {
			return 0, ErrRuntime
		}
		opts := "," + a[5] + ","
		if stage {
			if a[3] != "/" || (b[0] != "ext4" && b[0] != "xfs") {
				return 0, ErrRuntime
			}
			for _, o := range []string{"rw", "nosuid", "nodev", "noexec"} {
				if !strings.Contains(opts, ","+o+",") {
					return 0, ErrRuntime
				}
			}
		} else if !strings.Contains(opts, ",ro,") {
			return 0, ErrRuntime
		}
		n, e := strconv.ParseUint(a[0], 10, 64)
		if e != nil || n == 0 {
			return 0, ErrRuntime
		}
		id = n
	}
	if id == 0 {
		return 0, ErrRuntime
	}
	return id, nil
}
func (d *Docker) backupTarget(ctx context.Context, v BackupPromotion, a BackupApproval) (hostbackup.RootObservation, error) {
	var no hostbackup.RootObservation
	st, e := v.Store.Load()
	if e != nil || !approvedJob(a, v, st.Job) {
		return no, ErrRuntime
	}
	return d.physicalBackupGeneration(ctx, v, a)
}
func (d *Docker) physicalBackupGeneration(ctx context.Context, v BackupPromotion, a BackupApproval) (hostbackup.RootObservation, error) {
	var no hostbackup.RootObservation
	storedPin, pe := LoadCandidatePin(v.Intent.Job, v.Intent.Next.ArtifactSHA256, true)
	var persisted Observed
	if pe != nil || !reflect.DeepEqual(storedPin, v.Pin) || readOnce(v.Pin.Plan.root(), "private-observed.json", &persisted) != nil || persisted != v.Seen {
		return no, ErrRuntime
	}
	seen, e := d.ObserveCandidate(ctx, v.Pin)
	if e != nil || seen != v.Seen {
		return no, ErrRuntime
	}
	boundary, e := v.Boundary(ctx, v.Intent, v.Pin, seen)
	if e != nil || !validBackupBoundary(boundary, v.Intent, v.Pin, seen) {
		return no, ErrRuntime
	}
	ps := strings.SplitN(seen.Process, "/", 3)
	if len(ps) != 3 {
		return no, ErrRuntime
	}
	pid, e := strconv.Atoi(ps[0])
	if e != nil || pid < 2 {
		return no, ErrRuntime
	}
	ticks, e := strconv.ParseUint(ps[1], 10, 64)
	if e != nil || ticks == 0 {
		return no, ErrRuntime
	}
	proc := filepath.Join(d.proc, ps[0])
	root := filepath.Join(proc, "root")
	priv := v.Pin.Plan.root()
	stage := filepath.Join(root, appStage)
	pol := filepath.Join(root, appPolicy)
	data := filepath.Join(root, "app/data/database.db")
	src, e := sameBackupObject(filepath.Join(v.Pin.Plan.data(), "database.db"), data, false)
	if e != nil {
		return no, ErrRuntime
	}
	ds, e := sameBackupObject(filepath.Join(priv, "backup-stage"), stage, true)
	if e != nil || ds.Uid != 65532 || ds.Gid != 65532 || ds.Mode&0777 != 0700 || ds.Dev == src.Dev {
		return no, ErrRuntime
	}
	dp, e := sameBackupObject(filepath.Join(priv, "backup-policy"), pol, true)
	if e != nil || dp.Uid != 0 || dp.Gid != 65532 || dp.Mode&0777 != 0750 {
		return no, ErrRuntime
	}
	ns, e := os.Stat(filepath.Join(proc, "ns/mnt"))
	if e != nil {
		return no, ErrRuntime
	}
	top, e := os.Stat(root)
	if e != nil || top.Sys().(*syscall.Stat_t).Dev == ds.Dev {
		return no, ErrRuntime
	}
	mi, e := os.ReadFile(filepath.Join(proc, "mountinfo"))
	if e != nil || len(mi) > 4<<20 {
		return no, ErrRuntime
	}
	mid, e := mountedBackup(mi, appStage, true)
	if e != nil {
		return no, e
	}
	if _, e = mountedBackup(mi, appPolicy, false); e != nil {
		return no, e
	}
	boot, e := os.ReadFile(filepath.Join(root, "proc/sys/kernel/random/boot_id"))
	if e != nil || len(boot) > 64 {
		return no, ErrRuntime
	}
	id := strings.TrimSpace(string(boot))
	if len(id) != 36 {
		return no, ErrRuntime
	}
	p := hostbackup.Policy{Version: 1, Generation: backupDigest([]byte("drivecloud-backup-generation\x00" + v.Intent.Job + "\x00" + seen.CID + "\x00" + seen.Process))[:32], ContainerID: seen.CID, SpecSHA: seen.SpecSHA, ArtifactSHA: seen.ArtifactSHA, NSInode: ns.Sys().(*syscall.Stat_t).Ino, StartTicks: ticks, BootID: id, SourceDev: uint64(src.Dev), SourceIno: src.Ino, StagePath: appStage, StageDev: uint64(ds.Dev), StageMount: mid, DedicatedVolume: true, StageMax: a.StageBytes, DBMax: a.DatabaseBytes, Chunk: a.Chunk, Account: a.Account, Peer: a.Peer, PeerKind: a.PeerKind}
	if hostbackup.TargetDigest(p) == "" {
		return no, ErrRuntime
	}
	var sv, dv syscall.Statfs_t
	if syscall.Statfs(stage, &sv) != nil || syscall.Statfs(data, &dv) != nil {
		return no, ErrRuntime
	}
	sz, ok := checkedBytes(sv.Blocks, int64(sv.Bsize))
	if !ok || sz > uint64(p.StageMax) || sz < uint64(3*p.DBMax+64<<20) {
		return no, ErrRuntime
	}
	sf, ok := checkedBytes(sv.Bavail, int64(sv.Bsize))
	if !ok || sf < 64<<20 {
		return no, ErrRuntime
	}
	df, ok := checkedBytes(dv.Bavail, int64(dv.Bsize))
	if !ok || df < uint64(p.DBMax+64<<20) {
		return no, ErrRuntime
	}
	return hostbackup.RootObservation{Target: p, RootVerified: true, ProcessBefore: seen.CID, ProcessAfter: seen.CID, VerifiedTLS: true, VerifiedWriterFence: true, VerifiedOneSession: true, NoPublicDuringProof: true}, nil
}

// Optional B-only hook to call after private promotion WHILE gateway still
// presents maintenance and transaction is already irreversible. A missing
// explicit caller-pinned review is a no-op even if a release requests backups.
// No repeats: failure AFTER charge is unknown, inspect private ledger; never
// call again under another nonce. This is not a general updater or HTTP RPC.
func (d *Docker) BackupAfterPromotion(ctx context.Context, v BackupPromotion) (BackupPromotionResult, error) {
	return d.runPrivateBackup(ctx, v, false)
}

// Explicit no-send operator recovery: reads already retained reviews/proof and refuses if missing.
func (d *Docker) ResumePrivateBackupArm(ctx context.Context, v BackupPromotion) (BackupPromotionResult, error) {
	return d.runPrivateBackup(ctx, v, true)
}
func (d *Docker) runPrivateBackup(ctx context.Context, v BackupPromotion, resume bool) (BackupPromotionResult, error) {
	var no BackupPromotionResult
	if v.Review == (ExplicitBackupReview{}) {
		return BackupPromotionResult{State: "not_requested"}, nil
	}
	if d == nil || ctx == nil || ctx.Err() != nil || v.Store == nil || v.Boundary == nil || os.Geteuid() != 0 || !trustedDirectory(backupLedger, 0, true) {
		return no, ErrRuntime
	}
	approval, e := readBackupApproval(v.Review)
	if e != nil {
		return no, e
	}
	observe := func() (hostbackup.RootObservation, error) {
		a, e := readBackupApproval(v.Review)
		if e != nil || a != approval {
			return hostbackup.RootObservation{}, ErrRuntime
		}
		return d.backupTarget(ctx, v, approval)
	}
	o, e := observe()
	if e != nil {
		return no, e
	}
	valid := func(context.Context) error {
		n, e := observe()
		if e != nil || n.Target != o.Target {
			return ErrRuntime
		}
		return nil
	}
	var status string
	e = d.withPrivateBackupPeer(ctx, v.Pin, v.Seen, valid, func(ch io.ReadWriter, g func() bool) error {
		var x error
		status, x = backupwire.State(ch, g)
		return x
	})
	if e != nil || (status != "ready" && !(resume && status == "armed")) {
		return no, ErrRuntime
	}
	p := o.Target
	c := hostbackup.Charge{Version: 1, Purpose: "synthetic-encrypted-acceptance", Nonce: approval.Nonce, TargetSHA: hostbackup.TargetDigest(p), ContainerID: p.ContainerID, ArtifactSHA: p.ArtifactSHA, ReviewSHA: v.Review.ReviewSHA, Account: p.Account, Peer: p.Peer, PeerKind: p.PeerKind, MaxDocs: approval.MaxDocs, Issued: approval.Issued, Expires: approval.Expires}
	ed := filepath.Join(v.Pin.Plan.root(), "backup-policy")
	if resume {
		h, err := hostbackup.FinishFromRetained(backupLedger, ed, 65532, c, v.Trust, v.Release, o)
		if err != nil {
			return no, err
		}
		if status != "armed" {
			if err = d.withPrivateBackupPeer(ctx, v.Pin, v.Seen, valid, func(ch io.ReadWriter, g func() bool) error { return backupwire.Arm(ch, g) }); err != nil {
				return no, err
			}
		}
		return BackupPromotionResult{State: "qualified_manual_enrollment", ReportSHA: h}, nil
	}
	if e = hostbackup.ChargeBeforePrivateDispatch(backupLedger, ed, 65532, v.Trust, v.Release, o, c); e != nil {
		return no, e
	}
	var raw json.RawMessage
	e = d.withPrivateBackupPeer(ctx, v.Pin, v.Seen, valid, func(ch io.ReadWriter, g func() bool) error {
		var x error
		raw, x = backupwire.Probe(ctx, ch, g, c, func(rc context.Context, ac hostbackup.Charge, id hostbackup.RuntimeID, challenge string) (hostbackup.Redemption, error) {
			z, e := observe()
			if e != nil || z.Target != p || ac != c {
				return hostbackup.Redemption{}, ErrRuntime
			}
			return hostbackup.RedeemPrivateProbe(backupLedger, ed, 65532, v.Trust, v.Release, z, id, c.Nonce, challenge)
		})
		return x
	})
	if e != nil {
		return no, ErrRuntime
	}
	z, e := observe()
	if e != nil || z.Target != p {
		return no, ErrRuntime
	}
	if e = hostbackup.RetainNativeProof(backupLedger, ed, 65532, c, v.Trust, v.Release, z, raw); e != nil {
		return no, e
	}
	if _, e = hostbackup.FinishFromRetained(backupLedger, ed, 65532, c, v.Trust, v.Release, z); e != nil {
		return no, e
	}
	if e = d.withPrivateBackupPeer(ctx, v.Pin, v.Seen, valid, func(ch io.ReadWriter, g func() bool) error { return backupwire.Arm(ch, g) }); e != nil {
		return no, e
	}
	return BackupPromotionResult{State: "qualified_manual_enrollment", ReportSHA: backupDigest(raw)}, nil
}
