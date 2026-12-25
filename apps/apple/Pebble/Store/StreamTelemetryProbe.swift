import Foundation
import os
#if os(iOS)
import QuartzCore
import UIKit
#elseif os(macOS)
import AppKit
import CoreVideo
import QuartzCore
#endif

/// Unified JSONL telemetry schema (`pebble.streamlab.v1`) event record.
struct StreamTelemetryEvent: Codable, Equatable, Sendable {
    var schema: String = StreamTelemetryProbe.schemaVersion
    var platform: String
    var scenario: String
    var runId: String
    var tsMonoMs: Double
    var kind: String
    var frameDeltaMs: Double
    var liveChars: Int
    var liveCharGain: Int
    var liveBubbleHeightPx: Double
    var anchorId: String
    var anchorTopPx: Double
    var anchorDriftPx: Double
    var duplicate: Bool
    var blankAfterLive: Bool
    var longTaskMs: Double
    var meta: [String: String]
}

/// Summary statistics over recorded frame delta samples.
struct StreamTelemetryStats: Equatable, Sendable {
    var totalRecorded: Int
    var bufferedCount: Int
    var droppedCount: Int
    var frameSampleCount: Int
    var minFrameDeltaMs: Double
    var maxFrameDeltaMs: Double
    var avgFrameDeltaMs: Double
    var p95FrameDeltaMs: Double
}

/// Zero-overhead streaming & display frame telemetry probe for Apple clients.
///
/// Activated only when `PEBBLE_STREAMLAB_TELEMETRY_FILE` is set and non-empty.
/// When disabled (the default in production), `isEnabled` is `false`, no ring
/// buffer memory is allocated, and every recording call returns immediately.
final class StreamTelemetryProbe: @unchecked Sendable {
    static let schemaVersion = "pebble.streamlab.v1"
    static let defaultCapacity = 8192

    static let shared = StreamTelemetryProbe.fromEnvironment()

    let isEnabled: Bool
    let outputPath: String?
    let scenario: String
    let runId: String
    let platform: String
    let capacity: Int

    private let lock = NSLock()
    private let ioQueue = DispatchQueue(label: "ai.pebble.streamlab.telemetry.io", qos: .utility)
    private var ringBuffer: [StreamTelemetryEvent?]
    private var writeIndex: Int = 0
    private var bufferedCount: Int = 0
    private var totalRecorded: Int = 0
    private var droppedCount: Int = 0
    private let originUptimeNs: UInt64 = DispatchTime.now().uptimeNanoseconds

    // Display-link state (accessed on MainActor).
    private var lastDisplayTimestampSec: Double = 0
    private var displayAutoFlushCounter: Int = 0
    #if os(iOS)
    private var displayLink: CADisplayLink?
    private var displayLinkProxy: DisplayLinkProxy?
    #elseif os(macOS)
    private var displayLink: CADisplayLink?
    private var displayLinkProxy: DisplayLinkProxy?
    private var legacyDisplayLink: CVDisplayLink?
    private let displayCallbackState = MacDisplayLinkState()
    #endif

    static func fromEnvironment(_ env: [String: String] = ProcessInfo.processInfo.environment) -> StreamTelemetryProbe {
        let rawPath = env["PEBBLE_STREAMLAB_TELEMETRY_FILE"]?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        let path: String? = rawPath.isEmpty ? nil : rawPath
        let scenario = env["PEBBLE_STREAMLAB_SCENARIO"]?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        let runId = env["PEBBLE_STREAMLAB_RUN_ID"]?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        let envPlatform = env["PEBBLE_STREAMLAB_PLATFORM"]?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        let platform = envPlatform.isEmpty ? Self.detectPlatform() : envPlatform
        return StreamTelemetryProbe(
            outputPath: path,
            scenario: scenario,
            runId: runId,
            platform: platform,
            capacity: Self.defaultCapacity
        )
    }

    static func detectPlatform() -> String {
        #if os(macOS)
        return "macos"
        #elseif os(iOS)
        if Thread.isMainThread {
            return MainActor.assumeIsolated {
                UIDevice.current.userInterfaceIdiom == .pad ? "ipad" : "ios"
            }
        }
        return "ios"
        #else
        return "ios"
        #endif
    }

    init(
        outputPath: String?,
        scenario: String = "",
        runId: String = "",
        platform: String = StreamTelemetryProbe.detectPlatform(),
        capacity: Int = StreamTelemetryProbe.defaultCapacity
    ) {
        let trimmed = outputPath?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        let enabled = !trimmed.isEmpty
        self.isEnabled = enabled
        self.outputPath = enabled ? trimmed : nil
        self.scenario = scenario
        self.runId = runId
        self.platform = platform
        let resolvedCapacity = enabled ? max(1, capacity) : 0
        self.capacity = resolvedCapacity
        if enabled {
            self.ringBuffer = Array(repeating: nil, count: resolvedCapacity)
        } else {
            self.ringBuffer = []
        }
    }

    deinit {
        #if os(macOS)
        if let link = legacyDisplayLink {
            CVDisplayLinkStop(link)
        }
        #endif
    }

    @inline(__always)
    private func monotonicMs() -> Double {
        let nowNs = DispatchTime.now().uptimeNanoseconds
        let elapsedNs = nowNs >= originUptimeNs ? (nowNs - originUptimeNs) : 0
        return Double(elapsedNs) / 1_000_000.0
    }

    @inline(__always)
    private func append(_ event: StreamTelemetryEvent) {
        lock.lock()
        ringBuffer[writeIndex] = event
        writeIndex = (writeIndex + 1) % capacity
        totalRecorded += 1
        if bufferedCount < capacity {
            bufferedCount += 1
        } else {
            droppedCount += 1
        }
        lock.unlock()
    }

    @inline(__always)
    func recordFrame(
        deltaMs: Double,
        liveChars: Int = 0,
        liveCharGain: Int = 0,
        liveBubbleHeightPx: Double = 0,
        longTaskMs: Double = 0,
        meta: [String: String] = [:]
    ) {
        guard isEnabled else { return }
        append(
            StreamTelemetryEvent(
                platform: platform,
                scenario: scenario,
                runId: runId,
                tsMonoMs: monotonicMs(),
                kind: "frame",
                frameDeltaMs: deltaMs,
                liveChars: liveChars,
                liveCharGain: liveCharGain,
                liveBubbleHeightPx: liveBubbleHeightPx,
                anchorId: "",
                anchorTopPx: 0,
                anchorDriftPx: 0,
                duplicate: false,
                blankAfterLive: false,
                longTaskMs: longTaskMs,
                meta: meta
            )
        )
    }

    @inline(__always)
    func recordHandoff(
        liveChars: Int,
        blankAfterLive: Bool,
        duplicate: Bool,
        liveBubbleHeightPx: Double = 0,
        meta: [String: String] = [:]
    ) {
        guard isEnabled else { return }
        append(
            StreamTelemetryEvent(
                platform: platform,
                scenario: scenario,
                runId: runId,
                tsMonoMs: monotonicMs(),
                kind: "handoff",
                frameDeltaMs: 0,
                liveChars: liveChars,
                liveCharGain: 0,
                liveBubbleHeightPx: liveBubbleHeightPx,
                anchorId: "",
                anchorTopPx: 0,
                anchorDriftPx: 0,
                duplicate: duplicate,
                blankAfterLive: blankAfterLive,
                longTaskMs: 0,
                meta: meta
            )
        )
    }

    @inline(__always)
    func recordAnchor(
        id: String,
        topPx: Double,
        driftPx: Double,
        meta: [String: String] = [:]
    ) {
        guard isEnabled else { return }
        append(
            StreamTelemetryEvent(
                platform: platform,
                scenario: scenario,
                runId: runId,
                tsMonoMs: monotonicMs(),
                kind: "anchor",
                frameDeltaMs: 0,
                liveChars: 0,
                liveCharGain: 0,
                liveBubbleHeightPx: 0,
                anchorId: id,
                anchorTopPx: topPx,
                anchorDriftPx: driftPx,
                duplicate: false,
                blankAfterLive: false,
                longTaskMs: 0,
                meta: meta
            )
        )
    }

    @inline(__always)
    func recordError(_ message: String, meta: [String: String] = [:]) {
        guard isEnabled else { return }
        var enriched = meta
        enriched["message"] = message
        append(
            StreamTelemetryEvent(
                platform: platform,
                scenario: scenario,
                runId: runId,
                tsMonoMs: monotonicMs(),
                kind: "error",
                frameDeltaMs: 0,
                liveChars: 0,
                liveCharGain: 0,
                liveBubbleHeightPx: 0,
                anchorId: "",
                anchorTopPx: 0,
                anchorDriftPx: 0,
                duplicate: false,
                blankAfterLive: false,
                longTaskMs: 0,
                meta: enriched
            )
        )
    }

    /// Computes summary statistics over currently buffered frame events.
    func snapshotStats() -> StreamTelemetryStats {
        guard isEnabled else {
            return StreamTelemetryStats(
                totalRecorded: 0,
                bufferedCount: 0,
                droppedCount: 0,
                frameSampleCount: 0,
                minFrameDeltaMs: 0,
                maxFrameDeltaMs: 0,
                avgFrameDeltaMs: 0,
                p95FrameDeltaMs: 0
            )
        }
        lock.lock()
        let total = totalRecorded
        let count = bufferedCount
        let dropped = droppedCount
        let events = drainLocked(clear: false)
        lock.unlock()

        let deltas = events.lazy.filter { $0.kind == "frame" && $0.frameDeltaMs > 0 }.map(\.frameDeltaMs).sorted()
        guard !deltas.isEmpty else {
            return StreamTelemetryStats(
                totalRecorded: total,
                bufferedCount: count,
                droppedCount: dropped,
                frameSampleCount: 0,
                minFrameDeltaMs: 0,
                maxFrameDeltaMs: 0,
                avgFrameDeltaMs: 0,
                p95FrameDeltaMs: 0
            )
        }
        let sum = deltas.reduce(0, +)
        let p95Index = min(deltas.count - 1, Int(ceil(Double(deltas.count) * 0.95)) - 1)
        return StreamTelemetryStats(
            totalRecorded: total,
            bufferedCount: count,
            droppedCount: dropped,
            frameSampleCount: deltas.count,
            minFrameDeltaMs: deltas[0],
            maxFrameDeltaMs: deltas[deltas.count - 1],
            avgFrameDeltaMs: sum / Double(deltas.count),
            p95FrameDeltaMs: deltas[max(0, p95Index)]
        )
    }

    /// Asynchronously serializes and appends buffered events as JSONL.
    func flush() {
        guard isEnabled, let path = outputPath else { return }
        lock.lock()
        let events = drainLocked(clear: true)
        lock.unlock()
        guard !events.isEmpty else { return }
        ioQueue.async {
            Self.writeJSONL(events, to: path)
        }
    }

    /// Synchronously serializes and appends buffered events as JSONL.
    /// Intended for tests or clean shutdown.
    func flushSync() {
        guard isEnabled, let path = outputPath else { return }
        lock.lock()
        let events = drainLocked(clear: true)
        lock.unlock()
        guard !events.isEmpty else { return }
        ioQueue.sync {
            Self.writeJSONL(events, to: path)
        }
    }

    private func drainLocked(clear: Bool) -> [StreamTelemetryEvent] {
        guard bufferedCount > 0 else { return [] }
        var out: [StreamTelemetryEvent] = []
        out.reserveCapacity(bufferedCount)
        let start = (writeIndex - bufferedCount + capacity) % capacity
        for i in 0..<bufferedCount {
            let idx = (start + i) % capacity
            if let ev = ringBuffer[idx] {
                out.append(ev)
            }
            if clear {
                ringBuffer[idx] = nil
            }
        }
        if clear {
            writeIndex = 0
            bufferedCount = 0
        }
        return out
    }

    private static func writeJSONL(_ events: [StreamTelemetryEvent], to path: String) {
        let encoder = JSONEncoder()
        var data = Data()
        data.reserveCapacity(events.count * 256)
        for ev in events {
            guard let line = try? encoder.encode(ev) else { continue }
            data.append(line)
            data.append(0x0A) // '\n'
        }
        guard !data.isEmpty else { return }
        let url = URL(fileURLWithPath: path)
        let fm = FileManager.default
        let dir = url.deletingLastPathComponent()
        if !fm.fileExists(atPath: dir.path) {
            try? fm.createDirectory(at: dir, withIntermediateDirectories: true)
        }
        if fm.fileExists(atPath: path) {
            if let handle = try? FileHandle(forWritingTo: url) {
                defer { try? handle.close() }
                _ = try? handle.seekToEnd()
                try? handle.write(contentsOf: data)
            }
        } else {
            try? data.write(to: url, options: .atomic)
        }
    }

    // MARK: - Display Frame Sampling

    #if os(iOS) || os(macOS)
    @available(macOS 14.0, *)
    @MainActor
    private func recordDisplayLinkTick(_ link: CADisplayLink) {
        let ts = link.timestamp
        let rawDurMs = link.duration * 1000.0
        let nominalMs: Double = (rawDurMs >= 4.0 && rawDurMs <= 34.0) ? rawDurMs : 16.667
        if lastDisplayTimestampSec > 0 && ts > lastDisplayTimestampSec {
            let deltaMs = (ts - lastDisplayTimestampSec) * 1000.0
            let hitchThresholdMs = max(nominalMs * 1.5, 22.0)
            let hitchMs = deltaMs > hitchThresholdMs ? max(0.0, deltaMs - nominalMs) : 0.0
            let epochMs = Date().timeIntervalSince1970 * 1000.0
            recordFrame(
                deltaMs: deltaMs,
                longTaskMs: deltaMs > 50.0 ? deltaMs : 0.0,
                meta: [
                    "source": "displayLink",
                    "epochMs": String(format: "%.2f", epochMs),
                    "nominalMs": String(format: "%.3f", nominalMs),
                    "hitchMs": String(format: "%.3f", hitchMs),
                ]
            )
            displayAutoFlushCounter += 1
            if displayAutoFlushCounter >= 12 {
                displayAutoFlushCounter = 0
                flush()
            }
        }
        lastDisplayTimestampSec = ts
    }
    #endif

    @MainActor
    func startDisplaySampling() {
        guard isEnabled else { return }
        #if os(iOS)
        guard displayLink == nil else { return }
        lastDisplayTimestampSec = 0
        displayAutoFlushCounter = 0
        let proxy = DisplayLinkProxy { [weak self] link in
            self?.recordDisplayLinkTick(link)
        }
        let link = CADisplayLink(target: proxy, selector: #selector(DisplayLinkProxy.handleTick(_:)))
        link.add(to: .main, forMode: .common)
        self.displayLinkProxy = proxy
        self.displayLink = link
        #elseif os(macOS)
        guard displayLink == nil && legacyDisplayLink == nil else { return }
        if #available(macOS 14.0, *), let screen = NSScreen.main ?? NSScreen.screens.first {
            lastDisplayTimestampSec = 0
            displayAutoFlushCounter = 0
            let proxy = DisplayLinkProxy { [weak self] link in
                self?.recordDisplayLinkTick(link)
            }
            let link = screen.displayLink(target: proxy, selector: #selector(DisplayLinkProxy.handleTick(_:)))
            link.add(to: .main, forMode: .common)
            self.displayLinkProxy = proxy
            self.displayLink = link
            return
        }
        displayCallbackState.reset()
        var link: CVDisplayLink?
        guard CVDisplayLinkCreateWithActiveCGDisplays(&link) == kCVReturnSuccess, let created = link else {
            recordError("CVDisplayLinkCreateWithActiveCGDisplays failed")
            return
        }
        let ctx = Unmanaged.passUnretained(self).toOpaque()
        let callback: CVDisplayLinkOutputCallback = { _, inNow, _, _, _, userInfo in
            guard let userInfo else { return kCVReturnSuccess }
            let probe = Unmanaged<StreamTelemetryProbe>.fromOpaque(userInfo).takeUnretainedValue()
            let nowHost = inNow.pointee.hostTime
            let prevHost = probe.displayCallbackState.swapLastHostTime(nowHost)
            if prevHost > 0 && nowHost > prevHost {
                let freq = CVGetHostClockFrequency()
                if freq > 0 {
                    let deltaMs = (Double(nowHost - prevHost) / freq) * 1000.0
                    let epochMs = Date().timeIntervalSince1970 * 1000.0
                    let hitchMs = deltaMs > 25.0 ? max(0.0, deltaMs - 16.667) : 0.0
                    probe.recordFrame(
                        deltaMs: deltaMs,
                        longTaskMs: deltaMs > 50.0 ? deltaMs : 0.0,
                        meta: [
                            "source": "displayLink",
                            "epochMs": String(format: "%.2f", epochMs),
                            "nominalMs": "16.667",
                            "hitchMs": String(format: "%.3f", hitchMs),
                        ]
                    )
                }
            }
            return kCVReturnSuccess
        }
        let setStatus = CVDisplayLinkSetOutputCallback(created, callback, ctx)
        guard setStatus == kCVReturnSuccess else {
            recordError("CVDisplayLinkSetOutputCallback failed: \(setStatus)")
            return
        }
        let startStatus = CVDisplayLinkStart(created)
        guard startStatus == kCVReturnSuccess else {
            recordError("CVDisplayLinkStart failed: \(startStatus)")
            return
        }
        self.legacyDisplayLink = created
        #endif
    }

    @MainActor
    func stopDisplaySampling() {
        #if os(iOS)
        displayLink?.invalidate()
        displayLink = nil
        displayLinkProxy = nil
        lastDisplayTimestampSec = 0
        displayAutoFlushCounter = 0
        #elseif os(macOS)
        displayLink?.invalidate()
        displayLink = nil
        displayLinkProxy = nil
        lastDisplayTimestampSec = 0
        displayAutoFlushCounter = 0
        if let link = legacyDisplayLink {
            CVDisplayLinkStop(link)
            legacyDisplayLink = nil
        }
        displayCallbackState.reset()
        #endif
        if isEnabled {
            flush()
        }
    }
}

private final class DisplayLinkProxy: NSObject {
    private let onTick: (CADisplayLink) -> Void

    init(onTick: @escaping (CADisplayLink) -> Void) {
        self.onTick = onTick
    }

    @objc func handleTick(_ link: CADisplayLink) {
        onTick(link)
    }
}

#if os(macOS)
private final class MacDisplayLinkState: @unchecked Sendable {
    private let lock = NSLock()
    private var lastHostTime: UInt64 = 0

    func swapLastHostTime(_ next: UInt64) -> UInt64 {
        lock.lock()
        let prev = lastHostTime
        lastHostTime = next
        lock.unlock()
        return prev
    }

    func reset() {
        lock.lock()
        lastHostTime = 0
        lock.unlock()
    }
}
#endif
