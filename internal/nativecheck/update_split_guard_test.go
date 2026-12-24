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
	checkI18n := func(rel, wantSection, wantAppStore, wantDL string) {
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
		if got := doc.Shared["clientUpdateAppStoreBtn"]; got != wantAppStore {
			t.Errorf("%s: shared.clientUpdateAppStoreBtn = %q, want %q", rel, got, wantAppStore)
		}
		if got := doc.Shared["clientUpdateDownloadBtn"]; got != wantDL {
			t.Errorf("%s: shared.clientUpdateDownloadBtn = %q, want %q", rel, got, wantDL)
		}
	}
	checkI18n("i18n/en.json", "Host Update", "Update on App Store", "Download Update")
	checkI18n("i18n/zh-CN.json", "主机更新", "前往 App Store 更新", "下载更新")

	// 2. Apple OS-specific client update link/key must live in Platform.swift with #if os(iOS) + App Store URL.
	const appStoreURL = "https://apps.apple.com/app/id6847233705"
	platBytes, err := os.ReadFile(filepath.Join(root, "apps/apple/Pebble/Platform.swift"))
	if err != nil {
		t.Fatalf("read Platform.swift: %v", err)
	}
	platSrc := string(platBytes)
	for _, needle := range []string{"#if os(iOS)", "platformClientUpdateURL", "platformClientUpdateBtnKey", "clientUpdateAppStoreBtn", appStoreURL, "clientUpdateDownloadBtn"} {
		if !strings.Contains(platSrc, needle) {
			t.Errorf("apps/apple/Pebble/Platform.swift: missing %q", needle)
		}
	}
	for _, rel := range []string{
		"apps/apple/Pebble/Settings/SettingsSystemTab.swift",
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

	// 3. Android must expose clientUpdateDownloadBtn in SystemSettingsTab, BotListScreen, and NetworkSettingsTab.
	for _, rel := range []string{
		"apps/android/app/src/main/java/ai/pebble/android/ui/settings/SystemSettingsTab.kt",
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

	// 4. Web SystemTab must expose clientUpdateDownloadBtn alongside appVersionLbl.
	webPath := filepath.Join(root, "web/src/components/settings/SystemTab.tsx")
	webSrc, err := os.ReadFile(webPath)
	if err != nil {
		t.Fatalf("read %s: %v", webPath, err)
	}
	if !strings.Contains(string(webSrc), "clientUpdateDownloadBtn") {
		t.Errorf("web/src/components/settings/SystemTab.tsx: missing clientUpdateDownloadBtn")
	}
}

func TestAdaptiveBannerSingleLineButtonGuards(t *testing.T) {
	root := filepath.Join("..", "..")

	// 1. Apple HubAdaptiveBannerRow primitive must enforce single-line actions via ViewThatFits.
	primBytes, err := os.ReadFile(filepath.Join(root, "apps/apple/Pebble/HubPrimitives.swift"))
	if err != nil {
		t.Fatalf("read HubPrimitives.swift: %v", err)
	}
	primSrc := string(primBytes)
	for _, needle := range []string{"struct HubAdaptiveBannerRow", "ViewThatFits(in: .horizontal)", ".lineLimit(1)", ".fixedSize(horizontal: true, vertical: false)"} {
		if !strings.Contains(primSrc, needle) {
			t.Errorf("apps/apple/Pebble/HubPrimitives.swift: missing %q", needle)
		}
	}

	// 2. Apple BotListView banners (including compatBanner) must use HubAdaptiveBannerRow so narrow screens never wrap pill buttons onto two lines.
	botListBytes, err := os.ReadFile(filepath.Join(root, "apps/apple/Pebble/BotListView.swift"))
	if err != nil {
		t.Fatalf("read BotListView.swift: %v", err)
	}
	botListSrc := string(botListBytes)
	for _, bannerDecl := range []string{"private var connectionBanner", "private var compatBanner", "private var updateBanner", "private var routineErrorBanner"} {
		idx := strings.Index(botListSrc, bannerDecl)
		if idx < 0 {
			t.Errorf("apps/apple/Pebble/BotListView.swift: missing %q", bannerDecl)
			continue
		}
		window := botListSrc[idx:min(len(botListSrc), idx+400)]
		if !strings.Contains(window, "HubAdaptiveBannerRow") {
			t.Errorf("apps/apple/Pebble/BotListView.swift: %s must use HubAdaptiveBannerRow to prevent narrow-screen button wrapping", bannerDecl)
		}
	}

	// 3. Android BotListScreen banners must use AdaptiveBannerRow with single-line action labels.
	androidBotListBytes, err := os.ReadFile(filepath.Join(root, "apps/android/app/src/main/java/ai/pebble/android/ui/bots/BotListScreen.kt"))
	if err != nil {
		t.Fatalf("read BotListScreen.kt: %v", err)
	}
	androidBotListSrc := string(androidBotListBytes)
	for _, key := range []string{`key = "compat_notice"`, `key = "client_apk_notice"`, `key = "update_notice"`, `key = "routine_errors_notice"`} {
		idx := strings.Index(androidBotListSrc, key)
		if idx < 0 {
			t.Errorf("BotListScreen.kt: missing %s", key)
			continue
		}
		rest := androidBotListSrc[idx+len(key):]
		nextItem := strings.Index(rest, "item(key = ")
		window := rest
		if nextItem > 0 {
			window = rest[:nextItem]
		}
		if !strings.Contains(window, "AdaptiveBannerRow") {
			t.Errorf("BotListScreen.kt: %s must use AdaptiveBannerRow", key)
		}
		if !strings.Contains(window, "maxLines = 1") {
			t.Errorf("BotListScreen.kt: %s action buttons must enforce maxLines = 1", key)
		}
	}
}
