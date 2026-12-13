package runtimehost

import (
	"context"
	"errors"
	"github.com/google/uuid"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"github.com/otuschhoff/piclib/internal/catalog"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSharedLibraryScanCopyMetadataAndViewerInBothModes(t *testing.T) {
	for _, mode := range []string{"combined", "server-only"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			library := filepath.Join(t.TempDir(), "state")
			h, s, owner, engine, original, file := productionMediaHost(t, library)
			setupOwner(t, owner)
			passwordLogin(t, owner, testPassword)
			alice := createNamed(t, owner, "alice", "editor")
			createNamed(t, owner, "bobby", "editor")
			createNamed(t, owner, "reader", "viewer")
			a, b, v := clientFor(t, h.browser.url), clientFor(t, h.browser.url), clientFor(t, h.browser.url)
			namedLogin(t, a, "alice")
			namedLogin(t, b, "bobby")
			namedLogin(t, v, "reader")
			if mode == "server-only" {
				if err := h.desktop.stop(); err != nil {
					t.Fatal(err)
				}
				h.mu.Lock()
				h.desktop = nil
				h.mu.Unlock()
			}
			if second, err := catalog.Open(ctx, library); err == nil {
				second.Close()
				t.Fatal("second catalog writer admitted")
			}
			destPath := filepath.Join(t.TempDir(), "managed")
			if err := os.Mkdir(destPath, 0700); err != nil {
				t.Fatal(err)
			}
			dest, err := engine.Authorize(ctx, destPath)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.ConfigureRoot(ctx, dest.ID, dest.Revision, "managed", true); err != nil {
				t.Fatal(err)
			}
			dest, err = s.AuthorizedRoot(ctx, dest.ID)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.SetWriteAuthority(ctx, dest.ID, dest.Revision, true); err != nil {
				t.Fatal(err)
			}
			scanPath := t.TempDir()
			data, err := os.ReadFile(original)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(scanPath, "independent.jpg"), data, 0600); err != nil {
				t.Fatal(err)
			}
			scanRoot, err := engine.Authorize(ctx, scanPath)
			if err != nil {
				t.Fatal(err)
			}
			observation, err := s.ObservedFile(ctx, catalog.ID(file.ID))
			if err != nil {
				t.Fatal(err)
			}
			input := OrganizationCommand{Photos: []string{string(observation.PhotoID)}, Files: []string{file.ID}, RootID: string(dest.ID), Prefix: "Imported"}
			preview := decodeResponse[OrganizationResult](t, a.call("POST", "/api/v1/organization/preview", encoded(t, input), 200))
			if !preview.CanApply {
				t.Fatal(preview)
			}
			input.Token = preview.Token
			b.call("POST", "/api/v1/organization/apply", encoded(t, OrganizationApplyCommand{Preview: input, RequestID: uuid.NewString(), Mode: "copy", Confirmed: true}), 409).Body.Close()
			a.call("POST", "/api/v1/organization/apply", encoded(t, OrganizationApplyCommand{Preview: input, RequestID: uuid.NewString(), Mode: "move", Confirmed: true}), 403).Body.Close()
			entered, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			defer once.Do(func() { close(release) })
			h.operations.Fault = func(stage string, _ int) error {
				if stage == "before_copy" {
					close(entered)
					<-release
				}
				return nil
			}
			request := OrganizationApplyCommand{Preview: input, RequestID: uuid.NewString(), Mode: "copy", Confirmed: true}
			operation := decodeResponse[OperationDTO](t, a.call("POST", "/api/v1/organization/apply", encoded(t, request), 200))
			select {
			case <-entered:
			case <-time.After(5 * time.Second):
				t.Fatal("copy did not start")
			}
			owner.call("POST", "/api/v1/organization/apply", encoded(t, request), 403).Body.Close()
			b.call("GET", "/api/v1/operations/"+request.RequestID+"/items", "", 403).Body.Close()
			ops := decodeResponse[OperationList](t, b.call("GET", "/api/v1/operations", "", 200))
			if len(ops.Operations) != 0 {
				t.Fatal("another user's requests leaked", ops)
			}
			v.call("GET", "/api/v1/library/browse", "", 200).Body.Close()
			url := "/api/v1/library/photos/" + string(observation.PhotoID) + "/metadata"
			metadata := decodeResponse[MetadataResult](t, b.call("GET", url, "", 200))
			title := "Shared annotation during active copy"
			otherTitle := "Competing editor annotation during copy"
			raceMetadataEdits(t, url, []*testClient{a, b}, []string{
				encoded(t, MetadataCommand{ExpectedRevision: metadata.Revision, ExpectedPolicyRevision: metadata.PolicyRevision, Description: &title, Clear: []string{}}),
				encoded(t, MetadataCommand{ExpectedRevision: metadata.Revision, ExpectedPolicyRevision: metadata.PolicyRevision, Description: &otherTitle, Clear: []string{}}),
			})
			winner, err := s.Photo(ctx, observation.PhotoID)
			if err != nil {
				t.Fatal(err)
			}
			if winner.Description != title && winner.Description != otherTitle {
				t.Fatal("neither proposed edit was preserved", winner.Description)
			}
			title = winner.Description
			b.call("POST", "/api/v1/scans/start", encoded(t, ScanCommand{RootID: file.RootID, RequestKey: uuid.NewString()}), 503).Body.Close()
			scan := decodeResponse[JobDTO](t, b.call("POST", "/api/v1/scans/start", encoded(t, ScanCommand{RootID: string(scanRoot.ID), RequestKey: uuid.NewString()}), 200))
			if scan.ActorName != "bobby" || scan.ActorID == "" {
				t.Fatal("job attribution missing", scan)
			}

			until := time.Now().Add(5 * time.Second)
			for {
				job, err := s.Job(ctx, catalog.ID(scan.ID))
				if err != nil {
					t.Fatal(err)
				}
				if job.State == "completed" {
					break
				}
				if time.Now().After(until) {
					t.Fatal("concurrent scan stalled", job)
				}
				time.Sleep(10 * time.Millisecond)
			}
			v.call("GET", "/api/v1/media/files/"+file.ID+"/original?revision="+file.SourceRevision, "", 200).Body.Close()
			target := "completed"
			if mode == "server-only" {
				owner.call("POST", "/api/v1/users", encoded(t, PrincipalCommand{ID: alice.ID, Username: alice.Username, Role: "viewer", ExpectedRevision: alice.Revision}), 200).Body.Close()
				a.call("GET", "/api/v1/library", "", 401).Body.Close()
				target = "needs_review"
			}
			once.Do(func() { close(release) })
			var op catalog.Operation
			if target == "completed" {
				op = waitOperation(t, s, request.RequestID, target)
			} else {
				deadline := time.Now().Add(5 * time.Second)
				for {
					op, err = s.Operation(ctx, request.RequestID)
					if err != nil {
						t.Fatal(err)
					}
					job, err := s.Job(ctx, *op.Job)
					if err != nil {
						t.Fatal(err)
					}
					if op.State == target && job.State == "cancelled" {
						break
					}
					if time.Now().After(deadline) {
						t.Fatal("revoked operation did not settle", op.State, job.State)
					}
					time.Sleep(10 * time.Millisecond)
				}
			}
			path := filepath.Join(destPath, op.Plan.Files[0].Destination)
			if target == "completed" {
				if _, err := os.Stat(path); err != nil {
					t.Fatal(err)
				}
			} else if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("revoked worker published", err)
			}
			if _, err := os.Stat(original); err != nil {
				t.Fatal("unmanaged original changed", err)
			}
			current := decodeResponse[MetadataResult](t, v.call("GET", url, "", 200))
			if current.Description != title {
				t.Fatal("metadata projection lost", current)
			}
			photo, err := s.Photo(ctx, observation.PhotoID)
			if err != nil || photo.Description != title {
				t.Fatal("concurrent metadata lost", photo, err)
			}
			b.call("GET", "/api/v1/jobs/"+operation.JobID, "", 200).Body.Close()
		})
	}
}

func raceMetadataEdits(t *testing.T, path string, clients []*testClient, bodies []string) {
	t.Helper()
	type outcome struct {
		status int
		err    error
	}
	start := make(chan struct{})
	results := make(chan outcome, len(clients))
	for i, client := range clients {
		request, err := http.NewRequest("POST", client.base+path, strings.NewReader(bodies[i]))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Origin", client.base)
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("X-Piclib-CSRF", client.session.CSRF)
		go func() {
			<-start
			response, err := client.client.Do(request)
			if err != nil {
				results <- outcome{err: err}
				return
			}
			_, readErr := io.Copy(io.Discard, response.Body)
			results <- outcome{response.StatusCode, errors.Join(readErr, response.Body.Close())}
		}()
	}
	close(start)
	success, conflicts := 0, 0
	for range clients {
		result := <-results
		if result.err != nil {
			t.Fatal(result.err)
		}
		switch result.status {
		case 200:
			success++
		case 409:
			conflicts++
		default:
			t.Fatal("unexpected simultaneous metadata result", result.status)
		}
	}
	if success != 1 || conflicts != 1 {
		t.Fatal("metadata updates did not enforce revisions", success, conflicts)
	}
}
