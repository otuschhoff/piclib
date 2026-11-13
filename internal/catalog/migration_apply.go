package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/google/uuid"
	"piclib/internal/importers/migration"
	"piclib/internal/source"
)

type MigrationConflict struct {
	ID, Kind, Source, Field, Local, Incoming, State string
	Photo                                           ID
	Version                                         *ID
	Revision                                        int64
}
type MigrationPublication struct {
	Root         ID
	Path, SHA256 string
	Signature    source.Signature
}

func (s *Store) MigrationReport(ctx context.Context, id string) (out string, err error) {
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		return db.QueryRowContext(ctx, "SELECT report FROM migration_reports WHERE run_id=?", id).Scan(&out)
	})
	return
}
func saveMigrationReport(ctx context.Context, tx *sql.Tx, run MigrationRun, state string) error {
	report := struct {
		Format       string              `json:"format"`
		State        string              `json:"state"`
		Manifest     migration.Manifest  `json:"manifest"`
		Objects      []MigrationObject   `json:"objects"`
		Coverage     []string            `json:"coverage"`
		Counts       map[string]int64    `json:"counts"`
		Availability map[string]int64    `json:"sourceAvailability"`
		Conflicts    []MigrationConflict `json:"initialConflicts"`
	}{Format: "piclib-preservation-report-v1", State: state, Manifest: run.Manifest, Objects: []MigrationObject{}, Counts: map[string]int64{"assets": int64(len(run.Manifest.Assets)), "albums": int64(len(run.Manifest.Albums)), "versions": 0, "resources": 0, "copies": int64(len(run.Plan.Files)), "copyBytes": 0, "nativeFieldInputs": 0, "preservedFieldInputs": 0, "reusedResources": 0, "previouslyPublishedResources": 0, "artifactsAndCompanions": 0}, Availability: map[string]int64{}, Conflicts: []MigrationConflict{}, Coverage: []string{
		"User-supplied normalized data; no Apple schema adapter or logical source-count verification is claimed.",
		"Counts reconcile this normalized batch. Native-field counts are declared supported inputs, not a claim that conflicting values replaced local annotations.",
		"Native description/date/tags/rating/location map where valid. Other fields, recipes, people geometry and source-specific relationships remain preserved, not reinterpreted.",
		"Existing version/album titles and hierarchy are not overwritten on reimport; album membership is additive. Source removals never delete catalog objects.",
		"Missing, cloud-only, unresolved and unsupported resources remain explicit; no download or basename relinking is attempted.",
		"Explicit byte reuse shares the existing logical photo and representation; source provenance and conflicting annotations remain separate.",
		"This immutable completion report records the source snapshot. Conflict decisions are retained separately in migration review history.",
	}}
	if run.Manifest.Application == "Google Photos Takeout" && run.Manifest.Schema == "takeout-json-v1" {
		report.Coverage[0] = "Bounded Google Photos Takeout JSON adapter. Source inventory, association decisions, raw JSON and unsupported fields are preserved in manifest provenance; selected batches do not verify whole-export counts. No Apple schema support is claimed."
	}
	copied := map[string]bool{}
	for _, f := range run.Plan.Files {
		copied[f.MigrationResource] = true
		report.Counts["copyBytes"] += f.Signature.Size
	}
	countFields := func(fields []migration.Field) {
		for _, f := range fields {
			switch f.Name {
			case "capture_date", "tags", "rating", "location":
				report.Counts["nativeFieldInputs"]++
			default:
				report.Counts["preservedFieldInputs"]++
			}
		}
	}
	add := func(kind, id string) error {
		o, err := migrationObject(ctx, tx, run.Manifest.Library, kind, id)
		if err != nil {
			return err
		}
		report.Objects = append(report.Objects, o)
		if kind == "resource" {
			if o.State == "reused" {
				report.Counts["reusedResources"]++
			}
			if o.State == "copied" && !copied[id] {
				report.Counts["previouslyPublishedResources"]++
			}
		}
		return nil
	}
	for _, a := range run.Manifest.Assets {
		report.Counts["nativeFieldInputs"]++
		countFields(a.Fields)
		if err := add("asset", a.ID); err != nil {
			return err
		}
		for _, v := range a.Versions {
			report.Counts["versions"]++
			countFields(v.Fields)
			if err := add("version", v.ID); err != nil {
				return err
			}
			for _, r := range v.Resources {
				report.Counts["resources"]++
				report.Availability[r.Availability]++
				if r.Kind != "media" {
					report.Counts["artifactsAndCompanions"]++
				}
				if err := add("resource", r.ID); err != nil {
					return err
				}
			}
		}
	}
	for _, a := range run.Manifest.Albums {
		if err := add("album", a.ID); err != nil {
			return err
		}
	}
	rows, err := tx.QueryContext(ctx, "SELECT id,kind,source_id,field,local_value,source_value,state,photo_id,version_id,revision FROM migration_conflicts WHERE run_id=? ORDER BY id", run.ID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var c MigrationConflict
		var v sql.NullInt64
		if err := rows.Scan(&c.ID, &c.Kind, &c.Source, &c.Field, &c.Local, &c.Incoming, &c.State, &c.Photo, &v, &c.Revision); err != nil {
			return errors.Join(err, rows.Close())
		}
		c.Version, err = optionalID(v)
		if err != nil {
			return errors.Join(err, rows.Close())
		}
		report.Conflicts = append(report.Conflicts, c)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	report.Counts["initialConflicts"] = int64(len(report.Conflicts))
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO migration_reports VALUES(?,?)", run.ID, string(data))
	return err
}
func (s *Store) MigrationPublication(ctx context.Context, library, id string) (out MigrationPublication, err error) {
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		var sig string
		if err := db.QueryRowContext(ctx, "SELECT root_id,path,signature,sha256 FROM migration_publications WHERE library=? AND source_id=?", library, id).Scan(&out.Root, &out.Path, &sig, &out.SHA256); err != nil {
			return err
		}
		return json.Unmarshal([]byte(sig), &out.Signature)
	})
	return
}
func (s *Store) MigrationConflicts(ctx context.Context, id string) (out []MigrationConflict, err error) {
	out = []MigrationConflict{}
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		rows, err := db.QueryContext(ctx, "SELECT id,kind,source_id,field,local_value,source_value,state,photo_id,version_id,revision FROM migration_conflicts WHERE run_id=? ORDER BY id", id)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var c MigrationConflict
			var v sql.NullInt64
			if err := rows.Scan(&c.ID, &c.Kind, &c.Source, &c.Field, &c.Local, &c.Incoming, &c.State, &c.Photo, &v, &c.Revision); err != nil {
				return err
			}
			c.Version, err = optionalID(v)
			if err != nil {
				return err
			}
			out = append(out, c)
		}
		return rows.Err()
	})
	return
}
func sourceFieldValue(field migration.Field, zone string) (string, bool, error) {
	value, err := canonicalJSON(field.Value)
	if err != nil {
		return "", false, err
	}
	if string(value) == "null" && (field.Name == "description" || field.Name == "capture_date" || field.Name == "tags" || field.Name == "rating" || field.Name == "location") {
		return "", false, fmt.Errorf("native source fields cannot be null; preserve unknown values under a source-specific field")
	}
	input := MetadataEdit{}
	switch field.Name {
	case "description":
		var v string
		if err := json.Unmarshal(value, &v); err != nil {
			return "", false, err
		}
		input.Description = &v
	case "capture_date":
		v, err := decodeDate(value)
		if err != nil {
			return "", false, err
		}
		_, err = ResolveDate(v, zone)
		if err != nil && !errors.Is(err, ErrAmbiguousTime) && !errors.Is(err, ErrNonexistentTime) {
			return "", false, err
		}
		return string(value), true, nil
	case "tags":
		var v []string
		if err := json.Unmarshal(value, &v); err != nil {
			return "", false, err
		}
		input.Tags = &v
	case "rating":
		var v int
		if err := json.Unmarshal(value, &v); err != nil {
			return "", false, err
		}
		input.Rating = &v
	case "location":
		var v struct {
			Latitude, Longitude                    *float64
			Altitude                               *float64
			Place, PlaceProvider, PlaceAttribution string
		}
		if err := json.Unmarshal(value, &v); err != nil {
			return "", false, err
		}
		if v.Latitude == nil || v.Longitude == nil {
			return "", false, fmt.Errorf("source location requires both coordinates")
		}
		input.Location = &Location{Latitude: *v.Latitude, Longitude: *v.Longitude, Altitude: v.Altitude, Place: v.Place, PlaceProvider: v.PlaceProvider, PlaceAttribution: v.PlaceAttribution}
	default:
		return string(value), false, nil
	}
	values, err := input.values(zone)
	if err != nil {
		return "", false, err
	}
	canonical, err := migration.Canonical(values[field.Name])
	return canonical, true, err
}
func migrationLocal(ctx context.Context, tx *sql.Tx, photo ID, version *ID, field string) (string, error) {
	if field == "description" {
		var value string
		if err := tx.QueryRowContext(ctx, "SELECT description FROM photos WHERE id=?", photo).Scan(&value); err != nil {
			return "", err
		}
		data, err := json.Marshal(value)
		return string(data), err
	}
	var value string
	err := tx.QueryRowContext(ctx, `SELECT value_json FROM metadata_values WHERE photo_id=? AND (version_id IS NULL OR version_id=?) AND representation_id IS NULL AND field=? AND source_kind='user' AND accepted=1 ORDER BY (version_id IS NULL) DESC,id DESC LIMIT 1`, photo, version, field).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return migration.Canonical(json.RawMessage(value))
}
func applyMigrationField(ctx context.Context, tx *sql.Tx, run MigrationRun, o MigrationObject, field migration.Field, zone string) error {
	value, mapped, err := sourceFieldValue(field, zone)
	if err != nil {
		return fmt.Errorf("%w: source field %s: %v", ErrInvariant, field.Name, err)
	}
	var prior string
	err = tx.QueryRowContext(ctx, "SELECT value FROM migration_fields WHERE library=? AND kind=? AND source_id=? AND field=?", run.Manifest.Library, o.Kind, o.Source, field.Name).Scan(&prior)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err == nil && prior == value {
		return nil
	}
	local, err := migrationLocal(ctx, tx, *o.Photo, o.Version, field.Name)
	if err != nil {
		return err
	}
	var userDescription bool
	if field.Name == "description" {
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM metadata_values WHERE photo_id=? AND version_id IS NULL AND representation_id IS NULL AND field='description' AND source_kind='user' AND accepted=1)", *o.Photo).Scan(&userDescription); err != nil {
			return err
		}
	}
	conflict := mapped && local != "" && local != value && (field.Name != "description" || userDescription || local != prior && local != `""`)
	if conflict {
		if _, err := tx.ExecContext(ctx, "INSERT INTO migration_conflicts(id,run_id,kind,source_id,photo_id,version_id,field,local_value,source_value) VALUES(?,?,?,?,?,?,?,?,?)", uuid.NewString(), run.ID, o.Kind, o.Source, *o.Photo, o.Version, field.Name, local, value); err != nil {
			return err
		}
	}
	ref := "migration:" + run.Manifest.Library + ":" + o.Kind + ":" + o.Source
	if _, err := tx.ExecContext(ctx, `INSERT INTO metadata_values(photo_id,version_id,field,value_json,source_kind,source_ref,source_revision,accepted) VALUES(?,?,?,?,'source_catalog',?,?,?)`, *o.Photo, o.Version, field.Name, value, ref, run.Manifest.Snapshot, mapped && !conflict); err != nil {
		return err
	}
	if mapped && !conflict && field.Name == "description" {
		var description string
		if err := json.Unmarshal([]byte(value), &description); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE photos SET description=? WHERE id=?", description, *o.Photo); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO migration_fields VALUES(?,?,?,?,?) ON CONFLICT(library,kind,source_id,field) DO UPDATE SET value=excluded.value`, run.Manifest.Library, o.Kind, o.Source, field.Name, value)
	return err
}

func completeMigration(ctx context.Context, tx *sql.Tx, run MigrationRun) error {
	if run.State == "completed" || run.State == "completed_with_gaps" {
		return nil
	}
	if run.State != "approved" {
		return ErrConflict
	}
	if run.Plan.Destination.ID == "" {
		if len(run.Plan.Files) != 0 || len(run.Plan.MigrationChecks) == 0 {
			return fmt.Errorf("%w: reference migration cannot publish files", ErrInvariant)
		}
	} else {
		if err := writeAuthority(ctx, tx, run.Plan.Destination.ID, run.Plan.Destination.Revision); err != nil {
			return err
		}
	}
	for _, check := range run.Plan.MigrationChecks {
		var active bool
		if err := tx.QueryRowContext(ctx, "SELECT active=1 AND revision=? FROM authorized_roots WHERE root_id=?", check.Revision, check.Root).Scan(&active); err != nil {
			return err
		}
		if !active {
			return ErrConflict
		}
	}
	gaps := false
	if len(run.Plan.Files) > 0 {
		op, err := scanOperation(tx.QueryRowContext(ctx, "SELECT "+operationColumns+" FROM operations WHERE id=?", run.ID))
		if err != nil {
			return err
		}
		var pending int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM operation_entries WHERE operation_id=? AND state!='cataloged'", run.ID).Scan(&pending); err != nil {
			return err
		}
		if op.Mode != "copy" || op.Plan.Migration != run.ID || op.State != "completed" || pending != 0 {
			return ErrConflict
		}
		for index, f := range op.Plan.Files {
			var sig string
			if err := tx.QueryRowContext(ctx, "SELECT published FROM operation_entries WHERE operation_id=? AND ordinal=?", run.ID, index+1).Scan(&sig); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO migration_publications VALUES(?,?,?,?,?,?) ON CONFLICT(library,source_id) DO UPDATE SET root_id=excluded.root_id,path=excluded.path,signature=excluded.signature,sha256=excluded.sha256`, run.Manifest.Library, f.MigrationResource, op.Plan.Destination.ID, f.Destination, sig, f.SHA256); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE migration_objects SET state='copied',sha256=? WHERE library=? AND kind='resource' AND source_id=?", f.SHA256, run.Manifest.Library, f.MigrationResource); err != nil {
				return err
			}
			if f.File != nil {
				if err := changed(tx.ExecContext(ctx, "UPDATE file_instances SET status='present',revision=revision+1 WHERE id=? AND status='retired'", *f.File)); err != nil {
					return err
				}
			}
		}
	}
	var zone string
	if err := tx.QueryRowContext(ctx, "SELECT timezone FROM library_info").Scan(&zone); err != nil {
		return err
	}
	for _, asset := range run.Manifest.Assets {
		a, err := migrationObject(ctx, tx, run.Manifest.Library, "asset", asset.ID)
		if err != nil {
			return err
		}
		if a.State != "reserved" {
			var deleted bool
			if err := tx.QueryRowContext(ctx, "SELECT deleted FROM photos WHERE id=?", *a.Photo).Scan(&deleted); err != nil {
				return err
			}
			if deleted {
				return fmt.Errorf("%w: mapped photo was deleted during migration", ErrConflict)
			}
		}
		title, err := json.Marshal(asset.Title)
		if err != nil {
			return err
		}
		for _, field := range append([]migration.Field{{Name: "description", Value: title}}, asset.Fields...) {
			if err := applyMigrationField(ctx, tx, run, a, field, zone); err != nil {
				return err
			}
		}
		for _, version := range asset.Versions {
			v, err := migrationObject(ctx, tx, run.Manifest.Library, "version", version.ID)
			if err != nil {
				return err
			}
			var owner ID
			if err := tx.QueryRowContext(ctx, "SELECT photo_id FROM photo_versions WHERE id=?", *v.Version).Scan(&owner); err != nil {
				return err
			}
			if owner != *a.Photo {
				return fmt.Errorf("%w: mapped version was regrouped during migration", ErrConflict)
			}
			if _, err := tx.ExecContext(ctx, "UPDATE photos SET preferred_version_id=coalesce(preferred_version_id,?) WHERE id=?", *v.Version, *a.Photo); err != nil {
				return err
			}
			for _, field := range version.Fields {
				if err := applyMigrationField(ctx, tx, run, v, field, zone); err != nil {
					return err
				}
			}
			if _, err := tx.ExecContext(ctx, "UPDATE migration_objects SET state='imported' WHERE library=? AND kind='version' AND source_id=?", run.Manifest.Library, version.ID); err != nil {
				return err
			}
			for _, resource := range version.Resources {
				if resource.Kind == "media" {
					o, err := migrationObject(ctx, tx, run.Manifest.Library, "resource", resource.ID)
					if err != nil {
						return err
					}
					if _, err := tx.ExecContext(ctx, "UPDATE photo_versions SET preferred_representation_id=coalesce(preferred_representation_id,?) WHERE id=?", o.Representation, *v.Version); err != nil {
						return err
					}
				}
				if resource.Availability != "present" {
					gaps = true
					if _, err := tx.ExecContext(ctx, "UPDATE migration_objects SET state=? WHERE library=? AND kind='resource' AND source_id=? AND state NOT IN ('copied','reused')", resource.Availability, run.Manifest.Library, resource.ID); err != nil {
						return err
					}
				}
			}
		}
		if _, err := tx.ExecContext(ctx, "UPDATE photos SET deleted=0,revision=revision+1 WHERE id=?", *a.Photo); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE migration_objects SET state='imported' WHERE library=? AND kind='asset' AND source_id=?", run.Manifest.Library, asset.ID); err != nil {
			return err
		}
	}
	for _, album := range run.Manifest.Albums {
		a, lookup := migrationObject(ctx, tx, run.Manifest.Library, "album", album.ID)
		if lookup != nil && !errors.Is(lookup, sql.ErrNoRows) {
			return lookup
		}
		if errors.Is(lookup, sql.ErrNoRows) {
			var parent *ID
			if album.Parent != "" {
				p, err := migrationObject(ctx, tx, run.Manifest.Library, "album", album.Parent)
				if err != nil {
					return err
				}
				parent = p.Album
			}
			id, err := allocate(ctx, tx, "albums", "INSERT INTO albums(parent_id,kind,name,description,rule,position) VALUES(?,?,?,'','{}',0)", parent, album.Kind, album.Name)
			if err != nil {
				return err
			}
			a = MigrationObject{Kind: "album", Source: album.ID, Parent: album.Parent, Album: &id, State: "imported"}
			if err := putMigrationObject(ctx, tx, run.Manifest.Library, a); err != nil {
				return err
			}
		} else {
			var active bool
			if err := tx.QueryRowContext(ctx, "SELECT deleted=0 FROM albums WHERE id=?", *a.Album).Scan(&active); err != nil {
				return err
			}
			if !active {
				return fmt.Errorf("%w: mapped album was deleted", ErrConflict)
			}
		}
		for _, asset := range album.Assets {
			p, err := migrationObject(ctx, tx, run.Manifest.Library, "asset", asset)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO album_photos(album_id,photo_id,position) VALUES(?,?,(SELECT coalesce(max(position),0)+1 FROM album_photos WHERE album_id=?)) ON CONFLICT(album_id,photo_id) DO NOTHING", *a.Album, *p.Photo, *a.Album); err != nil {
				return err
			}
		}
	}
	var conflicts int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM migration_conflicts WHERE run_id=? AND state='unresolved'", run.ID).Scan(&conflicts); err != nil {
		return err
	}
	state := "completed"
	if gaps || conflicts > 0 {
		state = "completed_with_gaps"
	}
	if err := changed(tx.ExecContext(ctx, "UPDATE migration_runs SET state=? WHERE id=? AND state='approved'", state, run.ID)); err != nil {
		return err
	}
	if err := saveMigrationReport(ctx, tx, run, state); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "DELETE FROM mutation_locks WHERE operation_id=?", run.ID)
	return err
}
func (s *Store) CompleteMigration(ctx context.Context, id string) error {
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		run, err := scanMigrationRun(tx.QueryRowContext(ctx, "SELECT "+migrationRunColumns+" FROM migration_runs WHERE id=?", id))
		if err != nil {
			return err
		}
		return completeMigration(ctx, tx, run)
	})
}
func (s *Store) ApplyMetadataMigration(ctx context.Context, id string) error {
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		run, err := scanMigrationRun(tx.QueryRowContext(ctx, "SELECT "+migrationRunColumns+" FROM migration_runs WHERE id=?", id))
		if err != nil {
			return err
		}
		if run.State == "completed" || run.State == "completed_with_gaps" {
			return nil
		}
		if len(run.Plan.Files) != 0 {
			return ErrInvariant
		}
		if err := checkClock(ctx, tx, run.Revision); err != nil {
			return err
		}
		if err := approveMigration(ctx, tx, id); err != nil {
			return err
		}
		run.State = "approved"
		return completeMigration(ctx, tx, run)
	})
}
func (s *Store) ResolveMigrationConflict(ctx context.Context, runID, id, decision string, expected int64) error {
	if decision != "keep_local" && decision != "use_source" {
		return ErrInvariant
	}
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var c MigrationConflict
		var version sql.NullInt64
		if err := tx.QueryRowContext(ctx, `SELECT photo_id,version_id,field,local_value,source_value FROM migration_conflicts WHERE id=? AND run_id=? AND revision=? AND state='unresolved'`, id, runID, expected).Scan(&c.Photo, &version, &c.Field, &c.Local, &c.Incoming); err != nil {
			return err
		}
		var err error
		c.Version, err = optionalID(version)
		if err != nil {
			return err
		}
		local, err := migrationLocal(ctx, tx, c.Photo, c.Version, c.Field)
		if err != nil {
			return err
		}
		if local != c.Local {
			return ErrConflict
		}
		if decision == "use_source" {
			if _, err := tx.ExecContext(ctx, "UPDATE metadata_values SET accepted=0 WHERE photo_id=? AND version_id IS NULL AND representation_id IS NULL AND field=? AND source_kind='user' AND source_ref=?", c.Photo, c.Field, overrideRef); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO metadata_values(photo_id,field,value_json,source_kind,source_ref,source_revision,accepted) VALUES(?,?,?,'user',?,?,1)`, c.Photo, c.Field, c.Incoming, overrideRef, "migration-review:"+id+":"+strconv.FormatInt(expected, 10)); err != nil {
				return err
			}
			if c.Field == "description" {
				var description string
				if err := json.Unmarshal([]byte(c.Incoming), &description); err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, "UPDATE photos SET description=? WHERE id=?", description, c.Photo); err != nil {
					return err
				}
			}
		}
		if err := changed(tx.ExecContext(ctx, "UPDATE photos SET revision=revision+1 WHERE id=? AND deleted=0", c.Photo)); err != nil {
			return err
		}
		return changed(tx.ExecContext(ctx, "UPDATE migration_conflicts SET state=?,revision=revision+1 WHERE id=? AND revision=? AND state='unresolved'", decision, id, expected))
	})
}
