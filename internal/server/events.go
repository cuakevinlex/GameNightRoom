package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"gamenightroom/internal/game"
)

// Pings keep idle streams alive through proxies (Cloudflare drops connections
// idle for 100s) and let clients detect a dead stream: the browser reconnects if
// it hears nothing for a while.
const defaultPingEvery = 15 * time.Second

// events streams a room's state to one browser with Server-Sent Events.
// Every message is the full state for that role, so a reconnecting client is
// always fully up to date.
//
// A phone that drops off the Wi-Fi doesn't say goodbye, and writing to it keeps
// "working" for many minutes. So phones answer each ping (with the "pong"
// action), and one that misses two is given up on: the host then sees it as
// disconnected. "pong=1" says the page does that; older pages don't.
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

	answersPings := q.Get("pong") == "1"
	ping := time.NewTicker(s.pingEvery)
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
			if answersPings && watcher.SilentFor() > s.pingEvery*5/2 {
				return // if it's alive after all, the browser simply reconnects
			}
			if _, err := fmt.Fprint(w, "event: ping\ndata: {}\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case <-req.Context().Done():
			return
		}
	}
}
