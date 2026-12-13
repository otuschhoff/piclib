package drivesync

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/otuschhoff/piclib/internal/driveprovider"
)

func TestOrdinarySizedORFDownloadPreservesThirtyTwoMiB(t *testing.T) {
	f := fixture(t, false)
	data := bytes.Repeat([]byte{0x4f}, 32<<20)
	copy(data, []byte("fixture:ordinary-size-raw"))
	copy(data[len(data)-4:], []byte(":orf"))
	f.provider.files["large-raw"] = driveprovider.File{ID: "large-raw", Name: "large.orf", Size: int64(len(data)), OwnedByMe: true, Parents: []string{"folder"}, ETag: `"raw32"`}
	f.provider.data["large-raw"] = data
	p, err := f.service.Preview(f.ctx, f.selection.ID)
	if err != nil {
		t.Fatal(err)
	}
	if p.Bytes != 32<<20 {
		t.Fatalf("payload size=%d", p.Bytes)
	}
	p = f.approve(t, p, "keep-remote")
	if err := f.service.Run(f.ctx, p.ID, nil); err != nil {
		t.Fatal(err)
	}
	finishNativeImports(t, f, p.ID)
	if err := f.service.Run(f.ctx, p.ID, nil); err != nil {
		t.Fatal(err)
	}
	files, err := f.store.DriveFiles(f.ctx, f.root.ID, "Photos")
	if err != nil || len(files) != 1 {
		t.Fatalf("native raw import: %v %d", err, len(files))
	}
	raw, err := os.ReadFile(filepath.Join(f.root.Source.Path, files[0].Path))
	if err != nil {
		t.Fatal(err)
	}
	if files[0].Format != "orf" || len(raw) != len(data) || hash(raw) != hash(data) {
		t.Fatal("ordinary ORF bytes changed")
	}
}
