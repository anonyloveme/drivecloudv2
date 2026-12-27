package api

import (
	"context"
	"html/template"
	"io/fs"
	"net/http"
	"strings"
	"telecloud/config"
	"telecloud/s3"
	"telecloud/webdav"

	"github.com/gin-gonic/gin"
)

// indexHTML caches the SPA index.html content at startup.
var indexHTML []byte

// InitSPA reads and caches the SPA index.html from the dist filesystem.
// Call once at startup before the server begins accepting requests.
func InitSPA(distFS fs.FS) {
	data, err := fs.ReadFile(distFS, "index.html")
	if err != nil {
		panic("Failed to read web-next/dist/index.html: " + err.Error())
	}
	indexHTML = data
}

// serveIndex serves the cached SPA index.html with no-cache headers.
func serveIndex(c *gin.Context) {
	c.Header("Cache-Control", "no-cache, no-store, must-revalidate")
	c.Header("Pragma", "no-cache")
	c.Header("Expires", "0")
	c.Data(http.StatusOK, "text/html; charset=utf-8", indexHTML)
}

type WorkerLifecycleOptions struct {
	Defer  bool
	Backup *SecureBackupRuntimeRef
}
type WorkerLifecycle struct {
	Activate      func(context.Context) error
	Drain         func(context.Context)
	Parked        func() bool
	IdleForUpdate func() bool
}

// Compatibility wrapper preserves existing ordinary callers.
func SetupRouter(cfg *config.Config, distFS fs.FS, legacyFS fs.FS, startTG func(cfg *config.Config), restartApp func(), workerDrain ...*func(context.Context)) *gin.Engine {
	r, lifecycle := SetupRouterWithWorkerLifecycle(cfg, distFS, legacyFS, startTG, restartApp, WorkerLifecycleOptions{})
	if len(workerDrain) > 0 && workerDrain[0] != nil {
		*workerDrain[0] = lifecycle.Drain
	}
	return r
}
func SetupRouterWithWorkerLifecycle(cfg *config.Config, distFS fs.FS, legacyFS fs.FS, startTG func(cfg *config.Config), restartApp func(), opts WorkerLifecycleOptions) (*gin.Engine, WorkerLifecycle) {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(redactedRequestLogger(), redactedRecovery())
	r.SetTrustedProxies([]string{"127.0.0.0/8", "::1", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16"})
	r.RedirectTrailingSlash = false

	// Cache index.html at startup
	InitSPA(distFS)

	// Parse legacy templates from embedded web/templates
	tmpl, err := template.ParseFS(legacyFS, "templates/*")
	if err != nil {
		panic("Failed to parse legacy templates: " + err.Error())
	}
	r.SetHTMLTemplate(tmpl)

	h := NewHandlerWithWorkerMode(cfg, distFS, startTG, restartApp, opts.Defer)
	lifecycle := WorkerLifecycle{Activate: h.ActivateIsolatedWorker, Drain: h.DrainIsolatedWorker, Parked: h.IsolatedWorkerParked, IdleForUpdate: h.IsolatedWorkerIdleForUpdate}

	r.Use(securityHeadersMiddleware())
	r.Use(gzipMiddleware())
	r.Use(setupCheckMiddleware())

	// ──────────────────────────────────────────────
	// Static assets from web-next/dist
	// ──────────────────────────────────────────────

	// /assets/* — hashed filenames → long cache
	assetsFS, err := fs.Sub(distFS, "assets")
	if err == nil {
		fileServer := http.FileServer(http.FS(assetsFS))
		r.GET("/assets/*filepath", func(c *gin.Context) {
			c.Header("Cache-Control", "public, max-age=31536000, immutable")
			// Strip /assets prefix and serve
			c.Request.URL.Path = c.Param("filepath")
			fileServer.ServeHTTP(c.Writer, c.Request)
		})
	}

	// /favicon.svg
	r.GET("/favicon.svg", func(c *gin.Context) {
		c.Header("Cache-Control", "public, max-age=86400")
		data, err := fs.ReadFile(distFS, "favicon.svg")
		if err != nil {
			c.Status(http.StatusNotFound)
			return
		}
		c.Data(http.StatusOK, "image/svg+xml", data)
	})

	// ──────────────────────────────────────────────
	// Legacy static assets from web/static
	// ──────────────────────────────────────────────
	staticFS, err := fs.Sub(legacyFS, "static")
	if err == nil {
		staticHandler := http.FileServer(http.FS(staticFS))
		r.GET("/static/*filepath", func(c *gin.Context) {
			c.Header("Cache-Control", "public, max-age=86400")
			c.Request.URL.Path = c.Param("filepath")
			staticHandler.ServeHTTP(c.Writer, c.Request)
		})
	}

	// ──────────────────────────────────────────────
	// WebDAV + S3 (unchanged)
	// ──────────────────────────────────────────────
	webdavH := gin.WrapH(webdav.NewHandler(cfg))
	s3h := gin.WrapH(s3.NewHandler(cfg))

	methods := []string{
		"GET", "POST", "PUT", "PATCH", "HEAD", "OPTIONS", "DELETE", "CONNECT", "TRACE",
		"PROPFIND", "PROPPATCH", "MKCOL", "COPY", "MOVE", "LOCK", "UNLOCK",
	}
	for _, method := range methods {
		r.Handle(method, "/webdav", webdavH)
		r.Handle(method, "/webdav/*path", webdavH)
		r.Handle(method, "/s3", s3h)
		r.Handle(method, "/s3/*path", s3h)
	}

	// ──────────────────────────────────────────────
	// Legacy auth/setup page routes
	// ──────────────────────────────────────────────
	r.GET("/login", h.handleGetLogin)
	r.GET("/setup", h.handleGetSetup)
	r.GET("/reset-admin", h.handleGetResetAdmin)

	// /s/:token — public share landing (SPA handles password/content)
	r.GET("/s/:token", func(c *gin.Context) {
		publicShareHeaders(c)
		setCSRFCookie(c)
		serveIndex(c)
	})

	// Upload-only links deliberately have no read or download routes.
	r.GET("/r/:token", func(c *gin.Context) {
		c.Header("Referrer-Policy", "no-referrer")
		serveIndex(c)
	})
	r.GET("/r/:token/meta", h.handleFileRequestMeta)
	r.POST("/r/:token/verify", h.handleVerifyFileRequest)
	r.POST("/r/:token/upload", h.handleFileRequestUpload)

	// v2 auth/setup SPA pages. Explicit routes (instead of the NoRoute HTML
	// fallback) so fetch()/curl also get the shell and the CSRF cookie.
	serveV2SPA := func(c *gin.Context) {
		setCSRFCookie(c)
		serveIndex(c)
	}
	r.GET("/v2", func(c *gin.Context) {
		c.Redirect(http.StatusFound, "/")
	})
	r.GET("/v2/login", serveV2SPA)
	r.GET("/v2/setup", serveV2SPA)
	r.GET("/v2/setup/telegram", serveV2SPA)
	r.GET("/telegram-setup", func(c *gin.Context) {
		c.Redirect(http.StatusFound, "/v2/setup/telegram")
	})

	// ──────────────────────────────────────────────
	// POST endpoints (unchanged business logic)
	// ──────────────────────────────────────────────
	r.POST("/setup", csrfMiddleware(), h.setupLease.guardAdminCreation(), h.handlePostSetup)
	r.POST("/login", h.handlePostLogin)
	r.POST("/logout", csrfMiddleware(), h.handleLogout)
	r.POST("/reset-admin", csrfMiddleware(), h.handlePostResetAdmin)

	// ──────────────────────────────────────────────
	// Setup APIs
	//
	// Mutating setup endpoints are only reachable while no admin exists (first
	// install) or from the admin session: otherwise a child account, or any
	// anonymous client holding only a CSRF cookie, could rewrite the Telegram
	// credentials, the log group or restart an initialised instance.
	// ──────────────────────────────────────────────
	canSetup := setupAuthMiddleware()
	r.POST("/api/setup/config", csrfMiddleware(), canSetup, h.setupLease.gate(true, false, false), h.handleSetupConfig)
	r.POST("/api/setup/tg/phone", csrfMiddleware(), canSetup, h.setupLease.gate(true, true, false), h.handleSetupTGPhone)
	r.POST("/api/setup/tg/qr", csrfMiddleware(), canSetup, h.setupLease.gate(true, true, false), h.handleSetupTGQR)
	r.GET("/api/setup/tg/qr/image", canSetup, h.setupLease.gate(false, false, true), h.handleSetupTGQRImage)
	r.POST("/api/setup/tg/code", csrfMiddleware(), canSetup, h.setupLease.gate(false, false, true), h.handleSetupTGCode)
	r.POST("/api/setup/tg/password", csrfMiddleware(), canSetup, h.setupLease.gate(false, false, true), h.handleSetupTGPassword)
	r.POST("/api/setup/tg/cancel", csrfMiddleware(), canSetup, h.setupLease.gate(false, false, true), h.handleSetupTGCancel)
	r.POST("/api/setup/tg/test-log-group", csrfMiddleware(), canSetup, h.setupLease.gate(false, false, true), h.handleSetupTGTestLogGroup)
	r.POST("/api/setup/tg/verify-bots", csrfMiddleware(), canSetup, h.handleSetupTGVerifyBots)
	r.POST("/api/setup/restart", csrfMiddleware(), canSetup, h.setupLease.gate(false, false, true), h.handleSetupRestart)
	r.GET("/api/system/status", h.handleSystemStatus)
	r.GET("/api/setup/tg/status", canSetup, h.setupLease.gate(false, false, true), h.handleSetupTGStatus)

	// ──────────────────────────────────────────────
	// Public Upload API (unchanged)
	// ──────────────────────────────────────────────
	r.POST("/api/upload-api/upload", h.handlePublicUploadAPI)
	r.POST("/api/upload-api/remote", h.handlePublicRemoteUploadAPI)
	r.GET("/api/upload-api/tasks/:task_id", h.handleGetPublicTaskStatusAPI)
	r.DELETE("/api/upload-api/tasks/:task_id", h.handleDeletePublicTaskAPI)
	r.POST("/api/upload-api/share", h.handlePublicShareAPI)

	// ──────────────────────────────────────────────
	// Passkey Login (unchanged)
	// ──────────────────────────────────────────────
	r.GET("/api/passkey/login/begin", LoginPasskeyBegin)
	r.POST("/api/passkey/login/finish", LoginPasskeyFinish)

	// ──────────────────────────────────────────────
	// Sharing data routes (unchanged — NOT the /s/:token landing)
	// ──────────────────────────────────────────────
	r.GET("/s/:token/api/files", h.handleGetSharedFolderFiles)
	r.GET("/s/:token/meta", h.handleGetSharedFileMeta)
	r.GET("/s/:token/download", publicRateLimit(), h.handleDownloadSharedFile)
	r.POST("/s/:token/dl", publicRateLimit(), h.handleDownloadSharedFile)
	r.GET("/s/:token/thumb", h.handleGetSharedThumb)
	r.POST("/s/:token/verify", shareVerifyRateLimit(), h.handleVerifySharePassword)
	r.GET("/s/:token/file/:id/thumb", h.handleGetSharedFileThumbInFolder)

	// Heavy public endpoints — rate-limited
	rl := r.Group("", publicRateLimit())
	rl.GET("/s/:token/stream", h.handleStreamSharedFile)
	rl.GET("/s/:token/stream/:filename", h.handleStreamSharedFile)
	rl.GET("/s/:token/file/:id/stream", h.handleStreamSharedFileInFolder)
	rl.GET("/s/:token/file/:id/stream/:filename", h.handleStreamSharedFileInFolder)
	rl.GET("/s/:token/file/:id/dl", h.handleDownloadSharedFileInFolder)
	rl.GET("/s/:token/zip", h.handleDownloadSharedFolderZip)
	rl.GET("/s/:token/cbz/list", h.handleGetSharedComicPages)
	rl.GET("/s/:token/cbz/page", h.handleGetSharedComicPage)
	rl.HEAD("/s/:token/cbz/page", h.handleGetSharedComicPage)
	rl.GET("/s/:token/file/:id/cbz/list", h.handleGetSharedComicPages)
	rl.GET("/s/:token/file/:id/cbz/page", h.handleGetSharedComicPage)
	rl.HEAD("/s/:token/file/:id/cbz/page", h.handleGetSharedComicPage)
	rl.GET("/s/:token/epub/meta", h.handleGetSharedEpubMeta)
	rl.GET("/s/:token/epub/resource/*path", h.handleGetSharedEpubResource)
	rl.HEAD("/s/:token/epub/resource/*path", h.handleGetSharedEpubResource)
	rl.GET("/s/:token/file/:id/epub/meta", h.handleGetSharedEpubMeta)
	rl.GET("/s/:token/file/:id/epub/resource/*path", h.handleGetSharedEpubResource)
	rl.HEAD("/s/:token/file/:id/epub/resource/*path", h.handleGetSharedEpubResource)
	rl.GET("/dl/:token", h.handleGetDirectDownload)

	// ──────────────────────────────────────────────
	// Protected API group (unchanged)
	// ──────────────────────────────────────────────
	api := r.Group("/api")
	api.Use(authMiddleware())
	api.Use(csrfMiddleware())
	registerDatabaseOverview(api, currentBackupDatabase, actualBackupAdmin)
	registerBackupRuntimeRoutes(api, opts.Backup)
	registerVaultRoutes(api, cfg)
	{
		api.POST("/folders/:id/file-requests", h.handleCreateFileRequest)
		api.GET("/folders/:id/file-requests", h.handleListFileRequests)
		api.PATCH("/file-requests/:token", h.handleEditFileRequest)
		api.DELETE("/file-requests/:token", h.handleRevokeFileRequest)

		// Passkey Management
		api.GET("/passkey/register/begin", RegisterPasskeyBegin)
		api.POST("/passkey/register/finish", RegisterPasskeyFinish)
		api.GET("/passkeys", ListPasskeys)
		api.DELETE("/passkeys/:id", DeletePasskey)
		api.POST("/passkeys/:id/rename", RenamePasskey)

		// Settings
		api.POST("/settings/password", h.handlePostPassword)
		api.POST("/settings/bot-pool", h.handlePostBotPool)
		api.POST("/settings/webdav", h.handlePostWebDAV)
		api.POST("/settings/upload-api", h.handlePostUploadAPI)
		api.POST("/settings/upload-api/regenerate-key", h.handleRegenerateAPIKey)
		api.DELETE("/settings/upload-api/key", h.handleDeleteAPIKey)
		api.POST("/settings/s3", h.handlePostS3)
		api.POST("/settings/s3/credentials", h.handlePostS3Credentials)
		api.POST("/settings/child-s3", h.handlePostChildS3)
		api.GET("/settings/user", h.handleGetUserSettings)
		api.GET("/settings/admin", h.handleGetAdminSettings)
		registerUpdateRoutes(api)
		api.GET("/settings/migration-status", h.handleGetMigrationStatus)
		api.GET("/settings/bot-user", h.handleGetBotUserSettings)
		api.POST("/settings/bot-user", h.handlePostBotUserSettings)
		api.POST("/settings/user/theme", h.handlePostUserTheme)
		api.GET("/settings/child-api-key", h.handleGetChildAPIKey)
		api.POST("/settings/child-api-key", h.handlePostChildAPIKey)
		api.DELETE("/settings/child-api-key", h.handleDeleteChildAPIKey)
		api.POST("/settings/child-webdav", h.handlePostChildWebDAV)
		api.POST("/settings/child-api", h.handlePostChildAPI)
		api.POST("/settings/webauthn", h.handlePostWebAuthn)
		api.GET("/settings/backup", h.handleGetBackupStatus)
		api.POST("/settings/backup", h.handlePostBackup)
		api.POST("/settings/backup/toggle", h.handlePostBackupToggle)
		api.POST("/settings/restore", h.handlePostRestore)
		api.POST("/settings/restart", h.handlePostRestart)

		// Users
		api.GET("/users", h.handleGetUsers)
		api.POST("/users", h.handlePostUser)
		api.DELETE("/users/:username", h.handleDeleteUser)
		api.POST("/users/:username/reset-pass", h.handlePostUserResetPass)

		// Smart Home / Activity (owner-scoped, read-only)
		api.GET("/home", h.handleDriveHome)
		api.GET("/activity", h.handleDriveActivity)
		api.GET("/storage-history", h.handleDriveStorageHistory)
		// Files & Folders
		api.GET("/files", h.handleGetFiles)
		api.GET("/search", h.handleSearch)
		api.POST("/folders", h.handlePostFolders)
		api.POST("/upload", h.handlePostUpload)
		api.POST("/remote-upload", h.handlePostRemoteUpload)
		api.POST("/remote-upload/check", h.handlePostRemoteUploadCheck)
		api.GET("/tasks", h.handleGetTasks)
		api.POST("/cancel_upload", h.handleCancelUpload)
		api.POST("/actions/paste", h.handlePostPaste)
		api.GET("/trash", h.handleGetTrashFiles)
		api.GET("/shares", h.handleGetShares)
		api.DELETE("/trash", h.handleEmptyTrash)
		api.DELETE("/files/:id", h.handleDeleteFile)
		api.POST("/files/:id/restore", h.handleRestoreFile)
		api.DELETE("/files/:id/permanent", h.handlePermanentDeleteFile)
		api.PUT("/files/:id/rename", h.handleRenameFile)
		api.POST("/files/:id/share", h.handleShareFile)
		api.DELETE("/files/:id/share", h.handleRevokeShare)
		api.GET("/files/:id/thumb", h.handleGetThumb)
		api.GET("/files/:id/stream", h.handleStreamFile)
		api.GET("/files/:id/stream/:filename", h.handleStreamFile)
		api.GET("/files/:id/cbz/list", h.handleGetComicPages)
		api.GET("/files/:id/cbz/page", h.handleGetComicPage)
		api.HEAD("/files/:id/cbz/page", h.handleGetComicPage)
		api.GET("/files/:id/epub/meta", h.handleGetEpubMeta)
		api.GET("/files/:id/epub/resource/*path", h.handleGetEpubResource)
		api.HEAD("/files/:id/epub/resource/*path", h.handleGetEpubResource)
		api.GET("/files/:id/epub/resource-v2/*path", h.handleGetEpubResource)
		api.HEAD("/files/:id/epub/resource-v2/*path", h.handleGetEpubResource)
		api.GET("/progress/:task_id", h.handleGetProgress)
		api.GET("/upload/check/:task_id", h.handleGetUploadCheck)
		api.POST("/upload/check-exists", h.handlePostCheckExists)

		// YT-DLP
		api.GET("/ytdlp/status", h.handleGetYTDLPStatus)
		api.GET("/ytdlp/cookies/status", h.handleGetYTDLPCookiesStatus)
		api.POST("/ytdlp/cookies", h.handlePostYTDLPCookies)
		api.DELETE("/ytdlp/cookies", h.handleDeleteYTDLPCookies)
		api.GET("/proxy/image", h.handleGetProxyImage)
		api.POST("/ytdlp/formats", h.handlePostYTDLPFormats)
		api.POST("/ytdlp/download", h.handlePostYTDLPDownload)

		// Torrent
		api.GET("/torrent/status", h.handleGetTorrentStatus)
		api.POST("/torrent/add", h.handlePostTorrentAdd)
		api.POST("/torrent/upload", h.handlePostTorrentUpload)

		// Google Drive Import
		api.GET("/gdrive/status", h.handleGetGDriveStatus)
		api.POST("/gdrive/import", h.handlePostGDriveImport)
		api.POST("/gdrive/api-key", h.handlePostGDriveAPIKey)
		api.GET("/gdrive/oauth/start", h.handleGDriveOAuthStart)
		api.GET("/gdrive/oauth/status", h.handleGDriveOAuthStatus)
		api.POST("/gdrive/oauth/config", h.handlePostGDriveOAuthConfig)
		api.POST("/gdrive/oauth/disconnect", h.handleGDriveOAuthDisconnect)

		// WebSocket
		api.GET("/ws", h.handleWebSocket)
	}

	// Google Drive OAuth callback (public)
	r.GET("/api/gdrive/oauth/callback", h.handleGDriveOAuthCallback)

	// Private Download (auth required)
	r.GET("/download/:id", authMiddleware(), h.handleDownloadFile)
	r.GET("/download/folder/:id", authMiddleware(), h.handleDownloadFolder)
	r.POST("/download/bulk", authMiddleware(), h.handleDownloadBulk)

	// ──────────────────────────────────────────────
	// Root route — SPA index (must be after all explicit routes)
	// ──────────────────────────────────────────────
	r.GET("/", func(c *gin.Context) {
		setCSRFCookie(c)
		serveIndex(c)
	})

	// ──────────────────────────────────────────────
	// SPA fallback — NoRoute handler
	// ──────────────────────────────────────────────
	r.NoRoute(func(c *gin.Context) {
		path := c.Request.URL.Path
		method := c.Request.Method

		// Only handle GET/HEAD for SPA fallback
		if method != "GET" && method != "HEAD" {
			c.AbortWithStatusJSON(http.StatusNotFound, gin.H{"error": "not found"})
			return
		}

		// Do NOT serve SPA for API/file protocol paths
		prefixes := []string{"/api/", "/r/", "/webdav", "/s3", "/download/", "/dl/", "/static/"}
		for _, p := range prefixes {
			if strings.HasPrefix(path, p) {
				c.AbortWithStatusJSON(http.StatusNotFound, gin.H{"error": "not found"})
				return
			}
		}
		// /s/:token/data sub-routes are handled by explicit routes above.
		// If we reach NoRoute for /s/:token/*something*, it's a 404.
		if strings.HasPrefix(path, "/s/") && path != "/s" {
			// Check if it's a known share data prefix
			shareDataPrefixes := []string{
				"/s/", // We'll let the explicit routes handle known ones
			}
			_ = shareDataPrefixes
			// If it has a sub-path beyond the token, it's likely a data route miss
			parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
			if len(parts) > 2 {
				c.AbortWithStatusJSON(http.StatusNotFound, gin.H{"error": "not found"})
				return
			}
		}

		// For HTML requests (browser navigation), serve SPA
		accept := c.GetHeader("Accept")
		if strings.Contains(accept, "text/html") {
			setCSRFCookie(c)
			serveIndex(c)
			return
		}

		c.AbortWithStatusJSON(http.StatusNotFound, gin.H{"error": "not found"})
	})

	return r, lifecycle
}

type PasteRequest struct {
	Action      string `json:"action"`
	ItemIDs     []int  `json:"item_ids"`
	Destination string `json:"destination"`
}
