// Package gateway is the independent admission gate for repeatable V2 updates.
// It neither executes candidate artifacts nor grants access to update controls.
// Operator config is consumed once, never from a client URL/header/request.
package gateway

import (
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

var ErrGate = errors.New("gateway_precondition_failed")
var hostRE = regexp.MustCompile("^[a-z0-9]([a-z0-9-]*[a-z0-9])?([.][a-z0-9]([a-z0-9-]*[a-z0-9])?)+$")
var shaRE = regexp.MustCompile("^[a-f0-9]{64}$")
var txRE = regexp.MustCompile("^[a-f0-9]{32}$")

type Status struct {
	Open             bool
	Epoch            uint64
	Active, Realtime int
	ReleaseSHA       string
}
type Gate struct {
	mu                  sync.Mutex
	host                string
	proxy               *httputil.ReverseProxy
	maintenance, status http.Handler
	open                bool
	epoch, serial       uint64
	release             string
	active              int
	changed             chan struct{}
	realtime            map[uint64]context.CancelFunc
	txn                 string
}
type Pin struct {
	Epoch       uint64
	Transaction string
}

// New starts CLOSED every time, even after a crash. Only a trusted bootstrap
// that independently inspected exact current release/phase may open it.
// fixedUpstream is a loopback IPv4 literal (no DNS, proxy env or other URLs).
func New(host, fixedUpstream string, maintenance, progress http.Handler) (*Gate, error) {
	if len(host) > 253 || !hostRE.MatchString(host) || maintenance == nil || progress == nil {
		return nil, ErrGate
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) > 63 {
			return nil, ErrGate
		}
	}
	addr, err := netip.ParseAddrPort(fixedUpstream)
	if err != nil || addr.Addr() != netip.AddrFrom4([4]byte{127, 0, 0, 1}) || addr.Port() == 0 || addr.String() != fixedUpstream {
		return nil, ErrGate
	}
	g := &Gate{host: host, maintenance: maintenance, status: progress, changed: make(chan struct{}), realtime: map[uint64]context.CancelFunc{}}
	target := &url.URL{Scheme: "http", Host: fixedUpstream}
	tr := &http.Transport{Proxy: nil, DisableCompression: true, ForceAttemptHTTP2: false, MaxIdleConns: 32, MaxIdleConnsPerHost: 16, IdleConnTimeout: 60 * time.Second, ResponseHeaderTimeout: 60 * time.Second, MaxResponseHeaderBytes: 64 << 10, DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		if (network != "tcp" && network != "tcp4") || addr != fixedUpstream {
			return nil, ErrGate
		}
		var d = net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}
		return d.DialContext(ctx, "tcp4", fixedUpstream)
	}}
	g.proxy = &httputil.ReverseProxy{Transport: tr, FlushInterval: -1, ErrorLog: log.New(io.Discard, "", 0), Rewrite: func(pr *httputil.ProxyRequest) {
		pr.SetURL(target)
		pr.Out.URL.RawQuery = pr.In.URL.RawQuery
		pr.Out.Host = host
		for key := range pr.Out.Header {
			k := strings.ToLower(key)
			if k == "forwarded" || strings.HasPrefix(k, "x-forwarded-") || strings.HasPrefix(k, "cf-") || strings.HasPrefix(k, "x-original-") || k == "true-client-ip" || k == "x-real-ip" || k == "x-client-ip" || k == "x-cluster-client-ip" || k == "cdn-loop" || k == "proxy-authorization" || k == "x-http-method-override" {
				pr.Out.Header.Del(key)
			}
		}
		// Never trust client-supplied attribution headers, nor forward browser
		// credentials to any other site. Do not remove Origin/WS Upgrade.
		peer, _, err := net.SplitHostPort(pr.In.RemoteAddr)
		if err != nil || net.ParseIP(peer) == nil {
			peer = "127.0.0.1"
		}
		pr.Out.Header.Set("X-Forwarded-For", peer)
		pr.Out.Header.Set("X-Forwarded-Host", host)
		pr.Out.Header.Set("X-Forwarded-Proto", "https")
		pr.Out.Header.Set("X-Forwarded-Port", "443")
	}, ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, "Backend unavailable", 502)
	}}
	return g, nil
}
func (g *Gate) signal() { close(g.changed); g.changed = make(chan struct{}) }
func (g *Gate) Status() Status {
	g.mu.Lock()
	defer g.mu.Unlock()
	return Status{g.open, g.epoch, g.active, len(g.realtime), g.release}
}
func (g *Gate) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if (r.Host != g.host && r.Host != g.host+":443") || r.Method == http.MethodConnect || r.URL.IsAbs() || r.URL.Host != "" || r.URL.Opaque != "" {
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(421)
		return
	}
	if _, err := url.ParseQuery(r.URL.RawQuery); err != nil {
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(400)
		return
	}
	if r.URL.EscapedPath() == "/.well-known/drivecloud-update-status" {
		g.status.ServeHTTP(w, r)
		return
	}
	g.mu.Lock()
	if !g.open {
		g.mu.Unlock()
		g.maintenance.ServeHTTP(w, r)
		return
	}
	if g.serial == ^uint64(0) {
		g.mu.Unlock()
		http.Error(w, "Unavailable", 503)
		return
	}
	g.serial++
	key := g.serial
	g.active++
	var cancel context.CancelFunc
	// The known notification-only endpoint has no storage operation; cancel
	// only its long-lived connection on maintenance. Never cancel file requests.
	if r.Method == http.MethodGet && r.URL.EscapedPath() == "/api/ws" && strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		var ctx context.Context
		ctx, cancel = context.WithCancel(r.Context())
		r = r.WithContext(ctx)
		g.realtime[key] = cancel
	}
	g.mu.Unlock()
	defer func() {
		if cancel != nil {
			cancel()
		}
		g.mu.Lock()
		g.active--
		delete(g.realtime, key)
		g.signal()
		g.mu.Unlock()
	}()
	g.proxy.ServeHTTP(w, r)
}

// Fence checks the exact old allocation binding, then closes NEW requests.
// A private controller holds the interprocess lock; no public control route.
func (g *Gate) Fence(tx, expected string) (Pin, error) {
	if !txRE.MatchString(tx) || !shaRE.MatchString(expected) {
		return Pin{}, ErrGate
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.open {
		if g.txn == tx && g.release == expected {
			return Pin{g.epoch, tx}, nil
		}
		return Pin{}, ErrGate
	}
	if g.epoch == ^uint64(0) || g.release != expected {
		return Pin{}, ErrGate
	}
	g.open = false
	g.epoch++
	g.txn = tx
	for _, stop := range g.realtime {
		stop()
	}
	g.signal()
	return Pin{g.epoch, tx}, nil
}
func (g *Gate) Drain(ctx context.Context, p Pin) error {
	for {
		g.mu.Lock()
		if g.open || p.Transaction != g.txn || p.Epoch != g.epoch || !txRE.MatchString(p.Transaction) {
			g.mu.Unlock()
			return ErrGate
		}
		if g.active == 0 {
			g.mu.Unlock()
			return nil
		}
		ch := g.changed
		g.mu.Unlock()
		select {
		case <-ch:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// OpenVerified is an in-process capability; verify must freshly read immutable
// root journal plus exact app/worker/service identity, not accept a passed
// browser-supplied boolean. If the epoch changes during proof, the open fails.
func (g *Gate) OpenVerified(ctx context.Context, p Pin, sha string, verify func(context.Context, string) error) error {
	if !shaRE.MatchString(sha) || !txRE.MatchString(p.Transaction) || verify == nil {
		return ErrGate
	}
	g.mu.Lock()
	valid := func() bool {
		return !g.open && g.active == 0 && p.Epoch == g.epoch && (g.txn == p.Transaction || (g.epoch == 0 && g.txn == ""))
	}
	if !valid() {
		g.mu.Unlock()
		return ErrGate
	}
	g.mu.Unlock()
	if err := verify(ctx, sha); err != nil || ctx.Err() != nil {
		return ErrGate
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if !valid() || g.epoch == ^uint64(0) {
		return ErrGate
	}
	g.release = sha
	g.txn = p.Transaction
	g.epoch++
	g.open = true
	g.signal()
	return nil
}
