package game

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"math"
	"math/big"
	"strconv"
	"strings"
)

// M is shorthand for a JSON object.
type M = map[string]any

// Kind classifies an Error so the transport layer can pick a status code.
type Kind int

const (
	KindBadRequest Kind = iota
	KindForbidden
	KindNotFound
	KindUnavailable
)

// Error is a user-facing error; Msg is safe to show to players.
type Error struct {
	Msg  string
	Kind Kind
}

func (e *Error) Error() string { return e.Msg }

func errBad(msg string) *Error { return &Error{msg, KindBadRequest} }

// CleanText collapses whitespace and truncates to limit runes.
func CleanText(v any, limit int) string {
	s, _ := v.(string)
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > limit {
		s = string(r[:limit])
	}
	return s
}

// toInt accepts a JSON number or numeric string, rounds it and clamps it to [lo, hi].
func toInt(v any, def, lo, hi int) int {
	var f float64
	switch x := v.(type) {
	case float64:
		f = x
	case int:
		f = float64(x)
	case string:
		n, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		if err != nil {
			return def
		}
		f = n
	default:
		return def
	}
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return def
	}
	return int(math.Max(float64(lo), math.Min(float64(hi), math.Round(f))))
}

func truthy(v any) bool {
	b, _ := v.(bool)
	return b
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// choices returns the letters of the current multiple-choice question.
func (r *Room) choices() []string { return allChoices[:r.mcChoices] }

// isChoice reports whether s is one of the current question's letters.
func (r *Room) isChoice(s string) bool {
	for _, c := range r.choices() {
		if s == c {
			return true
		}
	}
	return false
}

func (r *Room) choiceError() error {
	c := r.choices()
	return errBad("Pick " + c[0] + " to " + c[len(c)-1])
}

func randomToken(nBytes int) string {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func randomHex(nBytes int) string {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func randomCode() string {
	var sb strings.Builder
	n := big.NewInt(int64(len(codeAlphabet)))
	for i := 0; i < codeLength; i++ {
		k, err := rand.Int(rand.Reader, n)
		if err != nil {
			panic(err)
		}
		sb.WriteByte(codeAlphabet[k.Int64()])
	}
	return sb.String()
}

func tokenEqual(given, expected string) bool {
	return given != "" && subtle.ConstantTimeCompare([]byte(given), []byte(expected)) == 1
}
