//go:build integration

package native_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/otuschhoff/piclib/internal/runtimehost"
	"github.com/otuschhoff/piclib/internal/testutil"
)

func TestReadOnlyJobsAcrossExecutableRestart(t *testing.T) {
	source := t.TempDir()
	path := filepath.Join(source, "fixture.jpg")
	if err := os.WriteFile(path, []byte("explicit synthetic verification fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	process := testutil.StartRuntime(t, "--server", "--authorize-root="+source)
	client := testutil.PairRuntime(t, process.Access(t))
	response := client.Request(t, "GET", "/api/v1/roots", "", 200)
	var roots runtimehost.RootList
	if err := json.NewDecoder(response.Body).Decode(&roots); err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if len(roots.Roots) != 1 || roots.Roots[0].Availability != "available" {
		t.Fatalf("sources: %+v", roots)
	}
	command, _ := json.Marshal(runtimehost.VerifyCommand{RootID: roots.Roots[0].ID, Paths: []string{"fixture.jpg", "missing.jpg"}, RequestKey: "executable-job-fixture"})
	response = client.Request(t, "POST", "/api/v1/jobs/verify", string(command), 200)
	var job runtimehost.JobDTO
	if err := json.NewDecoder(response.Body).Decode(&job); err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	var detail runtimehost.JobDetail
	deadline := time.Now().Add(5 * time.Second)
	for {
		response = client.Request(t, "GET", "/api/v1/jobs/"+job.ID, "", 200)
		if err := json.NewDecoder(response.Body).Decode(&detail); err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if detail.Job.State == "completed_with_errors" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("job did not finish: %+v", detail)
		}
		time.Sleep(20 * time.Millisecond)
	}
	hash := sha256.Sum256([]byte("explicit synthetic verification fixture"))
	if detail.Job.Completed != 1 || detail.Job.Failed != 1 || len(detail.Items) != 2 || detail.Items[0].SHA256 != hex.EncodeToString(hash[:]) || detail.Items[1].ErrorCode != "file_missing" {
		t.Fatalf("partial outcomes: %+v", detail)
	}
	process.Signal(t, os.Interrupt)
	process.Wait(t)
	next := testutil.StartRuntime(t, "--server", "--library="+process.Library, "--revoke-root="+roots.Roots[0].ID)
	next.Library = process.Library
	client = testutil.PairRuntime(t, next.Access(t))
	response = client.Request(t, "GET", "/api/v1/jobs/"+job.ID, "", 200)
	var retained runtimehost.JobDetail
	if err := json.NewDecoder(response.Body).Decode(&retained); err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if retained.Job.State != detail.Job.State || retained.Items[0].SHA256 != detail.Items[0].SHA256 {
		t.Fatalf("restart lost outcomes: %+v", retained)
	}
	response = client.Request(t, "GET", "/api/v1/roots", "", 200)
	if err := json.NewDecoder(response.Body).Decode(&roots); err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if len(roots.Roots) != 1 || roots.Roots[0].Active {
		t.Fatalf("startup revoke ignored: %+v", roots)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "explicit synthetic verification fixture" {
		t.Fatalf("source changed: %q %v", data, err)
	}
}
