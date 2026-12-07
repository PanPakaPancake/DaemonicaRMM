package password

import "strings"

// commonLong lists frequently used long passwords and phrases. Breach-
// derived lists (ASVS 6.2.12) are not bundled yet: their licence and
// provenance need review first (open finding in docs/security). The short
// "top 3000" passwords of ASVS 6.2.4 are all below MinRunes and therefore
// already rejected by the length rule.
var commonLong = map[string]struct{}{}

func init() {
	for _, s := range strings.Split(commonLongList, "\n") {
		s = strings.TrimSpace(s)
		if s != "" && !strings.HasPrefix(s, "#") {
			commonLong[strings.ToLower(s)] = struct{}{}
		}
	}
}

func isCommon(lower string) bool {
	_, ok := commonLong[lower]
	if ok {
		return true
	}
	// Common base word padded with digits or symbols ("passwordpassword1!").
	trimmed := strings.TrimRight(lower, "0123456789!?.#*-_ ")
	_, ok = commonLong[trimmed]
	return ok
}

// Self-written list, no third-party content.
const commonLongList = `
passwordpassword
password1234567
password12345678
passwort1234567
passwortpasswort
administrator123
administrator1234
adminadminadmin
qwertzuiopasdfgh
qwertyuiopasdfgh
qwertyuiopasdfghjkl
qwertzuiopasdfghjkl
iloveyouiloveyou
letmeinletmein
welcomewelcome
willkommen12345
changemechangeme
correcthorsebatterystaple
correct horse battery staple
trustno1trustno1
`
