package catalog

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

func BenchmarkViewProjectionBackfill100k(b *testing.B) {
	s, err := Open(context.Background(), filepath.Join(b.TempDir(), "state"))
	if err != nil {
		b.Fatal(err)
	}
	defer s.Close()
	if _, err := s.db.Exec(`WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<100000) INSERT INTO photos(description) SELECT 'Synthetic date fixture' FROM n;
INSERT INTO metadata_values(photo_id,field,value_json,source_kind,source_ref,source_revision,accepted) SELECT id,'capture_date','{"original":"2024","local":"2024-01-01T00:00:00","precision":"second","offsetMinutes":0}','embedded','synthetic','1',1 FROM photos;`); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for range b.N {
		if err := s.writeTimeout(context.Background(), projectionMaintenanceTimeout, func(ctx context.Context, tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO view_dirty SELECT id FROM photos")
			return err
		}); err != nil {
			b.Fatal(err)
		}
	}
}
