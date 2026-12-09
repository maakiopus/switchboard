package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// The per-provider Probe button must work even when scheduled checks are off
// for that provider, while still skipping manually hidden models.
func TestDashProbeProviderOverride(t *testing.T) {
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

	if got := g.providerProbeIDs(u.addr); len(got) != 2 || got[0] != "alpha-free" || got[1] != "beta-free" {
		t.Fatalf("providerProbeIDs = %v, want [alpha-free beta-free]", got)
	}
	// Bulk probe-all still honours checks-off (nothing served is probeable).
	if got := g.probeAllIDs(); len(got) != 0 {
		t.Fatalf("probeAllIDs with checks off = %v, want none", got)
	}

	rec := dashReq(g, http.MethodPost, "/dash/api/probe", `{"provider":"127.0.0.1:2455"}`, cookies, fp)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("provider probe: %d %s", rec.Code, rec.Body.String())
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		running, _, _, _, _ := g.checker.busy()
		if !running {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("probe sweep did not finish")
		}
		time.Sleep(50 * time.Millisecond)
	}
	probes := g.store.probes()
	for _, id := range []string{"alpha-free", "beta-free"} {
		if pr, ok := probes[id]; !ok || !pr.OK {
			t.Errorf("%s probe = %+v ok=%v, want passed", id, pr, ok)
		}
	}
	if _, ok := probes["hidden-free"]; ok {
		t.Errorf("manually hidden model was probed: %+v", probes["hidden-free"])
	}

	// Unknown provider is a clean 400, not an empty sweep.
	rec = dashReq(g, http.MethodPost, "/dash/api/probe", `{"provider":"127.0.0.1:9999"}`, cookies, fp)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown provider: %d %s", rec.Code, rec.Body.String())
	}
}

func TestProbeDue(t *testing.T) {
	now := time.Now()
	ok := func(ago time.Duration) probeRecord {
		return probeRecord{At: now.Add(-ago), OK: true}
	}
	fail := func(ago time.Duration) probeRecord {
		return probeRecord{At: now.Add(-ago)}
	}
	const normal, retry = 6 * time.Hour, 15 * time.Minute

	cases := []struct {
		name       string
		rec        probeRecord
		have       bool
		autoHidden bool
		interval   time.Duration
		retry      time.Duration
		want       bool
	}{
		{"never probed", probeRecord{}, false, false, normal, retry, true},
		{"zero timestamp", probeRecord{OK: true}, true, false, normal, retry, true},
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
		if got := probeDue(tc.rec, tc.have, tc.autoHidden, now, tc.interval, tc.retry); got != tc.want {
			t.Errorf("%s: due = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestDueProbeIDs(t *testing.T) {
	g, _, _ := testGateway(t)
	u := &upstream{name: "local:2455", addr: "127.0.0.1:2455",
		models:  []string{"fresh-free", "old-free", "failed-free", "never-free", "auto-free", "manual-free"},
		entries: map[string]json.RawMessage{}}
	snap, _, _ := buildIndex([]*upstream{u}, map[string]providerPref{}, nil)
	snap.list = []string{"fresh-free", "old-free", "failed-free", "never-free"}
	g.snap.Store(snap)

	now := time.Now().UTC()
	g.store.setProbe("fresh-free", probeRecord{At: now.Add(-time.Minute), OK: true})
	g.store.setProbe("old-free", probeRecord{At: now.Add(-7 * time.Hour), OK: true})
	g.store.setProbe("failed-free", probeRecord{At: now.Add(-16 * time.Minute), Status: 500})
	g.store.setProbe("auto-free", probeRecord{At: now.Add(-time.Hour), OK: true})
	g.store.setModelHiddenAuto([]string{"auto-free"}, true, true)
	g.store.setProbe("manual-free", probeRecord{At: now.Add(-time.Hour), OK: true})
	g.store.setModelHidden([]string{"manual-free"}, true)

	got := g.dueProbeIDs(6*time.Hour, 15*time.Minute, now)
	want := []string{"auto-free", "failed-free", "never-free", "old-free"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("due = %v, want %v", got, want)
	}

	// With retries off, failed and auto-hidden models fall back to the normal
	// interval; manual hides never enter the schedule.
	got = g.dueProbeIDs(6*time.Hour, 0, now)
	want = []string{"never-free", "old-free"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("due without retries = %v, want %v", got, want)
	}
}

func TestProbeStreak(t *testing.T) {
	path := t.TempDir() + "/state.json"
	st := openStore(path)
	st.setProbe("m-free", probeRecord{OK: true})
	st.setProbe("m-free", probeRecord{OK: true})
	if got := st.probes()["m-free"].Streak; got != 2 {
		t.Fatalf("streak after two OKs = %d", got)
	}
	st.flush()
	if got := openStore(path).probes()["m-free"].Streak; got != 2 {
		t.Fatalf("persisted streak = %d", got)
	}

	st.setProbe("m-free", probeRecord{Status: 500, Error: "boom"})
	if got := st.probes()["m-free"].Streak; got != 0 {
		t.Fatalf("streak after failure = %d", got)
	}
	st.setProbe("m-free", probeRecord{OK: true})
	if got := st.probes()["m-free"].Streak; got != 1 {
		t.Fatalf("streak after recovery = %d", got)
	}
}

func TestProbeAutoHidesFailure(t *testing.T) {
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
	if rec := g.store.probes()["broken-free"]; rec.OK || rec.Streak != 0 {
		t.Fatalf("probe record = %+v", rec)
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

func TestProbeStreakThroughSweep(t *testing.T) {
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
	if got := g.store.probes()["ok-free"].Streak; got != 1 {
		t.Fatalf("streak after one sweep = %d", got)
	}
	g.checker.sweep([]string{"ok-free"})
	if got := g.store.probes()["ok-free"].Streak; got != 2 {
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

	g.store.setProbe("capped-free", probeRecord{Status: 429, Error: "HTTP 429: Free usage limit reached"})
	g.store.setProbe("broken-free", probeRecord{Status: 502, Error: "HTTP 502: bad gateway"})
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

func TestProbeErrTextExtractsMessage(t *testing.T) {
	cases := map[string]string{
		`HTTP 429: {"error":{"message":"Free usage limit reached","type":"FreeUsageLimitError"}}`: "HTTP 429: Free usage limit reached",
		`HTTP 500: {"message":"boom"}`: "HTTP 500: boom",
		`HTTP 502: plain text failure`: "HTTP 502: plain text failure",
	}
	for in, want := range cases {
		if got := probeErrText(in); got != want {
			t.Errorf("probeErrText(%q) = %q, want %q", in, got, want)
		}
	}
	long := "HTTP 500: " + strings.Repeat("x", 400)
	if got := probeErrText(long); len(got) > 160 {
		t.Errorf("long error not truncated: %d chars", len(got))
	}
}
