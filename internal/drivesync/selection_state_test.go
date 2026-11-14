package drivesync

import (
	"errors"
	"testing"
)

func TestSelectionDisableFencesOldPlansAndEnableNeedsFreshPreview(t *testing.T) {
	f := fixture(t, true)
	p, err := f.service.Preview(f.ctx, f.selection.ID)
	if err != nil {
		t.Fatal(err)
	}
	p = f.approve(t, p, "keep-local")
	disabled, err := f.service.SetSelectionState(f.ctx, f.selection.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if disabled.Enabled || disabled.State != "paused" {
		t.Fatal("selection did not disable")
	}
	if err := f.service.Run(f.ctx, p.ID, nil); !errors.Is(err, ErrReview) {
		t.Fatalf("disabled selection ran: %v", err)
	}
	enabled, err := f.service.SetSelectionState(f.ctx, f.selection.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	if !enabled.Enabled || enabled.State != "awaiting_review" {
		t.Fatal("selection did not require fresh review")
	}
	if err := f.service.Run(f.ctx, p.ID, nil); !errors.Is(err, ErrReview) {
		t.Fatalf("re-enable reused old approval: %v", err)
	}
	fresh, err := f.service.Preview(f.ctx, f.selection.ID)
	if err != nil {
		t.Fatal(err)
	}
	fresh = f.approve(t, fresh, "keep-local")
	if err := f.service.Run(f.ctx, fresh.ID, nil); err != nil {
		t.Fatal(err)
	}
}
