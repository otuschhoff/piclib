package drivesync

import (
	"encoding/json"
	"path"
	"testing"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/driveprovider"
	"github.com/otuschhoff/piclib/internal/source"
)

func TestDriveSyncMirrorsLocalSubdirectoryStructure(t *testing.T) {
	f := fixture(t, false)
	// Import two nested photos under Photos/2024/2024-06 and Photos/2024/2024-07.
	addPhoto := func(rel string, body []byte) {
		t.Helper()
		uploadID := uuid.NewString()
		if err := f.service.stageDownload(f.ctx, uploadID, path.Base(rel), body); err != nil {
			t.Fatal(err)
		}
		u, err := f.store.Upload(f.ctx, uploadID)
		if err != nil {
			t.Fatal(err)
		}
		x := catalog.Extraction{Format: "jpeg", Width: 20, Height: 10, Metadata: json.RawMessage(`{"tags":{}}`)}
		opFile, err := f.store.ReserveImport(f.ctx, f.root.ID, path.Base(rel), x, nil)
		if err != nil {
			t.Fatal(err)
		}
		opID := uuid.NewString()
		opFile.Upload = uploadID
		opFile.Source = stagedName(u)
		opFile.Signature = *u.Signature
		opFile.SHA256 = hash(body)
		opFile.Destination = rel
		opFile.Extraction = x
		operationPaths(&opFile, opID)
		rev, err := f.store.CatalogRevision(f.ctx)
		if err != nil {
			t.Fatal(err)
		}
		op, err := f.store.CreateOperation(f.ctx, catalog.Operation{ID: opID, RequestHash: hash([]byte(opID)), Mode: "copy", Plan: catalog.OperationPlan{Destination: f.root, Files: []catalog.OperationFile{opFile}}}, rev)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.service.cfg.Operations.Handler().Run(f.ctx, source.Root{}, catalog.JobItem{JobID: *op.Job}, nil); err != nil {
			t.Fatal(err)
		}
	}
	addPhoto("Photos/2024/2024-06/june.jpg", []byte("fixture:june-photo-bytes"))
	addPhoto("Photos/2024/2024-07/july.jpg", []byte("fixture:july-photo-bytes"))

	plan, err := f.service.Preview(f.ctx, f.selection.ID)
	if err != nil || len(plan.Items) != 2 {
		t.Fatalf("expected 2 nested items in preview, got %+v %v", plan.Items, err)
	}
	decisions := make([]Decision, 0, len(plan.Items))
	for _, it := range plan.Items {
		decisions = append(decisions, Decision{Key: it.Key, Choice: "keep-local"})
	}
	applied, err := f.service.Apply(f.ctx, ApplyRequest{ID: plan.ID, Snapshot: plan.Snapshot, Confirmed: true, Decisions: decisions})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.service.Run(f.ctx, applied.ID, nil); err != nil {
		t.Fatal(err)
	}

	// Verify exact mirrored folder hierarchy in Google Drive with zero duplicate "2024" folders.
	var year2024ID, juneDirID, julyDirID string
	yearCount := 0
	for _, file := range f.provider.files {
		if file.MIMEType != driveprovider.FolderMIME {
			continue
		}
		switch {
		case file.Name == "2024" && contains(file.Parents, f.selection.FolderID):
			year2024ID = file.ID
			yearCount++
		case file.Name == "2024-06":
			juneDirID = file.ID
		case file.Name == "2024-07":
			julyDirID = file.ID
		}
	}
	if yearCount != 1 || year2024ID == "" || juneDirID == "" || julyDirID == "" {
		t.Fatalf("expected mirrored 2024/{2024-06,2024-07} folders without duplicates, got yearCount=%d year=%q june=%q july=%q", yearCount, year2024ID, juneDirID, julyDirID)
	}
	if !contains(f.provider.files[juneDirID].Parents, year2024ID) || !contains(f.provider.files[julyDirID].Parents, year2024ID) {
		t.Fatalf("expected 2024-06 and 2024-07 to be children of 2024")
	}
	sel, err := f.service.selection(f.ctx, f.selection.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range sel.Baseline {
		rf := f.provider.files[b.RemoteID]
		if b.Path == "Photos/2024/2024-06/june.jpg" && !contains(rf.Parents, juneDirID) {
			t.Fatalf("expected june.jpg inside 2024/2024-06 (%s), got parents %v", juneDirID, rf.Parents)
		}
		if b.Path == "Photos/2024/2024-07/july.jpg" && !contains(rf.Parents, julyDirID) {
			t.Fatalf("expected july.jpg inside 2024/2024-07 (%s), got parents %v", julyDirID, rf.Parents)
		}
	}

	// Subsequent Preview walks the nested Drive tree and sees both files in_sync.
	recheck, err := f.service.Preview(f.ctx, f.selection.ID)
	if err != nil || len(recheck.Items) != 2 {
		t.Fatalf("recheck preview failed: %+v %v", recheck.Items, err)
	}
	for _, it := range recheck.Items {
		if it.Classification != "in_sync" {
			t.Fatalf("expected %s to be in_sync, got %s", it.Path, it.Classification)
		}
	}
	_ = source.Signature{}
}
