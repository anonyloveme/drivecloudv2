package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"sync"
	"telecloud/writers"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"telecloud/config"
	"telecloud/database"
	"telecloud/tgclient"
	"telecloud/ws"
)

var tokenMu sync.Mutex
var driveImportSlots = make(chan struct{}, 2)
var drivePreviewSlots = make(chan struct{}, 4)

// Public key-mode never borrows the administrator's OAuth grant.
func selectGDriveMode(mode, user, owner string, admin, keySet, privateSet bool) (string, error) {
	if mode == "" {
		mode = "public"
	}
	switch mode {
	case "public":
		if keySet {
			return mode, nil
		}
		return "", errors.New("gdrive_auth_not_configured")
	case "private":
		if admin && user != "" && owner == user && privateSet {
			return mode, nil
		}
		return "", errors.New("gdrive_private_not_available")
	default:
		return "", errors.New("gdrive_mode_invalid")
	}
}
func drivePublicKey() string {
	k := database.GetSetting("gdrive_api_key")
	if k == "" {
		k = os.Getenv("GDRIVE_API_KEY")
	}
	return k
}
func privateDriveOwner() string   { return database.GetSetting("gdrive_oauth_owner") }
func privateDriveGrantID() string { return database.GetSetting("gdrive_oauth_grant_id") }
func driveOAuthReady() bool {
	return database.GetSetting("gdrive_oauth_client_id") != "" && database.GetSetting("gdrive_oauth_client_secret") != "" && database.GetSetting("gdrive_oauth_redirect_uri") != ""
}
func drivePrivateConnected(user string, admin bool) bool {
	return admin && user != "" && privateDriveOwner() == user && privateDriveGrantID() != "" && database.GetSetting("gdrive_oauth_refresh_token") != "" && driveOAuthReady()
}

func driveGrantNeedsReconnect(admin, refreshSet, connected bool) bool {
	return admin && refreshSet && !connected
}
func driveReconnectStatus(admin, connected bool) bool {
	if !admin {
		return false
	}
	return driveGrantNeedsReconnect(admin, database.GetSetting("gdrive_oauth_refresh_token") != "", connected)
}

type driveImportRequest struct {
	OpenTaskID      string `json:"open_task_id,omitempty"`
	FolderURL       string `json:"folder_url"`
	Path            string `json:"path"`
	ConflictMode    string `json:"conflict_mode"`
	AuthMode        string `json:"auth_mode"`
	PreviewOnly     bool   `json:"preview_only"`
	BrowseOnly      bool   `json:"browse_only"`
	DestinationOnly bool   `json:"destination_only"`
	BrowseFolder    string `json:"browse_folder"`
	BrowsePage      string `json:"browse_page"`
}

func checkDriveRestrictedRoot(q database.Queryer, p string, admin bool) error {
	if !admin || p == "/" {
		return nil
	}
	root := strings.Split(strings.TrimPrefix(p, "/"), "/")[0]
	var count int
	if q.Get(&count, "SELECT COUNT(*) FROM child_accounts WHERE username = ?", root) != nil || count > 0 {
		return errors.New("drive_destination_forbidden")
	}
	return nil
}
func checkDriveDestination(q database.Queryer, p, owner string, admin bool) error {
	if owner == "" {
		return errors.New("drive_destination_forbidden")
	}
	if e := checkDriveRestrictedRoot(q, p, admin); e != nil {
		return e
	}
	if !admin && !(p == "/"+owner || strings.HasPrefix(p, "/"+owner+"/")) {
		return errors.New("drive_destination_forbidden")
	}
	// Verify each ancestor in the caller namespace. An orphan or deleted parent is not a valid target.
	for current := p; needsFolderLookup(current, owner, admin); current = path.Dir(current) {
		var id int
		if e := q.Get(&id, "SELECT id FROM files WHERE path=? AND filename=? AND owner=? AND is_folder=1 AND deleted_at IS NULL LIMIT 1", path.Dir(current), path.Base(current), owner); e != nil {
			return errors.New("folder_not_found")
		}
		if current == "/" {
			return errors.New("folder_not_found")
		}
	}
	return nil
}
func driveDestinationPath(raw, owner string, admin bool) (string, error) {
	if owner == "" {
		return "", errors.New("drive_destination_forbidden")
	}
	if raw == "" {
		raw = "/"
	}
	if len(raw) > 4096 || strings.Count(raw, "/") > 128 || !strings.HasPrefix(raw, "/") || path.Clean(raw) != raw || strings.ContainsAny(raw, "\\\x00\r\n") {
		return "", errors.New("drive_destination_invalid")
	}
	return mapPath(raw, owner, admin), nil
}
func validateDriveDestination(raw, owner string, admin bool) (string, error) {
	p, e := driveDestinationPath(raw, owner, admin)
	if e != nil {
		return "", e
	}
	return p, checkDriveDestination(database.RODB, p, owner, admin)
}

type driveDestinationFolder struct {
	ID       int64  `db:"id" json:"id"`
	Filename string `db:"filename" json:"filename"`
}

func sendDriveDestinationError(c *gin.Context, err error) {
	status := http.StatusBadRequest
	switch err.Error() {
	case "drive_destination_forbidden":
		status = http.StatusForbidden
	case "folder_not_found":
		status = http.StatusNotFound
	}
	c.JSON(status, gin.H{"error": err.Error()})
}

// Local destination metadata only. Never contacts Google, returns file contents or reveals storage credentials.
func (h *Handler) handleDriveDestination(c *gin.Context, req driveImportRequest) {
	owner, admin := c.GetString("username"), c.GetBool("is_admin")
	if owner == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	dest, e := driveDestinationPath(req.Path, owner, admin)
	if e != nil {
		sendDriveDestinationError(c, e)
		return
	}
	tx, e := database.RODB.Beginx()
	if e != nil {
		c.JSON(500, gin.H{"error": "drive_destination_list_failed"})
		return
	}
	defer tx.Rollback()
	if e = checkDriveDestination(tx, dest, owner, admin); e != nil {
		sendDriveDestinationError(c, e)
		return
	}
	folders := make([]driveDestinationFolder, 0)
	q := "SELECT f.id, f.filename FROM files f WHERE f.path=? AND f.owner=? AND f.is_folder=1 AND f.deleted_at IS NULL"
	if admin && dest == "/" {
		q += " AND NOT EXISTS (SELECT 1 FROM child_accounts ca WHERE ca.username=f.filename)"
	}
	q += " ORDER BY f.filename ASC,f.id ASC"
	if e = tx.Select(&folders, q, dest, owner); e != nil {
		c.JSON(500, gin.H{"error": "drive_destination_list_failed"})
		return
	}
	if e = tx.Commit(); e != nil {
		c.JSON(500, gin.H{"error": "drive_destination_list_failed"})
		return
	}
	if folders == nil {
		folders = make([]driveDestinationFolder, 0)
	}
	c.JSON(200, gin.H{"path": unmapPath(dest, owner, admin), "folders": folders})
}
func (h *Handler) handlePostGDriveImport(c *gin.Context) {
	var req driveImportRequest
	if e := c.ShouldBindJSON(&req); e != nil {
		c.JSON(400, gin.H{"error": "invalid_request"})
		return
	}
	if req.OpenTaskID != "" {
		if req.DestinationOnly || req.BrowseOnly || req.PreviewOnly {
			c.JSON(400, gin.H{"error": "invalid_request"})
			return
		}
		h.handleGoogleTaskDestination(c, req.OpenTaskID)
		return
	}
	if req.DestinationOnly {
		if req.BrowseOnly || req.PreviewOnly {
			c.JSON(400, gin.H{"error": "invalid_request"})
			return
		}
		h.handleDriveDestination(c, req)
		return
	}
	if req.BrowseOnly {
		h.handleDriveBrowse(c, req)
		return
	}
	ref, e := parseDriveReference(req.FolderURL)
	if e != nil {
		c.JSON(400, gin.H{"error": e.Error()})
		return
	}
	owner, admin := c.GetString("username"), c.GetBool("is_admin")
	key := drivePublicKey()
	mode, e := selectGDriveMode(req.AuthMode, owner, privateDriveOwner(), admin, key != "", drivePrivateConnected(owner, admin))
	if e != nil {
		c.JSON(403, gin.H{"error": e.Error()})
		return
	}
	dest, e := validateDriveDestination(req.Path, owner, admin)
	if e != nil {
		c.JSON(400, gin.H{"error": e.Error()})
		return
	}
	if req.ConflictMode == "" {
		req.ConflictMode = "rename"
	}
	// Never delete an existing destination as part of remote import. Keep both or skip.
	if req.ConflictMode != "rename" && req.ConflictMode != "skip" {
		c.JSON(400, gin.H{"error": "drive_conflict_mode_invalid"})
		return
	}
	var token func(context.Context) string
	grantID := ""
	if mode == "private" {
		key = ""
		grantID = privateDriveGrantID()
		token = func(ctx context.Context) string { return getValidDriveAccessToken(ctx, owner, grantID) }
	}
	client := newDriveReadClient(key, token)
	if mode == "private" {
		client.grantID = grantID
		client.grantOwner = owner
		if checkDriveClientGrant(database.RODB, client) != nil {
			c.JSON(403, gin.H{"error": "gdrive_private_not_available"})
			return
		}
	}
	if req.PreviewOnly {
		select {
		case drivePreviewSlots <- struct{}{}:
			defer func() { <-drivePreviewSlots }()
		default:
			c.JSON(429, gin.H{"error": "drive_busy"})
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 45*time.Second)
		defer cancel()
		plan, e := client.plan(ctx, ref, maxGDriveEntries)
		if e != nil {
			c.JSON(400, gin.H{"error": "drive_preview_failed", "reason": e.Error()})
			return
		}
		sample := []string{}
		for _, f := range plan.Files {
			if len(sample) >= 12 {
				break
			}
			sample = append(sample, path.Join(f.Parent, f.Name))
		}
		c.JSON(200, gin.H{"name": plan.Name, "kind": plan.Kind, "files": len(plan.Files), "folders": len(plan.Folders), "skipped": plan.Skipped, "bytes": plan.Bytes, "unknown_sizes": plan.Unknown, "sample": sample})
		return
	}
	if h.cfg.TempDir == "" {
		c.JSON(503, gin.H{"error": "drive_temp_not_configured"})
		return
	}
	// Background jobs must have the exact current browser session, account
	// incarnation and destination identity, not merely a reusable username.
	authority, e := captureWorkerOwner(c)
	if e != nil || authority.username != owner || authority.admin != admin {
		c.JSON(401, gin.H{"error": "gdrive_session_required"})
		return
	}
	pinnedDest, e := workerDest(database.RODB, dest, authority)
	if e != nil {
		c.JSON(409, gin.H{"error": "drive_destination_changed"})
		return
	}
	select {
	case driveImportSlots <- struct{}{}:
	default:
		c.JSON(429, gin.H{"error": "drive_busy"})
		return
	}
	taskID := uuid.NewString()
	ctx, cancel := context.WithTimeout(context.Background(), 24*time.Hour)
	tgclient.TaskMutex.Lock()
	tgclient.TaskCancels[taskID] = cancel
	tgclient.TaskMutex.Unlock()
	tgclient.UpdateGoogleImportTask(taskID, owner, "processing", "Google Drive: listing", ws.GoogleImportProgress{AccountScope: googleAccountScope(authority)})
	_, finish, ok := writers.Fork(c.Request.Context(), writers.Google)
	if !ok {
		cancel()
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "writer_admission_fenced"})
		return
	}
	go func() {
		defer finish()
		h.processDrivePlan(ctx, cancel, client, ref, taskID, pinnedDest, authority, req.ConflictMode)
	}()
	c.JSON(200, gin.H{"task_id": taskID})
}
func (h *Handler) handleGetGDriveStatus(c *gin.Context) {
	user, admin := c.GetString("username"), c.GetBool("is_admin")
	connected := drivePrivateConnected(user, admin)
	key := drivePublicKey() != ""
	c.JSON(200, gin.H{"configured": key || connected, "api_key_set": key, "oauth_connected": connected, "oauth_client_id": admin && driveOAuthReady(), "can_connect": admin && driveOAuthReady(), "can_configure": admin, "needs_reconnect": driveReconnectStatus(admin, connected)})
}
func (h *Handler) handlePostGDriveAPIKey(c *gin.Context) {
	if !c.GetBool("is_admin") {
		c.JSON(403, gin.H{"error": "forbidden"})
		return
	}
	key := strings.TrimSpace(c.PostForm("api_key"))
	if e := database.SetSetting("gdrive_api_key", key); e != nil {
		c.JSON(500, gin.H{"error": "save_failed"})
		return
	}
	c.JSON(200, gin.H{"status": "success", "configured": key != ""})
}
func clearDriveGrantLocked() error {
	// Invalidate authorization before clearing old tokens. Fail closed on storage errors.
	if e := database.SetSetting("gdrive_oauth_owner", ""); e != nil {
		return e
	}
	for _, key := range []string{"gdrive_oauth_grant_id", "gdrive_oauth_access_token", "gdrive_oauth_refresh_token", "gdrive_oauth_token_expiry", "gdrive_oauth_state", "gdrive_oauth_state_owner", "gdrive_oauth_state_expiry"} {
		if e := database.SetSetting(key, ""); e != nil {
			return e
		}
	}
	return nil
}
func (h *Handler) handlePostGDriveOAuthConfig(c *gin.Context) {
	if !c.GetBool("is_admin") {
		c.JSON(403, gin.H{"error": "forbidden"})
		return
	}
	var req struct {
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
		RedirectURI  string `json:"redirect_uri"`
	}
	if c.ShouldBindJSON(&req) != nil || req.ClientID == "" || req.ClientSecret == "" || req.RedirectURI == "" {
		c.JSON(400, gin.H{"error": "all_fields_required"})
		return
	}
	callback, e := url.Parse(req.RedirectURI)
	if e != nil || callback.User != nil || callback.Path != "/api/gdrive/oauth/callback" || callback.RawQuery != "" || callback.Fragment != "" || (callback.Scheme != "https" && !(callback.Scheme == "http" && (callback.Hostname() == "localhost" || callback.Hostname() == "127.0.0.1"))) {
		c.JSON(400, gin.H{"error": "invalid_redirect_uri"})
		return
	}
	tokenMu.Lock()
	defer tokenMu.Unlock()
	if database.GetSetting("gdrive_oauth_client_id") != req.ClientID || database.GetSetting("gdrive_oauth_client_secret") != req.ClientSecret || database.GetSetting("gdrive_oauth_redirect_uri") != req.RedirectURI {
		if clearDriveGrantLocked() != nil {
			c.JSON(500, gin.H{"error": "save_failed"})
			return
		}
	}
	for k, v := range map[string]string{"gdrive_oauth_client_id": req.ClientID, "gdrive_oauth_client_secret": req.ClientSecret, "gdrive_oauth_redirect_uri": req.RedirectURI} {
		if database.SetSetting(k, v) != nil {
			c.JSON(500, gin.H{"error": "save_failed"})
			return
		}
	}
	c.JSON(200, gin.H{"status": "success"})
}

type driveTokenResponse struct {
	Access  string `json:"access_token"`
	Refresh string `json:"refresh_token"`
	Expires int    `json:"expires_in"`
}

func driveExchangeToken(ctx context.Context, form url.Values) (driveTokenResponse, error) {
	var token driveTokenResponse
	req, e := http.NewRequestWithContext(ctx, http.MethodPost, "https://oauth2.googleapis.com/token", strings.NewReader(form.Encode()))
	if e != nil {
		return token, errors.New("drive_token_exchange_failed")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	client := &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return errors.New("drive_token_redirect_denied") }}
	resp, e := client.Do(req)
	if e != nil {
		return token, errors.New("drive_token_exchange_failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&token) != nil || token.Access == "" || token.Expires <= 0 || token.Expires > 86400 {
		return token, errors.New("drive_token_exchange_failed")
	}
	return token, nil
}
func getValidDriveAccessToken(ctx context.Context, owner, grantID string) string {
	tokenMu.Lock()
	defer tokenMu.Unlock()
	if privateDriveOwner() != owner || owner == "" || grantID == "" || privateDriveGrantID() != grantID {
		return ""
	}
	refresh := database.GetSetting("gdrive_oauth_refresh_token")
	if refresh == "" {
		return ""
	}
	exp, e := time.Parse(time.RFC3339, database.GetSetting("gdrive_oauth_token_expiry"))
	access := database.GetSetting("gdrive_oauth_access_token")
	if e == nil && access != "" && time.Now().Add(time.Minute).Before(exp) {
		return access
	}
	token, e := driveExchangeToken(ctx, url.Values{"client_id": {database.GetSetting("gdrive_oauth_client_id")}, "client_secret": {database.GetSetting("gdrive_oauth_client_secret")}, "refresh_token": {refresh}, "grant_type": {"refresh_token"}})
	if e != nil {
		return ""
	}
	if database.SetSetting("gdrive_oauth_access_token", token.Access) != nil || database.SetSetting("gdrive_oauth_token_expiry", time.Now().Add(time.Duration(token.Expires)*time.Second).Format(time.RFC3339)) != nil {
		return ""
	}
	return token.Access
}
func (h *Handler) handleGDriveOAuthStart(c *gin.Context) {
	if !c.GetBool("is_admin") {
		c.JSON(403, gin.H{"error": "forbidden"})
		return
	}
	owner := c.GetString("username")
	if owner == "" || !driveOAuthReady() {
		c.JSON(400, gin.H{"error": "gdrive_oauth_not_configured"})
		return
	}
	tokenMu.Lock()
	defer tokenMu.Unlock()
	state := uuid.NewString()
	for k, v := range map[string]string{"gdrive_oauth_state": state, "gdrive_oauth_state_owner": owner, "gdrive_oauth_state_expiry": time.Now().Add(10 * time.Minute).Format(time.RFC3339)} {
		if database.SetSetting(k, v) != nil {
			c.JSON(500, gin.H{"error": "save_failed"})
			return
		}
	}
	q := url.Values{"client_id": {database.GetSetting("gdrive_oauth_client_id")}, "redirect_uri": {database.GetSetting("gdrive_oauth_redirect_uri")}, "response_type": {"code"}, "scope": {"https://www.googleapis.com/auth/drive.readonly"}, "access_type": {"offline"}, "prompt": {"consent"}, "state": {state}}
	c.Redirect(307, "https://accounts.google.com/o/oauth2/v2/auth?"+q.Encode())
}
func (h *Handler) handleGDriveOAuthCallback(c *gin.Context) {
	if c.Query("code") == "" {
		c.JSON(400, gin.H{"error": "missing_code"})
		return
	}
	tokenMu.Lock()
	defer tokenMu.Unlock()
	state, owner := database.GetSetting("gdrive_oauth_state"), database.GetSetting("gdrive_oauth_state_owner")
	exp, e := time.Parse(time.RFC3339, database.GetSetting("gdrive_oauth_state_expiry"))
	if state == "" || state != c.Query("state") || owner == "" || e != nil || !time.Now().Before(exp) {
		c.JSON(400, gin.H{"error": "invalid_state"})
		return
	}
	if database.SetSetting("gdrive_oauth_state", "") != nil {
		c.JSON(500, gin.H{"error": "save_failed"})
		return
	}
	token, e := driveExchangeToken(c.Request.Context(), url.Values{"code": {c.Query("code")}, "client_id": {database.GetSetting("gdrive_oauth_client_id")}, "client_secret": {database.GetSetting("gdrive_oauth_client_secret")}, "redirect_uri": {database.GetSetting("gdrive_oauth_redirect_uri")}, "grant_type": {"authorization_code"}})
	if e != nil || token.Refresh == "" {
		c.JSON(400, gin.H{"error": "drive_token_exchange_failed"})
		return
	}
	if database.SetSetting("gdrive_oauth_owner", "") != nil {
		c.JSON(500, gin.H{"error": "save_failed"})
		return
	}
	for k, v := range map[string]string{"gdrive_oauth_access_token": token.Access, "gdrive_oauth_refresh_token": token.Refresh, "gdrive_oauth_token_expiry": time.Now().Add(time.Duration(token.Expires) * time.Second).Format(time.RFC3339)} {
		if database.SetSetting(k, v) != nil {
			c.JSON(500, gin.H{"error": "save_failed"})
			return
		}
	}
	if database.SetSetting("gdrive_oauth_grant_id", uuid.NewString()) != nil || database.SetSetting("gdrive_oauth_owner", owner) != nil {
		c.JSON(500, gin.H{"error": "save_failed"})
		return
	}
	c.Redirect(307, "/remote?tab=gdrive")
}
func (h *Handler) handleGDriveOAuthStatus(c *gin.Context) {
	owner, admin := c.GetString("username"), c.GetBool("is_admin")
	connected := drivePrivateConnected(owner, admin)
	c.JSON(200, gin.H{"connected": connected, "needs_reconnect": driveReconnectStatus(admin, connected), "client_id": admin && database.GetSetting("gdrive_oauth_client_id") != "", "client_secret": admin && database.GetSetting("gdrive_oauth_client_secret") != "", "redirect_uri": admin && database.GetSetting("gdrive_oauth_redirect_uri") != "", "config_complete": admin && driveOAuthReady()})
}
func (h *Handler) handleGDriveOAuthDisconnect(c *gin.Context) {
	if !c.GetBool("is_admin") {
		c.JSON(403, gin.H{"error": "forbidden"})
		return
	}
	tokenMu.Lock()
	defer tokenMu.Unlock()
	if clearDriveGrantLocked() != nil {
		c.JSON(500, gin.H{"error": "save_failed"})
		return
	}
	c.JSON(200, gin.H{"status": "disconnected"})
}
func checkDriveClientGrant(q database.Queryer, client *driveReadClient) error {
	if client == nil || client.token == nil {
		return nil
	}
	if client.grantOwner == "" || client.grantID == "" {
		return errors.New("drive_auth_expired")
	}
	var owner, id string
	if q.Get(&owner, "SELECT value FROM settings WHERE key=?", "gdrive_oauth_owner") != nil || q.Get(&id, "SELECT value FROM settings WHERE key=?", "gdrive_oauth_grant_id") != nil || owner != client.grantOwner || id != client.grantID {
		return errors.New("drive_auth_expired")
	}
	return nil
}
func createDriveFolderWithID(parent, name, owner string, admin bool, client *driveReadClient) (string, int64, error) {
	return createDriveFolderGuarded(parent, name, owner, admin, client, nil)
}
func createDriveFolderGuarded(parent, name, owner string, admin bool, client *driveReadClient, guard func(database.Queryer) error) (string, int64, error) {
	unlock := database.AcquireFileInsertLock(owner, parent)
	defer unlock()
	tx, err := database.DB.Beginx()
	if err != nil {
		return "", 0, err
	}
	defer tx.Rollback()
	if guard != nil {
		if err = guard(tx); err != nil {
			return "", 0, err
		}
	}
	if err = checkDriveClientGrant(tx, client); err != nil {
		return "", 0, err
	}
	if err = checkDriveDestination(tx, parent, owner, admin); err != nil {
		return "", 0, err
	}
	n := database.GetUniqueFilename(tx, parent, name, true, 0, owner)
	p := path.Join(parent, n)
	if err = checkDriveRestrictedRoot(tx, p, admin); err != nil {
		return "", 0, err
	}
	id, err := database.InsertAndGetID(tx, "INSERT INTO files (filename,path,is_folder,owner) VALUES (?,?,1,?)", n, parent, owner)
	if err != nil {
		return "", 0, err
	}
	if err = database.RecordDriveActivity(tx, owner, database.DriveFolderCreated, id, n, parent, 0); err != nil {
		return "", 0, err
	}
	if guard != nil {
		if err = guard(tx); err != nil {
			return "", 0, err
		}
	}
	if err = tx.Commit(); err != nil {
		return "", 0, err
	}
	return p, id, nil
}
func createDriveFolder(parent, name, owner string, admin bool, client *driveReadClient) (string, error) {
	p, _, e := createDriveFolderWithID(parent, name, owner, admin, client)
	return p, e
}

type driveImportCounts struct{ Imported, Skipped, Failed, Folders int }

func driveFinalResult(c driveImportCounts, total int, cancelled bool) (string, int, string) {
	msg := fmt.Sprintf("Google Drive: %d imported · %d folders · %d skipped · %d failed", c.Imported, c.Folders, c.Skipped, c.Failed)
	if cancelled {
		pct := 0
		if total > 0 {
			pct = (c.Folders + c.Imported + c.Skipped + c.Failed) * 100 / total
			if pct > 99 {
				pct = 99
			}
		}
		return "cancelled", pct, msg
	}
	handled := c.Imported + c.Folders + c.Skipped + c.Failed
	if total <= 0 || handled != total {
		pct := 0
		if total > 0 {
			pct = max(0, min(99, handled*100/total))
		}
		return "error", pct, msg + " · incomplete import"
	}
	if c.Failed > 0 || c.Skipped > 0 {
		return "error", 100, msg
	}
	return "done", 100, msg
}
func driveDestinationIdentity(q database.Queryer, p, owner string, admin bool) (int64, error) {
	if err := checkDriveDestination(q, p, owner, admin); err != nil {
		return 0, err
	}
	if !needsFolderLookup(p, owner, admin) {
		return 0, nil
	}
	var id int64
	err := q.Get(&id, "SELECT id FROM files WHERE path=? AND filename=? AND owner=? AND is_folder=1 AND deleted_at IS NULL LIMIT 1", path.Dir(p), path.Base(p), owner)
	return id, err
}

func googleAccountScope(a workerOwner) string {
	if a.admin {
		sum := sha256.Sum256([]byte(a.username))
		return "admin:" + hex.EncodeToString(sum[:])
	}
	return fmt.Sprintf("child:%d", a.childID)
}
func ownsGoogleTask(c *gin.Context, task *tgclient.UploadStatus) bool {
	if task == nil || task.GoogleImport == nil || task.GoogleImport.AccountScope == "" {
		return false
	}
	a, err := captureWorkerOwner(c)
	return err == nil && task.Owner == a.username && task.GoogleImport.AccountScope == googleAccountScope(a)
}

// Revalidate the exact actual directory represented by this caller-owned import task.
func (h *Handler) handleGoogleTaskDestination(c *gin.Context, taskID string) {
	owner, admin := c.GetString("username"), c.GetBool("is_admin")
	if owner == "" {
		c.JSON(401, gin.H{"error": "unauthorized"})
		return
	}
	id, e := uuid.Parse(taskID)
	if e != nil || id.String() != taskID {
		c.JSON(400, gin.H{"error": "invalid_task_id"})
		return
	}
	task := tgclient.GetTask(taskID)
	if task == nil || task.Owner != owner || task.GoogleImport == nil || !ownsGoogleTask(c, task) {
		c.JSON(404, gin.H{"error": "task_not_found"})
		return
	}
	meta := task.GoogleImport
	reader, authErr := captureWorkerOwner(c)
	if authErr != nil || googleAccountScope(reader) != meta.AccountScope {
		c.JSON(404, gin.H{"error": "task_not_found"})
		return
	}
	if !meta.DestinationReady || meta.DestinationPath == "" {
		c.JSON(409, gin.H{"error": "drive_destination_not_ready"})
		return
	}
	dest, e := driveDestinationPath(meta.DestinationPath, owner, admin)
	if e != nil {
		sendDriveDestinationError(c, e)
		return
	}
	tx, e := database.RODB.Beginx()
	if e != nil {
		c.JSON(500, gin.H{"error": "drive_destination_list_failed"})
		return
	}
	defer tx.Rollback()
	scope, role, scopeErr := database.DriveAccountScope(tx, owner)
	if reader.check(tx) != nil || scopeErr != nil || role != admin || scope != meta.AccountScope {
		c.JSON(404, gin.H{"error": "task_not_found"})
		return
	}
	folderID, e := driveDestinationIdentity(tx, dest, owner, admin)
	if e != nil || folderID != meta.DestinationFolderID {
		c.JSON(404, gin.H{"error": "folder_not_found"})
		return
	}
	if tx.Commit() != nil {
		c.JSON(500, gin.H{"error": "drive_destination_list_failed"})
		return
	}
	c.Header("Cache-Control", "private, no-store")
	c.JSON(200, gin.H{"path": unmapPath(dest, owner, admin)})
}

type driveImportUpload func(context.Context, string, string, string, string, *config.Config, string, func(*database.WrappedTx) error) (int64, string, error)

func (h *Handler) processDrivePlan(ctx context.Context, cancel context.CancelFunc, client *driveReadClient, ref driveRef, task string, dest workerDestination, authority workerOwner, conflict string) {
	h.processDrivePlanWithUpload(ctx, cancel, client, ref, task, dest, authority, conflict, tgclient.ProcessAuthenticatedDriveUpload)
}
func (h *Handler) processDrivePlanWithUpload(ctx context.Context, cancel context.CancelFunc, client *driveReadClient, ref driveRef, task string, dest workerDestination, authority workerOwner, conflict string, upload driveImportUpload) {
	defer cancel()
	owner, admin := authority.username, authority.admin
	accountScope := googleAccountScope(authority)
	sameAccount := func() bool {
		scope, role, err := database.DriveAccountScope(database.RODB, owner)
		if err != nil || role != admin {
			return false
		}
		if admin {
			return true
		} // the one administrator; session separately verified
		return scope == accountScope
	}
	clearOldProjection := func() {
		tgclient.TaskMutex.Lock()
		delete(tgclient.UploadTasks, task)
		tgclient.TaskMutex.Unlock()
	}
	checkRoot := func(q database.Queryer) error {
		if err := authority.check(q); err != nil {
			return errors.New("drive_authorization_changed")
		}
		if err := checkDriveClientGrant(q, client); err != nil {
			return err
		}
		return dest.check(q, authority)
	}
	checkParent := func(q database.Queryer, parent workerDestination) error {
		if err := checkRoot(q); err != nil {
			return err
		}
		return parent.check(q, authority)
	}
	// Every actual metadata or file request made by this background client is
	// checked against the pinned session/account/grant/root. Never rebind a
	// recreated username or same-path replacement folder.
	client.authorize = func(ctx context.Context) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return checkRoot(database.RODB)
	}
	defer func() { <-driveImportSlots }()
	defer func() { tgclient.TaskMutex.Lock(); delete(tgclient.TaskCancels, task); tgclient.TaskMutex.Unlock() }()
	plan, e := client.plan(ctx, ref, maxGDriveEntries)
	if e != nil {
		if !sameAccount() {
			clearOldProjection()
			return
		}
		state := "error"
		if ctx.Err() != nil {
			state = "cancelled"
		}
		tgclient.UpdateGoogleImportTask(task, owner, state, "Google Drive: listing failed ("+e.Error()+")", ws.GoogleImportProgress{Finished: true, AccountScope: accountScope})
		return
	}
	counts := driveImportCounts{Skipped: plan.Skipped}
	total := len(plan.Files) + len(plan.Folders) + plan.Skipped
	meta := ws.GoogleImportProgress{AccountScope: accountScope, PlanReady: true, SourceName: plan.Name, SourceKind: plan.Kind, PlannedItems: total, PlannedFiles: len(plan.Files), PlannedFolders: len(plan.Folders), KnownBytes: plan.Bytes, UnknownSizes: plan.Unknown}
	publish := func(status, msg string, finished bool) {
		if !sameAccount() {
			clearOldProjection()
			return
		}
		meta.ImportedFiles = counts.Imported
		meta.CreatedFolders = counts.Folders
		meta.SkippedItems = counts.Skipped
		meta.FailedItems = counts.Failed
		meta.Finished = finished
		tgclient.UpdateGoogleImportTask(task, owner, status, msg, meta)
	}
	setDestination := func(p string, id int64) {
		meta.DestinationReady = true
		meta.DestinationPath = unmapPath(p, owner, admin)
		meta.DestinationFolderID = id
	}
	if plan.Kind == "file" && len(plan.Files) > 0 {
		if err := checkRoot(database.RODB); err != nil {
			counts.Failed += len(plan.Files)
			publish("error", "Google Drive: destination unavailable", true)
			return
		}
		setDestination(dest.path, dest.id)
	}
	publish("processing", "Google Drive: importing", false)
	dirs := map[string]workerDestination{"": dest}

	grantChanged := false
	cleanupPending := 0
	zeroUnsupported := 0
	for _, folder := range plan.Folders {
		if checkRoot(database.RODB) != nil {
			grantChanged = true
			break
		}
		if ctx.Err() != nil {
			break
		}
		if parent, ok := dirs[folder.Parent]; ok {
			p, id, err := createDriveFolderGuarded(parent.path, folder.Name, owner, admin, client, func(q database.Queryer) error {
				if err := ctx.Err(); err != nil {
					return err
				}
				return checkParent(q, parent)
			})
			if err == nil {
				dirs[folder.Rel] = workerDestination{p, id}
				counts.Folders++
				if folder.Parent == "" && plan.Kind == "folder" {
					setDestination(p, id)
				}
			} else {
				counts.Failed++
			}
		} else {
			counts.Failed++
		}
		publish("processing", "Google Drive: importing", false)
	}
	// Reserve deterministic names in plan order before interleaving files.
	// The exact name is checked again inside each guarded insert transaction.
	var jobs []driveFileJob
	claims := driveNameClaims{}
	for _, f := range plan.Files {
		if grantChanged || checkRoot(database.RODB) != nil {
			grantChanged = true
			break
		}
		if ctx.Err() != nil {
			break
		}
		parent, ok := dirs[f.Parent]
		if !ok || checkParent(database.RODB, parent) != nil {
			counts.Failed++
			continue
		}
		// Ordinary storage currently has no supported visible/downloadable zero
		// representation without a Telegram message. Do not create hidden rows
		// or claim successful imports for these source items.
		if f.Size == 0 {
			counts.Skipped++
			zeroUnsupported++
			continue
		}
		name, skip, err := driveClaimFilename(database.RODB, claims, parent.path, f.Name, owner, conflict)
		if err != nil {
			counts.Failed++
			continue
		}
		if skip {
			counts.Skipped++
			continue
		}
		f.Name = name
		jobs = append(jobs, driveFileJob{file: f, parent: parent.path, parentID: parent.id})
	}
	publish("processing", "Google Drive: importing", false)
	if !grantChanged && ctx.Err() == nil && len(jobs) > 0 {
		budget := newDriveByteBudget(maxGDriveJobBytes)
		workers := driveImportConcurrency(h.cfg.UploadConcurrency)
		runDriveFilePool(ctx, workers, jobs, func(workerCtx context.Context, job driveFileJob) (out driveFileResult) {
			f, parent := job.file, workerDestination{job.parent, job.parentID}
			check := func() driveFileResult {
				if checkRoot(database.RODB) != nil {
					return driveFileGrantChanged
				}
				if workerCtx.Err() != nil || checkParent(database.RODB, parent) != nil {
					return driveFileFailed
				}
				return driveFileImported // authorized to continue, not a commit claim
			}
			if status := check(); status != driveFileImported {
				return status
			}
			allow, err := budget.reserve(workerCtx, f)
			if err != nil {
				return driveFileFailed
			}
			finishedBudget := false
			defer func() {
				if !finishedBudget {
					budget.finish(allow, 0)
				}
			}()
			release, err := driveTempReservations.take(workerCtx, allow, func() (int64, error) {
				return driveTempFree(h.cfg.TempDir)
			})
			if err != nil {
				return driveFileFailed
			}
			defer release()
			if status := check(); status != driveFileImported {
				return status
			}
			// Each worker owns only a shallow copy of the immutable client config;
			// transport/grant shared, authorization callback exact to its parent.
			fileClient := *client
			fileClient.authorize = func(ctx context.Context) error {
				if err := ctx.Err(); err != nil {
					return err
				}
				return checkParent(database.RODB, parent)
			}
			pathname, n, err := fileClient.download(workerCtx, f, h.cfg.TempDir, allow)
			if pathname != "" {
				defer func() {
					if !cleanupDriveTemp(pathname) {
						out |= driveFileCleanupPending
						log.Print("[Google Drive] temporary cleanup requires review; retained bytes accounted in free-space checks")
					}
				}()
			}
			within := budget.finish(allow, n)
			finishedBudget = true
			if status := check(); status != driveFileImported {
				return status
			}
			if err != nil || !within {
				return driveFileFailed
			}
			if n == 0 {
				return driveFileZeroUnsupported
			}
			_, _, err = upload(workerCtx, pathname, f.Name, parent.path, f.MIME, h.cfg, owner, func(tx *database.WrappedTx) error {
				if err := workerCtx.Err(); err != nil {
					return err
				}
				return checkParent(tx, parent)
			})
			if err == nil {
				return driveFileImported
			}
			if checkRoot(database.RODB) != nil {
				return driveFileGrantChanged
			}
			if conflict == "skip" && errors.Is(err, tgclient.ErrDriveImportNameConflict) {
				return driveFileSkipped
			}
			return driveFileFailed
		}, func(out driveFileResult) {
			if out&driveFileCleanupPending != 0 {
				cleanupPending++
			}
			switch out &^ driveFileCleanupPending {
			case driveFileImported:
				counts.Imported++
			case driveFileSkipped:
				counts.Skipped++
			case driveFileZeroUnsupported:
				counts.Skipped++
				zeroUnsupported++
			case driveFileGrantChanged:
				grantChanged = true
				counts.Failed++
			default:
				counts.Failed++
			}
			publish("processing", "Google Drive: importing", false)
		})
	}
	status, _, msg := driveFinalResult(counts, total, ctx.Err() != nil)
	if ctx.Err() == nil && (grantChanged || checkRoot(database.RODB) != nil) {
		status = "error"
		msg += " · authorization or destination changed; remaining items not imported"
	}
	if zeroUnsupported > 0 {
		msg += fmt.Sprintf(" · %d zero-byte file(s) skipped; storage does not support empty files", zeroUnsupported)
	}
	if cleanupPending > 0 {
		msg += fmt.Sprintf(" · %d temporary cleanup(s) require review", cleanupPending)
	}
	publish(status, msg, true)
}
func (h *Handler) handleDriveBrowse(c *gin.Context, req driveImportRequest) {
	user, admin := c.GetString("username"), c.GetBool("is_admin")
	mode, e := selectGDriveMode(req.AuthMode, user, privateDriveOwner(), admin, false, drivePrivateConnected(user, admin))
	if req.AuthMode != "private" || e != nil || mode != "private" {
		c.JSON(403, gin.H{"error": "gdrive_private_not_available"})
		return
	}
	select {
	case drivePreviewSlots <- struct{}{}:
		defer func() { <-drivePreviewSlots }()
	default:
		c.JSON(429, gin.H{"error": "drive_busy"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
	defer cancel()
	grantID := privateDriveGrantID()
	client := newDriveReadClient("", func(ctx context.Context) string { return getValidDriveAccessToken(ctx, user, grantID) })
	client.grantID = grantID
	client.grantOwner = user
	if checkDriveClientGrant(database.RODB, client) != nil {
		c.JSON(403, gin.H{"error": "gdrive_private_not_available"})
		return
	}
	page, e := client.browse(ctx, req.BrowseFolder, req.BrowsePage)
	if e != nil {
		c.JSON(400, gin.H{"error": "drive_browse_failed", "reason": e.Error()})
		return
	}
	c.JSON(200, page)
}
