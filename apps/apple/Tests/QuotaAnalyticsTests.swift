import Foundation

struct QuotaHistoryPoint: Codable, Hashable {
    var ts: String
    var remainingPercent: Double
}

func parseISO(_ raw: String?) -> Date? {
    guard let raw, !raw.isEmpty else { return nil }
    return ISO8601DateFormatter().date(from: raw)
}

@main
enum QuotaAnalyticsTests {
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

    static func main() {
        let now = parseISO("2026-12-21T07:40:00Z")!
        let weekSec: Double = 10080 * 60

        // 1. Exact V-dip reproduction: 0% -> 0% -> 100% -> 100% with omitted resetAt
        let dirtyHistory = [
            QuotaHistoryPoint(ts: "2026-12-18T13:05:12Z", remainingPercent: 0),
            QuotaHistoryPoint(ts: "2026-12-18T16:19:31Z", remainingPercent: 0),
            QuotaHistoryPoint(ts: "2026-12-19T04:20:53Z", remainingPercent: 100),
            QuotaHistoryPoint(ts: "2026-12-21T07:39:24Z", remainingPercent: 100),
        ]
        let idleCurve = computeQuotaCycleCurve(
            history: dirtyHistory,
            rem: 100,
            resetAt: nil,
            windowSec: weekSec,
            now: now
        )
        expect(abs(idleCurve.elapsedFrac - 0.02) < 1e-6, "idle 100% curve anchors at cycle start (0.02)")
        expect(idleCurve.cycleStart == now, "idle 100% curve cycleStart == now")
        expect(idleCurve.points.allSatisfy { $0.y == 100 }, "no V-dip: all points remain at 100%")

        // 2. Pre-cycle 0% point 2m before cycleStart is strictly dropped, not clamped to x=0.005
        let cycleStart = parseISO("2026-12-21T10:00:00Z")!
        let fiveHourSec: Double = 300 * 60
        let resetAt = cycleStart.addingTimeInterval(fiveHourSec)
        let midNow = cycleStart.addingTimeInterval(fiveHourSec * 0.5)
        let fmt = ISO8601DateFormatter()
        let activeHist = [
            QuotaHistoryPoint(ts: fmt.string(from: cycleStart.addingTimeInterval(-120)), remainingPercent: 0),
            QuotaHistoryPoint(ts: fmt.string(from: cycleStart.addingTimeInterval(3600)), remainingPercent: 92),
            QuotaHistoryPoint(ts: fmt.string(from: cycleStart.addingTimeInterval(7200)), remainingPercent: 84),
        ]
        let activeCurve = computeQuotaCycleCurve(
            history: activeHist,
            rem: 80,
            resetAt: resetAt,
            windowSec: fiveHourSec,
            now: midNow
        )
        expect(activeCurve.points.count == 4, "expected 4 in-cycle points (start, 20%, 40%, now)")
        expect(activeCurve.points.allSatisfy { $0.y >= 80 }, "pre-cycle 0% point excluded")
        for i in 1..<activeCurve.points.count {
            expect(activeCurve.points[i].y <= activeCurve.points[i - 1].y, "curve monotonically non-increasing")
        }

        print("QuotaAnalyticsTests: \(passed) passed, \(failed) failed")
        if failed > 0 { exit(1) }
    }
}
