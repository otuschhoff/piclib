package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/otuschhoff/piclib/internal/source"
)

// ImportPortable imports only into an otherwise-empty, current-schema native
// catalog. Every change, including identity adoption and counters, is atomic.
// Filesystem verification/copying and publication are the caller's transaction.
// No root authorization or write authority is created by this method.
func (s *Store) ImportPortable(ctx context.Context, g *PortableGraph, options PortableImportOptions) error {
	if err := g.Validate(); err != nil {
		return err
	}
	if !filepath.IsAbs(options.MissingRootPath) || filepath.Clean(options.MissingRootPath) != options.MissingRootPath || !text(options.MissingRootPath, 32768) || options.MissingRootPath == "/" {
		return portableError("missing-root placeholder")
	}
	files := map[ID]PortableFile{}
	for _, f := range g.Files {
		files[f.ID] = f
	}
	rootBindings := map[ID]source.Root{}
	pathRoots := map[string]ID{}
	for id, b := range options.Bindings {
		f, ok := files[id]
		if !ok || !f.Payload || source.Relative(b.RelativePath) != nil || !canonicalHash(b.SHA256) || !canonicalHash(b.SourceRevision) || f.SHA256 != "" && f.SHA256 != b.SHA256 ||
			b.Signature.Size != f.SizeBytes || b.Signature.Identity.Inode == 0 || b.Root.Identity.Inode == 0 || b.Signature.Identity.Device != b.Root.Identity.Device ||
			b.Signature.Mode&0o170000 != 0o100000 || !filepath.IsAbs(b.Root.Path) || filepath.Clean(b.Root.Path) != b.Root.Path || b.Root.Path == "/" || !text(b.Root.Path, 32768) {
			return portableError("verified file binding mismatch")
		}
		if previous, ok := rootBindings[f.RootID]; ok && previous != b.Root {
			return portableError("inconsistent fresh root binding")
		}
		if previous, ok := pathRoots[b.Root.Path]; ok && previous != f.RootID {
			return portableError("distinct root IDs require distinct fresh paths")
		}
		rootBindings[f.RootID] = b.Root
		pathRoots[b.Root.Path] = f.RootID
	}
	return s.writeTimeout(ctx, projectionMaintenanceTimeout, func(ctx context.Context, tx *sql.Tx) error {
		if err := portableFresh(ctx, tx); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "PRAGMA defer_foreign_keys=ON"); err != nil {
			return err
		}
		exec := func(statement string, args ...any) error {
			_, err := tx.ExecContext(ctx, statement, args...)
			return err
		}
		if err := exec("UPDATE library_info SET uuid=?,timezone=?,revision=? WHERE singleton=1", g.LibraryUUID, g.Timezone, g.LibraryRevision); err != nil {
			return err
		}
		for _, r := range g.Roots {
			rootPath := filepath.Join(options.MissingRootPath, "root-"+string(r.ID))
			sensitive := true
			if b, ok := rootBindings[r.ID]; ok {
				rootPath = b.Path
				sensitive = b.CaseSensitive
			}
			if err := checkDriveProtectedRoot(ctx, tx, rootPath); err != nil {
				return err
			}
			if err := exec("INSERT INTO roots(id,path,kind,case_sensitive,normalization) VALUES(?,?,'reference',?,'NFC')", r.ID, rootPath, sensitive); err != nil {
				return err
			}
		}
		for _, p := range g.Photos {
			if p.Private && !privateAccess(ctx) {
				return ErrForbidden
			}
			if err := exec("INSERT INTO photos(id,description,preferred_version_id,revision,deleted,created_at,next_version_number,private) VALUES(?,?,NULL,?,?,?,?,?)", p.ID, p.Description, p.Revision, p.Deleted, p.CreatedAt, p.NextVersionNumber, p.Private); err != nil {
				return err
			}
		}
		for _, v := range g.Versions {
			if err := exec("INSERT INTO photo_versions(id,photo_id,number,title,preferred_representation_id,revision,position) VALUES(?,?,?,?,NULL,?,?)", v.ID, v.PhotoID, v.Number, v.Title, v.Revision, v.Position); err != nil {
				return err
			}
		}
		for _, r := range g.Representations {
			if err := exec("INSERT INTO representations(id,version_id,role,format,width,height,revision) VALUES(?,?,?,?,?,?,?)", r.ID, r.VersionID, r.Role, r.Format, r.Width, r.Height, r.Revision); err != nil {
				return err
			}
		}
		for _, v := range g.Versions {
			if err := exec("UPDATE photo_versions SET preferred_representation_id=? WHERE id=?", v.PreferredRepresentation, v.ID); err != nil {
				return err
			}
		}
		for _, p := range g.Photos {
			if err := exec("UPDATE photos SET preferred_version_id=?,next_version_number=? WHERE id=?", p.PreferredVersion, p.NextVersionNumber, p.ID); err != nil {
				return err
			}
		}
		for _, a := range g.Aliases {
			if err := exec("INSERT INTO photo_id_aliases(alias_id,photo_id) VALUES(?,?)", a.Alias, a.Photo); err != nil {
				return err
			}
		}
		reps := map[ID]Representation{}
		for _, r := range g.Representations {
			reps[r.ID] = r
		}
		for _, f := range g.Files {
			relative, status, modified := f.PayloadName, "missing", int64(0)
			b, bound := options.Bindings[f.ID]
			if bound {
				relative, status, modified = b.RelativePath, "present", b.Signature.Modified
			}
			key, err := rootPathKey(ctx, tx, f.RootID, relative)
			if err != nil {
				return err
			}
			if err := exec(`INSERT INTO file_instances(id,representation_id,root_id,relative_path,path_key,status,size_bytes,modified_ns,revision)
VALUES(?,?,?,?,?,?,?,?,?)`, f.ID, f.RepresentationID, f.RootID, relative, key, status, f.SizeBytes, modified, f.Revision); err != nil {
				return err
			}
			if bound {
				signature, err := json.Marshal(b.Signature)
				if err != nil {
					return err
				}
				r := reps[f.RepresentationID]
				extraction, err := json.Marshal(Extraction{Format: r.Format, Width: r.Width, Height: r.Height, Metadata: json.RawMessage(`{}`), Warnings: []string{}})
				if err != nil {
					return err
				}
				if err := exec(`INSERT INTO file_observations(file_id,device,inode,birth,signature,sha256,pipeline,extraction)
VALUES(?,?,?,?,?,?,?,?)`, f.ID, strconv.FormatUint(b.Signature.Identity.Device, 10), strconv.FormatUint(b.Signature.Identity.Inode, 10), strconv.FormatInt(b.Signature.Birth, 10), string(signature), b.SHA256, PortableObservationPipeline, string(extraction)); err != nil {
					return err
				}
			}
		}
		for _, m := range g.Metadata {
			if err := exec(`INSERT INTO metadata_values(id,photo_id,version_id,representation_id,field,value_json,source_kind,source_ref,source_revision,confidence,accepted,created_at)
VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, m.ID, m.Subject.Photo, m.Subject.Version, m.Subject.Representation, m.Field, string(m.Value), m.SourceKind, m.SourceRef, m.SourceRevision, m.Confidence, m.Accepted, m.CreatedAt); err != nil {
				return err
			}
		}
		for _, t := range g.Tags {
			var merged *ID
			if t.MergedInto != "" {
				id := ID(t.MergedInto)
				merged = &id
			}
			if err := exec("INSERT INTO tags(id,label,normalized,revision,deleted,merged_into) VALUES(?,?,?,?,?,?)", t.ID, t.Label, t.Normalized, t.Revision, t.Deleted, merged); err != nil {
				return err
			}
		}
		for _, alias := range g.TagAliases {
			if err := exec("INSERT INTO tag_aliases(normalized,tag_id) VALUES(?,?)", alias.Normalized, alias.Tag); err != nil {
				return err
			}
		}
		for _, h := range g.TagHistory {
			before, err := json.Marshal(h.Before)
			if err != nil {
				return err
			}
			after, err := json.Marshal(h.After)
			if err != nil {
				return err
			}
			outcomes, err := json.Marshal(h.Outcomes)
			if err != nil {
				return err
			}
			if err := exec("INSERT INTO tag_history(id,tag_id,action,actor,before_json,after_json,outcomes,restored,created_at) VALUES(?,?,?,?,?,?,?,?,?)", h.ID, h.TagID, h.Action, h.Actor, string(before), string(after), string(outcomes), h.Restored, h.CreatedAt); err != nil {
				return err
			}
			ids := []ID{h.TagID}
			for _, snapshot := range []tagSnapshot{h.Before, h.After} {
				for _, tag := range snapshot.Tags {
					if !slices.Contains(ids, tag.ID) {
						ids = append(ids, tag.ID)
					}
				}
			}
			for _, id := range ids {
				if err := exec("INSERT INTO tag_history_tags(history_id,tag_id) VALUES(?,?)", h.ID, id); err != nil {
					return err
				}
			}
		}
		if err := refreshTagProjection(ctx, tx); err != nil {
			return err
		}
		for _, t := range g.Tags {
			if err := exec("UPDATE tags SET revision=? WHERE id=?", t.Revision, t.ID); err != nil {
				return err
			}
		}
		for _, a := range g.Albums {
			rule, err := json.Marshal(a.Rule)
			if err != nil {
				return err
			}
			if err := exec(`INSERT INTO albums(id,parent_id,kind,name,description,rule,position,revision,deleted) VALUES(?,?,?,?,?,?,?,?,?)`, a.ID, a.Parent, a.Kind, a.Name, a.Description, string(rule), a.Position, a.Revision, a.Deleted); err != nil {
				return err
			}
		}
		for _, m := range g.Members {
			if err := exec("INSERT INTO album_photos(album_id,photo_id,position) VALUES(?,?,?)", m.Album, m.Photo, m.Position); err != nil {
				return err
			}
		}
		for _, a := range g.Albums {
			if err := exec("UPDATE albums SET revision=? WHERE id=?", a.Revision, a.ID); err != nil {
				return err
			}
		}
		for _, c := range g.Comments {
			if err := exec(`INSERT INTO comments(id,photo_id,origin_photo_id,version_id,source,readable,format,author,revision,deleted,created_at,updated_at)
VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, c.ID, c.Photo, c.Origin, c.Version, c.Source, c.Readable, c.Format, c.Author, c.Revision, c.Deleted, c.CreatedAt, c.UpdatedAt); err != nil {
				return err
			}
			if g.Options.IncludeHistory {
				if err := exec("DELETE FROM comment_revisions WHERE comment_id=?", c.ID); err != nil {
					return err
				}
			}
		}
		for _, h := range g.CommentHistory {
			if err := exec(`INSERT INTO comment_revisions(comment_id,revision,photo_id,version_id,source,format,author,deleted,updated_at)
VALUES(?,?,?,?,?,?,?,?,?)`, h.CommentID, h.Revision, h.Photo, h.Version, h.Source, h.Format, h.Author, h.Deleted, h.UpdatedAt); err != nil {
				return err
			}
		}
		for _, p := range g.People {
			if err := exec("INSERT INTO people(id,name,revision,deleted) VALUES(?,?,?,?)", p.ID, p.Name, p.Revision, p.Deleted); err != nil {
				return err
			}
		}
		for _, f := range g.Faces {
			// A stale marker cannot accidentally match a scanner's SHA-256 basis.
			revision := "portable-stale"
			if b, ok := options.Bindings[f.File]; ok && b.FreshFaceBasis {
				revision = b.SourceRevision
			}
			var person any
			if f.Person != "" {
				person = f.Person
			}
			if err := exec(`INSERT INTO faces(id,representation_id,file_id,source_revision,person_id,state,x,y,w,h,basis,provenance,revision,deleted)
VALUES(?,?,?,?,?,?,?,?,?,?,?,'{"kind":"portable-manual"}',?,?)`, f.ID, f.Representation, f.File, revision, person, f.State, f.Region.X, f.Region.Y, f.Region.W, f.Region.H, f.Basis, f.Revision, f.Deleted); err != nil {
				return err
			}
		}
		for _, p := range g.People {
			if err := exec("UPDATE people SET revision=? WHERE id=?", p.Revision, p.ID); err != nil {
				return err
			}
		}
		for _, p := range g.Pairs {
			reason := p.EndedReason
			if p.Active {
				reason = "invalidated"
			}
			// Active eligibility requires fresh separately authorized roots. Keep
			// the historical native relationship, never old access authority.
			if err := exec(`INSERT INTO raw_jpeg_pairs(id,raw_file_id,jpeg_file_id,source,active,revision,ended_reason,created_at) VALUES(?,?,?,?,0,?,?,?)`, p.ID, p.RawFile, p.JPEGFile, p.Source, p.Revision, reason, p.CreatedAt); err != nil {
				return err
			}
		}
		for _, c := range g.Counters.entries() {
			var high int64
			if err := tx.QueryRowContext(ctx, "SELECT max(coalesce((SELECT max(seq) FROM sqlite_sequence WHERE name=?),0),coalesce(max(id),0),?) FROM "+c.name, c.name, *c.value).Scan(&high); err != nil {
				return err
			}
			if err := exec("DELETE FROM sqlite_sequence WHERE name=?", c.name); err != nil {
				return err
			}
			if err := exec("INSERT INTO sqlite_sequence(name,seq) VALUES(?,?)", c.name, high); err != nil {
				return err
			}
		}
		if err := exec("UPDATE catalog_clock SET revision=max(revision,?)+1 WHERE singleton=1", g.CatalogRevision); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, "PRAGMA foreign_key_check")
		if err != nil {
			return err
		}
		bad := rows.Next()
		err = rows.Err()
		closeErr := rows.Close()
		if bad {
			return portableError("foreign-key check")
		}
		if err != nil {
			return err
		}
		return closeErr
	})
}

func portableFresh(ctx context.Context, tx *sql.Tx) error {
	var application, version int
	if err := tx.QueryRowContext(ctx, "PRAGMA application_id").Scan(&application); err != nil {
		return err
	}
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if application != applicationID || version != len(migrationNames) {
		return portableError("target identity or schema")
	}
	// Table names come only from the opened native schema, never an archive.
	rows, err := tx.QueryContext(ctx, "SELECT name FROM sqlite_schema WHERE type='table' AND name NOT LIKE 'sqlite_%' ORDER BY name")
	if err != nil {
		return err
	}
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return err
		}
		tables = append(tables, name)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, name := range tables {
		switch name {
		case "schema_migrations", "library_info", "catalog_clock", "owner_credentials", "principals", "map_provider", "ai_config", "root_preferences", "remote_policy", "scan_settings", "thumbnail_settings", "statistics_clock", "statistics_rebuild":
			continue
		}
		switch name {
		case "comment_search_data", "comment_search_config", "version_search_data", "version_search_config", "photo_search_data", "photo_search_config":
			continue
		}
		var count int64
		quoted := `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM "+quoted).Scan(&count); err != nil {
			return err
		}
		if count != 0 {
			return portableError("target is not empty")
		}
	}
	var dirty bool
	if err := tx.QueryRowContext(ctx, `SELECT
EXISTS(SELECT 1 FROM sqlite_sequence WHERE seq!=0)
OR EXISTS(SELECT 1 FROM owner_credentials WHERE password_hash!='' OR revision!=1)
OR EXISTS(SELECT 1 FROM principals WHERE id!=1 OR password_hash!='' OR revision!=1)
OR EXISTS(SELECT 1 FROM remote_policy WHERE max_age_seconds!=2592000 OR revision!=1)
OR EXISTS(SELECT 1 FROM scan_settings WHERE workers!=4 OR revision!=1)
OR EXISTS(SELECT 1 FROM thumbnail_settings WHERE fetch_workers!=64 OR generate_workers!=16 OR revision!=1)
OR EXISTS(SELECT 1 FROM library_info WHERE revision!=1 OR timezone!='UTC')
OR EXISTS(SELECT 1 FROM ai_config WHERE enabled!=0 OR recognition!=0 OR model!='' OR revision!=1)
OR EXISTS(SELECT 1 FROM root_preferences WHERE managed_root IS NOT NULL)
OR EXISTS(SELECT 1 FROM statistics_clock WHERE revision!=2)
OR EXISTS(SELECT 1 FROM statistics_rebuild WHERE generation!=0 OR state!='idle')
OR EXISTS(SELECT 1 FROM map_provider WHERE tiles!='' OR geocoder!='' OR attribution!='' OR tiles_enabled!=0 OR geocoder_enabled!=0 OR revision!=1)`).Scan(&dirty); err != nil {
		return err
	}
	if dirty {
		return portableError("target has identity state or published counters")
	}
	return nil
}
