package projects

import (
	"errors"
	"strings"

	"localcloud/engine/core"
)

func savedEnvironmentAssignment(project *Project, serviceID, key string) (ServiceConfig, string, error) {
	if err := projectCanEditServiceLocked(project, serviceID); err != nil {
		return ServiceConfig{}, "", err
	}
	config := cloneProjectConfig(project.Config)
	service := findEnvironmentService(config.Services, serviceID)
	if service == nil {
		return ServiceConfig{}, "", errors.New("service not found")
	}
	value, ok := service.EnvBindings[key]
	if !ok {
		return ServiceConfig{}, "", errors.New("key is not a saved service binding")
	}
	if err := core.ValidateEnvironment(map[string]string{key: value}); err != nil {
		return ServiceConfig{}, "", err
	}
	if err := validateSavedEnvironmentKey(config, key); err != nil {
		return ServiceConfig{}, "", err
	}
	if err := authorizeServiceRoot(config, *service); err != nil {
		return ServiceConfig{}, "", err
	}
	return *service, value, nil
}

func findEnvironmentService(services []ServiceConfig, serviceID string) *ServiceConfig {
	for i := range services {
		if services[i].ServiceID == serviceID {
			return &services[i]
		}
	}
	return nil
}

func validateSavedEnvironmentKey(config ProjectConfig, key string) error {
	protected := func(candidate string) bool { return strings.EqualFold(candidate, key) }
	for _, service := range config.Services {
		for candidate := range service.SecretRefs {
			if protected(candidate) {
				return errors.New("key is protected by secret reference")
			}
		}
	}
	for candidate := range config.Environment {
		if protected(candidate) {
			return errors.New("key is protected by project environment")
		}
	}
	if validateEndpointBindingKey(key) != nil {
		return errors.New("key is reserved")
	}
	if endpointManagesKey(config, protected) {
		return errors.New("key is endpoint-managed")
	}
	for _, action := range config.URLActions {
		if protected(action.Key) {
			return errors.New("key is URL-action-managed")
		}
	}
	return nil
}

func endpointManagesKey(config ProjectConfig, matches func(string) bool) bool {
	if matches("VITE_API_URL") {
		return true
	}
	if endpoint := config.BackendEndpoint; endpoint != nil {
		if matches(endpoint.EndpointEnvKey) || bindingsManageKey(endpoint.Bindings, matches) {
			return true
		}
	}
	if frontend := config.Frontend; frontend != nil {
		if matches(frontend.EnvKey) || bindingsManageKey(frontend.Bindings, matches) {
			return true
		}
	}
	return false
}

func bindingsManageKey(bindings []EndpointBinding, matches func(string) bool) bool {
	for _, binding := range bindings {
		if matches(binding.EnvKey) {
			return true
		}
	}
	return false
}
