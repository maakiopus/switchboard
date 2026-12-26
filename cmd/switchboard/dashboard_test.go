package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type stubBot struct {
	prompts int
	lastID  string
}

func (s *stubBot) enabled() bool { return true }
func (s *stubBot) sendLoginPrompt(loginID, code, browser, ip, ua string) (string, error) {
	s.prompts++
	s.lastID = loginID
	return "msg-" + loginID, nil
}
func (s *stubBot) logf(string, ...any) {}

func testGateway(t *testing.T) (*gateway, *stubBot, string) {
	t.Helper()
	dir := t.TempDir()
	path := dir + "/state.json"
	st := openStore(path)
	boot := st.ensureBootstrap("bootstrap-token-value")

	bot := &stubBot{}
	g := &gateway{
		cfg:    config{dashPassword: "hunter2", stateFile: path, aaAliases: multiFlag{"env-alias=env-slug"}, failover: true, firstTokenTimeout: 60 * time.Second, peekLimit: 2 << 20},
		token:  "bootstrap-token-value",
		store:  st,
		router: newRouteHealthMap(),
	}
	g.dash = newDashAuth("hunter2", st, bot)
	g.checker = newHealthChecker(g)
	g.feed = newHealthFeed()
	g.snap.Store(&snapshot{models: map[string]*upstream{}, entries: map[string]json.RawMessage{}})
	if boot == nil || !boot.Bootstrap {
		t.Fatal("bootstrap token not mirrored into store")
	}
	return g, bot, dir
}

func dashReq(g *gateway, method, target, body string, cookies []*http.Cookie, fp string) *httptest.ResponseRecorder {
	var rdr *strings.Reader
	if body == "" {
		rdr = strings.NewReader("")
	} else {
		rdr = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, rdr)
	if body != "" {
		// The page always sends JSON; the same-origin guard enforces it.
		req.Header.Set("Content-Type", "application/json")
	}
	if fp != "" {
		req.Header.Set(dashFingerprintHd, fp)
	}
	req.Header.Set("X-Real-IP", "192.0.2.9")
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	g.handleDash(rec, req)
	return rec
}

func cookiesOf(rec *httptest.ResponseRecorder) map[string]*http.Cookie {
	out := map[string]*http.Cookie{}
	for _, c := range rec.Result().Cookies() {
		out[c.Name] = c
	}
	return out
}

// loginOnce runs the full password -> Discord approve -> device flow.
func loginOnce(t *testing.T, g *gateway, bot *stubBot, fp string) []*http.Cookie {
	t.Helper()
	rec := dashReq(g, http.MethodPost, "/dash/api/login",
		`{"password":"hunter2","fingerprint":"`+fp+`","name":"Chrome on Linux"}`, nil, fp)
	if rec.Code != 200 {
		t.Fatalf("login: code %d body %s", rec.Code, rec.Body.String())
	}
	var lr struct {
		LoginID string `json:"login_id"`
	}
	json.Unmarshal(rec.Body.Bytes(), &lr)
	if lr.LoginID == "" || bot.prompts != 1 {
		t.Fatalf("login: no pending login (%+v, prompts=%d)", lr, bot.prompts)
	}
	g.dash.decision(lr.LoginID, true, "tester")
	rec = dashReq(g, http.MethodGet, "/dash/api/login?id="+lr.LoginID, "", nil, fp)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "approved") {
		t.Fatalf("poll: code %d body %s", rec.Code, rec.Body.String())
	}
	cs := cookiesOf(rec)
	if cs[dashSessionCookie] == nil || cs[dashDeviceCookie] == nil {
		t.Fatalf("poll did not set cookies: %v", rec.Result().Cookies())
	}
	return []*http.Cookie{cs[dashDeviceCookie]}
}

func TestDashLoginDeviceFlow(t *testing.T) {
	g, bot, _ := testGateway(t)
	fp := "0123456789abcdef0123456789abcdef"

	// Wrong password.
	rec := dashReq(g, http.MethodPost, "/dash/api/login", `{"password":"nope","fingerprint":"`+fp+`"}`, nil, fp)
	if rec.Code != 401 {
		t.Fatalf("wrong password: got %d", rec.Code)
	}

	device := loginOnce(t, g, bot, fp)

	// A remembered browser is authenticated without the 2FA round trip.
	rec = dashReq(g, http.MethodGet, "/dash/api/session", "", device, fp)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"authenticated":true`) {
		t.Fatalf("device session: code %d body %s", rec.Code, rec.Body.String())
	}

	// A different fingerprint with the same device cookie is rejected.
	rec = dashReq(g, http.MethodGet, "/dash/api/session", "", device, "ffffffffffffffffffffffffffffffff")
	if rec.Code != 401 {
		t.Fatalf("fingerprint mismatch: got %d", rec.Code)
	}

	// No cookies at all.
	rec = dashReq(g, http.MethodGet, "/dash/api/session", "", nil, fp)
	if rec.Code != 401 {
		t.Fatalf("anonymous session: got %d", rec.Code)
	}
}

func TestDashLoginDenied(t *testing.T) {
	g, bot, _ := testGateway(t)
	fp := "0123456789abcdef0123456789abcdef"

	rec := dashReq(g, http.MethodPost, "/dash/api/login", `{"password":"hunter2","fingerprint":"`+fp+`"}`, nil, fp)
	var lr struct {
		LoginID string `json:"login_id"`
	}
	json.Unmarshal(rec.Body.Bytes(), &lr)
	g.dash.decision(lr.LoginID, false, "tester")
	if bot.prompts != 1 {
		t.Fatal("prompt not sent")
	}
	rec = dashReq(g, http.MethodGet, "/dash/api/login?id="+lr.LoginID, "", nil, fp)
	if !strings.Contains(rec.Body.String(), "denied") {
		t.Fatalf("expected denied, got %s", rec.Body.String())
	}
	if len(cookiesOf(rec)) != 0 {
		t.Fatal("denied login set cookies")
	}
}

func TestDashNoBotFailsClosed(t *testing.T) {
	dir := t.TempDir()
	st := openStore(dir + "/state.json")
	g := &gateway{cfg: config{dashPassword: "pw"}, store: st}
	g.dash = newDashAuth("pw", st, nil)
	g.snap.Store(&snapshot{models: map[string]*upstream{}})
	fp := "0123456789abcdef0123456789abcdef"
	rec := dashReq(g, http.MethodPost, "/dash/api/login", `{"password":"pw","fingerprint":"`+fp+`"}`, nil, fp)
	if rec.Code != 503 {
		t.Fatalf("expected fail closed without bot, got %d", rec.Code)
	}
}

func TestTokenLifecycleAndAuth(t *testing.T) {
	g, _, _ := testGateway(t)

	// Bootstrap token authenticates and is protected from deletion.
	r := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	r.Header.Set("Authorization", "Bearer bootstrap-token-value")
	id, ok := g.authenticate(r)
	if !ok || id == "" {
		t.Fatal("bootstrap token did not authenticate")
	}

	plain, rec := g.store.createToken("laptop", nil)
	r.Header.Set("Authorization", "Bearer "+plain)
	if _, ok := g.authenticate(r); !ok {
		t.Fatal("created token did not authenticate")
	}

	if g.store.deleteToken(rec.ID) != true {
		t.Fatal("delete failed")
	}
	r.Header.Set("Authorization", "Bearer "+plain)
	if _, ok := g.authenticate(r); ok {
		t.Fatal("deleted token still authenticates")
	}

	// Bootstrap cannot be deleted or revoked.
	r.Header.Set("Authorization", "Bearer bootstrap-token-value")
	bootID, _ := g.authenticate(r)
	if g.store.deleteToken(bootID) {
		t.Fatal("bootstrap token was deleted")
	}
	if g.store.updateToken(bootID, func(*apiToken) bool { return true }) {
		t.Fatal("bootstrap token was updated")
	}

	// Expiry revokes.
	plain, rec = g.store.createToken("temp", nil)
	if !g.store.updateToken(rec.ID, func(t *apiToken) bool {
		past := time.Now().Add(-time.Minute)
		t.ExpiresAt = &past
		return true
	}) {
		t.Fatal("expire failed")
	}
	r.Header.Set("Authorization", "Bearer "+plain)
	if _, ok := g.authenticate(r); ok {
		t.Fatal("expired token authenticates")
	}

	// Revocation revokes.
	plain, rec = g.store.createToken("revoked", nil)
	g.store.updateToken(rec.ID, func(t *apiToken) bool { t.Revoked = true; return true })
	r.Header.Set("Authorization", "Bearer "+plain)
	if _, ok := g.authenticate(r); ok {
		t.Fatal("revoked token authenticates")
	}

	// Unknown token.
	r.Header.Set("Authorization", "Bearer llmp_nope")
	if _, ok := g.authenticate(r); ok {
		t.Fatal("unknown token authenticates")
	}
}

func TestTokenEndpoints(t *testing.T) {
	g, bot, _ := testGateway(t)
	fp := "0123456789abcdef0123456789abcdef"
	device := loginOnce(t, g, bot, fp)

	rec := dashReq(g, http.MethodPost, "/dash/api/tokens", `{"name":"ci","expires_in_days":7}`, device, fp)
	if rec.Code != 200 {
		t.Fatalf("create token: %d %s", rec.Code, rec.Body.String())
	}
	var created struct {
		Token string `json:"token"`
		ID    string `json:"id"`
	}
	json.Unmarshal(rec.Body.Bytes(), &created)
	if !strings.HasPrefix(created.Token, "llmp_") || created.ID == "" {
		t.Fatalf("bad create response %s", rec.Body.String())
	}

	rec = dashReq(g, http.MethodGet, "/dash/api/tokens", "", device, fp)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"ci"`) {
		t.Fatalf("list tokens: %d %s", rec.Code, rec.Body.String())
	}

	rec = dashReq(g, http.MethodPost, "/dash/api/tokens/"+created.ID+"/revoke", "", device, fp)
	if rec.Code != 200 {
		t.Fatalf("revoke: %d %s", rec.Code, rec.Body.String())
	}
	r := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	r.Header.Set("Authorization", "Bearer "+created.Token)
	if _, ok := g.authenticate(r); ok {
		t.Fatal("revoked token authenticates")
	}

	rec = dashReq(g, http.MethodDelete, "/dash/api/tokens/"+created.ID, "", device, fp)
	if rec.Code != 200 {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body.String())
	}
}

func TestProviderPrefsPersist(t *testing.T) {
	g, _, dir := testGateway(t)
	rec := dashReq(g, http.MethodPut, "/dash/api/providers", `{"order":[],"hidden":[]}`, nil, "")
	// unauthenticated
	if rec.Code != 401 {
		t.Fatalf("expected 401, got %d", rec.Code)
	}
	g.store.setProviderPrefs([]string{"127.0.0.1:8788", "127.0.0.1:2455"}, []string{"127.0.0.1:2455"})
	g.store.flush()

	reopened := openStore(dir + "/state.json")
	prefs := reopened.providerPrefs()
	if prefs["127.0.0.1:8788"].Hidden {
		t.Fatal("wrong hidden state")
	}
	if !prefs["127.0.0.1:2455"].Hidden || prefs["127.0.0.1:2455"].Order != 1 {
		t.Fatalf("hidden/order not persisted: %+v", prefs)
	}
}

func TestAliasStore(t *testing.T) {
	g, _, _ := testGateway(t)
	g.store.setAlias("gpt-5.6-luna", "gpt-5-6-luna")
	eff := g.effectiveAliases()
	if eff["gpt-5.6-luna"] != "gpt-5-6-luna" {
		t.Fatalf("store alias missing: %+v", eff)
	}
	if eff["env-alias"] != "env-slug" {
		t.Fatalf("env alias missing: %+v", eff)
	}
	g.store.deleteAlias("gpt-5.6-luna")
	if _, ok := g.effectiveAliases()["gpt-5.6-luna"]; ok {
		t.Fatal("alias not deleted")
	}
}

func TestRequestCountingAndEvents(t *testing.T) {
	g, bot, _ := testGateway(t)
	fp := "0123456789abcdef0123456789abcdef"
	device := loginOnce(t, g, bot, fp)

	r := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	r.Header.Set("Authorization", "Bearer bootstrap-token-value")
	r.Header.Set("X-Real-IP", "1.2.3.4")
	id, ok := g.authenticate(r)
	if !ok {
		t.Fatal("auth failed")
	}
	g.store.noteTokenUse(id, "1.2.3.4")
	g.audit("test", "hello %d", 1)

	rec := dashReq(g, http.MethodGet, "/dash/api/overview", "", device, fp)
	if rec.Code != 200 {
		t.Fatalf("overview: %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"requests_total":1`) {
		t.Fatalf("requests not counted: %s", rec.Body.String())
	}

	rec = dashReq(g, http.MethodGet, "/dash/api/events?limit=10", "", device, fp)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "hello 1") {
		t.Fatalf("events: %d %s", rec.Code, rec.Body.String())
	}

	rec = dashReq(g, http.MethodGet, "/dash/api/devices", "", device, fp)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"current":true`) {
		t.Fatalf("devices: %d %s", rec.Code, rec.Body.String())
	}
}

// The Overview page shows auto-route coverage, so the overview payload
// carries enabled/total counts.
func TestOverviewAutoRouteCounts(t *testing.T) {
	g, bot, _ := testGateway(t)
	fp := "0123456789abcdef0123456789abcdef"
	device := loginOnce(t, g, bot, fp)

	g.store.setAutoRoute("coding", true, 10)
	g.store.setAutoRoute("vision", false, 5)

	rec := dashReq(g, http.MethodGet, "/dash/api/overview", "", device, fp)
	if rec.Code != 200 {
		t.Fatalf("overview: %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		AutoRoutes struct {
			Enabled int `json:"enabled"`
			Total   int `json:"total"`
		} `json:"autoroutes"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode overview: %v", err)
	}
	if out.AutoRoutes.Enabled != 1 || out.AutoRoutes.Total != 2 {
		t.Fatalf("autoroutes = %+v, want enabled=1 total=2", out.AutoRoutes)
	}
}

func TestGatewayInteractionApproval(t *testing.T) {
	var posted struct {
		path string
		body map[string]any
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		posted.path = r.URL.Path
		json.NewDecoder(r.Body).Decode(&posted.body)
		w.Write([]byte(`{"id":"m1"}`))
	}))
	defer srv.Close()

	bot := newDiscordBot("tok", "111", "222", "")
	bot.apiBase = srv.URL
	var got struct {
		id       string
		approved bool
		who      string
	}
	bot.onDecision = func(loginID string, approved bool, who string) {
		got.id, got.approved, got.who = loginID, approved, who
	}

	payload := json.RawMessage(`{"id":"i1","token":"t1","type":3,"data":{"custom_id":"dashlogin:approve:abc123"},"member":{"user":{"id":"u1","username":"maaki"}}}`)
	bot.handleInteraction(payload)
	if got.id != "abc123" || !got.approved || got.who != "maaki" {
		t.Fatalf("decision not delivered: %+v", got)
	}
	if posted.path != "/interactions/i1/t1/callback" {
		t.Fatalf("callback path %q", posted.path)
	}
	if posted.body["type"] != float64(7) {
		t.Fatalf("callback type %v", posted.body["type"])
	}

	// Allowlist blocks other users.
	bot2 := newDiscordBot("tok", "111", "222", "u2")
	bot2.apiBase = srv.URL
	approved := true
	bot2.onDecision = func(string, bool, string) { approved = false }
	bot2.handleInteraction(payload)
	if !approved {
		t.Fatal("allowlist did not block the approval")
	}

	// Login prompt carries two buttons with the right custom ids.
	if _, err := bot.sendLoginPrompt("abc123", "A1B2C3", "health", "1.2.3.4", "curl"); err != nil {
		t.Fatalf("prompt: %v", err)
	}
	comps, _ := posted.body["components"].([]any)
	row, _ := comps[0].(map[string]any)
	buttons, _ := row["components"].([]any)
	if len(buttons) != 2 {
		t.Fatalf("buttons: %+v", buttons)
	}
	b0, _ := buttons[0].(map[string]any)
	if b0["custom_id"] != "dashlogin:approve:abc123" {
		t.Fatalf("custom id %v", b0["custom_id"])
	}
}

func TestTokenMintEndpoint(t *testing.T) {
	g, _, _ := testGateway(t)
	g.cfg.secret = "s3cret"
	g.secret = "s3cret"
	g.token = "" // no file token: /token must mint a store token
	g.store.demoteBootstrap("legacy")
	g.cfg.mintTTL = 720 * time.Hour

	r := httptest.NewRequest(http.MethodPost, "/token", nil)
	r.Header.Set("s3cret", "password")
	rec := httptest.NewRecorder()
	g.handleToken(rec, r)
	if rec.Code != 200 {
		t.Fatalf("mint: %d %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Token     string     `json:"token"`
		ID        string     `json:"id"`
		ExpiresAt *time.Time `json:"expires_at"`
	}
	json.Unmarshal(rec.Body.Bytes(), &body)
	if !strings.HasPrefix(body.Token, "llmp_") || body.ID == "" {
		t.Fatalf("bad mint body %s", rec.Body.String())
	}
	if body.ExpiresAt == nil {
		t.Fatal("minted token has no expiry")
	}
	days := time.Until(*body.ExpiresAt).Hours() / 24
	if days < 29 || days > 31 {
		t.Fatalf("expected ~30 day expiry, got %.1f days", days)
	}

	// The minted token authenticates.
	r = httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	r.Header.Set("Authorization", "Bearer "+body.Token)
	if _, ok := g.authenticate(r); !ok {
		t.Fatal("minted token does not authenticate")
	}

	// Wrong secret is rejected.
	r = httptest.NewRequest(http.MethodPost, "/token", nil)
	r.Header.Set("nope", "password")
	rec = httptest.NewRecorder()
	g.handleToken(rec, r)
	if rec.Code != 404 {
		t.Fatalf("wrong secret: got %d", rec.Code)
	}
}

func TestTokenExpiryEndpoint(t *testing.T) {
	g, bot, _ := testGateway(t)
	fp := "0123456789abcdef0123456789abcdef"
	device := loginOnce(t, g, bot, fp)

	rec := dashReq(g, http.MethodPost, "/dash/api/tokens", `{"name":"ttl","expires_in_days":5}`, device, fp)
	if rec.Code != 200 {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	var created struct {
		ID string `json:"id"`
	}
	json.Unmarshal(rec.Body.Bytes(), &created)

	rec = dashReq(g, http.MethodPost, "/dash/api/tokens/"+created.ID+"/expire", `{"days":90}`, device, fp)
	if rec.Code != 200 {
		t.Fatalf("expire: %d %s", rec.Code, rec.Body.String())
	}
	for _, tok := range g.store.tokens() {
		if tok.ID == created.ID {
			if tok.ExpiresAt == nil {
				t.Fatal("expiry not set")
			}
			if d := time.Until(*tok.ExpiresAt).Hours() / 24; d < 89 || d > 91 {
				t.Fatalf("expected ~90 days, got %.1f", d)
			}
		}
	}

	// days=0 clears the expiry.
	rec = dashReq(g, http.MethodPost, "/dash/api/tokens/"+created.ID+"/expire", `{"days":0}`, device, fp)
	if rec.Code != 200 {
		t.Fatalf("clear expiry: %d %s", rec.Code, rec.Body.String())
	}
	for _, tok := range g.store.tokens() {
		if tok.ID == created.ID && tok.ExpiresAt != nil {
			t.Fatal("expiry not cleared")
		}
	}
}

func TestBuildIndexHidesModels(t *testing.T) {
	u1 := &upstream{name: "a", addr: "a:1", models: []string{"one", "two"}, entries: map[string]json.RawMessage{}}
	u2 := &upstream{name: "b", addr: "b:2", models: []string{"three"}, entries: map[string]json.RawMessage{}}

	snap, hidden, hiddenCount := buildIndex([]*upstream{u1, u2}, map[string]providerPref{}, nil)
	if len(snap.list) != 3 || hidden != 0 || hiddenCount != 0 {
		t.Fatalf("baseline: list=%v hidden=%d/%d", snap.list, hidden, hiddenCount)
	}

	// One provider hidden, one model hidden.
	snap, hidden, hiddenCount = buildIndex(
		[]*upstream{u1, u2},
		map[string]providerPref{"b:2": {Hidden: true}},
		map[string]bool{"two": true},
	)
	if hidden != 1 || hiddenCount != 1 {
		t.Fatalf("hidden provider=%d models=%d, want 1/1", hidden, hiddenCount)
	}
	if len(snap.upstreams) != 1 || snap.upstreams[0].addr != "a:1" {
		t.Fatalf("served upstreams = %+v", snap.upstreams)
	}
	if _, ok := snap.models["two"]; ok {
		t.Fatal("hidden model still routable")
	}
	if _, ok := snap.entries["two"]; ok {
		t.Fatal("hidden model still listed")
	}
	if snap.list[0] != "one" || len(snap.list) != 1 {
		t.Fatalf("served list = %v", snap.list)
	}
	if len(snap.all) != 2 {
		t.Fatal("hidden provider dropped from snap.all")
	}
}

func TestModelsEndpoint(t *testing.T) {
	g, bot, _ := testGateway(t)
	u1 := &upstream{name: "local:2455", addr: "127.0.0.1:2455",
		models: []string{"alpha-free", "beta-free"}, total: 2,
		entries: map[string]json.RawMessage{}}
	u2 := &upstream{name: "zen:8788", addr: "127.0.0.1:8788",
		models: []string{"gamma-free"}, total: 1,
		entries: map[string]json.RawMessage{}}
	snap, _, _ := buildIndex([]*upstream{u1, u2}, map[string]providerPref{}, nil)
	snap.list = []string{"alpha-free", "beta-free", "gamma-free"}
	g.snap.Store(snap)
	fp := "0123456789abcdef0123456789abcdef"
	cookies := loginOnce(t, g, bot, fp)

	if rec := dashReq(g, http.MethodGet, "/dash/api/models", "", nil, fp); rec.Code != 401 {
		t.Fatalf("unauth models: %d", rec.Code)
	}

	rec := dashReq(g, http.MethodGet, "/dash/api/models", "", cookies, fp)
	if rec.Code != 200 {
		t.Fatalf("models GET: %d %s", rec.Code, rec.Body.String())
	}
	var got struct {
		Groups []struct {
			Provider string `json:"provider"`
			Models   []struct {
				Model  string `json:"model"`
				Hidden bool   `json:"hidden"`
				Served bool   `json:"served"`
			} `json:"models"`
		} `json:"groups"`
		Total  int `json:"total"`
		Hidden int `json:"hidden"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Total != 3 || len(got.Groups) != 2 {
		t.Fatalf("groups=%d total=%d", len(got.Groups), got.Total)
	}
	if !got.Groups[0].Models[0].Served {
		t.Fatal("fresh catalog should serve every model")
	}

	// Unknown ids are rejected before anything is stored.
	if rec := dashReq(g, http.MethodPut, "/dash/api/models", `{"models":["nope"],"hidden":true}`, cookies, fp); rec.Code != 400 {
		t.Fatalf("unknown model: %d", rec.Code)
	}
	if g.store.hiddenModelCount() != 0 {
		t.Fatal("rejected request still stored a pref")
	}

	if rec := dashReq(g, http.MethodPut, "/dash/api/models", `{"models":["beta-free"],"hidden":true}`, cookies, fp); rec.Code != 200 {
		t.Fatalf("hide: %d %s", rec.Code, rec.Body.String())
	}
	if !g.store.modelPrefs()["beta-free"] {
		t.Fatal("model not hidden in store")
	}

	rec = dashReq(g, http.MethodGet, "/dash/api/models", "", cookies, fp)
	got.Groups = nil
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Hidden != 1 {
		t.Fatalf("hidden count = %d", got.Hidden)
	}
	var betaHidden, betaServed bool
	for _, grp := range got.Groups {
		for _, m := range grp.Models {
			if m.Model == "beta-free" {
				betaHidden, betaServed = m.Hidden, m.Served
			}
		}
	}
	if !betaHidden || betaServed {
		t.Fatalf("beta hidden=%v served=%v", betaHidden, betaServed)
	}

	if rec := dashReq(g, http.MethodPut, "/dash/api/models", `{"models":["beta-free"],"hidden":false}`, cookies, fp); rec.Code != 200 {
		t.Fatalf("show: %d", rec.Code)
	}
	if g.store.modelPrefs()["beta-free"] {
		t.Fatal("model still hidden after show")
	}

	// A failed health surfaces as a bulk-hide candidate; a hidden failing model
	// is not, because hiding it again would be a no-op.
	g.store.setHealth("gamma-free", healthRecord{At: time.Now().UTC(), Status: 500, Error: "boom"})
	g.store.setHealth("alpha-free", healthRecord{At: time.Now().UTC(), OK: true, MS: 10})
	g.store.setHealth("beta-free", healthRecord{At: time.Now().UTC(), Status: 502, Error: "gone"})
	g.store.setModelHidden([]string{"beta-free"}, true)
	rec = dashReq(g, http.MethodGet, "/dash/api/models", "", cookies, fp)
	var withFailed struct {
		Failed []string `json:"failed_models"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &withFailed); err != nil {
		t.Fatal(err)
	}
	if len(withFailed.Failed) != 1 || withFailed.Failed[0] != "gamma-free" {
		t.Fatalf("failed_models = %v", withFailed.Failed)
	}
	if rec := dashReq(g, http.MethodPut, "/dash/api/models", `{"models":["gamma-free"],"hidden":true}`, cookies, fp); rec.Code != 200 {
		t.Fatalf("hide failed: %d", rec.Code)
	}
}

func TestModelPrefsPersistAndAliasOverrides(t *testing.T) {
	g, _, dir := testGateway(t)
	g.store.setModelHidden([]string{"keep-hidden", "show-again"}, true)
	g.store.setModelHidden([]string{"show-again"}, false)
	g.store.flush()

	if g.store.hiddenModelCount() != 1 {
		t.Fatalf("hidden = %d", g.store.hiddenModelCount())
	}
	reopened := openStore(dir + "/state.json")
	if !reopened.modelPrefs()["keep-hidden"] || reopened.modelPrefs()["show-again"] {
		t.Fatalf("prefs not persisted: %+v", reopened.modelPrefs())
	}

	// An override on an already auto-matched model is a normal alias record.
	g.store.setAlias("gpt-5.6-luna", "gpt-5-6-luna-adaptive")
	if got := g.effectiveAliases()["gpt-5.6-luna"]; got != "gpt-5-6-luna-adaptive" {
		t.Fatalf("override = %q", got)
	}
}

func TestHealthEndpoint(t *testing.T) {
	g, bot, _ := testGateway(t)
	// A provider that answers /v1/chat/completions like a real gateway.
	var gotPath, gotAuth string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"x","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}]}`)
	}))
	defer srv.Close()
	u := &upstream{name: "local:2455", addr: "127.0.0.1:2455", url: mustURL(t, srv.URL),
		apiKey: "upstream-key", models: []string{"alpha-free"}, entries: map[string]json.RawMessage{}}
	snap, _, _ := buildIndex([]*upstream{u}, map[string]providerPref{}, nil)
	snap.list = []string{"alpha-free"}
	g.snap.Store(snap)

	fp := "0123456789abcdef0123456789abcdef"
	cookies := loginOnce(t, g, bot, fp)

	if rec := dashReq(g, http.MethodPost, "/dash/api/health", `{"models":["alpha-free"]}`, nil, fp); rec.Code != 401 {
		t.Fatalf("unauth health: %d", rec.Code)
	}
	if rec := dashReq(g, http.MethodPost, "/dash/api/health", `{"models":["nope"]}`, cookies, fp); rec.Code != 400 {
		t.Fatalf("unknown model: %d", rec.Code)
	}
	rec := dashReq(g, http.MethodPost, "/dash/api/health", `{"models":["alpha-free"]}`, cookies, fp)
	if rec.Code != 202 {
		t.Fatalf("health start: %d %s", rec.Code, rec.Body.String())
	}

	// Wait for the background sweep to persist its result.
	var rec2 healthRecord
	for i := 0; i < 100; i++ {
		health := g.store.health()
		if r, ok := health["alpha-free"]; ok && r.Checks > 0 {
			rec2 = r
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !rec2.OK {
		t.Fatalf("health record = %+v", rec2)
	}
	if gotPath != "/v1/chat/completions" {
		t.Fatalf("health path = %q", gotPath)
	}
	if gotAuth != "Bearer upstream-key" {
		t.Fatalf("health auth = %q", gotAuth)
	}
	if gotBody["model"] != "alpha-free" || gotBody["stream"] != false {
		t.Fatalf("health body = %+v", gotBody)
	}
	msgs, _ := gotBody["messages"].([]any)
	if len(msgs) != 1 {
		t.Fatalf("messages = %+v", gotBody["messages"])
	}
	if first, _ := msgs[0].(map[string]any); first["content"] != "hi" {
		t.Fatalf("prompt = %+v", first)
	}

	// The models payload carries the last result.
	recModels := dashReq(g, http.MethodGet, "/dash/api/models", "", cookies, fp)
	var body struct {
		Groups []struct {
			Models []struct {
				Model string       `json:"model"`
				Health *healthRecord `json:"health"`
			} `json:"models"`
		} `json:"groups"`
	}
	if err := json.Unmarshal(recModels.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Groups) != 1 || body.Groups[0].Models[0].Health == nil || !body.Groups[0].Models[0].Health.OK {
		t.Fatalf("models payload health = %+v", body)
	}
}

func TestHealthFailureRecorded(t *testing.T) {
	g, _, _ := testGateway(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		io.WriteString(w, `{"error":{"message":"upstream melted"}}`)
	}))
	defer srv.Close()
	u := &upstream{name: "local:2455", addr: "127.0.0.1:2455", url: mustURL(t, srv.URL),
		models: []string{"broken-free"}, entries: map[string]json.RawMessage{}}
	snap, _, _ := buildIndex([]*upstream{u}, map[string]providerPref{}, nil)
	g.snap.Store(snap)

	// A plain chat completion that is not a completion must fail too.
	rec := g.checkModel(context.Background(), "broken-free")
	if rec.OK || rec.Status != http.StatusBadGateway {
		t.Fatalf("record = %+v", rec)
	}
	if !strings.Contains(rec.Error, "502") {
		t.Fatalf("error text = %q", rec.Error)
	}

	if rec := g.checkModel(context.Background(), "missing-free"); rec.OK || rec.Error == "" {
		t.Fatalf("unknown model record = %+v", rec)
	}
}

func TestLooksLikeCompletion(t *testing.T) {
	ok := []string{
		`{"choices":[{"index":0}]}`,
		`{"output":[{"type":"message"}]}`,
	}
	for _, body := range ok {
		if !looksLikeCompletion([]byte(body)) {
			t.Errorf("should accept %s", body)
		}
	}
	bad := []string{``, `not json`, `{"error":{"message":"x"}}`, `{"status":"ok"}`}
	for _, body := range bad {
		if looksLikeCompletion([]byte(body)) {
			t.Errorf("should reject %s", body)
		}
	}
}

func mustURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestAutoHiddenRestoresOnPassingHealth(t *testing.T) {
	g, _, _ := testGateway(t)
	u := &upstream{name: "local:2455", addr: "127.0.0.1:2455", models: []string{"a-free", "b-free", "c-free"},
		entries: map[string]json.RawMessage{}}
	snap, _, _ := buildIndex([]*upstream{u}, map[string]providerPref{}, nil)
	snap.list = []string{"a-free", "b-free", "c-free"}
	g.snap.Store(snap)

	// a: auto-hidden, restored only at two consecutive passes. b: auto-hidden
	// and failing -> stays. c: manually hidden and passing -> stays, operator's
	// call even after a full streak.
	g.store.setModelHiddenAuto([]string{"a-free", "b-free"}, true, true)
	g.store.setModelHidden([]string{"c-free"}, true)
	if !g.store.autoHidden("a-free") {
		t.Fatal("a-free should be auto-hidden")
	}
	if g.store.autoHidden("c-free") {
		t.Fatal("c-free must not be auto-hidden")
	}
	g.store.setHealth("a-free", healthRecord{OK: true, MS: 12})
	g.store.setHealth("b-free", healthRecord{Status: 500, Error: "boom"})
	g.store.setHealth("c-free", healthRecord{OK: true, MS: 9})
	g.store.setHealth("c-free", healthRecord{OK: true, MS: 9})

	g.restorePassingModels()

	prefs := g.store.modelPrefs()
	if !prefs["a-free"] {
		t.Error("a-free came back after a single passing check")
	}
	if !prefs["b-free"] {
		t.Error("b-free should stay hidden while failing")
	}
	if !prefs["c-free"] {
		t.Error("manual hide must survive a passing check")
	}

	g.store.setHealth("a-free", healthRecord{OK: true, MS: 11})
	g.restorePassingModels()

	prefs = g.store.modelPrefs()
	if prefs["a-free"] {
		t.Error("a-free still hidden after two passing checks")
	}
	if !prefs["b-free"] {
		t.Error("b-free should stay hidden while failing")
	}
	if !prefs["c-free"] {
		t.Error("manual hide must survive a full streak")
	}
	// The served index reflects it: a-free routable again.
	served := map[string]bool{}
	for _, id := range g.snap.Load().list {
		served[id] = true
	}
	if !served["a-free"] || served["b-free"] || served["c-free"] {
		t.Errorf("served list = %v", g.snap.Load().list)
	}

	// An explicit hide of an auto-hidden model becomes manual.
	g.store.setModelHiddenAuto([]string{"b-free"}, true, true)
	g.store.setModelHidden([]string{"b-free"}, true)
	if g.store.autoHidden("b-free") {
		t.Error("explicit hide left the auto reason behind")
	}
	if g.store.hideReason("b-free") != hideManual {
		t.Errorf("explicit hide reason = %q", g.store.hideReason("b-free"))
	}
}

func TestModelsPutAutoFlag(t *testing.T) {
	g, bot, _ := testGateway(t)
	u := &upstream{name: "local:2455", addr: "127.0.0.1:2455", models: []string{"x-free"}, entries: map[string]json.RawMessage{}}
	snap, _, _ := buildIndex([]*upstream{u}, map[string]providerPref{}, nil)
	snap.list = []string{"x-free"}
	g.snap.Store(snap)
	fp := "0123456789abcdef0123456789abcdef"
	cookies := loginOnce(t, g, bot, fp)

	rec := dashReq(g, http.MethodPut, "/dash/api/models", `{"models":["x-free"],"hidden":true,"auto":true}`, cookies, fp)
	if rec.Code != 200 {
		t.Fatalf("hide: %d %s", rec.Code, rec.Body.String())
	}
	if !g.store.autoHidden("x-free") {
		t.Fatal("auto flag not stored")
	}
	if got := g.store.hideReason("x-free"); got != hideAuto {
		t.Fatalf("hide reason = %q", got)
	}
	var payload struct {
		Groups []struct {
			Models []struct {
				Model  string `json:"model"`
				Auto   bool   `json:"auto_hidden"`
				Reason string `json:"hidden_reason"`
			} `json:"models"`
		} `json:"groups"`
	}
	rec = dashReq(g, http.MethodGet, "/dash/api/models", "", cookies, fp)
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, grp := range payload.Groups {
		for _, m := range grp.Models {
			if m.Model == "x-free" {
				found = true
				if !m.Auto || m.Reason != hideAuto {
					t.Errorf("auto hide payload = %+v", m)
				}
			}
		}
	}
	if !found {
		t.Fatal("x-free missing from models payload")
	}

	// An explicit hide of an auto-hidden model is manual and never restored.
	rec = dashReq(g, http.MethodPut, "/dash/api/models", `{"models":["x-free"],"hidden":true}`, cookies, fp)
	if rec.Code != 200 {
		t.Fatalf("manual hide: %d %s", rec.Code, rec.Body.String())
	}
	if g.store.autoHidden("x-free") || g.store.hideReason("x-free") != hideManual {
		t.Fatalf("manual hide reason = %q", g.store.hideReason("x-free"))
	}
	rec = dashReq(g, http.MethodGet, "/dash/api/models", "", cookies, fp)
	payload.Groups = nil
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	for _, grp := range payload.Groups {
		for _, m := range grp.Models {
			if m.Model != "x-free" {
				continue
			}
			if m.Auto || m.Reason != hideManual {
				t.Errorf("manual hide payload = %+v", m)
			}
		}
	}
}

func TestProviderHealthOptOut(t *testing.T) {
	g, _, dir := testGateway(t)
	u := &upstream{name: "quiet:9000", addr: "127.0.0.1:9000", models: []string{"quiet-free"}, entries: map[string]json.RawMessage{}}
	u2 := &upstream{name: "loud:9001", addr: "127.0.0.1:9001", models: []string{"loud-free"}, entries: map[string]json.RawMessage{}}
	snap, _, _ := buildIndex([]*upstream{u, u2}, map[string]providerPref{}, nil)
	snap.list = []string{"quiet-free", "loud-free"}
	g.snap.Store(snap)

	// Opt the quiet provider out of scheduled checks.
	g.store.setProviderPrefsAll([]string{"127.0.0.1:9000", "127.0.0.1:9001"}, nil, []string{"127.0.0.1:9000"})
	ids := g.healthScheduledIDs()
	if len(ids) != 1 || ids[0] != "loud-free" {
		t.Fatalf("scheduled ids = %v, want [loud-free]", ids)
	}
	// A bulk "check everything" sweep honours the opt-out too: hitting a
	// gated provider with the full catalog is exactly what the opt-out exists
	// to prevent. Explicit model ids still bypass it (dashHealth takes the list).
	if all := g.healthAllIDs(); len(all) != 1 || all[0] != "loud-free" {
		t.Fatalf("healthAllIDs = %v, want [loud-free]", all)
	}

	// Persisted with the rest of the prefs.
	g.store.flush()
	reopened := openStore(dir + "/state.json")
	if !reopened.healthDisabled("127.0.0.1:9000") || reopened.healthDisabled("127.0.0.1:9001") {
		t.Fatalf("opt-out not persisted: %+v", reopened.providerPrefs())
	}

	// Turning it back on restores both.
	g.store.setProviderPrefsAll([]string{"127.0.0.1:9000", "127.0.0.1:9001"}, nil, nil)
	if ids := g.healthScheduledIDs(); len(ids) != 2 {
		t.Fatalf("scheduled ids after re-enable = %v", ids)
	}
}

func TestProvidersAPIAcceptsHealthOptOut(t *testing.T) {
	g, bot, _ := testGateway(t)
	u := &upstream{name: "local:2455", addr: "127.0.0.1:2455", models: []string{"x-free"}, entries: map[string]json.RawMessage{}}
	snap, _, _ := buildIndex([]*upstream{u}, map[string]providerPref{}, nil)
	g.snap.Store(snap)
	fp := "0123456789abcdef0123456789abcdef"
	cookies := loginOnce(t, g, bot, fp)

	if rec := dashReq(g, http.MethodPut, "/dash/api/providers", `{"order":[],"hidden":[],"no_probe":["nope:1"]}`, cookies, fp); rec.Code != 400 {
		t.Fatalf("unknown provider: %d", rec.Code)
	}
	rec := dashReq(g, http.MethodPut, "/dash/api/providers", `{"order":["127.0.0.1:2455"],"hidden":[],"no_probe":["127.0.0.1:2455"]}`, cookies, fp)
	if rec.Code != 200 {
		t.Fatalf("put: %d %s", rec.Code, rec.Body.String())
	}
	var payload struct {
		Providers []struct {
			Key     string `json:"key"`
			NoProbe bool   `json:"no_probe"`
		} `json:"providers"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.Providers) != 1 || !payload.Providers[0].NoProbe {
		t.Fatalf("providers = %+v", payload.Providers)
	}
}

func TestDashboardRejectsCrossSiteMutation(t *testing.T) {
	g, bot, _ := testGateway(t)
	fp := "0123456789abcdef0123456789abcdef"
	cookies := loginOnce(t, g, bot, fp)

	// A page on another site is refused even with the cookie attached.
	req := httptest.NewRequest(http.MethodPost, "/dash/api/health", strings.NewReader(`{}`))
	req.Header.Set(dashFingerprintHd, fp)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	g.handleDash(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-site: %d %s", rec.Code, rec.Body.String())
	}

	// A same-site form post cannot ride the session either.
	req = httptest.NewRequest(http.MethodPut, "/dash/api/models", strings.NewReader(`{"models":["x"],"hidden":true}`))
	req.Header.Set(dashFingerprintHd, fp)
	req.Header.Set("Content-Type", "text/plain")
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec = httptest.NewRecorder()
	g.handleDash(rec, req)
	if rec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("text/plain body: %d %s", rec.Code, rec.Body.String())
	}
}

func TestHealthChecksCounterAndRequestEvidence(t *testing.T) {
	g, _, _ := testGateway(t)

	g.store.setHealth("m1", healthRecord{OK: true, MS: 10})
	g.store.setHealth("m1", healthRecord{Status: 429, Error: "quota"})
	g.store.setHealth("m1", healthRecord{OK: true, MS: 20})
	rec := g.store.health()["m1"]
	if rec.Checks != 3 {
		t.Fatalf("checks = %d, want 3 (success and failure both count)", rec.Checks)
	}
	if rec.Streak != 1 {
		t.Fatalf("streak = %d, want 1 after a failure then one pass", rec.Streak)
	}

	// Real traffic is evidence too: a failed request marks the model, a served
	// one keeps the streak alive.
	g.noteRequestOutcome("m1", "127.0.0.1:1", 502, 30, "bad gateway")
	if r := g.store.health()["m1"]; r.OK || r.Error == "" || r.Checks != 4 {
		t.Fatalf("request failure not recorded: %+v", r)
	}
	g.noteRequestOutcome("m1", "127.0.0.1:1", 200, 12, "")
	if r := g.store.health()["m1"]; !r.OK || r.Checks != 5 {
		t.Fatalf("request success not recorded: %+v", r)
	}
	// Auto model ids are resolved before proxying; they are not observations of
	// a real catalog model and must not be recorded.
	before := g.store.health()["m1"].Checks
	g.noteRequestOutcome("auto:coding", "127.0.0.1:1", 200, 5, "")
	if after := g.store.health()["m1"].Checks; after != before {
		t.Fatalf("auto id leaked into health evidence")
	}
}

func TestModelsPayloadCarriesHealthOptOut(t *testing.T) {
	g, bot, _ := testGateway(t)
	u := &upstream{name: "quiet:9000", addr: "127.0.0.1:9000", models: []string{"quiet-free"}, entries: map[string]json.RawMessage{}}
	snap, _, _ := buildIndex([]*upstream{u}, map[string]providerPref{}, nil)
	snap.list = []string{"quiet-free"}
	g.snap.Store(snap)
	g.store.setProviderPrefsAll([]string{"127.0.0.1:9000"}, nil, []string{"127.0.0.1:9000"})

	fp := "0123456789abcdef0123456789abcdef"
	cookies := loginOnce(t, g, bot, fp)
	rec := dashReq(g, http.MethodGet, "/dash/api/models", "", cookies, fp)
	if rec.Code != 200 {
		t.Fatalf("models: %d", rec.Code)
	}
	var payload struct {
		Groups []struct {
			Provider string `json:"provider"`
			NoHealth  bool   `json:"no_health"`
		} `json:"groups"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.Groups) != 1 || !payload.Groups[0].NoHealth {
		t.Fatalf("groups = %+v", payload.Groups)
	}
}

// The brand mark is served unauthenticated (the login page shows it) and
// the page links it as its favicon. Each extension gets its real bytes/type.
func TestDashFavicon(t *testing.T) {
	g, _, _ := testGateway(t)
	// The served bytes must be exactly the embedded small-size variant (not
	// the display logo): the 150px single outlet exists only in favicon.svg v2.
	cases := []struct {
		path  string
		ct    string
		want  []byte
		check func([]byte) bool
	}{
		{"/dash/favicon.svg", "image/svg+xml", dashFaviconSVG, func(b []byte) bool {
			return strings.Contains(string(b), `width="150" height="150"`)
		}},
		{"/dash/favicon.ico", "image/x-icon", dashFaviconICO, func(b []byte) bool {
			return len(b) > 100 && b[4] == 3 && b[6] == 16 // 3 frames, first is 16px
		}},
		{"/dash/apple-touch-icon.png", "image/png", dashAppleTouchIcon, func(b []byte) bool {
			return len(b) > 24 && binary.BigEndian.Uint32(b[16:20]) == 180 && binary.BigEndian.Uint32(b[20:24]) == 180
		}},
	}
	for _, tc := range cases {
		rec := httptest.NewRecorder()
		g.handleDash(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if rec.Code != 200 {
			t.Fatalf("%s: %d", tc.path, rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); ct != tc.ct {
			t.Fatalf("%s content-type = %q, want %q", tc.path, ct, tc.ct)
		}
		if string(rec.Body.Bytes()) != string(tc.want) {
			t.Fatalf("%s body != embedded variant bytes", tc.path)
		}
		if !tc.check(rec.Body.Bytes()) {
			t.Fatalf("%s body fails variant structure check (serving wrong variant?)", tc.path)
		}
	}
	// ETag revalidation: a matching If-None-Match yields 304 with no body.
	rec0 := httptest.NewRecorder()
	g.handleDash(rec0, httptest.NewRequest(http.MethodGet, "/dash/favicon.svg", nil))
	etag := rec0.Header().Get("ETag")
	if etag == "" {
		t.Fatal("favicon.svg missing ETag")
	}
	req304 := httptest.NewRequest(http.MethodGet, "/dash/favicon.svg", nil)
	req304.Header.Set("If-None-Match", etag)
	rec304 := httptest.NewRecorder()
	g.handleDash(rec304, req304)
	if rec304.Code != 304 || rec304.Body.Len() != 0 {
		t.Fatalf("If-None-Match: %d body=%d bytes, want 304/0", rec304.Code, rec304.Body.Len())
	}
	// Root assets/ mirrors must not drift from the embedded copies.
	for name, want := range map[string][]byte{
		"favicon.svg": dashFaviconSVG, "favicon.ico": dashFaviconICO, "apple-touch-icon.png": dashAppleTouchIcon,
	} {
		root, err := os.ReadFile(filepath.Join("..", "..", "assets", name))
		if err != nil {
			t.Fatalf("read root mirror %s: %v", name, err)
		}
		if string(root) != string(want) {
			t.Fatalf("assets/%s drifted from cmd/switchboard/assets/%s", name, name)
		}
	}
	if !strings.Contains(dashPageHTML, `rel="icon" type="image/svg+xml" href="favicon.svg"`) {
		t.Fatal("dashboard page does not link the favicon")
	}
	if !strings.Contains(dashPageHTML, `rel="apple-touch-icon" href="apple-touch-icon.png"`) {
		t.Fatal("dashboard page does not link the apple-touch-icon")
	}
	// Both brand marks (login + sidebar) are <img> tags the CSP must permit.
	if n := strings.Count(dashPageHTML, `src="favicon.svg"`); n != 2 {
		t.Fatalf("brand <img> tags = %d, want login + sidebar", n)
	}
	rec := httptest.NewRecorder()
	serveDashPage(rec, httptest.NewRequest(http.MethodGet, "/dash/", nil))
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "img-src 'self' data:") {
		t.Fatalf("CSP missing img-src 'self' data:: %s", csp)
	}
}

// The live health feed is part of the shipped page, not an optional extra.
func TestDashPageShipsHealthFeed(t *testing.T) {
	for _, want := range []string{`id="health-feed"`, `id="hf-rows"`, `/api/health/live`, `function hfConnect`, `function paintRoutes`, `function paintComposer`, `class:"route-add-inline"`, `route-models-btn`, `function forgetRoute`} {
		if !strings.Contains(dashPageHTML, want) {
			t.Fatalf("dashboard page missing %q", want)
		}
	}
}

func TestClientIPTrustsOnlyConfiguredProxies(t *testing.T) {
	t.Cleanup(func() { _ = setTrustedProxies(nil) })

	req := func(remote string, hdr map[string]string) *http.Request {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = remote
		for k, v := range hdr {
			r.Header.Set(k, v)
		}
		return r
	}

	// Default: forwarding headers from a non-loopback peer are ignored.
	if err := setTrustedProxies(nil); err != nil {
		t.Fatal(err)
	}
	if got := clientIP(req("203.0.113.9:4444", map[string]string{"X-Forwarded-For": "1.2.3.4"})); got != "203.0.113.9" {
		t.Fatalf("untrusted forwarded header accepted: %q", got)
	}

	// A configured remote proxy is trusted; the last XFF hop is the real client.
	if err := setTrustedProxies([]string{"192.0.2.181"}); err != nil {
		t.Fatal(err)
	}
	if got := clientIP(req("192.0.2.181:5555", map[string]string{"X-Forwarded-For": "6.6.6.6, 198.51.100.7"})); got != "198.51.100.7" {
		t.Fatalf("last XFF hop = %q, want 198.51.100.7", got)
	}
	if got := clientIP(req("192.0.2.181:5555", map[string]string{"X-Real-IP": "198.51.100.8"})); got != "198.51.100.8" {
		t.Fatalf("X-Real-IP = %q", got)
	}
	if got := clientIP(req("127.0.0.1:1234", map[string]string{"X-Real-IP": "198.51.100.9"})); got != "198.51.100.9" {
		t.Fatalf("loopback X-Real-IP = %q", got)
	}
	if err := setTrustedProxies([]string{"192.0.2.0/24"}); err != nil {
		t.Fatal(err)
	}
	if got := clientIP(req("192.0.2.181:5555", map[string]string{"X-Real-IP": "198.51.100.10"})); got != "198.51.100.10" {
		t.Fatalf("CIDR proxy X-Real-IP = %q", got)
	}
	if err := setTrustedProxies([]string{"not-an-ip"}); err == nil {
		t.Fatal("bad trusted proxy spec accepted")
	}
}
