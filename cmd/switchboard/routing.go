package main

// Heuristic failover routing.
//
// An explicit model request used to be one attempt against the provider that
// won the catalog merge, and an auto:<category> request walked candidates in
// health-evidence order only. This file is the shared attempt engine for both:
//
//   - candidates are (model, provider) pairs, ordered by tier, cooldown,
//     recent outcome evidence, a smoothed success rate, EWMA latency, then the
//     AA score / provider order the operator already controls;
//   - a failure before the response is committed to the client (transport
//     error, a recordable non-2xx, or no meaningful token inside the
//     first-token budget) abandons that candidate and tries the next, so a
//     request fails only when every option has failed;
//   - client-shaped errors (a plain 400/422 about the caller's body) are
//     returned verbatim at once — another candidate would reject the same
//     body, and recording it would poison the model's health;
//   - every recordable outcome feeds per-(provider, model) health in memory
//     (success/failure counts, EWMA latency, failure streak, cooldown until,
//     last-30 outcome ring) and, for the dashboard's health ledger, the
//     persisted health record. Health is learned again after a restart from
//     health records plus live traffic; cooldowns are short except quota.
//
// Failover needs a replayable body, so it applies to peeked requests
// (pk.raw set). Unpeeked bodies keep the legacy single-attempt proxy path.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ---------------------------------------------------------------- policy

const (
	defaultFirstTokenTimeout = 60 * time.Second
	maxAttemptsLimit         = 100
	maxFirstTokenTimeoutMS   = int64(10 * time.Minute / time.Millisecond)
	bufferedResponseCap      = 16 << 20 // non-stream responses buffered whole below this
	preTokenBufferCap        = 64 << 10 // buffered before the first meaningful chunk
)

func (p routingPolicy) firstTokenTimeout() time.Duration {
	if p.FirstTokenTimeoutMS <= 0 {
		return 0
	}
	return time.Duration(p.FirstTokenTimeoutMS) * time.Millisecond
}

// effectiveRoutingPolicy merges the saved dashboard policy over flag defaults.
func (g *gateway) effectiveRoutingPolicy() routingPolicy {
	if g.store != nil {
		if p := g.store.routingPolicy(); p != nil {
			return *p
		}
	}
	return routingPolicy{
		Enabled:             g.cfg.failover,
		MaxAttempts:         g.cfg.failoverAttempts,
		FirstTokenTimeoutMS: int64(g.cfg.firstTokenTimeout / time.Millisecond),
	}
}

// ---------------------------------------------------------------- health

type candHealth struct {
	Successes     int       `json:"successes"`
	Failures      int       `json:"failures"`
	FailStreak    int       `json:"fail_streak"`
	EWMAms        float64   `json:"ewma_ms,omitempty"`
	CooldownUntil time.Time `json:"cooldown_until,omitempty"`
	LastStatus    int       `json:"last_status,omitempty"`
	LastErr       string    `json:"last_error,omitempty"`
	LastAt        time.Time `json:"last_at,omitempty"`
	History       []bool    `json:"history,omitempty"` // last 30 outcomes, oldest first
	// LastClass is the failure class that set the current cooldown, so the
	// dashboard reason names it directly instead of re-deriving from status.
	LastClass failClass `json:"last_class,omitempty"`
}

func (h candHealth) cooled(now time.Time) bool {
	return !h.CooldownUntil.IsZero() && now.Before(h.CooldownUntil)
}

func (h candHealth) total() int { return h.Successes + h.Failures }

// successRate is smoothed toward 1/2 so a single lucky attempt does not
// outrank a long proven history.
func (h candHealth) successRate() float64 {
	return float64(h.Successes+1) / float64(h.total()+2)
}

// evidenceRank buckets recent evidence: proven recently (0), unknown (1),
// recently failed (2). A failure streak outranks older successes.
func evidenceRank(h candHealth, rec *healthRecord, haveHealth bool) int {
	if h.FailStreak > 0 {
		return 2
	}
	if h.Successes > 0 {
		return 0
	}
	if h.total() > 0 {
		return 2
	}
	if !haveHealth {
		return 1
	}
	if rec.OK {
		return 0
	}
	return 2
}

type routeEvent struct {
	At       time.Time `json:"at"`
	Model    string    `json:"model"`
	Provider string    `json:"provider"`
	Addr     string    `json:"addr"`
	Status   int       `json:"status,omitempty"`
	Error    string    `json:"error,omitempty"`
	Action   string    `json:"action"` // failover | exhausted | terminal
}

type routeHealthMap struct {
	mu        sync.Mutex
	m         map[string]*candHealth
	events    []routeEvent
	attempts  int64
	successes int64
	failures  int64
	failovers int64
	now       func() time.Time
}

func newRouteHealthMap() *routeHealthMap {
	return &routeHealthMap{m: map[string]*candHealth{}, now: time.Now}
}

func (r *routeHealthMap) clock() time.Time {
	if r != nil && r.now != nil {
		return r.now()
	}
	return time.Now()
}

func routeKey(addr, model string) string { return addr + "\x00" + model }

func (r *routeHealthMap) entry(addr, model string) *candHealth {
	if r.m == nil {
		r.m = map[string]*candHealth{}
	}
	k := routeKey(addr, model)
	h := r.m[k]
	if h == nil {
		h = &candHealth{}
		r.m[k] = h
	}
	return h
}

func pushHistory(h *candHealth, ok bool) {
	h.History = append(h.History, ok)
	if len(h.History) > 30 {
		h.History = append([]bool{}, h.History[len(h.History)-30:]...)
	}
}

func ewmaUpdate(old, sample float64) float64 {
	if sample <= 0 {
		return old
	}
	if old <= 0 {
		return sample
	}
	return old*0.7 + sample*0.3
}

func (r *routeHealthMap) observeSuccess(addr, model string, latencyMS int64) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	h := r.entry(addr, model)
	h.Successes++
	h.FailStreak = 0
	h.CooldownUntil = time.Time{}
	h.EWMAms = ewmaUpdate(h.EWMAms, float64(latencyMS))
	h.LastStatus = 200
	h.LastErr = ""
	h.LastAt = r.clock()
	pushHistory(h, true)
	r.attempts++
	r.successes++
}

func (r *routeHealthMap) observeFailure(addr, model string, status int, errText string, cls failClass, retryAfter time.Duration) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.clock()
	h := r.entry(addr, model)
	h.Failures++
	h.FailStreak++
	h.LastStatus = status
	h.LastErr = healthErrText(errText)
	h.LastAt = now
	until := now.Add(cooldownFor(cls, retryAfter, h.FailStreak))
	if until.After(h.CooldownUntil) {
		h.CooldownUntil = until
		h.LastClass = cls
	}
	pushHistory(h, false)
	r.attempts++
	r.failures++
}

func (r *routeHealthMap) recordEvent(ev routeEvent) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if ev.At.IsZero() {
		ev.At = r.clock()
	}
	r.events = append(r.events, ev)
	if len(r.events) > 50 {
		r.events = append([]routeEvent{}, r.events[len(r.events)-50:]...)
	}
	if ev.Action == "failover" {
		r.failovers++
	}
}

// prune drops learned entries outside the keep set (addr/model pairs the
// catalog no longer carries), so vanished providers/models cannot leak
// entries forever. Called from reindex.
func (r *routeHealthMap) prune(keep map[string]bool) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for k := range r.m {
		if !keep[k] {
			delete(r.m, k)
		}
	}
}

func (r *routeHealthMap) snapshot() map[string]candHealth {
	out := map[string]candHealth{}
	if r == nil {
		return out
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for k, h := range r.m {
		cp := *h
		cp.History = append([]bool(nil), h.History...)
		out[k] = cp
	}
	return out
}

func (r *routeHealthMap) totals() (attempts, successes, failures, failovers int64) {
	if r == nil {
		return 0, 0, 0, 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.attempts, r.successes, r.failures, r.failovers
}

func (r *routeHealthMap) recentEvents() []routeEvent {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	out := append([]routeEvent(nil), r.events...)
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

func (r *routeHealthMap) cooledCount(now time.Time) int {
	if r == nil {
		return 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, h := range r.m {
		if h.cooled(now) {
			n++
		}
	}
	return n
}

// bestModelHealth returns the best provider's health for a model id (the
// provider a request would actually be served by first after failover),
// plus that provider's address. Model-level ordering/boards must not sink a
// model whose winner provider is cooled while a sibling provider is healthy.
// The comparison is compareHealth - the same order failover and the explicit
// candidate sort use - so the reported provider is the one tried first.
func bestModelHealth(g *gateway, snap *snapshot, model string, learned map[string]candHealth, health map[string]healthRecord, now time.Time) (candHealth, *healthRecord, string) {
	if snap == nil {
		h, rec := healthFrom(learned, "", model, health)
		return h, rec, ""
	}
	ups := snap.providersFor(model)
	if len(ups) == 0 {
		// Hidden-provider fallback mirrors healthTarget.
		for _, u := range snap.all {
			for _, m := range u.models {
				if m == model {
					ups = append(ups, u)
					break
				}
			}
		}
	}
	var bestH candHealth
	var bestRec *healthRecord
	bestAddr := ""
	found := false
	for _, u := range ups {
		h, rec := healthFrom(learned, u.addr, model, health)
		if !found {
			bestH, bestRec, bestAddr, found = h, rec, u.addr, true
			continue
		}
		if c := compareHealth(h, bestH, rec, bestRec, now); c < 0 {
			bestH, bestRec, bestAddr = h, rec, u.addr
		}
	}
	if !found {
		h, rec := healthFrom(learned, "", model, health)
		return h, rec, ""
	}
	return bestH, bestRec, bestAddr
}

func healthFrom(learned map[string]candHealth, addr, model string, health map[string]healthRecord) (candHealth, *healthRecord) {
	var rec *healthRecord
	if addr != "" {
		if r, have := health[model+"\x00"+addr]; have {
			cp := r
			rec = &cp
		}
	}
	if rec == nil {
		if r, have := health[model]; have {
			// A record tagged with another provider describes that provider's
			// copy only — it must not sink (or bless) this provider's candidate.
			// Legacy untagged records apply everywhere until the next sweep.
			if r.Addr == "" || addr == "" || r.Addr == addr {
				cp := r
				rec = &cp
			}
		}
	}
	if h, ok := learned[routeKey(addr, model)]; ok {
		return h, rec
	}
	if rec == nil {
		return candHealth{}, nil
	}
	h := candHealth{LastStatus: rec.Status, LastErr: rec.Error, LastAt: rec.At, EWMAms: float64(rec.MS), History: append([]bool(nil), rec.Recent...)}
	if rec.OK {
		h.Successes = rec.Checks
		if h.Successes == 0 {
			h.Successes = 1
		}
	} else {
		h.Failures = 1
		h.FailStreak = 1
	}
	return h, rec
}

// compareHealth orders two candidates by learned health only: cooled last,
// then evidence, smoothed success rate, then EWMA latency. Returns -1/0/1.
func compareCooled(a, b candHealth, now time.Time) int {
	switch {
	case a.cooled(now) && !b.cooled(now):
		return 1
	case !a.cooled(now) && b.cooled(now):
		return -1
	}
	return 0
}

// compareFailedEvidence sinks only the recently-failed evidence class (2).
// Auto routes use it so score — not proven-vs-unproven — separates the rest.
func compareFailedEvidence(a, b candHealth, aRec *healthRecord, bRec *healthRecord) int {
	fa := evidenceRank(a, aRec, aRec != nil) == 2
	fb := evidenceRank(b, bRec, bRec != nil) == 2
	switch {
	case fa && !fb:
		return 1
	case !fa && fb:
		return -1
	}
	return 0
}

func compareSuccessLatency(a, b candHealth) int {
	if d := a.successRate() - b.successRate(); d > 1e-9 {
		return -1
	} else if d < -1e-9 {
		return 1
	}
	switch {
	case a.EWMAms > 0 && b.EWMAms <= 0:
		return -1
	case b.EWMAms > 0 && a.EWMAms <= 0:
		return 1
	case a.EWMAms > 0 && b.EWMAms > 0 && a.EWMAms != b.EWMAms:
		if a.EWMAms < b.EWMAms {
			return -1
		}
		return 1
	}
	return 0
}

func compareHealth(a, b candHealth, aRec *healthRecord, bRec *healthRecord, now time.Time) int {
	if c := compareCooled(a, b, now); c != 0 {
		return c
	}
	ra, rb := evidenceRank(a, aRec, aRec != nil), evidenceRank(b, bRec, bRec != nil)
	if ra != rb {
		if ra < rb {
			return -1
		}
		return 1
	}
	return compareSuccessLatency(a, b)
}

// ---------------------------------------------------------------- failure classes

type failClass int

const (
	failTerminal failClass = iota
	failTransient
	failQuota
	failAuth
	failModelGone
)

func (c failClass) String() string {
	switch c {
	case failQuota:
		return "quota"
	case failAuth:
		return "auth"
	case failModelGone:
		return "model gone"
	case failTransient:
		return "transient"
	default:
		return "terminal"
	}
}

// recordableFailure reports whether a failed outcome is evidence about the
// candidate at all (its classifier is not terminal-client-error). Shared by
// health outcomes, real-traffic health writes, and learned-health updates so
// the three ledgers gate identically — including 402 quota and the
// transient 408/409/412/416 classes the classifier assigns.
func recordableFailure(status int, detail string) bool {
	return classifyFailure(status, detail, 0) != failTerminal
}

// classifyFailure decides whether an upstream answer is evidence about that
// candidate (fail over, cool down) or about the caller's request (return the
// response verbatim, try nothing else).
func classifyFailure(status int, detail string, retryAfter time.Duration) failClass {
	switch status {
	case http.StatusTooManyRequests, http.StatusPaymentRequired:
		return failQuota
	case http.StatusUnauthorized, http.StatusForbidden:
		return failAuth
	case http.StatusNotFound, http.StatusGone:
		return failModelGone
	case http.StatusRequestTimeout, http.StatusConflict, http.StatusPreconditionRequired,
		http.StatusRequestedRangeNotSatisfiable:
		return failTransient
	case 0:
		return failTransient
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		if modelishRefusal(detail) {
			return failModelGone
		}
		return failTerminal
	}
	if status >= 500 && status < 600 {
		if quotaExhaustion(detail) {
			return failQuota
		}
		return failTransient
	}
	if routeFailureRecordable(status, detail) {
		return failTransient
	}
	return failTerminal
}

// modelishRefusal reports a 400/422 that blames the model on this plan or
// provider, as opposed to the caller's body.
func modelishRefusal(detail string) bool {
	low := strings.ToLower(detail)
	if !strings.Contains(low, "model") {
		return false
	}
	for _, tok := range []string{"not supported", "unsupported", "not found", "does not exist", "no_plan", "model_not_found", "not available", "unavailable"} {
		if strings.Contains(low, tok) {
			return true
		}
	}
	return false
}

// quotaExhaustion reports provider/account exhaustion surfaced as 5xx (e.g.
// tuxevil "all accounts exhausted..." / "free tier over... cooldown"), so it
// gets quota backoff instead of a short transient retry.
func quotaExhaustion(detail string) bool {
	low := strings.ToLower(detail)
	for _, tok := range []string{
		"all accounts exhausted",
		"free tier over",
		"cooldown",
		"quota",
		"rate limit",
		"rate-limit",
		"too many requests",
		"insufficient_quota",
	} {
		if strings.Contains(low, tok) {
			return true
		}
	}
	return false
}

func backoff(base, cap time.Duration, streak int) time.Duration {
	d := base
	for i := 1; i < streak && d < cap; i++ {
		d *= 2
	}
	if d > cap {
		return cap
	}
	return d
}

func cooldownFor(cls failClass, retryAfter time.Duration, streak int) time.Duration {
	switch cls {
	case failQuota:
		// Retry-After is a floor, not the whole story: repeated 429s with a
		// short header must still escalate with the streak.
		d := backoff(30*time.Second, 15*time.Minute, streak)
		if retryAfter > d {
			if retryAfter > 24*time.Hour {
				return 24 * time.Hour
			}
			return retryAfter
		}
		return d
	case failAuth:
		return backoff(5*time.Minute, 30*time.Minute, streak)
	case failModelGone:
		return backoff(15*time.Minute, time.Hour, streak)
	case failTransient:
		d := backoff(10*time.Second, 5*time.Minute, streak)
		if retryAfter > d {
			if retryAfter > 15*time.Minute {
				return 15 * time.Minute
			}
			return retryAfter
		}
		return d
	default:
		return 0
	}
}

// parseRetryAfter reads a Retry-After header (seconds or HTTP-date).
func parseRetryAfter(v string, now time.Time) time.Duration {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	if secs, err := strconv.Atoi(v); err == nil {
		if secs <= 0 {
			return 0
		}
		return time.Duration(secs) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil {
		if d := t.Sub(now); d > 0 {
			return d
		}
	}
	return 0
}

// ---------------------------------------------------------------- candidates

type routeCandidate struct {
	Model       string
	Up          *upstream
	Score       float64
	Tier        int // auto: 0 above cutoff, 1 below, 2 unscored; explicit: 0
	ProviderIdx int
	Reason      string
}

// providersFor lists every served provider for a model id in merge order.
func (s *snapshot) providersFor(model string) []*upstream {
	if s == nil {
		return nil
	}
	if len(s.byID) > 0 {
		return s.byID[model]
	}
	if u := s.models[model]; u != nil {
		return []*upstream{u}
	}
	return nil
}

func (g *gateway) providerIndex(snap *snapshot, addr string) int {
	for i, u := range snap.upstreams {
		if u.addr == addr {
			return i
		}
	}
	return len(snap.upstreams)
}

// explicitCandidates orders every provider serving one model id. Provider
// order is the operator's merge order; learned health only sinks cooled or
// recently-failed providers below healthy ones.
func (g *gateway) explicitCandidates(model string, snap *snapshot) []routeCandidate {
	ups := snap.providersFor(model)
	out := make([]routeCandidate, 0, len(ups))
	health := g.healthMap()
	for i, u := range ups {
		out = append(out, routeCandidate{
			Model: model, Up: u, Tier: 0, ProviderIdx: i,
		})
	}
	g.sortCandidates(out, health, snap)
	return out
}

func (g *gateway) healthMap() map[string]healthRecord {
	if g.store == nil {
		return map[string]healthRecord{}
	}
	return g.store.health()
}

// sortCandidates orders candidates within their tier by learned health, then
// AA score, then provider order, then model id. Tiers never interleave.
func (g *gateway) sortCandidates(cands []routeCandidate, health map[string]healthRecord, snap *snapshot) {
	now := time.Now()
	var learned map[string]candHealth
	if g.router != nil {
		learned = g.router.snapshot()
	}
	// Decorate-sort-undecorate: health must travel with its candidate through
	// the sort. Comparing via parallel slices indexed by current position
	// silently compares other candidates' health after the first swap.
	type scored struct {
		c   routeCandidate
		h   candHealth
		rec *healthRecord
	}
	decorated := make([]scored, len(cands))
	for i, c := range cands {
		h, rec := healthFrom(learned, c.Up.addr, c.Model, health)
		c.Reason = candidateReason(c, h, rec, now)
		decorated[i] = scored{c: c, h: h, rec: rec}
	}
	sort.SliceStable(decorated, func(i, j int) bool {
		a, b := decorated[i], decorated[j]
		if a.c.Tier != b.c.Tier {
			return a.c.Tier < b.c.Tier
		}
		if c := compareHealth(a.h, b.h, a.rec, b.rec, now); c != 0 {
			return c < 0
		}
		if a.c.Score != b.c.Score {
			return a.c.Score > b.c.Score
		}
		if a.c.ProviderIdx != b.c.ProviderIdx {
			return a.c.ProviderIdx < b.c.ProviderIdx
		}
		return a.c.Model < b.c.Model
	})
	for i := range decorated {
		cands[i] = decorated[i].c
	}
}

func candidateReason(c routeCandidate, h candHealth, rec *healthRecord, now time.Time) string {
	parts := []string{}
	switch {
	case h.cooled(now):
		parts = append(parts, fmt.Sprintf("cooldown %s (%s)", humanDuration(h.CooldownUntil.Sub(now)), failClassName(h)))
	case evidenceRank(h, rec, rec != nil) == 0:
		parts = append(parts, "healthy")
	case evidenceRank(h, rec, rec != nil) == 2:
		parts = append(parts, "recently failed")
	default:
		parts = append(parts, "unproven")
	}
	if h.EWMAms > 0 {
		parts = append(parts, humanLatency(h.EWMAms))
	}
	if h.total() > 0 {
		parts = append(parts, fmt.Sprintf("%d/%d ok", h.Successes, h.total()))
	}
	if c.Score > 0 {
		parts = append(parts, fmt.Sprintf("score %g", c.Score))
	}
	return strings.Join(parts, " · ")
}

func failClassName(h candHealth) string {
	// Extension-set class wins; the status-derived name is only a fallback
	// for health synthesized from health records (which carry no class).
	if h.LastClass != failTerminal {
		return h.LastClass.String()
	}
	switch h.LastStatus {
	case 402, 429:
		return "quota"
	case 401, 403:
		return "auth"
	case 404, 410:
		return "model gone"
	}
	return "backing off"
}

func humanDuration(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm", int(d.Minutes()))
	}
	return fmt.Sprintf("%dh", int(d.Hours()))
}

func humanLatency(ms float64) string {
	if ms < 1000 {
		return fmt.Sprintf("%dms", int(ms))
	}
	return fmt.Sprintf("%.1fs", ms/1000)
}

// ---------------------------------------------------------------- attempt engine

// serveWithFailover walks candidates until one commits a response. kind is
// "auto:<category>" or "explicit" and only shapes the exhausted error.
func (g *gateway) serveWithFailover(w http.ResponseWriter, r *http.Request, pk bodyPeek, cands []routeCandidate, kind string) {
	pol := g.effectiveRoutingPolicy()
	if !pol.Enabled {
		if len(cands) > 1 {
			cands = cands[:1]
		}
	}
	if pol.MaxAttempts > 0 && len(cands) > pol.MaxAttempts {
		cands = cands[:pol.MaxAttempts]
	}
	isAuto := strings.HasPrefix(kind, "auto:")

	tried := make([]string, 0, len(cands))
	var lastErr string
	for i, cand := range cands {
		if err := r.Context().Err(); err != nil {
			log.Printf("route %s: client went away after %d attempt(s)", kind, len(tried))
			return
		}
		u := cand.Up
		if u == nil || u.url == nil {
			continue
		}
		body := pk.raw
		if cand.Model != pk.model {
			nb, err := rewriteBodyModel(pk.raw, cand.Model)
			if err != nil {
				writeError(w, http.StatusBadRequest, "routes need a JSON body the proxy can rewrite: "+err.Error(), "invalid_request_error", "unrewritable_body")
				return
			}
			body = nb
		}
		tried = append(tried, cand.Model+"@"+u.name)
		last := i == len(cands)-1

		committed, errText := g.attemptOnce(w, r, pk, cand, body, pol, last, kind)
		if committed {
			return
		}
		if errText != "" {
			lastErr = errText
		}
		if r.Context().Err() != nil {
			return
		}
	}

	msg := fmt.Sprintf("all %d option(s) failed for %s", len(tried), kind)
	if len(tried) > 0 {
		msg = fmt.Sprintf("%s failed after %d attempt(s) (%s): %s", kind, len(tried), strings.Join(tried, ", "), lastErr)
	}
	if isAuto {
		writeError(w, http.StatusServiceUnavailable, msg, "proxy_error", "auto_route_failed")
		return
	}
	writeError(w, http.StatusServiceUnavailable, msg, "proxy_error", "upstream_failed")
}

// attemptOnce tries one candidate. It returns committed=true when a response
// (success or terminal passthrough) has been written to the client.
func (g *gateway) attemptOnce(w http.ResponseWriter, r *http.Request, pk bodyPeek, cand routeCandidate, body []byte, pol routingPolicy, last bool, kind string) (bool, string) {
	u := cand.Up
	ctx, cancel := context.WithCancel(r.Context())
	var timer *time.Timer
	if to := pol.firstTokenTimeout(); to > 0 {
		timer = time.AfterFunc(to, cancel)
	}
	stopGuard := func() {
		if timer != nil {
			timer.Stop()
		}
	}
	// cancel is called on every non-committed path below and again via defer
	// on committed paths after the body has been copied. Committed paths must
	// stop the guard timer first so the copy is not cut at the deadline.
	started := time.Now()

	resp, err := g.autoDoContext(ctx, r, u, body)
	if err != nil {
		timedOut := ctx.Err() != nil && r.Context().Err() == nil
		stopGuard()
		cancel()
		if r.Context().Err() != nil {
			return false, ""
		}
		detail := err.Error()
		if timedOut {
			detail = "no response before the first-token timeout"
		}
		g.recordAttemptFailure(cand, 0, detail, 0, failTransient, time.Since(started), last, kind)
		return false, fmt.Sprintf("%s: %s", cand.Model, detail)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
		retryAfter := parseRetryAfter(resp.Header.Get("Retry-After"), time.Now())
		cls := classifyFailure(resp.StatusCode, string(snippet), retryAfter)
		if cls == failTerminal {
			stopGuard()
			defer cancel()
			g.markStatusWriter(w, cand)
			copyResponseHeaders(w.Header(), resp.Header)
			w.WriteHeader(resp.StatusCode)
			_, _ = w.Write(snippet)
			_ = copyBody(w, resp.Body)
			resp.Body.Close()
			g.router.recordEvent(routeEvent{Model: cand.Model, Provider: g.providerLabelName(u), Addr: u.addr, Status: resp.StatusCode, Error: healthErrText(string(snippet)), Action: "terminal"})
			return true, ""
		}
		resp.Body.Close()
		stopGuard()
		cancel()
		detail := fmt.Sprintf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(snippet)))
		g.recordAttemptFailure(cand, resp.StatusCode, detail, retryAfter, cls, time.Since(started), last, kind)
		return false, fmt.Sprintf("%s: HTTP %d", cand.Model, resp.StatusCode)
	}

	stream := pk.stream || strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream")
	if stream {
		return g.attemptStream(w, r, pk, cand, resp, ctx, cancel, stopGuard, started, last, kind)
	}
	return g.attemptBuffered(w, r, pk, cand, resp, ctx, cancel, stopGuard, started, last, kind)
}

func (g *gateway) attemptBuffered(w http.ResponseWriter, r *http.Request, pk bodyPeek, cand routeCandidate, resp *http.Response, ctx context.Context, cancel context.CancelFunc, stopGuard func(), started time.Time, last bool, kind string) (bool, string) {
	// Headers have arrived: that is the commit threshold for a buffered
	// (non-stream) response. The first-token budget must not become a
	// total-duration deadline that cancels slow-but-healthy bodies mid-read.
	stopGuard()
	data, err := io.ReadAll(io.LimitReader(resp.Body, bufferedResponseCap+1))
	if err != nil {
		timedOut := ctx.Err() != nil && r.Context().Err() == nil
		resp.Body.Close()
		stopGuard()
		cancel()
		if r.Context().Err() != nil {
			return false, ""
		}
		detail := "response body failed before anything was sent: " + err.Error()
		if timedOut {
			detail = "no complete response before the first-token timeout"
		}
		g.recordAttemptFailure(cand, 0, detail, 0, failTransient, time.Since(started), last, kind)
		return false, fmt.Sprintf("%s: %s", cand.Model, detail)
	}
	overCap := int64(len(data)) > bufferedResponseCap
	stopGuard()
	defer cancel()
	defer resp.Body.Close()
	g.markStatusWriter(w, cand)
	copyResponseHeaders(w.Header(), resp.Header)
	w.WriteHeader(resp.StatusCode)
	if overCap {
		_, _ = w.Write(data[:bufferedResponseCap])
		_ = copyBody(w, resp.Body)
	} else if len(data) > 0 {
		_, _ = w.Write(data)
	}
	elapsed := time.Since(started)
	g.recordAttemptSuccess(cand, elapsed, resp.StatusCode, elapsed)
	g.logRouteServed(kind, cand, resp.StatusCode)
	return true, ""
}

func (g *gateway) attemptStream(w http.ResponseWriter, r *http.Request, pk bodyPeek, cand routeCandidate, resp *http.Response, ctx context.Context, cancel context.CancelFunc, stopGuard func(), started time.Time, last bool, kind string) (bool, string) {
	isSSE := strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream")
	buf, firstErr := readUntilMeaningful(ctx, resp, isSSE)
	if firstErr != nil {
		timedOut := ctx.Err() != nil && r.Context().Err() == nil
		resp.Body.Close()
		stopGuard()
		cancel()
		if r.Context().Err() != nil {
			return false, ""
		}
		detail := "stream ended before the first token: " + firstErr.Error()
		if timedOut {
			detail = "no first token before the first-token timeout"
		}
		g.recordAttemptFailure(cand, 0, detail, 0, failTransient, time.Since(started), last, kind)
		return false, fmt.Sprintf("%s: %s", cand.Model, detail)
	}
	firstElapsed := time.Since(started)

	stopGuard()
	defer cancel()
	g.markStatusWriter(w, cand)
	sw := newSSEWriter(w, sseGrace, sseBeat, keepaliveFrame(r.URL.Path))
	defer sw.Close()
	copyResponseHeaders(sw.Header(), resp.Header)
	sw.Header().Del("Content-Length")
	sw.Header().Set("Cache-Control", "no-cache")
	sw.Header().Set("X-Accel-Buffering", "no")
	sw.WriteHeader(http.StatusOK)
	if len(buf) > 0 {
		_, _ = sw.Write(buf)
		flush(sw)
	}
	copyErr := copyBody(sw, resp.Body)
	resp.Body.Close()
	total := time.Since(started)
	if copyErr != nil && r.Context().Err() == nil {
		// The client already has a partial answer; this cannot fail over, but
		// the next request should start somewhere else.
		g.recordAttemptFailure(cand, 0, "stream broke mid-answer: "+copyErr.Error(), 0, failTransient, total, true, kind)
		log.Printf("route %s: %s via %s stream broke after commit: %v", kind, cand.Model, g.providerLabelName(cand.Up), copyErr)
		return true, ""
	}
	g.recordAttemptSuccess(cand, firstElapsed, resp.StatusCode, total)
	g.logRouteServed(kind, cand, resp.StatusCode)
	return true, ""
}

func (g *gateway) logRouteServed(kind string, cand routeCandidate, status int) {
	log.Printf("route %s: served %s via %s (HTTP %d)", kind, cand.Model, g.providerLabelName(cand.Up), status)
}

func (g *gateway) markStatusWriter(w http.ResponseWriter, cand routeCandidate) {
	if sw, ok := w.(*statusWriter); ok {
		sw.model = cand.Model
		sw.upstream = g.providerLabelName(cand.Up)
	}
}

func (g *gateway) recordAttemptSuccess(cand routeCandidate, latency time.Duration, status int, total time.Duration) {
	ms := latency.Milliseconds()
	if ms < 1 {
		ms = 1
	}
	g.noteRequestOutcome(cand.Model, cand.Up.addr, status, ms, "")
}

func (g *gateway) recordAttemptFailure(cand routeCandidate, status int, detail string, retryAfter time.Duration, cls failClass, latency time.Duration, last bool, kind string) {
	action := "failover"
	if last {
		action = "exhausted"
	}
	display := g.providerLabelName(cand.Up)
	if g.router != nil {
		g.router.recordEvent(routeEvent{Model: cand.Model, Provider: display, Addr: cand.Up.addr, Status: status, Error: healthErrText(detail), Action: action})
	}
	log.Printf("route %s: %s via %s failed (%s, %s), %s", kind, cand.Model, display, cls, healthErrText(detail), action)
	// Persisted health evidence (model-keyed, as before) so the dashboard and
	// health records see real-traffic failures too.
	if recordableFailure(status, detail) {
		g.noteRequestFailure(cand.Model, cand.Up.addr, status, detail, latency, retryAfter)
	}
}

// noteRequestFailure records a real request failure as health evidence for
// the serving provider, so the next request can sink that candidate.
func (g *gateway) noteRequestFailure(id, addr string, status int, detail string, latency time.Duration, retryAfter time.Duration) {
	if id == "" || !recordableFailure(status, detail) {
		return
	}
	ms := latency.Milliseconds()
	if ms < 1 {
		ms = 1
	}
	if g.router != nil && addr != "" {
		g.router.observeFailure(addr, id, status, detail, classifyFailure(status, detail, retryAfter), retryAfter)
	}
	if g.store == nil {
		return
	}
	rec := healthRecord{At: time.Now().UTC().Round(time.Second), OK: false, MS: ms, Status: status, Addr: addr}
	rec.Error = healthErrText(detail)
	if status > 0 && !strings.HasPrefix(rec.Error, "HTTP ") {
		rec.Error = fmt.Sprintf("HTTP %d: %s", status, rec.Error)
	}
	if strings.TrimSpace(rec.Error) == "" {
		rec.Error = fmt.Sprintf("request: HTTP %d", status)
	}
	g.store.setHealth(id, rec)
}

// readUntilMeaningful buffers stream bytes until a content-bearing chunk
// arrives, the context ends, or the body ends. It never writes to the client.
func readUntilMeaningful(ctx context.Context, resp *http.Response, isSSE bool) ([]byte, error) {
	var buf []byte
	tmp := make([]byte, 8192)
	for {
		type chunkRes struct {
			n   int
			err error
		}
		ch := make(chan chunkRes, 1)
		go func() {
			n, err := resp.Body.Read(tmp)
			ch <- chunkRes{n, err}
		}()
		select {
		case <-ctx.Done():
			resp.Body.Close()
			return buf, ctx.Err()
		case rs := <-ch:
			if rs.n > 0 {
				buf = append(buf, tmp[:rs.n]...)
				if !isSSE || sseMeaningful(buf) || len(buf) >= preTokenBufferCap {
					return buf, nil
				}
			}
			if rs.err != nil {
				if rs.err == io.EOF && len(buf) == 0 {
					return buf, io.EOF
				}
				if rs.err == io.EOF {
					return buf, io.ErrUnexpectedEOF
				}
				return buf, rs.err
			}
		}
	}
}

// sseMeaningful reports whether buffered SSE bytes contain a content-bearing
// data event (not comments, heartbeats with empty deltas, or [DONE] alone).
func sseMeaningful(chunk []byte) bool {
	for _, line := range strings.Split(string(chunk), "\n") {
		line = strings.TrimSpace(line)
		payload, ok := strings.CutPrefix(line, "data:")
		if !ok {
			continue
		}
		payload = strings.TrimSpace(payload)
		if payload == "" || payload == "[DONE]" {
			continue
		}
		if payloadMeaningful(payload) {
			return true
		}
	}
	return false
}

func payloadMeaningful(payload string) bool {
	var doc map[string]any
	if json.Unmarshal([]byte(payload), &doc) != nil {
		return true
	}
	if choices, ok := doc["choices"].([]any); ok {
		for _, c := range choices {
			cm, _ := c.(map[string]any)
			if cm == nil {
				continue
			}
			if s, _ := cm["text"].(string); s != "" {
				return true
			}
			if valueHasContent(cm["delta"]) || valueHasContent(cm["message"]) {
				return true
			}
		}
		return false
	}
	if s, _ := doc["delta"].(string); s != "" {
		return true
	}
	if valueHasContent(doc["delta"]) {
		return true
	}
	if s, _ := doc["output_text"].(string); s != "" {
		return true
	}
	if valueHasContent(doc["output"]) {
		return true
	}
	if resp, ok := doc["response"]; ok && valueHasContent(resp) {
		// response.created carries only metadata; valueHasContent requires a
		// text/content key below, so lifecycle events still read as empty.
		return true
	}
	return false
}

func valueHasContent(v any) bool {
	switch t := v.(type) {
	case string:
		return t != ""
	case []any:
		for _, e := range t {
			if valueHasContent(e) {
				return true
			}
		}
	case map[string]any:
		for k, val := range t {
			switch k {
			case "text", "content", "output_text":
				if valueHasContent(val) {
					return true
				}
			case "tool_calls", "function_call":
				// A completion that answers with tool calls (OpenAI chat
				// deltas: choices[].delta.tool_calls[].function.name/arguments,
				// or legacy function_call) is live output even when no text
				// content ever arrives; without this the whole stream reads
				// as empty and fails at EOF.
				if nonEmptyField(val) {
					return true
				}
			case "reasoning_content", "reasoning":
				// Reasoning TOKENS are strings. The Responses API response
				// object also carries a `reasoning` metadata map (effort,
				// summary) on lifecycle events like response.created — that
				// must stay non-meaningful or the first-token guard is
				// committed before any output exists.
				if s, ok := val.(string); ok && s != "" {
					return true
				}
			default:
				if valueHasContent(val) {
					// Only descend freely through output-shaped containers;
					// a nested delta/message under choices is handled above.
					if k == "output" || k == "message" || k == "delta" {
						return true
					}
				}
			}
		}
	}
	return false
}

// nonEmptyField reports whether an output field carries something (a
// non-empty string, or a list/object with at least one entry). Booleans and
// numbers alone are metadata, never content.
func nonEmptyField(v any) bool {
	switch t := v.(type) {
	case string:
		return t != ""
	case []any:
		return len(t) > 0
	case map[string]any:
		return len(t) > 0
	}
	return false
}

// --- response copying helpers (shared with autoroute_forward) ---

var hopByHopHeaders = map[string]bool{
	"connection": true, "keep-alive": true, "proxy-authenticate": true,
	"proxy-authorization": true, "te": true, "trailer": true,
	"transfer-encoding": true, "upgrade": true,
}

func copyResponseHeaders(dst, src http.Header) {
	for k, vals := range src {
		if hopByHopHeaders[strings.ToLower(k)] {
			continue
		}
		dst.Del(k)
		for _, v := range vals {
			dst.Add(k, v)
		}
	}
}

func copyBody(dst io.Writer, src io.Reader) error {
	buf := make([]byte, 32<<10)
	for {
		n, err := src.Read(buf)
		if n > 0 {
			if _, werr := dst.Write(buf[:n]); werr != nil {
				return werr
			}
			flushWriter(dst)
		}
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
	}
}

func flushWriter(w io.Writer) {
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
		return
	}
	if u, ok := w.(interface{ Unwrap() http.ResponseWriter }); ok {
		flush(u.Unwrap())
	}
}

// ---------------------------------------------------------------- dashboard API

func (g *gateway) policyOut() map[string]any {
	p := g.effectiveRoutingPolicy()
	source := "flags"
	if g.store != nil && g.store.routingPolicy() != nil {
		source = "dashboard"
	}
	return map[string]any{
		"enabled":                p.Enabled,
		"max_attempts":           p.MaxAttempts,
		"first_token_timeout_ms": p.FirstTokenTimeoutMS,
		"source":                 source,
	}
}

func candidateState(h candHealth, rec *healthRecord, now time.Time) string {
	switch {
	case h.cooled(now):
		return "cooldown"
	case evidenceRank(h, rec, rec != nil) == 0:
		return "healthy"
	case evidenceRank(h, rec, rec != nil) == 2:
		return "failed"
	default:
		return "unknown"
	}
}

// providerLabelName resolves an upstream's display name (operator label or
// its own name) for logs and failover events.
func (g *gateway) providerLabelName(u *upstream) string {
	if g.store != nil {
		if p, ok := g.store.providerPrefs()[u.addr]; ok && p.Label != "" {
			return p.Label
		}
	}
	return u.name
}

func (g *gateway) candidateOut(c routeCandidate, h candHealth, rec *healthRecord, now time.Time, providerName string) map[string]any {
	out := map[string]any{
		"model": c.Model, "provider": providerName, "addr": c.Up.addr,
		"tier": c.Tier, "provider_idx": c.ProviderIdx, "score": c.Score,
		"reason": c.Reason, "state": candidateState(h, rec, now),
		"successes": h.Successes, "failures": h.Failures,
		"fail_streak": h.FailStreak, "ewma_ms": int64(h.EWMAms),
		"last_status": h.LastStatus, "last_error": h.LastErr,
		"history": h.History,
	}
	if h.total() > 0 {
		out["success_rate"] = h.successRate()
	}
	if h.cooled(now) {
		out["cooldown_until"] = h.CooldownUntil
		out["cooldown_ms"] = h.CooldownUntil.Sub(now).Milliseconds()
	}
	if !h.LastAt.IsZero() {
		out["last_at"] = h.LastAt
	}
	if rec != nil {
		out["health"] = rec
	}
	weekOK, weekFail := 0, 0
	hasWeek := false
	if rec != nil && len(rec.Days) > 0 {
		hasWeek = true
		for _, d := range rec.Days {
			weekOK += d.OK
			weekFail += d.Fail
		}
	}
	if hasWeek {
		out["week_ok"] = weekOK
		out["week_fail"] = weekFail
		out["week_total"] = weekOK + weekFail
	}
	return out
}

func (g *gateway) candidateRows(cands []routeCandidate) []map[string]any {
	now := time.Now()
	health := g.healthMap()
	var learned map[string]candHealth
	if g.router != nil {
		learned = g.router.snapshot()
	}
	prefs := map[string]providerPref{}
	if g.store != nil {
		prefs = g.store.providerPrefs()
	}
	out := make([]map[string]any, 0, len(cands))
	for _, c := range cands {
		h, rec := healthFrom(learned, c.Up.addr, c.Model, health)
		if c.Reason == "" {
			c.Reason = candidateReason(c, h, rec, now)
		}
		out = append(out, g.candidateOut(c, h, rec, now, providerDisplayName(c.Up.name, prefs[c.Up.addr].Label)))
	}
	return out
}

// dashRoutingEvents serves only the recent failover events, for the Events
// page panel (the full routing payload carries every candidate).
func (g *gateway) dashRoutingEvents(w http.ResponseWriter, r *http.Request) {
	events := []routeEvent{}
	if g.router != nil {
		if ev := g.router.recentEvents(); ev != nil {
			events = ev
		}
	}
	writeJSON(w, 200, map[string]any{"events": events})
}

func (g *gateway) dashRoutingGet(w http.ResponseWriter, r *http.Request) {
	snap := g.snap.Load()
	var all []routeCandidate
	byModel := map[string][]routeCandidate{}
	if snap != nil {
		for _, id := range snap.list {
			for _, u := range snap.providersFor(id) {
				c := routeCandidate{Model: id, Up: u, ProviderIdx: g.providerIndex(snap, u.addr)}
				all = append(all, c)
				byModel[id] = append(byModel[id], c)
			}
		}
	}
	g.sortCandidates(all, g.healthMap(), snap)

	dups := []map[string]any{}
	for _, id := range snapIDs(snap) {
		cands := byModel[id]
		if len(cands) < 2 {
			continue
		}
		g.sortCandidates(cands, g.healthMap(), snap)
		dups = append(dups, map[string]any{"model": id, "providers": g.candidateRows(cands)})
	}

	routes := []map[string]any{}
	for _, row := range g.autoRouteRows() {
		if !row.Enabled {
			continue
		}
		cat, known := g.routeCategory(row.Category)
		if !known {
			continue
		}
		cands := g.autoCandidates(cat, row.MinScore)
		shown := cands
		if len(shown) > 12 {
			shown = shown[:12]
		}
		routes = append(routes, map[string]any{
			"category": row.Category, "label": row.Label, "model_id": row.ModelID,
			"target": row.Target, "min_score": row.MinScore, "fallback": row.Fallback,
			"reason": row.Reason, "candidates_total": len(cands),
			"candidates": g.candidateRows(shown),
		})
	}

	attempts, successes, failures, failovers := int64(0), int64(0), int64(0), int64(0)
	cooled := 0
	if g.router != nil {
		attempts, successes, failures, failovers = g.router.totals()
		cooled = g.router.cooledCount(time.Now())
	}
	var events []routeEvent
	if g.router != nil {
		events = g.router.recentEvents()
	}
	writeJSON(w, 200, map[string]any{
		"policy":     g.policyOut(),
		"summary":    map[string]any{"attempts": attempts, "successes": successes, "failures": failures, "failovers": failovers, "cooled_now": cooled},
		"routes":     routes,
		"duplicates": dups,
		"candidates": g.candidateRows(all),
		"events":     events,
	})
}

func snapIDs(snap *snapshot) []string {
	if snap == nil {
		return nil
	}
	out := append([]string(nil), snap.list...)
	sort.Strings(out)
	return out
}

func (g *gateway) dashRoutingPut(w http.ResponseWriter, r *http.Request, dev *device) {
	var body struct {
		Enabled             *bool  `json:"enabled"`
		MaxAttempts         *int   `json:"max_attempts"`
		FirstTokenTimeoutMS *int64 `json:"first_token_timeout_ms"`
	}
	if err := readJSON(r, &body); err != nil {
		errJSON(w, http.StatusBadRequest, "invalid json")
		return
	}
	p := g.effectiveRoutingPolicy()
	if body.Enabled != nil {
		p.Enabled = *body.Enabled
	}
	if body.MaxAttempts != nil {
		if *body.MaxAttempts < 0 || *body.MaxAttempts > maxAttemptsLimit {
			errJSON(w, http.StatusBadRequest, fmt.Sprintf("max_attempts must be between 0 and %d", maxAttemptsLimit))
			return
		}
		p.MaxAttempts = *body.MaxAttempts
	}
	if body.FirstTokenTimeoutMS != nil {
		if *body.FirstTokenTimeoutMS < 0 || *body.FirstTokenTimeoutMS > maxFirstTokenTimeoutMS {
			errJSON(w, http.StatusBadRequest, "first_token_timeout_ms out of range")
			return
		}
		p.FirstTokenTimeoutMS = *body.FirstTokenTimeoutMS
	}
	if g.store == nil {
		errJSON(w, http.StatusServiceUnavailable, "state unavailable")
		return
	}
	g.store.setRoutingPolicy(p)
	verdict := "off"
	if p.Enabled {
		verdict = "on"
	}
	g.audit("routing", "failover %s, max attempts %d, first-token timeout %dms (by %s)", verdict, p.MaxAttempts, p.FirstTokenTimeoutMS, dev.Name)
	writeJSON(w, 200, map[string]any{"ok": true, "policy": g.policyOut()})
}
