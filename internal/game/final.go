package game

import "sort"

// The end of the game: "final" mode shows the final standings. The podium
// (everyone ranked 1st to 3rd, ties sharing a place) is announced one place at a
// time, 3rd place first, each time the host presses "Reveal next". Everyone
// below the podium appears only after the winner, so nobody can work out the
// top 3 by who's missing.
//
// The presenter and the phones get nothing about a place until it's announced:
// no names, scores or ranks, so not even a tie gives anything away.
//
// What's been announced is kept by player, not as a number of places. The host
// can still correct scores here, and that can change who holds which place: it
// must never announce someone by itself, or take back someone already announced.

const podiumPlaces = 3

type placing struct {
	p    *player
	rank int // 1-based; tied scores share a rank (1, 1, 3, ...)
}

// placings ranks every player by score, highest first. Ties keep join order.
// Caller holds r.mu.
func (r *Room) placings() []placing {
	out := make([]placing, 0, len(r.order))
	for _, id := range r.order {
		out = append(out, placing{p: r.players[id]})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].p.score > out[j].p.score })
	for i := range out {
		if i > 0 && out[i].p.score == out[i-1].p.score {
			out[i].rank = out[i-1].rank
		} else {
			out[i].rank = i + 1
		}
	}
	return out
}

// podiumSteps lists the podium ranks in the order they're announced: lowest
// place first, the winner last. With ties at the top, e.g. ranks 1, 1, 3, it's
// [3, 1].
func podiumSteps(ps []placing) []int {
	var steps []int
	for i := len(ps) - 1; i >= 0; i-- {
		rk := ps[i].rank
		if rk <= podiumPlaces && (len(steps) == 0 || steps[len(steps)-1] != rk) {
			steps = append(steps, rk)
		}
	}
	return steps
}

// stepsLeft is podiumSteps without the places that are out already.
func (r *Room) stepsLeft(ps []placing) []int {
	hidden := make([]placing, 0, len(ps))
	for _, pl := range ps {
		if !r.finalShown[pl.p.id] {
			hidden = append(hidden, pl)
		}
	}
	return podiumSteps(hidden)
}

// revealPlace announces the next podium place, or every place. With the last
// one, everybody's place is out and stays out.
func (r *Room) revealPlace(all bool) {
	ps := r.placings()
	left := r.stepsLeft(ps)
	for _, pl := range ps {
		if all || len(left) <= 1 || pl.rank == left[0] {
			r.finalShown[pl.p.id] = true
		}
	}
	r.finalDone = all || len(left) <= 1
}

// finalOver reports whether there's nobody left to announce. It doesn't go by
// the podium: a correction can move the last hidden player off it, and that
// must not announce them.
func (r *Room) finalOver() bool {
	if r.finalDone {
		return true
	}
	for _, id := range r.order {
		if !r.finalShown[id] {
			return false
		}
	}
	return true
}

// finalRevealedIDs is the set of players whose final place is announced.
// Caller holds r.mu.
func (r *Room) finalRevealedIDs() map[string]bool {
	out := make(map[string]bool, len(r.order))
	for _, id := range r.order {
		if r.finalShown[id] || r.finalDone {
			out[id] = true
		}
	}
	return out
}

// finalView is the "final" block of the state: the standings, best first.
// Hosts see every place; others get only the places announced so far.
func (r *Room) finalView(role string) M {
	ps := r.placings()
	steps, left := podiumSteps(ps), r.stepsLeft(ps)
	done := r.finalOver()
	if done {
		left = nil
	}
	revealed := r.finalRevealedIDs()
	places := make([]M, 0, len(ps))
	for _, pl := range ps {
		if !revealed[pl.p.id] && role != RoleHost {
			continue
		}
		places = append(places, M{
			"rank": pl.rank, "revealed": revealed[pl.p.id],
			"id": pl.p.id, "name": pl.p.name, "score": pl.p.score, "avatar": pl.p.avatar.view(),
		})
	}
	f := M{"places": places, "done": done}
	if role == RoleHost {
		// The place the next "Reveal" announces. None while not done: the podium
		// is out, and it announces everyone below.
		var next any
		if len(left) > 0 {
			next = left[0]
		}
		f["next"], f["shown"], f["steps"] = next, len(steps)-len(left), len(steps)
	} else {
		// "And the winner is…" only when that can't hint at a tie on the podium.
		f["winnerNext"] = len(left) > 0 && left[0] == 1 && len(steps) == min(podiumPlaces, len(ps))
	}
	return f
}
