package migration

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

const quarantineDDL = `CREATE TABLE IF NOT EXISTS drive_migration_quarantine (
 kind TEXT NOT NULL CHECK(kind IN ('upload_task','missing_message_ref')),
 object_id TEXT NOT NULL, reason_code TEXT NOT NULL,
 recorded_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
 PRIMARY KEY(kind,object_id)
)`

// These are data-protection guards, not cleanup scripts. Never execute a
// Telegram delete or reassign message IDs. The legacy anomaly record stays raw.
var quarantineTriggers = []string{
	`CREATE TRIGGER IF NOT EXISTS drive_mq_task_insert BEFORE INSERT ON upload_tasks
 WHEN EXISTS(SELECT 1 FROM drive_migration_quarantine WHERE kind='upload_task' AND object_id=NEW.id)
 BEGIN SELECT RAISE(ABORT,'legacy migration quarantine'); END`,
	`CREATE TRIGGER IF NOT EXISTS drive_mq_task_update BEFORE UPDATE ON upload_tasks
 WHEN EXISTS(SELECT 1 FROM drive_migration_quarantine WHERE kind='upload_task' AND object_id IN (OLD.id,NEW.id))
 BEGIN SELECT RAISE(ABORT,'legacy migration quarantine'); END`,
	`CREATE TRIGGER IF NOT EXISTS drive_mq_task_delete BEFORE DELETE ON upload_tasks
 WHEN EXISTS(SELECT 1 FROM drive_migration_quarantine WHERE kind='upload_task' AND object_id=OLD.id)
 BEGIN SELECT RAISE(ABORT,'legacy migration quarantine'); END`,
	`CREATE TRIGGER IF NOT EXISTS drive_mq_chunk_insert BEFORE INSERT ON upload_chunks
 WHEN EXISTS(SELECT 1 FROM drive_migration_quarantine WHERE kind='upload_task' AND object_id=NEW.task_id)
 BEGIN SELECT RAISE(ABORT,'legacy migration quarantine'); END`,
	`CREATE TRIGGER IF NOT EXISTS drive_mq_chunk_update BEFORE UPDATE ON upload_chunks
 WHEN EXISTS(SELECT 1 FROM drive_migration_quarantine WHERE kind='upload_task' AND object_id IN (OLD.task_id,NEW.task_id))
 BEGIN SELECT RAISE(ABORT,'legacy migration quarantine'); END`,
	`CREATE TRIGGER IF NOT EXISTS drive_mq_chunk_delete BEFORE DELETE ON upload_chunks
 WHEN EXISTS(SELECT 1 FROM drive_migration_quarantine WHERE kind='upload_task' AND object_id=OLD.task_id)
 BEGIN SELECT RAISE(ABORT,'legacy migration quarantine'); END`,
	`CREATE TRIGGER IF NOT EXISTS drive_mq_file_update BEFORE UPDATE ON files
 WHEN EXISTS(SELECT 1 FROM drive_migration_quarantine WHERE kind='missing_message_ref' AND object_id=CAST(OLD.id AS TEXT))
 BEGIN SELECT RAISE(ABORT,'legacy migration quarantine'); END`,
	`CREATE TRIGGER IF NOT EXISTS drive_mq_file_delete BEFORE DELETE ON files
 WHEN EXISTS(SELECT 1 FROM drive_migration_quarantine WHERE kind='missing_message_ref' AND object_id=CAST(OLD.id AS TEXT))
 BEGIN SELECT RAISE(ABORT,'legacy migration quarantine'); END`,
}

func normalizedSQL(s string) string {
	return strings.Join(strings.Fields(strings.ToLower(strings.Replace(s, "IF NOT EXISTS ", "", 1))), " ")
}
func verifyQuarantine(ctx context.Context, q queryer) error {
	for _, stmt := range quarantineTriggers {
		parts := strings.Fields(stmt)
		if len(parts) < 6 {
			return errors.New("quarantine_schema_failed")
		}
		name := parts[5]
		var actual string
		if q.QueryRowContext(ctx, "SELECT sql FROM sqlite_master WHERE type='trigger' AND name=?", name).Scan(&actual) != nil || normalizedSQL(actual) != normalizedSQL(stmt) {
			return errors.New("quarantine_trigger_missing_or_changed")
		}
	}
	return nil
}
func addQuarantine(ctx context.Context, tx *sql.Tx, legacy bool) error {
	if _, e := tx.ExecContext(ctx, quarantineDDL); e != nil {
		return errors.New("quarantine_schema_failed")
	}
	if legacy {
		// Admission is explicit clone-only. All receipt-bearing IDs are reserved,
		// including any receipt-only IDs. Opaque historical file records stay unchanged.
		for _, stmt := range []string{
			"INSERT OR IGNORE INTO drive_migration_quarantine(kind,object_id,reason_code) SELECT 'upload_task',id,'legacy_interrupted_upload' FROM upload_tasks",
			"INSERT OR IGNORE INTO drive_migration_quarantine(kind,object_id,reason_code) SELECT 'upload_task',task_id,'legacy_receipt' FROM upload_chunks",
			"INSERT OR IGNORE INTO drive_migration_quarantine(kind,object_id,reason_code) SELECT 'missing_message_ref',CAST(id AS TEXT),'preexisting_reference_unresolved' FROM files WHERE is_folder=0 AND (message_id IS NULL OR message_id<=0)",
		} {
			if _, e := tx.ExecContext(ctx, stmt); e != nil {
				return errors.New("quarantine_record_failed")
			}
		}
	}
	for _, s := range quarantineTriggers {
		if _, e := tx.ExecContext(ctx, s); e != nil {
			return errors.New("quarantine_trigger_failed")
		}
	}
	return verifyQuarantine(ctx, tx)
}
