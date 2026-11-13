package catalog

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestPortableBindingCanUseUnpublishedFinalRoot(t *testing.T) {
	ctx := context.Background()
	s, _ := testStore(t)
	photo, _, representation, root, file := testGraph(t, s)
	g, err := s.ExportPortable(ctx, portableOptions(photo.ID))
	if err != nil {
		t.Fatal(err)
	}
	binding := portableBinding(t)
	if _, err := os.Lstat(binding.Root.Path); !os.IsNotExist(err) {
		t.Fatalf("fixture final root already exists: %v", err)
	}
	dst, _ := testStore(t)
	if err := dst.ImportPortable(ctx, g, PortableImportOptions{
		MissingRootPath: filepath.Join(t.TempDir(), "missing"),
		Bindings:        map[ID]PortableFileBinding{file.ID: binding},
	}); err != nil {
		t.Fatal(err)
	}
	var restoredPath, pipeline, extraction string
	if err := dst.db.QueryRow("SELECT path FROM roots WHERE id=?", root.ID).Scan(&restoredPath); err != nil || restoredPath != binding.Root.Path {
		t.Fatalf("final root binding changed: %q %v", restoredPath, err)
	}
	if err := dst.db.QueryRow("SELECT pipeline,extraction FROM file_observations WHERE file_id=?", file.ID).Scan(&pipeline, &extraction); err != nil {
		t.Fatal(err)
	}
	if representation.Format != "jpeg" || representation.Width != 1024 || representation.Height != 768 {
		t.Fatal("unexpected synthetic source representation")
	}
	if pipeline != PortableObservationPipeline || extraction != `{"format":"jpeg","width":1024,"height":768,"metadata":{},"warnings":[]}` {
		t.Fatalf("synthetic observation changed: pipeline=%q extraction=%s", pipeline, extraction)
	}
	if _, err := os.Lstat(binding.Root.Path); !os.IsNotExist(err) {
		t.Fatalf("catalog import created or probed into final root: %v", err)
	}
}
