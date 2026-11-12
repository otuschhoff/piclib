package apple

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStagingCleanupAfterInvalidCatalog(t *testing.T) {
	source := t.TempDir()
	writeFixture(t, source, "catalog.sqlite", append([]byte("SQLite format 3\x00"), make([]byte, 4096)...))
	staging := t.TempDir()
	t.Setenv("TMPDIR", staging)
	before := sourceInventory(t, source)
	report, err := Inspect(context.Background(), source, true)
	if err == nil || report.SourceUnchanged || report.FormatVersion != 0 {
		t.Fatal("corrupt catalog produced partial success", report, err)
	}
	files, err := os.ReadDir(staging)
	if err != nil || len(files) != 0 {
		t.Fatal("failed inspection leaked private stage", files, err)
	}
	if err := compare(before, sourceInventory(t, source)); err != nil {
		t.Fatal(err)
	}
}

func TestReadOnlySourceDirectories(t *testing.T) {
	source := t.TempDir()
	main := fixtureCatalog(t, source, "catalog.sqlite")
	if err := os.Chmod(main, 0o400); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(source, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(source, 0o700); err != nil {
			t.Error(err)
		}
	})
	before := sourceInventory(t, source)
	report, err := Inspect(context.Background(), filepath.Clean(source), true)
	if err != nil || !report.SourceUnchanged {
		t.Fatal("inspector required a writable source", err)
	}
	if err := compare(before, sourceInventory(t, source)); err != nil {
		t.Fatal(err)
	}
}

func TestReportCannotWriteIntoSource(t *testing.T) {
	source := t.TempDir()
	path := writeFixture(t, source, "report.json", []byte("existing source file"))
	output, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer output.Close()
	before := sourceInventory(t, source)
	if err := WriteReport(context.Background(), source, true, output); err == nil || !strings.Contains(err.Error(), "aliases a source file") {
		t.Fatal("report wrote into source or failed for another reason", err)
	}
	if err := compare(before, sourceInventory(t, source)); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "outside-hardlink.json")
	if err := os.Link(path, alias); err != nil {
		t.Fatal(err)
	}
	linked, err := os.OpenFile(alias, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer linked.Close()
	if err := WriteReport(context.Background(), source, true, linked); err == nil || !strings.Contains(err.Error(), "aliases a source file") {
		t.Fatal("hardlinked output evaded source protection", err)
	}
	if err := compare(before, sourceInventory(t, source)); err != nil {
		t.Fatal(err)
	}
}

func TestReportOutsideSource(t *testing.T) {
	source := t.TempDir()
	writeFixture(t, source, "Masters/fixture.jpg", []byte("synthetic original"))
	destination := filepath.Join(t.TempDir(), "report.json")
	output, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	reportErr := WriteReport(context.Background(), source, true, output)
	if closeErr := output.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if !errors.Is(reportErr, ErrUnsupported) {
		t.Fatal("report failed instead of explicitly reporting unsupported compatibility", reportErr)
	}
	data, err := os.ReadFile(destination)
	if err != nil {
		t.Fatal(err)
	}
	var report Report
	if err := json.Unmarshal(data, &report); err != nil {
		t.Fatal(err)
	}
	if report.Status != "incomplete-package" || !report.SourceUnchanged {
		t.Fatal("incorrect report", report)
	}
}
