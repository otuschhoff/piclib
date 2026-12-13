package runtimehost

import (
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/scanning"
)

func waitDiscovery(t *testing.T, h *Host, root catalog.ID) {
	t.Helper()
	job, err := h.scanner.Start(context.Background(), root, uuid.NewString(), false)
	if err != nil {
		t.Fatal(err)
	}
	until := time.Now().Add(10 * time.Second)
	for {
		run, err := h.store.Scan(context.Background(), job.ID)
		if err != nil {
			t.Fatal(err)
		}
		current, err := h.store.Job(context.Background(), job.ID)
		if err != nil {
			t.Fatal(err)
		}
		if run.State == "completed" && current.State == "completed" {
			return
		}
		if time.Now().After(until) || run.State == "failed" {
			t.Fatalf("discovery incomplete: %+v %+v", run, current)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestDiscoveryBeforeManagedImportPreservesIdentityAndOriginals(t *testing.T) {
	h, s, c, engine, original, file := productionMediaHost(t)
	ctx := context.Background()
	data, err := os.ReadFile(original)
	if err != nil {
		t.Fatal(err)
	}
	sidecar := []byte(`<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description rdf:about=""/></rdf:RDF></x:xmpmeta>`)
	if err := os.WriteFile(original+".xmp", sidecar, 0600); err != nil {
		t.Fatal(err)
	}
	second := filepath.Join(t.TempDir(), "second-unmanaged")
	if err := os.Mkdir(second, 0700); err != nil {
		t.Fatal(err)
	}
	secondFile := filepath.Join(second, "duplicate.jpg")
	if err := os.WriteFile(secondFile, data, 0600); err != nil {
		t.Fatal(err)
	}
	other, err := engine.Authorize(ctx, second)
	if err != nil {
		t.Fatal(err)
	}
	waitDiscovery(t, h, other.ID)
	roots := decodeResponse[RootList](t, c.call("GET", "/api/v1/roots", "", 200))
	if len(roots.Roots) != 2 {
		t.Fatal(roots)
	}
	for _, r := range roots.Roots {
		if r.Kind != "reference" || r.Default || r.Files != 1 || r.Photos != 1 || r.Bytes != strconv.Itoa(len(data)) || r.LastScan == "" {
			t.Fatalf("discovery summary: %+v", r)
		}
	}
	root, err := s.AuthorizedRoot(ctx, catalog.ID(file.RootID))
	if err != nil {
		t.Fatal(err)
	}
	c.call("POST", "/api/v1/operations/approval", jsonCommand(t, WriteApprovalCommand{RootID: file.RootID, ExpectedRevision: strconv.FormatInt(root.Revision, 10), Approved: true}), 409).Body.Close()
	before, err := os.Stat(original)
	if err != nil {
		t.Fatal(err)
	}
	sideBefore, err := os.Stat(original + ".xmp")
	if err != nil {
		t.Fatal(err)
	}
	otherBefore, err := os.Stat(secondFile)
	if err != nil {
		t.Fatal(err)
	}
	observation, err := s.ObservedFile(ctx, catalog.ID(file.ID))
	if err != nil {
		t.Fatal(err)
	}
	metadataURL := "/api/v1/library/photos/" + string(observation.PhotoID) + "/metadata"
	initial := decodeResponse[MetadataResult](t, c.call("GET", metadataURL, "", 200))
	title := "Discovery annotation stays with photo"
	tags := []string{"Unmanaged", "Keep"}
	c.call("POST", metadataURL, jsonCommand(t, MetadataCommand{ExpectedRevision: initial.Revision, ExpectedPolicyRevision: initial.PolicyRevision, Description: &title, Tags: &tags, Clear: []string{}}), 200).Body.Close()
	clock, err := s.CatalogRevision(ctx)
	if err != nil {
		t.Fatal(err)
	}
	album, err := s.SaveAlbum(ctx, catalog.Album{Name: "Virtual discovery structure", Kind: "manual"}, clock)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.EditAlbumMembers(ctx, album.ID, album.Revision, []catalog.ID{observation.PhotoID}, "add"); err != nil {
		t.Fatal(err)
	}
	exact, err := s.ExactFiles(ctx, observation.SHA256)
	if err != nil || len(exact) != 2 {
		t.Fatal("unmanaged duplicates unavailable", exact, err)
	}
	var duplicate catalog.ObservedFile
	for _, candidate := range exact {
		if candidate.PhotoID != observation.PhotoID {
			duplicate = candidate
		}
	}
	if duplicate.ID == "" {
		t.Fatal("independent duplicate identity missing")
	}
	syncPreview := decodeResponse[MetadataSyncDTO](t, c.call("POST", "/api/v1/sync/preview", jsonCommand(t, MetadataSyncCommand{RequestID: uuid.NewString(), File: file.ID, Description: true, Provenance: true}), 200))
	if syncPreview.WriteApproved {
		t.Fatal("unmanaged metadata writes approved")
	}
	c.call("POST", "/api/v1/sync/apply", jsonCommand(t, MetadataSyncApplyCommand{ID: syncPreview.ID, Token: syncPreview.Token, Confirmed: true, ConflictsConfirmed: true}), 409).Body.Close()
	cleanupRevision, err := s.CatalogRevision(ctx)
	if err != nil {
		t.Fatal(err)
	}
	c.call("POST", "/api/v1/duplicates/cleanup", jsonCommand(t, DuplicateCleanupCommand{RequestID: uuid.NewString(), Keeper: string(duplicate.ID), Remove: file.ID, KeeperRevision: scanning.SourceRevision(duplicate), RemoveRevision: scanning.SourceRevision(observation), ExpectedRevision: strconv.FormatInt(cleanupRevision, 10), Confirmed: true, VersionRemovalConfirmed: true, ByteCompare: true}), 409).Body.Close()
	managed := filepath.Join(t.TempDir(), "managed")
	if err := os.Mkdir(managed, 0700); err != nil {
		t.Fatal(err)
	}
	dest, err := engine.Authorize(ctx, managed)
	if err != nil {
		t.Fatal(err)
	}
	c.call("POST", "/api/v1/roots/manage", jsonCommand(t, RootManageCommand{RootID: string(dest.ID), ExpectedRevision: strconv.FormatInt(dest.Revision, 10), Action: "managed", Confirmed: true}), 200).Body.Close()
	dest, err = s.AuthorizedRoot(ctx, dest.ID)
	if err != nil {
		t.Fatal(err)
	}
	c.call("POST", "/api/v1/operations/approval", jsonCommand(t, WriteApprovalCommand{RootID: string(dest.ID), ExpectedRevision: strconv.FormatInt(dest.Revision, 10), Approved: true}), 200).Body.Close()
	input := OrganizationCommand{Photos: []string{string(observation.PhotoID)}, Files: []string{file.ID}, RootID: string(dest.ID), Prefix: "Imported"}
	preview := decodeResponse[OrganizationResult](t, c.call("POST", "/api/v1/organization/preview", jsonCommand(t, input), 200))
	if !preview.CanApply || len(preview.Items) != 1 || preview.Items[0].ReuseFileID != "" || preview.RequiredBytes != strconv.Itoa(len(data)+len(sidecar)) {
		t.Fatal(preview)
	}
	input.Token = preview.Token
	c.call("POST", "/api/v1/organization/apply", jsonCommand(t, OrganizationApplyCommand{Preview: input, RequestID: uuid.NewString(), Mode: "move", Confirmed: true}), 409).Body.Close()
	request := OrganizationApplyCommand{Preview: input, RequestID: uuid.NewString(), Mode: "copy", Confirmed: true}
	c.call("POST", "/api/v1/organization/apply", jsonCommand(t, request), 200).Body.Close()
	c.call("POST", "/api/v1/organization/apply", jsonCommand(t, request), 200).Body.Close()
	op := waitOperation(t, s, request.RequestID, "completed")
	instances, err := s.PhotoFiles(ctx, observation.PhotoID)
	if err != nil || len(instances) != 2 {
		t.Fatal(instances, err)
	}
	imported := filepath.Join(managed, op.Plan.Files[0].Destination)
	contents, err := os.ReadFile(imported)
	if err != nil || sha256.Sum256(contents) != sha256.Sum256(data) {
		t.Fatal("managed bytes", err)
	}
	// A new import intent must reuse this photo's verified managed representation.
	input.Token = ""
	repeat := decodeResponse[OrganizationResult](t, c.call("POST", "/api/v1/organization/preview", jsonCommand(t, input), 200))
	if repeat.Items[0].ReuseFileID == "" || repeat.RequiredBytes != "0" {
		t.Fatal("reimport planned another copy", repeat)
	}
	input.Token = repeat.Token
	reused := OrganizationApplyCommand{Preview: input, RequestID: uuid.NewString(), Mode: "copy", Confirmed: true}
	c.call("POST", "/api/v1/organization/apply", jsonCommand(t, reused), 200).Body.Close()
	reusedOp := waitOperation(t, s, reused.RequestID, "completed")
	if !reusedOp.Plan.Files[0].Reuse {
		t.Fatal("reuse not durable")
	}
	outcomes := decodeResponse[OperationItemsDTO](t, c.call("GET", "/api/v1/operations/"+reused.RequestID+"/items", "", 200))
	if len(outcomes.Items) != 2 || !outcomes.Items[0].Reuse || outcomes.Items[0].SourceFile != file.ID || outcomes.Items[0].State != "cataloged" {
		t.Fatal("per-file results omit verified reuse", outcomes)
	}
	c.call("POST", "/api/v1/operations/undo", jsonCommand(t, OperationCommand{ID: reused.RequestID, Confirmed: true}), 200).Body.Close()
	waitOperation(t, s, reused.RequestID, "undone")
	if _, err := os.Stat(imported); err != nil {
		t.Fatal("undo retired an existing keeper", err)
	}
	members, err := s.AlbumMembers(ctx, album.ID)
	if err != nil || len(members) != 1 || members[0] != observation.PhotoID {
		t.Fatal(members, err)
	}
	saved := decodeResponse[MetadataResult](t, c.call("GET", metadataURL, "", 200))
	if saved.Description != title || len(saved.Tags) != 2 {
		t.Fatal("import lost annotations", saved)
	}
	invalid := input
	invalid.Token = ""
	invalid.Files = []string{"9223372036854775807"}
	c.call("POST", "/api/v1/organization/preview", jsonCommand(t, invalid), 400).Body.Close()
	invalid.Files = []string{string(duplicate.ID)}
	c.call("POST", "/api/v1/organization/preview", jsonCommand(t, invalid), 400).Body.Close()
	duplicateURL := "/api/v1/library/photos/" + string(duplicate.PhotoID) + "/metadata"
	duplicateMetadata := decodeResponse[MetadataResult](t, c.call("GET", duplicateURL, "", 200))
	duplicateTitle := "Independent annotation on identical bytes"
	c.call("POST", duplicateURL, jsonCommand(t, MetadataCommand{ExpectedRevision: duplicateMetadata.Revision, ExpectedPolicyRevision: duplicateMetadata.PolicyRevision, Description: &duplicateTitle, Clear: []string{}}), 200).Body.Close()
	mixed := OrganizationCommand{Photos: []string{string(observation.PhotoID), string(duplicate.PhotoID)}, Files: []string{file.ID, string(duplicate.ID)}, RootID: string(dest.ID), Prefix: "Imported"}
	mixedPreview := decodeResponse[OrganizationResult](t, c.call("POST", "/api/v1/organization/preview", jsonCommand(t, mixed), 200))
	reuses := 0
	for _, item := range mixedPreview.Items {
		if item.ReuseFileID != "" {
			reuses++
		}
	}
	if !mixedPreview.CanApply || reuses != 1 || len(mixedPreview.Items) != 2 || mixedPreview.RequiredBytes != strconv.Itoa(len(data)) {
		t.Fatal("mixed copy/reuse batch", mixedPreview)
	}
	mixed.Token = mixedPreview.Token
	mixedRequest := OrganizationApplyCommand{Preview: mixed, RequestID: uuid.NewString(), Mode: "copy", Confirmed: true}
	c.call("POST", "/api/v1/organization/apply", jsonCommand(t, mixedRequest), 200).Body.Close()
	waitOperation(t, s, mixedRequest.RequestID, "completed")
	for id, description := range map[catalog.ID]string{observation.PhotoID: title, duplicate.PhotoID: duplicateTitle} {
		locations, err := s.PhotoFiles(ctx, id)
		if err != nil || len(locations) != 2 {
			t.Fatal("copy/reuse collapsed distinct photos", locations, err)
		}
		annotation := decodeResponse[MetadataResult](t, c.call("GET", "/api/v1/library/photos/"+string(id)+"/metadata", "", 200))
		if annotation.Description != description {
			t.Fatal("copy/reuse collapsed distinct annotations", annotation)
		}
	}
	managedView := decodeResponse[BrowseResult](t, c.call("GET", "/api/v1/library/browse?root="+string(dest.ID), "", 200))
	if managedView.Total != 2 {
		t.Fatal("managed folder omitted imported instances", managedView)
	}
	for _, item := range managedView.Items {
		if item.RootID != string(dest.ID) || item.Status != "present" {
			t.Fatal("managed folder selected another root", item)
		}
	}
	groups := decodeResponse[ViewGroupsDTO](t, c.call("GET", "/api/v1/library/browse?groups=timeline&level=year&root="+string(dest.ID), "", 200))
	if len(groups.Groups) != 1 || groups.Groups[0].Count != 2 {
		t.Fatal("grouped views lost root-filtered instances", groups)
	}
	c.call("POST", "/api/v1/roots/manage", jsonCommand(t, RootManageCommand{RootID: string(root.ID), ExpectedRevision: strconv.FormatInt(root.Revision, 10), Action: "remove", Confirmed: true}), 200).Body.Close()
	disconnected := decodeResponse[BrowseResult](t, c.call("GET", "/api/v1/library/browse", "", 200))
	for _, item := range disconnected.Items {
		if item.ID == string(observation.PhotoID) && (item.RootID != string(dest.ID) || item.Status != "present") {
			t.Fatal("offline original hid available managed copy", item)
		}
	}
	currentRoot, err := s.AuthorizedRoot(ctx, root.ID)
	if err != nil {
		t.Fatal(err)
	}
	c.call("POST", "/api/v1/roots/manage", jsonCommand(t, RootManageCommand{RootID: string(root.ID), ExpectedRevision: strconv.FormatInt(currentRoot.Revision, 10), Action: "reconnect", Confirmed: true}), 200).Body.Close()
	input.Token = ""
	if err := os.WriteFile(imported+".xmp", append(append([]byte{}, sidecar...), ' '), 0600); err != nil {
		t.Fatal(err)
	}
	c.call("POST", "/api/v1/organization/preview", jsonCommand(t, input), 409).Body.Close()
	if err := os.WriteFile(imported+".xmp", sidecar, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(imported, imported+".offline"); err != nil {
		t.Fatal(err)
	}
	c.call("POST", "/api/v1/organization/preview", jsonCommand(t, input), 409).Body.Close()
	if err := os.Rename(imported+".offline", imported); err != nil {
		t.Fatal(err)
	}
	// Even a same-length external change cannot be blessed as a reusable keeper.
	corrupt := append([]byte{}, data...)
	corrupt[len(corrupt)-1] ^= 1
	if err := os.WriteFile(imported, corrupt, 0600); err != nil {
		t.Fatal(err)
	}
	input.Token = ""
	c.call("POST", "/api/v1/organization/preview", jsonCommand(t, input), 409).Body.Close()
	for name, expected := range map[string]struct {
		bytes []byte
		stamp time.Time
	}{
		original: {data, before.ModTime()}, original + ".xmp": {sidecar, sideBefore.ModTime()}, secondFile: {data, otherBefore.ModTime()},
	} {
		actual, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(name)
		if err != nil || sha256.Sum256(actual) != sha256.Sum256(expected.bytes) || !info.ModTime().Equal(expected.stamp) {
			t.Fatal("unmanaged original mutated", name, err)
		}
	}
}

func TestDiscoveryRootLifecycleAndMutationFences(t *testing.T) {
	_, s, c, _, original, file := productionMediaHost(t)
	ctx := context.Background()
	grant, err := s.AuthorizedRoot(ctx, catalog.ID(file.RootID))
	if err != nil {
		t.Fatal(err)
	}
	command := RootManageCommand{RootID: file.RootID, ExpectedRevision: strconv.FormatInt(grant.Revision, 10), Action: "remove", Confirmed: false}
	c.call("POST", "/api/v1/roots/manage", jsonCommand(t, command), 400).Body.Close()
	command.Confirmed = true
	c.call("POST", "/api/v1/roots/manage", jsonCommand(t, command), 200).Body.Close()
	grant, err = s.AuthorizedRoot(ctx, grant.ID)
	if err != nil {
		t.Fatal(err)
	}
	if grant.Active {
		t.Fatal("remove did not revoke")
	}
	command.ExpectedRevision = strconv.FormatInt(grant.Revision, 10)
	command.Action = "reconnect"
	c.call("POST", "/api/v1/roots/manage", jsonCommand(t, command), 200).Body.Close()
	grant, err = s.AuthorizedRoot(ctx, grant.ID)
	if err != nil || !grant.Active {
		t.Fatal(grant, err)
	}
	command.ExpectedRevision = strconv.FormatInt(grant.Revision, 10)
	command.Action = "managed"
	c.call("POST", "/api/v1/roots/manage", jsonCommand(t, command), 200).Body.Close()
	grant, err = s.AuthorizedRoot(ctx, grant.ID)
	if err != nil {
		t.Fatal(err)
	}
	c.call("POST", "/api/v1/operations/approval", jsonCommand(t, WriteApprovalCommand{RootID: file.RootID, ExpectedRevision: strconv.FormatInt(grant.Revision, 10), Approved: true}), 200).Body.Close()
	observation, err := s.ObservedFile(ctx, catalog.ID(file.ID))
	if err != nil {
		t.Fatal(err)
	}
	previewInput := OrganizationCommand{Photos: []string{string(observation.PhotoID)}, Files: []string{file.ID}, RootID: file.RootID, Prefix: "Old-plan"}
	preview := decodeResponse[OrganizationResult](t, c.call("POST", "/api/v1/organization/preview", jsonCommand(t, previewInput), 200))
	command.ExpectedRevision = strconv.FormatInt(grant.Revision, 10)
	command.Action = "reference"
	c.call("POST", "/api/v1/roots/manage", jsonCommand(t, command), 200).Body.Close()
	previewInput.Token = preview.Token
	c.call("POST", "/api/v1/organization/apply", jsonCommand(t, OrganizationApplyCommand{Preview: previewInput, RequestID: uuid.NewString(), Mode: "move", Confirmed: true}), 409).Body.Close()
	if _, err := os.Stat(original); err != nil {
		t.Fatal("legacy approval changed source", err)
	}
	grant, err = s.AuthorizedRoot(ctx, grant.ID)
	if err != nil {
		t.Fatal(err)
	}
	allowed, err := s.WriteApproved(ctx, grant)
	if err != nil || allowed {
		t.Fatal("reclassification retained write authority", err)
	}
	command.ExpectedRevision = strconv.FormatInt(grant.Revision, 10)
	command.Action = "remove"
	c.call("POST", "/api/v1/roots/manage", jsonCommand(t, command), 200).Body.Close()
	grant, err = s.AuthorizedRoot(ctx, grant.ID)
	if err != nil {
		t.Fatal(err)
	}
	command.ExpectedRevision = strconv.FormatInt(grant.Revision, 10)
	command.Action = "forget"
	c.call("POST", "/api/v1/roots/manage", jsonCommand(t, command), 200).Body.Close()
	grant, err = s.AuthorizedRoot(ctx, grant.ID)
	if err != nil || !grant.Forgotten {
		t.Fatal("forget not persisted", grant, err)
	}
	if _, err := os.Stat(original); err != nil {
		t.Fatal("forget touched source", err)
	}
}
