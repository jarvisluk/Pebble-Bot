package terminal

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

var (
	oscSeqRe       = regexp.MustCompile(`\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)`)
	dcsSeqRe       = regexp.MustCompile(`\x1b[PX^_][^\x1b]*\x1b\\`)
	csiSeqRe       = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)
	escSingleRe    = regexp.MustCompile(`\x1b[@-Z\\-_]|\x1b[()#][0-9A-Za-z]`)
	bearerTokenRe  = regexp.MustCompile(`(?i)\b(bearer\s+)[A-Za-z0-9._~+/=-]{12,}`)
	envSecretRe    = regexp.MustCompile(`(?i)\b((?:pebble_api_token|api_key|api_token|access_token|secret_key|password|passwd)\s*=\s*)([^\s'"]{6,})`)
	privateKeyRe   = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?-----END [A-Z0-9 ]*PRIVATE KEY-----`)
	blankMultiLine = regexp.MustCompile(`\n{3,}`)
)

func StripANSI(raw string) string {
	if raw == "" {
		return ""
	}
	s := oscSeqRe.ReplaceAllString(raw, "")
	s = dcsSeqRe.ReplaceAllString(s, "")
	s = csiSeqRe.ReplaceAllString(s, "")
	s = escSingleRe.ReplaceAllString(s, "")
	s = strings.ReplaceAll(s, "\r\n", "\n")

	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		if strings.ContainsRune(line, '\r') {
			parts := strings.Split(line, "\r")
			kept := ""
			for i := len(parts) - 1; i >= 0; i-- {
				if parts[i] != "" {
					kept = parts[i]
					break
				}
			}
			line = kept
		}
		line = applyBackspaces(line)
		line = stripControlChars(line)
		out = append(out, strings.TrimRight(line, " \t"))
	}
	joined := strings.Join(out, "\n")
	joined = blankMultiLine.ReplaceAllString(joined, "\n\n")
	return strings.Trim(joined, "\n")
}

func applyBackspaces(line string) string {
	if !strings.ContainsRune(line, '\b') && !strings.ContainsRune(line, 0x7f) {
		return line
	}
	runes := make([]rune, 0, len(line))
	for _, r := range line {
		if r == '\b' || r == 0x7f {
			if len(runes) > 0 {
				runes = runes[:len(runes)-1]
			}
			continue
		}
		runes = append(runes, r)
	}
	return string(runes)
}

func stripControlChars(line string) string {
	var b strings.Builder
	b.Grow(len(line))
	for _, r := range line {
		if r == '\t' || r >= 0x20 {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func RedactSecrets(text string) string {
	if text == "" {
		return ""
	}
	s := privateKeyRe.ReplaceAllString(text, "[REDACTED PRIVATE KEY]")
	s = bearerTokenRe.ReplaceAllString(s, "${1}[REDACTED]")
	s = envSecretRe.ReplaceAllString(s, "${1}[REDACTED]")
	return s
}

func CleanForBot(raw string) string {
	return RedactSecrets(StripANSI(raw))
}

func TailLinesAndBytes(text string, maxLines, maxBytes int) (string, bool) {
	if text == "" {
		return "", false
	}
	truncated := false
	res := text
	if maxLines > 0 {
		lines := strings.Split(res, "\n")
		if len(lines) > maxLines {
			lines = lines[len(lines)-maxLines:]
			res = strings.Join(lines, "\n")
			truncated = true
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
