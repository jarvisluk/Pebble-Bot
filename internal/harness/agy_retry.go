package harness

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

var (
	agyRetryLineRE   = regexp.MustCompile(`Run:\s*attempt\s+(\d+)\s+failed\s+\((.+?)\),\s*retrying\s+in\s+([^\s]+)`)
	agyHTTPStatusRE  = regexp.MustCompile(`(?i)\b(?:http|status(?:\s+code)?)\s*[:=]?\s*(\d{3})\b`)
	agyRetryPollWait = 100 * time.Millisecond
)

func allocAgyACPLogFile(geminiDir, stateDir, botID string) (logFile string, owned bool) {
	safeBot := sanitizeFileComponent(botID)
	if safeBot == "" {
		safeBot = "bot"
	}
	name := "acp-retry-" + safeBot + "-" + newUUID() + ".log"
	if dir := strings.TrimSpace(geminiDir); dir != "" {
		logDir := filepath.Join(dir, agyAppDataDir, "log")
		if err := os.MkdirAll(logDir, 0o700); err == nil {
			return filepath.Join(logDir, name), true
		}
	}
	if dir := strings.TrimSpace(stateDir); dir != "" {
		logDir := filepath.Join(dir, "agy-logs")
		if err := os.MkdirAll(logDir, 0o700); err == nil {
			return filepath.Join(logDir, name), true
		}
	}
	return filepath.Join(os.TempDir(), name), true
}

func sanitizeFileComponent(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
		if b.Len() >= 48 {
			break
		}
	}
	return b.String()
}

func parseAgyRetryLine(line string) (RetryNotice, bool) {
	m := agyRetryLineRE.FindStringSubmatch(line)
	if len(m) != 4 {
		return RetryNotice{}, false
	}
	attempt, err := strconv.Atoi(m[1])
	if err != nil || attempt <= 0 {
		return RetryNotice{}, false
	}
	reason := normalizeAgyRetryReason(m[2])
	delayStr := strings.TrimRight(strings.TrimSpace(m[3]), ",.;:)")
	var delayMs int64
	if d, err := time.ParseDuration(delayStr); err == nil && d > 0 {
		delayMs = d.Milliseconds()
	}
	return RetryNotice{
		Attempt: attempt,
		Reason:  reason,
		DelayMs: delayMs,
	}, true
}

func normalizeAgyRetryReason(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	low := strings.ToLower(s)
	switch {
	case strings.Contains(low, "stream idle timeout"):
		return "stream idle timeout"
	case strings.Contains(low, "unexpected eof"):
		return "EOF"
	case low == "eof" || strings.Contains(low, ": eof") || strings.HasSuffix(low, " eof"):
		return "EOF"
	case strings.Contains(low, "unavailable") || strings.Contains(low, "status 503") || strings.Contains(low, "503"):
		if strings.Contains(low, "unavailable") {
			return "Unavailable"
		}
		return "HTTP 503"
	case strings.Contains(low, "resource_exhausted") || strings.Contains(low, "resource exhausted") || strings.Contains(low, "too many requests") || strings.Contains(low, "rate limit") || strings.Contains(low, "429"):
		if strings.Contains(low, "429") {
			return "HTTP 429"
		}
		return "rate limit"
	case strings.Contains(low, "502"):
		return "HTTP 502"
	case strings.Contains(low, "504"):
		return "HTTP 504"
	case strings.Contains(low, "500"):
		return "HTTP 500"
	case strings.Contains(low, "deadline exceeded") || strings.Contains(low, "i/o timeout") || strings.Contains(low, "timeout") || strings.Contains(low, "timed out"):
		return "timeout"
	case strings.Contains(low, "connection reset"):
		return "connection reset"
	case strings.Contains(low, "broken pipe"):
		return "broken pipe"
	case strings.Contains(low, "connection refused"):
		return "connection refused"
	}
	if m := agyHTTPStatusRE.FindStringSubmatch(s); len(m) == 2 {
		return "HTTP " + m[1]
	}
	compact := strings.Join(strings.Fields(s), " ")
	const maxRunes = 48
	if utf8.RuneCountInString(compact) > maxRunes {
		rs := []rune(compact)
		return strings.TrimSpace(string(rs[:maxRunes-1])) + "…"
	}
	return compact
}

func startAgyLogRetryTail(parentCtx context.Context, logFile string, onLine func(string)) func() {
	path := strings.TrimSpace(logFile)
	if path == "" || onLine == nil {
		return func() {}
	}
	ctx, cancel := context.WithCancel(parentCtx)
	var offset int64
	if st, err := os.Stat(path); err == nil && !st.IsDir() {
		offset = st.Size()
	}
	var (
		wg  sync.WaitGroup
		rem []byte
	)
	readChunk := func() {
		st, err := os.Stat(path)
		if err != nil || st.IsDir() {
			return
		}
		if st.Size() < offset {
			offset = 0
			rem = nil
		}
		if st.Size() == offset {
			return
		}
		f, err := os.Open(path)
		if err != nil {
			return
		}
		defer f.Close()
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			return
		}
		buf, err := io.ReadAll(io.LimitReader(f, 256*1024))
		if err != nil || len(buf) == 0 {
			return
		}
		offset += int64(len(buf))
		rem = append(rem, buf...)
		for {
			idx := bytes.IndexByte(rem, '\n')
			if idx < 0 {
				break
			}
			line := string(bytes.TrimRight(rem[:idx], "\r"))
			rem = rem[idx+1:]
			onLine(line)
		}
		if len(rem) > 8192 {
			rem = append(rem[:0], rem[len(rem)-8192:]...)
		}
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		ticker := time.NewTicker(agyRetryPollWait)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				readChunk()
			}
		}
	}()
	return func() {
		cancel()
		wg.Wait()
	}
}
