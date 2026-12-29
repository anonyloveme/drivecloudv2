package api

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"telecloud/backupv2"
	"telecloud/hostbackup"
	"telecloud/writers"
)

// ArmBackupHostAfterPromotion is NOT an HTTP method. Only the in-process
// root-controlled lifecycle may call this after actual successful promotion.
// Never supply this from URL/config overrides or a browser action. Host issues
// the reviewed policy after the single-session capped synthetic acceptance.
func (r *SecureBackupRuntimeRef) ArmBackupHostAfterPromotion() error {
	if r == nil || r.cfg == nil || os.Getenv("DRIVECLOUD_BACKUP_V2_ENROLLMENT") != "1" {
		return hostbackup.ErrDenied
	}
	path, e := filepath.Abs(r.cfg.DatabasePath)
	if e != nil {
		return hostbackup.ErrDenied
	}
	b, e := hostbackup.Open(path)
	if e != nil {
		return e
	}
	p := b.Policy()
	lim := backupv2.DefaultLimits()
	lim.DatabaseBytes = p.DBMax
	lim.ChunkBytes = p.Chunk
	d := &VerifiedBackupDeployment{AcceptanceSHA256: p.ReportSHA, ArtifactSHA256: p.ArtifactSHA, StageParent: p.StagePath, AccountID: p.Account, PeerKind: p.PeerKind, PeerID: p.Peer, Limits: lim, Admitted: func() bool { return b.Admitted(writers.Admitted) }, Acquire: func(c context.Context, _ string) (BackupResourceLease, error) {
		l, e := b.Acquire(c, func() (func(), bool) { return writers.Acquire(writers.Backup) })
		if e != nil {
			return nil, e
		}
		return l, nil
	}}
	if p.Carry != (hostbackup.CarriedAuthority{}) {
		d.qualifiedOriginalArtifact = p.Carry.OriginalArtifact
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.ctx == nil || r.ctx.Err() != nil || r.service != nil || r.deployment != nil {
		return errors.New("backup binding requires clean uninitialized service or operator recovery")
	}
	l, e := d.Acquire(r.ctx, "control-activation")
	if e != nil || l == nil {
		return hostbackup.ErrDenied
	}
	defer l.Release()
	if !l.Valid() || !d.Admitted() {
		return hostbackup.ErrDenied
	}
	s, e := NewSecureBackupRuntimeWithDeployment(r.ctx, r.cfg, d)
	if e != nil || s == nil {
		return hostbackup.ErrDenied
	}
	if !l.Valid() || !d.Admitted() {
		s.Close()
		return hostbackup.ErrDenied
	}
	if e = s.StartAfterPromotion(); e != nil {
		s.Close()
		return e
	}
	// Publish only after verification, construction, full-job lease and timer
	// registration all succeeded. Existing ordinary services are never replaced.
	r.deployment = d
	r.service = s
	return nil
}
