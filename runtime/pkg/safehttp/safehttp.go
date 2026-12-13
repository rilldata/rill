// Package safehttp provides HTTP clients for requests to URLs taken from project files.
// Hosted services must never be steered into internal networks through such URLs (server-side request forgery),
// and credentials attached to a request must never follow a redirect to another host.
package safehttp

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/rilldata/rill/runtime/pkg/urlutils"
)

// errPrivateAddress is wrapped by the errors of dials that NewDialer refuses.
var errPrivateAddress = errors.New("private network addresses are not allowed in hosted deployments")

// NewHTTPClient returns an HTTP client that follows redirects only within the same origin.
// Unless allowPrivate is set, it refuses private network addresses.
func NewHTTPClient(allowPrivate bool, timeout time.Duration) *http.Client {
	return &http.Client{
		Transport:     NewTransport(allowPrivate, timeout),
		Timeout:       timeout,
		CheckRedirect: CheckSameOriginRedirect,
	}
}

// NewTransport returns an HTTP transport for talking to servers configured by project files.
// Unless allowPrivate is set, it refuses to dial addresses on loopback, private or link-local networks,
// which protects hosted services from being pointed at internal services through a connector URL.
// For the same reason, it only uses a proxy from the environment when allowPrivate is set:
// the dialer would check the proxy's address instead of the destination's, and the proxy could reach internal services on its behalf.
func NewTransport(allowPrivate bool, connectTimeout time.Duration) *http.Transport {
	t := &http.Transport{
		DialContext:         NewDialer(allowPrivate, connectTimeout),
		TLSHandshakeTimeout: connectTimeout,
		MaxIdleConnsPerHost: 8,
		IdleConnTimeout:     90 * time.Second,
		ForceAttemptHTTP2:   true,
	}
	if allowPrivate {
		t.Proxy = http.ProxyFromEnvironment
	}
	return t
}

// NewDialer returns a dial function for connecting to servers configured by project files, such as SMTP servers.
// Unless allowPrivate is set, it refuses to dial addresses on loopback, private or link-local networks.
func NewDialer(allowPrivate bool, timeout time.Duration) func(ctx context.Context, network, addr string) (net.Conn, error) {
	dialer := &net.Dialer{Timeout: timeout}
	if allowPrivate {
		return dialer.DialContext
	}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		return safeDial(ctx, dialer, network, addr)
	}
}

// CheckSameOriginRedirect is an http.Client redirect policy that follows at most 5 redirects, all within the origin of the original request.
// Every client that carries credentials on each hop must use it, so a redirect to another host never receives them.
func CheckSameOriginRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 5 {
		return errors.New("stopped after 5 redirects")
	}
	if !sameOrigin(req.URL, via[0].URL) {
		return fmt.Errorf("refusing to follow redirect to a different origin: %s", urlutils.RedactURL(req.URL.String()))
	}
	return nil
}

// IsPrivateHost returns true for hostnames that are obviously local, without resolving them.
// Names that resolve to private addresses are caught later by the transport's dialer.
func IsPrivateHost(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return isPrivateIP(ip)
	}
	return false
}

// safeDial resolves addr and dials only its public IP addresses.
func safeDial(ctx context.Context, dialer *net.Dialer, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	var lastErr error
	for _, ip := range ips {
		if isPrivateIP(ip.IP) {
			lastErr = fmt.Errorf("host %q resolves to a private address: %w", host, errPrivateAddress)
			continue
		}
		conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.IP.String(), port))
		if err == nil {
			return conn, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("host %q did not resolve to any address", host)
	}
	return nil, lastErr
}

// isPrivateIP returns true for addresses that must not be reached from hosted services.
func isPrivateIP(ip net.IP) bool {
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return true
	}
	addr = addr.Unmap()
	// Addresses that embed an IPv4 address reach it through a translator, so check the embedded address.
	if addr.Is6() && (nat64Prefix.Contains(addr) || sixToFourPrefix.Contains(addr)) {
		b := addr.As16()
		var v4 [4]byte
		if nat64Prefix.Contains(addr) {
			copy(v4[:], b[12:16])
		} else {
			copy(v4[:], b[2:6])
		}
		addr = netip.AddrFrom4(v4)
	}
	if ok, denied := overridden(addr); ok {
		return denied
	}
	if addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() ||
		addr.IsInterfaceLocalMulticast() || addr.IsMulticast() || addr.IsUnspecified() {
		return true
	}
	for _, p := range nonPublicPrefixes {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

// nonPublicPrefixes are address ranges that are not reachable on the public internet, beyond the ones netip.Addr classifies.
// Some of them are used for internal networks, such as carrier-grade NAT space for Kubernetes pods.
var nonPublicPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),     // "This network"; Linux connects to the local host
	netip.MustParsePrefix("100.64.0.0/10"), // Carrier-grade NAT
	netip.MustParsePrefix("192.0.0.0/24"),  // IETF protocol assignments
	netip.MustParsePrefix("198.18.0.0/15"), // Benchmarking
	netip.MustParsePrefix("240.0.0.0/4"),   // Reserved, including the broadcast address
	netip.MustParsePrefix("::/96"),         // IPv4-compatible IPv6 addresses
	netip.MustParsePrefix("fec0::/10"),     // Site-local
	netip.MustParsePrefix("2001::/32"),     // Teredo, which embeds an obfuscated IPv4 address
}

var (
	nat64Prefix     = netip.MustParsePrefix("64:ff9b::/96")
	sixToFourPrefix = netip.MustParsePrefix("2002::/16")
)

// prefixOverrides are the address ranges set by SetDeniedPrefixes and SetAllowedPrefixes.
var prefixOverrides struct {
	mu      sync.RWMutex
	denied  []netip.Prefix
	allowed []netip.Prefix
}

// SetDeniedPrefixes sets address ranges, in CIDR notation, that clients from this package treat as private.
// Hosted deployments use it for internal ranges that look public, such as a Kubernetes service range in Google's address space.
func SetDeniedPrefixes(cidrs []string) error {
	prefixes, err := parsePrefixes(cidrs)
	if err != nil {
		return err
	}
	prefixOverrides.mu.Lock()
	defer prefixOverrides.mu.Unlock()
	prefixOverrides.denied = prefixes
	return nil
}

// SetAllowedPrefixes sets private address ranges, in CIDR notation, that clients from this package may reach anyway.
// Self-hosted deployments use it for internal services that projects need, such as an object store in the same cluster.
// Denied prefixes take precedence.
func SetAllowedPrefixes(cidrs []string) error {
	prefixes, err := parsePrefixes(cidrs)
	if err != nil {
		return err
	}
	prefixOverrides.mu.Lock()
	defer prefixOverrides.mu.Unlock()
	prefixOverrides.allowed = prefixes
	return nil
}

// overridden returns whether addr is in a denied or allowed prefix (see SetDeniedPrefixes and SetAllowedPrefixes), and whether it is denied.
func overridden(addr netip.Addr) (ok, denied bool) {
	prefixOverrides.mu.RLock()
	defer prefixOverrides.mu.RUnlock()
	for _, p := range prefixOverrides.denied {
		if p.Contains(addr) {
			return true, true
		}
	}
	for _, p := range prefixOverrides.allowed {
		if p.Contains(addr) {
			return true, false
		}
	}
	return false, false
}

func parsePrefixes(cidrs []string) ([]netip.Prefix, error) {
	var prefixes []netip.Prefix
	for _, cidr := range cidrs {
		p, err := netip.ParsePrefix(strings.TrimSpace(cidr))
		if err != nil {
			return nil, fmt.Errorf("invalid CIDR %q: %w", cidr, err)
		}
		prefixes = append(prefixes, p.Masked())
	}
	return prefixes, nil
}

// sameOrigin returns true if both URLs share scheme, host and port.
func sameOrigin(a, b *url.URL) bool {
	return strings.EqualFold(a.Scheme, b.Scheme) && strings.EqualFold(a.Host, b.Host)
}
