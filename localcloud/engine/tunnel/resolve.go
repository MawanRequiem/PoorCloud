package tunnel

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// ResolveHostname selects the longest exact zone suffix visible to this token.
// Account identity comes from the zone response, never a guessed account.
func (c *CloudflareClient) ResolveHostname(ctx context.Context, token, hostname string) (accountID, zoneID string, err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if c == nil || c.HTTPClient == nil {
		c = defaultCFClient
	}
	hostname = strings.TrimSpace(hostname)
	parts := strings.Split(strings.TrimSuffix(strings.ToLower(hostname), "."), ".")
	if len(parts) < 2 || len(parts) > 20 {
		return "", "", fmt.Errorf("invalid hostname")
	}
	for _, part := range parts {
		if part == "" || len(part) > 63 || strings.ContainsAny(part, "/\\:@?#") {
			return "", "", fmt.Errorf("invalid hostname")
		}
	}
	for i := 0; i < len(parts)-1; i++ {
		q := url.Values{"name": {strings.Join(parts[i:], ".")}, "per_page": {"50"}}
		req, e := http.NewRequestWithContext(ctx, "GET", c.BaseURL+"/zones?"+q.Encode(), nil)
		if e != nil {
			return "", "", e
		}
		req.Header.Set("Authorization", "Bearer "+token)
		resp, e := c.HTTPClient.Do(req)
		if e != nil {
			return "", "", e
		}
		b, e := io.ReadAll(io.LimitReader(resp.Body, 1024*1024+1))
		resp.Body.Close()
		if e != nil {
			return "", "", e
		}
		if len(b) > 1024*1024 {
			return "", "", fmt.Errorf("Cloudflare response too large")
		}
		var result struct {
			Success bool `json:"success"`
			Result  []struct {
				ID      string `json:"id"`
				Name    string `json:"name"`
				Account struct {
					ID string `json:"id"`
				} `json:"account"`
			} `json:"result"`
		}
		if resp.StatusCode != http.StatusOK || json.Unmarshal(b, &result) != nil || !result.Success {
			return "", "", fmt.Errorf("cannot verify Cloudflare zone (HTTP %d); check token zone-read permission", resp.StatusCode)
		}
		for _, z := range result.Result {
			if z.Name == strings.Join(parts[i:], ".") && z.ID != "" && z.Account.ID != "" {
				if zoneID != "" {
					return "", "", fmt.Errorf("hostname has multiple accessible zones; use a token scoped to one account")
				}
				zoneID, e = validateCloudflareID("zone ID", z.ID)
				if e != nil {
					return "", "", e
				}
				accountID, e = validateCloudflareID("account ID", z.Account.ID)
				if e != nil {
					return "", "", e
				}
			}
		}
		if zoneID != "" {
			return accountID, zoneID, nil
		}
	}
	return "", "", fmt.Errorf("no accessible Cloudflare zone for hostname; check the domain and token zone-read permission")
}
