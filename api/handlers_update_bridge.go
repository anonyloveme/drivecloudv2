package api

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"time"

	"github.com/gin-gonic/gin"
	"telecloud/database"
	"telecloud/updatebridge"
)

const updateWebOriginEnv = "DRIVECLOUD_UPDATE_ADMIN_ORIGIN"

type updateSessionChecker func(context.Context, string, string) bool

func activeUpdateAdmin(ctx context.Context, session, username string) bool {
	if database.RODB == nil {
		return false
	}
	var expiry *time.Time
	err := database.RODB.GetContext(ctx, &expiry, `SELECT s.expires_at FROM sessions s JOIN settings a ON a.key='admin_username' AND a.value=s.username WHERE s.token=? AND s.username=?`, session, username)
	return err == nil && expiry != nil && time.Now().Before(*expiry)
}
func oneCookie(r *http.Request, name string) string {
	all := r.CookiesNamed(name)
	if len(all) != 1 {
		return ""
	}
	return all[0].Value
}
func updateAdmin(c *gin.Context, check updateSessionChecker) (string, bool) {
	if !c.GetBool("is_admin") || c.GetString("username") == "" {
		return "", false
	}
	for _, name := range []string{"Authorization", "Proxy-Authorization", "X-Api-Key", "X-Upload-Api-Key", "X-Auth-Token"} {
		if len(c.Request.Header.Values(name)) != 0 {
			return "", false
		}
	}
	token := oneCookie(c.Request, "session_token")
	if len(token) < 32 || len(token) > 128 {
		return "", false
	}
	return token, check(c.Request.Context(), token, c.GetString("username"))
}
func updateOriginOK(o string) bool {
	u, e := url.Parse(o)
	return e == nil && u.Scheme == "https" && u.Host != "" && u.User == nil && u.Path == "" && u.Opaque == "" && u.RawQuery == "" && u.Fragment == "" && !u.ForceQuery && o == "https://"+u.Host
}
func updateMutationOK(r *http.Request, origin string) bool {
	if !updateOriginOK(origin) || len(r.Header.Values("Origin")) != 1 || r.Header.Get("Origin") != origin {
		return false
	}
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" {
		return false
	}
	a := oneCookie(r, csrfCookieName)
	b := r.Header.Get(csrfHeaderName)
	return a != "" && len(a) <= 256 && len(r.Header.Values(csrfHeaderName)) == 1 && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
func parseUpdateApply(r *http.Request) (*updatebridge.Selection, []byte, bool) {
	media, _, e := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if e != nil || media != "application/json" || r.ContentLength > 2048 {
		return nil, nil, false
	}
	raw, e := io.ReadAll(io.LimitReader(r.Body, 2049))
	defer clear(raw)
	if e != nil || len(raw) == 0 || len(raw) > 2048 {
		return nil, nil, false
	}
	// Only an approved candidate identity and reauth are accepted here; reject
	// duplicate, unknown and case-aliased keys rather than accepting last-wins.
	d := json.NewDecoder(bytes.NewReader(raw))
	t, e := d.Token()
	if e != nil || t != json.Delim('{') {
		return nil, nil, false
	}
	s := new(updatebridge.Selection)
	pass := ""
	seen := map[string]bool{}
	for d.More() {
		k, e := d.Token()
		name, ok := k.(string)
		if e != nil || !ok || seen[name] {
			return nil, nil, false
		}
		seen[name] = true
		var dst *string
		switch name {
		case "release_id":
			dst = &s.ReleaseID
		case "manifest_sha256":
			dst = &s.ManifestSHA256
		case "artifact_sha256":
			dst = &s.ArtifactSHA256
		case "password":
			dst = &pass
		default:
			return nil, nil, false
		}
		if d.Decode(dst) != nil {
			return nil, nil, false
		}
	}
	t, e = d.Token()
	if e != nil || t != json.Delim('}') || d.Decode(new(any)) != io.EOF || len(seen) != 4 || !s.Valid() || len(pass) < 1 || len(pass) > 72 {
		return nil, nil, false
	}
	return s, []byte(pass), true
}
func updateStatusCode(code string) int {
	switch code {
	case "update_admin_session_required", "update_reauth_denied":
		return http.StatusForbidden
	case "update_busy", "update_candidate_changed", "update_no_release", "update_recovery_required":
		return http.StatusConflict
	case "update_rate_limited":
		return http.StatusTooManyRequests
	default:
		return http.StatusServiceUnavailable
	}
}

type updateHTTP struct {
	Origin func() string
	Check  updateSessionChecker
	Dial   updatebridge.Dial
}

func registerUpdateRoutes(g *gin.RouterGroup) {
	u := updateHTTP{Origin: func() string { return os.Getenv(updateWebOriginEnv) }, Check: activeUpdateAdmin, Dial: updatebridge.DialRoot}
	u.routes(g)
	registerBootstrapRoutes(g)
}
func (u updateHTTP) routes(g *gin.RouterGroup) {
	g.GET("/update/status", u.route("status"))
	g.POST("/update/check", u.route("check"))
	g.POST("/update/apply", u.route("apply"))
}
func (u updateHTTP) route(command string) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "no-store, private")
		c.Header("X-Content-Type-Options", "nosniff")
		fail := func(status int, code string) { c.JSON(status, gin.H{"error": code}) }
		if bootstrapPrivate(c.Request) {
			fail(503, "update_not_provisioned")
			return
		}
		token, ok := updateAdmin(c, u.Check)
		if !ok {
			fail(403, "update_admin_session_required")
			return
		}
		if c.Request.URL.RawQuery != "" || c.Request.URL.ForceQuery {
			fail(400, "update_invalid_request")
			return
		}
		origin := u.Origin()
		if !updateOriginOK(origin) {
			fail(503, "update_not_provisioned")
			return
		}
		if command != "status" && !updateMutationOK(c.Request, origin) {
			fail(403, "update_csrf_or_origin")
			return
		}
		if command != "apply" && (c.Request.ContentLength != 0 || len(c.Request.TransferEncoding) > 0) {
			fail(400, "update_invalid_request")
			return
		}
		req := updatebridge.Request{Protocol: updatebridge.Version, Command: command, Session: token}
		if command == "apply" {
			req.Selection, req.Password, ok = parseUpdateApply(c.Request)
			defer clear(req.Password)
			if !ok {
				fail(400, "update_invalid_request")
				return
			}
		}
		res, err := updatebridge.Exchange(c.Request.Context(), u.Dial, req)
		if err != nil {
			if err == updatebridge.ErrNotSent {
				fail(503, "update_not_dispatched")
			} else if command == "apply" {
				fail(503, "update_result_unknown")
			} else {
				fail(503, "update_service_unavailable")
			}
			return
		}
		if res.Error != "" {
			fail(updateStatusCode(res.Error), res.Error)
			return
		}
		// The app may enter maintenance immediately after durable acceptance. Do not
		// make 202 depend on another database read once the daemon commits acceptance.
		if command != "apply" {
			if _, ok := updateAdmin(c, u.Check); !ok {
				fail(403, "update_admin_session_required")
				return
			}
		}
		status := 200
		if command == "apply" {
			status = 202
		}
		c.JSON(status, res.View)
	}
}
