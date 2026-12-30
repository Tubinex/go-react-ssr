package ssr

import (
	"context"
	"fmt"
	"log"
	"sync"
	"time"
)

const (
	replenishDelay    = 100 * time.Millisecond
	maxReplenishDelay = 10 * time.Second
)

type Pool struct {
	ch              chan *Renderer
	bundlePath      string
	opts            RendererOptions
	size            int
	mu              sync.Mutex
	closed          bool
	onReplenishFail func(err error)
}

func NewPool(size int, bundlePath string, timeout time.Duration) (*Pool, error) {
	return NewPoolWithOptions(size, bundlePath, RendererOptions{Timeout: timeout})
}

type PoolOptions struct {
	OnReplenishFail func(err error)
}

func NewPoolWithOptions(size int, bundlePath string, opts RendererOptions, popts ...PoolOptions) (*Pool, error) {
	p := &Pool{
		ch:         make(chan *Renderer, size),
		bundlePath: bundlePath,
		opts:       opts,
		size:       size,
	}
	if len(popts) > 0 {
		p.onReplenishFail = popts[0].OnReplenishFail
	}
	for i := 0; i < size; i++ {
		r, err := NewRenderer(bundlePath, opts)
		if err != nil {
			close(p.ch)
			for existing := range p.ch {
				existing.Close()
			}
			return nil, fmt.Errorf("go-react-ssr: pool init failed at slot %d: %w", i, err)
		}
		p.ch <- r
	}
	return p, nil
}

func (p *Pool) Acquire() *Renderer {
	r, ok := <-p.ch
	if !ok {
		return nil
	}
	return r
}

func (p *Pool) AcquireCtx(ctx context.Context) (*Renderer, error) {
	select {
	case r, ok := <-p.ch:
		if !ok {
			return nil, fmt.Errorf("go-react-ssr: pool is closed")
		}
		return r, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (p *Pool) Release(r *Renderer) {
	if r == nil {
		return
	}
	if r.IsPoisoned() || r.isBloated() {
		r.Close()
		go p.replenish()
		return
	}
	p.put(r)
}

func (p *Pool) put(r *Renderer) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		r.Close()
		return
	}
	select {
	case p.ch <- r:
	default:
	}
}

func (p *Pool) isClosed() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.closed
}

func (p *Pool) replenish() {
	for delay := replenishDelay; !p.isClosed(); delay = min(2*delay, maxReplenishDelay) {
		r, err := NewRenderer(p.bundlePath, p.opts)
		if err == nil {
			p.put(r)
			return
		}
		if p.onReplenishFail != nil {
			p.onReplenishFail(err)
		} else {
			log.Printf("go-react-ssr: pool replenishment failed: %v", err)
		}
		time.Sleep(delay)
	}
}

func (p *Pool) With(fn func(*Renderer) error) error {
	r := p.Acquire()
	if r == nil {
		return fmt.Errorf("go-react-ssr: pool is closed")
	}
	defer p.Release(r)
	return fn(r)
}

func (p *Pool) WithCtx(ctx context.Context, fn func(*Renderer) error) error {
	r, err := p.AcquireCtx(ctx)
	if err != nil {
		return err
	}
	defer p.Release(r)
	return fn(r)
}

func (p *Pool) Size() int { return len(p.ch) }

func (p *Pool) Capacity() int { return p.size }

func (p *Pool) Close() {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.closed = true
	close(p.ch)
	p.mu.Unlock()
	for r := range p.ch {
		r.Close()
	}
}
