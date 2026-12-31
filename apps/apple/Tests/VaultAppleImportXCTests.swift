import Foundation
import XCTest
@testable import Pebble

final class VaultAppleImportXCTests: XCTestCase {
    func testBase32AndBase64URLHelpers() {
        guard #available(macOS 26.0, *) else { return }
        XCTAssertEqual(CredentialExchangeBridge.encodeBase32NoPad(Data("Hello!".utf8)), "JBSWY3DPEE")
        XCTAssertEqual(CredentialExchangeBridge.encodeBase32NoPad(Data()), "")
        XCTAssertEqual(CredentialExchangeBridge.encodeBase64URLNoPad(Data([0xFB, 0xFF, 0xFE])), "-__-")
    }

    func testCXFDocumentRoundTripWithSSHAndRecoveryCodes() throws {
        guard #available(macOS 26.0, *) else { return }
        let doc = CXFExportDocument(
            version: CXFVersion(major: 1, minor: 0),
            exporterName: "com.apple.Passwords",
            exporterDisplayName: "Apple Passwords",
            timestamp: 1767225600,
            accounts: [
                CXFAccount(
                    id: "acct-1",
                    email: "alice@example.com",
                    items: [
                        CXFItem(
                            id: "item-1",
                            title: "GitHub",
                            scope: CXFScope(urls: ["https://github.com/login"]),
                            credentials: [
                                .basicAuth(CXFBasicAuthCredential(
                                    urls: ["https://github.com/login"],
                                    userName: CXFField(value: "alice"),
                                    password: CXFField(fieldType: "concealed-string", value: "synthetic_pw_99")
                                )),
                                .totp(CXFTOTPCredential(secret: "JBSWY3DPEHPK3PXP", period: 30, digits: 6, algorithm: "sha1")),
                                .recoveryCodes(CXFRecoveryCodesCredential(codes: ["RC-1", "RC-2"])),
                                .sshKey(CXFSSHKeyCredential(privateKey: CXFField(fieldType: "concealed-string", value: "SYNTHETIC_PEM"), keyComment: "test")),
                            ]
                        )
                    ]
                )
            ]
        )
        let bridge = try CredentialExchangeBridge(hubBaseURL: "http://127.0.0.1:3789", bearerToken: "synthetic-tok")
        let encoded = try bridge.makeExportManagerPayload(from: doc)
        let decoded = try bridge.parseImportManagerPayload(encoded)
        XCTAssertEqual(decoded.accounts.count, 1)
        XCTAssertEqual(decoded.accounts[0].items.count, 1)
        XCTAssertEqual(decoded.accounts[0].items[0].credentials.count, 4)
    }

    @MainActor
    func testCoordinatorStoresAndScrubsInMemoryDocument() throws {
        guard #available(macOS 26.0, *) else { return }
        let coord = AppleCredentialExchangeCoordinator.shared
        coord.clearPendingExchange()
        let doc = CXFExportDocument(
            accounts: [
                CXFAccount(id: "a1", items: [
                    CXFItem(id: "i1", title: "Synthetic", credentials: [
                        .basicAuth(CXFBasicAuthCredential(userName: CXFField(value: "u"), password: CXFField(value: "p")))
                    ])
                ])
            ]
        )
        try coord.storeInMemoryDocument(doc)
        XCTAssertNotNil(coord.pendingCXFJSON)
        XCTAssertEqual(coord.pendingItemCount, 1)
        XCTAssertTrue(coord.shouldAutoOpenImportSheet)

        coord.clearPendingExchange()
        XCTAssertNil(coord.pendingCXFJSON)
        XCTAssertEqual(coord.pendingItemCount, 0)
        XCTAssertFalse(coord.shouldAutoOpenImportSheet)
    }

    @MainActor
    func testExtractTokenFromCredentialExchangeUserActivity() {
        let token = UUID()
        let act = NSUserActivity(activityType: AppleCredentialExchangeCoordinator.activityTypeName)
        act.userInfo = [AppleCredentialExchangeCoordinator.importTokenUserInfoKey: token]
        XCTAssertEqual(AppleCredentialExchangeCoordinator.extractToken(from: act), token)

        let actStr = NSUserActivity(activityType: AppleCredentialExchangeCoordinator.activityTypeName)
        actStr.userInfo = [AppleCredentialExchangeCoordinator.importTokenUserInfoKey: token.uuidString]
        XCTAssertEqual(AppleCredentialExchangeCoordinator.extractToken(from: actStr), token)

        let wrongAct = NSUserActivity(activityType: "com.example.other")
        wrongAct.userInfo = [AppleCredentialExchangeCoordinator.importTokenUserInfoKey: token]
        XCTAssertNil(AppleCredentialExchangeCoordinator.extractToken(from: wrongAct))
    }

    @MainActor
    func testLocalizedBrowserErrorMapsAllStructuredCodes() {
        let codes: [(String, String)] = [
            ("browser_keychain_denied", "vaultBrowserErrKeychainDenied"),
            ("browser_keychain_locked", "vaultBrowserErrKeychainLocked"),
            ("browser_keychain_not_found", "vaultBrowserErrKeychainNotFound"),
            ("browser_app_bound_encryption", "vaultBrowserErrAppBound"),
            ("browser_not_found", "vaultBrowserErrNotFound"),
            ("browser_profile_not_found", "vaultBrowserErrProfileNotFound"),
            ("browser_unsupported_os", "vaultBrowserErrUnsupportedOS"),
            ("browser_decrypt_failed", "vaultBrowserErrDecryptFailed"),
        ]
        for (code, expectedKey) in codes {
            let err = HubError(message: "raw", status: 400, code: code)
            let got = AppleCredentialExchangeCoordinator.localizedBrowserError(
                err,
                translate: { "t:\($0)" },
                ownerAuthFallback: { "fallback:\($0.localizedDescription)" }
            )
            XCTAssertEqual(got, "t:\(expectedKey)")
        }
    }
}
