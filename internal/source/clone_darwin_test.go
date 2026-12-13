//go:build darwin

package source

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestAPFSCloneDeduplicateAndMutationGuard(t *testing.T) {
	ctx := context.Background()
	root, _, _ := fixture(t)
	dir := root.Path
	payload := bytes.Repeat([]byte("piclib-apfs-clone-dedupe-block!!"), 32*1024) // 1 MiB
	sum := sha256.Sum256(payload)
	hash := hex.EncodeToString(sum[:])

	if err := os.WriteFile(filepath.Join(dir, "keeper.jpg"), payload, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "dup.jpg"), payload, 0o600); err != nil {
		t.Fatal(err)
	}
	kSig, err := root.Inspect("keeper.jpg")
	if err != nil {
		t.Fatal(err)
	}
	tSig, err := root.Inspect("dup.jpg")
	if err != nil {
		t.Fatal(err)
	}

	newSig, err := root.CloneDeduplicate(ctx, root, "keeper.jpg", kSig, "dup.jpg", tSig, hash, "test-clone", func() error { return nil })
	if errors.Is(err, ErrCloneUnsupported) {
		t.Skip("temp directory is not on APFS")
	}
	if err != nil {
		t.Fatal(err)
	}
	if newSig.Size != tSig.Size || newSig.Identity.Inode == tSig.Identity.Inode || newSig.Identity.Inode == kSig.Identity.Inode {
		t.Fatalf("expected distinct APFS clone inode with same size: old=%+v keeper=%+v new=%+v", tSig, kSig, newSig)
	}
	gotKeeper, err := os.ReadFile(filepath.Join(dir, "keeper.jpg"))
	if err != nil || !bytes.Equal(gotKeeper, payload) {
		t.Fatalf("keeper bytes altered: %v", err)
	}
	gotDup, err := os.ReadFile(filepath.Join(dir, "dup.jpg"))
	if err != nil || !bytes.Equal(gotDup, payload) {
		t.Fatalf("cloned dup bytes altered: %v", err)
	}

	// Mutating target after inspection must abort clone deduplication.
	altered := append([]byte(nil), payload...)
	altered[0] ^= 0xff
	if err := os.WriteFile(filepath.Join(dir, "dup.jpg"), altered, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := root.CloneDeduplicate(ctx, root, "keeper.jpg", kSig, "dup.jpg", newSig, hash, "test-mut", func() error { return nil }); err == nil {
		t.Fatal("expected clone deduplication to reject modified target")
	}
}
