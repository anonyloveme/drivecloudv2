package api

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/gin-gonic/gin"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"telecloud/database"
	b "telecloud/updatebridge"
	"testing"
	"time"
)

func TestUpdateBridgeBrowserEntry(t *testing.T) {
	initShareScopeTestDB(t)
	const origin = "https://fixture.invalid"
	const admin = "owner"
	token := strings.Repeat("a", 43)
	child := strings.Repeat("c", 43)
	_, e := database.DB.Exec("INSERT OR REPLACE INTO settings(key,value) VALUES('admin_username',?)", admin)
	if e != nil {
		t.Fatal(e)
	}
	for tok, user := range map[string]string{token: admin, child: "child"} {
		_, e = database.DB.Exec("INSERT INTO sessions(token,username,expires_at) VALUES(?,?,?)", tok, user, time.Now().Add(time.Hour))
		if e != nil {
			t.Fatal(e)
		}
	}
	s := b.Selection{ReleaseID: "drivecloud-v2-2-2.0.1", ManifestSHA256: strings.Repeat("a", 64), ArtifactSHA256: strings.Repeat("b", 64)}
	id := b.Identity{Version: "2.0.0", Sequence: 1}
	next := b.Identity{Version: "2.0.1", Sequence: 2}
	tx := b.Progress{ID: strings.Repeat("6", 32), Target: next, Phase: "accepted"}
	chosen := &b.Candidate{Selection: s, Identity: next, Notes: []string{"Fixture bug fix"}}
	var calls, start atomic.Int32
	bridge := updateHTTP{Origin: func() string { return origin }, Check: activeUpdateAdmin, Dial: func(ctx context.Context) (net.Conn, error) {
		a, c := net.Pipe()
		go b.ServeOne(ctx, a, true, b.ServiceFunc(func(_ context.Context, r b.Request) b.Response {
			calls.Add(1)
			res := b.Response{Protocol: 2, View: &b.View{Installed: id}}
			if r.Session != token {
				return b.Response{Protocol: 2, Error: "update_admin_session_required"}
			}
			if r.Command == "check" {
				res.View.Candidate = chosen
				res.View.CanApply = true
			}
			if r.Command == "apply" {
				if *r.Selection != s {
					return b.Response{Protocol: 2, Error: "update_candidate_changed"}
				}
				if string(r.Password) != "dummy-only" {
					return b.Response{Protocol: 2, Error: "update_reauth_denied"}
				}
				start.Add(1)
				res.View.Transaction = &tx
			}
			return res
		}))
		return c, nil
	}}
	r := gin.New()
	g := r.Group("/api")
	g.Use(func(c *gin.Context) { // establish prior middleware role, but bridge independently checks DB on each route
		actor := c.GetHeader("X-Test-Actor")
		c.Set("username", actor)
		c.Set("is_admin", actor == admin)
		c.Next()
	})
	bridge.routes(g)
	run := func(path string, body []byte, actor, tok, o, csrf, basic string) (int, string) {
		method := "POST"
		if path == "/status" {
			method = "GET"
		}
		q := httptest.NewRequest(method, "/api/update"+path, bytes.NewReader(body))
		q.Header.Set("X-Test-Actor", actor)
		if tok != "" {
			q.AddCookie(&http.Cookie{Name: "session_token", Value: tok})
		}
		if o != "" {
			q.Header.Set("Origin", o)
		}
		if csrf != "" {
			q.Header.Set(csrfHeaderName, csrf)
			q.AddCookie(&http.Cookie{Name: csrfCookieName, Value: "test-csrf"})
		}
		if basic != "" {
			q.Header.Set("Authorization", basic)
		}
		if len(body) > 0 {
			q.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, q)
		return w.Code, w.Body.String()
	}
	for _, path := range []string{"/status", "/check", "/apply"} {
		for _, who := range [][2]string{{"", ""}, {"child", child}, {admin, child}} {
			code, _ := run(path, nil, who[0], who[1], origin, "test-csrf", "")
			if code != 403 {
				t.Fatalf("%s role denial=%d", path, code)
			}
		}
	}
	for _, row := range [][3]string{{"https://foreign.invalid", "test-csrf", ""}, {origin, "wrong", ""}, {origin, "test-csrf", "Basic fake"}} {
		code, _ := run("/check", nil, admin, token, row[0], row[1], row[2])
		if code != 403 {
			t.Fatalf("guard %d", code)
		}
	}
	if calls.Load() != 0 {
		t.Fatal("untrusted input reached IPC")
	}
	if code, _ := run("/status", nil, admin, token, "", "", ""); code != 200 {
		t.Fatalf("status=%d", code)
	}
	code, v := run("/check", nil, admin, token, origin, "test-csrf", "")
	if code != 200 || !strings.Contains(v, "Fixture bug fix") {
		t.Fatal("check failed", code, v)
	}
	for _, body := range []string{`{}`, `{"password":"x","password":"y"}`, `{"url":"https://example.invalid"}`, strings.Repeat("x", 2100)} {
		code, _ := run("/apply", []byte(body), admin, token, origin, "test-csrf", "")
		if code != 400 {
			t.Fatalf("malformed input accepted %d", code)
		}
	}
	body, _ := json.Marshal(map[string]string{"password": "dummy-only", "release_id": s.ReleaseID, "manifest_sha256": s.ManifestSHA256, "artifact_sha256": s.ArtifactSHA256})
	code, v = run("/apply", body, admin, token, origin, "test-csrf", "")
	if code != 202 || start.Load() != 1 || !strings.Contains(v, tx.ID) || strings.Contains(v, "dummy-only") {
		t.Fatal("durable accept", code, v)
	}
	_, e = database.DB.Exec("DELETE FROM sessions WHERE token=?", token)
	if e != nil {
		t.Fatal(e)
	}
	if code, _ = run("/status", nil, admin, token, "", "", ""); code != 403 {
		t.Fatal("revoked session not denied")
	}
	if start.Load() != 1 {
		t.Fatal("unexpected reapply")
	}
}
