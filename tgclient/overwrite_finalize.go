package tgclient

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/gotd/td/tg"
	"log"
	"os"
	"strconv"
	"strings"
	"telecloud/writers"
	"time"

	"github.com/google/uuid"

	"telecloud/config"
	"telecloud/database"
)

type overwriteCleanup struct {
	jobID string
	scope string
	thumb *string
}
type uploadMetadata struct {
	fileID       int64
	oldID        int
	name         string
	originalName string
	owner        string
	path         string
	size         int64
	parts        []partResult
	storageScope string
	guard        func(*database.WrappedTx) error
}

// Bind pending remote deletion to the authorized account and configured storage
// peer. An unverified account deliberately yields no scope (retain the job).
func currentOverwriteScope(cfg *config.Config) string {
	if cfg == nil || !IsAuthorized() || !IsRunning() {
		return ""
	}
	identity := mainStorageIdentity.Load()
	if identity == nil || identity.userID <= 0 {
		return ""
	}
	userID := identity.userID
	group := strings.TrimSpace(cfg.LogGroupID)
	if group == "" {
		return ""
	}
	if group == "self" {
		group = "me"
	}
	hash := sha256.Sum256([]byte(strconv.FormatInt(userID, 10) + "|" + group))
	return hex.EncodeToString(hash[:])
}

func checkedRowCount(result interface{ RowsAffected() (int64, error) }, err error) error {
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return fmt.Errorf("unexpected affected rows: %d", n)
	}
	return nil
}

// Commit the new metadata, replace the expected old file, and enqueue any old
// unreferenced messages in ONE transaction. No Telegram calls are made here.
// The old row remains readable under its original name until commit succeeds.
func finalizeUploadMetadata(ctx context.Context, m uploadMetadata) (overwriteCleanup, error) {
	var result overwriteCleanup
	if len(m.parts) == 0 || m.parts[0].msgID <= 0 || m.fileID <= 0 || m.size < 0 {
		return result, errors.New("invalid_upload_metadata")
	}
	var partTotal int64
	for _, p := range m.parts {
		if p.msgID <= 0 || p.partSize < 0 || p.partSize > m.size-partTotal {
			return result, errors.New("invalid_upload_part_geometry")
		}
		partTotal += p.partSize
	}
	if partTotal != m.size {
		return result, errors.New("upload_part_size_mismatch")
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	unlock := database.AcquireFileInsertLock(m.owner, m.path)
	defer unlock()
	tx, err := database.DB.Beginx()
	if err != nil {
		return result, fmt.Errorf("begin metadata transaction: %w", err)
	}
	defer tx.Rollback()
	if m.guard != nil {
		if err := m.guard(tx); err != nil {
			return overwriteCleanup{}, err
		}
	}
	// Validate ownership and that this is still the provisional upload record.
	var pending int64
	if err = tx.Get(&pending, "SELECT COUNT(*) FROM files WHERE id=? AND path=? AND owner=? AND filename=? AND is_folder=0 AND deleted_at IS NULL AND COALESCE(message_id,0)=0", m.fileID, m.path, m.owner, m.name); err != nil || pending != 1 {
		if err == nil {
			err = errors.New("provisional_record_missing_or_changed")
		}
		return overwriteCleanup{}, err
	}
	if len(m.parts) > 1 {
		for i, p := range m.parts {
			if p.msgID <= 0 || p.partSize < 0 {
				return overwriteCleanup{}, errors.New("invalid_multipart_metadata")
			}
			if _, err = tx.Exec("INSERT INTO file_parts (file_id,message_id,part_index,size) VALUES (?,?,?,?)", m.fileID, p.msgID, i, p.partSize); err != nil {
				return overwriteCleanup{}, fmt.Errorf("insert part %d: %w", i, err)
			}
		}
	}
	targetName := m.name
	var oldMessages []int
	if m.oldID > 0 {
		if int64(m.oldID) == m.fileID {
			return overwriteCleanup{}, errors.New("overwrite_self")
		}
		// Revalidate the exact expected row. If another operation changed it during
		// the upload, fail closed instead of deleting a different file.
		var thumb struct {
			Thumb *string `db:"thumb_path"`
		}
		if err = tx.Get(&thumb, "SELECT thumb_path FROM files WHERE id=? AND owner=? AND path=? AND filename=? AND is_folder=0 AND deleted_at IS NULL AND COALESCE(message_id,0)>0", m.oldID, m.owner, m.path, m.originalName); err != nil {
			return overwriteCleanup{}, fmt.Errorf("overwrite target missing or changed: %w", err)
		}
		result.thumb = thumb.Thumb
		if err = tx.Select(&oldMessages, "SELECT DISTINCT message_id FROM (SELECT message_id FROM files WHERE id=? AND message_id>0 UNION SELECT message_id FROM file_parts WHERE file_id=? AND message_id>0) AS old_messages", m.oldID, m.oldID); err != nil {
			return overwriteCleanup{}, fmt.Errorf("collect original references: %w", err)
		}
		if _, err = tx.Exec("DELETE FROM file_parts WHERE file_id=?", m.oldID); err != nil {
			return overwriteCleanup{}, fmt.Errorf("delete original parts: %w", err)
		}
		if err = checkedRowCount(tx.Exec("DELETE FROM files WHERE id=? AND owner=? AND path=? AND filename=? AND is_folder=0 AND deleted_at IS NULL", m.oldID, m.owner, m.path, m.originalName)); err != nil {
			return overwriteCleanup{}, fmt.Errorf("delete original metadata: %w", err)
		}
		targetName = m.originalName
	}
	if err = checkedRowCount(tx.Exec("UPDATE files SET message_id=?,size=?,filename=? WHERE id=? AND owner=? AND path=? AND COALESCE(message_id,0)=0", m.parts[0].msgID, m.size, targetName, m.fileID, m.owner, m.path)); err != nil {
		return overwriteCleanup{}, fmt.Errorf("complete replacement metadata: %w", err)
	}
	// Only queue truly unreferenced message IDs, including reference checks
	// against copies, deleted files, and parts of the NEW replacement.
	result.jobID, err = queueOrphanedMessages(tx, m.storageScope, oldMessages)
	if err != nil {
		return overwriteCleanup{}, err
	}
	result.scope = m.storageScope
	action := database.DriveUpload
	if m.guard != nil {
		action = database.DriveFileReceived
	}
	if err = database.RecordDriveActivity(tx, m.owner, action, m.fileID, targetName, m.path, m.size); err != nil {
		return overwriteCleanup{}, fmt.Errorf("record upload activity: %w", err)
	}

	if err = ctx.Err(); err != nil {
		return overwriteCleanup{}, err
	}
	if err = tx.Commit(); err != nil {
		return overwriteCleanup{}, fmt.Errorf("commit upload metadata: %w", err)
	}
	return result, nil
}

// queueOrphanedMessages must execute inside the metadata transaction.
func queueOrphanedMessages(tx *database.WrappedTx, scope string, candidates []int) (string, error) {
	jobID := ""
	seen := map[int]bool{}
	for _, id := range candidates {
		if id <= 0 || seen[id] {
			continue
		}
		seen[id] = true
		var refs int
		if err := tx.Get(&refs, "SELECT (SELECT COUNT(*) FROM files WHERE message_id=?) + (SELECT COUNT(*) FROM file_parts WHERE message_id=?)", id, id); err != nil {
			return "", fmt.Errorf("check remote references: %w", err)
		}
		if refs > 0 {
			continue
		}
		if jobID == "" {
			jobID = uuid.NewString()
		}
		if _, err := tx.Exec("INSERT INTO upload_cleanup_queue (job_id,storage_scope,message_id) VALUES (?,?,?)", jobID, scope, id); err != nil {
			return "", fmt.Errorf("persist remote cleanup: %w", err)
		}
	}
	return jobID, nil
}

// Compensation on upload failure must first prove that the row is still
// provisional. A commit error can be ambiguous (the DB may have actually
// committed before the connection dropped). Never delete newly uploaded
// messages if that metadata is published or cannot be positively inspected.
func discardProvisionalMetadata(scope string, fileID int64, owner, path string, uploadedIDs []int) (overwriteCleanup, error) {
	if fileID <= 0 {
		return overwriteCleanup{}, nil
	}
	unlock := database.AcquireFileInsertLock(owner, path)
	defer unlock()
	tx, err := database.DB.Beginx()
	if err != nil {
		return overwriteCleanup{}, err
	}
	defer tx.Rollback()
	var n int
	if err = tx.Get(&n, "SELECT COUNT(*) FROM files WHERE id=? AND owner=? AND path=? AND COALESCE(message_id,0)=0", fileID, owner, path); err != nil {
		return overwriteCleanup{}, err
	}
	if n != 1 {
		return overwriteCleanup{}, errors.New("provisional_state_not_confirmed_retaining_uploaded_messages")
	}
	if _, err = tx.Exec("DELETE FROM file_parts WHERE file_id=?", fileID); err != nil {
		return overwriteCleanup{}, err
	}
	if err = checkedRowCount(tx.Exec("DELETE FROM files WHERE id=? AND owner=? AND path=? AND COALESCE(message_id,0)=0", fileID, owner, path)); err != nil {
		return overwriteCleanup{}, err
	}
	jobID, err := queueOrphanedMessages(tx, scope, uploadedIDs)
	if err != nil {
		return overwriteCleanup{}, err
	}
	if err = tx.Commit(); err != nil {
		return overwriteCleanup{}, err
	}
	return overwriteCleanup{jobID: jobID, scope: scope}, nil
}
func discardProvisionalUpload(cfg *config.Config, scope string, fileID int64, owner, path string, uploadedIDs []int) error {
	job, err := discardProvisionalMetadata(scope, fileID, owner, path, uploadedIDs)
	if err != nil {
		return err
	}
	startCommittedCleanup(cfg, job)
	return nil
}

// Run only a committed outbox job. Remote failure leaves rows intact and
// retryable; no caller is allowed to rollback a successful file replacement.
// Recheck references before deletion in case a copy appeared after commit.
func processOverwriteCleanup(ctx context.Context, job overwriteCleanup, scope string, deleteRemote func(context.Context, []int) error) error {
	if job.jobID == "" {
		return nil
	}
	if scope == "" || job.scope == "" || scope != job.scope {
		return errors.New("storage_scope_unverified_or_changed")
	}
	var ids []int
	if err := database.DB.Select(&ids, "SELECT message_id FROM upload_cleanup_queue WHERE job_id=? AND storage_scope=?", job.jobID, scope); err != nil {
		return err
	}
	var pending []int
	for _, id := range ids {
		var refs int
		if err := database.DB.Get(&refs, "SELECT (SELECT COUNT(*) FROM files WHERE message_id=?) + (SELECT COUNT(*) FROM file_parts WHERE message_id=?)", id, id); err != nil {
			return err
		}
		if refs > 0 {
			// The message is live again. Retain it and remove the unsafe cleanup ticket.
			if _, err := database.DB.Exec("DELETE FROM upload_cleanup_queue WHERE job_id=? AND storage_scope=? AND message_id=?", job.jobID, scope, id); err != nil {
				return err
			}
			continue
		}
		pending = append(pending, id)
	}
	if len(pending) == 0 {
		return nil
	}
	if err := deleteRemote(ctx, pending); err != nil {
		return err
	}
	// Remote deletion was confirmed. If this write fails the durable job stays
	// for a guarded retry; Telegram deletions may be idempotent, but not assumed.
	_, err := database.DB.Exec("DELETE FROM upload_cleanup_queue WHERE job_id=? AND storage_scope=?", job.jobID, scope)
	return err
}

// Capture the exact verified client(s) and storage peer under the configuration
// lock, then release it before any network call. If reconfiguration happens
// after capture, the old clients may fail; the job remains pending rather than
// accidentally using a newly configured account.
func deleteScopedCleanup(ctx context.Context, snapshot *config.Config, scope string, ids []int) error {
	tgMu.Lock()
	BotPoolMu.RLock()
	identity := mainStorageIdentity.Load()
	if scope == "" || identity == nil || identity.client == nil || Client != identity.client || currentOverwriteScope(snapshot) != scope || currentOverwriteScope(AppConfig) != scope {
		BotPoolMu.RUnlock()
		tgMu.Unlock()
		return errors.New("storage_scope_changed")
	}
	clients := []*tg.Client{identity.client.API()}
	for _, bot := range BotPool {
		if bot.Client != nil && !bot.Deleted {
			clients = append(clients, bot.Client.API())
		}
	}
	BotPoolMu.RUnlock()
	tgMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	var lastErr error
	for _, api := range clients {
		if err := deleteMessagesWithClient(ctx, api, snapshot.LogGroupID, ids); err == nil {
			return nil
		} else {
			lastErr = err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	if lastErr != nil {
		return lastErr
	}
	return errors.New("no_verified_telegram_client")
}

func startCommittedCleanup(cfg *config.Config, job overwriteCleanup) {
	// Thumbnail cleanup must also be strictly post-commit and fail closed on a
	// reference check error. It is safe to leave an unused small local file.
	if job.thumb != nil {
		var refs int
		if err := database.DB.Get(&refs, "SELECT COUNT(*) FROM files WHERE thumb_path=?", *job.thumb); err == nil && refs == 0 {
			_ = os.Remove(*job.thumb)
		}
	}
	if job.jobID == "" {
		return
	}
	// Retain durable pending jobs on failure. Do not automatically replay old
	// jobs across app restarts until storage identity is affirmatively verified.
	if cfg == nil {
		return
	}
	// The durable cleanup record already exists. If fenced, defer its cleanup
	// for explicit reconciliation, never spawn a late untracked writer.
	finish, ok := writers.Acquire(writers.Maintenance)
	if !ok {
		return
	}
	snapshot := *cfg
	go func() {
		defer finish()
		scope := currentOverwriteScope(&snapshot)
		if err := processOverwriteCleanup(context.Background(), job, scope, func(ctx context.Context, ids []int) error {
			return deleteScopedCleanup(ctx, &snapshot, scope, ids)
		}); err != nil {
			log.Printf("[OverwriteCleanup] committed file is safe; cleanup job %s retained: %v", job.jobID, err)
		}
	}()
}
