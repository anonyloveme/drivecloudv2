package tgclient

import (
	"fmt"
	"path/filepath"
	"strings"
	"telecloud/database"
	"testing"
	"time"
)

func TestSetupAuthRetryDeadlineAndSanitization(t *testing.T) {
	t.Setenv("TELECLOUD_MASTER_KEY", strings.Repeat("a", 64))
	dir := t.TempDir()
	if e := database.InitDB("sqlite", filepath.Join(dir, "test.db"), ""); e != nil {
		t.Fatal(e)
	}
	defer database.CloseDB()
	if e := database.SetSetting("api_id", "12345"); e != nil {
		t.Fatal(e)
	}
	if e := database.SetSetting("api_hash", "synthetic-hash-not-a-real-credential"); e != nil {
		t.Fatal(e)
	}
	// Keep the explicit API ID/hash on invalid credentials rather than auto-fallback.
	authMu.Lock()
	w := replaceActiveAuthLocked()
	authMu.Unlock()
	w.SetState("qr")
	w.Cancel(fmt.Errorf("API_ID_INVALID synthetic secret"))
	state, _, code, _ := w.StatusSnapshot()
	if state != "error" || code != "API_ID_INVALID" || database.GetSetting("api_id") != "12345" || database.GetSetting("api_hash") != "synthetic-hash-not-a-real-credential" {
		t.Fatal("invalid API state/storage changed")
	}
	for _, c := range []struct{ raw, want string }{
		{"dial tcp: network is unreachable", "NETWORK_UNAVAILABLE"}, {"API_HASH_INVALID private", "API_HASH_INVALID"},
		{"API_ID_PUBLISHED_FLOOD token", "API_ID_PUBLISHED_FLOOD"}, {"opaque private value", "AUTH_FAILED"},
		{"FLOOD_WAIT_99", "FLOOD_WAIT"},
	} {
		if g := SetupAuthErrorCode(fmt.Errorf("%s", c.raw)); g != c.want {
			t.Fatalf("classification %s", g)
		}
	}
	// Repeated replacement used to self-deadlock under authMu. Bound the test.
	done := make(chan *WebAuth, 1)
	go func() { authMu.Lock(); q := replaceActiveAuthLocked(); authMu.Unlock(); done <- q }()
	var q *WebAuth
	select {
	case q = <-done:
	case <-time.After(time.Second):
		t.Fatal("retry deadlocked")
	}
	q.SetState("qr")
	q.scheduleQRDeadline(15 * time.Millisecond)
	timeout := time.Now().Add(time.Second)
	for {
		_, _, err, _ := q.StatusSnapshot()
		if err == "QR_TIMEOUT" {
			break
		}
		if time.Now().After(timeout) {
			t.Fatal("deadline did not settle")
		}
		time.Sleep(time.Millisecond)
	}
	// A subsequent QR generation is not killed by a stale worker or its timer.
	authMu.Lock()
	r := replaceActiveAuthLocked()
	authMu.Unlock()
	r.SetState("qr")
	r.SetQRURL("tg://login?token=fixture")
	r.SetState("qr_ready")
	r.scheduleQRDeadline(10 * time.Millisecond)
	q.Cancel(fmt.Errorf("old failure"))
	time.Sleep(30 * time.Millisecond)
	state, v, code, _ := r.StatusSnapshot()
	if state != "qr_ready" || v != 1 || code != "" {
		t.Fatal("stale timeout/cancel changed replacement")
	}
	r.SetQRURL("tg://login?token=fixture2")
	_, v, _, _ = r.StatusSnapshot()
	if v != 2 {
		t.Fatal("QR rotation unchanged")
	}
	r.Cancel(fmt.Errorf("USER_CANCELLED"))
	r.SetState("success")
	r.SetQRURL("tg://login?token=stale")
	state, v, code, _ = r.StatusSnapshot()
	if state != "error" || v != 0 || code != "USER_CANCELLED" || r.GetQRURL() != "" {
		t.Fatal("cancel not terminal")
	}
	authMu.Lock()
	ActiveWebAuth = nil
	authMu.Unlock()
}
