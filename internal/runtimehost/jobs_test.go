package runtimehost

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/otuschhoff/piclib/internal/jobs"
)

type reportedDecodeFailure struct{}

func (reportedDecodeFailure) Error() string { return "decoder failure" }
func (reportedDecodeFailure) DecodeFailure() (string, string) {
	return "raw_unsupported", "Unsupported capture mode"
}

func TestDecoderFailureSurvivesHTTPBoundary(t *testing.T) {
	response := httptest.NewRecorder()
	(&listener{}).jobProblem(response, fmt.Errorf("render: %w", reportedDecodeFailure{}))
	var problem APIProblem
	if err := json.Unmarshal(response.Body.Bytes(), &problem); err != nil {
		t.Fatal(err)
	}
	if response.Code != 409 || problem.Code != "raw_unsupported" || problem.Error != "Unsupported capture mode" {
		t.Fatalf("decoder reason lost: %d %+v", response.Code, problem)
	}
}

func TestAuthorizedJobsAPIAndNativeRootBoundary(t *testing.T) {
	h, store, desktop := productionHost(t)
	engine, err := jobs.New(context.Background(), store, h.root, h.Invalidate)
	if err != nil {
		t.Fatal(err)
	}
	h.SetJobs(engine)
	t.Cleanup(func() {
		h.Close()
		if err := engine.Close(); err != nil {
			t.Error(err)
		}
	})
	path := filepath.Join(t.TempDir(), "source")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "photo.jpg"), []byte("owned fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(AuthorizeCommand{Path: path})
	desktop.call("POST", "/api/v1/desktop/roots/authorize", string(body), 200).Body.Close()
	if err := h.StartBrowser("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	anonymous := clientFor(t, h.browser.url)
	for _, endpoint := range []string{"/api/v1/jobs", "/api/v1/jobs/1", "/api/v1/roots", "/api/v1/jobs/verify", "/api/v1/jobs/1/cancel", "/api/v1/jobs/1/retry", "/api/v1/roots/1/revoke"} {
		for _, method := range []string{"GET", "POST", "PUT", "DELETE"} {
			anonymous.call(method, endpoint, `{}`, 401).Body.Close()
		}
	}
	browser := browserClient(t, h)
	browser.call("POST", "/api/v1/desktop/roots/authorize", string(body), 404).Body.Close()
	roots := decodeResponse[RootList](t, browser.call("GET", "/api/v1/roots", "", 200))
	if len(roots.Roots) != 1 || roots.Roots[0].Availability != "available" || strings.Contains(roots.Roots[0].Name, path) {
		t.Fatalf("roots: %+v", roots)
	}
	browser.call("POST", "/api/v1/roots/"+roots.Roots[0].ID+"/revoke", `{"expectedRevision":"1"}`, 404).Body.Close()
	command, _ := json.Marshal(VerifyCommand{RootID: roots.Roots[0].ID, Paths: []string{"photo.jpg", "missing.jpg"}, RequestKey: "api-fixture"})
	job := decodeResponse[JobDTO](t, browser.call("POST", "/api/v1/jobs/verify", string(command), 200))
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	var detail JobDetail
	for {
		detail = decodeResponse[JobDetail](t, browser.call("GET", "/api/v1/jobs/"+job.ID, "", 200))
		if detail.Job.State == "completed_with_errors" {
			break
		}
		select {
		case <-deadline.C:
			t.Fatalf("job did not finish: %+v", detail)
		case <-time.After(10 * time.Millisecond):
		}
	}
	if detail.Job.Completed != 1 || detail.Job.Failed != 1 || len(detail.Items) != 2 || detail.Items[0].SHA256 == "" || detail.Items[1].ErrorCode != "file_missing" {
		t.Fatalf("job detail: %+v", detail)
	}
	duplicate := decodeResponse[JobDTO](t, browser.call("POST", "/api/v1/jobs/verify", string(command), 200))
	if duplicate.ID != job.ID {
		t.Fatal("HTTP retry duplicated work")
	}
	browser.call("GET", "/api/v1/jobs?offset=1", "", 400).Body.Close()
	browser.call("GET", "/api/v1/jobs/"+job.ID+"?after=-1", "", 400).Body.Close()
	browser.call("POST", "/api/v1/jobs/verify", `{"rootId":"1","paths":["../escape"],"requestKey":"unsafe-key"}`, 400).Body.Close()
}
