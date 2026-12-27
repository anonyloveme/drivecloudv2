package lifecycle

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Read exactly two credential-free GETs. Never take a URL from the UI or a
// fetched manifest, never forward a login cookie through a fallback route.
func probeSite(c context.Context, client *http.Client, base, publicHost, loginSHA string, local bool, publicBeacon string) error {
	if !hexN(loginSHA, 64) || c.Err() != nil || client == nil {
		return errProof
	}
	for _, p := range []string{"/api/system/status", "/v2/login"} {
		q, e := http.NewRequestWithContext(c, "GET", base+p, nil)
		if e != nil {
			return errProof
		}
		q.Header.Set("Accept-Encoding", "identity")
		q.Header.Set("Cache-Control", "no-cache")
		if local {
			q.Host = publicHost
			q.Header.Set("X-Forwarded-Proto", "https")
		}
		r, e := client.Do(q)
		if e != nil {
			return errProof
		}
		size := int64(2 << 20)
		typ := "text/html"
		if p == "/api/system/status" {
			size = 8192
			typ = "application/json"
		}
		if r.StatusCode != 200 || !strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), typ) || r.ContentLength > size {
			r.Body.Close()
			return errProof
		}
		b, e := io.ReadAll(io.LimitReader(r.Body, size+1))
		r.Body.Close()
		if e != nil || len(b) < 2 || int64(len(b)) > size {
			return errProof
		}
		if p == "/v2/login" {
			if !loginMatches(b, loginSHA, publicBeacon, r.Header.Get("Server"), local) {
				return errProof
			}
		} else {
			var s map[string]bool
			if json.Unmarshal(b, &s) != nil || len(s) != 8 || !s["authorized"] || !s["running"] || !s["ready"] || !s["setup_complete"] || !s["admin_exists"] {
				return errProof
			}
			for _, k := range []string{"authenticated", "is_admin"} {
				if v, ok := s[k]; !ok || v {
					return errProof
				}
			}
			if _, ok := s["has_default_api"]; !ok {
				return errProof
			}
		}
	}
	return nil
}
func sites(c context.Context, origin, upstream, login string, local bool, publicBeacon string) error {
	u, e := url.Parse(origin)
	if e != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || origin != "https://"+u.Host {
		return errProof
	}
	tr := &http.Transport{Proxy: nil, DisableCompression: true, DisableKeepAlives: true, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}, TLSHandshakeTimeout: 5 * time.Second, ResponseHeaderTimeout: 6 * time.Second}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return errProof }}
	base := origin
	if local {
		base = "http://" + upstream
	}
	return probeSite(c, client, base, u.Host, login, local, publicBeacon)
}
