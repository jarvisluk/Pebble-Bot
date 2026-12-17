//go:build !windows && !linux

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const macLaunchAgentLabel = "local.pebble.desktop"

func macLaunchAgentPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Library", "LaunchAgents", macLaunchAgentLabel+".plist"), nil
}

func isAutostartEnabled() bool {
	p, err := macLaunchAgentPath()
	if err != nil {
		return false
	}
	_, err = os.Stat(p)
	return err == nil
}

func setAutostartEnabled(enabled bool, hidden bool) error {
	p, err := macLaunchAgentPath()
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
	var argsXML strings.Builder
	argsXML.WriteString(fmt.Sprintf("    <string>%s</string>\n", exe))
	if hidden {
		argsXML.WriteString("    <string>--background</string>\n")
	}
	plist := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>%s</string>
  <key>ProgramArguments</key>
  <array>
%s  </array>
  <key>RunAtLoad</key>
  <true/>
</dict>
</plist>
`, macLaunchAgentLabel, argsXML.String())
	return os.WriteFile(p, []byte(plist), 0o644)
}
