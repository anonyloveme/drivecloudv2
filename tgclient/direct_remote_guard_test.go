package tgclient

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestRemoteDirectClientNoEnvironmentProxyAndBounds(t *testing.T) {
	c := getRemoteHTTPClient()
	tr, ok := c.Transport.(*http.Transport)
	if !ok || tr.Proxy != nil || c.Timeout != 48*time.Hour || c.CheckRedirect == nil {
		t.Fatal("remote transport policy missing")
	}
	req, _ := http.NewRequest("GET", "http://127.0.0.1/fixture", nil)
	if c.CheckRedirect(req, nil) == nil {
		t.Fatal("private redirect accepted")
	}
	req, _ = http.NewRequest("GET", "https://user:pass@example.invalid/fixture", nil)
	if c.CheckRedirect(req, nil) == nil {
		t.Fatal("userinfo redirected")
	}
	req, _ = http.NewRequest("GET", "https://example.invalid", nil)
	if c.CheckRedirect(req, make([]*http.Request, 10)) == nil {
		t.Fatal("redirect limit ignored")
	}
	t.Setenv("DRIVE_REMOTE_DENY_CIDRS", "")
	t.Setenv("DRIVE_REMOTE_DENY_HOSTS", "")
	t.Setenv("SITE_URL", "")
	req, _ = http.NewRequest("GET", "https://1.1.1.1/fixture", nil)
	for _, key := range []string{"Authorization", "Cookie", "Referer"} {
		req.Header.Set(key, "fixture-sensitive")
	}
	if e := c.CheckRedirect(req, nil); e != nil {
		t.Fatal("ordinary public redirect denied", e)
	}
	for _, key := range []string{"Authorization", "Cookie", "Referer"} {
		if req.Header.Get(key) != "" {
			t.Fatal("sensitive redirect header retained", key)
		}
	}
	hit := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hit = true }))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	req, _ = http.NewRequestWithContext(ctx, "GET", server.URL, nil)
	if res, e := c.Do(req); e == nil {
		res.Body.Close()
		t.Fatal("private target connected")
	}
	if hit {
		t.Fatal("private loopback received request")
	}
}
