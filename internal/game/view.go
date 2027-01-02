package game

import "time"

// Watcher follows a room's state for one role. Create it with Room.Watch and
// always call Close (once) when done.
type Watcher struct {
	room *Room
	role string
	pid  string // set for RolePlayer
	last int
}

// Watch authorizes a watcher. Hosts need the host token and players their
// player token; displays need nothing. A player watcher marks them online.
func (r *Room) Watch(role, token string) (*Watcher, error) {
	w := &Watcher{room: r, role: role, last: -1}
	r.mu.Lock()
	defer r.mu.Unlock()
	switch role {
	case RoleHost:
		if !r.IsHost(token) {
			return nil, &Error{"unauthorized", KindForbidden}
		}
	case RolePlayer:
		pid := r.tokens[token]
		if pid == "" || token == "" {
			return nil, &Error{"unauthorized", KindForbidden}
		}
		w.pid = pid
		p := r.players[pid]
		p.conns++
		p.seen = time.Now()
		r.connChanged()
	case RoleDisplay:
	default:
		return nil, errBad("bad role")
	}
	r.watchers++
	return w, nil
}

// Close releases the watcher (a player is shown offline when no watchers remain).
func (w *Watcher) Close() {
	r := w.room
	r.mu.Lock()
	defer r.mu.Unlock()
	r.watchers--
	if p := r.players[w.pid]; p != nil {
		p.conns--
		r.connChanged()
	}
}

// Next returns the latest state if it changed since the previous call (nil
// otherwise), plus a channel that is closed on the next change.
func (w *Watcher) Next() (state M, wake <-chan struct{}) {
	r := w.room
	r.mu.Lock()
	defer r.mu.Unlock()
	version := r.version
	if w.role == RoleHost {
		version += r.connSeq
	}
	if version != w.last {
		state = r.view(w.role, w.pid)
		w.last = version
	}
	return state, r.changedCh
}

// SilentFor is how long a player's phone has given no sign of life: no tap, and
// no answer to the live stream's pings (the "pong" action). 0 for other roles.
func (w *Watcher) SilentFor() time.Duration {
	r := w.room
	r.mu.Lock()
	defer r.mu.Unlock()
	if p := r.players[w.pid]; p != nil {
		return time.Since(p.seen)
	}
	return 0
}

// view builds the state each role is allowed to see. Caller holds r.mu.
//
// Phones only get what they show. Every change goes to every phone, so a part
// that grows with the number of players would cost its square in traffic.
func (r *Room) view(role, pid string) M {
	if r.closed {
		return M{"ended": true, "reason": "closed"}
	}
	if role == RolePlayer && r.players[pid] == nil {
		return M{"ended": true, "reason": "kicked"}
	}

	if r.kind == KindScoreboard {
		return r.scoreboardView(role)
	}

	cur := r.currentBuzz()
	queue := []M{}
	for i, b := range r.buzzes {
		if role == RolePlayer && b.id != pid && b != cur {
			continue // a phone shows its own buzz and whoever is answering
		}
		queue = append(queue, M{
			"id":       b.id,
			"pos":      i + 1,
			"name":     r.players[b.id].name,
			"ms":       b.at.Sub(r.buzzes[0].at).Milliseconds(),
			"status":   nullable(b.status),
			"timedOut": b.timedOut,
			"steal":    r.isSteal(b.id),
			"points":   r.correctPoints(b.id), // what a correct answer is worth
		})
	}
	buzzer := M{
		"open": r.buzzOpen, "round": r.buzzRound, "queue": queue,
		"current": nil, "currentStatus": nil, "currentSteal": false, "timer": r.timerView(),
		// expert round ("hard" mode)
		"owner": nullable(r.owner), "ownerName": nil, "ownerPoints": r.ownerPoints, "stealPoints": r.stealPoints,
		"hardPenalty": r.hardPenalty, "wrongPenalty": r.wrongPenalty(),
	}
	if o := r.players[r.owner]; o != nil {
		buzzer["ownerName"] = o.name
	}
	if cur != nil {
		buzzer["current"] = cur.id
		buzzer["currentStatus"] = nullable(cur.status)
		buzzer["currentSteal"] = r.isSteal(cur.id)
	}

	counts := map[string]int{}
	for _, c := range r.choices() {
		counts[c] = 0
	}
	for _, c := range r.mcAnswers {
		counts[c]++
	}
	mc := M{
		"round":    r.mcRound,
		"started":  r.mcStarted,
		"choices":  r.choices(),
		"open":     r.mcOpen,
		"correct":  nullable(r.mcCorrect),
		"answered": len(r.mcAnswers),
		"total":    len(r.players),
		"oneShot":  r.mcOneShot,
		"timer":    r.mcTimerView(),
	}
	switch role {
	case RoleHost:
		answers := make(map[string]string, len(r.mcAnswers))
		for k, v := range r.mcAnswers {
			answers[k] = v
		}
		mc["answers"] = answers
		mc["counts"] = counts
	case RoleDisplay:
		if r.mcCorrect != "" {
			mc["counts"] = counts
		}
	case RolePlayer:
		mc["mine"] = nullable(r.mcAnswers[pid])
	}

	// Hidden scores: the presenter and phones get null instead of any score
	// (and no point log), so nobody can work out the standings. The final
	// results reveal them place by place.
	final := r.mode == "final"
	var revealed map[string]bool
	if final {
		revealed = r.finalRevealedIDs()
	}
	showScore := func(pid string) bool {
		switch {
		case role == RoleHost:
			return true
		case final:
			return revealed[pid]
		default:
			return !r.hideScores
		}
	}
	hide := r.hideScores && role != RoleHost

	// Phones get an empty list while they don't show it; "count" and their own
	// rank (below) cover the rest.
	players := []M{}
	if role != RolePlayer || r.phonesListPlayers() {
		for _, id := range r.order {
			p := r.players[id]
			e := M{"id": p.id, "name": p.name, "score": nil, "avatar": p.avatar.view()}
			if showScore(id) {
				e["score"] = p.score
			}
			if role == RoleHost {
				e["online"] = p.conns > 0
			}
			players = append(players, e)
		}
	}

	state := M{
		"code":       r.code,
		"kind":       r.kind,
		"mode":       r.mode,
		"points":     r.points,
		"penalty":    r.penalty,
		"players":    players,
		"count":      len(r.players),
		"buzzer":     buzzer,
		"mc":         mc,
		"lockin":     r.lockInView(role, pid),
		"hideScores": r.hideScores,
		"locked":     r.locked,
	}
	if final {
		state["final"] = r.finalView(role)
	}
	switch role {
	case RoleHost:
		state["log"] = r.logView("", maxLogEntries)
		state["banned"] = r.bannedView()
	case RoleDisplay:
		if hide || final {
			state["log"] = []M{}
		} else {
			state["log"] = r.logView("", displayLogEntries)
		}
	case RolePlayer:
		me := r.players[pid]
		v := M{"id": pid, "name": me.name, "score": nil, "rank": nil, "avatar": me.avatar.view()}
		if showScore(pid) {
			v["score"], v["rank"] = me.score, r.rank(me)
		}
		state["version"] = r.version // see Room.Version
		state["me"] = v
	}
	return state
}

// rank is p's place in the standings; equal scores share one.
func (r *Room) rank(p *player) int {
	n := 1
	for _, o := range r.players {
		if o.score > p.score {
			n++
		}
	}
	return n
}
