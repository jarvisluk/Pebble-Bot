import Foundation
#if canImport(AppKit)
import AppKit
typealias PlatformImage = NSImage
#elseif canImport(UIKit)
import UIKit
typealias PlatformImage = UIImage
#endif

@main
enum QuotaAccountMergeTests {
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

    private static func makeBucket(
        id: String = "5h",
        label: String = "5-Hour Limit",
        window: String? = "5h",
        windowMinutes: Int? = 300,
        remainingPercent: Double? = 80,
        resetAt: String? = "2026-12-21T15:00:00Z",
        syntheticReset: Bool? = nil,
        history: [QuotaHistoryPoint]? = nil
    ) -> QuotaBucket {
        QuotaBucket(
            id: id,
            label: label,
            window: window,
            windowMinutes: windowMinutes,
            usedPercent: remainingPercent.map { max(0, 100 - $0) },
            remainingPercent: remainingPercent,
            resetAt: resetAt,
            disabled: false,
            note: nil,
            syntheticReset: syntheticReset,
            history: history
        )
    }

    private static func makeQuota(
        harnessId: String,
        label: String,
        installed: Bool = true,
        status: String = "ok",
        account: String? = nil,
        plan: String? = nil,
        error: String? = nil,
        fetchedAt: String? = nil,
        groups: [QuotaGroup]? = nil,
        credits: QuotaCreditBalance? = nil
    ) -> HarnessQuota {
        HarnessQuota(
            harnessId: harnessId,
            label: label,
            installed: installed,
            authStatus: status == "ok" ? "ready" : status,
            status: status,
            errorCode: nil,
            error: error,
            source: nil,
            plan: plan,
            account: account,
            groups: groups,
            credits: credits,
            fetchedAt: fetchedAt,
            cached: false,
            peerId: nil,
            peerName: nil
        )
    }

    static func main() {
        let mac = QuotaMachineTarget(peerId: "mac-mini", name: "Mac mini")
        let predator = QuotaMachineTarget(peerId: "predator", name: "Predator")
        let laptop = QuotaMachineTarget(peerId: "mbp", name: "MacBook Pro")

        // 1. agy & codex deduplicate by (harnessId, lower(email)), pick newest fetchedAt, merge multi-host history
        do {
            let macAgy = makeQuota(
                harnessId: "agy",
                label: "Antigravity",
                account: "  Alice@Example.COM ",
                plan: "pro",
                fetchedAt: "2026-12-21T12:00:00Z",
                groups: [QuotaGroup(id: "gemini", name: "Gemini", buckets: [
                    makeBucket(
                        id: "5h",
                        remainingPercent: 86,
                        history: [
                            QuotaHistoryPoint(ts: "2026-12-21T10:30:00Z", remainingPercent: 95),
                            QuotaHistoryPoint(ts: "2026-12-21T11:30:00Z", remainingPercent: 88),
                        ]
                    )
                ])]
            )
            let predAgy = makeQuota(
                harnessId: "agy",
                label: "Antigravity",
                account: "alice@example.com",
                plan: "pro",
                fetchedAt: "2026-12-21T12:10:00Z",
                groups: [QuotaGroup(id: "gemini", name: "Gemini", buckets: [
                    makeBucket(
                        id: "5h",
                        remainingPercent: 80,
                        history: [
                            QuotaHistoryPoint(ts: "2026-12-21T11:00:00Z", remainingPercent: 91),
                            QuotaHistoryPoint(ts: "2026-12-21T12:10:00Z", remainingPercent: 80),
                        ]
                    )
                ])]
            )
            let byNode: [String: HarnessQuotasResp] = [
                mac.peerId: HarnessQuotasResp(peerId: mac.peerId, peerName: mac.name, fetchedAt: "2026-12-21T12:00:00Z", quotas: [macAgy]),
                predator.peerId: HarnessQuotasResp(peerId: predator.peerId, peerName: predator.name, fetchedAt: "2026-12-21T12:10:00Z", quotas: [predAgy]),
            ]
            let agg = aggregateQuotaAccounts(machines: [mac, predator], byNode: byNode, nodeErrors: [:], accountAliases: [:])
            expectEqual(agg.cards.count, 1, "agy same email merges into 1 card")
            if let card = agg.cards.first {
                expectEqual(card.displayAccount, "alice@example.com", "email normalized to lowercase")
                expectEqual(card.unaliasedHostName, nil, "email card has no unaliased host sublabel")
                expectEqual(card.sourceHosts.count, 2, "card tracks both source hosts")
                expectEqual(card.primaryPeerId, predator.peerId, "newer fetchedAt host wins primary")
                let bucket = card.groups.first?.buckets.first
                expectEqual(bucket?.remainingPercent, 80, "newer fetchedAt remainingPercent wins")
                let hist = bucket?.history ?? []
                expectEqual(hist.count, 4, "multi-host history merged chronologically")
                expectEqual(hist.map(\.ts), [
                    "2026-12-21T10:30:00Z",
                    "2026-12-21T11:00:00Z",
                    "2026-12-21T11:30:00Z",
                    "2026-12-21T12:10:00Z",
                ], "merged history sorted by timestamp")

                // Feed merged history into computeQuotaCycleCurve
                let curve = computeQuotaCycleCurve(
                    history: hist,
                    rem: 80,
                    resetAt: parseISO("2026-12-21T15:00:00Z"),
                    windowSec: 300 * 60,
                    now: parseISO("2026-12-21T12:15:00Z")!
                )
                expect(curve.points.count >= 4, "cycle curve preserves merged multi-host points")
                for i in 1..<curve.points.count {
                    expect(curve.points[i].y <= curve.points[i - 1].y, "merged cycle curve stays monotonic")
                }
            }
        }

        // 2. grok deduplicates by (harnessId, team:<id>)
        do {
            let macGrok = makeQuota(
                harnessId: "grok",
                label: "Grok",
                account: "team:Team_Alpha",
                fetchedAt: "2026-12-21T12:00:00Z",
                credits: QuotaCreditBalance(currency: "USD", balance: 15.0, displayValue: "$15.00")
            )
            let predGrok = makeQuota(
                harnessId: "grok",
                label: "Grok",
                account: "TEAM:team_alpha",
                fetchedAt: "2026-12-21T12:05:00Z",
                credits: QuotaCreditBalance(currency: "USD", balance: 14.2, displayValue: "$14.20")
            )
            let byNode: [String: HarnessQuotasResp] = [
                mac.peerId: HarnessQuotasResp(peerId: mac.peerId, peerName: mac.name, fetchedAt: "2026-12-21T12:00:00Z", quotas: [macGrok]),
                predator.peerId: HarnessQuotasResp(peerId: predator.peerId, peerName: predator.name, fetchedAt: "2026-12-21T12:05:00Z", quotas: [predGrok]),
            ]
            let agg = aggregateQuotaAccounts(machines: [mac, predator], byNode: byNode, nodeErrors: [:], accountAliases: [:])
            expectEqual(agg.cards.count, 1, "grok same team:<id> merges into 1 card")
            expectEqual(agg.cards.first?.identityKind, .team, "grok identity kind is .team")
            expectEqual(agg.cards.first?.credits?.balance, 14.2, "newer grok credits balance wins")
            expectEqual(agg.aliasTargets.count, 0, "grok with team:<id> does not require manual alias target")
        }

        // 3. claude & dsh without accountAliases do NOT blindly merge, show unaliased host sublabel, and expose aliasTargets
        do {
            let macClaude = makeQuota(harnessId: "claude", label: "Claude Code", account: nil, fetchedAt: "2026-12-21T12:00:00Z", groups: [QuotaGroup(id: "claude", name: "Claude", buckets: [makeBucket(remainingPercent: 75)])])
            let predClaude = makeQuota(harnessId: "claude", label: "Claude Code", account: "", fetchedAt: "2026-12-21T12:02:00Z", groups: [QuotaGroup(id: "claude", name: "Claude", buckets: [makeBucket(remainingPercent: 60)])])
            let macDsh = makeQuota(harnessId: "dsh", label: "DeepSeek", account: nil, fetchedAt: "2026-12-21T12:00:00Z", credits: QuotaCreditBalance(currency: "CNY", balance: 42.0))
            let predDsh = makeQuota(harnessId: "dsh", label: "DeepSeek", account: nil, fetchedAt: "2026-12-21T12:02:00Z", credits: QuotaCreditBalance(currency: "CNY", balance: 39.5))

            let byNode: [String: HarnessQuotasResp] = [
                mac.peerId: HarnessQuotasResp(peerId: mac.peerId, peerName: mac.name, fetchedAt: "2026-12-21T12:00:00Z", quotas: [macClaude, macDsh]),
                predator.peerId: HarnessQuotasResp(peerId: predator.peerId, peerName: predator.name, fetchedAt: "2026-12-21T12:02:00Z", quotas: [predClaude, predDsh]),
            ]
            let unaliased = aggregateQuotaAccounts(machines: [mac, predator], byNode: byNode, nodeErrors: [:], accountAliases: [:])
            expectEqual(unaliased.cards.count, 4, "unaliased claude & dsh stay separate across 2 hosts")
            expect(unaliased.cards.allSatisfy { $0.identityKind == .hostFallback && $0.unaliasedHostName != nil }, "unaliased cards carry subtle host sublabel")
            expectEqual(unaliased.aliasTargets.count, 4, "both claude and dsh on both hosts appear in aliasTargets")

            // 4. Same alias merges claude & dsh across hosts; case-insensitive alias match
            let aliases: [String: String] = [
                "mac-mini:claude": "Work Claude",
                "predator:claude": "work claude",
                "mac-mini:dsh": "Main DeepSeek",
                "predator:dsh": "Main DeepSeek",
            ]
            let aliased = aggregateQuotaAccounts(machines: [mac, predator], byNode: byNode, nodeErrors: [:], accountAliases: aliases)
            expectEqual(aliased.cards.count, 2, "matching aliases merge claude & dsh into 2 cards")
            if let claudeCard = aliased.cards.first(where: { $0.harnessId == "claude" }) {
                expectEqual(claudeCard.identityKind, .alias, "aliased claude identity is .alias")
                expectEqual(claudeCard.unaliasedHostName, nil, "aliased claude hides unaliased host sublabel")
                expectEqual(claudeCard.sourceHosts.count, 2, "aliased claude tracks 2 source hosts")
                expectEqual(claudeCard.groups.first?.buckets.first?.remainingPercent, 60, "newer aliased claude remaining wins")
            } else {
                expect(false, "expected merged claude card")
            }
            if let dshCard = aliased.cards.first(where: { $0.harnessId == "dsh" }) {
                expectEqual(dshCard.displayAccount, "Main DeepSeek", "aliased dsh shows alias")
                expectEqual(dshCard.credits?.balance, 39.5, "newer aliased dsh balance wins")
            } else {
                expect(false, "expected merged dsh card")
            }
        }

        // 5. Non-synthetic real quota ALWAYS beats newer syntheticReset=true quota & synthetic does not pollute history
        do {
            let synthClaude = makeQuota(
                harnessId: "claude",
                label: "Claude Code",
                fetchedAt: "2026-12-21T12:20:00Z",
                groups: [QuotaGroup(id: "claude", name: "Claude", buckets: [
                    makeBucket(id: "5h", remainingPercent: 100, resetAt: "", syntheticReset: true, history: nil)
                ])]
            )
            let realClaude = makeQuota(
                harnessId: "claude",
                label: "Claude Code",
                fetchedAt: "2026-12-21T12:05:00Z",
                groups: [QuotaGroup(id: "claude", name: "Claude", buckets: [
                    makeBucket(
                        id: "5h",
                        remainingPercent: 68,
                        resetAt: "2026-12-21T15:00:00Z",
                        syntheticReset: false,
                        history: [
                            QuotaHistoryPoint(ts: "2026-12-21T10:30:00Z", remainingPercent: 92),
                            QuotaHistoryPoint(ts: "2026-12-21T12:05:00Z", remainingPercent: 68),
                        ]
                    )
                ])]
            )
            let aliases = ["mac-mini:claude": "Team Claude", "predator:claude": "Team Claude"]
            let byNode: [String: HarnessQuotasResp] = [
                mac.peerId: HarnessQuotasResp(peerId: mac.peerId, peerName: mac.name, fetchedAt: "2026-12-21T12:20:00Z", quotas: [synthClaude]),
                predator.peerId: HarnessQuotasResp(peerId: predator.peerId, peerName: predator.name, fetchedAt: "2026-12-21T12:05:00Z", quotas: [realClaude]),
            ]
            let agg = aggregateQuotaAccounts(machines: [mac, predator], byNode: byNode, nodeErrors: [:], accountAliases: aliases)
            expectEqual(agg.cards.count, 1, "synthetic + real merge into 1 card")
            if let card = agg.cards.first, let bucket = card.groups.first?.buckets.first {
                expectEqual(card.primaryPeerId, predator.peerId, "real observation wins over newer syntheticReset")
                expectEqual(bucket.remainingPercent, 68, "real 68% beats synthetic 100%")
                expectEqual(bucket.syntheticReset, false, "winning bucket is non-synthetic")
                expectEqual(bucket.history?.count, 2, "real history preserved without synthetic pollution")
            } else {
                expect(false, "expected merged non-synthetic bucket")
            }
        }

        // 6. Partial issue on same account stays in-card; unowned engine error & nodeErrors collapse at bottom
        do {
            let okCodex = makeQuota(
                harnessId: "codex",
                label: "Codex",
                status: "ok",
                account: "bob@example.com",
                fetchedAt: "2026-12-21T12:00:00Z",
                groups: [QuotaGroup(id: "codex", name: "Codex", buckets: [makeBucket(remainingPercent: 55)])]
            )
            let errSameCodex = makeQuota(
                harnessId: "codex",
                label: "Codex",
                status: "error",
                account: "BOB@example.com",
                error: "rate limited",
                fetchedAt: "2026-12-21T12:01:00Z"
            )
            let unownedLoginAgy = makeQuota(
                harnessId: "agy",
                label: "Antigravity",
                status: "needs_login",
                account: nil,
                fetchedAt: "2026-12-21T12:01:00Z"
            )
            let byNode: [String: HarnessQuotasResp] = [
                mac.peerId: HarnessQuotasResp(peerId: mac.peerId, peerName: mac.name, fetchedAt: "2026-12-21T12:00:00Z", quotas: [okCodex]),
                predator.peerId: HarnessQuotasResp(peerId: predator.peerId, peerName: predator.name, fetchedAt: "2026-12-21T12:01:00Z", quotas: [errSameCodex, unownedLoginAgy]),
            ]
            let agg = aggregateQuotaAccounts(
                machines: [mac, predator, laptop],
                byNode: byNode,
                nodeErrors: [laptop.peerId: "connection refused"],
                accountAliases: [:]
            )
            expectEqual(agg.cards.count, 1, "1 live card for bob@example.com")
            if let card = agg.cards.first {
                expectEqual(card.partialIssues.count, 1, "same-account error attaches to card partialIssues")
                expectEqual(card.partialIssues.first?.peerId, predator.peerId, "partial issue cites failing host")
                expectEqual(card.partialIssues.first?.error, "rate limited", "partial issue carries error summary")
            }
            expectEqual(agg.collapsedIssues.count, 2, "unowned needs_login + nodeError collapse at bottom")
            expect(agg.collapsedIssues.contains(where: { $0.kind == .nodeError && $0.peerId == laptop.peerId && $0.error == "connection refused" }), "nodeError present in collapsedIssues")
            expect(agg.collapsedIssues.contains(where: { $0.kind == .needsLogin && $0.peerId == predator.peerId && $0.harnessId == "agy" }), "unowned needs_login present in collapsedIssues")
        }

        // 7. Secret tokens never dedup across hosts; resp.accountAliases fallback works when accountAliases == nil
        do {
            let secretIdA = resolveQuotaAccountIdentity(harnessId: "codex", peerId: "a", peerName: "A", rawAccount: "sk-not-an-email-secret", aliases: [:])
            let secretIdB = resolveQuotaAccountIdentity(harnessId: "codex", peerId: "b", peerName: "B", rawAccount: "sk-not-an-email-secret", aliases: [:])
            expect(secretIdA.dedupKey != secretIdB.dedupKey, "secret tokens never merge across hosts")
            expectEqual(secretIdA.kind, .hostFallback, "secret token falls back to host identity")

            let macClaude = makeQuota(harnessId: "claude", label: "Claude Code", fetchedAt: "2026-12-21T12:00:00Z", groups: [QuotaGroup(id: "claude", name: "Claude", buckets: [makeBucket(remainingPercent: 82)])])
            let predClaude = makeQuota(harnessId: "claude", label: "Claude Code", fetchedAt: "2026-12-21T12:05:00Z", groups: [QuotaGroup(id: "claude", name: "Claude", buckets: [makeBucket(remainingPercent: 77)])])
            let byNode: [String: HarnessQuotasResp] = [
                mac.peerId: HarnessQuotasResp(peerId: mac.peerId, peerName: mac.name, fetchedAt: "2026-12-21T12:00:00Z", quotas: [macClaude], accountAliases: ["mac-mini:claude": "Shared", "predator:claude": "Shared"]),
                predator.peerId: HarnessQuotasResp(peerId: predator.peerId, peerName: predator.name, fetchedAt: "2026-12-21T12:05:00Z", quotas: [predClaude]),
            ]
            let fromResp = aggregateQuotaAccounts(machines: [mac, predator], byNode: byNode, nodeErrors: [:], accountAliases: nil)
            expectEqual(fromResp.cards.count, 1, "resp.accountAliases used when explicit aliases nil")
            let cleared = aggregateQuotaAccounts(machines: [mac, predator], byNode: byNode, nodeErrors: [:], accountAliases: [:])
            expectEqual(cleared.cards.count, 2, "explicit empty aliases overrides resp.accountAliases immediately")
        }

        // 8. Claude email auto-dedup, host: alias prefix normalization, and AIza API key rejection
        do {
            let macClaude = makeQuota(harnessId: "claude", label: "Claude Code", account: "Dev@Example.COM", fetchedAt: "2027-01-02T10:00:00Z", groups: [QuotaGroup(id: "claude", name: "Claude", buckets: [makeBucket(remainingPercent: 80)])])
            let predClaude = makeQuota(harnessId: "claude", label: "Claude Code", account: "dev@example.com", fetchedAt: "2027-01-02T10:05:00Z", groups: [QuotaGroup(id: "claude", name: "Claude", buckets: [makeBucket(remainingPercent: 74)])])
            let otherClaude = makeQuota(harnessId: "claude", label: "Claude Code", account: "other@example.com", fetchedAt: "2027-01-02T10:06:00Z", groups: [QuotaGroup(id: "claude", name: "Claude", buckets: [makeBucket(remainingPercent: 95)])])
            let byNode: [String: HarnessQuotasResp] = [
                mac.peerId: HarnessQuotasResp(peerId: mac.peerId, peerName: mac.name, fetchedAt: "2027-01-02T10:00:00Z", quotas: [macClaude]),
                predator.peerId: HarnessQuotasResp(peerId: predator.peerId, peerName: predator.name, fetchedAt: "2027-01-02T10:05:00Z", quotas: [predClaude]),
                laptop.peerId: HarnessQuotasResp(peerId: laptop.peerId, peerName: laptop.name, fetchedAt: "2027-01-02T10:06:00Z", quotas: [otherClaude]),
            ]
            let agg = aggregateQuotaAccounts(machines: [mac, predator, laptop], byNode: byNode, nodeErrors: [:], accountAliases: [:])
            expectEqual(agg.cards.count, 2, "claude same email merges while different email stays separate")
            expectEqual(agg.aliasTargets.count, 0, "claude with email needs no manual alias target")

            let hostPrefixedAlias = lookupQuotaAccountAlias(peerId: "host:mac-mini", harnessId: "dsh", aliases: ["mac-mini:dsh": "Shared DS"])
            expectEqual(hostPrefixedAlias, "Shared DS", "host:-prefixed peerId matches bare alias key")
            let barePeerAlias = lookupQuotaAccountAlias(peerId: "mac-mini", harnessId: "dsh", aliases: ["host:mac-mini:dsh": "Shared DS"])
            expectEqual(barePeerAlias, "Shared DS", "bare peerId matches host:-prefixed alias key")

            let aizaId = resolveQuotaAccountIdentity(harnessId: "agy", peerId: "a", peerName: "A", rawAccount: "AIzaSyFakeSecret123", aliases: [:])
            expectEqual(aizaId.kind, .hostFallback, "Google AIza API key falls back to host identity")
            expectEqual(aizaId.displayAccount, nil, "Google AIza API key is never displayed")
        }

        print("QuotaAccountMergeTests: \(passed) passed, \(failed) failed")
        if failed > 0 { exit(1) }
    }
}
