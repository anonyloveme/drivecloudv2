package writers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

var req = Request{1, "fence", strings.Repeat("a", 32), strings.Repeat("b", 64)}

func configured() *Gate {
	g := New()
	g.configured = true
	g.started = true
	g.persist = func(marker, marker) error { return nil }
	g.workerIdle = func() bool { return true }
	g.releaseReady = func() bool { return true }
	return g
}
func release() Request { r := req; r.Command = "release"; return r }
func TestAllHTTPIncludingReadAndPublicUploadFence(t *testing.T) {
	g := configured()
	paths := []string{"/api/files", "/api/gdrive/oauth/callback", "/api/settings/backup-v2/catalog", "/r/example/upload", "/webdav/foo", "/s3/foo", "/api/vault/files", "/api/ws", "/assets/main.js"}
	count := 0
	h := g.WrapHTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { count++; w.WriteHeader(204) }))
	for _, p := range paths {
		res := httptest.NewRecorder()
		h.ServeHTTP(res, httptest.NewRequest("GET", p, nil))
		if res.Code != 204 {
			t.Fatal(p, res.Code)
		}
	}
	if r := g.Handle(req); !r.OK || r.ReadyToStop {
		t.Fatal(r)
	}
	if r := g.Handle(req); !r.ReadyToStop || !r.TelegramSessionMayFlush || r.Coverage[Telegram] {
		t.Fatal(r)
	}
	for _, p := range paths {
		res := httptest.NewRecorder()
		h.ServeHTTP(res, httptest.NewRequest("GET", p, nil))
		if res.Code != 503 || res.Header().Get("Cache-Control") != "no-store" {
			t.Fatal(p, res.Code)
		}
	}
	if count != len(paths) {
		t.Fatal(count)
	}
}
func TestActiveTaskForkWhileFencedAndTrueDrain(t *testing.T) {
	g := configured()
	ctx, done, ok := g.acquire(context.Background(), API, "")
	if !ok {
		t.Fatal()
	}
	r := g.Handle(req)
	if r.ReadyToStop || r.Active != 1 || r.Coverage[API] {
		t.Fatal(r)
	}
	if _, _, ok = g.acquire(context.Background(), Upload, ""); ok {
		t.Fatal("new work admitted")
	}
	child, childDone, ok := g.acquire(context.WithoutCancel(ctx), Upload, "")
	if !ok {
		t.Fatal("child lost")
	}
	done()
	r = g.Handle(req)
	if r.ReadyToStop || r.Active != 1 || r.Coverage[Upload] {
		t.Fatal(r)
	}
	_, grandDone, ok := g.acquire(child, Google, "")
	if !ok {
		t.Fatal("grandchild lost")
	}
	childDone()
	if _, _, ok = g.acquire(child, Upload, ""); ok {
		t.Fatal("finished parent bypass")
	}
	if r = g.Handle(req); r.ReadyToStop || r.Active != 1 {
		t.Fatal(r)
	}
	grandDone()
	grandDone()
	if r = g.Handle(req); !r.ReadyToStop || r.Active != 0 {
		t.Fatal(r)
	}
}
func TestContextlessChildRegisteredBeforeS3Return(t *testing.T) {
	g := configured()
	_, done, _ := g.acquire(context.Background(), S3, "")
	g.Handle(req)
	_, retained, ok := g.acquire(context.Background(), S3, S3)
	if !ok {
		t.Fatal("S3 continuation lost")
	}
	done()
	if g.Handle(req).ReadyToStop {
		t.Fatal("false drain")
	}
	retained()
	if _, _, ok = g.acquire(context.Background(), S3, S3); ok {
		t.Fatal("stale contextless continuation")
	}
}
func TestCancelOnlyLiveWebsocketAndWaitForHandler(t *testing.T) {
	g := configured()
	entered := make(chan struct{})
	finished := make(chan struct{})
	h := g.WrapHTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { close(entered); <-r.Context().Done(); close(finished) }))
	handlerDone := make(chan struct{})
	go func() {
		defer close(handlerDone)
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/api/ws", nil))
	}()
	<-entered
	g.Handle(req)
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("WS not cancelled")
	}
	<-handlerDone
	if !g.Handle(req).ReadyToStop {
		t.Fatal("drain not ready")
	}
}
func TestDurabilityReplayIdentityAndAbort(t *testing.T) {
	g := configured()
	calls := 0
	g.persist = func(old, next marker) error { calls++; return nil }
	if !g.Handle(req).OK || !g.Handle(req).OK || calls != 1 {
		t.Fatal("idempotence")
	}
	wrong := release()
	wrong.JobID = strings.Repeat("c", 32)
	if g.Handle(wrong).OK {
		t.Fatal("wrong job")
	}
	if !g.Handle(release()).OK || calls != 2 {
		t.Fatal("release")
	}
	if g.Handle(req).OK {
		t.Fatal("old job replay")
	}
	if g.Handle(release()).OK {
		t.Fatal("old release replay")
	}
}
func TestPersistFailureStaysClosed(t *testing.T) {
	g := configured()
	g.persist = func(marker, marker) error { return errors.New("sync failed") }
	if r := g.Handle(req); r.OK || !r.Fenced || r.ReadyToStop {
		t.Fatal(r)
	}
	if _, _, ok := g.acquire(context.Background(), API, ""); ok {
		t.Fatal("reopened")
	}
}
func TestReleaseWhileOldAdmittedWorkCompletes(t *testing.T) {
	g := configured()
	_, done, _ := g.acquire(context.Background(), API, "")
	defer done()
	r := g.Handle(req)
	if !r.ReadyToRelease || r.ReadyToStop {
		t.Fatal(r)
	}
	if !g.Handle(release()).OK {
		t.Fatal("abort must reopen")
	}
}
func TestWorkerUnknownAndReadinessNotFalseGreen(t *testing.T) {
	g := configured()
	g.workerIdle = func() bool { return false }
	r := g.Handle(req)
	if r.Coverage[RemoteWorker] || r.ReadyToStop {
		t.Fatal(r)
	}
	g.workerIdle = func() bool { return true }
	g.releaseReady = func() bool { return false }
	r = g.Handle(req)
	if r.ReadyToStop || r.ReadyToRelease || g.Handle(release()).OK {
		t.Fatal(r)
	}
}
func TestConcurrentAdmissionFenceAndDrain(t *testing.T) {
	g := configured()
	var group sync.WaitGroup
	for i := 0; i < 300; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			_, done, ok := g.acquire(context.Background(), Upload, "")
			if ok {
				time.Sleep(time.Millisecond)
				done()
			}
		}()
	}
	g.Handle(req)
	group.Wait()
	for i := 0; i < 20; i++ {
		if _, _, ok := g.acquire(context.Background(), Upload, ""); ok {
			t.Fatal("admitted after barrier")
		}
	}
	if !g.Handle(req).ReadyToStop {
		t.Fatal("count leaked")
	}
}
func TestUnconfiguredNoFalseGreenAndCanonicalDecoder(t *testing.T) {
	if r := New().Handle(req); r.OK || r.ReadyToStop {
		t.Fatal(r)
	}
	raw, _ := json.Marshal(req)
	if r, e := decode(raw); e != nil || r != req {
		t.Fatal(r, e)
	}
	for _, r := range []string{" " + string(raw), strings.Replace(string(raw), "{", "{\"protocol\":1,", 1), strings.Replace(string(raw), "{", "{\"extra\":0,", 1), string(raw) + "{}"} {
		if _, e := decode([]byte(r)); e == nil {
			t.Fatal("noncanonical")
		}
	}
}

func TestRegistryProbeDuringLeaseChangeIsNeverGreen(t *testing.T) {
	g := configured()
	ctx, done, _ := g.acquire(context.Background(), API, "")
	g.Handle(req)
	g.workerIdle = func() bool {
		_, finish, ok := g.acquire(ctx, RemoteWorker, "")
		if ok {
			finish()
		}
		done()
		return true
	}
	r := g.Handle(req)
	if r.ReadyToStop || r.Coverage[RemoteWorker] {
		t.Fatal("stale worker probe falsely declared safe")
	}
	g.workerIdle = func() bool { return true }
	if !g.Handle(req).ReadyToStop {
		t.Fatal("new stable observation should pass")
	}
}
