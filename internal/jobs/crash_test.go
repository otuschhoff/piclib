package jobs

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/source"
)

func TestKilledWorkerResumesCommittedItems(t *testing.T) {
	ctx := context.Background()
	if library := os.Getenv("PICLIB_JOBS_CRASH_CHILD"); library != "" {
		store, err := catalog.Open(ctx, library)
		if err != nil {
			t.Fatal(err)
		}
		_, err = New(ctx, store, library, nil, Handler{Kind: VerifyKind, Pool: "io", Run: func(_ context.Context, _ source.Root, _ catalog.JobItem, progress func(int64) error) (source.Result, error) {
			if err := progress(3); err != nil {
				return source.Result{}, err
			}
			fmt.Println("PICLIB_JOB_CHECKPOINT")
			select {}
		}})
		if err != nil {
			t.Fatal(err)
		}
		select {}
	}
	base := t.TempDir()
	library := filepath.Join(base, "state")
	path := filepath.Join(base, "photos")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "one.jpg"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	store, err := catalog.Open(ctx, library)
	if err != nil {
		t.Fatal(err)
	}
	root, err := source.Authorize(path, library)
	if err != nil {
		t.Fatal(err)
	}
	auth, err := store.AuthorizeRoot(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	sig, err := root.Inspect("one.jpg")
	if err != nil {
		t.Fatal(err)
	}
	id, err := store.CreateJob(ctx, catalog.Job{Key: "crash-request", Intent: "crash", Kind: VerifyKind, Pool: "io", RootID: auth.ID, RootRevision: auth.Revision}, []catalog.JobItem{{Path: "one.jpg", Signature: sig}})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	childCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(childCtx, os.Args[0], "-test.run=^TestKilledWorkerResumesCommittedItems$")
	cmd.Env = append(os.Environ(), "PICLIB_JOBS_CRASH_CHILD="+library)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			cmd.Process.Kill()
			cmd.Wait()
		}
	})
	scanner := bufio.NewScanner(out)
	seen := false
	for scanner.Scan() {
		if strings.Contains(scanner.Text(), "PICLIB_JOB_CHECKPOINT") {
			seen = true
			break
		}
	}
	if !seen {
		t.Fatalf("child did not persist checkpoint: %v", scanner.Err())
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err == nil {
		t.Fatal("killed worker exited successfully")
	}
	reopened, err := catalog.Open(ctx, library)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	before, items, err := reopened.JobSnapshot(ctx, id, 0, 200)
	if err != nil || before.State != "running" || len(items) != 1 || items[0].Bytes != 3 || items[0].SHA256 != "" {
		t.Fatalf("checkpoint before recovery: %+v %+v %v", before, items, err)
	}
	engine, err := New(ctx, reopened, library, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	job := terminal(t, reopened, id)
	if job.State != "completed" || job.Completed != 1 {
		t.Fatalf("crash recovery: %+v", job)
	}
}
