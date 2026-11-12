package catalog

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestCatalogCrashChild(t *testing.T) {
	root := os.Getenv("PICLIB_CATALOG_CRASH_CHILD")
	if root == "" {
		return
	}
	store, err := Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec("PRAGMA wal_autocheckpoint=0"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreatePhoto(context.Background(), "committed before crash"); err != nil {
		t.Fatal(err)
	}
	info, err := store.Info(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	tx, err := store.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec("INSERT INTO photos(description) VALUES('uncommitted at crash')"); err != nil {
		t.Fatal(err)
	}
	if err := json.NewEncoder(os.Stdout).Encode(info); err != nil {
		t.Fatal(err)
	}
	<-time.After(time.Minute)
	t.Fatal("crash harness did not terminate child")
}

func TestCommittedWALAndPendingTransactionAfterProcessDeath(t *testing.T) {
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	root := filepath.Join(t.TempDir(), "crash-library")
	cmd := exec.CommandContext(ctx, binary, "-test.run=^TestCatalogCrashChild$")
	cmd.Env = append(os.Environ(), "PICLIB_CATALOG_CRASH_CHILD="+root)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	scanner := bufio.NewScanner(stdout)
	if !scanner.Scan() {
		t.Fatalf("child did not reach pending transaction: %v", scanner.Err())
	}
	var before Info
	if err := json.Unmarshal(scanner.Bytes(), &before); err != nil {
		t.Fatal(err)
	}
	stat, err := os.Stat(filepath.Join(root, "catalog.sqlite-wal"))
	if err != nil || stat.Size() <= 32 {
		t.Fatalf("crash must exercise real uncheckpointed WAL: %v %v", stat, err)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	var exit *exec.ExitError
	if err := cmd.Wait(); !errors.As(err, &exit) {
		t.Fatalf("expected terminated process: %v %s", err, stderr.String())
	}
	store, err := Open(context.Background(), root)
	if err != nil {
		t.Fatalf("reopen after abrupt process death: %v %s", err, stderr.String())
	}
	defer store.Close()
	after, err := store.Info(context.Background())
	if err != nil || after != before {
		t.Fatalf("crash changed catalog identity: %+v != %+v: %v", after, before, err)
	}
	photo, err := store.Photo(context.Background(), "1")
	if err != nil || photo.Description != "committed before crash" {
		t.Fatalf("committed WAL data was lost: %+v %v", photo, err)
	}
	if _, err := store.Photo(context.Background(), "2"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("uncommitted transaction survived crash: %v", err)
	}
	next, err := store.CreatePhoto(context.Background(), "after crash")
	if err != nil || next.ID != "2" {
		t.Fatalf("unpublished allocation not rolled back: %+v %v", next, err)
	}
}
