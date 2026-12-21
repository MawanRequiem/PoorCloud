package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

const loginHeader = "[Desktop Entry]\nType=Application\nName=PoorCloud\nX-PoorCloud-Managed=true\n"

func loginDesktop(exe string) (string, error) {
	if !filepath.IsAbs(exe) || !utf8.ValidString(exe) || strings.IndexFunc(exe, unicode.IsControl) >= 0 {
		return "", errors.New("invalid executable path for desktop startup")
	}
	// Exec quoting is parsed after desktop-entry string escapes; % introduces field codes.
	escaped := strings.NewReplacer(`\`, `\\\\`, `"`, `\\"`, "`", "\\\\`", `$`, `\\$`, `%`, `%%`).Replace(exe)
	return loginHeader + `Exec="` + escaped + `" ` + loginFlag + "\n", nil
}

func loginRegistration(exe string, enabled *bool) (bool, error) {
	// The mounted or extracted executable path disappears when AppImage exits.
	if image := os.Getenv("APPIMAGE"); filepath.IsAbs(image) && strings.HasSuffix(image, ".AppImage") {
		exe = image
	}
	config, err := os.UserConfigDir()
	if err != nil {
		return false, err
	}
	dir := filepath.Join(config, "autostart")
	path := filepath.Join(dir, "poorcloud.desktop")
	entry, err := loginDesktop(exe)
	if err != nil {
		return false, err
	}
	info, err := os.Lstat(path)
	exists := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	if exists {
		if !info.Mode().IsRegular() || info.Size() > 65536 {
			return false, errors.New("unexpected PoorCloud startup entry")
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return false, err
		}
		if !strings.HasPrefix(string(data), loginHeader) {
			return false, errors.New("PoorCloud startup file is not managed by this app")
		}
		if enabled == nil {
			return string(data) == entry, nil
		}
		if !*enabled {
			return false, os.Remove(path)
		}
	} else if enabled == nil || !*enabled {
		return false, nil
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return false, err
	}
	tmp, err := os.CreateTemp(dir, ".poorcloud-*")
	if err != nil {
		return false, err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.WriteString(entry)
	closeErr := tmp.Close()
	if err != nil {
		return false, err
	}
	if closeErr != nil {
		return false, closeErr
	}
	return true, os.Rename(tmp.Name(), path)
}
