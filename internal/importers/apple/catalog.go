package apple

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"

	_ "modernc.org/sqlite"
)

type Column struct {
	Name       string `json:"name"`
	Type       string `json:"type"`
	NotNull    bool   `json:"notNull"`
	PrimaryKey int    `json:"primaryKey"`
	Hidden     int    `json:"hidden"`
}
type Table struct {
	Name    string   `json:"name"`
	Columns []Column `json:"columns"`
}
type Catalog struct {
	Path          string  `json:"path"`
	Status        string  `json:"status"`
	SHA256        string  `json:"sha256"`
	SchemaSHA256  string  `json:"schemaSHA256"`
	WALIncluded   bool    `json:"walIncluded"`
	WALSHA256     string  `json:"walSHA256,omitempty"`
	UserVersion   int64   `json:"userVersion"`
	ApplicationID int64   `json:"applicationID"`
	Tables        []Table `json:"tables"`
	Views         int     `json:"views"`
	Indexes       int     `json:"indexes"`
	Triggers      int     `json:"triggers"`
}

func openSnapshot(ctx context.Context, path string) (*sql.DB, error) {
	u := url.URL{Scheme: "file", Path: path}
	q := u.Query()
	q.Set("mode", "ro")
	q.Add("_pragma", "query_only(1)")
	q.Add("_pragma", "trusted_schema(0)")
	q.Add("_pragma", "busy_timeout(1000)")
	q.Add("_pragma", "cache_size(-8192)")
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := db.PingContext(ctx); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return db, nil
}

func inspectCatalog(ctx context.Context, path string) (catalog Catalog, result error) {
	db, err := openSnapshot(ctx, path)
	if err != nil {
		return Catalog{}, err
	}
	defer func() { result = errors.Join(result, db.Close()) }()
	catalog = Catalog{Status: "unsupported-schema", Tables: []Table{}}
	var integrity string
	if err := db.QueryRowContext(ctx, "PRAGMA quick_check(1)").Scan(&integrity); err != nil {
		return Catalog{}, err
	}
	if integrity != "ok" {
		return Catalog{}, fmt.Errorf("snapshot integrity check failed: %s", integrity)
	}
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&catalog.UserVersion); err != nil {
		return Catalog{}, err
	}
	if err := db.QueryRowContext(ctx, "PRAGMA application_id").Scan(&catalog.ApplicationID); err != nil {
		return Catalog{}, err
	}
	rows, err := db.QueryContext(ctx, "SELECT type, name, tbl_name, coalesce(sql, '') FROM sqlite_schema ORDER BY type, name LIMIT 1001")
	if err != nil {
		return Catalog{}, err
	}
	type schemaObject struct{ Kind, Name, Table, SQL string }
	var objects []schemaObject
	schemaBytes := 0
	for rows.Next() {
		var object schemaObject
		if err := rows.Scan(&object.Kind, &object.Name, &object.Table, &object.SQL); err != nil {
			return Catalog{}, errors.Join(err, rows.Close())
		}
		if len(objects) == 1000 || len(object.SQL) > 1<<20 || len(object.Name) > 4096 {
			return Catalog{}, errors.Join(fmt.Errorf("catalog schema exceeds 1000 objects / 1 MiB per DDL budget"), rows.Close())
		}
		schemaBytes += len(object.SQL) + len(object.Name) + len(object.Table)
		if schemaBytes > 8<<20 {
			return Catalog{}, errors.Join(fmt.Errorf("catalog exceeds 8 MiB aggregate schema budget"), rows.Close())
		}
		objects = append(objects, object)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return Catalog{}, err
	}
	encoded, err := json.Marshal(objects)
	if err != nil {
		return Catalog{}, err
	}
	fingerprint := sha256.Sum256(encoded)
	catalog.SchemaSHA256 = hex.EncodeToString(fingerprint[:])
	columns := 0
	for _, object := range objects {
		switch object.Kind {
		case "view":
			catalog.Views++
		case "index":
			catalog.Indexes++
		case "trigger":
			catalog.Triggers++
		case "table":
			if strings.HasPrefix(object.Name, "sqlite_") {
				continue
			}
			table := Table{Name: object.Name, Columns: []Column{}}
			rows, err := db.QueryContext(ctx, "SELECT name, type, \"notnull\", pk, hidden FROM pragma_table_xinfo(?) ORDER BY cid LIMIT 10001", object.Name)
			if err != nil {
				return Catalog{}, err
			}
			for rows.Next() {
				var column Column
				if err := rows.Scan(&column.Name, &column.Type, &column.NotNull, &column.PrimaryKey, &column.Hidden); err != nil {
					return Catalog{}, errors.Join(err, rows.Close())
				}
				columns++
				if columns > 10_000 || len(column.Name) > 4096 || len(column.Type) > 4096 {
					return Catalog{}, errors.Join(fmt.Errorf("catalog exceeds column inventory budget"), rows.Close())
				}
				table.Columns = append(table.Columns, column)
			}
			if err := errors.Join(rows.Err(), rows.Close()); err != nil {
				return Catalog{}, err
			}
			catalog.Tables = append(catalog.Tables, table)
		}
	}
	return catalog, nil
}
