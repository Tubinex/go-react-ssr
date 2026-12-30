package ssr

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
)

func TestRegistryRegisterAndResolve(t *testing.T) {
	reg := NewRegistry()
	reg.Register("user", func(_ context.Context, params map[string]any) (any, error) {
		return map[string]any{"id": params["id"]}, nil
	})

	specs := []Spec{{Key: "user", Params: map[string]any{"id": 42}}}
	res, err := reg.Resolve(context.Background(), specs, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	u, ok := res.Data["user"].(map[string]any)
	if !ok || u["id"] != 42 {
		t.Errorf("unexpected data: %v", res.Data)
	}
}

func TestRegistryUnknownKeyNonStrict(t *testing.T) {
	reg := NewRegistry()
	specs := []Spec{{Key: "missing"}}
	res, err := reg.Resolve(context.Background(), specs, nil)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	if len(res.Warnings) == 0 {
		t.Error("expected a warning for unknown key")
	}
	if _, ok := res.Data["missing"]; ok {
		t.Error("missing key should not appear in data")
	}
}

func TestRegistryUnknownKeyStrict(t *testing.T) {
	reg := NewRegistry()
	specs := []Spec{{Key: "missing"}}
	_, err := reg.Resolve(context.Background(), specs, &ResolveOptions{Strict: true})
	if err == nil {
		t.Fatal("expected error for unknown key in strict mode")
	}
}

func TestRegistryLoaderErrorNonStrict(t *testing.T) {
	reg := NewRegistry()
	reg.Register("fail", func(_ context.Context, _ map[string]any) (any, error) {
		return nil, errors.New("boom")
	})
	res, err := reg.Resolve(context.Background(), []Spec{{Key: "fail"}}, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(res.Warnings) == 0 {
		t.Error("expected warning for failed loader")
	}
}

func TestRegistryLoaderErrorStrict(t *testing.T) {
	reg := NewRegistry()
	reg.Register("fail", func(_ context.Context, _ map[string]any) (any, error) {
		return nil, errors.New("boom")
	})
	_, err := reg.Resolve(context.Background(), []Spec{{Key: "fail"}}, &ResolveOptions{Strict: true})
	if err == nil {
		t.Fatal("expected error in strict mode")
	}
}

func TestRegistryConcurrentLoaders(t *testing.T) {
	reg := NewRegistry()
	var calls atomic.Int32
	for _, k := range []string{"a", "b", "c", "d"} {
		k := k
		reg.Register(k, func(_ context.Context, _ map[string]any) (any, error) {
			calls.Add(1)
			return k + "-value", nil
		})
	}
	specs := []Spec{{Key: "a"}, {Key: "b"}, {Key: "c"}, {Key: "d"}}
	res, err := reg.Resolve(context.Background(), specs, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if int(calls.Load()) != 4 {
		t.Errorf("expected 4 loader calls, got %d", calls.Load())
	}
	if len(res.Data) != 4 {
		t.Errorf("expected 4 data entries, got %d", len(res.Data))
	}
}

func TestRegistryContextCancellation(t *testing.T) {
	reg := NewRegistry()
	reg.Register("slow", func(ctx context.Context, _ map[string]any) (any, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res, err := reg.Resolve(ctx, []Spec{{Key: "slow"}}, nil)
	if err != nil {
		t.Fatalf("non-strict resolve should not return error: %v", err)
	}
	if len(res.Warnings) == 0 {
		t.Error("expected warning for cancelled loader")
	}
}

func TestParseSpecs(t *testing.T) {
	cases := []struct {
		input   string
		wantLen int
		wantErr bool
	}{
		{`[]`, 0, false},
		{`[{"key":"user"}]`, 1, false},
		{`[{"key":"user","params":{"id":1}},{"key":"posts"}]`, 2, false},
		{``, 0, false},
		{`notjson`, 0, true},
	}
	for _, tc := range cases {
		specs, err := ParseSpecs([]byte(tc.input))
		if tc.wantErr && err == nil {
			t.Errorf("ParseSpecs(%q): expected error", tc.input)
		}
		if !tc.wantErr && err != nil {
			t.Errorf("ParseSpecs(%q): unexpected error: %v", tc.input, err)
		}
		if !tc.wantErr && len(specs) != tc.wantLen {
			t.Errorf("ParseSpecs(%q): got %d specs, want %d", tc.input, len(specs), tc.wantLen)
		}
	}
}

func TestRegistryRegisterPanicsOnEmptyKey(t *testing.T) {
	defer func() {
		if r := recover(); r == nil {
			t.Error("expected panic for empty key")
		}
	}()
	NewRegistry().Register("", func(_ context.Context, _ map[string]any) (any, error) { return nil, nil })
}

func TestRegistryRegisterPanicsDuplicateKey(t *testing.T) {
	reg := NewRegistry()
	loader := func(_ context.Context, _ map[string]any) (any, error) { return nil, nil }
	reg.Register("dup", loader)
	defer func() {
		if r := recover(); r == nil {
			t.Error("expected panic for duplicate key")
		}
	}()
	reg.Register("dup", loader)
}

func TestRegistryUnregister(t *testing.T) {
	reg := NewRegistry()
	reg.Register("x", func(_ context.Context, _ map[string]any) (any, error) { return 42, nil })

	reg.Unregister("x")

	reg.Register("x", func(_ context.Context, _ map[string]any) (any, error) { return 99, nil })

	res, err := reg.Resolve(context.Background(), []Spec{{Key: "x"}}, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Data["x"] != 99 {
		t.Errorf("expected 99 after re-register, got %v", res.Data["x"])
	}
}

func TestRegistryUnregisterNoOp(t *testing.T) {
	reg := NewRegistry()
	reg.Unregister("nonexistent")
}

func TestResolveRecoversLoaderPanic(t *testing.T) {
	reg := NewRegistry()
	reg.Register("bad", func(context.Context, map[string]any) (any, error) { panic("boom") })
	reg.Register("good", func(context.Context, map[string]any) (any, error) { return 1, nil })
	specs := []Spec{{Key: "bad"}, {Key: "good"}}

	res, err := reg.Resolve(context.Background(), specs, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Data["good"] != 1 || len(res.Warnings) != 1 {
		t.Errorf("result = %+v", res)
	}
	if _, err := reg.Resolve(context.Background(), specs, &ResolveOptions{Strict: true}); err == nil {
		t.Error("strict: expected an error")
	}
}
