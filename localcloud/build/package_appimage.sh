#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
version=${1:-}
version=${version#v}
[[ $version =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || { printf 'Expected a numeric release version\n' >&2; exit 1; }
command -v appimagetool >/dev/null || { printf 'Install a verified appimagetool first\n' >&2; exit 1; }
test -f "${APPIMAGETOOL_RUNTIME_FILE:-}" || { printf 'Set APPIMAGETOOL_RUNTIME_FILE to a verified x86_64 AppImage runtime\n' >&2; exit 1; }
test -x build/bin/localcloud || { printf 'Build the native Linux binary first\n' >&2; exit 1; }
appdir=$(mktemp -d)
trap 'rm -rf -- "$appdir"' EXIT
chmod 755 "$appdir"
install -Dm755 build/bin/localcloud "$appdir/usr/bin/localcloud"
install -m644 build/appicon.png "$appdir/localcloud.png"
cp "$appdir/localcloud.png" "$appdir/.DirIcon"
install -m644 build/localcloud.desktop "$appdir/localcloud.desktop"
cat > "$appdir/AppRun" <<'EOF'
#!/bin/sh
exec "${APPDIR:-$(dirname "$0")}/usr/bin/localcloud" "$@"
EOF
chmod 755 "$appdir/AppRun"
ARCH=x86_64 appimagetool --runtime-file "$APPIMAGETOOL_RUNTIME_FILE" "$appdir" "build/bin/poorcloud-${version}-x86_64.AppImage"
