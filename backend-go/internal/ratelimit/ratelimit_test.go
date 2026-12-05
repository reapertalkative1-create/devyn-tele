package ratelimit_test

import (
	"context"
	"testing"
	"time"

	"devyn/backend/internal/ratelimit"
)

func TestMinGapEnforced(t *testing.T) {
	lim := ratelimit.New(60*time.Millisecond, 0)
	start := time.Now()
	if err := lim.Wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := lim.Wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed < 55*time.Millisecond {
		t.Fatalf("second wait returned too early: %v", elapsed)
	}
}

func TestCanceledWaitDoesNotBlock(t *testing.T) {
	lim := ratelimit.New(200*time.Millisecond, 0)
	if err := lim.Wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := lim.Wait(ctx); err == nil {
		t.Fatal("expected context error")
	}
}

func TestNoLimitConfigured(t *testing.T) {
	lim := ratelimit.New(0, 0)
	for i := 0; i < 50; i++ {
		if err := lim.Wait(context.Background()); err != nil {
			t.Fatalf("wait %d: %v", i, err)
		}
	}
	used, limit, _ := lim.Snapshot()
	if used != 0 || limit != 0 {
		t.Fatalf("snapshot = %d/%d, want 0/0", used, limit)
	}
}
