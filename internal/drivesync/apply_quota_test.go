package drivesync

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/otuschhoff/piclib/internal/driveprovider"
	"github.com/otuschhoff/piclib/internal/source"
)

func TestQuotaBackoffSurvivesRestartWithoutNetworkRetry(t *testing.T) {
	f := fixture(t, true)
	p, err := f.service.Preview(f.ctx, f.selection.ID)
	if err != nil {
		t.Fatal(err)
	}

	p = f.approve(t, p, "keep-local")
	f.provider.uploadError = &driveprovider.Error{Kind: driveprovider.Quota, RetryAfter: time.Minute}
	if err := f.service.Run(f.ctx, p.ID, nil); err == nil {
		t.Fatal("quota reported success")
	}
	saved, err := f.service.plan(f.ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	when, err := time.Parse(time.RFC3339Nano, saved.RetryAt)
	if err != nil || time.Until(when) < 59*time.Second || saved.State != "quota" {
		t.Fatalf("durable quota state %+v %v", saved, err)
	}
	restarted := &Service{cfg: f.service.cfg, provider: f.provider, flows: map[string]pendingFlow{}, running: map[string]context.CancelFunc{}}
	f.provider.uploadError = nil
	err = restarted.Run(f.ctx, p.ID, nil)
	var failure *source.Failure
	if !errors.As(err, &failure) || failure.Code != "drive_backoff" || !failure.Retryable {
		t.Fatalf("quota backoff not honored: %v", err)
	}
	if f.provider.uploads != 0 {
		t.Fatal("backoff issued network upload")
	}
}

func TestInitialPermitAuthenticationFailureIsDurable(t *testing.T) {
	f := fixture(t, true)
	p, err := f.service.Preview(f.ctx, f.selection.ID)
	if err != nil {
		t.Fatal(err)
	}
	p = f.approve(t, p, "keep-local")
	f.provider.listError = &driveprovider.Error{Kind: driveprovider.Auth}
	if err := f.service.Run(f.ctx, p.ID, nil); err == nil {
		t.Fatal("expired authorization accepted")
	}
	saved, err := f.service.plan(f.ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if saved.State != "authorization_expired" || saved.Error != "authorization_expired" {
		t.Fatalf("early failure lost: %+v", saved)
	}
	if f.provider.uploads != 0 {
		t.Fatal("expired grant mutated payload")
	}
}
