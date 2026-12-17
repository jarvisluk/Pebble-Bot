import Foundation; import CryptoKit; import Network
#if os(iOS)
import UIKit
#endif
private final class CellularPathState: @unchecked Sendable {
    static let shared = CellularPathState()
    private let lock = NSLock()
    private let monitor = NWPathMonitor()
    private var _isCellularOnly = false
    private init() {
        monitor.pathUpdateHandler = { [weak self] path in
            let cellularOnly = path.status == .satisfied && path.usesInterfaceType(.cellular) && !path.usesInterfaceType(.wifi) && !path.usesInterfaceType(.wiredEthernet)
            self?.lock.lock()
            self?._isCellularOnly = cellularOnly
            self?.lock.unlock()
        }
        monitor.start(queue: DispatchQueue(label: "ai.pebble.pathmonitor", qos: .utility))
    }
    var isCellularOnly: Bool {
        lock.lock()
        let v = _isCellularOnly
        lock.unlock()
        return v
    }
}
private func isPrivateLANHostPort(_ addr: String) -> Bool {
    let s = addr.trimmingCharacters(in: .whitespacesAndNewlines)
    if s.hasPrefix("[") { return false } // public/global IPv6
    let host = s.split(separator: ":").first.map(String.init) ?? s
    if host.hasPrefix("192.168.") || host.hasPrefix("10.") || host.hasPrefix("127.") { return true }
    if host.hasPrefix("172.") {
        let parts = host.split(separator: ".")
        if parts.count == 4, let b1 = Int(parts[1]), (16...31).contains(b1) { return true }
    }
    return false
}
struct MeshInviteRecord: Identifiable, Codable, Equatable {
    var id: String; var uri: String; var meshId: String? = nil; var meshSize: Int? = nil; var meshLink: String? = nil; var tailcatLink: String? = nil; var channels: [String]? = nil; var qrUrl: String; var createdAt: String? = nil; var expiresAt: String? = nil; var maxUses: Int? = nil; var usedCount: Int? = nil; var effectiveChannels: [String] { if let channels, !channels.isEmpty { return channels }; var out: [String] = []; if uri.contains("a=") { out.append("lan") }; if uri.contains("tc=") { out.append("tailcat") }; if uri.contains("r=") { out.append("relay") }; return out }; var remainingUses: Int { max(0, (maxUses ?? 1) - (usedCount ?? 0)) }; var expiresAtDate: Date? { parseISO(expiresAt) }
}
struct MeshInviteUsedEvent: Codable, Equatable, Sendable { var inviteId: String; var deviceName: String; var os: String? = nil; var role: String? = nil; var usedCount: Int; var maxUses: Int; var remainingUses: Int; var exhausted: Bool; var joinedAt: String? = nil }; struct LANJoinRequestView: Identifiable, Codable, Equatable { var id: String; var peerId: String; var name: String; var os: String? = nil; var arch: String? = nil; var role: String; var priorityTier: String? = nil; var sasCode: String; var status: String; var source: String? = nil; var direction: String? = nil; var targetMeshId: String? = nil; var targetMeshName: String? = nil; var createdAt: String? = nil; var expiresAt: String? = nil }; struct LANJoinPending: Codable, Equatable { var id: String; var status: String; var sasCode: String; var expiresAt: String? = nil; var inviterPeerId: String? = nil; var inviterName: String? = nil; var meshId: String? = nil; var targetLink: String? = nil }; struct MeshBootstrapPeer: Codable, Equatable { var hostId: String? = nil; var peerId: String? = nil; var name: String; var priorityTier: String? = nil; var link: String? = nil; var online: Bool? = nil }; struct MeshJoinBootstrap: Codable, Equatable { var meshId: String? = nil; var remoteHostId: String? = nil; var inviterPeerId: String? = nil; var inviterName: String? = nil; var meshLink: String; var fallbackLinks: [String]? = nil; var token: String? = nil; var role: String? = nil; var peers: [MeshBootstrapPeer]? = nil }
func formatSASCode(_ raw: String) -> String {
    let digits = raw.filter { !$0.isWhitespace }
    if digits.count == 6 {
        let idx = digits.index(digits.startIndex, offsetBy: 3)
        return "\(digits[..<idx]) \(digits[idx...])"
    }
    return raw
}
func formatJoinPlatform(os: String?, arch: String?) -> String {
    let rawOS = (os ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    let osLabel: String
    switch rawOS.lowercased() {
    case "ios": osLabel = "iOS"
    case "darwin", "macos": osLabel = "macOS"
    case "android": osLabel = "Android"
    case "windows": osLabel = "Windows"
    case "linux": osLabel = "Linux"
    default: osLabel = rawOS
    }
    let cleanArch = (arch ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    if !osLabel.isEmpty && !cleanArch.isEmpty { return "\(osLabel) · \(cleanArch)" }
    return !osLabel.isEmpty ? osLabel : cleanArch
}
enum PairingDirection: Equatable, Sendable {
    case sameMesh
    case joinTarget
    case pullTarget
    case choose
}
func resolvePairingDirection(localMeshID: String, localMeshSize: Int, targetMeshID: String, targetMeshSize: Int) -> PairingDirection {
    let localID = localMeshID.trimmingCharacters(in: .whitespacesAndNewlines)
    let targetID = targetMeshID.trimmingCharacters(in: .whitespacesAndNewlines)
    if !localID.isEmpty && localID == targetID { return .sameMesh }
    if localMeshSize <= 1 { return .joinTarget }
    if targetMeshSize <= 1 { return .pullTarget }
    return .choose
}
struct MeshInviteParsed {
    var peerId: String; var enrollToken: String; var addrs: [String]; var relay: String; var tailcat: String; var name: String; var meshId: String; var meshSize: Int = 1
    func raceCandidateLinks(cellularOnly: Bool = CellularPathState.shared.isCellularOnly) -> [String] {
        var out: [String] = []
        let cleanAddrs = addrs.map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }.filter { !$0.isEmpty }
        let publicAddrs = cleanAddrs.filter { !isPrivateLANHostPort($0) }
        let lanAddrs = cleanAddrs.filter { isPrivateLANHostPort($0) }
        let hasIndirect = !relay.isEmpty || !tailcat.isEmpty
        let orderedAddrs: [String]
        if cellularOnly && (!publicAddrs.isEmpty || hasIndirect) {
            // On cellular-only networks, private LAN IPv4s are silent blackholes; prioritize public IPv6s/WAN addrs.
            orderedAddrs = publicAddrs
        } else {
            // Race both LAN IPv4 and public IPv6 together in one multi-addr mesh:// URI.
            orderedAddrs = lanAddrs + publicAddrs
        }
        var queryParts: [String] = []
        if orderedAddrs.count > 1 {
            let extras = orderedAddrs.dropFirst().joined(separator: ",")
            let encExtras = extras.addingPercentEncoding(withAllowedCharacters: .urlQueryAllowed) ?? extras
            queryParts.append("a=\(encExtras)")
        }
        if !relay.isEmpty {
            queryParts.append("relay=\(relay.addingPercentEncoding(withAllowedCharacters: .urlQueryAllowed) ?? relay)")
        }
        if !tailcat.isEmpty {
            queryParts.append("tailcat=\(tailcat.addingPercentEncoding(withAllowedCharacters: .urlQueryAllowed) ?? tailcat)")
        }
        let suffix = queryParts.isEmpty ? "" : "?\(queryParts.joined(separator: "&"))"
        if let primary = orderedAddrs.first {
            out.append("mesh://\(peerId)@\(primary)\(suffix)")
        } else if hasIndirect {
            out.append("mesh://\(peerId)\(suffix)")
        }
        if !tailcat.isEmpty {
            let lowerTC = tailcat.lowercased()
            let tcLink = lowerTC.hasPrefix("tailcat://") ? tailcat : "tailcat://connect/\(tailcat)?port=3789"
            if !out.contains(tcLink) { out.append(tcLink) }
        }
        return out
    }
    var candidateMeshLinks: [String] { raceCandidateLinks() }
}
func parseMeshInviteURI(_ raw: String) -> MeshInviteParsed? { let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines); let lower = trimmed.lowercased(); guard lower.hasPrefix("pebble://join") || lower.hasPrefix("bothub://join"), let comps = URLComponents(string: trimmed) else { return nil }; let items = comps.queryItems ?? []; func q(_ name: String) -> String { items.first(where: { $0.name == name })?.value?.trimmingCharacters(in: .whitespacesAndNewlines) ?? "" }; let peerId = q("p"); guard !peerId.isEmpty else { return nil }; let addrs = q("a").split(separator: ",").map { String($0).trimmingCharacters(in: .whitespacesAndNewlines) }.filter { !$0.isEmpty }; let parsedSize = Int(q("s")).flatMap { $0 > 0 ? $0 : nil } ?? 1; return MeshInviteParsed(peerId: peerId, enrollToken: q("t"), addrs: addrs, relay: q("r"), tailcat: q("tc"), name: q("n"), meshId: q("m"), meshSize: parsedSize) }; func mobileClientPeerId() -> String { let key = "pebble.client.ed25519.pub"; if let existing = UserDefaults.standard.string(forKey: key), existing.count == 64 { return existing }; let priv = Curve25519.Signing.PrivateKey(); let hex = priv.publicKey.rawRepresentation.map { String(format: "%02x", $0) }.joined(); UserDefaults.standard.set(hex, forKey: key); return hex }
func mobileClientDeviceName() -> String {
    #if os(iOS)
    return UIDevice.current.name
    #else
    return Host.current().localizedName ?? ProcessInfo.processInfo.hostName
    #endif
}
func randomHexNonce(_ byteCount: Int = 16) -> String { var bytes = [UInt8](repeating: 0, count: byteCount); _ = SecRandomCopyBytes(kSecRandomDefault, byteCount, &bytes); return bytes.map { String(format: "%02x", $0) }.joined() }
extension HubStore {
    func listMeshInvites() async -> [MeshInviteRecord] { struct ListResp: Codable { var invites: [MeshInviteRecord]? }; let resp: ListResp? = try? await api.call("/api/mesh/invites"); return resp?.invites ?? [] }; func createMeshInvite(ttlSeconds: Int = 120, maxUses: Int = 1, pullEnroll: Bool = false) async throws -> MeshInviteRecord { var body: [String: Any] = ["ttlSeconds": ttlSeconds, "maxUses": maxUses]; if pullEnroll { body["pullEnroll"] = true }; return try await api.call("/api/mesh/invites", method: "POST", body: body) }; func currentMeshPairingContext() -> (meshId: String, meshSize: Int, meshName: String) { guard connState == .connected, activeServer != nil else { return ("", 0, "") }; let mid = (settings?.onboarding?.meshId ?? "").trimmingCharacters(in: .whitespacesAndNewlines); let peerItems = clusterStatus?.peers ?? []; let nonClientPeers = peerItems.filter { $0.isClientDevice != true }.count; let hostNodeCount = max(nonClientPeers, (clusterStatus?.hosts.count ?? 0) + (clusterStatus?.nodes.count ?? 0)); let clientCount = max(peerItems.filter { $0.isClientDevice == true }.count, clusterStatus?.mobileClients.count ?? 0); let connectedMeshCount = (meshStatus?.connectedPeers.count ?? 0) + 1; let size = max(1, max(hostNodeCount + clientCount, connectedMeshCount)); let nameCandidates = [settings?.onboarding?.deviceName, settings?.node?.name, clusterStatus?.hosts.first(where: { $0.isSelf })?.name, activeServer?.label]; let name = nameCandidates.compactMap { $0?.trimmingCharacters(in: .whitespacesAndNewlines) }.first(where: { !$0.isEmpty }) ?? "Pebble"; return (mid, size, name) }; func ensureActiveMeshInvite(requireTailcat: Bool) async throws -> MeshInviteRecord { let now = Date(); let existing = await listMeshInvites(); if let reusable = existing.first(where: { inv in guard inv.remainingUses > 0 else { return false }; if let exp = inv.expiresAtDate, exp.timeIntervalSince(now) < 30 { return false }; if requireTailcat && !inv.effectiveChannels.contains("tailcat") { return false }; return true }) { return reusable }; return try await createMeshInvite() }; func fetchMeshInviteQRData(_ invite: MeshInviteRecord) async -> Data? { try? await api.raw(invite.qrUrl) }
    func ownerAuthErrorText(_ error: Error, fallback: String) -> String {
        if let hubErr = error as? HubError {
            switch hubErr.code {
            case "owner_auth_cancelled": return t("ownerAuthCancelled")
            case "owner_auth_failed": return t("ownerAuthFailed")
            case "owner_auth_unavailable": return t("ownerAuthUnavailable")
            default: break
            }
        }
        return errText(error, fallback)
    }
    func refreshLANJoinRequests() async { struct ListResp: Codable { var requests: [LANJoinRequestView]? }; if let resp: ListResp = try? await api.call("/api/mesh/join-requests") { lanJoinRequests = resp.requests ?? [] } }
    @discardableResult
    func approveLANJoinRequest(_ req: LANJoinRequestView) async -> String? {
        do {
            let _: OkResp = try await api.call("/api/mesh/join-requests/\(req.id)/approve", method: "POST", body: [:])
            lanJoinRequests.removeAll { $0.id == req.id }
            if req.direction == "pull" {
                let targetMesh = (req.targetMeshName ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                showToast(t("lanApprovePullDone", ["mesh": targetMesh.isEmpty ? "Pebble" : targetMesh]))
            } else {
                showToast(t("lanApproveDone", ["name": req.name]))
            }
            return nil
        } catch {
            let msg = ownerAuthErrorText(error, fallback: t("opFailed"))
            showToast(msg)
            return msg
        }
    }
    func rejectLANJoinRequest(_ req: LANJoinRequestView) async { do { let _: OkResp = try await api.call("/api/mesh/join-requests/\(req.id)/reject", method: "POST", body: [:]); lanJoinRequests.removeAll { $0.id == req.id }; showToast(t("lanRejectDone", ["name": req.name])) } catch { showToast(errText(error, t("opFailed"))) } }
    func completeLocalOnboarding(deviceName: String, priorityTier: String, defaultHarness: String? = nil, defaultModel: String? = nil) async throws { var body: [String: Any] = ["onboardingCompleted": true, "localSetupCompleted": true]; var nodePatch: [String: Any] = [:]; let cleanName = deviceName.trimmingCharacters(in: .whitespacesAndNewlines); if !cleanName.isEmpty { nodePatch["name"] = cleanName }; let cleanTier = priorityTier.trimmingCharacters(in: .whitespacesAndNewlines); if !cleanTier.isEmpty { nodePatch["priorityTier"] = cleanTier }; if !nodePatch.isEmpty { body["node"] = nodePatch }; if let dh = defaultHarness, !dh.isEmpty { body["defaultHarness"] = dh }; if let dm = defaultModel { body["defaultModel"] = dm }; let updated: SettingsData = try await api.call("/api/settings", method: "PUT", body: body); settings = updated }
    func joinMeshViaInvite(rawInvite: String, label: String = "", onPending: ((LANJoinPending) -> Void)? = nil) async throws {
        guard let parsed = parseMeshInviteURI(rawInvite) else { throw HubError(message: t("invalidQr")) }; let candidates = parsed.candidateMeshLinks; guard !candidates.isEmpty else { throw HubError(message: t("connFailed")) }; let devName = mobileClientDeviceName(); let bodyObj: [String: Any] = ["enrollToken": parsed.enrollToken, "name": devName, "os": "ios", "role": "client_only", "priorityTier": "client_only", "includeBootstrap": true]
        let raceCandidates = candidates.map { (link: $0, token: "") }
        let tun = try await Tunnel.startRace(candidates: raceCandidates, defaultToken: "", directTimeoutMs: 900, staggerMs: 120, directOnly: false)
        try Task.checkCancellation()
        let usedCand = tun.matchedLink.isEmpty ? candidates[0] : tun.matchedLink
        let joinAPI = APIClient(base: tun.url, token: "")
        let resp: MeshJoinRespEnvelope
        do {
            resp = try await joinAPI.call("/api/mesh/join", method: "POST", body: bodyObj, timeout: 15)
        } catch {
            if let hubErr = error as? HubError, hubErr.code == "invalid_or_expired_invite" || hubErr.status == 401 || hubErr.unauthorized {
                throw HubError(message: t("meshInviteInvalidOrExpired"))
            }
            throw error
        }
        try Task.checkCancellation()
        var resolvedBootstrap = resp.bootstrap
        var resolvedAppBootstrap = resp.appBootstrap
        if resolvedBootstrap == nil && resp.status == "pending" {
            let reqId = (resp.requestId ?? resp.id ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            let pollNonce = (resp.pollNonce ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            guard !reqId.isEmpty && !pollNonce.isEmpty else { throw HubError(message: t("connFailed")) }
            let pendingHost = (resp.inviterName?.isEmpty == false ? resp.inviterName! : (parsed.name.isEmpty ? "Pebble" : parsed.name))
            onPending?(LANJoinPending(id: reqId, status: "pending", sasCode: resp.sasCode ?? "", expiresAt: resp.expiresAt, inviterName: pendingHost, targetLink: usedCand))
            let deadline = Date().addingTimeInterval(120)
            while Date() < deadline {
                try Task.checkCancellation()
                let pollStarted = Date()
                let pollResp: MeshJoinPollEnvelope = try await joinAPI.call(
                    "/api/mesh/join-requests/\(reqId)?wait=1",
                    headers: ["X-Pebble-Join-Nonce": pollNonce],
                    timeout: 30
                )
                if pollResp.status == "approved", let polledBs = pollResp.bootstrap {
                    resolvedBootstrap = polledBs
                    resolvedAppBootstrap = pollResp.appBootstrap ?? resolvedAppBootstrap
                    break
                }
                if pollResp.status == "rejected" || pollResp.status == "expired" {
                    throw HubError(message: t("meshInviteInvalidOrExpired"))
                }
                if Date().timeIntervalSince(pollStarted) < 0.5 {
                    try await Task.sleep(nanoseconds: 500_000_000)
                }
            }
        }
        guard var bs = resolvedBootstrap else { throw HubError(message: t("connFailed")) }
        let usedTailcatFallback = usedCand.lowercased().hasPrefix("tailcat://"); let primaryAddr: String
        if usedTailcatFallback { primaryAddr = usedCand; if !bs.meshLink.isEmpty { var fb = bs.fallbackLinks ?? []; if !fb.contains(bs.meshLink) { fb.insert(bs.meshLink, at: 0) }; bs.fallbackLinks = fb } } else { primaryAddr = bs.meshLink.isEmpty ? usedCand : bs.meshLink }
        let tok = bs.token ?? ""
        let hostLabel = label.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            ? (bs.inviterName?.isEmpty == false ? bs.inviterName! : (parsed.name.isEmpty ? "Pebble" : parsed.name))
            : label
        try await saveJoinedBootstrapServer(label: hostLabel, primaryAddress: primaryAddr, token: tok, bootstrap: bs, reusedTunnel: (url: tun.url, matchedLink: usedCand), inlineBootstrap: resolvedAppBootstrap)
    }
    func pullHostIntoCurrentMesh(parsed: MeshInviteParsed, onPending: ((LANJoinPending) -> Void)? = nil) async throws {
        let candidates = parsed.candidateMeshLinks
        guard !candidates.isEmpty else { throw HubError(message: t("connFailed")) }
        let invite = try await createMeshInvite(ttlSeconds: 120, maxUses: 1, pullEnroll: true)
        let ctx = currentMeshPairingContext()
        let resolvedMeshId = (invite.meshId ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? ctx.meshId : (invite.meshId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let resolvedMeshName = ctx.meshName.isEmpty ? "Pebble" : ctx.meshName
        #if os(iOS)
        let osName = "ios"
        #else
        let osName = "macos"
        #endif
        let bodyObj: [String: Any] = [
            "enrollToken": parsed.enrollToken,
            "name": mobileClientDeviceName(),
            "os": osName,
            "role": "client_only",
            "priorityTier": "client_only",
            "direction": "pull",
            "targetMeshId": resolvedMeshId,
            "targetMeshName": resolvedMeshName,
            "targetInviteUri": invite.uri,
        ]
        let activeAddrLower = (activeServer?.address ?? "").lowercased()
        let needsTunnelRestore = activeAddrLower.hasPrefix("mesh://") || activeAddrLower.hasPrefix("tailcat://")
        defer {
            if needsTunnelRestore {
                Task { @MainActor [weak self] in await self?.reconnect() }
            }
        }
        let raceCandidates = candidates.map { (link: $0, token: "") }
        let tun = try await Tunnel.startRace(candidates: raceCandidates, defaultToken: "", directTimeoutMs: 900, staggerMs: 120, directOnly: false)
        try Task.checkCancellation()
        let usedCand = tun.matchedLink.isEmpty ? candidates[0] : tun.matchedLink
        let joinAPI = APIClient(base: tun.url, token: "")
        let resp: MeshJoinRespEnvelope
        do {
            resp = try await joinAPI.call("/api/mesh/join", method: "POST", body: bodyObj, timeout: 15)
        } catch {
            if let hubErr = error as? HubError, hubErr.code == "invalid_or_expired_invite" || hubErr.status == 401 || hubErr.unauthorized {
                throw HubError(message: t("meshInviteInvalidOrExpired"))
            }
            throw error
        }
        try Task.checkCancellation()
        var approved = resp.status == "approved" || (resp.ok == true && resp.status != "pending")
        if !approved && resp.status == "pending" {
            let reqId = (resp.requestId ?? resp.id ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            let pollNonce = (resp.pollNonce ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            guard !reqId.isEmpty && !pollNonce.isEmpty else { throw HubError(message: t("connFailed")) }
            let pendingHost = (resp.inviterName?.isEmpty == false ? resp.inviterName! : (parsed.name.isEmpty ? "Pebble" : parsed.name))
            onPending?(LANJoinPending(id: reqId, status: "pending", sasCode: resp.sasCode ?? "", expiresAt: resp.expiresAt, inviterName: pendingHost, targetLink: usedCand))
            let deadline = Date().addingTimeInterval(120)
            while Date() < deadline {
                try Task.checkCancellation()
                let pollStarted = Date()
                let pollResp: MeshJoinPollEnvelope = try await joinAPI.call(
                    "/api/mesh/join-requests/\(reqId)?wait=1",
                    headers: ["X-Pebble-Join-Nonce": pollNonce],
                    timeout: 30
                )
                if pollResp.status == "approved" {
                    approved = true
                    break
                }
                if pollResp.status == "rejected" || pollResp.status == "expired" {
                    throw HubError(message: t("meshInviteInvalidOrExpired"))
                }
                if Date().timeIntervalSince(pollStarted) < 0.5 {
                    try await Task.sleep(nanoseconds: 500_000_000)
                }
            }
        }
        guard approved else { throw HubError(message: t("connFailed")) }
        let targetName = parsed.name.isEmpty ? "Pebble" : parsed.name
        showToast(t("meshPullDone", ["name": targetName]))
        if !needsTunnelRestore {
            _ = try? await fetchClusterStatus()
        }
    }
    private struct MeshJoinPollEnvelope: Decodable {
        var id: String?
        var status: String
        var sasCode: String?
        var bootstrap: MeshJoinBootstrap?
        var appBootstrap: BootstrapResp?
        private enum CodingKeys: String, CodingKey { case id, status, sasCode, bootstrap, appBootstrap }
        init(from decoder: Decoder) throws {
            let c = try decoder.container(keyedBy: CodingKeys.self)
            id = try c.decodeIfPresent(String.self, forKey: .id)
            status = (try? c.decode(String.self, forKey: .status)) ?? ""
            sasCode = try c.decodeIfPresent(String.self, forKey: .sasCode)
            bootstrap = try c.decodeIfPresent(MeshJoinBootstrap.self, forKey: .bootstrap)
            appBootstrap = try? c.decodeIfPresent(BootstrapResp.self, forKey: .appBootstrap)
        }
    }
    private struct MeshJoinRespEnvelope: Decodable {
        var ok: Bool?
        var status: String?
        var requestId: String?
        var id: String?
        var sasCode: String?
        var pollNonce: String?
        var expiresAt: String?
        var inviterName: String?
        var bootstrap: MeshJoinBootstrap?
        var appBootstrap: BootstrapResp?
        private enum CodingKeys: String, CodingKey { case ok, status, requestId, id, sasCode, pollNonce, expiresAt, inviterName, bootstrap, appBootstrap }
        init(from decoder: Decoder) throws {
            let c = try decoder.container(keyedBy: CodingKeys.self)
            ok = try c.decodeIfPresent(Bool.self, forKey: .ok)
            status = try c.decodeIfPresent(String.self, forKey: .status)
            requestId = try c.decodeIfPresent(String.self, forKey: .requestId)
            id = try c.decodeIfPresent(String.self, forKey: .id)
            sasCode = try c.decodeIfPresent(String.self, forKey: .sasCode)
            pollNonce = try c.decodeIfPresent(String.self, forKey: .pollNonce)
            expiresAt = try c.decodeIfPresent(String.self, forKey: .expiresAt)
            inviterName = try c.decodeIfPresent(String.self, forKey: .inviterName)
            bootstrap = try c.decodeIfPresent(MeshJoinBootstrap.self, forKey: .bootstrap)
            appBootstrap = try? c.decodeIfPresent(BootstrapResp.self, forKey: .appBootstrap)
        }
    }
    func requestMobileLANJoin(group: LANMeshGroup) async throws -> (pending: LANJoinPending, nonce: String, tunnelUrl: String, matchedLink: String, groupLinks: [String]) {
        let links = group.candidateMeshLinks()
        let raceCandidates = links.map { (link: $0, token: "") }
        guard !raceCandidates.isEmpty else { throw HubError(message: t("connFailed")) }
        let tun = try await Tunnel.startRace(candidates: raceCandidates, defaultToken: "", directTimeoutMs: 800, staggerMs: 100, directOnly: true)
        let matchedLink = tun.matchedLink.isEmpty ? links[0] : tun.matchedLink
        let joinAPI = APIClient(base: tun.url, token: "")
        let nonce = randomHexNonce(16)
        let bodyObj: [String: Any] = ["name": mobileClientDeviceName(), "os": "ios", "role": "client_only", "priorityTier": "client_only", "nonce": nonce]
        var pending: LANJoinPending = try await joinAPI.call("/api/mesh/join-requests", method: "POST", body: bodyObj)
        pending.targetLink = matchedLink
        return (pending, nonce, tun.url, matchedLink, links)
    }
    func requestMobileLANJoin(peer: LANDiscoveredPeer) async throws -> (pending: LANJoinPending, nonce: String, tunnelUrl: String) {
        let grp = LANMeshGroup(meshId: peer.meshId ?? "peer:\(peer.peerId)", primaryPeer: peer, peers: [peer])
        let res = try await requestMobileLANJoin(group: grp)
        return (res.pending, res.nonce, res.tunnelUrl)
    }
    func pollMobileLANJoin(pending: LANJoinPending, nonce: String, tunnelUrl: String, matchedLink: String = "", extraFallbackLinks: [String] = [], label: String = "") async throws -> String {
        let joinAPI = APIClient(base: tunnelUrl, token: "")
        struct PollResp: Codable {
            var id: String; var status: String; var sasCode: String?; var bootstrap: MeshJoinBootstrap?
        }
        let resp: PollResp = try await joinAPI.call("/api/mesh/join-requests/\(pending.id)?wait=1", headers: ["X-Pebble-Join-Nonce": nonce], timeout: 30)
        if resp.status == "approved", let bs = resp.bootstrap {
            let primaryAddr = bs.meshLink.isEmpty ? (pending.targetLink ?? matchedLink) : bs.meshLink
            let rawHostLabel = label.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                ? (bs.inviterName?.isEmpty == false ? bs.inviterName! : (pending.inviterName ?? "Pebble"))
                : label
            let hostLabel = cleanDiscoveredHostName(rawHostLabel)
            let reuseMatch = matchedLink.isEmpty ? (pending.targetLink ?? primaryAddr) : matchedLink
            try await saveJoinedBootstrapServer(
                label: hostLabel,
                primaryAddress: primaryAddr,
                token: bs.token ?? "",
                bootstrap: bs,
                extraFallbackLinks: extraFallbackLinks,
                reusedTunnel: (url: tunnelUrl, matchedLink: reuseMatch)
            )
        }
        return resp.status
    }
    private func saveJoinedBootstrapServer(label: String, primaryAddress: String, token: String, bootstrap: MeshJoinBootstrap, extraFallbackLinks: [String] = [], reusedTunnel: (url: String, matchedLink: String)? = nil, inlineBootstrap: BootstrapResp? = nil) async throws {
        var allLinks: [String] = []
        var seenLinks = Set<String>()
        func addLink(_ raw: String?) {
            let clean = (raw ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            if !clean.isEmpty && seenLinks.insert(clean).inserted { allLinks.append(clean) }
        }
        addLink(primaryAddress)
        for fb in bootstrap.fallbackLinks ?? [] { addLink(fb) }
        for peer in bootstrap.peers ?? [] { addLink(peer.link) }
        for extra in extraFallbackLinks { addLink(extra) }

        let fallbacks = allLinks.filter { $0 != primaryAddress }.map {
            FallbackHost(address: $0, token: token.isEmpty ? nil : token)
        }
        let sbAddr = fallbacks.first?.address ?? ""
        let sbTok = fallbacks.first?.token ?? ""
        try await addAndConnectServer(
            label: cleanDiscoveredHostName(label),
            address: primaryAddress,
            token: token,
            standbyAddress: sbAddr,
            standbyToken: sbTok,
            reusedTunnel: reusedTunnel,
            inlineBootstrap: inlineBootstrap
        )
        if let activeId = activeServerId, let idx = servers.firstIndex(where: { $0.id == activeId }) {
            if !fallbacks.isEmpty {
                servers[idx].fallbackHosts = fallbacks
                persistServers()
            }
            let meshLinks = allLinks.filter { $0.lowercased().hasPrefix("mesh://") }
            if !meshLinks.isEmpty {
                saveMeshEntryHints(meshLinks, fallbackDirect: primaryAddress, for: servers[idx])
            }
        }
    }
}
