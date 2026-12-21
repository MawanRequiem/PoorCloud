package projects

import (
	"context"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func publicProbeFixture(t *testing.T, handler http.Handler) (*httptest.Server, publicBackendProbeIO) {
	t.Helper()
	server := httptest.NewTLSServer(handler)
	t.Cleanup(server.Close)
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	return server, publicBackendProbeIO{
		lookupIP: func(context.Context, string) ([]net.IPAddr, error) {
			return []net.IPAddr{{IP: net.ParseIP("93.184.216.34")}}, nil
		},
		dialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			if address != "93.184.216.34:443" {
				t.Errorf("dial was not pinned to the vetted address: %s", address)
			}
			return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
		},
		rootCAs: roots,
	}
}

func TestPublicBackendProbePinsDNSAndPreservesTLSHostWithoutCredentials(t *testing.T) {
	var requests atomic.Int32
	_, network := publicProbeFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Host != "api.example.com" || r.TLS.ServerName != "api.example.com" {
			t.Errorf("original hostname was not retained: Host=%q SNI=%q", r.Host, r.TLS.ServerName)
		}
		if r.URL.RequestURI() != "/api/health" || r.Method != http.MethodGet {
			t.Errorf("unexpected configured health request: %s %s", r.Method, r.URL.RequestURI())
		}
		for _, name := range []string{"Authorization", "Proxy-Authorization", "Cookie"} {
			if r.Header.Get(name) != "" {
				t.Errorf("health endpoint received credentials through %s", name)
			}
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Setenv("VERCEL_TOKEN", "provider-secret-never-for-health")
	t.Setenv("CLOUDFLARE_API_TOKEN", "another-provider-secret")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	var lookups atomic.Int32
	network.lookupIP = func(ctx context.Context, host string) ([]net.IPAddr, error) {
		if host != "api.example.com" {
			t.Errorf("unexpected DNS hostname: %q", host)
		}
		if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > 5*time.Second {
			t.Error("DNS lookup lacks its bounded deadline")
		}
		if lookups.Add(1) == 1 {
			return []net.IPAddr{{IP: net.ParseIP("93.184.216.34")}}, nil
		}
		return []net.IPAddr{{IP: net.ParseIP("127.0.0.1")}}, nil
	}
	result, err := probePublicBackend(context.Background(), "https://api.example.com/v2", HealthConfig{Path: "/api/health", ExpectedStatus: 204}, network)
	if err != nil || result.Status != "healthy" || result.URL != "https://api.example.com/v2" || result.HTTPStatus != 204 {
		t.Fatalf("public probe result: %+v, %v", result, err)
	}
	if lookups.Load() != 1 || requests.Load() != 1 {
		t.Fatalf("DNS was resolved again or request was repeated: lookups=%d requests=%d", lookups.Load(), requests.Load())
	}
}

func TestPublicBackendProbeRejectsMixedPrivateOrReservedDNSBeforeDial(t *testing.T) {
	for _, address := range []net.IPAddr{
		{IP: net.ParseIP("127.0.0.1")}, {IP: net.ParseIP("10.1.2.3")},
		{IP: net.ParseIP("192.0.2.3")}, {IP: net.ParseIP("2001:db8::1")},
		{IP: net.ParseIP("::ffff:192.168.1.1")}, {IP: net.ParseIP("64:ff9b::7f00:1")},
		{IP: net.ParseIP("2606:4700:4700::1111"), Zone: "eth0"}, {},
	} {
		t.Run(address.String(), func(t *testing.T) {
			dials := 0
			result, err := probePublicBackend(context.Background(), "https://api.example.com/api", DefaultHealthConfig(), publicBackendProbeIO{
				lookupIP: func(context.Context, string) ([]net.IPAddr, error) {
					return []net.IPAddr{{IP: net.ParseIP("93.184.216.34")}, address}, nil
				},
				dialContext: func(context.Context, string, string) (net.Conn, error) {
					dials++
					return nil, errors.New("unexpected dial")
				},
			})
			if err == nil || result.Status == "healthy" || result.URL != "" || dials != 0 {
				t.Fatalf("unvetted DNS answer reached a dial: %+v, %v, dials=%d", result, err, dials)
			}
		})
	}
}

func TestPublicBackendProbeRejectsRedirectWithoutContactingDestination(t *testing.T) {
	var destinationRequests atomic.Int32
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		destinationRequests.Add(1)
	}))
	defer destination.Close()
	_, network := publicProbeFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, destination.URL+"/private", http.StatusFound)
	}))
	result, err := probePublicBackend(context.Background(), "https://api.example.com", DefaultHealthConfig(), network)
	if err == nil || result.HTTPStatus != 302 || result.Status == "healthy" || destinationRequests.Load() != 0 {
		t.Fatalf("redirect accepted/followed: %+v, %v, destination requests=%d", result, err, destinationRequests.Load())
	}
}

func TestPublicBackendProbeUsesTLSCertificateVerification(t *testing.T) {
	var requests atomic.Int32
	_, network := publicProbeFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
	}))
	for _, endpoint := range []string{"https://wrong.example.org", "https://api.example.com"} {
		t.Run(endpoint, func(t *testing.T) {
			if endpoint == "https://api.example.com" {
				network.rootCAs = x509.NewCertPool()
			}
			if _, err := probePublicBackend(context.Background(), endpoint, DefaultHealthConfig(), network); err == nil {
				t.Fatal("probe bypassed hostname or certificate trust verification")
			}
		})
	}
	if requests.Load() != 0 {
		t.Fatalf("untrusted TLS endpoint received %d HTTP requests", requests.Load())
	}
}

func TestPublicBackendProbeRejectsHealthPathEscapesBeforeNetwork(t *testing.T) {
	for _, path := range []string{"https://private.example.com/health", "//private.example.com/health", "/health?token=secret", "/health#fragment", "/a/../health", "/a/%2e%2e/health", "/api%2fhealth", "/api\\health", "/health%00", "/health%0d%0a"} {
		t.Run(path, func(t *testing.T) {
			lookups := 0
			_, err := probePublicBackend(context.Background(), "https://api.example.com", HealthConfig{Path: path}, publicBackendProbeIO{
				lookupIP: func(context.Context, string) ([]net.IPAddr, error) {
					lookups++
					return nil, errors.New("unexpected lookup")
				},
			})
			if err == nil || lookups != 0 {
				t.Fatalf("health path was accepted or resolved: err=%v lookups=%d", err, lookups)
			}
		})
	}
}

func TestPublicBackendProbeBoundsBodyAndRequiresConfiguredStatus(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"large body", 200, strings.Repeat("x", 64*1024+1)},
		{"wrong status", 201, "created"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, network := publicProbeFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			result, err := probePublicBackend(context.Background(), "https://api.example.com", DefaultHealthConfig(), network)
			if err == nil || result.Status == "healthy" || result.URL != "" || result.HTTPStatus != tc.status {
				t.Fatalf("invalid health response accepted: %+v, %v", result, err)
			}
		})
	}
}

func TestPublicBackendProbeHonorsRequestTimeoutAndParentCancellation(t *testing.T) {
	_, network := publicProbeFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	started := time.Now()
	if _, err := probePublicBackend(context.Background(), "https://api.example.com", DefaultHealthConfig(), network); err == nil {
		t.Fatal("unresponsive endpoint became healthy")
	}
	if elapsed := time.Since(started); elapsed < 2*time.Second || elapsed > 5*time.Second {
		t.Fatalf("three-second request deadline was not applied: %v", elapsed)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	started = time.Now()
	if _, err := probePublicBackend(ctx, "https://api.example.com", DefaultHealthConfig(), network); !errors.Is(err, context.Canceled) {
		t.Fatalf("parent cancellation was not retained: %v", err)
	}
	if time.Since(started) > time.Second {
		t.Fatal("already canceled probe performed a blocking request")
	}
}

func TestPublicBackendProbeCancelsDNS(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancel()
	dials := 0
	_, err := probePublicBackend(ctx, "https://api.example.com", DefaultHealthConfig(), publicBackendProbeIO{
		lookupIP: func(ctx context.Context, _ string) ([]net.IPAddr, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		},
		dialContext: func(context.Context, string, string) (net.Conn, error) {
			dials++
			return nil, errors.New("unexpected dial")
		},
	})
	if !errors.Is(err, context.DeadlineExceeded) || dials != 0 {
		t.Fatalf("DNS cancellation ignored: %v, dials=%d", err, dials)
	}
}

func TestPublicBackendProbeCancellationClosesPinnedDial(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dialStarted := make(chan struct{})
	dialDone := make(chan struct{})
	probeDone := make(chan error, 1)
	go func() {
		_, err := probePublicBackend(ctx, "https://api.example.com", DefaultHealthConfig(), publicBackendProbeIO{
			lookupIP: func(context.Context, string) ([]net.IPAddr, error) {
				return []net.IPAddr{{IP: net.ParseIP("93.184.216.34")}}, nil
			},
			dialContext: func(ctx context.Context, _, address string) (net.Conn, error) {
				defer close(dialDone)
				if address != "93.184.216.34:443" {
					t.Errorf("dial target was not pinned: %s", address)
				}
				if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > 3*time.Second {
					t.Error("dial has no request deadline")
				}
				close(dialStarted)
				<-ctx.Done()
				return nil, ctx.Err()
			},
		})
		probeDone <- err
	}()
	select {
	case <-dialStarted:
	case <-time.After(time.Second):
		t.Fatal("probe did not reach its pinned dial")
	}
	cancel()
	select {
	case err := <-probeDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("probe did not preserve cancellation: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("probe did not stop after cancellation")
	}
	select {
	case <-dialDone:
	case <-time.After(time.Second):
		t.Fatal("network dial outlived the canceled probe")
	}
}

func TestPublicBackendProbeRetriesOnlyVettedAddresses(t *testing.T) {
	server, network := publicProbeFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "healthy")
	}))
	network.lookupIP = func(context.Context, string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("93.184.216.34")}, {IP: net.ParseIP("2606:4700:4700::1111")}}, nil
	}
	var attempts atomic.Int32
	network.dialContext = func(ctx context.Context, networkName, address string) (net.Conn, error) {
		switch attempts.Add(1) {
		case 1:
			if address != "93.184.216.34:443" {
				t.Errorf("first dial target changed: %s", address)
			}
			return nil, errors.New("first address unreachable")
		case 2:
			if address != "[2606:4700:4700::1111]:443" {
				t.Errorf("second dial target changed: %s", address)
			}
			return (&net.Dialer{}).DialContext(ctx, networkName, server.Listener.Addr().String())
		default:
			return nil, errors.New("unexpected extra dial")
		}
	}
	result, err := probePublicBackend(context.Background(), "https://api.example.com", DefaultHealthConfig(), network)
	if err != nil || result.Status != "healthy" || attempts.Load() != 2 {
		t.Fatalf("vetted fallback failed: %+v %v, attempts=%d", result, err, attempts.Load())
	}
}
