package source

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestVerifiedPublicationOwnershipAndRecovery(t *testing.T) {
	ctx := context.Background()
	src, _, _ := fixture(t)
	dest, _, _ := fixture(t)
	sig, err := src.Inspect("one.jpg")
	if err != nil {
		t.Fatal(err)
	}
	verified, err := (&Verifier{}).Verify(ctx, src, "one.jpg", sig, nil)
	if err != nil {
		t.Fatal(err)
	}
	var owned *Signature
	injected := errors.New("interrupted after exclusive publication")
	checkpoint := func(stage string, s Signature) error {
		copy := s
		owned = &copy
		if stage == "published" {
			return injected
		}
		return nil
	}
	_, err = dest.Publish(ctx, src, "one.jpg", sig, verified.SHA256, "New/.copy", "New/copied.jpg", nil, func() error { return nil }, checkpoint)
	if !errors.Is(err, injected) {
		t.Fatal(err)
	}
	published, err := dest.Publish(ctx, src, "one.jpg", sig, verified.SHA256, "New/.copy", "New/copied.jpg", owned, func() error { return nil }, func(string, Signature) error { return nil })
	if err != nil {
		t.Fatal("owned publication did not resume", err)
	}
	if _, err := dest.Publish(ctx, src, "one.jpg", sig, verified.SHA256, "New/.another", "New/copied.jpg", nil, func() error { return nil }, func(string, Signature) error { return nil }); err == nil {
		t.Fatal("existing destination adopted without inode ownership")
	}
	recovered, err := dest.RecoverRename(ctx, "New/copied.jpg", ".piclib-recovery/test/copied.jpg", published, verified.SHA256, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := dest.Inspect("New/copied.jpg"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("source not retired", err)
	}
	if _, err := dest.RecoverRename(ctx, ".piclib-recovery/test/copied.jpg", "New/copied.jpg", recovered, verified.SHA256, func() error { return nil }); err != nil {
		t.Fatal("restore", err)
	}
	actual, err := src.Inspect("one.jpg")
	if err != nil || !Matches(actual, sig) {
		t.Fatal("copy changed original", err)
	}
}

func TestPublicationRejectsMutationSymlinksCancellationAndForeignFiles(t *testing.T) {
	ctx := context.Background()
	for _, scenario := range []string{"changed_source", "symlink", "cancelled", "foreign_temporary", "foreign_destination"} {
		t.Run(scenario, func(t *testing.T) {
			src, _, _ := fixture(t)
			dest, _, _ := fixture(t)
			sig, err := src.Inspect("one.jpg")
			if err != nil {
				t.Fatal(err)
			}
			hash, err := (&Verifier{}).Verify(ctx, src, "one.jpg", sig, nil)
			if err != nil {
				t.Fatal(err)
			}
			cctx, cancel := context.WithCancel(ctx)
			defer cancel()
			switch scenario {
			case "changed_source":
				if err := os.WriteFile(filepath.Join(src.Path, "one.jpg"), []byte("external edit"), 0600); err != nil {
					t.Fatal(err)
				}
			case "symlink":
				if err := os.Symlink(t.TempDir(), filepath.Join(dest.Path, "New")); err != nil {
					t.Fatal(err)
				}
			case "cancelled":
				cancel()
			case "foreign_temporary", "foreign_destination":
				if err := os.Mkdir(filepath.Join(dest.Path, "New"), 0700); err != nil {
					t.Fatal(err)
				}
				name := ".copy"
				if scenario == "foreign_destination" {
					name = "copied.jpg"
				}
				if err := os.WriteFile(filepath.Join(dest.Path, "New", name), []byte("unrelated"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			_, err = dest.Publish(cctx, src, "one.jpg", sig, hash.SHA256, "New/.copy", "New/copied.jpg", nil, func() error { return cctx.Err() }, func(string, Signature) error { return nil })
			if err == nil {
				t.Fatal("unsafe publication succeeded")
			}
			if scenario == "foreign_temporary" || scenario == "foreign_destination" {
				name := ".copy"
				if scenario == "foreign_destination" {
					name = "copied.jpg"
				}
				bytes, err := os.ReadFile(filepath.Join(dest.Path, "New", name))
				if err != nil || string(bytes) != "unrelated" {
					t.Fatal("foreign bytes changed", err)
				}
			}
		})
	}
}
