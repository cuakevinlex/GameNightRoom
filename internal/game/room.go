// Package game holds the game state and rules. It knows nothing about HTTP.
package game

import (
	"strings"
	"sync"
	"time"
)

const (
	codeAlphabet   = "ABCDEFGHJKLMNPQRSTUVWXYZ" // no I or O, they look like 1 and 0
	codeLength     = 4
	maxPlayers     = 500
	maxScore       = 1_000_000
	maxNameLen     = 24
	minChoices     = 2
	maxChoices     = 7 // A-G
	defaultChoices = 4

	// Between these, updates caused by contestants are merged (see updateGap).
	minUpdateGap = 100 * time.Millisecond
	maxUpdateGap = time.Second
)

// gameModes are the modes of a game room (see Room.mode).
var gameModes = map[string]bool{
	"lobby": true, "buzzer": true, "hard": true, "mc": true, "lockin": true, "break": true, "final": true,
}

// allChoices are the possible multiple-choice letters; a question uses the first mcChoices of them.
var allChoices = []string{"A", "B", "C", "D", "E", "F", "G"}

// Roles that can watch a room.
const (
	RoleHost    = "host"
	RolePlayer  = "player"
	RoleDisplay = "display"
)

type player struct {
	id, name, token string
	device          string // random id the contestant's browser keeps (see JoinFrom)
	score           int
	avatar          avatar
	conns           int       // open live connections; > 0 means "online"
	seen            time.Time // when their phone last gave a sign of life (see Watcher.SilentFor)
}

type buzz struct {
	id        string
	at        time.Time
	status    string    // "", "correct" or "wrong"
	turnStart time.Time // when this player became the one answering (zero until then)
	timedOut  bool      // marked wrong because their answer time ran out
}

// Room is one game. All exported methods are safe for concurrent use.
type Room struct {
	mu        sync.Mutex
	changedCh chan struct{} // closed and replaced to wake all watchers
	wokeAt    time.Time     // when that last happened
	wakeTimer *time.Timer   // a wake-up being held back during a burst (see wakeSoon)
	watchers  int           // open live connections of every role
	onChange  func()        // set by the Store: asks for the rooms to be saved (must not block)

	code      string
	kind      string // KindGame or KindScoreboard (see scoreboard.go)
	hostToken string
	version   int // bumps on every change
	connSeq   int // bumps when a phone connects or drops; only the host's page shows that
	closed    bool
	touched   time.Time

	players map[string]*player
	order   []string          // player ids in join order
	tokens  map[string]string // player token -> player id

	// "lobby" (the waiting room before the game starts), "buzzer", "hard" (expert
	// round: buzzer with a round owner), "mc", "lockin" (a countdown that ends
	// early once everyone says they're done, see lockin.go), "break" (scores
	// only), or "final" (the game is over and the winners are announced, see final.go).
	mode    string
	points  int // awarded for a correct answer
	penalty int // deducted for a wrong answer (buzzer, and wrong picks in multiple choice)

	buzzRound int
	buzzOpen  bool
	buzzes    []*buzz // arrival order

	// Expert round ("hard" mode): the round belongs to one player. They score ownerPoints;
	// anyone else who answers correctly has stolen it and scores stealPoints.
	owner       string // player id; "" = nobody picked yet
	ownerPoints int
	stealPoints int
	hardPenalty int // deducted for any wrong answer in an expert round (owner or stealer)

	answerSeconds int         // time limit per answerer; 0 = no timer
	autoWrong     bool        // running out of time counts as a wrong answer
	expiry        *time.Timer // fires when time runs out (buzzer auto-wrong, or multiple-choice auto-lock)

	banned     []*ban // contestants the host removed; they can't join again
	banSeq     int
	locked     bool            // no new contestants can join (anyone already in can still reconnect)
	hideScores bool            // presenter and phones don't see anyone's score (the host still does)
	finalShown map[string]bool // "final" mode: the players whose place has been announced
	finalDone  bool            // "final" mode: the last place has been announced, so everyone is out

	pointLog []*logEntry // every score change, oldest first (see pointlog.go)
	logSeq   int

	mcRound   int
	mcStarted bool
	mcChoices int // how many letters this question has (2-7, i.e. A-B up to A-G)
	mcOpen    bool
	mcOpenAt  time.Time         // when answers (re)opened; the answer timer counts from here
	mcOpenSeq int               // bumps on every (re)open so clients restart their countdown
	mcOneShot bool              // "one answer only": a player's first pick is final
	mcAnswers map[string]string // player id -> choice
	mcCorrect string
	mcScored  []*logEntry // the points the reveal gave and took, in case it was the wrong letter

	// "Lock in" mode (see lockin.go).
	liRound   int
	liStarted bool
	liOpen    bool
	liOpenAt  time.Time       // when the round started; the countdown counts from here
	liSeconds int             // the round's time limit (minLockInSeconds to maxLockInSeconds)
	liDone    map[string]bool // player id -> locked in this round
	liEnded   string          // why the last round ended: lockInAll, lockInTime or lockInHost

	// Scoreboard rooms only (see scoreboard.go).
	rounds   []string               // round names, in order
	curRound int                    // index into rounds; -1 = no round yet
	tally    map[string]map[int]int // team id -> round number (1-based; 0 = no round) -> points
	screen   string                 // what the presenter shows: "standings", "rounds" or "hidden"
}

func newRoom(code string) *Room {
	r := &Room{
		changedCh:     make(chan struct{}),
		code:          code,
		kind:          KindGame,
		curRound:      -1,
		tally:         map[string]map[int]int{},
		hostToken:     randomToken(18),
		touched:       time.Now(),
		players:       map[string]*player{},
		tokens:        map[string]string{},
		mode:          "lobby",
		points:        10,
		penalty:       5,
		answerSeconds: defaultAnswerSeconds,
		ownerPoints:   5,
		stealPoints:   10,
		hardPenalty:   5,
		mcChoices:     defaultChoices,
		mcAnswers:     map[string]string{},
		liSeconds:     defaultLockInSeconds,
		liDone:        map[string]bool{},
		finalShown:    map[string]bool{},
	}
	r.resetBuzzer(true)
	return r
}

// Code is the room's join code.
func (r *Room) Code() string { return r.code }

// HostToken is the secret that lets the room's creator control it.
func (r *Room) HostToken() string { return r.hostToken }

// Closed reports whether the room has ended.
func (r *Room) Closed() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.closed
}

// IsHost reports whether token is this room's host token.
func (r *Room) IsHost(token string) bool { return tokenEqual(token, r.hostToken) }

// Join adds a contestant and returns their id and secret token.
func (r *Room) Join(rawName any) (M, error) { return r.JoinFrom(rawName, nil) }

// JoinFrom is Join with the id of the contestant's browser (a random string it
// keeps in local storage), so someone the host removed can't simply join again.
func (r *Room) JoinFrom(rawName, rawDevice any) (M, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.kind == KindScoreboard {
		return nil, errBad("This room is a scoreboard - the host enters the teams, so there's nothing to join")
	}
	device := CleanText(rawDevice, maxDeviceLen)
	if r.isBanned(CleanText(rawName, maxNameLen), device) {
		return nil, &Error{"The host removed you from this room", KindForbidden}
	}
	if r.locked {
		return nil, errBad("This room is locked - the host isn't letting anyone else join")
	}
	token := randomToken(18)
	p, err := r.addPlayer(rawName, token)
	if err != nil {
		return nil, err
	}
	p.device = device
	r.changedByPlayer()
	return M{"playerId": p.id, "playerToken": token, "name": p.name}, nil
}

// addPlayer adds a contestant (or a scoreboard team, with no token). Caller holds r.mu.
func (r *Room) addPlayer(rawName any, token string) (*player, error) {
	name := CleanText(rawName, maxNameLen)
	if name == "" {
		return nil, errBad("Please enter a name")
	}
	if len(r.players) >= maxPlayers {
		return nil, errBad("This room is full")
	}
	if r.nameTaken(name, "") {
		return nil, errBad("That name is already taken in this room")
	}
	pid := randomHex(4)
	for r.players[pid] != nil {
		pid = randomHex(4)
	}
	p := &player{id: pid, name: name, token: token, avatar: randomAvatar()}
	r.players[pid] = p
	r.order = append(r.order, pid)
	if token != "" {
		r.tokens[token] = pid
	}
	return p, nil
}

// nameTaken reports whether another player (not except) already uses name.
func (r *Room) nameTaken(name, except string) bool {
	for _, p := range r.players {
		if p.id != except && strings.EqualFold(p.name, name) {
			return true
		}
	}
	return false
}

// close ends the room and wakes every watcher.
func (r *Room) close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.closed {
		r.closed = true
		r.scheduleExpiry() // stops any running timer
		r.changed()
	}
}

// Version is a number that grows with every change. A player's state carries it
// too, so a phone can tell whether an update already includes what it just did.
func (r *Room) Version() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.version
}

// --- helpers below expect r.mu to be held ---------------------------------

// changed records a change and sends it to every screen at once. It's for what
// the host does and for clocks running out.
func (r *Room) changed() {
	r.version++
	r.touched = time.Now()
	r.wake()
	r.save()
}

// changedByPlayer is changed for what contestants do. Lots of them can act at
// the same moment, and every change goes to every screen, so a burst is sent as
// a few updates instead of one per tap (see wakeSoon).
func (r *Room) changedByPlayer() {
	r.version++
	r.touched = time.Now()
	r.wakeSoon()
	r.save()
}

// connChanged is for a phone connecting or dropping. There's nothing to save.
func (r *Room) connChanged() {
	r.connSeq++
	r.touched = time.Now()
	r.wakeSoon()
}

func (r *Room) save() {
	if r.onChange != nil {
		r.onChange()
	}
}

// wake makes every watcher fetch the latest state.
func (r *Room) wake() {
	if r.wakeTimer != nil {
		r.wakeTimer.Stop()
		r.wakeTimer = nil
	}
	r.wokeAt = time.Now()
	close(r.changedCh)
	r.changedCh = make(chan struct{})
}

// wakeSoon is wake, held back if the last one was only just now. So the first
// change after a quiet moment (a buzz, say) still goes out at once.
func (r *Room) wakeSoon() {
	if r.wakeTimer != nil {
		return // already on its way, and it will include this change
	}
	wait := r.updateGap() - time.Since(r.wokeAt)
	if wait <= 0 {
		r.wake()
		return
	}
	r.wakeTimer = time.AfterFunc(wait, func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.wake()
	})
}

// updateGap is the least time between two updates caused by contestants. It
// grows with the room while phones show the whole player list.
func (r *Room) updateGap() time.Duration {
	if !r.phonesListPlayers() {
		return minUpdateGap
	}
	return min(max(time.Duration(len(r.players))*10*time.Millisecond, minUpdateGap), maxUpdateGap)
}

// phonesListPlayers reports whether phones show every player right now: in the
// waiting room and on a break.
func (r *Room) phonesListPlayers() bool { return r.mode == "lobby" || r.mode == "break" }

func (r *Room) resetBuzzer(open bool) {
	r.buzzRound++
	r.buzzOpen = open
	r.buzzes = nil
}

// buzzMode reports whether the current mode uses the buzzers.
func (r *Room) buzzMode() bool { return r.mode == "buzzer" || r.mode == "hard" }

// buzzRoundLive reports whether a buzzer round is under way: someone has
// buzzed and nobody has been marked correct yet.
func (r *Room) buzzRoundLive() bool {
	if !r.buzzMode() || len(r.buzzes) == 0 {
		return false
	}
	cur := r.currentBuzz()
	return cur == nil || cur.status != "correct"
}

// questionLive reports whether a question is in progress (a live buzzer round,
// a multiple-choice question that has started but not been revealed, or a
// running lock-in countdown).
// Timer settings and the round owner can't change while it is.
func (r *Room) questionLive() bool {
	return r.buzzRoundLive() || (r.mode == "mc" && r.mcStarted && r.mcCorrect == "") || (r.mode == "lockin" && r.liOpen)
}

// isSteal reports whether a correct answer from pid would be a steal: expert
// round, a round owner is set, and pid isn't them.
func (r *Room) isSteal(pid string) bool {
	return r.mode == "hard" && r.owner != "" && pid != r.owner
}

// correctPoints is what pid earns for a correct buzzer answer.
func (r *Room) correctPoints(pid string) int {
	switch {
	case r.mode != "hard" || r.owner == "":
		return r.points
	case pid == r.owner:
		return r.ownerPoints
	default:
		return r.stealPoints
	}
}

// wrongPenalty is what a wrong buzzer answer costs. The expert round has its own
// penalty (default 5) for everyone, owner or not.
func (r *Room) wrongPenalty() int {
	if r.mode == "hard" {
		return r.hardPenalty
	}
	return r.penalty
}

// currentBuzz is the buzz the host is judging: the earliest one not marked wrong.
func (r *Room) currentBuzz() *buzz {
	for _, b := range r.buzzes {
		if b.status != "wrong" {
			return b
		}
	}
	return nil
}

func (r *Room) player(pid any) (*player, error) {
	id, _ := pid.(string)
	p, ok := r.players[id]
	if !ok {
		return nil, &Error{"Player not found", KindNotFound}
	}
	return p, nil
}

func (r *Room) removePlayer(pid string) {
	p, ok := r.players[pid]
	if !ok {
		return
	}
	delete(r.players, pid)
	delete(r.tokens, p.token)
	delete(r.tally, pid)
	if r.owner == pid {
		r.owner = ""
	}
	delete(r.mcAnswers, pid)
	delete(r.liDone, pid)
	delete(r.finalShown, pid)
	for i, id := range r.order {
		if id == pid {
			r.order = append(r.order[:i], r.order[i+1:]...)
			break
		}
	}
	kept := r.buzzes[:0]
	for _, b := range r.buzzes {
		if b.id != pid {
			kept = append(kept, b)
		}
	}
	r.buzzes = kept
}
