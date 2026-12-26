package main

// Artificial Analysis rankings.
//
// The proxy already knows which models it serves (the merged /v1/models
// catalog). This file joins that catalog against Artificial Analysis' public
// data API and publishes ranked leaderboards per benchmark family, so a client
// can ask "which of the models behind this proxy is best at coding?" instead of
// guessing from model names.
//
// Quota discipline is the design constraint: the free AA key allows 100
// requests per 24h, and the whole dataset takes 4 paginated calls. So the
// dataset is fetched at most once per TTL (24h by default), persisted to disk
// so a container restart does not re-spend quota, and a hard request budget
// (default 24/24h) caps runaway loops. Failures serve the stale cache.
//
// Account tier matters: the free tier exposes the nine Artificial Analysis
// indices (intelligence, coding, agentic, finance, strategy, legal, healthcare,
// engineering, economics) and no per-benchmark scores such as GPQA Diamond.
// Asking for those yields a clear error rather than a silently empty board.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const aaAPIBase = "https://artificialanalysis.ai/api/v2"

// ---------------------------------------------------------------- aa dataset

// aaModel is the free-tier language model shape. Numeric fields are pointers
// because AA deliberately returns null for models it has not evaluated.
type aaModel struct {
	ID            string              `json:"id"`
	Name          string              `json:"name"`
	Slug          string              `json:"slug"`
	ReleaseDate   string              `json:"release_date"`
	Creator       aaCreator           `json:"model_creator"`
	Evaluations   map[string]*float64 `json:"evaluations"`
	Cost          aaCost              `json:"artificial_analysis_intelligence_index_cost"`
	Pricing       aaPricing           `json:"pricing"`
	Performance   aaPerformance       `json:"performance"`
	PerformanceV3 aaPerformanceV3     `json:"performance_v3"`
}

type aaCreator struct {
	Name string `json:"name"`
}

type aaCost struct {
	TotalCost   *float64 `json:"total_cost"`
	CostPerTask struct {
		TotalCost *float64 `json:"total_cost"`
	} `json:"cost_per_task"`
}

type aaPricing struct {
	Input      *float64 `json:"price_1m_input_tokens"`
	Output     *float64 `json:"price_1m_output_tokens"`
	CacheHit   *float64 `json:"price_1m_cache_hit_tokens"`
	CacheWrite *float64 `json:"price_1m_cache_write_tokens"`
}

type aaPerformance struct {
	OutputTokensPerSecond  *float64 `json:"median_output_tokens_per_second"`
	TimeToFirstToken       *float64 `json:"median_time_to_first_token_seconds"`
	TimeToFirstAnswerToken *float64 `json:"median_time_to_first_answer_token_seconds"`
	EndToEndResponseTime   *float64 `json:"median_end_to_end_response_time_seconds"`
}

type aaPerformanceV3 struct {
	MeanOutputTokensPerSecond  *float64 `json:"mean_output_tokens_per_second"`
	MeanTimeToFirstToken       *float64 `json:"mean_time_to_first_token_seconds"`
	MeanTimeToFirstAnswerToken *float64 `json:"mean_time_to_first_answer_token_seconds"`
}

type aaPage struct {
	Tier                string  `json:"tier"`
	IntelligenceVersion float64 `json:"intelligence_index_version"`
	Pagination          struct {
		Page       int  `json:"page"`
		PageSize   int  `json:"page_size"`
		TotalPages int  `json:"total_pages"`
		HasMore    bool `json:"has_more"`
	} `json:"pagination"`
	Data []aaModel `json:"data"`
}

type aaDataset struct {
	Tier         string    `json:"tier"`
	IndexVersion float64   `json:"index_version"`
	FetchedAt    time.Time `json:"fetched_at"`
	Requests     int       `json:"requests"`
	Models       []aaModel `json:"models"`
}

type aaBudget struct {
	WindowStart time.Time `json:"window_start"`
	Count       int       `json:"count"`
}

type aaCacheFile struct {
	Dataset *aaDataset `json:"dataset,omitempty"`
	Budget  aaBudget   `json:"budget"`
	// Scraped holds per-benchmark scores lifted from the AA website, which the
	// free API tier does not expose. It is refreshed independently of the API
	// dataset so a scrape retry never spends API quota.
	Scraped *aaScrape `json:"scraped,omitempty"`
}

// aaScrape is the website evaluation payload: model key -> benchmark -> score.
// Scores are stored as published (mostly 0..1 fractions, some Elo values).
type aaScrape struct {
	FetchedAt time.Time                     `json:"fetched_at"`
	Models    map[string]map[string]float64 `json:"models"`
	Sources   map[string]string             `json:"sources,omitempty"`
}

// ---------------------------------------------------------------- categories

type aaCategory struct {
	Key    string
	Label  string
	Field  string
	Metric string
}

// aaCategories are the free-tier indices. Order is the order boards are
// published in.
var aaCategories = []aaCategory{
	{"intelligence", "Intelligence", "artificial_analysis_intelligence_index", "Artificial Analysis Intelligence Index (v5.x), higher is better"},
	{"coding", "Coding", "artificial_analysis_coding_index", "Coding capability index (0-100): FrontierCode 2.0 (60%) + Terminal-Bench 4.0 (40% of weight), from the AA leaderboard, higher is better"},
	{"agentic", "Agentic", "artificial_analysis_agentic_index", "Agentic capability index (0-100): AutomationBench-AA + Terminal-Bench-Science + ITBench-AA, from the AA leaderboard, higher is better"},
	{"finance", "Finance & Accounting", "artificial_analysis_finance_and_accounting_index", "Finance & Accounting Capability Index, higher is better"},
	{"strategy", "Strategy & Ops", "artificial_analysis_strategy_and_ops_index", "Strategy & Ops Capability Index, higher is better"},
	{"legal", "Legal", "artificial_analysis_legal_index", "Legal Capability Index, higher is better"},
	{"healthcare", "Healthcare", "artificial_analysis_healthcare_and_medical_index", "Healthcare & Medical Capability Index, higher is better"},
	{"engineering", "Engineering", "artificial_analysis_engineering_index", "Engineering Capability Index, higher is better"},
	{"economics", "Economics", "artificial_analysis_economics_index", "Economics Capability Index, higher is better"},
}

func aaCategoryByKey(k string) (aaCategory, bool) {
	for _, c := range aaCategories {
		if c.Key == k {
			return c, true
		}
	}
	return aaCategory{}, false
}

// aaDefaultAliases covers the handful of catalog ids whose lane decoration
// hides the AA name. Anything else is left unmatched and reported, because a
// wrong ranking is worse than a missing one.
var aaDefaultAliases = map[string]string{
	"beam-free":                "reflection-beam",
	"reflection/beam-free":     "reflection-beam",
	"deepseek-v4.1-flash-free": "deepseek-v4-1-flash-1017",
}

const aaWebBoardURL = "https://artificialanalysis.ai/leaderboards/models"

// aaPushRe matches one React Server Component payload chunk. Each chunk is a
// JavaScript string literal, so its contents still carry JS escapes.
var aaPushRe = regexp.MustCompile(`self\.__next_f\.push\(\[1,"((?:[^"\\]|\\.)*)"\]\)`)

// aaCodingBench and aaAgenticBench are AA's own v5 composition: coding is
// FrontierCode 2.0 (15%) plus Terminal-Bench 4.0 (10%) of the 100-point index,
// rescaled to a standalone 0-100 capability score.
var aaCodingBench = []struct {
	Key string
	W   float64
}{{"frontiercode-2-0", 0.6}, {"terminalbench-4-0", 0.4}}

var aaAgenticBench = []struct {
	Key string
	W   float64
}{{"automationbench-aa", 0.4}, {"terminal-bench-science", 0.4}, {"itbench-aa", 0.2}}

// fetchAAScrape pulls the leaderboard page and returns the evaluation table the
// free API tier withholds. One unauthenticated GET, no AA quota.
func (a *aaRanker) fetchAAScrape(ctx context.Context) (*aaScrape, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, aaWebBoardURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; switchboard-rankings)")
	req.Header.Set("Accept", "text/html")
	resp, err := a.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("aa: scrape: status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, err
	}
	return parseAAScrape(body)
}

// parseAAScrape walks the RSC chunks, decodes each JS string literal, and reads
// the initialModels array with a streaming decoder (no bracket counting).
func parseAAScrape(page []byte) (*aaScrape, error) {
	var text strings.Builder
	for _, m := range aaPushRe.FindAllSubmatch(page, -1) {
		unq, err := strconv.Unquote(`"` + string(m[1]) + `"`)
		if err != nil {
			continue
		}
		text.WriteString(unq)
	}
	raw := text.String()

	const marker = `"initialModels":[`
	idx := strings.Index(raw, marker)
	if idx < 0 {
		return nil, errors.New("aa: scrape: initialModels not found")
	}
	dec := json.NewDecoder(strings.NewReader(raw[idx+len(marker)-1:]))
	var rows []struct {
		Slug   string              `json:"slug"`
		Name   string              `json:"name"`
		Scores map[string]*float64 `json:"scores"`
	}
	if err := dec.Decode(&rows); err != nil {
		return nil, fmt.Errorf("aa: scrape: decode: %w", err)
	}
	if len(rows) == 0 {
		return nil, errors.New("aa: scrape: empty model list")
	}

	out := &aaScrape{
		FetchedAt: time.Now().UTC(),
		Models:    make(map[string]map[string]float64, len(rows)*2),
		Sources:   map[string]string{},
	}
	for _, r := range rows {
		scores := make(map[string]float64, len(r.Scores))
		for k, v := range r.Scores {
			if v == nil {
				continue
			}
			// Fractions become 0-100 index points; Elo-style values pass through.
			if s := *v; s >= 0 && s <= 1 {
				scores[k] = s * 100
			} else {
				scores[k] = *v
			}
		}
		if len(scores) == 0 {
			continue
		}
		if k := aaNorm(r.Slug); k != "" {
			out.Models[k] = scores
			out.Sources[k] = "slug"
		}
		if k := aaNorm(r.Name); k != "" {
			if _, ok := out.Models[k]; !ok {
				out.Models[k] = scores
				out.Sources[k] = "name"
			}
		}
	}
	return out, nil
}

// firstOf returns the first known score among keys.
func (s *aaScrape) lookup(keys ...string) (map[string]float64, bool) {
	for _, k := range keys {
		if k == "" {
			continue
		}
		if v, ok := s.Models[k]; ok && len(v) > 0 {
			return v, true
		}
	}
	return nil, false
}

// composite blends weighted benchmarks into one 0-100 score.
func composite(scores map[string]float64, parts []struct {
	Key string
	W   float64
}) (float64, bool) {
	sum, wsum := 0.0, 0.0
	for _, p := range parts {
		v, ok := scores[p.Key]
		if !ok {
			continue
		}
		sum += v * p.W
		wsum += p.W
	}
	if wsum == 0 {
		return 0, false
	}
	return sum / wsum, true
}

// ---------------------------------------------------------------- ranker

type aaRanker struct {
	key    string
	path   string
	ttl    time.Duration
	budget int
	alias  map[string]string
	client *http.Client

	mu           sync.Mutex
	am           sync.RWMutex
	cache        aaCacheFile
	lastErr      string
	inflight     bool
	scraping     bool
	scrapeFailAt time.Time
}

// aaScrapeRetry is how long a failed scrape waits before another attempt, so a
// broken AA site is not hammered by every request that notices staleness.
const aaScrapeRetry = 5 * time.Minute

func newAARanker(cfg config, client *http.Client) *aaRanker {
	a := &aaRanker{
		key:    cfg.aaKey,
		path:   cfg.aaCache,
		ttl:    cfg.aaTTL,
		budget: cfg.aaBudget,
		alias:  map[string]string{},
		client: client,
	}
	for id, slug := range aaDefaultAliases {
		a.alias[id] = slug
	}
	for _, spec := range cfg.aaAliases {
		id, slug, ok := strings.Cut(spec, "=")
		if !ok || id == "" || slug == "" {
			continue
		}
		a.alias[id] = slug
	}
	a.load()
	return a
}

func (a *aaRanker) enabled() bool { return a != nil && a.key != "" }

// aliases returns a copy of the model-id -> AA slug map. The dashboard can
// change it at runtime, so every read takes the lock.
func (a *aaRanker) aliases() map[string]string {
	a.am.RLock()
	defer a.am.RUnlock()
	out := make(map[string]string, len(a.alias))
	for k, v := range a.alias {
		out[k] = v
	}
	return out
}

func (a *aaRanker) setAliases(m map[string]string) {
	merged := make(map[string]string, len(m)+len(aaDefaultAliases))
	for id, slug := range aaDefaultAliases {
		merged[id] = slug
	}
	for id, slug := range m {
		merged[id] = slug
	}
	a.am.Lock()
	a.alias = merged
	a.am.Unlock()
}

// load reads the persisted cache. A missing or corrupt file is not fatal: the
// first refresh just spends its four requests.
func (a *aaRanker) load() {
	if a.path == "" {
		return
	}
	b, err := os.ReadFile(a.path)
	if err != nil {
		return
	}
	var c aaCacheFile
	if json.Unmarshal(b, &c) != nil {
		return
	}
	a.mu.Lock()
	a.cache = c
	// Older caches predate the scrape hydration; rebuild the derived indices
	// from whatever benchmark scores were persisted.
	if a.hydrateLocked() > 0 {
		a.saveLocked()
	}
	a.mu.Unlock()
}

func (a *aaRanker) saveLocked() {
	if a.path == "" {
		return
	}
	b, err := json.Marshal(a.cache)
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(a.path), 0o755); err != nil {
		log.Printf("aa: cache dir: %v", err)
		return
	}
	tmp := a.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		log.Printf("aa: cache write: %v", err)
		return
	}
	if err := os.Rename(tmp, a.path); err != nil {
		log.Printf("aa: cache rename: %v", err)
	}
}

func (a *aaRanker) stale() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.staleLocked()
}

func (a *aaRanker) staleLocked() bool {
	if a.cache.Dataset == nil || len(a.cache.Dataset.Models) == 0 {
		return true
	}
	return time.Since(a.cache.Dataset.FetchedAt) > a.ttl
}

// dataset returns the cached dataset plus the time it was fetched.
func (a *aaRanker) dataset() (*aaDataset, bool) {
	if !a.enabled() {
		return nil, false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cache.Dataset, a.cache.Dataset != nil
}

func (a *aaRanker) meta() (age time.Duration, lastErr string, inflight bool, budgetLeft int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cache.Dataset != nil {
		age = time.Since(a.cache.Dataset.FetchedAt)
	}
	left := a.budget
	if left > 0 {
		left = a.budget - a.cache.Budget.Count
		if left < 0 {
			left = 0
		}
	}
	return age, a.lastErr, a.inflight, left
}

func (a *aaRanker) budgetOKLocked(now time.Time) bool {
	if a.budget <= 0 {
		return true
	}
	if now.Sub(a.cache.Budget.WindowStart) > 24*time.Hour || a.cache.Budget.WindowStart.IsZero() {
		a.cache.Budget = aaBudget{WindowStart: now}
	}
	return a.cache.Budget.Count < a.budget
}

// start loads the cache and keeps it warm. Refresh is lazy: a cold start does
// not block serving, and a failed fetch retries on the next tick.
func (a *aaRanker) start() {
	if !a.enabled() {
		log.Printf("aa: rankings disabled (no AA_API_KEY)")
		return
	}
	a.mu.Lock()
	have := a.cache.Dataset != nil
	a.mu.Unlock()
	if have {
		d, _ := a.dataset()
		log.Printf("aa: cache loaded, %d models, tier %s, age %s", len(d.Models), d.Tier, time.Since(d.FetchedAt).Round(time.Minute))
	}
	go func() {
		if a.stale() {
			if err := a.refresh(false); err != nil {
				log.Printf("aa: initial refresh: %v", err)
			}
		}
		if a.scrapeStale() {
			if err := a.refreshScrape(false); err != nil {
				log.Printf("aa: initial scrape: %v", err)
			}
		}
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		for range t.C {
			if a.stale() {
				if err := a.refresh(false); err != nil {
					log.Printf("aa: refresh: %v", err)
				}
			}
			if a.scrapeStale() {
				if err := a.refreshScrape(false); err != nil {
					log.Printf("aa: scrape: %v", err)
				}
			}
		}
	}()
}

var errAABusy = errors.New("aa: refresh already in flight")

// refresh pulls the whole dataset, one request per page. force bypasses the TTL
// but never the request budget.
func (a *aaRanker) refresh(force bool) error {
	if !a.enabled() {
		return errors.New("aa: rankings disabled")
	}
	a.mu.Lock()
	if a.inflight {
		a.mu.Unlock()
		return errAABusy
	}
	if !force && !a.staleLocked() {
		a.mu.Unlock()
		return nil
	}
	now := time.Now().UTC()
	if !a.budgetOKLocked(now) {
		a.lastErr = "request budget exhausted"
		a.saveLocked()
		a.mu.Unlock()
		return errors.New("aa: request budget exhausted")
	}
	a.inflight = true
	a.mu.Unlock()

	ds, reqs, err := a.fetchAll(context.Background())

	a.mu.Lock()
	defer a.mu.Unlock()
	a.inflight = false
	if err == nil && len(ds.Models) > 0 {
		ds.Requests = reqs
		a.cache.Dataset = ds
		a.lastErr = ""
		a.cache.Budget.Count += reqs
		a.hydrateLocked()
		a.saveLocked()
		log.Printf("aa: refreshed %d models, tier %s, %d requests (budget %d used)", len(ds.Models), ds.Tier, reqs, a.cache.Budget.Count)
		return nil
	}
	// Count what was actually spent even when the fetch failed.
	a.cache.Budget.Count += reqs
	a.lastErr = "fetch failed"
	if err != nil {
		a.lastErr = err.Error()
	}
	a.saveLocked()
	return err
}

func (a *aaRanker) fetchAll(ctx context.Context) (*aaDataset, int, error) {
	var models []aaModel
	tier := ""
	ver := 0.0
	reqs := 0
	for page := 1; page <= 10; page++ {
		u := fmt.Sprintf("%s/language/models/free?page=%d", aaAPIBase, page)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return nil, reqs, err
		}
		req.Header.Set("x-api-key", a.key)
		req.Header.Set("Accept", "application/json")
		resp, err := a.client.Do(req)
		reqs++
		if err != nil {
			return nil, reqs, fmt.Errorf("aa: page %d: %w", page, err)
		}
		body, rerr := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
		resp.Body.Close()
		if rerr != nil {
			return nil, reqs, fmt.Errorf("aa: page %d read: %w", page, rerr)
		}
		if resp.StatusCode != http.StatusOK {
			return nil, reqs, fmt.Errorf("aa: page %d: status %d: %s", page, resp.StatusCode, aaSnippet(body))
		}
		var pg aaPage
		if err := json.Unmarshal(body, &pg); err != nil {
			return nil, reqs, fmt.Errorf("aa: page %d decode: %w", page, err)
		}
		if pg.Tier != "" {
			tier = pg.Tier
		}
		if pg.IntelligenceVersion != 0 {
			ver = pg.IntelligenceVersion
		}

		models = append(models, pg.Data...)
		if !pg.Pagination.HasMore || pg.Pagination.Page >= pg.Pagination.TotalPages || len(pg.Data) == 0 {
			break
		}
	}
	if len(models) == 0 {
		return nil, reqs, errors.New("aa: empty dataset")
	}
	return &aaDataset{Tier: tier, IndexVersion: ver, FetchedAt: time.Now().UTC(), Models: models}, reqs, nil
}

// scrapeMeta reports when the website benchmark table was captured and how
// many models it covers.
func (a *aaRanker) scrapeMeta() (at time.Time, models int, ok bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cache.Scraped == nil || len(a.cache.Scraped.Models) == 0 {
		return time.Time{}, 0, false
	}
	return a.cache.Scraped.FetchedAt, len(a.cache.Scraped.Models), true
}

// scrapeStale reports whether the website evaluation table needs a refresh.
// It has its own TTL because it costs no AA quota.
func (a *aaRanker) scrapeStale() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.scrapeStaleLocked()
}

func (a *aaRanker) scrapeStaleLocked() bool {
	if a.cache.Scraped == nil || len(a.cache.Scraped.Models) == 0 {
		return true
	}
	ttl := a.ttl
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}
	return time.Since(a.cache.Scraped.FetchedAt) > ttl
}

// refreshScrape fetches the website evaluation table and re-hydrates the cached
// dataset with it. force bypasses the scrape TTL only; AA quota is untouched.
func (a *aaRanker) refreshScrape(force bool) error {
	if !a.enabled() {
		return errors.New("aa: rankings disabled")
	}
	a.mu.Lock()
	if a.scraping {
		a.mu.Unlock()
		return errAABusy
	}
	if !force {
		if !a.scrapeStaleLocked() {
			a.mu.Unlock()
			return nil
		}
		if !a.scrapeFailAt.IsZero() && time.Since(a.scrapeFailAt) < aaScrapeRetry {
			a.mu.Unlock()
			return nil
		}
	}
	a.scraping = true
	a.mu.Unlock()

	sc, err := a.fetchAAScrape(context.Background())

	a.mu.Lock()
	a.scraping = false
	if err != nil {
		a.scrapeFailAt = time.Now()
		a.lastErr = "scrape: " + err.Error()
		a.saveLocked()
		a.mu.Unlock()
		return err
	}
	a.scrapeFailAt = time.Time{}
	a.cache.Scraped = sc
	applied := a.hydrateLocked()
	a.saveLocked()
	a.mu.Unlock()
	log.Printf("aa: scraped %d models with benchmark scores, hydrated %d catalog entries", len(sc.Models), applied)
	return nil
}

// hydrateLocked folds the scraped benchmark scores into the cached dataset and
// derives the coding and agentic indices AA no longer returns over the API.
// It is idempotent and reports how many models gained scores.
func (a *aaRanker) hydrateLocked() int {
	ds, sc := a.cache.Dataset, a.cache.Scraped
	if ds == nil || sc == nil || len(sc.Models) == 0 {
		return 0
	}
	// Handlers read the published dataset without a lock, so hydration builds a
	// fresh copy and swaps the pointer instead of mutating maps in place.
	out := &aaDataset{
		Tier: ds.Tier, IndexVersion: ds.IndexVersion,
		FetchedAt: ds.FetchedAt, Requests: ds.Requests,
		Models: make([]aaModel, len(ds.Models)),
	}
	for i := range ds.Models {
		src := ds.Models[i]
		ev := make(map[string]*float64, len(src.Evaluations)+2)
		for k, v := range src.Evaluations {
			ev[k] = v
		}
		src.Evaluations = ev
		out.Models[i] = src
	}
	a.cache.Dataset = out
	ds = out
	applied := 0
	for i := range ds.Models {
		m := &ds.Models[i]
		scores, ok := sc.lookup(aaNorm(m.Slug), aaNorm(m.Name))
		if !ok {
			continue
		}
		if m.Evaluations == nil {
			m.Evaluations = make(map[string]*float64, len(scores)+2)
		}
		for k, v := range scores {
			if cur, exists := m.Evaluations[k]; exists && cur != nil {
				continue
			}
			val := v
			m.Evaluations[k] = &val
		}
		if v, ok := composite(scores, aaCodingBench); ok {
			val := v
			m.Evaluations["artificial_analysis_coding_index"] = &val
		}
		if v, ok := composite(scores, aaAgenticBench); ok {
			val := v
			m.Evaluations["artificial_analysis_agentic_index"] = &val
		}
		applied++
	}
	return applied
}

func aaSnippet(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

// ---------------------------------------------------------------- matching

// aaNoise are trailing tokens our catalog adds that AA does not put in slugs
// (lane decorations and reasoning-effort variants). Stripping them never
// changes which base model a name refers to.
var aaNoise = map[string]bool{
	"free": true, "thinking": true, "reasoning": true, "disabled": true,
	"high": true, "medium": true, "low": true, "tiered": true,
	"preview": true, "latest": true, "experimental": true, "exp": true,
	"temp": true, "test": true,
}

// aaNorm lowercases and collapses every run of non-alphanumerics to a dash, so
// "GLM-4.5V (Non-reasoning)", "glm-4.5v" and "glm-4-5v" agree.
func aaNorm(s string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(s) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			dash = false
		case r == '.':
			if !dash && b.Len() > 0 {
				b.WriteByte('-')
				dash = true
			}
		default:
			if !dash && b.Len() > 0 {
				b.WriteByte('-')
				dash = true
			}
		}
	}
	return strings.Trim(b.String(), "-")
}

func aaStripNoise(k string) string {
	parts := strings.Split(k, "-")
	for len(parts) > 1 && aaNoise[parts[len(parts)-1]] {
		parts = parts[:len(parts)-1]
	}
	return strings.Join(parts, "-")
}

// aaStripDate drops a trailing YYYYMMDD/YYYY date, which AA appends to
// ambiguous slugs ("deepseek-v4-1-flash-1017").
func aaStripDate(k string) string {
	parts := strings.Split(k, "-")
	if n := len(parts); n >= 2 {
		if v := parts[n-1]; len(v) == 4 && isDigits(v) {
			return strings.Join(parts[:n-1], "-")
		}
	}
	if n := len(parts); n >= 4 {
		v := parts[n-3] + parts[n-2] + parts[n-1]
		if len(v) == 8 && isDigits(v) {
			return strings.Join(parts[:n-3], "-")
		}
	}
	return k
}

func isDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return len(s) > 0
}

// aaVariants is every key a single catalog id may present as.
func aaVariants(id string) []string {
	base := id
	if i := strings.LastIndexByte(base, '/'); i >= 0 {
		base = base[i+1:]
	}
	if i := strings.IndexByte(base, ':'); i >= 0 {
		base = base[:i]
	}
	k := aaNorm(base)
	seen := map[string]bool{}
	var out []string
	add := func(v string) {
		if v == "" || seen[v] {
			return
		}
		seen[v] = true
		out = append(out, v)
	}
	add(k)
	add(aaStripNoise(k))
	add(aaStripDate(k))
	add(aaStripDate(aaStripNoise(k)))
	add(aaStripNoise(aaStripDate(k)))
	if aaClass(k) == aaReasoning {
		add(k + "-reasoning")
		add(k + "-thinking")
	} else {
		add(k + "-non-reasoning")
	}
	return out
}

// aaVariantClass labels a model as reasoning, non-reasoning, or unspecified.
// AA encodes the distinction in the display name, e.g.
// "Claude Opus 4.6 (Non-reasoning, High)" or "Claude Opus 4.6 (Max)".
type aaVariantClass int

const (
	aaClassUnknown aaVariantClass = iota
	aaReasoning
	aaNonReasoning
)

// aaVariantTok are the trailing slug tokens that name a variant rather than a
// model family. Stripping them recovers the family key both sides share.
var aaVariantTok = map[string]bool{
	"reasoning": true, "thinking": true, "non": true, "base": true,
	"high": true, "medium": true, "low": true, "minimal": true, "max": true,
	"xhigh": true, "adaptive": true, "dynamic": true, "disabled": true,
}

// aaEffortTok mark a reasoning effort, which implies a reasoning variant.
var aaEffortTok = map[string]bool{
	"high": true, "medium": true, "low": true, "minimal": true, "max": true,
	"xhigh": true, "adaptive": true, "dynamic": true,
}

// aaClass classifies a normalized catalog id.
func aaClass(k string) aaVariantClass {
	if strings.Contains(k, "non-reasoning") || strings.Contains(k, "nonreasoning") {
		return aaNonReasoning
	}
	for _, p := range strings.Split(k, "-") {
		if p == "reasoning" || p == "thinking" || aaEffortTok[p] {
			return aaReasoning
		}
	}
	return aaClassUnknown
}

// aaModelClass reads the variant class from an AA display name.
func aaModelClass(m *aaModel) aaVariantClass {
	if m == nil {
		return aaClassUnknown
	}
	name := strings.ToLower(m.Name)
	open := strings.IndexByte(name, '(')
	if open < 0 {
		if strings.Contains(name, "non-reasoning") {
			return aaNonReasoning
		}
		return aaClassUnknown
	}
	inner := name[open+1:]
	if close := strings.IndexByte(inner, ')'); close >= 0 {
		inner = inner[:close]
	}
	cls := aaClassUnknown
	for _, tok := range strings.Split(inner, ",") {
		tok = strings.TrimSpace(tok)
		switch {
		case tok == "non-reasoning" || tok == "non reasoning":
			return aaNonReasoning
		case tok == "reasoning" || tok == "thinking" || aaEffortTok[tok]:
			cls = aaReasoning
		}
	}
	return cls
}

// aaBaseKey strips variant and date decoration, leaving the model family key.
func aaBaseKey(k string) string {
	parts := strings.Split(k, "-")
	for len(parts) > 1 {
		last := parts[len(parts)-1]
		if aaNoise[last] || aaVariantTok[last] {
			parts = parts[:len(parts)-1]
			continue
		}
		break
	}
	return aaStripDate(strings.Join(parts, "-"))
}

// aaKeyOf normalizes a catalog id to a comparable key.
func aaKeyOf(id string) string {
	base := id
	if i := strings.LastIndexByte(base, '/'); i >= 0 {
		base = base[i+1:]
	}
	if i := strings.IndexByte(base, ':'); i >= 0 {
		base = base[:i]
	}
	return aaNorm(base)
}

// aaIndex maps every matchable spelling to a model. Exact slug wins: it is
// inserted first for each model and later aliases never overwrite it.
func aaIndex(models []aaModel) map[string]*aaModel {
	idx := make(map[string]*aaModel, len(models)*4)
	add := func(key string, m *aaModel) {
		if key == "" {
			return
		}
		if _, ok := idx[key]; !ok {
			idx[key] = m
		}
	}
	for i := range models {
		m := &models[i]
		add(aaNorm(m.Slug), m)
	}
	for i := range models {
		m := &models[i]
		name := m.Name
		if j := strings.IndexByte(name, '('); j > 0 {
			add(aaNorm(strings.TrimSpace(name[:j])), m)
		}
		add(aaNorm(name), m)
		add(aaStripNoise(aaNorm(m.Slug)), m)
		add(aaStripDate(aaNorm(m.Slug)), m)
		add(aaStripDate(aaStripNoise(aaNorm(m.Slug))), m)
	}
	return idx
}

// aaBaseIndex groups models by family key so a reasoning catalog id can find
// the matching variant instead of the family's plain entry.
func aaBaseIndex(models []aaModel) map[string][]*aaModel {
	out := make(map[string][]*aaModel, len(models)*2)
	for i := range models {
		m := &models[i]
		for _, k := range []string{aaBaseKey(aaNorm(m.Slug)), aaBaseKey(aaNorm(m.Name))} {
			if k == "" {
				continue
			}
			if len(out[k]) > 0 && out[k][len(out[k])-1] == m {
				continue
			}
			out[k] = append(out[k], m)
		}
	}
	return out
}

// aaCompatible reports whether a candidate's variant class may answer this id.
// A contradiction is a hard reject: ranking a reasoning model with its
// non-reasoning sibling's scores is worse than leaving it unmatched.
func aaCompatible(idClass, candClass aaVariantClass) (ok, classMatches bool) {
	switch idClass {
	case aaReasoning:
		if candClass == aaNonReasoning {
			return false, false
		}
		return true, candClass == aaReasoning
	case aaNonReasoning:
		if candClass == aaReasoning {
			return false, false
		}
		return true, candClass == aaNonReasoning
	}
	return true, candClass == aaClassUnknown
}

type aaPick struct {
	m       *aaModel
	score   int
	classOK bool
}

// aaBest picks the variant-correct AA model for one catalog id. Exact slug
// matches win; otherwise the shared family key decides, and a contradicting
// variant class is rejected.
func aaBest(id string, idx map[string]*aaModel, base map[string][]*aaModel) *aaModel {
	k := aaKeyOf(id)
	cls := aaClass(k)
	var picks []aaPick
	if m := idx[k]; m != nil {
		picks = append(picks, aaPick{m, 100, true})
	}
	for _, m := range base[aaBaseKey(k)] {
		ok, classOK := aaCompatible(cls, aaModelClass(m))
		if !ok {
			continue
		}
		score := 50
		if classOK {
			score = 70
		}
		picks = append(picks, aaPick{m, score, classOK})
	}
	if len(picks) == 0 {
		return nil
	}
	sort.SliceStable(picks, func(i, j int) bool {
		if picks[i].score != picks[j].score {
			return picks[i].score > picks[j].score
		}
		if picks[i].classOK != picks[j].classOK {
			return picks[i].classOK
		}
		di := strings.Count(picks[i].m.Slug, "-")
		dj := strings.Count(picks[j].m.Slug, "-")
		if di != dj {
			return di < dj
		}
		return picks[i].m.Slug < picks[j].m.Slug
	})
	return picks[0].m
}

// aaMatch resolves catalog ids to AA models. Ambiguity is not guessed: an id
// that resolves through several unrelated models is reported unmatched.
func aaMatch(local []string, ds *aaDataset, alias map[string]string) (map[string]*aaModel, []string) {
	idx := aaIndex(ds.Models)
	base := aaBaseIndex(ds.Models)
	out := make(map[string]*aaModel, len(local))
	var unmatched []string

	for _, id := range local {
		if slug, ok := alias[id]; ok {
			for _, v := range aaVariants(slug) {
				if m := idx[v]; m != nil {
					out[id] = m
					break
				}
			}
			if out[id] != nil {
				continue
			}
		}
		if m := aaBest(id, idx, base); m != nil {
			out[id] = m
			continue
		}
		unmatched = append(unmatched, id)
	}
	return out, unmatched
}

// aaNonText reports ids that cannot have an AA language-model score: audio,
// image, embedding and moderation endpoints.
func aaNonText(id string) bool {
	k := strings.ToLower(id)
	for _, tok := range []string{"whisper", "tts", "audio", "image", "embed", "rerank", "moderation", "video"} {
		if strings.Contains(k, tok) {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------- boards

type boardEntry struct {
	Rank    int                `json:"rank"`
	Model   string             `json:"model"`
	AASlug  string             `json:"aa_slug"`
	AAName  string             `json:"aa_name"`
	Score   float64            `json:"score"`
	Context map[string]float64 `json:"context,omitempty"`
	// State/LatencyMS/CooldownMS carry learned routing health (see routing.go)
	// so boards can show model status and clients can filter disabled rows.
	State      string `json:"state,omitempty"`
	LatencyMS  int64  `json:"latency_ms,omitempty"`
	CooldownMS int64  `json:"cooldown_ms,omitempty"`
}

type board struct {
	Key            string       `json:"key"`
	Auto           bool         `json:"auto,omitempty"`
	Label          string       `json:"label"`
	Metric         string       `json:"metric"`
	HigherIsBetter bool         `json:"higher_is_better"`
	Unit           string       `json:"unit,omitempty"`
	Count          int          `json:"count"`
	Entries        []boardEntry `json:"entries"`
}

func pf(v *float64) (float64, bool) {
	if v == nil {
		return 0, false
	}
	return *v, true
}

// aaBlendedPrice is AA's 3:1 input:output blend, in USD per million tokens.
func aaBlendedPrice(m *aaModel) (float64, bool) {
	in, ok1 := pf(m.Pricing.Input)
	out, ok2 := pf(m.Pricing.Output)
	if !ok1 && !ok2 {
		return 0, false
	}
	return (3*in + out) / 4, true
}

func aaScore(m *aaModel, field string) (float64, bool) {
	return pf(m.Evaluations[field])
}

// aaBoard builds one ranked list from every matched model that publishes the
// metric. Sorting is stable and ties keep catalog order.
type boardSpec struct {
	Key            string
	Label          string
	Metric         string
	HigherIsBetter bool
	Unit           string
	// Auto marks a score the proxy computes rather than one AA publishes.
	Auto  bool
	value func(m *aaModel) (float64, map[string]float64, bool)
}

func aaBoardSpecs(ds *aaDataset) []boardSpec {
	specs := make([]boardSpec, 0, len(aaCategories)+8)
	for _, c := range aaCategories {
		c := c
		specs = append(specs, boardSpec{
			Key: c.Key, Label: c.Label, Metric: c.Metric, HigherIsBetter: true, Unit: "index",
			value: func(m *aaModel) (float64, map[string]float64, bool) {
				s, ok := aaScore(m, c.Field)
				return s, nil, ok
			},
		})
	}
	specs = append(specs, aaAutoSpecs()...)
	specs = append(specs, aaExtraSpecs(ds)...)
	specs = append(specs,
		boardSpec{
			Key: "value", Label: "Best value", Metric: "Intelligence Index per USD of cost per intelligence-index task", HigherIsBetter: true, Unit: "IQ/USD",
			value: func(m *aaModel) (float64, map[string]float64, bool) {
				iq, ok := aaScore(m, "artificial_analysis_intelligence_index")
				if !ok {
					return 0, nil, false
				}
				cost, ok := pf(m.Cost.CostPerTask.TotalCost)
				if !ok || cost <= 0 {
					return 0, nil, false
				}
				return iq / cost, map[string]float64{"intelligence": iq, "cost_per_task_usd": cost}, true
			},
		},
		boardSpec{
			Key: "speed", Label: "Fastest", Metric: "Median output tokens per second", HigherIsBetter: true, Unit: "tok/s",
			value: func(m *aaModel) (float64, map[string]float64, bool) {
				if s, ok := pf(m.Performance.OutputTokensPerSecond); ok {
					return s, nil, true
				}
				s, ok := pf(m.PerformanceV3.MeanOutputTokensPerSecond)
				return s, nil, ok
			},
		},
		boardSpec{
			Key: "latency", Label: "Lowest time to first answer token", Metric: "Median seconds to first answer token", HigherIsBetter: false, Unit: "s",
			value: func(m *aaModel) (float64, map[string]float64, bool) {
				if s, ok := pf(m.Performance.TimeToFirstAnswerToken); ok {
					return s, nil, true
				}
				s, ok := pf(m.Performance.TimeToFirstToken)
				return s, nil, ok
			},
		},
		boardSpec{
			Key: "cheapest", Label: "Cheapest", Metric: "Blended price (3:1 input:output) in USD per million tokens", HigherIsBetter: false, Unit: "USD/Mtok",
			value: func(m *aaModel) (float64, map[string]float64, bool) {
				p, ok := aaBlendedPrice(m)
				if !ok {
					return 0, nil, false
				}
				ctx := map[string]float64{}
				if v, ok := pf(m.Pricing.Input); ok {
					ctx["input_usd_per_mtok"] = v
				}
				if v, ok := pf(m.Pricing.Output); ok {
					ctx["output_usd_per_mtok"] = v
				}
				return p, ctx, true
			},
		},
	)
	return specs
}

// aaAutoSpecs are composites the proxy computes itself from whatever
// per-benchmark scores the website scrape provides. They exist because AA no
// longer publishes a coding or agentic index, and because a single benchmark is
// noisy: averaging the defining ones is a better signal than any one column.
//
// They are published with an `auto-` key and are excluded unless the caller
// asks for them (`include_auto=1`), so nobody mistakes a derived score for an
// official one.
func aaAutoSpecs() []boardSpec {
	type part struct {
		Key string
		W   float64
	}
	defs := []struct {
		Key    string
		Label  string
		Metric string
		Parts  []part
	}{
		{"auto-coding", "Coding (computed)", "Computed coding score (0-100): FrontierCode 2.0, Terminal-Bench 4.0, LiveCodeBench",
			[]part{{"frontiercode-2-0", 0.5}, {"terminalbench-4-0", 0.3}, {"livecodebench", 0.2}}},
		{"auto-agentic", "Agentic (computed)", "Computed agentic score (0-100): AutomationBench-AA, Terminal-Bench-Science, ITBench-AA",
			[]part{{"automationbench-aa", 0.4}, {"terminal-bench-science", 0.3}, {"itbench-aa", 0.3}}},
		{"auto-reasoning", "Reasoning (computed)", "Computed reasoning score (0-100): GPQA Diamond, HLE Diamond, CritPt v2 (hard)",
			[]part{{"gpqa-diamond", 0.4}, {"hle-diamond", 0.35}, {"critpt-v2-hard", 0.25}}},
		{"auto-knowledge", "Knowledge (computed)", "Computed knowledge score (0-100): AA-Omniscience accuracy, HLE, non-hallucination",
			[]part{{"omniscience-accuracy", 0.5}, {"humanitys-last-exam", 0.3}, {"omniscience-non-hallucination", 0.2}}},
		{"auto-science", "Science (computed)", "Computed science score (0-100): Terminal-Bench-Science, CritPt v2 (hard), SciCode",
			[]part{{"terminal-bench-science", 0.4}, {"critpt-v2-hard", 0.35}, {"scicode", 0.25}}},
		{"auto-tools", "Tool use (computed)", "Computed tool-use score (0-100): ITBench-AA, tau2-bench, IFBench",
			[]part{{"itbench-aa", 0.5}, {"tau2-bench", 0.3}, {"ifbench", 0.2}}},
		{"auto-vision", "Vision (computed)", "Computed vision score (0-100): MMMU-Pro, VIALS-AA",
			[]part{{"mmmu-pro", 0.6}, {"vials-aa", 0.4}}},
	}
	specs := make([]boardSpec, 0, len(defs))
	for _, d := range defs {
		weights := make([]struct {
			Key string
			W   float64
		}, len(d.Parts))
		for i, p := range d.Parts {
			weights[i] = struct {
				Key string
				W   float64
			}{p.Key, p.W}
		}
		parts := weights
		label := d.Label
		specs = append(specs, boardSpec{
			Key: d.Key, Label: label, Metric: d.Metric, HigherIsBetter: true, Unit: "score",
			Auto: true,
			value: func(m *aaModel) (float64, map[string]float64, bool) {
				scores := map[string]float64{}
				for k, v := range m.Evaluations {
					if v != nil {
						scores[k] = *v
					}
				}
				sc, ok := composite(scores, parts)
				if !ok {
					return 0, nil, false
				}
				return sc, nil, true
			},
		})
	}
	return specs
}

// aaEvalLabel turns an API evaluation key into a readable board name.
func aaEvalLabel(key string) string {
	known := map[string]string{
		"tau2_telecom":                  "tau2 Telecom",
		"tau_banking":                   "tau-banking",
		"terminalbench_hard":            "Terminal-Bench (Hard)",
		"terminalbench_v2_1":            "Terminal-Bench v2.1",
		"terminalbench_v4_0":            "Terminal-Bench v4.0",
		"terminalbench_science":         "Terminal-Bench Science",
		"aa_briefcase_elo":              "AA-Briefcase Elo",
		"gdp_pdf":                       "GDP.pdf",
		"aa_lcr":                        "AA-LCR",
		"hle":                           "HLE",
		"critpt":                        "CritPT",
		"mmmu_pro":                      "MMMU-Pro",
		"ifbench":                       "IFBench",
		"gdpval_aa":                     "GDPval-AA",
		"frontiercode_v1_1":             "FrontierCode v1.1",
		"frontiercode_2_0":              "FrontierCode 2.0",
		"terminalbench_4_0":             "Terminal-Bench 4.0",
		"terminal_bench_science":        "Terminal-Bench Science",
		"automationbench_aa":            "AutomationBench-AA",
		"itbench_aa":                    "ITBench-AA",
		"aa_briefcase":                  "AA-Briefcase",
		"hle_diamond":                   "HLE Diamond",
		"gpqa_diamond":                  "GPQA Diamond",
		"livecodebench":                 "LiveCodeBench",
		"scicode":                       "SciCode",
		"omniscience_accuracy":          "AA-Omniscience (accuracy)",
		"omniscience_non_hallucination": "AA-Omniscience (non-hallucination)",
	}
	norm := strings.ReplaceAll(key, "-", "_")
	if v, ok := known[norm]; ok {
		return v
	}
	parts := strings.Split(norm, "_")
	for i, p := range parts {
		if p == "" {
			continue
		}
		parts[i] = strings.ToUpper(p[:1]) + p[1:]
	}
	return strings.Join(parts, " ")
}

// aaExtraSpecs publishes whatever per-benchmark scores the caller's AA tier
// actually returns (Pro keys add GPQA/terminal-bench entries; the free tier
// returns none, so this stays empty).
func aaExtraSpecs(ds *aaDataset) []boardSpec {
	if ds == nil {
		return nil
	}
	base := map[string]bool{}
	for _, c := range aaCategories {
		base[c.Field] = true
	}
	reserved := map[string]bool{"value": true, "speed": true, "latency": true, "cheapest": true}

	seen := map[string]bool{}
	var keys []string
	for i := range ds.Models {
		for k, v := range ds.Models[i].Evaluations {
			if v == nil || base[k] || seen[k] || reserved[k] {
				continue
			}
			seen[k] = true
			keys = append(keys, k)
		}
	}
	sort.SliceStable(keys, func(i, j int) bool {
		pi, pj := aaBenchPriority(keys[i]), aaBenchPriority(keys[j])
		if pi != pj {
			return pi < pj
		}
		return keys[i] < keys[j]
	})
	if len(keys) > 30 {
		keys = keys[:30]
	}
	out := make([]boardSpec, 0, len(keys))
	for _, k := range keys {
		k := k
		label := aaEvalLabel(k)
		out = append(out, boardSpec{
			Key: k, Label: label, Metric: label + " score, higher is better",
			HigherIsBetter: true, Unit: "score",
			value: func(m *aaModel) (float64, map[string]float64, bool) {
				s, ok := aaScore(m, k)
				return s, nil, ok
			},
		})
	}
	return out
}

// aaBenchPriority orders extra boards: coding and agentic benchmarks first,
// then reasoning, then everything else alphabetically.
func aaBenchPriority(key string) int {
	order := map[string]int{
		"frontiercode-2-0":       0,
		"terminalbench-4-0":      1,
		"terminal-bench-science": 2,
		"automationbench-aa":     3,
		"itbench-aa":             4,
		"gpqa-diamond":           5,
		"hle-diamond":            6,
		"livecodebench":          7,
		"aa-briefcase":           8,
		"scicode":                9,
		"humanitys-last-exam":    10,
		"terminalbench-2-1":      11,
		"terminalbench-hard":     12,
		"critpt-v2-hard":         13,
		"mmmu-pro":               14,
		"ifbench":                15,
		"tau2-bench":             16,
	}
	if v, ok := order[strings.ReplaceAll(key, "_", "-")]; ok {
		return v
	}
	return 100
}

func aaBuildBoards(matched map[string]*aaModel, order []string, limit int, specs []boardSpec) []board {
	boards := make([]board, 0, len(specs))
	for _, spec := range specs {
		entries := make([]boardEntry, 0, len(matched))
		for _, id := range order {
			m := matched[id]
			if m == nil {
				continue
			}
			v, ctx, ok := spec.value(m)
			if !ok {
				continue
			}
			entries = append(entries, boardEntry{
				Model: id, AASlug: m.Slug, AAName: m.Name, Score: v, Context: ctx,
			})
		}
		sort.SliceStable(entries, func(i, j int) bool {
			if entries[i].Score == entries[j].Score {
				return entries[i].Model < entries[j].Model
			}
			if spec.HigherIsBetter {
				return entries[i].Score > entries[j].Score
			}
			return entries[i].Score < entries[j].Score
		})
		total := len(entries)
		if limit > 0 && len(entries) > limit {
			entries = entries[:limit]
		}
		for i := range entries {
			entries[i].Rank = i + 1
		}
		boards = append(boards, board{
			Key: spec.Key, Auto: spec.Auto, Label: spec.Label, Metric: spec.Metric,
			HigherIsBetter: spec.HigherIsBetter, Unit: spec.Unit,
			Count: total, Entries: entries,
		})
	}
	return boards
}

// ---------------------------------------------------------------- handler

type aaSource struct {
	Name         string  `json:"name"`
	Endpoint     string  `json:"endpoint"`
	Tier         string  `json:"tier"`
	IndexVersion float64 `json:"index_version"`
	FetchedAt    string  `json:"fetched_at"`
	AgeSeconds   int64   `json:"age_seconds"`
	Stale        bool    `json:"stale"`
	Requests     int     `json:"last_fetch_requests"`
	BudgetLeft   int     `json:"budget_left"`
	// Benchmarks* describe the AA leaderboard scrape that fills the coding,
	// agentic and per-benchmark boards.
	BenchmarksAt     string `json:"benchmarks_fetched_at,omitempty"`
	BenchmarksAge    int64  `json:"benchmarks_age_seconds,omitempty"`
	BenchmarksModels int    `json:"benchmarks_models,omitempty"`
}

type aaPayload struct {
	Object      string   `json:"object"`
	Source      aaSource `json:"source"`
	Catalog     int      `json:"catalog_models"`
	Matched     int      `json:"matched_models"`
	IncludeAuto bool     `json:"include_auto"`
	MinScore    float64  `json:"min_score,omitempty"`
	Boards      []board  `json:"boards"`
	Unmatched   []string `json:"unmatched_models,omitempty"`
	Warnings    []string `json:"warnings,omitempty"`
}

// serveRankingScores answers "where does this one model rank?" — every board
// key it scores on, with its position, so a client can pick a model by evidence
// instead of guessing from names.
func (g *gateway) serveRankingScores(w http.ResponseWriter, r *http.Request, start time.Time) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		writeError(w, http.StatusMethodNotAllowed, "method not allowed", "invalid_request_error", "method_not_allowed")
		return
	}
	id := strings.TrimSpace(r.URL.Query().Get("model"))
	if id == "" {
		writeError(w, http.StatusBadRequest, "missing model parameter", "invalid_request_error", "missing_model")
		return
	}
	a := g.aa
	if !a.enabled() {
		writeError(w, http.StatusServiceUnavailable, "rankings disabled: set AA_API_KEY", "proxy_error", "rankings_disabled")
		return
	}
	ds, ok := a.dataset()
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "rankings not ready: first Artificial Analysis fetch pending", "proxy_error", "rankings_not_ready")
		return
	}
	includeAuto := r.URL.Query().Get("include_auto") == "1" || r.URL.Query().Get("include_auto") == "true"
	snap := g.snap.Load()
	if snap.models[id] == nil {
		writeError(w, http.StatusNotFound, fmt.Sprintf("The model `%s` is not served", id), "invalid_request_error", "model_not_found")
		return
	}
	matched, _ := aaMatch(snap.list, ds, a.aliases())
	m := matched[id]
	if m == nil {
		writeError(w, http.StatusNotFound, fmt.Sprintf("The model `%s` has no Artificial Analysis entry", id), "invalid_request_error", "not_matched")
		return
	}
	scores := map[string]any{}
	for _, b := range aaBuildBoards(matched, snap.list, 0, aaBoardSpecs(ds)) {
		if b.Auto && !includeAuto {
			continue
		}
		for i := range b.Entries {
			e := b.Entries[i]
			if e.Model != id {
				continue
			}
			scores[b.Key] = map[string]any{
				"score": e.Score, "rank": e.Rank, "of": b.Count,
				"label": b.Label, "unit": b.Unit, "auto": b.Auto,
			}
			break
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(map[string]any{
		"object": "ranking_scores", "model": id,
		"aa_slug": m.Slug, "aa_name": m.Name,
		"include_auto": includeAuto, "scores": scores,
	})
	_ = start
}

func (g *gateway) serveRankings(w http.ResponseWriter, r *http.Request, start time.Time) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		writeError(w, http.StatusMethodNotAllowed, "method not allowed", "invalid_request_error", "method_not_allowed")
		return
	}
	q := r.URL.Query()
	limit := 10
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			writeError(w, http.StatusBadRequest, "limit must be a positive integer", "invalid_request_error", "invalid_limit")
			return
		}
		limit = n
		if limit > 50 {
			limit = 50
		}
	}
	var minScore float64
	if v := q.Get("min_score"); v != "" {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil || f < 0 || math.IsNaN(f) || math.IsInf(f, 0) {
			writeError(w, http.StatusBadRequest, "min_score must be a finite non-negative number", "invalid_request_error", "invalid_min_score")
			return
		}
		minScore = f
	}
	includeAuto := q.Get("include_auto") == "1" || q.Get("include_auto") == "true"
	payload, code, msg := g.buildRankings(strings.Join(q["category"], ","), limit, q.Get("debug") == "1", includeAuto, minScore)
	if code != 0 {
		writeError(w, code, msg, "invalid_request_error", "request_error")
		return
	}
	if q.Get("format") == "markdown" || q.Get("format") == "md" {
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		aaRenderMarkdown(w, *payload)
	} else {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		json.NewEncoder(w).Encode(payload)
	}
	_ = start
}

// buildRankings is the shared core behind /v1/rankings and the dashboard.
// It returns a non-zero status and message instead of writing a response.
// annotateBoardHealth fills each entry's learned routing health (state,
// EWMA latency, cooldown remaining) from its best provider's health record,
// falling back to the persisted health record.
func annotateBoardHealth(g *gateway, boards []board, snap *snapshot) {
	health := g.healthMap()
	var learned map[string]candHealth
	if g.router != nil {
		learned = g.router.snapshot()
	}
	now := time.Now()
	for i := range boards {
		for j := range boards[i].Entries {
			e := &boards[i].Entries[j]
			// Best provider's health, matching auto-route ordering: a cooled
			// winner provider must not mark the model failed while a sibling
			// provider is healthy.
			h, rec, _ := bestModelHealth(g, snap, e.Model, learned, health, now)
			e.State = candidateState(h, rec, now)
			if h.EWMAms > 0 {
				e.LatencyMS = int64(h.EWMAms)
			}
			if h.cooled(now) {
				e.CooldownMS = h.CooldownUntil.Sub(now).Milliseconds()
			}
		}
	}
}

func (g *gateway) buildRankings(categoryParam string, limit int, debug, includeAuto bool, minScore float64) (*aaPayload, int, string) {
	a := g.aa
	if !a.enabled() {
		return nil, http.StatusServiceUnavailable, "rankings disabled: set AA_API_KEY"
	}
	if limit < 1 {
		limit = 10
	}
	if limit > 50 {
		limit = 50
	}
	// Keep both sources warm without blocking on a cold fetch.
	if a.stale() {
		go func() { _ = a.refresh(false) }()
	}
	if a.scrapeStale() {
		go func() { _ = a.refreshScrape(false) }()
	}
	ds, ok := a.dataset()
	if !ok {
		return nil, http.StatusServiceUnavailable, "rankings not ready: first Artificial Analysis fetch pending, retry in a few seconds"
	}
	specs := aaBoardSpecs(ds)
	want := map[string]bool{}
	for _, raw := range strings.Split(categoryParam, ",") {
		k := strings.ToLower(strings.TrimSpace(raw))
		if k == "" || k == "all" {
			continue
		}
		if k == "gpqa" || k == "gpqa-diamond" {
			return nil, http.StatusBadRequest,
				"GPQA Diamond and per-benchmark scores are Pro-tier on the Artificial Analysis API (AA v5 does not publish GPQA at all); this key is free tier. Use category=engineering as the closest free coding signal."
		}
		known := false
		for _, s := range specs {
			if strings.EqualFold(s.Key, k) {
				known = true
				k = s.Key
				break
			}
		}
		if !known {
			return nil, http.StatusBadRequest, fmt.Sprintf("unknown category %q; known: all, %s", k, aaBoardKeys(specs))
		}
		want[k] = true
	}

	snap := g.snap.Load()
	matched, unmatched := aaMatch(snap.list, ds, a.aliases())
	// With a cutoff the board must be filtered before it is truncated, otherwise
	// the count and ranks describe only the top-N slice.
	buildLimit := limit
	if minScore > 0 {
		buildLimit = 0
	}
	boards := aaBuildBoards(matched, snap.list, buildLimit, specs)
	if len(want) > 0 {
		filtered := boards[:0]
		for _, b := range boards {
			if want[b.Key] {
				filtered = append(filtered, b)
			}
		}
		boards = filtered
	} else if !includeAuto {
		// Computed boards are opt-in: a derived score must never look official.
		filtered := boards[:0]
		for _, b := range boards {
			if b.Auto {
				continue
			}
			filtered = append(filtered, b)
		}
		boards = filtered
	}
	if minScore > 0 {
		for i := range boards {
			b := &boards[i]
			if !b.HigherIsBetter {
				continue
			}
			kept := b.Entries[:0]
			for _, e := range b.Entries {
				if e.Score < minScore {
					continue
				}
				kept = append(kept, e)
			}
			for j := range kept {
				kept[j].Rank = j + 1
			}
			b.Count = len(kept)
			if limit > 0 && len(kept) > limit {
				kept = kept[:limit]
			}
			for j := range kept {
				kept[j].Rank = j + 1
			}
			b.Entries = kept
		}
	}

	annotateBoardHealth(g, boards, snap)

	age, lastErr, inflight, budgetLeft := a.meta()
	bAt, bModels, bOK := a.scrapeMeta()
	bAge := time.Duration(0)
	if bOK {
		bAge = time.Since(bAt)
	}
	p := &aaPayload{
		Object: "rankings",
		Source: aaSource{
			Name: "artificialanalysis.ai", Endpoint: "/api/v2/language/models/free",
			Tier: ds.Tier, IndexVersion: ds.IndexVersion,
			FetchedAt:  ds.FetchedAt.UTC().Format(time.RFC3339),
			AgeSeconds: int64(age.Seconds()), Stale: age > a.ttl,
			Requests: ds.Requests, BudgetLeft: budgetLeft,
			BenchmarksAt: func() string {
				if !bOK {
					return ""
				}
				return bAt.UTC().Format(time.RFC3339)
			}(),
			BenchmarksAge:    int64(bAge.Seconds()),
			BenchmarksModels: bModels,
		},
		Catalog:     len(snap.list),
		Matched:     len(matched),
		IncludeAuto: includeAuto,
		MinScore:    minScore,
		Boards:      boards,
	}
	if debug {
		p.Unmatched = unmatched
	}
	if a.scrapeStale() {
		p.Warnings = append(p.Warnings, "website benchmark scrape pending: coding, agentic and per-benchmark boards fill after the next scrape (no API quota used)")
	} else if bOK && bAge > 7*24*time.Hour {
		p.Warnings = append(p.Warnings, fmt.Sprintf("website benchmark scrape is %s old", bAge.Round(time.Hour)))
	}
	for _, b := range boards {
		if (b.Key == "coding" || b.Key == "agentic") && b.Count == 0 && !a.scrapeStale() {
			p.Warnings = append(p.Warnings, fmt.Sprintf(
				"%s board is empty: no matched model publishes that benchmark on the AA leaderboard", b.Label))
		}
	}
	if lastErr != "" {
		p.Warnings = append(p.Warnings, "last refresh: "+lastErr)
	}
	if inflight {
		p.Warnings = append(p.Warnings, "refresh in flight")
	}
	// Stealth, router and non-text endpoints never appear on the AA leaderboard;
	// counting them would make the warning permanent noise.
	missing := 0
	for _, id := range unmatched {
		if !aaNonText(id) {
			missing++
		}
	}
	if missing > 0 && !debug {
		p.Warnings = append(p.Warnings, fmt.Sprintf("%d catalog models have no Artificial Analysis entry (add ?debug=1 to list them, -aa-alias id=slug to map)", missing))
	}
	return p, 0, ""
}

func aaBoardKeys(specs []boardSpec) string {
	var keys []string
	for _, s := range specs {
		keys = append(keys, s.Key)
	}
	return strings.Join(keys, ", ")
}

func (g *gateway) serveRankingsRefresh(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeError(w, http.StatusMethodNotAllowed, "method not allowed", "invalid_request_error", "method_not_allowed")
		return
	}
	a := g.aa
	if !a.enabled() {
		writeError(w, http.StatusServiceUnavailable, "rankings disabled: set AA_API_KEY", "proxy_error", "rankings_disabled")
		return
	}
	if err := a.refresh(true); err != nil {
		code := http.StatusBadGateway
		if errors.Is(err, errAABusy) {
			code = http.StatusConflict
		}
		writeError(w, code, err.Error(), "proxy_error", "refresh_failed")
		return
	}
	if err := a.refreshScrape(true); err != nil {
		log.Printf("aa: forced scrape: %v", err)
	}
	ds, _ := a.dataset()
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(map[string]any{
		"ok": true, "models": len(ds.Models), "tier": ds.Tier,
		"requests": ds.Requests, "fetched_at": ds.FetchedAt,
	})
}

func aaRenderMarkdown(w io.Writer, p aaPayload) {
	fmt.Fprintf(w, "# Model rankings for this proxy\n\n")
	fmt.Fprintf(w, "Source: %s (%s, tier %s, index v%.1f), fetched %s (%ds ago)\n\n",
		p.Source.Name, p.Source.Endpoint, p.Source.Tier, p.Source.IndexVersion,
		p.Source.FetchedAt, p.Source.AgeSeconds)
	fmt.Fprintf(w, "Matched %d of %d served models.\n\n", p.Matched, p.Catalog)
	for _, b := range p.Boards {
		fmt.Fprintf(w, "## %s\n\n", b.Label)
		fmt.Fprintf(w, "%s. %d of %d matched models have a score.\n\n", b.Metric, b.Count, p.Matched)
		fmt.Fprintf(w, "| # | model | %s | aa model |\n|---|---|---|---|\n", b.Unit)
		for _, e := range b.Entries {
			fmt.Fprintf(w, "| %d | `%s` | %.2f | %s |\n", e.Rank, e.Model, e.Score, e.AAName)
		}
		fmt.Fprintln(w)
	}
	if len(p.Warnings) > 0 {
		fmt.Fprintf(w, "> %s\n", strings.Join(p.Warnings, "; "))
	}
}
