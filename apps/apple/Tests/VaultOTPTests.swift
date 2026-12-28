import Foundation
#if canImport(AppKit)
import AppKit
typealias PlatformImage = NSImage
#elseif canImport(UIKit)
import UIKit
typealias PlatformImage = UIImage
#endif

@main
enum VaultOTPTests {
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

    private static func expectNil<T>(_ actual: T?, _ label: String, file: StaticString = #file, line: UInt = #line) {
        if actual == nil {
            passed += 1
        } else {
            failed += 1
            fputs("FAIL [\(label)] (\(file):\(line))\n  expected: nil\n  actual:   \(String(describing: actual))\n", stderr)
        }
    }

    private static func decode<T: Decodable>(_ type: T.Type, _ json: String, _ label: String) -> T? {
        do {
            let value = try JSONDecoder().decode(T.self, from: Data(json.utf8))
            passed += 1
            return value
        } catch {
            failed += 1
            fputs("FAIL [\(label)] decode error: \(error)\n", stderr)
            return nil
        }
    }

    static func main() {
        do {
            let req = VaultOTPRequest(itemId: "vlt_hotp", advanceCounter: true)
            let data = try JSONEncoder().encode(req)
            let obj = try JSONSerialization.jsonObject(with: data) as? [String: Any]
            expectEqual(obj?["itemId"] as? String, "vlt_hotp", "request itemId")
            expectEqual(obj?["advanceCounter"] as? Bool, true, "request advanceCounter")
        } catch {
            failed += 1
            fputs("FAIL [encode VaultOTPRequest]: \(error)\n", stderr)
        }

        if let totpRes = decode(
            VaultOTPResult.self,
            """
            {
              "itemId": "vlt_totp",
              "title": "GitHub",
              "otpType": "totp",
              "code": "654321",
              "nextCode": "112233",
              "remainingSec": 29,
              "period": 30,
              "recoveryCodesCount": 3
            }
            """,
            "decode TOTP result"
        ),
           let initialTotp = decode(
               VaultRevealedItem.self,
               """
               {
                 "item": {
                   "id": "vlt_totp",
                   "kind": "website_login",
                   "title": "GitHub",
                   "autoApprove": true,
                   "hasTotp": true,
                   "hasNote": false,
                   "otpType": "totp"
                 },
                 "secret": {},
                 "totpCode": "123456",
                 "totpRemainingSec": 1,
                 "otpType": "totp"
               }
               """,
               "decode initial TOTP revealed item"
           ) {
            expect(initialTotp.isTimeBasedOtp, "initial TOTP is time-based")
            expect(!initialTotp.isHotp, "initial TOTP is not HOTP")
            let refreshed = initialTotp.applyingOTPResult(totpRes, advancedCounter: false)
            expectEqual(refreshed.totpCode, "654321", "refreshed TOTP code")
            expectEqual(refreshed.totpNextCode, "112233", "refreshed TOTP nextCode")
            expectEqual(refreshed.totpRemainingSec, 29, "refreshed TOTP remainingSec")
            expectEqual(refreshed.resolvedOtpPeriod, 30, "refreshed TOTP period")
        }

        let anchor = VaultOTPCountdownAnchor(initialRemainingSec: 10, period: 30, fetchedAtSeconds: 100.0)
        expectEqual(anchor.remainingSeconds(at: 100.0), 10, "initial remaining")
        expect(!anchor.needsRefresh(at: 109.9), "not expired at 109.9")
        expectEqual(anchor.remainingSeconds(at: 109.9), 1, "1s remaining at 109.9")
        expectEqual(anchor.remainingSeconds(at: 110.0), 0, "0s remaining at 110.0")
        expect(anchor.needsRefresh(at: 110.0), "needsRefresh at expiry")
        expectEqual(anchor.remainingSeconds(at: 90.0), 0, "clock rollback triggers 0s")
        expect(anchor.needsRefresh(at: 90.0), "clock rollback triggers refresh")

        let backedOff = VaultOTPCountdownAnchor(initialRemainingSec: 0, period: 30, fetchedAtSeconds: 110.0, retryAfterSeconds: 112.0)
        expect(!backedOff.needsRefresh(at: 111.0), "respects retry backoff")
        expect(backedOff.needsRefresh(at: 112.0), "retries after backoff")

        if let initialHotp = decode(
            VaultRevealedItem.self,
            """
            {
              "item": {
                "id": "vlt_hotp",
                "kind": "website_login",
                "title": "Corp VPN",
                "autoApprove": true,
                "hasTotp": true,
                "hasNote": false,
                "otpType": "hotp",
                "otpCounter": 0
              },
              "secret": { "otpType": "hotp", "otpCounter": 0 },
              "totpCode": "755224",
              "otpType": "hotp"
            }
            """,
            "decode initial HOTP revealed item"
        ),
           let hotpAdvanceRes = decode(
               VaultOTPResult.self,
               """
               {
                 "itemId": "vlt_hotp",
                 "title": "Corp VPN",
                 "otpType": "hotp",
                 "code": "755224",
                 "nextCode": "287082",
                 "counter": 0,
                 "recoveryCodesCount": 0
               }
               """,
               "decode HOTP advance result"
           ) {
            expect(initialHotp.isHotp, "HOTP detected")
            expect(!initialHotp.isTimeBasedOtp, "HOTP is not time-based")
            expectEqual(initialHotp.resolvedOtpCounter, 0, "initial HOTP counter")

            let advanced = initialHotp.applyingOTPResult(hotpAdvanceRes, advancedCounter: true)
            expectEqual(advanced.totpCode, "287082", "advanced HOTP shows nextCode")
            expectNil(advanced.totpNextCode, "advanced HOTP clears nextCode")
            expectNil(advanced.totpRemainingSec, "advanced HOTP clears remainingSec")
            expectEqual(advanced.resolvedOtpCounter, 1, "advanced HOTP counter incremented")
            expectEqual(advanced.item.otpCounter, 1, "advanced item counter incremented")
            expectEqual(advanced.secret.otpCounter, 1, "advanced secret counter incremented")

            let fallback = VaultOTPResult(itemId: "vlt_hotp", title: "Corp VPN", otpType: "hotp", code: "359152", nextCode: nil, remainingSec: nil, period: nil, counter: 2, recoveryCodesCount: 0)
            let advancedFallback = advanced.applyingOTPResult(fallback, advancedCounter: true)
            expectEqual(advancedFallback.totpCode, "359152", "fallback HOTP code")
            expectEqual(advancedFallback.resolvedOtpCounter, 2, "fallback HOTP counter")
        }

        if failed > 0 {
            fputs("VaultOTPTests FAILED: \(passed) passed, \(failed) failed\n", stderr)
            exit(1)
        }
        print("VaultOTPTests PASSED: \(passed) assertions")
    }
}
