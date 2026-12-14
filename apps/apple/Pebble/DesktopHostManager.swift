#if os(macOS)
import AppKit
import Foundation
import Observation

struct DesktopHostSnapshot: Codable, Equatable {
    var mode: String = ""
    var dataDir: String = ""
    var activeUrl: String = ""
    var activeToken: String = ""
    var status: String = ""
    var statusState: String = ""
    var statusError: String = ""
    var hostId: String? = nil
    var deviceName: String? = nil
    var priorityTier: String? = nil
    var legacyRemoteLink: String? = nil
    var pendingLanJoin: LANJoinPending? = nil
    var daemonProtocol: Int? = nil
}

private struct DaemonHandshake: Codable {
    var url: String
    var token: String
    var dataDir: String
    var protocolVersion: Int?
    var capabilities: [String]?
    var version: String?
}

@MainActor
@Observable
final class DesktopHostManager {
    static let shared = DesktopHostManager()

    var snapshot = DesktopHostSnapshot()
    var lanGroups: [LANMeshGroup] = []
    var lanScanning = false
    var ready = false
    var hasReceivedStatus = false
    var lastConfiguredMode: String = ""
    var daemonError = ""
    var daemonProtocol: Int = 0

    private static var hasCustomDataDirEnv: Bool {
        let env = ProcessInfo.processInfo.environment
        return !(env["PEBBLE_DATA_DIR"] ?? "").isEmpty || !(env["BOT_HUB_DATA_DIR"] ?? "").isEmpty
    }

    var daemonOutdated: Bool {
        let p = snapshot.daemonProtocol ?? daemonProtocol
        return ready && p > 0 && p < ClientProtocol.current
    }

    @ObservationIgnored private var process: Process?
    @ObservationIgnored private var stdinPipe: Pipe?
    @ObservationIgnored private var stderrHandle: FileHandle?
    @ObservationIgnored private var controlURL = ""
    @ObservationIgnored private var controlToken = ""
    @ObservationIgnored private var sseTask: Task<Void, Never>?
    @ObservationIgnored private var starting = false
    @ObservationIgnored private var terminatingForUpdate = false
    @ObservationIgnored private var reloadingDaemon = false

    private init() {
        if !Self.hasCustomDataDirEnv {
            let saved = UserDefaults.standard.string(forKey: "pebble.mac.lastMode") ?? ""
            lastConfiguredMode = saved == "local" ? "local" : ""
        }
    }

    private func updateLastConfiguredMode(_ mode: String) {
        let trimmed = mode.trimmingCharacters(in: .whitespacesAndNewlines)
        let normalized = trimmed == "local" ? "local" : ""
        if lastConfiguredMode != normalized {
            lastConfiguredMode = normalized
        }
        guard !Self.hasCustomDataDirEnv else { return }
        if normalized.isEmpty {
            UserDefaults.standard.removeObject(forKey: "pebble.mac.lastMode")
            UserDefaults.standard.removeObject(forKey: "pebble.mac.lastCacheScope")
        } else {
            UserDefaults.standard.set(normalized, forKey: "pebble.mac.lastMode")
        }
    }

    private func applySnapshot(_ snap: DesktopHostSnapshot) {
        snapshot = snap
        hasReceivedStatus = true
        updateLastConfiguredMode(snap.mode)
        PlatformDesktopIdentityStore.shared.update(hostId: snap.hostId ?? "", nodeId: "")
    }

    func startDaemonIfNeeded() {
        guard process == nil, !starting else { return }
        starting = true
        daemonError = ""

        guard let binPath = resolveBinaryPath() else {
            starting = false
            daemonError = L.t("macDaemonNotFound")
            return
        }

        let proc = Process()
        proc.executableURL = URL(fileURLWithPath: binPath)
        proc.arguments = ["host-daemon"]
        proc.environment = ProcessInfo.processInfo.environment

        let outPipe = Pipe()
        let inPipe = Pipe()
        let logHandle = Self.openDaemonLogHandle()
        proc.standardOutput = outPipe
        proc.standardInput = inPipe
        proc.standardError = logHandle ?? FileHandle.standardError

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
                    if p.terminationStatus != 0 && !self.terminatingForUpdate && !self.reloadingDaemon {
                        self.daemonError = L.t("macDaemonExited", ["code": p.terminationStatus])
                    }
                }
            }
        }

        do {
            try proc.run()
        } catch {
            try? logHandle?.close()
            starting = false
            daemonError = error.localizedDescription
            return
        }

        process = proc
        stdinPipe = inPipe
        stderrHandle = logHandle

        let handle = outPipe.fileHandleForReading
        Task.detached { [weak self] in
            var buf = Data()
            while true {
                let chunk = handle.availableData
                if chunk.isEmpty { break }
                buf.append(chunk)
                if let nl = buf.firstIndex(of: 0x0A) {
                    let lineData = buf[..<nl]
                    if let hs = try? JSONDecoder().decode(DaemonHandshake.self, from: lineData) {
                        await MainActor.run { [weak self] in
                            self?.onHandshake(hs)
                        }
                        break
                    }
                    buf.removeSubrange(...nl)
                }
            }
        }
    }

    private func onHandshake(_ hs: DaemonHandshake) {
        controlURL = hs.url
        controlToken = hs.token
        snapshot.dataDir = hs.dataDir
        daemonProtocol = hs.protocolVersion ?? 1
        ready = true
        starting = false
        startEventStream()
        Task { [weak self] in
            await self?.refreshStatus()
        }
    }

    private func startEventStream() {
        sseTask?.cancel()
        let base = controlURL
        let token = controlToken
        sseTask = Task.detached { [weak self] in
            while !Task.isCancelled {
                do {
                    guard let url = URL(string: base + "/control/events") else { return }
                    var req = URLRequest(url: url)
                    req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
                    req.setValue("text/event-stream", forHTTPHeaderField: "Accept")
                    req.timeoutInterval = 70
                    let (bytes, resp) = try await hubAPISession.bytes(for: req)
                    guard (resp as? HTTPURLResponse)?.statusCode == 200 else {
                        try? await Task.sleep(for: .milliseconds(600))
                        continue
                    }
                    var buf: [UInt8] = []
                    var eventName = ""
                    var dataLines: [String] = []
                    for try await byte in bytes {
                        if Task.isCancelled { break }
                        if byte != 10 {
                            buf.append(byte)
                            continue
                        }
                        var line = String(decoding: buf, as: UTF8.self)
                        buf.removeAll(keepingCapacity: true)
                        if line.hasSuffix("\r") { line.removeLast() }
                        if line.isEmpty {
                            let joined = dataLines.joined(separator: "\n")
                            if !joined.isEmpty {
                                let ev = eventName
                                await MainActor.run { [weak self] in
                                    self?.handleEvent(name: ev, data: joined)
                                }
                            }
                            eventName = ""
                            dataLines = []
                        } else if line.hasPrefix(":") {
                            continue
                        } else if line.hasPrefix("event:") {
                            eventName = String(line.dropFirst(6)).trimmingCharacters(in: .whitespaces)
                        } else if line.hasPrefix("data:") {
                            dataLines.append(String(line.dropFirst(5).drop(while: { $0 == " " })))
                        }
                    }
                } catch {
                    if Task.isCancelled { return }
                }
                try? await Task.sleep(for: .milliseconds(600))
            }
        }
    }

    private func handleEvent(name: String, data: String) {
        guard let raw = data.data(using: .utf8) else { return }
        switch name {
        case "status":
            if let snap = try? JSONDecoder().decode(DesktopHostSnapshot.self, from: raw) {
                applySnapshot(snap)
            }
        case "open_url":
            if let obj = try? JSONSerialization.jsonObject(with: raw) as? [String: Any],
               let str = obj["url"] as? String,
               let url = validatedExternalWebURL(str) {
                openExternalURL(url)
            }
        case "update_restart":
            terminatingForUpdate = true
            NSApplication.shared.terminate(nil)
        default:
            break
        }
    }

    private func resolveBinaryPath() -> String? {
        let env = ProcessInfo.processInfo.environment
        for key in ["PEBBLE_DAEMON_BIN", "BOT_HUB_DAEMON_BIN"] {
            if let custom = env[key], !custom.isEmpty, FileManager.default.isExecutableFile(atPath: custom) {
                return custom
            }
        }
        for rel in ["bin/pebble", "bin/bot-hub"] {
            if let bundled = Bundle.main.resourceURL?.appendingPathComponent(rel).path,
               FileManager.default.isExecutableFile(atPath: bundled) {
                return bundled
            }
        }
        for cand in ["/opt/homebrew/bin/pebble", "/usr/local/bin/pebble", "/opt/homebrew/bin/bot-hub", "/usr/local/bin/bot-hub"] {
            if FileManager.default.isExecutableFile(atPath: cand) {
                return cand
            }
        }
        return nil
    }

    private func controlRequest(_ path: String, method: String = "GET", body: [String: Any]? = nil) async throws -> Data {
        guard !controlURL.isEmpty, let url = URL(string: controlURL + path) else {
            throw HubError(message: L.t("macDaemonNotReady"))
        }
        var req = URLRequest(url: url)
        req.httpMethod = method
        req.timeoutInterval = 30
        req.setValue("Bearer \(controlToken)", forHTTPHeaderField: "Authorization")
        if let body {
            req.setValue("application/json", forHTTPHeaderField: "Content-Type")
            req.httpBody = try JSONSerialization.data(withJSONObject: body)
        }
        let (data, resp) = try await hubAPISession.data(for: req)
        let code = (resp as? HTTPURLResponse)?.statusCode ?? 0
        guard (200..<300).contains(code) else {
            throw HubError.fromHTTPResponse(status: code, data: data)
        }
        return data
    }

    func refreshStatus() async {
        guard let data = try? await controlRequest("/control/status"),
              let snap = try? JSONDecoder().decode(DesktopHostSnapshot.self, from: data) else { return }
        applySnapshot(snap)
    }

    func retryCurrentMode() async {
        daemonError = ""
        if !ready {
            startDaemonIfNeeded()
            return
        }
        do {
            _ = try await controlRequest("/control/retry", method: "POST")
        } catch {
            await startLocal()
        }
    }

    func startLocal(deviceName: String = "", priorityTier: String = "") async {
        daemonError = ""
        var body: [String: Any] = ["mode": "local"]
        if !deviceName.isEmpty { body["deviceName"] = deviceName }
        if !priorityTier.isEmpty { body["priorityTier"] = priorityTier }
        do {
            _ = try await controlRequest("/control/start", method: "POST", body: body)
        } catch {
            daemonError = error.localizedDescription
        }
    }

    func joinMesh(link: String, token: String = "", deviceName: String = "", priorityTier: String = "") async {
        daemonError = ""
        var body: [String: Any] = ["link": link.trimmingCharacters(in: .whitespacesAndNewlines)]
        if !token.isEmpty { body["token"] = token }
        if !deviceName.isEmpty { body["deviceName"] = deviceName }
        if !priorityTier.isEmpty { body["priorityTier"] = priorityTier }
        do {
            _ = try await controlRequest("/control/join", method: "POST", body: body)
        } catch {
            daemonError = error.localizedDescription
        }
    }

    func discoverLANPeers() async {
        guard ready else { return }
        lanScanning = true
        defer { lanScanning = false }
        if let data = try? await controlRequest("/control/lan-peers?timeoutMs=1500"),
           let resp = try? JSONDecoder().decode(LANDiscoveryResponse.self, from: data) {
            lanGroups = resp.groups ?? []
        }
    }

    func startLANJoin(targetLink: String, deviceName: String = "", priorityTier: String = "") async {
        daemonError = ""
        var body: [String: Any] = ["targetLink": targetLink]
        if !deviceName.isEmpty { body["deviceName"] = deviceName }
        if !priorityTier.isEmpty { body["priorityTier"] = priorityTier }
        do {
            _ = try await controlRequest("/control/lan-join/start", method: "POST", body: body)
            await refreshStatus()
        } catch {
            daemonError = error.localizedDescription
        }
    }

    func cancelLANJoin() async {
        _ = try? await controlRequest("/control/lan-join/cancel", method: "POST")
        await refreshStatus()
    }

    func resetMode() async {
        updateLastConfiguredMode("")
        do {
            _ = try await controlRequest("/control/reset", method: "POST")
        } catch {
            daemonError = error.localizedDescription
        }
    }

    func openDataDir() {
        let dir = snapshot.dataDir
        guard !dir.isEmpty else { return }
        NSWorkspace.shared.open(URL(fileURLWithPath: dir, isDirectory: true))
    }

    func fetchHostPermissionsResponse() async -> DesktopPermissionsResp? {
        guard let data = try? await controlRequest("/control/permissions") else {
            return nil
        }
        return try? JSONDecoder().decode(DesktopPermissionsResp.self, from: data)
    }

    func fetchHostPermissions() async -> [DesktopPermissionItem] {
        await fetchHostPermissionsResponse()?.items ?? []
    }

    func requestHostPermission(_ permissionId: String, openSettings: Bool, reset: Bool = false) async -> DesktopPermissionRequestResp? {
        var body: [String: Any] = ["permission": permissionId, "openSettings": openSettings]
        if reset {
            body["reset"] = true
        }
        guard let data = try? await controlRequest(
            "/control/permissions/request",
            method: "POST",
            body: body
        ) else {
            return nil
        }
        return try? JSONDecoder().decode(DesktopPermissionRequestResp.self, from: data)
    }

    func waitUntilReady(maxWaitMs: Int = 2000) async -> Bool {
        if ready { return true }
        if process == nil && !starting {
            startDaemonIfNeeded()
        }
        var elapsed = 0
        while !ready && elapsed < maxWaitMs {
            if Task.isCancelled { return ready }
            try? await Task.sleep(for: .milliseconds(80))
            elapsed += 80
        }
        return ready
    }

    /// Hot-restarts the `host-daemon` sidecar without closing the SwiftUI window so per-process
    /// SkyLight/CoreGraphics TCC caches (`CGPreflightScreenCaptureAccess`) immediately pick up newly granted permissions.
    func reloadDaemonForPermissions() async -> Bool {
        guard !reloadingDaemon else { return ready }
        reloadingDaemon = true
        defer { reloadingDaemon = false }
        daemonError = ""
        stopDaemon()
        try? await Task.sleep(for: .milliseconds(80))
        startDaemonIfNeeded()
        let ok = await waitUntilReady(maxWaitMs: 3000)
        if ok {
            await refreshStatus()
        }
        return ok
    }

    func shutdown() {
        stopDaemon()
    }

    func stopDaemon() {
        sseTask?.cancel()
        sseTask = nil
        try? stdinPipe?.fileHandleForWriting.close()
        stdinPipe = nil
        if let p = process, p.isRunning {
            p.terminate()
        }
        process = nil
        try? stderrHandle?.close()
        stderrHandle = nil
        ready = false
        hasReceivedStatus = false
        starting = false
    }

    private static func openDaemonLogHandle() -> FileHandle? {
        guard let base = FileManager.default.urls(for: .libraryDirectory, in: .userDomainMask).first else {
            return nil
        }
        let dir = base.appendingPathComponent("Logs/Pebble", isDirectory: true)
        try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        let logURL = dir.appendingPathComponent("host-daemon.log")
        if !FileManager.default.fileExists(atPath: logURL.path) {
            FileManager.default.createFile(atPath: logURL.path, contents: nil)
        }
        if let fh = try? FileHandle(forWritingTo: logURL) {
            fh.seekToEndOfFile()
            return fh
        }
        return nil
    }
}
#endif
