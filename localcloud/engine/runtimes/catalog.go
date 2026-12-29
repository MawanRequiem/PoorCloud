package runtimes

import (
	"fmt"
	"os"
	"regexp"
	"runtime"
	"strings"
	"sync"

	"golang.org/x/sys/cpu"
)

// CatalogEntry represents a verified, immutable runtime distribution.
type CatalogEntry struct {
	ID                     string   `json:"id"`
	Product                string   `json:"product"` // node, bun, go, frankenphp, python
	Version                string   `json:"version"`
	OS                     string   `json:"os"`   // linux, windows, darwin
	Arch                   string   `json:"arch"` // amd64, arm64
	CPURequirement         string   `json:"cpuRequirement,omitempty"`
	LibcRequirement        string   `json:"libcRequirement,omitempty"`
	URL                    string   `json:"url"`
	PermittedRedirectHosts []string `json:"permittedRedirectHosts"`
	Format                 string   `json:"format"` // tar.gz, zip, binary
	StripComponents        int      `json:"stripComponents"`
	MaxCompressedBytes     int64    `json:"maxCompressedBytes"`
	MaxExtractedBytes      int64    `json:"maxExtractedBytes"`
	MaxFileCount           int      `json:"maxFileCount"`
	ExpectedSHA256         string   `json:"expectedSHA256"`
	RelativeExecutable     string   `json:"relativeExecutable"`
	RelativePackageExec    string   `json:"relativePackageExec,omitempty"`
	ProbeArgv              []string `json:"probeArgv"`
	ExpectedVersionPattern string   `json:"expectedVersionPattern"`
	VerifiedDate           string   `json:"verifiedDate"`
}

// InstallationReceipt is stored on disk inside an activated runtime installation.
type InstallationReceipt struct {
	CatalogID           string `json:"catalogID"`
	Product             string `json:"product"`
	Version             string `json:"version"`
	SHA256              string `json:"sha256"`
	RelativeExecutable  string `json:"relativeExecutable"`
	RelativePackageExec string `json:"relativePackageExec,omitempty"`
	InstalledAt         string `json:"installedAt"`
	InstallDir          string `json:"installDir"`
	SizeBytes           int64  `json:"sizeBytes"`
}

// RuntimeStatus describes an item in the catalog together with its current installation and lease state.
type RuntimeStatus struct {
	CatalogEntry  CatalogEntry `json:"catalogEntry"`
	Available     bool         `json:"available"` // matches current host OS & Arch
	Installed     bool         `json:"installed"`
	InUse         bool         `json:"inUse"`
	DiskSizeBytes int64        `json:"diskSizeBytes"`
	InstalledPath string       `json:"installedPath,omitempty"`
	Version       string       `json:"version,omitempty"`
}

// SystemCandidate represents a detected host runtime.
type SystemCandidate struct {
	Product     string `json:"product"`
	Version     string `json:"version"`
	Path        string `json:"path"`
	Source      string `json:"source"` // "system"
	ProbeOutput string `json:"probeOutput"`
}

// StaticCatalog is the checked-in, immutable catalog of supported runtime distributions.
// All checksums are verified from publisher release signatures/hashes on 2026-09-13.
func nodeWindowsEntry(id, version, sha256, verifiedDate string) CatalogEntry {
	return CatalogEntry{
		ID:                     id,
		Product:                "node",
		Version:                version,
		OS:                     "windows",
		Arch:                   "amd64",
		URL:                    "https://nodejs.org/dist/v" + version + "/node-v" + version + "-win-x64.zip",
		PermittedRedirectHosts: []string{"nodejs.org"},
		Format:                 "zip",
		StripComponents:        1,
		MaxCompressedBytes:     60 * 1024 * 1024,
		MaxExtractedBytes:      250 * 1024 * 1024,
		MaxFileCount:           8000,
		ExpectedSHA256:         sha256,
		RelativeExecutable:     "node.exe",
		RelativePackageExec:    "node_modules/npm/bin/npm-cli.js",
		ProbeArgv:              []string{"--version"},
		ExpectedVersionPattern: `^v?` + strings.ReplaceAll(version, ".", `\.`),
		VerifiedDate:           verifiedDate,
	}
}

var StaticCatalog = []CatalogEntry{
	// --- Node.js v20.18.0 (LTS) ---
	{
		ID:                     "node-20.18.0-linux-x64",
		Product:                "node",
		Version:                "20.18.0",
		OS:                     "linux",
		Arch:                   "amd64",
		LibcRequirement:        "glibc",
		URL:                    "https://nodejs.org/dist/v20.18.0/node-v20.18.0-linux-x64.tar.gz",
		PermittedRedirectHosts: []string{"nodejs.org"},
		Format:                 "tar.gz",
		StripComponents:        1,
		MaxCompressedBytes:     60 * 1024 * 1024,
		MaxExtractedBytes:      250 * 1024 * 1024,
		MaxFileCount:           8000,
		ExpectedSHA256:         "24a5d58a1d4c2903478f4b7c3cfd2eeb5cea2cae3baee11a4dc6a1fed25fec6c",
		RelativeExecutable:     "bin/node",
		RelativePackageExec:    "bin/npm",
		ProbeArgv:              []string{"--version"},
		ExpectedVersionPattern: `^v?20\.18\.0`,
		VerifiedDate:           "2026-09-13",
	},
	{
		ID:                     "node-20.18.0-linux-arm64",
		Product:                "node",
		Version:                "20.18.0",
		OS:                     "linux",
		Arch:                   "arm64",
		LibcRequirement:        "glibc",
		URL:                    "https://nodejs.org/dist/v20.18.0/node-v20.18.0-linux-arm64.tar.gz",
		PermittedRedirectHosts: []string{"nodejs.org"},
		Format:                 "tar.gz",
		StripComponents:        1,
		MaxCompressedBytes:     60 * 1024 * 1024,
		MaxExtractedBytes:      250 * 1024 * 1024,
		MaxFileCount:           8000,
		ExpectedSHA256:         "38bccb35c06ee4edbcd00c77976e3fad1d69d2e57c3c0c363d1700a2a2493278",
		RelativeExecutable:     "bin/node",
		RelativePackageExec:    "bin/npm",
		ProbeArgv:              []string{"--version"},
		ExpectedVersionPattern: `^v?20\.18\.0`,
		VerifiedDate:           "2026-09-13",
	},
	nodeWindowsEntry("node-20.18.0-windows-x64", "20.18.0", "f5cea43414cc33024bbe5867f208d1c9c915d6a38e92abeee07ed9e563662297", "2026-09-13"),

	// Node.js v22.17.1 (LTS), Linux glibc x64 and arm64. SHA-256 from the publisher's
	// https://nodejs.org/dist/v22.17.1/SHASUMS256.txt; installation probes --version.
	{
		ID: "node-22.17.1-linux-x64", Product: "node", Version: "22.17.1", OS: "linux", Arch: "amd64",
		LibcRequirement:        "glibc",
		URL:                    "https://nodejs.org/dist/v22.17.1/node-v22.17.1-linux-x64.tar.gz",
		PermittedRedirectHosts: []string{"nodejs.org"}, Format: "tar.gz", StripComponents: 1,
		MaxCompressedBytes: 60 * 1024 * 1024, MaxExtractedBytes: 250 * 1024 * 1024, MaxFileCount: 8000,
		ExpectedSHA256:     "cfb6ac0cf339825fe36efd1f18a79016b02aca19fbfa6c9547c57e27dc09f6ea",
		RelativeExecutable: "bin/node", RelativePackageExec: "bin/npm", ProbeArgv: []string{"--version"},
		ExpectedVersionPattern: `^v?22\.17\.1`, VerifiedDate: "2026-12-29",
	},
	{
		ID: "node-22.17.1-linux-arm64", Product: "node", Version: "22.17.1", OS: "linux", Arch: "arm64",
		LibcRequirement:        "glibc",
		URL:                    "https://nodejs.org/dist/v22.17.1/node-v22.17.1-linux-arm64.tar.gz",
		PermittedRedirectHosts: []string{"nodejs.org"}, Format: "tar.gz", StripComponents: 1,
		MaxCompressedBytes: 60 * 1024 * 1024, MaxExtractedBytes: 250 * 1024 * 1024, MaxFileCount: 8000,
		ExpectedSHA256:     "f53510706998cf044f634190416f0588e7e1937aecea938768952e0f0ac1f41b",
		RelativeExecutable: "bin/node", RelativePackageExec: "bin/npm", ProbeArgv: []string{"--version"},
		ExpectedVersionPattern: `^v?22\.17\.1`, VerifiedDate: "2026-12-29",
	},

	// Node.js v22.17.1 (LTS), Windows x64. SHA-256 from the publisher's
	// https://nodejs.org/dist/v22.17.1/SHASUMS256.txt; installation probes --version.
	nodeWindowsEntry("node-22.17.1-windows-x64", "22.17.1", "b1fdb5635ba860f6bf71474f2ca882459a582de49b1d869451e3ad188e3943eb", "2026-12-28"),

	// --- Bun v1.1.29 ---
	{
		ID:                     "bun-1.1.29-linux-x64",
		Product:                "bun",
		Version:                "1.1.29",
		OS:                     "linux",
		Arch:                   "amd64",
		CPURequirement:         "avx2",
		LibcRequirement:        "glibc",
		URL:                    "https://github.com/oven-sh/bun/releases/download/bun-v1.1.29/bun-linux-x64.zip",
		PermittedRedirectHosts: []string{"github.com", "objects.githubusercontent.com", "release-assets.githubusercontent.com"},
		Format:                 "zip",
		StripComponents:        1,
		MaxCompressedBytes:     60 * 1024 * 1024,
		MaxExtractedBytes:      160 * 1024 * 1024,
		MaxFileCount:           50,
		ExpectedSHA256:         "46729ccd807f2245185419d192d085847b26bce6d0a2f54c7c28a5a89ab7ab58",
		RelativeExecutable:     "bun",
		RelativePackageExec:    "bun",
		ProbeArgv:              []string{"--version"},
		ExpectedVersionPattern: `^1\.1\.29`,
		VerifiedDate:           "2026-09-13",
	},
	{
		ID:                     "bun-1.1.29-linux-arm64",
		Product:                "bun",
		Version:                "1.1.29",
		OS:                     "linux",
		Arch:                   "arm64",
		LibcRequirement:        "glibc",
		URL:                    "https://github.com/oven-sh/bun/releases/download/bun-v1.1.29/bun-linux-aarch64.zip",
		PermittedRedirectHosts: []string{"github.com", "objects.githubusercontent.com", "release-assets.githubusercontent.com"},
		Format:                 "zip",
		StripComponents:        1,
		MaxCompressedBytes:     60 * 1024 * 1024,
		MaxExtractedBytes:      160 * 1024 * 1024,
		MaxFileCount:           50,
		ExpectedSHA256:         "818f8c0c9a838d06a6c50b24fc224956e1ec0407f082b79bb3f87a9c8d0757bf",
		RelativeExecutable:     "bun",
		RelativePackageExec:    "bun",
		ProbeArgv:              []string{"--version"},
		ExpectedVersionPattern: `^1\.1\.29`,
		VerifiedDate:           "2026-09-13",
	},
	{
		ID:                     "bun-1.1.29-windows-x64",
		Product:                "bun",
		Version:                "1.1.29",
		OS:                     "windows",
		Arch:                   "amd64",
		CPURequirement:         "avx2",
		URL:                    "https://github.com/oven-sh/bun/releases/download/bun-v1.1.29/bun-windows-x64.zip",
		PermittedRedirectHosts: []string{"github.com", "objects.githubusercontent.com", "release-assets.githubusercontent.com"},
		Format:                 "zip",
		StripComponents:        1,
		MaxCompressedBytes:     60 * 1024 * 1024,
		MaxExtractedBytes:      160 * 1024 * 1024,
		MaxFileCount:           50,
		ExpectedSHA256:         "fa05cd82539ba69ebb27540f5f4cdb2d62606dda8284ce93234a38da19da12b8",
		RelativeExecutable:     "bun.exe",
		RelativePackageExec:    "bun.exe",
		ProbeArgv:              []string{"--version"},
		ExpectedVersionPattern: `^1\.1\.29`,
		VerifiedDate:           "2026-09-13",
	},

	// --- Go 1.23.1 ---
	{
		ID:                     "go-1.23.1-linux-x64",
		Product:                "go",
		Version:                "1.23.1",
		OS:                     "linux",
		Arch:                   "amd64",
		URL:                    "https://go.dev/dl/go1.23.1.linux-amd64.tar.gz",
		PermittedRedirectHosts: []string{"go.dev", "golang.org", "dl.google.com"},
		Format:                 "tar.gz",
		StripComponents:        1,
		MaxCompressedBytes:     100 * 1024 * 1024,
		MaxExtractedBytes:      400 * 1024 * 1024,
		MaxFileCount:           15000,
		ExpectedSHA256:         "49bbb517cfa9eee677e1e7897f7cf9cfdbcf49e05f61984a2789136de359f9bd",
		RelativeExecutable:     "bin/go",
		ProbeArgv:              []string{"version"},
		ExpectedVersionPattern: `go version go1\.23\.1`,
		VerifiedDate:           "2026-09-13",
	},
	{
		ID:                     "go-1.23.1-linux-arm64",
		Product:                "go",
		Version:                "1.23.1",
		OS:                     "linux",
		Arch:                   "arm64",
		URL:                    "https://go.dev/dl/go1.23.1.linux-arm64.tar.gz",
		PermittedRedirectHosts: []string{"go.dev", "golang.org", "dl.google.com"},
		Format:                 "tar.gz",
		StripComponents:        1,
		MaxCompressedBytes:     100 * 1024 * 1024,
		MaxExtractedBytes:      400 * 1024 * 1024,
		MaxFileCount:           15000,
		ExpectedSHA256:         "faec7f7f8ae53fda0f3d408f52182d942cc89ef5b7d3d9f23ff117437d4b2d2f",
		RelativeExecutable:     "bin/go",
		ProbeArgv:              []string{"version"},
		ExpectedVersionPattern: `go version go1\.23\.1`,
		VerifiedDate:           "2026-09-13",
	},
	{
		ID:                     "go-1.23.1-windows-x64",
		Product:                "go",
		Version:                "1.23.1",
		OS:                     "windows",
		Arch:                   "amd64",
		URL:                    "https://go.dev/dl/go1.23.1.windows-amd64.zip",
		PermittedRedirectHosts: []string{"go.dev", "golang.org", "dl.google.com"},
		Format:                 "zip",
		StripComponents:        1,
		MaxCompressedBytes:     100 * 1024 * 1024,
		MaxExtractedBytes:      400 * 1024 * 1024,
		MaxFileCount:           15000,
		ExpectedSHA256:         "32dedf277c86610e380e1765593edb66876f00223df71690bd6be68ee17675c0",
		RelativeExecutable:     "bin/go.exe",
		ProbeArgv:              []string{"version"},
		ExpectedVersionPattern: `go version go1\.23\.1`,
		VerifiedDate:           "2026-09-13",
	},

	// FrankenPHP v1.12.7: official release API asset digest verified against
	// downloaded linux-x86_64 replacement bytes. Static musl distribution.
	// https://github.com/php/frankenphp/releases/tag/v1.12.7
	{
		ID:                     "frankenphp-1.12.7-linux-x64",
		Product:                "frankenphp",
		Version:                "1.12.7",
		OS:                     "linux",
		Arch:                   "amd64",
		URL:                    "https://github.com/php/frankenphp/releases/download/v1.12.7/frankenphp-linux-x86_64",
		PermittedRedirectHosts: []string{"github.com", "objects.githubusercontent.com", "release-assets.githubusercontent.com"},
		Format:                 "binary",
		StripComponents:        0,
		MaxCompressedBytes:     180 * 1024 * 1024,
		MaxExtractedBytes:      180 * 1024 * 1024,
		MaxFileCount:           1,
		ExpectedSHA256:         "82c2bb1576c8e472d28e8c03e2bed37dccb626e231c382330e677d7d165979ae",
		RelativeExecutable:     "frankenphp",
		ProbeArgv:              []string{"version"},
		ExpectedVersionPattern: `^FrankenPHP v1\.12\.7 PHP 8\.5\.11 Caddy v2\.11\.7(?:\s|$)`,
		VerifiedDate:           "2026-12-21",
	},

	// --- Astral Python Standalone 3.12.7 ---
	{
		ID:                     "python-3.12.7-linux-x64",
		Product:                "python",
		Version:                "3.12.7",
		OS:                     "linux",
		Arch:                   "amd64",
		LibcRequirement:        "glibc",
		URL:                    "https://github.com/astral-sh/python-build-standalone/releases/download/20241016/cpython-3.12.7+20241016-x86_64-unknown-linux-gnu-install_only_stripped.tar.gz",
		PermittedRedirectHosts: []string{"github.com", "objects.githubusercontent.com", "release-assets.githubusercontent.com"},
		Format:                 "tar.gz",
		StripComponents:        1,
		MaxCompressedBytes:     40 * 1024 * 1024,
		MaxExtractedBytes:      120 * 1024 * 1024,
		MaxFileCount:           6000,
		ExpectedSHA256:         "3a4d53a7ba3916c0c1f35cbbe57068e2571b138389f29cf5c35367fec8f4c617",
		RelativeExecutable:     "bin/python3",
		RelativePackageExec:    "bin/pip3",
		ProbeArgv:              []string{"--version"},
		ExpectedVersionPattern: `Python 3\.12\.7`,
		VerifiedDate:           "2026-09-13",
	},
	{
		ID:                     "python-3.12.7-linux-arm64",
		Product:                "python",
		Version:                "3.12.7",
		OS:                     "linux",
		Arch:                   "arm64",
		LibcRequirement:        "glibc",
		URL:                    "https://github.com/astral-sh/python-build-standalone/releases/download/20241016/cpython-3.12.7+20241016-aarch64-unknown-linux-gnu-install_only_stripped.tar.gz",
		PermittedRedirectHosts: []string{"github.com", "objects.githubusercontent.com", "release-assets.githubusercontent.com"},
		Format:                 "tar.gz",
		StripComponents:        1,
		MaxCompressedBytes:     40 * 1024 * 1024,
		MaxExtractedBytes:      120 * 1024 * 1024,
		MaxFileCount:           6000,
		ExpectedSHA256:         "c8f5ed70ee3c19da72d117f7b306adc6ca1eaf26afcbe1cc1be57d1e18df184c",
		RelativeExecutable:     "bin/python3",
		RelativePackageExec:    "bin/pip3",
		ProbeArgv:              []string{"--version"},
		ExpectedVersionPattern: `Python 3\.12\.7`,
		VerifiedDate:           "2026-09-13",
	},
	{
		ID:                     "python-3.12.7-windows-x64",
		Product:                "python",
		Version:                "3.12.7",
		OS:                     "windows",
		Arch:                   "amd64",
		URL:                    "https://github.com/astral-sh/python-build-standalone/releases/download/20241016/cpython-3.12.7+20241016-x86_64-pc-windows-msvc-install_only_stripped.tar.gz",
		PermittedRedirectHosts: []string{"github.com", "objects.githubusercontent.com", "release-assets.githubusercontent.com"},
		Format:                 "tar.gz",
		StripComponents:        1,
		MaxCompressedBytes:     40 * 1024 * 1024,
		MaxExtractedBytes:      120 * 1024 * 1024,
		MaxFileCount:           6000,
		ExpectedSHA256:         "fa8ac308a7cd1774d599ad9a29f1e374fbdc11453b12a8c50cc4afdb5c4bfd1a",
		RelativeExecutable:     "python.exe",
		// This distribution ships pip as a module (python -m pip), not pip.exe.
		ProbeArgv:              []string{"--version"},
		ExpectedVersionPattern: `Python 3\.12\.7`,
		VerifiedDate:           "2026-09-13",
	},
}

// LookupCatalog returns the verified catalog entry for a given catalog ID.
func LookupCatalog(id string) (*CatalogEntry, error) {
	for i := range StaticCatalog {
		if StaticCatalog[i].ID == id {
			return &StaticCatalog[i], nil
		}
	}
	return nil, fmt.Errorf("unknown runtime catalog ID %q", id)
}

// IsSupportedOnHost checks the declared platform prerequisites before installation.
func (e *CatalogEntry) IsSupportedOnHost() bool {
	if e.OS != runtime.GOOS || e.Arch != runtime.GOARCH {
		return false
	}
	if e.CPURequirement != "" && !(e.CPURequirement == "avx2" && cpu.X86.HasAVX2) {
		return false
	}
	return e.LibcRequirement == "" || e.LibcRequirement == "glibc" && hasGlibcLoader()
}

// ponytail: check the standard ELF interpreter paths, not the distro name.
// The actual version and binary compatibility are checked by the install probe.
var hasGlibcLoader = sync.OnceValue(func() bool {
	if runtime.GOOS != "linux" {
		return false
	}
	loader := "/lib64/ld-linux-x86-64.so.2"
	if runtime.GOARCH == "arm64" {
		loader = "/lib/ld-linux-aarch64.so.1"
	}
	info, err := os.Stat(loader)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0111 != 0
})

// ValidateProbeOutput checks whether the output of running probeArgv matches expectedVersionPattern.
func (e *CatalogEntry) ValidateProbeOutput(output string) error {
	output = strings.TrimSpace(output)
	matched, err := regexp.MatchString(e.ExpectedVersionPattern, output)
	if err != nil {
		return fmt.Errorf("invalid version pattern %q: %w", e.ExpectedVersionPattern, err)
	}
	if !matched {
		return fmt.Errorf("probe output %q does not match expected version pattern %q", output, e.ExpectedVersionPattern)
	}
	return nil
}
