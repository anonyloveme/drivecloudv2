package utils

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// ── IsUnsafeIP ──────────────────────────────────────────────────────────────

func TestIsUnsafeIP_BlocksInternalRanges(t *testing.T) {
	blocked := []string{
		"127.0.0.1", "127.1.2.3", "::1", // loopback
		"10.0.0.1", "10.255.255.254", // RFC1918
		"172.16.0.1", "172.31.255.254",
		"192.168.0.1", "192.168.255.254",
		"169.254.169.254", "169.254.0.1", // link-local (cloud metadata)
		"fe80::1",                 // IPv6 link-local
		"fc00::1", "fd12:3456::1", // RFC4193 unique local
		"0.0.0.0", "::", // unspecified
		"224.0.0.1", "ff02::1", // multicast
		"::ffff:127.0.0.1", // IPv4-mapped loopback
		"::ffff:10.0.0.1",  // IPv4-mapped private
		// RFC6598 CGNAT — Tailscale/ZeroTier live here. Regression: unblocked before.
		"100.64.0.1", "100.95.223.70", "100.127.255.254",
	}
	for _, s := range blocked {
		ip := net.ParseIP(s)
		if ip == nil {
			t.Fatalf("bad test IP %q", s)
		}
		if !IsUnsafeIP(ip) {
			t.Errorf("IsUnsafeIP(%s) = false, want true (must be blocked)", s)
		}
	}
}

func TestIsUnsafeIP_AllowsPublicAddresses(t *testing.T) {
	allowed := []string{
		"8.8.8.8", "1.1.1.1", "93.184.216.34",
		"2606:4700:4700::1111",
		// Just outside CGNAT on both sides — guards against an over-broad mask
		"100.63.255.255", "100.128.0.0",
		// Just outside RFC1918
		"172.15.255.255", "172.32.0.0",
	}
	for _, s := range allowed {
		ip := net.ParseIP(s)
		if ip == nil {
			t.Fatalf("bad test IP %q", s)
		}
		if IsUnsafeIP(ip) {
			t.Errorf("IsUnsafeIP(%s) = true, want false (public host)", s)
		}
	}
}

func TestIsUnsafeIP_NilIsUnsafe(t *testing.T) {
	if !IsUnsafeIP(nil) {
		t.Error("nil IP must be treated as unsafe")
	}
}

// ── IsPrivateIP ─────────────────────────────────────────────────────────────

func TestIsPrivateIP(t *testing.T) {
	blocked := []string{
		"http://localhost/",
		"http://localhost:8091/api/files",
		"http://127.0.0.1/",
		"http://127.0.0.1:8091/",
		"http://[::1]/",
		"http://10.0.0.5/x",
		"http://192.168.1.1/",
		"http://172.16.0.1/",
		"http://169.254.169.254/latest/meta-data/",
		"https://100.95.223.70:8091/", // CGNAT/Tailscale — regression
		"http://0.0.0.0/",
	}
	for _, u := range blocked {
		if !IsPrivateIP(u) {
			t.Errorf("IsPrivateIP(%q) = false, want true", u)
		}
	}

	allowed := []string{
		"http://8.8.8.8/",
		"https://example.com/file.zip",
	}
	for _, u := range allowed {
		if IsPrivateIP(u) {
			t.Errorf("IsPrivateIP(%q) = true, want false", u)
		}
	}
}

// A URL that cannot be parsed must fail closed (return true = treated as private).
func TestIsPrivateIP_MalformedFailsClosed(t *testing.T) {
	for _, u := range []string{"://bad", "http://[::1", "ht tp://x"} {
		if !IsPrivateIP(u) {
			t.Errorf("IsPrivateIP(%q) = false, want true (fail closed)", u)
		}
	}
}

// ── SafeDialContext / SafeHTTPClient ────────────────────────────────────────

func TestSafeDialContext_RefusesPrivateLiteralIP(t *testing.T) {
	dial := SafeDialContext(2 * time.Second)
	for _, addr := range []string{"127.0.0.1:80", "10.0.0.1:443", "100.64.0.1:80", "[::1]:80"} {
		conn, err := dial(context.Background(), "tcp", addr)
		if err == nil {
			conn.Close()
			t.Errorf("dial %s succeeded, want SSRF refusal", addr)
		}
		if err != nil && !strings.Contains(err.Error(), "ssrf") {
			t.Errorf("dial %s error = %v, want ssrf refusal", addr, err)
		}
	}
}

// The real transport must refuse a loopback server even though it is reachable.
func TestSafeHTTPClient_BlocksLoopbackServer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("secret"))
	}))
	defer srv.Close()

	client := SafeHTTPClient(3 * time.Second)
	resp, err := client.Get(srv.URL)
	if err == nil {
		resp.Body.Close()
		t.Fatalf("request to %s succeeded, want SSRF block", srv.URL)
	}
	if !strings.Contains(err.Error(), "ssrf") {
		t.Errorf("error = %v, want it to mention ssrf", err)
	}
}

// Redirects from a public URL into loopback must be blocked (this is the
// 302-to-cloud-metadata attack). We assert the redirect policy itself because
// the first hop needs a real public host.
func TestSafeHTTPClient_BlocksRedirectToPrivate(t *testing.T) {
	redirectErr := SafeHTTPClient(time.Second).CheckRedirect(
		mustRequest(t, "http://169.254.169.254/latest/meta-data/"),
		[]*http.Request{mustRequest(t, "https://example.com/")},
	)
	if redirectErr == nil {
		t.Error("redirect to 169.254.169.254 was allowed, want blocked")
	}
	if redirectErr != nil && !strings.Contains(redirectErr.Error(), "ssrf") {
		t.Errorf("error = %v, want it to mention ssrf", redirectErr)
	}

	// A redirect to a public host stays allowed.
	if err := SafeHTTPClient(time.Second).CheckRedirect(
		mustRequest(t, "https://example.org/"),
		[]*http.Request{mustRequest(t, "https://example.com/")},
	); err != nil {
		t.Errorf("redirect to public host blocked: %v", err)
	}
}

func TestSafeHTTPClient_RedirectLimit(t *testing.T) {
	via := make([]*http.Request, 10)
	for i := range via {
		via[i] = mustRequest(t, "https://example.com/")
	}
	if err := SafeHTTPClient(time.Second).CheckRedirect(mustRequest(t, "https://example.com/"), via); err == nil {
		t.Error("11th redirect allowed, want 'too many redirects'")
	}
}

func mustRequest(t *testing.T, raw string) *http.Request {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, raw, nil)
	if err != nil {
		t.Fatalf("bad test URL %q: %v", raw, err)
	}
	return req
}

// ── IsSocialMediaURL ────────────────────────────────────────────────────────

func TestIsSocialMediaURL(t *testing.T) {
	yes := []string{
		"https://www.youtube.com/watch?v=abc",
		"https://youtube.com/watch?v=abc",
		"https://youtu.be/abc",
		"https://m.youtube.com/watch?v=abc", // subdomain
		"https://tiktok.com/@x/video/1",
		"https://x.com/user/status/1",
		"https://www.facebook.com/watch/?v=1",
	}
	for _, u := range yes {
		if !IsSocialMediaURL(u) {
			t.Errorf("IsSocialMediaURL(%q) = false, want true", u)
		}
	}

	no := []string{
		"https://example.com/watch?v=abc",
		// Look-alike domains must not match: this is the classic bypass.
		"https://youtube.com.evil.example/watch",
		"https://notyoutube.com/watch",
		"https://fakefacebook.com/x",
		"not-a-url",
		"",
	}
	for _, u := range no {
		if IsSocialMediaURL(u) {
			t.Errorf("IsSocialMediaURL(%q) = true, want false", u)
		}
	}
}
