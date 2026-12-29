package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/annotations"
	"github.com/otuschhoff/piclib/internal/geometry"
	"github.com/otuschhoff/piclib/internal/source"
)

type DriveComment struct {
	ID, Source, Format, Author string
	Deleted                    bool
	VersionScoped              bool
}
type DriveAlbum struct{ ID, Name, Description string }
type DriveFace struct {
	ID, Person, Name, State string
	Region                  geometry.Rect
}
type DriveTag struct{ ID, Label string }
type DriveMetadata struct {
	Comments                                         []DriveComment
	Albums                                           []DriveAlbum
	Faces                                            []DriveFace
	VersionTitle                                     *string
	Preferred                                        bool
	Role                                             string
	Position                                         int
	PreferredRepresentation                          bool
	SourcePhoto, SourceVersion, SourceRepresentation string
	Tags                                             *[]DriveTag
}

func (s *Store) DrivePerson(ctx context.Context, id string) (out Person, err error) {
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		if err := driveOwner(ctx, db); err != nil {
			return err
		}
		return db.QueryRowContext(ctx, "SELECT id,name,revision,deleted FROM people WHERE id=? AND deleted=0", id).Scan(&out.ID, &out.Name, &out.Revision, &out.Deleted)
	})
	return
}

// DriveMetadataIdentity preserves a selection's portable provenance identity
// when a received entity has a different native catalog identifier.
func (s *Store) DriveMetadataIdentity(ctx context.Context, namespace, kind, local string) (string, error) {
	if namespace == "" || local == "" || (kind != "comment" && kind != "album" && kind != "face" && kind != "person" && kind != "photo" && kind != "version" && kind != "representation" && kind != "tag") {
		return "", fmt.Errorf("%w: invalid drive metadata identity (kind=%q)", ErrInvariant, kind)
	}
	remote := local
	err := s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		if err := driveOwner(ctx, db); err != nil {
			return err
		}
		err := db.QueryRowContext(ctx, "SELECT remote_id FROM drive_metadata_entities WHERE namespace=? AND kind=? AND local_id=?", namespace, kind, local).Scan(&remote)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	})
	return remote, err
}

// DriveMetadataIdentities loads all portable identity mappings for a selection
// namespace in one read so large Preview/Apply runs avoid tens of thousands of
// per-entity SQLite queries.
func (s *Store) DriveMetadataIdentities(ctx context.Context, namespace string) (map[string]string, error) {
	if namespace == "" {
		return nil, fmt.Errorf("%w: drive metadata identities require a non-empty namespace", ErrInvariant)
	}
	out := map[string]string{}
	err := s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		if err := driveOwner(ctx, db); err != nil {
			return err
		}
		rows, err := db.QueryContext(ctx, "SELECT kind,local_id,remote_id FROM drive_metadata_entities WHERE namespace=?", namespace)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var kind, local, remote string
			if err := rows.Scan(&kind, &local, &remote); err != nil {
				return err
			}
			out[kind+"\x00"+local] = remote
		}
		return rows.Err()
	})
	return out, err
}

// MergeDriveMetadata is a validated, bounded native catalog merge, not a
// portable restore. Remote identifiers are namespaced; they convey no authority.
// The caller obtains fresh review and supplies the current catalog clock.
func (s *Store) MergeDriveMetadata(ctx context.Context, namespace string, file ID, expected int64, in DriveMetadata) error {
	if len(namespace) > 256 || namespace == "" || len(in.Comments) > 100 || len(in.Albums) > 100 || len(in.Faces) > 100 {
		return fmt.Errorf("%w: drive metadata merge exceeds limits (comments=%d, albums=%d, faces=%d)", ErrInvariant, len(in.Comments), len(in.Albums), len(in.Faces))
	}
	for _, c := range in.Comments {
		if c.ID == "" {
			return fmt.Errorf("%w: drive metadata comment missing ID", ErrInvariant)
		}
		if err := (CommentInput{Source: c.Source, Readable: c.Source, Format: c.Format, Author: c.Author}).Validate(); err != nil {
			return err
		}
	}
	for _, a := range in.Albums {
		if a.ID == "" {
			return fmt.Errorf("%w: drive metadata album missing ID", ErrInvariant)
		}
		if err := (Album{Kind: "manual", Name: a.Name, Description: a.Description}).Validate(); err != nil {
			return err
		}
	}
	for _, f := range in.Faces {
		if f.ID == "" || !text(f.Name, 128) || (f.State != "confirmed" && f.State != "unknown" && f.State != "ignored" && f.State != "not_face") {
			return fmt.Errorf("%w: drive metadata face has invalid ID, name or state %q", ErrInvariant, f.State)
		}
		if err := f.Region.Validate(); err != nil {
			return err
		}
	}
	if in.VersionTitle != nil && !text(*in.VersionTitle, 512) {
		return fmt.Errorf("%w: drive metadata version title exceeds 512 bytes or is invalid UTF-8", ErrInvariant)
	}
	if in.Role != "" && !validDriveRole(in.Role, in.Position) {
		return fmt.Errorf("%w: drive metadata invalid representation role %q or position %d", ErrInvariant, in.Role, in.Position)
	}
	for _, id := range []string{in.SourcePhoto, in.SourceVersion, in.SourceRepresentation} {
		if id != "" {
			if _, err := ParseID(id); err != nil {
				return fmt.Errorf("%w: drive metadata invalid source identity", ErrInvariant)
			}
		}
	}
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := driveOwner(ctx, tx); err != nil {
			return err
		}
		if err := checkClock(ctx, tx, expected); err != nil {
			return err
		}
		var photo, version, representation, root ID
		var rootRevision int64
		if err := tx.QueryRowContext(ctx, `SELECT p.id,v.id,r.id,f.root_id,a.revision FROM file_instances f JOIN representations r ON r.id=f.representation_id JOIN photo_versions v ON v.id=r.version_id JOIN photos p ON p.id=v.photo_id JOIN authorized_roots a ON a.root_id=f.root_id WHERE f.id=? AND f.status='present' AND p.deleted=0`, file).Scan(&photo, &version, &representation, &root, &rootRevision); err != nil {
			return err
		}
		if err := writeAuthority(ctx, tx, root, rootRevision); err != nil {
			return err
		}
		var tagBefore tagSnapshot
		var priorTags []ID
		if in.Tags != nil {
			var err error
			tagBefore, err = captureTagState(ctx, tx, nil, []ID{photo})
			if err != nil {
				return err
			}
			priorTags, err = tagPhotoIDs(ctx, tx, photo)
			if err != nil {
				return err
			}
			if err := mergeDriveTags(ctx, tx, namespace, photo, *in.Tags); err != nil {
				return err
			}
		}
		for _, entity := range []struct{ kind, remote, local string }{
			{"photo", in.SourcePhoto, string(photo)},
			{"version", in.SourceVersion, string(version)},
			{"representation", in.SourceRepresentation, string(representation)},
		} {
			if entity.remote == "" {
				continue
			}
			mapped, err := driveEntity(ctx, tx, namespace, entity.kind, entity.remote, entity.local)
			if err != nil {
				return err
			}
			if mapped != entity.local {
				return ErrConflict
			}
		}
		for _, c := range in.Comments {
			// Existing native IDs can only refer to this mapped photo. Otherwise
			// stable namespaced IDs make retry after a committed transaction safe.
			id, err := driveEntity(ctx, tx, namespace, "comment", c.ID, "")
			if err != nil {
				return err
			}
			if id == "" {
				id = uuid.NewSHA1(uuid.NameSpaceOID, []byte(namespace+":comment:"+c.ID)).String()
			}
			var existingPhoto ID
			err = tx.QueryRowContext(ctx, "SELECT photo_id FROM comments WHERE id=?", c.ID).Scan(&existingPhoto)
			if err == nil && existingPhoto == photo {
				id = c.ID
			} else if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			var boundPhoto ID
			boundErr := tx.QueryRowContext(ctx, "SELECT photo_id FROM comments WHERE id=?", id).Scan(&boundPhoto)
			if boundErr == nil && boundPhoto != photo {
				return ErrConflict
			}
			if boundErr != nil && !errors.Is(boundErr, sql.ErrNoRows) {
				return boundErr
			}
			var versionID any
			if c.VersionScoped {
				versionID = version
			}
			if boundErr == nil {
				var oldVersion sql.NullInt64
				if err := tx.QueryRowContext(ctx, "SELECT version_id FROM comments WHERE id=?", id).Scan(&oldVersion); err != nil {
					return err
				}
				if oldVersion.Valid != c.VersionScoped {
					return ErrConflict
				}
				if oldVersion.Valid {
					current, err := optionalID(oldVersion)
					if err != nil || current == nil || *current != version {
						return ErrConflict
					}
				}
			}
			var count int
			if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM comments WHERE photo_id=?", photo).Scan(&count); err != nil {
				return err
			}
			if count >= 500 && errors.Is(boundErr, sql.ErrNoRows) {
				return ErrBusy
			}
			_, readable, err := annotations.Render(c.Source, c.Format)
			if err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, `INSERT INTO comments(id,photo_id,origin_photo_id,version_id,source,readable,format,author,deleted) VALUES(?,?,?,?,?,?,?,?,?)
				ON CONFLICT(id) DO UPDATE SET source=excluded.source,readable=excluded.readable,format=excluded.format,author=excluded.author,deleted=excluded.deleted,revision=comments.revision+1,updated_at=strftime('%Y-%m-%dT%H:%M:%fZ','now')
				WHERE comments.photo_id=excluded.photo_id`, id, photo, photo, versionID, c.Source, readable, c.Format, c.Author, c.Deleted)
			if err != nil {
				return err
			}
			if _, err := driveEntity(ctx, tx, namespace, "comment", c.ID, id); err != nil {
				return err
			}
		}
		for _, a := range in.Albums {
			// Do not adopt a same-name unrelated album. The separate entity
			// ledger binds only albums previously created by this selection.
			local, err := driveEntity(ctx, tx, namespace, "album", a.ID, "")
			if err != nil {
				return err
			}
			if local == "" {
				candidate, parseErr := ParseID(a.ID)
				if parseErr == nil {
					var member bool
					if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM albums a JOIN album_photos p ON p.album_id=a.id WHERE a.id=? AND p.photo_id=? AND a.kind='manual' AND a.deleted=0)`, candidate, photo).Scan(&member); err != nil {
						return err
					}
					if member {
						local = string(candidate)
					}
				}
			}
			var id ID
			if local == "" {
				var count int
				if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM albums WHERE deleted=0").Scan(&count); err != nil {
					return err
				}
				if count >= 500 {
					return ErrBusy
				}
				id, err = allocate(ctx, tx, "albums", "INSERT INTO albums(kind,name,description,rule,position) VALUES('manual',?,?,'{}',0)", a.Name, a.Description)
			} else {
				id, err = ParseID(local)
				if err == nil {
					_, err = tx.ExecContext(ctx, "UPDATE albums SET name=?,description=?,revision=revision+1 WHERE id=? AND kind='manual' AND deleted=0", a.Name, a.Description, id)
				}
			}
			if err != nil {
				return err
			}
			if _, err := driveEntity(ctx, tx, namespace, "album", a.ID, string(id)); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO album_photos(album_id,photo_id,position) VALUES(?,?,0) ON CONFLICT(album_id,photo_id) DO NOTHING", id, photo); err != nil {
				return err
			}
		}
		if in.VersionTitle != nil {
			if _, err := tx.ExecContext(ctx, "UPDATE photo_versions SET title=?,revision=revision+1 WHERE id=? AND photo_id=?", *in.VersionTitle, version, photo); err != nil {
				return err
			}
			if in.Preferred {
				if _, err := tx.ExecContext(ctx, "UPDATE photos SET preferred_version_id=?,revision=revision+1 WHERE id=?", version, photo); err != nil {
					return err
				}
			}
			if in.Role != "" {
				if err := driveRepresentationRole(ctx, tx, file, in.Role, in.Position, in.PreferredRepresentation); err != nil {
					return err
				}
			}
		}
		before := PeopleSnapshot{}
		savedPeople := map[string]bool{}
		for _, f := range in.Faces {
			id, err := driveEntity(ctx, tx, namespace, "face", f.ID, "")
			if err != nil {
				return err
			}
			if id == "" {
				var existing ID
				err := tx.QueryRowContext(ctx, "SELECT representation_id FROM faces WHERE id=?", f.ID).Scan(&existing)
				if err == nil && existing == representation {
					id = f.ID
				} else if err != nil && !errors.Is(err, sql.ErrNoRows) {
					return err
				} else {
					id = uuid.NewSHA1(uuid.NameSpaceOID, []byte(namespace+":face:"+f.ID)).String()
				}
			}
			var person any
			if f.State == "confirmed" {
				if strings.TrimSpace(f.Name) == "" {
					return fmt.Errorf("%w: confirmed drive metadata face requires a non-empty person name", ErrInvariant)
				}
				pid, err := driveEntity(ctx, tx, namespace, "person", f.Person, "")
				if err != nil {
					return err
				}
				if pid == "" && id == f.ID {
					var original sql.NullString
					err := tx.QueryRowContext(ctx, "SELECT person_id FROM faces WHERE id=? AND representation_id=?", id, representation).Scan(&original)
					if err != nil && !errors.Is(err, sql.ErrNoRows) {
						return err
					}
					if original.Valid && original.String == f.Person {
						pid = f.Person
					}
				}
				if pid == "" {
					pid = uuid.NewSHA1(uuid.NameSpaceOID, []byte(namespace+":person:"+f.Person)).String()
				}
				var exists bool
				if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM people WHERE id=?)", pid).Scan(&exists); err != nil {
					return err
				}
				if !exists {
					before.CreatedPeople = append(before.CreatedPeople, pid)
				} else if !savedPeople[pid] {
					prior, err := readPerson(ctx, tx, pid)
					if err != nil {
						return err
					}
					before.People = append(before.People, prior)
				}
				savedPeople[pid] = true
				if _, err := tx.ExecContext(ctx, "INSERT INTO people(id,name) VALUES(?,?) ON CONFLICT(id) DO UPDATE SET name=excluded.name,revision=people.revision+1 WHERE people.deleted=0", pid, f.Name); err != nil {
					return err
				}
				person = pid
				if _, err := driveEntity(ctx, tx, namespace, "person", f.Person, pid); err != nil {
					return err
				}
			}
			var exists bool
			if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM faces WHERE id=?)", id).Scan(&exists); err != nil {
				return err
			}
			if exists {
				old, err := scanFace(tx.QueryRowContext(ctx, "SELECT "+faceColumns+" FROM faces f WHERE f.id=?", id))
				if err != nil {
					return err
				}
				if old.Representation != representation {
					return ErrConflict
				}
				before.Faces = append(before.Faces, old)
			} else {
				before.CreatedFaces = append(before.CreatedFaces, id)
			}
			provenance, _ := json.Marshal(map[string]string{"source": "drive-sync", "namespace": namespace, "geometry": "unverified-stale"})
			// An all-zero source revision intentionally leaves imported geometry
			// stale until separately verified against a fresh native basis.
			_, err = tx.ExecContext(ctx, `INSERT INTO faces(id,representation_id,file_id,source_revision,person_id,state,x,y,w,h,basis,provenance) VALUES(?,?,?,?,?,?,?,?,?,?,'upright_full',?)
				ON CONFLICT(id) DO UPDATE SET person_id=excluded.person_id,state=excluded.state,x=excluded.x,y=excluded.y,w=excluded.w,h=excluded.h,provenance=excluded.provenance,source_revision=excluded.source_revision,revision=faces.revision+1`, id, representation, file, strings.Repeat("0", 64), person, f.State, f.Region.X, f.Region.Y, f.Region.W, f.Region.H, string(provenance))
			if err != nil {
				return err
			}
			if _, err := driveEntity(ctx, tx, namespace, "face", f.ID, id); err != nil {
				return err
			}
		}
		if len(in.Faces) > 0 {
			if _, err := savePeopleHistory(ctx, tx, "drive-import", before); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, "UPDATE photos SET revision=revision+1 WHERE id=?", photo); err != nil {
			return err
		}
		if in.Tags != nil {
			return recordMetadataTagHistory(ctx, tx, photo, tagBefore, priorTags, "replace")
		}
		return nil
	})
}
func driveEntity(ctx context.Context, tx *sql.Tx, namespace, kind, remote, local string) (string, error) {
	var id string
	err := tx.QueryRowContext(ctx, "SELECT local_id FROM drive_metadata_entities WHERE namespace=? AND kind=? AND remote_id=?", namespace, kind, remote).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	if local == "" {
		return "", nil
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO drive_metadata_entities VALUES(?,?,?,?)", namespace, kind, remote, local)
	return local, err
}

// CommitDriveMove follows an exclusive verified native recovery rename. The
// durable sync plan retains both names and the signature before touching bytes.
func (s *Store) CommitDriveMove(ctx context.Context, root ID, rootRevision int64, file ID, fileRevision int64, from, to, hash string, sig source.Signature, recovery bool) error {
	if source.Relative(from) != nil || source.Relative(to) != nil || !canonicalHash(hash) {
		return fmt.Errorf("%w: drive move requires safe relative paths and a canonical SHA-256 hash", ErrInvariant)
	}
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := driveOwner(ctx, tx); err != nil {
			return err
		}
		if err := writeAuthority(ctx, tx, root, rootRevision); err != nil {
			return err
		}
		var status, path string
		var revision int64
		if err := tx.QueryRowContext(ctx, "SELECT relative_path,status,revision FROM file_instances WHERE id=? AND root_id=?", file, root).Scan(&path, &status, &revision); err != nil {
			return err
		}
		if path == to && (status == "retired") == recovery {
			return nil
		}
		if path != from || revision != fileRevision || status != "present" {
			return ErrConflict
		}
		key, err := rootPathKey(ctx, tx, root, to)
		if err != nil {
			return err
		}
		status = "present"
		if recovery {
			status = "retired"
		}
		if err := changed(tx.ExecContext(ctx, "UPDATE file_instances SET relative_path=?,path_key=?,status=?,revision=revision+1 WHERE id=? AND revision=?", to, key, status, file, fileRevision)); err != nil {
			return err
		}
		encoded, err := json.Marshal(sig)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "UPDATE file_observations SET signature=?,sha256=? WHERE file_id=?", string(encoded), hash, file)
		return err
	})
}
