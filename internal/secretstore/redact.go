package secretstore

import (
	"bytes"
	"io"
	"sort"
	"strings"
)

const RedactedPlaceholder = "[REDACTED]"

type RedactWriter struct {
	dst     io.Writer
	secrets [][]byte
	maxLen  int
	pending []byte
}

func NewRedactWriter(dst io.Writer, secrets []string) *RedactWriter {
	seen := make(map[string]struct{}, len(secrets))
	list := make([]string, 0, len(secrets))
	for _, s := range secrets {
		if s == "" {
			continue
		}
		if _, ok := seen[s]; !ok {
			seen[s] = struct{}{}
			list = append(list, s)
		}
		trimmed := strings.TrimRight(s, "\r\n")
		if trimmed != "" && trimmed != s {
			if _, ok := seen[trimmed]; !ok {
				seen[trimmed] = struct{}{}
				list = append(list, trimmed)
			}
		}
	}
	sort.Slice(list, func(i, j int) bool {
		return len(list[i]) > len(list[j])
	})
	raw := make([][]byte, 0, len(list))
	maxLen := 0
	for _, s := range list {
		b := []byte(s)
		raw = append(raw, b)
		if len(b) > maxLen {
			maxLen = len(b)
		}
	}
	return &RedactWriter{
		dst:     dst,
		secrets: raw,
		maxLen:  maxLen,
	}
}

func (w *RedactWriter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if len(w.secrets) == 0 {
		return w.dst.Write(p)
	}
	w.pending = append(w.pending, p...)
	w.pending = redactAll(w.pending, w.secrets)
	keep := w.maxLen - 1
	if keep < 0 {
		keep = 0
	}
	if len(w.pending) > keep {
		emit := w.pending[:len(w.pending)-keep]
		if _, err := w.dst.Write(emit); err != nil {
			return 0, err
		}
		rem := make([]byte, keep)
		copy(rem, w.pending[len(w.pending)-keep:])
		w.pending = rem
	}
	return len(p), nil
}

func (w *RedactWriter) Flush() error {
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
	repl := []byte(RedactedPlaceholder)
	for _, sec := range secrets {
		if len(sec) > 0 && bytes.Contains(out, sec) {
			out = bytes.ReplaceAll(out, sec, repl)
		}
	}
	return out
}
