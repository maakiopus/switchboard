package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// routeGateway wires a gateway with a tiny AA dataset so board scores are real.
func routeGateway(t *testing.T) (*gateway, *stubBot, string) {
	t.Helper()
	g, bot, dir := testGateway(t)

	u := &upstream{name: "local:2455", addr: "127.0.0.1:2455",
		models:  []string{"sharp-free", "blunt-free", "dull-free"},
		entries: map[string]json.RawMessage{}}
	snap, _, _ := buildIndex([]*upstream{u}, map[string]providerPref{}, nil)
	snap.list = []string{"sharp-free", "blunt-free", "dull-free"}
	g.snap.Store(snap)

	ds := &aaDataset{
		Tier: "free", FetchedAt: time.Now(),
		Models: []aaModel{
			{Slug: "sharp-free", Name: "Sharp", Evaluations: map[string]*float64{
				"frontiercode-2-0": f(60), "terminalbench-4-0": f(60), "livecodebench": f(60),
			}},
			{Slug: "blunt-free", Name: "Blunt", Evaluations: map[string]*float64{
				"frontiercode-2-0": f(30), "terminalbench-4-0": f(30), "livecodebench": f(30),
			}},
			{Slug: "dull-free", Name: "Dull", Evaluations: map[string]*float64{
				"frontiercode-2-0": f(10), "terminalbench-4-0": f(10), "livecodebench": f(10),
			}},
		},
	}
	a := newAARanker(config{aaKey: "test-key"}, nil)
	a.cache.Dataset = ds
	g.aa = a
	return g, bot, dir
}

// Board entries carry learned health so the dashboard can show model status
// in Rankings and filter disabled rows.
func TestBoardEntryHealthStates(t *testing.T) {
	g, _, _ := routeGateway(t)
	// Keep background refreshes (nil client in tests) from firing: the test
	// ranker has a zero TTL, which staleLocked treats as always-stale.
	g.aa.ttl = 24 * time.Hour
	g.aa.cache.Scraped = &aaScrape{FetchedAt: time.Now(), Models: map[string]map[string]float64{"sharp-free": {"frontiercode-2-0": 0.6}}}
	g.store.setHealth("sharp-free", healthRecord{At: time.Now(), OK: true, MS: 120})
	g.store.setHealth("blunt-free", healthRecord{At: time.Now(), Status: 500, Error: "boom"})

	payload, code, msg := g.buildRankings("auto-coding", 25, false, true, 0)
	if code != 0 {
		t.Fatalf("buildRankings: %d %s", code, msg)
	}
	var coding *board
	for i := range payload.Boards {
		if payload.Boards[i].Key == "auto-coding" {
			coding = &payload.Boards[i]
		}
	}
	if coding == nil {
		t.Fatal("coding board missing")
	}
	states := map[string]boardEntry{}
	for _, e := range coding.Entries {
		states[e.Model] = e
	}
	if e := states["sharp-free"]; e.State != "healthy" || e.LatencyMS != 120 {
		t.Errorf("sharp-free entry = %+v, want healthy @120ms", e)
	}
	if e := states["blunt-free"]; e.State != "failed" {
		t.Errorf("blunt-free entry = %+v, want failed", e)
	}
	if e := states["dull-free"]; e.State != "unknown" {
		t.Errorf("dull-free entry = %+v, want unknown", e)
	}
}

func TestAutoRouteTargetAndCutoff(t *testing.T) {
	g, _, _ := routeGateway(t)
	cat, ok := autoRouteCategoryByKey("coding")
	if !ok {
		t.Fatal("coding category missing")
	}

	pick, found := g.autoRouteTarget(cat, 0)
	if !found || pick.Model != "sharp-free" {
		t.Fatalf("no cutoff: %+v found=%v", pick, found)
	}
	if pick.Score < 59 || pick.Score > 61 {
		t.Fatalf("score = %v, want ~60", pick.Score)
	}

	pick, found = g.autoRouteTarget(cat, 35)
	if !found || pick.Model != "sharp-free" {
		t.Fatalf("cutoff 35 should keep sharp: %+v", pick)
	}

	if _, found := g.autoRouteTarget(cat, 65); found {
		t.Fatal("cutoff 65 must find nothing")
	}
}

func TestResolveAutoRequest(t *testing.T) {
	g, _, _ := routeGateway(t)

	if _, err := g.resolveAutoRequest("auto:coding"); err == nil {
		t.Fatal("disabled route must not resolve")
	}
	g.store.setAutoRoute("coding", true, 35)
	model, err := g.resolveAutoRequest("auto:coding")
	if err != nil || model != "sharp-free" {
		t.Fatalf("resolve = %q %v", model, err)
	}
	if _, err := g.resolveAutoRequest("auto:nonsense"); err == nil {
		t.Fatal("unknown category must fail")
	}
	if _, err := g.resolveAutoRequest("auto:coding:extra"); err == nil {
		t.Fatal("malformed id must fail")
	}
	if _, err := g.resolveAutoRequest("gpt-5.6-luna"); err != errNotAutoModel {
		t.Fatalf("plain model should report errNotAutoModel, got %v", err)
	}

	// A bar nothing clears still fails loudly instead of routing elsewhere.
	g.store.setAutoRoute("coding", true, 95)
	if _, err := g.resolveAutoRequest("auto:coding"); err == nil {
		t.Fatal("empty route must fail")
	}
}

func TestAutoModelsListedOnlyWhenEnabled(t *testing.T) {
	g, _, _ := routeGateway(t)
	if got := g.autoModels(); len(got) != 0 {
		t.Fatalf("disabled routes listed: %d", len(got))
	}
	g.store.setAutoRoute("coding", true, 30)
	got := g.autoModels()
	if len(got) != 1 {
		t.Fatalf("auto models = %d", len(got))
	}
	var entry struct {
		ID          string  `json:"id"`
		AutoRoute   string  `json:"auto_route"`
		MinScore    float64 `json:"min_score"`
		Description string  `json:"description"`
	}
	if err := json.Unmarshal(got[0], &entry); err != nil {
		t.Fatal(err)
	}
	if entry.ID != "auto:coding" || entry.AutoRoute != "coding" || entry.MinScore != 30 {
		t.Fatalf("entry = %+v", entry)
	}
	if entry.Description == "" {
		t.Fatal("description missing")
	}
}

func TestRewriteBodyModel(t *testing.T) {
	raw := []byte(`{"model":"auto:coding","messages":[{"role":"user","content":"hi"}],"max_tokens":5,"stream":false}`)
	out, err := rewriteBodyModel(raw, "sharp-free")
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatal(err)
	}
	if doc["model"] != "sharp-free" {
		t.Fatalf("model = %v", doc["model"])
	}
	if doc["stream"] != false || doc["max_tokens"] != float64(5) {
		t.Fatalf("other fields lost: %+v", doc)
	}
	if _, err := rewriteBodyModel(nil, "x"); err == nil {
		t.Fatal("empty body must fail")
	}
}

func TestDashAutoRoutesAPI(t *testing.T) {
	g, bot, _ := routeGateway(t)
	fp := "0123456789abcdef0123456789abcdef"
	cookies := loginOnce(t, g, bot, fp)

	if rec := dashReq(g, http.MethodGet, "/dash/api/autoroutes", "", nil, fp); rec.Code != 401 {
		t.Fatalf("unauth: %d", rec.Code)
	}
	rec := dashReq(g, http.MethodGet, "/dash/api/autoroutes", "", cookies, fp)
	if rec.Code != 200 {
		t.Fatalf("get: %d %s", rec.Code, rec.Body.String())
	}
	var got struct {
		Routes    []autoRouteRow `json:"routes"`
		Available []struct {
			Category string `json:"category"`
			Label    string `json:"label"`
			Unit     string `json:"unit"`
		} `json:"available"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	// Nothing configured yet: the page shows an empty enabled list plus the
	// picker built from every routable board.
	if len(got.Routes) != 0 {
		t.Fatalf("routes = %d, want 0 before any route is configured", len(got.Routes))
	}
	if len(got.Available) < len(autoRouteCategories) {
		t.Fatalf("available = %d, want at least the curated categories", len(got.Available))
	}
	foundCoding := false
	for _, c := range got.Available {
		if c.Category == "coding" && c.Unit == "score" {
			foundCoding = true
		}
	}
	if !foundCoding {
		t.Fatal("curated coding route missing from available list")
	}
	if rec := dashReq(g, http.MethodPut, "/dash/api/autoroutes", `{"category":"nope","enabled":true}`, cookies, fp); rec.Code != 400 {
		t.Fatalf("unknown category: %d", rec.Code)
	}
	if rec := dashReq(g, http.MethodPut, "/dash/api/autoroutes", `{"category":"coding","enabled":true,"min_score":101}`, cookies, fp); rec.Code != 400 {
		t.Fatalf("out of range score: %d", rec.Code)
	}

	rec = dashReq(g, http.MethodPut, "/dash/api/autoroutes", `{"category":"coding","enabled":true,"min_score":35}`, cookies, fp)
	if rec.Code != 200 {
		t.Fatalf("put: %d %s", rec.Code, rec.Body.String())
	}
	var put struct {
		Route autoRouteRow `json:"route"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &put); err != nil {
		t.Fatal(err)
	}
	if !put.Route.Enabled || put.Route.MinScore != 35 || put.Route.Target != "sharp-free" {
		t.Fatalf("route = %+v", put.Route)
	}
	if put.Route.Score == nil || *put.Route.Score < 59 {
		t.Fatalf("target score = %v", put.Route.Score)
	}

	// Configured routes are the only rows the page shows, enabled first.
	rec = dashReq(g, http.MethodGet, "/dash/api/autoroutes", "", cookies, fp)
	var after struct {
		Routes []autoRouteRow `json:"routes"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &after); err != nil {
		t.Fatal(err)
	}
	if len(after.Routes) != 1 || after.Routes[0].Category != "coding" || !after.Routes[0].Enabled {
		t.Fatalf("configured routes = %+v", after.Routes)
	}

	// The whole point: /v1/models advertises the route to clients.
	models := g.autoModels()
	if len(models) != 1 {
		t.Fatalf("/v1/models auto entries = %d", len(models))
	}
}

func TestAutoRouteCandidatesPreferSmart(t *testing.T) {
	g, _, _ := routeGateway(t)
	cat, _ := autoRouteCategoryByKey("coding")
	// The strongest model just failed a check: it sinks below the rest, but
	// among the non-failed, score decides — unproven blunt (30) beats
	// health-proven dull (10).
	g.store.setHealth("sharp-free", healthRecord{At: time.Now(), Status: 429, Error: "quota"})
	g.store.setHealth("dull-free", healthRecord{At: time.Now(), OK: true, MS: 10})

	all := g.autoRouteCandidates(cat, 0)
	if len(all) != 3 {
		t.Fatalf("candidates = %d", len(all))
	}
	if all[0].Model != "blunt-free" {
		t.Errorf("first candidate = %s, want blunt-free (smartest non-failed)", all[0].Model)
	}
	if all[1].Model != "dull-free" {
		t.Errorf("second candidate = %s, want dull-free", all[1].Model)
	}
	if all[len(all)-1].Model != "sharp-free" {
		t.Errorf("failed model should be last, got %s", all[len(all)-1].Model)
	}
	// A cutoff still filters before ordering.
	if got := g.autoRouteCandidates(cat, 35); len(got) != 1 || got[0].Model != "sharp-free" {
		t.Fatalf("cutoff 35 = %+v", got)
	}
}

func TestAutoRouteFailover(t *testing.T) {
	g, _, _ := testGateway(t)

	busy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		io.WriteString(w, `{"error":{"message":"You've used today's free messages"}}`)
	}))
	defer busy.Close()
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[{"message":{"content":"served by `+fmt.Sprint(body["model"])+`"}}]}`)
	}))
	defer good.Close()

	uA := &upstream{name: "busy:1", addr: "127.0.0.1:1", url: mustURL(t, busy.URL),
		models: []string{"sharp-free"}, entries: map[string]json.RawMessage{}}
	uB := &upstream{name: "good:2", addr: "127.0.0.1:2", url: mustURL(t, good.URL),
		models: []string{"blunt-free"}, entries: map[string]json.RawMessage{}}
	snap, _, _ := buildIndex([]*upstream{uA, uB}, map[string]providerPref{}, nil)
	g.snap.Store(snap)

	ds := &aaDataset{Models: []aaModel{
		{Slug: "sharp-free", Name: "Sharp", Evaluations: map[string]*float64{"frontiercode-2-0": f(60), "terminalbench-4-0": f(60)}},
		{Slug: "blunt-free", Name: "Blunt", Evaluations: map[string]*float64{"frontiercode-2-0": f(30), "terminalbench-4-0": f(30)}},
	}}
	a := newAARanker(config{aaKey: "k"}, nil)
	a.cache.Dataset = ds
	g.aa = a
	g.store.setAutoRoute("coding", true, 0)

	raw := []byte(`{"model":"auto:coding","messages":[{"role":"user","content":"hi"}],"stream":false}`)
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	g.serveAutoInference(rec, req, bodyPeek{model: "auto:coding", raw: raw})

	if rec.Code != 200 {
		t.Fatalf("code = %d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "served by blunt-free") {
		t.Fatalf("body = %s", rec.Body.String())
	}
	// The quota-dead model is remembered as evidence for the next request.
	if pr := g.store.health()["sharp-free"]; pr.OK || pr.Status != 429 {
		t.Fatalf("failure not recorded: %+v", pr)
	}
	// And the next request starts at the healthy candidate.
	cands := g.autoRouteCandidates(mustCat(t, "coding"), 0)
	if len(cands) < 2 || cands[0].Model != "blunt-free" {
		t.Fatalf("candidate order after failure = %+v", cands)
	}

	// When every candidate fails the answer names what was tried.
	busy2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer busy2.Close()
	uB.url = mustURL(t, busy2.URL)
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	g.serveAutoInference(rec, req, bodyPeek{model: "auto:coding", raw: raw})
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("all-fail code = %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "sharp-free") {
		t.Fatalf("error should name tried models: %s", rec.Body.String())
	}
}

func mustCat(t *testing.T, key string) autoRouteCategory {
	t.Helper()
	cat, ok := autoRouteCategoryByKey(key)
	if !ok {
		t.Fatalf("category %q missing", key)
	}
	return cat
}

// Any higher-is-better board in the dataset is routable, not just the seven
// curated capability boards.
func TestAutoRouteAnyBoard(t *testing.T) {
	g, bot, _ := routeGateway(t)
	fp := "fedcba9876543210fedcba9876543210"
	cookies := loginOnce(t, g, bot, fp)

	rec := dashReq(g, http.MethodPut, "/dash/api/autoroutes", `{"category":"intelligence","enabled":true,"min_score":12}`, cookies, fp)
	if rec.Code != 200 {
		t.Fatalf("enable intelligence route: %d %s", rec.Code, rec.Body.String())
	}
	var put struct {
		Route autoRouteRow `json:"route"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &put); err != nil {
		t.Fatal(err)
	}
	if put.Route.Category != "intelligence" || put.Route.Board != "intelligence" || put.Route.ModelID != "auto:intelligence" {
		t.Fatalf("route = %+v", put.Route)
	}

	models := g.autoModels()
	found := false
	for _, raw := range models {
		var m struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatal(err)
		}
		if m.ID == "auto:intelligence" {
			found = true
		}
	}
	if !found {
		t.Fatalf("auto:intelligence missing from catalog: %s", models)
	}

	// A route for a board that does not exist is still rejected.
	if rec := dashReq(g, http.MethodPut, "/dash/api/autoroutes", `{"category":"nope-board","enabled":true}`, cookies, fp); rec.Code != 400 {
		t.Fatalf("unknown board accepted: %d", rec.Code)
	}
}

// Pausing keeps the cutoff and hides the model; forgetting removes the row.
func TestAutoRoutePauseAndForget(t *testing.T) {
	g, bot, _ := routeGateway(t)
	fp := "aaaabbbbccccddddeeeeffff00001111"
	cookies := loginOnce(t, g, bot, fp)

	if rec := dashReq(g, http.MethodPut, "/dash/api/autoroutes", `{"category":"coding","enabled":true,"min_score":30}`, cookies, fp); rec.Code != 200 {
		t.Fatalf("enable: %d %s", rec.Code, rec.Body.String())
	}
	rec := dashReq(g, http.MethodPut, "/dash/api/autoroutes", `{"category":"coding","enabled":false,"min_score":30}`, cookies, fp)
	if rec.Code != 200 {
		t.Fatalf("pause: %d %s", rec.Code, rec.Body.String())
	}
	var paused struct {
		Route autoRouteRow `json:"route"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &paused); err != nil {
		t.Fatal(err)
	}
	if paused.Route.Enabled || paused.Route.MinScore != 30 {
		t.Fatalf("paused route = %+v", paused.Route)
	}
	if models := g.autoModels(); len(models) != 0 {
		t.Fatalf("paused route still advertised: %s", models)
	}

	// Configured (paused) routes still come back to the page so it can resume.
	rec = dashReq(g, http.MethodGet, "/dash/api/autoroutes", "", cookies, fp)
	var list struct {
		Routes []autoRouteRow `json:"routes"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Routes) != 1 || list.Routes[0].Enabled {
		t.Fatalf("routes = %+v", list.Routes)
	}

	if rec := dashReq(g, http.MethodDelete, "/dash/api/autoroutes/coding", "", cookies, fp); rec.Code != 200 {
		t.Fatalf("forget: %d %s", rec.Code, rec.Body.String())
	}
	rec = dashReq(g, http.MethodGet, "/dash/api/autoroutes", "", cookies, fp)
	list.Routes = nil
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Routes) != 0 {
		t.Fatalf("forgotten route still listed: %+v", list.Routes)
	}
	if rec := dashReq(g, http.MethodDelete, "/dash/api/autoroutes/nope", "", cookies, fp); rec.Code != 400 {
		t.Fatalf("unknown delete accepted: %d", rec.Code)
	}
}

func autoRoutePost(t *testing.T, g *gateway) *httptest.ResponseRecorder {
	t.Helper()
	raw := []byte(`{"model":"auto:coding","messages":[{"role":"user","content":"hi"}],"stream":false}`)
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	g.serveAutoInference(rec, req, bodyPeek{model: "auto:coding", raw: raw})
	return rec
}

func autoRouteUpstream(t *testing.T, server *httptest.Server, name, model string) *upstream {
	t.Helper()
	return &upstream{name: name, addr: "127.0.0.1:1", url: mustURL(t, server.URL),
		models: []string{model}, entries: map[string]json.RawMessage{}}
}

func TestAutoRouteFailoverBeyondThreeCandidates(t *testing.T) {
	g, _, _ := testGateway(t)

	busy := func() *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusTooManyRequests)
			io.WriteString(w, `{"error":{"message":"quota"}}`)
		}))
	}
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		io.WriteString(w, `{"choices":[{"message":{"content":"served by `+fmt.Sprint(body["model"])+`"}}]}`)
	}))
	defer good.Close()

	models := []string{"m1", "m2", "m3", "m4"}
	var ups []*upstream
	var dsModels []aaModel
	var servers []*httptest.Server
	for i, m := range models {
		server := busy()
		servers = append(servers, server)
		if i == len(models)-1 {
			server.Close()
			server = good
			servers[len(servers)-1] = good
		}
		ups = append(ups, autoRouteUpstream(t, server, fmt.Sprintf("u%d", i), m))
		dsModels = append(dsModels, aaModel{Slug: m, Name: m, Evaluations: map[string]*float64{
			"frontiercode-2-0": f(float64(60 - i*10)), "terminalbench-4-0": f(float64(60 - i*10)),
		}})
	}
	for _, s := range servers {
		if s != good {
			defer s.Close()
		}
	}
	snap, _, _ := buildIndex(ups, map[string]providerPref{}, nil)
	snap.list = models
	g.snap.Store(snap)

	a := newAARanker(config{aaKey: "k"}, nil)
	a.cache.Dataset = &aaDataset{Models: dsModels}
	g.aa = a
	g.store.setAutoRoute("coding", true, 0)

	rec := autoRoutePost(t, g)
	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "served by m4") {
		t.Fatalf("body = %s", rec.Body.String())
	}
	for _, m := range models[:3] {
		if pr := g.store.health()[m]; pr.OK || pr.Status != http.StatusTooManyRequests {
			t.Fatalf("%s failure not recorded: %+v", m, pr)
		}
	}
}

func TestAutoRouteFallsBackBelowMinScore(t *testing.T) {
	g, _, _ := testGateway(t)

	busy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer busy.Close()
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		io.WriteString(w, `{"choices":[{"message":{"content":"served by `+fmt.Sprint(body["model"])+`"}}]}`)
	}))
	defer good.Close()

	uA := autoRouteUpstream(t, busy, "busy:1", "sharp-free")
	uB := autoRouteUpstream(t, good, "good:2", "blunt-free")
	snap, _, _ := buildIndex([]*upstream{uA, uB}, map[string]providerPref{}, nil)
	snap.list = []string{"sharp-free", "blunt-free"}
	g.snap.Store(snap)

	a := newAARanker(config{aaKey: "k"}, nil)
	a.cache.Dataset = &aaDataset{Models: []aaModel{
		{Slug: "sharp-free", Name: "Sharp", Evaluations: map[string]*float64{"frontiercode-2-0": f(60), "terminalbench-4-0": f(60)}},
		{Slug: "blunt-free", Name: "Blunt", Evaluations: map[string]*float64{"frontiercode-2-0": f(30), "terminalbench-4-0": f(30)}},
	}}
	g.aa = a
	g.store.setAutoRoute("coding", true, 35)

	rec := autoRoutePost(t, g)
	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "served by blunt-free") {
		t.Fatalf("body = %s", rec.Body.String())
	}
}

func TestAutoRouteFallsBackToUnscoredModel(t *testing.T) {
	g, _, _ := testGateway(t)
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		io.WriteString(w, `{"choices":[{"message":{"content":"served by `+fmt.Sprint(body["model"])+`"}}]}`)
	}))
	defer good.Close()
	u := autoRouteUpstream(t, good, "good:1", "unscored-free")
	snap, _, _ := buildIndex([]*upstream{u}, map[string]providerPref{}, nil)
	snap.list = []string{"unscored-free"}
	g.snap.Store(snap)

	a := newAARanker(config{aaKey: "k"}, nil)
	a.cache.Dataset = &aaDataset{}
	g.aa = a
	g.store.setAutoRoute("coding", true, 10)

	rec := autoRoutePost(t, g)
	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "served by unscored-free") {
		t.Fatalf("body = %s", rec.Body.String())
	}
}

func TestRouteFailureRecordable(t *testing.T) {
	cases := []struct {
		status int
		body   string
		want   bool
	}{
		{0, "", true},
		{429, "", true},
		{500, "", true},
		{404, "", true},
		{400, `{"error":{"message":"model not supported on this plan"}}`, true},
		{400, `{"error":{"message":"invalid temperature"}}`, false},
		{400, `{"error":{"message":"messages must not be empty"}}`, false},
	}
	for _, c := range cases {
		if got := routeFailureRecordable(c.status, c.body); got != c.want {
			t.Errorf("status %d body %q = %v, want %v", c.status, c.body, got, c.want)
		}
	}
}

// Hiding or unhiding a model re-indexes the catalog, and auto routes must
// resolve against the served catalog right away - a hidden model is never a
// target, and unhiding brings it back.
func TestAutoRouteFollowsModelHidden(t *testing.T) {
	g, _, _ := routeGateway(t)
	cat, ok := autoRouteCategoryByKey("coding")
	if !ok {
		t.Fatal("coding category missing")
	}
	pick, found := g.autoRouteTarget(cat, 0)
	if !found || pick.Model != "sharp-free" {
		t.Fatalf("baseline target = %+v found=%v", pick, found)
	}

	g.store.setModelHidden([]string{"sharp-free"}, true)
	g.reindex()
	pick, found = g.autoRouteTarget(cat, 0)
	if !found || pick.Model != "blunt-free" {
		t.Fatalf("target after hide = %+v found=%v, want blunt-free", pick, found)
	}

	g.store.setModelHidden([]string{"sharp-free"}, false)
	g.reindex()
	pick, found = g.autoRouteTarget(cat, 0)
	if !found || pick.Model != "sharp-free" {
		t.Fatalf("target after unhide = %+v found=%v, want sharp-free", pick, found)
	}
}

// The real dashboard path: hiding a model through the Models API must change
// the auto-route target reported by the Routing API on the next read.
func TestDashModelHideUpdatesRoutingPayload(t *testing.T) {
	g, bot, _ := routeGateway(t)
	g.store.setAutoRoute("coding", true, 30)
	fp := "0123456789abcdef0123456789abcdef"
	cookies := loginOnce(t, g, bot, fp)

	targetFor := func() string {
		rec := dashReq(g, http.MethodGet, "/dash/api/routing", "", cookies, fp)
		if rec.Code != 200 {
			t.Fatalf("routing: %d %s", rec.Code, rec.Body.String())
		}
		var payload struct {
			Routes []struct {
				Category string `json:"category"`
				Target   string `json:"target"`
			} `json:"routes"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatal(err)
		}
		for _, r := range payload.Routes {
			if r.Category == "coding" {
				return r.Target
			}
		}
		t.Fatal("coding route missing from payload")
		return ""
	}

	if got := targetFor(); got != "sharp-free" {
		t.Fatalf("baseline target = %q", got)
	}
	rec := dashReq(g, http.MethodPut, "/dash/api/models", `{"models":["sharp-free"],"hidden":true}`, cookies, fp)
	if rec.Code != 200 {
		t.Fatalf("hide: %d %s", rec.Code, rec.Body.String())
	}
	if got := targetFor(); got != "blunt-free" {
		t.Fatalf("target after hide = %q, want blunt-free", got)
	}
	rec = dashReq(g, http.MethodPut, "/dash/api/models", `{"models":["sharp-free"],"hidden":false}`, cookies, fp)
	if rec.Code != 200 {
		t.Fatalf("unhide: %d %s", rec.Code, rec.Body.String())
	}
	if got := targetFor(); got != "sharp-free" {
		t.Fatalf("target after unhide = %q, want sharp-free", got)
	}
}
