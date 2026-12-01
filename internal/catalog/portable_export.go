package catalog

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
)

func portableDigest(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }

// ExportPortable reads one consistent catalog snapshot. It never opens source
// files: the caller separately verifies/copies payload candidates and records
// missing resources. Native catalogs only; Apple migration state is not exported.
func (s *Store) ExportPortable(ctx context.Context, options PortableExportOptions) (*PortableGraph, error) {
	if err := options.validate(); err != nil {
		return nil, err
	}
	g := &PortableGraph{Version: PortableVersion, SchemaVersion: len(migrationNames), Options: options}
	omitted := map[string]bool{
		"raw extraction and opaque source snapshots":            true,
		"metadata synchronization baselines":                    true,
		"original date text and raw provenance references":      true,
		"opaque undo and grouping history":                      true,
		"source paths and original filesystem observations":     true,
		"authentication jobs authorities sessions and AI state": true,
		"vectors similarity evidence and caches":                true,
		"external Apple migration objects and acceptance":       true,
	}
	if !options.IncludeComments {
		omitted["comments and comment history"] = true
	}
	if options.IncludeComments && !options.IncludeHistory {
		omitted["older comment revisions"] = true
	}
	if !options.IncludeLocation {
		omitted["location metadata"] = true
	}
	if !options.IncludePeople {
		omitted["people and face geometry"] = true
	}
	if !options.IncludeAlbums {
		omitted["albums and album memberships"] = true
	} else {
		omitted["nonselected album memberships"] = true
	}
	if !options.IncludeRelationships {
		omitted["native source relationships"] = true
	}
	if !options.IncludeTags {
		omitted["tag labels identities aliases and history"] = true
	}
	if options.IncludeTags && !options.IncludeHistory {
		omitted["tag recovery history"] = true
	}
	err := s.read(ctx, func(ctx context.Context, db *sql.DB) (result error) {
		tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return err
		}
		defer func() { result = errors.Join(result, rollback(tx)) }()
		if err := requirePhotoAccess(ctx, tx, options.Photos...); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, "SELECT uuid,timezone,revision,(SELECT revision FROM catalog_clock WHERE singleton=1) FROM library_info WHERE singleton=1").Scan(&g.LibraryUUID, &g.Timezone, &g.LibraryRevision, &g.CatalogRevision); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&g.SchemaVersion); err != nil {
			return err
		}
		for _, c := range g.Counters.entries() {
			// Table names are compile-time catalog namespaces, never archive SQL.
			if err := tx.QueryRowContext(ctx, "SELECT max(coalesce((SELECT max(seq) FROM sqlite_sequence WHERE name=?),0),coalesce(max(id),0)) FROM "+c.name, c.name).Scan(c.value); err != nil {
				return err
			}
		}
		nodes := 0
		optionBytes, _ := json.Marshal(options)
		budget := portableExportBudget{used: 4096 + len(optionBytes)}
		query := func(statement string, args []any, scan func(*sql.Rows) error) error {
			rows, err := tx.QueryContext(ctx, statement+" LIMIT 20001", args...)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				nodes++
				if nodes > PortableMaxNodes {
					return portableError("node budget")
				}
				if err := scan(rows); err != nil {
					return err
				}
				if err := budget.account(g); err != nil {
					return err
				}
			}
			return rows.Err()
		}
		params := make([]string, len(options.Photos))
		args := make([]any, len(options.Photos))
		for i, id := range options.Photos {
			params[i] = "?"
			args[i] = id
		}
		in := "(" + strings.Join(params, ",") + ")"
		var reserved bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM migration_objects WHERE state='reserved' AND
(photo_id IN `+in+` OR version_id IN (SELECT id FROM photo_versions WHERE photo_id IN `+in+`)))`, append(append([]any{}, args...), args...)...).Scan(&reserved); err != nil {
			return err
		}
		if reserved {
			return portableError("pending external migration resources are unsupported")
		}
		photoWhere := " WHERE id IN " + in + " OR id IN (SELECT alias_id FROM photo_id_aliases WHERE photo_id IN " + in + ")"
		photoArgs := append(append([]any{}, args...), args...)
		err = query("SELECT id,description,preferred_version_id,revision,deleted,created_at,next_version_number,private FROM photos"+photoWhere+" ORDER BY id", photoArgs, func(r *sql.Rows) error {
			var p PortablePhoto
			var preferred sql.NullInt64
			if err := r.Scan(&p.ID, &p.Description, &preferred, &p.Revision, &p.Deleted, &p.CreatedAt, &p.NextVersionNumber, &p.Private); err != nil {
				return err
			}
			var err error
			p.PreferredVersion, err = optionalID(preferred)
			if err != nil {
				return err
			}
			g.Photos = append(g.Photos, p)
			return nil
		})
		if err != nil {
			return err
		}
		err = query("SELECT alias_id,photo_id FROM photo_id_aliases WHERE photo_id IN "+in+" ORDER BY alias_id", args, func(r *sql.Rows) error {
			var a PortableAlias
			if err := r.Scan(&a.Alias, &a.Photo); err != nil {
				return err
			}
			g.Aliases = append(g.Aliases, a)
			return nil
		})
		if err != nil {
			return err
		}
		err = query("SELECT id,photo_id,number,title,preferred_representation_id,revision,position FROM photo_versions WHERE photo_id IN "+in+" ORDER BY id", args, func(r *sql.Rows) error {
			var v PortableVersionRecord
			var preferred sql.NullInt64
			if err := r.Scan(&v.ID, &v.PhotoID, &v.Number, &v.Title, &preferred, &v.Revision, &v.Position); err != nil {
				return err
			}
			var err error
			v.PreferredRepresentation, err = optionalID(preferred)
			if err != nil {
				return err
			}
			g.Versions = append(g.Versions, v)
			return nil
		})
		if err != nil {
			return err
		}
		err = query("SELECT r.id,r.version_id,r.role,r.format,r.width,r.height,r.revision FROM representations r JOIN photo_versions v ON v.id=r.version_id WHERE v.photo_id IN "+in+" ORDER BY r.id", args, func(rows *sql.Rows) error {
			var r Representation
			if err := rows.Scan(&r.ID, &r.VersionID, &r.Role, &r.Format, &r.Width, &r.Height, &r.Revision); err != nil {
				return err
			}
			g.Representations = append(g.Representations, r)
			return nil
		})
		if err != nil {
			return err
		}
		payload := map[ID]bool{}
		for _, v := range options.Versions {
			payload[v] = true
		}
		for _, v := range g.Versions {
			if options.PayloadScope == PortableAllVersions {
				payload[v.ID] = true
			}
		}
		if options.PayloadScope == PortablePreferredVersions {
			for _, p := range g.Photos {
				if p.PreferredVersion != nil {
					payload[*p.PreferredVersion] = true
				}
			}
		}
		rootIDs := map[ID]bool{}
		err = query(`SELECT f.id,f.representation_id,f.root_id,f.status,f.size_bytes,f.revision,coalesce(o.sha256,''),r.format,r.version_id
FROM file_instances f JOIN representations r ON r.id=f.representation_id JOIN photo_versions v ON v.id=r.version_id
LEFT JOIN file_observations o ON o.file_id=f.id WHERE v.photo_id IN `+in+" ORDER BY f.id", args, func(r *sql.Rows) error {
			var f PortableFile
			var status, format string
			var version ID
			if err := r.Scan(&f.ID, &f.RepresentationID, &f.RootID, &status, &f.SizeBytes, &f.Revision, &f.SHA256, &format, &version); err != nil {
				return err
			}
			f.DisplayName = "File " + string(f.ID) + "." + format
			f.PayloadName = portablePayloadName(f.ID, format)
			if !payload[version] {
				f.Missing = "excluded"
			} else if status != "present" {
				f.Missing = "unavailable"
			} else {
				f.Payload = true
			}
			g.Files = append(g.Files, f)
			rootIDs[f.RootID] = true
			return nil
		})
		if err != nil {
			return err
		}
		for id := range rootIDs {
			g.Roots = append(g.Roots, PortableRoot{ID: id, Name: "Root " + string(id)})
		}
		sort.Slice(g.Roots, func(i, j int) bool { a, _ := g.Roots[i].ID.Int64(); b, _ := g.Roots[j].ID.Int64(); return a < b })
		err = query(`SELECT id,photo_id,version_id,representation_id,field,value_json,source_kind,source_ref,source_revision,confidence,accepted,created_at
FROM metadata_values WHERE photo_id IN `+in+" ORDER BY id", args, func(r *sql.Rows) error {
			var m Metadata
			var version, rep sql.NullInt64
			var value string
			if err := r.Scan(&m.ID, &m.Subject.Photo, &version, &rep, &m.Field, &value, &m.SourceKind, &m.SourceRef, &m.SourceRevision, &m.Confidence, &m.Accepted, &m.CreatedAt); err != nil {
				return err
			}
			var err error
			m.Subject.Version, err = optionalID(version)
			if err != nil {
				return err
			}
			m.Subject.Representation, err = optionalID(rep)
			if err != nil {
				return err
			}
			m.Value = json.RawMessage(value)
			if m.Field == "capture_date" && string(m.Value) != "null" {
				var d DateInput
				decoder := json.NewDecoder(strings.NewReader(value))
				decoder.DisallowUnknownFields()
				if decoder.Decode(&d) == nil {
					d.Original = d.Local
					m.Value, _ = json.Marshal(d)
				}
			}
			if !portableMetadataValue(m, options.IncludeLocation, options.IncludeTags) {
				omitted["unrecognized or privacy-sensitive metadata fields"] = true
				return nil
			}
			if m.SourceRef != overrideRef && !(strings.HasPrefix(m.SourceRef, "portable:provenance:") && canonicalHash(strings.TrimPrefix(m.SourceRef, "portable:provenance:"))) {
				m.SourceRef = "portable:provenance:" + portableDigest(m.SourceRef)
			}
			if portableMarkdownDescription(m) {
				revision := strings.TrimPrefix(m.SourceRevision, descriptionMarkdownRevision)
				if !canonicalHash(revision) {
					m.SourceRevision = descriptionMarkdownRevision + portableDigest(revision)
				}
			} else if !canonicalHash(m.SourceRevision) {
				m.SourceRevision = portableDigest(m.SourceRevision)
			}
			g.Metadata = append(g.Metadata, PortableMetadata{m})
			return nil
		})
		if err != nil {
			return err
		}
		if options.IncludeTags {
			if err := exportPortableTags(ctx, tx, g); err != nil {
				return err
			}
			if err := budget.account(g); err != nil {
				return err
			}
		}
		if options.IncludeAlbums {
			// Albums include the complete bounded tree; membership is selection-only.
			err = query("SELECT "+albumColumns+" FROM albums ORDER BY id", nil, func(r *sql.Rows) error {
				a, err := scanAlbum(r)
				if err != nil {
					return err
				}
				g.Albums = append(g.Albums, a)
				return nil
			})
			if err != nil {
				return err
			}
			err = query("SELECT album_id,photo_id,position FROM album_photos WHERE photo_id IN "+in+" ORDER BY album_id,position,photo_id", args, func(r *sql.Rows) error {
				var m PortableAlbumMember
				if err := r.Scan(&m.Album, &m.Photo, &m.Position); err != nil {
					return err
				}
				g.Members = append(g.Members, m)
				return nil
			})
			if err != nil {
				return err
			}
		}
		if options.IncludeComments {
			photoSet := map[ID]bool{}
			for _, p := range g.Photos {
				photoSet[p.ID] = true
			}
			err = query("SELECT "+commentColumns+" FROM comments WHERE photo_id IN "+in+" ORDER BY id", args, func(r *sql.Rows) error {
				c, err := scanComment(r)
				if err != nil {
					return err
				}
				if !photoSet[c.Origin] {
					omitted["comments with unselected foreign origins"] = true
					return nil
				}
				g.Comments = append(g.Comments, c)
				return nil
			})
			if err != nil {
				return err
			}
			if options.IncludeHistory {
				commentSet := map[string]bool{}
				for _, c := range g.Comments {
					commentSet[c.ID] = true
				}
				versionSet := map[ID]bool{}
				for _, v := range g.Versions {
					versionSet[v.ID] = true
				}
				err = query(`SELECT comment_id,revision,photo_id,version_id,source,format,author,deleted,updated_at FROM comment_revisions WHERE comment_id IN (SELECT id FROM comments WHERE photo_id IN `+in+") ORDER BY comment_id,revision", args, func(r *sql.Rows) error {
					var h PortableCommentRevision
					var version sql.NullInt64
					if err := r.Scan(&h.CommentID, &h.Revision, &h.Photo, &version, &h.Source, &h.Format, &h.Author, &h.Deleted, &h.UpdatedAt); err != nil {
						return err
					}
					if !commentSet[h.CommentID] || !photoSet[h.Photo] {
						omitted["comment revisions outside selected graph"] = true
						return nil
					}
					var err error
					h.Version, err = optionalID(version)
					if err != nil {
						return err
					}
					if h.Version != nil && !versionSet[*h.Version] {
						omitted["comment revisions outside selected graph"] = true
						return nil
					}
					g.CommentHistory = append(g.CommentHistory, h)
					return nil
				})
				if err != nil {
					return err
				}
			}
		}
		if options.IncludePeople {
			omitted["AI-derived faces and opaque people history"] = true
			err = query(`SELECT `+faceColumns+` FROM faces f JOIN representations r ON r.id=f.representation_id JOIN photo_versions v ON v.id=r.version_id
WHERE v.photo_id IN `+in+" AND NOT EXISTS(SELECT 1 FROM ai_faces a WHERE a.face_id=f.id) ORDER BY f.id", args, func(r *sql.Rows) error {
				f, err := scanFace(r)
				if err != nil {
					return err
				}
				g.Faces = append(g.Faces, PortableFace{ID: f.ID, Representation: f.Representation, File: f.File, Person: f.Person, State: f.State, Region: f.Region, Basis: f.Basis, Revision: f.Revision, Deleted: f.Deleted})
				return nil
			})
			if err != nil {
				return err
			}
			personIDs := map[string]bool{}
			for _, f := range g.Faces {
				if f.Person != "" {
					personIDs[f.Person] = true
				}
			}
			for id := range personIDs {
				p, err := readPerson(ctx, tx, id)
				if err != nil {
					return err
				}
				g.People = append(g.People, PortablePerson{ID: p.ID, Name: p.Name, Revision: p.Revision, Deleted: p.Deleted})
			}
			sort.Slice(g.People, func(i, j int) bool { return g.People[i].ID < g.People[j].ID })
		}
		if options.IncludeRelationships {
			fileSet := map[ID]bool{}
			for _, f := range g.Files {
				fileSet[f.ID] = true
			}
			err = query(`SELECT id,raw_file_id,jpeg_file_id,source,active,revision,ended_reason,created_at FROM raw_jpeg_pairs
WHERE raw_file_id IN (SELECT f.id FROM file_instances f JOIN representations r ON r.id=f.representation_id JOIN photo_versions v ON v.id=r.version_id WHERE v.photo_id IN `+in+") ORDER BY id", args, func(r *sql.Rows) error {
				var p PortablePair
				if err := r.Scan(&p.ID, &p.RawFile, &p.JPEGFile, &p.Source, &p.Active, &p.Revision, &p.EndedReason, &p.CreatedAt); err != nil {
					return err
				}
				if !fileSet[p.JPEGFile] {
					omitted["native pair edges outside selection"] = true
					return nil
				}
				g.Pairs = append(g.Pairs, p)
				return nil
			})
			if err != nil {
				return err
			}
			if len(g.Pairs) > 0 {
				omitted["active pair eligibility must be reverified after restore"] = true
			}
		}
		for omission := range omitted {
			g.Omissions = append(g.Omissions, omission)
		}
		sort.Strings(g.Omissions)
		if err := budget.account(g); err != nil {
			return err
		}
		if err := g.Validate(); err != nil {
			return err
		}

		return tx.Commit()
	})
	if err != nil {
		return nil, err
	}
	return g, nil
}

type portableExportBudget struct {
	used int
	seen [18]int
}

func portableSliceBudget[T any](values []T, seen *int, used *int) error {
	for *seen < len(values) {
		data, err := json.Marshal(values[*seen])
		if err != nil {
			return err
		}
		if len(data)+1 > PortableMaxBytes-*used {
			return portableError("byte budget")
		}
		*used += len(data) + 1
		*seen = *seen + 1
	}
	return nil
}

func (b *portableExportBudget) account(g *PortableGraph) error {
	for _, err := range []error{
		portableSliceBudget(g.Photos, &b.seen[0], &b.used),
		portableSliceBudget(g.Versions, &b.seen[1], &b.used),
		portableSliceBudget(g.Representations, &b.seen[2], &b.used),
		portableSliceBudget(g.Roots, &b.seen[3], &b.used),
		portableSliceBudget(g.Files, &b.seen[4], &b.used),
		portableSliceBudget(g.Aliases, &b.seen[5], &b.used),
		portableSliceBudget(g.Metadata, &b.seen[6], &b.used),
		portableSliceBudget(g.Albums, &b.seen[7], &b.used),
		portableSliceBudget(g.Members, &b.seen[8], &b.used),
		portableSliceBudget(g.Comments, &b.seen[9], &b.used),
		portableSliceBudget(g.CommentHistory, &b.seen[10], &b.used),
		portableSliceBudget(g.People, &b.seen[11], &b.used),
		portableSliceBudget(g.Faces, &b.seen[12], &b.used),
		portableSliceBudget(g.Pairs, &b.seen[13], &b.used),
		portableSliceBudget(g.Omissions, &b.seen[14], &b.used),
		portableSliceBudget(g.Tags, &b.seen[15], &b.used),
		portableSliceBudget(g.TagAliases, &b.seen[16], &b.used),
		portableSliceBudget(g.TagHistory, &b.seen[17], &b.used),
	} {
		if err != nil {
			return err
		}
	}
	return nil
}
