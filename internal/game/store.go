package game

import (
	"context"
	"strings"
	"sync"
	"time"
)

// Store is the in-memory registry of rooms.
//
// Lock order: never hold a Room's lock while taking the Store's lock.
type Store struct {
	mu    sync.Mutex
	rooms map[string]*Room
	ttl   time.Duration
	dirty chan struct{} // a room changed since the last save (see persist.go)
}

// NewStore returns a Store whose rooms expire after ttl without activity.
func NewStore(ttl time.Duration) *Store {
	return &Store{rooms: map[string]*Room{}, ttl: ttl, dirty: make(chan struct{}, 1)}
}

// Create makes a room with a fresh, unused code. The room starts in the
// lobby until the host starts the game.
func (s *Store) Create() *Room { return s.create(KindGame) }

// CreateScoreboard makes a scoreboard-only room: the host types in team names
// and points per round, and nobody joins on a phone.
func (s *Store) CreateScoreboard() *Room { return s.create(KindScoreboard) }

func (s *Store) create(kind string) *Room {
	s.mu.Lock()
	defer s.mu.Unlock()
	for {
		code := randomCode()
		if _, taken := s.rooms[code]; !taken {
			r := newRoom(code)
			if kind == KindScoreboard {
				r.makeScoreboard()
			}
			r.onChange = s.markDirty
			s.rooms[code] = r
			s.markDirty()
			return r
		}
	}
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
