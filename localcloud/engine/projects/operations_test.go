package projects

import (
	"os"
	"testing"
	"time"

	"localcloud/engine/operations"
)

func TestProjectOperationCancelTerminatesChildAndStateSurvivesReload(t *testing.T) {
	dir := t.TempDir()
	ResetForTesting(dir)
	config := ProjectConfig{
		Run: testConfig(3130, 512), Health: DefaultHealthConfig(), Publishing: DefaultPublishingConfig(),
		Services: []ServiceConfig{{
			ServiceID: "web", Role: ServiceRoleWeb, RootDir: dir, RuntimeKind: RuntimeKindNative,
			Runtime: ServiceRuntimeNode, DevCommand: &StructuredCommand{
				Executable: os.Args[0], Args: []string{"-test.run=^TestProjectOperationHelper$"},
			},
			EnvBindings: map[string]string{"LOCALCLOUD_PROJECT_OPERATION_HELPER": "1"},
			Port:        3130, BindAddress: "127.0.0.1", Health: DefaultHealthConfig(), MemoryMB: 512, CPUCores: 1,
		}},
		AuthorizedRoots: []string{dir},
	}
	projectID, err := RegisterProjectWithConfig(testScan("operations"), config)
	if err != nil {
		t.Fatal(err)
	}
	state, err := StartApplicationOperation(projectID, 1, ApplicationCallbacks{})
	if err != nil {
		t.Fatal(err)
	}
	if state.Kind != "application-start" || state.Status != string(operations.StatusRunning) || state.ProjectID != projectID || state.ConfigRevision != 1 {
		t.Fatalf("unexpected initial operation state: %+v", state)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		projectState, stateErr := projectStateForTest(projectID)
		if stateErr == nil && len(projectState.Services) == 1 && projectState.Services[0].Status == "running" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	projectState, err := projectStateForTest(projectID)
	if err != nil || len(projectState.Services) != 1 || projectState.Services[0].Status != "running" {
		t.Fatalf("child did not start: project=%+v err=%v", projectState, err)
	}
	if err := CancelProjectOperation(state.ID); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		current, getErr := GetProjectOperation(state.ID)
		if getErr == nil && current.Status != string(operations.StatusRunning) {
			state = current
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if state.Status != string(operations.StatusCanceled) || state.ErrorCode != "start_failed" {
		t.Fatalf("canceled operation state = %+v", state)
	}
	projectState, err = projectStateForTest(projectID)
	if err != nil || projectState.ProcessStatus != "stopped" || len(projectState.Services) != 1 || projectState.Services[0].Status != "stopped" {
		t.Fatalf("application did not stop after operation cancel: %+v err=%v", projectState, err)
	}
	reloaded, err := GetProjectOperation(state.ID)
	if err != nil || reloaded.ID != state.ID || reloaded.Status != string(operations.StatusCanceled) {
		t.Fatalf("operation state did not survive reload: %+v err=%v", reloaded, err)
	}
}

func projectStateForTest(projectID string) (ProjectState, error) {
	for _, state := range ListProjects() {
		if state.ProjectID == projectID {
			return state, nil
		}
	}
	return ProjectState{}, os.ErrNotExist
}

func TestProjectOperationHelper(t *testing.T) {
	if os.Getenv("LOCALCLOUD_PROJECT_OPERATION_HELPER") != "1" {
		return
	}
	time.Sleep(10 * time.Second)
}

func TestProjectAdmissionAllowsOneConflictingMutation(t *testing.T) {
	first, err := AcquireProjectAdmission("admission-project", "start")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := AcquireProjectAdmission("admission-project", "settings edit"); err == nil {
		t.Fatal("expected second conflicting operation to be rejected")
	}
	first.Release()
	first.Release()
	second, err := AcquireProjectAdmission("admission-project", "settings edit")
	if err != nil {
		t.Fatal(err)
	}
	second.Release()
}

func TestUnknownFrontendDeploymentRemainsRecoverable(t *testing.T) {
	projectID := registerSecretServiceProject(t)
	project, err := SnapshotProject(projectID)
	if err != nil {
		t.Fatal(err)
	}
	project.Config.Frontend = &FrontendConfig{
		ConnectionID: "conn", ProjectID: "prj", TeamID: "team", Target: FrontendTargetPreview,
		Branch: "main", EnvKey: "API_URL", RequestMode: FrontendRequestModeServer,
	}
	project.Config.Publishing.Mode = PublishingModeTemporary
	project.Config.Publishing.Target = PublicationTargetAPI
	if err := UpdateProjectSettings(projectID, project.Config, project.ConfigRevision); err != nil {
		t.Fatal(err)
	}
	operation, err := BeginFrontendDeployment(projectID)
	if err != nil {
		t.Fatal(err)
	}
	if operation.Phase != "creating" || operation.Target != PublicationTargetAPI || operation.TeamID != "team" || operation.ProjectID != "prj" || operation.SourceIdentity == "" || operation.EndpointSnapshot == "" {
		t.Fatalf("deployment recovery metadata was incomplete: %+v", operation)
	}
	if err := FinishFrontendDeployment(projectID, operation.OperationID, "dpl_unknown", "https://example.vercel.app", "unknown", "creation outcome unknown"); err != nil {
		t.Fatal(err)
	}
	current, err := SnapshotProject(projectID)
	if err != nil {
		t.Fatal(err)
	}
	if current.Deployment == nil || current.Deployment.Status != "unknown" || current.Deployment.DeploymentID != "dpl_unknown" {
		t.Fatalf("unknown deployment was not retained: %+v", current.Deployment)
	}
	if err := UpdateProjectSettings(projectID, current.Config, current.ConfigRevision); err == nil {
		t.Fatal("expected settings edit to require deployment reconciliation")
	}
	retained, err := SnapshotProject(projectID)
	if err != nil {
		t.Fatal(err)
	}
	if retained.Deployment == nil || retained.Deployment.OperationID != operation.OperationID || retained.Deployment.Status != "unknown" {
		t.Fatalf("unresolved deployment was erased by settings refresh: %+v", retained.Deployment)
	}
	if err := savePersisted(); err != nil {
		t.Fatal(err)
	}
	ResetForTesting(registry.storageDir)
	if err := LoadPersisted(); err != nil {
		t.Fatal(err)
	}
	reloaded, err := SnapshotProject(projectID)
	if err != nil || reloaded.Deployment == nil || reloaded.Deployment.Status != "unknown" || reloaded.Deployment.DeploymentID != "dpl_unknown" {
		t.Fatalf("unknown deployment did not survive restart: %+v err=%v", reloaded.Deployment, err)
	}
}
