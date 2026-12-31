import Foundation

#if canImport(AuthenticationServices)
import AuthenticationServices

// MARK: - FIDO Credential Exchange Format (CXF) Models

/// Top-level FIDO CXF document exchanged with Apple Passwords and Pebble Hub.
@available(iOS 26.0, macOS 26.0, *)
public struct CXFExportDocument: Codable, Sendable, Equatable {
    public var version: CXFVersion
    public var exporterName: String
    public var exporterDisplayName: String?
    public var timestamp: Int64
    public var accounts: [CXFAccount]

    public init(
        version: CXFVersion = CXFVersion(major: 0, minor: 1),
        exporterName: String = "com.pebble.vault",
        exporterDisplayName: String? = "Pebble Vault",
        timestamp: Int64 = Int64(Date().timeIntervalSince1970),
        accounts: [CXFAccount] = []
    ) {
        self.version = version
        self.exporterName = exporterName
        self.exporterDisplayName = exporterDisplayName
        self.timestamp = timestamp
        self.accounts = accounts
    }
}

@available(iOS 26.0, macOS 26.0, *)
public struct CXFVersion: Codable, Sendable, Equatable {
    public var major: Int
    public var minor: Int

    public init(major: Int, minor: Int) {
        self.major = major
        self.minor = minor
    }
}

@available(iOS 26.0, macOS 26.0, *)
public struct CXFAccount: Codable, Sendable, Equatable {
    public var id: String
    public var userName: String?
    public var email: String?
    public var fullName: String?
    public var collections: [CXFCollection]?
    public var items: [CXFItem]

    public init(
        id: String,
        userName: String? = nil,
        email: String? = nil,
        fullName: String? = nil,
        collections: [CXFCollection]? = nil,
        items: [CXFItem] = []
    ) {
        self.id = id
        self.userName = userName
        self.email = email
        self.fullName = fullName
        self.collections = collections
        self.items = items
    }
}

@available(iOS 26.0, macOS 26.0, *)
public struct CXFCollection: Codable, Sendable, Equatable {
    public var id: String
    public var title: String
    public var subtitle: String?

    public init(id: String, title: String, subtitle: String? = nil) {
        self.id = id
        self.title = title
        self.subtitle = subtitle
    }
}

@available(iOS 26.0, macOS 26.0, *)
public struct CXFItem: Codable, Sendable, Equatable {
    public var id: String
    public var creationAt: Int64?
    public var modifiedAt: Int64?
    public var title: String
    public var subtitle: String?
    public var favorite: Bool?
    public var scope: CXFScope?
    public var credentials: [CXFCredential]
    public var tags: [String]?

    public init(
        id: String,
        creationAt: Int64? = nil,
        modifiedAt: Int64? = nil,
        title: String,
        subtitle: String? = nil,
        favorite: Bool? = nil,
        scope: CXFScope? = nil,
        credentials: [CXFCredential] = [],
        tags: [String]? = nil
    ) {
        self.id = id
        self.creationAt = creationAt
        self.modifiedAt = modifiedAt
        self.title = title
        self.subtitle = subtitle
        self.favorite = favorite
        self.scope = scope
        self.credentials = credentials
        self.tags = tags
    }
}

@available(iOS 26.0, macOS 26.0, *)
public struct CXFScope: Codable, Sendable, Equatable {
    public var urls: [String]?
    public var androidApps: [String]?

    public init(urls: [String]? = nil, androidApps: [String]? = nil) {
        self.urls = urls
        self.androidApps = androidApps
    }
}

@available(iOS 26.0, macOS 26.0, *)
public struct CXFField: Codable, Sendable, Equatable {
    public var id: String?
    public var fieldType: String
    public var value: String
    public var label: String?

    private enum CodingKeys: String, CodingKey {
        case id, fieldType, value, label
    }

    public init(id: String? = nil, fieldType: String = "string", value: String, label: String? = nil) {
        self.id = id
        self.fieldType = fieldType
        self.value = value
        self.label = label
    }

    public init(from decoder: Decoder) throws {
        if let single = try? decoder.singleValueContainer(), let plain = try? single.decode(String.self) {
            self.id = nil
            self.fieldType = "string"
            self.value = plain
            self.label = nil
            return
        }
        let container = try decoder.container(keyedBy: CodingKeys.self)
        self.id = try container.decodeIfPresent(String.self, forKey: .id)
        self.fieldType = try container.decodeIfPresent(String.self, forKey: .fieldType) ?? "string"
        self.value = try container.decodeIfPresent(String.self, forKey: .value) ?? ""
        self.label = try container.decodeIfPresent(String.self, forKey: .label)
    }
}

@available(iOS 26.0, macOS 26.0, *)
public struct CXFBasicAuthCredential: Codable, Sendable, Equatable {
    public var urls: [String]?
    public var userName: CXFField?
    public var password: CXFField?

    public init(urls: [String]? = nil, userName: CXFField? = nil, password: CXFField? = nil) {
        self.urls = urls
        self.userName = userName
        self.password = password
    }
}

@available(iOS 26.0, macOS 26.0, *)
public struct CXFTOTPCredential: Codable, Sendable, Equatable {
    public var secret: String
    public var period: Int?
    public var digits: Int?
    public var username: String?
    public var algorithm: String?
    public var issuer: String?

    public init(
        secret: String,
        period: Int? = 30,
        digits: Int? = 6,
        username: String? = nil,
        algorithm: String? = "sha1",
        issuer: String? = nil
    ) {
        self.secret = secret
        self.period = period
        self.digits = digits
        self.username = username
        self.algorithm = algorithm
        self.issuer = issuer
    }
}

@available(iOS 26.0, macOS 26.0, *)
public struct CXFPasskeyCredential: Codable, Sendable, Equatable {
    public var credentialId: String
    public var rpId: String
    public var userName: String?
    public var userDisplayName: String?
    public var userHandle: String
    public var key: String
    public var fido2Extensions: [String: String]?

    public init(
        credentialId: String,
        rpId: String,
        userName: String? = nil,
        userDisplayName: String? = nil,
        userHandle: String,
        key: String,
        fido2Extensions: [String: String]? = nil
    ) {
        self.credentialId = credentialId
        self.rpId = rpId
        self.userName = userName
        self.userDisplayName = userDisplayName
        self.userHandle = userHandle
        self.key = key
        self.fido2Extensions = fido2Extensions
    }
}

@available(iOS 26.0, macOS 26.0, *)
public struct CXFNoteCredential: Codable, Sendable, Equatable {
    public var content: CXFField

    public init(content: CXFField) {
        self.content = content
    }
}

@available(iOS 26.0, macOS 26.0, *)
public struct CXFHOTPCredential: Codable, Sendable, Equatable {
    public var secret: String
    public var counter: UInt64?
    public var digits: Int?
    public var username: String?
    public var algorithm: String?
    public var issuer: String?

    public init(
        secret: String,
        counter: UInt64? = 0,
        digits: Int? = 6,
        username: String? = nil,
        algorithm: String? = "sha1",
        issuer: String? = nil
    ) {
        self.secret = secret
        self.counter = counter
        self.digits = digits
        self.username = username
        self.algorithm = algorithm
        self.issuer = issuer
    }
}

@available(iOS 26.0, macOS 26.0, *)
public struct CXFSteamCredential: Codable, Sendable, Equatable {
    public var secret: String
    public var period: Int?
    public var digits: Int?
    public var username: String?
    public var algorithm: String?
    public var issuer: String?

    public init(
        secret: String,
        period: Int? = 30,
        digits: Int? = 5,
        username: String? = nil,
        algorithm: String? = "sha1",
        issuer: String? = nil
    ) {
        self.secret = secret
        self.period = period
        self.digits = digits
        self.username = username
        self.algorithm = algorithm
        self.issuer = issuer
    }
}

@available(iOS 26.0, macOS 26.0, *)
public struct CXFRecoveryCodesCredential: Codable, Sendable, Equatable {
    public var codes: [String]

    public init(codes: [String] = []) {
        self.codes = codes
    }
}

@available(iOS 26.0, macOS 26.0, *)
public struct CXFSSHKeyCredential: Codable, Sendable, Equatable {
    public var privateKey: CXFField
    public var keyComment: String?

    public init(privateKey: CXFField, keyComment: String? = nil) {
        self.privateKey = privateKey
        self.keyComment = keyComment
    }
}

/// Polymorphic FIDO CXF credential entry supporting basic-auth, totp, hotp, steam,
/// passkey, recovery-codes, ssh-key, note, and forward-compatible unknown types.
@available(iOS 26.0, macOS 26.0, *)
public enum CXFCredential: Codable, Sendable, Equatable {
    case basicAuth(CXFBasicAuthCredential)
    case totp(CXFTOTPCredential)
    case hotp(CXFHOTPCredential)
    case steam(CXFSteamCredential)
    case passkey(CXFPasskeyCredential)
    case recoveryCodes(CXFRecoveryCodesCredential)
    case sshKey(CXFSSHKeyCredential)
    case note(CXFNoteCredential)
    case unknown(type: String)

    private enum CodingKeys: String, CodingKey {
        case type
    }

    public init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        let rawKind = try container.decode(String.self, forKey: .type)
        switch rawKind.lowercased() {
        case "basic-auth":
            self = .basicAuth(try CXFBasicAuthCredential(from: decoder))
        case "totp":
            self = .totp(try CXFTOTPCredential(from: decoder))
        case "hotp":
            self = .hotp(try CXFHOTPCredential(from: decoder))
        case "steam":
            self = .steam(try CXFSteamCredential(from: decoder))
        case "passkey":
            self = .passkey(try CXFPasskeyCredential(from: decoder))
        case "recovery-codes", "backup-codes":
            self = .recoveryCodes(try CXFRecoveryCodesCredential(from: decoder))
        case "ssh-key":
            self = .sshKey(try CXFSSHKeyCredential(from: decoder))
        case "note":
            self = .note(try CXFNoteCredential(from: decoder))
        default:
            self = .unknown(type: rawKind)
        }
    }

    public func encode(to encoder: Encoder) throws {
        var container = encoder.container(keyedBy: CodingKeys.self)
        switch self {
        case .basicAuth(let value):
            try container.encode("basic-auth", forKey: .type)
            try value.encode(to: encoder)
        case .totp(let value):
            try container.encode("totp", forKey: .type)
            try value.encode(to: encoder)
        case .hotp(let value):
            try container.encode("hotp", forKey: .type)
            try value.encode(to: encoder)
        case .steam(let value):
            try container.encode("steam", forKey: .type)
            try value.encode(to: encoder)
        case .passkey(let value):
            try container.encode("passkey", forKey: .type)
            try value.encode(to: encoder)
        case .recoveryCodes(let value):
            try container.encode("recovery-codes", forKey: .type)
            try value.encode(to: encoder)
        case .sshKey(let value):
            try container.encode("ssh-key", forKey: .type)
            try value.encode(to: encoder)
        case .note(let value):
            try container.encode("note", forKey: .type)
            try value.encode(to: encoder)
        case .unknown(let rawType):
            try container.encode(rawType, forKey: .type)
        }
    }
}

// MARK: - Hub Wire Contract DTOs

@available(iOS 26.0, macOS 26.0, *)
public struct VaultCXPImportPayload: Encodable, Sendable, Equatable {
    public let format: String
    public let source: String
    public let onConflict: String
    public let autoApprove: Bool
    public let dryRun: Bool
    public let content: String

    public init(
        format: String = "cxf",
        source: String = "icloud",
        onConflict: String = "merge",
        autoApprove: Bool = false,
        dryRun: Bool = false,
        content: String
    ) {
        self.format = format
        self.source = source
        self.onConflict = onConflict
        self.autoApprove = autoApprove
        self.dryRun = dryRun
        self.content = content
    }
}

@available(iOS 26.0, macOS 26.0, *)
public struct VaultCXPImportResponse: Decodable, Sendable, Equatable {
    public var detectedFormat: String?
    public var dryRun: Bool?
    public var total: Int?
    public var added: Int?
    public var updated: Int?
    public var skipped: Int?
    public var conflicts: Int?
}

@available(iOS 26.0, macOS 26.0, *)
public struct VaultCXPExportPayload: Encodable, Sendable, Equatable {
    public let format: String

    public init(format: String = "cxf") {
        self.format = format
    }
}

@available(iOS 26.0, macOS 26.0, *)
public struct VaultCXPExportResponse: Decodable, Sendable, Equatable {
    public var filename: String?
    public var mimeType: String?
    public var format: String?
    public var count: Int?
    public var content: String
}

// MARK: - Bidirectional Apple CXP Exchange Bridge

@available(iOS 26.0, macOS 26.0, *)
public enum CredentialExchangeBridgeError: LocalizedError, Sendable {
    case invalidHubBaseURL(String)
    case invalidUTF8Payload
    case httpFailure(statusCode: Int, message: String)

    public var errorDescription: String? {
        switch self {
        case .invalidHubBaseURL(let raw):
            return "Invalid Pebble Hub URL: \(raw)"
        case .invalidUTF8Payload:
            return "CXF payload could not be encoded as UTF-8."
        case .httpFailure(let statusCode, let message):
            return "Pebble Hub returned HTTP \(statusCode): \(message)"
        }
    }
}

/// Bridges Apple AuthenticationServices Credential Exchange (CXP) payloads
/// (`ASCredentialImportManager` / `ASCredentialExportManager`) with Pebble Hub.
@available(iOS 26.0, macOS 26.0, *)
public actor CredentialExchangeBridge {
    private let hubBaseURL: URL
    private let bearerToken: String
    private let session: URLSession
    private let encoder: JSONEncoder
    private let decoder: JSONDecoder

    private static let slashCharSet = CharacterSet(charactersIn: "/")

    public init(
        hubBaseURL: String,
        bearerToken: String,
        session: URLSession = .shared
    ) throws {
        let normalized = hubBaseURL.trimmingCharacters(in: .whitespacesAndNewlines).trimmingCharacters(in: Self.slashCharSet)
        guard let url = URL(string: normalized), url.scheme != nil else {
            throw CredentialExchangeBridgeError.invalidHubBaseURL(hubBaseURL)
        }
        self.hubBaseURL = url
        self.bearerToken = bearerToken.trimmingCharacters(in: .whitespacesAndNewlines)
        self.session = session
        self.encoder = JSONEncoder()
        self.decoder = JSONDecoder()
    }

    // MARK: Bidirectional CXP Payload Mapping

    /// Decodes raw CXF JSON received from `ASCredentialImportManager` into a typed `CXFExportDocument`.
    public nonisolated func parseImportManagerPayload(_ data: Data) throws -> CXFExportDocument {
        try JSONDecoder().decode(CXFExportDocument.self, from: data)
    }

    /// Encodes a `CXFExportDocument` into UTF-8 CXF JSON ready for `ASCredentialExportManager`.
    public nonisolated func makeExportManagerPayload(from document: CXFExportDocument) throws -> Data {
        let localEncoder = JSONEncoder()
        localEncoder.outputFormatting = [.sortedKeys]
        return try localEncoder.encode(document)
    }

    /// Converts Apple's in-memory `ASExportedCredentialData` (received from `ASCredentialImportManager`
    /// with zero CSV written to disk) directly into a canonical `CXFExportDocument`.
    public static func convertExportedCredentialData(_ exported: ASExportedCredentialData) -> CXFExportDocument {
        let accounts: [CXFAccount] = exported.accounts.map { acct in
            let items: [CXFItem] = acct.items.compactMap { item in
                let urls: [String] = item.scope?.urls.map(\.absoluteString) ?? []
                var creds: [CXFCredential] = []
                for cred in item.credentials {
                    switch cred {
                    case .basicAuthentication(let basic):
                        let uField = basic.userName.map { CXFField(fieldType: $0.fieldType.rawValue, value: $0.value, label: $0.label) }
                        let pField = basic.password.map { CXFField(fieldType: $0.fieldType.rawValue, value: $0.value, label: $0.label) }
                        creds.append(.basicAuth(CXFBasicAuthCredential(urls: urls.isEmpty ? nil : urls, userName: uField, password: pField)))
                    case .totp(let totp):
                        let b32 = Self.encodeBase32NoPad(totp.secret)
                        guard !b32.isEmpty else { continue }
                        creds.append(.totp(CXFTOTPCredential(
                            secret: b32,
                            period: Int(totp.period),
                            digits: Int(totp.digits),
                            username: totp.userName,
                            algorithm: totp.algorithm.rawValue.lowercased(),
                            issuer: totp.issuer
                        )))
                    case .passkey(let pk):
                        creds.append(.passkey(CXFPasskeyCredential(
                            credentialId: Self.encodeBase64URLNoPad(pk.credentialID),
                            rpId: pk.relyingPartyIdentifier,
                            userName: pk.userName,
                            userDisplayName: pk.userDisplayName,
                            userHandle: Self.encodeBase64URLNoPad(pk.userHandle),
                            key: Self.encodeBase64URLNoPad(pk.key)
                        )))
                    case .note(let note):
                        let field = CXFField(fieldType: note.content.fieldType.rawValue, value: note.content.value, label: note.content.label)
                        creds.append(.note(CXFNoteCredential(content: field)))
                    case .sshKey(let ssh):
                        if let pem = String(data: ssh.privateKey, encoding: .utf8), !pem.isEmpty {
                            creds.append(.sshKey(CXFSSHKeyCredential(
                                privateKey: CXFField(fieldType: "concealed-string", value: pem),
                                keyComment: ssh.keyComment
                            )))
                        }
                    default:
                        break
                    }
                }
                guard !creds.isEmpty else { return nil }
                return CXFItem(
                    id: Self.encodeBase64URLNoPad(item.id),
                    creationAt: item.created.map { Int64($0.timeIntervalSince1970) },
                    modifiedAt: item.lastModified.map { Int64($0.timeIntervalSince1970) },
                    title: item.title,
                    subtitle: item.subtitle,
                    favorite: item.favorite,
                    scope: urls.isEmpty ? nil : CXFScope(urls: urls),
                    credentials: creds,
                    tags: item.tags.isEmpty ? nil : item.tags
                )
            }
            return CXFAccount(
                id: Self.encodeBase64URLNoPad(acct.id),
                userName: acct.userName.isEmpty ? nil : acct.userName,
                email: acct.email.isEmpty ? nil : acct.email,
                fullName: acct.fullName,
                collections: nil,
                items: items
            )
        }
        return CXFExportDocument(
            version: CXFVersion(major: 1, minor: 0),
            exporterName: exported.exporterRelyingPartyIdentifier.isEmpty ? "com.apple.Passwords" : exported.exporterRelyingPartyIdentifier,
            exporterDisplayName: exported.exporterDisplayName.isEmpty ? "Apple Passwords" : exported.exporterDisplayName,
            timestamp: Int64(exported.timestamp.timeIntervalSince1970),
            accounts: accounts
        )
    }

    public static func encodeBase64URLNoPad(_ data: Data) -> String {
        data.base64EncodedString()
            .replacingOccurrences(of: "+", with: "-")
            .replacingOccurrences(of: "/", with: "_")
            .replacingOccurrences(of: "=", with: "")
    }

    public static func encodeBase32NoPad(_ data: Data) -> String {
        guard !data.isEmpty else { return "" }
        let alphabet = Array("ABCDEFGHIJKLMNOPQRSTUVWXYZ234567")
        var out = ""
        out.reserveCapacity((data.count * 8 + 4) / 5)
        var buffer: UInt32 = 0
        var bitsLeft = 0
        for byte in data {
            buffer = (buffer << 8) | UInt32(byte)
            bitsLeft += 8
            while bitsLeft >= 5 {
                let idx = Int((buffer >> UInt32(bitsLeft - 5)) & 0x1F)
                out.append(alphabet[idx])
                bitsLeft -= 5
            }
        }
        if bitsLeft > 0 {
            let idx = Int((buffer << UInt32(5 - bitsLeft)) & 0x1F)
            out.append(alphabet[idx])
        }
        return out
    }

    // MARK: Hub API Sync Operations

    /// Pushes a raw CXF JSON payload (from `ASCredentialImportManager`) to `POST /api/vault/import`
    /// using `format: "cxf"`, `source: "icloud"`, `onConflict: "merge"`, `autoApprove: false`.
    public func pushImportedCXFData(
        _ cxfData: Data,
        source: String = "icloud",
        dryRun: Bool = false
    ) async throws -> VaultCXPImportResponse {
        // Validate CXF schema before transmitting to Hub.
        _ = try decoder.decode(CXFExportDocument.self, from: cxfData)
        guard let content = String(data: cxfData, encoding: .utf8) else {
            throw CredentialExchangeBridgeError.invalidUTF8Payload
        }

        let payload = VaultCXPImportPayload(
            format: "cxf",
            source: source,
            onConflict: "merge",
            autoApprove: false,
            dryRun: dryRun,
            content: content
        )
        return try await postJSON(path: "/api/vault/import", body: payload, as: VaultCXPImportResponse.self)
    }

    /// Pushes a typed `CXFExportDocument` to Pebble Hub with deduplicated merge semantics.
    public func pushImportedCXFDocument(
        _ document: CXFExportDocument,
        source: String = "icloud",
        dryRun: Bool = false
    ) async throws -> VaultCXPImportResponse {
        let data = try makeExportManagerPayload(from: document)
        return try await pushImportedCXFData(data, source: source, dryRun: dryRun)
    }

    /// Pulls a FIDO CXF export from Pebble Hub (`POST /api/vault/export` with `format: "cxf"`).
    public func pullExportedCXFDocument(ownerAuthHeaders: [String: String]? = nil) async throws -> CXFExportDocument {
        let rawData = try await pullExportedCXFData(ownerAuthHeaders: ownerAuthHeaders)
        return try decoder.decode(CXFExportDocument.self, from: rawData)
    }

    /// Pulls raw UTF-8 CXF JSON data from Pebble Hub ready to hand off to `ASCredentialExportManager`.
    public func pullExportedCXFData(ownerAuthHeaders: [String: String]? = nil) async throws -> Data {
        let resp = try await postJSON(
            path: "/api/vault/export",
            body: VaultCXPExportPayload(format: "cxf"),
            headers: ownerAuthHeaders,
            as: VaultCXPExportResponse.self
        )
        guard let data = resp.content.data(using: .utf8) else {
            throw CredentialExchangeBridgeError.invalidUTF8Payload
        }
        return data
    }

    // MARK: Networking Helper

    private func postJSON<Body: Encodable, Resp: Decodable>(
        path: String,
        body: Body,
        headers: [String: String]? = nil,
        as responseType: Resp.Type
    ) async throws -> Resp {
        let endpoint = hubBaseURL.appendingPathComponent(path.trimmingCharacters(in: Self.slashCharSet))
        var request = URLRequest(url: endpoint)
        request.httpMethod = "POST"
        request.timeoutInterval = 65
        request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        request.setValue("application/json", forHTTPHeaderField: "Accept")
        request.setValue("apple-cxp-bridge", forHTTPHeaderField: "X-Pebble-Client")
        if let headers {
            for (k, v) in headers {
                request.setValue(v, forHTTPHeaderField: k)
            }
        }
        if !bearerToken.isEmpty {
            request.setValue("Bearer \(bearerToken)", forHTTPHeaderField: "Authorization")
        }
        request.httpBody = try encoder.encode(body)

        let (data, response) = try await session.data(for: request)
        let status = (response as? HTTPURLResponse)?.statusCode ?? 0
        guard (200..<300).contains(status) else {
            let msg = String(data: data, encoding: .utf8) ?? "Unexpected error"
            throw CredentialExchangeBridgeError.httpFailure(statusCode: status, message: msg)
        }
        return try decoder.decode(responseType, from: data.isEmpty ? Data("{}".utf8) : data)
    }
}
#endif

// MARK: - App-Wide Zero-CSV Apple Credential Exchange Coordinator

@MainActor @Observable
final class AppleCredentialExchangeCoordinator {
    static let shared = AppleCredentialExchangeCoordinator()
    static let activityTypeName = "ASCredentialExchangeActivity"
    static let importTokenUserInfoKey = "ASCredentialImportToken"

    /// In-memory CXF JSON received via OS-encrypted `ASCredentialImportManager`.
    /// Never persisted to disk and explicitly cleared after import or dismissal.
    var pendingCXFJSON: String? = nil
    var pendingItemCount: Int = 0
    var pendingExporterName: String = ""
    var isReceiving: Bool = false
    var lastError: String? = nil
    var shouldAutoOpenImportSheet: Bool = false

    static var supportsNativeDirectTransfer: Bool {
        if #available(iOS 26.0, macOS 26.0, *) {
            return true
        }
        return false
    }

    static func openApplePasswords() {
        openApplePasswordsApp()
    }

    static func extractToken(from userActivity: NSUserActivity) -> UUID? {
        guard userActivity.activityType == activityTypeName else { return nil }
        let rawValue: Any?
        #if canImport(AuthenticationServices)
        if #available(iOS 26.0, macOS 26.0, *) {
            rawValue = userActivity.userInfo?[ASCredentialImportToken] ?? userActivity.userInfo?[importTokenUserInfoKey]
        } else {
            rawValue = userActivity.userInfo?[importTokenUserInfoKey]
        }
        #else
        rawValue = userActivity.userInfo?[importTokenUserInfoKey]
        #endif
        if let uuid = rawValue as? UUID {
            return uuid
        }
        if let str = rawValue as? String {
            return UUID(uuidString: str.trimmingCharacters(in: .whitespacesAndNewlines))
        }
        return nil
    }

    @discardableResult
    func handleUserActivity(_ userActivity: NSUserActivity) -> Bool {
        guard userActivity.activityType == Self.activityTypeName else { return false }
        guard let token = Self.extractToken(from: userActivity) else {
            lastError = "Invalid credential exchange token"
            return true
        }
        shouldAutoOpenImportSheet = true
        NotificationCenter.default.post(name: .hubOpenVaultImport, object: nil)
        Task { @MainActor [weak self] in
            await self?.receiveCredentials(token: token)
        }
        return true
    }

    func receiveCredentials(token: UUID) async {
        guard !isReceiving else { return }
        isReceiving = true
        lastError = nil
        defer { isReceiving = false }
        #if canImport(AuthenticationServices)
        if #available(iOS 26.0, macOS 26.0, *) {
            do {
                let manager = ASCredentialImportManager()
                let exported = try await manager.importCredentials(token: token)
                let doc = CredentialExchangeBridge.convertExportedCredentialData(exported)
                try storeInMemoryDocument(doc)
            } catch {
                lastError = error.localizedDescription
            }
            return
        }
        #endif
        lastError = "Requires iOS 26 or macOS 26"
    }

    @available(iOS 26.0, macOS 26.0, *)
    func storeInMemoryDocument(_ document: CXFExportDocument) throws {
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys]
        let data = try encoder.encode(document)
        guard let text = String(data: data, encoding: .utf8) else {
            throw CredentialExchangeBridgeError.invalidUTF8Payload
        }
        pendingCXFJSON = text
        pendingItemCount = document.accounts.reduce(0) { $0 + $1.items.count }
        pendingExporterName = document.exporterDisplayName ?? document.exporterName
        shouldAutoOpenImportSheet = true
        lastError = nil
    }

    func clearPendingExchange() {
        pendingCXFJSON = nil
        pendingItemCount = 0
        pendingExporterName = ""
        lastError = nil
        shouldAutoOpenImportSheet = false
    }

    static func localizedBrowserError(_ error: Error, translate t: (String) -> String, ownerAuthFallback: (Error) -> String) -> String {
        if let hubErr = error as? HubError {
            switch hubErr.code {
            case "browser_keychain_denied": return t("vaultBrowserErrKeychainDenied")
            case "browser_keychain_locked": return t("vaultBrowserErrKeychainLocked")
            case "browser_keychain_not_found": return t("vaultBrowserErrKeychainNotFound")
            case "browser_app_bound_encryption": return t("vaultBrowserErrAppBound")
            case "browser_not_found": return t("vaultBrowserErrNotFound")
            case "browser_profile_not_found": return t("vaultBrowserErrProfileNotFound")
            case "browser_unsupported_os": return t("vaultBrowserErrUnsupportedOS")
            case "browser_decrypt_failed": return t("vaultBrowserErrDecryptFailed")
            default: break
            }
        }
        return ownerAuthFallback(error)
    }
}
