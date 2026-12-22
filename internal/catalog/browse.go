package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

type BrowseQuery struct {
	Places                                           PlaceFilter
	Search, Sort, Direction, Format, Status, Storage string
	Name, Dir, DateFrom, DateTo                      string
	Root                                             ID
	Album                                            ID
	Offset, Limit                                    int
	Revision                                         int64
	Bucket, Person, FaceState, Place                 string
	Cell                                             string
	Bounds                                           *Bounds
	NoLocation                                       bool
	Coalesce                                         bool
	TagAny, TagAll, TagExclude                       []ID
	AlbumAny, AlbumAll                               []ID
	PersonAny, PersonAll                             []string
	Near                                             *Near
}

func normalizeDirFilter(value string) string {
	trimmed := strings.TrimSpace(strings.ReplaceAll(value, "\\", "/"))
	if trimmed == "." {
		return "."
	}
	return strings.Trim(trimmed, "/")
}

func (q BrowseQuery) Validate() error {
	if !text(q.Name, 256) {
		return fmt.Errorf("invalid filename filter")
	}
	if !text(q.Dir, 512) || (q.Dir != "" && normalizeDirFilter(q.Dir) == "") {
		return fmt.Errorf("invalid directory filter")
	}
	for _, value := range []string{q.DateFrom, q.DateTo} {
		if value == "" {
			continue
		}
		if date, err := time.Parse("2006-01-02", value); err != nil || date.Year() < 1 || date.Format("2006-01-02") != value {
			return fmt.Errorf("dates require YYYY-MM-DD calendar dates")
		}
	}
	if q.DateFrom != "" && q.DateTo != "" && q.DateFrom > q.DateTo {
		return fmt.Errorf("dateFrom must not follow dateTo")
	}
	if q.Near != nil {
		if err := q.Near.Validate(); err != nil {
			return err
		}
		if q.NoLocation {
			return fmt.Errorf("near and no-location are mutually exclusive")
		}
	}
	if len(q.AlbumAll)+len(q.AlbumAny) > 100 || len(q.PersonAll)+len(q.PersonAny) > 100 {
		return fmt.Errorf("album and person filters require at most 100 IDs each")
	}
	for _, ids := range [][]ID{q.AlbumAll, q.AlbumAny} {
		seen := map[ID]bool{}
		for _, id := range ids {
			if _, err := id.Int64(); err != nil {
				return err
			}
			if seen[id] {
				return fmt.Errorf("duplicate stable album ID")
			}
			seen[id] = true
		}
	}
	for _, ids := range [][]string{q.PersonAll, q.PersonAny} {
		seen := map[string]bool{}
		for _, value := range ids {
			if id, err := uuid.Parse(value); err != nil || id.String() != value {
				return fmt.Errorf("invalid person UUID")
			}
			if seen[value] {
				return fmt.Errorf("duplicate person UUID")
			}
			seen[value] = true
		}
	}
	if len(q.TagAny)+len(q.TagAll)+len(q.TagExclude) > 100 {
		return fmt.Errorf("tag filter requires at most 100 stable IDs")
	}
	for _, ids := range [][]ID{q.TagAny, q.TagAll, q.TagExclude} {
		seen := map[ID]bool{}
		for _, id := range ids {
			if _, err := id.Int64(); err != nil {
				return err
			}
			if seen[id] {
				return fmt.Errorf("duplicate stable tag ID")
			}
			seen[id] = true
		}
	}
	if q.Cell != "" {
		if _, _, err := mapCell(q.Cell); err != nil {
			return err
		}
		if q.Bounds != nil || q.NoLocation {
			return fmt.Errorf("cell cannot be combined with bounds/no-location")
		}
	}
	if q.Bounds != nil {
		if err := q.Bounds.Validate(); err != nil {
			return err
		}
	}
	if q.Bounds != nil && q.NoLocation {
		return fmt.Errorf("bounds and no-location are mutually exclusive")
	}
	if !text(q.Place, 256) {
		return fmt.Errorf("invalid place")
	}
	if err := q.Places.Validate(); err != nil {
		return err
	}
	if q.Person != "" {
		if id, err := uuid.Parse(q.Person); err != nil || id.String() != q.Person {
			return fmt.Errorf("invalid person")
		}
	}
	if q.FaceState != "" && q.FaceState != "confirmed" && q.FaceState != "unknown" && q.FaceState != "ignored" && q.FaceState != "not_face" {
		return fmt.Errorf("invalid face state")
	}
	if q.Bucket != "" {
		partial := strings.HasPrefix(q.Bucket, "partial:")
		value := strings.TrimPrefix(q.Bucket, "partial:")
		valid := !partial && (value == "unknown" || value == "unresolved" || value == "invalid" || value == "conflict")
		for _, layout := range []string{"2006", "2006-01", "2006-01-02"} {
			if partial && layout == "2006-01-02" {
				continue
			}
			if parsed, err := time.Parse(layout, value); err == nil && parsed.Year() > 0 {
				valid = true
			}
		}
		if !valid {
			return fmt.Errorf("invalid timeline bucket")
		}
	}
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
	if q.Storage != "" && q.Storage != "managed" && q.Storage != "unmanaged" {
		return fmt.Errorf("invalid browse storage filter")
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
	Private                                   bool
	Managed                                   bool
	Description                               string
	Revision                                  int64
	File                                      *ID
	Root                                      *ID
	Path, Status, Format, CaptureDate, Camera string
	Width, Height                             int
	Observed                                  ObservedFile
	View                                      PhotoView
	Coalesced                                 bool
	Variants                                  []BrowseRecord
}
type BrowsePage struct {
	Items         []BrowseRecord
	Total, Offset int
	Revision      int64
}

const browseSourceColumns = `SELECT p.id,p.private,p.description,p.revision,CASE WHEN EXISTS(SELECT 1 FROM file_observations o WHERE o.file_id=f.id) THEN f.id END AS file_id,f.root_id,
coalesce(f.relative_path,'') AS path,
CASE WHEN NOT EXISTS(SELECT 1 FROM file_observations o WHERE o.file_id=f.id) THEN 'unbacked' WHEN (SELECT active FROM authorized_roots a WHERE a.root_id=f.root_id)=0 THEN 'revoked' ELSE f.status END AS status,
coalesce(r.format,'') AS format,`

const browseViewColumns = `coalesce(pv.date_key,'') AS date_key,coalesce(pv.date_bucket,'unknown') AS date_bucket,coalesce(pv.date_precision,'') AS date_precision,coalesce(pv.date_state,'unknown') AS date_state,
coalesce(pv.latitude,0) AS latitude,coalesce(pv.longitude,0) AS longitude,coalesce(pv.location_state,'no_location') AS location_state,coalesce(pv.place,'') AS place`

const browseProjectionColumns = browseSourceColumns + `coalesce(r.width,0) AS width,coalesce(r.height,0) AS height,
coalesce((SELECT signature FROM file_observations o WHERE o.file_id=f.id),'{}') AS signature,coalesce((SELECT sha256 FROM file_observations o WHERE o.file_id=f.id),'') AS sha256,coalesce(f.revision,0) AS file_revision,
coalesce((WITH current AS (
SELECT m.value_json,row_number() OVER(PARTITION BY m.version_id,m.representation_id,m.source_kind,m.source_ref ORDER BY m.id DESC) AS ordinal,
CASE WHEN m.source_kind='user' AND m.source_ref='piclib:override' AND m.version_id IS NULL AND m.representation_id IS NULL THEN 0
WHEN m.source_kind='user' THEN 1 WHEN m.source_kind='sidecar' THEN 2 WHEN m.source_kind='source_catalog' THEN 3 WHEN m.source_kind='embedded' THEN 4 WHEN m.source_kind='inferred' THEN 5 ELSE 6 END AS priority
FROM metadata_values m WHERE m.photo_id=p.id AND m.field='capture_date' AND m.accepted=1 AND (m.version_id IS NULL OR m.version_id=r.version_id) AND (m.representation_id IS NULL OR m.representation_id=r.id)),
ranked AS (SELECT * FROM current WHERE ordinal=1),
chosen AS (SELECT value_json FROM ranked WHERE priority=(SELECT min(priority) FROM ranked))
SELECT CASE WHEN count(DISTINCT value_json)=1 AND (SELECT count(*) FROM ranked)<=128 THEN json_extract(min(value_json),'$.local') ELSE '' END FROM chosen),'') AS capture_date,
coalesce((SELECT coalesce(json_extract(o.extraction,'$.metadata.tags."IFD0:Make"'),'')||' '||coalesce(json_extract(o.extraction,'$.metadata.tags."IFD0:Model"'),'') FROM file_observations o WHERE o.file_id=f.id),' ') AS camera,
` + browseViewColumns + `,` + orientationExpression + ` AS catalog_orientation,
EXISTS(SELECT 1 FROM file_instances mf JOIN representations mr ON mr.id=mf.representation_id JOIN photo_versions mv ON mv.id=mr.version_id JOIN roots mrt ON mrt.id=mf.root_id WHERE mv.photo_id=p.id AND mf.status!='retired' AND mrt.kind='managed' AND mrt.forgotten=0) AS managed`

const browseProjectionFrom = `
FROM photos p
LEFT JOIN photo_versions preferred_v ON preferred_v.id=p.preferred_version_id AND preferred_v.photo_id=p.id
LEFT JOIN file_instances f ON f.id=coalesce((
SELECT fi.id FROM file_instances fi
WHERE fi.representation_id=preferred_v.preferred_representation_id
AND fi.status='present' AND fi.root_id IN (SELECT root_id FROM authorized_roots WHERE active=1)`

const browseProjectionFallback = `
ORDER BY fi.id LIMIT 1),(
SELECT fi.id FROM file_instances fi JOIN representations ri ON ri.id=fi.representation_id
JOIN photo_versions vi ON vi.id=ri.version_id LEFT JOIN authorized_roots ai ON ai.root_id=fi.root_id
WHERE vi.photo_id=p.id AND fi.status!='retired'`

const browseProjectionEnd = `
ORDER BY (vi.id=p.preferred_version_id) DESC,(ri.id=vi.preferred_representation_id) DESC,(fi.status='present' AND coalesce(ai.active,0)=1) DESC,(fi.status='present') DESC,fi.id LIMIT 1))
LEFT JOIN representations r ON r.id=f.representation_id
LEFT JOIN photo_views pv ON pv.photo_id=p.id WHERE p.deleted=0`

func browseNamedProjection(root ID, name, columns string) (string, []any) {
	return scopedBrowseProjection(context.Background(), root, name, columns)
}

func scopedBrowseProjection(ctx context.Context, root ID, name, columns string) (string, []any) {
	start := "WITH " + name + " AS NOT MATERIALIZED (" + columns + browseProjectionFrom
	end := browseProjectionEnd
	if !privateAccess(ctx) {
		end += " AND p.private=0"
	}
	if root == "" {
		return start + browseProjectionFallback + end + ") ", nil
	}
	return start + " AND fi.root_id=?" + browseProjectionFallback + " AND fi.root_id=?" + end + ") ", []any{root, root}
}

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
		projection, where, args, err := browseRelation(ctx, tx, q)
		if err != nil {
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
			order = "date_key"
		}
		direction := " ASC"
		if q.Direction == "desc" {
			direction = " DESC"
		}
		// Count and paginate one identity projection, then hydrate only the
		// bounded window. Do not rank every photo's files twice per request.
		window := ", matched AS MATERIALIZED (SELECT id," + order + " AS sort_key FROM browsing" + where + "), page AS MATERIALIZED (SELECT id,sort_key FROM matched ORDER BY sort_key" + direction + ",id" + direction + " LIMIT ? OFFSET ?) "
		query := projection + window + "SELECT (SELECT count(*) FROM matched),0,NULL," + browseColumns + " FROM browsing WHERE id IN (SELECT id FROM page) ORDER BY " + order + direction + ",id" + direction
		if q.Coalesce {
			// Reference the filtered relation only once for count and page.
			// Repeated CTE expansion otherwise exhausts SQLite's SELECT limit
			// when several smart-album and people predicates are combined.
			window = ", page AS MATERIALIZED (SELECT id," + order + " AS sort_key,count(*) OVER() AS total FROM browsing" + where + " ORDER BY sort_key" + direction + ",id" + direction + " LIMIT ? OFFSET ?) "
			query = projection + window + `SELECT page.total,display_pairs.jpeg_id IS NOT NULL,variant_links.other_id,page.id
FROM page LEFT JOIN variant_links ON variant_links.id=page.id
LEFT JOIN display_pairs ON display_pairs.jpeg_id=page.id
ORDER BY page.sort_key` + direction + ",page.id" + direction
		}
		rows, err := tx.QueryContext(ctx, query, append(args, q.Limit, q.Offset)...)
		if err != nil {
			return err
		}
		variants := map[ID]int{}
		for rows.Next() {
			var other sql.NullInt64
			var coalesced bool
			var item BrowseRecord
			if q.Coalesce {
				err = rows.Scan(&page.Total, &coalesced, &other, &item.Photo)
			} else {
				item, err = scanBrowseRecord(rows, &page.Total, &coalesced, &other)
			}
			if err != nil {
				return errors.Join(err, rows.Close())
			}
			otherID, err := optionalID(other)
			if err != nil {
				return errors.Join(err, rows.Close())
			}
			if otherID != nil {
				variants[*otherID] = len(page.Items)
			}
			item.Coalesced = coalesced
			page.Items = append(page.Items, item)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		if len(page.Items) == 0 {
			if err := tx.QueryRowContext(ctx, projection+"SELECT count(*) FROM browsing"+where, args...).Scan(&page.Total); err != nil {
				return err
			}
		}
		if q.Coalesce {
			primaryIDs := map[ID]int{}
			for i, item := range page.Items {
				primaryIDs[item.Photo] = i
			}
			if err := hydrateBrowseRecords(ctx, tx, q.Root, primaryIDs, func(item BrowseRecord, index int) {
				item.Coalesced = page.Items[index].Coalesced
				page.Items[index] = item
			}); err != nil {
				return err
			}
		}
		if err := hydrateBrowseRecords(ctx, tx, "", variants, func(variant BrowseRecord, index int) {
			parent := &page.Items[index]
			primary := *parent
			primary.Variants = nil
			parent.Variants = []BrowseRecord{primary, variant}
		}); err != nil {
			return err
		}
		return tx.Commit()
	})
	return
}
