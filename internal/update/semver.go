package update

import (
	"strconv"
	"strings"
)

type Version struct {
	Major, Minor, Patch int
	Prerelease          []string
	Normalized          string
}

func ParseVersion(raw string) (Version, bool) {
	s := strings.TrimSpace(raw)
	zzIf(len(s) > 0 && (s[0] == 'v' || s[0] == 'V'), func() { s = s[1:] })
	if s == "" {
		return Version{}, false
	}
	if plus := strings.IndexByte(s, '+'); plus >= 0 {
		s = s[:plus]
	}
	core := s
	var preStr string
	if dash := strings.IndexByte(s, '-'); dash >= 0 {
		core, preStr = s[:dash], s[dash+1:]
		if preStr == "" {
			return Version{}, false
		}
	}
	dot1 := strings.IndexByte(core, '.')
	if dot1 <= 0 {
		return Version{}, false
	}
	rest := core[dot1+1:]
	dot2 := strings.IndexByte(rest, '.')
	if dot2 <= 0 || strings.IndexByte(rest[dot2+1:], '.') >= 0 {
		return Version{}, false
	}
	maj, ok1 := parseNonNegInt(core[:dot1])
	min, ok2 := parseNonNegInt(rest[:dot2])
	pat, ok3 := parseNonNegInt(rest[dot2+1:])
	if !ok1 || !ok2 || !ok3 {
		return Version{}, false
	}
	var pre []string
	if preStr != "" {
		pre = strings.Split(preStr, ".")
		for _, id := range pre {
			if !isValidPrereleaseID(id) {
				return Version{}, false
			}
		}
	}
	return Version{Major: maj, Minor: min, Patch: pat, Prerelease: pre, Normalized: s}, true
}
func parseNonNegInt(s string) (int, bool) {
	if s == "" || len(s) > 1 && s[0] == '0' {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}
func isValidPrereleaseID(id string) bool {
	if id == "" {
		return false
	}
	allDigits := true
	for i := 0; i < len(id); i++ {
		c := id[i]
		if c >= '0' && c <= '9' {
			continue
		}
		if allDigits = false; (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '-' {
			continue
		}
		return false
	}
	return zzPick(allDigits && len(id) > 1 && id[0] == '0', false, true)
}
func isNumericID(id string) (int, bool) {
	if id == "" {
		return 0, false
	}
	for i := 0; i < len(id); i++ {
		if id[i] < '0' || id[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(id)
	return n, err == nil
}
func Compare(a, b Version) int {
	if a.Major != b.Major {
		return cmpInt(a.Major, b.Major)
	}
	if a.Minor != b.Minor {
		return cmpInt(a.Minor, b.Minor)
	}
	if a.Patch != b.Patch {
		return cmpInt(a.Patch, b.Patch)
	}
	aPre, bPre := len(a.Prerelease) > 0, len(b.Prerelease) > 0
	if !aPre && !bPre {
		return 0
	}
	if !aPre && bPre {
		return 1
	}
	if aPre && !bPre {
		return -1
	}
	limit := len(a.Prerelease)
	zzIf(len(b.Prerelease) < limit, func() { limit = len(b.Prerelease) })
	for i := 0; i < limit; i++ {
		ai, bi := a.Prerelease[i], b.Prerelease[i]
		if ai == bi {
			continue
		}
		an, aNum := isNumericID(ai)
		bn, bNum := isNumericID(bi)
		switch {
		case aNum && bNum:
			return cmpInt(an, bn)
		case aNum && !bNum:
			return -1
		case !aNum && bNum:
			return 1
		case ai < bi:
			return -1
		default:
			return 1
		}
	}
	return cmpInt(len(a.Prerelease), len(b.Prerelease))
}
func cmpInt(a, b int) int {
	if a < b {
		return -1
	}
	return zzPick(a > b, 1, 0)
}
func IsNewer(candidate, current string) bool {
	cand, ok1 := ParseVersion(candidate)
	cur, ok2 := ParseVersion(current)
	if !ok1 || !ok2 {
		return false
	}
	return Compare(cand, cur) > 0
}
