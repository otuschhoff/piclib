package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

// Internal work without an authority is trusted. Authenticated work retains its
// principal's scope even when it runs outside the HTTP request.
func privateAccess(ctx context.Context) bool {
	a, ok := ContextAuthority(ctx)
	return !ok || a.Principal.Allows(AdminLibrary)
}

func requireJobPrivacy(ctx context.Context, q principalQuery, id ID) error {
	if privateAccess(ctx) {
		return nil
	}
	var data string
	if err := q.QueryRowContext(ctx, "SELECT plan FROM operations WHERE job_id=?", id).Scan(&data); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	}
	var plan OperationPlan
	if err := json.Unmarshal([]byte(data), &plan); err != nil {
		return err
	}
	return requireOperationAccess(ctx, q, Operation{Plan: plan})
}

func (s *Store) CheckJobItem(ctx context.Context, job Job, item JobItem) error {
	return s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		if err := requireJobPrivacy(ctx, db, job.ID); err != nil {
			return err
		}
		return requirePathAccess(ctx, db, job.RootID, item.Path)
	})
}

func requirePhotoAccess(ctx context.Context, q principalQuery, ids ...ID) error {
	if privateAccess(ctx) {
		return nil
	}
	for _, id := range ids {
		var allowed bool
		if err := q.QueryRowContext(ctx, "SELECT (private=0 OR ?) FROM photos WHERE id=?", privateAccess(ctx), id).Scan(&allowed); err != nil {
			if err == sql.ErrNoRows {
				return ErrNotFound
			}
			return err
		}
		if !allowed {
			return ErrNotFound
		}
	}
	return nil
}

func inheritedPrivacy(ctx context.Context, q principalQuery, hash string) (private bool, err error) {
	err = q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM file_observations o JOIN file_instances f ON f.id=o.file_id JOIN representations r ON r.id=f.representation_id JOIN photo_versions v ON v.id=r.version_id JOIN photos p ON p.id=v.photo_id WHERE o.sha256=? AND p.private=1)`, hash).Scan(&private)
	return
}

func requirePathAccess(ctx context.Context, q principalQuery, root ID, relative string) error {
	if privateAccess(ctx) {
		return nil
	}
	var hidden bool
	if err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM file_instances f JOIN representations r ON r.id=f.representation_id JOIN photo_versions v ON v.id=r.version_id JOIN photos p ON p.id=v.photo_id WHERE f.root_id=? AND f.relative_path=? AND p.private=1 AND f.status!='retired')`, root, relative).Scan(&hidden); err != nil {
		return err
	}
	if hidden {
		return ErrNotFound
	}
	return nil
}

func requireFileAccess(ctx context.Context, q principalQuery, file ID) error {
	if privateAccess(ctx) {
		return nil
	}
	var photo ID
	if err := q.QueryRowContext(ctx, "SELECT v.photo_id FROM file_instances f JOIN representations r ON r.id=f.representation_id JOIN photo_versions v ON v.id=r.version_id WHERE f.id=?", file).Scan(&photo); err != nil {
		if err == sql.ErrNoRows {
			return ErrNotFound
		}
		return err
	}
	return requirePhotoAccess(ctx, q, photo)
}

func requireVersionAccess(ctx context.Context, q principalQuery, version ID) error {
	if privateAccess(ctx) {
		return nil
	}
	var photo ID
	if err := q.QueryRowContext(ctx, "SELECT photo_id FROM photo_versions WHERE id=?", version).Scan(&photo); err != nil {
		return err
	}
	return requirePhotoAccess(ctx, q, photo)
}

func requireRepresentationAccess(ctx context.Context, q principalQuery, representation ID) error {
	if privateAccess(ctx) {
		return nil
	}
	var version ID
	if err := q.QueryRowContext(ctx, "SELECT version_id FROM representations WHERE id=?", representation).Scan(&version); err != nil {
		return err
	}
	return requireVersionAccess(ctx, q, version)
}

func requireOperationAccess(ctx context.Context, q principalQuery, op Operation) error {
	if privateAccess(ctx) {
		return nil
	}
	if op.Plan.Cleanup != nil {
		if err := requireFileAccess(ctx, q, op.Plan.Cleanup.File.ID); err != nil {
			return err
		}
	}
	if op.Plan.Metadata != nil {
		if err := requirePhotoAccess(ctx, q, op.Plan.Metadata.Photo); err != nil {
			return err
		}
	}
	for _, f := range op.Plan.Files {
		if f.SourceRoot != nil {
			if err := requirePathAccess(ctx, q, *f.SourceRoot, f.Source); err != nil {
				return err
			}
		}
		if err := requirePathAccess(ctx, q, op.Plan.Destination.ID, f.Destination); err != nil {
			return err
		}
		for _, id := range []*ID{f.Photo, f.TargetPhoto, f.PublishedPhoto} {
			if id != nil {
				if err := requirePhotoAccess(ctx, q, *id); err != nil {
					return err
				}
			}
		}
		for _, id := range []*ID{f.SourceFile, f.File, f.ReuseFile} {
			if id != nil {
				if err := requireFileAccess(ctx, q, *id); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

type PhotoPrivacyRevision struct {
	ID       ID
	Revision int64
}

// SetPhotoPrivacy changes the full current association atomically, including
// counterparts omitted by callers opening a source directly rather than a tile.
func (s *Store) SetPhotoPrivacy(ctx context.Context, photos []PhotoPrivacyRevision, private bool) (revision int64, updated []Photo, err error) {
	if !privateAccess(ctx) {
		return 0, nil, ErrForbidden
	}
	if len(photos) < 1 || len(photos) > 200 {
		return 0, nil, fmt.Errorf("%w: privacy requires 1-200 photos", ErrInvariant)
	}
	ids := make(map[ID]bool, len(photos))
	for _, p := range photos {
		if _, err := p.ID.Int64(); err != nil || p.Revision < 1 || ids[p.ID] {
			return 0, nil, fmt.Errorf("%w: invalid or repeated photo revision", ErrInvariant)
		}
		ids[p.ID] = true
	}
	err = s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		projection, _ := browseNamedProjection("", "all_browsing", browseSourceColumns+browseViewColumns)
		rows, err := tx.QueryContext(ctx, projection+browseVariantProjection+`,
privacy_pair_links AS (
SELECT v.photo_id AS id,w.photo_id AS other_id
FROM raw_jpeg_pairs pair
JOIN file_instances f ON f.id=pair.raw_file_id JOIN representations r ON r.id=f.representation_id JOIN photo_versions v ON v.id=r.version_id
JOIN file_instances g ON g.id=pair.jpeg_file_id JOIN representations s ON s.id=g.representation_id JOIN photo_versions w ON w.id=s.version_id
JOIN photos p ON p.id=v.photo_id AND p.deleted=0 JOIN photos q ON q.id=w.photo_id AND q.deleted=0
WHERE pair.active=1)
SELECT id,other_id FROM variant_links
UNION SELECT id,other_id FROM privacy_pair_links
UNION SELECT other_id,id FROM privacy_pair_links`)
		if err != nil {
			return err
		}
		links := make(map[ID][]ID)
		for rows.Next() {
			var id, other ID
			if err := rows.Scan(&id, &other); err != nil {
				rows.Close()
				return err
			}
			links[id] = append(links[id], other)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		if err := rows.Close(); err != nil {
			return err
		}
		changes := append([]PhotoPrivacyRevision(nil), photos...)
		for i := 0; i < len(changes); i++ {
			for _, other := range links[changes[i].ID] {
				if ids[other] {
					continue
				}
				if len(changes) >= 200 {
					return fmt.Errorf("%w: associated privacy selection exceeds 200 photos", ErrInvariant)
				}
				current, err := readPhoto(ctx, tx, other)
				if err != nil {
					return err
				}
				ids[other] = true
				changes = append(changes, PhotoPrivacyRevision{other, current.Revision})
			}
		}
		for _, p := range changes {
			var previous bool
			if err := tx.QueryRowContext(ctx, "SELECT private FROM photos WHERE id=?", p.ID).Scan(&previous); err != nil {
				return err
			}
			if err := changed(tx.ExecContext(ctx, "UPDATE photos SET private=?,revision=revision+1 WHERE id=? AND revision=? AND deleted=0", private, p.ID, p.Revision)); err != nil {
				return err
			}
			if previous != private {
				if _, err := tx.ExecContext(ctx, "UPDATE library_info SET privacy_revision=privacy_revision+1 WHERE singleton=1"); err != nil {
					return err
				}
			}
			current, err := readPhoto(ctx, tx, p.ID)
			if err != nil {
				return err
			}
			updated = append(updated, current)
		}
		return tx.QueryRowContext(ctx, "SELECT revision FROM catalog_clock WHERE singleton=1").Scan(&revision)
	})
	return
}
