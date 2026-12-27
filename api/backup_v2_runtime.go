package api

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"telecloud/backupv2"
	"telecloud/config"
	"telecloud/database"
	"telecloud/tgclient"
	"telecloud/utils"
)

// NewSecureBackupRuntime is deliberately enrollment-only until a separately
// approved encrypted synthetic Telegram readback/restore plus hard quota and
// activity admission are proven. No env flag can enable real DB transfers.
// No opt-in => zero filesystem/database/key/network effects.
func NewSecureBackupRuntime(ctx context.Context, cfg *config.Config) (*SecureBackupService, error) {
	return NewSecureBackupRuntimeWithDeployment(ctx, cfg, nil)
}

// Only independently verified host bindings may authorize remote operations.
func NewSecureBackupRuntimeWithDeployment(ctx context.Context, cfg *config.Config, deployment *VerifiedBackupDeployment) (*SecureBackupService, error) {
	if os.Getenv("DRIVECLOUD_BACKUP_V2_ENROLLMENT") != "1" {
		return nil, nil
	}
	if cfg == nil || !database.IsSQLite() || database.RODB == nil || cfg.DatabasePath == "" || cfg.TempDir == "" {
		return nil, backupv2.ErrInvalid
	}
	origin := os.Getenv("DRIVECLOUD_BACKUP_V2_ORIGIN")
	if !validBackupOrigin(origin) {
		return nil, backupv2.ErrInvalid
	}
	dbPath, e := filepath.Abs(cfg.DatabasePath)
	if e != nil {
		return nil, backupv2.ErrInvalid
	}
	// Exact configured local DB parent, separate control directory. This file
	// and wrapping key are not part of the source SQLite snapshot.
	wrap, e := utils.DeriveSubKey("telecloud/backup-control-local-wrap/v2")
	if e != nil {
		return nil, backupv2.ErrKey
	}
	defer clear(wrap)
	control, e := backupv2.OpenControl(filepath.Dir(dbPath), wrap)
	if e != nil {
		return nil, e
	}
	opt := SecureBackupOptions{
		Control: control, StageParent: cfg.TempDir,
		Source: func() *sql.DB {
			if database.RODB == nil {
				return nil
			}
			return database.RODB.DB.DB
		},
		// LoadMasterKey returns cached global key bytes. Clone before any caller
		// clears its private temporary copy.
		MasterKey: func() ([]byte, error) {
			b, e := utils.LoadMasterKey()
			if e != nil {
				return nil, e
			}
			return bytes.Clone(b), nil
		},
		Storage: func(ctx context.Context, owner string) (backupv2.Store, error) {
			return tgclient.NewBackupTelegramStore(ctx, cfg, owner)
		},
		Admitted: func() bool { return false }, Limits: backupv2.DefaultLimits(), TransfersApproved: false,
		SiteOrigin: origin, TrustedLoopbackTLSProxy: os.Getenv("DRIVECLOUD_BACKUP_V2_LOOPBACK_TLS_PROXY") == "1",
	}
	if e = applyVerifiedBackupDeployment(&opt, deployment); e != nil {
		_ = control.Close()
		return nil, e
	}
	svc, e := NewSecureBackupService(ctx, opt)
	if e != nil {
		_ = control.Close()
		return nil, e
	}
	return svc, nil
}
