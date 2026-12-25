package main

import (
	_ "embed"
	"encoding/json"
	"os"
	"strings"
	"sync"
)

//go:embed tray_i18n.json
var trayI18nJSON []byte

type trayLabels struct {
	OpenPebble         string `json:"openPebble"`
	OpenDataFolder     string `json:"openDataFolder"`
	LaunchAtLogin      string `json:"launchAtLogin"`
	StartWithoutWindow string `json:"startWithoutWindow"`
	Quit               string `json:"quit"`
}

var (
	trayCatalogOnce sync.Once
	trayCatalog     map[string]trayLabels
)

func loadTrayCatalog() map[string]trayLabels {
	trayCatalogOnce.Do(func() {
		var parsed map[string]trayLabels
		if err := json.Unmarshal(trayI18nJSON, &parsed); err == nil && len(parsed) > 0 {
			trayCatalog = parsed
			return
		}
		trayCatalog = map[string]trayLabels{
			"en": {
				OpenPebble:         "Open Pebble",
				OpenDataFolder:     "Open Data Folder",
				LaunchAtLogin:      "Launch at Login",
				StartWithoutWindow: "Start Without Window",
				Quit:               "Quit",
			},
		}
	})
	return trayCatalog
}

func normalizeTrayLocale(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	// Strip POSIX encoding/modifier suffixes (e.g. zh_TW.UTF-8@euro, ru_RU.UTF-8).
	if idx := strings.IndexAny(s, ".@"); idx >= 0 {
		s = s[:idx]
	}
	// LANGUAGE can be colon-separated list; take first non-empty entry.
	if idx := strings.IndexByte(s, ':'); idx >= 0 {
		for _, part := range strings.Split(s, ":") {
			if norm := normalizeTrayLocale(part); norm != "" {
				return norm
			}
		}
		return ""
	}
	norm := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(s), "_", "-"))
	if norm == "" || norm == "c" || norm == "posix" {
		return ""
	}
	if norm == "zh" || strings.HasPrefix(norm, "zh-") {
		for _, part := range strings.Split(norm, "-") {
			switch part {
			case "hant", "tw", "hk", "mo":
				return "zh-TW"
			}
		}
		return "zh-CN"
	}
	primary := norm
	if idx := strings.IndexByte(norm, '-'); idx >= 0 {
		primary = norm[:idx]
	}
	switch primary {
	case "en", "ja", "ko", "ru", "es", "fr", "de":
		return primary
	default:
		return ""
	}
}

func detectTrayLocale(getenv func(string) string) string {
	if getenv == nil {
		getenv = os.Getenv
	}
	for _, key := range []string{"PEBBLE_LANG", "LC_ALL", "LC_MESSAGES", "LANGUAGE", "LANG"} {
		if loc := normalizeTrayLocale(getenv(key)); loc != "" {
			return loc
		}
	}
	return "en"
}

func resolveTrayLabels(getenv func(string) string) trayLabels {
	cat := loadTrayCatalog()
	loc := detectTrayLocale(getenv)
	if labels, ok := cat[loc]; ok {
		return labels
	}
	return cat["en"]
}
