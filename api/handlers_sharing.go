package api

import (
	"archive/zip"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"telecloud/database"
	"telecloud/tgclient"
	"telecloud/utils"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
)

const shareSessionTTL = 24 * time.Hour

// checkShareAuth returns true if either the share has no password or the
// request carries a still-valid share_sessions row referenced by the cookie.
// The bcrypt hash itself is never sent to the client.
// shareExpired báo link chia sẻ đã hết hạn chưa.
//
// NULL/zero = KHÔNG hết hạn. Đây là mặc định để mọi link tạo trước khi có tính
// năng này vẫn hoạt động y như cũ — nâng cấp không được làm chết link cũ.
func shareExpired(item database.File) bool {
	if item.ShareExpiresAt == nil || item.ShareExpiresAt.IsZero() {
		return false
	}
	return time.Now().After(*item.ShareExpiresAt)
}

// rejectIfShareExpired trả 410 Gone (khác 404: link CÓ tồn tại nhưng đã hết hạn,
// để người dùng hiểu vì sao không mở được) và trả về true khi đã chặn.
func rejectIfShareExpired(c *gin.Context, item database.File) bool {
	if !shareExpired(item) {
		return false
	}
	c.JSON(http.StatusGone, gin.H{"error": "share_expired"})
	return true
}

func (h *Handler) checkShareAuth(c *gin.Context, item database.File) bool {
	if item.SharePassword == nil || *item.SharePassword == "" {
		return true
	}
	token := c.Param("token")
	authCookie, err := c.Cookie("share_auth_" + token)
	if err != nil || authCookie == "" {
		return false
	}
	var expiresAt time.Time
	err = database.RODB.Get(&expiresAt,
		"SELECT expires_at FROM share_sessions WHERE token = ? AND share_token = ?",
		authCookie, token)
	if err != nil {
		return false
	}
	if time.Now().After(expiresAt) {
		database.DB.Exec("DELETE FROM share_sessions WHERE token = ?", authCookie)
		return false
	}
	return true
}

func (h *Handler) handleVerifySharePassword(c *gin.Context) {
	publicShareHeaders(c)
	token := c.Param("token")
	password := c.PostForm("password")

	var item database.File
	if err := database.RODB.Get(&item, "SELECT share_password, share_expires_at FROM files WHERE share_token = ? AND deleted_at IS NULL AND (is_folder=true OR COALESCE(message_id,0)>0)", token); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "not_found"})
		return
	}
	if rejectIfShareExpired(c, item) {
		return
	}

	if item.SharePassword == nil || *item.SharePassword == "" {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
		return
	}

	if err := bcrypt.CompareHashAndPassword([]byte(*item.SharePassword), []byte(password)); err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "incorrect_password"})
		return
	}

	// Mint a single-purpose, opaque session token. The bcrypt hash never
	// leaves the server, so an attacker who somehow obtains the password
	// hash from the DB still cannot forge a cookie.
	sessionToken := utils.GenerateRandomString(32)
	if sessionToken == "" {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "token_generation_failed"})
		return
	}
	expiresAt := time.Now().Add(shareSessionTTL)
	if _, err := database.DB.Exec(
		"INSERT INTO share_sessions (token, share_token, expires_at) VALUES (?, ?, ?)",
		sessionToken, token, expiresAt,
	); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "session_create_failed"})
		return
	}
	c.SetCookie("share_auth_"+token, sessionToken, int(shareSessionTTL.Seconds()), "/", "", isSecure(), true)
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

func (h *Handler) handleGetSharedFile(c *gin.Context) {
	token := c.Param("token")
	var item database.File
	if err := database.RODB.Get(&item, "SELECT id, filename, size, created_at, thumb_path, is_folder, path, share_password, share_views, share_downloads, share_expires_at FROM files WHERE share_token = ? AND deleted_at IS NULL AND (is_folder = 1 OR message_id IS NOT NULL)", token); err != nil {
		c.HTML(http.StatusNotFound, "error.html", gin.H{
			"error_message": "File not found or link has been revoked.",
			"version":       h.cfg.Version,
		})
		return
	}
	if shareExpired(item) {
		c.HTML(http.StatusGone, "error.html", gin.H{
			"error_message": "This share link has expired.",
			"version":       h.cfg.Version,
		})
		return
	}

	if !h.checkShareAuth(c, item) {
		c.HTML(http.StatusOK, "share_login.html", gin.H{
			"filename": item.Filename,
			"token":    token,
			"version":  h.cfg.Version,
		})
		return
	}

	// Increment views count
	database.DB.Exec("UPDATE files SET share_views = share_views + 1 WHERE id = ?", item.ID)
	item.ShareViews++ // Update in-memory struct for template rendering

	if item.IsFolder {
		c.HTML(http.StatusOK, "share_folder.html", gin.H{
			"filename":        item.Filename,
			"created_at":      item.CreatedAt.Format("2006-01-02 15:04:05"),
			"token":           token,
			"version":         h.cfg.Version,
			"share_views":     item.ShareViews,
			"share_downloads": item.ShareDownloads,
		})
		return
	}

	hasThumb := false
	if item.ThumbPath != nil {
		if _, err := os.Stat(*item.ThumbPath); err == nil {
			hasThumb = true
		}
	}

	c.HTML(http.StatusOK, "share.html", gin.H{
		"id":              item.ID,
		"filename":        item.Filename,
		"size":            item.Size,
		"formatted_size":  formatBytes(item.Size),
		"created_at":      item.CreatedAt.Format("2006-01-02 15:04:05"),
		"token":           token,
		"has_thumb":       hasThumb,
		"version":         h.cfg.Version,
		"share_views":     item.ShareViews,
		"share_downloads": item.ShareDownloads,
	})
}

var sharedFolderLikeEscaper = strings.NewReplacer("!", "!!", "%", "!%", "_", "!_")

func sharedFolderDescendants(prefix string) string {
	return sharedFolderLikeEscaper.Replace(prefix) + "/%"
}

func (h *Handler) handleGetSharedFolderFiles(c *gin.Context) {
	publicShareHeaders(c)
	token := c.Param("token")
	var item database.File
	if err := database.RODB.Get(&item, "SELECT filename, path, owner, is_folder, share_password, share_expires_at FROM files WHERE share_token = ? AND deleted_at IS NULL", token); err != nil || !item.IsFolder {
		c.JSON(http.StatusNotFound, gin.H{"error": "Folder not found"})
		return
	}
	if rejectIfShareExpired(c, item) {
		return
	}

	if !h.checkShareAuth(c, item) {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "password_required"})
		return
	}

	targetPath, ok := sharedFolderPath(item, c.Query("path"))
	if !ok {
		c.JSON(http.StatusForbidden, gin.H{"error": "path outside share scope"})
		return
	}

	var rows []publicSharedFileRow
	err := database.RODB.Select(&rows, "SELECT id, filename, COALESCE(size,0) AS size, created_at, is_folder, mime_type, thumb_path FROM files WHERE owner = ? AND path = ? AND deleted_at IS NULL AND (is_folder = ? OR COALESCE(message_id,0)>0) ORDER BY is_folder DESC, id DESC", item.Owner, targetPath, true)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "shared_folder_list_failed"})
		return
	}
	_, totalSize, err := sharedFolderStats(item.Owner, targetPath)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "shared_folder_size_failed"})
		return
	}
	files := make([]publicSharedFile, 0, len(rows))
	for _, row := range rows {
		if validateEntryName(row.Filename) != "" {
			continue
		}
		_, hasThumb := h.publicShareThumb(row.ThumbPath)
		files = append(files, publicSharedFile{ID: row.ID, Filename: row.Filename, Size: row.Size, CreatedAt: row.CreatedAt.UTC(), IsFolder: row.IsFolder, MimeType: row.MimeType, HasThumb: !row.IsFolder && hasThumb})
	}
	c.JSON(http.StatusOK, gin.H{"name": item.Filename, "is_folder": true, "files": files, "total_size": totalSize})
}

// handleGetSharedFileMeta returns JSON metadata for a public share link so the
// SPA can tell a single-file share from a folder share without downloading it.
func (h *Handler) handleGetSharedFileMeta(c *gin.Context) {
	publicShareHeaders(c)
	token := c.Param("token")
	var item database.File
	if err := database.RODB.Get(&item, "SELECT filename, size, mime_type, is_folder, thumb_path, share_password, share_expires_at FROM files WHERE share_token = ? AND deleted_at IS NULL AND (is_folder = true OR COALESCE(message_id,0)>0)", token); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "not_found"})
		return
	}
	if rejectIfShareExpired(c, item) {
		return
	}

	if !h.checkShareAuth(c, item) {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "password_required"})
		return
	}

	_, hasThumb := h.publicShareThumb(item.ThumbPath)
	c.JSON(http.StatusOK, gin.H{
		"filename":  item.Filename,
		"size":      item.Size,
		"mime_type": item.MimeType,
		"is_folder": item.IsFolder,
		"has_thumb": !item.IsFolder && hasThumb,
	})
}

func (h *Handler) handleDownloadSharedFolderZip(c *gin.Context) {
	publicShareHeaders(c)
	token := c.Param("token")
	var item database.File
	if err := database.RODB.Get(&item, "SELECT id, filename, path, owner, is_folder, share_password, share_expires_at FROM files WHERE share_token = ? AND deleted_at IS NULL", token); err != nil || !item.IsFolder {
		c.JSON(http.StatusNotFound, gin.H{"error": "Folder not found"})
		return
	}
	if rejectIfShareExpired(c, item) {
		return
	}

	if !h.checkShareAuth(c, item) {
		c.AbortWithStatus(http.StatusForbidden)
		return
	}

	selectedPrefix, ok := sharedFolderPath(item, c.Query("path"))
	if !ok {
		c.JSON(http.StatusForbidden, gin.H{"error": "path outside share scope"})
		return
	}
	zipRootName := path.Base(selectedPrefix)
	descendants := sharedFolderDescendants(selectedPrefix)

	fileCount, _, statsErr := sharedFolderStats(item.Owner, selectedPrefix)
	if statsErr != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "count query failed"})
		return
	}
	if fileCount > 10000 {
		log.Printf("[ShareZip] rejected: %d files exceeds 10000 limit", fileCount)
		c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": fmt.Sprintf("folder contains %d files (max 10000)", fileCount)})
		return
	}

	var allItems []database.File
	if err := database.RODB.Select(&allItems,
		"SELECT id, filename, path, size, created_at, is_folder, mime_type, message_id FROM files WHERE owner = ? AND (path = ? OR path LIKE ? ESCAPE '!') AND deleted_at IS NULL AND (is_folder = ? OR COALESCE(message_id,0)>0)",
		item.Owner, selectedPrefix, descendants, true); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "query failed"})
		return
	}

	zipName := zipRootName + ".zip"
	c.Header("Content-Disposition", publicShareAttachment(zipName))
	c.Header("Content-Type", "application/zip")
	c.Header("X-Accel-Buffering", "no")
	c.SetCookie("dl_started", "1", 15, "/", "", false, false)

	zw := zip.NewWriter(c.Writer)
	defer zw.Close()

	for _, f := range allItems {
		zipPath, ok := sharedFolderZipPath(selectedPrefix, f)
		if !ok {
			continue
		}
		if f.IsFolder {
			if !strings.HasSuffix(zipPath, "/") {
				zipPath += "/"
			}
			_, _ = zw.Create(zipPath)
		} else {
			header := &zip.FileHeader{
				Name:   zipPath,
				Method: zip.Deflate,
			}
			header.Modified = f.CreatedAt

			writer, err := zw.CreateHeader(header)
			if err != nil {
				continue
			}

			reader, err := tgclient.GetTelegramFileReader(c.Request.Context(), f, h.cfg)
			if err != nil {
				log.Print("[ShareZip] skipped a file: storage read failed")
				continue
			}

			_, _ = io.Copy(writer, reader)
			reader.Close()

			if flusher, ok := c.Writer.(http.Flusher); ok {
				flusher.Flush()
			}
		}
	}

	database.DB.Exec("UPDATE files SET share_downloads = share_downloads + 1 WHERE share_token = ? AND deleted_at IS NULL", token)
}

func (h *Handler) handleStreamSharedFile(c *gin.Context) {
	publicShareHeaders(c)
	token := c.Param("token")
	var item database.File
	if err := database.RODB.Get(&item, "SELECT * FROM files WHERE share_token = ? AND deleted_at IS NULL", token); err != nil || !sharedCommittedFile(item) {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	if shareExpired(item) {
		c.AbortWithStatus(http.StatusGone)
		return
	}

	if !h.checkShareAuth(c, item) {
		c.AbortWithStatus(http.StatusForbidden)
		return
	}

	publicShareStreamSecurity(c, item)
	serveMediaResponse(c, item, h.cfg, tgclient.ServeTelegramFile)

}

func (h *Handler) handleDownloadSharedFile(c *gin.Context) {
	publicShareHeaders(c)
	token := c.Param("token")
	var item database.File
	if err := database.RODB.Get(&item, "SELECT * FROM files WHERE share_token = ? AND deleted_at IS NULL", token); err != nil || !sharedCommittedFile(item) {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	if shareExpired(item) {
		c.AbortWithStatus(http.StatusGone)
		return
	}

	if !h.checkShareAuth(c, item) {
		c.AbortWithStatus(http.StatusForbidden)
		return
	}

	// Only increment download count for initial download request (no Range or Range starting at 0)
	rangeHeader := strings.ToLower(strings.TrimSpace(c.Request.Header.Get("Range")))
	if rangeHeader == "" || strings.HasPrefix(rangeHeader, "bytes=0-") {
		database.DB.Exec("UPDATE files SET share_downloads = share_downloads + 1 WHERE id = ?", item.ID)
	}

	c.Header("Content-Disposition", publicShareAttachment(item.Filename))
	if item.MimeType != nil {
		c.Header("Content-Type", *item.MimeType)
	}
	c.SetCookie("dl_started", "1", 15, "/", "", false, false)

	serveMediaResponse(c, item, h.cfg, tgclient.ServeTelegramFile)
}

func (h *Handler) handleGetSharedThumb(c *gin.Context) {
	publicShareHeaders(c)
	token := c.Param("token")
	var item database.File
	if err := database.RODB.Get(&item, "SELECT * FROM files WHERE share_token = ? AND deleted_at IS NULL", token); err != nil || !sharedCommittedFile(item) {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	if rejectIfShareExpired(c, item) {
		return
	}

	if !h.checkShareAuth(c, item) {
		c.AbortWithStatus(http.StatusForbidden)
		return
	}
	target, ok := h.publicShareThumb(item.ThumbPath)
	if !ok {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	c.Header("Content-Security-Policy", "sandbox; default-src 'none'; style-src 'unsafe-inline'")
	c.File(target)
}

// resolveSharedFileInFolder resolves a file by ID under a shared token.
// It supports both shared folders and single file shares requesting via the /file/:id path prefix.
func (h *Handler) resolveSharedFileInFolder(c *gin.Context, token string, id int) (database.File, error) {
	var shareItem database.File
	if err := database.RODB.Get(&shareItem, "SELECT * FROM files WHERE share_token = ? AND deleted_at IS NULL", token); err != nil {
		return shareItem, fmt.Errorf("not_found")
	}
	if shareExpired(shareItem) {
		return shareItem, fmt.Errorf("expired")
	}

	if !shareItem.IsFolder {
		// Single shared file case: verify ID match to prevent unauthorized indexing
		if id != shareItem.ID {
			return shareItem, fmt.Errorf("forbidden")
		}
		if !sharedCommittedFile(shareItem) {
			return shareItem, fmt.Errorf("not_found")
		}
		if !h.checkShareAuth(c, shareItem) {
			return shareItem, fmt.Errorf("unauthorized")
		}
		return shareItem, nil
	}

	// Folder share case
	if !h.checkShareAuth(c, shareItem) {
		return shareItem, fmt.Errorf("unauthorized")
	}

	basePrefix, ok := sharedFolderPath(shareItem, "")
	if !ok {
		return shareItem, fmt.Errorf("not_found")
	}

	var item database.File
	if err := database.RODB.Get(&item, "SELECT * FROM files WHERE id = ? AND owner = ? AND deleted_at IS NULL", id, shareItem.Owner); err != nil {
		return item, fmt.Errorf("not_found")
	}

	if !sharedFolderContains(basePrefix, item.Path) {
		return item, fmt.Errorf("forbidden")
	}
	if !sharedCommittedFile(item) {
		return item, fmt.Errorf("not_found")
	}
	return item, nil
}

func (h *Handler) handleStreamSharedFileInFolder(c *gin.Context) {
	publicShareHeaders(c)
	token := c.Param("token")
	id, _ := strconv.Atoi(c.Param("id"))

	item, err := h.resolveSharedFileInFolder(c, token, id)
	if err != nil {
		switch err.Error() {
		case "unauthorized", "forbidden":
			c.AbortWithStatus(http.StatusForbidden)
		case "expired":
			c.AbortWithStatus(http.StatusGone)
		default:
			c.AbortWithStatus(http.StatusNotFound)
		}
		return
	}

	publicShareStreamSecurity(c, item)
	serveMediaResponse(c, item, h.cfg, tgclient.ServeTelegramFile)
}

func (h *Handler) handleDownloadSharedFileInFolder(c *gin.Context) {
	publicShareHeaders(c)
	token := c.Param("token")
	id, _ := strconv.Atoi(c.Param("id"))

	item, err := h.resolveSharedFileInFolder(c, token, id)
	if err != nil {
		switch err.Error() {
		case "unauthorized", "forbidden":
			c.AbortWithStatus(http.StatusForbidden)
		case "expired":
			c.AbortWithStatus(http.StatusGone)
		default:
			c.AbortWithStatus(http.StatusNotFound)
		}
		return
	}

	// Only increment download count for initial download request (no Range or Range starting at 0)
	rangeHeader := strings.ToLower(strings.TrimSpace(c.Request.Header.Get("Range")))
	if rangeHeader == "" || strings.HasPrefix(rangeHeader, "bytes=0-") {
		database.DB.Exec("UPDATE files SET share_downloads = share_downloads + 1 WHERE share_token = ? AND deleted_at IS NULL", token)
	}

	c.Header("Content-Disposition", publicShareAttachment(item.Filename))
	if item.MimeType != nil {
		c.Header("Content-Type", *item.MimeType)
	}
	c.SetCookie("dl_started", "1", 15, "/", "", false, false)

	serveMediaResponse(c, item, h.cfg, tgclient.ServeTelegramFile)
}

func (h *Handler) handleGetSharedFileThumbInFolder(c *gin.Context) {
	publicShareHeaders(c)
	token := c.Param("token")
	id, _ := strconv.Atoi(c.Param("id"))

	item, err := h.resolveSharedFileInFolder(c, token, id)
	if err != nil || item.ThumbPath == nil {
		if err != nil && (err.Error() == "unauthorized" || err.Error() == "forbidden") {
			c.AbortWithStatus(http.StatusForbidden)
		} else if err != nil && err.Error() == "expired" {
			c.AbortWithStatus(http.StatusGone)
		} else {
			c.AbortWithStatus(http.StatusNotFound)
		}
		return
	}

	target, ok := h.publicShareThumb(item.ThumbPath)
	if !ok {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	c.Header("Content-Security-Policy", "sandbox; default-src 'none'; style-src 'unsafe-inline'")
	c.File(target)
}

func (h *Handler) handleGetDirectDownload(c *gin.Context) {
	publicShareHeaders(c)
	directToken := c.Param("token")
	shareToken := utils.VerifyDirectToken(directToken)
	if shareToken == nil {
		c.JSON(http.StatusForbidden, gin.H{"error": "Invalid token"})
		return
	}

	var item database.File
	if err := database.RODB.Get(&item, "SELECT * FROM files WHERE share_token = ? AND deleted_at IS NULL", *shareToken); err != nil || !sharedCommittedFile(item) {
		c.JSON(http.StatusNotFound, gin.H{"error": "Not found"})
		return
	}
	if shareExpired(item) {
		c.JSON(http.StatusGone, gin.H{"error": "share_expired"})
		return
	}

	// Direct links cannot present a password prompt, so block access entirely
	// if the share is password-protected.
	if item.SharePassword != nil && *item.SharePassword != "" {
		c.JSON(http.StatusForbidden, gin.H{"error": "password_required"})
		return
	}

	// Only increment download count for initial download request (no Range or Range starting at 0)
	rangeHeader := strings.ToLower(strings.TrimSpace(c.Request.Header.Get("Range")))
	if rangeHeader == "" || strings.HasPrefix(rangeHeader, "bytes=0-") {
		database.DB.Exec("UPDATE files SET share_downloads = share_downloads + 1 WHERE id = ?", item.ID)
	}

	c.Header("Content-Disposition", publicShareAttachment(item.Filename))
	if item.MimeType != nil {
		c.Header("Content-Type", *item.MimeType)
	}

	serveMediaResponse(c, item, h.cfg, tgclient.ServeTelegramFile)
}

func (h *Handler) handleShareFile(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_id"})
		return
	}
	password := c.PostForm("password")
	var item database.File
	username := c.GetString("username")
	if err := database.RODB.Get(&item, "SELECT path, is_folder FROM files WHERE id = ? AND owner = ? AND deleted_at IS NULL", id, username); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		return
	}

	var hashedPass *string
	if password != "" {
		if len(password) > 72 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "password_too_long"})
			return
		}
		hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "password_hash_failed"})
			return
		}
		s := string(hash)
		hashedPass = &s
	}

	// Hạn dùng: nhận `expires_in` (số GIỜ, dễ dùng từ UI) hoặc `expires_at` (RFC3339).
	// Rỗng / "0" = không hết hạn. Giá trị âm hoặc quá xa bị từ chối để tránh hạn rác.
	var expiresAt *time.Time
	if v := strings.TrimSpace(c.PostForm("expires_in")); v != "" && v != "0" {
		hours, convErr := strconv.Atoi(v)
		if convErr != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_expires_in"})
			return
		}
		const maxHours = 24 * 365 * 5 // 5 năm
		if hours < 1 || hours > maxHours {
			c.JSON(http.StatusBadRequest, gin.H{"error": "expires_in_out_of_range"})
			return
		}
		t := time.Now().Add(time.Duration(hours) * time.Hour)
		expiresAt = &t
	} else if v := strings.TrimSpace(c.PostForm("expires_at")); v != "" {
		parsed, parseErr := time.Parse(time.RFC3339, v)
		if parseErr != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_expires_at"})
			return
		}
		if !parsed.After(time.Now()) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "expires_at_in_past"})
			return
		}
		expiresAt = &parsed
	}

	token := uuid.New().String()
	result, err := database.DB.Exec("UPDATE files SET share_token = ?, share_password = ?, share_views = 0, share_downloads = 0, share_expires_at = ? WHERE id = ? AND owner = ? AND deleted_at IS NULL", token, hashedPass, expiresAt, id, username)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "share_create_failed"})
		return
	}
	affected, err := result.RowsAffected()
	if err != nil || affected != 1 {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "share_create_failed"})
		return
	}

	resp := gin.H{"share_token": token}
	if expiresAt != nil {
		resp["expires_at"] = expiresAt.UTC().Format(time.RFC3339)
	}
	if !item.IsFolder {
		resp["direct_token"] = utils.GenerateDirectToken(token)
	}
	c.JSON(http.StatusOK, resp)
}

func (h *Handler) handleRevokeShare(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_id"})
		return
	}
	var item database.File
	username := c.GetString("username")
	if err := database.RODB.Get(&item, "SELECT path, share_token FROM files WHERE id = ? AND owner = ?", id, username); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		return
	}
	if item.ShareToken != nil {
		database.DB.Exec("DELETE FROM share_sessions WHERE share_token = ?", *item.ShareToken)
	}
	database.DB.Exec("UPDATE files SET share_token = NULL, share_password = NULL, share_views = 0, share_downloads = 0, share_expires_at = NULL WHERE id = ?", id)
	c.JSON(http.StatusOK, gin.H{"status": "revoked"})
}

func (h *Handler) handleGetShares(c *gin.Context) {
	username := c.GetString("username")
	isAdmin := c.GetBool("is_admin")

	var files []database.File
	query := "SELECT * FROM files WHERE owner = ? AND share_token IS NOT NULL AND deleted_at IS NULL ORDER BY is_folder DESC, id DESC"
	err := database.RODB.Select(&files, query, username)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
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

	c.JSON(http.StatusOK, gin.H{
		"files": files,
	})
}
