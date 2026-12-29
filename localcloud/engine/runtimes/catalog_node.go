package runtimes

import "regexp"

const (
	nodeHost       = "nodejs.org"
	node20         = "20.18.0"
	node22         = "22.17.1"
	node20Verified = "2026-09-13"
)

func nodeCatalog() []CatalogEntry {
	return []CatalogEntry{
		linuxNode(node20, "amd64", "24a5d58a1d4c2903478f4b7c3cfd2eeb5cea2cae3baee11a4dc6a1fed25fec6c", node20Verified),
		linuxNode(node20, "arm64", "38bccb35c06ee4edbcd00c77976e3fad1d69d2e57c3c0c363d1700a2a2493278", node20Verified),
		windowsNode(node20, "f5cea43414cc33024bbe5867f208d1c9c915d6a38e92abeee07ed9e563662297", node20Verified),
		// Publisher checksums: https://nodejs.org/dist/v22.17.1/SHASUMS256.txt
		linuxNode(node22, "amd64", "cfb6ac0cf339825fe36efd1f18a79016b02aca19fbfa6c9547c57e27dc09f6ea", "2026-12-29"),
		linuxNode(node22, "arm64", "f53510706998cf044f634190416f0588e7e1937aecea938768952e0f0ac1f41b", "2026-12-29"),
		windowsNode(node22, "b1fdb5635ba860f6bf71474f2ca882459a582de49b1d869451e3ad188e3943eb", "2026-12-28"),
	}
}

func publisherNode(entry CatalogEntry, archive string) CatalogEntry {
	entry.Product = "node"
	entry.URL = "https://" + nodeHost + "/dist/v" + entry.Version + "/node-v" + entry.Version + "-" + archive
	entry.PermittedRedirectHosts = []string{nodeHost}
	entry.StripComponents = 1
	entry.MaxCompressedBytes = 60 * 1024 * 1024
	entry.MaxExtractedBytes = 250 * 1024 * 1024
	entry.MaxFileCount = 8000
	entry.ProbeArgv = []string{"--version"}
	entry.ExpectedVersionPattern = `^v?` + regexp.QuoteMeta(entry.Version)
	return entry
}

func linuxNode(version, arch, digest, verified string) CatalogEntry {
	const format = "tar.gz"
	suffix := arch
	if arch == "amd64" {
		suffix = "x64"
	}
	return publisherNode(CatalogEntry{
		ID: "node-" + version + "-linux-" + suffix, Version: version, OS: "linux", Arch: arch,
		Format: format, LibcRequirement: "glibc", RelativeExecutable: "bin/node", RelativePackageExec: "bin/npm",
		ExpectedSHA256: digest, VerifiedDate: verified,
	}, "linux-"+suffix+"."+format)
}

func windowsNode(version, digest, verified string) CatalogEntry {
	return publisherNode(CatalogEntry{
		ID: "node-" + version + "-windows-x64", Version: version, OS: "windows", Arch: "amd64", Format: "zip",
		RelativeExecutable: "node.exe", RelativePackageExec: "node_modules/npm/bin/npm-cli.js",
		ExpectedSHA256: digest, VerifiedDate: verified,
	}, "win-x64.zip")
}
