package utils

import (
	"net"
	"net/http"
	"testing"
	"time"
)

func TestRemoteAddressSpecialPurposeAndOwnerInventory(t *testing.T) {
	t.Setenv("DRIVE_REMOTE_DENY_CIDRS", "8.8.8.0/24,2606:4700::/32")
	t.Setenv("DRIVE_REMOTE_DENY_HOSTS", "service.example.invalid")
	for _, v := range []string{"0.1.2.3", "100.64.1.1", "192.0.0.1", "192.0.2.1", "192.88.99.1", "198.18.0.1", "203.0.113.1", "240.0.0.1", "64:ff9b::7f00:1", "64:ff9b:1::1", "2002:7f00:1::1", "2001:db8::1", "::ffff:127.0.0.1", "::ffff:8.8.8.8", "8.8.8.8", "2606:4700::1111"} {
		if !IsUnsafeIP(net.ParseIP(v)) {
			t.Fatalf("unsafe IP accepted: %s", v)
		}
	}
	if IsUnsafeIP(net.ParseIP("1.1.1.1")) {
		t.Fatal("ordinary public address denied")
	}
	for _, v := range []string{"https://service.example.invalid/a", "https://child.service.example.invalid", "http://u:p@example.invalid/x", "file:///private", "http://[64:ff9b::7f00:1]/", "http://127.0.0.1", "http://8.8.8.8"} {
		if ValidRemoteHTTPURL(v) {
			t.Fatalf("unsafe URL accepted: %s", v)
		}
	}
	if !ValidRemoteHTTPURL("https://files.example.invalid/download?id=fixture") {
		t.Fatal("ordinary HTTPS URL denied")
	}
	t.Setenv("DRIVE_REMOTE_DENY_CIDRS", "bad prefix")
	if !IsUnsafeIP(net.ParseIP("1.1.1.1")) {
		t.Fatal("invalid operator policy did not fail closed")
	}
}

func TestSafeHTTPRedirectStripsSensitiveHeaders(t *testing.T) {
	t.Setenv("DRIVE_REMOTE_DENY_CIDRS", "")
	t.Setenv("DRIVE_REMOTE_DENY_HOSTS", "")
	t.Setenv("SITE_URL", "")
	req, _ := http.NewRequest("GET", "https://1.1.1.1/fixture", nil)
	for _, key := range []string{"Authorization", "Cookie", "Referer"} {
		req.Header.Set(key, "synthetic")
	}
	if e := SafeHTTPClient(time.Second).CheckRedirect(req, nil); e != nil {
		t.Fatal(e)
	}
	for _, key := range []string{"Authorization", "Cookie", "Referer"} {
		if req.Header.Get(key) != "" {
			t.Fatal("sensitive redirect header", key)
		}
	}
}
