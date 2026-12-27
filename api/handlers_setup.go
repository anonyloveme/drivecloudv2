package api

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"telecloud/config"
	"telecloud/database"
	"telecloud/tgclient"
	"telecloud/utils"
	"telecloud/writers"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"
	"rsc.io/qr"
)

// readSetupAdministrator distinguishes a genuinely absent first-run admin from
// a database failure. A failed read must not grant access to setup metadata.
func readSetupAdministrator() (string, error) {
	var name string
	err := database.RODB.Get(&name, "SELECT value FROM settings WHERE key = ?", "admin_username")
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return name, err
}

func setupMetadataHeaders(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	c.Header("Referrer-Policy", "no-referrer")
	c.Header("Cross-Origin-Resource-Policy", "same-origin")
	c.Writer.Header().Add("Vary", "Cookie")
}

func (h *Handler) handleGetSetup(c *gin.Context) {
	setupMetadataHeaders(c)
	adminUser, err := readSetupAdministrator()
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "status_unavailable"})
		return
	}
	token, _ := c.Cookie("session_token")
	sessionUsername := database.LookupSessionUser(token)
	isAdmin := adminUser != "" && sessionUsername == adminUser
	if adminUser != "" && !isAdmin {
		c.Redirect(http.StatusFound, "/v2/login")
		return
	}
	setCSRFCookie(c)

	apiIDShow, groupShow := "", ""
	if isAdmin {
		apiIDShow = database.GetSetting("api_id")
		groupShow = h.cfg.LogGroupID
	} else {
		// Fresh installs expose only metadata supplied by this exact setup
		// lease. Never disclose stored values from an expired/previous lease.
		apiIDShow, groupShow = h.setupLease.anonymousMetadata(c)
	}
	c.HTML(http.StatusOK, "setup.html", gin.H{
		"version":         h.cfg.Version,
		"api_id":          apiIDShow,
		"api_hash":        "",
		"has_default_api": config.DefaultAPIIDStr != "" && config.DefaultAPIIDStr != "0",
		"log_group_id":    groupShow,
		"admin_exists":    adminUser != "",
	})
}

func (h *Handler) handlePostSetup(c *gin.Context) {
	adminUser := database.GetSetting("admin_username")
	if adminUser != "" {
		c.JSON(http.StatusForbidden, gin.H{"error": "already setup"})
		return
	}

	// Same per-IP rate limit as /login to slow down anyone who slips past the
	// setup-token gate (e.g. local actors).
	ip := c.ClientIP()
	if v, _ := loginAttempts.Load(ip); v != nil {
		att := v.(loginAttempt)
		if att.count >= 5 && time.Since(att.last) < 15*time.Minute {
			c.JSON(http.StatusTooManyRequests, gin.H{"error": "too_many_requests"})
			return
		}
	}

	username := c.PostForm("username")
	password := c.PostForm("password")

	if username == "" || password == "" {
		bumpAttempt(ip)
		c.JSON(http.StatusBadRequest, gin.H{"error": "username and password required"})
		return
	}

	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to hash password"})
		return
	}

	database.SetSetting("admin_username", username)
	database.SetSetting("admin_password_hash", string(hashedPassword))
	database.SetSetting("webdav_enabled", "false")

	// Create session
	sessionToken, err := database.CreateSession(username)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create session"})
		return
	}
	c.SetCookie("session_token", sessionToken, int(database.SessionTTL.Seconds()), "/", "", isSecure(), true)

	database.LogAuditFromCtx(c, username, database.AuditActionSetupComplete, "", database.AuditStatusOK)
	c.JSON(http.StatusOK, gin.H{"status": "success"})
}

func (h *Handler) handleSetupConfig(c *gin.Context) {
	restoreDefault := c.PostForm("restore_default") == "true"
	siteURL := strings.TrimRight(c.PostForm("site_url"), "/")

	if restoreDefault {
		database.DeleteSetting("api_id")
		database.DeleteSetting("api_hash")
		database.SetSetting("site_url", siteURL)

		h.cfg.APIID = 0
		h.cfg.APIHash = ""
		h.cfg.LoadFromDB(database.GetSetting)
		clearID := ""
		h.setupLease.rememberSetupMetadata(c, &clearID, nil)

		database.LogAuditFromCtx(c, database.GetSetting("admin_username"), database.AuditActionSetupConfig, "api_credentials_default", database.AuditStatusOK)
		c.JSON(http.StatusOK, gin.H{"status": "success"})
		return
	}

	apiID, _ := strconv.Atoi(c.PostForm("api_id"))
	apiHash := c.PostForm("api_hash")

	if apiID == 0 || apiHash == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "API_ID and API_HASH required"})
		return
	}

	database.SetSetting("api_id", strconv.Itoa(apiID))
	database.SetSetting("api_hash", apiHash)
	database.SetSetting("site_url", siteURL)

	h.cfg.APIID = apiID
	h.cfg.APIHash = apiHash
	configuredID := strconv.Itoa(apiID)
	h.setupLease.rememberSetupMetadata(c, &configuredID, nil)

	database.LogAuditFromCtx(c, database.GetSetting("admin_username"), database.AuditActionSetupConfig, "api_credentials", database.AuditStatusOK)
	c.JSON(http.StatusOK, gin.H{"status": "success"})
}

func (h *Handler) handleSetupTGPhone(c *gin.Context) {
	phone := c.PostForm("phone")
	if err := tgclient.StartWebAuth(h.cfg); err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "writer_admission_fenced"})
		return
	}
	wa := tgclient.GetActiveWebAuth()
	if wa != nil {
		wa.SubmitPhone(phone)
	}
	c.JSON(http.StatusOK, gin.H{"status": "success"})
}

func (h *Handler) handleSetupTGQR(c *gin.Context) {
	if err := tgclient.StartQRAuth(h.cfg); err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "writer_admission_fenced"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "success"})
}

func (h *Handler) handleSetupTGQRImage(c *gin.Context) {
	wa := tgclient.GetActiveWebAuth()
	if wa == nil {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}

	url := wa.GetQRURL()
	if url == "" {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	code, err := qr.Encode(url, qr.M)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "QR generation failed"})
		return
	}

	c.Header("Content-Type", "image/png")
	c.Header("Cache-Control", "no-store")
	c.Writer.Write(code.PNG())
}

func (h *Handler) handleSetupTGCode(c *gin.Context) {
	code := c.PostForm("code")
	wa := tgclient.GetActiveWebAuth()
	if wa != nil && (wa.GetState() == "code" || wa.GetState() == "code_error") {
		wa.SubmitCode(code)
		c.JSON(http.StatusOK, gin.H{"status": "success"})
	} else {
		c.JSON(http.StatusBadRequest, gin.H{"error": "SESSION_EXPIRED"})
	}
}

func (h *Handler) handleSetupTGPassword(c *gin.Context) {
	password := c.PostForm("password")
	wa := tgclient.GetActiveWebAuth()
	if wa != nil && (wa.GetState() == "password" || wa.GetState() == "password_error") {
		wa.SubmitPassword(password)
		c.JSON(http.StatusOK, gin.H{"status": "success"})
	} else {
		c.JSON(http.StatusBadRequest, gin.H{"error": "SESSION_EXPIRED"})
	}
}

func (h *Handler) handleSetupTGCancel(c *gin.Context) {
	wa := tgclient.GetActiveWebAuth()
	if wa != nil {
		wa.Cancel(fmt.Errorf("USER_CANCELLED"))
	}
	c.JSON(http.StatusOK, gin.H{"status": "success"})
}

func (h *Handler) handleSetupTGTestLogGroup(c *gin.Context) {
	logGroupID := c.PostForm("log_group_id")
	if logGroupID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "log_group_id required"})
		return
	}

	database.SetSetting("log_group_id", logGroupID)
	tgclient.SetStorageLogGroup(h.cfg, logGroupID)

	tgclient.SkipBotPool = true
	if err := tgclient.VerifyLogGroup(c.Request.Context(), h.cfg); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	h.setupLease.rememberSetupMetadata(c, nil, &logGroupID)
	h.startTG(h.cfg)
	c.JSON(http.StatusOK, gin.H{"status": "success"})
}

func (h *Handler) handleSetupRestart(c *gin.Context) {
	adminUser := database.GetSetting("admin_username")
	if adminUser == "" {
		c.JSON(http.StatusForbidden, gin.H{"error": "setup not finished"})
		return
	}
	// Restart is process lifetime activity, not merely the HTTP response.
	// Never report safe_to_stop if a manual restart is already scheduled.
	if !writers.ReserveRestart() {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "writer_admission_fenced"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "restarting"})
	go h.restartApp()
}

func (h *Handler) handleSystemStatus(c *gin.Context) {
	setupMetadataHeaders(c)
	adminUser, err := readSetupAdministrator()
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "status_unavailable"})
		return
	}
	token, _ := c.Cookie("session_token")
	sessionUsername := database.LookupSessionUser(token)
	isAdmin := sessionUsername != "" && sessionUsername == adminUser
	ready := tgclient.IsSystemReady()
	// The public status is required for routing/login/setup; make it an
	// explicit allowlist. Operational booleans are not private settings.
	response := gin.H{
		"authorized":      tgclient.IsAuthorized(),
		"ready":           ready,
		"running":         tgclient.IsRunning(),
		"admin_exists":    adminUser != "",
		"authenticated":   sessionUsername != "",
		"is_admin":        isAdmin,
		"setup_complete":  adminUser != "" && ready,
		"has_default_api": config.DefaultAPIIDStr != "" && config.DefaultAPIIDStr != "0",
	}
	if isAdmin {
		// Do not return host disk capacity or storage peer ID to signed-out
		// clients or child accounts.
		total, free, _ := utils.GetDiskSpace(".")
		response["storage_total"] = total
		response["storage_free"] = free
		response["log_group_id"] = h.cfg.LogGroupID
	} else if adminUser == "" {
		// An anonymous setup lease can resume *its own* verified group only;
		// no previous lease's saved metadata or host disk can be read.
		if _, group := h.setupLease.anonymousMetadata(c); group != "" {
			response["log_group_id"] = group
		}
	}
	c.JSON(http.StatusOK, response)
}

func (h *Handler) handleSetupTGStatus(c *gin.Context) {
	wa := tgclient.GetActiveWebAuth()
	if wa != nil {
		state, version, errCode, transient := wa.StatusSnapshot()
		marker := ""
		if version > 0 {
			marker = strconv.FormatUint(version, 10)
		}
		c.JSON(200, gin.H{"authorized": state == "success", "authState": state, "qr_url": marker, "transient_error": transient, "error": errCode})
		return
	}
	c.JSON(200, gin.H{"authorized": tgclient.IsAuthorized(), "authState": "none"})
}

type VerifyBotsRequest struct {
	Tokens []string `json:"tokens"`
}

type BotVerifyResult struct {
	Token  string `json:"token"`
	Status string `json:"status"` // "success" or "error"
	Error  string `json:"error,omitempty"`
}

func (h *Handler) handleSetupTGVerifyBots(c *gin.Context) {
	// Once an admin exists, setupCheckMiddleware already restricts this route to
	// the admin session. Allow the wizard to resume/finish bot verification.
	var req VerifyBotsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}

	results := make([]BotVerifyResult, len(req.Tokens))

	verifiedCount := 0
	for i, token := range req.Tokens {
		token = strings.TrimSpace(token)
		if token == "" {
			results[i] = BotVerifyResult{Token: token, Status: "error", Error: "Empty token"}
			continue
		}

		// If this is not the first token we actually verify, sleep to avoid flooding
		if verifiedCount > 0 {
			time.Sleep(1200 * time.Millisecond)
		}
		verifiedCount++

		err := tgclient.VerifyBotToken(c.Request.Context(), h.cfg, token)
		if err != nil {
			results[i] = BotVerifyResult{
				Token:  token,
				Status: "error",
				Error:  err.Error(),
			}
		} else {
			results[i] = BotVerifyResult{
				Token:  token,
				Status: "success",
			}
		}
	}

	var validTokens []string
	for _, res := range results {
		if res.Status == "success" {
			validTokens = append(validTokens, res.Token)
		}
	}

	tokensStr := strings.Join(validTokens, ",")
	database.SetSetting("bot_tokens", tokensStr)

	h.cfg.BotTokens = validTokens

	c.JSON(http.StatusOK, gin.H{
		"results": results,
	})
}
