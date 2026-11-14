package catalog

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"
)

func TestWriterContentionIsBusyWithoutMaskingCallerCancellation(t *testing.T) {
	store, _ := testStore(t)
	store.writers <- struct{}{}
	defer func() { <-store.writers }()
	write := func(context.Context, *sql.Tx) error { t.Fatal("contended writer unexpectedly executed"); return nil }
	t.Run("maintenance_contention", func(t *testing.T) {
		if err := store.writeTimeout(context.Background(), time.Millisecond, write); !errors.Is(err, ErrBusy) {
			t.Fatal("internal writer wait deadline killed instead of backing off", err)
		}
	})
	t.Run("caller_cancel", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := store.writeTimeout(ctx, time.Second, write); !errors.Is(err, context.Canceled) {
			t.Fatal("caller cancellation masked as contention", err)
		}
	})
	t.Run("caller_deadline", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
		defer cancel()
		if err := store.writeTimeout(ctx, time.Second, write); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal("caller deadline masked as contention", err)
		}
	})
}
