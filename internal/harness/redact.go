package harness

import (
	"bot-hub/internal/secretstore"
	"bytes"
	"context"
	"errors"
	"strings"
	"sync"
)

const minRedactSecretBytes = 4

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

// RedactBytes redacts all occurrences of secrets in data using secretstore.RedactWriter.
func RedactBytes(data []byte, secrets []string) []byte {
	if len(data) == 0 || len(secrets) == 0 {
		return data
	}
	if !containsAnySecretBytes(data, secrets) {
		return data
	}
	norm := NormalizeRedactSecrets(secrets)
	if len(norm) == 0 {
		return data
	}
	var buf bytes.Buffer
	rw := secretstore.NewRedactWriter(&buf, norm)
	_, _ = rw.Write(data)
	_ = rw.Flush()
	return buf.Bytes()
}

// RedactString redacts all occurrences of secrets in s using secretstore.RedactWriter.
func RedactString(s string, secrets []string) string {
	if s == "" || len(secrets) == 0 {
		return s
	}
	if !containsAnySecretString(s, secrets) {
		return s
	}
	norm := NormalizeRedactSecrets(secrets)
	if len(norm) == 0 {
		return s
	}
	var buf bytes.Buffer
	rw := secretstore.NewRedactWriter(&buf, norm)
	_, _ = rw.Write([]byte(s))
	_ = rw.Flush()
	return buf.String()
}

// RedactError returns an error whose message has all secret values redacted.
// If the error is nil or contains no secret values, it is returned unchanged.
func RedactError(err error, secrets []string) error {
	if err == nil {
		return nil
	}
	raw := err.Error()
	redacted := RedactString(raw, secrets)
	if redacted == raw {
		return err
	}
	return errors.New(redacted)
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
	wrapped := opts
	wrapped.RedactSecrets = secrets

	var textMu sync.Mutex
	var textRW *secretstore.RedactWriter
	if origText := opts.OnText; origText != nil {
		textRW = secretstore.NewRedactWriter(callbackChunkWriter{cb: origText}, secrets)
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
		thoughtRW = secretstore.NewRedactWriter(callbackChunkWriter{cb: origThought}, secrets)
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
			res.Text = RedactString(res.Text, secrets)
		}
		if err != nil {
			err = RedactError(err, secrets)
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
	// Fast path: skip allocation when none of the secrets appear in the line.
	if !containsAnySecretBytes(line, secrets) {
		return line
	}
	return RedactBytes(line, secrets)
}
