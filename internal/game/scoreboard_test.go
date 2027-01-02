package game

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

func newScoreboard(t *testing.T, teams ...string) (*Room, map[string]string) {
	t.Helper()
	r := mustCreateScoreboard(t, NewStore(time.Hour))
	ids := map[string]string{}
	for _, n := range teams {
		host(t, r, "addTeam", M{"name": n})
	}
	for _, p := range r.players {
		ids[p.name] = p.id
	}
	return r, ids
}

func sbState(r *Room) M {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.view(RoleHost, "")
}

func TestScoreboardRoundsAndTally(t *testing.T) {
	r, ids := newScoreboard(t, "Quizzly Bears", "Les Quizerables")
	a, b := ids["Quizzly Bears"], ids["Les Quizerables"]

	host(t, r, "addRound", M{"name": "General knowledge"})
	host(t, r, "awardPoints", M{"points": M{a: 8.0, b: "6"}})
	host(t, r, "addRound", M{"name": ""}) // default name
	host(t, r, "awardPoints", M{"points": M{a: 3.0, b: 9.0}})
	host(t, r, "adjustScore", M{"playerId": b, "delta": 1.0})

	// Back to round 1 for a correction.
	host(t, r, "setRound", M{"round": 0.0})
	host(t, r, "adjustScore", M{"playerId": a, "delta": -2.0})

	s := sbState(r)
	if got := s["rounds"]; !reflect.DeepEqual(got, []string{"General knowledge", "Round 2"}) {
		t.Fatalf("rounds = %v", got)
	}
	if s["round"] != 0 {
		t.Fatalf("current round = %v", s["round"])
	}
	teams := s["players"].([]M)
	if teams[0]["score"] != 9 || !reflect.DeepEqual(teams[0]["rounds"], []int{6, 3}) {
		t.Errorf("team A = %v", teams[0])
	}
	if teams[1]["score"] != 16 || !reflect.DeepEqual(teams[1]["rounds"], []int{6, 10}) {
		t.Errorf("team B = %v", teams[1])
	}

	// Undo goes back into the round it came from, even if another round is current.
	host(t, r, "setRound", M{"round": 1.0})
	log := s["log"].([]M)
	host(t, r, "undoPoints", M{"entryId": float64(log[0]["id"].(int))}) // the −2 in round 1
	teams = sbState(r)["players"].([]M)
	if teams[0]["score"] != 11 || !reflect.DeepEqual(teams[0]["rounds"], []int{8, 3}) {
		t.Errorf("after undo team A = %v", teams[0])
	}

	host(t, r, "resetScores", nil)
	teams = sbState(r)["players"].([]M)
	if teams[0]["score"] != 0 || !reflect.DeepEqual(teams[0]["rounds"], []int{0, 0}) || teams[0]["other"] != 0 {
		t.Errorf("after reset team A = %v", teams[0])
	}
}

func TestScoreboardTeams(t *testing.T) {
	r, ids := newScoreboard(t, "One")
	host(t, r, "addTeam", M{"name": "Two\n\n  Three  \nFour"})
	if len(r.order) != 4 {
		t.Fatalf("teams = %d", len(r.order))
	}
	// A duplicate anywhere in the list adds none of them.
	if err := hostErr(r, "addTeam", M{"name": "Five\nthree"}); err == nil || len(r.order) != 4 {
		t.Fatalf("duplicate: err=%v teams=%d", err, len(r.order))
	}
	if err := hostErr(r, "renameTeam", M{"playerId": ids["One"], "name": "two"}); err == nil {
		t.Error("rename onto an existing name should fail")
	}
	host(t, r, "renameTeam", M{"playerId": ids["One"], "name": "Uno"})
	if r.players[ids["One"]].name != "Uno" {
		t.Error("rename didn't stick")
	}
	host(t, r, "kick", M{"playerId": ids["One"]})
	if len(r.order) != 3 {
		t.Errorf("teams after remove = %d", len(r.order))
	}
}

func TestScoreboardRules(t *testing.T) {
	r, _ := newScoreboard(t, "A")
	if _, err := r.Join("Phone"); err == nil {
		t.Error("joining a scoreboard room should fail")
	}
	for _, a := range []string{"startGame", "setMode", "buzzReset", "mcStart"} {
		if err := hostErr(r, a, M{"mode": "buzzer"}); err == nil {
			t.Errorf("%s should be refused in a scoreboard room", a)
		}
	}
	if err := hostErr(r, "setScreen", M{"screen": "nope"}); err == nil {
		t.Error("bad screen accepted")
	}
	host(t, r, "setScreen", M{"screen": "rounds"})
	r.mu.Lock()
	d := r.view(RoleDisplay, "")
	r.mu.Unlock()
	if d["screen"] != "rounds" || d["kind"] != KindScoreboard {
		t.Errorf("display view = %v", d)
	}
	if _, err := r.Watch(RolePlayer, ""); err == nil {
		t.Error("no player can watch a scoreboard room")
	}
	if err := hostErr(r, "setRound", M{"round": 3.0}); err == nil {
		t.Error("setting a missing round should fail")
	}
}

// --- helpers for the tests below ------------------------------------------------

func team(t *testing.T, s M, name string) M {
	t.Helper()
	for _, p := range s["players"].([]M) {
		if p["name"] == name {
			return p
		}
	}
	t.Fatalf("no team %q in %v", name, s["players"])
	return nil
}

func sbLog(r *Room) []M { return sbState(r)["log"].([]M) }

func version(r *Room) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.version
}

// --- creating -------------------------------------------------------------------

func TestCreateScoreboardDefaults(t *testing.T) {
	s := NewStore(time.Hour)
	r := mustCreateScoreboard(t, s)
	if got, err := s.Get(r.Code()); err != nil || got != r {
		t.Fatalf("store lookup: %v %v", got, err)
	}
	st := sbState(r)
	if st["kind"] != KindScoreboard || st["mode"] != "scoreboard" || st["screen"] != "standings" {
		t.Errorf("new scoreboard = %v", st)
	}
	if st["round"] != nil || len(st["rounds"].([]string)) != 0 || len(st["players"].([]M)) != 0 || len(st["log"].([]M)) != 0 {
		t.Errorf("new scoreboard should be empty: %v", st)
	}
	if _, ok := st["buzzer"]; ok {
		t.Error("scoreboard state shouldn't carry game-show fields")
	}
	// A normal room is unchanged and says it's a game.
	g := mustCreate(t, s)
	if gs := view(g, RoleHost, ""); gs["kind"] != KindGame || gs["mode"] != "lobby" {
		t.Errorf("game room = kind %v mode %v", gs["kind"], gs["mode"])
	}
}

// --- teams ------------------------------------------------------------------------

func TestScoreboardAddTeamValidation(t *testing.T) {
	r, _ := newScoreboard(t)
	for _, bad := range []any{"", "   ", "\n \n", nil, 42.0} {
		if err := hostErr(r, "addTeam", M{"name": bad}); err == nil {
			t.Errorf("addTeam %q should fail", bad)
		}
	}
	// Windows line endings, tabs and long names are tidied up.
	host(t, r, "addTeam", M{"name": "  Alpha\t Team \r\nBeta\r\n" + strings.Repeat("x", 60)})
	names := []string{}
	for _, p := range sbState(r)["players"].([]M) {
		names = append(names, p["name"].(string))
	}
	if !reflect.DeepEqual(names, []string{"Alpha Team", "Beta", strings.Repeat("x", maxNameLen)}) {
		t.Errorf("names = %q", names)
	}
	// Duplicates within one list, ignoring case.
	if err := hostErr(r, "addTeam", M{"name": "Gamma\nGAMMA"}); err == nil || !strings.Contains(err.Error(), "GAMMA") {
		t.Errorf("duplicate in list: %v", err)
	}
	if len(r.order) != 3 {
		t.Errorf("teams = %d", len(r.order))
	}
}

func TestScoreboardFailedActionChangesNothing(t *testing.T) {
	r, _ := newScoreboard(t, "Existing")
	v := version(r)
	if err := hostErr(r, "addTeam", M{"name": "New1\nNew2\nexisting"}); err == nil {
		t.Fatal("want an error")
	}
	if version(r) != v || len(r.order) != 1 {
		t.Errorf("a refused addTeam changed the room: version %d->%d, teams %d", v, version(r), len(r.order))
	}
	host(t, r, "addTeam", M{"name": "New1"})
	if version(r) == v {
		t.Error("a successful action should bump the version so screens update")
	}
}

func TestScoreboardTeamLimit(t *testing.T) {
	r, _ := newScoreboard(t)
	var names []string
	for i := 0; i < maxPlayers; i++ {
		names = append(names, fmt.Sprintf("Team %d", i))
	}
	host(t, r, "addTeam", M{"name": strings.Join(names, "\n")})
	if len(r.order) != maxPlayers {
		t.Fatalf("teams = %d", len(r.order))
	}
	if err := hostErr(r, "addTeam", M{"name": "One too many"}); err == nil {
		t.Error("over the team limit should fail")
	}
	r2, _ := newScoreboard(t)
	if err := hostErr(r2, "addTeam", M{"name": strings.Join(append(names, "extra"), "\n")}); err == nil || len(r2.order) != 0 {
		t.Errorf("an oversized list should add nothing: err=%v teams=%d", err, len(r2.order))
	}
}

func TestScoreboardRenameTeam(t *testing.T) {
	r, ids := newScoreboard(t, "Old", "Other")
	host(t, r, "addRound", nil)
	host(t, r, "adjustScore", M{"playerId": ids["Old"], "delta": 3.0})

	if err := hostErr(r, "renameTeam", M{"playerId": "nope", "name": "X"}); err == nil {
		t.Error("renaming a missing team should fail")
	} else {
		wantKind(t, err, KindNotFound)
	}
	if err := hostErr(r, "renameTeam", M{"playerId": ids["Old"], "name": "  "}); err == nil {
		t.Error("an empty name should fail")
	}
	// Changing only the case of your own name is fine.
	host(t, r, "renameTeam", M{"playerId": ids["Old"], "name": "OLD"})
	host(t, r, "renameTeam", M{"playerId": ids["Old"], "name": "  New   Name "})
	s := sbState(r)
	if p := team(t, s, "New Name"); p["score"] != 3 || !reflect.DeepEqual(p["rounds"], []int{3}) {
		t.Errorf("renamed team kept its points? %v", p)
	}
	// The log keeps the name the team had at the time.
	if s["log"].([]M)[0]["name"] != "Old" {
		t.Errorf("log name = %v", s["log"].([]M)[0]["name"])
	}
}

func TestScoreboardRemoveTeam(t *testing.T) {
	r, ids := newScoreboard(t, "Stay", "Go")
	host(t, r, "addRound", nil)
	host(t, r, "awardPoints", M{"points": M{ids["Stay"]: 2.0, ids["Go"]: 5.0}})
	host(t, r, "kick", M{"playerId": ids["Go"]})
	host(t, r, "kick", M{"playerId": "missing"}) // no-op, no error
	if _, ok := r.tally[ids["Go"]]; ok {
		t.Error("removed team's round table should be dropped")
	}
	s := sbState(r)
	if len(s["players"].([]M)) != 1 {
		t.Fatalf("teams = %v", s["players"])
	}
	// Its log entries stay, and can't be undone any more.
	var goEntry int
	for _, e := range s["log"].([]M) {
		if e["name"] == "Go" {
			goEntry = e["id"].(int)
		}
	}
	if goEntry == 0 {
		t.Fatal("removed team's log entry disappeared")
	}
	err := hostErr(r, "undoPoints", M{"entryId": float64(goEntry)})
	wantKind(t, err, KindNotFound)
	// A new team with the same name starts from zero.
	host(t, r, "addTeam", M{"name": "Go"})
	if p := team(t, sbState(r), "Go"); p["score"] != 0 || !reflect.DeepEqual(p["rounds"], []int{0}) {
		t.Errorf("re-added team = %v", p)
	}
}

// --- rounds -------------------------------------------------------------------------

func TestScoreboardRoundNames(t *testing.T) {
	r, _ := newScoreboard(t)
	host(t, r, "addRound", M{"name": "  Music  \n round "})
	host(t, r, "addRound", nil) // no name at all
	host(t, r, "addRound", M{"name": strings.Repeat("y", 80)})
	host(t, r, "addRound", M{"name": "   "})
	want := []string{"Music round", "Round 2", strings.Repeat("y", maxRoundNameLen), "Round 4"}
	s := sbState(r)
	if !reflect.DeepEqual(s["rounds"], want) {
		t.Errorf("rounds = %q", s["rounds"])
	}
	if s["round"] != 3 {
		t.Errorf("the newest round should be current, got %v", s["round"])
	}
	// The state holds a copy: changing it doesn't change the room.
	s["rounds"].([]string)[0] = "changed"
	if r.rounds[0] != "Music round" {
		t.Error("view leaked the room's round slice")
	}
}

func TestScoreboardRoundLimit(t *testing.T) {
	r, _ := newScoreboard(t)
	for i := 0; i < maxRounds; i++ {
		host(t, r, "addRound", nil)
	}
	if err := hostErr(r, "addRound", nil); err == nil {
		t.Error("round limit not enforced")
	}
	if len(r.rounds) != maxRounds {
		t.Errorf("rounds = %d", len(r.rounds))
	}
}

func TestScoreboardSetRound(t *testing.T) {
	r, _ := newScoreboard(t)
	host(t, r, "addRound", M{"name": "A"})
	host(t, r, "addRound", M{"name": "B"})
	for _, v := range []any{0.0, "1", -1.0} {
		host(t, r, "setRound", M{"round": v})
	}
	if s := sbState(r); s["round"] != nil {
		t.Errorf("round -1 should show as no round, got %v", s["round"])
	}
	for _, bad := range []any{2.0, -2.0, 99.0, "x", nil, M{}} {
		if err := hostErr(r, "setRound", M{"round": bad}); err == nil {
			t.Errorf("setRound %v should fail", bad)
		}
	}
	// Fractions round to the nearest round.
	host(t, r, "setRound", M{"round": 0.6})
	if sbState(r)["round"] != 1 {
		t.Errorf("0.6 -> %v", sbState(r)["round"])
	}
}

func TestScoreboardRenameRound(t *testing.T) {
	r, ids := newScoreboard(t, "T")
	host(t, r, "addRound", M{"name": "Draft"})
	host(t, r, "adjustScore", M{"playerId": ids["T"], "delta": 1.0})
	host(t, r, "addRound", M{"name": "Second"})
	host(t, r, "renameRound", M{"round": 0.0, "name": "  Final   name "})
	s := sbState(r)
	if !reflect.DeepEqual(s["rounds"], []string{"Final name", "Second"}) {
		t.Errorf("rounds = %q", s["rounds"])
	}
	if s["round"] != 1 {
		t.Error("renaming shouldn't change the current round")
	}
	if p := team(t, s, "T"); !reflect.DeepEqual(p["rounds"], []int{1, 0}) {
		t.Errorf("points should stay with the renamed round: %v", p["rounds"])
	}
	for _, c := range []M{
		{"round": 0.0, "name": ""},
		{"round": 0.0, "name": "   "},
		{"round": 2.0, "name": "X"},
		{"round": -1.0, "name": "X"},
		{"name": "X"},
	} {
		if err := hostErr(r, "renameRound", c); err == nil {
			t.Errorf("renameRound %v should fail", c)
		}
	}
	if r2, _ := newScoreboard(t); hostErr(r2, "renameRound", M{"round": 0.0, "name": "X"}) == nil {
		t.Error("renaming with no rounds should fail")
	}
}

// --- points -------------------------------------------------------------------------

func TestScoreboardAwardPoints(t *testing.T) {
	r, ids := newScoreboard(t, "A", "B", "C", "D")
	host(t, r, "addRound", M{"name": "Pictures"})
	host(t, r, "awardPoints", M{"points": M{
		ids["D"]: 4.0,
		ids["B"]: -2.0,
		ids["C"]: 0.0,     // zero: not logged
		ids["A"]: "seven", // not a number: ignored
		"ghost":  9.0,     // not a team: ignored
	}})
	log := sbLog(r)
	if len(log) != 2 {
		t.Fatalf("log = %v", log)
	}
	// Logged in team order (newest first in the view), labelled with the round.
	if log[1]["name"] != "B" || log[0]["name"] != "D" {
		t.Errorf("log order = %v, %v", log[1]["name"], log[0]["name"])
	}
	for _, e := range log {
		if e["reason"] != "Pictures" || e["round"] != 1 {
			t.Errorf("entry = %v", e)
		}
	}
	s := sbState(r)
	if team(t, s, "B")["score"] != -2 || team(t, s, "D")["score"] != 4 || team(t, s, "A")["score"] != 0 {
		t.Errorf("scores = %v", s["players"])
	}
	// Huge numbers are capped; a missing or odd points value does nothing.
	host(t, r, "awardPoints", M{"points": M{ids["A"]: 1e12}})
	if team(t, sbState(r), "A")["score"] != maxScore {
		t.Errorf("score not capped: %v", team(t, sbState(r), "A")["score"])
	}
	n := len(sbLog(r))
	host(t, r, "awardPoints", nil)
	host(t, r, "awardPoints", M{"points": "lots"})
	host(t, r, "awardPoints", M{"points": M{}})
	if len(sbLog(r)) != n {
		t.Error("empty awards shouldn't log anything")
	}
}

func TestScoreboardPointsWithoutRound(t *testing.T) {
	r, ids := newScoreboard(t, "A")
	// Before any round exists, points go to "Other".
	host(t, r, "adjustScore", M{"playerId": ids["A"], "delta": 2.0})
	host(t, r, "addRound", M{"name": "R1"})
	host(t, r, "adjustScore", M{"playerId": ids["A"], "delta": 5.0})
	host(t, r, "setRound", M{"round": -1.0})
	host(t, r, "awardPoints", M{"points": M{ids["A"]: 1.0}})

	p := team(t, sbState(r), "A")
	if p["score"] != 8 || p["other"] != 3 || !reflect.DeepEqual(p["rounds"], []int{5}) {
		t.Errorf("team = %v", p)
	}
	log := sbLog(r)
	if log[0]["reason"] != "No round" {
		t.Errorf("reason = %v", log[0]["reason"])
	}
	if _, ok := log[0]["round"]; ok {
		t.Error("an entry outside any round shouldn't carry a round number")
	}
	if log[1]["round"] != 1 {
		t.Errorf("round entry = %v", log[1])
	}
}

func TestScoreboardAdjustAndSetScore(t *testing.T) {
	r, ids := newScoreboard(t, "A")
	host(t, r, "addRound", M{"name": "Lightning"})
	host(t, r, "adjustScore", M{"playerId": ids["A"], "delta": "4"})
	host(t, r, "setScore", M{"playerId": ids["A"], "score": 10.0})
	host(t, r, "setScore", M{"playerId": ids["A"], "score": 10.0}) // no change: not logged
	host(t, r, "adjustScore", M{"playerId": ids["A"], "delta": "junk"})
	log := sbLog(r)
	if got := reasons(log); !reflect.DeepEqual(got, []string{"Lightning", "Lightning: set total to 10"}) {
		t.Errorf("reasons = %q", got)
	}
	if log[0]["delta"] != 6 || log[0]["total"] != 10 {
		t.Errorf("set entry = %v", log[0])
	}
	if p := team(t, sbState(r), "A"); !reflect.DeepEqual(p["rounds"], []int{10}) {
		t.Errorf("set total should count towards the current round: %v", p)
	}
	host(t, r, "setScore", M{"playerId": ids["A"], "score": -5e9})
	if team(t, sbState(r), "A")["score"] != -maxScore {
		t.Error("setScore not capped")
	}
	for _, a := range []string{"adjustScore", "setScore"} {
		err := hostErr(r, a, M{"playerId": "nope", "delta": 1.0, "score": 1.0})
		wantKind(t, err, KindNotFound)
	}
}

func TestScoreboardResetScores(t *testing.T) {
	r, ids := newScoreboard(t, "A", "B")
	host(t, r, "addRound", nil)
	host(t, r, "awardPoints", M{"points": M{ids["A"]: 3.0, ids["B"]: -1.0}})
	host(t, r, "setRound", M{"round": -1.0})
	host(t, r, "adjustScore", M{"playerId": ids["A"], "delta": 2.0})
	host(t, r, "setRound", M{"round": 0.0})
	host(t, r, "resetScores", nil)

	s := sbState(r)
	for _, p := range s["players"].([]M) {
		if p["score"] != 0 || p["other"] != 0 || !reflect.DeepEqual(p["rounds"], []int{0}) {
			t.Errorf("after reset %v", p)
		}
	}
	log := s["log"].([]M)
	for _, e := range log[:2] {
		if e["reason"] != "Scores reset" {
			t.Errorf("reset entry = %v", e)
		}
		if _, ok := e["round"]; ok {
			t.Errorf("reset entries belong to no round: %v", e)
		}
	}
	// Rounds and teams survive a reset; scoring carries on in the current round.
	if len(s["rounds"].([]string)) != 1 || s["round"] != 0 {
		t.Errorf("rounds after reset = %v (current %v)", s["rounds"], s["round"])
	}
	host(t, r, "adjustScore", M{"playerId": ids["B"], "delta": 4.0})
	if p := team(t, sbState(r), "B"); p["score"] != 4 || !reflect.DeepEqual(p["rounds"], []int{4}) {
		t.Errorf("after reset and new points: %v", p)
	}
	// Resetting with everyone on zero logs nothing new.
	r2, _ := newScoreboard(t, "Z")
	host(t, r2, "resetScores", nil)
	if len(sbLog(r2)) != 0 {
		t.Error("reset of zero scores shouldn't log")
	}
}

func TestScoreboardUndo(t *testing.T) {
	r, ids := newScoreboard(t, "A")
	host(t, r, "setRound", M{"round": -1.0})
	host(t, r, "adjustScore", M{"playerId": ids["A"], "delta": 1.0}) // no round
	host(t, r, "addRound", M{"name": "R1"})
	host(t, r, "adjustScore", M{"playerId": ids["A"], "delta": 5.0})
	host(t, r, "addRound", M{"name": "R2"})

	log := sbLog(r)
	inR1, noRound := log[0], log[1]
	host(t, r, "undoPoints", M{"entryId": float64(inR1["id"].(int))})
	host(t, r, "undoPoints", M{"entryId": float64(noRound["id"].(int))})

	p := team(t, sbState(r), "A")
	if p["score"] != 0 || p["other"] != 0 || !reflect.DeepEqual(p["rounds"], []int{0, 0}) {
		t.Errorf("after undo %v", p)
	}
	log = sbLog(r)
	if log[1]["reason"] != "Undo: R1" || log[1]["round"] != 1 {
		t.Errorf("reversal = %v", log[1])
	}
	if log[0]["reason"] != "Undo: No round" {
		t.Errorf("reversal = %v", log[0])
	}
	// Once only, and a reversal can't itself be undone.
	if err := hostErr(r, "undoPoints", M{"entryId": float64(inR1["id"].(int))}); err == nil {
		t.Error("double undo")
	}
	if err := hostErr(r, "undoPoints", M{"entryId": float64(log[0]["id"].(int))}); err == nil {
		t.Error("undo of a reversal")
	}
	wantKind(t, hostErr(r, "undoPoints", M{"entryId": 999.0}), KindNotFound)
	wantKind(t, hostErr(r, "undoPoints", nil), KindNotFound)
}

func TestScoreboardUndoAfterReset(t *testing.T) {
	r, ids := newScoreboard(t, "A")
	host(t, r, "addRound", nil)
	host(t, r, "adjustScore", M{"playerId": ids["A"], "delta": 5.0})
	first := sbLog(r)[0]["id"].(int)
	host(t, r, "resetScores", nil)
	// Undoing a change from before the reset still takes it off its round.
	host(t, r, "undoPoints", M{"entryId": float64(first)})
	if p := team(t, sbState(r), "A"); p["score"] != -5 || !reflect.DeepEqual(p["rounds"], []int{-5}) {
		t.Errorf("team = %v", p)
	}
}

// The round table always adds up to the total.
func TestScoreboardTableAddsUp(t *testing.T) {
	r, ids := newScoreboard(t, "A", "B", "C")
	steps := []struct {
		action string
		data   M
	}{
		{"adjustScore", M{"playerId": ids["A"], "delta": 2.0}},
		{"addRound", nil},
		{"awardPoints", M{"points": M{ids["A"]: 3.0, ids["B"]: 7.0, ids["C"]: -1.0}}},
		{"addRound", nil},
		{"setScore", M{"playerId": ids["B"], "score": 20.0}},
		{"setRound", M{"round": 0.0}},
		{"adjustScore", M{"playerId": ids["C"], "delta": 9.0}},
		{"addRound", nil},
		{"awardPoints", M{"points": M{ids["A"]: 1.0, ids["C"]: 1.0}}},
	}
	for i, st := range steps {
		host(t, r, st.action, st.data)
		for _, p := range sbState(r)["players"].([]M) {
			sum := p["other"].(int)
			for _, n := range p["rounds"].([]int) {
				sum += n
			}
			if sum != p["score"] {
				t.Fatalf("after step %d (%s): %v doesn't add up to %v", i, st.action, p, p["score"])
			}
		}
	}
}

// --- presenter, roles and rules -----------------------------------------------------------

func TestScoreboardScreens(t *testing.T) {
	r, _ := newScoreboard(t)
	for _, sc := range []string{"rounds", "hidden", "standings"} {
		host(t, r, "setScreen", M{"screen": sc})
		if sbState(r)["screen"] != sc {
			t.Errorf("screen = %v, want %v", sbState(r)["screen"], sc)
		}
	}
	for _, bad := range []any{"", "Hidden", nil, 1.0} {
		if err := hostErr(r, "setScreen", M{"screen": bad}); err == nil {
			t.Errorf("setScreen %v should fail", bad)
		}
	}
}

func TestScoreboardViewsByRole(t *testing.T) {
	r, ids := newScoreboard(t, "A")
	host(t, r, "adjustScore", M{"playerId": ids["A"], "delta": 1.0})
	if n := len(view(r, RoleHost, "")["log"].([]M)); n != 1 {
		t.Errorf("host log = %d", n)
	}
	d := view(r, RoleDisplay, "")
	if n := len(d["log"].([]M)); n != 0 {
		t.Errorf("the presenter doesn't show a scoreboard room's log, got %d", n)
	}
	if team(t, d, "A")["score"] != 1 {
		t.Error("presenter should see scores")
	}
	if p := view(r, RolePlayer, "x"); p["ended"] != true {
		t.Errorf("player view = %v", p)
	}
	// Watching: host with the token, display with nothing, players never.
	if w, err := r.Watch(RoleHost, r.HostToken()); err != nil {
		t.Error(err)
	} else {
		w.Close()
	}
	if _, err := r.Watch(RoleHost, "wrong"); err == nil {
		t.Error("host watch with a bad token")
	}
	if w, err := r.Watch(RoleDisplay, ""); err != nil {
		t.Error(err)
	} else {
		w.Close()
	}
}

// Anyone with the room code can open the presenter page, so hidden scores must
// not be in what it's sent.
func TestHiddenScoreboardSendsNoScores(t *testing.T) {
	r, ids := newScoreboard(t, "A", "B")
	host(t, r, "addRound", M{"name": "Music"})
	host(t, r, "awardPoints", M{"points": M{ids["B"]: 8.0}})
	host(t, r, "setScreen", M{"screen": "hidden"})
	for _, name := range []string{"A", "B"} {
		if got := team(t, view(r, RoleDisplay, ""), name); len(got) != 3 || got["score"] != nil {
			t.Errorf("presenter gets %v", got)
		}
	}
	if got := team(t, view(r, RoleHost, ""), "B"); got["score"] != 8 || got["rounds"].([]int)[0] != 8 {
		t.Errorf("the host should still see scores: %v", got)
	}
	host(t, r, "setScreen", M{"screen": "standings"})
	if got := team(t, view(r, RoleDisplay, ""), "B"); got["score"] != 8 {
		t.Errorf("scores should be back: %v", got)
	}
}

func TestScoreboardAuthAndUnknownActions(t *testing.T) {
	r, ids := newScoreboard(t, "A")
	err := r.HostAction("not-the-host", "addTeam", M{"name": "B"})
	wantKind(t, err, KindForbidden)
	err = r.HostAction("", "adjustScore", M{"playerId": ids["A"], "delta": 1.0})
	wantKind(t, err, KindForbidden)

	gameActions := []string{"startGame", "setMode", "setOwner", "setHardPoints", "setPoints", "setTimer",
		"buzzReset", "buzzSetOpen", "buzzCorrect", "buzzWrong", "mcStart", "mcSetOpen", "mcSetOneShot", "mcReveal", "bogus", ""}
	for _, a := range gameActions {
		err := hostErr(r, a, M{"mode": "buzzer", "open": true, "choices": 4.0})
		if err == nil || !strings.Contains(err.Error(), "scoreboard") {
			t.Errorf("%q in a scoreboard room: %v", a, err)
		}
	}
	if r.mode != "scoreboard" {
		t.Errorf("mode changed to %q", r.mode)
	}
	// Nothing a phone does works either.
	if err := r.PlayerAction("", "buzz", M{}); err == nil {
		t.Error("player action in a scoreboard room")
	}
}

func TestScoreboardActionsRefusedInGameRooms(t *testing.T) {
	r, ps := newGame(t, "Alice")
	for _, a := range []string{"addTeam", "renameTeam", "addRound", "setRound", "renameRound", "awardPoints", "setScreen"} {
		if err := hostErr(r, a, M{"name": "X", "playerId": ps[0].id, "round": 0.0, "screen": "rounds"}); err == nil {
			t.Errorf("%s should be refused in a game room", a)
		}
	}
	// Game log entries never carry a round.
	host(t, r, "adjustScore", M{"playerId": ps[0].id, "delta": 5.0})
	if _, ok := hostLog(r)[0]["round"]; ok {
		t.Error("game log entry has a round")
	}
	if len(r.tally) != 0 {
		t.Error("game rooms shouldn't keep a round table")
	}
}

func TestScoreboardEndRoom(t *testing.T) {
	s := NewStore(time.Hour)
	r := mustCreateScoreboard(t, s)
	host(t, r, "endRoom", nil)
	if !r.Closed() {
		t.Fatal("not closed")
	}
	if v := view(r, RoleDisplay, ""); v["ended"] != true {
		t.Errorf("display after end = %v", v)
	}
}

func TestSplitNames(t *testing.T) {
	cases := map[string][]string{
		"":                  nil,
		"one":               {"one"},
		"a\nb":              {"a", "b"},
		"\n\n a \n\n b\n\n": {"a", "b"},
		"x\r\ny\r\n":        {"x", "y"},
		"a, b":              {"a, b"}, // commas are part of a name
	}
	for in, want := range cases {
		if got := splitNames(in); !reflect.DeepEqual(got, want) {
			t.Errorf("splitNames(%q) = %q, want %q", in, got, want)
		}
	}
	if splitNames(nil) != nil || splitNames(3) != nil {
		t.Error("non-strings should give no names")
	}
}
