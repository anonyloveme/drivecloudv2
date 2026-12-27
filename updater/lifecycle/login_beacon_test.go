package lifecycle

import (
	"bytes"
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func syntheticBeacon() string {
	sri := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{42}, 64))
	return `<script type="module" src="https://static.cloudflareinsights.com/beacon.min.js/v` + strings.Repeat("b", 43) + `" integrity="sha512-` + sri + `" data-cf-beacon='{"version":"2024.11.0","token":"` + strings.Repeat("a", 32) + `","r":1,"spa":2}' crossorigin="anonymous"></script>`
}
func TestKnownPublicBeaconCannotWeakenFullLoginDigest(t *testing.T) {
	a := []byte("<html><head><script type=\"module\" src=\"/assets/index-abcd.js\"></script></head><body><main>signed version</main>\n</body>\n</html>\n")
	index := bytes.Index(a, []byte("</body>"))
	want := loginSHA(a)
	tag := syntheticBeacon()
	pin := loginSHA([]byte(tag))
	insert := func(s string) []byte { return []byte(string(a[:index]) + s + string(a[index:])) }
	accept := func(b []byte, p, s string, local bool) bool { return loginMatches(b, want, p, s, local) }
	good := insert(tag + "\n")
	if !accept(a, "", "", false) || !accept(a, pin, "cloudflare", true) || !accept(good, pin, "cloudflare", false) || !accept(insert("\r\n"+tag+"\n"), pin, "cloudflare", false) {
		t.Fatal("valid exact/known adjacent insertion")
	}
	for _, q := range []struct {
		b     []byte
		p, s  string
		local bool
	}{
		{good, "", "cloudflare", false}, {good, strings.Repeat("d", 64), "cloudflare", false}, {good, pin, "not-cloudflare", false}, {good, pin, "cloudflare", true},
		{insert(tag + tag), pin, "cloudflare", false}, {insert(tag + "<script>alert(1)</script>"), pin, "cloudflare", false},
		{[]byte(strings.Replace(string(good), "signed version", "modified version", 1)), pin, "cloudflare", false},
		{[]byte(strings.Replace(string(good), "/assets/index-abcd.js", "/assets/index-bad.js", 1)), pin, "cloudflare", false},
		{[]byte(strings.Replace(string(good), "<head>", "<head> ", 1)), pin, "cloudflare", false},
		{insert(tag + strings.Repeat(" ", 9)), pin, "cloudflare", false},
		{[]byte(tag + string(a)), pin, "cloudflare", false},
	} {
		if accept(q.b, q.p, q.s, q.local) {
			t.Fatal("accepted non-exact reconstructed local content")
		}
	}
	for _, bad := range []string{
		strings.Replace(tag, "static.cloudflareinsights.com", "malicious.example", 1),
		strings.Replace(tag, "/beacon.min.js/", "/arbitrary.js/", 1),
		strings.Replace(tag, "https:", "http:", 1),
		strings.Replace(tag, "</script>", "alert(1)</script>", 1),
		strings.Replace(tag, "crossorigin=\"anonymous\"", "crossorigin=\"anonymous\" onload=\"alert(1)\"", 1),
		strings.Replace(tag, "\"r\":1", "\"r\":1,\"r\":1", 1),
		strings.Replace(tag, "\"spa\":2", "\"spa\":1", 1),
		strings.Replace(tag, "sha512-", "sha256-", 1),
	} {
		if cfBeaconTag([]byte(bad)) || accept(insert(bad), loginSHA([]byte(bad)), "cloudflare", false) {
			t.Fatal("malformed beacon allowed despite supplied pin")
		}
	}
}
func TestPublicHTTPProbeAllowsPinnedBeaconAndStillRequiresHealth(t *testing.T) {
	local := []byte("<html><body>signed</body></html>")
	tag := syntheticBeacon()
	page := []byte("<html><body>signed" + tag + "\n</body></html>")
	okay := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "" {
			t.Error("unexpected credential")
			w.WriteHeader(400)
			return
		}
		if r.URL.Path == "/api/system/status" {
			w.Header().Set("Content-Type", "application/json")
			if okay {
				w.Write([]byte(`{"authorized":true,"running":true,"ready":true,"admin_exists":true,"authenticated":false,"is_admin":false,"setup_complete":true,"has_default_api":false}`))
			} else {
				w.Write([]byte("{}"))
			}
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Server", "cloudflare")
		w.Write(page)
	}))
	defer srv.Close()
	pin := loginSHA([]byte(tag))
	if probeSite(context.Background(), srv.Client(), srv.URL, "product.example", loginSHA(local), false, pin) != nil {
		t.Fatal("valid public receipt")
	}
	if probeSite(context.Background(), srv.Client(), srv.URL, "product.example", loginSHA(local), false, "") == nil {
		t.Fatal("unbound public insertion")
	}
	okay = false
	if probeSite(context.Background(), srv.Client(), srv.URL, "product.example", loginSHA(local), false, pin) == nil {
		t.Fatal("public HTML alone accepted")
	}
}
