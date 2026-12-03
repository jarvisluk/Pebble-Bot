import Foundation
import Observation

private final class GridSubscribedTargetsBox: @unchecked Sendable {
    private let lock = NSLock()
    private var targets: [String] = []

    func set(_ next: [String]) {
        lock.lock()
        targets = next
        lock.unlock()
    }

    func target(at index: Int) -> String? {
        lock.lock()
        defer { lock.unlock() }
        guard index >= 0, index < targets.count else { return nil }
        return targets[index]
    }
}

@MainActor
@Observable
final class DesktopGridClient {
    var images: [String: PlatformImage] = [:]
    var states: [String: String] = [:]
    var connectionState: String = "disconnected"

    @ObservationIgnored private var task: URLSessionWebSocketTask?
    @ObservationIgnored private var taskDelegate: HubWebSocketTaskDelegate?
    @ObservationIgnored private var receiveLoop: Task<Void, Never>?
    @ObservationIgnored private var connectTimer: Task<Void, Never>?
    @ObservationIgnored private var heartbeatLoop: Task<Void, Never>?
    @ObservationIgnored private var reconnectTask: Task<Void, Never>?
    @ObservationIgnored private var connGen: Int = 0
    @ObservationIgnored private var reconnectAttempt: Int = 0
    @ObservationIgnored private var activeRequest: URLRequest?
    @ObservationIgnored private var wantedTargets: [String] = []
    @ObservationIgnored private var wantedMaxDim: Int = 640
    @ObservationIgnored private var wantedMaxFps: Double = 2.0
    @ObservationIgnored private var subscribedTargets: [String] = []
    @ObservationIgnored private let targetsBox = GridSubscribedTargetsBox()
    @ObservationIgnored private var isPaused = false
    @ObservationIgnored private var wsOpen = false
    @ObservationIgnored private var lastAliveAt: Date = Date()

    func connect(request: URLRequest, targets: [String], maxDim: Int = 640, maxFps: Double = 2.0) {
        disconnect()
        guard !targets.isEmpty else { return }
        activeRequest = request
        wantedTargets = targets
        wantedMaxDim = maxDim
        wantedMaxFps = maxFps
        subscribedTargets = targets
        targetsBox.set(targets)
        isPaused = false
        reconnectAttempt = 0
        for t in targets {
            states[t] = "connecting"
        }
        connectionState = "connecting"

        openSocket(request: request, targets: targets, maxDim: maxDim, maxFps: maxFps)
    }

    func setPaused(_ paused: Bool) {
        guard isPaused != paused else { return }
        isPaused = paused
        if paused {
            reconnectTask?.cancel()
            reconnectTask = nil
            sendJSON(["type": "pause"])
        } else if task != nil {
            lastAliveAt = Date()
            sendJSON(["type": "resume"])
        } else if let req = activeRequest, !wantedTargets.isEmpty {
            reconnectAttempt = 0
            openSocket(request: req, targets: wantedTargets, maxDim: wantedMaxDim, maxFps: wantedMaxFps)
        }
    }

    func disconnect() {
        connGen += 1
        reconnectAttempt = 0
        wsOpen = false
        connectTimer?.cancel()
        connectTimer = nil
        heartbeatLoop?.cancel()
        heartbeatLoop = nil
        reconnectTask?.cancel()
        reconnectTask = nil
        receiveLoop?.cancel()
        receiveLoop = nil
        task?.cancel(with: .goingAway, reason: nil)
        task = nil
        taskDelegate = nil
        activeRequest = nil
        wantedTargets = []
        subscribedTargets = []
        targetsBox.set([])
        images.removeAll()
        states.removeAll()
        connectionState = "disconnected"
    }

    private func openSocket(request: URLRequest, targets: [String], maxDim: Int, maxFps: Double) {
        connectTimer?.cancel()
        connectTimer = nil
        heartbeatLoop?.cancel()
        heartbeatLoop = nil
        reconnectTask?.cancel()
        reconnectTask = nil
        receiveLoop?.cancel()
        receiveLoop = nil
        task?.cancel(with: .goingAway, reason: nil)
        task = nil
        taskDelegate = nil

        connGen += 1
        let gen = connGen
        wsOpen = false
        lastAliveAt = Date()
        subscribedTargets = targets
        targetsBox.set(targets)
        if connectionState != "reconnecting" {
            connectionState = "connecting"
        }

        let ws = hubWebSocketSession.webSocketTask(with: request)
        let del = HubWebSocketTaskDelegate(
            onOpen: { [weak self] in
                Task { @MainActor [weak self] in
                    guard let self, self.connGen == gen, self.task === ws else { return }
                    self.wsOpen = true
                    self.lastAliveAt = Date()
                    self.connectionState = "connected"
                    self.connectTimer?.cancel()
                    self.connectTimer = nil
                }
            }
        )
        ws.delegate = del
        taskDelegate = del
        task = ws
        ws.resume()

        if isPaused {
            sendJSON(["type": "pause"], over: ws)
        } else {
            sendSubscribe(targets: targets, maxDim: maxDim, maxFps: maxFps, over: ws)
        }

        // 5s WS handshake connect timeout.
        let connectTimeoutNs = UInt64(DesktopSessionTiming.wsConnectTimeoutMs) * 1_000_000
        connectTimer = Task { [weak self] in
            try? await Task.sleep(nanoseconds: connectTimeoutNs)
            guard let self, !Task.isCancelled, self.connGen == gen, self.task === ws, !self.wsOpen else { return }
            self.handleSocketLost(ws: ws, gen: gen)
        }

        // 5s ping / 15s liveness watchdog.
        let pingIntervalNs = UInt64(DesktopSessionTiming.pingIntervalMs) * 1_000_000
        let pongTimeoutSec = Double(DesktopSessionTiming.pongTimeoutMs) / 1000.0
        heartbeatLoop = Task { [weak self] in
            while !Task.isCancelled {
                try? await Task.sleep(nanoseconds: pingIntervalNs)
                guard let self, !Task.isCancelled, self.connGen == gen, self.task === ws else { break }
                if self.isPaused {
                    self.lastAliveAt = Date()
                    continue
                }
                if Date().timeIntervalSince(self.lastAliveAt) >= pongTimeoutSec {
                    self.handleSocketLost(ws: ws, gen: gen)
                    break
                }
                ws.sendPing { [weak self] err in
                    guard err == nil else { return }
                    Task { @MainActor [weak self] in
                        guard let self, self.connGen == gen, self.task === ws else { return }
                        self.lastAliveAt = Date()
                        if !self.wsOpen {
                            self.wsOpen = true
                            self.connectionState = "connected"
                        }
                    }
                }
            }
        }

        receiveLoop = Task.detached(priority: .userInitiated) { [weak self, ws, targetsBox] in
            await self?.readLoop(ws: ws, gen: gen, targetsBox: targetsBox)
        }
    }

    private func sendSubscribe(
        targets: [String],
        maxDim: Int,
        maxFps: Double,
        over wsOverride: URLSessionWebSocketTask? = nil
    ) {
        sendJSON(
            [
                "type": "subscribe",
                "targets": targets,
                "maxDim": maxDim,
                "maxFps": maxFps,
            ],
            over: wsOverride
        )
    }

    private func sendJSON(_ obj: [String: Any], over wsOverride: URLSessionWebSocketTask? = nil) {
        guard let ws = wsOverride ?? task,
              let data = try? JSONSerialization.data(withJSONObject: obj),
              let text = String(data: data, encoding: .utf8)
        else { return }
        ws.send(.string(text)) { _ in }
    }

    private nonisolated func readLoop(
        ws: URLSessionWebSocketTask,
        gen: Int,
        targetsBox: GridSubscribedTargetsBox
    ) async {
        while !Task.isCancelled {
            do {
                let message = try await ws.receive()
                if Task.isCancelled { break }
                switch message {
                case .string(let text):
                    await MainActor.run { [weak self] in
                        guard let self, self.connGen == gen, self.task === ws else { return }
                        self.wsOpen = true
                        self.lastAliveAt = Date()
                        self.connectionState = "connected"
                        self.connectTimer?.cancel()
                        self.connectTimer = nil
                        self.reconnectAttempt = 0
                        self.handleText(text)
                    }
                case .data(let data):
                    guard data.count > 7, data[data.startIndex] == 0x10 else { continue }
                    let idx = Int(data[data.startIndex + 1])
                    guard let target = targetsBox.target(at: idx) else { continue }
                    let payload = Data(data[(data.startIndex + 7)..<data.endIndex])
                    guard let img = PlatformImage(data: payload) else { continue }
                    if Task.isCancelled { break }
                    await MainActor.run { [weak self] in
                        guard let self, self.connGen == gen, self.task === ws else { return }
                        self.wsOpen = true
                        self.lastAliveAt = Date()
                        self.connectionState = "connected"
                        self.connectTimer?.cancel()
                        self.connectTimer = nil
                        self.reconnectAttempt = 0
                        self.states[target] = "live"
                        self.images[target] = img
                    }
                @unknown default:
                    break
                }
            } catch {
                break
            }
        }
        guard !Task.isCancelled else { return }
        await MainActor.run { [weak self] in
            guard let self, self.connGen == gen, self.task === ws else { return }
            self.handleSocketLost(ws: ws, gen: gen)
        }
    }

    private func handleSocketLost(ws: URLSessionWebSocketTask, gen: Int) {
        guard connGen == gen, task === ws else { return }
        connectTimer?.cancel()
        connectTimer = nil
        heartbeatLoop?.cancel()
        heartbeatLoop = nil
        ws.cancel(with: .goingAway, reason: nil)
        task = nil
        taskDelegate = nil
        wsOpen = false
        connectionState = "reconnecting"

        let fallbackState = reconnectAttempt >= 2 ? "offline" : "connecting"
        for t in wantedTargets {
            let cur = states[t] ?? ""
            if cur != "frozen" && cur != "stopped" && cur != "permission_denied" {
                states[t] = fallbackState
            }
        }
        scheduleReconnect(expectedGen: gen)
    }

    private func scheduleReconnect(expectedGen: Int) {
        guard connGen == expectedGen,
              !isPaused,
              activeRequest != nil,
              !wantedTargets.isEmpty
        else { return }
        reconnectTask?.cancel()
        let delayMs = DesktopSessionTiming.backoffDelayMs(attempt: reconnectAttempt)
        reconnectAttempt += 1
        let delayNs = UInt64(delayMs) * 1_000_000
        reconnectTask = Task { [weak self] in
            try? await Task.sleep(nanoseconds: delayNs)
            guard let self,
                  !Task.isCancelled,
                  self.connGen == expectedGen,
                  !self.isPaused,
                  let req = self.activeRequest,
                  !self.wantedTargets.isEmpty
            else { return }
            self.openSocket(
                request: req,
                targets: self.wantedTargets,
                maxDim: self.wantedMaxDim,
                maxFps: self.wantedMaxFps
            )
        }
    }

    private func handleText(_ text: String) {
        guard let data = text.data(using: .utf8),
              let json = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
              let type = json["type"] as? String
        else { return }
        if type == "subscribed", let list = json["targets"] as? [String] {
            subscribedTargets = list
            targetsBox.set(list)
        } else if type == "target_state",
                  let target = json["target"] as? String,
                  let st = json["state"] as? String
        {
            states[target] = st
        } else if type == "error",
                  let code = json["code"] as? String,
                  code == "screen_recording_denied"
        {
            for t in subscribedTargets {
                states[t] = "permission_denied"
            }
        } else if type == "pong" {
            lastAliveAt = Date()
        }
    }
}
