package protocol

import (
	"fmt"
	"strconv"
	"strings"
)

const (
	CompatCompatible   = "compatible"
	CompatOutdated     = "outdated"
	CompatIncompatible = "incompatible"
)

type SemVer struct {
	Major      int
	Minor      int
	Patch      int
	Prerelease []string
	Normalized string
}

func ParseSemVer(raw string) (SemVer, bool) {
	s := strings.TrimSpace(raw)
	if len(s) > 0 && (s[0] == 'v' || s[0] == 'V') {
		s = s[1:]
	}
	if s == "" {
		return SemVer{}, false
	}
	if plus := strings.IndexByte(s, '+'); plus >= 0 {
		s = s[:plus]
	}
	core := s
	var preStr string
	if dash := strings.IndexByte(s, '-'); dash >= 0 {
		core = s[:dash]
		preStr = s[dash+1:]
		if preStr == "" {
			return SemVer{}, false
		}
	}
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return SemVer{}, false
	}
	maj, ok1 := parseSemVerUint(parts[0])
	min, ok2 := parseSemVerUint(parts[1])
	pat, ok3 := parseSemVerUint(parts[2])
	if !ok1 || !ok2 || !ok3 {
		return SemVer{}, false
	}
	var pre []string
	if preStr != "" {
		pre = strings.Split(preStr, ".")
		for _, id := range pre {
			if !isValidSemVerPreID(id) {
				return SemVer{}, false
			}
		}
	}
	norm := strconv.Itoa(maj) + "." + strconv.Itoa(min) + "." + strconv.Itoa(pat)
	if preStr != "" {
		norm += "-" + preStr
	}
	return SemVer{
		Major:      maj,
		Minor:      min,
		Patch:      pat,
		Prerelease: pre,
		Normalized: norm,
	}, true
}

func parseSemVerUint(s string) (int, bool) {
	if s == "" || (len(s) > 1 && s[0] == '0') {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(s)
	return n, err == nil && n >= 0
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
		allDigits = false
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '-' {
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
	if len(b.Prerelease) < limit {
		limit = len(b.Prerelease)
	}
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
	if a > b {
		return 1
	}
	return 0
}

func CompareVersionStrings(a, b string) (int, bool) {
	va, okA := ParseSemVer(a)
	vb, okB := ParseSemVer(b)
	if !okA || !okB {
		return 0, false
	}
	return CompareSemVer(va, vb), true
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
	pv, hasPeer := ParseSemVer(peerVersion)
	lv, hasLocal := ParseSemVer(localVersion)
	lMin, hasLocalMin := ParseSemVer(localMinPeerVersion)
	pMin, hasPeerMin := ParseSemVer(peerMinPeerVersion)

	if hasPeer && hasLocalMin && CompareSemVer(pv, lMin) < 0 {
		return VersionCompatResult{
			Status:          CompatIncompatible,
			Reason:          ErrCodePeerVersionTooOld,
			RequiredVersion: lMin.Normalized,
		}
	}
	if hasLocal && hasPeerMin && CompareSemVer(lv, pMin) < 0 {
		return VersionCompatResult{
			Status:          CompatIncompatible,
			Reason:          ErrCodeLocalVersionTooOld,
			RequiredVersion: pMin.Normalized,
		}
	}
	if hasPeer && hasLocal && CompareSemVer(pv, lv) < 0 {
		return VersionCompatResult{
			Status:          CompatOutdated,
			RequiredVersion: lv.Normalized,
		}
	}
	return VersionCompatResult{Status: CompatCompatible}
}

func EvaluateNodeCompat(nodeVersion, serverVersion, minNodeVersion string) VersionCompatResult {
	nv, hasNode := ParseSemVer(nodeVersion)
	sv, hasServer := ParseSemVer(serverVersion)
	minV, hasMin := ParseSemVer(minNodeVersion)

	if hasNode && hasMin && CompareSemVer(nv, minV) < 0 {
		return VersionCompatResult{
			Status:          CompatIncompatible,
			Reason:          ErrCodeNodeVersionTooOld,
			RequiredVersion: minV.Normalized,
		}
	}
	if hasNode && hasServer && CompareSemVer(nv, sv) < 0 {
		return VersionCompatResult{
			Status:          CompatOutdated,
			RequiredVersion: sv.Normalized,
		}
	}
	return VersionCompatResult{Status: CompatCompatible}
}

func CheckPeerVersion(peerVersion, minPeerVersion string) error {
	pv, hasPeer := ParseSemVer(peerVersion)
	minV, hasMin := ParseSemVer(minPeerVersion)
	if !hasPeer || !hasMin || CompareSemVer(pv, minV) >= 0 {
		return nil
	}
	return &UpgradeError{
		Code:           ErrCodePeerVersionTooOld,
		Message:        fmt.Sprintf("peer version %s is too old; minimum supported peer version is %s", pv.Normalized, minV.Normalized),
		MinVersion:     minV.Normalized,
		CurrentVersion: pv.Normalized,
		ServerVersion:  AppVersion,
	}
}

func CheckNodeVersion(nodeVersion, minNodeVersion string) error {
	nv, hasNode := ParseSemVer(nodeVersion)
	minV, hasMin := ParseSemVer(minNodeVersion)
	if !hasNode || !hasMin || CompareSemVer(nv, minV) >= 0 {
		return nil
	}
	return &UpgradeError{
		Code:           ErrCodeNodeVersionTooOld,
		Message:        fmt.Sprintf("node version %s is too old; minimum supported node version is %s", nv.Normalized, minV.Normalized),
		MinVersion:     minV.Normalized,
		CurrentVersion: nv.Normalized,
		ServerVersion:  AppVersion,
	}
}

func CheckClientVersion(clientVersion, minClientVersion string) error {
	cv, hasClient := ParseSemVer(clientVersion)
	minV, hasMin := ParseSemVer(minClientVersion)
	if !hasClient || !hasMin || CompareSemVer(cv, minV) >= 0 {
		return nil
	}
	return &UpgradeError{
		Code:           ErrCodeClientVersionTooOld,
		Message:        fmt.Sprintf("client version %s is too old; minimum supported client version is %s", cv.Normalized, minV.Normalized),
		MinVersion:     minV.Normalized,
		CurrentVersion: cv.Normalized,
		ServerVersion:  AppVersion,
	}
}
