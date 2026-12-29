package runtimehost

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/otuschhoff/piclib/internal/catalog"
)

func encoded(t *testing.T, v any) string {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
func TestMetadataOrganizationAPIAndStalePreviews(t *testing.T) {
	_, store, client, _, path, file := productionMediaHost(t)
	ctx := context.Background()
	managedRootID(t, store, file.RootID)
	id, err := catalog.ParseID(file.ID)
	if err != nil {
		t.Fatal(err)
	}
	observed, err := store.ObservedFile(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	url := "/api/v1/library/photos/" + string(observed.PhotoID) + "/metadata"
	initial := decodeResponse[MetadataResult](t, client.call("GET", url, "", 200))
	if initial.Tags == nil || len(initial.Fields) != 5 {
		t.Fatalf("metadata response %+v", initial)
	}
	photoBytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	description := "New Year"
	zero := 0.0
	rating := int64(4)
	offset := int64(120)
	tags := []string{"Family", " Travel "}
	edit := MetadataCommand{ExpectedRevision: initial.Revision, ExpectedPolicyRevision: initial.PolicyRevision, Description: &description, Date: &MetadataDate{Original: "2024-01-01T00:15:07", Local: "2024-01-01T00:15:07", Precision: "second", OffsetMinutes: &offset}, Rating: &rating, Tags: &tags, Location: &MetadataLocation{Latitude: &zero, Longitude: &zero}, Clear: []string{}}
	saved := decodeResponse[MetadataResult](t, client.call("POST", url, encoded(t, edit), 200))
	if saved.DateUTC != "2023-12-31T22:15:07Z" || saved.Description != description || saved.Location == nil || *saved.Location.Latitude != 0 || saved.Tags[1] != "Travel" {
		t.Fatalf("edit %+v", saved)
	}
	client.call("POST", url, encoded(t, edit), 409)
	page := decodeResponse[BrowseResult](t, client.call("GET", "/api/v1/library/browse?q=New+Year&sort=date", "", 200))
	if page.Total != 1 || page.Items[0].Date != "2024-01-01T00:15:07" {
		t.Fatalf("browse not synchronized %+v", page)
	}
	edit.ExpectedRevision = saved.Revision
	invalid := int64(7)
	edit.Rating = &invalid
	client.call("POST", url, encoded(t, edit), 400)
	if err := os.WriteFile(path+".xmp", []byte("<xmp>preserve</xmp>"), 0600); err != nil {
		t.Fatal(err)
	}
	input := OrganizationCommand{Photos: []string{string(observed.PhotoID)}, RootID: file.RootID, Prefix: "Organized"}
	preview := decodeResponse[OrganizationResult](t, client.call("POST", "/api/v1/organization/preview", encoded(t, input), 200))
	if preview.CanApply || len(preview.Items) != 1 || len(preview.Items[0].Errors) > 0 || preview.Items[0].Destination != "Organized/2023/2023-12/2023-12-31 - 22-15-07 - New Year ("+string(observed.PhotoID)+").jpg" || preview.Items[0].SidecarDestination != preview.Items[0].Destination+".xmp" {
		t.Fatalf("preview %+v", preview)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(path), "Organized")); !os.IsNotExist(err) {
		t.Fatalf("preview created directory: %v", err)
	}
	input.Token = preview.Token
	client.call("POST", "/api/v1/organization/recheck", encoded(t, input), 200)
	input.Token = preview.Token + "tampered"
	client.call("POST", "/api/v1/organization/recheck", encoded(t, input), 409)
	input.Token = preview.Token
	if err := os.WriteFile(path+".xmp", []byte("<xmp>changed</xmp>"), 0600); err != nil {
		t.Fatal(err)
	}
	client.call("POST", "/api/v1/organization/recheck", encoded(t, input), 409)
	input.Token = ""
	preview = decodeResponse[OrganizationResult](t, client.call("POST", "/api/v1/organization/preview", encoded(t, input), 200))
	input.Token = preview.Token
	dir := filepath.Join(filepath.Dir(path), filepath.Dir(preview.Items[0].Destination))
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	collision := filepath.Join(filepath.Dir(path), strings.ToUpper(preview.Items[0].Destination))
	if err := os.WriteFile(collision, []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	client.call("POST", "/api/v1/organization/recheck", encoded(t, input), 409)
	input.Token = ""
	preview = decodeResponse[OrganizationResult](t, client.call("POST", "/api/v1/organization/preview", encoded(t, input), 200))
	if len(preview.Items[0].Errors) == 0 {
		t.Fatal("existing destination collision missed")
	}
	client.call("POST", "/api/v1/organization/apply", encoded(t, input), 400)
	after, err := os.ReadFile(path)
	if err != nil || string(after) != string(photoBytes) {
		t.Fatal("catalog/preview modified original")
	}
	client.call("GET", url+"?unexpected=1", "", 400)
	client.call("POST", url, `{"expectedRevision":"1","expectedRevision":"2"}`, 400)
	current := decodeResponse[MetadataResult](t, client.call("GET", url, "", 200))
	client.call("POST", url, `{"expectedRevision":"`+current.Revision+`","expectedPolicyRevision":"`+current.PolicyRevision+`","location":{"latitude":0}}`, 400)
	csrf := client.session.CSRF
	client.session.CSRF = ""
	client.call("POST", "/api/v1/organization/preview", encoded(t, input), 403)
	client.session.CSRF = csrf
}

func TestPreviewInvalidationPolicyGrantsSessionsAndExpiredTokens(t *testing.T) {
	h, store, client, engine, _, file := productionMediaHost(t)
	ctx := context.Background()
	managedRootID(t, store, file.RootID)
	id, _ := catalog.ParseID(file.ID)
	observed, err := store.ObservedFile(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	input := OrganizationCommand{Photos: []string{string(observed.PhotoID)}, RootID: file.RootID, Prefix: "Preview"}
	preview := decodeResponse[OrganizationResult](t, client.call("POST", "/api/v1/organization/preview", encoded(t, input), 200))
	input.Token = preview.Token
	value, err := h.parsePlan(preview.Token)
	if err != nil {
		t.Fatal(err)
	}
	value.Expires = time.Now().Add(-time.Second).Unix()
	input.Token, err = h.signPlan(value)
	if err != nil {
		t.Fatal(err)
	}
	client.call("POST", "/api/v1/organization/recheck", encoded(t, input), 409)
	input.Token = preview.Token
	other := browserClient(t, h)
	other.call("POST", "/api/v1/organization/recheck", encoded(t, input), 409)
	info, err := store.Info(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetTimezone(ctx, info.Revision, "Europe/Berlin"); err != nil {
		t.Fatal(err)
	}
	client.call("POST", "/api/v1/organization/recheck", encoded(t, input), 409)
	input.Token = ""
	preview = decodeResponse[OrganizationResult](t, client.call("POST", "/api/v1/organization/preview", encoded(t, input), 200))
	input.Token = preview.Token
	rootID, _ := catalog.ParseID(file.RootID)
	grant, err := store.AuthorizedRoot(ctx, rootID)
	if err != nil {
		t.Fatal(err)
	}
	if err := engine.Revoke(ctx, rootID, grant.Revision); err != nil {
		t.Fatal(err)
	}
	client.call("POST", "/api/v1/organization/recheck", encoded(t, input), 409)
}

func TestMalformedStoredMetadataIsReviewableAndRepairable(t *testing.T) {
	_, store, client, _, _, file := productionMediaHost(t)
	ctx := context.Background()
	managedRootID(t, store, file.RootID)
	id, _ := catalog.ParseID(file.ID)
	observed, err := store.ObservedFile(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	for field, value := range map[string]string{"capture_date": `{"original":"2024:11:03 01:30","local":"2024-11-03T01:30","precision":"minute","zone":"America/New_York"}`, "tags": `{"bad":"shape"}`, "location": `{}`} {
		current, err := store.Photo(ctx, observed.PhotoID)
		if err != nil {
			t.Fatal(err)
		}
		_, err = store.PutMetadata(ctx, current.Revision, catalog.Metadata{Subject: catalog.Subject{Photo: observed.PhotoID}, Field: field, Value: json.RawMessage(value), SourceKind: "embedded", SourceRef: "malformed-fixture", SourceRevision: "1", Accepted: true})
		if err != nil {
			t.Fatal(err)
		}
	}
	url := "/api/v1/library/photos/" + string(observed.PhotoID) + "/metadata"
	view := decodeResponse[MetadataResult](t, client.call("GET", url, "", 200))
	if view.Date == nil || view.DateUTC != "" || view.Location != nil || view.Tags == nil || view.DateIssue == "" {
		t.Fatalf("invalid source values disguised as defaults %+v", view)
	}
	for _, index := range []int{1, 2, 4} {
		if view.Fields[index].Issue == "" {
			t.Fatal("missing explicit stored-value issue")
		}
	}
	input := OrganizationCommand{Photos: []string{string(observed.PhotoID)}, RootID: file.RootID, Prefix: "Preview"}
	plan := decodeResponse[OrganizationResult](t, client.call("POST", "/api/v1/organization/preview", encoded(t, input), 200))
	if len(plan.Items[0].Errors) == 0 || plan.Items[0].Destination != "" {
		t.Fatal("invalid source date planned without review")
	}
	tags := []string{}
	date := &MetadataDate{Precision: "unknown"}
	command := MetadataCommand{ExpectedRevision: view.Revision, ExpectedPolicyRevision: view.PolicyRevision, Date: date, Tags: &tags, Clear: []string{"location"}}
	fixed := decodeResponse[MetadataResult](t, client.call("POST", url, encoded(t, command), 200))
	if fixed.DateIssue != "" || fixed.Fields[2].Issue != "" {
		t.Fatal("explicit overrides did not repair malformed source")
	}
}

func TestOrganizationSkipsAlreadyInPlaceManagedFiles(t *testing.T) {
	_, store, client, _, _, file := productionMediaHost(t)
	ctx := context.Background()
	grant := managedRootID(t, store, file.RootID)
	client.call("POST", "/api/v1/operations/approval", encoded(t, WriteApprovalCommand{RootID: file.RootID, ExpectedRevision: strconv.FormatInt(grant.Revision, 10), Approved: true}), 200).Body.Close()

	id, _ := catalog.ParseID(file.ID)
	observed, err := store.ObservedFile(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	// First move into base dir (Prefix == "").
	cmd := OrganizationCommand{Photos: []string{string(observed.PhotoID)}, RootID: file.RootID, Prefix: ""}
	preview := decodeResponse[OrganizationResult](t, client.call("POST", "/api/v1/organization/preview", encoded(t, cmd), 200))
	if !preview.CanApply || len(preview.Items) != 1 || preview.Items[0].AlreadyInPlace {
		t.Fatalf("expected initial organize move ready, got %+v", preview)
	}
	cmd.Token = preview.Token
	reqID := uuid.NewString()
	client.call("POST", "/api/v1/organization/apply", encoded(t, OrganizationApplyCommand{Preview: cmd, RequestID: reqID, Mode: "move", Confirmed: true}), 200).Body.Close()
	waitOperation(t, store, reqID, "completed")

	// Re-previewing the same already-in-place photo must NOT fail with a collision error.
	cmd.Token = ""
	repeat := decodeResponse[OrganizationResult](t, client.call("POST", "/api/v1/organization/preview", encoded(t, cmd), 200))
	if len(repeat.Items) != 1 || !repeat.Items[0].AlreadyInPlace || len(repeat.Items[0].Errors) != 0 {
		t.Fatalf("expected already-in-place item with 0 collision errors, got %+v", repeat)
	}
	if repeat.RequiredBytes != "0" || repeat.CanApply {
		t.Fatalf("expected 0 required bytes and CanApply=false when all items are already in place, got %+v", repeat)
	}
}
