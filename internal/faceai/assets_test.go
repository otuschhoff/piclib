package faceai

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

func TestOptionalAssetsRequireConsentAndPrivateVerifiedFiles(t *testing.T) {
	dir := t.TempDir()
	if err := Install(context.Background(), dir, true, false); err == nil {
		t.Fatal("implicit download permitted")
	}
	data := []byte("owned synthetic model bytes")
	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])
	path := filepath.Join(dir, "model")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := verified(path, hash); err != nil {
		t.Fatal(err)
	}
	if err := verified(path, "bad"); err == nil {
		t.Fatal("corrupt component accepted")
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if err := verified(path, hash); err == nil {
		t.Fatal("nonprivate component accepted")
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if err := verified(link, hash); err == nil {
		t.Fatal("symlink accepted")
	}
	if err := Verify(dir, true); err == nil {
		t.Fatal("missing model/license accepted")
	}
}
func TestRuntimeExtractionPublishesAtomicallyAndRetriesAfterInterruption(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "runtime")
	data := []byte("owned runtime test payload")
	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])
	if err := publishRuntime(dir, path, bytes.NewReader(data[:3]), int64(len(data)), hash); err == nil {
		t.Fatal("truncated runtime accepted")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("partial runtime published", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatal("partial staging retained", entries, err)
	}
	if err := publishRuntime(dir, path, bytes.NewReader(data), int64(len(data)), hash); err != nil {
		t.Fatal(err)
	}
	if err := verified(path, hash); err != nil {
		t.Fatal(err)
	}
}
