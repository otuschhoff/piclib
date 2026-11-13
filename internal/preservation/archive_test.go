package preservation

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func testArchive(t *testing.T, manifest Manifest, headers []*tar.Header, payloads [][]byte) []byte {
	t.Helper()
	var data bytes.Buffer
	compressed := gzip.NewWriter(&data)
	archive := tar.NewWriter(compressed)
	body, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := archive.WriteHeader(&tar.Header{Name: "manifest.json", Typeflag: tar.TypeReg, Size: int64(len(body)), Mode: 0600}); err != nil {
		t.Fatal(err)
	}
	if _, err := archive.Write(body); err != nil {
		t.Fatal(err)
	}
	for i, header := range headers {
		if err := archive.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if _, err := archive.Write(payloads[i]); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(archive.Close(), compressed.Close()); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}
func TestArchiveRoundTripAndBounds(t *testing.T) {
	ctx := context.Background()
	stage := t.TempDir()
	data := []byte("private component\n")
	if err := os.WriteFile(filepath.Join(stage, "catalog.sqlite"), data, 0600); err != nil {
		t.Fatal(err)
	}
	member, err := hashMember(ctx, stage, "catalog.sqlite")
	if err != nil {
		t.Fatal(err)
	}
	manifest := Manifest{Format: "piclib-backup-v1", Members: []Member{member}}
	target := filepath.Join(t.TempDir(), "backup.tar.gz")
	if err := writeArchive(ctx, stage, target, manifest); err != nil {
		t.Fatal(err)
	}
	if err := writeArchive(ctx, stage, target, manifest); err == nil {
		t.Fatal("overwrote backup")
	}
	input, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	restored := t.TempDir()
	if _, err := unpackArchive(ctx, bytes.NewReader(input), restored); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(restored, "catalog.sqlite"))
	if err != nil || !bytes.Equal(got, data) {
		t.Fatal("changed component", err)
	}
	for _, bad := range [][]byte{input[:len(input)-1], append(append([]byte{}, input...), input...), append(append([]byte{}, input...), 1)} {
		if _, err := unpackArchive(ctx, bytes.NewReader(bad), t.TempDir()); err == nil {
			t.Fatal("accepted corrupt/extra compressed stream")
		}
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := unpackArchive(cancelled, bytes.NewReader(input), t.TempDir()); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
	hash := sha256.Sum256(data)
	digest := hex.EncodeToString(hash[:])
	for _, name := range []string{"../escape", "/absolute", "a/../b", "a\\b", ".", "manifest.json"} {
		bad := Manifest{Members: []Member{{Name: name, Bytes: int64(len(data)), SHA256: digest}}}
		encoded := testArchive(t, bad, nil, nil)
		if _, err := unpackArchive(ctx, bytes.NewReader(encoded), t.TempDir()); err == nil {
			t.Fatalf("accepted unsafe name %q", name)
		}
	}
	for _, kind := range []byte{tar.TypeSymlink, tar.TypeLink, tar.TypeDir} {
		header := &tar.Header{Name: member.Name, Typeflag: kind, Linkname: "/escape", Mode: 0600}
		encoded := testArchive(t, manifest, []*tar.Header{header}, [][]byte{nil})
		if _, err := unpackArchive(ctx, bytes.NewReader(encoded), t.TempDir()); err == nil {
			t.Fatal("accepted special member")
		}
	}
	oversized := Manifest{Members: []Member{{Name: "one", Bytes: math.MaxInt64, SHA256: digest}, {Name: "two", Bytes: math.MaxInt64, SHA256: digest}}}
	if _, err := unpackArchive(ctx, bytes.NewReader(testArchive(t, oversized, nil, nil)), t.TempDir()); err == nil {
		t.Fatal("accepted integer-overflow inventory")
	}
	if _, err := copyContext(ctx, io.Discard, bytes.NewReader(nil), -1); err == nil {
		t.Fatal("accepted negative length")
	}
}
