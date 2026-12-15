package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSecretExecInjectsEnvAndRedactsOutput(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	secFile := filepath.Join(dir, "s_tok")
	tbMustf(t, os.WriteFile(secFile, []byte("top-secret-token-7788\n"), 0o600), "write secret file: %v")
	var stdout, stderr bytes.Buffer
	if code := runMain([]string{"secret", "exec", "--env", "MY_TOKEN=" + secFile, "--", "/bin/sh", "-c", `echo "out=$MY_TOKEN"; echo "err=$MY_TOKEN" >&2`}, dir, strings.NewReader(""), &stdout, &stderr); code != 0 {
		t.Fatalf("expected exit 0, got %d; stderr=%q", code, stderr.String())
	}
	tbLazyF(t, strings.Contains(stdout.String(), "top-secret-token-7788"), "secret leaked in stdout: %q", func() []any { return []any{stdout.String()} })
	tbLazyF(t, strings.Contains(stderr.String(), "top-secret-token-7788"), "secret leaked in stderr: %q", func() []any { return []any{stderr.String()} })
	tbLazyF(t, !strings.Contains(stdout.String(), "out=[REDACTED]") || !strings.Contains(stderr.String(), "err=[REDACTED]"), "expected [REDACTED] in stdout/stderr, got out=%q err=%q", func() []any { return []any{stdout.String(), stderr.String()} })
	_ = context.Background()
}
