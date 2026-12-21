Name:           localcloud
Version:        %{release_version}
Release:        1%{?dist}
Summary:        PoorCloud desktop hosting manager
License:        MIT
URL:            https://github.com/MawanRequiem/PoorCloud
ExclusiveArch:  x86_64
Requires:       gtk3
Requires:       webkit2gtk4.1
%global debug_package %{nil}
# Package the already built release executable without RPM's strip hooks.
%global __strip /bin/true

%description
Manage local application services and publish selected endpoints from the desktop.

%install
install -Dm755 %{_sourcedir}/localcloud %{buildroot}%{_bindir}/localcloud
install -Dm644 %{_sourcedir}/appicon.png %{buildroot}%{_datadir}/pixmaps/localcloud.png
install -Dm644 %{_sourcedir}/localcloud.desktop %{buildroot}%{_datadir}/applications/localcloud.desktop

%files
%{_bindir}/localcloud
%{_datadir}/pixmaps/localcloud.png
%{_datadir}/applications/localcloud.desktop
