package ssr

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestHandlerReadsEverythingFromFS(t *testing.T) {
	fsys := fstest.MapFS{
		"server/server.js":        {Data: []byte(`globalThis.render = (url) => "<p>page " + url + "</p>";`)},
		"client/index.html":       {Data: []byte(`<html><head></head><body><div id="root"><!--ssr-outlet--></div></body></html>`)},
		"client/assets/app.js":    {Data: []byte(`console.log("app")`)},
		"client/assets/sub/x.css": {Data: []byte(`p{}`)},
	}
	h, err := NewHandler(Config{
		FS:           fsys,
		BundlePath:   "server/server.js",
		TemplatePath: "client/index.html",
		StaticDir:    "client",
		Logger:       func(string, ...any) {},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	get := func(path string) (int, string) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		body, _ := io.ReadAll(rec.Result().Body)
		return rec.Code, string(body)
	}

	if code, body := get("/inquiries?page=2"); code != http.StatusOK || !strings.Contains(body, `<div id="root"><p>page /inquiries?page=2</p></div>`) {
		t.Fatalf("page: %d %s", code, body)
	}
	if code, body := get("/assets/app.js"); code != http.StatusOK || body != `console.log("app")` {
		t.Fatalf("asset: %d %s", code, body)
	}
	if code, body := get("/assets/sub/x.css"); code != http.StatusOK || body != `p{}` {
		t.Fatalf("nested asset: %d %s", code, body)
	}
	for _, path := range []string{"/assets", "/../server/server.js", "/index.html/../../server/server.js"} {
		if _, body := get(path); !strings.Contains(body, "<p>page ") {
			t.Fatalf("%s should render the page, not serve a file: %s", path, body)
		}
	}
}

func TestRendererReadsBundleFromFS(t *testing.T) {
	fsys := fstest.MapFS{
		"shim.js":   {Data: []byte(`globalThis.greeting = "hallo";`)},
		"bundle.js": {Data: []byte(`globalThis.render = () => globalThis.greeting;`)},
	}
	r, err := NewRenderer("bundle.js", RendererOptions{FS: fsys, ExtraShims: []string{"shim.js"}, Logger: func(string, ...any) {}})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	res, err := r.Render(t.Context(), "/", "{}", "{}")
	if err != nil {
		t.Fatal(err)
	}
	if res.HTML != "hallo" {
		t.Fatalf("got %q", res.HTML)
	}
}

func TestRendererReportsMissingBundleInFS(t *testing.T) {
	_, err := NewRenderer("missing.js", RendererOptions{FS: fstest.MapFS{}, Logger: func(string, ...any) {}})
	if err == nil || !strings.Contains(err.Error(), "failed to read SSR bundle") {
		t.Fatalf("got %v", err)
	}
}
