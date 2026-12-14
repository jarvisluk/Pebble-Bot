package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestSecretExecInjectsEnvAndRedactsOutput(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	secFile := filepath.Join(dir, "s_tok")
	if err := os.WriteFile(secFile, []byte("top-secret-token-7788\n"), 0o600); err != nil {
		t.Fatalf("write secret file: %v", err)
	}

	var stdout, stderr bytes.Buffer
	args := []string{"secret", "exec", "--env", "MY_TOKEN=" + secFile, "--", "/bin/sh", "-c", `echo "out=$MY_TOKEN"; echo "err=$MY_TOKEN" >&2`}
	if runtime.GOOS == "windows" {
		args = []string{"secret", "exec", "--env", "MY_TOKEN=" + secFile, "--", "cmd.exe", "/C", `echo out=%MY_TOKEN%& echo err=%MY_TOKEN% 1>&2`}
	}
	code := runMain(
		args,
		dir,
		strings.NewReader(""),
		&stdout,
		&stderr,
	)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d; stderr=%q", code, stderr.String())
	}
	if strings.Contains(stdout.String(), "top-secret-token-7788") {
		t.Fatalf("secret leaked in stdout: %q", stdout.String())
	}
	if strings.Contains(stderr.String(), "top-secret-token-7788") {
		t.Fatalf("secret leaked in stderr: %q", stderr.String())
	}
	if !strings.Contains(stdout.String(), "out=[REDACTED]") || !strings.Contains(stderr.String(), "err=[REDACTED]") {
		t.Fatalf("expected [REDACTED] in stdout/stderr, got out=%q err=%q", stdout.String(), stderr.String())
	}
	_ = context.Background()
}
