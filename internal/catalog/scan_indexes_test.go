package catalog

import (
	"context"
	"database/sql"
	"strings"
	"testing"
)

func TestIncrementalScanQueriesUseBoundedSeekIndexes(t *testing.T) {
	store, _ := testStore(t)
	for _, test := range []struct{ query, index string }{
		{`SELECT id FROM scan_entries WHERE job_id=1 AND epoch=1 AND state='pending' ORDER BY id LIMIT 101`, "scan_entry_state"},
		{`SELECT 1 FROM scan_entries WHERE job_id=1 AND epoch=1 AND path_key='photo.jpg'`, "scan_entry_path"},
		{`SELECT count(*) FROM scan_entries WHERE job_id=1 AND epoch=1 AND json_extract(signature,'$.Identity.Device')=1 AND json_extract(signature,'$.Identity.Inode')=2 AND json_extract(signature,'$.Birth')=3`, "scan_entry_identity"},
	} {
		err := store.read(context.Background(), func(ctx context.Context, db *sql.DB) error {
			rows, err := db.QueryContext(ctx, "EXPLAIN QUERY PLAN "+test.query)
			if err != nil {
				return err
			}
			defer rows.Close()
			var plan strings.Builder
			for rows.Next() {
				var id, parent, unused int
				var detail string
				if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
					return err
				}
				plan.WriteString(detail)
			}
			if !strings.Contains(plan.String(), test.index) || strings.Contains(plan.String(), "USE TEMP B-TREE") {
				t.Fatalf("unbounded incremental lookup (%s): %s", test.index, plan.String())
			}
			return rows.Err()
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
