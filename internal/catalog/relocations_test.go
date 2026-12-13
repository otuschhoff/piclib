package catalog

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/otuschhoff/piclib/internal/source"
)

func TestStrongIdentityRelocationUsesIndexedPerEntryLookups(t *testing.T) {
	s, _ := testStore(t)
	rows, err := s.db.QueryContext(t.Context(), "EXPLAIN QUERY PLAN "+strongIdentityCandidates, 1, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	joined := strings.ReplaceAll(strings.Join(plan, "\n"), "USING COVERING INDEX", "USING INDEX")
	for _, step := range plan {
		if strings.Contains(step, "SEARCH other") && strings.HasSuffix(step, "(job_id=? AND epoch=?)") {
			t.Fatal("identity uniqueness scanned the whole inventory", joined)
		}
	}
	if len(plan) == 0 || !strings.Contains(plan[0], "SEARCH e USING INDEX scan_entry_state") ||
		!strings.Contains(joined, "SEARCH o USING INDEX observation_stable_identity (<expr>=? AND inode=? AND birth=?)") {
		t.Fatal("relocation no longer drives indexed identity seeks from each ready entry", joined)
	}
}

func TestStrongIdentityRelocationReferenceBudget(t *testing.T) {
	if os.Getenv("PICLIB_SCAN_PERF") != "1" {
		t.Skip("set PICLIB_SCAN_PERF=1 for synthetic relocation acceptance")
	}
	for _, name := range []string{"unchanged", "new-identities", "moved", "stable-renumbered-moved"} {
		t.Run(name, func(t *testing.T) {
			s, root, run := finishingFixture(t, 9000)
			if _, err := s.db.ExecContext(t.Context(), `INSERT INTO scan_entries(job_id,relative_path,path_key,epoch,kind,state,signature,sha256,extraction)
SELECT ?,f.relative_path,f.path_key,?,'image','ready',o.signature,o.sha256,o.extraction
FROM file_instances f JOIN file_observations o ON o.file_id=f.id WHERE f.root_id=?`, run.JobID, run.Epoch, root.ID); err != nil {
				t.Fatal(err)
			}
			if err := s.FinishInventory(t.Context(), run, func() error { return nil }); err != nil {
				t.Fatal(err)
			}
			query := ""
			switch name {
			case "new-identities":
				query = `UPDATE scan_entries SET signature=json_set(signature,'$.Identity.Inode',json_extract(signature,'$.Identity.Inode')+1000000)`
			case "stable-renumbered-moved":
				if _, err := s.db.ExecContext(t.Context(), `UPDATE file_observations SET signature=json_set(signature,'$.VolumeUUID','stable-fixture-volume')`); err != nil {
					t.Fatal(err)
				}
				if _, err := s.db.ExecContext(t.Context(), `UPDATE scan_entries SET signature=json_set(signature,'$.VolumeUUID','stable-fixture-volume','$.Identity.Device',json_extract(signature,'$.Identity.Device')+1)`); err != nil {
					t.Fatal(err)
				}
				fallthrough
			case "moved":
				query = `UPDATE scan_entries SET relative_path='moved/'||relative_path,path_key='moved/'||path_key`
			}
			if query != "" {
				if _, err := s.db.ExecContext(t.Context(), query); err != nil {
					t.Fatal(err)
				}
			}
			verified := 0
			start := time.Now()
			err := s.RelocateStrongIdentities(t.Context(), run, func(string, source.Signature) error {
				verified++
				return nil
			})
			t.Log("relocation elapsed", time.Since(start), "verified moves", verified, "error", err)
			if err != nil {
				t.Fatal(err)
			}
			if name == "moved" || name == "stable-renumbered-moved" {
				if verified != 9000 {
					t.Fatal("large relocation was truncated", verified)
				}
				var matched int
				signatureMatch := "o.signature=e.signature"
				if name == "stable-renumbered-moved" {
					signatureMatch = "json_remove(o.signature,'$.Identity.Device')=json_remove(e.signature,'$.Identity.Device')"
				}
				if err := s.db.QueryRowContext(t.Context(), `SELECT count(*) FROM scan_decisions d
JOIN scan_entries e ON e.id=d.entry_id JOIN file_instances f ON f.id=d.file_id
JOIN file_observations o ON o.file_id=f.id
WHERE e.job_id=? AND e.epoch=? AND d.action='identity_relocation' AND f.root_id=?
AND f.relative_path=e.relative_path AND f.path_key=e.path_key AND f.status='present'
AND `+signatureMatch, run.JobID, run.Epoch, root.ID).Scan(&matched); err != nil {
					t.Fatal(err)
				}
				if matched != 9000 {
					t.Fatal("relocations did not persist every path, identity and decision", matched)
				}
			} else if verified != 0 {
				t.Fatal("non-moves were treated as moves", verified)
			}
		})
	}
}
