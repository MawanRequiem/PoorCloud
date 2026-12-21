package tunnel

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// RemoveOwnedNamedTunnelResources is called with persisted ownership under
// project admission. Verify every remote identity before the first delete.
func RemoveOwnedNamedTunnelResources(ctx context.Context, client *CloudflareClient, params NamedTunnelParams, ownedTunnel, ownedDNS bool) error {
	if !ownedTunnel && !ownedDNS {
		return fmt.Errorf("no owned resources selected")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if client == nil {
		client = defaultCFClient
	}
	client = NewCloudflareClient(client.BaseURL, client.HTTPClient)
	httpClient := *client.HTTPClient
	httpClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	verifiedClient := *client
	verifiedClient.HTTPClient = &httpClient
	for label, value := range map[string]string{"account ID": params.AccountID, "tunnel ID": params.TunnelID} {
		if _, err := validateCloudflareID(label, value); err != nil {
			return err
		}
	}
	if params.Domain == "" || strings.ContainsAny(params.Domain, "/:@?#\\ \t\r\n") {
		return fmt.Errorf("saved publication hostname is invalid")
	}
	if ownedDNS {
		if _, err := validateCloudflareID("zone ID", params.ZoneID); err != nil {
			return err
		}
		if _, err := validateCloudflareID("DNS record ID", params.DNSRecordID); err != nil {
			return err
		}
	}
	var remoteTunnel struct {
		ID      string `json:"id"`
		Account string `json:"account_tag"`
	}
	found, err := verifiedClient.readRemovalIdentity(ctx, params.APIToken, "/accounts/"+params.AccountID+"/cfd_tunnel/"+params.TunnelID, &remoteTunnel)
	if err != nil {
		return err
	}
	if found && (remoteTunnel.ID != params.TunnelID || remoteTunnel.Account != params.AccountID) {
		return fmt.Errorf("remote tunnel identity does not match saved account/tunnel")
	}
	if ownedDNS {
		var zone struct {
			ID      string `json:"id"`
			Name    string `json:"name"`
			Account struct {
				ID string `json:"id"`
			} `json:"account"`
		}
		found, err := verifiedClient.readRemovalIdentity(ctx, params.APIToken, "/zones/"+params.ZoneID, &zone)
		if err != nil {
			return err
		}
		host := strings.TrimSuffix(strings.ToLower(params.Domain), ".")
		zoneName := strings.TrimSuffix(strings.ToLower(zone.Name), ".")
		if !found || zone.ID != params.ZoneID || zone.Account.ID != params.AccountID || zoneName == "" || (host != zoneName && !strings.HasSuffix(host, "."+zoneName)) {
			return fmt.Errorf("remote zone does not match saved account/hostname")
		}
		var dns struct {
			ID      string `json:"id"`
			Name    string `json:"name"`
			Type    string `json:"type"`
			Content string `json:"content"`
		}
		found, err = verifiedClient.readRemovalIdentity(ctx, params.APIToken, "/zones/"+params.ZoneID+"/dns_records/"+params.DNSRecordID, &dns)
		if err != nil {
			return err
		}
		if found && (dns.ID != params.DNSRecordID || !strings.EqualFold(strings.TrimSuffix(dns.Name, "."), host) || dns.Type != "CNAME" || !strings.EqualFold(strings.TrimSuffix(dns.Content, "."), params.TunnelID+".cfargotunnel.com")) {
			return fmt.Errorf("remote DNS record no longer matches the saved hostname/tunnel; refusing removal")
		}
	}
	accountID, tunnelID, zoneID, dnsID := "", "", "", ""
	if ownedTunnel {
		accountID, tunnelID = params.AccountID, params.TunnelID
	}
	if ownedDNS {
		zoneID, dnsID = params.ZoneID, params.DNSRecordID
	}
	return removeNamedTunnelResources(ctx, &verifiedClient, accountID, params.APIToken, zoneID, tunnelID, dnsID)
}

func (c *CloudflareClient) readRemovalIdentity(ctx context.Context, token, path string, target any) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+path, nil)
	if err != nil {
		return false, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	response, err := c.HTTPClient.Do(req)
	if err != nil {
		return false, fmt.Errorf("verify Cloudflare resource: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotFound {
		return false, nil
	}
	if response.StatusCode != http.StatusOK {
		return false, fmt.Errorf("verify Cloudflare resource HTTP %d", response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 64*1024+1))
	if err != nil || len(body) > 64*1024 {
		return false, fmt.Errorf("invalid or oversized Cloudflare verification response")
	}
	var envelope struct {
		Success bool            `json:"success"`
		Result  json.RawMessage `json:"result"`
	}
	if json.Unmarshal(body, &envelope) != nil || !envelope.Success || len(envelope.Result) == 0 || json.Unmarshal(envelope.Result, target) != nil {
		return false, fmt.Errorf("Cloudflare resource identity could not be verified")
	}
	return true, nil
}

func checkRemovalResponse(response *http.Response) error {
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotFound || response.StatusCode == http.StatusNoContent {
		return nil
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("Cloudflare returned HTTP %d", response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 64*1024+1))
	if err != nil || len(body) > 64*1024 {
		return fmt.Errorf("invalid Cloudflare deletion response")
	}
	var envelope struct {
		Success bool `json:"success"`
	}
	if json.Unmarshal(body, &envelope) != nil || !envelope.Success {
		return fmt.Errorf("Cloudflare did not confirm resource deletion")
	}
	return nil
}
