package main

import (
	"path/filepath"

	"golang.org/x/sys/windows"
	"localcloud/engine/core"
)

func launchVerifiedUpdate(path string, asset core.ReleaseAsset) error {
	if err := asset.VerifyFile(path); err != nil {
		return err
	}
	file, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	dir, err := windows.UTF16PtrFromString(filepath.Dir(path))
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, nil, file, nil, dir, 1)
}
