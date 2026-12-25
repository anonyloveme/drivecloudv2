package api

import (
	"crypto/subtle"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"net/http"
	"sync"
	"telecloud/database"
	"time"
)

const setupCookieName = "setup_session"
const setupLeaseTTL = 2 * time.Hour

// First-run setup has no owner account yet. Claim a single in-memory lease on
// the first CSRF-checked config/auth start; all sensitive reads and mutations
// then need the unguessable HttpOnly cookie. If an admin already exists,
// setupAuthMiddleware also requires the owner account session.
type setupLease struct {
	mu           sync.Mutex
	token        string
	expires      time.Time
	ownerSession string
	authStarted  bool
}

func (l *setupLease) gate(claim, startsAuth, read bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		c.Header("Referrer-Policy", "no-referrer")
		c.Header("Cross-Origin-Resource-Policy", "same-origin")
		l.mu.Lock()
		now := time.Now()
		anonymous := database.GetSetting("admin_username") == ""
		accountSession, _ := c.Cookie("session_token")
		cookie, _ := c.Cookie(setupCookieName)
		if l.token == "" || !now.Before(l.expires) {
			if !claim {
				l.mu.Unlock()
				c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "setup_session_required"})
				return
			}
			l.token = uuid.NewString() + uuid.NewString()
			l.ownerSession = ""
			if !anonymous {
				l.ownerSession = accountSession
			}
			l.authStarted = false
		} else if subtle.ConstantTimeCompare([]byte(cookie), []byte(l.token)) != 1 || (l.ownerSession != "" && l.ownerSession != accountSession) {
			l.mu.Unlock()
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "setup_session_in_use"})
			return
		}

		if read && !l.authStarted {
			l.mu.Unlock()
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "setup_auth_not_started"})
			return
		}
		l.expires = now.Add(setupLeaseTTL)
		token := l.token
		l.mu.Unlock()
		c.SetSameSite(http.SameSiteStrictMode)
		c.SetCookie(setupCookieName, token, int(setupLeaseTTL.Seconds()), "/", "", c.Request.TLS != nil || isSecure(), true)
		c.Next()
		if startsAuth && c.Writer.Status() < 400 {
			l.mu.Lock()
			if l.token == token {
				l.authStarted = true
			}
			l.mu.Unlock()
		}
	}
}

// Keep direct admin bootstrap compatible when no setup flow exists. Once an
// anonymous setup lease exists, another browser cannot race to create admin.
func (l *setupLease) guardAdminCreation() gin.HandlerFunc {
	return func(c *gin.Context) {
		l.mu.Lock()
		token, _ := c.Cookie(setupCookieName)
		allowed := l.token == "" || !time.Now().Before(l.expires) || subtle.ConstantTimeCompare([]byte(token), []byte(l.token)) == 1
		l.mu.Unlock()
		if !allowed {
			c.AbortWithStatusJSON(403, gin.H{"error": "setup_session_in_use"})
			return
		}
		c.Next()
	}
}
