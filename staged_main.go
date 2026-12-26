package main

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"

	"golang.org/x/crypto/bcrypt"
	"telecloud/config"
	"telecloud/database"
	"telecloud/migration"
	"telecloud/stageguard"
	"telecloud/tgclient"
)

// Staged mode expects an independently verified separate mounted V2 clone.
// Inside the container the audited /app/data path is fixed; supervisor must
// verify the corresponding host mount is the separate clone, never V1.
func validateStagedConfig(cfg *config.Config) error {
	if cfg == nil || (cfg.DatabaseDriver != "" && cfg.DatabaseDriver != "sqlite") || cfg.DatabasePath != "/app/data/database.db" || cfg.Port != "8091" {
		return errors.New("stage_requires_verified_sqlite_clone_path")
	}
	if cfg.TempDir != "/app/data/temp" || cfg.ThumbsDir != "/app/data/thumbs" {
		return errors.New("stage_requires_contained_data_paths")
	}
	p := cfg.DatabasePath
	st, e := os.Lstat(p)
	if e != nil || !st.Mode().IsRegular() || st.Size() < 1 || st.Mode()&os.ModeSymlink != 0 {
		return errors.New("stage_existing_clone_required")
	}
	resolved, e := filepath.EvalSymlinks(p)
	if e != nil || resolved != p {
		return errors.New("stage_existing_clone_required")
	}
	return nil
}
func stagedAssetsReady(dist fs.FS) bool {
	b, e := fs.ReadFile(dist, "index.html")
	if e != nil || len(b) == 0 || !strings.Contains(string(b), "/assets/") {
		return false
	}
	files, e := fs.ReadDir(dist, "assets")
	return e == nil && len(files) > 0
}
func makeStagedGate(cfg *config.Config, dist fs.FS, logReady *atomic.Bool, workerParked func() bool, activateWorker func(context.Context) error) (*stageguard.Gate, error) {
	assetOK := stagedAssetsReady(dist)
	probe := func(ctx context.Context) stageguard.Evidence {
		e := stageguard.Evidence{EmbeddedAssetsVerified: assetOK, CleanupHeld: true, BackupHeld: true, RemoteWorkerParked: workerParked != nil && workerParked()}
		if database.RODB == nil || !database.IsSQLite() || ctx.Err() != nil {
			return e
		}
		var admin, hash string
		if database.RODB.GetContext(ctx, &admin, "SELECT value FROM settings WHERE key='admin_username'") == nil && admin != "" {
			e.AdminConfigured = true
		}
		if database.RODB.GetContext(ctx, &hash, "SELECT value FROM settings WHERE key='admin_password_hash'") == nil {
			cost, err := bcrypt.Cost([]byte(hash))
			e.AdminHashValid = err == nil && cost >= bcrypt.MinCost && cost <= 14
		}
		// Hash/name never returned. Existing bcrypt verifier configuration is
		// demonstrated, not a real password/login test. Root must verify access
		// independently before public route admission.
		var name, checksum string
		var ledgerN int
		e.SchemaVerified = database.RODB.GetContext(ctx, &ledgerN, "SELECT COUNT(*) FROM drive_schema_migrations") == nil && ledgerN == 1 &&
			database.RODB.QueryRowxContext(ctx, "SELECT name,checksum FROM drive_schema_migrations WHERE version=?", migration.Version).Scan(&name, &checksum) == nil && name == migration.Name && checksum == migration.Digest()
		review, err := database.MigrationReviewStatus()
		e.ReceiptQuarantineVerified = err == nil && review.Enabled
		var pending, receipts, cleanup int
		e.NoUnquarantinedTaskRows = database.RODB.GetContext(ctx, &pending, "SELECT COUNT(*) FROM upload_tasks t LEFT JOIN drive_migration_quarantine q ON q.kind='upload_task' AND q.object_id=t.id WHERE q.object_id IS NULL") == nil && pending == 0 &&
			database.RODB.GetContext(ctx, &receipts, "SELECT COUNT(*) FROM upload_chunks c LEFT JOIN drive_migration_quarantine q ON q.kind='upload_task' AND q.object_id=c.task_id WHERE q.object_id IS NULL") == nil && receipts == 0
		e.NoPendingCleanupJobs = database.RODB.GetContext(ctx, &cleanup, "SELECT COUNT(*) FROM upload_cleanup_queue") == nil && cleanup == 0
		tg := tgclient.StagedTelegramReadiness()
		e.MainTelegramAuthorized = tg.Authorized
		e.MainTelegramRunning = tg.Running
		e.MainStorageIdentityVerified = tg.StorageIdentity
		e.LogGroupVerified = logReady.Load() && tg.Running
		e.MainSessionBuffered = tg.MainSessionBuffered
		e.BotPoolParked = tg.BotPoolParked
		return e
	}
	return stageguard.New(stageguard.Identity{Version: version, Commit: commit, MigrationDigest: migration.Digest()}, probe, func(ctx context.Context) error {
		if activateWorker == nil {
			return errors.New("staged_worker_lifecycle_missing")
		}
		if e := tgclient.PromoteStagedClients(ctx, cfg); e != nil {
			return e
		}
		return activateWorker(ctx)
	})
}
