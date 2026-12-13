package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/otuschhoff/piclib/internal/geography"
)

type PlaceFilter struct {
	Country, City, Name string
}

func (f PlaceFilter) Validate() error {
	if !validPlaceLabels(f.Country, f.City, f.Name) {
		return fmt.Errorf("invalid country, city or place name")
	}
	return nil
}

func validPlaceLabels(country, city, place string) bool {
	return text(country, 256) && text(city, 256) && text(place, 256)
}

func (f PlaceFilter) normalized() PlaceFilter {
	return PlaceFilter{
		Country: strings.TrimSpace(f.Country),
		City:    strings.TrimSpace(f.City),
		Name:    strings.TrimSpace(f.Name),
	}
}

type PlaceChoices struct {
	Countries, Cities, Places []string
}

// PlaceChoices lists all visible countries, cities within the selected country,
// and named places matching both selections.
func (s *Store) PlaceChoices(ctx context.Context, filter PlaceFilter) (PlaceChoices, error) {
	if err := filter.Validate(); err != nil {
		return PlaceChoices{}, err
	}
	filter = filter.normalized()
	countries, cities, places := map[string]bool{}, map[string]bool{}, map[string]bool{}
	err := s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		return visitPhotoPlaces(ctx, db, true, func(_ int64, labels PlaceFilter) {
			if labels.Country != "" {
				countries[labels.Country] = true
			}
			if filter.Country != "" && filter.Country != labels.Country {
				return
			}
			if labels.City != "" {
				cities[labels.City] = true
			}
			if (filter.City == "" || filter.City == labels.City) && labels.Name != "" {
				places[labels.Name] = true
			}
		})
	})
	return PlaceChoices{
		Countries: sortedPlaceLabels(countries),
		Cities:    sortedPlaceLabels(cities),
		Places:    sortedPlaceLabels(places),
	}, err
}

func sortedPlaceLabels(labels map[string]bool) []string {
	out := slices.Sorted(maps.Keys(labels))
	if out == nil {
		return []string{}
	}
	return out
}

func matchingPlaceIDs(ctx context.Context, tx *sql.Tx, filter PlaceFilter) (string, error) {
	// Bind SQLite's integer IDs, not the public base-32 tokens, in a single
	// JSON parameter so large result sets do not hit SQLite's variable limit.
	ids := []int64{}
	err := visitPhotoPlaces(ctx, tx, filter.Country != "" || filter.City != "", func(id int64, labels PlaceFilter) {
		if filter.Country != "" && filter.Country != labels.Country {
			return
		}
		if filter.City != "" && filter.City != labels.City {
			return
		}
		if filter.Name != "" && filter.Name != labels.Name {
			return
		}
		ids = append(ids, id)
	})
	if err != nil {
		return "", err
	}
	data, err := json.Marshal(ids)
	if err != nil {
		return "", fmt.Errorf("encode matching photo IDs: %w", err)
	}
	return string(data), nil
}

type placeQueryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

// Reuse the metadata scope and precedence of photo views, without persisting
// inferred labels or adding columns. An invalid or conflicting selected
// location is never substituted with an older source.
const visiblePhotoLocations = `
SELECT p.id, (
  WITH scope(ids) AS MATERIALIZED (
    SELECT coalesce(
      (SELECT json_array(v.id,r.id)` + metadataFileScopeEnd + `p.id` + metadataFileScopeOrder + `),
      (SELECT json_array(v.id,r.id)` + metadataFallbackScopeEnd + `p.id` + metadataFallbackScopeOrder + `),
      '[null,null]')
  ), current AS (
    SELECT m.value_json,
      row_number() OVER (PARTITION BY m.version_id,m.representation_id,m.source_kind,m.source_ref ORDER BY m.id DESC) AS ordinal,
      CASE
        WHEN m.source_kind='user' AND m.source_ref='piclib:override' AND m.version_id IS NULL AND m.representation_id IS NULL THEN 0
        WHEN m.source_kind='user' THEN 1 WHEN m.source_kind='sidecar' THEN 2
        WHEN m.source_kind='source_catalog' THEN 3 WHEN m.source_kind='embedded' THEN 4
        WHEN m.source_kind='inferred' THEN 5 ELSE 6
      END AS priority
    FROM metadata_values m CROSS JOIN scope
    WHERE m.photo_id=p.id AND m.field='location' AND m.accepted=1
      AND (m.version_id IS NULL OR m.version_id=json_extract(scope.ids,'$[0]'))
      AND (m.representation_id IS NULL OR m.representation_id=json_extract(scope.ids,'$[1]'))
  ), ranked AS MATERIALIZED (SELECT value_json,priority FROM current WHERE ordinal=1 LIMIT 129)
  SELECT CASE WHEN count(DISTINCT value_json)=1 AND (SELECT count(*) FROM ranked)<=128 THEN min(value_json) END
  FROM ranked WHERE priority=(SELECT min(priority) FROM ranked)
)
FROM photos p
JOIN photo_views pv ON pv.photo_id=p.id
WHERE p.deleted=0 AND (p.private=0 OR ?)
  AND pv.location_state IN ('located','no_location')
  AND EXISTS (SELECT 1 FROM metadata_values m WHERE m.photo_id=p.id AND m.field='location' AND m.accepted=1)`

func visitPhotoPlaces(
	ctx context.Context,
	q placeQueryer,
	infer bool,
	visit func(int64, PlaceFilter),
) error {
	rows, err := q.QueryContext(ctx, visiblePhotoLocations, privateAccess(ctx))
	if err != nil {
		return fmt.Errorf("query visible photo locations: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var raw sql.NullString
		if err := rows.Scan(&id, &raw); err != nil {
			return fmt.Errorf("scan visible photo location: %w", err)
		}
		if !raw.Valid {
			continue
		}
		var loc Location
		if err := json.Unmarshal([]byte(raw.String), &loc); err != nil {
			continue
		}
		if err := loc.validate(); err != nil {
			continue
		}
		labels := (PlaceFilter{Country: loc.Country, City: loc.City, Name: loc.Place}).normalized()
		if infer && loc.Latitude != nil && (labels.Country == "" || labels.City == "") {
			country, city, err := geography.Lookup(*loc.Latitude, *loc.Longitude)
			if err != nil {
				return fmt.Errorf("resolve offline photo location: %w", err)
			}
			if labels.Country == "" {
				labels.Country = country
			}
			if labels.City == "" {
				labels.City = city
			}
		}
		visit(id, labels)
	}
	return rows.Err()
}
