package api

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"telecloud/database"
)

type homeCategory struct {
	Kind  string `db:"kind" json:"kind"`
	Bytes int64  `db:"bytes" json:"bytes"`
	Count int64  `db:"count" json:"count"`
}
type homeRecent struct {
	ID        int64     `db:"id" json:"id"`
	Filename  string    `db:"filename" json:"filename"`
	Path      string    `db:"path" json:"path"`
	Size      int64     `db:"size" json:"size"`
	MIME      string    `db:"mime_type" json:"mime_type"`
	CreatedAt time.Time `db:"created_at" json:"created_at"`
	Thumb     int       `db:"thumb" json:"-"`
	HasThumb  bool      `db:"-" json:"has_thumb"`
}

func homeAccount(c *gin.Context, q database.Queryer) (owner, scope string, admin bool, ok bool) {
	c.Header("Cache-Control", "no-store")
	owner = c.GetString("username")
	scope, admin, err := database.DriveAccountScope(q, owner)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		} else {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "home_unavailable"})
		}
		return "", "", false, false
	}
	return owner, scope, admin, true
}

// All fields are allowlisted projections; never marshal database.File on the
// new dashboard since that type includes share capability and Telegram IDs.
func (h *Handler) handleDriveHome(c *gin.Context) {
	// Read a coherent owner-scoped snapshot without taking the write pool.
	c.Header("Cache-Control", "no-store")
	var tx *database.WrappedTx
	var err error
	if database.IsSQLite() {
		tx, err = database.RODB.Beginx()
	} else {
		raw, e := database.RODB.DB.BeginTxx(c.Request.Context(), &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
		err = e
		if e == nil {
			tx = &database.WrappedTx{Tx: raw}
		}
	}
	if err != nil {
		c.JSON(500, gin.H{"error": "home_unavailable"})
		return
	}
	defer tx.Rollback()
	owner, _, admin, ok := homeAccount(c, tx)
	if !ok {
		return
	}
	totals, err := database.ReadDriveStorage(tx, owner, admin)
	if err != nil {
		c.JSON(500, gin.H{"error": "home_unavailable"})
		return
	}
	var grouped []homeCategory
	// File-type hints are metadata, never an assertion about file contents.
	if err := tx.Select(&grouped, `SELECT kind,COALESCE(SUM(size),0) AS bytes,COUNT(*) AS count FROM (
		SELECT size, CASE
		WHEN LOWER(COALESCE(mime_type,'')) LIKE 'image/%' OR LOWER(filename) LIKE '%.jpg' OR LOWER(filename) LIKE '%.jpeg' OR LOWER(filename) LIKE '%.png' OR LOWER(filename) LIKE '%.heic' OR LOWER(filename) LIKE '%.webp' OR LOWER(filename) LIKE '%.gif' OR LOWER(filename) LIKE '%.avif' THEN 'images'
		WHEN LOWER(COALESCE(mime_type,'')) LIKE 'video/%' OR LOWER(filename) LIKE '%.mp4' OR LOWER(filename) LIKE '%.mov' OR LOWER(filename) LIKE '%.mkv' OR LOWER(filename) LIKE '%.webm' OR LOWER(filename) LIKE '%.avi' THEN 'videos'
		WHEN LOWER(COALESCE(mime_type,'')) LIKE 'audio/%' OR LOWER(filename) LIKE '%.mp3' OR LOWER(filename) LIKE '%.wav' OR LOWER(filename) LIKE '%.m4a' OR LOWER(filename) LIKE '%.flac' THEN 'audio'
		WHEN LOWER(COALESCE(mime_type,'')) LIKE 'text/%' OR LOWER(filename) LIKE '%.pdf' OR LOWER(filename) LIKE '%.doc' OR LOWER(filename) LIKE '%.docx' OR LOWER(filename) LIKE '%.xls' OR LOWER(filename) LIKE '%.xlsx' OR LOWER(filename) LIKE '%.ppt' OR LOWER(filename) LIKE '%.pptx' OR LOWER(filename) LIKE '%.txt' THEN 'documents'
		ELSE 'other' END AS kind
		FROM files WHERE owner=? AND is_folder=? AND deleted_at IS NULL AND COALESCE(message_id,0)>0
	) AS categorized GROUP BY kind`, owner, false); err != nil {
		c.JSON(500, gin.H{"error": "home_unavailable"})
		return
	}
	categories := make([]homeCategory, 0, 5)
	for _, kind := range []string{"images", "videos", "audio", "documents", "other"} {
		item := homeCategory{Kind: kind}
		for _, row := range grouped {
			if row.Kind == kind {
				item = row
				break
			}
		}
		categories = append(categories, item)
	}
	recent := make([]homeRecent, 0)
	if err := tx.Select(&recent, `SELECT id,filename,path,size,COALESCE(mime_type,'') AS mime_type,created_at,
		CASE WHEN thumb_path IS NOT NULL AND thumb_path<>'' THEN 1 ELSE 0 END AS thumb
		FROM files WHERE owner=? AND is_folder=? AND deleted_at IS NULL AND COALESCE(message_id,0)>0 AND created_at IS NOT NULL ORDER BY created_at DESC,id DESC LIMIT 8`, owner, false); err != nil {
		c.JSON(500, gin.H{"error": "home_unavailable"})
		return
	}
	for i := range recent {
		recent[i].Path = database.DriveVisiblePath(recent[i].Path, owner, admin)
		recent[i].HasThumb = recent[i].Thumb != 0
		recent[i].CreatedAt = recent[i].CreatedAt.UTC()
	}
	now := time.Now()
	var shares, requests int64
	if err := tx.Get(&shares, "SELECT COUNT(*) FROM files WHERE owner=? AND deleted_at IS NULL AND (is_folder=? OR COALESCE(message_id,0)>0) AND share_token IS NOT NULL AND share_token<>'' AND (share_expires_at IS NULL OR share_expires_at>?)", owner, true, now); err != nil {
		c.JSON(500, gin.H{"error": "home_unavailable"})
		return
	}
	// Upload-only links presently supported by SQLite. Count only active links
	// to still-existing folders with the same owner; omit unsupported feature.
	if database.IsSQLite() {
		if err := tx.Get(&requests, "SELECT COUNT(*) FROM file_requests r JOIN files f ON f.id=r.folder_id AND f.owner=r.owner WHERE r.owner=? AND r.revoked=0 AND (r.expires_unix=0 OR r.expires_unix>?) AND f.deleted_at IS NULL AND f.is_folder=? AND r.folder_path=(CASE WHEN f.path='/' THEN '/'||f.filename ELSE f.path||'/'||f.filename END)", owner, now.Unix(), true); err != nil {
			c.JSON(500, gin.H{"error": "home_unavailable"})
			return
		}
	}
	c.JSON(200, gin.H{"storage": totals, "categories": categories, "recent": recent, "active_shares": shares, "active_requests": requests})
}

type activityRow struct {
	ID         string `db:"event_id" json:"id"`
	Time       int64  `db:"occurred_unix" json:"-"`
	OccurredAt string `db:"-" json:"occurred_at"`
	Action     string `db:"action" json:"action"`
	FileID     int64  `db:"file_id" json:"file_id,omitempty"`
	Filename   string `db:"filename" json:"filename,omitempty"`
	Path       string `db:"parent_path" json:"path,omitempty"`
	Size       int64  `db:"size_bytes" json:"size"`
}

func homeWindow(c *gin.Context) (int, bool) {
	days, err := strconv.Atoi(c.DefaultQuery("days", "30"))
	if err != nil || (days != 7 && days != 30 && days != 90) {
		c.JSON(400, gin.H{"error": "invalid_days"})
		return 0, false
	}
	return days, true
}
func (h *Handler) handleDriveActivity(c *gin.Context) {
	_, scope, _, ok := homeAccount(c, database.RODB)
	if !ok {
		return
	}
	days, ok := homeWindow(c)
	if !ok {
		return
	}
	action := c.DefaultQuery("action", "all")
	if action != "all" && !database.ValidDriveAction(action) {
		c.JSON(400, gin.H{"error": "invalid_action"})
		return
	}
	limit, err := strconv.Atoi(c.DefaultQuery("limit", "20"))
	if err != nil || limit < 1 || limit > 100 {
		c.JSON(400, gin.H{"error": "invalid_limit"})
		return
	}
	query := "SELECT event_id,occurred_unix,action,file_id,filename,parent_path,size_bytes FROM drive_activity WHERE account_scope=? AND occurred_unix>=?"
	args := []interface{}{scope, time.Now().UTC().AddDate(0, 0, -days).Unix()}
	if action != "all" {
		query += " AND action=?"
		args = append(args, action)
	}
	if cursor := c.Query("cursor"); cursor != "" {
		parts := strings.Split(cursor, ":")
		if len(cursor) > 64 || len(parts) != 2 {
			c.JSON(400, gin.H{"error": "invalid_cursor"})
			return
		}
		stamp, e := strconv.ParseInt(parts[0], 10, 64)
		event, ue := uuid.Parse(parts[1])
		if e != nil || ue != nil || stamp < 0 || event.String() != parts[1] {
			c.JSON(400, gin.H{"error": "invalid_cursor"})
			return
		}
		query += " AND (occurred_unix<? OR (occurred_unix=? AND event_id<?))"
		args = append(args, stamp, stamp, event.String())
	}
	query += " ORDER BY occurred_unix DESC,event_id DESC LIMIT ?"
	args = append(args, limit+1)
	events := make([]activityRow, 0)
	if err := database.RODB.Select(&events, query, args...); err != nil {
		c.JSON(500, gin.H{"error": "activity_unavailable"})
		return
	}
	next := ""
	if len(events) > limit {
		events = events[:limit]
		last := events[len(events)-1]
		next = strconv.FormatInt(last.Time, 10) + ":" + last.ID
	}
	for i := range events {
		events[i].OccurredAt = time.Unix(events[i].Time, 0).UTC().Format(time.RFC3339)
	}
	c.JSON(200, gin.H{"events": events, "next_cursor": next, "history_days": database.DriveHistoryDays})
}

type storagePoint struct {
	Date         string `db:"day_utc" json:"date"`
	Unix         int64  `db:"observed_unix" json:"-"`
	ObservedAt   string `db:"-" json:"observed_at"`
	ActiveBytes  int64  `db:"active_bytes" json:"active_bytes"`
	TrashedBytes int64  `db:"trashed_bytes" json:"trashed_bytes"`
	FileCount    int64  `db:"file_count" json:"file_count"`
}

func (h *Handler) handleDriveStorageHistory(c *gin.Context) {
	_, scope, _, ok := homeAccount(c, database.RODB)
	if !ok {
		return
	}
	days, ok := homeWindow(c)
	if !ok {
		return
	}
	points := make([]storagePoint, 0)
	if err := database.RODB.Select(&points, "SELECT day_utc,observed_unix,active_bytes,trashed_bytes,file_count FROM drive_storage_history WHERE account_scope=? AND day_utc>=? ORDER BY day_utc ASC", scope, time.Now().UTC().AddDate(0, 0, 1-days).Format("2006-01-02")); err != nil {
		c.JSON(500, gin.H{"error": "storage_history_unavailable"})
		return
	}
	for i := range points {
		points[i].ObservedAt = time.Unix(points[i].Unix, 0).UTC().Format(time.RFC3339)
	}
	c.JSON(200, gin.H{"points": points, "scope": "logical_data"})
}
