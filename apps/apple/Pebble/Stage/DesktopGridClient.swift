import Foundation; import Observation
private final class GridSubscribedTargetsBox: @unchecked Sendable {
    private let lock = NSLock(); private var targets: [String] = []; func set(_ next: [String]) { lock.lock(); targets = next; lock.unlock() }
    func target(at index: Int) -> String? {
        lock.lock(); defer { lock.unlock() }; guard index >= 0, index < targets.count else { return nil }; return targets[index]
    }
}
private final class GridPerTargetJPEGCoalescer: @unchecked Sendable {
    private let lock = NSLock(); private var activeGen = 0; private var pendingByTarget: [String: Data] = [:]; private var busyTargets: Set<String> = []
    func reset(generation: Int) {
        lock.lock(); activeGen = generation; pendingByTarget.removeAll(); busyTargets.removeAll(); lock.unlock()
    }
    func enqueue(target: String, data: Data, gen: Int, onDecoded: @escaping @Sendable (String, PlatformImage, Int) -> Void) {
        lock.lock()
        guard activeGen == gen else { lock.unlock(); return }
        pendingByTarget[target] = data
        if busyTargets.contains(target) { lock.unlock(); return }
        busyTargets.insert(target)
        lock.unlock()
        Task.detached(priority: .userInitiated) { [weak self] in
            guard let self else { return }
            while true {
                self.lock.lock()
                guard self.activeGen == gen else { self.lock.unlock(); return }
                guard let nextData = self.pendingByTarget.removeValue(forKey: target) else { self.busyTargets.remove(target); self.lock.unlock(); return }
                self.lock.unlock()
                if let img = decodePlatformImageSync(from: nextData) { onDecoded(target, img, gen) }
            }
        }
    }
}
@MainActor @Observable
final class DesktopGridClient {
    var images: [String: PlatformImage] = [:]; var states: [String: String] = [:]; var connectionState: String = "disconnected"
    @ObservationIgnored private var task: URLSessionWebSocketTask?
    @ObservationIgnored private var taskDelegate: HubWebSocketTaskDelegate?
    @ObservationIgnored private var receiveLoop: Task<Void, Never>?
    @ObservationIgnored private var connectTimer: Task<Void, Never>?
    @ObservationIgnored private var heartbeatLoop: Task<Void, Never>?
    @ObservationIgnored private var fastProbeTask: Task<Void, Never>?
    @ObservationIgnored private var reconnectTask: Task<Void, Never>?
    @ObservationIgnored private var connGen: Int = 0; @ObservationIgnored private var reconnectAttempt: Int = 0
    @ObservationIgnored private var activeRequest: URLRequest?
    @ObservationIgnored private var wantedTargets: [String] = []; @ObservationIgnored private var wantedMaxDim: Int = 640; @ObservationIgnored private var wantedMaxFps: Double = 2.0; @ObservationIgnored private var subscribedTargets: [String] = []; @ObservationIgnored private let targetsBox = GridSubscribedTargetsBox(); @ObservationIgnored private let jpegCoalescer = GridPerTargetJPEGCoalescer(); @ObservationIgnored private var isPaused = false; @ObservationIgnored private var wsOpen = false; @ObservationIgnored private var lastAliveAt: Date = Date()
    func connect(request: URLRequest, targets: [String], maxDim: Int = 640, maxFps: Double = 2.0, preserveImages: Bool = false) {
        guard !targets.isEmpty else { disconnect(clearImages: !preserveImages); return }
        let sameEndpoint = activeRequest?.url == request.url && activeRequest?.value(forHTTPHeaderField: "Authorization") == request.value(forHTTPHeaderField: "Authorization")
        if sameEndpoint && wantedMaxDim == maxDim && wantedMaxFps == maxFps && (task != nil || reconnectTask != nil) {
            if wantedTargets == targets {
                if isPaused { setPaused(false) }
                return
            }
            let keepSet = Set(targets)
            wantedTargets = targets; subscribedTargets = targets; targetsBox.set(targets)
            images = images.filter { keepSet.contains($0.key) }
            states = states.filter { keepSet.contains($0.key) }
            for t in targets where states[t] == nil { states[t] = "connecting" }
            isPaused = false
            if task != nil { sendSubscribe(targets: targets, maxDim: maxDim, maxFps: maxFps) }
            return
        }
        disconnect(clearImages: !preserveImages); activeRequest = request; wantedTargets = targets; wantedMaxDim = maxDim; wantedMaxFps = maxFps; subscribedTargets = targets; targetsBox.set(targets); isPaused = false; reconnectAttempt = 0; for t in targets where states[t] == nil || !preserveImages { states[t] = "connecting" }; connectionState = "connecting"; openSocket(request: request, targets: targets, maxDim: maxDim, maxFps: maxFps)
    }
    func setPaused(_ paused: Bool) {
        guard isPaused != paused else { return }; isPaused = paused; fastProbeTask?.cancel(); fastProbeTask = nil
        if paused {
            reconnectTask?.cancel(); reconnectTask = nil; sendJSON(["type": "pause"])
        } else if let ws = task {
            let gen = connGen; let probeStart = Date(); lastAliveAt = probeStart; sendJSON(["type": "resume"], over: ws)
            ws.sendPing { [weak self] err in
                guard err == nil else { return }
                Task { @MainActor [weak self] in
                    guard let self, self.connGen == gen, self.task === ws else { return }; self.lastAliveAt = Date(); if !self.wsOpen { self.wsOpen = true; self.connectionState = "connected" }
                }
            }
            let probeNs = UInt64(DesktopSessionTiming.fastProbeTimeoutMs) * 1_000_000
            fastProbeTask = Task { [weak self] in
                try? await Task.sleep(nanoseconds: probeNs)
                guard let self, !Task.isCancelled, self.connGen == gen, self.task === ws, !self.isPaused else { return }
                if self.lastAliveAt <= probeStart { self.handleSocketLost(ws: ws, gen: gen, immediate: true) }
            }
        } else if let req = activeRequest, !wantedTargets.isEmpty {
            reconnectAttempt = 0; openSocket(request: req, targets: wantedTargets, maxDim: wantedMaxDim, maxFps: wantedMaxFps)
        }
    }
    private static func cancelSocketInBackground(_ ws: URLSessionWebSocketTask?) {
        guard let ws else { return }
        DispatchQueue.global(qos: .utility).async { ws.cancel(with: .goingAway, reason: nil) }
    }
    func disconnect(clearImages: Bool = true) { connGen += 1; jpegCoalescer.reset(generation: connGen); reconnectAttempt = 0; wsOpen = false; connectTimer?.cancel(); connectTimer = nil; heartbeatLoop?.cancel(); heartbeatLoop = nil; fastProbeTask?.cancel(); fastProbeTask = nil; reconnectTask?.cancel(); reconnectTask = nil; receiveLoop?.cancel(); receiveLoop = nil; let prev = task; task = nil; taskDelegate = nil; Self.cancelSocketInBackground(prev); activeRequest = nil; wantedTargets = []; subscribedTargets = []; targetsBox.set([]); if clearImages { images.removeAll(); states.removeAll() }; connectionState = "disconnected" }
    private func openSocket(request: URLRequest, targets: [String], maxDim: Int, maxFps: Double) {
        connectTimer?.cancel(); connectTimer = nil; heartbeatLoop?.cancel(); heartbeatLoop = nil; fastProbeTask?.cancel(); fastProbeTask = nil; reconnectTask?.cancel(); reconnectTask = nil; receiveLoop?.cancel(); receiveLoop = nil; let prev = task; task = nil; taskDelegate = nil; Self.cancelSocketInBackground(prev); connGen += 1; let gen = connGen; jpegCoalescer.reset(generation: gen); wsOpen = false; lastAliveAt = Date(); subscribedTargets = targets; targetsBox.set(targets); if connectionState != "reconnecting" { connectionState = "connecting" }; let ws = hubWebSocketSession.webSocketTask(with: request); ws.maximumMessageSize = 16 * 1024 * 1024
        let del = HubWebSocketTaskDelegate(
            onOpen: { [weak self] in
                Task { @MainActor [weak self] in
                    guard let self, self.connGen == gen, self.task === ws else { return }
                    self.wsOpen = true; self.lastAliveAt = Date(); self.connectionState = "connected"; self.connectTimer?.cancel(); self.connectTimer = nil
                }
            }
        )
        ws.delegate = del; taskDelegate = del; task = ws; ws.resume(); if isPaused { sendJSON(["type": "pause"], over: ws) } else { sendSubscribe(targets: targets, maxDim: maxDim, maxFps: maxFps, over: ws) }; let connectTimeoutNs = UInt64(DesktopSessionTiming.wsConnectTimeoutMs) * 1_000_000
        connectTimer = Task { [weak self] in
            try? await Task.sleep(nanoseconds: connectTimeoutNs); guard let self, !Task.isCancelled, self.connGen == gen, self.task === ws, !self.wsOpen else { return }; self.handleSocketLost(ws: ws, gen: gen)
        }
        let pingIntervalNs = UInt64(DesktopSessionTiming.pingIntervalMs) * 1_000_000; let pongTimeoutSec = Double(DesktopSessionTiming.pongTimeoutMs) / 1000.0
        heartbeatLoop = Task { [weak self] in
            while !Task.isCancelled {
                try? await Task.sleep(nanoseconds: pingIntervalNs); guard let self, !Task.isCancelled, self.connGen == gen, self.task === ws else { break }; if self.isPaused { self.lastAliveAt = Date(); continue }; if Date().timeIntervalSince(self.lastAliveAt) >= pongTimeoutSec { self.handleSocketLost(ws: ws, gen: gen); break }
                ws.sendPing { [weak self] err in
                    guard err == nil else { return }
                    Task { @MainActor [weak self] in
                        guard let self, self.connGen == gen, self.task === ws else { return }; self.lastAliveAt = Date(); if !self.wsOpen { self.wsOpen = true; self.connectionState = "connected" }
                    }
                }
            }
        }
        let coalescer = jpegCoalescer
        receiveLoop = Task.detached(priority: .userInitiated) { [weak self, ws, targetsBox, coalescer] in await self?.readLoop(ws: ws, gen: gen, targetsBox: targetsBox, coalescer: coalescer) }
    }
    private func sendSubscribe(targets: [String], maxDim: Int, maxFps: Double, over wsOverride: URLSessionWebSocketTask? = nil) { sendJSON(["type": "subscribe", "targets": targets, "maxDim": maxDim, "maxFps": maxFps], over: wsOverride) }
    private func sendJSON(_ obj: [String: Any], over wsOverride: URLSessionWebSocketTask? = nil) {
        guard let ws = wsOverride ?? task, let data = try? JSONSerialization.data(withJSONObject: obj), let text = String(data: data, encoding: .utf8)
        else { return }
        ws.send(.string(text)) { _ in }
    }
    private enum GridTextEvent: Sendable {
        case subscribed([String])
        case targetState(target: String, state: String)
        case permissionDenied
        case pong
        case none
    }
    private nonisolated static func parseTextEvent(_ text: String) -> GridTextEvent {
        guard let data = text.data(using: .utf8),
              let json = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
              let type = json["type"] as? String else { return .none }
        if type == "subscribed", let list = json["targets"] as? [String] { return .subscribed(list) }
        if type == "target_state", let target = json["target"] as? String, let st = json["state"] as? String { return .targetState(target: target, state: st) }
        if type == "error", let code = json["code"] as? String, code == "screen_recording_denied" { return .permissionDenied }
        if type == "pong" { return .pong }
        return .none
    }
    private nonisolated func readLoop(ws: URLSessionWebSocketTask, gen: Int, targetsBox: GridSubscribedTargetsBox, coalescer: GridPerTargetJPEGCoalescer) async {
        while !Task.isCancelled {
            do {
                let message = try await ws.receive(); if Task.isCancelled { break }
                switch message {
                case .string(let text):
                    let event = Self.parseTextEvent(text)
                    await MainActor.run { [weak self] in
                        guard let self, self.connGen == gen, self.task === ws else { return }; self.wsOpen = true; self.lastAliveAt = Date(); self.connectionState = "connected"; self.connectTimer?.cancel(); self.connectTimer = nil; self.reconnectAttempt = 0; self.applyTextEvent(event)
                    }
                case .data(let data):
                    guard data.count > 7, data[data.startIndex] == 0x10 else { continue }; let idx = Int(data[data.startIndex + 1]); guard let target = targetsBox.target(at: idx) else { continue }; let payload = data[(data.startIndex + 7)..<data.endIndex]
                    coalescer.enqueue(target: target, data: payload, gen: gen) { [weak self] decodedTarget, img, decodedGen in
                        Task { @MainActor [weak self] in
                            guard let self, self.connGen == decodedGen, self.task === ws else { return }; self.wsOpen = true; self.lastAliveAt = Date(); self.connectionState = "connected"; self.connectTimer?.cancel(); self.connectTimer = nil; self.reconnectAttempt = 0; self.states[decodedTarget] = "live"; self.images[decodedTarget] = img
                        }
                    }
                @unknown default:
                    break
                }
            } catch { break }
        }
        guard !Task.isCancelled else { return }
        await MainActor.run { [weak self] in
            guard let self, self.connGen == gen, self.task === ws else { return }; self.handleSocketLost(ws: ws, gen: gen)
        }
    }
    private func handleSocketLost(ws: URLSessionWebSocketTask, gen: Int, immediate: Bool = false) {
        guard connGen == gen, task === ws else { return }; connectTimer?.cancel(); connectTimer = nil; heartbeatLoop?.cancel(); heartbeatLoop = nil; fastProbeTask?.cancel(); fastProbeTask = nil; task = nil; taskDelegate = nil; Self.cancelSocketInBackground(ws); wsOpen = false; connectionState = "reconnecting"; let fallbackState = reconnectAttempt >= 6 ? "offline" : "reconnecting"
        for t in wantedTargets {
            let cur = states[t] ?? ""; if cur != "frozen" && cur != "stopped" && cur != "permission_denied" { states[t] = fallbackState }
        }
        scheduleReconnect(expectedGen: gen, immediate: immediate)
    }
    private func scheduleReconnect(expectedGen: Int, immediate: Bool = false) {
        guard connGen == expectedGen, !isPaused, activeRequest != nil, !wantedTargets.isEmpty
        else { return }
        reconnectTask?.cancel()
        if immediate, let req = activeRequest {
            reconnectAttempt = 0
            openSocket(request: req, targets: wantedTargets, maxDim: wantedMaxDim, maxFps: wantedMaxFps)
            return
        }
        let delayMs = DesktopSessionTiming.backoffDelayMs(attempt: reconnectAttempt); reconnectAttempt += 1; let delayNs = UInt64(delayMs) * 1_000_000
        reconnectTask = Task { [weak self] in
            try? await Task.sleep(nanoseconds: delayNs)
            guard let self, !Task.isCancelled, self.connGen == expectedGen, !self.isPaused, let req = self.activeRequest, !self.wantedTargets.isEmpty
            else { return }
            self.openSocket(request: req, targets: self.wantedTargets, maxDim: self.wantedMaxDim, maxFps: self.wantedMaxFps)
        }
    }
    private func applyTextEvent(_ event: GridTextEvent) {
        switch event {
        case .subscribed(let list):
            subscribedTargets = list; targetsBox.set(list)
        case .targetState(let target, let st):
            states[target] = st
        case .permissionDenied:
            for t in subscribedTargets { states[t] = "permission_denied" }
        case .pong:
            lastAliveAt = Date()
        case .none:
            break
        }
    }
}
