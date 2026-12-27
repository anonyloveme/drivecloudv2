package lifecycle

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPublicReceiptRequiresSignedIndexAndOperationalState(t *testing.T) {
	data := []byte("<html>release</html>")
	q := sha256.Sum256(data)
	sha := hex.EncodeToString(q[:])
	good := true
	modified := false
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "product.example" || r.Header.Get("Cookie") != "" || r.Header.Get("X-Forwarded-Proto") != "https" {
			w.WriteHeader(400)
			return
		}
		switch r.URL.Path {
		case "/api/system/status":
			w.Header().Set("Content-Type", "application/json")
			if good {
				w.Write([]byte(`{"authorized":true,"running":true,"ready":true,"admin_exists":true,"authenticated":false,"is_admin":false,"setup_complete":true,"has_default_api":true}`))
			} else {
				w.Write([]byte(`{"ready":true}`))
			}
		case "/v2/login":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			if modified {
				w.Write([]byte("<html>other</html>"))
			} else {
				w.Write(data)
			}
		default:
			w.WriteHeader(404)
		}
	}))
	defer h.Close()
	run := func() bool {
		return probeSite(context.Background(), h.Client(), h.URL, "product.example", sha, true, "") == nil
	}
	if !run() {
		t.Fatal("valid pair")
	}
	modified = true
	if run() {
		t.Fatal("accepted other release")
	}
	modified = false
	good = false
	if run() {
		t.Fatal("accepted 200 without readiness")
	}
}
