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

// placeRevealed reports whether a player at rank rk is announced yet.
// Below the podium, that's once the winner is.
func placeRevealed(rk int, steps []int, shown int) bool {
	if rk > podiumPlaces {
		return shown >= len(steps)
	}
	for i := 0; i < shown && i < len(steps); i++ {
		if steps[i] == rk {
			return true
		}
	}
	return false
}

// finalRevealedIDs is the set of players whose final place is announced.
// Caller holds r.mu.
func (r *Room) finalRevealedIDs() map[string]bool {
	ps := r.placings()
	steps := podiumSteps(ps)
	out := make(map[string]bool, len(ps))
	for _, pl := range ps {
		if placeRevealed(pl.rank, steps, r.finalShown) {
			out[pl.p.id] = true
		}
	}
	return out
}

// finalView is the "final" block of the state: the standings, best first.
// Hosts see every place; others get only the places announced so far.
func (r *Room) finalView(role string) M {
	ps := r.placings()
	steps := podiumSteps(ps)
	shown := min(r.finalShown, len(steps))
	places := make([]M, 0, len(ps))
	for _, pl := range ps {
		revealed := placeRevealed(pl.rank, steps, shown)
		if !revealed && role != RoleHost {
			continue
		}
		places = append(places, M{
			"rank": pl.rank, "revealed": revealed,
			"id": pl.p.id, "name": pl.p.name, "score": pl.p.score, "avatar": pl.p.avatar.view(),
		})
	}
	done := shown >= len(steps)
	f := M{"places": places, "done": done}
	if role == RoleHost {
		var next any // the place the next "Reveal" announces
		if !done {
			next = steps[shown]
		}
		f["next"], f["shown"], f["steps"] = next, shown, len(steps)
	} else {
		// "And the winner is…" only when that can't hint at a tie on the podium.
		f["winnerNext"] = !done && steps[shown] == 1 && len(steps) == min(podiumPlaces, len(ps))
	}
	return f
}
