package game

import (
	"strings"
	"testing"
	"time"
)

func hostLog(r *Room) []M { return view(r, RoleHost, "")["log"].([]M) }
func reasons(log []M) []string {
	var out []string
	for i := len(log) - 1; i >= 0; i-- { // oldest first reads better in failures
		out = append(out, log[i]["reason"].(string))
	}
	return out
}

func TestPointLogRecordsEverySource(t *testing.T) {
	r, ps := newGame(t, "Ann", "Ben")
	a, b := ps[0], ps[1]

	host(t, r, "adjustScore", M{"playerId": a.id, "delta": 3})
	host(t, r, "setScore", M{"playerId": b.id, "score": 20})
	mustPlay(t, r, a, "buzz", nil)
	host(t, r, "buzzWrong", M{"playerId": a.id}) // -5 default
	mustPlay(t, r, b, "buzz", nil)
	host(t, r, "buzzCorrect", M{"playerId": b.id}) // +10

	host(t, r, "setMode", M{"mode": "hard"})
	host(t, r, "setOwner", M{"playerId": a.id})
	mustPlay(t, r, b, "buzz", nil)
	host(t, r, "buzzCorrect", M{"playerId": b.id}) // steal +10

	host(t, r, "setMode", M{"mode": "mc"})
	host(t, r, "mcStart", M{"choices": 4})
	mustPlay(t, r, a, "answer", M{"choice": "C"})
	mustPlay(t, r, b, "answer", M{"choice": "A"})
	host(t, r, "mcReveal", M{"correct": "C"})

	want := []string{
		"Host adjustment",
		"Host set score to 20",
		"Buzzer: wrong",
		"Buzzer: correct",
		"Expert round: steal",
		"Multiple choice Q1: picked C (correct)",
		"Multiple choice Q1: picked A (answer was C)",
	}
	got := reasons(hostLog(r))
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("log reasons:\n got %q\nwant %q", got, want)
	}
	newest := hostLog(r)[0]
	if newest["name"] != "Ben" || newest["delta"] != -5 || newest["total"] != 35 {
		t.Fatalf("newest entry = %v", newest)
	}
	// totals in the log match real scores
	if hostLog(r)[1]["total"] != score(r, a) {
		t.Fatalf("Ann's last logged total %v != score %d", hostLog(r)[1]["total"], score(r, a))
	}
}

func TestPointLogExpertRoundAndTimeoutReasons(t *testing.T) {
	r, ps := newGame(t, "Owner", "Thief")
	host(t, r, "setMode", M{"mode": "hard"})
	host(t, r, "setOwner", M{"playerId": ps[0].id})
	mustPlay(t, r, ps[0], "buzz", nil)
	host(t, r, "buzzCorrect", M{"playerId": ps[0].id})
	host(t, r, "buzzReset", nil)
	host(t, r, "setTimer", M{"seconds": 1, "auto": true})
	mustPlay(t, r, ps[1], "buzz", nil)
	waitFor(t, r, 3*time.Second, func() bool { return len(hostLog(r)) == 2 })
	got := reasons(hostLog(r))
	if got[0] != "Expert round: correct (round owner)" || got[1] != "Expert round: time's up" {
		t.Fatalf("reasons = %q", got)
	}
	if hostLog(r)[0]["delta"] != -5 {
		t.Fatalf("timeout delta = %v", hostLog(r)[0]["delta"])
	}
}

func TestPointLogSkipsZeroChanges(t *testing.T) {
	r, ps := newGame(t, "A")
	host(t, r, "setPoints", M{"points": 10, "penalty": 0})
	mustPlay(t, r, ps[0], "buzz", nil)
	host(t, r, "buzzWrong", M{"playerId": ps[0].id})
	host(t, r, "resetScores", nil) // already 0
	if n := len(hostLog(r)); n != 0 {
		t.Fatalf("logged %d zero changes", n)
	}
}

func TestPointLogResetScores(t *testing.T) {
	r, ps := newGame(t, "A", "B")
	host(t, r, "adjustScore", M{"playerId": ps[0].id, "delta": 7})
	host(t, r, "adjustScore", M{"playerId": ps[1].id, "delta": -2})
	host(t, r, "resetScores", nil)
	log := hostLog(r)
	if log[1]["delta"] != -7 || log[0]["delta"] != 2 || log[0]["reason"] != "Scores reset" || log[0]["total"] != 0 {
		t.Fatalf("reset entries = %v", log[:2])
	}
}

func TestPointLogUndo(t *testing.T) {
	r, ps := newGame(t, "A")
	host(t, r, "adjustScore", M{"playerId": ps[0].id, "delta": 10})
	id := hostLog(r)[0]["id"]
	host(t, r, "undoPoints", M{"entryId": id})
	if score(r, ps[0]) != 0 {
		t.Fatalf("score after undo = %d", score(r, ps[0]))
	}
	log := hostLog(r)
	if log[0]["reason"] != "Undo: Host adjustment" || log[0]["delta"] != -10 || log[0]["undoOf"] != id {
		t.Fatalf("reversal entry = %v", log[0])
	}
	if log[1]["undone"] != true {
		t.Fatal("original entry not marked undone")
	}
	if err := hostErr(r, "undoPoints", M{"entryId": id}); err == nil {
		t.Fatal("undid the same change twice")
	}
	if err := hostErr(r, "undoPoints", M{"entryId": log[0]["id"]}); err == nil {
		t.Fatal("undid an undo")
	}
	wantKind(t, hostErr(r, "undoPoints", M{"entryId": 999}), KindNotFound)

	// a removed player's changes stay in the log but can't be undone
	host(t, r, "adjustScore", M{"playerId": ps[0].id, "delta": 4})
	last := hostLog(r)[0]["id"]
	host(t, r, "kick", M{"playerId": ps[0].id})
	if hostLog(r)[0]["name"] != "A" {
		t.Fatal("kicked player's entries vanished")
	}
	wantKind(t, hostErr(r, "undoPoints", M{"entryId": last}), KindNotFound)
}

func TestPointLogVisibility(t *testing.T) {
	r, ps := newGame(t, "A", "B")
	host(t, r, "adjustScore", M{"playerId": ps[0].id, "delta": 1})
	host(t, r, "adjustScore", M{"playerId": ps[1].id, "delta": 2})
	if _, ok := view(r, RolePlayer, ps[0].id)["log"]; ok {
		t.Fatal("contestants shouldn't get the log")
	}
	shown := view(r, RoleDisplay, "")["log"].([]M)
	if len(shown) != 2 || shown[0]["name"] != "B" {
		t.Fatalf("presenter screen sees %v", shown)
	}
}

func TestPointLogIsCapped(t *testing.T) {
	r, ps := newGame(t, "A")
	for i := 0; i < maxLogEntries+25; i++ {
		host(t, r, "adjustScore", M{"playerId": ps[0].id, "delta": 1})
	}
	log := hostLog(r)
	if len(log) != maxLogEntries || log[0]["total"] != maxLogEntries+25 {
		t.Fatalf("log len %d, newest total %v", len(log), log[0]["total"])
	}
}
