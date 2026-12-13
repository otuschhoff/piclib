package scanning

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/source"
)

func TestVerifiedLegacyDeviceChangeRequiresEveryOtherFieldAndHash(t *testing.T) {
	stamp := source.Signature{Identity: source.Identity{Device: 2, Inode: 3}, VolumeUUID: "current-volume", Birth: 4, Size: 5, Modified: 6, Changed: 7, Mode: 0600}
	entry := catalog.Discovery{Signature: stamp, SHA256: strings.Repeat("a", 64)}
	old := catalog.ObservedFile{Signature: stamp, SHA256: entry.SHA256}
	old.Signature.VolumeUUID = ""
	old.Signature.Identity.Device = 1
	if !verifiedLegacyDeviceChange(old, entry) {
		t.Fatal("exact verified legacy device-only change rejected")
	}
	for _, field := range []string{"inode", "birth", "zero-birth", "size", "modified", "changed", "mode", "hash", "known-volume", "same-device", "unknown-current-volume"} {
		t.Run(field, func(t *testing.T) {
			prior, current := old, entry
			switch field {
			case "inode":
				prior.Signature.Identity.Inode++
			case "birth":
				prior.Signature.Birth++
			case "zero-birth":
				prior.Signature.Birth = 0
			case "size":
				prior.Signature.Size++
			case "modified":
				prior.Signature.Modified++
			case "changed":
				prior.Signature.Changed++
			case "mode":
				prior.Signature.Mode++
			case "hash":
				prior.SHA256 = strings.Repeat("b", 64)
			case "known-volume":
				prior.Signature.VolumeUUID = "other-volume"
			case "same-device":
				prior.Signature.Identity.Device = current.Signature.Identity.Device
			case "unknown-current-volume":
				current.Signature.VolumeUUID = ""
			}
			if verifiedLegacyDeviceChange(prior, current) {
				t.Fatal("non-device mismatch was accepted", field)
			}
		})
	}
}

func TestVerifiedDeviceRepairPreservesAnnotationsAndRestoresThumbnails(t *testing.T) {
	for _, mode := range []string{"legacy", "stable-volume"} {
		t.Run(mode, func(t *testing.T) {
			s, store, _, root, path := setup(t)
			ctx := t.Context()
			name := filepath.Join(path, "one.jpg")
			photo(t, name)
			original, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			before, err := root.Source.Inspect("one.jpg")
			if err != nil {
				t.Fatal(err)
			}
			complete(t, s, root.ID, "device-repair-initial")
			file, err := store.ObservedPath(ctx, root.ID, "one.jpg")
			if err != nil {
				t.Fatal(err)
			}
			p, err := store.Photo(ctx, file.PhotoID)
			if err != nil {
				t.Fatal(err)
			}
			comment, err := store.CreateComment(ctx, p.ID, p.Revision, catalog.CommentInput{Format: "markdown", Source: "Keep **this** comment", Author: "owner"})
			if err != nil {
				t.Fatal(err)
			}
			seed := file.Signature
			seed.Identity.Device++
			if mode == "legacy" {
				seed.VolumeUUID = ""
			}
			encoded, err := json.Marshal(seed)
			if err != nil {
				t.Fatal(err)
			}
			db, err := sql.Open("sqlite", filepath.Join(filepath.Dir(path), "state", "catalog.sqlite")+"?_pragma=busy_timeout(5000)")
			if err != nil {
				t.Fatal(err)
			}
			_, err = db.ExecContext(ctx, "UPDATE file_observations SET device=?,signature=? WHERE file_id=?", seed.Identity.Device, string(encoded), file.ID)
			closeErr := db.Close()
			if err != nil || closeErr != nil {
				t.Fatal(err, closeErr)
			}
			normal := complete(t, s, root.ID, "device-repair-normal")
			if mode == "legacy" && (normal.Review != 1 || normal.Cataloged != 0) {
				t.Fatal("legacy device change was silently adopted", normal)
			}
			if mode == "stable-volume" && (normal.Review != 0 || normal.Unchanged != 1) {
				t.Fatal("known stable volume needed manual review", normal)
			}
			s.Render = func(context.Context, *os.File) ([]byte, string, error) {
				return []byte("controlled thumbnail bytes"), `{"method":"test"}`, nil
			}
			if mode == "legacy" {
				old, err := store.ObservedFile(ctx, file.ID)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := s.Thumbnail(ctx, old.ID, SourceRevision(old)); err == nil || source.Classify(err).Code != "source_changed" {
					t.Fatal("unrepaired legacy source was trusted", err)
				}
				extract := s.Extract
				var reads atomic.Int32
				s.Extract = func(ctx context.Context, file *os.File) (catalog.Extraction, error) {
					reads.Add(1)
					return extract(ctx, file)
				}
				job, err := s.StartDeviceRepair(ctx, root.ID, "approved-device-repair", root.Revision)
				if err != nil {
					t.Fatal(err)
				}
				run := waitScanJob(t, s, job.ID)
				if run.Review != 0 || run.Cataloged != 1 || !run.ForceHash || !run.RepairDeviceChanges || reads.Load() != 1 {
					t.Fatal("repair did not force verification and preserve identity", run, reads.Load())
				}
			}
			got, err := store.ObservedPath(ctx, root.ID, "one.jpg")
			if err != nil || got.ID != file.ID || got.PhotoID != file.PhotoID || got.Signature.VolumeUUID != root.Source.VolumeUUID {
				t.Fatal("stable identity or photo/file association changed", got, err)
			}
			comments, err := store.Comments(ctx, file.PhotoID)
			if err != nil || len(comments) != 1 || comments[0].ID != comment.ID || comments[0].Source != comment.Source {
				t.Fatal("repair lost comments", comments, err)
			}
			if thumbnail, err := s.Thumbnail(ctx, got.ID, SourceRevision(got)); err != nil || len(thumbnail.JPEG) == 0 {
				t.Fatal("verified source thumbnail remains unavailable", err)
			}
			after, err := root.Source.Inspect("one.jpg")
			if err != nil || after != before {
				t.Fatal("repair modified source metadata", after, err)
			}
			data, err := os.ReadFile(name)
			if err != nil || !bytes.Equal(data, original) {
				t.Fatal("repair modified original bytes", err)
			}
		})
	}
}
