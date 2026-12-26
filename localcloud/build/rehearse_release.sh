#!/usr/bin/env bash
set -euo pipefail

version=$1
release=$(cd "$2" && pwd)
[[ "$version" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]
number=${version#v}
shopt -s nullglob
expected=(
  "$release/localcloud"
  "$release/localcloud.exe"
  "$release/localcloud-amd64-installer.exe"
  "$release/poorcloud-windows-amd64.zip"
  "$release/poorcloud_${number}_amd64.deb"
  "$release/poorcloud-${number}-x86_64.AppImage"
  "$release/localcloud-bin-${number}-1-x86_64.pkg.tar.zst"
)
rpms=("$release/localcloud-${number}-1"*.x86_64.rpm)
if [[ ${#rpms[@]} != 1 ]]; then
  echo 'Expected exactly one RPM package' >&2
  exit 1
fi
expected+=("${rpms[0]}")
actual=("$release"/*)
if [[ ${#actual[@]} != ${#expected[@]} ]]; then
  echo 'Unexpected release artifact count' >&2
  exit 1
fi
for asset in "${expected[@]}"; do
  if [[ ! -f "$asset" || ! -s "$asset" ]]; then
    echo "Missing or empty release asset: $asset" >&2
    exit 1
  fi
done

# Only disposable key material; rehearsal binaries deliberately have no trust key.
keydir=$(mktemp -d)
trap 'rm -rf -- "$keydir"' EXIT
openssl genpkey -algorithm ED25519 -out "$keydir/private.pem"
openssl pkey -in "$keydir/private.pem" -pubout -out "$keydir/public.pem"
public_hex=$(openssl pkey -pubin -in "$keydir/public.pem" -outform DER | tail -c 32 | od -An -v -tx1 | tr -d ' \n\r')
(
  cd "$(dirname "$0")/.."
  RELEASE_SIGNING_KEY=$(tr -d '\r' < "$keydir/private.pem") RELEASE_PUBLIC_KEY="$public_hex" \
    go run ./cmd/release-manifest "$version" "$release" "${actual[@]}"
)

# Verify the raw Ed25519 signature independently of the Go signer.
openssl pkeyutl -verify -pubin -inkey "$keydir/public.pem" -rawin \
  -in "$release/release-manifest.json" -sigfile "$release/release-manifest.sig"
python3 - "$version" "$release" "${expected[@]}" <<'PY'
import hashlib
import json
import pathlib
import sys

version, release, *paths = sys.argv[1:]
manifest = json.loads((pathlib.Path(release) / 'release-manifest.json').read_bytes())
assert manifest['version'] == version, 'Wrong signed version'
assets = manifest['assets']
expected = {pathlib.Path(p).name: pathlib.Path(p) for p in paths}
assert len(assets) == len(expected), 'Wrong signed asset count'
for asset in assets:
    path = expected.pop(asset['name'])
    digest = hashlib.sha256()
    with path.open('rb') as stream:
        for block in iter(lambda: stream.read(1024 * 1024), b''):
            digest.update(block)
    assert asset['sha256'] == digest.hexdigest(), f'Wrong signed hash: {path.name}'
    assert asset['size'] == path.stat().st_size, f'Wrong signed size: {path.name}'
assert not expected, 'Missing signed assets'
PY
