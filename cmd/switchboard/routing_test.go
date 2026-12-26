package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Provider-controlled catalog ids with whitespace/control characters must be
// rejected at ingestion so they cannot forge log/audit lines downstream.
func TestFetchCatalogRejectsControlCharIDs(t *testing.T) {
	g, _, _ := testGateway(t)
	g.client = http.DefaultClient
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"data":[{"id":"good-1"},{"id":"evil\nforged line"},{"id":"bad\rid"},{"id":"with space"},{"id":"tab\tid"}]}`)
	}))
	defer srv.Close()

	up := &upstream{url: mustURL(t, srv.URL), timeout: 5 * time.Second}
	cat, err := g.fetchCatalog(up)
	if err != nil {
		t.Fatalf("fetchCatalog: %v", err)
	}
	if len(cat.ids) != 1 || cat.ids[0] != "good-1" {
		t.Fatalf("ids = %v, want [good-1]", cat.ids)
	}
	if validCatalogID("a/b:c@d+e") != true || validCatalogID("a b") != false {
		t.Fatal("validCatalogID sanity check failed")
	}
}

func TestClassifyFailure(t *testing.T) {
	cases := []struct {
		status int
		body   string
		want   failClass
	}{
		{429, "quota", failQuota},
		{402, "payment required", failQuota},
		{401, "bad key", failAuth},
		{403, "plan does not include model x", failAuth},
		{404, "model not found", failModelGone},
		{410, "gone", failModelGone},
		{408, "", failTransient},
		{500, "boom", failTransient},
		{502, "", failTransient},
		{0, "dial refused", failTransient},
		{400, `{"error":{"message":"model not supported on this plan"}}`, failModelGone},
		{400, `{"error":{"message":"invalid temperature"}}`, failTerminal},
		{422, `{"error":{"message":"messages must not be empty"}}`, failTerminal},
		{301, "", failTerminal},
	}
	for _, c := range cases {
		if got := classifyFailure(c.status, c.body, 0); got != c.want {
			t.Errorf("classify(%d, %q) = %s, want %s", c.status, c.body, got, c.want)
		}
	}
}

func TestParseRetryAfter(t *testing.T) {
	now := time.Date(2026, 11, 3, 12, 0, 0, 0, time.UTC)
	if d := parseRetryAfter("90", now); d != 90*time.Second {
		t.Errorf("seconds = %v", d)
	}
	if d := parseRetryAfter(now.Add(2*time.Minute).Format(http.TimeFormat), now); d != 2*time.Minute {
		t.Errorf("date = %v", d)
	}
	if d := parseRetryAfter(now.Add(-time.Minute).Format(http.TimeFormat), now); d != 0 {
		t.Errorf("past date = %v, want 0", d)
	}
	if d := parseRetryAfter("soon", now); d != 0 {
		t.Errorf("garbage = %v, want 0", d)
	}
}

func TestCooldownFor(t *testing.T) {
	// Retry-After is a floor: it wins when longer than the streak backoff,
	// and the backoff wins once the streak escalates past it.
	if d := cooldownFor(failQuota, 42*time.Second, 1); d != 42*time.Second {
		t.Errorf("retry-after floor should win at streak 1, got %v", d)
	}
	if d := cooldownFor(failQuota, 42*time.Second, 5); d != 8*time.Minute {
		t.Errorf("backoff should win at streak 5, got %v", d)
	}
	if d := cooldownFor(failTransient, 90*time.Second, 1); d != 90*time.Second {
		t.Errorf("transient retry-after should win at streak 1, got %v", d)
	}
	if d := cooldownFor(failQuota, 72*time.Hour, 1); d != 24*time.Hour {
		t.Errorf("retry-after cap = %v", d)
	}
	if d := cooldownFor(failTransient, 0, 1); d != 10*time.Second {
		t.Errorf("transient streak1 = %v", d)
	}
	if d := cooldownFor(failTransient, 0, 3); d != 40*time.Second {
		t.Errorf("transient streak3 = %v", d)
	}
	if d := cooldownFor(failTransient, 0, 99); d != 5*time.Minute {
		t.Errorf("transient cap = %v", d)
	}
	if d := cooldownFor(failAuth, 0, 1); d != 5*time.Minute {
		t.Errorf("auth streak1 = %v", d)
	}
}

func TestBuildIndexByID(t *testing.T) {
	uA := &upstream{name: "a:1", addr: "127.0.0.1:1", models: []string{"m", "only-a"}, entries: map[string]json.RawMessage{}}
	uB := &upstream{name: "b:2", addr: "127.0.0.1:2", models: []string{"m"}, entries: map[string]json.RawMessage{}}
	snap, _, _ := buildIndex([]*upstream{uA, uB}, map[string]providerPref{}, nil)
	ups := snap.providersFor("m")
	if len(ups) != 2 || ups[0] != uA || ups[1] != uB {
		t.Fatalf("byID order = %v", ups)
	}
	if snap.models["m"] != uA {
		t.Fatal("winner should stay the first provider")
	}
	// A hidden provider drops out of byID entirely.
	snap, _, _ = buildIndex([]*upstream{uA, uB}, map[string]providerPref{"127.0.0.1:2": {Hidden: true}}, nil)
	if ups := snap.providersFor("m"); len(ups) != 1 || ups[0] != uA {
		t.Fatalf("hidden provider in byID: %v", ups)
	}
}

func routingUpstream(t *testing.T, server *httptest.Server, name, addr, model string) *upstream {
	t.Helper()
	return &upstream{name: name, addr: addr, url: mustURL(t, server.URL),
		models: []string{model}, entries: map[string]json.RawMessage{}}
}

func explicitPost(t *testing.T, g *gateway, model string, stream bool) *httptest.ResponseRecorder {
	t.Helper()
	raw := []byte(`{"model":"` + model + `","messages":[{"role":"user","content":"hi"}],"stream":` + map[bool]string{true: "true", false: "false"}[stream] + `}`)
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	g.serveInference(rec, req, time.Now())
	return rec
}

func TestExplicitSameIDFailover(t *testing.T) {
	g, _, _ := testGateway(t)

	busy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "120")
		w.WriteHeader(http.StatusTooManyRequests)
		io.WriteString(w, `{"error":{"message":"quota exhausted"}}`)
	}))
	defer busy.Close()
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[{"message":{"content":"served"}}]}`)
	}))
	defer good.Close()

	uA := routingUpstream(t, busy, "busy:1", "127.0.0.1:1", "m")
	uB := routingUpstream(t, good, "good:2", "127.0.0.1:2", "m")
	snap, _, _ := buildIndex([]*upstream{uA, uB}, map[string]providerPref{}, nil)
	g.snap.Store(snap)

	rec := explicitPost(t, g, "m", false)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "served") {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
	// Stored health is per provider+model.
	if pr, ok := g.store.healthFor("m", "127.0.0.1:2"); !ok || !pr.OK || pr.Checks != 1 {
		t.Fatalf("good health evidence = %+v ok=%v", pr, ok)
	}
	if pr, ok := g.store.healthFor("m", "127.0.0.1:1"); !ok || pr.OK || pr.Status != http.StatusTooManyRequests {
		t.Fatalf("busy health evidence = %+v ok=%v", pr, ok)
	}
	health := g.router.snapshot()
	if h := health[routeKey("127.0.0.1:1", "m")]; h.FailStreak != 1 || h.CooldownUntil.IsZero() {
		t.Fatalf("busy health = %+v", h)
	}
	if h := health[routeKey("127.0.0.1:2", "m")]; h.Successes != 1 {
		t.Fatalf("good health = %+v", h)
	}
	// The next request starts at the healthy provider.
	cands := g.explicitCandidates("m", snap)
	if len(cands) != 2 || cands[0].Up != uB {
		t.Fatalf("next order = %+v", cands)
	}
}

func TestExplicitTerminalPassthrough(t *testing.T) {
	g, _, _ := testGateway(t)
	var goodHits atomic.Int32
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"error":{"message":"invalid temperature"}}`)
	}))
	defer bad.Close()
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		goodHits.Add(1)
		io.WriteString(w, `{"choices":[{"message":{"content":"served"}}]}`)
	}))
	defer good.Close()

	uA := routingUpstream(t, bad, "bad:1", "127.0.0.1:1", "m")
	uB := routingUpstream(t, good, "good:2", "127.0.0.1:2", "m")
	snap, _, _ := buildIndex([]*upstream{uA, uB}, map[string]providerPref{}, nil)
	g.snap.Store(snap)

	rec := explicitPost(t, g, "m", false)
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "invalid temperature") {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
	if goodHits.Load() != 0 {
		t.Fatal("terminal error must not fail over")
	}
	if h, ok := g.router.snapshot()[routeKey("127.0.0.1:1", "m")]; ok && h.Failures != 0 {
		t.Fatalf("terminal error recorded as health failure: %+v", h)
	}
}

func TestExplicitExhaustedNamesOptions(t *testing.T) {
	g, _, _ := testGateway(t)
	busy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer busy.Close()
	uA := routingUpstream(t, busy, "one:1", "127.0.0.1:1", "m")
	uB := routingUpstream(t, busy, "two:2", "127.0.0.1:2", "m")
	snap, _, _ := buildIndex([]*upstream{uA, uB}, map[string]providerPref{}, nil)
	g.snap.Store(snap)

	rec := explicitPost(t, g, "m", false)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "one:1") || !strings.Contains(rec.Body.String(), "two:2") {
		t.Fatalf("error should name tried providers: %s", rec.Body.String())
	}
}

func TestTransportErrorNotMislabelledAsTimeout(t *testing.T) {
	g, _, _ := testGateway(t)
	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	deadURL := dead.URL
	dead.Close()
	u := &upstream{name: "dead:1", addr: "127.0.0.1:1", url: mustURL(t, deadURL),
		models: []string{"m"}, entries: map[string]json.RawMessage{}}
	snap, _, _ := buildIndex([]*upstream{u}, map[string]providerPref{}, nil)
	g.snap.Store(snap)

	rec := explicitPost(t, g, "m", false)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "first-token timeout") {
		t.Fatalf("transport error mislabelled as timeout: %s", rec.Body.String())
	}
}

func TestStreamFailoverBeforeFirstToken(t *testing.T) {
	g, _, _ := testGateway(t)

	// First provider: 200 + an empty-delta heartbeat, then EOF. No content.
	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: {\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":null}]}\n\n")
	}))
	defer dead.Close()
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\n")
		io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer good.Close()

	uA := routingUpstream(t, dead, "dead:1", "127.0.0.1:1", "m")
	uB := routingUpstream(t, good, "good:2", "127.0.0.1:2", "m")
	snap, _, _ := buildIndex([]*upstream{uA, uB}, map[string]providerPref{}, nil)
	g.snap.Store(snap)

	rec := explicitPost(t, g, "m", true)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "\"hi\"") {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
}

// A chat-completions stream whose only output is tool_calls deltas is live
// output: it must be served, not failed at EOF as an empty stream.
func TestStreamToolCallOnlyServed(t *testing.T) {
	g, _, _ := testGateway(t)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\"},\"finish_reason\":null}]}\n\n")
		io.WriteString(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_1\",\"type\":\"function\",\"function\":{\"name\":\"ping\",\"arguments\":\"\"}}]},\"finish_reason\":null}]}\n\n")
		io.WriteString(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"tool_calls\":[{\"index\":0,\"function\":{\"arguments\":\"{\\\"host\\\":\\\"example.com\\\"}\"}}]},\"finish_reason\":\"tool_calls\"}]}\n\n")
		io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer up.Close()
	u := routingUpstream(t, up, "u:1", "127.0.0.1:7", "m")
	snap, _, _ := buildIndex([]*upstream{u}, map[string]providerPref{}, nil)
	g.snap.Store(snap)

	rec := explicitPost(t, g, "m", true)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "tool_calls") {
		t.Fatalf("tool-call stream must be served: code=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestStreamFirstTokenTimeoutFailover(t *testing.T) {
	g, _, _ := testGateway(t)
	g.store.setRoutingPolicy(routingPolicy{Enabled: true, FirstTokenTimeoutMS: 200})

	hang := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		io.WriteString(w, ": ping\n\n")
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		<-r.Context().Done()
	}))
	defer hang.Close()
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\n")
	}))
	defer good.Close()

	uA := routingUpstream(t, hang, "hang:1", "127.0.0.1:1", "m")
	uB := routingUpstream(t, good, "good:2", "127.0.0.1:2", "m")
	snap, _, _ := buildIndex([]*upstream{uA, uB}, map[string]providerPref{}, nil)
	g.snap.Store(snap)

	start := time.Now()
	rec := explicitPost(t, g, "m", true)
	if time.Since(start) > 5*time.Second {
		t.Fatalf("failover took %v; first-token timeout not enforced", time.Since(start))
	}
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "\"hi\"") {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestSSEMeaningful(t *testing.T) {
	cases := []struct {
		chunk string
		want  bool
	}{
		{": ping\n\n", false},
		{"data: [DONE]\n\n", false},
		{"data: {\"choices\":[{\"delta\":{}}]}\n\n", false},
		{"data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\n", true},
		{"data: {\"choices\":[{\"text\":\"hi\"}]}\n\n", true},
		// Tool-call-only streams (a model answering with a function call and
		// no text) are real output: OpenCode tool loops send tools and the
		// model often replies with only tool_calls deltas.
		{"data: {\"choices\":[{\"delta\":{\"role\":\"assistant\"},\"finish_reason\":null}]}\n\n", false},
		{"data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_1\",\"type\":\"function\",\"function\":{\"name\":\"ping\",\"arguments\":\"\"}}]}}]}\n\n", true},
		{"data: {\"choices\":[{\"delta\":{\"tool_calls\":[]}}]}\n\n", false},
		{"data: {\"choices\":[{\"delta\":{\"function_call\":{\"name\":\"ping\",\"arguments\":\"\"}}}]}\n\n", true},
		{"data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"thinking\"}}]}\n\n", true},
		{"data: {\"choices\":[{\"delta\":{\"reasoning\":\"thinking\"}}]}\n\n", true},
		// Responses API lifecycle metadata carries a `reasoning` config
		// object (effort/summary) — that is NOT output and must not commit
		// the first-token guard early.
		{"data: {\"type\":\"response.created\",\"response\":{\"output\":[],\"reasoning\":{\"effort\":null,\"summary\":null}}}\n\n", false},
		{"data: {\"type\":\"response.created\",\"response\":{\"output\":[],\"reasoning\":{\"effort\":\"medium\",\"summary\":\"auto\"}}}\n\n", false},
		{"data: {\"type\":\"response.output_text.delta\",\"delta\":\"hi\"}\n\n", true},
		{"data: {\"type\":\"response.created\",\"response\":{\"output\":[]}}\n\n", false},
		{"data: {\"type\":\"response.completed\",\"response\":{\"output\":[{\"content\":[{\"text\":\"hi\"}]}]}}\n\n", true},
	}
	for _, c := range cases {
		if got := sseMeaningful([]byte(c.chunk)); got != c.want {
			t.Errorf("sseMeaningful(%q) = %v, want %v", c.chunk, got, c.want)
		}
	}
}

// Regression: health must travel with its candidate through the sort.
// With >=5 candidates and shuffled input, comparing via parallel slices
// indexed by position corrupts the order after the first swap.
func TestSortCandidatesPermutation(t *testing.T) {
	g, _, _ := testGateway(t)
	mk := func(i int, model string) routeCandidate {
		addr := "127.0.0.1:" + string(rune('a'+i)) + model
		_ = addr
		return routeCandidate{Model: model, ProviderIdx: i,
			Up: &upstream{name: model + ":p", addr: "127.0.0.1:18" + string(rune('0'+i))}}
	}
	// Input deliberately reversed/scattered.
	cands := []routeCandidate{mk(5, "m6"), mk(4, "m5"), mk(3, "m4"), mk(2, "m3"), mk(1, "m2"), mk(0, "m1")}
	byModel := map[string]routeCandidate{}
	for _, c := range cands {
		byModel[c.Model] = c
	}
	// m3: proven fast; m1: proven slow; m2: health-healthy; m4: unproven;
	// m5: health-failed; m6: router failure -> cooled.
	for i := 0; i < 3; i++ {
		g.router.observeSuccess(byModel["m1"].Up.addr, "m1", 5000)
		g.router.observeSuccess(byModel["m3"].Up.addr, "m3", 100)
	}
	g.store.setHealth("m2", healthRecord{At: time.Now(), OK: true, MS: 9000, Checks: 1})
	g.store.setHealth("m5", healthRecord{At: time.Now(), Status: 500, Error: "boom"})
	g.router.observeFailure(byModel["m6"].Up.addr, "m6", 429, "quota", failQuota, 0)

	g.sortCandidates(cands, g.healthMap(), &snapshot{})

	var order []string
	for _, c := range cands {
		order = append(order, c.Model)
	}
	want := []string{"m3", "m1", "m2", "m4", "m5", "m6"}
	if strings.Join(order, ",") != strings.Join(want, ",") {
		t.Fatalf("order = %v, want %v", order, want)
	}
	// Reasons travel with their candidate too.
	if !strings.Contains(cands[5].Reason, "cooldown") {
		t.Fatalf("last candidate reason = %q, want cooldown", cands[5].Reason)
	}
	if strings.Contains(cands[0].Reason, "cooldown") {
		t.Fatalf("first candidate carries wrong reason: %q", cands[0].Reason)
	}
}

// Auto routes prefer smarter models first: within a tier, score decides
// unless a candidate is cooled or recently failed. An unproven smart model
// beats a health-proven mediocre one; a failed health sinks a smart model
// below both; cooldown sinks everything.
func TestSortRouteEntriesSmartFirst(t *testing.T) {
	g, _, _ := testGateway(t)
	mkUp := func(port, model string) *upstream {
		return &upstream{name: model + ":p", addr: "127.0.0.1:" + port,
			models: []string{model}, entries: map[string]json.RawMessage{}}
	}
	ups := []*upstream{
		mkUp("19101", "smart-unproven"), mkUp("19102", "mediocre-healthy"),
		mkUp("19103", "failed-smart"), mkUp("19104", "cooled-smart"),
	}
	snap, _, _ := buildIndex(ups, map[string]providerPref{}, nil)
	g.snap.Store(snap)

	// mediocre-healthy: passing health. failed-smart: failing health.
	// smart-unproven: no evidence at all. cooled-smart: router quota failure.
	g.store.setHealth("mediocre-healthy", healthRecord{At: time.Now(), OK: true, MS: 100, Checks: 3})
	g.store.setHealth("failed-smart", healthRecord{At: time.Now(), Status: 500, Error: "boom"})
	g.router.observeFailure("127.0.0.1:19104", "cooled-smart", 429, "quota", failQuota, 0)

	entries := []boardEntry{
		{Model: "mediocre-healthy", Score: 40},
		{Model: "cooled-smart", Score: 99},
		{Model: "failed-smart", Score: 95},
		{Model: "smart-unproven", Score: 90},
	}
	sortRouteEntries(g, entries)

	var order []string
	for _, e := range entries {
		order = append(order, e.Model)
	}
	want := []string{"smart-unproven", "mediocre-healthy", "failed-smart", "cooled-smart"}
	if strings.Join(order, ",") != strings.Join(want, ",") {
		t.Fatalf("order = %v, want %v", order, want)
	}
}

// Candidate rows show the operator's provider label when one is set.
func TestCandidateRowsShowProviderLabel(t *testing.T) {
	g, _, _ := testGateway(t)
	u := &upstream{name: "raw-name", addr: "127.0.0.1:18900", port: 18900,
		models: []string{"m"}, entries: map[string]json.RawMessage{}}
	snap, _, _ := buildIndex([]*upstream{u}, map[string]providerPref{}, nil)
	g.snap.Store(snap)
	g.store.setProviderLabels(map[string]string{"127.0.0.1:18900": "My Pool"})

	rows := g.candidateRows([]routeCandidate{{Model: "m", Up: u}})
	if len(rows) != 1 || rows[0]["provider"] != "My Pool" || rows[0]["addr"] != "127.0.0.1:18900" {
		t.Fatalf("rows = %+v, want provider=My Pool addr=127.0.0.1:18900", rows)
	}
	if got := g.providerLabelName(u); got != "My Pool" {
		t.Fatalf("providerLabelName = %q, want My Pool", got)
	}
}

// A health record tagged with one provider must not sink (or bless) a
// sibling provider's candidate for the same model.
func TestHealthFromTaggedHealthGate(t *testing.T) {
	health := map[string]healthRecord{
		"m": {OK: false, Status: 500, Error: "boom", Addr: "127.0.0.1:1"},
	}
	h, rec := healthFrom(map[string]candHealth{}, "127.0.0.1:2", "m", health)
	if rec != nil || h.FailStreak != 0 {
		t.Fatalf("sibling got tagged failure: rec=%+v h=%+v", rec, h)
	}
	h, rec = healthFrom(map[string]candHealth{}, "127.0.0.1:1", "m", health)
	if rec == nil || h.FailStreak != 1 {
		t.Fatalf("owner provider missed its record: rec=%+v h=%+v", rec, h)
	}
	// Legacy untagged records still apply everywhere.
	health["m"] = healthRecord{OK: false, Status: 500}
	if h, rec := healthFrom(map[string]candHealth{}, "127.0.0.1:2", "m", health); rec == nil || h.FailStreak != 1 {
		t.Fatalf("legacy untagged record should apply: rec=%+v h=%+v", rec, h)
	}
}

// Model-level health is the best provider's: a cooled winner must not sink
// a model whose sibling provider is healthy.
func TestBestModelHealthSibling(t *testing.T) {
	g, _, _ := testGateway(t)
	winner := &upstream{name: "w", addr: "127.0.0.1:19101", models: []string{"m"}, entries: map[string]json.RawMessage{}}
	sibling := &upstream{name: "s", addr: "127.0.0.1:19102", models: []string{"m"}, entries: map[string]json.RawMessage{}}
	snap, _, _ := buildIndex([]*upstream{winner, sibling}, map[string]providerPref{}, nil)
	g.snap.Store(snap)

	g.router.observeFailure(winner.addr, "m", 429, "quota", failQuota, 0)
	for i := 0; i < 3; i++ {
		g.router.observeSuccess(sibling.addr, "m", 100)
	}
	h, _, _ := bestModelHealth(g, snap, "m", g.router.snapshot(), g.healthMap(), time.Now())
	if h.cooled(time.Now()) || h.Successes == 0 {
		t.Fatalf("best health = %+v, want sibling's healthy record", h)
	}
}

// Probing fails over across providers: a dead winner copy must not fail the
// check (or hide the model) when a sibling copy answers.
func TestHealthAnyProviderFailover(t *testing.T) {
	g, _, _ := testGateway(t)
	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
		io.WriteString(w, `{"error":{"message":"boom"}}`)
	}))
	defer dead.Close()
	live := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"choices":[{"message":{"content":"hi"}}]}`)
	}))
	defer live.Close()

	mk := func(name, srv string) *upstream {
		u := &upstream{name: name, addr: name, url: mustURL(t, srv),
			models: []string{"m"}, entries: map[string]json.RawMessage{}}
		return u
	}
	uDead := mk("127.0.0.1:19201", dead.URL)
	uLive := mk("127.0.0.1:19202", live.URL)
	snap, _, _ := buildIndex([]*upstream{uDead, uLive}, map[string]providerPref{}, nil)
	g.snap.Store(snap)

	rec := g.checkAnyProvider(context.Background(), "m", false)
	if !rec.OK || rec.Addr != uLive.addr {
		t.Fatalf("rec = %+v, want OK from live sibling %s", rec, uLive.addr)
	}
	// noteHealthOutcome feeds the answering provider's learned health.
	g.noteHealthOutcome("m", rec)
	h, _ := healthFrom(g.router.snapshot(), uLive.addr, "m", nil)
	if h.Successes != 1 {
		t.Fatalf("learned successes after health = %d, want 1", h.Successes)
	}
}

// A pinned per-provider sweep must never auto-hide a model: its failure
// describes one provider's copy only, even when a sibling copy is healthy.
func TestPinnedSweepDoesNotAutoHide(t *testing.T) {
	g, _, _ := testGateway(t)
	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
		io.WriteString(w, `{"error":{"message":"boom"}}`)
	}))
	defer dead.Close()
	live := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"choices":[{"message":{"content":"hi"}}]}`)
	}))
	defer live.Close()
	mk := func(addr, srv string) *upstream {
		return &upstream{name: addr, addr: addr, url: mustURL(t, srv),
			models: []string{"m"}, entries: map[string]json.RawMessage{}}
	}
	uDead := mk("127.0.0.1:19301", dead.URL)
	uLive := mk("127.0.0.1:19302", live.URL)
	snap, _, _ := buildIndex([]*upstream{uDead, uLive}, map[string]providerPref{}, nil)
	g.snap.Store(snap)

	if !g.checker.startProviderHealth(uDead.addr, []string{"m"}) {
		t.Fatal("pinned sweep did not start")
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		running, _, _, _, _ := g.checker.busy()
		if !running {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("pinned sweep never finished")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if reason := g.store.hideReason("m"); reason != "" {
		t.Fatalf("pinned dead-copy failure hid the model (reason=%q), want served", reason)
	}
	rec := g.store.health()["m"]
	if rec.OK || rec.Addr != uDead.addr {
		t.Fatalf("health rec = %+v, want failed rec tagged %s", rec, uDead.addr)
	}
}

// A 402 quota health outcome cools the (provider, model) candidate in
// learned health, even though quota never auto-hides.
func TestNoteHealthOutcome402Cools(t *testing.T) {
	g, _, _ := testGateway(t)
	g.noteHealthOutcome("m", healthRecord{OK: false, Status: 402, Error: "HTTP 402: payment required", Addr: "127.0.0.1:19401"})
	h, _ := healthFrom(g.router.snapshot(), "127.0.0.1:19401", "m", nil)
	if !h.cooled(time.Now()) {
		t.Fatalf("402 health did not cool candidate: %+v", h)
	}
}

// Prune safety: a cycle missing a previously-seen provider (or with it
// suddenly model-empty) must not prune evidence.
func TestPruneCompleteGuard(t *testing.T) {
	mk := func(addr string, models ...string) *upstream {
		return &upstream{name: addr, addr: addr, models: models}
	}
	prev := &snapshot{all: []*upstream{mk("a:1", "m"), mk("b:2", "n")}}
	same := &snapshot{all: []*upstream{mk("a:1", "m"), mk("b:2", "n")}}
	missing := &snapshot{all: []*upstream{mk("a:1", "m")}}
	emptied := &snapshot{all: []*upstream{mk("a:1", "m"), mk("b:2")}}
	if !pruneComplete(prev, same) {
		t.Fatal("identical cycle should prune")
	}
	if pruneComplete(prev, missing) {
		t.Fatal("missing provider cycle must not prune")
	}
	if pruneComplete(prev, emptied) {
		t.Fatal("suddenly-empty provider cycle must not prune")
	}
	if pruneComplete(nil, same) {
		t.Fatal("first index must not prune")
	}
	if pruneComplete(&snapshot{}, same) {
		t.Fatal("empty previous snapshot (boot) must not prune")
	}
}

// A buffered (non-stream) response whose body completes after the
// first-token budget must still succeed: headers are the commit point, the
// timer must not become a total-duration deadline.
func TestBufferedSlowBodyNotCancelledByFirstTokenTimer(t *testing.T) {
	g, _, _ := testGateway(t)
	g.store.setRoutingPolicy(routingPolicy{Enabled: true, FirstTokenTimeoutMS: 150})

	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		io.WriteString(w, `{"choices":[{"message":{"content":"hel`)
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		time.Sleep(400 * time.Millisecond)
		io.WriteString(w, `lo"}}]}`)
	}))
	defer slow.Close()

	u := routingUpstream(t, slow, "slow:1", "127.0.0.1:1", "m")
	snap, _, _ := buildIndex([]*upstream{u}, map[string]providerPref{}, nil)
	g.snap.Store(snap)

	rec := explicitPost(t, g, "m", false)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "hello") {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestCandidateOrderingCooldownAndLatency(t *testing.T) {
	g, _, _ := testGateway(t)
	uA := &upstream{name: "a:1", addr: "127.0.0.1:1", models: []string{"m"}, entries: map[string]json.RawMessage{}}
	uB := &upstream{name: "b:2", addr: "127.0.0.1:2", models: []string{"m"}, entries: map[string]json.RawMessage{}}
	snap, _, _ := buildIndex([]*upstream{uA, uB}, map[string]providerPref{}, nil)
	g.snap.Store(snap)

	// A cools down after a quota failure; B (unproven) should lead.
	g.router.observeFailure(uA.addr, "m", 429, "quota", failQuota, 0)
	cands := g.explicitCandidates("m", snap)
	if cands[0].Up != uB {
		t.Fatalf("cooled provider still first: %+v", cands[0])
	}
	if !strings.Contains(cands[1].Reason, "cooldown") {
		t.Fatalf("cooled candidate's reason should say so, got %q", cands[1].Reason)
	}
	if strings.Contains(cands[0].Reason, "cooldown") {
		t.Fatalf("reason crossed onto the wrong candidate: %q", cands[0].Reason)
	}

	// Fresh router: both proven, B much faster -> B leads despite order.
	g.router = newRouteHealthMap()
	for i := 0; i < 3; i++ {
		g.router.observeSuccess(uA.addr, "m", 2000)
		g.router.observeSuccess(uB.addr, "m", 100)
	}
	cands = g.explicitCandidates("m", snap)
	if cands[0].Up != uB {
		t.Fatalf("faster provider should lead, got %+v", cands[0])
	}
}

func TestRoutingAPI(t *testing.T) {
	g, bot, _ := testGateway(t)
	fp := "0123456789abcdef0123456789abcdef"
	cookies := loginOnce(t, g, bot, fp)

	u := &upstream{name: "a:1", addr: "127.0.0.1:1", models: []string{"m"}, entries: map[string]json.RawMessage{}}
	snap, _, _ := buildIndex([]*upstream{u}, map[string]providerPref{}, nil)
	g.snap.Store(snap)

	if rec := dashReq(g, http.MethodGet, "/dash/api/routing", "", nil, fp); rec.Code != 401 {
		t.Fatalf("unauth: %d", rec.Code)
	}
	rec := dashReq(g, http.MethodGet, "/dash/api/routing", "", cookies, fp)
	if rec.Code != 200 {
		t.Fatalf("get: %d %s", rec.Code, rec.Body.String())
	}
	var got struct {
		Policy struct {
			Enabled bool `json:"enabled"`
		} `json:"policy"`
		Candidates []map[string]any `json:"candidates"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if !got.Policy.Enabled || len(got.Candidates) != 1 {
		t.Fatalf("routing = %+v", got)
	}

	if rec := dashReq(g, http.MethodPut, "/dash/api/routing", `{"max_attempts":9999}`, cookies, fp); rec.Code != 400 {
		t.Fatalf("range check: %d %s", rec.Code, rec.Body.String())
	}
	rec = dashReq(g, http.MethodPut, "/dash/api/routing", `{"max_attempts":3,"first_token_timeout_ms":5000}`, cookies, fp)
	if rec.Code != 200 {
		t.Fatalf("put: %d %s", rec.Code, rec.Body.String())
	}
	var put struct {
		Policy struct {
			MaxAttempts         int    `json:"max_attempts"`
			FirstTokenTimeoutMS int64  `json:"first_token_timeout_ms"`
			Source              string `json:"source"`
		} `json:"policy"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &put); err != nil {
		t.Fatal(err)
	}
	if put.Policy.MaxAttempts != 3 || put.Policy.FirstTokenTimeoutMS != 5000 || put.Policy.Source != "dashboard" {
		t.Fatalf("put policy = %+v", put.Policy)
	}
	if p := g.effectiveRoutingPolicy(); p.MaxAttempts != 3 {
		t.Fatalf("effective policy not saved: %+v", p)
	}

	// The Events page panel reads failover events from the lightweight
	// endpoint: auth required, events array (possibly empty) always present.
	if rec := dashReq(g, http.MethodGet, "/dash/api/routing/events", "", nil, fp); rec.Code != 401 {
		t.Fatalf("events unauth: %d", rec.Code)
	}
	rec = dashReq(g, http.MethodGet, "/dash/api/routing/events", "", cookies, fp)
	if rec.Code != 200 {
		t.Fatalf("events get: %d %s", rec.Code, rec.Body.String())
	}
	var ev struct {
		Events []routeEvent `json:"events"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &ev); err != nil {
		t.Fatalf("decode events: %v (%s)", err, rec.Body.String())
	}
	if ev.Events == nil {
		t.Fatalf("events must be [], not null: %s", rec.Body.String())
	}
}
