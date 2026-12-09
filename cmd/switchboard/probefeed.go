package main

// Live probe feed: the dashboard subscribes over SSE and watches a sweep as it
// happens. This is presentation only — results still land in the store through
// setProbe, and the feed never blocks a sweep (slow clients lose events, not
// probe throughput).

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"
)

// probeEvent is one line of the live feed. Kind is "sweep-start", "probe",
// "sweep-end" or "hello" (sent once when a subscriber attaches).
type probeEvent struct {
	Kind   string    `json:"kind"`
	Model  string    `json:"model,omitempty"`
	OK     *bool     `json:"ok,omitempty"`
	MS     int64     `json:"ms,omitempty"`
	Status int       `json:"status,omitempty"`
	Error  string    `json:"error,omitempty"`
	Done   int       `json:"done,omitempty"`
	Total  int       `json:"total,omitempty"`
	At     time.Time `json:"at"`
}

// probeFeed fans sweep events out to dashboard subscribers.
type probeFeed struct {
	mu   sync.Mutex
	subs map[chan probeEvent]struct{}
}

func newProbeFeed() *probeFeed {
	return &probeFeed{subs: map[chan probeEvent]struct{}{}}
}

// subscribe returns a buffered channel and the function that detaches it.
func (f *probeFeed) subscribe() (<-chan probeEvent, func()) {
	ch := make(chan probeEvent, 64)
	f.mu.Lock()
	f.subs[ch] = struct{}{}
	f.mu.Unlock()
	cancel := func() {
		f.mu.Lock()
		if _, ok := f.subs[ch]; ok {
			delete(f.subs, ch)
			close(ch)
		}
		f.mu.Unlock()
	}
	return ch, cancel
}

// publish never blocks: a subscriber that cannot keep up skips this event.
func (f *probeFeed) publish(ev probeEvent) {
	if f == nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for ch := range f.subs {
		select {
		case ch <- ev:
		default:
		}
	}
}

func (f *probeFeed) subscribers() int {
	if f == nil {
		return 0
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.subs)
}

// writeProbeEvent emits one SSE frame.
func writeProbeEvent(w http.ResponseWriter, ev probeEvent) error {
	data, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Kind, data); err != nil {
		return err
	}
	return nil
}

// dashProbeLive streams probe events to an authenticated dashboard page.
func (g *gateway) dashProbeLive(w http.ResponseWriter, r *http.Request) {
	if g.feed == nil {
		errJSON(w, http.StatusNotFound, "live feed unavailable")
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		errJSON(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	ch, cancel := g.feed.subscribe()
	defer cancel()

	running, done, total := false, 0, 0
	if g.checker != nil {
		running, done, total, _, _ = g.checker.busy()
	}
	hello := probeEvent{Kind: "hello", At: time.Now().UTC(), Done: done, Total: total}
	if running {
		hello.Kind = "sweep-start"
	}
	if err := writeProbeEvent(w, hello); err != nil {
		return
	}
	flusher.Flush()

	ping := time.NewTicker(15 * time.Second)
	defer ping.Stop()
	ctx := r.Context()
	for {
		select {
		case <-ctx.Done():
			return
		case ev, open := <-ch:
			if !open {
				return
			}
			if err := writeProbeEvent(w, ev); err != nil {
				return
			}
			flusher.Flush()
		case <-ping.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}
