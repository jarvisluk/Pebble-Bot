package secretstore

import (
	"bytes"
	"io"
	"sort"
	"strings"
	"sync"
)

const RedactedPlaceholder = "[REDACTED]"

var redactedPlaceholderBytes = []byte(RedactedPlaceholder)

type RedactWriter struct {
	mu      sync.Mutex
	dst     io.Writer
	secrets [][]byte
	maxLen  int
	pending []byte
}

func NewRedactWriter(dst io.Writer, secrets []string) *RedactWriter {
	seen, list := make(map[string]struct{}, len(secrets)), make([]string, 0, len(secrets))
	for _, s := range secrets {
		if s == "" {
			continue
		}
		if _, ok := seen[s]; !ok {
			seen[s], list = struct{}{}, append(list, s)
		}
		if trimmed := strings.TrimRight(s, "\r\n"); trimmed != "" && trimmed != s {
			if _, ok := seen[trimmed]; !ok {
				seen[trimmed], list = struct{}{}, append(list, trimmed)
			}
		}
	}
	sort.Slice(list, func(i, j int) bool { return len(list[i]) > len(list[j]) })
	raw, maxLen := make([][]byte, 0, len(list)), 0
	for _, s := range list {
		b := []byte(s)
		raw = append(raw, b)
		zzIf(len(b) > maxLen, func() { maxLen = len(b) })
	}
	return &RedactWriter{dst: dst, secrets: raw, maxLen: maxLen}
}
func (w *RedactWriter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.secrets) == 0 {
		return w.dst.Write(p)
	}
	w.pending = append(w.pending, p...)
	w.pending = redactAll(w.pending, w.secrets)
	keep := w.maxLen - 1
	if keep = max(keep, 0); len(w.pending) > keep {
		emit := w.pending[:len(w.pending)-keep]
		if _, err := w.dst.Write(emit); err != nil {
			return 0, err
		}
		if keep > 0 {
			copy(w.pending, w.pending[len(w.pending)-keep:])
		}
		w.pending = w.pending[:keep]
	}
	return len(p), nil
}
func (w *RedactWriter) Flush() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.pending) == 0 {
		return nil
	}
	out := redactAll(w.pending, w.secrets)
	w.pending = nil
	_, err := w.dst.Write(out)
	return err
}
func redactAll(data []byte, secrets [][]byte) []byte {
	out := data
	for _, sec := range secrets {
		zzIf(len(sec) > 0 && bytes.Contains(out, sec), func() { out = bytes.ReplaceAll(out, sec, redactedPlaceholderBytes) })
	}
	return out
}
