package game

import (
	"math/rand/v2"
	"regexp"
	"strings"
)

// avatar is a contestant's cartoon face, drawn by the browser from these
// option ids (see web/static/avatar.js, whose lists must match).
type avatar struct {
	face, skin, hair, hairColor, eyes, mouth string
}

var avatarOptions = map[string][]string{
	"face": {"human", "alien", "cat", "dog", "bear", "frog", "robot"},
	"hair": {"none", "short", "long", "curly", "afro", "mohawk", "bun",
		"beanie", "cap", "tophat", "crown", "party", "headphones"},
	"eyes": {"normal", "happy", "sleepy", "wink", "big", "angry",
		"round-glasses", "square-glasses", "shades", "star-shades", "patch"},
	"mouth": {"smile", "grin", "open", "smirk", "frown", "tongue", "teeth", "fangs", "moustache", "beard"},
}

// Starting colours for new players (the pickers allow any colour).
var (
	skinTones  = []string{"#f5d0b5", "#e8b48f", "#c68863", "#a0663f", "#6e4428", "#4a2e1c"}
	hairColors = []string{"#1f1a17", "#5a3a22", "#a0522d", "#d9a441", "#e8e0d0", "#c0392b", "#3a6fd8"}
	hexColor   = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
)

func pick(list []string) string { return list[rand.IntN(len(list))] }

// randomAvatar gives a new player a human face with a random look, so
// everyone starts out different.
func randomAvatar() avatar {
	return avatar{
		face:      "human",
		skin:      pick(skinTones),
		hair:      pick([]string{"short", "long", "curly", "afro", "bun", "mohawk", "none", "cap", "beanie"}),
		hairColor: pick(hairColors),
		eyes:      pick([]string{"normal", "happy", "big", "round-glasses"}),
		mouth:     pick([]string{"smile", "grin", "smirk"}),
	}
}

// parseAvatar validates an avatar sent by a player: every part must be a
// known option and both colours #rrggbb.
func parseAvatar(v any) (avatar, error) {
	m, _ := v.(map[string]any)
	str := func(k string) string { s, _ := m[k].(string); return s }
	for part, opts := range avatarOptions {
		if !contains(opts, str(part)) {
			return avatar{}, errBad("Unknown " + part + " option")
		}
	}
	for _, k := range []string{"skin", "hairColor"} {
		if !hexColor.MatchString(str(k)) {
			return avatar{}, errBad("Colours must look like #a1b2c3")
		}
	}
	return avatar{
		face: str("face"), hair: str("hair"), eyes: str("eyes"), mouth: str("mouth"),
		skin: strings.ToLower(str("skin")), hairColor: strings.ToLower(str("hairColor")),
	}, nil
}

func (a avatar) view() M {
	return M{"face": a.face, "skin": a.skin, "hair": a.hair, "hairColor": a.hairColor, "eyes": a.eyes, "mouth": a.mouth}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
