//go:build linux

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func linuxAutostartDesktopPath() (string, error) {
	base := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME"))
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "autostart", "pebble.desktop"), nil
}

func isAutostartEnabled() bool {
	p, err := linuxAutostartDesktopPath()
	if err != nil {
		return false
	}
	_, err = os.Stat(p)
	return err == nil
}

func setAutostartEnabled(enabled bool, hidden bool) error {
	p, err := linuxAutostartDesktopPath()
	if err != nil {
		return err
	}
	if !enabled {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	content := fmt.Sprintf("[Desktop Entry]\nType=Application\nName=Pebble\nExec=%s\nTerminal=false\nX-GNOME-Autostart-enabled=true\n", formatAutostartExecLine(exe, hidden))
	return os.WriteFile(p, []byte(content), 0o644)
}
