package api

import (
	"context"
	"github.com/gin-gonic/gin"
	"os"
	"sync"
	"telecloud/backupv2"
	"telecloud/config"
)

// RuntimeRef creates no catalog on staged or ordinary startup. Only an authenticated,
// correctly routed admin request can initialize it after upstream stageguard promotion.
type SecureBackupRuntimeRef struct {
	deployment *VerifiedBackupDeployment
	mu         sync.Mutex
	ctx        context.Context
	cfg        *config.Config
	closed     bool
	service    *SecureBackupService
	create     func(context.Context, *config.Config) (*SecureBackupService, error)
}

func NewSecureBackupRuntimeRef(ctx context.Context, cfg *config.Config) *SecureBackupRuntimeRef {
	return &SecureBackupRuntimeRef{ctx: ctx, cfg: cfg, create: NewSecureBackupRuntime}
}
func (ref *SecureBackupRuntimeRef) get() *SecureBackupService {
	if ref == nil {
		return nil
	}
	ref.mu.Lock()
	defer ref.mu.Unlock()
	if ref.closed || ref.ctx == nil || ref.ctx.Err() != nil {
		return nil
	}
	if ref.service != nil {
		return ref.service
	}
	if ref.create == nil {
		return nil
	}
	s, e := ref.create(ref.ctx, ref.cfg)
	if e != nil {
		return nil
	}
	ref.service = s
	return s
}
func (ref *SecureBackupRuntimeRef) Close() error {
	if ref == nil {
		return nil
	}
	ref.mu.Lock()
	defer ref.mu.Unlock()
	ref.closed = true
	if ref.service != nil {
		e := ref.service.Close()
		ref.service = nil
		return e
	}
	return nil
}
func registerBackupRuntimeRoutes(g *gin.RouterGroup, ref *SecureBackupRuntimeRef) {
	registerBackupProvider(g, ref.get, actualBackupAdmin, func(c *gin.Context) bool {
		if ref == nil || os.Getenv("DRIVECLOUD_BACKUP_V2_ENROLLMENT") != "1" {
			return true
		} // provider returns nil/503
		origin := os.Getenv("DRIVECLOUD_BACKUP_V2_ORIGIN")
		if !validBackupOrigin(origin) {
			return false
		}
		x := SecureBackupService{opt: SecureBackupOptions{SiteOrigin: origin, TrustedLoopbackTLSProxy: os.Getenv("DRIVECLOUD_BACKUP_V2_LOOPBACK_TLS_PROXY") == "1"}}
		return x.secureRequest(c)
	})
}

// For an independently verified host bootstrap only. Normal startup passes nil.
// This method never accepts caller-supplied paths, policies or scope IDs over HTTP.
func NewSecureBackupRuntimeRefWithDeployment(ctx context.Context, cfg *config.Config, d VerifiedBackupDeployment) *SecureBackupRuntimeRef {
	r := NewSecureBackupRuntimeRef(ctx, cfg)
	r.deployment = &d
	r.create = func(c context.Context, x *config.Config) (*SecureBackupService, error) {
		return NewSecureBackupRuntimeWithDeployment(c, x, &d)
	}
	return r
}

// AfterPromotion must be invoked by the verified host on each admitted boot. The lease covers even lazy control DB creation; no external transfer is started here.
func (ref *SecureBackupRuntimeRef) AfterPromotion() error {
	if ref == nil || ref.deployment == nil {
		return nil
	}
	d := ref.deployment
	if d.Acquire == nil || d.Admitted == nil || !d.Admitted() {
		return backupv2.ErrBusy
	}
	l, e := d.Acquire(ref.ctx, "control-activation")
	if l != nil {
		defer l.Release()
	}
	if e != nil || l == nil || !l.Valid() || !d.Admitted() {
		return backupv2.ErrBusy
	}
	s := ref.get()
	if s == nil || !l.Valid() || !d.Admitted() {
		return backupv2.ErrBusy
	}
	return s.StartAfterPromotion()
}
