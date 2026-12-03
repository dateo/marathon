package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"
)

// Live updates for the web UI (Server-Sent Events). The broker says what
// changed; the pages fetch it as before, at once instead of at their next poll:
//
//	activity  an agent's sessions changed (data: the agent)
//	jobs      a host operation was queued, started, wrote output or ended
//	host      the host worker sent a new report (Containers)
//	sessions  the host worker sent a new session list (Sessions)
//
// A browser that misses events (a full buffer, a reconnect) still catches up
// through the pages' slower polling.

type event struct{ topic, data string }

type eventHub struct {
	mu   sync.Mutex
	subs map[chan event]struct{}
}

func (h *eventHub) subscribe() chan event {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.subs == nil {
		h.subs = map[chan event]struct{}{}
	}
	c := make(chan event, 32)
	h.subs[c] = struct{}{}
	return c
}

func (h *eventHub) unsubscribe(c chan event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.subs, c)
}

// publish never blocks: a subscriber whose buffer is full misses the event.
func (h *eventHub) publish(topic, data string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.subs {
		select {
		case c <- event{topic, data}:
		default:
		}
	}
}

const eventPing = 20 * time.Second

func (b *Broker) handleEvents(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		fail(w, http.StatusInternalServerError, "streaming is not supported here")
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache, no-store")
	h.Set("X-Accel-Buffering", "no") // nginx and others: do not hold the stream back
	c := b.events.subscribe()
	defer b.events.unsubscribe(c)
	fmt.Fprint(w, "retry: 3000\n\nevent: hello\ndata: {}\n\n")
	fl.Flush()
	ping := time.NewTicker(eventPing)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ping.C:
			fmt.Fprint(w, ": ping\n\n")
		case e := <-c:
			data, _ := json.Marshal(e.data)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", e.topic, data)
		}
		fl.Flush()
	}
}
