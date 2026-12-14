package harness

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestInstallWhitelistValidation(t *testing.T) {
	t.Parallel()
	if _, err := StartInstall("unknown-agent"); err == nil {
		t.Fatal("expected error for unsupported install target")
	}
	if _, err := StartLogin("opencode"); err == nil {
		t.Fatal("expected error for login on opencode")
	}
}

func TestStartLoginExtractsURLAndVerifiesAuth(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	t.Setenv("OPENAI_API_KEY", "")

	origLookPath := lookPathFunc
	origOpen := openBrowserFunc
	origAuthCheck := runAuthCheckFunc
	t.Cleanup(func() {
		key := taskKey("codex", "login")
		setupMu.Lock()
		ent := setupTasks[key]
		var (
			cancel context.CancelFunc
			done   <-chan struct{}
		)
		if ent != nil {
			cancel = ent.cancel
			done = ent.done
		}
		setupMu.Unlock()
		if cancel != nil {
			cancel()
		}
		if done != nil {
			<-done
		}

		setupMu.Lock()
		delete(setupTasks, key)
		setupMu.Unlock()
		lookPathFunc = origLookPath
		openBrowserFunc = origOpen
		runAuthCheckFunc = origAuthCheck
	})

	binDir := filepath.Join(fakeHome, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mockCodex := filepath.Join(binDir, "codex")
	script := `#!/bin/sh
echo "Open https://auth.openai.com/device?code=XYZ to continue"
sleep 5
`
	if err := os.WriteFile(mockCodex, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	lookPathFunc = func(bin string) (string, error) {
		if bin == "codex" {
			return mockCodex, nil
		}
		return "", os.ErrNotExist
	}
	runAuthCheckFunc = func(context.Context, string, ...string) (int, string, error) {
		return 1, "not logged in", os.ErrNotExist
	}

	openedCh := make(chan string, 1)
	openBrowserFunc = func(u string) error {
		select {
		case openedCh <- u:
		default:
		}
		return nil
	}

	task, err := StartLogin("codex")
	if err != nil {
		t.Fatalf("StartLogin error: %v", err)
	}
	if task.State != "running" {
		t.Fatalf("initial state = %q, want running", task.State)
	}

	var openedURL string
	select {
	case openedURL = <-openedCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for openBrowserFunc")
	}

	st := GetLoginStatus(context.Background(), "codex")
	if st.LoginURL != "https://auth.openai.com/device?code=XYZ" {
		t.Fatalf("LoginURL = %q", st.LoginURL)
	}
	if openedURL != st.LoginURL {
		t.Fatalf("openedURL = %q, want %q", openedURL, st.LoginURL)
	}

	codexDir := filepath.Join(fakeHome, ".codex")
	if err := os.MkdirAll(codexDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(codexDir, "auth.json"), []byte(`{"token":"ok"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	st = GetLoginStatus(context.Background(), "codex")
	if st.State != "done" || st.AuthStatus != "ready" {
		t.Fatalf("expected done+ready after auth.json, got %+v", st)
	}
}

func TestStartInstallLongLineNoDeadlock(t *testing.T) {
	origInstallCmd := installCommandFunc
	origLookPath := lookPathFunc
	key := taskKey("claude", "install")
	t.Cleanup(func() {
		setupMu.Lock()
		ent := setupTasks[key]
		setupMu.Unlock()
		if ent != nil && ent.done != nil {
			<-ent.done
		}
		setupMu.Lock()
		delete(setupTasks, key)
		setupMu.Unlock()
		installCommandFunc = origInstallCmd
		lookPathFunc = origLookPath
	})

	tmp := t.TempDir()
	installer := filepath.Join(tmp, "big-install.sh")
	script := `#!/bin/sh
awk 'BEGIN { for (i=0; i<165000; i++) printf "x"; printf "\n" }'
printf 'progress 10%%\rprogress 50%%\rprogress 100%%\n'
echo 'install completed ok'
`
	if err := os.WriteFile(installer, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	installCommandFunc = func(kind string) ([]string, error) {
		return []string{installer}, nil
	}
	lookPathFunc = func(bin string) (string, error) {
		if bin == "claude" {
			return "/usr/local/bin/claude", nil
		}
		return "", os.ErrNotExist
	}

	if _, err := StartInstall("claude"); err != nil {
		t.Fatalf("StartInstall failed: %v", err)
	}

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		st := GetInstallStatus("claude")
		if st.State != "running" {
			if st.State != "done" {
				t.Fatalf("StartInstall state = %q err=%q logs=%v, want done", st.State, st.Error, st.Logs)
			}
			joined := strings.Join(st.Logs, "\n")
			if !strings.Contains(joined, "install completed ok") {
				t.Fatalf("expected final line captured after >160 KiB line, got logs: %v", st.Logs)
			}
			for _, line := range st.Logs {
				if len(line) > maxSetupLineBytes {
					t.Fatalf("expected truncated setup line <= %d bytes, got %d", maxSetupLineBytes, len(line))
				}
			}
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("StartInstall deadlocked on >128 KiB output line")
}

func TestStartLoginLongLineExtractsTrailingURL(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	t.Setenv("OPENAI_API_KEY", "")

	origLookPath := lookPathFunc
	origOpen := openBrowserFunc
	origAuthCheck := runAuthCheckFunc
	key := taskKey("codex", "login")
	t.Cleanup(func() {
		setupMu.Lock()
		ent := setupTasks[key]
		var (
			cancel context.CancelFunc
			done   <-chan struct{}
		)
		if ent != nil {
			cancel = ent.cancel
			done = ent.done
		}
		setupMu.Unlock()
		if cancel != nil {
			cancel()
		}
		if done != nil {
			<-done
		}
		setupMu.Lock()
		delete(setupTasks, key)
		setupMu.Unlock()
		lookPathFunc = origLookPath
		openBrowserFunc = origOpen
		runAuthCheckFunc = origAuthCheck
	})

	mockCodex := filepath.Join(fakeHome, "codex-big")
	script := `#!/bin/sh
awk 'BEGIN { for (i=0; i<140000; i++) printf "y"; printf "\n" }'
echo "Visit https://auth.openai.com/device?code=LONGOK"
`
	if err := os.WriteFile(mockCodex, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	lookPathFunc = func(bin string) (string, error) {
		if bin == "codex" {
			return mockCodex, nil
		}
		return "", os.ErrNotExist
	}
	runAuthCheckFunc = func(context.Context, string, ...string) (int, string, error) {
		return 1, "not logged in", os.ErrNotExist
	}
	openedCh := make(chan string, 1)
	openBrowserFunc = func(u string) error {
		select {
		case openedCh <- u:
		default:
		}
		return nil
	}

	if _, err := StartLogin("codex"); err != nil {
		t.Fatalf("StartLogin failed: %v", err)
	}
	select {
	case u := <-openedCh:
		if u != "https://auth.openai.com/device?code=LONGOK" {
			t.Fatalf("opened URL = %q", u)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("StartLogin deadlocked on >128 KiB line before URL")
	}
}

func TestStartLoginHeadlessDoesNotOpenBrowser(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	t.Setenv("OPENAI_API_KEY", "")

	origLookPath := lookPathFunc
	origOpen := openBrowserFunc
	origAuthCheck := runAuthCheckFunc
	key := taskKey("codex", "login")
	t.Cleanup(func() {
		setupMu.Lock()
		ent := setupTasks[key]
		var (
			cancel context.CancelFunc
			done   <-chan struct{}
		)
		if ent != nil {
			cancel = ent.cancel
			done = ent.done
		}
		setupMu.Unlock()
		if cancel != nil {
			cancel()
		}
		if done != nil {
			<-done
		}
		setupMu.Lock()
		delete(setupTasks, key)
		setupMu.Unlock()
		lookPathFunc = origLookPath
		openBrowserFunc = origOpen
		runAuthCheckFunc = origAuthCheck
	})

	mockCodex := filepath.Join(fakeHome, "codex-headless")
	script := "#!/bin/sh\necho 'Open https://auth.openai.com/device?code=HEADLESS'\n"
	if err := os.WriteFile(mockCodex, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	lookPathFunc = func(bin string) (string, error) {
		if bin == "codex" {
			return mockCodex, nil
		}
		return "", os.ErrNotExist
	}
	runAuthCheckFunc = func(context.Context, string, ...string) (int, string, error) {
		return 1, "not logged in", os.ErrNotExist
	}
	browserOpened := false
	openBrowserFunc = func(u string) error {
		browserOpened = true
		return nil
	}

	if _, err := StartLoginWithOptions("codex", LoginOptions{NoOpenBrowser: true}); err != nil {
		t.Fatalf("StartLoginWithOptions failed: %v", err)
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		st := GetLoginStatus(context.Background(), "codex")
		if st.LoginURL == "https://auth.openai.com/device?code=HEADLESS" && st.State != "running" {
			if browserOpened {
				t.Fatal("expected browser not to open when NoOpenBrowser is true")
			}
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("expected LoginURL to be captured in headless mode")
}
