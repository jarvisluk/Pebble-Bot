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
