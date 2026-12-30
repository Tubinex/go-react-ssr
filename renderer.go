package ssr

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"strings"
	"sync"
	"time"

	v8 "rogchap.com/v8go"
)

//go:embed shims/*.js
var shimFS embed.FS

const maxHeapGrowth = 128 << 20

var errTimeout = errors.New("timeout")

type RendererOptions struct {
	Timeout          time.Duration
	BundleGlobal     string
	Logger           func(format string, args ...any)
	MaxOutputBytes   int
	ExtraShims       []string
	ContextPerRender bool
	FS               fs.FS
}

type RenderResult struct {
	HTML     string
	Status   int
	Redirect string
	Headers  map[string]string
}

type compiledScript struct {
	unbound *v8.UnboundScript
	origin  string
}

type Renderer struct {
	iso  *v8.Isolate
	logf func(string, ...any)
	ctx  *v8.Context

	consoleTmpl *v8.ObjectTemplate
	scripts     []compiledScript

	timeout          time.Duration
	maxOutputBytes   int
	contextPerRender bool
	initialHeap      uint64
	poisoned         bool
	closeOnce        sync.Once
}

func (r *Renderer) IsPoisoned() bool { return r.poisoned }

// V8 keeps discarded contexts until the isolate nears its heap limit of more than a gigabyte.
func (r *Renderer) isBloated() bool {
	return r.contextPerRender && r.iso.GetHeapStatistics().TotalHeapSize > r.initialHeap+maxHeapGrowth
}

func NewRenderer(bundlePath string, opts RendererOptions) (*Renderer, error) {
	if opts.ContextPerRender {
		return newRendererFresh(bundlePath, opts)
	}
	return newRendererReuse(bundlePath, opts)
}

func newRendererReuse(bundlePath string, opts RendererOptions) (*Renderer, error) {
	logf := resolveLogger(opts.Logger)

	iso := v8.NewIsolate()
	ctx, err := newContext(iso, buildConsoleTemplate(iso, logf))
	if err != nil {
		iso.Dispose()
		return nil, err
	}

	logf("go-react-ssr: loading SSR bundle from: %s", bundlePath)

	if err := runAllScripts(ctx, bundlePath, opts); err != nil {
		ctx.Close()
		iso.Dispose()
		return nil, err
	}

	logf("go-react-ssr: SSR bundle loaded successfully")
	return &Renderer{
		iso:            iso,
		ctx:            ctx,
		logf:           logf,
		timeout:        opts.Timeout,
		maxOutputBytes: opts.MaxOutputBytes,
	}, nil
}

func newRendererFresh(bundlePath string, opts RendererOptions) (*Renderer, error) {
	logf := resolveLogger(opts.Logger)

	iso := v8.NewIsolate()
	consoleTmpl := buildConsoleTemplate(iso, logf)

	logf("go-react-ssr: compiling SSR bundle (ContextPerRender mode): %s", bundlePath)

	scripts, err := compileAllScripts(iso, bundlePath, opts)
	if err != nil {
		iso.Dispose()
		return nil, err
	}

	if err := verifyBundle(iso, consoleTmpl, scripts); err != nil {
		iso.Dispose()
		return nil, err
	}

	logf("go-react-ssr: SSR bundle compiled and verified")
	return &Renderer{
		iso:              iso,
		consoleTmpl:      consoleTmpl,
		logf:             logf,
		scripts:          scripts,
		timeout:          opts.Timeout,
		maxOutputBytes:   opts.MaxOutputBytes,
		contextPerRender: true,
		initialHeap:      iso.GetHeapStatistics().TotalHeapSize,
	}, nil
}

func (r *Renderer) Render(ctx context.Context, url, initialData, options string) (RenderResult, error) {
	raw, err := r.run(ctx, buildRenderScript(url, initialData, options), "render.js")
	if err != nil {
		return RenderResult{}, err
	}
	if r.maxOutputBytes > 0 && len(raw) > r.maxOutputBytes {
		return RenderResult{}, fmt.Errorf("go-react-ssr: render output exceeded %d bytes", r.maxOutputBytes)
	}
	result, fallback := parseRenderResult(raw)
	if fallback {
		r.logf("go-react-ssr: render output begins with '{' but failed JSON parse; treating as raw HTML")
	}
	return result, nil
}

func (r *Renderer) Discover(ctx context.Context, url string) (string, error) {
	urlJSON, _ := json.Marshal(url)
	raw, err := r.run(ctx, fmt.Sprintf(`discover(%s)`, urlJSON), "discover.js")
	if err != nil {
		return "", err
	}
	if r.maxOutputBytes > 0 && len(raw) > r.maxOutputBytes {
		return "", fmt.Errorf("go-react-ssr: discover output exceeded %d bytes", r.maxOutputBytes)
	}
	return raw, nil
}

func (r *Renderer) run(ctx context.Context, script, origin string) (string, error) {
	if r.poisoned {
		return "", errors.New("go-react-ssr: renderer is poisoned")
	}
	if err := ctx.Err(); err != nil {
		return "", fmt.Errorf("go-react-ssr: JS execution cancelled: %w", err)
	}

	jsCtx := r.ctx
	if r.contextPerRender {
		var err error
		if jsCtx, err = newContext(r.iso, r.consoleTmpl); err != nil {
			return "", err
		}
		defer jsCtx.Close()
	}

	var raw string
	err := r.guard(ctx, func() error {
		if err := r.prepare(jsCtx); err != nil {
			return err
		}
		val, err := jsCtx.RunScript(script, origin)
		if err != nil {
			return wrapJSErr(err, "go-react-ssr: script error")
		}
		defer val.Release()
		raw = val.String()
		return nil
	})
	return raw, err
}

func (r *Renderer) prepare(jsCtx *v8.Context) error {
	if r.contextPerRender {
		return runCompiled(jsCtx, r.scripts)
	}
	if err := exec(jsCtx, "__ssr_reset__()", "reset.js"); err != nil {
		r.poisoned = true
		return wrapJSErr(err, "go-react-ssr: reset failed, renderer poisoned")
	}
	return nil
}

// V8 keeps a termination pending when no script is running and applies it to the next one, so a
// renderer that was terminated is always poisoned, even if the script finished first.
func (r *Renderer) guard(ctx context.Context, fn func() error) error {
	runCtx := ctx
	if r.timeout > 0 {
		var cancel context.CancelFunc
		runCtx, cancel = context.WithTimeoutCause(ctx, r.timeout, errTimeout)
		defer cancel()
	}

	terminated := make(chan struct{})
	stop := context.AfterFunc(runCtx, func() {
		r.iso.TerminateExecution()
		close(terminated)
	})

	err := fn()
	if stop() {
		return err
	}
	<-terminated
	r.poisoned = true
	if context.Cause(runCtx) == errTimeout {
		return fmt.Errorf("go-react-ssr: JS execution timed out after %s", r.timeout)
	}
	return fmt.Errorf("go-react-ssr: JS execution cancelled: %w", ctx.Err())
}

func (r *Renderer) Close() {
	r.closeOnce.Do(func() {
		if r.ctx != nil {
			r.ctx.Close()
		}
		if r.iso != nil {
			r.iso.Dispose()
		}
	})
}

func resolveLogger(logger func(string, ...any)) func(string, ...any) {
	if logger != nil {
		return logger
	}
	return log.Printf
}

func buildConsoleTemplate(iso *v8.Isolate, logf func(string, ...any)) *v8.ObjectTemplate {
	tmpl := v8.NewObjectTemplate(iso)
	makeLogger := func(level string) *v8.FunctionTemplate {
		return v8.NewFunctionTemplate(iso, func(info *v8.FunctionCallbackInfo) *v8.Value {
			defer info.Release()
			defer func() {
				if rc := recover(); rc != nil {
					log.Printf("go-react-ssr: logger panicked: %v", rc)
				}
			}()
			args := info.Args()
			parts := make([]string, len(args))
			for i, a := range args {
				parts[i] = a.String()
			}
			msg := sanitizeLogMsg(strings.Join(parts, " "))
			logf("[JS console.%s] %s", level, msg)
			return nil
		})
	}
	tmpl.Set("log", makeLogger("log"))
	tmpl.Set("warn", makeLogger("warn"))
	tmpl.Set("error", makeLogger("error"))
	return tmpl
}

func newContext(iso *v8.Isolate, consoleTmpl *v8.ObjectTemplate) (*v8.Context, error) {
	ctx := v8.NewContext(iso)
	console, err := consoleTmpl.NewInstance(ctx)
	if err != nil {
		ctx.Close()
		return nil, fmt.Errorf("go-react-ssr: failed to create console instance: %w", err)
	}
	global := ctx.Global()
	err = global.Set("console", console)
	global.Release()
	console.Release()
	if err != nil {
		ctx.Close()
		return nil, fmt.Errorf("go-react-ssr: failed to set global console: %w", err)
	}
	return ctx, nil
}

func exec(ctx *v8.Context, src, origin string) error {
	val, err := ctx.RunScript(src, origin)
	if err != nil {
		return err
	}
	val.Release()
	return nil
}

func runCompiled(ctx *v8.Context, scripts []compiledScript) error {
	for _, s := range scripts {
		val, err := s.unbound.Run(ctx)
		if err != nil {
			return wrapJSErr(err, fmt.Sprintf("go-react-ssr: failed to run %s", s.origin))
		}
		val.Release()
	}
	return nil
}

func runAllScripts(ctx *v8.Context, bundlePath string, opts RendererOptions) error {
	runtimeShim, err := shimFS.ReadFile("shims/shim_runtime.js")
	if err != nil {
		return fmt.Errorf("go-react-ssr: failed to read shim_runtime.js: %w", err)
	}
	if err := exec(ctx, string(runtimeShim), "shim_runtime.js"); err != nil {
		return wrapJSErr(err, "go-react-ssr: failed to install SSR shims")
	}

	for _, shimPath := range opts.ExtraShims {
		shimSrc, err := readFile(opts.FS, shimPath)
		if err != nil {
			return fmt.Errorf("go-react-ssr: failed to read extra shim %s: %w", shimPath, err)
		}
		if err := exec(ctx, string(shimSrc), shimPath); err != nil {
			return wrapJSErr(err, fmt.Sprintf("go-react-ssr: failed to run extra shim %s", shimPath))
		}
	}

	src, err := readFile(opts.FS, bundlePath)
	if err != nil {
		return fmt.Errorf("go-react-ssr: failed to read SSR bundle: %w", err)
	}
	if err := exec(ctx, string(src), "bundle.js"); err != nil {
		return wrapJSErr(err, "go-react-ssr: failed to compile SSR bundle")
	}

	if opts.BundleGlobal != "" {
		exportName, _ := json.Marshal(opts.BundleGlobal)
		snippet := fmt.Sprintf("globalThis.__SSR_EXPORT__ = %s;", exportName)
		if err := exec(ctx, snippet, "ssr_export_hint.js"); err != nil {
			return wrapJSErr(err, "go-react-ssr: failed to set __SSR_EXPORT__")
		}
	}

	wire, err := shimFS.ReadFile("shims/wire_export.js")
	if err != nil {
		return fmt.Errorf("go-react-ssr: failed to read wire_export.js: %w", err)
	}
	if err := exec(ctx, string(wire), "wire_export.js"); err != nil {
		return wrapJSErr(err, "go-react-ssr: failed to wire exports")
	}
	return nil
}

func compileAllScripts(iso *v8.Isolate, bundlePath string, opts RendererOptions) ([]compiledScript, error) {
	var scripts []compiledScript

	runtimeShim, err := shimFS.ReadFile("shims/shim_runtime.js")
	if err != nil {
		return nil, fmt.Errorf("go-react-ssr: failed to read shim_runtime.js: %w", err)
	}
	if s, err := compile(iso, string(runtimeShim), "shim_runtime.js"); err != nil {
		return nil, err
	} else {
		scripts = append(scripts, s)
	}

	for _, shimPath := range opts.ExtraShims {
		shimSrc, err := readFile(opts.FS, shimPath)
		if err != nil {
			return nil, fmt.Errorf("go-react-ssr: failed to read extra shim %s: %w", shimPath, err)
		}
		if s, err := compile(iso, string(shimSrc), shimPath); err != nil {
			return nil, err
		} else {
			scripts = append(scripts, s)
		}
	}

	src, err := readFile(opts.FS, bundlePath)
	if err != nil {
		return nil, fmt.Errorf("go-react-ssr: failed to read SSR bundle: %w", err)
	}
	if s, err := compile(iso, string(src), "bundle.js"); err != nil {
		return nil, err
	} else {
		scripts = append(scripts, s)
	}

	if opts.BundleGlobal != "" {
		exportName, _ := json.Marshal(opts.BundleGlobal)
		snippet := fmt.Sprintf("globalThis.__SSR_EXPORT__ = %s;", exportName)
		if s, err := compile(iso, snippet, "ssr_export_hint.js"); err != nil {
			return nil, err
		} else {
			scripts = append(scripts, s)
		}
	}

	wire, err := shimFS.ReadFile("shims/wire_export.js")
	if err != nil {
		return nil, fmt.Errorf("go-react-ssr: failed to read wire_export.js: %w", err)
	}
	if s, err := compile(iso, string(wire), "wire_export.js"); err != nil {
		return nil, err
	} else {
		scripts = append(scripts, s)
	}

	return scripts, nil
}

func compile(iso *v8.Isolate, src, origin string) (compiledScript, error) {
	u, err := iso.CompileUnboundScript(src, origin, v8.CompileOptions{Mode: v8.CompileModeEager})
	if err != nil {
		return compiledScript{}, wrapJSErr(err, fmt.Sprintf("go-react-ssr: failed to compile %s", origin))
	}
	return compiledScript{unbound: u, origin: origin}, nil
}

func verifyBundle(iso *v8.Isolate, consoleTmpl *v8.ObjectTemplate, scripts []compiledScript) error {
	ctx, err := newContext(iso, consoleTmpl)
	if err != nil {
		return err
	}
	defer ctx.Close()
	return runCompiled(ctx, scripts)
}

func buildRenderScript(url, initialData, options string) string {
	urlJSON, _ := json.Marshal(url)
	dataJSON, _ := json.Marshal(initialData)
	optsJSON, _ := json.Marshal(options)
	return fmt.Sprintf(
		`(function(u,s,o){return render(u,s,o);}(%s,%s,%s))`,
		urlJSON, dataJSON, optsJSON,
	)
}

func sanitizeLogMsg(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, `\x%02x`, r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func parseRenderResult(raw string) (RenderResult, bool) {
	if len(raw) > 0 && raw[0] == '{' {
		var obj struct {
			HTML     string            `json:"html"`
			Status   int               `json:"status"`
			Redirect string            `json:"redirect"`
			Headers  map[string]string `json:"headers"`
		}
		if err := json.Unmarshal([]byte(raw), &obj); err == nil {
			return RenderResult{
				HTML:     obj.HTML,
				Status:   obj.Status,
				Redirect: obj.Redirect,
				Headers:  obj.Headers,
			}, false
		}
		return RenderResult{HTML: raw}, true
	}
	return RenderResult{HTML: raw}, false
}

func readFile(fsys fs.FS, name string) ([]byte, error) {
	if fsys == nil {
		return os.ReadFile(name)
	}
	return fs.ReadFile(fsys, name)
}
