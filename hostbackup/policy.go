// Package hostbackup provides the Release B binding. The app cannot authorize itself.
// Linux observations and read-only operator attestations are separate trust boundaries.
package hostbackup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
)

var ErrDenied = errors.New("backup host binding unavailable")

const proofDir = "/run/drivecloud-backup-policy"
const reserve = 64 << 20

type CarriedAuthority struct{ OriginalNonce, OriginalArtifact, OriginalCID, ParentPolicySHA, ParentCID, AnchorSHA, ScopeSealSHA, SignedManifestSHA, PolicyMatchSHA, ProjectionSHA string }
type Policy struct {
	Carry   CarriedAuthority `json:"continuation,omitzero"`
	Version int              `json:"version"`
	// Opaque UUID/nonce of one service promotion; CID and mount-spec are operator-observed,
	// not taken from an HTTP request or untrusted container environment.
	Generation      string `json:"generation"`
	ContainerID     string `json:"container_id"`
	SpecSHA         string `json:"spec_sha256"`
	ArtifactSHA     string `json:"artifact_sha256"`
	ReportSHA       string `json:"acceptance_sha256"`
	NSInode         uint64 `json:"mount_namespace_inode"`
	StartTicks      uint64 `json:"start_ticks"`
	BootID          string `json:"boot_id"`
	SourceDev       uint64 `json:"source_device"`
	SourceIno       uint64 `json:"source_inode"`
	StagePath       string `json:"stage_path"`
	StageDev        uint64 `json:"stage_device"`
	StageMount      uint64 `json:"stage_mount_id"`
	DedicatedVolume bool   `json:"dedicated_volume"`
	StageMax        int64  `json:"stage_limit_bytes"`
	DBMax           int64  `json:"database_limit_bytes"`
	Chunk           int    `json:"chunk_bytes"`
	Account         int64  `json:"account_id"`
	Peer            int64  `json:"peer_id"`
	PeerKind        string `json:"peer_kind"`
}
type Acceptance struct {
	Version       int    `json:"version"`
	ArtifactSHA   string `json:"artifact_sha256"`
	ContainerID   string `json:"acceptance_container_id"`
	EvidenceSHA   string `json:"evidence_sha256"`
	Account       int64  `json:"account_id"`
	Peer          int64  `json:"peer_id"`
	PeerKind      string `json:"peer_kind"`
	Synthetic     bool   `json:"synthetic_only"`
	SingleSession bool   `json:"single_session"`
	Capped        bool   `json:"bounded_remote_writes"`
	Encrypted     bool   `json:"encrypted_only"`
	Exact         bool   `json:"exact_readback"`
	Fresh         bool   `json:"fresh_restore"`
	Key           bool   `json:"key_matches"`
	Metadata      bool   `json:"metadata_matches"`
	Source        bool   `json:"source_unchanged"`
}
type observed struct {
	exe, boot                                                                string
	ns, ticks, srcDev, srcIno, stageDev, stageMount, capacity, free, srcFree uint64
}
type witness interface {
	policy() ([]byte, []byte, error)
	executable() (string, error)
	observe(string, string) (observed, error)
}
type Bound struct {
	p         Policy
	w         witness
	policySum [32]byte
	exe, db   string
}

func (b *Bound) Policy() Policy { return b.p }
func hexID(s string, n int) bool {
	x, e := hex.DecodeString(s)
	return e == nil && len(x) == n && s == strings.ToLower(s) && len(bytes.Trim(x, "\x00")) > 0
}
func decode(b []byte, x any) bool {
	if len(b) < 2 || len(b) > 16384 {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	return d.Decode(x) == nil && d.Decode(new(any)) == io.EOF
}
func digest(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
func validTarget(p Policy) bool {
	return p.Version == 1 && hexID(p.Generation, 16) && hexID(p.ContainerID, 32) && hexID(p.SpecSHA, 32) && hexID(p.ArtifactSHA, 32) && p.StartTicks != 0 && p.NSInode != 0 && len(p.BootID) == 36 && p.SourceDev != 0 && p.SourceIno != 0 && p.StageDev != 0 && p.StageMount != 0 && p.SourceDev != p.StageDev && p.StagePath != "" && filepath.IsAbs(p.StagePath) && filepath.Clean(p.StagePath) == p.StagePath && p.DBMax >= 1 && p.DBMax <= 32<<30 && p.Chunk >= 1024 && p.Chunk <= 32<<20 && p.DBMax <= int64(p.Chunk)*4096 && p.DedicatedVolume && p.StageMax >= 3*p.DBMax+reserve && p.StageMax <= 128<<30 && p.Account > 0 && p.Peer > 0 && (p.PeerKind == "chat" || p.PeerKind == "channel")
}
func validate(p Policy, a Acceptance) bool {
	originOK := a.ArtifactSHA == p.ArtifactSHA
	if c := p.Carry; c != (CarriedAuthority{}) {
		originOK = hexID(c.OriginalNonce, 16) && a.ArtifactSHA == c.OriginalArtifact && a.ContainerID == c.OriginalCID && c.OriginalArtifact != p.ArtifactSHA && c.ParentCID != p.ContainerID && hexID(c.OriginalCID, 32) && hexID(c.ParentCID, 32) && hexID(c.OriginalArtifact, 32) && hexID(c.ParentPolicySHA, 32) && hexID(c.AnchorSHA, 32) && hexID(c.ScopeSealSHA, 32) && hexID(c.SignedManifestSHA, 32) && hexID(c.PolicyMatchSHA, 32) && hexID(c.ProjectionSHA, 32)
	}
	return validTarget(p) && hexID(p.ReportSHA, 32) && a.Version == 1 && originOK && hexID(a.ContainerID, 32) && hexID(a.EvidenceSHA, 32) && a.Account == p.Account && a.Peer == p.Peer && a.PeerKind == p.PeerKind && a.Synthetic && a.SingleSession && a.Capped && a.Encrypted && a.Exact && a.Fresh && a.Key && a.Metadata && a.Source
}
func open(db string, w witness) (*Bound, error) {
	pb, ab, e := w.policy()
	if e != nil {
		return nil, ErrDenied
	}
	var p Policy
	var a Acceptance
	if !decode(pb, &p) || !decode(ab, &a) || !validate(p, a) || digest(ab) != p.ReportSHA {
		return nil, ErrDenied
	}
	exe, e := w.executable()
	if e != nil || exe != p.ArtifactSHA {
		return nil, ErrDenied
	}
	b := &Bound{p: p, w: w, db: db, exe: exe, policySum: sha256.Sum256(pb)}
	if !b.live(true) {
		return nil, ErrDenied
	}
	return b, nil
}
func (b *Bound) live(newJob bool) bool {
	pb, ab, e := b.w.policy()
	if e != nil || sha256.Sum256(pb) != b.policySum || digest(ab) != b.p.ReportSHA {
		return false
	}
	v, e := b.w.observe(b.db, b.p.StagePath)
	if e != nil {
		return false
	}
	return physMatches(b.p, v, newJob)
}
func physMatches(p Policy, v observed, newJob bool) bool {
	room := uint64(3*p.DBMax + reserve)
	return v.boot == p.BootID && v.ns == p.NSInode && v.ticks == p.StartTicks && v.srcDev == p.SourceDev && v.srcIno == p.SourceIno && v.stageDev == p.StageDev && v.stageMount == p.StageMount && v.capacity <= uint64(p.StageMax) && v.capacity >= room && v.free >= reserve && v.srcFree >= uint64(p.DBMax)+reserve && (!newJob || v.free >= room)
}

// NewJob and Take are supplied ONLY by the compiled-in shared writer gate. A
// job holding a lease is not revoked by ordinary drain; generation/volume/pin
// loss still fail closed throughout the job. Do not pass a request context.
func (b *Bound) Admitted(newJob func() bool) bool { return newJob != nil && newJob() && b.live(true) }

type Lease struct {
	b        *Bound
	ctx      context.Context
	stop     func()
	once     sync.Once
	released atomic.Bool
}

func (b *Bound) Acquire(ctx context.Context, take func() (func(), bool)) (*Lease, error) {
	if ctx == nil || ctx.Err() != nil || take == nil {
		return nil, ErrDenied
	}
	done, ok := take()
	if !ok || done == nil {
		return nil, ErrDenied
	}
	if !b.live(true) || ctx.Err() != nil {
		done()
		return nil, ErrDenied
	}
	return &Lease{b: b, ctx: ctx, stop: done}, nil
}
func (l *Lease) Valid() bool {
	return l != nil && !l.released.Load() && l.ctx.Err() == nil && l.b.live(false)
}
func (l *Lease) Release() {
	if l != nil {
		l.once.Do(func() { l.released.Store(true); l.stop() })
	}
}
