// GENERATED FROM pebble-kit/sdk/apple/PebbleDesktopKit/Sources/PebbleDesktopKit/LANDiscoveryBrowser.swift
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-apple-mesh.sh to update.

import Darwin
import Foundation
import Network
import Observation

/// Local network interface & hostname identity helpers for filtering out self-discovered
/// services (e.g. a co-located Pebble or Pebble Remote Desktop daemon on the same machine).
public enum LocalNetworkIdentity {
    private final class IdentityCache: @unchecked Sendable {
        private let lock = NSLock()
        private var ips: Set<String> = []
        private var hosts: Set<String> = []
        private var expiresAt: CFAbsoluteTime = 0
        private let ttl: CFAbsoluteTime = 5.0

        func get(forceRefresh: Bool = false) -> (ips: Set<String>, hosts: Set<String>) {
            let now = CFAbsoluteTimeGetCurrent()
            lock.lock()
            if !forceRefresh && now < expiresAt && !ips.isEmpty {
                let snapshot = (ips, hosts)
                lock.unlock()
                return snapshot
            }
            lock.unlock()

            let freshIPs = LocalNetworkIdentity.computeLocalInterfaceIPs()
            let freshHosts = LocalNetworkIdentity.computeLocalHostNames()
            lock.lock()
            ips = freshIPs
            hosts = freshHosts
            expiresAt = now + ttl
            lock.unlock()
            return (freshIPs, freshHosts)
        }

        func invalidate() {
            lock.lock()
            expiresAt = 0
            lock.unlock()
        }
    }

    private static let cache = IdentityCache()

    public static func invalidateCache() {
        cache.invalidate()
    }

    public static func cachedIdentity(forceRefresh: Bool = false) -> (ips: Set<String>, hosts: Set<String>) {
        cache.get(forceRefresh: forceRefresh)
    }

    public static func localInterfaceIPs() -> Set<String> {
        cache.get().ips
    }

    public static func localHostNames() -> Set<String> {
        cache.get().hosts
    }

    public static func computeLocalInterfaceIPs() -> Set<String> {
        var ips: Set<String> = ["127.0.0.1", "::1", "localhost"]
        var ifaddrPtr: UnsafeMutablePointer<ifaddrs>?
        guard getifaddrs(&ifaddrPtr) == 0, let firstAddr = ifaddrPtr else {
            return ips
        }
        defer { freeifaddrs(ifaddrPtr) }

        var ptr: UnsafeMutablePointer<ifaddrs>? = firstAddr
        while let current = ptr {
            defer { ptr = current.pointee.ifa_next }
            guard let sa = current.pointee.ifa_addr else { continue }
            let family = Int32(sa.pointee.sa_family)
            if family == AF_INET {
                var sin = sa.withMemoryRebound(to: sockaddr_in.self, capacity: 1) { $0.pointee }
                var buf = [CChar](repeating: 0, count: Int(INET_ADDRSTRLEN))
                if inet_ntop(AF_INET, &sin.sin_addr, &buf, socklen_t(INET_ADDRSTRLEN)) != nil {
                    let ip = String(cString: buf)
                    if ip != "0.0.0.0" { ips.insert(ip) }
                }
            } else if family == AF_INET6 {
                var sin6 = sa.withMemoryRebound(to: sockaddr_in6.self, capacity: 1) { $0.pointee }
                var buf = [CChar](repeating: 0, count: Int(INET6_ADDRSTRLEN))
                if inet_ntop(AF_INET6, &sin6.sin6_addr, &buf, socklen_t(INET6_ADDRSTRLEN)) != nil {
                    let ip = String(cString: buf).lowercased()
                    if ip != "::" { ips.insert(ip) }
                }
            }
        }
        return ips
    }

    public static func computeLocalHostNames() -> Set<String> {
        var names: Set<String> = ["localhost"]
        let raw = ProcessInfo.processInfo.hostName
            .trimmingCharacters(in: .whitespacesAndNewlines)
            .trimmingCharacters(in: CharacterSet(charactersIn: "."))
            .lowercased()
        if !raw.isEmpty {
            names.insert(raw)
            if raw.hasSuffix(".local") {
                let base = String(raw.dropLast(6))
                if !base.isEmpty { names.insert(base) }
            } else {
                names.insert("\(raw).local")
            }
        }
        return names
    }

    public static func normalizedHost(_ raw: String) -> String {
        var value = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !value.isEmpty else { return "" }
        if value.contains("://"), let url = URL(string: value), let host = url.host {
            value = host
        } else if value.hasPrefix("[") {
            if let close = value.firstIndex(of: "]") {
                value = String(value[value.index(after: value.startIndex)..<close])
            }
        } else if let colon = value.firstIndex(of: ":"), value.lastIndex(of: ":") == colon {
            value = String(value[..<colon])
        }
        if let pct = value.firstIndex(of: "%") {
            value = String(value[..<pct])
        }
        return value
            .trimmingCharacters(in: CharacterSet(charactersIn: "."))
            .lowercased()
    }

    public static func isLocalHost(
        _ rawHost: String,
        localIPs: Set<String> = localInterfaceIPs(),
        localHosts: Set<String> = localHostNames()
    ) -> Bool {
        let host = normalizedHost(rawHost)
        guard !host.isEmpty else { return false }
        if localIPs.contains(host) || localHosts.contains(host) {
            return true
        }
        if host.hasPrefix("127.") || host == "::1" || host == "localhost" || host.hasSuffix(".localhost") {
            return true
        }
        return false
    }

    public static func isLocalPeer(
        _ peer: LANDiscoveredPeer,
        localIPs: Set<String> = localInterfaceIPs(),
        localHosts: Set<String> = localHostNames()
    ) -> Bool {
        if isLocalHost(peer.host, localIPs: localIPs, localHosts: localHosts) {
            return true
        }
        if isLocalHost(peer.urlString, localIPs: localIPs, localHosts: localHosts) {
            return true
        }
        return false
    }
}

// MARK: - Clean Hostname Normalization

public enum PebbleHostNameCleaner {
    /// Returns a clean, human-readable computer hostname:
    /// - Strips leading `host:` prefix
    /// - Strips trailing `.local.` / `.local`
    /// - Strips trailing Bonjour conflict suffixes like ` (2)`, ` (3)`
    /// - Strips trailing peer-ID / hex-hash suffixes like `-a0c1-5d43350874` or `-a0c1`
    ///   while preserving normal names like `Mac-Mini`, `Mac Studio`, or `workstation-7`.
    public static func clean(_ raw: String) -> String {
        var value = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !value.isEmpty else { return "" }

        if value.lowercased().hasPrefix("host:") {
            value = String(value.dropFirst(5)).trimmingCharacters(in: .whitespacesAndNewlines)
        }

        while true {
            let prev = value
            while value.hasSuffix(".") {
                value.removeLast()
                value = value.trimmingCharacters(in: .whitespacesAndNewlines)
            }
            if value.lowercased().hasSuffix(".local") {
                value = String(value.dropLast(6)).trimmingCharacters(in: .whitespacesAndNewlines)
            }
            value = stripBonjourConflictSuffix(value)
            if value == prev { break }
        }

        // Repeatedly strip trailing peer-ID hex segments (e.g. "predator-a0c1-5d43350874" -> "predator").
        var strippedAnyHexTail = false
        while let hyphenIdx = value.lastIndex(of: "-") {
            let prefix = String(value[..<hyphenIdx])
            let suffix = String(value[value.index(after: hyphenIdx)...])
            guard !prefix.isEmpty else { break }
            if isPeerIDHexSegment(suffix, alreadyStrippedTail: strippedAnyHexTail) {
                value = prefix
                strippedAnyHexTail = true
            } else {
                break
            }
        }

        value = stripBonjourConflictSuffix(value)
        return value.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    /// Strips trailing Bonjour conflict suffixes like `" (2)"` or `" (12)"` while preserving
    /// normal names like `"Mac Studio"` or `"workstation-7"`.
    public static func stripBonjourConflictSuffix(_ raw: String) -> String {
        var s = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        while s.hasSuffix(")"), let openIdx = s.lastIndex(of: "("), openIdx > s.startIndex {
            let inside = s[s.index(after: openIdx)..<s.index(before: s.endIndex)]
            guard !inside.isEmpty, inside.unicodeScalars.allSatisfy({ $0.value >= 48 && $0.value <= 57 }) else {
                break
            }
            let beforeOpen = s[..<openIdx]
            guard let lastBefore = beforeOpen.last, lastBefore.isWhitespace else {
                break
            }
            let prefix = beforeOpen.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !prefix.isEmpty else { break }
            s = prefix
        }
        return s
    }

    public static func isIPAddress(_ value: String) -> Bool {
        let trimmed = value.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return false }
        var ipv4 = in_addr()
        if inet_pton(AF_INET, trimmed, &ipv4) == 1 { return true }
        var ipv6 = in6_addr()
        if inet_pton(AF_INET6, trimmed, &ipv6) == 1 { return true }
        return false
    }

    private static func isPeerIDHexSegment(_ segment: String, alreadyStrippedTail: Bool) -> Bool {
        guard segment.count >= 4 else { return false }
        var hasDigit = false
        for ch in segment.unicodeScalars {
            let isDigit = (ch.value >= 48 && ch.value <= 57) // 0-9
            let isLowerHex = (ch.value >= 97 && ch.value <= 102) // a-f
            let isUpperHex = (ch.value >= 65 && ch.value <= 70) // A-F
            if isDigit {
                hasDigit = true
            } else if !isLowerHex && !isUpperHex {
                return false
            }
        }
        // 6+ hex chars (e.g. 5d43350874, deadbeef) or 4+ hex chars containing a digit (e.g. a0c1)
        // or a 4-char hex segment immediately preceding an already-stripped hex tail.
        return segment.count >= 6 || hasDigit || alreadyStrippedTail
    }
}

// MARK: - Discovered LAN Peer Model

public struct LANDiscoveredPeer: Identifiable, Hashable, Codable, Sendable {
    public let id: String
    public let name: String
    public let rawServiceName: String
    public let host: String
    public let port: Int
    public let serviceType: String
    public let meshId: String?
    public let peerId: String?
    public let urlString: String
    public var alternateURLs: [String]
    public var lastSeenAt: Date

    /// Convenience alias for `name`.
    public var displayName: String { name }

    /// Returns true only for dedicated remote-desktop mDNS services (`_pebble-remote._tcp`
    /// and legacy `_pebble-desktop._tcp`), excluding `_pebble._tcp` bot-hub nodes.
    public var isRemoteDesktopService: Bool {
        let t = serviceType.lowercased()
        return t.contains("_pebble-remote.") || t.contains("_pebble-desktop.")
    }

    /// Priority rank for deduplication: canonical `_pebble-remote._tcp` beats legacy
    /// `_pebble-desktop._tcp`, which beats `_pebble._tcp`.
    public var servicePriority: Int {
        let t = serviceType.lowercased()
        if t.contains("_pebble-remote.") { return 3 }
        if t.contains("_pebble-desktop.") { return 2 }
        if t.contains("_pebble.") { return 1 }
        return 0
    }

    public init(
        id: String,
        name: String,
        rawServiceName: String? = nil,
        host: String,
        port: Int,
        serviceType: String,
        meshId: String? = nil,
        peerId: String? = nil,
        urlString: String,
        alternateURLs: [String] = [],
        lastSeenAt: Date = Date()
    ) {
        self.id = id
        self.name = name
        self.rawServiceName = rawServiceName ?? name
        self.host = host
        self.port = port
        self.serviceType = serviceType
        self.meshId = meshId
        self.peerId = peerId
        self.urlString = urlString
        self.alternateURLs = alternateURLs
        self.lastSeenAt = lastSeenAt
    }
}

public struct LANMeshGroup: Identifiable, Hashable, Sendable {
    public let id: String
    public let title: String
    public let peers: [LANDiscoveredPeer]

    public init(id: String, title: String, peers: [LANDiscoveredPeer]) {
        self.id = id
        self.title = title
        self.peers = peers
    }
}

// MARK: - High-Speed Parallel LAN Discovery Browser

/// Bonjour / mDNS LAN host discovery using parallel `NWBrowser` + immediate TXT record
/// fast-path + fast `NetService` IPv4 resolution, optional 0ms `UserDefaults` cache with
/// settle-window eviction, clean hostname normalization, and smart deduplication.
@MainActor
@Observable
public final class LANDiscoveryBrowser: NSObject {
    public var peers: [LANDiscoveredPeer] = []
    public var isScanning: Bool = false

    @ObservationIgnored public nonisolated static let defaultCacheDefaultsKey = "pebble.lanDiscoveryCache.v1"

    private final class JSONCodecCache: @unchecked Sendable {
        private let lock = NSLock()
        private let decoder = JSONDecoder()
        private let encoder = JSONEncoder()

        func decodePeers(from data: Data) -> [LANDiscoveredPeer]? {
            lock.lock()
            defer { lock.unlock() }
            return try? decoder.decode([LANDiscoveredPeer].self, from: data)
        }

        func encodePeers(_ peers: [LANDiscoveredPeer]) -> Data? {
            lock.lock()
            defer { lock.unlock() }
            return try? encoder.encode(peers)
        }
    }

    @ObservationIgnored private nonisolated static let codecCache = JSONCodecCache()

    /// Zero-wait snapshot of persisted LAN Bonjour peers from `UserDefaults` (no `NWBrowser` spin-up),
    /// safe to call at t=0ms during cold-start or foreground reconnect racing.
    public nonisolated static func cachedPeersSnapshot(
        defaultsKey: String = defaultCacheDefaultsKey,
        userDefaults: UserDefaults = .standard
    ) -> [LANDiscoveredPeer] {
        guard let data = userDefaults.data(forKey: defaultsKey),
              let decoded = codecCache.decodePeers(from: data),
              !decoded.isEmpty else {
            return []
        }
        let localIdentity = LocalNetworkIdentity.cachedIdentity()
        return decoded.filter {
            !LocalNetworkIdentity.isLocalHost($0.host, localIPs: localIdentity.ips, localHosts: localIdentity.hosts)
        }
    }

    private nonisolated static func matchCachedPeers(
        forProfileAddresses addresses: [String],
        cachedPeers: [LANDiscoveredPeer],
        extractPeerID: (String) -> String?,
        matchPeerID: (String, Set<String>) -> String?,
        emitExact: (LANDiscoveredPeer, String, inout [String], inout Set<String>) -> Void,
        emitMeshSibling: (LANDiscoveredPeer, String, inout [String], inout Set<String>) -> Void
    ) -> [String] {
        guard !cachedPeers.isEmpty else { return [] }
        var targetPeerIds = Set<String>()
        var targetMeshIds = Set<String>()
        var targetHosts = Set<String>()

        for raw in addresses {
            let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !trimmed.isEmpty else { continue }
            if let pid = extractPeerID(trimmed), !pid.isEmpty {
                targetPeerIds.insert(pid)
            } else if PebbleMeshURL.isTailcat(trimmed) {
                // `tailcat://connect/<id>?peer=...` uses "connect" as URL host — never match it as a hostname.
                if let comps = URLComponents(string: trimmed),
                   let peerParam = comps.queryItems?.first(where: { $0.name.lowercased() == "peer" })?.value?
                       .trimmingCharacters(in: .whitespacesAndNewlines).lowercased(),
                   !peerParam.isEmpty {
                    targetPeerIds.insert(peerParam)
                }
            } else if let u = URL(string: trimmed), let host = u.host?.lowercased(), !host.isEmpty {
                targetHosts.insert(host)
            }
        }

        // Precompute normalized peer metadata once across meshId collection and emission.
        var normalizedMeta: [(pid: String, mid: String, matchedPID: String?)] = []
        normalizedMeta.reserveCapacity(cachedPeers.count)
        for peer in cachedPeers {
            let pid = peer.peerId?.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() ?? ""
            let mid = peer.meshId?.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() ?? ""
            let host = peer.host.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
            let matchedPID = matchPeerID(pid, targetPeerIds)
            if (matchedPID != nil || (!host.isEmpty && targetHosts.contains(host))) && !mid.isEmpty {
                targetMeshIds.insert(mid)
            }
            normalizedMeta.append((pid: pid, mid: mid, matchedPID: matchedPID))
        }

        var exactMatches: [String] = []
        var meshMatches: [String] = []
        var seen = Set<String>()

        for (index, peer) in cachedPeers.enumerated() {
            let meta = normalizedMeta[index]
            if let resolvedPID = meta.matchedPID {
                emitExact(peer, resolvedPID, &exactMatches, &seen)
            } else if !meta.mid.isEmpty && targetMeshIds.contains(meta.mid) {
                emitMeshSibling(peer, meta.pid, &meshMatches, &seen)
            }
        }

        return exactMatches + meshMatches
    }

    /// Extracts peer IDs referenced by `mesh://<peerID>@...` addresses and returns matching
    /// reachable LAN HTTP URLs (`http://<ip>:<port>`) from `cachedPeers`, deduplicated with
    /// private IPv4 addresses prioritized first.
    public nonisolated static func matchingLANURLs(
        forProfileAddresses addresses: [String],
        cachedPeers: [LANDiscoveredPeer]
    ) -> [String] {
        func appendURLs(from peer: LANDiscoveredPeer, to bucket: inout [String], seen: inout Set<String>) {
            for urlStr in [peer.urlString] + peer.alternateURLs {
                let clean = urlStr.trimmingCharacters(in: .whitespacesAndNewlines)
                guard !clean.isEmpty else { continue }
                if seen.insert(clean.lowercased()).inserted {
                    bucket.append(clean)
                }
            }
        }
        return matchCachedPeers(
            forProfileAddresses: addresses,
            cachedPeers: cachedPeers,
            extractPeerID: { trimmed in
                guard let afterScheme = PebbleMeshURL.stripMeshPrefix(trimmed),
                      let atIdx = afterScheme.firstIndex(of: "@") else { return nil }
                return String(afterScheme[..<atIdx]).trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
            },
            matchPeerID: { pid, targetPeerIds in
                (!pid.isEmpty && targetPeerIds.contains(pid)) ? pid : nil
            },
            emitExact: { peer, _, bucket, seen in appendURLs(from: peer, to: &bucket, seen: &seen) },
            emitMeshSibling: { peer, _, bucket, seen in appendURLs(from: peer, to: &bucket, seen: &seen) }
        )
    }

    private nonisolated static func resolveMatchedPeerID(
        _ peerId: String,
        targetPeerIds: Set<String>
    ) -> String? {
        guard !peerId.isEmpty else { return nil }
        if targetPeerIds.contains(peerId) { return peerId }
        guard peerId.count >= 8 else { return nil }
        for target in targetPeerIds {
            if target.hasPrefix(peerId) { return target }
            if target.count >= 8 && peerId.hasPrefix(target) { return peerId }
        }
        return nil
    }

    @ObservationIgnored public nonisolated static let defaultRemoteDesktopPort = 7890
    @ObservationIgnored public nonisolated static let defaultMeshPort = 4433

    private nonisolated static func formattedMeshHost(_ raw: String) -> String {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return "" }
        return (trimmed.contains(":") && !trimmed.hasPrefix("[")) ? "[\(trimmed)]" : trimmed
    }

    private nonisolated static func canonicalLANMeshLink(
        for peer: LANDiscoveredPeer,
        peerId: String
    ) -> String? {
        let pid = peerId.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        guard !pid.isEmpty else { return nil }

        if peer.isRemoteDesktopService {
            // When `deduplicate` merges `_pebble._tcp` into `_pebble-remote._tcp`, the mesh port
            // survives inside `alternateURLs` (e.g. `http://<ip>:4433` or `?mport=4433`).
            // Never derive a mesh link using the remote-desktop HTTP port (7890).
            guard let mid = peer.meshId?.trimmingCharacters(in: .whitespacesAndNewlines), !mid.isEmpty else {
                return nil
            }
            var meshAddrs: [String] = []
            for alt in peer.alternateURLs {
                guard let comps = URLComponents(string: alt),
                      let ah = comps.host?.trimmingCharacters(in: .whitespacesAndNewlines),
                      !ah.isEmpty else { continue }
                let queryMPort = comps.queryItems?
                    .first(where: { $0.name.lowercased() == "mport" })?
                    .value
                    .flatMap { Int($0) }
                let candidatePort = queryMPort ?? comps.port
                guard let ap = candidatePort,
                      ap > 0,
                      ap != defaultRemoteDesktopPort,
                      ap != peer.port else { continue }
                let entry = "\(formattedMeshHost(ah)):\(ap)"
                if !meshAddrs.contains(entry) { meshAddrs.append(entry) }
            }
            guard !meshAddrs.isEmpty else { return nil }
            if meshAddrs.count == 1 {
                return "\(PebbleMeshURL.canonicalPrefix)\(pid)@\(meshAddrs[0])"
            }
            let extras = meshAddrs.dropFirst().joined(separator: ",")
            let encoded = extras.addingPercentEncoding(withAllowedCharacters: .urlQueryAllowed) ?? extras
            return "\(PebbleMeshURL.canonicalPrefix)\(pid)@\(meshAddrs[0])?a=\(encoded)"
        }

        let h = peer.host.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !h.isEmpty, peer.port > 0, peer.port != defaultRemoteDesktopPort else { return nil }
        var addrs: [String] = ["\(formattedMeshHost(h)):\(peer.port)"]
        for alt in peer.alternateURLs {
            guard let comps = URLComponents(string: alt),
                  let ah = comps.host?.trimmingCharacters(in: .whitespacesAndNewlines),
                  !ah.isEmpty else { continue }
            let ap = comps.port ?? peer.port
            guard ap > 0, ap != defaultRemoteDesktopPort else { continue }
            let entry = "\(formattedMeshHost(ah)):\(ap)"
            if !addrs.contains(entry) { addrs.append(entry) }
        }
        if addrs.count == 1 {
            return "\(PebbleMeshURL.canonicalPrefix)\(pid)@\(addrs[0])"
        }
        let extras = addrs.dropFirst().joined(separator: ",")
        let encoded = extras.addingPercentEncoding(withAllowedCharacters: .urlQueryAllowed) ?? extras
        return "\(PebbleMeshURL.canonicalPrefix)\(pid)@\(addrs[0])?a=\(encoded)"
    }

    /// Extracts peer IDs and hosts referenced by profile addresses and returns matching
    /// canonical LAN `pebble://mesh/<peerID>@<host>:<port>` multi-addr links from `cachedPeers`.
    /// Direct `_pebble._tcp` entries are preferred; when only a merged `_pebble-remote._tcp`
    /// record is cached, a mesh link is derived from `alternateURLs` carrying a non-7890 mesh port
    /// (e.g. `:4433` or `mport=`). Direct peer matches precede sibling peers sharing the same `meshId`.
    public nonisolated static func matchingLANMeshLinks(
        forProfileAddresses addresses: [String],
        cachedPeers: [LANDiscoveredPeer]
    ) -> [String] {
        // Order direct `_pebble._tcp` records ahead of `_pebble-remote._tcp` fallbacks.
        let orderedPeers = cachedPeers.sorted { lhs, rhs in
            if lhs.isRemoteDesktopService != rhs.isRemoteDesktopService {
                return !lhs.isRemoteDesktopService
            }
            return false
        }
        func appendLink(_ link: String?, to bucket: inout [String], seen: inout Set<String>) {
            guard let clean = link?.trimmingCharacters(in: .whitespacesAndNewlines), !clean.isEmpty else { return }
            if seen.insert(clean.lowercased()).inserted {
                bucket.append(clean)
            }
        }
        return matchCachedPeers(
            forProfileAddresses: addresses,
            cachedPeers: orderedPeers,
            extractPeerID: { PebbleMeshURL.extractPeerID($0) },
            matchPeerID: { resolveMatchedPeerID($0, targetPeerIds: $1) },
            emitExact: { peer, resolvedPID, bucket, seen in
                appendLink(canonicalLANMeshLink(for: peer, peerId: resolvedPID), to: &bucket, seen: &seen)
            },
            emitMeshSibling: { peer, pid, bucket, seen in
                guard !pid.isEmpty else { return }
                appendLink(canonicalLANMeshLink(for: peer, peerId: pid), to: &bucket, seen: &seen)
            }
        )
    }

    @ObservationIgnored public nonisolated static let defaultServiceTypes = [
        "_pebble._tcp",
        "_pebble-remote._tcp",
    ]

    @ObservationIgnored public nonisolated static let defaultRemoteDesktopServiceTypes = [
        "_pebble-remote._tcp",
        "_pebble-desktop._tcp",
    ]

    /// Full Pebble Mesh + Remote Desktop discovery service types, ordered by priority.
    @ObservationIgnored public nonisolated static let defaultAllPebbleServiceTypes = [
        "_pebble-remote._tcp",
        "_pebble-desktop._tcp",
        "_pebble._tcp",
    ]

    @ObservationIgnored public let serviceTypes: [String]
    @ObservationIgnored public let cacheDefaultsKey: String?
    @ObservationIgnored public let remoteDesktopOnly: Bool
    @ObservationIgnored public let requiredServiceTXT: String?
    @ObservationIgnored public let allowedServiceTXTs: Set<String>?
    @ObservationIgnored private let userDefaults: UserDefaults
    @ObservationIgnored private let cacheSettleDuration: Duration
    @ObservationIgnored private let resolveTimeout: TimeInterval
    @ObservationIgnored private var excludePeerIds: Set<String> = []
    @ObservationIgnored private var browsers: [String: NWBrowser] = [:]
    @ObservationIgnored private var resolvers: [String: NetService] = [:]
    @ObservationIgnored private var serviceTypeByKey: [String: String] = [:]
    @ObservationIgnored private var txtHintsByKey: [String: [String: String]] = [:]
    @ObservationIgnored private var livePeersByKey: [String: LANDiscoveredPeer] = [:]
    @ObservationIgnored private var cachedPeers: [LANDiscoveredPeer] = []
    @ObservationIgnored private var cacheEvictionTask: Task<Void, Never>?
    @ObservationIgnored private var persistTask: Task<Void, Never>?
    @ObservationIgnored private let queue = DispatchQueue(
        label: "com.pebble.desktopkit.landiscovery",
        qos: .userInitiated,
        attributes: .concurrent
    )

    public init(
        serviceTypes: [String] = LANDiscoveryBrowser.defaultServiceTypes,
        cacheDefaultsKey: String? = nil,
        userDefaults: UserDefaults = .standard,
        cacheSettleDuration: Duration = .milliseconds(2500),
        resolveTimeout: TimeInterval = 1.8,
        remoteDesktopOnly: Bool = false,
        requiredServiceTXT: String? = nil,
        allowedServiceTXTs: Set<String>? = nil
    ) {
        self.serviceTypes = serviceTypes
        self.cacheDefaultsKey = cacheDefaultsKey
        self.userDefaults = userDefaults
        self.cacheSettleDuration = cacheSettleDuration
        self.resolveTimeout = resolveTimeout
        self.remoteDesktopOnly = remoteDesktopOnly
        self.requiredServiceTXT = requiredServiceTXT?.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if let allowedServiceTXTs, !allowedServiceTXTs.isEmpty {
            self.allowedServiceTXTs = Set(
                allowedServiceTXTs
                    .map { $0.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() }
                    .filter { !$0.isEmpty }
            )
        } else {
            self.allowedServiceTXTs = nil
        }
        super.init()
        loadCachedPeers()
    }

    /// Canonicalizes Bonjour service keys across `NWBrowser` (no trailing dot on type)
    /// and `NetService` (trailing dot on type/domain) so lookups & stale removals always match.
    public nonisolated static func canonicalServiceKey(type: String, name: String, domain: String) -> String {
        let normType = type.trimmingCharacters(in: CharacterSet(charactersIn: ". \t\r\n")).lowercased()
        let normDomain = domain.trimmingCharacters(in: CharacterSet(charactersIn: ". \t\r\n")).lowercased()
        return "\(normType)|\(name)|\(normDomain)"
    }

    public var groupedByMesh: [LANMeshGroup] {
        var groups: [String: [LANDiscoveredPeer]] = [:]
        for peer in peers {
            let key = (peer.meshId?.isEmpty == false) ? peer.meshId! : "local-lan"
            groups[key, default: []].append(peer)
        }
        return groups.keys.sorted().map { key in
            let title = key == "local-lan" ? "Local Network" : "Mesh \(key.prefix(8))"
            let sortedPeers = (groups[key] ?? []).sorted {
                $0.name.localizedCaseInsensitiveCompare($1.name) == .orderedAscending
            }
            return LANMeshGroup(id: key, title: title, peers: sortedPeers)
        }
    }

    public func start(excludePeerIds: Set<String> = [], clearCache: Bool = false) {
        stopBrowsersOnly()
        LocalNetworkIdentity.invalidateCache()
        self.excludePeerIds = Set(
            excludePeerIds
                .map { $0.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() }
                .filter { !$0.isEmpty }
        )
        livePeersByKey.removeAll()
        if clearCache {
            cachedPeers.removeAll()
            if let cacheDefaultsKey {
                userDefaults.removeObject(forKey: cacheDefaultsKey)
            }
            peers = []
        } else {
            rebuildMergedPeers(persist: false)
        }
        isScanning = true

        for serviceType in serviceTypes {
            let params = NWParameters()
            params.includePeerToPeer = true
            let browser = NWBrowser(for: .bonjour(type: serviceType, domain: "local."), using: params)
            browser.browseResultsChangedHandler = { [weak self] results, _ in
                Task { @MainActor [weak self] in
                    self?.handleResults(results, serviceType: serviceType)
                }
            }
            browser.start(queue: queue)
            browsers[serviceType] = browser
        }

        if cacheDefaultsKey != nil {
            scheduleCacheEviction()
        }
    }

    public func rescan(excludePeerIds: Set<String> = []) {
        start(excludePeerIds: excludePeerIds, clearCache: true)
    }

    public func stop() {
        stopBrowsersOnly()
        if isScanning { isScanning = false }
    }

    public func evictStaleCachedPeers() {
        cachedPeers.removeAll()
        rebuildMergedPeers(persist: true, allowEmptyPersist: true)
    }

    private func scheduleCacheEviction() {
        cacheEvictionTask?.cancel()
        let delay = cacheSettleDuration
        cacheEvictionTask = Task { @MainActor [weak self] in
            try? await Task.sleep(for: delay)
            guard !Task.isCancelled, let self, self.isScanning else { return }
            self.evictStaleCachedPeers()
        }
    }

    private func stopBrowsersOnly() {
        cacheEvictionTask?.cancel()
        cacheEvictionTask = nil
        persistTask?.cancel()
        persistTask = nil
        let browsersToCancel = Array(browsers.values)
        browsers.removeAll()
        if !browsersToCancel.isEmpty {
            queue.async {
                for browser in browsersToCancel {
                    browser.cancel()
                }
            }
        }
        for service in resolvers.values {
            service.stop()
            service.delegate = nil
        }
        resolvers.removeAll()
        serviceTypeByKey.removeAll()
        txtHintsByKey.removeAll()
    }

    private func handleResults(_ results: Set<NWBrowser.Result>, serviceType: String) {
        var activeKeysForType: Set<String> = []
        activeKeysForType.reserveCapacity(results.count)
        let localIdentity = LocalNetworkIdentity.cachedIdentity()
        var didMutateLive = false

        for result in results {
            guard case .service(let name, let type, let domain, _) = result.endpoint else { continue }
            let key = Self.canonicalServiceKey(type: type, name: name, domain: domain)
            activeKeysForType.insert(key)
            serviceTypeByKey[key] = serviceType

            let txtMap = Self.extractTXTMap(from: result.metadata)
            var resolvedViaTXT = false
            if !txtMap.isEmpty {
                txtHintsByKey[key] = txtMap
                // Instant 0-wait publish if TXT already carries IP/host and port.
                if let fastPeer = Self.makePeerFromTXT(
                    key: key,
                    rawName: name,
                    serviceType: serviceType,
                    txt: txtMap,
                    remoteDesktopOnly: remoteDesktopOnly,
                    requiredServiceTXT: requiredServiceTXT,
                    allowedServiceTXTs: allowedServiceTXTs,
                    excludePeerIds: excludePeerIds,
                    localIPs: localIdentity.ips,
                    localHosts: localIdentity.hosts
                ) {
                    livePeersByKey[key] = fastPeer
                    didMutateLive = true
                    resolvedViaTXT = true
                }
            }

            if !resolvedViaTXT && resolvers[key] == nil {
                let svc = NetService(domain: domain, type: type, name: name)
                svc.delegate = self
                resolvers[key] = svc
                svc.resolve(withTimeout: resolveTimeout)
            }
        }

        // Remove peers that vanished for this service type.
        let staleKeys = serviceTypeByKey
            .filter { $0.value == serviceType && !activeKeysForType.contains($0.key) }
            .map(\.key)
        if !staleKeys.isEmpty {
            let staleKeySet = Set(staleKeys)
            for key in staleKeys {
                resolvers[key]?.stop()
                resolvers[key]?.delegate = nil
                resolvers.removeValue(forKey: key)
                serviceTypeByKey.removeValue(forKey: key)
                txtHintsByKey.removeValue(forKey: key)
                livePeersByKey.removeValue(forKey: key)
            }
            cachedPeers.removeAll { staleKeySet.contains($0.id) }
            let cacheSettled = cachedPeers.isEmpty
            rebuildMergedPeers(persist: cacheSettled, allowEmptyPersist: cacheSettled)
        } else if didMutateLive {
            rebuildMergedPeers(persist: true)
        }
    }

    private func loadCachedPeers() {
        guard let cacheDefaultsKey,
              let data = userDefaults.data(forKey: cacheDefaultsKey),
              let decoded = Self.codecCache.decodePeers(from: data) else {
            return
        }
        let cutoff = Date().addingTimeInterval(-7 * 24 * 3600)
        let localIPs = LocalNetworkIdentity.localInterfaceIPs()
        let localHosts = LocalNetworkIdentity.localHostNames()
        cachedPeers = decoded.filter {
            $0.lastSeenAt >= cutoff
                && !$0.host.isEmpty
                && $0.port > 0
                && (!remoteDesktopOnly || $0.isRemoteDesktopService)
                && !LocalNetworkIdentity.isLocalPeer($0, localIPs: localIPs, localHosts: localHosts)
        }
        rebuildMergedPeers(persist: false)
    }

    private func persistLivePeers(_ deduplicated: [LANDiscoveredPeer], immediate: Bool = false) {
        guard let cacheDefaultsKey else { return }
        let toSave = Array(deduplicated.prefix(12))
        if immediate {
            persistTask?.cancel()
            persistTask = nil
            if toSave.isEmpty {
                userDefaults.removeObject(forKey: cacheDefaultsKey)
                return
            }
            if let data = Self.codecCache.encodePeers(toSave) {
                userDefaults.set(data, forKey: cacheDefaultsKey)
            }
            return
        }
        persistTask?.cancel()
        persistTask = Task { @MainActor [weak self] in
            try? await Task.sleep(for: .milliseconds(120))
            guard !Task.isCancelled, let self, let key = self.cacheDefaultsKey else { return }
            if toSave.isEmpty {
                self.userDefaults.removeObject(forKey: key)
                return
            }
            if let data = Self.codecCache.encodePeers(toSave) {
                self.userDefaults.set(data, forKey: key)
            }
        }
    }

    private func rebuildMergedPeers(persist: Bool, allowEmptyPersist: Bool = false) {
        let localIdentity = LocalNetworkIdentity.cachedIdentity()
        let localIPs = localIdentity.ips
        let localHosts = localIdentity.hosts
        let filteredLive = livePeersByKey.values.filter { peer in
            guard !LocalNetworkIdentity.isLocalPeer(peer, localIPs: localIPs, localHosts: localHosts) else {
                return false
            }
            if let pid = peer.peerId?.trimmingCharacters(in: .whitespacesAndNewlines).lowercased(),
               !pid.isEmpty, excludePeerIds.contains(pid) {
                return false
            }
            return true
        }
        let filteredCached: [LANDiscoveredPeer]
        if cachedPeers.isEmpty {
            filteredCached = []
        } else {
            filteredCached = cachedPeers.filter { peer in
                guard !LocalNetworkIdentity.isLocalPeer(peer, localIPs: localIPs, localHosts: localHosts) else {
                    return false
                }
                if let pid = peer.peerId?.trimmingCharacters(in: .whitespacesAndNewlines).lowercased(),
                   !pid.isEmpty, excludePeerIds.contains(pid) {
                    return false
                }
                return true
            }
        }
        let merged = Self.deduplicate(
            filteredCached.isEmpty ? filteredLive : (filteredLive + filteredCached),
            remoteDesktopOnly: remoteDesktopOnly
        )
        peers = merged
        if persist && cacheDefaultsKey != nil && (!livePeersByKey.isEmpty || allowEmptyPersist) {
            let liveDeduped = filteredCached.isEmpty
                ? merged
                : Self.deduplicate(filteredLive, remoteDesktopOnly: remoteDesktopOnly)
            persistLivePeers(liveDeduped, immediate: allowEmptyPersist)
        }
    }

    /// Deduplicates discovered peers by `peerId`, `host:port`, `host` IP, or cleaned display name
    /// (stripping Bonjour `(2)` conflict suffixes), preferring higher-priority service types
    /// (`_pebble-remote._tcp` > `_pebble-desktop._tcp` > `_pebble._tcp`) and IP addresses over
    /// `.local` hostnames, and merging alternate endpoint URLs for parallel racing.
    public nonisolated static func deduplicate(
        _ input: [LANDiscoveredPeer],
        remoteDesktopOnly: Bool = false
    ) -> [LANDiscoveredPeer] {
        guard !input.isEmpty else { return [] }

        struct PreparedPeer {
            let peer: LANDiscoveredPeer
            let priority: Int
            let isIP: Bool
            let peerIDKey: String
            let hostKey: String
            let hostPortKey: String
            let nameKey: String
            let lowerURL: String
        }

        var prepared: [PreparedPeer] = []
        prepared.reserveCapacity(input.count)

        for raw in input {
            if remoteDesktopOnly && !raw.isRemoteDesktopService {
                continue
            }
            let cleanedName = PebbleHostNameCleaner.clean(raw.name)
            let finalName = cleanedName.isEmpty ? raw.name : cleanedName
            let peer: LANDiscoveredPeer
            if finalName == raw.name {
                peer = raw
            } else {
                peer = LANDiscoveredPeer(
                    id: raw.id,
                    name: finalName,
                    rawServiceName: raw.rawServiceName,
                    host: raw.host,
                    port: raw.port,
                    serviceType: raw.serviceType,
                    meshId: raw.meshId,
                    peerId: raw.peerId,
                    urlString: raw.urlString,
                    alternateURLs: raw.alternateURLs,
                    lastSeenAt: raw.lastSeenAt
                )
            }
            let hostKey = peer.host.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
            let peerIDKey = peer.peerId?.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() ?? ""
            let hostPortKey = (!hostKey.isEmpty && peer.port > 0) ? "\(hostKey):\(peer.port)" : ""
            let nameKey = peer.name.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
            prepared.append(PreparedPeer(
                peer: peer,
                priority: peer.servicePriority,
                isIP: PebbleHostNameCleaner.isIPAddress(hostKey),
                peerIDKey: peerIDKey,
                hostKey: hostKey,
                hostPortKey: hostPortKey,
                nameKey: nameKey,
                lowerURL: peer.urlString.lowercased()
            ))
        }

        prepared.sort { lhs, rhs in
            if lhs.priority != rhs.priority { return lhs.priority > rhs.priority }
            if lhs.isIP != rhs.isIP { return lhs.isIP }
            if lhs.peer.lastSeenAt != rhs.peer.lastSeenAt { return lhs.peer.lastSeenAt > rhs.peer.lastSeenAt }
            return lhs.nameKey < rhs.nameKey
        }

        var result: [LANDiscoveredPeer] = []
        result.reserveCapacity(prepared.count)
        var resultNameKeys: [String] = []
        resultNameKeys.reserveCapacity(prepared.count)
        var resultURLSets: [Set<String>] = []
        resultURLSets.reserveCapacity(prepared.count)

        var indexByPeerID: [String: Int] = [:]
        var indexByHostPort: [String: Int] = [:]
        var indexByHost: [String: Int] = [:]
        var indexByName: [String: Int] = [:]

        for item in prepared {
            let existingIdx: Int? = {
                if !item.peerIDKey.isEmpty, let idx = indexByPeerID[item.peerIDKey] { return idx }
                if !item.hostPortKey.isEmpty, let idx = indexByHostPort[item.hostPortKey] { return idx }
                if !item.hostKey.isEmpty, let idx = indexByHost[item.hostKey] { return idx }
                if !item.nameKey.isEmpty, let idx = indexByName[item.nameKey] { return idx }
                return nil
            }()

            if let idx = existingIdx {
                let existing = result[idx]
                var alts = existing.alternateURLs
                var seenURLs = resultURLSets[idx]
                if !item.peer.urlString.isEmpty && seenURLs.insert(item.lowerURL).inserted {
                    alts.append(item.peer.urlString)
                }
                for url in item.peer.alternateURLs where !url.isEmpty {
                    if seenURLs.insert(url.lowercased()).inserted {
                        alts.append(url)
                    }
                }
                resultURLSets[idx] = seenURLs
                let mergedPeerID = (existing.peerId?.isEmpty == false) ? existing.peerId : item.peer.peerId
                let mergedMeshID = (existing.meshId?.isEmpty == false) ? existing.meshId : item.peer.meshId
                result[idx] = LANDiscoveredPeer(
                    id: existing.id,
                    name: existing.name,
                    rawServiceName: existing.rawServiceName,
                    host: existing.host,
                    port: existing.port,
                    serviceType: existing.serviceType,
                    meshId: mergedMeshID,
                    peerId: mergedPeerID,
                    urlString: existing.urlString,
                    alternateURLs: alts,
                    lastSeenAt: max(existing.lastSeenAt, item.peer.lastSeenAt)
                )
                if !item.peerIDKey.isEmpty { indexByPeerID[item.peerIDKey] = idx }
                if !item.hostPortKey.isEmpty { indexByHostPort[item.hostPortKey] = idx }
                if !item.hostKey.isEmpty { indexByHost[item.hostKey] = idx }
                if !item.nameKey.isEmpty { indexByName[item.nameKey] = idx }
            } else {
                let idx = result.count
                result.append(item.peer)
                resultNameKeys.append(item.nameKey)
                var urlSet: Set<String> = []
                if !item.lowerURL.isEmpty { urlSet.insert(item.lowerURL) }
                for alt in item.peer.alternateURLs where !alt.isEmpty {
                    urlSet.insert(alt.lowercased())
                }
                resultURLSets.append(urlSet)
                if !item.peerIDKey.isEmpty { indexByPeerID[item.peerIDKey] = idx }
                if !item.hostPortKey.isEmpty { indexByHostPort[item.hostPortKey] = idx }
                if !item.hostKey.isEmpty { indexByHost[item.hostKey] = idx }
                if !item.nameKey.isEmpty { indexByName[item.nameKey] = idx }
            }
        }

        if result.count <= 1 { return result }
        let order = (0..<result.count).sorted { resultNameKeys[$0] < resultNameKeys[$1] }
        return order.map { result[$0] }
    }

    public nonisolated static func isEligibleTXT(
        _ txt: [String: String],
        requiredServiceTXT: String?,
        allowedServiceTXTs: Set<String>? = nil
    ) -> Bool {
        let svc = txt["service"]?.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() ?? ""
        if let allowed = allowedServiceTXTs, !allowed.isEmpty {
            return svc.isEmpty || allowed.contains(svc)
        }
        guard let required = requiredServiceTXT, !required.isEmpty else { return true }
        if !svc.isEmpty {
            return svc == required
        }
        return true
    }

    public nonisolated static func extractTXTMap(from metadata: NWBrowser.Result.Metadata) -> [String: String] {
        guard case .bonjour(let txtRecord) = metadata else { return [:] }
        var map: [String: String] = [:]
        for key in ["name", "hostname", "host", "ip", "addr", "port", "mesh", "peer", "service"] {
            if let entry = txtRecord.getEntry(for: key) {
                switch entry {
                case .string(let val):
                    let trimmed = val.trimmingCharacters(in: .whitespacesAndNewlines)
                    if !trimmed.isEmpty { map[key] = trimmed }
                case .data(let data):
                    if let val = String(data: data, encoding: .utf8)?.trimmingCharacters(in: .whitespacesAndNewlines),
                       !val.isEmpty {
                        map[key] = val
                    }
                default:
                    break
                }
            }
        }
        return map
    }

    public nonisolated static func extractTXTMap(from data: Data?) -> [String: String] {
        guard let data else { return [:] }
        let dict = NetService.dictionary(fromTXTRecord: data)
        var map: [String: String] = [:]
        for (rawKey, rawVal) in dict {
            if let str = String(data: rawVal, encoding: .utf8)?.trimmingCharacters(in: .whitespacesAndNewlines),
               !str.isEmpty {
                map[rawKey.lowercased()] = str
            }
        }
        return map
    }

    public nonisolated static func resolveDisplayName(
        rawServiceName: String,
        txt: [String: String],
        fallbackHost: String
    ) -> String {
        for key in ["name", "hostname", "host"] {
            if let candidate = txt[key], !candidate.isEmpty, !PebbleHostNameCleaner.isIPAddress(candidate) {
                let cleaned = PebbleHostNameCleaner.clean(candidate)
                if !cleaned.isEmpty { return cleaned }
            }
        }
        let cleanedService = PebbleHostNameCleaner.clean(rawServiceName)
        if !cleanedService.isEmpty { return cleanedService }
        let cleanedFallback = PebbleHostNameCleaner.clean(fallbackHost)
        return cleanedFallback.isEmpty ? rawServiceName : cleanedFallback
    }

    public nonisolated static func makePeerFromTXT(
        key: String,
        rawName: String,
        serviceType: String,
        txt: [String: String],
        remoteDesktopOnly: Bool = false,
        requiredServiceTXT: String? = nil,
        allowedServiceTXTs: Set<String>? = nil,
        excludePeerIds: Set<String> = [],
        localIPs: Set<String>? = nil,
        localHosts: Set<String>? = nil
    ) -> LANDiscoveredPeer? {
        guard isEligibleTXT(txt, requiredServiceTXT: requiredServiceTXT, allowedServiceTXTs: allowedServiceTXTs) else { return nil }
        if remoteDesktopOnly {
            let svcLower = serviceType.lowercased()
            guard svcLower.contains("_pebble-remote.") || svcLower.contains("_pebble-desktop.") else { return nil }
        }
        if let pid = txt["peer"]?.trimmingCharacters(in: .whitespacesAndNewlines).lowercased(),
           !pid.isEmpty, excludePeerIds.contains(pid) {
            return nil
        }
        let ipCandidate = txt["ip"] ?? txt["addr"] ?? ""
        guard !ipCandidate.isEmpty, PebbleHostNameCleaner.isIPAddress(ipCandidate) else { return nil }
        let identity = (localIPs != nil && localHosts != nil)
            ? (ips: localIPs!, hosts: localHosts!)
            : LocalNetworkIdentity.cachedIdentity()
        guard !LocalNetworkIdentity.isLocalHost(ipCandidate, localIPs: identity.ips, localHosts: identity.hosts) else { return nil }
        guard let portStr = txt["port"], let port = Int(portStr), port > 0 else { return nil }

        let displayName = resolveDisplayName(rawServiceName: rawName, txt: txt, fallbackHost: ipCandidate)
        return LANDiscoveredPeer(
            id: key,
            name: displayName,
            rawServiceName: rawName,
            host: ipCandidate,
            port: port,
            serviceType: serviceType,
            meshId: txt["mesh"],
            peerId: txt["peer"],
            urlString: "http://\(ipCandidate):\(port)",
            alternateURLs: [],
            lastSeenAt: Date()
        )
    }

    private static func preferredIPv4(from addresses: [Data]) -> String? {
        var fallbackIPv4: String?
        for data in addresses {
            guard data.count >= MemoryLayout<sockaddr_in>.size else { continue }
            let ip: String? = data.withUnsafeBytes { raw in
                let addr = raw.bindMemory(to: sockaddr.self).baseAddress!
                guard addr.pointee.sa_family == sa_family_t(AF_INET) else { return nil }
                var inAddr = raw.bindMemory(to: sockaddr_in.self).baseAddress!.pointee.sin_addr
                var buf = [CChar](repeating: 0, count: Int(INET_ADDRSTRLEN))
                guard inet_ntop(AF_INET, &inAddr, &buf, socklen_t(INET_ADDRSTRLEN)) != nil else { return nil }
                return String(cString: buf)
            }
            guard let ip, !ip.hasPrefix("127."), !ip.hasPrefix("169.254.") else { continue }
            if ip.hasPrefix("192.168.") || ip.hasPrefix("10.") || ip.hasPrefix("172.") {
                return ip
            }
            if fallbackIPv4 == nil { fallbackIPv4 = ip }
        }
        return fallbackIPv4
    }
}

extension LANDiscoveryBrowser: NetServiceDelegate {
    nonisolated public func netServiceDidResolveAddress(_ sender: NetService) {
        let name = sender.name
        let type = sender.type
        let domain = sender.domain
        let port = sender.port
        let hostName = sender.hostName?.trimmingCharacters(in: CharacterSet(charactersIn: "."))
        let addresses = sender.addresses ?? []
        let txtData = sender.txtRecordData()

        Task { @MainActor [weak self] in
            guard let self else { return }
            let key = Self.canonicalServiceKey(type: type, name: name, domain: domain)
            guard port > 0 else { return }
            let ip = Self.preferredIPv4(from: addresses) ?? hostName ?? ""
            guard !ip.isEmpty else { return }

            let localIdentity = LocalNetworkIdentity.cachedIdentity()
            let localIPs = localIdentity.ips
            let localHosts = localIdentity.hosts
            if LocalNetworkIdentity.isLocalHost(ip, localIPs: localIPs, localHosts: localHosts)
                || (hostName != nil && !hostName!.isEmpty && LocalNetworkIdentity.isLocalHost(hostName!, localIPs: localIPs, localHosts: localHosts)) {
                self.livePeersByKey.removeValue(forKey: key)
                self.rebuildMergedPeers(persist: false)
                return
            }

            var txt = self.txtHintsByKey[key] ?? [:]
            for (k, v) in Self.extractTXTMap(from: txtData) {
                txt[k] = v
            }

            let svcType = self.serviceTypeByKey[key] ?? type
            if self.remoteDesktopOnly {
                let svcLower = svcType.lowercased()
                guard svcLower.contains("_pebble-remote.") || svcLower.contains("_pebble-desktop.") else { return }
            }
            guard Self.isEligibleTXT(txt, requiredServiceTXT: self.requiredServiceTXT, allowedServiceTXTs: self.allowedServiceTXTs) else { return }

            let peerId = txt["peer"]
            if let pid = peerId?.trimmingCharacters(in: .whitespacesAndNewlines).lowercased(),
               !pid.isEmpty, self.excludePeerIds.contains(pid) {
                self.livePeersByKey.removeValue(forKey: key)
                self.rebuildMergedPeers(persist: false)
                return
            }

            let displayName = Self.resolveDisplayName(
                rawServiceName: name,
                txt: txt,
                fallbackHost: hostName ?? ip
            )

            let peer = LANDiscoveredPeer(
                id: key,
                name: displayName,
                rawServiceName: name,
                host: ip,
                port: port,
                serviceType: svcType,
                meshId: txt["mesh"],
                peerId: peerId,
                urlString: "http://\(ip):\(port)",
                alternateURLs: [],
                lastSeenAt: Date()
            )
            self.livePeersByKey[key] = peer
            self.rebuildMergedPeers(persist: true)
        }
    }
}
