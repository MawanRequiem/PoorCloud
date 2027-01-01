package projects

import (
	"bufio"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

func dockerHostKeyringPaths(string) ([]string, error) {
	data := os.Getenv("XDG_DATA_HOME")
	if !filepath.IsAbs(data) {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		data = filepath.Join(home, ".local", "share")
	}
	return []string{filepath.Join(data, "keyrings"), filepath.Join(data, "kwalletd")}, nil
}

func localDockerBindRoot(_ string, mount uint64) bool {
	// An authorized folder can itself be inside a bind alias. A mount whose
	// root is a subtree can hide that it exposes e.g. a keyring subdirectory.
	file, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		return false
	}
	defer file.Close()
	id := strconv.FormatUint(mount, 10)
	lines := bufio.NewScanner(file)
	for lines.Scan() {
		fields := strings.Fields(lines.Text())
		if len(fields) < 10 || fields[0] != id || fields[3] != "/" {
			continue
		}
		separator := 6
		for separator < len(fields) && fields[separator] != "-" {
			separator++
		}
		if separator+3 >= len(fields) {
			return false
		}
		switch fields[separator+1] {
		case "tmpfs":
			return true
		case "ext2", "ext3", "ext4", "xfs", "btrfs", "f2fs", "ntfs3", "exfat", "vfat":
			return strings.HasPrefix(fields[separator+2], "/dev/")
		}
		return false
	}
	return false
}

func dockerBindEntry(path string) (mount uint64, dir bool, err error) {
	const fields = unix.STATX_TYPE | unix.STATX_NLINK | unix.STATX_MNT_ID
	var info unix.Statx_t
	if err := unix.Statx(unix.AT_FDCWD, path, unix.AT_SYMLINK_NOFOLLOW|unix.AT_NO_AUTOMOUNT, fields, &info); err != nil {
		return 0, false, err
	}
	if info.Mask&fields != fields {
		return 0, false, os.ErrInvalid
	}
	switch info.Mode & unix.S_IFMT {
	case unix.S_IFDIR:
		return info.Mnt_id, true, nil
	case unix.S_IFREG:
		if info.Nlink == 1 {
			return info.Mnt_id, false, nil
		}
	}
	return 0, false, os.ErrInvalid
}
