package source

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

func stagingHash(data string) string {
	hash := sha256.Sum256([]byte(data))
	return hex.EncodeToString(hash[:])
}
func TestOwnedStagingResumesWithoutUncommittedTails(t *testing.T) {
	ctx := context.Background()
	root, err := UploadRoot(t.TempDir(), true)
	if err != nil {
		t.Fatal(err)
	}
	sig, err := root.StageChunk(ctx, "owned.jpg", nil, 0, 0, stagingHash(""), bytes.NewReader(nil))
	if err != nil {
		t.Fatal(err)
	}
	sig, err = root.StageChunk(ctx, "owned.jpg", &sig, 0, 3, stagingHash("abc"), bytes.NewBufferString("abc"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := root.StageChunk(ctx, "owned.jpg", &sig, 3, 3, stagingHash("wrong"), bytes.NewBufferString("def")); err == nil {
		t.Fatal("bad chunk accepted")
	}
	if current, err := root.Inspect("owned.jpg"); err != nil || current.Size != 3 {
		t.Fatal("bad chunk tail retained", err)
	}
	file, err := os.OpenFile(filepath.Join(root.Path, "owned.jpg"), os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write([]byte("uncommitted crash tail")); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	sig, err = root.StageChunk(ctx, "owned.jpg", &sig, 3, 3, stagingHash("def"), bytes.NewBufferString("def"))
	if err != nil {
		t.Fatal("resume", err)
	}
	if result, err := (&Verifier{}).Verify(ctx, root, "owned.jpg", sig, nil); err != nil || result.SHA256 != stagingHash("abcdef") {
		t.Fatal("resumed upload differs", err)
	}
	if err := root.RemoveStaged("owned.jpg", sig); err != nil {
		t.Fatal(err)
	}
	if err := root.RemoveStaged("owned.jpg", sig); err != nil {
		t.Fatal("repeated staging cleanup", err)
	}
}
func TestPrivateStagingRejectsSymlinkAndForeignInode(t *testing.T) {
	base := t.TempDir()
	outside := t.TempDir()
	if err := os.Mkdir(filepath.Join(base, "staging"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(base, "staging", "uploads")); err != nil {
		t.Fatal(err)
	}
	if _, err := UploadRoot(base, true); err == nil {
		t.Fatal("symlinked private staging accepted")
	}
	root, err := UploadRoot(t.TempDir(), true)
	if err != nil {
		t.Fatal(err)
	}
	sig, err := root.StageChunk(context.Background(), "owned.jpg", nil, 0, 0, stagingHash(""), bytes.NewReader(nil))
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(root.Path, "owned.jpg")
	if err := os.Rename(name, name+".previous"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte("foreign bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := root.StageChunk(context.Background(), "owned.jpg", &sig, 0, 3, stagingHash("abc"), bytes.NewBufferString("abc")); err == nil {
		t.Fatal("foreign upload inode overwritten")
	}
	if err := root.RemoveStaged("owned.jpg", sig); err == nil {
		t.Fatal("foreign upload inode deleted")
	}
	if data, err := os.ReadFile(name); err != nil || string(data) != "foreign bytes" {
		t.Fatal("foreign content changed", err)
	}
}
