package harness

import (
	"bot-hub/internal/secretstore"
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"
	"time"
)

type stubRedactionHarness struct {
	chunks   []string
	thoughts []string
	final    string
	err      error
}

func (s *stubRedactionHarness) Kind() string                            { return "stub" }
func (s *stubRedactionHarness) Label() string                           { return "Stub" }
func (s *stubRedactionHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (s *stubRedactionHarness) Close()                                  {}
func (s *stubRedactionHarness) RunTurn(_ context.Context, opts RunOptions) (*TurnResult, error) {
	for _, c := range s.chunks {
		if opts.OnText != nil {
			opts.OnText(c)
		}
	}
	if opts.OnTextBreak != nil {
		opts.OnTextBreak()
	}
	for _, th := range s.thoughts {
		if opts.OnThought != nil {
			opts.OnThought(th)
		}
	}
	return &TurnResult{Text: s.final}, s.err
}

func TestStartLineProcWithSecretsRedactsStdoutAndStderr(t *testing.T) {
	secret := "opaque_vault_val_9f8e7d6c5b4a"
	cmd := exec.Command("/bin/sh", "-c", "printf 'out=%s\\n' \"$MY_SEC\"; printf 'err=%s\\n' \"$MY_SEC\" >&2")
	cmd.Env = append(cmd.Environ(), "MY_SEC="+secret)

	lp, err := startLineProcWithSecrets(cmd, []string{secret, "1", "ok"})
	if err != nil {
		t.Fatalf("startLineProcWithSecrets: %v", err)
	}
	var outLines []string
	for line := range lp.lines {
		outLines = append(outLines, strings.TrimSpace(string(line)))
	}
	lp.waitDone(5 * time.Second)

	gotStdout := strings.Join(outLines, "\n")
	gotStderr := strings.TrimSpace(lp.stderr.String())
	if strings.Contains(gotStdout, secret) {
		t.Fatalf("raw secret leaked to stdout: %q", gotStdout)
	}
	if !strings.Contains(gotStdout, "out="+secretstore.RedactedPlaceholder) {
		t.Fatalf("expected redacted stdout placeholder, got %q", gotStdout)
	}
	if strings.Contains(gotStderr, secret) {
		t.Fatalf("raw secret leaked to stderr: %q", gotStderr)
	}
	if !strings.Contains(gotStderr, "err="+secretstore.RedactedPlaceholder) {
		t.Fatalf("expected redacted stderr placeholder, got %q", gotStderr)
	}
}

func TestRunTurnWithRedactionMasksCrossChunkSecretsAndErrors(t *testing.T) {
	secret := "arbitrary_nonpattern_secret_7741"
	stub := &stubRedactionHarness{
		chunks:   []string{"prefix arbitrary_nonpattern_", "secret_7741 suffix ok"},
		thoughts: []string{"thinking about arbitrary_nonpattern_secret_7741"},
		final:    "final arbitrary_nonpattern_secret_7741 end",
		err:      errors.New("boom arbitrary_nonpattern_secret_7741"),
	}

	var streamedText strings.Builder
	var streamedThought strings.Builder
	res, err := RunTurnWithRedaction(context.Background(), stub, RunOptions{
		RedactSecrets: []string{secret, "ok", "1"},
		OnText:        func(chunk string) { streamedText.WriteString(chunk) },
		OnThought:     func(chunk string) { streamedThought.WriteString(chunk) },
	})

	if strings.Contains(streamedText.String(), secret) {
		t.Fatalf("secret leaked in OnText: %q", streamedText.String())
	}
	if !strings.Contains(streamedText.String(), "prefix "+secretstore.RedactedPlaceholder+" suffix ok") {
		t.Fatalf("unexpected redacted OnText (note short 'ok' must stay intact): %q", streamedText.String())
	}
	if strings.Contains(streamedThought.String(), secret) || !strings.Contains(streamedThought.String(), secretstore.RedactedPlaceholder) {
		t.Fatalf("unexpected redacted OnThought: %q", streamedThought.String())
	}
	if res == nil || strings.Contains(res.Text, secret) || !strings.Contains(res.Text, secretstore.RedactedPlaceholder) {
		t.Fatalf("unexpected redacted TurnResult.Text: %#v", res)
	}
	if err == nil || strings.Contains(err.Error(), secret) || !strings.Contains(err.Error(), secretstore.RedactedPlaceholder) {
		t.Fatalf("unexpected redacted error: %v", err)
	}
}
