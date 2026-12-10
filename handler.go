package ssr

import (
	"encoding/json"
	"fmt"
	"html"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var DefaultBlockedResponseHeaders = []string{
	"set-cookie",
	"location",
	"content-security-policy",
	"content-security-policy-report-only",
	"x-frame-options",
	"strict-transport-security",
	"access-control-allow-origin",
	"access-control-allow-headers",
	"access-control-allow-methods",
	"access-control-expose-headers",
	"access-control-max-age",
}

type Config struct {
	// Filesystem path to the compiled React SSR bundle. (required)
	BundlePath string

	// Filesystem path to the index.html shell template. (required)
	TemplatePath string

	// Directory to serve static files from. (optional)
	StaticDir string

	// FS, when set, is where BundlePath, TemplatePath, StaticDir and ExtraShims are resolved, for example
	// an embed.FS. Paths are then slash-separated and relative to it. Nil uses the operating system's filesystem.
	FS fs.FS

	// List of filesystem paths to JavaScript files evaluated
	// after the built-in shims but before the SSR bundle.
	ExtraShims []string

	// ContextPerRender creates a fresh V8 context for every render, guaranteeing
	// complete JS state isolation between requests.
	ContextPerRender bool

	Registry        *Registry
	Logger          func(format string, args ...any)
	BundleGlobal    string
	RenderTimeout   time.Duration
	RequestEnricher func(*http.Request) map[string]any
	CacheControl    string

	MaxOutputBytes int

	OnRenderComplete func(url string, duration time.Duration, err error)
	OnPoolWait       func(url string, waited time.Duration)
	OnDiscoverError  func(url string, err error)

	BlockedResponseHeaders []string
	AllowExternalRedirects bool
	MaxSpecs               int
	InitialDataNonce       string
}

type Handler struct {
	renderer       *Renderer
	mu             sync.Mutex
	pool           *Pool
	cfg            Config
	logf           func(string, ...any)
	tmpl           string
	blockedHeaders map[string]bool
}

func NewHandler(cfg Config) (*Handler, error) {
	tmplBytes, err := readFile(cfg.FS, cfg.TemplatePath)
	if err != nil {
		return nil, fmt.Errorf("go-react-ssr: failed to read template: %w", err)
	}
	r, err := NewRenderer(cfg.BundlePath, RendererOptions{
		Timeout:          cfg.RenderTimeout,
		BundleGlobal:     cfg.BundleGlobal,
		Logger:           cfg.Logger,
		MaxOutputBytes:   cfg.MaxOutputBytes,
		ExtraShims:       cfg.ExtraShims,
		ContextPerRender: cfg.ContextPerRender,
		FS:               cfg.FS,
	})
	if err != nil {
		return nil, err
	}
	logf := cfg.Logger
	if logf == nil {
		logf = log.Printf
	}
	return &Handler{
		renderer:       r,
		cfg:            cfg,
		logf:           logf,
		tmpl:           string(tmplBytes),
		blockedHeaders: buildBlockedHeaderSet(cfg.BlockedResponseHeaders),
	}, nil
}

func NewHandlerWithPool(pool *Pool, cfg Config) (*Handler, error) {
	tmplBytes, err := readFile(cfg.FS, cfg.TemplatePath)
	if err != nil {
		return nil, fmt.Errorf("go-react-ssr: failed to read template: %w", err)
	}
	logf := cfg.Logger
	if logf == nil {
		logf = log.Printf
	}
	return &Handler{
		pool:           pool,
		cfg:            cfg,
		logf:           logf,
		tmpl:           string(tmplBytes),
		blockedHeaders: buildBlockedHeaderSet(cfg.BlockedResponseHeaders),
	}, nil
}

func buildBlockedHeaderSet(headers []string) map[string]bool {
	if headers == nil {
		headers = DefaultBlockedResponseHeaders
	}
	m := make(map[string]bool, len(headers))
	for _, h := range headers {
		m[strings.ToLower(h)] = true
	}
	return m
}

func (h *Handler) Close() {
	if h.renderer != nil {
		h.renderer.Close()
	}
}

func (h *Handler) withRenderer(_ http.ResponseWriter, r *http.Request, fn func(*Renderer) error) error {
	if h.pool != nil {
		url := r.URL.RequestURI()
		t0 := time.Now()
		rnd, err := h.pool.AcquireCtx(r.Context())
		if err != nil {
			return err
		}
		waited := time.Since(t0)
		if waited > 0 && h.cfg.OnPoolWait != nil {
			h.cfg.OnPoolWait(url, waited)
		}
		defer h.pool.Release(rnd)
		return fn(rnd)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return fn(h.renderer)
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	defer func() {
		if rc := recover(); rc != nil {
			h.logf("[go-react-ssr] panic serving %s: %v", r.URL.Path, rc)
			http.Error(w, "internal server error", http.StatusInternalServerError)
		}
	}()

	if h.cfg.StaticDir != "" && h.serveStaticIfExists(w, r) {
		return
	}

	url := r.URL.RequestURI()
	optionsJSON := []byte("{}")
	if h.cfg.RequestEnricher != nil {
		if b, err := json.Marshal(h.cfg.RequestEnricher(r)); err == nil {
			optionsJSON = b
		} else {
			h.logf("[go-react-ssr] RequestEnricher marshal failed for %s: %v", url, err)
		}
	}

	var (
		result      RenderResult
		renderErr   error
		initialData []byte
	)

	renderStart := time.Now()
	pipelineErr := h.withRenderer(w, r, func(rnd *Renderer) error {
		var specs []Spec
		if h.cfg.Registry != nil {
			raw, err := rnd.Discover(r.Context(), url)
			if err != nil {
				h.logf("[go-react-ssr] discover error for %s: %v", url, err)
				if h.cfg.OnDiscoverError != nil {
					h.cfg.OnDiscoverError(url, err)
				}
				if rnd.IsPoisoned() {
					renderErr = err
					return nil
				}
			} else {
				specs, err = ParseSpecs([]byte(raw))
				if err != nil {
					h.logf("[go-react-ssr] parse specs error for %s: %v", url, err)
				} else if h.cfg.MaxSpecs > 0 && len(specs) > h.cfg.MaxSpecs {
					h.logf("[go-react-ssr] discover returned %d specs, capping at MaxSpecs=%d for %s", len(specs), h.cfg.MaxSpecs, url)
					specs = specs[:h.cfg.MaxSpecs]
				}
			}
		}

		initialMap := map[string]any{}
		if h.cfg.Registry != nil && len(specs) > 0 {
			res, err := h.cfg.Registry.Resolve(r.Context(), specs, &ResolveOptions{
				OnUnknown: func(key string) { h.logf("[go-react-ssr] unknown resource: %s", key) },
				OnError:   func(key string, e error) { h.logf("[go-react-ssr] loader error %s: %v", key, e) },
			})
			if err != nil {
				h.logf("[go-react-ssr] resolve error for %s: %v", url, err)
			} else {
				for _, warn := range res.Warnings {
					h.logf("[go-react-ssr] warn: %s", warn)
				}
				initialMap = res.Data
			}
		}
		initialData, _ = json.Marshal(initialMap)

		if renderErr == nil {
			result, renderErr = rnd.Render(r.Context(), url, string(initialData), string(optionsJSON))
		}
		return nil
	})

	if h.cfg.OnRenderComplete != nil {
		h.cfg.OnRenderComplete(url, time.Since(renderStart), renderErr)
	}

	if pipelineErr != nil {
		h.logf("[go-react-ssr] pipeline error for %s: %v", url, pipelineErr)
		http.Error(w, "renderer unavailable", http.StatusServiceUnavailable)
		return
	}

	if renderErr != nil {
		h.logf("[go-react-ssr] render error for %s: %v", url, renderErr)
		http.Error(w, "render error", http.StatusInternalServerError)
		return
	}

	if result.Redirect != "" {
		if !h.cfg.AllowExternalRedirects && isExternalRedirect(result.Redirect, r.Host) {
			h.logf("[go-react-ssr] blocked external redirect to %q for %s", result.Redirect, url)
			http.Error(w, "render error", http.StatusInternalServerError)
			return
		}
		http.Redirect(w, r, result.Redirect, clampStatus(result.Status, http.StatusFound))
		return
	}

	for k, v := range result.Headers {
		if !h.blockedHeaders[strings.ToLower(k)] {
			w.Header().Set(k, v)
		}
	}
	if h.cfg.CacheControl != "" {
		w.Header().Set("Cache-Control", h.cfg.CacheControl)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")

	w.WriteHeader(clampStatus(result.Status, http.StatusOK))

	if initialData == nil {
		initialData = []byte("{}")
	}
	page := buildPage(h.tmpl, result.HTML, initialData, h.cfg.InitialDataNonce, h.blockedHeaders)
	_, _ = w.Write([]byte(page))
}

func (h *Handler) serveStaticIfExists(w http.ResponseWriter, r *http.Request) bool {
	if h.cfg.FS != nil {
		return h.serveStaticFromFS(w, r)
	}
	clean := filepath.Clean(r.URL.Path)
	root := filepath.Clean(h.cfg.StaticDir)
	candidate := filepath.Join(root, clean)

	if !strings.HasPrefix(candidate, root+string(filepath.Separator)) && candidate != root {
		return false
	}
	info, err := os.Stat(candidate)
	if err != nil || info.IsDir() {
		return false
	}
	http.ServeFile(w, r, candidate)
	return true
}

func (h *Handler) serveStaticFromFS(w http.ResponseWriter, r *http.Request) bool {
	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if name == "" {
		return false
	}
	name = path.Join(h.cfg.StaticDir, name)
	if !fs.ValidPath(name) {
		return false
	}
	info, err := fs.Stat(h.cfg.FS, name)
	if err != nil || info.IsDir() {
		return false
	}
	http.ServeFileFS(w, r, h.cfg.FS, name)
	return true
}

func buildPage(tmpl, renderedHTML string, initialDataJSON []byte, nonce string, blocked map[string]bool) string {
	bodyHTML, headTags := extractFilteredHeadTags(renderedHTML, blocked)

	if headTags != "" {
		tmpl = strings.Replace(tmpl, `</head>`, headTags+`</head>`, 1)
	}

	if strings.Contains(tmpl, `<!--ssr-outlet-->`) {
		tmpl = strings.Replace(tmpl, `<div id="root"><!--ssr-outlet--></div>`, `<div id="root">`+bodyHTML+`</div>`, 1)
	} else if strings.Contains(tmpl, `<div id="root"></div>`) {
		tmpl = strings.Replace(tmpl, `<div id="root"></div>`, `<div id="root">`+bodyHTML+`</div>`, 1)
	} else {
		tmpl = strings.Replace(tmpl, `</body>`, `<div id="root">`+bodyHTML+`</div></body>`, 1)
	}

	inject := `<script id="__INITIAL_DATA__" type="application/json"`
	if nonce != "" {
		inject += ` nonce="` + html.EscapeString(nonce) + `"`
	}
	inject += `>` + safeJSONForInline(initialDataJSON) + `</script>`

	if strings.Contains(tmpl, `<!--initial-data-outlet-->`) {
		tmpl = strings.Replace(tmpl, `<!--initial-data-outlet-->`, inject, 1)
	} else {
		tmpl = strings.Replace(tmpl, `</body>`, inject+`</body>`, 1)
	}

	return tmpl
}

func extractHeadTags(rendered string) (body, headTags string) {
	pos := 0
	for pos < len(rendered) {
		// Skip whitespace between head tags.
		for pos < len(rendered) && (rendered[pos] == ' ' || rendered[pos] == '\t' || rendered[pos] == '\n' || rendered[pos] == '\r') {
			pos++
		}
		end, ok := parseOneHeadTag(rendered, pos)
		if !ok {
			break
		}
		pos = end
	}
	return rendered[pos:], rendered[:pos]
}

func extractFilteredHeadTags(rendered string, blocked map[string]bool) (body, headTags string) {
	if len(blocked) == 0 {
		return extractHeadTags(rendered)
	}
	var hb strings.Builder
	pos := 0
	for pos < len(rendered) {
		start := pos
		for pos < len(rendered) && (rendered[pos] == ' ' || rendered[pos] == '\t' || rendered[pos] == '\n' || rendered[pos] == '\r') {
			pos++
		}
		tagEnd, ok := parseOneHeadTag(rendered, pos)
		if !ok {
			pos = start
			break
		}
		tag := rendered[pos:tagEnd]
		if len(tag) >= 5 && strings.EqualFold(tag[1:5], "meta") {
			if equiv := metaHTTPEquiv(tag); blocked[equiv] {
				pos = tagEnd
				continue
			}
		}
		hb.WriteString(rendered[start:tagEnd])
		pos = tagEnd
	}
	return rendered[pos:], hb.String()
}

func metaHTTPEquiv(tag string) string {
	const attr = "http-equiv"
	lower := strings.ToLower(tag)
	i := 0
	for {
		idx := strings.Index(lower[i:], attr)
		if idx < 0 {
			return ""
		}
		pos := i + idx
		if pos > 0 {
			prev := lower[pos-1]
			if prev != ' ' && prev != '\t' && prev != '\n' && prev != '\r' {
				i = pos + 1
				continue
			}
		}
		j := pos + len(attr)
		for j < len(lower) && (lower[j] == ' ' || lower[j] == '\t') {
			j++
		}
		if j >= len(lower) || lower[j] != '=' {
			i = pos + 1
			continue
		}
		j++
		for j < len(lower) && (lower[j] == ' ' || lower[j] == '\t') {
			j++
		}
		if j >= len(lower) {
			return ""
		}
		if lower[j] == '"' || lower[j] == '\'' {
			quote := lower[j]
			j++
			end := strings.IndexByte(lower[j:], quote)
			if end < 0 {
				return lower[j:]
			}
			return lower[j : j+end]
		}
		end := j
		for end < len(lower) && lower[end] != ' ' && lower[end] != '\t' && lower[end] != '\n' && lower[end] != '>' {
			end++
		}
		return lower[j:end]
	}
}

func parseOneHeadTag(s string, pos int) (end int, ok bool) {
	n := len(s)
	if pos >= n || s[pos] != '<' {
		return pos, false
	}
	i := pos + 1

	j := i
	for j < n && s[j] != ' ' && s[j] != '\t' && s[j] != '\n' && s[j] != '\r' && s[j] != '>' && s[j] != '/' {
		j++
	}
	if j == i {
		return pos, false
	}
	name := strings.ToLower(s[i:j])
	if name != "title" && name != "meta" && name != "link" {
		return pos, false
	}

	i = j
	inSingle, inDouble := false, false
	for i < n {
		c := s[i]
		switch {
		case inSingle:
			if c == '\'' {
				inSingle = false
			}
		case inDouble:
			if c == '"' {
				inDouble = false
			}
		case c == '\'':
			inSingle = true
		case c == '"':
			inDouble = true
		case c == '>':
			i++
			goto tagClosed
		}
		i++
	}
tagClosed:
	if name == "title" {
		const closeTitle = "</title>"
		if idx := strings.Index(s[i:], closeTitle); idx >= 0 {
			i += idx + len(closeTitle)
		}
	}

	return i, true
}

func isExternalRedirect(target, requestHost string) bool {
	if target == "" {
		return false
	}
	if target[0] == '/' && (len(target) < 2 || target[1] != '/') {
		return false
	}
	parsed, err := url.Parse(target)
	if err != nil {
		return true // malformed → treat as external
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return true
	}
	return parsed.Host != requestHost
}

func clampStatus(status, fallback int) int {
	if status >= 100 && status <= 599 {
		return status
	}
	return fallback
}

func safeJSONForInline(b []byte) string {
	s := string(b)
	s = strings.ReplaceAll(s, "</", `<\/`)
	s = strings.ReplaceAll(s, " ", ` `)
	s = strings.ReplaceAll(s, " ", ` `)
	return s
}
