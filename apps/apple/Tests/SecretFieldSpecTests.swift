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
    private static func decodeReq(_ json: String) -> PendingSecretRequest {
        try! JSONDecoder().decode(PendingSecretRequest.self, from: Data(json.utf8))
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

        // Prefill security & resolution checks
        expectEqual(decode(#"{"name":"email","label":"Email","kind":"email","value":"alice@acme.com","required":true}"#).prefillValue, "alice@acme.com", "email prefill value")
        expectEqual(decode(#"{"name":"user","label":"User","kind":"username","defaultValue":"octocat","required":true}"#).prefillValue, "octocat", "username defaultValue")
        expectEqual(decode(#"{"name":"email","label":"Email","kind":"email","secret":true,"value":"hidden@acme.com","required":true}"#).prefillValue, nil, "explicit secret:true blocks prefill")
        expectEqual(decode(#"{"name":"pw","label":"Password","kind":"password","secret":false,"value":"leaked","required":true}"#).prefillValue, nil, "password kind blocks prefill")
        expectEqual(decode(#"{"name":"api_key","label":"Key","kind":"text","secret":false,"value":"sk-123","required":true}"#).prefillValue, nil, "sensitive field name blocks prefill")

        let vaultReq = decodeReq(#"{"id":"sec_1","botId":"ops","label":"GitHub","delivery":"file","fields":[{"name":"username","label":"Username","kind":"username","required":true},{"name":"password","label":"Password","kind":"password","value":"nope","required":true}],"providerMatches":[{"provider":"onepassword","itemId":"op1","title":"1P","username":"opuser"},{"provider":"vault","itemId":"vlt_1","title":"Vault","username":"vaultuser"}]}"#)
        let initVals = vaultReq.initialFieldValues()
        expectEqual(initVals, ["username": "vaultuser"], "vault match prefills username and strips password")
        expectEqual(vaultReq.canSubmit(singleValue: "", fieldValues: initVals), false, "login card still needs password")
        expectEqual(vaultReq.canSubmit(singleValue: "", fieldValues: ["username": "vaultuser", "password": "pw"]), true, "login card submittable once password typed")

        let singlePrefilled = decodeReq(#"{"id":"sec_2","botId":"ops","label":"Confirm Account","delivery":"file","fields":[{"name":"email","label":"Email","kind":"email","value":"alice@acme.com","required":true}]}"#)
        expectEqual(singlePrefilled.canSubmit(singleValue: "", fieldValues: singlePrefilled.initialFieldValues()), true, "single prefilled field directly submittable")

        print("SecretFieldSpecTests: \(passed) passed, \(failed) failed")
        if failed > 0 { exit(1) }
    }
}
