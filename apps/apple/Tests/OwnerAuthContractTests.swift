import Foundation

@main
enum OwnerAuthContractTests {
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

    static func main() {
        testActionAndHeaderConstants()
        testOnDeviceHeadersAndGoldenProof()
        testErrorCodeMappingAndRetryAfter()
        testRoutingPolicy()
        testConcurrentRFC3339Formatting()
        print("OwnerAuthContractTests: \(passed) passed, \(failed) failed")
        if failed > 0 {
            exit(1)
        }
    }

    private static func testActionAndHeaderConstants() {
        expectEqual(OwnerAuthAction.meshJoinApprove.rawValue, "mesh_join_approve", "mesh_join_approve action")
        expectEqual(OwnerAuthAction.meshDeviceRevoke.rawValue, "mesh_device_revoke", "mesh_device_revoke action")
        expectEqual(OwnerAuthAction.clusterHostRemove.rawValue, "cluster_host_remove", "cluster_host_remove action")
        expectEqual(OwnerAuthAction.vaultConfig.rawValue, "vault_config", "vault_config action")
        expectEqual(OwnerAuthAction.vaultExport.rawValue, "vault_export", "vault_export action")
        expectEqual(OwnerAuthHeader.ownerPIN, "X-Pebble-Owner-PIN", "PIN header")
        expectEqual(OwnerAuthHeader.mode, "X-Pebble-Owner-Auth-Mode", "mode header")
        expectEqual(OwnerAuthHeader.method, "X-Pebble-Owner-Auth-Method", "method header")
        expectEqual(OwnerAuthHeader.verifiedAt, "X-Pebble-Owner-Auth-Verified-At", "verifiedAt header")
        expectEqual(OwnerAuthHeader.nonce, "X-Pebble-Owner-Auth-Nonce", "nonce header")
        expectEqual(OwnerAuthHeader.action, "X-Pebble-Owner-Auth-Action", "action header")
        expectEqual(OwnerAuthHeader.proof, "X-Pebble-Owner-Auth-Proof", "proof header")
        expectEqual(OwnerAuthHeader.modeOnDevice, "on_device", "mode value")
    }

    private static func testOnDeviceHeadersAndGoldenProof() {
        let verifiedAt = Date(timeIntervalSince1970: 1_798_718_400)
        let unsignedHeaders = OwnerAuthProofBuilder.buildOnDeviceHeaders(
            action: .meshJoinApprove,
            method: "ios_face_id",
            verifiedAt: verifiedAt,
            nonce: "nonce-plan-a-1234"
        )
        expectEqual(unsignedHeaders[OwnerAuthHeader.mode], "on_device", "unsigned mode")
        expectEqual(unsignedHeaders[OwnerAuthHeader.method], "ios_face_id", "unsigned method")
        expectEqual(unsignedHeaders[OwnerAuthHeader.verifiedAt], "2026-12-31T12:00:00Z", "RFC3339 UTC timestamp")
        expectEqual(unsignedHeaders[OwnerAuthHeader.action], "mesh_join_approve", "unsigned action")
        expectEqual(unsignedHeaders[OwnerAuthHeader.nonce], "nonce-plan-a-1234", "unsigned nonce")
        expect(unsignedHeaders[OwnerAuthHeader.proof] == nil, "unsigned omits proof when deviceId absent")

        let signedHeaders = OwnerAuthProofBuilder.buildOnDeviceHeaders(
            action: .meshJoinApprove,
            method: "ios_face_id",
            verifiedAt: verifiedAt,
            nonce: "nonce-plan-a-1234",
            deviceId: "dev_12345",
            secret: "pbd_test_device_token_secret"
        )
        expectEqual(
            signedHeaders[OwnerAuthHeader.proof],
            "f5c29587b47d5d08ef1e17ca48ee4cac29383a3d92ff34e141be22144ff886cb",
            "golden HMAC-SHA256 matches Go pairing.ComputeOnDeviceOwnerAuthProof"
        )
    }

    private static func testErrorCodeMappingAndRetryAfter() {
        let mockTranslate: (String, [String: Any]) -> String = { key, vars in
            var out = key
            for (k, v) in vars {
                out += ":\(k)=\(v)"
            }
            return out
        }

        let allCodes: [(String, String)] = [
            (HubError.codeOwnerAuthCancelled, "ownerAuthCancelled"),
            (HubError.codeOwnerAuthTimeout, "ownerAuthTimeout"),
            (HubError.codeOwnerAuthFailed, "ownerAuthFailed"),
            (HubError.codeOwnerAuthUnavailable, "ownerAuthUnavailable"),
            (HubError.codeOwnerAuthLocked, "ownerAuthLocked"),
            (HubError.codeOwnerAuthPINRequired, "ownerAuthPinRequired"),
            (HubError.codeOwnerAuthInvalidPIN, "ownerAuthInvalidPin"),
            (HubError.codeOwnerAuthDeviceVerificationRequired, "ownerAuthDeviceVerificationRequired"),
            (HubError.codeOwnerAuthUntrustedCaller, "ownerAuthUntrustedCaller"),
        ]
        for (code, expectedKey) in allCodes {
            let err = HubError(message: "raw", status: 403, code: code)
            expect(err.isOwnerAuthError, "isOwnerAuthError for \(code)")
            expectEqual(OwnerAuthErrorMapper.localizedMessage(for: err, translate: mockTranslate), expectedKey, "mapped \(code)")
        }

        let lockedJSON = Data(#"{"error":"locked","code":"owner_auth_locked","retryAfterSec":900}"#.utf8)
        let lockedErr = HubError.fromHTTPResponse(status: 403, data: lockedJSON)
        expectEqual(lockedErr.code, HubError.codeOwnerAuthLocked, "parsed locked code")
        expectEqual(lockedErr.retryAfterSec, 900, "parsed retryAfterSec")
        expectEqual(
            OwnerAuthErrorMapper.localizedMessage(for: lockedErr, translate: mockTranslate),
            "ownerAuthLockedRetry:time=15m",
            "locked error with retryAfterSec formats cooldown"
        )
    }

    private static func testRoutingPolicy() {
        expect(
            OwnerAuthRoutingPolicy.shouldUseOnDevice(
                canHostLocalDesktop: false,
                managedMode: false,
                managedIsRemote: false,
                isTailcat: false,
                isTailscale: false,
                effectiveClientSameHost: nil,
                baseURL: "http://127.0.0.1:41234",
                authToken: "pbd_ios_token"
            ),
            "iOS/iPadOS always uses on-device owner auth"
        )
        expect(
            OwnerAuthRoutingPolicy.shouldUseOnDevice(
                canHostLocalDesktop: true,
                managedMode: true,
                managedIsRemote: true,
                isTailcat: false,
                isTailscale: false,
                effectiveClientSameHost: false,
                baseURL: "http://127.0.0.1:41234",
                authToken: "admin_tok"
            ),
            "macOS paired remote mode uses on-device owner auth"
        )
        expect(
            OwnerAuthRoutingPolicy.shouldUseOnDevice(
                canHostLocalDesktop: true,
                managedMode: true,
                managedIsRemote: false,
                isTailcat: false,
                isTailscale: false,
                effectiveClientSameHost: true,
                baseURL: "http://127.0.0.1:3789",
                authToken: "pbd_paired_device"
            ),
            "macOS with pbd_ device token uses on-device owner auth"
        )
        expect(
            !OwnerAuthRoutingPolicy.shouldUseOnDevice(
                canHostLocalDesktop: true,
                managedMode: true,
                managedIsRemote: false,
                isTailcat: false,
                isTailscale: false,
                effectiveClientSameHost: true,
                baseURL: "http://127.0.0.1:3789",
                authToken: "local_admin_tok"
            ),
            "local macOS targeting local host preserves local host OS auth"
        )
    }

    private static func testConcurrentRFC3339Formatting() {
        let verifiedAt = Date(timeIntervalSince1970: 1_798_718_400)
        let lock = NSLock()
        var mismatchCount = 0
        DispatchQueue.concurrentPerform(iterations: 200) { idx in
            let d = verifiedAt.addingTimeInterval(TimeInterval(idx % 5))
            let actual = OwnerAuthProofBuilder.formatVerifiedAtRFC3339(d)
            let expected: String
            switch idx % 5 {
            case 0: expected = "2026-12-31T12:00:00Z"
            case 1: expected = "2026-12-31T12:00:01Z"
            case 2: expected = "2026-12-31T12:00:02Z"
            case 3: expected = "2026-12-31T12:00:03Z"
            default: expected = "2026-12-31T12:00:04Z"
            }
            if actual != expected {
                lock.lock()
                mismatchCount += 1
                lock.unlock()
            }
        }
        expectEqual(mismatchCount, 0, "concurrent formatVerifiedAtRFC3339 is deterministic and thread-safe")
    }
}
