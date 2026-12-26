package main

// Management dashboard: HTTP surface.
//
//   GET  /dash                 single page app (dashboard_ui.go)
//   POST /dash/api/login        password -> Discord 2FA prompt
//   GET  /dash/api/login        poll the pending login
//   ...                         authenticated JSON API below
//
// Everything under /dash/api/ except login requires a session or a remembered
// device cookie.

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

const dashPrefix = "/dash"

// Favicon assets (mirrored at the repo root assets/): a power strip whose
// master-switch LED is a blossom knot. favicon.svg is the small-size variant
// (bolder, near full-bleed, single oversized outlet — not the master's
// three) and serves /dash/favicon.svg unauthenticated so the login page can
// use it too; logo.svg at the repo root is the display-size master.
//
//go:embed assets/favicon.svg
var dashFaviconSVG []byte

//go:embed assets/favicon.ico
var dashFaviconICO []byte

//go:embed assets/apple-touch-icon.png
var dashAppleTouchIcon []byte

// tcpUp is a cheap liveness health for one upstream address.
func tcpUp(addr string, timeout time.Duration) bool {
	conn, err := net.DialTimeout("tcp", addr, timeout)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func errJSON(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]any{"error": msg})
}

func readJSON(r *http.Request, v any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20))
	return dec.Decode(v)
}

func (g *gateway) audit(kind, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	g.store.addEvent(kind, msg)
	if g.bot != nil {
		ts := time.Now().Format("2006-01-02 15:04:05")
		g.bot.logf("`%s` **%s** %s", ts, kind, msg)
	}
}

// sameOriginOK applies the cookie-mutation guard: Sec-Fetch-Site must be
// same-origin/none when present, a present Origin must match the host, and a
// body must be JSON. It writes the rejection itself.
func sameOriginOK(w http.ResponseWriter, r *http.Request, requireJSON bool) bool {
	if site := strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")); site != "" && site != "same-origin" && site != "none" {
		errJSON(w, http.StatusForbidden, "cross-site request rejected")
		return false
	}
	if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
		u, err := url.Parse(origin)
		if err != nil || !strings.EqualFold(u.Host, r.Host) {
			errJSON(w, http.StatusForbidden, "cross-origin request rejected")
			return false
		}
	}
	if requireJSON && r.ContentLength > 0 {
		ct := r.Header.Get("Content-Type")
		if mt, _, err := mime.ParseMediaType(ct); err != nil || mt != "application/json" {
			errJSON(w, http.StatusUnsupportedMediaType, "expected application/json")
			return false
		}
	}
	return true
}

func (g *gateway) handleDash(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, dashPrefix+providerDashPrefix) {
		g.handleProviderDash(w, r)
		return
	}
	if r.URL.Path == dashPrefix {
		http.Redirect(w, r, dashPrefix+"/", http.StatusFound)
		return
	}
	switch r.URL.Path {
	case dashPrefix + "/favicon.svg":
		serveDashAsset(w, r, "image/svg+xml", dashFaviconSVG)
		return
	case dashPrefix + "/favicon.ico":
		serveDashAsset(w, r, "image/x-icon", dashFaviconICO)
		return
	case dashPrefix + "/apple-touch-icon.png":
		serveDashAsset(w, r, "image/png", dashAppleTouchIcon)
		return
	}
	if !strings.HasPrefix(r.URL.Path, dashPrefix+"/api/") {
		if r.URL.Path != dashPrefix+"/" && r.URL.Path != dashPrefix+"/index.html" {
			http.NotFound(w, r)
			return
		}
		serveDashPage(w, r)
		return
	}
	api := strings.TrimPrefix(r.URL.Path, dashPrefix+"/api/")
	api = strings.TrimSuffix(api, "/")
	g.handleDashAPI(w, r, api)
}

func serveDashAsset(w http.ResponseWriter, r *http.Request, contentType string, body []byte) {
	// ETag revalidation: icon bytes change under stable URLs across deploys,
	// so caches must be able to notice instead of holding a stale icon 24h.
	sum := sha256.Sum256(body)
	etag := `"` + hex.EncodeToString(sum[:12]) + `"`
	w.Header().Set("ETag", etag)
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "public, max-age=86400")
	_, _ = w.Write(body)
}

func serveDashPage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy",
		"default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; form-action 'self'; frame-src 'self'; frame-ancestors 'none'; base-uri 'none'")
	w.Write([]byte(dashPageHTML))
}

func (g *gateway) handleDashAPI(w http.ResponseWriter, r *http.Request, api string) {
	d := g.dash

	// Public: password + poll. Everything else is authenticated.
	switch api {
	case "login":
		if r.Method == http.MethodPost {
			g.dashLogin(w, r)
			return
		}
		if r.Method == http.MethodGet {
			g.dashLoginPoll(w, r)
			return
		}
	case "session":
		if r.Method == http.MethodGet {
			g.dashSessionInfo(w, r)
			return
		}
	case "logout":
		if r.Method == http.MethodPost {
			if sess, _ := d.authenticate(w, r); sess != nil {
				g.audit("auth", "logout from %s", clientIP(r))
			}
			d.logout(r)
			d.clearCookies(w, r)
			writeJSON(w, 200, map[string]any{"ok": true})
			return
		}
	}

	sess, dev := d.authenticate(w, r)
	if sess == nil || dev == nil {
		writeJSON(w, 401, map[string]any{"authenticated": false, "error": "authentication required"})
		return
	}

	// Cookie-authenticated mutations are same-origin only: SameSite=Strict does
	// not stop a sibling subdomain, so check the browser's own signal and the
	// content type the page always sends.
	if r.Method != http.MethodGet && r.Method != http.MethodHead && !sameOriginOK(w, r, true) {
		return
	}

	method := r.Method
	switch {
	case api == "overview" && method == http.MethodGet:
		g.dashOverview(w, r)
	case api == "providers" && method == http.MethodGet:
		g.dashProvidersGet(w, r)
	case api == "providers" && method == http.MethodPut:
		g.dashProvidersPut(w, r)
	case api == "tokens" && method == http.MethodGet:
		g.dashTokensGet(w, r)
	case api == "tokens" && method == http.MethodPost:
		g.dashTokensCreate(w, r, dev)
	case strings.HasPrefix(api, "tokens/"):
		g.dashTokenAction(w, r, api, dev)
	case api == "models" && method == http.MethodGet:
		g.dashModelsGet(w, r)
	case api == "models" && method == http.MethodPut:
		g.dashModelsPut(w, r)
	case api == "autoroutes" && method == http.MethodGet:
		g.dashAutoRoutesGet(w, r)
	case api == "autoroutes" && method == http.MethodPut:
		g.dashAutoRoutesPut(w, r)
	case strings.HasPrefix(api, "autoroutes/") && method == http.MethodDelete:
		g.dashAutoRoutesDelete(w, r, api)
	case api == "routing/events" && method == http.MethodGet:
		g.dashRoutingEvents(w, r)
	case api == "routing" && method == http.MethodGet:
		g.dashRoutingGet(w, r)
	case api == "routing" && method == http.MethodPut:
		g.dashRoutingPut(w, r, dev)
	case (api == "health" || api == "probe") && method == http.MethodPost:
		g.dashHealth(w, r)
	case (api == "health/live" || api == "probes/live") && method == http.MethodGet:
		g.dashHealthLive(w, r)
	case api == "aliases" && method == http.MethodGet:
		g.dashAliasesGet(w, r)
	case api == "aliases" && method == http.MethodPost:
		g.dashAliasesPost(w, r)
	case api == "aliases" && method == http.MethodDelete:
		g.dashAliasesDelete(w, r)
	case api == "rankings" && method == http.MethodGet:
		g.dashRankings(w, r)
	case api == "events" && method == http.MethodGet:
		g.dashEvents(w, r)
	case api == "devices" && method == http.MethodGet:
		g.dashDevices(w, r, dev)
	case strings.HasPrefix(api, "devices/") && method == http.MethodDelete:
		g.dashDevicesDelete(w, r, api, dev)
	case api == "refresh" && method == http.MethodPost:
		g.dashRefresh(w, r)
	case api == "settings" && method == http.MethodGet:
		g.dashSettings(w, r)
	default:
		errJSON(w, http.StatusNotFound, "unknown endpoint")
	}
}

// ---------------------------------------------------------------- auth

func (g *gateway) dashLogin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Password    string `json:"password"`
		Fingerprint string `json:"fingerprint"`
		Name        string `json:"name"`
	}
	if err := readJSON(r, &body); err != nil {
		errJSON(w, http.StatusBadRequest, "invalid json")
		return
	}
	login, code, msg := g.dash.begin(r, body.Password, body.Fingerprint, body.Name)
	if login == nil {
		g.audit("auth", "login rejected from %s: %s", clientIP(r), msg)
		errJSON(w, code, msg)
		return
	}
	g.audit("auth", "login attempt from %s (%s), code %s", login.IP, login.Name, login.Code)
	writeJSON(w, 200, map[string]any{
		"ok": true, "login_id": login.ID,
		"expires_in": int(loginTTL / time.Second),
		"channel":    g.botChannelName(),
	})
}

func (g *gateway) botChannelName() string {
	if g.bot == nil {
		return ""
	}
	return "#" + g.cfg.discordTwoFAChannel
}

func (g *gateway) dashLoginPoll(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if id == "" {
		errJSON(w, http.StatusBadRequest, "missing id")
		return
	}
	login, ok := g.dash.poll(id)
	if !ok {
		errJSON(w, http.StatusNotFound, "unknown login")
		return
	}
	status := login.Status
	if status == "approved" {
		if _, _, err := g.dash.finish(w, r, id); err != nil && !errors.Is(err, errNotApproved) {
			if errors.Is(err, errFingerprint) {
				g.audit("auth", "login %s rejected: browser fingerprint changed", id)
				errJSON(w, http.StatusBadRequest, "browser fingerprint changed, sign in again")
				return
			}
			errJSON(w, http.StatusInternalServerError, err.Error())
			return
		}
		g.audit("auth", "login approved by %s from %s (%s)", login.Who, login.IP, login.Name)
	}
	writeJSON(w, 200, map[string]any{"status": status})
}

func (g *gateway) dashSessionInfo(w http.ResponseWriter, r *http.Request) {
	sess, dev := g.dash.authenticate(w, r)
	if sess == nil || dev == nil {
		writeJSON(w, 401, map[string]any{"authenticated": false})
		return
	}
	connected, user, lastErr := false, "", ""
	if g.bot != nil {
		connected, user, lastErr = g.bot.status()
	}
	writeJSON(w, 200, map[string]any{
		"authenticated": true,
		"device": map[string]any{
			"id": dev.ID, "name": dev.Name, "fingerprint": dev.Fingerprint,
			"created_at": dev.CreatedAt, "last_seen": dev.LastSeen,
		},
		"bot": map[string]any{"connected": connected, "user": user, "error": lastErr},
	})
}

// ---------------------------------------------------------------- overview

func (g *gateway) dashOverview(w http.ResponseWriter, r *http.Request) {
	snap := g.snap.Load()
	prefs := g.store.providerPrefs()
	total, today := g.store.counters()
	tokens := g.store.tokens()
	active := 0
	now := time.Now()
	for i := range tokens {
		if tokens[i].valid(now) {
			active++
		}
	}

	type upOut struct {
		Name   string `json:"name"`
		Origin string `json:"origin"`
		Addr   string `json:"addr"`
		Models int    `json:"models"`
		Hidden bool   `json:"hidden"`
		Up     bool   `json:"up"`
		Key    string `json:"key"`
	}
	// Link state is measured, not inferred from a model count: a provider can
	// keep its catalog while being unreachable right now.
	ups := make([]upOut, 0, len(snap.all))
	hiddenCount := 0
	var wg sync.WaitGroup
	var mu sync.Mutex
	for _, u := range snap.all {
		p := prefs[u.addr]
		if p.Hidden {
			hiddenCount++
		}
		wg.Add(1)
		go func(u *upstream, hidden bool, label string) {
			defer wg.Done()
			up := tcpUp(u.addr, 400*time.Millisecond)
			mu.Lock()
			ups = append(ups, upOut{Name: providerDisplayName(u.name, label), Origin: u.origin, Addr: u.addr, Models: len(u.models), Hidden: hidden, Up: up, Key: u.addr})
			mu.Unlock()
		}(u, p.Hidden, p.Label)
	}
	wg.Wait()
	sort.SliceStable(ups, func(i, j int) bool {
		return prefs[ups[i].Key].Order < prefs[ups[j].Key].Order
	})

	services := make([]map[string]any, 0, len(ups)+1)
	for _, u := range ups {
		status := "down"
		if u.Models > 0 {
			status = "up"
		}
		detail := u.Addr
		if u.Models > 0 {
			detail = fmt.Sprintf("%s · %d models", u.Addr, u.Models)
		}
		if u.Hidden {
			detail += " · hidden"
		}
		services = append(services, map[string]any{"name": u.Name, "status": status, "detail": detail})
	}

	var rankings map[string]any
	if g.aa != nil && g.aa.enabled() {
		if ds, ok := g.aa.dataset(); ok {
			age, lastErr, inflight, budget := g.aa.meta()
			matched, unmatched := aaMatch(snap.list, ds, g.effectiveAliases())
			benchAt, benchModels, benchOK := g.aa.scrapeMeta()
			rankings = map[string]any{
				"tier": ds.Tier, "index_version": ds.IndexVersion,
				"fetched_at": ds.FetchedAt, "age_seconds": int64(age.Seconds()),
				"matched": len(matched), "unmatched": len(unmatched), "catalog": len(snap.list),
				"budget_left": budget, "requests": ds.Requests,
				"last_error": lastErr, "refreshing": inflight,
			}
			if benchOK {
				rankings["benchmarks_at"] = benchAt
				rankings["benchmarks_age_seconds"] = int64(time.Since(benchAt).Seconds())
				rankings["benchmarks_models"] = benchModels
			}
		}
	}

	healthSummary := map[string]any{"ok": 0, "failed": 0, "never": 0}
	if g.store != nil {
		health := g.store.health()
		okCount, failCount := 0, 0
		for _, rec := range health {
			if rec.OK {
				okCount++
			} else {
				failCount++
			}
		}
		never := catalogSize(snap) - okCount - failCount
		if never < 0 {
			never = 0
		}
		healthSummary = map[string]any{"ok": okCount, "failed": failCount, "never": never}
	}

	discord := map[string]any{"enabled": false, "connected": false, "channel": ""}
	if g.bot != nil && g.bot.enabled() {
		connected, user, lastErr := g.bot.status()
		discord = map[string]any{"enabled": true, "connected": connected, "user": user, "channel": g.botChannelName(), "error": lastErr}
	}

	writeJSON(w, 200, map[string]any{
		"generated_at": time.Now(),
		"proxy": map[string]any{
			"models": len(snap.list), "models_total": catalogSize(snap),
			"hidden_models":  g.store.hiddenModelCount(),
			"upstreams":      ups,
			"requests_total": total, "requests_24h": today,
			"hidden_providers": hiddenCount,
		},
		"services": services,
		"routing": func() map[string]any {
			attempts, successes, failures, failovers := int64(0), int64(0), int64(0), int64(0)
			cooled := 0
			if g.router != nil {
				attempts, successes, failures, failovers = g.router.totals()
				cooled = g.router.cooledCount(time.Now())
			}
			return map[string]any{
				"enabled":  g.effectiveRoutingPolicy().Enabled,
				"attempts": attempts, "successes": successes, "failures": failures,
				"failovers": failovers, "cooled_now": cooled,
			}
		}(),
		"autoroutes": func() map[string]any {
			// Counts only, straight from the store: resolving targets here
			// would rebuild every board on each overview fetch.
			prefs := map[string]autoRoute{}
			if g.store != nil {
				prefs = g.store.autoRoutes()
			}
			enabled := 0
			for _, p := range prefs {
				if p.Enabled {
					enabled++
				}
			}
			return map[string]any{"enabled": enabled, "total": len(prefs)}
		}(),
		"rankings": rankings,
		"health":   healthSummary,
		"tokens":   map[string]any{"total": len(tokens), "active": active},
		"discord":  discord,
	})
}

// ---------------------------------------------------------------- providers

// providerDisplayName resolves a provider's shown name: the operator's
// label when set, otherwise the upstream's own name. Keys stay addresses.
func providerDisplayName(name, label string) string {
	if label != "" {
		return label
	}
	return name
}

type providerOut struct {
	idx     int
	Key     string `json:"key"`
	Name    string `json:"name"`
	Label   string `json:"label,omitempty"`
	Addr    string `json:"addr"`
	Models  int    `json:"models"`
	Total   int    `json:"total"`
	Zen     bool   `json:"zen"`
	Origin  string `json:"origin"`
	NoHealth bool   `json:"no_probe"`
	Hidden  bool   `json:"hidden"`
	Order   int    `json:"order"`
	Up      bool   `json:"up"`
	// DashboardPort is the operator override (0 = auto: the API port).
	// DashboardPortResolved is the effective port the embedded dashboard uses.
	DashboardPort         int `json:"dashboard_port"`
	DashboardPortResolved int `json:"dashboard_port_resolved"`
}

func (g *gateway) providerList() []providerOut {
	snap := g.snap.Load()
	prefs := g.store.providerPrefs()
	out := make([]providerOut, 0, len(snap.all))
	for i, u := range snap.all {
		p := prefs[u.addr]
		out = append(out, providerOut{
			Key: u.addr, Name: providerDisplayName(u.name, p.Label), Label: p.Label, Addr: u.addr, Models: len(u.models),
			Total: u.total, Zen: u.zen, Origin: u.origin, NoHealth: p.NoHealth, Hidden: p.Hidden, Order: p.Order, Up: len(u.models) > 0,
			DashboardPort: p.DashboardPort, DashboardPortResolved: resolveDashboardPort(u, p.DashboardPort),
			idx: i,
		})
	}
	// Snapshot order is the default; explicit dashboard order wins, ties keep
	// the health order so the list does not jump around before it is saved.
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Order != out[j].Order {
			return out[i].Order < out[j].Order
		}
		return out[i].idx < out[j].idx
	})
	return out
}

func (g *gateway) dashProvidersGet(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{"providers": g.providerList()})
}

func (g *gateway) dashProvidersPut(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Order          []string          `json:"order"`
		Hidden         []string          `json:"hidden"`
		NoHealth        []string          `json:"no_probe"`
		DashboardPorts map[string]int    `json:"dashboard_ports"`
		Labels         map[string]string `json:"labels"`
	}
	if err := readJSON(r, &body); err != nil {
		errJSON(w, http.StatusBadRequest, "invalid json")
		return
	}
	known := map[string]bool{}
	for _, u := range g.snap.Load().all {
		known[u.addr] = true
	}
	for _, list := range [][]string{body.Order, body.Hidden, body.NoHealth} {
		for _, k := range list {
			if !known[k] {
				errJSON(w, http.StatusBadRequest, "unknown provider "+k)
				return
			}
		}
	}
	for addr, port := range body.DashboardPorts {
		if !known[addr] {
			errJSON(w, http.StatusBadRequest, "unknown provider "+addr)
			return
		}
		if port < 0 || port > 65535 {
			errJSON(w, http.StatusBadRequest, "dashboard port out of range for "+addr)
			return
		}
		if err := g.validateDashboardPort(addr, port); err != nil {
			errJSON(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	labels := make(map[string]string, len(body.Labels))
	// Duplicate detection also covers labels already stored and other
	// providers' raw names, so partial PUTs cannot create display collisions.
	seenLabels := map[string]string{}
	for addr, pref := range g.store.providerPrefs() {
		if pref.Label != "" {
			if _, inPayload := body.Labels[addr]; !inPayload {
				seenLabels[strings.ToLower(pref.Label)] = addr
			}
		}
	}
	for _, u := range g.snap.Load().all {
		if lbl, inPayload := body.Labels[u.addr]; !inPayload || strings.TrimSpace(lbl) == "" {
			seenLabels[strings.ToLower(u.name)] = u.addr
		}
	}
	for addr, label := range body.Labels {
		if !known[addr] {
			errJSON(w, http.StatusBadRequest, "unknown provider "+addr)
			return
		}
		label = strings.TrimSpace(label)
		if label != "" {
			if other, dup := seenLabels[strings.ToLower(label)]; dup && other != addr {
				errJSON(w, http.StatusBadRequest, "duplicate label "+label+" for "+addr+" and "+other)
				return
			}
			seenLabels[strings.ToLower(label)] = addr
		}
		if len([]rune(label)) > 48 {
			errJSON(w, http.StatusBadRequest, "label too long for "+addr)
			return
		}
		for _, r := range label {
			if unicode.IsControl(r) {
				errJSON(w, http.StatusBadRequest, "label has control characters for "+addr)
				return
			}
		}
		labels[addr] = label
	}
	g.store.setProviderPrefsAll(body.Order, body.Hidden, body.NoHealth)
	for addr, port := range body.DashboardPorts {
		g.store.setDashboardPort(addr, port)
	}
	if len(labels) > 0 {
		g.store.setProviderLabels(labels)
	}
	g.audit("providers", "order/hidden/health updated (%d ordered, %d hidden, %d health-off, %d labels)", len(body.Order), len(body.Hidden), len(body.NoHealth), len(labels))
	g.reindex()
	writeJSON(w, 200, map[string]any{"ok": true, "providers": g.providerList()})
}

// ---------------------------------------------------------------- tokens

func (g *gateway) tokenOut(t apiToken) map[string]any {
	// A token that was never used carries the zero time; emitting it would
	// render as "year 1" in the UI instead of "never".
	var lastUsed any
	if !t.LastUsed.IsZero() {
		lastUsed = t.LastUsed
	}
	return map[string]any{
		"id": t.ID, "name": t.Name, "prefix": t.Prefix,
		"created_at": t.CreatedAt, "expires_at": t.ExpiresAt,
		"revoked": t.Revoked, "last_used": lastUsed, "requests": t.Requests,
		"last_ip": t.LastIP, "bootstrap": t.Bootstrap,
	}
}

func (g *gateway) dashTokensGet(w http.ResponseWriter, r *http.Request) {
	tokens := g.store.tokens()
	out := make([]map[string]any, 0, len(tokens))
	for _, t := range tokens {
		out = append(out, g.tokenOut(t))
	}
	writeJSON(w, 200, map[string]any{"tokens": out})
}

func (g *gateway) dashTokensCreate(w http.ResponseWriter, r *http.Request, dev *device) {
	var body struct {
		Name          string `json:"name"`
		ExpiresInDays *int   `json:"expires_in_days"`
	}
	if err := readJSON(r, &body); err != nil {
		errJSON(w, http.StatusBadRequest, "invalid json")
		return
	}
	name := sanitizeName(body.Name)
	if name == "browser" {
		name = "token"
	}
	var expires *time.Time
	if body.ExpiresInDays != nil && *body.ExpiresInDays > 0 {
		t := time.Now().UTC().AddDate(0, 0, *body.ExpiresInDays)
		expires = &t
	}
	plain, rec := g.store.createToken(name, expires)
	g.audit("tokens", "created token %q (%s) by %s", name, rec.ID, dev.Name)
	writeJSON(w, 200, map[string]any{"token": plain, "id": rec.ID, "name": rec.Name})
}

func (g *gateway) dashTokenAction(w http.ResponseWriter, r *http.Request, api string, dev *device) {
	rest := strings.TrimPrefix(api, "tokens/")
	switch {
	case strings.HasSuffix(rest, "/revoke") && r.Method == http.MethodPost:
		id := strings.TrimSuffix(rest, "/revoke")
		if !g.store.updateToken(id, func(t *apiToken) bool { t.Revoked = true; return true }) {
			errJSON(w, http.StatusNotFound, "token not found or protected")
			return
		}
		g.audit("tokens", "revoked token %s by %s", id, dev.Name)
		writeJSON(w, 200, map[string]any{"ok": true})
	case strings.HasSuffix(rest, "/expire") && r.Method == http.MethodPost:
		id := strings.TrimSuffix(rest, "/expire")
		var body struct {
			Days int `json:"days"`
		}
		if err := readJSON(r, &body); err != nil || body.Days < 0 {
			errJSON(w, http.StatusBadRequest, "days must be zero or positive")
			return
		}
		var expires *time.Time
		if body.Days > 0 {
			t := time.Now().UTC().AddDate(0, 0, body.Days)
			expires = &t
		}
		if !g.store.updateToken(id, func(tok *apiToken) bool { tok.ExpiresAt = expires; return true }) {
			errJSON(w, http.StatusNotFound, "token not found or protected")
			return
		}
		if expires == nil {
			g.audit("tokens", "token %s expiry cleared (by %s)", id, dev.Name)
		} else {
			g.audit("tokens", "token %s expires in %d days (by %s)", id, body.Days, dev.Name)
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	case r.Method == http.MethodDelete && rest != "":
		if !g.store.deleteToken(rest) {
			errJSON(w, http.StatusNotFound, "token not found or protected")
			return
		}
		g.audit("tokens", "deleted token %s by %s", rest, dev.Name)
		writeJSON(w, 200, map[string]any{"ok": true})
	default:
		errJSON(w, http.StatusNotFound, "unknown token action")
	}
}

// ---------------------------------------------------------------- models

// catalogSize counts distinct model ids across every healthd provider, hidden
// or not, so the dashboard can say "41 of 45 served".
func catalogSize(snap *snapshot) int {
	seen := map[string]bool{}
	for _, u := range snap.all {
		for _, m := range u.models {
			seen[m] = true
		}
	}
	return len(seen)
}

type modelOut struct {
	Model    string `json:"model"`
	Provider string `json:"provider"`
	Addr     string `json:"addr"`
	Hidden   bool   `json:"hidden"`
	Auto     bool   `json:"auto_hidden,omitempty"`
	Reason   string `json:"hidden_reason,omitempty"`
	Served   bool   `json:"served"`
	// Owner is the provider that actually answers this id after merge order;
	// Shared counts how many providers carry it, so a duplicate is visible.
	Owner  string `json:"owner,omitempty"`
	Shared int    `json:"shared"`
	Slug   string `json:"slug,omitempty"`
	AAName string `json:"aa_name,omitempty"`
	Source string `json:"source"`
	// Health is the last functional check for this id, "" when never checked.
	Health *healthRecord `json:"health,omitempty"`
}

type modelGroup struct {
	Provider string     `json:"provider"`
	Origin   string     `json:"origin"`
	Addr     string     `json:"addr"`
	NoHealth  bool       `json:"no_health"`
	Hidden   bool       `json:"hidden"`
	Up       bool       `json:"up"`
	Models   []modelOut `json:"models"`
}

func (g *gateway) dashModelsGet(w http.ResponseWriter, r *http.Request) {
	snap := g.snap.Load()
	prefs := g.store.providerPrefs()
	hidden := g.store.modelPrefs()
	storeAliases := g.store.aliases()
	envAliases := map[string]string{}
	for _, spec := range g.cfg.aaAliases {
		if id, slug, ok := strings.Cut(spec, "="); ok && id != "" && slug != "" {
			envAliases[id] = slug
		}
	}

	all := make([]string, 0, len(snap.list))
	for _, u := range snap.all {
		all = append(all, u.models...)
	}
	var ds *aaDataset
	if g.aa != nil {
		if d, ok := g.aa.dataset(); ok {
			ds = d
		}
	}
	matched := map[string]*aaModel{}
	if ds != nil {
		matched, _ = aaMatch(all, ds, g.effectiveAliases())
	}

	health := map[string]healthRecord{}
	if g.store != nil {
		health = g.store.health()
	}
	shared := map[string]int{}
	for _, u := range snap.all {
		for _, id := range u.models {
			shared[id]++
		}
	}
	groups := make([]modelGroup, 0, len(snap.all))
	for _, u := range snap.all {
		providerHidden := prefs[u.addr].Hidden
		grp := modelGroup{Provider: providerDisplayName(u.name, prefs[u.addr].Label), Origin: u.origin, Addr: u.addr, NoHealth: prefs[u.addr].NoHealth, Hidden: providerHidden, Up: len(u.models) > 0}
		for _, id := range u.models {
			reason := g.store.hideReason(id)
			out := modelOut{
				Model: id, Provider: providerDisplayName(u.name, prefs[u.addr].Label), Addr: u.addr,
				Hidden: hidden[id], Shared: shared[id], Auto: reason == hideAuto,
				Reason: reason,
			}
			ownerRaw := ""
			if owner := snap.models[id]; owner != nil {
				ownerRaw = owner.name
				out.Owner = providerDisplayName(owner.name, prefs[owner.addr].Label)
			}
			out.Served = !providerHidden && !out.Hidden && ownerRaw == u.name
			if m := matched[id]; m != nil {
				out.Slug, out.AAName, out.Source = m.Slug, m.Name, "auto"
			}
			if _, ok := envAliases[id]; ok {
				out.Source = "env"
			}
			if slug, ok := storeAliases[id]; ok {
				out.Source, out.Slug = "override", slug
			}
			if rec, ok := health[id]; ok && (rec.Addr == "" || rec.Addr == u.addr) {
				out.Health = &rec
			}
			grp.Models = append(grp.Models, out)
		}
		sort.SliceStable(grp.Models, func(i, j int) bool { return grp.Models[i].Model < grp.Models[j].Model })
		groups = append(groups, grp)
	}
	sort.SliceStable(groups, func(i, j int) bool {
		return prefs[groups[i].Addr].Order < prefs[groups[j].Addr].Order
	})
	failed := make([]string, 0, 4)
	for id, rec := range health {
		if !rec.OK && !hidden[id] {
			failed = append(failed, id)
		}
	}
	sort.Strings(failed)

	probing := map[string]any{"running": false, "done": 0, "total": 0}
	if g.checker != nil {
		running, done, total, began, last := g.checker.busy()
		probing = map[string]any{"running": running, "done": done, "total": total}
		if running {
			probing["started_at"] = began
		} else if !last.IsZero() {
			probing["finished_at"] = last
		}
	}
	writeJSON(w, 200, map[string]any{
		"groups": groups, "total": catalogSize(snap), "hidden": g.store.hiddenModelCount(),
		"source":        map[string]any{"env": envAliases, "store": storeAliases},
		"probing":       probing,
		"failed_models": failed,
	})
}

func (g *gateway) dashModelsPut(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Models []string `json:"models"`
		Hidden bool     `json:"hidden"`
		// Auto marks the hide as reversible by the health flow (bulk hide of
		// failing models); manual hides omit it.
		Auto bool `json:"auto"`
	}
	if err := readJSON(r, &body); err != nil {
		errJSON(w, http.StatusBadRequest, "invalid json")
		return
	}
	if len(body.Models) == 0 {
		errJSON(w, http.StatusBadRequest, "models are required")
		return
	}
	if len(body.Models) > 500 {
		errJSON(w, http.StatusBadRequest, "too many models in one request")
		return
	}
	known := map[string]bool{}
	for _, u := range g.snap.Load().all {
		for _, m := range u.models {
			known[m] = true
		}
	}
	for _, id := range body.Models {
		if !known[id] {
			errJSON(w, http.StatusBadRequest, "unknown model "+id)
			return
		}
	}
	g.store.setModelHiddenAuto(body.Models, body.Hidden, body.Auto && body.Hidden)
	verb := "hid"
	if !body.Hidden {
		verb = "unhid"
	}
	if body.Hidden && body.Auto {
		verb = "hid (auto)"
	}
	list := strings.Join(body.Models, ", ")
	if len(list) > 180 {
		list = list[:177] + "..."
	}
	g.audit("models", "%s %d model(s): %s", verb, len(body.Models), list)
	g.reindex()
	writeJSON(w, 200, map[string]any{"ok": true, "hidden": g.store.hiddenModelCount()})
}

// ---------------------------------------------------------------- auto routes

func (g *gateway) dashAutoRoutesGet(w http.ResponseWriter, r *http.Request) {
	cats := g.routeCategories()
	available := make([]map[string]any, 0, len(cats))
	for _, c := range cats {
		group := "benchmark"
		switch routeCategoryOrder(c.Key) {
		case 0:
			group = "computed"
		case 1:
			group = "index"
		case 3:
			group = "operational"
		}
		available = append(available, map[string]any{
			"category": c.Key, "label": c.Label, "unit": c.Unit, "metric": c.Metric, "group": group,
		})
	}
	writeJSON(w, 200, map[string]any{"routes": g.autoRouteRows(), "available": available})
}

// dashAutoRoutesPut updates one category and answers with that row, so the page
// can patch a single line instead of re-rendering the board table.
func (g *gateway) dashAutoRoutesPut(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Category string   `json:"category"`
		Enabled  bool     `json:"enabled"`
		MinScore *float64 `json:"min_score"`
	}
	if err := readJSON(r, &body); err != nil {
		errJSON(w, http.StatusBadRequest, "invalid json")
		return
	}
	body.Category = strings.TrimSpace(body.Category)
	cat, ok := g.routeCategory(body.Category)
	if !ok {
		errJSON(w, http.StatusBadRequest, "unknown category "+body.Category)
		return
	}
	minScore := 0.0
	if body.MinScore != nil {
		minScore = *body.MinScore
		if minScore < 0 || minScore > minScoreLimit(cat) {
			errJSON(w, http.StatusBadRequest, fmt.Sprintf("min_score must be between 0 and %g for %s", minScoreLimit(cat), cat.Key))
			return
		}
	}
	if g.store == nil {
		errJSON(w, http.StatusServiceUnavailable, "state unavailable")
		return
	}
	g.store.setAutoRoute(body.Category, body.Enabled, minScore)
	if body.Enabled {
		g.audit("routes", "auto route %s on, min score %g", cat.Key, minScore)
	} else {
		g.audit("routes", "auto route %s off", cat.Key)
	}
	row := g.autoRouteRow(cat.Key)
	writeJSON(w, 200, map[string]any{"ok": true, "route": row})
}

// dashAutoRoutesDelete forgets a configured route (used for paused ones).
func (g *gateway) dashAutoRoutesDelete(w http.ResponseWriter, r *http.Request, api string) {
	key := strings.TrimPrefix(api, "autoroutes/")
	cat, ok := g.routeCategory(key)
	if !ok {
		errJSON(w, http.StatusBadRequest, "unknown category "+key)
		return
	}
	if g.store == nil {
		errJSON(w, http.StatusServiceUnavailable, "state unavailable")
		return
	}
	g.store.removeAutoRoute(key)
	g.audit("routes", "auto route %s removed", cat.Key)
	writeJSON(w, 200, map[string]any{"ok": true, "category": cat.Key})
}

// autoRouteRow renders one category after a change.
func (g *gateway) autoRouteRow(key string) autoRouteRow {
	for _, row := range g.autoRouteRows() {
		if row.Category == key {
			return row
		}
	}
	return autoRouteRow{Category: key}
}

// ---------------------------------------------------------------- health

// dashHealth starts a functional check sweep. An empty model list means every
// served model; a provider address checks that provider's models now, even
// when its scheduled checks are off (the manual override). Checks run in the
// background so the request returns at once.
func (g *gateway) dashHealth(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Models   []string `json:"models"`
		Provider string   `json:"provider"`
	}
	if r.ContentLength > 0 {
		if err := readJSON(r, &body); err != nil {
			errJSON(w, http.StatusBadRequest, "invalid json")
			return
		}
	}
	known := map[string]bool{}
	for _, u := range g.snap.Load().all {
		for _, m := range u.models {
			known[m] = true
		}
	}
	ids := body.Models
	provider := strings.TrimSpace(body.Provider)
	if provider != "" {
		ids = g.providerHealthIDs(provider)
		if len(ids) == 0 {
			errJSON(w, http.StatusBadRequest, "provider "+provider+" has no models to check")
			return
		}
	}
	if len(ids) == 0 {
		ids = g.healthAllIDs()
	}
	if len(ids) > 200 {
		errJSON(w, http.StatusBadRequest, "at most 200 models per health request")
		return
	}
	for _, id := range ids {
		if !known[id] {
			errJSON(w, http.StatusBadRequest, "unknown model "+id)
			return
		}
	}
	if len(ids) == 0 {
		errJSON(w, http.StatusBadRequest, "no models to check")
		return
	}
	if g.checker == nil {
		errJSON(w, http.StatusServiceUnavailable, "health runner unavailable")
		return
	}
	started := false
	if provider != "" {
		started = g.checker.startProviderHealth(provider, ids)
	} else {
		started = g.checker.start(ids)
	}
	if !started {
		errJSON(w, http.StatusConflict, "a health sweep is already running")
		return
	}
	scope := fmt.Sprintf("%d model(s)", len(ids))
	if provider != "" {
		scope = fmt.Sprintf("provider %s (%d model(s), manual override)", provider, len(ids))
	} else if len(body.Models) == 0 {
		scope = "all served models"
	}
	g.audit("health", "started functional check for %s", scope)
	writeJSON(w, 202, map[string]any{"started": true, "models": len(ids)})
}

// ---------------------------------------------------------------- aliases

func (g *gateway) effectiveAliases() map[string]string {
	out := map[string]string{}
	for _, spec := range g.cfg.aaAliases {
		if id, slug, ok := strings.Cut(spec, "="); ok && id != "" && slug != "" {
			out[id] = slug
		}
	}
	for id, slug := range g.store.aliases() {
		out[id] = slug
	}
	return out
}

func (g *gateway) dashAliasesGet(w http.ResponseWriter, r *http.Request) {
	storeAliases := g.store.aliases()
	matched := []map[string]any{}
	unmatched := []string{}
	candidates := []map[string]any{}
	var ds *aaDataset
	if g.aa != nil {
		if d, ok := g.aa.dataset(); ok {
			ds = d
		}
	}
	if ds != nil {
		res, miss := aaMatch(g.snap.Load().list, ds, g.effectiveAliases())
		ids := make([]string, 0, len(res))
		for id := range res {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			matched = append(matched, map[string]any{"model": id, "slug": res[id].Slug, "name": res[id].Name})
		}
		sort.Strings(miss)
		unmatched = append(unmatched, miss...)
		for _, m := range ds.Models {
			if len(candidates) >= 300 {
				break
			}
			candidates = append(candidates, map[string]any{"slug": m.Slug, "name": m.Name})
		}
	}
	envAliases := map[string]string{}
	for _, spec := range g.cfg.aaAliases {
		if id, slug, ok := strings.Cut(spec, "="); ok {
			envAliases[id] = slug
		}
	}
	overrides := make([]map[string]any, 0, len(storeAliases))
	for id, slug := range storeAliases {
		row := map[string]any{"model": id, "slug": slug}
		if m := matchedByModel(matched, id); m != nil {
			row["name"] = m
		}
		overrides = append(overrides, row)
	}
	sort.SliceStable(overrides, func(i, j int) bool {
		return overrides[i]["model"].(string) < overrides[j]["model"].(string)
	})
	writeJSON(w, 200, map[string]any{
		"aliases": storeAliases, "matched": matched, "unmatched": unmatched,
		"candidates": candidates, "overrides": overrides,
		"source": map[string]any{"env": envAliases, "store": storeAliases},
	})
}

// matchedByModel returns the AA display name behind a matched id, if any.
func matchedByModel(matched []map[string]any, id string) any {
	for _, row := range matched {
		if row["model"] == id {
			return row["name"]
		}
	}
	return nil
}

func (g *gateway) dashAliasesPost(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Model string `json:"model"`
		Slug  string `json:"slug"`
	}
	if err := readJSON(r, &body); err != nil {
		errJSON(w, http.StatusBadRequest, "invalid json")
		return
	}
	body.Model = strings.TrimSpace(body.Model)
	body.Slug = strings.TrimSpace(body.Slug)
	if body.Model == "" || body.Slug == "" {
		errJSON(w, http.StatusBadRequest, "model and slug are required")
		return
	}
	g.store.setAlias(body.Model, body.Slug)
	g.applyAliases()
	g.audit("aliases", "mapped %s -> %s", body.Model, body.Slug)
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (g *gateway) dashAliasesDelete(w http.ResponseWriter, r *http.Request) {
	model := r.URL.Query().Get("model")
	if model == "" {
		errJSON(w, http.StatusBadRequest, "missing model")
		return
	}
	g.store.deleteAlias(model)
	g.applyAliases()
	g.audit("aliases", "removed mapping for %s", model)
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (g *gateway) applyAliases() {
	if g.aa != nil {
		g.aa.setAliases(g.effectiveAliases())
	}
}

// ---------------------------------------------------------------- rankings

func (g *gateway) dashRankings(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	category := q.Get("category")
	limit := 10
	if v := q.Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = n
			if limit > 50 {
				limit = 50
			}
		}
	}
	includeAuto := q.Get("include_auto") == "1" || q.Get("include_auto") == "true"
	var minScore float64
	if v := q.Get("min_score"); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil && f > 0 {
			minScore = f
		}
	}
	payload, code, msg := g.buildRankings(category, limit, false, includeAuto, minScore)
	if code != 0 {
		errJSON(w, code, msg)
		return
	}
	writeJSON(w, 200, payload)
}

// ---------------------------------------------------------------- events/devices

func (g *gateway) dashEvents(w http.ResponseWriter, r *http.Request) {
	limit := 50
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = n
		}
	}
	ev := g.store.events(limit)
	out := make([]map[string]any, 0, len(ev))
	for _, e := range ev {
		out = append(out, map[string]any{"ts": e.TS, "kind": e.Kind, "message": e.Message})
	}
	writeJSON(w, 200, map[string]any{"events": out})
}

func (g *gateway) dashDevices(w http.ResponseWriter, r *http.Request, cur *device) {
	ds := g.store.devices()
	out := make([]map[string]any, 0, len(ds))
	for _, d := range ds {
		out = append(out, map[string]any{
			"id": d.ID, "name": d.Name, "fingerprint": d.Fingerprint,
			"created_at": d.CreatedAt, "last_seen": d.LastSeen,
			"last_ip": d.LastIP, "current": d.ID == cur.ID,
		})
	}
	writeJSON(w, 200, map[string]any{"devices": out})
}

func (g *gateway) dashDevicesDelete(w http.ResponseWriter, r *http.Request, api string, cur *device) {
	id := strings.TrimPrefix(api, "devices/")
	if id == "" {
		errJSON(w, http.StatusBadRequest, "missing id")
		return
	}
	if !g.store.deleteDevice(id) {
		errJSON(w, http.StatusNotFound, "device not found")
		return
	}
	g.dash.purgeDeviceSessions(id)
	g.audit("auth", "revoked device %s by %s", id, cur.Name)
	writeJSON(w, 200, map[string]any{"ok": true})
}

// ---------------------------------------------------------------- refresh/settings

func (g *gateway) dashRefresh(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Target string `json:"target"`
	}
	readJSON(r, &body)
	switch body.Target {
	case "aa", "rankings":
		if g.aa == nil || !g.aa.enabled() {
			errJSON(w, http.StatusServiceUnavailable, "rankings disabled")
			return
		}
		if err := g.aa.refresh(true); err != nil {
			errJSON(w, http.StatusBadGateway, err.Error())
			return
		}
		g.audit("rankings", "Artificial Analysis dataset refreshed")
		writeJSON(w, 200, map[string]any{"ok": true})
	case "catalog", "":
		start := time.Now()
		snap := g.refresh()
		g.audit("catalog", "catalog refreshed: %d models in %dms", len(snap.list), time.Since(start).Milliseconds())
		writeJSON(w, 200, map[string]any{"ok": true, "models": len(snap.list)})
	default:
		errJSON(w, http.StatusBadRequest, "unknown target")
	}
}

func (g *gateway) dashSettings(w http.ResponseWriter, r *http.Request) {
	aa := map[string]any{"enabled": false}
	if g.aa != nil {
		aa = map[string]any{
			"enabled": g.aa.enabled(), "key_set": g.aa.enabled(),
			"ttl": g.aa.ttl.String(), "budget": g.aa.budget,
			"endpoint": "/api/v2/language/models/free",
		}
	}
	bot := map[string]any{"enabled": false}
	if g.bot != nil && g.bot.enabled() {
		connected, user, lastErr := g.bot.status()
		appID := g.bot.applicationID()
		bot = map[string]any{
			"enabled": true, "connected": connected, "user": user, "error": lastErr,
			"app_id": appID, "log_channel": g.cfg.discordLogChannel,
			"twofa_channel": g.cfg.discordTwoFAChannel,
		}
	}
	writeJSON(w, 200, map[string]any{
		"routing":         g.policyOut(),
		"password_source": map[bool]string{true: "DASH_PASSWORD env", false: "unset (dashboard disabled)"}[g.dash.enabled()],
		"bot":             bot,
		"aa":              aa,
		"paths": map[string]string{
			"state": g.cfg.stateFile, "aa_cache": g.cfg.aaCache,
			"token_file": g.cfg.tokenFile, "log_dir": g.cfg.logDir,
		},
		"version": buildVersion,
		"auth":    map[string]any{"sessions": g.dash.sessionCount(), "devices": len(g.store.devices())},
	})
}

const buildVersion = "1.2.0"

func (a *dashAuth) sessionCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.sessions)
}
