package memory

import (
	"fmt"
	"regexp"
	"strings"
)

type secretRule struct {
	kind string
	re   *regexp.Regexp
}

var secretRules = []secretRule{
	{kind: "private_key", re: regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----`)},
	{kind: "anthropic_key", re: regexp.MustCompile(`\bsk-ant-[A-Za-z0-9_-]{16,}\b`)},
	{kind: "openai_key", re: regexp.MustCompile(`\bsk-(?:proj-|svcacct-)?[A-Za-z0-9_-]{20,}\b`)},
	{kind: "stripe_key", re: regexp.MustCompile(`\b(?:sk|rk)_live_[A-Za-z0-9]{16,}\b`)},
	{kind: "github_token", re: regexp.MustCompile(`\b(?:ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{20,}\b`)},
	{kind: "github_pat", re: regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{20,}\b`)},
	{kind: "google_api_key", re: regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{25,}\b`)},
	{kind: "tavily_key", re: regexp.MustCompile(`\btvly-[A-Za-z0-9_-]{16,}\b`)},
	{kind: "aws_access_key", re: regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`)},
	{kind: "slack_token", re: regexp.MustCompile(`\bxox[baprs]-[0-9A-Za-z-]{12,}\b`)},
	{kind: "telegram_token", re: regexp.MustCompile(`\b[0-9]{8,12}:[A-Za-z0-9_-]{30,}\b`)},
	{kind: "bearer_token", re: regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9._~+/=-]{20,}\b`)},
	{kind: "credential_assignment", re: regexp.MustCompile(`(?i)\b(?:api[_-]?key|secret[_-]?key|access[_-]?token|auth[_-]?token|client[_-]?secret|private[_-]?key|password|passwd)\s*[:=]\s*["']?([A-Za-z0-9._~+/=-]{16,})["']?`)},
	{kind: "credit_card", re: regexp.MustCompile(`\b(?:\d[ -]*?){13,19}\b`)},
	{kind: "cn_id_card", re: regexp.MustCompile(`\b[1-9]\d{5}(?:19|20)\d{2}(?:0[1-9]|1[0-2])(?:0[1-9]|[12]\d|3[01])\d{3}[\dXx]\b`)},
	{kind: "us_ssn", re: regexp.MustCompile(`\b\d{3}-\d{2}-\d{4}\b`)},
}
var secretPlaceholders = []string{"redacted", "example", "placeholder", "changeme", "your_api_key", "your-api-key", "your_token", "your-token", "replace_me", "xxxxxxxx", "00000000"}

// secretCandidateMask scans text using rare-byte SIMD IndexByte probes and
// returns a bitmask of rules in secretRules that could possibly match.
func secretCandidateMask(s string) uint16 {
	var mask uint16
	// Dash-anchored rules: private_key (0), anthropic_key (1), openai_key (2), tavily_key (7).
	for off := 0; off < len(s); {
		rel := strings.IndexByte(s[off:], '-')
		if rel < 0 {
			break
		}
		i := off + rel
		if i+11 <= len(s) && s[i:i+11] == "-----BEGIN " {
			mask |= 1 << 0
		}
		if i >= 2 && s[i-2] == 's' && s[i-1] == 'k' {
			mask |= 1 << 2
			if i+5 <= len(s) && s[i+1:i+5] == "ant-" {
				mask |= 1 << 1
			}
		}
		if i >= 4 && s[i-4:i] == "tvly" {
			mask |= 1 << 7
		}
		off = i + 1
	}
	// Underscore-anchored rules: stripe_key (3), github_token (4), github_pat (5).
	for off := 0; off < len(s); {
		rel := strings.IndexByte(s[off:], '_')
		if rel < 0 {
			break
		}
		i := off + rel
		if i+6 <= len(s) && s[i:i+6] == "_live_" {
			mask |= 1 << 3
		}
		if i >= 3 && s[i-3] == 'g' && s[i-2] == 'h' {
			switch s[i-1] {
			case 'p', 'o', 'u', 's', 'r':
				mask |= 1 << 4
			}
		}
		if i >= 6 && i+5 <= len(s) && s[i-6:i+5] == "github_pat_" {
			mask |= 1 << 5
		}
		off = i + 1
	}
	// 'A'-anchored rules: google_api_key (6: AIza), aws_access_key (8: AKIA/ASIA).
	for off := 0; off <= len(s)-4; {
		rel := strings.IndexByte(s[off:len(s)-3], 'A')
		if rel < 0 {
			break
		}
		i := off + rel
		switch s[i+1] {
		case 'I':
			if s[i+2] == 'z' && s[i+3] == 'a' {
				mask |= 1 << 6
			}
		case 'K', 'S':
			if s[i+2] == 'I' && s[i+3] == 'A' {
				mask |= 1 << 8
			}
		}
		off = i + 1
	}
	// 'x'-anchored rule: slack_token (9: xox).
	for off := 0; off <= len(s)-3; {
		rel := strings.IndexByte(s[off:len(s)-2], 'x')
		if rel < 0 {
			break
		}
		i := off + rel
		if s[i+1] == 'o' && s[i+2] == 'x' {
			mask |= 1 << 9
			break
		}
		off = i + 1
	}
	// Colon-anchored rules: telegram_token (10) and ':' credential_assignment (12).
	for off := 0; off < len(s); {
		rel := strings.IndexByte(s[off:], ':')
		if rel < 0 {
			break
		}
		pos := off + rel
		if mask&(1<<10) == 0 && pos >= 8 && len(s)-pos-1 >= 30 && isAllDigits(s[pos-8:pos]) {
			mask |= 1 << 10
		}
		if mask&(1<<12) == 0 && len(s)-pos-1 >= 16 && hasCredKeyBefore(s, pos) {
			mask |= 1 << 12
		}
		if mask&(1<<10|1<<12) == (1<<10 | 1<<12) {
			break
		}
		off = pos + 1
	}
	if mask&(1<<12) == 0 && scanCredSep(s, '=') {
		mask |= 1 << 12
	}
	if hasBearerHint(s) {
		mask |= 1 << 11
	}
	// Digit-anchored PII rules: credit_card (13), cn_id_card (14), us_ssn (15).
	if hasDigitRunHint(s) {
		mask |= (1 << 13) | (1 << 14) | (1 << 15)
	}
	return mask
}

func hasDigitRunHint(s string) bool {
	digits := 0
	for i := range len(s) {
		c := s[i]
		if c >= '0' && c <= '9' {
			digits++
			if digits >= 9 {
				return true
			}
		}
	}
	return false
}

func isValidLuhn(raw string) bool {
	var digits [19]int
	n := 0
	for i := range len(raw) {
		c := raw[i]
		if c == ' ' || c == '-' {
			continue
		}
		if c < '0' || c > '9' || n >= len(digits) {
			return false
		}
		digits[n] = int(c - '0')
		n++
	}
	if n < 13 || n > 19 {
		return false
	}
	allSame := true
	for i := 1; i < n; i++ {
		if digits[i] != digits[0] {
			allSame = false
			break
		}
	}
	if allSame {
		return false
	}
	sum := 0
	alt := false
	for i := n - 1; i >= 0; i-- {
		d := digits[i]
		if alt {
			d *= 2
			if d > 9 {
				d -= 9
			}
		}
		sum += d
		alt = !alt
	}
	return sum%10 == 0
}

func isValidCNIDCard(id string) bool {
	if len(id) != 18 {
		return false
	}
	weights := [17]int{7, 9, 10, 5, 8, 4, 2, 1, 6, 3, 7, 9, 10, 5, 8, 4, 2}
	checkChars := "10X98765432"
	sum := 0
	for i := range 17 {
		c := id[i]
		if c < '0' || c > '9' {
			return false
		}
		sum += int(c-'0') * weights[i]
	}
	last := id[17]
	if last == 'x' {
		last = 'X'
	}
	return last == checkChars[sum%11]
}

func isValidUSSSN(ssn string) bool {
	if len(ssn) != 11 || ssn[3] != '-' || ssn[6] != '-' {
		return false
	}
	area := ssn[0:3]
	group := ssn[4:6]
	serial := ssn[7:11]
	if area == "000" || area == "666" || area[0] == '9' {
		return false
	}
	if group == "00" || serial == "0000" {
		return false
	}
	return isAllDigits(area) && isAllDigits(group) && isAllDigits(serial)
}

func isAllDigits(s string) bool {
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func hasBearerHint(s string) bool {
	limit := len(s) - 27
	if limit < 0 {
		return false
	}
	return scanBearerByte(s, limit, 'b') || scanBearerByte(s, limit, 'B')
}

func scanBearerByte(s string, limit int, ch byte) bool {
	for off := 0; off <= limit; {
		rel := strings.IndexByte(s[off:limit+1], ch)
		if rel < 0 {
			return false
		}
		i := off + rel
		if (s[i+1]|0x20) == 'e' &&
			(s[i+2]|0x20) == 'a' &&
			(s[i+3]|0x20) == 'r' &&
			(s[i+4]|0x20) == 'e' &&
			(s[i+5]|0x20) == 'r' {
			c := s[i+6]
			if c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' {
				return true
			}
		}
		off = i + 1
	}
	return false
}

func hasASCIISuffixFold(s string, end int, suffixLower string) bool {
	n := len(suffixLower)
	if end < n {
		return false
	}
	start := end - n
	for i := range n {
		if (s[start+i] | 0x20) != suffixLower[i] {
			return false
		}
	}
	return true
}

func hasCredKeyBefore(s string, sepIdx int) bool {
	end := sepIdx
	for end > 0 {
		c := s[end-1]
		if c != ' ' && c != '\t' && c != '\n' && c != '\r' && c != '\f' {
			break
		}
		end--
	}
	if end < 3 {
		return false
	}
	switch s[end-1] | 0x20 {
	case 'y':
		return hasASCIISuffixFold(s, end, "key")
	case 't':
		return hasASCIISuffixFold(s, end, "secret")
	case 'n':
		return hasASCIISuffixFold(s, end, "token")
	case 'd':
		return hasASCIISuffixFold(s, end, "password") || hasASCIISuffixFold(s, end, "passwd")
	default:
		return false
	}
}

func scanCredSep(s string, sep byte) bool {
	limit := len(s) - 16
	for off := 0; off < limit; {
		rel := strings.IndexByte(s[off:limit], sep)
		if rel < 0 {
			return false
		}
		i := off + rel
		if hasCredKeyBefore(s, i) {
			return true
		}
		off = i + 1
	}
	return false
}

func ContainsSecret(text string) (string, bool) {
	// Shortest possible match across all secretRules is us_ssn (11 bytes).
	if len(text) < 11 {
		return "", false
	}
	mask := secretCandidateMask(text)
	if mask == 0 {
		return "", false
	}
	for i, rule := range secretRules {
		if mask&(1<<uint(i)) == 0 {
			continue
		}
		matches := rule.re.FindAllStringSubmatch(text, -1)
		for _, m := range matches {
			candidate := m[0]
			if len(m) > 1 && m[1] != "" {
				candidate = m[1]
			}
			if isPlaceholderValue(candidate) {
				continue
			}
			if rule.kind == "credential_assignment" && !looksLikeSecretToken(candidate) {
				continue
			}
			if rule.kind == "credit_card" && !isValidLuhn(candidate) {
				continue
			}
			if rule.kind == "cn_id_card" && !isValidCNIDCard(candidate) {
				continue
			}
			if rule.kind == "us_ssn" && !isValidUSSSN(candidate) {
				continue
			}
			return rule.kind, true
		}
	}
	return "", false
}
func CheckSecret(field, text string) error {
	kind, ok := ContainsSecret(text)
	if !ok {
		return nil
	}
	msg := fmt.Sprintf("refused to store plaintext secret (%s) in memory", kind)
	zzIf(strings.TrimSpace(field) != "", func() { msg = fmt.Sprintf("refused to store plaintext secret (%s) in memory field %q", kind, field) })
	return &SecretError{Code: "secret_detected", Kind: kind, Field: field, Message: msg}
}
func CheckFields(fields map[string]string) error {
	for name, val := range fields {
		if err := CheckSecret(name, val); err != nil {
			return err
		}
	}
	return nil
}
func isPlaceholderValue(val string) bool {
	low := strings.ToLower(strings.TrimSpace(val))
	if low == "" || strings.HasPrefix(low, "$") || strings.HasPrefix(low, "<") || strings.HasPrefix(low, "{{") {
		return true
	}
	for _, p := range secretPlaceholders {
		if strings.Contains(low, p) {
			return true
		}
	}
	if len(low) >= 8 {
		first, allSame := low[0], true
		for i := 1; i < len(low); i++ {
			if low[i] != first {
				allSame = false
				break
			}
		}
		if allSame {
			return true
		}
	}
	return false
}
func looksLikeSecretToken(val string) bool {
	if len(val) < 16 || strings.HasPrefix(val, "/") || strings.HasPrefix(val, "./") || strings.HasPrefix(val, "~/") {
		return false
	}
	var hasLower, hasUpper, hasDigit int
	for _, r := range val {
		switch {
		case r >= 'a' && r <= 'z':
			hasLower = 1
		case r >= 'A' && r <= 'Z':
			hasUpper = 1
		case r >= '0' && r <= '9':
			hasDigit = 1
		}
	}
	return (hasLower+hasUpper+hasDigit) >= 2 || len(val) >= 24
}
