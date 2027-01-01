package harness

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestParseAgyRetryLine(t *testing.T) {
	cases := []struct {
		name      string
		line      string
		wantOK    bool
		wantAtt   int
		wantReas  string
		wantDelay int64
	}{
		{
			name:      "eof",
			line:      "W0101 12:00:01.123456 12345 runner.go:88] Run: attempt 2 failed (unexpected EOF), retrying in 1.5s",
			wantOK:    true,
			wantAtt:   2,
			wantReas:  "EOF",
			wantDelay: 1500,
		},
		{
			name:      "stream idle timeout",
			line:      "Run: attempt 1 failed (stream idle timeout after 30s), retrying in 2s",
			wantOK:    true,
			wantAtt:   1,
			wantReas:  "stream idle timeout",
			wantDelay: 2000,
		},
		{
			name:      "unavailable",
			line:      "Run: attempt 3 failed (rpc error: code = Unavailable desc = server busy), retrying in 4s,",
			wantOK:    true,
			wantAtt:   3,
			wantReas:  "Unavailable",
			wantDelay: 4000,
		},
		{
			name:      "http 503",
			line:      "Run: attempt 2 failed (status 503 backend error), retrying in 500ms",
			wantOK:    true,
			wantAtt:   2,
			wantReas:  "HTTP 503",
			wantDelay: 500,
		},
		{
			name:      "timeout",
			line:      "Run: attempt 4 failed (context deadline exceeded), retrying in 3s",
			wantOK:    true,
			wantAtt:   4,
			wantReas:  "timeout",
			wantDelay: 3000,
		},
		{
			name:   "non-matching",
			line:   "I0101 12:00:01.123456 12345 runner.go:42] Run started successfully",
			wantOK: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := parseAgyRetryLine(tc.line)
			if ok != tc.wantOK {
				t.Fatalf("parseAgyRetryLine(%q) ok=%v, want %v (got=%+v)", tc.line, ok, tc.wantOK, got)
			}
			if !ok {
				return
			}
			if got.Attempt != tc.wantAtt || got.Reason != tc.wantReas || got.DelayMs != tc.wantDelay {
				t.Fatalf("got %+v, want attempt=%d reason=%q delayMs=%d", got, tc.wantAtt, tc.wantReas, tc.wantDelay)
			}
		})
	}
}

func TestStartAgyLogRetryTailIncremental(t *testing.T) {
	dir := t.TempDir()
	logFile := filepath.Join(dir, "acp-retry.log")
	if err := os.WriteFile(logFile, []byte("Run: attempt 1 failed (EOF), retrying in 1s\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	oldPoll := agyRetryPollWait
	agyRetryPollWait = 15 * time.Millisecond
	defer func() { agyRetryPollWait = oldPoll }()

	var (
		mu      sync.Mutex
		lines   []string
		gotLine = make(chan struct{}, 4)
	)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stop := startAgyLogRetryTail(ctx, logFile, func(line string) {
		mu.Lock()
		lines = append(lines, line)
		mu.Unlock()
		select {
		case gotLine <- struct{}{}:
		default:
		}
	})
	defer stop()

	f, err := os.OpenFile(logFile, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("Run: attempt 2 failed (HTTP 503), retrying in 2s\n"); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	_ = f.Close()

	select {
	case <-gotLine:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for tailed retry line")
	}

	stop()
	mu.Lock()
	defer mu.Unlock()
	if len(lines) != 1 {
		t.Fatalf("expected 1 new line (ignoring pre-existing line), got %d: %v", len(lines), lines)
	}
	n, ok := parseAgyRetryLine(lines[0])
	if !ok || n.Attempt != 2 || n.Reason != "HTTP 503" {
		t.Fatalf("unexpected parsed retry from tail: ok=%v notice=%+v", ok, n)
	}
}

func TestTailWriterOnLineSplitChunks(t *testing.T) {
	var got []string
	tw := &tailWriter{}
	tw.setOnLine(func(line string) {
		got = append(got, line)
	})
	_, _ = tw.Write([]byte("Run: attempt 2 failed (EOF), "))
	if len(got) != 0 {
		t.Fatalf("expected no line before newline, got %v", got)
	}
	_, _ = tw.Write([]byte("retrying in 1s\r\nsecond\n"))
	if len(got) != 2 || got[0] != "Run: attempt 2 failed (EOF), retrying in 1s" || got[1] != "second" {
		t.Fatalf("unexpected lines: %v", got)
	}
	tw.setOnLine(nil)
	_, _ = tw.Write([]byte("ignored\n"))
	if len(got) != 2 {
		t.Fatalf("expected callback to be cleared, got %v", got)
	}
}
