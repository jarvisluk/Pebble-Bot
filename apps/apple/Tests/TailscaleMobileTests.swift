import Foundation

@main
enum TailscaleMobileTests {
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

    private static func isValidDNSLabel(_ label: String) -> Bool {
        guard !label.isEmpty, label.count <= 63 else { return false }
        guard !label.hasPrefix("-"), !label.hasSuffix("-"), !label.contains("--") else { return false }
        guard label != "localhost", !label.hasSuffix("-localhost") else { return false }
        return label.unicodeScalars.allSatisfy { s in
            let v = s.value
            return (v >= 0x61 && v <= 0x7A) || (v >= 0x30 && v <= 0x39) || v == 0x2D
        }
    }

    private static func testGenericDeviceNamesMapToHardwareModel() {
        expectEq(
            TailscaleMobileHostname.build(deviceName: "iPhone", machineIdentifier: "iPhone18,4", isPad: false),
            "pebble-iphone-air",
            "generic iPhone + iPhone18,4 -> pebble-iphone-air"
        )
        expectEq(
            TailscaleMobileHostname.build(deviceName: "iPhone", machineIdentifier: "iPhone17,1", isPad: false),
            "pebble-iphone-16-pro",
            "generic iPhone + iPhone17,1 -> pebble-iphone-16-pro"
        )
        expectEq(
            TailscaleMobileHostname.build(deviceName: "iPad", machineIdentifier: "iPad17,1", isPad: true),
            "pebble-ipad-pro-11",
            "generic iPad + iPad17,1 -> pebble-ipad-pro-11"
        )
        expectEq(
            TailscaleMobileHostname.build(deviceName: "iPad", machineIdentifier: "iPad16,3", isPad: true),
            "pebble-ipad-pro-11",
            "generic iPad + iPad16,3 -> pebble-ipad-pro-11"
        )
        expectEq(
            TailscaleMobileHostname.build(deviceName: "iPhone", machineIdentifier: "iPhone20,1", isPad: false),
            "pebble-iphone20-1",
            "unknown machine id uses sanitized utsname.machine slug"
        )
        expectEq(
            TailscaleMobileHostname.build(deviceName: "iPhone", machineIdentifier: "arm64", isPad: false),
            "pebble-iphone",
            "generic simulator arch falls back to iphone"
        )
        expectEq(
            TailscaleMobileHostname.build(deviceName: "iPad", machineIdentifier: "x86_64", isPad: true),
            "pebble-ipad",
            "generic simulator arch on iPad falls back to ipad"
        )
    }

    private static func testCustomNamesAndNonASCII() {
        expectEq(
            TailscaleMobileHostname.build(deviceName: "Junrong's iPhone", machineIdentifier: "iPhone18,4", isPad: false),
            "pebble-junrong-iphone",
            "English possessive name normalized cleanly"
        )
        expectEq(
            TailscaleMobileHostname.build(deviceName: "Junrong\u{2019}s iPad Pro", machineIdentifier: "iPad17,1", isPad: true),
            "pebble-junrong-ipad-pro",
            "curly apostrophe possessive normalized cleanly"
        )
        expectEq(
            TailscaleMobileHostname.build(deviceName: "Pebble iPhone", machineIdentifier: "iPhone18,4", isPad: false),
            "pebble-iphone",
            "existing pebble prefix is not duplicated"
        )

        // Chinese user device name -> transliterated ASCII or readable model + deterministic hash, never empty/localhost.
        let zhName = TailscaleMobileHostname.build(deviceName: "骏荣的 iPhone", machineIdentifier: "iPhone18,4", isPad: false) // i18n:allow-cjk
        expect(isValidDNSLabel(zhName), "Chinese device name must yield valid DNS label: \(zhName)")
        expect(zhName.hasPrefix("pebble-"), "Chinese device name must start with pebble-: \(zhName)")
        expectEq(
            zhName,
            TailscaleMobileHostname.build(deviceName: "骏荣的 iPhone", machineIdentifier: "iPhone18,4", isPad: false), // i18n:allow-cjk
            "Chinese device name must be deterministic"
        )

        // Emoji-only custom name -> readable model slug + deterministic 4-char hex suffix.
        let emojiA = TailscaleMobileHostname.build(deviceName: "📱✨", machineIdentifier: "iPhone18,4", isPad: false)
        let emojiB = TailscaleMobileHostname.build(deviceName: "🔥🚀", machineIdentifier: "iPhone18,4", isPad: false)
        expect(isValidDNSLabel(emojiA), "emoji-only name must yield valid DNS label: \(emojiA)")
        expect(emojiA.hasPrefix("pebble-iphone-air-"), "emoji-only name must keep readable model slug + hash: \(emojiA)")
        expectEq(emojiA, TailscaleMobileHostname.build(deviceName: "📱✨", machineIdentifier: "iPhone18,4", isPad: false), "emoji hash must be deterministic")
        expect(emojiA != emojiB, "distinct emoji names must produce distinct suffixes: \(emojiA) vs \(emojiB)")
    }

    private static func testLocalhostBlockedAndLengthCapped() {
        for bad in ["localhost", "LOCALHOST", "localhost.localdomain", "pebble-mobile-localhost", "  ", "!!!"] {
            let got = TailscaleMobileHostname.build(deviceName: bad, machineIdentifier: "iPhone18,4", isPad: false)
            expectEq(got, "pebble-iphone-air", "placeholder \(bad) must fall back to hardware model, not localhost")
            expect(!got.contains("localhost"), "output must never contain localhost: \(got)")
        }

        let special = TailscaleMobileHostname.build(deviceName: "  My___Work!!Phone---01.local  ", machineIdentifier: "iPhone17,1", isPad: false)
        expectEq(special, "pebble-my-work-phone-01", "special chars and repeated dashes collapsed")

        let overlong = TailscaleMobileHostname.build(
            deviceName: String(repeating: "very-long-device-name-", count: 6),
            machineIdentifier: "iPhone18,4",
            isPad: false
        )
        expect(isValidDNSLabel(overlong), "overlong name must be truncated cleanly: \(overlong) (len=\(overlong.count))")
        expect(overlong.count <= 63, "overlong hostname must be <= 63 chars")

        expectEq(
            TailscaleMobileHostname.normalizeExplicit("pebble-mobile-localhost"),
            "pebble-mobile",
            "normalizeExplicit rejects pebble-mobile-localhost"
        )
        expectEq(
            TailscaleMobileHostname.normalizeExplicit("  Pebble__iPhone--16  "),
            "pebble-iphone-16",
            "normalizeExplicit sanitizes valid custom hostname"
        )
    }

    @MainActor
    private static func testAuthBrowserCoordinatorLifecycle() {
        var presented: [URL] = []
        var dismissCount = 0
        let coord = TailscaleAuthBrowserCoordinator(
            presentHandler: { presented.append($0) },
            dismissHandler: { dismissCount += 1 }
        )
        let url1 = URL(string: "https://login.tailscale.com/a/abc123")!
        let url2 = URL(string: "https://login.tailscale.com/a/def456")!

        // 1. needs_login presents in-app browser once; duplicate poll does not re-present.
        coord.handleStatusUpdate(state: "needs_login", authURL: url1, allowAutoPresent: true)
        expectEq(presented, [url1], "first needs_login opens in-app Safari")
        expect(coord.isPresented, "coordinator tracks active presentation")
        coord.handleStatusUpdate(state: "needs_login", authURL: url1, allowAutoPresent: true)
        expectEq(presented.count, 1, "repeated poll with same URL must not re-present")

        // 2. Manual dismiss prevents polling from force-reopening the same URL.
        coord.didDismissManually()
        expect(!coord.isPresented, "manual dismiss clears active presentation")
        coord.handleStatusUpdate(state: "needs_login", authURL: url1, allowAutoPresent: true)
        expectEq(presented.count, 1, "poll after manual dismiss must not force-reopen same URL")

        // 3. Explicit user tap on Open Login re-presents cleanly.
        coord.openManually(url1)
        expectEq(presented, [url1, url1], "manual open re-presents login URL")
        expect(coord.isPresented, "manual open marks browser presented")

        // 4. Backend transitions to running -> automatically dismisses in-app browser.
        coord.handleStatusUpdate(state: "running", authURL: nil, allowAutoPresent: false)
        expectEq(dismissCount, 1, "running state auto-dismisses presented browser")
        expect(!coord.isPresented, "running state clears activeURL")

        // 5. Second running status is idempotent (no double dismiss).
        coord.handleStatusUpdate(state: "running", authURL: nil, allowAutoPresent: false)
        expectEq(dismissCount, 1, "second running poll does not double-dismiss")

        // 6. New login session with updated authURL presents new URL; disabled/reset auto-dismisses.
        coord.handleStatusUpdate(state: "needs_login", authURL: url1, allowAutoPresent: true)
        coord.handleStatusUpdate(state: "needs_login", authURL: url2, allowAutoPresent: true)
        expectEq(presented.last, url2, "changed authURL presents new URL")
        coord.reset()
        expectEq(dismissCount, 2, "reset dismisses presented browser")
        expect(!coord.isPresented, "reset clears presented state")
    }

    static func main() async {
        testGenericDeviceNamesMapToHardwareModel()
        testCustomNamesAndNonASCII()
        testLocalhostBlockedAndLengthCapped()
        await testAuthBrowserCoordinatorLifecycle()
        if failures > 0 {
            fputs("TailscaleMobileTests: \(failures) failure(s)\n", stderr)
            exit(1)
        }
        print("TailscaleMobileTests: all assertions passed")
    }
}
