package game

import (
	"testing"
	"time"
)

func lockIn(r *Room) M { return view(r, RoleDisplay, "")["lockin"].(M) }

func newLockInGame(t *testing.T, names ...string) (*Room, []tp) {
	t.Helper()
	r, ps := newGame(t, names...)
	host(t, r, "setMode", M{"mode": "lockin"})
	return r, ps
}

func TestLockInEndsEarlyWhenEveryoneIsDone(t *testing.T) {
	r, ps := newLockInGame(t, "Ann", "Bob")
	if err := play(r, ps[0], "lockIn", nil); err == nil {
		t.Fatal("locking in before the countdown starts should fail")
	}
	host(t, r, "lockInStart", nil)
	li := lockIn(r)
	if li["open"] != true || li["timer"].(M)["remainingMs"] == nil {
		t.Fatalf("round should be running with a countdown: %v", li)
	}

	mustPlay(t, r, ps[0], "lockIn", nil)
	mustPlay(t, r, ps[0], "lockIn", nil) // twice is harmless
	li = lockIn(r)
	if li["open"] != true || li["lockedIn"] != 1 || li["total"] != 2 {
		t.Fatalf("one of two locked in: %v", li)
	}
	if got := view(r, RolePlayer, ps[0].id)["lockin"].(M)["mine"]; got != true {
		t.Fatalf("Ann should see herself locked in, got %v", got)
	}

	// Changing your mind is allowed while the clock runs.
	mustPlay(t, r, ps[0], "lockIn", M{"done": false})
	if lockIn(r)["lockedIn"] != 0 {
		t.Fatal("un-locking should remove Ann")
	}

	mustPlay(t, r, ps[0], "lockIn", nil)
	mustPlay(t, r, ps[1], "lockIn", nil)
	li = lockIn(r)
	if li["open"] != false || li["ended"] != lockInAll || li["timer"].(M)["remainingMs"] != nil {
		t.Fatalf("everyone done should end the round: %v", li)
	}
	if err := play(r, ps[0], "lockIn", M{"done": false}); err == nil {
		t.Fatal("can't take it back after the round ended")
	}

	// The next question starts with nobody locked in.
	host(t, r, "lockInStart", nil)
	if li := lockIn(r); li["open"] != true || li["lockedIn"] != 0 || li["round"] != 2 {
		t.Fatalf("fresh round expected: %v", li)
	}
}

func TestLockInTimeRunsOut(t *testing.T) {
	r, ps := newLockInGame(t, "Ann", "Bob")
	host(t, r, "lockInStart", nil)
	mustPlay(t, r, ps[0], "lockIn", nil)
	// Pretend the whole time has passed rather than waiting it out.
	r.mu.Lock()
	r.liOpenAt = time.Now().Add(-time.Duration(r.liSeconds) * time.Second)
	r.scheduleExpiry()
	r.mu.Unlock()
	waitFor(t, r, 2*time.Second, func() bool { return lockIn(r)["open"] == false })
	if li := lockIn(r); li["ended"] != lockInTime || li["lockedIn"] != 1 {
		t.Fatalf("time's up expected, Ann still shown locked in: %v", li)
	}
	if err := play(r, ps[1], "lockIn", nil); err == nil {
		t.Fatal("locking in after time's up should fail")
	}
}

func TestLockInHostEndsAndModeSwitch(t *testing.T) {
	r, _ := newLockInGame(t, "Ann")
	if hostErr(r, "lockInEnd", nil) == nil {
		t.Fatal("ending with no countdown should fail")
	}
	host(t, r, "lockInStart", nil)
	host(t, r, "lockInEnd", nil)
	if li := lockIn(r); li["open"] != false || li["ended"] != lockInHost {
		t.Fatalf("host end expected: %v", li)
	}

	host(t, r, "lockInStart", nil)
	host(t, r, "setMode", M{"mode": "break"})
	if lockIn(r)["open"] != false {
		t.Fatal("leaving the mode should stop the countdown")
	}
	if hostErr(r, "lockInStart", nil) == nil {
		t.Fatal("starting outside lock-in mode should fail")
	}
}

func TestLockInKickLastHoldout(t *testing.T) {
	r, ps := newLockInGame(t, "Ann", "Bob")
	host(t, r, "lockInStart", nil)
	mustPlay(t, r, ps[0], "lockIn", nil)
	host(t, r, "kick", M{"playerId": ps[1].id})
	if li := lockIn(r); li["open"] != false || li["ended"] != lockInAll {
		t.Fatalf("removing the only one left should end the round: %v", li)
	}
}

func TestLockInSeconds(t *testing.T) {
	r, _ := newLockInGame(t, "Ann")
	if got := lockIn(r)["seconds"]; got != defaultLockInSeconds {
		t.Fatalf("default = %v", got)
	}
	// A slice, not a map: the order matters, the last one is the time the countdown uses.
	for _, c := range []struct {
		in   any
		want int
	}{{5, 15}, {9999, 600}, {90, 90}, {"120", 120}} {
		host(t, r, "lockInSetSeconds", M{"seconds": c.in})
		if got := lockIn(r)["seconds"]; got != c.want {
			t.Fatalf("seconds %v -> %v, want %d", c.in, got, c.want)
		}
	}
	host(t, r, "lockInStart", nil)
	if hostErr(r, "lockInSetSeconds", M{"seconds": 30}) == nil {
		t.Fatal("can't change the time mid-countdown")
	}
	if ms := lockIn(r)["timer"].(M)["remainingMs"].(int64); ms <= 110_000 || ms > 120_000 {
		t.Fatalf("remainingMs = %d, want about 120s", ms)
	}
}

func TestLockInNotInLobby(t *testing.T) {
	r := newRoom("TEST")
	if _, err := r.Join("Ann"); err != nil {
		t.Fatal(err)
	}
	if hostErr(r, "lockInStart", nil) == nil {
		t.Fatal("lock in shouldn't start before the game does")
	}
}
