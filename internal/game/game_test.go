package game

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

// --- helpers -----------------------------------------------------------------

type tp struct{ id, token, name string }

// newGame makes a room with the given players joined and the game started
// (out of the lobby).
func newGame(t *testing.T, names ...string) (*Room, []tp) {
	t.Helper()
	r := newRoom("TEST")
	var ps []tp
	for _, n := range names {
		res, err := r.Join(n)
		if err != nil {
			t.Fatalf("join %q: %v", n, err)
		}
		ps = append(ps, tp{res["playerId"].(string), res["playerToken"].(string), n})
	}
	r.mu.Lock()
	r.mode = "buzzer"
	r.mu.Unlock()
	return r, ps
}

func mustCreate(t *testing.T, s *Store) *Room {
	t.Helper()
	r, err := s.Create()
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func mustCreateScoreboard(t *testing.T, s *Store) *Room {
	t.Helper()
	r, err := s.CreateScoreboard()
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func host(t *testing.T, r *Room, action string, data M) {
	t.Helper()
	if data == nil {
		data = M{}
	}
	if err := r.HostAction(r.HostToken(), action, data); err != nil {
		t.Fatalf("host %s %v: %v", action, data, err)
	}
}

func hostErr(r *Room, action string, data M) error {
	if data == nil {
		data = M{}
	}
	return r.HostAction(r.HostToken(), action, data)
}

func play(r *Room, p tp, action string, data M) error {
	if data == nil {
		data = M{}
	}
	return r.PlayerAction(p.token, action, data)
}

func mustPlay(t *testing.T, r *Room, p tp, action string, data M) {
	t.Helper()
	if err := play(r, p, action, data); err != nil {
		t.Fatalf("%s %s: %v", p.name, action, err)
	}
}

func view(r *Room, role, pid string) M {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.view(role, pid)
}

func score(r *Room, p tp) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.players[p.id].score
}

func buzzerState(r *Room) M { return view(r, RoleDisplay, "")["buzzer"].(M) }

func queue(r *Room) []M { return buzzerState(r)["queue"].([]M) }

func wantKind(t *testing.T, err error, kind Kind) {
	t.Helper()
	var ge *Error
	if !errors.As(err, &ge) || ge.Kind != kind {
		t.Fatalf("want error kind %v, got %v", kind, err)
	}
}

// --- joining & auth ----------------------------------------------------------

func TestKickedPlayerCantRejoin(t *testing.T) {
	r := newRoom("TEST")
	res, err := r.JoinFrom("Alice", "dev-1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.JoinFrom("Bob", "dev-2"); err != nil {
		t.Fatal(err)
	}
	host(t, r, "kick", M{"playerId": res["playerId"]})

	for _, c := range []struct{ name, device string }{
		{"Alice", "dev-9"},       // same name, other browser
		{" alice ", ""},          // same name, any case
		{"Totally New", "dev-1"}, // same browser, new name
	} {
		_, err := r.JoinFrom(c.name, c.device)
		var ge *Error
		if !errors.As(err, &ge) || ge.Kind != KindForbidden {
			t.Errorf("join %q from %q: got %v, want refused", c.name, c.device, err)
		}
	}
	if _, err := r.JoinFrom("Cara", "dev-3"); err != nil {
		t.Fatalf("someone else should still get in: %v", err)
	}

	r.mu.Lock()
	banned := r.view(RoleHost, "")["banned"].([]M)
	_, shown := r.view(RoleDisplay, "")["banned"]
	r.mu.Unlock()
	if len(banned) != 1 || banned[0]["name"] != "Alice" || shown {
		t.Fatalf("banned list: %v (on presenter: %v)", banned, shown)
	}
	host(t, r, "unban", M{"banId": banned[0]["id"]})
	if _, err := r.JoinFrom("Alice", "dev-1"); err != nil {
		t.Fatalf("allowed back but still refused: %v", err)
	}
	if err := hostErr(r, "unban", M{"banId": 99}); err == nil {
		t.Fatal("unknown ban accepted")
	}
}

func TestLockedRoom(t *testing.T) {
	r, ps := newGame(t, "Alice")
	host(t, r, "setLocked", M{"locked": true})
	if _, err := r.Join("Bob"); err == nil || !strings.Contains(err.Error(), "locked") {
		t.Fatalf("join into a locked room: %v", err)
	}
	// Someone already in can still reconnect and play.
	w, err := r.Watch(RolePlayer, ps[0].token)
	if err != nil {
		t.Fatalf("rejoin after lock: %v", err)
	}
	w.Close()
	if err := play(r, ps[0], "buzz", nil); err != nil {
		t.Fatalf("buzz after lock: %v", err)
	}
	r.mu.Lock()
	locked := r.view(RoleDisplay, "")["locked"]
	r.mu.Unlock()
	if locked != true {
		t.Fatal("locked flag missing from the state")
	}
	host(t, r, "setLocked", M{"locked": false})
	if _, err := r.Join("Bob"); err != nil {
		t.Fatalf("join after unlock: %v", err)
	}
}

func TestJoinValidation(t *testing.T) {
	r, _ := newGame(t, "Alice")
	if _, err := r.Join("   "); err == nil {
		t.Error("blank name accepted")
	}
	if _, err := r.Join("ALICE"); err == nil {
		t.Error("duplicate name (different case) accepted")
	}
	res, err := r.Join("  Bob   Smith  ")
	if err != nil {
		t.Fatal(err)
	}
	if res["name"] != "Bob Smith" {
		t.Errorf("name not cleaned: %q", res["name"])
	}
	long, _ := r.Join("ABCDEFGHIJKLMNOPQRSTUVWXYZ0123")
	if n := len([]rune(long["name"].(string))); n != maxNameLen {
		t.Errorf("long name kept %d runes, want %d", n, maxNameLen)
	}
}

func TestHostAndPlayerAuth(t *testing.T) {
	r, ps := newGame(t, "Alice")
	wantKind(t, r.HostAction("wrong", "resetScores", M{}), KindForbidden)
	wantKind(t, r.HostAction("", "resetScores", M{}), KindForbidden)
	wantKind(t, r.PlayerAction("nope", "buzz", M{}), KindForbidden)
	// a player token is not a host token
	wantKind(t, r.HostAction(ps[0].token, "resetScores", M{}), KindForbidden)
	if _, err := r.Watch(RoleHost, "wrong"); err == nil {
		t.Error("watching as host with a bad token was allowed")
	}
	if _, err := r.Watch("admin", ""); err == nil {
		t.Error("unknown role allowed")
	}
	if err := hostErr(r, "doMagic", nil); err == nil {
		t.Error("unknown host action accepted")
	}
}

// --- scores --------------------------------------------------------------------

func TestScoreControls(t *testing.T) {
	r, ps := newGame(t, "Alice", "Bob")
	a, b := ps[0], ps[1]
	host(t, r, "adjustScore", M{"playerId": a.id, "delta": 10})
	host(t, r, "adjustScore", M{"playerId": a.id, "delta": "-3"})
	host(t, r, "setScore", M{"playerId": b.id, "score": 42.4})
	if score(r, a) != 7 || score(r, b) != 42 {
		t.Fatalf("scores = %d, %d; want 7, 42", score(r, a), score(r, b))
	}
	wantKind(t, hostErr(r, "adjustScore", M{"playerId": "ghost", "delta": 1}), KindNotFound)
	host(t, r, "resetScores", nil)
	if score(r, a) != 0 || score(r, b) != 0 {
		t.Fatal("resetScores didn't zero scores")
	}
	host(t, r, "setPoints", M{"points": "999999999", "penalty": -5})
	if r.points != maxScore || r.penalty != 0 {
		t.Errorf("points/penalty not clamped: %d/%d", r.points, r.penalty)
	}
}

func TestKickRemovesEverywhere(t *testing.T) {
	r, ps := newGame(t, "Alice", "Bob")
	mustPlay(t, r, ps[0], "buzz", nil)
	host(t, r, "kick", M{"playerId": ps[0].id})
	if len(queue(r)) != 0 {
		t.Error("kicked player's buzz still queued")
	}
	if got := view(r, RolePlayer, ps[0].id); got["ended"] != true || got["reason"] != "kicked" {
		t.Errorf("kicked player's view = %v", got)
	}
	wantKind(t, play(r, ps[0], "buzz", nil), KindForbidden)
}

// --- buzzer mode ---------------------------------------------------------------

func TestBuzzerQueueAndJudging(t *testing.T) {
	r, ps := newGame(t, "Alice", "Bob", "Cara")
	a, b, c := ps[0], ps[1], ps[2]
	host(t, r, "setPoints", M{"points": 10, "penalty": 3})

	mustPlay(t, r, b, "buzz", nil)
	mustPlay(t, r, a, "buzz", nil)
	mustPlay(t, r, b, "buzz", nil) // double buzz is ignored
	q := queue(r)
	if len(q) != 2 || q[0]["id"] != b.id || q[1]["id"] != a.id {
		t.Fatalf("queue = %v", q)
	}
	if buzzerState(r)["current"] != b.id {
		t.Fatal("first buzz should be answering")
	}

	// Judging must name the current answerer (guards against double clicks).
	if err := hostErr(r, "buzzCorrect", M{"playerId": a.id}); err == nil {
		t.Fatal("judged someone who isn't answering")
	}
	host(t, r, "buzzWrong", M{"playerId": b.id})
	if score(r, b) != -3 || buzzerState(r)["current"] != a.id {
		t.Fatalf("after wrong: bob=%d current=%v", score(r, b), buzzerState(r)["current"])
	}
	if err := hostErr(r, "buzzWrong", M{"playerId": b.id}); err == nil {
		t.Fatal("judged the same buzz twice")
	}
	host(t, r, "buzzCorrect", M{"playerId": a.id})
	if score(r, a) != 10 || buzzerState(r)["open"] != false {
		t.Fatal("correct answer should score and lock the buzzers")
	}
	if err := play(r, c, "buzz", nil); err == nil {
		t.Fatal("buzz accepted while locked")
	}
	host(t, r, "buzzReset", nil)
	if len(queue(r)) != 0 || buzzerState(r)["open"] != true {
		t.Fatal("reset should clear the queue and open the buzzers")
	}
	host(t, r, "buzzSetOpen", M{"open": false})
	if err := play(r, c, "buzz", nil); err == nil {
		t.Fatal("buzz accepted while locked by host")
	}
}

// Buzzes rank by when they arrived, even if a later one is handled first.
func TestBuzzesRankByArrival(t *testing.T) {
	r, ps := newGame(t, "Alice", "Bob", "Cara")
	host(t, r, "setTimer", M{"seconds": 10})
	t0 := time.Now()
	buzz := func(p tp, ms time.Duration) {
		t.Helper()
		if err := r.PlayerActionAt(t0.Add(ms*time.Millisecond), p.token, "buzz", nil); err != nil {
			t.Fatal(err)
		}
	}
	buzz(ps[1], 5)
	r.mu.Lock()
	r.buzzes[0].turnStart = time.Now().Add(-8 * time.Second) // Bob has been "answering" for a while
	r.mu.Unlock()
	buzz(ps[2], 9)
	buzz(ps[0], 2) // Alice was first, but had to wait for the room's lock

	q := queue(r)
	for i, want := range []struct {
		id string
		ms int64
	}{{ps[0].id, 0}, {ps[1].id, 3}, {ps[2].id, 7}} {
		if q[i]["id"] != want.id || q[i]["ms"] != want.ms || q[i]["pos"] != i+1 {
			t.Fatalf("queue = %v", q)
		}
	}
	if cur := buzzerState(r)["current"]; cur != ps[0].id {
		t.Fatalf("answering: %v, want Alice", cur)
	}
	// Bob gets his full time once it really is his turn.
	host(t, r, "buzzWrong", M{"playerId": ps[0].id})
	if left := buzzerState(r)["timer"].(M)["remainingMs"].(int64); left < 9000 {
		t.Fatalf("Bob has %d ms left, want the full 10 s", left)
	}

	// The expert round has a single buzzer, and it goes to whoever was first.
	host(t, r, "setMode", M{"mode": "hard"})
	host(t, r, "setOwner", M{"playerId": ps[2].id})
	t0 = time.Now()
	buzz(ps[1], 5)
	buzz(ps[0], 2)
	if err := r.PlayerActionAt(t0.Add(3*time.Millisecond), ps[2].token, "buzz", nil); err == nil {
		t.Fatal("Cara was later than Alice")
	}
	if q := queue(r); len(q) != 1 || q[0]["id"] != ps[0].id {
		t.Fatalf("expert round: queue = %v, want just Alice", q)
	}
	host(t, r, "buzzWrong", M{"playerId": ps[0].id})
	mustPlay(t, r, ps[1], "buzz", nil) // Bob isn't locked out by the turn he didn't get
}

func TestModeSwitching(t *testing.T) {
	r, ps := newGame(t, "Alice")
	mustPlay(t, r, ps[0], "buzz", nil)
	host(t, r, "setMode", M{"mode": "mc"})
	if err := play(r, ps[0], "buzz", nil); err == nil {
		t.Error("buzz accepted in multiple-choice mode")
	}
	host(t, r, "setMode", M{"mode": "buzzer"})
	if len(queue(r)) != 0 {
		t.Error("switching to a buzzer mode should start a fresh round")
	}
	if err := hostErr(r, "setMode", M{"mode": "karaoke"}); err == nil {
		t.Error("unknown mode accepted")
	}
}

// --- expert round -----------------------------------------------------------------

func TestHardQuizScoring(t *testing.T) {
	r, ps := newGame(t, "Owner", "Thief", "Other")
	o, th, ot := ps[0], ps[1], ps[2]
	host(t, r, "setMode", M{"mode": "hard"})
	host(t, r, "setOwner", M{"playerId": o.id})

	// owner answers correctly: +5
	mustPlay(t, r, o, "buzz", nil)
	if q := queue(r); q[0]["steal"] != false || q[0]["points"] != 5 {
		t.Fatalf("owner buzz = %v", q[0])
	}
	host(t, r, "buzzCorrect", M{"playerId": o.id})
	if score(r, o) != 5 {
		t.Fatalf("owner score = %d, want 5", score(r, o))
	}

	// someone else buzzes first: it's a steal worth +10
	host(t, r, "buzzReset", nil)
	mustPlay(t, r, th, "buzz", nil)
	if bs := buzzerState(r); bs["currentSteal"] != true || queue(r)[0]["points"] != 10 {
		t.Fatalf("steal not flagged: %v", bs)
	}
	host(t, r, "buzzCorrect", M{"playerId": th.id})
	if score(r, th) != 10 {
		t.Fatalf("thief score = %d, want 10", score(r, th))
	}

	// wrong answers cost the hard-quiz penalty (5), whoever answers
	host(t, r, "setPoints", M{"points": 10, "penalty": 0}) // plain-buzzer penalty must not apply
	host(t, r, "buzzReset", nil)
	mustPlay(t, r, o, "buzz", nil)
	host(t, r, "buzzWrong", M{"playerId": o.id})
	mustPlay(t, r, ot, "buzz", nil)
	host(t, r, "buzzWrong", M{"playerId": ot.id})
	if score(r, o) != 0 || score(r, ot) != -5 {
		t.Fatalf("after wrongs: owner=%d other=%d; want 0, -5", score(r, o), score(r, ot))
	}

	// configurable values
	host(t, r, "setHardPoints", M{"ownerPoints": 3, "stealPoints": "20", "penalty": 2})
	host(t, r, "buzzReset", nil)
	mustPlay(t, r, th, "buzz", nil)
	host(t, r, "buzzWrong", M{"playerId": th.id})
	mustPlay(t, r, o, "buzz", nil)
	host(t, r, "buzzCorrect", M{"playerId": o.id})
	if score(r, th) != 8 || score(r, o) != 3 {
		t.Fatalf("custom values: thief=%d owner=%d; want 8, 3", score(r, th), score(r, o))
	}
}

func TestHardQuizSingleBuzzer(t *testing.T) {
	r, ps := newGame(t, "Owner", "B", "C")
	o, b, c := ps[0], ps[1], ps[2]
	host(t, r, "setMode", M{"mode": "hard"})
	host(t, r, "setOwner", M{"playerId": o.id})

	mustPlay(t, r, o, "buzz", nil)
	if err := play(r, b, "buzz", nil); err == nil {
		t.Fatal("second buzz accepted while someone is answering")
	}
	host(t, r, "buzzWrong", M{"playerId": o.id})

	// the wrong player stays locked out; everyone else may buzz again
	mustPlay(t, r, o, "buzz", nil)
	if len(queue(r)) != 1 {
		t.Fatal("wrong player was allowed to buzz again before reset")
	}
	mustPlay(t, r, b, "buzz", nil)
	if err := play(r, c, "buzz", nil); err == nil {
		t.Fatal("buzz accepted while B is answering")
	}
	host(t, r, "buzzCorrect", M{"playerId": b.id})
	host(t, r, "buzzReset", nil)
	mustPlay(t, r, o, "buzz", nil) // reset lifts the lockout
}

func TestHardQuizOwnerEdgeCases(t *testing.T) {
	r, ps := newGame(t, "A", "B")
	host(t, r, "setMode", M{"mode": "hard"})
	wantKind(t, hostErr(r, "setOwner", M{"playerId": "ghost"}), KindNotFound)

	// no owner: nobody can buzz
	host(t, r, "setPoints", M{"points": 7, "penalty": 0})
	if err := play(r, ps[1], "buzz", nil); err == nil || !strings.Contains(err.Error(), "round owner") {
		t.Fatalf("buzz without an owner: %v", err)
	}
	host(t, r, "setOwner", M{"playerId": ps[0].id})
	mustPlay(t, r, ps[1], "buzz", nil)
	host(t, r, "buzzReset", nil)

	// kicking the owner clears ownership, which locks the buzzers again
	host(t, r, "kick", M{"playerId": ps[0].id})
	if buzzerState(r)["owner"] != nil {
		t.Fatal("owner not cleared after kick")
	}
	if err := play(r, ps[1], "buzz", nil); err == nil {
		t.Fatal("buzz accepted after the owner left")
	}

	// plain buzzer mode ignores ownership
	host(t, r, "setOwner", M{"playerId": ps[1].id})
	host(t, r, "setMode", M{"mode": "buzzer"})
	_, _ = r.Join("C")
	mustPlay(t, r, ps[1], "buzz", nil)
	if q := queue(r); q[0]["steal"] != false || q[0]["points"] != 7 {
		t.Fatalf("buzzer mode buzz = %v", q[0])
	}
}

// --- answer timer ---------------------------------------------------------------

func TestTimerView(t *testing.T) {
	r, ps := newGame(t, "A")
	tv := buzzerState(r)["timer"].(M)
	if tv["seconds"] != defaultAnswerSeconds || tv["remainingMs"] != nil {
		t.Fatalf("idle timer = %v", tv)
	}
	mustPlay(t, r, ps[0], "buzz", nil)
	rem := buzzerState(r)["timer"].(M)["remainingMs"].(int64)
	if rem <= 0 || rem > int64(defaultAnswerSeconds*1000) {
		t.Fatalf("remainingMs = %d", rem)
	}
	host(t, r, "buzzCorrect", M{"playerId": ps[0].id})
	if buzzerState(r)["timer"].(M)["remainingMs"] != nil {
		t.Fatal("timer should stop once the answer is judged")
	}
	host(t, r, "setTimer", M{"seconds": 9999})
	if r.answerSeconds != maxAnswerSeconds {
		t.Fatalf("seconds not clamped: %d", r.answerSeconds)
	}
	host(t, r, "setTimer", M{"seconds": 0})
	host(t, r, "buzzReset", nil)
	mustPlay(t, r, ps[0], "buzz", nil)
	if buzzerState(r)["timer"].(M)["remainingMs"] != nil {
		t.Fatal("0 seconds should turn the timer off")
	}
}

// waitFor blocks until cond holds (checked on every room change) or fails after d.
func waitFor(t *testing.T, r *Room, d time.Duration, cond func() bool) {
	t.Helper()
	w, _ := r.Watch(RoleDisplay, "")
	defer w.Close()
	deadline := time.After(d)
	for {
		_, wake := w.Next()
		if cond() {
			return
		}
		select {
		case <-wake:
		case <-deadline:
			t.Fatal("timed out waiting for condition")
		}
	}
}

func TestTimerAutoWrongPassesToNext(t *testing.T) {
	r, ps := newGame(t, "A", "B")
	host(t, r, "setPoints", M{"points": 10, "penalty": 4})
	host(t, r, "setTimer", M{"seconds": 1, "auto": true})
	mustPlay(t, r, ps[0], "buzz", nil)
	mustPlay(t, r, ps[1], "buzz", nil)

	waitFor(t, r, 3*time.Second, func() bool { return queue(r)[0]["status"] == "wrong" })
	q := queue(r)
	if q[0]["timedOut"] != true || score(r, ps[0]) != -4 {
		t.Fatalf("time-out not applied: %v score=%d", q[0], score(r, ps[0]))
	}
	bs := buzzerState(r)
	if bs["current"] != ps[1].id || bs["timer"].(M)["remainingMs"].(int64) < 500 {
		t.Fatalf("next answerer should get a fresh clock: %v", bs)
	}
}

func TestResetCancelsAutoWrong(t *testing.T) {
	r, ps := newGame(t, "A")
	host(t, r, "setPoints", M{"points": 10, "penalty": 4})
	host(t, r, "setTimer", M{"seconds": 1, "auto": true})
	mustPlay(t, r, ps[0], "buzz", nil)
	host(t, r, "buzzReset", nil)
	time.Sleep(1300 * time.Millisecond)
	if score(r, ps[0]) != 0 {
		t.Fatal("auto-wrong fired after reset")
	}
}

func TestTimerWithoutAutoWrongDoesNotJudge(t *testing.T) {
	r, ps := newGame(t, "A")
	host(t, r, "setTimer", M{"seconds": 1, "auto": false})
	mustPlay(t, r, ps[0], "buzz", nil)
	time.Sleep(1300 * time.Millisecond)
	bs := buzzerState(r)
	if bs["currentStatus"] != nil || bs["timer"].(M)["remainingMs"].(int64) != 0 {
		t.Fatalf("without auto-wrong the host judges; got %v", bs)
	}
}

// --- multiple choice -------------------------------------------------------------

func TestMultipleChoice(t *testing.T) {
	r, ps := newGame(t, "A", "B", "C")
	a, b, c := ps[0], ps[1], ps[2]
	host(t, r, "setMode", M{"mode": "mc"})
	if err := play(r, a, "answer", M{"choice": "A"}); err == nil {
		t.Fatal("answer accepted before a question started")
	}
	host(t, r, "mcStart", M{"choices": 6})
	mc := view(r, RoleDisplay, "")["mc"].(M)
	if !reflect.DeepEqual(mc["choices"], []string{"A", "B", "C", "D", "E", "F"}) {
		t.Fatalf("choices = %v", mc["choices"])
	}
	if err := play(r, a, "answer", M{"choice": "G"}); err == nil {
		t.Fatal("letter outside A-F accepted")
	}
	mustPlay(t, r, a, "answer", M{"choice": "B"})
	mustPlay(t, r, a, "answer", M{"choice": "F"}) // change of mind
	mustPlay(t, r, b, "answer", M{"choice": "F"})
	mustPlay(t, r, c, "answer", M{"choice": "A"})

	// who sees what before the reveal
	if _, ok := view(r, RoleDisplay, "")["mc"].(M)["counts"]; ok {
		t.Error("presenter sees answer counts before the reveal")
	}
	if got := view(r, RolePlayer, a.id)["mc"].(M)["mine"]; got != "F" {
		t.Errorf("player's own answer = %v", got)
	}
	if _, ok := view(r, RolePlayer, a.id)["mc"].(M)["answers"]; ok {
		t.Error("player can see everyone's answers")
	}
	hm := view(r, RoleHost, "")["mc"].(M)
	if hm["counts"].(map[string]int)["F"] != 2 || hm["answered"] != 3 {
		t.Errorf("host counts = %v", hm["counts"])
	}

	host(t, r, "mcSetOpen", M{"open": false})
	if err := play(r, c, "answer", M{"choice": "F"}); err == nil {
		t.Fatal("answer accepted while locked")
	}
	if err := hostErr(r, "mcReveal", M{"choice": "Z", "correct": "G"}); err == nil {
		t.Fatal("revealed a letter outside the question")
	}
	host(t, r, "mcReveal", M{"correct": "F"})
	// right picks +10; a wrong pick costs the wrong-answer penalty (default 5)
	if score(r, a) != 10 || score(r, b) != 10 || score(r, c) != -5 {
		t.Fatalf("scores after reveal = %d %d %d", score(r, a), score(r, b), score(r, c))
	}
	if err := hostErr(r, "mcReveal", M{"correct": "F"}); err == nil {
		t.Fatal("revealed twice (would double-award)")
	}
	if _, ok := view(r, RoleDisplay, "")["mc"].(M)["counts"]; !ok {
		t.Error("presenter should see counts after the reveal")
	}

	// the next question resets answers
	host(t, r, "mcStart", M{"choices": 2})
	mc = view(r, RoleHost, "")["mc"].(M)
	if mc["answered"] != 0 || len(mc["choices"].([]string)) != 2 {
		t.Fatalf("next question = %v", mc)
	}
}

func TestChoiceCountIsClamped(t *testing.T) {
	r, _ := newGame(t)
	for in, want := range map[any]int{1: 2, 99: 7, "5": 5, "junk": defaultChoices, nil: defaultChoices} {
		host(t, r, "mcStart", M{"choices": in})
		if got := len(view(r, RoleHost, "")["mc"].(M)["choices"].([]string)); got != want {
			t.Errorf("choices %v -> %d letters, want %d", in, got, want)
		}
	}
}

// --- live watching -----------------------------------------------------------------

func TestWatcherOnlineStatusAndWakeups(t *testing.T) {
	r, ps := newGame(t, "A")
	online := func() bool { return view(r, RoleHost, "")["players"].([]M)[0]["online"].(bool) }
	if online() {
		t.Fatal("online before connecting")
	}
	w, err := r.Watch(RolePlayer, ps[0].token)
	if err != nil {
		t.Fatal(err)
	}
	if !online() {
		t.Fatal("not online while watching")
	}
	state, wake := w.Next()
	if state == nil || state["me"].(M)["name"] != "A" {
		t.Fatalf("first Next = %v", state)
	}
	if again, _ := w.Next(); again != nil {
		t.Fatal("Next returned state again without a change")
	}
	host(t, r, "adjustScore", M{"playerId": ps[0].id, "delta": 1})
	select {
	case <-wake:
	case <-time.After(time.Second):
		t.Fatal("change didn't wake the watcher")
	}
	if s, _ := w.Next(); s == nil || s["me"].(M)["score"] != 1 {
		t.Fatalf("updated state = %v", s)
	}
	w.Close()
	if online() {
		t.Fatal("still online after the watcher closed")
	}
}

// Everyone answering at once reaches the screens as a few updates, not one each.
func TestBurstsAreMerged(t *testing.T) {
	names := make([]string, 30)
	for i := range names {
		names[i] = fmt.Sprintf("P%d", i)
	}
	r, ps := newGame(t, names...)
	host(t, r, "setMode", M{"mode": "mc"})
	host(t, r, "mcStart", nil)
	w, err := r.Watch(RoleDisplay, "")
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	_, wake := w.Next()

	start := time.Now()
	go func() {
		for _, p := range ps {
			_ = play(r, p, "answer", M{"choice": "A"})
			time.Sleep(time.Millisecond)
		}
	}()
	updates, answered := 0, 0
	for answered < len(ps) {
		select {
		case <-wake:
		case <-time.After(3 * time.Second):
			t.Fatalf("only saw %d answers", answered)
		}
		var st M
		if st, wake = w.Next(); st != nil {
			updates++
			answered = st["mc"].(M)["answered"].(int)
		}
	}
	if most := int(time.Since(start)/minUpdateGap) + 2; updates > most {
		t.Fatalf("%d updates for one burst, want at most %d", updates, most)
	}

	// What the host does is never held back, not even during a burst.
	mustPlay(t, r, ps[0], "answer", M{"choice": "B"})
	mustPlay(t, r, ps[1], "answer", M{"choice": "B"})
	_, wake = w.Next()
	host(t, r, "mcSetOpen", M{"open": false})
	select {
	case <-wake:
	default:
		t.Fatal("the host's change was held back")
	}
}

// Connecting and dropping only concerns the host's page, and there's nothing to save.
func TestConnectingIsNotSaved(t *testing.T) {
	s := NewStore(time.Hour)
	r := mustCreate(t, s)
	ann := joinTP(t, r, "Ann")
	dirty := func() bool {
		select {
		case <-s.dirty:
			return true
		default:
			return false
		}
	}
	dirty() // creating and joining did mark it
	hostPage, _ := r.Watch(RoleHost, r.HostToken())
	tv, _ := r.Watch(RoleDisplay, "")
	hostPage.Next()
	tv.Next()

	phone, err := r.Watch(RolePlayer, ann.token)
	if err != nil {
		t.Fatal(err)
	}
	for _, online := range []bool{true, false} {
		if !online {
			phone.Close()
		}
		if dirty() {
			t.Fatalf("online=%v asked for a save", online)
		}
		st, _ := hostPage.Next()
		if st == nil || st["players"].([]M)[0]["online"] != online {
			t.Fatalf("host should see online=%v: %v", online, st)
		}
		if st, _ := tv.Next(); st != nil {
			t.Fatal("the presenter got an update about a connection")
		}
	}
	host(t, r, "startGame", nil)
	if !dirty() {
		t.Fatal("a real change should be saved")
	}
}

// A phone's update must not grow with the number of players, except where it
// shows them all.
func TestPhonesOnlyGetWhatTheyShow(t *testing.T) {
	phone := func(n int, mode string) (M, int) {
		names := make([]string, n)
		for i := range names {
			names[i] = fmt.Sprintf("Player %03d", i)
		}
		r, ps := newGame(t, names...)
		for i, p := range ps {
			host(t, r, "setScore", M{"playerId": p.id, "score": 100 + i})
			mustPlay(t, r, p, "buzz", nil)
		}
		if mode != "buzzer" {
			host(t, r, "setMode", M{"mode": mode})
		}
		if mode == "mc" {
			host(t, r, "mcStart", nil)
		}
		if mode == "lockin" {
			host(t, r, "lockInStart", nil)
			for _, p := range ps[1:] {
				mustPlay(t, r, p, "lockIn", nil)
			}
		}
		v := view(r, RolePlayer, ps[n-2].id)
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return v, len(b)
	}
	for _, mode := range []string{"buzzer", "hard", "mc", "lockin"} {
		_, small := phone(10, mode)
		v, big := phone(200, mode)
		if big > small+50 {
			t.Errorf("%s: %d bytes with 10 players, %d with 200", mode, small, big)
		}
		if len(v["players"].([]M)) != 0 || v["count"] != 200 || v["me"].(M)["rank"] != 2 {
			t.Errorf("%s: players %d, count %v, rank %v", mode, len(v["players"].([]M)), v["count"], v["me"].(M)["rank"])
		}
	}
	// In the queue a phone finds itself, at its real position, and the one answering.
	v, _ := phone(200, "buzzer")
	q := v["buzzer"].(M)["queue"].([]M)
	if len(q) != 2 || q[0]["pos"] != 1 || q[0]["id"] != v["buzzer"].(M)["current"] || q[1]["pos"] != 199 || q[1]["id"] != v["me"].(M)["id"] {
		t.Errorf("queue = %v", q)
	}
	// On a break it does show everyone.
	if v, _ := phone(20, "break"); len(v["players"].([]M)) != 20 || v["players"].([]M)[3]["score"] != 103 {
		t.Errorf("break: %v", v["players"])
	}
}

// --- store -------------------------------------------------------------------------

func TestStore(t *testing.T) {
	s := NewStore(time.Hour)
	seen := map[string]bool{}
	for i := 0; i < 200; i++ {
		r := mustCreate(t, s)
		if seen[r.Code()] || len(r.Code()) != codeLength {
			t.Fatalf("bad or duplicate code %q", r.Code())
		}
		seen[r.Code()] = true
	}
	r := mustCreate(t, s)
	got, err := s.Get("  " + string([]rune(r.Code())) + " ")
	if err != nil || got != r {
		t.Fatalf("Get by code failed: %v", err)
	}
	if _, err := s.Get(lower(r.Code())); err != nil {
		t.Fatal("codes should be case-insensitive")
	}
	wantKind(t, func() error { _, err := s.Get("ZZZZZ"); return err }(), KindNotFound)

	w, _ := r.Watch(RoleDisplay, "")
	s.Delete(r.Code())
	if st, _ := w.Next(); st["ended"] != true {
		t.Fatal("watchers should see the room end")
	}
	if _, err := s.Get(r.Code()); err == nil {
		t.Fatal("deleted room still found")
	}
}

// A flood of new rooms can't lock up the server, use up every code, or push out
// rooms that are in use.
func TestStoreLimit(t *testing.T) {
	s := NewStore(time.Hour)
	s.maxRooms = 3
	joined, watched, empty := mustCreate(t, s), mustCreate(t, s), mustCreate(t, s)
	joinTP(t, joined, "Ann")
	w, err := watched.Watch(RoleHost, watched.HostToken())
	if err != nil {
		t.Fatal(err)
	}

	fresh := mustCreate(t, s) // takes the place of the room nobody uses
	if _, err := s.Get(empty.Code()); err == nil || !empty.Closed() {
		t.Error("the unused room should have made way")
	}
	for _, r := range []*Room{joined, watched, fresh} {
		mustGet(t, s, r.Code())
	}

	joinTP(t, fresh, "Bob")
	_, err = s.Create() // now every room is in use
	wantKind(t, err, KindUnavailable)
	_, err = s.CreateScoreboard()
	wantKind(t, err, KindUnavailable)
	if s.Len() != 3 {
		t.Errorf("%d rooms, want 3", s.Len())
	}

	w.Close()
	mustCreateScoreboard(t, s)
	if s.Len() != 3 || !watched.Closed() {
		t.Error("a room that's no longer open anywhere should make way")
	}
}

func TestEndRoom(t *testing.T) {
	r, ps := newGame(t, "A")
	host(t, r, "endRoom", nil)
	if !r.Closed() {
		t.Fatal("room not closed")
	}
	if got := view(r, RolePlayer, ps[0].id); got["reason"] != "closed" {
		t.Fatalf("player view after end = %v", got)
	}
}

func TestJanitorRemovesIdleRooms(t *testing.T) {
	s := NewStore(50 * time.Millisecond)
	idle := mustCreate(t, s)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go s.RunJanitor(ctx, 20*time.Millisecond)

	busy := mustCreate(t, s)
	stop := time.After(300 * time.Millisecond)
	for done := false; !done; {
		select {
		case <-stop:
			done = true
		case <-time.After(10 * time.Millisecond):
			_ = busy.HostAction(busy.HostToken(), "resetScores", M{}) // keeps it active
		}
	}
	if _, err := s.Get(idle.Code()); err == nil {
		t.Error("idle room was not cleaned up")
	}
	if _, err := s.Get(busy.Code()); err != nil {
		t.Error("active room was cleaned up")
	}
}

func lower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 32
		}
	}
	return string(b)
}

func TestDefaultWrongAnswerPenalty(t *testing.T) {
	r, ps := newGame(t, "A")
	if r.penalty != 5 {
		t.Fatalf("default wrong-answer penalty = %d, want 5", r.penalty)
	}
	mustPlay(t, r, ps[0], "buzz", nil)
	host(t, r, "buzzWrong", M{"playerId": ps[0].id})
	if score(r, ps[0]) != -5 {
		t.Fatalf("wrong buzz = %d, want -5", score(r, ps[0]))
	}
}

func TestMultipleChoiceNoAnswerCostsNothing(t *testing.T) {
	r, ps := newGame(t, "Quiet", "Wrong")
	host(t, r, "setMode", M{"mode": "mc"})
	host(t, r, "mcStart", M{"choices": 3})
	mustPlay(t, r, ps[1], "answer", M{"choice": "C"})
	host(t, r, "mcReveal", M{"correct": "A"})
	if score(r, ps[0]) != 0 || score(r, ps[1]) != -5 {
		t.Fatalf("scores = %d, %d; want 0, -5", score(r, ps[0]), score(r, ps[1]))
	}
}

func TestMultipleChoiceTimerAutoLocks(t *testing.T) {
	r, ps := newGame(t, "A", "B")
	host(t, r, "setMode", M{"mode": "mc"})
	host(t, r, "setTimer", M{"seconds": 1})
	host(t, r, "mcStart", M{"choices": 4})
	mc := view(r, RoleDisplay, "")["mc"].(M)
	rem, _ := mc["timer"].(M)["remainingMs"].(int64)
	if rem <= 0 || rem > 1000 {
		t.Fatalf("countdown remainingMs = %v", mc["timer"])
	}
	mustPlay(t, r, ps[0], "answer", M{"choice": "B"})

	waitFor(t, r, 3*time.Second, func() bool { return view(r, RoleDisplay, "")["mc"].(M)["open"] == false })
	if err := play(r, ps[1], "answer", M{"choice": "B"}); err == nil {
		t.Fatal("answer accepted after time ran out")
	}
	if got := view(r, RoleDisplay, "")["mc"].(M)["timer"].(M)["remainingMs"]; got != nil {
		t.Fatalf("timer should stop once locked, got %v", got)
	}

	// Reopening restarts the countdown (and tells clients via a new seq).
	seq := view(r, RoleDisplay, "")["mc"].(M)["timer"].(M)["seq"]
	host(t, r, "mcSetOpen", M{"open": true})
	tv := view(r, RoleDisplay, "")["mc"].(M)["timer"].(M)
	if tv["seq"] == seq || tv["remainingMs"] == nil {
		t.Fatalf("reopen didn't restart the countdown: %v", tv)
	}
	mustPlay(t, r, ps[1], "answer", M{"choice": "C"})
	waitFor(t, r, 3*time.Second, func() bool { return view(r, RoleDisplay, "")["mc"].(M)["open"] == false })
}

func TestMultipleChoiceTimerOffNeverLocks(t *testing.T) {
	r, ps := newGame(t, "A")
	host(t, r, "setMode", M{"mode": "mc"})
	host(t, r, "setTimer", M{"seconds": 0})
	host(t, r, "mcStart", M{"choices": 4})
	if got := view(r, RoleDisplay, "")["mc"].(M)["timer"].(M)["remainingMs"]; got != nil {
		t.Fatalf("timer off but remainingMs = %v", got)
	}
	time.Sleep(200 * time.Millisecond)
	mustPlay(t, r, ps[0], "answer", M{"choice": "A"})
}

func TestMultipleChoiceLockAfterRevealOrModeSwitch(t *testing.T) {
	r, _ := newGame(t, "A")
	host(t, r, "setMode", M{"mode": "mc"})
	host(t, r, "setTimer", M{"seconds": 1})
	host(t, r, "mcStart", M{"choices": 4})
	host(t, r, "mcReveal", M{"correct": "A"})
	time.Sleep(1200 * time.Millisecond) // the pending auto-lock must not reopen or break anything
	if view(r, RoleDisplay, "")["mc"].(M)["open"] != false {
		t.Fatal("revealed question reopened")
	}
}

func TestMultipleChoiceOneAnswerOnly(t *testing.T) {
	r, ps := newGame(t, "A", "B")
	host(t, r, "setMode", M{"mode": "mc"})
	host(t, r, "mcSetOneShot", M{"oneShot": true})
	host(t, r, "mcStart", M{"choices": 4})
	if view(r, RolePlayer, ps[0].id)["mc"].(M)["oneShot"] != true {
		t.Fatal("players aren't told answers are one-shot")
	}
	mustPlay(t, r, ps[0], "answer", M{"choice": "B"})
	mustPlay(t, r, ps[0], "answer", M{"choice": "B"}) // same pick again is harmless
	if err := play(r, ps[0], "answer", M{"choice": "C"}); err == nil {
		t.Fatal("changed a locked-in answer")
	}
	if got := view(r, RolePlayer, ps[0].id)["mc"].(M)["mine"]; got != "B" {
		t.Fatalf("answer = %v, want B", got)
	}
	// with the option off, answers can change until they lock
	host(t, r, "mcSetOneShot", M{"oneShot": false})
	mustPlay(t, r, ps[1], "answer", M{"choice": "A"})
	mustPlay(t, r, ps[1], "answer", M{"choice": "D"})
	if got := view(r, RolePlayer, ps[1].id)["mc"].(M)["mine"]; got != "D" {
		t.Fatalf("answer = %v, want D", got)
	}
}

func TestBreakMode(t *testing.T) {
	r, ps := newGame(t, "A", "B")
	mustPlay(t, r, ps[0], "buzz", nil)
	host(t, r, "setMode", M{"mode": "break"})
	if view(r, RoleDisplay, "")["mode"] != "break" {
		t.Fatal("mode not set to break")
	}
	if err := play(r, ps[1], "buzz", nil); err == nil {
		t.Fatal("buzz accepted during a break")
	}
	if err := play(r, ps[1], "answer", M{"choice": "A"}); err == nil {
		t.Fatal("answer accepted during a break")
	}
	host(t, r, "adjustScore", M{"playerId": ps[1].id, "delta": 5}) // host can still fix scores
	if score(r, ps[1]) != 5 {
		t.Fatal("score change during break failed")
	}
	host(t, r, "setMode", M{"mode": "buzzer"})
	if len(queue(r)) != 0 {
		t.Fatal("coming back from a break should start a fresh buzzer round")
	}
	mustPlay(t, r, ps[1], "buzz", nil)
}

// --- locked settings during a question -------------------------------------------

func TestTimerLockedDuringQuestion(t *testing.T) {
	r, ps := newGame(t, "A", "B")
	host(t, r, "setTimer", M{"seconds": 0})

	// buzzer: locked once someone buzzes, including after a wrong answer
	mustPlay(t, r, ps[0], "buzz", nil)
	if hostErr(r, "setTimer", M{"seconds": 10}) == nil {
		t.Fatal("timer changed while someone was answering")
	}
	host(t, r, "buzzWrong", M{"playerId": ps[0].id})
	if hostErr(r, "setTimer", M{"seconds": 10, "auto": true}) == nil {
		t.Fatal("timer changed mid-round after a wrong answer")
	}
	// unlocked once the round is over (correct) or reset
	mustPlay(t, r, ps[1], "buzz", nil)
	host(t, r, "buzzCorrect", M{"playerId": ps[1].id})
	host(t, r, "setTimer", M{"seconds": 5})
	host(t, r, "buzzReset", nil)
	host(t, r, "setTimer", M{"seconds": 0})

	// multiple choice: locked from start until reveal, even while answers are closed
	host(t, r, "setMode", M{"mode": "mc"})
	host(t, r, "mcStart", M{"choices": 4})
	host(t, r, "mcSetOpen", M{"open": false})
	if hostErr(r, "setTimer", M{"seconds": 10}) == nil {
		t.Fatal("timer changed during an unrevealed question")
	}
	host(t, r, "mcReveal", M{"correct": "A"})
	host(t, r, "setTimer", M{"seconds": 10})
	if r.answerSeconds != 10 {
		t.Fatalf("answerSeconds = %d", r.answerSeconds)
	}
}

func TestOpenBuzzersAfterCorrectStartsNewRound(t *testing.T) {
	r, ps := newGame(t, "A", "B")
	mustPlay(t, r, ps[0], "buzz", nil)
	host(t, r, "buzzCorrect", M{"playerId": ps[0].id})
	round := r.buzzRound
	host(t, r, "buzzSetOpen", M{"open": true})
	if r.buzzRound == round || len(queue(r)) != 0 {
		t.Fatalf("opening after a correct answer should start a fresh round: %v", queue(r))
	}
	mustPlay(t, r, ps[1], "buzz", nil)
	host(t, r, "buzzCorrect", M{"playerId": ps[1].id}) // B's buzz is judgeable

	// lock/open in the middle of a round keeps the queue
	host(t, r, "buzzReset", nil)
	mustPlay(t, r, ps[0], "buzz", nil)
	host(t, r, "buzzSetOpen", M{"open": false})
	host(t, r, "buzzSetOpen", M{"open": true})
	if len(queue(r)) != 1 {
		t.Fatal("reopening mid-round dropped the queue")
	}
}

func TestOwnerLockedDuringHardRound(t *testing.T) {
	r, ps := newGame(t, "Owner", "B", "C")
	host(t, r, "setMode", M{"mode": "hard"})
	host(t, r, "setOwner", M{"playerId": ps[0].id})
	mustPlay(t, r, ps[0], "buzz", nil)
	host(t, r, "buzzWrong", M{"playerId": ps[0].id})
	mustPlay(t, r, ps[1], "buzz", nil) // a steal attempt is live

	if hostErr(r, "setOwner", M{"playerId": ps[2].id}) == nil {
		t.Fatal("owner changed mid-round")
	}
	if hostErr(r, "kick", M{"playerId": ps[0].id}) == nil {
		t.Fatal("owner kicked mid-round")
	}
	host(t, r, "kick", M{"playerId": ps[2].id}) // other players can still be removed
	host(t, r, "buzzCorrect", M{"playerId": ps[1].id})
	if score(r, ps[1]) != 10 {
		t.Fatalf("steal = %d, want 10", score(r, ps[1]))
	}
	// round over: owner can change again
	host(t, r, "setOwner", M{"playerId": ps[1].id})
	host(t, r, "kick", M{"playerId": ps[1].id})
}

// --- lobby -------------------------------------------------------------------------

func TestLobby(t *testing.T) {
	r := newRoom("TEST")
	if m := view(r, RoleDisplay, "")["mode"]; m != "lobby" {
		t.Fatalf("new room mode = %v", m)
	}
	if err := hostErr(r, "startGame", nil); err == nil {
		t.Fatal("started an empty room")
	}
	a, _ := r.Join("A")
	// nothing playable until the game starts
	for _, act := range []string{"setMode", "buzzReset", "mcStart"} {
		if err := hostErr(r, act, M{"mode": "mc"}); err == nil {
			t.Fatalf("%s allowed in the lobby", act)
		}
	}
	if err := r.PlayerAction(a["playerToken"].(string), "buzz", nil); err == nil {
		t.Fatal("buzzed in the lobby")
	}
	host(t, r, "startGame", nil)
	if m := view(r, RoleDisplay, "")["mode"]; m != "buzzer" {
		t.Fatalf("mode after start = %v", m)
	}
	if err := hostErr(r, "startGame", nil); err == nil {
		t.Fatal("started twice")
	}
	if err := hostErr(r, "setMode", M{"mode": "lobby"}); err == nil {
		t.Fatal("went back to the lobby")
	}
	if err := r.PlayerAction(a["playerToken"].(string), "buzz", nil); err != nil {
		t.Fatalf("buzz after start: %v", err)
	}
	if _, err := r.Join("Late"); err != nil {
		t.Fatalf("latecomer couldn't join: %v", err)
	}
}

// --- avatars -----------------------------------------------------------------------

func TestAvatar(t *testing.T) {
	r := newRoom("TEST")
	res, _ := r.Join("A")
	p := tp{res["playerId"].(string), res["playerToken"].(string), "A"}
	me := view(r, RolePlayer, p.id)["me"].(M)["avatar"].(M)
	if _, err := parseAvatar(me); err != nil {
		t.Fatalf("new player's random avatar is invalid: %v (%v)", err, me)
	}

	look := M{"face": "cat", "skin": "#AABBCC", "hair": "tophat", "hairColor": "#112233", "eyes": "shades", "mouth": "fangs"}
	mustPlay(t, r, p, "avatar", M{"avatar": look})
	got := view(r, RoleDisplay, "")["players"].([]M)[0]["avatar"].(M)
	if got["face"] != "cat" || got["skin"] != "#aabbcc" || got["hair"] != "tophat" {
		t.Fatalf("display sees %v", got)
	}

	bad := []M{
		{"face": "dragon", "skin": "#aabbcc", "hair": "none", "hairColor": "#112233", "eyes": "normal", "mouth": "smile"},
		{"face": "cat", "skin": "red", "hair": "none", "hairColor": "#112233", "eyes": "normal", "mouth": "smile"},
		{"face": "cat", "skin": "#aabbcc", "hair": "none", "hairColor": `#1"><x`, "eyes": "normal", "mouth": "smile"},
		{"face": "cat"},
	}
	for _, b := range bad {
		if err := play(r, p, "avatar", M{"avatar": b}); err == nil {
			t.Fatalf("accepted avatar %v", b)
		}
	}
	if err := play(r, p, "avatar", nil); err == nil {
		t.Fatal("accepted a missing avatar")
	}

	host(t, r, "startGame", nil)
	if err := play(r, p, "avatar", M{"avatar": look}); err == nil {
		t.Fatal("changed avatar mid-game")
	}
	host(t, r, "setMode", M{"mode": "break"})
	look["face"] = "robot"
	mustPlay(t, r, p, "avatar", M{"avatar": look}) // allowed during a break
}

// The browser draws avatars from the same option ids the server accepts.
func TestAvatarOptionsMatchFrontend(t *testing.T) {
	js, err := os.ReadFile("../../web/static/avatar.js")
	if err != nil {
		t.Fatal(err)
	}
	for part, opts := range avatarOptions {
		for _, id := range opts {
			if !strings.Contains(string(js), `["`+id+`", `) {
				t.Errorf("avatar.js has no %s option %q", part, id)
			}
		}
	}
}

// Revealing another letter afterwards fixes a slip: the points for the first one
// are taken back and the question is scored again.
func TestMultipleChoiceCorrectTheReveal(t *testing.T) {
	r, ps := newGame(t, "Ann", "Bob", "Cat", "Dan", "Eve")
	host(t, r, "setMode", M{"mode": "mc"})
	host(t, r, "mcStart", nil)
	for i, c := range []string{"B", "C", "B", "B"} { // Eve doesn't answer
		mustPlay(t, r, ps[i], "answer", M{"choice": c})
	}
	scores := func(want ...int) {
		t.Helper()
		sums := map[string]int{}
		for _, e := range hostLog(r) {
			sums[e["playerId"].(string)] += e["delta"].(int)
		}
		for i, w := range want {
			if p := ps[i]; r.players[p.id] != nil && (score(r, p) != w || sums[p.id] != w) {
				t.Errorf("%s has %d (log says %d), want %d", p.name, score(r, p), sums[p.id], w)
			}
		}
	}
	host(t, r, "mcReveal", M{"correct": "B"})
	scores(10, -5, 10, 10, 0)
	if err := hostErr(r, "mcReveal", M{"correct": "B"}); err == nil {
		t.Error("revealing the same letter twice should do nothing")
	}

	host(t, r, "kick", M{"playerId": ps[2].id}) // Cat has left meanwhile
	for _, e := range hostLog(r) {              // and Dan's points were already undone by hand
		if e["playerId"] == ps[3].id {
			host(t, r, "undoPoints", M{"entryId": e["id"]})
			break
		}
	}
	scores(10, -5, 0, 0, 0)

	host(t, r, "mcReveal", M{"correct": "C"})
	scores(-5, 10, 0, -5, 0)
	if mc := view(r, RolePlayer, ps[1].id)["mc"].(M); mc["correct"] != "C" || mc["open"] != false {
		t.Errorf("phone sees %v", mc)
	}
	host(t, r, "mcReveal", M{"correct": "B"}) // and back again
	scores(10, -5, 0, 10, 0)

	// The next question starts clean: nothing from this one is touched.
	host(t, r, "mcStart", nil)
	mustPlay(t, r, ps[4], "answer", M{"choice": "A"})
	host(t, r, "mcReveal", M{"correct": "A"})
	scores(10, -5, 0, 10, 10)

	// After a reset there is nothing left to take back.
	host(t, r, "resetScores", nil)
	host(t, r, "mcReveal", M{"correct": "B"})
	scores(0, 0, 0, 0, -5)
}

// Scores reset between a wrong reveal and its correction: whether and when the
// host undoes that reset, the wrong letter's points never count.
func TestMultipleChoiceCorrectAfterUndoneReset(t *testing.T) {
	start := func() (r *Room, ann tp, reset func() int) {
		r, ps := newGame(t, "Ann")
		host(t, r, "setMode", M{"mode": "mc"})
		host(t, r, "mcStart", nil)
		mustPlay(t, r, ps[0], "answer", M{"choice": "B"})
		host(t, r, "mcReveal", M{"correct": "B"}) // +10, but it should have been C
		return r, ps[0], func() int {
			host(t, r, "resetScores", nil)
			return hostLog(r)[0]["id"].(int)
		}
	}
	undo := func(r *Room, id int) { t.Helper(); host(t, r, "undoPoints", M{"entryId": id}) }
	want := func(r *Room, p tp, n int) {
		t.Helper()
		if got := score(r, p); got != n {
			t.Errorf("score = %d, want %d", got, n)
		}
	}

	// undone before the correction
	r, ann, reset := start()
	undo(r, reset())
	want(r, ann, 10)
	host(t, r, "mcReveal", M{"correct": "C"})
	want(r, ann, -5)

	// undone after it
	r, ann, reset = start()
	id := reset()
	host(t, r, "mcReveal", M{"correct": "C"})
	want(r, ann, -5)
	undo(r, id)
	want(r, ann, -5)

	// two resets, only the first one undone
	r, ann, reset = start()
	id = reset()
	host(t, r, "adjustScore", M{"playerId": ann.id, "delta": 3})
	reset()
	undo(r, id)
	want(r, ann, 10)
	host(t, r, "mcReveal", M{"correct": "C"})
	want(r, ann, -5)

	// undone, then reset again for good
	r, ann, reset = start()
	undo(r, reset())
	reset()
	host(t, r, "mcReveal", M{"correct": "C"})
	want(r, ann, -5)
}
