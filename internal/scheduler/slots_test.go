package scheduler

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestSlotsQueuedUntilCapacityAndMemory(t *testing.T) {
	var mem atomic.Uint64
	mem.Store(2 * MinMemory)
	s := newSlots(func() (uint64, error) { return mem.Load(), nil })
	first, err := s.Acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer first()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err = s.Acquire(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if err = s.Set(2); err != nil {
		t.Fatal(err)
	}
	mem.Store(MinMemory - 1)
	ctx, cancel2 := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel2()
	if _, err = s.Acquire(ctx); !errors.Is(err, context.DeadlineExceeded) || !s.Metrics().Low {
		t.Fatal(err)
	}
	mem.Store(2 * MinMemory)
	second, err := s.Acquire(context.Background())
	if err != nil || s.Metrics().Active != 2 {
		t.Fatal(err)
	}
	second()
	second()
	if s.Metrics().Active != 1 || s.Metrics().Waiting != 0 {
		t.Fatal(s.Metrics())
	}
	if s.Set(3) == nil {
		t.Fatal("accepted a third slot")
	}
}
