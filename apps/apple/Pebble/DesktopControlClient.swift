import Foundation; import Observation; import QuartzCore
struct DesktopDisplayMetrics: Equatable, Sendable {
    var logicalX: Double = 0; var logicalY: Double = 0; var logicalWidth: Double = 0; var logicalHeight: Double = 0; var pixelWidth: Double = 0; var pixelHeight: Double = 0; var isValid: Bool { logicalWidth > 0 && logicalHeight > 0 }
}
struct DesktopPermissionsState: Equatable, Sendable { var screenRecording: String = ""; var accessibility: String = "" }
enum DesktopPointerButtonMask {
    static let left: Int = 1 << 0
    static let right: Int = 1 << 1
    static let middle: Int = 1 << 2
    static let back: Int = 1 << 3
    static let forward: Int = 1 << 4

    static func bit(for buttonName: String) -> Int {
        switch buttonName.lowercased() {
        case "left": return left
        case "right": return right
        case "middle": return middle
        case "back": return back
        case "forward": return forward
        default: return 0
        }
    }

    static func bitmask(for heldButtons: Set<String>) -> Int {
        var mask = 0
        for btn in heldButtons {
            mask |= bit(for: btn)
        }
        return mask
    }

    static func extractButtons(from event: [String: Any]) -> Int? {
        if let num = event["buttons"] as? NSNumber {
            return num.intValue
        }
        return event["buttons"] as? Int
    }
}
struct DesktopAdaptiveMoveCoalescer {
    let hoverInterval: TimeInterval
    let dragInterval: TimeInterval
    private(set) var lastSentAt: TimeInterval = -1000
    private(set) var lastSentButtons: Int? = nil
    private(set) var pending: [String: Any]? = nil
    private(set) var pendingButtons: Int? = nil

    init(hoverInterval: TimeInterval = 0.016, dragInterval: TimeInterval = 0.008) {
        self.hoverInterval = hoverInterval
        self.dragInterval = dragInterval
    }

    func interval(for buttons: Int?) -> TimeInterval {
        ((buttons ?? 0) != 0) ? dragInterval : hoverInterval
    }

    mutating func reset() {
        pending = nil
        pendingButtons = nil
        lastSentAt = -1000
        lastSentButtons = nil
    }

    mutating func clearPending() {
        pending = nil
        pendingButtons = nil
    }

    mutating func recordSent(buttons: Int?, now: TimeInterval) {
        pending = nil
        pendingButtons = nil
        lastSentAt = now
        lastSentButtons = buttons
    }

    mutating func enqueue(_ payload: [String: Any], now: TimeInterval) -> [String: Any]? {
        let curButtons = DesktopPointerButtonMask.extractButtons(from: payload)
        let buttonTransitioned = (curButtons != nil && lastSentButtons != nil && curButtons != lastSentButtons)
            || (curButtons != nil && pendingButtons != nil && curButtons != pendingButtons)
        let minInterval = interval(for: curButtons)
        if buttonTransitioned || (now - lastSentAt >= minInterval && pending == nil) {
            pending = nil
            pendingButtons = nil
            lastSentAt = now
            lastSentButtons = curButtons
            return payload
        }
        if (payload["relative"] as? Bool) == true,
           let prev = pending,
           (prev["relative"] as? Bool) == true {
            var merged = payload
            let prevDx = (prev["dx"] as? NSNumber)?.doubleValue ?? 0
            let prevDy = (prev["dy"] as? NSNumber)?.doubleValue ?? 0
            let curDx = (payload["dx"] as? NSNumber)?.doubleValue ?? 0
            let curDy = (payload["dy"] as? NSNumber)?.doubleValue ?? 0
            merged["dx"] = prevDx + curDx
            merged["dy"] = prevDy + curDy
            pending = merged
            pendingButtons = curButtons
        } else {
            pending = payload
            pendingButtons = curButtons
        }
        return nil
    }

    mutating func flush(now: TimeInterval) -> [String: Any]? {
        guard let item = pending else { return nil }
        let buttons = pendingButtons
        pending = nil
        pendingButtons = nil
        lastSentAt = now
        lastSentButtons = buttons
        return item
    }

    func nextFlushDelay(now: TimeInterval) -> TimeInterval {
        let activeInterval = interval(for: pendingButtons)
        return max(0.001, activeInterval - (now - lastSentAt))
    }
}
@MainActor @Observable
final class DesktopControlClient {
    static let coalescedMarkerKey = "_pebbleCoalesced"
    var connected: Bool = false; var canonicalTarget: String = ""; var platform: String = ""; var targetState: String = ""; var targetStateCode: String = ""; var targetStateError: String = ""; var targetStateSeq: Int = 0; var displayMetrics: DesktopDisplayMetrics? = nil; var inputEnabled: Bool = true; var selfControl: Bool = false; var viewOnly: Bool = false; var rttMs: Int? = nil; var permissions = DesktopPermissionsState(); var screenState: ScreenState? = nil; var accessibilityDenied: Bool = false; var screenRecordingDenied: Bool = false; var lastInputErrorCode: String = ""; var lastInputErrorMessage: String = ""; var lastInputErrorOwnerName: String = ""; var lastInputErrorSeq: Int = 0; var inputResetSeq: Int = 0; var lastAckEditable: Bool = false; var lastAckEditableSeq: Int = 0; var lastClipboardText: String = ""; var lastClipboardMime: String = "text/plain"; var lastClipboardImageBase64: String = ""; var lastClipboardSeq: Int = 0; var displays: [DesktopStageDisplayInfo] = []; var activeDisplayId: String = ""; var remoteCursorShape: DesktopStageCursorShape = .default; var curtainEnabled: Bool = false; var lockOnDisconnect: Bool = false
    @ObservationIgnored private var task: URLSessionWebSocketTask?
    @ObservationIgnored private var taskDelegate: HubWebSocketTaskDelegate?
    @ObservationIgnored private var receiveLoop: Task<Void, Never>?
    @ObservationIgnored private var connectTimer: Task<Void, Never>?
    @ObservationIgnored private var heartbeatLoop: Task<Void, Never>?
    @ObservationIgnored private var fastProbeTask: Task<Void, Never>?
    @ObservationIgnored private var reconnectTask: Task<Void, Never>?
    @ObservationIgnored private var moveFlushTask: Task<Void, Never>?
    @ObservationIgnored private var isSoftPaused: Bool = false
    @ObservationIgnored private var generation: Int = 0
    @ObservationIgnored private var activeRequest: URLRequest?
    @ObservationIgnored private var activeTarget: String = ""; @ObservationIgnored private var reconnectAttempt: Int = 0
    @ObservationIgnored private var connectedSince: Date?
    @ObservationIgnored private var lastAliveAt: Date = Date(); @ObservationIgnored private var lastPingSentAtMs: Int64 = 0; @ObservationIgnored private var nextInputId: Int = 1; @ObservationIgnored private var pendingInputSentAt: [Int: (CFAbsoluteTime, String)] = [:]; @ObservationIgnored private var lastInputRTTLogAt: CFAbsoluteTime = 0
    @ObservationIgnored private var moveCoalescer = DesktopAdaptiveMoveCoalescer(hoverInterval: 0.016, dragInterval: 0.008)
    @ObservationIgnored private var needsReleaseAllOnReconnect: Bool = false
    @ObservationIgnored private var moveSuppressedByError: Bool = false
    @ObservationIgnored private var moveBackoffUntil: TimeInterval = 0
    @ObservationIgnored private static let inputOverloadBackoffSec: TimeInterval = 0.25
    @ObservationIgnored private static let blockingInputErrorCodes: Set<String> = ["input_overloaded", "control_held", "target_offline", "input_disabled", "accessibility_denied"]
    @ObservationIgnored var onSendControlJSONForTesting: (([String: Any]) -> Void)?; var isRunningForTarget: String { activeTarget }
    private var canSendControl: Bool { connected && (task != nil || onSendControlJSONForTesting != nil) }
    func connect(request: URLRequest, target: String) {
        if activeTarget == target, activeRequest?.url == request.url, activeRequest?.value(forHTTPHeaderField: "Authorization") == request.value(forHTTPHeaderField: "Authorization"), (task != nil || reconnectTask != nil) { return }; disconnect(); activeRequest = request; activeTarget = target; reconnectAttempt = 0; openSocket(request: request)
    }
    func disconnect() {
        generation += 1; isSoftPaused = false; activeRequest = nil; activeTarget = ""; reconnectAttempt = 0; connectedSince = nil; lastPingSentAtMs = 0; pendingInputSentAt.removeAll(); needsReleaseAllOnReconnect = false; moveSuppressedByError = false; moveBackoffUntil = 0; cancelActiveSocketAndTimers(); if connected { connected = false }; canonicalTarget = ""; platform = ""; targetState = ""; targetStateCode = ""; targetStateError = ""; displayMetrics = nil; inputEnabled = true; selfControl = false; rttMs = nil; permissions = DesktopPermissionsState(); screenState = nil; accessibilityDenied = false; screenRecordingDenied = false; lastInputErrorCode = ""; lastInputErrorMessage = ""; lastInputErrorOwnerName = ""; lastAckEditable = false; displays = []; activeDisplayId = ""; remoteCursorShape = .default; curtainEnabled = false; lockOnDisconnect = false; lastClipboardMime = "text/plain"; lastClipboardImageBase64 = ""
    }
    func setSoftPaused(_ paused: Bool) {
        if paused {
            guard !isSoftPaused else { return }
            isSoftPaused = true
            fastProbeTask?.cancel()
            fastProbeTask = nil
            sendBlur()
            return
        }
        guard isSoftPaused else { return }
        isSoftPaused = false
        fastProbeTask?.cancel()
        fastProbeTask = nil
        if let ws = task, connected {
            let gen = generation
            let probeStart = Date()
            let ts = Int64(probeStart.timeIntervalSince1970 * 1000)
            lastPingSentAtMs = ts
            sendControlJSON(["type": "ping", "ts": ts], over: ws)
            let probeNs = UInt64(DesktopSessionTiming.fastProbeTimeoutMs) * 1_000_000
            fastProbeTask = Task { [weak self] in
                try? await Task.sleep(nanoseconds: probeNs)
                guard let self, !Task.isCancelled, self.generation == gen, self.task === ws, !self.isSoftPaused else { return }
                if self.lastAliveAt < probeStart {
                    self.handleSocketDrop(gen: gen, immediate: true)
                }
            }
        } else if task == nil, let req = activeRequest {
            reconnectAttempt = 0
            openSocket(request: req)
        }
    }
    func clearTransientInputError() {
        if !lastInputErrorCode.isEmpty { lastInputErrorCode = "" }; if !lastInputErrorMessage.isEmpty { lastInputErrorMessage = "" }; if !lastInputErrorOwnerName.isEmpty { lastInputErrorOwnerName = "" }
    }
    private func triggerLocalInputReset() {
        moveFlushTask?.cancel()
        moveFlushTask = nil
        moveCoalescer.reset()
        inputResetSeq += 1
    }
    private func handleBlockingInputError(code: String) {
        if code == "input_overloaded" {
            moveBackoffUntil = CACurrentMediaTime() + Self.inputOverloadBackoffSec
            triggerLocalInputReset()
        } else if Self.blockingInputErrorCodes.contains(code) {
            moveSuppressedByError = true
            triggerLocalInputReset()
        }
    }
    private func flushReconnectReleaseAllIfNeeded() {
        guard needsReleaseAllOnReconnect, canSendControl else { return }
        needsReleaseAllOnReconnect = false
        _ = sendReleaseAll()
    }
    func handleTransportDropped() {
        needsReleaseAllOnReconnect = true
        triggerLocalInputReset()
        if connected { connected = false }
    }
    func recordInputError(code: String, message: String, ownerName: String = "") {
        let cleanOwner = ownerName.trimmingCharacters(in: .whitespacesAndNewlines); if lastInputErrorCode != code || lastInputErrorMessage != message || lastInputErrorOwnerName != cleanOwner { lastInputErrorCode = code; lastInputErrorMessage = message; lastInputErrorOwnerName = cleanOwner; lastInputErrorSeq += 1 }
        if Self.blockingInputErrorCodes.contains(code) {
            handleBlockingInputError(code: code)
        }
    }
    @discardableResult func sendInput(_ rawEvent: [String: Any], alreadyCoalesced: Bool = false) -> Bool {
        guard canSendControl, inputEnabled, !selfControl, !viewOnly else { return false }
        let upstreamCoalesced = alreadyCoalesced || ((rawEvent[Self.coalescedMarkerKey] as? Bool) == true)
        let event = Self.normalizeV2Event(rawEvent)
        let kind = (event["kind"] as? String) ?? ""
        if kind == "move" {
            let now = CACurrentMediaTime()
            if moveSuppressedByError || now < moveBackoffUntil {
                moveFlushTask?.cancel(); moveFlushTask = nil
                moveCoalescer.clearPending()
                return false
            }
            if upstreamCoalesced {
                moveFlushTask?.cancel(); moveFlushTask = nil
                moveCoalescer.recordSent(buttons: DesktopPointerButtonMask.extractButtons(from: event), now: now)
                sendControlJSON(["type": "input", "id": 0, "event": event])
                return true
            }
            if let immediate = moveCoalescer.enqueue(event, now: now) {
                moveFlushTask?.cancel(); moveFlushTask = nil
                sendControlJSON(["type": "input", "id": 0, "event": immediate])
            } else {
                scheduleMoveFlush(now: now)
            }
            return true
        }
        if moveSuppressedByError, (kind == "down" || kind == "click" || kind == "right_click" || kind == "double_click" || kind == "keydown" || kind == "key") {
            moveSuppressedByError = false
        }
        if kind == "up", let pendingMove = moveCoalescer.flush(now: CACurrentMediaTime()) {
            moveFlushTask?.cancel(); moveFlushTask = nil
            sendControlJSON(["type": "input", "id": 0, "event": pendingMove])
        } else if event["nx"] != nil || event["ny"] != nil || event["x"] != nil || event["y"] != nil {
            moveCoalescer.clearPending(); moveFlushTask?.cancel(); moveFlushTask = nil
        }
        if kind == "down" || kind == "up" {
            moveCoalescer.reset()
        }
        let id = nextInputId; nextInputId += 1
        if pendingInputSentAt.count >= 64 { pendingInputSentAt.removeAll(keepingCapacity: true) }
        pendingInputSentAt[id] = (CFAbsoluteTimeGetCurrent(), kind)
        sendControlJSON(["type": "input", "id": id, "event": event]); return true
    }
    func sendBlur() {
        moveCoalescer.reset(); moveFlushTask?.cancel(); moveFlushTask = nil; guard canSendControl else { return }; sendControlJSON(["type": "blur"])
    }
    @discardableResult func sendClipboardGet() -> Bool {
        guard canSendControl else { return false }; let id = nextInputId; nextInputId += 1; sendControlJSON(["type": "clipboard_get", "id": id]); return true
    }
    @discardableResult func sendClipboardSet(_ text: String) -> Bool {
        guard canSendControl, inputEnabled, !selfControl, !viewOnly else { return false }; let id = nextInputId; nextInputId += 1; sendControlJSON(["type": "clipboard_set", "id": id, "mime": "text/plain", "text": text]); return true
    }
    @discardableResult func sendClipboardSetImage(pngBase64: String, mime: String = "image/png") -> Bool {
        guard canSendControl, inputEnabled, !selfControl, !viewOnly, !pngBase64.isEmpty else { return false }; let id = nextInputId; nextInputId += 1; sendControlJSON(["type": "clipboard_set", "id": id, "mime": mime, "imageBase64": pngBase64]); return true
    }
    @discardableResult func sendTypeText(_ text: String) -> Bool {
        guard canSendControl, inputEnabled, !selfControl, !viewOnly, !text.isEmpty else { return false }
        let id = nextInputId; nextInputId += 1
        sendControlJSON(["type": "type_text", "id": id, "text": text])
        return true
    }
    @discardableResult func sendReleaseAll() -> Bool {
        moveCoalescer.reset(); moveFlushTask?.cancel(); moveFlushTask = nil
        guard canSendControl else { return false }
        let id = nextInputId; nextInputId += 1
        sendControlJSON(["type": "release_all", "id": id])
        return true
    }
    @discardableResult func sendRefreshStream() -> Bool {
        guard canSendControl else { return false }
        let id = nextInputId; nextInputId += 1
        sendControlJSON(["type": "refresh_stream", "id": id])
        return true
    }
    @discardableResult func sendSwitchDisplay(_ displayId: String) -> Bool {
        let clean = displayId.trimmingCharacters(in: .whitespacesAndNewlines)
        guard connected, task != nil, !clean.isEmpty else { return false }
        let id = nextInputId; nextInputId += 1
        activeDisplayId = clean
        sendControlJSON(["type": "switch_display", "id": id, "displayId": clean])
        return true
    }
    @discardableResult func sendResizeDisplay(width: Int, height: Int, scale: Double) -> Bool {
        guard connected, task != nil, width > 0, height > 0 else { return false }
        let id = nextInputId; nextInputId += 1
        let clampedScale = scale.isFinite && scale > 0 ? scale : 1.0
        sendControlJSON(["type": "resize_display", "id": id, "width": width, "height": height, "scale": clampedScale])
        return true
    }
    @discardableResult func sendCurtain(enabled: Bool) -> Bool {
        guard connected, task != nil, inputEnabled, !selfControl else { return false }
        let id = nextInputId; nextInputId += 1
        curtainEnabled = enabled
        sendControlJSON(["type": "curtain", "id": id, "enabled": enabled])
        return true
    }
    @discardableResult func sendSessionOptions(lockOnDisconnect: Bool) -> Bool {
        guard connected, task != nil, inputEnabled, !selfControl else { return false }
        let id = nextInputId; nextInputId += 1
        self.lockOnDisconnect = lockOnDisconnect
        sendControlJSON(["type": "session_options", "id": id, "lockOnDisconnect": lockOnDisconnect])
        return true
    }
    @discardableResult func sendWakeUnlock() -> Bool {
        guard connected, task != nil else { return false }
        let id = nextInputId; nextInputId += 1
        sendControlJSON(["type": "wake_unlock", "id": id])
        return true
    }
    private static func cancelSocketInBackground(_ ws: URLSessionWebSocketTask?) {
        guard let ws else { return }
        DispatchQueue.global(qos: .utility).async { ws.cancel(with: .goingAway, reason: nil) }
    }
    private func cancelActiveSocketAndTimers() { connectTimer?.cancel(); connectTimer = nil; heartbeatLoop?.cancel(); heartbeatLoop = nil; fastProbeTask?.cancel(); fastProbeTask = nil; reconnectTask?.cancel(); reconnectTask = nil; receiveLoop?.cancel(); receiveLoop = nil; moveFlushTask?.cancel(); moveFlushTask = nil; moveCoalescer.reset(); let prev = task; task = nil; taskDelegate = nil; Self.cancelSocketInBackground(prev) }
    private func openSocket(request: URLRequest) {
        cancelActiveSocketAndTimers(); generation += 1; let gen = generation; lastAliveAt = Date(); connectedSince = nil; let ws = hubWebSocketSession.webSocketTask(with: request); ws.maximumMessageSize = 16 * 1024 * 1024
        let del = HubWebSocketTaskDelegate(
            onOpen: { [weak self] in
                Task { @MainActor [weak self] in
                    guard let self, self.generation == gen, self.task === ws else { return }
                    self.lastAliveAt = Date(); self.connectTimer?.cancel(); self.connectTimer = nil; if !self.connected { self.connected = true; self.connectedSince = Date() }; self.flushReconnectReleaseAllIfNeeded()
                }
            }
        )
        ws.delegate = del; taskDelegate = del; task = ws; ws.resume(); let isCellular = request.url?.query?.lowercased().contains("net=cellular") == true; let connectTimeoutMs = isCellular ? DesktopSessionTiming.wsConnectTimeoutCellularMs : DesktopSessionTiming.wsConnectTimeoutMs; let connectTimeoutNs = UInt64(connectTimeoutMs) * 1_000_000
        connectTimer = Task { [weak self] in
            try? await Task.sleep(nanoseconds: connectTimeoutNs); guard let self, !Task.isCancelled, self.generation == gen, !self.connected else { return }; self.handleSocketDrop(gen: gen)
        }
        let pingIntervalNs = UInt64(DesktopSessionTiming.pingIntervalMs) * 1_000_000; let pongTimeoutSec = Double(DesktopSessionTiming.pongTimeoutMs) / 1000.0; let stabilityResetSec = Double(DesktopSessionTiming.streamingResetMs) / 1000.0
        heartbeatLoop = Task { [weak self] in
            while !Task.isCancelled {
                try? await Task.sleep(nanoseconds: pingIntervalNs); guard let self, !Task.isCancelled, self.generation == gen, self.task === ws else { break }
                if self.isSoftPaused { self.lastAliveAt = Date(); continue }
                if self.connected {
                    if let since = self.connectedSince, Date().timeIntervalSince(since) >= stabilityResetSec { self.reconnectAttempt = 0 }; if Date().timeIntervalSince(self.lastAliveAt) >= pongTimeoutSec { self.handleSocketDrop(gen: gen); break }; let ts = Int64(Date().timeIntervalSince1970 * 1000); self.lastPingSentAtMs = ts; self.sendControlJSON(["type": "ping", "ts": ts], over: ws)
                }
            }
        }
        receiveLoop = Task.detached(priority: .userInitiated) { [weak self, ws] in await self?.runReceive(ws: ws, gen: gen) }
    }
    private struct ParsedControlJSON: @unchecked Sendable {
        let object: [String: Any]
    }
    private nonisolated func runReceive(ws: URLSessionWebSocketTask, gen: Int) async {
        while !Task.isCancelled {
            do {
                let message = try await ws.receive(); if Task.isCancelled { break }
                switch message {
                case .string(let text):
                    let parsed: ParsedControlJSON? = {
                        guard let data = text.data(using: .utf8),
                              let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any] else { return nil }
                        return ParsedControlJSON(object: obj)
                    }()
                    await MainActor.run { [weak self] in
                        guard let self, self.generation == gen, self.task === ws else { return }; self.lastAliveAt = Date(); if let parsed { self.handleParsedMessage(parsed.object, gen: gen) }
                    }
                case .data:
                    await MainActor.run { [weak self] in
                        guard let self, self.generation == gen, self.task === ws else { return }; self.lastAliveAt = Date()
                    }
                @unknown default:
                    break
                }
            } catch { break }
        }
        guard !Task.isCancelled else { return }
        await MainActor.run { [weak self] in
            guard let self, self.generation == gen, self.task === ws else { return }; self.handleSocketDrop(gen: gen)
        }
    }
    private func handleSocketDrop(gen: Int, immediate: Bool = false) {
        guard generation == gen else { return }; if let since = connectedSince, Date().timeIntervalSince(since) >= Double(DesktopSessionTiming.streamingResetMs) / 1000.0 { reconnectAttempt = 0 }; connectTimer?.cancel(); connectTimer = nil; heartbeatLoop?.cancel(); heartbeatLoop = nil; fastProbeTask?.cancel(); fastProbeTask = nil; let prev = task; task = nil; Self.cancelSocketInBackground(prev); connectedSince = nil; handleTransportDropped(); guard let req = activeRequest else { return }; ClientDiagnosticsLogger.shared.log("warn", category: "desktop", "control ws dropped", fields: ["target": activeTarget, "attempt": "\(reconnectAttempt)"]); if immediate { reconnectAttempt = 0; openSocket(request: req); return }; let delayMs = DesktopSessionTiming.backoffDelayMs(attempt: reconnectAttempt); reconnectAttempt += 1; let expectedGen = generation; reconnectTask?.cancel()
        reconnectTask = Task { [weak self] in
            try? await Task.sleep(nanoseconds: UInt64(delayMs) * 1_000_000); guard let self, !Task.isCancelled, self.generation == expectedGen, self.activeRequest != nil else { return }; self.openSocket(request: req)
        }
    }
    private func scheduleMoveFlush(now: TimeInterval = CACurrentMediaTime()) {
        guard moveFlushTask == nil else { return }; let waitSec = moveCoalescer.nextFlushDelay(now: now); let gen = generation
        moveFlushTask = Task { [weak self] in
            try? await Task.sleep(nanoseconds: UInt64(waitSec * 1_000_000_000)); guard let self, !Task.isCancelled, self.generation == gen else { return }; self.moveFlushTask = nil; let now = CACurrentMediaTime(); guard self.canSendControl, !self.moveSuppressedByError, now >= self.moveBackoffUntil, let move = self.moveCoalescer.flush(now: now) else { self.moveCoalescer.clearPending(); return }; self.sendControlJSON(["type": "input", "id": 0, "event": move])
        }
    }
    static func encodeControlJSON(_ obj: [String: Any]) -> String? {
        var out = ""
        out.reserveCapacity(192)
        if appendJSONObject(obj, to: &out, depth: 0) {
            return out
        }
        guard JSONSerialization.isValidJSONObject(obj),
              let data = try? JSONSerialization.data(withJSONObject: obj),
              let text = String(data: data, encoding: .utf8) else { return nil }
        return text
    }
    private static func appendJSONEscapedString(_ s: String, to out: inout String) {
        out.append("\"")
        var needsEscape = false
        for b in s.utf8 {
            if b == 0x22 || b == 0x5C || b < 0x20 { needsEscape = true; break }
        }
        if !needsEscape {
            out.append(s)
            out.append("\"")
            return
        }
        for sc in s.unicodeScalars {
            switch sc.value {
            case 0x22: out.append("\\\"")
            case 0x5C: out.append("\\\\")
            case 0x08: out.append("\\b")
            case 0x0C: out.append("\\f")
            case 0x0A: out.append("\\n")
            case 0x0D: out.append("\\r")
            case 0x09: out.append("\\t")
            case 0x00..<0x20:
                let hex = String(sc.value, radix: 16, uppercase: false)
                out.append("\\u")
                if hex.count < 4 { out.append(String(repeating: "0", count: 4 - hex.count)) }
                out.append(hex)
            default:
                out.unicodeScalars.append(sc)
            }
        }
        out.append("\"")
    }
    private static func appendJSONValue(_ val: Any, to out: inout String, depth: Int) -> Bool {
        switch val {
        case let s as String:
            appendJSONEscapedString(s, to: &out)
            return true
        case let b as Bool:
            out.append(b ? "true" : "false")
            return true
        case let i as Int:
            out.append(String(i))
            return true
        case let i64 as Int64:
            out.append(String(i64))
            return true
        case let d as Double:
            guard d.isFinite else { return false }
            out.append(String(d))
            return true
        case let f as Float:
            guard f.isFinite else { return false }
            out.append(String(f))
            return true
        case let dict as [String: Any]:
            guard depth < 3 else { return false }
            return appendJSONObject(dict, to: &out, depth: depth + 1)
        case is NSNull:
            out.append("null")
            return true
        default:
            return false
        }
    }
    private static func appendJSONObject(_ dict: [String: Any], to out: inout String, depth: Int) -> Bool {
        out.append("{")
        var first = true
        for (k, v) in dict {
            if !first { out.append(",") }
            first = false
            appendJSONEscapedString(k, to: &out)
            out.append(":")
            if !appendJSONValue(v, to: &out, depth: depth) { return false }
        }
        out.append("}")
        return true
    }
    private func sendControlJSON(_ obj: [String: Any], over wsOverride: URLSessionWebSocketTask? = nil) {
        if let hook = onSendControlJSONForTesting {
            hook(obj)
            return
        }
        guard let ws = wsOverride ?? task, let text = Self.encodeControlJSON(obj) else { return }; ws.send(.string(text)) { _ in }
    }
    private func handleParsedMessage(_ obj: [String: Any], gen: Int) {
        guard gen == generation else { return }
        if !connected { connected = true; connectedSince = Date(); connectTimer?.cancel(); connectTimer = nil }
        applyControlMessage(obj)
    }
    func applyControlMessage(_ obj: [String: Any]) {
        guard let type = obj["type"] as? String else { return }
        switch type {
        case "hello":
            moveSuppressedByError = false
            moveBackoffUntil = 0
            ClientDiagnosticsLogger.shared.log("info", category: "desktop", "control ws hello", fields: ["target": activeTarget, "targetState": (obj["targetState"] as? String) ?? "", "platform": (obj["platform"] as? String) ?? ""])
            if let ct = obj["canonicalTarget"] as? String, !ct.isEmpty, canonicalTarget != ct { canonicalTarget = ct }
            if let plat = obj["platform"] as? String, platform != plat { platform = plat }
            if let ts = obj["targetState"] as? String, !ts.isEmpty { applyTargetState(state: ts, code: "", error: "") }
            if let metricsObj = obj["displayMetrics"] as? [String: Any] { applyDisplayMetrics(metricsObj) }
            if let enabled = obj["inputEnabled"] as? Bool, inputEnabled != enabled { inputEnabled = enabled }
            if let sc = obj["selfControl"] as? Bool, selfControl != sc { selfControl = sc }
            if let permsObj = obj["permissions"] as? [String: Any] { applyPermissions(permsObj) }
            if let screenObj = obj["screen"] as? [String: Any], let decoded: ScreenState = decodeAny(screenObj), screenState != decoded { screenState = decoded }
            applyDisplays(from: obj)
            if let shape = obj["cursorShape"] as? String {
                let parsedShape = DesktopStageCursorShape.parse(shape)
                if remoteCursorShape != parsedShape { remoteCursorShape = parsedShape }
            }
            let screenObjForCurtain = obj["screen"] as? [String: Any]
            if let curtain = (obj["curtainActive"] as? Bool)
                ?? (screenObjForCurtain?["curtainActive"] as? Bool)
                ?? (obj["curtainEnabled"] as? Bool)
                ?? (obj["curtain"] as? Bool),
               curtainEnabled != curtain {
                curtainEnabled = curtain
            }
            if let lock = obj["lockOnDisconnect"] as? Bool, lockOnDisconnect != lock { lockOnDisconnect = lock }
            flushReconnectReleaseAllIfNeeded()
        case "display_metrics":
            applyDisplayMetrics(obj)
            applyDisplays(from: obj)
        case "displays_changed", "display_list":
            applyDisplays(from: obj)
        case "cursor_shape":
            let rawShape = (obj["shape"] as? String) ?? (obj["cursor"] as? String)
            let parsedShape = DesktopStageCursorShape.parse(rawShape)
            if remoteCursorShape != parsedShape { remoteCursorShape = parsedShape }
        case "curtain", "curtain_state":
            if let enabled = (obj["curtainActive"] as? Bool) ?? (obj["enabled"] as? Bool) ?? (obj["curtain"] as? Bool), curtainEnabled != enabled { curtainEnabled = enabled }
        case "session_options":
            if let lock = obj["lockOnDisconnect"] as? Bool, lockOnDisconnect != lock { lockOnDisconnect = lock }
        case "permissions":
            applyPermissions(obj)
        case "input_ack":
            let ok = (obj["ok"] as? Bool) ?? true
            if let ackId = (obj["id"] as? NSNumber)?.intValue, let sent = pendingInputSentAt.removeValue(forKey: ackId) {
                let now = CFAbsoluteTimeGetCurrent()
                let rttMs = max(0, Int((now - sent.0) * 1000))
                if rttMs >= 120 && (now - lastInputRTTLogAt) >= 2.0 {
                    lastInputRTTLogAt = now
                    ClientDiagnosticsLogger.shared.log("warn", category: "perf", "desktop_input_rtt \(sent.1) (\(rttMs)ms)", fields: ["target": activeTarget, "kind": sent.1, "rttMs": "\(rttMs)", "ok": ok ? "true" : "false"])
                }
            }
            if ok {
                moveSuppressedByError = false
                moveBackoffUntil = 0
                if accessibilityDenied { accessibilityDenied = false }; if !lastInputErrorCode.isEmpty || !lastInputErrorMessage.isEmpty || !lastInputErrorOwnerName.isEmpty { lastInputErrorCode = ""; lastInputErrorMessage = ""; lastInputErrorOwnerName = "" }; if let editable = obj["editable"] as? Bool { lastAckEditable = editable; lastAckEditableSeq += 1 }
            } else {
                let code = (obj["code"] as? String) ?? ""; let msg = (obj["error"] as? String) ?? ""; let owner = (obj["ownerClientName"] as? String) ?? ""; if code == "accessibility_denied" && !accessibilityDenied { accessibilityDenied = true }; if code == "input_disabled" && inputEnabled { inputEnabled = false }; recordInputError(code: code, message: msg, ownerName: owner)
            }
        case "clipboard_data":
            let ok = (obj["ok"] as? Bool) ?? true
            if !ok {
                let code = (obj["code"] as? String) ?? ""; let msg = (obj["error"] as? String) ?? ""; let owner = (obj["ownerClientName"] as? String) ?? ""; recordInputError(code: code, message: msg, ownerName: owner)
            } else {
                let mime = ((obj["mime"] as? String) ?? "text/plain").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
                if mime.hasPrefix("image/"), let imgB64 = obj["imageBase64"] as? String, !imgB64.isEmpty {
                    lastClipboardMime = mime
                    lastClipboardImageBase64 = imgB64
                    lastClipboardText = ""
                    lastClipboardSeq += 1
                } else if let text = obj["text"] as? String {
                    lastClipboardMime = "text/plain"
                    lastClipboardImageBase64 = ""
                    lastClipboardText = text
                    lastClipboardSeq += 1
                }
            }
        case "target_state":
            let state = (obj["state"] as? String) ?? ""; let code = (obj["code"] as? String) ?? ""; let err = (obj["error"] as? String) ?? ""; applyTargetState(state: state, code: code, error: err)
        case "screen_state":
            if let decoded: ScreenState = decodeAny(obj) { screenState = decoded }
            if let curtain = (obj["curtainActive"] as? Bool) ?? (obj["curtainEnabled"] as? Bool) { curtainEnabled = curtain }
        case "error":
            let code = (obj["code"] as? String) ?? ""; let msg = (obj["error"] as? String) ?? ""; let owner = (obj["ownerClientName"] as? String) ?? ""; if code == "screen_recording_denied" { screenRecordingDenied = true } else if code == "accessibility_denied" { accessibilityDenied = true } else if code == "input_disabled" { inputEnabled = false }; recordInputError(code: code, message: msg, ownerName: owner)
        case "pong":
            lastAliveAt = Date()
            let nowMs = Int64(Date().timeIntervalSince1970 * 1000)
            if let ts = (obj["ts"] as? NSNumber)?.int64Value, ts > 0 {
                rttMs = max(0, min(60_000, Int(nowMs - ts)))
            } else if lastPingSentAtMs > 0 {
                rttMs = max(0, min(60_000, Int(nowMs - lastPingSentAtMs)))
            }
        default:
            break
        }
    }
    private func applyDisplays(from obj: [String: Any]) {
        if let rawList = obj["displays"] {
            let parsed = DesktopStageDisplayInfo.parseList(from: rawList)
            if (!parsed.isEmpty || (rawList as? [Any])?.isEmpty == true), displays != parsed {
                displays = parsed
            }
        }
        if let active = obj["activeDisplayId"] as? String {
            if activeDisplayId != active { activeDisplayId = active }
        } else if let activeNum = obj["activeDisplayId"] as? NSNumber {
            let next = activeNum.stringValue
            if activeDisplayId != next { activeDisplayId = next }
        } else if activeDisplayId.isEmpty, let primary = displays.first(where: { $0.isPrimary }) ?? displays.first {
            activeDisplayId = primary.id
        }
    }
    private func applyDisplayMetrics(_ obj: [String: Any]) {
        let m = DesktopDisplayMetrics(logicalX: (obj["logicalX"] as? NSNumber)?.doubleValue ?? displayMetrics?.logicalX ?? 0, logicalY: (obj["logicalY"] as? NSNumber)?.doubleValue ?? displayMetrics?.logicalY ?? 0, logicalWidth: (obj["logicalWidth"] as? NSNumber)?.doubleValue ?? displayMetrics?.logicalWidth ?? 0, logicalHeight: (obj["logicalHeight"] as? NSNumber)?.doubleValue ?? displayMetrics?.logicalHeight ?? 0, pixelWidth: (obj["pixelWidth"] as? NSNumber)?.doubleValue ?? displayMetrics?.pixelWidth ?? 0, pixelHeight: (obj["pixelHeight"] as? NSNumber)?.doubleValue ?? displayMetrics?.pixelHeight ?? 0); if m.isValid, displayMetrics != m { displayMetrics = m }
    }
    private func applyPermissions(_ obj: [String: Any]) {
        let sr = (obj["screenRecording"] as? String) ?? permissions.screenRecording; let ax = (obj["accessibility"] as? String) ?? permissions.accessibility
        let nextPerms = DesktopPermissionsState(screenRecording: sr, accessibility: ax)
        if permissions != nextPerms { permissions = nextPerms }
        let nextSRDenied = (sr == "denied")
        if screenRecordingDenied != nextSRDenied { screenRecordingDenied = nextSRDenied }
        if ax == "denied" { if !accessibilityDenied { accessibilityDenied = true } } else if ax == "granted" { if accessibilityDenied { accessibilityDenied = false } }
    }
    private func applyTargetState(state: String, code: String, error: String) {
        if targetState != state { targetState = state }; if targetStateCode != code { targetStateCode = code }; if targetStateError != error { targetStateError = error }; targetStateSeq += 1; if state == "permission_denied" || code == "screen_recording_denied" { if !screenRecordingDenied { screenRecordingDenied = true } } else if state == "live" { moveSuppressedByError = false; moveBackoffUntil = 0; if screenRecordingDenied && permissions.screenRecording != "denied" { screenRecordingDenied = false } } else if state == "offline" { handleBlockingInputError(code: "target_offline") }
    }
    static func normalizeV2Event(_ raw: [String: Any]) -> [String: Any] {
        let kind = raw["kind"] as? String
        let needsKindMap = (kind == "scroll" || kind == "type")
        let hasCoalesced = raw[coalescedMarkerKey] != nil
        let hasDeltaX = raw["deltaX"] != nil
        let hasDeltaY = raw["deltaY"] != nil
        if !needsKindMap && !hasCoalesced && !hasDeltaX && !hasDeltaY {
            return raw
        }
        var ev = raw
        if hasCoalesced { ev.removeValue(forKey: coalescedMarkerKey) }
        if needsKindMap {
            ev["kind"] = (kind == "scroll") ? "wheel" : "text"
        }
        if hasDeltaX {
            if ev["dx"] == nil, let dx = ev["deltaX"] { ev["dx"] = dx }
            ev.removeValue(forKey: "deltaX")
        }
        if hasDeltaY {
            if ev["dy"] == nil, let dy = ev["deltaY"] { ev["dy"] = dy }
            ev.removeValue(forKey: "deltaY")
        }
        return ev
    }
}
struct DesktopRemoteFileItem: Identifiable, Equatable, Decodable, Sendable {
    var name: String
    var size: Int64?
    var modTime: String?
    var isDir: Bool?
    var id: String { name }
}
enum DesktopFileTransferClient {
    private struct FileListEnvelope: Decodable {
        var files: [DesktopRemoteFileItem]?
        var items: [DesktopRemoteFileItem]?
    }

    private static func makeURL(baseURL: String, path: String, queryItems: [URLQueryItem]) throws -> URL {
        guard !baseURL.isEmpty, var comps = URLComponents(string: baseURL) else {
            throw URLError(.badURL)
        }
        comps.path = path
        comps.queryItems = queryItems
        guard let url = comps.url else { throw URLError(.badURL) }
        return url
    }

    static func listFiles(baseURL: String, authToken: String, target: String) async throws -> [DesktopRemoteFileItem] {
        let url = try makeURL(baseURL: baseURL, path: "/api/desktop/v2/files/list", queryItems: [URLQueryItem(name: "target", value: target)])
        var req = URLRequest(url: url)
        req.httpMethod = "GET"
        req.timeoutInterval = 20
        APIClient.attachClientHeaders(&req)
        if !authToken.isEmpty { req.setValue("Bearer \(authToken)", forHTTPHeaderField: "Authorization") }
        let (data, resp) = try await URLSession.shared.data(for: req)
        if let http = resp as? HTTPURLResponse, !(200...299).contains(http.statusCode) {
            throw HubError(message: HTTPURLResponse.localizedString(forStatusCode: http.statusCode))
        }
        let decoder = JSONDecoder()
        if let env = try? decoder.decode(FileListEnvelope.self, from: data) {
            return env.files ?? env.items ?? []
        }
        if let direct = try? decoder.decode([DesktopRemoteFileItem].self, from: data) {
            return direct
        }
        return []
    }

    static func uploadFile(baseURL: String, authToken: String, target: String, fileURL: URL) async throws {
        let scoped = fileURL.startAccessingSecurityScopedResource()
        defer { if scoped { fileURL.stopAccessingSecurityScopedResource() } }
        let fileData = try Data(contentsOf: fileURL)
        let filename = fileURL.lastPathComponent.isEmpty ? "upload.bin" : fileURL.lastPathComponent
        let url = try makeURL(baseURL: baseURL, path: "/api/desktop/v2/files/upload", queryItems: [URLQueryItem(name: "target", value: target)])
        let boundary = "Boundary-\(UUID().uuidString)"
        var req = URLRequest(url: url)
        req.httpMethod = "POST"
        req.timeoutInterval = 120
        APIClient.attachClientHeaders(&req)
        if !authToken.isEmpty { req.setValue("Bearer \(authToken)", forHTTPHeaderField: "Authorization") }
        req.setValue("multipart/form-data; boundary=\(boundary)", forHTTPHeaderField: "Content-Type")
        var body = Data()
        let safeName = filename.replacingOccurrences(of: "\"", with: "_")
        body.append(Data("--\(boundary)\r\n".utf8))
        body.append(Data("Content-Disposition: form-data; name=\"file\"; filename=\"\(safeName)\"\r\n".utf8))
        body.append(Data("Content-Type: application/octet-stream\r\n\r\n".utf8))
        body.append(fileData)
        body.append(Data("\r\n--\(boundary)--\r\n".utf8))
        let (_, resp) = try await URLSession.shared.upload(for: req, from: body)
        if let http = resp as? HTTPURLResponse, !(200...299).contains(http.statusCode) {
            throw HubError(message: HTTPURLResponse.localizedString(forStatusCode: http.statusCode))
        }
    }

    static func downloadFileData(baseURL: String, authToken: String, target: String, name: String) async throws -> Data {
        let url = try makeURL(baseURL: baseURL, path: "/api/desktop/v2/files/download", queryItems: [
            URLQueryItem(name: "target", value: target),
            URLQueryItem(name: "name", value: name)
        ])
        var req = URLRequest(url: url)
        req.httpMethod = "GET"
        req.timeoutInterval = 120
        APIClient.attachClientHeaders(&req)
        if !authToken.isEmpty { req.setValue("Bearer \(authToken)", forHTTPHeaderField: "Authorization") }
        let (data, resp) = try await URLSession.shared.data(for: req)
        if let http = resp as? HTTPURLResponse, !(200...299).contains(http.statusCode) {
            throw HubError(message: HTTPURLResponse.localizedString(forStatusCode: http.statusCode))
        }
        return data
    }
}
extension HubStore {
    func makeDesktopV2AudioWSRequest(target: String) -> URLRequest? {
        guard !baseURL.isEmpty, var comps = URLComponents(string: baseURL) else { return nil }
        comps.scheme = (comps.scheme?.lowercased() == "https") ? "wss" : "ws"
        comps.path = "/api/desktop/v2/audio/ws"
        comps.queryItems = [URLQueryItem(name: "target", value: target)]
        guard let url = comps.url else { return nil }
        var req = URLRequest(url: url)
        APIClient.attachClientHeaders(&req)
        if !authToken.isEmpty { req.setValue("Bearer \(authToken)", forHTTPHeaderField: "Authorization") }
        return req
    }
}
