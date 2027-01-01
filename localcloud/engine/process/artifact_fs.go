package process

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

var artifactFSHooks struct {
	mu          sync.Mutex
	childOpen   func(name string)
	regularOpen func(name string)
	copyStart   func(relativePath string)
}

func artifactChildOpenBarrier(name string) {
	artifactFSHooks.mu.Lock()
	hook := artifactFSHooks.childOpen
	artifactFSHooks.mu.Unlock()
	if hook != nil {
		hook(name)
	}
}

func artifactRegularOpenBarrier(name string) {
	artifactFSHooks.mu.Lock()
	hook := artifactFSHooks.regularOpen
	artifactFSHooks.mu.Unlock()
	if hook != nil {
		hook(name)
	}
}

func artifactCopyStartBarrier(relativePath string) {
	artifactFSHooks.mu.Lock()
	hook := artifactFSHooks.copyStart
	artifactFSHooks.mu.Unlock()
	if hook != nil {
		hook(relativePath)
	}
}

// Open each directory relative to an already pinned parent. Comparing the
// opened identity with Lstat rejects a path swapped after inspection; Root
// itself prevents symlink escapes during the open. Never use string-prefix
// containment checks as the filesystem security boundary.
func openArtifactChild(parent *os.Root, name string) (*os.Root, error) {
	before, err := parent.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !before.IsDir() || before.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("artifact directory must not be a symlink: %s", name)
	}
	artifactChildOpenBarrier(name)
	child, err := parent.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	after, err := child.Stat(".")
	if err != nil || !os.SameFile(before, after) {
		child.Close()
		return nil, fmt.Errorf("artifact directory changed while opening: %s", name)
	}
	return child, nil
}

func openArtifactDirectory(path string) (*os.Root, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	volume := filepath.VolumeName(absolute)
	root, err := os.OpenRoot(volume + string(filepath.Separator))
	if err != nil {
		return nil, err
	}
	relative := strings.TrimPrefix(absolute, volume+string(filepath.Separator))
	if relative == "" {
		return root, nil
	}
	for _, name := range strings.Split(relative, string(filepath.Separator)) {
		next, err := openArtifactChild(root, name)
		root.Close()
		if err != nil {
			return nil, err
		}
		root = next
	}
	return root, nil
}

func openArtifactRelativeDirectory(parent *os.Root, relative string) (*os.Root, error) {
	root, err := parent.OpenRoot(".")
	if err != nil {
		return nil, err
	}
	for _, part := range strings.Split(filepath.ToSlash(relative), "/") {
		if part == "." {
			continue
		}
		if part == "" || part == ".." {
			root.Close()
			return nil, fmt.Errorf("invalid artifact directory")
		}
		next, err := openArtifactChild(root, part)
		root.Close()
		if err != nil {
			return nil, err
		}
		root = next
	}
	return root, nil
}

func openArtifactRegular(root *os.Root, name string) (*os.File, os.FileInfo, error) {
	before, err := root.Lstat(name)
	if err != nil {
		return nil, nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("unsupported artifact file type: %s", name)
	}
	artifactRegularOpenBarrier(name)
	file, err := root.OpenFile(name, artifactReadFlags(), 0)
	if err != nil {
		return nil, nil, err
	}
	after, err := file.Stat()
	if err != nil || !after.Mode().IsRegular() || !os.SameFile(before, after) {
		file.Close()
		return nil, nil, fmt.Errorf("artifact file changed while opening: %s", name)
	}
	return file, after, nil
}

func openArtifactFile(root *os.Root, relative string) (*os.File, os.FileInfo, error) {
	if err := validateArtifactRelativePath(relative); err != nil {
		return nil, nil, err
	}
	directory, err := openArtifactRelativeDirectory(root, filepath.Dir(filepath.FromSlash(relative)))
	if err != nil {
		return nil, nil, err
	}
	defer directory.Close()
	return openArtifactRegular(directory, filepath.Base(filepath.FromSlash(relative)))
}
