package main

// Provider dashboard embedding.
//
// Providers serve their own web dashboards (gpt-load and OFM both serve a SPA
// on their API port). The dashboard's Providers page opens one in an iframe,
// proxied through switchboard at /dash/provider-dash/<addr>/... so the operator
// needs no SSH tunnel and no second origin. The proxy is authentication-free
// passthrough: the iframe logs into the provider UI with the provider's own
// credentials; switchboard dashboard cookies are stripped before forwarding and
// switchboard never injects the upstream API key (it is access-scoped, not the
// provider's management credential).
//
// Residual risk (accepted, single-operator): embedded provider code shares
// the switchboard origin, so a compromised/malicious provider script could call
// the dash API with the operator's own session. Providers are the operator's
// own gateways; fully isolating them would require a separate origin
// (dedicated subdomain), which subpath embedding cannot provide.
//
// Provider SPAs reference assets and APIs with absolute paths (/assets/...,
// /api/...), which would escape a subpath iframe. Text responses therefore
// get those string literals rewritten to the public proxy prefix. The
// canonical rewritten prefix is /llm/dash/provider-dash/<addr>: behind nginx
// /llm is stripped on the way in, and direct :8080 access accepts the /llm
// prefix too (see handleProviderDash), so rewritten paths work on both
// mounts. This is best-effort for SPAs: client-side routers that pushState
// absolute routes and websocket URLs built from the origin can still break.

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// providerDashPrefix is the path segment under /dash that carries embedded
// provider dashboards.
const providerDashPrefix = "/provider-dash/"

// resolveDashboardPort picks the port the provider dashboard lives on: the
// operator override when set, otherwise the provider's API port (both live
// providers serve their UI there).
func resolveDashboardPort(u *upstream, override int) int {
	if override > 0 {
		return override
	}
	if u.port > 0 {
		return u.port
	}
	if _, port, err := net.SplitHostPort(u.addr); err == nil {
		if p, err := strconv.Atoi(port); err == nil {
			return p
		}
	}
	return 0
}

// validateDashboardPort guards the port override at save time: the override
// must answer with an HTML dashboard on the provider's own host, and must not
// collide with switchboard's listener or another provider's API port. Without
// this, a script running in an embedded provider page (same-origin, ambient
// dash session) could repoint a provider's embed at any loopback HTTP service
// on the host and read the responses through the proxy.
func (g *gateway) validateDashboardPort(addr string, port int) error {
	if port == 0 {
		return nil
	}
	snap := g.snap.Load()
	if snap == nil {
		return fmt.Errorf("catalog unavailable")
	}
	var self *upstream
	for _, u := range snap.all {
		if u.addr == addr {
			self = u
			continue
		}
		if u.port == port {
			return fmt.Errorf("dashboard port %d is %s's API port", port, u.addr)
		}
	}
	if self == nil {
		return fmt.Errorf("unknown provider %s", addr)
	}
	if sp := selfPort(g.cfg.listen); sp != 0 && sp == port {
		return fmt.Errorf("dashboard port %d is switchboard's own listener", port)
	}
	target := dashboardTarget(self, port)
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get(target.String() + "/")
	if err != nil {
		return fmt.Errorf("dashboard port %d on %s unreachable: %v", port, addr, err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode >= 400 {
		return fmt.Errorf("dashboard port %d on %s answered HTTP %d", port, addr, resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.Contains(strings.ToLower(ct), "text/html") {
		return fmt.Errorf("dashboard port %d on %s did not answer with an HTML dashboard", port, addr)
	}
	return nil
}

// dashboardTarget builds the upstream URL for a provider dashboard request.
func dashboardTarget(u *upstream, override int) *url.URL {
	host := ""
	scheme := "http"
	if u != nil && u.url != nil {
		host = u.url.Hostname()
		scheme = u.url.Scheme
	}
	if host == "" && u != nil {
		if h, _, err := net.SplitHostPort(u.addr); err == nil {
			host = h
		} else {
			host = u.addr
		}
	}
	port := resolveDashboardPort(u, override)
	return &url.URL{Scheme: scheme, Host: net.JoinHostPort(host, strconv.Itoa(port))}
}

// handleProviderDash serves one provider's dashboard through the proxy.
// Mounted at /dash/provider-dash/ and /llm/dash/provider-dash/ (direct :8080
// access with the /llm prefix, matching the paths rewritten into bodies).
func (g *gateway) handleProviderDash(w http.ResponseWriter, r *http.Request) {
	rest := providerDashRest(r.URL.EscapedPath())
	if rest == "" && !strings.HasSuffix(r.URL.EscapedPath(), "/") {
		// Bare /provider-dash/<key> with no trailing slash: send to the slash form.
		key := strings.TrimPrefix(r.URL.EscapedPath(), "/llm"+dashPrefix+providerDashPrefix)
		key = strings.TrimPrefix(key, dashPrefix+providerDashPrefix)
		http.Redirect(w, r, "/llm"+dashPrefix+providerDashPrefix+key+"/", http.StatusFound)
		return
	}
	keyEsc, subEsc, _ := strings.Cut(rest, "/")
	key, err := url.PathUnescape(keyEsc)
	if err != nil || key == "" {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "unknown provider"})
		return
	}

	sess, dev := g.dash.authenticate(w, r)
	if sess == nil || dev == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"authenticated": false, "error": "authentication required"})
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead && !sameOriginOK(w, r, false) {
		return
	}

	snap := g.snap.Load()
	var up *upstream
	if snap != nil {
		for _, u := range snap.all {
			if u.addr == key {
				up = u
				break
			}
		}
	}
	if up == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "unknown provider"})
		return
	}

	override := 0
	if g.store != nil {
		override = g.store.providerPrefs()[key].DashboardPort
	}
	target := dashboardTarget(up, override)
	prefix := "/llm" + dashPrefix + providerDashPrefix + url.PathEscape(key)
	var transport http.RoundTripper = http.DefaultTransport
	if g.tr != nil {
		transport = g.tr
	}

	proxy := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.URL.Path = "/" + subEsc
			pr.Out.URL.RawPath = "/" + subEsc
			pr.Out.Host = target.Host
			// Provider UIs authenticate with their own credentials (OFM:
			// session cookie from POST /api/management/session; GPT-Load:
			// Authorization bearer from its stored key). Forward both, but
			// never leak switchboard's own dash cookies to the provider.
			stripDashCookies(pr.Out.Header)
			pr.Out.Header.Del("X-Dash-FP")
			pr.Out.Header.Del("Accept-Encoding")
			// Some providers (OFM) 403 any request whose Origin/Referer is not
			// their own origin. Present them as same-origin to the target.
			origin := target.Scheme + "://" + target.Host
			if pr.Out.Header.Get("Origin") != "" {
				pr.Out.Header.Set("Origin", origin)
			}
			if ref := pr.Out.Header.Get("Referer"); ref != "" {
				if u, err := url.Parse(ref); err == nil && u.Host != "" {
					u.Scheme, u.Host = target.Scheme, target.Host
					pr.Out.Header.Set("Referer", u.String())
				} else {
					pr.Out.Header.Set("Referer", origin+"/")
				}
			}
			hops, _ := strconv.Atoi(pr.In.Header.Get("X-Proxy-Hop"))
			pr.Out.Header.Set("X-Proxy-Hop", strconv.Itoa(hops+1))
		},
		ModifyResponse: func(resp *http.Response) error {
			rewriteProviderCookies(resp, prefix)
			rewriteRedirectLocation(resp, prefix)
			rewriteDashboardResponse(resp, prefix)
			return nil
		},
		Transport:     transport,
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": "provider dashboard unavailable: " + err.Error()})
		},
	}
	proxy.ServeHTTP(w, r)
}

// stripDashCookies removes switchboard's session/device cookies from a cloned
// request header, keeping every provider cookie intact.
func stripDashCookies(h http.Header) {
	c := h.Get("Cookie")
	if c == "" {
		return
	}
	var kept []string
	for _, part := range strings.Split(c, ";") {
		part = strings.TrimSpace(part)
		name, _, _ := strings.Cut(part, "=")
		switch strings.TrimSpace(name) {
		case dashSessionCookie, dashDeviceCookie:
			continue
		}
		if part != "" {
			kept = append(kept, part)
		}
	}
	if len(kept) == 0 {
		h.Del("Cookie")
		return
	}
	h.Set("Cookie", strings.Join(kept, "; "))
}

// providerDashRest returns the escaped path after /provider-dash/ for both
// the direct (/dash/...) and /llm-prefixed mount forms.
func providerDashRest(escapedPath string) string {
	for _, pre := range []string{"/llm" + dashPrefix + providerDashPrefix, dashPrefix + providerDashPrefix} {
		if rest, ok := strings.CutPrefix(escapedPath, pre); ok {
			return rest
		}
	}
	return ""
}

// rewriteProviderCookies scopes provider session cookies to the proxy
// prefix. Providers typically set Path=/api/... (OFM: /api/management),
// which the browser would never send on subpath-prefixed requests, silently
// breaking cookie logins ("Sign in to the management page first"). Prefixing
// the Path makes the cookie ride along on proxied calls; any Domain is
// dropped so the cookie binds to the proxy host.
func rewriteProviderCookies(resp *http.Response, prefix string) {
	cookies := resp.Header.Values("Set-Cookie")
	if len(cookies) == 0 {
		return
	}
	resp.Header.Del("Set-Cookie")
	for _, c := range cookies {
		parts := strings.Split(c, ";")
		for i, p := range parts {
			kv := strings.TrimSpace(p)
			lower := strings.ToLower(kv)
			switch {
			case strings.HasPrefix(lower, "domain="):
				parts[i] = ""
			case strings.HasPrefix(lower, "path="):
				path := strings.TrimSpace(kv[len("path="):])
				if path == "" {
					path = "/"
				}
				parts[i] = "Path=" + prefix + path
			}
		}
		var kept []string
		for _, p := range parts {
			if strings.TrimSpace(p) != "" {
				kept = append(kept, p)
			}
		}
		resp.Header.Add("Set-Cookie", strings.Join(kept, "; "))
	}
}

// synthesizedCSP drops frame-ancestors (embedding is the point) and adds a
// hash for the history shim to script-src, preserving every other provider
// directive verbatim.
func synthesizedCSP(existing, prefix string) string {
	// CSP hashes cover the script CONTENT only (between the tags), never the
	// <script> tags themselves — hashing the whole shim string produces a
	// hash no browser can match, and the shim is silently blocked.
	inner := strings.TrimSuffix(strings.TrimPrefix(historyShimScript(prefix), "<script>"), "</script>")
	sum := sha256.Sum256([]byte(inner))
	hash := "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
	if strings.TrimSpace(existing) == "" {
		return "default-src 'self'; script-src 'self' " + hash +
			"; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; form-action 'self'"
	}
	var out []string
	haveScript := false
	for _, p := range strings.Split(existing, ";") {
		d := strings.TrimSpace(p)
		if d == "" {
			continue
		}
		name := d
		if i := strings.IndexAny(d, " \t"); i >= 0 {
			name = d[:i]
		}
		switch strings.ToLower(name) {
		case "frame-ancestors":
			continue
		case "script-src":
			d += " " + hash
			haveScript = true
		}
		out = append(out, d)
	}
	if !haveScript {
		out = append(out, "script-src 'self' "+hash)
	}
	return strings.Join(out, "; ")
}

// rewriteRedirectLocation rebases redirect targets onto the proxy prefix.
// Providers redirect with absolute paths (rotator: GET / → 302 /dashboard);
// left alone that Location escapes to the edge origin root and 404s there.
// Absolute URLs to any host are rebased the same way (the browser cannot
// reach the provider's loopback host anyway); relative Locations pass through.
func rewriteRedirectLocation(resp *http.Response, prefix string) {
	loc := resp.Header.Get("Location")
	if loc == "" || strings.HasPrefix(loc, prefix) {
		return
	}
	if strings.HasPrefix(loc, "/") {
		resp.Header.Set("Location", prefix+loc)
		return
	}
	if u, err := url.Parse(loc); err == nil && u.Host != "" {
		// EscapedPath keeps %2F/%20 segmentation intact (u.Path decodes them).
		path := u.EscapedPath()
		if path == "" {
			path = "/"
		}
		if strings.HasPrefix(path, prefix) {
			return
		}
		out := prefix + path
		if u.RawQuery != "" {
			out += "?" + u.RawQuery
		}
		if u.Fragment != "" {
			out += "#" + u.Fragment
		}
		resp.Header.Set("Location", out)
	}
}

// rewriteDashboardResponse makes a provider response embeddable and rewrites
// absolute asset/API string literals to the proxy prefix for text bodies.
func rewriteDashboardResponse(resp *http.Response, prefix string) {
	resp.Header.Del("X-Frame-Options")
	if strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "text/html") {
		// Keep the provider's CSP (its inline-script restrictions are part of
		// its posture) minus frame-ancestors, plus a hash authorising exactly
		// the history shim injected below.
		resp.Header.Set("Content-Security-Policy", synthesizedCSP(resp.Header.Get("Content-Security-Policy"), prefix))
	} else if csp := resp.Header.Get("Content-Security-Policy"); csp != "" {
		var kept []string
		for _, dir := range strings.Split(csp, ";") {
			d := strings.TrimSpace(dir)
			if d == "" || strings.HasPrefix(strings.ToLower(d), "frame-ancestors") {
				continue
			}
			kept = append(kept, d)
		}
		if len(kept) == 0 {
			resp.Header.Del("Content-Security-Policy")
		} else {
			resp.Header.Set("Content-Security-Policy", strings.Join(kept, "; "))
		}
	}

	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	rewritable := strings.Contains(ct, "text/html") ||
		strings.Contains(ct, "javascript") || strings.Contains(ct, "ecmascript") ||
		strings.Contains(ct, "text/css") || strings.Contains(ct, "application/json")
	if !rewritable || resp.Header.Get("Content-Encoding") != "" || resp.Body == nil {
		return
	}
	const capB = 4 << 20
	orig := resp.Body
	body, err := io.ReadAll(io.LimitReader(orig, capB+1))
	if err != nil {
		orig.Close()
		resp.Body = io.NopCloser(bytes.NewReader(body))
		return
	}
	if int64(len(body)) > capB {
		// Too large to rewrite safely: hand back what we read plus the rest,
		// keeping the original body open as the closer (closing it first
		// would truncate everything past the cap).
		resp.Body = &readCloser{Reader: io.MultiReader(bytes.NewReader(body), orig), Closer: orig}
		resp.ContentLength = -1
		resp.Header.Del("Content-Length")
		return
	}
	orig.Close()
	s := rewriteDashboardBody(string(body), prefix, ct)
	nb := []byte(s)
	resp.Body = io.NopCloser(bytes.NewReader(nb))
	resp.ContentLength = int64(len(nb))
	resp.Header.Set("Content-Length", strconv.FormatInt(int64(len(nb)), 10))
	// Rewritten bodies must never be cached: upstream hashed assets are often
	// served immutable, and a cached pre-fix rewrite would pin broken paths
	// in the browser long after the proxy logic changed.
	resp.Header.Del("ETag")
	resp.Header.Del("Last-Modified")
	resp.Header.Set("Cache-Control", "no-store")
}

// historyShimScript runs before the provider SPA boots: it strips the proxy
// prefix from the URL so client routers (created with base "/") see their
// expected root path, then re-adds the prefix on pushState/replaceState so
// in-app navigation stays under the proxy. Without it, SPAs keyed to "/" see
// /llm/dash/provider-dash/<addr>/... as an unknown route and crash or blank.
func historyShimScript(prefix string) string {
	decoded := prefix
	if u, err := url.PathUnescape(prefix); err == nil {
		decoded = u
	}
	// The iframe URL may carry the key percent-encoded (%3A) while rewritten
	// URLs use the decoded form, and location.pathname preserves whichever
	// form the navigation used. Compare decoded forms throughout or the
	// initial strip silently never happens and the SPA router double-prefixes.
	// Direct :8080 access mounts at /dash/... while rewritten asset URLs use
	// the canonical /llm prefix (nginx strips it at the edge), so strip()
	// accepts both forms; pushState re-prefixing always uses the canonical.
	direct := strings.TrimPrefix(prefix, "/llm")
	directDecoded := strings.TrimPrefix(decoded, "/llm")
	// Keep the browser URL prefixed. Literal /dashboard base-path strings are
	// rewritten in JS/HTML, so SPAs see a matching prefixed pathname. Only
	// re-prefix navigations that escape (unprefixed absolute paths).
	return `<script>(function(){var P="` + prefix + `",D="` + decoded + `",P2="` + direct + `",D2="` + directDecoded + `";try{function dec(s){try{return decodeURIComponent(s)}catch(e){return s}}function strip(p){var d=dec(p);if(d.indexOf(D)===0)return d.slice(D.length);if(d.indexOf(D2)===0)return d.slice(D2.length);if(p.indexOf(P)===0)return p.slice(P.length);if(p.indexOf(P2)===0)return p.slice(P2.length);return null}var ps=history.pushState.bind(history),rs=history.replaceState.bind(history);function w(u){if(typeof u==="string"&&u.charAt(0)==="/"&&strip(u)===null)return D+u;if(u&&typeof u==="object"&&u.origin===location.origin&&strip(u.pathname)===null){u.pathname=D+u.pathname;}return u}history.pushState=function(s,t,u){return ps(s,t,w(u))};history.replaceState=function(s,t,u){return rs(s,t,w(u))};}catch(e){}})();</script>`
}

func injectHistoryShim(s, prefix string) string {
	shim := historyShimScript(prefix)
	lower := strings.ToLower(s)
	if i := strings.Index(lower, "<head"); i >= 0 {
		if j := strings.Index(s[i:], ">"); j >= 0 {
			at := i + j + 1
			return s[:at] + shim + s[at:]
		}
	}
	if i := strings.Index(lower, "<!doctype"); i >= 0 {
		if j := strings.Index(s[i:], ">"); j >= 0 {
			at := i + j + 1
			return s[:at] + shim + s[at:]
		}
	}
	return shim + s
}

func rewriteDashboardBody(s, prefix, contentType string) string {
	if strings.Contains(contentType, "text/html") {
		s = strings.ReplaceAll(s, `="/`, `="`+prefix+`/`)
		s = strings.ReplaceAll(s, `='/`, `='`+prefix+`/`)
		s = injectHistoryShim(s, prefix)
	}
	// Vite/Rolldown preload helpers build chunk URLs as `return "/" + dep`
	// from relative manifest entries like "assets/x.js". Point that helper's
	// base at the proxy prefix or every chunk escapes to the origin root.
	// The match is anchored on `return` deliberately: generic `"/"+` and
	// `="/"` patterns occur all over framework internals (vue-router path
	// joining and root-path constants) and rewriting those corrupts routing.
	for _, q := range []string{"\"", "'", "`"} {
		s = strings.ReplaceAll(s, "return"+q+"/"+q+"+", "return"+q+prefix+"/"+q+"+")
	}
	for _, tok := range []string{"/api/", "/assets/", "/plugins/", "/workbench/", "/desktop-update/", "/theme-bootstrap.js", "/favicon"} {
		s = strings.ReplaceAll(s, `"`+tok, `"`+prefix+tok)
		s = strings.ReplaceAll(s, `'`+tok, `'`+prefix+tok)
		s = strings.ReplaceAll(s, "`"+tok, "`"+prefix+tok)
	}
	// SPA base/route strings (e.g. Tuxevil's ce="/dashboard") must be prefixed
	// so the router sees the same path the browser is on. Skip already-prefixed
	// forms (prefix already starts with /llm so the quote+/dashboard shape no
	// longer appears after the first pass).
	for _, q := range []string{"\"", "'", "`"} {
		s = strings.ReplaceAll(s, q+"/dashboard"+q, q+prefix+"/dashboard"+q)
		s = strings.ReplaceAll(s, q+"/dashboard/", q+prefix+"/dashboard/")
	}
	if strings.Contains(contentType, "text/css") {
		s = strings.ReplaceAll(s, "(/assets/", "("+prefix+"/assets/")
		s = strings.ReplaceAll(s, "(/", "("+prefix+"/")
	}
	return s
}
