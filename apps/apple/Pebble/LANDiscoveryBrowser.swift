import Foundation
import Network
import Observation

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
}

struct LANMeshGroup: Identifiable, Codable, Equatable, Hashable {
    var id: String { meshId }
    var meshId: String
    var primaryPeer: LANDiscoveredPeer
    var peers: [LANDiscoveredPeer]
}

struct LANDiscoveryResponse: Codable {
    var peers: [LANDiscoveredPeer]?
    var groups: [LANMeshGroup]?
}

@MainActor
@Observable
final class LANDiscoveryBrowser {
    var groups: [LANMeshGroup] = []
    var scanning = false

    @ObservationIgnored private var browser: NWBrowser?
    @ObservationIgnored private var activeResolvers: [String: NetService] = [:]
    @ObservationIgnored private var resolverDelegates: [String: ServiceResolverDelegate] = [:]
    @ObservationIgnored private var discoveredByPeer: [String: LANDiscoveredPeer] = [:]
    @ObservationIgnored private var serviceKeyToPeer: [String: String] = [:]
    @ObservationIgnored private var excludePeerId: String = ""

    func start(excludePeerId: String = "") {
        stop()
        self.excludePeerId = excludePeerId.lowercased()
        scanning = true
        discoveredByPeer = [:]
        groups = []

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
                if case .failed = state {
                    self?.scanning = false
                }
            }
        }
        browser = b
        b.start(queue: DispatchQueue(label: "ai.pebble.lan-discovery"))
    }

    func stop() {
        browser?.cancel()
        browser = nil
        for (_, svc) in activeResolvers {
            svc.stop()
        }
        activeResolvers.removeAll()
        resolverDelegates.removeAll()
        serviceKeyToPeer.removeAll()
        scanning = false
    }

    private func handleResults(_ results: Set<NWBrowser.Result>) {
        var currentKeys = Set<String>()
        for res in results {
            guard case let .service(name, type, domain, _) = res.endpoint else { continue }
            var txt: [String: String] = [:]
            if case let .bonjour(record) = res.metadata {
                for key in ["v", "peer", "mesh", "host", "name", "tier", "mport", "hport", "ver"] {
                    if let val = record[key], !val.isEmpty {
                        txt[key] = val
                    }
                }
            }
            let key = "\(name).\(type).\(domain)"
            currentKeys.insert(key)
            if activeResolvers[key] != nil { continue }
            let svc = NetService(domain: domain, type: type, name: name)
            let delegate = ServiceResolverDelegate(txt: txt) { [weak self] peer in
                Task { @MainActor [weak self] in
                    self?.serviceKeyToPeer[key] = peer.peerId.lowercased()
                    self?.ingest(peer: peer)
                }
            }
            svc.delegate = delegate
            activeResolvers[key] = svc
            resolverDelegates[key] = delegate
            svc.resolve(withTimeout: 4.0)
        }
        var removedAny = false
        for staleKey in Array(activeResolvers.keys) where !currentKeys.contains(staleKey) {
            activeResolvers.removeValue(forKey: staleKey)?.stop()
            resolverDelegates.removeValue(forKey: staleKey)
            if let pid = serviceKeyToPeer.removeValue(forKey: staleKey) {
                if !serviceKeyToPeer.values.contains(pid) {
                    discoveredByPeer.removeValue(forKey: pid)
                    removedAny = true
                }
            }
        }
        if removedAny {
            rebuildGroups()
        }
    }

    private func ingest(peer: LANDiscoveredPeer) {
        let key = peer.peerId.lowercased()
        guard !key.isEmpty, key != excludePeerId else { return }
        discoveredByPeer[key] = peer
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
                return a.name.localizedCaseInsensitiveCompare(b.name) == .orderedAscending
            }
            if let first = sorted.first {
                out.append(LANMeshGroup(meshId: mid, primaryPeer: first, peers: sorted))
            }
        }
        groups = out.sorted {
            $0.primaryPeer.name.localizedCaseInsensitiveCompare($1.primaryPeer.name) == .orderedAscending
        }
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
        let name = (txt["name"]?.isEmpty == false ? txt["name"]! : sender.name)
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
