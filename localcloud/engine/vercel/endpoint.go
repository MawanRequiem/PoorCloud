package vercel

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// ValidateBackendURL is the common public endpoint policy for configuration,
// provider preparation, and application health checks. It performs no I/O;
// ResolvePublicBackendURL additionally vets every resolved address.
func ValidateBackendURL(value string) error {
	u, err := url.Parse(value)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.Opaque != "" || u.User != nil || strings.ContainsAny(value, "?#\\") {
		return fmt.Errorf("backend URL must use public HTTPS without credentials, query, or fragment")
	}
	for _, char := range value {
		if char <= ' ' || char == '\x7f' || char == '\\' {
			return fmt.Errorf("backend URL must not contain whitespace, control characters, or backslashes")
		}
	}
	for _, char := range u.Path {
		if char < ' ' || char == '\x7f' || char == '\\' {
			return fmt.Errorf("backend URL must not contain control characters or backslashes")
		}
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if ip := net.ParseIP(host); ip != nil {
		if !publicBackendIP(ip) {
			return fmt.Errorf("select a public backend endpoint; local, private, or reserved addresses are not supported")
		}
	} else {
		if !publicBackendHostname(host) {
			return fmt.Errorf("backend endpoint requires a public hostname")
		}
		for _, suffix := range []string{"localhost", "local", "internal", "lan", "home", "home.arpa", "test", "invalid"} {
			if host == suffix || strings.HasSuffix(host, "."+suffix) {
				return fmt.Errorf("select a public backend endpoint; local or private hostnames are not supported")
			}
		}
	}
	if strings.HasSuffix(u.Host, ":") {
		return fmt.Errorf("invalid backend endpoint port")
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return fmt.Errorf("invalid backend endpoint port")
		}
	}
	return nil
}

func publicBackendHostname(host string) bool {
	if len(host) > 253 || !strings.Contains(host, ".") {
		return false
	}
	onlyNumbers := true
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, char := range label {
			if char >= 'a' && char <= 'z' || char == '-' {
				onlyNumbers = false
			} else if char < '0' || char > '9' {
				return false
			}
		}
	}
	// Reject shortened/octal IPv4 spellings that are not parsed as IP literals.
	return !onlyNumbers
}

var reservedBackendNetworks = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	// Special-purpose, documentation, and transition IPv6 ranges are not
	// application origins, even when net.IP describes them as global unicast.
	netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("3fff::/20"),
}

var globalBackendIPv6 = netip.MustParsePrefix("2000::/3")

func publicBackendIP(ip net.IP) bool {
	address, ok := netip.AddrFromSlice(ip)
	if !ok {
		return false
	}
	address = address.Unmap()
	if !address.IsGlobalUnicast() || address.IsPrivate() || address.IsLoopback() || address.IsLinkLocalUnicast() {
		return false
	}
	if address.Is6() && !globalBackendIPv6.Contains(address) {
		return false
	}
	for _, reserved := range reservedBackendNetworks {
		if reserved.Contains(address) {
			return false
		}
	}
	return true
}

// ResolvePublicBackendURL returns an immutable address snapshot after checking
// all answers. Callers making HTTP requests must dial these numeric addresses,
// preserving the original HTTPS server name and Host. lookup is the network I/O
// boundary; nil selects the system resolver. It is never selected by a WebView.
func ResolvePublicBackendURL(ctx context.Context, value string, lookup func(context.Context, string) ([]net.IPAddr, error)) (*url.URL, []net.IPAddr, error) {
	if err := ValidateBackendURL(value); err != nil {
		return nil, nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	u, _ := url.Parse(value)
	if ip := net.ParseIP(u.Hostname()); ip != nil {
		return u, []net.IPAddr{{IP: ip}}, nil
	}
	if lookup == nil {
		lookup = net.DefaultResolver.LookupIPAddr
	}
	resolveCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	addresses, err := lookup(resolveCtx, u.Hostname())
	if resolveCtx.Err() != nil {
		return nil, nil, fmt.Errorf("backend hostname resolution did not complete: %w", resolveCtx.Err())
	}
	if err != nil || len(addresses) == 0 {
		return nil, nil, fmt.Errorf("backend hostname could not be resolved to a public address; check the hostname and retry")
	}
	vetted := make([]net.IPAddr, 0, len(addresses))
	for _, address := range addresses {
		if address.Zone != "" || !publicBackendIP(address.IP) {
			return nil, nil, fmt.Errorf("backend hostname resolves to a local, private, or reserved address; select a public backend")
		}
		vetted = append(vetted, net.IPAddr{IP: append(net.IP(nil), address.IP...)})
	}
	return u, vetted, nil
}

func (c *VercelClient) validatePublicBackendURL(ctx context.Context, value string) error {
	_, _, err := ResolvePublicBackendURL(ctx, value, c.lookupIP)
	return err
}
