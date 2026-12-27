package api

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"telecloud/database"
	"telecloud/tgclient"
	"telecloud/utils"
	"telecloud/writers"
	"telecloud/ws"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

func (h *Handler) handleGetIndex(c *gin.Context) {
	token, _ := c.Cookie("session_token")
	sessionUsername := database.LookupSessionUser(token)
	if sessionUsername == "" {
		c.Redirect(http.StatusFound, "/login")
		return
	}

	setCSRFCookie(c)
	webdavEnabled := database.GetSetting("webdav_enabled") == "true"
	webdavUser := database.GetSetting("admin_username")
	uploadAPIEnabled := database.GetSetting("upload_api_enabled") == "true"
	uploadAPIKey := database.GetSetting("upload_api_key")
	isAdmin := sessionUsername == webdavUser

	globalWebdavEnabled := database.GetSetting("webdav_enabled") == "true"
	globalUploadAPIEnabled := database.GetSetting("upload_api_enabled") == "true"

	if !isAdmin {
		var userStatus struct {
			WebDAVEnabled int `db:"webdav_enabled"`
			APIEnabled    int `db:"api_enabled"`
		}
		err := database.RODB.Get(&userStatus, "SELECT webdav_enabled, api_enabled FROM child_accounts WHERE username = ?", sessionUsername)
		if err == nil {
			webdavEnabled = (globalWebdavEnabled && userStatus.WebDAVEnabled == 1)
			uploadAPIEnabled = (globalUploadAPIEnabled && userStatus.APIEnabled == 1)
		}
		webdavUser = sessionUsername
	}

	var forcePasswordChange bool
	if !isAdmin {
		var fc int
		database.RODB.Get(&fc, "SELECT force_password_change FROM child_accounts WHERE username = ?", sessionUsername)
		forcePasswordChange = fc == 1
	}

	var userStorageUsed int64
	if isAdmin {
		database.RODB.Get(&userStorageUsed, "SELECT COALESCE(SUM(size), 0) FROM files WHERE is_folder = 0 AND message_id IS NOT NULL AND deleted_at IS NULL")
	} else {
		prefix := "/" + sessionUsername
		database.RODB.Get(&userStorageUsed, "SELECT COALESCE(SUM(size), 0) FROM files WHERE (path = ? OR path LIKE ?) AND is_folder = 0 AND message_id IS NOT NULL AND deleted_at IS NULL", prefix, prefix+"/%")
	}

	// S3 for the current session user
	var s3Enabled bool
	var s3AccessKey string
	var s3SecretKey string

	if isAdmin {
		s3Enabled = database.GetSetting("s3_enabled") == "true"
		s3AccessKey = database.GetSetting("s3_access_key")
		s3SecretKey = database.GetSetting("s3_secret_key")
	} else {
		var childS3 struct {
			Enabled   int     `db:"s3_enabled"`
			AccessKey *string `db:"s3_access_key"`
			SecretKey *string `db:"s3_secret_key"`
		}
		err := database.RODB.Get(&childS3, "SELECT s3_enabled, s3_access_key, s3_secret_key FROM child_accounts WHERE username = ?", sessionUsername)
		if err == nil {
			s3Enabled = childS3.Enabled == 1 && database.GetSetting("s3_enabled") == "true"
			if childS3.AccessKey != nil {
				s3AccessKey = *childS3.AccessKey
			}
			if childS3.SecretKey != nil {
				s3SecretKey = *childS3.SecretKey
			}
		}
	}

	currentRPID, currentOrigins := GetWebAuthnConfig()
	originsStr := strings.Join(currentOrigins, ",")

	botStatuses := tgclient.GetBotStatuses(h.cfg)
	botStatusesJSON, _ := json.Marshal(botStatuses)
	botStatusesStr := string(botStatusesJSON)

	c.HTML(http.StatusOK, "index.html", gin.H{
		"webdav_enabled":        webdavEnabled,
		"global_webdav_enabled": globalWebdavEnabled,
		"webdav_user":           webdavUser,
		"s3_enabled":            s3Enabled,
		"global_s3_enabled":     database.GetSetting("s3_enabled") == "true",
		"s3_access_key":         s3AccessKey,
		"s3_secret_key":         s3SecretKey,
		"upload_api_enabled":    uploadAPIEnabled,
		"global_api_enabled":    globalUploadAPIEnabled,
		"upload_api_key":        uploadAPIKey,
		"webauthn_rpid":         currentRPID,
		"webauthn_rporigin":     originsStr,
		"version":               h.cfg.Version,
		"is_admin":              isAdmin,
		"username":              sessionUsername,
		"storage_used":          userStorageUsed,
		"theme":                 database.GetUserSetting(sessionUsername, "theme"),
		"force_change":          forcePasswordChange,
		"log_group_id":          h.cfg.LogGroupID,
		"bot_tokens":            database.GetSetting("bot_tokens"),
		"bot_statuses":          botStatusesStr,
		"bot_admin_ids":         database.GetSetting("bot_admin_ids"),
		"telegram_user_id":      database.GetUserSetting(sessionUsername, "telegram_user_id"),
		"bot_pool_upload_folder": func() string {
			f := database.GetUserSetting(sessionUsername, "bot_pool_upload_folder")
			if f == "" {
				return "TelegramUpload"
			}
			return f
		}(),
	})
}

func (h *Handler) handleGetFiles(c *gin.Context) {
	path := c.Query("path")
	username := c.GetString("username")
	isAdmin := c.GetBool("is_admin")
	dbPath := mapPath(path, username, isAdmin)

	if isAdmin && isChildAccountPath(dbPath) {
		c.JSON(http.StatusForbidden, gin.H{"error": "forbidden"})
		return
	}

	var files []database.File
	query := "SELECT * FROM files WHERE path = ? AND owner = ? AND deleted_at IS NULL AND (is_folder = 1 OR message_id IS NOT NULL) ORDER BY is_folder DESC, id DESC"
	args := []interface{}{dbPath, username}
	if isAdmin {
		if dbPath == "/" {
			query = "SELECT * FROM files WHERE path = ? AND deleted_at IS NULL AND (is_folder = 1 OR message_id IS NOT NULL) ORDER BY is_folder DESC, id DESC"
			args = []interface{}{dbPath}
		} else {
			parts := strings.Split(strings.TrimPrefix(dbPath, "/"), "/")
			rootFolder := parts[0]
			var isChild int
			database.RODB.Get(&isChild, "SELECT COUNT(*) FROM child_accounts WHERE username = ?", rootFolder)

			effectiveOwner := username
			if isChild > 0 {
				effectiveOwner = rootFolder
			}
			query = "SELECT * FROM files WHERE path = ? AND owner = ? AND deleted_at IS NULL AND (is_folder = 1 OR message_id IS NOT NULL) ORDER BY is_folder DESC, id DESC"
			args = []interface{}{dbPath, effectiveOwner}
		}
	}
	err := database.RODB.Select(&files, query, args...)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	if isAdmin && dbPath == "/" {
		var activeUsers []string
		database.RODB.Select(&activeUsers, "SELECT username FROM child_accounts")
		userMap := make(map[string]bool)
		for _, u := range activeUsers {
			userMap[u] = true
		}
		var filtered []database.File
		for _, f := range files {
			if f.IsFolder && userMap[f.Filename] {
				continue
			}
			filtered = append(filtered, f)
		}
		files = filtered
	}

	for i := range files {
		files[i].Path = unmapPath(files[i].Path, username, isAdmin)
		if files[i].ShareToken != nil && !files[i].IsFolder {
			files[i].DirectToken = utils.GenerateDirectToken(*files[i].ShareToken)
		}
		if files[i].ThumbPath != nil {
			if _, err := os.Stat(*files[i].ThumbPath); err == nil {
				files[i].HasThumb = true
			}
		}
		if files[i].SharePassword != nil && *files[i].SharePassword != "" {
			files[i].HasSharePassword = true
		}
	}
	var storageUsed int64
	if isAdmin {
		database.RODB.Get(&storageUsed, "SELECT COALESCE(SUM(size), 0) FROM files WHERE is_folder = 0 AND message_id IS NOT NULL AND deleted_at IS NULL")
	} else {
		prefix := "/" + username
		database.RODB.Get(&storageUsed, "SELECT COALESCE(SUM(size), 0) FROM files WHERE (path = ? OR path LIKE ?) AND is_folder = 0 AND message_id IS NOT NULL AND deleted_at IS NULL", prefix, prefix+"/%")
	}

	c.JSON(http.StatusOK, gin.H{
		"files":        files,
		"storage_used": storageUsed,
	})
}

// maxEntryNameLen giới hạn độ dài tên file/folder.
// 255 là giới hạn phổ biến của filesystem; dài hơn sẽ vỡ đường dẫn khi
// export/ZIP hoặc khi lưu xuống đĩa.
const maxEntryNameLen = 255

// validateEntryName kiểm tra tên file/folder người dùng nhập.
// Trả về mã lỗi (rỗng nếu hợp lệ).
func validateEntryName(name string) string {
	if name == "" {
		return "name_required"
	}
	if len([]rune(name)) > maxEntryNameLen {
		return "name_too_long"
	}
	if name == "." || name == ".." {
		return "invalid_name"
	}
	if strings.ContainsAny(name, "/\\") {
		return "name_has_separator"
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return "name_has_control_char"
		}
	}
	return ""
}

func (h *Handler) handlePostFolders(c *gin.Context) {
	name := strings.TrimSpace(c.PostForm("name"))
	path := c.PostForm("path")
	username := c.GetString("username")
	isAdmin := c.GetBool("is_admin")

	// Tên folder không được chứa dấu phân cách đường dẫn hoặc ký tự điều khiển,
	// nếu không sẽ phá cấu trúc path (vd "a/b" hay "../escape").
	if msg := validateEntryName(name); msg != "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": msg})
		return
	}

	dbPath := mapPath(path, username, isAdmin)

	if isAdmin && isChildAccountPath(dbPath) {
		c.JSON(http.StatusForbidden, gin.H{"error": "admin_forbidden_child_path"})
		return
	}

	if isAdmin && dbPath == "/" {
		var count int
		database.RODB.Get(&count, "SELECT COUNT(*) FROM child_accounts WHERE username = ?", name)
		if count > 0 {
			c.JSON(http.StatusForbidden, gin.H{"error": "folder_collides_child"})
			return
		}
	}

	tx, err := database.DB.Beginx()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "folder_create_failed"})
		return
	}
	defer tx.Rollback()
	uniqueName := database.GetUniqueFilename(tx, dbPath, name, true, 0, username)
	if _, err := tx.Exec("INSERT INTO files (filename, path, is_folder, owner) VALUES (?, ?, ?, ?)", uniqueName, dbPath, true, username); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "folder_create_failed"})
		return
	}
	if err := database.RecordDriveActivity(tx, username, database.DriveFolderCreated, 0, uniqueName, dbPath, 0); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "folder_create_failed"})
		return
	}
	if err := tx.Commit(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "folder_create_failed"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "success"})
}

func (h *Handler) handlePostUpload(c *gin.Context) {
	// Generated-tool output is explicitly approved for the identity that was
	// verified by its folder picker. This optional defense-in-depth header never
	// authenticates a caller: compare to the server's authenticated principal,
	// BEFORE parsing the multipart body. Legacy ordinary uploads omit it.
	if values := c.Request.Header.Values("X-DriveCloud-Upload-Owner"); len(values) != 0 {
		if len(values) != 1 || len(values[0]) == 0 || len(values[0]) > 1024 {
			c.JSON(http.StatusForbidden, gin.H{"error": "upload_owner_changed"})
			return
		}
		expected, err := url.PathUnescape(values[0])
		username := c.GetString("username")
		if err != nil || username == "" || expected == "" || expected != username {
			c.JSON(http.StatusForbidden, gin.H{"error": "upload_owner_changed"})
			return
		}
	}
	// Bound the multipart request including modest metadata overhead. The
	// existing browser clients both send 50 MiB chunks.
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxUploadChunkSize+1024*1024)
	file, header, err := c.Request.FormFile("file")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "No file"})
		return
	}
	defer file.Close()

	filename := filepath.Base(c.PostForm("filename"))
	uploadPath := c.PostForm("path")
	username := c.GetString("username")
	isAdmin := c.GetBool("is_admin")
	dbPath := mapPath(uploadPath, username, isAdmin)

	if isAdmin && isChildAccountPath(dbPath) {
		c.JSON(http.StatusForbidden, gin.H{"error": "admin_forbidden_child_path"})
		return
	}

	if isAdmin && dbPath == "/" {
		var count int
		database.RODB.Get(&count, "SELECT COUNT(*) FROM child_accounts WHERE username = ?", filename)
		if count > 0 {
			c.JSON(http.StatusForbidden, gin.H{"error": "filename_collides_child"})
			return
		}
	}

	// A file's destination must be the caller's virtual root or a live folder.
	// Otherwise failed directory creation silently produces an orphaned file.
	if needsFolderLookup(dbPath, username, isAdmin) {
		var exists int
		if err := database.DB.Get(&exists, "SELECT COUNT(*) FROM files WHERE path = ? AND filename = ? AND is_folder = 1 AND owner = ? AND deleted_at IS NULL", path.Dir(dbPath), path.Base(dbPath), username); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_check_folder"})
			return
		}
		if exists == 0 {
			c.JSON(http.StatusNotFound, gin.H{"error": "folder_not_found"})
			return
		}
	}

	taskID := c.PostForm("task_id")
	if !validUploadTaskID(taskID) || remoteWorkerID(taskID) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_task_id"})
		return
	}

	if rejectLegacyUpload(c, taskID, username) {
		return
	}

	// A chunked upload's task ID comes from the client. Refuse to append to a
	// task owned by another account: otherwise anyone who learns an in-flight
	// task ID could finish it with their own filename/path and receive the
	// other user's bytes as a file in their own storage.
	if existing := tgclient.GetTask(taskID); existing != nil {
		if existing.GoogleImport != nil {
			c.JSON(http.StatusConflict, gin.H{"error": "invalid_task_id"})
			return
		}
		if existing.Owner != "" && existing.Owner != username {
			c.JSON(http.StatusForbidden, gin.H{"error": "forbidden"})
			return
		}
		// Retrying a request whose response was lost must not mutate the file
		// being sent to Telegram or schedule a second upload of the same task.
		switch existing.Status {
		case "done":
			c.JSON(http.StatusOK, gin.H{"status": "done", "file_id": existing.FileID})
			return
		case "telegram", "processing":
			c.JSON(http.StatusOK, gin.H{"status": "processing_telegram"})
			return
		case "cancelled":
			c.JSON(http.StatusConflict, gin.H{"error": "task_cancelled"})
			return
		}
	}
	var existingTaskOwner string
	if err := database.RODB.Get(&existingTaskOwner, "SELECT owner FROM upload_tasks WHERE id = ?", taskID); err == nil && existingTaskOwner != username {
		c.JSON(http.StatusForbidden, gin.H{"error": "forbidden"})
		return
	}

	chunkIndex, err := strconv.Atoi(c.PostForm("chunk_index"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid chunk_index"})
		return
	}
	totalChunks, err := strconv.Atoi(c.PostForm("total_chunks"))
	if err != nil || totalChunks <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid total_chunks"})
		return
	}

	if chunkIndex < 0 || chunkIndex >= totalChunks {
		c.JSON(http.StatusBadRequest, gin.H{"error": "chunk_index out of range"})
		return
	}

	tempDir := h.cfg.TempDir
	os.MkdirAll(tempDir, os.ModePerm)
	safeFilename := filepath.Base(filename)
	tempFilePath := filepath.Join(tempDir, taskID+"_"+safeFilename)

	rel, err := filepath.Rel(tempDir, tempFilePath)
	if err != nil || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_path"})
		return
	}

	offset, chunkSize, totalSize, err := validateChunkGeometry(chunkIndex, totalChunks, c.PostForm("chunk_size"), c.PostForm("total_size"), header.Size)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	overwriteFlag := c.PostForm("overwrite") == "true"
	val, _ := chunkTrackerSync.LoadOrStore(taskID, &chunkState{
		received: make(map[int]bool),
	})
	state := val.(*chunkState)
	// Serialize receipt recovery, writes, and finalization for this task.
	// Different uploads keep their independent locks.
	state.Lock()
	defer state.Unlock()
	if state.owner != "" && state.owner != username {
		c.JSON(http.StatusForbidden, gin.H{"error": "forbidden"})
		return
	}
	// Cancellation is a tombstone on this task ID, not just a missing file.
	if state.cancelled {
		if state.owner != username {
			c.JSON(http.StatusForbidden, gin.H{"error": "forbidden"})
		} else {
			c.JSON(http.StatusConflict, gin.H{"error": "task_cancelled"})
		}
		return
	}

	if !state.initialized {
		// Claim the task in the database first. The INSERT may be ignored if a
		// persisted upload already owns this client-supplied ID.
		if _, err := database.DB.Exec(database.InsertIgnoreSQL("upload_tasks", "id, filename, owner, overwrite", "?, ?, ?, ?"), taskID, safeFilename, username, overwriteFlag); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_create_upload_task"})
			return
		}
		var record struct {
			Owner     string `db:"owner"`
			Filename  string `db:"filename"`
			Overwrite bool   `db:"overwrite"`
		}
		if err := database.DB.Get(&record, "SELECT owner, filename, overwrite FROM upload_tasks WHERE id = ?", taskID); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_read_upload_task"})
			return
		}
		if record.Owner != username {
			c.JSON(http.StatusForbidden, gin.H{"error": "forbidden"})
			return
		}
		if record.Filename != safeFilename || record.Overwrite != overwriteFlag {
			c.JSON(http.StatusConflict, gin.H{"error": "upload_metadata_mismatch"})
			return
		}
		var dbChunks []int
		if err := database.DB.Select(&dbChunks, "SELECT chunk_index FROM upload_chunks WHERE task_id = ?", taskID); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_read_receipts"})
			return
		}
		// Receipts alone do not prove the temp file survived a restart/cleanup.
		if len(dbChunks) > 0 {
			if _, err := os.Stat(tempFilePath); err != nil {
				if !os.IsNotExist(err) {
					c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_stat_temp_file"})
					return
				}
				if _, err := database.DB.Exec("DELETE FROM upload_chunks WHERE task_id = ?", taskID); err != nil {
					c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_clear_receipts"})
					return
				}
				dbChunks = nil
			}
		}
		for _, idx := range dbChunks {
			if idx >= 0 && idx < totalChunks {
				state.received[idx] = true
			}
		}
		state.owner, state.filename, state.path = username, safeFilename, dbPath
		state.chunkSize, state.totalSize, state.totalChunks = chunkSize, totalSize, totalChunks
		state.overwrite, state.initialized = overwriteFlag, true
	}
	if state.owner != username {
		c.JSON(http.StatusForbidden, gin.H{"error": "forbidden"})
		return
	}
	if state.filename != safeFilename || state.path != dbPath || state.chunkSize != chunkSize ||
		state.totalSize != totalSize || state.totalChunks != totalChunks || state.overwrite != overwriteFlag {
		c.JSON(http.StatusConflict, gin.H{"error": "upload_metadata_mismatch"})
		return
	}
	if state.uploadStarted {
		c.JSON(http.StatusOK, gin.H{"status": "processing_telegram"})
		return
	}

	// Receipt is the commit point. A retried chunk is acknowledged without
	// rewriting accepted bytes (which also makes retries idempotent).
	if !state.received[chunkIndex] {
		out, err := os.OpenFile(tempFilePath, os.O_CREATE|os.O_WRONLY, 0644)
		if err != nil {
			log.Printf("UPLOAD ERROR: Failed to open temp file %s: %v", tempFilePath, err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_open_temp_file"})
			return
		}
		// Stream into the selected offset; do not allocate another 50 MiB buffer
		// per concurrent request. Header.Size is verified earlier.
		_, err = io.CopyN(io.NewOffsetWriter(out, offset), file, header.Size)
		// Write the bytes durably before persisting the receipt; a receipt must
		// never claim a chunk which was lost in a crash.
		if err == nil {
			err = out.Sync()
		}
		if closeErr := out.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			log.Printf("UPLOAD ERROR: Failed to write chunk to %s: %v", tempFilePath, err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_write_chunk"})
			return
		}

		_, err = database.DB.Exec(database.InsertIgnoreSQL("upload_chunks", "task_id, chunk_index", "?, ?"), taskID, chunkIndex)
		if err != nil {
			log.Printf("UPLOAD ERROR: Failed to record chunk in DB: %v", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_record_chunk"})
			return
		}

		state.received[chunkIndex] = true
	}

	// ✅ OPTIMIZATION: Count chunks directly from memory map, eliminating hot-path SQLite SELECT COUNT(*) queries.
	actualReceived := len(state.received)

	// Update task with current progress to show speed in backend
	uploadedBytes := int64(actualReceived) * int64(chunkSize)
	if uploadedBytes > totalSize {
		uploadedBytes = totalSize
	}
	serverPercent := int((float64(actualReceived) / float64(totalChunks)) * 100)
	tgclient.UpdateTaskWithFile(taskID, "uploading_to_server", serverPercent, "pushing_to_server", "", username, totalSize, uploadedBytes)

	// Keep the tracker and DB receipts until the background upload finishes;
	// repeated final chunks must never write to the file being uploaded.
	isDone := actualReceived == totalChunks
	if isDone {
		info, err := os.Stat(tempFilePath)
		if err != nil || info.Size() != totalSize {
			c.JSON(http.StatusConflict, gin.H{"error": "assembled_size_mismatch"})
			return
		}
		state.uploadStarted = true
	}

	if isDone {
		tgclient.UpdateTask(taskID, "uploading_to_server", 100, "", username)

		mimeType := header.Header.Get("Content-Type")
		// Browsers often send wrong or generic MIME types; fallback using extension.
		if mimeType == "" || mimeType == "application/octet-stream" {
			if ext := filepath.Ext(filename); ext != "" {
				if detected := mime.TypeByExtension(ext); detected != "" {
					mimeType = detected
				}
			}
		}
		if mimeType == "" {
			mimeType = "application/octet-stream"
		}

		// Capture overwriteFlag from this request directly.
		ov := overwriteFlag
		// Register the context before starting the goroutine. Cancellation may
		// arrive after the HTTP response but before the Telegram worker runs.
		child, finish, ok := writers.Fork(c.Request.Context(), writers.Upload)
		if !ok {
			state.uploadStarted = false
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "writer_admission_fenced"})
			return
		}
		processingCtx, cancelProcessing := context.WithCancel(child)
		state.cancelProcessing = cancelProcessing
		go func() {
			defer finish()
			defer cancelProcessing()
			defer func() {
				state.Lock()
				defer state.Unlock()
				os.Remove(tempFilePath)
				database.DB.Exec("DELETE FROM upload_chunks WHERE task_id = ?", taskID)
				database.DB.Exec("DELETE FROM upload_tasks WHERE id = ?", taskID)
				if !state.cancelled {
					chunkTrackerSync.CompareAndDelete(taskID, state)
				}
			}()
			h.processUpload(processingCtx, tempFilePath, filename, dbPath, mimeType, taskID, h.cfg, ov, username)
		}()

		c.JSON(http.StatusOK, gin.H{"status": "processing_telegram", "message": "pushing_to_tg"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"status": "chunk_received", "chunk": chunkIndex})
}

func (h *Handler) handlePostRemoteUpload(c *gin.Context) {
	remoteURL := c.PostForm("url")
	uPath := c.PostForm("path")
	overwrite := c.PostForm("overwrite") == "true"
	username := c.GetString("username")
	isAdmin := c.GetBool("is_admin")

	if remoteURL == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "url_required"})
		return
	}

	u, err := url.ParseRequestURI(remoteURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || !utils.ValidRemoteHTTPURL(remoteURL) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_url"})
		return
	}

	if utils.IsPrivateIP(remoteURL) {
		c.JSON(http.StatusForbidden, gin.H{"error": "err_forbidden_url"})
		return
	}

	dbPath := mapPath(uPath, username, isAdmin)
	if isAdmin && isChildAccountPath(dbPath) {
		c.JSON(http.StatusForbidden, gin.H{"error": "forbidden"})
		return
	}

	// Skip the folder lookup only for the caller's own root: "/" for an admin and
	// /<username> for a child account. Testing `dbPath != "/"` alone re-enabled the
	// lookup for children and made remote-upload into their root return 404
	// folder_not_found, even though reading and creating folders there worked.
	if needsFolderLookup(dbPath, username, isAdmin) {
		var folder database.File
		err = database.RODB.Get(&folder, "SELECT is_folder FROM files WHERE path = ? AND filename = ? AND is_folder = 1 AND owner = ? AND deleted_at IS NULL", path.Dir(dbPath), path.Base(dbPath), username)
		if err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "folder_not_found"})
			return
		}
	}

	taskID := c.PostForm("task_id")
	if taskID == "" {
		taskID = uuid.New().String()
	}
	if !validUploadTaskID(taskID) || remoteWorkerID(taskID) {
		c.JSON(400, gin.H{"error": "invalid_task_id"})
		return
	}
	if existing := tgclient.GetTask(taskID); existing != nil && existing.GoogleImport != nil {
		c.JSON(http.StatusConflict, gin.H{"error": "invalid_task_id"})
		return
	}
	child, finish, ok := writers.Fork(c.Request.Context(), writers.Upload)
	if !ok {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "writer_admission_fenced"})
		return
	}
	go func() {
		defer finish()
		tgclient.ProcessRemoteUpload(child, remoteURL, dbPath, taskID, h.cfg, overwrite, username)
	}()

	c.JSON(http.StatusOK, gin.H{
		"status":  "processing",
		"task_id": taskID,
	})
}

func (h *Handler) handlePostRemoteUploadCheck(c *gin.Context) {
	remoteURL := c.PostForm("url")
	if remoteURL == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "url_required"})
		return
	}

	if !utils.ValidRemoteHTTPURL(remoteURL) || utils.IsPrivateIP(remoteURL) {
		c.JSON(http.StatusForbidden, gin.H{"error": "forbidden_url"})
		return
	}

	// SafeHTTPClient re-resolves and rejects private/loopback IPs at dial
	// time, defeating DNS-rebinding tricks the upfront IsPrivateIP check
	// can't catch on its own.
	client := utils.SafeHTTPClient(10 * time.Second)

	req, err := http.NewRequestWithContext(c.Request.Context(), "HEAD", remoteURL, nil)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_url"})
		return
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/119.0.0.0 Safari/537.36")

	resp, err := client.Do(req)
	if err != nil {
		// Try GET if HEAD fails (some servers block HEAD)
		req, _ = http.NewRequestWithContext(c.Request.Context(), "GET", remoteURL, nil)
		req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/119.0.0.0 Safari/537.36")
		req.Header.Set("Range", "bytes=0-0")
		resp, err = client.Do(req)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_connect"})
			return
		}
	}
	defer resp.Body.Close()

	contentType := resp.Header.Get("Content-Type")
	contentLength, _ := strconv.ParseInt(resp.Header.Get("Content-Length"), 10, 64)

	// Try to get filename from Content-Disposition
	filename := ""
	if cd := resp.Header.Get("Content-Disposition"); cd != "" {
		_, params, err := mime.ParseMediaType(cd)
		if err == nil {
			filename = params["filename"]
		}
	}

	// Fallback to URL path
	if filename == "" {
		if u, err := url.Parse(remoteURL); err == nil {
			filename = filepath.Base(u.Path)
		}
	}

	rangeSupport := resp.Header.Get("Accept-Ranges") == "bytes" || resp.StatusCode == http.StatusPartialContent

	c.JSON(http.StatusOK, gin.H{
		"content_type":   contentType,
		"content_length": contentLength,
		"filename":       filename,
		"range_support":  rangeSupport,
	})
}

func (h *Handler) handleGetTasks(c *gin.Context) {
	username := c.GetString("username")
	known := make(map[string]struct{})
	if raw := c.Query("known"); raw != "" {
		// Only a small explicit set of known client IDs may recover terminal
		// snapshots. Other consumers still receive the active-only listing.
		if len(raw) > 32*129 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_task_ids"})
			return
		}
		ids := strings.Split(raw, ",")
		if len(ids) > 32 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_task_ids"})
			return
		}
		for _, id := range ids {
			if !validUploadTaskID(id) {
				c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_task_ids"})
				return
			}
			known[id] = struct{}{}
		}
	}
	snapshot := tgclient.GetTasksForOwner(username, known)
	for id, task := range snapshot {
		if (remoteWorkerID(id) && !h.ownsWorkerTask(c, id)) || (task.GoogleImport != nil && !ownsGoogleTask(c, task)) {
			delete(snapshot, id)
		}
	}
	c.Header("Cache-Control", "private, no-store")
	c.JSON(http.StatusOK, gin.H{
		"tasks": snapshot,
	})
}

func (h *Handler) handleCancelUpload(c *gin.Context) {
	taskID := c.PostForm("task_id")
	username := c.GetString("username")
	if remoteWorkerID(taskID) {
		h.cancelIsolatedWorker(c, taskID)
		return
	}
	if task := tgclient.GetTask(taskID); task != nil && task.GoogleImport != nil {
		if !ownsGoogleTask(c, task) || !tgclient.CancelTask(taskID, username) {
			c.JSON(http.StatusNotFound, gin.H{"error": "task_not_found"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"status": "cancelled"})
		return
	}
	if !validUploadTaskID(taskID) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_task_id"})
		return
	}

	if rejectLegacyUpload(c, taskID, username) {
		return
	}

	// Chunk tasks must use the same lock as the write/finalize path. Never
	// unlink a file while a worker is consuming it; that goroutine owns cleanup.
	stateValue, found := chunkTrackerSync.Load(taskID)
	if !found {
		// A receipt may survive a process restart without an in-memory state.
		var record struct {
			Owner    string `db:"owner"`
			Filename string `db:"filename"`
		}
		if err := database.DB.Get(&record, "SELECT owner, filename FROM upload_tasks WHERE id = ?", taskID); err == nil {
			if record.Owner != username {
				c.JSON(http.StatusForbidden, gin.H{"error": "forbidden"})
				return
			}
			stateValue, _ = chunkTrackerSync.LoadOrStore(taskID, &chunkState{owner: record.Owner, filename: record.Filename, received: make(map[int]bool)})
			found = true
		}
	}
	if found {
		state := stateValue.(*chunkState)
		state.Lock()
		defer state.Unlock()
		if state.owner != "" && state.owner != username {
			c.JSON(http.StatusForbidden, gin.H{"error": "forbidden"})
			return
		}
		if task := tgclient.GetTask(taskID); task != nil && task.Status == "done" {
			c.JSON(http.StatusConflict, gin.H{"error": "task_already_done"})
			return
		}
		alreadyCancelled := state.cancelled
		if !alreadyCancelled && !tgclient.CancelTask(taskID, username) {
			// No verified owner means no permission to cancel or unlink bytes.
			// A request arriving before the owner claim may retry cancellation.
			c.JSON(http.StatusForbidden, gin.H{"error": "forbidden"})
			return
		}
		state.owner = username
		if state.filename == "" {
			_ = database.DB.Get(&state.filename, "SELECT filename FROM upload_tasks WHERE id = ? AND owner = ?", taskID, username)
		}
		state.cancelled = true
		if state.cancelProcessing != nil {
			state.cancelProcessing()
		}
		if !state.uploadStarted {
			// Exact, owned filename only. Glob-based prefix deletion can match
			// another task's files and previously raced in-flight writes.
			if state.filename != "" {
				_ = os.Remove(filepath.Join(h.cfg.TempDir, taskID+"_"+filepath.Base(state.filename)))
			}
			database.DB.Exec("DELETE FROM upload_chunks WHERE task_id = ?", taskID)
			database.DB.Exec("DELETE FROM upload_tasks WHERE id = ?", taskID)
		}
		state.received = nil
		// Preserve the tombstone long enough to reject late HTTP retries.
		// CompareAndDelete ensures an unrelated replacement is never removed.
		if !alreadyCancelled {
			time.AfterFunc(time.Hour, func() { chunkTrackerSync.CompareAndDelete(taskID, state) })
		}
		c.JSON(http.StatusOK, gin.H{"status": "cancelled"})
		return
	}

	// Remote workers own their temporary files and remove them when they stop.
	// Never guess a filesystem path from a client-controlled remote task ID.
	if !tgclient.CancelTask(taskID, username) {
		c.JSON(http.StatusForbidden, gin.H{"error": "forbidden"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "cancelled"})
}

func (h *Handler) handlePostPaste(c *gin.Context) {
	var req PasteRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	username := c.GetString("username")
	isAdmin := c.GetBool("is_admin")
	req.Destination = mapPath(req.Destination, username, isAdmin)

	if isAdmin && isChildAccountPath(req.Destination) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Admin cannot paste to child account directory"})
		return
	}

	tx, err := database.DB.Beginx()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to start transaction"})
		return
	}
	defer tx.Rollback()

	for _, id := range req.ItemIDs {
		var item database.File
		err := tx.Get(&item, "SELECT * FROM files WHERE id = ? AND owner = ?", id, username)
		if err != nil {
			continue
		}

		if item.IsFolder {
			oldPrefix := item.Path + "/" + item.Filename
			if item.Path == "/" {
				oldPrefix = "/" + item.Filename
			}
			if req.Action == "move" && (req.Destination == oldPrefix || strings.HasPrefix(req.Destination, oldPrefix+"/")) {
				continue
			}
		}

		if req.Action == "move" && req.Destination == item.Path {
			continue
		}

		var excludeID int
		if req.Action == "move" {
			excludeID = item.ID
		}
		uniqueName := database.GetUniqueFilename(tx, req.Destination, item.Filename, item.IsFolder, excludeID, username)

		switch req.Action {
		case "move":
			if item.IsFolder {
				oldPrefix := item.Path + "/" + item.Filename
				if item.Path == "/" {
					oldPrefix = "/" + item.Filename
				}
				newPrefix := req.Destination + "/" + uniqueName
				if req.Destination == "/" {
					newPrefix = "/" + uniqueName
				}

				_, err = tx.Exec("UPDATE files SET path = ?, filename = ? WHERE id = ?", req.Destination, uniqueName, id)
				if err != nil {
					c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
					return
				}
				_, err = tx.Exec("UPDATE files SET path = "+database.ConcatPathSQL()+" WHERE (path = ? OR path LIKE ?) AND owner = ?", newPrefix, len(oldPrefix)+1, oldPrefix, oldPrefix+"/%", item.Owner)
				if err != nil {
					c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
					return
				}
			} else {
				_, err = tx.Exec("UPDATE files SET path = ?, filename = ? WHERE id = ?", req.Destination, uniqueName, id)
				if err != nil {
					c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
					return
				}
			}
		case "copy":
			if item.IsFolder {
				_, err = tx.Exec("INSERT INTO files (filename, path, is_folder, owner) VALUES (?, ?, 1, ?)", uniqueName, req.Destination, username)
				if err != nil {
					c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
					return
				}

				oldPrefix := item.Path + "/" + item.Filename
				if item.Path == "/" {
					oldPrefix = "/" + item.Filename
				}
				newPrefix := req.Destination + "/" + uniqueName
				if req.Destination == "/" {
					newPrefix = "/" + uniqueName
				}

				var children []database.File
				err = tx.Select(&children, "SELECT * FROM files WHERE (path = ? OR path LIKE ?) AND owner = ?", oldPrefix, oldPrefix+"/%", item.Owner)
				if err != nil {
					c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
					return
				}

				for _, child := range children {
					newChildPath := newPrefix + child.Path[len(oldPrefix):]
					newChildID, err := database.InsertAndGetID(tx,
						"INSERT INTO files (message_id, filename, path, size, mime_type, is_folder, thumb_path, owner) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
						child.MessageID, child.Filename, newChildPath, child.Size, child.MimeType, child.IsFolder, child.ThumbPath, username)
					if err != nil {
						c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
						return
					}

					if !child.IsFolder {
						_, err = tx.Exec("INSERT INTO file_parts (file_id, part_index, message_id, size) SELECT ?, part_index, message_id, size FROM file_parts WHERE file_id = ?", newChildID, child.ID)
						if err != nil {
							c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
							return
						}
					}
				}
			} else {
				if item.MessageID == nil {
					continue
				}
				newFileID, err := database.InsertAndGetID(tx,
					"INSERT INTO files (message_id, filename, path, size, mime_type, is_folder, thumb_path, owner) VALUES (?, ?, ?, ?, ?, 0, ?, ?)",
					item.MessageID, uniqueName, req.Destination, item.Size, item.MimeType, item.ThumbPath, username)
				if err != nil {
					c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
					return
				}
				_, err = tx.Exec("INSERT INTO file_parts (file_id, part_index, message_id, size) SELECT ?, part_index, message_id, size FROM file_parts WHERE file_id = ?", newFileID, item.ID)
				if err != nil {
					c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
					return
				}
			}
		}
	}

	if err := tx.Commit(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to commit transaction"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "success"})
}

func (h *Handler) handleDeleteFile(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_id"})
		return
	}

	var item database.File
	username := c.GetString("username")
	if err := database.RODB.Get(&item, "SELECT * FROM files WHERE id = ? AND owner = ?", id, username); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		return
	}

	tx, err := database.DB.Beginx()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "db_error"})
		return
	}
	defer tx.Rollback()

	if item.DeletedAt != nil {
		c.JSON(http.StatusOK, gin.H{"status": "moved_to_trash"})
		return
	}
	now := time.Now()
	if item.IsFolder {
		oldPrefix := item.Path + "/" + item.Filename
		if item.Path == "/" {
			oldPrefix = "/" + item.Filename
		}
		if _, err := tx.Exec("UPDATE files SET deleted_at = ? WHERE (path = ? OR path LIKE ?) AND owner = ? AND deleted_at IS NULL", now, oldPrefix, oldPrefix+"/%", item.Owner); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "db_error"})
			return
		}
	}
	deleted, err := tx.Exec("UPDATE files SET deleted_at = ? WHERE id = ? AND owner = ? AND deleted_at IS NULL", now, id, username)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "db_error"})
		return
	}
	affected, err := deleted.RowsAffected()
	if err != nil || affected > 1 {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "db_error"})
		return
	}
	if affected == 1 {
		if err := database.RecordDriveActivity(tx, username, database.DriveTrash, int64(id), item.Filename, item.Path, item.Size); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "db_error"})
			return
		}
	}

	if err := tx.Commit(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "db_error"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "moved_to_trash"})
}

func (h *Handler) handleGetTrashFiles(c *gin.Context) {
	username := c.GetString("username")
	var allFiles []database.File
	err := database.RODB.Select(&allFiles, "SELECT * FROM files WHERE owner = ? AND deleted_at IS NOT NULL ORDER BY deleted_at DESC", username)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	// Filter to only show top-level deleted items (items whose parent folder is NOT deleted)
	deletedFolders := make(map[string]bool)
	for _, f := range allFiles {
		if f.IsFolder {
			fullPath := f.Path + "/" + f.Filename
			if f.Path == "/" {
				fullPath = "/" + f.Filename
			}
			deletedFolders[fullPath] = true
		}
	}

	var topLevelFiles []database.File
	for _, f := range allFiles {
		isSub := false
		if f.Path != "/" {
			parts := strings.Split(strings.TrimPrefix(f.Path, "/"), "/")
			curr := ""
			for _, part := range parts {
				if part == "" {
					continue
				}
				if curr == "" {
					curr = "/" + part
				} else {
					curr = curr + "/" + part
				}
				if deletedFolders[curr] {
					fFullPath := f.Path + "/" + f.Filename
					if f.Path == "/" {
						fFullPath = "/" + f.Filename
					}
					if fFullPath != curr {
						isSub = true
						break
					}
				}
			}
		}
		if !isSub {
			topLevelFiles = append(topLevelFiles, f)
		}
	}

	for i := range topLevelFiles {
		if topLevelFiles[i].ThumbPath != nil {
			if _, err := os.Stat(*topLevelFiles[i].ThumbPath); err == nil {
				topLevelFiles[i].HasThumb = true
			}
		}
	}

	c.JSON(http.StatusOK, gin.H{"files": topLevelFiles})
}

func (h *Handler) handleRestoreFile(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_id"})
		return
	}

	username := c.GetString("username")
	tx, err := database.DB.Beginx()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "db_error"})
		return
	}
	defer tx.Rollback()

	var item database.File
	if err := tx.Get(&item, "SELECT * FROM files WHERE id = ? AND owner = ?", id, username); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		return
	}

	if item.DeletedAt == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "item_not_in_trash"})
		return
	}

	// 1. Ensure parent folders exist
	if item.Path != "/" {
		if err := database.EnsureFoldersExistTx(tx, item.Path, item.Owner); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_recreate_parents"})
			return
		}
	}

	// 2. Handle name collision
	newFilename := database.GetUniqueFilename(tx, item.Path, item.Filename, item.IsFolder, item.ID, item.Owner)

	// 3. Restore item and children (if folder)
	if item.IsFolder {
		oldPrefix := item.Path + "/" + item.Filename
		if item.Path == "/" {
			oldPrefix = "/" + item.Filename
		}

		// Restore children that were deleted at the exact same time as the parent
		// This prevents restoring items that were deleted individually before the folder was deleted.
		if _, err := tx.Exec("UPDATE files SET deleted_at = NULL WHERE (path = ? OR path LIKE ?) AND owner = ? AND deleted_at = ?", oldPrefix, oldPrefix+"/%", item.Owner, item.DeletedAt); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "restore_children_failed"})
			return
		}
	}

	restored, err := tx.Exec("UPDATE files SET deleted_at = NULL, filename = ? WHERE id = ? AND owner = ? AND deleted_at IS NOT NULL", newFilename, id, username)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "restore_failed"})
		return
	}
	if affected, err := restored.RowsAffected(); err != nil || affected != 1 {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "restore_failed"})
		return
	}
	if err := database.RecordDriveActivity(tx, username, database.DriveRestore, int64(id), newFilename, item.Path, item.Size); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "restore_failed"})
		return
	}

	if err := tx.Commit(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "commit_failed"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"status": "restored", "new_filename": newFilename})
}

func (h *Handler) handleEmptyTrash(c *gin.Context) {
	username := c.GetString("username")
	var ids []int
	if err := database.RODB.Select(&ids, "SELECT id FROM files WHERE owner=? AND deleted_at IS NOT NULL", username); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "db_error"})
		return
	}
	if len(ids) == 0 {
		c.JSON(http.StatusOK, gin.H{"status": "trash_already_empty"})
		return
	}
	result, err := database.DeleteOwnedFileIDs(ids, username, true)
	if err != nil {
		if errors.Is(err, database.ErrMigrationReview) {
			c.JSON(http.StatusConflict, gin.H{"error": "legacy_file_requires_review"})
		} else {
			c.JSON(http.StatusConflict, gin.H{"error": "trash_delete_failed"})
		}
		return
	}
	h.cleanupCommittedDeletion(result)
	c.JSON(http.StatusOK, gin.H{"status": "trash_emptied"})
}
func (h *Handler) cleanupCommittedDeletion(result database.CommittedDeletion) {
	for _, p := range result.Thumbnails {
		if database.ThumbnailStillUnreferenced(p) {
			_ = os.Remove(p)
		}
	}
	ids := database.FilterCommittedMessages(result.Messages)
	if len(ids) > 0 {
		if err := tgclient.DeleteMessages(context.Background(), h.cfg, ids); err != nil {
			log.Print("[Trash] committed metadata; remote cleanup incomplete")
		}
	}
}

func (h *Handler) handlePermanentDeleteFile(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_id"})
		return
	}
	var item database.File
	username := c.GetString("username")
	if err = database.RODB.Get(&item, "SELECT * FROM files WHERE id=? AND owner=?", id, username); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "not_found"})
		return
	}
	ids := []int{id}
	if item.IsFolder {
		children, e := database.FolderDescendantIDs(username, database.JoinPath(item.Path, item.Filename))
		if e != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "db_error"})
			return
		}
		ids = append(ids, children...)
	}
	result, e := database.DeleteOwnedFileIDs(ids, username, false)
	if e != nil {
		if errors.Is(e, database.ErrMigrationReview) {
			c.JSON(http.StatusConflict, gin.H{"error": "legacy_file_requires_review"})
		} else {
			c.JSON(http.StatusConflict, gin.H{"error": "permanent_delete_failed"})
		}
		return
	}
	h.cleanupCommittedDeletion(result)
	c.JSON(http.StatusOK, gin.H{"status": "permanently_deleted"})
}

func (h *Handler) handleRenameFile(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_id"})
		return
	}
	newName := strings.TrimSpace(c.PostForm("new_name"))
	if msg := validateEntryName(newName); msg != "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": msg})
		return
	}

	tx, err := database.DB.Beginx()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to start transaction"})
		return
	}
	defer tx.Rollback()

	var item database.File
	username := c.GetString("username")
	err = tx.Get(&item, "SELECT filename, path, is_folder, owner FROM files WHERE id = ? AND owner = ?", id, username)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		return
	}

	if !item.IsFolder {
		oldExt := filepath.Ext(item.Filename)
		newExt := filepath.Ext(newName)
		if oldExt != "" && newExt == "" {
			newName += oldExt
		}
	}

	uniqueName := database.GetUniqueFilename(tx, item.Path, newName, item.IsFolder, id, username)

	if item.IsFolder {
		basePath := item.Path
		oldPrefix := basePath + "/" + item.Filename
		if basePath == "/" {
			oldPrefix = "/" + item.Filename
		}
		newPrefix := basePath + "/" + uniqueName
		if basePath == "/" {
			newPrefix = "/" + uniqueName
		}
		_, err = tx.Exec("UPDATE files SET path = "+database.ConcatPathSQL()+" WHERE (path = ? OR path LIKE ?) AND owner = ?", newPrefix, len(oldPrefix)+1, oldPrefix, oldPrefix+"/%", item.Owner)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
	}

	_, err = tx.Exec("UPDATE files SET filename = ? WHERE id = ? AND owner = ?", uniqueName, id, username)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	if !item.IsFolder {
		newMime := mime.TypeByExtension(filepath.Ext(uniqueName))
		if newMime != "" {
			tx.Exec("UPDATE files SET mime_type = ? WHERE id = ?", newMime, id)
		}
	}

	if uniqueName != item.Filename {
		if err := database.RecordDriveActivity(tx, username, database.DriveRename, int64(id), uniqueName, item.Path, 0); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "rename_failed"})
			return
		}
	}
	if err := tx.Commit(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to commit transaction"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "renamed", "new_name": uniqueName})
}

func (h *Handler) handleGetThumb(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.AbortWithStatus(http.StatusBadRequest)
		return
	}
	var item database.File
	username := c.GetString("username")
	if err := database.RODB.Get(&item, "SELECT path, thumb_path FROM files WHERE id = ? AND owner = ?", id, username); err != nil || item.ThumbPath == nil {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	c.File(*item.ThumbPath)
}

func (h *Handler) handleStreamFile(c *gin.Context) {
	h.streamOwnedMedia(c, tgclient.ServeTelegramFile)
}

func (h *Handler) handleDownloadFile(c *gin.Context) {
	ownerMediaHeaders(c)
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_id"})
		return
	}
	var item database.File
	username := c.GetString("username")
	if err := database.RODB.Get(&item, "SELECT * FROM files WHERE id = ? AND owner = ?", id, username); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Not found"})
		return
	}

	c.Header("Content-Disposition", publicShareAttachment(item.Filename))
	c.SetCookie("dl_started", "1", 15, "/", "", false, false)
	serveMediaResponse(c, item, h.cfg, tgclient.ServeTelegramFile)
}

func (h *Handler) handleGetProgress(c *gin.Context) {
	taskID := c.Param("task_id")
	if remoteWorkerID(taskID) && !h.ownsWorkerTask(c, taskID) {
		c.JSON(404, gin.H{"error": "not_found"})
		return
	}
	username := c.GetString("username")

	task := tgclient.GetTask(taskID)
	// Only the account that started a task may read its progress: task IDs are
	// client-chosen, so without this check any user could read another
	// account's filenames, sizes and progress.
	if task == nil || task.Owner != username || (task.GoogleImport != nil && !ownsGoogleTask(c, task)) {
		c.JSON(http.StatusNotFound, gin.H{"error": "not_found"})
		return
	}
	c.JSON(http.StatusOK, task)
}

func (h *Handler) handleGetUploadCheck(c *gin.Context) {
	taskID := c.Param("task_id")
	username := c.GetString("username")

	var task struct {
		ID       string `db:"id"`
		Filename string `db:"filename"`
	}
	if !validUploadTaskID(taskID) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_task_id"})
		return
	}
	if rejectLegacyUpload(c, taskID, username) {
		return
	}

	err := database.DB.Get(&task, "SELECT id, filename FROM upload_tasks WHERE id = ? AND owner = ?", taskID, username)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"chunks": []int{}})
		return
	}

	// A stale receipt is not usable if the temporary file was cleaned up.
	if _, err := os.Stat(filepath.Join(h.cfg.TempDir, taskID+"_"+filepath.Base(task.Filename))); err != nil {
		c.JSON(http.StatusOK, gin.H{"chunks": []int{}})
		return
	}
	chunks := []int{}
	if err := database.DB.Select(&chunks, "SELECT chunk_index FROM upload_chunks WHERE task_id = ? ORDER BY chunk_index ASC", taskID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_read_receipts"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"chunks": chunks})
}

func (h *Handler) handlePostCheckExists(c *gin.Context) {
	path := c.PostForm("path")
	filenamesStr := c.PostForm("filenames")
	if filenamesStr == "" {
		c.JSON(http.StatusOK, gin.H{"existing": []string{}})
		return
	}
	filenames := strings.Split(filenamesStr, "|")
	username := c.GetString("username")
	isAdmin := c.GetBool("is_admin")
	dbPath := mapPath(path, username, isAdmin)

	existing := make([]string, 0)
	for _, fn := range filenames {
		var count int
		err := database.RODB.Get(&count, "SELECT COUNT(*) FROM files WHERE path = ? AND filename = ? AND is_folder = 0 AND owner = ? AND deleted_at IS NULL", dbPath, fn, username)
		if err == nil && count > 0 {
			existing = append(existing, fn)
		}
	}
	c.JSON(http.StatusOK, gin.H{"existing": existing})
}

func (h *Handler) handleWebSocket(c *gin.Context) {
	username := c.GetString("username")
	ws.HandleWebSocket(c.Writer, c.Request, username)
}

func (h *Handler) authenticatePublicAPI(c *gin.Context) (string, bool, error) {
	if database.GetSetting("upload_api_enabled") != "true" {
		return "", false, fmt.Errorf("Upload API is disabled")
	}

	authHeader := c.GetHeader("Authorization")
	if authHeader == "" || !strings.HasPrefix(authHeader, "Bearer ") {
		return "", false, fmt.Errorf("Invalid or missing Authorization header")
	}
	token := strings.TrimPrefix(authHeader, "Bearer ")

	adminKey := database.GetSetting("upload_api_key")
	if token == adminKey && adminKey != "" {
		return database.GetSetting("admin_username"), true, nil
	}

	var userStatus struct {
		Username    string `db:"username"`
		Enabled     int    `db:"api_enabled"`
		ForceChange int    `db:"force_password_change"`
	}
	err := database.RODB.Get(&userStatus, "SELECT username, api_enabled, force_password_change FROM child_accounts WHERE api_key = ?", token)
	if err != nil || userStatus.Username == "" {
		return "", false, fmt.Errorf("Invalid API key")
	}
	if userStatus.Enabled == 0 {
		return "", false, fmt.Errorf("API is disabled for this account")
	}
	if userStatus.ForceChange == 1 {
		return "", false, fmt.Errorf("Password change required via web interface before using API")
	}

	return userStatus.Username, false, nil
}

func (h *Handler) handlePublicUploadAPI(c *gin.Context) {
	username, isAdmin, err := h.authenticatePublicAPI(c)
	if err != nil {
		if strings.Contains(err.Error(), "Authorization") || strings.Contains(err.Error(), "key") {
			c.JSON(http.StatusUnauthorized, gin.H{"error": err.Error()})
		} else if strings.Contains(err.Error(), "disabled") || strings.Contains(err.Error(), "required") {
			c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		} else {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		}
		return
	}

	file, header, err := c.Request.FormFile("file")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "No file provided"})
		return
	}
	defer file.Close()

	filename := filepath.Base(header.Filename)
	path := c.PostForm("path")
	if path == "" {
		path = "/"
	}

	dbPath := mapPath(path, username, isAdmin)

	if isAdmin && isChildAccountPath(dbPath) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Admin cannot upload to child account directory"})
		return
	}
	shareMode := c.PostForm("share")

	taskID := uuid.New().String()
	os.MkdirAll(h.cfg.TempDir, os.ModePerm)
	tempFilePath := filepath.Join(h.cfg.TempDir, taskID+"_"+filename)

	out, err := os.OpenFile(tempFilePath, os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to save file"})
		return
	}
	_, err = io.Copy(out, file)
	out.Close()
	if err != nil {
		os.Remove(tempFilePath)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to write file"})
		return
	}

	mimeType := header.Header.Get("Content-Type")
	// Browsers often send wrong or generic MIME types; fallback using extension.
	if mimeType == "" || mimeType == "application/octet-stream" {
		if ext := filepath.Ext(filename); ext != "" {
			if detected := mime.TypeByExtension(ext); detected != "" {
				mimeType = detected
			}
		}
	}
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}

	async := c.PostForm("async") == "true"
	overwrite := c.PostForm("overwrite") == "true"

	if async {
		origin := getRequestOrigin(c)

		var fileSize int64
		if stat, err := os.Stat(tempFilePath); err == nil {
			fileSize = stat.Size()
		}
		tgclient.UpdateTaskWithFile(taskID, "processing", 0, "uploading_to_telegram", filename, username, fileSize, 0)

		child, finish, ok := writers.Fork(c.Request.Context(), writers.Upload)
		if !ok {
			os.Remove(tempFilePath)
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "writer_admission_fenced"})
			return
		}
		go func() {
			defer finish()
			defer os.Remove(tempFilePath)
			fileID, finalName, err := tgclient.ProcessCompleteUploadSync(child, tempFilePath, filename, dbPath, mimeType, taskID, h.cfg, overwrite, username)
			if err == nil {
				if shareMode == "public" || shareMode == "folder" {
					h.publicShareItem(origin, fileID, shareMode, dbPath, username, make(gin.H))
				}
				tgclient.UpdateTaskWithFileID(taskID, "done", 100, "", fileID, finalName, username)
			} else {
				tgclient.UpdateTask(taskID, "error", 0, "upload_failed: "+err.Error(), username)
			}
		}()

		c.JSON(http.StatusOK, gin.H{
			"status":   "processing",
			"task_id":  taskID,
			"filename": filename,
			"path":     path,
		})
		return
	}

	defer os.Remove(tempFilePath)
	fileID, finalName, err := tgclient.ProcessCompleteUploadSync(context.WithoutCancel(c.Request.Context()), tempFilePath, filename, dbPath, mimeType, taskID, h.cfg, overwrite, username)
	if err != nil {
		tgclient.UpdateTask(taskID, "error", 0, "upload_failed: "+err.Error(), username)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Upload failed: " + err.Error()})
		return
	}

	resp := gin.H{
		"status":   "done",
		"filename": finalName,
		"path":     path,
		"file_id":  fileID,
	}

	if shareMode == "public" || shareMode == "folder" {
		h.publicShareItem(getRequestOrigin(c), fileID, shareMode, dbPath, username, resp)
	}

	tgclient.UpdateTaskWithFileID(taskID, "done", 100, "", fileID, finalName, username)
	c.JSON(http.StatusOK, resp)
}

type PublicRemoteUploadRequest struct {
	URL       string      `json:"url"`
	Path      string      `json:"path"`
	Share     interface{} `json:"share"`
	Overwrite bool        `json:"overwrite"`
	Async     bool        `json:"async"`
}

func (h *Handler) handlePublicRemoteUploadAPI(c *gin.Context) {
	username, isAdmin, err := h.authenticatePublicAPI(c)
	if err != nil {
		if strings.Contains(err.Error(), "Authorization") || strings.Contains(err.Error(), "key") {
			c.JSON(http.StatusUnauthorized, gin.H{"error": err.Error()})
		} else if strings.Contains(err.Error(), "disabled") || strings.Contains(err.Error(), "required") {
			c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		} else {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		}
		return
	}

	var req PublicRemoteUploadRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body"})
		return
	}

	if req.URL == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "url is required"})
		return
	}

	parsedURL, parseErr := url.ParseRequestURI(req.URL)
	if parseErr != nil || (parsedURL.Scheme != "http" && parsedURL.Scheme != "https") || !utils.ValidRemoteHTTPURL(req.URL) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_url"})
		return
	}

	if utils.IsPrivateIP(req.URL) {
		c.JSON(http.StatusForbidden, gin.H{"error": "forbidden_url"})
		return
	}

	dbPath := mapPath(req.Path, username, isAdmin)
	if isAdmin && isChildAccountPath(dbPath) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Admin cannot upload to child account directory"})
		return
	}

	taskID := uuid.New().String()
	shareMode := ""
	if s, ok := req.Share.(string); ok {
		shareMode = s
	} else if b, ok := req.Share.(bool); ok && b {
		shareMode = "public"
	}

	if req.Async {
		origin := getRequestOrigin(c)

		// Initialize task in memory
		filename := filepath.Base(req.URL)
		if idx := strings.Index(filename, "?"); idx != -1 {
			filename = filename[:idx]
		}
		tgclient.UpdateTaskWithFile(taskID, "processing", 0, "remote_download_queued", filename, username, 0, 0)

		child, finish, ok := writers.Fork(c.Request.Context(), writers.Upload)
		if !ok {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "writer_admission_fenced"})
			return
		}
		go func() {
			defer finish()
			fileID, finalName, err := tgclient.ProcessRemoteUploadSync(child, req.URL, dbPath, taskID, h.cfg, req.Overwrite, username)
			if err == nil {
				if shareMode == "public" || shareMode == "folder" {
					h.publicShareItem(origin, fileID, shareMode, dbPath, username, make(gin.H))
				}
				tgclient.UpdateTaskWithFileID(taskID, "done", 100, "", fileID, finalName, username)
			} else {
				tgclient.UpdateTask(taskID, "error", 0, "upload_failed: "+err.Error(), username)
			}
		}()
		c.JSON(http.StatusOK, gin.H{
			"status":  "processing",
			"task_id": taskID,
		})
		return
	}

	fileID, finalName, err := tgclient.ProcessRemoteUploadSync(context.WithoutCancel(c.Request.Context()), req.URL, dbPath, taskID, h.cfg, req.Overwrite, username)
	if err != nil {
		tgclient.UpdateTask(taskID, "error", 0, "upload_failed: "+err.Error(), username)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Remote upload failed: " + err.Error()})
		return
	}

	resp := gin.H{
		"status":   "done",
		"filename": finalName,
		"path":     req.Path,
		"file_id":  fileID,
	}

	if shareMode == "public" || shareMode == "folder" {
		h.publicShareItem(getRequestOrigin(c), fileID, shareMode, dbPath, username, resp)
	}

	tgclient.UpdateTaskWithFileID(taskID, "done", 100, "", fileID, finalName, username)
	c.JSON(http.StatusOK, resp)
}

func (h *Handler) handleGetPublicTaskStatusAPI(c *gin.Context) {
	username, _, err := h.authenticatePublicAPI(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": err.Error()})
		return
	}

	taskID := c.Param("task_id")
	if remoteWorkerID(taskID) {
		c.JSON(404, gin.H{"error": "not_found"})
		return
	}
	task := tgclient.GetTask(taskID)
	if task == nil || task.Owner != username || task.GoogleImport != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Task not found"})
		return
	}

	// Enrich if done
	if task.Status == "done" && task.FileID != 0 {
		var file database.File
		err := database.RODB.Get(&file, "SELECT * FROM files WHERE id = ?", task.FileID)
		if err == nil {
			resp := gin.H{
				"status":   "done",
				"file_id":  task.FileID,
				"filename": file.Filename,
				"path":     file.Path,
			}

			if file.ShareToken != nil {
				origin := getRequestOrigin(c)
				resp["share_token"] = *file.ShareToken
				resp["share_link"] = origin + "/s/" + *file.ShareToken
				if !file.IsFolder {
					resp["direct_link"] = origin + "/dl/" + utils.GenerateDirectToken(*file.ShareToken)
				}
			}
			c.JSON(http.StatusOK, resp)
			return
		}
	}

	c.JSON(http.StatusOK, task)
}

func (h *Handler) handleDeletePublicTaskAPI(c *gin.Context) {
	username, _, err := h.authenticatePublicAPI(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": err.Error()})
		return
	}

	taskID := c.Param("task_id")
	if remoteWorkerID(taskID) {
		c.JSON(404, gin.H{"error": "task_not_found"})
		return
	}
	if task := tgclient.GetTask(taskID); task != nil && task.GoogleImport != nil {
		c.JSON(404, gin.H{"error": "task_not_found"})
		return
	}
	if rejectLegacyUpload(c, taskID, username) {
		return
	}

	if tgclient.CancelTask(taskID, username) {
		c.JSON(http.StatusOK, gin.H{"status": "cancelled"})
	} else {
		c.JSON(http.StatusNotFound, gin.H{"error": "Task not found or already completed"})
	}
}

func (h *Handler) publicShareItem(origin string, fileID int64, shareMode, dbPath, username string, resp gin.H) {
	targetID := fileID
	actualShareMode := shareMode

	if shareMode == "folder" {
		userHome := "/" + username
		// Prevent sharing system root or user home folder automatically
		if dbPath != "/" && dbPath != userHome && dbPath != "." && dbPath != "" {
			var parent struct {
				ID int64 `db:"id"`
			}
			parentPath := path.Dir(dbPath)
			parentName := path.Base(dbPath)
			err := database.RODB.Get(&parent, "SELECT id FROM files WHERE path = ? AND filename = ? AND is_folder = 1 AND owner = ? AND deleted_at IS NULL", parentPath, parentName, username)
			if err == nil {
				targetID = parent.ID
			} else {
				actualShareMode = "public"
			}
		} else {
			actualShareMode = "public"
		}
	}

	shareToken := uuid.New().String()
	_, err := database.DB.Exec("UPDATE files SET share_token = ?, share_password = NULL, share_views = 0, share_downloads = 0 WHERE id = ?", shareToken, targetID)
	if err != nil {
		fmt.Printf("[PublicAPI] Failed to update share token: %v\n", err)
		return
	}

	resp["share_token"] = shareToken
	resp["share_link"] = origin + "/s/" + shareToken
	if actualShareMode != "folder" {
		resp["direct_link"] = origin + "/dl/" + utils.GenerateDirectToken(shareToken)
	}
}

type PublicShareRequest struct {
	Path string `json:"path"`
}

func (h *Handler) handlePublicShareAPI(c *gin.Context) {
	username, isAdmin, err := h.authenticatePublicAPI(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": err.Error()})
		return
	}

	var req PublicShareRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body"})
		return
	}

	if req.Path == "" || req.Path == "/" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid path"})
		return
	}

	fullPath := mapPath(req.Path, username, isAdmin)
	dbPath := path.Dir(fullPath)
	filename := path.Base(fullPath)

	var item struct {
		ID       int64 `db:"id"`
		IsFolder bool  `db:"is_folder"`
	}
	err = database.RODB.Get(&item, "SELECT id, is_folder FROM files WHERE path = ? AND filename = ? AND owner = ?", dbPath, filename, username)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Item not found"})
		return
	}

	shareMode := "public"
	if item.IsFolder {
		shareMode = "folder"
	}

	resp := gin.H{"status": "done"}
	h.publicShareItem(getRequestOrigin(c), item.ID, shareMode, dbPath, username, resp)
	c.JSON(http.StatusOK, resp)
}

func (h *Handler) handleDownloadFolder(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_id"})
		return
	}
	var folder database.File
	username := c.GetString("username")
	if err := database.RODB.Get(&folder, "SELECT * FROM files WHERE id = ? AND owner = ? AND deleted_at IS NULL", id, username); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Folder not found"})
		return
	}
	if !folder.IsFolder {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Not a folder"})
		return
	}

	zipName := folder.Filename + ".zip"
	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, zipName))
	c.Header("Content-Type", "application/zip")
	c.Header("X-Accel-Buffering", "no")
	c.SetCookie("dl_started", "1", 15, "/", "", false, false)

	folderPrefix := folder.Path + "/" + folder.Filename
	if folder.Path == "/" {
		folderPrefix = "/" + folder.Filename
	}

	var allItems []database.File
	err = database.RODB.Select(&allItems,
		"SELECT * FROM files WHERE (path = ? OR path LIKE ?) AND owner = ? AND deleted_at IS NULL AND (is_folder = 1 OR message_id IS NOT NULL)",
		folderPrefix, folderPrefix+"/%", username)
	if err != nil {
		return
	}

	zw := zip.NewWriter(c.Writer)
	defer zw.Close()

	getZipPath := func(item database.File) string {
		itemFullPath := item.Path + "/" + item.Filename
		if item.Path == "/" {
			itemFullPath = "/" + item.Filename
		}
		parentPrefix := folder.Path
		if parentPrefix == "/" {
			return strings.TrimPrefix(itemFullPath, "/")
		}
		return strings.TrimPrefix(strings.TrimPrefix(itemFullPath, parentPrefix), "/")
	}

	for _, item := range allItems {
		zipPath := getZipPath(item)
		if item.IsFolder {
			if !strings.HasSuffix(zipPath, "/") {
				zipPath += "/"
			}
			_, _ = zw.Create(zipPath)
		} else {
			header := &zip.FileHeader{
				Name:   zipPath,
				Method: zip.Deflate,
			}
			header.Modified = item.CreatedAt

			writer, err := zw.CreateHeader(header)
			if err != nil {
				continue
			}

			reader, err := tgclient.GetTelegramFileReader(c.Request.Context(), item, h.cfg)
			if err != nil {
				continue
			}

			_, _ = io.Copy(writer, reader)
			reader.Close()

			if flusher, ok := c.Writer.(http.Flusher); ok {
				flusher.Flush()
			}
		}
	}
}

func (h *Handler) handleDownloadBulk(c *gin.Context) {
	var req struct {
		IDs []int `json:"ids"`
	}

	// Nhận cả hai dạng:
	//   - JSON  {ids:[1,2,3]}  (fetch cũ)
	//   - form  ids=1,2,3      (POST từ <form> ẩn — để trình duyệt tải streaming,
	//                          không gom cả ZIP vào RAM như Blob)
	if c.ContentType() == "application/x-www-form-urlencoded" || c.ContentType() == "multipart/form-data" {
		raw := c.PostForm("ids")
		for _, part := range strings.Split(raw, ",") {
			if id, err := strconv.Atoi(strings.TrimSpace(part)); err == nil {
				req.IDs = append(req.IDs, id)
			}
		}
		if len(req.IDs) == 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "missing or invalid ids"})
			return
		}
	} else if err := c.ShouldBindJSON(&req); err != nil || len(req.IDs) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "missing or invalid ids"})
		return
	}
	if len(req.IDs) > 500 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "too many items"})
		return
	}

	username := c.GetString("username")

	type zipEntry struct {
		zipPath string
		file    database.File
	}
	var entries []zipEntry
	seenPaths := make(map[string]bool)

	for _, id := range req.IDs {
		var item database.File
		if err := database.RODB.Get(&item, "SELECT * FROM files WHERE id = ? AND owner = ? AND deleted_at IS NULL", id, username); err != nil {
			continue
		}

		if item.IsFolder {
			folderPrefix := item.Path + "/" + item.Filename
			if item.Path == "/" {
				folderPrefix = "/" + item.Filename
			}

			var allItems []database.File
			if err := database.RODB.Select(&allItems,
				"SELECT * FROM files WHERE (path = ? OR path LIKE ?) AND owner = ? AND deleted_at IS NULL AND (is_folder = 1 OR message_id IS NOT NULL)",
				folderPrefix, folderPrefix+"/%", username); err != nil {
				continue
			}

			for _, child := range allItems {
				childFullPath := child.Path + "/" + child.Filename
				if child.Path == "/" {
					childFullPath = "/" + child.Filename
				}
				parentPrefix := item.Path
				var zipPath string
				if parentPrefix == "/" {
					zipPath = strings.TrimPrefix(childFullPath, "/")
				} else {
					zipPath = strings.TrimPrefix(strings.TrimPrefix(childFullPath, parentPrefix), "/")
				}
				if seenPaths[zipPath] {
					continue
				}
				seenPaths[zipPath] = true
				entries = append(entries, zipEntry{zipPath: zipPath, file: child})
			}
		} else {
			zipPath := item.Filename
			if seenPaths[zipPath] {
				continue
			}
			seenPaths[zipPath] = true
			entries = append(entries, zipEntry{zipPath: zipPath, file: item})
		}
	}

	if len(entries) == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "no files found"})
		return
	}

	c.Header("Content-Disposition", `attachment; filename="download.zip"`)
	c.Header("Content-Type", "application/zip")
	c.Header("X-Accel-Buffering", "no")
	c.SetCookie("dl_started", "1", 15, "/", "", false, false)

	zw := zip.NewWriter(c.Writer)
	defer zw.Close()

	for _, entry := range entries {
		if entry.file.IsFolder {
			zipDir := entry.zipPath
			if !strings.HasSuffix(zipDir, "/") {
				zipDir += "/"
			}
			_, _ = zw.Create(zipDir)
		} else {
			header := &zip.FileHeader{
				Name:   entry.zipPath,
				Method: zip.Deflate,
			}
			header.Modified = entry.file.CreatedAt

			writer, err := zw.CreateHeader(header)
			if err != nil {
				continue
			}

			reader, err := tgclient.GetTelegramFileReader(c.Request.Context(), entry.file, h.cfg)
			if err != nil {
				continue
			}

			_, _ = io.Copy(writer, reader)
			reader.Close()

			if flusher, ok := c.Writer.(http.Flusher); ok {
				flusher.Flush()
			}
		}
	}
}
