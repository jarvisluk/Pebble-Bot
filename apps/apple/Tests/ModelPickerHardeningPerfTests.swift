import AppKit
import Foundation
import SwiftUI

typealias PlatformImage = NSImage
func platformColorToHex(_ c: Color) -> String? { nil }
let platformIsTouch = false
let platformMinHitTarget: CGFloat = 28
struct LANJoinRequestView: Decodable {}

@main
enum ModelPickerHardeningPerfTests {
    private static var passed = 0
    private static var failed = 0

    private static func expect(_ cond: Bool, _ label: String, file: StaticString = #file, line: UInt = #line) {
        if cond {
            passed += 1
        } else {
            failed += 1
            fputs("FAIL [\(label)] (\(file):\(line))\n", stderr)
        }
    }

    private static func expectEqual<T: Equatable>(_ actual: T, _ expected: T, _ label: String, file: StaticString = #file, line: UInt = #line) {
        if actual == expected {
            passed += 1
        } else {
            failed += 1
            fputs("FAIL [\(label)] (\(file):\(line))\n  expected: \(expected)\n  actual:   \(actual)\n", stderr)
        }
    }

    static func main() {
        let harnesses = [
            HarnessInfo(id: "opencode", label: "OpenCode", installed: true),
            HarnessInfo(id: "codex", label: "Codex", installed: true),
            HarnessInfo(id: "claude", label: "Claude Code", installed: true),
        ]
        let codexModels = [
            "gpt-5.4-low",
            "gpt-5.4-medium",
            "gpt-5.4-high",
            "gpt-5.4-xhigh",
            "gpt-5.3-codex",
        ]
        let opencodeModels = [
            "anthropic/claude-sonnet-4-5",
            "openai/gpt-5.4-low",
            "openai/gpt-5.4-high",
        ]
        let claudeModels = [
            "claude-opus-4-6",
            "claude-sonnet-4-6",
        ]
        let indices: [String: ModelCatalogIndex] = [
            "opencode": buildModelCatalogIndex(opencodeModels),
            "codex": buildModelCatalogIndex(codexModels),
            "claude": buildModelCatalogIndex(claudeModels),
        ]
        let settings = SettingsData(
            defaultHarness: "opencode",
            defaultModel: "",
            defaultModels: [
                "opencode": "anthropic/claude-sonnet-4-5",
                "codex": "gpt-5.4-high",
            ],
            harnesses: harnesses
        )

        // 1. Regression: explicit model on non-first harness (codex) must NOT fall back to opencode/default.
        let seededExplicit = resolveModelPickerSeed(
            initialHarness: "codex",
            currentModel: "gpt-5.4-xhigh",
            orderedHarnesses: harnesses,
            allowFollowParent: false,
            resolveCatalog: { _, _, _ in nil }
        )
        expectEqual(seededExplicit.harness, "codex", "explicit harness preserved over opencode")
        expectEqual(seededExplicit.model, "gpt-5.4-xhigh", "explicit model preserved")

        // 2. Regression: empty initialHarness resolves via catalog match instead of blindly picking opencode.
        let seededByModel = resolveModelPickerSeed(
            initialHarness: "",
            currentModel: "gpt-5.4-high",
            orderedHarnesses: harnesses,
            allowFollowParent: false,
            resolveCatalog: { raw, _, list in
                for h in list {
                    if indices[h.id]?.match(raw) != nil { return h.id }
                }
                return nil
            }
        )
        expectEqual(seededByModel.harness, "codex", "empty harness resolves to codex via model match")
        expectEqual(seededByModel.model, "gpt-5.4-high", "model preserved when resolved via catalog")

        // 3. Regression: whitespace trimming & follow-parent semantics.
        let seededFollow = resolveModelPickerSeed(
            initialHarness: "  ",
            currentModel: " ",
            orderedHarnesses: harnesses,
            allowFollowParent: true,
            resolveCatalog: { _, _, _ in "opencode" }
        )
        expectEqual(seededFollow.harness, "", "allowFollowParent keeps empty harness")
        expectEqual(seededFollow.model, "", "allowFollowParent keeps empty model")

        // 4. Regression: activeThinkingMatch resolves consistently for explicit variant model.
        let matchExplicit = resolveActiveThinkingMatch(
            draftHarness: "codex",
            draftModel: "gpt-5.4-xhigh",
            orderedHarnesses: harnesses,
            allowDefault: true,
            unifiedHarnessMode: true,
            defaultModelRaw: "",
            settings: settings,
            catalogIndexFor: { indices[$0] ?? .empty }
        )
        expectEqual(matchExplicit?.group.id, "gpt-5.4", "explicit thinking match resolves group")
        expectEqual(matchExplicit?.variant.level, "xhigh", "explicit thinking match resolves variant level")

        // 5. Regression: activeThinkingMatch resolves for inherited/default model via harness default.
        let matchInherited = resolveActiveThinkingMatch(
            draftHarness: "codex",
            draftModel: "",
            orderedHarnesses: harnesses,
            allowDefault: true,
            unifiedHarnessMode: true,
            defaultModelRaw: "",
            settings: settings,
            catalogIndexFor: { indices[$0] ?? .empty }
        )
        expectEqual(matchInherited?.group.id, "gpt-5.4", "inherited default resolves thinking group")
        expectEqual(matchInherited?.variant.level, "high", "inherited default resolves thinking level")

        // 6. Regression: fallbackModel used when resolveHarnessDefaultModel is empty.
        let emptyDefSettings = SettingsData(defaultHarness: "codex", defaultModel: "", defaultModels: [:], harnesses: harnesses)
        let effDef = resolveEffectiveHarnessDefaultModel(harnessId: "codex", settings: emptyDefSettings, fallbackModel: "gpt-5.4-medium")
        expectEqual(effDef, "gpt-5.4-medium", "fallbackModel fills empty harness default")
        let matchFallback = resolveActiveThinkingMatch(
            draftHarness: "codex",
            draftModel: "",
            orderedHarnesses: harnesses,
            allowDefault: true,
            unifiedHarnessMode: true,
            defaultModelRaw: effDef,
            settings: emptyDefSettings,
            catalogIndexFor: { indices[$0] ?? .empty }
        )
        expectEqual(matchFallback?.variant.level, "medium", "fallback default resolves thinking level")

        // 7. Regression: non-variant model returns nil so ChatSettingsSheet shows effort descriptor (no missing or duplicate thinking row).
        let matchClaude = resolveActiveThinkingMatch(
            draftHarness: "claude",
            draftModel: "claude-opus-4-6",
            orderedHarnesses: harnesses,
            allowDefault: true,
            unifiedHarnessMode: true,
            defaultModelRaw: "",
            settings: settings,
            catalogIndexFor: { indices[$0] ?? .empty }
        )
        expect(matchClaude == nil, "non-variant model has nil suffix thinking match")

        // 8. Filter correctness: ASCII byte filter matches String.contains.
        let codexIdx = indices["codex"]!
        let filteredGpt = codexIdx.filterRows(lowerQuery: "gpt-5.4")
        expectEqual(filteredGpt.count, 1, "filterRows finds grouped gpt-5.4")
        expectEqual(filteredGpt.first?.group.id, "gpt-5.4", "filterRows returns gpt-5.4 group")
        expect(codexIdx.hasAnyMatch(lowerQuery: "xhigh"), "hasAnyMatch finds variant suffix")
        expect(!codexIdx.hasAnyMatch(lowerQuery: "nonexistent-model-xyz"), "hasAnyMatch rejects miss")

        // 9. Performance benchmark: 1,000-model catalog (250 groups x 4 thinking variants)
        // Compare uncached/naive lookup + thinking-match + display vs ModelCatalogIndex O(1) hot path.
        var bigCatalog: [String] = []
        bigCatalog.reserveCapacity(1000)
        let levels = ["low", "medium", "high", "xhigh"]
        for i in 0..<250 {
            let base = "openrouter/vendor-\(i % 10)/model-\(i)-20260501"
            for lvl in levels { bigCatalog.append("\(base)-\(lvl)") }
        }
        let target = "openrouter/vendor-7/model-237-20260501-xhigh"
        let bigIndex = buildModelCatalogIndex(bigCatalog)
        let bigHarnesses = [HarnessInfo(id: "opencode", label: "OpenCode", installed: true)]

        let naiveIters = 100
        let tNaive0 = CFAbsoluteTimeGetCurrent()
        var naiveSink = 0
        for _ in 0..<naiveIters {
            let groups = groupModelVariants(bigCatalog)
            if let m = findGroupedModel(groups, rawModel: target) {
                naiveSink &+= m.variant.level.utf8.count
            }
            let disp = splitCompactModelDisplay(target, catalogModels: bigCatalog, displayNames: nil, fallback: target)
            naiveSink &+= disp.label.utf8.count
        }
        let naiveNs = ((CFAbsoluteTimeGetCurrent() - tNaive0) * 1e9) / Double(naiveIters)

        let fastIters = 50_000
        let tFast0 = CFAbsoluteTimeGetCurrent()
        var fastSink = 0
        for _ in 0..<fastIters {
            if let m = resolveActiveThinkingMatch(
                draftHarness: "opencode",
                draftModel: target,
                orderedHarnesses: bigHarnesses,
                allowDefault: true,
                unifiedHarnessMode: true,
                defaultModelRaw: "",
                settings: settings,
                catalogIndexFor: { _ in bigIndex }
            ) {
                fastSink &+= m.variant.level.utf8.count
            }
            let disp = splitCompactModelDisplay(target, catalogModels: bigCatalog, displayNames: nil, fallback: target, precomputedIndex: bigIndex)
            fastSink &+= disp.label.utf8.count
        }
        let fastNs = max(1.0, ((CFAbsoluteTimeGetCurrent() - tFast0) * 1e9) / Double(fastIters))
        let lookupSpeedup = naiveNs / fastNs
        expect(lookupSpeedup >= 100.0, "ModelCatalogIndex hot lookup achieves >= 100x speedup (got \(String(format: "%.1f", lookupSpeedup))x)")
        expect(naiveSink != 0 && fastSink != 0, "benchmark sinks non-zero")

        // Search filter speedup: String.contains vs UTF-8 byte scan across 250 groups
        let searchQuery = "model-237"
        let searchIters = 5_000
        let tSearchOld0 = CFAbsoluteTimeGetCurrent()
        var searchOldSink = 0
        for _ in 0..<searchIters {
            let hits = bigIndex.rows.filter { $0.searchHaystack.contains(searchQuery) }
            searchOldSink &+= hits.count
        }
        let searchOldNs = ((CFAbsoluteTimeGetCurrent() - tSearchOld0) * 1e9) / Double(searchIters)

        let tSearchNew0 = CFAbsoluteTimeGetCurrent()
        var searchNewSink = 0
        for _ in 0..<searchIters {
            let hits = bigIndex.filterRows(lowerQuery: searchQuery)
            searchNewSink &+= hits.count
        }
        let searchNewNs = max(1.0, ((CFAbsoluteTimeGetCurrent() - tSearchNew0) * 1e9) / Double(searchIters))
        let searchSpeedup = searchOldNs / searchNewNs
        expectEqual(searchNewSink, searchOldSink, "UTF-8 byte filter matches String.contains count")
        expect(searchSpeedup >= 5.0, "UTF-8 byte search achieves >= 5x speedup over String.contains (got \(String(format: "%.1f", searchSpeedup))x)")

        if failed > 0 {
            fputs("ModelPickerHardeningPerfTests: \(passed) passed, \(failed) failed\n", stderr)
            exit(1)
        }
        print(
            "ModelPickerHardeningPerfTests: \(passed) passed, 0 failed "
            + "(1000-model lookup+display: \(String(format: "%.0f", naiveNs))ns -> \(String(format: "%.1f", fastNs))ns = \(String(format: "%.0f", lookupSpeedup))x; "
            + "250-group search: \(String(format: "%.0f", searchOldNs))ns -> \(String(format: "%.0f", searchNewNs))ns = \(String(format: "%.1f", searchSpeedup))x)"
        )
    }
}
