package database

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

const DriveHistoryDays = 90

const (
	DriveUpload        = "upload"
	DriveFileReceived  = "file_received"
	DriveFolderCreated = "folder_created"
	DriveRename        = "rename"
	DriveTrash         = "trash"
	DriveRestore       = "restore"
)

func ValidDriveAction(action string) bool {
	switch action {
	case DriveUpload, DriveFileReceived, DriveFolderCreated, DriveRename, DriveTrash, DriveRestore:
		return true
	default:
		return false
	}
}

// Separate from the security audit log. The only accepted events are successful
// drive mutations, recorded within the mutation transaction, with no tokens,
// IP address, user-agent, Telegram IDs or credential fields.
func initDriveHomeSchema() error {
	if _, err := DB.Exec(`CREATE TABLE IF NOT EXISTS drive_activity (
		account_scope VARCHAR(191) NOT NULL,
		occurred_unix BIGINT NOT NULL,
		event_id VARCHAR(36) NOT NULL,
		action VARCHAR(32) NOT NULL,
		file_id BIGINT NOT NULL DEFAULT 0,
		filename TEXT NOT NULL,
		parent_path TEXT NOT NULL,
		size_bytes BIGINT NOT NULL DEFAULT 0,
		PRIMARY KEY (account_scope, occurred_unix, event_id)
	)`); err != nil {
		return fmt.Errorf("create drive activity: %w", err)
	}
	if _, err := DB.Exec(`CREATE TABLE IF NOT EXISTS drive_storage_history (
		account_scope VARCHAR(191) NOT NULL,
		day_utc VARCHAR(10) NOT NULL,
		observed_unix BIGINT NOT NULL,
		active_bytes BIGINT NOT NULL,
		trashed_bytes BIGINT NOT NULL,
		file_count BIGINT NOT NULL,
		PRIMARY KEY (account_scope, day_utc)
	)`); err != nil {
		return fmt.Errorf("create drive storage history: %w", err)
	}
	return nil
}

// Keep key quoting compatible with the existing multi-driver settings table.
func readDriveAdmin(q Queryer, admin *string) error {
	query := "SELECT value FROM settings WHERE key=?"
	if IsMySQL() {
		query = "SELECT value FROM settings WHERE " + string(rune(96)) + "key" + string(rune(96)) + "=?"
	} else if IsPostgres() {
		query = "SELECT value FROM settings WHERE \"key\"=?"
	}
	return q.Get(admin, query, "admin_username")
}

// Child scope includes the durable numeric account ID; a newly created account
// with the same username cannot inherit its predecessor's activity. The
// administrator's scope is separate and never grants access to child histories.
func DriveAccountScope(q Queryer, owner string) (string, bool, error) {
	if owner == "" {
		return "", false, sql.ErrNoRows
	}
	var admin string
	if err := readDriveAdmin(q, &admin); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", false, err
	}
	if admin != "" && admin == owner {
		hash := sha256.Sum256([]byte(owner))
		return "admin:" + hex.EncodeToString(hash[:]), true, nil
	}
	var childID int64
	if err := q.Get(&childID, "SELECT id FROM child_accounts WHERE username=?", owner); err != nil {
		return "", false, err
	}
	return fmt.Sprintf("child:%d", childID), false, nil
}

// Store only the virtual parent path. A malformed or legacy inconsistent child
// path must never reveal another account's path through a new screen.
func DriveVisiblePath(parent, owner string, admin bool) string {
	if admin {
		return parent
	}
	prefix := "/" + owner
	if parent == prefix {
		return "/"
	}
	if strings.HasPrefix(parent, prefix+"/") {
		return strings.TrimPrefix(parent, prefix)
	}
	return ""
}

func RecordDriveActivity(tx *WrappedTx, owner, action string, fileID int64, filename, parent string, size int64) error {
	if !ValidDriveAction(action) {
		return errors.New("invalid drive activity action")
	}
	scope, admin, err := DriveAccountScope(tx, owner)
	if errors.Is(err, sql.ErrNoRows) {
		// Legacy/import/test jobs with no active account cannot have a visible
		// activity owner. Never attach them to somebody else's account.
		return nil
	}
	if err != nil {
		return err
	}
	_, err = tx.Exec("INSERT INTO drive_activity (account_scope,occurred_unix,event_id,action,file_id,filename,parent_path,size_bytes) VALUES (?,?,?,?,?,?,?,?)", scope, time.Now().Unix(), uuid.NewString(), action, fileID, filename, DriveVisiblePath(parent, owner, admin), size)
	return err
}

type DriveStorage struct {
	ActiveBytes    int64 `db:"active_bytes" json:"active_bytes"`
	TrashedBytes   int64 `db:"trashed_bytes" json:"trashed_bytes"`
	FileCount      int64 `db:"file_count" json:"file_count"`
	FolderCount    int64 `db:"folder_count" json:"folder_count"`
	TrashFileCount int64 `db:"trash_file_count" json:"trash_file_count"`
}

// Counts logical completed metadata, not actual Telegram disk usage, and
// excludes provisional uploads (message_id null/0) and the child's virtual root.
func ReadDriveStorage(q Queryer, owner string, admin bool) (DriveStorage, error) {
	var total DriveStorage
	query := `SELECT
		COALESCE(SUM(CASE WHEN is_folder=? AND deleted_at IS NULL AND COALESCE(message_id,0)>0 THEN size ELSE 0 END),0) AS active_bytes,
		COALESCE(SUM(CASE WHEN is_folder=? AND deleted_at IS NOT NULL AND COALESCE(message_id,0)>0 THEN size ELSE 0 END),0) AS trashed_bytes,
		COALESCE(SUM(CASE WHEN is_folder=? AND deleted_at IS NULL AND COALESCE(message_id,0)>0 THEN 1 ELSE 0 END),0) AS file_count,
		COALESCE(SUM(CASE WHEN is_folder=? AND deleted_at IS NULL THEN 1 ELSE 0 END),0) AS folder_count,
		COALESCE(SUM(CASE WHEN is_folder=? AND deleted_at IS NOT NULL AND COALESCE(message_id,0)>0 THEN 1 ELSE 0 END),0) AS trash_file_count
		FROM files WHERE owner=?`
	args := []interface{}{false, false, false, true, false, owner}
	if !admin {
		query += " AND NOT (is_folder=? AND path='/' AND filename=?)"
		args = append(args, true, owner)
	}
	err := q.Get(&total, query, args...)
	return total, err
}

// Called periodically and on boot, never by a read-only endpoint. Actual
// observations only: one most recent observation per UTC day, no backfilling.
func CaptureDriveStorage(now time.Time) error {
	now = now.UTC()
	var owners []string
	if err := DB.Select(&owners, "SELECT username FROM child_accounts"); err != nil {
		return err
	}
	var admin string
	if err := readDriveAdmin(DB, &admin); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if admin != "" {
		owners = append(owners, admin)
	}
	for _, owner := range owners {
		if err := captureDriveStorageOwner(owner, now); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	cutoff := now.AddDate(0, 0, -DriveHistoryDays).Unix()
	if _, err := DB.Exec("DELETE FROM drive_activity WHERE occurred_unix < ?", cutoff); err != nil {
		return err
	}
	_, err := DB.Exec("DELETE FROM drive_storage_history WHERE observed_unix < ?", cutoff)
	return err
}

func captureDriveStorageOwner(owner string, now time.Time) error {
	tx, err := DB.Beginx()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	scope, admin, err := DriveAccountScope(tx, owner)
	if err != nil {
		return err
	}
	totals, err := ReadDriveStorage(tx, owner, admin)
	if err != nil {
		return err
	}
	day := now.Format("2006-01-02")
	if _, err = tx.Exec(InsertIgnoreSQL("drive_storage_history", "account_scope,day_utc,observed_unix,active_bytes,trashed_bytes,file_count", "?,?,?,?,?,?"), scope, day, now.Unix(), totals.ActiveBytes, totals.TrashedBytes, totals.FileCount); err != nil {
		return err
	}
	if _, err = tx.Exec("UPDATE drive_storage_history SET observed_unix=?,active_bytes=?,trashed_bytes=?,file_count=? WHERE account_scope=? AND day_utc=? AND observed_unix<=?", now.Unix(), totals.ActiveBytes, totals.TrashedBytes, totals.FileCount, scope, day, now.Unix()); err != nil {
		return err
	}
	return tx.Commit()
}
