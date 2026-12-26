package remoteworker

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

const canonicalCookieTargetDenial = "{\"error\":\"unsupported_cookie_target\"}\n"

func TestCookieTargetDenialStrictWireContract(t *testing.T) {
	ctx := context.Background()
	synthetic := []byte("synthetic input for private broker mock")
	for _, tc := range []struct {
		name, contentType, body, kind string
		status                        int
		special                       bool
	}{
		{"exact canonical", "application/json", canonicalCookieTargetDenial, "cookies", 400, true},
		{"generic code", "application/json", "{\"error\":\"worker_request_denied\"}", "cookies", 400, false},
		{"extra unknown field", "application/json", "{\"error\":\"unsupported_cookie_target\",\"detail\":\"synthetic-private-marker\"}", "cookies", 400, false},
		{"duplicate error field", "application/json", "{\"error\":\"unsupported_cookie_target\",\"error\":\"unsupported_cookie_target\"}", "cookies", 400, false},
		{"multiple JSON values", "application/json", canonicalCookieTargetDenial + "{}", "cookies", 400, false},
		{"malformed", "application/json", "unsupported_cookie_target synthetic-private-marker", "cookies", 400, false},
		{"missing JSON Content-Type", "text/plain", canonicalCookieTargetDenial, "cookies", 400, false},
		{"oversize", "application/json", canonicalCookieTargetDenial + strings.Repeat(" ", 300), "cookies", 400, false},
		{"wrong status", "application/json", canonicalCookieTargetDenial, "cookies", 403, false},
		{"wrong input kind", "application/json", canonicalCookieTargetDenial, "torrent", 400, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				calls++
				if r.Method != "POST" || r.URL.Path != "/v1/inputs/"+tc.kind {
					t.Fatal("unexpected request")
				}
				w.Header().Set("Content-Type", tc.contentType)
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			})
			target := ""
			if tc.kind == "cookies" {
				target = "https://example.invalid/fixture"
			}
			receipt, e := c.StageInput(ctx, fixtureOwner, tc.kind, target, synthetic)
			if calls != 1 || receipt.ID != "" || e == nil || !errors.Is(e, ErrDenied) || errors.Is(e, ErrUnsupportedCookieTarget) != tc.special {
				t.Fatalf("unexpected sanitized result, special=%t", errors.Is(e, ErrUnsupportedCookieTarget))
			}
			if strings.Contains(e.Error(), "synthetic-private-marker") || strings.Contains(e.Error(), target) && target != "" {
				t.Fatal("untrusted data surfaced")
			}
		})
	}
}

func TestCookieTargetDenialSubmitNeverSpecial(t *testing.T) {
	for _, tc := range []struct {
		name            string
		req             Request
		status          int
		special, denied bool
	}{
		{"cookie media info", Request{AdmissionID: fixtureID, Kind: MediaInfo, Target: "https://example.invalid/fixture", CookieInputID: fixtureID}, 400, false, true},
		{"cookie media download", Request{AdmissionID: fixtureID, Kind: MediaDownload, Target: "https://example.invalid/fixture", CookieInputID: fixtureID, DownloadType: "video"}, 400, false, true},
		{"no-cookie media", Request{AdmissionID: fixtureID, Kind: MediaInfo, Target: "https://example.invalid/fixture"}, 400, false, true},
		{"torrent", Request{AdmissionID: fixtureID, Kind: Torrent, Target: "magnet:?xt=fixture"}, 400, false, true},
		{"ambiguous conflict stays unknown", Request{AdmissionID: fixtureID, Kind: MediaInfo, Target: "https://example.invalid/fixture", CookieInputID: fixtureID}, 409, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				calls++
				if r.Method != "POST" || r.URL.Path != "/v1/jobs" {
					t.Fatal("unexpected request")
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, canonicalCookieTargetDenial)
			})
			s, e := c.Submit(context.Background(), fixtureOwner, tc.req)
			if calls != 1 || s.ID != "" || e == nil || errors.Is(e, ErrUnsupportedCookieTarget) != tc.special || errors.Is(e, ErrDenied) != tc.denied {
				t.Fatal("submit rejection misclassified")
			}
			if tc.status == 409 && !errors.Is(e, ErrUnknown) {
				t.Fatal("ambiguous response became definite")
			}
		})
	}
}
