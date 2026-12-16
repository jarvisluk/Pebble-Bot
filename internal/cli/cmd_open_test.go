package cli

import (
	"bot-hub/internal/browser"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveOpenTargetURLPriority(t *testing.T) {
	t.Setenv("PEBBLE_URL", "")
	t.Setenv("BOT_HUB_URL", "")
	tmp := t.TempDir()
	cfgDir := filepath.Join(tmp, "config")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(cfgDir, "bots.json")
	cfgBody := `{"http":{"host":"127.0.0.1","port":4567},"bots":[{"id":"assistant","name":"Pebble"}]}`
	if err := os.WriteFile(cfgPath, []byte(cfgBody), 0o600); err != nil {
		t.Fatal(err)
	}

	wantCfgURL := fmt.Sprintf("http://%s:%d", "127.0.0.1", 4567)
	got, err := resolveOpenTargetURL("", "", tmp)
	if err != nil || got != wantCfgURL {
		t.Fatalf("expected config URL %s, got (%q, %v)", wantCfgURL, got, err)
	}

	wantEnvURL := fmt.Sprintf("http://%s:%d", "127.0.0.1", 4890)
	t.Setenv("PEBBLE_URL", wantEnvURL)
	got, err = resolveOpenTargetURL("", "", tmp)
	if err != nil || got != wantEnvURL {
		t.Fatalf("expected env URL %s, got (%q, %v)", wantEnvURL, got, err)
	}

	got, err = resolveOpenTargetURL("", cfgPath, tmp)
	if err != nil || got != wantCfgURL {
		t.Fatalf("expected explicit --config URL %s, got (%q, %v)", wantCfgURL, got, err)
	}

	wantExplicitURL := fmt.Sprintf("https://%s:%d", "127.0.0.1", 9000)
	got, err = resolveOpenTargetURL(wantExplicitURL, cfgPath, tmp)
	if err != nil || got != wantExplicitURL {
		t.Fatalf("expected explicit --url to win, got (%q, %v)", got, err)
	}

	t.Setenv("PEBBLE_URL", "")
	emptyDir := t.TempDir()
	got, err = resolveOpenTargetURL("", "", emptyDir)
	if err != nil || got != defaultOpenURL {
		t.Fatalf("expected default URL %s, got (%q, %v)", defaultOpenURL, got, err)
	}
}

func TestRunOpenMainDispatchesAndFormatsOutput(t *testing.T) {
	t.Setenv("PEBBLE_URL", "")
	t.Setenv("BOT_HUB_URL", "")
	orig := openAppWindowFn
	defer func() { openAppWindowFn = orig }()

	var captured browser.AppWindowOptions
	openAppWindowFn = func(opts browser.AppWindowOptions) (browser.AppWindowResult, error) {
		captured = opts
		return browser.AppWindowResult{
			URL:     opts.URL,
			Mode:    browser.AppWindowModeApp,
			Command: "/usr/bin/chromium",
			Args:    []string{"--app=" + opts.URL},
		}, nil
	}

	targetURL := fmt.Sprintf("http://%s:%d", "127.0.0.1", 3999)
	var stdout, stderr bytes.Buffer
	code := runMain([]string{"open", "--url", targetURL, "--browser", "/usr/bin/chromium", "--json"}, t.TempDir(), nil, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (stderr=%q)", code, stderr.String())
	}
	if captured.URL != targetURL || captured.BrowserPath != "/usr/bin/chromium" || captured.ForceFallback {
		t.Fatalf("unexpected captured options: %+v", captured)
	}
	var payload struct {
		OK      bool     `json:"ok"`
		URL     string   `json:"url"`
		Mode    string   `json:"mode"`
		Command string   `json:"command"`
		Args    []string `json:"args"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &payload); err != nil {
		t.Fatalf("invalid json output %q: %v", stdout.String(), err)
	}
	if !payload.OK || payload.Mode != "app" || payload.Command != "/usr/bin/chromium" || payload.URL != targetURL {
		t.Fatalf("unexpected json payload: %+v", payload)
	}

	stdout.Reset()
	stderr.Reset()
	openAppWindowFn = func(opts browser.AppWindowOptions) (browser.AppWindowResult, error) {
		return browser.AppWindowResult{}, errors.New("no browser installed")
	}
	code = runMain([]string{"open", "--no-app", defaultOpenURL}, t.TempDir(), nil, &stdout, &stderr)
	if code != 1 || !strings.Contains(stderr.String(), "no browser installed") {
		t.Fatalf("expected exit 1 with error message, got code=%d stderr=%q", code, stderr.String())
	}
}
