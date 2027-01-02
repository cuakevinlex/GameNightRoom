package game

import "time"

// "Lock in" mode is a countdown for questions answered off the app (trivia on
// paper, say). There's nothing to pick and no points: each contestant just taps
// "I'm done". The round ends when everyone has locked in, when time runs out,
// or when the host ends it, so nobody waits out the rest of the clock.

const (
	minLockInSeconds     = 15
	maxLockInSeconds     = 600
	defaultLockInSeconds = 60
)

// Why a lock-in round ended.
const (
	lockInAll  = "all"  // every contestant locked in
	lockInTime = "time" // the countdown ran out
	lockInHost = "host" // the host ended it
)

// Everything below expects r.mu to be held unless noted.

// startLockIn starts a fresh round: nobody locked in, the clock running.
func (r *Room) startLockIn() {
	r.liRound++
	r.liStarted = true
	r.liOpen = true
	r.liOpenAt = time.Now()
	r.liDone = map[string]bool{}
	r.liEnded = ""
}

// endLockIn closes a running round.
func (r *Room) endLockIn(why string) {
	if !r.liOpen {
		return
	}
	r.liOpen = false
	r.liEnded = why
}

// checkAllLockedIn ends the round once every contestant has locked in.
func (r *Room) checkAllLockedIn() {
	if !r.liOpen || len(r.players) == 0 {
		return
	}
	for id := range r.players {
		if !r.liDone[id] {
			return
		}
	}
	r.endLockIn(lockInAll)
}

// liDeadline reports when the running round's time runs out.
func (r *Room) liDeadline() (time.Time, bool) {
	if r.mode != "lockin" || !r.liOpen || r.liOpenAt.IsZero() {
		return time.Time{}, false
	}
	return r.liOpenAt.Add(time.Duration(r.liSeconds) * time.Second), true
}

// expireLockIn ends the round when time runs out. Runs on the timer's goroutine.
func (r *Room) expireLockIn(round int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	end, ok := r.liDeadline()
	if !ok || r.closed || r.liRound != round {
		return
	}
	if time.Now().Before(end) {
		r.scheduleExpiry()
		return
	}
	r.endLockIn(lockInTime)
	r.scheduleExpiry()
	r.changed()
}

// lockInView is the lock-in round as each role sees it. Who has locked in is
// no secret: the presenter shows it so the room knows who it's waiting for.
// Phones only show how many have, so they don't get the list.
func (r *Room) lockInView(role, pid string) M {
	done := make([]string, 0, len(r.liDone))
	for _, id := range r.order {
		if r.liDone[id] {
			done = append(done, id)
		}
	}
	t := M{"seconds": r.liSeconds, "seq": r.liRound, "remainingMs": nil}
	if end, ok := r.liDeadline(); ok {
		t["remainingMs"] = max(0, time.Until(end).Milliseconds())
	}
	v := M{
		"round":      r.liRound,
		"started":    r.liStarted,
		"open":       r.liOpen,
		"ended":      nullable(r.liEnded),
		"lockedIn":   len(done),
		"total":      len(r.players),
		"seconds":    r.liSeconds,
		"minSeconds": minLockInSeconds,
		"maxSeconds": maxLockInSeconds,
		"timer":      t,
	}
	if role == RolePlayer {
		v["mine"] = r.liDone[pid]
	} else {
		v["done"] = done
	}
	return v
}
