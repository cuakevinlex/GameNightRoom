package game

import (
	"fmt"
	"slices"
	"time"
)

// HostAction runs a host command. It fails unless token is the host token.
// After "endRoom" the room is closed; the caller should remove it from the Store.
func (r *Room) HostAction(token, action string, data M) error {
	if !r.IsHost(token) {
		return &Error{"Only the host can do that", KindForbidden}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	run := r.hostAction
	if r.kind == KindScoreboard {
		run = r.scoreboardAction
	}
	if err := run(action, data); err != nil {
		return err
	}
	r.afterChange()
	r.changed()
	return nil
}

func (r *Room) hostAction(action string, data M) error {
	if r.mode == "lobby" {
		switch action {
		case "setMode", "buzzReset", "buzzSetOpen", "buzzCorrect", "buzzWrong", "mcStart", "mcSetOpen", "mcReveal", "finalReveal", "lockInStart", "lockInEnd":
			return errBad("Start the game first")
		}
	}
	switch action {
	case "startGame":
		if r.mode != "lobby" {
			return errBad("The game has already started")
		}
		if len(r.players) == 0 {
			return errBad("Nobody has joined yet")
		}
		r.mode = "buzzer"
		r.resetBuzzer(true)
	case "setMode":
		mode, _ := data["mode"].(string)
		if !gameModes[mode] || mode == "lobby" {
			return errBad("Unknown mode")
		}
		if mode != r.mode {
			// A lock-in countdown doesn't carry on in the background.
			r.endLockIn(lockInHost)
			r.mode = mode
			if mode == "final" {
				r.finalShown = map[string]bool{} // the podium is announced afresh each time
				r.buzzOpen = false
			} else if r.buzzMode() {
				r.resetBuzzer(true)
			} else if r.mcOpen {
				r.openMC() // coming back to an open question: fresh countdown
			}
		}
	case "setOwner":
		id, _ := data["playerId"].(string)
		if id != "" && r.players[id] == nil {
			return &Error{"Player not found", KindNotFound}
		}
		if id != r.owner && r.mode == "hard" && r.buzzRoundLive() {
			return errBad("Reset the buzzers before changing the round owner")
		}
		r.owner = id
	case "setHardPoints":
		r.ownerPoints = toInt(data["ownerPoints"], r.ownerPoints, 0, maxScore)
		r.stealPoints = toInt(data["stealPoints"], r.stealPoints, 0, maxScore)
		r.hardPenalty = toInt(data["penalty"], r.hardPenalty, 0, maxScore)
	case "setLocked":
		r.locked = truthy(data["locked"])
	case "setHideScores":
		r.hideScores = truthy(data["hide"])
	case "finalReveal":
		if r.mode != "final" {
			return errBad("End the game first")
		}
		r.revealPlace(truthy(data["all"]))
	case "setPoints":
		r.points = toInt(data["points"], r.points, 0, maxScore)
		r.penalty = toInt(data["penalty"], r.penalty, 0, maxScore)
	case "adjustScore":
		p, err := r.player(data["playerId"])
		if err != nil {
			return err
		}
		r.addPoints(p, toInt(data["delta"], 0, -maxScore, maxScore), "Host adjustment")
	case "setScore":
		p, err := r.player(data["playerId"])
		if err != nil {
			return err
		}
		to := toInt(data["score"], p.score, -maxScore, maxScore)
		r.addPoints(p, to-p.score, fmt.Sprintf("Host set score to %d", to))
	case "setTimer":
		if r.questionLive() {
			return errBad("Can't change the timer during a question - reset or reveal first")
		}
		r.answerSeconds = toInt(data["seconds"], r.answerSeconds, 0, maxAnswerSeconds)
		if auto, ok := data["auto"].(bool); ok {
			r.autoWrong = auto
		}
	case "resetScores":
		for _, id := range r.order {
			p := r.players[id]
			r.addPoints(p, -p.score, "Scores reset")
		}
		r.mcScored = nil // those points are gone, so correcting the letter mustn't take them back again
	case "undoPoints":
		if err := r.undoPoints(toInt(data["entryId"], 0, 0, 1<<31-1)); err != nil {
			return err
		}
	case "kick":
		id, _ := data["playerId"].(string)
		if id != "" && id == r.owner && r.mode == "hard" && r.buzzRoundLive() {
			return errBad("Reset the buzzers before removing the round owner")
		}
		if p := r.players[id]; p != nil {
			r.banPlayer(p)
		}
		r.removePlayer(id)
		r.checkAllLockedIn() // they may have been the last one we were waiting for
	case "unban":
		if err := r.unban(toInt(data["banId"], 0, 0, 1<<31-1)); err != nil {
			return err
		}

	// buzzer mode
	case "buzzReset":
		r.resetBuzzer(true)
	case "buzzSetOpen":
		open := truthy(data["open"])
		// After a correct answer the round is over: opening starts a fresh one,
		// otherwise new buzzes would queue behind the judged answer forever.
		if cur := r.currentBuzz(); open && cur != nil && cur.status == "correct" {
			r.resetBuzzer(true)
		} else {
			r.buzzOpen = open
		}
	case "buzzCorrect", "buzzWrong":
		cur := r.currentBuzz()
		// The host names the player they are judging so a double-click
		// can't accidentally judge the next person in the queue.
		if cur == nil || cur.status != "" || cur.id != data["playerId"] {
			return errBad("That buzz was already judged")
		}
		if action == "buzzCorrect" {
			cur.status = "correct"
			r.addPoints(r.players[cur.id], r.correctPoints(cur.id), r.correctReason(cur.id))
			r.buzzOpen = false
		} else {
			cur.status = "wrong"
			r.addPoints(r.players[cur.id], -r.wrongPenalty(), r.modeName()+": wrong")
		}

	// multiple-choice mode
	case "mcStart":
		r.mcRound++
		r.mcStarted = true
		r.mcChoices = toInt(data["choices"], defaultChoices, minChoices, maxChoices)
		r.mcAnswers = map[string]string{}
		r.mcCorrect = ""
		r.mcScored = nil
		r.openMC()
	case "mcSetOpen":
		if r.mcStarted && r.mcCorrect == "" {
			if truthy(data["open"]) {
				r.openMC()
			} else {
				r.mcOpen = false
			}
		}
	case "mcSetOneShot":
		r.mcOneShot = truthy(data["oneShot"])
	case "mcReveal":
		correct, _ := data["correct"].(string)
		if !r.isChoice(correct) {
			return r.choiceError()
		}
		if !r.mcStarted || r.mcCorrect == correct {
			return errBad("Nothing to reveal")
		}
		// Revealed the wrong letter? Revealing the right one takes back the
		// points the first one gave, then scores the question again.
		for _, e := range r.mcScored {
			r.reverse(e)
		}
		r.mcScored = nil
		r.mcOpen = false
		r.mcCorrect = correct
		// Right answers score; wrong picks lose the wrong-answer penalty.
		// Not answering costs nothing.
		for _, pid := range r.order { // join order keeps the log tidy
			choice, answered := r.mcAnswers[pid]
			if !answered {
				continue
			}
			delta := r.points
			if choice != correct {
				delta = -r.penalty
			}
			if e := r.addPoints(r.players[pid], delta, mcReason(r.mcRound, choice, correct)); e != nil {
				r.mcScored = append(r.mcScored, e)
			}
		}
	// lock-in mode
	case "lockInSetSeconds":
		if r.liOpen {
			return errBad("Can't change the time while the countdown is running - end it first")
		}
		r.liSeconds = toInt(data["seconds"], r.liSeconds, minLockInSeconds, maxLockInSeconds)
	case "lockInStart":
		if r.mode != "lockin" {
			return errBad("Switch to Lock in mode first")
		}
		if len(r.players) == 0 {
			return errBad("Nobody is playing")
		}
		r.startLockIn()
	case "lockInEnd":
		if !r.liOpen {
			return errBad("The countdown isn't running")
		}
		r.endLockIn(lockInHost)

	case "endRoom":
		r.closed = true
	default:
		return errBad("Unknown action")
	}
	return nil
}

// PlayerAction runs a contestant command ("buzz", "answer", "lockIn", "avatar" or "pong") for the player owning token.
func (r *Room) PlayerAction(token, action string, data M) error {
	return r.PlayerActionAt(time.Now(), token, action, data)
}

// PlayerActionAt is PlayerAction for a command that arrived at the given time, which is what buzzes are ranked by.
func (r *Room) PlayerActionAt(arrived time.Time, token, action string, data M) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	pid, ok := r.tokens[token]
	if !ok || token == "" {
		return &Error{"You are not in this room", KindForbidden}
	}
	r.players[pid].seen = arrived
	switch action {
	case "pong":
		return nil // their page answering a ping: it only shows they're still there
	case "buzz":
		if !r.buzzMode() || !r.buzzOpen {
			return errBad("Buzzers are locked")
		}
		if r.mode == "hard" && r.owner == "" {
			return errBad("Waiting for the host to pick the round owner")
		}
		for _, b := range r.buzzes {
			if b.id == pid {
				return nil // already buzzed this round (a wrong answer locks you out until reset)
			}
		}
		// The expert round has a single buzzer: nobody can buzz while someone is
		// answering. A wrong answer frees it for everyone else.
		if cur := r.currentBuzz(); r.mode == "hard" && cur != nil && cur.status == "" {
			if !arrived.Before(cur.at) {
				return errBad("Too late — " + r.players[cur.id].name + " is answering")
			}
			// This buzz was first after all (see addBuzz), so it takes over.
			r.buzzes = slices.DeleteFunc(r.buzzes, func(b *buzz) bool { return b == cur })
		}
		r.addBuzz(pid, arrived)
	case "answer":
		choice, _ := data["choice"].(string)
		if !r.isChoice(choice) {
			return r.choiceError()
		}
		if r.mode != "mc" || !r.mcOpen {
			return errBad("Answers are locked")
		}
		if prev, answered := r.mcAnswers[pid]; answered && r.mcOneShot {
			if prev == choice {
				return nil
			}
			return errBad("Your answer is locked in")
		}
		r.mcAnswers[pid] = choice
	case "lockIn":
		if r.mode != "lockin" || !r.liOpen {
			return errBad("Time's up - wait for the next question")
		}
		// "done": false takes it back, until the round ends.
		done := true
		if d, ok := data["done"].(bool); ok {
			done = d
		}
		if done {
			r.liDone[pid] = true
			r.checkAllLockedIn()
		} else {
			delete(r.liDone, pid)
		}
	case "avatar":
		// Looks are picked in the waiting room (or during a break), not mid-question.
		if r.mode != "lobby" && r.mode != "break" {
			return errBad("You can change your look in the waiting room or during a break")
		}
		a, err := parseAvatar(data["avatar"])
		if err != nil {
			return err
		}
		r.players[pid].avatar = a
	default:
		return errBad("Unknown action")
	}
	r.afterChange()
	r.changedByPlayer()
	return nil
}

// addBuzz queues a buzz by when it arrived. Being first to get the room's lock
// doesn't mean being first to buzz: in a big room the wait for it can be longer
// than the gap between two people.
func (r *Room) addBuzz(pid string, arrived time.Time) {
	i := len(r.buzzes)
	for i > 0 && arrived.Before(r.buzzes[i-1].at) {
		i--
		r.buzzes[i].turnStart = time.Time{} // not their turn after all: the clock restarts when it is
	}
	r.buzzes = slices.Insert(r.buzzes, i, &buzz{id: pid, at: arrived})
}
