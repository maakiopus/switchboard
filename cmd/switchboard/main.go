// OpenAI-compatible text gateway.
// Single binary, stdlib only, no cgo. Target: Alpine, 1 GB RAM.
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// ---------------------------------------------------------------- config

type multiFlag []string

func (m *multiFlag) String() string { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error {
	*m = append(*m, v)
	return nil
}

type config struct {
	listen              string
	upstreams           multiFlag
	secret              string
	allowAnonymous      bool
	tokenFile           string
	rotateToken         bool
	discover            bool
	discoverInt         time.Duration
	healthTimeout        time.Duration
	upstreamTimeout     time.Duration
	trustedProxies      multiFlag
	modelHealthTimeout   time.Duration
	modelHealthInterval  time.Duration
	modelHealthRetry     time.Duration
	failover            bool
	failoverAttempts    int
	firstTokenTimeout   time.Duration
	zenURL              string
	zenTTL              time.Duration
	zenUpstreams        multiFlag
	peekLimit           int64
	unknownModel        string
	aaKey               string
	aaCache             string
	aaTTL               time.Duration
	aaBudget            int
	aaAliases           multiFlag
	mintTTL             time.Duration
	dashPassword        string
	stateFile           string
	discordToken        string
	discordLogChannel   string
	discordTwoFAChannel string
	discordAllowedUsers string
	logDir              string
	logFile             string
	logMaxSize          int64
	logMaxBackup        int64
}

func parseFlags() config {
	var c config
	flag.StringVar(&c.listen, "listen", "0.0.0.0:8080", "listen address")
	flag.Var(&c.upstreams, "upstream", "explicit upstream, repeatable; url or url|apikey")
	flag.StringVar(&c.secret, "secret", "", "token endpoint secret (prefer env PROXY_SECRET)")
	flag.BoolVar(&c.allowAnonymous, "allow-anonymous", false, "run without auth (dangerous: the proxy is open to anyone who can reach it)")
	flag.StringVar(&c.tokenFile, "token-file", "", "token file path; empty = only tokens issued by the dashboard")
	flag.BoolVar(&c.rotateToken, "rotate-token", false, "regenerate token on start")
	flag.BoolVar(&c.discover, "discover", true, "discover local upstreams")
	flag.DurationVar(&c.discoverInt, "discover-interval", 5*time.Minute, "discovery interval, 0 = startup only")
	flag.DurationVar(&c.healthTimeout, "health-timeout", 5*time.Second, "per-upstream port-scan timeout")
	flag.DurationVar(&c.upstreamTimeout, "upstream-timeout", 12*time.Second, "catalog timeout for explicitly configured upstreams (-upstream/PROXY_UPSTREAMS); they may mint auth tokens before answering")
	flag.Var(&c.trustedProxies, "trusted-proxy", "IP or CIDR of a reverse proxy whose X-Real-IP/X-Forwarded-For headers are trusted, repeatable (loopback is always trusted)")
	flag.DurationVar(&c.modelHealthTimeout, "model-health-timeout", 45*time.Second, "per-model functional check timeout")
	flag.DurationVar(&c.modelHealthInterval, "model-health-interval", 6*time.Hour, "scheduled functional checks, 0 = manual only")
	flag.DurationVar(&c.modelHealthRetry, "model-health-retry-interval", 15*time.Minute, "retry interval for failed or auto-hidden models, 0 = no retries")
	flag.BoolVar(&c.failover, "failover", true, "heuristic failover across candidates before committing a response (dashboard Routing policy overrides once saved)")
	flag.IntVar(&c.failoverAttempts, "failover-max-attempts", 0, "max candidates tried per request, 0 = every option")
	flag.DurationVar(&c.firstTokenTimeout, "failover-first-token-timeout", 60*time.Second, "per-attempt budget for headers + first meaningful token before failing over, 0 = no limit")
	flag.StringVar(&c.zenURL, "zen-models-url", "https://raw.githubusercontent.com/12errh/zen-proxy/refs/heads/main/models.json", "zen free model list")
	flag.DurationVar(&c.zenTTL, "zen-ttl", 10*time.Minute, "zen free list refresh interval")
	flag.Var(&c.zenUpstreams, "zen-upstream", "upstream to treat as zen, repeatable; host:port or url")
	flag.Int64Var(&c.peekLimit, "peek-limit", 2<<20, "max body size for model peek, 0 disables")
	flag.StringVar(&c.unknownModel, "unknown-model", "404", "404 or default")
	flag.StringVar(&c.aaKey, "aa-key", "", "Artificial Analysis API key, enables /v1/rankings (prefer env AA_API_KEY)")
	flag.StringVar(&c.aaCache, "aa-cache", "/app/data/aa-cache.json", "Artificial Analysis dataset cache file")
	flag.DurationVar(&c.aaTTL, "aa-ttl", 24*time.Hour, "Artificial Analysis dataset TTL")
	flag.IntVar(&c.aaBudget, "aa-budget", 24, "max Artificial Analysis requests per 24h, 0 = unlimited")
	flag.Var(&c.aaAliases, "aa-alias", "explicit model-id=aa-slug mapping, repeatable")
	flag.DurationVar(&c.mintTTL, "token-ttl", 720*time.Hour, "expiry for tokens minted by POST /token, 0 = never")
	flag.StringVar(&c.dashPassword, "dash-password", "", "dashboard master password (prefer env DASH_PASSWORD)")
	flag.StringVar(&c.stateFile, "state-file", "/app/data/state.json", "persistent dashboard state file")
	flag.StringVar(&c.discordToken, "discord-token", "", "Discord bot token (prefer env DISCORD_BOT_TOKEN)")
	flag.StringVar(&c.discordLogChannel, "discord-log-channel", "", "Discord channel id for audit logging (prefer env DISCORD_LOG_CHANNEL)")
	flag.StringVar(&c.discordTwoFAChannel, "discord-2fa-channel", "", "Discord channel id for login prompts (prefer env DISCORD_2FA_CHANNEL)")
	flag.StringVar(&c.discordAllowedUsers, "discord-allow-users", "", "comma-separated Discord user ids allowed to approve logins")
	flag.StringVar(&c.logDir, "log-dir", "/var/log/switchboard", "log directory, empty = stderr only")
	flag.StringVar(&c.logFile, "log-file", "switchboard.log", "log file name")
	flag.Int64Var(&c.logMaxSize, "log-max-size", 100, "max log size in MB before rotation")
	flag.Int64Var(&c.logMaxBackup, "log-max-backups", 3, "rotated files to keep")
	flag.Parse()

	if s := os.Getenv("PROXY_SECRET"); s != "" {
		c.secret = s
	}
	// PROXY_UPSTREAMS carries the same "url or url|key" specs as -upstream, one
	// per whitespace-separated word. It exists so an upstream key never has to
	// appear in command_args: OpenRC evaluates that string, and the "|" in a
	// "url|key" spec is a shell pipe there. An env file needs no escaping.
	for _, spec := range strings.Fields(os.Getenv("PROXY_UPSTREAMS")) {
		c.upstreams = append(c.upstreams, spec)
	}
	for _, spec := range strings.Fields(os.Getenv("PROXY_TRUSTED_PROXIES")) {
		c.trustedProxies = append(c.trustedProxies, spec)
	}
	if k := strings.TrimSpace(os.Getenv("AA_API_KEY")); k != "" {
		c.aaKey = k
	}
	// Same shell-evaluation hazard as PROXY_UPSTREAMS: aliases live in env.
	for _, spec := range strings.Fields(os.Getenv("PROXY_AA_ALIASES")) {
		c.aaAliases = append(c.aaAliases, spec)
	}
	for _, kv := range []struct {
		env string
		dst *string
	}{
		{"DASH_PASSWORD", &c.dashPassword},
		{"DISCORD_BOT_TOKEN", &c.discordToken},
		{"DISCORD_LOG_CHANNEL", &c.discordLogChannel},
		{"DISCORD_2FA_CHANNEL", &c.discordTwoFAChannel},
		{"DISCORD_ALLOWED_USERS", &c.discordAllowedUsers},
	} {
		if v := strings.TrimSpace(os.Getenv(kv.env)); v != "" {
			*kv.dst = v
		}
	}
	if c.discordTwoFAChannel == "" {
		c.discordTwoFAChannel = c.discordLogChannel
	}
	return c
}

// ---------------------------------------------------------------- models

type modelEntry struct {
	ID          string `json:"id"`
	Slug        string `json:"slug"`
	DisplayName string `json:"display_name"`
	Description string `json:"description"`
}

// catalogResponse keeps upstream entries as raw JSON: everything except the id
// is opaque to the router, but clients need the capability fields (context
// length, limits, modalities, reasoning) that upstreams publish there.
type catalogResponse struct {
	Data   []json.RawMessage `json:"data"`
	Models []json.RawMessage `json:"models"`
}

type upstream struct {
	name string
	// origin says why this upstream is in the catalog: "configured" (declared
	// with -upstream/PROXY_UPSTREAMS), "discovered" (found by the port scan) or
	// "zen" (free-model list gate).
	origin  string
	addr    string
	timeout time.Duration // catalog fetch budget for configured upstreams
	url     *url.URL
	port    int
	apiKey  string
	zen     bool
	total   int
	models  []string
	// entries holds each model's upstream catalog entry verbatim so capability
	// fields (context length, output limits, modalities, reasoning) survive the
	// merge and reach clients instead of collapsing to id/object/owned_by.
	entries map[string]json.RawMessage
	proxy   *httputil.ReverseProxy
}

type snapshot struct {
	// all keeps every healthd upstream, including providers hidden by the
	// dashboard, so the management UI can show and re-enable them.
	all       []*upstream
	upstreams []*upstream
	models    map[string]*upstream
	// byID lists every served provider per model id in merge order, so a
	// same-id request can fail over to a duplicate provider.
	byID    map[string][]*upstream
	entries map[string]json.RawMessage
	list    []string
}

// ---------------------------------------------------------------- proxy

type gateway struct {
	cfg      config
	token    string
	secret   string
	zenCache string

	mu   sync.Mutex
	snap atomic.Pointer[snapshot]
	// lastCompleteSnap is the last catalog cycle deemed complete (see
	// pruneComplete); pruneMisses counts consecutive complete-looking
	// cycles against an incomplete baseline before pruning resumes.
	lastCompleteSnap atomic.Pointer[snapshot]
	pruneMisses      atomic.Int64

	zenModels  map[string]bool
	zenFetched time.Time
	zenSet     map[string]bool

	client *http.Client
	fetch  *http.Client
	tr     *http.Transport

	aa      *aaRanker
	checker *healthChecker

	store  *store
	dash   *dashAuth
	bot    *discordBot
	feed   *healthFeed
	router *routeHealthMap
}

func main() {
	log.SetFlags(log.LstdFlags | log.Lmsgprefix)
	log.SetPrefix("switchboard: ")

	cfg := parseFlags()

	if closer := setupLogging(cfg); closer != nil {
		defer closer.Close()
	}

	var token string
	if cfg.tokenFile != "" {
		t, err := loadOrCreateToken(cfg.tokenFile, cfg.rotateToken)
		if err != nil {
			log.Printf("token file %s unavailable: %v (using dashboard-issued tokens only)", cfg.tokenFile, err)
		} else {
			token = t
		}
	} else {
		log.Printf("token file disabled: client tokens come from the dashboard")
	}

	if err := setTrustedProxies(cfg.trustedProxies); err != nil {
		log.Fatalf("bad -trusted-proxy: %v", err)
	}

	g := &gateway{
		cfg:      cfg,
		token:    token,
		secret:   cfg.secret,
		zenCache: ".zen-models.json",
		zenSet:   map[string]bool{},
		feed:     newHealthFeed(),
		router:   newRouteHealthMap(),
		tr: &http.Transport{
			Proxy:                 nil,
			MaxIdleConnsPerHost:   100,
			IdleConnTimeout:       90 * time.Second,
			DisableCompression:    true,
			ForceAttemptHTTP2:     true,
			ExpectContinueTimeout: time.Second,
			// An upstream that accepts the connection but never sends headers
			// would otherwise pin the handler forever (WriteTimeout is 0 for SSE).
			ResponseHeaderTimeout: 5 * time.Minute,
			DialContext: (&net.Dialer{
				Timeout:   10 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
		},
		client: &http.Client{Timeout: cfg.healthTimeout},
		fetch:  &http.Client{Timeout: 15 * time.Second},
	}
	g.snap.Store(&snapshot{models: map[string]*upstream{}})

	for _, spec := range cfg.zenUpstreams {
		if k := zenKey(spec); k != "" {
			g.zenSet[k] = true
			log.Printf("zen upstream: %s (free models only)", k)
		}
	}

	if cfg.secret == "" && !cfg.allowAnonymous {
		log.Fatalf("no PROXY_SECRET/-secret configured: refusing to serve an open proxy. Set PROXY_SECRET, or pass -allow-anonymous to accept it.")
	}
	switch {
	case cfg.secret == "":
		log.Printf("auth: disabled (no secret, -allow-anonymous)")
	case token != "":
		log.Printf("auth: enabled, file token loaded from %s", cfg.tokenFile)
	default:
		log.Printf("auth: enabled (PROXY_SECRET set), no file token: dashboard-issued tokens only")
	}

	g.refresh()
	if cfg.discover && cfg.discoverInt > 0 {
		go g.refreshLoop()
	}

	g.aa = newAARanker(cfg, &http.Client{Timeout: 20 * time.Second})
	g.checker = newHealthChecker(g)

	// Persistent dashboard state, then auth and the Discord bot that backs 2FA.
	g.store = openStore(cfg.stateFile)
	if cfg.stateFile != "" {
		if token != "" {
			g.store.ensureBootstrap(token)
		} else {
			// No file-backed token: previous bootstrap records become normal
			// named tokens so existing clients keep working and the dashboard
			// can revoke or rename them.
			g.store.demoteBootstrap("legacy")
		}
		g.store.startFlusher(15 * time.Second)
	}
	// The first health ran before the store existed, so persisted provider order,
	// hidden providers and hidden models apply only after this re-index.
	g.reindex()
	g.bot = newDiscordBot(cfg.discordToken, cfg.discordLogChannel, cfg.discordTwoFAChannel, cfg.discordAllowedUsers)
	if cfg.discordToken != "" && cfg.discordAllowedUsers == "" {
		log.Printf("dash: DISCORD_ALLOWED_USERS unset — anyone who can click in the 2FA channel can approve a login")
	}
	g.dash = newDashAuth(cfg.dashPassword, g.store, g.bot)
	g.dash.start()
	g.applyAliases()
	g.bot.start()
	if g.dash.enabled() {
		log.Printf("dash: enabled at %s/", dashPrefix)
	} else {
		log.Printf("dash: disabled (no DASH_PASSWORD)")
	}

	g.aa.start()
	go g.checker.loop(cfg.modelHealthInterval, cfg.modelHealthRetry)
	g.audit("startup", "switchboard started, %d models", len(g.snap.Load().list))

	mux := http.NewServeMux()
	mux.HandleFunc(dashPrefix, g.handleDash)
	mux.HandleFunc(dashPrefix+"/", g.handleDash)
	mux.HandleFunc("/llm"+dashPrefix+providerDashPrefix, g.handleProviderDash)
	mux.HandleFunc("/healthz", g.handleHealth)
	mux.HandleFunc("/token", g.handleToken)
	mux.HandleFunc("/refresh", g.handleRefresh)
	mux.HandleFunc("/", g.handle)

	srv := &http.Server{
		Addr:              cfg.listen,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		// WriteTimeout intentionally 0: SSE must never be cut.
	}
	log.Printf("listening on %s", cfg.listen)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

func (g *gateway) handleRefresh(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeError(w, http.StatusMethodNotAllowed, "method not allowed", "invalid_request_error", "method_not_allowed")
		return
	}
	if g.cfg.secret != "" && !g.authorized(r) && !g.checkSecretHeader(r) {
		writeError(w, http.StatusUnauthorized, "Invalid API Key", "authentication_error", "invalid_api_key")
		return
	}

	start := time.Now()
	snap := g.refresh()
	out := refreshSummary{OK: true, Models: len(snap.list), DurMS: time.Since(start).Milliseconds()}
	for _, u := range snap.upstreams {
		out.Upstreams = append(out.Upstreams, upstreamSummary{
			Name: u.name, Addr: u.addr, Models: len(u.models), Total: u.total, Zen: u.zen,
		})
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(out)
}

type refreshSummary struct {
	OK        bool              `json:"ok"`
	Models    int               `json:"models"`
	DurMS     int64             `json:"dur_ms"`
	Upstreams []upstreamSummary `json:"upstreams"`
}

type upstreamSummary struct {
	Name   string `json:"name"`
	Addr   string `json:"addr"`
	Models int    `json:"models"`
	Total  int    `json:"total,omitempty"`
	Zen    bool   `json:"zen,omitempty"`
}

func (g *gateway) refreshLoop() {
	t := time.NewTicker(g.cfg.discoverInt)
	defer t.Stop()
	for range t.C {
		g.refresh()
	}
}

// ---------------------------------------------------------------- logging

type rotatingWriter struct {
	mu   sync.Mutex
	dir  string
	name string
	max  int64
	keep int
	f    *os.File
	size int64
}

func newRotatingWriter(dir, name string, max int64, keep int) (*rotatingWriter, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	w := &rotatingWriter{dir: dir, name: name, max: max, keep: keep}
	if err := w.open(); err != nil {
		return nil, err
	}
	return w, nil
}

func (w *rotatingWriter) path() string { return filepath.Join(w.dir, w.name) }

func (w *rotatingWriter) open() error {
	f, err := os.OpenFile(w.path(), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o640)
	if err != nil {
		return err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	w.f, w.size = f, st.Size()
	if w.max > 0 && w.size >= w.max {
		return w.rotate()
	}
	return nil
}

func (w *rotatingWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.f == nil {
		return 0, errors.New("log closed")
	}
	if w.max > 0 && w.size > 0 && w.size+int64(len(p)) > w.max {
		if err := w.rotate(); err != nil {
			return 0, err
		}
	}
	n, err := w.f.Write(p)
	w.size += int64(n)
	return n, err
}

func (w *rotatingWriter) rotate() error {
	if w.f != nil {
		w.f.Close()
		w.f = nil
	}
	ext := filepath.Ext(w.name)
	base := strings.TrimSuffix(w.name, ext)
	stamp := time.Now().Format("20060102-150405.000")
	dst := filepath.Join(w.dir, fmt.Sprintf("%s-%s%s", base, stamp, ext))
	if err := os.Rename(w.path(), dst); err != nil && !os.IsNotExist(err) {
		return err
	}
	f, err := os.OpenFile(w.path(), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o640)
	if err != nil {
		return err
	}
	w.f, w.size = f, 0
	return w.prune()
}

// prune keeps the newest `keep` rotated files.
func (w *rotatingWriter) prune() error {
	ext := filepath.Ext(w.name)
	base := strings.TrimSuffix(w.name, ext)
	entries, err := os.ReadDir(w.dir)
	if err != nil {
		return err
	}
	var olds []string
	for _, e := range entries {
		n := e.Name()
		if e.IsDir() || n == w.name {
			continue
		}
		if strings.HasPrefix(n, base+"-") && strings.HasSuffix(n, ext) {
			olds = append(olds, n)
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(olds)))
	for i := w.keep; i < len(olds); i++ {
		if err := os.Remove(filepath.Join(w.dir, olds[i])); err != nil {
			return err
		}
	}
	return nil
}

func (w *rotatingWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.f == nil {
		return nil
	}
	err := w.f.Close()
	w.f = nil
	return err
}

// setupLogging mirrors logs to stderr and a rotating file. Failure is non-fatal.
func setupLogging(cfg config) io.Closer {
	if cfg.logDir == "" {
		return nil
	}
	w, err := newRotatingWriter(cfg.logDir, cfg.logFile, cfg.logMaxSize<<20, int(cfg.logMaxBackup))
	if err != nil {
		alt, altErr := newRotatingWriter("logs", cfg.logFile, cfg.logMaxSize<<20, int(cfg.logMaxBackup))
		if altErr != nil {
			log.Printf("log: file disabled (%v), stderr only", err)
			return nil
		}
		log.Printf("log: %s not writable (%v), using %s", cfg.logDir, err, alt.path())
		w = alt
	}
	log.SetOutput(io.MultiWriter(os.Stderr, w))
	log.Printf("log: %s max=%dMB backups=%d", w.path(), cfg.logMaxSize, cfg.logMaxBackup)
	return w
}

// ---------------------------------------------------------------- token

func loadOrCreateToken(path string, rotate bool) (string, error) {
	if !rotate {
		if b, err := os.ReadFile(path); err == nil {
			if t := strings.TrimSpace(string(b)); t != "" {
				return t, nil
			}
		}
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	tok := "sk-proxy-" + base64.RawURLEncoding.EncodeToString(buf)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if err := f.Chmod(0o600); err != nil {
		return "", err
	}
	if _, err := f.WriteString(tok); err != nil {
		return "", err
	}
	return tok, nil
}

func sha(b string) []byte {
	h := sha256.Sum256([]byte(b))
	return h[:]
}

// handleHealth is the unauthenticated liveness health used by the update
// scripts now that there is no file token to authenticate with.
func (g *gateway) handleHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	snap := g.snap.Load()
	json.NewEncoder(w).Encode(map[string]any{"ok": true, "models": len(snap.list)})
}

func expiryLabel(t *time.Time) string {
	if t == nil {
		return "never"
	}
	return t.UTC().Format(time.RFC3339)
}

func (g *gateway) handleToken(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	defer func() { time.Sleep(time.Until(start.Add(40 * time.Millisecond))) }()

	if g.secret == "" || r.Method != http.MethodPost {
		g.notFound(w)
		return
	}
	if r.ContentLength > 4096 {
		g.notFound(w)
		return
	}

	ok := g.checkSecretHeader(r)
	if !ok {
		ok = g.checkSecretMultipart(r)
	}
	if !ok {
		g.notFound(w)
		return
	}

	if g.token == "" {
		// No file token: mint a store token with the default TTL so the
		// secret -> token flow still works. The dashboard lists it and can
		// change or clear its expiry afterwards.
		if g.store == nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			json.NewEncoder(w).Encode(map[string]any{"error": "token store unavailable"})
			return
		}
		var expires *time.Time
		if g.cfg.mintTTL > 0 {
			t := time.Now().UTC().Add(g.cfg.mintTTL)
			expires = &t
		}
		plain, rec := g.store.createToken("minted", expires)
		g.audit("tokens", "issued token via /token (%s), expires %s", rec.ID, expiryLabel(expires))
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		json.NewEncoder(w).Encode(map[string]any{
			"token":      plain,
			"id":         rec.ID,
			"expires_at": expires,
			"created_at": rec.CreatedAt,
		})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(map[string]any{
		"token":      g.token,
		"file":       g.cfg.tokenFile,
		"created_at": time.Now().UTC().Format(time.RFC3339),
	})
}

// Header form: name == secret, value == "password".
func (g *gateway) checkSecretHeader(r *http.Request) bool {
	want := sha("password")
	for name, vals := range r.Header {
		if len(vals) == 0 || !strings.EqualFold(name, g.secret) {
			continue
		}
		if subtle.ConstantTimeCompare(sha(vals[0]), want) == 1 {
			return true
		}
	}
	return false
}

// Multipart form: exactly one field, name == secret, value == "password".
func (g *gateway) checkSecretMultipart(r *http.Request) bool {
	ct := r.Header.Get("Content-Type")
	if mt, _, err := mime.ParseMediaType(ct); err != nil || mt != "multipart/form-data" {
		return false
	}
	mr, err := r.MultipartReader()
	if err != nil {
		return false
	}
	first, err := mr.NextPart()
	if err != nil {
		return false
	}
	nameOK := strings.EqualFold(first.FormName(), g.secret)
	val, err := io.ReadAll(io.LimitReader(first, 64))
	if err != nil || !nameOK {
		return false
	}
	if subtle.ConstantTimeCompare(sha(string(val)), sha("password")) != 1 {
		return false
	}
	// Exactly one field: no second part may exist.
	_, err = mr.NextPart()
	return errors.Is(err, io.EOF)
}

func (g *gateway) notFound(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusNotFound)
	io.WriteString(w, `{"error":{"message":"Not found","type":"invalid_request_error","param":null,"code":null}}`)
}

// ---------------------------------------------------------------- handlers

type statusWriter struct {
	http.ResponseWriter
	status   int
	n        int64
	model    string
	upstream string
}

func (s *statusWriter) Unwrap() http.ResponseWriter { return s.ResponseWriter }
func (s *statusWriter) WriteHeader(c int) {
	if s.status == 0 {
		s.status = c
	}
	s.ResponseWriter.WriteHeader(c)
}
func (s *statusWriter) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	n, err := s.ResponseWriter.Write(b)
	s.n += int64(n)
	return n, err
}

func (g *gateway) handle(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	sw := &statusWriter{ResponseWriter: w}
	defer func() {
		log.Printf("%s %s model=%s upstream=%s status=%d bytes=%d dur=%s",
			r.Method, logSafe(r.URL.Path), dash(logSafe(sw.model)), dash(logSafe(sw.upstream)), statusOf(sw), sw.n,
			time.Since(start).Round(time.Millisecond))
	}()

	if !strings.HasPrefix(r.URL.Path, "/v1/") {
		g.notFound(sw)
		return
	}
	var tokID string
	if g.cfg.secret != "" {
		id, ok := g.authenticate(r)
		if !ok {
			writeError(sw, http.StatusUnauthorized, "Invalid API Key", "authentication_error", "invalid_api_key")
			return
		}
		tokID = id
	}
	if tokID != "" && g.store != nil {
		g.store.noteTokenUse(tokID, clientIP(r))
	}
	if h, _ := strconv.Atoi(r.Header.Get("X-Proxy-Hop")); h >= 3 {
		writeError(sw, http.StatusLoopDetected, "proxy loop detected", "proxy_error", "loop")
		return
	}

	if r.URL.Path == "/v1/models" && r.Method == http.MethodGet {
		g.serveModels(sw)
		return
	}
	if r.URL.Path == "/v1/rankings/route" {
		g.serveAutoRoute(sw, r)
		return
	}
	if r.URL.Path == "/v1/rankings/scores" {
		g.serveRankingScores(sw, r, start)
		return
	}
	if r.URL.Path == "/v1/rankings" {
		g.serveRankings(sw, r, start)
		return
	}
	if r.URL.Path == "/v1/rankings/refresh" {
		g.serveRankingsRefresh(sw, r)
		return
	}
	if id, ok := strings.CutPrefix(r.URL.Path, "/v1/models/"); ok && r.Method == http.MethodGet {
		g.serveModel(sw, id)
		return
	}

	if isInferencePath(r.URL.Path) && r.Method == http.MethodPost {
		g.serveInference(sw, r, start)
		return
	}

	g.serveDefault(sw, r, start)
}

func isInferencePath(p string) bool {
	switch p {
	case "/v1/chat/completions", "/v1/completions", "/v1/responses", "/v1/embeddings":
		return true
	}
	return false
}

// authenticate resolves the bearer token against the store (which mirrors the
// file-backed bootstrap token) and reports which token was used, so requests
// can be counted and last-used tracked per token.
func (g *gateway) authenticate(r *http.Request) (string, bool) {
	h := r.Header.Get("Authorization")
	if !strings.HasPrefix(h, "Bearer ") {
		return "", false
	}
	tok := strings.TrimSpace(h[7:])
	if g.store != nil {
		if rec := g.store.lookupToken(tok); rec != nil {
			if !rec.valid(time.Now()) {
				return "", false
			}
			return rec.ID, true
		}
	}
	// Bootstrap fallback if the store is unavailable (file-backed deployments).
	if g.token != "" && subtle.ConstantTimeCompare(sha(tok), sha(g.token)) == 1 {
		return "bootstrap", true
	}
	return "", false
}

func (g *gateway) authorized(r *http.Request) bool {
	_, ok := g.authenticate(r)
	return ok
}

// modelJSON merges the upstream catalog entry with the fields this proxy owns
// (id, object, owned_by) and preserves every capability field upstream
// published: context_length, max_output_tokens, modalities, capabilities,
// metadata, limits, supports_* and so on. Clients read those to size context
// and decide image support, so dropping them makes every model look like a
// bare text endpoint.
func modelJSON(id, owner string, raw json.RawMessage) json.RawMessage {
	m := map[string]any{"id": id, "object": "model", "owned_by": owner}
	if len(raw) > 0 {
		var up map[string]any
		if json.Unmarshal(raw, &up) == nil {
			for k, v := range up {
				m[k] = v
			}
			m["id"] = id
			m["object"] = "model"
			m["owned_by"] = owner
		}
	}
	b, err := json.Marshal(m)
	if err != nil {
		return nil
	}
	return b
}

func (g *gateway) serveModels(w http.ResponseWriter) {
	snap := g.snap.Load()
	data := make([]json.RawMessage, 0, len(snap.list))
	if g.store != nil {
		data = append(data, g.autoModels()...)
	}
	for _, id := range snap.list {
		owner := "proxy"
		if u := snap.models[id]; u != nil {
			owner = u.name
		}
		e := snap.entries[id]
		if len(e) == 0 {
			e = modelJSON(id, owner, nil)
		}
		data = append(data, e)
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": data})
}

func (g *gateway) serveModel(w http.ResponseWriter, id string) {
	if catKey, isAuto := parseAutoModel(id); isAuto {
		cat, known := g.routeCategory(catKey)
		if !known {
			writeError(w, http.StatusNotFound, fmt.Sprintf("The model `%s` does not exist", id), "invalid_request_error", "model_not_found")
			return
		}
		pref := autoRoute{}
		if g.store != nil {
			pref = g.store.autoRoute(catKey)
		}
		if !pref.Enabled {
			writeError(w, http.StatusNotFound, fmt.Sprintf("The model `%s` does not exist", id), "invalid_request_error", "model_not_found")
			return
		}
		entry := map[string]any{
			"id": id, "object": "model", "owned_by": "proxy", "auto_route": catKey, "min_score": pref.MinScore,
			"description": fmt.Sprintf("auto route: best served model with a computed %s score of %.0f or more", strings.ToLower(cat.Label), pref.MinScore),
		}
		if pick, ok := g.autoRouteTarget(cat, pref.MinScore); ok {
			entry["resolves_to"], entry["resolves_score"] = pick.Model, pick.Score
		}
		b, _ := json.Marshal(entry)
		w.Header().Set("Content-Type", "application/json")
		w.Write(b)
		return
	}
	snap := g.snap.Load()
	u, ok := snap.models[id]
	if !ok {
		writeError(w, http.StatusNotFound, fmt.Sprintf("The model `%s` does not exist", id), "invalid_request_error", "model_not_found")
		return
	}
	e := snap.entries[id]
	if len(e) == 0 {
		e = modelJSON(id, u.name, nil)
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(e)
}

func (g *gateway) serveInference(w http.ResponseWriter, r *http.Request, start time.Time) {
	pk, err := peekModel(r, g.cfg.peekLimit)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "invalid_request_error", "invalid_body")
		return
	}
	r.Body = pk.body
	if pk.n >= 0 {
		r.ContentLength = pk.n
		r.Header.Set("Content-Length", strconv.FormatInt(pk.n, 10))
	}
	if sw, ok := w.(*statusWriter); ok {
		sw.model = pk.model
	}

	// auto:<category> walks the route's candidates with failover: the ranking
	// predicts, the upstream response decides.
	if _, isAuto := parseAutoModel(pk.model); isAuto {
		g.serveAutoInference(w, r, pk)
		return
	}

	snap := g.snap.Load()
	var u *upstream
	if pk.model != "" {
		u = snap.models[pk.model]
	}
	knownModel := u != nil
	if pk.model == "" && pk.inspected {
		writeError(w, http.StatusBadRequest, "'model' is a required property", "invalid_request_error", "missing_model")
		return
	}
	// Heuristic failover for a known model on a replayable body: every
	// provider serving this id is an option, tried before anything is
	// committed to the client. Unpeeked bodies cannot be replayed and keep
	// the single-attempt proxy below.
	if knownModel && len(pk.raw) > 0 && g.effectiveRoutingPolicy().Enabled {
		if cands := g.explicitCandidates(pk.model, snap); len(cands) > 0 {
			g.serveWithFailover(w, r, pk, cands, "explicit")
			return
		}
	}
	// Unpeeked bodies and -unknown-model=default fall back to the top upstream.
	if u == nil && (!pk.inspected || g.cfg.unknownModel == "default") && len(snap.upstreams) > 0 {
		u = snap.upstreams[0]
	}
	if u == nil {
		if pk.model != "" {
			writeError(w, http.StatusNotFound, fmt.Sprintf("The model `%s` does not exist", pk.model), "invalid_request_error", "model_not_found")
			return
		}
		writeError(w, http.StatusBadGateway, "no upstream available", "proxy_error", "upstream_unavailable")
		return
	}

	if sw, ok := w.(*statusWriter); ok {
		sw.model, sw.upstream = pk.model, g.providerLabelName(u)
	}
	// Set the log fields before ServeHTTP: a client abort during streaming
	// panics with http.ErrAbortHandler and skips the code after this call.
	if pk.stream {
		s := newSSEWriter(w, sseGrace, sseBeat, keepaliveFrame(r.URL.Path))
		defer func() {
			status := s.errCode
			if status == 0 {
				status = http.StatusOK
			}
			g.noteRequestOutcome(pk.model, u.addr, status, time.Since(start).Milliseconds(), "")
			s.Close()
		}()
		u.proxy.ServeHTTP(s, r)
		return
	}
	u.proxy.ServeHTTP(w, r)
	if sw, ok := w.(*statusWriter); ok {
		g.noteRequestOutcome(pk.model, u.addr, sw.status, time.Since(start).Milliseconds(), "")
	}
}

// noteRequestOutcome turns a real inference response into health evidence: a
// success keeps the streak alive, a failure marks the model bad for routing.
// Real traffic is the cheapest health check there is, so every answer counts.
func (g *gateway) noteRequestOutcome(model, addr string, status int, ms int64, detail string) {
	if model == "" || status == 0 {
		return
	}
	if _, isAuto := parseAutoModel(model); isAuto {
		return
	}
	ok := status >= 200 && status < 300
	if !ok && !recordableFailure(status, detail) {
		// Client-shaped (or otherwise unrecordable) failures are evidence
		// about the caller's request, not the model — same gate the
		// failover engine uses, so legacy paths cannot poison the ledger.
		return
	}
	if g.router != nil && addr != "" {
		if ok {
			obs := ms
			if obs < 1 {
				obs = 1
			}
			g.router.observeSuccess(addr, model, obs)
		} else {
			g.router.observeFailure(addr, model, status, detail, classifyFailure(status, detail, 0), 0)
		}
	}
	if g.store == nil {
		return
	}
	rec := healthRecord{At: time.Now().UTC().Round(time.Second), OK: ok, MS: ms, Status: status, Addr: addr}
	if !ok {
		rec.Error = fmt.Sprintf("request: HTTP %d", status)
		if detail != "" {
			rec.Error += " " + detail
		}
	}
	g.store.setHealth(model, rec)
}

func (g *gateway) serveDefault(w http.ResponseWriter, r *http.Request, start time.Time) {
	snap := g.snap.Load()
	if len(snap.upstreams) == 0 {
		writeError(w, http.StatusBadGateway, "no upstream available", "proxy_error", "upstream_unavailable")
		return
	}
	u := snap.upstreams[0]
	if sw, ok := w.(*statusWriter); ok {
		sw.upstream = g.providerLabelName(u)
	}
	u.proxy.ServeHTTP(w, r)
}

// logSafe strips control characters so a client-supplied id cannot forge log
// lines; newlines and carriage returns are the only way to break a log entry.
func logSafe(s string) string {
	if s == "" {
		return s
	}
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func statusOf(w http.ResponseWriter) int {
	if sw, ok := w.(*statusWriter); ok && sw.status != 0 {
		return sw.status
	}
	return 200
}

func writeError(w http.ResponseWriter, code int, msg, typ, c string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]any{"message": msg, "type": typ, "param": nil, "code": c},
	})
}

// ---------------------------------------------------------------- sse keepalive

// Idle middleboxes drop a streaming response that goes quiet: nginx
// proxy_read_timeout defaults to 60s, Cloudflare cuts an origin that sends
// nothing for 100s. Reasoning models routinely think that long between tokens.
const (
	sseGrace = 15 * time.Second // silence before committing headers
	sseBeat  = 10 * time.Second // heartbeat interval once committed
)

// sseWriter emits keepalive frames while the upstream is silent. Headers are
// committed only after sseGrace, so fast upstream errors keep their real status.
//
// The heartbeat is a real `data:` chunk, not a `: comment`: clients that reset
// their idle watchdog on stream *events* (OpenCode among them) would otherwise
// still time out on a comment-only heartbeat. An empty delta renders nothing.
type sseWriter struct {
	http.ResponseWriter
	mu      sync.Mutex
	last    time.Time
	frame   string
	begun   bool   // response headers already sent
	sse     bool   // response is text/event-stream
	errCode int    // upstream error status seen after our commit
	errBody []byte // its body, capped, folded into an SSE error event
	done    chan struct{}
}

func newSSEWriter(w http.ResponseWriter, grace, beat time.Duration, frame string) *sseWriter {
	s := &sseWriter{ResponseWriter: w, last: time.Now(), frame: frame, done: make(chan struct{})}
	go s.loop(grace, beat)
	return s
}

// keepaliveFrame is the minimal valid chunk for the requested endpoint.
func keepaliveFrame(path string) string {
	switch {
	case strings.Contains(path, "/chat/completions"):
		return "data: {\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":null}]}\n\n"
	case strings.Contains(path, "/completions"):
		return "data: {\"object\":\"text_completion\",\"choices\":[{\"index\":0,\"text\":\"\",\"finish_reason\":null}]}\n\n"
	default:
		// /v1/responses and anything else: an SSE comment is the only frame
		// that is unconditionally safe to inject.
		return ": ping\n\n"
	}
}

func (s *sseWriter) loop(grace, beat time.Duration) {
	t := time.NewTicker(beat)
	defer t.Stop()
	first := time.NewTimer(grace)
	defer first.Stop()
	started := false
	for {
		select {
		case <-s.done:
			return
		case now := <-t.C:
			if !started {
				continue
			}
			s.ping(now, beat)
		case <-first.C:
			started = true
			s.commit()
		}
	}
}

// commit sends the streaming headers once, before upstream said anything.
func (s *sseWriter) commit() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.begun || s.closed() {
		return
	}
	h := s.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	h.Del("Content-Length")
	s.writeHeader(http.StatusOK)
}

func (s *sseWriter) ping(now time.Time, beat time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed() || s.errCode != 0 || now.Sub(s.last) < beat {
		return
	}
	if !s.begun {
		s.writeHeader(http.StatusOK)
	}
	if !s.sse {
		return
	}
	// A real event, so event-based idle watchdogs reset too.
	if _, err := io.WriteString(s.ResponseWriter, s.frame); err != nil {
		return
	}
	s.last = now
	flush(s.ResponseWriter)
}

func (s *sseWriter) closed() bool {
	select {
	case <-s.done:
		return true
	default:
		return false
	}
}

// writeHeader records the status and whether the body is an SSE stream.
// An error status that only shows up after our keepalive committed 200 cannot
// be sent as a status any more, so remember it and turn the body into an SSE
// error event instead of appending raw JSON to the stream.
func (s *sseWriter) writeHeader(code int) {
	if s.begun {
		if code >= http.StatusBadRequest && s.errCode == 0 {
			s.errCode = code
		}
		return
	}
	s.begun = true
	s.sse = code == http.StatusOK &&
		strings.HasPrefix(s.Header().Get("Content-Type"), "text/event-stream")
	s.ResponseWriter.WriteHeader(code)
}

func (s *sseWriter) Unwrap() http.ResponseWriter { return s.ResponseWriter }

func (s *sseWriter) WriteHeader(code int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.writeHeader(code)
}

func (s *sseWriter) Write(b []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.writeHeader(http.StatusOK)
	if s.errCode != 0 {
		if len(s.errBody) < 2048 {
			s.errBody = append(s.errBody, b...)
		}
		return len(b), nil
	}
	n, err := s.ResponseWriter.Write(b)
	s.last = time.Now()
	return n, err
}

func (s *sseWriter) Flush() {
	s.mu.Lock()
	defer s.mu.Unlock()
	flush(s.ResponseWriter)
}

func (s *sseWriter) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed() {
		return nil
	}
	if s.errCode != 0 {
		s.emitError()
	}
	close(s.done)
	return nil
}

// emitError turns a late upstream error into a valid end of stream, so clients
// report the real cause instead of a truncated-response transport error.
func (s *sseWriter) emitError() {
	detail := strings.TrimSpace(string(s.errBody))
	if len(detail) > 512 {
		detail = detail[:512]
	}
	payload, err := json.Marshal(map[string]any{
		"error": map[string]any{
			"message": fmt.Sprintf("upstream returned HTTP %d: %s", s.errCode, detail),
			"type":    "upstream_error",
			"code":    s.errCode,
		},
	})
	if err != nil {
		return
	}
	io.WriteString(s.ResponseWriter, "data: "+string(payload)+"\n\n")
	io.WriteString(s.ResponseWriter, "data: [DONE]\n\n")
	flush(s.ResponseWriter)
}

// flush walks the wrapper chain because *statusWriter hides Flusher.
func flush(w http.ResponseWriter) {
	for {
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
			return
		}
		u, ok := w.(interface{ Unwrap() http.ResponseWriter })
		if !ok {
			return
		}
		w = u.Unwrap()
	}
}

// ---------------------------------------------------------------- body peek

type readCloser struct {
	io.Reader
	io.Closer
}

type bodyPeek struct {
	model     string
	stream    bool
	body      io.ReadCloser
	n         int64
	inspected bool
	// raw keeps the buffered JSON so a rewrite can change one field (the model
	// id of an auto route) without losing the rest of the request.
	raw []byte
}

// peekSem bounds concurrently buffered request bodies (8 x peekLimit).
var peekSem = make(chan struct{}, 8)

// peekModel reads the JSON body once and restores it byte-for-byte.
// inspected=false means the body was never examined (size, type, or opt-out),
// so the caller must not conclude the model is missing.
func peekModel(r *http.Request, limit int64) (bodyPeek, error) {
	orig := r.Body
	if orig == nil || orig == http.NoBody || limit <= 0 {
		return bodyPeek{body: orig, n: r.ContentLength}, nil
	}
	ct := r.Header.Get("Content-Type")
	if mt, _, perr := mime.ParseMediaType(ct); perr != nil || mt != "application/json" {
		return bodyPeek{body: orig, n: r.ContentLength}, nil
	}
	// Known-oversized bodies are never buffered.
	if r.ContentLength > limit {
		return bodyPeek{body: orig, n: r.ContentLength}, nil
	}
	// Buffering is the proxy's largest per-request allocation. Cap how many
	// bodies are held at once; past that, stream through unpeeked rather than
	// queue up memory a small container cannot afford.
	select {
	case peekSem <- struct{}{}:
		defer func() { <-peekSem }()
	default:
		return bodyPeek{body: orig, n: r.ContentLength}, nil
	}

	raw, rerr := io.ReadAll(io.LimitReader(orig, limit+1))
	if rerr != nil {
		return bodyPeek{}, rerr
	}

	if int64(len(raw)) > limit {
		// Chunked body exceeded the cap: splice what we read back in front.
		rc := &readCloser{Reader: io.MultiReader(bytes.NewReader(raw), orig), Closer: orig}
		r.ContentLength = -1
		r.Header.Del("Content-Length")
		return bodyPeek{body: rc, n: -1}, nil
	}
	orig.Close()

	pk := bodyPeek{
		body:      &readCloser{Reader: bytes.NewReader(raw), Closer: http.NoBody},
		n:         int64(len(raw)),
		inspected: true,
		raw:       raw,
	}
	r.GetBody = func() (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(raw)), nil
	}

	var p struct {
		Model  string `json:"model"`
		Stream bool   `json:"stream"`
	}
	if json.Unmarshal(raw, &p) != nil {
		pk.inspected = false
		return pk, nil
	}
	pk.model, pk.stream = p.Model, p.Stream
	return pk, nil
}

// rewriteBodyModel replaces the top-level "model" field of a buffered JSON body
// and returns the new bytes. Everything else is carried through untouched.
func rewriteBodyModel(raw []byte, model string) ([]byte, error) {
	if len(raw) == 0 {
		return nil, errors.New("empty body")
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	enc, err := json.Marshal(model)
	if err != nil {
		return nil, err
	}
	doc["model"] = enc
	return json.Marshal(doc)
}

// ---------------------------------------------------------------- discovery

func (g *gateway) refresh() *snapshot {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.refreshZen()

	explicit := g.explicitUpstreams()
	seen := map[int]bool{}
	for _, u := range explicit {
		seen[u.port] = true
	}

	type found struct {
		port int
	}
	var discovered []found
	if g.cfg.discover {
		ports := listenPorts()
		sort.Ints(ports)
		for _, p := range ports {
			if p == selfPort(g.cfg.listen) || seen[p] {
				continue
			}
			discovered = append(discovered, found{port: p})
		}
	}

	// Health concurrently, keep results in ascending-port order.
	results := make([]*upstream, len(discovered))
	sem := make(chan struct{}, 16)
	var wg sync.WaitGroup
	for i, f := range discovered {
		wg.Add(1)
		go func(i, port int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			u, err := g.health(port, "")
			if err != nil {
				if !errors.Is(err, errHealthSilent) {
					log.Printf("health :%d skipped: %v", port, err)
				}
				return
			}
			results[i] = u
		}(i, f.port)
	}
	wg.Wait()

	ordered := append([]*upstream{}, explicit...)
	for _, u := range results {
		if u == nil {
			continue
		}
		ordered = append(ordered, u)
		g.logDiscovered(u)
	}

	return g.indexLocked(ordered)
}

// reindex rebuilds the served catalog from the current health results after a
// dashboard preference change, without re-running discovery.
func (g *gateway) reindex() *snapshot {
	g.mu.Lock()
	defer g.mu.Unlock()
	var ordered []*upstream
	if cur := g.snap.Load(); cur != nil {
		ordered = append(ordered, cur.all...)
	}
	return g.indexLocked(ordered)
}

// pruneComplete reports whether snap looks like a complete catalog cycle
// relative to prev: every previous provider still present, and none of them
// suddenly model-empty (the signature of a failed fetch, not a real removal).
func pruneComplete(prev, snap *snapshot) bool {
	if prev == nil || snap == nil || len(prev.all) == 0 {
		return false
	}
	now := map[string]int{}
	for _, u := range snap.all {
		now[u.addr] = len(u.models)
	}
	for _, u := range prev.all {
		n, ok := now[u.addr]
		if !ok || (len(u.models) > 0 && n == 0) {
			return false
		}
	}
	return true
}

// indexLocked applies dashboard preferences: reorder providers, drop hidden
// providers and hidden models from the served catalog. Hidden entries stay in
// snap.all so the UI can bring them back without a restart.
func (g *gateway) indexLocked(ordered []*upstream) *snapshot {
	var prefs map[string]providerPref
	var hiddenModels map[string]bool
	if g.store != nil {
		prefs = g.store.providerPrefs()
		hiddenModels = g.store.modelPrefs()
		sort.SliceStable(ordered, func(i, j int) bool {
			return prefs[ordered[i].addr].Order < prefs[ordered[j].addr].Order
		})
	}

	prevSnap := g.snap.Load()
	snap, hidden, hiddenCount := buildIndex(ordered, prefs, hiddenModels)
	sort.Strings(snap.list)
	g.snap.Store(snap)
	switch {
	case hidden > 0 && hiddenCount > 0:
		log.Printf("index: %d models from %d upstreams (%d provider(s), %d model(s) hidden)", len(snap.list), len(snap.upstreams), hidden, hiddenCount)
	case hidden > 0:
		log.Printf("index: %d models from %d upstreams (%d hidden)", len(snap.list), len(snap.upstreams), hidden)
	case hiddenCount > 0:
		log.Printf("index: %d models from %d upstreams (%d model(s) hidden)", len(snap.list), len(snap.upstreams), hiddenCount)
	default:
		log.Printf("index: %d models from %d upstreams", len(snap.list), len(snap.upstreams))
	}
	// Drop evidence for models/providers the catalog no longer carries so
	// state and learned health cannot grow orphans forever. Skipped when
	// this cycle looks partial (a previous provider missing entirely, or a
	// previously-populated provider suddenly model-empty) or on the first
	// index after boot — a transient discovery miss must not erase history.
	pruneBase := g.lastCompleteSnap.Load()
	if pruneBase == nil {
		pruneBase = prevSnap
	}
	pruneNow := pruneComplete(pruneBase, snap)
	if !pruneNow && pruneComplete(prevSnap, snap) {
		// Two consecutive cycles agree the provider/model is gone: prune
		// against the immediate previous cycle instead of the stale baseline.
		if g.pruneMisses.Add(1) >= 2 {
			pruneNow = true
		}
	} else if pruneNow {
		g.pruneMisses.Store(0)
	}
	if g.store != nil && pruneNow {
		g.lastCompleteSnap.Store(snap)
		keepModels := map[string]bool{}
		keepPairs := map[string]bool{}
		for _, u := range snap.all {
			for _, m := range u.models {
				keepModels[m] = true
				keepPairs[routeKey(u.addr, m)] = true
			}
		}
		g.store.pruneHealth(keepModels)
		g.router.prune(keepPairs)
	}
	return snap
}

// buildIndex merges healthd upstreams into the served catalog. Hidden providers
// drop out entirely; hidden models drop out of listing, routing and rankings
// while staying reachable through the dashboard's provider list.
func buildIndex(ordered []*upstream, prefs map[string]providerPref, hiddenModels map[string]bool) (*snapshot, int, int) {
	snap := &snapshot{all: ordered, models: map[string]*upstream{}, byID: map[string][]*upstream{}, entries: map[string]json.RawMessage{}}
	hidden, hiddenCount := 0, 0
	for _, u := range ordered {
		if prefs[u.addr].Hidden {
			hidden++
			continue
		}
		for _, m := range u.models {
			if hiddenModels[m] {
				hiddenCount++
				continue
			}
			snap.byID[m] = append(snap.byID[m], u)
			if _, taken := snap.models[m]; taken {
				continue
			}
			snap.models[m] = u
			snap.list = append(snap.list, m)
			snap.entries[m] = modelJSON(m, u.name, u.entries[m])
		}
		snap.upstreams = append(snap.upstreams, u)
	}
	return snap, hidden, hiddenCount
}

// logDiscovered prints one stats line per device. zen=false is never printed.
func (g *gateway) logDiscovered(u *upstream) {
	if u.zen {
		log.Printf("discovered %s origin=%s addr=%s models=%d free=%d total=%d", u.name, u.origin, u.addr, len(u.models), len(u.models), u.total)
		return
	}
	log.Printf("discovered %s origin=%s addr=%s models=%d", u.name, u.origin, u.addr, len(u.models))
}

// validCatalogID rejects provider-supplied model ids carrying whitespace or
// control characters. Ids flow into logs and audit events (and on to
// Discord); an embedded newline would forge log/audit lines (CWE-117).
func validCatalogID(id string) bool {
	for _, r := range id {
		if r < 0x20 || r == 0x7f || r == ' ' {
			return false
		}
	}
	return true
}

var errHealthSilent = errors.New("silent")

func (g *gateway) explicitUpstreams() []*upstream {
	var out []*upstream
	for _, spec := range g.cfg.upstreams {
		raw, key, _ := strings.Cut(spec, "|")
		u, err := url.Parse(strings.TrimSpace(raw))
		if err != nil || u.Host == "" {
			log.Printf("bad -upstream %q", spec)
			continue
		}
		port := 0
		if p, err := strconv.Atoi(u.Port()); err == nil {
			port = p
		}
		// Declared upstreams carry an API key the port scan cannot guess, so
		// they are named by address and labelled by origin instead of a
		// "explicit:" prefix nobody asked for.
		up := &upstream{name: u.Host, origin: "configured", addr: u.Host, url: u, port: port, apiKey: key}
		if cat, err := g.fetchCatalog(up); err == nil {
			up.models = cat.ids
			up.entries = cat.entries
			up.total = len(cat.ids)
			g.markZen(up, cat)
		} else {
			log.Printf("catalog %s: %v", u.Host, err)
		}
		up.proxy = g.newProxy(up)
		g.logDiscovered(up)
		out = append(out, up)
	}
	return out
}

type catalog struct {
	ids     []string
	entries map[string]json.RawMessage
	zen     bool
}

// zenKey normalizes an upstream address to a comparable host:port key.
func zenKey(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if u, err := url.Parse(s); err == nil && u.Host != "" {
		s = u.Host
	}
	s = strings.TrimSuffix(s, "/")
	s = strings.ToLower(s)
	host, port, err := net.SplitHostPort(s)
	if err != nil {
		return s
	}
	if host == "localhost" {
		host = "127.0.0.1"
	}
	return net.JoinHostPort(host, port)
}

// isZenUpstream reports whether the upstream was named by -zen-upstream.
func (g *gateway) isZenUpstream(u *upstream) bool {
	if len(g.zenSet) == 0 {
		return false
	}
	if g.zenSet[zenKey(u.addr)] {
		return true
	}
	return u.url != nil && g.zenSet[zenKey(u.url.Host)]
}

// markZen applies zen classification: the catalog description marker, or an
// explicit -zen-upstream match. Zen upstreams are restricted to the free list.
func (g *gateway) markZen(u *upstream, cat *catalog) {
	if cat != nil && cat.zen {
		u.zen = true
	}
	if !u.zen && g.isZenUpstream(u) {
		u.zen = true
	}
	if !u.zen {
		return
	}
	u.origin = "zen"
	if u.port > 0 {
		u.name = fmt.Sprintf("zen:%d", u.port)
	} else {
		u.name = "zen:" + u.addr
	}
	u.models = g.filterZen(u.models)
}

func (g *gateway) health(port int, apiKey string) (*upstream, error) {
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	u := &upstream{
		name:   addr,
		origin: "discovered",
		addr:   addr,
		url:    &url.URL{Scheme: "http", Host: fmt.Sprintf("127.0.0.1:%d", port)},
		port:   port,
		apiKey: apiKey,
	}
	cat, err := g.fetchCatalog(u)
	if err != nil {
		return nil, err
	}
	u.models = cat.ids
	u.entries = cat.entries
	u.total = len(cat.ids)
	g.markZen(u, cat)
	if len(u.models) == 0 && !u.zen {
		return nil, errHealthSilent
	}
	u.proxy = g.newProxy(u)
	return u, nil
}

func (g *gateway) fetchCatalog(u *upstream) (*catalog, error) {
	budget := g.cfg.healthTimeout
	if u.timeout > 0 {
		budget = u.timeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), budget)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.url.String()+"/v1/models", nil)
	if err != nil {
		return nil, err
	}
	if u.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+u.apiKey)
	}
	resp, err := g.client.Do(req)
	if err != nil {
		return nil, errHealthSilent
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, errors.New("auth_required")
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %d", resp.StatusCode)
	}

	var cr catalogResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(&cr); err != nil {
		return nil, errHealthSilent
	}

	cat := &catalog{entries: map[string]json.RawMessage{}}
	seen := map[string]bool{}
	isZenDescription := func(s string) bool {
		return strings.Contains(strings.ToLower(s), "zen-proxy")
	}
	add := func(raw json.RawMessage) {
		var m map[string]any
		if json.Unmarshal(raw, &m) != nil {
			return
		}
		id, _ := m["id"].(string)
		if id == "" {
			id, _ = m["slug"].(string)
		}
		if id == "" {
			id, _ = m["display_name"].(string)
		}
		id = strings.TrimSpace(id)
		if id == "" || seen[id] || !validCatalogID(id) {
			return
		}
		seen[id] = true
		if desc, _ := m["description"].(string); isZenDescription(desc) {
			cat.zen = true
		}
		m["id"] = id
		if _, ok := m["object"]; !ok {
			m["object"] = "model"
		}
		b, err := json.Marshal(m)
		if err != nil {
			return
		}
		cat.ids = append(cat.ids, id)
		cat.entries[id] = b
	}
	for _, raw := range cr.Data {
		add(raw)
	}
	for _, raw := range cr.Models {
		add(raw)
	}
	return cat, nil
}

func (g *gateway) newProxy(u *upstream) *httputil.ReverseProxy {
	return &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(u.url)
			pr.SetXForwarded()
			pr.Out.Host = u.url.Host
			pr.Out.Header.Del("Authorization")
			if u.apiKey != "" {
				pr.Out.Header.Set("Authorization", "Bearer "+u.apiKey)
			}
			hops, _ := strconv.Atoi(pr.In.Header.Get("X-Proxy-Hop"))
			pr.Out.Header.Set("X-Proxy-Hop", strconv.Itoa(hops+1))
		},
		FlushInterval: -1,
		Transport:     g.tr,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			log.Printf("upstream %s: %v", u.name, err)
			writeError(w, http.StatusBadGateway, "upstream unavailable", "proxy_error", "upstream_unavailable")
		},
	}
}

// ---------------------------------------------------------------- zen

func (g *gateway) refreshZen() {
	if g.zenModels != nil && time.Since(g.zenFetched) < g.cfg.zenTTL {
		return
	}
	set, err := g.fetchZenList()
	if err != nil {
		if g.zenModels != nil {
			log.Printf("zen list: %v (using cached)", err)
			return
		}
		if b, rerr := os.ReadFile(g.zenCache); rerr == nil {
			if s := parseZenList(b); len(s) > 0 {
				g.zenModels = s
				g.zenFetched = time.Now()
				log.Printf("zen list: %v (using %s)", err, g.zenCache)
				return
			}
		}
		g.zenModels = map[string]bool{} // fail closed
		g.zenFetched = time.Now()
		log.Printf("zen list: %v (fail closed, 0 models)", err)
		return
	}
	g.zenModels = set
	g.zenFetched = time.Now()
	log.Printf("zen list: %d free models", len(set))
}

func (g *gateway) fetchZenList() (map[string]bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.cfg.zenURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := g.fetch.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	set := parseZenList(body)
	if len(set) == 0 {
		return nil, errors.New("empty list")
	}
	if err := os.WriteFile(g.zenCache, body, 0o600); err != nil {
		log.Printf("zen cache write: %v", err)
	}
	return set, nil
}

func parseZenList(b []byte) map[string]bool {
	var doc struct {
		Models []string `json:"models"`
	}
	if json.Unmarshal(b, &doc) != nil {
		return nil
	}
	set := make(map[string]bool, len(doc.Models))
	for _, m := range doc.Models {
		set[strings.TrimSpace(m)] = true
	}
	return set
}

func (g *gateway) filterZen(ids []string) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if g.zenModels[id] {
			out = append(out, id)
		}
	}
	return out
}

// ---------------------------------------------------------------- ports

func selfPort(listen string) int {
	_, p, err := net.SplitHostPort(listen)
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(p)
	return n
}

// listenPorts reads /proc/net/tcp{,6}; falls back to lsof.
func listenPorts() []int {
	set := map[int]bool{}
	for _, f := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(b), "\n")[1:] {
			fields := strings.Fields(line)
			if len(fields) < 4 || fields[3] != "0A" {
				continue
			}
			i := strings.LastIndex(fields[1], ":")
			if i < 0 {
				continue
			}
			p, err := strconv.ParseInt(fields[1][i+1:], 16, 32)
			if err == nil && p > 0 && p < 65536 {
				set[int(p)] = true
			}
		}
	}
	if len(set) == 0 {
		for p := range lsofPorts() {
			set[p] = true
		}
	}
	out := make([]int, 0, len(set))
	for p := range set {
		out = append(out, p)
	}
	return out
}

func lsofPorts() map[int]bool {
	set := map[int]bool{}
	out, err := exec.Command("lsof", "-nP", "-iTCP", "-sTCP:LISTEN").Output()
	if err != nil {
		return set
	}
	for _, line := range strings.Split(string(out), "\n") {
		i := strings.LastIndex(line, ":")
		if i < 0 || !strings.Contains(line, "(LISTEN)") {
			continue
		}
		rest := line[i+1:]
		rest = strings.TrimSuffix(rest, "(LISTEN)")
		p, err := strconv.Atoi(strings.TrimSpace(rest))
		if err == nil && p > 0 {
			set[p] = true
		}
	}
	return set
}
