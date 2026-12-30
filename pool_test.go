package ssr

import (
	"context"
	"errors"
	"testing"
	"time"
)

func fakeRenderer() *Renderer { return &Renderer{} }

func testPool(size int) *Pool {
	p := &Pool{
		ch:   make(chan *Renderer, size),
		size: size,
	}
	for i := 0; i < size; i++ {
		p.ch <- fakeRenderer()
	}
	return p
}

func TestPoolAcquireRelease(t *testing.T) {
	p := testPool(2)
	if p.Size() != 2 {
		t.Fatalf("want size 2, got %d", p.Size())
	}
	r := p.Acquire()
	if r == nil {
		t.Fatal("Acquire returned nil")
	}
	if p.Size() != 1 {
		t.Errorf("want size 1 after acquire, got %d", p.Size())
	}
	p.Release(r)
	if p.Size() != 2 {
		t.Errorf("want size 2 after release, got %d", p.Size())
	}
}

func TestPoolAcquireCtxCancelled(t *testing.T) {
	p := testPool(1)
	p.Acquire()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()

	_, err := p.AcquireCtx(ctx)
	if err == nil {
		t.Fatal("expected error from cancelled context")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("expected DeadlineExceeded, got %v", err)
	}
}

func TestPoolClosedAcquireReturnsNil(t *testing.T) {
	p := testPool(1)
	p.Close()
	r := p.Acquire()
	if r != nil {
		t.Error("Acquire on closed pool should return nil")
	}
}

func TestPoolClosedAcquireCtxReturnsError(t *testing.T) {
	p := testPool(1)
	p.Close()
	_, err := p.AcquireCtx(context.Background())
	if err == nil {
		t.Fatal("expected error from closed pool")
	}
}

func TestPoolReleaseNil(t *testing.T) {
	p := testPool(1)
	p.Release(nil)
}

func TestPoolReleasePoisoned(t *testing.T) {
	failed := make(chan struct{}, 10)
	p := &Pool{
		ch:              make(chan *Renderer, 1),
		size:            1,
		onReplenishFail: func(error) { failed <- struct{}{} },
	}
	defer p.Close()

	poisoned := &Renderer{poisoned: true}
	p.Release(poisoned)

	for range 2 {
		select {
		case <-failed:
		case <-time.After(5 * time.Second):
			t.Fatal("pool did not keep trying to replace the poisoned renderer")
		}
	}
}

func TestPoolWith(t *testing.T) {
	p := testPool(1)
	var called bool
	err := p.With(func(r *Renderer) error {
		called = true
		return nil
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !called {
		t.Error("fn was not called")
	}
	if p.Size() != 1 {
		t.Errorf("renderer not returned to pool; size=%d", p.Size())
	}
}

func TestPoolWithCtxCancelled(t *testing.T) {
	p := testPool(1)
	p.Acquire()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()

	err := p.WithCtx(ctx, func(_ *Renderer) error { return nil })
	if err == nil {
		t.Fatal("expected error from cancelled context")
	}
}

func TestPoolSize(t *testing.T) {
	p := testPool(3)
	if p.Size() != 3 {
		t.Errorf("want 3, got %d", p.Size())
	}
	r1 := p.Acquire()
	if p.Size() != 2 {
		t.Errorf("want 2, got %d", p.Size())
	}
	p.Release(r1)
	if p.Size() != 3 {
		t.Errorf("want 3, got %d", p.Size())
	}
}

func TestPoolCloseIdempotent(t *testing.T) {
	p := testPool(1)
	p.Close()
	p.Close()
}

func TestPoolCapacity(t *testing.T) {
	p := testPool(5)
	if p.Capacity() != 5 {
		t.Errorf("Capacity() = %d, want 5", p.Capacity())
	}
	r := p.Acquire()
	if p.Capacity() != 5 {
		t.Errorf("Capacity() after acquire = %d, want 5", p.Capacity())
	}
	p.Release(r)
	if p.Capacity() != 5 {
		t.Errorf("Capacity() after release = %d, want 5", p.Capacity())
	}
	p.Close()
	if p.Capacity() != 5 {
		t.Errorf("Capacity() after close = %d, want 5", p.Capacity())
	}
}
