import Foundation

extension ClientDiagnosticsLogger {
    func attach(hub: HubStore) {
        attach(transport: hub)
    }
}

extension HubStore: DiagLogTransport {
    var canUploadDiagLogs: Bool { isConnected && supports("debug.logs") }

    func fetchDebugLogs(source: String = "", level: String = "", query: String = "", limit: Int = 250, peerId: String? = nil) async throws -> DiagLogsResponse {
        var items: [URLQueryItem] = [
            URLQueryItem(name: "limit", value: String(max(1, min(1000, limit)))),
        ]
        if let peer = peerId?.trimmingCharacters(in: .whitespacesAndNewlines), !peer.isEmpty {
            items.append(URLQueryItem(name: "peerId", value: peer))
        } else {
            items.append(URLQueryItem(name: "scope", value: "mesh"))
        }
        if !source.isEmpty && source != "all" { items.append(URLQueryItem(name: "source", value: source)) }
        if !level.isEmpty && level != "all" { items.append(URLQueryItem(name: "level", value: level)) }
        if !query.isEmpty { items.append(URLQueryItem(name: "q", value: query)) }
        var comps = URLComponents()
        comps.path = "/api/debug/logs"
        comps.queryItems = items
        let path = comps.string ?? "/api/debug/logs"
        return try await callAPI(path, method: "GET", timeout: 15, as: DiagLogsResponse.self)
    }

    func uploadDebugLogs(source: String, sourceId: String, sourceName: String, entries: [DiagLogEntry]) async throws -> Int {
        let encodedEntries: [[String: Any]] = entries.map { e in
            var obj: [String: Any] = ["ts": e.ts, "level": e.level, "source": e.source, "category": e.category, "message": e.message]
            if let sid = e.sourceId, !sid.isEmpty { obj["sourceId"] = sid }
            if let sname = e.sourceName, !sname.isEmpty { obj["sourceName"] = sname }
            if let f = e.fields, !f.isEmpty { obj["fields"] = f }
            return obj
        }
        let body: [String: Any] = ["source": source, "sourceId": sourceId, "sourceName": sourceName, "entries": encodedEntries]
        let resp = try await callAPI("/api/debug/logs", method: "POST", body: body, timeout: 10, as: DiagLogsUploadResponse.self)
        return resp.accepted ?? entries.count
    }

    func clearDebugLogs(peerId: String? = nil) async throws {
        struct OKResp: Codable { var ok: Bool? }
        let suffix: String
        if let peer = peerId?.trimmingCharacters(in: .whitespacesAndNewlines), !peer.isEmpty {
            suffix = "?peerId=\(enc(peer))"
        } else {
            suffix = "?scope=mesh"
        }
        _ = try await callAPI("/api/debug/logs\(suffix)", method: "DELETE", timeout: 10, as: OKResp.self)
    }
}
