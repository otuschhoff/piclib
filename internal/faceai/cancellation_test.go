package faceai

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestDisablingActivelyCancelsInFlightInference(t *testing.T) {
	s, root, file := testService(t)
	ctx := context.Background()
	config, err := s.Store.ConfigureAI(ctx, 1, true, false, Profile)
	if err != nil {
		t.Fatal(err)
	}
	item := testItem(t, s, root, file, config.Revision)
	started := make(chan struct{})
	s.Runner = testRunner{func(ctx context.Context, _ Request) (Response, error) {
		close(started)
		<-ctx.Done()
		return Response{}, ctx.Err()
	}}
	done := make(chan error, 1)
	go func() { _, err := s.analyze(ctx, root.Source, item); done <- err }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("inference did not begin")
	}
	if _, err := s.Configure(ctx, config.Revision, false, false); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal("wrong cancellation result", err)
		}
	case <-time.After(time.Second):
		t.Fatal("disable did not actively cancel inference")
	}
	stats, err := s.Store.AIStats(ctx)
	if err != nil || stats.Analyses != 0 {
		t.Fatal("cancelled inference persisted", stats, err)
	}
}
