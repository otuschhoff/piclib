package runtimehost

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"image/jpeg"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/imaging"
	"github.com/otuschhoff/piclib/internal/metadata"
)

func TestViewerRotationCatalogCommitAndUndo(t *testing.T) {
	h, store, client, _, path, originalFile := productionMediaHost(t)
	ctx := t.Context()
	tools, err := imaging.New()
	if err != nil {
		t.Fatal(err)
	}
	h.scanner.Render = func(ctx context.Context, file *os.File) ([]byte, string, error) {
		preview, err := tools.RenderFile(ctx, file, 320, false)
		provenance, marshalErr := json.Marshal(preview.Provenance)
		return preview.JPEG, string(provenance), errors.Join(err, marshalErr)
	}
	h.scanner.RenderPreview = h.scanner.Render
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	endpoint := "/api/v1/library/files/" + originalFile.ID + "/rotation"
	initial := decodeResponse[RotationDTO](t, client.call("GET", endpoint, "", 200))
	if initial.Orientation != 1 || initial.CanCommit {
		t.Fatal("initial rotation state", initial)
	}
	command := RotationCommand{ExpectedRevision: initial.PhotoRevision, SourceRevision: initial.SourceRevision, Clockwise: true}
	rotated := decodeResponse[RotationDTO](t, client.call("POST", endpoint, jsonCommand(t, command), 200))
	if rotated.Orientation != 6 || rotated.CanCommit || rotated.SourceRevision == initial.SourceRevision {
		t.Fatal("rotation did not use catalog-only/reference-root safeguards", rotated)
	}
	client.call("POST", endpoint, jsonCommand(t, command), 409).Body.Close()
	afterCatalog, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, afterCatalog) {
		t.Fatal("catalog rotation wrote the original", err)
	}
	client.call("GET", "/api/v1/media/files/"+originalFile.ID+"/preview?revision="+initial.SourceRevision, "", 409).Body.Close()
	response := client.call("GET", "/api/v1/media/files/"+originalFile.ID+"/preview?revision="+rotated.SourceRevision, "", 200)
	pixels, err := jpeg.DecodeConfig(response.Body)
	response.Body.Close()
	if err != nil || pixels.Width != 30 || pixels.Height != 40 {
		t.Fatal("catalog rotation was not applied to preview pixels", pixels, err)
	}
	id := catalog.ID(originalFile.ID)
	observed, err := store.ObservedFile(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	grant, err := store.AuthorizedRoot(ctx, observed.RootID)
	if err != nil {
		t.Fatal(err)
	}
	grant = managedTestRoot(t, store, grant)
	if err := store.SetWriteAuthority(ctx, grant.ID, grant.Revision, true); err != nil {
		t.Fatal(err)
	}
	allowed := decodeResponse[RotationDTO](t, client.call("GET", endpoint, "", 200))
	if !allowed.CanCommit {
		t.Fatal("approved managed source cannot commit", allowed)
	}
	previewInput := MetadataSyncCommand{RequestID: uuid.NewString(), File: originalFile.ID, Orientation: true}
	preview := decodeResponse[MetadataSyncDTO](t, client.call("POST", "/api/v1/sync/preview", jsonCommand(t, previewInput), 200))
	apply := MetadataSyncApplyCommand{ID: preview.ID, Token: preview.Token, Confirmed: true, ConflictsConfirmed: true, JPEGConsent: true}
	client.call("POST", "/api/v1/sync/apply", jsonCommand(t, apply), 400).Body.Close()
	apply.OrientationConsent = true
	client.call("POST", "/api/v1/sync/apply", jsonCommand(t, apply), 200).Body.Close()
	op := waitOperation(t, store, preview.ID, "completed")
	committed, err := (metadata.Reader{}).Read(ctx, path)
	if err != nil || committed.Orientation != 6 || committed.Assumed {
		t.Fatal("orientation not committed to actual EXIF", committed, err)
	}
	state := decodeResponse[RotationDTO](t, client.call("GET", endpoint, "", 200))
	if state.Orientation != 6 || state.CanCommit {
		t.Fatal("commit doubled rotation or remained pending", state)
	}
	response = client.call("GET", "/api/v1/media/files/"+originalFile.ID+"/thumbnail?revision="+state.SourceRevision, "", 200)
	data, err := io.ReadAll(response.Body)
	response.Body.Close()
	pixels, decodeErr := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil || decodeErr != nil || pixels.Width != 30 || pixels.Height != 40 {
		t.Fatal("commit applied orientation twice", pixels, err, decodeErr)
	}
	client.call("POST", "/api/v1/operations/undo", jsonCommand(t, OperationCommand{ID: op.ID, Confirmed: true}), 200).Body.Close()
	waitOperation(t, store, op.ID, "undone")
	restored, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, restored) {
		t.Fatal("conditional undo did not restore exact source bytes", err)
	}
	state = decodeResponse[RotationDTO](t, client.call("GET", endpoint, "", 200))
	if state.Orientation != 6 || !state.CanCommit {
		t.Fatal("undo of file commit discarded the independent catalog rotation", state)
	}
	if _, err := strconv.ParseInt(state.PhotoRevision, 10, 64); err != nil {
		t.Fatal(err)
	}
}

func TestRotationRouteCapabilities(t *testing.T) {
	path := "/api/v1/library/files/1/rotation"
	if routeCapability("GET", path) != catalog.ReadLibrary || routeCapability("POST", path) != catalog.EditLibrary || routeCapability("POST", "/api/v1/sync/apply") != catalog.AdminLibrary {
		t.Fatal("catalog rotation and original writes have incorrect role separation")
	}
}

func TestViewerORFOrientationCommitAndUndo(t *testing.T) {
	h, store, client, _, original, initial := productionMediaHost(t)
	ctx := t.Context()
	root, err := store.AuthorizedRoot(ctx, catalog.ID(initial.RootID))
	if err != nil {
		t.Fatal(err)
	}
	root = managedTestRoot(t, store, root)
	if err := store.SetWriteAuthority(ctx, root.ID, root.Revision, true); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(filepath.Dir(original), "sensor.orf")
	before := make([]byte, 4096)
	copy(before, "IIRO")
	binary.LittleEndian.PutUint32(before[4:], 8)
	binary.LittleEndian.PutUint16(before[8:], 1)
	binary.LittleEndian.PutUint16(before[10:], 0x112)
	binary.LittleEndian.PutUint16(before[12:], 3)
	binary.LittleEndian.PutUint32(before[14:], 1)
	binary.LittleEndian.PutUint16(before[18:], 1)
	copy(before[1024:], "synthetic sensor bytes must remain immutable")
	if err := os.WriteFile(path, before, 0600); err != nil {
		t.Fatal(err)
	}
	prior := h.scanner.Extract
	h.scanner.Extract = func(ctx context.Context, file *os.File) (catalog.Extraction, error) {
		if filepath.Ext(file.Name()) == ".orf" {
			return catalog.Extraction{Format: "orf", Width: 16, Height: 12, Metadata: json.RawMessage(`{"orientation":1,"raw":{"sensorOrientation":1},"tags":{}}`)}, nil
		}
		return prior(ctx, file)
	}
	job, err := h.scanner.Start(ctx, root.ID, uuid.NewString(), false)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		run, err := store.Scan(ctx, job.ID)
		if err != nil {
			t.Fatal(err)
		}
		if run.State == "completed" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("synthetic ORF observation did not finish: %+v", run)
		}
		time.Sleep(10 * time.Millisecond)
	}
	file, err := store.ObservedPath(ctx, root.ID, "sensor.orf")
	if err != nil {
		t.Fatal(err)
	}
	endpoint := "/api/v1/library/files/" + string(file.ID) + "/rotation"
	state := decodeResponse[RotationDTO](t, client.call("GET", endpoint, "", 200))
	state = decodeResponse[RotationDTO](t, client.call("POST", endpoint, jsonCommand(t, RotationCommand{ExpectedRevision: state.PhotoRevision, SourceRevision: state.SourceRevision, Clockwise: true}), 200))
	if !state.CanCommit || state.Orientation != 6 {
		t.Fatal("managed ORF cannot commit its catalog rotation", state)
	}
	plan := decodeResponse[MetadataSyncDTO](t, client.call("POST", "/api/v1/sync/preview", jsonCommand(t, MetadataSyncCommand{RequestID: uuid.NewString(), File: string(file.ID), Orientation: true}), 200))
	if plan.JPEG || plan.Orientation != 6 {
		t.Fatal("ORF incorrectly routed to JPEG/XMP rewriting", plan)
	}
	apply := MetadataSyncApplyCommand{ID: plan.ID, Token: plan.Token, Confirmed: true, ConflictsConfirmed: true, OrientationConsent: true}
	client.call("POST", "/api/v1/sync/apply", jsonCommand(t, apply), 200).Body.Close()
	op := waitOperation(t, store, plan.ID, "completed")
	after, err := os.ReadFile(path)
	expected := bytes.Clone(before)
	binary.LittleEndian.PutUint16(expected[18:], 6)
	if err != nil || !bytes.Equal(after, expected) {
		t.Fatal("ORF commit modified sensor or unrelated bytes", err)
	}
	state = decodeResponse[RotationDTO](t, client.call("GET", endpoint, "", 200))
	if state.Orientation != 6 || state.CanCommit {
		t.Fatal("ORF catalog observation was not reconciled after file commit", state)
	}
	client.call("POST", "/api/v1/operations/undo", jsonCommand(t, OperationCommand{ID: op.ID, Confirmed: true}), 200).Body.Close()
	waitOperation(t, store, op.ID, "undone")
	restored, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, restored) {
		t.Fatal("ORF recovery did not restore the exact original", err)
	}
}
