package game

// Watcher follows a room's state for one role. Create it with Room.Watch and
// always call Close when done.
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
	switch role {
	case RoleHost:
		if !r.IsHost(token) {
			return nil, &Error{"unauthorized", KindForbidden}
		}
	case RolePlayer:
		r.mu.Lock()
		defer r.mu.Unlock()
		pid := r.tokens[token]
		if pid == "" || token == "" {
			return nil, &Error{"unauthorized", KindForbidden}
		}
		w.pid = pid
		r.players[pid].conns++
		r.changed()
	case RoleDisplay:
	default:
		return nil, errBad("bad role")
	}
	return w, nil
}

// Close releases the watcher (a player is shown offline when no watchers remain).
func (w *Watcher) Close() {
	if w.pid == "" {
		return
	}
	r := w.room
	r.mu.Lock()
	defer r.mu.Unlock()
	if p := r.players[w.pid]; p != nil {
		p.conns--
		r.changed()
	}
}

// Next returns the latest state if it changed since the previous call (nil
// otherwise), plus a channel that is closed on the next change.
func (w *Watcher) Next() (state M, wake <-chan struct{}) {
	r := w.room
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.version != w.last {
		state = r.view(w.role, w.pid)
		w.last = r.version
	}
	return state, r.changedCh
}

// view builds the state each role is allowed to see. Caller holds r.mu.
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

	var queue []M
	if len(r.buzzes) > 0 {
		first := r.buzzes[0].at
		for _, b := range r.buzzes {
			queue = append(queue, M{
				"id":       b.id,
				"name":     r.players[b.id].name,
				"ms":       b.at.Sub(first).Milliseconds(),
				"status":   nullable(b.status),
				"timedOut": b.timedOut,
				"steal":    r.isSteal(b.id),
				"points":   r.correctPoints(b.id), // what a correct answer is worth
			})
		}
	}
	if queue == nil {
		queue = []M{}
	}
	buzzer := M{
		"open": r.buzzOpen, "round": r.buzzRound, "queue": queue,
		"current": nil, "currentStatus": nil, "currentSteal": false, "timer": r.timerView(),
		// expert round ("hard" mode)
		"owner": nullable(r.owner), "ownerPoints": r.ownerPoints, "stealPoints": r.stealPoints,
		"hardPenalty": r.hardPenalty, "wrongPenalty": r.wrongPenalty(),
	}
	if cur := r.currentBuzz(); cur != nil {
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
	players := make([]M, 0, len(r.order))
	for _, id := range r.order {
		p := r.players[id]
		var score any = p.score
		if !showScore(id) {
			score = nil
		}
		players = append(players, M{"id": p.id, "name": p.name, "score": score, "online": p.conns > 0, "avatar": p.avatar.view()})
	}

	state := M{
		"code":       r.code,
		"kind":       r.kind,
		"mode":       r.mode,
		"points":     r.points,
		"penalty":    r.penalty,
		"players":    players,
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
	}
	if role == RolePlayer {
		me := r.players[pid]
		var score any = me.score
		if !showScore(pid) {
			score = nil
		}
		state["me"] = M{"id": pid, "name": me.name, "score": score, "avatar": me.avatar.view()}
	}
	return state
}
