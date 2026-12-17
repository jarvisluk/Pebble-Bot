package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

const autostartPrefsFile = "autostart.json"

type autostartPrefs struct {
	StartWithoutWindow bool `json:"startWithoutWindow"`
}

func defaultAutostartPrefs() autostartPrefs {
	return autostartPrefs{StartWithoutWindow: true}
}

func loadAutostartPrefs(dataDir string) autostartPrefs {
	prefs := defaultAutostartPrefs()
	if strings.TrimSpace(dataDir) == "" {
		return prefs
	}
	b, err := os.ReadFile(filepath.Join(dataDir, autostartPrefsFile))
	if err != nil {
		return prefs
	}
	_ = json.Unmarshal(b, &prefs)
	return prefs
}

func saveAutostartPrefs(dataDir string, prefs autostartPrefs) error {
	if strings.TrimSpace(dataDir) == "" {
		return nil
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(prefs, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dataDir, autostartPrefsFile), b, 0o600)
}

func parseDesktopLaunchArgs(args []string) (startHidden bool, cliArgs []string) {
	for _, a := range args {
		switch {
		case strings.HasPrefix(a, "-psn"):
			continue
		case a == "--background" || a == "--hidden":
			startHidden = true
		default:
			cliArgs = append(cliArgs, a)
		}
	}
	return startHidden, cliArgs
}

func formatAutostartExecLine(exePath string, hidden bool) string {
	quoted := `"` + strings.ReplaceAll(exePath, `"`, `\"`) + `"`
	if hidden {
		return quoted + " --background"
	}
	return quoted
}
