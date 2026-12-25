package api

import (
	"bufio"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"telecloud/database"
	"telecloud/tgclient"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
)

type chunkState struct {
	sync.Mutex
	received         map[int]bool
	initialized      bool
	uploadStarted    bool // guards against double-trigger in concurrent chunk finalization
	cancelled        bool
	cancelProcessing context.CancelFunc
	owner            string
	filename         string
	path             string
	chunkSize        int64
	totalSize        int64
	totalChunks      int
	overwrite        bool
}

var (
	chunkTrackerSync sync.Map // map[string]*chunkState
	loginAttempts    sync.Map
	publicRL         = newPublicRateLimiter()
	shareVerifyRL    = newPublicRateLimiter()
)

type loginAttempt struct {
	count int
	last  time.Time
}

// publicRateLimit returns a gin middleware that limits requests per IP for
// public heavy endpoints (streaming, download, cbz/epub). 60 req/min per IP.
func publicRateLimit() gin.HandlerFunc {
	const maxReq = 60
	const window = time.Minute
	return func(c *gin.Context) {
		if !publicRL.allow(c.ClientIP(), time.Now(), maxReq, window) {
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{"error": "rate_limit_exceeded"})
			return
		}
		c.Next()
	}
}

// shareVerifyRateLimit has a separate quota so repeated bcrypt work cannot
// consume or bypass the download/streaming budget.
func shareVerifyRateLimit() gin.HandlerFunc {
	return func(c *gin.Context) {
		if !shareVerifyRL.allow(c.ClientIP(), time.Now(), 10, time.Minute) {
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{"error": "rate_limit_exceeded"})
			return
		}
		c.Next()
	}
}

const csrfCookieName = "csrf_token"
const csrfHeaderName = "X-CSRF-Token"

// generateCSRFToken creates a new random CSRF token
func generateCSRFToken() string {
	return uuid.New().String()
}

// isSecure checks if the application is running on HTTPS based on SITE_URL.
func isSecure() bool {
	siteURL := database.GetSetting("site_url")
	return strings.HasPrefix(siteURL, "https://")
}

// setCSRFCookie sets the CSRF cookie on a response.
// HttpOnly=false so JavaScript can read it to include in request headers.
func setCSRFCookie(c *gin.Context) string {
	token, err := c.Cookie(csrfCookieName)
	if err != nil || token == "" {
		token = generateCSRFToken()
	}
	c.SetCookie(csrfCookieName, token, 3600*24*7, "/", "", isSecure(), false)
	return token
}

// csrfMiddleware validates the X-CSRF-Token header against the csrf_token cookie.
// Applies to all state-changing methods: POST, PUT, PATCH, DELETE.
func csrfMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		method := c.Request.Method
		if method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions {
			c.Next()
			return
		}

		cookieToken, err := c.Cookie(csrfCookieName)
		if err != nil || cookieToken == "" {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "csrf token missing"})
			return
		}

		headerToken := c.GetHeader(csrfHeaderName)
		if headerToken == "" || headerToken != cookieToken {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "csrf token invalid"})
			return
		}

		c.Next()
	}
}

// isLegacyAuthPage returns true for legacy auth/setup pages that need a relaxed CSP.
func isLegacyAuthPage(path string) bool {
	return path == "/login" || path == "/setup" || path == "/reset-admin" || strings.HasPrefix(path, "/static/")
}

// securityHeadersMiddleware adds standard security headers to prevent common web attacks.
func securityHeadersMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("X-Frame-Options", "SAMEORIGIN")

		path := c.Request.URL.Path
		isEpubResource := strings.Contains(path, "/epub/resource/") || strings.Contains(path, "/epub/resource-v2/")
		isComicPage := strings.Contains(path, "/cbz/page")
		if isEpubResource || isComicPage {
			c.Header("Content-Security-Policy", "default-src 'none'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; sandbox")
		} else if isLegacyAuthPage(path) {
			c.Header("Content-Security-Policy",
				"default-src 'self'; "+
					"script-src 'self' 'unsafe-inline' 'unsafe-eval'; "+
					"style-src 'self' 'unsafe-inline'; "+
					"img-src 'self' data:; "+
					"font-src 'self' data:; "+
					"connect-src 'self'; "+
					"frame-ancestors 'self'")
		} else {
			c.Header("Content-Security-Policy",
				"default-src 'self'; "+
					"script-src 'self'; "+
					"style-src 'self' 'unsafe-inline' https://fonts.googleapis.com; "+
					"img-src 'self' data: blob:; "+
					"media-src 'self' blob:; "+
					"font-src 'self' data: https://fonts.gstatic.com; "+
					"connect-src 'self' ws: wss: https://fonts.googleapis.com https://fonts.gstatic.com; "+
					"frame-ancestors 'self'")
		}

		c.Header("Cross-Origin-Resource-Policy", "cross-origin")
		c.Header("Cross-Origin-Opener-Policy", "same-origin-allow-popups")
		c.Next()
	}
}

// setupAuthMiddleware gates the mutating setup endpoints. Before an admin
// exists the wizard must work signed-out, so everything is allowed. Once the
// instance is initialised only the admin session may reconfigure it.
func setupAuthMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		adminUser := database.GetSetting("admin_username")
		if adminUser == "" {
			c.Next()
			return
		}

		token, _ := c.Cookie("session_token")
		if user := database.LookupSessionUser(token); user != "" && user == adminUser {
			c.Next()
			return
		}

		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "forbidden"})
	}
}

// setupCheckMiddleware checks if the system needs initial configuration.
func setupCheckMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		path := c.Request.URL.Path
		adminUser := database.GetSetting("admin_username")

		// Always accessible: SPA shell, static assets, system status, legacy auth pages
		if path == "/api/system/status" ||
			strings.HasPrefix(path, "/assets/") ||
			path == "/favicon.svg" ||
			strings.HasPrefix(path, "/static/") ||
			strings.HasPrefix(path, "/api/setup") ||
			path == "/api/ws" ||
			path == "/login" ||
			path == "/reset-admin" {
			c.Next()
			return
		}

		// v2 auth/setup SPA pages — always serve the shell; the SPA and the
		// APIs enforce access. The legacy /login and /setup pages stay intact.
		if path == "/v2" || strings.HasPrefix(path, "/v2/") || path == "/telegram-setup" {
			c.Next()
			return
		}

		// File requests enforce availability and token scope in their own handlers.
		if strings.HasPrefix(path, "/r/") && adminUser != "" {
			c.Next()
			return
		}

		// SPA page routes — always serve the shell (SPA decides what to show)
		isSPAPage := path == "/" || strings.HasPrefix(path, "/s/")
		if isSPAPage {
			if adminUser == "" {
				c.Redirect(http.StatusFound, "/v2/setup")
				c.Abort()
				return
			}
			c.Next()
			return
		}

		// /setup (legacy template) — always accessible; handler does its own checks
		if path == "/setup" {
			if adminUser != "" {
				token, _ := c.Cookie("session_token")
				sessionUsername := database.LookupSessionUser(token)
				if sessionUsername == adminUser && tgclient.IsSystemReady() {
					c.Redirect(http.StatusFound, "/")
					c.Abort()
					return
				}
			}
			c.Next()
			return
		}

		// If setup not finished, redirect all non-setup pages to the v2 wizard.
		if adminUser == "" {
			c.Redirect(http.StatusFound, "/v2/setup")
			c.Abort()
			return
		}

		isSetupEndpoint := strings.HasPrefix(path, "/api/setup")

		if isSetupEndpoint {
			token, _ := c.Cookie("session_token")
			sessionUsername := database.LookupSessionUser(token)

			if sessionUsername != adminUser {
				if strings.HasPrefix(path, "/api/") {
					c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "unauthorized"})
				} else {
					c.Redirect(http.StatusFound, "/login")
				}
				return
			}

			c.Next()
			return
		}

		// If admin exists but Telegram system is not ready, handle accordingly
		if !tgclient.IsSystemReady() {
			if tgclient.IsRunning() && !tgclient.IsInitializationDone() {
				fmt.Println("[Drive] Telegram client is initializing. Serving 'Drive is starting up' page to:", c.Request.URL.Path)
				c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(`
						<!DOCTYPE html><html><head><meta http-equiv="refresh" content="3"><title>Starting up...</title>
						<style>body{font-family:system-ui,-apple-system,sans-serif;display:flex;align-items:center;justify-content:center;height:100vh;margin:0;background:#f8fafc;color:#334155;text-align:center;} h2{margin-bottom:8px;} p{color:#64748b;}</style>
						</head><body><div><h2>Drive is starting up</h2><p>Please wait a few seconds...</p></div></body></html>
					`))
				c.Abort()
				return
			}

			token, _ := c.Cookie("session_token")
			sessionUsername := database.LookupSessionUser(token)

			if sessionUsername == "" {
				c.Redirect(http.StatusFound, "/v2/login")
				c.Abort()
				return
			}

			if sessionUsername != adminUser {
				c.String(http.StatusForbidden, "System is in maintenance mode. Only admin can access.")
				c.Abort()
				return
			}

			if path != "/setup" {
				c.Redirect(http.StatusFound, "/v2/setup/telegram")
				c.Abort()
				return
			}
		}

		c.Next()
	}
}

// authMiddleware handles user authentication and session management.
func authMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		var sessionUsername string
		var isAdmin bool
		var forceChange bool

		token, _ := c.Cookie("session_token")
		sessionUsername = database.LookupSessionUser(token)
		if sessionUsername != "" {
			adminUser := database.GetSetting("admin_username")
			isAdmin = sessionUsername == adminUser

			if !isAdmin {
				database.RODB.Get(&forceChange, "SELECT force_password_change FROM child_accounts WHERE username = ?", sessionUsername)
			}
		}

		// Fallback to Basic Auth
		if sessionUsername == "" {
			user, password, hasAuth := c.Request.BasicAuth()
			if hasAuth {
				// Apply the same IP-based rate limiting as the login form
				ip := c.ClientIP()
				val, _ := loginAttempts.Load(ip)
				var att loginAttempt
				if val != nil {
					att = val.(loginAttempt)
					if att.count >= 5 && time.Since(att.last) < 15*time.Minute {
						c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{"error": "too_many_requests"})
						return
					}
				}

				var authOK bool
				adminUser := database.GetSetting("admin_username")
				adminPassHash := database.GetSetting("admin_password_hash")
				if user == adminUser && bcrypt.CompareHashAndPassword([]byte(adminPassHash), []byte(password)) == nil {
					sessionUsername = user
					isAdmin = true
					authOK = true
				} else {
					var child struct {
						Hash        string `db:"password_hash"`
						ForceChange int    `db:"force_password_change"`
					}
					err := database.RODB.Get(&child, "SELECT password_hash, force_password_change FROM child_accounts WHERE username = ?", user)
					if err == nil && bcrypt.CompareHashAndPassword([]byte(child.Hash), []byte(password)) == nil {
						sessionUsername = user
						isAdmin = false
						forceChange = child.ForceChange == 1
						authOK = true
					}
				}

				if authOK {
					loginAttempts.Delete(ip)
				} else {
					att.count++
					att.last = time.Now()
					loginAttempts.Store(ip, att)
				}
			}
		}

		if sessionUsername == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}

		// If password change is forced, only allow the password change API
		if forceChange && c.Request.URL.Path != "/api/settings/password" {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "force_password_change", "username": sessionUsername})
			return
		}

		c.Set("username", sessionUsername)
		c.Set("is_admin", isAdmin)
		c.Next()
	}
}

type gzipResponseWriter struct {
	gin.ResponseWriter
	writer io.Writer
}

func (g *gzipResponseWriter) Unwrap() http.ResponseWriter { return g.ResponseWriter }

func (g *gzipResponseWriter) Write(data []byte) (int, error) {
	// Handlers (notably http.FileServer and Gin's Data renderer) set
	// Content-Length from the uncompressed payload. Once gzip is enabled the
	// actual body is shorter, so keeping that header makes the client wait for
	// bytes that never arrive (ERR_CONTENT_LENGTH_MISMATCH / HTTP2 protocol
	// error). Let net/http use chunked transfer encoding instead.
	g.Header().Del("Content-Length")
	return g.writer.Write(data)
}

func (g *gzipResponseWriter) WriteString(s string) (int, error) {
	g.Header().Del("Content-Length")
	return g.writer.Write([]byte(s))
}

func (g *gzipResponseWriter) WriteHeader(code int) {
	g.Header().Del("Content-Length")
	g.ResponseWriter.WriteHeader(code)
}

func (g *gzipResponseWriter) WriteHeaderNow() {
	g.Header().Del("Content-Length")
	g.ResponseWriter.WriteHeaderNow()
}

// Hijack implements http.Hijacker to support WebSockets, WebDAV, and proxy protocols
func (g *gzipResponseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if hijacker, ok := g.ResponseWriter.(http.Hijacker); ok {
		return hijacker.Hijack()
	}
	return nil, nil, fmt.Errorf("underlying ResponseWriter does not implement http.Hijacker")
}

// Flush implements http.Flusher to support SSE, chunked streaming, and keep-alive responses
func (g *gzipResponseWriter) Flush() {
	// Flush the compressor first so its buffered bytes reach the underlying
	// writer before the response is flushed to the client.
	if gzw, ok := g.writer.(*gzip.Writer); ok {
		gzw.Flush()
	}
	if flusher, ok := g.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func gzipMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		// Only compress when client accepts gzip
		if !strings.Contains(c.GetHeader("Accept-Encoding"), "gzip") {
			c.Next()
			return
		}

		// Avoid compressing when Telegram is starting up
		if !tgclient.IsSystemReady() && tgclient.IsRunning() {
			c.Next()
			return
		}

		// Avoid compressing stream, download, WebDAV, S3, WebSocket, and large comic/epub page binary data
		path := c.Request.URL.Path
		if strings.Contains(path, "/stream") ||
			strings.Contains(path, "/dl") ||
			strings.Contains(path, "/download/") ||
			strings.Contains(path, "/cbz/page") ||
			strings.Contains(path, "/epub/resource") ||
			strings.HasPrefix(path, "/webdav") ||
			strings.HasPrefix(path, "/s3") ||
			strings.HasPrefix(path, "/api/ws") {
			c.Next()
			return
		}

		gz, err := gzip.NewWriterLevel(c.Writer, gzip.BestSpeed)
		if err != nil {
			c.Next()
			return
		}
		defer gz.Close()

		c.Header("Content-Encoding", "gzip")
		c.Header("Vary", "Accept-Encoding")

		c.Writer = &gzipResponseWriter{c.Writer, gz}
		c.Next()
	}
}
