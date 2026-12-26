package main

// Persistent dashboard state.
//
// Everything the management UI can change lives in one JSON file under the
// container's data volume (/app/data/state.json), written atomically so a crash
// during a write leaves the previous state intact. The store is the only source
// of truth for API tokens, remembered devices, provider order/visibility, AA
// aliases, traffic counters and the audit log.
//
// Tokens are stored as SHA-256 hashes: the plaintext is shown once at creation
// and never again. The bootstrap token from the -token-file mount is mirrored
// into the store as a protected record so every request has an owner to count
// against.

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type apiToken struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	Prefix    string     `json:"prefix"`
	Hash      string     `json:"hash"`
	CreatedAt time.Time  `json:"created_at"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	Revoked   bool       `json:"revoked,omitempty"`
	LastUsed  time.Time  `json:"last_used,omitempty"`
	Requests  int64      `json:"requests"`
	LastIP    string     `json:"last_ip,omitempty"`
	Bootstrap bool       `json:"bootstrap,omitempty"`
}

func (t *apiToken) valid(now time.Time) bool {
	if t == nil || t.Revoked {
		return false
	}
	if t.ExpiresAt != nil && !now.Before(*t.ExpiresAt) {
		return false
	}
	return true
}

type device struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Fingerprint string    `json:"fingerprint"`
	SecretHash  string    `json:"secret_hash"`
	CreatedAt   time.Time `json:"created_at"`
	LastSeen    time.Time `json:"last_seen"`
	LastIP      string    `json:"last_ip,omitempty"`
	UA          string    `json:"ua,omitempty"`
}

type providerPref struct {
	Hidden bool `json:"hidden"`
	Order  int  `json:"order"`
	// NoHealth excludes this provider's models from scheduled functional checks.
	// The operator can always health one by hand from the Models screen.
	NoHealth bool `json:"no_probe,omitempty"`
	// DashboardPort overrides the port the provider's web dashboard is served
	// on (embedded via /dash/provider-dash/). Zero means the provider's API port.
	DashboardPort int `json:"dashboard_port,omitempty"`
	// Label is the operator's display name for the provider (empty = the
	// upstream's own name). Keys stay the provider address everywhere.
	Label string `json:"label,omitempty"`
}

// Hide reasons. A manual hide is the operator's decision and stays; an auto
// hide may be undone by the health flow once the model recovers.
const (
	hideManual = "manual"
	hideAuto   = "auto"
)

// modelPref hides one catalog entry. Unlike a provider pref it is keyed by
// model id, so it follows the model across discovery and restarts.
type modelPref struct {
	Hidden bool   `json:"hidden"`
	Reason string `json:"reason,omitempty"`
}

// UnmarshalJSON keeps state written before Reason existed readable: a legacy
// "auto": true loads as an auto hide, an unmarked legacy hide as manual.
func (p *modelPref) UnmarshalJSON(b []byte) error {
	var raw struct {
		Hidden bool   `json:"hidden"`
		Reason string `json:"reason"`
		Auto   bool   `json:"auto"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	*p = modelPref{Hidden: raw.Hidden, Reason: raw.Reason}
	if p.Reason != "" {
		return nil
	}
	switch {
	case raw.Auto:
		p.Reason = hideAuto
	case p.Hidden:
		p.Reason = hideManual
	}
	return nil
}

// autoRoute lets one capability category route itself: when enabled the proxy
// answers the virtual model id "auto:<category>" with the best served model
// whose computed score clears MinScore.
type autoRoute struct {
	Enabled  bool    `json:"enabled"`
	MinScore float64 `json:"min_score"`
}

// routingPolicy is the operator-tunable failover policy (Routing page). A nil
// policy in state means "use the flag defaults"; once saved, the dashboard
// values win. MaxAttempts 0 means try every candidate; FirstTokenTimeoutMS
// bounds headers + first meaningful chunk per attempt (0 = no bound).
type routingPolicy struct {
	Enabled             bool  `json:"enabled"`
	MaxAttempts         int   `json:"max_attempts"`
	FirstTokenTimeoutMS int64 `json:"first_token_timeout_ms"`
}

// healthRecord is the outcome of the last functional check for one model: a
// minimal "hi" chat completion sent straight to the provider that serves it.
type healthRecord struct {
	At     time.Time `json:"at"`
	OK     bool      `json:"ok"`
	MS     int64     `json:"ms"`
	Status int       `json:"status,omitempty"`
	Error  string    `json:"error,omitempty"`
	// Streak is the number of consecutive OK checks; a failure resets it.
	Streak int `json:"streak,omitempty"`
	// Checks counts every observation recorded for this model — scheduled
	// checks, manual health and real served requests alike, passed or failed.
	Checks int `json:"checks,omitempty"`
	// Addr is the provider that produced this record (empty on legacy
	// records written before per-provider tagging). Health synthesis only
	// applies the record to that provider's candidates.
	Addr string `json:"addr,omitempty"`
	// Skipped marks a check that was not attempted because every serving
	// provider opted out of scheduled checks. It is neither a success nor a
	// failure: never persisted, fed to health, hidden or shown in the feed.
	Skipped bool `json:"skipped,omitempty"`
	// Recent is the last 30 outcomes (oldest first). Persisted so the
	// dashboard can show bars across restarts.
	Recent []bool `json:"recent,omitempty"`
	// Days keeps per-UTC-day success/failure counts for the last 7 days.
	Days []healthDay `json:"days,omitempty"`
}

type healthDay struct {
	Day  string `json:"day"` // YYYY-MM-DD (UTC)
	OK   int    `json:"ok,omitempty"`
	Fail int    `json:"fail,omitempty"`
}

type auditEvent struct {
	TS      time.Time `json:"ts"`
	Kind    string    `json:"kind"`
	Message string    `json:"message"`
}

type stateFile struct {
	Version       int                      `json:"version"`
	Tokens        []*apiToken              `json:"tokens"`
	Devices       []*device                `json:"devices"`
	Providers     map[string]*providerPref `json:"providers"`
	Models        map[string]*modelPref    `json:"models"`
	Health        map[string]*healthRecord  `json:"probes"`
	AutoRoutes    map[string]*autoRoute    `json:"auto_routes"`
	Routing       *routingPolicy           `json:"routing,omitempty"`
	Aliases       map[string]string        `json:"aliases"`
	Events        []auditEvent             `json:"events"`
	RequestsTotal int64                    `json:"requests_total"`
	RequestsDay   map[string]int64         `json:"requests_day"`
}

const stateVersion = 1

type store struct {
	path  string
	mu    sync.RWMutex
	st    stateFile
	dirty bool
	// gen counts mutations; flush only clears dirty when no mutation landed
	// during its write window, so a revocation committed mid-write is never
	// silently dropped from disk (and resurrected by a restart).
	gen uint64
}

// markDirtyLocked records a mutation. Callers must hold s.mu.
func (s *store) markDirtyLocked() {
	s.dirty = true
	s.gen++
}

func openStore(path string) *store {
	s := &store{path: path}
	s.st = stateFile{
		Version:     stateVersion,
		Providers:   map[string]*providerPref{},
		Models:      map[string]*modelPref{},
		Health:      map[string]*healthRecord{},
		AutoRoutes:  map[string]*autoRoute{},
		Aliases:     map[string]string{},
		RequestsDay: map[string]int64{},
	}
	if path == "" {
		return s
	}
	b, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("dash: state read: %v", err)
		}
		return s
	}
	var st stateFile
	if err := json.Unmarshal(b, &st); err != nil {
		log.Printf("dash: state decode: %v (starting empty)", err)
		return s
	}
	if st.Providers == nil {
		st.Providers = map[string]*providerPref{}
	}
	if st.Aliases == nil {
		st.Aliases = map[string]string{}
	}
	if st.Models == nil {
		st.Models = map[string]*modelPref{}
	}
	if st.Health == nil {
		st.Health = map[string]*healthRecord{}
	}
	if st.AutoRoutes == nil {
		st.AutoRoutes = map[string]*autoRoute{}
	}
	if st.RequestsDay == nil {
		st.RequestsDay = map[string]int64{}
	}
	st.Version = stateVersion
	s.st = st
	return s
}

// flush writes the state when it changed. Callers hold no lock.
func (s *store) flush() {
	s.mu.Lock()
	if !s.dirty || s.path == "" {
		s.mu.Unlock()
		return
	}
	b, err := json.MarshalIndent(s.st, "", "  ")
	if err != nil {
		s.mu.Unlock()
		log.Printf("dash: state encode: %v", err)
		return
	}
	genAtWrite := s.gen
	path := s.path
	s.mu.Unlock()

	write := func() error {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		tmp := path + ".tmp"
		if err := os.WriteFile(tmp, b, 0o600); err != nil {
			return err
		}
		return os.Rename(tmp, path)
	}
	if err := write(); err != nil {
		// Keep the batch dirty so the next tick retries instead of losing it.
		log.Printf("dash: state write: %v (will retry)", err)
		return
	}
	s.mu.Lock()
	if s.gen == genAtWrite {
		s.dirty = false
	}
	s.mu.Unlock()
}

func (s *store) startFlusher(every time.Duration) {
	if every <= 0 {
		every = 15 * time.Second
	}
	go func() {
		t := time.NewTicker(every)
		defer t.Stop()
		for range t.C {
			s.flush()
		}
	}()
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func tokenHash(plain string) string {
	sum := sha256.Sum256([]byte(plain))
	return hex.EncodeToString(sum[:])
}

// ---------------------------------------------------------------- tokens

// ensureBootstrap mirrors the file-backed client token into the store so it has
// a name, counters and a revocation flag like any other token. It is recreated
// whenever it disappears, because the .token mount is the source of truth for
// this credential.
func (s *store) ensureBootstrap(plain string) *apiToken {
	h := tokenHash(plain)
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range s.st.Tokens {
		if t.Hash == h {
			t.Bootstrap = true
			t.Revoked = false
			// A rotated token file must retire the previous bootstrap record:
			// revoked records refuse dashboard edits, so leaving an old one
			// alive would keep a leaked credential valid forever.
			for _, old := range s.st.Tokens {
				if old != t && old.Bootstrap {
					old.Bootstrap = false
					old.Revoked = true
					s.markDirtyLocked()
				}
			}
			return t
		}
	}
	prefix := plain
	if len(prefix) > 8 {
		prefix = prefix[:8]
	}
	t := &apiToken{
		ID: randomHex(8), Name: "bootstrap", Prefix: prefix, Hash: h,
		CreatedAt: time.Now().UTC(), Bootstrap: true,
	}
	for _, old := range s.st.Tokens {
		if old.Bootstrap {
			old.Bootstrap = false
			old.Revoked = true
		}
	}
	s.st.Tokens = append(s.st.Tokens, t)
	s.markDirtyLocked()
	return t
}

// demoteBootstrap turns file-backed bootstrap records into ordinary named
// tokens. Used when a deployment stops using a token file: existing clients
// keep their credential, and the dashboard gains full control over it.
func (s *store) demoteBootstrap(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := 0
	for _, t := range s.st.Tokens {
		if !t.Bootstrap {
			continue
		}
		t.Bootstrap = false
		if name != "" {
			t.Name = name
		}
		changed++
	}
	if changed > 0 {
		s.markDirtyLocked()
	}
}

func (s *store) lookupToken(plain string) *apiToken {
	h := tokenHash(plain)
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, t := range s.st.Tokens {
		if subtle.ConstantTimeCompare([]byte(t.Hash), []byte(h)) == 1 {
			cp := *t
			return &cp
		}
	}
	return nil
}

func (s *store) noteTokenUse(id, ip string) {
	now := time.Now().UTC()
	s.mu.Lock()
	for _, t := range s.st.Tokens {
		if t.ID == id {
			t.LastUsed = now
			t.Requests++
			if ip != "" {
				t.LastIP = ip
			}
			break
		}
	}
	s.st.RequestsTotal++
	day := now.Format("2006-01-02")
	s.st.RequestsDay[day]++
	if len(s.st.RequestsDay) > 30 {
		for k := range s.st.RequestsDay {
			if k < now.AddDate(0, 0, -14).Format("2006-01-02") {
				delete(s.st.RequestsDay, k)
			}
		}
	}
	s.markDirtyLocked()
	s.mu.Unlock()
}

func (s *store) tokens() []apiToken {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]apiToken, 0, len(s.st.Tokens))
	for _, t := range s.st.Tokens {
		out = append(out, *t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out
}

func (s *store) createToken(name string, expires *time.Time) (string, apiToken) {
	plain := "llmp_" + randomHex(20)
	t := apiToken{
		ID: randomHex(8), Name: name, Prefix: plain[:9], Hash: tokenHash(plain),
		CreatedAt: time.Now().UTC(), ExpiresAt: expires,
	}
	s.mu.Lock()
	s.st.Tokens = append(s.st.Tokens, &t)
	s.markDirtyLocked()
	s.mu.Unlock()
	return plain, t
}

func (s *store) updateToken(id string, fn func(*apiToken) bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range s.st.Tokens {
		if t.ID != id {
			continue
		}
		if t.Bootstrap {
			return false
		}
		if !fn(t) {
			return false
		}
		s.markDirtyLocked()
		return true
	}
	return false
}

func (s *store) deleteToken(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, t := range s.st.Tokens {
		if t.ID != id {
			continue
		}
		if t.Bootstrap {
			return false
		}
		s.st.Tokens = append(s.st.Tokens[:i], s.st.Tokens[i+1:]...)
		s.markDirtyLocked()
		return true
	}
	return false
}

// ---------------------------------------------------------------- devices

func (s *store) createDevice(name, fingerprint, ua, ip string) (string, device) {
	secret := randomHex(24)
	d := device{
		ID: randomHex(8), Name: name, Fingerprint: fingerprint,
		SecretHash: tokenHash(secret), CreatedAt: time.Now().UTC(),
		LastSeen: time.Now().UTC(), LastIP: ip, UA: ua,
	}
	s.mu.Lock()
	s.st.Devices = append(s.st.Devices, &d)
	s.markDirtyLocked()
	s.mu.Unlock()
	return secret, d
}

func (s *store) device(id, secret string) *device {
	h := tokenHash(secret)
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, d := range s.st.Devices {
		if d.ID == id && subtle.ConstantTimeCompare([]byte(d.SecretHash), []byte(h)) == 1 {
			cp := *d
			return &cp
		}
	}
	return nil
}

func (s *store) rotateDeviceSecret(id, secret string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, d := range s.st.Devices {
		if d.ID == id {
			d.SecretHash = tokenHash(secret)
			d.LastSeen = time.Now().UTC()
			s.markDirtyLocked()
			return
		}
	}
}

func (s *store) touchDevice(id, ip string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, d := range s.st.Devices {
		if d.ID == id {
			d.LastSeen = time.Now().UTC()
			if ip != "" {
				d.LastIP = ip
			}
			s.markDirtyLocked()
			return
		}
	}
}

func (s *store) devices() []device {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]device, 0, len(s.st.Devices))
	for _, d := range s.st.Devices {
		out = append(out, *d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].LastSeen.After(out[j].LastSeen) })
	return out
}

func (s *store) deleteDevice(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, d := range s.st.Devices {
		if d.ID == id {
			s.st.Devices = append(s.st.Devices[:i], s.st.Devices[i+1:]...)
			s.markDirtyLocked()
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------- providers

func (s *store) providerPrefs() map[string]providerPref {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[string]providerPref, len(s.st.Providers))
	for k, v := range s.st.Providers {
		out[k] = *v
	}
	return out
}

func (s *store) setProviderPrefs(order []string, hidden []string) {
	s.setProviderPrefsAll(order, hidden, nil)
}

// setProviderPrefsAll applies order, visibility and the scheduled-health switch in
// one write. noHealth lists the providers whose models scheduled checks skip.
func (s *store) setProviderPrefsAll(order, hidden, noHealth []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.st.Providers == nil {
		s.st.Providers = map[string]*providerPref{}
	}
	ensure := func(k string) *providerPref {
		p := s.st.Providers[k]
		if p == nil {
			p = &providerPref{}
			s.st.Providers[k] = p
		}
		return p
	}
	for i, k := range order {
		ensure(k).Order = i
	}
	for k := range s.st.Providers {
		s.st.Providers[k].Hidden = false
		s.st.Providers[k].NoHealth = false
	}
	for _, k := range hidden {
		ensure(k).Hidden = true
	}
	for _, k := range noHealth {
		ensure(k).NoHealth = true
	}
	s.markDirtyLocked()
}

// setDashboardPort sets (or clears, with 0) one provider's dashboard port
// override without touching its other preferences.
func (s *store) setDashboardPort(addr string, port int) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.st.Providers == nil {
		s.st.Providers = map[string]*providerPref{}
	}
	p := s.st.Providers[addr]
	if p == nil {
		p = &providerPref{}
		s.st.Providers[addr] = p
	}
	p.DashboardPort = port
	s.markDirtyLocked()
}

// setProviderLabels sets (or clears, with "") display labels per provider
// address without touching other preferences.
func (s *store) setProviderLabels(labels map[string]string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.st.Providers == nil {
		s.st.Providers = map[string]*providerPref{}
	}
	for addr, label := range labels {
		p := s.st.Providers[addr]
		if p == nil {
			p = &providerPref{}
			s.st.Providers[addr] = p
		}
		p.Label = label
	}
	s.markDirtyLocked()
}

// healthDisabled reports whether scheduled checks skip this provider address.
func (s *store) healthDisabled(addr string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	p := s.st.Providers[addr]
	return p != nil && p.NoHealth
}

// ---------------------------------------------------------------- models

// modelPrefs returns the set of hidden model ids.
func (s *store) modelPrefs() map[string]bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[string]bool, len(s.st.Models))
	for id, p := range s.st.Models {
		if p != nil && p.Hidden {
			out[id] = true
		}
	}
	return out
}

// setModelHidden hides or shows models. Showing deletes the record so an
// untouched model never accumulates preferences.
func (s *store) setModelHidden(ids []string, hidden bool) {
	s.setModelHiddenAuto(ids, hidden, false)
}

// setModelHiddenAuto hides or shows models. auto marks the hide as reversible by
// the health flow; showing always clears the record.
func (s *store) setModelHiddenAuto(ids []string, hidden, auto bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.st.Models == nil {
		s.st.Models = map[string]*modelPref{}
	}
	for _, id := range ids {
		if id == "" {
			continue
		}
		if hidden {
			reason := hideManual
			if auto {
				reason = hideAuto
			}
			s.st.Models[id] = &modelPref{Hidden: true, Reason: reason}
			continue
		}
		delete(s.st.Models, id)
	}
	s.markDirtyLocked()
}

// hideReason reports why an id is hidden: hideAuto, hideManual or "" when the
// model is shown. Records without a reason predate the field and are manual.
func (s *store) hideReason(id string) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	p := s.st.Models[id]
	if p == nil || !p.Hidden {
		return ""
	}
	if p.Reason == hideAuto {
		return hideAuto
	}
	return hideManual
}

// autoHidden reports whether this id is hidden only because a health failed.
func (s *store) autoHidden(id string) bool {
	return s.hideReason(id) == hideAuto
}

func healthStoreKey(model, addr string) string {
	if addr == "" {
		return model
	}
	return model + "\x00" + addr
}

// setHealth records the result of a functional check. The first OK starts a
// streak of one, each later OK extends it, and any failure resets it.
func (s *store) setHealth(id string, r healthRecord) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.st.Health == nil {
		s.st.Health = map[string]*healthRecord{}
	}
	key := healthStoreKey(id, r.Addr)
	prev := s.st.Health[key]
	// Migrate legacy model-only record when provider is now known.
	if prev == nil && r.Addr != "" {
		if leg := s.st.Health[id]; leg != nil && (leg.Addr == "" || leg.Addr == r.Addr) {
			prev = leg
			delete(s.st.Health, id)
		}
	}
	if prev != nil {
		r.Checks = prev.Checks + 1
		r.Recent = append([]bool{}, prev.Recent...)
		r.Days = append([]healthDay{}, prev.Days...)
	} else {
		r.Checks = 1
	}
	if r.At.IsZero() {
		r.At = time.Now().UTC()
	}
	switch {
	case !r.OK:
		r.Streak = 0
	case prev != nil && prev.OK:
		r.Streak = prev.Streak + 1
	default:
		r.Streak = 1
	}
	r.Recent = append(r.Recent, r.OK)
	if len(r.Recent) > 30 {
		r.Recent = append([]bool{}, r.Recent[len(r.Recent)-30:]...)
	}
	day := r.At.UTC().Format("2006-01-02")
	idx := -1
	for i := range r.Days {
		if r.Days[i].Day == day {
			idx = i
			break
		}
	}
	if idx < 0 {
		r.Days = append(r.Days, healthDay{Day: day})
		idx = len(r.Days) - 1
	}
	if r.OK {
		r.Days[idx].OK++
	} else {
		r.Days[idx].Fail++
	}
	cutoff := r.At.UTC().AddDate(0, 0, -7).Format("2006-01-02")
	keep := r.Days[:0]
	for _, d := range r.Days {
		if d.Day >= cutoff {
			keep = append(keep, d)
		}
	}
	r.Days = keep
	rec := r
	s.st.Health[key] = &rec
	s.markDirtyLocked()
}

func splitHealthKey(k string) (model, addr string) {
	if i := strings.IndexByte(k, 0); i >= 0 {
		return k[:i], k[i+1:]
	}
	return k, ""
}

// health returns a copy of every stored health result. It includes both
// provider-specific keys ("model\x00addr") and a model-keyed latest view for
// compatibility.
func (s *store) health() map[string]healthRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[string]healthRecord, len(s.st.Health)*2)
	for k, r := range s.st.Health {
		if r == nil {
			continue
		}
		out[k] = *r
		model, _ := splitHealthKey(k)
		prev, ok := out[model]
		if !ok || !r.At.Before(prev.At) {
			out[model] = *r
		}
	}
	return out
}

// healthFor returns the stored health record for a specific provider+model.
func (s *store) healthFor(model, addr string) (healthRecord, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if addr != "" {
		if r := s.st.Health[healthStoreKey(model, addr)]; r != nil {
			return *r, true
		}
	}
	// Legacy model-only record.
	if r := s.st.Health[model]; r != nil {
		if addr == "" || r.Addr == "" || r.Addr == addr {
			return *r, true
		}
	}
	return healthRecord{}, false
}

// pruneHealth drops results for models the catalog no longer carries.
func (s *store) pruneHealth(keep map[string]bool) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	dropped := 0
	for k := range s.st.Health {
		model, _ := splitHealthKey(k)
		if !keep[model] {
			delete(s.st.Health, k)
			dropped++
		}
	}
	if dropped > 0 {
		s.markDirtyLocked()
	}
	return dropped
}

func (s *store) hiddenModelCount() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.st.Models)
}

// ---------------------------------------------------------------- auto routes

func (s *store) autoRoutes() map[string]autoRoute {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[string]autoRoute, len(s.st.AutoRoutes))
	for k, v := range s.st.AutoRoutes {
		if v != nil {
			out[k] = *v
		}
	}
	return out
}

func (s *store) removeAutoRoute(category string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.st.AutoRoutes[category]; ok {
		delete(s.st.AutoRoutes, category)
		s.markDirtyLocked()
	}
}

func (s *store) autoRoute(category string) autoRoute {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if v := s.st.AutoRoutes[category]; v != nil {
		return *v
	}
	return autoRoute{}
}

// routingPolicy returns the saved heuristic-routing policy, or nil when the
// operator has never saved one (flag defaults apply).
func (s *store) routingPolicy() *routingPolicy {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.st.Routing == nil {
		return nil
	}
	p := *s.st.Routing
	return &p
}

func (s *store) setRoutingPolicy(p routingPolicy) {
	if s == nil {
		return
	}
	s.mu.Lock()
	cp := p
	s.st.Routing = &cp
	s.markDirtyLocked()
	s.mu.Unlock()
}

func (s *store) setAutoRoute(category string, enabled bool, minScore float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.st.AutoRoutes == nil {
		s.st.AutoRoutes = map[string]*autoRoute{}
	}
	if !enabled && minScore == 0 {
		delete(s.st.AutoRoutes, category)
		s.markDirtyLocked()
		return
	}
	s.st.AutoRoutes[category] = &autoRoute{Enabled: enabled, MinScore: minScore}
	s.markDirtyLocked()
}

// ---------------------------------------------------------------- aliases

func (s *store) aliases() map[string]string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[string]string, len(s.st.Aliases))
	for k, v := range s.st.Aliases {
		out[k] = v
	}
	return out
}

func (s *store) setAlias(model, slug string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.st.Aliases == nil {
		s.st.Aliases = map[string]string{}
	}
	s.st.Aliases[model] = slug
	s.markDirtyLocked()
}

func (s *store) deleteAlias(model string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.st.Aliases, model)
	s.markDirtyLocked()
}

// ---------------------------------------------------------------- events

func (s *store) addEvent(kind, message string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.st.Events = append(s.st.Events, auditEvent{TS: time.Now().UTC(), Kind: kind, Message: message})
	if len(s.st.Events) > 500 {
		s.st.Events = s.st.Events[len(s.st.Events)-500:]
	}
	s.markDirtyLocked()
}

func (s *store) events(limit int) []auditEvent {
	s.mu.RLock()
	defer s.mu.RUnlock()
	n := len(s.st.Events)
	if limit <= 0 || limit > n {
		limit = n
	}
	out := make([]auditEvent, 0, limit)
	for i := n - 1; i >= n-limit; i-- {
		out = append(out, s.st.Events[i])
	}
	return out
}

func (s *store) counters() (total int64, today int64) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.st.RequestsTotal, s.st.RequestsDay[time.Now().UTC().Format("2006-01-02")]
}
