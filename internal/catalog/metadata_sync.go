package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/otuschhoff/piclib/internal/source"
)

type MetadataBaseline struct {
	SHA256 string
	Fields json.RawMessage
}
type MetadataSyncGuard struct {
	Photo         ID
	PhotoRevision int64
	JPEG          bool
	Orientation   int `json:",omitempty"`
	Existing      *source.Signature
	ExistingHash  string
	NewHash       string
	NewBytes      int64
	Packet        string
	Fields        json.RawMessage
	Prior         *MetadataBaseline `json:",omitempty"`
}

func (g MetadataSyncGuard) ContainerWrite() bool { return g.JPEG || g.Orientation != 0 }

func validateMetadataOperation(op Operation) error {
	g := op.Plan.Metadata
	if g == nil || op.Mode != "copy" || len(op.Plan.Files) != 1 || op.Plan.Cleanup != nil || op.Plan.Migration != "" || !canonicalHash(g.NewHash) || g.NewBytes < 1 || g.NewBytes > source.MaxBytes || len(g.Packet) > 4<<20 || !json.Valid(g.Fields) || g.PhotoRevision < 1 {
		return ErrInvariant
	}
	f := op.Plan.Files[0]
	if f.SourceRoot == nil || *f.SourceRoot != op.Plan.Destination.ID || f.SourceRevision != op.Plan.Destination.Revision || f.SourceFile == nil || f.Upload != "" || g.ContainerWrite() && f.Source != f.Destination || !g.ContainerWrite() && f.Source == f.Destination {
		return ErrInvariant
	}
	if g.JPEG && !strings.EqualFold(f.Extraction.Format, "jpeg") && !strings.EqualFold(f.Extraction.Format, "jpg") {
		return fmt.Errorf("%w: only JPEG container metadata writes are supported", ErrInvariant)
	}
	if g.Orientation < 0 || g.Orientation > 8 || g.Orientation != 0 && !g.JPEG && !strings.EqualFold(f.Extraction.Format, "orf") {
		return ErrInvariant
	}
	if !g.ContainerWrite() && !strings.HasSuffix(strings.ToLower(f.Destination), ".xmp") {
		return ErrInvariant
	}
	if g.Existing != nil && !canonicalHash(g.ExistingHash) || g.Existing == nil && g.ExistingHash != "" || g.ContainerWrite() && g.Existing == nil {
		return ErrInvariant
	}
	return nil
}
func checkMetadataOperation(ctx context.Context, tx *sql.Tx, op Operation) error {
	if err := requireOperationAccess(ctx, tx, op); err != nil {
		return err
	}
	g, f := op.Plan.Metadata, op.Plan.Files[0]
	if err := checkClock(ctx, tx, op.Plan.CatalogRevision); err != nil {
		return err
	}
	var revision, photoRevision int64
	var hash, path string
	var root, photo ID
	if err := tx.QueryRowContext(ctx, `SELECT f.revision,p.revision,o.sha256,f.relative_path,f.root_id,p.id`+observedJoin+` JOIN photos p ON p.id=v.photo_id WHERE f.id=? AND f.status='present' AND p.deleted=0`, *f.SourceFile).Scan(&revision, &photoRevision, &hash, &path, &root, &photo); err != nil {
		return err
	}
	if revision != f.SourceFileRevision || photoRevision != g.PhotoRevision || hash != f.SHA256 || path != f.Source || root != op.Plan.Destination.ID || photo != g.Photo {
		return ErrConflict
	}
	return nil
}
func (s *Store) MetadataBaseline(ctx context.Context, file ID, target string) (out *MetadataBaseline, err error) {
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		if err := requireFileAccess(ctx, db, file); err != nil {
			return err
		}
		var baseline MetadataBaseline
		var fields string
		err := db.QueryRowContext(ctx, "SELECT sha256,fields_json FROM metadata_sync_baselines WHERE file_id=? AND target=?", file, target).Scan(&baseline.SHA256, &fields)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		baseline.Fields = json.RawMessage(fields)
		out = &baseline
		return nil
	})
	return
}
func (s *Store) CommitMetadataSync(ctx context.Context, op Operation, sig source.Signature, undo bool) error {
	g, f := op.Plan.Metadata, op.Plan.Files[0]
	if g == nil || f.SourceFile == nil {
		return ErrInvariant
	}
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requireOperationAccess(ctx, tx, op); err != nil {
			return err
		}
		var state string
		if err := tx.QueryRowContext(ctx, "SELECT state FROM operation_entries WHERE operation_id=? AND ordinal=1", op.ID).Scan(&state); err != nil {
			return err
		}
		if !undo && state == "cataloged" || undo && state == "undone" {
			return nil
		}
		if err := writeAuthority(ctx, tx, op.Plan.Destination.ID, op.Plan.Destination.Revision); err != nil {
			return err
		}
		if undo {
			if err := checkClock(ctx, tx, op.Plan.CatalogRevision); err != nil {
				return err
			}
			if err := checkUndoAssociation(ctx, tx, f); err != nil {
				return err
			}
		} else {
			if state != "published" {
				return ErrConflict
			}
			if err := checkMetadataOperation(ctx, tx, op); err != nil {
				return err
			}
		}
		if g.ContainerWrite() {
			expected := f.SourceFileRevision
			hash := g.NewHash
			if undo {
				expected = f.PublishedFileRevision
				hash = f.SHA256
			}
			if err := changed(tx.ExecContext(ctx, "UPDATE file_instances SET revision=revision+1,size_bytes=?,modified_ns=? WHERE id=? AND revision=? AND status='present'", sig.Size, sig.Modified, *f.SourceFile, expected)); err != nil {
				return err
			}
			encoded, err := json.Marshal(sig)
			if err != nil {
				return err
			}
			device, inode, birth := identityParts(sig)
			if err := changed(tx.ExecContext(ctx, "UPDATE file_observations SET device=?,inode=?,birth=?,signature=?,sha256=? WHERE file_id=?", device, inode, birth, string(encoded), hash, *f.SourceFile)); err != nil {
				return err
			}
			if g.Orientation != 0 {
				extraction := f.Extraction
				if !undo {
					extraction, err = extractionOrientation(extraction, g.Orientation)
					if err != nil {
						return err
					}
				}
				data, err := json.Marshal(extraction)
				if err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, "UPDATE file_observations SET extraction=? WHERE file_id=?", string(data), *f.SourceFile); err != nil {
					return err
				}
			}
			if _, err := tx.ExecContext(ctx, "UPDATE ai_faces SET embedding=NULL WHERE analysis_id IN (SELECT id FROM ai_analyses WHERE file_id=?)", *f.SourceFile); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, "UPDATE photos SET revision=revision+1 WHERE id=?", g.Photo); err != nil {
			return err
		}
		baseline := &MetadataBaseline{SHA256: g.NewHash, Fields: g.Fields}
		if undo {
			baseline = g.Prior
		}
		if baseline == nil {
			if _, err := tx.ExecContext(ctx, "DELETE FROM metadata_sync_baselines WHERE file_id=? AND target=?", *f.SourceFile, f.Destination); err != nil {
				return err
			}
		} else {
			if _, err := tx.ExecContext(ctx, `INSERT INTO metadata_sync_baselines(file_id,target,sha256,fields_json) VALUES(?,?,?,?) ON CONFLICT(file_id,target) DO UPDATE SET sha256=excluded.sha256,fields_json=excluded.fields_json,updated_at=strftime('%Y-%m-%dT%H:%M:%fZ','now')`, *f.SourceFile, f.Destination, baseline.SHA256, string(baseline.Fields)); err != nil {
				return err
			}
		}
		if !undo {
			if g.ContainerWrite() {
				op.Plan.Files[0].File = f.SourceFile
				op.Plan.Files[0].PublishedPhoto = &g.Photo
				if err := tx.QueryRowContext(ctx, "SELECT revision FROM file_instances WHERE id=?", *f.SourceFile).Scan(&op.Plan.Files[0].PublishedFileRevision); err != nil {
					return err
				}
				if err := tx.QueryRowContext(ctx, "SELECT revision FROM photos WHERE id=?", g.Photo).Scan(&op.Plan.Files[0].PublishedPhotoRevision); err != nil {
					return err
				}
			}
		}
		if err := tx.QueryRowContext(ctx, "SELECT revision FROM catalog_clock WHERE singleton=1").Scan(&op.Plan.CatalogRevision); err != nil {
			return err
		}
		data, err := json.Marshal(op.Plan)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE operations SET plan=? WHERE id=?", string(data), op.ID); err != nil {
			return err
		}
		stage := "cataloged"
		if undo {
			stage = "undone"
		}
		return changed(tx.ExecContext(ctx, "UPDATE operation_entries SET state=? WHERE operation_id=? AND ordinal=1", stage, op.ID))
	})
}
