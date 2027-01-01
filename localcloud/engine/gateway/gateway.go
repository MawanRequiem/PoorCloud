package gateway

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultMaxHeaderBytes = 32 * 1024
	defaultMaxBodyBytes   = 64 * 1024 * 1024
	defaultMaxConcurrent  = 128
)

type BackendTarget struct {
	ServiceID string
	Address   string
	Port      int
}

type Config struct {
	ListenAddress string
	Frontend      http.Handler
	// FrontendTarget is an optional managed loopback frontend service. It is
	// used when the frontend is a dev/SSR process rather than a static handler.
	// Request input never selects this target; it is fixed when the gateway is
	// created for a project.
	FrontendTarget    *BackendTarget
	Backend           BackendTarget
	RouteAllToBackend bool
	APIPrefix         string
	StripAPIPrefix    bool
	AllowedOrigins    []string
	AllowedHosts      []string
	AllowedMethods    []string
	AllowedHeaders    []string
	AllowCredentials  bool
	MaxBodyBytes      int64
	MaxConcurrent     int
	// Availability callbacks let the lifecycle owner revoke a stopped run's
	// upstream before its port can be reused by another process. They must be
	// concurrency-safe; the gateway invokes them without holding its mutex.
	BackendAvailable  func() bool
	FrontendAvailable func() bool
}

type Gateway struct {
	config        Config
	server        *http.Server
	listener      net.Listener
	proxy         *httputil.ReverseProxy
	frontendProxy *httputil.ReverseProxy
	transport     *http.Transport
	semaphore     chan struct{}

	mu               sync.RWMutex
	allowedHosts     map[string]struct{}
	localHosts       map[string]struct{}
	publicHost       string
	publicScheme     string
	publicScope      PublicScope
	publicGeneration int64
	publicRevoked    bool
	candidateOrigin  deploymentOrigin
	successfulOrigin deploymentOrigin
	connections      map[net.Conn]struct{}
	started          bool
	stopped          bool
}

type corsContextKey struct{}

func New(cfg Config) (*Gateway, error) {
	if cfg.ListenAddress == "" {
		cfg.ListenAddress = "127.0.0.1:0"
	}
	if err := validateListenAddress(cfg.ListenAddress); err != nil {
		return nil, err
	}
	var err error
	if cfg.APIPrefix, err = NormalizeAPIPrefix(cfg.APIPrefix); err != nil {
		return nil, err
	}
	if cfg.MaxBodyBytes <= 0 {
		cfg.MaxBodyBytes = defaultMaxBodyBytes
	}
	if cfg.MaxConcurrent <= 0 {
		cfg.MaxConcurrent = defaultMaxConcurrent
	}
	if err := validateOrigins(cfg.AllowedOrigins); err != nil {
		return nil, err
	}
	cfg.AllowedOrigins = append([]string(nil), cfg.AllowedOrigins...)
	if cfg.Backend.ServiceID != "" || cfg.RouteAllToBackend {
		if err := validateBackend(cfg.Backend); err != nil {
			return nil, err
		}
	}
	hosts := make(map[string]struct{}, len(cfg.AllowedHosts))
	for _, host := range cfg.AllowedHosts {
		normalized, err := normalizeHost(host)
		if err != nil {
			return nil, err
		}
		hosts[normalized] = struct{}{}
	}
	methods := append([]string(nil), cfg.AllowedMethods...)
	if len(methods) == 0 {
		methods = []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"}
	}
	headers := append([]string(nil), cfg.AllowedHeaders...)
	if len(headers) == 0 {
		headers = []string{"Authorization", "Content-Type"}
	}
	cfg.AllowedMethods = methods
	cfg.AllowedHeaders = headers
	for _, token := range append(append([]string(nil), methods...), headers...) {
		if !validHeaderToken(token) || token == "*" {
			return nil, fmt.Errorf("CORS methods and headers must be exact HTTP tokens")
		}
	}

	g := &Gateway{
		config:       cfg,
		semaphore:    make(chan struct{}, cfg.MaxConcurrent),
		allowedHosts: hosts,
		localHosts:   make(map[string]struct{}),
		connections:  make(map[net.Conn]struct{}),
	}
	if !cfg.RouteAllToBackend && cfg.Frontend == nil && cfg.FrontendTarget == nil && cfg.Backend.ServiceID == "" {
		return nil, fmt.Errorf("gateway needs a frontend handler or backend target")
	}
	if cfg.FrontendTarget != nil {
		if err := validateBackend(*cfg.FrontendTarget); err != nil {
			return nil, fmt.Errorf("invalid frontend target: %w", err)
		}
		if cfg.Frontend != nil {
			return nil, fmt.Errorf("choose a frontend handler or frontend process, not both")
		}
	}
	if cfg.Backend.ServiceID == "" && cfg.RouteAllToBackend {
		return nil, fmt.Errorf("backend target is required when route-all mode is enabled")
	}
	g.transport = &http.Transport{
		Proxy:                 nil,
		DialContext:           (&net.Dialer{Timeout: 3 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		ForceAttemptHTTP2:     false,
		MaxIdleConns:          cfg.MaxConcurrent,
		MaxIdleConnsPerHost:   min(32, cfg.MaxConcurrent),
		MaxConnsPerHost:       cfg.MaxConcurrent,
		IdleConnTimeout:       60 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
	if cfg.Backend.ServiceID != "" {
		g.proxy = g.newProxy(cfg.Backend, true)
	}
	if cfg.FrontendTarget != nil {
		g.frontendProxy = g.newProxy(*cfg.FrontendTarget, false)
	}
	g.server = &http.Server{
		Handler:           http.HandlerFunc(g.serveHTTP),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       60 * time.Second,
		WriteTimeout:      0,
		MaxHeaderBytes:    defaultMaxHeaderBytes,
	}
	return g, nil
}

func (g *Gateway) newProxy(target BackendTarget, backend bool) *httputil.ReverseProxy {
	targetURL := &url.URL{Scheme: "http", Host: net.JoinHostPort(strings.Trim(target.Address, "[]"), strconv.Itoa(target.Port))}
	return &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(targetURL)
			path := pr.In.URL.Path
			if backend && g.config.StripAPIPrefix && apiPathMatches(path, g.config.APIPrefix) {
				path = strings.TrimPrefix(path, g.config.APIPrefix)
				if path == "" {
					path = "/"
				}
			}
			pr.Out.URL.Path = path
			pr.Out.URL.RawPath = ""
			pr.Out.URL.RawQuery = pr.In.URL.RawQuery
			pr.Out.Host = targetURL.Host
			// Rewrite starts with a clean forwarding-header set. Keep this
			// explicit so the gateway remains correct if that implementation
			// detail changes in a future Go release.
			for key := range pr.Out.Header {
				lower := strings.ToLower(key)
				if lower == "forwarded" || strings.HasPrefix(lower, "x-forwarded-") || strings.HasPrefix(lower, "cf-") || lower == "x-real-ip" || lower == "true-client-ip" {
					pr.Out.Header.Del(key)
				}
			}
			pr.Out.Header.Set("X-Forwarded-Host", pr.In.Host)
			pr.Out.Header.Set("X-Forwarded-Proto", g.requestScheme(pr.In))
		},
		Transport: g.transport,
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			var bodyTooLarge *http.MaxBytesError
			if errors.As(err, &bodyTooLarge) {
				writeGatewayError(w, http.StatusRequestEntityTooLarge, "request body is too large")
				return
			}
			service := "frontend"
			if backend {
				service = "backend"
			}
			writeGatewayError(w, http.StatusServiceUnavailable, service+" unavailable")
		},
		ModifyResponse: func(resp *http.Response) error {
			stripCORSHeaders(resp.Header)
			if resp.Request == nil {
				return nil
			}
			origin, _ := resp.Request.Context().Value(corsContextKey{}).(string)
			if origin == "" {
				return nil
			}
			setCORSHeaders(resp.Header, origin, &g.config)
			return nil
		},
	}
}

func (g *Gateway) Start() error {
	if g == nil || g.server == nil {
		return fmt.Errorf("gateway is nil")
	}
	g.mu.Lock()
	if g.started && !g.stopped {
		g.mu.Unlock()
		return fmt.Errorf("gateway is already running")
	}
	if g.stopped {
		g.mu.Unlock()
		return fmt.Errorf("gateway cannot be restarted")
	}
	listener, err := net.Listen("tcp", g.config.ListenAddress)
	if err != nil {
		g.mu.Unlock()
		return fmt.Errorf("listen for gateway: %w", err)
	}
	g.listener = listener
	localHost, _ := normalizeHost(listener.Addr().String())
	g.localHosts[localHost] = struct{}{}
	_, port, _ := net.SplitHostPort(listener.Addr().String())
	g.localHosts[net.JoinHostPort("localhost", port)] = struct{}{}
	g.started = true
	g.mu.Unlock()
	go func() {
		if err := g.server.Serve(&gatewayListener{Listener: listener, gateway: g}); err != nil && err != http.ErrServerClosed {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = g.Stop(ctx)
		}
	}()
	return nil
}

func (g *Gateway) Addr() string {
	if g == nil {
		return ""
	}
	g.mu.RLock()
	defer g.mu.RUnlock()
	if g.listener == nil {
		return ""
	}
	return g.listener.Addr().String()
}

func (g *Gateway) URL() string {
	if g == nil {
		return ""
	}
	g.mu.RLock()
	defer g.mu.RUnlock()
	if !g.started || g.stopped || g.listener == nil {
		return ""
	}
	return (&url.URL{Scheme: "http", Host: g.listener.Addr().String()}).String()
}

func (g *Gateway) SetAllowedHosts(hosts []string) error {
	next := make(map[string]struct{}, len(hosts))
	for _, host := range hosts {
		normalized, err := normalizeHost(host)
		if err != nil {
			return err
		}
		next[normalized] = struct{}{}
	}
	g.mu.Lock()
	g.allowedHosts = next
	g.mu.Unlock()
	return nil
}

// AddAllowedHost adds one explicitly configured Host value while retaining the
// current allow list. Public hosts use SetPublicURLForGeneration so publication
// stop/replacement can revoke them independently of local listener hosts.
func (g *Gateway) AddAllowedHost(host string) error {
	normalized, err := normalizeHost(host)
	if err != nil {
		return err
	}
	g.mu.Lock()
	if g.allowedHosts == nil {
		g.allowedHosts = make(map[string]struct{})
	}
	g.allowedHosts[normalized] = struct{}{}
	g.mu.Unlock()
	return nil
}

func (g *Gateway) Stop(ctx context.Context) error {
	if g == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	g.mu.Lock()
	if g.stopped {
		g.mu.Unlock()
		return nil
	}
	g.stopped = true
	g.revokePublicURLLocked()
	server := g.server
	listener := g.listener
	g.mu.Unlock()
	err := server.Shutdown(ctx)
	// Serve may not have registered the listener when Shutdown returns.
	if listener != nil {
		if closeErr := listener.Close(); closeErr != nil && !errors.Is(closeErr, net.ErrClosed) {
			err = errors.Join(err, closeErr)
		}
	}
	// Shutdown intentionally leaves hijacked WebSocket connections alone.
	// Close tracked connections after the graceful deadline so a stopped
	// workspace cannot retain listeners or upgraded clients indefinitely.
	if err != nil {
		_ = server.Close()
	}
	g.mu.RLock()
	connections := make([]net.Conn, 0, len(g.connections))
	for conn := range g.connections {
		connections = append(connections, conn)
	}
	g.mu.RUnlock()
	for _, conn := range connections {
		_ = conn.Close()
	}
	g.transport.CloseIdleConnections()
	return err
}

func (g *Gateway) serveHTTP(w http.ResponseWriter, r *http.Request) {
	policy, hostAllowed := g.policyForRequest(r)
	if !hostAllowed {
		writeGatewayError(w, http.StatusMisdirectedRequest, "host is not allowed")
		return
	}
	if !validRequestPath(r) {
		http.NotFound(w, r)
		return
	}
	if policy.public && policy.scope == PublicScopeAPI && !g.apiRequest(r) {
		http.NotFound(w, r)
		return
	}
	r = r.WithContext(context.WithValue(r.Context(), requestPolicyContextKey{}, policy))
	select {
	case g.semaphore <- struct{}{}:
		defer func() { <-g.semaphore }()
	default:
		w.Header().Set("Retry-After", "1")
		writeGatewayError(w, http.StatusServiceUnavailable, "gateway is busy")
		return
	}
	if g.config.MaxBodyBytes > 0 && (r.ContentLength > g.config.MaxBodyBytes) {
		writeGatewayError(w, http.StatusRequestEntityTooLarge, "request body is too large")
		return
	}
	origin, crossOrigin, allowed := g.corsOrigin(r)
	if !allowed {
		writeGatewayError(w, http.StatusForbidden, "origin is not allowed")
		return
	}
	if isPreflight(r) {
		if !g.validPreflight(r) {
			writeGatewayError(w, http.StatusForbidden, "CORS preflight is not allowed")
			return
		}
		if crossOrigin {
			setPreflightHeaders(w.Header(), origin, &g.config)
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Body != nil {
		r.Body = http.MaxBytesReader(w, r.Body, g.config.MaxBodyBytes)
	}
	if crossOrigin {
		setCORSHeaders(w.Header(), origin, &g.config)
		r = r.WithContext(context.WithValue(r.Context(), corsContextKey{}, origin))
	}
	g.mu.RLock()
	routeAllToBackend := g.config.RouteAllToBackend
	g.mu.RUnlock()
	if g.apiRequest(r) || routeAllToBackend {
		if g.config.Backend.ServiceID == "" {
			http.NotFound(w, r)
			return
		}
		if g.config.BackendAvailable != nil && !g.config.BackendAvailable() {
			writeGatewayError(w, http.StatusServiceUnavailable, "backend unavailable")
			return
		}
		g.proxy.ServeHTTP(w, r)
		return
	}
	frontend, frontendAvailable := g.frontendHandler()
	if frontendAvailable != nil && !frontendAvailable() {
		writeGatewayError(w, http.StatusServiceUnavailable, "frontend unavailable")
		return
	}
	if frontend != nil {
		frontend.ServeHTTP(w, r)
		return
	}
	if g.frontendProxy != nil {
		g.frontendProxy.ServeHTTP(w, r)
		return
	}
	http.NotFound(w, r)
}

func (g *Gateway) frontendHandler() (http.Handler, func() bool) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.config.Frontend, g.config.FrontendAvailable
}

// SetFrontendHandler atomically switches the browser-facing route between a
// managed process and the static artifact handler. The listener remains open.
func (g *Gateway) SetFrontendHandler(handler http.Handler, available func() bool) error {
	if handler == nil {
		return fmt.Errorf("frontend handler is required")
	}
	g.mu.Lock()
	g.config.Frontend = handler
	g.config.FrontendAvailable = available
	g.config.FrontendTarget = nil
	g.config.RouteAllToBackend = false
	g.mu.Unlock()
	return nil
}

func (g *Gateway) apiRequest(r *http.Request) bool {
	return apiPathMatches(r.URL.Path, g.config.APIPrefix)
}

func (g *Gateway) corsOrigin(r *http.Request) (origin string, crossOrigin, allowed bool) {
	values := r.Header.Values("Origin")
	if len(values) == 0 {
		return "", false, true
	}
	if len(values) != 1 {
		return "", false, false
	}
	origin = values[0]
	parsed, err := parseOrigin(origin)
	if err != nil {
		return "", false, false
	}
	requestOrigin, err := parseOrigin(g.requestScheme(r) + "://" + r.Host)
	if err == nil && sameOrigin(parsed, requestOrigin) {
		return origin, false, true
	}
	for _, candidate := range g.config.AllowedOrigins {
		allowedOrigin, _ := parseOrigin(candidate)
		if sameOrigin(allowedOrigin, parsed) {
			return origin, true, true
		}
	}
	policy, _ := r.Context().Value(requestPolicyContextKey{}).(requestPolicy)
	for _, candidate := range policy.origins {
		allowedOrigin, _ := parseOrigin(candidate)
		if sameOrigin(allowedOrigin, parsed) {
			return origin, true, true
		}
	}
	return "", false, false
}

func (g *Gateway) validPreflight(r *http.Request) bool {
	wantedMethod := strings.ToUpper(strings.TrimSpace(r.Header.Get("Access-Control-Request-Method")))
	if wantedMethod == "" || !containsFold(g.config.AllowedMethods, wantedMethod) {
		return false
	}
	for _, header := range splitHeaderList(r.Header.Get("Access-Control-Request-Headers")) {
		if !containsFold(g.config.AllowedHeaders, header) {
			return false
		}
	}
	return true
}

func validateBackend(target BackendTarget) error {
	if target.ServiceID == "" {
		return fmt.Errorf("backend service ID is required")
	}
	if target.Port <= 1024 || target.Port > 65535 {
		return fmt.Errorf("backend port must be between 1025 and 65535")
	}
	ip := net.ParseIP(strings.Trim(target.Address, "[]"))
	if ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("backend target must be a literal loopback address")
	}
	return nil
}

func validateListenAddress(value string) error {
	host, portText, err := net.SplitHostPort(value)
	if err != nil {
		return fmt.Errorf("gateway listen address must be a literal loopback IP and port")
	}
	ip := net.ParseIP(host)
	port, err := strconv.Atoi(portText)
	if ip == nil || !ip.IsLoopback() || err != nil || port < 0 || port > 65535 {
		return fmt.Errorf("gateway listen address must be a literal loopback IP and valid port")
	}
	return nil
}

func apiPathMatches(path, prefix string) bool {
	return path == prefix || strings.HasPrefix(path, prefix+"/")
}

func validRequestPath(r *http.Request) bool {
	if r.URL == nil {
		return false
	}
	if !validPath(r.URL.Path) {
		return false
	}
	escaped := strings.ToLower(r.URL.EscapedPath())
	for _, marker := range []string{"%2f", "%5c", "%00"} {
		if strings.Contains(escaped, marker) {
			return false
		}
	}
	// Reject nested encoded separators and traversal as well: different
	// frameworks may apply a second decode before dispatching a request.
	if strings.Contains(r.URL.Path, "%") {
		decoded, err := url.PathUnescape(r.URL.Path)
		if err != nil || !validPath(decoded) || strings.Contains(decoded, "%") || strings.Count(decoded, "/") != strings.Count(r.URL.Path, "/") {
			return false
		}
	}
	return true
}

func validPath(path string) bool {
	if !strings.HasPrefix(path, "/") || strings.Contains(path, "\\") || strings.Contains(path, "//") {
		return false
	}
	for _, ch := range path {
		if ch < 0x20 || ch == 0x7f {
			return false
		}
	}
	for _, part := range strings.Split(path, "/") {
		if part == "." || part == ".." {
			return false
		}
	}
	return true
}

func isPreflight(r *http.Request) bool {
	return r.Method == http.MethodOptions && r.Header.Get("Origin") != "" && r.Header.Get("Access-Control-Request-Method") != ""
}

func validateOrigins(origins []string) error {
	for _, origin := range origins {
		if origin == "" || origin == "*" || strings.EqualFold(origin, "null") {
			return fmt.Errorf("allowed origin must be an exact HTTP(S) origin")
		}
		if _, err := parseOrigin(origin); err != nil {
			return err
		}
	}
	return nil
}

func parseOrigin(value string) (*url.URL, error) {
	u, err := url.Parse(value)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(value, "#") {
		return nil, fmt.Errorf("origin must be an exact HTTP(S) origin")
	}
	u.Host, err = normalizeHost(u.Host)
	if err != nil {
		return nil, fmt.Errorf("origin contains an invalid host: %w", err)
	}
	return u, nil
}

func sameOrigin(left, right *url.URL) bool {
	if left == nil || right == nil || left.Scheme != right.Scheme || left.Hostname() != right.Hostname() {
		return false
	}
	port := func(u *url.URL) string {
		if u.Port() != "" {
			return u.Port()
		}
		if u.Scheme == "https" {
			return "443"
		}
		return "80"
	}
	return port(left) == port(right)
}

func normalizeHost(value string) (string, error) {
	if value == "" || len(value) > 259 {
		return "", fmt.Errorf("host cannot be empty")
	}
	if strings.ContainsAny(value, " \t\r\n/\\@?#%") {
		return "", fmt.Errorf("host contains invalid characters")
	}
	host := value
	port := ""
	if strings.Contains(value, ":") {
		var err error
		host, port, err = net.SplitHostPort(value)
		if err != nil {
			if strings.HasPrefix(value, "[") && strings.HasSuffix(value, "]") && net.ParseIP(value[1:len(value)-1]) != nil {
				return strings.ToLower(value), nil
			}
			return "", fmt.Errorf("host has invalid address or port")
		}
		portNumber, err := strconv.Atoi(port)
		if err != nil || portNumber <= 0 || portNumber > 65535 || strconv.Itoa(portNumber) != port {
			return "", fmt.Errorf("host port must be between 1 and 65535")
		}
	}
	if net.ParseIP(host) == nil {
		if len(host) == 0 || len(host) > 253 {
			return "", fmt.Errorf("host is invalid")
		}
		for _, label := range strings.Split(host, ".") {
			if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
				return "", fmt.Errorf("host contains an invalid DNS label")
			}
			for _, ch := range label {
				if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '-') {
					return "", fmt.Errorf("host contains invalid characters")
				}
			}
		}
	}
	if port != "" {
		return strings.ToLower(net.JoinHostPort(host, port)), nil
	}
	return strings.ToLower(host), nil
}

func (g *Gateway) requestScheme(r *http.Request) string {
	if policy, ok := r.Context().Value(requestPolicyContextKey{}).(requestPolicy); ok {
		return policy.scheme
	}
	if r.TLS != nil {
		return "https"
	}
	return "http"
}

func validHeaderToken(value string) bool {
	if value == "" {
		return false
	}
	for _, ch := range value {
		if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || strings.ContainsRune("!#$%&'*+-.^_`|~", ch)) {
			return false
		}
	}
	return true
}

// Tracking the underlying accepted connection also observes Close after a
// hijack. net/http does not send StateClosed for a hijacked connection.
type gatewayConn struct {
	net.Conn
	gateway *Gateway
	once    sync.Once
}

func (c *gatewayConn) Close() error {
	err := c.Conn.Close()
	c.once.Do(func() {
		c.gateway.mu.Lock()
		delete(c.gateway.connections, c)
		c.gateway.mu.Unlock()
	})
	return err
}

type gatewayListener struct {
	net.Listener
	gateway *Gateway
}

func (l *gatewayListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		tracked := &gatewayConn{Conn: conn, gateway: l.gateway}
		l.gateway.mu.Lock()
		stopped := l.gateway.stopped
		admitted := !stopped && len(l.gateway.connections) < l.gateway.config.MaxConcurrent
		if admitted {
			l.gateway.connections[tracked] = struct{}{}
		}
		l.gateway.mu.Unlock()
		if admitted {
			return tracked, nil
		}
		if !stopped {
			_ = conn.SetWriteDeadline(time.Now().Add(100 * time.Millisecond))
			_, _ = io.WriteString(conn, "HTTP/1.1 503 Service Unavailable\r\nConnection: close\r\nRetry-After: 1\r\nContent-Length: 0\r\n\r\n")
		}
		_ = conn.Close()
		if stopped {
			return nil, net.ErrClosed
		}
	}
}

func setCORSHeaders(header http.Header, origin string, cfg *Config) {
	header.Set("Access-Control-Allow-Origin", origin)
	if cfg.AllowCredentials {
		header.Set("Access-Control-Allow-Credentials", "true")
	}
	header.Add("Vary", "Origin")
}

func stripCORSHeaders(header http.Header) {
	for _, key := range []string{"Access-Control-Allow-Origin", "Access-Control-Allow-Credentials", "Access-Control-Allow-Methods", "Access-Control-Allow-Headers", "Access-Control-Expose-Headers", "Access-Control-Max-Age"} {
		header.Del(key)
	}
}

func setPreflightHeaders(header http.Header, origin string, cfg *Config) {
	header.Set("Access-Control-Allow-Origin", origin)
	header.Set("Access-Control-Allow-Methods", strings.Join(cfg.AllowedMethods, ", "))
	header.Set("Access-Control-Allow-Headers", strings.Join(cfg.AllowedHeaders, ", "))
	if cfg.AllowCredentials {
		header.Set("Access-Control-Allow-Credentials", "true")
	}
	header.Add("Vary", "Origin")
	header.Add("Vary", "Access-Control-Request-Method")
	header.Add("Vary", "Access-Control-Request-Headers")
}

func splitHeaderList(value string) []string {
	parts := strings.Split(value, ",")
	result := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			result = append(result, trimmed)
		}
	}
	return result
}

func containsFold(values []string, wanted string) bool {
	for _, value := range values {
		if strings.EqualFold(strings.TrimSpace(value), wanted) {
			return true
		}
	}
	return false
}

func writeGatewayError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	http.Error(w, message, status)
}
