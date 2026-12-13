//go:build integration

package native_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/runtimehost"
	"github.com/otuschhoff/piclib/internal/testutil"
)

func TestRuntimeOpensDurableCatalogAcrossRestart(t *testing.T) {
	ctx := context.Background()
	process := testutil.StartRuntime(t, "--server")
	client := testutil.PairRuntime(t, process.Access(t))
	client.Probe(t)
	const password = "public process-test password, not a production credential"
	body, _ := json.Marshal(runtimehost.PasswordSetup{Password: password})
	client.Request(t, "POST", "/api/v1/account/setup", string(body), 200).Body.Close()
	client.Request(t, "GET", "/api/v1/library", "", 401).Body.Close()
	if _, err := os.Stat(filepath.Join(process.Library, "catalog.sqlite")); err != nil {
		t.Fatalf("actual runtime did not initialize catalog: %v", err)
	}
	if store, err := catalog.Open(ctx, process.Library); err == nil {
		store.Close()
		t.Fatal("runtime catalog did not hold library writer lock")
	}
	process.Signal(t, os.Interrupt)
	process.Wait(t)
	store, err := catalog.Open(ctx, process.Library)
	if err != nil {
		t.Fatal(err)
	}
	info, err := store.Info(ctx)
	if err != nil {
		t.Fatal(err)
	}
	owner, err := store.Owner(ctx)
	if err != nil || !strings.HasPrefix(owner.Hash, "$argon2id$") {
		t.Fatalf("runtime owner hash not persisted: %v", err)
	}
	photo, err := store.CreatePhoto(ctx, "repository fixture, not a production HTTP mutation")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	restarted := testutil.StartRuntime(t, "--server", "--library="+process.Library)
	restarted.Library = process.Library
	next := testutil.PairRuntime(t, restarted.Access(t))
	next.Request(t, "POST", "/api/v1/session/login", `{"password":"incorrect fixture password"}`, 401).Body.Close()
	next.Request(t, "POST", "/api/v1/session/login", string(body), 200).Body.Close()
	response := next.Request(t, "GET", "/api/v1/session", "", 200)
	if err := json.NewDecoder(response.Body).Decode(&next.Session); err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	next.Probe(t)
	response = next.Request(t, "GET", "/api/v1/library/photos?limit=1", "", 200)
	var page runtimehost.PhotoPage
	if err := json.NewDecoder(response.Body).Decode(&page); err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if len(page.Photos) != 1 || page.Photos[0].ID != string(photo.ID) || page.Photos[0].Revision != "1" {
		t.Fatalf("actual API lost string-ID catalog record: %+v", page)
	}
	next.Request(t, "POST", "/api/v1/session/logout", `{}`, 200).Body.Close()
	next.Request(t, "GET", "/api/v1/library", "", 401).Body.Close()
	if strings.Contains(process.Output()+restarted.Output(), password) {
		t.Fatal("plaintext password leaked to runtime output")
	}
	restarted.Signal(t, os.Interrupt)
	restarted.Wait(t)
	store, err = catalog.Open(ctx, process.Library)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	after, err := store.Info(ctx)
	if err != nil || after != info {
		t.Fatalf("runtime restart changed catalog identity: %+v %v", after, err)
	}
	retained, err := store.Photo(ctx, photo.ID)
	if err != nil || retained.Description != photo.Description || retained.ID != photo.ID {
		t.Fatalf("runtime restart lost durable photo: %+v %v", retained, err)
	}
}
