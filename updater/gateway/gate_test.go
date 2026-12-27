package gateway

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const host = "example.test"

var sha1 = strings.Repeat("a", 64)
var sha2 = strings.Repeat("b", 64)
var tid = strings.Repeat("c", 32)
var tid2 = strings.Repeat("d", 32)

func closed(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(503)
	_, _ = io.WriteString(w, "Maintenance")
}
func testGate(t *testing.T, h http.Handler) (*Gate, *httptest.Server, *httptest.Server) {
	b := httptest.NewServer(h)
	g, e := New(host, strings.TrimPrefix(b.URL, "http://"), http.HandlerFunc(closed), http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "phase_status") }))
	if e != nil {
		t.Fatal(e)
	}
	f := httptest.NewServer(g)
	return g, b, f
}
func verify(context.Context, string) error { return nil }
func req(t *testing.T, url string) (int, string) {
	r, _ := http.NewRequest("GET", url, nil)
	r.Host = host
	resp, e := http.DefaultClient.Do(r)
	if e != nil {
		t.Fatal(e)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}
func TestInitialClosedAndRepeatedEpochs(t *testing.T) {
	var got atomic.Int32
	g, b, f := testGate(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got.Add(1); fmt.Fprint(w, "open") }))
	defer b.Close()
	defer f.Close()
	ctx := context.Background()
	if c, _ := req(t, f.URL+"/"); c != 503 || got.Load() != 0 {
		t.Fatal(c)
	}
	if c, b := req(t, f.URL+"/.well-known/drivecloud-update-status"); c != 200 || b != "phase_status" {
		t.Fatal(c, b)
	}
	if e := g.OpenVerified(ctx, Pin{0, tid}, sha1, func(context.Context, string) error { return errors.New("unverified") }); e == nil {
		t.Fatal("opened unverified")
	}
	if e := g.OpenVerified(ctx, Pin{0, tid}, sha1, verify); e != nil {
		t.Fatal(e)
	}
	if c, b := req(t, f.URL); c != 200 || b != "open" {
		t.Fatal(c, b)
	}
	p, e := g.Fence(tid2, sha1)
	if e != nil {
		t.Fatal(e)
	}
	if e := g.Drain(ctx, p); e != nil {
		t.Fatal(e)
	}
	if e := g.OpenVerified(ctx, p, sha2, verify); e != nil {
		t.Fatal(e)
	}
	if _, e := g.Fence(tid, sha1); e == nil {
		t.Fatal("stale allocation")
	}
	p2, e := g.Fence(tid, sha2)
	if e != nil {
		t.Fatal(e)
	}
	if e := g.OpenVerified(ctx, p, sha2, verify); e == nil {
		t.Fatal("replayed stale gate")
	}
	if e := g.OpenVerified(ctx, p2, sha2, verify); e != nil {
		t.Fatal(e)
	}
}
func TestDrainFinishesAlreadyAdmittedRequest(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	g, b, f := testGate(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { close(entered); <-release; fmt.Fprint(w, "finished") }))
	defer b.Close()
	defer f.Close()
	if e := g.OpenVerified(context.Background(), Pin{0, tid}, sha1, verify); e != nil {
		t.Fatal(e)
	}
	done := make(chan string, 1)
	go func() { _, s := req(t, f.URL+"/upload"); done <- s }()
	<-entered
	p, e := g.Fence(tid2, sha1)
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
	if g.Drain(ctx, p) == nil {
		t.Fatal("writer still active")
	}
	cancel()
	if c, _ := req(t, f.URL+"/other"); c != 503 {
		t.Fatal(c)
	}
	close(release)
	if <-done != "finished" {
		t.Fatal("aborted accepted task")
	}
	if e := g.Drain(context.Background(), p); e != nil {
		t.Fatal(e)
	}
}
func TestNotificationWS101AndDrain(t *testing.T) {
	ch := make(chan bool, 1)
	g, b, f := testGate(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		valid := r.Host == host && r.Header.Get("Origin") == "https://"+host && r.Header.Get("Cookie") == "session_token=synthetic" && r.Header.Get("X-Forwarded-Host") == host && r.Header.Get("Upgrade") == "websocket" && r.Header.Get("X-Original-Host") == ""
		ch <- valid
		if !valid {
			http.Error(w, "denied", 403)
			return
		}
		c, rw, e := w.(http.Hijacker).Hijack()
		if e != nil {
			return
		}
		defer c.Close()
		// RFC example key/accept (synthetic, not real application authentication).
		rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Accept: s3pPLMBiTxaQ9kYGzzhZRbK+xOo=\r\n\r\n")
		rw.Flush()
		c.SetReadDeadline(time.Now().Add(3 * time.Second))
		var p [1]byte
		c.Read(p[:])
	}))
	defer b.Close()
	defer f.Close()
	if e := g.OpenVerified(context.Background(), Pin{0, tid}, sha1, verify); e != nil {
		t.Fatal(e)
	}
	c, e := net.DialTimeout("tcp", strings.TrimPrefix(f.URL, "http://"), time.Second)
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(4 * time.Second))
	fmt.Fprintf(c, "GET /api/ws HTTP/1.1\r\nHost: %s\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nOrigin: https://%s\r\nCookie: session_token=synthetic\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nX-Original-Host: wrong.example\r\n\r\n", host, host)
	br := bufio.NewReader(c)
	line, e := br.ReadString('\n')
	if e != nil || !strings.Contains(line, "101") {
		t.Fatal(line, e)
	}
	if !<-ch {
		t.Fatal("canonical headers not preserved")
	}
	for {
		l, e := br.ReadString('\n')
		if e != nil {
			t.Fatal(e)
		}
		if l == "\r\n" {
			break
		}
	}
	p, e := g.Fence(tid2, sha1)
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if e := g.Drain(ctx, p); e != nil {
		t.Fatal("notification socket blocked drain", e)
	}
	if _, e := br.ReadByte(); e == nil {
		t.Fatal("socket still open")
	}
}
