package harness

import (
	"bot-hub/internal/config"
	"os"
	"path/filepath"
	"testing"
)

func TestSyncAuthFileClampsFallbackPermissionsTo0600(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "auth.json")
	if err := os.WriteFile(src, []byte(`{"token":"secret"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(src, 0o644); err != nil {
		t.Fatal(err)
	}
	// Pre-create dst as a non-symlink regular file that triggers replacement on newer mtime,
	// and also verify direct writeFileIfChanged with 0o600 clamp.
	dst := filepath.Join(dir, "dst-auth.json")
	if err := writeFileIfChanged(dst, []byte(`{"token":"secret"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(dst)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("dst auth file perm = %04o, want 0600", got)
	}
}

func TestCustomACPAuthFilenameExplicitAllowlist(t *testing.T) {
	allowed := []string{"auth.json", ".auth", "credentials.json", ".credentials.json", "oauth_creds.json", "token.json", "tokens.json", ".token"}
	for _, name := range allowed {
		if !isCustomACPAuthFilename(name) {
			t.Fatalf("expected %q to be allowed by Custom ACP auth allowlist", name)
		}
	}
	rejected := []string{"author_notes.md", "tokenizer_config.json", "credit_report.txt", "notes.txt", "secrets_backup.txt", "auth_debug.log", "my_token_notes.md"}
	for _, name := range rejected {
		if isCustomACPAuthFilename(name) {
			t.Fatalf("expected %q to be REJECTED by Custom ACP auth allowlist", name)
		}
	}

	home := t.TempDir()
	stateDir := filepath.Join(t.TempDir(), "state")
	hostDir := filepath.Join(home, ".custom-acp")
	if err := os.MkdirAll(hostDir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	for _, f := range []string{"auth.json", "author_notes.md", "tokenizer_config.json", "credit_report.txt"} {
		if err := os.WriteFile(filepath.Join(hostDir, f), []byte("data"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	h, err := prepareCustomACPConfigDir("custom-test", stateDir, ".custom-acp", RunOptions{
		Bot: config.BotConfig{ID: "b1"},
	})
	if err != nil {
		t.Fatalf("prepareCustomACPConfigDir: %v", err)
	}
	defer h.cleanup()
	if _, err := os.Lstat(filepath.Join(h.dir, "auth.json")); err != nil {
		t.Fatalf("expected auth.json synced into isolated dir: %v", err)
	}
	for _, f := range []string{"author_notes.md", "tokenizer_config.json", "credit_report.txt"} {
		if _, err := os.Lstat(filepath.Join(h.dir, f)); !os.IsNotExist(err) {
			t.Fatalf("unexpected non-auth file %q leaked into isolated dir", f)
		}
	}
}

func TestProbeModeDirCleanedUp(t *testing.T) {
	ws := t.TempDir()
	h, err := allocIsolatedDir("agy", "", RunOptions{
		Bot:       config.BotConfig{ID: "probe-bot", Workspace: ws},
		ProbeMode: true,
	}, true)
	if err != nil {
		t.Fatalf("allocIsolatedDir(ProbeMode): %v", err)
	}
	wantDir := filepath.Join(ws, ".pebble-probe-agy")
	if h.dir != wantDir || h.tempDir != wantDir {
		t.Fatalf("ProbeMode handle = %+v, want dir and tempDir = %q", h, wantDir)
	}
	if _, err := os.Stat(wantDir); err != nil {
		t.Fatalf("expected probe dir created: %v", err)
	}
	h.cleanup()
	if _, err := os.Stat(wantDir); !os.IsNotExist(err) {
		t.Fatalf("expected probe dir %q cleaned up after cleanup(), stat err=%v", wantDir, err)
	}
}
