import Foundation

@main
enum SecretFieldSpecTests {
    private static var passed = 0
    private static var failed = 0
    private static func expectEqual<T: Equatable>(_ actual: T, _ expected: T, _ label: String, file: StaticString = #file, line: UInt = #line) {
        if actual == expected { passed += 1 } else {
            failed += 1
            fputs("FAIL [\(label)] (\(file):\(line))\n  expected: \(expected)\n  actual:   \(actual)\n", stderr)
        }
    }
    private static func decode(_ json: String) -> SecretFieldSpec {
        try! JSONDecoder().decode(SecretFieldSpec.self, from: Data(json.utf8))
    }
    static func main() {
        expectEqual(decode(#"{"name":"email","label":"Email","kind":"email","required":true}"#).isMasked, false, "email omitted secret")
        expectEqual(decode(#"{"name":"email","label":"Email","kind":"email","secret":true,"required":true}"#).isMasked, false, "email legacy secret:true")
        expectEqual(decode(#"{"name":"user","label":"User","kind":"username","secret":true,"required":true}"#).isMasked, false, "username legacy secret:true")
        expectEqual(decode(#"{"name":"note","label":"Note","kind":"text","secret":true,"required":true}"#).isMasked, false, "text legacy secret:true")
        expectEqual(decode(#"{"name":"pw","label":"Password","kind":"password","required":true}"#).isMasked, true, "password omitted secret")
        expectEqual(decode(#"{"name":"otp","label":"OTP","kind":"otp","required":true}"#).isMasked, true, "otp omitted secret")
        expectEqual(decode(#"{"name":"tok","label":"Token","kind":"token","required":true}"#).isMasked, true, "token omitted secret")
        expectEqual(decode(#"{"name":"custom","label":"Custom","required":true}"#).isMasked, true, "unknown omitted secret")
        expectEqual(decode(#"{"name":"pw","label":"Password","kind":"password","secret":false,"required":true}"#).isMasked, false, "password explicit false")
        print("SecretFieldSpecTests: \(passed) passed, \(failed) failed")
        if failed > 0 { exit(1) }
    }
}
