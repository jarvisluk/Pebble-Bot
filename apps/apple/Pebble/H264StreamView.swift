import Accelerate; import AVFoundation; import CoreMedia; import Foundation; import Observation; import os; import SwiftUI; import VideoToolbox
#if os(iOS)
import UIKit
#elseif os(macOS)
import AppKit
#endif
struct H264StreamMeta: Equatable, Sendable { var imageWidth: Double = 0; var imageHeight: Double = 0; var logicalX: Double = 0; var logicalY: Double = 0; var logicalWidth: Double = 1440; var logicalHeight: Double = 900; var fps: Int = 30; var codec: String = "h264"; var preset: String = ""; var bitrateKbps: Int = 0 }
private struct V2HeaderMetaKey: Equatable, Sendable {
    let width: UInt16; let height: UInt16; let logicalW: UInt16; let logicalH: UInt16; let logicalX: Int16; let logicalY: Int16; let codec: DesktopV2Codec; init(_ hdr: DesktopV2FrameHeader) { width = hdr.width; height = hdr.height; logicalW = hdr.logicalW; logicalH = hdr.logicalH; logicalX = hdr.logicalX; logicalY = hdr.logicalY; codec = hdr.codec }
}
private final class AtomicTimestamp: @unchecked Sendable {
    private let lock = NSLock(); private var value: Date; init(_ initial: Date = Date()) { value = initial }; func touch(_ date: Date = Date()) { lock.lock(); value = date; lock.unlock() }; func get() -> Date { lock.lock(); let v = value; lock.unlock(); return v }
}
private final class AtomicByteCounter: @unchecked Sendable {
    private let lock = NSLock(); private var total: Int64 = 0
    func add(_ count: Int) {
        guard count > 0 else { return }; lock.lock(); total += Int64(count); lock.unlock()
    }
    @discardableResult func drain() -> Int64 { lock.lock(); let v = total; total = 0; lock.unlock(); return v }; func reset() { _ = drain() }
}
private final class LatestStillJPEGCoalescer: @unchecked Sendable {
    private struct Item {
        let data: Data; let isV2: Bool; let isIdle: Bool; let gen: Int; let attemptId: Int
    }
    private let lock = NSLock(); private var pending: Item?; private var busy = false; private var activeGen = 0
    func reset(generation: Int) {
        lock.lock(); activeGen = generation; pending = nil; busy = false; lock.unlock()
    }
    func enqueue(data: Data, isV2: Bool, isIdle: Bool, gen: Int, attemptId: Int, onDecoded: @escaping @Sendable (PlatformImage?, Bool, Bool, Int, Int) -> Void) {
        lock.lock()
        guard activeGen == gen else { lock.unlock(); return }
        pending = Item(data: data, isV2: isV2, isIdle: isIdle, gen: gen, attemptId: attemptId)
        if busy { lock.unlock(); return }
        busy = true
        lock.unlock()
        Task.detached(priority: .userInitiated) { [weak self] in
            guard let self else { return }
            while true {
                self.lock.lock()
                guard self.activeGen == gen else { self.lock.unlock(); return }
                guard let item = self.pending else { self.busy = false; self.lock.unlock(); return }
                self.pending = nil
                self.lock.unlock()
                let img = decodePlatformImageSync(from: item.data)
                onDecoded(img, item.isV2, item.isIdle, item.gen, item.attemptId)
            }
        }
    }
}
struct DesktopMappedPoint: Sendable { var x: Double; var y: Double; var nx: Double; var ny: Double }; enum DesktopStreamOwner: Hashable, Sendable { case sidebar; case stage }
struct DesktopConnectTelemetrySnapshot: Equatable, Sendable {
    var traceId: String = ""
    var attemptId: Int = 0
    var target: String = ""
    var tier: String = ""
    var route: String = ""
    var transport: String = ""
    var wsOpen: Bool = false
    var wsOpenMs: Int = -1
    var videoReady: Bool = false
    var videoReadyCodec: String = ""
    var codecConfigReady: Bool = false
    var configMs: Int = -1
    var keyFrameMs: Int = -1
    var binaryPackets: Int = 0
    var keyFrames: Int = 0
    var droppedNonKey: Int = 0
    var formatDescNilDrops: Int = 0
    var layerNilDrops: Int = 0
    var keyframeRequestsSent: Int = 0
    var lastEpoch: UInt16 = 0
    var lastServerStage: String = ""
    var lastServerDetail: String = ""
    var lastServerWarning: String = ""
    var elapsedMs: Int = 0
}
private let desktopConnectOSLogger = os.Logger(subsystem: "com.pebble.desktop", category: "connect")
private final class DesktopConnectTrace: @unchecked Sendable {
    private let lock = NSLock()
    let traceId: String
    private var attemptId: Int
    let target: String
    let tier: String
    let preset: String
    let isV2: Bool
    let startedAt: CFAbsoluteTime
    private var wsOpen = false
    private var wsOpenMs = -1
    private var videoReady = false
    private var videoReadyCodec = ""
    private var codecConfigReady = false
    private var configMs = -1
    private var firstPacketLogged = false
    private var firstKeyframeLogged = false
    private var keyFrameMs = -1
    private var firstFrameLogged = false
    private var binaryPackets = 0
    private var keyFrames = 0
    private var droppedNonKey = 0
    private var formatDescNilDrops = 0
    private var layerNilDrops = 0
    private var keyframeRequestsSent = 0
    private var lastEpoch: UInt16 = 0
    private var lastServerStage = ""
    private var lastServerDetail = ""
    private var lastServerWarning = ""
    private var route = ""
    private var transport = ""

    init(traceId: String, attemptId: Int, target: String, tier: String, preset: String, isV2: Bool, startedAt: CFAbsoluteTime) {
        self.traceId = traceId
        self.attemptId = attemptId
        self.target = target
        self.tier = tier
        self.preset = preset
        self.isV2 = isV2
        self.startedAt = startedAt
    }

    func updateAttemptId(_ next: Int) {
        lock.lock()
        attemptId = next
        lock.unlock()
    }

    private func currentElapsedMs() -> Int {
        max(0, Int((CFAbsoluteTimeGetCurrent() - startedAt) * 1000))
    }

    private func emit(level: String, event: String, extra: [String: String]) {
        let elapsed = currentElapsedMs()
        lock.lock()
        let aid = attemptId
        lock.unlock()
        var fields: [String: String] = [:]
        fields.reserveCapacity(5 + extra.count)
        fields["traceId"] = traceId
        fields["attemptId"] = "\(aid)"
        fields["target"] = target
        fields["tier"] = tier
        fields["elapsedMs"] = "\(elapsed)"
        for (k, v) in extra { fields[k] = v }
        var summary = ""
        summary.reserveCapacity(fields.count * 24)
        for (idx, k) in fields.keys.sorted().enumerated() {
            if idx > 0 { summary.append(" ") }
            summary.append(k)
            summary.append("=")
            summary.append(fields[k] ?? "")
        }
        switch level {
        case "error":
            desktopConnectOSLogger.error("\(event, privacy: .public) \(summary, privacy: .public)")
        case "warn":
            desktopConnectOSLogger.warning("\(event, privacy: .public) \(summary, privacy: .public)")
        default:
            desktopConnectOSLogger.info("\(event, privacy: .public) \(summary, privacy: .public)")
        }
        // ClientDiagnosticsLogger is @MainActor-isolated; retain MainActor hop.
        Task { @MainActor in
            ClientDiagnosticsLogger.shared.log(level, category: "connect", event, fields: fields)
        }
    }

    func logConnectStart(host: String, port: String) {
        emit(level: "info", event: "connect_start", extra: [
            "host": host,
            "port": port,
            "preset": preset,
            "isV2": isV2 ? "true" : "false"
        ])
    }

    func markWSOpened() {
        let elapsed = currentElapsedMs()
        var shouldLog = false
        lock.lock()
        if !wsOpen {
            wsOpen = true
            wsOpenMs = elapsed
            shouldLog = true
        }
        lock.unlock()
        if shouldLog {
            emit(level: "info", event: "ws_opened", extra: ["wsOpenMs": "\(elapsed)"])
        }
    }

    func recordConnectStage(_ ev: DesktopConnectStageEvent) {
        lock.lock()
        if !ev.stage.isEmpty { lastServerStage = ev.stage }
        if !ev.detail.isEmpty { lastServerDetail = ev.detail }
        if !ev.warning.isEmpty { lastServerWarning = ev.warning }
        if !ev.route.isEmpty { route = ev.route }
        if !ev.transport.isEmpty { transport = ev.transport }
        lock.unlock()
        let lvl = !ev.errorCode.isEmpty ? "error" : (!ev.warning.isEmpty ? "warn" : "info")
        emit(level: lvl, event: "connect_stage", extra: [
            "stage": ev.stage,
            "route": ev.route,
            "transport": ev.transport,
            "detail": ev.detail,
            "warning": ev.warning,
            "errorCode": ev.errorCode
        ])
    }

    func recordVideoReady(codec: String, backend: String, transport: String, streamEpoch: UInt16) {
        lock.lock()
        videoReady = true
        if !codec.isEmpty { videoReadyCodec = codec }
        if !transport.isEmpty { self.transport = transport }
        if streamEpoch > 0 { lastEpoch = streamEpoch }
        lock.unlock()
        emit(level: "info", event: "video_ready", extra: [
            "codec": codec,
            "backend": backend,
            "transport": transport,
            "streamEpoch": "\(streamEpoch)"
        ])
    }

    func recordEpoch(_ epoch: UInt16) {
        lock.lock()
        lastEpoch = epoch
        lock.unlock()
    }

    func recordCodecConfig(codec: String, paramSetCount: Int, osStatus: OSStatus, width: Int, height: Int) {
        let elapsed = currentElapsedMs()
        lock.lock()
        if osStatus == noErr {
            codecConfigReady = true
            if configMs < 0 { configMs = elapsed }
        }
        lock.unlock()
        emit(level: osStatus == noErr ? "info" : "error", event: "codec_config", extra: [
            "codec": codec,
            "paramSetCount": "\(paramSetCount)",
            "osStatus": "\(osStatus)",
            "width": "\(width)",
            "height": "\(height)"
        ])
    }

    func recordPacket(msgType: String, isKey: Bool, bytes: Int, formatDescReady: Bool, layerAttached: Bool) -> Bool {
        var logFirstPkt = false
        var logFirstKF = false
        lock.lock()
        binaryPackets += 1
        if !firstPacketLogged {
            firstPacketLogged = true
            logFirstPkt = true
        }
        if isKey {
            keyFrames += 1
            if !firstKeyframeLogged {
                firstKeyframeLogged = true
                keyFrameMs = currentElapsedMs()
                logFirstKF = true
            }
        }
        lock.unlock()
        if logFirstPkt || logFirstKF {
            let baseExtra: [String: String] = [
                "msgType": msgType,
                "isKey": isKey ? "true" : "false",
                "bytes": "\(bytes)",
                "formatDescReady": formatDescReady ? "true" : "false",
                "layerAttached": layerAttached ? "true" : "false"
            ]
            if logFirstPkt {
                emit(level: "info", event: "first_packet", extra: baseExtra)
            }
            if logFirstKF {
                emit(level: "info", event: "first_keyframe", extra: baseExtra)
            }
        }
        return logFirstKF
    }

    func recordPreFrameDrop(reason: String, isKey: Bool, bytes: Int, formatDescReady: Bool, layerAttached: Bool) {
        var count = 0
        var alreadyRendered = false
        lock.lock()
        alreadyRendered = firstFrameLogged
        switch reason {
        case "non_keyframe":
            droppedNonKey += 1
            count = droppedNonKey
        case "format_desc_nil":
            formatDescNilDrops += 1
            count = formatDescNilDrops
        case "layer_nil":
            layerNilDrops += 1
            count = layerNilDrops
        default:
            count = 1
        }
        lock.unlock()
        guard !alreadyRendered else { return }
        if count == 1 || count % 10 == 0 {
            emit(level: "warn", event: "pre_frame_drop", extra: [
                "reason": reason,
                "count": "\(count)",
                "isKey": isKey ? "true" : "false",
                "bytes": "\(bytes)",
                "formatDescReady": formatDescReady ? "true" : "false",
                "layerAttached": layerAttached ? "true" : "false"
            ])
        }
    }

    func recordKeyframeRequested(reason: String, sendError: String) {
        lock.lock()
        keyframeRequestsSent += 1
        let total = keyframeRequestsSent
        lock.unlock()
        emit(level: sendError.isEmpty ? "info" : "warn", event: "keyframe_requested", extra: [
            "reason": reason,
            "sendError": sendError,
            "count": "\(total)"
        ])
    }

    func recordDecodeFailure(stage: String, osStatus: OSStatus = 0, detail: String) {
        emit(level: "error", event: "decode_failure", extra: [
            "stage": stage,
            "osStatus": "\(osStatus)",
            "detail": detail
        ])
    }

    func recordFirstFrameRendered(codec: String) {
        let totalMs = currentElapsedMs()
        var shouldLog = false
        var wsMs = -1
        var cfgMs = -1
        var kfMs = -1
        lock.lock()
        if !firstFrameLogged {
            firstFrameLogged = true
            shouldLog = true
            wsMs = wsOpenMs
            cfgMs = configMs
            kfMs = keyFrameMs
        }
        lock.unlock()
        guard shouldLog else { return }
        emit(level: totalMs >= 1500 ? "warn" : "info", event: "first_frame_rendered", extra: [
            "totalMs": "\(totalMs)",
            "wsOpenMs": "\(wsMs)",
            "configMs": "\(cfgMs)",
            "keyFrameMs": "\(kfMs)",
            "codec": codec
        ])
    }

    func logFirstFrameTimeout() {
        let snap = snapshot()
        emit(level: "warn", event: "first_frame_timeout", extra: [
            "wsOpen": snap.wsOpen ? "true" : "false",
            "videoReady": snap.videoReady ? "true" : "false",
            "codecConfigReady": snap.codecConfigReady ? "true" : "false",
            "binaryPackets": "\(snap.binaryPackets)",
            "keyFrames": "\(snap.keyFrames)",
            "droppedNonKey": "\(snap.droppedNonKey)",
            "formatDescNilDrops": "\(snap.formatDescNilDrops)",
            "layerNilDrops": "\(snap.layerNilDrops)",
            "keyframeRequestsSent": "\(snap.keyframeRequestsSent)",
            "lastEpoch": "\(snap.lastEpoch)",
            "lastServerStage": snap.lastServerStage
        ])
    }

    func snapshot() -> DesktopConnectTelemetrySnapshot {
        let elapsed = currentElapsedMs()
        lock.lock()
        let snap = DesktopConnectTelemetrySnapshot(
            traceId: traceId,
            attemptId: attemptId,
            target: target,
            tier: tier,
            route: route,
            transport: transport,
            wsOpen: wsOpen,
            wsOpenMs: wsOpenMs,
            videoReady: videoReady,
            videoReadyCodec: videoReadyCodec,
            codecConfigReady: codecConfigReady,
            configMs: configMs,
            keyFrameMs: keyFrameMs,
            binaryPackets: binaryPackets,
            keyFrames: keyFrames,
            droppedNonKey: droppedNonKey,
            formatDescNilDrops: formatDescNilDrops,
            layerNilDrops: layerNilDrops,
            keyframeRequestsSent: keyframeRequestsSent,
            lastEpoch: lastEpoch,
            lastServerStage: lastServerStage,
            lastServerDetail: lastServerDetail,
            lastServerWarning: lastServerWarning,
            elapsedMs: elapsed
        )
        lock.unlock()
        return snap
    }
}
struct DesktopStreamCallbacks {
    var onWSOpened: (@MainActor (Int) -> Void)?; var onFirstFrame: (@MainActor (Int) -> Void)?; var onDecodeFailure: (@MainActor (Int, String) -> Void)?; var onServerError: (@MainActor (Int, String, String, Bool) -> Void)?; var onTargetState: (@MainActor (Int, String, String, String) -> Void)?; var onStreamDropped: (@MainActor (Int, String, String) -> Void)?; var onPongTimeout: (@MainActor (Int) -> Void)?; var onProbeFailed: (@MainActor (Int) -> Void)?
    var onEpochChanged: (@MainActor (Int, UInt16) -> Void)?
    var onConnectStage: (@MainActor (Int, DesktopConnectStageEvent) -> Void)?
    var onVideoReady: (@MainActor (Int, String, String, String) -> Void)?
    var onCodecConfig: (@MainActor (Int, String, Int, Int) -> Void)?
    var onFirstKeyframe: (@MainActor (Int, Int) -> Void)?
}
#if os(iOS)
final class SampleBufferCanvasView: UIView {
    override class var layerClass: AnyClass { AVSampleBufferDisplayLayer.self }; var displayLayer: AVSampleBufferDisplayLayer { layer as! AVSampleBufferDisplayLayer }; override init(frame: CGRect) { super.init(frame: frame); isUserInteractionEnabled = false; displayLayer.videoGravity = .resizeAspect; isOpaque = false; backgroundColor = .clear; displayLayer.backgroundColor = UIColor.clear.cgColor }; required init?(coder: NSCoder) { fatalError("init(coder:) has not been implemented") }
}
struct H264DisplayView: UIViewRepresentable {
    let controller: H264StreamController; var owner: DesktopStreamOwner = .stage; var cornerRadius: CGFloat = 0
    final class Coordinator {
        weak var controller: H264StreamController?
        weak var attachedLayer: AVSampleBufferDisplayLayer?
        var owner: DesktopStreamOwner = .stage
    }
    func makeCoordinator() -> Coordinator { Coordinator() }; func makeUIView(context: Context) -> SampleBufferCanvasView { let v = SampleBufferCanvasView(); v.layer.cornerRadius = cornerRadius; v.clipsToBounds = cornerRadius > 0; context.coordinator.controller = controller; context.coordinator.owner = owner; context.coordinator.attachedLayer = v.displayLayer; controller.attach(layer: v.displayLayer, owner: owner); return v }
    func updateUIView(_ uiView: SampleBufferCanvasView, context: Context) {
        if uiView.layer.cornerRadius != cornerRadius { uiView.layer.cornerRadius = cornerRadius; uiView.clipsToBounds = cornerRadius > 0 }; let needsAttach = context.coordinator.controller !== controller || context.coordinator.owner != owner || context.coordinator.attachedLayer !== uiView.displayLayer; if needsAttach { context.coordinator.controller = controller; context.coordinator.owner = owner; context.coordinator.attachedLayer = uiView.displayLayer; controller.attach(layer: uiView.displayLayer, owner: owner) }
    }
    static func dismantleUIView(_ uiView: SampleBufferCanvasView, coordinator: Coordinator) { coordinator.controller?.detach(layer: uiView.displayLayer, owner: coordinator.owner) }
}
#elseif os(macOS)
final class SampleBufferCanvasNSView: NSView {
    let displayLayer = AVSampleBufferDisplayLayer()
    var mapPoint: ((CGPoint, CGSize, Bool) -> DesktopMappedPoint?)?
    var onInput: (([String: Any]) -> Void)? {
        didSet {
            if (oldValue == nil) != (onInput == nil) { syncTrackingArea() }
        }
    }
    static let systemShortcutKeyCodes: Set<UInt16> = [13, 17, 4, 46, 12, 45, 15]
    var onBlur: (() -> Void)?; var onFocus: (() -> Void)?; var onReadOnlyTap: (() -> Void)?; var onMagnify: ((CGFloat, CGPoint, Bool) -> Void)?; var onRelativeMouseModeChange: ((Bool) -> Void)?; var onPointerHover: ((CGPoint) -> Void)? { didSet { if (oldValue == nil) != (onPointerHover == nil) { syncTrackingArea() } } }; var readOnlyLabel: String?; var captureShortcuts: Bool = true; var captureSystemShortcuts: Bool = false { didSet { if oldValue != captureSystemShortcuts { syncSystemShortcutMonitor() } } }; var suppressStandaloneCommand: Bool = false
    var remoteCursorShape: DesktopStageCursorShape = .default {
        didSet {
            guard oldValue != remoteCursorShape else { return }
            applyRemoteCursor()
        }
    }
    var gestureMode: DesktopGestureMode = .platformDefault
    var relativeMouseMode: Bool = false {
        didSet {
            guard oldValue != relativeMouseMode else { return }
            syncRelativeMouseCapture()
        }
    }
    var isInputActive: Bool = true {
        didSet {
            guard oldValue != isInputActive else { return }
            if !isInputActive {
                releaseHeldInputs(); if window?.firstResponder === self { window?.makeFirstResponder(nil) }
            }
            syncTrackingArea()
            syncRelativeMouseCapture()
            syncSystemShortcutMonitor()
        }
    }
    override var isHidden: Bool {
        didSet {
            guard oldValue != isHidden else { return }
            if isHidden {
                releaseHeldInputs(); if window?.firstResponder === self { window?.makeFirstResponder(nil) }
            }
            syncTrackingArea()
            syncRelativeMouseCapture()
            syncSystemShortcutMonitor()
        }
    }
    var inputResetSeq: Int = 0 {
        didSet {
            guard oldValue != inputResetSeq else { return }
            clearLocalHeldInputs()
        }
    }
    private var trackingAreaRef: NSTrackingArea?
    private var isPointerInside: Bool = false
    private var isRemoteCursorHidden: Bool = false
    private var isCursorDisassociated: Bool = false
    private var moveCoalescer = DesktopAdaptiveMoveCoalescer(hoverInterval: 0.016, dragInterval: 0.008)
    private var pendingMoveWorkItem: DispatchWorkItem?
    private var lastSentMovePoint: DesktopMappedPoint?
    private var heldButtons: Set<String> = []; private var heldKeyCodes: [UInt16: (key: String, code: String)] = [:]
    var currentHeldButtonsForTesting: Set<String> { heldButtons }
    private var heldModifiers: NSEvent.ModifierFlags = []; private var lastMappedPoint: DesktopMappedPoint?
    private var activeTrackpadScroll: Bool = false
    private var lastTrackpadScrollPoint: DesktopMappedPoint?
    private var scrollAccumulator = DesktopMacScrollAccumulator()
    private var markedTextStorage = NSMutableAttributedString(); private var markedSelectedRange = NSRange(location: NSNotFound, length: 0)
    private var windowResignObserver: NSObjectProtocol?
    private var windowBecomeKeyObserver: NSObjectProtocol?
    private var windowChangeScreenObserver: NSObjectProtocol?
    private var appResignObserver: NSObjectProtocol?
    private var appBecomeActiveObserver: NSObjectProtocol?
    private var systemShortcutMonitor: Any?
    deinit {
        if let systemShortcutMonitor { NSEvent.removeMonitor(systemShortcutMonitor) }
        if let windowResignObserver { NotificationCenter.default.removeObserver(windowResignObserver) }
        if let windowBecomeKeyObserver { NotificationCenter.default.removeObserver(windowBecomeKeyObserver) }
        if let windowChangeScreenObserver { NotificationCenter.default.removeObserver(windowChangeScreenObserver) }
        if let appResignObserver { NotificationCenter.default.removeObserver(appResignObserver) }
        if let appBecomeActiveObserver { NotificationCenter.default.removeObserver(appBecomeActiveObserver) }
        pendingMoveWorkItem?.cancel()
        if isCursorDisassociated {
            CGAssociateMouseAndMouseCursorPosition(boolean_t(1))
            NSCursor.unhide()
        }
        if isRemoteCursorHidden {
            NSCursor.unhide()
        }
    }
    var cornerRadius: CGFloat = 0 {
        didSet {
            guard oldValue != cornerRadius else { return }; applyCornerRadius()
        }
    }
    override init(frame frameRect: NSRect) { super.init(frame: frameRect); wantsLayer = true; layer?.backgroundColor = NSColor.black.cgColor; displayLayer.videoGravity = .resizeAspect; layer?.addSublayer(displayLayer); setContentCompressionResistancePriority(.defaultLow, for: .horizontal); setContentCompressionResistancePriority(.defaultLow, for: .vertical) }; required init?(coder: NSCoder) { fatalError("init(coder:) has not been implemented") }; private func applyCornerRadius() { CATransaction.begin(); CATransaction.setDisableActions(true); layer?.cornerRadius = cornerRadius; layer?.masksToBounds = cornerRadius > 0; displayLayer.cornerRadius = cornerRadius; displayLayer.masksToBounds = cornerRadius > 0; CATransaction.commit() }; override var isFlipped: Bool { true }; override var mouseDownCanMoveWindow: Bool { false }; override var acceptsFirstResponder: Bool { isInputActive && !isHidden && onInput != nil }; override func acceptsFirstMouse(for event: NSEvent?) -> Bool { isInputActive && !isHidden && onInput != nil }; override func isAccessibilityElement() -> Bool { !isHidden && !isInputActive && onReadOnlyTap != nil }; override func accessibilityRole() -> NSAccessibility.Role? { (!isHidden && !isInputActive && onReadOnlyTap != nil) ? .button : super.accessibilityRole() }; override func accessibilityLabel() -> String? { (!isHidden && !isInputActive && onReadOnlyTap != nil) ? (readOnlyLabel ?? "View only") : super.accessibilityLabel() }; override func accessibilityIdentifier() -> String { (!isHidden && !isInputActive && onReadOnlyTap != nil) ? "desktop-readonly-canvas" : super.accessibilityIdentifier() }
    override func viewWillMove(toWindow newWindow: NSWindow?) {
        if let windowResignObserver { NotificationCenter.default.removeObserver(windowResignObserver); self.windowResignObserver = nil }
        if let windowBecomeKeyObserver { NotificationCenter.default.removeObserver(windowBecomeKeyObserver); self.windowBecomeKeyObserver = nil }
        if let windowChangeScreenObserver { NotificationCenter.default.removeObserver(windowChangeScreenObserver); self.windowChangeScreenObserver = nil }
        if newWindow == nil { removeSystemShortcutMonitor(); releaseHeldInputs() }
        super.viewWillMove(toWindow: newWindow)
    }
    private func syncGeometryAndTracking() {
        CATransaction.begin()
        CATransaction.setDisableActions(true)
        displayLayer.frame = bounds
        if let scale = window?.backingScaleFactor ?? NSScreen.main?.backingScaleFactor {
            displayLayer.contentsScale = scale
        }
        CATransaction.commit()
        syncTrackingArea()
        window?.invalidateCursorRects(for: self)
    }
    override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        if appResignObserver == nil {
            appResignObserver = NotificationCenter.default.addObserver(forName: NSApplication.didResignActiveNotification, object: nil, queue: .main) { [weak self] _ in
                Task { @MainActor [weak self] in self?.removeSystemShortcutMonitor(); self?.releaseHeldInputs() }
            }
        }
        if appBecomeActiveObserver == nil {
            appBecomeActiveObserver = NotificationCenter.default.addObserver(forName: NSApplication.didBecomeActiveNotification, object: nil, queue: .main) { [weak self] _ in
                Task { @MainActor [weak self] in self?.syncGeometryAndTracking(); self?.syncSystemShortcutMonitor() }
            }
        }
        if let win = window {
            windowResignObserver = NotificationCenter.default.addObserver(forName: NSWindow.didResignKeyNotification, object: win, queue: .main) { [weak self] _ in
                Task { @MainActor [weak self] in self?.removeSystemShortcutMonitor(); self?.releaseHeldInputs() }
            }
            windowBecomeKeyObserver = NotificationCenter.default.addObserver(forName: NSWindow.didBecomeKeyNotification, object: win, queue: .main) { [weak self] _ in
                Task { @MainActor [weak self] in self?.syncGeometryAndTracking(); self?.syncSystemShortcutMonitor() }
            }
            windowChangeScreenObserver = NotificationCenter.default.addObserver(forName: NSWindow.didChangeScreenNotification, object: win, queue: .main) { [weak self] _ in
                Task { @MainActor [weak self] in self?.syncGeometryAndTracking() }
            }
        }
        syncGeometryAndTracking()
        syncSystemShortcutMonitor()
    }
    override func viewDidChangeBackingProperties() {
        super.viewDidChangeBackingProperties()
        syncGeometryAndTracking()
    }
    override func accessibilityPerformPress() -> Bool {
        guard !isHidden, !isInputActive, let tap = onReadOnlyTap else { return super.accessibilityPerformPress() }; tap(); return true
    }
    override func layout() { super.layout(); CATransaction.begin(); CATransaction.setDisableActions(true); displayLayer.frame = bounds; CATransaction.commit() }
    private func syncTrackingArea() {
        if let trackingAreaRef { removeTrackingArea(trackingAreaRef); self.trackingAreaRef = nil }; guard !isHidden, ((isInputActive && onInput != nil) || onPointerHover != nil) else { setRemoteCursorHidden(false); return }; let area = NSTrackingArea(rect: bounds, options: [.activeInKeyWindow, .mouseMoved, .mouseEnteredAndExited, .cursorUpdate, .inVisibleRect], owner: self, userInfo: nil); addTrackingArea(area); trackingAreaRef = area
    }
    private func removeSystemShortcutMonitor() {
        if let mon = systemShortcutMonitor {
            NSEvent.removeMonitor(mon)
            systemShortcutMonitor = nil
        }
    }
    private func syncSystemShortcutMonitor() {
        let shouldMonitor = captureSystemShortcuts && isInputActive && !isHidden && (window?.firstResponder === self) && (window?.isKeyWindow ?? false)
        if shouldMonitor {
            guard systemShortcutMonitor == nil else { return }
            systemShortcutMonitor = NSEvent.addLocalMonitorForEvents(matching: .keyDown) { [weak self] event in
                guard let self else { return event }
                guard self.captureSystemShortcuts, self.isInputActive, !self.isHidden, self.window?.firstResponder === self, self.window?.isKeyWindow == true else {
                    self.removeSystemShortcutMonitor()
                    return event
                }
                let flags = event.modifierFlags.intersection([.command, .control, .option, .shift])
                if flags.contains(.command), Self.systemShortcutKeyCodes.contains(event.keyCode) {
                    if self.forwardKeyDown(event) {
                        return nil
                    }
                }
                return event
            }
        } else {
            removeSystemShortcutMonitor()
        }
    }
    override func updateTrackingAreas() { super.updateTrackingAreas(); syncTrackingArea() }
    override func mouseEntered(with event: NSEvent) {
        isPointerInside = true
        applyRemoteCursor()
    }
    override func mouseExited(with event: NSEvent) {
        isPointerInside = false
        setRemoteCursorHidden(false)
        NSCursor.arrow.set()
    }
    override func cursorUpdate(with event: NSEvent) {
        applyRemoteCursor()
    }
    override func resetCursorRects() {
        super.resetCursorRects()
        guard isInputActive, !isHidden, !relativeMouseMode, let cursor = Self.nsCursor(for: remoteCursorShape) else { return }
        addCursorRect(bounds, cursor: cursor)
    }
    private func setRemoteCursorHidden(_ hide: Bool) {
        if hide && !isRemoteCursorHidden {
            NSCursor.hide()
            isRemoteCursorHidden = true
        } else if !hide && isRemoteCursorHidden {
            NSCursor.unhide()
            isRemoteCursorHidden = false
        }
    }
    private func applyRemoteCursor() {
        guard isPointerInside, isInputActive, !isHidden, !relativeMouseMode else {
            setRemoteCursorHidden(false)
            return
        }
        if remoteCursorShape == .none {
            setRemoteCursorHidden(true)
            return
        }
        setRemoteCursorHidden(false)
        Self.nsCursor(for: remoteCursorShape)?.set()
    }
    private static func nsCursor(for shape: DesktopStageCursorShape) -> NSCursor? {
        switch shape {
        case .default, .wait, .progress, .move: return .arrow
        case .pointer: return .pointingHand
        case .text: return .iBeam
        case .grab: return .openHand
        case .grabbing: return .closedHand
        case .ewResize: return .resizeLeftRight
        case .nsResize: return .resizeUpDown
        case .neswResize, .nwseResize, .crosshair: return .crosshair
        case .notAllowed: return .operationNotAllowed
        case .none: return nil
        }
    }
    private func setMouseDisassociated(_ disassociate: Bool) {
        if disassociate && !isCursorDisassociated {
            setRemoteCursorHidden(false)
            CGAssociateMouseAndMouseCursorPosition(boolean_t(0))
            NSCursor.hide()
            isCursorDisassociated = true
        } else if !disassociate && isCursorDisassociated {
            CGAssociateMouseAndMouseCursorPosition(boolean_t(1))
            NSCursor.unhide()
            isCursorDisassociated = false
            applyRemoteCursor()
        }
    }
    private func syncRelativeMouseCapture() {
        let shouldCapture = relativeMouseMode && isInputActive && !isHidden && (window?.firstResponder === self)
        setMouseDisassociated(shouldCapture)
    }
    private func exitRelativeMouseModeIfActive() {
        guard isCursorDisassociated || relativeMouseMode else { return }
        setMouseDisassociated(false)
        if relativeMouseMode {
            relativeMouseMode = false
            onRelativeMouseModeChange?(false)
        }
    }
    private func mapped(_ event: NSEvent, clamp: Bool = false) -> DesktopMappedPoint? { let pt = convert(event.locationInWindow, from: nil); return mapPoint?(pt, bounds.size, clamp) }
    private func pointerPayload(kind: String, pt: DesktopMappedPoint, button: String? = nil, clickCount: Int? = nil, modifiers: NSEvent.ModifierFlags? = nil, event: NSEvent? = nil, buttonsMaskOverride: Int? = nil) -> [String: Any] {
        var ev: [String: Any] = ["kind": kind, "nx": pt.nx, "ny": pt.ny, "x": pt.x, "y": pt.y]
        if let button { ev["button"] = button }
        if let clickCount, clickCount > 0 { ev["clickCount"] = clickCount }
        if kind == "move" {
            let mask = buttonsMaskOverride ?? DesktopPointerButtonMask.bitmask(for: heldButtons)
            if mask != 0 {
                ev["buttons"] = mask
                ev["buttonsSet"] = true
            }
        }
        if let modifiers {
            appendModifiers(modifiers, to: &ev)
        }
        if let event, event.subtype == .tabletPoint {
            let meta = DesktopStylusMetadata.fromMacTablet(pressure: event.pressure, tiltX: event.tilt.x, tiltY: event.tilt.y)
            ev = meta.applying(to: ev)
        }
        return ev
    }
    private func cancelPendingMove() {
        pendingMoveWorkItem?.cancel()
        pendingMoveWorkItem = nil
        moveCoalescer.clearPending()
    }
    private func flushPendingMove(now: TimeInterval = CACurrentMediaTime()) {
        pendingMoveWorkItem?.cancel()
        pendingMoveWorkItem = nil
        guard isInputActive, !isHidden, let payload = moveCoalescer.flush(now: now) else {
            moveCoalescer.clearPending()
            return
        }
        if let x = payload["x"] as? Double, let y = payload["y"] as? Double, let nx = payload["nx"] as? Double, let ny = payload["ny"] as? Double {
            lastSentMovePoint = DesktopMappedPoint(x: x, y: y, nx: nx, ny: ny)
        }
        onInput?(payload)
    }
    private func emitMoveThrottled(pt: DesktopMappedPoint, modifiers: NSEvent.ModifierFlags, event: NSEvent? = nil) {
        let now = CACurrentMediaTime()
        var payload = pointerPayload(kind: "move", pt: pt, modifiers: modifiers, event: event)
        payload[DesktopControlClient.coalescedMarkerKey] = true
        lastMappedPoint = pt
        if let immediate = moveCoalescer.enqueue(payload, now: now) {
            pendingMoveWorkItem?.cancel()
            pendingMoveWorkItem = nil
            lastSentMovePoint = pt
            onInput?(immediate)
            return
        }
        if pendingMoveWorkItem == nil {
            let delay = moveCoalescer.nextFlushDelay(now: now)
            let item = DispatchWorkItem { [weak self] in self?.flushPendingMove() }
            pendingMoveWorkItem = item
            DispatchQueue.main.asyncAfter(deadline: .now() + delay, execute: item)
        }
    }
    func clearLocalHeldInputs() {
        removeSystemShortcutMonitor()
        exitRelativeMouseModeIfActive()
        setRemoteCursorHidden(false)
        cancelPendingMove()
        moveCoalescer.reset()
        lastSentMovePoint = nil
        activeTrackpadScroll = false
        lastTrackpadScrollPoint = nil
        scrollAccumulator.reset()
        if hasMarkedText() { unmarkText(); inputContext?.discardMarkedText() }
        heldButtons.removeAll()
        heldKeyCodes.removeAll()
        heldModifiers = []
    }
    func releaseHeldInputs(notifyBlur: Bool = true) {
        removeSystemShortcutMonitor()
        exitRelativeMouseModeIfActive()
        setRemoteCursorHidden(false)
        cancelPendingMove()
        moveCoalescer.reset()
        lastSentMovePoint = nil
        scrollAccumulator.reset()
        if hasMarkedText() { unmarkText(); inputContext?.discardMarkedText() }; let hadScroll = activeTrackpadScroll; activeTrackpadScroll = false; let scrollPt = lastTrackpadScrollPoint ?? lastMappedPoint; lastTrackpadScrollPoint = nil
        if hadScroll {
            var cancelPayload: [String: Any] = [
                "kind": "wheel",
                "dx": 0.0,
                "dy": 0.0,
                "scrollUnit": "pixel",
                "phase": "cancelled",
            ]
            if let scrollPt {
                cancelPayload["nx"] = scrollPt.nx
                cancelPayload["ny"] = scrollPt.ny
                cancelPayload["x"] = scrollPt.x
                cancelPayload["y"] = scrollPt.y
            }
            onInput?(cancelPayload)
        }
        let hadButtons = !heldButtons.isEmpty; let hadKeys = !heldKeyCodes.isEmpty; let hadMods = !heldModifiers.isEmpty
        if hadButtons {
            let buttons = heldButtons.sorted(); heldButtons.removeAll()
            for btn in buttons {
                if let pt = lastMappedPoint {
                    onInput?(pointerPayload(kind: "up", pt: pt, button: btn))
                } else {
                    onInput?(["kind": "up", "button": btn])
                }
            }
        }
        if hadKeys {
            let keys = heldKeyCodes; heldKeyCodes.removeAll(); for (_, entry) in keys { onInput?(["kind": "keyup", "key": entry.key, "code": entry.code]) }
        }
        if hadMods {
            let mods = heldModifiers; heldModifiers = []
            for (flag, key, code) in Self.modifierDescriptors where mods.contains(flag) {
                if suppressStandaloneCommand && flag == .command { continue }; onInput?(["kind": "keyup", "key": key, "code": code])
            }
        }
        if notifyBlur && (hadScroll || hadButtons || hadKeys || hadMods) { onBlur?() }
    }
    override func becomeFirstResponder() -> Bool {
        let ok = super.becomeFirstResponder(); if ok, isInputActive, !isHidden { syncRelativeMouseCapture(); syncSystemShortcutMonitor(); onFocus?() }; return ok
    }
    override func resignFirstResponder() -> Bool { removeSystemShortcutMonitor(); releaseHeldInputs(notifyBlur: false); onBlur?(); return super.resignFirstResponder() }
    private func handleMouseDown(event: NSEvent, button: String, notifyReadOnly: Bool) {
        guard !isHidden else { return }
        if !isInputActive {
            if notifyReadOnly { onReadOnlyTap?() }
            return
        }
        window?.makeFirstResponder(self)
        syncRelativeMouseCapture()
        cancelPendingMove()
        moveCoalescer.reset()
        guard let pt = mapped(event, clamp: false) else { return }
        heldButtons.insert(button)
        lastMappedPoint = pt
        lastSentMovePoint = pt
        onInput?(pointerPayload(kind: "down", pt: pt, button: button, clickCount: max(1, event.clickCount), modifiers: event.modifierFlags, event: event))
    }
    private func emitRelativeMouseDelta(_ event: NSEvent) {
        let dx = Double(event.deltaX)
        let dy = Double(event.deltaY)
        guard dx != 0 || dy != 0 else { return }
        var payload: [String: Any] = ["kind": "move", "relative": true, "dx": dx, "dy": dy, "buttons": DesktopPointerButtonMask.bitmask(for: heldButtons), "buttonsSet": true]
        appendModifiers(event.modifierFlags, to: &payload)
        onInput?(payload)
    }
    private func handleMouseDragged(event: NSEvent, button: String) {
        guard isInputActive, !isHidden else { return }
        if relativeMouseMode {
            emitRelativeMouseDelta(event)
            return
        }
        onPointerHover?(convert(event.locationInWindow, from: nil))
        guard let pt = mapped(event, clamp: heldButtons.contains(button)) else { return }
        emitMoveThrottled(pt: pt, modifiers: event.modifierFlags, event: event)
    }
    private func handleMouseUp(event: NSEvent, button: String) {
        guard isInputActive, !isHidden else { return }
        let preReleaseMask = DesktopPointerButtonMask.bitmask(for: heldButtons)
        let wasHeld = heldButtons.remove(button) != nil
        flushPendingMove()
        guard let pt = mapped(event, clamp: wasHeld) ?? (wasHeld ? lastMappedPoint : nil) else { moveCoalescer.reset(); return }
        if wasHeld, let prev = lastSentMovePoint, (abs(prev.nx - pt.nx) > 0.0005 || abs(prev.ny - pt.ny) > 0.0005) {
            var finalMove = pointerPayload(kind: "move", pt: pt, modifiers: event.modifierFlags, event: event, buttonsMaskOverride: preReleaseMask)
            finalMove[DesktopControlClient.coalescedMarkerKey] = true
            onInput?(finalMove)
        }
        moveCoalescer.reset()
        lastMappedPoint = pt
        lastSentMovePoint = pt
        onInput?(pointerPayload(kind: "up", pt: pt, button: button, clickCount: max(1, event.clickCount), modifiers: event.modifierFlags, event: event))
    }
    override func mouseMoved(with event: NSEvent) {
        guard !isHidden else { return }
        if !relativeMouseMode {
            onPointerHover?(convert(event.locationInWindow, from: nil))
        }
        guard isInputActive else { return }
        if relativeMouseMode {
            emitRelativeMouseDelta(event)
            return
        }
        guard let pt = mapped(event, clamp: false) else { return }
        emitMoveThrottled(pt: pt, modifiers: event.modifierFlags, event: event)
    }
    override func mouseDown(with event: NSEvent) { handleMouseDown(event: event, button: "left", notifyReadOnly: true) }
    override func mouseDragged(with event: NSEvent) { handleMouseDragged(event: event, button: "left") }
    override func mouseUp(with event: NSEvent) { handleMouseUp(event: event, button: "left") }
    override func rightMouseDown(with event: NSEvent) { handleMouseDown(event: event, button: "right", notifyReadOnly: true) }
    override func rightMouseDragged(with event: NSEvent) { handleMouseDragged(event: event, button: "right") }
    override func rightMouseUp(with event: NSEvent) { handleMouseUp(event: event, button: "right") }
    override func otherMouseDown(with event: NSEvent) { handleMouseDown(event: event, button: DesktopMacButtonMapper.buttonName(forButtonNumber: event.buttonNumber), notifyReadOnly: false) }
    override func otherMouseDragged(with event: NSEvent) { handleMouseDragged(event: event, button: DesktopMacButtonMapper.buttonName(forButtonNumber: event.buttonNumber)) }
    override func otherMouseUp(with event: NSEvent) { handleMouseUp(event: event, button: DesktopMacButtonMapper.buttonName(forButtonNumber: event.buttonNumber)) }
    override func magnify(with event: NSEvent) {
        guard !isHidden else { return }
        let pt = convert(event.locationInWindow, from: nil)
        let factor = CGFloat(DesktopGestureEventBuilder.pinchFactor(fromMagnification: Double(event.magnification)))
        let ended = event.phase == .ended || event.phase == .cancelled
        if gestureMode == .remoteGestures && isInputActive {
            let phaseStr = DesktopGestureEventBuilder.phaseString(
                began: event.phase == .began,
                ended: event.phase == .ended,
                cancelled: event.phase == .cancelled
            )
            let mappedPt = mapPoint?(pt, bounds.size, true)
            onInput?(DesktopGestureEventBuilder.pinch(scale: Double(factor), phase: phaseStr, nx: mappedPt?.nx ?? 0.5, ny: mappedPt?.ny ?? 0.5))
            return
        }
        onMagnify?(factor, pt, ended)
    }
    override func rotate(with event: NSEvent) {
        guard !isHidden, isInputActive, gestureMode == .remoteGestures else { super.rotate(with: event); return }
        let pt = convert(event.locationInWindow, from: nil)
        let phaseStr = DesktopGestureEventBuilder.phaseString(
            began: event.phase == .began,
            ended: event.phase == .ended,
            cancelled: event.phase == .cancelled
        )
        let mappedPt = mapPoint?(pt, bounds.size, true)
        onInput?(DesktopGestureEventBuilder.rotate(rotation: Double(event.rotation), phase: phaseStr, nx: mappedPt?.nx ?? 0.5, ny: mappedPt?.ny ?? 0.5))
    }
    override func swipe(with event: NSEvent) {
        guard !isHidden, isInputActive, gestureMode == .remoteGestures else { super.swipe(with: event); return }
        if event.deltaX > 0 {
            onInput?(DesktopGestureEventBuilder.swipe(direction: "swipe_right", fingers: 3))
        } else if event.deltaX < 0 {
            onInput?(DesktopGestureEventBuilder.swipe(direction: "swipe_left", fingers: 3))
        } else if event.deltaY > 0 {
            onInput?(DesktopGestureEventBuilder.swipe(direction: "mission_control", fingers: 3))
        } else if event.deltaY < 0 {
            onInput?(DesktopGestureEventBuilder.swipe(direction: "app_expose", fingers: 3))
        }
    }
    override func scrollWheel(with event: NSEvent) {
        guard isInputActive, !isHidden else {
            activeTrackpadScroll = false
            lastTrackpadScrollPoint = nil
            scrollAccumulator.reset()
            return
        }
        let pt = mapped(event, clamp: true)
        if let pt {
            lastMappedPoint = pt
        }
        let cgDeltaX = event.cgEvent.map { Int($0.getIntegerValueField(.scrollWheelEventDeltaAxis2)) }
        let cgDeltaY = event.cgEvent.map { Int($0.getIntegerValueField(.scrollWheelEventDeltaAxis1)) }
        dispatchScrollWheel(
            targetPoint: pt ?? lastMappedPoint,
            hasPreciseScrollingDeltas: event.hasPreciseScrollingDeltas,
            scrollingDeltaX: Double(event.scrollingDeltaX),
            scrollingDeltaY: Double(event.scrollingDeltaY),
            fallbackDeltaX: Double(event.deltaX),
            fallbackDeltaY: Double(event.deltaY),
            cgDeltaX: cgDeltaX,
            cgDeltaY: cgDeltaY,
            phase: event.phase,
            momentumPhase: event.momentumPhase,
            modifierFlags: event.modifierFlags,
            isDirectionInvertedFromDevice: event.isDirectionInvertedFromDevice
        )
    }

    internal func dispatchScrollWheel(
        targetPoint: DesktopMappedPoint?,
        hasPreciseScrollingDeltas: Bool,
        scrollingDeltaX: Double,
        scrollingDeltaY: Double,
        fallbackDeltaX: Double = 0,
        fallbackDeltaY: Double = 0,
        cgDeltaX: Int? = nil,
        cgDeltaY: Int? = nil,
        phase: NSEvent.Phase = [],
        momentumPhase: NSEvent.Phase = [],
        modifierFlags flags: NSEvent.ModifierFlags = [],
        isDirectionInvertedFromDevice: Bool? = nil
    ) {
        guard isInputActive, !isHidden else {
            activeTrackpadScroll = false
            lastTrackpadScrollPoint = nil
            scrollAccumulator.reset()
            return
        }

        if !hasPreciseScrollingDeltas {
            guard momentumPhase.isEmpty else { return }
            guard let delta = DesktopMacScrollHelper.normalizeDiscreteWheel(
                cgDeltaX: cgDeltaX,
                cgDeltaY: cgDeltaY,
                fallbackDeltaX: fallbackDeltaX,
                fallbackDeltaY: fallbackDeltaY
            ) else { return }
            var payload: [String: Any] = [
                "kind": "wheel",
                "dx": delta.dx,
                "dy": delta.dy,
                "scrollUnit": "line",
            ]
            var effectiveFlags = flags
            if DesktopMacScrollHelper.shouldStripShift(scrollUnit: "line", dx: delta.dx, dy: delta.dy) {
                effectiveFlags.remove(.shift)
            }
            appendModifiers(effectiveFlags, to: &payload)
            if let targetPt = targetPoint {
                payload["nx"] = targetPt.nx
                payload["ny"] = targetPt.ny
                payload["x"] = targetPt.x
                payload["y"] = targetPt.y
            }
            onInput?(payload)
            return
        }

        let phaseStr = DesktopMacScrollHelper.phaseString(
            mayBegin: phase.contains(.mayBegin),
            began: phase.contains(.began),
            changed: phase.contains(.changed),
            ended: phase.contains(.ended),
            cancelled: phase.contains(.cancelled)
        )
        let momentumStr = DesktopMacScrollHelper.momentumPhaseString(
            began: momentumPhase.contains(.began),
            changed: momentumPhase.contains(.changed),
            ended: momentumPhase.contains(.ended),
            cancelled: momentumPhase.contains(.cancelled)
        )
        let isLifecycleBoundary = DesktopMacScrollHelper.isLifecycleBoundary(
            phase: phaseStr,
            momentumPhase: momentumStr
        )

        // Negate macOS scrollingDelta (+Y up, +X left) to Web convention (+dy down, +dx right)
        // while preserving exact floating-point sub-pixel deltas for native bounce, deceleration,
        // and Safari/AppKit two-finger horizontal swipe navigation.
        let dx = DesktopMacScrollHelper.normalizePreciseDelta(-scrollingDeltaX)
        let dy = DesktopMacScrollHelper.normalizePreciseDelta(-scrollingDeltaY)

        if phase.contains(.mayBegin) || phase.contains(.began) || phase.contains(.changed)
            || momentumPhase.contains(.began) || momentumPhase.contains(.changed) {
            activeTrackpadScroll = true
            lastTrackpadScrollPoint = targetPoint
        } else if phase.contains(.cancelled) || momentumPhase.contains(.ended) || momentumPhase.contains(.cancelled) {
            activeTrackpadScroll = false
            lastTrackpadScrollPoint = nil
        } else if phase.contains(.ended) && momentumPhase.isEmpty {
            lastTrackpadScrollPoint = targetPoint
        }

        guard (dx != 0 || dy != 0) || isLifecycleBoundary else { return }

        var payload: [String: Any] = [
            "kind": "wheel",
            "dx": dx,
            "dy": dy,
            "scrollUnit": "pixel",
        ]
        if let phaseStr { payload["phase"] = phaseStr }
        if let momentumStr { payload["momentumPhase"] = momentumStr }
        if let isDirectionInvertedFromDevice { payload["directionInverted"] = isDirectionInvertedFromDevice }
        appendModifiers(flags, to: &payload)
        if let targetPt = targetPoint {
            payload["nx"] = targetPt.nx
            payload["ny"] = targetPt.ny
            payload["x"] = targetPt.x
            payload["y"] = targetPt.y
        }
        onInput?(payload)
    }
    static func remoteSystemAction(forKeyCode keyCode: UInt16, modifierFlags: NSEvent.ModifierFlags) -> DesktopRemoteSystemAction? {
        let relevant = modifierFlags.intersection([.control, .option, .command, .shift])
        guard relevant == [.control, .option, .command] else { return nil }
        switch keyCode {
        case 123: return .spaceLeft
        case 124: return .spaceRight
        case 126: return .missionControl
        default: return nil
        }
    }
    override func performKeyEquivalent(with event: NSEvent) -> Bool {
        guard isInputActive, !isHidden, window?.firstResponder === self, event.type == .keyDown else { return super.performKeyEquivalent(with: event) }
        if let action = Self.remoteSystemAction(forKeyCode: event.keyCode, modifierFlags: event.modifierFlags) {
            onInput?(DesktopGestureEventBuilder.systemAction(action))
            return true
        }
        let flags = event.modifierFlags.intersection([.command, .control, .option, .shift])
        if flags.contains(.command) {
            if captureSystemShortcuts && Self.systemShortcutKeyCodes.contains(event.keyCode) {
                if forwardKeyDown(event) { return true }
            }
            guard captureShortcuts else { return super.performKeyEquivalent(with: event) }; let keepLocal = !captureSystemShortcuts && !flags.contains(.control) && !flags.contains(.option) && !flags.contains(.shift) && (event.keyCode == 12 || event.keyCode == 4); if keepLocal { return super.performKeyEquivalent(with: event) }; if forwardKeyDown(event) { return true }; return super.performKeyEquivalent(with: event)
        }
        if flags.contains(.control) || flags.contains(.option) || Self.specialKeyMapping(keyCode: event.keyCode) != nil {
            if forwardKeyDown(event) { return true }
        }
        return super.performKeyEquivalent(with: event)
    }
    override func flagsChanged(with event: NSEvent) {
        guard isInputActive, !isHidden, window?.firstResponder === self else { super.flagsChanged(with: event); return }; let current = event.modifierFlags.intersection([.shift, .control, .option, .command]); let changed = current.symmetricDifference(heldModifiers); guard !changed.isEmpty else { return }; heldModifiers = current; var mods = modifierDictionary(current); if suppressStandaloneCommand { mods.removeValue(forKey: "meta") }
        for (flag, key, defaultCode) in Self.modifierDescriptors where changed.contains(flag) {
            if suppressStandaloneCommand && flag == .command { continue }; let pressed = current.contains(flag); let code = Self.modifierDomCode(keyCode: event.keyCode, fallback: defaultCode); var payload: [String: Any] = ["kind": pressed ? "keydown" : "keyup", "key": key, "code": code]; for (k, v) in mods { payload[k] = v }; onInput?(payload)
        }
    }
    override func keyDown(with event: NSEvent) {
        guard isInputActive, !isHidden else { return }
        if let action = Self.remoteSystemAction(forKeyCode: event.keyCode, modifierFlags: event.modifierFlags) {
            onInput?(DesktopGestureEventBuilder.systemAction(action))
            return
        }
        if relativeMouseMode && event.keyCode == 53 {
            exitRelativeMouseModeIfActive()
            return
        }
        if event.modifierFlags.contains(.command) && !captureShortcuts { return }
        if hasMarkedText() { interpretKeyEvents([event]); return }
        let flags = event.modifierFlags
        if !flags.contains(.command) && !flags.contains(.control) && !flags.contains(.option), Self.specialKeyMapping(keyCode: event.keyCode) == nil {
            // Bypass macOS Press-and-Hold accent popup swallowing repeated keyDowns when holding printable keys.
            if event.isARepeat, let chars = event.characters, !chars.isEmpty {
                onInput?(["kind": "text", "text": chars])
                return
            }
            interpretKeyEvents([event])
            return
        }
        _ = forwardKeyDown(event)
    }
    override func doCommand(by selector: Selector) {
        guard isInputActive, !isHidden else { return }
        guard let payload = Self.commandPayload(for: selector) else { return }
        onInput?(payload)
    }
    static func commandPayload(for selector: Selector) -> [String: Any]? {
        switch selector {
        case #selector(insertNewline(_:)):
            return ["kind": "key", "key": "Return", "code": "Enter"]
        case #selector(deleteBackward(_:)):
            return ["kind": "key", "key": "Backspace", "code": "Backspace"]
        case #selector(deleteForward(_:)):
            return ["kind": "key", "key": "Delete", "code": "Delete"]
        case #selector(insertTab(_:)):
            return ["kind": "key", "key": "Tab", "code": "Tab"]
        case #selector(insertBacktab(_:)):
            return ["kind": "key", "key": "Tab", "code": "Tab", "shift": true]
        case #selector(cancelOperation(_:)):
            return ["kind": "key", "key": "Escape", "code": "Escape"]
        case #selector(moveLeft(_:)):
            return ["kind": "key", "key": "Left", "code": "ArrowLeft"]
        case #selector(moveRight(_:)):
            return ["kind": "key", "key": "Right", "code": "ArrowRight"]
        case #selector(moveUp(_:)):
            return ["kind": "key", "key": "Up", "code": "ArrowUp"]
        case #selector(moveDown(_:)):
            return ["kind": "key", "key": "Down", "code": "ArrowDown"]
        case #selector(moveToBeginningOfLine(_:)):
            return ["kind": "key", "key": "Home", "code": "Home"]
        case #selector(moveToEndOfLine(_:)):
            return ["kind": "key", "key": "End", "code": "End"]
        case #selector(pageUp(_:)):
            return ["kind": "key", "key": "PageUp", "code": "PageUp"]
        case #selector(pageDown(_:)):
            return ["kind": "key", "key": "PageDown", "code": "PageDown"]
        default:
            return nil
        }
    }
    override func keyUp(with event: NSEvent) {
        guard isInputActive, !isHidden else { return }; guard let held = heldKeyCodes.removeValue(forKey: event.keyCode) else { return }; var payload: [String: Any] = ["kind": "keyup", "key": held.key, "code": held.code]; appendModifiers(event.modifierFlags, to: &payload); onInput?(payload)
    }
    private func forwardKeyDown(_ event: NSEvent) -> Bool {
        let flags = event.modifierFlags; let hasCommand = flags.contains(.command); let hasCtrl = flags.contains(.control); let hasAlt = flags.contains(.option); let hasShift = flags.contains(.shift); let atomic = hasCommand || hasAlt
        if let special = Self.specialKeyMapping(keyCode: event.keyCode) {
            var payload: [String: Any] = ["kind": atomic ? "key" : "keydown", "key": special.key, "code": special.code]; if !atomic { heldKeyCodes[event.keyCode] = special }; appendModifiers(flags, to: &payload); onInput?(payload); return true
        }
        if hasCommand || hasCtrl || hasAlt {
            let physical = Self.physicalKeyMapping(keyCode: event.keyCode); let keyChar = (event.charactersIgnoringModifiers ?? event.characters ?? "").trimmingCharacters(in: .controlCharacters); let mappedKey = physical?.key ?? (keyChar.isEmpty ? Self.fallbackKeyName(keyCode: event.keyCode) : keyChar); guard !mappedKey.isEmpty else { return false }; let code = physical?.code ?? Self.domCode(forKeyCode: event.keyCode, char: mappedKey); var payload: [String: Any] = ["kind": atomic ? "key" : "keydown", "key": mappedKey, "code": code]; if !atomic { heldKeyCodes[event.keyCode] = (mappedKey, code) }; if hasShift { payload["shift"] = true }; if hasCtrl { payload["ctrl"] = true }; if hasAlt { payload["alt"] = true }; if hasCommand { payload["meta"] = true }; onInput?(payload); return true
        }
        if let chars = event.characters, !chars.isEmpty { onInput?(["kind": "text", "text": chars]); return true }; return false
    }
    @inline(__always)
    private func appendModifiers(_ flags: NSEvent.ModifierFlags, to payload: inout [String: Any]) {
        if flags.contains(.shift) { payload["shift"] = true }
        if flags.contains(.control) { payload["ctrl"] = true }
        if flags.contains(.option) { payload["alt"] = true }
        if flags.contains(.command) { payload["meta"] = true }
    }
    private func modifierDictionary(_ flags: NSEvent.ModifierFlags) -> [String: Bool] {
        var out: [String: Bool] = [:]; if flags.contains(.shift) { out["shift"] = true }; if flags.contains(.control) { out["ctrl"] = true }; if flags.contains(.option) { out["alt"] = true }; if flags.contains(.command) { out["meta"] = true }; return out
    }
    private static let modifierDescriptors: [(NSEvent.ModifierFlags, String, String)] = [(.shift, "Shift", "ShiftLeft"), (.control, "Control", "ControlLeft"), (.option, "Alt", "AltLeft"), (.command, "Meta", "MetaLeft")]
    private static func modifierDomCode(keyCode: UInt16, fallback: String) -> String {
        switch keyCode { case 56: return "ShiftLeft"; case 60: return "ShiftRight"; case 59: return "ControlLeft"; case 62: return "ControlRight"; case 58: return "AltLeft"; case 61: return "AltRight"; case 55: return "MetaLeft"; case 54: return "MetaRight"; default: return fallback }
    }
    private static func physicalKeyMapping(keyCode: UInt16) -> (key: String, code: String)? {
        switch keyCode {
        case 0: return ("a", "KeyA"); case 1: return ("s", "KeyS"); case 2: return ("d", "KeyD"); case 3: return ("f", "KeyF"); case 4: return ("h", "KeyH"); case 5: return ("g", "KeyG"); case 6: return ("z", "KeyZ"); case 7: return ("x", "KeyX"); case 8: return ("c", "KeyC"); case 9: return ("v", "KeyV"); case 11: return ("b", "KeyB"); case 12: return ("q", "KeyQ"); case 13: return ("w", "KeyW"); case 14: return ("e", "KeyE"); case 15: return ("r", "KeyR"); case 16: return ("y", "KeyY"); case 17: return ("t", "KeyT"); case 18: return ("1", "Digit1"); case 19: return ("2", "Digit2"); case 20: return ("3", "Digit3"); case 21: return ("4", "Digit4"); case 22: return ("6", "Digit6"); case 23: return ("5", "Digit5"); case 24: return ("=", "Equal"); case 25: return ("9", "Digit9"); case 26: return ("7", "Digit7"); case 27: return ("-", "Minus"); case 28: return ("8", "Digit8"); case 29: return ("0", "Digit0"); case 30: return ("]", "BracketRight"); case 31: return ("o", "KeyO"); case 32: return ("u", "KeyU"); case 33: return ("[", "BracketLeft"); case 34: return ("i", "KeyI"); case 35: return ("p", "KeyP"); case 37: return ("l", "KeyL"); case 38: return ("j", "KeyJ"); case 39: return ("'", "Quote"); case 40: return ("k", "KeyK"); case 41: return (";", "Semicolon"); case 42: return ("\\", "Backslash"); case 43: return (",", "Comma"); case 44: return ("/", "Slash"); case 45: return ("n", "KeyN"); case 46: return ("m", "KeyM"); case 47: return (".", "Period")
        case 49: return (" ", "Space"); case 50: return ("`", "Backquote"); default: return nil
        }
    }
    private static func specialKeyMapping(keyCode: UInt16) -> (key: String, code: String)? {
        switch keyCode { case 36, 76: return ("Return", "Enter"); case 51: return ("Backspace", "Backspace"); case 117: return ("Delete", "Delete"); case 53: return ("Escape", "Escape"); case 48: return ("Tab", "Tab"); case 123: return ("Left", "ArrowLeft"); case 124: return ("Right", "ArrowRight"); case 125: return ("Down", "ArrowDown"); case 126: return ("Up", "ArrowUp"); case 115: return ("Home", "Home"); case 119: return ("End", "End"); case 116: return ("PageUp", "PageUp"); case 121: return ("PageDown", "PageDown"); case 122: return ("F1", "F1"); case 120: return ("F2", "F2"); case 99: return ("F3", "F3"); case 118: return ("F4", "F4"); case 96: return ("F5", "F5"); case 97: return ("F6", "F6"); case 98: return ("F7", "F7"); case 100: return ("F8", "F8"); case 101: return ("F9", "F9"); case 109: return ("F10", "F10"); case 103: return ("F11", "F11"); case 111: return ("F12", "F12"); default: return nil }
    }
    private static func fallbackKeyName(keyCode: UInt16) -> String {
        switch keyCode { case 49: return " "; default: return "" }
    }
    private static func domCode(forKeyCode keyCode: UInt16, char: String) -> String {
        if let physical = physicalKeyMapping(keyCode: keyCode) { return physical.code }; if keyCode == 49 { return "Space" }
        if char.count == 1, let scalar = char.uppercased().unicodeScalars.first {
            if scalar.value >= 65 && scalar.value <= 90 { return "Key\(Character(scalar))" }; if scalar.value >= 48 && scalar.value <= 57 { return "Digit\(Character(scalar))" }
        }
        return char
    }
}
extension SampleBufferCanvasNSView: NSTextInputClient {
    func insertText(_ string: Any, replacementRange: NSRange) {
        let text: String; if let attr = string as? NSAttributedString { text = attr.string } else if let str = string as? String { text = str } else { text = "" }; unmarkText(); guard !text.isEmpty else { return }; onInput?(["kind": "text", "text": text])
    }
    func setMarkedText(_ string: Any, selectedRange: NSRange, replacementRange: NSRange) {
        if let attr = string as? NSAttributedString { markedTextStorage = NSMutableAttributedString(attributedString: attr) } else if let str = string as? String { markedTextStorage = NSMutableAttributedString(string: str) } else { markedTextStorage = NSMutableAttributedString() }; markedSelectedRange = markedTextStorage.length > 0 ? selectedRange : NSRange(location: NSNotFound, length: 0)
    }
    func unmarkText() { markedTextStorage = NSMutableAttributedString(); markedSelectedRange = NSRange(location: NSNotFound, length: 0) }; func selectedRange() -> NSRange { markedSelectedRange }
    func markedRange() -> NSRange {
        markedTextStorage.length > 0
            ? NSRange(location: 0, length: markedTextStorage.length)
            : NSRange(location: NSNotFound, length: 0)
    }
    func hasMarkedText() -> Bool { markedTextStorage.length > 0 }; func attributedSubstring(forProposedRange range: NSRange, actualRange: NSRangePointer?) -> NSAttributedString? { nil }; func validAttributesForMarkedText() -> [NSAttributedString.Key] { [] }
    func firstRect(forCharacterRange range: NSRange, actualRange: NSRangePointer?) -> NSRect {
        let anchor = NSRect(x: bounds.midX, y: max(24, bounds.minY + 48), width: 1, height: 20); guard let win = window else { return anchor }; return win.convertToScreen(convert(anchor, to: nil))
    }
    func characterIndex(for point: NSPoint) -> Int { NSNotFound }
}
struct H264DisplayView: NSViewRepresentable {
    let controller: H264StreamController; var owner: DesktopStreamOwner = .stage; var cornerRadius: CGFloat = 0; var isActive: Bool = true; var captureShortcuts: Bool = true; var captureSystemShortcuts: Bool = false; var suppressStandaloneCommand: Bool = false; var remoteCursorShape: DesktopStageCursorShape = .default; var gestureMode: DesktopGestureMode = .platformDefault; var relativeMouseMode: Bool = false; var inputResetSeq: Int = 0; var onRelativeMouseModeChange: ((Bool) -> Void)? = nil; var onPointerHover: ((CGPoint) -> Void)? = nil; var mapPoint: ((CGPoint, CGSize, Bool) -> DesktopMappedPoint?)? = nil; var onInput: (([String: Any]) -> Void)? = nil; var onBlur: (() -> Void)? = nil; var onFocus: (() -> Void)? = nil; var onReadOnlyTap: (() -> Void)? = nil; var onMagnify: ((CGFloat, CGPoint, Bool) -> Void)? = nil; var readOnlyLabel: String? = nil
    final class Coordinator {
        weak var controller: H264StreamController?
        weak var attachedLayer: AVSampleBufferDisplayLayer?
        var owner: DesktopStreamOwner = .stage
    }
    func makeCoordinator() -> Coordinator { Coordinator() }; func makeNSView(context: Context) -> SampleBufferCanvasNSView { let v = SampleBufferCanvasNSView(); v.cornerRadius = cornerRadius; v.mapPoint = mapPoint; v.onInput = onInput; v.onBlur = onBlur; v.onFocus = onFocus; v.onReadOnlyTap = onReadOnlyTap; v.onMagnify = onMagnify; v.onRelativeMouseModeChange = onRelativeMouseModeChange; v.onPointerHover = onPointerHover; v.readOnlyLabel = readOnlyLabel; v.captureShortcuts = captureShortcuts; v.captureSystemShortcuts = captureSystemShortcuts; v.suppressStandaloneCommand = suppressStandaloneCommand; v.remoteCursorShape = remoteCursorShape; v.gestureMode = gestureMode; v.relativeMouseMode = relativeMouseMode; v.inputResetSeq = inputResetSeq; v.isHidden = !isActive; v.isInputActive = isActive && (onInput != nil); context.coordinator.controller = controller; context.coordinator.owner = owner; context.coordinator.attachedLayer = v.displayLayer; controller.attach(layer: v.displayLayer, owner: owner); return v }
    func updateNSView(_ nsView: SampleBufferCanvasNSView, context: Context) {
        let nextInputActive = isActive && (onInput != nil)
        if !nextInputActive && nsView.isInputActive { nsView.isInputActive = false }
        nsView.cornerRadius = cornerRadius; nsView.mapPoint = mapPoint; nsView.onInput = onInput; nsView.onBlur = onBlur; nsView.onFocus = onFocus; nsView.onReadOnlyTap = onReadOnlyTap; nsView.onMagnify = onMagnify; nsView.onRelativeMouseModeChange = onRelativeMouseModeChange; nsView.onPointerHover = onPointerHover; nsView.readOnlyLabel = readOnlyLabel; nsView.captureShortcuts = captureShortcuts; nsView.captureSystemShortcuts = captureSystemShortcuts; nsView.suppressStandaloneCommand = suppressStandaloneCommand; nsView.remoteCursorShape = remoteCursorShape; nsView.gestureMode = gestureMode; nsView.relativeMouseMode = relativeMouseMode; nsView.inputResetSeq = inputResetSeq; nsView.isHidden = !isActive; nsView.isInputActive = nextInputActive; let needsAttach = context.coordinator.controller !== controller || context.coordinator.owner != owner || context.coordinator.attachedLayer !== nsView.displayLayer; if needsAttach { context.coordinator.controller = controller; context.coordinator.owner = owner; context.coordinator.attachedLayer = nsView.displayLayer; controller.attach(layer: nsView.displayLayer, owner: owner) }
    }
    static func dismantleNSView(_ nsView: SampleBufferCanvasNSView, coordinator: Coordinator) { nsView.isInputActive = false; coordinator.controller?.detach(layer: nsView.displayLayer, owner: coordinator.owner) }; func sizeThatFits(_ proposal: ProposedViewSize, nsView: SampleBufferCanvasNSView, context: Context) -> CGSize? { CGSize(width: proposal.width ?? 240, height: proposal.height ?? 150) }
}
#endif
@MainActor @Observable
final class H264StreamController {
    var meta: H264StreamMeta?; var stillImage: PlatformImage?; var fps: Int = 0; var liveBitrateKbps: Int = 0; var liveBitrateExactKbps: Double = 0; var rttMs: Int? = nil; var totalDecodedFramesCount: UInt64 = 0; var totalDroppedFramesCount: UInt64 = 0; var videoReadyMeta: DesktopVideoReadyMeta? = nil; var connected: Bool = false; var wsOpen: Bool = false; var isV2Mode: Bool = false; var showingCachedPreview: Bool = false; var error: String = ""; var screenRecordingDenied: Bool = false; var lastErrorCode: String = ""; var preFirstFrameFailureSeq: Int = 0; var currentEpoch: UInt16 = 0; @ObservationIgnored private let decoder = H264DecoderWorker()
    static func prewarmMediaPipeline() {
        DesktopStreamPrewarmer.prewarm()
    }
    @ObservationIgnored private var task: URLSessionWebSocketTask?
    @ObservationIgnored private var taskDelegate: HubWebSocketTaskDelegate?
    @ObservationIgnored private var receiveLoop: Task<Void, Never>?
    @ObservationIgnored private var heartbeatLoop: Task<Void, Never>?
    @ObservationIgnored private var fastProbeTask: Task<Void, Never>?
    @ObservationIgnored private var fpsTimer: Task<Void, Never>?
    @ObservationIgnored private var trackFPSEnabled: Bool = false
    @ObservationIgnored private var videoPingTracker = BoundedPingTracker()
    @ObservationIgnored private var videoPingSeq: UInt64 = 0
    @ObservationIgnored private var isSoftPaused: Bool = false
    @ObservationIgnored private var generation: Int = 0; @ObservationIgnored private var activeAttemptId: Int = 0; @ObservationIgnored private var callbacks = DesktopStreamCallbacks(); @ObservationIgnored private var hadFirstFrameInCurrentGen = false; @ObservationIgnored private var attemptStartedAt: CFAbsoluteTime = 0; @ObservationIgnored private var epochNeedsFirstFrame = false; @ObservationIgnored private var hadMetaInCurrentGen = false; @ObservationIgnored private var reportedFailureInCurrentGen = false; @ObservationIgnored private let aliveTracker = AtomicTimestamp(); @ObservationIgnored private let byteCounter = AtomicByteCounter(); @ObservationIgnored private let stillCoalescer = LatestStillJPEGCoalescer(); @ObservationIgnored private var stillFrameCount: Int = 0; @ObservationIgnored private var lastRTTMs: Double = 0; @ObservationIgnored private var activeIsCellular: Bool = false; @ObservationIgnored private var activeRequestedPreset: String = "auto"; @ObservationIgnored private var legacyCellularLowApplied: Bool = false; @ObservationIgnored private var activeTransport: String = ""; @ObservationIgnored private var lastActiveDecodeTickAt: CFAbsoluteTime = 0; @ObservationIgnored private var lastDecodeStallLogAt: CFAbsoluteTime = 0; @ObservationIgnored private var totalDecodedFrames: Int = 0; @ObservationIgnored private var decodeStallCount: Int = 0; @ObservationIgnored private var connectTrace: DesktopConnectTrace? = nil; @ObservationIgnored private var sentInitialVideoReadyKeyframe: Bool = false; var isRunning: Bool { task != nil }
    func connectTelemetrySnapshot() -> DesktopConnectTelemetrySnapshot? { connectTrace?.snapshot() }
    func logFirstFrameTimeout(attemptId: Int) {
        guard activeAttemptId == attemptId else { return }
        connectTrace?.logFirstFrameTimeout()
    }
    var isAlive: Bool {
        guard task != nil, error.isEmpty, !screenRecordingDenied else { return false }; let lastAliveAt = aliveTracker.get(); let pongLimitSec = Double(DesktopSessionTiming.pongTimeoutMs) / 1000.0; if wsOpen { return Date().timeIntervalSince(lastAliveAt) < pongLimitSec }; let connectMs = activeIsCellular ? DesktopSessionTiming.wsConnectTimeoutCellularMs : DesktopSessionTiming.wsConnectTimeoutMs; let connectLimitSec = Double(connectMs) / 1000.0 + 1.0; return Date().timeIntervalSince(lastAliveAt) < connectLimitSec
    }
    func attach(layer: AVSampleBufferDisplayLayer, owner: DesktopStreamOwner = .stage) {
        let gen = generation; let attemptId = activeAttemptId
        decoder.attach(
            layer: layer,
            owner: owner,
            onFirstFrame: { [weak self] in
                Task { @MainActor [weak self] in
                    guard let self, self.generation == gen else { return }; self.markFirstFrameRendered(gen: gen, attemptId: attemptId)
                }
            },
            onNeedKeyframe: { [weak self] in
                Task { @MainActor [weak self] in
                    guard let self, self.generation == gen, self.task != nil else { return }
                    self.requestKeyframe()
                }
            },
            onDecodeFailure: { [weak self] detail in
                Task { @MainActor [weak self] in
                    guard let self, self.generation == gen else { return }; self.handleDecodeFailure(detail: detail, gen: gen, attemptId: attemptId)
                }
            }
        )
    }
    func detach(layer: AVSampleBufferDisplayLayer, owner: DesktopStreamOwner = .stage) {
        let gen = generation; let attemptId = activeAttemptId
        decoder.detach(
            layer: layer,
            owner: owner,
            onFirstFrame: { [weak self] in
                Task { @MainActor [weak self] in
                    guard let self, self.generation == gen else { return }; self.markFirstFrameRendered(gen: gen, attemptId: attemptId)
                }
            },
            onNeedKeyframe: { [weak self] in
                Task { @MainActor [weak self] in
                    guard let self, self.generation == gen, self.task != nil else { return }
                    self.requestKeyframe()
                }
            },
            onDecodeFailure: { [weak self] detail in
                Task { @MainActor [weak self] in
                    guard let self, self.generation == gen else { return }; self.handleDecodeFailure(detail: detail, gen: gen, attemptId: attemptId)
                }
            }
        )
    }
    func setTrackFPS(_ enabled: Bool) {
        trackFPSEnabled = enabled
        if !enabled {
            if fps != 0 { fps = 0 }
            if liveBitrateKbps != 0 { liveBitrateKbps = 0 }
            if liveBitrateExactKbps != 0 { liveBitrateExactKbps = 0 }
            if !isV2Mode {
                fpsTimer?.cancel(); fpsTimer = nil
                return
            }
        }
        guard task != nil, fpsTimer == nil else { return }; let gen = generation; _ = decoder.drainQoSStats(); stillFrameCount = 0; byteCounter.reset()
        fpsTimer = Task { [weak self] in
            while !Task.isCancelled {
                try? await Task.sleep(nanoseconds: 1_000_000_000); guard let self, !Task.isCancelled, self.generation == gen else { break }
                let stats = self.decoder.drainQoSStats(); let jpegFps = self.stillFrameCount; self.stillFrameCount = 0; let bytes = self.byteCounter.drain()
                self.applyStatsTick(decoded: stats.decoded + jpegFps, dropped: stats.dropped, queueDepth: stats.queueDepth, decodeMs: stats.decodeMs, bytes: bytes)
            }
        }
    }
    func applyStatsTick(decoded nextFps: Int, dropped: Int, queueDepth: Int, decodeMs: Double, bytes: Int64) {
        let exactKbps = Double(max(0, bytes)) * 8.0 / 1000.0
        let nextBitrateKbps = Int(exactKbps.rounded())
        if trackFPSEnabled {
            if fps != nextFps { fps = nextFps }
            if liveBitrateKbps != nextBitrateKbps { liveBitrateKbps = nextBitrateKbps }
            if abs(liveBitrateExactKbps - exactKbps) >= 0.1 { liveBitrateExactKbps = exactKbps }
        }
        if nextFps > 0 { totalDecodedFramesCount &+= UInt64(nextFps) }
        if dropped > 0 { totalDroppedFramesCount &+= UInt64(dropped) }
        let nowTick = CFAbsoluteTimeGetCurrent()
        if nextFps > 0 {
            totalDecodedFrames += nextFps
            lastActiveDecodeTickAt = nowTick
        } else if hadFirstFrameInCurrentGen, !isSoftPaused, lastActiveDecodeTickAt > 0, (dropped > 0 || queueDepth > 0) {
            let stallMs = Int((nowTick - lastActiveDecodeTickAt) * 1000)
            if stallMs >= 250 {
                decodeStallCount += 1
                if nowTick - lastDecodeStallLogAt >= 5.0 {
                    lastDecodeStallLogAt = nowTick
                    ClientDiagnosticsLogger.shared.log("warn", category: "perf", "desktop_decode_stall (\(stallMs)ms)", fields: ["stallMs": "\(stallMs)", "droppedFrames": "\(dropped)", "queueDepth": "\(queueDepth)", "codec": meta?.codec ?? "", "transport": activeTransport])
                }
            }
        }
        if isV2Mode, hadFirstFrameInCurrentGen, let ws = task {
            let txt = DesktopQoSMessageEncoder.encodeQoSFeedback(
                rttMs: Int(lastRTTMs.rounded()),
                decodeMs: decodeMs,
                decodedFps: nextFps,
                droppedFrames: UInt64(max(0, dropped)),
                queueDepth: queueDepth
            )
            ws.send(.string(txt)) { _ in }
        }
    }
    func preparePrewarmedStateForTesting(isV2: Bool, trackFPS: Bool) {
        generation += 1
        isV2Mode = isV2
        wsOpen = true
        hadFirstFrameInCurrentGen = true
        videoPingTracker.reset()
        videoPingSeq = 0
        lastRTTMs = 0
        rttMs = nil
        setTrackFPS(trackFPS)
    }
    @discardableResult func recordPingSentForTesting(nowUptime: TimeInterval) -> UInt64 {
        videoPingSeq &+= 1
        let seq = videoPingSeq
        videoPingTracker.recordSent(seq: seq, now: nowUptime)
        return seq
    }
    @discardableResult func handlePongTextForTesting(_ text: String, nowUptime: TimeInterval, nowWallMs: Int64) -> Int? {
        guard let pong = DesktopControlFastParser.parsePongFast(text) else { return nil }
        applyFastPong(seq: pong.seq, clientTs: pong.clientTs, receivedUptime: nowUptime, receivedWallMs: nowWallMs, gen: generation, attemptId: activeAttemptId)
        return rttMs
    }
    func snapshotV2Preview() -> DesktopV2PreviewKeyframe? { decoder.snapshotV2Preview() }
    func adopt(attemptId: Int, trackFPS: Bool, callbacks: DesktopStreamCallbacks) -> (traceId: String, startedAt: CFAbsoluteTime) {
        activeAttemptId = attemptId
        self.callbacks = callbacks
        connectTrace?.updateAttemptId(attemptId)
        setTrackFPS(trackFPS)
        let info = (traceId: connectTrace?.traceId ?? "", startedAt: attemptStartedAt)
        if wsOpen {
            callbacks.onWSOpened?(attemptId)
        }
        if hadFirstFrameInCurrentGen {
            callbacks.onFirstFrame?(attemptId)
        }
        return info
    }
    func start(request: URLRequest, isV2: Bool = false, attemptId: Int = 0, trackFPS: Bool = true, preserveDisplayedFrame: Bool = false, initialPreview: DesktopV2PreviewKeyframe? = nil, traceId: String = "", target: String = "", tier: String = "", callbacks: DesktopStreamCallbacks = DesktopStreamCallbacks()) {
        stop(clearDisplayedImage: !preserveDisplayedFrame); generation += 1; let gen = generation; attemptStartedAt = CFAbsoluteTimeGetCurrent(); stillCoalescer.reset(generation: gen); activeAttemptId = attemptId; isV2Mode = isV2; showingCachedPreview = (!preserveDisplayedFrame && initialPreview != nil); self.callbacks = callbacks; error = ""; screenRecordingDenied = false; lastErrorCode = ""; wsOpen = false; currentEpoch = 0; hadFirstFrameInCurrentGen = false; epochNeedsFirstFrame = false; hadMetaInCurrentGen = false; reportedFailureInCurrentGen = false; sentInitialVideoReadyKeyframe = false; aliveTracker.touch(); byteCounter.reset(); stillFrameCount = 0; if liveBitrateKbps != 0 { liveBitrateKbps = 0 }; lastRTTMs = 0; rttMs = nil; videoPingTracker.reset(); videoPingSeq = 0; let urlComps = request.url.flatMap { URLComponents(url: $0, resolvingAgainstBaseURL: false) }; let urlQuery = urlComps?.queryItems ?? []; activeIsCellular = urlQuery.contains { $0.name == "net" && $0.value?.lowercased() == "cellular" }; activeRequestedPreset = urlQuery.first(where: { $0.name == "preset" })?.value?.lowercased() ?? "auto"; legacyCellularLowApplied = false; if !preserveDisplayedFrame { stillImage = nil }
        let resolvedTraceId = !traceId.isEmpty ? traceId : (urlQuery.first(where: { $0.name == "trace_id" })?.value ?? DesktopSessionTiming.makeTraceId())
        let resolvedTarget = !target.isEmpty ? target : (urlQuery.first(where: { $0.name == "target" })?.value ?? "")
        let resolvedTier = !tier.isEmpty ? tier : (isV2 ? "v2-\(urlQuery.first(where: { $0.name == "codec" })?.value ?? "auto")" : "v1-\(urlQuery.first(where: { $0.name == "codec" })?.value ?? "h264")")
        let trace = DesktopConnectTrace(traceId: resolvedTraceId, attemptId: attemptId, target: resolvedTarget, tier: resolvedTier, preset: activeRequestedPreset, isV2: isV2, startedAt: attemptStartedAt)
        connectTrace = trace
        trace.logConnectStart(host: urlComps?.host ?? "", port: urlComps?.port.map(String.init) ?? "")
        decoder.reset(
            generation: gen,
            fpsScale: 30,
            removeDisplayedImage: !preserveDisplayedFrame,
            initialPreview: preserveDisplayedFrame ? nil : initialPreview,
            trace: trace,
            onFirstFrame: { [weak self] in
                Task { @MainActor [weak self] in
                    guard let self, self.generation == gen else { return }; self.markFirstFrameRendered(gen: gen, attemptId: attemptId)
                }
            },
            onNeedKeyframe: { [weak self] in
                Task { @MainActor [weak self] in
                    guard let self, self.generation == gen, self.task != nil else { return }
                    self.requestKeyframe(reason: "decoder_need_keyframe")
                }
            },
            onDecodeFailure: { [weak self] detail in
                Task { @MainActor [weak self] in
                    guard let self, self.generation == gen else { return }; self.handleDecodeFailure(detail: detail, gen: gen, attemptId: attemptId, stage: "decoder")
                }
            }
        )
        let ws = hubWebSocketSession.webSocketTask(with: request)
        ws.maximumMessageSize = 16 * 1024 * 1024
        let del = HubWebSocketTaskDelegate(
            onOpen: { [weak self] in
                Task { @MainActor [weak self] in
                    guard let self, self.generation == gen, self.task === ws else { return }
                    self.markSocketOpened(gen: gen, attemptId: attemptId)
                }
            }
        )
        ws.delegate = del; taskDelegate = del; task = ws; ws.resume(); setTrackFPS(trackFPS); startHeartbeatLoop(ws: ws, gen: gen, attemptId: attemptId, isV2: isV2); let worker = decoder; let alive = aliveTracker; let bytes = byteCounter; let coalescer = stillCoalescer; receiveLoop = Task.detached(priority: .userInitiated) { [weak self, ws, worker, alive, bytes, coalescer, trace] in await self?.runReceive(ws: ws, gen: gen, attemptId: attemptId, isV2: isV2, decoder: worker, alive: alive, bytes: bytes, stillCoalescer: coalescer, trace: trace) }
    }
    func stop(clearDisplayedImage: Bool = true) {
        if attemptStartedAt > 0 && (task != nil || hadFirstFrameInCurrentGen) {
            let durationMs = max(0, Int((CFAbsoluteTimeGetCurrent() - attemptStartedAt) * 1000))
            let reason = lastErrorCode.isEmpty ? "closed" : "error:\(lastErrorCode)"
            var closeFields: [String: String] = ["side": "client", "durationMs": "\(durationMs)", "reason": reason, "codec": meta?.codec ?? "", "transport": activeTransport, "framesDecoded": "\(totalDecodedFrames)", "stallCount": "\(decodeStallCount)"]
            if let tid = connectTrace?.traceId, !tid.isEmpty { closeFields["traceId"] = tid }
            ClientDiagnosticsLogger.shared.log(lastErrorCode.isEmpty ? "info" : "warn", category: "perf", "desktop_session_close \(reason) (\(durationMs)ms)", fields: closeFields)
        }
        attemptStartedAt = 0; activeTransport = ""; videoReadyMeta = nil; liveBitrateExactKbps = 0; totalDecodedFramesCount = 0; totalDroppedFramesCount = 0; lastActiveDecodeTickAt = 0; totalDecodedFrames = 0; decodeStallCount = 0; connectTrace = nil; sentInitialVideoReadyKeyframe = false
        generation += 1; isSoftPaused = false; trackFPSEnabled = false; videoPingTracker.reset(); videoPingSeq = 0; fastProbeTask?.cancel(); fastProbeTask = nil; stillCoalescer.reset(generation: generation); receiveLoop?.cancel(); receiveLoop = nil; heartbeatLoop?.cancel(); heartbeatLoop = nil; fpsTimer?.cancel(); fpsTimer = nil; task?.cancel(with: .goingAway, reason: nil); task = nil; taskDelegate = nil; callbacks = DesktopStreamCallbacks(); if connected { connected = false }; if wsOpen { wsOpen = false }; if clearDisplayedImage && showingCachedPreview { showingCachedPreview = false }; if fps != 0 { fps = 0 }; if liveBitrateKbps != 0 { liveBitrateKbps = 0 }; rttMs = nil; byteCounter.reset(); hadFirstFrameInCurrentGen = false; epochNeedsFirstFrame = false; hadMetaInCurrentGen = false; reportedFailureInCurrentGen = false; stillFrameCount = 0; activeIsCellular = false; activeRequestedPreset = "auto"; legacyCellularLowApplied = false; if clearDisplayedImage { stillImage = nil }; decoder.stopAndFlush(generation: generation, removeDisplayedImage: clearDisplayedImage)
    }
    func releaseIdleResources() {
        guard task == nil else { return }
        if stillImage != nil { stillImage = nil }
        if showingCachedPreview { showingCachedPreview = false }
        decoder.stopAndFlush(generation: generation, removeDisplayedImage: true)
    }
    @ObservationIgnored private var activeRequestedFPS: Int = 0
    func setPreset(_ preset: String, fps: Int? = nil) {
        let clean = preset.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        activeRequestedPreset = clean.isEmpty ? "auto" : clean; legacyCellularLowApplied = false
        if let fps { activeRequestedFPS = max(0, min(120, fps)) }
        guard let ws = task else { return }
        let maxW: Int?
        let maxH: Int?
        if activeRequestedPreset == "ultra" {
            maxW = DesktopVideoStreamURLBuilder.ultraMaxWidth
            maxH = DesktopVideoStreamURLBuilder.ultraMaxHeight
        } else if activeIsCellular {
            maxW = DesktopVideoStreamURLBuilder.cellularMaxWidth
            maxH = DesktopVideoStreamURLBuilder.cellularMaxHeight
        } else {
            maxW = nil
            maxH = nil
        }
        let fpsOpt = activeRequestedFPS > 0 ? activeRequestedFPS : nil
        let txt = DesktopQoSMessageEncoder.encodeProfileChange(preset: activeRequestedPreset, maxWidth: maxW, maxHeight: maxH, fps: fpsOpt)
        ws.send(.string(txt)) { _ in }
    }
    func setTargetFPS(_ fps: Int) {
        setPreset(activeRequestedPreset, fps: fps)
    }
    func sendPause() {
        guard isV2Mode, let ws = task else { return }; ws.send(.string("{\"type\":\"pause\"}")) { _ in }
    }
    func sendResume() {
        guard isV2Mode, let ws = task else { return }; ws.send(.string("{\"type\":\"resume\"}")) { _ in }
    }
    func setSoftPaused(_ paused: Bool) {
        if paused {
            guard !isSoftPaused else { return }
            isSoftPaused = true
            fastProbeTask?.cancel()
            fastProbeTask = nil
            sendPause()
            return
        }
        guard isSoftPaused else { return }
        isSoftPaused = false
        fastProbeTask?.cancel()
        fastProbeTask = nil
        guard let ws = task else { return }
        let gen = generation
        let aid = activeAttemptId
        let probeStart = Date()
        if isV2Mode {
            sendResume()
            requestKeyframe()
            sendV2Ping(over: ws, now: probeStart)
        } else {
            requestKeyframe()
            let alive = aliveTracker
            ws.sendPing { err in
                guard err == nil else { return }
                alive.touch()
            }
        }
        let probeNs = UInt64(DesktopSessionTiming.fastProbeTimeoutMs) * 1_000_000
        fastProbeTask = Task { [weak self] in
            try? await Task.sleep(nanoseconds: probeNs)
            guard let self, !Task.isCancelled, self.generation == gen, self.task === ws, !self.isSoftPaused else { return }
            if self.aliveTracker.get() < probeStart {
                if let onProbeFailed = self.callbacks.onProbeFailed {
                    onProbeFailed(aid)
                } else {
                    self.callbacks.onPongTimeout?(aid)
                }
            }
        }
    }
    func requestKeyframe(reason: String = "manual") {
        decoder.requestKeyframe()
        let gen = generation
        let trace = connectTrace
        guard let ws = task else {
            trace?.recordKeyframeRequested(reason: reason, sendError: "no_socket")
            return
        }
        ws.send(.string(DesktopQoSMessageEncoder.encodeKeyframeRequest())) { [weak self] err in
            let errMsg = err?.localizedDescription ?? ""
            trace?.recordKeyframeRequested(reason: reason, sendError: errMsg)
            if !errMsg.isEmpty {
                Task { @MainActor [weak self] in
                    guard let self, self.generation == gen else { return }
                    ClientDiagnosticsLogger.shared.log("warn", category: "desktop", "keyframe send failed", fields: ["reason": reason, "error": errMsg])
                }
            }
        }
    }
    func refreshDecoder() {
        requestKeyframe(reason: "refresh_decoder")
    }
    func sendInput(_ event: [String: Any]) {
        guard !isV2Mode, let ws = task else { return }
        if let txt = DesktopControlClient.encodeControlJSON(["type": "input", "event": event]) {
            ws.send(.string(txt)) { _ in }
        }
    }
    private func sendV2Ping(over ws: URLSessionWebSocketTask, now: Date = Date()) {
        let ts = Int64(now.timeIntervalSince1970 * 1000)
        videoPingSeq &+= 1
        let seq = videoPingSeq
        videoPingTracker.recordSent(seq: seq, now: ProcessInfo.processInfo.systemUptime)
        ws.send(.string("{\"type\":\"ping\",\"seq\":\(seq),\"ts\":\(ts),\"clientTs\":\(ts)}")) { _ in }
    }
    private func markSocketOpened(gen: Int, attemptId: Int) {
        guard generation == gen else { return }; let aid = activeAttemptId; aliveTracker.touch()
        if !wsOpen {
            wsOpen = true; connectTrace?.markWSOpened(); callbacks.onWSOpened?(aid)
            if isV2Mode, let ws = task {
                sendV2Ping(over: ws)
            }
        }
    }
    private func markFirstFrameRendered(gen: Int, attemptId: Int) {
        guard generation == gen else { return }; let aid = activeAttemptId; aliveTracker.touch()
        if !wsOpen {
            wsOpen = true; connectTrace?.markWSOpened(); callbacks.onWSOpened?(aid)
            if isV2Mode, let ws = task {
                sendV2Ping(over: ws)
            }
        }
        if showingCachedPreview { showingCachedPreview = false }
        if !hadFirstFrameInCurrentGen { hadFirstFrameInCurrentGen = true; lastActiveDecodeTickAt = CFAbsoluteTimeGetCurrent(); connectTrace?.recordFirstFrameRendered(codec: meta?.codec ?? ""); if attemptStartedAt > 0 { let ms = max(0, Int((CFAbsoluteTimeGetCurrent() - attemptStartedAt) * 1000)); let codecVal = meta?.codec ?? ""; let hwDecode = codecVal.lowercased() == "jpeg" ? "false" : "true"; ClientDiagnosticsLogger.shared.log(ms >= 1500 ? "warn" : "info", category: "perf", "video_first_frame (\(ms)ms)", fields: ["firstFrameMs": "\(ms)", "codec": codecVal, "preset": meta?.preset ?? "", "hwDecode": hwDecode, "transport": activeTransport, "v2": isV2Mode ? "true" : "false"]) } }; epochNeedsFirstFrame = false; if !connected { connected = true }; if !error.isEmpty { error = "" }; callbacks.onFirstFrame?(aid)
    }
    private func handleDecodeFailure(detail: String, gen: Int, attemptId: Int, stage: String = "decode", osStatus: OSStatus = 0) {
        guard generation == gen else { return }; let aid = activeAttemptId; lastErrorCode = "decoder_failed"; connectTrace?.recordDecodeFailure(stage: stage, osStatus: osStatus, detail: detail)
        if !hadFirstFrameInCurrentGen {
            if error.isEmpty { error = detail }; recordPreFrameFailure(code: "decoder_failed")
        }
        callbacks.onDecodeFailure?(aid, detail)
    }
    private func recordPreFrameFailure(code: String) {
        if !code.isEmpty { lastErrorCode = code }; guard !hadFirstFrameInCurrentGen, !screenRecordingDenied, lastErrorCode != "screen_recording_denied", !reportedFailureInCurrentGen else { return }; reportedFailureInCurrentGen = true; preFirstFrameFailureSeq += 1
    }
    private func startHeartbeatLoop(ws: URLSessionWebSocketTask, gen: Int, attemptId: Int, isV2: Bool) {
        heartbeatLoop?.cancel(); let pingMs = isV2 ? min(DesktopSessionTiming.pingIntervalMs, 2_000) : DesktopSessionTiming.pingIntervalMs; let pingIntervalNs = UInt64(pingMs) * 1_000_000; let pongTimeoutSec = Double(DesktopSessionTiming.pongTimeoutMs) / 1000.0
        heartbeatLoop = Task { [weak self] in
            while !Task.isCancelled {
                try? await Task.sleep(nanoseconds: pingIntervalNs); guard let self, !Task.isCancelled, self.generation == gen, self.task === ws else { break }; if self.isSoftPaused { self.aliveTracker.touch(); continue }; if self.wsOpen && Date().timeIntervalSince(self.aliveTracker.get()) >= pongTimeoutSec { self.callbacks.onPongTimeout?(self.activeAttemptId); break }
                if isV2 {
                    self.sendV2Ping(over: ws)
                } else {
                    let alive = self.aliveTracker
                    ws.sendPing { err in
                        guard err == nil else { return }; alive.touch()
                    }
                }
            }
        }
    }
    private nonisolated func runReceive(ws: URLSessionWebSocketTask, gen: Int, attemptId: Int, isV2: Bool, decoder: H264DecoderWorker, alive: AtomicTimestamp, bytes: AtomicByteCounter, stillCoalescer: LatestStillJPEGCoalescer, trace: DesktopConnectTrace?) async {
        var openedNotified = false; var lastEpoch: UInt16 = 0; var lastHeaderKey: V2HeaderMetaKey? = nil; var showingStillImage = false
        while !Task.isCancelled {
            do {
                let msg = try await ws.receive(); if Task.isCancelled { break }; alive.touch()
                switch msg {
                case let .string(text):
                    openedNotified = true
                    if isV2, let pong = DesktopControlFastParser.parsePongFast(text) {
                        let nowUptime = ProcessInfo.processInfo.systemUptime
                        let nowWallMs = Int64(Date().timeIntervalSince1970 * 1000)
                        await applyFastPong(seq: pong.seq, clientTs: pong.clientTs, receivedUptime: nowUptime, receivedWallMs: nowWallMs, gen: gen, attemptId: attemptId)
                    } else {
                        await handleText(text, gen: gen, attemptId: attemptId, isV2: isV2)
                    }
                case let .data(data):
                    bytes.add(data.count)
                    if isV2 {
                        let packet: DesktopV2Packet
                        do { packet = try DesktopV2Packet.parse(data) } catch {
                            let detail = "v2 frame protocol error: \(error)"
                            await MainActor.run { [weak self] in
                                guard let self, self.generation == gen else { return }; self.markSocketOpened(gen: gen, attemptId: attemptId); self.handleDecodeFailure(detail: detail, gen: gen, attemptId: attemptId, stage: "v2_parse")
                            }
                            continue
                        }
                        let hdr = packet.header; let hdrKey = V2HeaderMetaKey(hdr); let epochChanged = hdr.streamEpoch != lastEpoch; let metaChanged = hdrKey != lastHeaderKey; let clearStill = (hdr.msgType == .videoFrame) && showingStillImage; let needsMainSync = !openedNotified || epochChanged || metaChanged || clearStill
                        if needsMainSync {
                            openedNotified = true; lastEpoch = hdr.streamEpoch; lastHeaderKey = hdrKey; if clearStill { showingStillImage = false }; await syncV2HeaderOnMain(hdr, clearStillImage: clearStill, gen: gen, attemptId: attemptId)
                        }
                        switch hdr.msgType {
                        case .codecConfig:
                            do {
                                let cfg = try DesktopV2CodecConfig.parse(packet.payload)
                                decoder.enqueueV2Config(
                                    header: hdr,
                                    config: cfg,
                                    generation: gen,
                                    onConfigReady: { [weak self] codecName, w, h in
                                        Task { @MainActor [weak self] in
                                            guard let self, self.generation == gen else { return }
                                            self.callbacks.onCodecConfig?(self.activeAttemptId, codecName, w, h)
                                        }
                                    },
                                    onDecodeFailure: { [weak self] detail in
                                        Task { @MainActor [weak self] in
                                            guard let self, self.generation == gen else { return }; self.handleDecodeFailure(detail: detail, gen: gen, attemptId: attemptId, stage: "codec_config")
                                        }
                                    }
                                )
                            } catch {
                                let detail = "v2 codec config parse error: \(error)"
                                await MainActor.run { [weak self] in
                                    guard let self, self.generation == gen else { return }; self.handleDecodeFailure(detail: detail, gen: gen, attemptId: attemptId, stage: "codec_config_parse")
                                }
                            }
                        case .videoFrame:
                            decoder.enqueueV2Frame(
                                header: hdr,
                                payload: packet.payload,
                                generation: gen,
                                onFirstFrame: { [weak self] in
                                    Task { @MainActor [weak self] in
                                        guard let self, self.generation == gen else { return }; self.markFirstFrameRendered(gen: gen, attemptId: attemptId)
                                    }
                                },
                                onFirstKeyframe: { [weak self] byteLen in
                                    Task { @MainActor [weak self] in
                                        guard let self, self.generation == gen else { return }; self.callbacks.onFirstKeyframe?(self.activeAttemptId, byteLen)
                                    }
                                },
                                onNeedKeyframe: { [weak self] in
                                    Task { @MainActor [weak self] in
                                        guard let self, self.generation == gen else { return }; self.requestKeyframe(reason: "decoder_need_keyframe")
                                    }
                                },
                                onDecodeFailure: { [weak self] detail in
                                    Task { @MainActor [weak self] in
                                        guard let self, self.generation == gen else { return }; self.handleDecodeFailure(detail: detail, gen: gen, attemptId: attemptId, stage: "v2_video_frame")
                                    }
                                }
                            )
                        case .stillJPEG:
                            let isIdle = hdr.flags.contains(.idleHeartbeat); showingStillImage = true
                            let isFirstKF = trace?.recordPacket(msgType: "still_jpeg", isKey: true, bytes: packet.payload.count, formatDescReady: true, layerAttached: true) ?? false
                            if isFirstKF {
                                let byteLen = packet.payload.count
                                Task { @MainActor [weak self] in
                                    guard let self, self.generation == gen else { return }
                                    self.callbacks.onFirstKeyframe?(self.activeAttemptId, byteLen)
                                }
                            }
                            stillCoalescer.enqueue(data: packet.payload, isV2: true, isIdle: isIdle, gen: gen, attemptId: attemptId) { [weak self] img, _, idle, g, aid in
                                Task { @MainActor [weak self] in
                                    self?.deliverV2StillJPEGOnMain(img, isIdle: idle, gen: g, attemptId: aid)
                                }
                            }
                        }
                    } else {
                        if data.count > 7, data[data.startIndex] == 0x11 {
                            openedNotified = true; showingStillImage = true; let jpegPayload = data[(data.startIndex + 7)..<data.endIndex]
                            stillCoalescer.enqueue(data: jpegPayload, isV2: false, isIdle: false, gen: gen, attemptId: attemptId) { [weak self] img, _, _, g, aid in
                                Task { @MainActor [weak self] in
                                    self?.deliverV1StillJPEGOnMain(img, gen: g, attemptId: aid)
                                }
                            }
                            continue
                        }
                        if !openedNotified || showingStillImage {
                            let clearStill = showingStillImage; openedNotified = true; showingStillImage = false
                            await MainActor.run { [weak self] in
                                guard let self, self.generation == gen else { return }; self.markSocketOpened(gen: gen, attemptId: attemptId); if clearStill && self.stillImage != nil { self.stillImage = nil }
                            }
                        }
                        decoder.enqueueV1Packet(
                            data,
                            generation: gen,
                            onFirstFrame: { [weak self] in
                                Task { @MainActor [weak self] in
                                    guard let self, self.generation == gen else { return }; self.markFirstFrameRendered(gen: gen, attemptId: attemptId)
                                }
                            },
                            onNeedKeyframe: { [weak self] in
                                Task { @MainActor [weak self] in
                                    guard let self, self.generation == gen else { return }; self.requestKeyframe()
                                }
                            },
                            onDecodeFailure: { [weak self] detail in
                                Task { @MainActor [weak self] in
                                    guard let self, self.generation == gen else { return }; self.handleDecodeFailure(detail: detail, gen: gen, attemptId: attemptId)
                                }
                            }
                        )
                    }
                @unknown default:
                    break
                }
            } catch {
                if !Task.isCancelled {
                    let msg = error.localizedDescription
                    let httpStatus = (ws.response as? HTTPURLResponse)?.statusCode ?? 0
                    let derivedCode: String = switch httpStatus {
                    case 401: "http_401"
                    case 403: "http_403"
                    case 502: "http_502"
                    case 503: "http_503"
                    default: ""
                    }
                    await MainActor.run { [weak self] in
                        guard let self, self.generation == gen, self.task === ws else { return }; let wasOpen = self.wsOpen; self.task = nil; self.taskDelegate = nil; self.heartbeatLoop?.cancel(); self.heartbeatLoop = nil; self.fpsTimer?.cancel(); self.fpsTimer = nil; if self.fps != 0 { self.fps = 0 }; if self.liveBitrateKbps != 0 { self.liveBitrateKbps = 0 }; if self.connected { self.connected = false }; if self.wsOpen { self.wsOpen = false }; if self.error.isEmpty { self.error = msg }
                        if let fatalClose = DesktopV2ErrorClassifier.classifyClose(closeCode: ws.closeCode, reason: ws.closeReason, existingErrorMessage: self.error) {
                            if fatalClose.isPermissionDenied && !self.screenRecordingDenied { self.screenRecordingDenied = true; self.decoder.stopAndFlush(generation: gen, removeDisplayedImage: true) }
                            self.lastErrorCode = fatalClose.code
                            self.error = fatalClose.message
                            self.recordPreFrameFailure(code: fatalClose.code)
                            ClientDiagnosticsLogger.shared.log("error", category: "desktop", "video ws fatal close", fields: ["attemptId": "\(self.activeAttemptId)", "code": fatalClose.code, "closeCode": "\(ws.closeCode.rawValue)", "error": fatalClose.message])
                            self.callbacks.onServerError?(self.activeAttemptId, fatalClose.code, fatalClose.message, false)
                            return
                        }
                        let code = !self.lastErrorCode.isEmpty ? self.lastErrorCode : (!derivedCode.isEmpty ? derivedCode : (wasOpen ? "" : "ws_connect_failed")); self.recordPreFrameFailure(code: code); ClientDiagnosticsLogger.shared.log("warn", category: "desktop", "video ws dropped", fields: ["attemptId": "\(self.activeAttemptId)", "code": code, "error": msg]); self.callbacks.onStreamDropped?(self.activeAttemptId, code, msg)
                    }
                }
                break
            }
        }
        await MainActor.run { [weak self] in
            guard let self, self.generation == gen, self.task === ws else { return }; self.task = nil; self.taskDelegate = nil; self.heartbeatLoop?.cancel(); self.heartbeatLoop = nil; self.fpsTimer?.cancel(); self.fpsTimer = nil; if self.fps != 0 { self.fps = 0 }; if self.liveBitrateKbps != 0 { self.liveBitrateKbps = 0 }; if self.connected { self.connected = false }; if self.wsOpen { self.wsOpen = false }
        }
    }
    private func syncV2HeaderOnMain(_ hdr: DesktopV2FrameHeader, clearStillImage: Bool, gen: Int, attemptId: Int) {
        guard gen == generation else { return }; markSocketOpened(gen: gen, attemptId: attemptId)
        if hdr.streamEpoch != currentEpoch {
            let hadPrior = currentEpoch != 0; currentEpoch = hdr.streamEpoch; connectTrace?.recordEpoch(hdr.streamEpoch); if hadPrior { epochNeedsFirstFrame = true; callbacks.onEpochChanged?(activeAttemptId, hdr.streamEpoch) }
        }
        applyV2HeaderMeta(hdr); if clearStillImage && stillImage != nil { stillImage = nil }
    }
    private func deliverV2StillJPEGOnMain(_ img: PlatformImage?, isIdle: Bool, gen: Int, attemptId: Int) {
        guard gen == generation else { return }; guard let img else { handleDecodeFailure(detail: "StillJPEG decode failed", gen: gen, attemptId: attemptId); return }; stillImage = img; if !isIdle { stillFrameCount += 1 }; if !hadFirstFrameInCurrentGen || epochNeedsFirstFrame { markFirstFrameRendered(gen: gen, attemptId: attemptId) } else { aliveTracker.touch() }
    }
    private func deliverV1StillJPEGOnMain(_ img: PlatformImage?, gen: Int, attemptId: Int) {
        guard gen == generation else { return }; markSocketOpened(gen: gen, attemptId: attemptId); guard let img else { return }; stillImage = img; stillFrameCount += 1; var m = meta ?? H264StreamMeta(); if m.imageWidth <= 0 || m.imageHeight <= 0 { m.imageWidth = Double(img.size.width); m.imageHeight = Double(img.size.height) }; m.codec = "jpeg"; if meta != m { meta = m }; if !hadFirstFrameInCurrentGen { markFirstFrameRendered(gen: gen, attemptId: attemptId) } else { aliveTracker.touch() }
    }
    private func applyV2HeaderMeta(_ hdr: DesktopV2FrameHeader) {
        var next = meta ?? H264StreamMeta(); if hdr.width > 0 { next.imageWidth = Double(hdr.width) }; if hdr.height > 0 { next.imageHeight = Double(hdr.height) }; if hdr.logicalW > 0 { next.logicalWidth = Double(hdr.logicalW) }; if hdr.logicalH > 0 { next.logicalHeight = Double(hdr.logicalH) }; next.logicalX = Double(hdr.logicalX); next.logicalY = Double(hdr.logicalY); next.codec = hdr.codec.wireName; if meta != next { meta = next }
    }
    private func applyFastPong(seq: UInt64?, clientTs: Int64?, receivedUptime: TimeInterval, receivedWallMs: Int64, gen: Int, attemptId: Int) {
        guard gen == generation else { return }
        markSocketOpened(gen: gen, attemptId: attemptId)
        aliveTracker.touch()
        var measured: Int? = nil
        if let seq, let tracked = videoPingTracker.recordPong(seq: seq, now: receivedUptime) {
            measured = max(0, min(60_000, tracked))
        } else if let computed = DesktopControlFastParser.computePongRttMs(clientTs: clientTs, nowMs: receivedWallMs) {
            measured = computed
        } else if let fifo = videoPingTracker.recordUnmatchedPong(now: receivedUptime) {
            measured = max(0, min(60_000, fifo))
        }
        if let measured {
            lastRTTMs = Double(measured)
            if rttMs != measured { rttMs = measured }
        }
    }
    private func handleText(_ text: String, gen: Int, attemptId: Int, isV2: Bool) {
        guard gen == generation else { return }; let aid = activeAttemptId; markSocketOpened(gen: gen, attemptId: aid); guard let data = text.data(using: .utf8), let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any], let type = obj["type"] as? String else { return }
        if type == "connect_stage" {
            let ev = DesktopConnectStageEvent(
                traceId: (obj["traceId"] as? String) ?? "",
                stage: (obj["stage"] as? String) ?? "",
                detail: (obj["detail"] as? String) ?? "",
                transport: (obj["transport"] as? String) ?? "",
                route: (obj["route"] as? String) ?? "",
                peerAddr: (obj["peerAddr"] as? String) ?? "",
                elapsedMs: (obj["elapsedMs"] as? NSNumber)?.intValue ?? 0,
                attempt: (obj["attempt"] as? NSNumber)?.intValue ?? 0,
                warning: (obj["warning"] as? String) ?? "",
                errorCode: (obj["errorCode"] as? String) ?? ""
            )
            if activeTransport.isEmpty && !ev.transport.isEmpty { activeTransport = ev.transport }
            connectTrace?.recordConnectStage(ev)
            callbacks.onConnectStage?(aid, ev)
            if let fatalStage = DesktopV2ErrorClassifier.parseServerTextMessage(text), fatalStage.isFatal {
                if fatalStage.isPermissionDenied && !screenRecordingDenied {
                    screenRecordingDenied = true
                    decoder.stopAndFlush(generation: gen, removeDisplayedImage: true)
                }
                lastErrorCode = fatalStage.code
                if error != fatalStage.message { error = fatalStage.message }
                if connected { connected = false }
                recordPreFrameFailure(code: fatalStage.code)
                callbacks.onServerError?(aid, fatalStage.code, fatalStage.message, false)
            }
            return
        }
        if isV2 {
            switch type {
            case "video_ready":
                let readyMeta = DesktopVideoReadyMeta.parse(from: obj)
                let readyCodec = readyMeta.codec
                let readyBackend = readyMeta.backend
                let readyTransport = readyMeta.transportClass
                let readyEpoch = (obj["streamEpoch"] as? NSNumber)?.uint16Value ?? 0
                activeTransport = readyTransport
                if videoReadyMeta != readyMeta { videoReadyMeta = readyMeta }
                connectTrace?.recordVideoReady(codec: readyCodec, backend: readyBackend, transport: readyTransport, streamEpoch: readyEpoch)
                ClientDiagnosticsLogger.shared.log("info", category: "desktop", "video_ready", fields: [ "codec": readyCodec, "preset": (obj["preset"] as? String) ?? "", "backend": readyBackend, "transport": readyTransport ]); var next = meta ?? H264StreamMeta(); if !readyCodec.isEmpty { next.codec = readyCodec }; if let preset = obj["preset"] as? String { next.preset = preset }; if let fpsVal = (obj["fps"] as? NSNumber)?.intValue, fpsVal > 0 { next.fps = fpsVal; decoder.updateFPSScale(Int32(fpsVal)) }; if let kbps = (obj["bitrateKbps"] as? NSNumber)?.intValue { next.bitrateKbps = kbps }
                if let epoch = (obj["streamEpoch"] as? NSNumber)?.uint16Value, epoch != currentEpoch {
                    let hadPrior = currentEpoch != 0; currentEpoch = epoch; connectTrace?.recordEpoch(epoch); if hadPrior { epochNeedsFirstFrame = true; callbacks.onEpochChanged?(aid, epoch) }
                }
                if meta != next { meta = next }; if !error.isEmpty { error = "" }; let presetLower = ((obj["preset"] as? String) ?? "").lowercased(); let transportLower = readyTransport.lowercased()
                callbacks.onVideoReady?(aid, readyCodec, readyBackend, readyTransport)
                if !sentInitialVideoReadyKeyframe && !hadFirstFrameInCurrentGen && readyCodec.lowercased() != "jpeg" {
                    sentInitialVideoReadyKeyframe = true
                    requestKeyframe(reason: "video_ready")
                }
                if activeIsCellular, activeRequestedPreset == "auto", !legacyCellularLowApplied, transportLower != "cellular", presetLower == "ultra", let ws = task {
                    legacyCellularLowApplied = true
                    let ptxt = DesktopQoSMessageEncoder.encodeProfileChange(preset: "auto", maxWidth: 2560, maxHeight: 1440)
                    ws.send(.string(ptxt)) { _ in }
                }
            case "video_qos": var next = meta ?? H264StreamMeta(); if let preset = obj["preset"] as? String, !preset.isEmpty { next.preset = preset }; if let fpsVal = (obj["fps"] as? NSNumber)?.intValue, fpsVal > 0 { next.fps = fpsVal; decoder.updateFPSScale(Int32(fpsVal)) }; if let kbps = (obj["bitrateKbps"] as? NSNumber)?.intValue { next.bitrateKbps = kbps }; if meta != next { meta = next }
            case "target_state": let state = (obj["state"] as? String) ?? ""; let code = (obj["code"] as? String) ?? ""; let msg = (obj["error"] as? String) ?? ""; ClientDiagnosticsLogger.shared.log(state == "live" ? "info" : "warn", category: "desktop", "video target_state", fields: ["attemptId": "\(aid)", "state": state, "code": code, "error": msg]); if state == "permission_denied" || code == "screen_recording_denied" { screenRecordingDenied = true; lastErrorCode = "screen_recording_denied"; decoder.stopAndFlush(generation: gen, removeDisplayedImage: true) }; callbacks.onTargetState?(aid, state, code, msg); case "error": let code = (obj["code"] as? String) ?? ""; let msg = (obj["error"] as? String) ?? ""; let retryable = (obj["retryable"] as? Bool) ?? (code != "screen_recording_denied"); if code == "screen_recording_denied" && !screenRecordingDenied { screenRecordingDenied = true; decoder.stopAndFlush(generation: gen, removeDisplayedImage: true) }; if !code.isEmpty { lastErrorCode = code }; if error != msg { error = msg }; if connected { connected = false }; recordPreFrameFailure(code: code); callbacks.onServerError?(aid, code, msg, retryable); case "pong": let seq = (obj["seq"] as? NSNumber)?.uint64Value; let clientTs = (obj["clientTs"] as? NSNumber)?.int64Value; applyFastPong(seq: seq, clientTs: clientTs, receivedUptime: ProcessInfo.processInfo.systemUptime, receivedWallMs: Int64(Date().timeIntervalSince1970 * 1000), gen: gen, attemptId: aid); default: break
            }
            return
        }
        if type == "meta" {
            let newMeta = H264StreamMeta(imageWidth: (obj["imageWidth"] as? NSNumber)?.doubleValue ?? 0, imageHeight: (obj["imageHeight"] as? NSNumber)?.doubleValue ?? 0, logicalX: (obj["logicalX"] as? NSNumber)?.doubleValue ?? 0, logicalY: (obj["logicalY"] as? NSNumber)?.doubleValue ?? 0, logicalWidth: (obj["logicalWidth"] as? NSNumber)?.doubleValue ?? 1440, logicalHeight: (obj["logicalHeight"] as? NSNumber)?.doubleValue ?? 900, fps: max(1, (obj["fps"] as? NSNumber)?.intValue ?? 60), codec: obj["codec"] as? String ?? "h264", preset: obj["preset"] as? String ?? "", bitrateKbps: (obj["bitrateKbps"] as? NSNumber)?.intValue ?? 0); let isMidStream = hadMetaInCurrentGen || hadFirstFrameInCurrentGen; hadMetaInCurrentGen = true; if meta != newMeta { meta = newMeta }; decoder.updateFPSScale(Int32(newMeta.fps)); if isMidStream { requestKeyframe() } else { decoder.requestKeyframe() }; if !error.isEmpty { error = "" }
        } else if type == "target_state" {
            let state = (obj["state"] as? String) ?? ""; let code = (obj["code"] as? String) ?? ""; let msg = (obj["error"] as? String) ?? ""; if state == "permission_denied" || code == "screen_recording_denied" { screenRecordingDenied = true; lastErrorCode = "screen_recording_denied"; decoder.stopAndFlush(generation: gen, removeDisplayedImage: true) }
            callbacks.onTargetState?(aid, state, code, msg)
        } else if type == "error" {
            let code = obj["code"] as? String ?? ""; let msg = obj["error"] as? String ?? ""; if code == "screen_recording_denied" && !screenRecordingDenied { screenRecordingDenied = true; decoder.stopAndFlush(generation: gen, removeDisplayedImage: true) }; if !code.isEmpty { lastErrorCode = code }; if error != msg { error = msg }; if connected { connected = false }; recordPreFrameFailure(code: code); callbacks.onServerError?(aid, code, msg, code != "screen_recording_denied")
        }
    }
}
struct DesktopV2PreviewKeyframe: Sendable {
    let codec: DesktopV2Codec
    let config: DesktopV2CodecConfig
    let payload: Data
}

private final class H264DecoderWorker: @unchecked Sendable {
    private let queue = DispatchQueue(label: "pebble.h264.decode", qos: .userInteractive); private let counterLock = NSLock(); private var frameCounter = 0; private var droppedCounter = 0; private var pendingFrameCount = 0; private var decodeMsSum: Double = 0; private var decodeMsCount: Int = 0; private var fastNeedKeyframe = true; private var lastKeyframeRequestAt: CFAbsoluteTime = 0
    private var latestPreviewSnapshot: DesktopV2PreviewKeyframe?
    private var pendingPreviewOnAttach: DesktopV2PreviewKeyframe?
    private weak var sidebarLayer: AVSampleBufferDisplayLayer?
    private weak var stageLayer: AVSampleBufferDisplayLayer?
    private var failedObserverToken: NSObjectProtocol?
    private weak var observedLayer: AVSampleBufferDisplayLayer?
    private var currentFirstFrameHandler: (@Sendable () -> Void)?; private var currentNeedKeyframeHandler: (@Sendable () -> Void)?; private var currentDecodeFailureHandler: (@Sendable (String) -> Void)?
    private var activeGeneration = 0
    private var connectTrace: DesktopConnectTrace? = nil
    private var formatDesc: CMVideoFormatDescription?; private var vpsData: Data?; private var spsData: Data?; private var ppsData: Data?
    private var cachedV2Codec: DesktopV2Codec?; private var cachedV2Config: DesktopV2CodecConfig?; private var cachedV2ConfigEpoch: UInt16 = 0
    private var lastV2KeyFrame: (header: DesktopV2FrameHeader, payload: Data)?; private var lastV1KeyPacket: Data?
    private var pendingReplayOnAttach = false; private var droppedInterFramesSinceLastKey = false; private var needKeyframe = true; private var reportedConnected = false; private var ptsCounter: Int64 = 0; private var fpsScale: Int32 = 30; private var activeLayer: AVSampleBufferDisplayLayer? { stageLayer ?? sidebarLayer }
    deinit {
        if let tok = failedObserverToken { NotificationCenter.default.removeObserver(tok) }
    }
    func snapshotV2Preview() -> DesktopV2PreviewKeyframe? {
        counterLock.lock(); defer { counterLock.unlock() }
        return latestPreviewSnapshot
    }
    private func renderPreviewKeyframe(_ preview: DesktopV2PreviewKeyframe, onto layer: AVSampleBufferDisplayLayer) {
        if buildV2FormatDesc(codec: preview.codec, config: preview.config, onDecodeFailure: { _ in }), let fmt = formatDesc {
            _ = enqueueZeroCopyAVCC(payload: preview.payload, formatDesc: fmt, isKey: true, onto: layer, onNeedKeyframe: {}, onDecodeFailure: { _ in })
            formatDesc = nil
        }
    }
    func attach(layer: AVSampleBufferDisplayLayer, owner: DesktopStreamOwner, onFirstFrame: @escaping @Sendable () -> Void, onNeedKeyframe: @escaping @Sendable () -> Void, onDecodeFailure: @escaping @Sendable (String) -> Void) {
        queue.async { [weak self] in
            guard let self else { return }; let prev = self.activeLayer; switch owner { case .stage: self.stageLayer = layer; case .sidebar: self.sidebarLayer = layer }; let next = self.activeLayer; self.installFailureObserverIfNeeded(for: next); if let next { if let preview = self.pendingPreviewOnAttach, self.lastV2KeyFrame == nil, !self.reportedConnected { self.pendingPreviewOnAttach = nil; self.renderPreviewKeyframe(preview, onto: next) }; if next !== prev || !self.reportedConnected || self.pendingReplayOnAttach { self.pendingReplayOnAttach = false; let firstFrame = self.currentFirstFrameHandler ?? onFirstFrame; let needKey = self.currentNeedKeyframeHandler ?? onNeedKeyframe; let decodeFail = self.currentDecodeFailureHandler ?? onDecodeFailure; self.replayCachedKeyframe(onto: next, onFirstFrame: firstFrame, onNeedKeyframe: needKey, onDecodeFailure: decodeFail) } }
        }
    }
    func detach(layer: AVSampleBufferDisplayLayer, owner: DesktopStreamOwner, onFirstFrame: @escaping @Sendable () -> Void, onNeedKeyframe: @escaping @Sendable () -> Void, onDecodeFailure: @escaping @Sendable (String) -> Void) {
        queue.async { [weak self] in
            guard let self else { return }; let prev = self.activeLayer
            switch owner {
            case .stage: if self.stageLayer === layer { self.stageLayer = nil }; case .sidebar: if self.sidebarLayer === layer { self.sidebarLayer = nil }
            }
            let next = self.activeLayer; self.installFailureObserverIfNeeded(for: next); if let next, next !== prev { let firstFrame = self.currentFirstFrameHandler ?? onFirstFrame; let needKey = self.currentNeedKeyframeHandler ?? onNeedKeyframe; let decodeFail = self.currentDecodeFailureHandler ?? onDecodeFailure; self.replayCachedKeyframe(onto: next, onFirstFrame: firstFrame, onNeedKeyframe: needKey, onDecodeFailure: decodeFail) }
        }
    }
    private func installFailureObserverIfNeeded(for layer: AVSampleBufferDisplayLayer?) {
        if observedLayer === layer && (layer == nil || failedObserverToken != nil) { return }; if let tok = failedObserverToken { NotificationCenter.default.removeObserver(tok); failedObserverToken = nil }; observedLayer = layer; guard let layer else { return }
        failedObserverToken = NotificationCenter.default.addObserver(forName: .AVSampleBufferDisplayLayerFailedToDecode, object: layer, queue: nil) { [weak self] note in
            let errDesc = (note.userInfo?[AVSampleBufferDisplayLayerFailedToDecodeNotificationErrorKey] as? NSError)?.localizedDescription ?? layer.sampleBufferRenderer.error?.localizedDescription ?? "AVSampleBufferDisplayLayer failed to decode"
            self?.queue.async { [weak self] in
                guard let self, self.activeLayer === layer else { return }; self.needKeyframe = true; self.setFastNeedKeyframe(true); layer.sampleBufferRenderer.flush(); self.currentDecodeFailureHandler?(errDesc)
            }
        }
    }
    private func replayCachedKeyframe(onto layer: AVSampleBufferDisplayLayer, onFirstFrame: @escaping @Sendable () -> Void, onNeedKeyframe: @escaping @Sendable () -> Void, onDecodeFailure: @escaping @Sendable (String) -> Void) {
        if let key = lastV2KeyFrame {
            if formatDesc == nil, let cfg = cachedV2Config, let codec = cachedV2Codec {
                if !buildV2FormatDesc(codec: codec, config: cfg, onDecodeFailure: onDecodeFailure) { return }
            }
            if let fmt = formatDesc {
                let ok = enqueueZeroCopyAVCC(payload: key.payload, formatDesc: fmt, isKey: true, onto: layer, onNeedKeyframe: onNeedKeyframe, onDecodeFailure: onDecodeFailure)
                if ok {
                    needKeyframe = false; if !reportedConnected { reportedConnected = true; onFirstFrame() }; if droppedInterFramesSinceLastKey { droppedInterFramesSinceLastKey = false; onNeedKeyframe() }; return
                }
            }
        } else if let pkt = lastV1KeyPacket {
            let ok = decodeAndEnqueueV1(pkt, onto: layer, trackStats: !reportedConnected, onFirstFrame: reportedConnected ? nil : onFirstFrame, onNeedKeyframe: onNeedKeyframe, onDecodeFailure: onDecodeFailure); if ok { needKeyframe = true; onNeedKeyframe(); return }
        }
        if activeGeneration > 0 { needKeyframe = true; onNeedKeyframe() }
    }
    func reset(generation: Int, fpsScale: Int32, removeDisplayedImage: Bool = true, initialPreview: DesktopV2PreviewKeyframe? = nil, trace: DesktopConnectTrace? = nil, onFirstFrame: (@Sendable () -> Void)? = nil, onNeedKeyframe: (@Sendable () -> Void)? = nil, onDecodeFailure: (@Sendable (String) -> Void)? = nil) {
        counterLock.lock(); frameCounter = 0; droppedCounter = 0; pendingFrameCount = 0; decodeMsSum = 0; decodeMsCount = 0; fastNeedKeyframe = true; lastKeyframeRequestAt = 0; latestPreviewSnapshot = nil; counterLock.unlock()
        queue.async { [weak self] in
            guard let self else { return }; self.activeGeneration = generation; self.connectTrace = trace; self.currentFirstFrameHandler = onFirstFrame; self.currentNeedKeyframeHandler = onNeedKeyframe; self.currentDecodeFailureHandler = onDecodeFailure; self.fpsScale = max(1, fpsScale); self.formatDesc = nil; self.vpsData = nil; self.spsData = nil; self.ppsData = nil; self.cachedV2Codec = nil; self.cachedV2Config = nil; self.cachedV2ConfigEpoch = 0; self.lastV2KeyFrame = nil; self.lastV1KeyPacket = nil; self.pendingReplayOnAttach = false; self.droppedInterFramesSinceLastKey = false; self.pendingPreviewOnAttach = initialPreview; self.needKeyframe = true; self.reportedConnected = false; self.ptsCounter = 0; self.lastKeyframeRequestAt = 0; if removeDisplayedImage && initialPreview == nil { self.stageLayer?.sampleBufferRenderer.flush(removingDisplayedImage: true, completionHandler: nil); self.sidebarLayer?.sampleBufferRenderer.flush(removingDisplayedImage: true, completionHandler: nil) } else { self.stageLayer?.sampleBufferRenderer.flush(); self.sidebarLayer?.sampleBufferRenderer.flush() }; if let preview = initialPreview, let layer = self.activeLayer { self.pendingPreviewOnAttach = nil; self.renderPreviewKeyframe(preview, onto: layer) }
        }
    }
    func stopAndFlush(generation: Int, removeDisplayedImage: Bool = true) {
        counterLock.lock(); frameCounter = 0; droppedCounter = 0; pendingFrameCount = 0; decodeMsSum = 0; decodeMsCount = 0; fastNeedKeyframe = true; lastKeyframeRequestAt = 0; latestPreviewSnapshot = nil; counterLock.unlock()
        queue.async { [weak self] in
            guard let self else { return }; self.activeGeneration = generation; self.connectTrace = nil; self.currentFirstFrameHandler = nil; self.currentNeedKeyframeHandler = nil; self.currentDecodeFailureHandler = nil; self.formatDesc = nil; self.vpsData = nil; self.spsData = nil; self.ppsData = nil; self.cachedV2Codec = nil; self.cachedV2Config = nil; self.cachedV2ConfigEpoch = 0; self.lastV2KeyFrame = nil; self.lastV1KeyPacket = nil; self.pendingReplayOnAttach = false; self.droppedInterFramesSinceLastKey = false; self.pendingPreviewOnAttach = nil; self.needKeyframe = true; self.reportedConnected = false
            if removeDisplayedImage {
                self.installFailureObserverIfNeeded(for: nil)
                self.stageLayer?.sampleBufferRenderer.stopRequestingMediaData()
                self.stageLayer?.sampleBufferRenderer.flush(removingDisplayedImage: true, completionHandler: nil)
                self.sidebarLayer?.sampleBufferRenderer.stopRequestingMediaData()
                self.sidebarLayer?.sampleBufferRenderer.flush(removingDisplayedImage: true, completionHandler: nil)
            } else {
                self.stageLayer?.sampleBufferRenderer.flush()
                self.sidebarLayer?.sampleBufferRenderer.flush()
            }
        }
    }
    func updateFPSScale(_ fps: Int32) {
        queue.async { [weak self] in self?.fpsScale = max(1, fps) }
    }
    func requestKeyframe() {
        counterLock.lock(); fastNeedKeyframe = true; counterLock.unlock(); queue.async { [weak self] in self?.needKeyframe = true }
    }
    private func setFastNeedKeyframe(_ value: Bool) { counterLock.lock(); fastNeedKeyframe = value; counterLock.unlock() }
    private func shouldRequestKeyframeLocked(minInterval: CFAbsoluteTime) -> Bool {
        let now = CFAbsoluteTimeGetCurrent(); guard now - lastKeyframeRequestAt >= minInterval else { return false }; lastKeyframeRequestAt = now; return true
    }
    private func requestKeyframeThrottled(_ handler: @escaping @Sendable () -> Void, minInterval: CFAbsoluteTime = 1.5) {
        counterLock.lock(); let shouldSend = shouldRequestKeyframeLocked(minInterval: minInterval); counterLock.unlock(); if shouldSend { handler() }
    }
    func drainFrameCount() -> Int { counterLock.lock(); let c = frameCounter; frameCounter = 0; counterLock.unlock(); return c }; func drainQoSStats() -> (decoded: Int, dropped: Int, queueDepth: Int, decodeMs: Double) { counterLock.lock(); let dec = frameCounter; let drp = droppedCounter; let qd = pendingFrameCount; let avgDecodeMs = decodeMsCount > 0 ? (decodeMsSum / Double(decodeMsCount) * 10.0).rounded() / 10.0 : 0.0; frameCounter = 0; droppedCounter = 0; decodeMsSum = 0; decodeMsCount = 0; counterLock.unlock(); return (dec, drp, qd, avgDecodeMs) }
    func enqueueV2Config(header: DesktopV2FrameHeader, config: DesktopV2CodecConfig, generation: Int, onConfigReady: (@Sendable (String, Int, Int) -> Void)? = nil, onDecodeFailure: @escaping @Sendable (String) -> Void) {
        queue.async { [weak self] in
            guard let self, self.activeGeneration == generation else { return }; let changed = self.cachedV2Config != config || self.cachedV2Codec != header.codec || self.cachedV2ConfigEpoch != header.streamEpoch; self.cachedV2Codec = header.codec; self.cachedV2Config = config; self.cachedV2ConfigEpoch = header.streamEpoch
            if changed {
                self.lastV2KeyFrame = nil; self.needKeyframe = true; self.setFastNeedKeyframe(true); if self.formatDesc != nil { self.activeLayer?.sampleBufferRenderer.flush() }
            }
            if self.buildV2FormatDesc(codec: header.codec, config: config, width: Int(header.width), height: Int(header.height), onDecodeFailure: onDecodeFailure) {
                onConfigReady?(header.codec.wireName, Int(header.width), Int(header.height))
            }
        }
    }
    func enqueueV2Frame(header: DesktopV2FrameHeader, payload: Data, generation: Int, onFirstFrame: @escaping @Sendable () -> Void, onFirstKeyframe: (@Sendable (Int) -> Void)? = nil, onNeedKeyframe: @escaping @Sendable () -> Void, onDecodeFailure: @escaping @Sendable (String) -> Void) {
        let isKey = header.flags.contains(.key); let byteLen = payload.count; counterLock.lock()
        if !isKey && (fastNeedKeyframe || pendingFrameCount >= 8) {
            let wasWaiting = fastNeedKeyframe; fastNeedKeyframe = true; droppedCounter += 1; let shouldRequest = shouldRequestKeyframeLocked(minInterval: wasWaiting ? 1.5 : 0.3); counterLock.unlock()
            queue.async { [weak self] in
                guard let self, self.activeGeneration == generation else { return }
                let _ = self.connectTrace?.recordPacket(msgType: "video_frame", isKey: false, bytes: byteLen, formatDescReady: self.formatDesc != nil, layerAttached: self.activeLayer != nil)
                self.connectTrace?.recordPreFrameDrop(reason: "non_keyframe", isKey: false, bytes: byteLen, formatDescReady: self.formatDesc != nil, layerAttached: self.activeLayer != nil)
                if shouldRequest {
                    self.needKeyframe = true; onNeedKeyframe()
                }
            }
            return
        }
        if isKey { fastNeedKeyframe = false; lastKeyframeRequestAt = 0 }; pendingFrameCount += 1; counterLock.unlock()
        queue.async { [weak self] in
            guard let self else { return }
            defer {
                self.counterLock.lock(); if self.pendingFrameCount > 0 { self.pendingFrameCount -= 1 }; self.counterLock.unlock()
            }
            guard self.activeGeneration == generation else { return }; let isIdle = header.flags.contains(.idleHeartbeat)
            let isFirstKF = self.connectTrace?.recordPacket(msgType: "video_frame", isKey: isKey, bytes: byteLen, formatDescReady: self.formatDesc != nil, layerAttached: self.activeLayer != nil) ?? false
            if isFirstKF { onFirstKeyframe?(byteLen) }
            guard DesktopV2CodecConfig.validateAVCCAccessUnit(payload) else {
                onDecodeFailure("Invalid AVCC/HVCC access unit framing"); return
            }
            if isKey {
                self.lastV2KeyFrame = (header, payload)
                self.droppedInterFramesSinceLastKey = false
                if let cfg = self.cachedV2Config, let codec = self.cachedV2Codec {
                    self.counterLock.lock()
                    self.latestPreviewSnapshot = DesktopV2PreviewKeyframe(codec: codec, config: cfg, payload: payload)
                    self.counterLock.unlock()
                }
            }
            if self.needKeyframe && !isKey {
                self.connectTrace?.recordPreFrameDrop(reason: "non_keyframe", isKey: false, bytes: byteLen, formatDescReady: self.formatDesc != nil, layerAttached: self.activeLayer != nil)
                self.setFastNeedKeyframe(true); self.requestKeyframeThrottled(onNeedKeyframe, minInterval: 1.5); return
            }
            if self.formatDesc == nil, let cfg = self.cachedV2Config, let codec = self.cachedV2Codec {
                if !self.buildV2FormatDesc(codec: codec, config: cfg, width: Int(header.width), height: Int(header.height), onDecodeFailure: onDecodeFailure) { return }
            }
            guard let fmt = self.formatDesc else {
                self.connectTrace?.recordPreFrameDrop(reason: "format_desc_nil", isKey: isKey, bytes: byteLen, formatDescReady: false, layerAttached: self.activeLayer != nil)
                if isKey { self.needKeyframe = true; self.setFastNeedKeyframe(true); self.requestKeyframeThrottled(onNeedKeyframe) }; return
            }
            guard let layer = self.activeLayer else {
                self.connectTrace?.recordPreFrameDrop(reason: "layer_nil", isKey: isKey, bytes: byteLen, formatDescReady: true, layerAttached: false)
                if !isKey { self.droppedInterFramesSinceLastKey = true }
                self.pendingReplayOnAttach = true; return
            }; self.installFailureObserverIfNeeded(for: layer); if isKey && header.flags.contains(.discontinuity) { layer.sampleBufferRenderer.flush() }; let ok = self.enqueueZeroCopyAVCC(payload: payload, formatDesc: fmt, isKey: isKey, onto: layer, onNeedKeyframe: onNeedKeyframe, onDecodeFailure: onDecodeFailure)
            if ok {
                self.needKeyframe = false; if !isIdle { self.counterLock.lock(); self.frameCounter += 1; self.counterLock.unlock() }; if !self.reportedConnected { self.reportedConnected = true; onFirstFrame() }
            }
        }
    }
    @discardableResult private func buildV2FormatDesc(codec: DesktopV2Codec, config: DesktopV2CodecConfig, width: Int = 0, height: Int = 0, onDecodeFailure: @escaping @Sendable (String) -> Void) -> Bool {
        let paramDatas = config.paramSets.map(\.data).filter { !$0.isEmpty }; guard !paramDatas.isEmpty else { connectTrace?.recordCodecConfig(codec: codec.wireName, paramSetCount: 0, osStatus: -1, width: width, height: height); onDecodeFailure("CodecConfig missing parameter sets"); return false }
        switch codec {
        case .h264: guard paramDatas.count >= 2 else { connectTrace?.recordCodecConfig(codec: codec.wireName, paramSetCount: paramDatas.count, osStatus: -1, width: width, height: height); onDecodeFailure("H.264 CodecConfig requires SPS and PPS"); return false }; let status = createH264FormatDesc(paramSets: paramDatas); connectTrace?.recordCodecConfig(codec: codec.wireName, paramSetCount: paramDatas.count, osStatus: status, width: width, height: height); if status != noErr { onDecodeFailure("CMVideoFormatDescriptionCreateFromH264ParameterSets failed (OSStatus \(status))"); return false }; return true; case .hevc: guard paramDatas.count >= 3 else { connectTrace?.recordCodecConfig(codec: codec.wireName, paramSetCount: paramDatas.count, osStatus: -1, width: width, height: height); onDecodeFailure("HEVC CodecConfig requires VPS, SPS, and PPS"); return false }; let status = createHEVCFormatDesc(paramSets: paramDatas); connectTrace?.recordCodecConfig(codec: codec.wireName, paramSetCount: paramDatas.count, osStatus: status, width: width, height: height); if status != noErr { onDecodeFailure("CMVideoFormatDescriptionCreateFromHEVCParameterSets failed (OSStatus \(status))"); return false }; return true; case .jpeg: return true
        }
    }
    private func createH264FormatDesc(paramSets: [Data]) -> OSStatus {
    var newDesc: CMVideoFormatDescription?
        let status = withParameterSetPointers(paramSets) { ptrs, sizes in CMVideoFormatDescriptionCreateFromH264ParameterSets(allocator: kCFAllocatorDefault, parameterSetCount: paramSets.count, parameterSetPointers: ptrs, parameterSetSizes: sizes, nalUnitHeaderLength: 4, formatDescriptionOut: &newDesc) }; if status == noErr, let newDesc { formatDesc = newDesc }; return status
    }
    private func createHEVCFormatDesc(paramSets: [Data]) -> OSStatus {
    var newDesc: CMVideoFormatDescription?
        let status = withParameterSetPointers(paramSets) { ptrs, sizes in CMVideoFormatDescriptionCreateFromHEVCParameterSets(allocator: kCFAllocatorDefault, parameterSetCount: paramSets.count, parameterSetPointers: ptrs, parameterSetSizes: sizes, nalUnitHeaderLength: 4, extensions: nil, formatDescriptionOut: &newDesc) }; if status == noErr, let newDesc { formatDesc = newDesc }; return status
    }
    private func withParameterSetPointers(_ datas: [Data], _ body: (UnsafePointer<UnsafePointer<UInt8>>, UnsafePointer<Int>) -> OSStatus) -> OSStatus {
        let nsDatas = datas.map { $0 as NSData }; var pointers: [UnsafePointer<UInt8>] = []; var sizes: [Int] = []; pointers.reserveCapacity(nsDatas.count); sizes.reserveCapacity(nsDatas.count); for d in nsDatas { pointers.append(d.bytes.assumingMemoryBound(to: UInt8.self)); sizes.append(d.length) }
        return withExtendedLifetime(nsDatas) {
            pointers.withUnsafeBufferPointer { ptrBuf in
                sizes.withUnsafeBufferPointer { sizeBuf in
                    guard let pBase = ptrBuf.baseAddress, let sBase = sizeBuf.baseAddress else { return -1 }; return body(pBase, sBase)
                }
            }
        }
    }
    private func enqueueZeroCopyAVCC(payload: Data, formatDesc: CMVideoFormatDescription, isKey: Bool, onto layer: AVSampleBufferDisplayLayer, onNeedKeyframe: @escaping @Sendable () -> Void, onDecodeFailure: @escaping @Sendable (String) -> Void) -> Bool {
        let totalLen = payload.count; guard totalLen > 0 else { return false }; let nsData = payload as NSData; let retained = Unmanaged.passRetained(nsData).toOpaque()
        var customSource = CMBlockBufferCustomBlockSource(
            version: kCMBlockBufferCustomBlockSourceVersion,
            AllocateBlock: nil,
            FreeBlock: { refCon, _, _ in
                if let refCon { Unmanaged<NSData>.fromOpaque(refCon).release() }
            },
            refCon: retained
        )
    var blockBuf: CMBlockBuffer?
        let bStatus = CMBlockBufferCreateWithMemoryBlock(allocator: kCFAllocatorDefault, memoryBlock: UnsafeMutableRawPointer(mutating: nsData.bytes), blockLength: totalLen, blockAllocator: nil, customBlockSource: &customSource, offsetToData: 0, dataLength: totalLen, flags: 0, blockBufferOut: &blockBuf); guard bStatus == noErr, let blockBuf else { Unmanaged<NSData>.fromOpaque(retained).release(); onDecodeFailure("CMBlockBufferCreateWithMemoryBlock failed (OSStatus \(bStatus))"); return false }; return enqueueBlockBuffer(blockBuf, totalLen: totalLen, formatDesc: formatDesc, isKey: isKey, onto: layer, onNeedKeyframe: onNeedKeyframe, onDecodeFailure: onDecodeFailure)
    }
    private func enqueueBlockBuffer(_ blockBuf: CMBlockBuffer, totalLen: Int, formatDesc: CMVideoFormatDescription, isKey: Bool, onto layer: AVSampleBufferDisplayLayer, onNeedKeyframe: @escaping @Sendable () -> Void, onDecodeFailure: @escaping @Sendable (String) -> Void) -> Bool {
        let decodeStart = CACurrentMediaTime()
        ptsCounter += 1; var timing = CMSampleTimingInfo(duration: CMTime(value: 1, timescale: fpsScale), presentationTimeStamp: CMTime(value: ptsCounter, timescale: fpsScale), decodeTimeStamp: .invalid); var sampleSize = totalLen
    var sampleBuf: CMSampleBuffer?
        let sStatus = CMSampleBufferCreateReady(allocator: kCFAllocatorDefault, dataBuffer: blockBuf, formatDescription: formatDesc, sampleCount: 1, sampleTimingEntryCount: 1, sampleTimingArray: &timing, sampleSizeEntryCount: 1, sampleSizeArray: &sampleSize, sampleBufferOut: &sampleBuf); guard sStatus == noErr, let sampleBuf else { onDecodeFailure("CMSampleBufferCreateReady failed (OSStatus \(sStatus))"); return false }
        if let attachments = CMSampleBufferGetSampleAttachmentsArray(sampleBuf, createIfNecessary: true) {
            let dict = unsafeBitCast(CFArrayGetValueAtIndex(attachments, 0), to: CFMutableDictionary.self); CFDictionarySetValue(dict, Unmanaged.passUnretained(kCMSampleAttachmentKey_DisplayImmediately).toOpaque(), Unmanaged.passUnretained(kCFBooleanTrue).toOpaque()); if !isKey { CFDictionarySetValue(dict, Unmanaged.passUnretained(kCMSampleAttachmentKey_NotSync).toOpaque(), Unmanaged.passUnretained(kCFBooleanTrue).toOpaque()) }
        }
        let renderer = layer.sampleBufferRenderer
        if renderer.status == .failed {
            let desc = renderer.error?.localizedDescription ?? "AVSampleBufferDisplayLayer status failed"; renderer.flush(); onDecodeFailure(desc); if !isKey { needKeyframe = true; setFastNeedKeyframe(true); requestKeyframeThrottled(onNeedKeyframe); return false }
        } else if renderer.requiresFlushToResumeDecoding {
            renderer.flush(); if !isKey { needKeyframe = true; setFastNeedKeyframe(true); requestKeyframeThrottled(onNeedKeyframe); return false }
        } else if !renderer.isReadyForMoreMediaData {
            if isKey { renderer.flush() } else { counterLock.lock(); droppedCounter += 1; fastNeedKeyframe = true; counterLock.unlock(); needKeyframe = true; requestKeyframeThrottled(onNeedKeyframe); return false }
        }
        renderer.enqueue(sampleBuf); let elapsedMs = max(0.0, (CACurrentMediaTime() - decodeStart) * 1000.0); counterLock.lock(); decodeMsSum += elapsedMs; decodeMsCount += 1; counterLock.unlock(); if renderer.status == .failed { let desc = renderer.error?.localizedDescription ?? "AVSampleBufferDisplayLayer failed after enqueue"; renderer.flush(); needKeyframe = true; setFastNeedKeyframe(true); onDecodeFailure(desc); requestKeyframeThrottled(onNeedKeyframe); return false }; return true
    }
    func enqueueV1Packet(_ packet: Data, generation: Int, onFirstFrame: @escaping @Sendable () -> Void, onNeedKeyframe: @escaping @Sendable () -> Void, onDecodeFailure: @escaping @Sendable (String) -> Void) {
        queue.async { [weak self] in
            guard let self, self.activeGeneration == generation else { return }; guard packet.count > 2 else { return }; let kind = packet[packet.startIndex]; let isKey = (kind == 0x02 || kind == 0x04); let _ = self.connectTrace?.recordPacket(msgType: "v1_video", isKey: isKey, bytes: packet.count, formatDescReady: self.formatDesc != nil, layerAttached: self.activeLayer != nil); if isKey { self.lastV1KeyPacket = packet }; guard let layer = self.activeLayer else { self.connectTrace?.recordPreFrameDrop(reason: "layer_nil", isKey: isKey, bytes: packet.count, formatDescReady: self.formatDesc != nil, layerAttached: false); self.pendingReplayOnAttach = true; return }; self.installFailureObserverIfNeeded(for: layer); _ = self.decodeAndEnqueueV1(packet, onto: layer, trackStats: true, onFirstFrame: onFirstFrame, onNeedKeyframe: onNeedKeyframe, onDecodeFailure: onDecodeFailure)
        }
    }
    @discardableResult private func decodeAndEnqueueV1(_ packet: Data, onto layer: AVSampleBufferDisplayLayer, trackStats: Bool, onFirstFrame: (@Sendable () -> Void)?, onNeedKeyframe: @escaping @Sendable () -> Void, onDecodeFailure: @escaping @Sendable (String) -> Void) -> Bool {
        guard packet.count > 2 else { return false }; let kind = packet[packet.startIndex]; guard kind == 0x02 || kind == 0x03 || kind == 0x04 || kind == 0x05 else { return false }; let isKey = (kind == 0x02 || kind == 0x04); let isHEVC = (kind == 0x04 || kind == 0x05); if trackStats && needKeyframe && !isKey { return false }; let payload = packet.dropFirst(); let naluRanges = parseAnnexBNALURanges(payload); if naluRanges.isEmpty { return false }; var sliceRanges: [Range<Data.Index>] = []; sliceRanges.reserveCapacity(naluRanges.count); var vpsChanged = false; var spsChanged = false; var ppsChanged = false
        for range in naluRanges {
            guard !range.isEmpty else { continue }; let first = payload[range.lowerBound]
            if isHEVC {
                let nalType = (first >> 1) & 0x3F
                switch nalType {
                case 32: let nalu = payload[range]; if vpsData != nalu { vpsData = Data(nalu); vpsChanged = true }; case 33: let nalu = payload[range]; if spsData != nalu { spsData = Data(nalu); spsChanged = true }; case 34: let nalu = payload[range]; if ppsData != nalu { ppsData = Data(nalu); ppsChanged = true }; case 0...9, 16...21: sliceRanges.append(range); default: break
                }
            } else {
                let nalType = first & 0x1F
                switch nalType {
                case 7: let nalu = payload[range]; if spsData != nalu { spsData = Data(nalu); spsChanged = true }; case 8: let nalu = payload[range]; if ppsData != nalu { ppsData = Data(nalu); ppsChanged = true }; case 5, 1: sliceRanges.append(range); default: break
                }
            }
        }
        if isHEVC {
            if isKey, (formatDesc == nil || vpsChanged || spsChanged || ppsChanged), let vps = vpsData, let sps = spsData, let pps = ppsData {
                if formatDesc != nil { layer.sampleBufferRenderer.flush() }; let status = createHEVCFormatDesc(paramSets: [vps, sps, pps]); if status != noErr { onDecodeFailure("CMVideoFormatDescriptionCreateFromHEVCParameterSets failed (OSStatus \(status))"); return false }
            }
        } else {
            if isKey, (formatDesc == nil || spsChanged || ppsChanged), let sps = spsData, let pps = ppsData {
                if formatDesc != nil { layer.sampleBufferRenderer.flush() }; let status = createH264FormatDesc(paramSets: [sps, pps]); if status != noErr { onDecodeFailure("CMVideoFormatDescriptionCreateFromH264ParameterSets failed (OSStatus \(status))"); return false }
            }
        }
        guard !sliceRanges.isEmpty, let fmt = formatDesc else { return false }; var totalLen = 0; for r in sliceRanges { totalLen += 4 + r.count }; var avcc = Data(capacity: totalLen)
        for r in sliceRanges {
            var lenBE = UInt32(r.count).bigEndian; withUnsafeBytes(of: &lenBE) { avcc.append(contentsOf: $0) }; avcc.append(payload[r])
        }
        if enqueueZeroCopyAVCC(payload: avcc, formatDesc: fmt, isKey: isKey, onto: layer, onNeedKeyframe: onNeedKeyframe, onDecodeFailure: onDecodeFailure) {
            if isKey { lastV1KeyPacket = packet }
            if trackStats {
                needKeyframe = false; counterLock.lock(); frameCounter += 1; counterLock.unlock(); if !reportedConnected { reportedConnected = true; onFirstFrame?() }
            }
            return true
        }
        return false
    }
}
private enum DesktopPreviewDiskCache {
    private static let lock = NSLock()
    nonisolated(unsafe) private static var dirCreated = false
    private static let cacheDirectory: URL? = {
        guard let base = FileManager.default.urls(for: .cachesDirectory, in: .userDomainMask).first else { return nil }
        return base.appendingPathComponent("pebble-desktop-previews", isDirectory: true)
    }()
    private static func encodeBase64URLFilename(_ target: String) -> String {
        var encoded = Data(target.utf8).base64EncodedData()
        var outCount = encoded.count
        encoded.withUnsafeMutableBytes { raw in
            guard let ptr = raw.bindMemory(to: UInt8.self).baseAddress else { return }
            while outCount > 0 && ptr[outCount - 1] == 0x3D { // '='
                outCount -= 1
            }
            for i in 0..<outCount {
                let b = ptr[i]
                if b == 0x2B { ptr[i] = 0x2D }      // '+' -> '-'
                else if b == 0x2F { ptr[i] = 0x5F } // '/' -> '_'
            }
        }
        return String(decoding: encoded.prefix(outCount), as: UTF8.self)
    }
    private static func fileURL(for target: String) -> URL? {
        guard !target.isEmpty, let dir = cacheDirectory else { return nil }
        return dir.appendingPathComponent("\(encodeBase64URLFilename(target)).jpg")
    }
    static func load(target: String) -> PlatformImage? {
        guard let url = fileURL(for: target), let data = try? Data(contentsOf: url), !data.isEmpty else { return nil }
        return decodePlatformImageSync(from: data)
    }
    static func save(target: String, jpegData: Data) {
        guard !jpegData.isEmpty, let dir = cacheDirectory, let url = fileURL(for: target) else { return }
        lock.lock()
        let needsCreate = !dirCreated
        lock.unlock()
        if needsCreate {
            try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
            lock.lock()
            dirCreated = true
            lock.unlock()
        }
        try? jpegData.write(to: url, options: .atomic)
    }
}
@MainActor @Observable
final class DesktopStreamHub {
    let controller = H264StreamController(); let controlClient = DesktopControlClient(); var cachedFallbackTarget = ""
    var cachedFallbackImage: PlatformImage?; var cachedFallbackMeta: H264StreamMeta?
    var previewImagesByTarget: [String: PlatformImage] = [:]
    private struct Lease: Equatable { var target: String; var codec: String; var preset: String; var fps: Int = 0; var isV2: Bool; var viewOnly: Bool = false; var trackFPS: Bool; var reconnectGen: Int = 0 }; @ObservationIgnored private var leases: [DesktopStreamOwner: Lease] = [:]; @ObservationIgnored private var activeTarget = ""; @ObservationIgnored private var activeCodec = ""; @ObservationIgnored private var activePreset = ""; @ObservationIgnored private var activeFPS = 0; @ObservationIgnored private var activeIsV2 = false; @ObservationIgnored private var activeViewOnly = false; @ObservationIgnored private var activeBaseURL = ""; @ObservationIgnored private var activeAuthToken = ""; @ObservationIgnored private var activeReconnectGen = 0
    @ObservationIgnored private var stopGraceTask: Task<Void, Never>?
    @ObservationIgnored private var prewarmTimeoutTask: Task<Void, Never>?
    @ObservationIgnored private var prewarmActive = false
    @ObservationIgnored private var leaseEpoch: Int = 0
    @ObservationIgnored private var cachedPreviewByTarget: [String: DesktopV2PreviewKeyframe] = [:]
    @ObservationIgnored private var loadedDiskPreviewTargets: Set<String> = []
    private func saveCurrentPreviewIfAvailable() {
        guard !activeTarget.isEmpty, let preview = controller.snapshotV2Preview() else { return }
        if cachedPreviewByTarget.count >= 8 && cachedPreviewByTarget[activeTarget] == nil, let firstKey = cachedPreviewByTarget.keys.first {
            cachedPreviewByTarget.removeValue(forKey: firstKey)
        }
        cachedPreviewByTarget[activeTarget] = preview
    }
    func cachePreviewImage(target: String, image: PlatformImage, jpegData: Data? = nil) {
        let clean = target.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !clean.isEmpty else { return }
        if previewImagesByTarget.count >= 12 && previewImagesByTarget[clean] == nil, let firstKey = previewImagesByTarget.keys.first {
            previewImagesByTarget.removeValue(forKey: firstKey)
        }
        previewImagesByTarget[clean] = image
        loadedDiskPreviewTargets.insert(clean)
        if let jpegData, !jpegData.isEmpty {
            Task.detached(priority: .utility) { DesktopPreviewDiskCache.save(target: clean, jpegData: jpegData) }
        }
    }
    func cachedPreviewImage(for target: String) -> PlatformImage? {
        let clean = target.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !clean.isEmpty else { return nil }
        if let img = previewImagesByTarget[clean] { return img }
        if cachedFallbackTarget == clean, let img = cachedFallbackImage { return img }
        return nil
    }
    func hasCachedPreview(for target: String) -> Bool {
        let clean = target.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !clean.isEmpty else { return false }
        return cachedPreviewByTarget[clean] != nil || cachedPreviewImage(for: clean) != nil
    }
    func loadDiskPreviewIfNeeded(for target: String) {
        let clean = target.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !clean.isEmpty, previewImagesByTarget[clean] == nil, !loadedDiskPreviewTargets.contains(clean) else { return }
        loadedDiskPreviewTargets.insert(clean)
        Task.detached(priority: .userInitiated) { [weak self] in
            guard let img = DesktopPreviewDiskCache.load(target: clean) else { return }
            await MainActor.run { [weak self] in
                guard let self, self.previewImagesByTarget[clean] == nil else { return }
                self.previewImagesByTarget[clean] = img
            }
        }
    }
    func canAdoptPrewarm(hub: HubStore, target: String, codec: String, isV2: Bool, viewOnly: Bool) -> Bool {
        prewarmActive && controller.isAlive && activeTarget == target && activeCodec == codec && activeIsV2 == isV2 && activeViewOnly == viewOnly && activeBaseURL == hub.baseURL && activeAuthToken == hub.authToken
    }
    func cancelPrewarm() {
        prewarmActive = false
        prewarmTimeoutTask?.cancel()
        prewarmTimeoutTask = nil
    }
    func prewarm(hub: HubStore, target: String, codec: String, preset: String, isV2: Bool, viewOnly: Bool, tier: String) {
        guard !hub.baseURL.isEmpty, !target.isEmpty else { return }
        stopGraceTask?.cancel(); stopGraceTask = nil
        if controller.isAlive && activeTarget == target && activeCodec == codec && activeIsV2 == isV2 && activeViewOnly == viewOnly && activeBaseURL == hub.baseURL && activeAuthToken == hub.authToken {
            return
        }
        saveCurrentPreviewIfAvailable()
        let resolvedTraceId = DesktopSessionTiming.makeTraceId()
        let req: URLRequest?
        if isV2 {
            req = hub.makeDesktopV2VideoWSRequest(target: target, preset: preset, codec: codec, viewOnly: viewOnly, traceId: resolvedTraceId)
        } else {
            let reqPreset = preset == "auto" ? nil : preset
            req = hub.makeDesktopWSRequest(target: target, preset: reqPreset, codec: codec, viewOnly: viewOnly, traceId: resolvedTraceId)
        }
        guard let req else { return }
        let preview = isV2 ? cachedPreviewByTarget[target] : nil
        activeTarget = target; activeCodec = codec; activePreset = preset; activeIsV2 = isV2; activeViewOnly = viewOnly; activeBaseURL = hub.baseURL; activeAuthToken = hub.authToken; activeReconnectGen = 0
        prewarmActive = true
        prewarmTimeoutTask?.cancel()
        prewarmTimeoutTask = Task { [weak self] in
            try? await Task.sleep(nanoseconds: 5_000_000_000)
            guard let self, !Task.isCancelled, self.prewarmActive, self.leases.isEmpty else { return }
            self.stopVideoOnly(clearImage: false)
        }
        controller.start(request: req, isV2: isV2, attemptId: 0, trackFPS: false, preserveDisplayedFrame: false, initialPreview: preview, traceId: resolvedTraceId, target: target, tier: tier)
    }
    @discardableResult func acquire(owner: DesktopStreamOwner, hub: HubStore, target: String, codec: String, preset: String, fps: Int = 0, isV2: Bool = false, viewOnly: Bool = false, trackFPS: Bool, reconnectGen: Int = 0, attemptId: Int = 0, preserveDisplayedFrame: Bool = false, traceId: String = "", tier: String = "", callbacks: DesktopStreamCallbacks = DesktopStreamCallbacks()) -> (traceId: String, startedAt: CFAbsoluteTime)? { leaseEpoch &+= 1; stopGraceTask?.cancel(); stopGraceTask = nil; leases[owner] = Lease(target: target, codec: codec, preset: preset, fps: fps, isV2: isV2, viewOnly: viewOnly, trackFPS: trackFPS, reconnectGen: reconnectGen); return reconcile(hub: hub, attemptId: attemptId, preserveDisplayedFrame: preserveDisplayedFrame, traceId: traceId, tier: tier, callbacks: callbacks) }
    func release(owner: DesktopStreamOwner, hub: HubStore? = nil, immediate: Bool = false, clearImage: Bool = false) {
        leases.removeValue(forKey: owner)
        if !leases.isEmpty {
            if let hub { _ = reconcile(hub: hub) }; return
        }
        if immediate { stopVideoOnly(clearImage: clearImage); return }; stopGraceTask?.cancel()
        stopGraceTask = Task { [weak self] in
            try? await Task.sleep(nanoseconds: 500_000_000); guard let self, !Task.isCancelled, self.leases.isEmpty else { return }; self.stopVideoOnly(clearImage: clearImage)
        }
    }
    func stopVideoOnly(clearImage: Bool = false) { saveCurrentPreviewIfAvailable(); stopGraceTask?.cancel(); stopGraceTask = nil; prewarmTimeoutTask?.cancel(); prewarmTimeoutTask = nil; prewarmActive = false; leases.removeAll(); activeTarget = ""; activeCodec = ""; activePreset = ""; activeFPS = 0; activeIsV2 = false; activeViewOnly = false; activeBaseURL = ""; activeAuthToken = ""; activeReconnectGen = 0; controller.stop(clearDisplayedImage: clearImage) }; func stopNow() { stopVideoOnly(clearImage: true); controlClient.disconnect() }
    func stopNowDeferred() {
        let epoch = leaseEpoch; stopGraceTask?.cancel(); stopGraceTask = nil
        Task { @MainActor [weak self] in
            await Task.yield()
            guard let self, self.leaseEpoch == epoch else { return }
            self.stopNow()
        }
    }
    func cacheFallbackFrame(target: String, image: PlatformImage, meta: H264StreamMeta?, jpegData: Data? = nil) {
        cachedFallbackTarget = target; cachedFallbackImage = image; if let meta { cachedFallbackMeta = meta }
        cachePreviewImage(target: target, image: image, jpegData: jpegData)
    }
    func cachedFallback(for target: String) -> (image: PlatformImage, meta: H264StreamMeta?)? {
        guard cachedFallbackTarget == target, let img = cachedFallbackImage else { return nil }; return (img, cachedFallbackMeta)
    }
    func clearFallbackCache() { cachedFallbackTarget = ""; cachedFallbackImage = nil; cachedFallbackMeta = nil; cachedPreviewByTarget.removeAll(); previewImagesByTarget.removeAll(); loadedDiskPreviewTargets.removeAll() }
    func releaseIdleResources() {
        if leases.isEmpty && !prewarmActive && !controller.isRunning {
            clearFallbackCache()
            controller.releaseIdleResources()
            return
        }
        let keep = activeTarget
        if !keep.isEmpty {
            previewImagesByTarget = previewImagesByTarget.filter { $0.key == keep }
            cachedPreviewByTarget = cachedPreviewByTarget.filter { $0.key == keep }
            loadedDiskPreviewTargets = loadedDiskPreviewTargets.intersection([keep])
        } else {
            previewImagesByTarget.removeAll()
            cachedPreviewByTarget.removeAll()
            loadedDiskPreviewTargets.removeAll()
        }
        if cachedFallbackTarget != keep {
            cachedFallbackTarget = ""
            cachedFallbackImage = nil
            cachedFallbackMeta = nil
        }
    }
    @discardableResult private func reconcile(hub: HubStore, attemptId: Int = 0, preserveDisplayedFrame: Bool = false, traceId: String = "", tier: String = "", callbacks: DesktopStreamCallbacks = DesktopStreamCallbacks()) -> (traceId: String, startedAt: CFAbsoluteTime)? {
        guard let win = leases[.stage] ?? leases[.sidebar] else { stopVideoOnly(clearImage: false); return nil }
        if prewarmActive && controller.isAlive && activeTarget == win.target && activeCodec == win.codec && activeIsV2 == win.isV2 && activeViewOnly == win.viewOnly && activeBaseURL == hub.baseURL && activeAuthToken == hub.authToken {
            prewarmActive = false; prewarmTimeoutTask?.cancel(); prewarmTimeoutTask = nil; activeReconnectGen = win.reconnectGen
            if activePreset != win.preset || activeFPS != win.fps { activePreset = win.preset; activeFPS = win.fps; controller.setPreset(win.preset, fps: win.fps) }
            return controller.adopt(attemptId: attemptId, trackFPS: win.trackFPS, callbacks: callbacks)
        }
        let canReuse = controller.isAlive && activeTarget == win.target && activeCodec == win.codec && activeIsV2 == win.isV2 && activeViewOnly == win.viewOnly && activeBaseURL == hub.baseURL && activeAuthToken == hub.authToken && activeReconnectGen == win.reconnectGen
        if canReuse {
            controller.setTrackFPS(win.trackFPS); if activePreset != win.preset || activeFPS != win.fps { activePreset = win.preset; activeFPS = win.fps; controller.setPreset(win.preset, fps: win.fps) }; return nil
        }
        prewarmActive = false; prewarmTimeoutTask?.cancel(); prewarmTimeoutTask = nil
        saveCurrentPreviewIfAvailable()
        let resolvedTraceId = traceId.isEmpty ? DesktopSessionTiming.makeTraceId() : traceId
        let req: URLRequest?
        if win.isV2 { req = hub.makeDesktopV2VideoWSRequest(target: win.target, preset: win.preset, codec: win.codec, viewOnly: win.viewOnly, traceId: resolvedTraceId, fps: win.fps) } else { let reqPreset = win.preset == "auto" ? nil : win.preset; req = hub.makeDesktopWSRequest(target: win.target, preset: reqPreset, codec: win.codec, viewOnly: win.viewOnly, traceId: resolvedTraceId) }; guard let req else { stopVideoOnly(clearImage: !preserveDisplayedFrame); return nil }; let preview = win.isV2 ? cachedPreviewByTarget[win.target] : nil; activeTarget = win.target; activeCodec = win.codec; activePreset = win.preset; activeFPS = win.fps; activeIsV2 = win.isV2; activeViewOnly = win.viewOnly; activeBaseURL = hub.baseURL; activeAuthToken = hub.authToken; activeReconnectGen = win.reconnectGen; controller.start(request: req, isV2: win.isV2, attemptId: attemptId, trackFPS: win.trackFPS, preserveDisplayedFrame: preserveDisplayedFrame, initialPreview: preview, traceId: resolvedTraceId, target: win.target, tier: tier, callbacks: callbacks)
        return nil
    }
}
func parseAnnexBNALURanges(_ data: Data) -> [Range<Data.Index>] {
    var out: [Range<Data.Index>] = []
    let base = data.startIndex
    data.withUnsafeBytes { raw in
        guard let ptr = raw.bindMemory(to: UInt8.self).baseAddress else { return }
        let n = raw.count
        guard n >= 3 else { return }
        var searchFrom = 2
        var scanFloor = 0
        var naluStart = -1
        while searchFrom < n {
            guard let hit = memchr(ptr + searchFrom, 0x01, n - searchFrom) else { break }
            let pos = ptr.distance(to: UnsafePointer(hit.assumingMemoryBound(to: UInt8.self)))
            if pos >= scanFloor &+ 2 && ptr[pos &- 1] == 0 && ptr[pos &- 2] == 0 {
                let scStart = (pos >= scanFloor &+ 3 && ptr[pos &- 3] == 0) ? (pos &- 3) : (pos &- 2)
                if naluStart >= 0 && scStart > naluStart {
                    out.append((base &+ naluStart)..<(base &+ scStart))
                }
                let nextStart = pos &+ 1
                naluStart = nextStart
                scanFloor = nextStart
                searchFrom = nextStart &+ 2
            } else {
                searchFrom = pos &+ 1
            }
        }
        if naluStart >= 0 && n > naluStart {
            out.append((base &+ naluStart)..<(base &+ n))
        }
    }
    return out
}
struct HubDesktopStageSurface: View {
    let controller: H264StreamController; var isActive: Bool = true; var readOnly: Bool = false; var captureShortcuts: Bool = false; var captureSystemShortcuts: Bool = false; var suppressStandaloneCommand: Bool = false; var remoteCursorShape: DesktopStageCursorShape = .default; var gestureMode: DesktopGestureMode = .platformDefault; var relativeMouseMode: Bool = false; var inputResetSeq: Int = 0; var onRelativeMouseModeChange: ((Bool) -> Void)? = nil; var onLoupeChange: ((DesktopPrecisionLoupeState?) -> Void)? = nil; let isFramePolling: Bool; let fallbackImage: PlatformImage?; var previewImage: PlatformImage? = nil; var isShowingPreviewOnly: Bool = false; let boxSize: CGSize; var imageSize: CGSize? = nil; @Binding var viewport: DesktopViewportState; var pointerMode: DesktopPointerMode = .directTouch; @Binding var virtualCursor: DesktopVirtualCursorState
    let mapPoint: (CGPoint, CGSize, Bool) -> DesktopMappedPoint?; let mapNormalizedPoint: (Double, Double) -> DesktopMappedPoint?
    let onInput: ([String: Any]) -> Void; var onBlur: (() -> Void)? = nil; var onFocus: (() -> Void)? = nil; var onReadOnlyTap: (() -> Void)? = nil; var readOnlyLabel: String? = nil; var onTapFeedback: ((CGPoint, Bool) -> Void)? = nil; var keyboardBottomInset: CGFloat = 0; var excludedHitRects: [CGRect] = []; var onThreeFingerTap: (() -> Void)? = nil
    private var displayedStillImage: PlatformImage? {
        if isFramePolling { return fallbackImage }; return controller.stillImage
    }
    var body: some View {
        ZStack {
            ZStack {
                #if os(macOS)
                H264DisplayView(
                    controller: controller,
                    isActive: isActive,
                    captureShortcuts: captureShortcuts && !readOnly,
                    captureSystemShortcuts: captureSystemShortcuts && !readOnly,
                    suppressStandaloneCommand: suppressStandaloneCommand && !readOnly,
                    remoteCursorShape: remoteCursorShape,
                    gestureMode: gestureMode,
                    relativeMouseMode: relativeMouseMode && !readOnly,
                    inputResetSeq: inputResetSeq,
                    onRelativeMouseModeChange: onRelativeMouseModeChange,
                    onPointerHover: { contentPt in
                        guard viewport.isZoomed else { return }
                        let screenPt = viewport.contentToViewport(contentPt, boxSize: boxSize)
                        let next = viewport.applyingEdgePan(pointer: screenPt, boxSize: boxSize, imageSize: imageSize)
                        if next != viewport { viewport = next }
                    },
                    mapPoint: readOnly ? nil : { pt, size, clamp in
                        return mapPoint(pt, size, clamp)
                    },
                    onInput: readOnly ? nil : onInput,
                    onBlur: readOnly ? nil : onBlur,
                    onFocus: readOnly ? nil : onFocus,
                    onReadOnlyTap: readOnly ? onReadOnlyTap : nil,
                    onMagnify: { factor, contentPt, ended in
                        let anchor = viewport.contentToViewport(contentPt, boxSize: boxSize)
                        let next = viewport.applyingZoom(factor: factor, anchor: anchor, panDelta: .zero, boxSize: boxSize, imageSize: imageSize)
                        viewport = ended ? next.snappedAfterGesture(boxSize: boxSize, imageSize: imageSize) : next
                    },
                    readOnlyLabel: readOnly ? readOnlyLabel : nil
                )
                #else
                H264DisplayView(controller: controller)
                    .allowsHitTesting(false)
                #endif
                if let img = displayedStillImage {
                    Image(platform: img).resizable().aspectRatio(contentMode: .fit).allowsHitTesting(false)
                } else if isShowingPreviewOnly, !controller.showingCachedPreview, let preview = previewImage {
                    Image(platform: preview).resizable().aspectRatio(contentMode: .fit).allowsHitTesting(false)
                }
            }.blur(radius: isShowingPreviewOnly ? 3.5 : 0).animation(.easeOut(duration: 0.16), value: isShowingPreviewOnly).scaleEffect(viewport.scale).offset(viewport.offset)
            #if os(iOS)
            DesktopTouchOverlayView(isActive: isActive, readOnly: readOnly, inputResetSeq: inputResetSeq, boxSize: boxSize, imageSize: imageSize, pointerMode: pointerMode, gestureMode: gestureMode, keyboardBottomInset: keyboardBottomInset, excludedHitRects: excludedHitRects, viewport: $viewport, virtualCursor: $virtualCursor, mapPoint: mapPoint, mapNormalizedPoint: mapNormalizedPoint, onInput: onInput, onBlur: onBlur, onReadOnlyTap: onReadOnlyTap, onTapFeedback: onTapFeedback, onLoupeChange: onLoupeChange, onThreeFingerTap: onThreeFingerTap)
            #endif
        }.clipped().contentShape(Rectangle())
    }
}
#if os(iOS)
private struct DesktopTouchOverlayView: UIViewRepresentable {
    let isActive: Bool; let readOnly: Bool; let inputResetSeq: Int; let boxSize: CGSize; let imageSize: CGSize?; let pointerMode: DesktopPointerMode; let gestureMode: DesktopGestureMode; let keyboardBottomInset: CGFloat; let excludedHitRects: [CGRect]; @Binding var viewport: DesktopViewportState; @Binding var virtualCursor: DesktopVirtualCursorState; let mapPoint: (CGPoint, CGSize, Bool) -> DesktopMappedPoint?; let mapNormalizedPoint: (Double, Double) -> DesktopMappedPoint?
    let onInput: ([String: Any]) -> Void; let onBlur: (() -> Void)?; let onReadOnlyTap: (() -> Void)?; let onTapFeedback: ((CGPoint, Bool) -> Void)?; let onLoupeChange: ((DesktopPrecisionLoupeState?) -> Void)?; let onThreeFingerTap: (() -> Void)?
    func makeUIView(context: Context) -> DesktopTouchControlUIView { let view = DesktopTouchControlUIView(); view.backgroundColor = .clear; view.isMultipleTouchEnabled = true; view.isExclusiveTouch = false; sync(view); return view }
    func updateUIView(_ uiView: DesktopTouchControlUIView, context: Context) {
        let wasActive = uiView.isActive; sync(uiView); if wasActive && !isActive { uiView.cancelActiveInteraction(notifyBlur: true) }
    }
    private func sync(_ view: DesktopTouchControlUIView) {
        view.isActive = isActive; view.readOnly = readOnly; view.inputResetSeq = inputResetSeq; view.boxSize = boxSize; view.imageSize = imageSize; view.pointerMode = pointerMode; view.gestureMode = gestureMode; view.keyboardBottomInset = keyboardBottomInset; view.excludedHitRects = excludedHitRects; view.viewportState = viewport; view.cursorState = virtualCursor; view.onViewportChange = { next in viewport = next }; view.onCursorChange = { next in virtualCursor = next }; view.mapPoint = mapPoint; view.mapNormalizedPoint = mapNormalizedPoint; view.onInput = onInput; view.onBlur = onBlur; view.onReadOnlyTap = onReadOnlyTap; view.onTapFeedback = onTapFeedback; view.onLoupeChange = onLoupeChange; view.onThreeFingerTap = onThreeFingerTap
    }
}
@MainActor private final class DesktopTouchControlUIView: UIView {
    private enum ModeState { case idle; case singleDown(startPt: CGPoint, lastPt: CGPoint, startTime: TimeInterval, armDrag: Bool, longPressArmed: Bool); case viewportPan(lastPt: CGPoint); case directDrag(lastMapped: DesktopMappedPoint?, showLoupe: Bool); case indirectDrag(button: String, lastMapped: DesktopMappedPoint?); case trackpadMove(lastPt: CGPoint); case trackpadDrag(lastPt: CGPoint); case twoFingerPending(startMid: CGPoint, startDist: CGFloat, lastMid: CGPoint, lastDist: CGFloat, startTime: TimeInterval); case pinchPan(lastMid: CGPoint, lastDist: CGFloat); case remotePinch(lastMid: CGPoint, lastDist: CGFloat); case twoFingerScroll(lastMid: CGPoint); case threeFingerSwipe(startMid: CGPoint, startTime: TimeInterval, triggered: Bool, moved: Bool); case waitingAllUp }
    var isActive: Bool = true; var readOnly: Bool = false; var inputResetSeq: Int = 0 { didSet { guard oldValue != inputResetSeq else { return }; cancelActiveInteraction(notifyBlur: false, emitRemoteRelease: false) } }; var boxSize: CGSize = .zero; var imageSize: CGSize? = nil; var pointerMode: DesktopPointerMode = .directTouch; var gestureMode: DesktopGestureMode = .localZoom; var keyboardBottomInset: CGFloat = 0; var excludedHitRects: [CGRect] = []; var viewportState: DesktopViewportState = DesktopViewportState()
    var cursorState: DesktopVirtualCursorState = DesktopVirtualCursorState(); var onViewportChange: ((DesktopViewportState) -> Void)?
    var onCursorChange: ((DesktopVirtualCursorState) -> Void)?; var mapPoint: ((CGPoint, CGSize, Bool) -> DesktopMappedPoint?)?; var mapNormalizedPoint: ((Double, Double) -> DesktopMappedPoint?)?; var onInput: (([String: Any]) -> Void)?; var onBlur: (() -> Void)?
    var onReadOnlyTap: (() -> Void)?; var onTapFeedback: ((CGPoint, Bool) -> Void)?; var onLoupeChange: ((DesktopPrecisionLoupeState?) -> Void)?; var onThreeFingerTap: (() -> Void)?; private var activeTouches: [UITouch] = []; private var state: ModeState = .idle
    private var longPressWorkItem: DispatchWorkItem?
    private var doubleTapTracker = DesktopDoubleTapTracker()
    private var lastTrackpadTapAt: TimeInterval = -10
    private var lastDirectTapAt: TimeInterval = -10
    private var lastDirectTapPoint: CGPoint = .zero
    private var moveCoalescer = DesktopAdaptiveMoveCoalescer(hoverInterval: 0.016, dragInterval: 0.008); private var lastTrackpadMoveAt: TimeInterval = 0; private var pendingMoveWorkItem: DispatchWorkItem? = nil; private var pendingWheelDx: CGFloat = 0; private var pendingWheelDy: CGFloat = 0; private var lastWheelSentAt: TimeInterval = 0; private var lastWheelAnchor: CGPoint? = nil
    private var lastIndirectScrollTranslation: CGPoint = .zero
    private var heldHardwareKeys: [UIKeyboardHIDUsage: (key: String, code: String)] = [:]
    override init(frame: CGRect) {
        super.init(frame: frame)
        let hover = UIHoverGestureRecognizer(target: self, action: #selector(handleHover(_:)))
        addGestureRecognizer(hover)
        let scrollPan = UIPanGestureRecognizer(target: self, action: #selector(handleIndirectScroll(_:)))
        scrollPan.allowedScrollTypesMask = .all
        scrollPan.allowedTouchTypes = []
        addGestureRecognizer(scrollPan)
    }
    required init?(coder: NSCoder) { fatalError("init(coder:) has not been implemented") }
    override func point(inside point: CGPoint, with event: UIEvent?) -> Bool {
        guard isActive, super.point(inside: point, with: event) else { return false }
        return !DesktopTouchHitTestExclusion.shouldExclude(point, excludedRects: excludedHitRects)
    }
    override var canBecomeFirstResponder: Bool { isActive && !readOnly }
    @objc private func handleHover(_ gr: UIHoverGestureRecognizer) {
        guard isActive else { return }
        guard gr.state == .began || gr.state == .changed else { return }
        let loc = gr.location(in: self)
        if viewportState.isZoomed {
            let next = viewportState.applyingEdgePan(pointer: loc, boxSize: currentSize(), imageSize: imageSize)
            if next != viewportState { updateViewport(next) }
        }
        guard !readOnly else { return }
        guard case .idle = state else { return }
        if let pt = mappedPoint(screenPoint: loc, clamp: false) {
            emitMoveThrottled(pt, now: CACurrentMediaTime(), buttons: 0)
            if pointerMode == .trackpad {
                var c = cursorState; c.sync(nx: pt.nx, ny: pt.ny); updateCursor(c)
            }
        }
    }
    @objc private func handleIndirectScroll(_ gr: UIPanGestureRecognizer) {
        guard isActive, !readOnly else { return }
        let now = CACurrentMediaTime()
        switch gr.state {
        case .began:
            lastIndirectScrollTranslation = .zero
        case .changed:
            let trans = gr.translation(in: self)
            let dx = trans.x - lastIndirectScrollTranslation.x
            let dy = trans.y - lastIndirectScrollTranslation.y
            lastIndirectScrollTranslation = trans
            queueWheel(dx: dx, dy: dy, anchorScreenPt: gr.location(in: self), now: now)
        case .ended, .cancelled, .failed:
            flushPendingWheel(now: now)
            lastIndirectScrollTranslation = .zero
        default:
            break
        }
    }
    override func willMove(toWindow newWindow: UIWindow?) {
        super.willMove(toWindow: newWindow); if newWindow == nil { cancelActiveInteraction(notifyBlur: true) }
    }
    func cancelActiveInteraction(notifyBlur: Bool, emitRemoteRelease: Bool = true) {
        cancelLongPressTimer(); cancelPendingMoveFlush(); moveCoalescer.reset()
        if emitRemoteRelease {
            releaseActiveDragIfNeeded(); releaseHeldHardwareKeys()
        } else {
            heldHardwareKeys.removeAll()
            if cursorState.dragging { var c = cursorState; c.dragging = false; updateCursor(c) }
        }
        onLoupeChange?(nil); pendingWheelDx = 0; pendingWheelDy = 0; lastWheelAnchor = nil; lastTrackpadMoveAt = 0; lastIndirectScrollTranslation = .zero; activeTouches.removeAll(); state = .idle; if notifyBlur { onBlur?() }
    }
    private func releaseHeldHardwareKeys() {
        guard !heldHardwareKeys.isEmpty else { return }
        let keys = heldHardwareKeys; heldHardwareKeys.removeAll()
        for (_, entry) in keys { onInput?(["kind": "keyup", "key": entry.key, "code": entry.code]) }
    }
    private func currentSize() -> CGSize {
        if bounds.width > 0 && bounds.height > 0 { return bounds.size }; return boxSize
    }
    private func mappedPoint(screenPoint: CGPoint, clamp: Bool) -> DesktopMappedPoint? { let size = currentSize(); let contentPt = viewportState.viewportToContent(screenPoint, boxSize: size); return mapPoint?(contentPt, size, clamp) }; private func mappedCursorPoint() -> DesktopMappedPoint? { mapNormalizedPoint?(cursorState.nx, cursorState.ny) }; private func updateViewport(_ next: DesktopViewportState) { viewportState = next; onViewportChange?(next) }; private func updateCursor(_ next: DesktopVirtualCursorState) { cursorState = next; onCursorChange?(next) }; private func cancelLongPressTimer() { longPressWorkItem?.cancel(); longPressWorkItem = nil }
    private func releaseActiveDragIfNeeded() {
        switch state {
        case .directDrag(let lastMapped, _): if let pt = lastMapped { emitPointer("up", pt, button: "left") }; onLoupeChange?(nil)
        case .indirectDrag(let button, let lastMapped): if let pt = lastMapped { emitPointer("up", pt, button: button) }
        case .trackpadDrag: if let pt = mappedCursorPoint() { emitPointer("up", pt, button: "left") }; if cursorState.dragging { var c = cursorState; c.dragging = false; updateCursor(c) }
        default: break
        }
    }
    private func stylusMeta(for touch: UITouch?) -> DesktopStylusMetadata? {
        guard let touch, touch.type == .pencil else { return nil }
        return DesktopStylusMetadata.fromApplePencil(
            force: touch.force,
            maxForce: touch.maximumPossibleForce,
            altitudeAngle: touch.altitudeAngle,
            azimuthAngle: touch.azimuthAngle(in: self)
        )
    }
    private func uiModifierDict(_ flags: UIKeyModifierFlags?) -> [String: Bool] {
        guard let flags else { return [:] }
        var out: [String: Bool] = [:]
        if flags.contains(.shift) { out["shift"] = true }
        if flags.contains(.control) { out["ctrl"] = true }
        if flags.contains(.alternate) { out["alt"] = true }
        if flags.contains(.command) { out["meta"] = true }
        return out
    }
    private func emitPointer(_ kind: String, _ pt: DesktopMappedPoint, button: String? = nil, clickCount: Int? = nil, modifiers: UIKeyModifierFlags? = nil, stylus: DesktopStylusMetadata? = nil) {
        guard !readOnly else { return }
        var body: [String: Any] = ["kind": kind, "nx": pt.nx, "ny": pt.ny, "x": pt.x, "y": pt.y]
        if let button { body["button"] = button }
        if let clickCount, clickCount > 0 { body["clickCount"] = clickCount }
        for (k, v) in uiModifierDict(modifiers) { body[k] = v }
        if let stylus { body = stylus.applying(to: body) }
        onInput?(body)
    }
    private func cancelPendingMoveFlush() {
        pendingMoveWorkItem?.cancel(); pendingMoveWorkItem = nil; moveCoalescer.clearPending()
    }
    private func flushPendingMove(now: TimeInterval = CACurrentMediaTime()) {
        pendingMoveWorkItem?.cancel(); pendingMoveWorkItem = nil
        guard !readOnly, let payload = moveCoalescer.flush(now: now) else { moveCoalescer.clearPending(); return }
        onInput?(payload)
    }
    private func emitMoveThrottled(_ pt: DesktopMappedPoint, now: TimeInterval, buttons: Int, stylus: DesktopStylusMetadata? = nil) {
        guard !readOnly else { return }
        var payload: [String: Any] = ["kind": "move", "nx": pt.nx, "ny": pt.ny, "x": pt.x, "y": pt.y, DesktopControlClient.coalescedMarkerKey: true]
        if buttons != 0 {
            payload["buttons"] = buttons
            payload["buttonsSet"] = true
        }
        if let stylus {
            pendingMoveWorkItem?.cancel(); pendingMoveWorkItem = nil
            moveCoalescer.recordSent(buttons: buttons, now: now)
            payload = stylus.applying(to: payload)
            onInput?(payload)
            return
        }
        if let immediate = moveCoalescer.enqueue(payload, now: now) {
            pendingMoveWorkItem?.cancel(); pendingMoveWorkItem = nil
            onInput?(immediate)
            return
        }
        if pendingMoveWorkItem == nil {
            let delay = moveCoalescer.nextFlushDelay(now: now)
            let item = DispatchWorkItem { [weak self] in
                self?.flushPendingMove()
            }
            pendingMoveWorkItem = item
            DispatchQueue.main.asyncAfter(deadline: .now() + delay, execute: item)
        }
    }
    private func emitWheel(dx: CGFloat, dy: CGFloat, anchorScreenPt: CGPoint?) {
        guard !readOnly else { return }
        let delta = DesktopTwoFingerGesture.wheelDelta(panDx: dx, panDy: dy)
        let dxInt = Int(delta.dx.rounded())
        let dyInt = Int(delta.dy.rounded())
        guard dxInt != 0 || dyInt != 0 else { return }
        var body: [String: Any] = ["kind": "wheel", "dx": dxInt, "dy": dyInt, "scrollUnit": "pixel"]
        let anchorMapped: DesktopMappedPoint?
        if pointerMode == .trackpad { anchorMapped = mappedCursorPoint() } else if let anchorScreenPt { anchorMapped = mappedPoint(screenPoint: anchorScreenPt, clamp: true) } else { anchorMapped = nil }; if let pt = anchorMapped { body["nx"] = pt.nx; body["ny"] = pt.ny; body["x"] = pt.x; body["y"] = pt.y }; onInput?(body)
    }
    private func queueWheel(dx: CGFloat, dy: CGFloat, anchorScreenPt: CGPoint?, now: TimeInterval) {
        pendingWheelDx += dx; pendingWheelDy += dy; lastWheelAnchor = anchorScreenPt; if now - lastWheelSentAt >= 0.024 { flushPendingWheel(now: now) }
    }
    private func flushPendingWheel(now: TimeInterval) {
        let dx = pendingWheelDx; let dy = pendingWheelDy; let anchor = lastWheelAnchor; pendingWheelDx = 0; pendingWheelDy = 0; lastWheelAnchor = nil; guard abs(dx) > 0.3 || abs(dy) > 0.3 else { return }; lastWheelSentAt = now; emitWheel(dx: dx, dy: dy, anchorScreenPt: anchor)
    }
    private func twoFingerGeometry() -> (mid: CGPoint, dist: CGFloat)? {
        guard activeTouches.count >= 2 else { return nil }; let p0 = activeTouches[0].location(in: self); let p1 = activeTouches[1].location(in: self); let mid = CGPoint(x: (p0.x + p1.x) / 2.0, y: (p0.y + p1.y) / 2.0); let dist = max(1, hypot(p1.x - p0.x, p1.y - p0.y)); return (mid, dist)
    }
    private func multiFingerCentroid() -> CGPoint? {
        guard !activeTouches.isEmpty else { return nil }
        var sx: CGFloat = 0; var sy: CGFloat = 0
        for t in activeTouches {
            let p = t.location(in: self)
            sx += p.x; sy += p.y
        }
        let n = CGFloat(activeTouches.count)
        return CGPoint(x: sx / n, y: sy / n)
    }
    private func scheduleLongPress(screenPoint: CGPoint) {
        cancelLongPressTimer(); guard !readOnly else { return }; let delay: TimeInterval = DesktopSingleFingerGesture.longPressDragDelay
        let item = DispatchWorkItem { [weak self] in
            guard let self else { return }
            guard case .singleDown(let startPt, let lastPt, let startTime, let armDrag, _) = self.state,
                  self.activeTouches.count == 1 else { return }
            platformTriggerDesktopHaptic(.dragStart)
            if self.pointerMode == .directTouch, let pt = self.mappedPoint(screenPoint: startPt, clamp: false) {
                self.onLoupeChange?(DesktopPrecisionLoupeState(screenPoint: startPt, normalizedX: pt.nx, normalizedY: pt.ny, logicalX: pt.x, logicalY: pt.y))
                var c = self.cursorState; c.sync(nx: pt.nx, ny: pt.ny); self.updateCursor(c)
            }
            self.state = .singleDown(startPt: startPt, lastPt: lastPt, startTime: startTime, armDrag: armDrag, longPressArmed: true)
        }
        longPressWorkItem = item; DispatchQueue.main.asyncAfter(deadline: .now() + delay, execute: item)
    }
    override func touchesBegan(_ touches: Set<UITouch>, with event: UIEvent?) {
        guard isActive else { return }; for t in touches where !activeTouches.contains(t) { activeTouches.append(t) }; let now = CACurrentMediaTime()
        if activeTouches.count == 1, let first = activeTouches.first {
            let pt = first.location(in: self)
            if first.type == .pencil {
                if readOnly { onReadOnlyTap?(); state = .waitingAllUp; return }
                cancelLongPressTimer(); cancelPendingMoveFlush()
                if let mapped = mappedPoint(screenPoint: pt, clamp: false) {
                    moveCoalescer.reset()
                    emitPointer("down", mapped, button: "left", clickCount: max(1, first.tapCount), stylus: stylusMeta(for: first))
                    var c = cursorState; c.sync(nx: mapped.nx, ny: mapped.ny); updateCursor(c)
                    state = .directDrag(lastMapped: mapped, showLoupe: false)
                } else { state = .waitingAllUp }
                return
            }
            if first.type == .indirectPointer {
                if readOnly { onReadOnlyTap?(); state = .waitingAllUp; return }
                if !isFirstResponder { _ = becomeFirstResponder() }
                cancelLongPressTimer(); cancelPendingMoveFlush()
                let button = (event?.buttonMask == .secondary) ? "right" : "left"
                if let mapped = mappedPoint(screenPoint: pt, clamp: false) {
                    moveCoalescer.reset()
                    emitPointer("down", mapped, button: button, clickCount: max(1, first.tapCount), modifiers: event?.modifierFlags)
                    var c = cursorState; c.sync(nx: mapped.nx, ny: mapped.ny); updateCursor(c)
                    state = .indirectDrag(button: button, lastMapped: mapped)
                } else { state = .waitingAllUp }
                return
            }
            let armDrag: Bool
            if pointerMode == .trackpad {
                armDrag = (now - lastTrackpadTapAt <= DesktopDoubleTapTracker.maxInterval)
            } else {
                let dist = hypot(pt.x - lastDirectTapPoint.x, pt.y - lastDirectTapPoint.y)
                armDrag = (now - lastDirectTapAt <= DesktopDoubleTapTracker.maxInterval) && dist <= DesktopDoubleTapTracker.maxDistance
            }
            state = .singleDown(startPt: pt, lastPt: pt, startTime: now, armDrag: armDrag, longPressArmed: false); scheduleLongPress(screenPoint: pt)
        } else if activeTouches.count >= 3 {
            cancelLongPressTimer(); flushPendingMove(now: now); releaseActiveDragIfNeeded()
            if let mid = multiFingerCentroid() {
                state = .threeFingerSwipe(startMid: mid, startTime: now, triggered: false, moved: false)
            }
        } else if activeTouches.count >= 2 {
            cancelLongPressTimer(); flushPendingMove(now: now); releaseActiveDragIfNeeded()
            if let geom = twoFingerGeometry() {
                switch state { case .pinchPan: state = .pinchPan(lastMid: geom.mid, lastDist: geom.dist); case .remotePinch: state = .remotePinch(lastMid: geom.mid, lastDist: geom.dist); case .twoFingerScroll: state = .twoFingerScroll(lastMid: geom.mid); default: state = .twoFingerPending(startMid: geom.mid, startDist: geom.dist, lastMid: geom.mid, lastDist: geom.dist, startTime: now) }
            }
        }
    }
    override func touchesMoved(_ touches: Set<UITouch>, with event: UIEvent?) {
        guard isActive else { return }; let now = CACurrentMediaTime(); let size = currentSize()
        if activeTouches.count >= 3, let mid = multiFingerCentroid() {
            switch state {
            case .threeFingerSwipe(let startMid, let startTime, let triggered, let moved):
                let dist = hypot(mid.x - startMid.x, mid.y - startMid.y)
                let nextMoved = moved || dist > 18
                if !triggered && gestureMode == .remoteGestures && !readOnly,
                   let dir = DesktopGestureEventBuilder.classifySwipe(dx: Double(mid.x - startMid.x), dy: Double(mid.y - startMid.y)) {
                    platformTriggerDesktopHaptic(.selection)
                    onInput?(DesktopGestureEventBuilder.swipe(direction: dir, fingers: activeTouches.count))
                    state = .threeFingerSwipe(startMid: startMid, startTime: startTime, triggered: true, moved: true)
                } else if nextMoved != moved {
                    state = .threeFingerSwipe(startMid: startMid, startTime: startTime, triggered: triggered, moved: nextMoved)
                }
            default:
                state = .threeFingerSwipe(startMid: mid, startTime: now, triggered: false, moved: false)
            }
            return
        }
        if activeTouches.count >= 2, let geom = twoFingerGeometry() {
            switch state {
            case .twoFingerPending(let startMid, let startDist, let lastMid, let lastDist, _):
                let distChange = abs(geom.dist - startDist); let panDist = hypot(geom.mid.x - startMid.x, geom.mid.y - startMid.y)
                switch DesktopTwoFingerGesture.classify(distChange: distChange, panTotal: panDist) {
                case .pinch:
                    let factor = geom.dist / max(1, lastDist)
                    if gestureMode == .remoteGestures && !readOnly {
                        let anchor = mappedPoint(screenPoint: geom.mid, clamp: true)
                        onInput?(DesktopGestureEventBuilder.pinch(scale: Double(factor), phase: "began", nx: anchor?.nx ?? 0.5, ny: anchor?.ny ?? 0.5))
                        state = .remotePinch(lastMid: geom.mid, lastDist: geom.dist)
                    } else {
                        let panDelta = CGSize(width: geom.mid.x - lastMid.x, height: geom.mid.y - lastMid.y)
                        updateViewport(viewportState.applyingZoom(factor: factor, anchor: lastMid, panDelta: panDelta, boxSize: size, imageSize: imageSize, bottomInset: keyboardBottomInset))
                        state = .pinchPan(lastMid: geom.mid, lastDist: geom.dist)
                    }
                case .scroll: queueWheel(dx: geom.mid.x - lastMid.x, dy: geom.mid.y - lastMid.y, anchorScreenPt: geom.mid, now: now); state = .twoFingerScroll(lastMid: geom.mid)
                case .pending: break
                }
            case .remotePinch(_, let lastDist):
                let factor = geom.dist / max(1, lastDist)
                let anchor = mappedPoint(screenPoint: geom.mid, clamp: true)
                onInput?(DesktopGestureEventBuilder.pinch(scale: Double(factor), phase: "changed", nx: anchor?.nx ?? 0.5, ny: anchor?.ny ?? 0.5))
                state = .remotePinch(lastMid: geom.mid, lastDist: geom.dist)
            case .pinchPan(let lastMid, let lastDist): let factor = geom.dist / max(1, lastDist); let panDelta = CGSize(width: geom.mid.x - lastMid.x, height: geom.mid.y - lastMid.y); updateViewport(viewportState.applyingZoom(factor: factor, anchor: lastMid, panDelta: panDelta, boxSize: size, imageSize: imageSize, bottomInset: keyboardBottomInset)); state = .pinchPan(lastMid: geom.mid, lastDist: geom.dist); case .twoFingerScroll(let lastMid): queueWheel(dx: geom.mid.x - lastMid.x, dy: geom.mid.y - lastMid.y, anchorScreenPt: geom.mid, now: now); state = .twoFingerScroll(lastMid: geom.mid); default: state = .twoFingerPending(startMid: geom.mid, startDist: geom.dist, lastMid: geom.mid, lastDist: geom.dist, startTime: now)
            }
            return
        }
        guard activeTouches.count == 1, let first = activeTouches.first else { return }; let loc = first.location(in: self)
        switch state {
        case .indirectDrag(let button, let prevMapped):
            if let curMapped = mappedPoint(screenPoint: loc, clamp: true) {
                emitMoveThrottled(curMapped, now: now, buttons: DesktopPointerButtonMask.bit(for: button))
                state = .indirectDrag(button: button, lastMapped: curMapped)
            } else {
                state = .indirectDrag(button: button, lastMapped: prevMapped)
            }
        case .singleDown(let startPt, let lastPt, let startTime, let armDrag, let longPressArmed):
            let dist = hypot(loc.x - startPt.x, loc.y - startPt.y)
            let threshold: CGFloat = longPressArmed
                ? DesktopSingleFingerGesture.longPressMoveThreshold(pointerMode: pointerMode)
                : (pointerMode == .trackpad ? 6 : 10)
            if dist >= threshold {
                cancelLongPressTimer()
                if pointerMode == .directTouch {
                    switch DesktopSingleFingerGesture.classifyDirectMove(isZoomed: viewportState.isZoomed, readOnly: readOnly, longPressDragActive: longPressArmed, armDrag: armDrag) {
                    case .viewportPan:
                        onLoupeChange?(nil)
                        let panDelta = CGSize(width: loc.x - lastPt.x, height: loc.y - lastPt.y)
                        updateViewport(viewportState.applyingPan(delta: panDelta, boxSize: size, imageSize: imageSize, bottomInset: keyboardBottomInset))
                        state = .viewportPan(lastPt: loc)
                    case .mouseDrag:
                        if let startMapped = mappedPoint(screenPoint: startPt, clamp: false) {
                            let showLoupe = armDrag || longPressArmed
                            if armDrag && !longPressArmed { platformTriggerDesktopHaptic(.dragStart) }
                            moveCoalescer.reset()
                            emitPointer("down", startMapped, button: "left", clickCount: 1); state = .directDrag(lastMapped: startMapped, showLoupe: showLoupe); if let curMapped = mappedPoint(screenPoint: loc, clamp: true) { emitMoveThrottled(curMapped, now: now, buttons: DesktopPointerButtonMask.left); if showLoupe { onLoupeChange?(DesktopPrecisionLoupeState(screenPoint: loc, normalizedX: curMapped.nx, normalizedY: curMapped.ny, logicalX: curMapped.x, logicalY: curMapped.y)) }; state = .directDrag(lastMapped: curMapped, showLoupe: showLoupe) }
                        } else { onLoupeChange?(nil); state = .waitingAllUp }
                    case .ignore:
                        onLoupeChange?(nil)
                        state = .waitingAllUp
                    }
                } else {
                    if readOnly {
                        let panDelta = CGSize(width: loc.x - lastPt.x, height: loc.y - lastPt.y); updateViewport(viewportState.applyingPan(delta: panDelta, boxSize: size, imageSize: imageSize, bottomInset: keyboardBottomInset)); state = .viewportPan(lastPt: loc); return
                    }
                    if (armDrag || longPressArmed), let curPt = mappedCursorPoint() {
                        if !longPressArmed { platformTriggerDesktopHaptic(.dragStart) }
                        var c = cursorState; c.dragging = true; updateCursor(c); moveCoalescer.reset(); emitPointer("down", curPt, button: "left", clickCount: 1); lastTrackpadMoveAt = longPressArmed ? now : startTime; state = .trackpadDrag(lastPt: loc); applyTrackpadMove(from: longPressArmed ? lastPt : startPt, to: loc, size: size, now: now, isDrag: true)
                    } else { lastTrackpadMoveAt = startTime; state = .trackpadMove(lastPt: loc); applyTrackpadMove(from: startPt, to: loc, size: size, now: now, isDrag: false) }
                }
            } else { state = .singleDown(startPt: startPt, lastPt: loc, startTime: startTime, armDrag: armDrag, longPressArmed: longPressArmed) }
        case .viewportPan(let lastPt): let panDelta = CGSize(width: loc.x - lastPt.x, height: loc.y - lastPt.y); updateViewport(viewportState.applyingPan(delta: panDelta, boxSize: size, imageSize: imageSize, bottomInset: keyboardBottomInset)); state = .viewportPan(lastPt: loc)
        case .directDrag(let prevMapped, let showLoupe):
            if let curMapped = mappedPoint(screenPoint: loc, clamp: true) {
                emitMoveThrottled(curMapped, now: now, buttons: DesktopPointerButtonMask.left, stylus: stylusMeta(for: first))
                if showLoupe {
                    onLoupeChange?(DesktopPrecisionLoupeState(screenPoint: loc, normalizedX: curMapped.nx, normalizedY: curMapped.ny, logicalX: curMapped.x, logicalY: curMapped.y))
                }
                state = .directDrag(lastMapped: curMapped, showLoupe: showLoupe)
            } else {
                state = .directDrag(lastMapped: prevMapped, showLoupe: showLoupe)
            }
        case .trackpadMove(let lastPt): applyTrackpadMove(from: lastPt, to: loc, size: size, now: now, isDrag: false); state = .trackpadMove(lastPt: loc); case .trackpadDrag(let lastPt): applyTrackpadMove(from: lastPt, to: loc, size: size, now: now, isDrag: true); state = .trackpadDrag(lastPt: loc); default: break
        }
    }
    private func applyTrackpadMove(from lastPt: CGPoint, to loc: CGPoint, size: CGSize, now: TimeInterval, isDrag: Bool) {
        let dx = loc.x - lastPt.x; let dy = loc.y - lastPt.y; let dt: TimeInterval? = lastTrackpadMoveAt > 0 ? (now - lastTrackpadMoveAt) : nil; lastTrackpadMoveAt = now
        var c = cursorState; let (nx, ny) = c.applyDelta(dx: dx, dy: dy, boxSize: size, imageSize: imageSize, viewportScale: viewportState.scale, dt: dt); c.dragging = isDrag; updateCursor(c)
        if viewportState.isZoomed, let imgSize = imageSize, let cursorScreenPt = c.screenPoint(in: size, imageSize: imgSize, viewport: viewportState) {
            let nextVp = viewportState.ensuringVisible(screenPoint: cursorScreenPt, boxSize: size, imageSize: imgSize); if nextVp != viewportState { updateViewport(nextVp) }
        }
        if let pt = mapNormalizedPoint?(nx, ny) { emitMoveThrottled(pt, now: now, buttons: isDrag ? DesktopPointerButtonMask.left : 0) }
    }
    override func touchesEnded(_ touches: Set<UITouch>, with event: UIEvent?) { finishTouches(touches, event: event, cancelled: false) }; override func touchesCancelled(_ touches: Set<UITouch>, with event: UIEvent?) { finishTouches(touches, event: event, cancelled: true) }
    private func finishTouches(_ ended: Set<UITouch>, event: UIEvent?, cancelled: Bool) {
        let now = CACurrentMediaTime(); let size = currentSize(); let prevCount = activeTouches.count; activeTouches.removeAll { ended.contains($0) }; let remCount = activeTouches.count
        if cancelled {
            cancelLongPressTimer(); releaseActiveDragIfNeeded()
            if remCount == 0 {
                if viewportState.isTransformed { updateViewport(viewportState.snappedAfterGesture(boxSize: size, imageSize: imageSize, bottomInset: keyboardBottomInset)) }; state = .idle
            } else { state = .waitingAllUp }
            return
        }
        if prevCount >= 2 {
            switch state {
            case .twoFingerPending(let startMid, _, _, _, let startTime):
                if !readOnly && DesktopTwoFingerGesture.isRightClickTap(duration: now - startTime) {
                    if pointerMode == .trackpad {
                        if let pt = mappedCursorPoint() { platformTriggerDesktopHaptic(.rightClick); emitPointer("right_click", pt, button: "right", clickCount: 1); onTapFeedback?(startMid, true) }
                    } else if let pt = mappedPoint(screenPoint: startMid, clamp: false) { platformTriggerDesktopHaptic(.rightClick); emitPointer("right_click", pt, button: "right", clickCount: 1); onTapFeedback?(startMid, true) }
                }
                state = remCount == 0 ? .idle : .waitingAllUp
            case .pinchPan: if remCount < 2 { updateViewport(viewportState.snappedAfterGesture(boxSize: size, imageSize: imageSize, bottomInset: keyboardBottomInset)); state = remCount == 0 ? .idle : .waitingAllUp }
            case .remotePinch(let lastMid, _):
                if remCount < 2 {
                    let anchor = mappedPoint(screenPoint: lastMid, clamp: true)
                    onInput?(DesktopGestureEventBuilder.pinch(scale: 1.0, phase: "ended", nx: anchor?.nx ?? 0.5, ny: anchor?.ny ?? 0.5))
                    state = remCount == 0 ? .idle : .waitingAllUp
                }
            case .threeFingerSwipe(_, let startTime, let triggered, let moved):
                if remCount < 3 {
                    if !triggered && !moved && (now - startTime) <= 0.45 {
                        onThreeFingerTap?()
                    }
                    state = remCount == 0 ? .idle : .waitingAllUp
                }
            case .twoFingerScroll: if remCount < 2 { flushPendingWheel(now: now); state = remCount == 0 ? .idle : .waitingAllUp }
            default: if remCount == 0 { state = .idle }
            }
            return
        }
        if remCount == 0 {
            cancelLongPressTimer()
            switch state {
            case .singleDown(let startPt, _, _, _, let longPressArmed):
                onLoupeChange?(nil)
                if readOnly {
                    if !longPressArmed { onReadOnlyTap?() }
                } else if longPressArmed {
                    if DesktopSingleFingerGesture.classifyLongPressRelease(readOnly: readOnly, didMove: false) == .rightClick {
                        if pointerMode == .directTouch {
                            if let pt = mappedPoint(screenPoint: startPt, clamp: false) {
                                platformTriggerDesktopHaptic(.rightClick)
                                emitPointer("right_click", pt, button: "right", clickCount: 1)
                                onTapFeedback?(startPt, true)
                                var c = cursorState; c.sync(nx: pt.nx, ny: pt.ny); updateCursor(c)
                            }
                        } else if let pt = mappedCursorPoint() {
                            platformTriggerDesktopHaptic(.rightClick)
                            emitPointer("right_click", pt, button: "right", clickCount: 1)
                            onTapFeedback?(startPt, true)
                        }
                    }
                } else if pointerMode == .directTouch {
                    let contentPt = viewportState.viewportToContent(startPt, boxSize: size); let clicks = doubleTapTracker.recordTap(at: contentPt, now: now); lastDirectTapAt = now; lastDirectTapPoint = startPt; if let pt = mappedPoint(screenPoint: startPt, clamp: false) { platformTriggerDesktopHaptic(.tap); emitPointer(DesktopDoubleTapTracker.clickKind(for: clicks), pt, button: "left", clickCount: clicks); onTapFeedback?(startPt, false); var c = cursorState; c.sync(nx: pt.nx, ny: pt.ny); updateCursor(c) }
                } else {
                    if let pt = mappedCursorPoint() { let cursorKeyPt = CGPoint(x: cursorState.nx * 1000, y: cursorState.ny * 1000); let clicks = doubleTapTracker.recordTap(at: cursorKeyPt, now: now); lastTrackpadTapAt = now; platformTriggerDesktopHaptic(.tap); emitPointer(DesktopDoubleTapTracker.clickKind(for: clicks), pt, button: "left", clickCount: clicks); onTapFeedback?(startPt, false) }
                }
            case .indirectDrag(let button, let lastMapped):
                flushPendingMove(now: now)
                let endTouch = ended.first
                let releasePt = endTouch.flatMap { mappedPoint(screenPoint: $0.location(in: self), clamp: true) } ?? lastMapped
                if let pt = releasePt {
                    emitPointer("up", pt, button: button, clickCount: max(1, endTouch?.tapCount ?? 1), modifiers: event?.modifierFlags)
                }
                moveCoalescer.reset()
            case .directDrag(let lastMapped, _):
                flushPendingMove(now: now)
                onLoupeChange?(nil)
                let endTouch = ended.first
                let releasePt = endTouch.flatMap { mappedPoint(screenPoint: $0.location(in: self), clamp: true) } ?? lastMapped
                if let pt = releasePt { emitPointer("up", pt, button: "left", clickCount: 1, stylus: stylusMeta(for: endTouch)) }
                moveCoalescer.reset()
            case .trackpadDrag: flushPendingMove(now: now); if let pt = mappedCursorPoint() { emitPointer("up", pt, button: "left", clickCount: 1) }; moveCoalescer.reset(); var c = cursorState; c.dragging = false; updateCursor(c); lastTrackpadMoveAt = 0; case .trackpadMove: flushPendingMove(now: now); lastTrackpadMoveAt = 0; case .viewportPan, .waitingAllUp, .idle, .twoFingerPending, .pinchPan, .remotePinch, .twoFingerScroll, .threeFingerSwipe: break
            }
            state = .idle
        }
    }
    override func pressesBegan(_ presses: Set<UIPress>, with event: UIPressesEvent?) {
        guard isActive, !readOnly else { super.pressesBegan(presses, with: event); return }
        var handled = false
        for press in presses {
            guard let key = press.key, let mapped = Self.mapUIKey(key) else { continue }
            var payload: [String: Any] = ["kind": "keydown", "key": mapped.key, "code": mapped.code]
            for (k, v) in uiModifierDict(key.modifierFlags) { payload[k] = v }
            heldHardwareKeys[key.keyCode] = mapped
            onInput?(payload)
            handled = true
        }
        if !handled { super.pressesBegan(presses, with: event) }
    }
    override func pressesEnded(_ presses: Set<UIPress>, with event: UIPressesEvent?) {
        guard isActive, !readOnly else { super.pressesEnded(presses, with: event); return }
        var handled = false
        for press in presses {
            guard let key = press.key, let held = heldHardwareKeys.removeValue(forKey: key.keyCode) else { continue }
            var payload: [String: Any] = ["kind": "keyup", "key": held.key, "code": held.code]
            for (k, v) in uiModifierDict(key.modifierFlags) { payload[k] = v }
            onInput?(payload)
            handled = true
        }
        if !handled { super.pressesEnded(presses, with: event) }
    }
    override func pressesCancelled(_ presses: Set<UIPress>, with event: UIPressesEvent?) {
        pressesEnded(presses, with: event)
    }
    private static func mapUIKey(_ key: UIKey) -> (key: String, code: String)? {
        switch key.keyCode {
        case .keyboardReturnOrEnter, .keypadEnter: return ("Return", "Enter")
        case .keyboardEscape: return ("Escape", "Escape")
        case .keyboardDeleteOrBackspace: return ("Backspace", "Backspace")
        case .keyboardDeleteForward: return ("Delete", "Delete")
        case .keyboardTab: return ("Tab", "Tab")
        case .keyboardSpacebar: return (" ", "Space")
        case .keyboardLeftArrow: return ("ArrowLeft", "ArrowLeft")
        case .keyboardRightArrow: return ("ArrowRight", "ArrowRight")
        case .keyboardUpArrow: return ("ArrowUp", "ArrowUp")
        case .keyboardDownArrow: return ("ArrowDown", "ArrowDown")
        case .keyboardHome: return ("Home", "Home")
        case .keyboardEnd: return ("End", "End")
        case .keyboardPageUp: return ("PageUp", "PageUp")
        case .keyboardPageDown: return ("PageDown", "PageDown")
        case .keyboardF1: return ("F1", "F1")
        case .keyboardF2: return ("F2", "F2")
        case .keyboardF3: return ("F3", "F3")
        case .keyboardF4: return ("F4", "F4")
        case .keyboardF5: return ("F5", "F5")
        case .keyboardF6: return ("F6", "F6")
        case .keyboardF7: return ("F7", "F7")
        case .keyboardF8: return ("F8", "F8")
        case .keyboardF9: return ("F9", "F9")
        case .keyboardF10: return ("F10", "F10")
        case .keyboardF11: return ("F11", "F11")
        case .keyboardF12: return ("F12", "F12")
        case .keyboardLeftShift: return ("Shift", "ShiftLeft")
        case .keyboardRightShift: return ("Shift", "ShiftRight")
        case .keyboardLeftControl: return ("Control", "ControlLeft")
        case .keyboardRightControl: return ("Control", "ControlRight")
        case .keyboardLeftAlt: return ("Alt", "AltLeft")
        case .keyboardRightAlt: return ("Alt", "AltRight")
        case .keyboardLeftGUI: return ("Meta", "MetaLeft")
        case .keyboardRightGUI: return ("Meta", "MetaRight")
        default:
            let ch = key.charactersIgnoringModifiers
            guard !ch.isEmpty else { return nil }
            if ch.count == 1, let scalar = ch.uppercased().unicodeScalars.first {
                if scalar.value >= 65 && scalar.value <= 90 { return (ch.lowercased(), "Key\(Character(scalar))") }
                if scalar.value >= 48 && scalar.value <= 57 { return (ch, "Digit\(Character(scalar))") }
            }
            return (ch, ch)
        }
    }
}
#endif

// MARK: - Platform Helpers for Advanced Desktop Interactions

var desktopSupportsRelativeMouse: Bool {
    #if os(macOS)
    return true
    #else
    return false
    #endif
}

func desktopDisplayScaleFactor() -> Double {
    #if os(macOS)
    return Double(NSScreen.main?.backingScaleFactor ?? 2.0)
    #else
    return Double(UIScreen.main.scale)
    #endif
}

func desktopReadClipboardPNGData() -> Data? {
    #if os(macOS)
    let pb = NSPasteboard.general
    if let png = pb.data(forType: .png), !png.isEmpty {
        return png
    }
    if let img = NSImage(pasteboard: pb),
       let tiff = img.tiffRepresentation,
       let rep = NSBitmapImageRep(data: tiff),
       let png = rep.representation(using: .png, properties: [:]) {
        return png
    }
    return nil
    #elseif os(iOS)
    return UIPasteboard.general.image?.pngData()
    #else
    return nil
    #endif
}

@MainActor
func desktopReadClipboardPNGBase64Async() async -> (hash: Int, base64: String)? {
    #if os(macOS)
    let pb = NSPasteboard.general
    if let png = pb.data(forType: .png), !png.isEmpty {
        return await Task.detached(priority: .utility) {
            (png.hashValue, png.base64EncodedString())
        }.value
    }
    let rawTiff: Data? = pb.data(forType: .tiff) ?? NSImage(pasteboard: pb)?.tiffRepresentation
    guard let rawTiff, !rawTiff.isEmpty else { return nil }
    return await Task.detached(priority: .utility) {
        guard let rep = NSBitmapImageRep(data: rawTiff),
              let png = rep.representation(using: .png, properties: [:]),
              !png.isEmpty else { return nil }
        return (png.hashValue, png.base64EncodedString())
    }.value
    #elseif os(iOS)
    guard let img = UIPasteboard.general.image else { return nil }
    return await Task.detached(priority: .utility) {
        guard let png = img.pngData(), !png.isEmpty else { return nil }
        return (png.hashValue, png.base64EncodedString())
    }.value
    #else
    return nil
    #endif
}

func desktopWriteClipboardPNGData(_ data: Data) {
    guard !data.isEmpty else { return }
    #if os(macOS)
    let pb = NSPasteboard.general
    pb.clearContents()
    pb.setData(data, forType: .png)
    #elseif os(iOS)
    if let img = UIImage(data: data) {
        UIPasteboard.general.image = img
    }
    #endif
}

func desktopEncodePlatformImagePNG(_ image: PlatformImage) -> Data? {
    #if os(macOS)
    guard let tiff = image.tiffRepresentation,
          let rep = NSBitmapImageRep(data: tiff) else { return nil }
    return rep.representation(using: .png, properties: [:])
    #elseif os(iOS)
    return image.pngData()
    #else
    return nil
    #endif
}

func desktopSaveDownloadedFile(_ data: Data, filename: String) -> URL? {
    let cleanName = filename.trimmingCharacters(in: .whitespacesAndNewlines)
    let safeName = cleanName.isEmpty ? "pebble-file.bin" : URL(fileURLWithPath: cleanName).lastPathComponent
    #if os(macOS)
    let baseDir = FileManager.default.urls(for: .downloadsDirectory, in: .userDomainMask).first
        ?? FileManager.default.temporaryDirectory
    #else
    let baseDir = FileManager.default.temporaryDirectory
    #endif
    var dest = baseDir.appendingPathComponent(safeName)
    if FileManager.default.fileExists(atPath: dest.path) {
        let stem = dest.deletingPathExtension().lastPathComponent
        let ext = dest.pathExtension
        let stamp = Int(Date().timeIntervalSince1970)
        let altName = ext.isEmpty ? "\(stem)-\(stamp)" : "\(stem)-\(stamp).\(ext)"
        dest = baseDir.appendingPathComponent(altName)
    }
    do {
        try data.write(to: dest, options: .atomic)
        return dest
    } catch {
        return nil
    }
}

func desktopSaveScreenshotPNG(_ image: PlatformImage) -> URL? {
    guard let png = desktopEncodePlatformImagePNG(image) else { return nil }
    let stamp = Int(Date().timeIntervalSince1970)
    return desktopSaveDownloadedFile(png, filename: "pebble-desktop-\(stamp).png")
}

@MainActor
func desktopPresentShareURL(_ url: URL) {
    #if os(iOS)
    guard let scene = UIApplication.shared.connectedScenes.compactMap({ $0 as? UIWindowScene }).first(where: { $0.activationState == .foregroundActive }) ?? UIApplication.shared.connectedScenes.compactMap({ $0 as? UIWindowScene }).first,
          let root = scene.windows.first(where: { $0.isKeyWindow })?.rootViewController ?? scene.windows.first?.rootViewController else { return }
    var top = root
    while let presented = top.presentedViewController { top = presented }
    let vc = UIActivityViewController(activityItems: [url], applicationActivities: nil)
    if let pop = vc.popoverPresentationController {
        pop.sourceView = top.view
        pop.sourceRect = CGRect(x: top.view.bounds.midX, y: top.view.bounds.midY, width: 1, height: 1)
        pop.permittedArrowDirections = []
    }
    top.present(vc, animated: true)
    #elseif os(macOS)
    NSWorkspace.shared.activateFileViewerSelecting([url])
    #endif
}
