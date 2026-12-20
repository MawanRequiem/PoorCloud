package projects

import (
	"fmt"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/google/uuid"
	"localcloud/engine/core"
	"localcloud/engine/keyring"
)

type ServiceSecretWriteRequest struct {
	ProjectID   string              `json:"projectID"`
	ServiceID   string              `json:"serviceID"`
	EnvKey      string              `json:"envKey"`
	Value       string              `json:"value"`
	StorageMode keyring.StorageMode `json:"storageMode"`
}

type ServiceSecretRecord struct {
	ProjectID   string              `json:"projectID"`
	ServiceID   string              `json:"serviceID"`
	EnvKey      string              `json:"envKey"`
	ReferenceID string              `json:"referenceID"`
	StorageMode keyring.StorageMode `json:"storageMode"`
}

func serviceSecretNamespace(projectID, serviceID string) string {
	return "localcloud-project-" + projectID + "-service-" + serviceID
}

func SetServiceSecret(request ServiceSecretWriteRequest) (ServiceSecretRecord, error) {
	if request.ProjectID == "" || request.ServiceID == "" {
		return ServiceSecretRecord{}, fmt.Errorf("project and service IDs are required")
	}
	if err := validateServiceEnvironmentKey(request.EnvKey); err != nil {
		return ServiceSecretRecord{}, fmt.Errorf("invalid secret environment key: %w", err)
	}
	if request.Value == "" {
		return ServiceSecretRecord{}, fmt.Errorf("secret value cannot be empty")
	}
	switch request.StorageMode {
	case keyring.StorageModeSecure, keyring.StorageModeSession:
	default:
		return ServiceSecretRecord{}, fmt.Errorf("invalid secret storage mode %q", request.StorageMode)
	}

	token, err := AcquireProjectAdmission(request.ProjectID, "secret edit")
	if err != nil {
		return ServiceSecretRecord{}, err
	}
	defer token.Release()

	registry.mu.RLock()
	project := registry.projects[request.ProjectID]
	if project == nil {
		registry.mu.RUnlock()
		return ServiceSecretRecord{}, fmt.Errorf("project %s not found", request.ProjectID)
	}
	if err := projectCanEditServiceLocked(project, request.ServiceID); err != nil {
		registry.mu.RUnlock()
		return ServiceSecretRecord{}, err
	}
	registry.mu.RUnlock()

	namespace := serviceSecretNamespace(request.ProjectID, request.ServiceID)
	referenceID := uuid.NewString()
	var storageMode keyring.StorageMode
	if request.StorageMode == keyring.StorageModeSession {
		storageMode = keyring.StorageModeSession
		err = keyring.StoreSessionSecret(namespace, referenceID, request.Value)
	} else {
		storageMode, err = keyring.StoreSecret(namespace, referenceID, request.Value)
	}
	if err != nil {
		return ServiceSecretRecord{}, fmt.Errorf("store service secret: %w", err)
	}

	var previousReference string
	changeErr := changeProject(request.ProjectID, func(project *Project) error {
		for index := range project.Config.Services {
			service := &project.Config.Services[index]
			if service.ServiceID != request.ServiceID {
				continue
			}
			if service.SecretRefs == nil {
				service.SecretRefs = make(map[string]string)
			}
			previousReference = service.SecretRefs[request.EnvKey]
			service.SecretRefs[request.EnvKey] = referenceID
			return nil
		}
		return fmt.Errorf("service %s not found", request.ServiceID)
	})
	if changeErr != nil {
		_ = keyring.DeleteSecret(namespace, referenceID)
		return ServiceSecretRecord{}, changeErr
	}
	if previousReference != "" && previousReference != referenceID && !strings.HasPrefix(previousReference, "vault:") {
		_ = keyring.DeleteSecret(namespace, previousReference)
	}
	return ServiceSecretRecord{
		ProjectID: request.ProjectID, ServiceID: request.ServiceID, EnvKey: request.EnvKey,
		ReferenceID: referenceID, StorageMode: storageMode,
	}, nil
}

func projectCanEditServiceLocked(project *Project, serviceID string) error {
	if project.startupDone != nil || project.stopDone != nil {
		return fmt.Errorf("wait for the active lifecycle operation before changing service secrets")
	}
	if run := project.serviceRuns[serviceID]; run != nil && (run.status == "running" || run.status == "starting" || run.stopping) {
		return fmt.Errorf("stop service %s before changing its secrets", serviceID)
	}
	return nil
}

type ResolvedServiceSecrets struct {
	Env          map[string]string
	RedactValues []string
}

func ResolveServiceSecrets(projectID string, service ServiceConfig) (ResolvedServiceSecrets, error) {
	result := ResolvedServiceSecrets{Env: make(map[string]string, len(service.SecretRefs))}
	if len(service.SecretRefs) == 0 {
		return result, nil
	}
	namespace := serviceSecretNamespace(projectID, service.ServiceID)
	keys := make([]string, 0, len(service.SecretRefs))
	for envKey := range service.SecretRefs {
		keys = append(keys, envKey)
	}
	sort.Strings(keys)
	for _, envKey := range keys {
		if err := validateServiceEnvironmentKey(envKey); err != nil {
			return ResolvedServiceSecrets{}, fmt.Errorf("service %s secret %s: %w", service.ServiceID, envKey, err)
		}
		reference := service.SecretRefs[envKey]
		if id, ok := strings.CutPrefix(reference, "vault:"); ok {
			value, err := resolveVaultSecret(id, projectID, service.ServiceID, envKey)
			if err != nil {
				return ResolvedServiceSecrets{}, err
			}
			result.Env[envKey] = value
			result.RedactValues = append(result.RedactValues, value)
			continue
		}
		if _, err := uuid.Parse(reference); err != nil {
			return ResolvedServiceSecrets{}, fmt.Errorf("service %s secret %s has an invalid reference", service.ServiceID, envKey)
		}
		value, _, err := keyring.GetSecretWithMode(namespace, reference)
		if err != nil {
			return ResolvedServiceSecrets{}, fmt.Errorf("resolve service %s secret %s: %w", service.ServiceID, envKey, err)
		}
		result.Env[envKey] = value
		result.RedactValues = append(result.RedactValues, value)
	}
	return result, nil
}

// ParseEnvironmentImport accepts literal single-line assignments only. It
// never expands variables or treats the selected file as executable syntax.
func ParseEnvironmentImport(contents []byte) (map[string]string, error) {
	bindings := make(map[string]string)
	for i, line := range strings.Split(string(contents), "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(line, "\ufeff"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		if _, duplicate := bindings[key]; !ok || duplicate {
			return nil, fmt.Errorf("invalid or duplicate assignment on line %d", i+1)
		}
		if strings.HasPrefix(value, "'") || strings.HasPrefix(value, "\"") {
			if len(value) < 2 || value[len(value)-1] != value[0] {
				return nil, fmt.Errorf("unterminated value on line %d", i+1)
			}
			value = value[1 : len(value)-1]
		} else if strings.ContainsAny(value, " \t#") {
			return nil, fmt.Errorf("quote literal whitespace or # on line %d", i+1)
		}
		if strings.ContainsAny(value, "'$`\"\\\x00\r\n") {
			return nil, fmt.Errorf("unsupported value syntax on line %d", i+1)
		}
		bindings[key] = value
	}
	if err := core.ValidateEnvironment(bindings); err != nil {
		return nil, err
	}
	return bindings, nil
}

func serviceEnvironment(projectID string, service ServiceConfig, includeSecrets bool) (map[string]string, []string, error) {
	env := make(map[string]string, len(service.EnvBindings))
	merge := func(values map[string]string) {
		for key, value := range values {
			if runtime.GOOS == "windows" {
				key = strings.ToUpper(key)
			}
			env[key] = value
		}
	}
	if service.InheritEnvironment {
		global, err := core.LoadConfig()
		if err != nil {
			return nil, nil, err
		}
		if err := core.ValidateEnvironment(global.Environment); err != nil {
			return nil, nil, err
		}
		project, err := SnapshotProject(projectID)
		if err != nil {
			return nil, nil, err
		}
		merge(global.Environment)
		merge(project.Config.Environment)
	}
	merge(service.EnvBindings)
	if !includeSecrets {
		removeKeys := make([]string, 0, len(service.SecretRefs))
		for envKey := range service.SecretRefs {
			removeKeys = append(removeKeys, envKey)
			if runtime.GOOS == "windows" {
				envKey = strings.ToUpper(envKey)
			}
			delete(env, envKey)
		}
		sort.Strings(removeKeys)
		return env, removeKeys, nil
	}
	secrets, err := ResolveServiceSecrets(projectID, service)
	if err != nil {
		return nil, nil, err
	}
	merge(secrets.Env)
	return env, secrets.RedactValues, nil
}

func authorizeServiceRoot(config ProjectConfig, service ServiceConfig) error {
	authorized := append([]string(nil), config.AuthorizedRoots...)
	if config.Run.ProjectPath != "" {
		authorized = append(authorized, config.Run.ProjectPath)
	}
	candidate, err := filepath.EvalSymlinks(service.RootDir)
	if err != nil {
		return fmt.Errorf("resolve service %s root: %w", service.ServiceID, err)
	}
	for _, root := range authorized {
		if pathEqualOrWithin(root, candidate) {
			return nil
		}
	}
	return fmt.Errorf("service %s root is not authorized; select its folder explicitly", service.ServiceID)
}

func pathEqualOrWithin(root, candidate string) bool {
	root = strings.TrimSpace(root)
	candidate = strings.TrimSpace(candidate)
	if root == "" || candidate == "" {
		return false
	}
	relative, err := filepath.Rel(root, candidate)
	return err == nil && (relative == "." || filepath.IsLocal(relative))
}
