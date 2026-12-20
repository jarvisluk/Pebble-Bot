package nativecheck

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHostVsClientUpdateSplitGuards(t *testing.T) {
	root := filepath.Join("..", "..")

	// 1. Canonical i18n shared section must label updateSection as Host Update and expose client update button keys.
	checkI18n := func(rel, wantSection, wantTF, wantDL string) {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		var doc struct {
			Shared map[string]string `json:"shared"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("parse %s: %v", rel, err)
		}
		if got := doc.Shared["updateSection"]; got != wantSection {
			t.Errorf("%s: shared.updateSection = %q, want %q", rel, got, wantSection)
		}
		if got := doc.Shared["clientUpdateTestFlightBtn"]; got != wantTF {
			t.Errorf("%s: shared.clientUpdateTestFlightBtn = %q, want %q", rel, got, wantTF)
		}
		if got := doc.Shared["clientUpdateDownloadBtn"]; got != wantDL {
			t.Errorf("%s: shared.clientUpdateDownloadBtn = %q, want %q", rel, got, wantDL)
		}
	}
	checkI18n("i18n/en.json", "Host Update", "Update via TestFlight", "Download Update")
	checkI18n("i18n/zh-CN.json", "主机更新", "前往 TestFlight 更新", "下载更新")

	// 2. Apple OS-specific client update link/key must live in Platform.swift with #if os(iOS) + TestFlight URL.
	const testFlightURL = "https://testflight.apple.com/join/kdArxvms"
	platBytes, err := os.ReadFile(filepath.Join(root, "apps/apple/Pebble/Platform.swift"))
	if err != nil {
		t.Fatalf("read Platform.swift: %v", err)
	}
	platSrc := string(platBytes)
	for _, needle := range []string{"#if os(iOS)", "platformClientUpdateURL", "platformClientUpdateBtnKey", "clientUpdateTestFlightBtn", testFlightURL, "clientUpdateDownloadBtn"} {
		if !strings.Contains(platSrc, needle) {
			t.Errorf("apps/apple/Pebble/Platform.swift: missing %q", needle)
		}
	}
	for _, rel := range []string{
		"apps/apple/Pebble/Settings/SettingsGeneralTab.swift",
		"apps/apple/Pebble/BotListView.swift",
	} {
		b, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		src := string(b)
		for _, needle := range []string{"platformClientUpdateURL", "platformClientUpdateBtnKey"} {
			if !strings.Contains(src, needle) {
				t.Errorf("%s: missing %q", rel, needle)
			}
		}
	}

	// 3. Android must expose clientUpdateDownloadBtn in GeneralSettingsTab, BotListScreen, and NetworkSettingsTab.
	for _, rel := range []string{
		"apps/android/app/src/main/java/ai/pebble/android/ui/settings/GeneralSettingsTab.kt",
		"apps/android/app/src/main/java/ai/pebble/android/ui/bots/BotListScreen.kt",
		"apps/android/app/src/main/java/ai/pebble/android/ui/settings/NetworkSettingsTab.kt",
	} {
		b, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		if !strings.Contains(string(b), "clientUpdateDownloadBtn") {
			t.Errorf("%s: missing clientUpdateDownloadBtn", rel)
		}
	}

	// 4. Web GeneralTab must expose clientUpdateDownloadBtn alongside appVersionLbl.
	webPath := filepath.Join(root, "web/src/components/settings/GeneralTab.tsx")
	webSrc, err := os.ReadFile(webPath)
	if err != nil {
		t.Fatalf("read %s: %v", webPath, err)
	}
	if !strings.Contains(string(webSrc), "clientUpdateDownloadBtn") {
		t.Errorf("web/src/components/settings/GeneralTab.tsx: missing clientUpdateDownloadBtn")
	}
}
