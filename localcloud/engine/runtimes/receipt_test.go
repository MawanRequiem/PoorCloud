package runtimes

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRuntimeLeaseRejectsInvalidReceiptAndEscapingLinks(t *testing.T) {
	for _, scenario := range []string{"valid", "catalog", "version", "digest", "executable", "package", "oversized", "receipt_link", "executable_link", "directory_link", "internal_link"} {
		t.Run(scenario, func(t *testing.T) {
			entry := CatalogEntry{ID: "receipt-fixture", Product: "fixture", Version: "1", ExpectedSHA256: strings.Repeat("a", 64), RelativeExecutable: "bin/run"}
			previous := StaticCatalog
			StaticCatalog = append(StaticCatalog, entry)
			defer func() { StaticCatalog = previous }()
			mgr, err := NewManager(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(mgr.storageDir, entry.ID)
			if err := os.MkdirAll(filepath.Join(dir, "bin"), 0700); err != nil {
				t.Fatal(err)
			}
			executable := filepath.Join(dir, "bin", "run")
			if err := os.WriteFile(executable, []byte("fixture"), 0700); err != nil {
				t.Fatal(err)
			}
			receipt := InstallationReceipt{CatalogID: entry.ID, Product: entry.Product, Version: entry.Version, SHA256: entry.ExpectedSHA256, RelativeExecutable: entry.RelativeExecutable}
			switch scenario {
			case "catalog":
				receipt.CatalogID = "another"
			case "version":
				receipt.Version = "2"
			case "digest":
				receipt.SHA256 = strings.Repeat("b", 64)
			case "executable":
				receipt.RelativeExecutable = "../../outside"
			case "package":
				receipt.RelativePackageExec = "../../outside"
			}
			data, _ := json.Marshal(receipt)
			if scenario == "oversized" {
				data = []byte(strings.Repeat(" ", 64*1024+1))
			}
			receiptPath := filepath.Join(dir, "localcloud-runtime.json")
			if err := os.WriteFile(receiptPath, data, 0600); err != nil {
				t.Fatal(err)
			}
			outside := filepath.Join(t.TempDir(), "outside")
			if err := os.WriteFile(outside, data, 0700); err != nil {
				t.Fatal(err)
			}
			link := func(target, path string) {
				t.Helper()
				if err := os.Symlink(target, path); err != nil {
					t.Skipf("symlink unavailable: %v", err)
				}
			}
			switch scenario {
			case "receipt_link":
				os.Remove(receiptPath)
				link(outside, receiptPath)
			case "executable_link":
				os.Remove(executable)
				link(outside, executable)
			case "directory_link":
				moved := filepath.Join(t.TempDir(), "moved")
				if err := os.Rename(dir, moved); err != nil {
					t.Fatal(err)
				}
				link(moved, dir)
			case "internal_link":
				if err := os.Rename(executable, filepath.Join(dir, "bin", "real")); err != nil {
					t.Fatal(err)
				}
				link("real", executable)
			}
			lease, err := mgr.AcquireRuntimeLease(entry.ID)
			if scenario == "valid" || scenario == "internal_link" {
				if err != nil {
					t.Fatal(err)
				}
				lease.Release()
			} else if err == nil {
				lease.Release()
				t.Fatal("invalid receipt or escaping link was accepted")
			}
			if mgr.leases[entry.ID] != 0 {
				t.Fatal("rejected receipt retained a lease")
			}
		})
	}
}
