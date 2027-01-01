package projects

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

func dockerHostKeyringPaths(config string) ([]string, error) {
	paths := []string{filepath.Join(config, "Microsoft", "Protect"), filepath.Join(config, "Microsoft", "Credentials")}
	if local := os.Getenv("LOCALAPPDATA"); filepath.IsAbs(local) {
		paths = append(paths, filepath.Join(local, "Microsoft", "Credentials"), filepath.Join(local, "Microsoft", "Vault"))
	}
	return paths, nil
}

func localDockerBindRoot(root string, mount uint64) bool {
	drive := filepath.VolumeName(root)
	if len(drive) != 2 || drive[1] != ':' {
		return false
	}
	volume, err := windows.UTF16PtrFromString(drive + `\`)
	if err != nil || windows.GetDriveType(volume) != windows.DRIVE_FIXED {
		return false
	}
	device, err := windows.UTF16PtrFromString(drive)
	if err != nil {
		return false
	}
	var target [1024]uint16
	if _, err := windows.QueryDosDevice(device, &target[0], uint32(len(target))); err != nil ||
		!strings.HasPrefix(windows.UTF16ToString(target[:]), `\Device\HarddiskVolume`) {
		return false // Reject SUBST and other drive aliases that can hide protected paths.
	}
	for name := root; ; name = filepath.Dir(name) {
		entryMount, dir, err := dockerBindEntry(name)
		if err != nil || !dir || entryMount != mount {
			return false
		}
		if name == filepath.Dir(name) {
			return true
		}
	}
}

func dockerBindEntry(path string) (mount uint64, dir bool, err error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, false, err
	}
	handle, err := windows.CreateFile(name, windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return 0, false, err
	}
	defer windows.CloseHandle(handle)
	kind, err := windows.GetFileType(handle)
	if err != nil || kind != windows.FILE_TYPE_DISK {
		return 0, false, os.ErrInvalid
	}
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil {
		return 0, false, err
	}
	if info.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DEVICE) != 0 {
		return 0, false, os.ErrInvalid
	}
	dir = info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0
	if !dir && info.NumberOfLinks != 1 {
		return 0, false, os.ErrInvalid
	}
	return uint64(info.VolumeSerialNumber), dir, nil
}
