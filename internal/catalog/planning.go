package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/otuschhoff/piclib/internal/source"
)

var ErrPlanningInput = errors.New("invalid organization selection")

func (s *Store) CatalogRevision(ctx context.Context) (revision int64, err error) {
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		return db.QueryRowContext(ctx, "SELECT revision FROM catalog_clock WHERE singleton=1").Scan(&revision)
	})
	return
}

type PlanningFile struct {
	Photo, Version, Representation, ID, Root  ID
	VersionNumber                             int
	Private                                   bool
	Description, Path, Format, Status, SHA256 string
	Revision                                  int64
	Signature                                 source.Signature
	Date                                      DateValue
	DateIssue                                 string
}
type PlanningSnapshot struct {
	Revision int64
	Library  Info
	Files    []PlanningFile
}

func (s *Store) PlanningSnapshot(ctx context.Context, photos []ID) (snapshot PlanningSnapshot, err error) {
	if len(photos) == 0 || len(photos) > 10000 {
		return snapshot, fmt.Errorf("%w: select between 1 and 10000 photos", ErrPlanningInput)
	}
	seen := map[ID]bool{}
	for _, id := range photos {
		if _, err := id.Int64(); err != nil {
			return snapshot, err
		}
		if seen[id] {
			return snapshot, fmt.Errorf("duplicate planned photo")
		}
		seen[id] = true
	}
	photos = slices.Clone(photos)
	slices.SortFunc(photos, func(a, b ID) int {
		ai, _ := a.Int64()
		bi, _ := b.Int64()
		if ai < bi {
			return -1
		}
		if ai > bi {
			return 1
		}
		return 0
	})
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) (result error) {
		tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return err
		}
		defer func() { result = errors.Join(result, rollback(tx)) }()
		if err := tx.QueryRowContext(ctx, "SELECT revision FROM catalog_clock WHERE singleton=1").Scan(&snapshot.Revision); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, "SELECT uuid,timezone,revision FROM library_info WHERE singleton=1").Scan(&snapshot.Library.UUID, &snapshot.Library.Timezone, &snapshot.Library.Revision); err != nil {
			return err
		}
		for _, id := range photos {
			if err := requirePhotoAccess(ctx, tx, id); err != nil {
				return err
			}
			var description string
			if err := tx.QueryRowContext(ctx, "SELECT description FROM photos WHERE id=? AND deleted=0", id).Scan(&description); err != nil {
				return err
			}
			rows, err := tx.QueryContext(ctx, `SELECT v.id,v.number,r.id,r.format,f.id,f.root_id,f.relative_path,f.status,f.revision,coalesce(o.signature,'{}'),coalesce(o.sha256,'') FROM photo_versions v JOIN representations r ON r.version_id=v.id JOIN file_instances f ON f.representation_id=r.id LEFT JOIN file_observations o ON o.file_id=f.id WHERE v.photo_id=? AND f.status!='retired' ORDER BY f.id LIMIT 501`, id)
			if err != nil {
				return err
			}
			var files []PlanningFile
			for rows.Next() {
				file := PlanningFile{Photo: id, Description: description, Date: DateValue{DateInput: DateInput{Precision: "unknown"}}}
				var signature string
				if err := rows.Scan(&file.Version, &file.VersionNumber, &file.Representation, &file.Format, &file.ID, &file.Root, &file.Path, &file.Status, &file.Revision, &signature, &file.SHA256); err != nil {
					return errors.Join(err, rows.Close())
				}
				if err := json.Unmarshal([]byte(signature), &file.Signature); err != nil {
					return errors.Join(err, rows.Close())
				}
				files = append(files, file)
			}
			if err := errors.Join(rows.Err(), rows.Close()); err != nil {
				return err
			}
			if len(files) == 0 {
				if len(photos) == 1 {
					return fmt.Errorf("%w: photo %s has no non-retired file instances", ErrPlanningInput, id)
				}
				continue
			}
			if len(snapshot.Files)+len(files) > 20000 {
				return fmt.Errorf("%w: plan exceeds 20000 file instances; select fewer photos", ErrPlanningInput)
			}
			for _, file := range files {
				v, _ := file.Version.Int64()
				r, _ := file.Representation.Int64()
				values, err := readMetadataRows(ctx, tx, currentMetadataQuery, id, "capture_date", sql.NullInt64{Int64: v, Valid: true}, sql.NullInt64{Int64: r, Valid: true})
				if err != nil {
					return err
				}
				if len(values) > 128 {
					return fmt.Errorf("capture date exceeds 128 current provenance sources")
				}
				selection, err := chooseMetadata(values)
				if errors.Is(err, ErrMetadataConflict) {
					file.DateIssue = err.Error()
				} else if err != nil && !errors.Is(err, ErrNotFound) {
					return err
				} else if selection.Value != nil {
					input, err := decodeDate(selection.Value.Value)
					if err != nil {
						file.DateIssue = "Invalid stored capture date: " + err.Error()
						snapshot.Files = append(snapshot.Files, file)
						continue
					}
					resolved, dateErr := ResolveDate(input, snapshot.Library.Timezone)
					if dateErr != nil {
						file.DateIssue = dateErr.Error()
					} else {
						resolved.SourceKind = selection.Value.SourceKind
						resolved.SourceRef = selection.Value.SourceRef
						resolved.SourceRevision = selection.Value.SourceRevision
						resolved.PolicyRevision = snapshot.Library.Revision
						file.Date = resolved
					}
				}
				snapshot.Files = append(snapshot.Files, file)
			}
		}
		if len(snapshot.Files) == 0 {
			return fmt.Errorf("%w: selected photos have no non-retired file instances", ErrPlanningInput)
		}
		return tx.Commit()
	})
	return
}
