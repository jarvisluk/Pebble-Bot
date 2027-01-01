import CryptoKit; import Foundation
import Security
#if os(iOS)
import PebbleTunnelC
#else
import Darwin
#endif
struct HubError: LocalizedError, Equatable {
    static let codeAuthRevoked = "auth_revoked"
    static let codePeerTokenMismatch = "peer_token_mismatch"
    static let codeTunnelTransient = "tunnel_transient"
    static let codeTunnelTimeout = "tunnel_timeout"
    static let codeTunnelUnreachable = "tunnel_unreachable"
    static let codeTunnelRelayFailed = "tunnel_relay_failed"
    static let codeTunnelBadGateway = "tunnel_bad_gateway"
    static let codeWarmRouteAmbiguous = "warm_route_ambiguous"
    static let codeWorkspaceBoundToProject = "workspace_bound_to_project"
    static let codeDeviceGateAdminRequired = "device_gate_admin_required"
    static let codePeerProxyForbidden = "peer_proxy_forbidden"
    static let codeUnsupportedRemoteGateUpdate = "unsupported_remote_gate_update"
    static let codeVaultDuplicateDetected = "vault_duplicate_detected"
    static let codeOwnerAuthCancelled = "owner_auth_cancelled"
    static let codeOwnerAuthTimeout = "owner_auth_timeout"
    static let codeOwnerAuthFailed = "owner_auth_failed"
    static let codeOwnerAuthUnavailable = "owner_auth_unavailable"
    static let codeOwnerAuthLocked = "owner_auth_locked"
    static let codeOwnerAuthPINRequired = "owner_auth_pin_required"
    static let codeOwnerAuthInvalidPIN = "owner_auth_invalid_pin"
    static let codeOwnerAuthDeviceVerificationRequired = "owner_auth_device_verification_required"
    static let codeOwnerAuthUntrustedCaller = "owner_auth_untrusted_caller"
    private static let duplicateDecoderLock = NSLock()
    private static let duplicateDecoder = JSONDecoder()

    var message: String; var unauthorized = false; var status = 0; var code = ""; var detail: String? = nil; var peerId: String? = nil; var retryable: Bool? = nil; var retryAfterSec: Int? = nil; var conflicts: [String]? = nil; var files: [String]? = nil; var branch: String? = nil; var ownerClientId: String? = nil; var ownerClientName: String? = nil; var missingMediaIds: [String]? = nil; var vaultDuplicate: VaultDuplicateDetectedPayload? = nil
    var isOwnerAuthError: Bool {
        switch code {
        case Self.codeOwnerAuthCancelled, Self.codeOwnerAuthTimeout, Self.codeOwnerAuthFailed,
             Self.codeOwnerAuthUnavailable, Self.codeOwnerAuthLocked, Self.codeOwnerAuthPINRequired,
             Self.codeOwnerAuthInvalidPIN, Self.codeOwnerAuthDeviceVerificationRequired,
             Self.codeOwnerAuthUntrustedCaller:
            return true
        default:
            return false
        }
    }
    var requiresOwnerPIN: Bool { code == Self.codeOwnerAuthPINRequired || code == Self.codeOwnerAuthInvalidPIN }
    var requiresOnDeviceOwnerAuth: Bool { code == Self.codeOwnerAuthDeviceVerificationRequired }
    var isUnsupportedCapability: Bool { status == 404 || status == 405 || status == 501 || code == "capability_unsupported" }; var isUnlandedWorktreeChanges: Bool { code == "worktree_unlanded_changes" }; var isLandConflict: Bool { code == "land_conflict" || (status == 409 && !(conflicts ?? []).isEmpty) }; var isAttachmentExpired: Bool { status == 410 || code == "attachment_expired" }; var isWorkspaceBoundToProject: Bool { code == Self.codeWorkspaceBoundToProject || (status == 409 && message.contains(Self.codeWorkspaceBoundToProject)) }; var errorDescription: String? { message }
    var isPeerTokenMismatch: Bool { code == Self.codePeerTokenMismatch || code == "peer_unauthorized" }
    var isWarmRouteAmbiguous: Bool { code == Self.codeWarmRouteAmbiguous }
    var isTunnelTransient: Bool {
        if isWarmRouteAmbiguous { return false }
        return code == Self.codeTunnelTransient
            || code == Self.codeTunnelTimeout
            || code == Self.codeTunnelUnreachable
            || code == Self.codeTunnelRelayFailed
            || code == Self.codeTunnelBadGateway
            || status == 502 || status == 504
    }
    var isAuthRevoked: Bool {
        if code == Self.codeAuthRevoked { return true }
        if isPeerTokenMismatch || isTunnelTransient { return false }
        // legacy-compat: older backends return 401 with no structured code or legacy invalid_token/missing_token
        return (unauthorized || status == 401) && (code.isEmpty || code == "unauthorized" || code == "invalid_token" || code == "missing_token")
    }
    static func normalizeCode(_ raw: String) -> String {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmed == "peer_unauthorized" { return Self.codePeerTokenMismatch }
        return trimmed
    }
    static func fromHTTPResponse(status: Int, data: Data, response: HTTPURLResponse? = nil, defaultUnauthorizedMessage: String? = nil) -> HubError {
        let obj = (try? JSONSerialization.jsonObject(with: data)) as? [String: Any]; let rawMessage = (obj?["error"] as? String)?.trimmingCharacters(in: .whitespacesAndNewlines)
        let headerCode = Self.normalizeCode(response?.value(forHTTPHeaderField: "X-Pebble-Error-Code") ?? "")
        let bodyCode = Self.normalizeCode((obj?["code"] as? String) ?? "")
        let rawCode = !headerCode.isEmpty ? headerCode : bodyCode
        let headerPeerId = (response?.value(forHTTPHeaderField: "X-Pebble-Peer-Id") ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let bodyPeerId = ((obj?["peerId"] as? String) ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let resolvedPeerId = !headerPeerId.isEmpty ? headerPeerId : (bodyPeerId.isEmpty ? nil : bodyPeerId)
        let bodyRetryable = obj?["retryable"] as? Bool
        let conflicts = (obj?["conflicts"] as? [Any])?
            .compactMap { $0 as? String }
            .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
            .filter { !$0.isEmpty }
        let files = (obj?["files"] as? [Any])?
            .compactMap { $0 as? String }
            .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
            .filter { !$0.isEmpty }
        let missingMediaIds = (obj?["missingMediaIds"] as? [Any])?
            .compactMap { $0 as? String }
            .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
            .filter { !$0.isEmpty }
        let rawBranch = (obj?["branch"] as? String)?.trimmingCharacters(in: .whitespacesAndNewlines); let branch = (rawBranch?.isEmpty == false) ? rawBranch : nil; let rawOwnerId = (obj?["ownerClientId"] as? String)?.trimmingCharacters(in: .whitespacesAndNewlines); let ownerClientId = (rawOwnerId?.isEmpty == false) ? rawOwnerId : nil; let rawOwnerName = (obj?["ownerClientName"] as? String)?.trimmingCharacters(in: .whitespacesAndNewlines); let ownerClientName = (rawOwnerName?.isEmpty == false) ? rawOwnerName : nil
        let effectiveCode: String = { if !rawCode.isEmpty { return rawCode }; if status == 409, let conflicts, !conflicts.isEmpty { return "land_conflict" }; if status == 410 { return "attachment_expired" }; return "" }()
        let resolvedRetryable: Bool? = bodyRetryable ?? {
            if effectiveCode == Self.codePeerTokenMismatch || effectiveCode == Self.codeTunnelTransient || effectiveCode == Self.codeTunnelTimeout || effectiveCode == Self.codeTunnelUnreachable || effectiveCode == Self.codeTunnelRelayFailed || effectiveCode == Self.codeTunnelBadGateway { return true }
            if effectiveCode == Self.codeAuthRevoked { return false }
            return nil
        }()
        let rawDetail = (obj?["detail"] as? String)?.trimmingCharacters(in: .whitespacesAndNewlines)
        let resolvedDetail = (rawDetail?.isEmpty == false) ? rawDetail : nil
        let bodyRetryAfterSec: Int? = {
            if let v = obj?["retryAfterSec"] as? Int, v > 0 { return v }
            if let v = obj?["retryAfterSec"] as? Double, v > 0 { return Int(ceil(v)) }
            if let v = obj?["retryAfterSec"] as? NSNumber, v.intValue > 0 { return v.intValue }
            return nil
        }()
        let headerRetryAfterSec: Int? = {
            let raw = (response?.value(forHTTPHeaderField: "Retry-After") ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            if let v = Int(raw), v > 0 { return v }
            return nil
        }()
        let resolvedRetryAfterSec = bodyRetryAfterSec ?? headerRetryAfterSec
        let fallbackMsg = (status == 401 && defaultUnauthorizedMessage != nil) ? defaultUnauthorizedMessage! : "HTTP \(status)"
        var vaultDuplicate: VaultDuplicateDetectedPayload? = nil
        if status == 409 && effectiveCode == Self.codeVaultDuplicateDetected {
            Self.duplicateDecoderLock.lock()
            let decoded = try? Self.duplicateDecoder.decode(VaultDuplicateDetectedPayload.self, from: data)
            Self.duplicateDecoderLock.unlock()
            if let decoded, !decoded.candidates.isEmpty {
                vaultDuplicate = decoded
            }
        }
        return HubError(message: (rawMessage?.isEmpty == false) ? rawMessage! : fallbackMsg, unauthorized: status == 401, status: status, code: effectiveCode, detail: resolvedDetail, peerId: resolvedPeerId, retryable: resolvedRetryable, retryAfterSec: resolvedRetryAfterSec, conflicts: (conflicts?.isEmpty == false) ? conflicts : nil, files: (files?.isEmpty == false) ? files : nil, branch: branch, ownerClientId: ownerClientId, ownerClientName: ownerClientName, missingMediaIds: (missingMediaIds?.isEmpty == false) ? missingMediaIds : nil, vaultDuplicate: vaultDuplicate)
    }
}
func isIdempotentHTTPRequest(method: String, headers: [String: String]? = nil, body: [String: Any]? = nil) -> Bool {
    let upper = method.trimmingCharacters(in: .whitespacesAndNewlines).uppercased()
    if upper.isEmpty || upper == "GET" || upper == "HEAD" || upper == "PUT" || upper == "DELETE" { return true }
    if upper == "POST" {
        if let headers, let idem = headers.first(where: { $0.key.caseInsensitiveCompare("Idempotency-Key") == .orderedSame })?.value.trimmingCharacters(in: .whitespacesAndNewlines), !idem.isEmpty {
            return true
        }
        if let cid = (body?["clientMsgId"] as? String)?.trimmingCharacters(in: .whitespacesAndNewlines), !cid.isEmpty {
            return true
        }
    }
    return false
}
func isCancellationError(_ error: Error) -> Bool { if error is CancellationError { return true }; if let u = error as? URLError, u.code == .cancelled { return true }; let ns = error as NSError; return ns.domain == NSURLErrorDomain && ns.code == NSURLErrorCancelled }
func isRetryableUploadError(_ error: Error) -> Bool {
    if isCancellationError(error) { return false }
    if let e = error as? HubError {
        if e.isAuthRevoked { return false }
        if e.isPeerTokenMismatch || e.isTunnelTransient || e.code == "upload_interrupted" || e.code == "upload_timeout" { return true }
        if e.status == 0 || e.status == 408 || e.status == 429 || (500..<600).contains(e.status) { return true }
        return false
    }
    if let u = error as? URLError {
        switch u.code {
        case .timedOut, .networkConnectionLost, .cannotConnectToHost, .cannotFindHost, .dnsLookupFailed, .notConnectedToInternet, .badServerResponse, .cannotLoadFromNetwork, .secureConnectionFailed, .resourceUnavailable, .dataNotAllowed, .internationalRoamingOff:
            return true
        default:
            return false
        }
    }
    let ns = error as NSError
    if ns.domain == NSPOSIXErrorDomain { return true }
    return false
}
func isRetryableTunnelError(_ error: Error) -> Bool {
    if isCancellationError(error) { return false }
    if let e = error as? HubError {
        if e.isAuthRevoked || e.isWarmRouteAmbiguous { return false }
        if e.isPeerTokenMismatch || e.isTunnelTransient { return true }
        return false
    }
    if let u = error as? URLError {
        switch u.code {
        case .timedOut, .networkConnectionLost, .cannotConnectToHost:
            return true
        default:
            return false
        }
    }
    return false
}
func isDefinitelyPreExecutionError(_ error: Error) -> Bool {
    if let e = error as? HubError {
        return e.isPeerTokenMismatch
    }
    if let u = error as? URLError {
        switch u.code {
        case .cannotConnectToHost, .cannotFindHost, .dnsLookupFailed, .notConnectedToInternet:
            return true
        default:
            return false
        }
    }
    return false
}
private func localizedNetErr(_ key: String, fallbackKey: String = "netUnreachable") -> String {
    let primary = L.t(key)
    if primary != key { return primary }
    return L.t(fallbackKey)
}
func friendlyRawNetworkErrorKey(_ raw: String) -> String? {
    let lower = raw.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    guard !lower.isEmpty else { return nil }
    let looksLikeRaceChain = lower.contains("mdns:")
        || lower.contains("lan:")
        || lower.contains("wan:")
        || lower.contains("cgnat:")
        || lower.contains("tailcat:")
        || lower.contains("relay:")
        || lower.contains("all tunnel race candidates failed")
        || lower.contains("no dialable tunnel candidates")
        || lower.contains("no valid tunnel race candidates")
        || lower.contains("host health probe failed:")
        || lower.contains("host health probe timed out")
        || lower.contains("tailcat dial udp")
        || lower.contains("tailcat: server unreachable")
    let looksLikeTimeout = lower.contains("context deadline exceeded")
        || lower.contains("i/o timeout")
        || lower.contains("host health probe timed out")
        || lower.contains("etimedout")
    let looksLikeTransport = lower.contains("connection reset by peer")
        || lower.contains("broken pipe")
        || lower.contains("unexpected eof")
        || lower.contains("connection refused")
        || lower.contains("no route to host")
        || lower.contains("network is unreachable")
    if looksLikeRaceChain {
        if (lower.contains("relay:") || lower.contains("tailcat:")) && !looksLikeTimeout {
            return "netRelayFailed"
        }
        return "netTunnelUnavailable"
    }
    if looksLikeTimeout { return "netTimeout" }
    if looksLikeTransport { return "netTunnelUnavailable" }
    return nil
}
func errText(_ error: Error, _ fallback: String) -> String {
    if let e = error as? HubError {
        if let ownerAuthMsg = OwnerAuthErrorMapper.localizedMessage(for: e) { return ownerAuthMsg }
        if e.code == "control_held" {
            if let owner = e.ownerClientName?.trimmingCharacters(in: .whitespacesAndNewlines), !owner.isEmpty {
                return L.t("deskControlHeldBy", ["name": owner])
            }
            return L.t("deskControlHeld")
        }
        if e.code == "message_too_large" { return L.t("messageTooLarge") }
        if !e.code.isEmpty, let apiKey = apiErrorCodeToI18nKey(e.code) {
            let localized = L.t(apiKey)
            if localized != apiKey { return localized }
        }
        if e.isWorkspaceBoundToProject { return L.t("peerAuthorizedFolderBoundHint") }
        if e.code == "upload_timeout" || e.code == HubError.codeTunnelTimeout { return L.t("netTimeout") }
        if e.code == HubError.codeTunnelRelayFailed { return localizedNetErr("netRelayFailed") }
        if e.code == HubError.codeTunnelTransient || e.code == HubError.codeTunnelUnreachable { return localizedNetErr("netTunnelUnavailable") }
        if e.code == "upload_interrupted" || e.code == HubError.codeTunnelBadGateway { return L.t("netUnreachable") }
        if !e.code.isEmpty, let i18nKey = DesktopV2ErrorMapper.i18nKey(for: e.code) {
            let localized = L.t(i18nKey)
            if localized != i18nKey { return localized }
        }
        if !e.unauthorized, let rawKey = friendlyRawNetworkErrorKey(e.message) {
            return localizedNetErr(rawKey)
        }
        return e.message.isEmpty ? fallback : e.message
    }
    if let u = error as? URLError {
        switch u.code {
        case .timedOut: return L.t("netTimeout")
        case .notConnectedToInternet, .networkConnectionLost, .cannotConnectToHost, .cannotFindHost, .dnsLookupFailed: return L.t("netUnreachable")
        default: return fallback
        }
    }
    return fallback
}
func projectErrText(_ error: Error, fallback: String? = nil) -> String { let resolvedFallback = fallback ?? L.t("projectErrGeneric"); if let e = error as? HubError { let code = e.code.trimmingCharacters(in: .whitespacesAndNewlines); if !code.isEmpty { let key = "projectErr_\(code)"; if L.hasKey(key) { return L.t(key) } }; return e.message.isEmpty ? resolvedFallback : e.message }; return errText(error, resolvedFallback) }
private let urlQueryAllowedChars: CharacterSet = {
    var allowed = CharacterSet.alphanumerics
    allowed.insert(charactersIn: "-_.!~*'()")
    return allowed
}()
private let urlQueryAllowedASCII: [Bool] = {
    var t = [Bool](repeating: false, count: 128)
    for b in UInt8(ascii: "0")...UInt8(ascii: "9") { t[Int(b)] = true }
    for b in UInt8(ascii: "A")...UInt8(ascii: "Z") { t[Int(b)] = true }
    for b in UInt8(ascii: "a")...UInt8(ascii: "z") { t[Int(b)] = true }
    for b in "-_.!~*'()".utf8 { t[Int(b)] = true }
    return t
}()
private let urlHexUpper: [UInt8] = Array("0123456789ABCDEF".utf8)
func enc(_ s: String) -> String {
    let utf8 = s.utf8
    var needsEncode = false
    for b in utf8 {
        if b >= 128 {
            return s.addingPercentEncoding(withAllowedCharacters: urlQueryAllowedChars) ?? s
        }
        if !urlQueryAllowedASCII[Int(b)] {
            needsEncode = true
        }
    }
    if !needsEncode { return s }
    var out: [UInt8] = []
    out.reserveCapacity(utf8.count + 16)
    for b in utf8 {
        if urlQueryAllowedASCII[Int(b)] {
            out.append(b)
        } else {
            out.append(0x25) // '%'
            out.append(urlHexUpper[Int(b >> 4)])
            out.append(urlHexUpper[Int(b & 0x0F)])
        }
    }
    return String(decoding: out, as: UTF8.self)
}
private func stripCRAndLF(_ s: String) -> String {
    guard s.contains("\r") || s.contains("\n") else { return s }
    return String(s.unicodeScalars.filter { $0 != "\r" && $0 != "\n" })
}
private func hasHTTPPrefixCaseInsensitive(_ s: String) -> Bool {
    let utf8 = s.utf8
    guard utf8.count >= 7 else { return false }
    var it = utf8.makeIterator()
    func lower(_ b: UInt8) -> UInt8 { (b >= 65 && b <= 90) ? (b + 32) : b }
    guard lower(it.next()!) == 104, lower(it.next()!) == 116, lower(it.next()!) == 116, lower(it.next()!) == 112 else { return false }
    let fifth = it.next()!
    if fifth == 58 { // ://
        return it.next() == 47 && it.next() == 47
    }
    if lower(fifth) == 115 { // s://
        return it.next() == 58 && it.next() == 47 && it.next() == 47
    }
    return false
}
struct NormalizedAddress { var cleanAddress: String; var token: String; var isTailcat: Bool; var isTailscale: Bool; var isMesh: Bool = false; var isInvite: Bool = false }
func normalizeAddress(_ raw: String) -> NormalizedAddress {
    let trimmed = stripCRAndLF(raw.trimmingCharacters(in: .whitespacesAndNewlines))
    var base = trimmed; var token = ""
    if let hash = trimmed.firstIndex(of: "#") { base = String(trimmed[..<hash]); let frag = trimmed[trimmed.index(after: hash)...]; for part in frag.split(separator: "&") { let kv = part.split(separator: "=", maxSplits: 1, omittingEmptySubsequences: false); let k = String(kv[0]).removingPercentEncoding ?? String(kv[0]); if k == "token" { let v = kv.count > 1 ? String(kv[1]).replacingOccurrences(of: "+", with: "%20") : ""; token = (v.removingPercentEncoding ?? v).trimmingCharacters(in: .whitespaces); break } } }
    let s = base.trimmingCharacters(in: .whitespacesAndNewlines); let lower = s.lowercased(); if lower.hasPrefix("pebble://join") || lower.hasPrefix("bothub://join") { return NormalizedAddress(cleanAddress: trimmed, token: token, isTailcat: false, isTailscale: false, isMesh: false, isInvite: true) }; if PebbleMeshURL.isAnyMesh(s) { return NormalizedAddress(cleanAddress: s, token: token, isTailcat: false, isTailscale: false, isMesh: true, isInvite: false) }; if lower.hasPrefix("tailcat://") { return NormalizedAddress(cleanAddress: s, token: token, isTailcat: true, isTailscale: false) }; if lower.hasPrefix("tailscale://") { return NormalizedAddress(cleanAddress: s, token: token, isTailcat: false, isTailscale: true) }; if s.isEmpty { return NormalizedAddress(cleanAddress: "", token: token, isTailcat: false, isTailscale: false) }
    var withProto = hasHTTPPrefixCaseInsensitive(s) ? s : "http://\(s)"
    while withProto.hasSuffix("/") { withProto.removeLast() }
    return NormalizedAddress(cleanAddress: withProto, token: token, isTailcat: false, isTailscale: false)
}
private let pairingTokenAllowedChars = CharacterSet(charactersIn: "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-._~")
func stripLinkFragment(_ raw: String) -> String {
    let trimmed = stripCRAndLF(raw.trimmingCharacters(in: .whitespacesAndNewlines))
    if let hash = trimmed.firstIndex(of: "#") { return String(trimmed[..<hash]).trimmingCharacters(in: .whitespacesAndNewlines) }; return trimmed
}
func maskedPairingLink(_ baseLink: String) -> String { let base = stripLinkFragment(baseLink); return base.isEmpty ? "" : "\(base)#token=••••••••" }
func buildPairingLink(_ baseLink: String, token: String) -> String? { let base = stripLinkFragment(baseLink); let tok = token.trimmingCharacters(in: .whitespacesAndNewlines); guard !base.isEmpty, !tok.isEmpty else { return nil }; let encoded = tok.addingPercentEncoding(withAllowedCharacters: pairingTokenAllowedChars) ?? tok; return "\(base)#token=\(encoded)" }
let hubAPISession: URLSession = { let cfg = URLSessionConfiguration.ephemeral; cfg.httpShouldSetCookies = false; cfg.httpCookieAcceptPolicy = .never; cfg.httpCookieStorage = nil; cfg.urlCache = nil; cfg.urlCredentialStorage = nil; cfg.httpMaximumConnectionsPerHost = 24; cfg.timeoutIntervalForRequest = 3600; return URLSession(configuration: cfg) }()
let hubUploadSession: URLSession = { let cfg = URLSessionConfiguration.ephemeral; cfg.httpShouldSetCookies = false; cfg.httpCookieAcceptPolicy = .never; cfg.httpCookieStorage = nil; cfg.urlCache = nil; cfg.urlCredentialStorage = nil; cfg.httpMaximumConnectionsPerHost = 6; cfg.timeoutIntervalForRequest = 120; cfg.timeoutIntervalForResource = 600; return URLSession(configuration: cfg) }()
let hubEventSession: URLSession = { let cfg = URLSessionConfiguration.ephemeral; cfg.httpShouldSetCookies = false; cfg.httpCookieAcceptPolicy = .never; cfg.httpCookieStorage = nil; cfg.urlCache = nil; cfg.urlCredentialStorage = nil; cfg.httpMaximumConnectionsPerHost = 4; cfg.timeoutIntervalForRequest = 50; return URLSession(configuration: cfg) }()
let hubWebSocketSession: URLSession = { let cfg = URLSessionConfiguration.ephemeral; cfg.httpShouldSetCookies = false; cfg.httpCookieAcceptPolicy = .never; cfg.httpCookieStorage = nil; cfg.urlCache = nil; cfg.urlCredentialStorage = nil; cfg.httpMaximumConnectionsPerHost = 16; return URLSession(configuration: cfg) }()
final class HubWebSocketTaskDelegate: NSObject, URLSessionWebSocketDelegate, @unchecked Sendable {
    private let onOpenHandler: @Sendable () -> Void; private let onCloseHandler: (@Sendable (URLSessionWebSocketTask.CloseCode, String?) -> Void)?
    init(onOpen: @escaping @Sendable () -> Void, onClose: (@Sendable (URLSessionWebSocketTask.CloseCode, String?) -> Void)? = nil) { self.onOpenHandler = onOpen; self.onCloseHandler = onClose }
    func urlSession(_ session: URLSession, webSocketTask: URLSessionWebSocketTask, didOpenWithProtocol protocol: String?) { onOpenHandler() }
    func urlSession(_ session: URLSession, webSocketTask: URLSessionWebSocketTask, didCloseWith closeCode: URLSessionWebSocketTask.CloseCode, reason: Data?) { let reasonStr = reason.flatMap { String(data: $0, encoding: .utf8) }; onCloseHandler?(closeCode, reasonStr) }
}
struct APIClient {
    var base: String; var token: String
    private static let appVersion: String = (Bundle.main.infoDictionary?["CFBundleShortVersionString"] as? String) ?? "0.1.0"
    private static let protocolHeaderValue: String = "\(ClientProtocol.current)"
    static func attachClientHeaders(_ req: inout URLRequest) { req.setValue(protocolHeaderValue, forHTTPHeaderField: "X-Pebble-Protocol"); req.setValue("apple", forHTTPHeaderField: "X-Pebble-Client"); req.setValue("pebble", forHTTPHeaderField: "X-Pebble-App"); req.setValue(appVersion, forHTTPHeaderField: "X-Pebble-Version"); req.setValue(platformDesktopClientName, forHTTPHeaderField: "X-Pebble-Client-Platform"); if platformCanHostLocalDesktop { let ident = PlatformDesktopIdentityStore.shared.snapshot(); if !ident.hostId.isEmpty { req.setValue(ident.hostId, forHTTPHeaderField: "X-Pebble-Client-Host-Id") }; if !ident.nodeId.isEmpty { req.setValue(ident.nodeId, forHTTPHeaderField: "X-Pebble-Client-Node-Id") } } }
    func resolveRequestTarget(_ path: String, requireSameOrigin: Bool = false) throws -> ResolvedAPIRequestTarget { switch resolveAPIRequestTarget(base: base, path: path, requireSameOrigin: requireSameOrigin) { case .success(let target): return target; case .failure(.crossOriginRejected): throw HubError(message: "Cross-origin URL rejected", status: 403, code: "cross_origin_rejected"); case .failure(.invalidAddress): throw HubError(message: L.t("enterValidAddr")) } }
    func buildRequest(_ path: String, method: String = "GET", body: [String: Any]? = nil, headers: [String: String]? = nil, timeout: TimeInterval = 45, requireSameOrigin: Bool = false) throws -> URLRequest { let target = try resolveRequestTarget(path, requireSameOrigin: requireSameOrigin); var req = URLRequest(url: target.url); req.httpMethod = method; req.timeoutInterval = timeout; Self.attachClientHeaders(&req); if let headers { for (k, v) in headers { req.setValue(v, forHTTPHeaderField: k) } }; if let body { req.setValue("application/json", forHTTPHeaderField: "Content-Type"); if req.value(forHTTPHeaderField: "Idempotency-Key") == nil, let cid = (body["clientMsgId"] as? String)?.trimmingCharacters(in: .whitespacesAndNewlines), !cid.isEmpty { req.setValue(cid, forHTTPHeaderField: "Idempotency-Key") }; req.httpBody = try JSONSerialization.data(withJSONObject: body) }; if !token.isEmpty && target.attachAuth { req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization") }; return req }
    func raw(_ path: String, method: String = "GET", body: [String: Any]? = nil, headers: [String: String]? = nil, timeout: TimeInterval = 45, requireSameOrigin: Bool = false) async throws -> Data { let req = try buildRequest(path, method: method, body: body, headers: headers, timeout: timeout, requireSameOrigin: requireSameOrigin); let (data, resp) = try await hubAPISession.data(for: req); let httpResp = resp as? HTTPURLResponse; let code = httpResp?.statusCode ?? 0; if !(200..<300).contains(code) { throw HubError.fromHTTPResponse(status: code, data: data, response: httpResp, defaultUnauthorizedMessage: L.t("invalidTokenErr")) }; return data }
    private static let emptyJSONObjectData = Data("{}".utf8)
    func call<T: Decodable>(_ path: String, method: String = "GET", body: [String: Any]? = nil, headers: [String: String]? = nil, timeout: TimeInterval = 45, as: T.Type = T.self) async throws -> T { let data = try await raw(path, method: method, body: body, headers: headers, timeout: timeout); return try SharedJSONCodec.decode(T.self, from: data.isEmpty ? Self.emptyJSONObjectData : data) }
    enum MessagesFetchResult {
        case notModified(etag: String)
        case modified(messages: [ChatMessage], etag: String, delta: Bool = false, hasMoreBefore: Bool? = nil, hasMoreAfter: Bool? = nil, oldestId: String? = nil, newestId: String? = nil)
    }
    enum BootstrapFetchResult {
        case notModified(etag: String)
        case modified(bootstrap: BootstrapResp, etag: String)
    }
    enum ProjectsFetchResult {
        case notModified(etag: String)
        case modified(projects: [ProjectItem], etag: String)
    }
    func fetchBootstrapConditional(activeBot: String? = nil, messagesLimit: Int = 200, activeBotEtag: String = "", activeBotAfterId: String = "", ifNoneMatch: String = "", timeout: TimeInterval = 45) async throws -> BootstrapFetchResult {
        var params: [String] = []
        if let activeBot, !activeBot.isEmpty {
            params.append("activeBot=\(enc(activeBot))")
            params.append("messagesLimit=\(messagesLimit)")
            if !activeBotEtag.isEmpty { params.append("activeBotEtag=\(enc(activeBotEtag))") }
            if !activeBotAfterId.isEmpty { params.append("activeBotAfterId=\(enc(activeBotAfterId))") }
        }
        let qs = params.isEmpty ? "" : "?" + params.joined(separator: "&")
        var req = try buildRequest("/api/bootstrap\(qs)", timeout: timeout)
        req.cachePolicy = .reloadIgnoringLocalCacheData
        if !ifNoneMatch.isEmpty { req.setValue(ifNoneMatch, forHTTPHeaderField: "If-None-Match") }
        let (data, resp) = try await hubAPISession.data(for: req)
        let httpResp = resp as? HTTPURLResponse
        let code = httpResp?.statusCode ?? 0
        if code == 401 { throw HubError.fromHTTPResponse(status: 401, data: data, response: httpResp, defaultUnauthorizedMessage: L.t("invalidTokenErr")) }
        let responseEtag = httpResp?.value(forHTTPHeaderField: "ETag") ?? ""
        if code == 304 { return .notModified(etag: responseEtag.isEmpty ? ifNoneMatch : responseEtag) }
        if !(200..<300).contains(code) { throw HubError.fromHTTPResponse(status: code, data: data, response: httpResp) }
        let decoded = try SharedJSONCodec.decode(BootstrapResp.self, from: data.isEmpty ? Self.emptyJSONObjectData : data)
        return .modified(bootstrap: decoded, etag: responseEtag)
    }
    func fetchBootstrap(activeBot: String? = nil, messagesLimit: Int = 200, activeBotEtag: String = "", activeBotAfterId: String = "", timeout: TimeInterval = 45) async throws -> BootstrapResp {
        let res = try await fetchBootstrapConditional(activeBot: activeBot, messagesLimit: messagesLimit, activeBotEtag: activeBotEtag, activeBotAfterId: activeBotAfterId, ifNoneMatch: "", timeout: timeout)
        switch res {
        case .modified(let boot, _): return boot
        case .notModified: return try await call("/api/bootstrap", timeout: timeout)
        }
    }
    func fetchMessages(botId: String, limit: Int = 200, etag: String = "", afterId: String = "") async throws -> MessagesFetchResult {
        let afterParam = (!afterId.isEmpty && !etag.isEmpty) ? "&afterId=\(enc(afterId))" : ""
        var req = try buildRequest("/api/bots/\(enc(botId))/messages?limit=\(limit)\(afterParam)"); req.cachePolicy = .reloadIgnoringLocalCacheData; if !etag.isEmpty { req.setValue(etag, forHTTPHeaderField: "If-None-Match") }; let (data, resp) = try await hubAPISession.data(for: req); let httpResp = resp as? HTTPURLResponse; let code = httpResp?.statusCode ?? 0; if code == 401 { throw HubError.fromHTTPResponse(status: 401, data: data, response: httpResp, defaultUnauthorizedMessage: L.t("invalidTokenErr")) }; let responseEtag = httpResp?.value(forHTTPHeaderField: "ETag") ?? ""; if code == 304 { return .notModified(etag: responseEtag.isEmpty ? etag : responseEtag) }; if !(200..<300).contains(code) { throw HubError.fromHTTPResponse(status: code, data: data, response: httpResp) }; let decoded = try SharedJSONCodec.decode(MessagesResp.self, from: data.isEmpty ? Self.emptyJSONObjectData : data); return .modified(messages: decoded.messages ?? [], etag: responseEtag, delta: decoded.delta == true, hasMoreBefore: decoded.hasMoreBefore, hasMoreAfter: decoded.hasMoreAfter, oldestId: decoded.oldestId, newestId: decoded.newestId)
    }
    func fetchMessagesPage(
        botId: String,
        beforeId: String? = nil,
        afterId: String? = nil,
        direction: String? = nil,
        aroundId: String? = nil,
        limit: Int? = nil,
        before: Int? = nil,
        after: Int? = nil
    ) async throws -> MessagesResp {
        var params: [String] = []
        if let beforeId, !beforeId.isEmpty { params.append("beforeId=\(enc(beforeId))") }
        if let afterId, !afterId.isEmpty { params.append("afterId=\(enc(afterId))") }
        if let direction, !direction.isEmpty { params.append("direction=\(enc(direction))") }
        if let aroundId, !aroundId.isEmpty { params.append("aroundId=\(enc(aroundId))") }
        if let limit, limit > 0 { params.append("limit=\(limit)") }
        if let before, before > 0 { params.append("before=\(before)") }
        if let after, after > 0 { params.append("after=\(after)") }
        let qs = params.isEmpty ? "" : "?" + params.joined(separator: "&")
        return try await call("/api/bots/\(enc(botId))/messages\(qs)", timeout: 30)
    }
    func markBotRead(
        botId: String,
        lastReadMsgId: String? = nil,
        lastReadAt: String? = nil,
        unread: Bool = false
    ) async throws -> BotReadPayload {
        var body: [String: Any] = [:]
        if let lastReadMsgId, !lastReadMsgId.isEmpty { body["lastReadMsgId"] = lastReadMsgId }
        if let lastReadAt, !lastReadAt.isEmpty { body["lastReadAt"] = lastReadAt }
        if unread { body["unread"] = true }
        return try await call("/api/bots/\(enc(botId))/read", method: "PUT", body: body, timeout: 15)
    }
    func putPresence(
        clientId: String,
        deviceId: String,
        platform: String,
        activeBotId: String,
        focused: Bool
    ) async throws {
        var body: [String: Any] = [
            "clientId": clientId,
            "platform": platform,
            "focused": focused,
        ]
        if !deviceId.isEmpty { body["deviceId"] = deviceId }
        if !activeBotId.isEmpty { body["activeBotId"] = activeBotId }
        _ = try await raw("/api/presence", method: "PUT", body: body, timeout: 10)
    }
    func triggerComposerPrediction(
        botId: String,
        sessionId: String? = nil
    ) async throws -> ComposerPredictionTriggerResponse {
        var body: [String: Any] = [:]
        if let sid = sessionId?.trimmingCharacters(in: .whitespacesAndNewlines), !sid.isEmpty {
            body["sessionId"] = sid
        }
        return try await call("/api/bots/\(enc(botId))/composer-prediction/trigger", method: "POST", body: body, timeout: 15)
    }
    func searchGlobalMessages(
        query: String,
        limit: Int = 20,
        before: String? = nil,
        botId: String? = nil,
        maxChars: Int = 140
    ) async throws -> ChatHistorySearchResp {
        var params: [String] = ["q=\(enc(query))"]
        if limit > 0 { params.append("limit=\(limit)") }
        if maxChars > 0 { params.append("maxChars=\(maxChars)") }
        if let before, !before.isEmpty { params.append("before=\(enc(before))") }
        if let botId, !botId.isEmpty { params.append("botId=\(enc(botId))") }
        return try await call("/api/search/messages?" + params.joined(separator: "&"), timeout: 20)
    }
    func deleteStagedAttachment(botId: String, attachmentId: String) async { guard !botId.isEmpty, !attachmentId.isEmpty else { return }; let _: OkResp? = try? await call("/api/bots/\(enc(botId))/attachments/\(enc(attachmentId))", method: "DELETE", timeout: 15) }
    private static let uploadChunkThresholdBytes = 2 * 1024 * 1024
    private static let uploadChunkFallbackMinBytes = 256 * 1024
    private static let uploadDefaultChunkBytes = 1 * 1024 * 1024
    private static let uploadMaxAttempts = 4
    private static func uploadBackoffNanos(attempt: Int) -> UInt64 {
        let baseMs = min(5_000.0, 800.0 * Double(1 << min(max(0, attempt), 4)))
        let jitterMs = Double.random(in: 0...(baseMs * 0.15))
        return UInt64((baseMs + jitterMs) * 1_000_000.0)
    }
    private func tryCheckAttachmentHash(botId: String, sha256Hex: String, filename: String, size: Int) async -> InboundAttachmentResponse? {
        guard !sha256Hex.isEmpty, size > 0 else { return nil }
        let checkBody: [String: Any] = ["sha256": sha256Hex, "filename": filename, "size": size]
        if let chk: AttachmentHashCheckResponse = try? await call("/api/bots/\(enc(botId))/attachments/check", method: "POST", body: checkBody, timeout: 15), chk.hit, let hitAtt = chk.attachment {
            return hitAtt
        }
        return nil
    }
    private func parseUploadReceivedBytes(_ data: Data) -> Int? {
        guard let obj = (try? JSONSerialization.jsonObject(with: data)) as? [String: Any] else { return nil }
        if let n = obj["receivedBytes"] as? Int { return n }
        if let num = obj["receivedBytes"] as? NSNumber { return num.intValue }
        return nil
    }
    func uploadAttachmentSmart(botId: String, data: Data, filename: String, mimeType: String, onProgress: (@Sendable (Double) -> Void)? = nil) async throws -> InboundAttachmentResponse {
        let digestHex = await Task.detached(priority: .userInitiated) { sha256Hex(data) }.value
        if let hitAtt = await tryCheckAttachmentHash(botId: botId, sha256Hex: digestHex, filename: filename, size: data.count) {
            onProgress?(100)
            return hitAtt
        }
        try Task.checkCancellation()
        if data.count > Self.uploadChunkThresholdBytes {
            return try await uploadAttachmentChunked(botId: botId, data: data, filename: filename, sha256Hex: digestHex, onProgress: onProgress)
        }
        let path = "/api/bots/\(enc(botId))/attachments"
        var lastErr: Error?
        for attempt in 0..<Self.uploadMaxAttempts {
            try Task.checkCancellation()
            do {
                let res = try await uploadAttachment(path, data: data, filename: filename, mimeType: mimeType, forceCloseConnection: attempt > 0)
                onProgress?(100)
                return res
            } catch {
                lastErr = error
                if attempt + 1 >= Self.uploadMaxAttempts || !isRetryableUploadError(error) { throw error }
                if let hitAtt = await tryCheckAttachmentHash(botId: botId, sha256Hex: digestHex, filename: filename, size: data.count) {
                    onProgress?(100)
                    return hitAtt
                }
                try await Task.sleep(nanoseconds: Self.uploadBackoffNanos(attempt: attempt))
                if data.count > Self.uploadChunkFallbackMinBytes {
                    return try await uploadAttachmentChunked(botId: botId, data: data, filename: filename, sha256Hex: digestHex, onProgress: onProgress)
                }
            }
        }
        throw lastErr ?? HubError(message: L.t("uploadFailed"))
    }
    private func uploadAttachmentChunked(botId: String, data: Data, filename: String, sha256Hex: String, onProgress: (@Sendable (Double) -> Void)?) async throws -> InboundAttachmentResponse {
        let base = "/api/bots/\(enc(botId))/attachments/uploads"
        var sessionRestarts = 0
        while true {
            try Task.checkCancellation()
            var initSessOpt: ChunkedUploadSessionResponse?
            var initErr: Error?
            for attempt in 0..<Self.uploadMaxAttempts {
                try Task.checkCancellation()
                do {
                    let target = try resolveRequestTarget(base, requireSameOrigin: true)
                    var req = URLRequest(url: target.url)
                    req.httpMethod = "POST"
                    req.timeoutInterval = 30
                    Self.attachClientHeaders(&req)
                    req.setValue("application/json", forHTTPHeaderField: "Content-Type")
                    if attempt > 0 { req.setValue("close", forHTTPHeaderField: "Connection") }
                    if !token.isEmpty && target.attachAuth { req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization") }
                    req.httpBody = try JSONSerialization.data(withJSONObject: ["filename": filename, "size": data.count, "sha256": sha256Hex])
                    let (respData, resp) = try await hubUploadSession.data(for: req)
                    let httpResp = resp as? HTTPURLResponse
                    let code = httpResp?.statusCode ?? 0
                    if !(200..<300).contains(code) { throw HubError.fromHTTPResponse(status: code, data: respData, response: httpResp, defaultUnauthorizedMessage: L.t("invalidTokenErr")) }
                    initSessOpt = try SharedJSONCodec.decode(ChunkedUploadSessionResponse.self, from: respData)
                    break
                } catch {
                    initErr = error
                    if attempt + 1 >= Self.uploadMaxAttempts || !isRetryableUploadError(error) { throw error }
                    try await Task.sleep(nanoseconds: Self.uploadBackoffNanos(attempt: attempt))
                }
            }
            guard let initSess = initSessOpt else { throw initErr ?? HubError(message: L.t("uploadFailed")) }
            let uploadId = initSess.uploadId
            let chunkSize = max(256 * 1024, initSess.chunkSize ?? Self.uploadDefaultChunkBytes)
            var offset = 0
            var restartSession = false
            func abortRemote() async { let _: OkResp? = try? await call("\(base)/\(enc(uploadId))", method: "DELETE", timeout: 10) }
            do {
                while offset < data.count {
                    try Task.checkCancellation()
                    let end = min(data.count, offset + chunkSize)
                    let slice = data[offset..<end]
                    var chunkCommitted = false
                    var lastChunkErr: Error?
                    for attempt in 0..<Self.uploadMaxAttempts {
                        try Task.checkCancellation()
                        do {
                            let target = try resolveRequestTarget("\(base)/\(enc(uploadId))?offset=\(offset)", requireSameOrigin: true)
                            var req = URLRequest(url: target.url)
                            req.httpMethod = "PUT"
                            req.timeoutInterval = 90
                            Self.attachClientHeaders(&req)
                            req.setValue("application/octet-stream", forHTTPHeaderField: "Content-Type")
                            if attempt > 0 { req.setValue("close", forHTTPHeaderField: "Connection") }
                            if !token.isEmpty && target.attachAuth { req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization") }
                            req.httpBody = Data(slice)
                            let (respData, resp) = try await hubUploadSession.data(for: req)
                            let httpResp = resp as? HTTPURLResponse
                            let code = httpResp?.statusCode ?? 0
                            if code == 401 { throw HubError.fromHTTPResponse(status: 401, data: respData, response: httpResp, defaultUnauthorizedMessage: L.t("invalidTokenErr")) }
                            if code == 409, let serverOff = parseUploadReceivedBytes(respData), (0...data.count).contains(serverOff), serverOff != offset {
                                offset = serverOff
                                let pct = min(99.0, Double(offset) * 100.0 / Double(data.count))
                                onProgress?(pct)
                                chunkCommitted = true
                                break
                            }
                            if code == 404 && sessionRestarts < 1 {
                                sessionRestarts += 1
                                restartSession = true
                                break
                            }
                            if !(200..<300).contains(code) { throw HubError.fromHTTPResponse(status: code, data: respData, response: httpResp) }
                            if let serverOff = parseUploadReceivedBytes(respData), serverOff >= end, serverOff <= data.count {
                                offset = serverOff
                            } else {
                                offset = end
                            }
                            let pct = min(99.0, Double(offset) * 100.0 / Double(data.count))
                            onProgress?(pct)
                            chunkCommitted = true
                            break
                        } catch {
                            lastChunkErr = error
                            if attempt + 1 >= Self.uploadMaxAttempts || !isRetryableUploadError(error) { throw error }
                            try await Task.sleep(nanoseconds: Self.uploadBackoffNanos(attempt: attempt))
                        }
                    }
                    if restartSession { break }
                    if !chunkCommitted { throw lastChunkErr ?? HubError(message: L.t("uploadFailed")) }
                }
                if restartSession { continue }
                var completeErr: Error?
                for attempt in 0..<Self.uploadMaxAttempts {
                    try Task.checkCancellation()
                    do {
                        let target = try resolveRequestTarget("\(base)/\(enc(uploadId))/complete", requireSameOrigin: true)
                        var req = URLRequest(url: target.url)
                        req.httpMethod = "POST"
                        req.timeoutInterval = 120
                        Self.attachClientHeaders(&req)
                        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
                        if attempt > 0 { req.setValue("close", forHTTPHeaderField: "Connection") }
                        if !token.isEmpty && target.attachAuth { req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization") }
                        req.httpBody = Self.emptyJSONObjectData
                        let (respData, resp) = try await hubUploadSession.data(for: req)
                        let code = (resp as? HTTPURLResponse)?.statusCode ?? 0
                        if code == 401 { throw HubError(message: L.t("invalidTokenErr"), unauthorized: true, status: 401) }
                        if !(200..<300).contains(code) { throw HubError.fromHTTPResponse(status: code, data: respData) }
                        let done = try SharedJSONCodec.decode(InboundAttachmentResponse.self, from: respData)
                        onProgress?(100)
                        return done
                    } catch {
                        completeErr = error
                        if let hitAtt = await tryCheckAttachmentHash(botId: botId, sha256Hex: sha256Hex, filename: filename, size: data.count) {
                            onProgress?(100)
                            return hitAtt
                        }
                        if attempt + 1 >= Self.uploadMaxAttempts || !isRetryableUploadError(error) { throw error }
                        try await Task.sleep(nanoseconds: Self.uploadBackoffNanos(attempt: attempt))
                    }
                }
                throw completeErr ?? HubError(message: L.t("uploadFailed"))
            } catch {
                if Task.isCancelled { await abortRemote() }
                else if isRetryableUploadError(error), let hitAtt = await tryCheckAttachmentHash(botId: botId, sha256Hex: sha256Hex, filename: filename, size: data.count) {
                    onProgress?(100)
                    return hitAtt
                }
                throw error
            }
        }
    }
    func uploadAttachment(_ path: String, data: Data, filename: String, mimeType: String, forceCloseConnection: Bool = false) async throws -> InboundAttachmentResponse {
        let target = try resolveRequestTarget(path, requireSameOrigin: true); let boundary = "Boundary-\(UUID().uuidString)"; var req = URLRequest(url: target.url); req.httpMethod = "POST"; req.timeoutInterval = 120; Self.attachClientHeaders(&req); req.setValue("multipart/form-data; boundary=\(boundary)", forHTTPHeaderField: "Content-Type"); if forceCloseConnection { req.setValue("close", forHTTPHeaderField: "Connection") }; if !token.isEmpty && target.attachAuth { req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization") }; let safeFilename = filename.replacingOccurrences(of: "\"", with: "_")
        let body = await Task.detached(priority: .userInitiated) { var buf = Data(); buf.reserveCapacity(data.count + 256); buf.append("--\(boundary)\r\n".data(using: .utf8)!); buf.append("Content-Disposition: form-data; name=\"file\"; filename=\"\(safeFilename)\"\r\n".data(using: .utf8)!); buf.append("Content-Type: \(mimeType)\r\n\r\n".data(using: .utf8)!); buf.append(data); buf.append("\r\n--\(boundary)--\r\n".data(using: .utf8)!); return buf }.value
        req.httpBody = body; let (respData, resp) = try await hubUploadSession.data(for: req); let httpResp = resp as? HTTPURLResponse; let code = httpResp?.statusCode ?? 0; if !(200..<300).contains(code) { throw HubError.fromHTTPResponse(status: code, data: respData, response: httpResp, defaultUnauthorizedMessage: L.t("invalidTokenErr")) }; return try SharedJSONCodec.decode(InboundAttachmentResponse.self, from: respData)
    }
    func transcribeVoice(audio: Data, filename: String, mimeType: String, language: String, hotwords: [String]) async throws -> VoiceTranscribeResult {
        let target = try resolveRequestTarget("/api/voice/transcribe", requireSameOrigin: true)
        let boundary = "Boundary-\(UUID().uuidString)"
        var req = URLRequest(url: target.url)
        req.httpMethod = "POST"
        req.timeoutInterval = 65
        Self.attachClientHeaders(&req)
        req.setValue("multipart/form-data; boundary=\(boundary)", forHTTPHeaderField: "Content-Type")
        if !token.isEmpty && target.attachAuth {
            req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        }
        let safeFilename = filename.replacingOccurrences(of: "\"", with: "_")
        let cleanLang = language.trimmingCharacters(in: .whitespacesAndNewlines)
        let cleanHotwords = hotwords.map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }.filter { !$0.isEmpty }.joined(separator: ", ")
        let body = await Task.detached(priority: .userInitiated) {
            var buf = Data()
            buf.reserveCapacity(audio.count + 512)
            buf.append("--\(boundary)\r\n".data(using: .utf8)!)
            buf.append("Content-Disposition: form-data; name=\"file\"; filename=\"\(safeFilename)\"\r\n".data(using: .utf8)!)
            buf.append("Content-Type: \(mimeType)\r\n\r\n".data(using: .utf8)!)
            buf.append(audio)
            buf.append("\r\n".data(using: .utf8)!)
            if !cleanLang.isEmpty && cleanLang.lowercased() != "auto" {
                buf.append("--\(boundary)\r\n".data(using: .utf8)!)
                buf.append("Content-Disposition: form-data; name=\"language\"\r\n\r\n".data(using: .utf8)!)
                buf.append(cleanLang.data(using: .utf8)!)
                buf.append("\r\n".data(using: .utf8)!)
            }
            if !cleanHotwords.isEmpty {
                buf.append("--\(boundary)\r\n".data(using: .utf8)!)
                buf.append("Content-Disposition: form-data; name=\"hotwords\"\r\n\r\n".data(using: .utf8)!)
                buf.append(cleanHotwords.data(using: .utf8)!)
                buf.append("\r\n".data(using: .utf8)!)
            }
            buf.append("--\(boundary)--\r\n".data(using: .utf8)!)
            return buf
        }.value
        req.httpBody = body
        let (respData, resp) = try await hubUploadSession.data(for: req)
        let httpResp = resp as? HTTPURLResponse
        let code = httpResp?.statusCode ?? 0
        if !(200..<300).contains(code) { throw HubError.fromHTTPResponse(status: code, data: respData, response: httpResp, defaultUnauthorizedMessage: L.t("invalidTokenErr")) }
        return try SharedJSONCodec.decode(VoiceTranscribeResult.self, from: respData)
    }
    func listWorkspaceFiles(botId: String, path: String = "", showHidden: Bool = false) async throws -> WorkspaceListResult { var comps = [String](); if !path.isEmpty { comps.append("path=\(enc(path))") }; if showHidden { comps.append("showHidden=1") }; let qs = comps.isEmpty ? "" : "?" + comps.joined(separator: "&"); return try await call("/api/bots/\(enc(botId))/files\(qs)") }
    func readWorkspaceFile(botId: String, path: String, maxBytes: Int? = nil) async throws -> WorkspaceFileContent {
        var qs = "path=\(enc(path))"
        if let maxBytes, maxBytes > 0 { qs += "&maxBytes=\(maxBytes)" }
        return try await call("/api/bots/\(enc(botId))/files/content?\(qs)")
    }
    func readMediaPreview(mediaURL: String, name: String? = nil, full: Bool = false) async throws -> WorkspaceFileContent {
        let cleanBase = mediaURL.trimmingCharacters(in: .whitespacesAndNewlines).split(separator: "?", maxSplits: 1).first.map(String.init) ?? mediaURL
        var comps: [String] = []
        if let name = name?.trimmingCharacters(in: .whitespacesAndNewlines), !name.isEmpty { comps.append("name=\(enc(name))") }
        if full { comps.append("full=1") }
        let qs = comps.isEmpty ? "" : "?" + comps.joined(separator: "&")
        return try await call("\(cleanBase)/preview\(qs)")
    }
    func listPinnedArtifacts(botId: String) async throws -> [PinnedArtifact] {
        let resp: PinnedArtifactsResp = try await call("/api/bots/\(enc(botId))/pinned-artifacts")
        return resp.artifacts
    }
    func pinArtifact(botId: String, path: String? = nil, mediaId: String? = nil, filename: String? = nil, title: String? = nil) async throws -> PinnedArtifact {
        var body: [String: Any] = ["pinnedBy": "user"]
        if let path = path?.trimmingCharacters(in: .whitespacesAndNewlines), !path.isEmpty { body["path"] = path }
        if let mediaId = mediaId?.trimmingCharacters(in: .whitespacesAndNewlines), !mediaId.isEmpty { body["mediaId"] = mediaId }
        if let filename = filename?.trimmingCharacters(in: .whitespacesAndNewlines), !filename.isEmpty { body["filename"] = filename }
        if let title = title?.trimmingCharacters(in: .whitespacesAndNewlines), !title.isEmpty { body["title"] = title }
        return try await call("/api/bots/\(enc(botId))/pinned-artifacts", method: "POST", body: body)
    }
    func unpinArtifact(botId: String, path: String) async throws {
        let _: OkResp = try await call("/api/bots/\(enc(botId))/pinned-artifacts/unpin", method: "POST", body: ["path": path])
    }
    func issueWorkspaceFileTicket(botId: String, path: String) async throws -> WorkspaceFileTicketResp { return try await call("/api/bots/\(enc(botId))/files/ticket", method: "POST", body: ["path": path]) }
    func workspaceFileRawURL(botId: String, path: String, ticket: String, download: Bool = false) -> URL? { var qs = "path=\(enc(path))&ticket=\(enc(ticket))"; if download { qs += "&download=1" }; return URL(string: "\(base)/api/bots/\(enc(botId))/files/raw?\(qs)") }
    func downloadWorkspaceFileToTemp(botId: String, path: String, fileName: String) async throws -> URL {
        let tk = try await issueWorkspaceFileTicket(botId: botId, path: path); guard let url = workspaceFileRawURL(botId: botId, path: path, ticket: tk.ticket, download: true) else { throw HubError(message: L.t("downloadFailed")) }; let target = try resolveRequestTarget(url.absoluteString, requireSameOrigin: true); let (tmpURL, resp) = try await hubAPISession.download(from: target.url); let code = (resp as? HTTPURLResponse)?.statusCode ?? 0; if !(200..<300).contains(code) { throw HubError(message: "HTTP \(code)", status: code) }; let destDir = FileManager.default.temporaryDirectory.appendingPathComponent("pebble-files", isDirectory: true); try FileManager.default.createDirectory(at: destDir, withIntermediateDirectories: true); let safeName = sanitizeTempFileName(fileName, fallback: "download"); let dest = destDir.appendingPathComponent(safeName, isDirectory: false); let stdDir = destDir.standardizedFileURL.path
        let stdDest = dest.standardizedFileURL.path; guard stdDest.hasPrefix(stdDir + "/") else { throw HubError(message: L.t("downloadFailed")) }; if FileManager.default.fileExists(atPath: dest.path) { try? FileManager.default.removeItem(at: dest) }; try FileManager.default.moveItem(at: tmpURL, to: dest); return dest
    }
    func loadCacheWindows() async throws -> CacheWindowsResponse { try await call("/api/cache-windows") }
    func startCacheWindowProbe(harness: String, provider: String = "", model: String, botId: String? = nil) async throws -> CacheProbeJob { var body: [String: Any] = ["harness": harness.trimmingCharacters(in: .whitespacesAndNewlines), "model": model.trimmingCharacters(in: .whitespacesAndNewlines)]; let prov = provider.trimmingCharacters(in: .whitespacesAndNewlines); if !prov.isEmpty { body["provider"] = prov }; if let botId = botId?.trimmingCharacters(in: .whitespacesAndNewlines), !botId.isEmpty { body["botId"] = botId }; return try await call("/api/cache-windows/probe", method: "POST", body: body) }
    func cancelCacheWindowProbe(profileKey: String) async throws -> CacheProbeCancelResp { try await call("/api/cache-windows/probe/cancel", method: "POST", body: ["profileKey": profileKey]) }
    func deleteCacheWindowProfile(profileKey: String) async throws -> CacheProfileDeleteResp { try await call("/api/cache-windows/profile/delete", method: "POST", body: ["profileKey": profileKey]) }
    func loadContextStats(botId: String? = nil, days: Int = 30, limit: Int = 20) async throws -> ContextStatsSummary { var items: [URLQueryItem] = [URLQueryItem(name: "days", value: "\(days)"), URLQueryItem(name: "limit", value: "\(limit)")]; if let botId = botId?.trimmingCharacters(in: .whitespacesAndNewlines), !botId.isEmpty { items.insert(URLQueryItem(name: "botId", value: botId), at: 0) }; var comps = URLComponents(); comps.queryItems = items; let qs = comps.percentEncodedQuery.map { "?\($0)" } ?? ""; return try await call("/api/context-stats\(qs)") }
    func loadContextStatus(botId: String) async throws -> ContextStatusResponse { try await call("/api/bots/\(enc(botId))/context-status") }
    func loadCompactionBlocks(botId: String, activeOnly: Bool = true, limit: Int = 20) async throws -> CompactionBlocksResponse {
        var comps = URLComponents()
        comps.queryItems = [
            URLQueryItem(name: "activeOnly", value: activeOnly ? "true" : "false"),
            URLQueryItem(name: "limit", value: "\(max(1, limit))")
        ]
        let qs = comps.percentEncodedQuery.map { "?\($0)" } ?? ""
        return try await call("/api/bots/\(enc(botId))/compaction-blocks\(qs)")
    }
    func loadContextReceipts(botId: String, limit: Int = 20) async throws -> ContextReceiptsResponse {
        var comps = URLComponents()
        comps.queryItems = [URLQueryItem(name: "limit", value: "\(max(1, min(limit, 50)))")]
        let qs = comps.percentEncodedQuery.map { "?\($0)" } ?? ""
        return try await call("/api/bots/\(enc(botId))/context-receipts\(qs)")
    }
    func loadTaskContextReceipt(taskId: String) async throws -> ContextReceipt? {
        let data = try await raw("/api/tasks/\(enc(taskId))/context-receipt")
        if data.isEmpty { return nil }
        let trimmed = data.drop { $0 == 0x20 || $0 == 0x09 || $0 == 0x0A || $0 == 0x0D }
        if trimmed.isEmpty || String(decoding: trimmed, as: UTF8.self) == "null" { return nil }
        return try SharedJSONCodec.decode(ContextReceipt.self, from: data)
    }
    func rawEncodable<B: Encodable>(_ path: String, method: String = "POST", body: B, headers: [String: String]? = nil, timeout: TimeInterval = 45, requireSameOrigin: Bool = false) async throws -> Data { let target = try resolveRequestTarget(path, requireSameOrigin: requireSameOrigin); var req = URLRequest(url: target.url); req.httpMethod = method; req.timeoutInterval = timeout; Self.attachClientHeaders(&req); if let headers { for (k, v) in headers { req.setValue(v, forHTTPHeaderField: k) } }; req.setValue("application/json", forHTTPHeaderField: "Content-Type"); req.httpBody = try SharedJSONCodec.encode(body); if !token.isEmpty && target.attachAuth { req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization") }; let (data, resp) = try await hubAPISession.data(for: req); let httpResp = resp as? HTTPURLResponse; let code = httpResp?.statusCode ?? 0; if !(200..<300).contains(code) { throw HubError.fromHTTPResponse(status: code, data: data, response: httpResp, defaultUnauthorizedMessage: L.t("invalidTokenErr")) }; return data }
    func callEncodable<B: Encodable, T: Decodable>(_ path: String, method: String = "POST", body: B, headers: [String: String]? = nil, timeout: TimeInterval = 45, as: T.Type = T.self) async throws -> T { let data = try await rawEncodable(path, method: method, body: body, headers: headers, timeout: timeout); return try SharedJSONCodec.decode(T.self, from: data.isEmpty ? Self.emptyJSONObjectData : data) }
    func listProjectsConditional(ifNoneMatch: String = "") async throws -> ProjectsFetchResult {
        var req = try buildRequest("/api/projects")
        req.cachePolicy = .reloadIgnoringLocalCacheData
        if !ifNoneMatch.isEmpty { req.setValue(ifNoneMatch, forHTTPHeaderField: "If-None-Match") }
        let (data, resp) = try await hubAPISession.data(for: req)
        let httpResp = resp as? HTTPURLResponse
        let code = httpResp?.statusCode ?? 0
        if code == 401 { throw HubError.fromHTTPResponse(status: 401, data: data, response: httpResp, defaultUnauthorizedMessage: L.t("invalidTokenErr")) }
        let responseEtag = httpResp?.value(forHTTPHeaderField: "ETag") ?? ""
        if code == 304 { return .notModified(etag: responseEtag.isEmpty ? ifNoneMatch : responseEtag) }
        if !(200..<300).contains(code) { throw HubError.fromHTTPResponse(status: code, data: data, response: httpResp) }
        let decoded = try SharedJSONCodec.decode(ProjectsListResponse.self, from: data.isEmpty ? Self.emptyJSONObjectData : data)
        return .modified(projects: decoded.projects ?? [], etag: responseEtag)
    }
    func listProjects() async throws -> ProjectsListResponse { try await call("/api/projects") }
    func getProject(id: String) async throws -> ProjectItem { try await call("/api/projects/\(enc(id))") }
    func createProject(_ request: ProjectCreateRequest) async throws -> ProjectItem { try await callEncodable("/api/projects", method: "POST", body: request, timeout: 120) }
    func updateProject(id: String, _ request: ProjectUpdateRequest) async throws -> ProjectItem { try await callEncodable("/api/projects/\(enc(id))", method: "PATCH", body: request, timeout: 60) }
    func deleteProject(id: String, deleteMirror: Bool = false) async throws { let qs = deleteMirror ? "?deleteMirror=true" : ""; _ = try await raw("/api/projects/\(enc(id))\(qs)", method: "DELETE", timeout: 60) }
    func attachProject(id: String, _ request: ProjectAttachRequest) async throws -> ProjectItem { try await callEncodable("/api/projects/\(enc(id))/attach", method: "POST", body: request, timeout: 120) }
    func checkoutProject(id: String, _ request: ProjectCheckoutRequest) async throws -> ProjectCheckoutResult { try await callEncodable("/api/projects/\(enc(id))/checkout", method: "POST", body: request, timeout: 180) }
    func syncProject(id: String, _ request: ProjectSyncRequest) async throws -> ProjectSyncResponse { try await callEncodable("/api/projects/\(enc(id))/sync", method: "POST", body: request, timeout: 180) }
    func getProjectStatus(id: String) async throws -> ProjectStatus { try await call("/api/projects/\(enc(id))/status") }
    func getProjectLog(id: String, ref: String, limit: Int = 20) async throws -> ProjectLogResponse { var comps = URLComponents(); comps.queryItems = [URLQueryItem(name: "ref", value: ref), URLQueryItem(name: "limit", value: "\(limit)")]; let qs = comps.percentEncodedQuery.map { "?\($0)" } ?? ""; return try await call("/api/projects/\(enc(id))/log\(qs)") }
    func getProjectDiff(id: String, from: String, to: String, maxBytes: Int? = nil) async throws -> ProjectDiffResult { var items = [URLQueryItem(name: "from", value: from), URLQueryItem(name: "to", value: to)]; if let maxBytes, maxBytes > 0 { items.append(URLQueryItem(name: "maxBytes", value: "\(maxBytes)")) }; var comps = URLComponents(); comps.queryItems = items; let qs = comps.percentEncodedQuery.map { "?\($0)" } ?? ""; return try await call("/api/projects/\(enc(id))/diff\(qs)", timeout: 90) }
    func previewClusterJoin(_ request: ClusterJoinPreviewRequest) async throws -> ClusterJoinPreviewResponse { try await callEncodable("/api/cluster/join/preview", method: "POST", body: request, timeout: 45) }
    func executeClusterJoin(_ request: ClusterJoinRequest) async throws -> ClusterJoinResponse { try await callEncodable("/api/cluster/join", method: "POST", body: request, timeout: 120) }
    func fetchMeshStatus() async throws -> MeshStatus { try await call("/api/mesh/status") }
    func leaveMeshNetwork() async throws -> MeshLeaveResponse { try await call("/api/mesh/leave", method: "POST", body: [:]) }
    func listMeshDevices() async throws -> [PairedMeshDevice] { let resp: PairedMeshDevicesResp = try await call("/api/mesh/devices"); return resp.devices ?? [] }
    func revokeMeshDevice(id: String, headers: [String: String]? = nil, timeout: TimeInterval = OwnerAuthHeader.requestTimeout) async throws { _ = try await raw("/api/mesh/devices/\(enc(id))", method: "DELETE", headers: headers, timeout: timeout) }
    func removeClusterHost(id: String, confirmLocalAuth: Bool = true, headers: [String: String]? = nil, timeout: TimeInterval = OwnerAuthHeader.requestTimeout) async throws {
        do {
            _ = try await raw("/api/cluster/hosts/\(enc(id))", method: "DELETE", headers: headers, timeout: timeout)
        } catch let err as HubError where err.status == 404 || err.status == 405 {
            _ = try await raw("/api/cluster/hosts/remove", method: "POST", body: ["hostId": id, "confirmLocalAuth": confirmLocalAuth], headers: headers, timeout: timeout)
        }
    }
    func patchNodePriority(id: String, priorityTier: String?, priorityWeight: Int? = nil, permissions: [String]? = nil, maxPermissionMode: String? = nil) async throws -> Data {
        var body: [String: Any] = [:]
        if let priorityTier { body["priorityTier"] = NodePriorityTiers.normalize(priorityTier) }
        if let priorityWeight { body["priorityWeight"] = priorityWeight }
        if let permissions { body["permissions"] = permissions }
        if let maxPermissionMode { body["maxPermissionMode"] = DeviceGatesPolicy.normalizeMaxPermMode(maxPermissionMode) }
        return try await raw("/api/nodes/\(enc(id))", method: "PATCH", body: body)
    }
    static func peerGatesPath(peerId: String, isSelf: Bool, sourceKind: String?) -> String {
        if sourceKind == "node" {
            return "/api/nodes/\(enc(peerId))"
        }
        let target = isSelf ? "local" : peerId
        return "/api/cluster/hosts/\(enc(target))"
    }
    func patchPeerGates(peerId: String, isSelf: Bool, sourceKind: String?, patch: PeerGatesPatch) async throws -> Data {
        let path = Self.peerGatesPath(peerId: peerId, isSelf: isSelf, sourceKind: sourceKind)
        let body = patch.requestBody(forSourceKind: sourceKind)
        return try await raw(path, method: "PATCH", body: body)
    }
    static func nodeWorkspacesPath(id: String? = nil, peerId: String? = nil) -> String {
        var path = "/api/node/workspaces"
        if let id, !id.isEmpty {
            path += "/\(enc(id))"
        }
        let trimmedPeer = (peerId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmedPeer.isEmpty {
            path += "?peerId=\(enc(trimmedPeer))"
        }
        return path
    }
    func fetchNodeWorkspaces(peerId: String? = nil) async throws -> NodeWorkspacesResponse {
        try await call(Self.nodeWorkspacesPath(peerId: peerId))
    }
    func addNodeWorkspace(path: String, name: String? = nil, peerId: String? = nil) async throws -> NodeWorkspaceAddResponse {
        var body: [String: Any] = ["path": path]
        if let trimmedName = name?.trimmingCharacters(in: .whitespacesAndNewlines), !trimmedName.isEmpty {
            body["name"] = trimmedName
        }
        return try await call(Self.nodeWorkspacesPath(peerId: peerId), method: "POST", body: body)
    }
    func removeNodeWorkspace(id: String, peerId: String? = nil) async throws -> NodeWorkspaceRemoveResponse {
        try await call(Self.nodeWorkspacesPath(id: id, peerId: peerId), method: "DELETE")
    }
    static func nodeWorkspacePolicyPath(peerId: String? = nil) -> String {
        var path = "/api/node/workspaces/policy"
        let trimmedPeer = (peerId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmedPeer.isEmpty {
            path += "?peerId=\(enc(trimmedPeer))"
        }
        return path
    }
    static func nodeWorkspacePolicyBody(restrictWorkspaces: Bool) -> [String: Any] {
        ["restrictWorkspaces": restrictWorkspaces]
    }
    func updateNodeWorkspacePolicy(restrictWorkspaces: Bool, peerId: String? = nil) async throws -> NodeWorkspacesResponse {
        try await call(
            Self.nodeWorkspacePolicyPath(peerId: peerId),
            method: "PUT",
            body: Self.nodeWorkspacePolicyBody(restrictWorkspaces: restrictWorkspaces)
        )
    }
    func listTerminalTargets() async throws -> [TerminalTarget] { let res: TerminalTargetsResponse = try await call("/api/terminals/targets"); return res.targets ?? [] }
    func listTerminals(botId: String) async throws -> [TerminalSession] { let res: TerminalListResponse = try await call("/api/bots/\(enc(botId))/terminals"); return res.terminals ?? [] }
    func createTerminal(botId: String, taskId: String? = nil, target: String? = nil, command: String? = nil) async throws -> TerminalSession { var body: [String: Any] = [:]; if let taskId, !taskId.isEmpty { body["taskId"] = taskId }; if let target, !target.isEmpty { body["target"] = target }; if let command, !command.isEmpty { body["command"] = command }; let res: TerminalSessionEnvelope = try await call("/api/bots/\(enc(botId))/terminals", method: "POST", body: body); return res.terminal }
    func runTerminalCommand(botId: String, command: String, taskId: String? = nil, target: String? = nil) async throws -> TerminalSession { var body: [String: Any] = ["command": command]; if let taskId, !taskId.isEmpty { body["taskId"] = taskId }; if let target, !target.isEmpty { body["target"] = target }; let res: TerminalSessionEnvelope = try await call("/api/bots/\(enc(botId))/terminals/run", method: "POST", body: body); return res.terminal }
    func handbackTerminal(termId: String, selection: String = "") async throws -> HandbackTerminalResponse { var body: [String: Any] = [:]; if !selection.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { body["selection"] = selection }; return try await call("/api/terminals/\(enc(termId))/handback", method: "POST", body: body) }
    func deleteTerminal(termId: String) async throws { _ = try await raw("/api/terminals/\(enc(termId))", method: "DELETE") }
    func terminalWSRequest(termId: String) throws -> URLRequest {
        var req = try buildRequest("/api/terminals/\(enc(termId))/ws?proto=\(ClientProtocol.current)")
        if let url = req.url, var comps = URLComponents(url: url, resolvingAgainstBaseURL: false) {
            if comps.scheme == "https" { comps.scheme = "wss" }
            else if comps.scheme == "http" { comps.scheme = "ws" }
            if let wsURL = comps.url { req.url = wsURL }
        }
        return req
    }
    private func appendPeerId(_ path: String, peerId: String?) -> String {
        guard let trimmed = peerId?.trimmingCharacters(in: .whitespacesAndNewlines), !trimmed.isEmpty else { return path }
        let sep = path.contains("?") ? "&" : "?"
        return "\(path)\(sep)peerId=\(enc(trimmed))"
    }
    func fetchVaultStatus(peerId: String? = nil) async throws -> VaultStatus { try await call(appendPeerId("/api/vault/status", peerId: peerId)) }
    func updateVaultConfig(_ patch: VaultConfigPatch, peerId: String? = nil, headers: [String: String]? = nil, timeout: TimeInterval = OwnerAuthHeader.requestTimeout) async throws -> VaultStatus { try await callEncodable(appendPeerId("/api/vault/config", peerId: peerId), method: "POST", body: patch, headers: headers, timeout: timeout) }
    func installVaultExternalAgent(peerId: String? = nil) async throws -> VaultInstallAgentResult { try await call(appendPeerId("/api/vault/install-agent", peerId: peerId), method: "POST", body: [:]) }
    func listVaultItemsWithMeta(kind: String? = nil, query: String? = nil) async throws -> VaultItemsListResponse { var items: [URLQueryItem] = []; if let kind, !kind.isEmpty { items.append(URLQueryItem(name: "kind", value: kind)) }; if let query, !query.isEmpty { items.append(URLQueryItem(name: "q", value: query)) }; var qs = ""; if !items.isEmpty { var comps = URLComponents(); comps.queryItems = items; qs = comps.percentEncodedQuery.map { "?\($0)" } ?? "" }; return try await call("/api/vault/items\(qs)") }
    func listVaultItems(kind: String? = nil, query: String? = nil) async throws -> [VaultItemSummary] { try await listVaultItemsWithMeta(kind: kind, query: query).items ?? [] }
    func createVaultItemWithDedup(_ input: VaultUpsertInput) async throws -> VaultItemUpsertResponse { try await callEncodable("/api/vault/items", method: "POST", body: input) }
    func createVaultItem(_ input: VaultUpsertInput) async throws -> VaultItemSummary { try await createVaultItemWithDedup(input).item }
    func updateVaultItem(id: String, _ input: VaultUpsertInput) async throws -> VaultItemSummary { let resp: VaultItemUpsertResponse = try await callEncodable("/api/vault/items/\(enc(id))", method: "PATCH", body: input); return resp.item }
    func deleteVaultItem(id: String) async throws { _ = try await raw("/api/vault/items/\(enc(id))", method: "DELETE") }
    func revealVaultItem(id: String) async throws -> VaultRevealedItem { try await call("/api/vault/items/\(enc(id))/reveal", method: "POST", body: [:]) }
    func fetchVaultOTP(_ req: VaultOTPRequest) async throws -> VaultOTPResult { try await callEncodable("/api/vault/otp", method: "POST", body: req) }
    func importVaultItems(_ req: VaultImportRequest) async throws -> VaultImportResult { try await callEncodable("/api/vault/import", method: "POST", body: req, timeout: 60) }
    func fetchVaultImportBrowsers(peerId: String? = nil) async throws -> VaultLocalBrowsersStatus { try await call(appendPeerId("/api/vault/import/browsers", peerId: peerId), timeout: 15) }
    func importVaultFromBrowser(_ req: VaultBrowserImportRequest, peerId: String? = nil, headers: [String: String]? = nil, timeout: TimeInterval = 75) async throws -> VaultBrowserImportResult { try await callEncodable(appendPeerId("/api/vault/import/browser", peerId: peerId), method: "POST", body: req, headers: headers, timeout: timeout) }
    func exportVaultItems(_ req: VaultExportRequest, headers: [String: String]? = nil, timeout: TimeInterval = OwnerAuthHeader.requestTimeout) async throws -> VaultExportResult { try await callEncodable("/api/vault/export", method: "POST", body: req, headers: headers, timeout: timeout) }
    func scanVaultDuplicates(_ req: VaultDedupScanRequest = VaultDedupScanRequest()) async throws -> VaultDedupScanResponse { try await callEncodable("/api/vault/dedup/scan", method: "POST", body: req, timeout: 60) }
    func previewVaultMerge(_ req: VaultDedupPreviewRequest) async throws -> VaultDedupPreviewResponse { try await callEncodable("/api/vault/dedup/preview", method: "POST", body: req, timeout: 60) }
    func mergeVaultItems(_ req: VaultDedupMergeRequest) async throws -> VaultDedupMergeResponse { try await callEncodable("/api/vault/dedup/merge", method: "POST", body: req, timeout: 60) }
    func ignoreVaultDuplicateGroup(_ req: VaultDedupIgnoreRequest) async throws -> VaultDedupIgnoreResponse { try await callEncodable("/api/vault/dedup/ignores", method: "POST", body: req) }
    func unignoreVaultDuplicatePair(_ req: VaultDedupUnignoreRequest) async throws -> VaultDedupUnignoreResponse { try await callEncodable("/api/vault/dedup/ignores", method: "DELETE", body: req) }
    func checkVaultDuplicate(_ input: VaultUpsertInput) async throws -> VaultPreWriteCheckResult { try await callEncodable("/api/vault/items/check-duplicate", method: "POST", body: input) }
    func listVaultConflicts(reveal: Bool = false) async throws -> VaultConflictsListResponse { try await call(reveal ? "/api/vault/conflicts?reveal=1" : "/api/vault/conflicts") }
    func getVaultConflict(id: String, reveal: Bool = false) async throws -> VaultSyncConflict { let resp: VaultGetConflictResponse = try await call("/api/vault/conflicts/\(enc(id))\(reveal ? "?reveal=1" : "")"); return resp.conflict }
    func resolveVaultConflict(id: String, _ req: VaultResolveConflictRequest) async throws -> VaultResolveConflictResponse { try await callEncodable("/api/vault/conflicts/\(enc(id))/resolve", method: "POST", body: req, timeout: 60) }
    func fetchIntranetServices(force: Bool = false, peerId: String? = nil) async throws -> IntranetServicesResponse { let basePath = force ? "/api/intranet/services?force=1" : "/api/intranet/services"; return try await call(appendPeerId(basePath, peerId: peerId)) }
    func createIntranetSession(target: String, port: Int, url: String? = nil, path: String? = nil) async throws -> IntranetCreateSessionResponse { var body: [String: Any] = ["target": target, "port": port]; if let url, !url.isEmpty { body["url"] = url }; if let path, !path.isEmpty { body["path"] = path }; return try await call("/api/intranet/sessions", method: "POST", body: body) }
    func upsertIntranetForward(id: String? = nil, name: String? = nil, target: String, remotePort: Int, localPort: Int, enabled: Bool = true, peerId: String? = nil) async throws -> IntranetForwardMutationResponse { var body: [String: Any] = ["target": target, "remotePort": remotePort, "localPort": localPort, "enabled": enabled]; if let id, !id.isEmpty { body["id"] = id }; if let name { body["name"] = name }; return try await call(appendPeerId("/api/intranet/forwards", peerId: peerId), method: "POST", body: body) }
    func deleteIntranetForward(id: String, peerId: String? = nil) async throws -> IntranetDeleteForwardResponse { try await call(appendPeerId("/api/intranet/forwards/\(enc(id))", peerId: peerId), method: "DELETE") }
    func setIntranetPortHidden(port: Int, hidden: Bool, peerId: String? = nil) async throws -> IntranetHiddenPortsResponse { try await call(appendPeerId("/api/intranet/hidden-ports", peerId: peerId), method: "POST", body: ["port": port, "hidden": hidden]) }
    func intranetConnectWSRequest(target: String, port: Int) throws -> URLRequest {
        var req = try buildRequest("/api/intranet/connect?target=\(enc(target))&port=\(port)")
        if let url = req.url, var comps = URLComponents(url: url, resolvingAgainstBaseURL: false) {
            if comps.scheme == "https" { comps.scheme = "wss" }
            else if comps.scheme == "http" { comps.scheme = "ws" }
            if let wsURL = comps.url { req.url = wsURL }
        }
        return req
    }
    func listWakeups(targetKind: String? = nil, targetId: String? = nil, status: String? = "pending") async throws -> [DeferredWakeup] {
        var items: [URLQueryItem] = []
        if let targetKind, !targetKind.isEmpty { items.append(URLQueryItem(name: "targetKind", value: targetKind)) }
        if let targetId, !targetId.isEmpty { items.append(URLQueryItem(name: "targetId", value: targetId)) }
        if let status, !status.isEmpty { items.append(URLQueryItem(name: "status", value: status)) }
        var qs = ""
        if !items.isEmpty {
            var comps = URLComponents()
            comps.queryItems = items
            qs = comps.percentEncodedQuery.map { "?\($0)" } ?? ""
        }
        let resp: WakeupsResp = try await call("/api/wakeups\(qs)")
        return resp.wakeups ?? []
    }
    func createWakeup(targetKind: String, targetId: String, waitTargets: [WakeupWaitTarget]? = nil, waitMode: String? = nil, fireAt: String? = nil, timeoutAt: String? = nil, prompt: String, passSummary: Bool? = nil) async throws -> DeferredWakeup {
        var body: [String: Any] = ["targetKind": targetKind, "targetId": targetId, "prompt": prompt]
        if let waitTargets, !waitTargets.isEmpty { body["waitTargets"] = waitTargets.map(\.dictionaryValue) }
        if let waitMode, !waitMode.isEmpty { body["waitMode"] = waitMode }
        if let fireAt, !fireAt.isEmpty { body["fireAt"] = fireAt }
        if let timeoutAt, !timeoutAt.isEmpty { body["timeoutAt"] = timeoutAt }
        if let passSummary { body["passSummary"] = passSummary }
        let resp: WakeupResp = try await call("/api/wakeups", method: "POST", body: body)
        return resp.wakeup
    }
    func fireWakeupNow(id: String) async throws -> DeferredWakeup {
        let resp: WakeupResp = try await call("/api/wakeups/\(enc(id))/fire", method: "POST", body: [:])
        return resp.wakeup
    }
    func cancelWakeup(id: String) async throws {
        _ = try await raw("/api/wakeups/\(enc(id))", method: "DELETE")
    }
}
private final class SSEChunkStreamDelegate: NSObject, URLSessionDataDelegate, @unchecked Sendable {
    enum Event: Sendable {
        case response(Int, errorCode: String, peerId: String)
        case chunk(Data)
    }
    private let continuation: AsyncThrowingStream<Event, Error>.Continuation
    private let lock = NSLock()
    private var finished = false

    init(continuation: AsyncThrowingStream<Event, Error>.Continuation) {
        self.continuation = continuation
    }

    func urlSession(_ session: URLSession, dataTask: URLSessionDataTask, didReceive response: URLResponse, completionHandler: @escaping (URLSession.ResponseDisposition) -> Void) {
        let httpResp = response as? HTTPURLResponse
        let code = httpResp?.statusCode ?? 0
        let errCode = HubError.normalizeCode(httpResp?.value(forHTTPHeaderField: "X-Pebble-Error-Code") ?? "")
        let peerId = (httpResp?.value(forHTTPHeaderField: "X-Pebble-Peer-Id") ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        continuation.yield(.response(code, errorCode: errCode, peerId: peerId))
        if code == 200 {
            completionHandler(.allow)
        } else {
            completionHandler(.cancel)
            finish(throwing: nil)
        }
    }

    func urlSession(_ session: URLSession, dataTask: URLSessionDataTask, didReceive data: Data) {
        guard !data.isEmpty else { return }
        continuation.yield(.chunk(data))
    }

    func urlSession(_ session: URLSession, task: URLSessionTask, didCompleteWithError error: Error?) {
        finish(throwing: error)
    }

    private func finish(throwing error: Error?) {
        lock.lock()
        let shouldFinish = !finished
        finished = true
        lock.unlock()
        guard shouldFinish else { return }
        if let error {
            continuation.finish(throwing: error)
        } else {
            continuation.finish()
        }
    }
}
final class EventStream {
    private var task: Task<Void, Never>?
    private let cursorLock = NSLock(); private var storedBase: String = ""; private var storedCursor = SSECursorTracker(); private var lastActivityAt: Date? = nil; private func touchActivity() { cursorLock.lock(); lastActivityAt = Date(); cursorLock.unlock() }
    func secondsSinceLastActivity(now: Date = Date()) -> TimeInterval? { cursorLock.lock(); let ts = lastActivityAt; cursorLock.unlock(); return ts.map { now.timeIntervalSince($0) } }
    func isStale(threshold: TimeInterval = 14, now: Date = Date()) -> Bool { guard let age = secondsSinceLastActivity(now: now) else { return true }; return age >= threshold }
    private func initialCursor(for base: String) -> SSECursorTracker { cursorLock.lock(); defer { cursorLock.unlock() }; if storedBase != base { storedBase = base; storedCursor = SSECursorTracker() }; return storedCursor }
    private func syncCursor(_ cursor: SSECursorTracker, for base: String) -> SSECursorTracker {
        cursorLock.lock()
        defer { cursorLock.unlock() }
        guard storedBase == base else { return cursor }
        var merged = cursor
        merged.syncBootstrapSeed(from: storedCursor)
        return merged
    }
    private func persistCursor(_ cursor: SSECursorTracker, for base: String) {
        cursorLock.lock()
        if storedBase == base { storedCursor.mergeObserved(from: cursor) }
        cursorLock.unlock()
    }
    func seedBootstrapCursor(base: String, eventCursor: String?, eventSeq: UInt64?) {
        guard !(eventCursor ?? "").isEmpty || (eventSeq ?? 0) > 0 else { return }
        cursorLock.lock()
        if storedBase != base {
            storedBase = base
            storedCursor = SSECursorTracker()
        }
        storedCursor.seedFromBootstrap(eventCursor: eventCursor, eventSeq: eventSeq)
        cursorLock.unlock()
    }
    func start(base: String, token: String, clientId: String = "", onStatus: @escaping @MainActor (Bool) -> Void, onUnauthorized: @escaping @MainActor (HubError?) -> Void, onResyncNeeded: (@MainActor () -> Void)? = nil, onConsecutiveFailure: (@MainActor (Int, Bool) -> Void)? = nil, onEvent: @escaping @MainActor (DecodedSSEEvent) -> Void) {
        stop(); let seedCursor = initialCursor(for: base)
        task = Task.detached { [weak self] in
            var delay = EventStreamReconnectPolicy.initialDelaySeconds; var openedCount = 0; var consecutiveFailures = 0; var cursor = seedCursor; let decoder = JSONDecoder()
            let idleTimeoutSec: TimeInterval = ForegroundFailoverPolicy.sseIdleTimeoutSeconds
            while !Task.isCancelled {
                var unauthorizedErr: HubError? = nil
                let timedOutFlag = NSLock()
                var idleTimedOut = false
                let markIdleTimedOut: @Sendable () -> Void = {
                    timedOutFlag.lock(); idleTimedOut = true; timedOutFlag.unlock()
                }
                let readIdleTimedOut: @Sendable () -> Bool = {
                    timedOutFlag.lock(); defer { timedOutFlag.unlock() }; return idleTimedOut
                }
                do {
                    if let synced = self?.syncCursor(cursor, for: base) { cursor = synced }
                    let lastEventId = cursor.lastEventId
                    var queryParts: [String] = []
                    if !lastEventId.isEmpty { queryParts.append("since=\(enc(lastEventId))") }
                    if !clientId.isEmpty { queryParts.append("clientId=\(enc(clientId))") }
                    let eventPath = queryParts.isEmpty ? "/api/events" : "/api/events?" + queryParts.joined(separator: "&")
                    guard let url = URL(string: base + eventPath) else { return }; var req = URLRequest(url: url); req.timeoutInterval = idleTimeoutSec; APIClient.attachClientHeaders(&req); req.setValue("text/event-stream", forHTTPHeaderField: "Accept"); if !lastEventId.isEmpty { req.setValue(lastEventId, forHTTPHeaderField: "Last-Event-ID") }; if !token.isEmpty { req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization") }
                    let readerTask = Task { () throws -> (SSECursorTracker, Int, HubError?) in
                        var localCursor = cursor; var localOpened = openedCount
                        let chunkStream = AsyncThrowingStream<SSEChunkStreamDelegate.Event, Error> { cont in
                            let del = SSEChunkStreamDelegate(continuation: cont)
                            let dataTask = hubEventSession.dataTask(with: req)
                            dataTask.delegate = del
                            cont.onTermination = { _ in
                                _ = del
                                dataTask.cancel()
                            }
                            dataTask.resume()
                        }
                        var parser = SSEFrameParser()
                        enum ParsedDispatch {
                            case ready
                            case event(DecodedSSEEvent, needsResync: Bool)
                            case resyncOnly
                        }
                        var pending: [ParsedDispatch] = []
                        pending.reserveCapacity(8)
                        for try await item in chunkStream {
                            if Task.isCancelled { break }
                            switch item {
                            case let .response(code, errCode, peerId):
                                if code == 401 {
                                    let resolvedPeer = peerId.isEmpty ? nil : peerId
                                    let retryable: Bool? = errCode == HubError.codePeerTokenMismatch || errCode == HubError.codeTunnelTransient ? true : (errCode == HubError.codeAuthRevoked ? false : nil)
                                    let err = HubError(message: L.t("invalidTokenErr"), unauthorized: true, status: 401, code: errCode, peerId: resolvedPeer, retryable: retryable)
                                    return (localCursor, localOpened, err)
                                }
                                if code != 200 { throw HubError(message: "HTTP \(code)", status: code, code: errCode, peerId: peerId.isEmpty ? nil : peerId) }
                                self?.touchActivity()
                            case let .chunk(chunk):
                                self?.touchActivity()
                                if let synced = self?.syncCursor(localCursor, for: base) { localCursor = synced }
                                pending.removeAll(keepingCapacity: true)
                                var cursorDirty = false
                                parser.feed(chunk) { evName, evId, rawData, hasData in
                                    if evName == "ready" {
                                        pending.append(.ready)
                                    } else if hasData {
                                        if let frame = SSEEventDecoder.decode(event: evName, rawData: rawData, decoder: decoder) {
                                            if localCursor.isCoveredByBootstrapFloor(event: evName, eventId: evId, payloadSeq: frame.seq) {
                                                return
                                            }
                                            let needsResync = localCursor.observe(event: evName, eventId: evId, payloadSeq: frame.seq, payloadEpoch: frame.epoch, payloadLatestSeq: frame.latestSeq)
                                            cursorDirty = true
                                            if case .ignored = frame.event {
                                                if needsResync { pending.append(.resyncOnly) }
                                            } else {
                                                pending.append(.event(frame.event, needsResync: needsResync))
                                            }
                                        } else if !evId.isEmpty {
                                            if localCursor.isCoveredByBootstrapFloor(event: evName, eventId: evId, payloadSeq: nil) {
                                                return
                                            }
                                            let needsResync = localCursor.observe(event: evName, eventId: evId, payloadSeq: nil)
                                            cursorDirty = true
                                            if needsResync { pending.append(.resyncOnly) }
                                        }
                                    }
                                }
                                if cursorDirty { self?.persistCursor(localCursor, for: base) }
                                if !pending.isEmpty {
                                    // Coalesce adjacent high-frequency event runs and dispatch the entire
                                    // TCP chunk in a single @MainActor hop instead of N separate hops.
                                    let actions: [ParsedDispatch]
                                    if pending.count > 1 {
                                        var compacted: [ParsedDispatch] = []
                                        compacted.reserveCapacity(pending.count)
                                        var eventRun: [(event: DecodedSSEEvent, needsResync: Bool)] = []
                                        func flushEventRun() {
                                            guard !eventRun.isEmpty else { return }
                                            if eventRun.count > 1 {
                                                for item in SSEEventDecoder.coalesceDecodedEvents(eventRun) {
                                                    compacted.append(.event(item.event, needsResync: item.needsResync))
                                                }
                                            } else {
                                                let item = eventRun[0]
                                                compacted.append(.event(item.event, needsResync: item.needsResync))
                                            }
                                            eventRun.removeAll(keepingCapacity: true)
                                        }
                                        for action in pending {
                                            if case let .event(decoded, needsResync) = action {
                                                eventRun.append((event: decoded, needsResync: needsResync))
                                            } else {
                                                flushEventRun()
                                                compacted.append(action)
                                            }
                                        }
                                        flushEventRun()
                                        actions = compacted
                                    } else {
                                        actions = pending
                                    }
                                    if !Task.isCancelled {
                                        let startOpened = localOpened
                                        let hadEmptyLastEventId = lastEventId.isEmpty
                                        let openedAfterChunk = await MainActor.run { () -> Int in
                                            var curOpened = startOpened
                                            for action in actions {
                                                if Task.isCancelled { break }
                                                switch action {
                                                case .ready:
                                                    curOpened += 1
                                                    onStatus(true)
                                                    if curOpened > 1 && hadEmptyLastEventId { onResyncNeeded?() }
                                                case let .event(decoded, needsResync):
                                                    onEvent(decoded)
                                                    if needsResync { onResyncNeeded?() }
                                                case .resyncOnly:
                                                    onResyncNeeded?()
                                                }
                                            }
                                            return curOpened
                                        }
                                        localOpened = openedAfterChunk
                                    }
                                }
                            }
                        }
                        return (localCursor, localOpened, nil)
                    }
                    let watchdog = Task { while !Task.isCancelled { try? await Task.sleep(nanoseconds: 1_500_000_000); if Task.isCancelled { return }; if let age = self?.secondsSinceLastActivity(), age >= idleTimeoutSec { markIdleTimedOut(); readerTask.cancel(); return } } }
                    defer { watchdog.cancel(); readerTask.cancel() }; self?.touchActivity(); let (nextCursor, nextOpened, got401Err) = try await readerTask.value; cursor = nextCursor; if nextOpened > openedCount { delay = EventStreamReconnectPolicy.initialDelaySeconds; consecutiveFailures = 0 }; openedCount = nextOpened
                    unauthorizedErr = got401Err
                } catch { if Task.isCancelled { return }; if (error as? URLError)?.code == .timedOut { markIdleTimedOut() } }
                if Task.isCancelled { return }
                if let unauthorizedErr { await onStatus(false); if Task.isCancelled { return }; await onUnauthorized(unauthorizedErr); return }
                consecutiveFailures += 1
                await onStatus(false)
                if Task.isCancelled { return }
                await onConsecutiveFailure?(consecutiveFailures, readIdleTimedOut())
                if Task.isCancelled { return }
                try? await Task.sleep(nanoseconds: UInt64(delay * 1_000_000_000)); delay = EventStreamReconnectPolicy.nextDelay(after: delay)
            }
        }
    }
    func stop() { task?.cancel(); task = nil; cursorLock.lock(); lastActivityAt = nil; cursorLock.unlock() }
}
enum Tunnel {
    #if os(iOS)
    private static let cellularProbeLock = NSLock()
    private static var cellularProbeFired = false
    private static func triggerCellularProbeOnce() {
        cellularProbeLock.lock()
        let already = cellularProbeFired
        cellularProbeFired = true
        cellularProbeLock.unlock()
        guard !already else { return }
        Task.detached(priority: .utility) {
            var probe = URLRequest(url: URL(string: "https://captive.apple.com/hotspot-detect.html")!)
            probe.httpMethod = "HEAD"
            probe.timeoutInterval = 3
            _ = try? await URLSession.shared.data(for: probe)
        }
    }
    private static func tunnelError(from obj: [String: Any], fallbackMessage: String) -> HubError {
        let message = ((obj["error"] as? String)?.trimmingCharacters(in: .whitespacesAndNewlines)).flatMap { $0.isEmpty ? nil : $0 } ?? fallbackMessage
        let detail = ((obj["detail"] as? String)?.trimmingCharacters(in: .whitespacesAndNewlines)).flatMap { $0.isEmpty ? nil : $0 } ?? message
        let code = HubError.normalizeCode((obj["errorCode"] as? String) ?? (obj["code"] as? String) ?? "")
        let peerId = ((obj["peerId"] as? String)?.trimmingCharacters(in: .whitespacesAndNewlines)).flatMap { $0.isEmpty ? nil : $0 }
        let retryable = obj["retryable"] as? Bool
        let httpStatus = (obj["httpStatus"] as? Int) ?? (obj["httpStatus"] as? NSNumber)?.intValue ?? 0
        if !code.isEmpty {
            let unauth = httpStatus == 401 || httpStatus == 403 || code == HubError.codeAuthRevoked || code == HubError.codePeerTokenMismatch
            return HubError(
                message: message,
                unauthorized: unauth,
                status: httpStatus > 0 ? httpStatus : (unauth ? 401 : 0),
                code: code,
                detail: detail,
                peerId: peerId,
                retryable: retryable
            )
        }
        // legacy-compat: older libbothub FFI without structured errorCode
        let lower = message.lowercased()
        let is401 = lower.contains("race health probe unauthorized status 401")
        let is403 = lower.contains("race health probe unauthorized status 403")
        if is401 || is403 {
            return HubError(message: message, unauthorized: true, status: is401 ? 401 : 403, detail: detail, peerId: peerId)
        }
        return HubError(message: message, detail: detail, peerId: peerId, retryable: retryable)
    }
    static func start(link: String, token: String) async throws -> (url: String, token: String) { ensureNetworkRoamMonitorStarted(); triggerCellularProbeOnce(); let json: String = await Task.detached { let l = strdup(link), t = strdup(token); defer { free(l); free(t) }; guard let r = BothubStartTunnel(l, t) else { return "" }; defer { BothubFreeString(r) }; return String(cString: r) }.value; let obj = (try? JSONSerialization.jsonObject(with: Data(json.utf8)) as? [String: Any]) ?? [:]; if let err = obj["error"] as? String, !err.isEmpty { throw tunnelError(from: obj, fallbackMessage: err) }; guard let url = obj["url"] as? String, !url.isEmpty else { throw HubError(message: L.t("connFailed")) }; return (url, (obj["token"] as? String) ?? "") }
    static func startRace(candidates: [(link: String, token: String)], defaultToken: String, directTimeoutMs: Int = 1000, staggerMs: Int = 150, directOnly: Bool = false, onCellular: Bool = false, probePath: String? = nil, primaryPeerID: String? = nil) async throws -> (url: String, token: String, matchedLink: String) {
        ensureNetworkRoamMonitorStarted()
        triggerCellularProbeOnce()
        let normPrimaryPID = primaryPeerID?.lowercased()
        let mappedCandidates: [[String: Any]] = candidates.enumerated().map { idx, cand in
            var entry: [String: Any] = ["link": cand.link, "token": cand.token]
            if let normPrimaryPID, !normPrimaryPID.isEmpty {
                if let candPID = PebbleMeshURL.extractPeerID(cand.link)?.lowercased(),
                   candPID == normPrimaryPID || candPID.hasPrefix(normPrimaryPID) || normPrimaryPID.hasPrefix(candPID) {
                    entry["primary"] = true
                }
            } else if idx == 0 {
                entry["primary"] = true
            }
            return entry
        }
        var payload: [String: Any] = [
            "candidates": mappedCandidates,
            "directTimeoutMs": directTimeoutMs,
            "staggerMs": staggerMs,
            "directOnly": directOnly,
            "onCellular": onCellular
        ]
        if let probePath, !probePath.isEmpty {
            payload["probePath"] = probePath
        }
        if let primaryPeerID, !primaryPeerID.isEmpty {
            payload["primaryPeerId"] = primaryPeerID
        }
        guard let data = try? JSONSerialization.data(withJSONObject: payload),
              let spec = String(data: data, encoding: .utf8) else {
            throw HubError(message: L.t("connFailed"))
        }
        let json: String = await Task.detached {
            let l = strdup(spec), t = strdup(defaultToken)
            defer { free(l); free(t) }
            guard let r = BothubStartTunnel(l, t) else { return "" }
            defer { BothubFreeString(r) }
            return String(cString: r)
        }.value
        let obj = (try? JSONSerialization.jsonObject(with: Data(json.utf8)) as? [String: Any]) ?? [:]
        if let err = obj["error"] as? String, !err.isEmpty { throw tunnelError(from: obj, fallbackMessage: err) }
        guard let url = obj["url"] as? String, !url.isEmpty else { throw HubError(message: L.t("connFailed")) }
        return (url, (obj["token"] as? String) ?? "", (obj["matchedLink"] as? String) ?? "")
    }
    static func stop() async { await Task.detached { BothubStopTunnel() }.value }
    static func notifyNetworkChanged() { Task.detached(priority: .utility) { PebbleNotifyNetworkChanged() } }
    private static var defaultTailscaleDir: String { let base = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask).first ?? FileManager.default.temporaryDirectory; return base.appendingPathComponent("tsnet", isDirectory: true).path }
    static func tailscaleStart(hostname: String = "", controlUrl: String = "", authKey: String = "") async -> MobileTailscaleStatus {
        triggerCellularProbeOnce()
        let dir = defaultTailscaleDir
        let trimmedHost = hostname.trimmingCharacters(in: .whitespacesAndNewlines)
        let resolvedHost: String
        if trimmedHost.isEmpty {
            resolvedHost = await MainActor.run { platformMobileTailscaleHostname() }
        } else {
            resolvedHost = TailscaleMobileHostname.normalizeExplicit(trimmedHost)
        }
        let json: String = await Task.detached {
            let d = strdup(dir), h = strdup(resolvedHost), c = strdup(controlUrl), k = strdup(authKey)
            defer { free(d); free(h); free(c); free(k) }
            guard let r = BothubTailscaleStart(d, h, c, k) else { return "{\"state\":\"error\",\"error\":\"null\"}" }
            defer { BothubFreeString(r) }
            return String(cString: r)
        }.value
        return (try? SharedJSONCodec.decode(MobileTailscaleStatus.self, from: Data(json.utf8))) ?? MobileTailscaleStatus(state: "error", error: "decode failed")
    }
    static func tailscaleStatus(includePeers: Bool = false) async -> MobileTailscaleStatus { let json: String = await Task.detached { guard let r = BothubTailscaleStatus(includePeers ? 1 : 0) else { return "{\"state\":\"disabled\"}" }; defer { BothubFreeString(r) }; return String(cString: r) }.value; return (try? SharedJSONCodec.decode(MobileTailscaleStatus.self, from: Data(json.utf8))) ?? MobileTailscaleStatus(state: "disabled") }
    static func tailscaleLogout() async -> MobileTailscaleStatus { let json: String = await Task.detached { guard let r = BothubTailscaleLogout() else { return "{\"state\":\"disabled\"}" }; defer { BothubFreeString(r) }; return String(cString: r) }.value; return (try? SharedJSONCodec.decode(MobileTailscaleStatus.self, from: Data(json.utf8))) ?? MobileTailscaleStatus(state: "disabled") }
    #else
    static func start(link: String, token: String) async throws -> (url: String, token: String) { throw HubError(message: L.t("connFailed")) }; static func startRace(candidates: [(link: String, token: String)], defaultToken: String, directTimeoutMs: Int = 1000, staggerMs: Int = 150, directOnly: Bool = false, onCellular: Bool = false, probePath: String? = nil) async throws -> (url: String, token: String, matchedLink: String) { throw HubError(message: L.t("connFailed")) }; static func stop() async {}; static func notifyNetworkChanged() {}; static func tailscaleStart(hostname: String = "", controlUrl: String = "", authKey: String = "") async -> MobileTailscaleStatus { MobileTailscaleStatus(state: "disabled") }; static func tailscaleStatus(includePeers: Bool = false) async -> MobileTailscaleStatus { MobileTailscaleStatus(state: "disabled") }
    static func tailscaleLogout() async -> MobileTailscaleStatus { MobileTailscaleStatus(state: "disabled") }
    #endif
}
enum SecureStore {
    #if os(iOS)
    private static let service = "local.bothub.apple"
    static func read(_ key: String) -> Data? { let q: [String: Any] = [kSecClass as String: kSecClassGenericPassword, kSecAttrService as String: service, kSecAttrAccount as String: key, kSecReturnData as String: true]; var out: AnyObject?; return SecItemCopyMatching(q as CFDictionary, &out) == errSecSuccess ? out as? Data : nil }
    static func write(_ key: String, _ data: Data?) { let q: [String: Any] = [kSecClass as String: kSecClassGenericPassword, kSecAttrService as String: service, kSecAttrAccount as String: key]; SecItemDelete(q as CFDictionary); guard let data else { return }; var add = q; add[kSecValueData as String] = data; add[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlock; SecItemAdd(add as CFDictionary, nil) }
    #else
    private static func sanitizeKey(_ key: String) -> String {
        var out = [UInt8]()
        out.reserveCapacity(key.utf8.count)
        for b in key.utf8 {
            if (b >= 0x30 && b <= 0x39) || (b >= 0x41 && b <= 0x5A) || (b >= 0x61 && b <= 0x7A) || b == 0x2E || b == 0x5F || b == 0x2D {
                out.append(b)
            } else {
                out.append(0x5F)
            }
        }
        return String(decoding: out, as: UTF8.self)
    }
    private static func fileURL(_ key: String) -> URL? { guard let base = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask).first else { return nil }; let pebbleDir = base.appendingPathComponent("pebble", isDirectory: true); let legacyDir = base.appendingPathComponent("bot-hub", isDirectory: true); var isDir: ObjCBool = false; let dir: URL; if FileManager.default.fileExists(atPath: pebbleDir.path, isDirectory: &isDir), isDir.boolValue { dir = pebbleDir } else if FileManager.default.fileExists(atPath: legacyDir.path, isDirectory: &isDir), isDir.boolValue { dir = legacyDir } else { dir = pebbleDir }; try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true, attributes: [.posixPermissions: 0o700]); try? FileManager.default.setAttributes([.posixPermissions: 0o700], ofItemAtPath: dir.path); let safeKey = sanitizeKey(key); return dir.appendingPathComponent("apple-\(safeKey).json") }
    static func read(_ key: String) -> Data? { guard let url = fileURL(key) else { return nil }; return try? Data(contentsOf: url) }
    private static func writeAtomicPrivate(_ data: Data, to url: URL) throws {
        let dir = url.deletingLastPathComponent(); let tmpName = ".\(url.lastPathComponent).\(UUID().uuidString).tmp"; let tmpURL = dir.appendingPathComponent(tmpName); let fd = open(tmpURL.path, O_WRONLY | O_CREAT | O_EXCL | O_NOFOLLOW, mode_t(0o600)); guard fd >= 0 else { throw POSIXError(POSIXErrorCode(rawValue: errno) ?? .EIO) }; var succeeded = false
        defer { close(fd); if !succeeded { unlink(tmpURL.path) } }
        _ = fchmod(fd, mode_t(0o600))
        try data.withUnsafeBytes { rawBuf in guard let basePtr = rawBuf.baseAddress else { return }; var remaining = rawBuf.count; var offset = 0; while remaining > 0 { let written = Darwin.write(fd, basePtr.advanced(by: offset), remaining); if written < 0 { if errno == EINTR { continue }; throw POSIXError(POSIXErrorCode(rawValue: errno) ?? .EIO) }; offset += written; remaining -= written } }
        _ = fsync(fd); guard rename(tmpURL.path, url.path) == 0 else { throw POSIXError(POSIXErrorCode(rawValue: errno) ?? .EIO) }; succeeded = true
    }
    static func write(_ key: String, _ data: Data?) { guard let url = fileURL(key) else { return }; if let data { try? writeAtomicPrivate(data, to: url) } else { try? FileManager.default.removeItem(at: url) } }
    #endif
}

struct ContextReceipt: Codable, Equatable, Identifiable {
    var id: Int64
    var ownerKind: String
    var ownerId: String
    var botId: String
    var sessionId: String?
    var turn: Int
    var harness: String
    var prefixHash: String?
    var warmCacheHit: Int
    var coldReason: String?
    var receiptJson: String
    var createdAt: String
}

struct CompactionBlock: Codable, Equatable, Identifiable {
    var id: String
    var botId: String?
    var sessionId: String?
    var tier: Int?
    var topic: String?
    var goal: String?
    var summary: String?
    var confirmedDecisions: [String]?
    var keyFiles: [String]?
    var activeErrors: [String]?
    var openTasks: [String]?
    var fromMsgId: String?
    var toMsgId: String?
    var msgCount: Int?
    var tokenBefore: Int?
    var tokenAfter: Int?
    var childBlockIds: [String]?
    var supersededBy: String?
    var createdAt: String?
}

struct ContextStatusResponse: Codable, Equatable {
    var botId: String?
    var sessionId: String?
    var harness: String?
    var compactionMode: String?
    var contextTokens: Int?
    var estimatedGrowthTokens: Int?
    var contextWindowTokens: Int?
    var softThresholdTokens: Int?
    var hardThresholdTokens: Int?
    var gateState: String?
    var activeBlocks: [CompactionBlock]?
    var lastReceipt: ContextReceipt?
    var queueHeld: Bool?
}

struct ExpandedMessageIndex: Codable, Equatable {
    var index: Int
    var messageId: String
    var role: String
    var createdAt: String
    var startLine: Int
    var endLine: Int
}

struct ExpandCompactedBlockResponse: Codable, Equatable {
    var block: CompactionBlock?
    var mode: String?
    var filePath: String?
    var totalMessages: Int?
    var returnedMessages: Int?
    var lineIndex: [ExpandedMessageIndex]?
    var truncated: Bool?
}

struct CompactionBlocksResponse: Codable, Equatable {
    var blocks: [CompactionBlock]?
}

struct ContextReceiptsResponse: Codable, Equatable {
    var receipts: [ContextReceipt]?
}
