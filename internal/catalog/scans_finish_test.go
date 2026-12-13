package catalog

import (
	"context"
	"errors"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/otuschhoff/piclib/internal/source"
)

func finishingFixture(t *testing.T, photos int) (*Store, AuthorizedRoot, Scan) {
	t.Helper()
	s := statisticsReferenceCatalog(t, photos)
	root, err := s.AuthorizedRoot(t.Context(), "1")
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.CreateScan(t.Context(), root, "reference-finishing-stage", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.ClaimJobItem(t.Context(), ScanKind, "metadata"); err != nil {
		t.Fatal(err)
	}
	if err := s.BeginInventory(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	run, err := s.Scan(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return s, root, run
}

func stageReferenceAbsent(t *testing.T, s *Store, run Scan) {
	t.Helper()
	if _, err := s.db.ExecContext(t.Context(), "INSERT INTO scan_absent(job_id,file_id) SELECT ?,id FROM file_instances WHERE root_id=?", run.JobID, run.RootID); err != nil {
		t.Fatal(err)
	}
}

func presentReferenceFiles(t *testing.T, s *Store, root ID) int {
	t.Helper()
	var count int
	if err := s.db.QueryRowContext(t.Context(), "SELECT count(*) FROM file_instances WHERE root_id=? AND status='present'", root).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func TestAbsentReconciliationRequiresValidationAndUsesBoundedPages(t *testing.T) {
	s, root, run := finishingFixture(t, 301)
	stageReferenceAbsent(t, s, run)
	available := func() error { return nil }
	before := presentReferenceFiles(t, s, root.ID)
	other := presentReferenceFiles(t, s, "2")
	if _, err := s.ReconcileAbsentBatch(t.Context(), run, "", available); !errors.Is(err, ErrConflict) {
		t.Fatal("incomplete inventory permitted missing updates", err)
	}
	if presentReferenceFiles(t, s, root.ID) != before {
		t.Fatal("incomplete inventory modified files")
	}
	if err := s.FinishInventory(t.Context(), run, available); err != nil {
		t.Fatal(err)
	}
	if presentReferenceFiles(t, s, root.ID) != before {
		t.Fatal("inventory admission performed an unbounded update")
	}
	current, err := s.Scan(t.Context(), run.JobID)
	if err != nil || !current.InventoryComplete || current.State != "reconciling" {
		t.Fatal("missing updates were not preceded by a validated inventory", current, err)
	}
	var after ID
	pages := 0
	for {
		prior := presentReferenceFiles(t, s, root.ID)
		next, err := s.ReconcileAbsentBatch(t.Context(), run, after, available)
		if err != nil {
			t.Fatal(err)
		}
		changed := prior - presentReferenceFiles(t, s, root.ID)
		if changed < 0 || changed > scanMissingBatchSize {
			t.Fatal("unbounded missing-file transaction", changed)
		}
		if _, err := s.Info(t.Context()); err != nil {
			t.Fatal("catalog was not readable between batches", err)
		}
		var dirty int
		if err := s.db.QueryRowContext(t.Context(), "SELECT count(*) FROM view_dirty").Scan(&dirty); err != nil || dirty != 0 {
			t.Fatal("batch exposed stale photo projections", dirty, err)
		}
		pages++
		if next == "" {
			break
		}
		if next == after {
			t.Fatal("missing-file cursor did not advance")
		}
		after = next
	}
	if pages < 3 || presentReferenceFiles(t, s, root.ID) != 0 || presentReferenceFiles(t, s, "2") != other {
		t.Fatal("pagination truncated work or changed another root", pages)
	}
	if next, err := s.ReconcileAbsentBatch(t.Context(), run, "", available); err != nil || next == "" {
		t.Fatal("idempotent sweep could not revisit already reconciled pages", next, err)
	}
}

func TestAbsentReconciliationStopsOnAuthorityAvailabilityAndCancellation(t *testing.T) {
	for _, name := range []string{"offline", "revoked", "stale-epoch", "cancelled"} {
		t.Run(name, func(t *testing.T) {
			s, root, run := finishingFixture(t, 301)
			stageReferenceAbsent(t, s, run)
			available := func() error { return nil }
			if err := s.FinishInventory(t.Context(), run, available); err != nil {
				t.Fatal(err)
			}
			after, err := s.ReconcileAbsentBatch(t.Context(), run, "", available)
			if err != nil || after == "" {
				t.Fatal(after, err)
			}
			before := presentReferenceFiles(t, s, root.ID)
			if before == 0 {
				t.Fatal("fixture did not leave another batch")
			}
			ctx := t.Context()
			var want error = ErrConflict
			switch name {
			case "offline":
				want = &source.Failure{Code: "source_offline", Retryable: true}
				available = func() error { return want }
			case "revoked":
				if err := s.RevokeRoot(ctx, root.ID, root.Revision); err != nil {
					t.Fatal(err)
				}
			case "stale-epoch":
				if err := s.BeginInventory(ctx, run.JobID); err != nil {
					t.Fatal(err)
				}
			case "cancelled":
				cancelled, cancel := context.WithCancel(ctx)
				cancel()
				ctx, want = cancelled, context.Canceled
			}
			if _, err := s.ReconcileAbsentBatch(ctx, run, after, available); !errors.Is(err, want) {
				t.Fatal("invalid batch was accepted or error was lost", err, want)
			}
			if presentReferenceFiles(t, s, root.ID) != before {
				t.Fatal("invalid batch modified further files")
			}
		})
	}
}

func TestScanFinalizationReferenceBudget(t *testing.T) {
	if os.Getenv("PICLIB_SCAN_PERF") != "1" {
		t.Skip("set PICLIB_SCAN_PERF=1 for synthetic finishing-stage acceptance")
	}
	s, root, run := finishingFixture(t, 20000)
	for _, missing := range []bool{false, true} {
		t.Run(map[bool]string{false: "all-present", true: "absent-files"}[missing], func(t *testing.T) {
			if missing {
				stageReferenceAbsent(t, s, run)
			}
			readCtx, stopReading := context.WithCancel(t.Context())
			readDone := make(chan error, 1)
			var reads, maximumRead atomic.Int64
			go func() {
				defer close(readDone)
				tick := time.NewTicker(10 * time.Millisecond)
				defer tick.Stop()
				for {
					select {
					case <-readCtx.Done():
						return
					case <-tick.C:
						start := time.Now()
						ctx, cancel := context.WithTimeout(readCtx, time.Second)
						_, err := s.Info(ctx)
						cancel()
						if err != nil {
							if readCtx.Err() == nil {
								readDone <- err
							}
							return
						}
						reads.Add(1)
						elapsed := int64(time.Since(start))
						for old := maximumRead.Load(); elapsed > old && !maximumRead.CompareAndSwap(old, elapsed); old = maximumRead.Load() {
						}
					}
				}
			}()
			t.Cleanup(func() { stopReading(); <-readDone })
			start := time.Now()
			err := s.FinishInventory(context.Background(), run, func() error { return nil })
			t.Log("FinishInventory elapsed", time.Since(start), "error", err)
			if err != nil {
				t.Fatal(err)
			}
			var after ID
			var maximum time.Duration
			batches := 0
			for {
				start := time.Now()
				next, err := s.ReconcileAbsentBatch(t.Context(), run, after, func() error { return nil })
				elapsed := time.Since(start)
				maximum = max(maximum, elapsed)
				if err != nil {
					t.Fatal("missing-file batch exceeded catalog budget", err)
				}
				read, cancel := context.WithTimeout(t.Context(), time.Second)
				_, err = s.Info(read)
				cancel()
				if err != nil {
					t.Fatal("GUI-equivalent read timed out between batches", err)
				}
				batches++
				if next == "" {
					break
				}
				after = next
			}
			stopReading()
			if err := <-readDone; err != nil {
				t.Fatal("concurrent GUI-equivalent read timed out", err)
			}
			t.Log("bounded missing-file batches", batches, "maximum transaction", maximum, "concurrent reads", reads.Load(), "maximum read", time.Duration(maximumRead.Load()))
			if missing && (batches < 100 || reads.Load() == 0 || presentReferenceFiles(t, s, root.ID) != 0) {
				t.Fatal("scale fixture was not fully reconciled", batches)
			}
		})
	}
}
