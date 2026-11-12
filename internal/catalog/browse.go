package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"piclib/internal/source"
)

type BrowseQuery struct {
	Search, Sort, Direction, Format, Status string
	Root                                    ID
	Album                                   ID
	Offset, Limit                           int
	Revision                                int64
}

func (q BrowseQuery) Validate() error {
	if !utf8.ValidString(q.Search) || len(q.Search) > 256 || strings.ContainsRune(q.Search, 0) || q.Offset < 0 || q.Offset > 1_000_000 || q.Limit < 1 || q.Limit > 200 || q.Revision < 0 {
		return fmt.Errorf("invalid browse query bounds")
	}
	if q.Sort != "added" && q.Sort != "name" && q.Sort != "date" && q.Sort != "album" {
		return fmt.Errorf("invalid browse sort")
	}
	if q.Direction != "asc" && q.Direction != "desc" {
		return fmt.Errorf("invalid browse direction")
	}
	if q.Format != "" && q.Format != "jpeg" && q.Format != "png" && q.Format != "tiff" && q.Format != "orf" {
		return fmt.Errorf("invalid browse format")
	}
	if q.Status != "" && q.Status != "present" && q.Status != "missing" && q.Status != "revoked" && q.Status != "unbacked" {
		return fmt.Errorf("invalid browse status")
	}
	if q.Root != "" {
		if _, err := q.Root.Int64(); err != nil {
			return err
		}
	}
	if q.Album != "" {
		if _, err := q.Album.Int64(); err != nil {
			return err
		}
	}
	if q.Sort == "album" && q.Album == "" {
		return fmt.Errorf("album order requires an album")
	}
	return nil
}

type BrowseRecord struct {
	Photo                                     ID
	Description                               string
	Revision                                  int64
	File                                      *ID
	Root                                      *ID
	Path, Status, Format, CaptureDate, Camera string
	Width, Height                             int
	Observed                                  ObservedFile
}
type BrowsePage struct {
	Items         []BrowseRecord
	Total, Offset int
	Revision      int64
}

const browseProjection = `WITH browsing AS (
SELECT p.id,p.description,p.revision,CASE WHEN o.file_id IS NOT NULL THEN f.id END AS file_id,f.root_id,
coalesce(f.relative_path,'') AS path,
CASE WHEN o.file_id IS NULL THEN 'unbacked' WHEN a.active=0 THEN 'revoked' ELSE f.status END AS status,
coalesce(r.format,'') AS format,coalesce(r.width,0) AS width,coalesce(r.height,0) AS height,
coalesce(o.signature,'{}') AS signature,coalesce(o.sha256,'') AS sha256,coalesce(f.revision,0) AS file_revision,
coalesce((WITH current AS (
SELECT m.value_json,row_number() OVER(PARTITION BY m.version_id,m.representation_id,m.source_kind,m.source_ref ORDER BY m.id DESC) AS ordinal,
CASE WHEN m.source_kind='user' AND m.source_ref='piclib:override' AND m.version_id IS NULL AND m.representation_id IS NULL THEN 0
WHEN m.source_kind='user' THEN 1 WHEN m.source_kind='sidecar' THEN 2 WHEN m.source_kind='source_catalog' THEN 3 WHEN m.source_kind='embedded' THEN 4 WHEN m.source_kind='inferred' THEN 5 ELSE 6 END AS priority
FROM metadata_values m WHERE m.photo_id=p.id AND m.field='capture_date' AND m.accepted=1 AND (m.version_id IS NULL OR m.version_id=v.id) AND (m.representation_id IS NULL OR m.representation_id=r.id)),
ranked AS (SELECT * FROM current WHERE ordinal=1),
chosen AS (SELECT value_json FROM ranked WHERE priority=(SELECT min(priority) FROM ranked))
SELECT CASE WHEN count(DISTINCT value_json)=1 AND (SELECT count(*) FROM ranked)<=128 THEN json_extract(min(value_json),'$.local') ELSE '' END FROM chosen),'') AS capture_date,
coalesce(json_extract(o.extraction,'$.metadata.tags."IFD0:Make"'),'')||' '||coalesce(json_extract(o.extraction,'$.metadata.tags."IFD0:Model"'),'') AS camera
FROM photos p LEFT JOIN file_instances f ON f.id=(
SELECT fi.id FROM file_instances fi JOIN representations ri ON ri.id=fi.representation_id
JOIN photo_versions vi ON vi.id=ri.version_id WHERE vi.photo_id=p.id AND fi.status!='retired'
ORDER BY (vi.id=p.preferred_version_id) DESC,(ri.id=vi.preferred_representation_id) DESC,(fi.status='present') DESC,fi.id LIMIT 1)
LEFT JOIN representations r ON r.id=f.representation_id
LEFT JOIN photo_versions v ON v.id=r.version_id
LEFT JOIN file_observations o ON o.file_id=f.id
LEFT JOIN authorized_roots a ON a.root_id=f.root_id WHERE p.deleted=0
) `

func (s *Store) Browse(ctx context.Context, q BrowseQuery) (page BrowsePage, err error) {
	if err = q.Validate(); err != nil {
		return
	}
	page.Items = make([]BrowseRecord, 0)
	page.Offset = q.Offset
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) (result error) {
		tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return err
		}
		defer func() { result = errors.Join(result, rollback(tx)) }()
		if err := tx.QueryRowContext(ctx, "SELECT revision FROM catalog_clock WHERE singleton=1").Scan(&page.Revision); err != nil {
			return err
		}
		if q.Revision != 0 && q.Revision != page.Revision {
			return ErrStaleCursor
		}
		where := " WHERE 1=1"
		args := []any{}
		if q.Search != "" {
			extra, values := searchWhere(q.Search)
			where += extra
			args = append(args, values...)
		}
		if q.Format != "" {
			where += " AND format=?"
			args = append(args, q.Format)
		}
		if q.Status != "" {
			where += " AND status=?"
			args = append(args, q.Status)
		}
		if q.Root != "" {
			where += " AND root_id=?"
			args = append(args, q.Root)
		}
		if q.Album != "" {
			album, err := scanAlbum(tx.QueryRowContext(ctx, "SELECT "+albumColumns+" FROM albums WHERE id=? AND deleted=0", q.Album))
			if err != nil {
				return err
			}
			switch album.Kind {
			case "manual":
				where += " AND id IN (SELECT photo_id FROM album_photos WHERE album_id=?)"
				args = append(args, q.Album)
			case "smart":
				if q.Sort == "album" {
					return fmt.Errorf("%w: custom order requires a manual album", ErrInvariant)
				}
				extra, values := smartWhere(album.Rule)
				where += extra
				args = append(args, values...)
			default:
				return fmt.Errorf("%w: choose an album, not a folder", ErrInvariant)
			}
		}
		if err := tx.QueryRowContext(ctx, browseProjection+"SELECT count(*) FROM browsing"+where, args...).Scan(&page.Total); err != nil {
			return err
		}
		order := "id"
		if q.Sort == "album" {
			number, err := q.Album.Int64()
			if err != nil {
				return fmt.Errorf("album order requires an album: %w", err)
			}
			order = fmt.Sprintf("(SELECT position FROM album_photos WHERE album_id=%d AND photo_id=browsing.id)", number)
		}
		if q.Sort == "name" {
			order = "path COLLATE NOCASE"
		}
		if q.Sort == "date" {
			order = "capture_date"
		}
		direction := " ASC"
		if q.Direction == "desc" {
			direction = " DESC"
		}
		query := browseProjection + "SELECT id,description,revision,file_id,root_id,path,status,format,width,height,capture_date,camera,signature,sha256,file_revision FROM browsing" + where + " ORDER BY " + order + direction + ",id" + direction + " LIMIT ? OFFSET ?"
		rows, err := tx.QueryContext(ctx, query, append(args, q.Limit, q.Offset)...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var item BrowseRecord
			var file, root sql.NullInt64
			var signature, hash string
			var revision int64
			if err := rows.Scan(&item.Photo, &item.Description, &item.Revision, &file, &root, &item.Path, &item.Status, &item.Format, &item.Width, &item.Height, &item.CaptureDate, &item.Camera, &signature, &hash, &revision); err != nil {
				rows.Close()
				return err
			}
			item.File, err = optionalID(file)
			if err != nil {
				rows.Close()
				return err
			}
			item.Root, err = optionalID(root)
			if err != nil {
				rows.Close()
				return err
			}
			var sig source.Signature
			if err := json.Unmarshal([]byte(signature), &sig); err != nil {
				rows.Close()
				return err
			}
			if item.File != nil && item.Root != nil {
				item.Observed = ObservedFile{FileInstance: FileInstance{ID: *item.File, RootID: *item.Root, RelativePath: item.Path, Status: item.Status, Revision: revision}, PhotoID: item.Photo, Signature: sig, SHA256: hash}
			}
			page.Items = append(page.Items, item)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		return tx.Commit()
	})
	return
}
