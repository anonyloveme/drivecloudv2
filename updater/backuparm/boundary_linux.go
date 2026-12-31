//go:build linux

// Package backuparm provisions optional, separately approved B backup staging.
// Neither a GitHub release, an administrative HTTP request nor a successful
// update grants Telegram send authority.
package backuparm

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"golang.org/x/sys/unix"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"telecloud/backupwire"
	"telecloud/hostbackup"
	hc "telecloud/updater/hostclient"
	tx "telecloud/updater/transaction"
	"time"
)

var ErrUnavailable = errors.New("backup package is not provisioned: keep current release online")

const operatorBase = "/var/lib/drivecloud-updater/backup-v2/reserved"
const jobsBase = "/var/lib/drivecloud-updater/jobs"

type Selection struct {
	// Standard is an affirmative classification from verified release policy, NOT
	// the absence of a root receipt. Unknown/rejected releases must return error.
	Standard     bool
	Target       tx.Identity
	ProvisionSHA string
}
type Provision struct {
	Version                                                                                                                                  int
	Purpose                                                                                                                                  string
	Target                                                                                                                                   tx.Identity
	DBPath                                                                                                                                   string
	DBDev, DBInode, StageDev, StageInode, StageMountID, NamespaceDev, NamespaceInode, CapacityBytes, DBMaxBytes, WALReserveBytes, ChunkBytes uint64
	Issued, Expires                                                                                                                          int64
}

// HostMountAction selects one signed stock host-namespace operation. No caller
// path, mount flags, or arbitrary source can cross this boundary.
type HostMountAction string

const (
	HostMountVisibility HostMountAction = "visibility"
	HostMountStage      HostMountAction = "stage"
	HostMountCarry      HostMountAction = "carry"
)

type HostMountRequest struct {
	Kind HostMountAction
	// Preflight has no Job argument. The transport derives the authoritative
	// Preparing job from durable state; private Stage passes its exact job.
	Job    string
	Target tx.Identity
}

type Config struct {
	HostMount func(context.Context, HostMountRequest) error
	Daemon    func(context.Context) (DockerMountPeer, error)
	Select    func(context.Context, tx.Identity) (Selection, error)
	// The supervisor obtains fresh operator authority independently of B. No
	// approval is the safe default and NEVER transmits even a synthetic blob.
	Review   func(context.Context, hc.RuntimeIntent, hc.CandidatePin, hc.Observed, hc.PromotionReceipt) (hc.ExplicitBackupReview, hostbackup.Trust, hostbackup.ReleaseReceipt, error)
	Evidence hc.BackupBoundaryReader
	Docker   *hc.Docker
	Store    *tx.DiskStore
}
type Boundary struct {
	domain mountDomain
	mu     sync.Mutex
	cfg    Config
	hold   *lease
	roots  roots
}
type roots struct{ res, jobs string }
type lease struct {
	selected        Selection
	grant           Provision
	base            string
	lock, vol, tree *os.File
}

func (l *lease) close() {
	if l == nil {
		return
	}
	for _, f := range []*os.File{l.tree, l.vol, l.lock} {
		if f != nil {
			f.Close()
		}
	}
}
func New(c Config) (*Boundary, error) {
	if c.Select == nil {
		return nil, ErrUnavailable
	}
	return &Boundary{domain: stockMount(), cfg: c, roots: roots{operatorBase, jobsBase}}, nil
}
func (b *Boundary) Close() {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.hold.close()
	b.hold = nil
}
func digest(s string, n int) bool {
	v, e := hex.DecodeString(s)
	return e == nil && len(v) == n && s == strings.ToLower(s) && !bytes.Equal(v, make([]byte, n))
}
func checkedDir(path string, uid, gid uint32, perm os.FileMode) (*os.File, unix.Stat_t, error) {
	var z unix.Stat_t
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, z, ErrUnavailable
	}
	for cur := filepath.Dir(path); ; cur = filepath.Dir(cur) {
		var u unix.Stat_t
		if unix.Lstat(cur, &u) != nil || u.Mode&unix.S_IFMT != unix.S_IFDIR || u.Uid != 0 || u.Mode&0022 != 0 {
			return nil, z, ErrUnavailable
		}
		if cur == "/" {
			break
		}
	}
	fd, e := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if e != nil {
		return nil, z, ErrUnavailable
	}
	q := os.NewFile(uintptr(fd), path)
	if unix.Fstat(fd, &z) != nil || z.Uid != uid || z.Gid != gid || z.Mode&07777 != uint32(perm) {
		q.Close()
		return nil, z, ErrUnavailable
	}
	return q, z, nil
}
func readFixed(base, name string, max int) ([]byte, error) {
	f, e := os.OpenFile(filepath.Join(base, name), os.O_RDONLY|unix.O_NOFOLLOW, 0)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	var st unix.Stat_t
	if unix.Fstat(int(f.Fd()), &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Mode&07777 != 0400 || st.Uid != 0 || st.Gid != 0 || st.Nlink != 1 || st.Size < 1 || st.Size > int64(max) {
		return nil, ErrUnavailable
	}
	data, e := io.ReadAll(io.LimitReader(f, int64(max)+1))
	if e != nil || len(data) > max {
		return nil, ErrUnavailable
	}
	return data, nil
}
func fspace(fd int) (uint64, uint64, int64, error) {
	var s unix.Statfs_t
	if unix.Fstatfs(fd, &s) != nil || s.Bsize <= 0 || s.Bavail > s.Blocks || s.Blocks > ^uint64(0)/uint64(s.Bsize) {
		return 0, 0, 0, ErrUnavailable
	}
	return s.Blocks * uint64(s.Bsize), s.Bavail * uint64(s.Bsize), s.Type, nil
}
func mountID(raw []byte, path string) (uint64, error) {
	var id uint64
	for _, line := range strings.Split(string(raw), "\n") {
		a, b, ok := strings.Cut(line, " - ")
		l, r := strings.Fields(a), strings.Fields(b)
		if !ok || len(l) < 6 || len(r) < 3 || l[4] != path {
			continue
		}
		if id != 0 || l[3] != "/" || (r[0] != "ext4" && r[0] != "xfs") {
			return 0, ErrUnavailable
		}
		for _, v := range []string{"rw", "nodev", "nosuid", "noexec"} {
			if !strings.Contains(","+l[5]+",", ","+v+",") {
				return 0, ErrUnavailable
			}
		}
		n, e := strconv.ParseUint(l[0], 10, 64)
		if e != nil || n == 0 {
			return 0, ErrUnavailable
		}
		id = n
	}
	if id == 0 {
		return 0, ErrUnavailable
	}
	return id, nil
}

// Preserve strict single-row handling. The only second-row case is a proven
// protected supervisor projection. PID 1 and dockerd lookups remain strict.
func supervisorMountID(raw []byte, path string, pid int, expected tx.Identity) (uint64, error) {
	id, e := mountID(raw, path)
	if e == nil {
		return id, nil
	}
	id, e = hc.ProjectedMountID(raw, path, pid, expected)
	if e != nil {
		return 0, ErrUnavailable
	}
	return id, nil
}
func mi() ([]byte, error) {
	f, e := os.Open("/proc/self/mountinfo")
	if e != nil {
		return nil, e
	}
	defer f.Close()
	d, e := io.ReadAll(io.LimitReader(f, (2<<20)+1))
	if e != nil || len(d) > 2<<20 {
		return nil, ErrUnavailable
	}
	return d, nil
}
func (p Provision) valid(n tx.Identity, now int64) bool {
	return n.Valid() && p.Version == 1 && p.Purpose == "dedicated-release-B-staging" && p.Target == n && filepath.IsAbs(p.DBPath) && filepath.Clean(p.DBPath) == p.DBPath && p.DBPath != "/" && p.DBDev > 0 && p.DBInode > 0 && p.StageDev > 0 && p.StageDev != p.DBDev && p.StageInode > 0 && p.StageMountID > 0 && p.NamespaceDev > 0 && p.NamespaceInode > 0 && p.CapacityBytes >= 64<<20 && p.CapacityBytes <= 128<<30 && p.DBMaxBytes >= 1<<20 && p.DBMaxBytes <= 32<<30 && p.ChunkBytes >= 1024 && p.ChunkBytes <= 32<<20 && p.DBMaxBytes <= p.ChunkBytes*4096 && p.DBMaxBytes <= (p.CapacityBytes-(64<<20))/3 && p.WALReserveBytes >= p.DBMaxBytes+(64<<20) && p.WALReserveBytes <= 1<<40 && p.Issued > 0 && now >= p.Issued && now < p.Expires && p.Expires-p.Issued <= 24*3600
}
func (b *Boundary) choice(c context.Context, n tx.Identity) (Selection, error) {
	if b == nil || c == nil || c.Err() != nil || !n.Valid() || b.cfg.Select == nil {
		return Selection{}, ErrUnavailable
	}
	s, e := b.cfg.Select(c, n)
	if e != nil || s.Target != n || s.Standard && s.ProvisionSHA != "" || !s.Standard && !digest(s.ProvisionSHA, 32) {
		return Selection{}, ErrUnavailable
	}
	return s, nil
}
func loadGrant(root string, s Selection) (Provision, string, error) {
	var p Provision
	dir := filepath.Join(root, s.Target.ManifestSHA256)
	d, _, e := checkedDir(dir, 0, 0, 0700)
	if e != nil {
		return p, "", e
	}
	defer d.Close()
	raw, e := readFixed(dir, "provision.json", 8192)
	hash := sha256.Sum256(raw)
	if e != nil || hex.EncodeToString(hash[:]) != s.ProvisionSHA {
		return p, "", ErrUnavailable
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&p) != nil || dec.Decode(new(any)) != io.EOF || !backupwire.CanonicalJSON(raw, p) || !p.valid(s.Target, time.Now().Unix()) {
		return p, "", ErrUnavailable
	}
	return p, dir, nil
}
func statns(p Provision) bool {
	var n unix.Stat_t
	return unix.Stat("/proc/self/ns/mnt", &n) == nil && uint64(n.Dev) == p.NamespaceDev && n.Ino == p.NamespaceInode
}
func validateVolumeDomain(c context.Context, md mountDomain, base string, p Provision, fd int, dfd int, fresh bool, allowProjection bool) (uint64, error) {
	var a, vol, data, root unix.Stat_t
	raw, e := mi()
	if e != nil || !statns(p) || unix.Fstat(fd, &vol) != nil || unix.Lstat(filepath.Join(base, "volume"), &a) != nil || a.Dev != vol.Dev || a.Ino != vol.Ino || vol.Uid != 65532 || vol.Gid != 65532 || vol.Mode&07777 != 0700 || uint64(vol.Dev) != p.StageDev || vol.Ino != p.StageInode || unix.Fstat(dfd, &data) != nil || uint64(data.Dev) != p.DBDev || data.Ino != p.DBInode || unix.Stat("/", &root) != nil || root.Dev == vol.Dev {
		return 0, ErrUnavailable
	}
	id, e := mountID(raw, filepath.Join(base, "volume"))
	if allowProjection && (e != nil || md.kind != 1) {
		id, e = md.mount(c, raw, filepath.Join(base, "volume"), os.Getpid(), p.Target)
	}
	size, free, t, er := fspace(fd)
	_, dbfree, _, de := fspace(dfd)
	if e != nil || id != p.StageMountID || er != nil || de != nil || size != p.CapacityBytes || t != unix.EXT4_SUPER_MAGIC && t != unix.XFS_SUPER_MAGIC || free < 64<<20 || fresh && free < 3*p.DBMaxBytes+(64<<20) || dbfree < p.WALReserveBytes {
		return 0, ErrUnavailable
	}
	return id, nil
}
func checkData(p Provision, fd int, fresh bool, base string) error {
	return checkDataMode(context.Background(), stockMount(), p, fd, fresh, base, true)
}
func checkDataStrict(p Provision, fd int, fresh bool, base string) error {
	return checkDataMode(context.Background(), stockMount(), p, fd, fresh, base, false)
}
func checkDataMode(c context.Context, md mountDomain, p Provision, fd int, fresh bool, base string, allowProjection bool) error {
	full, e := filepath.EvalSymlinks(p.DBPath)
	if e != nil || full != p.DBPath {
		return ErrUnavailable
	}
	df, e := unix.Open(p.DBPath, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if e != nil {
		return ErrUnavailable
	}
	defer unix.Close(df)
	_, e = validateVolumeDomain(c, md, base, p, fd, df, fresh, allowProjection)
	return e
}
func cleanVolume(fd int) bool {
	q, e := unix.Openat(fd, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if e != nil {
		return false
	}
	f := os.NewFile(uintptr(q), "volume")
	defer f.Close()
	v, e := f.Readdirnames(2)
	if e != nil && e != io.EOF {
		return false
	}
	if len(v) == 0 {
		return true
	}
	var z unix.Stat_t
	return len(v) == 1 && v[0] == "lost+found" && unix.Fstatat(fd, "lost+found", &z, unix.AT_SYMLINK_NOFOLLOW) == nil && z.Mode&unix.S_IFMT == unix.S_IFDIR && z.Uid == 0 && z.Gid == 0 && z.Mode&07777 == 0700
}
func claimRead(base string) (string, error) {
	r, e := readFixed(base, "claimed-job", 120)
	if os.IsNotExist(e) {
		return "", nil
	}
	if e != nil || !digest(string(r), 16) {
		return "", ErrUnavailable
	}
	return string(r), nil
}
func (b *Boundary) reserve(c context.Context, s Selection, job string) (*lease, error) {
	if os.Geteuid() != 0 || b.domain.check(c, s.Target) != nil {
		return nil, ErrUnavailable
	}
	p, base, e := loadGrant(b.roots.res, s)
	if e != nil {
		return nil, e
	}
	claimed, e := claimRead(base)
	if e != nil || claimed != "" && claimed != job {
		return nil, ErrUnavailable
	}
	fresh := claimed == ""
	if l := b.hold; l != nil && l.selected == s && l.grant == p {
		if checkDataMode(c, b.domain, p, int(l.vol.Fd()), fresh, base, true) != nil {
			return nil, ErrUnavailable
		}
		return l, nil
	}
	if b.hold != nil {
		return nil, ErrUnavailable
	}
	l := &lease{selected: s, grant: p, base: base}
	defer func() {
		if b.hold != l {
			l.close()
		}
	}()
	fd, e := unix.Open(filepath.Join(base, "lease.lock"), unix.O_RDWR|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if e != nil {
		return nil, ErrUnavailable
	}
	l.lock = os.NewFile(uintptr(fd), "lease")
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Mode&07777 != 0600 || st.Uid != 0 || st.Gid != 0 || st.Nlink != 1 || unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB) != nil {
		return nil, ErrUnavailable
	}
	claimedAgain, ce := claimRead(base)
	if ce != nil || claimedAgain != claimed {
		return nil, ErrUnavailable
	}
	l.vol, _, e = checkedDir(filepath.Join(base, "volume"), 65532, 65532, 0700)
	if e != nil || checkDataMode(c, b.domain, p, int(l.vol.Fd()), fresh, base, true) != nil || fresh && !cleanVolume(int(l.vol.Fd())) {
		return nil, ErrUnavailable
	}
	if b.cfg.HostMount == nil {
		tree, e := unix.OpenTree(int(l.vol.Fd()), "", unix.OPEN_TREE_CLONE|unix.OPEN_TREE_CLOEXEC|unix.AT_EMPTY_PATH)
		if e != nil {
			return nil, ErrUnavailable
		}
		l.tree = os.NewFile(uintptr(tree), "held-mount")
	}
	b.hold = l
	return l, nil
}
func (b *Boundary) Preflight(c context.Context, n tx.Identity) error {
	s, e := b.choice(c, n)
	if e != nil || s.Standard {
		return e
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	l, e := b.reserve(c, s, "")
	if e != nil {
		return e
	}
	if e = b.visible(c, l); e != nil {
		l.close()
		b.hold = nil
	}
	return e
}
func oneJob(base, job string) error {
	v, e := claimRead(base)
	if e != nil || v != "" && v != job {
		return ErrUnavailable
	}
	if v == job {
		return nil
	}
	dir, _, e := checkedDir(base, 0, 0, 0700)
	if e != nil {
		return e
	}
	defer dir.Close()
	q, e := os.CreateTemp(base, ".claim-")
	if e != nil {
		return ErrUnavailable
	}
	defer os.Remove(q.Name())
	defer q.Close()
	if _, e = q.WriteString(job); e != nil || q.Chmod(0400) != nil || q.Sync() != nil || os.Link(q.Name(), filepath.Join(base, "claimed-job")) != nil || os.Remove(q.Name()) != nil || dir.Sync() != nil {
		return ErrUnavailable
	}
	v, e = claimRead(base)
	if e != nil || v != job {
		return ErrUnavailable
	}
	return nil
}
func createPolicy(j *os.File, path string) (unix.Stat_t, error) {
	fd := int(j.Fd())
	e := unix.Mkdirat(fd, "backup-policy", 0700)
	if e == nil {
		if unix.Fchownat(fd, "backup-policy", 0, 65532, unix.AT_SYMLINK_NOFOLLOW) != nil || unix.Fchmodat(fd, "backup-policy", 0750, unix.AT_SYMLINK_NOFOLLOW) != nil || j.Sync() != nil {
			return unix.Stat_t{}, ErrUnavailable
		}
	} else if e != unix.EEXIST {
		return unix.Stat_t{}, ErrUnavailable
	}
	f, z, e := checkedDir(path, 0, 65532, 0750)
	if f != nil {
		f.Close()
	}
	return z, e
}
func provision(c context.Context, b *Boundary, l *lease, job string) (hc.CandidateBackupCaps, error) {
	var no hc.CandidateBackupCaps
	p := l.grant
	jp := filepath.Join(b.roots.jobs, job)
	j, _, e := checkedDir(jp, 0, 0, 0700)
	if e != nil || !digest(job, 16) {
		return no, ErrUnavailable
	}
	defer j.Close()
	if b.domain.check(c, p.Target) != nil || oneJob(l.base, job) != nil {
		return no, ErrUnavailable
	}
	policy, e := createPolicy(j, filepath.Join(jp, "backup-policy"))
	if e != nil {
		return no, e
	}
	stage := filepath.Join(jp, "backup-stage")
	fd := int(j.Fd())
	e = unix.Mkdirat(fd, "backup-stage", 0700)
	if e != nil && e != unix.EEXIST {
		return no, ErrUnavailable
	}
	raw, e := mi()
	if e != nil {
		return no, e
	}
	id, isMounted := b.domain.mount(c, raw, stage, os.Getpid(), p.Target)
	if isMounted != nil {
		// Refuse to mount over an unexpected existing mount or nonempty directory.
		for _, line := range strings.Split(string(raw), "\n") {
			z := strings.Fields(line)
			if len(z) > 4 && z[4] == stage {
				return no, ErrUnavailable
			}
		}
		f, _, er := checkedDir(stage, 0, 0, 0700)
		if er != nil {
			return no, er
		}
		defer f.Close()
		names, er := f.Readdirnames(1)
		if er != io.EOF || len(names) != 0 {
			return no, ErrUnavailable
		}
		if b.cfg.HostMount != nil {
			if b.cfg.HostMount(c, HostMountRequest{Kind: HostMountStage, Job: job, Target: p.Target}) != nil || c.Err() != nil {
				return no, ErrUnavailable
			}
		} else {
			if l.tree == nil || unix.MoveMount(int(l.tree.Fd()), "", int(f.Fd()), "", unix.MOVE_MOUNT_F_EMPTY_PATH|unix.MOVE_MOUNT_T_EMPTY_PATH) != nil {
				return no, ErrUnavailable
			}
			l.tree.Close()
			l.tree = nil
		}
		raw, e = mi()
		if e != nil {
			return no, e
		}
		id, isMounted = b.domain.mount(c, raw, stage, os.Getpid(), p.Target)
	}
	dest, ds, e := checkedDir(stage, 65532, 65532, 0700)
	if e != nil || isMounted != nil {
		return no, ErrUnavailable
	}
	defer dest.Close()
	if uint64(ds.Dev) != p.StageDev || ds.Ino != p.StageInode || checkDataMode(c, b.domain, p, int(l.vol.Fd()), false, l.base, true) != nil {
		return no, ErrUnavailable
	}
	return hc.CandidateBackupCaps{Enabled: true, ArtifactSHA: p.Target.ArtifactSHA256, StageDev: p.StageDev, StageInode: p.StageInode, StageMountID: id, CapacityBytes: p.CapacityBytes, DBMaxBytes: p.DBMaxBytes, WALReserveBytes: p.WALReserveBytes, ChunkBytes: p.ChunkBytes, PolicyDev: uint64(policy.Dev), PolicyInode: policy.Ino}, nil
}
func (b *Boundary) PreparePrivate(c context.Context, x hc.RuntimeIntent) (hc.CandidateBackupCaps, error) {
	var no hc.CandidateBackupCaps
	s, e := b.choice(c, x.Next)
	if e != nil || s.Standard {
		return no, e
	}
	if !digest(x.Job, 16) || x.Artifact.SHA256 != x.Next.ArtifactSHA256 || x.Artifact.Transaction != x.Job {
		return no, ErrUnavailable
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	l, e := b.reserve(c, s, x.Job)
	if e != nil {
		return no, e
	}
	if x.Old.Data.Path != l.grant.DBPath || x.Old.Data.Dev != l.grant.DBDev || x.Old.Data.Ino != l.grant.DBInode {
		return no, ErrUnavailable
	}
	caps, er := provision(c, b, l, x.Job)
	if er != nil || !b.finalView(c, filepath.Join(b.roots.jobs, x.Job, "backup-stage"), caps.StageDev, caps.StageInode) {
		return no, ErrUnavailable
	}
	return caps, nil
}
func (b *Boundary) AfterPromotion(c context.Context, x hc.RuntimeIntent, pin hc.CandidatePin, o hc.Observed, r hc.PromotionReceipt) error {
	s, e := b.choice(c, x.Next)
	if e != nil || s.Standard {
		return e
	}
	pr, e := hc.LoadPromotion(x)
	if e != nil || pr != r || r.CID != pin.CID || o.CID != pin.CID || r.Process != o.Process || r.Artifact != x.Next.ArtifactSHA256 || !pin.Plan.Private || !pin.Plan.Backup.Enabled || pin.Plan.Backup.ArtifactSHA != r.Artifact {
		return ErrUnavailable
	}
	defer b.Close()
	if b.cfg.Review == nil {
		return nil
	}
	review, trust, rel, e := b.cfg.Review(c, x, pin, o, r)
	if e != nil {
		return e
	}
	if review == (hc.ExplicitBackupReview{}) {
		return nil
	}
	if b.cfg.Store == nil || b.cfg.Docker == nil || b.cfg.Evidence == nil {
		return ErrUnavailable
	}
	out, e := b.cfg.Docker.BackupAfterPromotion(c, hc.BackupPromotion{Intent: x, Pin: pin, Seen: o, Store: b.cfg.Store, Trust: trust, Release: rel, Review: review, Boundary: b.cfg.Evidence})
	if e != nil || out.State != "qualified_manual_enrollment" {
		return fmt.Errorf("%w: operator acceptance unfinished (do not resend)", ErrUnavailable)
	}
	return nil
}
