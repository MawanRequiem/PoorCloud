package projects

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"localcloud/engine/core"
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
	var start, end int
	match, seenFold := false, false
	for offset := 0; offset <= len(data); {
		rel := bytes.IndexByte(data[offset:], '\n')
		lineEnd, next := len(data), len(data)
		if rel >= 0 {
			lineEnd, next = offset+rel, offset+rel+1
		}
		logical := data[offset:lineEnd]
		if len(logical) > 0 && logical[len(logical)-1] == '\r' {
			logical = logical[:len(logical)-1]
		}
		bom := 0
		if offset == 0 && bytes.HasPrefix(logical, []byte{0xef, 0xbb, 0xbf}) {
			logical, bom = logical[3:], 3
		}
		if len(logical) > 0 && logical[0] != '#' {
			if bytes.ContainsAny(logical, "\r") {
				return nil, errors.New("environment file syntax ambiguous")
			}
			name, old, ok := bytes.Cut(logical, []byte("="))
			if !ok || !environmentFileKey.Match(name) {
				return nil, errors.New("environment file syntax ambiguous")
			}
			if len(logical) > 0 && logical[len(logical)-1] == '\\' {
				return nil, errors.New("environment file syntax ambiguous")
			}
			if string(name) == key || strings.EqualFold(string(name), key) {
				if seenFold {
					return nil, errors.New("environment file ambiguous target assignment")
				}
				seenFold = true
				if string(name) != key {
					return nil, errors.New("environment file saved assignment case mismatch")
				}
				quote := len(old) >= 2 && old[0] == '\'' && old[len(old)-1] == '\''
				if !quote && bytes.Contains(old, []byte(" #")) {
					return nil, errors.New("environment file target ambiguous inline comment")
				}
				if quote {
					old = old[1 : len(old)-1]
				}
				if bytes.ContainsAny(old, "'\"`$\\\r\n") {
					return nil, errors.New("environment file syntax ambiguous")
				}
				start = offset + bom + len(name) + 1
				end = offset + bom + len(logical)
				match = true
			}
		}
		if rel < 0 {
			break
		}
		offset = next
	}
	if !match {
		return nil, errors.New("environment file does not contain saved assignment")
	}
	if strings.ContainsAny(value, "\\\"'`$\r\n") || strings.ContainsRune(value, 0) {
		return nil, errors.New("environment value contains unsupported data")
	}
	encoded := value
	if strings.ContainsAny(value, " \t#") {
		encoded = "'" + value + "'"
	}
	out := make([]byte, 0, len(data)-end+start+len(encoded))
	out = append(out, data[:start]...)
	out = append(out, encoded...)
	out = append(out, data[end:]...)
	return out, nil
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
	if project.ConfigRevision != expectedRevision {
		return false, errors.New("project configuration changed")
	}
	if err := projectCanEditServiceLocked(project, serviceID); err != nil {
		return false, err
	}
	config := cloneProjectConfig(project.Config)
	var service *ServiceConfig
	for i := range config.Services {
		if config.Services[i].ServiceID == serviceID {
			service = &config.Services[i]
			break
		}
	}
	if service == nil {
		return false, errors.New("service not found")
	}
	value, ok := service.EnvBindings[key]
	if !ok {
		return false, errors.New("key is not a saved service binding")
	}
	if err := core.ValidateEnvironment(map[string]string{key: value}); err != nil {
		return false, err
	}
	protected := func(candidate string) bool { return strings.EqualFold(candidate, key) }
	for _, candidate := range config.Services {
		for candidateKey := range candidate.SecretRefs {
			if protected(candidateKey) {
				return false, errors.New("key is protected by secret reference")
			}
		}
	}
	for candidateKey := range config.Environment {
		if protected(candidateKey) {
			return false, errors.New("key is protected by project environment")
		}
	}
	if validateEndpointBindingKey(key) != nil {
		return false, errors.New("key is reserved")
	}
	if endpoint := config.BackendEndpoint; endpoint != nil {
		if protected(endpoint.EndpointEnvKey) {
			return false, errors.New("key is endpoint-managed")
		}
		for _, binding := range endpoint.Bindings {
			if protected(binding.EnvKey) {
				return false, errors.New("key is endpoint-managed")
			}
		}
	}
	if frontend := config.Frontend; frontend != nil {
		if protected(frontend.EnvKey) {
			return false, errors.New("key is endpoint-managed")
		}
		for _, binding := range frontend.Bindings {
			if protected(binding.EnvKey) {
				return false, errors.New("key is endpoint-managed")
			}
		}
	}
	if protected("VITE_API_URL") {
		return false, errors.New("key is endpoint-managed")
	}
	for _, action := range config.URLActions {
		if protected(action.Key) {
			return false, errors.New("key is URL-action-managed")
		}
	}
	if err := authorizeServiceRoot(config, *service); err != nil {
		return false, err
	}
	canonicalRoot, err := filepath.EvalSymlinks(service.RootDir)
	if err != nil {
		return false, errors.New("service root unavailable")
	}
	serviceRoot, err := os.OpenRoot(canonicalRoot)
	if err != nil {
		return false, errors.New("service root unavailable")
	}
	defer serviceRoot.Close()
	openedRoot, err := serviceRoot.Stat(".")
	canonicalInfo, statErr := os.Stat(canonicalRoot)
	if err != nil || statErr != nil || !os.SameFile(openedRoot, canonicalInfo) {
		return false, errors.New("service root changed while opening")
	}
	selected, err := filepath.Abs(path)
	if err != nil || !pathEqualOrWithin(canonicalRoot, selected) {
		return false, errors.New("selected file is outside service root")
	}
	relative, err := filepath.Rel(canonicalRoot, selected)
	if err != nil || filepath.IsAbs(relative) || relative == "." || relative == ".." || strings.HasPrefix(relative, ".."+string(os.PathSeparator)) {
		return false, errors.New("selected file is outside service root")
	}
	name := filepath.Base(relative)
	if name != ".env" && !strings.HasPrefix(name, ".env.") {
		return false, errors.New("selected file is not an environment file")
	}
	before, err := readReviewedEnvironmentFile(serviceRoot, relative)
	if err != nil {
		return false, err
	}
	data, err := parseEnvironmentTarget(before.data, key, value)
	if err != nil {
		return false, err
	}
	if bytes.Equal(before.data, data) {
		return false, nil
	}
	if !confirm(selected, key) {
		return false, nil
	}
	current, err := readReviewedEnvironmentFile(serviceRoot, relative)
	if err != nil || !os.SameFile(before.info, current.info) || !bytes.Equal(before.data, current.data) {
		return false, errors.New("environment file changed after review")
	}
	latest, err := SnapshotProject(projectID)
	if err != nil || latest == nil || latest.ConfigRevision != expectedRevision {
		return false, errors.New("project configuration changed after review")
	}
	var currentService *ServiceConfig
	for i := range latest.Config.Services {
		if latest.Config.Services[i].ServiceID == serviceID {
			currentService = &latest.Config.Services[i]
			break
		}
	}
	if currentService == nil || projectCanEditServiceLocked(latest, serviceID) != nil || authorizeServiceRoot(latest.Config, *currentService) != nil || filepath.Clean(currentService.RootDir) != filepath.Clean(service.RootDir) {
		return false, errors.New("service root changed after review")
	}
	currentRoot, err := filepath.EvalSymlinks(currentService.RootDir)
	if err != nil || filepath.Clean(currentRoot) != filepath.Clean(canonicalRoot) {
		return false, errors.New("service root changed after review")
	}
	currentOpened, err := serviceRoot.Stat(".")
	currentCanonical, statErr := os.Stat(canonicalRoot)
	if err != nil || statErr != nil || !os.SameFile(openedRoot, currentOpened) || !os.SameFile(currentOpened, currentCanonical) {
		return false, errors.New("service root changed after review")
	}
	if err := replaceReviewedEnvironmentFile(serviceRoot, relative, before, data); err != nil {
		return false, fmt.Errorf("replace environment file: %w", err)
	}
	return true, nil
}
