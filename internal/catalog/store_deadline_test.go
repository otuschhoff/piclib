package catalog

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"
)

func TestOwnWriterTransactionBudgetRollsBackAsRetryableBusy(t *testing.T) {
	store, _ := testStore(t)
	ctx := context.Background()
	before := currentClock(t, store)
	err := store.writeTimeout(ctx, time.Millisecond, func(ctx context.Context, tx *sql.Tx) error {
		<-ctx.Done()
		return ctx.Err()
	})
	if !errors.Is(err, ErrBusy) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("internal transaction timeout is not retryable", err)
	}
	if got := currentClock(t, store); got != before {
		t.Fatal("timed out transaction changed durable catalog", got, before)
	}
}
