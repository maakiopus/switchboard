package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The Routing page payload must only describe served models: hidden models
// (hidden here means the dashboard's per-model hide preference, which buildIndex
// applies to the whole catalog) never reach its candidate or duplicate lists.
// A model served by two providers stays one entry per provider, not one per
// model.
func TestRoutingPayloadExcludesHiddenModels(t *testing.T) {
	g, _, _ := testGateway(t)
	u1 := &upstream{name: "a", addr: "a:1", models: []string{"one", "two"}, entries: map[string]json.RawMessage{"one": json.RawMessage(`{"id":"one"}`), "two": json.RawMessage(`{"id":"two"}`)}}
	u2 := &upstream{name: "b", addr: "b:2", models: []string{"one"}, entries: map[string]json.RawMessage{"one": json.RawMessage(`{"id":"one"}`)}}
	snap, _, _ := buildIndex([]*upstream{u1, u2}, map[string]providerPref{}, map[string]bool{"two": true})
	g.snap.Store(snap)

	rec := httptest.NewRecorder()
	g.dashRoutingGet(rec, httptest.NewRequest(http.MethodGet, "/dash/api/routing", nil))
	if rec.Code != 200 {
		t.Fatalf("routing payload: code %d body %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if strings.Contains(body, `"two"`) {
		t.Fatalf("hidden model leaked into routing payload: %s", body)
	}

	var payload struct {
		Candidates []struct {
			Model string `json:"model"`
			Addr  string `json:"addr"`
		} `json:"candidates"`
		Duplicates []struct {
			Model     string `json:"model"`
			Providers []struct {
				Addr string `json:"addr"`
			} `json:"providers"`
		} `json:"duplicates"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(payload.Candidates) != 2 {
		t.Fatalf("candidates = %+v, want one row per provider", payload.Candidates)
	}
	seenAddr := map[string]bool{}
	for _, c := range payload.Candidates {
		if c.Model != "one" {
			t.Fatalf("unexpected candidate model %q", c.Model)
		}
		seenAddr[c.Addr] = true
	}
	if !seenAddr["a:1"] || !seenAddr["b:2"] || len(seenAddr) != 2 {
		t.Fatalf("candidate addrs = %v, want a:1 and b:2 exactly once", seenAddr)
	}
	if len(payload.Duplicates) != 1 || payload.Duplicates[0].Model != "one" || len(payload.Duplicates[0].Providers) != 2 {
		t.Fatalf("duplicates = %+v, want one model with two providers", payload.Duplicates)
	}
}
