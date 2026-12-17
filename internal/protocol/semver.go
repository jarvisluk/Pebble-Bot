package protocol

import (
	"fmt"
	"math"
	"strings"
)

const CompatCompatible, CompatOutdated, CompatIncompatible = "compatible", "outdated", "incompatible"

type SemVer struct {
	Major, Minor, Patch int
	Prerelease          []string
	Normalized          string
}

type semVerFast struct {
	Major, Minor, Patch int
	PreStr              string
	Normalized          string
}

func parseSemVerFast(raw string) (semVerFast, bool) {
	s := strings.TrimSpace(raw)
	if len(s) > 0 && (s[0] == 'v' || s[0] == 'V') {
		s = s[1:]
	}
	if s == "" {
		return semVerFast{}, false
	}
	if plus := strings.IndexByte(s, '+'); plus >= 0 {
		s = s[:plus]
	}
	core := s
	var preStr string
	if dash := strings.IndexByte(s, '-'); dash >= 0 {
		core, preStr = s[:dash], s[dash+1:]
		if preStr == "" {
			return semVerFast{}, false
		}
	}
	d1 := strings.IndexByte(core, '.')
	if d1 <= 0 {
		return semVerFast{}, false
	}
	rest := core[d1+1:]
	d2 := strings.IndexByte(rest, '.')
	if d2 <= 0 || strings.IndexByte(rest[d2+1:], '.') >= 0 {
		return semVerFast{}, false
	}
	maj, ok1 := parseSemVerUint(core[:d1])
	minV, ok2 := parseSemVerUint(rest[:d2])
	pat, ok3 := parseSemVerUint(rest[d2+1:])
	if !ok1 || !ok2 || !ok3 {
		return semVerFast{}, false
	}
	if preStr != "" {
		rem := preStr
		for {
			id, next, hasDot := strings.Cut(rem, ".")
			if !isValidSemVerPreID(id) {
				return semVerFast{}, false
			}
			if !hasDot {
				break
			}
			rem = next
		}
	}
	return semVerFast{Major: maj, Minor: minV, Patch: pat, PreStr: preStr, Normalized: s}, true
}

func compareSemVerFast(a, b semVerFast) int {
	if a.Major != b.Major {
		return cmpSemVerInt(a.Major, b.Major)
	}
	if a.Minor != b.Minor {
		return cmpSemVerInt(a.Minor, b.Minor)
	}
	if a.Patch != b.Patch {
		return cmpSemVerInt(a.Patch, b.Patch)
	}
	aPre, bPre := a.PreStr != "", b.PreStr != ""
	if !aPre && !bPre {
		return 0
	}
	if !aPre && bPre {
		return 1
	}
	if aPre && !bPre {
		return -1
	}
	if a.PreStr == b.PreStr {
		return 0
	}
	ra, rb := a.PreStr, b.PreStr
	for {
		ai, nextA, hasA := strings.Cut(ra, ".")
		bi, nextB, hasB := strings.Cut(rb, ".")
		if ai != bi {
			an, aNum := parseSemVerUint(ai)
			bn, bNum := parseSemVerUint(bi)
			switch {
			case aNum && bNum:
				return cmpSemVerInt(an, bn)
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
		if !hasA || !hasB {
			if hasA == hasB {
				return 0
			}
			if hasA {
				return 1
			}
			return -1
		}
		ra, rb = nextA, nextB
	}
}

func ParseSemVer(raw string) (SemVer, bool) {
	v, ok := parseSemVerFast(raw)
	if !ok {
		return SemVer{}, false
	}
	var pre []string
	if v.PreStr != "" {
		pre = strings.Split(v.PreStr, ".")
	}
	return SemVer{Major: v.Major, Minor: v.Minor, Patch: v.Patch, Prerelease: pre, Normalized: v.Normalized}, true
}
func parseSemVerUint(s string) (int, bool) {
	n := len(s)
	if n == 0 || (n > 1 && s[0] == '0') {
		return 0, false
	}
	const maxDiv10 = math.MaxInt / 10
	val := 0
	for i := 0; i < n; i++ {
		c := s[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		d := int(c - '0')
		if val > maxDiv10 || (val == maxDiv10 && d > math.MaxInt%10) {
			return 0, false
		}
		val = val*10 + d
	}
	return val, true
}
func isValidSemVerPreID(id string) bool {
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
	return !(allDigits && len(id) > 1 && id[0] == '0')
}
func CompareSemVer(a, b SemVer) int {
	if a.Major != b.Major {
		return cmpSemVerInt(a.Major, b.Major)
	}
	if a.Minor != b.Minor {
		return cmpSemVerInt(a.Minor, b.Minor)
	}
	if a.Patch != b.Patch {
		return cmpSemVerInt(a.Patch, b.Patch)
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
		an, aNum := parseSemVerUint(ai)
		bn, bNum := parseSemVerUint(bi)
		switch {
		case aNum && bNum:
			return cmpSemVerInt(an, bn)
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
	return cmpSemVerInt(len(a.Prerelease), len(b.Prerelease))
}
func cmpSemVerInt(a, b int) int {
	if a < b {
		return -1
	}
	return zzPick(a > b, 1, 0)
}
func CompareVersionStrings(a, b string) (int, bool) {
	va, okA := parseSemVerFast(a)
	vb, okB := parseSemVerFast(b)
	if !okA || !okB {
		return 0, false
	}
	return compareSemVerFast(va, vb), true
}
func IsVersionNewer(candidate, current string) bool {
	cmp, ok := CompareVersionStrings(candidate, current)
	return ok && cmp > 0
}

type VersionCompatResult struct {
	Status          string `json:"status"`
	Reason          string `json:"reason,omitempty"`
	RequiredVersion string `json:"requiredVersion,omitempty"`
}

func EvaluatePeerCompat(peerVersion, peerMinPeerVersion, localVersion, localMinPeerVersion string) VersionCompatResult {
	pv, hasPeer := parseSemVerFast(peerVersion)
	lv, hasLocal := parseSemVerFast(localVersion)
	lMin, hasLocalMin := parseSemVerFast(localMinPeerVersion)
	pMin, hasPeerMin := parseSemVerFast(peerMinPeerVersion)
	if hasPeer && hasLocalMin && compareSemVerFast(pv, lMin) < 0 {
		return VersionCompatResult{Status: CompatIncompatible, Reason: ErrCodePeerVersionTooOld, RequiredVersion: lMin.Normalized}
	}
	if hasLocal && hasPeerMin && compareSemVerFast(lv, pMin) < 0 {
		return VersionCompatResult{Status: CompatIncompatible, Reason: ErrCodeLocalVersionTooOld, RequiredVersion: pMin.Normalized}
	}
	if hasPeer && hasLocal && compareSemVerFast(pv, lv) < 0 {
		return VersionCompatResult{Status: CompatOutdated, RequiredVersion: lv.Normalized}
	}
	return VersionCompatResult{Status: CompatCompatible}
}
func EvaluateNodeCompat(nodeVersion, serverVersion, minNodeVersion string) VersionCompatResult {
	nv, hasNode := parseSemVerFast(nodeVersion)
	sv, hasServer := parseSemVerFast(serverVersion)
	if minV, hasMin := parseSemVerFast(minNodeVersion); hasNode && hasMin && compareSemVerFast(nv, minV) < 0 {
		return VersionCompatResult{Status: CompatIncompatible, Reason: ErrCodeNodeVersionTooOld, RequiredVersion: minV.Normalized}
	}
	if hasNode && hasServer && compareSemVerFast(nv, sv) < 0 {
		return VersionCompatResult{Status: CompatOutdated, RequiredVersion: sv.Normalized}
	}
	return VersionCompatResult{Status: CompatCompatible}
}
func CheckPeerVersion(peerVersion, minPeerVersion string) error {
	pv, hasPeer := parseSemVerFast(peerVersion)
	minV, hasMin := parseSemVerFast(minPeerVersion)
	if !hasPeer || !hasMin || compareSemVerFast(pv, minV) >= 0 {
		return nil
	}
	return &UpgradeError{Code: ErrCodePeerVersionTooOld, Message: fmt.Sprintf("peer version %s is too old; minimum supported peer version is %s", pv.Normalized, minV.Normalized), MinVersion: minV.Normalized, CurrentVersion: pv.Normalized, ServerVersion: AppVersion}
}
func CheckNodeVersion(nodeVersion, minNodeVersion string) error {
	nv, hasNode := parseSemVerFast(nodeVersion)
	minV, hasMin := parseSemVerFast(minNodeVersion)
	if !hasNode || !hasMin || compareSemVerFast(nv, minV) >= 0 {
		return nil
	}
	return &UpgradeError{Code: ErrCodeNodeVersionTooOld, Message: fmt.Sprintf("node version %s is too old; minimum supported node version is %s", nv.Normalized, minV.Normalized), MinVersion: minV.Normalized, CurrentVersion: nv.Normalized, ServerVersion: AppVersion}
}
func CheckClientVersion(clientVersion, minClientVersion string) error {
	cv, hasClient := parseSemVerFast(clientVersion)
	minV, hasMin := parseSemVerFast(minClientVersion)
	if !hasClient || !hasMin || compareSemVerFast(cv, minV) >= 0 {
		return nil
	}
	return &UpgradeError{Code: ErrCodeClientVersionTooOld, Message: fmt.Sprintf("client version %s is too old; minimum supported client version is %s", cv.Normalized, minV.Normalized), MinVersion: minV.Normalized, CurrentVersion: cv.Normalized, ServerVersion: AppVersion}
}
