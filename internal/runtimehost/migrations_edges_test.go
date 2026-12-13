package runtimehost

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/importers/migration"
)

func TestMigrationPreservesUnavailableIdentity(t *testing.T) {
	for _, scenario := range []string{"hash", "role", "kind", "album-kind"} {
		t.Run(scenario, func(t *testing.T) {
			_, s, c, engine, original, file := productionMediaHost(t)
			ctx := context.Background()
			data, err := os.ReadFile(original)
			if err != nil {
				t.Fatal(err)
			}
			m := normalizedFixture(file, fmt.Sprintf("%x", sha256.Sum256(data)))
			m.Assets = m.Assets[1:]
			m.Albums = nil
			if scenario == "album-kind" {
				m.Albums = []migration.Album{{ID: "album", Kind: "manual", Name: "Original album", Assets: []string{"cloud"}}}
			}
			r := &m.Assets[0].Versions[0].Resources[0]
			r.SHA256 = strings.Repeat("f", 64)
			dir := filepath.Join(t.TempDir(), "managed")
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			dest, err := engine.Authorize(ctx, dir)
			if err != nil {
				t.Fatal(err)
			}
			dest = managedTestRoot(t, s, dest)
			if err := s.SetWriteAuthority(ctx, dest.ID, dest.Revision, true); err != nil {
				t.Fatal(err)
			}
			p := migrationPreviewForTest(t, c, m, dest.ID)
			c.call("POST", "/api/v1/migrations/apply", encoded(t, ImportApplyCommand{p.ID, p.Token, true}), 200).Body.Close()
			m.Snapshot = strings.Repeat("b", 64)
			switch scenario {
			case "hash":
				r.SHA256 = fmt.Sprintf("%x", sha256.Sum256(data))
			case "role":
				r.Role = "rendered"
			case "kind":
				r.Kind = "companion"
			case "album-kind":
				m.Albums[0].Kind = "folder"
				m.Albums[0].Assets = nil
			}
			c.call("POST", "/api/v1/migrations/preview", encoded(t, MigrationPreviewCommand{uuid.NewString(), string(dest.ID), encoded(t, m)}), 409).Body.Close()
		})
	}
}

func TestMigrationAdditionIsHiddenUntilAtomicFinalization(t *testing.T) {
	h, s, c, engine, original, file := productionMediaHost(t)
	ctx := context.Background()
	data, err := os.ReadFile(original)
	if err != nil {
		t.Fatal(err)
	}
	m := normalizedFixture(file, fmt.Sprintf("%x", sha256.Sum256(data)))
	m.Assets = m.Assets[:1]
	m.Assets[0].Versions = m.Assets[0].Versions[:1]
	m.Albums = nil
	dir := filepath.Join(t.TempDir(), "managed")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	dest, err := engine.Authorize(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	dest = managedTestRoot(t, s, dest)
	if err := s.SetWriteAuthority(ctx, dest.ID, dest.Revision, true); err != nil {
		t.Fatal(err)
	}
	p := migrationPreviewForTest(t, c, m, dest.ID)
	c.call("POST", "/api/v1/migrations/apply", encoded(t, ImportApplyCommand{p.ID, p.Token, true}), 200).Body.Close()
	waitMigration(t, s, p.ID)
	objects, err := s.MigrationObjects(ctx, m.Library)
	if err != nil {
		t.Fatal(err)
	}
	var photo catalog.ID
	for _, o := range objects {
		if o.Kind == "asset" {
			photo = *o.Photo
		}
	}
	current, err := s.Photo(ctx, photo)
	if err != nil {
		t.Fatal(err)
	}
	pinned := current.Description
	if err := s.EditMetadata(ctx, photo, current.Revision, catalog.MetadataEdit{Description: &pinned}); err != nil {
		t.Fatal(err)
	}
	r := m.Assets[0].Versions[0].Resources[0]
	r.ID = "new-rendering"
	r.Role = "rendered"
	m.Assets[0].Versions = append(m.Assets[0].Versions, migration.Version{ID: "new-version", Title: "Unpublishedsecretedition", Resources: []migration.Resource{r}})
	m.Assets[0].Title = "Changed source title"
	m.Snapshot = strings.Repeat("b", 64)
	next := migrationPreviewForTest(t, c, m, dest.ID)
	assertHidden := func() {
		t.Helper()
		view, err := s.Versions(ctx, photo)
		if err != nil || len(view.Editions) != 1 {
			t.Fatal("unfinalized source version exposed", view, err)
		}
		page, err := s.Browse(ctx, catalog.BrowseQuery{Search: "Unpublishedsecretedition", Sort: "added", Direction: "asc", Limit: 20})
		if err != nil || page.Total != 0 {
			t.Fatal("unfinalized version exposed through search", page, err)
		}
	}
	assertHidden()
	var fail atomic.Bool
	fail.Store(true)
	h.operations.Fault = func(stage string, _ int) error {
		if stage == "migration_before_finalize" && fail.Load() {
			return fmt.Errorf("owned finalization interruption")
		}
		return nil
	}
	c.call("POST", "/api/v1/migrations/apply", encoded(t, ImportApplyCommand{next.ID, next.Token, true}), 200).Body.Close()
	op := waitMigrationFailure(t, s, next.ID)
	assertHidden()
	run, err := s.MigrationRun(ctx, next.ID)
	if err != nil {
		t.Fatal(err)
	}
	destination, err := s.File(ctx, *run.Plan.Files[0].File)
	if err != nil || destination.Status != "retired" {
		t.Fatal("unfinalized bytes exposed", destination, err)
	}
	fail.Store(false)
	job := decodeResponse[JobDetail](t, c.call("GET", "/api/v1/jobs/"+string(*op.Job), "", 200))
	c.call("POST", "/api/v1/jobs/"+string(*op.Job)+"/retry", encoded(t, RevisionCommand{ExpectedRevision: job.Job.Revision}), 200).Body.Close()
	waitMigration(t, s, next.ID)
	detail := decodeResponse[MigrationDetailDTO](t, c.call("GET", "/api/v1/migrations/"+next.ID, "", 200))
	if len(detail.Conflicts) != 1 || detail.Conflicts[0].Field != "description" {
		t.Fatal("explicit user title equal to old source was overwritten", detail)
	}
	var report struct {
		Counts    map[string]int64  `json:"counts"`
		Conflicts []json.RawMessage `json:"initialConflicts"`
	}
	if err := json.Unmarshal([]byte(detail.Report), &report); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]int64{"assets": 1, "versions": 2, "resources": 2, "copies": 1, "previouslyPublishedResources": 1, "nativeFieldInputs": 3, "preservedFieldInputs": 1, "initialConflicts": 1} {
		if report.Counts[key] != want {
			t.Fatalf("report count %s = %d, want %d", key, report.Counts[key], want)
		}
	}
	if len(report.Conflicts) != 1 {
		t.Fatal("initial conflict evidence absent")
	}
	view, err := s.Versions(ctx, photo)
	if err != nil || len(view.Editions) != 2 {
		t.Fatal("finalized edition did not become visible", view, err)
	}
	conflict := detail.Conflicts[0]
	c.call("POST", "/api/v1/migrations/resolve", encoded(t, MigrationResolveCommand{next.ID, conflict.ID, "keep_local", conflict.Revision}), 200).Body.Close()
	current, err = s.Photo(ctx, photo)
	if err != nil || current.Description != pinned {
		t.Fatal("keep local did not preserve pinned title", current, err)
	}
}

func TestMigrationEquivalentLocationAndReusedTargetRevalidation(t *testing.T) {
	for _, scenario := range []string{"equivalent-location", "changed-target", "stale-catalog"} {
		t.Run(scenario, func(t *testing.T) {
			_, s, c, engine, original, file := productionMediaHost(t)
			ctx := context.Background()
			data, err := os.ReadFile(original)
			if err != nil {
				t.Fatal(err)
			}
			m := normalizedFixture(file, fmt.Sprintf("%x", sha256.Sum256(data)))
			m.Assets = m.Assets[:1]
			m.Assets[0].Versions = m.Assets[0].Versions[:1]
			m.Albums = nil
			r := &m.Assets[0].Versions[0].Resources[0]
			r.ReuseFile = file.ID
			id, err := catalog.ParseID(file.ID)
			if err != nil {
				t.Fatal(err)
			}
			observed, err := s.ObservedFile(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			photo, err := s.Photo(ctx, observed.PhotoID)
			if err != nil {
				t.Fatal(err)
			}
			location := catalog.Location{Latitude: new(12.0), Longitude: new(34.0)}
			if err := s.EditMetadata(ctx, photo.ID, photo.Revision, catalog.MetadataEdit{Description: &m.Assets[0].Title, Location: &location}); err != nil {
				t.Fatal(err)
			}
			m.Assets[0].Fields = append(m.Assets[0].Fields, migration.Field{Name: "location", Value: json.RawMessage(`{"longitude":34,"latitude":12}`)})
			if scenario == "changed-target" {
				if err := os.WriteFile(filepath.Join(filepath.Dir(original), "separate-source.jpg"), data, 0600); err != nil {
					t.Fatal(err)
				}
				r.Path = "separate-source.jpg"
			}
			dir := filepath.Join(t.TempDir(), "managed")
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			dest, err := engine.Authorize(ctx, dir)
			if err != nil {
				t.Fatal(err)
			}
			dest = managedTestRoot(t, s, dest)
			if err := s.SetWriteAuthority(ctx, dest.ID, dest.Revision, true); err != nil {
				t.Fatal(err)
			}
			p := migrationPreviewForTest(t, c, m, dest.ID)
			switch scenario {
			case "changed-target":
				if err := os.WriteFile(original, append(data, 0), 0600); err != nil {
					t.Fatal(err)
				}
			case "stale-catalog":
				current, err := s.Photo(ctx, photo.ID)
				if err != nil {
					t.Fatal(err)
				}
				title := "Edited after preview"
				if err := s.EditMetadata(ctx, photo.ID, current.Revision, catalog.MetadataEdit{Description: &title}); err != nil {
					t.Fatal(err)
				}
			}
			status := 409
			if scenario == "equivalent-location" {
				status = 200
			}
			response := c.call("POST", "/api/v1/migrations/apply", encoded(t, ImportApplyCommand{p.ID, p.Token, true}), status)
			if status == 200 {
				detail := decodeResponse[MigrationDetailDTO](t, response)
				if len(detail.Conflicts) != 0 {
					t.Fatal("equivalent native metadata created false conflicts", detail.Conflicts)
				}
			} else {
				response.Body.Close()
			}
		})
	}
}

func TestMigrationRejectsChangedInputsAndUnsafePlans(t *testing.T) {
	for _, scenario := range []string{"source-changed", "destination-occupied", "read-revoked", "write-revoked", "native-null", "same-root"} {
		t.Run(scenario, func(t *testing.T) {
			_, s, c, engine, original, file := productionMediaHost(t)
			ctx := context.Background()
			data, err := os.ReadFile(original)
			if err != nil {
				t.Fatal(err)
			}
			m := normalizedFixture(file, fmt.Sprintf("%x", sha256.Sum256(data)))
			m.Assets = m.Assets[:1]
			m.Assets[0].Versions = m.Assets[0].Versions[:1]
			m.Albums = nil
			directory := filepath.Join(t.TempDir(), "managed")
			if err := os.Mkdir(directory, 0700); err != nil {
				t.Fatal(err)
			}
			dest, err := engine.Authorize(ctx, directory)
			if err != nil {
				t.Fatal(err)
			}
			dest = managedTestRoot(t, s, dest)
			if err := s.SetWriteAuthority(ctx, dest.ID, dest.Revision, true); err != nil {
				t.Fatal(err)
			}
			if scenario == "same-root" {
				sourceID, err := catalog.ParseID(file.RootID)
				if err != nil {
					t.Fatal(err)
				}
				grant, err := s.AuthorizedRoot(ctx, sourceID)
				if err != nil {
					t.Fatal(err)
				}
				grant = managedTestRoot(t, s, grant)
				if err := s.SetWriteAuthority(ctx, grant.ID, grant.Revision, true); err != nil {
					t.Fatal(err)
				}
				c.call("POST", "/api/v1/migrations/preview", encoded(t, MigrationPreviewCommand{uuid.NewString(), file.RootID, encoded(t, m)}), 400).Body.Close()
				return
			}
			if scenario == "native-null" {
				m.Assets[0].Fields = append(m.Assets[0].Fields, migration.Field{Name: "rating", Value: json.RawMessage(`null`)})
				c.call("POST", "/api/v1/migrations/preview", encoded(t, MigrationPreviewCommand{uuid.NewString(), string(dest.ID), encoded(t, m)}), 400).Body.Close()
				runs, err := s.MigrationRuns(ctx)
				if err != nil || len(runs) != 0 {
					t.Fatal("invalid source fields persisted a migration", runs, err)
				}
				return
			}
			preview := migrationPreviewForTest(t, c, m, dest.ID)
			run, err := s.MigrationRun(ctx, preview.ID)
			if err != nil {
				t.Fatal(err)
			}
			switch scenario {
			case "source-changed":
				if err := os.WriteFile(original, append(data, 0), 0600); err != nil {
					t.Fatal(err)
				}
			case "destination-occupied":
				path := filepath.Join(directory, filepath.FromSlash(run.Plan.Files[0].Destination))
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte("unrelated destination"), 0600); err != nil {
					t.Fatal(err)
				}
			case "read-revoked":
				id, err := catalog.ParseID(file.RootID)
				if err != nil {
					t.Fatal(err)
				}
				grant, err := s.AuthorizedRoot(ctx, id)
				if err != nil {
					t.Fatal(err)
				}
				if err := engine.Revoke(ctx, id, grant.Revision); err != nil {
					t.Fatal(err)
				}
			case "write-revoked":
				if err := s.SetWriteAuthority(ctx, dest.ID, dest.Revision, false); err != nil {
					t.Fatal(err)
				}
			}
			status := 409
			if scenario == "write-revoked" {
				status = 400
			}
			c.call("POST", "/api/v1/migrations/apply", encoded(t, ImportApplyCommand{preview.ID, preview.Token, true}), status).Body.Close()
			if _, err := s.Operation(ctx, preview.ID); err == nil {
				t.Fatal("invalid approval queued a publication")
			}
		})
	}
}

func TestMigrationReportAndMappingsSurviveRestart(t *testing.T) {
	h, s, c, engine, original, file := productionMediaHost(t)
	ctx := context.Background()
	data, err := os.ReadFile(original)
	if err != nil {
		t.Fatal(err)
	}
	m := normalizedFixture(file, fmt.Sprintf("%x", sha256.Sum256(data)))
	m.Assets = m.Assets[1:]
	m.Albums = nil
	dir := filepath.Join(t.TempDir(), "managed")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	dest, err := engine.Authorize(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	dest = managedTestRoot(t, s, dest)
	if err := s.SetWriteAuthority(ctx, dest.ID, dest.Revision, true); err != nil {
		t.Fatal(err)
	}
	preview := migrationPreviewForTest(t, c, m, dest.ID)
	c.call("POST", "/api/v1/migrations/apply", encoded(t, ImportApplyCommand{preview.ID, preview.Token, true}), 200).Body.Close()
	report, err := s.MigrationReport(ctx, preview.ID)
	if err != nil {
		t.Fatal(err)
	}
	before, err := s.MigrationObjects(ctx, m.Library)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	if err := engine.Close(); err != nil {
		t.Fatal(err)
	}
	restored := filepath.Join(t.TempDir(), "restored-library")
	if err := os.Mkdir(restored, 0700); err != nil {
		t.Fatal(err)
	}
	if err := s.Backup(ctx, filepath.Join(restored, "catalog.sqlite")); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := catalog.Open(ctx, restored)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	after, err := reopened.MigrationObjects(ctx, m.Library)
	if err != nil || len(after) != len(before) {
		t.Fatal("source mappings not durable", after, err)
	}
	if current, err := reopened.MigrationReport(ctx, preview.ID); err != nil || current != report {
		t.Fatal("saved report not durable", err)
	}
	run, err := reopened.MigrationRun(ctx, preview.ID)
	if err != nil || run.State != "completed_with_gaps" || !strings.Contains(report, "cloud_only") {
		t.Fatal("unavailability was lost across restart", run.State, err)
	}
	for i, o := range before {
		if o.Photo != nil && after[i].Photo != nil && *o.Photo != *after[i].Photo {
			t.Fatal("stable ID changed on restart")
		}
	}
}
