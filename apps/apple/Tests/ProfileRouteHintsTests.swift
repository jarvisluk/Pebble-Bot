import Foundation

@main
enum ProfileRouteHintsTests {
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

    private static func expectTrue(_ cond: Bool, _ label: String, file: StaticString = #file, line: UInt = #line) {
        expectEqual(cond, true, label, file: file, line: line)
    }

    private static func expectFalse(_ cond: Bool, _ label: String, file: StaticString = #file, line: UInt = #line) {
        expectEqual(cond, false, label, file: file, line: line)
    }

    static func main() {
        testLazyMigrationDemoteInvalidateLRUAndTTL()
        testPromoteWithin30sClearsDemotionAndSaveDirectPreservesMeshLinks()
        print("ProfileRouteHintsTests: \(passed) passed, \(failed) failed")
        if failed > 0 { exit(1) }
    }

    private static func testPromoteWithin30sClearsDemotionAndSaveDirectPreservesMeshLinks() {
        let suiteName = "pebble.test.routeHints.regressions.\(UUID().uuidString)"
        guard let defaults = UserDefaults(suiteName: suiteName) else {
            failed += 1
            fputs("FAIL: could not create UserDefaults suite\n", stderr)
            return
        }
        defer { defaults.removePersistentDomain(forName: suiteName) }

        let now: TimeInterval = 1_700_000_000
        let store = ProfileRouteHintsStore(userDefaults: defaults, maxProfiles: 4)
        let linkA = "pebble://mesh/peera@192.168.1.10:4433"
        let linkB = "pebble://mesh/peerb@192.168.1.11:4433"
        let linkDirect = "pebble://mesh/peerc@192.168.1.12:4433"

        // Seed two mesh links (linkA is already first).
        store.saveMeshHints(profileId: "p1", links: [linkA, linkB], directMeshLink: nil, now: now)
        // Demote peera, then immediately promote linkA within 30s even though linkA is already first in meshEntryLinks.
        store.demotePeer(profileId: "p1", peerId: "peera", cooldownSec: 120, now: now + 1)
        expectEqual(store.orderedMeshLinks(profileId: "p1", now: now + 2).first, linkB, "demoted first peer moves behind peerb")
        store.promoteMeshLink(profileId: "p1", matchedLink: linkA, now: now + 3)
        let reloaded = ProfileRouteHintsStore(userDefaults: defaults, maxProfiles: 4)
        expectEqual(reloaded.load(profileId: "p1", now: now + 4)?.demotedPeers.isEmpty, true, "promoteMeshLink within 30s persists cleared demotedPeers")
        expectEqual(reloaded.orderedMeshLinks(profileId: "p1", now: now + 4).first, linkA, "promoted peer returns to front after reload")

        // saveMeshHints(links: nil, directMeshLink: ...) must preserve existing multi-host meshEntryLinks.
        reloaded.saveMeshHints(profileId: "p1", links: nil, directMeshLink: linkDirect, now: now + 5)
        let afterDirect = reloaded.load(profileId: "p1", now: now + 6)
        expectEqual(afterDirect?.directMeshLink, linkDirect, "directMeshLink updated")
        expectEqual(afterDirect?.meshEntryLinks, [linkA, linkB], "saveMeshHints(links: nil) preserves existing meshEntryLinks")

        // When no meshEntryLinks exist yet, directMeshLink still seeds meshEntryLinks.
        reloaded.saveMeshHints(profileId: "p2", links: nil, directMeshLink: linkDirect, now: now + 7)
        let seeded = reloaded.load(profileId: "p2", now: now + 8)
        expectEqual(seeded?.meshEntryLinks, [linkDirect], "empty meshEntryLinks falls back to [directMeshLink]")
    }

    private static func testLazyMigrationDemoteInvalidateLRUAndTTL() {
        let suiteName = "pebble.test.routeHints.\(UUID().uuidString)"
        guard let defaults = UserDefaults(suiteName: suiteName) else {
            failed += 1
            fputs("FAIL: could not create UserDefaults suite\n", stderr)
            return
        }
        defer { defaults.removePersistentDomain(forName: suiteName) }

        let now: TimeInterval = 1_700_000_000
        let legacyKey = "profile:p1|pebble://mesh/peera"
        let legacyWinners = [legacyKey: PebbleCachedEndpointRoute(endpoint: "http://192.168.1.10:3789", isStandby: false, isTunnel: false, savedAt: now)]
        defaults.set(try? JSONEncoder().encode(legacyWinners), forKey: ProfileRouteHintsStore.legacyWinnersKeyV1)
        defaults.set(
            [legacyKey: ["links": ["pebble://mesh/peera@192.168.1.10:4433", "pebble://mesh/peerb@192.168.1.11:4433"], "savedAt": now]],
            forKey: ProfileRouteHintsStore.legacyMeshEntryHintsKeyV1
        )
        defaults.set(
            ["pebble://mesh/peera": ["link": "pebble://mesh/peera@192.168.1.10:4433", "savedAt": now]],
            forKey: ProfileRouteHintsStore.legacyDirectMeshHintsKeyV1
        )

        let store = ProfileRouteHintsStore(userDefaults: defaults, maxProfiles: 2)
        let migrated = store.load(profileId: "p1", legacyHintKey: legacyKey, legacyDirectKey: "pebble://mesh/peera", now: now)
        expectTrue(migrated != nil, "v1 hints lazily migrate to v2")
        expectEqual(migrated?.winner?.endpoint, "http://192.168.1.10:3789", "migrated winner endpoint")
        expectEqual(migrated?.meshEntryLinks.count, 2, "migrated meshEntryLinks count")

        store.demotePeer(profileId: "p1", peerId: "peera", cooldownSec: 120, now: now + 1)
        let ordered = store.orderedMeshLinks(profileId: "p1", now: now + 2)
        expectEqual(ordered.first, "pebble://mesh/peerb@192.168.1.11:4433", "demoted peer moves to back")

        store.promoteMeshLink(profileId: "p1", matchedLink: "pebble://mesh/peera@192.168.1.10:4433", now: now + 3)
        let afterPromote = store.orderedMeshLinks(profileId: "p1", now: now + 4)
        expectEqual(afterPromote.first, "pebble://mesh/peera@192.168.1.10:4433", "promoted peer clears demotion and moves to front")

        store.invalidateWinner(profileId: "p1", now: now + 5)
        let afterInv = store.load(profileId: "p1", now: now + 6)
        expectTrue(afterInv?.winner == nil, "invalidateWinner clears winner")
        expectEqual(afterInv?.meshEntryLinks.count, 2, "invalidateWinner preserves meshEntryLinks")

        // LRU cap evicts oldest profile
        store.recordWinner(profileId: "p2", endpoint: "http://192.168.1.20:3789", isStandby: false, isTunnel: false, now: now + 10)
        store.recordWinner(profileId: "p3", endpoint: "http://192.168.1.30:3789", isStandby: false, isTunnel: false, now: now + 20)
        expectTrue(store.load(profileId: "p1", now: now + 21) == nil, "LRU cap evicts oldest profile p1")
        expectTrue(store.load(profileId: "p2", now: now + 21) != nil, "p2 retained")
        expectTrue(store.load(profileId: "p3", now: now + 21) != nil, "p3 retained")

        // TTL expiry (>24h)
        expectTrue(store.load(profileId: "p2", now: now + ProfileRouteHintsStore.defaultTTL + 100) == nil, "TTL expires record after 24h")
    }
}
