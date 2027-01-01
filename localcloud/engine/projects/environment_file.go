package projects

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const maxEnvironmentFileSize = 1 << 20

var environmentFileKey = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

type reviewedEnvironmentFile struct {
	data []byte
	info os.FileInfo
	mode os.FileMode
}

func parseEnvironmentTarget(data []byte, key, value string) ([]byte, error) {
	if bytes.IndexByte(data, 0) >= 0 {
		return nil, errors.New("environment file contains unsupported data")
	}
	start, end, match, err := findEnvironmentTarget(data, key)
	if err != nil {
		return nil, err
	}
	if !match {
		return nil, errors.New("environment file does not contain saved assignment")
	}
	encoded, err := encodeEnvironmentValue(value)
	if err != nil {
		return nil, err
	}
	return spliceEnvironmentValue(data, start, end, encoded), nil
}

func findEnvironmentTarget(data []byte, key string) (int, int, bool, error) {
	var start, end int
	match, seenFold := false, false
	for offset := 0; offset <= len(data); {
		rel := bytes.IndexByte(data[offset:], '\n')
		lineEnd, next := len(data), len(data)
		if rel >= 0 {
			lineEnd, next = offset+rel, offset+rel+1
		}
		lineStart, lineEndValue, found, err := matchEnvironmentLine(data[offset:lineEnd], offset, key, seenFold)
		if err != nil {
			return 0, 0, false, err
		}
		if found {
			start, end, match, seenFold = lineStart, lineEndValue, true, true
		} else if lineHasTarget(data[offset:lineEnd], offset, key) {
			seenFold = true
		}
		if rel < 0 {
			break
		}
		offset = next
	}
	return start, end, match, nil
}

func matchEnvironmentLine(line []byte, offset int, key string, seenFold bool) (int, int, bool, error) {
	logical := line
	if len(logical) > 0 && logical[len(logical)-1] == '\r' {
		logical = logical[:len(logical)-1]
	}
	bom := 0
	if offset == 0 && bytes.HasPrefix(logical, []byte{0xef, 0xbb, 0xbf}) {
		logical, bom = logical[3:], 3
	}
	if len(logical) == 0 || logical[0] == '#' {
		return 0, 0, false, nil
	}
	if bytes.ContainsAny(logical, "\r") {
		return 0, 0, false, errors.New("environment file syntax ambiguous")
	}
	name, old, ok := bytes.Cut(logical, []byte("="))
	if !ok || !environmentFileKey.Match(name) || logical[len(logical)-1] == '\\' {
		return 0, 0, false, errors.New("environment file syntax ambiguous")
	}
	if string(name) != key && !strings.EqualFold(string(name), key) {
		return 0, 0, false, nil
	}
	if seenFold {
		return 0, 0, false, errors.New("environment file ambiguous target assignment")
	}
	if string(name) != key {
		return 0, 0, false, errors.New("environment file saved assignment case mismatch")
	}
	quote := len(old) >= 2 && old[0] == '\'' && old[len(old)-1] == '\''
	if !quote && bytes.Contains(old, []byte(" #")) {
		return 0, 0, false, errors.New("environment file target ambiguous inline comment")
	}
	if quote {
		old = old[1 : len(old)-1]
	}
	if bytes.ContainsAny(old, "'\"`$\\\r\n") {
		return 0, 0, false, errors.New("environment file syntax ambiguous")
	}
	return offset + bom + len(name) + 1, offset + bom + len(logical), true, nil
}

func lineHasTarget(line []byte, offset int, key string) bool {
	logical := line
	if len(logical) > 0 && logical[len(logical)-1] == '\r' {
		logical = logical[:len(logical)-1]
	}
	if offset == 0 && bytes.HasPrefix(logical, []byte{0xef, 0xbb, 0xbf}) {
		logical = logical[3:]
	}
	name, _, ok := bytes.Cut(logical, []byte("="))
	return ok && environmentFileKey.Match(name) && (string(name) == key || strings.EqualFold(string(name), key))
}

func encodeEnvironmentValue(value string) (string, error) {
	if strings.ContainsAny(value, "\\\"'`$\r\n") || strings.ContainsRune(value, 0) {
		return "", errors.New("environment value contains unsupported data")
	}
	if strings.ContainsAny(value, " \t#") {
		return "'" + value + "'", nil
	}
	return value, nil
}

func spliceEnvironmentValue(data []byte, start, end int, encoded string) []byte {
	out := make([]byte, 0, len(data)-end+start+len(encoded))
	out = append(out, data[:start]...)
	out = append(out, encoded...)
	out = append(out, data[end:]...)
	return out
}

func UpdateServiceEnvironmentFile(projectID, serviceID, key string, expectedRevision int64, path string, confirm func(path, key string) bool) (bool, error) {
	if !environmentFileKey.MatchString(key) || confirm == nil {
		return false, errors.New("invalid environment file update")
	}
	admission, err := AcquireProjectAdmission(projectID, "environment file update")
	if err != nil {
		return false, err
	}
	defer admission.Release()

	project, err := SnapshotProject(projectID)
	if err != nil || project == nil {
		return false, errors.New("project not found")
	}
	service, value, err := savedEnvironmentAssignment(project, serviceID, key)
	if err != nil {
		return false, err
	}
	if project.ConfigRevision != expectedRevision {
		return false, errors.New("project configuration changed")
	}
	if err := projectCanEditServiceLocked(project, serviceID); err != nil {
		return false, err
	}
	root, canonicalRoot, openedRoot, selected, relative, err := openEnvironmentFileRoot(project.Config, service, path)
	if err != nil {
		return false, err
	}
	defer root.Close()
	before, updated, err := reviewEnvironmentFile(root, relative, key, value)
	if err != nil || updated == nil {
		return false, err
	}
	if !confirm(selected, key) {
		return false, nil
	}
	return commitEnvironmentFileReview(projectID, serviceID, key, expectedRevision, value, service.RootDir, canonicalRoot, openedRoot, root, relative, before, updated)
}

func openEnvironmentFileRoot(config ProjectConfig, service ServiceConfig, path string) (*os.Root, string, os.FileInfo, string, string, error) {
	if err := authorizeServiceRoot(config, service); err != nil {
		return nil, "", nil, "", "", err
	}
	canonicalRoot, err := filepath.EvalSymlinks(service.RootDir)
	if err != nil {
		return nil, "", nil, "", "", errors.New("service root unavailable")
	}
	root, err := os.OpenRoot(canonicalRoot)
	if err != nil {
		return nil, "", nil, "", "", errors.New("service root unavailable")
	}
	openedRoot, err := root.Stat(".")
	canonicalInfo, statErr := os.Stat(canonicalRoot)
	if err != nil || statErr != nil || !os.SameFile(openedRoot, canonicalInfo) {
		root.Close()
		return nil, "", nil, "", "", errors.New("service root changed while opening")
	}
	selected, err := filepath.Abs(path)
	if err != nil || !pathEqualOrWithin(canonicalRoot, selected) {
		root.Close()
		return nil, "", nil, "", "", errors.New("selected file is outside service root")
	}
	relative, err := filepath.Rel(canonicalRoot, selected)
	if err != nil || filepath.IsAbs(relative) || relative == "." || relative == ".." || strings.HasPrefix(relative, ".."+string(os.PathSeparator)) {
		root.Close()
		return nil, "", nil, "", "", errors.New("selected file is outside service root")
	}
	name := filepath.Base(relative)
	if name != ".env" && !strings.HasPrefix(name, ".env.") {
		root.Close()
		return nil, "", nil, "", "", errors.New("selected file is not an environment file")
	}
	return root, canonicalRoot, openedRoot, selected, relative, nil
}

func reviewEnvironmentFile(root *os.Root, relative, key, value string) (reviewedEnvironmentFile, []byte, error) {
	before, err := readReviewedEnvironmentFile(root, relative)
	if err != nil {
		return reviewedEnvironmentFile{}, nil, err
	}
	updated, err := parseEnvironmentTarget(before.data, key, value)
	if err != nil {
		return reviewedEnvironmentFile{}, nil, err
	}
	if bytes.Equal(before.data, updated) {
		return before, nil, nil
	}
	return before, updated, nil
}

func commitEnvironmentFileReview(projectID, serviceID, key string, expectedRevision int64, value, serviceRoot, canonicalRoot string, openedRoot os.FileInfo, root *os.Root, relative string, before reviewedEnvironmentFile, updated []byte) (bool, error) {
	current, err := readReviewedEnvironmentFile(root, relative)
	if err != nil || !os.SameFile(before.info, current.info) || !bytes.Equal(before.data, current.data) {
		return false, errors.New("environment file changed after review")
	}
	latest, err := SnapshotProject(projectID)
	if err != nil || latest == nil || latest.ConfigRevision != expectedRevision {
		return false, errors.New("project configuration changed after review")
	}
	currentService, currentValue, err := savedEnvironmentAssignment(latest, serviceID, key)
	if err != nil {
		return false, errors.New("service root changed after review")
	}
	if currentValue != value || projectCanEditServiceLocked(latest, serviceID) != nil || authorizeServiceRoot(latest.Config, currentService) != nil || filepath.Clean(currentService.RootDir) != filepath.Clean(serviceRoot) {
		return false, errors.New("service root changed after review")
	}
	currentRoot, err := filepath.EvalSymlinks(currentService.RootDir)
	if err != nil || filepath.Clean(currentRoot) != filepath.Clean(canonicalRoot) {
		return false, errors.New("service root changed after review")
	}
	currentOpened, err := root.Stat(".")
	currentCanonical, statErr := os.Stat(canonicalRoot)
	if err != nil || statErr != nil || !os.SameFile(openedRoot, currentOpened) || !os.SameFile(currentOpened, currentCanonical) {
		return false, errors.New("service root changed after review")
	}
	if err := replaceReviewedEnvironmentFile(root, relative, before, updated); err != nil {
		return false, errors.New("could not replace environment file")
	}
	return true, nil
}
