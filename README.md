# go-react-ssr

A Go library for server-side rendering React applications using an embedded V8 JavaScript engine ([rogchap/v8go](https://github.com/rogchap/v8go)).

## Installation

```
go get github.com/tubinex/go-react-ssr
```

## Quick start

```go
import ssr "github.com/tubinex/go-react-ssr"

handler, err := ssr.NewHandler(ssr.Config{
    BundlePath:   "dist/server.js",
    TemplatePath: "dist/index.html",
    StaticDir:    "dist/assets",
})
if err != nil {
    log.Fatal(err)
}
defer handler.Close()

http.Handle("/", handler)
http.ListenAndServe(":8080", nil)
```

### Embedded files

Set `FS` to read the bundle, the template, static files and extra shims from any `fs.FS`, for example an `embed.FS`. Paths are then slash-separated and relative to it:

```go
//go:embed all:dist
var dist embed.FS

handler, err := ssr.NewHandler(ssr.Config{
    FS:           dist,
    BundlePath:   "dist/server/server.js",
    TemplatePath: "dist/client/index.html",
    StaticDir:    "dist/client",
})
```

`RendererOptions` has the same field for renderers and pools created directly. Without `FS`, everything is read from the operating system's filesystem as before.

---

## Bundle requirements

The React bundle has to export a `render` function on `globalThis`

### `render(url, initialData, options) → string | object`

| Argument | Type | Description |
|---|---|---|
| `url` | `string` | Full request URI, e.g. `/products?page=2` |
| `initialData` | `string` | JSON string of pre-loaded data (see [Registry](#registry--data-loading)) |
| `options` | `string` | JSON string from `RequestEnricher`, or `"{}"` |

The return value can be:

- A plain string - treated directly as the HTML fragment to inject into `<div id="root">`.
- A JSON object string - parsed and used as a `RenderResult`:

```json
{
  "html": "<div>...</div>",
  "status": 200,
  "redirect": "",
  "headers": { "X-Custom": "value" }
}
```

If the output starts with `{` but fails JSON parsing, it is used as raw HTML and a warning is logged.

### `discover(url) → string` (optional)

Returns a JSON array of resource specs that the handler should load before rendering:

```js
'[{"key":"user","params":{"id":42}},{"key":"settings"}]'
```

### `reset()` (optional)

Called before each `render()` and `discover()` (if context-reuse is enabled) to clean up module-level state, store singletons, in-memory caches, etc. See [Context modes](#context-modes)

### Exporting from your bundle

The simplest approach is to assign to `globalThis`:

```js
// server-entry.js
globalThis.render   = (url, data, opts) => { /* ... */ return html; };
globalThis.discover = (url)             => { /* ... */ return JSON.stringify(specs); };
globalThis.reset    = ()                => { /* clear module state */ };
```

If your bundler wraps output in a namespace object (e.g. `globalThis.MyApp`), set `BundleGlobal: "MyApp"` in `Config` so it will resolve `render`/`discover`/`reset` from that namespace automatically.

---

## Context modes

### `ContextPerRender: false` (default) - context reuse

One V8 context is created at startup. Scripts are evaluated once and kept warm, before each `render()` and `discover()`:

1. `__ssr_reset__()` runs, which calls the built-in shim reset and your optional `reset()` export.
2. `render()` or `discover()` is called on the already-warm context.

**Tradeoff:** Very fast (no JS boot cost per request), but your bundle's module-level state persists across renders. You must export `reset()` to clear anything that can't be shared.

If a render times out or triggers `TerminateExecution`, the renderer is marked poisoned and will not be reused.

### `ContextPerRender: true` - fresh context

Scripts are compiled to `UnboundScript` at startup, each render creates a new V8 context, re-runs all scripts, calls `render()`, then discards the context.

**Tradeoff:** Complete isolation between requests, no shared state, no need for `reset()`. Slower per request because scripts re-execute from scratch each time. V8 frees discarded contexts late, so a `Pool` replaces a renderer in the background once its heap has grown by 128 MB. A `Renderer` used without a pool can grow to V8's heap limit.

---

## Pool

For production use, run a pool of renderers to serve concurrent requests:

```go
pool, err := ssr.NewPool(4, "dist/server.js", 5*time.Second)
// or with full options:
pool, err := ssr.NewPoolWithOptions(4, "dist/server.js", ssr.RendererOptions{
    Timeout:          5 * time.Second,
    ContextPerRender: true,
}, ssr.PoolOptions{
    OnReplenishFail: func(err error) { log.Printf("renderer replenishment failed: %v", err) },
})

handler, err := ssr.NewHandlerWithPool(pool, ssr.Config{
    TemplatePath: "dist/index.html",
})
```

`Acquire` blocks until a renderer is available, when a renderer is released with `Release`, a poisoned renderer is discarded and replaced in the background. If creating the replacement fails, `OnReplenishFail` is called and the pool keeps retrying with a growing delay, so its capacity stays constant over time.

---

## Handler

`Handler` implements `http.Handler`. It orchestrates the full SSR pipeline per request:

1. If `StaticDir` is set and the path resolves to an existing file, it is served directly.
2. If a `Registry` is configured, calls `discover(url)` on the renderer to get resource specs.
3. Resolves all specs via the Registry.
4. Calls `render(url, initialData, options)`.
5. Injects the result into the HTML template and writes the response.

### Template format

Your `index.html` is a shell that the handler patches at runtime. Use these markers:

| Marker | What gets injected |
|---|---|
| `<div id="root"><!--ssr-outlet--></div>` | Rendered HTML (preferred form) |
| `<div id="root"></div>` | Rendered HTML (fallback) |
| `<!--initial-data-outlet-->` | `<script id="__INITIAL_DATA__" type="application/json">…</script>` |
| `</head>` | Head tags extracted from render output (`<title>`, `<meta>`, `<link>`) |
| `</body>` | Root div and initial-data script, if outlet markers are absent |

If neither `<!--ssr-outlet-->` nor `<div id="root"></div>` is found, a `<div id="root">` wrapping the rendered HTML is appended before `</body>`

### Initial data injection

The pre-loaded data JSON is embedded in the page as:

```html
<script id="__INITIAL_DATA__" type="application/json">{"user":…}</script>
```

Your client-side code reads this at hydration time.

Set `InitialDataNonce` on `Config` to add a `nonce="…"` attribute to this script tag.

### Head tag extraction

If the `render()` return value starts with `<title>`, `<meta>`, or `<link>` tags, the handler strips them from the HTML body and injects them just before `</head>`. Only those three tag types are recognised; anything else is left in the body. `<meta http-equiv="…">` tags whose header name appears in `BlockedResponseHeaders` are silently dropped.

### Redirects

If `RenderResult.Redirect` is non-empty, the handler issues an HTTP redirect. By default only same-host redirects are allowed; set `AllowExternalRedirects: true` to permit cross-origin redirects. Malformed redirect URLs are also blocked.

### Response headers

`RenderResult.Headers` are forwarded to the HTTP response, **except** any key in `BlockedResponseHeaders`. By default the following are blacklisted:

```
set-cookie, location, content-security-policy, content-security-policy-report-only,
x-frame-options, strict-transport-security, access-control-allow-origin,
access-control-allow-headers, access-control-allow-methods,
access-control-expose-headers, access-control-max-age
```

Supply `BlockedResponseHeaders` in `Config` to replace this list entirely, setting it to `nil` uses the defaults, setting it to `[]string{}` disables blocking.

---

## Registry / data loading

```go
reg := ssr.NewRegistry()

reg.Register("user", func(ctx context.Context, params map[string]any) (any, error) {
    id := params["id"]
    return db.GetUser(ctx, id)
})

handler, _ := ssr.NewHandler(ssr.Config{
    Registry: reg,
    MaxSpecs: 20,
    // ...
})
```

`Resolve` runs all loaders concurrently. Unknown, failing or panicking loaders are skipped with a warning by default; pass `ResolveOptions{Strict: true}` when calling `Resolve` directly to get hard errors instead.

---

## Browser shims

The library injects `shims/shim_runtime.js` before your bundle. It polyfills:

| API | Behaviour |
|---|---|
| `process.env.NODE_ENV` | `"production"` (unless already set) |
| `setTimeout` / `clearTimeout` | **No-ops** - callbacks are never called |
| `setInterval` / `clearInterval` | **No-ops** |
| `setImmediate` / `clearImmediate` | **No-ops**  |
| `queueMicrotask` | Implemented via `Promise.resolve()` |
| `localStorage` / `sessionStorage` | In-memory only, cleared before each render |
| `MessageChannel` | Functional stub using `queueMicrotask` |
| `URLSearchParams` / `URL` | Full implementations |
| `window` / `self` | Aliases to `globalThis` |
| `location` | Built from `__BASE_URL__` (defaults to `"/"`) reset before each render |
| `navigator.userAgent` | `"v8go-ssr"` |
| `navigator.language` | `"en"` |
| `document` | Minimal stub with `createElement`, `getElementById`, `querySelector`, etc. |
| `Element` / `HTMLElement` / `Node` / `SVGElement` | Constructor stubs |
| `addEventListener` / `removeEventListener` / `dispatchEvent` | No-ops on `globalThis` |
| `matchMedia` | Always returns `matches: false` |
| `ResizeObserver` / `MutationObserver` / `IntersectionObserver` | No-op stubs |
| `getComputedStyle` | Returns `el.style` |
| `TextEncoder` / `TextDecoder` | UTF-8 implementations |
| `performance.now` | Relative to module load time |

You can set `ExtraShims: []string{"path/to/my-shim.js"}` in `Config`/`RendererOptions` to inject additional shims after the built-in ones.

---

## Renderer lifecycle and poisoning

A `Renderer` is poisoned when:

- A render, discover or reset call times out.
- The Go `context.Context` is cancelled while a script is running (triggering `TerminateExecution`). A context that is already cancelled when the call starts returns an error without poisoning.
- The context-reuse reset script fails.

Calling `Render` or `Discover` on a poisoned renderer returns an error. The `Pool` detects `IsPoisoned()` on release, discards the renderer, and spawns a replacement automatically. A `Handler` created with `NewHandler` uses a pool of one renderer and recovers the same way.

A `Renderer` is not safe for concurrent use; use a `Pool` for that.

---

## Config reference

```go
ssr.Config{
    BundlePath:   "dist/server.js",   // required
    TemplatePath: "dist/index.html",  // required
    StaticDir:    "dist",             // optional static file root

    ContextPerRender: false,          // true = fresh context per request
    RenderTimeout:    5 * time.Second,
    MaxOutputBytes:   1 << 20,
    MaxSpecs:         50,             // cap discover() spec count

    BundleGlobal: "MyApp",           // namespace for render/discover/reset exports
    ExtraShims:   []string{"shim.js"},

    Registry:        reg,
    RequestEnricher: func(r *http.Request) map[string]any {
        return map[string]any{"lang": r.Header.Get("Accept-Language")}
    },
    CacheControl:       "no-store",
    InitialDataNonce:   nonce,
    AllowExternalRedirects: false,
    BlockedResponseHeaders: nil,     // nil = use defaults

    Logger: func(format string, args ...any) { slog.Info(fmt.Sprintf(format, args...)) },

    OnRenderComplete: func(url string, d time.Duration, err error) { /* metrics */ },
    OnPoolWait:       func(url string, waited time.Duration)       { /* metrics */ },
    OnDiscoverError:  func(url string, err error)                  { /* metrics */ },
}
```

---

## RendererOptions reference

Used when constructing a `Renderer` or `Pool` directly:

```go
ssr.RendererOptions{
    Timeout:          5 * time.Second,
    BundleGlobal:     "MyApp",
    Logger:           log.Printf,
    MaxOutputBytes:   1 << 20,
    ExtraShims:       []string{"extra.js"},
    ContextPerRender: true,
}
```

---

## Observability

```go
cfg := ssr.Config{
    OnRenderComplete: func(url string, d time.Duration, err error) {
        renderDuration.Observe(d.Seconds())
    },
    OnPoolWait: func(url string, waited time.Duration) {
        poolWaitDuration.Observe(waited.Seconds())
    },
    OnDiscoverError: func(url string, err error) {
        discoverErrors.Inc()
    },
}
```

`OnPoolWait` is only called when the wait duration is non-zero (i.e. the renderer was not immediately available)

JavaScript `console.log/warn/error` calls are forwarded to the Go logger with the prefix `[JS console.<level>]`

---

## Known limitations

- **No async rendering.** V8go executes JavaScript synchronously. React's streaming/suspense APIs that defer rendering via async boundaries will not work as expected. Your `render()` function must return a result synchronously.
- **No Node.js built-ins.** The shim layer is browser-compatible only. `require`, `__dirname`, `Buffer`, Node streams, etc. are not available unless you shim them via `ExtraShims`.
- **Document stub is minimal.** `querySelector` only handles simple selectors (`#id`, `.class`, `tagname`). Complex CSS selectors are not supported and return `null`.

---

## License

[MIT](LICENSE)
