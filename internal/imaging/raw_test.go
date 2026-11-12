package imaging

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	libraw "github.com/otuschhoff/libraw-go"
)

func TestRAWErrorClassification(t *testing.T) {
	for _, test := range []struct {
		err  error
		code string
	}{
		{libraw.ErrNotORF, "not_orf"}, {libraw.ErrUnsupported, "raw_unsupported"},
		{libraw.ErrCorrupt, "raw_corrupt"}, {libraw.ErrTruncated, "raw_truncated"},
		{libraw.ErrLimitExceeded, "raw_limit"}, {libraw.ErrCalibrationUnavailable, "raw_calibration_unavailable"},
		{libraw.ErrNoPreview, "no_thumbnail"}, {libraw.ErrInvalidOptions, "raw_invalid_options"},
		{io.ErrUnexpectedEOF, "raw_io_error"},
	} {
		var failure *DecodeError
		if !errors.As(rawFailure(test.err), &failure) || failure.Code != test.code || failure.Message == "" {
			t.Fatalf("unclassified error %v: %+v", test.err, failure)
		}
	}
	for _, err := range []error{context.Canceled, context.DeadlineExceeded} {
		if !errors.Is(rawFailure(err), err) {
			t.Fatalf("lost cancellation: %v", err)
		}
	}
}

func TestRAWFailuresReleaseBudget(t *testing.T) {
	tools := descriptorTools(t)
	file := descriptorSource(t, []byte("this is not an ORF image"))
	for _, operation := range []string{"identify", "thumb", "decode"} {
		result, err := tools.rawOperation(context.Background(), file, operation)
		var failure *DecodeError
		if result != nil || !errors.As(err, &failure) || failure.Code != "not_orf" {
			t.Fatalf("invalid result: %+v %v", result, err)
		}
		_, used, _ := tools.Budget.Stats()
		if used != 0 {
			t.Fatalf("budget leaked %d bytes", used)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := tools.rawOperation(ctx, file, "identify"); !errors.Is(err, context.Canceled) {
		t.Fatalf("lost cancellation: %v", err)
	}
}

func TestQueuedImagingCancellationAndRecovery(t *testing.T) {
	tools := descriptorTools(t)
	_, release, err := tools.acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	file := descriptorSource(t, encodedRaster(t, "JPEG"))
	_, err = tools.ReadFileInfo(ctx, file)
	release()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("queue ignored deadline: %v", err)
	}
	if _, err := tools.ReadFileInfo(context.Background(), file); err != nil {
		t.Fatalf("queue did not recover: %v", err)
	}
}
