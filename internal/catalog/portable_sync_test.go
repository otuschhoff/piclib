package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestPortableSyncBaselinesAndUnrelatedTargetState(t *testing.T) {
	ctx := context.Background()
	s, _ := testStore(t)
	p, _, _, _, file := testGraph(t, s)
	portableExec(t, s, `INSERT INTO metadata_sync_baselines(file_id,target,sha256,fields_json) VALUES(?,'original',?,?)`,
		file.ID, strings.Repeat("a", 64), `{"location":{"private":"SECRET_BASELINE_GPS"}}`)
	g, err := s.ExportPortable(ctx, portableOptions(p.ID))
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(g)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "SECRET_BASELINE_GPS") {
		t.Fatal("opaque synchronization baseline exported")
	}
	if g.SchemaVersion != len(migrationNames) {
		t.Fatalf("portable schema not current: %d", g.SchemaVersion)
	}
	for _, kind := range []string{"baseline-only", "unrelated-user-state"} {
		t.Run(kind, func(t *testing.T) {
			dst, _ := testStore(t)
			before, err := dst.Info(ctx)
			if err != nil {
				t.Fatal(err)
			}
			table := "portable_unrelated_user_state"
			if kind == "baseline-only" {
				// Deliberately adversarial baseline-only target: even if an old
				// process bypassed foreign keys, import must not adopt its state.
				conn, err := dst.db.Conn(ctx)
				if err != nil {
					t.Fatal(err)
				}
				defer conn.Close()
				for _, statement := range []string{
					"PRAGMA foreign_keys=OFF",
					"INSERT INTO metadata_sync_baselines(file_id,target,sha256,fields_json) VALUES(1,'original','" + strings.Repeat("b", 64) + "','{}')",
					"PRAGMA foreign_keys=ON",
				} {
					if _, err := conn.ExecContext(ctx, statement); err != nil {
						t.Fatal(err)
					}
				}
				if err := conn.Close(); err != nil {
					t.Fatal(err)
				}
				table = "metadata_sync_baselines"
			} else {
				portableExec(t, dst, "CREATE TABLE portable_unrelated_user_state(value TEXT NOT NULL)")
				portableExec(t, dst, "INSERT INTO portable_unrelated_user_state VALUES('keep existing state')")
			}
			err = dst.ImportPortable(ctx, g, PortableImportOptions{MissingRootPath: filepath.Join(t.TempDir(), "missing")})
			if !errors.Is(err, ErrInvariant) {
				t.Fatalf("adopted existing target state: %v", err)
			}
			after, err := dst.Info(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if before.UUID != after.UUID || portableCount(t, dst, "photos") != 0 || portableCount(t, dst, "roots") != 0 || portableCount(t, dst, table) != 1 {
				t.Fatal("rejected import modified target identity or existing state")
			}
		})
	}
}
