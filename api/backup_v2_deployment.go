package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"telecloud/backupv2"
)

// A host controller must provide both a real bounded private staging volume
// and an exclusion lease on all competing admissions (including updater).
// Valid remains true during ordinary admission closure/drain, but must fail on actual
// loss of scoped authority, generation or quota. Release is idempotent/nonblocking.
// Acquire is nonblocking; there is no HTTP request or environment variable that grants this.
type BackupResourceLease interface {
	Valid() bool
	Release()
}
type VerifiedBackupDeployment struct {
	// SHA-256 of a separately reviewed synthetic real-store backup/readback/restore report
	// and exact tested app artifact. The host validates their contents before binding.
	AcceptanceSHA256, ArtifactSHA256 string
	qualifiedOriginalArtifact        string // set only after reading underlying host-bound carry policy
	StageParent                      string
	Limits                           backupv2.Limits
	AccountID, PeerID                int64
	PeerKind                         string
	// Admitted checks the exact scoped running session/generation and volume quota;
	// never use a hard-coded true callback for a deployment.
	Admitted func() bool
	Acquire  func(context.Context, string) (BackupResourceLease, error)
}

func validProof(s string) bool {
	v, e := hex.DecodeString(s)
	if e != nil || len(v) != 32 {
		return false
	}
	for _, b := range v {
		if b != 0 {
			return true
		}
	}
	return false
}
func applyVerifiedBackupDeployment(o *SecureBackupOptions, d *VerifiedBackupDeployment) error {
	if d == nil {
		return nil
	}
	if o == nil || o.Storage == nil || !validProof(d.AcceptanceSHA256) || !validProof(d.ArtifactSHA256) || d.StageParent == "" || !d.Limits.Valid() || d.AccountID <= 0 || d.PeerID <= 0 || (d.PeerKind != "chat" && d.PeerKind != "channel") || d.Acquire == nil || d.Admitted == nil {
		return backupv2.ErrInvalid
	}
	// Copy the scope and function values. No dynamic destination from client requests.
	expectAccount, expectPeer, kind := d.AccountID, d.PeerID, d.PeerKind
	original := o.Storage
	o.Storage = func(ctx context.Context, owner string) (backupv2.Store, error) {
		st, e := original(ctx, owner)
		if e != nil || st == nil {
			return nil, backupv2.ErrScope
		}
		scope, e := st.CurrentScope(ctx)
		if e != nil || scope.OwnerID != owner || scope.AccountID != expectAccount || scope.PeerKind != kind || scope.PeerID != expectPeer {
			return nil, backupv2.ErrScope
		}
		return &pinnedBackupStore{Store: st, expected: scope}, nil
	}
	seed := d.ArtifactSHA256
	if d.qualifiedOriginalArtifact != "" {
		if !validProof(d.qualifiedOriginalArtifact) {
			return backupv2.ErrInvalid
		}
		seed = d.qualifiedOriginalArtifact
	}
	digest := sha256.Sum256([]byte("drivecloud-backup-acceptance-v1:" + strings.ToLower(d.AcceptanceSHA256) + ":" + strings.ToLower(seed)))
	o.DeploymentProof = hex.EncodeToString(digest[:])
	o.ExpectedScope = backupv2.Scope{AccountID: expectAccount, PeerKind: kind, PeerID: expectPeer}
	o.Admitted = d.Admitted
	o.AcquireLease = d.Acquire
	o.StageParent = d.StageParent
	o.Limits = d.Limits
	o.TransfersApproved = true
	return nil
}

type leasedBackupStore struct {
	backupv2.Store
	guard func() bool
}

func (l *leasedBackupStore) CurrentScope(c context.Context) (backupv2.Scope, error) {
	if !l.guard() {
		return backupv2.Scope{}, backupv2.ErrBusy
	}
	return l.Store.CurrentScope(c)
}
func (l *leasedBackupStore) Put(c context.Context, s backupv2.Scope, n string, b []byte) (backupv2.Ref, error) {
	if !l.guard() {
		return backupv2.Ref{}, backupv2.ErrNotWritten
	}
	return l.Store.Put(c, s, n, b)
}
func (l *leasedBackupStore) Get(c context.Context, s backupv2.Scope, r backupv2.Ref, n string, z int) ([]byte, error) {
	if !l.guard() {
		return nil, backupv2.ErrBusy
	}
	b, e := l.Store.Get(c, s, r, n, z)
	if !l.guard() {
		clear(b)
		return nil, backupv2.ErrBusy
	}
	return b, e
}
func (l *leasedBackupStore) FindExact(c context.Context, s backupv2.Scope, n string, z int, hash string, ts int64, r backupv2.Ref) (backupv2.Ref, error) {
	f, ok := l.Store.(backupv2.Finder)
	if !ok || !l.guard() {
		return backupv2.Ref{}, backupv2.ErrBusy
	}
	res, e := f.FindExact(c, s, n, z, hash, ts, r)
	if !l.guard() {
		return backupv2.Ref{}, backupv2.ErrBusy
	}
	return res, e
}

type pinnedBackupStore struct {
	backupv2.Store
	expected backupv2.Scope
}

func (p *pinnedBackupStore) CurrentScope(c context.Context) (backupv2.Scope, error) {
	s, e := p.Store.CurrentScope(c)
	if e != nil || s != p.expected {
		return backupv2.Scope{}, backupv2.ErrScope
	}
	return s, nil
}
func (p *pinnedBackupStore) Put(c context.Context, s backupv2.Scope, n string, b []byte) (backupv2.Ref, error) {
	if s != p.expected {
		return backupv2.Ref{}, backupv2.ErrNotWritten
	}
	if _, e := p.CurrentScope(c); e != nil {
		return backupv2.Ref{}, backupv2.ErrNotWritten
	}
	r, e := p.Store.Put(c, s, n, b)
	if e != nil {
		if r.MessageID > 0 || r.DocumentID > 0 {
			return r, backupv2.ErrUncertainCommit
		}
		return r, e
	}
	if _, e = p.CurrentScope(c); e != nil {
		return r, backupv2.ErrUncertainCommit
	}
	return r, nil
}
func (p *pinnedBackupStore) Get(c context.Context, s backupv2.Scope, r backupv2.Ref, n string, z int) ([]byte, error) {
	if s != p.expected {
		return nil, backupv2.ErrScope
	}
	if _, e := p.CurrentScope(c); e != nil {
		return nil, e
	}
	b, e := p.Store.Get(c, s, r, n, z)
	if e != nil {
		return nil, e
	}
	if _, e := p.CurrentScope(c); e != nil {
		clear(b)
		return nil, e
	}
	return b, nil
}
func (p *pinnedBackupStore) FindExact(c context.Context, s backupv2.Scope, n string, z int, hash string, ts int64, r backupv2.Ref) (backupv2.Ref, error) {
	f, ok := p.Store.(backupv2.Finder)
	if !ok || s != p.expected {
		return backupv2.Ref{}, backupv2.ErrScope
	}
	if _, e := p.CurrentScope(c); e != nil {
		return backupv2.Ref{}, e
	}
	out, e := f.FindExact(c, s, n, z, hash, ts, r)
	if e != nil {
		return backupv2.Ref{}, e
	}
	if _, e = p.CurrentScope(c); e != nil {
		return backupv2.Ref{}, e
	}
	return out, nil
}
