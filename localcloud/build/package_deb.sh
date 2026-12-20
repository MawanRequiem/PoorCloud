#!/bin/bash
# package_deb.sh - Package Wails localcloud app into a .deb file for Ubuntu/Debian

set -e

# Move to the root of the localcloud project
cd "$(dirname "$0")/.."

VERSION="${1:-0.1.0}"
VERSION="${VERSION#v}"
if ! [[ "$VERSION" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  echo "Expected a numeric release version" >&2
  exit 1
fi
if [ ! -f build/bin/localcloud ]; then
  wails build -tags webkit2_41
fi
DEB_DIR=$(mktemp -d)
trap 'rm -rf "$DEB_DIR"' EXIT
mkdir -p "$DEB_DIR"/DEBIAN
mkdir -p "$DEB_DIR"/usr/bin
mkdir -p "$DEB_DIR"/usr/share/applications
mkdir -p "$DEB_DIR"/usr/share/pixmaps

# 3. Copy files
echo "Copying compiled binary and assets..."
cp build/bin/localcloud "$DEB_DIR"/usr/bin/localcloud
cp build/appicon.png "$DEB_DIR"/usr/share/pixmaps/localcloud.png

# 4. Generate Debian Control File
echo "Generating DEBIAN/control file..."
cat <<EOF > "$DEB_DIR"/DEBIAN/control
Package: localcloud
Version: $VERSION
Section: utils
Priority: optional
Architecture: amd64
Depends: libgtk-3-0t64 | libgtk-3-0, libwebkit2gtk-4.1-0
Maintainer: LocalCloud Maintainers <maintainer@localcloud.local>
Description: LocalCloud Desktop Reverse Tunnel Orchestrator.
 Orchestrate reverse tunnels and local OS resources with zero friction.
EOF

# 5. Generate Desktop Entry File
echo "Generating .desktop launcher file..."
cat <<EOF > "$DEB_DIR"/usr/share/applications/localcloud.desktop
[Desktop Entry]
Name=LocalCloud
Comment=Orchestrate reverse tunnels and local OS resources
Exec=/usr/bin/localcloud
Icon=localcloud
Terminal=false
Type=Application
Categories=Development;Utility;
EOF

# 6. Build the .deb package
echo "Building debian package..."
dpkg-deb --root-owner-group --build "$DEB_DIR" "build/bin/poorcloud_${VERSION}_amd64.deb"
