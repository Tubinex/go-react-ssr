package ssr

import (
	"testing"
)

func TestIsExternalRedirect(t *testing.T) {
	const host = "example.com"

	cases := []struct {
		target string
		want   bool
	}{
		{"", false},
		{"/", false},
		{"/foo/bar", false},
		{"/foo?q=1#h", false},
		{"http://example.com/page", false},
		{"https://example.com/page", false},
		{"http://evil.com/page", true},
		{"https://evil.com/page", true},
		{"//example.com/path", true},
		{"javascript:alert(1)", true},
		{"data:text/html,<h1>x</h1>", true},
		{"ftp://example.com/file", true},
		{"://broken", true},
	}

	for _, tc := range cases {
		got := isExternalRedirect(tc.target, host)
		if got != tc.want {
			t.Errorf("isExternalRedirect(%q, %q) = %v, want %v", tc.target, host, got, tc.want)
		}
	}
}

func TestSafeJSONForInline(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{`{"key":"value"}`, `{"key":"value"}`},
		{`{"html":"</script>"}`, `{"html":"<\/script>"}`},
		{"line sep", `line sep`},
		{"para sep", `para sep`},
		{`a</b`, `a<\/b`},
	}
	for _, tc := range cases {
		got := safeJSONForInline([]byte(tc.input))
		if got != tc.want {
			t.Errorf("safeJSONForInline(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestExtractHeadTags(t *testing.T) {
	cases := []struct {
		name     string
		input    string
		wantHead string
		wantBody string
	}{
		{
			name:     "no head tags",
			input:    "<div>hello</div>",
			wantHead: "",
			wantBody: "<div>hello</div>",
		},
		{
			name:     "single meta",
			input:    `<meta charset="utf-8"><div>body</div>`,
			wantHead: `<meta charset="utf-8">`,
			wantBody: "<div>body</div>",
		},
		{
			name:     "title and meta",
			input:    "<title>Page</title><meta name=\"desc\" content=\"x\"><div>body</div>",
			wantHead: "<title>Page</title><meta name=\"desc\" content=\"x\">",
			wantBody: "<div>body</div>",
		},
		{
			name:     "link tag",
			input:    `<link rel="stylesheet" href="/app.css"><p>text</p>`,
			wantHead: `<link rel="stylesheet" href="/app.css">`,
			wantBody: "<p>text</p>",
		},
		{
			name:     "whitespace between tags",
			input:    "  <meta charset=\"utf-8\">  <link rel=\"icon\" href=\"/icon.png\">  <span>x</span>",
			wantHead: "  <meta charset=\"utf-8\">  <link rel=\"icon\" href=\"/icon.png\">  ",
			wantBody: "<span>x</span>",
		},
	}
	for _, tc := range cases {
		body, head := extractHeadTags(tc.input)
		if head != tc.wantHead {
			t.Errorf("[%s] head = %q, want %q", tc.name, head, tc.wantHead)
		}
		if body != tc.wantBody {
			t.Errorf("[%s] body = %q, want %q", tc.name, body, tc.wantBody)
		}
	}
}

func TestBuildPage(t *testing.T) {
	tmpl := `<!DOCTYPE html><html><head></head><body><div id="root"></div></body></html>`
	html := buildPage(tmpl, "<p>hello</p>", []byte(`{"x":1}`), "", nil)

	if !containsStr(html, `<div id="root"><p>hello</p></div>`) {
		t.Errorf("body not injected; got:\n%s", html)
	}
	if !containsStr(html, `<script id="__INITIAL_DATA__" type="application/json">{"x":1}</script>`) {
		t.Errorf("initial data not injected; got:\n%s", html)
	}
}

func TestBuildPageWithSSROutlet(t *testing.T) {
	tmpl := `<html><head></head><body><div id="root"><!--ssr-outlet--></div><!--initial-data-outlet--></body></html>`
	html := buildPage(tmpl, "<p>ssr</p>", []byte(`{}`), "", nil)

	if !containsStr(html, `<div id="root"><p>ssr</p></div>`) {
		t.Errorf("ssr-outlet not replaced; got:\n%s", html)
	}
	if !containsStr(html, `<script id="__INITIAL_DATA__" type="application/json">{}</script>`) {
		t.Errorf("initial-data-outlet not replaced; got:\n%s", html)
	}
}

func TestBuildPageHeadInjection(t *testing.T) {
	tmpl := `<html><head></head><body><div id="root"></div></body></html>`
	rendered := `<title>My Page</title><meta name="description" content="desc"><p>content</p>`
	html := buildPage(tmpl, rendered, []byte(`{}`), "", nil)

	if !containsStr(html, "<title>My Page</title>") {
		t.Errorf("title not injected into head; got:\n%s", html)
	}
	if !containsStr(html, `<meta name="description" content="desc">`) {
		t.Errorf("meta not injected into head; got:\n%s", html)
	}
	if !containsStr(html, "<p>content</p>") {
		t.Errorf("body content missing; got:\n%s", html)
	}
}

func TestBuildPageWithNonce(t *testing.T) {
	tmpl := `<html><head></head><body><div id="root"></div></body></html>`
	html := buildPage(tmpl, "<p>hi</p>", []byte(`{}`), "abc123", nil)

	if !containsStr(html, `nonce="abc123"`) {
		t.Errorf("nonce not present in initial data script; got:\n%s", html)
	}
}

func TestBuildPageNonceEscaped(t *testing.T) {
	tmpl := `<html><head></head><body><div id="root"></div></body></html>`
	html := buildPage(tmpl, "", []byte(`{}`), `"><script>evil()`, nil)

	if containsStr(html, `"><script>`) {
		t.Errorf("nonce not HTML-escaped; got:\n%s", html)
	}
}

func TestExtractFilteredHeadTags(t *testing.T) {
	blocked := buildBlockedHeaderSet(nil)

	cases := []struct {
		name     string
		input    string
		wantBody string
		inHead   string
		notHead  string
	}{
		{
			name:     "no filtering when no blocked",
			input:    `<meta http-equiv="Content-Security-Policy" content="x"><p>body</p>`,
			inHead:   `<meta http-equiv="Content-Security-Policy" content="x">`,
			wantBody: "<p>body</p>",
		},
		{
			name:     "CSP meta blocked",
			input:    `<meta http-equiv="Content-Security-Policy" content="script-src *"><meta charset="utf-8"><p>body</p>`,
			notHead:  "Content-Security-Policy",
			inHead:   `<meta charset="utf-8">`,
			wantBody: "<p>body</p>",
		},
		{
			name:     "X-Frame-Options meta blocked",
			input:    `<meta http-equiv="X-Frame-Options" content=""><p>body</p>`,
			notHead:  "X-Frame-Options",
			wantBody: "<p>body</p>",
		},
		{
			name:     "unblocked http-equiv passes through",
			input:    `<meta http-equiv="refresh" content="5"><p>body</p>`,
			inHead:   `<meta http-equiv="refresh" content="5">`,
			wantBody: "<p>body</p>",
		},
		{
			name:     "regular meta passes through",
			input:    `<meta name="description" content="hi"><p>body</p>`,
			inHead:   `<meta name="description" content="hi">`,
			wantBody: "<p>body</p>",
		},
	}

	for _, tc := range cases {
		b := blocked
		if tc.name == "no filtering when no blocked" {
			b = nil
		}
		body, head := extractFilteredHeadTags(tc.input, b)
		if tc.wantBody != "" && body != tc.wantBody {
			t.Errorf("[%s] body = %q, want %q", tc.name, body, tc.wantBody)
		}
		if tc.inHead != "" && !containsStr(head, tc.inHead) {
			t.Errorf("[%s] head %q does not contain %q", tc.name, head, tc.inHead)
		}
		if tc.notHead != "" && containsStr(head, tc.notHead) {
			t.Errorf("[%s] head %q should not contain %q", tc.name, head, tc.notHead)
		}
	}
}

func TestMetaHTTPEquiv(t *testing.T) {
	cases := []struct {
		tag  string
		want string
	}{
		{`<meta http-equiv="Content-Security-Policy" content="x">`, "content-security-policy"},
		{`<meta http-equiv='X-Frame-Options' content="">`, "x-frame-options"},
		{`<meta HTTP-EQUIV="refresh" content="5">`, "refresh"},
		{`<meta name="description" content="hi">`, ""},
		{`<meta charset="utf-8">`, ""},
		{`<link rel="stylesheet" href="/x.css">`, ""},
	}
	for _, tc := range cases {
		got := metaHTTPEquiv(tc.tag)
		if got != tc.want {
			t.Errorf("metaHTTPEquiv(%q) = %q, want %q", tc.tag, got, tc.want)
		}
	}
}

func TestClampStatus(t *testing.T) {
	cases := []struct {
		status   int
		fallback int
		want     int
	}{
		{200, 200, 200},
		{301, 302, 301},
		{404, 200, 404},
		{599, 200, 599},
		{100, 200, 100},
		{0, 200, 200},
		{-1, 200, 200},
		{99, 200, 200},
		{600, 200, 200},
		{999, 302, 302},
	}
	for _, tc := range cases {
		got := clampStatus(tc.status, tc.fallback)
		if got != tc.want {
			t.Errorf("clampStatus(%d, %d) = %d, want %d", tc.status, tc.fallback, got, tc.want)
		}
	}
}

func TestSanitizeLogMsg(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{"hello world", "hello world"},
		{"line\nnewline", `line\nnewline`},
		{"carriage\rreturn", `carriage\rreturn`},
		{"tab\there", `tab\there`},
		{"null\x00byte", `null\x00byte`},
		{"bell\x07char", `bell\x07char`},
		{"normal unicode: 中文", "normal unicode: 中文"},
	}
	for _, tc := range cases {
		got := sanitizeLogMsg(tc.input)
		if got != tc.want {
			t.Errorf("sanitizeLogMsg(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func containsStr(s, sub string) bool {
	for i := 0; i <= len(s)-len(sub); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
