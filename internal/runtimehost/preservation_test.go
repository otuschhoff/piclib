package runtimehost

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/preservation"
)

func TestPrivateBackupProtectedTransportAndOfflineRestore(t *testing.T) {
	h, store, client := productionHost(t)
	if _, err := store.CreatePhoto(context.Background(), "Owned synthetic backup fixture"); err != nil {
		t.Fatal(err)
	}
	request, err := http.NewRequest("POST", client.base+"/api/v1/preservation/backup", strings.NewReader(`{"consent":true}`))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := client.client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != 403 {
		t.Fatalf("backup without CSRF: %d", response.StatusCode)
	}
	response.Body.Close()
	client.call("POST", "/api/v1/preservation/backup", `{"consent":false,"biometrics":false}`, 400).Body.Close()
	created := decodeResponse[PreservationDTO](t, client.call("POST", "/api/v1/preservation/backup", `{"consent":true,"biometrics":false}`, 200))
	if created.ID == "" || !strings.Contains(created.Manifest, "piclib-backup-v1") || len(created.Warnings) < 3 {
		t.Fatal("missing private-scope manifest", created)
	}
	download := client.call("GET", "/api/v1/preservation/backups/"+created.ID, "", 200)
	if download.Header.Get("Cache-Control") != "no-store" || !strings.Contains(download.Header.Get("Content-Disposition"), "attachment") {
		t.Fatal("private download headers")
	}
	destination := filepath.Join(t.TempDir(), "restored")
	if _, err := preservation.RestoreBackup(context.Background(), download.Body, destination, preservation.RestoreOptions{}); err != nil {
		t.Fatal(err)
	}
	download.Body.Close()
	if h.root == "" {
		t.Fatal("backup host root unavailable")
	}
	client.call("GET", "/api/v1/preservation/backups/not-an-id", "", 400).Body.Close()
	client.call("GET", "/api/v1/preservation/backups/"+created.ID+"?unknown=1", "", 404).Body.Close()
	bare, err := http.Get(client.base + "/api/v1/preservation/backups/" + created.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer bare.Body.Close()
	if bare.StatusCode != 401 {
		t.Fatal("anonymous private backup download", bare.StatusCode)
	}
	restored, err := catalog.Open(context.Background(), destination)
	if err != nil {
		t.Fatal(err)
	}
	if err := restored.Close(); err != nil {
		t.Fatal(err)
	}
	inventory := decodeResponse[PreservationArtifactsDTO](t, client.call("GET", "/api/v1/preservation/artifacts", "", 200))
	if len(inventory.Backups) != 1 || inventory.Backups[0] != created.ID {
		t.Fatal("private archive not discoverable", inventory)
	}
	client.call("POST", "/api/v1/preservation/delete", jsonCommand(t, PreservationDeleteCommand{Kind: "backup", ID: created.ID}), 400).Body.Close()
	client.call("POST", "/api/v1/preservation/delete", jsonCommand(t, PreservationDeleteCommand{Kind: "backup", ID: created.ID, Confirmed: true}), 200).Body.Close()
	client.call("GET", "/api/v1/preservation/backups/"+created.ID, "", 404).Body.Close()
	inventory = decodeResponse[PreservationArtifactsDTO](t, client.call("GET", "/api/v1/preservation/artifacts", "", 200))
	if len(inventory.Backups) != 0 {
		t.Fatal("deleted archive remains inventoried", inventory)
	}
}
