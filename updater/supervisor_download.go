package updater

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// This is a separate, root supervisor's fixed release asset fetcher, not a
// general remote URL import. It is only exercised with an offline transport in
// Windows QA. Public GitHub Releases may redirect once to their asset CDN.
func releaseAssetURL(p Policy, v Verified) (string, error) {
	if p.Validate() != nil || !v.verified || v.policyID != p.ID() || v.manifest.Sequence <= p.InstalledSequence || !v.Compatible(p) {
		return "", ErrArtifact
	}
	return "https://github.com/" + p.Repository + "/releases/download/" + v.manifest.ReleaseID + "/" + v.artifact.Name, nil
}
func allowAssetRedirect(req *http.Request, via []*http.Request) error {
	if req == nil || req.URL == nil || len(via) != 1 || via[0].URL == nil || via[0].URL.Scheme != "https" || via[0].URL.Host != "github.com" ||
		req.URL.Scheme != "https" || req.URL.Host != "release-assets.githubusercontent.com" || req.URL.User != nil || req.URL.Fragment != "" || req.URL.Opaque != "" ||
		!strings.HasPrefix(req.URL.Path, "/github-production-release-asset-") || len(req.URL.String()) > 8192 || req.Method != http.MethodGet {
		return ErrNetwork
	}
	// Signed CDN query string is only passed through to the exact TLS CDN host;
	// never retained, logged, shown, accepted from IPC or followed to another host.
	req.Header.Del("Authorization")
	req.Header.Del("Cookie")
	req.Header.Del("Referer")
	return nil
}
func releaseAssetClient() *http.Client {
	dialer := &net.Dialer{Timeout: 8 * time.Second}
	t := &http.Transport{Proxy: nil, DisableCompression: true, DisableKeepAlives: true,
		TLSHandshakeTimeout: 8 * time.Second, ResponseHeaderTimeout: 10 * time.Second, MaxResponseHeaderBytes: 32 << 10,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, e := net.SplitHostPort(addr)
			if e != nil || port != "443" || (host != "github.com" && host != "release-assets.githubusercontent.com") {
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
		}}
	return &http.Client{Transport: t, Timeout: 5 * time.Minute, CheckRedirect: allowAssetRedirect}
}

type assetFetch func(context.Context, Policy, Verified, io.Writer) error

func fetchSignedAsset(ctx context.Context, p Policy, v Verified, out io.Writer) error {
	c := releaseAssetClient()
	defer c.CloseIdleConnections()
	return fetchAssetWithClient(ctx, c, p, v, out)
}
func fetchAssetWithClient(ctx context.Context, c *http.Client, p Policy, v Verified, out io.Writer) error {
	raw, e := releaseAssetURL(p, v)
	if e != nil || out == nil || c == nil {
		return ErrArtifact
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if e != nil {
		return ErrNetwork
	}
	req.Header.Set("Accept", "application/octet-stream")
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Set("User-Agent", "DriveCloud-V2-Supervisor/1")
	response, e := c.Do(req)
	if e != nil {
		return ErrNetwork
	}
	defer response.Body.Close()
	if response.Request == nil || response.Request.URL == nil || !assetResponseURL(response.Request.URL, raw) ||
		response.StatusCode != http.StatusOK || (response.ContentLength != -1 && response.ContentLength != v.artifact.Bytes) ||
		(response.Header.Get("Content-Encoding") != "" && response.Header.Get("Content-Encoding") != "identity") {
		return ErrNetwork
	}
	n, e := io.Copy(out, io.LimitReader(response.Body, v.artifact.Bytes+1))
	if e != nil || n != v.artifact.Bytes {
		return ErrArtifact
	}
	return nil
}
func assetResponseURL(u *url.URL, raw string) bool {
	if u.String() == raw {
		return true
	}
	// Same exact terminal host/path guards as the one allowed redirect.
	return u.Scheme == "https" && u.Host == "release-assets.githubusercontent.com" && u.User == nil && u.Fragment == "" && u.Opaque == "" && strings.HasPrefix(u.Path, "/github-production-release-asset-") && len(u.String()) <= 8192
}
