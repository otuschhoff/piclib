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
	"time"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/importers/migration"
)

func normalizedFixture(file FileDTO, hash string) migration.Manifest {
	resource := migration.Resource{ID: "original", Kind: "media", Availability: "present", Root: file.RootID, Path: file.Path, SHA256: hash, Format: "jpeg", Role: "original"}
	edited := resource
	edited.ID = "edited"
	edited.Role = "rendered"
	return migration.Manifest{Format: migration.Format, Library: uuid.NewString(), Application: "Owned synthetic normalized fixture", Schema: "contract-v1", Snapshot: strings.Repeat("a", 64), Assets: []migration.Asset{
		{ID: "asset", Title: "Imported fixture", Fields: []migration.Field{{Name: "capture_date", Value: json.RawMessage(`{"original":"source","local":"2024-01-01T00:15","precision":"minute","offsetMinutes":120}`)}, {Name: "tags", Value: json.RawMessage(`["preserved"]`)}, {Name: "source.favorite", Value: json.RawMessage(`true`)}}, Versions: []migration.Version{{ID: "v1", Title: "Source original", Resources: []migration.Resource{resource}}, {ID: "v2", Title: "Edited rendering", Resources: []migration.Resource{edited}, Preserved: json.RawMessage(`{"proprietaryRecipe":{"rotation":2},"peopleGeometry":"unverified, not confirmed"}`)}}},
		{ID: "cloud", Title: "Not locally available", Versions: []migration.Version{{ID: "cloud-v1", Title: "Unavailable original", Resources: []migration.Resource{{ID: "cloud-original", Kind: "media", Availability: "cloud_only", Format: "jpeg", Role: "original"}}}}},
	}, Albums: []migration.Album{{ID: "folder", Name: "Source project", Kind: "folder"}, {ID: "album", Parent: "folder", Name: "Source album", Kind: "manual", Assets: []string{"asset", "cloud"}}}}
}
func migrationPreviewForTest(t *testing.T, c *testClient, m migration.Manifest, dest catalog.ID) MigrationDTO {
	t.Helper()
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return decodeResponse[MigrationDTO](t, c.call("POST", "/api/v1/migrations/preview", encoded(t, MigrationPreviewCommand{uuid.NewString(), string(dest), string(data)}), 200))
}
func waitMigration(t *testing.T, s *catalog.Store, id string) catalog.MigrationRun {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		p, err := s.MigrationRun(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if p.State == "completed" || p.State == "completed_with_gaps" {
			return p
		}
		if time.Now().After(deadline) {
			op, err := s.Operation(context.Background(), id)
			t.Fatal("migration did not complete", p.State, op.State, op.Error, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
func waitMigrationFailure(t *testing.T, s *catalog.Store, id string) catalog.Operation {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		op, err := s.Operation(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if op.State == "needs_review" && op.JobState == "failed" {
			return op
		}
		if time.Now().After(deadline) {
			t.Fatal("failure checkpoint did not settle", op.State, op.JobState, op.Error)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
func TestNormalizedMigrationPreservesVersionsReportsRetryAndReimport(t *testing.T) {
	h, s, c, engine, original, file := productionMediaHost(t)
	ctx := context.Background()
	data, err := os.ReadFile(original)
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(original)
	if err != nil {
		t.Fatal(err)
	}
	hash := fmt.Sprintf("%x", sha256.Sum256(data))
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
	m := normalizedFixture(file, hash)
	recipe := filepath.Join(filepath.Dir(original), "recipe.bin")
	recipeData := []byte("owned proprietary fixture artifact")
	if err := os.WriteFile(recipe, recipeData, 0600); err != nil {
		t.Fatal(err)
	}
	m.Assets[0].Versions[1].Resources = append(m.Assets[0].Versions[1].Resources, migration.Resource{ID: "recipe", Kind: "artifact", Availability: "present", Root: file.RootID, Path: "recipe.bin", SHA256: fmt.Sprintf("%x", sha256.Sum256(recipeData))})
	var fault atomic.Bool
	fault.Store(true)
	h.operations.Fault = func(stage string, ordinal int) error {
		if stage == "cataloged" && ordinal == 1 && fault.Load() {
			return fmt.Errorf("owned synthetic publication interruption")
		}
		return nil
	}
	preview := migrationPreviewForTest(t, c, m, dest.ID)
	if preview.Copies != 3 || preview.Assets != 2 {
		t.Fatal("source/copy counts", preview)
	}
	c.call("POST", "/api/v1/migrations/apply", encoded(t, ImportApplyCommand{ID: preview.ID, Token: preview.Token}), 400).Body.Close()
	c.call("POST", "/api/v1/migrations/apply", encoded(t, ImportApplyCommand{ID: preview.ID, Token: preview.Token, Confirmed: true}), 200).Body.Close()
	op := waitMigrationFailure(t, s, preview.ID)
	page, err := s.Browse(ctx, catalog.BrowseQuery{Sort: "added", Direction: "asc", Limit: 20})
	if err != nil || page.Total != 1 {
		t.Fatal("partial migration exposed incomplete photos", page, err)
	}
	fault.Store(false)
	job := decodeResponse[JobDetail](t, c.call("GET", "/api/v1/jobs/"+string(*op.Job), "", 200))
	c.call("POST", "/api/v1/jobs/"+string(*op.Job)+"/retry", encoded(t, RevisionCommand{ExpectedRevision: job.Job.Revision}), 200).Body.Close()
	run := waitMigration(t, s, preview.ID)
	if run.State != "completed_with_gaps" {
		t.Fatal("cloud-only resource reported complete", run.State)
	}
	objects, err := s.MigrationObjects(ctx, m.Library)
	if err != nil {
		t.Fatal(err)
	}
	var asset catalog.MigrationObject
	for _, o := range objects {
		if o.Kind == "asset" && o.Source == "asset" {
			asset = o
		}
	}
	versions, err := s.Versions(ctx, *asset.Photo)
	if err != nil || len(versions.Editions) != 2 {
		t.Fatal("source versions collapsed", versions, err)
	}
	detail := decodeResponse[MigrationDetailDTO](t, c.call("GET", "/api/v1/migrations/"+preview.ID, "", 200))
	for _, text := range []string{"cloud_only", "proprietaryRecipe", "peopleGeometry", "source.favorite", "Source album", "copied"} {
		if !strings.Contains(detail.Report, text) {
			t.Fatal("preservation report omitted source detail", text, detail.Report)
		}
	}
	savedReport := detail.Report
	again := migrationPreviewForTest(t, c, m, dest.ID)
	if again.Copies != 0 {
		t.Fatal("idempotent reimport duplicated bytes", again)
	}
	c.call("POST", "/api/v1/migrations/apply", encoded(t, ImportApplyCommand{ID: again.ID, Token: again.Token, Confirmed: true}), 200).Body.Close()
	current, err := s.Photo(ctx, *asset.Photo)
	if err != nil {
		t.Fatal(err)
	}
	local := "User-owned title"
	if err := s.EditMetadata(ctx, current.ID, current.Revision, catalog.MetadataEdit{Description: &local}); err != nil {
		t.Fatal(err)
	}
	m.Snapshot = strings.Repeat("b", 64)
	m.Assets[0].Title = "Changed source title"
	change := migrationPreviewForTest(t, c, m, dest.ID)
	changed := decodeResponse[MigrationDetailDTO](t, c.call("POST", "/api/v1/migrations/apply", encoded(t, ImportApplyCommand{ID: change.ID, Token: change.Token, Confirmed: true}), 200))
	if len(changed.Conflicts) != 1 || changed.Conflicts[0].Field != "description" {
		t.Fatal("local edit was not reviewed", changed)
	}
	conflict := changed.Conflicts[0]
	c.call("POST", "/api/v1/migrations/resolve", encoded(t, MigrationResolveCommand{change.ID, conflict.ID, "use_source", conflict.Revision}), 200).Body.Close()
	current, err = s.Photo(ctx, current.ID)
	if err != nil || current.Description != m.Assets[0].Title {
		t.Fatal("source resolution not applied", current, err)
	}
	c.call("POST", "/api/v1/migrations/resolve", encoded(t, MigrationResolveCommand{change.ID, conflict.ID, "keep_local", conflict.Revision}), 404).Body.Close()
	if report, err := s.MigrationReport(ctx, preview.ID); err != nil || report != savedReport {
		t.Fatal("earlier preservation report mutated", err)
	}
	m.Snapshot = strings.Repeat("c", 64)
	cloud := &m.Assets[1].Versions[0].Resources[0]
	cloud.Availability = "present"
	cloud.Root = file.RootID
	cloud.Path = file.Path
	cloud.SHA256 = hash
	completion := migrationPreviewForTest(t, c, m, dest.ID)
	if completion.Copies != 1 {
		t.Fatal("missing-original completion did not isolate new resource", completion)
	}
	c.call("POST", "/api/v1/migrations/apply", encoded(t, ImportApplyCommand{ID: completion.ID, Token: completion.Token, Confirmed: true}), 200).Body.Close()
	waitMigration(t, s, completion.ID)
	finalObjects, err := s.MigrationObjects(ctx, m.Library)
	if err != nil {
		t.Fatal(err)
	}
	for _, old := range objects {
		for _, now := range finalObjects {
			if old.Kind == now.Kind && old.Source == now.Source && old.Photo != nil && now.Photo != nil && *old.Photo != *now.Photo {
				t.Fatal("source mapping changed identity", old, now)
			}
		}
	}
	c.call("POST", "/api/v1/operations/undo", encoded(t, OperationCommand{ID: preview.ID, Confirmed: true}), 400).Body.Close()
	after, err := os.ReadFile(original)
	if err != nil || string(after) != string(data) {
		t.Fatal("migration changed original bytes", err)
	}
	stat, err := os.Stat(original)
	if err != nil || !before.ModTime().Equal(stat.ModTime()) {
		t.Fatal("migration changed original mtime", err)
	}
}

func TestMigrationConsentIsolationAndExplicitReuse(t *testing.T) {
	_, s, c, engine, original, file := productionMediaHost(t)
	ctx := context.Background()
	data, err := os.ReadFile(original)
	if err != nil {
		t.Fatal(err)
	}
	hash := fmt.Sprintf("%x", sha256.Sum256(data))
	m := normalizedFixture(file, hash)
	m.Assets = m.Assets[:1]
	m.Assets[0].Versions = m.Assets[0].Versions[:1]
	m.Albums = nil
	m.Assets[0].Versions[0].Resources[0].ReuseFile = file.ID
	fileID, err := catalog.ParseID(file.ID)
	if err != nil {
		t.Fatal(err)
	}
	observed, err := s.ObservedFile(ctx, fileID)
	if err != nil {
		t.Fatal(err)
	}
	photo, err := s.Photo(ctx, observed.PhotoID)
	if err != nil {
		t.Fatal(err)
	}
	title := "Existing local title"
	if err := s.EditMetadata(ctx, photo.ID, photo.Revision, catalog.MetadataEdit{Description: &title}); err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(t.TempDir(), "managed")
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	dest, err := engine.Authorize(ctx, directory)
	if err != nil {
		t.Fatal(err)
	}
	input := MigrationPreviewCommand{RequestID: uuid.NewString(), DestinationRoot: string(dest.ID), Manifest: encoded(t, m)}
	c.call("POST", "/api/v1/migrations/preview", encoded(t, input), 400).Body.Close()
	dest = managedTestRoot(t, s, dest)
	if err := s.SetWriteAuthority(ctx, dest.ID, dest.Revision, true); err != nil {
		t.Fatal(err)
	}
	preview := migrationPreviewForTest(t, c, m, dest.ID)
	if preview.Copies != 0 {
		t.Fatal("explicit reuse copied bytes", preview)
	}
	anonymous := clientFor(t, c.base)
	anonymous.call("GET", "/api/v1/migrations", "", 401).Body.Close()
	csrf := c.session.CSRF
	c.session.CSRF = ""
	c.call("POST", "/api/v1/migrations/apply", encoded(t, ImportApplyCommand{preview.ID, preview.Token, true}), 403).Body.Close()
	c.session.CSRF = csrf
	c.call("POST", "/api/v1/migrations/apply", encoded(t, ImportApplyCommand{preview.ID, preview.Token + "tampered", true}), 409).Body.Close()
	detail := decodeResponse[MigrationDetailDTO](t, c.call("POST", "/api/v1/migrations/apply", encoded(t, ImportApplyCommand{preview.ID, preview.Token, true}), 200))
	if len(detail.Conflicts) == 0 {
		t.Fatal("shared-byte source title silently replaced local annotations")
	}
	id, err := catalog.ParseID(file.ID)
	if err != nil {
		t.Fatal(err)
	}
	existing, err := s.ObservedFile(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	objects, err := s.MigrationObjects(ctx, m.Library)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range objects {
		if o.Kind == "asset" && *o.Photo != existing.PhotoID {
			t.Fatal("explicit byte reuse collapsed to wrong identity")
		}
	}
	adapters := decodeResponse[MigrationAdaptersDTO](t, c.call("GET", "/api/v1/migrations/adapters", "", 200))
	if adapters.AppleSupported {
		t.Fatal("unverified Apple adapter advertised")
	}
	m.Format = "photos-sqlite"
	input.RequestID = uuid.NewString()
	input.Manifest = encoded(t, m)
	c.call("POST", "/api/v1/migrations/preview", encoded(t, input), 400).Body.Close()
}
