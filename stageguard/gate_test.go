package stageguard

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func fixtureIdentity() Identity { return Identity{"2.0.1", "fixture-commit", strings.Repeat("a", 64)} }
func allReady() Evidence {
	return Evidence{true, true, true, true, true, true, true, true, true, true, true, true, true, true, true, true}
}
func promoteRequest(s Status) Request {
	return Request{"promote", s.Identity, s.Challenge, strings.Repeat("b", 64)}
}
func statusRequest() Request { return Request{Command: "status"} }
func TestStagedHTTPClosedAllPathsUntilPrivatePromotion(t *testing.T) {
	var called atomic.Int32
	g, e := New(fixtureIdentity(), func(context.Context) Evidence { return allReady() }, func(context.Context) error { return nil })
	if e != nil {
		t.Fatal(e)
	}
	h := g.WrapHTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called.Add(1); w.WriteHeader(200) }))
	for _, m := range []string{"GET", "HEAD", "POST", "PATCH", "PUT", "DELETE", "PROPFIND", "MKCOL", "OPTIONS"} {
		for _, p := range []string{"/api/system/status", "/api/upload-api/upload", "/login", "/setup", "/r/fixture/upload", "/s3/bucket", "/webdav/a", "/ws", "/stage/promote"} {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(m, p, nil))
			if rec.Code != 503 || rec.Header().Get("Retry-After") != "30" || !strings.Contains(rec.Header().Get("Cache-Control"), "no-store") {
				t.Fatal(m, p, rec.Code)
			}
		}
	}
	if called.Load() != 0 {
		t.Fatal("pre-staged handler executed")
	}
	s := g.HandlePrivate(context.Background(), statusRequest()).Status
	if !s.ReadyForPrivatePromotion || s.PublicHTTPAdmitted || s.PossibleWritesBoundary || len(s.Challenge) != 64 {
		t.Fatal(s)
	}
	wrong := promoteRequest(s)
	wrong.Identity.Commit = "different"
	if g.HandlePrivate(context.Background(), wrong).OK {
		t.Fatal("wrong identity accepted")
	}
	wrong = promoteRequest(s)
	wrong.ExternalBoundarySHA = ""
	if g.HandlePrivate(context.Background(), wrong).OK {
		t.Fatal("missing external boundary accepted")
	}
	r := g.HandlePrivate(context.Background(), promoteRequest(s))
	if !r.OK || !r.Status.PublicHTTPAdmitted || !r.Status.PossibleWritesBoundary || r.Status.ExternalBoundarySHA != strings.Repeat("b", 64) || r.Status.Challenge != "" {
		t.Fatal(r)
	}
	if g.HandlePrivate(context.Background(), promoteRequest(s)).OK {
		t.Fatal("replay")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/api/upload", nil))
	if rec.Code != 200 || called.Load() != 1 {
		t.Fatal(rec.Code)
	}
}
func TestStagedIncompleteEvidenceNeverActivates(t *testing.T) {
	ev := allReady()
	ev.BotPoolParked = false
	var n atomic.Int32
	g, e := New(fixtureIdentity(), func(context.Context) Evidence { return ev }, func(context.Context) error { n.Add(1); return nil })
	if e != nil {
		t.Fatal(e)
	}
	s := g.HandlePrivate(context.Background(), statusRequest()).Status
	if s.ReadyForPrivatePromotion {
		t.Fatal("unparked bot accepted")
	}
	if r := g.HandlePrivate(context.Background(), promoteRequest(s)); r.OK || r.Status.PublicHTTPAdmitted || n.Load() != 0 {
		t.Fatal(r)
	}
	ev = allReady()
	ev.MainSessionBuffered = false
	if r := g.HandlePrivate(context.Background(), promoteRequest(s)); r.OK || n.Load() != 0 {
		t.Fatal(r)
	}
	ev = allReady()
	ev.RemoteWorkerParked = false
	if g.HandlePrivate(context.Background(), statusRequest()).Status.ReadyForPrivatePromotion {
		t.Fatal("unparked remote worker accepted")
	}
	if r := g.HandlePrivate(context.Background(), promoteRequest(s)); r.OK || n.Load() != 0 {
		t.Fatal(r)
	}
}
func TestStagedActivationFailureConsumesBoundaryAndStaysClosed(t *testing.T) {
	var n atomic.Int32
	g, e := New(fixtureIdentity(), func(context.Context) Evidence { return allReady() }, func(context.Context) error { n.Add(1); return errors.New("fixture failure") })
	if e != nil {
		t.Fatal(e)
	}
	s := g.HandlePrivate(context.Background(), statusRequest()).Status
	r := g.HandlePrivate(context.Background(), promoteRequest(s))
	if r.OK || r.Status.Phase != "manual_forward_fix_only" || !r.Status.PossibleWritesBoundary || r.Status.PublicHTTPAdmitted || r.Status.Challenge != "" || n.Load() != 1 {
		t.Fatal(r)
	}
	if r := g.HandlePrivate(context.Background(), promoteRequest(s)); r.OK || n.Load() != 1 {
		t.Fatal("failed activation retried")
	}
}
func TestStagedConcurrentActivationRemainsClosedAndShutdownCancels(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	g, e := New(fixtureIdentity(), func(context.Context) Evidence { return allReady() }, func(ctx context.Context) error {
		close(entered)
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	if e != nil {
		t.Fatal(e)
	}
	s := g.HandlePrivate(context.Background(), statusRequest()).Status
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan Response, 1)
	go func() { done <- g.HandlePrivate(ctx, promoteRequest(s)) }()
	<-entered
	st := g.HandlePrivate(context.Background(), statusRequest()).Status
	if st.Phase != "promoting_irreversible" || st.PublicHTTPAdmitted || !st.PossibleWritesBoundary {
		t.Fatal(st)
	}
	if r := g.HandlePrivate(context.Background(), promoteRequest(s)); r.OK {
		t.Fatal("concurrent duplicate accepted")
	}
	rec := httptest.NewRecorder()
	g.WrapHTTP(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("HTTP opened during activation") })).ServeHTTP(rec, httptest.NewRequest("GET", "/api/system/status", nil))
	if rec.Code != 503 {
		t.Fatal(rec.Code)
	}
	cancel()
	select {
	case r := <-done:
		if r.OK || r.Status.PublicHTTPAdmitted || !r.Status.PossibleWritesBoundary {
			t.Fatal(r)
		}
	case <-time.After(time.Second):
		t.Fatal("shutdown did not cancel activation")
	}
}
func TestStagedCanonicalPrivateFrameRejectsUnknownDuplicateCommands(t *testing.T) {
	raw, _ := json.Marshal(statusRequest())
	if _, e := decodeRequest(raw); e != nil {
		t.Fatal(e)
	}
	bad := []string{"{}", string(raw) + "\n", strings.Replace(string(raw), "\"command\":\"status\"", "\"command\":\"status\",\"command\":\"promote\"", 1), strings.Replace(string(raw), "\"command\":\"status\"", "\"command\":\"status\",\"url\":\"https://fixture.example\"", 1)}
	for _, b := range bad {
		if _, e := decodeRequest([]byte(b)); e == nil {
			t.Fatal("noncanonical/unknown command frame accepted")
		}
	}
}
