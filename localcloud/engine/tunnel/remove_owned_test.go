package tunnel

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOwnedResourceRemovalVerifiesRemoteIdentityBeforeDeletion(t *testing.T) {
	for _, scenario := range []string{"owned_pair", "owned_dns_only", "unowned", "wrong_account", "wrong_zone", "changed_hostname", "changed_target", "changed_type", "missing_dns", "redirect", "oversized", "delete_rejected"} {
		t.Run(scenario, func(t *testing.T) {
			var requests, deletes []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests = append(requests, r.Method+" "+r.URL.Path)
				if r.Method == http.MethodDelete {
					deletes = append(deletes, r.URL.Path)
					w.WriteHeader(http.StatusOK)
					if scenario == "delete_rejected" {
						_, _ = w.Write([]byte(`{"success":false}`))
						return
					}
					_, _ = w.Write([]byte(`{"success":true}`))
					return
				}
				if scenario == "redirect" {
					http.Redirect(w, r, "/elsewhere", http.StatusFound)
					return
				}
				if scenario == "oversized" {
					_, _ = w.Write([]byte(strings.Repeat("x", 64*1024+1)))
					return
				}
				var result any
				switch r.URL.Path {
				case "/accounts/account/cfd_tunnel/tunnel":
					account := "account"
					if scenario == "wrong_account" {
						account = "unrelated"
					}
					result = map[string]any{"id": "tunnel", "account_tag": account}
				case "/zones/zone":
					account := "account"
					if scenario == "wrong_zone" {
						account = "unrelated"
					}
					result = map[string]any{"id": "zone", "name": "example.com", "account": map[string]string{"id": account}}
				case "/zones/zone/dns_records/record":
					if scenario == "missing_dns" {
						w.WriteHeader(http.StatusNotFound)
						return
					}
					name, target, kind := "api.example.com", "tunnel.cfargotunnel.com", "CNAME"
					if scenario == "changed_hostname" {
						name = "unrelated.example.com"
					}
					if scenario == "changed_target" {
						target = "unrelated.cfargotunnel.com"
					}
					if scenario == "changed_type" {
						kind = "A"
					}
					result = map[string]any{"id": "record", "name": name, "content": target, "type": kind}
				default:
					t.Errorf("unexpected request %s", r.URL.Path)
					w.WriteHeader(500)
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": result})
			}))
			defer server.Close()
			ownedDNS := scenario != "unowned"
			ownedTunnel := ownedDNS && scenario != "owned_dns_only"
			err := RemoveOwnedNamedTunnelResources(context.Background(), NewCloudflareClient(server.URL, server.Client()), NamedTunnelParams{AccountID: "account", APIToken: "fixture", Domain: "api.example.com", TunnelID: "tunnel", ZoneID: "zone", DNSRecordID: "record"}, ownedTunnel, ownedDNS)
			ok := scenario == "owned_pair" || scenario == "owned_dns_only" || scenario == "missing_dns"
			if ok {
				if err != nil {
					t.Fatal(err)
				}
				want := 2
				if scenario == "owned_dns_only" {
					want = 1
				}
				if len(deletes) != want {
					t.Fatalf("deletes=%v", deletes)
				}
				if scenario == "owned_dns_only" && !strings.Contains(deletes[0], "dns_records") {
					t.Fatal("deleted unowned tunnel")
				}
			} else if scenario == "delete_rejected" {
				if err == nil || len(deletes) != 1 || !strings.Contains(deletes[0], "dns_records") {
					t.Fatalf("rejected DNS removal continued to tunnel deletion: err=%v deletes=%v", err, deletes)
				}
			} else if err == nil || len(deletes) != 0 {
				t.Fatalf("unsafe removal err=%v deletes=%v", err, deletes)
			}
			if scenario == "unowned" && len(requests) != 0 {
				t.Fatal("unowned selection made provider calls")
			}
		})
	}
}
