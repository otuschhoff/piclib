package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
)

type Edition struct {
	Version
	Position int
	File     *ID
}
type GroupHistory struct {
	ID, Photo       ID
	Kind, CreatedAt string
	AfterRevision   int64
	Undone          bool
}
type VersionView struct {
	Photo           Photo
	Editions        []Edition
	CatalogRevision int64
	History         []GroupHistory
}

const editionColumns = `v.id,v.photo_id,v.number,v.title,v.preferred_representation_id,v.revision,v.position,
(SELECT f.id FROM file_instances f JOIN representations r ON r.id=f.representation_id
 JOIN file_observations o ON o.file_id=f.id WHERE r.version_id=v.id AND f.status!='retired'
 ORDER BY (r.id=v.preferred_representation_id) DESC,(f.status='present') DESC,f.id LIMIT 1)`

func scanEdition(row scanner) (v Edition, err error) {
	var pref, file sql.NullInt64
	err = row.Scan(&v.ID, &v.PhotoID, &v.Number, &v.Title, &pref, &v.Revision, &v.Position, &file)
	if err != nil {
		return
	}
	v.PreferredRepresentation, err = optionalID(pref)
	if err == nil {
		v.File, err = optionalID(file)
	}
	return
}
func readPhoto(ctx context.Context, tx *sql.Tx, id ID) (p Photo, err error) {
	if err = requirePhotoAccess(ctx, tx, id); err != nil {
		return
	}
	var pref sql.NullInt64
	err = tx.QueryRowContext(ctx, "SELECT id,description,preferred_version_id,revision,deleted,private FROM photos WHERE id=? AND deleted=0", id).Scan(&p.ID, &p.Description, &pref, &p.Revision, &p.Deleted, &p.Private)
	if err == nil {
		p.PreferredVersion, err = optionalID(pref)
	}
	return
}
func readEditions(ctx context.Context, tx *sql.Tx, photo ID) (out []Edition, err error) {
	out = []Edition{}
	rows, err := tx.QueryContext(ctx, "SELECT "+editionColumns+" FROM migration_visible_versions v WHERE v.photo_id=? ORDER BY v.position,v.number,v.id LIMIT 201", photo)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		v, err := scanEdition(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	if len(out) > 200 {
		return nil, fmt.Errorf("%w: version action limit is 200 editions", ErrInvariant)
	}
	return out, rows.Err()
}
func (s *Store) Versions(ctx context.Context, photo ID) (out VersionView, err error) {
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) (result error) {
		tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return err
		}
		defer func() { result = errors.Join(result, rollback(tx)) }()
		out.Photo, err = readPhoto(ctx, tx, photo)
		if err != nil {
			return err
		}
		out.Editions, err = readEditions(ctx, tx, photo)
		if err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, "SELECT revision FROM catalog_clock").Scan(&out.CatalogRevision); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, "SELECT id,photo_id,kind,created_at,after_revision,undone FROM photo_group_history WHERE photo_id=? OR id IN (SELECT group_id FROM photo_group_versions WHERE photo_id=?) ORDER BY id DESC LIMIT 20", photo, photo)
		if err != nil {
			return err
		}
		out.History = []GroupHistory{}
		for rows.Next() {
			var h GroupHistory
			if err := rows.Scan(&h.ID, &h.Photo, &h.Kind, &h.CreatedAt, &h.AfterRevision, &h.Undone); err != nil {
				return errors.Join(err, rows.Close())
			}
			out.History = append(out.History, h)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		return tx.Commit()
	})
	return
}
func (s *Store) EditVersion(ctx context.Context, photo, version ID, expected int64, title string, preferred bool, order []ID) error {
	if !text(title, 512) {
		return fmt.Errorf("%w: version title exceeds 512 bytes", ErrInvariant)
	}
	if len(order) > 0 {
		if err := validIDs(order, 200); err != nil {
			return err
		}
	}
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requirePhotoAccess(ctx, tx, photo); err != nil {
			return err
		}
		if err := changed(tx.ExecContext(ctx, "UPDATE photos SET revision=revision+1 WHERE id=? AND revision=? AND deleted=0", photo, expected)); err != nil {
			return err
		}
		var prior string
		if err := tx.QueryRowContext(ctx, "SELECT title FROM migration_visible_versions WHERE id=? AND photo_id=?", version, photo).Scan(&prior); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrConflict
			}
			return err
		}
		if err := changed(tx.ExecContext(ctx, "UPDATE photo_versions SET title=?,revision=revision+1 WHERE id=? AND photo_id=? AND id IN (SELECT id FROM migration_visible_versions)", title, version, photo)); err != nil {
			return err
		}
		if preferred {
			if _, err := tx.ExecContext(ctx, "UPDATE photos SET preferred_version_id=? WHERE id=?", version, photo); err != nil {
				return err
			}
		}
		if len(order) > 0 {
			var count int
			if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM migration_visible_versions WHERE photo_id=?", photo).Scan(&count); err != nil {
				return err
			}
			if count != len(order) {
				return ErrConflict
			}
			for i, id := range order {
				if err := changed(tx.ExecContext(ctx, "UPDATE photo_versions SET position=?,revision=revision+1 WHERE id=? AND photo_id=? AND id IN (SELECT id FROM migration_visible_versions)", i+1, id, photo)); err != nil {
					return err
				}
			}
		}
		return recordTitleChange(ctx, tx, photo, version, expected+1, prior, title)
	})
}

type GroupInput struct {
	Photos                             []ID
	Retained, Preferred, MetadataPhoto ID
	Order                              []ID
	Titles                             map[ID]string
	ExpectedCatalogRevision            int64
	Confirm                            bool
}
type GroupPreview struct {
	Photos                          []Photo
	Editions                        []Edition
	Comments, Metadata, Memberships int
	CatalogRevision                 int64
}
type commentOwner struct {
	ID    string
	Photo ID
}
type metadataOwner struct {
	ID       int64
	Photo    ID
	Version  *ID
	Ref      string
	Accepted bool
}
type membership struct {
	Album, Photo ID
	Position     int
}
type alias struct{ ID, Photo ID }
type groupSnapshot struct {
	Photos            []Photo
	Editions          []Edition
	Comments          []commentOwner
	Metadata          []metadataOwner
	Memberships       []membership
	Aliases           []alias
	TagAssignments    []tagPhotoLabels
	AddedTagOverrides []int64
	Created           ID     `json:",omitempty"`
	Restored          *Photo `json:",omitempty"`
}
type tagPhotoLabels struct {
	Photo  ID
	Labels []string
}
type GroupResult struct {
	ID, Photo       ID
	CatalogRevision int64
}

func idsClause(ids []ID) (string, []any) {
	marks := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		marks[i] = "?"
		args[i] = id
	}
	return "(" + strings.Join(marks, ",") + ")", args
}
func captureGroup(ctx context.Context, tx *sql.Tx, ids []ID) (out groupSnapshot, err error) {
	for _, id := range ids {
		p, err := readPhoto(ctx, tx, id)
		if err != nil {
			return out, err
		}
		out.Photos = append(out.Photos, p)
		labels, err := effectiveTagLabels(ctx, tx, id)
		if err != nil {
			return out, err
		}
		out.TagAssignments = append(out.TagAssignments, tagPhotoLabels{id, labels})
		v, err := readEditions(ctx, tx, id)
		if err != nil {
			return out, err
		}
		out.Editions = append(out.Editions, v...)
	}
	if len(out.Editions) > 200 {
		return out, fmt.Errorf("%w: group exceeds 200 editions", ErrInvariant)
	}
	clause, args := idsClause(ids)
	rows, err := tx.QueryContext(ctx, "SELECT id,photo_id FROM comments WHERE photo_id IN "+clause+" LIMIT 10001", args...)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var c commentOwner
		if err := rows.Scan(&c.ID, &c.Photo); err != nil {
			return out, errors.Join(err, rows.Close())
		}
		out.Comments = append(out.Comments, c)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return out, err
	}
	rows, err = tx.QueryContext(ctx, "SELECT id,photo_id,version_id,source_ref,accepted FROM metadata_values WHERE photo_id IN "+clause+" LIMIT 10001", args...)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var m metadataOwner
		var version sql.NullInt64
		if err := rows.Scan(&m.ID, &m.Photo, &version, &m.Ref, &m.Accepted); err != nil {
			return out, errors.Join(err, rows.Close())
		}
		m.Version, err = optionalID(version)
		if err != nil {
			return out, errors.Join(err, rows.Close())
		}
		out.Metadata = append(out.Metadata, m)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return out, err
	}
	rows, err = tx.QueryContext(ctx, "SELECT album_id,photo_id,position FROM album_photos WHERE photo_id IN "+clause+" LIMIT 10001", args...)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var m membership
		if err := rows.Scan(&m.Album, &m.Photo, &m.Position); err != nil {
			return out, errors.Join(err, rows.Close())
		}
		out.Memberships = append(out.Memberships, m)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return out, err
	}
	rows, err = tx.QueryContext(ctx, "SELECT alias_id,photo_id FROM photo_id_aliases WHERE photo_id IN "+clause+" LIMIT 10001", args...)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var a alias
		if err := rows.Scan(&a.ID, &a.Photo); err != nil {
			return out, errors.Join(err, rows.Close())
		}
		out.Aliases = append(out.Aliases, a)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return out, err
	}
	if len(out.Comments) > 500 || len(out.Metadata) > 10000 || len(out.Memberships) > 10000 || len(out.Aliases) > 10000 {
		return out, fmt.Errorf("%w: group exceeds 10000 annotations, memberships or aliases", ErrInvariant)
	}
	return out, nil
}
func prepareGroup(ctx context.Context, tx *sql.Tx, in GroupInput) (snap groupSnapshot, out GroupPreview, err error) {
	if err = validIDs(in.Photos, 20); err != nil {
		return
	}
	if len(in.Photos) < 2 {
		err = fmt.Errorf("%w: select at least two independent photos", ErrInvariant)
		return
	}
	snap, err = captureGroup(ctx, tx, in.Photos)
	if err != nil {
		return
	}
	retained, metadata := false, false
	var next int64
	for _, p := range snap.Photos {
		if p.ID == in.Retained {
			retained = true
		}
		if p.ID == in.MetadataPhoto {
			metadata = true
		}
	}
	if !retained || !metadata {
		err = fmt.Errorf("%w: choose retained identity and photo-level metadata source from selection", ErrInvariant)
		return
	}
	if err = tx.QueryRowContext(ctx, "SELECT next_version_number FROM photos WHERE id=?", in.Retained).Scan(&next); err != nil {
		return
	}
	if next > math.MaxInt32-200 {
		err = fmt.Errorf("%w: version number namespace exhausted", ErrInvariant)
		return
	}
	editions := append([]Edition(nil), snap.Editions...)
	preferred := false
	for i := range editions {
		if editions[i].ID == in.Preferred {
			preferred = true
		}
		if editions[i].PhotoID != in.Retained {
			editions[i].Number = int(next)
			next++
		}
		if title, ok := in.Titles[editions[i].ID]; ok {
			if !text(title, 512) {
				err = fmt.Errorf("%w: version title exceeds 512 bytes", ErrInvariant)
				return
			}
			editions[i].Title = title
		}
	}
	if !preferred {
		err = fmt.Errorf("%w: choose a preferred version from selection", ErrInvariant)
		return
	}
	for id := range in.Titles {
		found := false
		for _, v := range editions {
			if v.ID == id {
				found = true
			}
		}
		if !found {
			err = fmt.Errorf("%w: title refers to an unselected edition", ErrInvariant)
			return
		}
	}
	if len(in.Order) > 0 {
		if err = validIDs(in.Order, 200); err != nil {
			return
		}
		if len(in.Order) != len(editions) {
			err = fmt.Errorf("%w: version order must include every selected edition", ErrInvariant)
			return
		}
		ordered := make([]Edition, 0, len(editions))
		for _, id := range in.Order {
			for _, v := range editions {
				if v.ID == id {
					ordered = append(ordered, v)
				}
			}
		}
		if len(ordered) != len(editions) {
			err = fmt.Errorf("%w: version order includes foreign edition", ErrInvariant)
			return
		}
		editions = ordered
	}
	for i := range editions {
		editions[i].Position = i + 1
	}
	out = GroupPreview{Photos: snap.Photos, Editions: editions, Comments: len(snap.Comments), Metadata: len(snap.Metadata), Memberships: len(snap.Memberships)}
	err = tx.QueryRowContext(ctx, "SELECT revision FROM catalog_clock").Scan(&out.CatalogRevision)
	return
}
func (s *Store) PreviewGroup(ctx context.Context, in GroupInput) (out GroupPreview, err error) {
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) (result error) {
		tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return err
		}
		defer func() { result = errors.Join(result, rollback(tx)) }()
		_, out, err = prepareGroup(ctx, tx, in)
		if err != nil {
			return err
		}
		return tx.Commit()
	})
	return
}
func recordGroup(ctx context.Context, tx *sql.Tx, kind string, photo ID, snapshot groupSnapshot) (out GroupResult, err error) {
	if err := refreshTagProjection(ctx, tx); err != nil {
		return out, err
	}
	data, err := json.Marshal(snapshot)
	if err != nil {
		return out, err
	}
	out.ID, err = allocate(ctx, tx, "photo_group_history", "INSERT INTO photo_group_history(kind,photo_id,snapshot) VALUES(?,?,?)", kind, photo, string(data))
	if err != nil {
		return
	}
	out.Photo = photo
	for _, v := range snapshot.Editions {
		if _, err := tx.ExecContext(ctx, "INSERT INTO photo_group_versions VALUES(?,?,?,?)", out.ID, v.ID, v.PhotoID, v.Number); err != nil {
			return out, err
		}
	}
	err = tx.QueryRowContext(ctx, "SELECT revision FROM catalog_clock").Scan(&out.CatalogRevision)
	if err != nil {
		return
	}
	_, err = tx.ExecContext(ctx, "UPDATE photo_group_history SET after_revision=? WHERE id=?", out.CatalogRevision, out.ID)
	return
}
func (s *Store) GroupPhotos(ctx context.Context, in GroupInput) (out GroupResult, err error) {
	if !in.Confirm {
		return out, fmt.Errorf("%w: explicit annotation/metadata conflict confirmation required", ErrInvariant)
	}
	err = s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := checkClock(ctx, tx, in.ExpectedCatalogRevision); err != nil {
			return err
		}
		snap, preview, err := prepareGroup(ctx, tx, in)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "PRAGMA defer_foreign_keys=ON"); err != nil {
			return err
		}
		for _, v := range preview.Editions {
			if _, err := tx.ExecContext(ctx, "UPDATE photo_versions SET photo_id=?,number=?,title=?,position=?,revision=revision+1 WHERE id=?", in.Retained, v.Number, v.Title, v.Position, v.ID); err != nil {
				return err
			}
		}
		for _, m := range snap.Metadata {
			if m.Photo == in.Retained && m.Photo == in.MetadataPhoto {
				continue
			}
			ref := m.Ref
			if m.Photo != in.MetadataPhoto && m.Version == nil {
				ref = "piclib:group:" + string(m.Photo) + ":" + ref
			}
			if len(ref) > 4096 {
				return fmt.Errorf("%w: grouped provenance reference exceeds 4096 bytes", ErrInvariant)
			}
			if _, err := tx.ExecContext(ctx, `UPDATE metadata_values SET photo_id=?,source_ref=?,accepted=CASE WHEN version_id IS NULL AND ?!=? THEN 0 ELSE accepted END WHERE id=?`, in.Retained, ref, m.Photo, in.MetadataPhoto, m.ID); err != nil {
				return err
			}
		}
		for _, c := range snap.Comments {
			if c.Photo != in.Retained {
				if _, err := tx.ExecContext(ctx, "UPDATE comments SET photo_id=?,revision=revision+1,updated_at=strftime('%Y-%m-%dT%H:%M:%fZ','now') WHERE id=?", in.Retained, c.ID); err != nil {
					return err
				}
			}
		}
		for _, m := range snap.Memberships {
			if m.Photo == in.Retained {
				continue
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO album_photos VALUES(?,?,?) ON CONFLICT(album_id,photo_id) DO NOTHING", m.Album, in.Retained, m.Position); err != nil {
				return err
			}
		}
		for _, p := range snap.Photos {
			if p.ID != in.Retained {
				if _, err := tx.ExecContext(ctx, "DELETE FROM album_photos WHERE photo_id=?", p.ID); err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, "UPDATE photo_id_aliases SET photo_id=? WHERE photo_id=?", in.Retained, p.ID); err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, "INSERT INTO photo_id_aliases VALUES(?,?)", p.ID, in.Retained); err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, "UPDATE photos SET preferred_version_id=NULL,deleted=1,revision=revision+1 WHERE id=?", p.ID); err != nil {
					return err
				}
			}
		}
		var description string
		private := false
		for _, p := range snap.Photos {
			private = private || p.Private
			if p.ID == in.MetadataPhoto {
				description = p.Description
			}
		}
		if _, err := tx.ExecContext(ctx, "UPDATE photos SET description=?,preferred_version_id=?,private=?,revision=revision+1 WHERE id=?", description, in.Preferred, private, in.Retained); err != nil {
			return err
		}
		if private {
			for _, p := range snap.Photos {
				if !p.Private {
					if _, err := tx.ExecContext(ctx, "UPDATE library_info SET privacy_revision=privacy_revision+1 WHERE singleton=1"); err != nil {
						return err
					}
					break
				}
			}
		}
		union := []string{}
		seen := map[string]bool{}
		for _, assignment := range snap.TagAssignments {
			for _, label := range assignment.Labels {
				_, key, err := NormalizeTag(label)
				if err != nil {
					return err
				}
				if !seen[key] {
					union = append(union, label)
					seen[key] = true
				}
			}
		}
		if len(union) > 0 {
			photo, err := readPhoto(ctx, tx, in.Retained)
			if err != nil {
				return err
			}
			if err := putTagOverride(ctx, tx, in.Retained, photo.Revision, union); err != nil {
				return err
			}
			var metadataID int64
			if err := tx.QueryRowContext(ctx, "SELECT max(id) FROM metadata_values WHERE photo_id=? AND field='tags'", in.Retained).Scan(&metadataID); err != nil {
				return err
			}
			snap.AddedTagOverrides = append(snap.AddedTagOverrides, metadataID)
		}
		out, err = recordGroup(ctx, tx, "group", in.Retained, snap)
		return err
	})
	return
}
func (s *Store) DetachVersion(ctx context.Context, photo, version ID, expected int64) (out GroupResult, err error) {
	err = s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := checkClock(ctx, tx, expected); err != nil {
			return err
		}
		snap, err := captureGroup(ctx, tx, []ID{photo})
		if err != nil {
			return err
		}
		if len(snap.Editions) < 2 {
			return fmt.Errorf("%w: cannot detach the only version", ErrInvariant)
		}
		var edition *Edition
		for i := range snap.Editions {
			if snap.Editions[i].ID == version {
				edition = &snap.Editions[i]
			}
		}
		if edition == nil {
			return ErrConflict
		}
		if _, err := tx.ExecContext(ctx, "PRAGMA defer_foreign_keys=ON"); err != nil {
			return err
		}
		var originSnapshot string
		var origin ID
		var originNumber int
		err = tx.QueryRowContext(ctx, `SELECT g.snapshot,gv.photo_id,gv.number FROM photo_group_versions gv
JOIN photo_group_history g ON g.id=gv.group_id JOIN photo_id_aliases a ON a.alias_id=gv.photo_id
JOIN photos p ON p.id=gv.photo_id
WHERE gv.version_id=? AND gv.photo_id!=? AND a.photo_id=? AND p.deleted=1 AND g.kind='group' AND g.undone=0
AND (SELECT count(*) FROM photo_group_versions peers WHERE peers.group_id=gv.group_id AND peers.photo_id=gv.photo_id)=1
ORDER BY g.id DESC LIMIT 1`, version, photo, photo).Scan(&originSnapshot, &origin, &originNumber)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		var original groupSnapshot
		newPhoto := origin
		number := originNumber
		if errors.Is(err, sql.ErrNoRows) {
			newPhoto, err = allocate(ctx, tx, "photos", "INSERT INTO photos(description,private) VALUES(?,?)", snap.Photos[0].Description, snap.Photos[0].Private)
			if err != nil {
				return err
			}
			snap.Created = newPhoto
			number = 1
		} else {
			if err := json.Unmarshal([]byte(originSnapshot), &original); err != nil {
				return err
			}
			for _, p := range original.Photos {
				if p.ID == origin {
					copy := p
					snap.Restored = &copy
				}
			}
			if snap.Restored == nil {
				return fmt.Errorf("%w: missing origin identity in group history", ErrInvariant)
			}
			if _, err := tx.ExecContext(ctx, "DELETE FROM photo_id_aliases WHERE alias_id=?", origin); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE photos SET deleted=0,private=max(private,?),revision=revision+1 WHERE id=?", snap.Photos[0].Private, origin); err != nil {
				return err
			}
			for _, a := range original.Aliases {
				if a.Photo == origin {
					if _, err := tx.ExecContext(ctx, "UPDATE photo_id_aliases SET photo_id=? WHERE alias_id=?", origin, a.ID); err != nil {
						return err
					}
				}
			}
		}
		if _, err := tx.ExecContext(ctx, "UPDATE photo_versions SET photo_id=?,number=?,position=1,revision=revision+1 WHERE id=?", newPhoto, number, version); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE metadata_values SET photo_id=? WHERE photo_id=? AND version_id=?", newPhoto, photo, version); err != nil {
			return err
		}
		if snap.Restored == nil {
			if _, err := tx.ExecContext(ctx, "INSERT INTO metadata_values(photo_id,field,value_json,source_kind,source_ref,source_revision,confidence,accepted) SELECT ?,field,value_json,source_kind,source_ref,source_revision,confidence,accepted FROM metadata_values WHERE photo_id=? AND version_id IS NULL", newPhoto, photo); err != nil {
				return err
			}
		} else {
			for _, m := range original.Metadata {
				if m.Photo == origin {
					if _, err := tx.ExecContext(ctx, "UPDATE metadata_values SET photo_id=?,source_ref=?,accepted=? WHERE id=?", origin, m.Ref, m.Accepted, m.ID); err != nil {
						return err
					}
				}
			}
			if _, err := tx.ExecContext(ctx, "UPDATE comments SET photo_id=?,revision=revision+1,updated_at=strftime('%Y-%m-%dT%H:%M:%fZ','now') WHERE photo_id=? AND origin_photo_id=? AND version_id IS NULL", origin, photo, origin); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, "UPDATE comments SET photo_id=?,revision=revision+1,updated_at=strftime('%Y-%m-%dT%H:%M:%fZ','now') WHERE photo_id=? AND version_id=?", newPhoto, photo, version); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO album_photos SELECT album_id,?,position FROM album_photos WHERE photo_id=?", newPhoto, photo); err != nil {
			return err
		}
		preferred := snap.Photos[0].PreferredVersion
		if preferred != nil && *preferred == version {
			for _, v := range snap.Editions {
				if v.ID != version {
					id := v.ID
					preferred = &id
					break
				}
			}
		}
		if _, err := tx.ExecContext(ctx, "UPDATE photos SET preferred_version_id=?,revision=revision+1 WHERE id=?", preferred, photo); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE photos SET preferred_version_id=?,revision=revision+1 WHERE id=?", version, newPhoto); err != nil {
			return err
		}
		if snap.Restored != nil {
			originOnly := map[ID]bool{}
			for _, assignment := range original.TagAssignments {
				if assignment.Photo == origin {
					for _, label := range assignment.Labels {
						id, err := ensureTag(ctx, tx, label)
						if err != nil {
							return err
						}
						originOnly[id] = true
					}
				}
			}
			for _, assignment := range original.TagAssignments {
				if assignment.Photo != origin {
					for _, label := range assignment.Labels {
						id, err := ensureTag(ctx, tx, label)
						if err != nil {
							return err
						}
						delete(originOnly, id)
					}
				}
			}
			labels, err := effectiveTagLabels(ctx, tx, photo)
			if err != nil {
				return err
			}
			retainedLabels := []string{}
			for _, label := range labels {
				id, err := ensureTag(ctx, tx, label)
				if err != nil {
					return err
				}
				if !originOnly[id] {
					retainedLabels = append(retainedLabels, label)
				}
			}
			labels = retainedLabels
			current, err := readPhoto(ctx, tx, photo)
			if err != nil {
				return err
			}
			if err := putTagOverride(ctx, tx, photo, current.Revision, labels); err != nil {
				return err
			}
			var metadataID int64
			if err := tx.QueryRowContext(ctx, "SELECT max(id) FROM metadata_values WHERE photo_id=? AND field='tags'", photo).Scan(&metadataID); err != nil {
				return err
			}
			snap.AddedTagOverrides = append(snap.AddedTagOverrides, metadataID)
		}
		out, err = recordGroup(ctx, tx, "detach", newPhoto, snap)
		return err
	})
	return
}
func (s *Store) UndoGroup(ctx context.Context, id ID) (out GroupResult, err error) {
	err = s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var data string
		var expected int64
		if err := tx.QueryRowContext(ctx, "SELECT snapshot,after_revision FROM photo_group_history WHERE id=? AND undone=0", id).Scan(&data, &expected); err != nil {
			return err
		}
		if err := checkClock(ctx, tx, expected); err != nil {
			return err
		}
		var snap groupSnapshot
		if err := json.Unmarshal([]byte(data), &snap); err != nil {
			return err
		}
		restorePrivate := false
		for _, p := range snap.Photos {
			if err := requirePhotoAccess(ctx, tx, p.ID); err != nil {
				return err
			}
			var private bool
			if err := tx.QueryRowContext(ctx, "SELECT private FROM photos WHERE id=?", p.ID).Scan(&private); err != nil {
				return err
			}
			restorePrivate = restorePrivate || private
		}
		if _, err := tx.ExecContext(ctx, "PRAGMA defer_foreign_keys=ON"); err != nil {
			return err
		}
		for _, p := range snap.Photos {
			if _, err := tx.ExecContext(ctx, "DELETE FROM photo_id_aliases WHERE alias_id=?", p.ID); err != nil {
				return err
			}
			if restorePrivate {
				var previous bool
				if err := tx.QueryRowContext(ctx, "SELECT private FROM photos WHERE id=?", p.ID).Scan(&previous); err != nil {
					return err
				}
				if !previous {
					if _, err := tx.ExecContext(ctx, "UPDATE library_info SET privacy_revision=privacy_revision+1"); err != nil {
						return err
					}
				}
			}
			if _, err := tx.ExecContext(ctx, "UPDATE photos SET deleted=0,description=?,preferred_version_id=?,private=max(private,?),revision=revision+1 WHERE id=?", p.Description, p.PreferredVersion, restorePrivate, p.ID); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "DELETE FROM album_photos WHERE photo_id=?", p.ID); err != nil {
				return err
			}
		}
		for _, v := range snap.Editions {
			if _, err := tx.ExecContext(ctx, "UPDATE photo_versions SET photo_id=?,number=?,title=?,position=?,revision=revision+1 WHERE id=?", v.PhotoID, v.Number, v.Title, v.Position, v.ID); err != nil {
				return err
			}
		}
		for _, m := range snap.Metadata {
			if _, err := tx.ExecContext(ctx, "UPDATE metadata_values SET photo_id=?,source_ref=?,accepted=? WHERE id=?", m.Photo, m.Ref, m.Accepted, m.ID); err != nil {
				return err
			}
		}
		for _, metadataID := range snap.AddedTagOverrides {
			if _, err := tx.ExecContext(ctx, "UPDATE metadata_values SET accepted=0 WHERE id=?", metadataID); err != nil {
				return err
			}
		}
		for _, c := range snap.Comments {
			if _, err := tx.ExecContext(ctx, "UPDATE comments SET photo_id=?,revision=revision+1,updated_at=strftime('%Y-%m-%dT%H:%M:%fZ','now') WHERE id=?", c.Photo, c.ID); err != nil {
				return err
			}
		}
		for _, m := range snap.Memberships {
			if _, err := tx.ExecContext(ctx, "INSERT INTO album_photos VALUES(?,?,?)", m.Album, m.Photo, m.Position); err != nil {
				return err
			}
		}
		for _, a := range snap.Aliases {
			if _, err := tx.ExecContext(ctx, "UPDATE photo_id_aliases SET photo_id=? WHERE alias_id=?", a.Photo, a.ID); err != nil {
				return err
			}
		}
		if snap.Restored != nil {
			p := snap.Restored
			if _, err := tx.ExecContext(ctx, "DELETE FROM album_photos WHERE photo_id=?", p.ID); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE photos SET deleted=1,preferred_version_id=NULL,revision=revision+1 WHERE id=?", p.ID); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO photo_id_aliases VALUES(?,?)", p.ID, snap.Photos[0].ID); err != nil {
				return err
			}
		}
		if snap.Created != "" {
			if _, err := tx.ExecContext(ctx, "DELETE FROM album_photos WHERE photo_id=?", snap.Created); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE metadata_values SET accepted=0 WHERE photo_id=?", snap.Created); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE photos SET deleted=1,preferred_version_id=NULL,revision=revision+1 WHERE id=?", snap.Created); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO photo_id_aliases VALUES(?,?)", snap.Created, snap.Photos[0].ID); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, "UPDATE photo_group_history SET undone=1 WHERE id=?", id); err != nil {
			return err
		}
		out.ID, out.Photo = id, snap.Photos[0].ID
		if err := refreshTagProjection(ctx, tx); err != nil {
			return err
		}
		return tx.QueryRowContext(ctx, "SELECT revision FROM catalog_clock").Scan(&out.CatalogRevision)
	})
	return
}
