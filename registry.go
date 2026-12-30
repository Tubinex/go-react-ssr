package ssr

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
)

type Spec struct {
	Key    string         `json:"key"`
	Params map[string]any `json:"params,omitempty"`
}

func ParseSpecs(jsonBytes []byte) ([]Spec, error) {
	var arr []Spec
	if len(jsonBytes) == 0 {
		return []Spec{}, nil
	}
	if err := json.Unmarshal(jsonBytes, &arr); err != nil {
		return nil, err
	}
	return arr, nil
}

type LoaderFunc func(ctx context.Context, params map[string]any) (any, error)

type Registry struct {
	mu      sync.RWMutex
	loaders map[string]LoaderFunc
}

func NewRegistry() *Registry {
	return &Registry{loaders: make(map[string]LoaderFunc)}
}

func (reg *Registry) Register(key string, fn LoaderFunc) {
	if key == "" {
		panic("go-react-ssr: Register called with empty key")
	}
	reg.mu.Lock()
	defer reg.mu.Unlock()
	if _, exists := reg.loaders[key]; exists {
		panic(fmt.Sprintf("go-react-ssr: Register called with duplicate key %q; call Unregister first to replace a loader", key))
	}
	reg.loaders[key] = fn
}

func (reg *Registry) Unregister(key string) {
	reg.mu.Lock()
	defer reg.mu.Unlock()
	delete(reg.loaders, key)
}

type ResolveOptions struct {
	Strict    bool
	OnUnknown func(key string)
	OnError   func(key string, err error)
}

type ResolveResult struct {
	Data     map[string]any
	Warnings []string
}

func (reg *Registry) Resolve(ctx context.Context, specs []Spec, opts *ResolveOptions) (*ResolveResult, error) {
	res := &ResolveResult{Data: map[string]any{}}
	strict := opts != nil && opts.Strict

	reg.mu.RLock()
	defer reg.mu.RUnlock()

	var (
		mu       sync.Mutex
		wg       sync.WaitGroup
		once     sync.Once
		firstErr error
	)

	for _, s := range specs {
		fn, ok := reg.loaders[s.Key]
		if !ok {
			msg := fmt.Sprintf("unknown resource key %q (skipping)", s.Key)
			if strict {
				return nil, fmt.Errorf("go-react-ssr: %s", msg)
			}
			if opts != nil && opts.OnUnknown != nil {
				opts.OnUnknown(s.Key)
			}
			mu.Lock()
			res.Warnings = append(res.Warnings, msg)
			mu.Unlock()
			continue
		}

		s, fn := s, fn
		wg.Add(1)
		go func() {
			defer wg.Done()

			if strict {
				mu.Lock()
				alreadyFailed := firstErr != nil
				mu.Unlock()
				if alreadyFailed {
					return
				}
			}

			val, err := callLoader(ctx, fn, s.Params)
			if err != nil {
				if strict {
					once.Do(func() {
						mu.Lock()
						firstErr = fmt.Errorf("go-react-ssr: loader %q failed: %w", s.Key, err)
						mu.Unlock()
					})
					return
				}
				msg := fmt.Sprintf("loader %q failed: %v (skipping)", s.Key, err)
				if opts != nil && opts.OnError != nil {
					opts.OnError(s.Key, err)
				}
				mu.Lock()
				res.Warnings = append(res.Warnings, msg)
				mu.Unlock()
				return
			}
			mu.Lock()
			res.Data[s.Key] = val
			mu.Unlock()
		}()
	}

	wg.Wait()

	if strict && firstErr != nil {
		return nil, firstErr
	}
	return res, nil
}

func callLoader(ctx context.Context, fn LoaderFunc, params map[string]any) (val any, err error) {
	defer func() {
		if rc := recover(); rc != nil {
			err = fmt.Errorf("panic: %v", rc)
		}
	}()
	return fn(ctx, params)
}
