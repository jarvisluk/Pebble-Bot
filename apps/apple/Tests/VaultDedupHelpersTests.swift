import Foundation

#if canImport(AppKit)
import AppKit
typealias PlatformImage = NSImage
#elseif canImport(UIKit)
import UIKit
typealias PlatformImage = UIImage
#endif

@main
enum VaultDedupHelpersTests {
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

    private static func makeItem(
        id: String,
        kind: String = "website_login",
        subkind: String? = nil,
        title: String = "Item"
    ) -> VaultItemSummary {
        let json = """
        {
          "id": "\(id)",
          "kind": "\(kind)",
          \(subkind.map { "\"subkind\": \"\($0)\"," } ?? "")
          "title": "\(title)",
          "autoApprove": true,
          "hasTotp": false,
          "hasNote": false
        }
        """
        return try! JSONDecoder().decode(VaultItemSummary.self, from: Data(json.utf8))
    }

    static func main() {
        let translate: VaultDedupHelpers.TranslateFn = { key, vars in
            var out = key
            for k in vars.keys.sorted() {
                out += "|\(k)=\(vars[k]!)"
            }
            return out
        }

        // 1. Subkind & same-type checks
        let loginA = makeItem(id: "a", kind: "website_login", title: "GitHub A")
        let loginB = makeItem(id: "b", kind: "website_login", title: "GitHub B")
        let apiEnvDefault = makeItem(id: "c", kind: "system_key", subkind: nil, title: "OpenAI")
        let apiEnvExplicit = makeItem(id: "d", kind: "system_key", subkind: "api_env", title: "OpenAI 2")
        let osPw = makeItem(id: "e", kind: "system_key", subkind: "os_password", title: "Mac Password")
        let sshKey = makeItem(id: "f", kind: "ssh_key", title: "Prod SSH")

        expect(VaultDedupHelpers.isSameMergeType(loginA, loginB), "website_login matches website_login")
        expect(VaultDedupHelpers.isSameMergeType(apiEnvDefault, apiEnvExplicit), "nil system_key subkind matches api_env")
        expect(!VaultDedupHelpers.isSameMergeType(apiEnvDefault, osPw), "api_env does not match os_password")
        expect(!VaultDedupHelpers.isSameMergeType(loginA, sshKey), "website_login does not match ssh_key")

        // 2. Manual merge selection rules
        let crossCheck = VaultDedupHelpers.canSelectForManualMerge(item: sshKey, selectedItems: [loginA])
        expectEqual(crossCheck, VaultManualMergeCheckResult(allowed: false, reason: .crossKind), "blocks cross-kind selection")

        let protectedMap = [
            "c": "voice_asr_api_key",
            "d": "voice_polish_api_key",
            "d2": "voice_asr_api_key",
        ]
        let apiEnvSameSlot = makeItem(id: "d2", kind: "system_key", subkind: "api_env", title: "OpenAI Same Slot")
        let diffSlotCheck = VaultDedupHelpers.canSelectForManualMerge(item: apiEnvExplicit, selectedItems: [apiEnvDefault], protectedItemIds: protectedMap)
        expectEqual(diffSlotCheck, VaultManualMergeCheckResult(allowed: false, reason: .protectedConflict), "blocks different protected slots")
        let sameSlotCheck = VaultDedupHelpers.canSelectForManualMerge(item: apiEnvSameSlot, selectedItems: [apiEnvDefault], protectedItemIds: protectedMap)
        expectEqual(sameSlotCheck, VaultManualMergeCheckResult(allowed: true), "allows same protected slot")

        // 3. Winner selection & protected lock
        expectEqual(
            VaultDedupHelpers.lockedProtectedWinnerId(items: [loginA, apiEnvDefault], protectedItemIds: ["c": "voice_asr_api_key"]),
            "c",
            "locks single protected item as winner"
        )
        expectEqual(
            VaultDedupHelpers.lockedProtectedWinnerId(items: [apiEnvDefault, apiEnvSameSlot], protectedItemIds: protectedMap),
            nil,
            "does not lock when multiple protected items exist"
        )
        expectEqual(
            VaultDedupHelpers.pickDefaultWinnerId(
                items: [loginA, loginB],
                recommendedWinnerId: nil,
                protectedItemIds: [:],
                boundRefCounts: ["a": 1, "b": 4]
            ),
            "b",
            "picks item with most bound refs when no recommendation"
        )
        expectEqual(
            VaultDedupHelpers.pickDefaultWinnerId(
                items: [loginA, loginB],
                recommendedWinnerId: "a",
                protectedItemIds: ["b": "slot_x"],
                boundRefCounts: ["a": 10, "b": 0]
            ),
            "b",
            "single protected item overrides recommendedWinnerId"
        )

        // 4. Initial field selections
        let diffs = [
            VaultFieldDiff(field: "password", sensitive: true, conflict: true, valuesByItemId: ["a": "1", "b": "2"], defaultSource: "b"),
            VaultFieldDiff(field: "note", sensitive: false, conflict: false, valuesByItemId: ["a": "", "b": "hi"], mergedPreview: "hi", defaultSource: "b"),
        ]
        expectEqual(
            VaultDedupHelpers.buildInitialFieldSelections(fieldDiffs: diffs),
            ["password": "b"],
            "seeds only conflicting fields with non-empty defaultSource"
        )

        // 5. Labels, match reasons, and ref migration parts
        expectEqual(
            VaultDedupHelpers.formatFieldLabel("env:OPENAI_API_KEY", translate: translate),
            "vaultDiffFieldEnvKey|key=OPENAI_API_KEY",
            "formats env field label"
        )
        expectEqual(
            VaultDedupHelpers.formatFieldLabel("customFields:Passport", translate: translate),
            "vaultDiffFieldCustomKey|key=Passport",
            "formats custom field label"
        )
        expectEqual(
            VaultDedupHelpers.formatMatchReason("same_ssh_fingerprint", translate: translate),
            "vaultDedupReasonSshFp",
            "formats ssh fingerprint reason"
        )
        let refSummary = VaultRefMigrationSummary(
            totalRefs: 3,
            systemConfigs: [VaultSystemConfigRef(slot: "voice_asr", labelKey: "vaultRefSlotVoiceASR")],
            bots: [VaultBotRef(botId: "b1", botName: "Alpha")],
            routines: [],
            customHarnesses: [],
            trashedBots: 1,
            pendingSecrets: 0,
            intraVaultRefs: 0
        )
        let parts = VaultDedupHelpers.formatRefMigrationParts(refSummary, translate: translate)
        expectEqual(parts.count, 3, "formats 3 ref migration parts")

        // 6. Decode VaultItemsListResponse with protectedItemIds and boundRefCounts
        let listJSON = """
        {
          "items": [],
          "protectedItemIds": {"vlt_1": "voice_asr_api_key"},
          "boundRefCounts": {"vlt_1": 2}
        }
        """
        if let decoded = try? JSONDecoder().decode(VaultItemsListResponse.self, from: Data(listJSON.utf8)) {
            expectEqual(decoded.protectedItemIds?["vlt_1"], "voice_asr_api_key", "decodes protectedItemIds")
            expectEqual(decoded.boundRefCounts?["vlt_1"], 2, "decodes boundRefCounts")
        } else {
            failed += 1
            fputs("FAIL [decode VaultItemsListResponse]\n", stderr)
        }

        if failed > 0 {
            fputs("VaultDedupHelpersTests FAILED: \(passed) passed, \(failed) failed\n", stderr)
            exit(1)
        }
        print("VaultDedupHelpersTests PASSED: \(passed) assertions")
    }
}
