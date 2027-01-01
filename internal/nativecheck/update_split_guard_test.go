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

	// 2. Apple channel-aware client update detection & action mapping must live in Platform.swift + ClientUpdatePolicy.swift.
	const appStoreURL = "https://apps.apple.com/app/id6847233705"
	const appStoreLookupURL = "https://itunes.apple.com/lookup?id=6847233705"
	platBytes, err := os.ReadFile(filepath.Join(root, "apps/apple/Pebble/Platform.swift"))
	if err != nil {
		t.Fatalf("read Platform.swift: %v", err)
	}
	platSrc := string(platBytes)
	for _, needle := range []string{"#if os(iOS)", "import StoreKit", "AppTransaction.shared", "targetEnvironment(simulator)", "#if DEBUG", "mobileprovision", "resolveAppleDistributionChannel", "platformAppleDistributionChannel"} {
		if !strings.Contains(platSrc, needle) {
			t.Errorf("apps/apple/Pebble/Platform.swift: missing %q", needle)
		}
	}
	policyBytes, err := os.ReadFile(filepath.Join(root, "apps/apple/Pebble/Store/ClientUpdatePolicy.swift"))
	if err != nil {
		t.Fatalf("read ClientUpdatePolicy.swift: %v", err)
	}
	policySrc := string(policyBytes)
	for _, needle := range []string{appStoreURL, appStoreLookupURL, "clientUpdateAppStoreBtn", "clientUpdateDownloadBtn", "platformClientUpdateAction", "AppStoreVersionLookup", "publishedReleaseVersion", "ClientUpdatePolicy"} {
		if !strings.Contains(policySrc, needle) {
			t.Errorf("apps/apple/Pebble/Store/ClientUpdatePolicy.swift: missing %q", needle)
		}
	}
	storeBytes, err := os.ReadFile(filepath.Join(root, "apps/apple/Pebble/Store.swift"))
	if err != nil {
		t.Fatalf("read Store.swift: %v", err)
	}
	storeSrc := string(storeBytes)
	if !strings.Contains(storeSrc, "ClientUpdatePolicy.evaluate") {
		t.Errorf("apps/apple/Pebble/Store.swift: must delegate client update decisions to ClientUpdatePolicy.evaluate")
	}
	if strings.Contains(storeSrc, "isHostVersionNewerThanClient") {
		t.Errorf("apps/apple/Pebble/Store.swift: must not treat unpublished serverInfo.version as a client update target")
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
		if !strings.Contains(src, "hub.clientUpdateAction") {
			t.Errorf("%s: missing hub.clientUpdateAction", rel)
		}
	}

	// 3. Android must expose clientUpdateDownloadBtn in SystemSettingsTab, BotListScreen, and NetworkSettingsTab,
	//    align HTTPS fallback APK filename with release assets, and avoid using unpublished serverInfo.version.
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
	apkUpdaterBytes, err := os.ReadFile(filepath.Join(root, "apps/android/app/src/main/java/ai/pebble/android/data/ApkSelfUpdater.kt"))
	if err != nil {
		t.Fatalf("read ApkSelfUpdater.kt: %v", err)
	}
	apkUpdaterSrc := string(apkUpdaterBytes)
	if !strings.Contains(apkUpdaterSrc, "Pebble_${cleanVer}_android.apk") {
		t.Errorf("ApkSelfUpdater.kt: HTTPS fallback URL must use Pebble_${cleanVer}_android.apk")
	}
	if strings.Contains(apkUpdaterSrc, "Pebble-Android-") {
		t.Errorf("ApkSelfUpdater.kt: must not use obsolete Pebble-Android-* filename template")
	}
	androidStoreBytes, err := os.ReadFile(filepath.Join(root, "apps/android/app/src/main/java/ai/pebble/android/data/PebbleStore.kt"))
	if err != nil {
		t.Fatalf("read PebbleStore.kt: %v", err)
	}
	if !strings.Contains(string(androidStoreBytes), "resolvePublishedClientUpdateVersion") {
		t.Errorf("PebbleStore.kt: latestClientUpdateVersion must resolve only published releases via resolvePublishedClientUpdateVersion")
	}

	// 4. Web LocalPrefsTab must expose clientUpdateDownloadBtn alongside appVersionLbl.
	webPath := filepath.Join(root, "web/src/components/settings/LocalPrefsTab.tsx")
	webSrc, err := os.ReadFile(webPath)
	if err != nil {
		t.Fatalf("read %s: %v", webPath, err)
	}
	if !strings.Contains(string(webSrc), "clientUpdateDownloadBtn") {
		t.Errorf("web/src/components/settings/LocalPrefsTab.tsx: missing clientUpdateDownloadBtn")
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

func TestAutoApplyDefaultEnabledAcrossClients(t *testing.T) {
	root := filepath.Join("..", "..")

	// 1. Web HostMaintenanceSection must default autoApply to true when field is omitted.
	webBytes, err := os.ReadFile(filepath.Join(root, "web/src/components/settings/HostMaintenanceSection.tsx"))
	if err != nil {
		t.Fatalf("read HostMaintenanceSection.tsx: %v", err)
	}
	webSrc := string(webBytes)
	if !strings.Contains(webSrc, "hostUpdate?.config?.autoApply ?? true") {
		t.Errorf("web/src/components/settings/HostMaintenanceSection.tsx: autoApply fallback must default to true")
	}
	if strings.Contains(webSrc, "hostUpdate?.config?.autoApply ?? false") {
		t.Errorf("web/src/components/settings/HostMaintenanceSection.tsx: autoApply must not default to false")
	}

	// 2. Apple Models & SettingsSystemTab must default autoApply to true when field is omitted.
	appleModelsBytes, err := os.ReadFile(filepath.Join(root, "apps/apple/Pebble/Models.swift"))
	if err != nil {
		t.Fatalf("read Models.swift: %v", err)
	}
	if !strings.Contains(string(appleModelsBytes), "var effectiveAutoApply: Bool { autoApply ?? true }") {
		t.Errorf("apps/apple/Pebble/Models.swift: UpdateConfig.effectiveAutoApply must default to true")
	}
	appleSysBytes, err := os.ReadFile(filepath.Join(root, "apps/apple/Pebble/Settings/SettingsSystemTab.swift"))
	if err != nil {
		t.Fatalf("read SettingsSystemTab.swift: %v", err)
	}
	appleSysSrc := string(appleSysBytes)
	if strings.Contains(appleSysSrc, "st?.config.autoApply ?? false") {
		t.Errorf("apps/apple/Pebble/Settings/SettingsSystemTab.swift: autoApply must not default to false")
	}
	if !strings.Contains(appleSysSrc, "effectiveAutoApply ?? true") {
		t.Errorf("apps/apple/Pebble/Settings/SettingsSystemTab.swift: must default autoApply to true via effectiveAutoApply")
	}

	// 3. Android Models & SystemSettingsTab must default autoApply to true when field is omitted.
	androidModelsBytes, err := os.ReadFile(filepath.Join(root, "apps/android/app/src/main/java/ai/pebble/android/data/Models.kt"))
	if err != nil {
		t.Fatalf("read Models.kt: %v", err)
	}
	androidModelsSrc := string(androidModelsBytes)
	if !strings.Contains(androidModelsSrc, "val autoApply: Boolean = true") {
		t.Errorf("apps/android/.../Models.kt: UpdateConfig.autoApply must default to true")
	}
	androidSysBytes, err := os.ReadFile(filepath.Join(root, "apps/android/app/src/main/java/ai/pebble/android/ui/settings/SystemSettingsTab.kt"))
	if err != nil {
		t.Fatalf("read SystemSettingsTab.kt: %v", err)
	}
	androidSysSrc := string(androidSysBytes)
	if strings.Contains(androidSysSrc, "st?.config?.autoApply ?: false") {
		t.Errorf("apps/android/.../SystemSettingsTab.kt: autoApply must not default to false")
	}
	if !strings.Contains(androidSysSrc, "st?.config?.autoApply ?: true") {
		t.Errorf("apps/android/.../SystemSettingsTab.kt: autoApply fallback must default to true")
	}
}
