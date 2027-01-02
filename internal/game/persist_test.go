package game

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// reload saves s to a temp file and loads it into a fresh store.
func reload(t *testing.T, s *Store) *Store {
	t.Helper()
	path := filepath.Join(t.TempDir(), "rooms.json")
	if err := s.Save(path); err != nil {
		t.Fatal(err)
	}
	s2 := NewStore(time.Hour)
	if _, err := s2.Load(path); err != nil {
		t.Fatal(err)
	}
	return s2
}

func mustGet(t *testing.T, s *Store, code string) *Room {
	t.Helper()
	r, err := s.Get(code)
	if err != nil {
		t.Fatalf("room %s: %v", code, err)
	}
	return r
}

func joinTP(t *testing.T, r *Room, name string) tp {
	t.Helper()
	res, err := r.JoinFrom(name, "device-"+name)
	if err != nil {
		t.Fatal(err)
	}
	return tp{res["playerId"].(string), res["playerToken"].(string), name}
}

func TestSaveAndLoadGameRoom(t *testing.T) {
	s := NewStore(time.Hour)
	r := mustCreate(t, s)
	ann, bob, cat := joinTP(t, r, "Ann"), joinTP(t, r, "Bob"), joinTP(t, r, "Cat")
	host(t, r, "startGame", nil)
	mustPlay(t, r, ann, "buzz", nil)
	host(t, r, "buzzCorrect", M{"playerId": ann.id})
	host(t, r, "adjustScore", M{"playerId": bob.id, "delta": 3})
	host(t, r, "setPoints", M{"points": 20, "penalty": 2})
	host(t, r, "setTimer", M{"seconds": 25, "auto": true})
	host(t, r, "setHardPoints", M{"ownerPoints": 7, "stealPoints": 12, "penalty": 4})
	host(t, r, "setOwner", M{"playerId": bob.id})
	host(t, r, "kick", M{"playerId": cat.id})
	host(t, r, "setLocked", M{"locked": true})
	host(t, r, "setHideScores", M{"hide": true})
	host(t, r, "setMode", M{"mode": "mc"})
	host(t, r, "mcSetOneShot", M{"oneShot": true})
	host(t, r, "mcStart", M{"choices": 6})
	mustPlay(t, r, bob, "answer", M{"choice": "F"})
	host(t, r, "mcReveal", M{"correct": "F"})
	host(t, r, "setMode", M{"mode": "lockin"})
	host(t, r, "lockInSetSeconds", M{"seconds": 240})
	host(t, r, "setMode", M{"mode": "break"})
	before := view(r, RoleHost, "")

	r2 := mustGet(t, reload(t, s), r.Code())
	after := view(r2, RoleHost, "")
	// The last buzzer round and the revealed multiple-choice question aren't
	// kept (only their settings), so compare those parts separately.
	mcBefore, mcAfter := before["mc"].(M), after["mc"].(M)
	bBefore, bAfter := before["buzzer"].(M), after["buzzer"].(M)
	for _, m := range []M{before, after} {
		delete(m, "mc")
		delete(m, "buzzer")
	}
	for _, k := range []string{"open", "owner", "ownerPoints", "stealPoints", "hardPenalty", "wrongPenalty", "timer"} {
		if !reflect.DeepEqual(bBefore[k], bAfter[k]) {
			t.Errorf("buzzer %s: %v -> %v", k, bBefore[k], bAfter[k])
		}
	}
	if len(bAfter["queue"].([]M)) != 0 || bAfter["round"].(int) <= bBefore["round"].(int) {
		t.Errorf("want a fresh, empty buzzer round: %v", bAfter)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("room changed across save/load:\nbefore %v\nafter  %v", before, after)
	}
	if mcAfter["round"] != mcBefore["round"] || mcAfter["oneShot"] != true || len(mcAfter["choices"].([]string)) != 6 {
		t.Fatalf("multiple-choice settings lost: %v", mcAfter)
	}

	// Everyone gets back in with the tokens their browsers kept.
	if !r2.IsHost(r.HostToken()) {
		t.Fatal("host token lost")
	}
	host(t, r2, "setMode", M{"mode": "buzzer"})
	mustPlay(t, r2, bob, "buzz", nil)
	if score(r2, ann) != 10 || score(r2, bob) != 3+20 {
		t.Fatalf("scores: Ann %d Bob %d", score(r2, ann), score(r2, bob))
	}
	// The removed player is still banned, the room still locked.
	if _, err := r2.JoinFrom("Someone", "device-Cat"); err == nil {
		t.Fatal("Cat's phone should still be banned")
	}
	// Undo works on log entries from before the restart.
	log := view(r2, RoleHost, "")["log"].([]M)
	first := log[len(log)-1]
	host(t, r2, "undoPoints", M{"entryId": first["id"]})
	if score(r2, ann) != 0 {
		t.Fatalf("undo after reload: Ann has %d", score(r2, ann))
	}
}

func TestLoadDropsQuestionInProgress(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(r *Room, ann tp)
		check func(t *testing.T, r *Room)
	}{
		{"buzzer queue", func(r *Room, ann tp) {
			mustPlay(t, r, ann, "buzz", nil)
		}, func(t *testing.T, r *Room) {
			if b := buzzerState(r); len(b["queue"].([]M)) != 0 || b["open"] != true {
				t.Fatalf("buzzers should be open and empty: %v", b)
			}
		}},
		{"multiple choice", func(r *Room, ann tp) {
			host(t, r, "setMode", M{"mode": "mc"})
			host(t, r, "mcStart", nil)
			mustPlay(t, r, ann, "answer", M{"choice": "B"})
		}, func(t *testing.T, r *Room) {
			mc := view(r, RoleHost, "")["mc"].(M)
			if mc["started"] != false || mc["open"] != false || mc["answered"] != 0 || mc["round"] != 1 {
				t.Fatalf("question should be gone: %v", mc)
			}
			host(t, r, "mcStart", nil) // the next one is Q2
			if mc := view(r, RoleHost, "")["mc"].(M); mc["round"] != 2 {
				t.Fatalf("round = %v", mc["round"])
			}
		}},
		{"lock in", func(r *Room, ann tp) {
			host(t, r, "setMode", M{"mode": "lockin"})
			host(t, r, "lockInStart", nil)
			mustPlay(t, r, ann, "lockIn", nil)
		}, func(t *testing.T, r *Room) {
			li := lockIn(r)
			if li["open"] != false || li["started"] != false || li["lockedIn"] != 0 || li["timer"].(M)["remainingMs"] != nil {
				t.Fatalf("countdown should be gone: %v", li)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := NewStore(time.Hour)
			r := mustCreate(t, s)
			ann := joinTP(t, r, "Ann")
			joinTP(t, r, "Bob")
			host(t, r, "startGame", nil)
			tc.setup(r, ann)
			tc.check(t, mustGet(t, reload(t, s), r.Code()))
		})
	}
}

func TestSaveAndLoadScoreboard(t *testing.T) {
	s := NewStore(time.Hour)
	r := mustCreateScoreboard(t, s)
	host(t, r, "addTeam", M{"name": "Owls\nFoxes"})
	ids := map[string]string{}
	for _, p := range r.players {
		ids[p.name] = p.id
	}
	host(t, r, "addRound", M{"name": "Music"})
	host(t, r, "awardPoints", M{"points": M{ids["Owls"]: 8.0, ids["Foxes"]: 5.0}})
	host(t, r, "addRound", M{"name": "Films"})
	host(t, r, "awardPoints", M{"points": M{ids["Owls"]: 2.0}})
	host(t, r, "setRound", M{"round": 0})
	host(t, r, "setScreen", M{"screen": "rounds"})
	before := sbState(r)

	r2 := mustGet(t, reload(t, s), r.Code())
	if after := sbState(r2); !reflect.DeepEqual(before, after) {
		t.Fatalf("scoreboard changed across save/load:\nbefore %v\nafter  %v", before, after)
	}
}

func TestLoadSkipsExpiredAndEndedRooms(t *testing.T) {
	s := NewStore(time.Hour)
	old, ended, fresh := mustCreate(t, s), mustCreate(t, s), mustCreate(t, s)
	old.mu.Lock()
	old.touched = time.Now().Add(-2 * time.Hour)
	old.mu.Unlock()
	host(t, ended, "endRoom", nil)
	s.Delete(ended.Code())

	s2 := reload(t, s)
	if s2.Len() != 1 {
		t.Fatalf("want only the fresh room, got %d rooms", s2.Len())
	}
	mustGet(t, s2, fresh.Code())
}

func TestLoadMissingAndBadFiles(t *testing.T) {
	dir := t.TempDir()
	s := NewStore(time.Hour)
	if n, err := s.Load(filepath.Join(dir, "nothing-yet.json")); n != 0 || err != nil {
		t.Fatalf("missing file: %d, %v", n, err)
	}
	for name, body := range map[string]string{
		"corrupt.json": `{"version": 1, "rooms": [`,
		"future.json":  `{"version": 99, "rooms": []}`,
		"nohost.json":  `{"version": 1, "rooms": [{"code": "ABCD", "touched": "` + time.Now().Format(time.RFC3339) + `"}]}`,
	} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := NewStore(time.Hour).Load(path); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}

func TestRunSaverWritesOnChangeAndOnStop(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "rooms.json")
	s := NewStore(time.Hour)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		s.RunSaver(ctx, path, 20*time.Millisecond, t.Logf)
		close(done)
	}()

	r := mustCreate(t, s)
	readsBack := func(want string) bool {
		data, _ := os.ReadFile(path)
		return strings.Contains(string(data), want)
	}
	deadline := time.Now().Add(2 * time.Second)
	for !readsBack(r.Code()) {
		if time.Now().After(deadline) {
			t.Fatal("new room never saved")
		}
		time.Sleep(10 * time.Millisecond)
	}

	// A change made just before shutdown still makes it into the file.
	joinTP(t, r, "Last-Minute Larry")
	cancel()
	<-done
	if !readsBack("Last-Minute Larry") {
		t.Fatal("final save on stop missing")
	}
	// Only the file itself is left behind, no temp files.
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Fatalf("leftover files: %v", entries)
	}
}

// loadEdited saves s, lets edit change the rooms in the file by hand, and loads
// the result into a fresh store.
func loadEdited(t *testing.T, s *Store, edit func(rooms []any)) (*Store, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "rooms.json")
	if err := s.Save(path); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var f map[string]any
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatal(err)
	}
	edit(f["rooms"].([]any))
	if data, err = json.Marshal(f); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	s2 := NewStore(time.Hour)
	_, err = s2.Load(path)
	return s2, err
}

func TestLoadRefusesRoomsThatMakeNoSense(t *testing.T) {
	for _, tc := range []struct{ field, value, want string }{
		{"kind", "Scoreboard", "unknown kind"}, // not "scoreboard"
		{"kind", "", "unknown kind"},
		{"mode", "karaoke", "unknown mode"},
		{"mode", "", "unknown mode"},
		{"mode", "scoreboard", "unknown mode"}, // not a mode of a game room
	} {
		s := NewStore(time.Hour)
		mustCreate(t, s)
		mustCreate(t, s)
		s2, err := loadEdited(t, s, func(rooms []any) { rooms[1].(map[string]any)[tc.field] = tc.value })
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s %q: %v, want %q", tc.field, tc.value, err, tc.want)
		}
		if s2.Len() != 0 { // the first room was fine, but it's all or nothing
			t.Errorf("%s %q: %d room(s) loaded despite the error", tc.field, tc.value, s2.Len())
		}
	}
}

func TestLoadKeepsSettingsWithinLimits(t *testing.T) {
	s := NewStore(time.Hour)
	r := mustCreate(t, s)
	ann := joinTP(t, r, "Ann")
	host(t, r, "adjustScore", M{"playerId": ann.id, "delta": 3})
	s2, err := loadEdited(t, s, func(rooms []any) {
		room := rooms[0].(map[string]any)
		for _, k := range []string{"points", "ownerPoints", "hardPenalty"} {
			room[k] = 999_999_999
		}
		for _, k := range []string{"penalty", "stealPoints", "answerSeconds", "logSeq"} {
			room[k] = -7
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	r2 := mustGet(t, s2, r.Code())
	if r2.points != maxScore || r2.ownerPoints != maxScore || r2.hardPenalty != maxScore ||
		r2.penalty != 0 || r2.stealPoints != 0 || r2.answerSeconds != 0 {
		t.Errorf("not within limits: %d %d %d / %d %d %d", r2.points, r2.ownerPoints, r2.hardPenalty, r2.penalty, r2.stealPoints, r2.answerSeconds)
	}
	// A new log entry never reuses an id, or Undo could hit the wrong one.
	host(t, r2, "adjustScore", M{"playerId": ann.id, "delta": 1})
	if log := hostLog(r2); log[0]["id"] == log[1]["id"] {
		t.Errorf("repeated log id: %v", log)
	}
}

// The limit is per change, so a total can really be above it. Loading must not
// change anyone's score.
func TestLoadKeepsScoresAboveTheLimit(t *testing.T) {
	s := NewStore(time.Hour)
	r := mustCreate(t, s)
	ann := joinTP(t, r, "Ann")
	for _, d := range []int{maxScore, maxScore, 5} {
		host(t, r, "adjustScore", M{"playerId": ann.id, "delta": d})
	}
	if got := score(mustGet(t, reload(t, s), r.Code()), ann); got != 2*maxScore+5 {
		t.Fatalf("score after loading = %d, want %d", got, 2*maxScore+5)
	}
}

func TestFinalResultsSurviveARestart(t *testing.T) {
	s := NewStore(time.Hour)
	r := mustCreate(t, s)
	ps := []tp{joinTP(t, r, "Ann"), joinTP(t, r, "Bob"), joinTP(t, r, "Cat"), joinTP(t, r, "Dan")}
	host(t, r, "startGame", nil)
	setScores(t, r, ps, 40, 30, 20, 10)
	host(t, r, "setMode", M{"mode": "final"})
	host(t, r, "finalReveal", nil)
	r2 := mustGet(t, reload(t, s), r.Code())
	if got := finalNames(view(r2, RoleDisplay, "")); !reflect.DeepEqual(got, []string{"Cat"}) {
		t.Fatalf("after a restart: %v, want just Cat", got)
	}
	host(t, r2, "finalReveal", nil)
	if got := finalNames(view(r2, RoleDisplay, "")); !reflect.DeepEqual(got, []string{"Bob", "Cat"}) {
		t.Fatalf("next place: %v", got)
	}
}
