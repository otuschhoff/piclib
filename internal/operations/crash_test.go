package operations

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"testing"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/source"
)

func TestOperationCrashHelper(t *testing.T) {
	library := os.Getenv("PICLIB_OPERATION_CRASH_LIBRARY")
	if library == "" {
		return
	}
	store, err := catalog.Open(context.Background(), library)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	op, err := store.Operation(context.Background(), os.Getenv("PICLIB_OPERATION_CRASH_ID"))
	if err != nil {
		t.Fatal(err)
	}
	e := Engine{Store: store, Library: library, Fault: func(stage string, _ int) error {
		if stage == os.Getenv("PICLIB_OPERATION_CRASH_STAGE") {
			os.Exit(99)
		}
		return nil
	}}
	if _, err := e.run(context.Background(), source.Root{}, catalog.JobItem{JobID: *op.Job}, nil); err != nil {
		t.Fatal(err)
	}
}
func TestAbruptProcessDeathResumesDurableCheckpoints(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, stage := range []string{"temporary", "verified", "published", "before_catalog", "cataloged", "source_renamed", "retired"} {
		t.Run(stage, func(t *testing.T) {
			e, op, original := operationFixture(t, "move")
			if err := e.Store.Close(); err != nil {
				t.Fatal(err)
			}
			child := exec.Command(executable, "-test.run=^TestOperationCrashHelper$")
			child.Env = append(os.Environ(), "PICLIB_OPERATION_CRASH_LIBRARY="+e.Library, "PICLIB_OPERATION_CRASH_ID="+op.ID, "PICLIB_OPERATION_CRASH_STAGE="+stage)
			output, err := child.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 99 {
				t.Fatalf("hard interruption not exercised: %v: %s", err, output)
			}
			store, err := catalog.Open(context.Background(), e.Library)
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			e.Store = store
			if _, err := e.run(context.Background(), source.Root{}, catalog.JobItem{JobID: *op.Job}, nil); err != nil {
				t.Fatal("hard-crash replay", err)
			}
			current, err := store.Operation(context.Background(), op.ID)
			if err != nil || current.State != "completed" {
				t.Fatal("durable publication lost", err)
			}
			current.Mode = "undo"
			if _, err := e.undo(context.Background(), current); err != nil {
				t.Fatal("hard-crash restore", err)
			}
			if data, err := os.ReadFile(original); err != nil || string(data) != "synthetic verified photo payload" {
				t.Fatal("original lost through process death", err)
			}
		})
	}
}
