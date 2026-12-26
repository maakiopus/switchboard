package main

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// Redirect Locations are rebased onto the proxy prefix (absolute-path and
// absolute-URL forms); already-prefixed and relative Locations pass through.
func TestRewriteRedirectLocation(t *testing.T) {
	prefix := "/llm/dash/provider-dash/127.0.0.1%3A51200"
	cases := []struct{ in, want string }{
		{"/dashboard", prefix + "/dashboard"},
		{"http://127.0.0.1:51200/dashboard?x=1#y", prefix + "/dashboard?x=1#y"},
		{"http://127.0.0.1:51200/a%2Fb%20c", prefix + "/a%2Fb%20c"},
		{prefix + "/dashboard", prefix + "/dashboard"},
		{"dashboard", "dashboard"},
		{"https://example.com/elsewhere", prefix + "/elsewhere"},
	}
	for _, c := range cases {
		resp := &http.Response{Header: http.Header{"Location": []string{c.in}}}
		rewriteRedirectLocation(resp, prefix)
		if got := resp.Header.Get("Location"); got != c.want {
			t.Errorf("Location %q -> %q, want %q", c.in, got, c.want)
		}
	}
}

// stubProviderDash serves an SPA-ish provider: HTML with absolute asset
// paths, a JS bundle with absolute API literals, and frame-blocking headers.
func stubProviderDash(t *testing.T) (*httptest.Server, *upstream) {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			w.Header().Set("Last-Modified", "Wed, 01 Jan 2026 00:00:00 GMT")
			w.Header().Set("X-Frame-Options", "DENY")
			w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; script-src 'self'")
			io.WriteString(w, `<!doctype html><script type="module" src="/assets/app.js"></script><link rel="stylesheet" href="/assets/app.css"><a href="/api/help">help</a>`)
		case "/assets/app.js":
			w.Header().Set("Content-Type", "text/javascript")
			io.WriteString(w, "fetch(\"/api/management\"); fetch(`/api/other`); const s='/api/third'; import(\"/assets/chunk.js\"); function g(e){return\"/\"+e} function h(e){return`/`+e} const j=a.join(`/`)+`/`+b; const deps=[\"assets/chunk-a.js\"];")
		case "/api/management":
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Set-Cookie", "ofm_management_18900=sekrit; Path=/api/management; HttpOnly; SameSite=Strict; Domain=127.0.0.1")
			io.WriteString(w, `{"ok":true}`)
		case "/assets/big.js":
			w.Header().Set("Content-Type", "text/javascript")
			io.WriteString(w, strings.Repeat("a", (4<<20)+4096))
			io.WriteString(w, "TAILMARKER")
		case "/echo":
			w.Header().Set("Content-Type", "application/json")
			b, _ := json.Marshal(map[string]string{
				"authorization": r.Header.Get("Authorization"),
				"cookie":        r.Header.Get("Cookie"),
			})
			w.Write(b)
		default:
			http.NotFound(w, r)
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	uURL := mustURL(t, srv.URL)
	port := uURL.Port()
	up := &upstream{name: uURL.Host, addr: uURL.Host, url: uURL, port: atoi(port),
		models: []string{"m"}, entries: map[string]json.RawMessage{}}
	return srv, up
}

func atoi(s string) int {
	n := 0
	for _, c := range s {
		n = n*10 + int(c-'0')
	}
	return n
}

func TestProviderDashProxy(t *testing.T) {
	g, bot, _ := testGateway(t)
	fp := "0123456789abcdef0123456789abcdef"
	cookies := loginOnce(t, g, bot, fp)

	_, up := stubProviderDash(t)
	snap, _, _ := buildIndex([]*upstream{up}, map[string]providerPref{}, nil)
	g.snap.Store(snap)

	esc := url.PathEscape(up.addr)
	base := "/dash" + providerDashPrefix + esc

	// Unauthenticated is refused before any proxying.
	if rec := dashReq(g, http.MethodGet, base+"/", "", nil, fp); rec.Code != 401 {
		t.Fatalf("unauth: %d", rec.Code)
	}

	rec := dashReq(g, http.MethodGet, base+"/", "", cookies, fp)
	if rec.Code != 200 {
		t.Fatalf("dash root: %d %s", rec.Code, rec.Body.String())
	}
	prefix := "/llm" + dashPrefix + providerDashPrefix + esc
	if !strings.Contains(rec.Body.String(), `src="`+prefix+`/assets/app.js"`) {
		t.Fatalf("html assets not rewritten: %s", rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `href="`+prefix+`/api/help"`) {
		t.Fatalf("html api link not rewritten: %s", rec.Body.String())
	}
	if xfo := rec.Header().Get("X-Frame-Options"); xfo != "" {
		t.Fatalf("frame blocker survived: XFO=%q", xfo)
	}
	if csp := rec.Header().Get("Content-Security-Policy"); csp == "" || strings.Contains(csp, "frame-ancestors") || !strings.Contains(csp, "script-src 'self' 'sha256-") {
		t.Fatalf("provider csp not synthesized correctly: %q", csp)
	}
	// The CSP hash must match the injected shim's INNER content exactly —
	// hashing the <script> tags too produces a hash browsers never match
	// and the shim is silently blocked (gpt-load embed 404 regression).
	{
		body := rec.Body.String()
		i := strings.Index(body, `<script>(function(){var P="`)
		if i < 0 {
			t.Fatalf("no inline shim script in body: %s", body)
		}
		j := strings.Index(body[i:], "</script>")
		if j < 0 {
			t.Fatalf("unterminated shim script in body: %s", body)
		}
		inner := body[i+len("<script>") : i+j]
		sum := sha256.Sum256([]byte(inner))
		want := "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
		if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, want) {
			t.Fatalf("CSP %s does not contain inner-content shim hash %s", csp, want)
		}
		// The shim must also strip the direct-mount prefix (/dash/..., no /llm),
		// or SPAs loaded off the direct :8080 mount keep the prefix as their route.
		// Scoped to the shim content: the canonical prefix contains this string
		// as a substring, so a whole-body check would pass without P2/D2.
		if !strings.Contains(inner, `P2="`+dashPrefix+providerDashPrefix+esc+`"`) {
			t.Fatalf("shim missing direct-mount P2 variant: %s", inner)
		}
		if !strings.Contains(inner, `D2="`+dashPrefix+providerDashPrefix+up.addr+`"`) {
			t.Fatalf("shim missing direct-mount D2 variant: %s", inner)
		}
	}
	if !strings.Contains(rec.Body.String(), "history.pushState") {
		t.Fatalf("history shim not injected: %s", rec.Body.String())
	}
	if strings.Index(rec.Body.String(), "history.pushState") > strings.Index(rec.Body.String(), prefix+"/assets/app.js") {
		t.Fatalf("history shim must run before the app bundle: %s", rec.Body.String())
	}
	if cl := rec.Header().Get("Content-Length"); cl == "" || cl == "0" {
		t.Fatalf("rewritten length missing: %q", cl)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("rewritten body cacheable: %q", cc)
	}
	if lm := rec.Header().Get("Last-Modified"); lm != "" {
		t.Fatalf("rewritten body kept validator: %q", lm)
	}

	// JS bundle literals (all three quote styles) are rewritten.
	rec = dashReq(g, http.MethodGet, base+"/assets/app.js", "", cookies, fp)
	if rec.Code != 200 {
		t.Fatalf("js: %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "a.join(`/`)+`/`+b") {
		t.Fatalf("framework path joining must not be rewritten: %q", rec.Body.String())
	}
	for _, want := range []string{
		`"` + prefix + `/api/management"`,
		"`" + prefix + `/api/other` + "`",
		`'` + prefix + `/api/third'`,
		`"` + prefix + `/assets/chunk.js"`,
		`return"` + prefix + `/"+e`,
		"return`" + prefix + `/` + "`+e",
	} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Fatalf("js rewrite missing %q in %q", want, rec.Body.String())
		}
	}

	// Real iframe navigation carries the session cookie and no fingerprint
	// header: mint a session via /session, then load with only dash_s.
	rec = dashReq(g, http.MethodGet, "/dash/api/session", "", cookies, fp)
	if rec.Code != 200 {
		t.Fatalf("session: %d", rec.Code)
	}
	sessCookies := cookiesOf(rec)
	if sessCookies[dashSessionCookie] == nil {
		t.Fatal("session cookie not minted")
	}
	rec = dashReq(g, http.MethodGet, base+"/", "", []*http.Cookie{sessCookies[dashSessionCookie]}, "")
	if rec.Code != 200 {
		t.Fatalf("iframe-style load (session cookie only): %d %s", rec.Code, rec.Body.String())
	}

	// Provider credentials pass through (OFM session cookie, GPT-Load bearer)
	// while switchboard's own dash cookies are stripped.
	{
		req := httptest.NewRequest(http.MethodGet, base+"/echo", nil)
		req.Header.Set(dashFingerprintHd, fp)
		req.Header.Set("Authorization", "Bearer provider-secret")
		for _, c := range cookies {
			req.AddCookie(c)
		}
		req.AddCookie(&http.Cookie{Name: dashSessionCookie, Value: "leak-me-not"})
		req.AddCookie(&http.Cookie{Name: "ofm_session", Value: "keep-me"})
		rec2 := httptest.NewRecorder()
		g.handleDash(rec2, req)
		if rec2.Code != 200 {
			t.Fatalf("echo: %d %s", rec2.Code, rec2.Body.String())
		}
		body := rec2.Body.String()
		if !strings.Contains(body, "Bearer provider-secret") {
			t.Fatalf("provider Authorization not forwarded: %s", body)
		}
		if !strings.Contains(body, "ofm_session=keep-me") {
			t.Fatalf("provider cookie not forwarded: %s", body)
		}
		if strings.Contains(body, "leak-me-not") || strings.Contains(body, "dash_d=") {
			t.Fatalf("switchboard dash cookies leaked to provider: %s", body)
		}
	}

	// Provider session cookies are re-scoped to the proxy prefix (and any
	// Domain dropped) or the browser would never send them back on subpath
	// API calls.
	{
		rec := dashReq(g, http.MethodGet, base+"/api/management", "", cookies, fp)
		if rec.Code != 200 {
			t.Fatalf("management: %d %s", rec.Code, rec.Body.String())
		}
		sc := ""
		for _, v := range rec.Header().Values("Set-Cookie") {
			if strings.Contains(v, "ofm_management_18900=") {
				sc = v
			}
		}
		if sc == "" {
			t.Fatalf("provider cookie missing in %q", rec.Header().Values("Set-Cookie"))
		}
		if !strings.Contains(sc, "Path="+prefix+"/api/management") {
			t.Fatalf("cookie path not prefixed: %q", sc)
		}
		if strings.Contains(strings.ToLower(sc), "domain=") {
			t.Fatalf("cookie domain not dropped: %q", sc)
		}
	}

	// Assets larger than the rewrite cap pass through untruncated.
	{
		rec := dashReq(g, http.MethodGet, base+"/assets/big.js", "", cookies, fp)
		if rec.Code != 200 {
			t.Fatalf("big asset: %d", rec.Code)
		}
		if !strings.HasSuffix(rec.Body.String(), "TAILMARKER") || len(rec.Body.String()) < (4<<20) {
			t.Fatalf("big asset truncated: len=%d", len(rec.Body.String()))
		}
	}

	// Unknown provider key is a clean 404.
	rec = dashReq(g, http.MethodGet, "/dash"+providerDashPrefix+"127.0.0.1%3A9/", "", cookies, fp)
	if rec.Code != 404 {
		t.Fatalf("unknown provider: %d %s", rec.Code, rec.Body.String())
	}
}

// A revoked device's still-live session must not retain provider-dash access
// (the dash API already requires sess+dev; the embed path must match).
func TestProviderDashRevokedDeviceSession(t *testing.T) {
	g, bot, _ := testGateway(t)
	fp := "0123456789abcdef0123456789abcdef"
	cookies := loginOnce(t, g, bot, fp)

	_, up := stubProviderDash(t)
	snap, _, _ := buildIndex([]*upstream{up}, map[string]providerPref{}, nil)
	g.snap.Store(snap)
	base := "/dash" + providerDashPrefix + url.PathEscape(up.addr) + "/"

	// Mint a session cookie, then confirm it opens the embed.
	rec := dashReq(g, http.MethodGet, "/dash/api/session", "", cookies, fp)
	if rec.Code != 200 {
		t.Fatalf("session: %d", rec.Code)
	}
	sessCookie := cookiesOf(rec)[dashSessionCookie]
	if sessCookie == nil {
		t.Fatal("no session cookie minted")
	}
	if rec := dashReq(g, http.MethodGet, base, "", []*http.Cookie{sessCookie}, ""); rec.Code != 200 {
		t.Fatalf("embed before revocation: %d", rec.Code)
	}

	// Revoke the device (purges its sessions), then the same session cookie
	// must be refused.
	deviceID, _, _ := strings.Cut(cookies[0].Value, ".")
	if rec := dashReq(g, http.MethodDelete, "/dash/api/devices/"+deviceID, "", cookies, fp); rec.Code != 200 {
		t.Fatalf("delete device: %d %s", rec.Code, rec.Body.String())
	}
	if rec := dashReq(g, http.MethodGet, base, "", []*http.Cookie{sessCookie}, ""); rec.Code != 401 {
		t.Fatalf("embed after revocation: %d, want 401", rec.Code)
	}
}

func TestDashboardTargetResolution(t *testing.T) {
	u := &upstream{name: "h:1111", addr: "127.0.0.1:1111", port: 1111,
		url: &url.URL{Scheme: "http", Host: "127.0.0.1:1111"}}
	if got := dashboardTarget(u, 0); got.Port() != "1111" {
		t.Fatalf("auto port = %s, want 1111", got.Port())
	}
	if got := dashboardTarget(u, 2222); got.Port() != "2222" || got.Hostname() != "127.0.0.1" {
		t.Fatalf("override = %s, want 127.0.0.1:2222", got.String())
	}
	// No parsed port on the upstream: fall back to the addr port.
	u2 := &upstream{addr: "example.test:3333"}
	if got := dashboardTarget(u2, 0); got.Port() != "3333" {
		t.Fatalf("addr fallback = %s, want 3333", got.Port())
	}
}

// Provider display labels: stored trimmed, shown as the provider name
// everywhere, cleared by an empty label; control chars and overlong labels
// are rejected.
func TestProvidersPutLabels(t *testing.T) {
	g, bot, _ := testGateway(t)
	fp := "0123456789abcdef0123456789abcdef"
	cookies := loginOnce(t, g, bot, fp)

	u := &upstream{name: "a:1", addr: "127.0.0.1:18900", port: 18900,
		models: []string{"m"}, entries: map[string]json.RawMessage{}}
	snap, _, _ := buildIndex([]*upstream{u}, map[string]providerPref{}, nil)
	g.snap.Store(snap)

	put := func(body string) *httptest.ResponseRecorder {
		return dashReq(g, http.MethodPut, "/dash/api/providers", body, cookies, fp)
	}
	if rec := put(`{"labels":{"127.0.0.1:18900":"  My Pool  "}}`); rec.Code != 200 {
		t.Fatalf("put label: %d %s", rec.Code, rec.Body.String())
	}
	list := g.providerList()
	if len(list) != 1 || list[0].Name != "My Pool" || list[0].Label != "My Pool" {
		t.Fatalf("list after label = %+v", list)
	}
	if rec := put(`{"labels":{"127.0.0.1:18900":"` + strings.Repeat("x", 49) + `"}}`); rec.Code != 400 {
		t.Fatalf("overlong label must be rejected: %d", rec.Code)
	}
	if rec := put(`{"labels":{"127.0.0.1:18900":"bad\nlabel"}}`); rec.Code != 400 {
		t.Fatalf("control-char label must be rejected: %d", rec.Code)
	}
	if rec := put(`{"labels":{"127.0.0.1:9":"x"}}`); rec.Code != 400 {
		t.Fatalf("unknown provider label must be rejected: %d", rec.Code)
	}
	if rec := put(`{"labels":{"127.0.0.1:18900":""}}`); rec.Code != 200 {
		t.Fatalf("clear label: %d %s", rec.Code, rec.Body.String())
	}
	if list := g.providerList(); len(list) != 1 || list[0].Name != "a:1" || list[0].Label != "" {
		t.Fatalf("list after clear = %+v, want raw name", list)
	}
}

// Duplicate labels are rejected against stored state too, not just within
// one payload: a later partial PUT cannot collide with an existing label.
func TestProvidersPutLabelsDuplicateStored(t *testing.T) {
	g, bot, _ := testGateway(t)
	fp := "0123456789abcdef0123456789abcdef"
	cookies := loginOnce(t, g, bot, fp)
	mk := func(addr, name, model string) *upstream {
		return &upstream{name: name, addr: addr, port: 18900,
			models: []string{model}, entries: map[string]json.RawMessage{}}
	}
	snap, _, _ := buildIndex([]*upstream{
		mk("127.0.0.1:18900", "a:1", "m"), mk("127.0.0.1:18901", "b:2", "n"),
	}, map[string]providerPref{}, nil)
	g.snap.Store(snap)

	put := func(body string) *httptest.ResponseRecorder {
		return dashReq(g, http.MethodPut, "/dash/api/providers", body, cookies, fp)
	}
	if rec := put(`{"labels":{"127.0.0.1:18900":"Pool"}}`); rec.Code != 200 {
		t.Fatalf("first label: %d %s", rec.Code, rec.Body.String())
	}
	if rec := put(`{"labels":{"127.0.0.1:18901":"pool"}}`); rec.Code != 400 {
		t.Fatalf("case-insensitive duplicate of stored label must be rejected: %d", rec.Code)
	}
	if rec := put(`{"labels":{"127.0.0.1:18901":"a:1"}}`); rec.Code != 400 {
		t.Fatalf("label equal to another provider's raw name must be rejected: %d", rec.Code)
	}
	// Full-map payload where the other provider's label is cleared: its raw
	// name still counts as taken.
	if rec := put(`{"labels":{"127.0.0.1:18900":"b:2","127.0.0.1:18901":""}}`); rec.Code != 400 {
		t.Fatalf("label equal to cleared provider's raw name must be rejected: %d", rec.Code)
	}
}

func TestProvidersPutDashboardPorts(t *testing.T) {
	g, bot, _ := testGateway(t)
	fp := "0123456789abcdef0123456789abcdef"
	cookies := loginOnce(t, g, bot, fp)

	// HTML dashboard stub (valid override target) and a JSON-only stub
	// (must be rejected: not a dashboard).
	htmlSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		io.WriteString(w, `<!doctype html><title>dash</title>`)
	}))
	defer htmlSrv.Close()
	jsonSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"ok":true}`)
	}))
	defer jsonSrv.Close()
	htmlPort := atoi(mustURL(t, htmlSrv.URL).Port())
	jsonPort := atoi(mustURL(t, jsonSrv.URL).Port())

	u := &upstream{name: "a:1", addr: "127.0.0.1:18900", port: 18900,
		models: []string{"m"}, entries: map[string]json.RawMessage{}}
	snap, _, _ := buildIndex([]*upstream{u}, map[string]providerPref{}, nil)
	g.snap.Store(snap)

	put := func(body string) *httptest.ResponseRecorder {
		return dashReq(g, http.MethodPut, "/dash/api/providers", body, cookies, fp)
	}

	// Valid: override health as an HTML dashboard on the provider host.
	rec := put(`{"order":["127.0.0.1:18900"],"dashboard_ports":{"127.0.0.1:18900":` + itoa(htmlPort) + `}}`)
	if rec.Code != 200 {
		t.Fatalf("put valid: %d %s", rec.Code, rec.Body.String())
	}
	list := g.providerList()
	if len(list) != 1 || list[0].DashboardPort != htmlPort || list[0].DashboardPortResolved != htmlPort {
		t.Fatalf("list = %+v", list)
	}

	// Rejected: JSON-only service is not a dashboard.
	if rec := put(`{"dashboard_ports":{"127.0.0.1:18900":` + itoa(jsonPort) + `}}`); rec.Code != 400 {
		t.Fatalf("non-html port must be rejected: %d %s", rec.Code, rec.Body.String())
	}
	// Rejected: unreachable port.
	if rec := put(`{"dashboard_ports":{"127.0.0.1:18900":59999}}`); rec.Code != 400 {
		t.Fatalf("unreachable port must be rejected: %d %s", rec.Code, rec.Body.String())
	}
	// Rejected: another provider's API port.
	other := &upstream{name: "b:2", addr: "127.0.0.1:" + itoa(htmlPort), port: htmlPort,
		models: []string{"n"}, entries: map[string]json.RawMessage{}}
	snap2, _, _ := buildIndex([]*upstream{u, other}, map[string]providerPref{}, nil)
	g.snap.Store(snap2)
	if rec := put(`{"dashboard_ports":{"127.0.0.1:18900":` + itoa(htmlPort) + `}}`); rec.Code != 400 {
		t.Fatalf("other provider's API port must be rejected: %d %s", rec.Code, rec.Body.String())
	}

	if rec := put(`{"dashboard_ports":{"127.0.0.1:18900":70000}}`); rec.Code != 400 {
		t.Fatalf("range check: %d %s", rec.Code, rec.Body.String())
	}
	if rec := put(`{"dashboard_ports":{"127.0.0.1:9":18999}}`); rec.Code != 400 {
		t.Fatalf("unknown provider check: %d %s", rec.Code, rec.Body.String())
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	if neg {
		return "-" + string(b)
	}
	return string(b)
}
