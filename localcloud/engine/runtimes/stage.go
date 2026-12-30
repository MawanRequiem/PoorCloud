package runtimes

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"time"
)

const runtimeStageMarker = ".poorcloud-stage"

var runtimeStageName = regexp.MustCompile(`^\.stage-([a-z0-9.-]+)-([0-9]{19})-([0-9a-f]{12})$`)

func newRuntimeStage(storageDir, catalogID string) (string, func(), error) {
	if _, err := LookupCatalog(catalogID); err != nil {
		return "", nil, err
	}
	parent, err := os.OpenRoot(storageDir)
	if err != nil {
		return "", nil, err
	}
	var nonce [6]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		_ = parent.Close()
		return "", nil, fmt.Errorf("generate runtime stage name: %w", err)
	}
	name := fmt.Sprintf(".stage-%s-%019d-%s", catalogID, time.Now().UnixNano(), hex.EncodeToString(nonce[:]))
	path := filepath.Join(storageDir, name)
	if err := parent.Mkdir(name, 0700); err != nil {
		_ = parent.Close()
		return "", nil, err
	}
	info, err := parent.Lstat(name)
	if err != nil {
		_ = parent.Close()
		return "", nil, err
	}
	if !info.IsDir() {
		_ = parent.Close()
		return "", nil, fmt.Errorf("runtime stage %q is not a directory", name)
	}
	cleanup := func() { removeRuntimeStage(parent, name, info); _ = parent.Close() }
	stage, err := parent.OpenRoot(name)
	if err != nil {
		cleanup()
		return "", nil, err
	}
	stageInfo, err := stage.Stat(".")
	if err != nil {
		_ = stage.Close()
		cleanup()
		return "", nil, err
	}
	if !os.SameFile(info, stageInfo) {
		_ = stage.Close()
		_ = parent.Close()
		return "", nil, fmt.Errorf("runtime stage %q changed during open", name)
	}
	marker, err := stage.OpenFile(runtimeStageMarker, os.O_CREATE|os.O_EXCL|stageMarkerFlags(), 0600)
	if err != nil {
		_ = stage.Close()
		cleanup()
		return "", nil, err
	}
	if err := lockRuntimeStage(marker); err != nil {
		_ = marker.Close()
		_ = stage.Close()
		cleanup()
		return "", nil, err
	}
	if _, err := marker.Write([]byte(name)); err != nil {
		_ = marker.Close()
		_ = stage.Close()
		cleanup()
		return "", nil, err
	}
	return path, func() {
		_ = marker.Close()
		_ = stage.Close()
		cleanup()
	}, nil
}

func removeRuntimeStage(parent *os.Root, name string, expected os.FileInfo) {
	current, err := parent.Lstat(name)
	if err != nil || !current.IsDir() || !os.SameFile(expected, current) {
		return
	}
	stage, err := parent.OpenRoot(name)
	if err != nil {
		return
	}
	defer stage.Close()
	stageInfo, err := stage.Stat(".")
	if err != nil || !stageInfo.IsDir() || !os.SameFile(expected, stageInfo) {
		return
	}

	archive, err := stage.Lstat("archive.download")
	if err == nil {
		if !archive.Mode().IsRegular() {
			return
		}
		if err := stage.Remove("archive.download"); err != nil {
			return
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return
	}

	extracted, err := stage.Lstat("extracted")
	if err == nil {
		if !extracted.IsDir() {
			return
		}
		if err := stage.RemoveAll("extracted"); err != nil {
			return
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return
	}

	entries, err := fs.ReadDir(stage.FS(), ".")
	if err != nil || len(entries) != 1 || entries[0].Name() != runtimeStageMarker {
		return
	}
	marker, err := stage.Lstat(runtimeStageMarker)
	if err == nil {
		if !marker.Mode().IsRegular() {
			return
		}
		if err := stage.Remove(runtimeStageMarker); err != nil {
			return
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err := stage.Close(); err != nil {
		return
	}
	current, err = parent.Lstat(name)
	if err == nil && current.IsDir() && os.SameFile(expected, current) {
		_ = parent.Remove(name)
	}
}

func cleanRuntimeStages(storageDir string) {
	parent, err := os.OpenRoot(storageDir)
	if err != nil {
		return
	}
	defer parent.Close()
	entries, err := fs.ReadDir(parent.FS(), ".")
	if err != nil {
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		match := runtimeStageName.FindStringSubmatch(name)
		if match == nil || entry.Type()&os.ModeSymlink != 0 {
			continue
		}
		if _, err := strconv.ParseInt(match[2], 10, 64); err != nil || match[2][0] == '0' {
			continue
		}
		if _, err := LookupCatalog(match[1]); err != nil {
			continue
		}
		if expected := orphanedRuntimeStage(parent, name); expected != nil {
			removeRuntimeStage(parent, name, expected)
		}
	}
}

func orphanedRuntimeStage(parent *os.Root, name string) os.FileInfo {
	info, err := parent.Lstat(name)
	if err != nil || !info.IsDir() {
		return nil
	}
	stage, err := parent.OpenRoot(name)
	if err != nil {
		return nil
	}
	defer stage.Close()
	stageInfo, err := stage.Stat(".")
	if err != nil || !stageInfo.IsDir() || !os.SameFile(info, stageInfo) {
		return nil
	}
	markerInfo, err := stage.Lstat(runtimeStageMarker)
	if err != nil || !markerInfo.Mode().IsRegular() {
		return nil
	}
	marker, err := stage.OpenFile(runtimeStageMarker, os.O_RDONLY|stageMarkerFlags(), 0)
	if err != nil {
		return nil
	}
	defer marker.Close()
	openedInfo, err := marker.Stat()
	if err != nil || !openedInfo.Mode().IsRegular() || !os.SameFile(markerInfo, openedInfo) {
		return nil
	}
	if err := lockRuntimeStage(marker); err != nil {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(marker, int64(len(name)+1)))
	if err != nil || len(data) != len(name) || string(data) != name {
		return nil
	}
	return info
}
