// GENERATED FROM pebble-kit/sdk/apple/PebbleDesktopKit/Sources/PebbleDesktopKit/PebbleDiagnosticsLogger.swift
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-diaglog.sh to update.

import Darwin
import Foundation
import os
#if canImport(MetricKit)
import MetricKit
#endif
#if canImport(UIKit)
import UIKit
#endif

// MARK: - Diagnostic Log Wire Models

public struct DiagLogEntry: Codable, Identifiable, Hashable, Sendable {
    public var seq: UInt64
    public var ts: Int64
    public var level: String
    public var source: String
    public var sourceId: String?
    public var sourceName: String?
    public var category: String
    public var message: String
    public var fields: [String: String]?

    public var id: String { "\(seq)-\(ts)-\(category)-\(message.prefix(24))" }

    public init(
        seq: UInt64,
        ts: Int64,
        level: String,
        source: String,
        sourceId: String? = nil,
        sourceName: String? = nil,
        category: String,
        message: String,
        fields: [String: String]? = nil
    ) {
        self.seq = seq
        self.ts = ts
        self.level = level
        self.source = source
        self.sourceId = sourceId
        self.sourceName = sourceName
        self.category = category
        self.message = message
        self.fields = fields
    }
}

public struct DiagLogSourceSummary: Codable, Identifiable, Hashable, Sendable {
    public var source: String
    public var sourceId: String?
    public var sourceName: String?
    public var count: Int
    public var lastTs: Int64
    public var errorCount: Int?

    public var id: String { "\(source)|\(sourceId ?? "")" }

    public init(
        source: String,
        sourceId: String? = nil,
        sourceName: String? = nil,
        count: Int,
        lastTs: Int64,
        errorCount: Int? = nil
    ) {
        self.source = source
        self.sourceId = sourceId
        self.sourceName = sourceName
        self.count = count
        self.lastTs = lastTs
        self.errorCount = errorCount
    }
}

public struct DiagLogsResponse: Codable, Sendable {
    public var entries: [DiagLogEntry]
    public var latestSeq: UInt64
    public var sources: [DiagLogSourceSummary]
    public var total: Int?
    public var enabled: Bool?

    public init(
        entries: [DiagLogEntry] = [],
        latestSeq: UInt64 = 0,
        sources: [DiagLogSourceSummary] = [],
        total: Int? = nil,
        enabled: Bool? = nil
    ) {
        self.entries = entries
        self.latestSeq = latestSeq
        self.sources = sources
        self.total = total
        self.enabled = enabled
    }
}

public struct DiagLogsUploadResponse: Codable, Sendable {
    public var accepted: Int?
    public var latestSeq: UInt64?

    public init(accepted: Int? = nil, latestSeq: UInt64? = nil) {
        self.accepted = accepted
        self.latestSeq = latestSeq
    }
}

// MARK: - Transport Protocol

@MainActor
public protocol DiagLogTransport: AnyObject {
    var canUploadDiagLogs: Bool { get }
    func uploadDebugLogs(
        source: String,
        sourceId: String,
        sourceName: String,
        entries: [DiagLogEntry]
    ) async throws -> Int
}

// MARK: - Crash Persistence & MetricKit

private struct DiagCrashRecord: Codable, Sendable {
    var ts: Int64
    var name: String
    var reason: String
    var stack: [String]
}

internal enum DiagJSONCodec {
    private static let encoderLock = NSLock()
    private static let decoderLock = NSLock()
    private static let sharedEncoder = JSONEncoder()
    private static let sharedDecoder = JSONDecoder()

    static func encode<T: Encodable>(_ value: T) throws -> Data {
        encoderLock.lock()
        defer { encoderLock.unlock() }
        return try sharedEncoder.encode(value)
    }

    static func decode<T: Decodable>(_ type: T.Type, from data: Data) throws -> T {
        decoderLock.lock()
        defer { decoderLock.unlock() }
        return try sharedDecoder.decode(type, from: data)
    }

    static func withDecoder<R>(_ body: (JSONDecoder) throws -> R) rethrows -> R {
        decoderLock.lock()
        defer { decoderLock.unlock() }
        return try body(sharedDecoder)
    }
}

private nonisolated(unsafe) var diagPreviousExceptionHandler: (@convention(c) (NSException) -> Void)?
private nonisolated(unsafe) var diagCrashFileURL: URL?

private func diagUncaughtExceptionHandler(_ exception: NSException) {
    if let url = diagCrashFileURL {
        let record = DiagCrashRecord(
            ts: Int64(Date().timeIntervalSince1970 * 1000),
            name: exception.name.rawValue,
            reason: exception.reason ?? "",
            stack: Array(exception.callStackSymbols.prefix(20))
        )
        if let data = try? DiagJSONCodec.encode(record) {
            try? data.write(to: url, options: .atomic)
        }
    }
    diagPreviousExceptionHandler?(exception)
}

#if canImport(MetricKit)
@available(iOS 14.0, macOS 12.0, *)
internal final class DiagMetricKitSubscriber: NSObject, MXMetricManagerSubscriber {
    #if !os(macOS)
    nonisolated func didReceive(_ payloads: [MXMetricPayload]) {
        for payload in payloads {
            var fields: [String: String] = ["kind": "mx_metric"]
            var peakMB: Double?
            var avgSuspendedMB: Double?
            if let mem = payload.memoryMetrics {
                let peak = mem.peakMemoryUsage.converted(to: .megabytes).value
                peakMB = peak
                fields["peakMemoryMB"] = String(format: "%.1f", peak)
                let avgSusp = mem.averageSuspendedMemory.averageMeasurement.converted(to: .megabytes).value
                avgSuspendedMB = avgSusp
                fields["avgSuspendedMB"] = String(format: "%.1f", avgSusp)
            }
            var fgJetsam = 0
            var bgJetsam = 0
            if let exits = payload.applicationExitMetrics {
                fgJetsam = exits.foregroundExitData.cumulativeMemoryResourceLimitExitCount
                bgJetsam = exits.backgroundExitData.cumulativeMemoryResourceLimitExitCount
                fields["fgJetsamCount"] = "\(fgJetsam)"
                fields["bgJetsamCount"] = "\(bgJetsam)"
                fields["jetsamCount"] = "\(fgJetsam + bgJetsam)"
                let fgWatchdog = exits.foregroundExitData.cumulativeAppWatchdogExitCount
                let bgWatchdog = exits.backgroundExitData.cumulativeAppWatchdogExitCount
                if fgWatchdog + bgWatchdog > 0 {
                    fields["watchdogExitCount"] = "\(fgWatchdog + bgWatchdog)"
                }
            }
            guard peakMB != nil || fgJetsam > 0 || bgJetsam > 0 else { continue }
            let jetsamTotal = fgJetsam + bgJetsam
            let level = jetsamTotal > 0 ? "warn" : "info"
            let peakStr = peakMB.map { String(format: "%.1fMB", $0) } ?? "n/a"
            let suspStr = avgSuspendedMB.map { String(format: "%.1fMB", $0) } ?? "n/a"
            let msg = "MetricKit memory: peak=\(peakStr) avgSuspended=\(suspStr) jetsam=\(jetsamTotal)"
            let capturedFields = fields
            Task { @MainActor in
                ClientDiagnosticsLogger.shared.log(level, category: "memory", msg, fields: capturedFields)
            }
        }
    }
    #endif

    nonisolated func didReceive(_ payloads: [MXDiagnosticPayload]) {
        for payload in payloads {
            if let crashes = payload.crashDiagnostics {
                for crash in crashes {
                    var fields: [String: String] = ["kind": "mx_crash"]
                    if let sig = crash.signal { fields["signal"] = sig.stringValue }
                    if let excType = crash.exceptionType { fields["exceptionType"] = excType.stringValue }
                    if let excCode = crash.exceptionCode { fields["exceptionCode"] = excCode.stringValue }
                    if let reason = crash.terminationReason, !reason.isEmpty {
                        fields["terminationReason"] = String(reason.prefix(240))
                    }
                    let frames = Self.extractTopFrames(from: crash.callStackTree.jsonRepresentation())
                    if !frames.isEmpty { fields["topFrames"] = frames }
                    let msg = "MetricKit crash: \(crash.terminationReason ?? "signal \(crash.signal?.stringValue ?? "unknown")")"
                    let capturedFields = fields
                    Task { @MainActor in
                        ClientDiagnosticsLogger.shared.log("error", category: "crash", msg, fields: capturedFields)
                    }
                }
            }
            if let hangs = payload.hangDiagnostics {
                for hang in hangs {
                    var fields: [String: String] = ["kind": "mx_hang"]
                    let sec = hang.hangDuration.converted(to: .seconds).value
                    fields["durationSec"] = String(format: "%.2f", sec)
                    let frames = Self.extractTopFrames(from: hang.callStackTree.jsonRepresentation())
                    if !frames.isEmpty { fields["topFrames"] = frames }
                    let msg = String(format: "MetricKit hang: %.2fs", sec)
                    let capturedFields = fields
                    Task { @MainActor in
                        ClientDiagnosticsLogger.shared.log("error", category: "crash", msg, fields: capturedFields)
                    }
                }
            }
            if let cpuExceptions = payload.cpuExceptionDiagnostics {
                for cpu in cpuExceptions {
                    var fields: [String: String] = ["kind": "mx_cpu_exception"]
                    let totalCPUSec = cpu.totalCPUTime.converted(to: .seconds).value
                    let totalSampledSec = cpu.totalSampledTime.converted(to: .seconds).value
                    fields["totalCPUTimeSec"] = String(format: "%.2f", totalCPUSec)
                    fields["totalSampledTimeSec"] = String(format: "%.2f", totalSampledSec)
                    if totalSampledSec > 0 {
                        fields["avgCPUPercent"] = String(format: "%.1f", (totalCPUSec / totalSampledSec) * 100.0)
                    }
                    let frames = Self.extractTopFrames(from: cpu.callStackTree.jsonRepresentation())
                    if !frames.isEmpty { fields["topFrames"] = frames }
                    let msg = String(format: "MetricKit cpu_exception: %.1fs/%.1fs", totalCPUSec, totalSampledSec)
                    let capturedFields = fields
                    Task { @MainActor in
                        ClientDiagnosticsLogger.shared.log("warn", category: "energy", msg, fields: capturedFields)
                    }
                }
            }
        }
    }

    internal nonisolated static func extractTopFrames(from data: Data) -> String {
        guard let root = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
              let stacks = root["callStacks"] as? [[String: Any]] else { return "" }

        let nonEmptyStacks = stacks.filter {
            guard let roots = $0["callStackRootFrames"] as? [[String: Any]] else { return false }
            return !roots.isEmpty
        }
        guard let selectedStack = nonEmptyStacks.first(where: { ($0["threadAttributed"] as? Bool) == true })
            ?? nonEmptyStacks.first(where: { ($0["isMainThread"] as? Bool) == true })
            ?? nonEmptyStacks.first(where: {
                (($0["threadName"] as? String)?.lowercased().contains("main")) == true
            })
            ?? nonEmptyStacks.first,
            let rootFrames = selectedStack["callStackRootFrames"] as? [[String: Any]],
            var current = rootFrames.first else {
            return ""
        }

        let maxOutputFrames = 20
        let maxWalkDepth = 4096
        var collapsed: [(label: String, count: Int)] = []
        collapsed.reserveCapacity(maxOutputFrames)
        var visited = 0

        while visited < maxWalkDepth {
            visited += 1
            if let bin = current["binaryName"] as? String, !bin.isEmpty {
                let offset = (current["offsetIntoBinaryTextSegment"] as? NSNumber)?.stringValue ?? ""
                let label = offset.isEmpty ? bin : "\(bin)+\(offset)"
                if let lastIdx = collapsed.indices.last, collapsed[lastIdx].label == label {
                    collapsed[lastIdx].count += 1
                } else if collapsed.count < maxOutputFrames {
                    collapsed.append((label: label, count: 1))
                } else {
                    break
                }
            }
            guard let sub = current["subFrames"] as? [[String: Any]], !sub.isEmpty else { break }
            if sub.count == 1 {
                current = sub[0]
            } else {
                var best = sub[0]
                var bestSamples = (best["sampleCount"] as? NSNumber)?.intValue ?? 0
                for candidate in sub.dropFirst() {
                    let samples = (candidate["sampleCount"] as? NSNumber)?.intValue ?? 0
                    if samples > bestSamples {
                        best = candidate
                        bestSamples = samples
                    }
                }
                current = best
            }
        }

        return collapsed
            .map { $0.count > 1 ? "\($0.label) x\($0.count)" : $0.label }
            .joined(separator: " -> ")
    }
}
#endif

// MARK: - Persistent Disk Writer (owned exclusively by diskQueue)

internal final class DiagDiskWriter: @unchecked Sendable {
    private var scratchLine = Data(capacity: 512)
    private var handle: FileHandle?
    private var openPath: String?
    private var currentSize: Int = 0
    private var dirCreated: Bool = false

    func close() {
        if let h = handle {
            try? h.close()
        }
        handle = nil
        openPath = nil
        currentSize = 0
    }

    func removeFile(at url: URL) {
        if openPath == url.path {
            close()
        }
        try? FileManager.default.removeItem(at: url)
    }

    /// Zero-`JSONEncoder` UTF-8 JSONL serializer for `DiagLogEntry`, reusing `out` buffer capacity.
    internal static func encodeEntryLine(_ entry: DiagLogEntry, into out: inout Data) {
        out.removeAll(keepingCapacity: true)
        out.append(contentsOf: #"{"seq":"#.utf8)
        appendUInt64ASCII(entry.seq, to: &out)
        out.append(contentsOf: #","ts":"#.utf8)
        appendInt64ASCII(entry.ts, to: &out)
        out.append(contentsOf: #","level":""#.utf8)
        appendEscapedJSONString(entry.level, to: &out)
        out.append(contentsOf: #"","source":""#.utf8)
        appendEscapedJSONString(entry.source, to: &out)
        out.append(0x22)
        if let sourceId = entry.sourceId {
            out.append(contentsOf: #","sourceId":""#.utf8)
            appendEscapedJSONString(sourceId, to: &out)
            out.append(0x22)
        }
        if let sourceName = entry.sourceName {
            out.append(contentsOf: #","sourceName":""#.utf8)
            appendEscapedJSONString(sourceName, to: &out)
            out.append(0x22)
        }
        out.append(contentsOf: #","category":""#.utf8)
        appendEscapedJSONString(entry.category, to: &out)
        out.append(contentsOf: #"","message":""#.utf8)
        appendEscapedJSONString(entry.message, to: &out)
        out.append(0x22)
        if let fields = entry.fields {
            out.append(contentsOf: #","fields":{"#.utf8)
            var first = true
            for (k, v) in fields {
                if !first { out.append(0x2C) }
                first = false
                out.append(0x22)
                appendEscapedJSONString(k, to: &out)
                out.append(contentsOf: #"":""#.utf8)
                appendEscapedJSONString(v, to: &out)
                out.append(0x22)
            }
            out.append(0x7D)
        }
        out.append(0x7D)
        out.append(0x0A)
    }

    @inline(__always)
    private static func appendUInt64ASCII(_ value: UInt64, to out: inout Data) {
        if value < 10 {
            out.append(UInt8(0x30 + value))
            return
        }
        var buf: (UInt8, UInt8, UInt8, UInt8, UInt8, UInt8, UInt8, UInt8,
                  UInt8, UInt8, UInt8, UInt8, UInt8, UInt8, UInt8, UInt8,
                  UInt8, UInt8, UInt8, UInt8) = (0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0)
        withUnsafeMutableBytes(of: &buf) { raw in
            var idx = 20
            var n = value
            while n > 0 {
                idx &-= 1
                raw[idx] = UInt8(0x30 &+ (n % 10))
                n /= 10
            }
            out.append(raw.baseAddress!.assumingMemoryBound(to: UInt8.self).advanced(by: idx), count: 20 - idx)
        }
    }

    @inline(__always)
    private static func appendInt64ASCII(_ value: Int64, to out: inout Data) {
        if value < 0 {
            out.append(0x2D) // '-'
            appendUInt64ASCII(value.magnitude, to: &out)
        } else {
            appendUInt64ASCII(UInt64(value), to: &out)
        }
    }

    private static let hexDigits: (UInt8, UInt8, UInt8, UInt8, UInt8, UInt8, UInt8, UInt8,
                                   UInt8, UInt8, UInt8, UInt8, UInt8, UInt8, UInt8, UInt8) = (
        0x30, 0x31, 0x32, 0x33, 0x34, 0x35, 0x36, 0x37,
        0x38, 0x39, 0x61, 0x62, 0x63, 0x64, 0x65, 0x66
    )

    @inline(__always)
    private static func hexByte(_ nibble: UInt8) -> UInt8 {
        withUnsafeBytes(of: hexDigits) { $0[Int(nibble & 0x0F)] }
    }

    private static func appendEscapedJSONString(_ value: String, to out: inout Data) {
        let utf8 = value.utf8
        if utf8.allSatisfy({ $0 >= 0x20 && $0 != 0x22 && $0 != 0x5C }) {
            out.append(contentsOf: utf8)
            return
        }
        for b in utf8 {
            switch b {
            case 0x22:
                out.append(0x5C); out.append(0x22)
            case 0x5C:
                out.append(0x5C); out.append(0x5C)
            case 0x08:
                out.append(0x5C); out.append(0x62)
            case 0x0C:
                out.append(0x5C); out.append(0x66)
            case 0x0A:
                out.append(0x5C); out.append(0x6E)
            case 0x0D:
                out.append(0x5C); out.append(0x72)
            case 0x09:
                out.append(0x5C); out.append(0x74)
            case 0x00..<0x20:
                out.append(0x5C); out.append(0x75); out.append(0x30); out.append(0x30)
                out.append(hexByte(b >> 4))
                out.append(hexByte(b & 0x0F))
            default:
                out.append(b)
            }
        }
    }

    func append(_ entry: DiagLogEntry, to url: URL, maxBytes: Int, trimBytes: Int) {
        Self.encodeEntryLine(entry, into: &scratchLine)
        let line = scratchLine
        let path = url.path

        if handle == nil || openPath != path {
            close()
            let fm = FileManager.default
            if !dirCreated {
                try? fm.createDirectory(at: url.deletingLastPathComponent(), withIntermediateDirectories: true)
                dirCreated = true
            }
            if !fm.fileExists(atPath: path) {
                try? line.write(to: url, options: .atomic)
                if let h = try? FileHandle(forWritingTo: url) {
                    _ = try? h.seekToEnd()
                    handle = h
                    openPath = path
                    currentSize = line.count
                }
                return
            }
            if let h = try? FileHandle(forWritingTo: url) {
                let endOff = (try? h.seekToEnd()) ?? 0
                handle = h
                openPath = path
                currentSize = Int(endOff)
            } else {
                return
            }
        }

        if let h = handle {
            do {
                try h.write(contentsOf: line)
                currentSize += line.count
            } catch {
                close()
                return
            }
        }

        if currentSize > maxBytes {
            close()
            if let full = try? Data(contentsOf: url), full.count > trimBytes {
                var slice = full.suffix(trimBytes)
                if let nl = slice.firstIndex(of: 0x0A), nl < slice.endIndex {
                    slice = slice[slice.index(after: nl)...]
                }
                let trimmed = Data(slice)
                try? trimmed.write(to: url, options: .atomic)
                if let h = try? FileHandle(forWritingTo: url) {
                    _ = try? h.seekToEnd()
                    handle = h
                    openPath = path
                    currentSize = trimmed.count
                }
            }
        }
    }
}

// MARK: - ClientDiagnosticsLogger

@MainActor
public final class ClientDiagnosticsLogger {
    public static let shared = ClientDiagnosticsLogger()

    private static let processStartUnixTime: TimeInterval = {
        var info = kinfo_proc()
        var size = MemoryLayout<kinfo_proc>.stride
        var mib: [Int32] = [CTL_KERN, KERN_PROC, KERN_PROC_PID, getpid()]
        let result = mib.withUnsafeMutableBufferPointer { ptr in
            sysctl(ptr.baseAddress, u_int(ptr.count), &info, &size, nil, 0)
        }
        if result == 0 {
            let tv = info.kp_proc.p_starttime
            if tv.tv_sec > 0 {
                return TimeInterval(tv.tv_sec) + TimeInterval(tv.tv_usec) / 1_000_000.0
            }
        }
        return Date().timeIntervalSince1970
    }()

    private var coldStartRecorded = false
    private let maxRingCount = 500
    private let maxPendingCount = 240
    private let maxDiskBytes = 512 * 1024
    private let trimTargetBytes = 384 * 1024
    private let deviceIDKey = "pebble.diag.device_id"
    private let sessionActiveKey = "pebble.diag.session_active"
    private let diskQueue = DispatchQueue(label: "ai.pebble.diag.disk", qos: .utility)
    private let osLog = Logger(
        subsystem: Bundle.main.bundleIdentifier ?? "ai.pebble",
        category: "diag"
    )

    private let diskWriter = DiagDiskWriter()

    private var ring: [DiagLogEntry] = []
    private var ringHead: Int = 0
    private var pending: [DiagLogEntry] = []
    private var pendingHead: Int = 0
    private var localSeq: UInt64 = 0
    private weak var transport: (any DiagLogTransport)?
    private var flushTask: Task<Void, Never>?
    private var flushing = false
    private var consecutiveFlushFailures = 0
    private var sessionStarted = false
    private var exceptionHandlerInstalled = false
    #if canImport(MetricKit)
    private var metricKitSubscriber: AnyObject?
    #endif

    private let currentLogURL: URL?
    private let prevLogURL: URL?
    private let crashFileURL: URL?

    public let source: String
    public let sourceId: String
    public let sourceName: String

    private init() {
        #if os(macOS)
        let diagSource = "macos"
        let deviceName = Host.current().localizedName ?? ProcessInfo.processInfo.hostName
        #elseif canImport(UIKit)
        let diagSource = UIDevice.current.userInterfaceIdiom == .pad ? "ipados" : "ios"
        let deviceName = UIDevice.current.name
        #else
        let diagSource = "client"
        let deviceName = ProcessInfo.processInfo.hostName
        #endif

        self.source = diagSource
        self.sourceName = deviceName
        if let saved = UserDefaults.standard.string(forKey: deviceIDKey), !saved.isEmpty {
            self.sourceId = saved
        } else {
            let fresh = "\(diagSource)-\(UUID().uuidString.prefix(8).lowercased())"
            UserDefaults.standard.set(fresh, forKey: deviceIDKey)
            self.sourceId = fresh
        }

        if let caches = FileManager.default.urls(for: .cachesDirectory, in: .userDomainMask).first {
            let dir = caches.appendingPathComponent("PebbleDiagnostics", isDirectory: true)
            self.currentLogURL = dir.appendingPathComponent("session-current.jsonl")
            self.prevLogURL = dir.appendingPathComponent("session-prev.jsonl")
            self.crashFileURL = dir.appendingPathComponent("crash-last.json")
        } else {
            self.currentLogURL = nil
            self.prevLogURL = nil
            self.crashFileURL = nil
        }
    }

    public func startSession() {
        guard !sessionStarted else { return }
        sessionStarted = true
        let wasActive = UserDefaults.standard.bool(forKey: sessionActiveKey)
        UserDefaults.standard.set(true, forKey: sessionActiveKey)

        let curURL = currentLogURL
        let prevURL = prevLogURL
        let crashURL = crashFileURL
        let writer = diskWriter

        installExceptionHandler()
        registerMetricKit()

        diskQueue.async { [weak self] in
            writer.close()
            var crashRecord: DiagCrashRecord?
            var prevTail: [DiagLogEntry] = []
            let fm = FileManager.default
            if let curURL {
                try? fm.createDirectory(at: curURL.deletingLastPathComponent(), withIntermediateDirectories: true)
            }
            if let curURL, let prevURL, fm.fileExists(atPath: curURL.path) {
                let size = (try? fm.attributesOfItem(atPath: curURL.path)[.size] as? Int) ?? 0
                if size > 0 {
                    try? fm.removeItem(at: prevURL)
                    try? fm.moveItem(at: curURL, to: prevURL)
                } else {
                    try? fm.removeItem(at: curURL)
                }
            }
            if let crashURL, fm.fileExists(atPath: crashURL.path) {
                if let data = try? Data(contentsOf: crashURL),
                   let decoded = try? DiagJSONCodec.decode(DiagCrashRecord.self, from: data) {
                    crashRecord = decoded
                }
                try? fm.removeItem(at: crashURL)
            }
            if let prevURL {
                prevTail = Self.readJSONLTail(from: prevURL, limit: 40)
            }
            let isUnclean = wasActive || crashRecord != nil
            guard !prevTail.isEmpty || isUnclean else { return }
            let capturedCrash = crashRecord
            let capturedTail = prevTail
            Task { @MainActor [weak self] in
                guard let self else { return }
                for var entry in capturedTail {
                    var f = entry.fields ?? [:]
                    f["prevSession"] = "true"
                    entry.fields = f
                    self.appendToMemory(entry, enqueuePending: isUnclean)
                }
                guard isUnclean else { return }
                if let crash = capturedCrash {
                    var fields: [String: String] = ["kind": "ns_exception", "name": crash.name]
                    if !crash.reason.isEmpty { fields["reason"] = String(crash.reason.prefix(240)) }
                    if !crash.stack.isEmpty { fields["topFrames"] = String(crash.stack.prefix(8).joined(separator: " | ").prefix(480)) }
                    let msg = crash.reason.isEmpty ? "Uncaught exception: \(crash.name)" : "Uncaught exception: \(crash.name) — \(crash.reason)"
                    self.log("error", category: "crash", msg, fields: fields)
                } else {
                    self.log("error", category: "crash", "Previous session did not exit cleanly (crash or jetsam)", fields: ["kind": "unclean_exit", "prevEntries": "\(capturedTail.count)"])
                }
            }
        }
    }

    public func markActive() {
        if !sessionStarted { startSession(); return }
        UserDefaults.standard.set(true, forKey: sessionActiveKey)
    }

    public func markCleanBackground() {
        UserDefaults.standard.set(false, forKey: sessionActiveKey)
    }

    public func markCleanExit() {
        UserDefaults.standard.set(false, forKey: sessionActiveKey)
        diskQueue.sync {}
    }

    private func installExceptionHandler() {
        guard !exceptionHandlerInstalled else { return }
        exceptionHandlerInstalled = true
        diagCrashFileURL = crashFileURL
        diagPreviousExceptionHandler = NSGetUncaughtExceptionHandler()
        NSSetUncaughtExceptionHandler(diagUncaughtExceptionHandler)
    }

    private func registerMetricKit() {
        #if canImport(MetricKit)
        if #available(iOS 14.0, macOS 12.0, *) {
            guard metricKitSubscriber == nil else { return }
            let sub = DiagMetricKitSubscriber()
            metricKitSubscriber = sub
            MXMetricManager.shared.add(sub)
        }
        #endif
    }

    public func recordColdStartIfNeeded(stage: String) {
        guard !coldStartRecorded else { return }
        coldStartRecorded = true
        let ms = max(0, Int((Date().timeIntervalSince1970 - Self.processStartUnixTime) * 1000))
        let level = ms >= 2000 ? "warn" : "info"
        log(level, category: "perf", "app_cold_start (\(ms)ms)", fields: [
            "coldStartMs": "\(ms)",
            "stage": stage
        ])
    }

    public static func currentPhysFootprintBytes() -> UInt64 {
        var info = task_vm_info_data_t()
        var count = mach_msg_type_number_t(MemoryLayout<task_vm_info_data_t>.stride / MemoryLayout<natural_t>.stride)
        let kr: kern_return_t = withUnsafeMutablePointer(to: &info) { ptr in
            ptr.withMemoryRebound(to: integer_t.self, capacity: Int(count)) { intPtr in
                task_info(mach_task_self_, task_flavor_t(TASK_VM_INFO), intPtr, &count)
            }
        }
        guard kr == KERN_SUCCESS else { return 0 }
        return info.phys_footprint
    }

    public func recordMemoryWarning(reason: String = "didReceiveMemoryWarning") {
        let footprintBytes = Self.currentPhysFootprintBytes()
        let footprintMB = Double(footprintBytes) / (1024.0 * 1024.0)
        var fields: [String: String] = [
            "reason": reason,
            "physFootprintBytes": "\(footprintBytes)",
            "physFootprintMB": String(format: "%.1f", footprintMB)
        ]
        #if os(iOS)
        let availBytes = UInt64(os_proc_available_memory())
        let availMB = Double(availBytes) / (1024.0 * 1024.0)
        fields["availableBytes"] = "\(availBytes)"
        fields["availableMB"] = String(format: "%.1f", availMB)
        let msg = String(format: "Memory warning (%@): physFootprint=%.1fMB available=%.1fMB", reason, footprintMB, availMB)
        #else
        let msg = String(format: "Memory warning (%@): physFootprint=%.1fMB", reason, footprintMB)
        #endif
        log("warn", category: "memory", msg, fields: fields)
    }

    public func attach(transport: any DiagLogTransport) {
        self.transport = transport
        self.consecutiveFlushFailures = 0
        if pendingCount > 0 {
            scheduleFlush(delayMs: 800)
        }
    }

    public func log(_ level: String, category: String, _ message: String, fields: [String: String] = [:]) {
        let cleanMsg = message.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !cleanMsg.isEmpty else { return }
        localSeq += 1
        let lvl = level.lowercased()
        let cat = category.lowercased()
        let entry = DiagLogEntry(
            seq: localSeq,
            ts: Int64(Date().timeIntervalSince1970 * 1000),
            level: lvl,
            source: source,
            sourceId: sourceId,
            sourceName: sourceName,
            category: cat,
            message: String(cleanMsg.prefix(600)),
            fields: fields.isEmpty ? nil : fields
        )
        appendToMemory(entry, enqueuePending: true)
        persistEntry(entry)
        mirrorToOSLog(entry)
        let urgent = (lvl == "error" || lvl == "warn")
        scheduleFlush(delayMs: urgent ? 1_000 : 4_000)
    }

    public func clearLocal() {
        ring.removeAll()
        ringHead = 0
        pending.removeAll()
        pendingHead = 0
        if let url = currentLogURL {
            let writer = diskWriter
            diskQueue.async {
                writer.removeFile(at: url)
            }
        }
    }

    private var ringCount: Int { ring.count - ringHead }
    private var pendingCount: Int { pending.count - pendingHead }

    public func localEntries(
        source: String = "",
        category: String = "",
        level: String = "",
        query: String = "",
        limit: Int = 250
    ) -> [DiagLogEntry] {
        let srcFilter = source.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let catFilter = category.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let lvlFilter = level.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let q = query.trimmingCharacters(in: .whitespacesAndNewlines)
        let checkSrc = !srcFilter.isEmpty && srcFilter != "all"
        let checkCat = !catFilter.isEmpty && catFilter != "all"
        let checkLvl = !lvlFilter.isEmpty && lvlFilter != "all"
        let checkQ = !q.isEmpty

        let clampedLimit = max(1, min(1000, limit))
        var out: [DiagLogEntry] = []
        out.reserveCapacity(min(clampedLimit, ringCount))

        // Scan backwards so we stop as soon as we collect `clampedLimit` newest matches.
        var idx = ring.count - 1
        while idx >= ringHead && out.count < clampedLimit {
            let e = ring[idx]
            idx -= 1
            if checkSrc && e.source.lowercased() != srcFilter { continue }
            if checkCat && e.category != catFilter && e.category.lowercased() != catFilter { continue }
            if checkLvl && e.level != lvlFilter && e.level.lowercased() != lvlFilter { continue }
            if checkQ {
                var matched = e.message.range(of: q, options: .caseInsensitive) != nil
                    || e.category.range(of: q, options: .caseInsensitive) != nil
                if !matched, let fields = e.fields {
                    for (k, v) in fields {
                        if k.range(of: q, options: .caseInsensitive) != nil
                            || v.range(of: q, options: .caseInsensitive) != nil {
                            matched = true
                            break
                        }
                    }
                }
                if !matched { continue }
            }
            out.append(e)
        }
        out.reverse()
        return out
    }

    private func appendToMemory(_ entry: DiagLogEntry, enqueuePending: Bool) {
        ring.append(entry)
        if ringCount > maxRingCount {
            ringHead += ringCount - maxRingCount
            if ringHead >= maxRingCount {
                ring.removeFirst(ringHead)
                ringHead = 0
            }
        }
        if enqueuePending {
            pending.append(entry)
            if pendingCount > maxPendingCount {
                pendingHead += pendingCount - maxPendingCount
                if pendingHead >= maxPendingCount {
                    pending.removeFirst(pendingHead)
                    pendingHead = 0
                }
            }
        }
    }

    private func mirrorToOSLog(_ entry: DiagLogEntry) {
        let cat = entry.category
        let msg = entry.message
        switch entry.level {
        case "error": osLog.error("[\(cat, privacy: .public)] \(msg, privacy: .public)")
        case "warn": osLog.warning("[\(cat, privacy: .public)] \(msg, privacy: .public)")
        case "debug": osLog.debug("[\(cat, privacy: .public)] \(msg, privacy: .public)")
        default: osLog.info("[\(cat, privacy: .public)] \(msg, privacy: .public)")
        }
    }

    private func persistEntry(_ entry: DiagLogEntry) {
        guard let url = currentLogURL else { return }
        let maxBytes = maxDiskBytes
        let trimBytes = trimTargetBytes
        let writer = diskWriter
        diskQueue.async {
            writer.append(entry, to: url, maxBytes: maxBytes, trimBytes: trimBytes)
        }
    }

    private nonisolated static func readJSONLTail(from url: URL, limit: Int) -> [DiagLogEntry] {
        guard let data = try? Data(contentsOf: url), !data.isEmpty,
              let text = String(data: data, encoding: .utf8) else { return [] }
        let lines = text.split(separator: "\n", omittingEmptySubsequences: true)
        return DiagJSONCodec.withDecoder { decoder in
            var out: [DiagLogEntry] = []
            for line in lines.suffix(limit) {
                if let d = line.data(using: .utf8), let entry = try? decoder.decode(DiagLogEntry.self, from: d) {
                    out.append(entry)
                }
            }
            return out
        }
    }

    @discardableResult
    public func flushNow(includeRecentIfEmpty: Bool = false, fromScheduledTimer: Bool = false) async -> Int {
        guard let transport, transport.canUploadDiagLogs else { return 0 }
        guard !flushing else { return 0 }
        if !fromScheduledTimer {
            flushTask?.cancel()
            flushTask = nil
        }
        let fromPending = pendingCount > 0
        let uploadedCount: Int
        let batch: [DiagLogEntry]
        if fromPending {
            uploadedCount = min(pendingCount, 80)
            batch = Array(pending[pendingHead..<(pendingHead + uploadedCount)])
        } else if includeRecentIfEmpty {
            uploadedCount = 0
            let take = min(ringCount, 60)
            batch = Array(ring[(ring.count - take)..<ring.count])
        } else {
            return 0
        }
        guard !batch.isEmpty else { return 0 }
        flushing = true
        defer { flushing = false }
        do {
            let accepted = try await transport.uploadDebugLogs(
                source: source,
                sourceId: sourceId,
                sourceName: sourceName,
                entries: batch
            )
            consecutiveFlushFailures = 0
            if fromPending && uploadedCount > 0 {
                let toRemove = min(uploadedCount, pendingCount)
                pendingHead += toRemove
                if pendingHead == pending.count {
                    pending.removeAll(keepingCapacity: true)
                    pendingHead = 0
                } else if pendingHead >= maxPendingCount {
                    pending.removeFirst(pendingHead)
                    pendingHead = 0
                }
            }
            if pendingCount > 0 {
                scheduleFlush(delayMs: 600)
            }
            return accepted
        } catch {
            consecutiveFlushFailures += 1
            if pendingCount > 0, let transport = self.transport, transport.canUploadDiagLogs {
                let shift = min(consecutiveFlushFailures - 1, 3)
                let backoffMs = min(UInt64(60_000), UInt64(5_000) * (UInt64(1) << shift))
                scheduleFlush(delayMs: backoffMs)
            }
            return 0
        }
    }

    private func scheduleFlush(delayMs: UInt64) {
        guard let transport, transport.canUploadDiagLogs else { return }
        if flushTask != nil && delayMs > 1_500 { return }
        flushTask?.cancel()
        flushTask = Task { [weak self] in
            try? await Task.sleep(nanoseconds: delayMs * 1_000_000)
            guard let self, !Task.isCancelled else { return }
            self.flushTask = nil
            _ = await self.flushNow(includeRecentIfEmpty: false, fromScheduledTimer: true)
        }
    }
}
