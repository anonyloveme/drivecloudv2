package database

import (
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/jmoiron/sqlx"
)

var ErrMigrationReview = errors.New("legacy_migration_requires_review")

type MigrationReviewCounts struct {
	UploadTasks int  `json:"upload_tasks"`
	Receipts    int  `json:"receipts"`
	Files       int  `json:"files"`
	Enabled     bool `json:"enabled"`
}

func MigrationReviewStatus() (MigrationReviewCounts, error) {
	var r MigrationReviewCounts
	if !IsSQLite() {
		return r, nil
	}
	r.Enabled = true
	for _, p := range []struct {
		dest *int
		q    string
	}{
		{&r.UploadTasks, "SELECT COUNT(*) FROM drive_migration_quarantine WHERE kind='upload_task'"},
		{&r.Receipts, "SELECT COUNT(*) FROM upload_chunks c JOIN drive_migration_quarantine q ON q.kind='upload_task' AND q.object_id=c.task_id"},
		{&r.Files, "SELECT COUNT(*) FROM drive_migration_quarantine WHERE kind='missing_message_ref'"},
	} {
		if err := RODB.Get(p.dest, p.q); err != nil {
			return r, errors.New("migration_status_unavailable")
		}
	}
	return r, nil
}
func MigrationUploadProtected(id string) (bool, error) {
	if !IsSQLite() {
		return false, nil
	}
	var n int
	err := RODB.Get(&n, "SELECT COUNT(*) FROM drive_migration_quarantine WHERE kind='upload_task' AND object_id=?", id)
	return n > 0, err
}
func MigrationUploadProtectedForOwner(id, owner string) (bool, error) {
	if !IsSQLite() {
		return false, nil
	}
	var n int
	err := RODB.Get(&n, "SELECT COUNT(*) FROM drive_migration_quarantine q JOIN upload_tasks t ON t.id=q.object_id WHERE q.kind='upload_task' AND q.object_id=? AND t.owner=?", id, owner)
	return n > 0, err
}

// Deleted file candidates are collected and removed in one transaction;
// no caller may delete Telegram bytes or thumbnails before success.
type CommittedDeletion struct {
	Messages   []int
	Thumbnails []string
}

func checkMigrationFileIDs(tx *WrappedTx, ids []int) error {
	if !IsSQLite() || len(ids) == 0 {
		return nil
	}
	q, a, e := sqlx.In("SELECT COUNT(*) FROM drive_migration_quarantine WHERE kind='missing_message_ref' AND CAST(object_id AS INTEGER) IN (?)", ids)
	if e != nil {
		return e
	}
	var n int
	if e = tx.Get(&n, q, a...); e != nil {
		return e
	}
	if n > 0 {
		return ErrMigrationReview
	}
	return nil
}

// Literal prefix, not LIKE with user-controlled %/_; SQLite's SUBSTR uses characters.
func FolderDescendantIDs(owner, folderPath string) ([]int, error) {
	var ids []int
	prefix := strings.TrimRight(folderPath, "/") + "/"
	e := RODB.Select(&ids, "SELECT id FROM files WHERE owner=? AND (path=? OR SUBSTR(path,1,?)=?)", owner, strings.TrimRight(folderPath, "/"), utf8.RuneCountInString(prefix), prefix)
	return ids, e
}
func DeleteOwnedFileIDs(ids []int, owner string, requireTrash bool) (CommittedDeletion, error) {
	var result CommittedDeletion
	if DB == nil || owner == "" || len(ids) == 0 {
		return result, errors.New("invalid_delete_selection")
	}
	set := map[int]bool{}
	var unique []int
	for _, id := range ids {
		if id <= 0 {
			return result, errors.New("invalid_delete_selection")
		}
		if !set[id] {
			set[id] = true
			unique = append(unique, id)
		}
	}
	tx, e := DB.Beginx()
	if e != nil {
		return result, e
	}
	defer tx.Rollback()
	msgs := map[int]bool{}
	thumbs := map[string]bool{}
	// Check *every* selected ID, including descendant folders and protected
	// legacy rows, before making any row change. Batch parameters for SQLite.
	for i := 0; i < len(unique); i += 400 {
		j := i + 400
		if j > len(unique) {
			j = len(unique)
		}
		batch := unique[i:j]
		if e = checkMigrationFileIDs(tx, batch); e != nil {
			return result, e
		}
		q := "SELECT id,message_id,thumb_path FROM files WHERE owner=? AND id IN (?)"
		if requireTrash {
			q += " AND deleted_at IS NOT NULL"
		}
		sq, args, e := sqlx.In(q, owner, batch)
		if e != nil {
			return result, e
		}
		var rows []struct {
			ID    int     `db:"id"`
			IDMsg *int    `db:"message_id"`
			Thumb *string `db:"thumb_path"`
		}
		if e = tx.Select(&rows, sq, args...); e != nil || len(rows) != len(batch) {
			return result, errors.New("delete_selection_changed")
		}
		for _, r := range rows {
			if r.IDMsg != nil && *r.IDMsg > 0 {
				msgs[*r.IDMsg] = true
			}
			if r.Thumb != nil && *r.Thumb != "" {
				thumbs[*r.Thumb] = true
			}
		}
		q, args, e = sqlx.In("SELECT DISTINCT message_id FROM file_parts WHERE file_id IN (?)", batch)
		if e != nil {
			return result, e
		}
		var p []int
		if e = tx.Select(&p, q, args...); e != nil {
			return result, e
		}
		for _, id := range p {
			if id > 0 {
				msgs[id] = true
			}
		}
	}
	for i := 0; i < len(unique); i += 400 {
		j := i + 400
		if j > len(unique) {
			j = len(unique)
		}
		batch := unique[i:j]
		q, args, e := sqlx.In("DELETE FROM share_sessions WHERE share_token IN (SELECT share_token FROM files WHERE owner=? AND id IN (?) AND share_token IS NOT NULL)", owner, batch)
		if e != nil {
			return result, e
		}
		if _, e = tx.Exec(q, args...); e != nil {
			return result, e
		}
		q, args, e = sqlx.In("DELETE FROM file_parts WHERE file_id IN (?)", batch)
		if e != nil {
			return result, e
		}
		if _, e = tx.Exec(q, args...); e != nil {
			return result, e
		}
		q = "DELETE FROM files WHERE owner=? AND id IN (?)"
		if requireTrash {
			q += " AND deleted_at IS NOT NULL"
		}
		q, args, e = sqlx.In(q, owner, batch)
		if e != nil {
			return result, e
		}
		res, e := tx.Exec(q, args...)
		if e != nil {
			return result, e
		}
		n, e := res.RowsAffected()
		if e != nil || n != int64(len(batch)) {
			return result, errors.New("delete_selection_changed")
		}
	}
	hasVault := false
	if IsSQLite() {
		var n int
		if e = tx.Get(&n, "SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='base64_vault_parts'"); e != nil {
			return result, e
		}
		hasVault = n > 0
	}
	for id := range msgs {
		var n int
		if e = tx.Get(&n, "SELECT (SELECT COUNT(*) FROM files WHERE message_id=?) + (SELECT COUNT(*) FROM file_parts WHERE message_id=?)", id, id); e != nil {
			return result, e
		}
		if n != 0 {
			continue
		}
		if hasVault {
			if e = tx.Get(&n, "SELECT COUNT(*) FROM base64_vault_parts WHERE message_id=?", id); e != nil {
				return result, e
			}
			if n != 0 {
				continue
			}
		}
		result.Messages = append(result.Messages, id)
	}
	for p := range thumbs {
		var n int
		if e = tx.Get(&n, "SELECT COUNT(*) FROM files WHERE thumb_path=?", p); e != nil {
			return result, e
		}
		if n == 0 {
			result.Thumbnails = append(result.Thumbnails, p)
		}
	}
	if e = tx.Commit(); e != nil {
		return CommittedDeletion{}, e
	}
	return result, nil
}

// Last conservative ref check after commit. Errors mean keep remote objects;
// no cleanup retry should guess a message ID. Normal V2 deletion, not migration.
func FilterCommittedMessages(ids []int) []int {
	var safe []int
	for _, id := range ids {
		var n int
		if RODB.Get(&n, "SELECT (SELECT COUNT(*) FROM files WHERE message_id=?) + (SELECT COUNT(*) FROM file_parts WHERE message_id=?)", id, id) != nil || n != 0 {
			continue
		}
		if IsSQLite() {
			if RODB.Get(&n, "SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='base64_vault_parts'") != nil {
				continue
			}
			if n > 0 {
				if RODB.Get(&n, "SELECT COUNT(*) FROM base64_vault_parts WHERE message_id=?", id) != nil || n != 0 {
					continue
				}
			}
		}
		safe = append(safe, id)
	}
	return safe
}
func ThumbnailStillUnreferenced(p string) bool {
	var n int
	return p != "" && RODB.Get(&n, "SELECT COUNT(*) FROM files WHERE thumb_path=?", p) == nil && n == 0
}
