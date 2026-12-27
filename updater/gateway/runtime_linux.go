//go:build linux

package gateway

import (
	"context"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

const GatewayConfig = "/etc/drivecloud-updater/gateway.json"
const PublicGrant = "/run/drivecloud-updater/readable/gate-grant.json"
const PublicProgress = "/run/drivecloud-updater/readable/progress.json"

type GatewayConfigFile struct {
	Protocol                int
	Host, Ingress, Upstream string
}

func maintenancePage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store, max-age=0")
	w.Header().Set("Retry-After", "15")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
	w.WriteHeader(503)
	if r.Method != "HEAD" {
		_, _ = w.Write([]byte("<!doctype html><html lang=vi><meta charset=utf-8><title>DriveCloud · Cập nhật</title><main><h1>DriveCloud đang cập nhật</h1><p>Vui lòng quay lại sau ít phút. Bạn không cần tải lại tệp.</p><p lang=en>DriveCloud is updating. Please try again shortly.</p></main></html>"))
	}
}

// Only descriptors supplied by two fixed socket units are accepted. On every
// restart admission defaults to closed; old on-disk grants cannot open a new
// process because each process has a distinct random boot challenge.
func RunActivated(ctx context.Context) error {
	if os.Geteuid() == 0 || os.Getenv("LISTEN_PID") != strconv.Itoa(os.Getpid()) || os.Getenv("LISTEN_FDS") != "2" {
		return ErrGate
	}
	var cfg GatewayConfigFile
	if secureSmallJSON(GatewayConfig, &cfg) != nil || cfg.Protocol != 1 {
		return ErrGate
	}
	names := strings.Split(os.Getenv("LISTEN_FDNAMES"), ":")
	if len(names) != 2 {
		return ErrGate
	}
	var tcp net.Listener
	var ux *net.UnixListener
	for i, n := range names {
		f := os.NewFile(uintptr(3+i), n)
		if f == nil {
			return ErrGate
		}
		l, e := net.FileListener(f)
		f.Close()
		if e != nil {
			return ErrGate
		}
		switch n {
		case "dc-gate-http":
			a, ok := l.Addr().(*net.TCPAddr)
			if tcp != nil || !ok || !a.IP.Equal(net.IPv4(127, 0, 0, 1)) || a.String() != cfg.Ingress || a.Port < 1024 || cfg.Ingress == cfg.Upstream {
				l.Close()
				return ErrGate
			}
			tcp = l
		case "dc-gate-control":
			v, ok := l.(*net.UnixListener)
			if !ok || ux != nil || l.Addr().String() != "/run/drivecloud-updater/gate-control.sock" {
				l.Close()
				return ErrGate
			}
			v.SetUnlinkOnClose(false)
			ux = v
		default:
			l.Close()
			return ErrGate
		}
	}
	if tcp == nil || ux == nil {
		return ErrGate
	}
	defer tcp.Close()
	defer ux.Close()
	g, e := New(cfg.Host, cfg.Upstream, http.HandlerFunc(maintenancePage), PublicPhase(PublicProgress))
	if e != nil {
		return e
	}
	c, e := NewController(g, cfg.Host, cfg.Upstream, PublicGrant)
	if e != nil {
		return e
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	httpd := &http.Server{Handler: g, ReadHeaderTimeout: 8 * time.Second, IdleTimeout: 70 * time.Second, MaxHeaderBytes: 64 << 10}
	echan := make(chan error, 1)
	go func() { echan <- httpd.Serve(tcp); cancel() }()
	defer httpd.Close()
	go func() { <-ctx.Done(); ux.Close() }()
	slots := make(chan struct{}, 8)
	for {
		u, e := ux.AcceptUnix()
		if e != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return ErrGate
		}
		select {
		case slots <- struct{}{}:
			go func() { defer func() { <-slots }(); c.ServeOne(ctx, u) }()
		default:
			u.Close()
		}
	}
}
