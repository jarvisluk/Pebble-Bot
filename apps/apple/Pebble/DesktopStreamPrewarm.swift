// GENERATED FROM pebble-kit/sdk/apple/PebbleDesktopKit/Sources/PebbleDesktopKit/DesktopStreamPrewarm.swift
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-apple-mesh.sh to update.

import CoreMedia
import Foundation
import Network
import VideoToolbox

// MARK: - Hardware HEVC Capability

/// Returns whether the current Apple device supports hardware-accelerated HEVC (H.265) decoding.
public func platformSupportsHardwareHEVC() -> Bool {
    DesktopStreamPrewarmer.supportsHardwareHEVC
}

// MARK: - Media Pipeline Prewarmer

/// Idempotent background prewarmer for Apple hardware desktop streaming primitives:
/// - `PebbleWebSocketSession.shared` (`URLSession` configuration & TLS stack)
/// - VideoToolbox hardware HEVC capability probe & supplemental decoders (macOS)
///
/// `AVSampleBufferDisplayLayer` is intentionally created lazily when a desktop stream
/// actually opens and released when idle, preventing CoreMedia `FigImageQueue`,
/// VideoToolbox, and IOSurface pools from spinning up while the app resides in background.
public enum DesktopStreamPrewarmer {
    /// Cached hardware HEVC decode capability for the current platform.
    public static let supportsHardwareHEVC: Bool = VTIsHardwareDecodeSupported(kCMVideoCodecType_HEVC)

    private static let prewarmToken: Void = {
        DispatchQueue.global(qos: .utility).async {
            _ = PebbleWebSocketSession.shared
            _ = supportsHardwareHEVC
            #if os(macOS) // nativecheck:allow
            VTRegisterSupplementalVideoDecoderIfAvailable(kCMVideoCodecType_HEVC)
            VTRegisterSupplementalVideoDecoderIfAvailable(kCMVideoCodecType_H264)
            #endif
        }
    }()

    /// Triggers one-time background prewarming of the streaming media pipeline.
    /// Safe to invoke repeatedly from app launch, menu bar open, or session entry.
    public static func prewarm() {
        _ = prewarmToken
    }

    /// Alias for `prewarm()` matching legacy call sites.
    public static func prewarmMediaPipeline() {
        prewarm()
    }

    /// Returns whether the current Apple device supports hardware-accelerated HEVC decoding.
    public static func platformSupportsHardwareHEVC() -> Bool {
        supportsHardwareHEVC
    }
}

// MARK: - Network Path State & Monitor

/// Snapshot of the active network path characteristics used for adaptive stream caps
/// (e.g., `1920x1080` + `net=cellular`) and timeout scaling.
public struct DesktopNetworkPathState: Equatable, Sendable {
    public static let cellularMaxWidth: Int = 1920
    public static let cellularMaxHeight: Int = 1080

    public let isCellular: Bool
    public let isCellularOnly: Bool
    public let isConstrained: Bool
    public let isExpensive: Bool

    public init(
        isCellular: Bool = false,
        isCellularOnly: Bool = false,
        isConstrained: Bool = false,
        isExpensive: Bool = false
    ) {
        self.isCellular = isCellular
        self.isCellularOnly = isCellularOnly
        self.isConstrained = isConstrained
        self.isExpensive = isExpensive
    }

    /// Extracts a `DesktopNetworkPathState` from a live `NWPath`.
    public static func from(path: NWPath) -> DesktopNetworkPathState {
        let hasWiFiOrWired = path.usesInterfaceType(.wifi) || path.usesInterfaceType(.wiredEthernet)
        let cellular = path.usesInterfaceType(.cellular)
            || (path.isExpensive && !hasWiFiOrWired)
        let cellularOnly = path.status == .satisfied
            && path.usesInterfaceType(.cellular)
            && !hasWiFiOrWired
        return DesktopNetworkPathState(
            isCellular: cellular,
            isCellularOnly: cellularOnly,
            isConstrained: path.isConstrained,
            isExpensive: path.isExpensive
        )
    }

    /// Recommended resolution cap when on cellular or constrained (Low Data Mode) paths.
    public var recommendedMaxResolution: (width: Int, height: Int)? {
        guard isCellular || isConstrained else { return nil }
        return (Self.cellularMaxWidth, Self.cellularMaxHeight)
    }

    /// Canonical `net` query parameter value (`"cellular"` when on cellular, `nil` otherwise).
    public var networkQueryValue: String? {
        isCellular ? "cellular" : nil
    }

    /// Multiplier for connection and first-frame timeouts under degraded network paths.
    public var timeoutMultiplier: Double {
        if isConstrained {
            return isCellular ? 2.0 : 1.75
        }
        if isCellular || isExpensive {
            return 1.5
        }
        return 1.0
    }

    /// Scales a base timeout duration according to the current path characteristics.
    public func scaledTimeout(_ baseTimeout: TimeInterval) -> TimeInterval {
        max(0, baseTimeout) * timeoutMultiplier
    }
}

/// Thread-safe `NWPathMonitor` wrapper tracking cellular, constrained, and expensive network paths.
public final class DesktopNetworkPathMonitor: @unchecked Sendable {
    public static let shared = DesktopNetworkPathMonitor(startImmediately: true)

    private let monitor: NWPathMonitor
    private let queue: DispatchQueue
    private let lock = NSLock()
    private var currentState: DesktopNetworkPathState = DesktopNetworkPathState()
    private var isStarted: Bool = false

    public init(
        startImmediately: Bool = true,
        queueLabel: String = "com.pebble.desktopkit.netpath"
    ) {
        self.monitor = NWPathMonitor()
        self.queue = DispatchQueue(label: queueLabel, qos: .utility)
        self.monitor.pathUpdateHandler = { [weak self] path in
            guard let self else { return }
            let next = DesktopNetworkPathState.from(path: path)
            self.lock.lock()
            self.currentState = next
            self.lock.unlock()
        }
        if startImmediately {
            start()
        }
    }

    deinit {
        stop()
    }

    public func start() {
        lock.lock()
        guard !isStarted else {
            lock.unlock()
            return
        }
        isStarted = true
        lock.unlock()
        monitor.start(queue: queue)
    }

    public func stop() {
        lock.lock()
        guard isStarted else {
            lock.unlock()
            return
        }
        isStarted = false
        lock.unlock()
        monitor.cancel()
    }

    public var state: DesktopNetworkPathState {
        lock.lock()
        let snapshot = currentState
        lock.unlock()
        return snapshot
    }

    public var isCellular: Bool {
        state.isCellular
    }

    public var isCellularOnly: Bool {
        state.isCellularOnly
    }

    public var isConstrained: Bool {
        state.isConstrained
    }

    public var isExpensive: Bool {
        state.isExpensive
    }

    internal func setStateForTesting(_ next: DesktopNetworkPathState) {
        lock.lock()
        currentState = next
        lock.unlock()
    }
}

// MARK: - Audio Latency Preset

/// Queue-depth presets for `AVAudioPlayerNode` PCM audio playback.
public enum DesktopAudioLatencyPreset: String, CaseIterable, Identifiable, Equatable, Sendable {
    /// Tight buffer ceiling (6 buffers, ~120ms at 20ms/packet) matching `bot-hub` low-latency tuning.
    case lowLatency = "low-latency"
    /// Wider jitter buffer ceiling (12 buffers, ~240ms at 20ms/packet) for lossy or high-jitter links.
    case balanced = "balanced"

    public var id: String { rawValue }

    public var maxQueuedBuffers: Int {
        switch self {
        case .lowLatency:
            return 6
        case .balanced:
            return 12
        }
    }

    /// Canonical i18n key for callers injecting localized latency preset labels.
    public var i18nKey: String {
        switch self {
        case .lowLatency:
            return "deskAudioLatencyLow"
        case .balanced:
            return "deskAudioLatencyBalanced"
        }
    }

    public var label: String {
        switch self {
        case .lowLatency:
            return "Low Latency"
        case .balanced:
            return "Balanced"
        }
    }

    /// Resolves a localized label using a `(key, defaultValue)` lookup closure.
    public func localizedLabel(_ localize: (String, String) -> String) -> String {
        localize(i18nKey, label)
    }

    /// Resolves a localized label using an optional key lookup, falling back to `label`.
    public func label(localizedBy localize: (String) -> String?) -> String {
        if let value = localize(i18nKey), !value.isEmpty {
            return value
        }
        return label
    }
}
