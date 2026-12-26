# Build Directory

The build directory is used to house all the build files and assets for your application. 

The structure is:

* bin - Output directory
* darwin - macOS specific files
* windows - Windows specific files

## Mac

The `darwin` directory holds files specific to Mac builds.
These may be customised and used as part of the build. To return these files to the default state, simply delete them
and
build with `wails build`.

The directory contains the following files:

- `Info.plist` - the main plist file used for Mac builds. It is used when building using `wails build`.
- `Info.dev.plist` - same as the main plist file but used when building using `wails dev`.

## Windows

The `windows` directory contains the manifest and rc files used when building with `wails build`.
These may be customised for your application. To return these files to the default state, simply delete them and
build with `wails build`.

- `icon.ico` - The icon used for the application. This is used when building using `wails build`. If you wish to
  use a different icon, simply replace this file with your own. If it is missing, a new `icon.ico` file
  will be created using the `appicon.png` file in the build directory.
- `installer/*` - The files used to create the Windows installer. These are used when building using `wails build`.
- `info.json` - Application details used for Windows builds. The data here will be used by the Windows installer,
  as well as the application itself (right click the exe -> properties -> details)
- `wails.exe.manifest` - The main application manifest file.

## Linux packages

Build the x86-64 desktop binary first with `wails build -tags webkit2_41`. Package from the checked-out release tag with native tools. AppImage uses host GTK 3 and WebKitGTK 4.1; it does not bundle those libraries.

| Format | Command from `localcloud/` |
| --- | --- |
| Debian | `bash build/package_deb.sh v1.2.3` |
| AppImage | `bash build/package_appimage.sh v1.2.3` with a verified `appimagetool` on `PATH` |
| RPM | `rpmbuild -bb --define "release_version 1.2.3" --define "_sourcedir $PWD/build/bin" build/localcloud.spec` after copying `build/appicon.png` and `build/localcloud.desktop` into `build/bin/` |
| Arch | `cd build && POORCLOUD_RELEASE_VERSION=1.2.3 POORCLOUD_BINARY_SHA256=<verified-digest> makepkg` |

Use version and binary digest from the verified release manifest. For signed CI releases, provision the `RELEASE_PUBLIC_KEY` repository variable (hex-encoded Ed25519 public key) and the matching `RELEASE_SIGNING_KEY` secret (PKCS#8 PEM). The signing job refuses mismatched keys. Installing or upgrading remains a separate operator action.

To test packaging without publishing, run **Build** manually with `packaging_rehearsal` enabled. It uses `v0.0.0`, runs the Windows installer smoke check, and verifies all eight artifacts against a manifest signed with a disposable key. Rehearsal binaries have no update trust key. Only a pushed release tag runs production signing and creates a draft.