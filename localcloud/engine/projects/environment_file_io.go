package projects

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func readReviewedEnvironmentFile(root *os.Root, relative string) (reviewedEnvironmentFile, error) {
	if root == nil || !safeEnvironmentRelativePath(relative) {
		return reviewedEnvironmentFile{}, errors.New("invalid environment file path")
	}
	parent, _ := filepath.Split(filepath.Clean(relative))
	parent = strings.TrimSuffix(parent, string(filepath.Separator))
	for dir := parent; dir != "" && dir != "."; {
		info, err := root.Lstat(dir)
		if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return reviewedEnvironmentFile{}, errors.New("cannot safely access environment file")
		}
		next := filepath.Dir(dir)
		if next == dir || next == "." {
			break
		}
		dir = next
	}
	info, err := root.Lstat(relative)
	if err != nil || !isBoundedRegularEnvironmentFile(info) {
		return reviewedEnvironmentFile{}, errors.New("environment file is not a bounded regular file")
	}
	f, err := root.OpenFile(relative, environmentFileReadFlags(), 0)
	if err != nil {
		return reviewedEnvironmentFile{}, errors.New("cannot safely open environment file")
	}
	defer f.Close()
	openedInfo, err := f.Stat()
	if err != nil || !os.SameFile(info, openedInfo) || !isBoundedRegularEnvironmentFile(openedInfo) {
		return reviewedEnvironmentFile{}, errors.New("environment file changed during review")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxEnvironmentFileSize+1))
	if err != nil || len(data) > maxEnvironmentFileSize {
		return reviewedEnvironmentFile{}, errors.New("cannot safely read environment file")
	}
	return reviewedEnvironmentFile{data: data, info: openedInfo, mode: openedInfo.Mode().Perm()}, nil
}

func replaceReviewedEnvironmentFile(root *os.Root, relative string, before reviewedEnvironmentFile, data []byte) error {
	if root == nil || !safeEnvironmentRelativePath(relative) || len(data) > maxEnvironmentFileSize {
		return errors.New("invalid environment file update")
	}
	parentPath, name := filepath.Split(filepath.Clean(relative))
	parentPath = strings.TrimSuffix(parentPath, string(filepath.Separator))
	parentInfo, err := root.Lstat(parentPathOrDot(parentPath))
	if err != nil || parentInfo.Mode()&os.ModeSymlink != 0 || !parentInfo.IsDir() {
		return errors.New("cannot safely access environment file")
	}
	parent, err := root.OpenRoot(parentPathOrDot(parentPath))
	if err != nil {
		return errors.New("cannot safely access environment file")
	}
	defer parent.Close()
	pinnedInfo, err := parent.Stat(".")
	if err != nil || !os.SameFile(parentInfo, pinnedInfo) {
		return errors.New("environment file directory changed")
	}
	current, err := readReviewedEnvironmentFile(root, relative)
	if err != nil || !matchesReviewedEnvironmentFile(current, before) {
		return errors.New("environment file changed since review")
	}
	var nonce [12]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return errors.New("cannot create environment file temporary")
	}
	temp := "." + name + "." + hex.EncodeToString(nonce[:]) + ".tmp"
	f, err := parent.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return errors.New("cannot create environment file temporary")
	}
	committed := false
	defer func() {
		if !committed {
			_ = parent.Remove(temp)
		}
	}()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return errors.New("cannot write environment file temporary")
	}
	if err := f.Chmod(before.mode); err != nil {
		_ = f.Close()
		return errors.New("cannot preserve environment file mode")
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return errors.New("cannot sync environment file temporary")
	}
	if err := f.Close(); err != nil {
		return errors.New("cannot close environment file temporary")
	}
	latest, err := readReviewedEnvironmentFile(root, relative)
	if err != nil || !matchesReviewedEnvironmentFile(latest, before) {
		return errors.New("environment file changed since review")
	}
	latestParent, err := root.Lstat(parentPathOrDot(parentPath))
	if err != nil || !os.SameFile(pinnedInfo, latestParent) {
		return errors.New("environment file directory changed")
	}
	if err := parent.Rename(temp, name); err != nil {
		return errors.New("cannot replace environment file")
	}
	committed = true
	return nil
}

func isBoundedRegularEnvironmentFile(info os.FileInfo) bool {
	return info != nil && info.Mode()&os.ModeSymlink == 0 && info.Mode().IsRegular() && info.Size() <= maxEnvironmentFileSize
}

func matchesReviewedEnvironmentFile(current, before reviewedEnvironmentFile) bool {
	return os.SameFile(before.info, current.info) && bytes.Equal(current.data, before.data) && current.mode == before.mode
}

func safeEnvironmentRelativePath(path string) bool {
	if path == "" || filepath.IsAbs(path) || filepath.Clean(path) != path || path == "." {
		return false
	}
	for _, part := range strings.Split(path, string(filepath.Separator)) {
		if part == ".." || part == "" {
			return false
		}
	}
	return true
}

func parentPathOrDot(path string) string {
	if path == "" {
		return "."
	}
	return path
}
