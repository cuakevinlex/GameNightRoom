// Package server exposes the game over HTTP: JSON actions, a live event
// stream (SSE), CORS for split frontend hosting, and the static frontend.
package server

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"time"

	"gamenightroom/internal/game"
)

const maxBodyBytes = 16 * 1024

// Options configures the HTTP handler.
type Options struct {
	Store          *game.Store
	Frontend       fs.FS    // the files to serve; nil to serve the API only
	AllowedOrigins []string // origins allowed to call the API cross-site; "*" for any
	// LANURL is how other devices on the local network reach this server
	// (e.g. http://192.168.1.20:8000). Pages opened on localhost use it for
	// join links and QR codes, since "localhost" means the phone itself.
	LANURL string
	// PingEvery is how often live streams are pinged; 0 means defaultPingEvery.
	PingEvery time.Duration
}

// New returns the complete HTTP handler.
func New(opt Options) http.Handler {
	s := &server{store: opt.Store, pingEvery: opt.PingEvery}
	if s.pingEvery <= 0 {
		s.pingEvery = defaultPingEvery
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/create", s.create)
	mux.HandleFunc("POST /api/join", s.join)
	mux.HandleFunc("POST /api/host", s.host)
	mux.HandleFunc("POST /api/player", s.player)
	mux.HandleFunc("GET /api/events", s.events)
	mux.HandleFunc("GET /api/info", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, game.M{"lanUrl": opt.LANURL})
	})
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, game.M{"ok": true, "rooms": s.store.Len()})
	})
	if opt.Frontend != nil {
		mux.Handle("GET /", frontend(opt.Frontend))
	}
	return withCORS(mux, opt.AllowedOrigins)
}

type server struct {
	store     *game.Store
	pingEvery time.Duration
}

func (s *server) create(w http.ResponseWriter, req *http.Request) {
	data, err := readBody(w, req)
	if err != nil {
		writeErr(w, err)
		return
	}
	create := s.store.Create
	if data["kind"] == game.KindScoreboard {
		create = s.store.CreateScoreboard
	}
	r, err := create()
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, game.M{"code": r.Code(), "hostToken": r.HostToken()})
}

func (s *server) join(w http.ResponseWriter, req *http.Request) {
	data, room, err := s.decode(w, req)
	if err != nil {
		writeErr(w, err)
		return
	}
	res, err := room.JoinFrom(data["name"], data["device"])
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *server) host(w http.ResponseWriter, req *http.Request) {
	data, room, err := s.decode(w, req)
	if err != nil {
		writeErr(w, err)
		return
	}
	token, _ := data["token"].(string)
	action, _ := data["action"].(string)
	if err := room.HostAction(token, action, data); err != nil {
		writeErr(w, err)
		return
	}
	if room.Closed() {
		s.store.Delete(room.Code())
	}
	writeJSON(w, http.StatusOK, game.M{"ok": true})
}

func (s *server) player(w http.ResponseWriter, req *http.Request) {
	data, err := readBody(w, req)
	if err != nil {
		writeErr(w, err)
		return
	}
	// Buzzes are ranked by this moment: before any waiting for locks, but once
	// the whole request is in, so sending half of it early gains nothing.
	arrived := time.Now()
	room, err := s.store.Get(data["code"])
	if err != nil {
		writeErr(w, err)
		return
	}
	token, _ := data["token"].(string)
	action, _ := data["action"].(string)
	if err := room.PlayerActionAt(arrived, token, action, data); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, game.M{"ok": true, "version": room.Version()})
}

// decode reads the JSON body and looks up the room named by its "code".
func (s *server) decode(w http.ResponseWriter, req *http.Request) (game.M, *game.Room, error) {
	data, err := readBody(w, req)
	if err != nil {
		return nil, nil, err
	}
	room, err := s.store.Get(data["code"])
	return data, room, err
}

// readBody decodes the (optional, size-limited) JSON request body.
func readBody(w http.ResponseWriter, req *http.Request) (game.M, error) {
	req.Body = http.MaxBytesReader(w, req.Body, maxBodyBytes)
	data := game.M{}
	if err := json.NewDecoder(req.Body).Decode(&data); err != nil && !errors.Is(err, io.EOF) {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return nil, &httpError{"Request too large", http.StatusRequestEntityTooLarge}
		}
		return nil, &httpError{"Invalid JSON", http.StatusBadRequest}
	}
	if data == nil {
		data = game.M{}
	}
	return data, nil
}

type httpError struct {
	msg    string
	status int
}

func (e *httpError) Error() string { return e.msg }

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, err error) {
	var he *httpError
	if errors.As(err, &he) {
		writeJSON(w, he.status, game.M{"error": he.msg})
		return
	}
	var ge *game.Error
	if errors.As(err, &ge) {
		status := http.StatusBadRequest
		switch ge.Kind {
		case game.KindForbidden:
			status = http.StatusForbidden
		case game.KindNotFound:
			status = http.StatusNotFound
		case game.KindUnavailable:
			status = http.StatusServiceUnavailable
		}
		writeJSON(w, status, game.M{"error": ge.Msg})
		return
	}
	writeJSON(w, http.StatusInternalServerError, game.M{"error": "Server error"})
}
