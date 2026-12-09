package main

// Auto-route request forwarding with failover.
//
// A ranking says which model should answer; it cannot know that today that
// model's provider is out of quota. So an auto:<category> request is not
// rewritten once and handed to the reverse proxy — it walks the candidate list
// and takes the first upstream that actually answers, recording the failures it
// hit along the way (so the next request starts lower on the list).
//
// Failover walks every candidate, not just the top few: the request fails only
// when all served models have failed. Models below the operator's cutoff are
// tried after the ones that clear it, and unscored-but-served models last, so a
// client (Hermes) gets a model whenever one can answer.

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// serveAutoInference answers an auto:<category> request with failover. The
// walk itself lives in routing.go's attempt engine, shared with explicit
// model requests; this wrapper keeps the route checks and candidate tiers.
func (g *gateway) serveAutoInference(w http.ResponseWriter, r *http.Request, pk bodyPeek) {
	catKey, _ := parseAutoModel(pk.model)
	cat, known := g.routeCategory(catKey)
	if !known {
		writeError(w, http.StatusNotFound, fmt.Sprintf("The model `%s` does not exist", pk.model), "invalid_request_error", "model_not_found")
		return
	}
	pref := autoRoute{}
	if g.store != nil {
		pref = g.store.autoRoute(catKey)
	}
	if !pref.Enabled {
		writeError(w, http.StatusServiceUnavailable, fmt.Sprintf("auto route %q is disabled", catKey), "proxy_error", "auto_route_disabled")
		return
	}
	cands := g.autoCandidates(cat, pref.MinScore)
	if len(cands) == 0 {
		writeError(w, http.StatusServiceUnavailable,
			fmt.Sprintf("no served models for %s", cat.Label), "proxy_error", "auto_route_empty")
		return
	}
	g.serveWithFailover(w, r, pk, cands, "auto:"+catKey)
}

// autoCandidates expands the model-level failover walk (above cutoff, below
// cutoff, unscored) into (model, provider) pairs: each model's providers stay
// together, best provider first, so a duplicate provider for the top model is
// tried before dropping to the next model.
func (g *gateway) autoCandidates(cat autoRouteCategory, minScore float64) []routeCandidate {
	snap := g.snap.Load()
	entries := g.autoRouteFailoverCandidates(cat, minScore)
	strict := map[string]bool{}
	for _, e := range g.autoRouteCandidates(cat, minScore) {
		strict[e.Model] = true
	}
	out := make([]routeCandidate, 0, len(entries))
	for _, e := range entries {
		tier := 2
		switch {
		case strict[e.Model]:
			tier = 0
		case e.Score > 0:
			tier = 1
		}
		var per []routeCandidate
		for _, u := range snap.providersFor(e.Model) {
			per = append(per, routeCandidate{
				Model: e.Model, Up: u, Score: e.Score, Tier: tier,
				ProviderIdx: g.providerIndex(snap, u.addr),
			})
		}
		g.sortCandidates(per, g.probeMap(), snap)
		out = append(out, per...)
	}
	return out
}

// autoDo sends the rewritten body to one provider, copying the caller's headers
// except the ones this hop owns.
func (g *gateway) autoDo(r *http.Request, u *upstream, body []byte) (*http.Response, error) {
	return g.autoDoContext(r.Context(), r, u, body)
}

func (g *gateway) autoDoContext(ctx context.Context, r *http.Request, u *upstream, body []byte) (*http.Response, error) {
	target := u.url.String() + r.URL.RequestURI()
	req, err := http.NewRequestWithContext(ctx, r.Method, target, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	copyRequestHeaders(req.Header, r.Header)
	req.Header.Set("Content-Length", strconv.Itoa(len(body)))
	req.Host = u.url.Host
	req.Header.Del("Authorization")
	if u.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+u.apiKey)
	}
	hops, _ := strconv.Atoi(r.Header.Get("X-Proxy-Hop"))
	req.Header.Set("X-Proxy-Hop", strconv.Itoa(hops+1))
	if ip := clientIP(r); ip != "" {
		req.Header.Set("X-Forwarded-For", ip)
	}
	var tr http.RoundTripper = http.DefaultTransport
	if g.tr != nil {
		tr = g.tr
	}
	client := &http.Client{Transport: tr}
	return client.Do(req)
}

// routeFailureRecordable reports whether an upstream answer is evidence about
// that model's availability. A plain 400/422 is usually the caller's body and
// must not poison the model's probe record; model-specific refusals (plan
// gating, unknown model) are still recorded.
func routeFailureRecordable(status int, detail string) bool {
	switch {
	case status == 0:
		return true
	case status == http.StatusUnauthorized, status == http.StatusForbidden,
		status == http.StatusNotFound, status == http.StatusTooManyRequests:
		return true
	case status >= 500:
		return true
	case status == http.StatusBadRequest, status == http.StatusUnprocessableEntity:
		low := strings.ToLower(detail)
		modelish := strings.Contains(low, "model")
		switch {
		case strings.Contains(low, "not supported"), strings.Contains(low, "unsupported"),
			strings.Contains(low, "not found"), strings.Contains(low, "does not exist"),
			strings.Contains(low, "no_plan"), strings.Contains(low, "model_not_found"):
			return modelish
		}
	}
	return false
}

// noteRouteFailure records a real request failure as probe evidence so the next
// auto route request skips this model. It is not a sweep: no auto-hide here.
func (g *gateway) noteRouteFailure(id string, status int, detail string) {
	g.setFailureProbe(id, status, detail, "auto route: ")
}

func (g *gateway) setFailureProbe(id string, status int, detail, prefix string) {
	if g.store == nil {
		return
	}
	errText := probeErrText(detail)
	if status > 0 && !strings.HasPrefix(errText, "HTTP ") {
		errText = fmt.Sprintf("HTTP %d: %s", status, errText)
	}
	if strings.TrimSpace(errText) == "" {
		errText = "request failed"
	}
	g.store.setProbe(id, probeRecord{At: time.Now().UTC().Round(time.Second), Status: status, Error: prefix + errText})
}

// copyRequestHeaders copies end-to-end headers, dropping hop-by-hop ones and the
// length/host this hop sets itself.
func copyRequestHeaders(dst, src http.Header) {
	for k, vals := range src {
		switch strings.ToLower(k) {
		case "host", "authorization", "content-length", "connection", "keep-alive",
			"proxy-authenticate", "proxy-authorization", "te", "trailer", "transfer-encoding", "upgrade":
			continue
		}
		for _, v := range vals {
			dst.Add(k, v)
		}
	}
}

// streamCopy writes the upstream response to the client, flushing as it goes so
// SSE arrives token by token.
func streamCopy(w http.ResponseWriter, resp *http.Response) {
	defer resp.Body.Close()
	copyResponseHeaders(w.Header(), resp.Header)
	w.WriteHeader(resp.StatusCode)
	_ = copyBody(w, resp.Body)
}

var _ = context.Background
