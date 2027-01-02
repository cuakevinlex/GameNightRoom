package game

import (
	"reflect"
	"testing"
	"time"
)

func setScores(t *testing.T, r *Room, ps []tp, scores ...int) {
	t.Helper()
	for i, sc := range scores {
		host(t, r, "setScore", M{"playerId": ps[i].id, "score": float64(sc)})
	}
}

// finalNames lists the names in a final view's places ("?" for ones the host hasn't revealed yet).
func finalNames(v M) []string {
	out := []string{}
	for _, e := range v["final"].(M)["places"].([]M) {
		n := e["name"].(string)
		if e["revealed"] != true {
			n = "?" + n
		}
		out = append(out, n)
	}
	return out
}

func TestHideScores(t *testing.T) {
	r, ps := newGame(t, "Ann", "Bob")
	setScores(t, r, ps, 10, 20)
	host(t, r, "setHideScores", M{"hide": true})

	r.mu.Lock()
	hv, dv, pv := r.view(RoleHost, ""), r.view(RoleDisplay, ""), r.view(RolePlayer, ps[0].id)
	r.mu.Unlock()

	if got := hv["players"].([]M)[1]["score"]; got != 20 {
		t.Fatalf("host should still see scores, got %v", got)
	}
	if len(hv["log"].([]M)) == 0 {
		t.Fatal("host should still see the log")
	}
	for _, v := range []M{dv, pv} {
		for _, p := range v["players"].([]M) {
			if p["score"] != nil {
				t.Fatalf("score leaked: %v", p)
			}
		}
		if v["hideScores"] != true {
			t.Fatal("hideScores flag missing")
		}
	}
	if len(dv["log"].([]M)) != 0 {
		t.Fatal("presenter log should be empty while scores are hidden")
	}
	if pv["me"].(M)["score"] != nil {
		t.Fatal("player's own score should be hidden")
	}

	host(t, r, "setHideScores", M{"hide": false})
	r.mu.Lock()
	dv = r.view(RoleDisplay, "")
	r.mu.Unlock()
	if dv["players"].([]M)[1]["score"] != 20 {
		t.Fatal("scores should be back after unhiding")
	}
}

func TestPodiumSteps(t *testing.T) {
	ranks := func(rs ...int) []placing {
		out := make([]placing, len(rs))
		for i, rk := range rs {
			out[i].rank = rk
		}
		return out
	}
	cases := []struct {
		in   []placing
		want []int
	}{
		{ranks(1, 2, 3, 4, 5), []int{3, 2, 1}},
		{ranks(1, 1, 3, 4), []int{3, 1}},
		{ranks(1, 2, 2, 4), []int{2, 1}},
		{ranks(1, 1, 1), []int{1}},
		{ranks(1, 2), []int{2, 1}},
		{ranks(1), []int{1}},
		{nil, nil},
	}
	for _, c := range cases {
		if got := podiumSteps(c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("podiumSteps(%v) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestFinalRevealOrder(t *testing.T) {
	r, ps := newGame(t, "Ann", "Bob", "Cat", "Dan", "Eve")
	setScores(t, r, ps, 30, 50, 10, 40, 20) // Bob 50, Dan 40, Ann 30, Eve 20, Cat 10

	if err := hostErr(r, "finalReveal", nil); err == nil {
		t.Fatal("reveal should need final mode")
	}
	host(t, r, "setHideScores", M{"hide": true})
	host(t, r, "setMode", M{"mode": "final"})

	view := func(role, pid string) M {
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.view(role, pid)
	}
	// Nothing at all reaches the presenter or phones before the first reveal,
	// not even who's below the podium (that would give the top 3 away).
	if got := finalNames(view(RoleDisplay, "")); len(got) != 0 {
		t.Fatalf("start: %v", got)
	}
	if got := finalNames(view(RoleHost, "")); !reflect.DeepEqual(got, []string{"?Bob", "?Dan", "?Ann", "?Eve", "?Cat"}) {
		t.Fatalf("host: %v", got)
	}
	for _, pid := range []string{ps[1].id, ps[4].id} { // Bob (1st), Eve (4th)
		pv := view(RolePlayer, pid)
		for _, p := range pv["players"].([]M) {
			if p["score"] != nil {
				t.Fatalf("score leaked: %v", p)
			}
		}
		if pv["me"].(M)["score"] != nil || len(finalNames(pv)) != 0 {
			t.Fatal("a player learned something before any reveal")
		}
	}

	host(t, r, "finalReveal", nil)
	if got := finalNames(view(RoleDisplay, "")); !reflect.DeepEqual(got, []string{"Ann"}) {
		t.Fatalf("after 3rd: %v", got)
	}
	host(t, r, "finalReveal", nil)
	if f := view(RoleDisplay, "")["final"].(M); f["winnerNext"] != true || f["done"] != false {
		t.Fatalf("before the winner: %v", f)
	}
	if got := finalNames(view(RoleDisplay, "")); !reflect.DeepEqual(got, []string{"Dan", "Ann"}) {
		t.Fatalf("after 2nd: %v", got)
	}
	host(t, r, "finalReveal", nil)
	fv := view(RoleDisplay, "")
	if got := finalNames(fv); !reflect.DeepEqual(got, []string{"Bob", "Dan", "Ann", "Eve", "Cat"}) {
		t.Fatalf("after all: %v", got)
	}
	if f := fv["final"].(M); f["done"] != true || f["next"] != nil {
		t.Fatalf("final block: %v", f)
	}
	if hf := view(RoleHost, "")["final"].(M); hf["shown"] != 3 || hf["next"] != nil {
		t.Fatalf("host final block: %v", hf)
	}
	if got := view(RolePlayer, ps[1].id)["me"].(M)["score"]; got != 50 {
		t.Fatalf("Bob should see his score once revealed, got %v", got)
	}
	host(t, r, "finalReveal", nil) // extra presses are harmless

	// Leaving and coming back starts the announcement over.
	host(t, r, "setMode", M{"mode": "break"})
	if dv := view(RoleDisplay, ""); dv["final"] != nil || dv["players"].([]M)[1]["score"] != nil {
		t.Fatal("back in play: no final block, and scores hidden again")
	}
	host(t, r, "setMode", M{"mode": "final"})
	host(t, r, "finalReveal", M{"all": true})
	if got := finalNames(view(RoleDisplay, "")); got[0] != "Bob" {
		t.Fatalf("reveal all: %v", got)
	}
}

func TestFinalTiesAndPlay(t *testing.T) {
	r, ps := newGame(t, "Ann", "Bob", "Cat")
	setScores(t, r, ps, 10, 10, 5)
	host(t, r, "buzzReset", nil)
	host(t, r, "setMode", M{"mode": "final"})
	r.mu.Lock()
	f := r.view(RoleHost, "")["final"].(M)
	r.mu.Unlock()
	if f["steps"] != 2 || f["next"] != 3 {
		t.Fatalf("ties: %v", f)
	}
	places := f["places"].([]M)
	if places[0]["rank"] != 1 || places[1]["rank"] != 1 || places[2]["rank"] != 3 {
		t.Fatalf("ranks: %v", places)
	}
	// After 3rd is revealed the winner is next, but the presenter mustn't say so:
	// skipping 2nd would give away the tie.
	host(t, r, "finalReveal", nil)
	r.mu.Lock()
	df := r.view(RoleDisplay, "")["final"].(M)
	r.mu.Unlock()
	if df["winnerNext"] != false || len(df["places"].([]M)) != 1 {
		t.Fatalf("tie leaked: %v", df)
	}
	if err := play(r, ps[0], "buzz", nil); err == nil {
		t.Fatal("buzzers should be off once the game is over")
	}
	if err := play(r, ps[0], "avatar", M{"avatar": M{}}); err == nil {
		t.Fatal("looks can't change on the results screen")
	}
}

// Correcting a score can change who holds which place. That never announces
// anyone by itself, and never takes back someone who is already out.
func TestFinalCorrectionsAnnounceNobody(t *testing.T) {
	r, ps := newGame(t, "Ann", "Bob", "Cat", "Dan")
	setScores(t, r, ps, 40, 30, 20, 10)
	host(t, r, "setMode", M{"mode": "final"})
	onScreen := func(want ...string) {
		t.Helper()
		if got := finalNames(view(r, RoleDisplay, "")); !reflect.DeepEqual(got, want) {
			t.Fatalf("on screen: %v, want %v", got, want)
		}
	}
	next := func() any { return view(r, RoleHost, "")["final"].(M)["next"] }

	host(t, r, "finalReveal", nil)
	onScreen("Cat")
	host(t, r, "setScore", M{"playerId": ps[2].id, "score": 30}) // now level with Bob
	onScreen("Cat")
	if next() != 2 {
		t.Fatalf("next = %v, want 2nd place", next())
	}
	host(t, r, "setScore", M{"playerId": ps[2].id, "score": 5}) // below Dan, who is now 3rd
	onScreen("Cat")
	if next() != 3 {
		t.Fatalf("next = %v, want 3rd place", next())
	}
	host(t, r, "finalReveal", nil)
	onScreen("Dan", "Cat")
	host(t, r, "finalReveal", nil)
	onScreen("Bob", "Dan", "Cat")
	host(t, r, "finalReveal", nil)
	onScreen("Ann", "Bob", "Dan", "Cat")

	// Once everyone is out, they stay out, whatever is corrected.
	host(t, r, "setScore", M{"playerId": ps[2].id, "score": 50})
	onScreen("Cat", "Ann", "Bob", "Dan")
	if f := view(r, RoleHost, "")["final"].(M); f["next"] != nil || f["shown"] != 3 {
		t.Fatalf("host: %v", f)
	}
}

// The last hidden player on the podium can be corrected off it. They and everyone
// below still wait for the host, also after a restart.
func TestFinalCorrectionOffThePodium(t *testing.T) {
	s := NewStore(time.Hour)
	r := mustCreate(t, s)
	var ps []tp
	for _, n := range []string{"Win", "Zoe", "Xan", "Yas", "Dan"} {
		ps = append(ps, joinTP(t, r, n))
	}
	host(t, r, "startGame", nil)
	setScores(t, r, ps, 40, 30, 20, 20, 10)
	host(t, r, "setMode", M{"mode": "final"})
	host(t, r, "finalReveal", nil) // Xan and Yas
	host(t, r, "finalReveal", nil) // Zoe
	host(t, r, "setScore", M{"playerId": ps[0].id, "score": 5})

	check := func(r *Room, done bool, want ...string) {
		t.Helper()
		v := view(r, RoleDisplay, "")
		if got := finalNames(v); !reflect.DeepEqual(got, want) || v["final"].(M)["done"] != done {
			t.Fatalf("on screen: %v (done %v), want %v (%v)", got, v["final"].(M)["done"], want, done)
		}
		if f := view(r, RoleHost, "")["final"].(M); f["next"] != nil || f["done"] != done {
			t.Fatalf("host: %v", f)
		}
	}
	check(r, false, "Zoe", "Xan", "Yas")
	check(mustGet(t, reload(t, s), r.Code()), false, "Zoe", "Xan", "Yas")

	host(t, r, "finalReveal", nil)
	check(r, true, "Zoe", "Xan", "Yas", "Dan", "Win")
	joinTP(t, r, "Late") // doesn't start the announcement again
	check(r, true, "Zoe", "Xan", "Yas", "Dan", "Win", "Late")
	check(mustGet(t, reload(t, s), r.Code()), true, "Zoe", "Xan", "Yas", "Dan", "Win", "Late")
}

func TestFinalNeedsStartedGame(t *testing.T) {
	r := newRoom("TEST")
	if _, err := r.Join("Ann"); err != nil {
		t.Fatal(err)
	}
	if err := hostErr(r, "setMode", M{"mode": "final"}); err == nil {
		t.Fatal("can't end a game that hasn't started")
	}
}
