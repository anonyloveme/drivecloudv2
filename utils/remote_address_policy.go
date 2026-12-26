package utils

import (
	"net"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"unicode"
)

// Same conservative special-purpose deny list as isolated worker policy. This
// direct HTTP transport is not itself a network namespace or firewall.
var remoteSpecial = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("127.0.0.0/8"),
	netip.MustParsePrefix("169.254.0.0/16"), netip.MustParsePrefix("172.16.0.0/12"), netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"), netip.MustParsePrefix("192.168.0.0/16"), netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("224.0.0.0/4"), netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("64:ff9b::/96"), netip.MustParsePrefix("64:ff9b:1::/48"), netip.MustParsePrefix("100::/64"), netip.MustParsePrefix("100:0:0:1::/64"),
	netip.MustParsePrefix("2001::/23"), netip.MustParsePrefix("2001:db8::/32"), netip.MustParsePrefix("2002::/16"), netip.MustParsePrefix("3fff::/20"), netip.MustParsePrefix("5f00::/16"),
	netip.MustParsePrefix("fc00::/7"), netip.MustParsePrefix("fe80::/10"), netip.MustParsePrefix("ff00::/8"),
}
var remoteGlobalV6 = netip.MustParsePrefix("2000::/3")

func unsafeRemoteAddress(ip net.IP) bool {
	a, ok := netip.AddrFromSlice(ip)
	if !ok {
		return true
	}
	a = a.Unmap()
	if !a.IsGlobalUnicast() || a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast() || a.IsMulticast() || a.IsUnspecified() || a.Is6() && !remoteGlobalV6.Contains(a) {
		return true
	}
	for _, prefix := range remoteSpecial {
		if prefix.Contains(a) {
			return true
		}
	}
	if value := os.Getenv("DRIVE_REMOTE_DENY_CIDRS"); value != "" {
		for _, entry := range strings.Split(value, ",") {
			prefix, e := netip.ParsePrefix(strings.TrimSpace(entry))
			if e != nil || prefix.Addr().Is4In6() {
				return true
			}
			if prefix.Contains(a) {
				return true
			}
		}
	}
	addrs, e := net.InterfaceAddrs()
	if e != nil {
		return true
	}
	for _, addr := range addrs {
		p, e := netip.ParsePrefix(addr.String())
		if e == nil && p.Addr().Unmap() == a {
			return true
		}
	}
	return false
}
func deniedRemoteHost(host string) bool {
	lower := strings.TrimSuffix(strings.ToLower(host), ".")
	if lower == "" || len(lower) > 253 || strings.Contains(lower, "%") {
		return true
	}
	if ip := net.ParseIP(lower); ip != nil {
		return unsafeRemoteAddress(ip)
	}
	if !strings.Contains(lower, ".") || strings.HasSuffix(lower, ".localhost") || strings.HasSuffix(lower, ".local") || strings.HasSuffix(lower, ".internal") {
		return true
	}
	for _, r := range lower {
		if unicode.IsControl(r) || unicode.IsSpace(r) || unicode.Is(unicode.Cf, r) {
			return true
		}
	}
	names := os.Getenv("DRIVE_REMOTE_DENY_HOSTS")
	if site, e := url.Parse(os.Getenv("SITE_URL")); e == nil && site.Hostname() != "" {
		if names != "" {
			names += ","
		}
		names += site.Hostname()
	}
	if names != "" {
		for _, name := range strings.Split(names, ",") {
			name = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(name)), ".")
			if name == "" {
				return true
			}
			if lower == name || strings.HasSuffix(lower, "."+name) {
				return true
			}
		}
	}
	return false
}
func ValidRemoteHTTPURL(raw string) bool {
	if raw == "" || len(raw) > 8192 {
		return false
	}
	u, e := url.Parse(raw)
	return e == nil && u != nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && u.Hostname() != "" && u.User == nil && u.Opaque == "" && u.Fragment == "" && !deniedRemoteHost(u.Hostname())
}
