package api

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"
	"telecloud/database"
	"telecloud/updater/bootstrapauth"
)

const (
	bootstrapOriginEnv = "DRIVECLOUD_BOOTSTRAP_ENROLLMENT_ORIGIN"
	bootstrapOrigin    = "http://localhost:18191"
	bootstrapHost      = "localhost:18191"
	bootstrapVersion   = "2.0.2"
)

// This route cannot derive the private origin from request headers. The explicit
// app provisioning flag only permits the fixed, loopback-forwarded entry.
// The root bootstrap peer independently proves it is still safe and pending.
func bootstrapPrivate(r *http.Request) bool {
	return os.Getenv(bootstrapOriginEnv) == bootstrapOrigin && r.Host == bootstrapHost
}

type bootstrapHTTP struct {
	enabled   func(*http.Request) bool
	identity  func(context.Context, string, string) (string, string, bool)
	available func(context.Context) error
	begin     func(context.Context) (bootstrapauth.Challenge, error)
	confirm   func(context.Context, string, string, string) (bootstrapauth.Receipt, error)
}

func registerBootstrapRoutes(g *gin.RouterGroup) {
	bootstrapHTTP{bootstrapPrivate, bootstrapAdminIdentity, bootstrapauth.Available, bootstrapauth.Begin, bootstrapauth.Confirm}.routes(g)
}

// Re-check primary admin, unexpired session and exact current credential version
// in one local read. No raw token, username, password or verifier is returned
// to the privileged host. These digests match the ordinary updater actor pins.
func bootstrapAdminIdentity(ctx context.Context, session, username string) (string, string, bool) {
	if ctx.Err() != nil || database.RODB == nil {
		return "", "", false
	}
	rows, err := database.RODB.QueryxContext(ctx, `SELECT s.username,s.expires_at,p.value FROM sessions s JOIN settings a ON a.key='admin_username' AND a.value=s.username JOIN settings p ON p.key='admin_password_hash' WHERE s.token=? AND s.username=? AND length(s.username) BETWEEN 1 AND 255 AND length(p.value)=60 LIMIT 2`, session, username)
	if err != nil {
		return "", "", false
	}
	defer rows.Close()
	var actor, hash string
	var expiry time.Time
	if !rows.Next() || rows.Scan(&actor, &expiry, &hash) != nil || rows.Next() || rows.Err() != nil || actor != username || len(actor) == 0 || len(actor) > 1024 || len(hash) != 60 || !expiry.After(time.Now()) {
		return "", "", false
	}
	cost, err := bcrypt.Cost([]byte(hash))
	if err != nil || cost < bcrypt.DefaultCost || cost > 14 {
		return "", "", false
	}
	a, k := sha256.Sum256([]byte(actor)), sha256.Sum256([]byte(hash))
	return hex.EncodeToString(a[:]), hex.EncodeToString(k[:]), true
}

func validBootstrapChallenge(id string) bool {
	if len(id) != 64 || strings.ToLower(id) != id || id == strings.Repeat("0", 64) {
		return false
	}
	b, e := hex.DecodeString(id)
	return e == nil && len(b) == 32
}

func parseBootstrapConfirm(r *http.Request) (string, bool) {
	media, _, e := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if e != nil || media != "application/json" || r.ContentLength <= 0 || r.ContentLength > 256 || len(r.TransferEncoding) != 0 {
		return "", false
	}
	d := json.NewDecoder(io.LimitReader(r.Body, 257))
	t, e := d.Token()
	if e != nil || t != json.Delim('{') {
		return "", false
	}
	t, e = d.Token()
	if e != nil || t != "challenge_id" {
		return "", false
	}
	var id string
	if d.Decode(&id) != nil || !validBootstrapChallenge(id) {
		return "", false
	}
	t, e = d.Token()
	return id, e == nil && t == json.Delim('}') && d.Decode(new(any)) == io.EOF
}

func bootstrapBrowserRequest(r *http.Request, mutation bool) bool {
	if r.URL.RawQuery != "" || r.URL.ForceQuery || len(r.Header.Values("Sec-Fetch-Site")) != 1 || r.Header.Get("Sec-Fetch-Site") != "same-origin" || len(r.Header.Values("Sec-Fetch-Dest")) != 1 || r.Header.Get("Sec-Fetch-Dest") != "empty" {
		return false
	}
	if len(r.Header.Values("Sec-Fetch-Mode")) != 1 || (r.Header.Get("Sec-Fetch-Mode") != "cors" && r.Header.Get("Sec-Fetch-Mode") != "same-origin") {
		return false
	}
	if !mutation {
		return len(r.Header.Values("Origin")) == 0 || (len(r.Header.Values("Origin")) == 1 && r.Header.Get("Origin") == bootstrapOrigin)
	}
	if len(r.Header.Values("Origin")) != 1 || r.Header.Get("Origin") != bootstrapOrigin {
		return false
	}
	a, b := oneCookie(r, csrfCookieName), r.Header.Get(csrfHeaderName)
	return a != "" && len(a) <= 256 && len(r.Header.Values(csrfHeaderName)) == 1 && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func (u bootstrapHTTP) routes(g *gin.RouterGroup) {
	g.GET("/update/bootstrap/availability", u.route("availability"))
	g.POST("/update/bootstrap/begin", u.route("begin"))
	g.POST("/update/bootstrap/confirm", u.route("confirm"))
}

func (u bootstrapHTTP) route(phase string) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "no-store, private")
		c.Header("X-Content-Type-Options", "nosniff")
		fail := func(status int, code string) { c.JSON(status, gin.H{"error": code}) }
		r := c.Request
		if u.enabled == nil || !u.enabled(r) {
			fail(404, "bootstrap_not_provisioned")
			return
		}
		if !bootstrapBrowserRequest(r, phase != "availability") {
			fail(403, "bootstrap_request_denied")
			return
		}
		ctx := r.Context()
		// The normal auth middleware's role alone is insufficient: verify exact
		// live primary-admin session again inside the ordinary app DB.
		token, ok := updateAdmin(c, activeUpdateAdmin)
		if !ok {
			fail(403, "update_admin_session_required")
			return
		}
		a, k, ok := u.identity(ctx, token, c.GetString("username"))
		if !ok || !validBootstrapChallenge(a) || !validBootstrapChallenge(k) {
			fail(403, "update_admin_session_required")
			return
		}
		if phase != "confirm" && (r.ContentLength != 0 || len(r.TransferEncoding) > 0) {
			fail(400, "bootstrap_invalid_request")
			return
		}
		switch phase {
		case "availability":
			c.JSON(200, gin.H{"available": u.available(ctx) == nil})
		case "begin":
			if u.available(ctx) != nil {
				fail(503, "bootstrap_unavailable")
				return
			}
			ch, e := u.begin(ctx)
			now := time.Now().Unix()
			if e != nil || !validBootstrapChallenge(ch.ID) || ch.Version != bootstrapVersion || ch.ExpiresUnix <= now || ch.ExpiresUnix > now+120 {
				fail(503, "bootstrap_unavailable")
				return
			}
			c.JSON(200, gin.H{"challenge_id": ch.ID, "version": ch.Version, "expires_unix": ch.ExpiresUnix})
		case "confirm":
			id, ok := parseBootstrapConfirm(r)
			if !ok {
				fail(400, "bootstrap_invalid_request")
				return
			}
			if u.available(ctx) != nil {
				fail(503, "bootstrap_unavailable")
				return
			}
			// Re-read immediately before dispatch to account for a session or
			// password that expired/revoked/changed during request parsing.
			nextA, nextK, ok := u.identity(ctx, token, c.GetString("username"))
			if !ok || nextA != a || nextK != k {
				fail(403, "update_admin_session_required")
				return
			}
			_, e := u.confirm(ctx, id, a, k)
			if e != nil {
				fail(503, "bootstrap_result_unknown")
				return
			}
			c.JSON(200, gin.H{"authorized": true})
		default:
			fail(404, "bootstrap_not_provisioned")
		}
	}
}
