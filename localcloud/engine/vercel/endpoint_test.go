package vercel

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"
)

func TestValidateBackendURLRejectsReservedAddressesAndAmbiguousHosts(t *testing.T) {
	for _, endpoint := range []string{
		"https://192.0.0.9", "https://192.0.2.1", "https://192.88.99.1",
		"https://198.51.100.1", "https://203.0.113.1", "https://240.0.0.1",
		"https://[::ffff:192.0.2.1]", "https://[64:ff9b::7f00:1]",
		"https://[2001::1]", "https://[2001:2::1]", "https://[2001:db8::1]",
		"https://[2002:7f00:1::1]", "https://[3fff::1]", "https://[fec0::1]",
		"https://[2001:4860::1%25eth0]", "https://api.home.arpa",
		"https://api.example.com?", "https://api.example.com#",
		"https://api.example.com:", "https://api.example.com..",
		"https://-api.example.com", "https://api_.example.com",
		"https://127.1", "https://0177.0.0.1", "https://api.example.com/%00",
	} {
		t.Run(endpoint, func(t *testing.T) {
			if err := ValidateBackendURL(endpoint); err == nil {
				t.Fatalf("accepted reserved or ambiguous public endpoint %q", endpoint)
			}
		})
	}
}

func TestValidateBackendURLPreservesPublicBasePaths(t *testing.T) {
	for _, endpoint := range []string{
		"https://api.example.com", "https://api.example.com:8443/v1/api/",
		"https://api.example.com./v1", "https://8.8.8.8/api",
		"https://[2606:4700:4700::1111]/v1", "https://[2001:4860:4860::8888]",
	} {
		t.Run(endpoint, func(t *testing.T) {
			if err := ValidateBackendURL(endpoint); err != nil {
				t.Fatalf("rejected public endpoint %q: %v", endpoint, err)
			}
		})
	}
}

func TestResolvePublicBackendURLReturnsVettedAddressSnapshot(t *testing.T) {
	answers := []net.IPAddr{{IP: net.ParseIP("8.8.8.8")}, {IP: net.ParseIP("2606:4700:4700::1111")}}
	u, addresses, err := ResolvePublicBackendURL(context.Background(), "https://api.example.com:8443/v1", func(ctx context.Context, hostname string) ([]net.IPAddr, error) {
		if hostname != "api.example.com" {
			t.Fatalf("wrong DNS hostname %q", hostname)
		}
		if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > 5*time.Second {
			t.Fatal("DNS resolution has no five-second deadline")
		}
		return answers, nil
	})
	if err != nil || u.String() != "https://api.example.com:8443/v1" || len(addresses) != 2 {
		t.Fatalf("resolution failed: %+v %+v %v", u, addresses, err)
	}
	for i := range answers[0].IP {
		answers[0].IP[i] = 0
	}
	if addresses[0].IP.String() != "8.8.8.8" {
		t.Fatal("resolver answer mutation changed the vetted address snapshot")
	}
}

func TestResolvePublicBackendURLPublicLiteralDoesNotResolveDNS(t *testing.T) {
	u, addresses, err := ResolvePublicBackendURL(context.Background(), "https://[2606:4700:4700::1111]/v1", func(context.Context, string) ([]net.IPAddr, error) {
		t.Fatal("IP literal triggered DNS resolution")
		return nil, errors.New("unexpected lookup")
	})
	if err != nil || u.Path != "/v1" || len(addresses) != 1 || addresses[0].IP.String() != "2606:4700:4700::1111" {
		t.Fatalf("IP literal resolution failed: %+v %+v %v", u, addresses, err)
	}
}

func TestResolvePublicBackendURLRejectsEmptyOrFailedDNS(t *testing.T) {
	for _, dnsErr := range []error{nil, errors.New("lookup failed with private diagnostic")} {
		_, addresses, err := ResolvePublicBackendURL(context.Background(), "https://api.example.com", func(context.Context, string) ([]net.IPAddr, error) {
			return nil, dnsErr
		})
		if err == nil || addresses != nil {
			t.Fatalf("empty/failed DNS accepted: %v %+v", err, addresses)
		}
	}
}
