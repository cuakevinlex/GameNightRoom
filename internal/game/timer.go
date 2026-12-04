package game

import "time"

const (
	defaultAnswerSeconds = 10
	maxAnswerSeconds     = 600
)

// The answer timer (answerSeconds; 0 = off) is used two ways:
//
//   - Buzzer modes: whoever is currently answering (the earliest buzz not yet
//     marked wrong) gets answerSeconds. Their clock starts when they become the
//     answerer: when they buzz first, or when the host marks the person before
//     them wrong. With autoWrong on, running out of time counts as a wrong answer.
//   - Multiple choice: the countdown starts when answers open, and answers lock
//     automatically when it runs out.
//
// Everything here expects r.mu to be held unless noted.

// afterChange starts the clock for a new answerer and re-arms the auto-wrong timer.
func (r *Room) afterChange() {
	if cur := r.currentBuzz(); cur != nil && cur.status == "" && cur.turnStart.IsZero() {
		cur.turnStart = time.Now()
	}
	r.scheduleExpiry()
}

// deadline reports the current answerer and when their time runs out, if a timer applies.
func (r *Room) deadline() (*buzz, time.Time, bool) {
	cur := r.currentBuzz()
	if r.answerSeconds <= 0 || cur == nil || cur.status != "" || cur.turnStart.IsZero() {
		return nil, time.Time{}, false
	}
	return cur, cur.turnStart.Add(time.Duration(r.answerSeconds) * time.Second), true
}

func (r *Room) scheduleExpiry() {
	if r.expiry != nil {
		r.expiry.Stop()
		r.expiry = nil
	}
	if r.closed {
		return
	}
	if r.mode == "lockin" {
		if end, ok := r.liDeadline(); ok {
			round := r.liRound
			r.expiry = time.AfterFunc(time.Until(end), func() { r.expireLockIn(round) })
		}
		return
	}
	if r.mode == "mc" {
		if end, ok := r.mcDeadline(); ok {
			round, seq := r.mcRound, r.mcOpenSeq
			r.expiry = time.AfterFunc(time.Until(end), func() { r.expireMC(round, seq) })
		}
		return
	}
	cur, end, ok := r.deadline()
	if !ok || !r.autoWrong || r.closed || !r.buzzMode() {
		return
	}
	id, round := cur.id, r.buzzRound
	r.expiry = time.AfterFunc(time.Until(end), func() { r.expire(id, round) })
}

// expire runs on the timer's goroutine (takes r.mu itself). It re-checks
// everything, because the host may have judged or reset in the meantime.
func (r *Room) expire(id string, round int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	cur, end, ok := r.deadline()
	if !ok || !r.autoWrong || r.closed || !r.buzzMode() || r.buzzRound != round || cur.id != id {
		return
	}
	if time.Now().Before(end) { // the time limit was raised meanwhile
		r.scheduleExpiry()
		return
	}
	cur.status = "wrong"
	cur.timedOut = true
	if p := r.players[cur.id]; p != nil {
		r.addPoints(p, -r.wrongPenalty(), r.modeName()+": time's up")
	}
	r.afterChange()
	r.changed()
}

// timerView is the timer part of the buzzer state. remainingMs (rather than a
// clock time) lets clients count down correctly even if their clocks are off.
func (r *Room) timerView() M {
	t := M{"seconds": r.answerSeconds, "auto": r.autoWrong, "remainingMs": nil}
	if _, end, ok := r.deadline(); ok {
		t["remainingMs"] = max(0, time.Until(end).Milliseconds())
	}
	return t
}

// openMC opens multiple-choice answers and starts their countdown.
func (r *Room) openMC() {
	r.mcOpen = true
	r.mcOpenAt = time.Now()
	r.mcOpenSeq++
}

// mcDeadline reports when open multiple-choice answers lock, if the timer is on.
func (r *Room) mcDeadline() (time.Time, bool) {
	if r.mode != "mc" || !r.mcOpen || r.answerSeconds <= 0 || r.mcOpenAt.IsZero() {
		return time.Time{}, false
	}
	return r.mcOpenAt.Add(time.Duration(r.answerSeconds) * time.Second), true
}

// expireMC locks answers when time runs out. Runs on the timer's goroutine.
func (r *Room) expireMC(round, seq int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	end, ok := r.mcDeadline()
	if !ok || r.closed || r.mcRound != round || r.mcOpenSeq != seq {
		return
	}
	if time.Now().Before(end) { // the time limit was raised meanwhile
		r.scheduleExpiry()
		return
	}
	r.mcOpen = false
	r.scheduleExpiry()
	r.changed()
}

// mcTimerView is the multiple-choice countdown; seq changes on every (re)open.
func (r *Room) mcTimerView() M {
	t := M{"seconds": r.answerSeconds, "seq": r.mcOpenSeq, "remainingMs": nil}
	if end, ok := r.mcDeadline(); ok {
		t["remainingMs"] = max(0, time.Until(end).Milliseconds())
	}
	return t
}
