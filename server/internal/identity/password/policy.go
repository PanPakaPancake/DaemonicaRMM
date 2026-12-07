package password

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Policy limits after D-13 (Empfehlung, Entscheidung offen). ASVS 5.0:
// 6.2.1 (min. 8, 15 empfohlen), 6.2.5 (keine Zeichenklassen-Pflicht),
// 6.2.8 (kein Kürzen, keine Groß-/Kleinschreibungsänderung), 6.2.9 (≥ 64).
const (
	MinRunes = 15
	MaxRunes = 256
)

// Violation is a stable, machine-readable reason. It never contains the
// password itself, so it may be logged and shown to the user.
type Violation string

const (
	TooShort     Violation = "too_short"
	TooLong      Violation = "too_long"
	InvalidUTF8  Violation = "invalid_utf8"
	ControlChar  Violation = "control_char"
	Trivial      Violation = "trivial"
	ContextWord  Violation = "context_word"
	CommonPasswd Violation = "common"
)

// DefaultContextWords are product words that a password must not contain
// (ASVS 6.1.2, 6.2.11). Installation-specific words (MSP name, user name,
// e-mail) are passed in by the caller.
var DefaultContextWords = []string{"daemonica", "daemonicarmm"}

// Check validates a new password. It returns nil when the password is
// acceptable. The password is compared exactly as entered; only the checks
// for context words and the common list ignore letter case.
func Check(pw string, contextWords []string) []Violation {
	var v []Violation
	if !utf8.ValidString(pw) {
		return []Violation{InvalidUTF8}
	}
	n := utf8.RuneCountInString(pw)
	if n < MinRunes {
		v = append(v, TooShort)
	}
	if n > MaxRunes || len(pw) > MaxInputBytes {
		v = append(v, TooLong)
	}
	for _, r := range pw {
		if unicode.IsControl(r) {
			v = append(v, ControlChar)
			break
		}
	}
	if isTrivial(pw) {
		v = append(v, Trivial)
	}
	lower := strings.ToLower(pw)
	for _, w := range append(append([]string{}, DefaultContextWords...), contextWords...) {
		w = strings.ToLower(strings.TrimSpace(w))
		if utf8.RuneCountInString(w) >= 4 && strings.Contains(lower, w) {
			v = append(v, ContextWord)
			break
		}
	}
	if isCommon(lower) {
		v = append(v, CommonPasswd)
	}
	return v
}

// isTrivial catches long but guessable inputs: few distinct characters
// ("aaaaaaaaaaaaaaaa", "abababababababab") and keyboard/number runs
// ("123456789012345", "abcdefghijklmnop").
func isTrivial(pw string) bool {
	rs := []rune(strings.ToLower(pw))
	if len(rs) == 0 {
		return true
	}
	distinct := map[rune]struct{}{}
	for _, r := range rs {
		distinct[r] = struct{}{}
	}
	if len(distinct) <= 3 {
		return true
	}
	// Share of steps that move by exactly +1 or -1 (sequences).
	seq := 0
	for i := 1; i < len(rs); i++ {
		d := rs[i] - rs[i-1]
		if d == 1 || d == -1 || (rs[i-1] == '9' && rs[i] == '0') {
			seq++
		}
	}
	return seq*10 >= (len(rs)-1)*8
}
