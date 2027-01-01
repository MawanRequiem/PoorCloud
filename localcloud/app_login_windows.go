package main

import (
	"errors"
	"strings"
	"unicode/utf16"

	"golang.org/x/sys/windows/registry"
)

func loginCommand(exe string) (string, error) {
	command := `"` + exe + `" ` + loginFlag
	if len(utf16.Encode([]rune(command))) > 260 {
		return "", errors.New("PoorCloud startup command exceeds Windows Run length limit")
	}
	return command, nil
}

func loginRegistration(exe string, enabled *bool) (bool, error) {
	const path = `Software\Microsoft\Windows\CurrentVersion\Run`
	const name = "PoorCloud"
	command, err := loginCommand(exe)
	if err != nil {
		return false, err
	}
	var key registry.Key
	if enabled != nil && *enabled {
		key, _, err = registry.CreateKey(registry.CURRENT_USER, path, registry.QUERY_VALUE|registry.SET_VALUE)
	} else {
		access := uint32(registry.QUERY_VALUE)
		if enabled != nil {
			access |= registry.SET_VALUE
		}
		key, err = registry.OpenKey(registry.CURRENT_USER, path, access)
		if errors.Is(err, registry.ErrNotExist) {
			return false, nil
		}
	}
	if err != nil {
		return false, err
	}
	defer key.Close()
	value, kind, err := key.GetStringValue(name)
	if err != nil && !errors.Is(err, registry.ErrNotExist) {
		return false, err
	}
	if err == nil && (kind != registry.SZ || !strings.HasPrefix(value, `"`) || !strings.HasSuffix(value, `" `+loginFlag)) {
		return false, errors.New("PoorCloud startup value is not managed by this app")
	}
	if enabled == nil {
		return strings.EqualFold(value, command), nil
	}
	if *enabled {
		return true, key.SetStringValue(name, command)
	}
	if err != nil {
		return false, nil
	}
	return false, key.DeleteValue(name)
}
