package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"
	"telecloud/database"
	"telecloud/updater/bootstrapauth"
)

func TestBootstrapEnrollmentBrowserEntry(t *testing.T) {
	initShareScopeTestDB(t)
	const owner = "bootstrap-fixture-owner"
	token := strings.Repeat("s", 43)
	child := strings.Repeat("c", 43)
	other := strings.Repeat("r", 43)
	rawHash, e := bcrypt.GenerateFromPassword([]byte("synthetic-only"), bcrypt.DefaultCost)
	if e != nil {
		t.Fatal(e)
	}
	for k, v := range map[string]string{"admin_username": owner, "admin_password_hash": string(rawHash)} {
		if _, e := database.DB.Exec("INSERT OR REPLACE INTO settings(key,value) VALUES(?,?)", k, v); e != nil {
			t.Fatal(e)
		}
	}
	for tok, user := range map[string]string{token: owner, child: "child", other: owner} {
		if _, e := database.DB.Exec("INSERT INTO sessions(token,username,expires_at) VALUES(?,?,?)", tok, user, time.Now().Add(time.Hour)); e != nil {
			t.Fatal(e)
		}
	}
	digest := func(v string) string { h := sha256.Sum256([]byte(v)); return hex.EncodeToString(h[:]) }
	id := strings.Repeat("b", 64)
	begun, consumed := false, false
	var calls int
	u := bootstrapHTTP{enabled: func(r *http.Request) bool { return r.Host == bootstrapHost }, identity: bootstrapAdminIdentity,
		available: func(context.Context) error {
			if consumed {
				return errors.New("consumed")
			}
			return nil
		},
		begin: func(context.Context) (bootstrapauth.Challenge, error) {
			calls++
			if begun {
				return bootstrapauth.Challenge{}, errors.New("already issued")
			}
			begun = true
			return bootstrapauth.Challenge{ID: id, Version: bootstrapVersion, ExpiresUnix: time.Now().Add(time.Minute).Unix()}, nil
		},
		confirm: func(_ context.Context, c, a, k string) (bootstrapauth.Receipt, error) {
			calls++
			if !begun || consumed || c != id || a != digest(owner) || k != digest(string(rawHash)) {
				return bootstrapauth.Receipt{}, errors.New("mismatch")
			}
			consumed = true
			return bootstrapauth.Receipt{}, nil
		},
	}
	r := gin.New()
	g := r.Group("/api")
	g.Use(func(c *gin.Context) {
		c.Set("username", c.GetHeader("X-Actor"))
		c.Set("is_admin", c.GetHeader("X-Actor") == owner)
		c.Next()
	})
	u.routes(g)
	run := func(method, phase, body, host, actor, tok, origin, site, csrf, extraAuth string) (int, string) {
		req := httptest.NewRequest(method, "http://"+host+"/api/update/bootstrap/"+phase, strings.NewReader(body))
		req.Header.Set("X-Actor", actor)
		req.Header.Set("Sec-Fetch-Dest", "empty")
		req.Header.Set("Sec-Fetch-Mode", "cors")
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if site != "" {
			req.Header.Set("Sec-Fetch-Site", site)
		}
		if tok != "" {
			req.AddCookie(&http.Cookie{Name: "session_token", Value: tok})
		}
		req.AddCookie(&http.Cookie{Name: csrfCookieName, Value: "fixture"})
		if csrf != "" {
			req.Header.Set(csrfHeaderName, csrf)
		}
		if extraAuth != "" {
			req.Header.Set("Authorization", extraAuth)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		out := w.Body.String()
		for _, secret := range []string{owner, token, string(rawHash), digest(owner), digest(string(rawHash))} {
			if strings.Contains(out, secret) {
				t.Fatal("secret disclosed")
			}
		}
		return w.Code, out
	}
	for _, caseArgs := range [][6]string{
		{"elsewhere.invalid", owner, token, bootstrapOrigin, "same-origin", "fixture"},
		{bootstrapHost, "child", child, bootstrapOrigin, "same-origin", "fixture"},
		{bootstrapHost, owner, child, bootstrapOrigin, "same-origin", "fixture"},
		{bootstrapHost, owner, token, "https://elsewhere.invalid", "same-origin", "fixture"},
		{bootstrapHost, owner, token, bootstrapOrigin, "cross-site", "fixture"},
		{bootstrapHost, owner, token, bootstrapOrigin, "", "fixture"},
		{bootstrapHost, owner, token, bootstrapOrigin, "same-origin", "wrong"},
	} {
		if code, _ := run("POST", "begin", "", caseArgs[0], caseArgs[1], caseArgs[2], caseArgs[3], caseArgs[4], caseArgs[5], ""); code < 400 {
			t.Fatal("untrusted begin", code)
		}
	}
	if code, _ := run("POST", "begin", "", bootstrapHost, owner, token, bootstrapOrigin, "same-origin", "fixture", "Basic fake"); code != 403 {
		t.Fatal("alternate credential allowed")
	}
	if code, _ := run("GET", "availability", "", bootstrapHost, owner, token, "", "same-origin", "", ""); code != 200 || calls != 0 {
		t.Fatal("availability mutated")
	}
	if code, _ := run("GET", "begin", "", bootstrapHost, owner, token, "", "same-origin", "", ""); code == 200 || calls != 0 {
		t.Fatal("GET began enrollment")
	}
	if code, out := run("POST", "begin", "", bootstrapHost, owner, token, bootstrapOrigin, "same-origin", "fixture", ""); code != 200 || !strings.Contains(out, id) || calls != 1 {
		t.Fatal("begin failed", code)
	}
	for _, body := range []string{`{}`, `{"challenge_id":"` + id + `","challenge_id":"` + id + `"}`, `{"challenge_id":"` + id + `","password":"x"}`, `{"CHALLENGE_ID":"` + id + `"}`} {
		if code, _ := run("POST", "confirm", body, bootstrapHost, owner, token, bootstrapOrigin, "same-origin", "fixture", ""); code != 400 || calls != 1 {
			t.Fatal("invalid confirmation reached IPC", code)
		}
	}
	if _, e := database.DB.Exec("DELETE FROM sessions WHERE token=?", other); e != nil {
		t.Fatal(e)
	}
	body := `{"challenge_id":"` + id + `"}`
	if code, _ := run("POST", "confirm", body, bootstrapHost, owner, other, bootstrapOrigin, "same-origin", "fixture", ""); code != 403 || calls != 1 {
		t.Fatal("revoked confirmation reached IPC", code)
	}
	if code, out := run("POST", "confirm", body, bootstrapHost, owner, token, bootstrapOrigin, "same-origin", "fixture", ""); code != 200 || out != `{"authorized":true}` || !consumed || calls != 2 {
		t.Fatal("authorization failed", code, out, calls)
	}
	if code, _ := run("POST", "confirm", body, bootstrapHost, owner, token, bootstrapOrigin, "same-origin", "fixture", ""); code != 503 || calls != 2 {
		t.Fatal("confirmation replay reached IPC")
	}
}
