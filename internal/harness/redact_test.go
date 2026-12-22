package harness

import (
	"bot-hub/internal/secretstore"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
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

func TestRedactStringCoversSixCanaryVariantsWithoutFalsePositives(t *testing.T) {
	canary := "sk_test_canary+9f8e7d6c/5b4a=3210<tag>"
	secrets := []string{canary, "ok", "12345"}

	cb := []byte(canary)
	rawJSON, err := json.Marshal(map[string]string{"v": canary})
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	qe := url.QueryEscape(canary)
	pe := url.PathEscape(canary)
	hx := hex.EncodeToString(cb)

	cases := []struct {
		name  string
		input string
		token string
	}{
		{"raw_plaintext", "leak=" + canary, canary},
		{"trailing_crlf", "leak=" + canary + "\r\n", canary},
		{"base64_std", "leak=" + base64.StdEncoding.EncodeToString(cb), base64.StdEncoding.EncodeToString(cb)},
		{"base64_raw_std", "leak=" + base64.RawStdEncoding.EncodeToString(cb), base64.RawStdEncoding.EncodeToString(cb)},
		{"base64_url", "leak=" + base64.URLEncoding.EncodeToString(cb), base64.URLEncoding.EncodeToString(cb)},
		{"base64_raw_url", "leak=" + base64.RawURLEncoding.EncodeToString(cb), base64.RawURLEncoding.EncodeToString(cb)},
		{"url_query_upper", "leak=" + qe, qe},
		{"url_query_lower", "leak=" + lowerPercentEscapes(qe), lowerPercentEscapes(qe)},
		{"url_path_upper", "leak=" + pe, pe},
		{"url_path_lower", "leak=" + lowerPercentEscapes(pe), lowerPercentEscapes(pe)},
		{"hex_lower", "leak=" + hx, hx},
		{"hex_upper", "leak=" + strings.ToUpper(hx), strings.ToUpper(hx)},
		{"json_escaped", string(rawJSON), jsonEscapeInner(canary)},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := RedactString(tc.input, secrets)
			if strings.Contains(got, tc.token) {
				t.Fatalf("variant %s leaked token: %q", tc.name, got)
			}
			if !strings.Contains(got, secretstore.RedactedPlaceholder) {
				t.Fatalf("variant %s missing placeholder: %q", tc.name, got)
			}
			if gotB := string(RedactBytes([]byte(tc.input), secrets)); strings.Contains(gotB, tc.token) || !strings.Contains(gotB, secretstore.RedactedPlaceholder) {
				t.Fatalf("RedactBytes variant %s failed: %q", tc.name, gotB)
			}
		})
	}

	// Normal logs, URLs, JSON, and short encoded tokens must stay intact.
	benign := []string{
		"status=ok code=200 path=/api/v1/health?ok=1",
		`{"message":"hello world","url":"https://example.com/a%2Fb?c=d"}`,
		"b64=" + base64.StdEncoding.EncodeToString([]byte("hello normal payload")),
		"short_b64=" + base64.StdEncoding.EncodeToString([]byte("12345")),
		"short_hex=" + hex.EncodeToString([]byte("12345")),
	}
	for _, s := range benign {
		if got := RedactString(s, secrets); got != s {
			t.Fatalf("benign input was altered:\nwant: %q\ngot:  %q", s, got)
		}
	}
}
