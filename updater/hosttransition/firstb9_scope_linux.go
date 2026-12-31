//go:build linux

package hosttransition

import (
	"context"
	"os"
	"path/filepath"
	up "telecloud/updater"
	tx "telecloud/updater/transaction"
	"time"
)

const firstB9TemplatePath = "/etc/drivecloud-updater/backup-template.json"
const stockPoolRoot = "/var/lib/drivecloud-updater/backup-v2/pools"
const stockReservedRoot = "/var/lib/drivecloud-updater/backup-v2/reserved"

const operator9Dir = "/var/lib/drivecloud-bootstrap-operator/forward-2.0.10-pool-operator-v4"
const operator9Allocation = operator9Dir + "/allocate-result.json"

type scopeEnrollmentSeal9 struct {
	Format                                                                                                   int
	Purpose                                                                                                  string
	Target                                                                                                   tx.Identity
	PoolID, AllocationSHA, HostInstallSHA, RestoreIntentSHA, PrivilegesSHA, BackupABISHA                     string
	TelegramSendAuthorized, BackupKeyProvisioned, ScopeBound, RestoreQualified, AutomaticSchedulerAuthorized bool
	Unix                                                                                                     int64
}

func validEnrollment9(s scopeEnrollmentSeal9, c firstB9Capability, allocation string, from, to int64) bool {
	return s.Format == 2 && s.Purpose == "first_b_backup_enrollment_only_no_send" && s.Target == c.FirstB && s.PoolID == c.PoolID &&
		s.HostInstallSHA == c.HostInstallSHA && s.RestoreIntentSHA == c.RestoreIntentSHA && s.PrivilegesSHA == c.PrivilegesSHA && s.BackupABISHA == c.BackupABISHA &&
		distinctHashes(s.AllocationSHA, s.HostInstallSHA, s.RestoreIntentSHA, s.PrivilegesSHA, s.BackupABISHA, c.ScopeSealSHA) && s.AllocationSHA == allocation &&
		!s.TelegramSendAuthorized && !s.BackupKeyProvisioned && !s.ScopeBound && !s.RestoreQualified && !s.AutomaticSchedulerAuthorized && from > 0 && s.Unix >= from && s.Unix <= to
}

type scopeSlot struct{ Dev, Ino, MountID, Capacity uint64 }
type scopePool struct {
	Version                                                                       int
	Purpose, ID, Repository, SignerSHA, PrivilegesSHA, BackupABISHA, ScopeSealSHA string
	Schema, DBMax, Chunk, WALReserve, NSDev, NSIno                                uint64
	Slots                                                                         [2]scopeSlot
}
type scopeProvision struct {
	Version                                                                                                                                  int
	Purpose                                                                                                                                  string
	Target                                                                                                                                   tx.Identity
	DBPath                                                                                                                                   string
	DBDev, DBInode, StageDev, StageInode, StageMountID, NamespaceDev, NamespaceInode, CapacityBytes, DBMaxBytes, WALReserveBytes, ChunkBytes uint64
	Issued, Expires                                                                                                                          int64
}

func poolShape(p scopePool, c firstB9Capability) bool {
	v, w := p.Slots[0], p.Slots[1]
	return p.Version == 1 && p.Purpose == "reusable-two-slot-backup" && p.ID == c.PoolID &&
		p.Repository == c.Repository && p.SignerSHA == c.SignerSHA && p.PrivilegesSHA == c.PrivilegesSHA && p.BackupABISHA == c.BackupABISHA &&
		p.ScopeSealSHA == c.ScopeSealSHA && p.Schema == c.FirstB.Schema && p.NSDev > 0 && p.NSIno > 0 &&
		v.Dev > 0 && w.Dev > 0 && v.Dev != w.Dev && v.Ino > 0 && w.Ino > 0 && v.MountID > 0 && w.MountID > 0 && v.MountID != w.MountID &&
		v.Capacity == w.Capacity && boundedPoolValues(v.Capacity, p.DBMax, p.Chunk, p.WALReserve)
}
func boundedPoolValues(cap, db, chunk, wal uint64) bool {
	return cap >= 64<<20 && cap <= 128<<30 && db >= 1<<20 && db <= 32<<30 && chunk >= 1024 && chunk <= 32<<20 &&
		db <= chunk*4096 && db <= (cap-(64<<20))/3 && wal >= db+(64<<20) && wal <= 1<<40
}
func provisionShape(p scopeProvision, c firstB9Capability, db scopePool, at int64) bool {
	return p.Version == 1 && p.Purpose == "dedicated-release-B-staging" && p.Target == c.FirstB &&
		filepath.IsAbs(p.DBPath) && filepath.Clean(p.DBPath) == p.DBPath && p.DBPath != "/" && p.DBDev > 0 && p.DBInode > 0 &&
		p.StageDev == db.Slots[0].Dev && p.StageDev != p.DBDev && p.StageInode == db.Slots[0].Ino &&
		p.StageMountID > 0 && p.StageMountID != db.Slots[0].MountID && p.NamespaceDev == db.NSDev && p.NamespaceInode == db.NSIno &&
		p.CapacityBytes == db.Slots[0].Capacity && p.DBMaxBytes == db.DBMax && p.ChunkBytes == db.Chunk && p.WALReserveBytes == db.WALReserve &&
		boundedPoolValues(p.CapacityBytes, p.DBMaxBytes, p.ChunkBytes, p.WALReserveBytes) &&
		p.Issued > 0 && at >= p.Issued && at < p.Expires && p.Expires-p.Issued <= 24*3600
}

// FirstB9ScopeAuthority is the separately authenticated protected capability
// evidence for this specific first B. Never current job/Apply/Telegram
// authority. Private fields cannot be populated by input JSON or bool callbacks.
type FirstB9ScopeAuthority struct {
	host      *HostAuthority
	ext       firstB9Extension
	cap       firstB9Capability
	pool      scopePool
	provision scopeProvision
	extSHA    string
	pins      [9]ScopeFilePin
}
type ScopeFilePin struct {
	Path, SHA string
	Max       int64
}

func (s *FirstB9ScopeAuthority) Base() tx.Identity {
	if s == nil {
		return tx.Identity{}
	}
	return s.ext.Base
}
func (s *FirstB9ScopeAuthority) Target() tx.Identity {
	if s == nil {
		return tx.Identity{}
	}
	return s.ext.FirstB
}
func (s *FirstB9ScopeAuthority) HostInstallSHA() string {
	if s == nil {
		return ""
	}
	return s.ext.HostInstallSHA
}
func (s *FirstB9ScopeAuthority) ExtensionSHA() string {
	if s == nil {
		return ""
	}
	return s.extSHA
}
func (s *FirstB9ScopeAuthority) TemplateSHA() string {
	if s == nil {
		return ""
	}
	return s.ext.TemplateSHA
}
func (s *FirstB9ScopeAuthority) CapabilitySHA() string {
	if s == nil {
		return ""
	}
	return s.ext.CapabilitySHA
}
func (s *FirstB9ScopeAuthority) PoolID() string {
	if s == nil {
		return ""
	}
	return s.cap.PoolID
}
func (s *FirstB9ScopeAuthority) PoolSHA() string {
	if s == nil {
		return ""
	}
	return s.cap.PoolSHA
}
func (s *FirstB9ScopeAuthority) ProvisionSHA() string {
	if s == nil {
		return ""
	}
	return s.cap.ProvisionSHA
}
func (s *FirstB9ScopeAuthority) ScopeSealSHA() string {
	if s == nil {
		return ""
	}
	return s.cap.ScopeSealSHA
}
func (s *FirstB9ScopeAuthority) SignerSHA() string {
	if s == nil {
		return ""
	}
	return s.cap.SignerSHA
}
func (s *FirstB9ScopeAuthority) ProfileMarker() (string, string) {
	if s == nil {
		return "", ""
	}
	return s.cap.PrivilegesSHA, s.cap.BackupABISHA
}
func (s *FirstB9ScopeAuthority) EvidencePins() [9]ScopeFilePin {
	if s == nil {
		return [9]ScopeFilePin{}
	}
	return s.pins
}

func scopePin(path string, max int64) (*protectedFile, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || max < 1 || max > 512<<10 {
		return nil, errRefused
	}
	return openUnder("/", path[1:], owner{0, 0}, 0400, max)
}

// ReadFirstB9Scope derives exact root evidence independently, only from a
// concrete HostAuthority and actual protected files. Missing/malformed v2
// scope never falls back to a v1 or unqualified legacy capability.
func ReadFirstB9Scope(ctx context.Context, h *HostAuthority) (*FirstB9ScopeAuthority, error) {
	if h == nil || h.RequireHost(ctx, GateBackupSelection) != nil {
		return nil, errRefused
	}
	for _, path := range []string{"/etc/drivecloud-updater/first-b-capability-extension.json"} {
		if _, e := os.Lstat(path); !os.IsNotExist(e) {
			return nil, errRefused
		}
	}
	// Legacy capability file, if retained, is never read or used here.
	var files []*protectedFile
	defer func() {
		for _, p := range files {
			p.Close()
		}
	}()
	read := func(path string, max int64) ([]byte, error) {
		p, e := scopePin(path, max)
		if e != nil {
			return nil, e
		}
		files = append(files, p)
		return p.readSmall()
	}
	ext, e := read(firstB9ExtensionPath, 65536)
	if e != nil {
		return nil, errRefused
	}
	capRaw, e := read(firstB9CapabilityPath, 65536)
	if e != nil {
		return nil, errRefused
	}
	completion, e := read(completedReceiptPath, 65536)
	if e != nil {
		return nil, errRefused
	}
	restore, e := read(restoreIntentPath, 65536)
	if e != nil {
		return nil, errRefused
	}
	x, c, e := inspectFirstB9Scope(ext, capRaw, completion, restore, time.Now())
	if e != nil || x.Base != h.Base() || x.FirstB != h.Target() || x.HostInstallSHA != h.HostInstallSHA() ||
		x.RestoreIntentSHA != h.RestoreIntentSHA() || x.BootID != h.BootID() {
		return nil, errRefused
	}
	poolPath := stockPoolRoot + "/" + c.PoolID + "/pool.json"
	provPath := stockReservedRoot + "/" + x.FirstB.ManifestSHA256 + "/provision.json"
	pRaw, e := read(poolPath, 16384)
	if e != nil || sha(pRaw) != c.PoolSHA {
		return nil, errRefused
	}
	var p scopePool
	if up.CanonicalDecode(pRaw, &p) != nil || !poolShape(p, c) {
		return nil, errRefused
	}
	gRaw, e := read(provPath, 8192)
	if e != nil || sha(gRaw) != c.ProvisionSHA {
		return nil, errRefused
	}
	var g scopeProvision
	if up.CanonicalDecode(gRaw, &g) != nil || !provisionShape(g, c, p, x.ObservedUnix) {
		return nil, errRefused
	}
	sealPath := stockPoolRoot + "/" + c.PoolID + "/scope-enrollment-only.json"
	sealRaw, e := read(sealPath, 8192)
	if e != nil || sha(sealRaw) != c.ScopeSealSHA {
		return nil, errRefused
	}
	alloc, e := scopePin(operator9Allocation, 65536)
	if e != nil {
		return nil, errRefused
	}
	files = append(files, alloc)
	allocHash, e := alloc.digest()
	var seal scopeEnrollmentSeal9
	if e != nil || up.CanonicalDecode(sealRaw, &seal) != nil || !validEnrollment9(seal, c, allocHash, h.ObservedUnix(), x.ObservedUnix) {
		return nil, errRefused
	}
	tpl, e := scopePin(firstB9TemplatePath, 512<<10)
	if e != nil {
		return nil, errRefused
	}
	files = append(files, tpl)
	tplSHA, e := tpl.digest()
	if e != nil || tplSHA != x.TemplateSHA {
		return nil, errRefused
	}
	for _, q := range files {
		if !q.stable() {
			return nil, errRefused
		}
	}
	if h.RequireHost(ctx, GateBackupSelection) != nil {
		return nil, errRefused
	}
	return &FirstB9ScopeAuthority{host: h, ext: x, cap: c, pool: p, provision: g, extSHA: sha(ext), pins: [9]ScopeFilePin{
		{firstB9ExtensionPath, sha(ext), 65536}, {firstB9CapabilityPath, x.CapabilitySHA, 65536},
		{completedReceiptPath, x.HostInstallSHA, 65536}, {restoreIntentPath, x.RestoreIntentSHA, 65536},
		{sealPath, c.ScopeSealSHA, 8192}, {operator9Allocation, allocHash, 65536}, {poolPath, c.PoolSHA, 16384}, {provPath, c.ProvisionSHA, 8192}, {firstB9TemplatePath, x.TemplateSHA, 512 << 10}}}, nil
}

// Host may start inert before extension publication, but only when both
// exact new evidence files are absent (partial or conflicting is refused).
func FirstB9Pending(ctx context.Context, h *HostAuthority) bool {
	if h == nil || h.RequireHost(ctx, GateBackupSelection) != nil {
		return false
	}
	for _, p := range []string{firstB9ExtensionPath, firstB9CapabilityPath, "/etc/drivecloud-updater/first-b-capability-extension.json"} {
		if _, e := os.Lstat(p); !os.IsNotExist(e) {
			return false
		}
	}
	return true
}
func (s *FirstB9ScopeAuthority) Require(ctx context.Context) error {
	if s == nil || s.host == nil {
		return errRefused
	}
	// Independently reread actual root protected canonical scope and all exact
	// pins. Type, not caller-supplied path list or hash, confers this inspection.
	v, e := ReadFirstB9Scope(ctx, s.host)
	if e != nil || v.ext != s.ext || v.cap != s.cap || v.pool != s.pool || v.provision != s.provision || v.pins != s.pins {
		return errRefused
	}
	return nil
}
func (s *FirstB9ScopeAuthority) CurrentFirstB(ctx context.Context, expected tx.Identity) bool {
	if s == nil || s.Require(ctx) != nil || expected != s.ext.FirstB {
		return false
	}
	now := time.Now().Unix()
	return now >= s.provision.Issued && now < s.provision.Expires && s.host.CurrentFirstBValid(ctx, expected)
}
