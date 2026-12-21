package projects

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"localcloud/engine/vercel"
)

const (
	publicBackendRequestTimeout = 3 * time.Second
	publicBackendPrepareTimeout = 10 * time.Second
	publicBackendMaxBody        = 64 * 1024
)

// PublicBackendHealth describes only a public HTTP check. The owning operation
// must compare its run/revision/generation before attaching it to a project;
// this result never changes local process health or creates a backend service.
type PublicBackendHealth struct {
	Status     string `json:"status"`
	URL        string `json:"url,omitempty"`
	HTTPStatus int    `json:"httpStatus,omitempty"`
	Message    string `json:"message,omitempty"`
}

// publicBackendProbeIO contains only network boundaries used by local TLS
// fixtures. Production uses system trust, the system resolver, and net.Dialer.
// It is not accepted by any exported or WebView-facing API.
type publicBackendProbeIO struct {
	lookupIP    func(context.Context, string) ([]net.IPAddr, error)
	dialContext func(context.Context, string, string) (net.Conn, error)
	rootCAs     *x509.CertPool
}

// ProbePublicBackend checks a configured public endpoint without a provider
// client or credentials. health.Path is absolute relative to the HTTPS origin:
// it replaces the base path rather than appending to it. Gateway strip/preserve
// mapping is the endpoint resolver's responsibility.
func ProbePublicBackend(ctx context.Context, baseURL string, health HealthConfig) (PublicBackendHealth, error) {
	return probePublicBackend(ctx, baseURL, health, publicBackendProbeIO{})
}

func probePublicBackend(ctx context.Context, baseURL string, health HealthConfig, network publicBackendProbeIO) (result PublicBackendHealth, err error) {
	result.Status = "unhealthy"
	defer func() {
		if err != nil {
			result.Message = err.Error()
		}
	}()
	if ctx == nil {
		ctx = context.Background()
	}
	probeCtx, cancel := context.WithTimeout(ctx, publicBackendPrepareTimeout)
	defer cancel()
	healthPath, err := publicBackendHealthPath(health.Path)
	if err != nil {
		return result, err
	}
	expectedStatus := health.ExpectedStatus
	if expectedStatus == 0 {
		expectedStatus = http.StatusOK
	}
	if expectedStatus < 100 || expectedStatus > 599 {
		return result, fmt.Errorf("select a health HTTP status between 100 and 599")
	}
	endpoint, addresses, err := vercel.ResolvePublicBackendURL(probeCtx, baseURL, network.lookupIP)
	if err != nil {
		return result, err
	}
	port := endpoint.Port()
	if port == "" {
		port = "443"
	}
	dial := network.dialContext
	if dial == nil {
		dial = (&net.Dialer{Timeout: publicBackendRequestTimeout}).DialContext
	}
	requestCtx, requestCancel := context.WithTimeout(probeCtx, publicBackendRequestTimeout)
	defer requestCancel()
	transport := &http.Transport{
		Proxy:                  nil,
		DisableKeepAlives:      true,
		DisableCompression:     true,
		TLSHandshakeTimeout:    publicBackendRequestTimeout,
		ResponseHeaderTimeout:  publicBackendRequestTimeout,
		MaxResponseHeaderBytes: 32 * 1024,
		TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS12,
			ServerName: endpoint.Hostname(),
			RootCAs:    network.rootCAs,
		},
		DialContext: func(_ context.Context, networkName, address string) (net.Conn, error) {
			if address != net.JoinHostPort(endpoint.Hostname(), port) {
				return nil, fmt.Errorf("health request destination changed")
			}
			// Every address was checked before the first dial. Never resolve the
			// hostname again, including when trying another address on failure.
			// This transport serves one probe only. Use its request context so
			// transport connection setup cannot outlive the preparation deadline.
			for _, vetted := range addresses {
				if err := requestCtx.Err(); err != nil {
					return nil, err
				}
				connection, err := dial(requestCtx, networkName, net.JoinHostPort(vetted.IP.String(), port))
				if err == nil {
					return connection, nil
				}
			}
			return nil, fmt.Errorf("public backend could not be reached")
		},
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{
		Transport: transport,
		Timeout:   publicBackendRequestTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	target := *endpoint
	target.Path, target.RawPath = healthPath.Path, healthPath.RawPath
	request, err := http.NewRequestWithContext(requestCtx, http.MethodGet, target.String(), nil)
	if err != nil {
		return result, fmt.Errorf("select a valid public backend health path")
	}
	response, err := client.Do(request)
	if err != nil {
		if requestCtx.Err() != nil {
			return result, fmt.Errorf("public backend health check did not complete; check the endpoint and retry: %w", requestCtx.Err())
		}
		return result, fmt.Errorf("public backend health check failed; check HTTPS availability and certificate trust, then retry")
	}
	defer response.Body.Close()
	result.HTTPStatus = response.StatusCode
	if response.StatusCode != expectedStatus {
		return result, fmt.Errorf("public backend health returned HTTP %d; configure a health path that returns HTTP %d", response.StatusCode, expectedStatus)
	}
	count, readErr := io.Copy(io.Discard, io.LimitReader(response.Body, publicBackendMaxBody+1))
	if readErr != nil {
		return result, fmt.Errorf("public backend health response did not complete; check the health endpoint and retry")
	}
	if count > publicBackendMaxBody {
		return result, fmt.Errorf("public backend health response exceeds 64 KiB; select a smaller health endpoint")
	}
	if err := requestCtx.Err(); err != nil {
		return result, err
	}
	result.Status = "healthy"
	result.URL = endpoint.String()
	return result, nil
}

func publicBackendHealthPath(value string) (*url.URL, error) {
	if value == "" {
		value = "/"
	}
	path, err := url.Parse(value)
	if err != nil || !strings.HasPrefix(value, "/") || strings.HasPrefix(value, "//") || strings.ContainsAny(value, "?#\\") || path.Host != "" || path.Scheme != "" {
		return nil, fmt.Errorf("select an absolute health path without a hostname, query, or fragment")
	}
	escaped := strings.ToLower(path.EscapedPath())
	if strings.Contains(escaped, "%2f") || strings.Contains(escaped, "%5c") {
		return nil, fmt.Errorf("health path must not contain encoded separators")
	}
	for _, char := range path.Path {
		if char < ' ' || char == '\x7f' || char == '\\' {
			return nil, fmt.Errorf("health path must not contain control characters or backslashes")
		}
	}
	for _, segment := range strings.Split(path.Path, "/") {
		if segment == "." || segment == ".." {
			return nil, fmt.Errorf("health path must not contain dot segments")
		}
	}
	return path, nil
}
