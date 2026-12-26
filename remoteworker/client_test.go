package remoteworker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

var fixtureOwner = strings.Repeat("a", 64)
var fixtureToken = strings.Repeat("fixture-token-", 4)
var fixtureID = strings.Repeat("b", 32)

func digest(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }
func testClient(t *testing.T, fn func(http.ResponseWriter, *http.Request)) *Client {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+fixtureToken || r.Header.Get("X-Owner-Scope") != fixtureOwner {
			t.Error("missing owner/private token")
			w.WriteHeader(401)
			return
		}
		fn(w, r)
	}))
	t.Cleanup(s.Close)
	return &Client{http: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, base: s.URL, token: fixtureToken}
}
func response(w http.ResponseWriter, code int, v any) {
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
func TestTypedWorkerContract(t *testing.T) {
	ctx := context.Background()
	cap := Capabilities{Protocol: 1, DurableAdmission: true, MediaInfo: true, MediaDownload: true, Torrent: true, ArtifactExport: true, TorrentUpload: true, OwnerCookies: true}
	target := "https://example.invalid/fixture"
	var calls int
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/capabilities":
			response(w, 200, cap)
		case "POST /v1/inputs/cookies":
			b, _ := io.ReadAll(r.Body)
			if string(b) != "synthetic" || r.Header.Get("X-Input-Target") != target || r.Header.Get("Content-Type") != "application/octet-stream" {
				t.Error("input contract mismatch")
			}
			response(w, 201, InputReceipt{fixtureID, "cookies", int64(len(b)), digest(b), time.Now().Add(10 * time.Minute).Unix()})
		case "POST /v1/jobs":
			var q Request
			if json.NewDecoder(r.Body).Decode(&q) != nil || q.AdmissionID != fixtureID || q.Kind != MediaDownload || q.Target != target || q.FormatID != "22" || q.InfoJobID != fixtureID || q.CookieInputID != fixtureID || q.DownloadType != "video" {
				t.Error("typed job request mismatch")
			}
			response(w, 202, State{fixtureID, MediaDownload, "queued", 0, nil, false})
		case "GET /v1/jobs/" + fixtureID:
			response(w, 200, State{fixtureID, MediaDownload, "fetch_complete", 100, &Outcome{Status: "complete", Artifacts: []Artifact{{"fixture.mp4", 5, digest([]byte("hello"))}}}, false})
		case "POST /v1/jobs/" + fixtureID + "/cancel":
			response(w, 202, State{fixtureID, MediaDownload, "cancel_requested", 10, nil, false})
		case "POST /v1/jobs/" + fixtureID + "/ack":
			response(w, 202, map[string]bool{"ack_queued": true})
		default:
			t.Error("unexpected route")
			w.WriteHeader(404)
		}
	})
	got, e := c.Capabilities(ctx, fixtureOwner)
	if e != nil || got != cap || !got.MediaReady() || !got.TorrentReady() {
		t.Fatalf("capabilities %v %v", got, e)
	}
	in, e := c.StageInput(ctx, fixtureOwner, "cookies", target, []byte("synthetic"))
	if e != nil || in.ID != fixtureID {
		t.Fatalf("input: %v", e)
	}
	if _, e = c.Submit(ctx, fixtureOwner, Request{AdmissionID: fixtureID, Kind: MediaDownload, Target: target, FormatID: "22", InfoJobID: fixtureID, CookieInputID: fixtureID, DownloadType: "video"}); e != nil {
		t.Fatal(e)
	}
	if s, e := c.Status(ctx, fixtureOwner, fixtureID, MediaDownload); e != nil || s.State != "fetch_complete" {
		t.Fatalf("status %v %v", s, e)
	}
	if s, e := c.Cancel(ctx, fixtureOwner, fixtureID, MediaDownload); e != nil || s.State != "cancel_requested" {
		t.Fatalf("cancel: %v %v", s, e)
	}
	if e = c.Ack(ctx, fixtureOwner, fixtureID); e != nil {
		t.Fatal(e)
	}
	if calls != 6 {
		t.Fatalf("expected 6 typed IPC calls, got %d", calls)
	}
	for _, q := range []Request{{Kind: Torrent, Target: "magnet:?xt=fixture", TorrentInputID: fixtureID}, {Kind: MediaDownload, Target: target, FormatID: "../../x", InfoJobID: fixtureID, DownloadType: "video"}, {Kind: MediaInfo, Target: "http://example.invalid/", CookieInputID: fixtureID}} {
		if _, e = c.Submit(ctx, fixtureOwner, q); e == nil {
			t.Fatal("invalid request admitted")
		}
	}
	if _, e = c.StageInput(ctx, fixtureOwner, "cookies", "http://example.invalid", []byte("fixture")); e == nil {
		t.Fatal("plaintext cookie staging admitted")
	}
	if _, e = c.Status(ctx, fixtureOwner, "../bad", Torrent); e == nil {
		t.Fatal("unsafe id admitted")
	}
	if calls != 6 {
		t.Fatal("invalid requests caused IPC")
	}
}
func TestWorkerMalformedResponsesFailClosed(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name, path, method, body string
		code                     int
		check                    func(*Client) error
	}{
		{"unknown capability field", "/v1/capabilities", "GET", "{\"protocol\":1,\"torrent\":true,\"unexpected\":true}", 200, func(c *Client) error { _, e := c.Capabilities(ctx, fixtureOwner); return e }},
		{"wrong job id", "/v1/jobs/" + fixtureID, "GET", "{\"id\":\"" + strings.Repeat("c", 32) + "\",\"kind\":\"torrent\",\"state\":\"running\",\"percent\":20}", 200, func(c *Client) error { _, e := c.Status(ctx, fixtureOwner, fixtureID, Torrent); return e }},
		{"fake terminal", "/v1/jobs/" + fixtureID, "GET", "{\"id\":\"" + fixtureID + "\",\"kind\":\"torrent\",\"state\":\"fetch_complete\",\"percent\":100,\"result\":{\"status\":\"complete\",\"artifacts\":[]}}", 200, func(c *Client) error { _, e := c.Status(ctx, fixtureOwner, fixtureID, Torrent); return e }},
		{"false ACK", "/v1/jobs/" + fixtureID + "/ack", "POST", "{\"ack_queued\":false}", 202, func(c *Client) error { return c.Ack(ctx, fixtureOwner, fixtureID) }},
		{"redirect", "/v1/capabilities", "GET", "", 302, func(c *Client) error { _, e := c.Capabilities(ctx, fixtureOwner); return e }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != tc.path || r.Method != tc.method {
					t.Error("unexpected path; redirect followed")
				}
				w.Header().Set("Location", "/unexpected")
				w.WriteHeader(tc.code)
				_, _ = io.WriteString(w, tc.body)
			})
			if tc.check(c) == nil {
				t.Fatal("malformed response accepted")
			}
		})
	}
}
func TestWorkerExportVerifiedCopyAndCollisions(t *testing.T) {
	subtree := t.TempDir()
	export, e := filepath.EvalSymlinks(subtree)
	if e != nil {
		t.Fatal(e)
	}
	temp, _ := filepath.EvalSymlinks(t.TempDir())
	if e = os.MkdirAll(filepath.Join(export, fixtureID, "folder"), 0700); e != nil {
		t.Fatal(e)
	}
	data := []byte("fixture export")
	src := filepath.Join(export, fixtureID, "folder", "fixture.bin")
	if e = os.WriteFile(src, data, 0600); e != nil {
		t.Fatal(e)
	}
	a := Artifact{"folder/fixture.bin", int64(len(data)), digest(data)}
	c := &Client{exportRoot: export}
	f, e := c.CopyVerifiedArtifact(context.Background(), fixtureID, a, temp)
	if e != nil {
		t.Fatal(e)
	}
	got, e := os.ReadFile(f)
	if e != nil || string(got) != string(data) {
		t.Fatal("verified copy mismatch")
	}
	_ = os.Remove(f)
	_ = os.Remove(filepath.Dir(f))
	for _, bad := range []Artifact{{a.Path, a.Bytes, strings.Repeat("f", 64)}, {a.Path, a.Bytes + 1, a.SHA256}, {"../outside", 0, digest(nil)}, {"folder/fixture.bin.aria2", 0, digest(nil)}} {
		if f, e = c.CopyVerifiedArtifact(context.Background(), fixtureID, bad, temp); e == nil || f != "" {
			t.Fatal("bad artifact accepted")
		}
	}
	if files, e := os.ReadDir(temp); e != nil || len(files) != 0 {
		t.Fatal("failed verification leaked temp files")
	}
	if e = os.Link(src, filepath.Join(export, fixtureID, "folder", "alias.bin")); e == nil && runtime.GOOS == "linux" {
		bad := a
		bad.Path = "folder/alias.bin"
		if f, e = c.CopyVerifiedArtifact(context.Background(), fixtureID, bad, temp); e == nil || f != "" {
			t.Fatal("hardlinked artifact accepted")
		}
	}
	for _, paths := range [][]string{{"file", "file/child"}, {"file/child", "FILE"}, {"a/file", "A/other"}, {"dup", "dup"}, {"bad/../x"}, {"CON"}} {
		var aa []Artifact
		for _, p := range paths {
			aa = append(aa, Artifact{p, 0, digest(nil)})
		}
		if ValidateArtifacts(aa, Torrent) == nil {
			t.Fatal("invalid artifact tree", paths)
		}
	}
}
