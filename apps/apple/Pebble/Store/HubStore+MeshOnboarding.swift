import Foundation; import CryptoKit; import Network
#if os(iOS)
import UIKit
#endif

private final class CellularPathState: @unchecked Sendable {
    static let shared = CellularPathState()
    private let lock = NSLock()
    private let monitor = NWPathMonitor()
    private let transitionTracker = NetworkTransitionTracker()
    private let roamDebouncer = NetworkRoamDebouncer(debounceInterval: 0.25) {
        Tunnel.notifyNetworkChanged()
    }
    private var _isCellularOnly = false
    private var _hasReceivedUpdate = false

    static func isPathCellularOnly(_ path: NWPath) -> Bool {
        path.status == .satisfied
            && path.usesInterfaceType(.cellular)
            && !path.usesInterfaceType(.wifi)
            && !path.usesInterfaceType(.wiredEthernet)
    }

    private init() {
        monitor.pathUpdateHandler = { [weak self] path in
            guard let self else { return }
            let cellularOnly = Self.isPathCellularOnly(path)
            self.lock.lock()
            self._isCellularOnly = cellularOnly
            self._hasReceivedUpdate = true
            self.lock.unlock()
            if self.transitionTracker.observe(NetworkPathSignature.from(path: path)) {
                self.roamDebouncer.schedule()
            }
        }
        monitor.start(queue: DispatchQueue(label: "ai.pebble.pathmonitor", qos: .utility))
    }
    static func ensureStarted() {
        _ = shared
        _ = DesktopNetworkPathMonitor.shared
    }
    var isCellularOnly: Bool {
        lock.lock()
        let hasUpdate = _hasReceivedUpdate
        let cached = _isCellularOnly
        lock.unlock()
        if hasUpdate {
            return cached
        }
        let current = monitor.currentPath
        if current.status == .satisfied {
            return Self.isPathCellularOnly(current)
        }
        return DesktopNetworkPathMonitor.shared.isCellularOnly
    }
}

func ensureNetworkRoamMonitorStarted() {
    CellularPathState.ensureStarted()
}

func currentNetworkIsCellularOnly() -> Bool {
    CellularPathState.shared.isCellularOnly || DesktopNetworkPathMonitor.shared.isCellularOnly
}

// MARK: - Canonical PebbleMeshPairing & LANDiscoveryBrowser Compatibility Aliases

typealias MeshInviteRecord = PebbleMeshInvite
typealias MeshInviteUsedEvent = PebbleMeshInviteUsedEvent
typealias LANJoinRequestView = PebbleMeshJoinRequest
typealias LANJoinPending = PebbleMeshJoinPending
typealias MeshBootstrapPeer = PebbleMeshPeer
typealias MeshJoinBootstrap = PebbleMeshJoinBootstrap
typealias PairingDirection = PebblePairingDirection
typealias MeshInviteParsed = PebbleParsedMeshInviteURI

extension PebbleMeshInvite {
    var expiresAtDate: Date? { expiresDate }
}

extension PebbleMeshJoinRequest {
    var name: String { deviceName }
}

extension PebbleParsedMeshInviteURI {
    var candidateMeshLinks: [String] {
        raceCandidateLinks(cellularOnly: currentNetworkIsCellularOnly())
    }
}

extension LANDiscoveryBrowser {
    var groups: [LANMeshGroup] { groupedByMesh }
}

extension LANDiscoveredPeer {
    var meshLink: String {
        let pid = (peerId ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let h = host.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !pid.isEmpty, !h.isEmpty, port > 0 else { return urlString }
        let formattedHost = (h.contains(":") && !h.hasPrefix("[")) ? "[\(h)]" : h
        return "\(PebbleMeshURL.canonicalPrefix)\(pid)@\(formattedHost):\(port)"
    }

    var multiAddrMeshLink: String {
        let pid = (peerId ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let h = host.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !pid.isEmpty, !h.isEmpty, port > 0 else { return meshLink }
        let primaryHost = (h.contains(":") && !h.hasPrefix("[")) ? "[\(h)]" : h
        var addrs: [String] = ["\(primaryHost):\(port)"]
        for alt in alternateURLs {
            guard let comps = URLComponents(string: alt), let ah = comps.host, !ah.isEmpty else { continue }
            let ap = comps.port ?? port
            let fmtHost = (ah.contains(":") && !ah.hasPrefix("[")) ? "[\(ah)]" : ah
            let entry = "\(fmtHost):\(ap)"
            if !addrs.contains(entry) { addrs.append(entry) }
        }
        if addrs.count == 1 { return "\(PebbleMeshURL.canonicalPrefix)\(pid)@\(addrs[0])" }
        let extras = addrs.dropFirst().joined(separator: ",")
        let enc = extras.addingPercentEncoding(withAllowedCharacters: .urlQueryAllowed) ?? extras
        return "\(PebbleMeshURL.canonicalPrefix)\(pid)@\(addrs[0])?a=\(enc)"
    }
}

extension LANMeshGroup {
    var primaryPeer: LANDiscoveredPeer {
        peers.first ?? LANDiscoveredPeer(id: id, name: title, host: "", port: 0, serviceType: "_pebble._tcp", urlString: "")
    }

    func candidateMeshLinks() -> [String] {
        var out: [String] = []
        var seen = Set<String>()
        for p in peers {
            let link = p.multiAddrMeshLink.trimmingCharacters(in: .whitespacesAndNewlines)
            if !link.isEmpty && seen.insert(link).inserted { out.append(link) }
        }
        return out
    }
}

func cleanDiscoveredHostName(_ raw: String) -> String {
    let cleaned = PebbleHostNameCleaner.clean(raw)
    return cleaned.isEmpty ? raw.trimmingCharacters(in: .whitespacesAndNewlines) : cleaned
}

func formatSASCode(_ raw: String) -> String {
    PebblePairingHelpers.formatSASCode(raw)
}

func formatJoinPlatform(os: String?, arch: String?) -> String {
    PebblePairingHelpers.formatJoinPlatform(os: os, arch: arch)
}

func resolvePairingDirection(localMeshID: String, localMeshSize: Int, targetMeshID: String, targetMeshSize: Int) -> PairingDirection {
    PebblePairingDirection.resolve(
        localMeshID: localMeshID,
        localMeshSize: localMeshSize,
        targetMeshID: targetMeshID,
        targetMeshSize: targetMeshSize
    )
}

func targetPairingNodeContext(from parsed: MeshInviteParsed) -> PebblePairingNodeContext {
    PebblePairingNodeContext(
        peerId: parsed.peerId,
        meshId: parsed.meshId,
        meshName: parsed.name,
        meshSize: parsed.meshSize,
        peerCount: parsed.peerCount ?? max(0, parsed.meshSize - 1),
        pebbleLinked: parsed.pebbleLinked,
        addrs: parsed.addrs
    )
}

func resolvePairingDirection(local: PebblePairingNodeContext, target: PebblePairingNodeContext) -> PairingDirection {
    PebblePairingPreflight.resolveDirection(local: local, target: target)
}

func parseMeshInviteURI(_ raw: String) -> MeshInviteParsed? {
    PebbleParsedMeshInviteURI.parse(raw)
}

func mobileClientPeerId() -> String {
    let key = "pebble.client.ed25519.pub"
    if let existing = UserDefaults.standard.string(forKey: key), existing.count == 64 { return existing }
    let priv = Curve25519.Signing.PrivateKey()
    let hex = priv.publicKey.rawRepresentation.map { String(format: "%02x", $0) }.joined()
    UserDefaults.standard.set(hex, forKey: key)
    return hex
}

func mobileClientDeviceName() -> String {
    #if os(iOS)
    return UIDevice.current.name
    #else
    return Host.current().localizedName ?? ProcessInfo.processInfo.hostName
    #endif
}

func randomHexNonce(_ byteCount: Int = 16) -> String {
    var bytes = [UInt8](repeating: 0, count: byteCount)
    _ = SecRandomCopyBytes(kSecRandomDefault, byteCount, &bytes)
    return bytes.map { String(format: "%02x", $0) }.joined()
}

extension HubStore {
    func listMeshInvites() async -> [MeshInviteRecord] { struct ListResp: Codable { var invites: [MeshInviteRecord]? }; let resp: ListResp? = try? await api.call("/api/mesh/invites"); return resp?.invites ?? [] }; func createMeshInvite(ttlSeconds: Int = 120, maxUses: Int = 1, pullEnroll: Bool = false) async throws -> MeshInviteRecord { var body: [String: Any] = ["ttlSeconds": ttlSeconds, "maxUses": maxUses]; if pullEnroll { body["pullEnroll"] = true }; return try await api.call("/api/mesh/invites", method: "POST", body: body) }; func currentMeshPairingContext() -> (meshId: String, meshSize: Int, meshName: String) { guard connState == .connected, activeServer != nil else { return ("", 0, "") }; let mid = (settings?.onboarding?.meshId ?? "").trimmingCharacters(in: .whitespacesAndNewlines); let peerItems = clusterStatus?.peers ?? []; let nonClientPeers = peerItems.filter { $0.isClientDevice != true }.count; let hostNodeCount = max(nonClientPeers, (clusterStatus?.hosts.count ?? 0) + (clusterStatus?.nodes.count ?? 0)); let clientCount = max(peerItems.filter { $0.isClientDevice == true }.count, clusterStatus?.mobileClients.count ?? 0); let connectedMeshCount = (meshStatus?.connectedPeers.count ?? 0) + 1; let size = max(1, max(hostNodeCount + clientCount, connectedMeshCount)); let nameCandidates = [settings?.onboarding?.deviceName, settings?.node?.name, clusterStatus?.hosts.first(where: { $0.isSelf })?.name, activeServer?.label]; let name = nameCandidates.compactMap { $0?.trimmingCharacters(in: .whitespacesAndNewlines) }.first(where: { !$0.isEmpty }) ?? "Pebble"; return (mid, size, name) }; func ensureActiveMeshInvite(requireTailcat: Bool) async throws -> MeshInviteRecord { let now = Date(); let existing = await listMeshInvites(); if let reusable = existing.first(where: { inv in guard inv.remainingUses > 0 else { return false }; if let exp = inv.expiresAtDate, exp.timeIntervalSince(now) < 30 { return false }; if requireTailcat && !inv.effectiveChannels.contains("tailcat") { return false }; return true }) { return reusable }; return try await createMeshInvite() }; func fetchMeshInviteQRData(_ invite: MeshInviteRecord) async -> Data? { try? await api.raw(invite.qrUrl) }
    func ownerAuthErrorText(_ error: Error, fallback: String) -> String {
        if isCancellationError(error) {
            return t("ownerAuthCancelled")
        }
        if let hubErr = error as? HubError,
           let mapped = OwnerAuthErrorMapper.localizedMessage(for: hubErr, translate: { self.t($0, $1) }) {
            return mapped
        }
        return errText(error, fallback)
    }
    func currentMeshPairingNodeContext() -> PebblePairingNodeContext {
        let ctx = currentMeshPairingContext()
        let linked: Bool? = (connState == .connected && activeServer != nil) ? true : nil
        return PebblePairingNodeContext(
            peerId: (meshStatus?.peerId ?? "").trimmingCharacters(in: .whitespacesAndNewlines),
            meshId: ctx.meshId,
            meshName: ctx.meshName,
            meshSize: ctx.meshSize,
            peerCount: max(0, ctx.meshSize - 1),
            pebbleLinked: linked,
            hostUrl: activeServer?.address ?? ""
        )
    }
    private func isStaleJoinRequestError(_ error: Error) -> Bool {
        if let hubErr = error as? HubError {
            if hubErr.code == "join_request_not_found" || hubErr.code == "join_request_expired" || hubErr.code == "join_request_already_resolved" {
                return true
            }
            if hubErr.status == 404 {
                return true
            }
            if hubErr.status == 409 {
                return hubErr.code.isEmpty
            }
        }
        let lower = error.localizedDescription.lowercased()
        return lower.contains("join request not found") || lower.contains("join request already")
    }
    func dismissLANJoinRequest(_ req: LANJoinRequestView) {
        cancelPendingOwnerPINPrompt(scope: .joinApproval)
        lanJoinRequests.removeAll { $0.id == req.id }
    }
    func expireLANJoinRequest(_ req: LANJoinRequestView) {
        cancelPendingOwnerPINPrompt(scope: .joinApproval)
        guard lanJoinRequests.contains(where: { $0.id == req.id }) else { return }
        lanJoinRequests.removeAll { $0.id == req.id }
        showToast(t("lanApproveExpired"))
    }
    func refreshLANJoinRequests() async { struct ListResp: Codable { var requests: [LANJoinRequestView]? }; if let resp: ListResp = try? await api.call("/api/mesh/join-requests") { lanJoinRequests = resp.requests ?? [] } }
    func listMeshDevices() async throws -> [PairedMeshDevice] {
        try await performAPI(idempotent: true) { try await $0.listMeshDevices() }
    }
    func revokeMeshDevice(id: String, deviceName: String? = nil, pinScope: OwnerPINPromptScope = .settings) async throws {
        let label = (deviceName ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let reason = t("ownerAuthReasonDeviceRevoke", ["name": label.isEmpty ? id : label])
        try await performOwnerAuthorized(action: .meshDeviceRevoke, reason: reason, pinScope: pinScope) { headers in
            try await self.performAPI(idempotent: false) { client in
                try await client.revokeMeshDevice(id: id, headers: headers, timeout: OwnerAuthHeader.requestTimeout)
            }
        }
    }
    @discardableResult
    func approveLANJoinRequest(_ req: LANJoinRequestView, allowReplaceNonEmptyMesh: Bool = false) async -> String? {
        do {
            let body: [String: Any] = allowReplaceNonEmptyMesh ? ["allowReplaceNonEmptyMesh": true] : [:]
            let reason = t("ownerAuthReasonJoinApprove", ["name": req.name])
            let _: OkResp = try await performOwnerAuthorized(action: .meshJoinApprove, reason: reason, pinScope: .joinApproval) { headers in
                try await self.api.call(
                    "/api/mesh/join-requests/\(enc(req.id))/approve",
                    method: "POST",
                    body: body,
                    headers: headers,
                    timeout: OwnerAuthHeader.requestTimeout
                )
            }
            lanJoinRequests.removeAll { $0.id == req.id }
            if req.direction == "pull" {
                let targetMesh = req.targetMeshName.trimmingCharacters(in: .whitespacesAndNewlines)
                showToast(t("lanApprovePullDone", ["mesh": targetMesh.isEmpty ? "Pebble" : targetMesh]))
            } else {
                showToast(t("lanApproveDone", ["name": req.name]))
            }
            return nil
        } catch {
            if isStaleJoinRequestError(error) {
                lanJoinRequests.removeAll { $0.id == req.id }
                showToast(t("lanApproveExpired"))
                return nil
            }
            let msg = ownerAuthErrorText(error, fallback: t("opFailed"))
            showToast(msg)
            return msg
        }
    }
    func rejectLANJoinRequest(_ req: LANJoinRequestView) async {
        cancelPendingOwnerPINPrompt(scope: .joinApproval)
        lanJoinRequests.removeAll { $0.id == req.id }
        do {
            let _: OkResp = try await api.call("/api/mesh/join-requests/\(enc(req.id))/reject", method: "POST", body: [:], timeout: 10)
            showToast(t("lanRejectDone", ["name": req.name]))
        } catch {
            if isStaleJoinRequestError(error) {
                showToast(t("lanApproveExpired"))
                return
            }
            if !isCancellationError(error) {
                showToast(errText(error, t("opFailed")))
            }
        }
    }
    func completeLocalOnboarding(deviceName: String, priorityTier: String, defaultHarness: String? = nil, defaultModel: String? = nil) async throws { var body: [String: Any] = ["onboardingCompleted": true, "localSetupCompleted": true]; var nodePatch: [String: Any] = [:]; let cleanName = deviceName.trimmingCharacters(in: .whitespacesAndNewlines); if !cleanName.isEmpty { nodePatch["name"] = cleanName }; let cleanTier = priorityTier.trimmingCharacters(in: .whitespacesAndNewlines); if !cleanTier.isEmpty { nodePatch["priorityTier"] = cleanTier }; if !nodePatch.isEmpty { body["node"] = nodePatch }; if let dh = defaultHarness, !dh.isEmpty { body["defaultHarness"] = dh }; if let dm = defaultModel { body["defaultModel"] = dm }; let updated: SettingsData = try await api.call("/api/settings", method: "PUT", body: body); settings = updated }
    func joinMeshViaInvite(rawInvite: String, label: String = "", onPending: ((LANJoinPending) -> Void)? = nil) async throws {
        guard let parsed = parseMeshInviteURI(rawInvite) else { throw HubError(message: t("invalidQr")) }; let candidates = parsed.candidateMeshLinks; guard !candidates.isEmpty else { throw HubError(message: t("connFailed")) }; let devName = mobileClientDeviceName(); let bodyObj: [String: Any] = ["enrollToken": parsed.enrollToken, "name": devName, "os": "ios", "role": "client_only", "priorityTier": "client_only", "includeBootstrap": true]
        let raceCandidates = candidates.map { (link: $0, token: "") }
        let tun = try await Tunnel.startRace(candidates: raceCandidates, defaultToken: "", directTimeoutMs: 900, staggerMs: 120, directOnly: false, onCellular: currentNetworkIsCellularOnly())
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
        if usedTailcatFallback {
            primaryAddr = usedCand
            if !bs.meshLink.isEmpty && !bs.fallbackLinks.contains(bs.meshLink) {
                bs.fallbackLinks.insert(bs.meshLink, at: 0)
            }
        } else {
            primaryAddr = bs.meshLink.isEmpty ? usedCand : bs.meshLink
        }
        let tok = bs.effectiveToken
        let hostLabel = label.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            ? (!bs.inviterName.isEmpty ? bs.inviterName : (parsed.name.isEmpty ? "Pebble" : parsed.name))
            : label
        try await saveJoinedBootstrapServer(label: hostLabel, primaryAddress: primaryAddr, token: tok, bootstrap: bs, reusedTunnel: (url: tun.url, matchedLink: usedCand), inlineBootstrap: resolvedAppBootstrap)
    }
    func pullHostIntoCurrentMesh(parsed: MeshInviteParsed, allowReplaceNonEmptyMesh: Bool = false, onPending: ((LANJoinPending) -> Void)? = nil) async throws {
        let localCtx = currentMeshPairingNodeContext()
        let targetCtx = targetPairingNodeContext(from: parsed)
        if case .failure(let preflightErr) = PebblePairingPreflight.validatePullEnroll(
            local: localCtx,
            target: targetCtx,
            options: PebblePullPreflightOptions(allowReplaceNonEmptyMesh: allowReplaceNonEmptyMesh)
        ) {
            throw HubError(message: preflightErr.message, status: 409, code: preflightErr.code.rawValue)
        }
        let candidates = parsed.candidateMeshLinks
        guard !candidates.isEmpty else { throw HubError(message: t("connFailed")) }
        let invite = try await createMeshInvite(ttlSeconds: 120, maxUses: 1, pullEnroll: true)
        let ctx = currentMeshPairingContext()
        let cleanInviteMeshId = invite.meshId.trimmingCharacters(in: .whitespacesAndNewlines)
        let resolvedMeshId = cleanInviteMeshId.isEmpty ? ctx.meshId : cleanInviteMeshId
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
            "pebbleLinked": true,
            "targetMeshId": resolvedMeshId,
            "targetMeshName": resolvedMeshName,
            "targetInviteUri": invite.uri,
        ]
        let activeAddr = activeServer?.address ?? ""
        let needsTunnelRestore = PebbleMeshURL.isAnyMesh(activeAddr) || PebbleMeshURL.isTailcat(activeAddr)
        defer {
            if needsTunnelRestore {
                Task { @MainActor [weak self] in await self?.reconnect() }
            }
        }
        let raceCandidates = candidates.map { (link: $0, token: "") }
        let tun = try await Tunnel.startRace(candidates: raceCandidates, defaultToken: "", directTimeoutMs: 900, staggerMs: 120, directOnly: false, onCellular: currentNetworkIsCellularOnly())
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
        let grp = LANMeshGroup(id: peer.meshId ?? "peer:\(peer.peerId ?? peer.id)", title: peer.displayName, peers: [peer])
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
                ? (!bs.inviterName.isEmpty ? bs.inviterName : (pending.inviterName ?? "Pebble"))
                : label
            let hostLabel = cleanDiscoveredHostName(rawHostLabel)
            let reuseMatch = matchedLink.isEmpty ? (pending.targetLink ?? primaryAddr) : matchedLink
            try await saveJoinedBootstrapServer(
                label: hostLabel,
                primaryAddress: primaryAddr,
                token: bs.effectiveToken,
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
        for fb in bootstrap.fallbackLinks { addLink(fb) }
        for peer in bootstrap.peers { addLink(peer.link) }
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
            let meshLinks = allLinks.filter { PebbleMeshURL.isAnyMesh($0) }
            if !meshLinks.isEmpty {
                saveMeshEntryHints(meshLinks, fallbackDirect: primaryAddress, for: servers[idx])
            }
        }
    }
}
