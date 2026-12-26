package process

import (
	"context"
	"testing"
)

func TestNaturalCommandExitReleasesWindowsJob(t *testing.T) {
	for _, helper := range []string{"output", "fail"} {
		t.Run(helper, func(t *testing.T) {
			run, err := StartCommand(context.Background(), commandHelperConfig(t, helper), nil)
			if err != nil {
				t.Fatal(err)
			}
			WaitCommand(run)
			if _, retained := activeJobs.Load(run.PID); retained {
				cleanupWindowsJob(run.PID)
				t.Fatalf("job for completed child %d was not released", run.PID)
			}
		})
	}
}
