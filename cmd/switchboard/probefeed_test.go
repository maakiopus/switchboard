package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestProbeFeedFanoutAndDetach(t *testing.T) {
	feed := newProbeFeed()
	a, cancelA := feed.subscribe()
	b, cancelB := feed.subscribe()
	defer cancelB()

	ok := true
	feed.publish(probeEvent{Kind: "probe", Model: "m1", OK: &ok, Done: 1, Total: 2})
	for name, ch := range map[string]<-chan probeEvent{"a": a, "b": b} {
		select {
		case ev := <-ch:
			if ev.Kind != "probe" || ev.Model != "m1" || ev.Total != 2 {
				t.Fatalf("%s: unexpected event %+v", name, ev)
			}
		case <-time.After(time.Second):
			t.Fatalf("%s: no event", name)
		}
	}

	cancelA()
	if _, open := <-a; open {
		t.Fatal("subscription channel not closed after cancel")
	}
	if feed.subscribers() != 1 {
		t.Fatalf("subscribers = %d, want 1", feed.subscribers())
	}
}

// A subscriber that never reads must not block the sweep.
func TestProbeFeedDropsForSlowSubscriber(t *testing.T) {
	feed := newProbeFeed()
	_, cancel := feed.subscribe()
	defer cancel()
	done := make(chan struct{})
	go func() {
		for i := 0; i < 500; i++ {
			feed.publish(probeEvent{Kind: "probe", Model: "m", Done: i, Total: 500})
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("publish blocked on a slow subscriber")
	}
}

func TestWriteProbeEventFrames(t *testing.T) {
	rec := httptest.NewRecorder()
	ok := false
	if err := writeProbeEvent(rec, probeEvent{Kind: "probe", Model: "x/y", OK: &ok, Status: 429, Error: `bad "quota"`, Done: 3, Total: 9, At: time.Unix(0, 0).UTC()}); err != nil {
		t.Fatal(err)
	}
	body := rec.Body.String()
	for _, want := range []string{"event: probe\n", `"model":"x/y"`, `"ok":false`, `"status":429`, `"done":3`, `"total":9`} {
		if !strings.Contains(body, want) {
			t.Fatalf("frame missing %q:\n%s", want, body)
		}
	}
}

func TestProbeLiveRequiresAuth(t *testing.T) {
	g, _, _ := testGateway(t)
	rec := httptest.NewRecorder()
	g.handleDash(rec, httptest.NewRequest(http.MethodGet, "/dash/api/probes/live", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}
