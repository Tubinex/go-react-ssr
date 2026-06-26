(function (g) {
    function findExport(name) {
        if (typeof g[name] === "function") return g[name];
        if (typeof g.__SSR_EXPORT__ === "string") {
            var ns = g[g.__SSR_EXPORT__];
            if (ns && typeof ns[name] === "function") return ns[name];
        }
        return null;
    }

    var renderFn = findExport("render");
    if (typeof renderFn !== "function") {
        var hint = typeof g.__SSR_EXPORT__ === "string"
            ? " or globalThis[\"" + g.__SSR_EXPORT__ + "\"].render"
            : "";
        throw new Error("go-react-ssr: SSR bundle did not expose render() on globalThis" + hint);
    }
    g.render = renderFn;

    var discoverFn = findExport("discover");
    g.discover = typeof discoverFn === "function"
        ? discoverFn
        : function () { return "[]"; };

    var bundleResetFn = findExport("reset");
    g.reset = typeof bundleResetFn === "function" ? bundleResetFn : function () {};

    g.__ssr_reset__ = function () {
        if (typeof g.__shim_reset__ === "function") g.__shim_reset__();
        g.reset();
    };
})(globalThis);
