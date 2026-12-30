package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
)

type PhotoView struct {
	DateKey, Bucket, Precision, DateState string
	Latitude, Longitude                   float64
	LocationState, Place                  string
}

const (
	metadataFileScopeEnd = ` FROM file_instances f JOIN representations r ON r.id=f.representation_id
JOIN photo_versions v ON v.id=r.version_id JOIN photos subject ON subject.id=v.photo_id WHERE subject.id=`
	metadataFileScopeOrder = ` AND f.status!='retired'
ORDER BY (v.id=subject.preferred_version_id) DESC,(r.id=v.preferred_representation_id) DESC,(f.status='present') DESC,f.id LIMIT 1`
	metadataFallbackScopeEnd = ` FROM photos subject JOIN migration_visible_versions v ON v.photo_id=subject.id
LEFT JOIN migration_visible_representations r ON r.version_id=v.id WHERE subject.id=`
	metadataFallbackScopeOrder = ` ORDER BY (v.id=subject.preferred_version_id) DESC,(r.id=v.preferred_representation_id) DESC,v.id,r.id LIMIT 1`
)

func metadataScope(ctx context.Context, tx *sql.Tx, id ID) (version, representation sql.NullInt64, err error) {
	err = tx.QueryRowContext(ctx, `SELECT v.id,r.id`+metadataFileScopeEnd+`?`+metadataFileScopeOrder, id).Scan(&version, &representation)
	if errors.Is(err, sql.ErrNoRows) {
		err = tx.QueryRowContext(ctx, `SELECT v.id,r.id`+metadataFallbackScopeEnd+`?`+metadataFallbackScopeOrder, id).Scan(&version, &representation)
	}
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return
}

func refreshPhotoViews(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, "SELECT photo_id FROM view_dirty ORDER BY photo_id")
	if err != nil {
		return err
	}
	var ids []ID
	for rows.Next() {
		var id ID
		if err := rows.Scan(&id); err != nil {
			return errors.Join(err, rows.Close())
		}
		ids = append(ids, id)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	if len(ids) == 0 {
		return nil
	}
	var zone string
	if err := tx.QueryRowContext(ctx, "SELECT timezone FROM library_info").Scan(&zone); err != nil {
		return err
	}
	for _, id := range ids {
		v, r, err := metadataScope(ctx, tx, id)
		if err != nil {
			return err
		}
		view := PhotoView{Bucket: "unknown", DateState: "unknown", LocationState: "no_location"}
		for _, field := range []string{"capture_date", "location"} {
			values, err := readMetadataRows(ctx, tx, currentMetadataQuery, id, field, v, r)
			if err != nil {
				return err
			}
			selection, issue := chooseMetadata(values)
			state := ""
			switch {
			case len(values) > 128:
				state = "conflict"
			case errors.Is(issue, ErrNotFound):
				continue
			case errors.Is(issue, ErrMetadataConflict):
				state = "conflict"
			case issue != nil:
				return issue
			}
			if field == "capture_date" {
				if state != "" {
					view.Bucket = state
					view.DateState = state
					continue
				}
				input, err := decodeDate(selection.Value.Value)
				if err != nil {
					view.Bucket = "invalid"
					view.DateState = "invalid"
					continue
				}
				date, err := ResolveDate(input, zone)
				if err != nil {
					view.Bucket = "invalid"
					if errors.Is(err, ErrAmbiguousTime) || errors.Is(err, ErrNonexistentTime) {
						view.Bucket = "unresolved"
					}
					view.DateState = view.Bucket
					continue
				}
				view.Precision = input.Precision
				if input.Precision == "unknown" {
					continue
				}
				view.DateKey = input.Local
				view.Bucket = input.Local
				view.DateState = "partial"
				if date.UTC != nil {
					instant, err := time.Parse(time.RFC3339Nano, *date.UTC)
					if err != nil {
						return err
					}
					view.DateKey = instant.Format("2006-01-02T15:04:05.000000000Z")
					view.Bucket = (*date.UTC)[:10]
					view.DateState = "utc"
					if date.AssumedUTC {
						view.DateState = "assumed_utc"
					}
				}
			} else {
				if state != "" {
					view.LocationState = state
					continue
				}
				var location Location
				if err := json.Unmarshal(selection.Value.Value, &location); err != nil {
					view.LocationState = "invalid"
					continue
				}
				if err := location.validate(); err != nil {
					view.LocationState = "invalid"
					continue
				}
				if location.Latitude == nil {
					continue
				}
				view.Latitude = *location.Latitude
				view.Longitude = *location.Longitude
				view.Place = location.Place
				view.LocationState = "located"
			}
		}
		var lat, lon any
		if view.LocationState == "located" {
			lat = view.Latitude
			lon = view.Longitude
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO photo_views VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(photo_id) DO UPDATE SET date_key=excluded.date_key,date_bucket=excluded.date_bucket,date_precision=excluded.date_precision,date_state=excluded.date_state,latitude=excluded.latitude,longitude=excluded.longitude,location_state=excluded.location_state,place=excluded.place`, id, view.DateKey, view.Bucket, view.Precision, view.DateState, lat, lon, view.LocationState, view.Place); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, "DELETE FROM view_dirty")
	return err
}

type Bounds struct{ South, West, North, East float64 }

// Near selects an inclusive great-circle radius on the mean-radius Earth.
type Near struct{ Latitude, Longitude, RadiusKm float64 }

const earthRadiusKm = 6371.0088

func (n Near) Validate() error {
	if err := (Bounds{South: n.Latitude, North: n.Latitude, West: n.Longitude, East: n.Longitude}).Validate(); err != nil {
		return err
	}
	if math.IsNaN(n.RadiusKm) || math.IsInf(n.RadiusKm, 0) || n.RadiusKm <= 0 || n.RadiusKm > math.Pi*earthRadiusKm {
		return fmt.Errorf("%w: radius must be positive and at most %.6f km", ErrInvariant, math.Pi*earthRadiusKm)
	}
	return nil
}

func mapCell(key string) (row, column int, err error) {
	if _, err = fmt.Sscanf(key, "%d:%d", &row, &column); err != nil || row < 0 || row > 17 || column < 0 || column > 35 || key != fmt.Sprintf("%+04d:%+04d", row, column) {
		return 0, 0, fmt.Errorf("%w: invalid map cell", ErrInvariant)
	}
	return
}

func (b Bounds) Validate() error {
	for _, v := range []float64{b.South, b.West, b.North, b.East} {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return fmt.Errorf("%w: nonfinite bounds", ErrInvariant)
		}
	}
	if b.South < -90 || b.North > 90 || b.South > b.North || b.West < -180 || b.West > 180 || b.East < -180 || b.East > 180 {
		return fmt.Errorf("%w: invalid geographic bounds", ErrInvariant)
	}
	return nil
}

func viewWhere(q BrowseQuery) (string, []any) {
	where := ""
	args := []any{}
	if q.DateFrom != "" || q.DateTo != "" {
		// Partial dates deliberately do not invent an instant or an overlap.
		where += " AND id IN (SELECT photo_id FROM photo_views WHERE date_state IN ('utc','assumed_utc')"
		if q.DateFrom != "" {
			where += " AND date_key>=?"
			args = append(args, q.DateFrom+"T00:00:00.000000000Z")
		}
		if q.DateTo != "" {
			where += " AND date_key<=?"
			args = append(args, q.DateTo+"T23:59:59.999999999Z")
		}
		where += ")"
	}
	if q.Near != nil {
		// Haversine is periodic across the dateline and remains stable near poles.
		where += ` AND id IN (SELECT photo_id FROM photo_views WHERE location_state='located'
AND 2*atan2(sqrt(min(1.0,max(0.0,
pow(sin(radians(latitude-?)/2),2)+cos(radians(?))*cos(radians(latitude))*pow(sin(radians(longitude-?)/2),2)))),
sqrt(max(0.0,1.0-min(1.0,max(0.0,
pow(sin(radians(latitude-?)/2),2)+cos(radians(?))*cos(radians(latitude))*pow(sin(radians(longitude-?)/2),2))))))*?<=?)`
		n := q.Near
		args = append(args, n.Latitude, n.Latitude, n.Longitude, n.Latitude, n.Latitude, n.Longitude, earthRadiusKm, n.RadiusKm)
	}
	for _, filter := range []struct {
		ids []string
		all bool
	}{{q.PersonAny, false}, {q.PersonAll, true}} {
		if len(filter.ids) == 0 {
			continue
		}
		where += ` AND id IN (SELECT v.photo_id FROM faces f JOIN people pe ON pe.id=f.person_id
JOIN representations r ON r.id=f.representation_id JOIN photo_versions v ON v.id=r.version_id
WHERE f.deleted=0 AND pe.deleted=0 AND f.person_id IN (` + strings.TrimSuffix(strings.Repeat("?,", len(filter.ids)), ",") + ")"
		for _, id := range filter.ids {
			args = append(args, id)
		}
		if q.FaceState != "" {
			where += " AND f.state=?"
			args = append(args, q.FaceState)
		}
		if filter.all {
			where += " GROUP BY v.photo_id HAVING count(DISTINCT f.person_id)=?"
			args = append(args, len(filter.ids))
		}
		where += ")"
	}
	if q.Cell != "" {
		row, column, _ := mapCell(q.Cell)
		north, east := "<", "<"
		if row == 17 {
			north = "<="
		}
		if column == 35 {
			east = "<="
		}
		where += " AND id IN (SELECT photo_id FROM photo_views WHERE location_state='located' AND latitude>=? AND latitude" + north + "? AND longitude>=? AND longitude" + east + "?)"
		args = append(args, row*10-90, row*10-80, column*10-180, column*10-170)
	}
	if q.Bucket != "" {
		if value, partial := strings.CutPrefix(q.Bucket, "partial:"); partial {
			where += " AND id IN (SELECT photo_id FROM photo_views WHERE date_state='partial' AND date_bucket=?)"
			args = append(args, value)
		} else if strings.Contains(q.Bucket, "-") || len(q.Bucket) == 4 {
			where += " AND id IN (SELECT photo_id FROM photo_views WHERE date_bucket=? OR date_bucket LIKE ?)"
			args = append(args, q.Bucket, q.Bucket+"-%")
		} else {
			where += " AND id IN (SELECT photo_id FROM photo_views WHERE date_bucket=?)"
			args = append(args, q.Bucket)
		}
	}
	if q.NoLocation {
		where += " AND id IN (SELECT photo_id FROM photo_views WHERE location_state!='located')"
	}
	if q.Bounds != nil {
		where += " AND id IN (SELECT photo_id FROM photo_views WHERE location_state='located' AND latitude BETWEEN ? AND ? AND "
		args = append(args, q.Bounds.South, q.Bounds.North)
		if q.Bounds.West <= q.Bounds.East {
			where += "longitude BETWEEN ? AND ?)"
		} else {
			where += "(longitude>=? OR longitude<=?))"
		}
		args = append(args, q.Bounds.West, q.Bounds.East)
	}
	if q.Person != "" || q.FaceState != "" {
		where += ` AND id IN (SELECT v.photo_id FROM faces f JOIN representations r ON r.id=f.representation_id JOIN photo_versions v ON v.id=r.version_id WHERE f.deleted=0`
		if q.Person != "" {
			where += " AND f.person_id=?"
			args = append(args, q.Person)
		}
		if q.FaceState != "" {
			where += " AND f.state=?"
			args = append(args, q.FaceState)
		}
		where += ")"
	}
	if q.Place != "" {
		where += " AND id IN (SELECT photo_id FROM photo_views WHERE instr(lower(place),lower(?))>0)"
		args = append(args, q.Place)
	}
	return where, args
}

func browseWhere(ctx context.Context, tx *sql.Tx, q BrowseQuery) (string, []any, bool, error) {
	where := " WHERE 1=1"
	args := []any{}
	fullProjection := q.Search != "" || q.Album != "" || q.Storage != ""
	if q.Name != "" {
		where += " AND instr(lower(substr(path,length(rtrim(path,replace(path,'/','')))+1)),lower(?))>0"
		args = append(args, q.Name)
	}
	if q.Dir != "" {
		dir := normalizeDirFilter(q.Dir)
		dirCond := "instr(lower(rtrim(rtrim(fi.relative_path,replace(fi.relative_path,'/','')),'/')),lower(?))>0"
		if dir == "." {
			dirCond = "fi.relative_path!='' AND instr(fi.relative_path,'/')=0"
		}
		where += " AND EXISTS(SELECT 1 FROM file_instances fi JOIN representations ri ON ri.id=fi.representation_id JOIN photo_versions vi ON vi.id=ri.version_id JOIN roots rt ON rt.id=fi.root_id WHERE vi.photo_id=browsing.id AND fi.status!='retired' AND rt.forgotten=0 AND " + dirCond
		if dir != "." {
			args = append(args, dir)
		}
		if q.Root != "" {
			where += " AND fi.root_id=?"
			args = append(args, q.Root)
		}
		switch q.Storage {
		case "managed":
			where += " AND rt.kind='managed'"
		case "unmanaged":
			where += " AND rt.kind!='managed'"
		}
		where += ")"
	}
	albumWhere := ""
	albumArgs := []any{}
	smartCount := 0
	for _, filter := range []struct {
		ids []ID
		all bool
	}{{q.AlbumAny, false}, {q.AlbumAll, true}} {
		var conditions []string
		var manualIDs []ID
		var smartArgs []any
		for _, id := range filter.ids {
			album, err := scanAlbum(tx.QueryRowContext(ctx, "SELECT "+albumColumns+" FROM albums WHERE id=? AND deleted=0", id))
			if err != nil {
				return "", nil, false, err
			}
			switch album.Kind {
			case "manual":
				manualIDs = append(manualIDs, id)
			case "smart":
				smartCount++
				if smartCount > 8 {
					return "", nil, false, fmt.Errorf("%w: select at most 8 smart albums", ErrInvariant)
				}
				fullProjection = fullProjection || album.Rule.Search != "" || album.Rule.Year != ""
				extra, values := smartWhere(album.Rule)
				conditions = append(conditions, "(1=1"+extra+")")
				smartArgs = append(smartArgs, values...)
			default:
				return "", nil, false, fmt.Errorf("%w: choose an album, not a folder", ErrInvariant)
			}
		}
		if len(manualIDs) != 0 {
			condition := "id IN (SELECT photo_id FROM album_photos WHERE album_id IN (" + strings.TrimSuffix(strings.Repeat("?,", len(manualIDs)), ",") + ")"
			for _, id := range manualIDs {
				albumArgs = append(albumArgs, id)
			}
			if filter.all {
				condition += " GROUP BY photo_id HAVING count(DISTINCT album_id)=?"
				albumArgs = append(albumArgs, len(manualIDs))
			}
			conditions = append([]string{condition + ")"}, conditions...)
		}
		albumArgs = append(albumArgs, smartArgs...)
		if len(conditions) != 0 {
			operator := " OR "
			if filter.all {
				operator = " AND "
			}
			albumWhere += " AND " + balancedConditions(conditions, operator)
		}
	}
	for _, filter := range []struct {
		ids  []ID
		mode string
	}{{q.TagAny, "any"}, {q.TagAll, "all"}, {q.TagExclude, "exclude"}} {
		if len(filter.ids) == 0 {
			continue
		}
		params := make([]string, len(filter.ids))
		for i, id := range filter.ids {
			params[i] = "?"
			args = append(args, id)
		}
		condition := `SELECT photo_id FROM photo_tags WHERE tag_id IN (` + strings.Join(params, ",") + `)`
		if filter.mode == "all" {
			condition += ` GROUP BY photo_id HAVING count(DISTINCT tag_id)=?`
			args = append(args, len(filter.ids))
		}
		operator := " IN "
		if filter.mode == "exclude" {
			operator = " NOT IN "
		}
		where += " AND id" + operator + "(" + condition + ")"
	}
	if q.Search != "" {
		extra, values := searchWhere(q.Search, true)
		where += extra
		args = append(args, values...)
	}
	for _, filter := range []struct {
		column string
		value  string
	}{{"format", q.Format}, {"status", q.Status}, {"root_id", string(q.Root)}} {
		if filter.value != "" {
			where += " AND " + filter.column + "=?"
			args = append(args, filter.value)
		}
	}
	switch q.Storage {
	case "managed":
		where += " AND managed=1"
	case "unmanaged":
		where += " AND managed=0 AND file_id IS NOT NULL"
	}
	if q.Album != "" {
		album, err := scanAlbum(tx.QueryRowContext(ctx, "SELECT "+albumColumns+" FROM albums WHERE id=? AND deleted=0", q.Album))
		if err != nil {
			return "", nil, false, err
		}
		switch album.Kind {
		case "manual":
			where += " AND id IN (SELECT photo_id FROM album_photos WHERE album_id=?)"
			args = append(args, q.Album)
		case "smart":
			if smartCount >= 8 {
				return "", nil, false, fmt.Errorf("%w: select at most 8 smart albums", ErrInvariant)
			}
			if q.Sort == "album" {
				return "", nil, false, fmt.Errorf("%w: custom order requires a manual album", ErrInvariant)
			}
			extra, values := smartWhere(album.Rule)
			where += extra
			args = append(args, values...)
		default:
			return "", nil, false, fmt.Errorf("%w: choose an album, not a folder", ErrInvariant)
		}
	}
	extra, values := viewWhere(q)
	where += extra + albumWhere
	args = append(append(args, values...), albumArgs...)
	if selection := q.Places.normalized(); selection != (PlaceFilter{}) {
		ids, err := matchingPlaceIDs(ctx, tx, selection)
		if err != nil {
			return "", nil, false, err
		}
		where += " AND id IN (SELECT value FROM json_each(?))"
		args = append(args, ids)
	}
	return where, args, fullProjection, nil
}

// Balance multi-album predicates instead of building left-deep SQL expressions.
func balancedConditions(conditions []string, operator string) string {
	if len(conditions) == 1 {
		return conditions[0]
	}
	middle := len(conditions) / 2
	return "(" + balancedConditions(conditions[:middle], operator) + operator + balancedConditions(conditions[middle:], operator) + ")"
}

type ViewGroup struct {
	Key                 string
	Count               int64
	Latitude, Longitude float64
}
type ViewGroups struct {
	Groups   []ViewGroup
	Revision int64
	More     bool
}

func (s *Store) ViewGroups(ctx context.Context, q BrowseQuery, kind, level, after string) (out ViewGroups, err error) {
	if err = q.Validate(); err != nil {
		return
	}
	if kind != "timeline" && kind != "places" && kind != "dirs" {
		return out, fmt.Errorf("%w: invalid view", ErrInvariant)
	}
	if level != "year" && level != "month" && level != "day" {
		return out, fmt.Errorf("%w: invalid grouping", ErrInvariant)
	}
	afterLimit := 128
	if kind == "dirs" {
		afterLimit = 512
	}
	if len(after) > afterLimit {
		return out, fmt.Errorf("%w: invalid group cursor", ErrInvariant)
	}
	out.Groups = []ViewGroup{}
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) (result error) {
		tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return err
		}
		defer func() { result = errors.Join(result, rollback(tx)) }()
		if err := tx.QueryRowContext(ctx, "SELECT revision FROM catalog_clock").Scan(&out.Revision); err != nil {
			return err
		}
		if q.Revision != 0 && q.Revision != out.Revision {
			return ErrStaleCursor
		}
		projection, where, args, err := browseRelation(ctx, tx, q)
		if err != nil {
			return err
		}
		length := 10
		if level == "year" {
			length = 4
		}
		if level == "month" {
			length = 7
		}
		key := fmt.Sprintf("CASE WHEN date_state='partial' AND length(date_bucket)<%d THEN 'partial:'||date_bucket WHEN date_state IN ('utc','assumed_utc','partial') THEN substr(date_bucket,1,%d) ELSE date_bucket END", length, length)
		latExpr, lonExpr := "0", "0"
		if kind == "places" {
			// A fixed offline atlas clusters at 10-degree cells. Bounds select the linked grid.
			key = "CASE WHEN location_state='located' THEN printf('%+04d:%+04d',min(17,CAST(floor((latitude+90)/10) AS INTEGER)),min(35,CAST(floor((longitude+180)/10) AS INTEGER))) ELSE 'no_location' END"
			latExpr = "avg(CASE WHEN location_state='located' THEN latitude END)"
			lonExpr = "avg(CASE WHEN location_state='located' THEN longitude END)"
		}
		if kind == "dirs" {
			key = "CASE WHEN path='' THEN '' WHEN instr(path,'/')>0 THEN rtrim(rtrim(path,replace(path,'/','')),'/') ELSE '.' END"
		}
		query := projection + "SELECT group_key,n,coalesce(lat,0),coalesce(lon,0) FROM (SELECT " + key + " AS group_key,count(*) AS n," + latExpr + " AS lat," + lonExpr + " AS lon FROM browsing" + where + " GROUP BY group_key) AS groups WHERE group_key>? ORDER BY group_key LIMIT 201"
		rows, err := tx.QueryContext(ctx, query, append(args, after)...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var group ViewGroup
			if err := rows.Scan(&group.Key, &group.Count, &group.Latitude, &group.Longitude); err != nil {
				return errors.Join(err, rows.Close())
			}
			out.Groups = append(out.Groups, group)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		out.More = len(out.Groups) > 200
		if out.More {
			out.Groups = out.Groups[:200]
		}
		return tx.Commit()
	})
	return
}
