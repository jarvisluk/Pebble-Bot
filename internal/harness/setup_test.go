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
	tbFailNowIf(t, tbDrop1(StartInstall("unknown-agent")) == nil, "expected error for unsupported install target")
	tbFailNowIf(t, tbDrop1(StartLogin("opencode")) == nil, "expected error for login on opencode")
}
func TestStartLoginExtractsURLAndVerifiesAuth(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	t.Setenv("OPENAI_API_KEY", "")
	origLookPath, origOpen, origAuthCheck := lookPathFunc, openBrowserFunc, runAuthCheckFunc
	t.Cleanup(func() {
		key := taskKey("codex", "login")
		setupMu.Lock()
		ent := setupTasks[key]
		var cancel context.CancelFunc
		var done <-chan struct{}
		tbIf(ent != nil, func() { cancel, done = ent.cancel, ent.done })
		setupMu.Unlock()
		tbIf(cancel != nil, func() { cancel() })
		tbIf(done != nil, func() { <-done })
		setupMu.Lock()
		delete(setupTasks, key)
		setupMu.Unlock()
		lookPathFunc, openBrowserFunc, runAuthCheckFunc = origLookPath, origOpen, origAuthCheck
	})
	binDir := filepath.Join(fakeHome, "bin")
	tbMust(t, os.MkdirAll(binDir, 0o755))
	mockCodex := filepath.Join(binDir, "codex")
	script := `#!/bin/sh
echo "Open https://auth.openai.com/device?code=XYZ to continue"
sleep 5
`
	tbMust(t, os.WriteFile(mockCodex, []byte(script), 0o755))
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
	task := tbVal(StartLogin("codex"))(t, "StartLogin error: %v")
	tbFailIf(t, task.State != "running", "initial state = %q, want running", task.State)
	var openedURL string
	select {
	case openedURL = <-openedCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for openBrowserFunc")
	}
	st := GetLoginStatus(context.Background(), "codex")
	tbFailIf(t, st.LoginURL != "https://auth.openai.com/device?code=XYZ", "LoginURL = %q", st.LoginURL)
	tbFailIf(t, openedURL != st.LoginURL, "openedURL = %q, want %q", openedURL, st.LoginURL)
	codexDir := filepath.Join(fakeHome, ".codex")
	tbMust(t, os.MkdirAll(codexDir, 0o755))
	tbMust(t, os.WriteFile(filepath.Join(codexDir, "auth.json"), []byte(`{"token":"ok"}`), 0o600))
	st = GetLoginStatus(context.Background(), "codex")
	tbFailIf(t, st.State != "done" || st.AuthStatus != "ready", "expected done+ready after auth.json, got %+v", st)
}
func TestStartInstallLongLineNoDeadlock(t *testing.T) {
	origInstallCmd, origLookPath, key := installCommandFunc, lookPathFunc, taskKey("claude", "install")
	t.Cleanup(func() {
		setupMu.Lock()
		ent := setupTasks[key]
		setupMu.Unlock()
		tbIf(ent != nil && ent.done != nil, func() { <-ent.done })
		setupMu.Lock()
		delete(setupTasks, key)
		setupMu.Unlock()
		installCommandFunc, lookPathFunc = origInstallCmd, origLookPath
	})
	tmp := t.TempDir()
	installer := filepath.Join(tmp, "big-install.sh")
	script := `#!/bin/sh
awk 'BEGIN { for (i=0; i<165000; i++) printf "x"; printf "\n" }'
printf 'progress 10%%\rprogress 50%%\rprogress 100%%\n'
echo 'install completed ok'
`
	tbMust(t, os.WriteFile(installer, []byte(script), 0o755))
	installCommandFunc = func(kind string) ([]string, error) { return []string{installer}, nil }
	lookPathFunc = func(bin string) (string, error) {
		if bin == "claude" {
			return "/usr/local/bin/claude", nil
		}
		return "", os.ErrNotExist
	}
	tbMustf(t, tbDrop1(StartInstall("claude")), "StartInstall failed: %v")
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if st := GetInstallStatus("claude"); st.State != "running" {
			tbFailIf(t, st.State != "done", "StartInstall state = %q err=%q logs=%v, want done", st.State, st.Error, st.Logs)
			tbFailIf(t, !strings.Contains((strings.Join(st.Logs, "\n")), "install completed ok"), "expected final line captured after >160 KiB line, got logs: %v", st.Logs)
			for _, line := range st.Logs {
				tbFailIf(t, len(line) > maxSetupLineBytes, "expected truncated setup line <= %d bytes, got %d", maxSetupLineBytes, len(line))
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
	origLookPath, origOpen, origAuthCheck, key := lookPathFunc, openBrowserFunc, runAuthCheckFunc, taskKey("codex", "login")
	t.Cleanup(func() {
		setupMu.Lock()
		ent := setupTasks[key]
		var cancel context.CancelFunc
		var done <-chan struct{}
		tbIf(ent != nil, func() { cancel, done = ent.cancel, ent.done })
		setupMu.Unlock()
		tbIf(cancel != nil, func() { cancel() })
		tbIf(done != nil, func() { <-done })
		setupMu.Lock()
		delete(setupTasks, key)
		setupMu.Unlock()
		lookPathFunc, openBrowserFunc, runAuthCheckFunc = origLookPath, origOpen, origAuthCheck
	})
	mockCodex := filepath.Join(fakeHome, "codex-big")
	script := `#!/bin/sh
awk 'BEGIN { for (i=0; i<140000; i++) printf "y"; printf "\n" }'
echo "Visit https://auth.openai.com/device?code=LONGOK"
`
	tbMust(t, os.WriteFile(mockCodex, []byte(script), 0o755))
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
	tbMustf(t, tbDrop1(StartLogin("codex")), "StartLogin failed: %v")
	select {
	case u := <-openedCh:
		tbFailIf(t, u != "https://auth.openai.com/device?code=LONGOK", "opened URL = %q", u)
	case <-time.After(10 * time.Second):
		t.Fatal("StartLogin deadlocked on >128 KiB line before URL")
	}
}
func TestStartLoginHeadlessDoesNotOpenBrowser(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	t.Setenv("OPENAI_API_KEY", "")
	origLookPath, origOpen, origAuthCheck, key := lookPathFunc, openBrowserFunc, runAuthCheckFunc, taskKey("codex", "login")
	t.Cleanup(func() {
		setupMu.Lock()
		ent := setupTasks[key]
		var cancel context.CancelFunc
		var done <-chan struct{}
		tbIf(ent != nil, func() { cancel, done = ent.cancel, ent.done })
		setupMu.Unlock()
		tbIf(cancel != nil, func() { cancel() })
		tbIf(done != nil, func() { <-done })
		setupMu.Lock()
		delete(setupTasks, key)
		setupMu.Unlock()
		lookPathFunc, openBrowserFunc, runAuthCheckFunc = origLookPath, origOpen, origAuthCheck
	})
	mockCodex, script := filepath.Join(fakeHome, "codex-headless"), "#!/bin/sh\necho 'Open https://auth.openai.com/device?code=HEADLESS'\n"
	tbMust(t, os.WriteFile(mockCodex, []byte(script), 0o755))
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
	tbMustf(t, tbDrop1(StartLoginWithOptions("codex", LoginOptions{NoOpenBrowser: true})), "StartLoginWithOptions failed: %v")
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if st := GetLoginStatus(context.Background(), "codex"); st.LoginURL == "https://auth.openai.com/device?code=HEADLESS" && st.State != "running" {
			tbFailNowIf(t, browserOpened, "expected browser not to open when NoOpenBrowser is true")
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("expected LoginURL to be captured in headless mode")
}

func TestInstallAndLoginCommandsForTargets(t *testing.T) {
	origLookPath := lookPathFunc
	t.Cleanup(func() { lookPathFunc = origLookPath })
	lookPathFunc = func(bin string) (string, error) { return "/usr/local/bin/" + bin, nil }

	kimiInstall, err := installCommandForTarget("kimi")
	tbMustf(t, err, "installCommandForTarget(kimi): %v")
	tbFailIf(t, len(kimiInstall) != 3 || kimiInstall[2] != "curl -fsSL https://code.kimi.com/kimi-code/install.sh | bash", "unexpected kimi install cmd: %v", kimiInstall)

	mmInstall, err := installCommandForTarget("minimax")
	tbMustf(t, err, "installCommandForTarget(minimax): %v")
	tbFailIf(t, len(mmInstall) != 3 || mmInstall[2] != "curl -fsSL https://filecdn.minimax.chat/public/install.sh | bash", "unexpected minimax install cmd: %v", mmInstall)

	qwenLogin, err := loginCommandForTarget("qwen")
	tbMustf(t, err, "loginCommandForTarget(qwen): %v")
	tbFailIf(t, len(qwenLogin) != 2 || qwenLogin[0] != "/usr/local/bin/qwen" || qwenLogin[1] != "auth", "unexpected qwen login cmd: %v", qwenLogin)

	mmLogin, err := loginCommandForTarget("minimax")
	tbMustf(t, err, "loginCommandForTarget(minimax): %v")
	tbFailIf(t, len(mmLogin) != 2 || mmLogin[0] != "/usr/local/bin/mcode" || mmLogin[1] != "login", "unexpected minimax login cmd: %v", mmLogin)

	traeLogin, err := loginCommandForTarget("trae")
	tbMustf(t, err, "loginCommandForTarget(trae): %v")
	tbFailIf(t, len(traeLogin) != 2 || traeLogin[0] != "/usr/local/bin/traecli" || traeLogin[1] != "login", "unexpected trae login cmd: %v", traeLogin)
}
