package game

import "strings"

// Removing a contestant bans them from the room: they can't join again with the
// same name or from the same browser. There are no accounts, so a new name in
// a private window still gets in; this stops the easy way back.

const maxDeviceLen = 64

type ban struct {
	id     int
	name   string
	device string // "" if their browser didn't send one
}

// banPlayer records p as removed. Caller holds r.mu.
func (r *Room) banPlayer(p *player) {
	r.banSeq++
	r.banned = append(r.banned, &ban{id: r.banSeq, name: p.name, device: p.device})
}

// isBanned reports whether a join with this name or browser id is refused.
func (r *Room) isBanned(name, device string) bool {
	for _, b := range r.banned {
		if (device != "" && device == b.device) || (name != "" && strings.EqualFold(name, b.name)) {
			return true
		}
	}
	return false
}

// unban lets a removed contestant join again.
func (r *Room) unban(id int) error {
	for i, b := range r.banned {
		if b.id == id {
			r.banned = append(r.banned[:i], r.banned[i+1:]...)
			return nil
		}
	}
	return &Error{"Not found", KindNotFound}
}

// bannedView lists the removed contestants for the host.
func (r *Room) bannedView() []M {
	out := make([]M, 0, len(r.banned))
	for _, b := range r.banned {
		out = append(out, M{"id": b.id, "name": b.name})
	}
	return out
}
