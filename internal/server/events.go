package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"gamenightroom/internal/game"
)

// pingInterval keeps idle streams alive through proxies (Cloudflare drops
// connections idle for 100s) and lets clients detect a dead stream: the
// browser reconnects if it hears nothing for a while.
const pingInterval = 15 * time.Second

// events streams a room's state to one browser with Server-Sent Events.
// Every message is the full state for that role, so a reconnecting client is
// always fully up to date.
func (s *server) events(w http.ResponseWriter, req *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no") // don't let nginx buffer the stream
	w.WriteHeader(http.StatusOK)

	send := func(v any) error {
		b, _ := json.Marshal(v)
		if _, err := fmt.Fprintf(w, "data: %s\n\n", b); err != nil {
			return err
		}
		flusher.Flush()
		return nil
	}

	q := req.URL.Query()
	fmt.Fprint(w, "retry: 2000\n\n")

	room, err := s.store.Get(q.Get("code"))
	if err != nil {
		send(game.M{"ended": true, "reason": "notfound"})
		return
	}
	watcher, err := room.Watch(q.Get("role"), q.Get("token"))
	if err != nil {
		send(game.M{"error": err.Error()})
		return
	}
	defer watcher.Close()

	ping := time.NewTicker(pingInterval)
	defer ping.Stop()
	for {
		state, wake := watcher.Next()
		if state != nil {
			if send(state) != nil {
				return
			}
			if state["ended"] == true {
				return
			}
		}
		select {
		case <-wake:
		case <-ping.C:
			if _, err := fmt.Fprint(w, "event: ping\ndata: {}\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case <-req.Context().Done():
			return
		}
	}
}
