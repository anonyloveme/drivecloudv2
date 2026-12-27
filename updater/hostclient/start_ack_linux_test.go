//go:build linux

package hostclient

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type startTimeout struct{}

func (startTimeout) Error() string   { return "synthetic response deadline" }
func (startTimeout) Timeout() bool   { return true }
func (startTimeout) Temporary() bool { return true }

func TestStartAckClassificationOnlySingleCompleteNoResponseTimeout(t *testing.T) {
	cid := strings.Repeat("c", 64)
	for _, name := range []string{"ack", "timeout", "prewrite", "partialwrite", "duplicate", "partialresponse", "explicit_denial", "eof", "parent_cancel", "wrong_cid", "generic"} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			calls := 0
			d := &Docker{client: &http.Client{Transport: echo(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.Method != "POST" || r.URL.Path != "/v1.41/containers/"+cid+"/start" || r.URL.Host != "docker" || r.Body != nil {
					t.Fatal("changed the exact one-shot route")
				}
				trace := httptrace.ContextClientTrace(r.Context())
				if name == "generic" {
					if trace != nil {
						t.Fatal("generic operation gained start trace")
					}
					return nil, startTimeout{}
				}
				if trace == nil {
					t.Fatal("missing per-start write proof")
				}
				if name != "prewrite" {
					var e error
					if name == "partialwrite" {
						e = io.ErrShortWrite
					}
					trace.WroteRequest(httptrace.WroteRequestInfo{Err: e})
				}
				if name == "duplicate" {
					trace.WroteRequest(httptrace.WroteRequestInfo{})
				}
				if name == "partialresponse" {
					trace.GotFirstResponseByte()
				}
				if name == "parent_cancel" {
					cancel()
				}
				if name == "ack" || name == "explicit_denial" {
					code := 204
					if name == "explicit_denial" {
						code = 500
					}
					return &http.Response{StatusCode: code, Header: make(http.Header), Body: http.NoBody, ContentLength: 0, Request: r}, nil
				}
				if name == "eof" {
					return nil, io.ErrUnexpectedEOF
				}
				return nil, startTimeout{}
			})}}
			var e error
			switch name {
			case "generic":
				_, e = d.req(ctx, "POST", "/v1.41/containers/"+cid+"/start", 204, 0, nil)
			case "wrong_cid":
				e = d.startOnce(ctx, "foreign")
			default:
				e = d.startOnce(ctx, cid)
			}
			switch name {
			case "ack":
				if e != nil || !startMayObserve(ctx, e) {
					t.Fatalf("valid ack rejected: %v", e)
				}
			case "timeout":
				if e != errStartAckUnknown || !startMayObserve(ctx, e) {
					t.Fatalf("complete timeout not recoverable: %v", e)
				}
				cancel()
				if startMayObserve(ctx, e) {
					t.Fatal("expired parent allowed observation")
				}
			default:
				if e != ErrRuntime || startMayObserve(ctx, e) {
					t.Fatalf("unsafe failure accepted: %v", e)
				}
			}
			expected := 1
			if name == "wrong_cid" {
				expected = 0
			}
			if calls != expected {
				t.Fatalf("dispatch count = %d", calls)
			}
		})
	}
}

func TestStartActualLostAckNeverResendsAndRequiresIndependentProof(t *testing.T) {
	// A local synthetic HTTP server accepts exactly one start and publishes
	// a running fixture, but withholds headers beyond the wire deadline.
	// Reads go through the existing synthetic proc/inspect fixture.
	f := fixture(t)
	ready := f.c.State
	f.c.State = dcState{Status: "created"}
	cid := f.p.CID
	var reads, posts atomic.Int32
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/v1.41/containers/"+cid+"/start" {
			t.Errorf("unexpected mutation %s %s", r.Method, r.URL.Path)
			http.Error(w, "denied", 403)
			return
		}
		posts.Add(1)
		f.mu.Lock()
		f.c.State = ready
		f.mu.Unlock()
		<-release
		w.WriteHeader(204)
	}))
	defer server.Close()
	defer close(release)
	transport := &http.Transport{DisableKeepAlives: true, ResponseHeaderTimeout: 200 * time.Millisecond}
	defer transport.CloseIdleConnections()
	oldTransport := f.d.client.Transport
	f.d.client = &http.Client{Transport: echo(func(r *http.Request) (*http.Response, error) {
		if r.Method == "GET" {
			reads.Add(1)
			return oldTransport.RoundTrip(r)
		}
		r = r.Clone(r.Context())
		r.URL.Host = strings.TrimPrefix(server.URL, "http://")
		return transport.RoundTrip(r)
	}), Timeout: 800 * time.Millisecond}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	e := f.d.startOnce(ctx, cid)
	if !errors.Is(e, errStartAckUnknown) || !startMayObserve(ctx, e) || posts.Load() != 1 || reads.Load() != 0 {
		t.Fatalf("unexpected uncertain request: %v, posts=%d, reads=%d", e, posts.Load(), reads.Load())
	}
	// The uncertain wire result is not proof. Actual Observe rejects a
	// changed executable digest, then positively verifies the exact same
	// immutable runtime with both Docker observations and process evidence.
	wrong := f.p
	wrong.ArtifactSHA = strings.Repeat("1", 64)
	if _, e := f.d.Observe(ctx, wrong); e == nil || posts.Load() != 1 {
		t.Fatal("changed executable accepted or start repeated")
	}
	observed, e := f.d.Observe(ctx, f.p)
	if e != nil || observed.CID != cid || observed.ArtifactSHA != f.p.ArtifactSHA ||
		observed.SpecSHA != f.p.SpecSHA || !strings.Contains(observed.Process, "/5623/") ||
		posts.Load() != 1 || reads.Load() < 3 {
		t.Fatalf("same exact runtime not proven: %v", e)
	}
}
