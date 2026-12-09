package main

// Dashboard authentication.
//
// Password -> Discord 2FA -> remembered browser.
//
// The password alone never creates a session: it creates a short-lived pending
// login and posts a Discord prompt with Approve/Deny buttons. Only an approved
// login mints a device (a permanent browser credential bound to a client-side
// fingerprint) plus a short session cookie. Later visits present the device
// cookie and the fingerprint and skip 2FA entirely.
//
// The fingerprint is advisory-but-required: it is compared on every device
// login, so a stolen device cookie alone does not work from another browser.

import (
	"crypto/subtle"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	dashSessionCookie = "dash_s"
	dashDeviceCookie  = "dash_d"
	dashFingerprintHd = "X-Dash-FP"

	loginTTL   = 5 * time.Minute
	sessionTTL = 12 * time.Hour

	maxAttemptsPerWindow = 8
	attemptWindow        = 10 * time.Minute
	maxPendingPerIP      = 3
)

type pendingLogin struct {
	ID          string
	Code        string
	Fingerprint string
	Name        string
	IP          string
	UA          string
	Created     time.Time
	Expires     time.Time
	Status      string // pending | approved | denied | expired
	Who         string
}

// dashBot is the slice of the Discord bot the auth flow needs, so tests can
// substitute a stub.
type dashBot interface {
	enabled() bool
	sendLoginPrompt(loginID, code, browser, ip, ua string) (string, error)
	logf(format string, args ...any)
}

type dashSession struct {
	ID       string
	DeviceID string
	IP       string
	UA       string
	Created  time.Time
	Expires  time.Time
}

type dashAuth struct {
	password string
	store    *store
	bot      dashBot

	mu       sync.Mutex
	sessions map[string]*dashSession
	logins   map[string]*pendingLogin
	attempts map[string][]time.Time
}

func newDashAuth(password string, st *store, bot dashBot) *dashAuth {
	a := &dashAuth{
		password: password,
		store:    st,
		bot:      bot,
		sessions: map[string]*dashSession{},
		logins:   map[string]*pendingLogin{},
		attempts: map[string][]time.Time{},
	}
	if b, ok := bot.(*discordBot); ok {
		b.onDecision = a.decision
	}
	return a
}

func (a *dashAuth) enabled() bool { return a != nil && a.password != "" }

func (a *dashAuth) start() {
	go func() {
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		for range t.C {
			now := time.Now()
			a.mu.Lock()
			for id, l := range a.logins {
				if now.After(l.Expires) {
					if l.Status == "pending" {
						l.Status = "expired"
					}
					if now.After(l.Expires.Add(10 * time.Minute)) {
						delete(a.logins, id)
					}
				}
			}
			for id, s := range a.sessions {
				if now.After(s.Expires) {
					delete(a.sessions, id)
				}
			}
			for ip, ts := range a.attempts {
				cut := now.Add(-attemptWindow)
				kept := ts[:0]
				for _, t := range ts {
					if t.After(cut) {
						kept = append(kept, t)
					}
				}
				if len(kept) == 0 {
					delete(a.attempts, ip)
				} else {
					a.attempts[ip] = kept
				}
			}
			a.mu.Unlock()
		}
	}()
}

// trustedProxyNets holds operator-configured reverse-proxy addresses. Loopback
// is always trusted; a remote nginx (switchboard moved to another host) must be
// listed explicitly, otherwise every request would be attributed to the proxy.
var trustedProxyNets atomic.Value // []*net.IPNet

func setTrustedProxies(specs []string) error {
	nets := make([]*net.IPNet, 0, len(specs))
	for _, spec := range specs {
		spec = strings.TrimSpace(spec)
		if spec == "" {
			continue
		}
		if !strings.Contains(spec, "/") {
			ip := net.ParseIP(spec)
			if ip == nil {
				return fmt.Errorf("%q is not an IP or CIDR", spec)
			}
			bits := 32
			if ip.To4() == nil {
				bits = 128
			}
			nets = append(nets, &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)})
			continue
		}
		_, n, err := net.ParseCIDR(spec)
		if err != nil {
			return err
		}
		nets = append(nets, n)
	}
	trustedProxyNets.Store(nets)
	return nil
}

func isTrustedProxy(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if ip.IsLoopback() {
		return true
	}
	nets, _ := trustedProxyNets.Load().([]*net.IPNet)
	for _, n := range nets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

func clientIP(r *http.Request) string {
	host, _, err := splitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if ip := net.ParseIP(host); isTrustedProxy(ip) {
		if v := strings.TrimSpace(r.Header.Get("X-Real-IP")); v != "" {
			return v
		}
		if v := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); v != "" {
			// nginx appends the peer to any client-supplied chain; the last
			// entry is the one our proxy actually saw, so use it rather than
			// letting a client spoof the first hop.
			parts := strings.Split(v, ",")
			return strings.TrimSpace(parts[len(parts)-1])
		}
	}
	return host
}

func splitHostPort(addr string) (string, string, error) {
	i := strings.LastIndexByte(addr, ':')
	if i < 0 {
		return addr, "", nil
	}
	return addr[:i], addr[i+1:], nil
}

func (a *dashAuth) rateLimited(ip string) bool {
	now := time.Now()
	cut := now.Add(-attemptWindow)
	list := a.attempts[ip]
	kept := list[:0]
	for _, t := range list {
		if t.After(cut) {
			kept = append(kept, t)
		}
	}
	return len(kept) >= maxAttemptsPerWindow
}

func (a *dashAuth) noteAttempt(ip string) {
	now := time.Now()
	a.attempts[ip] = append(a.attempts[ip], now)
}

// begin validates the password and asks Discord for approval.
func (a *dashAuth) begin(r *http.Request, password, fingerprint, name string) (*pendingLogin, int, string) {
	if !a.enabled() {
		return nil, http.StatusServiceUnavailable, "dashboard disabled: DASH_PASSWORD not set"
	}
	if a.bot == nil || !a.bot.enabled() {
		return nil, http.StatusServiceUnavailable, "2FA unavailable: Discord bot not configured"
	}
	if fp := strings.TrimSpace(fingerprint); len(fp) < 16 {
		return nil, http.StatusBadRequest, "missing browser fingerprint"
	}
	ip := clientIP(r)
	a.mu.Lock()
	if a.rateLimited(ip) {
		a.mu.Unlock()
		return nil, http.StatusTooManyRequests, "too many attempts, wait a few minutes"
	}
	a.noteAttempt(ip)
	if subtle.ConstantTimeCompare([]byte(password), []byte(a.password)) != 1 {
		a.mu.Unlock()
		return nil, http.StatusUnauthorized, "invalid password"
	}
	pending := 0
	for _, l := range a.logins {
		if l.IP == ip && l.Status == "pending" && time.Since(l.Created) < loginTTL {
			pending++
		}
	}
	if pending >= maxPendingPerIP {
		a.mu.Unlock()
		return nil, http.StatusTooManyRequests, "too many pending logins for this address"
	}
	now := time.Now()
	login := &pendingLogin{
		ID: randomHex(12), Code: strings.ToUpper(randomHex(3)),
		Fingerprint: strings.TrimSpace(fingerprint), Name: sanitizeName(name),
		IP: ip, UA: r.UserAgent(), Created: now, Expires: now.Add(loginTTL), Status: "pending",
	}
	a.logins[login.ID] = login
	a.mu.Unlock()

	if _, err := a.bot.sendLoginPrompt(login.ID, login.Code, login.Name, login.IP, login.UA); err != nil {
		a.mu.Lock()
		delete(a.logins, login.ID)
		a.mu.Unlock()
		return nil, http.StatusBadGateway, "could not reach Discord: " + err.Error()
	}
	return login, 0, ""
}

func sanitizeName(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "browser"
	}
	if len(s) > 60 {
		s = s[:60]
	}
	return s
}

func (a *dashAuth) poll(id string) (*pendingLogin, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	l, ok := a.logins[id]
	if !ok {
		return nil, false
	}
	if l.Status == "pending" && time.Now().After(l.Expires) {
		l.Status = "expired"
	}
	cp := *l
	return &cp, true
}

// decision is the Discord button callback.
func (a *dashAuth) decision(loginID string, approved bool, who string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	l, ok := a.logins[loginID]
	if !ok || l.Status != "pending" || time.Now().After(l.Expires) {
		return
	}
	l.Who = who
	if approved {
		l.Status = "approved"
	} else {
		l.Status = "denied"
	}
}

// finish turns an approved login into a remembered device plus a session.
func (a *dashAuth) finish(w http.ResponseWriter, r *http.Request, id string) (*dashSession, *device, error) {
	a.mu.Lock()
	l, ok := a.logins[id]
	if !ok || l.Status != "approved" {
		a.mu.Unlock()
		return nil, nil, errNotApproved
	}
	if time.Now().After(l.Expires) {
		delete(a.logins, id)
		a.mu.Unlock()
		return nil, nil, errNotApproved
	}
	// Single use.
	delete(a.logins, id)
	a.mu.Unlock()

	// The browser that finishes must be the browser that started: a client that
	// only knows the login id cannot mint a device for another fingerprint.
	fp := r.Header.Get(dashFingerprintHd)
	if l.Fingerprint != "" && (fp == "" || fp != l.Fingerprint) {
		return nil, nil, errFingerprint
	}

	var d *device
	var secret string
	if existing := a.findDevice(l.Fingerprint); existing != nil {
		secret = randomHex(24)
		a.store.rotateDeviceSecret(existing.ID, secret)
		d = existing
	} else {
		sec, dev := a.store.createDevice(l.Name, l.Fingerprint, l.UA, l.IP)
		secret, d = sec, &dev
	}

	sess := a.newSession(w, r, d.ID)
	a.setDeviceCookie(w, r, d.ID, secret)
	return sess, d, nil
}

func (a *dashAuth) findDevice(fp string) *device {
	for _, d := range a.store.devices() {
		if d.Fingerprint == fp {
			dd := d
			return &dd
		}
	}
	return nil
}

func (a *dashAuth) newSession(w http.ResponseWriter, r *http.Request, deviceID string) *dashSession {
	now := time.Now()
	s := &dashSession{
		ID: randomHex(24), DeviceID: deviceID, IP: clientIP(r), UA: r.UserAgent(),
		Created: now, Expires: now.Add(sessionTTL),
	}
	a.mu.Lock()
	a.sessions[s.ID] = s
	a.mu.Unlock()
	a.setSessionCookie(w, r, s.ID)
	return s
}

// authenticate resolves a request to a session, accepting either the session
// cookie or a remembered device cookie (device + matching fingerprint). When a
// device cookie mints a new session, its cookie is set on w.
func (a *dashAuth) authenticate(w http.ResponseWriter, r *http.Request) (*dashSession, *device) {
	if !a.enabled() {
		return nil, nil
	}
	now := time.Now()
	if c, err := r.Cookie(dashSessionCookie); err == nil && c.Value != "" {
		a.mu.Lock()
		s, ok := a.sessions[c.Value]
		if ok && now.Before(s.Expires) {
			cp := *s
			a.mu.Unlock()
			d := a.deviceByID(cp.DeviceID)
			return &cp, d
		}
		if ok {
			delete(a.sessions, c.Value)
		}
		a.mu.Unlock()
	}
	c, err := r.Cookie(dashDeviceCookie)
	if err != nil || c.Value == "" {
		return nil, nil
	}
	id, secret, ok := strings.Cut(c.Value, ".")
	if !ok {
		return nil, nil
	}
	d := a.store.device(id, secret)
	if d == nil {
		return nil, nil
	}
	fp := strings.TrimSpace(r.Header.Get(dashFingerprintHd))
	if fp == "" || subtle.ConstantTimeCompare([]byte(fp), []byte(d.Fingerprint)) != 1 {
		return nil, nil
	}
	a.store.touchDevice(d.ID, clientIP(r))
	s := a.newSession(w, r, d.ID)
	return s, d
}

// purgeDeviceSessions drops every live session bound to a device, so
// revoking a device takes effect immediately instead of at session expiry.
func (a *dashAuth) purgeDeviceSessions(deviceID string) {
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for id, s := range a.sessions {
		if s.DeviceID == deviceID {
			delete(a.sessions, id)
		}
	}
}

func (a *dashAuth) deviceByID(id string) *device {
	for _, d := range a.store.devices() {
		if d.ID == id {
			dd := d
			return &dd
		}
	}
	return nil
}

func (a *dashAuth) logout(r *http.Request) {
	if c, err := r.Cookie(dashSessionCookie); err == nil {
		a.mu.Lock()
		delete(a.sessions, c.Value)
		a.mu.Unlock()
	}
}

// ---------------------------------------------------------------- cookies

func secureRequest(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func (a *dashAuth) setSessionCookie(w http.ResponseWriter, r *http.Request, id string) {
	http.SetCookie(w, &http.Cookie{
		Name: dashSessionCookie, Value: id, Path: "/dash",
		HttpOnly: true, Secure: secureRequest(r), SameSite: http.SameSiteStrictMode,
		MaxAge: int(sessionTTL / time.Second),
	})
}

func (a *dashAuth) setDeviceCookie(w http.ResponseWriter, r *http.Request, deviceID, secret string) {
	http.SetCookie(w, &http.Cookie{
		Name: dashDeviceCookie, Value: deviceID + "." + secret, Path: "/dash",
		HttpOnly: true, Secure: secureRequest(r), SameSite: http.SameSiteStrictMode,
		MaxAge: 365 * 24 * 3600,
	})
}

func (a *dashAuth) clearCookies(w http.ResponseWriter, r *http.Request) {
	// Log-out means log out: the remembered-browser cookie goes too, so the next
	// person at this machine needs password + approval again.
	for _, name := range []string{dashSessionCookie, dashDeviceCookie} {
		http.SetCookie(w, &http.Cookie{
			Name: name, Value: "", Path: "/dash", HttpOnly: true,
			Secure: secureRequest(r), SameSite: http.SameSiteStrictMode, MaxAge: -1,
		})
	}
}

var errNotApproved = &authError{"login not approved"}
var errFingerprint = &authError{"browser fingerprint changed"}

type authError struct{ msg string }

func (e *authError) Error() string { return e.msg }
