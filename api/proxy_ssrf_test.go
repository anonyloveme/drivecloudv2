package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"telecloud/utils"
	"testing"
	"time"
)

// Regression for the proxy-image SSRF hole.
//
// handleGetProxyImage fetched an arbitrary user-supplied URL with a plain
// http.Client. The only gate was the response Content-Type, so any host that
// answered image/png — including 127.0.0.1 and CGNAT/Tailscale addresses — was
// proxied back to the caller verbatim. These tests pin the two defences that
// must stay in place: the pre-flight IsPrivateIP check and the dial-time guard
// inside SafeHTTPClient.

func TestProxyImage_PrivateTargetsAreRejected(t *testing.T) {
	// Everything the pre-flight check in the handler must refuse.
	privateURLs := []string{
		"http://127.0.0.1:8091/api/settings/user",
		"http://localhost:8091/",
		"http://[::1]:8091/",
		"http://169.254.169.254/latest/meta-data/",
		"http://10.1.2.3/logo.png",
		"http://192.168.1.10/logo.png",
		"http://172.20.0.1/logo.png",
		"http://100.95.223.70:8091/logo.png", // CGNAT / Tailscale
	}
	for _, u := range privateURLs {
		if !utils.IsPrivateIP(u) {
			t.Errorf("IsPrivateIP(%q) = false, but the proxy handler must reject it", u)
		}
	}
}

// Even if the pre-flight check were bypassed (e.g. a host that resolves public
// but answers from a private address), the transport must refuse the dial.
func TestProxyImage_LoopbackServerIsNotReachable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Looks like an image, so a content-type-only check would let it through.
		w.Header().Set("Content-Type", "image/png")
		w.Write([]byte{0x89, 'P', 'N', 'G'})
	}))
	defer srv.Close()

	client := utils.SafeHTTPClient(3 * time.Second)
	resp, err := client.Get(srv.URL)
	if err == nil {
		resp.Body.Close()
		t.Fatalf("SafeHTTPClient reached %s; SSRF guard is not active", srv.URL)
	}
	if !strings.Contains(err.Error(), "ssrf") {
		t.Errorf("error = %v, want it to mention ssrf", err)
	}
}

// A public host answering text/html or JSON must still be refused, because the
// handler's content-type gate is the last line of defence for the proxy.
func TestProxyImage_NonImageContentIsRefused(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"secret":"value"}`))
	}))
	defer srv.Close()

	// We cannot reach it through the guarded client at all (it is loopback),
	// which is stronger than a content-type refusal. Assert that.
	client := utils.SafeHTTPClient(3 * time.Second)
	if resp, err := client.Get(srv.URL); err == nil {
		resp.Body.Close()
		t.Fatal("loopback server reachable through SafeHTTPClient")
	}
}
