package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"

	"github.com/otuschhoff/piclib/internal/driveprovider"
)

type stagedClient interface {
	scenarioClient
	StageReplacement(context.Context, driveprovider.File, driveprovider.UploadRequest) (driveprovider.File, error)
	DownloadRevision(context.Context, driveprovider.File, int64) ([]byte, driveprovider.File, error)
	Get(context.Context, string) (driveprovider.File, error)
}

func stagedScenario(ctx context.Context, client stagedClient, folder, original driveprovider.File, intent string, out io.Writer) error {
	for _, action := range []func() error{
		func() error {
			_, err := client.Rename(ctx, original.ID, "", "must-not-overwrite.bin", intent+"-unsafe-rename")
			return err
		},
		func() error { _, err := client.Trash(ctx, original.ID, "", intent+"-unsafe-trash"); return err },
	} {
		var classified *driveprovider.Error
		if !errors.As(action(), &classified) || classified.Kind != driveprovider.Conflict {
			return fmt.Errorf("unsafe unvalidated mutation was not explicitly rejected")
		}
	}
	fmt.Fprintln(out, "PASS: rename/trash without proven validators return explicit conflict; original unchanged")
	newID, err := client.GenerateID(ctx)
	if err != nil {
		return err
	}
	content := make([]byte, 256<<10)
	if _, err := rand.Read(content); err != nil {
		return fmt.Errorf("random data unavailable")
	}
	staged, err := client.StageReplacement(ctx, original, driveprovider.UploadRequest{
		ID: newID, ParentID: folder.ID, Name: "generated-staged-replacement.bin", MIMEType: original.MIMEType,
		Intent: intent + "-stage", Content: content,
	})
	if err != nil {
		return stepError("stage distinct replacement", err)
	}
	data, _, err := readGenerated(ctx, client, staged.ID, int64(len(content)), out)
	if err != nil {
		return err
	}
	if staged.ID == original.ID || !bytes.Equal(data, content) {
		return fmt.Errorf("staged replacement proof failed")
	}
	after, err := client.Get(ctx, original.ID)
	if err != nil {
		return err
	}
	if after.Version != original.Version || after.HeadRevisionID != original.HeadRevisionID || after.Name != original.Name ||
		after.MD5Checksum != original.MD5Checksum || after.Size != original.Size {
		return fmt.Errorf("original changed during create-only staging")
	}
	fmt.Fprintln(out, "PASS: NEW stable-ID content/metadata replacement staged and immutable-download verified; original preserved")
	resumeID, err := client.GenerateID(ctx)
	if err != nil {
		return stepError("interruption: generate new stable ID", err)
	}
	content = make([]byte, 512<<10)
	if _, err := rand.Read(content); err != nil {
		return fmt.Errorf("random data unavailable")
	}
	capability := ""
	request := driveprovider.UploadRequest{
		ID: resumeID, ParentID: folder.ID, Name: "generated-interrupted.bin", MIMEType: "application/octet-stream",
		Intent: intent + "-resume", Content: content, ChunkBytes: 256 << 10,
		PersistSession: func(value string) error { capability = value; return nil },
	}
	_, err = client.Upload(ctx, request)
	var classified *driveprovider.Error
	if !errors.As(err, &classified) || classified.Kind != driveprovider.Incomplete || classified.Status != 308 || capability == "" {
		return stepError("interruption: expected partial HTTP308 checkpoint", err)
	}
	fmt.Fprintln(out, "PASS: partial generated upload checkpointed at HTTP308; resuming SAME session and stable ID")
	request.SessionURL, request.ChunkBytes, request.PersistSession = capability, 0, nil
	resumed, err := client.Upload(ctx, request)
	capability, request.SessionURL = "", ""
	if err != nil {
		return stepError("interruption: status probe and remaining suffix upload", err)
	}
	data, _, err = readGenerated(ctx, client, resumed.ID, int64(len(content)), out)
	if err != nil {
		return stepError("interruption: immutable revision verification", err)
	}
	if resumed.ID != resumeID || !bytes.Equal(data, content) {
		return fmt.Errorf("immutable resumed payload proof failed")
	}
	fmt.Fprintln(out, "PASS: generated partial-chunk interruption/status-probe/suffix-resume and immutable hash verification")
	children, err := client.ListAll(ctx, folder.ID)
	if err != nil {
		return err
	}
	if len(children) != 3 {
		return fmt.Errorf("staged generated inventory mismatch")
	}
	fmt.Fprintln(out, "PASS: original plus two distinct generated stable IDs inventoried")
	fmt.Fprintln(out, "STAGED-ONLY: no overwrite/rename/trash or manifest publication claimed; runtime needs durable ID mapping and fork-detecting immutable manifest generations or proven CAS")
	return nil
}
