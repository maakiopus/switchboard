package main

// Functional model health.
//
// A catalog entry can look healthy while the model behind it is broken: the
// upstream keeps listing it, authentication still passes, and the failure only
// shows up on a real request. So the proxy sends a minimal chat completion
// ("hi", a handful of tokens) straight to the provider that serves the model
// and records what came back.
//
// Results are persisted per model id (state.json `health`) so the dashboard can
// show "ok 1.2s, 4m ago" or the provider's error without re-spending requests.
// A failing check hides the model with reason "auto"; two consecutive successes
// bring it back. A manual hide stays put: the operator's call outranks the sweep.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// healthPrompt is deliberately trivial: the point is reachability, not quality.
const healthPrompt = "hi"

// healthConcurrency caps simultaneous checks: providers are local and small.
const healthConcurrency = 4

// healthChecker runs functional checks and exposes progress to the dashboard.
type healthChecker struct {
	g     *gateway
	mu    sync.Mutex
	run   bool
	total int
	done  int
	began time.Time
	last  time.Time
	// providerAddr, when set, pins a manual provider sweep to that
	// provider instead of probing each model failover-style.
	providerAddr string
	// respectOptOut, when set, makes a scheduled sweep skip providers that
	// turned scheduled checks off; manual sweeps deliberately ignore it.
	respectOptOut bool
}

func newHealthChecker(g *gateway) *healthChecker { return &healthChecker{g: g} }

// busy reports whether a health sweep is already running, plus progress.
func (p *healthChecker) busy() (running bool, done, total int, started, last time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.run, p.done, p.total, p.began, p.last
}

// start launches checks for the given model ids in the background and reports
// false when a sweep is already in flight.
func (p *healthChecker) start(ids []string) bool {
	return p.startSweep(ids, "")
}

// startScheduledHealth is the scheduler's sweep: unlike a manual one it honours each
// provider's scheduled-checks opt-out.
func (p *healthChecker) startScheduledHealth(ids []string) bool {
	return p.startSweepMode(ids, "", true)
}

// startProviderHealth is start pinned to one provider (manual per-provider check):
// every id is healthd against that provider only, never its siblings.
func (p *healthChecker) startProviderHealth(addr string, ids []string) bool {
	return p.startSweep(ids, addr)
}

func (p *healthChecker) startSweep(ids []string, providerAddr string) bool {
	return p.startSweepMode(ids, providerAddr, false)
}

func (p *healthChecker) startSweepMode(ids []string, providerAddr string, respectOptOut bool) bool {
	p.mu.Lock()
	if p.run {
		p.mu.Unlock()
		return false
	}
	if len(ids) == 0 {
		p.mu.Unlock()
		return false
	}
	p.run, p.total, p.done, p.began = true, len(ids), 0, time.Now()
	p.providerAddr = providerAddr
	p.respectOptOut = respectOptOut
	p.mu.Unlock()

	go p.sweep(ids)
	return true
}

// sweep health ids with bounded concurrency and stores each result.
func (p *healthChecker) sweep(ids []string) {
	// A pinned (per-provider) sweep must not auto-hide or restore models:
	// its results describe one provider's copy only, never the model's
	// global state. Captured here (before goroutines launch) to keep the
	// read race-free against the defer clear below.
	pinned := p.providerAddr != ""
	pinAddr := p.providerAddr
	respectOptOut := p.respectOptOut
	defer func() {
		p.mu.Lock()
		p.run = false
		p.providerAddr = ""
		p.respectOptOut = false
		p.last = time.Now()
		done, total := p.done, p.total
		p.mu.Unlock()
		log.Printf("health: sweep finished, %d/%d models checked", done, total)
		if p.g.feed != nil {
			p.g.feed.publish(healthEvent{Kind: "sweep-end", Done: done, Total: total, At: time.Now().UTC()})
		}
		if !pinned {
			p.g.restorePassingModels()
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), p.g.modelHealthTimeout()*time.Duration(len(ids)+1))
	defer cancel()

	if p.g.feed != nil {
		p.g.feed.publish(healthEvent{Kind: "sweep-start", Total: len(ids), At: time.Now().UTC()})
	}

	recs := make([]healthRecord, len(ids))
	sem := make(chan struct{}, healthConcurrency)
	var wg sync.WaitGroup
	for i, id := range ids {
		wg.Add(1)
		go func(i int, id string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			var rec healthRecord
			if pinned {
				rec = p.g.checkModelAt(ctx, id, p.g.upstreamByAddr(pinAddr))
			} else {
				rec = p.g.checkAnyProvider(ctx, id, respectOptOut)
			}
			recs[i] = rec
			if rec.Skipped {
				// Nothing was attempted (every provider opted out). Do not
				// record it as a failure, hide the model, or show it.
				p.mu.Lock()
				p.done++
				p.mu.Unlock()
				return
			}
			// The health ledger is keyed by model id, so a pinned
			// per-provider check must not overwrite a sibling provider's
			// record (see the pinned contract above).
			if p.g.store != nil && (!pinned || healthRecordOwns(p.g.store, id, rec.Addr)) {
				p.g.store.setHealth(id, rec)
			}
			p.g.noteHealthOutcome(id, rec)
			p.mu.Lock()
			p.done++
			done := p.done
			p.mu.Unlock()
			if !rec.OK {
				log.Printf("health: %s failed: %s", id, rec.Error)
			}
			if p.g.feed != nil {
				ok := rec.OK
				p.g.feed.publish(healthEvent{
					Kind: "health", Model: id, OK: &ok, MS: rec.MS, Status: rec.Status,
					Error: rec.Error, Done: done, Total: len(ids), At: time.Now().UTC(),
				})
			}
		}(i, id)
	}
	wg.Wait()

	// Hide the fresh failures after the sweep so a batch costs one re-index.
	// Pinned sweeps never hide: a single dead copy says nothing about the
	// model's other providers.
	if pinned {
		return
	}
	failed := make([]string, 0, len(ids))
	for i, rec := range recs {
		if !rec.OK && !rec.Skipped {
			failed = append(failed, ids[i])
		}
	}
	p.g.autoHideFailed(failed)
}

// autoHideFailed hides models whose check just failed, unless the operator hid
// them manually or they are already auto-hidden.
func (g *gateway) autoHideFailed(ids []string) {
	if g.store == nil || len(ids) == 0 {
		return
	}
	hide := make([]string, 0, len(ids))
	for _, id := range ids {
		if g.store.hideReason(id) != "" {
			continue
		}
		// A quota/limit answer says the provider account is out of allowance,
		// not that the model is broken. Retry it, never hide the catalog for it.
		if rec, ok := g.store.health()[id]; ok && healthQuota(rec) {
			continue
		}
		hide = append(hide, id)
	}
	if len(hide) == 0 {
		return
	}
	g.store.setModelHiddenAuto(hide, true, true)
	list := auditList(hide)
	g.audit("models", "hid %d model(s) after a failed check (auto): %s", len(hide), list)
	log.Printf("health: auto-hid %d model(s) after failed checks: %s", len(hide), list)
	g.reindex()
}

// checkModel sends one minimal completion for id via its catalog winner and
// reports the outcome.
func (g *gateway) checkModel(ctx context.Context, id string) healthRecord {
	return g.checkModelAt(ctx, id, g.healthTarget(id))
}

// healthProviders lists every provider that could answer id: served providers
// in merge order, falling back to any catalog provider listing it (a hidden
// provider's copy is still healthable for restore checks).
func (g *gateway) healthProviders(id string) []*upstream {
	snap := g.snap.Load()
	if snap == nil {
		return nil
	}
	if ups := snap.providersFor(id); len(ups) > 0 {
		return ups
	}
	var out []*upstream
	for _, u := range snap.all {
		for _, m := range u.models {
			if m == id {
				out = append(out, u)
				break
			}
		}
	}
	return out
}

func (g *gateway) upstreamByAddr(addr string) *upstream {
	snap := g.snap.Load()
	if snap == nil {
		return nil
	}
	for _, u := range snap.all {
		if u.addr == addr {
			return u
		}
	}
	return nil
}

// checkAnyProvider health id failover-style: each serving provider in merge
// order until one answers. skipOptedOut drops providers that turned scheduled
// checks off (a scheduled sweep); manual sweeps pass false. The record carries
// the answering provider's addr (or the first tried provider's failure when all
// fail), so a sibling provider's dead copy can never poison this provider's
// health or hide the model while any copy still answers.
func (g *gateway) checkAnyProvider(ctx context.Context, id string, skipOptedOut bool) healthRecord {
	ups := g.healthProviders(id)
	if len(ups) == 0 {
		return healthRecord{At: time.Now().UTC(), Error: "model not served by any provider"}
	}
	var first healthRecord
	tried := 0
	for _, u := range ups {
		if skipOptedOut && g.store != nil && g.store.healthDisabled(u.addr) {
			continue
		}
		tried++
		rec := g.checkModelAt(ctx, id, u)
		if rec.OK {
			return rec
		}
		if tried == 1 {
			first = rec
		}
	}
	if tried == 0 {
		return healthRecord{At: time.Now().UTC(), Error: "every provider opted out of checks", Skipped: true}
	}
	return first
}

// healthRecordOwns reports whether the persisted health for id is absent, legacy
// (no provider tag), or already this provider's copy - i.e. whether writing a
// new record would not clobber a sibling provider's.
func healthRecordOwns(st *store, id, addr string) bool {
	rec, ok := st.health()[id]
	return !ok || rec.Addr == "" || rec.Addr == addr
}

// noteHealthOutcome feeds a health result into learned routing health for the
// provider that produced it, so health and live evidence stay one memory:
// a passing check clears that candidate's cooldown/streak, a recordable
// failure cools it with the shared classifier.
func (g *gateway) noteHealthOutcome(id string, rec healthRecord) {
	if g.router == nil || rec.Addr == "" {
		return
	}
	if rec.OK {
		g.router.observeSuccess(rec.Addr, id, rec.MS)
		return
	}
	if recordableFailure(rec.Status, rec.Error) {
		g.router.observeFailure(rec.Addr, id, rec.Status, rec.Error, classifyFailure(rec.Status, rec.Error, 0), 0)
	}
}

// checkModelAt sends one minimal completion for id to one provider.
func (g *gateway) checkModelAt(ctx context.Context, id string, u *upstream) healthRecord {
	if u == nil {
		return healthRecord{At: time.Now().UTC(), Error: "model not served by any provider"}
	}
	payload, err := json.Marshal(map[string]any{
		"model":      id,
		"messages":   []map[string]string{{"role": "user", "content": healthPrompt}},
		"max_tokens": 16,
		"stream":     false,
	})
	if err != nil {
		return healthRecord{At: time.Now().UTC(), Error: err.Error()}
	}
	reqCtx, cancel := context.WithTimeout(ctx, g.modelHealthTimeout())
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, u.url.String()+"/v1/chat/completions", bytes.NewReader(payload))
	if err != nil {
		return healthRecord{At: time.Now().UTC(), Error: err.Error()}
	}
	req.Header.Set("Content-Type", "application/json")
	if u.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+u.apiKey)
	}
	start := time.Now()
	// The per-request context carries the health budget; a shared client with a
	// shorter Timeout would fail healthy cold models.
	client := g.fetch
	if client == nil || client.Timeout > 0 && client.Timeout < g.modelHealthTimeout() {
		client = healthClient
	}
	resp, err := client.Do(req)
	rec := healthRecord{At: time.Now().UTC().Round(time.Second), Addr: u.addr}
	if err != nil {
		rec.Error = healthErrText(err.Error())
		return rec
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	rec.MS = time.Since(start).Milliseconds()
	rec.Status = resp.StatusCode

	switch {
	case resp.StatusCode < 200 || resp.StatusCode >= 300:
		rec.Error = healthErrText(fmt.Sprintf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body))))
	case !looksLikeCompletion(body):
		rec.Error = "response was not a completion"
	default:
		rec.OK = true
	}
	return rec
}

// modelHealthTimeout is the configured per-model check budget with a safe floor.
func (g *gateway) modelHealthTimeout() time.Duration {
	if g.cfg.modelHealthTimeout > 0 {
		return g.cfg.modelHealthTimeout
	}
	return 45 * time.Second
}

// restorePassingModels brings back models hidden only because a health failed.
// Two consecutive successes are required; a manual hide is never touched.
func (g *gateway) restorePassingModels() {
	if g.store == nil {
		return
	}
	health := g.store.health()
	var back []string
	for id, rec := range health {
		if !g.store.autoHidden(id) {
			continue
		}
		// Two passing checks is the rule for a real failure. A quota answer is
		// not a failure at all, so it restores on the next sweep.
		if rec.OK && rec.Streak >= 2 || healthQuota(rec) {
			back = append(back, id)
		}
	}
	if len(back) == 0 {
		return
	}
	sort.Strings(back)
	g.store.setModelHidden(back, false)
	g.audit("models", "unhid %d model(s) after two passing checks: %s", len(back), auditList(back))
	g.reindex()
}

// healthQuota reports a provider-account limit rather than a broken model: the
// request was rejected because the allowance ran out, the model never answered
// badly. Those are retried aggressively and never auto-hidden.
func healthQuota(rec healthRecord) bool {
	switch rec.Status {
	case 402, 429:
		return true
	}
	msg := strings.ToLower(rec.Error)
	for _, tok := range []string{"quota", "rate limit", "rate-limit", "usage limit", "insufficient", "credit"} {
		if strings.Contains(msg, tok) {
			return true
		}
	}
	return false
}

// auditList joins model ids for one terse audit line.
func auditList(ids []string) string {
	safe := make([]string, len(ids))
	for i, id := range ids {
		safe[i] = logSafe(id)
	}
	list := strings.Join(safe, ", ")
	if len(list) > 180 {
		list = list[:177] + "..."
	}
	return list
}

// healthClient has no global timeout: checkModel bounds each check with its own
// context so a slow-but-healthy model is not recorded as failed.
var healthClient = &http.Client{}

// healthTarget picks the provider that answers this model id, falling back to
// any provider that lists it (a hidden model is still healthable).
func (g *gateway) healthTarget(id string) *upstream {
	snap := g.snap.Load()
	if u := snap.models[id]; u != nil {
		return u
	}
	for _, u := range snap.all {
		for _, m := range u.models {
			if m == id {
				return u
			}
		}
	}
	return nil
}

// looksLikeCompletion accepts the shapes local gateways actually return.
func looksLikeCompletion(body []byte) bool {
	if len(body) == 0 {
		return false
	}
	var doc map[string]any
	if json.Unmarshal(body, &doc) != nil {
		return false
	}
	if e, ok := doc["error"]; ok && e != nil {
		return false
	}
	_, hasChoices := doc["choices"]
	_, hasOutput := doc["output"]
	return hasChoices || hasOutput
}

// healthErrText keeps provider errors readable in the ledger cell and tooltip:
// gateways usually answer `{"error":{"message":"..."}}`, so the message is
// lifted out instead of showing raw JSON.
func healthErrText(s string) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\n", " "))
	if i := strings.Index(s, ": "); strings.HasPrefix(s, "HTTP ") && i > 0 {
		if msg := jsonErrMessage(s[i+2:]); msg != "" {
			s = s[:i] + ": " + msg
		}
	}
	if len(s) > 160 {
		s = s[:157] + "..."
	}
	return s
}

// jsonErrMessage pulls a human sentence out of an error body.
func jsonErrMessage(body string) string {
	var doc struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
		Message string `json:"message"`
	}
	if json.Unmarshal([]byte(body), &doc) != nil {
		return ""
	}
	if doc.Error.Message != "" {
		return doc.Error.Message
	}
	return doc.Message
}

// healthAllIDs lists served models in catalog order for a sweep.
// healthAllIDs is the "check everything" list. It honours the same provider
// opt-out as the scheduler: a provider that disabled scheduled checks (an
// account-gated upstream, for example) must not be hit by a bulk sweep either.
// An explicit model list still overrides this — that is a deliberate action.
func (g *gateway) healthAllIDs() []string {
	snap := g.snap.Load()
	out := make([]string, 0, len(snap.list))
	for _, id := range snap.list {
		if g.healthSkipped(id) {
			continue
		}
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// providerHealthIDs lists one provider's models for a manual provider check.
// It intentionally bypasses the scheduled-checks opt-out (that is the point
// of the override button) but still skips manually hidden models; auto-hidden
// models stay in, since a passing check is how they earn a restore.
func (g *gateway) providerHealthIDs(addr string) []string {
	snap := g.snap.Load()
	if snap == nil {
		return nil
	}
	var out []string
	for _, u := range snap.all {
		if u.addr != addr {
			continue
		}
		for _, id := range u.models {
			if g.store != nil && g.store.hideReason(id) == hideManual {
				continue
			}
			out = append(out, id)
		}
	}
	sort.Strings(out)
	return out
}

// healthScheduledIDs lists what a scheduled sweep may check: served models plus
// auto-hidden ones, which must keep passing to earn a restore. Manual hides are
// left alone, and a model whose serving provider opted out of scheduled checks
// is skipped — the operator can still health it by hand.
func (g *gateway) healthScheduledIDs() []string {
	snap := g.snap.Load()
	seen := make(map[string]bool, len(snap.list))
	out := make([]string, 0, len(snap.list))
	for _, id := range snap.list {
		if g.healthSkipped(id) {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	if g.store != nil {
		for _, u := range snap.all {
			for _, id := range u.models {
				if seen[id] || !g.store.autoHidden(id) || g.healthSkipped(id) {
					continue
				}
				seen[id] = true
				out = append(out, id)
			}
		}
	}
	sort.Strings(out)
	return out
}

// healthSkipped reports whether every provider serving this model opted out of
// scheduled probing. One sibling with checks on keeps the model scheduled; the
// walk itself skips the opted-out providers (checkAnyProvider).
func (g *gateway) healthSkipped(id string) bool {
	if g.store == nil {
		return false
	}
	ups := g.healthProviders(id)
	if len(ups) == 0 {
		return false
	}
	for _, u := range ups {
		if !g.store.healthDisabled(u.addr) {
			return false
		}
	}
	return true
}

// healthDue reports whether a model is due for a check. A model never healthd is
// due at once; a failed or auto-hidden one uses the retry interval when that is
// enabled. A zero interval means the model is not scheduled.
func healthDue(rec healthRecord, have, autoHidden bool, now time.Time, interval, retry time.Duration) bool {
	if !have || rec.At.IsZero() {
		return true
	}
	every := interval
	if retry > 0 && (autoHidden || !rec.OK) {
		every = retry
	}
	if every <= 0 {
		return false
	}
	return now.Sub(rec.At) >= every
}

// dueHealthIDs selects the scheduled models whose last check is old enough.
func (g *gateway) dueHealthIDs(interval, retry time.Duration, now time.Time) []string {
	ids := g.healthScheduledIDs()
	health := map[string]healthRecord{}
	if g.store != nil {
		health = g.store.health()
	}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		rec, have := health[id]
		auto := g.store != nil && g.store.autoHidden(id)
		if healthDue(rec, have, auto, now, interval, retry) {
			out = append(out, id)
		}
	}
	return out
}

// healthTick is how often the scheduler re-evaluates due times.
const healthTick = time.Minute

// loop runs the adaptive schedule: a minute tick selects the models whose last
// check is older than their interval. A zero model interval disables scheduled
// checks; a zero retry interval leaves failed models on the normal cadence.
func (p *healthChecker) loop(interval, retry time.Duration) {
	if interval <= 0 {
		log.Printf("health: scheduled checks disabled (-model-health-interval 0)")
		return
	}
	if retry > 0 {
		log.Printf("health: checking served models every %s, failed or auto-hidden every %s", interval, retry)
	} else {
		log.Printf("health: checking served models every %s (retries disabled)", interval)
	}
	p.sweepDueHealth(interval, retry)
	t := time.NewTicker(healthTick)
	defer t.Stop()
	for range t.C {
		p.sweepDueHealth(interval, retry)
	}
}

// sweepDueHealth starts a sweep of the models that are due, if none is running.
func (p *healthChecker) sweepDueHealth(interval, retry time.Duration) {
	ids := p.g.dueHealthIDs(interval, retry, time.Now())
	if len(ids) == 0 || !p.startScheduledHealth(ids) {
		return
	}
}
