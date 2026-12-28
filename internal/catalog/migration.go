package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/importers/migration"
	"github.com/otuschhoff/piclib/internal/source"
)

type MigrationRun struct {
	ID, RequestHash, State, Created string
	Manifest                        migration.Manifest
	Plan                            OperationPlan
	Revision, Expires               int64
}
type MigrationObject struct {
	Kind, Source, Parent, SHA256, State         string
	ResourceKind, Role, Format                  string
	Photo, Version, Representation, File, Album *ID
}
type MigrationProbe struct {
	Resource    string
	File        OperationFile
	Reuse       *ObservedFile
	SourceGraph *ObservedFile
	Checks      []MigrationCheck
}
type MigrationCheck struct {
	Root         ID
	Revision     int64
	Path, SHA256 string
	Signature    source.Signature
}

const migrationRunColumns = "id,request_hash,state,created_at,manifest,plan,catalog_revision,expires"

func scanMigrationRun(row scanner) (out MigrationRun, err error) {
	var manifest, plan string
	err = row.Scan(&out.ID, &out.RequestHash, &out.State, &out.Created, &manifest, &plan, &out.Revision, &out.Expires)
	if err == nil {
		err = json.Unmarshal([]byte(manifest), &out.Manifest)
	}
	if err == nil {
		err = json.Unmarshal([]byte(plan), &out.Plan)
	}
	return
}
func (s *Store) MigrationRun(ctx context.Context, id string) (out MigrationRun, err error) {
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		var e error
		out, e = scanMigrationRun(db.QueryRowContext(ctx, "SELECT "+migrationRunColumns+" FROM migration_runs WHERE id=?", id))
		return e
	})
	return
}
func (s *Store) MigrationRuns(ctx context.Context) (out []MigrationRun, err error) {
	out = []MigrationRun{}
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		rows, err := db.QueryContext(ctx, "SELECT "+migrationRunColumns+" FROM migration_runs ORDER BY created_at DESC,id DESC LIMIT 50")
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			r, err := scanMigrationRun(rows)
			if err != nil {
				return err
			}
			out = append(out, r)
		}
		return rows.Err()
	})
	return
}

// CompletedMigrationLibraries returns a map of migration library namespace to
// the latest completion timestamp (RFC3339) for libraries that have at least
// one completed migration run.
func (s *Store) CompletedMigrationLibraries(ctx context.Context) (out map[string]string, err error) {
	out = map[string]string{}
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		rows, err := db.QueryContext(ctx, `SELECT library, MAX(created_at) FROM migration_runs WHERE state IN ('completed','completed_with_gaps') GROUP BY library`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var lib, ts string
			if err := rows.Scan(&lib, &ts); err != nil {
				return err
			}
			if lib != "" && ts != "" {
				out[lib] = ts
			}
		}
		return rows.Err()
	})
	return
}

// ImportedManagedMediaCounts returns the count of distinct media resources per
// migration library namespace whose content currently exists as a live,
// non-deleted file instance in a managed root (even if the original managed
// file instance was later renamed, moved or deduplicated).
func (s *Store) ImportedManagedMediaCounts(ctx context.Context) (out map[string]int, err error) {
	out = map[string]int{}
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		rows, err := db.QueryContext(ctx, `SELECT mo.library, COUNT(DISTINCT mo.source_id)
			FROM migration_objects mo
			WHERE mo.kind = 'resource' AND mo.resource_kind = 'media'
			  AND mo.state IN ('copied', 'reused')
			  AND (
			    EXISTS(
			      SELECT 1 FROM file_instances f
			      JOIN roots r ON r.id = f.root_id
			      JOIN representations rep ON rep.id = f.representation_id
			      JOIN photo_versions pv ON pv.id = rep.version_id
			      JOIN photos p ON p.id = pv.photo_id
			      WHERE f.id = mo.file_id AND f.status != 'retired' AND p.deleted = 0 AND r.kind = 'managed'
			    )
			    OR (
			      mo.sha256 != '' AND EXISTS(
			        SELECT 1 FROM file_observations fo
			        JOIN file_instances f ON f.id = fo.file_id
			        JOIN roots r ON r.id = f.root_id
			        JOIN representations rep ON rep.id = f.representation_id
			        JOIN photo_versions pv ON pv.id = rep.version_id
			        JOIN photos p ON p.id = pv.photo_id
			        WHERE fo.sha256 = mo.sha256 AND f.status != 'retired' AND p.deleted = 0 AND r.kind = 'managed'
			      )
			    )
			  )
			GROUP BY mo.library`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var lib string
			var count int
			if err := rows.Scan(&lib, &count); err != nil {
				return err
			}
			if lib != "" && count > 0 {
				out[lib] = count
			}
		}
		return rows.Err()
	})
	return
}

// MigrationImportedManagedMedia returns the set of migration resource source IDs
// for a single library namespace whose content currently exists as a live,
// non-deleted file instance in a managed root.
func (s *Store) MigrationImportedManagedMedia(ctx context.Context, library string) (out map[string]bool, err error) {
	out = map[string]bool{}
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		rows, err := db.QueryContext(ctx, `SELECT DISTINCT mo.source_id
			FROM migration_objects mo
			WHERE mo.library = ? AND mo.kind = 'resource' AND mo.resource_kind = 'media'
			  AND mo.state IN ('copied', 'reused')
			  AND (
			    EXISTS(
			      SELECT 1 FROM file_instances f
			      JOIN roots r ON r.id = f.root_id
			      JOIN representations rep ON rep.id = f.representation_id
			      JOIN photo_versions pv ON pv.id = rep.version_id
			      JOIN photos p ON p.id = pv.photo_id
			      WHERE f.id = mo.file_id AND f.status != 'retired' AND p.deleted = 0 AND r.kind = 'managed'
			    )
			    OR (
			      mo.sha256 != '' AND EXISTS(
			        SELECT 1 FROM file_observations fo
			        JOIN file_instances f ON f.id = fo.file_id
			        JOIN roots r ON r.id = f.root_id
			        JOIN representations rep ON rep.id = f.representation_id
			        JOIN photo_versions pv ON pv.id = rep.version_id
			        JOIN photos p ON p.id = pv.photo_id
			        WHERE fo.sha256 = mo.sha256 AND f.status != 'retired' AND p.deleted = 0 AND r.kind = 'managed'
			      )
			    )
			  )`, library)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return err
			}
			out[id] = true
		}
		return rows.Err()
	})
	return
}
func migrationObject(ctx context.Context, tx *sql.Tx, library, kind, id string) (out MigrationObject, err error) {
	var p, v, r, f, a sql.NullInt64
	err = tx.QueryRowContext(ctx, `SELECT kind,source_id,parent,sha256,state,resource_kind,resource_role,resource_format,photo_id,version_id,representation_id,file_id,album_id FROM migration_objects WHERE library=? AND kind=? AND source_id=?`, library, kind, id).Scan(&out.Kind, &out.Source, &out.Parent, &out.SHA256, &out.State, &out.ResourceKind, &out.Role, &out.Format, &p, &v, &r, &f, &a)
	if err != nil {
		return
	}
	for _, pair := range []struct {
		n    sql.NullInt64
		dest **ID
	}{{p, &out.Photo}, {v, &out.Version}, {r, &out.Representation}, {f, &out.File}, {a, &out.Album}} {
		*pair.dest, err = optionalID(pair.n)
		if err != nil {
			return
		}
	}
	return
}
func putMigrationObject(ctx context.Context, tx *sql.Tx, library string, o MigrationObject) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO migration_objects(library,kind,source_id,parent,photo_id,version_id,representation_id,file_id,album_id,sha256,state,resource_kind,resource_role,resource_format) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(library,kind,source_id) DO UPDATE SET file_id=excluded.file_id,state=excluded.state,sha256=CASE WHEN migration_objects.sha256='' THEN excluded.sha256 ELSE migration_objects.sha256 END`, library, o.Kind, o.Source, o.Parent, o.Photo, o.Version, o.Representation, o.File, o.Album, o.SHA256, o.State, o.ResourceKind, o.Role, o.Format)
	return err
}
func (s *Store) MigrationObjects(ctx context.Context, library string) (out []MigrationObject, err error) {
	out = []MigrationObject{}
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) (result error) {
		tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return err
		}
		defer func() { result = errors.Join(result, rollback(tx)) }()
		rows, err := tx.QueryContext(ctx, "SELECT kind,source_id FROM migration_objects WHERE library=? ORDER BY kind,source_id LIMIT 10001", library)
		if err != nil {
			return err
		}
		var keys [][2]string
		for rows.Next() {
			var key [2]string
			if err := rows.Scan(&key[0], &key[1]); err != nil {
				return errors.Join(err, rows.Close())
			}
			keys = append(keys, key)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		if len(keys) > 10000 {
			return fmt.Errorf("%w: source mapping report exceeds 10000 objects; batch sources more narrowly", ErrInvariant)
		}
		for _, key := range keys {
			o, err := migrationObject(ctx, tx, library, key[0], key[1])
			if err != nil {
				return err
			}
			out = append(out, o)
		}
		return tx.Commit()
	})
	return
}

func (s *Store) MigrationResourceObjects(ctx context.Context, library string, ids []string) (out []MigrationObject, err error) {
	if len(ids) > 200 {
		return nil, ErrInvariant
	}
	out = []MigrationObject{}
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) (result error) {
		tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return err
		}
		defer func() { result = errors.Join(result, rollback(tx)) }()
		for _, id := range ids {
			o, err := migrationObject(ctx, tx, library, "resource", id)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
			out = append(out, o)
		}
		return tx.Commit()
	})
	return
}

// PrepareMigration reserves stable, hidden graphs. Copying and annotation changes
// require separate approval; abandoned reservations never recycle IDs.
func (s *Store) PrepareMigration(ctx context.Context, p MigrationRun, probes []MigrationProbe, name func(OperationFile) (string, error)) (MigrationRun, error) {
	if err := p.Manifest.Validate(); err != nil {
		return p, errors.Join(ErrInvariant, err)
	}
	if id, err := uuid.Parse(p.ID); err != nil || id.String() != p.ID || !canonicalHash(p.RequestHash) || p.Expires <= time.Now().Unix() {
		return p, ErrInvariant
	}
	probeByID := map[string]MigrationProbe{}
	for _, probe := range probes {
		if _, ok := probeByID[probe.Resource]; ok {
			return p, ErrInvariant
		}
		probeByID[probe.Resource] = probe
	}
	p.Plan.Migration = p.ID
	p.Plan.Files = []OperationFile{}
	err := s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := checkClock(ctx, tx, p.Revision); err != nil {
			return err
		}
		if p.Plan.Destination.ID == "" {
			if len(probes) == 0 {
				return fmt.Errorf("%w: reference migration requires verified existing media", ErrInvariant)
			}
			for _, probe := range probes {
				if probe.Reuse == nil || probe.File.SourceRoot == nil {
					return fmt.Errorf("%w: reference migration cannot publish unobserved files", ErrInvariant)
				}
				staged, err := archiveRoot(ctx, tx, *probe.File.SourceRoot)
				if err != nil {
					return err
				}
				if staged {
					return ErrArchiveStage
				}
			}
		} else {
			if err := writeAuthority(ctx, tx, p.Plan.Destination.ID, p.Plan.Destination.Revision); err != nil {
				return err
			}
		}
		for _, album := range p.Manifest.Albums {
			o, err := migrationObject(ctx, tx, p.Manifest.Library, "album", album.ID)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
			var kind string
			var deleted bool
			if err := tx.QueryRowContext(ctx, "SELECT kind,deleted FROM albums WHERE id=?", o.Album).Scan(&kind, &deleted); err != nil {
				return err
			}
			if deleted || kind != album.Kind {
				return fmt.Errorf("%w: mapped album was deleted or changed kind; restore it or use a new source album ID", ErrConflict)
			}
		}
		var zone string
		if err := tx.QueryRowContext(ctx, "SELECT timezone FROM library_info").Scan(&zone); err != nil {
			return err
		}
		for _, a := range p.Manifest.Assets {
			for _, f := range a.Fields {
				if _, _, err := sourceFieldValue(f, zone); err != nil {
					return errors.Join(ErrInvariant, err)
				}
			}
			for _, v := range a.Versions {
				for _, f := range v.Fields {
					if _, _, err := sourceFieldValue(f, zone); err != nil {
						return errors.Join(ErrInvariant, err)
					}
				}
			}
		}
		for _, probe := range probes {
			if probe.File.SourceRoot == nil {
				return ErrInvariant
			}
			p.Plan.MigrationChecks = append(p.Plan.MigrationChecks, MigrationCheck{Root: *probe.File.SourceRoot, Revision: probe.File.SourceRevision, Path: probe.File.Source, SHA256: probe.File.SHA256, Signature: probe.File.Signature})
			p.Plan.MigrationChecks = append(p.Plan.MigrationChecks, probe.Checks...)
		}
		// Auto-heal stale unapplied previews for this source library so a retry
		// after a cancelled/interrupted preview never hits a 10-minute lockout.
		if _, err := tx.ExecContext(ctx, `UPDATE migration_runs SET expires=0 WHERE library=? AND state='prepared' AND expires>unixepoch()`, p.Manifest.Library); err != nil {
			return err
		}
		var busy bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM migration_runs WHERE library=? AND state='approved')`, p.Manifest.Library).Scan(&busy); err != nil {
			return err
		}
		if busy {
			return fmt.Errorf("%w: this Takeout folder already has an active import batch in progress — wait for it to finish (or retry it in Activity)", ErrBusy)
		}
		for _, asset := range p.Manifest.Assets {
			a, lookup := migrationObject(ctx, tx, p.Manifest.Library, "asset", asset.ID)
			if lookup != nil && !errors.Is(lookup, sql.ErrNoRows) {
				return lookup
			}
			var reuse *ObservedFile
			var sourceGraph *ObservedFile
			if len(asset.Versions) == 1 && len(asset.Versions[0].Resources) == 1 {
				r := asset.Versions[0].Resources[0]
				probe := probeByID[r.ID]
				reuse = probe.Reuse
				sourceGraph = probe.SourceGraph
			}
			graph := reuse
			if graph == nil {
				graph = sourceGraph
			}
			if errors.Is(lookup, sql.ErrNoRows) {
				var id ID
				var err error
				if graph != nil {
					id = graph.PhotoID
				} else {
					id, err = allocate(ctx, tx, "photos", "INSERT INTO photos(description,deleted) VALUES(?,1)", asset.Title)
				}
				if err != nil {
					return err
				}
				state := "reserved"
				if graph != nil {
					state = "linked"
				}
				a = MigrationObject{Kind: "asset", Source: asset.ID, Photo: &id, State: state}
				if err := putMigrationObject(ctx, tx, p.Manifest.Library, a); err != nil {
					return err
				}
			} else {
				var deleted bool
				if err := tx.QueryRowContext(ctx, "SELECT deleted FROM photos WHERE id=?", *a.Photo).Scan(&deleted); err != nil {
					return err
				}
				if deleted && a.State != "reserved" {
					return fmt.Errorf("%w: mapped photo was deleted; restore it before reimport", ErrConflict)
				}
				if graph != nil && *a.Photo != graph.PhotoID {
					return ErrConflict
				}
			}
			var visibleVersions int
			if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM migration_visible_versions WHERE photo_id=?", *a.Photo).Scan(&visibleVersions); err != nil {
				return err
			}
			for _, version := range asset.Versions {
				v, lookup := migrationObject(ctx, tx, p.Manifest.Library, "version", version.ID)
				if lookup != nil && !errors.Is(lookup, sql.ErrNoRows) {
					return lookup
				}
				if graph == nil && (errors.Is(lookup, sql.ErrNoRows) || v.State == "reserved") {
					visibleVersions++
					if visibleVersions > 200 {
						return fmt.Errorf("%w: migration would exceed 200 native editions for one photo", ErrInvariant)
					}
				}
				if errors.Is(lookup, sql.ErrNoRows) {
					var id ID
					var err error
					if graph != nil {
						err = tx.QueryRowContext(ctx, "SELECT version_id FROM representations WHERE id=?", graph.RepresentationID).Scan(&id)
					} else {
						var next int
						if err := tx.QueryRowContext(ctx, "SELECT next_version_number FROM photos WHERE id=?", *a.Photo).Scan(&next); err != nil {
							return err
						}
						id, err = allocate(ctx, tx, "photo_versions", "INSERT INTO photo_versions(photo_id,number,title,position) VALUES(?,?,?,?)", *a.Photo, next, version.Title, next)
					}
					if err != nil {
						return err
					}
					state := "reserved"
					if graph != nil {
						state = "linked"
					}
					v = MigrationObject{Kind: "version", Source: version.ID, Parent: asset.ID, Photo: a.Photo, Version: &id, State: state}
					if err := putMigrationObject(ctx, tx, p.Manifest.Library, v); err != nil {
						return err
					}
				} else if v.Parent != asset.ID {
					return fmt.Errorf("%w: source version changed owner", ErrConflict)
				}
				var owner ID
				if err := tx.QueryRowContext(ctx, "SELECT photo_id FROM photo_versions WHERE id=?", v.Version).Scan(&owner); err != nil {
					return err
				}
				if owner != *a.Photo {
					return fmt.Errorf("%w: mapped version was regrouped; restore ownership before reimport", ErrConflict)
				}
				for _, resource := range version.Resources {
					probe, hasProbe := probeByID[resource.ID]
					if resource.Availability == "present" && !hasProbe {
						return ErrInvariant
					}
					o, lookup := migrationObject(ctx, tx, p.Manifest.Library, "resource", resource.ID)
					if lookup != nil && !errors.Is(lookup, sql.ErrNoRows) {
						return lookup
					}
					if errors.Is(lookup, sql.ErrNoRows) {
						o = MigrationObject{Kind: "resource", Source: resource.ID, Parent: version.ID, Photo: a.Photo, Version: v.Version, State: "reserved", ResourceKind: resource.Kind, Role: resource.Role, Format: resource.Format}
						if resource.Kind == "media" {
							var id ID
							if graph != nil {
								id = graph.RepresentationID
							} else {
								var err error
								id, err = allocate(ctx, tx, "representations", "INSERT INTO representations(version_id,role,format,width,height) VALUES(?,?,?,0,0)", *v.Version, resource.Role, resource.Format)
								if err != nil {
									return err
								}
							}
							o.Representation = &id
						}
					} else if o.Parent != version.ID || (resource.Kind == "media") != (o.Representation != nil) {
						return fmt.Errorf("%w: source resource changed owner or kind", ErrConflict)
					}
					if o.SHA256 != "" && resource.SHA256 != "" && o.SHA256 != resource.SHA256 {
						return fmt.Errorf("%w: source changed immutable resource bytes; provide a new resource/version ID", ErrConflict)
					}
					if o.SHA256 == "" {
						o.SHA256 = resource.SHA256
					}
					if o.ResourceKind != resource.Kind || o.Role != resource.Role || o.Format != resource.Format {
						return fmt.Errorf("%w: source resource kind/role/format changed; provide a new resource ID", ErrConflict)
					}
					if resource.Availability == "present" {
						if probe.File.SHA256 != resource.SHA256 || probe.File.SourceRoot == nil {
							return ErrInvariant
						}
						if o.State == "reused" && probe.SourceGraph != nil && probe.Reuse == nil && p.Plan.Destination.ID != "" {
							if o.File == nil || *o.File != probe.SourceGraph.ID {
								return fmt.Errorf("%w: reference promotion graph changed", ErrConflict)
							}
							o.State, o.File = "reserved", nil
						}
						if o.State == "copied" || o.State == "reused" {
							if o.File != nil {
								if probe.Reuse == nil || probe.Reuse.ID != *o.File {
									return fmt.Errorf("%w: mapped bytes must be reverified before reimport", ErrConflict)
								}
							}
						} else if reuse != nil {
							o.File = &reuse.ID
							o.SHA256 = resource.SHA256
							o.State = "reused"
						} else {
							f := probe.File
							f.Photo = a.Photo
							f.Version = v.Version
							f.Representation = o.Representation
							f.Description = asset.Title
							f.MigrationResource = resource.ID
							f.Sidecar = resource.Kind != "media"
							if !f.Sidecar && o.File == nil {
								id, err := allocate(ctx, tx, "file_instances", "INSERT INTO file_instances(representation_id,root_id,relative_path,path_key,status,size_bytes,modified_ns) VALUES(?,?,?,?,'retired',0,0)", *o.Representation, p.Plan.Destination.ID, "Reserved/"+string(*o.Representation), "Reserved/"+string(*o.Representation))
								if err != nil {
									return err
								}
								o.File = &id
							}
							f.File = o.File
							if f.File != nil {
								if err := changed(tx.ExecContext(ctx, "UPDATE file_instances SET root_id=? WHERE id=? AND status='retired'", p.Plan.Destination.ID, *f.File)); err != nil {
									return err
								}
							}
							if err := tx.QueryRowContext(ctx, "SELECT number FROM photo_versions WHERE id=?", *v.Version).Scan(&f.VersionNumber); err != nil {
								return err
							}
							var err error
							f.Destination, err = name(f)
							if err != nil {
								return err
							}
							ordinal := len(p.Plan.Files) + 1
							f.Temporary = OperationTemporary(f.Destination, p.ID, ordinal)
							f.Recovery = fmt.Sprintf(".piclib-recovery/%s/%d-original", p.ID, ordinal)
							f.UndoRecovery = fmt.Sprintf(".piclib-recovery/%s/%d-destination", p.ID, ordinal)
							p.Plan.Files = append(p.Plan.Files, f)
						}
					}
					if err := putMigrationObject(ctx, tx, p.Manifest.Library, o); err != nil {
						return err
					}
				}
			}
		}
		manifest, err := json.Marshal(p.Manifest)
		if err != nil {
			return err
		}
		plan, err := json.Marshal(p.Plan)
		if err != nil {
			return err
		}
		if len(plan) > 8<<20 {
			return fmt.Errorf("%w: migration publication plan exceeds 8 MiB; use smaller batches", ErrInvariant)
		}
		if err := tx.QueryRowContext(ctx, "SELECT revision FROM catalog_clock WHERE singleton=1").Scan(&p.Revision); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO migration_runs(id,library,request_hash,manifest,plan,state,catalog_revision,expires) VALUES(?,?,?,?,?,'prepared',?,?)", p.ID, p.Manifest.Library, p.RequestHash, string(manifest), string(plan), p.Revision, p.Expires)
		return err
	})
	if err != nil {
		return p, err
	}
	return s.MigrationRun(ctx, p.ID)
}

func approveMigration(ctx context.Context, tx *sql.Tx, id string) error {
	var state string
	var expires int64
	if err := tx.QueryRowContext(ctx, "SELECT state,expires FROM migration_runs WHERE id=?", id).Scan(&state, &expires); err != nil {
		return err
	}
	if state != "prepared" || expires <= time.Now().Unix() {
		return ErrConflict
	}
	return changed(tx.ExecContext(ctx, "UPDATE migration_runs SET state='approved' WHERE id=? AND state='prepared'", id))
}
func migrationPublication(ctx context.Context, tx *sql.Tx, op Operation, f OperationFile) error {
	var library, state string
	if err := tx.QueryRowContext(ctx, "SELECT library,state FROM migration_runs WHERE id=?", op.Plan.Migration).Scan(&library, &state); err != nil {
		return err
	}
	if state != "approved" || op.ID != op.Plan.Migration {
		return ErrConflict
	}
	o, err := migrationObject(ctx, tx, library, "resource", f.MigrationResource)
	if err != nil {
		return err
	}
	if o.Photo == nil || o.Version == nil || o.Representation == nil || o.File == nil || f.Photo == nil || f.Version == nil || f.Representation == nil || f.File == nil || *o.Photo != *f.Photo || *o.Version != *f.Version || *o.Representation != *f.Representation || *o.File != *f.File {
		return ErrInvariant
	}
	_, err = tx.ExecContext(ctx, "UPDATE representations SET width=?,height=?,revision=revision+1 WHERE id=?", f.Extraction.Width, f.Extraction.Height, *o.Representation)
	return err
}
