package engine

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"telekom-hybrid/hybondd/internal/netdev"
)

func TestDSLDrainCancelAndReclaimLifecycle(t *testing.T) {
	e := &Engine{}

	// Reclaim with no active drain returns nil.
	if got := e.reclaimDSLDrain(); got != nil {
		t.Fatalf("expected nil when no drain active, got %v", got)
	}

	// Simulate an active background drain that respects ctx cancel and keepOpen flag.
	var closedAtomic atomic.Bool
	dummySock := &netdev.RawGRESocket{}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	keep := &atomic.Bool{}

	e.mu.Lock()
	e.dslDrainCancel = cancel
	e.dslDrainDone = done
	e.dslDrainSock = dummySock
	e.dslDrainKeep = keep
	e.mu.Unlock()

	go func() {
		defer func() {
			e.mu.Lock()
			kept := keep.Load()
			if e.dslDrainDone == done {
				e.dslDrainCancel = nil
				e.dslDrainDone = nil
				e.dslDrainSock = nil
				e.dslDrainKeep = nil
			}
			e.mu.Unlock()
			if !kept {
				closedAtomic.Store(true)
			}
			close(done)
		}()
		<-ctx.Done()
	}()

	got := e.reclaimDSLDrain()
	if got != dummySock {
		t.Fatalf("expected reclaimed socket %p, got %p", dummySock, got)
	}
	if !keep.Load() || closedAtomic.Load() {
		t.Fatalf("reclaimed drain must set keepOpen=true and skip closing socket")
	}
	if second := e.reclaimDSLDrain(); second != nil {
		t.Fatalf("expected second reclaim to return nil, got %p", second)
	}

	// Now simulate cancelDSLDrain when session tears down: socket MUST be marked closed (keep=false).
	closedAtomic.Store(false)
	ctx2, cancel2 := context.WithCancel(context.Background())
	done2 := make(chan struct{})
	keep2 := &atomic.Bool{}

	e.mu.Lock()
	e.dslDrainCancel = cancel2
	e.dslDrainDone = done2
	e.dslDrainSock = dummySock
	e.dslDrainKeep = keep2
	e.mu.Unlock()

	go func() {
		defer func() {
			e.mu.Lock()
			kept := keep2.Load()
			if e.dslDrainDone == done2 {
				e.dslDrainCancel = nil
				e.dslDrainDone = nil
				e.dslDrainSock = nil
				e.dslDrainKeep = nil
			}
			e.mu.Unlock()
			if !kept {
				closedAtomic.Store(true)
			}
			close(done2)
		}()
		<-ctx2.Done()
	}()

	e.cancelDSLDrain()
	select {
	case <-done2:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for canceled drain goroutine")
	}
	if keep2.Load() || !closedAtomic.Load() {
		t.Fatalf("expected keepOpen=false and closedAtomic=true on cancelDSLDrain")
	}
}
