import Foundation
#if canImport(AppKit)
import AppKit; typealias PlatformImage = NSImage
#elseif canImport(UIKit)
import UIKit; typealias PlatformImage = UIImage
#endif

@main
enum ClientUpdatePolicyTests {
    private static var failures = 0

    private static func expect(_ condition: Bool, _ message: String) {
        if !condition {
            fputs("FAIL: \(message)\n", stderr)
            failures += 1
        }
    }

    private static func expectEq<T: Equatable>(_ actual: T, _ expected: T, _ message: String) {
        if actual != expected {
            fputs("FAIL: \(message) — got \(actual), expected \(expected)\n", stderr)
            failures += 1
        }
    }

    private static func makeUpdateStatus(
        currentVersion: String = "0.3.79",
        latestVersion: String? = nil,
        latestTag: String? = nil,
        yanked: Bool? = nil,
        minClientVersion: String? = nil,
        hardGate: Bool? = nil
    ) -> UpdateStatus {
        let latest: UpdateReleaseInfo? = latestVersion.map { ver in
            UpdateReleaseInfo(
                version: ver,
                tag: latestTag ?? "v\(ver)",
                name: nil,
                url: "https://github.com/jarvisluk/Pebble-Bot/releases/tag/\(latestTag ?? "v\(ver)")",
                notes: nil,
                publishedAt: nil,
                prerelease: nil,
                build: nil,
                minClientVersion: minClientVersion,
                compat: (minClientVersion != nil || hardGate != nil)
                    ? UpdateCompatInfo(minClientVersion: minClientVersion, minHubVersion: nil, hardGate: hardGate)
                    : nil,
                rolloutPercent: nil,
                yanked: yanked
            )
        }
        return UpdateStatus(
            currentVersion: currentVersion,
            state: latest == nil ? "idle" : "available",
            hasUpdate: latest != nil,
            latest: latest,
            checkedAt: nil,
            error: nil,
            errorCode: nil,
            config: UpdateConfig(autoCheck: true, autoApply: true, autoFollowPeers: true, interval: "6h", channel: "stable", proxy: nil),
            selfUpdateSupported: false,
            selfUpdateReason: nil,
            installKind: nil,
            targetVersion: nil,
            sourcePeer: nil,
            localSource: nil,
            progress: nil,
            drain: nil,
            rolledBackFrom: nil,
            rollbackReason: nil
        )
    }

    private static func testDistributionChannelDetection() {
        expectEq(
            resolveAppleDistributionChannel(
                isMacOS: true,
                isSimulator: false,
                isDebug: false,
                hasEmbeddedMobileProvision: false,
                appTransactionEnvironment: .production,
                receiptLastPathComponent: "receipt"
            ),
            .macOS,
            "macOS always resolves to .macOS"
        )
        expectEq(
            resolveAppleDistributionChannel(
                isMacOS: false,
                isSimulator: true,
                isDebug: false,
                hasEmbeddedMobileProvision: false,
                appTransactionEnvironment: .production,
                receiptLastPathComponent: "receipt"
            ),
            .sideload,
            "simulator always resolves to .sideload"
        )
        expectEq(
            resolveAppleDistributionChannel(
                isMacOS: false,
                isSimulator: false,
                isDebug: true,
                hasEmbeddedMobileProvision: false,
                appTransactionEnvironment: .sandbox,
                receiptLastPathComponent: "sandboxReceipt"
            ),
            .sideload,
            "DEBUG build resolves to .sideload even with sandboxReceipt"
        )
        expectEq(
            resolveAppleDistributionChannel(
                isMacOS: false,
                isSimulator: false,
                isDebug: false,
                hasEmbeddedMobileProvision: true,
                appTransactionEnvironment: .sandbox,
                receiptLastPathComponent: "sandboxReceipt"
            ),
            .sideload,
            "embedded.mobileprovision resolves to .sideload before sandboxReceipt/AppTransaction"
        )
        expectEq(
            resolveAppleDistributionChannel(
                isMacOS: false,
                isSimulator: false,
                isDebug: false,
                hasEmbeddedMobileProvision: false,
                appTransactionEnvironment: .xcode,
                receiptLastPathComponent: "sandboxReceipt"
            ),
            .sideload,
            "StoreKit .xcode environment resolves to .sideload"
        )
        expectEq(
            resolveAppleDistributionChannel(
                isMacOS: false,
                isSimulator: false,
                isDebug: false,
                hasEmbeddedMobileProvision: false,
                appTransactionEnvironment: .sandbox,
                receiptLastPathComponent: "receipt"
            ),
            .testFlight,
            "StoreKit .sandbox environment resolves to .testFlight"
        )
        expectEq(
            resolveAppleDistributionChannel(
                isMacOS: false,
                isSimulator: false,
                isDebug: false,
                hasEmbeddedMobileProvision: false,
                appTransactionEnvironment: .production,
                receiptLastPathComponent: "sandboxReceipt"
            ),
            .appStore,
            "StoreKit .production environment resolves to .appStore"
        )
        expectEq(
            resolveAppleDistributionChannel(
                isMacOS: false,
                isSimulator: false,
                isDebug: false,
                hasEmbeddedMobileProvision: false,
                appTransactionEnvironment: nil,
                receiptLastPathComponent: "sandboxReceipt"
            ),
            .testFlight,
            "fallback sandboxReceipt without embedded.mobileprovision resolves to .testFlight"
        )
        expectEq(
            resolveAppleDistributionChannel(
                isMacOS: false,
                isSimulator: false,
                isDebug: false,
                hasEmbeddedMobileProvision: false,
                appTransactionEnvironment: nil,
                receiptLastPathComponent: "receipt"
            ),
            .appStore,
            "fallback production receipt without embedded.mobileprovision resolves to .appStore"
        )

        expectEq(
            platformClientUpdateAction(for: .appStore),
            ClientUpdateAction(url: platformAppStoreURL, buttonKey: "clientUpdateAppStoreBtn"),
            "App Store action links to App Store"
        )
        expectEq(
            platformClientUpdateAction(for: .macOS),
            ClientUpdateAction(url: platformGitHubReleasesURL, buttonKey: "clientUpdateDownloadBtn"),
            "macOS action links to GitHub Releases"
        )
        expectEq(platformClientUpdateAction(for: .testFlight), nil, "TestFlight has no App Store / external download action")
        expectEq(platformClientUpdateAction(for: .sideload), nil, "Sideload has no App Store action")
    }

    private static func testAppStoreLookupAndCache() async {
        let validJSON = Data(#"{"resultCount":1,"results":[{"version":"0.4.0"}]}"#.utf8)
        let emptyJSON = Data(#"{"resultCount":0,"results":[]}"#.utf8)
        let invalidJSON = Data("not-json".utf8)

        expectEq(AppStoreVersionLookup.parseLookupResponse(from: validJSON), .published("0.4.0"), "parse valid iTunes lookup")
        expectEq(AppStoreVersionLookup.parseLookupResponse(from: emptyJSON), .notPublished, "parse empty iTunes lookup")
        expectEq(AppStoreVersionLookup.parseLookupResponse(from: invalidJSON), .failed, "parse invalid iTunes lookup")

        let suiteName = "pebble.test.appstore.lookup.\(UUID().uuidString)"
        let defaults = UserDefaults(suiteName: suiteName)!
        defer { defaults.removePersistentDomain(forName: suiteName) }

        let t0 = Date(timeIntervalSince1970: 1_700_000_000)
        final class Counter: @unchecked Sendable { var calls = 0 }
        let counter = Counter()

        let first = await AppStoreVersionLookup.fetchPublishedVersion(
            defaults: defaults,
            now: t0,
            fetcher: { _ in
                counter.calls += 1
                return (validJSON, 200)
            }
        )
        expectEq(first, .published("0.4.0"), "first fetch returns published version")
        expectEq(counter.calls, 1, "first fetch calls network once")

        let withinTTL = t0.addingTimeInterval(3 * 3600)
        let second = await AppStoreVersionLookup.fetchPublishedVersion(
            defaults: defaults,
            now: withinTTL,
            fetcher: { _ in
                counter.calls += 1
                return (emptyJSON, 200)
            }
        )
        expectEq(second, .published("0.4.0"), "cached fetch within 6h returns cached version")
        expectEq(counter.calls, 1, "cached fetch skips network")

        let afterTTL = t0.addingTimeInterval(6 * 3600 + 1)
        let failed = await AppStoreVersionLookup.fetchPublishedVersion(
            defaults: defaults,
            now: afterTTL,
            fetcher: { _ in
                counter.calls += 1
                return (Data(), 503)
            }
        )
        expectEq(failed, .failed, "HTTP 503 returns .failed after TTL expiry")
        expectEq(counter.calls, 2, "expired cache calls network")

        let refreshed = await AppStoreVersionLookup.fetchPublishedVersion(
            defaults: defaults,
            now: afterTTL.addingTimeInterval(10),
            fetcher: { _ in
                counter.calls += 1
                return (emptyJSON, 200)
            }
        )
        expectEq(refreshed, .notPublished, "subsequent 200 empty response returns .notPublished")
        expectEq(counter.calls, 3, "failed fetch did not pollute cache")

        let cachedEmpty = await AppStoreVersionLookup.fetchPublishedVersion(
            defaults: defaults,
            now: afterTTL.addingTimeInterval(120),
            fetcher: { _ in
                counter.calls += 1
                return (validJSON, 200)
            }
        )
        expectEq(cachedEmpty, .notPublished, "notPublished result is cached within TTL")
        expectEq(counter.calls, 3, "notPublished cache hit skips network")
    }

    private static func testPolicyEvaluation() {
        let unpublishedHub = ServerInfo(
            protocolVersion: ClientProtocol.current,
            minClientProtocol: 1,
            minNodeProtocol: 1,
            version: "0.4.0",
            commit: "abc12345",
            hostId: "host-1",
            capabilities: nil
        )
        let olderRelease = makeUpdateStatus(currentVersion: "0.4.0", latestVersion: "0.3.70", latestTag: "v0.3.70")
        let newerRelease = makeUpdateStatus(currentVersion: "0.3.79", latestVersion: "0.4.0", latestTag: "v0.4.0")
        let yankedRelease = makeUpdateStatus(currentVersion: "0.3.79", latestVersion: "0.4.0", latestTag: "v0.4.0", yanked: true)
        let untaggedRelease = makeUpdateStatus(currentVersion: "0.3.79", latestVersion: "0.4.0", latestTag: "")
        let hardGatedRelease = makeUpdateStatus(currentVersion: "0.3.79", latestVersion: "0.5.0", latestTag: "v0.5.0", minClientVersion: "0.5.0", hardGate: true)

        // 1. App Store: unpublished Hub + unpublished on App Store -> MUST NOT show banner.
        let appStoreUnpublished = ClientUpdatePolicy.evaluate(
            channel: .appStore,
            currentVersion: "0.3.79",
            serverInfo: unpublishedHub,
            updateStatus: newerRelease,
            appStorePublishedVersion: "0.3.79"
        )
        expect(!appStoreUnpublished.showCompatBanner, "App Store does not show banner when storeVersion == currentVersion even if Hub and GitHub Release are newer")
        expectEq(appStoreUnpublished.clientUpdateTargetVersion, "", "App Store target version empty when store not ahead")

        let appStoreNotFound = ClientUpdatePolicy.evaluate(
            channel: .appStore,
            currentVersion: "0.3.79",
            serverInfo: unpublishedHub,
            updateStatus: newerRelease,
            appStorePublishedVersion: nil
        )
        expect(!appStoreNotFound.showCompatBanner, "App Store does not show banner when lookup has no published version")

        // 2. App Store: storeVersion > currentVersion -> show App Store banner with App Store action.
        let appStoreNewer = ClientUpdatePolicy.evaluate(
            channel: .appStore,
            currentVersion: "0.3.79",
            serverInfo: unpublishedHub,
            updateStatus: olderRelease,
            appStorePublishedVersion: "0.4.0"
        )
        expect(appStoreNewer.showCompatBanner, "App Store shows banner when storeVersion > currentVersion")
        expectEq(appStoreNewer.clientUpdateTargetVersion, "0.4.0", "App Store target version matches storeVersion")
        expectEq(appStoreNewer.bannerReason, .clientUpdateAvailable(version: "0.4.0"), "App Store banner reason")
        expectEq(appStoreNewer.action?.buttonKey, "clientUpdateAppStoreBtn", "App Store banner uses App Store button")

        // 2-part App Store version (e.g. "0.4" > "0.3.79")
        let appStoreTwoPart = ClientUpdatePolicy.evaluate(
            channel: .appStore,
            currentVersion: "0.3.79",
            serverInfo: nil,
            updateStatus: nil,
            appStorePublishedVersion: "0.4"
        )
        expect(appStoreTwoPart.showCompatBanner, "App Store supports 2-part version strings")

        // 3. TestFlight: unpublished Hub -> MUST NOT show banner.
        let tfUnpublished = ClientUpdatePolicy.evaluate(
            channel: .testFlight,
            currentVersion: "0.3.79",
            serverInfo: unpublishedHub,
            updateStatus: olderRelease,
            appStorePublishedVersion: "0.4.0"
        )
        expect(!tfUnpublished.showCompatBanner, "TestFlight ignores unpublished Hub serverInfo.version and App Store lookup")
        expectEq(tfUnpublished.action, nil, "TestFlight action is nil")

        // 4. TestFlight: published v* Release > currentVersion -> informational notice without App Store or external link.
        let tfPublished = ClientUpdatePolicy.evaluate(
            channel: .testFlight,
            currentVersion: "0.3.79",
            serverInfo: unpublishedHub,
            updateStatus: newerRelease,
            appStorePublishedVersion: nil
        )
        expect(tfPublished.showCompatBanner, "TestFlight shows notice when published v* Release > currentVersion")
        expectEq(tfPublished.clientUpdateTargetVersion, "0.4.0", "TestFlight target version comes from published v* Release")
        expectEq(tfPublished.action, nil, "TestFlight must not show App Store or external download action")

        let tfYanked = ClientUpdatePolicy.evaluate(
            channel: .testFlight,
            currentVersion: "0.3.79",
            serverInfo: unpublishedHub,
            updateStatus: yankedRelease,
            appStorePublishedVersion: nil
        )
        expect(!tfYanked.showCompatBanner, "TestFlight ignores yanked release")

        let tfUntagged = ClientUpdatePolicy.evaluate(
            channel: .testFlight,
            currentVersion: "0.3.79",
            serverInfo: unpublishedHub,
            updateStatus: untaggedRelease,
            appStorePublishedVersion: nil
        )
        expect(!tfUntagged.showCompatBanner, "TestFlight ignores non-v* untagged release")

        // 5. Sideload / Xcode debug: never shows regular update banner, only hard protocol/compat gate.
        let softProtoHub = ServerInfo(
            protocolVersion: ClientProtocol.current + 1,
            minClientProtocol: ClientProtocol.current,
            minNodeProtocol: 1,
            version: "0.4.0",
            commit: nil,
            hostId: "host-1",
            capabilities: nil
        )
        let sideloadSoft = ClientUpdatePolicy.evaluate(
            channel: .sideload,
            currentVersion: "0.3.79",
            serverInfo: softProtoHub,
            updateStatus: newerRelease,
            appStorePublishedVersion: "0.4.0"
        )
        expect(!sideloadSoft.showCompatBanner, "Sideload suppresses non-hard-gate update banners")
        expectEq(sideloadSoft.clientUpdateTargetVersion, "", "Sideload has no regular update target version")
        expectEq(sideloadSoft.action, nil, "Sideload has no App Store action")

        let hardProtoHub = ServerInfo(
            protocolVersion: ClientProtocol.current + 1,
            minClientProtocol: ClientProtocol.current + 1,
            minNodeProtocol: 1,
            version: "0.5.0",
            commit: nil,
            hostId: "host-1",
            capabilities: nil
        )
        let sideloadHardProto = ClientUpdatePolicy.evaluate(
            channel: .sideload,
            currentVersion: "0.3.79",
            serverInfo: hardProtoHub,
            updateStatus: nil,
            appStorePublishedVersion: nil
        )
        expect(sideloadHardProto.showCompatBanner, "Sideload preserves hard protocol incompatibility banner")
        expect(sideloadHardProto.isClientUpgradeRequired, "Sideload hard protocol sets isClientUpgradeRequired")
        expectEq(sideloadHardProto.action, nil, "Sideload hard protocol still does not link to App Store")

        let sideloadHardGate = ClientUpdatePolicy.evaluate(
            channel: .sideload,
            currentVersion: "0.3.79",
            serverInfo: unpublishedHub,
            updateStatus: hardGatedRelease,
            appStorePublishedVersion: nil
        )
        expect(sideloadHardGate.showCompatBanner, "Sideload preserves hard compat gate banner")
        expect(sideloadHardGate.isClientHardGatedByUpdate, "Sideload hard compat gate flag")

        // 6. macOS: ignores unpublished Hub serverInfo.version; uses published v* Release.
        let macUnpublished = ClientUpdatePolicy.evaluate(
            channel: .macOS,
            currentVersion: "0.3.79",
            serverInfo: unpublishedHub,
            updateStatus: olderRelease,
            appStorePublishedVersion: nil
        )
        expect(!macUnpublished.showCompatBanner, "macOS does not show banner for unpublished Hub serverInfo.version")
        expectEq(macUnpublished.clientUpdateTargetVersion, "", "macOS target version empty without newer published release")

        let macPublished = ClientUpdatePolicy.evaluate(
            channel: .macOS,
            currentVersion: "0.3.79",
            serverInfo: unpublishedHub,
            updateStatus: newerRelease,
            appStorePublishedVersion: nil
        )
        expect(macPublished.showCompatBanner, "macOS shows banner for newer published v* Release")
        expectEq(macPublished.clientUpdateTargetVersion, "0.4.0", "macOS target version matches published release")
        expectEq(macPublished.action?.buttonKey, "clientUpdateDownloadBtn", "macOS uses GitHub download button")

        let macDismissed = ClientUpdatePolicy.evaluate(
            channel: .macOS,
            currentVersion: "0.3.79",
            serverInfo: unpublishedHub,
            updateStatus: newerRelease,
            appStorePublishedVersion: nil,
            dismissedCompatClientVer: "0.4.0"
        )
        expect(!macDismissed.showCompatBanner, "Dismissed macOS regular update banner stays dismissed")
    }

    private static func testUpdateConfigDefaultsAndExplicitFalsePreservation() {
        let decoder = JSONDecoder()

        // Legacy payload without autoApply/autoFollowPeers defaults both to true.
        let legacyJSON = Data(#"{"autoCheck":true,"interval":"6h","channel":"stable"}"#.utf8)
        let legacy = try? decoder.decode(UpdateConfig.self, from: legacyJSON)
        expect(legacy != nil, "Decode legacy UpdateConfig without autoApply/autoFollowPeers")
        expectEq(legacy?.effectiveAutoApply, true, "Legacy UpdateConfig defaults effectiveAutoApply to true")
        expectEq(legacy?.effectiveAutoFollowPeers, true, "Legacy UpdateConfig defaults effectiveAutoFollowPeers to true")

        // Explicit false values are preserved.
        let explicitOffJSON = Data(#"{"autoCheck":false,"autoApply":false,"autoFollowPeers":false,"interval":"6h","channel":"stable"}"#.utf8)
        let explicitOff = try? decoder.decode(UpdateConfig.self, from: explicitOffJSON)
        expect(explicitOff != nil, "Decode UpdateConfig with explicit false")
        expectEq(explicitOff?.autoCheck, false, "Explicit autoCheck=false preserved")
        expectEq(explicitOff?.effectiveAutoApply, false, "Explicit autoApply=false preserved")
        expectEq(explicitOff?.effectiveAutoFollowPeers, false, "Explicit autoFollowPeers=false preserved")

        // Explicit true values remain true.
        let explicitOnJSON = Data(#"{"autoCheck":true,"autoApply":true,"autoFollowPeers":true,"interval":"1h","channel":"prerelease"}"#.utf8)
        let explicitOn = try? decoder.decode(UpdateConfig.self, from: explicitOnJSON)
        expect(explicitOn != nil, "Decode UpdateConfig with explicit true")
        expectEq(explicitOn?.effectiveAutoApply, true, "Explicit autoApply=true preserved")
        expectEq(explicitOn?.effectiveAutoFollowPeers, true, "Explicit autoFollowPeers=true preserved")
    }

    static func main() async {
        testDistributionChannelDetection()
        await testAppStoreLookupAndCache()
        testPolicyEvaluation()
        testUpdateConfigDefaultsAndExplicitFalsePreservation()
        if failures > 0 {
            fputs("FAILED \(failures) checks\n", stderr)
            exit(1)
        }
        print("OK: ClientUpdatePolicyTests passed")
    }
}
