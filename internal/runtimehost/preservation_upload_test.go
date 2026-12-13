package runtimehost

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/preservation"
	"github.com/otuschhoff/piclib/internal/source"
)

func TestPrivateBackupCompletedUploadAndFreshRestoredSignature(t *testing.T) {
	_, _, client, _, original, _ := productionMediaHost(t)
	data, err := os.ReadFile(original)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])
	command := UploadCommand{ID: uuid.NewString(), Name: "owned.jpg", Bytes: strconv.Itoa(len(data)), SHA256: hash}
	decodeResponse[UploadDTO](t, client.call("POST", "/api/v1/uploads", jsonCommand(t, command), 200))
	client.call("POST", "/api/v1/preservation/backup", `{"consent":true}`, 409).Body.Close()
	uploadChunkForTest(t, client, command.ID, 0, data, hash, 200)
	client.call("POST", "/api/v1/uploads/"+command.ID+"/complete", "{}", 200).Body.Close()
	backup := decodeResponse[PreservationDTO](t, client.call("POST", "/api/v1/preservation/backup", `{"consent":true}`, 200))
	archive := client.call("GET", "/api/v1/preservation/backups/"+backup.ID, "", 200)
	destination := filepath.Join(t.TempDir(), "restored")
	manifest, err := preservation.RestoreBackup(context.Background(), archive.Body, destination, preservation.RestoreOptions{})
	archive.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if len(manifest.Members) != 2 {
		t.Fatal("snapshot/upload inventory incomplete", manifest.Members)
	}
	store, err := catalog.Open(context.Background(), destination)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	upload, err := store.Upload(context.Background(), command.ID)
	if err != nil {
		t.Fatal(err)
	}
	root, err := source.UploadRoot(destination, false)
	if err != nil {
		t.Fatal(err)
	}
	signature, err := root.Inspect(command.ID + ".jpg")
	if err != nil {
		t.Fatal(err)
	}
	if upload.Signature == nil || !source.Matches(signature, *upload.Signature) {
		t.Fatal("restored upload retained stale inode signature")
	}
	copied, err := os.ReadFile(filepath.Join(root.Path, command.ID+".jpg"))
	if err != nil || string(copied) != string(data) {
		t.Fatal("completed staged bytes not preserved", err)
	}
}
