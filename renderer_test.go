package ssr

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"
)

const testBundle = `
globalThis.count = 0;
globalThis.reset = function () {
	if (globalThis.spinReset) for (;;) {}
	count = 0;
};
globalThis.discover = function (url) {
	if (url === "/spin") for (;;) {}
	console.log("discover", { url: url }, [1, 2]);
	return JSON.stringify([{ key: url + ":" + count++ }]);
};
globalThis.render = function (url, data, options) {
	if (url === "/spin") for (;;) {}
	if (url === "/spin-reset") globalThis.spinReset = true;
	if (url === "/throw") throw new Error("boom");
	if (url === "/burn") { var end = Date.now() + 2; while (Date.now() < end) {} }
	console.log("render", { url: url }, [1, 2]);
	return "<p>" + url + ":" + data + ":" + options + ":" + count++ + "</p>";
};
`

var testFS = fstest.MapFS{
	"bundle.js":  {Data: []byte(testBundle)},
	"broken.js":  {Data: []byte(`throw new Error("broken");`)},
	"index.html": {Data: []byte(`<html><head></head><body><div id="root"></div></body></html>`)},
}

func testOptions() RendererOptions {
	return RendererOptions{FS: testFS, Logger: func(string, ...any) {}}
}

func newTestRenderer(t *testing.T, opts RendererOptions) *Renderer {
	t.Helper()
	r, err := NewRenderer("bundle.js", opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	return r
}

func bothModes(t *testing.T, fn func(t *testing.T, opts RendererOptions)) {
	for _, fresh := range []bool{false, true} {
		t.Run(fmt.Sprintf("ContextPerRender=%t", fresh), func(t *testing.T) {
			opts := testOptions()
			opts.ContextPerRender = fresh
			fn(t, opts)
		})
	}
}

func mustRender(t *testing.T, r *Renderer) {
	t.Helper()
	got, err := r.Render(context.Background(), "/ok", "{}", "{}")
	if err != nil {
		t.Fatalf("render failed: %v", err)
	}
	if want := "<p>/ok:{}:{}:0</p>"; got.HTML != want {
		t.Fatalf("HTML = %q, want %q", got.HTML, want)
	}
}

func TestRenderAndDiscover(t *testing.T) {
	bothModes(t, func(t *testing.T, opts RendererOptions) {
		r := newTestRenderer(t, opts)
		for range 200 {
			got, err := r.Discover(context.Background(), "/ok")
			if err != nil {
				t.Fatal(err)
			}
			if want := `[{"key":"/ok:0"}]`; got != want {
				t.Fatalf("Discover = %q, want %q", got, want)
			}
			mustRender(t, r)
		}
	})
}

func TestRendererRetainsNoValues(t *testing.T) {
	opts := testOptions()
	opts.MaxOutputBytes = 100
	r := newTestRenderer(t, opts)
	check := func(step string) {
		t.Helper()
		if n := r.ctx.RetainedValueCount(); n != 0 {
			t.Errorf("%d values retained after %s", n, step)
		}
	}
	check("construction")
	mustRender(t, r)
	check("render")
	if _, err := r.Discover(context.Background(), "/ok"); err != nil {
		t.Fatal(err)
	}
	check("discover")
	if _, err := r.Render(context.Background(), "/throw", "{}", "{}"); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err = %v, want boom", err)
	}
	check("throwing render")
	if _, err := r.Render(context.Background(), "/ok", strings.Repeat("x", 200), "{}"); err == nil {
		t.Fatal("expected an output limit error")
	}
	check("oversized render")
	mustRender(t, r)
}

func TestPoolReplacesBloatedRenderers(t *testing.T) {
	opts := testOptions()
	opts.ContextPerRender = true
	pool, err := NewPoolWithOptions(1, "bundle.js", opts)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	first := pool.Acquire()
	mustRender(t, first)
	pool.Release(first)
	if r := pool.Acquire(); r != first {
		t.Fatal("small renderer was replaced")
	}

	ctx, err := newContext(first.iso, first.consoleTmpl)
	if err != nil {
		t.Fatal(err)
	}
	if err := exec(ctx, "globalThis.ballast = Array.from({ length: 2e7 }, (_, i) => i + 0.5); 0", "ballast.js"); err != nil {
		t.Fatal(err)
	}
	pool.Release(first)
	second := pool.Acquire()
	if second == first {
		t.Fatal("bloated renderer was not replaced")
	}
	mustRender(t, second)
	pool.Release(second)
}

func TestCancelledBeforeStart(t *testing.T) {
	bothModes(t, func(t *testing.T, opts RendererOptions) {
		r := newTestRenderer(t, opts)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := r.Render(ctx, "/ok", "{}", "{}"); !errors.Is(err, context.Canceled) {
			t.Fatalf("Render err = %v, want context.Canceled", err)
		}
		if _, err := r.Discover(ctx, "/ok"); !errors.Is(err, context.Canceled) {
			t.Fatalf("Discover err = %v, want context.Canceled", err)
		}
		if r.IsPoisoned() {
			t.Fatal("renderer poisoned although no script ran")
		}
		mustRender(t, r)
	})
}

func TestTimeoutPoisons(t *testing.T) {
	bothModes(t, func(t *testing.T, opts RendererOptions) {
		opts.Timeout = 50 * time.Millisecond
		calls := map[string]func(*Renderer) error{
			"render": func(r *Renderer) error {
				_, err := r.Render(context.Background(), "/spin", "{}", "{}")
				return err
			},
			"discover": func(r *Renderer) error {
				_, err := r.Discover(context.Background(), "/spin")
				return err
			},
		}
		for name, call := range calls {
			r := newTestRenderer(t, opts)
			if err := call(r); err == nil || !strings.Contains(err.Error(), "timed out") {
				t.Errorf("%s err = %v, want timeout", name, err)
			}
			if !r.IsPoisoned() {
				t.Errorf("%s: renderer not poisoned", name)
			}
			if err := call(r); err == nil || !strings.Contains(err.Error(), "poisoned") {
				t.Errorf("%s on a poisoned renderer: err = %v", name, err)
			}
		}
	})
}

func TestCancelDuringRender(t *testing.T) {
	bothModes(t, func(t *testing.T, opts RendererOptions) {
		r := newTestRenderer(t, opts)
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		if _, err := r.Render(ctx, "/spin", "{}", "{}"); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v, want context.DeadlineExceeded", err)
		}
		if !r.IsPoisoned() {
			t.Fatal("renderer not poisoned")
		}
	})
}

func TestResetTimesOut(t *testing.T) {
	opts := testOptions()
	opts.Timeout = 50 * time.Millisecond
	r := newTestRenderer(t, opts)
	if _, err := r.Render(context.Background(), "/spin-reset", "{}", "{}"); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := r.Render(context.Background(), "/ok", "{}", "{}")
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "timed out") {
			t.Fatalf("err = %v, want timeout", err)
		}
	case <-time.After(5 * time.Second):
		r.iso.TerminateExecution()
		<-done
		t.Fatal("reset ran without a timeout")
	}
}

func TestCancelNearCompletion(t *testing.T) {
	bothModes(t, func(t *testing.T, opts RendererOptions) {
		pool, err := NewPoolWithOptions(2, "bundle.js", opts)
		if err != nil {
			t.Fatal(err)
		}
		defer pool.Close()
		for range 300 {
			r := pool.Acquire()
			ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Microsecond+rand.N(1500*time.Microsecond))
			_, err := r.Render(ctx, "/burn", "{}", "{}")
			cancel()
			if r.IsPoisoned() && err == nil {
				t.Fatal("poisoned renderer returned no error")
			}
			if !r.IsPoisoned() {
				mustRender(t, r)
			}
			pool.Release(r)
		}
	})
}

func TestPoolRecoversFromTimeouts(t *testing.T) {
	bothModes(t, func(t *testing.T, opts RendererOptions) {
		opts.Timeout = 250 * time.Millisecond
		pool, err := NewPoolWithOptions(2, "bundle.js", opts)
		if err != nil {
			t.Fatal(err)
		}
		defer pool.Close()
		var wg sync.WaitGroup
		for i := range 40 {
			wg.Go(func() {
				url := "/ok"
				if i%10 == 0 {
					url = "/spin"
				}
				err := pool.With(func(r *Renderer) error {
					_, err := r.Render(context.Background(), url, "{}", "{}")
					return err
				})
				if (err != nil) != (url == "/spin") {
					t.Errorf("%s: err = %v", url, err)
				}
			})
		}
		wg.Wait()
	})
}

func TestPanickingLogger(t *testing.T) {
	bothModes(t, func(t *testing.T, opts RendererOptions) {
		opts.Logger = func(format string, _ ...any) {
			if strings.HasPrefix(format, "[JS") {
				panic("logger")
			}
		}
		r := newTestRenderer(t, opts)
		mustRender(t, r)
		mustRender(t, r)
	})
}

func TestBrokenBundle(t *testing.T) {
	bothModes(t, func(t *testing.T, opts RendererOptions) {
		for _, bundle := range []string{"broken.js", "missing.js"} {
			if _, err := NewRenderer(bundle, opts); err == nil {
				t.Errorf("%s: expected an error", bundle)
			}
		}
	})
}

func TestHandlerRecoversFromTimeout(t *testing.T) {
	h, err := NewHandler(Config{
		FS:            testFS,
		BundlePath:    "bundle.js",
		TemplatePath:  "index.html",
		RenderTimeout: 50 * time.Millisecond,
		Logger:        func(string, ...any) {},
	})
	if err != nil {
		t.Fatal(err)
	}
	get := func(url string) int {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, url, nil))
		return w.Code
	}
	for _, step := range []struct {
		url  string
		want int
	}{{"/ok", 200}, {"/spin", 500}, {"/ok", 200}, {"/spin-reset", 200}, {"/ok", 500}, {"/ok", 200}} {
		if got := get(step.url); got != step.want {
			t.Fatalf("%s = %d, want %d", step.url, got, step.want)
		}
	}
	h.Close()
	if got := get("/ok"); got != 503 {
		t.Errorf("closed handler = %d, want 503", got)
	}
}

func TestHandlerCloseDuringRequests(t *testing.T) {
	h, err := NewHandler(Config{
		FS:           testFS,
		BundlePath:   "bundle.js",
		TemplatePath: "index.html",
		Logger:       func(string, ...any) {},
	})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/burn", nil))
			if w.Code != 200 && w.Code != 503 {
				t.Errorf("status = %d", w.Code)
			}
		})
	}
	time.Sleep(10 * time.Millisecond)
	h.Close()
	wg.Wait()
}
