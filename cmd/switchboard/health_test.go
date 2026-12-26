package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// The per-provider Health button must work even when scheduled checks are off
// for that provider, while still skipping manually hidden models.
func TestDashHealthProviderOverride(t *testing.T) {
	g, bot, _ := testGateway(t)
	fp := "0123456789abcdef0123456789abcdef"
	cookies := loginOnce(t, g, bot, fp)

	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"hi"}}]}`)
	}))
	defer good.Close()

	u := &upstream{name: "local:2455", addr: "127.0.0.1:2455", url: mustURL(t, good.URL),
		models:  []string{"alpha-free", "beta-free", "hidden-free"},
		entries: map[string]json.RawMessage{}}
	snap, _, _ := buildIndex([]*upstream{u}, map[string]providerPref{}, nil)
	g.snap.Store(snap)

	// Scheduled checks off + one manual hide.
	g.store.setProviderPrefsAll([]string{u.addr}, nil, []string{u.addr})
	g.store.setModelHidden([]string{"hidden-free"}, true)

	if got := g.providerHealthIDs(u.addr); len(got) != 2 || got[0] != "alpha-free" || got[1] != "beta-free" {
		t.Fatalf("providerHealthIDs = %v, want [alpha-free beta-free]", got)
	}
	// Bulk health-all still honours checks-off (nothing served is healthable).
	if got := g.healthAllIDs(); len(got) != 0 {
		t.Fatalf("healthAllIDs with checks off = %v, want none", got)
	}

	rec := dashReq(g, http.MethodPost, "/dash/api/health", `{"provider":"127.0.0.1:2455"}`, cookies, fp)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("provider health: %d %s", rec.Code, rec.Body.String())
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		running, _, _, _, _ := g.checker.busy()
		if !running {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("health sweep did not finish")
		}
		time.Sleep(50 * time.Millisecond)
	}
	health := g.store.health()
	for _, id := range []string{"alpha-free", "beta-free"} {
		if pr, ok := health[id]; !ok || !pr.OK {
			t.Errorf("%s health = %+v ok=%v, want passed", id, pr, ok)
		}
	}
	if _, ok := health["hidden-free"]; ok {
		t.Errorf("manually hidden model was healthd: %+v", health["hidden-free"])
	}

	// Unknown provider is a clean 400, not an empty sweep.
	rec = dashReq(g, http.MethodPost, "/dash/api/health", `{"provider":"127.0.0.1:9999"}`, cookies, fp)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown provider: %d %s", rec.Code, rec.Body.String())
	}
}

func TestHealthDue(t *testing.T) {
	now := time.Now()
	ok := func(ago time.Duration) healthRecord {
		return healthRecord{At: now.Add(-ago), OK: true}
	}
	fail := func(ago time.Duration) healthRecord {
		return healthRecord{At: now.Add(-ago)}
	}
	const normal, retry = 6 * time.Hour, 15 * time.Minute

	cases := []struct {
		name       string
		rec        healthRecord
		have       bool
		autoHidden bool
		interval   time.Duration
		retry      time.Duration
		want       bool
	}{
		{"never healthd", healthRecord{}, false, false, normal, retry, true},
		{"zero timestamp", healthRecord{OK: true}, true, false, normal, retry, true},
		{"fresh ok", ok(time.Minute), true, false, normal, retry, false},
		{"old ok", ok(7 * time.Hour), true, false, normal, retry, true},
		{"failed not due", fail(10 * time.Minute), true, false, normal, retry, false},
		{"failed due", fail(16 * time.Minute), true, false, normal, retry, true},
		{"auto hidden not due", ok(10 * time.Minute), true, true, normal, retry, false},
		{"auto hidden due", ok(16 * time.Minute), true, true, normal, retry, true},
		{"retry disabled fresh fail", fail(16 * time.Minute), true, false, normal, 0, false},
		{"retry disabled old fail", fail(7 * time.Hour), true, false, normal, 0, true},
	}
	for _, tc := range cases {
		if got := healthDue(tc.rec, tc.have, tc.autoHidden, now, tc.interval, tc.retry); got != tc.want {
			t.Errorf("%s: due = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestDueHealthIDs(t *testing.T) {
	g, _, _ := testGateway(t)
	u := &upstream{name: "local:2455", addr: "127.0.0.1:2455",
		models:  []string{"fresh-free", "old-free", "failed-free", "never-free", "auto-free", "manual-free"},
		entries: map[string]json.RawMessage{}}
	snap, _, _ := buildIndex([]*upstream{u}, map[string]providerPref{}, nil)
	snap.list = []string{"fresh-free", "old-free", "failed-free", "never-free"}
	g.snap.Store(snap)

	now := time.Now().UTC()
	g.store.setHealth("fresh-free", healthRecord{At: now.Add(-time.Minute), OK: true})
	g.store.setHealth("old-free", healthRecord{At: now.Add(-7 * time.Hour), OK: true})
	g.store.setHealth("failed-free", healthRecord{At: now.Add(-16 * time.Minute), Status: 500})
	g.store.setHealth("auto-free", healthRecord{At: now.Add(-time.Hour), OK: true})
	g.store.setModelHiddenAuto([]string{"auto-free"}, true, true)
	g.store.setHealth("manual-free", healthRecord{At: now.Add(-time.Hour), OK: true})
	g.store.setModelHidden([]string{"manual-free"}, true)

	got := g.dueHealthIDs(6*time.Hour, 15*time.Minute, now)
	want := []string{"auto-free", "failed-free", "never-free", "old-free"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("due = %v, want %v", got, want)
	}

	// With retries off, failed and auto-hidden models fall back to the normal
	// interval; manual hides never enter the schedule.
	got = g.dueHealthIDs(6*time.Hour, 0, now)
	want = []string{"never-free", "old-free"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("due without retries = %v, want %v", got, want)
	}
}

func TestHealthStreak(t *testing.T) {
	path := t.TempDir() + "/state.json"
	st := openStore(path)
	st.setHealth("m-free", healthRecord{OK: true})
	st.setHealth("m-free", healthRecord{OK: true})
	if got := st.health()["m-free"].Streak; got != 2 {
		t.Fatalf("streak after two OKs = %d", got)
	}
	st.flush()
	if got := openStore(path).health()["m-free"].Streak; got != 2 {
		t.Fatalf("persisted streak = %d", got)
	}

	st.setHealth("m-free", healthRecord{Status: 500, Error: "boom"})
	if got := st.health()["m-free"].Streak; got != 0 {
		t.Fatalf("streak after failure = %d", got)
	}
	st.setHealth("m-free", healthRecord{OK: true})
	if got := st.health()["m-free"].Streak; got != 1 {
		t.Fatalf("streak after recovery = %d", got)
	}
}

func TestHealthAutoHidesFailure(t *testing.T) {
	g, _, _ := testGateway(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		io.WriteString(w, `{"error":{"message":"upstream melted"}}`)
	}))
	defer srv.Close()
	u := &upstream{name: "local:2455", addr: "127.0.0.1:2455", url: mustURL(t, srv.URL),
		models: []string{"broken-free"}, entries: map[string]json.RawMessage{}}
	snap, _, _ := buildIndex([]*upstream{u}, map[string]providerPref{}, nil)
	snap.list = []string{"broken-free"}
	g.snap.Store(snap)

	g.checker.sweep([]string{"broken-free"})

	if !g.store.autoHidden("broken-free") {
		t.Fatal("failed model was not auto-hidden")
	}
	if got := g.store.hideReason("broken-free"); got != hideAuto {
		t.Fatalf("hide reason = %q", got)
	}
	if rec := g.store.health()["broken-free"]; rec.OK || rec.Streak != 0 {
		t.Fatalf("health record = %+v", rec)
	}
	events := g.store.events(1)
	if len(events) != 1 || events[0].Kind != "models" || !strings.Contains(events[0].Message, "failed check") {
		t.Fatalf("audit = %+v", events)
	}
}

func TestAutoHideSkipsManual(t *testing.T) {
	g, _, _ := testGateway(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()
	u := &upstream{name: "local:2455", addr: "127.0.0.1:2455", url: mustURL(t, srv.URL),
		models: []string{"manual-free"}, entries: map[string]json.RawMessage{}}
	snap, _, _ := buildIndex([]*upstream{u}, map[string]providerPref{}, nil)
	snap.list = []string{"manual-free"}
	g.snap.Store(snap)
	g.store.setModelHidden([]string{"manual-free"}, true)

	g.checker.sweep([]string{"manual-free"})

	if g.store.autoHidden("manual-free") {
		t.Fatal("manual hide turned into an auto hide")
	}
	if got := g.store.hideReason("manual-free"); got != hideManual {
		t.Fatalf("hide reason = %q", got)
	}
}

func TestHealthStreakThroughSweep(t *testing.T) {
	g, _, _ := testGateway(t)
	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[{"index":0,"message":{"role":"assistant","content":"hi"}}]}`)
	}))
	defer okSrv.Close()
	u := &upstream{name: "local:2455", addr: "127.0.0.1:2455", url: mustURL(t, okSrv.URL),
		models: []string{"ok-free"}, entries: map[string]json.RawMessage{}}
	snap, _, _ := buildIndex([]*upstream{u}, map[string]providerPref{}, nil)
	snap.list = []string{"ok-free"}
	g.snap.Store(snap)

	g.checker.sweep([]string{"ok-free"})
	if got := g.store.health()["ok-free"].Streak; got != 1 {
		t.Fatalf("streak after one sweep = %d", got)
	}
	g.checker.sweep([]string{"ok-free"})
	if got := g.store.health()["ok-free"].Streak; got != 2 {
		t.Fatalf("streak after two sweeps = %d", got)
	}
}

func TestLegacyModelReason(t *testing.T) {
	path := t.TempDir() + "/state.json"
	data := `{"version":1,"models":{
		"legacy-auto":{"hidden":true,"auto":true},
		"legacy-manual":{"hidden":true},
		"new-auto":{"hidden":true,"reason":"auto"},
		"new-manual":{"hidden":true,"reason":"manual"}
	}}`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	st := openStore(path)
	if !st.autoHidden("legacy-auto") {
		t.Error("legacy auto flag did not load as auto")
	}
	if st.autoHidden("legacy-manual") {
		t.Error("legacy manual hide loaded as auto")
	}
	if got := st.hideReason("legacy-manual"); got != hideManual {
		t.Errorf("legacy manual reason = %q", got)
	}
	if !st.autoHidden("new-auto") {
		t.Error("new auto reason did not load")
	}
	if got := st.hideReason("new-manual"); got != hideManual {
		t.Errorf("new manual reason = %q", got)
	}
}

func TestQuotaNeverAutoHides(t *testing.T) {
	g, _, _ := testGateway(t)
	u := &upstream{name: "local:2455", addr: "127.0.0.1:2455",
		models: []string{"capped-free", "broken-free"}, entries: map[string]json.RawMessage{}}
	snap, _, _ := buildIndex([]*upstream{u}, map[string]providerPref{}, nil)
	snap.list = []string{"capped-free", "broken-free"}
	g.snap.Store(snap)

	g.store.setHealth("capped-free", healthRecord{Status: 429, Error: "HTTP 429: Free usage limit reached"})
	g.store.setHealth("broken-free", healthRecord{Status: 502, Error: "HTTP 502: bad gateway"})
	g.autoHideFailed([]string{"capped-free", "broken-free"})

	if g.store.hideReason("capped-free") != "" {
		t.Error("quota answer must not hide the model")
	}
	if g.store.hideReason("broken-free") != "auto" {
		t.Errorf("real failure should be auto-hidden, reason = %q", g.store.hideReason("broken-free"))
	}

	// A model auto-hidden earlier by a quota answer comes back on the next sweep.
	g.store.setModelHiddenAuto([]string{"capped-free"}, true, true)
	if got := g.store.modelPrefs()["capped-free"]; !got {
		t.Fatal("setup: expected hidden")
	}
	g.restorePassingModels()
	if g.store.modelPrefs()["capped-free"] {
		t.Error("quota-hidden model should restore without waiting for two passes")
	}
}

func TestHealthErrTextExtractsMessage(t *testing.T) {
	cases := map[string]string{
		`HTTP 429: {"error":{"message":"Free usage limit reached","type":"FreeUsageLimitError"}}`: "HTTP 429: Free usage limit reached",
		`HTTP 500: {"message":"boom"}`: "HTTP 500: boom",
		`HTTP 502: plain text failure`: "HTTP 502: plain text failure",
	}
	for in, want := range cases {
		if got := healthErrText(in); got != want {
			t.Errorf("healthErrText(%q) = %q, want %q", in, got, want)
		}
	}
	long := "HTTP 500: " + strings.Repeat("x", 400)
	if got := healthErrText(long); len(got) > 160 {
		t.Errorf("long error not truncated: %d chars", len(got))
	}
}

// A scheduled sweep skips providers that turned checks off, even when the
// same model is also served by a provider that allows them; a manual sweep
// still tries the opted-out provider.
func TestHealthSweepSkipsOptedOutSibling(t *testing.T) {
	g, _, _ := testGateway(t)
	var hitsA, hitsB atomic.Int32
	srvA := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hitsA.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srvA.Close()
	srvB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hitsB.Add(1)
		io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"hi"}}]}`)
	}))
	defer srvB.Close()

	uA := &upstream{name: "a", addr: "a:1", url: mustURL(t, srvA.URL), models: []string{"m"}, entries: map[string]json.RawMessage{}}
	uB := &upstream{name: "b", addr: "b:2", url: mustURL(t, srvB.URL), models: []string{"m"}, entries: map[string]json.RawMessage{}}
	snap, _, _ := buildIndex([]*upstream{uA, uB}, map[string]providerPref{}, nil)
	g.snap.Store(snap)
	g.store.setProviderPrefsAll([]string{"a:1", "b:2"}, nil, []string{"a:1"})

	if g.healthSkipped("m") {
		t.Fatal("model skipped though b:2 still allows checks")
	}
	g.store.setProviderPrefsAll([]string{"a:1", "b:2"}, nil, []string{"a:1", "b:2"})
	if !g.healthSkipped("m") {
		t.Fatal("model not skipped though every provider opted out")
	}
	g.store.setProviderPrefsAll([]string{"a:1", "b:2"}, nil, []string{"a:1"})

	rec := g.checkAnyProvider(context.Background(), "m", true)
	if !rec.OK || rec.Addr != "b:2" {
		t.Fatalf("scheduled health = %+v, want success from b:2", rec)
	}
	if hitsA.Load() != 0 {
		t.Fatalf("opted-out provider was hit %d time(s)", hitsA.Load())
	}

	hitsA.Store(0)
	hitsB.Store(0)
	g.checkAnyProvider(context.Background(), "m", false)
	if hitsA.Load() == 0 {
		t.Fatal("manual sweep should still try the opted-out provider")
	}
}

// The health ledger is keyed by model id: a pinned per-provider result may
// update its own provider's record (or a legacy untagged one) but never
// overwrite a sibling provider's.
func TestPinnedHealthKeepsSiblingRecord(t *testing.T) {
	g, _, _ := testGateway(t)
	g.store.setHealth("m", healthRecord{Addr: "a:1", OK: true})
	if healthRecordOwns(g.store, "m", "b:2") {
		t.Fatal("b:2 would clobber a:1's persisted record")
	}
	if !healthRecordOwns(g.store, "m", "a:1") {
		t.Fatal("a:1 should update its own record")
	}
	g.store.setHealth("legacy", healthRecord{OK: true})
	if !healthRecordOwns(g.store, "legacy", "b:2") {
		t.Fatal("legacy untagged record should be updatable")
	}
}

// A model whose providers all opted out is not a failure: the check is
// skipped, not recorded, hidden or fed to health.
func TestHealthAnyProviderAllOptedOutSkips(t *testing.T) {
	g, _, _ := testGateway(t)
	uA := &upstream{name: "a", addr: "a:1", models: []string{"m"}, entries: map[string]json.RawMessage{}}
	uB := &upstream{name: "b", addr: "b:2", models: []string{"m"}, entries: map[string]json.RawMessage{}}
	snap, _, _ := buildIndex([]*upstream{uA, uB}, map[string]providerPref{}, nil)
	g.snap.Store(snap)
	g.store.setProviderPrefsAll([]string{"a:1", "b:2"}, nil, []string{"a:1", "b:2"})

	rec := g.checkAnyProvider(context.Background(), "m", true)
	if !rec.Skipped || rec.OK {
		t.Fatalf("record = %+v, want skipped", rec)
	}
	if _, ok := g.store.health()["m"]; ok {
		t.Fatal("skipped check must not be persisted")
	}
}

// Best-provider health must use the same order failover does, including the
// EWMA latency tiebreak, and report that provider's address.
func TestBestModelHealthLatencyTiebreak(t *testing.T) {
	g, _, _ := testGateway(t)
	slow := &upstream{name: "slow", addr: "slow:1", models: []string{"m"}, entries: map[string]json.RawMessage{}}
	fast := &upstream{name: "fast", addr: "fast:2", models: []string{"m"}, entries: map[string]json.RawMessage{}}
	snap, _, _ := buildIndex([]*upstream{slow, fast}, map[string]providerPref{}, nil)
	learned := map[string]candHealth{
		routeKey("slow:1", "m"): {Successes: 5, EWMAms: 900},
		routeKey("fast:2", "m"): {Successes: 5, EWMAms: 100},
	}
	h, _, addr := bestModelHealth(g, snap, "m", learned, map[string]healthRecord{}, time.Now())
	if addr != "fast:2" || h.EWMAms != 100 {
		t.Fatalf("best = %s ewma %v, want fast:2 at 100ms", addr, h.EWMAms)
	}
}

// The scheduled sweep path must carry the opt-out flag into the walk.
func TestScheduledSweepRespectsOptOut(t *testing.T) {
	g, _, _ := testGateway(t)
	var hitsA, hitsB atomic.Int32
	srvA := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hitsA.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srvA.Close()
	srvB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hitsB.Add(1)
		io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"hi"}}]}`)
	}))
	defer srvB.Close()

	uA := &upstream{name: "a", addr: "a:1", url: mustURL(t, srvA.URL), models: []string{"m"}, entries: map[string]json.RawMessage{}}
	uB := &upstream{name: "b", addr: "b:2", url: mustURL(t, srvB.URL), models: []string{"m"}, entries: map[string]json.RawMessage{}}
	snap, _, _ := buildIndex([]*upstream{uA, uB}, map[string]providerPref{}, nil)
	g.snap.Store(snap)
	g.store.setProviderPrefsAll([]string{"a:1", "b:2"}, nil, []string{"a:1"})

	if !g.checker.startScheduledHealth([]string{"m"}) {
		t.Fatal("sweep did not start")
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		running, _, _, _, _ := g.checker.busy()
		if !running {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("sweep did not finish")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if hitsA.Load() != 0 {
		t.Fatalf("scheduled sweep hit the opted-out provider %d time(s)", hitsA.Load())
	}
	if hitsB.Load() == 0 {
		t.Fatal("scheduled sweep never tried the allowed provider")
	}
}
