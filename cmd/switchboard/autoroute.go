package main

// Per-category auto routing.
//
// "Which model should serve coding right now?" is a question the rankings can
// answer, so the proxy lets a category answer it: an operator enables a route
// for a category and sets the minimum computed score a model must clear. The
// proxy then serves the virtual model id "auto:<category>" by resolving to the
// best served model above that bar, at request time.
//
// Three deliberate limits:
//   - only computed boards can be routed (an official AA index changes under us;
//     the operator's cutoff must keep meaning what it meant);
//   - a disabled route is invisible: it is not listed by /v1/models and cannot be
//     requested;
//   - the cutoff is a preference, not a wall. Requests try every model that
//     clears it first, then lower-scored models, then unscored served models;
//     they fail only when every served model has failed. Hermes gets an answer
//     whenever one is possible, and the response/route API reports fallbacks.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"
)

// autoRouteCategory is one routable capability with the board it reads.
type autoRouteCategory struct {
	Key    string // route id: auto:<Key>
	Label  string
	Board  string // board key this route reads
	Unit   string // score unit shown in the dashboard
	Metric string
}

// autoRouteCategories is the list the dashboard renders and the API validates.
var autoRouteCategories = []autoRouteCategory{
	{"coding", "Coding", "auto-coding", "score", "Computed coding score (0-100)"},
	{"agentic", "Agentic", "auto-agentic", "score", "Computed agentic score (0-100)"},
	{"reasoning", "Reasoning", "auto-reasoning", "score", "Computed reasoning score (0-100)"},
	{"knowledge", "Knowledge", "auto-knowledge", "score", "Computed knowledge score (0-100)"},
	{"science", "Science", "auto-science", "score", "Computed science score (0-100)"},
	{"tools", "Tool use", "auto-tools", "score", "Computed tool-use score (0-100)"},
	{"vision", "Vision", "auto-vision", "score", "Computed vision score (0-100)"},
}

func autoRouteCategoryByKey(k string) (autoRouteCategory, bool) {
	for _, c := range autoRouteCategories {
		if c.Key == k {
			return c, true
		}
	}
	return autoRouteCategory{}, false
}

// routeCategories is the routable set. The seven computed capability boards are
// curated; every higher-is-better board in the live AA dataset is routable too,
// so "auto:<board>" works for categories the curated list does not name
// (finance, legal, a single benchmark, speed, value, ...).
func (g *gateway) routeCategories() []autoRouteCategory {
	out := append([]autoRouteCategory{}, autoRouteCategories...)
	if g.aa == nil || !g.aa.enabled() {
		return out
	}
	ds, ok := g.aa.dataset()
	if !ok || ds == nil {
		return out
	}
	seenKey := map[string]bool{}
	seenBoard := map[string]bool{}
	for _, c := range out {
		seenKey[c.Key] = true
		seenBoard[c.Board] = true
	}
	for _, spec := range aaBoardSpecs(ds) {
		if !spec.HigherIsBetter || seenKey[spec.Key] || seenBoard[spec.Key] {
			continue
		}
		seenKey[spec.Key] = true
		out = append(out, autoRouteCategory{Key: spec.Key, Label: spec.Label, Board: spec.Key, Unit: spec.Unit, Metric: spec.Metric})
	}
	sort.SliceStable(out, func(i, j int) bool { return routeCategoryOrder(out[i].Key) < routeCategoryOrder(out[j].Key) })
	return out
}

// routeCategoryOrder groups the picker: computed capabilities, AA indices,
// individual benchmarks, then operational boards (speed, value).
func routeCategoryOrder(key string) int {
	// The curated seven read computed boards even though their ids are short.
	if _, ok := autoRouteCategoryByKey(key); ok {
		return 0
	}
	switch {
	case strings.HasPrefix(key, "auto-"):
		return 0
	case key == "value" || key == "speed" || key == "latency" || key == "cheapest":
		return 3
	}
	if _, ok := aaCategoryByKey(key); ok {
		return 1
	}
	return 2
}

func (g *gateway) routeCategory(key string) (autoRouteCategory, bool) {
	if c, ok := autoRouteCategoryByKey(key); ok {
		return c, true
	}
	for _, c := range g.routeCategories() {
		if c.Key == key {
			return c, true
		}
	}
	return autoRouteCategory{}, false
}

// minScoreLimit keeps the cutoff inside the board's own scale.
func minScoreLimit(cat autoRouteCategory) float64 {
	switch cat.Unit {
	case "index", "score", "%", "":
		return 100
	default:
		return 1e9
	}
}

// autoModelID is the id clients ask for: auto:coding, auto:reasoning, ...
func autoModelID(category string) string { return "auto:" + category }

// parseAutoModel reports the category behind an auto model id.
func parseAutoModel(id string) (string, bool) {
	rest, ok := strings.CutPrefix(id, "auto:")
	if !ok || rest == "" || strings.Contains(rest, ":") {
		return "", false
	}
	return rest, true
}

// autoRouteTarget resolves the best served model for a route. It returns the
// board entry so callers can report both the model and its score.
func (g *gateway) autoRouteTarget(cat autoRouteCategory, minScore float64) (boardEntry, bool) {
	cands := g.autoRouteCandidates(cat, minScore)
	if len(cands) == 0 {
		return boardEntry{}, false
	}
	return cands[0], true
}

// probeRank orders candidates by what the last check said: healthy first,
// never-checked next, and models that recently failed last. A ranking is a
// prediction; a failed check is evidence, so evidence wins.
func (g *gateway) probeRank(id string) int {
	if g.store == nil {
		return 1
	}
	rec, ok := g.store.probes()[id]
	if !ok {
		return 1
	}
	if rec.OK {
		return 0
	}
	return 2
}

// autoRouteCandidates lists every served model that clears the bar, best
// first: smartest first (cooled and recently-failed models sunk below the
// rest). Callers use the order for failover, so a quota-dead model does not
// strand the request — the walk simply continues to the next candidate.
func (g *gateway) autoRouteCandidates(cat autoRouteCategory, minScore float64) []boardEntry {
	all := g.autoRouteBoardEntries(cat)
	out := make([]boardEntry, 0, len(all))
	for _, e := range all {
		if e.Score >= minScore {
			out = append(out, e)
		}
	}
	sortRouteEntries(g, out)
	return out
}

// autoRouteBoardEntries lists every served model AA scored on this route's
// board, unfiltered by the cutoff.
func (g *gateway) autoRouteBoardEntries(cat autoRouteCategory) []boardEntry {
	a := g.aa
	if a == nil || !a.enabled() {
		return nil
	}
	ds, ok := a.dataset()
	if !ok {
		return nil
	}
	snap := g.snap.Load()
	if snap == nil {
		return nil
	}
	matched, _ := aaMatch(snap.list, ds, a.aliases())
	out := make([]boardEntry, 0, 8)
	for _, b := range aaBuildBoards(matched, snap.list, 0, aaBoardSpecs(ds)) {
		if b.Key != cat.Board {
			continue
		}
		for _, e := range b.Entries {
			if snap.models[e.Model] == nil {
				continue
			}
			out = append(out, e)
		}
		break
	}
	sortRouteEntries(g, out)
	return out
}

// sortRouteEntries orders board entries smart-first within a tier: cooled
// candidates last, recently-failed evidence sunk below the rest, then AA
// score descending, then smoothed success rate, EWMA latency, and provider
// (merge) order. Proven-vs-unproven no longer outranks score — a smart
// model with no track record beats a proven mediocre one, and failover
// absorbs the attempts that turn out dead. Explicit same-id requests keep
// the health-first order in sortCandidates (score is identical there).
func sortRouteEntries(g *gateway, entries []boardEntry) {
	snap := g.snap.Load()
	probes := g.probeMap()
	var learned map[string]candHealth
	if g.router != nil {
		learned = g.router.snapshot()
	}
	now := time.Now()
	// Decorate-sort-undecorate so each entry's health/provider index travels
	// with it through the sort (parallel slices indexed by position compare
	// other entries' health after the first swap).
	type scored struct {
		e       boardEntry
		h       candHealth
		rec     *probeRecord
		provIdx int
	}
	decorated := make([]scored, len(entries))
	for i, e := range entries {
		addr := ""
		if snap != nil && snap.models[e.Model] != nil {
			addr = snap.models[e.Model].addr
		}
		h, rec := healthFrom(learned, addr, e.Model, probes)
		pi := len(entries)
		if snap != nil {
			pi = g.providerIndex(snap, addr)
		}
		decorated[i] = scored{e: e, h: h, rec: rec, provIdx: pi}
	}
	sort.SliceStable(decorated, func(i, j int) bool {
		a, b := decorated[i], decorated[j]
		if c := compareCooled(a.h, b.h, now); c != 0 {
			return c < 0
		}
		if c := compareFailedEvidence(a.h, b.h, a.rec, b.rec); c != 0 {
			return c < 0
		}
		if a.e.Score != b.e.Score {
			return a.e.Score > b.e.Score
		}
		if c := compareSuccessLatency(a.h, b.h); c != 0 {
			return c < 0
		}
		if a.provIdx != b.provIdx {
			return a.provIdx < b.provIdx
		}
		return a.e.Model < b.e.Model
	})
	for i := range decorated {
		entries[i] = decorated[i].e
	}
}

// autoRouteFailoverCandidates is the ordered list an auto request may try:
// models clearing the operator's bar first, then scored models below it, then
// served models AA has not scored yet. The request only fails when every
// served model has failed — a working model beats a score-shaped 503.
func (g *gateway) autoRouteFailoverCandidates(cat autoRouteCategory, minScore float64) []boardEntry {
	strict := g.autoRouteCandidates(cat, minScore)
	seen := make(map[string]bool, len(strict))
	out := make([]boardEntry, 0, 16)
	for _, e := range strict {
		seen[e.Model] = true
		out = append(out, e)
	}

	below := make([]boardEntry, 0, 8)
	for _, e := range g.autoRouteBoardEntries(cat) {
		if seen[e.Model] || e.Score >= minScore {
			continue
		}
		below = append(below, e)
	}
	sortRouteEntries(g, below)
	for _, e := range below {
		seen[e.Model] = true
		out = append(out, e)
	}

	snap := g.snap.Load()
	if snap != nil {
		rest := make([]boardEntry, 0, len(snap.list))
		for _, id := range snap.list {
			if seen[id] || snap.models[id] == nil {
				continue
			}
			rest = append(rest, boardEntry{Model: id})
		}
		sortRouteEntries(g, rest)
		out = append(out, rest...)
	}
	return out
}

// autoRouteRow is the dashboard/API shape for one category.
type autoRouteRow struct {
	Category string   `json:"category"`
	Label    string   `json:"label"`
	Board    string   `json:"board"`
	Unit     string   `json:"unit,omitempty"`
	ModelID  string   `json:"model_id"`
	Enabled  bool     `json:"enabled"`
	MinScore float64  `json:"min_score"`
	Target   string   `json:"target,omitempty"`
	Score    *float64 `json:"target_score,omitempty"`
	Fallback bool     `json:"fallback,omitempty"`
	Reason   string   `json:"reason,omitempty"`
}

// autoRouteRows renders the *configured* routes (enabled first, then paused),
// resolving each enabled target. Unconfigured categories are offered separately
// by routeCategories() so the page can present them as an "add route" picker
// instead of a fixed list.
func (g *gateway) autoRouteRows() []autoRouteRow {
	prefs := map[string]autoRoute{}
	if g.store != nil {
		prefs = g.store.autoRoutes()
	}
	keys := make([]string, 0, len(prefs))
	for k := range prefs {
		keys = append(keys, k)
	}
	sort.SliceStable(keys, func(i, j int) bool {
		pi, pj := prefs[keys[i]], prefs[keys[j]]
		if pi.Enabled != pj.Enabled {
			return pi.Enabled
		}
		li, lj := keys[i], keys[j]
		if c, ok := g.routeCategory(li); ok {
			li = c.Label
		}
		if c, ok := g.routeCategory(lj); ok {
			lj = c.Label
		}
		return li < lj
	})
	rows := make([]autoRouteRow, 0, len(keys))
	for _, key := range keys {
		cat, known := g.routeCategory(key)
		if !known {
			cat = autoRouteCategory{Key: key, Label: key, Board: key}
		}
		pref := prefs[key]
		row := autoRouteRow{
			Category: cat.Key, Label: cat.Label, Board: cat.Board, Unit: cat.Unit,
			ModelID: autoModelID(cat.Key), Enabled: pref.Enabled, MinScore: pref.MinScore,
		}
		if pref.Enabled {
			pick, ok := g.autoRouteTarget(cat, pref.MinScore)
			switch {
			case ok:
				score := pick.Score
				row.Target, row.Score = pick.Model, &score
			case g.aa == nil || !g.aa.enabled():
				if fb := g.autoRouteFailoverCandidates(cat, pref.MinScore); len(fb) > 0 {
					score := fb[0].Score
					row.Target, row.Score, row.Fallback = fb[0].Model, &score, true
					row.Reason = "rankings disabled; serving the best available model"
				} else {
					row.Reason = "rankings disabled"
				}
			default:
				if fb := g.autoRouteFailoverCandidates(cat, pref.MinScore); len(fb) > 0 {
					score := fb[0].Score
					row.Target, row.Score, row.Fallback = fb[0].Model, &score, true
					row.Reason = fmt.Sprintf("no model scores %g or more; falling back below the cutoff", pref.MinScore)
				} else {
					row.Reason = fmt.Sprintf("no served model scores %g or more", pref.MinScore)
				}
			}
		}
		rows = append(rows, row)
	}
	return rows
}

// resolveAutoRequest maps a requested auto model id to the real model id.
func (g *gateway) resolveAutoRequest(id string) (string, error) {
	catKey, ok := parseAutoModel(id)
	if !ok {
		return "", errNotAutoModel
	}
	cat, known := autoRouteCategoryByKey(catKey)
	if !known {
		return "", fmt.Errorf("unknown auto route %q", catKey)
	}
	var pref autoRoute
	if g.store != nil {
		pref = g.store.autoRoute(catKey)
	}
	if !pref.Enabled {
		return "", fmt.Errorf("auto route %q is disabled", catKey)
	}
	pick, ok := g.autoRouteTarget(cat, pref.MinScore)
	if !ok {
		return "", fmt.Errorf("no served model scores %g or more for %s", pref.MinScore, cat.Label)
	}
	return pick.Model, nil
}

var errNotAutoModel = fmt.Errorf("not an auto model")

// autoModels lists the enabled routes as synthetic catalog entries so clients
// can discover them next to real models.
func (g *gateway) autoModels() []json.RawMessage {
	rows := g.autoRouteRows()
	out := make([]json.RawMessage, 0, len(rows))
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].Category < rows[j].Category })
	for _, r := range rows {
		if !r.Enabled {
			continue
		}
		desc := fmt.Sprintf("auto route: best served model with a %s score of %g or more (falls back below the cutoff when none answers)", strings.ToLower(r.Label), r.MinScore)
		if r.Target != "" {
			desc += " (now: " + r.Target + ")"
		}
		entry := map[string]any{
			"id": r.ModelID, "object": "model", "owned_by": "proxy",
			"description": desc, "auto_route": r.Category, "min_score": r.MinScore,
		}
		b, err := json.Marshal(entry)
		if err != nil {
			continue
		}
		out = append(out, b)
	}
	return out
}

// serveAutoRoute is the read-only endpoint: what would auto:<category> serve?
func (g *gateway) serveAutoRoute(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		writeError(w, http.StatusMethodNotAllowed, "method not allowed", "invalid_request_error", "method_not_allowed")
		return
	}
	key := strings.TrimSpace(r.URL.Query().Get("category"))
	if key == "" {
		writeError(w, http.StatusBadRequest, "missing category", "invalid_request_error", "missing_category")
		return
	}
	cat, ok := g.routeCategory(key)
	if !ok {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("unknown category %q; known: %s", key, g.autoRouteKeys()), "invalid_request_error", "unknown_category")
		return
	}
	var pref autoRoute
	if g.store != nil {
		pref = g.store.autoRoute(key)
	}
	resp := map[string]any{
		"object": "auto_route", "category": cat.Key, "model_id": autoModelID(cat.Key),
		"enabled": pref.Enabled, "min_score": pref.MinScore,
	}
	if !pref.Enabled {
		resp["reason"] = "route disabled"
		writeJSONBody(w, resp)
		return
	}
	pick, found := g.autoRouteTarget(cat, pref.MinScore)
	if !found {
		if fb := g.autoRouteFailoverCandidates(cat, pref.MinScore); len(fb) > 0 {
			resp["model"] = fb[0].Model
			resp["score"] = fb[0].Score
			resp["fallback"] = true
			resp["reason"] = fmt.Sprintf("no model scores %g or more; falls back below the cutoff", pref.MinScore)
		} else {
			resp["reason"] = fmt.Sprintf("no served model scores %g or more", pref.MinScore)
		}
		writeJSONBody(w, resp)
		return
	}
	resp["model"] = pick.Model
	resp["score"] = pick.Score
	writeJSONBody(w, resp)
}

func (g *gateway) autoRouteKeys() string {
	cats := g.routeCategories()
	keys := make([]string, 0, len(cats))
	for _, c := range cats {
		keys = append(keys, c.Key)
	}
	return strings.Join(keys, ", ")
}

func writeJSONBody(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(v)
}
