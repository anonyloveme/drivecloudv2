package updater

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/netip"
	"time"
)

// A sole fixed GitHub raw metadata hostname (public repository only). No
// artifact download, token, browser cookie, redirects, arbitrary host/URL,
// environmental proxy or remote execution.
var specialNets = []netip.Prefix{
	netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("64:ff9b::/96"), netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("2001::/32"), netip.MustParsePrefix("2001:db8::/32"), netip.MustParsePrefix("2002::/16"),
}

func publicIP(ip net.IP) bool {
	a, ok := netip.AddrFromSlice(ip)
	if !ok {
		return false
	}
	a = a.Unmap()
	if !a.IsGlobalUnicast() || a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast() || a.IsMulticast() {
		return false
	}
	if a.Is6() && !netip.MustParsePrefix("2000::/3").Contains(a) {
		return false
	}
	for _, r := range specialNets {
		if r.Contains(a) {
			return false
		}
	}
	return true
}
func officialClient() *http.Client {
	dialer := &net.Dialer{Timeout: 8 * time.Second}
	transport := &http.Transport{
		Proxy: nil, DisableCompression: true, DisableKeepAlives: true,
		TLSHandshakeTimeout: 8 * time.Second, ResponseHeaderTimeout: 8 * time.Second, MaxResponseHeaderBytes: 32 << 10,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, e := net.SplitHostPort(addr)
			if e != nil || host != "raw.githubusercontent.com" || port != "443" {
				return nil, ErrNetwork
			}
			ips, e := net.DefaultResolver.LookupIPAddr(ctx, host)
			if e != nil || len(ips) == 0 {
				return nil, ErrNetwork
			}
			for _, ip := range ips {
				if ip.Zone != "" || !publicIP(ip.IP) {
					return nil, ErrNetwork
				}
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(ips[0].IP.String(), port))
		},
	}
	return &http.Client{Transport: transport, Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return ErrNetwork }}
}

type FetchFunc func(context.Context, Policy) ([]byte, error)

func FetchOfficial(ctx context.Context, p Policy) ([]byte, error) {
	if e := p.Validate(); e != nil {
		return nil, e
	}
	client := officialClient()
	defer client.CloseIdleConnections()
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, p.FeedURL(), nil)
	if e != nil {
		return nil, ErrNetwork
	}
	req.Header.Set("Accept", "application/json, text/plain")
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Set("Cache-Control", "no-cache")
	req.Header.Set("User-Agent", "DriveCloud-V2-Update-Check/1")
	resp, e := client.Do(req)
	if e != nil {
		return nil, ErrNetwork
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.ContentLength > MaxEnvelopeBytes || (resp.Header.Get("Content-Encoding") != "" && resp.Header.Get("Content-Encoding") != "identity") {
		return nil, ErrNetwork
	}
	b, e := io.ReadAll(io.LimitReader(resp.Body, MaxEnvelopeBytes+1))
	if e != nil || len(b) > MaxEnvelopeBytes {
		return nil, ErrNetwork
	}
	return b, nil
}
