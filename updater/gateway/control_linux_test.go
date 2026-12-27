//go:build linux

package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestControlBootEpochTTLAndHealth(t *testing.T) {
	const ip = "127.0.0.1:18191"
	nu := time.Unix(100000, 0)
	g, e := New("app.example.com", ip, http.NotFoundHandler(), http.NotFoundHandler())
	if e != nil {
		t.Fatal(e)
	}
	hash := strings.Repeat("c", 64)
	boot := strings.Repeat("b", 32)
	tx := strings.Repeat("d", 32)
	c := &Controller{g: g, boot: boot, host: "app.example.com", upstream: ip, now: func() time.Time { return nu }}
	a := AdmissionGrant{1, boot, tx, hash, ip, strings.Repeat("e", 64), strings.Repeat("f", 64), 0, 99999, 100045}
	c.grant = func() (AdmissionGrant, error) { return a, nil }
	probeFails := true
	c.probe = func(context.Context, AdmissionGrant) error {
		if probeFails {
			return ErrGate
		}
		return nil
	}
	q := ControlRequest{1, "open", boot, tx, hash, 0}
	if c.handle(context.Background(), q).OK {
		t.Fatal("health bypass")
	}
	probeFails = false
	for _, bad := range []string{"boot", "job", "sha", "epoch", "expired", "long", "upstream"} {
		aa := a
		switch bad {
		case "boot":
			a.Boot = strings.Repeat("e", 32)
		case "job":
			a.Transaction = strings.Repeat("a", 32)
		case "sha":
			a.ReleaseSHA = strings.Repeat("a", 64)
		case "epoch":
			a.Epoch++
		case "expired":
			a.Expires = nu.Unix()
		case "long":
			a.Expires = nu.Unix() + 120
		case "upstream":
			a.Upstream = "127.0.0.1:9"
		}
		if c.handle(context.Background(), q).OK {
			t.Fatal(bad)
		}
		a = aa
	}
	if !c.handle(context.Background(), q).OK || c.handle(context.Background(), q).OK {
		t.Fatal("one-time entry")
	}
	q.Command = "fence"
	q.Epoch = 1
	if !c.handle(context.Background(), q).OK {
		t.Fatal("fence")
	}
	q.Command = "drain"
	q.Epoch = 2
	if !c.handle(context.Background(), q).OK {
		t.Fatal("drain")
	}
	q.Command = "open"
	if c.handle(context.Background(), q).OK {
		t.Fatal("used old epoch grant")
	}
}
func TestLocalHealthAndLoginPinned(t *testing.T) {
	okStatus := true
	const login = "<html>known login</html>"
	sv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "drive.example.com" || r.Header.Get("Cookie") != "" {
			t.Error("wrong probe origin or credential")
		}
		if r.URL.Path == "/api/system/status" {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]bool{"ready": okStatus, "running": true, "authorized": true, "admin_exists": true, "setup_complete": true, "authenticated": false, "is_admin": false})
			return
		}
		if r.URL.Path != "/v2/login" {
			t.Error("unexpected URL")
		}
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(login))
	}))
	defer sv.Close()
	ip := strings.TrimPrefix(sv.URL, "http://")
	g, e := New("drive.example.com", ip, http.NotFoundHandler(), http.NotFoundHandler())
	if e != nil {
		t.Fatal(e)
	}
	c := &Controller{g: g, host: "drive.example.com", upstream: ip}
	a := AdmissionGrant{LoginSHA: shaBytes([]byte(login))}
	if c.localProbe(context.Background(), a) != nil {
		t.Fatal("expected good probe")
	}
	okStatus = false
	if c.localProbe(context.Background(), a) == nil {
		t.Fatal("bad health")
	}
	okStatus = true
	a.LoginSHA = strings.Repeat("d", 64)
	if c.localProbe(context.Background(), a) == nil {
		t.Fatal("wrong index")
	}
}
