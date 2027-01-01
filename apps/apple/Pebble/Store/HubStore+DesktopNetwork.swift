import Foundation
@MainActor private enum DesktopPreviewPrefetchRegistry {
    private static var inflight: Set<String> = []
    static func tryBegin(_ target: String) -> Bool {
        guard !inflight.contains(target) else { return false }
        inflight.insert(target)
        return true
    }
    static func finish(_ target: String) {
        inflight.remove(target)
    }
}
extension HubStore {
    var isCellularNetwork: Bool { DesktopNetworkPathMonitor.shared.isCellular }
    func refreshNodes() async throws {
        guard !baseURL.isEmpty else { return }; let d: NodesResp = try await callAPI("/api/nodes"); nodes = d.nodes ?? []
    }
    func updateNodePriority(nodeId: String, priorityTier: String, priorityWeight: Int? = nil) async throws {
        let normTier = NodePriorityTiers.normalize(priorityTier); let data = try await performAPI { try await $0.patchNodePriority(id: nodeId, priorityTier: normTier, priorityWeight: priorityWeight) }
        if let updatedNode = try? SharedJSONCodec.decode(NodeInfo.self, from: data), !updatedNode.id.isEmpty, let idx = nodes.firstIndex(where: { $0.id == updatedNode.id }) { nodes[idx] = updatedNode } else if let localSnap = try? SharedJSONCodec.decode(NodeSettingsSnapshot.self, from: data), localSnap.priorityTier != nil {
            if var cur = settings { cur.node = localSnap; settings = cur }
        } else { _ = try? await refreshNodes() }
    }
    private func applyRotatedAPIToken(_ newTok: String?) {
        guard let tok = newTok, !tok.isEmpty, tok != authToken else { return }; authToken = tok; if !managedMode, let id = activeServerId, let i = servers.firstIndex(where: { $0.id == id }) { servers[i].token = tok; persistServers() }; PushManager.shared.configureConnection(base: baseURL, token: tok); if !baseURL.isEmpty { startStream(baseURL, tok) }
        #if os(macOS)
        if managedMode {
            Task { await DesktopHostManager.shared.refreshStatus() }
        }
        #endif
    }
    private func peerQuerySuffix(_ peerId: String?, leadingAmp: Bool = false) -> String {
        guard let trimmed = peerId?.trimmingCharacters(in: .whitespacesAndNewlines), !trimmed.isEmpty else { return "" }
        return "\(leadingAmp ? "&" : "?")peerId=\(enc(trimmed))"
    }
    func fetchTailcat(peerId: String? = nil) async throws -> TailcatStatus {
        let q = peerQuerySuffix(peerId)
        let res: TailcatStatus = try await callAPI("/api/tailcat\(q)")
        if q.isEmpty { tailcat = res }
        return res
    }
    func refreshTailcat(peerId: String? = nil) async throws {
        _ = try await fetchTailcat(peerId: peerId)
    }
    func revealTailcatToken(peerId: String? = nil) async throws -> String {
        let q = peerQuerySuffix(peerId, leadingAmp: true)
        let d: TailcatStatus = try await callAPI("/api/tailcat?reveal=1\(q)"); return d.apiToken ?? ""
    }
    func setTailcat(_ body: [String: Any], peerId: String? = nil) async throws -> TailcatStatus {
        let q = peerQuerySuffix(peerId)
        let res: TailcatStatus = try await callAPI("/api/tailcat\(q)", method: "POST", body: body)
        if q.isEmpty { tailcat = res; applyRotatedAPIToken(res.apiToken) }
        return res
    }
    func fetchTailcatQR(peerId: String? = nil) async throws -> Data {
        try await rawAPI("/api/tailcat/qr.png\(peerQuerySuffix(peerId))")
    }
    func fetchHostTailscale(peerId: String? = nil) async throws -> HostTailscaleStatus {
        let q = peerQuerySuffix(peerId)
        let res: HostTailscaleStatus = try await callAPI("/api/tailscale\(q)")
        if q.isEmpty { hostTailscale = res; saveHostTailscaleHint(res, for: activeServer) }
        return res
    }
    func refreshHostTailscale(peerId: String? = nil) async throws {
        _ = try await fetchHostTailscale(peerId: peerId)
    }
    func setHostTailscale(_ body: [String: Any], peerId: String? = nil) async throws -> HostTailscaleStatus {
        let q = peerQuerySuffix(peerId)
        let res: HostTailscaleStatus = try await callAPI("/api/tailscale\(q)", method: "POST", body: body)
        if q.isEmpty { hostTailscale = res; saveHostTailscaleHint(res, for: activeServer); applyRotatedAPIToken(res.apiToken) }
        return res
    }
    func fetchHostTailscaleQR(peerId: String? = nil) async throws -> Data {
        try await rawAPI("/api/tailscale/qr.png\(peerQuerySuffix(peerId))")
    }
    func configureTailscaleAuthBrowserIfNeeded() {
        guard !tsAuthBrowserConfigured else { return }
        tsAuthBrowserConfigured = true
        tsAuthBrowser.presentHandler = { [weak self] url in
            platformPresentTailscaleAuthBrowser(url) {
                self?.tsAuthBrowser.didDismissManually()
            }
        }
        tsAuthBrowser.dismissHandler = {
            platformDismissTailscaleAuthBrowser()
        }
    }
    func handleMobileTailscaleStatus(_ st: MobileTailscaleStatus, allowAutoPresent: Bool) {
        configureTailscaleAuthBrowserIfNeeded()
        mobileTailscale = st
        let authURL = st.authUrl.flatMap { validatedExternalWebURL($0) }
        tsAuthBrowser.handleStatusUpdate(state: st.state, authURL: authURL, allowAutoPresent: allowAutoPresent)
        if st.state == "running" {
            tsBound = true
        }
    }
    func openTailscaleLoginURL(_ url: URL) {
        guard platformSupportsEmbeddedTailscale else {
            openExternalURL(url)
            return
        }
        configureTailscaleAuthBrowserIfNeeded()
        tsAuthBrowser.openManually(url)
        startTailscaleLoginWatcherIfNeeded()
    }
    func startTailscaleLoginWatcherIfNeeded() {
        guard platformSupportsEmbeddedTailscale, !tsBinding, tsAuthWatchTask == nil else { return }
        tsAuthWatchTask = Task { [weak self] in
            defer { self?.tsAuthWatchTask = nil }
            let deadline = Date().addingTimeInterval(180)
            while !Task.isCancelled && Date() < deadline {
                try? await Task.sleep(for: .milliseconds(1500))
                guard !Task.isCancelled, let self else { return }
                let st = await Tunnel.tailscaleStatus(includePeers: false)
                self.handleMobileTailscaleStatus(st, allowAutoPresent: false)
                if st.state == "running" || st.state == "disabled" || st.state == "error" {
                    return
                }
            }
        }
    }
    func refreshMobileTailscale(includePeers: Bool = false) async {
        guard platformSupportsEmbeddedTailscale else { return }
        let st = await Tunnel.tailscaleStatus(includePeers: includePeers)
        handleMobileTailscaleStatus(st, allowAutoPresent: false)
    }
    func bindTailscale(authKey: String = "", controlUrl: String = "") async {
        guard platformSupportsEmbeddedTailscale else { return }
        tsAuthWatchTask?.cancel()
        tsAuthWatchTask = nil
        configureTailscaleAuthBrowserIfNeeded()
        tsAuthBrowser.reset()
        tsBinding = true; defer { tsBinding = false }
        let ctrl = controlUrl.trimmingCharacters(in: .whitespacesAndNewlines)
        let key = authKey.trimmingCharacters(in: .whitespacesAndNewlines)
        var st = await Tunnel.tailscaleStart(controlUrl: ctrl, authKey: key)
        handleMobileTailscaleStatus(st, allowAutoPresent: true)
        let deadline = Date().addingTimeInterval(180)
        while (st.state == "starting" || st.state == "needs_login") && Date() < deadline {
            try? await Task.sleep(for: .milliseconds(1500))
            st = await Tunnel.tailscaleStatus(includePeers: false)
            handleMobileTailscaleStatus(st, allowAutoPresent: true)
        }
        if st.state == "running" {
            tsBound = true; tsControlUrl = ctrl
            if connState == .error || (connState == .idle && activeServer != nil) {
                Task { await self.reconnect() }
            } else if connState == .connected && hostTailscale == nil {
                Task { try? await self.refreshHostTailscale() }
            }
        }
    }
    func logoutTailscale() async {
        let wasUsingTailscale = isTailscale
        tsAuthWatchTask?.cancel()
        tsAuthWatchTask = nil
        tsAuthBrowser.reset()
        _ = await Tunnel.tailscaleLogout()
        tsBound = false
        tsControlUrl = ""
        mobileTailscale = nil
        if wasUsingTailscale && activeServer != nil {
            Task { await self.reconnect() }
        }
    }
    @discardableResult func refreshDesktopTargets(force: Bool = false) async throws -> [DesktopTarget] {
        if !force {
            if !desktopTargets.isEmpty && shouldCoalesceDesktopTargets() { return desktopTargets }; if let inflight = derivedCache.desktopTargetsTask { return try await inflight.1.value }
        }
        let token = UUID()
        let task = Task<[DesktopTarget], Error> { @MainActor in
            let d: TargetsResp = try await self.callAPI("/api/desktop/targets"); let list = DesktopTargetHelpers.filterPhysicalTargets(d.targets ?? []); self.derivedCache.desktopTargetsFetchedAt = .now; self.desktopTargets = list; if let machines = d.machines { self.desktopMachines = machines }; if let activeHost = d.clusterActiveHostId { self.clusterActiveHostId = activeHost }; if let same = d.clientSameHost { self.desktopClientSameHost = same }; if let at = d.activeTarget { self.activeDesktopTarget = at }; let nextTakeovers = d.takeovers ?? []; self.takeovers = nextTakeovers; self.syncTakeoverActivitiesAndNotifications(nextTakeovers); return list
        }
        derivedCache.desktopTargetsTask = (token, task)
        defer {
            if derivedCache.desktopTargetsTask?.0 == token { derivedCache.desktopTargetsTask = nil }
        }
        return try await task.value
    }
    func setActiveDesktopTarget(_ target: String) async throws {
        let res: ActiveTargetResp = try await callAPI("/api/desktop/target", method: "PUT", body: ["target": target]); if let at = res.activeTarget { activeDesktopTarget = at }
    }
    func fetchDesktopState(_ target: String) async throws -> DesktopState {
        let d: DesktopState = try await callAPI("/api/desktop/state?target=\(enc(target))"); let nextTakeovers = d.takeovers ?? []; takeovers = nextTakeovers; syncTakeoverActivitiesAndNotifications(nextTakeovers); return d
    }
    func fetchDesktopPermissions(_ target: String) async throws -> DesktopPermissionsResp {
        try await callAPI("/api/desktop/permissions?target=\(enc(target))")
    }
    func requestDesktopPermission(target: String, permission: String, openSettings: Bool = false, reset: Bool = false) async throws -> DesktopPermissionRequestResp {
        var body: [String: Any] = ["target": target, "permission": permission, "openSettings": openSettings]; if reset { body["reset"] = true }; return try await callAPI("/api/desktop/permissions/request", method: "POST", body: body)
    }
    func fetchDesktopFrame(_ target: String, viewOnly: Bool = false) async throws -> DesktopFrame {
        let vo = viewOnly ? "&viewOnly=1" : ""
        let isRemote = !isLocalDesktopTarget(target) || isTailcat || isTailscale || (managedMode && managedIsRemote) || isCellularNetwork
        let timeoutSec = max(TimeInterval(DesktopSessionTiming.framePollTimeoutMs) / 1000.0, isRemote ? 8.0 : 0.0)
        return try await callAPI("/api/desktop/frame?target=\(enc(target))&windowId=&maxDim=1280&quality=72\(vo)", timeout: timeoutSec)
    }
    func fetchDesktopPreviewFrame(_ target: String, viewOnly: Bool = false, maxDim: Int = 640, quality: Int = 45) async throws -> DesktopFrame {
        let vo = viewOnly ? "&viewOnly=1" : ""; return try await callAPI("/api/desktop/frame?target=\(enc(target))&windowId=&maxDim=\(maxDim)&quality=\(quality)\(vo)", timeout: 3.0)
    }
    func prewarmDesktopSession(target: String, preset: String? = nil) {
        guard !baseURL.isEmpty else { return }
        let trimmed = target.trimmingCharacters(in: .whitespacesAndNewlines)
        let dest = trimmed.isEmpty ? "local" : trimmed
        H264StreamController.prewarmMediaPipeline()
        desktopStream.loadDiskPreviewIfNeeded(for: dest)
        let caps = DesktopSessionCapabilities(
            supportsV2: supports("desktop.v2"),
            supportsV2HEVC: supports("desktop.v2_hevc"),
            supportsV1H264: supports("desktop.ws_h264"),
            supportsV1HEVC: supports("desktop.ws_hevc"),
            isLocalTarget: isLocalDesktopTarget(dest),
            clientHWHEVC: platformSupportsHardwareHEVC(),
            supportsV2RemoteVideo: supports("desktop.v2_remote_video")
        )
        let firstTier = caps.buildTierLadder().first ?? .degradedPolling
        let rawPreset = (preset ?? UserDefaults.standard.string(forKey: "pebble.desktop.qualityPreset") ?? "auto")
            .trimmingCharacters(in: .whitespacesAndNewlines)
            .lowercased()
        let effPreset = rawPreset.isEmpty ? "auto" : rawPreset
        let viewOnly = isSelfControlDesktopTarget(dest)
        if !firstTier.isPolling {
            desktopStream.prewarm(
                hub: self,
                target: dest,
                codec: firstTier.codecQuery,
                preset: effPreset,
                isV2: firstTier.isV2,
                viewOnly: viewOnly,
                tier: firstTier.rawValue
            )
        }
        if supports("desktop.v2"), let ctrlReq = makeDesktopV2ControlWSRequest(target: dest) {
            desktopStream.controlClient.viewOnly = viewOnly
            desktopStream.controlClient.connect(request: ctrlReq, target: dest)
        }
        if !desktopStream.hasCachedPreview(for: dest) {
            prefetchDesktopPreviewIfMissing(target: dest, viewOnly: viewOnly)
        }
    }
    func prefetchDesktopPreviewIfMissing(target: String, viewOnly: Bool? = nil) {
        guard !baseURL.isEmpty else { return }
        let trimmed = target.trimmingCharacters(in: .whitespacesAndNewlines)
        let dest = trimmed.isEmpty ? "local" : trimmed
        guard !desktopStream.hasCachedPreview(for: dest) else { return }
        guard DesktopPreviewPrefetchRegistry.tryBegin(dest) else { return }
        let vo = viewOnly ?? isSelfControlDesktopTarget(dest)
        Task(priority: .userInitiated) { [weak self] in
            defer { Task { @MainActor in DesktopPreviewPrefetchRegistry.finish(dest) } }
            guard let self, !self.desktopStream.hasCachedPreview(for: dest) else { return }
            guard let fr = try? await self.fetchDesktopPreviewFrame(dest, viewOnly: vo),
                  !fr.jpegBase64.isEmpty else { return }
            let decoded: (PlatformImage, Data)? = await Task.detached(priority: .userInitiated) {
                guard let data = Data(base64Encoded: fr.jpegBase64),
                      let img = decodePlatformImageSync(from: data) else { return nil }
                return (img, data)
            }.value
            if let (img, data) = decoded {
                self.desktopStream.cachePreviewImage(target: dest, image: img, jpegData: data)
            }
        }
    }
    func makeDesktopWSRequest(target: String, preset: String? = nil, codec: String = "hevc", viewOnly: Bool = false, traceId: String? = nil) -> URLRequest? {
        guard !baseURL.isEmpty, var comps = URLComponents(string: baseURL) else { return nil }; comps.scheme = (comps.scheme?.lowercased() == "https") ? "wss" : "ws"; comps.path = "/api/desktop/stream/ws"; var q = [URLQueryItem(name: "target", value: target), URLQueryItem(name: "codec", value: codec.isEmpty ? "hevc" : codec)]; if let preset, !preset.isEmpty { q.append(URLQueryItem(name: "preset", value: preset)) }; if viewOnly { q.append(URLQueryItem(name: "viewOnly", value: "1")) }; if let traceId, !traceId.isEmpty { q.append(URLQueryItem(name: "trace_id", value: traceId)) }; comps.queryItems = q; guard let url = comps.url else { return nil }; var req = URLRequest(url: url); APIClient.attachClientHeaders(&req); if !authToken.isEmpty { req.setValue("Bearer \(authToken)", forHTTPHeaderField: "Authorization") }; return req
    }
    func makeDesktopV2VideoWSRequest(target: String, preset: String? = "auto", codec: String = "hevc", maxWidth: Int = 0, maxHeight: Int = 0, cellular: Bool? = nil, viewOnly: Bool = false, traceId: String? = nil, fps: Int = 0) -> URLRequest? {
        guard var req = DesktopVideoStreamURLBuilder.buildURLRequest(
            baseURL: baseURL,
            target: target,
            bearerToken: authToken.isEmpty ? nil : authToken,
            codec: codec,
            preset: preset,
            maxWidth: maxWidth,
            maxHeight: maxHeight,
            isCellular: cellular ?? isCellularNetwork,
            viewOnly: viewOnly,
            traceId: traceId,
            fps: fps
        ) else { return nil }
        APIClient.attachClientHeaders(&req)
        return req
    }
    func makeDesktopV2ControlWSRequest(target: String) -> URLRequest? {
        guard !baseURL.isEmpty, var comps = URLComponents(string: baseURL) else { return nil }; comps.scheme = (comps.scheme?.lowercased() == "https") ? "wss" : "ws"; comps.path = "/api/desktop/v2/control/ws"; var q = [URLQueryItem(name: "target", value: target)]; if isCellularNetwork { q.append(URLQueryItem(name: "net", value: "cellular")) }; comps.queryItems = q; guard let url = comps.url else { return nil }; var req = URLRequest(url: url); APIClient.attachClientHeaders(&req); if !authToken.isEmpty { req.setValue("Bearer \(authToken)", forHTTPHeaderField: "Authorization") }; return req
    }
    func makeDesktopGridWSRequest() -> URLRequest? {
        guard !baseURL.isEmpty, var comps = URLComponents(string: baseURL) else { return nil }; comps.scheme = (comps.scheme?.lowercased() == "https") ? "wss" : "ws"; comps.path = "/api/desktop/grid/ws"; guard let url = comps.url else { return nil }; var req = URLRequest(url: url); APIClient.attachClientHeaders(&req); if !authToken.isEmpty { req.setValue("Bearer \(authToken)", forHTTPHeaderField: "Authorization") }; return req
    }
    func fetchDesktopDirectory() async throws -> TargetsResp {
        let d: TargetsResp = try await callAPI("/api/desktop/targets"); desktopTargets = DesktopTargetHelpers.filterPhysicalTargets(d.targets ?? []); if let machines = d.machines { desktopMachines = machines }; if let activeHost = d.clusterActiveHostId { clusterActiveHostId = activeHost }; if let same = d.clientSameHost { desktopClientSameHost = same }; if let at = d.activeTarget { activeDesktopTarget = at }; takeovers = d.takeovers ?? []; return d
    }
    func wakeDesktopTarget(_ target: String) async throws {
        _ = try await rawAPI("/api/desktop/power", method: "POST", body: ["target": target, "action": "wake"])
    }
    func reportViewerFocus(clientId: String, botId: String? = nil, mode: String = "single", target: String? = nil, targets: [String]? = nil, name: String? = nil, clear: Bool = false) async {
        guard isConnected else { return }; var body: [String: Any] = ["clientId": clientId]
        if clear { body["clear"] = true } else {
            body["mode"] = mode; if let botId, !botId.isEmpty { body["botId"] = botId }; if let target, !target.isEmpty { body["target"] = target }; if let targets, !targets.isEmpty { body["targets"] = targets }; if let name, !name.isEmpty { body["name"] = name }
        }
        _ = try? await rawAPI("/api/desktop/viewer", method: "POST", body: body)
    }
    func fetchClusterStatus() async throws -> ClusterStatus {
        let st: ClusterStatus = try await callAPI("/api/cluster/status"); clusterStatus = st; if let m = st.mesh { meshStatus = m }; return st
    }
    func fetchNodeWorkspaces(peerId: String? = nil) async throws -> NodeWorkspacesResponse {
        try await performAPI(idempotent: true) { try await $0.fetchNodeWorkspaces(peerId: peerId) }
    }
    @discardableResult func addNodeWorkspace(path: String, name: String? = nil, peerId: String? = nil) async throws -> NodeWorkspaceAddResponse {
        let res = try await performAPI { try await $0.addNodeWorkspace(path: path, name: name, peerId: peerId) }
        _ = try? await fetchClusterStatus()
        return res
    }
    @discardableResult func removeNodeWorkspace(id: String, peerId: String? = nil) async throws -> NodeWorkspaceRemoveResponse {
        let res = try await performAPI { try await $0.removeNodeWorkspace(id: id, peerId: peerId) }
        _ = try? await fetchClusterStatus()
        return res
    }
    @discardableResult func updateNodeWorkspacePolicy(restrictWorkspaces: Bool, peerId: String? = nil) async throws -> NodeWorkspacesResponse {
        let res = try await performAPI { try await $0.updateNodeWorkspacePolicy(restrictWorkspaces: restrictWorkspaces, peerId: peerId) }
        _ = try? await fetchClusterStatus()
        return res
    }
    func updatePeerGates(peer: MeshPeerItem, patch: PeerGatesPatch) async throws {
        _ = try await performAPI { try await $0.patchPeerGates(peerId: peer.id, isSelf: peer.isSelf, sourceKind: peer.sourceKind, patch: patch) }
        _ = try? await fetchClusterStatus()
        if peer.isSelf { _ = try? await loadSettings() }
        if peer.sourceKind == "node" { _ = try? await refreshNodes() }
    }
    func previewClusterJoin(_ request: ClusterJoinPreviewRequest) async throws -> ClusterJoinPreviewResponse {
        try await performAPI { try await $0.previewClusterJoin(request) }
    }
    func executeClusterJoin(_ request: ClusterJoinRequest) async throws -> ClusterJoinResponse {
        try await performAPI { try await $0.executeClusterJoin(request) }
    }
    func reorderClusterHosts(_ hostIds: [String]) async throws {
        _ = try await rawAPI("/api/cluster/hosts/reorder", method: "POST", body: ["hostIds": hostIds])
    }
    @discardableResult func reorderMeshDevices(_ deviceOrder: [String], onDemandDevices: [String]? = nil) async throws -> MeshDeviceScheduleResp {
        var body: [String: Any] = ["deviceOrder": deviceOrder]; if let onDemandDevices { body["onDemandDevices"] = onDemandDevices }; return try await callAPI("/api/mesh/devices/order", method: "POST", body: body)
    }
    @discardableResult func setPeerScheduleMode(_ peerId: String, mode: String) async throws -> MeshDeviceScheduleResp {
        let encoded = enc(peerId); return try await callAPI("/api/mesh/devices/\(encoded)/schedule", method: "POST", body: ["mode": mode])
    }
    func removeClusterHost(_ hostId: String, confirmLocalAuth: Bool = true, pinScope: OwnerPINPromptScope = .peerDetail) async throws {
        try await performOwnerAuthorized(action: .clusterHostRemove, reason: t("devicesRemoveAuthReason"), pinScope: pinScope) { headers in
            try await self.performAPI(idempotent: false) { client in
                try await client.removeClusterHost(id: hostId, confirmLocalAuth: confirmLocalAuth, headers: headers, timeout: OwnerAuthHeader.requestTimeout)
            }
        }
    }
    @discardableResult func leaveMeshNetwork() async throws -> MeshLeaveResponse {
        let res: MeshLeaveResponse = try await performAPI { try await $0.leaveMeshNetwork() }
        if let m = res.mesh { meshStatus = m }
        if !managedMode, let sid = activeServerId, !sid.isEmpty {
            await removeServer(sid)
        } else {
            _ = try? await refreshMeshStatus()
            _ = try? await refreshNodes()
            _ = try? await loadSettings()
        }
        return res
    }
    func syncClusterNow() async throws {
        _ = try await rawAPI("/api/sync/now", method: "POST", timeout: 120)
    }
    func fetchSyncConflicts(diff: Bool = true) async throws -> [SyncConflictDetail] {
        let q = diff ? "?diff=1" : ""; let r: SyncConflictsResp = try await callAPI("/api/sync/conflicts\(q)"); return r.items ?? []
    }
    func resolveSyncConflict(id: String, action: String) async throws {
        _ = try await rawAPI("/api/sync/conflicts/\(enc(id))/resolve", method: "POST", body: ["action": action])
    }
    func sendDesktopInput(_ body: [String: Any]) async throws {
        _ = try await rawAPI("/api/desktop/input", method: "POST", body: body)
    }
    func resolveTakeover(_ id: String) async throws {
        let prev = takeovers
        takeovers = prev.filter { $0.id != id }
        syncTakeoverActivitiesAndNotifications(takeovers)
        do {
            let r: TakeoversResp = try await callAPI("/api/desktop/takeover/resolve", method: "POST", body: ["id": id, "note": L.t("takeoverResolvedNote")])
            takeovers = r.items ?? []
            syncTakeoverActivitiesAndNotifications(takeovers)
        } catch {
            takeovers = prev
            syncTakeoverActivitiesAndNotifications(prev)
            throw error
        }
    }
    func cancelTakeover(_ id: String) async throws {
        let prev = takeovers
        takeovers = prev.filter { $0.id != id }
        syncTakeoverActivitiesAndNotifications(takeovers)
        do {
            let r: TakeoversResp = try await callAPI("/api/desktop/takeover/resolve", method: "POST", body: ["id": id, "cancelled": true, "action": "dismiss"])
            takeovers = r.items ?? []
            syncTakeoverActivitiesAndNotifications(takeovers)
        } catch {
            takeovers = prev
            syncTakeoverActivitiesAndNotifications(prev)
            throw error
        }
    }
    func replyQuestion(id: String, answers: [String: Any], cancelled: Bool) async throws {
        let prev = questions
        questions = prev.filter { $0.id != id }
        do {
            let r: QuestionsResp = try await callAPI("/api/questions/\(enc(id))/reply", method: "POST", body: ["answers": answers, "cancelled": cancelled])
            questions = r.items ?? []
        } catch {
            questions = prev
            throw error
        }
    }
    func respondSecret(id: String, action: String, value: String? = nil, values: [String: String]? = nil, provider: String? = nil, itemId: String? = nil, saveToVault: Bool? = nil, vaultConflictAction: String? = nil, vaultConflictTargetId: String? = nil) async throws {
        let optimistic = action == "decline" || action == "takeover"
        let prev = secrets
        if optimistic { secrets = prev.filter { $0.id != id } }
        var body: [String: Any] = ["action": action]
        if let value { body["value"] = value }
        if let values { body["values"] = values }
        if let provider, !provider.isEmpty { body["provider"] = provider }
        if let itemId, !itemId.isEmpty { body["itemId"] = itemId }
        if let saveToVault { body["saveToVault"] = saveToVault }
        if let vaultConflictAction, !vaultConflictAction.isEmpty { body["vaultConflictAction"] = vaultConflictAction }
        if let vaultConflictTargetId, !vaultConflictTargetId.isEmpty { body["vaultConflictTargetId"] = vaultConflictTargetId }
        do {
            let r: SecretsResp = try await callAPI("/api/secrets/\(enc(id))/respond", method: "POST", body: body)
            secrets = r.items ?? []
        } catch {
            if optimistic { secrets = prev }
            throw error
        }
    }
    func replyApproval(id: String, decision: String, optionId: String? = nil, reason: String? = nil) async throws {
        let prev = approvals
        approvals = prev.filter { $0.id != id }
        LiveActivityManager.shared.handleApprovals(approvals, bots: bots)
        var body: [String: Any] = ["decision": decision]
        if let optionId, !optionId.isEmpty { body["optionId"] = optionId }
        if let reason, !reason.isEmpty { body["reason"] = reason }
        do {
            let r: ApprovalsResp = try await callAPI("/api/approvals/\(enc(id))/reply", method: "POST", body: body)
            approvals = r.items ?? []
            LiveActivityManager.shared.handleApprovals(approvals, bots: bots)
        } catch {
            approvals = prev
            LiveActivityManager.shared.handleApprovals(approvals, bots: bots)
            throw error
        }
    }
    private struct CardRespondResp: Decodable {
        var message: ChatMessage?; var resultSummary: String?; var wokeBot: Bool?; var mutatedBots: Bool?; var mutatedSettings: Bool?
    }
    func respondCard(cardID: String, actionID: String, selectedOption: String? = nil, values: [String: JSONValue]? = nil, itemID: String? = nil) async throws {
        var body: [String: Any] = ["actionId": actionID]
        if let itemID, !itemID.isEmpty { body["itemId"] = itemID }
        if let selectedOption, !selectedOption.isEmpty { body["selectedOption"] = selectedOption }
        if let values, !values.isEmpty { body["values"] = values.mapValues(\.anyValue) }
        let r: CardRespondResp = try await callAPI("/api/cards/\(enc(cardID))/respond", method: "POST", body: body)
        if let updated = r.message, let bid = updated.botId, !bid.isEmpty { updateIncoming(bid, updated) }
        let hasHints = r.mutatedBots != nil || r.mutatedSettings != nil
        if !hasHints || r.mutatedBots == true { Task { [weak self] in try? await self?.refreshBots() } }
        if !hasHints || r.mutatedSettings == true { Task { [weak self] in _ = try? await self?.loadSettings() } }
    }
    private struct NextStepSelectResp: Decodable {
        var message: ChatMessage?; var wokeBot: Bool?
    }
    func selectNextStep(botId: String, messageId: String, optionId: String) async -> Bool {
        do {
            let body: [String: Any] = ["optionId": optionId, "source": "mobile"]
            let r: NextStepSelectResp = try await callAPI("/api/messages/\(enc(messageId))/next-step", method: "POST", body: body)
            if let updated = r.message {
                let bid = (updated.botId ?? "").isEmpty ? botId : updated.botId!
                if !bid.isEmpty { updateIncoming(bid, updated) }
            }
            return true
        } catch {
            showToast(errText(error, t("opFailed")))
            return false
        }
    }
}
