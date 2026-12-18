import Foundation

#if canImport(AuthenticationServices)
import AuthenticationServices

// MARK: - AutoFill Shared Hub Contract DTOs

@available(iOS 17.0, macOS 14.0, *)
public struct AutoFillVaultItemSummary: Codable, Sendable, Equatable, Identifiable {
    public var id: String
    public var kind: String
    public var title: String
    public var url: String?
    public var hosts: [String]?
    public var username: String?
    public var hasTotp: Bool?
    public var passkeyRpId: String?
    public var passkeyCredentialId: String?
    public var passkeyUserHandle: String?
    public var externalSource: String?
    public var updatedAt: String?

    public init(
        id: String,
        kind: String,
        title: String,
        url: String? = nil,
        hosts: [String]? = nil,
        username: String? = nil,
        hasTotp: Bool? = nil,
        passkeyRpId: String? = nil,
        passkeyCredentialId: String? = nil,
        passkeyUserHandle: String? = nil,
        externalSource: String? = nil,
        updatedAt: String? = nil
    ) {
        self.id = id
        self.kind = kind
        self.title = title
        self.url = url
        self.hosts = hosts
        self.username = username
        self.hasTotp = hasTotp
        self.passkeyRpId = passkeyRpId
        self.passkeyCredentialId = passkeyCredentialId
        self.passkeyUserHandle = passkeyUserHandle
        self.externalSource = externalSource
        self.updatedAt = updatedAt
    }

    /// Primary domain used when registering with `ASCredentialIdentityStore`.
    public var primaryDomain: String? {
        if let rpId = passkeyRpId?.trimmingCharacters(in: .whitespacesAndNewlines), !rpId.isEmpty {
            return rpId.lowercased()
        }
        if let firstHost = hosts?.first?.trimmingCharacters(in: .whitespacesAndNewlines), !firstHost.isEmpty {
            return firstHost.lowercased()
        }
        if let rawURL = url?.trimmingCharacters(in: .whitespacesAndNewlines), !rawURL.isEmpty {
            let candidate = rawURL.contains("://") ? rawURL : "https://\(rawURL)"
            if let host = URL(string: candidate)?.host?.lowercased(), !host.isEmpty {
                return host.hasPrefix("www.") ? String(host.dropFirst(4)) : host
            }
        }
        return nil
    }
}

@available(iOS 17.0, macOS 14.0, *)
private struct AutoFillItemsEnvelope: Decodable {
    var items: [AutoFillVaultItemSummary]?
}

@available(iOS 17.0, macOS 14.0, *)
public struct AutoFillRevealedSecret: Decodable, Sendable, Equatable {
    public struct SecretFields: Decodable, Sendable, Equatable {
        public var password: String?
        public var totpSecret: String?
    }

    public var item: AutoFillVaultItemSummary
    public var secret: SecretFields
    public var totpCode: String?
    public var totpRemainingSec: Int?
}

@available(iOS 17.0, macOS 14.0, *)
public struct AutoFillOTPRequest: Encodable, Sendable, Equatable {
    public var itemId: String?
    public var url: String?
    public var domain: String?
    public var username: String?

    public init(itemId: String? = nil, url: String? = nil, domain: String? = nil, username: String? = nil) {
        self.itemId = itemId
        self.url = url
        self.domain = domain
        self.username = username
    }
}

@available(iOS 17.0, macOS 14.0, *)
public struct AutoFillOTPResponse: Decodable, Sendable, Equatable {
    public var code: String
    public var nextCode: String?
    public var remainingSec: Int?
    public var period: Int?
    public var counter: UInt64?
    public var otpType: String
}

@available(iOS 17.0, macOS 14.0, *)
public struct AutoFillPasskeyAssertRequest: Encodable, Sendable, Equatable {
    public var itemId: String?
    public var rpId: String?
    public var origin: String
    public var challenge: String?
    public var clientDataHash: String?

    public init(
        itemId: String? = nil,
        rpId: String? = nil,
        origin: String,
        challenge: String? = nil,
        clientDataHash: String? = nil
    ) {
        self.itemId = itemId
        self.rpId = rpId
        self.origin = origin
        self.challenge = challenge
        self.clientDataHash = clientDataHash
    }
}

@available(iOS 17.0, macOS 14.0, *)
public struct AutoFillPasskeyAssertionResponse: Decodable, Sendable, Equatable {
    public var credentialId: String
    public var rpId: String
    public var userHandle: String?
    public var clientDataJSON: String
    public var authenticatorData: String
    public var signature: String
}

@available(iOS 17.0, macOS 14.0, *)
public enum AutoFillProviderError: LocalizedError, Sendable {
    case invalidHubBaseURL(String)
    case credentialNotFound
    case invalidAssertionEncoding
    case httpFailure(statusCode: Int, message: String)

    public var errorDescription: String? {
        switch self {
        case .invalidHubBaseURL(let raw):
            return "Invalid Pebble Hub URL: \(raw)"
        case .credentialNotFound:
            return "Matching credential was not found in Pebble Vault."
        case .invalidAssertionEncoding:
            return "Passkey assertion payload contained invalid base64url fields."
        case .httpFailure(let statusCode, let message):
            return "Pebble Hub returned HTTP \(statusCode): \(message)"
        }
    }
}

// MARK: - AutoFill Provider Core

/// Coordinates syncing Pebble Vault summaries into `ASCredentialIdentityStore`
/// and resolving password, TOTP, and passkey assertion requests for `ASCredentialProviderViewController`.
@available(iOS 17.0, macOS 14.0, *)
public actor AutoFillProviderCore {
    private let hubBaseURL: URL
    private let bearerToken: String
    private let session: URLSession
    private let encoder = JSONEncoder()
    private let decoder = JSONDecoder()

    private static let slashCharSet = CharacterSet(charactersIn: "/")

    public init(
        hubBaseURL: String,
        bearerToken: String,
        session: URLSession = .shared
    ) throws {
        let normalized = hubBaseURL.trimmingCharacters(in: .whitespacesAndNewlines).trimmingCharacters(in: Self.slashCharSet)
        guard let url = URL(string: normalized), url.scheme != nil else {
            throw AutoFillProviderError.invalidHubBaseURL(hubBaseURL)
        }
        self.hubBaseURL = url
        self.bearerToken = bearerToken.trimmingCharacters(in: .whitespacesAndNewlines)
        self.session = session
    }

    // MARK: 1. Fetch & Sync Credential Identity Store

    /// Fetches all `website_login` and `passkey` summaries from `GET /api/vault/items`.
    public func fetchAutoFillItems() async throws -> [AutoFillVaultItemSummary] {
        let data = try await sendRequest(path: "/api/vault/items", method: "GET", bodyData: nil)
        let items: [AutoFillVaultItemSummary]
        if let envelope = try? decoder.decode(AutoFillItemsEnvelope.self, from: data), let list = envelope.items {
            items = list
        } else {
            items = try decoder.decode([AutoFillVaultItemSummary].self, from: data)
        }
        return items.filter { $0.kind == "website_login" || $0.kind == "passkey" }
    }

    /// Maps Pebble Vault summaries to `ASPasswordCredentialIdentity` and `ASPasskeyCredentialIdentity`
    /// and replaces the OS `ASCredentialIdentityStore` contents atomically.
    @discardableResult
    public func syncCredentialIdentityStore(
        store: ASCredentialIdentityStore = .shared
    ) async throws -> Int {
        let state = await store.state()
        guard state.isEnabled else { return 0 }

        let items = try await fetchAutoFillItems()
        let identities = buildCredentialIdentities(from: items)
        try await store.replaceCredentialIdentities(identities)
        return identities.count
    }

    /// Converts Pebble Vault summaries into AuthenticationServices credential identities.
    public nonisolated func buildCredentialIdentities(
        from items: [AutoFillVaultItemSummary]
    ) -> [any ASCredentialIdentity] {
        var result: [any ASCredentialIdentity] = []
        result.reserveCapacity(items.count)

        for (idx, item) in items.enumerated() {
            let rank = items.count - idx
            if item.kind == "passkey",
               let rpId = item.primaryDomain,
               let credIdStr = item.passkeyCredentialId,
               let credIdData = Self.decodeBase64URL(credIdStr) {
                let userHandleData = item.passkeyUserHandle.flatMap(Self.decodeBase64URL)
                    ?? Data((item.username ?? item.id).utf8)
                let passkeyIdentity = ASPasskeyCredentialIdentity(
                    relyingPartyIdentifier: rpId,
                    userName: item.username ?? item.title,
                    credentialID: credIdData,
                    userHandle: userHandleData,
                    recordIdentifier: item.id
                )
                passkeyIdentity.rank = rank
                result.append(passkeyIdentity)
            } else if item.kind == "website_login",
                      let domain = item.primaryDomain {
                let serviceId = ASCredentialServiceIdentifier(identifier: domain, type: .domain)
                let passwordIdentity = ASPasswordCredentialIdentity(
                    serviceIdentifier: serviceId,
                    user: item.username ?? "",
                    recordIdentifier: item.id
                )
                passwordIdentity.rank = rank
                result.append(passwordIdentity)
            }
        }
        return result
    }

    // MARK: 2. Resolve Password, TOTP & Passkey Assertion Requests

    /// Resolves a password credential by record identifier (`itemId`) for AutoFill completion.
    public func resolvePasswordCredential(itemId: String) async throws -> ASPasswordCredential {
        let encodedId = itemId.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed) ?? itemId
        let data = try await sendRequest(
            path: "/api/vault/items/\(encodedId)/reveal",
            method: "POST",
            bodyData: Data("{}".utf8)
        )
        let revealed = try decoder.decode(AutoFillRevealedSecret.self, from: data)
        guard let password = revealed.secret.password, !password.isEmpty else {
            throw AutoFillProviderError.credentialNotFound
        }
        return ASPasswordCredential(
            user: revealed.item.username ?? "",
            password: password
        )
    }

    /// Fetches a live OTP code via `POST /api/vault/otp`.
    public func fetchLiveOTP(_ request: AutoFillOTPRequest) async throws -> AutoFillOTPResponse {
        let body = try encoder.encode(request)
        let data = try await sendRequest(path: "/api/vault/otp", method: "POST", bodyData: body)
        return try decoder.decode(AutoFillOTPResponse.self, from: data)
    }

    /// Requests a WebAuthn passkey assertion from Pebble Hub (`POST /api/vault/passkey/assert`).
    /// Sends the pre-computed `clientDataHash` (base64url) rather than `challenge` to avoid double-hashing.
    public func assertPasskey(
        itemId: String? = nil,
        rpId: String,
        origin: String,
        clientDataHash: Data
    ) async throws -> ASPasskeyAssertionCredential {
        let clientDataHashB64 = Self.encodeBase64URL(clientDataHash)
        let req = AutoFillPasskeyAssertRequest(
            itemId: itemId,
            rpId: rpId,
            origin: origin,
            challenge: nil,
            clientDataHash: clientDataHashB64
        )
        let body = try encoder.encode(req)
        let data = try await sendRequest(path: "/api/vault/passkey/assert", method: "POST", bodyData: body)
        let resp = try decoder.decode(AutoFillPasskeyAssertionResponse.self, from: data)

        guard let credentialID = Self.decodeBase64URL(resp.credentialId),
              let authenticatorData = Self.decodeBase64URL(resp.authenticatorData),
              let signature = Self.decodeBase64URL(resp.signature) else {
            throw AutoFillProviderError.invalidAssertionEncoding
        }
        let userHandle = resp.userHandle.flatMap(Self.decodeBase64URL) ?? Data()

        return ASPasskeyAssertionCredential(
            userHandle: userHandle,
            relyingParty: resp.rpId,
            signature: signature,
            clientDataHash: clientDataHash,
            authenticatorData: authenticatorData,
            credentialID: credentialID
        )
    }

    // MARK: Helpers

    private func sendRequest(path: String, method: String, bodyData: Data?) async throws -> Data {
        let endpoint = hubBaseURL.appendingPathComponent(path.trimmingCharacters(in: Self.slashCharSet))
        var request = URLRequest(url: endpoint)
        request.httpMethod = method
        request.timeoutInterval = 30
        request.setValue("application/json", forHTTPHeaderField: "Accept")
        request.setValue("apple-autofill-provider", forHTTPHeaderField: "X-Pebble-Client")
        if let bodyData {
            request.setValue("application/json", forHTTPHeaderField: "Content-Type")
            request.httpBody = bodyData
        }
        if !bearerToken.isEmpty {
            request.setValue("Bearer \(bearerToken)", forHTTPHeaderField: "Authorization")
        }

        let (data, response) = try await session.data(for: request)
        let status = (response as? HTTPURLResponse)?.statusCode ?? 0
        guard (200..<300).contains(status) else {
            let msg = String(data: data, encoding: .utf8) ?? "Unexpected error"
            throw AutoFillProviderError.httpFailure(statusCode: status, message: msg)
        }
        return data
    }

    public nonisolated static func encodeBase64URL(_ data: Data) -> String {
        var encoded = data.base64EncodedData()
        var outCount = encoded.count
        encoded.withUnsafeMutableBytes { raw in
            guard let ptr = raw.bindMemory(to: UInt8.self).baseAddress else { return }
            while outCount > 0 && ptr[outCount - 1] == 0x3D { // '='
                outCount -= 1
            }
            for i in 0..<outCount {
                let b = ptr[i]
                if b == 0x2B { ptr[i] = 0x2D }      // '+' -> '-'
                else if b == 0x2F { ptr[i] = 0x5F } // '/' -> '_'
            }
        }
        return String(decoding: encoded.prefix(outCount), as: UTF8.self)
    }

    public nonisolated static func decodeBase64URL(_ raw: String) -> Data? {
        let utf8 = raw.utf8
        let rawCount = utf8.count
        let rem = rawCount & 3
        let pad = rem == 0 ? 0 : (4 - rem)
        var buf = Data(capacity: rawCount + pad)
        for b in utf8 {
            if b == 0x2D { buf.append(0x2B) }      // '-' -> '+'
            else if b == 0x5F { buf.append(0x2F) } // '_' -> '/'
            else { buf.append(b) }
        }
        if pad > 0 {
            for _ in 0..<pad { buf.append(0x3D) }  // '='
        }
        return Data(base64Encoded: buf)
    }
}

/// Reusable base `ASCredentialProviderViewController` implementation delegating
/// AutoFill password and passkey assertion requests to `AutoFillProviderCore`.
@available(iOS 17.0, macOS 14.0, *)
open class PebbleCredentialProviderViewController: ASCredentialProviderViewController {
    open var providerCore: AutoFillProviderCore?

    open override func provideCredentialWithoutUserInteraction(
        for credentialRequest: any ASCredentialRequest
    ) {
        guard let core = providerCore else {
            extensionContext.cancelRequest(withError: NSError(domain: ASExtensionErrorDomain, code: ASExtensionError.userInteractionRequired.rawValue))
            return
        }

        Task { @MainActor in
            do {
                switch credentialRequest.type {
                case .password:
                    guard let pwIdentity = credentialRequest.credentialIdentity as? ASPasswordCredentialIdentity,
                          let itemId = pwIdentity.recordIdentifier, !itemId.isEmpty else {
                        throw AutoFillProviderError.credentialNotFound
                    }
                    let credential = try await core.resolvePasswordCredential(itemId: itemId)
                    extensionContext.completeRequest(withSelectedCredential: credential)

                case .passkeyAssertion:
                    guard let passkeyReq = credentialRequest as? ASPasskeyCredentialRequest,
                          let pkIdentity = passkeyReq.credentialIdentity as? ASPasskeyCredentialIdentity else {
                        throw AutoFillProviderError.credentialNotFound
                    }
                    let rpId = pkIdentity.relyingPartyIdentifier
                    let assertion = try await core.assertPasskey(
                        itemId: pkIdentity.recordIdentifier,
                        rpId: rpId,
                        origin: "https://\(rpId)",
                        clientDataHash: passkeyReq.clientDataHash
                    )
                    await extensionContext.completeAssertionRequest(using: assertion)

                default:
                    extensionContext.cancelRequest(
                        withError: NSError(
                            domain: ASExtensionErrorDomain,
                            code: ASExtensionError.failed.rawValue
                        )
                    )
                }
            } catch {
                extensionContext.cancelRequest(withError: error)
            }
        }
    }
}
#endif
