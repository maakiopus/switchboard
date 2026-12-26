package main

// Live health feed: the dashboard subscribes over SSE and watches a sweep as it
// happens. This is presentation only — results still land in the store through
// setHealth, and the feed never blocks a sweep (slow clients lose events, not
// health throughput).

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"
)

// healthEvent is one line of the live feed. Kind is "sweep-start", "health",
// "sweep-end" or "hello" (sent once when a subscriber attaches).
type healthEvent struct {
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

// healthFeed fans sweep events out to dashboard subscribers.
type healthFeed struct {
	mu   sync.Mutex
	subs map[chan healthEvent]struct{}
}

func newHealthFeed() *healthFeed {
	return &healthFeed{subs: map[chan healthEvent]struct{}{}}
}

// subscribe returns a buffered channel and the function that detaches it.
func (f *healthFeed) subscribe() (<-chan healthEvent, func()) {
	ch := make(chan healthEvent, 64)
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
func (f *healthFeed) publish(ev healthEvent) {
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

func (f *healthFeed) subscribers() int {
	if f == nil {
		return 0
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.subs)
}

// writeHealthEvent emits one SSE frame.
func writeHealthEvent(w http.ResponseWriter, ev healthEvent) error {
	data, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Kind, data); err != nil {
		return err
	}
	return nil
}

// dashHealthLive streams health events to an authenticated dashboard page.
func (g *gateway) dashHealthLive(w http.ResponseWriter, r *http.Request) {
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
	hello := healthEvent{Kind: "hello", At: time.Now().UTC(), Done: done, Total: total}
	if running {
		hello.Kind = "sweep-start"
	}
	if err := writeHealthEvent(w, hello); err != nil {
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
			if err := writeHealthEvent(w, ev); err != nil {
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
