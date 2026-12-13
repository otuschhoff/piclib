package drivesync

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/source"
)

func TestNativeRepresentationUndoRetainsSharedEditionAndOriginal(t *testing.T) {
	f := fixture(t, true)
	before, err := f.store.DriveFiles(f.ctx, f.root.ID, "Photos")
	if err != nil || len(before) != 1 {
		t.Fatal(err)
	}
	original := before[0]
	upload := uuid.NewString()
	data := []byte("fixture:second representation")
	if err := f.service.stageDownload(f.ctx, upload, "second.jpg", data); err != nil {
		t.Fatal(err)
	}
	u, err := f.store.Upload(f.ctx, upload)
	if err != nil {
		t.Fatal(err)
	}
	x := catalog.Extraction{Format: "jpeg", Width: 20, Height: 10, Metadata: []byte(`{"tags":{}}`)}
	file, err := f.store.ReserveDriveRepresentation(f.ctx, f.root.ID, "Second", x, original.Photo, original.Version)
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.NewString()
	file.Upload = upload
	file.Source = stagedName(u)
	file.Signature = *u.Signature
	file.SHA256 = hash(data)
	file.Destination = "Photos/second.jpg"
	operationPaths(&file, id)
	clock, err := f.store.CatalogRevision(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	op, err := f.store.CreateOperation(f.ctx, catalog.Operation{ID: id, RequestHash: hash([]byte(id)), Mode: "copy", Plan: catalog.OperationPlan{Destination: f.root, Files: []catalog.OperationFile{file}}}, clock)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.cfg.Operations.Handler().Run(f.ctx, source.Root{}, catalog.JobItem{JobID: *op.Job}, nil); err != nil {
		t.Fatal(err)
	}
	op, err = f.store.Operation(f.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	published := op.Plan.Files[0]
	sig, err := f.root.Source.Inspect(published.Destination)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.root.Source.RecoverRename(f.ctx, published.Destination, published.UndoRecovery, sig, published.SHA256, func() error { return f.store.CheckDriveAuthority(f.ctx, f.root.ID, f.root.Revision) }); err != nil {
		t.Fatal(err)
	}
	if err := f.store.CommitOperationUndo(f.ctx, op, 1, nil); err != nil {
		t.Fatal(err)
	}
	after, err := f.store.DriveFiles(f.ctx, f.root.ID, "Photos")
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != 1 || after[0].ID != original.ID || after[0].Photo != original.Photo || after[0].Version != original.Version {
		t.Fatalf("undo damaged shared edition: %+v", after)
	}
	recovered, err := os.ReadFile(filepath.Join(f.root.Source.Path, published.UndoRecovery))
	if err != nil || hash(recovered) != hash(data) {
		t.Fatal("undo recovery bytes lost")
	}
}
