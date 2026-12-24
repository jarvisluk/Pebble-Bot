package main

import (
	"unsafe"

	"github.com/jarvisluk/pebble-kit/wailskit"
)

type autostartPrefs = wailskit.AutostartPrefs

var wailsAutostartConfig = wailskit.Config{
	AppName:           "Pebble",
	LaunchAgentLabel:  "local.pebble.desktop",
	DesktopFileName:   "pebble.desktop",
	RegistryValueName: "Pebble",
}

func defaultAutostartPrefs() autostartPrefs { return wailskit.DefaultAutostartPrefs() }
func loadAutostartPrefs(dataDir string) autostartPrefs {
	return wailskit.LoadAutostartPrefs(dataDir)
}
func saveAutostartPrefs(dataDir string, prefs autostartPrefs) error {
	return wailskit.SaveAutostartPrefs(dataDir, prefs)
}
func parseDesktopLaunchArgs(args []string) (startHidden bool, cliArgs []string) {
	filtered := make([]string, 0, len(args))
	for _, a := range args {
		if a == "--start-hidden" {
			startHidden = true
			continue
		}
		filtered = append(filtered, a)
	}
	hidden, cli := wailskit.ParseDesktopLaunchArgs(filtered)
	return startHidden || hidden, cli
}
func formatAutostartExecLine(exePath string, hidden bool) string {
	return wailskit.FormatAutostartExecLine(exePath, hidden)
}
func isAutostartEnabled() bool {
	return wailskit.IsAutostartEnabled(wailsAutostartConfig)
}
func setAutostartEnabled(enabled bool, hidden bool) error {
	return wailskit.SetAutostartEnabled(wailsAutostartConfig, enabled, hidden)
}
func configureMacWindow(ptr unsafe.Pointer) {
	wailskit.ConfigureMacWindow(ptr)
}
