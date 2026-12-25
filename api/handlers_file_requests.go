package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"telecloud/config"
	"telecloud/database"
	"telecloud/tgclient"
	"telecloud/utils"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
)

const requestFileMax int64 = 50 << 20
const requestDiskReserve uint64 = 256 << 20
const requestAttemptMax int64 = 500
const requestDefaultHours int64 = 72
const requestMaxInt64 int64 = 1<<63 - 1
const requestMaxMiB int64 = requestMaxInt64 >> 20

// Both sentinel values are explicit in the API. Zero means no configured
// total quota / no link expiry, not absent per-file and attempt safety caps.
func requestExpiry(now time.Time, hours int64) int64 {
	if hours == 0 {
		return 0
	}
	return now.Unix() + hours*3600
}

func requestIsActive(expires int64, now time.Time) bool {
	return expires == 0 || expires > now.Unix()
}

var requestSlots = make(chan struct{}, 2)
var requestRates = newPublicRateLimiter()
var requestPasswords = newPublicRateLimiter()
var requestLinkRates = newPublicRateLimiter()
var requestVerifyLinkRates = newPublicRateLimiter()
var requestMetaRates = newPublicRateLimiter()

type fileRequest struct {
	Token        string `db:"token"`
	FolderID     int64  `db:"folder_id"`
	Owner        string `db:"owner"`
	FolderPath   string `db:"folder_path"`
	PasswordHash string `db:"password_hash"`
	Expires      int64  `db:"expires_unix"`
	Used         int64  `db:"used_bytes"`
	MaxBytes     int64  `db:"max_bytes"`
	MaxFileBytes int64  `db:"max_file_bytes"`
	Revoked      int    `db:"revoked"`
}
type requestFolder struct {
	Filename string `db:"filename"`
	Parent   string `db:"path"`
}

func validRequestName(name string) bool {
	return name != "" && name != "." && name != ".." && len(name) <= 200 && utf8.ValidString(name) && !strings.ContainsAny(name, `/\:"<>|?*`) && strings.IndexFunc(name, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) < 0 && name == strings.TrimSpace(name) && !strings.HasSuffix(name, ".")
}
func requestFolderPath(id int64, owner string) (string, error) {
	return requestFolderPathWith(database.RODB, id, owner)
}
func requestFolderPathWith(q database.Queryer, id int64, owner string) (string, error) {
	var f requestFolder
	if err := q.Get(&f, "SELECT filename,path FROM files WHERE id=? AND owner=? AND is_folder=1 AND deleted_at IS NULL", id, owner); err != nil {
		return "", err
	}
	return path.Join(f.Parent, f.Filename), nil
}
func readFileRequest(c *gin.Context) (fileRequest, bool) {
	var r fileRequest
	if !validUploadTaskID(c.Param("token")) || database.RODB.Get(&r, "SELECT * FROM file_requests WHERE token=?", c.Param("token")) != nil || r.Revoked != 0 || !requestIsActive(r.Expires, time.Now()) {
		c.JSON(http.StatusNotFound, gin.H{"error": "request_inactive"})
		return r, false
	}
	current, err := requestFolderPath(r.FolderID, r.Owner)
	if err != nil || current != r.FolderPath {
		c.JSON(http.StatusNotFound, gin.H{"error": "request_inactive"})
		return r, false
	}
	return r, true
}

// Session bearer is scoped to file request only; normal owner/share cookies never grant upload access.
func requestAuthorized(c *gin.Context, r fileRequest) bool {
	if r.PasswordHash == "" {
		return true
	}
	token := c.GetHeader("X-File-Request-Session")
	if !validUploadTaskID(token) {
		return false
	}
	var expiry time.Time
	return database.RODB.Get(&expiry, "SELECT expires_at FROM share_sessions WHERE token=? AND share_token=?", token, "file-request:"+r.Token) == nil && time.Now().Before(expiry)
}
func fileRequestOwnerMetadata(r fileRequest) gin.H {
	return gin.H{
		"token": r.Token, "expires_unix": r.Expires, "never_expires": r.Expires == 0,
		"used_bytes": r.Used, "max_total_bytes": r.MaxBytes, "unlimited_total": r.MaxBytes == 0,
		"max_file_bytes": r.MaxFileBytes, "password_required": r.PasswordHash != "",
		"max_upload_attempts": requestAttemptMax,
	}
}
func (h *Handler) handleCreateFileRequest(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	if !database.IsSQLite() {
		c.JSON(503, gin.H{"error": "file_requests_driver_not_supported"})
		return
	}
	owner := c.GetString("username")
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	var input struct {
		Password   string `json:"password"`
		Hours      *int64 `json:"hours"`
		MaxMiB     *int64 `json:"max_mib"`
		MaxFileMiB *int64 `json:"max_file_mib"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 2048)
	if err != nil || id < 1 || owner == "" || c.ShouldBindJSON(&input) != nil || len(input.Password) > 72 {
		c.JSON(400, gin.H{"error": "invalid_request"})
		return
	}
	hours, totalMiB, maxFileMiB := requestDefaultHours, int64(0), requestFileMax>>20
	if input.Hours != nil {
		hours = *input.Hours
	}
	if input.MaxMiB != nil {
		totalMiB = *input.MaxMiB
	}
	if totalMiB > 0 && totalMiB < maxFileMiB {
		maxFileMiB = totalMiB
	}
	if input.MaxFileMiB != nil {
		maxFileMiB = *input.MaxFileMiB
	}
	// Bound the MiB-to-byte shift before multiplication. 0 is a sentinel;
	// real usage remains bounded by per-file, per-link attempt/rate and disk guards.
	if hours < 0 || hours > 720 || totalMiB < 0 || totalMiB > requestMaxMiB || maxFileMiB < 1 || maxFileMiB > requestFileMax>>20 || (totalMiB != 0 && maxFileMiB > totalMiB) {
		c.JSON(400, gin.H{"error": "invalid_request"})
		return
	}
	folder, err := requestFolderPath(id, owner)
	if err != nil {
		c.JSON(404, gin.H{"error": "folder_not_found"})
		return
	}
	hash := ""
	if input.Password != "" {
		b, e := bcrypt.GenerateFromPassword([]byte(input.Password), bcrypt.DefaultCost)
		if e != nil {
			c.JSON(400, gin.H{"error": "invalid_password"})
			return
		}
		hash = string(b)
	}
	token := uuid.NewString() + uuid.NewString()[:8]
	expiry := requestExpiry(time.Now(), hours)
	row := fileRequest{Token: token, FolderID: id, Owner: owner, FolderPath: folder, PasswordHash: hash, Expires: expiry, MaxBytes: totalMiB << 20, MaxFileBytes: maxFileMiB << 20}
	if _, err = database.DB.Exec("INSERT INTO file_requests (token,folder_id,owner,folder_path,password_hash,expires_unix,max_bytes,max_file_bytes) VALUES (?,?,?,?,?,?,?,?)", token, id, owner, folder, hash, expiry, row.MaxBytes, row.MaxFileBytes); err != nil {
		c.JSON(500, gin.H{"error": "create_failed"})
		return
	}
	c.JSON(201, fileRequestOwnerMetadata(row))
}
func (h *Handler) handleListFileRequests(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	if !database.IsSQLite() {
		c.JSON(503, gin.H{"error": "file_requests_driver_not_supported"})
		return
	}
	owner := c.GetString("username")
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id < 1 || owner == "" {
		c.JSON(404, gin.H{"error": "folder_not_found"})
		return
	}
	folder, err := requestFolderPath(id, owner)
	if err != nil {
		c.JSON(404, gin.H{"error": "folder_not_found"})
		return
	}
	var rows []fileRequest
	if err := database.RODB.Select(&rows, "SELECT * FROM file_requests WHERE folder_id=? AND owner=? AND folder_path=? AND revoked=0 AND (expires_unix=0 OR expires_unix>?) ORDER BY CASE WHEN expires_unix=0 THEN 0 ELSE 1 END,expires_unix DESC,token ASC", id, owner, folder, time.Now().Unix()); err != nil {
		c.JSON(500, gin.H{"error": "list_failed"})
		return
	}
	result := []gin.H{}
	for _, r := range rows {
		result = append(result, fileRequestOwnerMetadata(r))
	}
	c.JSON(200, result)
}

// Update only expiry, with same capability token, password, quota and
// accumulated reservations. Expired, revoked or moved/deleted targets must
// never be revived through the edit endpoint.
func (h *Handler) handleEditFileRequest(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	if !database.IsSQLite() {
		c.JSON(503, gin.H{"error": "file_requests_driver_not_supported"})
		return
	}
	owner, token := c.GetString("username"), c.Param("token")
	if owner == "" || !validUploadTaskID(token) {
		c.JSON(404, gin.H{"error": "request_not_found"})
		return
	}
	var in struct {
		Hours *int64 `json:"hours"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1024)
	if c.ShouldBindJSON(&in) != nil || in.Hours == nil {
		c.JSON(400, gin.H{"error": "invalid_request"})
		return
	}
	switch *in.Hours {
	case 0, 24, 72, 168, 720:
	default:
		c.JSON(400, gin.H{"error": "invalid_request"})
		return
	}
	tx, err := database.DB.Beginx()
	if err != nil {
		c.JSON(500, gin.H{"error": "edit_failed"})
		return
	}
	defer tx.Rollback()
	var r fileRequest
	if err = tx.Get(&r, "SELECT * FROM file_requests WHERE token=? AND owner=? AND revoked=0 AND (expires_unix=0 OR expires_unix>?)", token, owner, time.Now().Unix()); err != nil {
		c.JSON(404, gin.H{"error": "request_not_found"})
		return
	}
	folder, err := requestFolderPathWith(tx, r.FolderID, owner)
	if err != nil || folder != r.FolderPath {
		c.JSON(404, gin.H{"error": "request_not_found"})
		return
	}
	now := time.Now()
	expiry := requestExpiry(now, *in.Hours)
	res, err := tx.Exec("UPDATE file_requests SET expires_unix=? WHERE token=? AND owner=? AND revoked=0 AND (expires_unix=0 OR expires_unix>?)", expiry, token, owner, now.Unix())
	if err != nil {
		c.JSON(500, gin.H{"error": "edit_failed"})
		return
	}
	n, err := res.RowsAffected()
	if err != nil {
		c.JSON(500, gin.H{"error": "edit_failed"})
		return
	}
	if n != 1 {
		c.JSON(404, gin.H{"error": "request_not_found"})
		return
	}
	if err = tx.Commit(); err != nil {
		c.JSON(500, gin.H{"error": "edit_failed"})
		return
	}
	r.Expires = expiry
	c.JSON(200, fileRequestOwnerMetadata(r))
}
func (h *Handler) handleRevokeFileRequest(c *gin.Context) {
	res, err := database.DB.Exec("UPDATE file_requests SET revoked=1 WHERE token=? AND owner=? AND revoked=0", c.Param("token"), c.GetString("username"))
	if err != nil {
		c.JSON(500, gin.H{"error": "revoke_failed"})
		return
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		c.JSON(404, gin.H{"error": "request_not_found"})
		return
	}
	// Revocation is authoritative in the request row even if session cleanup fails.
	database.DB.Exec("DELETE FROM share_sessions WHERE share_token=?", "file-request:"+c.Param("token"))
	c.Status(204)
}
func (h *Handler) handleFileRequestMeta(c *gin.Context) {
	if !database.IsSQLite() {
		c.JSON(503, gin.H{"error": "file_requests_driver_not_supported"})
		return
	}
	c.Header("Cache-Control", "no-store")
	if !requestMetaRates.allow(c.ClientIP(), time.Now(), 60, time.Minute) {
		c.JSON(429, gin.H{"error": "rate_limited"})
		return
	}
	r, ok := readFileRequest(c)
	if !ok {
		return
	}
	c.JSON(200, gin.H{"password_required": r.PasswordHash != "", "max_file_bytes": r.MaxFileBytes, "max_total_bytes": r.MaxBytes, "unlimited_total": r.MaxBytes == 0, "expires_unix": r.Expires, "never_expires": r.Expires == 0, "max_upload_attempts": requestAttemptMax, "ready": tgclient.IsSystemReady()})
}
func (h *Handler) handleVerifyFileRequest(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	if !database.IsSQLite() {
		c.JSON(503, gin.H{"error": "file_requests_driver_not_supported"})
		return
	}
	if !requestPasswords.allow(c.ClientIP(), time.Now(), 5, 10*time.Minute) {
		c.JSON(429, gin.H{"error": "rate_limited"})
		return
	}
	r, ok := readFileRequest(c)
	if !ok {
		return
	}
	if !requestVerifyLinkRates.allow(r.Token, time.Now(), 10, 10*time.Minute) {
		c.JSON(429, gin.H{"error": "rate_limited"})
		return
	}
	var in struct {
		Password string `json:"password"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1024)
	if c.ShouldBindJSON(&in) != nil || len(in.Password) > 72 || r.PasswordHash == "" || bcrypt.CompareHashAndPassword([]byte(r.PasswordHash), []byte(in.Password)) != nil {
		c.JSON(401, gin.H{"error": "invalid_password"})
		return
	}
	// Password verification happened outside the writer so bcrypt doesn't hold
	// the DB lock. Now re-read current active status and the exact password
	// hash before creating a bearer of at most one hour, even for never links.
	tx, err := database.DB.Beginx()
	if err != nil {
		c.JSON(500, gin.H{"error": "session_failed"})
		return
	}
	defer tx.Rollback()
	var live fileRequest
	now := time.Now()
	if err := tx.Get(&live, "SELECT * FROM file_requests WHERE token=? AND revoked=0 AND (expires_unix=0 OR expires_unix>?)", r.Token, now.Unix()); err != nil || live.PasswordHash != r.PasswordHash {
		c.JSON(404, gin.H{"error": "request_inactive"})
		return
	}
	folder, err := requestFolderPathWith(tx, live.FolderID, live.Owner)
	if err != nil || folder != live.FolderPath {
		c.JSON(404, gin.H{"error": "request_inactive"})
		return
	}
	now = time.Now()
	if !requestIsActive(live.Expires, now) {
		c.JSON(404, gin.H{"error": "request_inactive"})
		return
	}
	expiry := now.Add(time.Hour)
	if live.Expires != 0 && time.Unix(live.Expires, 0).Before(expiry) {
		expiry = time.Unix(live.Expires, 0)
	}
	token := uuid.NewString() + uuid.NewString()
	if _, err := tx.Exec("INSERT INTO share_sessions (token,share_token,expires_at) VALUES (?,?,?)", token, "file-request:"+r.Token, expiry); err != nil {
		c.JSON(500, gin.H{"error": "session_failed"})
		return
	}
	if err := tx.Commit(); err != nil {
		c.JSON(500, gin.H{"error": "session_failed"})
		return
	}
	c.JSON(200, gin.H{"session": token})
}

type requestUploader func(context.Context, string, string, string, string, string, *config.Config, string, func(*database.WrappedTx) error) (int64, string, error)

func requestGuard(r fileRequest, session string) func(*database.WrappedTx) error {
	return func(tx *database.WrappedTx) error {
		// A current locking read on MySQL/Postgres avoids stale snapshots;
		// SQLite reserves its write lock before reading the current rows.
		lockSuffix := " FOR UPDATE"
		if database.IsSQLite() {
			lockSuffix = ""
			if _, e := tx.Exec("UPDATE file_requests SET used_bytes=used_bytes WHERE token=?", r.Token); e != nil {
				return e
			}
		}
		var token string
		if e := tx.Get(&token, "SELECT token FROM file_requests WHERE token=? AND revoked=0 AND (expires_unix=0 OR expires_unix>?)"+lockSuffix, r.Token, time.Now().Unix()); e != nil {
			return errors.New("request_inactive")
		}
		if r.PasswordHash != "" {
			var expiry time.Time
			if e := tx.Get(&expiry, "SELECT expires_at FROM share_sessions WHERE token=? AND share_token=?"+lockSuffix, session, "file-request:"+r.Token); e != nil || !time.Now().Before(expiry) {
				return errors.New("session_expired")
			}
		}
		var f requestFolder
		if e := tx.Get(&f, "SELECT filename,path FROM files WHERE id=? AND owner=? AND is_folder=1 AND deleted_at IS NULL"+lockSuffix, r.FolderID, r.Owner); e != nil || path.Join(f.Parent, f.Filename) != r.FolderPath {
			return errors.New("folder_changed")
		}

		return nil
	}
}
func (h *Handler) handleFileRequestUpload(c *gin.Context) {
	h.fileRequestUpload(c, tgclient.IsSystemReady(), tgclient.ProcessFileRequestUpload)
}
func (h *Handler) fileRequestUpload(c *gin.Context, ready bool, upload requestUploader) {
	if !database.IsSQLite() {
		c.JSON(503, gin.H{"error": "file_requests_driver_not_supported"})
		return
	}
	c.Header("Cache-Control", "no-store")
	if !requestRates.allow(c.ClientIP(), time.Now(), 12, time.Minute) {
		c.JSON(429, gin.H{"error": "rate_limited"})
		return
	}
	r, ok := readFileRequest(c)
	if !ok {
		return
	}
	if !requestLinkRates.allow(r.Token, time.Now(), 20, time.Minute) {
		c.JSON(429, gin.H{"error": "rate_limited"})
		return
	}
	if !requestAuthorized(c, r) {
		c.JSON(401, gin.H{"error": "password_required"})
		return
	}
	if !ready {
		c.JSON(503, gin.H{"error": "storage_unavailable"})
		return
	}
	if c.GetHeader("X-File-Request-Upload") != "1" {
		c.JSON(400, gin.H{"error": "invalid_upload_header"})
		return
	}
	if c.GetHeader("Content-Type") != "application/octet-stream" {
		c.JSON(415, gin.H{"error": "unsupported_media_type"})
		return
	}
	name := c.Query("filename")
	size := c.Request.ContentLength
	if !validRequestName(name) || c.Query("path") != "" || c.Query("overwrite") != "" {
		c.JSON(400, gin.H{"error": "invalid_filename_or_destination"})
		return
	}
	if size < 1 || size > r.MaxFileBytes || size > requestFileMax {
		c.JSON(413, gin.H{"error": "file_size_limit"})
		return
	}
	select {
	case requestSlots <- struct{}{}:
		defer func() { <-requestSlots }()
	default:
		c.JSON(429, gin.H{"error": "upload_busy"})
		return
	}
	if os.MkdirAll(h.cfg.TempDir, 0700) != nil {
		c.JSON(503, gin.H{"error": "storage_unavailable"})
		return
	}
	_, free, err := utils.GetDiskSpace(h.cfg.TempDir)
	if err != nil || free < requestDiskReserve+2*uint64(requestFileMax) {
		c.JSON(507, gin.H{"error": "insufficient_disk"})
		return
	}
	// Reserve permanently before reading, including failed attempts, to make quota
	// safe against concurrent requests and aborted-body abuse.
	if err := reserveFileRequestAttempt(r.Token, size, time.Now()); err != nil {
		if errors.Is(err, errFileRequestQuota) {
			c.JSON(429, gin.H{"error": "quota_or_inactive"})
		} else {
			c.JSON(500, gin.H{"error": "reservation_failed"})
		}
		return
	}
	f, err := os.CreateTemp(h.cfg.TempDir, "file-request-*")
	if err != nil {
		c.JSON(503, gin.H{"error": "storage_unavailable"})
		return
	}
	defer os.Remove(f.Name())
	defer f.Close()
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, size)
	body := c.Request.Body
	controller := http.NewResponseController(c.Writer)
	// Set a real socket read deadline, including when gzip wraps Gin. A
	// fallback closes the body in synthetic/nonstandard response writers.
	if err := controller.SetReadDeadline(time.Now().Add(2 * time.Minute)); err == nil {
		defer controller.SetReadDeadline(time.Time{})
	} else {
		deadline := time.AfterFunc(2*time.Minute, func() { body.Close() })
		defer deadline.Stop()
	}
	written, err := io.Copy(f, body)
	_ = controller.SetReadDeadline(time.Time{})
	if err != nil || written != size || f.Sync() != nil || f.Close() != nil {
		c.JSON(400, gin.H{"error": "incomplete_upload"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Minute)
	defer cancel()
	_, _, err = upload(ctx, f.Name(), name, r.FolderPath, "application/octet-stream", "", h.cfg, r.Owner, requestGuard(r, c.GetHeader("X-File-Request-Session")))
	if err != nil {
		c.JSON(502, gin.H{"error": "upload_failed"})
		return
	}
	c.JSON(201, gin.H{"status": "received"})
}

var errFileRequestQuota = errors.New("request quota exhausted")

func reserveFileRequestAttempt(token string, size int64, now time.Time) error {
	if size < 1 || size > requestFileMax {
		return errFileRequestQuota
	}
	tx, err := database.DB.Beginx()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Even an unlimited configured quota must never promote SQLite INTEGER
	// usage to REAL via signed overflow or admit a corrupt negative counter.
	// Quota and attempt reservations still commit atomically together.
	res, err := tx.Exec("UPDATE file_requests SET used_bytes=used_bytes+? WHERE token=? AND revoked=0 AND (expires_unix=0 OR expires_unix>?) AND max_file_bytes>=? AND typeof(used_bytes)='integer' AND used_bytes>=0 AND used_bytes<=? AND (max_bytes=0 OR (max_bytes>=? AND used_bytes<=max_bytes-?))", size, token, now.Unix(), size, requestMaxInt64-size, size, size)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return errFileRequestQuota
	}
	res, err = tx.Exec("INSERT INTO file_request_attempts (token,attempts) VALUES (?,1) ON CONFLICT(token) DO UPDATE SET attempts=attempts+1 WHERE attempts<?", token, requestAttemptMax)
	if err != nil {
		return err
	}
	n, err = res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return errFileRequestQuota
	}
	return tx.Commit()
}
