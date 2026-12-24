// GENERATED FROM pebble-kit/sdk/apple/PebbleDesktopKit/Sources/PebbleDesktopKit/PebbleMeshPairing.swift
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-apple-mesh.sh to update.

import Foundation

// MARK: - Mesh Pairing Date & Formatting Helpers

/// Concurrency-safe ISO-8601 date parser for Pebble Mesh pairing timestamps.
public enum PebbleMeshDateParser {
    private static let fractionalFormat = Date.ISO8601FormatStyle(includingFractionalSeconds: true)
    private static let standardFormat = Date.ISO8601FormatStyle(includingFractionalSeconds: false)

    public static func parse(_ raw: String) -> Date? {
        let s = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !s.isEmpty else { return nil }
        if let d = try? fractionalFormat.parse(s) {
            return d
        }
        return try? standardFormat.parse(s)
    }

    public static func parse(_ raw: String?) -> Date? {
        guard let raw else { return nil }
        return parse(raw)
    }
}

/// Shared formatting and network-address helpers for Pebble Mesh pairing UX.
public enum PebblePairingHelpers {
    /// Formats a 6-character SAS verification code as `"XXX XXX"` (e.g., `"123456"` -> `"123 456"`).
    public static func formatSASCode(_ raw: String) -> String {
        let compact = raw.filter { !$0.isWhitespace }
        if compact.count == 6 {
            let idx = compact.index(compact.startIndex, offsetBy: 3)
            return "\(compact[..<idx]) \(compact[idx...])"
        }
        return raw
    }

    /// Returns a clean human-readable OS badge label (e.g., `"macOS"`, `"iOS"`, `"iPadOS"`, `"Linux"`).
    public static func osBadgeLabel(for os: String) -> String {
        let trimmed = os.trimmingCharacters(in: .whitespacesAndNewlines)
        let lowered = trimmed.lowercased()
        if lowered.contains("mac") || lowered.contains("darwin") {
            return "macOS"
        }
        if lowered.contains("linux") {
            return "Linux"
        }
        if lowered.contains("win") {
            return "Windows"
        }
        if lowered.contains("ipad") {
            return "iPadOS"
        }
        if lowered.contains("ios") || lowered.contains("iphone") {
            return "iOS"
        }
        if lowered.contains("android") {
            return "Android"
        }
        return trimmed
    }

    /// Formats a peer's OS and architecture for pairing approval cards (e.g., `"macOS · arm64"`).
    public static func formatJoinPlatform(os: String?, arch: String?) -> String {
        let osLabel = osBadgeLabel(for: os ?? "")
        let cleanArch = (arch ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !osLabel.isEmpty && !cleanArch.isEmpty {
            return "\(osLabel) · \(cleanArch)"
        }
        return !osLabel.isEmpty ? osLabel : cleanArch
    }

    /// Returns the SF Symbol name representing a peer's operating system.
    public static func platformSymbolName(for os: String) -> String {
        let lowered = os.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if lowered.contains("ipad") {
            return "ipad"
        }
        if lowered.contains("ios") || lowered.contains("iphone") {
            return "iphone"
        }
        if lowered.contains("mac") || lowered.contains("darwin") {
            return "desktopcomputer"
        }
        if lowered.contains("linux") {
            return "server.rack"
        }
        if lowered.contains("android") {
            return "candybarphone"
        }
        if lowered.contains("win") {
            return "pc"
        }
        return "laptopcomputer"
    }

    /// Reports whether `addr` (`host:port` or `host`) points to an RFC1918 private LAN or loopback IPv4 address.
    public static func isPrivateLANHostPort(_ addr: String) -> Bool {
        let s = addr.trimmingCharacters(in: .whitespacesAndNewlines)
        if s.hasPrefix("[") {
            return false // bracketed IPv6 literal
        }
        let host = s.split(separator: ":").first.map(String.init) ?? s
        if host.hasPrefix("192.168.") || host.hasPrefix("10.") || host.hasPrefix("127.") {
            return true
        }
        if host.hasPrefix("172.") {
            let parts = host.split(separator: ".")
            if parts.count == 4, let b1 = Int(parts[1]), (16...31).contains(b1) {
                return true
            }
        }
        return false
    }
}

// MARK: - Pairing Direction

/// Automatic pairing direction resolved from both sides' Mesh identity and peer counts.
/// Matches `pebble-kit` `ResolvePairingDirection`.
public enum PebblePairingDirection: String, Codable, Hashable, Sendable {
    case sameMesh = "same_mesh"
    case joinTarget = "join_target"
    case pullTarget = "pull_target"
    case choose = "choose"

    public static func resolve(
        localMeshID: String,
        localMeshSize: Int,
        targetMeshID: String,
        targetMeshSize: Int
    ) -> PebblePairingDirection {
        let lm = localMeshID.trimmingCharacters(in: .whitespacesAndNewlines)
        let tm = targetMeshID.trimmingCharacters(in: .whitespacesAndNewlines)
        let localTrusted = PebblePairingPreflight.isTrustedMeshID(lm)
        let targetTrusted = PebblePairingPreflight.isTrustedMeshID(tm)
        if localTrusted && targetTrusted && lm.caseInsensitiveCompare(tm) == .orderedSame {
            return .sameMesh
        }
        let lSize = max(1, localMeshSize)
        let tSize = max(1, targetMeshSize)
        if lSize <= 1 {
            return .joinTarget
        }
        // Fail-closed: never auto-derive pullTarget when either meshId is empty or untrusted.
        if !localTrusted || !targetTrusted {
            return .choose
        }
        if tSize <= 1 {
            return .pullTarget
        }
        return .choose
    }
}

// MARK: - Pairing Preflight Hard Gate

/// Canonical machine-readable error codes matching `pebble-kit/mesh/pairing_preflight.go`.
public enum PebblePairingPreflightErrorCode: String, Codable, Hashable, Sendable {
    case standalonePullUnsupported = "standalone_pull_unsupported"
    case untrustedMeshID = "untrusted_mesh_id"
    case nonEmptyMeshSwitchBlocked = "non_empty_mesh_switch_blocked"
    case selfPairingBlocked = "self_pairing_blocked"
    case alreadySameMesh = "already_same_mesh"
}

/// Structured error returned by `PebblePairingPreflight.validatePullEnroll(...)`.
public struct PebblePairingPreflightError: Error, LocalizedError, Hashable, Sendable {
    public var code: PebblePairingPreflightErrorCode
    public var message: String
    public var localMeshId: String
    public var targetMeshId: String
    public var targetPeerCount: Int
    public var requireConfirmation: Bool

    public init(
        code: PebblePairingPreflightErrorCode,
        message: String,
        localMeshId: String = "",
        targetMeshId: String = "",
        targetPeerCount: Int = 0,
        requireConfirmation: Bool = false
    ) {
        self.code = code
        self.message = message
        self.localMeshId = localMeshId
        self.targetMeshId = targetMeshId
        self.targetPeerCount = max(0, targetPeerCount)
        self.requireConfirmation = requireConfirmation
    }

    public var errorDescription: String? { message }
}

/// Node identity, topology, and Pebble Mesh capability context for pairing preflight checks.
public struct PebblePairingNodeContext: Codable, Hashable, Sendable {
    public var peerId: String
    public var meshId: String
    public var meshName: String
    public var meshSize: Int
    public var peerCount: Int
    public var pebbleLinked: Bool?
    public var hostUrl: String
    public var addrs: [String]

    public init(
        peerId: String = "",
        meshId: String = "",
        meshName: String = "",
        meshSize: Int = 1,
        peerCount: Int = 0,
        pebbleLinked: Bool? = nil,
        hostUrl: String = "",
        addrs: [String] = []
    ) {
        self.peerId = peerId
        self.meshId = meshId
        self.meshName = meshName
        self.meshSize = meshSize
        self.peerCount = peerCount
        self.pebbleLinked = pebbleLinked
        self.hostUrl = hostUrl
        self.addrs = addrs
    }

    public var effectivePeerCount: Int {
        if peerCount > 0 { return peerCount }
        if meshSize > 1 { return meshSize - 1 }
        return 0
    }

    public var effectiveMeshSize: Int {
        max(1, max(meshSize, peerCount > 0 ? peerCount + 1 : 1))
    }

    public var isNonEmptyMesh: Bool {
        peerCount > 0 || meshSize > 1
    }

    public var isStandaloneHost: Bool {
        pebbleLinked == false
    }

    public var isPebbleLinked: Bool {
        pebbleLinked == true
    }
}

/// Policy overrides for `PebblePairingPreflight.validatePullEnroll(...)`.
public struct PebblePullPreflightOptions: Hashable, Sendable {
    /// Must be explicitly set true (after owner confirmation) to switch a target node
    /// that already belongs to a non-empty healthy Mesh (`peerCount > 0` or `meshSize > 1`).
    public var allowReplaceNonEmptyMesh: Bool

    /// Rejects pullEnroll when `target.pebbleLinked` is `nil` (unknown) in addition to `false`.
    /// Note that `pebbleLinked == false` is ALWAYS hard-rejected regardless of this flag.
    public var requireTargetPebbleLinked: Bool

    /// Permits pullEnroll when `target.meshId` is empty (brand-new uninitialized node).
    /// Malformed or placeholder meshIds are still rejected.
    public var allowEmptyTargetMeshID: Bool

    /// Permits pullEnroll when local and target already share the same trusted meshId.
    public var allowSameMesh: Bool

    public init(
        allowReplaceNonEmptyMesh: Bool = false,
        requireTargetPebbleLinked: Bool = false,
        allowEmptyTargetMeshID: Bool = false,
        allowSameMesh: Bool = false
    ) {
        self.allowReplaceNonEmptyMesh = allowReplaceNonEmptyMesh
        self.requireTargetPebbleLinked = requireTargetPebbleLinked
        self.allowEmptyTargetMeshID = allowEmptyTargetMeshID
        self.allowSameMesh = allowSameMesh
    }
}

/// Upstream-first pairing preflight hard gates matching `pebble-kit/mesh/pairing_preflight.go`.
public enum PebblePairingPreflight {
    private static let untrustedPlaceholders: Set<String> = [
        "default", "unknown", "none", "null", "nil", "undefined", "n/a", "na", "standalone", "local"
    ]

    /// Reports whether `raw` is a non-empty, syntactically safe, non-placeholder Mesh ID.
    public static func isTrustedMeshID(_ raw: String) -> Bool {
        let s = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !s.isEmpty, s.utf8.count <= 128 else { return false }
        if s == "." || s == ".." || s.contains("..") || s.contains("/") || s.contains("\\") || s.contains("\0") {
            return false
        }
        for scalar in s.unicodeScalars {
            let v = scalar.value
            if v < 0x20 || v == 0x7F || scalar == " " || scalar == "\t" || scalar == "\r" || scalar == "\n" {
                return false
            }
        }
        if untrustedPlaceholders.contains(s.lowercased()) {
            return false
        }
        let trimmedDots = s.trimmingCharacters(in: CharacterSet(charactersIn: "."))
        return !trimmedDots.isEmpty
    }

    /// Validates whether `local` may pull-enroll `target` into `local`'s Mesh.
    public static func validatePullEnroll(
        local: PebblePairingNodeContext,
        target: PebblePairingNodeContext,
        options: PebblePullPreflightOptions = .init()
    ) -> Result<Void, PebblePairingPreflightError> {
        let localMesh = local.meshId.trimmingCharacters(in: .whitespacesAndNewlines)
        let targetMesh = target.meshId.trimmingCharacters(in: .whitespacesAndNewlines)

        if isSameNode(local, target) {
            return .failure(PebblePairingPreflightError(
                code: .selfPairingBlocked,
                message: "Cannot pull-enroll a node into itself",
                localMeshId: localMesh,
                targetMeshId: targetMesh
            ))
        }

        if target.isStandaloneHost {
            return .failure(PebblePairingPreflightError(
                code: .standalonePullUnsupported,
                message: "Standalone host (pebbleLinked=false) cannot be pulled into a Pebble Mesh; link local Pebble first or connect directly",
                localMeshId: localMesh,
                targetMeshId: targetMesh,
                targetPeerCount: target.effectivePeerCount
            ))
        }

        if local.isStandaloneHost {
            return .failure(PebblePairingPreflightError(
                code: .standalonePullUnsupported,
                message: "Standalone host (pebbleLinked=false) cannot initiate pullEnroll into a Pebble Mesh",
                localMeshId: localMesh,
                targetMeshId: targetMesh,
                targetPeerCount: target.effectivePeerCount
            ))
        }

        if options.requireTargetPebbleLinked && !target.isPebbleLinked {
            return .failure(PebblePairingPreflightError(
                code: .standalonePullUnsupported,
                message: "Target host has not confirmed Pebble Mesh capability (pebbleLinked!=true)",
                localMeshId: localMesh,
                targetMeshId: targetMesh,
                targetPeerCount: target.effectivePeerCount
            ))
        }

        if !isTrustedMeshID(localMesh) {
            return .failure(PebblePairingPreflightError(
                code: .untrustedMeshID,
                message: "Source meshId is missing or untrusted; refusing pullEnroll",
                localMeshId: localMesh,
                targetMeshId: targetMesh
            ))
        }

        if targetMesh.isEmpty {
            if !options.allowEmptyTargetMeshID {
                return .failure(PebblePairingPreflightError(
                    code: .untrustedMeshID,
                    message: "Target meshId is missing; refusing automatic pullEnroll",
                    localMeshId: localMesh,
                    targetMeshId: targetMesh
                ))
            }
        } else if !isTrustedMeshID(targetMesh) {
            return .failure(PebblePairingPreflightError(
                code: .untrustedMeshID,
                message: "Target meshId is untrusted; refusing pullEnroll",
                localMeshId: localMesh,
                targetMeshId: targetMesh
            ))
        }

        if !targetMesh.isEmpty && localMesh.caseInsensitiveCompare(targetMesh) == .orderedSame {
            if !options.allowSameMesh {
                return .failure(PebblePairingPreflightError(
                    code: .alreadySameMesh,
                    message: "Source and target are already in the same mesh",
                    localMeshId: localMesh,
                    targetMeshId: targetMesh,
                    targetPeerCount: target.effectivePeerCount
                ))
            }
            return .success(())
        }

        if target.isNonEmptyMesh && !options.allowReplaceNonEmptyMesh {
            let pc = target.effectivePeerCount
            return .failure(PebblePairingPreflightError(
                code: .nonEmptyMeshSwitchBlocked,
                message: "Target node already belongs to a healthy mesh with \(pc) paired peer(s); explicit confirmation is required to switch",
                localMeshId: localMesh,
                targetMeshId: targetMesh,
                targetPeerCount: pc,
                requireConfirmation: true
            ))
        }

        return .success(())
    }

    /// Throwing convenience wrapper over `validatePullEnroll(...)`.
    public static func checkPullEnroll(
        local: PebblePairingNodeContext,
        target: PebblePairingNodeContext,
        options: PebblePullPreflightOptions = .init()
    ) throws {
        if case .failure(let err) = validatePullEnroll(local: local, target: target, options: options) {
            throw err
        }
    }

    /// Resolves automatic pairing direction with full capability & non-empty Mesh safety gates.
    public static func resolveDirection(
        local: PebblePairingNodeContext,
        target: PebblePairingNodeContext
    ) -> PebblePairingDirection {
        if isSameNode(local, target) {
            return .sameMesh
        }
        let lm = local.meshId.trimmingCharacters(in: .whitespacesAndNewlines)
        let tm = target.meshId.trimmingCharacters(in: .whitespacesAndNewlines)
        let localTrusted = isTrustedMeshID(lm)
        let targetTrusted = isTrustedMeshID(tm)
        if localTrusted && targetTrusted && lm.caseInsensitiveCompare(tm) == .orderedSame {
            return .sameMesh
        }
        if local.effectiveMeshSize <= 1 {
            return .joinTarget
        }
        if target.isStandaloneHost {
            return .joinTarget
        }
        if local.isStandaloneHost || !localTrusted || !targetTrusted {
            return .choose
        }
        if target.isNonEmptyMesh {
            return .choose
        }
        return .pullTarget
    }

    private static func isSameNode(_ local: PebblePairingNodeContext, _ target: PebblePairingNodeContext) -> Bool {
        let lp = local.peerId.trimmingCharacters(in: .whitespacesAndNewlines)
        let tp = target.peerId.trimmingCharacters(in: .whitespacesAndNewlines)
        if !lp.isEmpty && !tp.isEmpty {
            return lp.caseInsensitiveCompare(tp) == .orderedSame
        }

        let lh = normalizeEndpoint(local.hostUrl)
        let th = normalizeEndpoint(target.hostUrl)
        if !lh.isEmpty && !th.isEmpty && lh == th {
            return true
        }

        if !local.addrs.isEmpty && !target.addrs.isEmpty {
            let localSet = Set(local.addrs.map(normalizeEndpoint).filter { !$0.isEmpty })
            for ta in target.addrs {
                let nta = normalizeEndpoint(ta)
                if !nta.isEmpty && localSet.contains(nta) {
                    return true
                }
            }
        }
        return false
    }

    private static func normalizeEndpoint(_ raw: String) -> String {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return "" }
        let candidate = trimmed.contains("://") ? trimmed : "http://\(trimmed)"
        guard let comps = URLComponents(string: candidate),
              let rawHost = comps.host?.trimmingCharacters(in: .whitespacesAndNewlines),
              !rawHost.isEmpty else {
            return ""
        }
        var host = rawHost.trimmingCharacters(in: CharacterSet(charactersIn: "[]")).lowercased()
        if host == "localhost" || host == "::1" || host == "127.0.0.1" || host.hasPrefix("127.") {
            host = "127.0.0.1"
        }
        let port: Int?
        if let p = comps.port {
            port = p
        } else if trimmed.contains("://") {
            let scheme = comps.scheme?.lowercased() ?? ""
            port = scheme == "https" ? 443 : (scheme == "http" ? 80 : nil)
        } else {
            port = nil
        }
        if let port {
            return "\(host):\(port)"
        }
        return host
    }
}

private func parseOptionalBoolQueryParam(_ raw: String?) -> Bool? {
    guard let s = raw?.trimmingCharacters(in: .whitespacesAndNewlines).lowercased(), !s.isEmpty else {
        return nil
    }
    switch s {
    case "1", "true", "yes": return true
    case "0", "false", "no": return false
    default: return nil
    }
}

// MARK: - Pairing & Mesh Invite URI Parsers / Builders

/// Parsed `pebble://pair?...`, `pebble-remote://pair?...`, or `pebble-mesh://pair?...` QR pairing URI.
public struct PebbleParsedPairingURI: Hashable, Sendable {
    public var rawURI: String
    public var hostUrl: String
    public var token: String
    public var peerId: String
    public var hostname: String
    public var inviteId: String
    public var meshId: String
    public var meshSize: Int
    public var peerCount: Int?
    public var pebbleLinked: Bool?

    public init(
        rawURI: String,
        hostUrl: String,
        token: String = "",
        peerId: String = "",
        hostname: String = "",
        inviteId: String = "",
        meshId: String = "",
        meshSize: Int = 1,
        peerCount: Int? = nil,
        pebbleLinked: Bool? = nil
    ) {
        self.rawURI = rawURI
        self.hostUrl = hostUrl
        self.token = token
        self.peerId = peerId
        self.hostname = hostname
        self.inviteId = inviteId
        self.meshId = meshId
        self.meshSize = max(1, meshSize)
        self.peerCount = peerCount.flatMap { $0 >= 0 ? $0 : nil }
        self.pebbleLinked = pebbleLinked
    }

    public static func parse(_ raw: String) -> PebbleParsedPairingURI? {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty,
              let components = URLComponents(string: trimmed),
              let scheme = components.scheme?.lowercased(),
              scheme == "pebble" || scheme == "pebble-remote" || scheme == "pebble-mesh" else {
            return nil
        }

        let hostAction = components.host?.lowercased() ?? ""
        let pathAction = components.path.trimmingCharacters(in: CharacterSet(charactersIn: "/")).lowercased()
        guard hostAction == "pair" || pathAction == "pair" else {
            return nil
        }

        var params: [String: String] = [:]
        for item in components.queryItems ?? [] {
            if let value = item.value {
                params[item.name.lowercased()] = value
            }
        }

        guard let rawHost = params["host"]?.trimmingCharacters(in: .whitespacesAndNewlines),
              !rawHost.isEmpty else {
            return nil
        }

        let token = params["token"]?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        let inviteId = params["invite"]?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        guard !token.isEmpty || !inviteId.isEmpty else {
            return nil
        }

        let peerId = params["peer"]?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        let hostname = params["name"]?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        let meshId = (params["mesh"] ?? params["m"])?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        let rawSize = (params["size"] ?? params["s"])?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        let meshSize = max(1, Int(rawSize) ?? 1)
        let rawPeerCount = (params["pc"] ?? params["peercount"])?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        let peerCount = Int(rawPeerCount).flatMap { $0 >= 0 ? $0 : nil }
        let pebbleLinked = parseOptionalBoolQueryParam(params["pl"] ?? params["pebblelinked"])

        return PebbleParsedPairingURI(
            rawURI: trimmed,
            hostUrl: rawHost,
            token: token,
            peerId: peerId,
            hostname: hostname,
            inviteId: inviteId,
            meshId: meshId,
            meshSize: meshSize,
            peerCount: peerCount,
            pebbleLinked: pebbleLinked
        )
    }

    public static func isValid(_ raw: String) -> Bool {
        parse(raw) != nil
    }

    /// Builds a canonical `pebble://pair?...` (or custom scheme) URI string.
    public static func build(
        scheme: String = "pebble",
        hostUrl: String,
        token: String = "",
        inviteId: String = "",
        peerId: String = "",
        hostname: String = "",
        meshId: String = "",
        meshSize: Int = 1,
        peerCount: Int? = nil,
        pebbleLinked: Bool? = nil
    ) -> String? {
        let cleanHost = hostUrl.trimmingCharacters(in: .whitespacesAndNewlines)
        let cleanToken = token.trimmingCharacters(in: .whitespacesAndNewlines)
        let cleanInvite = inviteId.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !cleanHost.isEmpty, (!cleanToken.isEmpty || !cleanInvite.isEmpty) else {
            return nil
        }

        var comps = URLComponents()
        comps.scheme = scheme
        comps.host = "pair"

        var items: [URLQueryItem] = [URLQueryItem(name: "host", value: cleanHost)]
        if !cleanToken.isEmpty {
            items.append(URLQueryItem(name: "token", value: cleanToken))
        }
        if !cleanInvite.isEmpty {
            items.append(URLQueryItem(name: "invite", value: cleanInvite))
        }
        let cleanPeer = peerId.trimmingCharacters(in: .whitespacesAndNewlines)
        if !cleanPeer.isEmpty {
            items.append(URLQueryItem(name: "peer", value: cleanPeer))
        }
        let cleanName = hostname.trimmingCharacters(in: .whitespacesAndNewlines)
        if !cleanName.isEmpty {
            items.append(URLQueryItem(name: "name", value: cleanName))
        }
        let cleanMesh = meshId.trimmingCharacters(in: .whitespacesAndNewlines)
        if !cleanMesh.isEmpty {
            items.append(URLQueryItem(name: "mesh", value: cleanMesh))
        }
        if meshSize > 1 {
            items.append(URLQueryItem(name: "size", value: String(meshSize)))
        }
        if let peerCount, peerCount > 0 {
            items.append(URLQueryItem(name: "pc", value: String(peerCount)))
        }
        if let pebbleLinked {
            items.append(URLQueryItem(name: "pl", value: pebbleLinked ? "1" : "0"))
        }
        comps.queryItems = items
        return comps.string
    }
}

/// Parsed `pebble://join?...`, `bothub://join?...`, or `pebble-mesh://join?...` Mesh invite URI.
public struct PebbleParsedMeshInviteURI: Hashable, Sendable {
    public var peerId: String
    public var enrollToken: String
    public var addrs: [String]
    public var relay: String
    public var tailcat: String
    public var name: String
    public var meshId: String
    public var meshSize: Int
    public var peerCount: Int?
    public var pebbleLinked: Bool?

    public init(
        peerId: String,
        enrollToken: String = "",
        addrs: [String] = [],
        relay: String = "",
        tailcat: String = "",
        name: String = "",
        meshId: String = "",
        meshSize: Int = 1,
        peerCount: Int? = nil,
        pebbleLinked: Bool? = nil
    ) {
        self.peerId = peerId
        self.enrollToken = enrollToken
        self.addrs = addrs
        self.relay = relay
        self.tailcat = tailcat
        self.name = name
        self.meshId = meshId
        self.meshSize = max(1, meshSize)
        self.peerCount = peerCount.flatMap { $0 >= 0 ? $0 : nil }
        self.pebbleLinked = pebbleLinked
    }

    public static func parse(_ raw: String) -> PebbleParsedMeshInviteURI? {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        let lower = trimmed.lowercased()
        guard (lower.hasPrefix("pebble://join") || lower.hasPrefix("bothub://join") || lower.hasPrefix("pebble-mesh://join")),
              let comps = URLComponents(string: trimmed) else {
            return nil
        }
        let items = comps.queryItems ?? []
        func q(_ name: String) -> String {
            items.first(where: { $0.name == name })?.value?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        }
        let peerId = q("p")
        guard !peerId.isEmpty else { return nil }
        let addrs = q("a")
            .split(separator: ",")
            .map { String($0).trimmingCharacters(in: .whitespacesAndNewlines) }
            .filter { !$0.isEmpty }
        let parsedSize = Int(q("s")).flatMap { $0 > 0 ? $0 : nil } ?? 1
        let parsedPeerCount = Int(q("pc")).flatMap { $0 >= 0 ? $0 : nil }
        let parsedPebbleLinked = parseOptionalBoolQueryParam(q("pl"))
        return PebbleParsedMeshInviteURI(
            peerId: peerId,
            enrollToken: q("t"),
            addrs: addrs,
            relay: q("r"),
            tailcat: q("tc"),
            name: q("n"),
            meshId: q("m"),
            meshSize: parsedSize,
            peerCount: parsedPeerCount,
            pebbleLinked: parsedPebbleLinked
        )
    }

    public static func isValid(_ raw: String) -> Bool {
        parse(raw) != nil
    }

    /// Builds a canonical `pebble://join?...` URI string.
    public static func build(
        scheme: String = "pebble",
        peerId: String,
        enrollToken: String = "",
        addrs: [String] = [],
        relay: String = "",
        tailcat: String = "",
        name: String = "",
        meshId: String = "",
        meshSize: Int = 1,
        peerCount: Int? = nil,
        pebbleLinked: Bool? = nil
    ) -> String? {
        let cleanPeer = peerId.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !cleanPeer.isEmpty else { return nil }

        var comps = URLComponents()
        comps.scheme = scheme
        comps.host = "join"

        var items: [URLQueryItem] = [URLQueryItem(name: "p", value: cleanPeer)]
        let cleanToken = enrollToken.trimmingCharacters(in: .whitespacesAndNewlines)
        if !cleanToken.isEmpty {
            items.append(URLQueryItem(name: "t", value: cleanToken))
        }
        let cleanAddrs = addrs.map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }.filter { !$0.isEmpty }
        if !cleanAddrs.isEmpty {
            items.append(URLQueryItem(name: "a", value: cleanAddrs.joined(separator: ",")))
        }
        let cleanRelay = relay.trimmingCharacters(in: .whitespacesAndNewlines)
        if !cleanRelay.isEmpty {
            items.append(URLQueryItem(name: "r", value: cleanRelay))
        }
        let cleanTailcat = tailcat.trimmingCharacters(in: .whitespacesAndNewlines)
        if !cleanTailcat.isEmpty {
            items.append(URLQueryItem(name: "tc", value: cleanTailcat))
        }
        let cleanName = name.trimmingCharacters(in: .whitespacesAndNewlines)
        if !cleanName.isEmpty {
            items.append(URLQueryItem(name: "n", value: cleanName))
        }
        let cleanMesh = meshId.trimmingCharacters(in: .whitespacesAndNewlines)
        if !cleanMesh.isEmpty {
            items.append(URLQueryItem(name: "m", value: cleanMesh))
        }
        if meshSize > 1 {
            items.append(URLQueryItem(name: "s", value: String(meshSize)))
        }
        if let peerCount, peerCount > 0 {
            items.append(URLQueryItem(name: "pc", value: String(peerCount)))
        }
        if let pebbleLinked {
            items.append(URLQueryItem(name: "pl", value: pebbleLinked ? "1" : "0"))
        }
        comps.queryItems = items
        return comps.string
    }

    /// Derives available transport channels (`"lan"`, `"tailcat"`, `"relay"`) from this invite.
    public var effectiveChannels: [String] {
        var out: [String] = []
        if !addrs.isEmpty { out.append("lan") }
        if !tailcat.isEmpty { out.append("tailcat") }
        if !relay.isEmpty { out.append("relay") }
        return out
    }

    /// Builds ordered `mesh://` and optional `tailcat://` candidate links for connection racing.
    /// On cellular-only networks, private RFC1918 IPv4 LAN addresses are omitted when WAN/indirect paths exist.
    public func raceCandidateLinks(cellularOnly: Bool, defaultTailcatPort: Int = 3789) -> [String] {
        var out: [String] = []
        let cleanAddrs = addrs.map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }.filter { !$0.isEmpty }
        let publicAddrs = cleanAddrs.filter { !PebblePairingHelpers.isPrivateLANHostPort($0) }
        let lanAddrs = cleanAddrs.filter { PebblePairingHelpers.isPrivateLANHostPort($0) }
        let hasIndirect = !relay.isEmpty || !tailcat.isEmpty
        let orderedAddrs: [String]
        if cellularOnly && (!publicAddrs.isEmpty || hasIndirect) {
            orderedAddrs = publicAddrs
        } else {
            orderedAddrs = lanAddrs + publicAddrs
        }

        var queryParts: [String] = []
        if orderedAddrs.count > 1 {
            let extras = orderedAddrs.dropFirst().joined(separator: ",")
            let encExtras = extras.addingPercentEncoding(withAllowedCharacters: .urlQueryAllowed) ?? extras
            queryParts.append("a=\(encExtras)")
        }
        if !relay.isEmpty {
            let encRelay = relay.addingPercentEncoding(withAllowedCharacters: .urlQueryAllowed) ?? relay
            queryParts.append("relay=\(encRelay)")
        }
        if !tailcat.isEmpty {
            let encTailcat = tailcat.addingPercentEncoding(withAllowedCharacters: .urlQueryAllowed) ?? tailcat
            queryParts.append("tailcat=\(encTailcat)")
        }
        let suffix = queryParts.isEmpty ? "" : "?\(queryParts.joined(separator: "&"))"
        if let primary = orderedAddrs.first {
            out.append("\(PebbleMeshURL.canonicalPrefix)\(peerId)@\(primary)\(suffix)")
        } else if hasIndirect {
            out.append("\(PebbleMeshURL.canonicalPrefix)\(peerId)\(suffix)")
        }
        if !tailcat.isEmpty {
            let lowerTC = tailcat.lowercased()
            let tcLink = lowerTC.hasPrefix("tailcat://") ? tailcat : "tailcat://connect/\(tailcat)?port=\(defaultTailcatPort)"
            if !out.contains(tcLink) {
                out.append(tcLink)
            }
        }
        return out
    }
}

// MARK: - Unified Pairing URI Dispatcher (pair / join / pair/v2)

/// Parsed `pebble://pair/v2?...` QR pairing payload (matches `pebble-kit/pairing/uri.go`).
public struct PebbleParsedPairV2URI: Hashable, Sendable {
    public var rawURI: String
    public var sessionId: String
    public var hostFingerprint: String
    public var hostPeerId: String
    public var pairSecretBase64URL: String
    public var sessionNonceBase64URL: String
    public var endpoints: [String]
    public var relay: String
    public var hostName: String
    public var expiresAtUnix: Int64

    public init(
        rawURI: String,
        sessionId: String,
        hostFingerprint: String,
        hostPeerId: String = "",
        pairSecretBase64URL: String,
        sessionNonceBase64URL: String,
        endpoints: [String] = [],
        relay: String = "",
        hostName: String = "",
        expiresAtUnix: Int64
    ) {
        self.rawURI = rawURI
        self.sessionId = sessionId
        self.hostFingerprint = hostFingerprint
        self.hostPeerId = hostPeerId
        self.pairSecretBase64URL = pairSecretBase64URL
        self.sessionNonceBase64URL = sessionNonceBase64URL
        self.endpoints = endpoints
        self.relay = relay
        self.hostName = hostName
        self.expiresAtUnix = expiresAtUnix
    }

    public func isExpired(at date: Date = Date()) -> Bool {
        Int64(date.timeIntervalSince1970) >= expiresAtUnix
    }

    public static func parse(_ raw: String) -> PebbleParsedPairV2URI? {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty,
              let comps = URLComponents(string: trimmed),
              let scheme = comps.scheme?.lowercased(),
              scheme == "pebble",
              comps.host?.lowercased() == "pair",
              comps.path == "/v2" else {
            return nil
        }

        var sid = ""
        var fp = ""
        var secret = ""
        var nonce = ""
        var expRaw = ""
        var hostPeerId = ""
        var relay = ""
        var hostName = ""
        var endpoints: [String] = []

        for item in comps.queryItems ?? [] {
            let rawVal = item.value ?? ""
            let val = rawVal.replacingOccurrences(of: "+", with: " ").trimmingCharacters(in: .whitespacesAndNewlines)
            switch item.name {
            case "sid": if sid.isEmpty { sid = val }
            case "fp": if fp.isEmpty { fp = val.lowercased() }
            case "s": if secret.isEmpty { secret = rawVal.trimmingCharacters(in: .whitespacesAndNewlines) }
            case "n": if nonce.isEmpty { nonce = rawVal.trimmingCharacters(in: .whitespacesAndNewlines) }
            case "exp": if expRaw.isEmpty { expRaw = val }
            case "p": if hostPeerId.isEmpty { hostPeerId = val }
            case "r": if relay.isEmpty { relay = val }
            case "h": if hostName.isEmpty { hostName = val }
            case "e": if !val.isEmpty { endpoints.append(val) }
            default: break
            }
        }

        guard !sid.isEmpty,
              fp.count == 64,
              fp.allSatisfy({ $0.isHexDigit }),
              let expUnix = Int64(expRaw), expUnix > 0,
              decodeBase64URL(secret)?.count == 16,
              decodeBase64URL(nonce)?.count == 16 else {
            return nil
        }
        if !hostPeerId.isEmpty, (hostPeerId.count != 64 || !hostPeerId.allSatisfy({ $0.isHexDigit })) {
            return nil
        }

        return PebbleParsedPairV2URI(
            rawURI: trimmed,
            sessionId: sid,
            hostFingerprint: fp,
            hostPeerId: hostPeerId.lowercased(),
            pairSecretBase64URL: secret,
            sessionNonceBase64URL: nonce,
            endpoints: endpoints,
            relay: relay,
            hostName: hostName,
            expiresAtUnix: expUnix
        )
    }

    private static func decodeBase64URL(_ raw: String) -> Data? {
        var b64 = raw.replacingOccurrences(of: "-", with: "+").replacingOccurrences(of: "_", with: "/")
        let rem = b64.count % 4
        if rem > 0 {
            b64.append(String(repeating: "=", count: 4 - rem))
        }
        return Data(base64Encoded: b64)
    }
}

/// Unified pairing QR dispatcher covering `pebble://pair/v2`, `pebble://pair`, and `pebble://join` / `bothub://join`.
public enum PebblePairingPayload: Hashable, Sendable {
    case pairV1(PebbleParsedPairingURI)
    case join(PebbleParsedMeshInviteURI)
    case pairV2(PebbleParsedPairV2URI)

    public static func parse(_ raw: String) -> PebblePairingPayload? {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return nil }
        if let v2 = PebbleParsedPairV2URI.parse(trimmed) {
            return .pairV2(v2)
        }
        if let v1 = PebbleParsedPairingURI.parse(trimmed) {
            return .pairV1(v1)
        }
        if let invite = PebbleParsedMeshInviteURI.parse(trimmed) {
            return .join(invite)
        }
        return nil
    }

    public static func isValid(_ raw: String) -> Bool {
        parse(raw) != nil
    }
}

// MARK: - Canonical pebble://mesh/... URL Helpers

/// Shared canonical `pebble://mesh/...` URL helpers with full backward compatibility
/// for legacy `mesh://` and `tailcat://` links and automatic on-connect upgrade selection.
public enum PebbleMeshURL {
    public static let canonicalPrefix = "pebble://mesh/"
    public static let legacyMeshPrefix = "mesh://"
    public static let legacyTailcatPrefix = "tailcat://"

    public static func isCanonicalMesh(_ raw: String) -> Bool {
        raw.trimmingCharacters(in: .whitespacesAndNewlines).lowercased().hasPrefix(canonicalPrefix)
    }

    public static func isLegacyMesh(_ raw: String) -> Bool {
        raw.trimmingCharacters(in: .whitespacesAndNewlines).lowercased().hasPrefix(legacyMeshPrefix)
    }

    public static func isTailcat(_ raw: String) -> Bool {
        raw.trimmingCharacters(in: .whitespacesAndNewlines).lowercased().hasPrefix(legacyTailcatPrefix)
    }

    /// Returns `true` for either canonical `pebble://mesh/...` or legacy `mesh://...`.
    public static func isAnyMesh(_ raw: String) -> Bool {
        let lower = raw.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        return lower.hasPrefix(canonicalPrefix) || lower.hasPrefix(legacyMeshPrefix)
    }

    /// Returns `true` for legacy `mesh://...` or `tailcat://...` links that should upgrade
    /// to canonical `pebble://mesh/...` upon successful connection.
    public static func isLegacyPrefix(_ raw: String) -> Bool {
        let lower = raw.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        return lower.hasPrefix(legacyMeshPrefix) || lower.hasPrefix(legacyTailcatPrefix)
    }

    /// Strips either `pebble://mesh/` or `mesh://` prefix and returns the remaining body.
    public static func stripMeshPrefix(_ raw: String) -> String? {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        let lower = trimmed.lowercased()
        if lower.hasPrefix(canonicalPrefix) {
            return String(trimmed.dropFirst(canonicalPrefix.count))
        }
        if lower.hasPrefix(legacyMeshPrefix) {
            return String(trimmed.dropFirst(legacyMeshPrefix.count))
        }
        return nil
    }

    /// Converts legacy `mesh://...` into canonical `pebble://mesh/...` while preserving
    /// path, query, and fragment verbatim. Leaves `tailcat://` and HTTP(S) URLs unchanged.
    public static func canonicalize(_ raw: String) -> String {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        if let rest = stripMeshPrefix(trimmed) {
            return canonicalPrefix + rest
        }
        return trimmed
    }

    /// Extracts the peer ID component (before `@` or `?`/`#`/`/`) from a mesh URL.
    public static func extractPeerID(_ raw: String) -> String? {
        guard let rest = stripMeshPrefix(raw) else { return nil }
        let beforeQuery = rest.split(whereSeparator: { $0 == "?" || $0 == "#" || $0 == "/" }).first.map(String.init) ?? rest
        let candidate: String
        if let atIdx = beforeQuery.firstIndex(of: "@") {
            candidate = String(beforeQuery[..<atIdx])
        } else {
            candidate = beforeQuery
        }
        let clean = candidate.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        return clean.isEmpty ? nil : clean
    }

    /// Reports whether a mesh/tailcat URL carries a WAN/remote-reachable transport endpoint.
    public static func hasRemoteEndpoint(_ raw: String) -> Bool {
        let lower = raw.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if lower.hasPrefix(legacyTailcatPrefix) { return true }
        return lower.contains("tailcat=") || lower.contains("relay=") || lower.contains("ep=")
    }

    /// Selects the canonical `pebble://mesh/...` URL to auto-upgrade a legacy `tailcat://`
    /// or bare `mesh://` saved server address immediately after a successful connection.
    ///
    /// - Returns `nil` if `currentAddress` is already canonical `pebble://mesh/...` or not a legacy mesh/tailcat URL.
    /// - For `tailcat://`: only upgrades when a WAN-capable (`tailcat=`/`relay=`/`ep=`) replacement is available
    ///   (never downgrades a remote-reachable `tailcat://` profile to a LAN-only address).
    /// - For legacy `mesh://`: prefers a WAN-capable canonical replacement from `directMeshLink`/`meshEntryLinks`
    ///   (matching peer ID when available), and if none is available (or the current address is already WAN-capable),
    ///   upgrades the prefix directly to `pebble://mesh/...` preserving all existing endpoints/query parameters.
    public static func preferredUpgradedAddress(
        currentAddress: String,
        meshEntryLinks: [String]?,
        directMeshLink: String?
    ) -> String? {
        let trimmed = currentAddress.trimmingCharacters(in: .whitespacesAndNewlines)
        guard isLegacyPrefix(trimmed) else { return nil }

        var candidates: [String] = []
        if let direct = directMeshLink?.trimmingCharacters(in: .whitespacesAndNewlines), !direct.isEmpty {
            candidates.append(direct)
        }
        if let links = meshEntryLinks {
            for raw in links {
                let c = raw.trimmingCharacters(in: .whitespacesAndNewlines)
                if !c.isEmpty { candidates.append(c) }
            }
        }

        if isTailcat(trimmed) {
            let lower = trimmed.lowercased()
            let legacyTailcatID: String = {
                guard let range = lower.range(of: "tailcat://connect/") else { return "" }
                let rest = trimmed[range.upperBound...]
                let idPart = rest.split(whereSeparator: { $0 == "?" || $0 == "#" || $0 == "/" }).first
                return idPart.map { String($0).lowercased() } ?? ""
            }()
            var firstRemote: String? = nil
            for raw in candidates {
                guard isAnyMesh(raw), hasRemoteEndpoint(raw) else { continue }
                let canonical = canonicalize(raw)
                if !legacyTailcatID.isEmpty, canonical.lowercased().contains(legacyTailcatID) {
                    return canonical
                }
                if firstRemote == nil {
                    firstRemote = canonical
                }
            }
            return firstRemote
        }

        // Legacy bare `mesh://...`:
        let currentPeerID = extractPeerID(trimmed)
        let currentHasRemote = hasRemoteEndpoint(trimmed)
        var firstRemoteMatch: String? = nil
        var firstRemoteAny: String? = nil
        for raw in candidates {
            guard isAnyMesh(raw), hasRemoteEndpoint(raw) else { continue }
            let canonical = canonicalize(raw)
            if let curPID = currentPeerID, extractPeerID(canonical) == curPID {
                if firstRemoteMatch == nil { firstRemoteMatch = canonical }
            } else if firstRemoteAny == nil {
                firstRemoteAny = canonical
            }
        }
        if let match = firstRemoteMatch {
            return match
        }
        if !currentHasRemote, let remote = firstRemoteAny {
            return remote
        }
        // Preserve existing endpoints/query parameters while upgrading bare `mesh://` -> `pebble://mesh/`.
        return canonicalize(trimmed)
    }
}

// MARK: - Shared Mesh Pairing DTOs

/// Unified Mesh pairing invite record returned by `/api/mesh/invites` across Pebble hosts.
public struct PebbleMeshInvite: Codable, Identifiable, Hashable, Sendable {
    public var id: String
    public var uri: String
    public var hostUrl: String
    public var peerId: String
    public var hostname: String
    public var meshId: String
    public var meshSize: Int
    public var peerCount: Int?
    public var pebbleLinked: Bool?
    public var meshLink: String?
    public var tailcatLink: String?
    public var channels: [String]?
    public var qrUrl: String
    public var createdAt: String
    public var expiresAt: String
    public var ttlSeconds: Int
    public var maxUses: Int
    public var usedCount: Int

    public init(
        id: String = "",
        uri: String = "",
        hostUrl: String = "",
        peerId: String = "",
        hostname: String = "",
        meshId: String = "",
        meshSize: Int = 1,
        peerCount: Int? = nil,
        pebbleLinked: Bool? = nil,
        meshLink: String? = nil,
        tailcatLink: String? = nil,
        channels: [String]? = nil,
        qrUrl: String = "",
        createdAt: String = "",
        expiresAt: String = "",
        ttlSeconds: Int = 300,
        maxUses: Int = 1,
        usedCount: Int = 0
    ) {
        self.id = id
        self.uri = uri
        self.hostUrl = hostUrl
        self.peerId = peerId
        self.hostname = hostname
        self.meshId = meshId
        self.meshSize = max(1, meshSize)
        self.peerCount = peerCount
        self.pebbleLinked = pebbleLinked
        self.meshLink = meshLink
        self.tailcatLink = tailcatLink
        self.channels = channels
        self.qrUrl = qrUrl
        self.createdAt = createdAt
        self.expiresAt = expiresAt
        self.ttlSeconds = ttlSeconds
        self.maxUses = maxUses
        self.usedCount = usedCount
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decodeIfPresent(String.self, forKey: .id) ?? ""
        uri = try c.decodeIfPresent(String.self, forKey: .uri) ?? ""
        hostUrl = try c.decodeIfPresent(String.self, forKey: .hostUrl) ?? ""
        peerId = try c.decodeIfPresent(String.self, forKey: .peerId) ?? ""
        hostname = try c.decodeIfPresent(String.self, forKey: .hostname) ?? ""
        meshId = try c.decodeIfPresent(String.self, forKey: .meshId) ?? ""
        meshSize = max(1, try c.decodeIfPresent(Int.self, forKey: .meshSize) ?? 1)
        peerCount = try c.decodeIfPresent(Int.self, forKey: .peerCount)
        pebbleLinked = try c.decodeIfPresent(Bool.self, forKey: .pebbleLinked)
        meshLink = try c.decodeIfPresent(String.self, forKey: .meshLink)
        tailcatLink = try c.decodeIfPresent(String.self, forKey: .tailcatLink)
        channels = try c.decodeIfPresent([String].self, forKey: .channels)
        qrUrl = try c.decodeIfPresent(String.self, forKey: .qrUrl) ?? ""
        createdAt = try c.decodeIfPresent(String.self, forKey: .createdAt) ?? ""
        expiresAt = try c.decodeIfPresent(String.self, forKey: .expiresAt) ?? ""
        ttlSeconds = try c.decodeIfPresent(Int.self, forKey: .ttlSeconds) ?? 300
        maxUses = try c.decodeIfPresent(Int.self, forKey: .maxUses) ?? 1
        usedCount = try c.decodeIfPresent(Int.self, forKey: .usedCount) ?? 0
    }

    public var expiresDate: Date? {
        PebbleMeshDateParser.parse(expiresAt)
    }

    public var remainingUses: Int {
        max(0, maxUses - usedCount)
    }

    public var effectiveChannels: [String] {
        if let channels, !channels.isEmpty {
            return channels
        }
        var out: [String] = []
        if uri.contains("a=") { out.append("lan") }
        if uri.contains("tc=") { out.append("tailcat") }
        if uri.contains("r=") { out.append("relay") }
        return out
    }

    public func remainingSeconds(at now: Date = Date()) -> Int {
        guard let exp = expiresDate else {
            return max(0, ttlSeconds)
        }
        return max(0, Int(ceil(exp.timeIntervalSince(now))))
    }

    public func isExpired(at now: Date = Date()) -> Bool {
        guard let exp = expiresDate else { return false }
        return now >= exp
    }
}

/// Real-time notification payload emitted when a Mesh invite is consumed by a joining device.
public struct PebbleMeshInviteUsedEvent: Codable, Hashable, Sendable {
    public var inviteId: String
    public var deviceName: String
    public var os: String?
    public var role: String?
    public var usedCount: Int
    public var maxUses: Int
    public var remainingUses: Int
    public var exhausted: Bool
    public var joinedAt: String?

    public init(
        inviteId: String,
        deviceName: String,
        os: String? = nil,
        role: String? = nil,
        usedCount: Int = 1,
        maxUses: Int = 1,
        remainingUses: Int = 0,
        exhausted: Bool = true,
        joinedAt: String? = nil
    ) {
        self.inviteId = inviteId
        self.deviceName = deviceName
        self.os = os
        self.role = role
        self.usedCount = usedCount
        self.maxUses = maxUses
        self.remainingUses = remainingUses
        self.exhausted = exhausted
        self.joinedAt = joinedAt
    }
}

/// Unified pending host/LAN join approval request model.
/// Decodes both `requestId`/`deviceName` (Pebble Remote Desktop) and `id`/`name` (Pebble Hub) payloads.
public struct PebbleMeshJoinRequest: Codable, Identifiable, Hashable, Sendable {
    public var id: String
    public var peerId: String
    public var deviceName: String
    public var os: String
    public var arch: String
    public var role: String
    public var priorityTier: String?
    public var remoteAddr: String
    public var source: String?
    public var direction: String
    public var targetMeshId: String
    public var targetMeshName: String
    public var sasCode: String
    public var status: String
    public var createdAt: String
    public var expiresAt: String

    private enum CodingKeys: String, CodingKey {
        case id
        case requestId
        case peerId
        case deviceName
        case name
        case os
        case arch
        case role
        case priorityTier
        case remoteAddr
        case source
        case direction
        case targetMeshId
        case targetMeshName
        case sasCode
        case status
        case createdAt
        case expiresAt
    }

    public init(
        id: String = UUID().uuidString,
        peerId: String = "",
        deviceName: String = "New Device",
        os: String = "",
        arch: String = "",
        role: String = "",
        priorityTier: String? = nil,
        remoteAddr: String = "",
        source: String? = nil,
        direction: String = "join",
        targetMeshId: String = "",
        targetMeshName: String = "",
        sasCode: String = "",
        status: String = "pending",
        createdAt: String = "",
        expiresAt: String = ""
    ) {
        self.id = id
        self.peerId = peerId
        self.deviceName = deviceName
        self.os = os
        self.arch = arch
        self.role = role
        self.priorityTier = priorityTier
        self.remoteAddr = remoteAddr
        self.source = source
        self.direction = direction
        self.targetMeshId = targetMeshId
        self.targetMeshName = targetMeshName
        self.sasCode = sasCode
        self.status = status
        self.createdAt = createdAt
        self.expiresAt = expiresAt
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        let reqId = try c.decodeIfPresent(String.self, forKey: .requestId)
        let plainId = try c.decodeIfPresent(String.self, forKey: .id)
        let resolvedId = [reqId, plainId].compactMap { $0 }.first { !$0.isEmpty }
        id = resolvedId ?? UUID().uuidString

        peerId = try c.decodeIfPresent(String.self, forKey: .peerId) ?? ""
        let devName = try c.decodeIfPresent(String.self, forKey: .deviceName)
        let plainName = try c.decodeIfPresent(String.self, forKey: .name)
        deviceName = [devName, plainName].compactMap { $0 }.first { !$0.isEmpty } ?? "New Device"

        os = try c.decodeIfPresent(String.self, forKey: .os) ?? ""
        arch = try c.decodeIfPresent(String.self, forKey: .arch) ?? ""
        role = try c.decodeIfPresent(String.self, forKey: .role) ?? ""
        priorityTier = try c.decodeIfPresent(String.self, forKey: .priorityTier)
        remoteAddr = try c.decodeIfPresent(String.self, forKey: .remoteAddr) ?? ""
        source = try c.decodeIfPresent(String.self, forKey: .source)
        direction = try c.decodeIfPresent(String.self, forKey: .direction) ?? "join"
        targetMeshId = try c.decodeIfPresent(String.self, forKey: .targetMeshId) ?? ""
        targetMeshName = try c.decodeIfPresent(String.self, forKey: .targetMeshName) ?? ""
        sasCode = try c.decodeIfPresent(String.self, forKey: .sasCode) ?? ""
        status = try c.decodeIfPresent(String.self, forKey: .status) ?? "pending"
        createdAt = try c.decodeIfPresent(String.self, forKey: .createdAt) ?? ""
        expiresAt = try c.decodeIfPresent(String.self, forKey: .expiresAt) ?? ""
    }

    public func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(id, forKey: .requestId)
        try c.encode(peerId, forKey: .peerId)
        try c.encode(deviceName, forKey: .deviceName)
        try c.encode(os, forKey: .os)
        try c.encode(arch, forKey: .arch)
        try c.encode(role, forKey: .role)
        try c.encodeIfPresent(priorityTier, forKey: .priorityTier)
        try c.encode(remoteAddr, forKey: .remoteAddr)
        try c.encodeIfPresent(source, forKey: .source)
        try c.encode(direction, forKey: .direction)
        try c.encode(targetMeshId, forKey: .targetMeshId)
        try c.encode(targetMeshName, forKey: .targetMeshName)
        try c.encode(sasCode, forKey: .sasCode)
        try c.encode(status, forKey: .status)
        try c.encode(createdAt, forKey: .createdAt)
        try c.encode(expiresAt, forKey: .expiresAt)
    }

    public var formattedSASCode: String {
        PebblePairingHelpers.formatSASCode(sasCode)
    }

    public var displayPlatform: String {
        PebblePairingHelpers.formatJoinPlatform(os: os, arch: arch)
    }
}

/// Client-side pending join state returned while awaiting host approval & SAS verification.
public struct PebbleMeshJoinPending: Codable, Identifiable, Hashable, Sendable {
    public var id: String
    public var status: String
    public var sasCode: String
    public var expiresAt: String?
    public var inviterPeerId: String?
    public var inviterName: String?
    public var meshId: String?
    public var targetLink: String?

    public init(
        id: String,
        status: String = "pending",
        sasCode: String = "",
        expiresAt: String? = nil,
        inviterPeerId: String? = nil,
        inviterName: String? = nil,
        meshId: String? = nil,
        targetLink: String? = nil
    ) {
        self.id = id
        self.status = status
        self.sasCode = sasCode
        self.expiresAt = expiresAt
        self.inviterPeerId = inviterPeerId
        self.inviterName = inviterName
        self.meshId = meshId
        self.targetLink = targetLink
    }

    public var formattedSASCode: String {
        PebblePairingHelpers.formatSASCode(sasCode)
    }

    public var expiresDate: Date? {
        PebbleMeshDateParser.parse(expiresAt)
    }

    public func isExpired(at now: Date = Date()) -> Bool {
        guard let exp = expiresDate else { return false }
        return now >= exp
    }
}

/// Unified Mesh peer model shared across Pebble Remote Desktop and Pebble Hub.
public struct PebbleMeshPeer: Codable, Identifiable, Hashable, Sendable {
    public var id: String
    public var peerId: String
    public var hostId: String?
    public var deviceName: String
    public var os: String
    public var arch: String
    public var priorityTier: String?
    public var online: Bool?
    public var isSelf: Bool?
    public var hostUrl: String?
    public var link: String?
    public var desktopTarget: String?
    public var source: String?
    public var allowPeerView: Bool?
    public var allowPeerControl: Bool?
    public var joinedAt: String
    public var lastSeenAt: String

    private enum CodingKeys: String, CodingKey {
        case id
        case peerId
        case hostId
        case deviceName
        case name
        case os
        case arch
        case priorityTier
        case online
        case isSelf
        case hostUrl
        case link
        case desktopTarget
        case source
        case allowPeerView
        case allowPeerControl
        case joinedAt
        case lastSeenAt
    }

    public init(
        id: String = "",
        peerId: String = "",
        hostId: String? = nil,
        deviceName: String = "",
        os: String = "",
        arch: String = "",
        priorityTier: String? = nil,
        online: Bool? = nil,
        isSelf: Bool? = nil,
        hostUrl: String? = nil,
        link: String? = nil,
        desktopTarget: String? = nil,
        source: String? = nil,
        allowPeerView: Bool? = nil,
        allowPeerControl: Bool? = nil,
        joinedAt: String = "",
        lastSeenAt: String = ""
    ) {
        self.id = id
        self.peerId = peerId
        self.hostId = hostId
        self.deviceName = deviceName
        self.os = os
        self.arch = arch
        self.priorityTier = priorityTier
        self.online = online
        self.isSelf = isSelf
        self.hostUrl = hostUrl
        self.link = link
        self.desktopTarget = desktopTarget
        self.source = source
        self.allowPeerView = allowPeerView
        self.allowPeerControl = allowPeerControl
        self.joinedAt = joinedAt
        self.lastSeenAt = lastSeenAt
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        let decodedId = try c.decodeIfPresent(String.self, forKey: .id) ?? ""
        let decodedPeerId = try c.decodeIfPresent(String.self, forKey: .peerId) ?? ""
        let decodedHostId = try c.decodeIfPresent(String.self, forKey: .hostId)
        if !decodedId.isEmpty {
            id = decodedId
        } else if !decodedPeerId.isEmpty {
            id = decodedPeerId
        } else if let decodedHostId, !decodedHostId.isEmpty {
            id = decodedHostId
        } else {
            id = UUID().uuidString
        }
        peerId = decodedPeerId
        hostId = decodedHostId

        let devName = try c.decodeIfPresent(String.self, forKey: .deviceName)
        let plainName = try c.decodeIfPresent(String.self, forKey: .name)
        deviceName = [devName, plainName].compactMap { $0 }.first { !$0.isEmpty } ?? "Unknown Device"

        os = try c.decodeIfPresent(String.self, forKey: .os) ?? ""
        arch = try c.decodeIfPresent(String.self, forKey: .arch) ?? ""
        priorityTier = try c.decodeIfPresent(String.self, forKey: .priorityTier)
        online = try c.decodeIfPresent(Bool.self, forKey: .online)
        isSelf = try c.decodeIfPresent(Bool.self, forKey: .isSelf)
        hostUrl = try c.decodeIfPresent(String.self, forKey: .hostUrl)
        link = try c.decodeIfPresent(String.self, forKey: .link)
        desktopTarget = try c.decodeIfPresent(String.self, forKey: .desktopTarget)
        source = try c.decodeIfPresent(String.self, forKey: .source)
        allowPeerView = try c.decodeIfPresent(Bool.self, forKey: .allowPeerView)
        allowPeerControl = try c.decodeIfPresent(Bool.self, forKey: .allowPeerControl)
        joinedAt = try c.decodeIfPresent(String.self, forKey: .joinedAt) ?? ""
        lastSeenAt = try c.decodeIfPresent(String.self, forKey: .lastSeenAt) ?? ""
    }

    public func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(id, forKey: .id)
        try c.encode(peerId, forKey: .peerId)
        try c.encodeIfPresent(hostId, forKey: .hostId)
        try c.encode(deviceName, forKey: .deviceName)
        try c.encode(os, forKey: .os)
        try c.encode(arch, forKey: .arch)
        try c.encodeIfPresent(priorityTier, forKey: .priorityTier)
        try c.encodeIfPresent(online, forKey: .online)
        try c.encodeIfPresent(isSelf, forKey: .isSelf)
        try c.encodeIfPresent(hostUrl, forKey: .hostUrl)
        try c.encodeIfPresent(link, forKey: .link)
        try c.encodeIfPresent(desktopTarget, forKey: .desktopTarget)
        try c.encodeIfPresent(source, forKey: .source)
        try c.encodeIfPresent(allowPeerView, forKey: .allowPeerView)
        try c.encodeIfPresent(allowPeerControl, forKey: .allowPeerControl)
        try c.encode(joinedAt, forKey: .joinedAt)
        try c.encode(lastSeenAt, forKey: .lastSeenAt)
    }

    public var cleanDisplayName: String {
        let raw = deviceName.trimmingCharacters(in: .whitespacesAndNewlines)
        let base = raw.isEmpty ? (peerId.isEmpty ? id : peerId) : raw
        let cleaned = PebbleHostNameCleaner.clean(base)
        return cleaned.isEmpty ? base : cleaned
    }

    public var isMobileOS: Bool {
        let lowered = os.lowercased()
        return lowered.contains("ios")
            || lowered.contains("iphone")
            || lowered.contains("ipad")
            || lowered.contains("android")
    }

    /// True when this peer represents a computer host on Pebble Mesh (excluding client-only mobile devices).
    public var isComputerHost: Bool {
        guard !isMobileOS else { return false }
        let hasHostURL = !(hostUrl?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true)
        let hasDesktopTarget = !(desktopTarget?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true)
        let hasLink = !(link?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true)
        return source == "pebble-mesh" || hasHostURL || hasDesktopTarget || hasLink
    }

    public var displayPlatform: String {
        switch (os.isEmpty, arch.isEmpty) {
        case (false, false): return "\(os)/\(arch)"
        case (false, true): return os
        case (true, false): return arch
        case (true, true): return "peer"
        }
    }

    public var osBadgeLabel: String {
        PebblePairingHelpers.osBadgeLabel(for: os)
    }

    public var iconName: String {
        PebblePairingHelpers.platformSymbolName(for: os)
    }
}

/// Unified Mesh join bootstrap payload returned after pairing approval.
public struct PebbleMeshJoinBootstrap: Codable, Hashable, Sendable {
    public var meshId: String
    public var remoteHostId: String?
    public var inviterPeerId: String
    public var inviterName: String
    public var hostUrl: String
    public var meshLink: String
    public var fallbackLinks: [String]
    public var sessionToken: String
    public var token: String?
    public var role: String
    public var direction: String
    public var peers: [PebbleMeshPeer]

    public init(
        meshId: String = "",
        remoteHostId: String? = nil,
        inviterPeerId: String = "",
        inviterName: String = "",
        hostUrl: String = "",
        meshLink: String = "",
        fallbackLinks: [String] = [],
        sessionToken: String = "",
        token: String? = nil,
        role: String = "member",
        direction: String = "join",
        peers: [PebbleMeshPeer] = []
    ) {
        self.meshId = meshId
        self.remoteHostId = remoteHostId
        self.inviterPeerId = inviterPeerId
        self.inviterName = inviterName
        self.hostUrl = hostUrl
        self.meshLink = meshLink
        self.fallbackLinks = fallbackLinks
        self.sessionToken = sessionToken
        self.token = token
        self.role = role
        self.direction = direction
        self.peers = peers
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        meshId = try c.decodeIfPresent(String.self, forKey: .meshId) ?? ""
        remoteHostId = try c.decodeIfPresent(String.self, forKey: .remoteHostId)
        inviterPeerId = try c.decodeIfPresent(String.self, forKey: .inviterPeerId) ?? ""
        inviterName = try c.decodeIfPresent(String.self, forKey: .inviterName) ?? ""
        hostUrl = try c.decodeIfPresent(String.self, forKey: .hostUrl) ?? ""
        meshLink = try c.decodeIfPresent(String.self, forKey: .meshLink) ?? ""
        fallbackLinks = try c.decodeIfPresent([String].self, forKey: .fallbackLinks) ?? []
        sessionToken = try c.decodeIfPresent(String.self, forKey: .sessionToken) ?? ""
        token = try c.decodeIfPresent(String.self, forKey: .token)
        role = try c.decodeIfPresent(String.self, forKey: .role) ?? "member"
        direction = try c.decodeIfPresent(String.self, forKey: .direction) ?? "join"
        peers = try c.decodeIfPresent([PebbleMeshPeer].self, forKey: .peers) ?? []
    }

    /// Preferred auth token, checking `sessionToken` first and falling back to `token`.
    public var effectiveToken: String {
        if !sessionToken.isEmpty { return sessionToken }
        return token ?? ""
    }

    /// Preferred primary address, checking `meshLink` first and falling back to `hostUrl`.
    public var effectivePrimaryAddress: String {
        if !meshLink.isEmpty { return meshLink }
        return hostUrl
    }
}
