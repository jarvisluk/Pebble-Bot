package terminal

import (
	"bytes"
	"encoding/binary"
	"math/bits"
	"strings"
	"unicode/utf8"
	"unsafe"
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

func isAlreadyCleanANSIGo(s string) bool {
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

func stripLineANSIAndControl(line string, firstESC int, dst []byte) (out []byte, ok bool) {
	n := len(line)
	dst = dst[:0]
	segStart := 0
	for i := firstESC; i < n; {
		if line[i] != 0x1b {
			rel := strings.IndexByte(line[i:], 0x1b)
			if rel < 0 {
				break
			}
			i += rel
		}
		if i > segStart {
			dst = append(dst, line[segStart:i]...)
		}
		if i+1 >= n {
			segStart = n
			break
		}
		nextByte := line[i+1]
		end := -1
		switch nextByte {
		case ']': // OSC: \x1b\][^\x07\x1b]*(?:\x07|\x1b\\)
			j := i + 2
			for j < n && line[j] != 0x07 && line[j] != 0x1b {
				j++
			}
			if j < n {
				if line[j] == 0x07 {
					end = j + 1
				} else if line[j] == 0x1b && j+1 < n && line[j+1] == '\\' {
					end = j + 2
				}
			} else {
				// Unclosed OSC may span multiple lines; fall back to full-buffer pass.
				return nil, false
			}
		case 'P', 'X', '^', '_': // DCS/SOS/PM/APC: \x1b[PX^_][^\x1b]*\x1b\\
			j := i + 2
			for j < n && line[j] != 0x1b {
				j++
			}
			if j+1 < n && line[j] == 0x1b && line[j+1] == '\\' {
				end = j + 2
			} else {
				// Unclosed DCS/SOS/PM/APC may span multiple lines; fall back.
				return nil, false
			}
		case '[': // CSI: \x1b\[[0-9;?]*[ -/]*[@-~]
			j := i + 2
			for j < n && ((line[j] >= '0' && line[j] <= '9') || line[j] == ';' || line[j] == '?') {
				j++
			}
			for j < n && line[j] >= ' ' && line[j] <= '/' {
				j++
			}
			if j < n && line[j] >= '@' && line[j] <= '~' {
				end = j + 1
			}
		case '(', ')', '#': // Charset/DEC double-byte: \x1b[()#][0-9A-Za-z]
			if i+2 < n {
				c2 := line[i+2]
				if (c2 >= '0' && c2 <= '9') || (c2 >= 'A' && c2 <= 'Z') || (c2 >= 'a' && c2 <= 'z') {
					end = i + 3
				}
			}
		default: // Single ESC: \x1b[@-Z\\-_]
			if (nextByte >= '@' && nextByte <= 'Z') || nextByte == '\\' || nextByte == '-' || nextByte == '_' {
				end = i + 2
			}
		}
		if end > i {
			i = end
			segStart = end
		} else {
			// Unrecognized ESC is a control char (< 0x20) and gets stripped.
			i++
			segStart = i
		}
	}
	if segStart < n {
		dst = append(dst, line[segStart:]...)
	}
	return dst, true
}

func resolveCROverwriteBytes(b []byte) []byte {
	if len(b) > 0 && b[len(b)-1] == '\r' {
		b = b[:len(b)-1]
	}
	if bytes.IndexByte(b, '\r') < 0 {
		return b
	}
	end := len(b)
	for end > 0 {
		cr := bytes.LastIndexByte(b[:end], '\r')
		seg := b[cr+1 : end]
		if len(seg) > 0 {
			return seg
		}
		if cr < 0 {
			break
		}
		end = cr
	}
	return nil
}

func applyBackspacesAndControlInPlace(b []byte) []byte {
	if bytes.IndexByte(b, '\b') >= 0 || bytes.IndexByte(b, 0x7f) >= 0 {
		w := 0
		for i := 0; i < len(b); {
			if b[i] == '\b' || b[i] == 0x7f {
				if w > 0 {
					w--
					for w > 0 && !utf8.RuneStart(b[w]) {
						w--
					}
				}
				i++
				continue
			}
			_, sz := utf8.DecodeRune(b[i:])
			if w != i {
				copy(b[w:w+sz], b[i:i+sz])
			}
			w += sz
			i += sz
		}
		b = b[:w]
	}
	firstCtrl := -1
	for i := 0; i < len(b); i++ {
		if b[i] < 0x20 && b[i] != '\t' {
			firstCtrl = i
			break
		}
	}
	if firstCtrl >= 0 {
		w := firstCtrl
		for i := firstCtrl + 1; i < len(b); i++ {
			c := b[i]
			if c < 0x20 && c != '\t' {
				continue
			}
			b[w] = c
			w++
		}
		b = b[:w]
	}
	return b
}

func trimRightSpaceTabBytes(b []byte) []byte {
	end := len(b)
	for end > 0 && (b[end-1] == ' ' || b[end-1] == '\t') {
		end--
	}
	return b[:end]
}

func StripANSI(raw string) string {
	if raw == "" {
		return ""
	}
	if isAlreadyCleanANSI(raw) {
		return raw
	}
	if out, ok := stripANSISinglePass(raw); ok {
		return out
	}
	return stripANSIFallback(raw)
}

func stripANSISinglePassGo(raw string) (string, bool) {
	var out strings.Builder
	out.Grow(len(raw))
	var lineStack [256]byte
	lineBuf := lineStack[:0]

	wroteAny := false
	pendingNewlines := 0
	pos := 0
	n := len(raw)
	for pos <= n {
		nl := strings.IndexByte(raw[pos:], '\n')
		var line string
		if nl < 0 {
			line = raw[pos:]
			pos = n + 1
		} else {
			line = raw[pos : pos+nl]
			pos += nl + 1
		}

		firstESC := strings.IndexByte(line, 0x1b)
		if firstESC < 0 {
			// Fast path: no ESC on this line.
			if len(line) > 0 && line[len(line)-1] == '\r' {
				line = line[:len(line)-1]
			}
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
			continue
		}

		stripped, ok := stripLineANSIAndControl(line, firstESC, lineBuf)
		if !ok {
			return "", false
		}
		lineBuf = stripped
		b := resolveCROverwriteBytes(stripped)
		b = applyBackspacesAndControlInPlace(b)
		b = trimRightSpaceTabBytes(b)
		if len(b) == 0 {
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
		out.Write(b)
		wroteAny = true
	}
	return out.String(), true
}

func stripANSIFallback(raw string) string {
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
	var stackBuf [256]byte
	var buf []byte
	if len(line) <= len(stackBuf) {
		buf = stackBuf[:0]
	} else {
		buf = make([]byte, 0, len(line))
	}
	for i := 0; i < len(line); i++ {
		c := line[i]
		if c == '\b' || c == 0x7f {
			if n := len(buf); n > 0 {
				if buf[n-1] < utf8.RuneSelf {
					buf = buf[:n-1]
				} else {
					_, sz := utf8.DecodeLastRune(buf)
					buf = buf[:n-sz]
				}
			}
			continue
		}
		buf = append(buf, c)
	}
	return string(buf)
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

func isASCIIWordByte(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_'
}

func isRegexSpaceByte(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f'
}

func equalASCIIFold(s, lowerTarget string) bool {
	if len(s) != len(lowerTarget) {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lowerTarget[i] {
			return false
		}
	}
	return true
}

func isSecretEnvKey(key string) bool {
	switch len(key) {
	case 6:
		return equalASCIIFold(key, "passwd")
	case 7:
		return equalASCIIFold(key, "api_key")
	case 8:
		return equalASCIIFold(key, "password")
	case 9:
		return equalASCIIFold(key, "api_token")
	case 10:
		return equalASCIIFold(key, "secret_key")
	case 12:
		return equalASCIIFold(key, "access_token")
	case 16:
		return equalASCIIFold(key, "pebble_api_token")
	default:
		return false
	}
}

func isBearerTokenByte(c byte) bool {
	return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') ||
		c == '.' || c == '_' || c == '~' || c == '+' || c == '/' || c == '=' || c == '-'
}

// redactBearerTokensFast matches bearerTokenRe: (?i)\b(bearer\s+)[A-Za-z0-9._~+/=-]{12,}
// using a SWAR 8-byte case-insensitive scan with zero allocations when no bearer token is present.
func redactBearerTokensFast(s string) string {
	n := len(s)
	if n < 19 { // len("bearer ") + 12
		return s
	}
	limit := n - 19
	sb := unsafe.Slice(unsafe.StringData(s), n)
	var b strings.Builder
	lastCopied := 0
	for i := 0; i <= limit; {
		// SWAR scan 8 bytes at a time for ASCII 'b' or 'B'.
		if i+8 <= limit+1 {
			w := binary.LittleEndian.Uint64(sb[i:]) | 0x2020202020202020
			x := w ^ 0x6262626262626262
			m := (x - 0x0101010101010101) &^ x & 0x8080808080808080
			if m == 0 {
				i += 8
				continue
			}
			i += bits.TrailingZeros64(m) >> 3
			if i > limit {
				break
			}
		} else {
			c := s[i]
			if c != 'b' && c != 'B' {
				i++
				continue
			}
		}
		if i > 0 && isASCIIWordByte(s[i-1]) {
			i++
			continue
		}
		if !equalASCIIFold(s[i:i+6], "bearer") {
			i++
			continue
		}
		j := i + 6
		if j >= n || !isRegexSpaceByte(s[j]) {
			i++
			continue
		}
		for j < n && isRegexSpaceByte(s[j]) {
			j++
		}
		tokStart := j
		for j < n && isBearerTokenByte(s[j]) {
			j++
		}
		if j-tokStart < 12 {
			i++
			continue
		}
		if b.Len() == 0 {
			b.Grow(n)
		}
		b.WriteString(s[lastCopied:tokStart])
		b.WriteString("[REDACTED]")
		lastCopied = j
		i = j
	}
	if lastCopied == 0 {
		return s
	}
	b.WriteString(s[lastCopied:])
	return b.String()
}

// redactEnvSecretsFast matches envSecretRe:
// (?i)\b((?:pebble_api_token|api_key|api_token|access_token|secret_key|password|passwd)\s*=\s*)([^\s'"]{6,})
// anchored on SIMD strings.IndexByte(..., '=') with zero allocations when no secret is present.
func redactEnvSecretsFast(s string) string {
	n := len(s)
	pos := 0
	lastCopied := 0
	var b strings.Builder
	for pos < n {
		rel := strings.IndexByte(s[pos:], '=')
		if rel < 0 {
			break
		}
		eq := pos + rel
		pos = eq + 1

		// Walk backward across optional \s* before '='.
		keyEnd := eq
		for keyEnd > lastCopied && isRegexSpaceByte(s[keyEnd-1]) {
			keyEnd--
		}
		// Walk backward across word chars to find the identifier immediately preceding '='.
		keyStart := keyEnd
		for keyStart > lastCopied && isASCIIWordByte(s[keyStart-1]) {
			keyStart--
		}
		if keyEnd-keyStart < 6 || keyEnd-keyStart > 16 {
			continue
		}
		// Word boundary check if keyStart == lastCopied > 0.
		if keyStart > 0 && isASCIIWordByte(s[keyStart-1]) {
			continue
		}
		if !isSecretEnvKey(s[keyStart:keyEnd]) {
			continue
		}

		// Walk forward across optional \s* after '='.
		valStart := eq + 1
		for valStart < n && isRegexSpaceByte(s[valStart]) {
			valStart++
		}
		valEnd := valStart
		for valEnd < n && !isRegexSpaceByte(s[valEnd]) && s[valEnd] != '\'' && s[valEnd] != '"' {
			valEnd++
		}
		if valEnd-valStart < 6 {
			continue
		}
		if b.Len() == 0 {
			b.Grow(n)
		}
		b.WriteString(s[lastCopied:valStart])
		b.WriteString("[REDACTED]")
		lastCopied = valEnd
		pos = valEnd
	}
	if lastCopied == 0 {
		return s
	}
	b.WriteString(s[lastCopied:])
	return b.String()
}

func matchPrivateKeyBanner(s string, pos int, prefix string) int {
	if !strings.HasPrefix(s[pos:], prefix) {
		return -1
	}
	i := pos + len(prefix)
	n := len(s)
	for i < n {
		c := s[i]
		if (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == ' ' {
			i++
			continue
		}
		break
	}
	const suffix = "PRIVATE KEY-----"
	// The greedy [A-Z0-9 ]* loop above consumed "PRIVATE KEY" too; backtrack to match suffix.
	endIdx := i
	if endIdx < len(suffix) {
		return -1
	}
	// Check if "PRIVATE KEY-----" ends at some position where the "-----" immediately follows i.
	if strings.HasPrefix(s[i:], "-----") {
		pkStart := i - len("PRIVATE KEY")
		if pkStart >= pos+len(prefix) && s[pkStart:i] == "PRIVATE KEY" {
			return i + 5
		}
	}
	return -1
}

// redactPrivateKeysFast matches (?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?-----END [A-Z0-9 ]*PRIVATE KEY-----
// without invoking regexp.
func redactPrivateKeysFast(s string) string {
	pos := strings.Index(s, "-----BEGIN ")
	if pos < 0 {
		return s
	}
	var b strings.Builder
	last := 0
	for pos >= 0 {
		headerEnd := matchPrivateKeyBanner(s, pos, "-----BEGIN ")
		if headerEnd < 0 {
			nextRel := strings.Index(s[pos+11:], "-----BEGIN ")
			if nextRel < 0 {
				break
			}
			pos = pos + 11 + nextRel
			continue
		}
		search := headerEnd
		footerEnd := -1
		for {
			endRel := strings.Index(s[search:], "-----END ")
			if endRel < 0 {
				break
			}
			endPos := search + endRel
			if fe := matchPrivateKeyBanner(s, endPos, "-----END "); fe > 0 {
				footerEnd = fe
				break
			}
			search = endPos + 9
		}
		if footerEnd < 0 {
			break
		}
		if b.Len() == 0 {
			est := len(s) - (footerEnd - pos) + len("[REDACTED PRIVATE KEY]")
			if est > 0 {
				b.Grow(est)
			}
		}
		b.WriteString(s[last:pos])
		b.WriteString("[REDACTED PRIVATE KEY]")
		last = footerEnd
		nextRel := strings.Index(s[last:], "-----BEGIN ")
		if nextRel < 0 {
			break
		}
		pos = last + nextRel
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

func RedactSecrets(text string) string {
	if text == "" {
		return ""
	}
	s := text
	if strings.Contains(s, "-----BEGIN ") {
		s = redactPrivateKeysFast(s)
	}
	s = redactBearerTokensFast(s)
	s = redactEnvSecretsFast(s)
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
		end := len(res)
		for end > 0 {
			idx := strings.LastIndexByte(res[:end], '\n')
			if idx < 0 {
				break
			}
			nlCount++
			if nlCount == maxLines {
				res = res[idx+1:]
				truncated = true
				break
			}
			end = idx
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
