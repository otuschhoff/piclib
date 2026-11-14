package catalog

import (
	"context"
	"database/sql"
	"strings"
	"testing"
)

func TestStatisticsRecordsTitlePreservesCaptionAndFallsBackPerInstance(t *testing.T) {
	store := statisticsFixture(t)
	ctx := context.Background()
	if err := store.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE photos SET description='' WHERE id=1;
			UPDATE photos SET description=char(9)||' '||char(10) WHERE id=2;
			UPDATE photos SET description='  Meaningful caption  ' WHERE id=3;
			UPDATE file_instances SET relative_path='private/subfolder/first.jpg',path_key='private/subfolder/first.jpg' WHERE id=1;
			UPDATE file_instances SET relative_path='private/subfolder/two.jpg',path_key='private/subfolder/two.jpg' WHERE id=2;
			UPDATE file_instances SET relative_path='other/subfolder/三.raw',path_key='other/subfolder/三.raw' WHERE id=3;`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	snapshot := requireStatisticsReconcile(t, store)
	want := map[ID]string{"1": "first.jpg", "2": "two.jpg", "3": "三.raw", "4": "  Meaningful caption  ", "5": "Offline", "6": "empty.jpg"}
	for _, legacy := range []bool{false, true} {
		name := "rebuilt"
		if legacy {
			name = "legacy_cached_generation"
		}
		t.Run(name, func(t *testing.T) {
			if legacy {
				if err := store.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
					_, err := tx.ExecContext(ctx, `UPDATE statistics_files SET data=json_set(data,'$.Title',char(9)||' '||char(10)) WHERE file_id IN (1,2,3,6)`)
					return err
				}); err != nil {
					t.Fatal(err)
				}
			}
			page, err := store.StatisticsRecords(ctx, StatisticsRecordsQuery{Category: "tracked", Generation: snapshot.Generation, Limit: 200})
			if err != nil || len(page.Records) != len(want) {
				t.Fatal(err, page)
			}
			for _, record := range page.Records {
				if record.Title != want[record.FileID] || strings.Contains(record.Title, "subfolder") || strings.Contains(record.Title, "/not-mounted") {
					t.Fatal("incorrect caption or private path disclosure", record)
				}
			}
		})
	}
}
