import Foundation

@main
enum ApprovalExpiryTests {
    private static var passed = 0
    private static var failed = 0

    private static func expectEqual<T: Equatable>(
        _ actual: T,
        _ expected: T,
        _ label: String,
        file: StaticString = #file,
        line: UInt = #line
    ) {
        if actual == expected {
            passed += 1
        } else {
            failed += 1
            fputs("FAIL [\(label)] (\(file):\(line))\n  expected: \(expected)\n  actual:   \(actual)\n", stderr)
        }
    }

    private static func expectTrue(
        _ condition: Bool,
        _ label: String,
        file: StaticString = #file,
        line: UInt = #line
    ) {
        expectEqual(condition, true, label, file: file, line: line)
    }

    private static func translateStub(_ key: String, _ args: [String: Any]) -> String {
        switch key {
        case "approvalExpired":
            return "Expired"
        case "approvalExpiresInSec":
            return "Valid for \(args["sec"] ?? "")s"
        case "approvalExpiresInMin":
            return "Valid for \(args["min"] ?? "")m"
        default:
            return key
        }
    }

    static func main() {
        // 1. parseDate
        let frac = ApprovalExpiryLogic.parseDate("2027-01-02T12:34:56.789Z")
        let plain = ApprovalExpiryLogic.parseDate("2027-01-02T12:34:56Z")
        let padded = ApprovalExpiryLogic.parseDate("  2027-01-02T20:34:56+08:00 \n")
        expectTrue(frac != nil, "parses ISO8601 with fractional seconds")
        expectTrue(plain != nil, "parses ISO8601 without fractional seconds")
        expectTrue(padded != nil, "trims whitespace and parses timezone offset")
        if let plain, let padded {
            expectEqual(Int(plain.timeIntervalSince1970), Int(padded.timeIntervalSince1970), "offset equals UTC")
        }
        if let frac, let plain {
            expectEqual(Int(round((frac.timeIntervalSince(plain)) * 1000)), 789, "preserves fractional seconds")
        }
        expectEqual(ApprovalExpiryLogic.parseDate(nil), nil, "nil string parses to nil")
        expectEqual(ApprovalExpiryLogic.parseDate(""), nil, "empty string parses to nil")
        expectEqual(ApprovalExpiryLogic.parseDate("   \n"), nil, "blank string parses to nil")
        expectEqual(ApprovalExpiryLogic.parseDate("not-a-date"), nil, "invalid string parses to nil")

        // 2. format
        let base = Date(timeIntervalSince1970: 1_798_880_000)
        expectEqual(ApprovalExpiryLogic.format(expiresDate: nil, now: base, translate: translateStub)?.text, nil, "nil date formats to nil")

        let overMin = ApprovalExpiryLogic.format(expiresDate: base.addingTimeInterval(125), now: base, translate: translateStub)
        expectEqual(overMin?.text, "Valid for 3m", "125s remaining rounds up to 3m")
        expectEqual(overMin?.expired, false, "125s remaining not expired")

        let exactMin = ApprovalExpiryLogic.format(expiresDate: base.addingTimeInterval(60), now: base, translate: translateStub)
        expectEqual(exactMin?.text, "Valid for 1m", "60s remaining formats as 1m")
        expectEqual(exactMin?.expired, false, "60s remaining not expired")

        let underMin = ApprovalExpiryLogic.format(expiresDate: base.addingTimeInterval(45.2), now: base, translate: translateStub)
        expectEqual(underMin?.text, "Valid for 46s", "45.2s remaining rounds up to 46s")
        expectEqual(underMin?.expired, false, "45.2s remaining not expired")

        let subSec = ApprovalExpiryLogic.format(expiresDate: base.addingTimeInterval(0.2), now: base, translate: translateStub)
        expectEqual(subSec?.text, "Valid for 1s", "0.2s remaining clamps to at least 1s")
        expectEqual(subSec?.expired, false, "0.2s remaining not expired")

        let exactZero = ApprovalExpiryLogic.format(expiresDate: base, now: base, translate: translateStub)
        expectEqual(exactZero?.text, "Expired", "0s remaining is expired")
        expectEqual(exactZero?.expired, true, "0s remaining sets expired flag")

        let past = ApprovalExpiryLogic.format(expiresDate: base.addingTimeInterval(-30), now: base, translate: translateStub)
        expectEqual(past?.text, "Expired", "past date is expired")
        expectEqual(past?.expired, true, "past date sets expired flag")

        // 3. shouldRefresh energy & expiry gate
        let future = base.addingTimeInterval(40)
        expectEqual(ApprovalExpiryLogic.shouldRefresh(expiresDate: future, now: base, energyTierIsSuspended: false), true, "refreshes when active and unexpired")
        expectEqual(ApprovalExpiryLogic.shouldRefresh(expiresDate: future, now: base, energyTierIsSuspended: true), false, "stops refreshing when energy tier suspended")
        expectEqual(ApprovalExpiryLogic.shouldRefresh(expiresDate: base, now: base, energyTierIsSuspended: false), false, "stops refreshing at expiry boundary")
        expectEqual(ApprovalExpiryLogic.shouldRefresh(expiresDate: base.addingTimeInterval(-1), now: base, energyTierIsSuspended: false), false, "stops refreshing after expiry")
        expectEqual(ApprovalExpiryLogic.shouldRefresh(expiresDate: nil, now: base, energyTierIsSuspended: false), false, "does not refresh when expiresDate is nil")

        // 4. nextScheduleDate bounded sequence
        let t1 = ApprovalExpiryLogic.nextScheduleDate(after: base, expiresDate: future, interval: 15)
        expectEqual(t1, base.addingTimeInterval(15), "first tick steps by 15s")
        let t2 = ApprovalExpiryLogic.nextScheduleDate(after: t1!, expiresDate: future, interval: 15)
        expectEqual(t2, base.addingTimeInterval(30), "second tick steps to 30s")
        let t3 = ApprovalExpiryLogic.nextScheduleDate(after: t2!, expiresDate: future, interval: 15)
        expectEqual(t3, future, "final tick clamps exactly to expiresDate")
        let t4 = ApprovalExpiryLogic.nextScheduleDate(after: t3!, expiresDate: future, interval: 15)
        expectEqual(t4, nil, "schedule terminates after expiresDate")

        print("ApprovalExpiryTests: \(passed) passed, \(failed) failed")
        if failed > 0 { exit(1) }
    }
}
