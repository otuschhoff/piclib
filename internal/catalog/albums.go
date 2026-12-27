package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
)

type SmartRule struct {
	Search    string `json:"search"`
	Format    string `json:"format"`
	Year      string `json:"year"`
	MinRating *int   `json:"minRating"`
}

func (r SmartRule) Validate() error {
	q := BrowseQuery{Search: r.Search, Format: r.Format, Sort: "added", Direction: "asc", Limit: 1}
	if err := q.Validate(); err != nil {
		return fmt.Errorf("%w: %w", ErrInvariant, err)
	}
	if r.Year != "" && (len(r.Year) != 4 || strings.Trim(r.Year, "0123456789") != "" || r.Year == "0000") {
		return fmt.Errorf("%w: smart year must be four digits", ErrInvariant)
	}
	if r.MinRating != nil && (*r.MinRating < 0 || *r.MinRating > 5) {
		return fmt.Errorf("%w: smart rating must be 0-5", ErrInvariant)
	}
	return nil
}

type Album struct {
	ID                      ID
	Parent                  *ID
	Kind, Name, Description string
	Rule                    SmartRule
	Position                int
	Revision                int64
	Deleted                 bool
}

const albumColumns = "id,parent_id,kind,name,description,rule,position,revision,deleted"

func scanAlbum(row scanner) (a Album, err error) {
	var parent sql.NullInt64
	var rule string
	err = row.Scan(&a.ID, &parent, &a.Kind, &a.Name, &a.Description, &rule, &a.Position, &a.Revision, &a.Deleted)
	if err != nil {
		return
	}
	a.Parent, err = optionalID(parent)
	if err == nil {
		err = json.Unmarshal([]byte(rule), &a.Rule)
	}
	return
}

func (s *Store) Albums(ctx context.Context) (out []Album, err error) {
	out = []Album{}
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		rows, err := db.QueryContext(ctx, "SELECT "+albumColumns+" FROM albums WHERE deleted=0 ORDER BY position,id LIMIT 501")
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			a, err := scanAlbum(rows)
			if err != nil {
				return err
			}
			out = append(out, a)
		}
		if len(out) > 500 {
			return fmt.Errorf("%w: album tree exceeds 500 visible entries", ErrInvariant)
		}
		return rows.Err()
	})
	return
}

func (a Album) Validate() error {
	if a.Kind != "folder" && a.Kind != "manual" && a.Kind != "smart" {
		return fmt.Errorf("%w: invalid album kind", ErrInvariant)
	}
	if !text(a.Name, 256) || strings.TrimSpace(a.Name) == "" || !text(a.Description, 4096) || a.Position < 0 || a.Position > 1000000 {
		return fmt.Errorf("%w: album name/description/order exceeds limits", ErrInvariant)
	}
	if a.Kind != "smart" && (a.Rule.Search != "" || a.Rule.Format != "" || a.Rule.Year != "" || a.Rule.MinRating != nil) {
		return fmt.Errorf("%w: filters belong only to smart albums", ErrInvariant)
	}
	if a.Parent != nil {
		if _, err := a.Parent.Int64(); err != nil {
			return err
		}
	}
	return a.Rule.Validate()
}

func (s *Store) SaveAlbum(ctx context.Context, input Album, expected int64) (out Album, err error) {
	if err = input.Validate(); err != nil {
		return
	}
	err = s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if input.ID != "" {
			if err := requireAlbumManagementAccess(ctx, tx, input.ID); err != nil {
				return err
			}
		}
		if input.Parent != nil {
			var current any
			if input.ID != "" {
				current = input.ID
			}
			var valid bool
			if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM albums WHERE id=? AND kind='folder' AND deleted=0)", input.Parent).Scan(&valid); err != nil {
				return err
			}
			if !valid {
				return fmt.Errorf("%w: parent must be an active folder", ErrInvariant)
			}
			var cycle bool
			if err := tx.QueryRowContext(ctx, `WITH RECURSIVE ancestors(id,parent_id,depth) AS (SELECT id,parent_id,1 FROM albums WHERE id=? UNION ALL SELECT a.id,a.parent_id,n.depth+1 FROM albums a JOIN ancestors n ON a.id=n.parent_id WHERE n.depth<64) SELECT coalesce(max(id=? OR depth=64),0) FROM ancestors`, input.Parent, current).Scan(&cycle); err != nil {
				return err
			}
			if cycle {
				return fmt.Errorf("%w: album cycle or hierarchy depth limit", ErrInvariant)
			}
			var depth int
			if err := tx.QueryRowContext(ctx, `WITH RECURSIVE ancestors(id,parent_id,depth) AS (
SELECT id,parent_id,1 FROM albums WHERE id=? UNION ALL SELECT a.id,a.parent_id,n.depth+1 FROM albums a JOIN ancestors n ON a.id=n.parent_id WHERE n.depth<64),
descendants(id,depth) AS (SELECT id,0 FROM albums WHERE id=? UNION ALL SELECT a.id,d.depth+1 FROM albums a JOIN descendants d ON a.parent_id=d.id WHERE a.deleted=0 AND d.depth<64)
SELECT coalesce((SELECT max(depth) FROM ancestors),0)+1+coalesce((SELECT max(depth) FROM descendants),0)`, input.Parent, current).Scan(&depth); err != nil {
				return err
			}
			if depth > 64 {
				return fmt.Errorf("%w: reparented subtree would exceed 64 levels", ErrInvariant)
			}
		}
		data, err := json.Marshal(input.Rule)
		if err != nil {
			return err
		}
		id := input.ID
		if id == "" {
			var count int
			if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM albums WHERE deleted=0").Scan(&count); err != nil {
				return err
			}
			if count >= 500 {
				return fmt.Errorf("%w: 500 album limit", ErrInvariant)
			}
			id, err = allocate(ctx, tx, "albums", "INSERT INTO albums(parent_id,kind,name,description,rule,position) VALUES(?,?,?,?,?,?)", input.Parent, input.Kind, input.Name, input.Description, string(data), input.Position)
		} else {
			err = changed(tx.ExecContext(ctx, "UPDATE albums SET parent_id=?,name=?,description=?,rule=?,position=?,revision=revision+1 WHERE id=? AND revision=? AND kind=? AND deleted=0", input.Parent, input.Name, input.Description, string(data), input.Position, id, expected, input.Kind))
		}
		if err != nil {
			return err
		}
		out, err = scanAlbum(tx.QueryRowContext(ctx, "SELECT "+albumColumns+" FROM albums WHERE id=?", id))
		return err
	})
	return
}

func (s *Store) DeleteAlbum(ctx context.Context, id ID, expected int64) error {
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requireAlbumManagementAccess(ctx, tx, id); err != nil {
			return err
		}
		var children int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM albums WHERE parent_id=? AND deleted=0", id).Scan(&children); err != nil {
			return err
		}
		if children != 0 {
			return fmt.Errorf("%w: move or remove child albums before deleting a folder", ErrInvariant)
		}
		return changed(tx.ExecContext(ctx, "UPDATE albums SET deleted=1,revision=revision+1 WHERE id=? AND revision=? AND deleted=0", id, expected))
	})
}

func requireAlbumManagementAccess(ctx context.Context, q principalQuery, id ID) error {
	if privateAccess(ctx) {
		return nil
	}
	var hidden bool
	if err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM album_photos a JOIN photos p ON p.id=a.photo_id WHERE a.album_id=? AND p.private=1 AND p.deleted=0)`, id).Scan(&hidden); err != nil {
		return err
	}
	if hidden {
		return ErrNotFound
	}
	return nil
}

func (s *Store) AlbumMembers(ctx context.Context, id ID) (out []ID, err error) {
	out = []ID{}
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		rows, err := db.QueryContext(ctx, "SELECT ap.photo_id FROM album_photos ap JOIN albums a ON a.id=ap.album_id JOIN photos p ON p.id=ap.photo_id WHERE a.id=? AND a.kind='manual' AND a.deleted=0 AND p.deleted=0 AND (p.private=0 OR ?) ORDER BY ap.position,ap.photo_id LIMIT 1001", id, privateAccess(ctx))
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id ID
			if err := rows.Scan(&id); err != nil {
				return err
			}
			out = append(out, id)
		}
		if len(out) > 1000 {
			return fmt.Errorf("%w: membership ordering requires at most 1000 photos", ErrInvariant)
		}
		return rows.Err()
	})
	return
}

// PhotoAlbums returns manual albums containing photo without loading or capping
// the full membership list of large (>1000-photo) albums.
func (s *Store) PhotoAlbums(ctx context.Context, photo ID) (out []Album, err error) {
	out = []Album{}
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		rows, err := db.QueryContext(ctx, `SELECT a.id,a.parent_id,a.kind,a.name,a.description,a.rule,a.position,a.revision,a.deleted
			FROM albums a JOIN album_photos ap ON ap.album_id=a.id JOIN photos p ON p.id=ap.photo_id
			WHERE ap.photo_id=? AND a.kind='manual' AND a.deleted=0 AND p.deleted=0 AND (p.private=0 OR ?)
			ORDER BY a.position,a.id LIMIT 101`, photo, privateAccess(ctx))
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			a, err := scanAlbum(rows)
			if err != nil {
				return err
			}
			out = append(out, a)
		}
		return rows.Err()
	})
	return
}

func validIDs(ids []ID, max int) error {
	if len(ids) < 1 || len(ids) > max {
		return fmt.Errorf("%w: select between 1 and %d IDs", ErrInvariant, max)
	}
	seen := map[ID]bool{}
	for _, id := range ids {
		if _, err := id.Int64(); err != nil {
			return fmt.Errorf("%w: %w", ErrInvariant, err)
		}
		if seen[id] {
			return fmt.Errorf("%w: duplicate ID", ErrInvariant)
		}
		seen[id] = true
	}
	return nil
}

func (s *Store) EditAlbumMembers(ctx context.Context, id ID, expected int64, photos []ID, action string) error {
	if err := validIDs(photos, 1000); err != nil {
		return err
	}
	if action != "add" && action != "remove" && action != "order" {
		return fmt.Errorf("%w: invalid membership action", ErrInvariant)
	}
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requirePhotoAccess(ctx, tx, photos...); err != nil {
			return err
		}
		if err := changed(tx.ExecContext(ctx, "UPDATE albums SET revision=revision+1 WHERE id=? AND revision=? AND kind='manual' AND deleted=0", id, expected)); err != nil {
			return err
		}
		var pos int64
		if err := tx.QueryRowContext(ctx, "SELECT coalesce(max(position),0) FROM album_photos WHERE album_id=?", id).Scan(&pos); err != nil {
			return err
		}
		if pos > 1000000000 {
			return fmt.Errorf("%w: album ordering space exhausted", ErrInvariant)
		}
		if action == "order" {
			var count int
			if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM album_photos ap JOIN photos p ON p.id=ap.photo_id WHERE ap.album_id=? AND p.deleted=0 AND (p.private=0 OR ?)", id, privateAccess(ctx)).Scan(&count); err != nil {
				return err
			}
			if count != len(photos) {
				return ErrConflict
			}
			pos = 0
		}
		history := changePayload{BaseRevision: expected}
		for _, photo := range photos {
			var active bool
			if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM photos WHERE id=? AND deleted=0)", photo).Scan(&active); err != nil {
				return err
			}
			if !active {
				return ErrConflict
			}
			pos++
			var prior *int64
			if action != "order" {
				var err error
				prior, err = albumPosition(ctx, tx, id, photo)
				if err != nil {
					return err
				}
			}
			switch action {
			case "add":
				if _, err := tx.ExecContext(ctx, "INSERT INTO album_photos VALUES(?,?,?) ON CONFLICT(album_id,photo_id) DO NOTHING", id, photo, pos); err != nil {
					return err
				}
				if prior == nil {
					added := pos
					history.Items = append(history.Items, changeItem{Photo: photo, After: changeState{Position: &added}})
				}
			case "remove":
				if err := changed(tx.ExecContext(ctx, "DELETE FROM album_photos WHERE album_id=? AND photo_id=?", id, photo)); err != nil {
					return err
				}
				history.Items = append(history.Items, changeItem{Photo: photo, Before: changeState{Position: prior}})
			case "order":
				if err := changed(tx.ExecContext(ctx, "UPDATE album_photos SET position=? WHERE album_id=? AND photo_id=?", pos, id, photo)); err != nil {
					return err
				}
			}
		}
		if len(history.Items) == 0 {
			return nil
		}
		var name string
		if err := tx.QueryRowContext(ctx, "SELECT name,revision FROM albums WHERE id=?", id).Scan(&name, &history.TargetRevision); err != nil {
			return err
		}
		summary := "Added to album " + name
		if action == "remove" {
			summary = "Removed from album " + name
		}
		return recordCatalogChange(ctx, tx, "album", id, summary, history)
	})
}

func smartWhere(rule SmartRule) (string, []any) {
	where := ""
	args := []any{}
	if rule.Search != "" {
		extra, values := searchWhere(rule.Search, false)
		where += extra
		args = append(args, values...)
	}
	if rule.Format != "" {
		where += " AND format=?"
		args = append(args, rule.Format)
	}
	if rule.Year != "" {
		where += " AND substr(capture_date,1,4)=?"
		args = append(args, rule.Year)
	}
	if rule.MinRating != nil {
		where += ` AND (SELECT json_extract(value_json,'$') FROM metadata_values WHERE photo_id=browsing.id AND field='rating' AND source_kind='user' AND source_ref='piclib:override' AND version_id IS NULL AND accepted=1 ORDER BY id DESC LIMIT 1)>=?`
		args = append(args, *rule.MinRating)
	}
	return where, args
}
func ftsLiteral(query string) string { return `"` + strings.ReplaceAll(query, `"`, `""`) + `"` }

func searchWhere(query string, includeHistoricalPaths bool) (string, []any) {
	needle := "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(query) + "%"
	var photo any
	if id, err := ParseID(query); err == nil {
		photo = id
	}
	_, normalized, _ := NormalizeTag(query)
	historical := ""
	args := []any{needle, needle}
	if includeHistoricalPaths {
		historical = ` OR id IN (SELECT v.photo_id FROM file_instances fi JOIN representations re ON re.id=fi.representation_id JOIN photo_versions v ON v.id=re.version_id WHERE fi.relative_path LIKE ? ESCAPE '\')`
		args = append(args, needle)
	}
	args = append(args, needle, needle, needle, needle, needle, photo, ftsLiteral(query), ftsLiteral(query), ftsLiteral(query), normalized, normalized)
	return ` AND (description LIKE ? ESCAPE '\' OR path LIKE ? ESCAPE '\'` + historical + ` OR camera LIKE ? ESCAPE '\' OR capture_date LIKE ? ESCAPE '\' OR date_key LIKE ? ESCAPE '\' OR place LIKE ? ESCAPE '\' OR id IN (SELECT v.photo_id FROM people pe JOIN faces fa ON fa.person_id=pe.id JOIN representations re ON re.id=fa.representation_id JOIN photo_versions v ON v.id=re.version_id WHERE pe.deleted=0 AND fa.deleted=0 AND pe.name LIKE ? ESCAPE '\') OR id=? OR id IN (SELECT photo_id FROM comment_search WHERE comment_search MATCH ?) OR id IN (SELECT photo_id FROM version_search WHERE version_id IN (SELECT id FROM migration_visible_versions) AND version_search MATCH ?) OR id IN (SELECT photo_id FROM photo_search WHERE photo_search MATCH ?) OR id IN (SELECT pt.photo_id FROM photo_tags pt JOIN tags t ON t.id=pt.tag_id WHERE t.deleted=0 AND ?!='' AND instr(t.normalized,?)>0))`, args
}
