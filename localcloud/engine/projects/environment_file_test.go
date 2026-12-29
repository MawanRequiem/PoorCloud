package projects

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUpdateServiceEnvironmentFilePreservesFileAndMode(t *testing.T) {
	projectID := registerSecretServiceProject(t)
	project, err := SnapshotProject(projectID)
	if err != nil {
		t.Fatal(err)
	}
	service := project.Config.Services[0]
	service.EnvBindings = map[string]string{"DATABASE_URL": "saved-non-secret"}
	if err := changeProject(projectID, func(p *Project) error { p.Config.Services[0] = service; return nil }); err != nil {
		t.Fatal(err)
	}
	project, err = SnapshotProject(projectID)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(service.RootDir, ".env")
	original := []byte("\xef\xbb\xbf# leading\r\nVAULT_TOKEN=untouched\nDATABASE_URL=old\r\n# trailing\n")
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0640); err != nil {
		t.Fatal(err)
	}
	beforeInfo, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	confirmed := false
	updated, err := UpdateServiceEnvironmentFile(projectID, service.ServiceID, "DATABASE_URL", project.ConfigRevision, path, func(gotPath, key string) bool {
		confirmed = gotPath == path && key == "DATABASE_URL"
		return confirmed
	})
	if err != nil || !updated || !confirmed {
		t.Fatalf("update=%t confirm=%t err=%v", updated, confirmed, err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := []byte("\xef\xbb\xbf# leading\r\nVAULT_TOKEN=untouched\nDATABASE_URL=saved-non-secret\r\n# trailing\n")
	if !bytes.Equal(got, want) {
		t.Fatalf("file changed unexpectedly: %q", got)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != beforeInfo.Mode().Perm() {
		t.Fatalf("mode changed: before=%v after=%v", beforeInfo.Mode().Perm(), info.Mode().Perm())
	}
}

func TestUpdateServiceEnvironmentFileRefusalAndInvalidInputsDoNotWrite(t *testing.T) {
	projectID := registerSecretServiceProject(t)
	project, err := SnapshotProject(projectID)
	if err != nil {
		t.Fatal(err)
	}
	service := project.Config.Services[0]
	service.EnvBindings = map[string]string{"DATABASE_URL": "saved-value"}
	if err := changeProject(projectID, func(p *Project) error { p.Config.Services[0] = service; return nil }); err != nil {
		t.Fatal(err)
	}
	project, err = SnapshotProject(projectID)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(service.RootDir, ".env")
	original := []byte("# preserved\r\nDATABASE_URL=old\r\n")
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	invoke := func(revision int64, candidate string, confirm func(string, string) bool) (bool, error) {
		return UpdateServiceEnvironmentFile(projectID, service.ServiceID, "DATABASE_URL", revision, candidate, confirm)
	}
	if updated, err := invoke(project.ConfigRevision, path, func(string, string) bool { return false }); err != nil || updated {
		t.Fatalf("refusal: %t %v", updated, err)
	}
	if err := os.WriteFile(path, []byte("OTHER_KEY=present\\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if updated, err := invoke(project.ConfigRevision, path, func(string, string) bool { return true }); err == nil || updated {
		t.Errorf("missing key: update=%t err=%v", updated, err)
	}
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, path string
		revision   int64
	}{
		{"revision", path, project.ConfigRevision - 1}, {"outside root", filepath.Join(t.TempDir(), ".env"), project.ConfigRevision},
	} {
		if updated, err := invoke(tc.revision, tc.path, func(string, string) bool { return true }); err == nil || updated {
			t.Errorf("%s: update=%t err=%v", tc.name, updated, err)
		}
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, original) {
		t.Fatalf("refusal or invalid request wrote file: %q %v", got, err)
	}
	for _, key := range []string{"new_key", "database_url", "BAD=KEY", "DATABASE_URL\x00", "HOST", "PORT", "VERCEL_TOKEN"} {
		if updated, err := UpdateServiceEnvironmentFile(projectID, service.ServiceID, key, project.ConfigRevision, path, func(string, string) bool { return true }); err == nil || updated {
			t.Errorf("unsafe, absent, or case-mismatched key %q accepted", key)
		}
	}
	if _, err := UpdateServiceEnvironmentFile(projectID, service.ServiceID, "DATABASE_URL", project.ConfigRevision-1, path, func(string, string) bool { return true }); err != nil && strings.Contains(err.Error(), "saved-value") {
		t.Fatal("error exposed saved service value")
	}
	got, err = os.ReadFile(path)
	if err != nil || !bytes.Equal(got, original) {
		t.Fatalf("invalid request wrote file: %q %v", got, err)
	}

	for _, tc := range []struct{ name, content string }{
		{"duplicate", "DATABASE_URL=one\nDATABASE_URL=two\n"},
		{"case-folded duplicate", "DATABASE_URL=one\ndatabase_url=two\n"},
		{"unsafe value", "DATABASE_URL=bad\x00value\n"},
		{"oversize", "DATABASE_URL=" + strings.Repeat("x", 2<<20) + "\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(path, []byte(tc.content), 0600); err != nil {
				t.Fatal(err)
			}
			if updated, err := UpdateServiceEnvironmentFile(projectID, service.ServiceID, "DATABASE_URL", project.ConfigRevision, path, func(string, string) bool { return true }); err == nil || updated {
				t.Fatalf("update=%t err=%v", updated, err)
			}
		})
	}
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	if updated, err := UpdateServiceEnvironmentFile(projectID, service.ServiceID, "DATABASE_URL", project.ConfigRevision, path, func(string, string) bool {
		replacement := filepath.Join(service.RootDir, "replacement.env")
		if err := os.WriteFile(replacement, original, 0600); err != nil {
			return false
		}
		return os.Rename(replacement, path) == nil
	}); err == nil || updated {
		t.Fatalf("identical replacement during confirmation accepted: %t %v", updated, err)
	}
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(service.RootDir, "linked.env")
	if err := os.Symlink(path, link); err == nil {
		if updated, err := UpdateServiceEnvironmentFile(projectID, service.ServiceID, "DATABASE_URL", project.ConfigRevision, link, func(string, string) bool { return true }); err == nil || updated {
			t.Fatalf("symlink accepted: %t %v", updated, err)
		}
	}
	if err := changeProject(projectID, func(p *Project) error {
		p.Config.Services[0].SecretRefs = map[string]string{"DATABASE_URL": "opaque"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	current, err := SnapshotProject(projectID)
	if err != nil {
		t.Fatal(err)
	}
	if updated, err := UpdateServiceEnvironmentFile(projectID, service.ServiceID, "DATABASE_URL", current.ConfigRevision, path, func(string, string) bool { return true }); err == nil || updated {
		t.Fatalf("secret reference accepted: %t %v", updated, err)
	}
	if err := changeProject(projectID, func(p *Project) error {
		p.Config.Services[0].SecretRefs = nil
		p.Config.Services[0].EnvBindings["DATABASE_URL"] = "unsafe\\x00saved-value"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	current, err = SnapshotProject(projectID)
	if err != nil {
		t.Fatal(err)
	}
	confirmed := false
	if updated, err := UpdateServiceEnvironmentFile(projectID, service.ServiceID, "DATABASE_URL", current.ConfigRevision, path, func(string, string) bool { confirmed = true; return true }); err == nil || updated || confirmed {
		t.Fatalf("unsafe saved value: update=%t confirm=%t err=%v", updated, confirmed, err)
	}
}

func TestUpdateServiceEnvironmentFileRejectsOtherServiceSecretRef(t *testing.T) {
	projectID := registerSecretServiceProject(t)
	project, err := SnapshotProject(projectID)
	if err != nil {
		t.Fatal(err)
	}
	service := project.Config.Services[0]
	service.EnvBindings = map[string]string{"DATABASE_URL": "saved-value"}
	if err := changeProject(projectID, func(p *Project) error {
		p.Config.Services[0] = service
		p.Config.Services[1].SecretRefs = map[string]string{"DATABASE_URL": "opaque"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	project, err = SnapshotProject(projectID)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(service.RootDir, ".env")
	original := []byte("DATABASE_URL=old\\n")
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	if updated, err := UpdateServiceEnvironmentFile(projectID, service.ServiceID, "DATABASE_URL", project.ConfigRevision, path, func(string, string) bool { return true }); err == nil || updated {
		t.Fatalf("other-service secret reference accepted: update=%t err=%v", updated, err)
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, original) {
		t.Fatalf("blocked update changed file: %q %v", got, err)
	}
}

func TestUpdateServiceEnvironmentFileWritesSpaceAndHashLiterally(t *testing.T) {
	projectID := registerSecretServiceProject(t)
	project, err := SnapshotProject(projectID)
	if err != nil {
		t.Fatal(err)
	}
	service := project.Config.Services[0]
	service.EnvBindings = map[string]string{"DATABASE_URL": "saved value # literal"}
	if err := changeProject(projectID, func(p *Project) error { p.Config.Services[0] = service; return nil }); err != nil {
		t.Fatal(err)
	}
	project, err = SnapshotProject(projectID)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(service.RootDir, ".env")
	if err := os.WriteFile(path, []byte("DATABASE_URL=old\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"saved value # literal", "updated value # literal"} {
		if err := changeProject(projectID, func(p *Project) error {
			p.Config.Services[0].EnvBindings["DATABASE_URL"] = value
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		project, err = SnapshotProject(projectID)
		if err != nil {
			t.Fatal(err)
		}
		updated, err := UpdateServiceEnvironmentFile(projectID, service.ServiceID, "DATABASE_URL", project.ConfigRevision, path, func(string, string) bool { return true })
		if err != nil || !updated {
			t.Fatalf("update=%t err=%v", updated, err)
		}
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		want := []byte("DATABASE_URL='" + value + "'\n")
		if !bytes.Equal(got, want) {
			t.Fatalf("file=%q want quoted saved value %q", got, want)
		}
		parsed, err := ParseEnvironmentImport(got)
		if err != nil || parsed["DATABASE_URL"] != value {
			t.Fatalf("parsed value=%q err=%v, want %q", parsed["DATABASE_URL"], err, value)
		}
	}
}

func TestUpdateServiceEnvironmentFileRejectsExchangedRootAfterConfirmation(t *testing.T) {
	projectID := registerSecretServiceProject(t)
	project, err := SnapshotProject(projectID)
	if err != nil {
		t.Fatal(err)
	}
	service := project.Config.Services[0]
	service.EnvBindings = map[string]string{"DATABASE_URL": "saved-value"}
	if err := changeProject(projectID, func(p *Project) error { p.Config.Services[0] = service; return nil }); err != nil {
		t.Fatal(err)
	}
	project, err = SnapshotProject(projectID)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(service.RootDir, ".env")
	if err := os.WriteFile(path, []byte("DATABASE_URL=old\n"), 0600); err != nil {
		t.Fatal(err)
	}
	updated, err := UpdateServiceEnvironmentFile(projectID, service.ServiceID, "DATABASE_URL", project.ConfigRevision, path, func(string, string) bool {
		moved := service.RootDir + ".moved"
		if renameErr := os.Rename(service.RootDir, moved); renameErr != nil {
			t.Skipf("selected root cannot be renamed while open: %v", renameErr)
		}
		if mkdirErr := os.Mkdir(service.RootDir, 0700); mkdirErr != nil {
			t.Fatal(mkdirErr)
		}
		return true
	})
	if err == nil || updated {
		t.Fatalf("same-path exchanged root accepted: update=%t err=%v", updated, err)
	}
}

func TestUpdateServiceEnvironmentFileProtectsConsumersAndRevision(t *testing.T) {
	projectID := registerSecretServiceProject(t)
	project, err := SnapshotProject(projectID)
	if err != nil {
		t.Fatal(err)
	}
	service := project.Config.Services[0]
	service.EnvBindings = map[string]string{"SAFE_KEY": "saved value # exact", "GITHUB_TOKEN": "provider-value"}
	if err := changeProject(projectID, func(p *Project) error { p.Config.Services[0] = service; return nil }); err != nil {
		t.Fatal(err)
	}
	project, err = SnapshotProject(projectID)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(service.RootDir, ".env")
	original := []byte("SAFE_KEY=old\n")
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name      string
		configure func(*ProjectConfig)
	}{
		{"provider", func(c *ProjectConfig) {}},
		{"endpoint", func(c *ProjectConfig) {
			c.BackendEndpoint = &BackendEndpointConfig{Mode: EndpointModeExternal, EndpointURL: "https://api.example.test", EndpointEnvKey: "SAFE_KEY"}
		}},
		{"default frontend", func(c *ProjectConfig) {
			c.Frontend = &FrontendConfig{ConnectionID: "conn_test", ProjectID: "project_test", Target: FrontendTargetPreview, EnvKey: "SAFE_KEY", RequestMode: FrontendRequestModeBrowser}
		}},
		{"URL action", func(c *ProjectConfig) { c.URLActions = []URLAction{{ID: "open", Kind: "env", Key: "SAFE_KEY"}} }},
		{"project environment", func(c *ProjectConfig) { c.Environment = map[string]string{"SAFE_KEY": "project-value"} }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := changeProject(projectID, func(p *Project) error {
				p.Config.Services[0] = service
				p.Config.BackendEndpoint = nil
				p.Config.Frontend = nil
				p.Config.URLActions = nil
				p.Config.Environment = nil
				tc.configure(&p.Config)
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			current, err := SnapshotProject(projectID)
			if err != nil {
				t.Fatal(err)
			}
			key := "SAFE_KEY"
			if tc.name == "provider" {
				key = "GITHUB_TOKEN"
			}
			confirmed := false
			updated, err := UpdateServiceEnvironmentFile(projectID, service.ServiceID, key, current.ConfigRevision, path, func(string, string) bool { confirmed = true; return true })
			if err == nil || updated || confirmed {
				t.Fatalf("protected update=%t confirm=%t err=%v", updated, confirmed, err)
			}
			got, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(got, original) {
				t.Fatalf("protected update changed file: %q %v", got, err)
			}
		})
	}
	if err := changeProject(projectID, func(p *Project) error {
		p.Config.Services[0] = service
		p.Config.BackendEndpoint = nil
		p.Config.Frontend = nil
		p.Config.URLActions = nil
		p.Config.Environment = nil
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	current, err := SnapshotProject(projectID)
	if err != nil {
		t.Fatal(err)
	}
	updated, err := UpdateServiceEnvironmentFile(projectID, service.ServiceID, "SAFE_KEY", current.ConfigRevision, path, func(string, string) bool { return true })
	if err != nil || !updated {
		t.Fatalf("saved update=%t err=%v", updated, err)
	}
	want := []byte("SAFE_KEY='saved value # exact'\n")
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("saved value output=%q err=%v want=%q", got, err, want)
	}
	if updated, err := UpdateServiceEnvironmentFile(projectID, service.ServiceID, "SAFE_KEY", current.ConfigRevision, path, func(string, string) bool { t.Fatal("no-op prompted confirmation"); return true }); err != nil || updated {
		t.Fatalf("repeat update=%t err=%v", updated, err)
	}
	if updated, err := UpdateServiceEnvironmentFile(projectID, service.ServiceID, "SAFE_KEY", current.ConfigRevision, filepath.Join(service.RootDir, "config.txt"), func(string, string) bool { t.Fatal("non-service file prompted confirmation"); return true }); err == nil || updated {
		t.Fatalf("non-environment file update=%t err=%v", updated, err)
	}
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	confirmed := false
	if updated, err := UpdateServiceEnvironmentFile(projectID, service.ServiceID, "SAFE_KEY", current.ConfigRevision, path, func(string, string) bool {
		confirmed = true
		return changeProject(projectID, func(p *Project) error {
			p.Config.Publishing.RequiresSSE = !p.Config.Publishing.RequiresSSE
			p.ConfigRevision++
			return nil
		}) == nil
	}); err == nil || updated || !confirmed {
		t.Fatalf("stale confirmed update=%t confirm=%t err=%v", updated, confirmed, err)
	}
	got, err = os.ReadFile(path)
	if err != nil || !bytes.Equal(got, original) {
		t.Fatalf("stale revision changed file: %q %v", got, err)
	}
}

func TestUpdateServiceEnvironmentFileRejectsAdmissionAndMalformedRequests(t *testing.T) {
	projectID := registerSecretServiceProject(t)
	project, err := SnapshotProject(projectID)
	if err != nil {
		t.Fatal(err)
	}
	service := project.Config.Services[0]
	service.EnvBindings = map[string]string{"DATABASE_URL": "saved-value"}
	if err := changeProject(projectID, func(p *Project) error { p.Config.Services[0] = service; return nil }); err != nil {
		t.Fatal(err)
	}
	project, err = SnapshotProject(projectID)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(service.RootDir, ".env")
	original := []byte("DATABASE_URL=old\n")
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	invoke := func(id, key string, confirm func(string, string) bool) (bool, error) {
		return UpdateServiceEnvironmentFile(projectID, id, key, project.ConfigRevision, path, confirm)
	}
	for _, tc := range []struct {
		name, id, key string
		confirm       func(string, string) bool
	}{
		{"nil confirmation", service.ServiceID, "DATABASE_URL", nil},
		{"invalid key", service.ServiceID, "BAD=KEY", func(string, string) bool { return true }},
		{"missing service", "missing-service", "DATABASE_URL", func(string, string) bool { return true }},
	} {
		if updated, err := invoke(tc.id, tc.key, tc.confirm); err == nil || updated {
			t.Errorf("%s: update=%t err=%v", tc.name, updated, err)
		}
	}
	admission, err := AcquireProjectAdmission(projectID, "test busy environment update")
	if err != nil {
		t.Fatal(err)
	}
	if updated, err := invoke(service.ServiceID, "DATABASE_URL", func(string, string) bool { t.Error("busy update prompted confirmation"); return true }); err == nil || updated {
		t.Errorf("busy admission: update=%t err=%v", updated, err)
	}
	admission.Release()
	for _, key := range []string{"VITE_API_URL", "GITHUB_TOKEN"} {
		if updated, err := invoke(service.ServiceID, key, func(string, string) bool { t.Errorf("protected key %s prompted confirmation", key); return true }); err == nil || updated {
			t.Errorf("protected key %s: update=%t err=%v", key, updated, err)
		}
	}
	for _, content := range [][]byte{[]byte("DATABASE_URL='unterminated\n"), []byte("DATABASE_URL=one\nDATABASE_URL=two\n")} {
		if err := os.WriteFile(path, content, 0600); err != nil {
			t.Fatal(err)
		}
		if updated, err := invoke(service.ServiceID, "DATABASE_URL", func(string, string) bool { return true }); err == nil || updated {
			t.Errorf("invalid saved syntax %q: update=%t err=%v", content, updated, err)
		}
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if updated, err := invoke(service.ServiceID, "DATABASE_URL", func(string, string) bool { return true }); err == nil || updated {
		t.Errorf("directory accepted: update=%t err=%v", updated, err)
	}
}

func TestUpdateServiceEnvironmentFilePreservesAmbiguousInlineComment(t *testing.T) {
	projectID := registerSecretServiceProject(t)
	project, err := SnapshotProject(projectID)
	if err != nil {
		t.Fatal(err)
	}
	service := project.Config.Services[0]
	service.EnvBindings = map[string]string{"DATABASE_URL": "saved-value"}
	if err := changeProject(projectID, func(p *Project) error { p.Config.Services[0] = service; return nil }); err != nil {
		t.Fatal(err)
	}
	project, err = SnapshotProject(projectID)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(service.RootDir, ".env")
	original := []byte("DATABASE_URL=old # keep this comment\n")
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	if updated, err := UpdateServiceEnvironmentFile(projectID, service.ServiceID, "DATABASE_URL", project.ConfigRevision, path, func(string, string) bool { return true }); err == nil || updated {
		t.Fatalf("ambiguous inline comment accepted: update=%t err=%v", updated, err)
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, original) {
		t.Fatalf("ambiguous input changed: %q %v", got, err)
	}
}

func TestUpdateServiceEnvironmentFileParserBoundaryFixtures(t *testing.T) {
	for _, tc := range []struct {
		name    string
		content []byte
		want    []byte
	}{
		{
			name:    "BOM on first assignment without final newline",
			content: []byte("\xef\xbb\xbfDATABASE_URL=old"),
			want:    []byte("\xef\xbb\xbfDATABASE_URL=saved-value"),
		},
		{name: "missing target", content: []byte("OTHER_KEY=old\n")},
		{name: "CR-only multiline ambiguity", content: []byte("OTHER_KEY=old\rDATABASE_URL=old\r")},
		{name: "case-only duplicate", content: []byte("DATABASE_URL=old\ndatabase_url=old\n")},
		{name: "malformed unrelated syntax", content: []byte("OTHER_KEY=old\nnot-an-assignment\nDATABASE_URL=old\n")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			projectID := registerSecretServiceProject(t)
			project, err := SnapshotProject(projectID)
			if err != nil {
				t.Fatal(err)
			}
			service := project.Config.Services[0]
			service.EnvBindings = map[string]string{"DATABASE_URL": "saved-value"}
			if err := changeProject(projectID, func(p *Project) error { p.Config.Services[0] = service; return nil }); err != nil {
				t.Fatal(err)
			}
			project, err = SnapshotProject(projectID)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(service.RootDir, ".env")
			if err := os.WriteFile(path, tc.content, 0600); err != nil {
				t.Fatal(err)
			}

			updated, err := UpdateServiceEnvironmentFile(projectID, service.ServiceID, "DATABASE_URL", project.ConfigRevision, path, func(string, string) bool { return true })
			got, readErr := os.ReadFile(path)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if tc.want == nil {
				if err == nil || updated || !bytes.Equal(got, tc.content) {
					t.Fatalf("rejected update=%t err=%v file=%q; want unchanged %q", updated, err, got, tc.content)
				}
				return
			}
			if err != nil || !updated || !bytes.Equal(got, tc.want) {
				t.Fatalf("update=%t err=%v file=%q; want exact %q", updated, err, got, tc.want)
			}
		})
	}
}
