package source

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

type statInfo struct {
	os.FileInfo
	stat syscall.Stat_t
}

func (info statInfo) Sys() any { return &info.stat }

func TestDatalessSourcesAreNotHydrated(t *testing.T) {
	root, _, _ := fixture(t)
	info, err := os.Stat(filepath.Join(root.Path, "one.jpg"))
	if err != nil {
		t.Fatal(err)
	}
	stat := *info.Sys().(*syscall.Stat_t)
	stat.Flags |= unix.SF_DATALESS
	_, err = signature(statInfo{info, stat})
	if failure := Classify(err); err == nil || failure.Code != "source_offline" || !failure.Retryable {
		t.Fatalf("offline metadata: %v", err)
	}
}

func fixture(t *testing.T) (Root, string, string) {
	t.Helper()
	base := t.TempDir()
	library := filepath.Join(base, "state")
	path := filepath.Join(base, "photos")
	if err := os.Mkdir(library, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	data := strings.Repeat("read-only fixture ", 10000)
	if err := os.WriteFile(filepath.Join(path, "one.jpg"), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	root, err := Authorize(path, library)
	if err != nil {
		t.Fatal(err)
	}
	return root, data, library
}
func TestExactSourceSizeBudgetWithoutReadingSparseData(t *testing.T) {
	root, _, _ := fixture(t)
	path := filepath.Join(root.Path, "one.jpg")
	if err := os.Truncate(path, MaxBytes); err != nil {
		t.Fatal(err)
	}
	if sig, err := root.Inspect("one.jpg"); err != nil || sig.Size != MaxBytes {
		t.Fatalf("budget boundary: %+v %v", sig, err)
	}
	if err := os.Truncate(path, MaxBytes+1); err != nil {
		t.Fatal(err)
	}
	if _, err := root.Inspect("one.jpg"); err == nil || Classify(err).Code != "file_too_large" {
		t.Fatalf("oversized source accepted: %v", err)
	}
}

func TestVolumePolicyIsProbedAndPinned(t *testing.T) {
	root, _, library := fixture(t)
	_, upperErr := os.Stat(filepath.Join(root.Path, "ONE.JPG"))
	if root.CaseSensitive == (upperErr == nil) {
		t.Fatalf("case policy disagrees with observed lookup: %+v %v", root, upperErr)
	}
	changed := root
	changed.CaseSensitive = !root.CaseSensitive
	if err := changed.Available(); err == nil || Classify(err).Code != "root_policy_changed" {
		t.Fatalf("policy mismatch accepted: %v", err)
	}
	if _, err := Authorize("relative/photos", library); err == nil {
		t.Fatal("relative root accepted")
	}
}

func TestReadOnlyVerificationAndUnsafePaths(t *testing.T) {
	root, data, library := fixture(t)
	if err := os.Mkdir(filepath.Join(root.Path, "nested"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root.Path, "nested", "two.jpg"), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := root.Inspect("nested/two.jpg"); err != nil {
		t.Fatalf("valid nested source rejected: %v", err)
	}
	sig, err := root.Inspect("one.jpg")
	if err != nil {
		t.Fatal(err)
	}
	result, err := new(Verifier).Verify(context.Background(), root, "one.jpg", sig, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := sha256.Sum256([]byte(data))
	if result.SHA256 != hex.EncodeToString(want[:]) || result.Bytes != int64(len(data)) {
		t.Fatalf("digest: %+v", result)
	}
	after, err := root.Inspect("one.jpg")
	if err != nil || after != sig {
		t.Fatalf("source changed: %v", err)
	}
	for _, name := range []string{"", "..", "../escape", "/absolute", "a//b", "a/./b", "a\\b", "x\x00", "Library.photoslibrary/original"} {
		if _, err := root.Inspect(name); err == nil {
			t.Fatalf("unsafe path accepted: %q", name)
		}
	}
	if _, err := Authorize(filepath.Dir(library), library); err == nil {
		t.Fatal("state ancestor authorized")
	}
	if _, err := Authorize(strings.ToUpper(library), library); err == nil {
		t.Fatal("state case alias authorized")
	}
	if err := os.Symlink(library, filepath.Join(root.Path, "escape")); err != nil {
		t.Fatal(err)
	}
	if _, err := root.Inspect("escape/catalog.sqlite"); err == nil {
		t.Fatal("directory symlink followed")
	}
	if err := os.Symlink(filepath.Join(root.Path, "one.jpg"), filepath.Join(root.Path, "link")); err != nil {
		t.Fatal(err)
	}
	if _, err := root.Inspect("link"); err == nil {
		t.Fatal("file symlink followed")
	}
	if err := os.Link(filepath.Join(root.Path, "one.jpg"), filepath.Join(root.Path, "hard")); err != nil {
		t.Fatal(err)
	}
	if _, err := root.Inspect("hard"); err == nil {
		t.Fatal("hardlink followed")
	}
	if err := unix.Mkfifo(filepath.Join(root.Path, "fifo"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := root.Inspect("fifo"); err == nil {
		t.Fatal("special file accepted")
	}
}
func TestMutationCancellationAndRootReplacement(t *testing.T) {
	root, _, _ := fixture(t)
	sig, err := root.Inspect("one.jpg")
	if err != nil {
		t.Fatal(err)
	}
	_, err = new(Verifier).Verify(context.Background(), root, "one.jpg", sig, func(int64) error { return os.WriteFile(filepath.Join(root.Path, "one.jpg"), []byte("replaced"), 0600) })
	if err == nil {
		t.Fatal("mid-read replacement accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := new(Verifier).Verify(ctx, root, "one.jpg", sig, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	moved := root.Path + "-offline"
	if err := os.Rename(root.Path, moved); err != nil {
		t.Fatal(err)
	}
	if failure := Classify(root.Available()); failure.Code != "root_unavailable" || !failure.Retryable {
		t.Fatalf("offline: %+v", failure)
	}
	if err := os.Mkdir(root.Path, 0700); err != nil {
		t.Fatal(err)
	}
	if failure := Classify(root.Available()); failure.Code != "root_changed" || failure.Retryable {
		t.Fatalf("replacement: %+v", failure)
	}
}
func TestPerFileLockCancellation(t *testing.T) {
	v := new(Verifier)
	id := Identity{1, 2}
	release, err := v.acquire(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := v.acquire(ctx, id); !errors.Is(err, context.Canceled) {
		t.Fatalf("lock ignored cancellation: %v", err)
	}
	release()
	if len(v.locks) != 0 {
		t.Fatal("lock registry leaked")
	}
}
