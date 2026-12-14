import Foundation

struct DiagLogEntry: Codable, Identifiable, Hashable, Sendable {
    var seq: UInt64
    var ts: Int64
    var level: String
    var source: String
    var sourceId: String?
    var sourceName: String?
    var category: String
    var message: String
    var fields: [String: String]?

    var id: String {
        "\(seq)-\(ts)-\(category)-\(message.prefix(24))"
    }
}

struct DiagLogSourceSummary: Codable, Identifiable, Hashable, Sendable {
    var source: String
    var sourceId: String?
    var sourceName: String?
    var count: Int
    var lastTs: Int64
    var errorCount: Int?

    var id: String {
        "\(source)|\(sourceId ?? "")"
    }
}

struct DiagLogsResponse: Codable, Sendable {
    var entries: [DiagLogEntry]
    var latestSeq: UInt64
    var sources: [DiagLogSourceSummary]
    var total: Int?
    var enabled: Bool?
}

struct DiagLogsUploadResponse: Codable, Sendable {
    var accepted: Int?
    var latestSeq: UInt64?
}

@MainActor
final class ClientDiagnosticsLogger {
    static let shared = ClientDiagnosticsLogger()

    private let maxRingCount = 500
    private let maxPendingCount = 200
    private let deviceIDKey = "pebble.diag.device_id"

    private var ring: [DiagLogEntry] = []
    private var pending: [DiagLogEntry] = []
    private var localSeq: UInt64 = 0
    private weak var hub: HubStore?
    private var flushTask: Task<Void, Never>?
    private var flushing = false

    let source: String
    let sourceId: String
    let sourceName: String

    private init() {
        self.source = platformDiagSource
        self.sourceName = platformDiagDeviceName
        if let saved = UserDefaults.standard.string(forKey: deviceIDKey), !saved.isEmpty {
            self.sourceId = saved
        } else {
            let fresh = "\(platformDiagSource)-\(UUID().uuidString.prefix(8).lowercased())"
            UserDefaults.standard.set(fresh, forKey: deviceIDKey)
            self.sourceId = fresh
        }
    }

    func attach(hub: HubStore) {
        self.hub = hub
        if !pending.isEmpty {
            scheduleFlush(delayMs: 800)
        }
    }

    func log(_ level: String, category: String, _ message: String, fields: [String: String] = [:]) {
        let cleanMsg = message.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !cleanMsg.isEmpty else { return }
        localSeq += 1
        let entry = DiagLogEntry(
            seq: localSeq,
            ts: Int64(Date().timeIntervalSince1970 * 1000),
            level: level.lowercased(),
            source: source,
            sourceId: sourceId,
            sourceName: sourceName,
            category: category.lowercased(),
            message: String(cleanMsg.prefix(600)),
            fields: fields.isEmpty ? nil : fields
        )
        ring.append(entry)
        if ring.count > maxRingCount {
            ring.removeFirst(ring.count - maxRingCount)
        }
        pending.append(entry)
        if pending.count > maxPendingCount {
            pending.removeFirst(pending.count - maxPendingCount)
        }
        let urgent = (entry.level == "error" || entry.level == "warn")
        scheduleFlush(delayMs: urgent ? 1_000 : 4_000)
    }

    @discardableResult
    func flushNow(includeRecentIfEmpty: Bool = false) async -> Int {
        guard let hub, hub.isConnected, hub.supports("debug.logs") else { return 0 }
        guard !flushing else { return 0 }
        flushTask?.cancel()
        flushTask = nil

        var batch = pending
        let fromPending = !batch.isEmpty
        if batch.isEmpty && includeRecentIfEmpty {
            batch = Array(ring.suffix(60))
        }
        guard !batch.isEmpty else { return 0 }
        if batch.count > 80 {
            batch = Array(batch.suffix(80))
        }
        if fromPending {
            pending.removeAll(keepingCapacity: true)
        }
        flushing = true
        defer { flushing = false }

        do {
            let accepted = try await hub.uploadDebugLogs(
                source: source,
                sourceId: sourceId,
                sourceName: sourceName,
                entries: batch
            )
            return accepted
        } catch {
            if fromPending {
                pending = (batch + pending).suffix(maxPendingCount)
            }
            return 0
        }
    }

    private func scheduleFlush(delayMs: UInt64) {
        guard let hub, hub.isConnected, hub.supports("debug.logs") else { return }
        if flushTask != nil && delayMs > 1_500 {
            return
        }
        flushTask?.cancel()
        flushTask = Task { [weak self] in
            try? await Task.sleep(nanoseconds: delayMs * 1_000_000)
            guard let self, !Task.isCancelled else { return }
            _ = await self.flushNow(includeRecentIfEmpty: false)
        }
    }
}

extension HubStore {
    func fetchDebugLogs(
        source: String = "",
        level: String = "",
        query: String = "",
        limit: Int = 250
    ) async throws -> DiagLogsResponse {
        var items: [URLQueryItem] = [
            URLQueryItem(name: "limit", value: String(max(1, min(1000, limit)))),
        ]
        if !source.isEmpty && source != "all" {
            items.append(URLQueryItem(name: "source", value: source))
        }
        if !level.isEmpty && level != "all" {
            items.append(URLQueryItem(name: "level", value: level))
        }
        if !query.isEmpty {
            items.append(URLQueryItem(name: "q", value: query))
        }
        var comps = URLComponents()
        comps.path = "/api/debug/logs"
        comps.queryItems = items
        let path = comps.string ?? "/api/debug/logs"
        return try await callAPI(path, method: "GET", timeout: 15, as: DiagLogsResponse.self)
    }

    func uploadDebugLogs(
        source: String,
        sourceId: String,
        sourceName: String,
        entries: [DiagLogEntry]
    ) async throws -> Int {
        let encodedEntries: [[String: Any]] = entries.map { e in
            var obj: [String: Any] = [
                "ts": e.ts,
                "level": e.level,
                "source": e.source,
                "category": e.category,
                "message": e.message,
            ]
            if let sid = e.sourceId, !sid.isEmpty { obj["sourceId"] = sid }
            if let sname = e.sourceName, !sname.isEmpty { obj["sourceName"] = sname }
            if let f = e.fields, !f.isEmpty { obj["fields"] = f }
            return obj
        }
        let body: [String: Any] = [
            "source": source,
            "sourceId": sourceId,
            "sourceName": sourceName,
            "entries": encodedEntries,
        ]
        let resp = try await callAPI("/api/debug/logs", method: "POST", body: body, timeout: 10, as: DiagLogsUploadResponse.self)
        return resp.accepted ?? entries.count
    }

    func clearDebugLogs() async throws {
        struct OKResp: Codable { var ok: Bool? }
        _ = try await callAPI("/api/debug/logs", method: "DELETE", timeout: 10, as: OKResp.self)
    }
}
