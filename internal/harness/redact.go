package harness

import (
	"bot-hub/internal/secretstore"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/url"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"
)

const (
	minRedactSecretBytes        = 4
	minEncodedRedactSecretBytes = 6
)

func lowerPercentEscapes(s string) string {
	hasUpper := false
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			c1, c2 := s[i+1], s[i+2]
			if (c1 >= 'A' && c1 <= 'F') || (c2 >= 'A' && c2 <= 'F') {
				hasUpper = true
				break
			}
			i += 2
		}
	}
	if !hasUpper {
		return s
	}
	b := []byte(s)
	for i := 0; i < len(b); i++ {
		if b[i] == '%' && i+2 < len(b) {
			if b[i+1] >= 'A' && b[i+1] <= 'F' {
				b[i+1] += 'a' - 'A'
			}
			if b[i+2] >= 'A' && b[i+2] <= 'F' {
				b[i+2] += 'a' - 'A'
			}
			i += 2
		}
	}
	return string(b)
}

func appendUniqueVariant(out *[]string, seen map[string]struct{}, v string) {
	if len(v) < minRedactSecretBytes {
		return
	}
	if _, ok := seen[v]; ok {
		return
	}
	seen[v] = struct{}{}
	*out = append(*out, v)
}

func needsJSONEscape(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 || c >= 0x80 || c == '"' || c == '\\' || c == '<' || c == '>' || c == '&' {
			return true
		}
	}
	return false
}

const redactHex = "0123456789abcdef"

func jsonEscapeInner(s string) string {
	if !needsJSONEscape(s) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 8)
	start := 0
	for i := 0; i < len(s); {
		if c := s[i]; c < utf8.RuneSelf {
			if c >= 0x20 && c != '\\' && c != '"' && c != '<' && c != '>' && c != '&' {
				i++
				continue
			}
			if start < i {
				b.WriteString(s[start:i])
			}
			switch c {
			case '\\', '"':
				b.WriteByte('\\')
				b.WriteByte(c)
			case '\n':
				b.WriteString(`\n`)
			case '\r':
				b.WriteString(`\r`)
			case '\t':
				b.WriteString(`\t`)
			case '\b':
				b.WriteString(`\b`)
			case '\f':
				b.WriteString(`\f`)
			default:
				b.WriteString(`\u00`)
				b.WriteByte(redactHex[c>>4])
				b.WriteByte(redactHex[c&0x0f])
			}
			i++
			start = i
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			if start < i {
				b.WriteString(s[start:i])
			}
			b.WriteRune(utf8.RuneError)
			i += size
			start = i
			continue
		}
		if r == '\u2028' || r == '\u2029' {
			if start < i {
				b.WriteString(s[start:i])
			}
			b.WriteString(`\u202`)
			b.WriteByte(redactHex[r&0x0f])
			i += size
			start = i
			continue
		}
		i += size
	}
	if start < len(s) {
		b.WriteString(s[start:])
	}
	return b.String()
}

func appendEncodedVariants(out *[]string, seen map[string]struct{}, raw string) {
	if len(raw) < minEncodedRedactSecretBytes {
		return
	}
	rb := []byte(raw)
	// Base64 (standard, raw standard, URL-safe, raw URL-safe)
	appendUniqueVariant(out, seen, base64.StdEncoding.EncodeToString(rb))
	appendUniqueVariant(out, seen, base64.RawStdEncoding.EncodeToString(rb))
	appendUniqueVariant(out, seen, base64.URLEncoding.EncodeToString(rb))
	appendUniqueVariant(out, seen, base64.RawURLEncoding.EncodeToString(rb))
	// URL-encoded (query & path, upper & lower hex escapes)
	qe := url.QueryEscape(raw)
	appendUniqueVariant(out, seen, qe)
	appendUniqueVariant(out, seen, lowerPercentEscapes(qe))
	pe := url.PathEscape(raw)
	appendUniqueVariant(out, seen, pe)
	appendUniqueVariant(out, seen, lowerPercentEscapes(pe))
	// Hex-encoded (lower & upper)
	hx := hex.EncodeToString(rb)
	appendUniqueVariant(out, seen, hx)
	appendUniqueVariant(out, seen, strings.ToUpper(hx))
	// JSON-escaped inner form (e.g. quotes, backslashes, <, >, &)
	appendUniqueVariant(out, seen, jsonEscapeInner(raw))
}

// expandRedactSecrets returns deduplicated raw secrets plus encoded variants
// (Base64 std/raw/url/rawurl, URL query/path upper/lower, Hex lower/upper,
// JSON-escaped) sorted longest-first so padded encodings match before unpadded ones.
func expandRedactSecrets(secrets []string) []string {
	if len(secrets) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(secrets)*8)
	out := make([]string, 0, len(secrets)*8)
	for _, s := range secrets {
		if len(s) < minRedactSecretBytes {
			continue
		}
		appendUniqueVariant(&out, seen, s)
		trimmed := strings.TrimRight(s, "\r\n")
		if len(trimmed) >= minRedactSecretBytes && trimmed != s {
			appendUniqueVariant(&out, seen, trimmed)
		}
		base := s
		if len(trimmed) >= minEncodedRedactSecretBytes {
			base = trimmed
		}
		appendEncodedVariants(&out, seen, base)
		if base != s && len(s) >= minEncodedRedactSecretBytes {
			appendEncodedVariants(&out, seen, s)
		}
	}
	if len(out) == 0 {
		return nil
	}
	sort.SliceStable(out, func(i, j int) bool {
		return len(out[i]) > len(out[j])
	})
	return out
}

// NormalizeRedactSecrets deduplicates non-empty secret values that are long enough
// to redact safely without mangling trivial flags such as "1" or "ok".
func NormalizeRedactSecrets(secrets []string) []string {
	if len(secrets) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(secrets))
	out := make([]string, 0, len(secrets))
	for _, s := range secrets {
		if len(s) < minRedactSecretBytes {
			continue
		}
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}

// containsAnySecretString performs a zero-allocation, mathematically exact
// pre-scan using a stack-local absent-byte bitmap and SIMD IndexByte checks.
// Returns true if any secret of length >= minRedactSecretBytes is a substring of s.
func containsAnySecretString(s string, secrets []string) bool {
	if s == "" || len(secrets) == 0 {
		return false
	}
	var absent [4]uint64
	var present [4]uint64
	sLen := len(s)
	for _, sec := range secrets {
		if len(sec) < minRedactSecretBytes {
			continue
		}
		trimmed := sec
		for len(trimmed) > 0 && (trimmed[len(trimmed)-1] == '\n' || trimmed[len(trimmed)-1] == '\r') {
			trimmed = trimmed[:len(trimmed)-1]
		}
		if len(trimmed) > 0 {
			sec = trimmed
		}
		n := len(sec)
		if n > sLen {
			continue
		}
		last := sec[n-1]
		lWord, lBit := last>>6, uint64(1)<<(last&63)
		if absent[lWord]&lBit != 0 {
			continue
		}
		if present[lWord]&lBit == 0 {
			if strings.IndexByte(s, last) < 0 {
				absent[lWord] |= lBit
				continue
			}
			present[lWord] |= lBit
		}
		mid := sec[n>>1]
		mWord, mBit := mid>>6, uint64(1)<<(mid&63)
		if absent[mWord]&mBit != 0 {
			continue
		}
		if present[mWord]&mBit == 0 {
			if strings.IndexByte(s, mid) < 0 {
				absent[mWord] |= mBit
				continue
			}
			present[mWord] |= mBit
		}
		if strings.Contains(s, sec) {
			return true
		}
	}
	return false
}

// containsAnySecretBytes is the zero-allocation []byte counterpart to
// containsAnySecretString.
func containsAnySecretBytes(data []byte, secrets []string) bool {
	if len(data) == 0 || len(secrets) == 0 {
		return false
	}
	var absent [4]uint64
	var present [4]uint64
	dLen := len(data)
	for _, sec := range secrets {
		if len(sec) < minRedactSecretBytes {
			continue
		}
		trimmed := sec
		for len(trimmed) > 0 && (trimmed[len(trimmed)-1] == '\n' || trimmed[len(trimmed)-1] == '\r') {
			trimmed = trimmed[:len(trimmed)-1]
		}
		if len(trimmed) > 0 {
			sec = trimmed
		}
		n := len(sec)
		if n > dLen {
			continue
		}
		last := sec[n-1]
		lWord, lBit := last>>6, uint64(1)<<(last&63)
		if absent[lWord]&lBit != 0 {
			continue
		}
		if present[lWord]&lBit == 0 {
			if bytes.IndexByte(data, last) < 0 {
				absent[lWord] |= lBit
				continue
			}
			present[lWord] |= lBit
		}
		mid := sec[n>>1]
		mWord, mBit := mid>>6, uint64(1)<<(mid&63)
		if absent[mWord]&mBit != 0 {
			continue
		}
		if present[mWord]&mBit == 0 {
			if bytes.IndexByte(data, mid) < 0 {
				absent[mWord] |= mBit
				continue
			}
			present[mWord] |= mBit
		}
		if bytes.Contains(data, []byte(sec)) {
			return true
		}
	}
	return false
}

func redactBytesWithExpanded(data []byte, expanded []string) []byte {
	if len(data) == 0 || len(expanded) == 0 || !containsAnySecretBytes(data, expanded) {
		return data
	}
	var buf bytes.Buffer
	rw := secretstore.NewRedactWriter(&buf, expanded)
	_, _ = rw.Write(data)
	_ = rw.Flush()
	return buf.Bytes()
}

func redactStringWithExpanded(s string, expanded []string) string {
	if s == "" || len(expanded) == 0 || !containsAnySecretString(s, expanded) {
		return s
	}
	var buf bytes.Buffer
	rw := secretstore.NewRedactWriter(&buf, expanded)
	_, _ = rw.Write([]byte(s))
	_ = rw.Flush()
	return buf.String()
}

func redactErrorWithExpanded(err error, expanded []string) error {
	if err == nil {
		return nil
	}
	raw := err.Error()
	redacted := redactStringWithExpanded(raw, expanded)
	if redacted == raw {
		return err
	}
	return errors.New(redacted)
}

// RedactBytes redacts all occurrences of secrets (and encoded variants) in data
// using secretstore.RedactWriter.
func RedactBytes(data []byte, secrets []string) []byte {
	if len(data) == 0 || len(secrets) == 0 {
		return data
	}
	return redactBytesWithExpanded(data, expandRedactSecrets(secrets))
}

// RedactString redacts all occurrences of secrets (and encoded variants) in s
// using secretstore.RedactWriter.
func RedactString(s string, secrets []string) string {
	if s == "" || len(secrets) == 0 {
		return s
	}
	return redactStringWithExpanded(s, expandRedactSecrets(secrets))
}

// RedactError returns an error whose message has all secret values redacted.
// If the error is nil or contains no secret values, it is returned unchanged.
func RedactError(err error, secrets []string) error {
	if err == nil {
		return nil
	}
	return redactErrorWithExpanded(err, expandRedactSecrets(secrets))
}

type callbackChunkWriter struct {
	cb func(string)
}

func (w callbackChunkWriter) Write(p []byte) (int, error) {
	if len(p) > 0 && w.cb != nil {
		w.cb(string(p))
	}
	return len(p), nil
}

// WrapRunOptionsWithRedaction wraps opts.OnText and opts.OnThought with streaming
// secretstore.RedactWriter instances so arbitrary injected envRefs vault secrets
// are redacted even across chunk boundaries. Call the returned finalize function
// after the turn completes to flush pending buffered bytes and redact res.Text / err.
func WrapRunOptionsWithRedaction(opts RunOptions) (RunOptions, func(*TurnResult, error) (*TurnResult, error)) {
	secrets := NormalizeRedactSecrets(opts.RedactSecrets)
	if len(secrets) == 0 {
		return opts, func(res *TurnResult, err error) (*TurnResult, error) { return res, err }
	}
	expanded := expandRedactSecrets(secrets)
	wrapped := opts
	wrapped.RedactSecrets = secrets

	var textMu sync.Mutex
	var textRW *secretstore.RedactWriter
	if origText := opts.OnText; origText != nil {
		textRW = secretstore.NewRedactWriter(callbackChunkWriter{cb: origText}, expanded)
		wrapped.OnText = func(chunk string) {
			if chunk == "" {
				return
			}
			textMu.Lock()
			_, _ = textRW.Write([]byte(chunk))
			textMu.Unlock()
		}
		origBreak := opts.OnTextBreak
		wrapped.OnTextBreak = func() {
			textMu.Lock()
			_ = textRW.Flush()
			textMu.Unlock()
			if origBreak != nil {
				origBreak()
			}
		}
	}

	var thoughtMu sync.Mutex
	var thoughtRW *secretstore.RedactWriter
	if origThought := opts.OnThought; origThought != nil {
		thoughtRW = secretstore.NewRedactWriter(callbackChunkWriter{cb: origThought}, expanded)
		wrapped.OnThought = func(chunk string) {
			if chunk == "" {
				return
			}
			thoughtMu.Lock()
			_, _ = thoughtRW.Write([]byte(chunk))
			thoughtMu.Unlock()
		}
	}
	if origToolState := opts.OnToolState; origToolState != nil {
		wrapped.OnToolState = func(openCount int, activeTool string) {
			origToolState(openCount, RedactString(activeTool, secrets))
		}
	}

	finalize := func(res *TurnResult, err error) (*TurnResult, error) {
		if textRW != nil {
			textMu.Lock()
			_ = textRW.Flush()
			textMu.Unlock()
		}
		if thoughtRW != nil {
			thoughtMu.Lock()
			_ = thoughtRW.Flush()
			thoughtMu.Unlock()
		}
		if res != nil && res.Text != "" {
			res.Text = redactStringWithExpanded(res.Text, expanded)
		}
		if err != nil {
			err = redactErrorWithExpanded(err, expanded)
		}
		return res, err
	}
	return wrapped, finalize
}

// RunTurnWithRedaction executes runner.RunTurn with streaming secret redaction
// when opts.RedactSecrets is non-empty.
func RunTurnWithRedaction(ctx context.Context, runner Harness, opts RunOptions) (*TurnResult, error) {
	wrapped, finalize := WrapRunOptionsWithRedaction(opts)
	res, err := runner.RunTurn(ctx, wrapped)
	return finalize(res, err)
}

func redactLineBytes(line []byte, secrets []string) []byte {
	if len(line) == 0 || len(secrets) == 0 {
		return line
	}
	return RedactBytes(line, secrets)
}

func hasASCIISuffixFoldACP(s string, end int, suffixLower string) bool {
	n := len(suffixLower)
	if end < n {
		return false
	}
	start := end - n
	for i := 0; i < n; i++ {
		c := s[start+i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != suffixLower[i] {
			return false
		}
	}
	return true
}

func hasACPSecretKeyBefore(s string, sepIdx int) bool {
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
	c := s[end-1]
	if c >= 'A' && c <= 'Z' {
		c += 'a' - 'A'
	}
	switch c {
	case 'y':
		return hasASCIISuffixFoldACP(s, end, "key")
	case 'n':
		return hasASCIISuffixFoldACP(s, end, "token") || hasASCIISuffixFoldACP(s, end, "authorization")
	case 't':
		return hasASCIISuffixFoldACP(s, end, "secret")
	case 'd':
		return hasASCIISuffixFoldACP(s, end, "password")
	default:
		return false
	}
}

func hasACPSecretHint(s string) bool {
	// Check for case-insensitive "bearer" followed by whitespace.
	for off := 0; off+7 <= len(s); {
		relB := strings.IndexByte(s[off:len(s)-6], 'b')
		relU := strings.IndexByte(s[off:len(s)-6], 'B')
		rel := relB
		if rel < 0 || (relU >= 0 && relU < rel) {
			rel = relU
		}
		if rel < 0 {
			break
		}
		i := off + rel
		if (s[i+1]|0x20) == 'e' &&
			(s[i+2]|0x20) == 'a' &&
			(s[i+3]|0x20) == 'r' &&
			(s[i+4]|0x20) == 'e' &&
			(s[i+5]|0x20) == 'r' {
			ws := s[i+6]
			if ws == ' ' || ws == '\t' || ws == '\n' || ws == '\r' || ws == '\f' {
				return true
			}
		}
		off = i + 1
	}
	// Check for ':' or '=' preceded by a secret key word.
	for _, sep := range []byte{':', '='} {
		for off := 0; off < len(s); {
			rel := strings.IndexByte(s[off:], sep)
			if rel < 0 {
				break
			}
			pos := off + rel
			if hasACPSecretKeyBefore(s, pos) {
				return true
			}
			off = pos + 1
		}
	}
	return false
}

func isACPSecretWS(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f'
}

func isACPBearerTokenChar(c byte) bool {
	return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') ||
		c == '.' || c == '_' || c == '~' || c == '+' || c == '/' || c == '=' || c == '-'
}

func isACPSecretValStop(c byte) bool {
	return isACPSecretWS(c) || c == ',' || c == ';' || c == '\'' || c == '"' || c == '}' || c == ']'
}

func matchACPSecretKeywordAt(s string, i int) int {
	rem := len(s) - i
	if rem < 5 {
		return 0
	}
	switch s[i] | 0x20 {
	case 'b':
		if rem >= 7 && (s[i+1]|0x20) == 'e' && (s[i+2]|0x20) == 'a' && (s[i+3]|0x20) == 'r' && (s[i+4]|0x20) == 'e' && (s[i+5]|0x20) == 'r' && isACPSecretWS(s[i+6]) {
			return 6
		}
	case 'a':
		if rem >= 6 && (s[i+1]|0x20) == 'p' && (s[i+2]|0x20) == 'i' {
			j := i + 3
			if j < len(s) && (s[j] == '_' || s[j] == '-') {
				j++
			}
			if j+3 <= len(s) && (s[j]|0x20) == 'k' && (s[j+1]|0x20) == 'e' && (s[j+2]|0x20) == 'y' {
				return (j + 3) - i
			}
		}
		if rem >= 13 &&
			(s[i+1]|0x20) == 'u' && (s[i+2]|0x20) == 't' && (s[i+3]|0x20) == 'h' &&
			(s[i+4]|0x20) == 'o' && (s[i+5]|0x20) == 'r' && (s[i+6]|0x20) == 'i' &&
			(s[i+7]|0x20) == 'z' && (s[i+8]|0x20) == 'a' && (s[i+9]|0x20) == 't' &&
			(s[i+10]|0x20) == 'i' && (s[i+11]|0x20) == 'o' && (s[i+12]|0x20) == 'n' {
			return 13
		}
	case 't':
		if rem >= 5 && (s[i+1]|0x20) == 'o' && (s[i+2]|0x20) == 'k' && (s[i+3]|0x20) == 'e' && (s[i+4]|0x20) == 'n' {
			return 5
		}
	case 's':
		if rem >= 6 && (s[i+1]|0x20) == 'e' && (s[i+2]|0x20) == 'c' && (s[i+3]|0x20) == 'r' && (s[i+4]|0x20) == 'e' && (s[i+5]|0x20) == 't' {
			return 6
		}
	case 'p':
		if rem >= 8 && (s[i+1]|0x20) == 'a' && (s[i+2]|0x20) == 's' && (s[i+3]|0x20) == 's' &&
			(s[i+4]|0x20) == 'w' && (s[i+5]|0x20) == 'o' && (s[i+6]|0x20) == 'r' && (s[i+7]|0x20) == 'd' {
			return 8
		}
	}
	return 0
}

func redactACPSecretsFast(s string) string {
	n := len(s)
	var b strings.Builder
	last := 0
	for i := 0; i < n; {
		kwLen := matchACPSecretKeywordAt(s, i)
		if kwLen == 0 {
			i++
			continue
		}
		end := 0
		if kwLen == 6 && (s[i]|0x20) == 'b' {
			j := i + 6
			for j < n && isACPSecretWS(s[j]) {
				j++
			}
			valStart := j
			for j < n && isACPBearerTokenChar(s[j]) {
				j++
			}
			if j > valStart {
				end = j
			}
		} else {
			j := i + kwLen
			for j < n && isACPSecretWS(s[j]) {
				j++
			}
			if j < n && (s[j] == ':' || s[j] == '=') {
				j++
				for j < n && isACPSecretWS(s[j]) {
					j++
				}
				valStart := j
				for j < n && !isACPSecretValStop(s[j]) {
					j++
				}
				if j > valStart {
					end = j
				}
			}
		}
		if end == 0 {
			i++
			continue
		}
		if b.Cap() == 0 {
			b.Grow(n)
		}
		b.WriteString(s[last:i])
		b.WriteString("[REDACTED]")
		last = end
		i = end
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

func redactACPLogText(s string, maxBytes int) string {
	if s = strings.TrimSpace(s); s == "" {
		return ""
	}
	if hasACPSecretHint(s) {
		s = redactACPSecretsFast(s)
	}
	if maxBytes > 0 && len(s) > maxBytes {
		s = "..." + s[len(s)-maxBytes:]
	}
	return s
}
