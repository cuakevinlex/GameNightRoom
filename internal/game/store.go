package game

import (
	"context"
	"strings"
	"sync"
	"time"
)

// defaultMaxRooms is far more than any game night needs. Anyone who can reach
// the server can open a room, so without a limit a flood of requests could use
// up its memory, or every code there is (24^4 = 331,776).
const defaultMaxRooms = 5000

// Store is the in-memory registry of rooms.
//
// Lock order: never hold a Room's lock while taking the Store's lock.
type Store struct {
	mu       sync.Mutex
	rooms    map[string]*Room
	maxRooms int
	ttl      time.Duration
	dirty    chan struct{} // a room changed since the last save (see persist.go)
}

// NewStore returns a Store whose rooms expire after ttl without activity.
func NewStore(ttl time.Duration) *Store {
	return &Store{rooms: map[string]*Room{}, maxRooms: defaultMaxRooms, ttl: ttl, dirty: make(chan struct{}, 1)}
}

// Create makes a room with a fresh, unused code. The room starts in the
// lobby until the host starts the game. It fails if the server is full.
func (s *Store) Create() (*Room, error) { return s.create(KindGame) }

// CreateScoreboard makes a scoreboard-only room: the host types in team names
// and points per round, and nobody joins on a phone.
func (s *Store) CreateScoreboard() (*Room, error) { return s.create(KindScoreboard) }

func (s *Store) create(kind string) (*Room, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.rooms) >= s.maxRooms && !s.dropUnused() {
		return nil, &Error{"The server is full - please try again later", KindUnavailable}
	}
	code := randomCode()
	for s.rooms[code] != nil { // rare: maxRooms leaves most codes free
		code = randomCode()
	}
	r := newRoom(code)
	if kind == KindScoreboard {
		r.makeScoreboard()
	}
	r.onChange = s.markDirty
	s.rooms[code] = r
	s.markDirty()
	return r, nil
}

// dropUnused makes space in a full store by ending the longest-idle room that
// nobody has joined and nobody has open, so a flood of empty rooms can't keep
// real hosts out. Caller holds s.mu.
func (s *Store) dropUnused() bool {
	var oldest *Room
	var since time.Time
	for _, r := range s.rooms {
		r.mu.Lock()
		unused, touched := len(r.players) == 0 && r.watchers == 0, r.touched
		r.mu.Unlock()
		if unused && (oldest == nil || touched.Before(since)) {
			oldest, since = r, touched
		}
	}
	if oldest == nil {
		return false
	}
	delete(s.rooms, oldest.code)
	oldest.close()
	return true
}

// Get finds an open room by code (case-insensitive).
func (s *Store) Get(code any) (*Room, error) {
	c := strings.ToUpper(CleanText(code, 10))
	s.mu.Lock()
	r := s.rooms[c]
	s.mu.Unlock()
	if r == nil || r.Closed() {
		return nil, &Error{"Room not found - check the code", KindNotFound}
	}
	return r, nil
}

// Delete removes a room and ends it for everyone watching.
func (s *Store) Delete(code string) {
	s.mu.Lock()
	r := s.rooms[code]
	delete(s.rooms, code)
	s.mu.Unlock()
	if r != nil {
		r.close()
		s.markDirty()
	}
}

// Len is the number of rooms.
func (s *Store) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.rooms)
}

// RunJanitor removes idle rooms every interval until ctx is cancelled.
func (s *Store) RunJanitor(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		s.mu.Lock()
		all := make([]*Room, 0, len(s.rooms))
		for _, r := range s.rooms {
			all = append(all, r)
		}
		s.mu.Unlock()
		cutoff := time.Now().Add(-s.ttl)
		for _, r := range all {
			r.mu.Lock()
			stale := r.touched.Before(cutoff)
			r.mu.Unlock()
			if stale {
				s.Delete(r.code)
			}
		}
	}
}
