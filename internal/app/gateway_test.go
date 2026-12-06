package app

import (
	"context"
	"testing"
	"time"
)

func TestConflictBackoff(t *testing.T) {
	if got := conflictBackoff(1); got != 1*time.Second {
		t.Fatalf("n=1 got %s", got)
	}
	if got := conflictBackoff(2); got != 2*time.Second {
		t.Fatalf("n=2 got %s", got)
	}
	if got := conflictBackoff(3); got != 4*time.Second {
		t.Fatalf("n=3 got %s", got)
	}
	if got := conflictBackoff(5); got != 10*time.Second {
		t.Fatalf("n=5 got %s", got)
	}
}

func TestPollBackoff(t *testing.T) {
	if got := pollBackoff(1); got != 1*time.Second {
		t.Fatalf("n=1 got %s", got)
	}
	if got := pollBackoff(2); got != 2*time.Second {
		t.Fatalf("n=2 got %s", got)
	}
	if got := pollBackoff(9); got != 5*time.Second {
		t.Fatalf("n=9 got %s", got)
	}
}

func TestSleepWithContextCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	sleepWithContext(ctx, 5*time.Second)
	if time.Since(start) > 500*time.Millisecond {
		t.Fatalf("sleep should return immediately on canceled context")
	}
}
