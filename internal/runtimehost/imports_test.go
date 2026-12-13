package runtimehost

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/catalog"
)

func TestExplicitImportDecisionsAndUndo(t *testing.T) {
	for _, decision := range []string{"separate", "reuse", "version"} {
		t.Run(decision, func(t *testing.T) {
			_, store, client, engine, original, file := productionMediaHost(t)
			ctx := context.Background()
			fileID, err := catalog.ParseID(file.ID)
			if err != nil {
				t.Fatal(err)
			}
			observed, err := store.ObservedFile(ctx, fileID)
			if err != nil {
				t.Fatal(err)
			}
			if decision == "separate" {
				if err := os.WriteFile(original+".xmp", []byte("<xmp>keep source metadata unchanged</xmp>"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			directory := filepath.Join(t.TempDir(), "managed")
			if err := os.Mkdir(directory, 0700); err != nil {
				t.Fatal(err)
			}
			dest, err := engine.Authorize(ctx, directory)
			if err != nil {
				t.Fatal(err)
			}
			dest = managedTestRoot(t, store, dest)
			if err := store.SetWriteAuthority(ctx, dest.ID, dest.Revision, true); err != nil {
				t.Fatal(err)
			}
			input := ImportCommand{RequestID: uuid.NewString(), SourceRoot: file.RootID, Source: filepath.Base(original), DestinationRoot: string(dest.ID), Prefix: "Imports", Decision: "inspect"}
			inspect := decodeResponse[ImportPreviewDTO](t, client.call("POST", "/api/v1/imports/preview", jsonCommand(t, input), 200))
			if inspect.Token != "" || len(inspect.Duplicates) != 1 || inspect.SHA256 != observed.SHA256 {
				t.Fatal("inspection must not apply or hide duplicates", inspect)
			}
			input.Decision = decision
			input.ReuseFile = file.ID
			input.TargetPhoto = string(observed.PhotoID)
			preview := decodeResponse[ImportPreviewDTO](t, client.call("POST", "/api/v1/imports/preview", jsonCommand(t, input), 200))
			if decision == "separate" && (preview.SidecarSource == "" || preview.SidecarSHA256 == "") {
				t.Fatal("import sidecar was not approved", preview)
			}
			client.call("POST", "/api/v1/imports/preview", jsonCommand(t, input), 200).Body.Close()
			command := ImportApplyCommand{ID: input.RequestID, Token: preview.Token, Confirmed: true}
			client.call("POST", "/api/v1/imports/apply", jsonCommand(t, command), 200).Body.Close()
			client.call("POST", "/api/v1/imports/apply", jsonCommand(t, command), 200).Body.Close()
			op := waitOperation(t, store, input.RequestID, "completed")
			imported, err := store.ObservedFile(ctx, *op.Plan.Files[0].File)
			if err != nil {
				t.Fatal(err)
			}
			if imported.SHA256 != observed.SHA256 {
				t.Fatal("import bytes differ")
			}
			if decision == "separate" && imported.PhotoID == observed.PhotoID {
				t.Fatal("separate decision collapsed duplicate")
			}
			if decision != "separate" && imported.PhotoID != observed.PhotoID {
				t.Fatal("existing photo not reused")
			}
			if decision == "reuse" && imported.RepresentationID != observed.RepresentationID {
				t.Fatal("exact representation not reused")
			}
			client.call("POST", "/api/v1/operations/undo", jsonCommand(t, OperationCommand{ID: op.ID, Confirmed: true}), 200).Body.Close()
			waitOperation(t, store, op.ID, "undone")
			if _, err := os.Stat(original); err != nil {
				t.Fatal("copy import altered original", err)
			}
			if decision == "version" {
				photo, err := store.Photo(ctx, observed.PhotoID)
				if err != nil {
					t.Fatal(err)
				}
				if photo.ID != observed.PhotoID {
					t.Fatal("target photo lost")
				}
			}
		})
	}
}

func uploadChunkForTest(t *testing.T, client *testClient, id string, offset int64, data []byte, hash string, status int) {
	t.Helper()
	req, err := http.NewRequest("POST", client.base+"/api/v1/uploads/"+id+"/chunk", bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", client.base)
	req.Header.Set("X-Piclib-CSRF", client.session.CSRF)
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("X-Piclib-Offset", strconv.FormatInt(offset, 10))
	req.Header.Set("X-Piclib-SHA256", hash)
	response, err := client.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != status {
		body, _ := io.ReadAll(response.Body)
		t.Fatalf("chunk status %d want %d: %s", response.StatusCode, status, body)
	}
}
func TestResumableUploadChecksumAndVerifiedImport(t *testing.T) {
	_, store, client, engine, original, _ := productionMediaHost(t)
	ctx := context.Background()
	data, err := os.ReadFile(original)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])
	command := UploadCommand{ID: uuid.NewString(), Name: "IMG-20240229-WA0001.jpg", Bytes: strconv.Itoa(len(data)), SHA256: hash}
	upload := decodeResponse[UploadDTO](t, client.call("POST", "/api/v1/uploads", jsonCommand(t, command), 200))
	uploadChunkForTest(t, client, upload.ID, 0, data, "wrong", 409)
	current, err := store.Upload(ctx, upload.ID)
	if err != nil || current.Offset != 0 {
		t.Fatal("bad chunk advanced offset", err)
	}
	first := data[:len(data)/2]
	firstSum := sha256.Sum256(first)
	uploadChunkForTest(t, client, upload.ID, 0, first, hex.EncodeToString(firstSum[:]), 200)
	uploadChunkForTest(t, client, upload.ID, 0, first, hex.EncodeToString(firstSum[:]), 409)
	client.call("POST", "/api/v1/uploads", jsonCommand(t, command), 200).Body.Close()
	tail := data[len(first):]
	tailSum := sha256.Sum256(tail)
	uploadChunkForTest(t, client, upload.ID, int64(len(first)), tail, hex.EncodeToString(tailSum[:]), 200)
	completed := decodeResponse[UploadDTO](t, client.call("POST", "/api/v1/uploads/"+upload.ID+"/complete", "{}", 200))
	if completed.State != "complete" || completed.SHA256 != hash {
		t.Fatal("upload did not verify", completed)
	}
	directory := filepath.Join(t.TempDir(), "managed")
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	dest, err := engine.Authorize(ctx, directory)
	if err != nil {
		t.Fatal(err)
	}
	dest = managedTestRoot(t, store, dest)
	if err := store.SetWriteAuthority(ctx, dest.ID, dest.Revision, true); err != nil {
		t.Fatal(err)
	}
	input := ImportCommand{RequestID: uuid.NewString(), UploadID: upload.ID, DestinationRoot: string(dest.ID), Prefix: "Uploaded", Decision: "separate"}
	preview := decodeResponse[ImportPreviewDTO](t, client.call("POST", "/api/v1/imports/preview", jsonCommand(t, input), 200))
	if !strings.HasPrefix(preview.Destination, "Uploaded/2024/2024-02/2024-02-29") {
		t.Fatal("upload filename date missing from organization preview", preview.Destination)
	}
	client.call("POST", "/api/v1/imports/apply", jsonCommand(t, ImportApplyCommand{ID: input.RequestID, Token: preview.Token, Confirmed: true}), 200).Body.Close()
	op := waitOperation(t, store, input.RequestID, "completed")
	imported, err := store.ObservedFile(ctx, *op.Plan.Files[0].File)
	if err != nil || imported.SHA256 != hash {
		t.Fatal("upload import bytes", err)
	}
	view, err := store.FileMetadata(ctx, imported.ID)
	if err != nil {
		t.Fatal(err)
	}
	foundDate := false
	for _, field := range view.Fields {
		if field.Name == "capture_date" && field.Date != nil {
			foundDate = field.Date.Local == "2024-02-29" && field.Date.Precision == "day" && field.Date.SourceKind == "inferred"
		}
	}
	if !foundDate {
		t.Fatal("upload staging name replaced original filename date", view)
	}
	client.call("POST", "/api/v1/uploads/"+upload.ID+"/expire", jsonCommand(t, OperationCommand{Confirmed: true}), 200).Body.Close()
	root, err := store.AuthorizedRoot(ctx, dest.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := root.Source.Inspect(imported.RelativePath); err != nil {
		t.Fatal("staging discard removed publication", err)
	}
}
