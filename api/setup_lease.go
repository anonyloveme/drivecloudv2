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
const setupContextTokenKey = "setup_lease_verified_token"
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
	apiID        string
	logGroupID   string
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
			l.apiID = ""
			l.logGroupID = ""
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
		c.Set(setupContextTokenKey, token)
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

// anonymousMetadata is a side-effect-free, non-refreshing read. A setup cookie
// is not an admin session; it may access only this anonymous lease's own
// explicit inputs, never values persisted by earlier leases.
func (l *setupLease) anonymousMetadata(c *gin.Context) (string, string) {
	cookie, _ := c.Cookie(setupCookieName)
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.token == "" || l.ownerSession != "" || !time.Now().Before(l.expires) ||
		subtle.ConstantTimeCompare([]byte(cookie), []byte(l.token)) != 1 {
		return "", ""
	}
	return l.apiID, l.logGroupID
}

// rememberSetupMetadata accepts only a lease token set by the server-side
// gate for this request. Tokens from an expired/replaced lease cannot write
// into the new lease's private metadata.
func (l *setupLease) rememberSetupMetadata(c *gin.Context, apiID, groupID *string) {
	token := c.GetString(setupContextTokenKey)
	l.mu.Lock()
	defer l.mu.Unlock()
	if token == "" || l.token == "" || !time.Now().Before(l.expires) ||
		subtle.ConstantTimeCompare([]byte(token), []byte(l.token)) != 1 {
		return
	}
	if apiID != nil {
		l.apiID = *apiID
	}
	if groupID != nil {
		l.logGroupID = *groupID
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
