package tunnel

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"localcloud/engine/keyring"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"localcloud/engine/core"
)

type TunnelConfig struct {
	LocalPort  int
	Domain     string // e.g. "api.mysite.com"
	AccountID  string // Cloudflare account ID
	APIToken   string // Cloudflare API Token
	TunnelName string // unique name for this tunnel
}

type NamedTunnelParams struct {
	ProjectID      string
	RunID          string
	LocalPort      int
	Domain         string // hostname e.g. "api.mysite.com"
	AccountID      string
	APIToken       string
	TunnelName     string
	TunnelID       string
	DNSRecordID    string
	ZoneID         string
	HealthPath     string
	ExpectedStatus int
	Generation     int64
	Checkpoint     func(ProvisionedNamedTunnel) error
}

type ProvisionedNamedTunnel struct {
	TunnelID    string
	ZoneID      string
	DNSRecordID string
	Hostname    string
	OwnedTunnel bool
	OwnedDNS    bool
}

type CloudflareClient struct {
	BaseURL    string
	HTTPClient *http.Client
}

func NewCloudflareClient(baseURL string, client *http.Client) *CloudflareClient {
	if baseURL == "" {
		baseURL = "https://api.cloudflare.com/client/v4"
	}
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	return &CloudflareClient{
		BaseURL:    strings.TrimRight(baseURL, "/"),
		HTTPClient: client,
	}
}

var defaultCFClient = NewCloudflareClient("", nil)

// validateCloudflareID keeps provider identifiers safe when they are used in
// URL path segments. These values can come from persisted project metadata, so
// they must be treated as untrusted even though Cloudflare normally returns
// opaque hexadecimal IDs.
func validateCloudflareID(label, value string) (string, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return "", fmt.Errorf("%s cannot be empty", label)
	}
	if trimmed != value {
		return "", fmt.Errorf("%s contains surrounding whitespace", label)
	}
	if err := keyring.ValidateIdentifier(trimmed); err != nil {
		return "", fmt.Errorf("invalid %s: %w", label, err)
	}
	return trimmed, nil
}

// GenerateIngressConfig creates cloudflared ingress yaml with explicit host routing and terminal 404.
type ingressConfig struct {
	Tunnel      string         `json:"tunnel"`
	Credentials string         `json:"credentials-file"`
	Ingress     []ingressRoute `json:"ingress"`
}
type ingressRoute struct {
	Hostname string `json:"hostname,omitempty"`
	Service  string `json:"service"`
}

// JSON is a YAML subset; structured encoding safely quotes paths on both platforms.
func GenerateIngressConfig(tunnelID, credsPath, hostname string, localPort int) string {
	data, _ := json.MarshalIndent(ingressConfig{Tunnel: tunnelID, Credentials: credsPath, Ingress: []ingressRoute{{Hostname: hostname, Service: fmt.Sprintf("http://127.0.0.1:%d", localPort)}, {Service: "http_status:404"}}}, "", "  ")
	return string(data)
}
func ValidateIngressConfig(content, expectedHost string, expectedPort int) error {
	var cfg ingressConfig
	if err := json.Unmarshal([]byte(content), &cfg); err != nil {
		return err
	}
	if cfg.Tunnel == "" || cfg.Credentials == "" || len(cfg.Ingress) != 2 || cfg.Ingress[0].Hostname != expectedHost || cfg.Ingress[0].Service != fmt.Sprintf("http://127.0.0.1:%d", expectedPort) || cfg.Ingress[1].Hostname != "" || cfg.Ingress[1].Service != "http_status:404" {
		return fmt.Errorf("invalid ingress routes")
	}
	return nil
}

// StartNamedTunnelForProject configures a named Cloudflare tunnel and runs the connector for a project.
func StartNamedTunnelForProject(ctx context.Context, params NamedTunnelParams, onStatus func(status, url string, err error)) (*ProvisionedNamedTunnel, error) {
	return StartNamedTunnelForProjectWithClient(ctx, params, defaultCFClient, onStatus)
}

// StartNamedTunnelForProjectWithClient allows injecting a CloudflareClient (for tests).
func StartNamedTunnelForProjectWithClient(ctx context.Context, params NamedTunnelParams, client *CloudflareClient, onStatus func(status, url string, err error)) (*ProvisionedNamedTunnel, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if onStatus == nil {
		onStatus = func(string, string, error) {}
	}
	if client == nil {
		client = defaultCFClient
	}
	if params.LocalPort <= 1024 || params.LocalPort > 65535 {
		return nil, fmt.Errorf("invalid local port %d", params.LocalPort)
	}
	var err error
	if params.TunnelID != "" {
		if params.TunnelID, err = validateCloudflareID("tunnel ID", params.TunnelID); err != nil {
			return nil, err
		}
	}
	if params.DNSRecordID != "" {
		if params.DNSRecordID, err = validateCloudflareID("DNS record ID", params.DNSRecordID); err != nil {
			return nil, err
		}
	}
	if params.ZoneID != "" {
		if params.ZoneID, err = validateCloudflareID("zone ID", params.ZoneID); err != nil {
			return nil, err
		}
	}
	if params.Domain == "" {
		return nil, fmt.Errorf("hostname cannot be empty")
	}
	if params.AccountID == "" || params.APIToken == "" {
		return nil, fmt.Errorf("account ID and API token are required")
	}
	if params.AccountID, err = validateCloudflareID("account ID", params.AccountID); err != nil {
		return nil, err
	}

	binPath, err := findCloudflared()
	if err != nil {
		inst := &TunnelInstance{
			ProjectID:  params.ProjectID,
			RunID:      params.RunID,
			Generation: params.Generation,
			LocalPort:  params.LocalPort,
			Status:     "FAILED",
			LastError:  err.Error(),
			Done:       make(chan struct{}),
		}
		if reserveErr := reserveTunnelInstance(params.ProjectID, inst); reserveErr != nil {
			return nil, reserveErr
		}
		close(inst.Done)
		onStatus("FAILED", "", fmt.Errorf("%w (please install cloudflared or configure its path in Settings)", err))
		return nil, fmt.Errorf("cloudflared binary preflight check failed: %w", err)
	}

	runCtx, cancel := context.WithCancel(ctx)
	instance := &TunnelInstance{
		ProjectID:  params.ProjectID,
		RunID:      params.RunID,
		Generation: params.Generation,
		LocalPort:  params.LocalPort,
		Status:     "CONNECTING",
		URL:        fmt.Sprintf("https://%s", params.Domain),
		URLKnown:   true,
		Ctx:        runCtx,
		Cancel:     cancel,
		Done:       make(chan struct{}),
	}
	if err := reserveTunnelInstance(params.ProjectID, instance); err != nil {
		cancel()
		return nil, err
	}
	started := false
	readyCtx, stopReadiness := beginConnectorReadiness(instance, runCtx)
	defer func() {
		if !started {
			stopReadiness()
		}
	}()
	// Provisioning can fail before a connector process exists. Keep the
	// reservation and its context cleanup symmetric across every early return.
	defer func() {
		if started {
			return
		}
		cancel()
		removeInstance(params.ProjectID, instance)
		instance.doneOnce.Do(func() { close(instance.Done) })
	}()

	onStatus("CONNECTING", "", nil)

	// Step 1: Resolve storage directory for credential/config files
	storageDir, err := core.GetStorageDir()
	if err != nil {
		return nil, err
	}
	tunnelsDir := filepath.Join(storageDir, "tunnels")
	if err := os.MkdirAll(tunnelsDir, 0700); err != nil {
		onStatus("FAILED", "", err)
		return nil, fmt.Errorf("failed to create tunnels directory: %w", err)
	}

	// Step 2: Create or reuse Tunnel ID and secret
	tunnelID := params.TunnelID
	var tunnelSecret string
	prov := &ProvisionedNamedTunnel{TunnelID: tunnelID, ZoneID: params.ZoneID, DNSRecordID: params.DNSRecordID, Hostname: params.Domain}
	checkpoint := func() error {
		if params.Checkpoint != nil {
			return params.Checkpoint(*prov)
		}
		return nil
	}

	if tunnelID == "" {
		// New tunnel: generate a fresh secret and create via API
		secretBytes := make([]byte, 32)
		if _, err := rand.Read(secretBytes); err != nil {
			onStatus("FAILED", "", err)
			return nil, fmt.Errorf("failed to generate tunnel secret: %w", err)
		}
		tunnelSecret = base64.StdEncoding.EncodeToString(secretBytes)

		if params.TunnelName == "" {
			params.TunnelName = fmt.Sprintf("lc-%s", strings.ReplaceAll(params.Domain, ".", "-"))
		}
		tID, err := client.CreateTunnel(readyCtx, params.AccountID, params.APIToken, params.TunnelName, tunnelSecret)
		if err != nil {
			onStatus("FAILED", "", err)
			return nil, fmt.Errorf("failed to create named tunnel: %w", err)
		}
		tunnelID = tID
		prov.TunnelID = tID
		prov.OwnedTunnel = true
		if err := checkpoint(); err != nil {
			return prov, err
		}

		credsData := map[string]string{"AccountTag": params.AccountID, "TunnelSecret": tunnelSecret, "TunnelID": tunnelID}
		credsJSON, _ := json.Marshal(credsData)
		if _, err := keyring.StoreSecret("tunnel", tunnelID, string(credsJSON)); err != nil {
			return prov, fmt.Errorf("save connector credential for tunnel %s: %w", tunnelID, err)
		}
	} else {
		// Migrate the previous credential format once, without regenerating secrets.
		if _, err := keyring.GetSecret("tunnel", tunnelID); err != nil {
			legacy := filepath.Join(tunnelsDir, fmt.Sprintf("%s-creds.json", tunnelID))
			data, e := os.ReadFile(legacy)
			if e != nil {
				return prov, fmt.Errorf("connector credential unavailable; restore credentials for tunnel %s", tunnelID)
			}
			var c map[string]string
			if json.Unmarshal(data, &c) != nil || c["TunnelID"] != tunnelID || c["AccountTag"] != params.AccountID {
				return prov, fmt.Errorf("connector credential does not match tunnel/account")
			}
			if _, e = keyring.StoreSecret("tunnel", tunnelID, string(data)); e != nil {
				return prov, e
			}
			if e = os.Remove(legacy); e != nil {
				return prov, e
			}
		}
	}

	// Step 3: Find Zone ID
	zoneID := params.ZoneID
	if zoneID == "" {
		zID, err := client.FindZoneID(readyCtx, params.APIToken, params.Domain)
		if err != nil {
			onStatus("FAILED", "", err)
			return nil, fmt.Errorf("failed to find zone for domain %s: %w", params.Domain, err)
		}
		zoneID = zID
		prov.ZoneID = zID
		if err := checkpoint(); err != nil {
			return prov, err
		}
	}

	// Step 4: Create or reuse DNS CNAME record
	recordID := params.DNSRecordID
	if recordID == "" {
		recID, reused, err := client.CreateOrReuseDNSRecord(readyCtx, zoneID, params.APIToken, params.Domain, tunnelID)
		if err != nil {
			onStatus("FAILED", "", err)
			return nil, fmt.Errorf("DNS record management failed: %w", err)
		}
		recordID = recID
		prov.DNSRecordID = recID
		// Only a record created by this operation may be removed during explicit
		// cleanup. A matching pre-existing record is reused but remains user-owned.
		prov.OwnedDNS = !reused
		if err := checkpoint(); err != nil {
			return prov, err
		}
	}

	prov.TunnelID = tunnelID
	prov.ZoneID = zoneID
	prov.DNSRecordID = recordID
	credential, err := keyring.GetSecret("tunnel", tunnelID)
	if err != nil {
		return prov, err
	}
	temp, err := os.CreateTemp(tunnelsDir, "connector-*.json")
	if err != nil {
		return prov, err
	}
	credsFile := temp.Name()
	if _, err = temp.WriteString(credential); err != nil {
		temp.Close()
		os.Remove(credsFile)
		return prov, err
	}
	if err = temp.Close(); err != nil {
		os.Remove(credsFile)
		return prov, err
	}
	configTemp, err := os.CreateTemp(tunnelsDir, "connector-*-config.yml")
	if err != nil {
		os.Remove(credsFile)
		return prov, err
	}
	configFile := configTemp.Name()
	if err := configTemp.Close(); err != nil {
		os.Remove(configFile)
		os.Remove(credsFile)
		return prov, err
	}
	configCleanup := true
	defer func() {
		if !started {
			os.Remove(credsFile)
		}
		if configCleanup {
			os.Remove(configFile)
		}
	}()
	ingressContent := GenerateIngressConfig(tunnelID, credsFile, params.Domain, params.LocalPort)
	if err := ValidateIngressConfig(ingressContent, params.Domain, params.LocalPort); err != nil {
		onStatus("FAILED", "", err)
		return nil, fmt.Errorf("invalid ingress config: %w", err)
	}
	if err := os.WriteFile(configFile, []byte(ingressContent), 0600); err != nil {
		onStatus("FAILED", "", err)
		return nil, fmt.Errorf("failed to write ingress config file: %w", err)
	}

	// Step 6: Start cloudflared process
	if err := readyCtx.Err(); err != nil {
		return prov, err
	}
	cmdArgs := []string{"tunnel", "--no-autoupdate", "--config", configFile, "run", tunnelID}
	instance.mu.Lock()
	instance.ConfigPath = configFile
	instance.CredsPath = credsFile
	instance.mu.Unlock()
	configCleanup = false
	started = true
	knownURL := "https://" + params.Domain
	go runReservedConnector(instance, knownURL, func(attemptCtx context.Context) error {
		return startConnectorProcess(attemptCtx, instance, binPath, cmdArgs, knownURL, onStatus)
	}, onStatus, func() {
		stopReadiness()
		os.Remove(credsFile)
		os.Remove(configFile)
	})

	return prov, nil
}

// CreateTunnel creates a named tunnel via Cloudflare API v4.
func (c *CloudflareClient) CreateTunnel(ctx context.Context, accountID, apiToken, name, secret string) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if c == nil || c.HTTPClient == nil {
		c = defaultCFClient
	}
	accountID, err := validateCloudflareID("account ID", accountID)
	if err != nil {
		return "", err
	}
	reqURL := fmt.Sprintf("%s/accounts/%s/cfd_tunnel", c.BaseURL, url.PathEscape(accountID))
	body := map[string]string{
		"name":          name,
		"tunnel_secret": secret,
		"config_src":    "local",
	}
	data, _ := json.Marshal(body)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, reqURL, bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+apiToken)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
		return "", fmt.Errorf("create tunnel HTTP %d: %s", resp.StatusCode, string(raw))
	}

	var res struct {
		Success *bool `json:"success"`
		Result  struct {
			ID string `json:"id"`
		} `json:"result"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2*1024*1024)).Decode(&res); err != nil {
		return "", err
	}
	if res.Success != nil && !*res.Success {
		return "", fmt.Errorf("Cloudflare rejected tunnel creation")
	}
	return validateCloudflareID("tunnel ID", res.Result.ID)
}

// FindZoneID finds the appropriate zone for domain.
func (c *CloudflareClient) FindZoneID(ctx context.Context, apiToken, domain string) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if c == nil || c.HTTPClient == nil {
		c = defaultCFClient
	}
	reqURL := fmt.Sprintf("%s/zones", c.BaseURL)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+apiToken)

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
		return "", fmt.Errorf("list zones HTTP %d: %s", resp.StatusCode, string(raw))
	}

	var res struct {
		Success *bool `json:"success"`
		Result  []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"result"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2*1024*1024)).Decode(&res); err != nil {
		return "", err
	}
	if res.Success != nil && !*res.Success {
		return "", fmt.Errorf("Cloudflare rejected zone lookup")
	}

	domain = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(domain)), ".")
	bestName := ""
	bestID := ""
	for _, z := range res.Result {
		zoneName := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(z.Name)), ".")
		if z.ID != "" && (zoneName == domain || strings.HasSuffix(domain, "."+zoneName)) && len(zoneName) > len(bestName) {
			bestName = zoneName
			bestID = z.ID
		}
	}
	if bestID != "" {
		return validateCloudflareID("zone ID", bestID)
	}
	return "", fmt.Errorf("no matching zone found for %s", domain)
}

// CreateOrReuseDNSRecord checks for conflict, reusing an exact record or
// creating a new CNAME. The returned bool is true when the record was reused.
func (c *CloudflareClient) CreateOrReuseDNSRecord(ctx context.Context, zoneID, apiToken, hostname, tunnelID string) (string, bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if c == nil || c.HTTPClient == nil {
		c = defaultCFClient
	}
	zoneID, err := validateCloudflareID("zone ID", zoneID)
	if err != nil {
		return "", false, err
	}
	tunnelID, err = validateCloudflareID("tunnel ID", tunnelID)
	if err != nil {
		return "", false, err
	}
	expectedContent := fmt.Sprintf("%s.cfargotunnel.com", tunnelID)

	// Check existing record
	reqURL := fmt.Sprintf("%s/zones/%s/dns_records?type=CNAME&name=%s", c.BaseURL, zoneID, url.QueryEscape(hostname))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return "", false, err
	}
	req.Header.Set("Authorization", "Bearer "+apiToken)

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return "", false, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
		return "", false, fmt.Errorf("list DNS records HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var listRes struct {
		Success *bool `json:"success"`
		Result  []struct {
			ID      string `json:"id"`
			Name    string `json:"name"`
			Content string `json:"content"`
		} `json:"result"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2*1024*1024)).Decode(&listRes); err != nil {
		return "", false, fmt.Errorf("decode DNS records: %w", err)
	}
	if listRes.Success != nil && !*listRes.Success {
		return "", false, fmt.Errorf("Cloudflare rejected DNS record lookup")
	}
	if len(listRes.Result) > 0 {
		existing := listRes.Result[0]
		if existing.ID == "" || existing.Content == "" {
			return "", false, fmt.Errorf("DNS record response is missing its identity or target")
		}
		if existing.Content == expectedContent {
			// The bool preserves the historical API meaning (true = reused). The
			// caller deliberately inverts it when recording ownership.
			recordID, err := validateCloudflareID("DNS record ID", existing.ID)
			if err != nil {
				return "", false, err
			}
			return recordID, true, nil
		}
		return "", false, fmt.Errorf("DNS conflict: hostname %s already points to %s, not %s", hostname, existing.Content, expectedContent)
	}

	// Create new record
	createURL := fmt.Sprintf("%s/zones/%s/dns_records", c.BaseURL, zoneID)
	body := map[string]interface{}{
		"type":    "CNAME",
		"name":    hostname,
		"content": expectedContent,
		"proxied": true,
	}
	data, _ := json.Marshal(body)

	createReq, err := http.NewRequestWithContext(ctx, http.MethodPost, createURL, bytes.NewReader(data))
	if err != nil {
		return "", false, err
	}
	createReq.Header.Set("Authorization", "Bearer "+apiToken)
	createReq.Header.Set("Content-Type", "application/json")

	createResp, err := c.HTTPClient.Do(createReq)
	if err != nil {
		return "", false, err
	}
	defer createResp.Body.Close()

	if createResp.StatusCode != http.StatusOK && createResp.StatusCode != http.StatusCreated {
		raw, _ := io.ReadAll(io.LimitReader(createResp.Body, 64*1024))
		return "", false, fmt.Errorf("create DNS record HTTP %d: %s", createResp.StatusCode, string(raw))
	}

	var createRes struct {
		Success *bool `json:"success"`
		Result  struct {
			ID string `json:"id"`
		} `json:"result"`
	}
	if err := json.NewDecoder(io.LimitReader(createResp.Body, 2*1024*1024)).Decode(&createRes); err != nil {
		return "", false, err
	}
	if createRes.Success != nil && !*createRes.Success {
		return "", false, fmt.Errorf("Cloudflare rejected DNS record creation")
	}
	recordID, err := validateCloudflareID("DNS record ID", createRes.Result.ID)
	if err != nil {
		return "", false, err
	}
	return recordID, false, nil
}

// RemoveNamedTunnelResources deletes the DNS record and Cloudflare Tunnel explicitly upon user request.
func removeNamedTunnelResources(ctx context.Context, client *CloudflareClient, accountID, apiToken, zoneID, tunnelID, dnsRecordID string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if client == nil {
		client = defaultCFClient
	} else {
		if client.HTTPClient == nil {
			client.HTTPClient = defaultCFClient.HTTPClient
		}
		if client.BaseURL == "" {
			client.BaseURL = defaultCFClient.BaseURL
		}
	}
	var errs []string
	var err error
	if accountID != "" {
		accountID, err = validateCloudflareID("account ID", accountID)
		if err != nil {
			errs = append(errs, err.Error())
		}
	}
	if zoneID != "" {
		zoneID, err = validateCloudflareID("zone ID", zoneID)
		if err != nil {
			errs = append(errs, err.Error())
		}
	}
	if tunnelID != "" {
		tunnelID, err = validateCloudflareID("tunnel ID", tunnelID)
		if err != nil {
			errs = append(errs, err.Error())
		}
	}
	if dnsRecordID != "" {
		dnsRecordID, err = validateCloudflareID("DNS record ID", dnsRecordID)
		if err != nil {
			errs = append(errs, err.Error())
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("failed removing resources: %s", strings.Join(errs, "; "))
	}

	if zoneID != "" && dnsRecordID != "" {
		delDNSURL := fmt.Sprintf("%s/zones/%s/dns_records/%s", client.BaseURL, url.PathEscape(zoneID), url.PathEscape(dnsRecordID))
		req, err := http.NewRequestWithContext(ctx, http.MethodDelete, delDNSURL, nil)
		if err == nil {
			req.Header.Set("Authorization", "Bearer "+apiToken)
			if resp, err := client.HTTPClient.Do(req); err == nil {
				if err := checkRemovalResponse(resp); err != nil {
					errs = append(errs, fmt.Sprintf("delete DNS: %v", err))
				}
			} else {
				errs = append(errs, fmt.Sprintf("delete DNS: %v", err))
			}
		}
	}

	if len(errs) > 0 {
		return fmt.Errorf("failed removing resources: %s", strings.Join(errs, "; "))
	}
	if accountID != "" && tunnelID != "" {
		delTunnelURL := fmt.Sprintf("%s/accounts/%s/cfd_tunnel/%s", client.BaseURL, url.PathEscape(accountID), url.PathEscape(tunnelID))
		req, err := http.NewRequestWithContext(ctx, http.MethodDelete, delTunnelURL, nil)
		if err == nil {
			req.Header.Set("Authorization", "Bearer "+apiToken)
			if resp, err := client.HTTPClient.Do(req); err == nil {
				if err := checkRemovalResponse(resp); err != nil {
					errs = append(errs, fmt.Sprintf("delete Tunnel: %v", err))
				}
			} else {
				errs = append(errs, fmt.Sprintf("delete Tunnel: %v", err))
			}
		}
	}

	if len(errs) > 0 {
		return fmt.Errorf("failed removing resources: %s", strings.Join(errs, "; "))
	}
	return nil
}

// StartPermanentTunnel is the legacy adapter delegating to StartNamedTunnelForProject.
func StartPermanentTunnel(ctx context.Context, cfg TunnelConfig, onStatus func(status, url string, err error)) error {
	params := NamedTunnelParams{
		ProjectID:  "",
		LocalPort:  cfg.LocalPort,
		Domain:     cfg.Domain,
		AccountID:  cfg.AccountID,
		APIToken:   cfg.APIToken,
		TunnelName: cfg.TunnelName,
	}
	_, err := StartNamedTunnelForProject(ctx, params, onStatus)
	return err
}

// StopPermanentTunnel stops the default named tunnel connector.
func StopPermanentTunnel() {
	StopTunnelForProject("")
}
