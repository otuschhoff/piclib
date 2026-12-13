//go:build statisticsbrowser

package statistics_test

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/runtimehost"
	"github.com/otuschhoff/piclib/internal/testutil"
)

func TestRealBackgroundThumbnailWarming(t *testing.T) {
	source := filepath.Join(t.TempDir(), "photos")
	if err := os.Mkdir(source, 0700); err != nil {
		t.Fatal(err)
	}
	var encoded bytes.Buffer
	if err := jpeg.Encode(&encoded, image.NewRGBA(image.Rect(0, 0, 64, 48)), nil); err != nil {
		t.Fatal(err)
	}
	modified := make(map[string]time.Time)
	for i := range 4 {
		path := filepath.Join(source, fmt.Sprintf("idle-%d.jpg", i))
		if err := os.WriteFile(path, encoded.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		modified[path] = info.ModTime()
	}
	server := testutil.StartRuntime(t, "--server", "--authorize-root="+source)
	client := testutil.PairRuntime(t, server.Access(t))
	databaseURL := url.URL{Scheme: "file", Path: filepath.Join(server.Library, "catalog.sqlite"), RawQuery: "mode=ro"}
	db, err := sql.Open("sqlite", databaseURL.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	response := client.Request(t, "GET", "/api/v1/roots", "", 200)
	var roots runtimehost.RootList
	if err := json.NewDecoder(response.Body).Decode(&roots); err != nil {
		t.Fatal(err)
	}
	if err := response.Body.Close(); err != nil {
		t.Fatal(err)
	}
	if len(roots.Roots) != 1 {
		t.Fatal("fixture source was not authorized", roots)
	}
	command, err := json.Marshal(runtimehost.ScanCommand{RootID: roots.Roots[0].ID, RequestKey: "idle-warming"})
	if err != nil {
		t.Fatal(err)
	}
	response = client.Request(t, "POST", "/api/v1/scans/start", string(command), 200)
	if _, err := io.Copy(io.Discard, response.Body); err != nil {
		t.Fatal(err)
	}
	if err := response.Body.Close(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(20 * time.Second)
	var payloads []string
	for {
		// Normal progress polling must not keep an otherwise idle app busy.
		for _, path := range []string{"/api/v1/roots", "/api/v1/jobs", "/api/v1/scans", "/api/v1/state"} {
			response = client.Request(t, "GET", path, "", 200)
			if _, err := io.Copy(io.Discard, response.Body); err != nil {
				t.Fatal(err)
			}
			if err := response.Body.Close(); err != nil {
				t.Fatal(err)
			}
		}
		payloads, err = filepath.Glob(filepath.Join(server.Library, "cache", "thumbnails", "*", "*.jpg"))
		if err != nil {
			t.Fatal(err)
		}
		var owned int
		if err := db.QueryRowContext(t.Context(), "SELECT count(*) FROM thumbnail_cache_files WHERE kind='thumbnail'").Scan(&owned); err != nil {
			t.Fatal(err)
		}
		if len(payloads) == 4 && owned == 4 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("idle app cached %d/4 thumbnails without media requests\n%s", len(payloads), server.Output())
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	// Graceful shutdown joins the warmer and persists its file ownership.
	server.Signal(t, os.Interrupt)
	server.Wait(t)
	store, err := catalog.Open(t.Context(), server.Library)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	}()
	missing, _, err := store.ThumbnailCandidates(t.Context(), "")
	if err != nil || len(missing) != 0 {
		t.Fatal("background cache ownership did not survive restart", missing, err)
	}
	for _, path := range payloads {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		config, err := jpeg.DecodeConfig(bytes.NewReader(data))
		if err != nil || config.Width != 64 || config.Height != 48 {
			t.Fatal("invalid background thumbnail", config, err)
		}
	}
	for path, before := range modified {
		data, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(data, encoded.Bytes()) {
			t.Fatal("warming changed original bytes", path, err)
		}
		info, err := os.Stat(path)
		if err != nil || !info.ModTime().Equal(before) {
			t.Fatal("warming changed original timestamp", path, err)
		}
	}
}
