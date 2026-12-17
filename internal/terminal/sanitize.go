package terminal

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

var (
	bearerTokenRe = regexp.MustCompile(`(?i)\b(bearer\s+)[A-Za-z0-9._~+/=-]{12,}`)
	envSecretRe   = regexp.MustCompile(`(?i)\b((?:pebble_api_token|api_key|api_token|access_token|secret_key|password|passwd)\s*=\s*)([^\s'"]{6,})`)
	privateKeyRe  = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?-----END [A-Z0-9 ]*PRIVATE KEY-----`)
)

// stripANSISequences removes OSC, DCS/SOS/PM/APC, CSI, and single-byte ESC
// sequences in a single linear pass without regex overhead.
func stripANSISequences(raw string) string {
	escIdx := strings.IndexByte(raw, 0x1b)
	if escIdx < 0 {
		return raw
	}
	var b strings.Builder
	b.Grow(len(raw))
	n := len(raw)
	segStart := 0
	for i := escIdx; i < n; {
		if raw[i] != 0x1b {
			next := strings.IndexByte(raw[i:], 0x1b)
			if next < 0 {
				break
			}
			i += next
		}
		if i+1 >= n {
			break
		}
		nextByte := raw[i+1]
		end := -1
		switch nextByte {
		case ']': // OSC: \x1b\][^\x07\x1b]*(?:\x07|\x1b\\)
			j := i + 2
			for j < n && raw[j] != 0x07 && raw[j] != 0x1b {
				j++
			}
			if j < n {
				if raw[j] == 0x07 {
					end = j + 1
				} else if raw[j] == 0x1b && j+1 < n && raw[j+1] == '\\' {
					end = j + 2
				}
			}
		case 'P', 'X', '^', '_': // DCS/SOS/PM/APC: \x1b[PX^_][^\x1b]*\x1b\\
			j := i + 2
			for j < n && raw[j] != 0x1b {
				j++
			}
			if j+1 < n && raw[j] == 0x1b && raw[j+1] == '\\' {
				end = j + 2
			}
		case '[': // CSI: \x1b\[[0-9;?]*[ -/]*[@-~]
			j := i + 2
			for j < n && ((raw[j] >= '0' && raw[j] <= '9') || raw[j] == ';' || raw[j] == '?') {
				j++
			}
			for j < n && raw[j] >= ' ' && raw[j] <= '/' {
				j++
			}
			if j < n && raw[j] >= '@' && raw[j] <= '~' {
				end = j + 1
			}
		case '(', ')', '#': // Charset/DEC double-byte: \x1b[()#][0-9A-Za-z]
			if i+2 < n {
				c := raw[i+2]
				if (c >= '0' && c <= '9') || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') {
					end = i + 3
				}
			}
		default: // Single ESC: \x1b[@-Z\\-_]
			if (nextByte >= '@' && nextByte <= 'Z') || nextByte == '\\' || nextByte == '-' || nextByte == '_' {
				end = i + 2
			}
		}
		if end > i {
			if i > segStart {
				b.WriteString(raw[segStart:i])
			}
			i = end
			segStart = end
		} else {
			i++
		}
	}
	if segStart < n {
		b.WriteString(raw[segStart:])
	}
	return b.String()
}

func isAlreadyCleanANSI(s string) bool {
	n := len(s)
	if n == 0 {
		return true
	}
	// Reject leading/trailing blank lines or trailing whitespace on final line.
	if s[0] == '\n' || s[n-1] == '\n' || s[n-1] == ' ' || s[n-1] == '\t' {
		return false
	}
	consecutiveBlank := 0
	lineStart := true
	lineHasContent := false
	for i := 0; i < n; i++ {
		c := s[i]
		if c == '\n' {
			if !lineHasContent {
				consecutiveBlank++
				if consecutiveBlank >= 2 {
					return false
				}
			} else {
				if i > 0 && (s[i-1] == ' ' || s[i-1] == '\t') {
					return false
				}
				consecutiveBlank = 0
			}
			lineStart = true
			lineHasContent = false
			continue
		}
		if c < 0x20 && c != '\t' { // catches \x1b, \r, \b, and all control chars
			return false
		}
		if c == 0x7f {
			return false
		}
		if c != ' ' && c != '\t' {
			lineHasContent = true
		}
		lineStart = false
	}
	_ = lineStart
	return lineHasContent
}

func StripANSI(raw string) string {
	if raw == "" {
		return ""
	}
	if isAlreadyCleanANSI(raw) {
		return raw
	}
	s := stripANSISequences(raw)
	var out strings.Builder
	out.Grow(len(s))

	wroteAny := false
	pendingNewlines := 0
	pos := 0
	n := len(s)
	for pos <= n {
		nl := strings.IndexByte(s[pos:], '\n')
		var line string
		if nl < 0 {
			line = s[pos:]
			pos = n + 1
		} else {
			line = s[pos : pos+nl]
			pos += nl + 1
		}
		// Strip trailing \r from CRLF.
		if len(line) > 0 && line[len(line)-1] == '\r' {
			line = line[:len(line)-1]
		}
		// Resolve carriage-return overwrites without allocating a slice.
		if strings.IndexByte(line, '\r') >= 0 {
			kept := ""
			end := len(line)
			for end > 0 {
				cr := strings.LastIndexByte(line[:end], '\r')
				seg := line[cr+1 : end]
				if seg != "" {
					kept = seg
					break
				}
				if cr < 0 {
					break
				}
				end = cr
			}
			line = kept
		}
		line = applyBackspaces(line)
		line = stripControlChars(line)
		line = strings.TrimRight(line, " \t")

		if line == "" {
			if wroteAny {
				pendingNewlines++
			}
			continue
		}
		if wroteAny {
			if pendingNewlines >= 1 {
				out.WriteString("\n\n")
			} else {
				out.WriteByte('\n')
			}
		}
		pendingNewlines = 0
		out.WriteString(line)
		wroteAny = true
	}
	return out.String()
}

func applyBackspaces(line string) string {
	if strings.IndexByte(line, '\b') < 0 && strings.IndexByte(line, 0x7f) < 0 {
		return line
	}
	runes := make([]rune, 0, len(line))
	for _, r := range line {
		if r == '\b' || r == 0x7f {
			zzIf(len(runes) > 0, func() { runes = runes[:len(runes)-1] })
			continue
		}
		runes = append(runes, r)
	}
	return string(runes)
}

func stripControlChars(line string) string {
	firstCtrl := -1
	for i := 0; i < len(line); i++ {
		c := line[i]
		if c < 0x20 && c != '\t' {
			firstCtrl = i
			break
		}
	}
	if firstCtrl < 0 {
		return line
	}
	var b strings.Builder
	b.Grow(len(line))
	segStart := 0
	for i := firstCtrl; i < len(line); i++ {
		c := line[i]
		if c < 0x20 && c != '\t' {
			if i > segStart {
				b.WriteString(line[segStart:i])
			}
			segStart = i + 1
		}
	}
	if segStart < len(line) {
		b.WriteString(line[segStart:])
	}
	return b.String()
}

func containsASCIIFold(s, lowerNeedle string) bool {
	nLen := len(lowerNeedle)
	if nLen == 0 || len(s) < nLen {
		return false
	}
	firstLo := lowerNeedle[0]
	firstHi := firstLo - ('a' - 'A')
	limit := len(s) - nLen
	for i := 0; i <= limit; i++ {
		c := s[i]
		if c != firstLo && c != firstHi {
			continue
		}
		match := true
		for j := 1; j < nLen; j++ {
			b := s[i+j]
			if b >= 'A' && b <= 'Z' {
				b += 'a' - 'A'
			}
			if b != lowerNeedle[j] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

func RedactSecrets(text string) string {
	if text == "" {
		return ""
	}
	s := text
	if strings.Contains(s, "-----BEGIN ") {
		s = privateKeyRe.ReplaceAllString(s, "[REDACTED PRIVATE KEY]")
	}
	if containsASCIIFold(s, "bearer") {
		s = bearerTokenRe.ReplaceAllString(s, "${1}[REDACTED]")
	}
	if strings.IndexByte(s, '=') >= 0 && (containsASCIIFold(s, "token") || containsASCIIFold(s, "key") || containsASCIIFold(s, "pass")) {
		s = envSecretRe.ReplaceAllString(s, "${1}[REDACTED]")
	}
	return s
}

func CleanForBot(raw string) string { return RedactSecrets(StripANSI(raw)) }

func TailLinesAndBytes(text string, maxLines, maxBytes int) (string, bool) {
	if text == "" {
		return "", false
	}
	truncated, res := false, text
	if maxLines > 0 {
		nlCount := 0
		for i := len(res) - 1; i >= 0; i-- {
			if res[i] == '\n' {
				nlCount++
				if nlCount == maxLines {
					res = res[i+1:]
					truncated = true
					break
				}
			}
		}
	}
	if maxBytes > 0 && len(res) > maxBytes {
		cut := len(res) - maxBytes
		for cut < len(res) && !utf8.RuneStart(res[cut]) {
			cut++
		}
		res = res[cut:]
		if idx := strings.IndexByte(res, '\n'); idx >= 0 && idx < len(res)-1 {
			res = res[idx+1:]
		}
		truncated = true
	}
	return strings.Trim(res, "\n"), truncated
}
