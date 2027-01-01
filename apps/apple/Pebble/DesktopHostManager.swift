#if os(macOS)
import AppKit; import Foundation; import Observation; struct LocalSiblingMeshInfo: Codable, Equatable { var appName: String; var nodeName: String; var identityPath: String? = nil; var peerIdShort: String? = nil; var running: Bool? = nil }; struct DesktopHostSnapshot: Codable, Equatable { var mode: String = ""; var dataDir: String = ""; var activeUrl: String = ""; var activeToken: String = ""; var status: String = ""; var statusState: String = ""; var statusError: String = ""; var hostId: String? = nil; var deviceName: String? = nil; var priorityTier: String? = nil; var legacyRemoteLink: String? = nil; var pendingLanJoin: LANJoinPending? = nil; var localSiblingMesh: LocalSiblingMeshInfo? = nil; var daemonProtocol: Int? = nil }; private struct DaemonHandshake: Codable { var url: String; var token: String; var dataDir: String; var protocolVersion: Int?; var capabilities: [String]?; var version: String? }
struct DaemonLANDiscoveredPeer: Identifiable, Codable, Equatable, Hashable {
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
}
struct DaemonLANMeshGroup: Identifiable, Codable, Equatable, Hashable {
    var id: String { meshId }
    var meshId: String
    var primaryPeer: DaemonLANDiscoveredPeer
    var peers: [DaemonLANDiscoveredPeer]
}
private struct LANDiscoveryResponse: Codable {
    var peers: [DaemonLANDiscoveredPeer]?
    var groups: [DaemonLANMeshGroup]?
}
enum DesktopHostRecoveryPolicy {
    static let localErrorBackoffSeconds: [Double] = [2, 4, 8, 15, 20, 30, 30, 30]
    static let daemonCrashBackoffSeconds: [Double] = [1, 2, 4, 8, 15]

    static func isTransientLocalStartError(mode: String, activeUrl: String, statusState: String, statusError: String) -> Bool {
        guard mode == "local", activeUrl.isEmpty, statusState == "error" else { return false }
        let lower = statusError.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        guard !lower.isEmpty else { return false }
        return lower.contains("already in use")
            || lower.contains("eaddrinuse")
            || lower.contains("local service did not respond")
            || lower.contains("local service exited")
    }

    static func localErrorRetryDelaySeconds(attempt: Int) -> Double? {
        guard attempt >= 0, attempt < localErrorBackoffSeconds.count else { return nil }
        return localErrorBackoffSeconds[attempt]
    }

    static func daemonCrashRestartDelaySeconds(attempt: Int) -> Double? {
        guard attempt >= 0, attempt < daemonCrashBackoffSeconds.count else { return nil }
        return daemonCrashBackoffSeconds[attempt]
    }
}
@MainActor @Observable
final class DesktopHostManager {
    static let shared = DesktopHostManager(); var snapshot = DesktopHostSnapshot(); var lanGroups: [DaemonLANMeshGroup] = []; var lanScanning = false; var ready = false; var hasReceivedStatus = false; var lastConfiguredMode: String = ""; var daemonError = ""; var daemonProtocol: Int = 0; private static var hasCustomDataDirEnv: Bool { let env = ProcessInfo.processInfo.environment; return !(env["PEBBLE_DATA_DIR"] ?? "").isEmpty || !(env["BOT_HUB_DATA_DIR"] ?? "").isEmpty }; var daemonOutdated: Bool { let p = snapshot.daemonProtocol ?? daemonProtocol; return ready && p > 0 && p < ClientProtocol.current }
    @ObservationIgnored private var process: Process?
    @ObservationIgnored private var stdinPipe: Pipe?
    @ObservationIgnored private var stderrHandle: FileHandle?
    @ObservationIgnored private var controlURL = ""; @ObservationIgnored private var controlToken = ""
    @ObservationIgnored private var sseTask: Task<Void, Never>?
    @ObservationIgnored private var starting = false; var isStarting: Bool { starting }; @ObservationIgnored private var terminatingForUpdate = false; @ObservationIgnored private var reloadingDaemon = false; @ObservationIgnored private var intentionallyStopped = false; @ObservationIgnored private var launchGeneration: UInt64 = 0; @ObservationIgnored private var readyWaiters: [UUID: CheckedContinuation<Bool, Never>] = [:]; @ObservationIgnored private var recoveryTask: Task<Void, Never>?; @ObservationIgnored private var localErrorRetryAttempt = 0; @ObservationIgnored private var daemonCrashRetryAttempt = 0; private init() { if !Self.hasCustomDataDirEnv { let saved = UserDefaults.standard.string(forKey: "pebble.mac.lastMode") ?? ""; lastConfiguredMode = saved == "local" ? "local" : "" } }
    private func cancelRecoveryTask() {
        recoveryTask?.cancel()
        recoveryTask = nil
    }
    private func scheduleLocalModeRecovery() {
        guard recoveryTask == nil, !terminatingForUpdate, !reloadingDaemon, !intentionallyStopped else { return }
        guard let delaySec = DesktopHostRecoveryPolicy.localErrorRetryDelaySeconds(attempt: localErrorRetryAttempt) else { return }
        localErrorRetryAttempt += 1
        let gen = launchGeneration
        recoveryTask = Task { @MainActor [weak self] in
            try? await Task.sleep(for: .milliseconds(Int(delaySec * 1000)))
            guard let self, !Task.isCancelled else { return }
            self.recoveryTask = nil
            guard self.launchGeneration == gen,
                  !self.terminatingForUpdate,
                  !self.reloadingDaemon,
                  !self.intentionallyStopped,
                  self.snapshot.activeUrl.isEmpty,
                  self.snapshot.mode == "local" else { return }
            await self.performRetryCurrentMode(resetBackoff: false)
        }
    }
    private func scheduleDaemonCrashRecovery() {
        guard recoveryTask == nil, !terminatingForUpdate, !reloadingDaemon, !intentionallyStopped else { return }
        guard lastConfiguredMode == "local" || snapshot.mode == "local" else { return }
        guard let delaySec = DesktopHostRecoveryPolicy.daemonCrashRestartDelaySeconds(attempt: daemonCrashRetryAttempt) else { return }
        daemonCrashRetryAttempt += 1
        let gen = launchGeneration
        recoveryTask = Task { @MainActor [weak self] in
            try? await Task.sleep(for: .milliseconds(Int(delaySec * 1000)))
            guard let self, !Task.isCancelled else { return }
            self.recoveryTask = nil
            guard self.launchGeneration == gen,
                  !self.terminatingForUpdate,
                  !self.reloadingDaemon,
                  !self.intentionallyStopped,
                  self.process == nil,
                  !self.starting else { return }
            self.startDaemonIfNeeded()
        }
    }
    private func resolveReadyWaiters(_ isReady: Bool) {
        guard !readyWaiters.isEmpty else { return }
        let pending = readyWaiters.values
        readyWaiters.removeAll(keepingCapacity: false)
        for cont in pending { cont.resume(returning: isReady) }
    }
    private func updateLastConfiguredMode(_ mode: String) {
        let trimmed = mode.trimmingCharacters(in: .whitespacesAndNewlines); let normalized = trimmed == "local" ? "local" : ""; if lastConfiguredMode != normalized { lastConfiguredMode = normalized }; guard !Self.hasCustomDataDirEnv else { return }; if normalized.isEmpty { UserDefaults.standard.removeObject(forKey: "pebble.mac.lastMode"); UserDefaults.standard.removeObject(forKey: "pebble.mac.lastCacheScope") } else { UserDefaults.standard.set(normalized, forKey: "pebble.mac.lastMode") }
    }
    private func applySnapshot(_ snap: DesktopHostSnapshot) {
        if snapshot != snap { snapshot = snap }
        if !hasReceivedStatus { hasReceivedStatus = true }
        updateLastConfiguredMode(snap.mode)
        PlatformDesktopIdentityStore.shared.update(hostId: snap.hostId ?? "", nodeId: "")
        if !snap.activeUrl.isEmpty {
            localErrorRetryAttempt = 0
            daemonCrashRetryAttempt = 0
            cancelRecoveryTask()
        } else if DesktopHostRecoveryPolicy.isTransientLocalStartError(
            mode: snap.mode,
            activeUrl: snap.activeUrl,
            statusState: snap.statusState,
            statusError: snap.statusError
        ) {
            scheduleLocalModeRecovery()
        } else if snap.mode != "local" {
            localErrorRetryAttempt = 0
            cancelRecoveryTask()
        }
    }
    func startDaemonIfNeeded() {
        guard process == nil, !starting else { return }; intentionallyStopped = false; cancelRecoveryTask(); starting = true; daemonError = ""; launchGeneration &+= 1; let gen = launchGeneration; let env = ProcessInfo.processInfo.environment; let resourceURL = Bundle.main.resourceURL
        Task.detached(priority: .userInitiated) { [weak self] in
            guard let binPath = Self.resolveBinaryPath(env: env, resourceURL: resourceURL) else {
                await MainActor.run { [weak self] in
                    guard let self, self.launchGeneration == gen else { return }
                    self.starting = false; self.daemonError = L.t("macDaemonNotFound"); self.resolveReadyWaiters(false)
                }
                return
            }
            let proc = Process(); proc.executableURL = URL(fileURLWithPath: binPath); proc.arguments = ["host-daemon"]; proc.environment = env; let outPipe = Pipe(); let inPipe = Pipe(); let logHandle = Self.openDaemonLogHandle(); proc.standardOutput = outPipe; proc.standardInput = inPipe; proc.standardError = logHandle ?? FileHandle.standardError
            proc.terminationHandler = { [weak self] p in
                Task { @MainActor in
                    guard let self else { return }
                    let wasRunning = self.process === p
                    if wasRunning {
                        self.process = nil
                        self.stdinPipe = nil
                        try? self.stderrHandle?.close()
                        self.stderrHandle = nil
                        self.sseTask?.cancel()
                        self.sseTask = nil
                        self.ready = false
                        self.hasReceivedStatus = false
                        self.starting = false
                        self.daemonProtocol = 0
                        self.snapshot.activeUrl = ""
                        self.snapshot.activeToken = ""
                        self.resolveReadyWaiters(false)
                        if !self.terminatingForUpdate && !self.reloadingDaemon && !self.intentionallyStopped {
                            let errText = L.t("macDaemonExited", ["code": p.terminationStatus])
                            self.daemonError = errText
                            self.snapshot.statusState = "error"
                            self.snapshot.statusError = errText
                            self.scheduleDaemonCrashRecovery()
                        }
                    }
                }
            }
            do { try proc.run() } catch {
                try? logHandle?.close()
                let msg = error.localizedDescription
                await MainActor.run { [weak self] in
                    guard let self, self.launchGeneration == gen else { return }
                    self.starting = false; self.daemonError = msg; self.resolveReadyWaiters(false)
                }
                return
            }
            let accepted = await MainActor.run { [weak self] () -> Bool in
                guard let self, self.launchGeneration == gen else { return false }
                self.process = proc; self.stdinPipe = inPipe; self.stderrHandle = logHandle
                return true
            }
            guard accepted else {
                try? inPipe.fileHandleForWriting.close()
                if proc.isRunning { proc.terminate() }
                try? logHandle?.close()
                return
            }
            let handle = outPipe.fileHandleForReading
            var buf = Data()
            while true {
                let chunk = handle.availableData; if chunk.isEmpty { break }; buf.append(chunk)
                if let nl = buf.firstIndex(of: 0x0A) {
                    let lineData = buf[..<nl]; if let hs = try? SharedJSONCodec.decode(DaemonHandshake.self, from: lineData) { await MainActor.run { [weak self] in guard let self, self.launchGeneration == gen else { return }; self.onHandshake(hs) }; break }; buf.removeSubrange(...nl)
                }
            }
        }
    }
    private func onHandshake(_ hs: DaemonHandshake) { controlURL = hs.url; controlToken = hs.token; snapshot.dataDir = hs.dataDir; daemonProtocol = hs.protocolVersion ?? 1; ready = true; starting = false; resolveReadyWaiters(true); startEventStream(); Task { [weak self] in await self?.refreshStatus() } }
    private func startEventStream() {
        sseTask?.cancel(); let base = controlURL; let token = controlToken
        sseTask = Task.detached { [weak self] in
            var retryMs = 150
            while !Task.isCancelled {
                do {
                    guard let url = URL(string: base + "/control/events") else { return }; var req = URLRequest(url: url); req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization"); req.setValue("text/event-stream", forHTTPHeaderField: "Accept"); req.timeoutInterval = 70; let (bytes, resp) = try await hubEventSession.bytes(for: req); guard (resp as? HTTPURLResponse)?.statusCode == 200 else { try? await Task.sleep(for: .milliseconds(retryMs)); retryMs = min(600, retryMs * 2); continue }; retryMs = 150; var buf: [UInt8] = []; var eventName = ""; var dataLines: [String] = []
                    for try await byte in bytes {
                        if Task.isCancelled { break }; if byte != 10 { buf.append(byte); continue }; var line = String(decoding: buf, as: UTF8.self); buf.removeAll(keepingCapacity: true); if line.hasSuffix("\r") { line.removeLast() }
                        if line.isEmpty {
                            let joined = dataLines.joined(separator: "\n"); if !joined.isEmpty { let ev = eventName; await MainActor.run { [weak self] in self?.handleEvent(name: ev, data: joined) } }; eventName = ""; dataLines = []
                        } else if line.hasPrefix(":") { continue } else if line.hasPrefix("event:") { eventName = String(line.dropFirst(6)).trimmingCharacters(in: .whitespaces) } else if line.hasPrefix("data:") { dataLines.append(String(line.dropFirst(5).drop(while: { $0 == " " }))) }
                    }
                } catch { if Task.isCancelled { return } }
                try? await Task.sleep(for: .milliseconds(retryMs)); retryMs = min(600, retryMs * 2)
            }
        }
    }
    private func handleEvent(name: String, data: String) {
        guard let raw = data.data(using: .utf8) else { return }
        switch name {
        case "status": if let snap = try? SharedJSONCodec.decode(DesktopHostSnapshot.self, from: raw) { applySnapshot(snap) }; case "open_url": if let obj = try? JSONSerialization.jsonObject(with: raw) as? [String: Any], let str = obj["url"] as? String, let url = validatedExternalWebURL(str) { openExternalURL(url) }; case "update_restart": terminatingForUpdate = true; cancelRecoveryTask(); NSApplication.shared.terminate(nil); default: break
        }
    }
    private nonisolated static func resolveBinaryPath(env: [String: String], resourceURL: URL?) -> String? {
        for key in ["PEBBLE_DAEMON_BIN", "BOT_HUB_DAEMON_BIN"] { if let custom = env[key], !custom.isEmpty, FileManager.default.isExecutableFile(atPath: custom) { return custom } }
        for rel in ["bin/pebble", "bin/bot-hub"] {
            if let bundled = resourceURL?.appendingPathComponent(rel).path, FileManager.default.isExecutableFile(atPath: bundled) { return bundled }
        }
        for cand in ["/opt/homebrew/bin/pebble", "/usr/local/bin/pebble", "/opt/homebrew/bin/bot-hub", "/usr/local/bin/bot-hub"] { if FileManager.default.isExecutableFile(atPath: cand) { return cand } }; return nil
    }
    private func controlRequest(_ path: String, method: String = "GET", body: [String: Any]? = nil) async throws -> Data {
        guard !controlURL.isEmpty, let url = URL(string: controlURL + path) else { throw HubError(message: L.t("macDaemonNotReady")) }; var req = URLRequest(url: url); req.httpMethod = method; req.timeoutInterval = 30; req.setValue("Bearer \(controlToken)", forHTTPHeaderField: "Authorization"); if let body { req.setValue("application/json", forHTTPHeaderField: "Content-Type"); req.httpBody = try JSONSerialization.data(withJSONObject: body) }; let (data, resp) = try await hubAPISession.data(for: req); let code = (resp as? HTTPURLResponse)?.statusCode ?? 0; guard (200..<300).contains(code) else { throw HubError.fromHTTPResponse(status: code, data: data) }; return data
    }
    func refreshStatus(forceTokenRefresh: Bool = false) async {
        let path = forceTokenRefresh ? "/control/status?refreshToken=1" : "/control/status"
        guard let data = try? await controlRequest(path), let snap = try? SharedJSONCodec.decode(DesktopHostSnapshot.self, from: data) else { return }; applySnapshot(snap)
    }
    func retryCurrentMode() async {
        await performRetryCurrentMode(resetBackoff: true)
    }
    private func performRetryCurrentMode(resetBackoff: Bool) async {
        cancelRecoveryTask()
        if resetBackoff {
            localErrorRetryAttempt = 0
            daemonCrashRetryAttempt = 0
        }
        daemonError = ""
        if !ready { startDaemonIfNeeded(); return }
        do { _ = try await controlRequest("/control/retry", method: "POST") } catch { await startLocal() }
    }
    func startLocal(deviceName: String = "", priorityTier: String = "") async {
        daemonError = ""; var body: [String: Any] = ["mode": "local"]; if !deviceName.isEmpty { body["deviceName"] = deviceName }; if !priorityTier.isEmpty { body["priorityTier"] = priorityTier }; do { _ = try await controlRequest("/control/start", method: "POST", body: body) } catch { daemonError = error.localizedDescription }
    }
    func linkLocalSibling(deviceName: String = "", priorityTier: String = "") async {
        daemonError = ""; var body: [String: Any] = [:]; if !deviceName.isEmpty { body["deviceName"] = deviceName }; if !priorityTier.isEmpty { body["priorityTier"] = priorityTier }; do { _ = try await controlRequest("/control/link-local-sibling", method: "POST", body: body) } catch { daemonError = error.localizedDescription }
    }
    func joinMesh(link: String, token: String = "", deviceName: String = "", priorityTier: String = "") async {
        daemonError = ""; var body: [String: Any] = ["link": link.trimmingCharacters(in: .whitespacesAndNewlines)]; if !token.isEmpty { body["token"] = token }; if !deviceName.isEmpty { body["deviceName"] = deviceName }; if !priorityTier.isEmpty { body["priorityTier"] = priorityTier }; do { _ = try await controlRequest("/control/join", method: "POST", body: body) } catch { daemonError = error.localizedDescription }
    }
    func discoverLANPeers() async {
        guard ready else { return }; lanScanning = true; defer { lanScanning = false }; if let data = try? await controlRequest("/control/lan-peers?timeoutMs=1500"), let resp = try? SharedJSONCodec.decode(LANDiscoveryResponse.self, from: data) { lanGroups = resp.groups ?? [] }
    }
    func startLANJoin(targetLink: String, deviceName: String = "", priorityTier: String = "") async {
        daemonError = ""; var body: [String: Any] = ["targetLink": targetLink]; if !deviceName.isEmpty { body["deviceName"] = deviceName }; if !priorityTier.isEmpty { body["priorityTier"] = priorityTier }; do { _ = try await controlRequest("/control/lan-join/start", method: "POST", body: body); await refreshStatus() } catch { daemonError = error.localizedDescription }
    }
    func cancelLANJoin() async { _ = try? await controlRequest("/control/lan-join/cancel", method: "POST"); await refreshStatus() }
    func resetMode() async {
        cancelRecoveryTask(); localErrorRetryAttempt = 0; daemonCrashRetryAttempt = 0; updateLastConfiguredMode(""); do { _ = try await controlRequest("/control/reset", method: "POST") } catch { daemonError = error.localizedDescription }
    }
    func openDataDir() { let dir = snapshot.dataDir; guard !dir.isEmpty else { return }; NSWorkspace.shared.open(URL(fileURLWithPath: dir, isDirectory: true)) }; func fetchHostPermissionsResponse() async -> DesktopPermissionsResp? { guard let data = try? await controlRequest("/control/permissions") else { return nil }; return try? SharedJSONCodec.decode(DesktopPermissionsResp.self, from: data) }; func fetchHostPermissions() async -> [DesktopPermissionItem] { await fetchHostPermissionsResponse()?.items ?? [] }; func requestHostPermission(_ permissionId: String, openSettings: Bool, reset: Bool = false) async -> DesktopPermissionRequestResp? { var body: [String: Any] = ["permission": permissionId, "openSettings": openSettings]; if reset { body["reset"] = true }; guard let data = try? await controlRequest("/control/permissions/request", method: "POST", body: body) else { return nil }; return try? SharedJSONCodec.decode(DesktopPermissionRequestResp.self, from: data) }
    func waitUntilReady(maxWaitMs: Int = 2000) async -> Bool {
        if ready { return true }
        if process == nil && !starting { startDaemonIfNeeded() }
        if ready { return true }
        let waiterId = UUID()
        let timeoutMs = max(1, maxWaitMs)
        return await withTaskCancellationHandler {
            await withCheckedContinuation { (cont: CheckedContinuation<Bool, Never>) in
                if self.ready || Task.isCancelled {
                    cont.resume(returning: self.ready)
                    return
                }
                self.readyWaiters[waiterId] = cont
                Task { @MainActor [weak self] in
                    try? await Task.sleep(for: .milliseconds(timeoutMs))
                    guard let self, let pending = self.readyWaiters.removeValue(forKey: waiterId) else { return }
                    pending.resume(returning: self.ready)
                }
            }
        } onCancel: {
            Task { @MainActor [weak self] in
                guard let self, let pending = self.readyWaiters.removeValue(forKey: waiterId) else { return }
                pending.resume(returning: self.ready)
            }
        }
    }
    func reloadDaemonForPermissions() async -> Bool {
        guard !reloadingDaemon else { return ready }
        reloadingDaemon = true
        defer { reloadingDaemon = false }
        daemonError = ""
        await stopDaemonAndWait(forceAfterMs: 1500, maxWaitMs: 3500)
        startDaemonIfNeeded()
        let ok = await waitUntilReady(maxWaitMs: 3000)
        if ok { await refreshStatus() }
        return ok
    }
    func shutdown() {
        let oldProc = stopDaemon()
        guard let oldProc, !terminatingForUpdate, oldProc.isRunning else { return }
        let deadline = Date().addingTimeInterval(0.6)
        while oldProc.isRunning && Date() < deadline {
            Thread.sleep(forTimeInterval: 0.02)
        }
    }
    @discardableResult
    func stopDaemon() -> Process? {
        intentionallyStopped = true
        cancelRecoveryTask()
        launchGeneration &+= 1
        sseTask?.cancel()
        sseTask = nil
        try? stdinPipe?.fileHandleForWriting.close()
        stdinPipe = nil
        let oldProc = process
        if let p = oldProc, p.isRunning { p.terminate() }
        process = nil
        try? stderrHandle?.close()
        stderrHandle = nil
        ready = false
        hasReceivedStatus = false
        starting = false
        resolveReadyWaiters(false)
        return oldProc
    }
    private func stopDaemonAndWait(forceAfterMs: Int, maxWaitMs: Int) async {
        guard let oldProc = stopDaemon(), oldProc.isRunning else { return }
        let start = Date()
        let forceAt = start.addingTimeInterval(Double(max(100, forceAfterMs)) / 1000.0)
        let deadline = start.addingTimeInterval(Double(max(forceAfterMs + 200, maxWaitMs)) / 1000.0)
        var sentSecondTerm = false
        while oldProc.isRunning && Date() < deadline {
            if !sentSecondTerm && Date() >= forceAt {
                sentSecondTerm = true
                oldProc.terminate()
            }
            try? await Task.sleep(for: .milliseconds(25))
        }
    }
    private nonisolated static func openDaemonLogHandle() -> FileHandle? { guard let base = FileManager.default.urls(for: .libraryDirectory, in: .userDomainMask).first else { return nil }; let dir = base.appendingPathComponent("Logs/Pebble", isDirectory: true); try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true); let logURL = dir.appendingPathComponent("host-daemon.log"); let fd = Darwin.open(logURL.path, O_WRONLY | O_CREAT | O_APPEND | O_CLOEXEC, 0o600); guard fd >= 0 else { return nil }; return FileHandle(fileDescriptor: fd, closeOnDealloc: true) }
}
#endif
