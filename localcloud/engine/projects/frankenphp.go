package projects

import (
	"context"
	"fmt"
	"net"
	"os/exec"
	"path/filepath"
	"strings"

	"localcloud/engine/core"
	"localcloud/engine/process"
	"localcloud/engine/runtimes"
	"localcloud/engine/scanner"
)

func resolveHostedPHPRuntime(ctx context.Context, cfg ServiceConfig) (RuntimeResolution, error) {
	if cfg.BindAddress != "" {
		ip := net.ParseIP(strings.Trim(cfg.BindAddress, "[]"))
		if ip == nil || !ip.Equal(net.ParseIP("127.0.0.1")) {
			return RuntimeResolution{}, fmt.Errorf("hosted PHP requires bindAddress 127.0.0.1")
		}
	}
	r := RuntimeResolution{Source: RuntimeSourceSystem}
	if cfg.RuntimeSelection != nil && cfg.RuntimeSelection.Source == RuntimeSourceManaged {
		entry, err := runtimes.LookupCatalog(cfg.RuntimeSelection.CatalogID)
		if err != nil {
			return r, err
		}
		if entry.Product != "frankenphp" {
			return r, fmt.Errorf("hosted PHP requires a FrankenPHP catalog entry")
		}
		resolved, err := ResolveServiceRuntime(ctx, cfg)
		if err != nil {
			return r, err
		}
		r = resolved
	} else {
		path, err := exec.LookPath("frankenphp")
		if err != nil {
			return r, fmt.Errorf("runtime_missing: install/select FrankenPHP 1.12.7 for hosting; PHP CLI remains for development and Composer")
		}
		path, err = filepath.Abs(path)
		if err != nil {
			return r, err
		}
		r.Executable = path
	}
	success := false
	defer func() {
		if !success && r.Lease != nil {
			r.Lease.Release()
		}
	}()
	manifest, err := scanner.ReadServiceManifest(cfg.RootDir)
	if err != nil {
		return r, err
	}
	storage, err := core.GetStorageDir()
	if err != nil {
		return r, err
	}
	p, err := process.PrepareFrankenPHP(ctx, process.FrankenPHPRequest{Executable: r.Executable, ServiceRoot: cfg.RootDir, DocumentRoot: cfg.Recipe.PHPDocumentRoot, EntryPoint: cfg.Recipe.PHPEntryPoint, StorageRoot: filepath.Join(storage, "php-runs"), Port: cfg.Port, Laravel: manifest.Framework == "laravel"})
	if err != nil {
		return r, err
	}
	r.HostedPHP = p
	success = true
	return r, nil
}
