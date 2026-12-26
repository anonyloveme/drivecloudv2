package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"testing"

	"github.com/gin-gonic/gin"
	"telecloud/config"
	"telecloud/remoteworker"
)

func TestCookieTargetDenialProjectsOnlyStaticCode(t *testing.T) {
	if !errors.Is(remoteworker.ErrUnsupportedCookieTarget, remoteworker.ErrDenied) {
		t.Fatal("specific denial does not preserve generic definite rejection")
	}
	for _, tc := range []struct {
		err  error
		code string
	}{{remoteworker.ErrUnsupportedCookieTarget, "unsupported_cookie_target"}, {remoteworker.ErrDenied, "worker_request_denied"}} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/ytdlp/formats", nil)
		workerHTTPError(c, tc.err)
		var out map[string]any
		if w.Code != 400 || json.Unmarshal(w.Body.Bytes(), &out) != nil || len(out) != 1 || out["error"] != tc.code {
			t.Fatal("wrong safe error response")
		}
	}
}

type deniedCookieGateway struct {
	*fakeWorker
	stages int
}

func (f *deniedCookieGateway) StageInput(_ context.Context, owner, kind, target string, data []byte) (remoteworker.InputReceipt, error) {
	f.stages++
	if kind != "cookies" || owner == "" || target != "https://example.invalid/fixture" || string(data) != "# Netscape HTTP Cookie File\n# synthetic-only test\n" {
		return remoteworker.InputReceipt{}, remoteworker.ErrDenied
	}
	return remoteworker.InputReceipt{}, remoteworker.ErrUnsupportedCookieTarget
}

func TestCookieTargetDenialBeforeFormatOrDownloadAdmission(t *testing.T) {
	a := workerFixture(t)
	r := newWorkerJobs()
	f := &deniedCookieGateway{fakeWorker: workerMock()}
	f.cap.OwnerCookies = true
	dir := t.TempDir()
	if e := os.Chmod(dir, 0700); e != nil {
		t.Fatal(e)
	}
	root, name, e := openWorkerCookieStore(dir, a, true)
	if e != nil {
		t.Fatal(e)
	}
	data := []byte("# Netscape HTTP Cookie File\n# synthetic-only test\n")
	if e = writeWorkerCookie(root, name, data, func() error { return nil }); e != nil {
		root.Close()
		t.Fatal(e)
	}
	root.Close()
	h := &Handler{worker: f, workerJobs: r, cfg: &config.Config{CookiesDir: dir}}
	for _, tc := range []struct {
		path   string
		handle func(*gin.Context)
	}{{"/api/ytdlp/formats", h.handlePostYTDLPFormats}, {"/api/ytdlp/download", h.handlePostYTDLPDownload}} {
		c, w := workerContext(http.MethodPost, tc.path, url.Values{"url": {"https://example.invalid/fixture"}, "use_cookies": {"true"}, "path": {"/Empty"}, "download_type": {"video"}})
		tc.handle(c)
		var out map[string]any
		if w.Code != 400 || json.Unmarshal(w.Body.Bytes(), &out) != nil || len(out) != 1 || out["error"] != "unsupported_cookie_target" {
			t.Fatalf("typed denial not preserved on %s", tc.path)
		}
		if f.submits != 0 || f.lookups != 0 || r.needsReview() || len(r.jobs) != 0 {
			t.Fatal("denied cookie staging launched a job, retried, or left admission blocked")
		}
	}
	if f.stages != 2 {
		t.Fatalf("expected each explicit user request once, got %d", f.stages)
	}
	// A no-cookie selection remains a separate user action; no automatic
	// fallback was performed by either denied request.
	c, _ := workerContext(http.MethodPost, "/api/ytdlp/formats", url.Values{"use_cookies": {"false"}})
	if id, ok := h.stageWorkerCookie(c, a, f.cap, "https://example.invalid/fixture"); !ok || id != "" || f.stages != 2 || f.submits != 0 {
		t.Fatal("no-cookie choice was not explicit")
	}
}
