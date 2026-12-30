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
	_, _ = rand.Read(nonce[:])
	name := fmt.Sprintf(".stage-%s-%019d-%s", catalogID, time.Now().UnixNano(), hex.EncodeToString(nonce[:]))
	path := filepath.Join(storageDir, name)
	if err := parent.Mkdir(name, 0700); err != nil {
		_ = parent.Close()
		return "", nil, err
	}
	info, err := parent.Lstat(name)
	if err != nil || !info.IsDir() {
		_ = parent.Close()
		if err != nil {
			return "", nil, err
		}
		return "", nil, fmt.Errorf("runtime stage %q is not a directory", name)
	}
	ready := false
	var stage *os.Root
	var marker *os.File
	cleanup := func() {
		if ready {
			removePinnedRuntimeStage(parent, name, stage, marker, info)
		} else {
			if marker != nil {
				_ = marker.Close()
			}
			if stage != nil {
				_ = stage.Close()
			}
			// A failed marker setup never authorizes deleting payload files.
			if current, err := parent.Lstat(name); err == nil && current.IsDir() && os.SameFile(info, current) {
				_ = parent.Remove(name)
			}
		}
		_ = parent.Close()
	}
	defer func() {
		if !ready {
			cleanup()
		}
	}()
	stage, err = parent.OpenRoot(name)
	if err != nil {
		return "", nil, err
	}
	stageInfo, err := stage.Stat(".")
	if err != nil {
		return "", nil, err
	}
	if !os.SameFile(info, stageInfo) {
		return "", nil, fmt.Errorf("runtime stage %q changed during open", name)
	}
	marker, err = stage.OpenFile(runtimeStageMarker, os.O_CREATE|os.O_EXCL|stageMarkerFlags(), 0600)
	if err != nil {
		return "", nil, err
	}
	if err := lockRuntimeStage(marker); err != nil {
		return "", nil, err
	}
	if _, err := marker.Write([]byte(name)); err != nil {
		return "", nil, err
	}
	ready = true
	return path, cleanup, nil
}

// removePinnedRuntimeStage validates the marker and stage before any payload
// mutation. The caller owns the handles; they stay pinned through payload removal.
func removePinnedRuntimeStage(parent *os.Root, name string, stage *os.Root, marker *os.File, expected os.FileInfo) {
	defer stage.Close()
	defer marker.Close()
	stageInfo, err := stage.Stat(".")
	current, parentErr := parent.Lstat(name)
	if err != nil || parentErr != nil || !current.IsDir() || !os.SameFile(expected, current) || !stageInfo.IsDir() || !os.SameFile(expected, stageInfo) || !validStageContents(stage) {
		return
	}
	markerInfo, err := marker.Stat()
	if err != nil || !markerInfo.Mode().IsRegular() || !validStageMarker(stage, marker, markerInfo, name) {
		return
	}
	if err := stage.RemoveAll("extracted"); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err := stage.Remove("archive.download"); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return
	}
	// Revalidate after payload deletion. Close the marker before unlinking for Windows.
	if !validStageMarker(stage, marker, markerInfo, name) {
		return
	}
	_ = marker.Close()
	current, err = stage.Lstat(runtimeStageMarker)
	if err != nil || !os.SameFile(markerInfo, current) {
		return
	}
	if err := stage.Remove(runtimeStageMarker); err != nil {
		return
	}
	_ = stage.Close()
	current, err = parent.Lstat(name)
	if err == nil && current.IsDir() && os.SameFile(expected, current) {
		_ = parent.Remove(name)
	}
}

func validStageMarker(stage *os.Root, marker *os.File, expected os.FileInfo, name string) bool {
	current, err := stage.Lstat(runtimeStageMarker)
	if err != nil || !current.Mode().IsRegular() || !os.SameFile(expected, current) {
		return false
	}
	data := make([]byte, len(name)+1)
	n, err := marker.ReadAt(data, 0)
	return n == len(name) && (err == nil || err == io.EOF) && string(data[:n]) == name
}

func validStageContents(stage *os.Root) bool {
	entries, err := fs.ReadDir(stage.FS(), ".")
	if err != nil {
		return false
	}
	marker := false
	for _, entry := range entries {
		info, err := stage.Lstat(entry.Name())
		if err != nil {
			return false
		}
		switch entry.Name() {
		case "archive.download", runtimeStageMarker:
			if !info.Mode().IsRegular() {
				return false
			}
			if entry.Name() == runtimeStageMarker {
				marker = true
			}
		case "extracted":
			if !info.IsDir() {
				return false
			}
		default:
			return false
		}
	}
	return marker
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
		info, err := parent.Lstat(name)
		if err != nil || !info.IsDir() {
			continue
		}
		stage, err := parent.OpenRoot(name)
		if err != nil {
			continue
		}
		stageInfo, err := stage.Stat(".")
		if err != nil || !stageInfo.IsDir() || !os.SameFile(info, stageInfo) {
			_ = stage.Close()
			continue
		}
		markerInfo, err := stage.Lstat(runtimeStageMarker)
		if err != nil || !markerInfo.Mode().IsRegular() {
			_ = stage.Close()
			continue
		}
		marker, err := stage.OpenFile(runtimeStageMarker, os.O_RDONLY|stageMarkerFlags(), 0)
		if err != nil {
			_ = stage.Close()
			continue
		}
		opened, err := marker.Stat()
		if err != nil || !opened.Mode().IsRegular() || !os.SameFile(markerInfo, opened) || lockRuntimeStage(marker) != nil {
			_ = marker.Close()
			_ = stage.Close()
			continue
		}
		removePinnedRuntimeStage(parent, name, stage, marker, info)
	}
}
