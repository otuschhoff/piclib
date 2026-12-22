package source

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestReadOnlyDestinationConstraintsAndSidecarAssociations(t *testing.T) {
	root, _, _ := fixture(t)
	ctx := context.Background()
	before, err := os.ReadDir(root.Path)
	if err != nil {
		t.Fatal(err)
	}
	state, err := root.InspectDestination(ctx, []string{"New/2024/photo.jpg", "New/2024/photo.jpg.xmp"})
	if err != nil || len(state.Collisions) > 0 || len(state.Issues) > 0 || state.AvailableBytes <= 0 || len(state.Directories) != 1 {
		t.Fatalf("%+v %v", state, err)
	}
	after, err := os.ReadDir(root.Path)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("destination inspection changed inventory %v", err)
	}
	if err := os.WriteFile(filepath.Join(root.Path, "ÉCOLE.JPG"), []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	state, err = root.InspectDestination(ctx, []string{"e\u0301cole.jpg"})
	if err != nil || len(state.Collisions) != 1 {
		t.Fatalf("case/NFC collision %+v %v", state, err)
	}
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root.Path, "link")); err != nil {
		t.Fatal(err)
	}
	state, err = root.InspectDestination(ctx, []string{"link/unsafe.jpg"})
	if err != nil || len(state.Issues) != 1 {
		t.Fatalf("symlink escaped %+v %v", state, err)
	}
	for _, paths := range [][]string{{"../escape"}, {"package.photoslibrary/a"}, {"same", "same"}, {"folder", "folder/file"}} {
		if _, err := root.InspectDestination(ctx, paths); err == nil {
			t.Fatalf("unsafe destination paths accepted %v", paths)
		}
	}
	if err := os.WriteFile(filepath.Join(root.Path, "one.jpg.XmP"), []byte("<xmp/>"), 0600); err != nil {
		t.Fatal(err)
	}
	sidecar, issues, err := root.PlanSidecars(ctx, "one.jpg")
	if err != nil || len(issues) > 0 || sidecar == nil || sidecar.Path != "one.jpg.XmP" || sidecar.Signature.Size != 6 {
		t.Fatalf("%+v %v %v", sidecar, issues, err)
	}
	if err := os.WriteFile(filepath.Join(root.Path, "one.xmp"), []byte("ambiguous"), 0600); err != nil {
		t.Fatal(err)
	}
	_, issues, err = root.PlanSidecars(ctx, "one.jpg")
	if err != nil || len(issues) != 1 {
		t.Fatalf("stem sidecar ambiguity lost %v %v", issues, err)
	}
	if err := os.Remove(filepath.Join(root.Path, "one.jpg.XmP")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root.Path, "one.xmp"), filepath.Join(root.Path, "one.jpg.xmp")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := root.PlanSidecars(ctx, "one.jpg"); err == nil {
		t.Fatal("symlink sidecar accepted")
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := root.InspectDestination(canceled, []string{"a.jpg"}); err == nil {
		t.Fatal("cancellation ignored")
	}
	bulk := make([]string, 1500)
	for i := range bulk {
		bulk[i] = fmt.Sprintf("2024/2024-%02d/photo-%04d.jpg", (i%12)+1, i)
	}
	if _, err := root.InspectDestination(ctx, bulk); err != nil {
		t.Fatalf("large destination preview over 1000 paths failed: %v", err)
	}
}
