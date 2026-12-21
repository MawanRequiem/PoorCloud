package tunnel

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestResolveHostnameSuppliesAccountFromZone(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("missing token")
		}
		if r.URL.Query().Get("name") == "example.com" {
			w.Write([]byte(`{"success":true,"result":[{"id":"zone-1","name":"example.com","account":{"id":"account-1"}}]}`))
		} else {
			w.Write([]byte(`{"success":true,"result":[]}`))
		}
	}))
	defer s.Close()
	a, z, err := NewCloudflareClient(s.URL, s.Client()).ResolveHostname(context.Background(), "fixture", "api.example.com")
	if err != nil || a != "account-1" || z != "zone-1" {
		t.Fatalf("account=%s zone=%s err=%v", a, z, err)
	}
}

func TestResolveHostnameStopsOnDeniedLookup(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(403) }))
	defer s.Close()
	if _, _, err := NewCloudflareClient(s.URL, s.Client()).ResolveHostname(context.Background(), "fixture", "api.example.com"); err == nil {
		t.Fatal("denied lookup accepted")
	}
}
