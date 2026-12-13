package jobs

import (
	"context"
	"errors"
	"testing"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/source"
)

func TestVerifierCannotBeRegisteredInAnUnreachablePool(t *testing.T) {
	engine, store, _, _ := fixture(t)
	handler := Handler{Kind: VerifyKind, Pool: "raw", Run: func(context.Context, source.Root, catalog.JobItem, func(int64) error) (source.Result, error) {
		return source.Result{}, nil
	}}
	if wrong, err := New(context.Background(), store, engine.library, nil, handler); !errors.Is(err, ErrInvalid) {
		if wrong != nil {
			wrong.Close()
		}
		t.Fatalf("invalid verifier pool: %v", err)
	}
}

func TestPhysicalAliasesAreNotVerifiedTwice(t *testing.T) {
	engine, _, root, _ := fixture(t)
	if root.Source.CaseSensitive {
		t.Skip("case-insensitive alias needs an insensitive test volume")
	}
	if _, err := engine.Verify(context.Background(), root.ID, []string{"one.jpg", "ONE.JPG"}, "physical-path-aliases"); err != ErrInvalid {
		t.Fatalf("physical aliases accepted: %v", err)
	}
}

func TestInvalidWorkerOutputIsFailedNotCompleted(t *testing.T) {
	handler := Handler{Kind: VerifyKind, Pool: "io", Run: func(context.Context, source.Root, catalog.JobItem, func(int64) error) (source.Result, error) {
		return source.Result{SHA256: "not-a-digest", Bytes: 7}, nil
	}}
	engine, store, root, _ := fixture(t, handler)
	job, err := engine.Verify(context.Background(), root.ID, []string{"one.jpg"}, "invalid-worker-output")
	if err != nil {
		t.Fatal(err)
	}
	ended := terminal(t, store, job.ID)
	items, err := store.JobItems(context.Background(), job.ID, 0, 1)
	if err != nil || len(items) != 1 || ended.State != "failed" || ended.Completed != 0 || items[0].SHA256 != "" || items[0].Error != "invalid_worker_result" {
		t.Fatalf("invalid result accepted: %+v %+v %v", ended, items, err)
	}
}
