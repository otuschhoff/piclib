//go:build imaging

package imaging_test

import (
	"bytes"
	"context"
	"errors"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	libraw "github.com/otuschhoff/libraw-go"
	"github.com/otuschhoff/piclib/internal/imaging"
	"github.com/otuschhoff/piclib/internal/testutil"
)

func budgetIdle(t *testing.T, tools *imaging.Tools) {
	t.Helper()
	limit, used, peak := tools.Budget.Stats()
	if used != 0 || peak <= 0 || peak > limit {
		t.Fatalf("invalid live-budget lifecycle: limit=%d used=%d peak=%d", limit, used, peak)
	}
}

func TestConcurrentORFPreviewsAndSensorRendersReleaseSharedBudget(t *testing.T) {
	source := testutil.NativeFixture(t, "olympus-em5.orf")
	tl := tools(t)
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	start := make(chan struct{})
	var work sync.WaitGroup
	for index := range 16 {
		work.Go(func() {
			<-start
			preview, err := tl.Render(ctx, source, 320, index%4 == 0)
			if err != nil {
				t.Errorf("concurrent ORF render failed: %v", err)
				return
			}
			dimensions, err := jpeg.DecodeConfig(bytes.NewReader(preview.JPEG))
			if err != nil || max(dimensions.Width, dimensions.Height) != 320 {
				t.Errorf("invalid concurrent ORF preview: %+v %v", dimensions, err)
			}
		})
	}
	close(start)
	work.Wait()
	budgetIdle(t, tl)
	if _, err := tl.Render(ctx, source, 320, false); err != nil {
		t.Fatal("RAW pipeline did not recover after concurrent work", err)
	}
	budgetIdle(t, tl)
}

func TestConcurrentORFMetadataReleasesSharedBudget(t *testing.T) {
	source := testutil.NativeFixture(t, "olympus-em5.orf")
	tools, err := imaging.New()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	start := make(chan struct{})
	var group sync.WaitGroup
	for range 16 {
		group.Go(func() {
			<-start
			file, err := os.Open(source)
			if err != nil {
				t.Error(err)
				return
			}
			defer file.Close()
			info, err := tools.ReadFileInfo(ctx, file)
			if err != nil || info.Raw == nil || info.Width <= 0 || info.Height <= 0 || info.MetadataError != "" {
				t.Errorf("concurrent ORF metadata failed: %+v %v", info, err)
			}
		})
	}
	close(start)
	group.Wait()
	budgetIdle(t, tools)
}

func TestSharedRAWBudgetAcrossOpenDecodeAndRender(t *testing.T) {
	source := testutil.NativeFixture(t, "olympus-em5.orf")
	for _, test := range []struct {
		name  string
		limit int64
		stage string
	}{
		{"open-one-byte", 1, "open:"},
		{"decode-16MiB", 16 << 20, "decode ORF sensor:"},
		{"render-96MiB", 96 << 20, "render ORF sensor:"},
	} {
		t.Run(test.name, func(t *testing.T) {
			tl := tools(t)
			budget, err := libraw.NewBudget(test.limit)
			if err != nil {
				t.Fatal(err)
			}
			tl.Budget = budget
			preview, err := tl.Render(context.Background(), source, 128, true)
			var failure *imaging.DecodeError
			if !errors.As(err, &failure) || failure.Code != "raw_limit" || len(preview.JPEG) != 0 || !strings.Contains(failure.Message, test.stage) {
				t.Fatalf("quota did not fail explicitly: %v", err)
			}
			_, used, peak := budget.Stats()
			if used != 0 || peak > test.limit {
				t.Fatalf("failed operation leaked/exceeded quota: %d %d", used, peak)
			}
			t.Log(failure.Message)
		})
	}
	tl := tools(t)
	if _, err := tl.Identify(context.Background(), source); err != nil {
		t.Fatal(err)
	}
	budgetIdle(t, tl)
	for _, force := range []bool{false, true} {
		if _, err := tl.Render(context.Background(), source, 128, force); err != nil {
			t.Fatal(err)
		}
		budgetIdle(t, tl)
	}
}

func TestInProcessCancellationAndMutationReleaseLiveReservations(t *testing.T) {
	data, err := os.ReadFile(testutil.NativeFixture(t, "olympus-em5.orf"))
	if err != nil {
		t.Fatal(err)
	}
	for _, mutation := range []bool{false, true} {
		name := "cancel"
		if mutation {
			name = "source-mutation"
		}
		t.Run(name, func(t *testing.T) {
			source := filepath.Join(t.TempDir(), "owned-cc0-copy.orf")
			if err := os.WriteFile(source, data, 0600); err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(source)
			if err != nil {
				t.Fatal(err)
			}
			tl := tools(t)
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			done := make(chan struct{})
			var resultErr error
			go func() { defer close(done); _, resultErr = tl.Render(ctx, source, 128, true) }()
			defer func() { cancel(); <-done }()
			for {
				_, used, _ := tl.Budget.Stats()
				if used > 0 {
					break
				}
				select {
				case <-done:
					t.Fatalf("operation finished before controlled action: %v", resultErr)
				case <-time.After(time.Millisecond):
				}
			}
			if mutation {
				if err := os.Chtimes(source, info.ModTime(), info.ModTime().Add(time.Second)); err != nil {
					t.Fatal(err)
				}
			} else {
				cancel()
			}
			<-done
			if mutation {
				if resultErr == nil || !strings.Contains(resultErr.Error(), "source changed") {
					t.Fatalf("source mutation not detected: %v", resultErr)
				}
			} else if !errors.Is(resultErr, context.Canceled) {
				t.Fatalf("live cancellation lost: %v", resultErr)
			}
			budgetIdle(t, tl)
			if _, err := tl.Render(context.Background(), source, 128, true); err != nil {
				t.Fatalf("pipeline did not recover: %v", err)
			}
			budgetIdle(t, tl)
		})
	}
}
