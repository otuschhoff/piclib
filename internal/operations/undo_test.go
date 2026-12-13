package operations

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/source"
)

func TestUndoPreservesBytesAtEveryPublicationBoundary(t *testing.T) {
	for _, mode := range []string{"copy", "move"} {
		stages := []string{"before_copy", "temporary", "verified", "published", "before_catalog", "cataloged", "completed"}
		if mode == "move" {
			stages = append(stages, "before_retire", "source_renamed", "retired")
		}
		for _, stage := range stages {
			t.Run(mode+"/"+stage, func(t *testing.T) {
				e, op, original := operationFixture(t, mode)
				ctx := context.Background()
				e.Fault = func(point string, _ int) error {
					if point == stage {
						return errors.New("stop")
					}
					return nil
				}
				_, runErr := e.run(ctx, source.Root{}, catalog.JobItem{JobID: *op.Job}, nil)
				if stage != "completed" && runErr == nil {
					t.Fatal("boundary not exercised")
				}
				e.Fault = nil
				current, err := e.Store.Operation(ctx, op.ID)
				if err != nil {
					t.Fatal(err)
				}
				current.Mode = "undo"
				if _, err := e.undo(ctx, current); err != nil {
					t.Fatal("undo", err)
				}
				if _, err := e.undo(ctx, current); err != nil {
					t.Fatal("repeated undo", err)
				}
				data, err := os.ReadFile(original)
				if err != nil || string(data) != "synthetic verified photo payload" {
					t.Fatal("original not restored", err)
				}
				if _, err := current.Plan.Destination.Source.Inspect(current.Plan.Files[0].Destination); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("publication remains", err)
				}
			})
		}
	}
}

func TestUndoResumesAndRejectsExternalEdits(t *testing.T) {
	for _, mode := range []string{"copy", "move"} {
		stages := []string{"undo_destination_saved", "undo_cataloged"}
		if mode == "move" {
			stages = append(stages, "undo_source_restored")
		}
		for _, stage := range stages {
			t.Run(mode+"/"+stage, func(t *testing.T) {
				e, op, _ := operationFixture(t, mode)
				ctx := context.Background()
				if _, err := e.run(ctx, source.Root{}, catalog.JobItem{JobID: *op.Job}, nil); err != nil {
					t.Fatal(err)
				}
				current, err := e.Store.Operation(ctx, op.ID)
				if err != nil {
					t.Fatal(err)
				}
				current.Mode = "undo"
				e.Fault = func(point string, _ int) error {
					if point == stage {
						return errors.New("stop")
					}
					return nil
				}
				if _, err := e.undo(ctx, current); err == nil {
					t.Fatal("boundary not exercised")
				}
				e.Fault = nil
				if _, err := e.undo(ctx, current); err != nil {
					t.Fatal("undo restart", err)
				}
			})
		}
	}
	t.Run("external destination edit", func(t *testing.T) {
		e, op, _ := operationFixture(t, "copy")
		ctx := context.Background()
		if _, err := e.run(ctx, source.Root{}, catalog.JobItem{JobID: *op.Job}, nil); err != nil {
			t.Fatal(err)
		}
		current, err := e.Store.Operation(ctx, op.ID)
		if err != nil {
			t.Fatal(err)
		}
		current.Mode = "undo"
		file := filepath.Join(current.Plan.Destination.Source.Path, current.Plan.Files[0].Destination)
		if err := os.WriteFile(file, []byte("external edit"), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := e.undo(ctx, current); err == nil {
			t.Fatal("edited file was moved")
		}
		if data, err := os.ReadFile(file); err != nil || string(data) != "external edit" {
			t.Fatal("external edit lost", err)
		}
	})
}
