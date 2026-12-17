import Darwin
import Foundation
import Network
import Observation

private func localInterfaceIPAddresses() -> Set<String> {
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

private func localSelfHostNames() -> Set<String> {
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

private func extractHostFromAddrEntry(_ raw: String) -> String {
    var value = raw.trimmingCharacters(in: .whitespacesAndNewlines)
    guard !value.isEmpty else { return "" }
    if value.hasPrefix("[") {
        if let close = value.firstIndex(of: "]") {
            value = String(value[value.index(after: value.startIndex)..<close])
        }
    } else if value.filter({ $0 == ":" }).count == 1, let colon = value.firstIndex(of: ":") {
        value = String(value[..<colon])
    }
    if let pct = value.firstIndex(of: "%") {
        value = String(value[..<pct])
    }
    return value.trimmingCharacters(in: CharacterSet(charactersIn: ".")).lowercased()
}

private func isLocalSelfHost(_ raw: String, localIPs: Set<String>, localHosts: Set<String>) -> Bool {
    let host = extractHostFromAddrEntry(raw)
    guard !host.isEmpty else { return false }
    if localIPs.contains(host) || localHosts.contains(host) { return true }
    return host.hasPrefix("127.") || host == "::1" || host == "localhost" || host.hasSuffix(".localhost")
}

private func isLocalSelfPeerAddrs(_ addrs: [String], localIPs: Set<String> = localInterfaceIPAddresses(), localHosts: Set<String> = localSelfHostNames()) -> Bool {
    return addrs.contains { isLocalSelfHost($0, localIPs: localIPs, localHosts: localHosts) }
}

func cleanDiscoveredHostName(_ raw: String) -> String {
    let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
    guard !trimmed.isEmpty else { return "" }
    var s = trimmed
    let lower = s.lowercased()
    if lower.hasSuffix(".local.") {
        s = String(s.dropLast(7))
    } else if lower.hasSuffix(".local") {
        s = String(s.dropLast(6))
    }
    if let range = s.range(of: #"-[0-9a-fA-F]{4}-[0-9a-fA-F]{6,16}$"#, options: .regularExpression) {
        s.removeSubrange(range)
    } else if let range = s.range(of: #"-[0-9a-fA-F]{8,16}$"#, options: .regularExpression) {
        s.removeSubrange(range)
    }
    s = s.trimmingCharacters(in: CharacterSet(charactersIn: "-_ ").union(.whitespacesAndNewlines))
    return s.isEmpty ? trimmed : s
}

func resolvedDiscoveredHostName(txt: [String: String], fallback: String) -> String {
    for key in ["name", "hostname", "host"] {
        if let v = txt[key]?.trimmingCharacters(in: .whitespacesAndNewlines), !v.isEmpty {
            return cleanDiscoveredHostName(v)
        }
    }
    return cleanDiscoveredHostName(fallback)
}

struct LANDiscoveredPeer: Identifiable, Codable, Equatable, Hashable {
    var id: String { peerId }
    var peerId: String
    var meshId: String? = nil
    var hostId: String? = nil
    var name: String
    var priorityTier: String? = nil
    var meshPort: Int
    var httpPort: Int? = nil
    var version: String? = nil
    var addrs: [String]
    var meshLink: String

    var displayName: String {
        let base = name.trimmingCharacters(in: .whitespacesAndNewlines)
        return cleanDiscoveredHostName(base.isEmpty ? peerId : base)
    }

    var multiAddrMeshLink: String {
        let cleanAddrs = addrs.map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }.filter { !$0.isEmpty }
        guard let first = cleanAddrs.first, !peerId.isEmpty else { return meshLink }
        if cleanAddrs.count == 1 { return "mesh://\(peerId)@\(first)" }
        let extras = cleanAddrs.dropFirst().joined(separator: ",")
        let enc = extras.addingPercentEncoding(withAllowedCharacters: .urlQueryAllowed) ?? extras
        return "mesh://\(peerId)@\(first)?a=\(enc)"
    }
}

struct LANMeshGroup: Identifiable, Codable, Equatable, Hashable {
    var id: String { meshId }
    var meshId: String
    var primaryPeer: LANDiscoveredPeer
    var peers: [LANDiscoveredPeer]

    func candidateMeshLinks() -> [String] {
        var out: [String] = []
        var seen = Set<String>()
        func add(_ link: String) {
            let trimmed = link.trimmingCharacters(in: .whitespacesAndNewlines)
            if !trimmed.isEmpty && seen.insert(trimmed).inserted { out.append(trimmed) }
        }
        add(primaryPeer.multiAddrMeshLink)
        for p in peers where p.peerId != primaryPeer.peerId {
            add(p.multiAddrMeshLink)
        }
        return out
    }
}

struct LANDiscoveryResponse: Codable {
    var peers: [LANDiscoveredPeer]?
    var groups: [LANMeshGroup]?
}

private struct CachedLANDiscoveryPayload: Codable {
    var savedAt: TimeInterval
    var peers: [LANDiscoveredPeer]
}

@MainActor @Observable
final class LANDiscoveryBrowser {
    private static let cacheKey = "pebble.lanDiscovery.cache.v1"
    private static let cacheTTLSeconds: TimeInterval = 24 * 3600

    var groups: [LANMeshGroup] = []
    var scanning = false

    @ObservationIgnored private var browser: NWBrowser?
    @ObservationIgnored private var activeResolvers: [String: NetService] = [:]
    @ObservationIgnored private var resolverDelegates: [String: ServiceResolverDelegate] = [:]
    @ObservationIgnored private var discoveredByPeer: [String: LANDiscoveredPeer] = [:]
    @ObservationIgnored private var livePeerIds = Set<String>()
    @ObservationIgnored private var serviceKeyToPeer: [String: String] = [:]
    @ObservationIgnored private var excludePeerId: String = ""
    @ObservationIgnored private var pruneCachedTask: Task<Void, Never>? = nil

    func start(excludePeerId: String = "") {
        stop()
        self.excludePeerId = excludePeerId.lowercased()
        scanning = true
        discoveredByPeer = [:]
        livePeerIds = []
        groups = []

        // 0ms instant hydration from last-known LAN peers cache.
        hydrateFromCache()

        let params = NWParameters()
        params.includePeerToPeer = true
        let b = NWBrowser(for: .bonjourWithTXTRecord(type: "_pebble._tcp", domain: nil), using: params)
        b.browseResultsChangedHandler = { [weak self] results, _ in
            Task { @MainActor [weak self] in
                self?.handleResults(results)
            }
        }
        b.stateUpdateHandler = { [weak self] state in
            Task { @MainActor [weak self] in
                if case .failed = state { self?.scanning = false }
            }
        }
        browser = b
        b.start(queue: DispatchQueue(label: "ai.pebble.lan-discovery", qos: .userInitiated))

        // Prune cached peers that are not confirmed on the current network after live scan settles.
        pruneCachedTask = Task { @MainActor [weak self] in
            try? await Task.sleep(for: .milliseconds(3500))
            guard !Task.isCancelled, let self else { return }
            self.pruneUnconfirmedCachedPeers()
        }
    }

    func stop() {
        pruneCachedTask?.cancel()
        pruneCachedTask = nil
        browser?.cancel()
        browser = nil
        for (_, svc) in activeResolvers { svc.stop() }
        activeResolvers.removeAll()
        resolverDelegates.removeAll()
        serviceKeyToPeer.removeAll()
        scanning = false
    }

    private func hydrateFromCache() {
        guard let data = UserDefaults.standard.data(forKey: Self.cacheKey),
              let payload = try? JSONDecoder().decode(CachedLANDiscoveryPayload.self, from: data) else { return }
        guard Date().timeIntervalSince1970 - payload.savedAt <= Self.cacheTTLSeconds else { return }
        let localIPs = localInterfaceIPAddresses()
        let localHosts = localSelfHostNames()
        var loadedAny = false
        for var peer in payload.peers {
            let key = peer.peerId.lowercased()
            guard !key.isEmpty, key != excludePeerId, !peer.addrs.isEmpty else { continue }
            guard !isLocalSelfPeerAddrs(peer.addrs, localIPs: localIPs, localHosts: localHosts) else { continue }
            peer.name = cleanDiscoveredHostName(peer.name)
            discoveredByPeer[key] = peer
            loadedAny = true
        }
        if loadedAny { rebuildGroups() }
    }

    private func persistCache() {
        let livePeers = livePeerIds.compactMap { discoveredByPeer[$0] }
        guard !livePeers.isEmpty else { return }
        let payload = CachedLANDiscoveryPayload(savedAt: Date().timeIntervalSince1970, peers: livePeers)
        if let data = try? JSONEncoder().encode(payload) {
            UserDefaults.standard.set(data, forKey: Self.cacheKey)
        }
    }

    private func pruneUnconfirmedCachedPeers() {
        var removed = false
        for key in Array(discoveredByPeer.keys) where !livePeerIds.contains(key) {
            discoveredByPeer.removeValue(forKey: key)
            removed = true
        }
        if removed { rebuildGroups() }
    }

    private func handleResults(_ results: Set<NWBrowser.Result>) {
        var currentKeys = Set<String>()
        for res in results {
            guard case let .service(name, type, domain, _) = res.endpoint else { continue }
            var txt: [String: String] = [:]
            if case let .bonjour(record) = res.metadata {
                for key in ["v", "peer", "mesh", "host", "hostname", "name", "tier", "mport", "hport", "ver", "ip", "addr", "addrs"] {
                    if let val = record[key], !val.isEmpty { txt[key] = val }
                }
            }
            let key = "\(name).\(type).\(domain)"
            currentKeys.insert(key)

            // Fast path: if TXT already includes IP/addr info, ingest in 0ms without waiting for NetService resolution.
            if let fastPeer = buildFastPeerFromTXT(txt: txt, serviceName: name) {
                serviceKeyToPeer[key] = fastPeer.peerId.lowercased()
                ingest(peer: fastPeer, isLive: true)
                continue
            }

            // If cached peer matches TXT peerId, mark live immediately while refreshing IP in background.
            if let pid = txt["peer"]?.lowercased(), !pid.isEmpty, let cached = discoveredByPeer[pid] {
                var refreshed = cached
                refreshed.name = resolvedDiscoveredHostName(txt: txt, fallback: cached.name.isEmpty ? name : cached.name)
                serviceKeyToPeer[key] = pid
                ingest(peer: refreshed, isLive: true)
            }

            if activeResolvers[key] != nil { continue }
            let svc = NetService(domain: domain, type: type, name: name)
            let delegate = ServiceResolverDelegate(txt: txt) { [weak self] peer in
                Task { @MainActor [weak self] in
                    self?.serviceKeyToPeer[key] = peer.peerId.lowercased()
                    self?.ingest(peer: peer, isLive: true)
                }
            }
            svc.delegate = delegate
            svc.schedule(in: .main, forMode: .common)
            activeResolvers[key] = svc
            resolverDelegates[key] = delegate
            svc.resolve(withTimeout: 2.0)
        }
        var removedAny = false
        for staleKey in Array(activeResolvers.keys) where !currentKeys.contains(staleKey) {
            activeResolvers.removeValue(forKey: staleKey)?.stop()
            resolverDelegates.removeValue(forKey: staleKey)
            if let pid = serviceKeyToPeer.removeValue(forKey: staleKey) {
                if !serviceKeyToPeer.values.contains(pid) {
                    livePeerIds.remove(pid)
                    discoveredByPeer.removeValue(forKey: pid)
                    removedAny = true
                }
            }
        }
        if removedAny { rebuildGroups() }
    }

    private func buildFastPeerFromTXT(txt: [String: String], serviceName: String) -> LANDiscoveredPeer? {
        guard let peerId = txt["peer"]?.trimmingCharacters(in: .whitespacesAndNewlines), !peerId.isEmpty else { return nil }
        guard let mport = Int(txt["mport"] ?? ""), mport > 0 else { return nil }
        let rawAddrs = (txt["addrs"] ?? txt["addr"] ?? txt["ip"] ?? "")
            .split(separator: ",")
            .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
            .filter { !$0.isEmpty }
        guard !rawAddrs.isEmpty else { return nil }
        var addrs: [String] = []
        for entry in rawAddrs {
            let ip = entry.split(separator: ":").first.map(String.init) ?? entry
            if isPrivateLANIPv4(ip) {
                let ep = entry.contains(":") ? entry : "\(ip):\(mport)"
                if !addrs.contains(ep) { addrs.append(ep) }
            }
        }
        guard let firstAddr = addrs.first else { return nil }
        let name = resolvedDiscoveredHostName(txt: txt, fallback: serviceName)
        return LANDiscoveredPeer(
            peerId: peerId,
            meshId: txt["mesh"],
            hostId: txt["host"],
            name: name,
            priorityTier: txt["tier"],
            meshPort: mport,
            httpPort: Int(txt["hport"] ?? ""),
            version: txt["ver"],
            addrs: addrs,
            meshLink: "mesh://\(peerId)@\(firstAddr)"
        )
    }

    private func ingest(peer: LANDiscoveredPeer, isLive: Bool) {
        let key = peer.peerId.lowercased()
        guard !key.isEmpty, key != excludePeerId else { return }
        guard !isLocalSelfPeerAddrs(peer.addrs) else { return }
        discoveredByPeer[key] = peer
        if isLive {
            livePeerIds.insert(key)
            persistCache()
        }
        rebuildGroups()
    }

    private func rebuildGroups() {
        var buckets: [String: [LANDiscoveredPeer]] = [:]
        for peer in discoveredByPeer.values {
            let gid = (peer.meshId?.isEmpty == false ? peer.meshId! : "peer:\(peer.peerId)")
            buckets[gid, default: []].append(peer)
        }
        let rank: (String?) -> Int = { tier in
            switch (tier ?? "").lowercased() {
            case "primary": return 0
            case "standard": return 1
            case "on_demand": return 2
            default: return 3
            }
        }
        var out: [LANMeshGroup] = []
        for (mid, list) in buckets {
            let sorted = list.sorted { a, b in
                let ra = rank(a.priorityTier)
                let rb = rank(b.priorityTier)
                if ra != rb { return ra < rb }
                return a.displayName.localizedCaseInsensitiveCompare(b.displayName) == .orderedAscending
            }
            if let first = sorted.first {
                out.append(LANMeshGroup(meshId: mid, primaryPeer: first, peers: sorted))
            }
        }
        groups = out.sorted { $0.primaryPeer.displayName.localizedCaseInsensitiveCompare($1.primaryPeer.displayName) == .orderedAscending }
    }
}

private final class ServiceResolverDelegate: NSObject, NetServiceDelegate {
    private var txt: [String: String]
    private let onResolved: (LANDiscoveredPeer) -> Void

    init(txt: [String: String], onResolved: @escaping (LANDiscoveredPeer) -> Void) {
        self.txt = txt
        self.onResolved = onResolved
    }

    func netServiceDidResolveAddress(_ sender: NetService) {
        if let txtData = sender.txtRecordData() {
            let dict = NetService.dictionary(fromTXTRecord: txtData)
            for (k, data) in dict {
                if let s = String(data: data, encoding: .utf8), !s.isEmpty {
                    txt[k.lowercased()] = s
                }
            }
        }
        guard let peerId = txt["peer"], !peerId.isEmpty else { return }
        let mport = Int(txt["mport"] ?? "") ?? (sender.port > 0 ? sender.port : 0)
        guard mport > 0 else { return }
        let hport = Int(txt["hport"] ?? "")
        var addrs: [String] = []
        for addrData in sender.addresses ?? [] {
            addrData.withUnsafeBytes { raw in
                guard let base = raw.baseAddress else { return }
                let sa = base.assumingMemoryBound(to: sockaddr.self)
                if sa.pointee.sa_family == sa_family_t(AF_INET) {
                    var sin = base.assumingMemoryBound(to: sockaddr_in.self).pointee
                    var buf = [CChar](repeating: 0, count: Int(INET_ADDRSTRLEN))
                    if inet_ntop(AF_INET, &sin.sin_addr, &buf, socklen_t(INET_ADDRSTRLEN)) != nil {
                        let ip = String(cString: buf)
                        if isPrivateLANIPv4(ip) {
                            let ep = "\(ip):\(mport)"
                            if !addrs.contains(ep) { addrs.append(ep) }
                        }
                    }
                }
            }
        }
        guard let firstAddr = addrs.first else { return }
        let localIPs = localInterfaceIPAddresses()
        let localHosts = localSelfHostNames()
        if isLocalSelfPeerAddrs(addrs, localIPs: localIPs, localHosts: localHosts) { return }
        if let hn = sender.hostName, !hn.isEmpty, isLocalSelfHost(hn, localIPs: localIPs, localHosts: localHosts) { return }
        let name = resolvedDiscoveredHostName(txt: txt, fallback: sender.name)
        let peer = LANDiscoveredPeer(
            peerId: peerId,
            meshId: txt["mesh"],
            hostId: txt["host"],
            name: name,
            priorityTier: txt["tier"],
            meshPort: mport,
            httpPort: hport,
            version: txt["ver"],
            addrs: addrs,
            meshLink: "mesh://\(peerId)@\(firstAddr)"
        )
        onResolved(peer)
    }
}

private func isPrivateLANIPv4(_ ip: String) -> Bool {
    let parts = ip.split(separator: ".").compactMap { Int($0) }
    guard parts.count == 4 else { return false }
    if parts[0] == 10 { return true }
    if parts[0] == 172 && parts[1] >= 16 && parts[1] <= 31 { return true }
    if parts[0] == 192 && parts[1] == 168 { return true }
    return false
}
