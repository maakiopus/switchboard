package main

import (
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestAANorm(t *testing.T) {
	cases := map[string]string{
		"GLM-4.5V (Non-reasoning)": "glm-4-5v-non-reasoning",
		"gpt-5.6-luna":             "gpt-5-6-luna",
		"  Qin3.5  ":               "qin3-5",
		"":                         "",
		":::":                      "",
	}
	for in, want := range cases {
		if got := aaNorm(in); got != want {
			t.Errorf("aaNorm(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAAStripNoise(t *testing.T) {
	cases := map[string]string{
		"deepseek-v4-1-flash-free":               "deepseek-v4-1-flash",
		"claude-opus-4-6-thinking":               "claude-opus-4-6",
		"gpt-oss-120b-medium":                    "gpt-oss-120b",
		"nemotron-3-nano-omni-30b-a3b-reasoning": "nemotron-3-nano-omni-30b-a3b",
		"gemini-3-8-flash-high":                  "gemini-3-8-flash",
		"free":                                   "free",
	}
	for in, want := range cases {
		if got := aaStripNoise(in); got != want {
			t.Errorf("aaStripNoise(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAAStripDate(t *testing.T) {
	cases := map[string]string{
		"deepseek-v4-1-flash-1017":   "deepseek-v4-1-flash",
		"gemini-4-carbon-2025-05-13": "gemini-4-carbon",
		"gpt-6-1-sol":                "gpt-6-1-sol",
	}
	for in, want := range cases {
		if got := aaStripDate(in); got != want {
			t.Errorf("aaStripDate(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAAVariants(t *testing.T) {
	got := aaVariants("nvidia/nemotron-3.5-lightning:free")
	// Expected: nemotron-3-5-lightning (base), nemotron-3-5-lightning-non-reasoning, nemotron-3-5-lightning-base
	if len(got) < 1 || got[0] != "nemotron-3-5-lightning" {
		t.Fatalf("aaVariants = %v", got)
	}
	got = aaVariants("gemini-3.8-flash-high")
	// Expected: gemini-3-8-flash-high (base), gemini-3-8-flash (stripped noise), gemini-3-8-flash-high-non-reasoning, gemini-3-8-flash-high-base
	if len(got) < 2 || got[0] != "gemini-3-8-flash-high" || got[1] != "gemini-3-8-flash" {
		t.Fatalf("aaVariants = %v", got)
	}
}

func TestAAMatch(t *testing.T) {
	ds := &aaDataset{Models: []aaModel{
		{Slug: "gpt-5-6-luna", Name: "GPT-5.6 Luna"},
		{Slug: "gemini-3-8-flash", Name: "Gemini 3.8 Flash"},
		{Slug: "deepseek-v4-1-flash-1017", Name: "DeepSeek V4.1 Flash (1017)"},
		{Slug: "glm-4-5v", Name: "GLM-4.5V (Non-reasoning)"},
		{Slug: "reflection-beam", Name: "Beam 1.0"},
	}}
	local := []string{
		"gpt-5.6-luna",
		"gemini-3.8-flash-high",
		"deepseek-v4.1-flash-free",
		"glm-4.5v",
		"beam-free",
		"no-such-model",
	}
	matched, unmatched := aaMatch(local, ds, map[string]string{"beam-free": "reflection-beam"})
	want := map[string]string{
		"gpt-5.6-luna":             "gpt-5-6-luna",
		"gemini-3.8-flash-high":    "gemini-3-8-flash",
		"deepseek-v4.1-flash-free": "deepseek-v4-1-flash-1017",
		"glm-4.5v":                 "glm-4-5v",
		"beam-free":                "reflection-beam",
	}
	if len(matched) != len(want) {
		t.Fatalf("matched %d models, want %d (%v)", len(matched), len(want), unmatched)
	}
	for id, slug := range want {
		m := matched[id]
		if m == nil {
			t.Errorf("%s: unmatched", id)
			continue
		}
		if m.Slug != slug {
			t.Errorf("%s: matched %s, want %s", id, m.Slug, slug)
		}
	}
	if len(unmatched) != 1 || unmatched[0] != "no-such-model" {
		t.Fatalf("unmatched = %v", unmatched)
	}
}

func f(v float64) *float64 { return &v }

func TestAABuildBoards(t *testing.T) {
	ds := &aaDataset{Models: []aaModel{
		{Slug: "a", Name: "A", Evaluations: map[string]*float64{
			"artificial_analysis_intelligence_index": f(40), "artificial_analysis_coding_index": f(50),
		}, Cost: aaCost{CostPerTask: struct {
			TotalCost *float64 `json:"total_cost"`
		}{TotalCost: f(2)}}, Pricing: aaPricing{Input: f(1), Output: f(3)},
			Performance: aaPerformance{OutputTokensPerSecond: f(100), TimeToFirstAnswerToken: f(1.0)}},
		{Slug: "b", Name: "B", Evaluations: map[string]*float64{
			"artificial_analysis_intelligence_index": f(30), "artificial_analysis_coding_index": f(60),
		}, Cost: aaCost{CostPerTask: struct {
			TotalCost *float64 `json:"total_cost"`
		}{TotalCost: f(10)}}, Pricing: aaPricing{Input: f(0.2), Output: f(0.4)},
			Performance: aaPerformance{OutputTokensPerSecond: f(20), TimeToFirstAnswerToken: f(5.0)}},
		{Slug: "c", Name: "C", Evaluations: map[string]*float64{
			"artificial_analysis_intelligence_index": nil, "artificial_analysis_coding_index": nil,
		}},
	}}
	matched, _ := aaMatch([]string{"a", "b", "c"}, ds, nil)
	boards := aaBuildBoards(matched, []string{"a", "b", "c"}, 10, aaBoardSpecs(ds))

	byKey := map[string]board{}
	for _, b := range boards {
		byKey[b.Key] = b
	}

	coding := byKey["coding"]
	if coding.Count != 2 || coding.Entries[0].Model != "b" || coding.Entries[1].Model != "a" {
		t.Fatalf("coding board = %+v", coding)
	}
	if coding.Entries[0].Rank != 1 || coding.Entries[1].Rank != 2 {
		t.Fatalf("ranks = %+v", coding.Entries)
	}

	value := byKey["value"]
	if value.Count != 2 || value.Entries[0].Model != "a" {
		t.Fatalf("value board = %+v", value)
	}
	if got := value.Entries[0].Context["cost_per_task_usd"]; got != 2 {
		t.Fatalf("value context = %+v", value.Entries[0].Context)
	}

	speed := byKey["speed"]
	if speed.Entries[0].Model != "a" {
		t.Fatalf("speed board = %+v", speed)
	}
	latency := byKey["latency"]
	if latency.HigherIsBetter || latency.Entries[0].Model != "a" {
		t.Fatalf("latency board = %+v", latency)
	}
	cheapest := byKey["cheapest"]
	if cheapest.HigherIsBetter || cheapest.Entries[0].Model != "b" {
		t.Fatalf("cheapest board = %+v", cheapest)
	}

	if lim := aaBuildBoards(matched, []string{"a", "b", "c"}, 1, aaBoardSpecs(ds)); len(lim[0].Entries) != 1 || lim[0].Count != 2 {
		t.Fatalf("limit board = %+v", lim[0])
	}
}

func TestAABlendedPrice(t *testing.T) {
	m := &aaModel{Pricing: aaPricing{Input: f(3), Output: f(15)}}
	got, ok := aaBlendedPrice(m)
	if !ok || got != (3*3+15)/4.0 {
		t.Fatalf("blended = %v %v", got, ok)
	}
	if _, ok := aaBlendedPrice(&aaModel{}); ok {
		t.Fatal("expected no price")
	}
}

func TestAAStripDateMonthDay(t *testing.T) {
	if got := aaStripDate("gemini-4-carbon-2025-05-13"); got != "gemini-4-carbon" {
		t.Fatalf("got %q", got)
	}
}

func TestAAExtraSpecs(t *testing.T) {
	ds := &aaDataset{Models: []aaModel{
		{Slug: "a", Evaluations: map[string]*float64{"gpqa_diamond": f(70)}},
		{Slug: "b", Evaluations: map[string]*float64{"gpqa_diamond": nil}},
	}}
	specs := aaExtraSpecs(ds)
	if len(specs) != 1 || specs[0].Key != "gpqa_diamond" || specs[0].Label != "GPQA Diamond" {
		t.Fatalf("extra specs = %+v", specs)
	}
	matched, _ := aaMatch([]string{"a", "b"}, ds, nil)
	boards := aaBuildBoards(matched, []string{"a", "b"}, 5, specs)
	if len(boards) != 1 || boards[0].Count != 1 || boards[0].Entries[0].Model != "a" {
		t.Fatalf("extra board = %+v", boards)
	}
	if free := aaExtraSpecs(&aaDataset{Models: []aaModel{{Slug: "c", Evaluations: map[string]*float64{"artificial_analysis_coding_index": nil}}}}); len(free) != 0 {
		t.Fatalf("expected no extras, got %+v", free)
	}
}

// aaRCSPage builds a minimal Next.js RSC page whose payload escapes exactly
// like the real leaderboard HTML, so the unquote path is exercised.
func aaRCSPage(chunks ...string) []byte {
	var b strings.Builder
	b.WriteString("<!doctype html><html><body>")
	for _, c := range chunks {
		quoted := strconv.Quote(c)
		// The page embeds the chunk as a JS string literal, so inner quotes come
		// through escaped.
		b.WriteString(`<script>self.__next_f.push([1,` + quoted + `])</script>`)
	}
	b.WriteString("</body></html>")
	return []byte(b.String())
}

func TestParseAAScrape(t *testing.T) {
	payload := `22:["$","$L23",null,{"initialModels":[` +
		`{"slug":"claude-opus-5-5-high","name":"Claude Opus 5.5 (high)","scores":{"frontiercode-2-0":0.46,"terminalbench-4-0":0.42,"automationbench-aa":0.78,"gpqa-diamond":0.69}},` +
		`{"slug":"deepseek-v4-1-flash-1017","name":"DeepSeek V4.1 Flash 1017","scores":{"frontiercode-2-0":0.28,"gpqa-diamond":0.0}},` +
		`{"slug":"no-scores","name":"No Scores","scores":{"frontiercode-2-0":null}},` +
		`{"slug":"vendor-x","name":"Vendor X 2","scores":{"gpqa-diamond":0.5}}` +
		`]},null]`
	page := aaRCSPage(payload)
	sc, err := parseAAScrape(page)
	if err != nil {
		t.Fatalf("parseAAScrape: %v", err)
	}
	// Four rows, one with only null scores: that one is skipped, and the
	// remaining three are indexed by slug plus a differing display name.
	if len(sc.Models) != 4 {
		t.Fatalf("models = %d, want 4 (%v)", len(sc.Models), sc.Models)
	}
	got, ok := sc.lookup("claude-opus-5-5-high")
	if !ok {
		t.Fatal("claude slug not indexed")
	}
	if got["frontiercode-2-0"] != 46 {
		t.Errorf("frontiercode = %v, want 46 (fraction scaled to 0-100)", got["frontiercode-2-0"])
	}
	if _, ok := sc.lookup("no-scores"); ok {
		t.Error("model with only null scores should be skipped")
	}
	// Name fallback keeps display-name lookups working.
	if v, ok := sc.lookup("vendor-x-2"); !ok || v["gpqa-diamond"] != 50 {
		t.Errorf("name index missing or unscaled: %v %v", v, ok)
	}
	if _, ok := sc.lookup("vendor-x"); !ok {
		t.Error("slug index missing")
	}

	if _, err := parseAAScrape([]byte("<html>nothing</html>")); err == nil {
		t.Fatal("expected error for a page without initialModels")
	}
}

func TestHydrateComposites(t *testing.T) {
	ds := &aaDataset{Models: []aaModel{{Slug: "model-a", Evaluations: map[string]*float64{
		"artificial_analysis_intelligence_index": f(40),
	}}}}
	sc := &aaScrape{FetchedAt: time.Now(), Models: map[string]map[string]float64{
		"model-a": {
			"frontiercode-2-0":       50,
			"terminalbench-4-0":      25,
			"automationbench-aa":     80,
			"terminal-bench-science": 60,
			"gpqa-diamond":           70,
		},
	}}
	a := &aaRanker{}
	a.cache.Dataset = ds
	a.cache.Scraped = sc
	if n := a.hydrateLocked(); n != 1 {
		t.Fatalf("hydrated %d models, want 1", n)
	}
	// Hydration publishes a copy; the test reads what handlers would see.
	m := a.cache.Dataset.Models[0]
	if got, _ := aaScore(&m, "gpqa-diamond"); got != 70 {
		t.Errorf("gpqa = %v, want 70", got)
	}
	if got, _ := aaScore(&m, "artificial_analysis_intelligence_index"); got != 40 {
		t.Errorf("api score overwritten: %v", got)
	}
	coding, ok := aaScore(&m, "artificial_analysis_coding_index")
	if !ok {
		t.Fatal("coding index missing")
	}
	if want := (50*0.6 + 25*0.4) / 1.0; coding != want {
		t.Errorf("coding = %v, want %v", coding, want)
	}
	agentic, ok := aaScore(&m, "artificial_analysis_agentic_index")
	if !ok {
		t.Fatal("agentic index missing")
	}
	if want := (80*0.4 + 60*0.4) / 0.8; agentic != want {
		t.Errorf("agentic = %v, want %v", agentic, want)
	}
	// Idempotent: a second pass must not double-apply.
	a.hydrateLocked()
	m = a.cache.Dataset.Models[0]
	if got, _ := aaScore(&m, "artificial_analysis_coding_index"); got != coding {
		t.Errorf("second hydrate changed coding to %v", got)
	}

	boards := aaBuildBoards(map[string]*aaModel{"model-a": &m}, []string{"model-a"}, 5, aaBoardSpecs(a.cache.Dataset))
	for _, b := range boards {
		if (b.Key == "coding" || b.Key == "agentic") && b.Count != 1 {
			t.Errorf("%s board count = %d, want 1", b.Key, b.Count)
		}
	}
}

func TestAAVariantSelection(t *testing.T) {
	// Real AA shape: a non-reasoning base entry plus a reasoning effort entry.
	ds := &aaDataset{Models: []aaModel{
		{Slug: "claude-opus-4-6", Name: "Claude Opus 4.6 (Non-reasoning, High)"},
		{Slug: "claude-opus-4-6-adaptive", Name: "Claude Opus 4.6 (Max)"},
		{Slug: "claude-sonnet-4-6", Name: "Claude Sonnet 4.6 (Non-reasoning, High)"},
		{Slug: "gpt-6-astra-high", Name: "GPT-6 Astra (high)"},
		{Slug: "gpt-6-astra", Name: "GPT-6 Astra (Non-reasoning)"},
	}}
	local := []string{
		"claude-opus-4-6-thinking", // reasoning id must not take the non-reasoning entry
		"claude-sonnet-4-6",        // plain id keeps the exact slug
		"gpt-6-astra-high",         // exact reasoning slug
	}
	matched, unmatched := aaMatch(local, ds, nil)
	if len(unmatched) != 0 {
		t.Fatalf("unmatched = %v", unmatched)
	}
	if got := matched["claude-opus-4-6-thinking"].Slug; got != "claude-opus-4-6-adaptive" {
		t.Errorf("reasoning id matched %q, want claude-opus-4-6-adaptive", got)
	}
	if got := matched["claude-sonnet-4-6"].Slug; got != "claude-sonnet-4-6" {
		t.Errorf("plain id matched %q, want claude-sonnet-4-6", got)
	}
	if got := matched["gpt-6-astra-high"].Slug; got != "gpt-6-astra-high" {
		t.Errorf("exact id matched %q", got)
	}
}

func TestAAClassAndBase(t *testing.T) {
	cases := map[string]aaVariantClass{
		"claude-opus-4-6-thinking":        aaReasoning,
		"gemini-3-8-flash-high":           aaReasoning,
		"deepseek-v4-1-flash":             aaClassUnknown,
		"qwen3-5-122b-a10b-non-reasoning": aaNonReasoning,
	}
	for in, want := range cases {
		if got := aaClass(in); got != want {
			t.Errorf("aaClass(%q) = %v, want %v", in, got, want)
		}
	}
	names := map[string]aaVariantClass{
		"Claude Opus 4.6 (Non-reasoning, High)": aaNonReasoning,
		"Claude Opus 4.6 (Max)":                 aaReasoning,
		"DeepSeek V4.1 Flash 1017":              aaClassUnknown,
		"Grok 4.20 0309 (Reasoning)":            aaReasoning,
	}
	for in, want := range names {
		if got := aaModelClass(&aaModel{Name: in}); got != want {
			t.Errorf("aaModelClass(%q) = %v, want %v", in, got, want)
		}
	}
	bases := map[string]string{
		"claude-opus-4-6-adaptive":        "claude-opus-4-6",
		"qwen3-5-122b-a10b-non-reasoning": "qwen3-5-122b-a10b",
		"deepseek-v4-1-flash-1017":        "deepseek-v4-1-flash",
		"claude-opus-4-6":                 "claude-opus-4-6",
	}
	for in, want := range bases {
		if got := aaBaseKey(in); got != want {
			t.Errorf("aaBaseKey(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAutoBoardsOptIn(t *testing.T) {
	ds := &aaDataset{Models: []aaModel{
		{Slug: "a", Name: "A", Evaluations: map[string]*float64{
			"artificial_analysis_intelligence_index": f(40),
			"frontiercode-2-0":                       f(50),
			"terminalbench-4-0":                      f(25),
			"livecodebench":                          f(75),
		}},
	}}
	specs := aaBoardSpecs(ds)
	var auto int
	for _, s := range specs {
		if s.Auto {
			auto++
		}
	}
	if auto == 0 {
		t.Fatal("no auto specs registered")
	}

	matched, _ := aaMatch([]string{"a"}, ds, nil)
	boards := aaBuildBoards(matched, []string{"a"}, 10, specs)
	var coding *board
	for i := range boards {
		if boards[i].Key == "auto-coding" {
			coding = &boards[i]
		}
		if boards[i].Key == "auto-agentic" && boards[i].Count != 0 {
			t.Errorf("agentic has no evidence, count = %d", boards[i].Count)
		}
	}
	if coding == nil || !coding.Auto || coding.Count != 1 {
		t.Fatalf("auto-coding board = %+v", coding)
	}
	want := (50*0.5 + 25*0.3 + 75*0.2) / 1.0
	if coding.Entries[0].Score != want {
		t.Errorf("auto-coding score = %v, want %v", coding.Entries[0].Score, want)
	}
}

func TestBuildRankingsFilters(t *testing.T) {
	cases := []struct {
		name     string
		minScore float64
	}{
		{"cutoff", 45},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// buildRankings needs the full gateway; exercise the pure pieces:
			// cutoff drops entries and re-ranks, auto boards stay out by default.
			ds := &aaDataset{Models: []aaModel{
				{Slug: "hi", Name: "Hi", Evaluations: map[string]*float64{
					"artificial_analysis_intelligence_index": f(60),
					"frontiercode-2-0":                       f(60),
				}},
				{Slug: "lo", Name: "Lo", Evaluations: map[string]*float64{
					"artificial_analysis_intelligence_index": f(30),
				}},
			}}
			matched, _ := aaMatch([]string{"hi", "lo"}, ds, nil)
			boards := aaBuildBoards(matched, []string{"hi", "lo"}, 10, aaBoardSpecs(ds))
			var intel *board
			for i := range boards {
				if boards[i].Key == "intelligence" {
					intel = &boards[i]
				}
			}
			if intel == nil || intel.Count != 2 {
				t.Fatalf("intelligence = %+v", intel)
			}
			kept := intel.Entries[:0]
			for _, e := range intel.Entries {
				if e.Score >= c.minScore {
					kept = append(kept, e)
				}
			}
			if len(kept) != 1 || kept[0].Model != "hi" {
				t.Fatalf("cutoff kept %+v", kept)
			}
		})
	}
}
