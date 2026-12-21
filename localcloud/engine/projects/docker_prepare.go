package projects

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
	"localcloud/engine/core"
)

// dockerPrepared is the reviewed input to engine-generated docker create, not
// an instruction to execute the original Compose files.
type dockerPrepared struct {
	Endpoint, Daemon, Image, Fingerprint string
	Command, Entrypoint                  []string
	Environment                          map[string]string
	Volumes                              []DockerVolumeMount `json:",omitempty"`
}

type DockerVolumeMount struct {
	Source   string `json:"source"`
	Target   string `json:"target"`
	ReadOnly bool   `json:"readOnly"`
}

// DockerReview exposes launch identity and argv, not environment values.
type DockerReview struct {
	ServiceID   string              `json:"serviceID"`
	Image       string              `json:"image"`
	Argv        []string            `json:"argv"`
	Fingerprint string              `json:"fingerprint"`
	Volumes     []DockerVolumeMount `json:"volumes,omitempty"`
}

func ReviewDockerService(ctx context.Context, cfg ServiceConfig, project ProjectConfig) (DockerReview, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if len(cfg.SecretRefs) != 0 {
		return DockerReview{}, errors.New("Docker hosting does not support vault references")
	}
	prepared, err := prepareDockerService(ctx, cfg, project)
	if err != nil {
		return DockerReview{}, err
	}
	return DockerReview{ServiceID: cfg.ServiceID, Image: prepared.Image, Argv: append(slices.Clone(prepared.Entrypoint), prepared.Command...), Fingerprint: prepared.Fingerprint, Volumes: prepared.Volumes}, nil
}

func prepareDockerService(ctx context.Context, cfg ServiceConfig, projectConfig ProjectConfig) (dockerPrepared, error) {
	return dockerRunner(dockerCommand).prepareService(ctx, cfg, projectConfig)
}

const maxComposeSource = 1 << 20

func readAuthorizedCompose(project ProjectConfig, path string, limit int) ([]byte, error) {
	if !filepath.IsAbs(path) || strings.ContainsAny(path, "\x00\r\n") || strings.HasPrefix(filepath.ToSlash(path), "//") {
		return nil, errors.New("Compose path must be an explicitly authorized absolute local file")
	}
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil || strings.HasPrefix(filepath.ToSlash(canonical), "//") {
		return nil, errors.New("cannot resolve authorized local Compose file")
	}
	roots := append(slices.Clone(project.AuthorizedRoots), project.Run.ProjectPath)
	for _, root := range roots {
		if !pathEqualOrWithin(root, canonical) {
			continue
		}
		relative, err := filepath.Rel(root, canonical)
		if err != nil {
			break
		}
		// Root confines the open even when a descendant symlink changes after
		// the canonical path check. Only regular, bounded files are accepted.
		dir, err := os.OpenRoot(root)
		if err != nil {
			return nil, errors.New("cannot open authorized Compose root")
		}
		defer dir.Close()
		info, err := dir.Stat(relative)
		if err != nil || !info.Mode().IsRegular() || info.Size() > int64(limit) {
			return nil, errors.New("Compose source must be a regular file within the size limit")
		}
		file, err := dir.Open(relative)
		if err != nil {
			return nil, errors.New("cannot open authorized Compose file")
		}
		defer file.Close()
		info, err = file.Stat()
		if err != nil || !info.Mode().IsRegular() {
			return nil, errors.New("Compose source must be a regular file")
		}
		data, err := io.ReadAll(io.LimitReader(file, int64(limit)+1))
		if err != nil || len(data) > limit {
			return nil, errors.New("Compose source exceeds the read limit")
		}
		return data, nil
	}
	return nil, errors.New("Compose file is outside authorized project roots")
}

var composeVariable = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*`)

// Only explicit editor bindings participate in interpolation. No ambient
// process environment, .env, defaults, shell expansion or secret resolution.
func composeInterpolate(value string, bindings map[string]string) (string, error) {
	var result strings.Builder
	for {
		before, rest, found := strings.Cut(value, "$")
		result.WriteString(before)
		if !found {
			return result.String(), nil
		}
		if strings.HasPrefix(rest, "$") {
			result.WriteByte('$')
			value = rest[1:]
			continue
		}
		name := composeVariable.FindString(rest)
		if strings.HasPrefix(rest, "{") {
			name = composeVariable.FindString(rest[1:])
			if name == "" || !strings.HasPrefix(rest[1+len(name):], "}") {
				return "", errors.New("unsupported Compose interpolation expression; use an explicit editor variable or $$")
			}
			value = rest[len(name)+2:]
		} else if name != "" {
			value = rest[len(name):]
		} else {
			return "", errors.New("unsupported Compose interpolation; use $$ for a literal dollar")
		}
		binding, ok := bindings[name]
		if !ok {
			return "", errors.New("unresolved Compose interpolation; supply explicit public editor variables")
		}
		result.WriteString(binding)
		if result.Len() > maxComposeSource {
			return "", errors.New("expanded Compose source exceeds size limit")
		}
	}
}

// Decode YAML into a restricted JSON-compatible tree; aliases, custom tags,
// duplicate keys and non-string map keys are rejected before Compose sees it.
func composeJSONNode(node *yaml.Node, bindings map[string]string, depth int, budget *int) (any, error) {
	*budget -= 1
	if depth > 32 || *budget < 0 {
		return nil, errors.New("Compose YAML exceeds structural limit")
	}
	if node.Anchor != "" || node.Kind == yaml.AliasNode {
		return nil, errors.New("Compose YAML anchors and aliases are unsupported")
	}
	switch node.Kind {
	case yaml.MappingNode:
		if node.Tag != "!!map" {
			break
		}
		m := make(map[string]any, len(node.Content)/2)
		for i := 0; i < len(node.Content); i += 2 {
			key := node.Content[i]
			if key.Kind != yaml.ScalarNode || key.Tag != "!!str" || key.Anchor != "" || strings.ContainsAny(key.Value, "$\x00\r\n") {
				return nil, errors.New("unsupported Compose YAML mapping key or anchor")
			}
			if _, ok := m[key.Value]; ok {
				return nil, errors.New("duplicate Compose YAML key")
			}
			value, err := composeJSONNode(node.Content[i+1], bindings, depth+1, budget)
			if err != nil {
				return nil, err
			}
			m[key.Value] = value
		}
		return m, nil
	case yaml.SequenceNode:
		if node.Tag != "!!seq" {
			break
		}
		list := make([]any, len(node.Content))
		for i, child := range node.Content {
			value, err := composeJSONNode(child, bindings, depth+1, budget)
			if err != nil {
				return nil, err
			}
			list[i] = value
		}
		return list, nil
	case yaml.ScalarNode:
		switch node.Tag {
		case "!!str":
			value, err := composeInterpolate(node.Value, bindings)
			if err != nil {
				return nil, err
			}
			*budget -= len(value) / 64
			if *budget < 0 {
				return nil, errors.New("expanded Compose YAML exceeds size limit")
			}
			return value, nil
		case "!!null":
			return nil, nil
		case "!!bool", "!!int", "!!float":
			var value any
			if err := node.Decode(&value); err != nil {
				return nil, errors.New("invalid Compose YAML scalar")
			}
			return value, nil
		}
	}
	return nil, errors.New("unsupported Compose YAML tag or node")
}

func composePublicEnvironment(value any, cfg ServiceConfig) (map[string]string, error) {
	out := map[string]string{}
	switch env := value.(type) {
	case nil:
	case map[string]any:
		for key, raw := range env {
			text, ok := raw.(string)
			if !ok {
				return nil, errors.New("Compose environment values must be explicit strings; implicit environment is unsupported")
			}
			out[key] = text
		}
	case []any:
		for _, raw := range env {
			text, ok := raw.(string)
			key, val, assigned := strings.Cut(text, "=")
			if !ok || !assigned {
				return nil, errors.New("Compose environment requires explicit KEY=value entries")
			}
			if _, duplicate := out[key]; duplicate {
				return nil, errors.New("duplicate Compose environment entry")
			}
			out[key] = val
		}
	default:
		return nil, errors.New("unsupported Compose environment format")
	}
	if err := core.ValidateEnvironment(out); err != nil {
		return nil, errors.New("Compose environment contains reserved or invalid public keys/values")
	}
	for key, value := range out {
		if strings.ContainsAny(value, "\r\n") {
			return nil, errors.New("multiline Compose environment values are unsupported")
		}
		for secret := range cfg.SecretRefs {
			if strings.EqualFold(key, secret) {
				return nil, errors.New("Compose environment conflicts with an owned secret reference")
			}
		}
	}
	return out, nil
}

// No unknown service field reaches config: even unselected services can cause
// file reads (env_file, extends, build contexts) as part of normalization.
func composeSource(data []byte, cfg ServiceConfig, bindings map[string]string) ([]byte, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var document, extra yaml.Node
	if err := dec.Decode(&document); err != nil || len(document.Content) != 1 {
		return nil, errors.New("invalid Compose YAML document")
	}
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, errors.New("Compose file must contain exactly one YAML document")
	}
	budget := 16384
	value, err := composeJSONNode(document.Content[0], bindings, 0, &budget)
	if err != nil {
		return nil, err
	}
	model, ok := value.(map[string]any)
	if !ok {
		return nil, errors.New("Compose document must be a mapping")
	}
	for key, value := range model {
		switch key {
		case "services":
		case "volumes":
			volumes, ok := value.(map[string]any)
			if !ok || len(volumes) > 32 {
				return nil, errors.New("invalid Compose volumes")
			}
			for name, raw := range volumes {
				fields, ok := raw.(map[string]any)
				if !composeServiceName.MatchString(name) || raw != nil && (!ok || len(fields) != 0) {
					return nil, errors.New("Compose volumes must be app-owned local volumes without options")
				}
			}
		case "version":
			if _, ok := value.(string); !ok {
				return nil, errors.New("invalid Compose version")
			}
			delete(model, key)
		default:
			return nil, fmt.Errorf("unsupported Compose top-level field %q", key)
		}
	}
	services, ok := model["services"].(map[string]any)
	if !ok || len(services) == 0 || len(services) > 64 {
		return nil, errors.New("Compose services must be a nonempty bounded mapping")
	}
	for name, raw := range services {
		if !composeServiceName.MatchString(name) {
			return nil, errors.New("invalid Compose service name")
		}
		service, ok := raw.(map[string]any)
		if !ok {
			return nil, errors.New("Compose service must be a mapping")
		}
		for key, value := range service {
			switch key {
			case "image":
				image, ok := value.(string)
				if !ok || !validComposeImage(image) {
					return nil, errors.New("invalid Compose image reference")
				}
			case "ports", "command", "entrypoint":
			case "volumes":
				mounts, ok := value.([]any)
				if !ok || len(mounts) > 32 {
					return nil, errors.New("invalid Compose volumes")
				}
				for _, raw := range mounts {
					text, ok := raw.(string)
					parts := strings.Split(text, ":")
					if !ok || len(parts) < 2 || len(parts) > 3 || !validDockerVolumeMount(parts[0], parts[1]) || len(parts) == 3 && parts[2] != "ro" && parts[2] != "rw" {
						return nil, errors.New("Compose volumes require named volume:container-path[:ro|rw]; host mounts are not supported")
					}
				}
			case "environment":
				env, err := composePublicEnvironment(value, cfg)
				if err != nil {
					return nil, err
				}
				service[key] = env
			case "pull_policy":
				if value != "never" {
					return nil, errors.New("Compose pull_policy must be never; image pulls must be explicit")
				}
			case "restart":
				if value != "no" {
					return nil, errors.New("Compose restart must be no; LocalCloud owns lifecycle")
				}
			default:
				return nil, fmt.Errorf("unsupported Compose service field %q", key)
			}
		}
	}
	encoded, err := json.Marshal(model)
	if err != nil || len(encoded) > maxComposeSource {
		return nil, errors.New("Compose snapshot exceeds size or format limit")
	}
	return encoded, nil
}

var composeServiceName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
var composeImageID = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)

func validComposeImage(image string) bool {
	return image != "" && len(image) <= 512 && !strings.HasPrefix(image, "-") && !strings.ContainsAny(image, " \t\r\n\x00$")
}

// Normalized output is another trust boundary. Do not silently discard fields
// from new Compose versions or unsupported normalized service settings.
func composeReviewModel(data []byte, cfg ServiceConfig, project ProjectConfig) (string, []string, []string, map[string]string, error) {
	var model map[string]json.RawMessage
	if err := json.Unmarshal(data, &model); err != nil {
		return "", nil, nil, nil, errors.New("invalid normalized Compose model")
	}
	for key, value := range model {
		switch key {
		case "name":
			var name string
			if json.Unmarshal(value, &name) != nil || name != "poorcloud-review" {
				return "", nil, nil, nil, errors.New("unexpected normalized Compose project name")
			}
		case "services", "volumes":
		case "networks":
			var networks map[string]map[string]json.RawMessage
			if json.Unmarshal(value, &networks) != nil || len(networks) != 1 || networks["default"] == nil {
				return "", nil, nil, nil, errors.New("unsupported normalized Compose networks")
			}
			for k, v := range networks["default"] {
				if !(k == "name" && string(v) == `"poorcloud-review_default"`) && !(k == "ipam" && string(v) == `{}`) {
					return "", nil, nil, nil, errors.New("unsupported normalized Compose networks settings")
				}
			}
		default:
			return "", nil, nil, nil, fmt.Errorf("unsupported normalized Compose field %q", key)
		}
	}
	var services map[string]map[string]json.RawMessage
	if json.Unmarshal(model["services"], &services) != nil || len(services) > 64 || services[cfg.Docker.SelectedService] == nil {
		return "", nil, nil, nil, errors.New("selected Compose service is missing from normalized model")
	}
	var image string
	var command, entrypoint []string
	var environment map[string]string
	for name, fields := range services {
		if !composeServiceName.MatchString(name) || fields == nil {
			return "", nil, nil, nil, errors.New("invalid normalized Compose service")
		}
		selected := name == cfg.Docker.SelectedService
		var declared *ServiceConfig
		if selected {
			declared = &cfg
		} else {
			for i := range project.Services {
				other := &project.Services[i]
				if other.Docker != nil && other.Docker.SelectedService == name && slices.Equal(other.Docker.AuthorizedComposePaths, cfg.Docker.AuthorizedComposePaths) {
					declared = other
					break
				}
			}
		}
		var localImage string
		var localCommand, localEntrypoint []string
		var localEnvironment map[string]string
		for key, value := range fields {
			valid := true
			switch key {
			case "image":
				valid = json.Unmarshal(value, &localImage) == nil && validComposeImage(localImage)
			case "command":
				valid = json.Unmarshal(value, &localCommand) == nil && validComposeArgv(localCommand)
			case "entrypoint":
				valid = json.Unmarshal(value, &localEntrypoint) == nil && validComposeArgv(localEntrypoint)
			case "environment":
				var env any
				if json.Unmarshal(value, &env) != nil {
					valid = false
				} else {
					target := cfg
					if declared != nil {
						target = *declared
					}
					localEnvironment, _ = composePublicEnvironment(env, target)
					valid = localEnvironment != nil
				}
			case "ports":
				valid = composeReviewPorts(value, declared)
			case "volumes":
				_, err := normalizedDockerVolumes(model["volumes"], value)
				valid = err == nil
			case "networks":
				var network map[string]json.RawMessage
				valid = json.Unmarshal(value, &network) == nil && len(network) == 1 && string(network["default"]) == "null"
			case "pull_policy":
				valid = string(value) == `"never"`
			case "restart":
				valid = string(value) == `"no"`
			default:
				return "", nil, nil, nil, fmt.Errorf("unsupported normalized Compose service field %q", key)
			}
			if !valid {
				return "", nil, nil, nil, fmt.Errorf("unsupported normalized Compose service %s settings", key)
			}
		}
		if localImage == "" {
			return "", nil, nil, nil, errors.New("Compose services require a local image; build explicitly before selecting the image")
		}
		if selected {
			image, command, entrypoint, environment = localImage, localCommand, localEntrypoint, localEnvironment
		}
	}
	return image, command, entrypoint, environment, nil
}

func validDockerVolumeMount(source, target string) bool {
	return composeServiceName.MatchString(source) && strings.HasPrefix(target, "/") && target != "/" && path.Clean(target) == target && len(target) <= 512 && !strings.ContainsAny(target, ",:\\\"\x00\r\n")
}

func normalizedDockerVolumes(definitions, mounts json.RawMessage) ([]DockerVolumeMount, error) {
	var declared map[string]map[string]json.RawMessage
	if definitions != nil && (json.Unmarshal(definitions, &declared) != nil || len(declared) > 32) {
		return nil, errors.New("invalid normalized Docker volumes")
	}
	for name, fields := range declared {
		if !composeServiceName.MatchString(name) || len(fields) != 1 || string(fields["name"]) != `"poorcloud-review_`+name+`"` {
			return nil, errors.New("external or customized Docker volumes are unsupported")
		}
	}
	var raw []map[string]json.RawMessage
	if mounts != nil && (json.Unmarshal(mounts, &raw) != nil || len(raw) > 32) {
		return nil, errors.New("invalid normalized volume mounts")
	}
	var result []DockerVolumeMount
	seen := map[string]bool{}
	for _, fields := range raw {
		var m DockerVolumeMount
		if string(fields["type"]) != `"volume"` || json.Unmarshal(fields["source"], &m.Source) != nil || json.Unmarshal(fields["target"], &m.Target) != nil || declared[m.Source] == nil || !validDockerVolumeMount(m.Source, m.Target) || seen[m.Target] {
			return nil, errors.New("invalid named volume mount")
		}
		for key, value := range fields {
			switch key {
			case "type", "source", "target":
			case "read_only":
				if json.Unmarshal(value, &m.ReadOnly) != nil {
					return nil, errors.New("invalid volume access mode")
				}
			case "volume":
				if string(value) != "{}" {
					return nil, errors.New("volume options unsupported")
				}
			default:
				return nil, errors.New("unsupported volume mount option")
			}
		}
		seen[m.Target] = true
		result = append(result, m)
	}
	slices.SortFunc(result, func(a, b DockerVolumeMount) int { return strings.Compare(a.Target, b.Target) })
	return result, nil
}

func composeReviewPorts(value json.RawMessage, declared *ServiceConfig) bool {
	var ports []map[string]json.RawMessage
	if json.Unmarshal(value, &ports) != nil || len(ports) > 1 {
		return false
	}
	for _, port := range ports {
		for key := range port {
			switch key {
			case "mode", "host_ip", "target", "published", "protocol":
			default:
				return false
			}
		}
		var target int
		var published string
		if json.Unmarshal(port["target"], &target) != nil || json.Unmarshal(port["published"], &published) != nil {
			return false
		}
		hostPort, err := strconv.Atoi(published)
		if err != nil || strconv.Itoa(hostPort) != published || target < 1 || target > 65535 || hostPort < 1 || hostPort > 65535 || string(port["host_ip"]) != `"127.0.0.1"` || string(port["protocol"]) != `"tcp"` || (port["mode"] != nil && string(port["mode"]) != `"ingress"`) {
			return false
		}
		if declared == nil || hostPort != declared.Port || target != declared.Docker.DeclaredContainerPort {
			return false
		}
	}
	return true
}

func validComposeArgv(args []string) bool {
	if len(args) > 256 {
		return false
	}
	for _, arg := range args {
		if len(arg) > 64<<10 || strings.ContainsRune(arg, 0) {
			return false
		}
	}
	return true
}

func (run dockerRunner) prepareService(ctx context.Context, cfg ServiceConfig, project ProjectConfig) (dockerPrepared, error) {
	var result dockerPrepared
	if cfg.Docker == nil || !composeServiceName.MatchString(cfg.Docker.SelectedService) || len(cfg.Docker.AuthorizedComposePaths) == 0 || len(cfg.Docker.AuthorizedComposePaths) > 8 {
		return result, errors.New("select a Compose service and one to eight explicit local Compose files")
	}
	if cfg.Docker.DeclaredContainerPort < 1 || cfg.Docker.DeclaredContainerPort > 65535 || cfg.Port < 1 || cfg.Port > 65535 {
		return result, errors.New("Docker service requires valid declared container and host ports")
	}
	if len(cfg.Docker.WritableMountSubpaths) != 0 {
		return result, errors.New("Docker bind mounts are unsupported by image-only preparation")
	}
	for _, other := range project.Services {
		if other.ServiceID != cfg.ServiceID && other.Docker != nil && other.Docker.SelectedService == cfg.Docker.SelectedService && slices.Equal(other.Docker.AuthorizedComposePaths, cfg.Docker.AuthorizedComposePaths) {
			return result, errors.New("Compose service is selected by more than one LocalCloud service")
		}
	}
	if err := authorizeServiceRoot(project, cfg); err != nil {
		return result, err
	}
	if err := core.ValidateEnvironment(cfg.EnvBindings); err != nil {
		return result, errors.New("invalid public editor environment bindings")
	}
	bindings := make(map[string]string, len(cfg.EnvBindings))
	for key, value := range cfg.EnvBindings {
		secretKey := false
		for secret := range cfg.SecretRefs {
			if strings.EqualFold(key, secret) {
				secretKey = true
				break
			}
		}
		if !secretKey {
			bindings[key] = value
		}
	}
	// Copy every authorized source into a private, already-interpolated JSON
	// snapshot. Compose never receives user files and cannot re-read a changed
	// source or discover file-backed features removed by preflight validation.
	dir, err := os.MkdirTemp("", "poorcloud-compose-")
	if err != nil {
		return result, errors.New("cannot create private Compose review directory")
	}
	defer os.RemoveAll(dir)
	envPath := filepath.Join(dir, "empty.env")
	if err := os.WriteFile(envPath, nil, 0600); err != nil {
		return result, errors.New("cannot create empty Compose environment file")
	}
	args := []string{"compose", "--env-file", envPath, "--project-directory", dir, "--project-name", "poorcloud-review"}
	remaining := maxComposeSource
	for i, path := range cfg.Docker.AuthorizedComposePaths {
		data, err := readAuthorizedCompose(project, path, remaining)
		if err != nil {
			return result, err
		}
		remaining -= len(data)
		snapshot, err := composeSource(data, cfg, bindings)
		if err != nil {
			return result, err
		}
		file := filepath.Join(dir, fmt.Sprintf("compose-%d.json", i))
		if err := os.WriteFile(file, snapshot, 0600); err != nil {
			return result, errors.New("cannot write private Compose review snapshot")
		}
		args = append(args, "-f", file)
	}
	result.Endpoint, err = run.endpoint(ctx)
	if err != nil {
		return result, err
	}
	if host := os.Getenv("DOCKER_HOST"); host != "" && host != result.Endpoint {
		return result, errors.New("inherited DOCKER_HOST does not match the selected local Docker endpoint")
	}
	if contextName := os.Getenv("DOCKER_CONTEXT"); contextName != "" {
		data, err := run(ctx, "context", "inspect", "--format", "{{.Endpoints.docker.Host}}", "--", contextName)
		if err != nil || strings.TrimSpace(string(data)) != result.Endpoint {
			return result, errors.New("inherited DOCKER_CONTEXT does not match the selected local Docker endpoint")
		}
	}
	result.Daemon, err = run.daemonIdentity(ctx, result.Endpoint)
	if err != nil {
		return result, err
	}
	version, err := run(ctx, "--host", result.Endpoint, "compose", "version", "--short")
	if err != nil {
		return result, err
	}
	major, _, _ := strings.Cut(strings.TrimPrefix(strings.TrimSpace(string(version)), "v"), ".")
	if major != "2" && major != "5" {
		return result, errors.New("unsupported Compose version; expected Compose v2 or v5 with JSON config")
	}
	args = append(args, "config", "--format", "json", "--no-interpolate", "--no-env-resolution")
	data, err := run(ctx, append([]string{"--host", result.Endpoint}, args...)...)
	if err != nil {
		return result, fmt.Errorf("Compose normalization failed: %w", err)
	}
	normalizedData := data
	image, command, entrypoint, environment, err := composeReviewModel(data, cfg, project)
	if err != nil {
		return result, err
	}
	data, err = run(ctx, "--host", result.Endpoint, "image", "inspect", "--", image)
	if err != nil {
		return result, fmt.Errorf("selected image is unavailable locally; pull or build explicitly, then retry: %w", err)
	}
	var images []struct {
		ID     string `json:"Id"`
		Config *struct {
			Cmd, Entrypoint []string
			Volumes         map[string]json.RawMessage
		}
	}
	if json.Unmarshal(data, &images) != nil || len(images) != 1 || !composeImageID.MatchString(images[0].ID) || images[0].Config == nil {
		return result, errors.New("Docker image inspect did not return an immutable local image identity")
	}
	inspected := images[0].Config
	var normalized struct {
		Volumes  json.RawMessage
		Services map[string]struct{ Volumes json.RawMessage }
	}
	// The prior policy parser has already validated the normalized service keys.
	if err := json.Unmarshal(normalizedData, &normalized); err != nil {
		return result, err
	}
	result.Volumes, err = normalizedDockerVolumes(normalized.Volumes, normalized.Services[cfg.Docker.SelectedService].Volumes)
	if err != nil {
		return result, err
	}
	for target := range inspected.Volumes {
		if !slices.ContainsFunc(result.Volumes, func(m DockerVolumeMount) bool { return m.Target == target }) {
			return result, errors.New("image declares a volume without an explicit named Compose volume")
		}
	}
	if command == nil && entrypoint == nil {
		command = inspected.Cmd
	}
	if entrypoint == nil {
		entrypoint = inspected.Entrypoint
	}
	if !validComposeArgv(command) || !validComposeArgv(entrypoint) || (len(command) == 0 && len(entrypoint) == 0) {
		return result, errors.New("Docker image has invalid or empty effective command")
	}
	if (len(entrypoint) > 0 && entrypoint[0] == "") || (len(entrypoint) == 0 && command[0] == "") {
		return result, errors.New("Docker image has an empty executable")
	}
	daemon, err := run.daemonIdentity(ctx, result.Endpoint)
	if err != nil {
		return result, err
	}
	if daemon != result.Daemon {
		return result, errors.New("local Docker daemon changed during preparation; retry review")
	}
	result.Image = images[0].ID
	result.Command, result.Entrypoint, result.Environment = command, entrypoint, environment
	identity, err := json.Marshal(struct {
		Reviewed                   dockerPrepared
		Service, Selected          string
		Port, ContainerPort        int
		MemoryMB                   int64
		CPUCores                   float64
		PublicBindings, SecretRefs map[string]string
		InheritEnvironment         bool
	}{result, cfg.ServiceID, cfg.Docker.SelectedService, cfg.Port, cfg.Docker.DeclaredContainerPort, cfg.MemoryMB, cfg.CPUCores, bindings, cfg.SecretRefs, cfg.InheritEnvironment})
	if err != nil {
		return dockerPrepared{}, errors.New("cannot fingerprint reviewed Docker service")
	}
	result.Fingerprint = fmt.Sprintf("%x", sha256.Sum256(identity))
	return result, nil
}
