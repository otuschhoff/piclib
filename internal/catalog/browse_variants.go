package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	"github.com/otuschhoff/piclib/internal/source"
)

const browseColumns = "id,private,managed,description,revision,file_id,root_id,path,status,format,width,height,capture_date,camera,signature,sha256,file_revision,date_key,date_bucket,date_precision,date_state,latitude,longitude,location_state,place,catalog_orientation"

func scanBrowseRecord(row scanner, prefix ...any) (item BrowseRecord, err error) {
	var file, root sql.NullInt64
	var signature, hash string
	var revision int64
	var orientation int
	err = row.Scan(append(prefix, &item.Photo, &item.Private, &item.Managed, &item.Description, &item.Revision, &file, &root, &item.Path, &item.Status, &item.Format, &item.Width, &item.Height, &item.CaptureDate, &item.Camera, &signature, &hash, &revision, &item.View.DateKey, &item.View.Bucket, &item.View.Precision, &item.View.DateState, &item.View.Latitude, &item.View.Longitude, &item.View.LocationState, &item.View.Place, &orientation)...)
	if err != nil {
		return
	}
	item.File, err = optionalID(file)
	if err != nil {
		return
	}
	item.Root, err = optionalID(root)
	if err != nil {
		return
	}
	var sig source.Signature
	if err = json.Unmarshal([]byte(signature), &sig); err != nil {
		return
	}
	if item.File != nil && item.Root != nil {
		item.Observed = ObservedFile{FileInstance: FileInstance{ID: *item.File, RootID: *item.Root, RelativePath: item.Path, Status: item.Status, Revision: revision}, PhotoID: item.Photo, Signature: sig, SHA256: hash, Orientation: orientation}
	}
	return
}

// Keep display associations separate from durable pairing and photo identities.
// Each direction must have exactly one candidate, even outside the active filter.
const browseVariantProjection = `,
variant_candidates AS MATERIALIZED (
SELECT id,file_id,format,
substr(path,length(rtrim(path,replace(path,'/','')))+1,
length(path)-length(rtrim(path,replace(path,'/','')))-CASE
WHEN (format='jpeg' AND lower(substr(path,-4))='.jpg') OR (format='orf' AND lower(substr(path,-4))='.orf') THEN 4
WHEN format='jpeg' AND lower(substr(path,-5))='.jpeg' THEN 5 END) AS stem,
unixepoch(substr(date_key,1,19)||'Z') AS seconds,CAST(substr(date_key,21,9) AS INTEGER) AS nanos,
unixepoch(substr(date_key,1,19)||'Z')/5 AS time_bucket
FROM all_browsing WHERE status='present' AND file_id IS NOT NULL AND format IN ('jpeg','orf')
AND date_state IN ('utc','assumed_utc') AND date_precision IN ('second','subsecond')),
variant_choices AS MATERIALIZED (
SELECT candidate.id,candidate.format,
(SELECT json_group_array(id) FROM (
SELECT other.id FROM json_each(json_array(candidate.time_bucket-1,candidate.time_bucket,candidate.time_bucket+1)) bucket
CROSS JOIN variant_candidates other
WHERE other.time_bucket=bucket.value
AND other.stem=candidate.stem AND other.format=CASE candidate.format WHEN 'jpeg' THEN 'orf' ELSE 'jpeg' END
AND candidate.stem!=''
AND other.seconds BETWEEN candidate.seconds-5 AND candidate.seconds+5
AND (other.seconds-candidate.seconds)*1000000000+other.nanos-candidate.nanos > -5000000000
AND (other.seconds-candidate.seconds)*1000000000+other.nanos-candidate.nanos < 5000000000
AND NOT EXISTS(SELECT 1 FROM raw_jpeg_pairs p WHERE p.ended_reason='unpaired'
AND ((p.raw_file_id=candidate.file_id AND p.jpeg_file_id=other.file_id)
OR (p.jpeg_file_id=candidate.file_id AND p.raw_file_id=other.file_id)))
AND NOT EXISTS(SELECT 1 FROM raw_jpeg_pairs p WHERE p.active=1
AND (p.raw_file_id IN (candidate.file_id,other.file_id) OR p.jpeg_file_id IN (candidate.file_id,other.file_id))
AND NOT ((p.raw_file_id=candidate.file_id AND p.jpeg_file_id=other.file_id)
OR (p.jpeg_file_id=candidate.file_id AND p.raw_file_id=other.file_id)))
LIMIT 2)) AS neighbors
FROM variant_candidates candidate),
variant_pairs AS MATERIALIZED (
SELECT raw.id AS raw_id,jpeg.id AS jpeg_id FROM variant_choices raw
JOIN variant_choices jpeg ON jpeg.id=json_extract(raw.neighbors,'$[0]')
WHERE raw.format='orf' AND jpeg.format='jpeg'
AND json_array_length(raw.neighbors)=1 AND json_array_length(jpeg.neighbors)=1
AND json_extract(jpeg.neighbors,'$[0]')=raw.id),
variant_links AS MATERIALIZED (
SELECT CASE side.value WHEN 0 THEN raw_id ELSE jpeg_id END AS id,
CASE side.value WHEN 0 THEN jpeg_id ELSE raw_id END AS other_id
FROM variant_pairs CROSS JOIN json_each('[0,1]') side)`

func browseRelation(ctx context.Context, tx *sql.Tx, q BrowseQuery) (projection, where string, args []any, err error) {
	var fullProjection bool
	where, args, fullProjection, err = browseWhere(ctx, tx, q)
	if err != nil {
		return
	}
	var rootArgs []any
	if !q.Coalesce {
		projection, rootArgs = scopedBrowseProjection(ctx, q.Root, "browsing", browseProjectionColumns)
		args = append(rootArgs, args...)
		return
	}
	projection, _ = scopedBrowseProjection(ctx, "", "all_browsing", browseSourceColumns+browseViewColumns)
	projection += browseVariantProjection
	if q.Root == "" && !fullProjection {
		projection += ", scoped_browsing AS NOT MATERIALIZED (SELECT * FROM all_browsing) "
	} else {
		var scoped string
		columns := browseSourceColumns + browseViewColumns
		if fullProjection {
			columns = browseProjectionColumns
		}
		scoped, rootArgs = scopedBrowseProjection(ctx, q.Root, "scoped_browsing", columns)
		projection += ", " + strings.TrimPrefix(scoped, "WITH ")
	}
	projection += ", filtered AS MATERIALIZED (SELECT id FROM scoped_browsing AS browsing" + where + `),
display_pairs AS MATERIALIZED (
SELECT raw_id,jpeg_id FROM variant_pairs
WHERE raw_id IN (SELECT id FROM filtered) AND jpeg_id IN (SELECT id FROM filtered)),
browsing AS NOT MATERIALIZED (
SELECT * FROM scoped_browsing WHERE id IN (SELECT id FROM filtered)
AND id NOT IN (SELECT raw_id FROM display_pairs)) `
	args = append(rootArgs, args...)
	where = " WHERE 1=1"
	return
}

func hydrateBrowseRecords(ctx context.Context, tx *sql.Tx, root ID, ids map[ID]int, accept func(BrowseRecord, int)) error {
	if len(ids) == 0 {
		return nil
	}
	projection, args := scopedBrowseProjection(ctx, root, "browsing", browseProjectionColumns)
	for id := range ids {
		args = append(args, id)
	}
	rows, err := tx.QueryContext(ctx, projection+" SELECT "+browseColumns+" FROM browsing WHERE id IN ("+strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")+")", args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		item, err := scanBrowseRecord(rows)
		if err != nil {
			return err
		}
		accept(item, ids[item.Photo])
	}
	return rows.Err()
}
