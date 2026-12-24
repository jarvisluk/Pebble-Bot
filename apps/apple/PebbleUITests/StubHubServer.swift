import Foundation
import Network

/// Lightweight loopback HTTP/SSE stub server embedded directly inside PebbleUITests.
/// Runs on an ephemeral `127.0.0.1` port (never 3789) so XCUITest runs are 100% self-contained
/// and deterministic with zero external hub daemon or API keys required.
final class StubHubServer: @unchecked Sendable {
    struct Scenario: Sendable {
        var botId: String = "ui-test-bot"
        var botName: String = "Forge"
        var messageCount: Int = 12
        var includeLiveTurn: Bool = true
        var liveThinkingText: String = "Initial performance testing missed cross-platform validation vectors, verifying layout settling after keyboard dismissal..."
        var tailUserText: String = "Final user prompt right above the live turn card for keyboard dismissal geometry checks."
    }

    let token: String = "uitest_stub_token"
    private let queue = DispatchQueue(label: "ai.pebble.uitests.stub-hub")
    private var listener: NWListener?
    private var sseConnections: [NWConnection] = []
    private var scenario: Scenario
    private var postedMessages: [[String: Any]] = []
    private var liveStartedAtOverrideMs: Int64? = nil
    private(set) var port: UInt16 = 0

    var baseURL: String { "http://127.0.0.1:\(port)" }

    init(scenario: Scenario = Scenario()) {
        self.scenario = scenario
    }

    func start() throws {
        let params = NWParameters.tcp
        params.requiredLocalEndpoint = NWEndpoint.hostPort(host: .ipv4(.loopback), port: .any)
        let listener = try NWListener(using: params)
        self.listener = listener

        let readySem = DispatchSemaphore(value: 0)
        var startError: Error?

        listener.stateUpdateHandler = { [weak self] state in
            switch state {
            case .ready:
                if let p = listener.port?.rawValue {
                    self?.port = p
                }
                readySem.signal()
            case let .failed(err):
                startError = err
                readySem.signal()
            default:
                break
            }
        }

        listener.newConnectionHandler = { [weak self] conn in
            self?.handleConnection(conn)
        }

        listener.start(queue: queue)
        let waited = readySem.wait(timeout: .now() + 10)
        if waited == .timedOut {
            throw NSError(domain: "StubHubServer", code: 1, userInfo: [NSLocalizedDescriptionKey: "Timed out starting loopback stub server"])
        }
        if let err = startError {
            throw err
        }
        guard port > 0 && port != 3789 else {
            throw NSError(domain: "StubHubServer", code: 2, userInfo: [NSLocalizedDescriptionKey: "Invalid stub server port \(port)"])
        }
    }

    func stop() {
        queue.sync {
            for conn in sseConnections {
                conn.cancel()
            }
            sseConnections.removeAll()
            listener?.cancel()
            listener = nil
        }
    }

    deinit {
        stop()
    }

    private func handleConnection(_ conn: NWConnection) {
        conn.start(queue: queue)
        readRequest(conn: conn, buffer: Data())
    }

    private func readRequest(conn: NWConnection, buffer: Data) {
        conn.receive(minimumIncompleteLength: 1, maximumLength: 65536) { [weak self] data, _, isComplete, error in
            guard let self else { return }
            if error != nil {
                conn.cancel()
                return
            }
            var next = buffer
            if let data {
                next.append(data)
            }
            if let headerEnd = next.range(of: Data("\r\n\r\n".utf8)) {
                let headerData = next[..<headerEnd.lowerBound]
                let bodyStart = headerEnd.upperBound
                let headerStr = String(data: headerData, encoding: .utf8) ?? ""
                let contentLength = self.parseContentLength(headerStr)
                let receivedBodyCount = next.count - bodyStart
                if receivedBodyCount >= contentLength || isComplete {
                    let bodyData = next[bodyStart..<min(next.count, bodyStart + contentLength)]
                    self.route(conn: conn, headerStr: headerStr, body: Data(bodyData))
                    return
                }
            }
            if isComplete {
                conn.cancel()
                return
            }
            self.readRequest(conn: conn, buffer: next)
        }
    }

    private func parseContentLength(_ header: String) -> Int {
        for line in header.split(separator: "\r\n") {
            let parts = line.split(separator: ":", maxSplits: 1)
            if parts.count == 2 && parts[0].trimmingCharacters(in: .whitespaces).lowercased() == "content-length" {
                return Int(parts[1].trimmingCharacters(in: .whitespaces)) ?? 0
            }
        }
        return 0
    }

    private func route(conn: NWConnection, headerStr: String, body: Data) {
        let firstLine = headerStr.split(separator: "\r\n").first.map(String.init) ?? ""
        let parts = firstLine.split(separator: " ")
        let method = parts.count > 0 ? String(parts[0]) : "GET"
        let rawTarget = parts.count > 1 ? String(parts[1]) : "/"
        let path = rawTarget.split(separator: "?", maxSplits: 1).first.map(String.init) ?? "/"

        if path == "/healthz" {
            sendJSON(conn: conn, object: ["ok": true])
            return
        }

        if path == "/api/events" {
            let sseHeader = "HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\nCache-Control: no-cache\r\nConnection: keep-alive\r\n\r\n: connected\n\n"
            sseConnections.append(conn)
            conn.send(content: Data(sseHeader.utf8), completion: .contentProcessed { _ in })
            return
        }

        if path == "/api/bootstrap" {
            let bot = makeBotDict()
            let msgs = makeMessages()
            let resp: [String: Any] = [
                "bots": [bot],
                "botPreviewsIncluded": true,
                "activeBotId": scenario.botId,
                "activeMessages": msgs,
                "activeMessagesEtag": "\"stub-etag-\(msgs.count)\"",
                "settings": [
                    "defaultHarness": "agy",
                    "defaultModel": "gemini-4-neon-medium",
                ],
                "server": [
                    "protocolVersion": 2,
                    "minClientProtocol": 1,
                    "version": "0.3.54-uitest",
                    "hostId": "stub-hub",
                    "capabilities": ["stage.terminal"],
                ],
                "nodes": [],
                "takeovers": [],
                "questions": [],
                "secrets": [],
                "approvals": [],
                "tasksByBot": [scenario.botId: []],
                "ripplesByBot": [scenario.botId: []],
            ]
            sendJSON(conn: conn, object: resp)
            return
        }

        if path == "/api/bots" {
            sendJSON(conn: conn, object: ["bots": [makeBotDict()]])
            return
        }

        if path == "/api/bots/\(scenario.botId)/messages" {
            let msgs = makeMessages()
            sendJSON(conn: conn, object: ["messages": msgs], extraHeaders: ["ETag": "\"stub-etag-\(msgs.count)\""])
            return
        }

        if method == "POST" && path == "/api/bots/\(scenario.botId)/message" {
            var text = "Sent message"
            if let obj = try? JSONSerialization.jsonObject(with: body) as? [String: Any],
               let msg = obj["message"] as? String, !msg.isEmpty {
                text = msg
            }
            let msgId = "msg-posted-\(postedMessages.count + 1)"
            let nowDate = Date()
            let createdAt = ISO8601DateFormatter().string(from: nowDate)
            let newMsg: [String: Any] = [
                "id": msgId,
                "botId": scenario.botId,
                "sessionId": "sess-ui-1",
                "turn": scenario.messageCount + postedMessages.count + 1,
                "role": "user",
                "text": text,
                "createdAt": createdAt,
            ]
            postedMessages.append(newMsg)
            broadcastSSE(event: "message", payload: newMsg)
            // Also simulate bot immediately entering live thinking state AFTER the user message
            scenario.includeLiveTurn = true
            liveStartedAtOverrideMs = Int64(nowDate.timeIntervalSince1970 * 1000.0) + 500
            broadcastSSE(event: "bot_status", payload: makeBotDict())
            sendJSON(conn: conn, object: ["ok": true, "message": newMsg])
            return
        }

        if path == "/api/bots/\(scenario.botId)/commands" {
            sendJSON(conn: conn, object: ["commands": []])
            return
        }
        if path == "/api/bots/\(scenario.botId)/tasks" {
            sendJSON(conn: conn, object: ["tasks": []])
            return
        }
        if path == "/api/bots/\(scenario.botId)/ripples" {
            sendJSON(conn: conn, object: ["ripples": []])
            return
        }
        if path == "/api/wakeups" {
            sendJSON(conn: conn, object: ["wakeups": []])
            return
        }
        if path == "/api/terminals/targets" {
            sendJSON(conn: conn, object: ["targets": []])
            return
        }
        if path == "/api/models" || path.hasPrefix("/api/models/") {
            sendJSON(conn: conn, object: ["models": ["gemini-4-neon-medium"]])
            return
        }

        sendJSON(conn: conn, object: ["ok": true])
    }

    private func makeBotDict() -> [String: Any] {
        var bot: [String: Any] = [
            "id": scenario.botId,
            "name": scenario.botName,
            "tag": "Code",
            "description": "UI test bot for keyboard dismissal verification",
            "avatar": "pebble-1",
            "color": "#5b8def",
            "harness": "agy",
            "model": "gemini-4-neon-medium",
            "permissionMode": "auto",
            "busy": scenario.includeLiveTurn,
            "compacting": false,
            "queued": 0,
        ]
        if scenario.includeLiveTurn {
            let startedMs = liveStartedAtOverrideMs ?? Int64((Date().timeIntervalSince1970 - 5.5) * 1000.0)
            bot["liveTurn"] = [
                "turnId": "live-ui-turn-1",
                "sessionId": "sess-ui-1",
                "turn": scenario.messageCount + postedMessages.count + 1,
                "startedAt": startedMs,
                "segmentSeq": 1,
                "interimKind": "thought",
                "interimText": scenario.liveThinkingText,
                "interimOrder": 1,
            ]
        }
        return bot
    }

    private func makeMessages() -> [[String: Any]] {
        let baseEpoch = Date().timeIntervalSince1970 - Double(max(scenario.messageCount, 2) * 40)
        let iso = ISO8601DateFormatter()
        var out: [[String: Any]] = []
        let count = max(scenario.messageCount, 2)
        for idx in 0..<count {
            let isLast = (idx == count - 1)
            let isUser = isLast ? true : (idx % 2 == 0)
            let ts = iso.string(from: Date(timeIntervalSince1970: baseEpoch + Double(idx * 30)))
            let text: String
            if isLast {
                text = scenario.tailUserText
            } else if isUser {
                text = "History user turn \(idx + 1): checking scroll anchor and layout geometry across viewport transitions."
            } else {
                text = "History assistant turn \(idx + 1): verified multi-line response body with enough vertical height to fill the viewport cleanly and confirm top-to-bottom scrolling stays anchored."
            }
            var item: [String: Any] = [
                "id": "msg-hist-\(idx + 1)",
                "botId": scenario.botId,
                "sessionId": "sess-ui-1",
                "turn": (idx / 2) + 1,
                "role": isUser ? "user" : "assistant",
                "text": text,
                "createdAt": ts,
            ]
            if isLast && scenario.includeLiveTurn {
                item["botReadAt"] = ts
            }
            out.append(item)
        }
        out.append(contentsOf: postedMessages)
        return out
    }

    private func broadcastSSE(event: String, payload: [String: Any]) {
        guard let jsonData = try? JSONSerialization.data(withJSONObject: ["seq": 100 + postedMessages.count, "payload": payload]),
              let jsonStr = String(data: jsonData, encoding: .utf8) else { return }
        let frame = "event: \(event)\ndata: \(jsonStr)\n\n"
        let bytes = Data(frame.utf8)
        for conn in sseConnections {
            conn.send(content: bytes, completion: .contentProcessed { _ in })
        }
    }

    private func sendJSON(conn: NWConnection, object: Any, status: String = "200 OK", extraHeaders: [String: String] = [:]) {
        let data = (try? JSONSerialization.data(withJSONObject: object)) ?? Data("{}".utf8)
        var header = "HTTP/1.1 \(status)\r\nContent-Type: application/json\r\nContent-Length: \(data.count)\r\nConnection: close\r\n"
        for (k, v) in extraHeaders {
            header += "\(k): \(v)\r\n"
        }
        header += "\r\n"
        var payload = Data(header.utf8)
        payload.append(data)
        conn.send(content: payload, completion: .contentProcessed { _ in
            conn.cancel()
        })
    }
}
