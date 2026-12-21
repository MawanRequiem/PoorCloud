package projects

import (
	"fmt"
	"math"
	"net"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"

	"localcloud/engine/core"
	"localcloud/engine/gateway"
	"localcloud/engine/keyring"
	"localcloud/engine/process"
	"localcloud/engine/vercel"

	"github.com/google/uuid"
)

type PublishingMode string

const (
	PublishingModeOff       PublishingMode = "off"
	PublishingModeTemporary PublishingMode = "temporary"
	PublishingModeNamed     PublishingMode = "named"
)

type FrontendTarget string

const (
	FrontendTargetPreview    FrontendTarget = "preview"
	FrontendTargetProduction FrontendTarget = "production"
)

type FrontendRequestMode string

const (
	FrontendRequestModeBrowser FrontendRequestMode = "browser"
	FrontendRequestModeServer  FrontendRequestMode = "server"
)

type PublicationTarget string

const (
	PublicationTargetSite PublicationTarget = "site"
	PublicationTargetAPI  PublicationTarget = "api"
)

type EndpointConsumer string

const (
	EndpointConsumerBrowser EndpointConsumer = "browser"
	EndpointConsumerServer  EndpointConsumer = "server"
)

type EndpointBinding struct {
	Consumer EndpointConsumer `json:"consumer"`
	EnvKey   string           `json:"envKey"`
}

type HealthConfig struct {
	Path           string `json:"path"`           // relative path, default /
	ExpectedStatus int    `json:"expectedStatus"` // default 200
	StartupSeconds int    `json:"startupSeconds"` // default 45, bounded 5..300
}

func DefaultHealthConfig() HealthConfig {
	return HealthConfig{
		Path:           "/",
		ExpectedStatus: 200,
		StartupSeconds: 45,
	}
}

func (h *HealthConfig) NormalizeAndValidate() error {
	if h.Path == "" {
		h.Path = "/"
	}
	// Check that path does not contain scheme or host
	if strings.Contains(h.Path, "://") || strings.HasPrefix(h.Path, "//") {
		return fmt.Errorf("health path must be a relative URL path, got: %s", h.Path)
	}
	u, err := url.Parse(h.Path)
	if err != nil {
		return fmt.Errorf("invalid health path: %w", err)
	}
	if u.Host != "" || u.Scheme != "" {
		return fmt.Errorf("health path must not include host or scheme: %s", h.Path)
	}
	if !strings.HasPrefix(h.Path, "/") {
		h.Path = "/" + h.Path
	}

	if h.ExpectedStatus == 0 {
		h.ExpectedStatus = 200
	} else if h.ExpectedStatus < 100 || h.ExpectedStatus > 599 {
		return fmt.Errorf("expectedStatus must be between 100 and 599, got %d", h.ExpectedStatus)
	}

	if h.StartupSeconds == 0 {
		h.StartupSeconds = 45
	} else if h.StartupSeconds < 5 || h.StartupSeconds > 300 {
		return fmt.Errorf("startupSeconds must be between 5 and 300, got %d", h.StartupSeconds)
	}

	return nil
}

type PublishingConfig struct {
	Mode         PublishingMode    `json:"mode"` // off | temporary | named
	Target       PublicationTarget `json:"target,omitempty"`
	RequiresSSE  bool              `json:"requiresSSE,omitempty"`
	ConnectionID string            `json:"connectionID,omitempty"`
	AccountID    string            `json:"accountID,omitempty"`
	ZoneID       string            `json:"zoneID,omitempty"`
	Hostname     string            `json:"hostname,omitempty"`
	TunnelID     string            `json:"tunnelID,omitempty"`
	DNSRecordID  string            `json:"dnsRecordID,omitempty"`
	OwnedTunnel  bool              `json:"ownedTunnel"`
	OwnedDNS     bool              `json:"ownedDNS"`
}

func DefaultPublishingConfig() PublishingConfig {
	return PublishingConfig{
		Mode:   PublishingModeOff,
		Target: PublicationTargetSite,
	}
}

var validHostnameRegex = regexp.MustCompile(`^([a-zA-Z0-9]([a-zA-Z0-9\-]{0,61}[a-zA-Z0-9])?\.)+[a-zA-Z]{2,}$`)

func (p *PublishingConfig) NormalizeAndValidate() error {
	if p.RequiresSSE && p.Mode == PublishingModeTemporary {
		return fmt.Errorf("SSE is unsupported on Cloudflare Quick Tunnels; select named publishing")
	}
	switch p.Mode {
	case "":
		p.Mode = PublishingModeOff
	case PublishingModeOff, PublishingModeTemporary:
		// valid
	case PublishingModeNamed:
		p.ConnectionID = strings.TrimSpace(p.ConnectionID)
		if p.ConnectionID == "" {
			return fmt.Errorf("named publishing requires a Cloudflare connection")
		}
		if err := keyring.ValidateIdentifier(p.ConnectionID); err != nil {
			return fmt.Errorf("invalid Cloudflare connection ID: %w", err)
		}
		p.Hostname = strings.TrimSpace(strings.ToLower(p.Hostname))
		if strings.Contains(p.Hostname, "://") || strings.Contains(p.Hostname, "/") || strings.Contains(p.Hostname, "*") {
			return fmt.Errorf("invalid named tunnel hostname (no scheme, path, or wildcards allowed): %s", p.Hostname)
		}
		if !validHostnameRegex.MatchString(p.Hostname) {
			return fmt.Errorf("invalid hostname format for named tunnel: %s", p.Hostname)
		}
	default:
		return fmt.Errorf("unknown publishing mode: %s (must be off, temporary, or named)", p.Mode)
	}
	switch p.Target {
	case "":
		p.Target = PublicationTargetSite
	case PublicationTargetSite, PublicationTargetAPI:
		// valid
	default:
		return fmt.Errorf("unknown publication target: %s (must be site or api)", p.Target)
	}
	return nil
}

type FrontendConfig struct {
	ConnectionID string              `json:"connectionID"`
	ProjectID    string              `json:"projectID"` // Vercel project ID, not local UUID
	TeamID       string              `json:"teamID,omitempty"`
	Target       FrontendTarget      `json:"target"` // preview | production
	Branch       string              `json:"branch,omitempty"`
	EnvKey       string              `json:"envKey"`
	RequestMode  FrontendRequestMode `json:"requestMode"` // browser | server
	Bindings     []EndpointBinding   `json:"bindings,omitempty"`
	Origin       string              `json:"origin,omitempty"`
	AutoSync     bool                `json:"autoSync"` // false initially
}

var validEnvKeyRegex = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func (f *FrontendConfig) NormalizeAndValidate() error {
	return f.normalizeAndValidate(false)
}

func (f *FrontendConfig) normalizeAndValidate(allowNewStaticProject bool) error {
	if f == nil {
		return nil
	}
	f.ConnectionID = strings.TrimSpace(f.ConnectionID)
	if f.ConnectionID == "" {
		return fmt.Errorf("frontend connectionID is required")
	}
	if err := keyring.ValidateIdentifier(f.ConnectionID); err != nil {
		return fmt.Errorf("invalid frontend connectionID: %w", err)
	}
	f.ProjectID = strings.TrimSpace(f.ProjectID)
	if f.ProjectID == "" && !allowNewStaticProject {
		return fmt.Errorf("frontend projectID is required")
	}

	switch f.Target {
	case FrontendTargetPreview, FrontendTargetProduction:
		// valid
	default:
		return fmt.Errorf("invalid frontend target %q (must be preview or production)", f.Target)
	}

	legacyConsumer := EndpointConsumer(f.RequestMode)
	if legacyConsumer == "" {
		legacyConsumer = EndpointConsumerBrowser
	}
	if err := normalizeEndpointBindings(&f.Bindings, f.EnvKey, legacyConsumer, "frontend"); err != nil {
		return err
	}
	if key, ok := f.BindingFor(legacyConsumer); ok {
		f.EnvKey = key
		f.RequestMode = FrontendRequestMode(legacyConsumer)
	} else if key, ok := f.BindingFor(EndpointConsumerBrowser); ok {
		f.EnvKey = key
		f.RequestMode = FrontendRequestModeBrowser
	}

	return nil
}

func (f *FrontendConfig) BindingFor(consumer EndpointConsumer) (string, bool) {
	if f == nil {
		return "", false
	}
	for _, binding := range f.Bindings {
		if binding.Consumer == consumer {
			return binding.EnvKey, true
		}
	}
	return "", false
}

func normalizeEndpointBindings(bindings *[]EndpointBinding, legacyKey string, legacyConsumer EndpointConsumer, label string) error {
	legacyKey = strings.TrimSpace(legacyKey)
	if len(*bindings) == 0 {
		if legacyKey == "" {
			return fmt.Errorf("%s requires at least one endpoint binding", label)
		}
		*bindings = []EndpointBinding{{Consumer: legacyConsumer, EnvKey: legacyKey}}
	}
	seenConsumers := make(map[EndpointConsumer]string, len(*bindings))
	seenKeys := make(map[string]struct{}, len(*bindings))
	for index := range *bindings {
		binding := &(*bindings)[index]
		binding.EnvKey = strings.TrimSpace(binding.EnvKey)
		switch binding.Consumer {
		case EndpointConsumerBrowser, EndpointConsumerServer:
			// valid
		default:
			return fmt.Errorf("%s endpoint binding has invalid consumer %q", label, binding.Consumer)
		}
		if err := validateEndpointBindingKey(binding.EnvKey); err != nil {
			return fmt.Errorf("%s endpoint binding: %w", label, err)
		}
		if previous, exists := seenConsumers[binding.Consumer]; exists {
			return fmt.Errorf("%s has multiple %s endpoint bindings (%s and %s)", label, binding.Consumer, previous, binding.EnvKey)
		}
		seenConsumers[binding.Consumer] = binding.EnvKey
		upperKey := strings.ToUpper(binding.EnvKey)
		if _, exists := seenKeys[upperKey]; exists {
			return fmt.Errorf("%s has duplicate endpoint binding key %s", label, binding.EnvKey)
		}
		seenKeys[upperKey] = struct{}{}
	}
	if legacyKey != "" {
		current, exists := seenConsumers[legacyConsumer]
		if !exists || !strings.EqualFold(current, legacyKey) {
			return fmt.Errorf("%s legacy endpoint binding conflicts with bindings", label)
		}
	}
	return nil
}

func validateEndpointBindingKey(key string) error {
	if key == "" {
		return fmt.Errorf("environment key is required")
	}
	if !validEnvKeyRegex.MatchString(key) {
		return fmt.Errorf("environment key format is invalid: %s", key)
	}
	upperKey := strings.ToUpper(key)
	if upperKey == "HOST" || upperKey == "PORT" {
		return fmt.Errorf("environment key %q is reserved for the listener", key)
	}
	for _, prefix := range []string{"CLOUDFLARE_", "CF_API_", "VERCEL_", "GITHUB_TOKEN"} {
		if strings.HasPrefix(upperKey, prefix) {
			return fmt.Errorf("environment key %q is reserved for provider credentials", key)
		}
	}
	return nil
}

// --- Section 2.1: Service configuration ---

// ServiceRole defines whether a service is a standalone web service, frontend, or backend.
type ServiceRole string

const (
	ServiceRoleWeb      ServiceRole = "web"
	ServiceRoleFrontend ServiceRole = "frontend"
	ServiceRoleBackend  ServiceRole = "backend"
)

// RuntimeKind distinguishes native execution from Docker.
type RuntimeKind string

const (
	RuntimeKindNative RuntimeKind = "native"
	RuntimeKindDocker RuntimeKind = "docker"
)

// ServiceRuntime identifies the language/runtime for the service.
type ServiceRuntime string

const (
	ServiceRuntimeNode   ServiceRuntime = "node"
	ServiceRuntimeBun    ServiceRuntime = "bun"
	ServiceRuntimePHP    ServiceRuntime = "php"
	ServiceRuntimePython ServiceRuntime = "python"
	ServiceRuntimeGo     ServiceRuntime = "go"
	ServiceRuntimeCustom ServiceRuntime = "custom"
)

// PreviewKind distinguishes static file serving from a running preview command.
type PreviewKind string

const (
	PreviewKindStatic  PreviewKind = "static"
	PreviewKindCommand PreviewKind = "command"
)

type RuntimeSource string

const (
	RuntimeSourceSystem  RuntimeSource = "system"
	RuntimeSourceManaged RuntimeSource = "managed"
)

type RuntimeSelectionConfig struct {
	Source    RuntimeSource `json:"source"`
	CatalogID string        `json:"catalogID,omitempty"`
}

type RecipeConfig struct {
	ID                 string `json:"id"`
	DevScript          string `json:"devScript,omitempty"`
	BuildScript        string `json:"buildScript,omitempty"`
	PreviewScript      string `json:"previewScript,omitempty"`
	PythonImportTarget string `json:"pythonImportTarget,omitempty"`
	PHPDocumentRoot    string `json:"phpDocumentRoot,omitempty"`
	PHPEntryPoint      string `json:"phpEntryPoint,omitempty"`
	GoPackage          string `json:"goPackage,omitempty"`
}

type DockerServiceConfig struct {
	AuthorizedComposePaths []string `json:"authorizedComposePaths"`
	SelectedService        string   `json:"selectedService"`
	DeclaredContainerPort  int      `json:"declaredContainerPort"`
	WritableMountSubpaths  []string `json:"writableMountSubpaths,omitempty"`
	ReviewFingerprint      string   `json:"reviewFingerprint,omitempty"`
}

// StructuredCommand represents a command as an executable plus argument array.
// Never persist a single shell command string.
type StructuredCommand struct {
	Executable string   `json:"executable"`
	Args       []string `json:"args,omitempty"`
}

// containsNUL checks for NUL bytes in a string.
func containsNUL(s string) bool {
	return strings.ContainsRune(s, 0)
}

// ServiceConfig holds the configuration for one service within a project.
// Section 2.1: Required fields.
type ServiceConfig struct {
	// Stable service ID (generated at scan time).
	ServiceID string `json:"serviceID"`
	// Role: web, frontend, or backend.
	Role ServiceRole `json:"role"`
	// Canonical root directory for this service.
	RootDir string `json:"rootDir"`
	// Runtime kind: native or docker.
	RuntimeKind RuntimeKind `json:"runtimeKind"`
	// Runtime: node, bun, php, python, go, or custom.
	Runtime ServiceRuntime `json:"runtime"`
	// RuntimeSelection selects the system executable or an app-managed catalog ID.
	RuntimeSelection *RuntimeSelectionConfig `json:"runtimeSelection,omitempty"`
	// Recipe makes recipe-generated commands authoritative and read-only.
	Recipe *RecipeConfig `json:"recipe,omitempty"`
	// Structured development command (executable + args array).
	DevCommand *StructuredCommand `json:"devCommand,omitempty"`
	// Optional build command.
	BuildCommand *StructuredCommand `json:"buildCommand,omitempty"`
	// Optional preview command.
	PreviewCommand *StructuredCommand `json:"previewCommand,omitempty"`
	// Preview kind: static or command.
	PreviewKind PreviewKind `json:"previewKind,omitempty"`
	// Port for this service.
	Port int `json:"port"`
	// Bind address, default 127.0.0.1.
	BindAddress string `json:"bindAddress,omitempty"`
	// PublicBindConfirmed is required for a non-loopback listener. It is kept
	// in project config so the warning is explicit and auditable.
	PublicBindConfirmed bool `json:"publicBindConfirmed,omitempty"`
	// Output directory for static builds.
	OutputDir string `json:"outputDir,omitempty"`
	// Health configuration for this service.
	Health HealthConfig `json:"health"`
	// CPU limit in cores.
	CPUCores float64 `json:"cpuCores"`
	// Memory limit in MB.
	MemoryMB int64 `json:"memoryMB"`
	// Non-secret environment bindings.
	EnvBindings        map[string]string `json:"envBindings,omitempty"`
	InheritEnvironment bool              `json:"inheritEnvironment,omitempty"`
	// Keyring/session secret references (key name → keyring service/key).
	SecretRefs map[string]string `json:"secretRefs,omitempty"`
	// Docker is authoritative only when RuntimeKind is docker.
	Docker *DockerServiceConfig `json:"docker,omitempty"`
}

func (s *ServiceConfig) NormalizeAndValidate() error {
	if containsNUL(s.ServiceID) || containsNUL(s.RootDir) {
		return fmt.Errorf("NUL bytes are not allowed in service configuration")
	}
	if s.ServiceID == "" {
		return fmt.Errorf("service ID is required")
	}

	// Validate role
	switch s.Role {
	case ServiceRoleWeb, ServiceRoleFrontend, ServiceRoleBackend:
		// valid
	default:
		return fmt.Errorf("invalid service role %q (must be web, frontend, or backend)", s.Role)
	}

	// Validate root directory
	if s.RootDir == "" {
		return fmt.Errorf("service rootDir is required")
	}
	absoluteRoot, err := filepath.Abs(s.RootDir)
	if err != nil {
		return fmt.Errorf("service %s: invalid root directory: %w", s.ServiceID, err)
	}
	s.RootDir = filepath.Clean(absoluteRoot)

	// Validate runtime kind
	switch s.RuntimeKind {
	case RuntimeKindNative, RuntimeKindDocker:
		// valid
	case "":
		s.RuntimeKind = RuntimeKindNative
	default:
		return fmt.Errorf("invalid runtime kind %q (must be native or docker)", s.RuntimeKind)
	}

	// Validate runtime
	switch s.Runtime {
	case ServiceRuntimeNode, ServiceRuntimeBun, ServiceRuntimePHP, ServiceRuntimePython, ServiceRuntimeGo, ServiceRuntimeCustom:
		// valid
	default:
		return fmt.Errorf("unsupported service runtime %q (must be node, bun, php, python, go, or custom)", s.Runtime)
	}
	if err := validateRuntimeSelection(s); err != nil {
		return err
	}
	if err := validateRecipe(s); err != nil {
		return err
	}
	if err := validateDockerService(s); err != nil {
		return err
	}

	// Validate structured commands: reject NUL and empty executable
	if s.DevCommand != nil {
		if err := validateStructuredCommand(s.DevCommand, "devCommand"); err != nil {
			return err
		}
	}
	if s.BuildCommand != nil {
		if err := validateStructuredCommand(s.BuildCommand, "buildCommand"); err != nil {
			return err
		}
	}
	if s.PreviewCommand != nil {
		if err := validateStructuredCommand(s.PreviewCommand, "previewCommand"); err != nil {
			return err
		}
	}

	// Validate preview kind
	switch s.PreviewKind {
	case PreviewKindStatic, PreviewKindCommand, "":
		// valid
	default:
		return fmt.Errorf("invalid preview kind %q (must be static or command)", s.PreviewKind)
	}
	if s.PreviewKind == PreviewKindStatic {
		if s.Role == ServiceRoleBackend {
			return fmt.Errorf("service %s: a backend cannot use static hosting", s.ServiceID)
		}
		if containsNUL(s.OutputDir) {
			return fmt.Errorf("service %s: NUL bytes are not allowed in outputDir", s.ServiceID)
		}
		if strings.TrimSpace(s.OutputDir) == "" {
			return fmt.Errorf("service %s: static output directory is required", s.ServiceID)
		}
		cleanOutput := filepath.Clean(filepath.FromSlash(s.OutputDir))
		if filepath.IsAbs(cleanOutput) || !filepath.IsLocal(cleanOutput) || cleanOutput == "." || cleanOutput == ".." {
			return fmt.Errorf("service %s: static output directory must stay inside the service root", s.ServiceID)
		}
		s.OutputDir = filepath.ToSlash(cleanOutput)
	}

	// Validate port
	if err := core.ValidatePort(s.Port); err != nil {
		return fmt.Errorf("service %s: %w", s.ServiceID, err)
	}

	// Validate bind address: default 127.0.0.1, 0.0.0.0 requires explicit confirmation
	if s.BindAddress == "" {
		s.BindAddress = "127.0.0.1"
	}
	bindIP := net.ParseIP(strings.Trim(s.BindAddress, "[]"))
	if bindIP == nil {
		return fmt.Errorf("service %s: bindAddress must be a literal IP address", s.ServiceID)
	}
	if !bindIP.IsLoopback() && !s.PublicBindConfirmed {
		return fmt.Errorf("service %s: non-loopback bind address %q requires explicit confirmation", s.ServiceID, s.BindAddress)
	}

	// Validate health
	if err := s.Health.NormalizeAndValidate(); err != nil {
		return fmt.Errorf("service %s health: %w", s.ServiceID, err)
	}

	// Validate memory
	if s.MemoryMB <= 0 {
		return fmt.Errorf("service %s: memoryMB must be positive, got %d", s.ServiceID, s.MemoryMB)
	}
	if s.MemoryMB > 1048576 {
		return fmt.Errorf("service %s: memoryMB exceeds maximum allowed (1048576 MB), got %d", s.ServiceID, s.MemoryMB)
	}

	// Validate CPU
	if math.IsNaN(s.CPUCores) || math.IsInf(s.CPUCores, 0) || s.CPUCores <= 0 {
		return fmt.Errorf("service %s: cpuCores must be a positive finite number, got %v", s.ServiceID, s.CPUCores)
	}
	if s.CPUCores > 128 {
		return fmt.Errorf("service %s: cpuCores exceeds maximum allowed (128), got %v", s.ServiceID, s.CPUCores)
	}

	// Validate env bindings: reject NUL
	if err := core.ValidateEnvironment(s.EnvBindings); err != nil {
		return fmt.Errorf("service %s: %w", s.ServiceID, err)
	}
	for envKey, reference := range s.SecretRefs {
		if err := validateServiceEnvironmentKey(envKey); err != nil {
			return fmt.Errorf("service %s secret %s: %w", s.ServiceID, envKey, err)
		}
		if _, err := uuid.Parse(strings.TrimPrefix(reference, "vault:")); err != nil {
			return fmt.Errorf("service %s secret %s has an invalid opaque reference", s.ServiceID, envKey)
		}
	}

	return nil
}

func validateRuntimeSelection(service *ServiceConfig) error {
	if service.RuntimeSelection == nil {
		service.RuntimeSelection = &RuntimeSelectionConfig{Source: RuntimeSourceSystem}
	}
	selection := service.RuntimeSelection
	switch selection.Source {
	case RuntimeSourceSystem:
		if selection.CatalogID != "" {
			return fmt.Errorf("service %s: system runtime selection cannot specify a catalog ID", service.ServiceID)
		}
	case RuntimeSourceManaged:
		if selection.CatalogID == "" {
			return fmt.Errorf("service %s: managed runtime selection requires a catalog ID", service.ServiceID)
		}
		if err := keyring.ValidateIdentifier(selection.CatalogID); err != nil {
			return fmt.Errorf("service %s: invalid managed runtime catalog ID: %w", service.ServiceID, err)
		}
	default:
		return fmt.Errorf("service %s: invalid runtime selection source %q", service.ServiceID, selection.Source)
	}
	return nil
}

func validateRecipe(service *ServiceConfig) error {
	if service.Recipe == nil {
		return nil
	}
	recipe := service.Recipe
	recipe.ID = strings.TrimSpace(recipe.ID)
	switch recipe.ID {
	case "node-package":
		if service.Runtime != ServiceRuntimeNode && service.Runtime != ServiceRuntimeBun {
			return fmt.Errorf("service %s: node-package recipe requires node or bun runtime", service.ServiceID)
		}
		if recipe.PythonImportTarget != "" || recipe.PHPDocumentRoot != "" || recipe.PHPEntryPoint != "" || recipe.GoPackage != "" {
			return fmt.Errorf("service %s: node-package recipe cannot use language-specific recipe fields", service.ServiceID)
		}
	case "python":
		if service.Runtime != ServiceRuntimePython || recipe.DevScript != "" || recipe.BuildScript != "" || recipe.PreviewScript != "" || recipe.PHPDocumentRoot != "" || recipe.PHPEntryPoint != "" || recipe.GoPackage != "" {
			return fmt.Errorf("service %s: python recipe fields do not match the selected runtime", service.ServiceID)
		}
		if strings.TrimSpace(recipe.PythonImportTarget) == "" {
			return fmt.Errorf("service %s: python recipe requires an explicit import target", service.ServiceID)
		}
	case "php":
		if service.Runtime != ServiceRuntimePHP || recipe.DevScript != "" || recipe.BuildScript != "" || recipe.PreviewScript != "" || recipe.PythonImportTarget != "" || recipe.GoPackage != "" {
			return fmt.Errorf("service %s: PHP recipe fields do not match the selected runtime", service.ServiceID)
		}
		if strings.TrimSpace(recipe.PHPDocumentRoot) == "" {
			return fmt.Errorf("service %s: PHP recipe requires an explicit document root", service.ServiceID)
		}
		if strings.ContainsAny(recipe.PHPDocumentRoot, "\x00\r\n") || strings.ContainsAny(recipe.PHPEntryPoint, "\x00\r\n") {
			return fmt.Errorf("service %s: PHP recipe paths cannot contain NUL or newline bytes", service.ServiceID)
		}
		if strings.TrimSpace(recipe.PHPEntryPoint) != "" {
			entry := filepath.Clean(filepath.FromSlash(strings.TrimSpace(recipe.PHPEntryPoint)))
			if filepath.IsAbs(entry) || !filepath.IsLocal(entry) || entry == "." || entry == ".." {
				return fmt.Errorf("service %s: PHP entry point must stay inside the document root", service.ServiceID)
			}
			recipe.PHPEntryPoint = filepath.ToSlash(entry)
		}
	case "go":
		if service.Runtime != ServiceRuntimeGo || recipe.DevScript != "" || recipe.BuildScript != "" || recipe.PreviewScript != "" || recipe.PythonImportTarget != "" || recipe.PHPDocumentRoot != "" {
			return fmt.Errorf("service %s: Go recipe fields do not match the selected runtime", service.ServiceID)
		}
		if strings.TrimSpace(recipe.GoPackage) == "" {
			return fmt.Errorf("service %s: Go recipe requires a selected package", service.ServiceID)
		}
	default:
		return fmt.Errorf("service %s: unsupported recipe ID %q", service.ServiceID, recipe.ID)
	}
	if service.DevCommand != nil || service.BuildCommand != nil || service.PreviewCommand != nil {
		return fmt.Errorf("service %s: recipe commands are engine-owned; remove writable structured commands", service.ServiceID)
	}
	return nil
}

func validateDockerService(service *ServiceConfig) error {
	if service.RuntimeKind == RuntimeKindDocker {
		if service.Docker == nil {
			return fmt.Errorf("service %s: Docker runtime requires a service definition", service.ServiceID)
		}
		if service.Runtime != ServiceRuntimeCustom {
			return fmt.Errorf("service %s: Docker execution uses a custom service definition", service.ServiceID)
		}
		if service.Recipe != nil || service.DevCommand != nil || service.BuildCommand != nil || service.PreviewCommand != nil || service.RuntimeSelection.Source == RuntimeSourceManaged {
			return fmt.Errorf("service %s: Docker, native recipe, and managed runtime commands are mutually exclusive", service.ServiceID)
		}
		docker := service.Docker
		if docker.ReviewFingerprint != "" && !dockerFullID.MatchString(docker.ReviewFingerprint) {
			return fmt.Errorf("service %s: invalid Docker review identity", service.ServiceID)
		}
		if service.PreviewKind != "" || service.BindAddress != "" && service.BindAddress != "127.0.0.1" || service.PublicBindConfirmed {
			return fmt.Errorf("service %s: Docker requires private loopback hosting without native build/preview mode", service.ServiceID)
		}
		if strings.TrimSpace(docker.SelectedService) == "" {
			return fmt.Errorf("service %s: selected Compose service is required", service.ServiceID)
		}
		if docker.DeclaredContainerPort < 1 || docker.DeclaredContainerPort > 65535 {
			return fmt.Errorf("service %s: container port must be between 1 and 65535", service.ServiceID)
		}
		if len(docker.AuthorizedComposePaths) == 0 {
			return fmt.Errorf("service %s: authorized Compose path is required", service.ServiceID)
		}
		for index, path := range docker.AuthorizedComposePaths {
			if containsNUL(path) || !filepath.IsAbs(filepath.Clean(path)) {
				return fmt.Errorf("service %s: Compose path must be absolute", service.ServiceID)
			}
			docker.AuthorizedComposePaths[index] = filepath.Clean(path)
		}
		for index, subpath := range docker.WritableMountSubpaths {
			if containsNUL(subpath) || !filepath.IsLocal(filepath.Clean(subpath)) {
				return fmt.Errorf("service %s: writable mount subpath must stay inside the service root", service.ServiceID)
			}
			docker.WritableMountSubpaths[index] = filepath.ToSlash(filepath.Clean(subpath))
		}
		return nil
	}
	if service.Docker != nil {
		return fmt.Errorf("service %s: Docker definition is only valid for Docker runtime", service.ServiceID)
	}
	return nil
}

func validateServiceEnvironmentKey(key string) error {
	if containsNUL(key) {
		return fmt.Errorf("NUL bytes are not allowed in environment keys")
	}
	return validateEndpointBindingKey(key)
}

// validateStructuredCommand validates a command is safe per Section 3 rules.
func validateStructuredCommand(cmd *StructuredCommand, label string) error {
	if cmd == nil {
		return nil
	}
	if containsNUL(cmd.Executable) {
		return fmt.Errorf("%s: NUL bytes are not allowed in executable", label)
	}
	if strings.TrimSpace(cmd.Executable) == "" {
		return fmt.Errorf("%s: executable cannot be empty", label)
	}
	for _, arg := range cmd.Args {
		if containsNUL(arg) {
			return fmt.Errorf("%s: NUL bytes are not allowed in arguments", label)
		}
	}
	return nil
}

// --- Section 2.1: Backend endpoint configuration ---

// BackendEndpointMode specifies how the frontend reaches its backend.
type BackendEndpointMode string

const (
	EndpointModeLocal    BackendEndpointMode = "local"
	EndpointModeTunnel   BackendEndpointMode = "tunnel"
	EndpointModeExternal BackendEndpointMode = "external"
)

// TunnelMode specifies whether the tunnel is temporary or named.
type TunnelMode string

const (
	TunnelModeTemporary TunnelMode = "temporary"
	TunnelModeNamed     TunnelMode = "named"
)

// GatewayMode specifies whether the tunnel connects directly or through the gateway.
type GatewayMode string

const (
	GatewayModeDirect  GatewayMode = "direct"
	GatewayModeGateway GatewayMode = "gateway"
)

// BackendEndpointConfig configures how the frontend service reaches its backend.
type BackendEndpointConfig struct {
	// Mode: local, tunnel, or external.
	Mode BackendEndpointMode `json:"mode"`
	// Endpoint URL when external or resolved.
	EndpointURL string `json:"endpointURL,omitempty"`
	// Tunnel mode: temporary or named.
	TunnelMode TunnelMode `json:"tunnelMode,omitempty"`
	// Gateway mode: direct or gateway.
	GatewayMode GatewayMode `json:"gatewayMode,omitempty"`
	// API prefix, default /api.
	APIPrefix string `json:"apiPrefix,omitempty"`
	// Explicit direct-backend base; blank means the backend root.
	BasePath string `json:"basePath,omitempty"`
	// Environment variable injected into a managed frontend command/build.
	// It is explicit so frameworks with different conventions remain
	// configurable without parsing shell commands.
	EndpointEnvKey string `json:"endpointEnvKey,omitempty"`
	// Optional prefix stripping.
	StripPrefix bool `json:"stripPrefix,omitempty"`
	// Exact allowed origins for CORS.
	AllowedOrigins []string `json:"allowedOrigins,omitempty"`
	// Bindings replace EndpointEnvKey in schema v3.
	Bindings []EndpointBinding `json:"bindings,omitempty"`
	// RequiresSSE indicates if the connection requires Server-Sent Events support.
	RequiresSSE bool `json:"requiresSSE,omitempty"`
}

func DefaultBackendEndpointConfig() BackendEndpointConfig {
	return BackendEndpointConfig{
		Mode:      EndpointModeLocal,
		APIPrefix: "/api",
	}
}

func (b *BackendEndpointConfig) NormalizeAndValidate() error {
	switch b.Mode {
	case EndpointModeLocal:
		// local endpoint is derived from managed service; never sent to Vercel
	case EndpointModeTunnel:
		if b.RequiresSSE && b.TunnelMode == TunnelModeTemporary {
			return fmt.Errorf("SSE is unsupported on Cloudflare Quick Tunnels; select named publishing")
		}
		switch b.TunnelMode {
		case TunnelModeTemporary, TunnelModeNamed:
			// valid
		case "":
			b.TunnelMode = TunnelModeTemporary
		default:
			return fmt.Errorf("invalid tunnel mode %q (must be temporary or named)", b.TunnelMode)
		}
		if b.RequiresSSE && b.TunnelMode == TunnelModeTemporary {
			return fmt.Errorf("SSE is unsupported on Cloudflare Quick Tunnels; select named publishing")
		}
		switch b.GatewayMode {
		case GatewayModeDirect, GatewayModeGateway:
			// valid
		case "":
			b.GatewayMode = GatewayModeDirect
		default:
			return fmt.Errorf("invalid gateway mode %q (must be direct or gateway)", b.GatewayMode)
		}
	case EndpointModeExternal:
		if err := vercel.ValidateBackendURL(b.EndpointURL); err != nil {
			return err
		}
	case "":
		b.Mode = EndpointModeLocal
	default:
		return fmt.Errorf("invalid backend endpoint mode %q (must be local, tunnel, or external)", b.Mode)
	}

	if b.APIPrefix == "" {
		b.APIPrefix = "/api"
	}
	if len(b.Bindings) == 0 && strings.TrimSpace(b.EndpointEnvKey) == "" {
		b.EndpointEnvKey = "VITE_API_URL"
	}
	if err := normalizeEndpointBindings(&b.Bindings, b.EndpointEnvKey, EndpointConsumerBrowser, "backend endpoint"); err != nil {
		return err
	}
	if key, ok := b.BindingFor(EndpointConsumerBrowser); ok {
		b.EndpointEnvKey = key
	}
	prefix, err := gateway.NormalizeAPIPrefix(b.APIPrefix)
	if err != nil {
		return err
	}
	b.APIPrefix = prefix
	b.BasePath, err = normalizeBackendBasePath(b.BasePath)
	if err != nil {
		return fmt.Errorf("backend base path: %w", err)
	}
	for i, origin := range b.AllowedOrigins {
		normalized, err := gateway.NormalizeOrigin(origin)
		if err != nil {
			return err
		}
		b.AllowedOrigins[i] = normalized
	}
	return nil
}

func (b *BackendEndpointConfig) BindingFor(consumer EndpointConsumer) (string, bool) {
	if b == nil {
		return "", false
	}
	for _, binding := range b.Bindings {
		if binding.Consumer == consumer {
			return binding.EnvKey, true
		}
	}
	return "", false
}

// --- Section 2.1: Vercel delivery configuration extension ---

// VercelDeliveryMode specifies how content is delivered to Vercel.
type VercelDeliveryMode string

const (
	VercelDeliveryGit    VercelDeliveryMode = "git"
	VercelDeliveryStatic VercelDeliveryMode = "static"
)

// VercelDeliveryConfig extends the existing FrontendConfig with delivery details.
type VercelDeliveryConfig struct {
	// Delivery mode: git or static.
	DeliveryMode VercelDeliveryMode `json:"deliveryMode"`
	// Source frontend service ID.
	SourceServiceID string `json:"sourceServiceID,omitempty"`
	// Optional project name for create-or-select flow.
	ProjectName string `json:"projectName,omitempty"`
}

func (v *VercelDeliveryConfig) NormalizeAndValidate() error {
	switch v.DeliveryMode {
	case VercelDeliveryGit, VercelDeliveryStatic:
		// valid
	case "":
		v.DeliveryMode = VercelDeliveryGit
	default:
		return fmt.Errorf("invalid Vercel delivery mode %q (must be git or static)", v.DeliveryMode)
	}
	return nil
}

// --- ProjectConfig: services becomes authoritative (Section 2.1) ---

type ProjectConfig struct {
	// Existing fields remain decode-compatible during migration.
	Run        process.RunConfig `json:"run"`
	Health     HealthConfig      `json:"health"`
	Publishing PublishingConfig  `json:"publishing"`
	Frontend   *FrontendConfig   `json:"frontend,omitempty"`

	// Section 2.1: versioned services collection. Becomes authoritative after migration.
	Services []ServiceConfig `json:"services,omitempty"`
	// Backend endpoint configuration.
	BackendEndpoint *BackendEndpointConfig `json:"backendEndpoint,omitempty"`
	// Vercel delivery extension.
	VercelDelivery *VercelDeliveryConfig `json:"vercelDelivery,omitempty"`
	// AuthorizedRoots are the folder selections explicitly authorized by the user.
	AuthorizedRoots []string          `json:"authorizedRoots,omitempty"`
	URLActions      []URLAction       `json:"urlActions,omitempty"`
	Environment     map[string]string `json:"environment,omitempty"`
	DockerLinks     []DockerLink      `json:"dockerLinks,omitempty"`
}

// MaxServicesPerProject enforces the v1 limit: reject more than two services.
const MaxServicesPerProject = 2

func (c *ProjectConfig) NormalizeAndValidate() error {
	if len(c.DockerLinks) > 32 {
		return fmt.Errorf("project can link at most 32 Docker containers")
	}
	seenLinks := make(map[[2]string]bool, len(c.DockerLinks))
	for _, link := range c.DockerLinks {
		identity := [2]string{link.Daemon, link.ContainerID}
		if link.Daemon == "" || len(link.Daemon) > 512 || len(link.Name) > 256 || !dockerFullID.MatchString(link.ContainerID) || seenLinks[identity] {
			return fmt.Errorf("invalid or duplicate Docker link identity")
		}
		seenLinks[identity] = true
	}
	if err := core.ValidateEnvironment(c.Environment); err != nil {
		return err
	}
	if err := validateURLActions(c.URLActions); err != nil {
		return err
	}
	// Section 2.2: Reject more than two services in v1
	if len(c.Services) > MaxServicesPerProject {
		return fmt.Errorf("a project may contain at most %d services, got %d", MaxServicesPerProject, len(c.Services))
	}

	// Section 2.2: maximum one frontend and one backend
	var frontendCount, backendCount, webCount int
	seenPorts := make(map[int]string) // port → serviceID for conflict checking
	seenIDs := make(map[string]struct{}, len(c.Services))
	for i := range c.Services {
		svc := &c.Services[i]
		if err := svc.NormalizeAndValidate(); err != nil {
			return err
		}
		if _, exists := seenIDs[svc.ServiceID]; exists {
			return fmt.Errorf("duplicate service ID %q", svc.ServiceID)
		}
		seenIDs[svc.ServiceID] = struct{}{}
		switch svc.Role {
		case ServiceRoleWeb:
			webCount++
		case ServiceRoleFrontend:
			frontendCount++
		case ServiceRoleBackend:
			backendCount++
		}
		// Port conflict checking within the project
		if prev, exists := seenPorts[svc.Port]; exists {
			return fmt.Errorf("port %d is used by both service %s and %s", svc.Port, prev, svc.ServiceID)
		}
		seenPorts[svc.Port] = svc.ServiceID
	}
	if webCount > 0 && len(c.Services) > 1 {
		return fmt.Errorf("a web service must be standalone; use frontend and backend roles for a pair")
	}
	if frontendCount > 1 {
		return fmt.Errorf("a project may contain at most one frontend service, got %d", frontendCount)
	}
	if backendCount > 1 {
		return fmt.Errorf("a project may contain at most one backend service, got %d", backendCount)
	}
	if c.Publishing.Target == "" {
		c.Publishing.Target = inferPublicationTarget(*c)
	}
	authorizedRoots, err := normalizeAuthorizedRoots(c.AuthorizedRoots)
	if err != nil {
		return err
	}
	c.AuthorizedRoots = authorizedRoots

	// Validate backend endpoint config when present
	if c.BackendEndpoint != nil {
		if err := c.BackendEndpoint.NormalizeAndValidate(); err != nil {
			return err
		}
		if c.BackendEndpoint.Mode == EndpointModeTunnel && c.BackendEndpoint.TunnelMode == TunnelModeNamed && c.Publishing.Mode != PublishingModeNamed {
			return fmt.Errorf("named backend tunnel requires named publishing configuration with a hostname")
		}
		if c.BackendEndpoint.RequiresSSE && (c.Publishing.Mode == PublishingModeTemporary || (c.BackendEndpoint.Mode == EndpointModeTunnel && c.BackendEndpoint.TunnelMode == TunnelModeTemporary)) {
			return fmt.Errorf("SSE is unsupported on Cloudflare Quick Tunnels; select named publishing")
		}
	}
	if c.Publishing.RequiresSSE && c.Publishing.Mode == PublishingModeTemporary {
		return fmt.Errorf("SSE is unsupported on Cloudflare Quick Tunnels; select named publishing")
	}

	// Validate Vercel delivery config when present
	if c.VercelDelivery != nil {
		if err := c.VercelDelivery.NormalizeAndValidate(); err != nil {
			return err
		}
	}

	// When services collection is empty, validate legacy Run fields for backward compatibility
	if len(c.Services) == 0 {
		// Validate Port
		if err := core.ValidatePort(c.Run.Port); err != nil {
			return err
		}

		// Validate Runtime — expanded to accept all supported runtimes
		rt := strings.ToLower(strings.TrimSpace(c.Run.Runtime))
		switch rt {
		case "node", "bun", "php", "python", "go", "custom":
			// valid
		default:
			return fmt.Errorf("unsupported runtime %q (must be node, bun, php, python, go, or custom)", c.Run.Runtime)
		}
		c.Run.Runtime = rt

		// Validate ScriptName
		if strings.TrimSpace(c.Run.ScriptName) == "" {
			return fmt.Errorf("scriptName cannot be empty")
		}

		// Reject NUL bytes in critical fields
		if containsNUL(c.Run.ProjectPath) || containsNUL(c.Run.ScriptName) || containsNUL(c.Run.Runtime) {
			return fmt.Errorf("NUL bytes are not allowed in project configuration")
		}

		// Validate MemoryMB: bounded positive, e.g. 16MB to 1TB
		if c.Run.MemoryMB <= 0 {
			return fmt.Errorf("memoryMB must be positive, got %d", c.Run.MemoryMB)
		}
		if c.Run.MemoryMB > 1048576 { // 1 TB
			return fmt.Errorf("memoryMB exceeds maximum allowed (1048576 MB), got %d", c.Run.MemoryMB)
		}

		// Validate CPUCores: positive finite float, not NaN or Inf
		if math.IsNaN(c.Run.CPUCores) || math.IsInf(c.Run.CPUCores, 0) || c.Run.CPUCores <= 0 {
			return fmt.Errorf("cpuCores must be a positive finite number, got %v", c.Run.CPUCores)
		}
		if c.Run.CPUCores > 128 {
			return fmt.Errorf("cpuCores exceeds maximum allowed (128), got %v", c.Run.CPUCores)
		}
	}

	// Validate Health
	if err := c.Health.NormalizeAndValidate(); err != nil {
		return err
	}

	// Validate Publishing
	if err := c.Publishing.NormalizeAndValidate(); err != nil {
		return err
	}

	// Section 2.2: no provider token is stored in project JSON or frontend state
	// Validate Frontend
	if c.Frontend != nil {
		allowNewStaticProject := c.VercelDelivery != nil && c.VercelDelivery.DeliveryMode == VercelDeliveryStatic && strings.TrimSpace(c.VercelDelivery.ProjectName) != "" && strings.TrimSpace(c.VercelDelivery.SourceServiceID) != ""
		if err := c.Frontend.normalizeAndValidate(allowNewStaticProject); err != nil {
			return err
		}
	}

	return nil
}

func inferPublicationTarget(config ProjectConfig) PublicationTarget {
	hasFrontend := false
	hasBackend := false
	hasWeb := false
	for _, service := range config.Services {
		switch service.Role {
		case ServiceRoleFrontend:
			hasFrontend = true
		case ServiceRoleBackend:
			hasBackend = true
		case ServiceRoleWeb:
			hasWeb = true
		}
	}
	if hasWeb {
		return PublicationTargetSite
	}
	if hasFrontend {
		// A managed pair whose backend is reached through a direct tunnel
		// publishes an API origin. Gateway-backed pairs publish their site.
		// A standalone frontend has no backend route to publish, so its
		// compatibility target remains the website.
		if hasBackend && !legacyPairUsesGateway(config) {
			return PublicationTargetAPI
		}
		return PublicationTargetSite
	}
	if hasBackend {
		return PublicationTargetAPI
	}
	return PublicationTargetSite
}

// legacyPairUsesGateway determines the v2 publication target before the v3
// target itself has been inferred. It must not call the current resolver,
// whose site default intentionally makes a pair gateway-backed.
func legacyPairUsesGateway(config ProjectConfig) bool {
	if serviceByRole(config.Services, ServiceRoleBackend) == nil || serviceByRole(config.Services, ServiceRoleFrontend) == nil {
		return false
	}
	endpoint := config.BackendEndpoint
	if endpoint == nil {
		return true
	}
	if endpoint.Mode == EndpointModeTunnel && endpoint.GatewayMode == GatewayModeDirect {
		return false
	}
	return true
}

func normalizeAuthorizedRoots(roots []string) ([]string, error) {
	seen := make(map[string]struct{}, len(roots))
	unique := make([]string, 0, len(roots))
	for _, root := range roots {
		if containsNUL(root) {
			return nil, fmt.Errorf("authorized roots cannot contain NUL bytes")
		}
		absolute, err := filepath.Abs(root)
		if err != nil {
			return nil, fmt.Errorf("invalid authorized root %q: %w", root, err)
		}
		absolute = filepath.Clean(absolute)
		if _, exists := seen[absolute]; !exists {
			seen[absolute] = struct{}{}
			unique = append(unique, absolute)
		}
	}
	return unique, nil
}
