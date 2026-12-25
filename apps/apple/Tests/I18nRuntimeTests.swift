import Foundation
#if os(macOS)
import AppKit
typealias PlatformImage = NSImage
#else
import UIKit
typealias PlatformImage = UIImage
#endif

let enStrings: [String: String] = [
    "settings": "Settings",
    "projectCount": "{n} {n|project|projects}",
]
let zhStrings: [String: String] = [
    "settings": "设置", // i18n:allow-cjk
    "projectCount": "{n} 个项目", // i18n:allow-cjk
]

@main
enum I18nRuntimeTests {
    private static var passed = 0
    private static var failed = 0

    private static func expectEqual<T: Equatable>(_ actual: T, _ expected: T, _ label: String, file: StaticString = #file, line: UInt = #line) {
        if actual == expected {
            passed += 1
        } else {
            failed += 1
            fputs("FAIL [\(label)] (\(file):\(line))\n  expected: \(expected)\n  actual:   \(actual)\n", stderr)
        }
    }

    static func main() {
        // Locale normalization
        let normCases: [(String, String?)] = [
            ("zh", "zh-CN"),
            ("zh-CN", "zh-CN"),
            ("zh-Hans", "zh-CN"),
            ("zh-Hans-CN", "zh-CN"),
            ("zh-SG", "zh-CN"),
            ("zh-TW", "zh-TW"),
            ("zh-HK", "zh-TW"),
            ("zh-MO", "zh-TW"),
            ("zh-Hant", "zh-TW"),
            ("zh-Hant-TW", "zh-TW"),
            ("zh_Hant_HK", "zh-TW"),
            ("ja-JP", "ja"),
            ("ko-KR", "ko"),
            ("ru-RU", "ru"),
            ("es-MX", "es"),
            ("fr-CA", "fr"),
            ("de-DE", "de"),
            ("en-US", "en"),
            ("pt-BR", nil),
        ]
        for (raw, want) in normCases {
            expectEqual(L.normalizeLangTag(raw), want, "normalizeLangTag(\(raw))")
        }

        expectEqual(L.resolveSystemLang(["pt-BR", "zh-Hant-HK", "en-US"]), "zh-TW", "resolveSystemLang picks first supported")
        expectEqual(L.resolveSystemLang(["pt-BR", "ar-SA"]), "en", "resolveSystemLang defaults to en")

        // Dynamic locale registration & lookup
        L.registerStrings(["settings": "Настройки", "projectCount": "{n} {n|проект|проекта|проектов|проекта}"], for: "ru")
        L.registerStrings(["settings": "Paramètres", "projectCount": "{n} {n|projet|projets}"], for: "fr")
        L.registerStrings(["settings": "Einstellungen", "projectCount": "{n} {n|Projekt|Projekte}"], for: "de")
        L.registerStrings(["settings": "設定"], for: "zh-TW") // i18n:allow-cjk

        L.lang = "en"
        expectEqual(L.t("projectCount", ["n": 0]), "0 projects", "en 0")
        expectEqual(L.t("projectCount", ["n": 1]), "1 project", "en 1")
        expectEqual(L.t("projectCount", ["n": 2]), "2 projects", "en 2")

        L.lang = "ru"
        expectEqual(L.t("settings"), "Настройки", "ru lookup")
        expectEqual(L.t("projectCount", ["n": 1]), "1 проект", "ru 1 one")
        expectEqual(L.t("projectCount", ["n": 21]), "21 проект", "ru 21 one")
        expectEqual(L.t("projectCount", ["n": 2]), "2 проекта", "ru 2 few")
        expectEqual(L.t("projectCount", ["n": 4]), "4 проекта", "ru 4 few")
        expectEqual(L.t("projectCount", ["n": 22]), "22 проекта", "ru 22 few")
        expectEqual(L.t("projectCount", ["n": 0]), "0 проектов", "ru 0 many")
        expectEqual(L.t("projectCount", ["n": 5]), "5 проектов", "ru 5 many")
        expectEqual(L.t("projectCount", ["n": 11]), "11 проектов", "ru 11 many")
        expectEqual(L.t("projectCount", ["n": 12]), "12 проектов", "ru 12 many")
        expectEqual(L.t("projectCount", ["n": 14]), "14 проектов", "ru 14 many")
        expectEqual(L.t("projectCount", ["n": 111]), "111 проектов", "ru 111 many")
        expectEqual(L.t("projectCount", ["n": 1.5]), "1.5 проекта", "ru 1.5 other")

        L.lang = "fr"
        expectEqual(L.t("projectCount", ["n": 0]), "0 projet", "fr 0 one")
        expectEqual(L.t("projectCount", ["n": 1]), "1 projet", "fr 1 one")
        expectEqual(L.t("projectCount", ["n": 2]), "2 projets", "fr 2 other")

        L.lang = "de"
        expectEqual(L.t("projectCount", ["n": 1]), "1 Projekt", "de 1 one")
        expectEqual(L.t("projectCount", ["n": 2]), "2 Projekte", "de 2 other")

        // Fallback to en when key missing in active locale
        L.lang = "zh-TW"
        expectEqual(L.t("settings"), "設定", "zh-TW lookup") // i18n:allow-cjk
        expectEqual(L.t("projectCount", ["n": 3]), "3 projects", "zh-TW fallback to en")

        // resolvePlurals standalone
        expectEqual(L.resolvePlurals("{n|шаг|шага|шагов|шага}", vars: ["n": 5], lang: "ru"), "шагов", "resolvePlurals ru 5")
        expectEqual(L.resolvePlurals("{n|шаг|шага|шагов|шага}", vars: ["n": 23], lang: "ru"), "шага", "resolvePlurals ru 23")

        // Multi-language segmented layout overflow protection (all 9 languages)
        expectEqual(
            HubSegmentedLayout.shouldUseFallback(labels: ["Bots", "Trash"], isCompact: true),
            false,
            "en 2 short segments stay segmented on compact"
        )
        expectEqual(
            HubSegmentedLayout.shouldUseFallback(labels: ["7d", "30d", "90d"], isCompact: true),
            false,
            "en 3 short segments stay segmented on compact"
        )
        expectEqual(
            HubSegmentedLayout.shouldUseFallback(labels: ["System", "Light", "Dark"], isCompact: true),
            false,
            "en 3 theme segments stay segmented on compact"
        )
        expectEqual(
            HubSegmentedLayout.shouldUseFallback(labels: ["跟随系统", "浅色", "深色"], isCompact: true), // i18n:allow-cjk
            false,
            "zh-CN 3 theme segments stay segmented on compact"
        )
        expectEqual(
            HubSegmentedLayout.shouldUseFallback(labels: ["Ed25519-Schlüsselpaar erzeugen", "Privatschlüssel importieren"], isCompact: true),
            true,
            "de long 2-option SSH mode triggers compact fallback"
        )
        expectEqual(
            HubSegmentedLayout.fallbackGridColumns(labels: ["Ed25519-Schlüsselpaar erzeugen", "Privatschlüssel importieren"], isCompact: true),
            1,
            "de 30-char SSH options stack 1-column on compact"
        )
        expectEqual(
            HubSegmentedLayout.shouldUseFallback(labels: ["Komprimierung & Rotation", "Cache-Sonde"], isCompact: true),
            true,
            "de long 2-option context sub-tab triggers compact fallback"
        )
        expectEqual(
            HubSegmentedLayout.shouldUseFallback(labels: ["Historique des commits", "Comparer les refs"], isCompact: true),
            true,
            "fr long 2-option git history picker triggers compact fallback"
        )
        expectEqual(
            HubSegmentedLayout.shouldUseFallback(labels: ["Автопланирование · #1", "По запросу"], isCompact: true),
            true,
            "ru long 2-option peer schedule triggers compact fallback"
        )
        expectEqual(
            HubSegmentedLayout.shouldUseFallback(labels: ["メモリ", "グローバルコンテキスト", "ベクトルインデックス"], isCompact: true), // i18n:allow-cjk
            true,
            "ja 3-option memory sub-tabs trigger compact fallback"
        )
        expectEqual(
            HubSegmentedLayout.shouldUseFallback(labels: ["Reçu", "Notifier le chat", "Journal seul"], isCompact: true),
            true,
            "fr 3-option routine delivery triggers compact fallback"
        )
        expectEqual(
            HubSegmentedLayout.shouldUseFallback(labels: ["Seguir al bot", "Acceso total", "Plan"], isCompact: true),
            true,
            "es 3-option routine perm mode triggers compact fallback"
        )
        expectEqual(
            HubSegmentedLayout.shouldUseFallback(labels: ["Désactivé", "Intégré", "API personnalisée"], isCompact: true),
            true,
            "fr 3-option embedding mode triggers compact fallback"
        )
        expectEqual(
            HubSegmentedLayout.shouldUseFallback(labels: ["Bots", "Trash"], isCompact: false, isAccessibilitySize: true),
            true,
            "accessibility Dynamic Type always triggers fallback"
        )
        expectEqual(
            HubSegmentedLayout.shouldUseFallback(labels: ["Komprimierung & Rotation", "Cache-Sonde"], isCompact: false),
            false,
            "regular desktop width keeps native segmented for 24-char label"
        )

        // Source-level contract guard: all segmented pickers in apps/apple/Pebble must route through HubSegmentedPicker
        let testFileURL = URL(fileURLWithPath: #filePath)
        let applePebbleDir = testFileURL.deletingLastPathComponent().deletingLastPathComponent().appendingPathComponent("Pebble")
        if let enumerator = FileManager.default.enumerator(at: applePebbleDir, includingPropertiesForKeys: nil) {
            var rawSegmentedViolations: [String] = []
            for case let fileURL as URL in enumerator where fileURL.pathExtension == "swift" {
                let rel = fileURL.path.replacingOccurrences(of: applePebbleDir.path + "/", with: "")
                if rel == "HubPrimitives.swift" { continue }
                if let src = try? String(contentsOf: fileURL, encoding: .utf8) {
                    let hasRawSegmented = src.split(separator: "\n", omittingEmptySubsequences: false).contains { line in
                        let trimmed = line.trimmingCharacters(in: .whitespaces)
                        return !trimmed.hasPrefix("//") && trimmed.contains(".pickerStyle(.segmented)")
                    }
                    if hasRawSegmented {
                        rawSegmentedViolations.append(rel)
                    }
                }
            }
            expectEqual(rawSegmentedViolations, [], "no raw .pickerStyle(.segmented) outside HubPrimitives.swift")
        }

        L.clearRegisteredStrings()

        if failed > 0 {
            fputs("I18nRuntimeTests: \(passed) passed, \(failed) failed\n", stderr)
            exit(1)
        }
        print("I18nRuntimeTests: \(passed) passed, 0 failed")
    }
}
