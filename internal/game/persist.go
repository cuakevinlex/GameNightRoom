package game

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// Saving rooms to a JSON file, so a restart (or a crash) doesn't lose the game.
//
// Everything that lasts is saved: players and their tokens (so phones and the
// host page reconnect on their own), scores, avatars, the point log, settings,
// bans, the mode and scoreboard rounds. A question in progress is not: after a
// restart the buzzer queue is empty, a multiple-choice question has to be
// started again, and a lock-in countdown has stopped.
//
// The file holds the room secrets (host and player tokens), so it belongs on
// the machine running the server and nowhere else.

// stateVersion is written to the file; bump it if the format changes in a way
// old files can't be read.
const stateVersion = 1

type stateFile struct {
	Version int         `json:"version"`
	SavedAt time.Time   `json:"savedAt"`
	Rooms   []roomState `json:"rooms"`
}

type roomState struct {
	Code      string    `json:"code"`
	Kind      string    `json:"kind"`
	HostToken string    `json:"hostToken"`
	Touched   time.Time `json:"touched"`

	Players []playerState `json:"players"` // in join order

	Mode          string `json:"mode"`
	Points        int    `json:"points"`
	Penalty       int    `json:"penalty"`
	BuzzRound     int    `json:"buzzRound"`
	BuzzOpen      bool   `json:"buzzOpen"`
	Owner         string `json:"owner"`
	OwnerPoints   int    `json:"ownerPoints"`
	StealPoints   int    `json:"stealPoints"`
	HardPenalty   int    `json:"hardPenalty"`
	AnswerSeconds int    `json:"answerSeconds"`
	AutoWrong     bool   `json:"autoWrong"`

	Banned        []banState `json:"banned"`
	BanSeq        int        `json:"banSeq"`
	Locked        bool       `json:"locked"`
	HideScores    bool       `json:"hideScores"`
	FinalRevealed []string   `json:"finalRevealed"` // player ids
	FinalDone     bool       `json:"finalDone"`

	PointLog []logState `json:"pointLog"`
	LogSeq   int        `json:"logSeq"`

	MCRound   int  `json:"mcRound"`
	MCChoices int  `json:"mcChoices"`
	MCOneShot bool `json:"mcOneShot"`

	LockInRound   int `json:"lockInRound"`
	LockInSeconds int `json:"lockInSeconds"`

	Rounds   []string               `json:"rounds"`
	CurRound int                    `json:"curRound"`
	Tally    map[string]map[int]int `json:"tally"`
	Screen   string                 `json:"screen"`
}

type playerState struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Token  string `json:"token"`
	Device string `json:"device"`
	Score  int    `json:"score"`
	Avatar M      `json:"avatar"`
}

type banState struct {
	ID     int    `json:"id"`
	Name   string `json:"name"`
	Device string `json:"device"`
}

type logState struct {
	ID       int       `json:"id"`
	At       time.Time `json:"at"`
	PlayerID string    `json:"playerId"`
	Name     string    `json:"name"`
	Delta    int       `json:"delta"`
	Total    int       `json:"total"`
	Reason   string    `json:"reason"`
	Undone   bool      `json:"undone"`
	UndoOf   int       `json:"undoOf"`
	Round    int       `json:"round"`
}

// snapshot copies what is worth saving. Caller holds r.mu.
func (r *Room) snapshot() roomState {
	s := roomState{
		Code: r.code, Kind: r.kind, HostToken: r.hostToken, Touched: r.touched,
		Mode: r.mode, Points: r.points, Penalty: r.penalty,
		BuzzRound: r.buzzRound, BuzzOpen: r.buzzOpen,
		Owner: r.owner, OwnerPoints: r.ownerPoints, StealPoints: r.stealPoints, HardPenalty: r.hardPenalty,
		AnswerSeconds: r.answerSeconds, AutoWrong: r.autoWrong,
		BanSeq: r.banSeq, Locked: r.locked, HideScores: r.hideScores, FinalDone: r.finalDone,
		LogSeq:  r.logSeq,
		MCRound: r.mcRound, MCChoices: r.mcChoices, MCOneShot: r.mcOneShot,
		LockInRound: r.liRound, LockInSeconds: r.liSeconds,
		Rounds: append([]string(nil), r.rounds...), CurRound: r.curRound, Screen: r.screen,
		Tally: make(map[string]map[int]int, len(r.tally)),
	}
	for _, id := range r.order {
		p := r.players[id]
		s.Players = append(s.Players, playerState{
			ID: p.id, Name: p.name, Token: p.token, Device: p.device, Score: p.score, Avatar: p.avatar.view(),
		})
		if r.finalShown[id] {
			s.FinalRevealed = append(s.FinalRevealed, id)
		}
	}
	for _, b := range r.banned {
		s.Banned = append(s.Banned, banState{ID: b.id, Name: b.name, Device: b.device})
	}
	for _, e := range r.pointLog {
		s.PointLog = append(s.PointLog, logState{
			ID: e.id, At: e.at, PlayerID: e.playerID, Name: e.name, Delta: e.delta,
			Total: e.total, Reason: e.reason, Undone: e.undone, UndoOf: e.undoOf, Round: e.round,
		})
	}
	for id, rounds := range r.tally {
		c := make(map[int]int, len(rounds))
		for k, v := range rounds {
			c[k] = v
		}
		s.Tally[id] = c
	}
	return s
}

// restoreRoom rebuilds a room from its saved state, with no question in
// progress. The file may have been edited by hand: a room that makes no sense is
// refused, and settings are kept within the limits the host's controls have.
func restoreRoom(s roomState) (*Room, error) {
	if s.Code == "" || s.HostToken == "" {
		return nil, errors.New("missing room code or host token")
	}
	r := newRoom(s.Code)
	r.hostToken = s.HostToken
	r.touched = s.Touched
	switch s.Kind {
	case KindGame:
		if !gameModes[s.Mode] {
			return nil, fmt.Errorf("unknown mode %q", s.Mode)
		}
		r.mode = s.Mode
	case KindScoreboard:
		r.makeScoreboard() // these have a single mode
	default:
		return nil, fmt.Errorf("unknown kind of room %q", s.Kind)
	}
	for _, ps := range s.Players {
		if ps.ID == "" || r.players[ps.ID] != nil {
			return nil, fmt.Errorf("missing or repeated player id %q", ps.ID)
		}
		a, err := parseAvatar(map[string]any(ps.Avatar))
		if err != nil {
			a = randomAvatar() // a look this version doesn't know: start them afresh
		}
		p := &player{id: ps.ID, name: ps.Name, token: ps.Token, device: ps.Device, score: ps.Score, avatar: a}
		r.players[p.id] = p
		r.order = append(r.order, p.id)
		if p.token != "" {
			r.tokens[p.token] = p.id
		}
	}

	// Scores are left as they are: a single change is limited to maxScore, but a
	// total can really be higher.
	points := func(n int) int { return min(max(n, 0), maxScore) }
	r.points, r.penalty = points(s.Points), points(s.Penalty)
	r.ownerPoints, r.stealPoints, r.hardPenalty = points(s.OwnerPoints), points(s.StealPoints), points(s.HardPenalty)
	if r.players[s.Owner] != nil {
		r.owner = s.Owner
	}
	r.answerSeconds = min(max(s.AnswerSeconds, 0), maxAnswerSeconds)
	r.autoWrong = s.AutoWrong
	r.locked, r.hideScores, r.finalDone = s.Locked, s.HideScores, s.FinalDone
	for _, id := range s.FinalRevealed {
		if r.players[id] != nil {
			r.finalShown[id] = true
		}
	}
	r.banSeq = s.BanSeq
	for _, b := range s.Banned {
		r.banSeq = max(r.banSeq, b.ID) // ids must never be handed out twice
		r.banned = append(r.banned, &ban{id: b.ID, name: b.Name, device: b.Device})
	}
	r.logSeq = s.LogSeq
	for _, e := range s.PointLog {
		r.logSeq = max(r.logSeq, e.ID)
		r.pointLog = append(r.pointLog, &logEntry{
			id: e.ID, at: e.At, playerID: e.PlayerID, name: e.Name, delta: e.Delta,
			total: e.Total, reason: e.Reason, undone: e.Undone, undoOf: e.UndoOf, round: e.Round,
		})
	}

	// A question in progress isn't saved: the buzzers start a fresh round
	// (open or locked as they were), multiple choice waits for the next
	// question, and lock in for the next countdown. The round counters carry
	// on so log entries keep counting up.
	r.buzzRound = s.BuzzRound
	r.resetBuzzer(s.BuzzOpen && r.kind == KindGame)
	r.mcRound = s.MCRound
	r.mcChoices = min(max(s.MCChoices, minChoices), maxChoices)
	r.mcOneShot = s.MCOneShot
	r.liRound = s.LockInRound
	r.liSeconds = min(max(s.LockInSeconds, minLockInSeconds), maxLockInSeconds)

	if r.kind == KindScoreboard {
		r.rounds = append([]string(nil), s.Rounds...)
		r.curRound = min(max(s.CurRound, -1), len(r.rounds)-1)
		if screens[s.Screen] {
			r.screen = s.Screen
		}
		for id, rounds := range s.Tally {
			if r.players[id] != nil {
				r.tally[id] = rounds
			}
		}
	}
	return r, nil
}

// --- the Store side ---------------------------------------------------------------

// markDirty asks the saver to write the file soon. It never blocks, so rooms
// can call it with their lock held.
func (s *Store) markDirty() {
	select {
	case s.dirty <- struct{}{}:
	default: // a save is already pending
	}
}

// Save writes every open room to path. It writes a temporary file and renames
// it over the old one, so a crash mid-write never leaves a half-written file.
func (s *Store) Save(path string) error {
	s.mu.Lock()
	rooms := make([]*Room, 0, len(s.rooms))
	for _, r := range s.rooms {
		rooms = append(rooms, r)
	}
	s.mu.Unlock()

	f := stateFile{Version: stateVersion, SavedAt: time.Now(), Rooms: []roomState{}}
	for _, r := range rooms {
		r.mu.Lock()
		if !r.closed {
			f.Rooms = append(f.Rooms, r.snapshot())
		}
		r.mu.Unlock()
	}
	sort.Slice(f.Rooms, func(i, j int) bool { return f.Rooms[i].Code < f.Rooms[j].Code })
	data, err := json.MarshalIndent(f, "", " ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".rooms-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op once renamed
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return err
	}
	syncDir(filepath.Dir(path))
	return nil
}

// syncDir makes a rename in dir survive a power cut: syncing a file doesn't
// cover its name. It's best effort, because not every system can sync a folder
// (Windows can't), and the save itself has already worked.
func syncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		d.Close()
	}
}

// Load restores the rooms saved in path and returns how many. A missing file
// is not an error (nothing saved yet). Rooms idle longer than the store's
// time-to-live are skipped, as the janitor would have removed them. If anything
// is wrong with the file, no room is added.
func (s *Store) Load(path string) (int, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	var f stateFile
	if err := json.Unmarshal(data, &f); err != nil {
		return 0, fmt.Errorf("%s: %w", path, err)
	}
	if f.Version != stateVersion {
		return 0, fmt.Errorf("%s: unknown version %d", path, f.Version)
	}
	cutoff := time.Now().Add(-s.ttl)
	var rooms []*Room
	for _, rs := range f.Rooms {
		if rs.Touched.Before(cutoff) {
			continue
		}
		r, err := restoreRoom(rs)
		if err != nil {
			return 0, fmt.Errorf("%s: room %s: %w", path, rs.Code, err)
		}
		rooms = append(rooms, r)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, r := range rooms {
		if s.rooms[r.code] != nil {
			continue
		}
		r.onChange = s.markDirty
		s.rooms[r.code] = r
		n++
	}
	return n, nil
}

// RunSaver saves to path whenever a room changes, at most once per interval,
// until ctx is cancelled; then it saves one last time. Errors go to logf.
func (s *Store) RunSaver(ctx context.Context, path string, interval time.Duration, logf func(string, ...any)) {
	save := func() {
		if err := s.Save(path); err != nil {
			logf("saving rooms to %s: %v", path, err)
		}
	}
	for {
		select {
		case <-ctx.Done():
			save()
			return
		case <-s.dirty:
		}
		save()
		select { // let changes pile up for a moment: one write covers them all
		case <-ctx.Done():
			save()
			return
		case <-time.After(interval):
		}
	}
}
