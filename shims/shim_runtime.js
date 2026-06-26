(function (g) {
    g.global = g;

    if (!g.process) g.process = {};
    if (!g.process.env) g.process.env = {};
    if (g.process.env.NODE_ENV === undefined) g.process.env.NODE_ENV = "production";

    if (g.__BASE_URL__ === undefined) g.__BASE_URL__ = "/";

    if (!g.console) g.console = { log() { }, warn() { }, error() { } };
    if (!g.performance) g.performance = {};
    if (typeof g.performance.now !== "function") {
        var __t0 = Date.now();
        g.performance.now = function () { return Date.now() - __t0; };
    }

    if (typeof g.queueMicrotask !== "function") {
        g.queueMicrotask = function (cb) { Promise.resolve().then(cb).catch(function (e) { setTimeout(function () { throw e; }, 0); }); };
    }

    if (!g.setTimeout) g.setTimeout = function () { return 0; };
    if (!g.clearTimeout) g.clearTimeout = function () { };
    if (!g.setInterval) g.setInterval = function () { return 0; };
    if (!g.clearInterval) g.clearInterval = function () { };
    if (!g.setImmediate) {
        g.setImmediate = function (fn) { return g.setTimeout(fn, 0); };
        g.clearImmediate = g.clearTimeout;
    }

    (function (g) {
        if (typeof g.Storage !== "function") {
            function Storage(initial) {
                var store = Object.create(null);
                if (initial && typeof initial === "object") {
                    for (var k in initial) store[k] = String(initial[k]);
                }
                Object.defineProperty(this, "_store", { value: store, enumerable: false });
                Object.defineProperty(this, "length", {
                    get: function () { return Object.keys(store).length; }
                });
            }
            Storage.prototype.clear = function () {
                for (var k of Object.keys(this._store)) delete this._store[k];
            };
            Storage.prototype.getItem = function (key) {
                key = String(key);
                return Object.prototype.hasOwnProperty.call(this._store, key) ? this._store[key] : null;
            };
            Storage.prototype.key = function (index) {
                var keys = Object.keys(this._store);
                return (index >= 0 && index < keys.length) ? keys[index] : null;
            };
            Storage.prototype.removeItem = function (key) {
                delete this._store[String(key)];
            };
            Storage.prototype.setItem = function (key, value) {
                this._store[String(key)] = String(value);
            };
            g.Storage = Storage;
        }
        if (!g.localStorage) g.localStorage = new g.Storage();
        if (!g.sessionStorage) g.sessionStorage = new g.Storage();
    })(g);

    if (typeof g.MessageChannel !== "function") {
        function MC() {
            var p1 = {
                onmessage: null,
                postMessage: function (data) { g.queueMicrotask(function () { if (p2.onmessage) p2.onmessage({ data: data }); }); },
                start: function () { }, close: function () { p1.onmessage = null; }
            };
            var p2 = {
                onmessage: null,
                postMessage: function (data) { g.queueMicrotask(function () { if (p1.onmessage) p1.onmessage({ data: data }); }); },
                start: function () { }, close: function () { p2.onmessage = null; }
            };
            this.port1 = p1; this.port2 = p2;
        }
        g.MessageChannel = MC;
    }

    if (typeof g.URLSearchParams !== "function") {
        function uspInit(obj) {
            var map = new Map();
            if (!obj) return map;
            if (typeof obj === "string") {
                var s = obj.charAt(0) === "?" ? obj.slice(1) : obj;
                if (s) s.split("&").forEach(function (p) {
                    if (!p) return;
                    var i = p.indexOf("=");
                    var k = i >= 0 ? decodeURIComponent(p.slice(0, i).replace(/\+/g, " ")) : decodeURIComponent(p.replace(/\+/g, " "));
                    var v = i >= 0 ? decodeURIComponent(p.slice(i + 1).replace(/\+/g, " ")) : "";
                    if (!map.has(k)) map.set(k, []);
                    map.get(k).push(v);
                });
            } else if (obj && typeof obj === "object") {
                Object.keys(obj).forEach(function (k) {
                    var v = obj[k];
                    if (!map.has(k)) map.set(k, []);
                    map.get(k).push(String(v));
                });
            }
            return map;
        }
        function URLSearchParams(init) { this._m = uspInit(init); }
        URLSearchParams.prototype.append = function (k, v) { if (!this._m.has(k)) this._m.set(k, []); this._m.get(k).push(String(v)); };
        URLSearchParams.prototype.set = function (k, v) { this._m.set(k, [String(v)]); };
        URLSearchParams.prototype.get = function (k) { var a = this._m.get(k); return a && a.length ? a[0] : null; };
        URLSearchParams.prototype.getAll = function (k) { return this._m.get(k) ? this._m.get(k).slice() : []; };
        URLSearchParams.prototype.has = function (k) { return this._m.has(k); };
        URLSearchParams.prototype.delete = function (k) { this._m.delete(k); };
        URLSearchParams.prototype.forEach = function (cb, thisArg) { for (var [k, arr] of this._m.entries()) for (var v of arr) cb.call(thisArg, v, k, this); };
        URLSearchParams.prototype.toString = function () {
            var parts = [];
            for (var [k, arr] of this._m.entries()) for (var v of arr) parts.push(encodeURIComponent(k) + "=" + encodeURIComponent(v));
            return parts.join("&");
        };
        g.URLSearchParams = URLSearchParams;
    }

    if (typeof g.URL !== "function") {
        function normalizeBase(b) {
            if (!b) return "/";
            if (b.indexOf("://") >= 0) return b;
            if (b[0] !== "/") b = "/" + b;
            return b;
        }
        function parseURL(input, base) {
            var href = String(input || "");
            if (href.indexOf("://") < 0) {
                var b = normalizeBase(base || "/");
                if (href && href[0] !== "/") {
                    if (b[b.length - 1] !== "/") b += "/";
                    href = b + href;
                } else if (href === "") {
                    href = b;
                } else if (b.indexOf("://") >= 0 && href[0] === "/") {
                    var m = b.match(/^[a-zA-Z][a-zA-Z0-9+.-]*:\/\/[^/]+/);
                    if (m) href = m[0] + href;
                }
            }
            var hash = ""; var search = ""; var pathname = href;
            var iHash = pathname.indexOf("#");
            if (iHash >= 0) { hash = pathname.slice(iHash); pathname = pathname.slice(0, iHash); }
            var iQ = pathname.indexOf("?");
            if (iQ >= 0) { search = pathname.slice(iQ); pathname = pathname.slice(0, iQ); }
            var origin = "";
            var iScheme = pathname.indexOf("://");
            if (iScheme >= 0) {
                var iAfter = pathname.indexOf("/", iScheme + 3);
                origin = iAfter >= 0 ? pathname.slice(0, iAfter) : pathname;
                pathname = iAfter >= 0 ? pathname.slice(iAfter) : "/";
            }
            if (!pathname) pathname = "/";
            return { href: origin + pathname + search + hash, origin: origin, pathname: pathname, search: search, hash: hash };
        }
        function URL(input, base) {
            var p = parseURL(input, base);
            this.href = p.href;
            this.origin = p.origin;
            this.pathname = p.pathname;
            this.search = p.search;
            this.hash = p.hash;
            Object.defineProperty(this, "searchParams", { get: function () { return new g.URLSearchParams(this.search); }.bind(this) });
        }
        URL.prototype.toString = function () { return this.href; };
        g.URL = URL;
    }

    if (typeof g.window === "undefined") g.window = g;
    if (typeof g.self === "undefined") g.self = g;

    if (typeof g.addEventListener !== 'function') g.addEventListener = function () { };
    if (typeof g.removeEventListener !== 'function') g.removeEventListener = function () { };
    if (typeof g.dispatchEvent !== 'function') g.dispatchEvent = function () { return false; };
    if (typeof g.matchMedia !== 'function') {
        g.matchMedia = function () {
            return { matches: false, addListener: function () { }, removeListener: function () { }, addEventListener: function () { }, removeEventListener: function () { }, dispatchEvent: function () { return false; } };
        };
    }
    if (typeof g.ResizeObserver !== 'function') {
        g.ResizeObserver = function (cb) { this._cb = cb; };
        g.ResizeObserver.prototype.observe = function () { };
        g.ResizeObserver.prototype.unobserve = function () { };
        g.ResizeObserver.prototype.disconnect = function () { };
    }
    if (typeof g.MutationObserver !== 'function') {
        g.MutationObserver = function (cb) { this._cb = cb; };
        g.MutationObserver.prototype.observe = function () { };
        g.MutationObserver.prototype.disconnect = function () { };
    }
    if (typeof g.IntersectionObserver !== 'function') {
        g.IntersectionObserver = function (cb) { this._cb = cb; };
        g.IntersectionObserver.prototype.observe = function () { };
        g.IntersectionObserver.prototype.unobserve = function () { };
        g.IntersectionObserver.prototype.disconnect = function () { };
    }

    if (typeof g.location === "undefined") {
        try { g.location = new g.URL(g.__BASE_URL__); }
        catch (_e) { g.location = { href: "/", pathname: "/", search: "", hash: "", origin: "" }; }
    }

    if (typeof g.Element !== "function") { function Element() { } g.Element = Element; }
    if (typeof g.Node !== "function") {
        function Node() { }
        Node.ELEMENT_NODE = 1;
        Node.TEXT_NODE = 3;
        Node.DOCUMENT_NODE = 9;
        g.Node = Node;
    }
    if (typeof g.HTMLElement !== "function") {
        function HTMLElement() { }
        HTMLElement.prototype = Object.create(g.Element && g.Element.prototype || null);
        g.HTMLElement = HTMLElement;
    }
    if (typeof g.navigator === "undefined") {
        g.navigator = { userAgent: "v8go-ssr", language: "en", languages: ["en"] };
    }
    if (typeof g.document === "undefined") {
        g.document = {};
    }

    (function (g) {
        if (!g.document || !g.Element) return;

        var doc = g.document;
        var __all = [];
        var __byId = Object.create(null);

        function ClassList(owner) {
            this._set = new Set();
            this.add = (...cls) => cls.forEach(c => this._set.add(String(c)));
            this.remove = (...cls) => cls.forEach(c => this._set.delete(String(c)));
            this.contains = c => this._set.has(String(c));
            this.toggle = (c) => { const s = String(c); const had = this._set.has(s); if (had) this._set.delete(s); else this._set.add(s); return !had; };
            Object.defineProperty(this, 'value', { get: () => Array.from(this._set).join(' ') });
        }

        function ElementStub(tagName) {
            this.tagName = String(tagName || '').toUpperCase();
            this.nodeName = this.tagName;
            this.nodeType = g.Node ? g.Node.ELEMENT_NODE : 1;
            this.attributes = {};
            this.style = {};
            this.dataset = {};
            this.childNodes = [];
            this.parentNode = null;
            this.textContent = '';
            this.innerHTML = '';
            this.classList = new ClassList(this);
            this.ownerDocument = doc;
            __all.push(this);
        }
        ElementStub.prototype = g.Element && g.Element.prototype || {};
        Object.defineProperty(ElementStub.prototype, 'id', {
            get: function () { return this.attributes.id || ''; },
            set: function (v) {
                var id = String(v || '');
                if (this.attributes.id) delete __byId[this.attributes.id];
                this.attributes.id = id;
                if (id) __byId[id] = this;
            }
        });
        ElementStub.prototype.setAttribute = function (k, v) {
            var key = String(k); var val = String(v);
            this.attributes[key] = val;
            if (key === 'id') this.id = val;
            if (key === 'class') { this.classList = new ClassList(this); val.split(/\s+/).filter(Boolean).forEach(c => this.classList.add(c)); }
        };
        ElementStub.prototype.getAttribute = function (k) { const v = this.attributes[String(k)]; return v == null ? null : String(v); };
        ElementStub.prototype.removeAttribute = function (k) { const key = String(k); if (key === 'id' && this.attributes.id) delete __byId[this.attributes.id]; delete this.attributes[key]; };
        ElementStub.prototype.appendChild = function (n) { if (n && typeof n === 'object') { this.childNodes.push(n); n.parentNode = this; } return n; };
        ElementStub.prototype.removeChild = function (n) { const i = this.childNodes.indexOf(n); if (i >= 0) { this.childNodes.splice(i, 1); n.parentNode = null; } return n; };
        ElementStub.prototype.insertBefore = function (n, ref) { const i = this.childNodes.indexOf(ref); if (i >= 0) { this.childNodes.splice(i, 0, n); n.parentNode = this; } else { this.appendChild(n); } return n; };
        ElementStub.prototype.querySelector = function () { return null; };
        ElementStub.prototype.querySelectorAll = function () { return []; };
        ElementStub.prototype.addEventListener = function () { };
        ElementStub.prototype.removeEventListener = function () { };
        ElementStub.prototype.dispatchEvent = function () { return false; };
        ElementStub.prototype.focus = function () { };
        ElementStub.prototype.cloneNode = function () { const c = new ElementStub(this.tagName); c.attributes = { ...this.attributes }; return c; };

        function matchesClass(el, cls) { return el.classList && el.classList.contains(cls); }
        function tagFilter(tag) { const T = String(tag || '').toUpperCase(); return function (el) { return el.tagName === T; }; }

        if (typeof doc.createElement !== 'function') {
            doc.createElement = function (tag) { return new ElementStub(tag); };
        }
        if (typeof doc.createElementNS !== 'function') {
            doc.createElementNS = function (_ns, tag) { return new ElementStub(tag); };
        }
        if (typeof doc.createTextNode !== 'function') {
            doc.createTextNode = function (text) { return { nodeType: g.Node ? g.Node.TEXT_NODE : 3, textContent: String(text || ''), parentNode: null }; };
        }
        if (!doc.documentElement) doc.documentElement = new ElementStub('html');
        if (!doc.head) doc.head = new ElementStub('head');
        if (!doc.body) doc.body = new ElementStub('body');
        if (doc.documentElement.childNodes.indexOf(doc.head) === -1) doc.documentElement.appendChild(doc.head);
        if (doc.documentElement.childNodes.indexOf(doc.body) === -1) doc.documentElement.appendChild(doc.body);

        if (typeof doc.getElementById !== 'function') {
            doc.getElementById = function (id) { return __byId[String(id)] || null; };
        }
        if (typeof doc.getElementsByTagName !== 'function') {
            doc.getElementsByTagName = function (tag) {
                const fn = tagFilter(tag);
                return __all.filter(fn);
            };
        }
        if (typeof doc.getElementsByClassName !== 'function') {
            doc.getElementsByClassName = function (cls) { return __all.filter(e => matchesClass(e, String(cls))); };
        }
        if (typeof doc.querySelector !== 'function') {
            doc.querySelector = function (sel) {
                if (!sel) return null;
                if (sel === 'head' || sel === 'html > head') return doc.head;
                if (sel === 'body' || sel === 'html > body') return doc.body;
                if (sel[0] === '#') return doc.getElementById(sel.slice(1));
                if (sel[0] === '.') { const c = sel.slice(1); const list = doc.getElementsByClassName(c); return list[0] || null; }
                if (/^[a-zA-Z][\w-]*$/.test(sel)) { const list = doc.getElementsByTagName(sel); return list[0] || null; }
                return null;
            };
        }
        if (typeof doc.querySelectorAll !== 'function') {
            doc.querySelectorAll = function (sel) {
                if (!sel) return [];
                if (sel === 'head' || sel === 'html > head') return [doc.head];
                if (sel === 'body' || sel === 'html > body') return [doc.body];
                if (sel[0] === '#') { const el = doc.getElementById(sel.slice(1)); return el ? [el] : []; }
                if (sel[0] === '.') { const c = sel.slice(1); return doc.getElementsByClassName(c); }
                if (/^[a-zA-Z][\w-]*$/.test(sel)) return doc.getElementsByTagName(sel);
                return [];
            };
        }

        if (typeof g.SVGElement !== 'function') {
            function SVGElement() { }
            SVGElement.prototype = ElementStub.prototype;
            g.SVGElement = SVGElement;
        }

        g.__STYLE_TARGET__ = doc.head;

        doc.__reset__ = function () {
            __all.length = 0;
            for (var k in __byId) delete __byId[k];
            doc.documentElement = new ElementStub('html');
            doc.head = new ElementStub('head');
            doc.body = new ElementStub('body');
            doc.documentElement.appendChild(doc.head);
            doc.documentElement.appendChild(doc.body);
            g.__STYLE_TARGET__ = doc.head;
        };
    })(g);

    g.__shim_reset__ = function () {
        if (g.document && typeof g.document.__reset__ === 'function') g.document.__reset__();
        if (g.localStorage) g.localStorage.clear();
        if (g.sessionStorage) g.sessionStorage.clear();
        try { g.location = new g.URL(g.__BASE_URL__); } catch (_e) {
            g.location = { href: "/", pathname: "/", search: "", hash: "", origin: "" };
        }
    };

    if (typeof g.getComputedStyle !== 'function') {
        g.getComputedStyle = function (el) {
            return el && el.style ? el.style : {};
        };
    }

    if (typeof g.TextEncoder !== 'function') {
        function TextEncoder() { this.encoding = 'utf-8'; }
        TextEncoder.prototype.encode = function (str) {
            str = String(str || '');
            var bytes = [];
            for (var i = 0; i < str.length; i++) {
                var code = str.charCodeAt(i);
                if (code < 0x80) {
                    bytes.push(code);
                } else if (code < 0x800) {
                    bytes.push(0xC0 | (code >> 6));
                    bytes.push(0x80 | (code & 0x3F));
                } else if (code >= 0xD800 && code <= 0xDBFF && i + 1 < str.length) {
                    var hi = code;
                    var lo = str.charCodeAt(++i);
                    var cp = 0x10000 + ((hi - 0xD800) << 10) + (lo - 0xDC00);
                    bytes.push(0xF0 | (cp >> 18));
                    bytes.push(0x80 | ((cp >> 12) & 0x3F));
                    bytes.push(0x80 | ((cp >> 6) & 0x3F));
                    bytes.push(0x80 | (cp & 0x3F));
                } else {
                    bytes.push(0xE0 | (code >> 12));
                    bytes.push(0x80 | ((code >> 6) & 0x3F));
                    bytes.push(0x80 | (code & 0x3F));
                }
            }
            return new Uint8Array(bytes);
        };
        g.TextEncoder = TextEncoder;
    }

    if (typeof g.TextDecoder !== 'function') {
        function TextDecoder(encoding) { this.encoding = encoding || 'utf-8'; }
        TextDecoder.prototype.decode = function (bytes) {
            if (!bytes) return '';
            var arr = (bytes instanceof Uint8Array) ? bytes : new Uint8Array(bytes);
            var str = '';
            for (var i = 0; i < arr.length;) {
                var b = arr[i];
                var cp;
                if (b < 0x80) { cp = b; i++; }
                else if ((b & 0xE0) === 0xC0) { cp = (b & 0x1F) << 6 | (arr[i + 1] & 0x3F); i += 2; }
                else if ((b & 0xF0) === 0xE0) { cp = (b & 0x0F) << 12 | (arr[i + 1] & 0x3F) << 6 | (arr[i + 2] & 0x3F); i += 3; }
                else { cp = (b & 0x07) << 18 | (arr[i + 1] & 0x3F) << 12 | (arr[i + 2] & 0x3F) << 6 | (arr[i + 3] & 0x3F); i += 4; }
                if (cp < 0x10000) {
                    str += String.fromCharCode(cp);
                } else {
                    cp -= 0x10000;
                    str += String.fromCharCode(0xD800 + (cp >> 10), 0xDC00 + (cp & 0x3FF));
                }
            }
            return str;
        };
        g.TextDecoder = TextDecoder;
    }
})(globalThis);
