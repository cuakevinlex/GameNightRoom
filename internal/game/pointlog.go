package game

import (
	"fmt"
	"time"
)

// maxLogEntries caps the point log; the oldest entries are dropped first.
const maxLogEntries = 1000

// displayLogEntries is how many recent changes the presenter screen shows.
const displayLogEntries = 15

// logEntry is one score change: who, by how much, why, and their new total.
type logEntry struct {
	id       int
	at       time.Time
	playerID string
	name     string // kept so entries still read well after a player is removed
	delta    int
	total    int // the player's score right after this change
	reason   string
	undone   bool // the host reversed this change (the reversal is its own entry)
	undoOf   int  // for a reversal: the id of the entry it reversed
	round    int  // scoreboard rooms: the round it counts towards (1-based; 0 = none)

	// Multiple-choice points that a "Scores reset" wiped (see wipeScored).
	wipedBy  *logEntry   // the reset that wiped this change
	takeBack []*logEntry // on a reset: wiped changes to take back if the reset is undone
}

// addPoints changes a score and records it in the point log. Every score
// change goes through here. Zero changes (e.g. a 0 penalty) aren't logged.
// Caller holds r.mu.
func (r *Room) addPoints(p *player, delta int, reason string) *logEntry {
	return r.addPointsIn(p, delta, reason, r.curRound+1)
}

// addPointsIn is addPoints for a given round (scoreboard rooms; ignored otherwise).
func (r *Room) addPointsIn(p *player, delta int, reason string, round int) *logEntry {
	if delta == 0 {
		return nil
	}
	if r.kind != KindScoreboard {
		round = 0
	}
	p.score += delta
	if r.kind == KindScoreboard {
		if r.tally[p.id] == nil {
			r.tally[p.id] = map[int]int{}
		}
		r.tally[p.id][round] += delta
	}
	r.logSeq++
	e := &logEntry{id: r.logSeq, at: time.Now(), playerID: p.id, name: p.name, delta: delta, total: p.score, reason: reason, round: round}
	r.pointLog = append(r.pointLog, e)
	if len(r.pointLog) > maxLogEntries {
		r.pointLog = r.pointLog[len(r.pointLog)-maxLogEntries:]
	}
	return e
}

// undoPoints reverses a logged change (once) by adding the opposite change.
func (r *Room) undoPoints(entryID int) error {
	for _, e := range r.pointLog {
		if e.id != entryID {
			continue
		}
		if e.undone || e.undoOf != 0 {
			return errBad("That change can't be undone")
		}
		if r.players[e.playerID] == nil {
			return &Error{"That player has left", KindNotFound}
		}
		r.reverse(e)
		for _, w := range e.takeBack {
			r.reverse(w)
		}
		return nil
	}
	return &Error{"Log entry not found", KindNotFound}
}

// reverse takes a logged change back. It does nothing if that was already done
// or the player has left.
func (r *Room) reverse(e *logEntry) {
	p := r.players[e.playerID]
	if p == nil || e.undone {
		return
	}
	e.undone = true
	rev := r.addPointsIn(p, -e.delta, "Undo: "+e.reason, e.round)
	rev.undoOf = e.id
}

// wipeScored notes that a score reset (one entry per player, nil if they had 0)
// wiped the points of the last reveal. Correcting the letter then mustn't take
// them back again, unless the host undoes the reset.
func (r *Room) wipeScored(resets map[string]*logEntry) {
	kept := r.mcScored[:0]
	for _, e := range r.mcScored {
		if !e.wiped() {
			e.wipedBy = resets[e.playerID]
		}
		if e.wiped() {
			kept = append(kept, e)
		}
	}
	r.mcScored = kept
}

// wiped reports whether a reset that still stands has wiped this change.
func (e *logEntry) wiped() bool { return e.wipedBy != nil && !e.wipedBy.undone }

// takeBackScored takes back the points of the last reveal. Those wiped by a
// reset are gone already; undoing that reset takes them back instead.
func (r *Room) takeBackScored() {
	for _, e := range r.mcScored {
		if e.wiped() {
			e.wipedBy.takeBack = append(e.wipedBy.takeBack, e)
		} else {
			r.reverse(e)
		}
	}
}

// modeName labels buzzer-mode log entries.
func (r *Room) modeName() string {
	if r.mode == "hard" {
		return "Expert round"
	}
	return "Buzzer"
}

// correctReason describes a correct buzzer answer by pid.
func (r *Room) correctReason(pid string) string {
	switch {
	case r.mode != "hard" || r.owner == "":
		return r.modeName() + ": correct"
	case pid == r.owner:
		return "Expert round: correct (round owner)"
	default:
		return "Expert round: steal"
	}
}

func mcReason(round int, picked, correct string) string {
	if picked == correct {
		return fmt.Sprintf("Multiple choice Q%d: picked %s (correct)", round, picked)
	}
	return fmt.Sprintf("Multiple choice Q%d: picked %s (answer was %s)", round, picked, correct)
}

func (e *logEntry) view() M {
	v := M{
		"id": e.id, "at": e.at.UnixMilli(), "playerId": e.playerID, "name": e.name,
		"delta": e.delta, "total": e.total, "reason": e.reason, "undone": e.undone,
	}
	if e.undoOf != 0 {
		v["undoOf"] = e.undoOf
	}
	if e.round != 0 {
		v["round"] = e.round
	}
	return v
}

// logView lists entries newest first. With pid set, only that player's entries.
func (r *Room) logView(pid string, limit int) []M {
	out := []M{}
	for i := len(r.pointLog) - 1; i >= 0 && len(out) < limit; i-- {
		if e := r.pointLog[i]; pid == "" || e.playerID == pid {
			out = append(out, e.view())
		}
	}
	return out
}
