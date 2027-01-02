package game

import (
	"fmt"
	"strings"
)

// Room kinds.
const (
	// KindGame is the full game: contestants join on their phones.
	KindGame = "game"
	// KindScoreboard is for ordinary trivia nights: the host types in team
	// names, names each round and enters the points; nobody joins on a phone.
	// The presenter screen shows the standings or a round-by-round table.
	KindScoreboard = "scoreboard"
)

const (
	maxRounds       = 100
	maxRoundNameLen = 40
)

// Presenter screen views for a scoreboard room.
var screens = map[string]bool{"standings": true, "rounds": true, "hidden": true}

func (r *Room) makeScoreboard() {
	r.kind = KindScoreboard
	r.mode = "scoreboard"
	r.screen = "standings"
	r.buzzOpen = false
}

// scoreboardAction runs a host command in a scoreboard room. Caller holds r.mu.
func (r *Room) scoreboardAction(action string, data M) error {
	switch action {
	case "addTeam":
		// One name, or several separated by new lines.
		names := splitNames(data["name"])
		if len(names) == 0 {
			return errBad("Please enter a team name")
		}
		// Check them all first so a bad name doesn't leave half the list added.
		if len(r.players)+len(names) > maxPlayers {
			return errBad("That's more teams than a room can hold")
		}
		seen := map[string]bool{}
		for _, n := range names {
			k := strings.ToLower(n)
			if seen[k] || r.nameTaken(n, "") {
				return errBad(n + " is already on the scoreboard")
			}
			seen[k] = true
		}
		for _, n := range names {
			if _, err := r.addPlayer(n, ""); err != nil {
				return err
			}
		}
	case "renameTeam":
		p, err := r.player(data["playerId"])
		if err != nil {
			return err
		}
		name := CleanText(data["name"], maxNameLen)
		if name == "" {
			return errBad("Please enter a team name")
		}
		if r.nameTaken(name, p.id) {
			return errBad("That name is already taken in this room")
		}
		p.name = name
	case "kick":
		id, _ := data["playerId"].(string)
		r.removePlayer(id)
	case "addRound":
		name := CleanText(data["name"], maxRoundNameLen)
		if name == "" {
			name = fmt.Sprintf("Round %d", len(r.rounds)+1)
		}
		if len(r.rounds) >= maxRounds {
			return errBad("That's a lot of rounds - no more can be added")
		}
		r.rounds = append(r.rounds, name)
		r.curRound = len(r.rounds) - 1
	case "setRound":
		// -1 means "no round": points then count towards no round.
		i := toInt(data["round"], -2, -2, maxRounds)
		if i < -1 || i >= len(r.rounds) {
			return errBad("Round not found")
		}
		r.curRound = i
	case "renameRound":
		i := toInt(data["round"], -1, -1, maxRounds)
		name := CleanText(data["name"], maxRoundNameLen)
		if i < 0 || i >= len(r.rounds) {
			return errBad("Round not found")
		}
		if name == "" {
			return errBad("Please enter a round name")
		}
		r.rounds[i] = name
	case "awardPoints":
		// points: {teamId: n, ...} for the current round, applied together.
		pts, _ := data["points"].(map[string]any)
		for _, id := range r.order { // join order keeps the log tidy
			if v, ok := pts[id]; ok {
				r.addPoints(r.players[id], toInt(v, 0, -maxScore, maxScore), r.roundReason(""))
			}
		}
	case "adjustScore":
		p, err := r.player(data["playerId"])
		if err != nil {
			return err
		}
		r.addPoints(p, toInt(data["delta"], 0, -maxScore, maxScore), r.roundReason(""))
	case "setScore":
		p, err := r.player(data["playerId"])
		if err != nil {
			return err
		}
		to := toInt(data["score"], p.score, -maxScore, maxScore)
		r.addPoints(p, to-p.score, r.roundReason(fmt.Sprintf("set total to %d", to)))
	case "resetScores":
		for _, id := range r.order {
			p := r.players[id]
			r.addPointsIn(p, -p.score, "Scores reset", 0)
		}
		r.tally = map[string]map[int]int{} // a fresh round-by-round table too
	case "undoPoints":
		return r.undoPoints(toInt(data["entryId"], 0, 0, 1<<31-1))
	case "setScreen":
		v, _ := data["screen"].(string)
		if !screens[v] {
			return errBad("Unknown screen")
		}
		r.screen = v
	case "endRoom":
		r.closed = true
	default:
		return errBad("That isn't available in a scoreboard room")
	}
	return nil
}

// roundReason labels a scoreboard log entry with the current round.
func (r *Room) roundReason(extra string) string {
	s := "No round"
	if r.curRound >= 0 {
		s = r.rounds[r.curRound]
	}
	if extra != "" {
		s += ": " + extra
	}
	return s
}

func splitNames(v any) []string {
	raw, _ := v.(string)
	var out []string
	start := 0
	for i := 0; i <= len(raw); i++ {
		if i == len(raw) || raw[i] == '\n' {
			if n := CleanText(raw[start:i], maxNameLen); n != "" {
				out = append(out, n)
			}
			start = i + 1
		}
	}
	return out
}

// scoreboardView is the state of a scoreboard room. Host and presenter see the
// same thing, except that only the host gets the full point log, and hidden
// scores are left out of what the presenter is sent: anyone with the room code
// can open that page.
func (r *Room) scoreboardView(role string) M {
	hide := r.screen == "hidden" && role != RoleHost
	teams := make([]M, 0, len(r.order))
	for _, id := range r.order {
		p := r.players[id]
		if hide {
			teams = append(teams, M{"id": p.id, "name": p.name, "score": nil})
			continue
		}
		byRound := make([]int, len(r.rounds))
		for i := range byRound {
			byRound[i] = r.tally[id][i+1]
		}
		teams = append(teams, M{
			"id": p.id, "name": p.name, "score": p.score,
			"rounds": byRound, "other": r.tally[id][0],
		})
	}
	var current any
	if r.curRound >= 0 {
		current = r.curRound
	}
	rounds := append([]string{}, r.rounds...)
	state := M{
		"code":    r.code,
		"kind":    r.kind,
		"mode":    r.mode,
		"players": teams,
		"rounds":  rounds,
		"round":   current,
		"screen":  r.screen,
	}
	switch role {
	case RoleHost:
		state["log"] = r.logView("", maxLogEntries)
	case RoleDisplay:
		state["log"] = []M{}
	default:
		return M{"ended": true, "reason": "kicked"}
	}
	return state
}
