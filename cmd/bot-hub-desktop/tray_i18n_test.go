package main

import "testing"

func TestNormalizeTrayLocale(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{"en_US.UTF-8", "en"},
		{"zh_CN.UTF-8", "zh-CN"},
		{"zh-Hans-CN", "zh-CN"},
		{"zh_TW.UTF-8", "zh-TW"},
		{"zh-HK", "zh-TW"},
		{"zh-Hant", "zh-TW"},
		{"ja_JP.UTF-8", "ja"},
		{"ko_KR.UTF-8", "ko"},
		{"ru_RU.UTF-8", "ru"},
		{"es_ES.UTF-8", "es"},
		{"fr_FR.UTF-8", "fr"},
		{"de_DE.UTF-8", "de"},
		{"C.UTF-8", ""},
		{"POSIX", ""},
		{"pt_BR:ja_JP", "ja"},
		{"", ""},
	}
	for _, tc := range cases {
		if got := normalizeTrayLocale(tc.raw); got != tc.want {
			t.Errorf("normalizeTrayLocale(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

func TestResolveTrayLabelsAllLocales(t *testing.T) {
	locales := []string{"en", "zh-CN", "zh-TW", "ja", "ko", "ru", "es", "fr", "de"}
	for _, loc := range locales {
		labels := resolveTrayLabels(func(k string) string {
			if k == "PEBBLE_LANG" {
				return loc
			}
			return ""
		})
		if labels.OpenPebble == "" || labels.OpenDataFolder == "" || labels.LaunchAtLogin == "" || labels.StartWithoutWindow == "" || labels.Quit == "" {
			t.Errorf("locale %q has empty tray label: %+v", loc, labels)
		}
	}
	en := resolveTrayLabels(func(string) string { return "" })
	if en.OpenPebble != "Open Pebble" || en.Quit != "Quit" {
		t.Fatalf("unexpected fallback English tray labels: %+v", en)
	}
	ru := resolveTrayLabels(func(k string) string {
		if k == "LANG" {
			return "ru_RU.UTF-8"
		}
		return ""
	})
	if ru.OpenPebble == en.OpenPebble || ru.Quit == en.Quit {
		t.Fatalf("expected localized Russian tray labels, got %+v", ru)
	}
}
