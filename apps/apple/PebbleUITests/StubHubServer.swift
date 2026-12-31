import Foundation
import Network

/// Lightweight loopback HTTP/SSE stub server embedded directly inside PebbleUITests.
/// Runs on an ephemeral `127.0.0.1` port (never 3789) so XCUITest runs are 100% self-contained
/// and deterministic with zero external hub daemon or API keys required.
final class StubHubServer: @unchecked Sendable {
    struct ExtraBot: Sendable {
        var botId: String
        var botName: String
        var color: String = "#10b981"
        var messageCount: Int = 24
        var richMarkdown: Bool = true
    }

    struct CollabMessageSpec: Sendable {
        var id: String
        var role: String
        var from: String
        var to: String
        var text: String
        var durationMs: Int? = nil
        var costUsd: Double? = nil
    }

    struct Scenario: Sendable {
        var botId: String = "ui-test-bot"
        var botName: String = "Forge"
        var messageCount: Int = 12
        var includeLiveTurn: Bool = true
        var liveThinkingText: String = "Initial performance testing missed cross-platform validation vectors, verifying layout settling after keyboard dismissal..."
        var richMarkdown: Bool = false
        var includeImageMessage: Bool = false
        var imageName: String = "perf-chart.png"
        var tailUserText: String = "Final user prompt right above the live turn card for keyboard dismissal geometry checks."
        var tailAssistantText: String? = nil
        var tailCollabMessages: [CollabMessageSpec] = []
        var extraBots: [ExtraBot] = []
    }

    let token: String = "uitest_stub_token"
    private let queue = DispatchQueue(label: "ai.pebble.uitests.stub-hub")
    private var listener: NWListener?
    private var sseConnections: [NWConnection] = []
    private var scenario: Scenario
    private var postedMessagesByBot: [String: [[String: Any]]] = [:]
    private var tasksByBot: [String: [[String: Any]]] = [:]
    private var ripplesByBot: [String: [[String: Any]]] = [:]
    private var liveStartedAtOverrideMs: Int64? = nil
    private var sseSeq: Int = 100
    private(set) var port: UInt16 = 0

    var baseURL: String { "http://127.0.0.1:\(port)" }

    /// Valid 16x16 solid accent PNG encoded in base64 for deterministic image bubble + lightbox tests.
    private static let samplePNGData: Data = {
        // Minimal valid 8x8 RGBA PNG
        let b64 = "iVBORw0KGgoAAAANSUhEUgAAAAgAAAAICAYAAADED76LAAAALElEQVR4nGP8z8DwnwEPYMQnRjQAi2L8JkwjK2BS/H/+/38G/P5HE2PEJwYAZoMNB/5G9gAAAAAASUVORK5CYII="
        return Data(base64Encoded: b64) ?? Data()
    }()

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

    // MARK: - Live SSE Scenario Injection (Callable During Perf Windows)

    /// Emits sub-agent task cards appearing in the thread, followed by rapid tool/progress updates
    /// and a ripple group card, simulating real multi-agent execution bursts.
    func injectSubAgentBurst(
        botId: String? = nil,
        taskCount: Int = 3,
        progressTicks: Int = 18,
        tickIntervalMs: Int = 35
    ) {
        let targetBot = botId ?? scenario.botId
        let iso = ISO8601DateFormatter()
        let tools = ["read_file", "grep_search", "run_command", "edit_file", "go_test", "xcodebuild"]

        for i in 0..<max(1, taskCount) {
            let taskId = "tsk_perf_\(i + 1)"
            let alias = ["architect", "profiler", "verifier"][i % 3]
            let nowStr = iso.string(from: Date())
            let taskDict: [String: Any] = [
                "id": taskId,
                "botId": targetBot,
                "kind": "worker",
                "title": "Sub-agent \(alias) pass \(i + 1)",
                "prompt": "Audit animation frames and layout invalidations for pass \(i + 1)",
                "status": "running",
                "alias": alias,
                "harness": "agy",
                "model": "gemini-4-neon-medium",
                "createdAt": nowStr,
                "startedAt": nowStr,
            ]
            let stageMsg: [String: Any] = [
                "id": "msg-stage-task-\(i + 1)",
                "botId": targetBot,
                "sessionId": "sess-ui-1",
                "turn": scenario.messageCount + 10 + i,
                "role": "stage",
                "text": "",
                "stage": [
                    "id": "stage-\(taskId)",
                    "kind": "task",
                    "title": "@\(alias) pass \(i + 1)",
                    "subtitle": "running",
                    "taskId": taskId,
                    "createdAt": nowStr,
                ],
                "createdAt": nowStr,
            ]
            queue.sync {
                var list = tasksByBot[targetBot] ?? []
                list.append(taskDict)
                tasksByBot[targetBot] = list
                var msgs = postedMessagesByBot[targetBot] ?? []
                msgs.append(stageMsg)
                postedMessagesByBot[targetBot] = msgs
                broadcastSSELocked(event: "task_created", payload: taskDict)
                broadcastSSELocked(event: "message", payload: stageMsg)
            }
            Thread.sleep(forTimeInterval: 0.08)
        }

        // High-frequency tool + chunk progress updates across all active sub-agents
        for tick in 0..<max(1, progressTicks) {
            let taskIdx = tick % max(1, taskCount)
            let taskId = "tsk_perf_\(taskIdx + 1)"
            let tool = tools[tick % tools.count]
            let nowStr = iso.string(from: Date())
            queue.sync {
                broadcastSSELocked(event: "task_tool_use", payload: [
                    "taskId": taskId,
                    "botId": targetBot,
                    "tool": tool,
                    "tools": Array(tools.prefix((tick % tools.count) + 1)),
                    "seq": tick + 1,
                    "createdAt": nowStr,
                ])
                broadcastSSELocked(event: "task_chunk", payload: [
                    "taskId": taskId,
                    "chunk": "Step \(tick + 1): checking frame budget via `\(tool)`...\n",
                ])
                if tick == progressTicks / 2, var list = tasksByBot[targetBot], !list.isEmpty {
                    var updated = list[0]
                    updated["durationMs"] = Double((tick + 1) * tickIntervalMs)
                    list[0] = updated
                    tasksByBot[targetBot] = list
                    broadcastSSELocked(event: "task_updated", payload: updated)
                }
            }
            Thread.sleep(forTimeInterval: Double(tickIntervalMs) / 1000.0)
        }
    }

    /// Streams high-frequency SSE `turn_chunk` tokens (Markdown prose + code block + table)
    /// and commits the final assistant message to exercise live auto-scroll rendering.
    func injectHighFreqTokenStream(
        botId: String? = nil,
        chunkCount: Int = 55,
        intervalMs: Int = 25
    ) {
        let targetBot = botId ?? scenario.botId
        let turnId = "live-perf-stream-\(Int(Date().timeIntervalSince1970))"
        let startedMs = Int64(Date().timeIntervalSince1970 * 1000.0)
        let turnNum = scenario.messageCount + (postedMessagesByBot[targetBot]?.count ?? 0) + 1

        let tokenParts: [String] = [
            "### Frame Budget Analysis\n\n",
            "Measuring `CADisplayLink` vsync intervals across active chat streaming:\n\n",
            "1. **Main-thread layout**: verify SwiftUI diffing stays under `8ms` per token chunk.\n",
            "2. **Scroll anchoring**: auto-follow bottom without fighting inertial gesture state.\n",
            "3. **Markdown incremental parse**: keep fenced code and tables cached across frames.\n\n",
            "```swift\n",
            "struct FrameBudget {\n",
            "    let nominalMs: Double = 16.667\n",
            "    let hitchThresholdMs: Double = 25.0\n",
            "    func isHitch(_ dt: Double) -> Bool { dt > hitchThresholdMs }\n",
            "}\n",
            "```\n\n",
            "| Metric | Target | Observed |\n",
            "| --- | --- | --- |\n",
            "| Avg FPS | >= 55 | live |\n",
            "| P95 Frame | <= 22ms | live |\n",
            "| Hitch Ratio | <= 5ms/s | live |\n\n",
            "Streaming completion verified cleanly with zero blank handoff frames.\n",
        ]

        // Start busy liveTurn
        queue.sync {
            if targetBot == scenario.botId {
                scenario.includeLiveTurn = true
                liveStartedAtOverrideMs = startedMs
            }
            var bot = makeBotDict(botId: targetBot, forceBusy: true, startedAtMs: startedMs, turnId: turnId)
            bot["busy"] = true
            broadcastSSELocked(event: "bot_status", payload: bot)
        }

        var accumulated = ""
        for idx in 0..<max(1, chunkCount) {
            let delta: String
            if idx < tokenParts.count {
                delta = tokenParts[idx]
            } else {
                delta = "Token burst #\(idx + 1): measuring sustained layout throughput and scroll stability. "
            }
            accumulated += delta
            queue.sync {
                broadcastSSELocked(event: "turn_chunk", payload: [
                    "botId": targetBot,
                    "turnId": turnId,
                    "sessionId": "sess-ui-1",
                    "turn": turnNum,
                    "startedAt": startedMs,
                    "segmentSeq": 1,
                    "chunk": delta,
                ])
            }
            Thread.sleep(forTimeInterval: Double(intervalMs) / 1000.0)
        }

        // Commit final assistant message & return bot to idle
        let finalMsg: [String: Any] = [
            "id": "msg-stream-final-\(turnNum)",
            "botId": targetBot,
            "sessionId": "sess-ui-1",
            "turn": turnNum,
            "role": "assistant",
            "text": accumulated,
            "createdAt": ISO8601DateFormatter().string(from: Date()),
            "tools": ["read_file", "run_command"],
            "durationMs": Double(chunkCount * intervalMs),
        ]
        queue.sync {
            var msgs = postedMessagesByBot[targetBot] ?? []
            msgs.append(finalMsg)
            postedMessagesByBot[targetBot] = msgs
            if targetBot == scenario.botId {
                scenario.includeLiveTurn = false
            }
            broadcastSSELocked(event: "message", payload: finalMsg)
            let idleBot = makeBotDict(botId: targetBot, forceBusy: false)
            broadcastSSELocked(event: "bot_status", payload: idleBot)
        }
    }

    /// Injects a message containing an image attachment so the UI animates inserting it
    /// and exposes the thumbnail button for lightbox preview testing.
    func injectImageMessage(botId: String? = nil, text: String, imageName: String = "perf-chart.png") {
        let targetBot = botId ?? scenario.botId
        let turnNum = scenario.messageCount + (postedMessagesByBot[targetBot]?.count ?? 0) + 1
        let msg: [String: Any] = [
            "id": "msg-img-\(turnNum)",
            "botId": targetBot,
            "sessionId": "sess-ui-1",
            "turn": turnNum,
            "role": "assistant",
            "text": text,
            "media": [
                [
                    "id": "media-\(turnNum)",
                    "kind": "image",
                    "url": "/api/media/\(imageName)",
                    "mimeType": "image/png",
                    "name": imageName,
                    "alt": imageName,
                    "size": Self.samplePNGData.count,
                ],
            ],
            "createdAt": ISO8601DateFormatter().string(from: Date()),
        ]
        queue.sync {
            var msgs = postedMessagesByBot[targetBot] ?? []
            msgs.append(msg)
            postedMessagesByBot[targetBot] = msgs
            broadcastSSELocked(event: "message", payload: msg)
        }
    }

    // MARK: - HTTP Connection Handling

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
        let targetSplit = rawTarget.split(separator: "?", maxSplits: 1)
        let path = targetSplit.first.map(String.init) ?? "/"
        let query = targetSplit.count > 1 ? String(targetSplit[1]) : ""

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

        if path.hasPrefix("/api/media/") {
            sendBinary(conn: conn, data: Self.samplePNGData, contentType: "image/png")
            return
        }

        if path == "/api/bootstrap" {
            let allBots = makeAllBots()
            let msgs = makeMessages(for: scenario.botId)
            var tMap: [String: Any] = [scenario.botId: tasksByBot[scenario.botId] ?? []]
            var rMap: [String: Any] = [scenario.botId: ripplesByBot[scenario.botId] ?? []]
            for eb in scenario.extraBots {
                tMap[eb.botId] = tasksByBot[eb.botId] ?? []
                rMap[eb.botId] = ripplesByBot[eb.botId] ?? []
            }
            let resp: [String: Any] = [
                "bots": allBots,
                "botPreviewsIncluded": true,
                "activeBotId": scenario.botId,
                "activeMessages": msgs,
                "activeMessagesEtag": "\"stub-etag-\(scenario.botId)-\(msgs.count)\"",
                "settings": makeSettingsDict(),
                "server": [
                    "protocolVersion": 2,
                    "minClientProtocol": 1,
                    "version": "0.3.54-uitest",
                    "hostId": "stub-hub",
                    "capabilities": ["stage.terminal"],
                ],
                "nodes": [
                    [
                        "id": "local",
                        "name": "Stub Mac mini",
                        "os": "darwin",
                        "arch": "arm64",
                        "online": true,
                        "isSelf": true,
                    ],
                ],
                "takeovers": [],
                "questions": [],
                "secrets": [],
                "approvals": [],
                "tasksByBot": tMap,
                "ripplesByBot": rMap,
            ]
            sendJSON(conn: conn, object: resp)
            return
        }

        if path == "/api/settings" {
            sendJSON(conn: conn, object: makeSettingsDict())
            return
        }

        if path == "/api/bots" {
            sendJSON(conn: conn, object: ["bots": makeAllBots()])
            return
        }

        if path.hasPrefix("/api/bots/") {
            let remainder = String(path.dropFirst("/api/bots/".count))
            let comps = remainder.split(separator: "/").map(String.init)
            if comps.count == 2 {
                let reqBotId = comps[0]
                let sub = comps[1]
                if sub == "messages" {
                    let msgs = makeMessages(for: reqBotId)
                    sendJSON(conn: conn, object: ["messages": msgs], extraHeaders: ["ETag": "\"stub-etag-\(reqBotId)-\(msgs.count)\""])
                    return
                }
                if method == "POST" && sub == "message" {
                    var text = "Sent message"
                    if let obj = try? JSONSerialization.jsonObject(with: body) as? [String: Any],
                       let msg = obj["message"] as? String, !msg.isEmpty {
                        text = msg
                    }
                    let existingCount = postedMessagesByBot[reqBotId]?.count ?? 0
                    let msgId = "msg-posted-\(existingCount + 1)"
                    let nowDate = Date()
                    let createdAt = ISO8601DateFormatter().string(from: nowDate)
                    let newMsg: [String: Any] = [
                        "id": msgId,
                        "botId": reqBotId,
                        "sessionId": "sess-ui-1",
                        "turn": scenario.messageCount + existingCount + 1,
                        "role": "user",
                        "text": text,
                        "createdAt": createdAt,
                    ]
                    var posted = postedMessagesByBot[reqBotId] ?? []
                    posted.append(newMsg)
                    postedMessagesByBot[reqBotId] = posted
                    broadcastSSELocked(event: "message", payload: newMsg)
                    if reqBotId == scenario.botId {
                        scenario.includeLiveTurn = true
                        liveStartedAtOverrideMs = Int64(nowDate.timeIntervalSince1970 * 1000.0) + 500
                    }
                    broadcastSSELocked(event: "bot_status", payload: makeBotDict(botId: reqBotId))
                    sendJSON(conn: conn, object: ["ok": true, "message": newMsg])
                    return
                }
                if sub == "search" {
                    let msgs = makeMessages(for: reqBotId)
                    let qVal = query.split(separator: "&").first(where: { $0.hasPrefix("q=") }).map {
                        String($0.dropFirst(2)).removingPercentEncoding ?? ""
                    } ?? ""
                    let hits: [[String: Any]] = msgs.filter { m in
                        let t = (m["text"] as? String) ?? ""
                        return qVal.isEmpty || t.localizedCaseInsensitiveContains(qVal)
                    }.prefix(10).map { m in
                        [
                            "messageId": m["id"] as? String ?? "",
                            "botId": reqBotId,
                            "role": m["role"] as? String ?? "assistant",
                            "excerpt": String(((m["text"] as? String) ?? "").prefix(100)),
                            "createdAt": m["createdAt"] as? String ?? "",
                        ]
                    }
                    sendJSON(conn: conn, object: ["hits": hits, "total": hits.count])
                    return
                }
                if sub == "commands" {
                    sendJSON(conn: conn, object: ["commands": []])
                    return
                }
                if sub == "tasks" {
                    sendJSON(conn: conn, object: ["tasks": tasksByBot[reqBotId] ?? []])
                    return
                }
                if sub == "ripples" {
                    sendJSON(conn: conn, object: ["ripples": ripplesByBot[reqBotId] ?? []])
                    return
                }
            }
        }

        if path.hasPrefix("/api/tasks/") {
            let remainder = String(path.dropFirst("/api/tasks/".count))
            let comps = remainder.split(separator: "/").map(String.init)
            if let tid = comps.first {
                if comps.count == 2 && comps[1] == "events" {
                    sendJSON(conn: conn, object: ["events": []])
                    return
                }
                for list in tasksByBot.values {
                    if let match = list.first(where: { ($0["id"] as? String) == tid }) {
                        sendJSON(conn: conn, object: ["task": match])
                        return
                    }
                }
            }
            sendJSON(conn: conn, object: ["ok": true])
            return
        }

        if path == "/api/memory" || path == "/api/memory/items" {
            sendJSON(conn: conn, object: [
                "items": [
                    [
                        "id": "mem-perf-1",
                        "scope": "global",
                        "kind": "rule",
                        "content": "Maintain >= 55 FPS and < 5 ms/s hitch ratio across chat interactions.",
                        "pinned": true,
                        "updatedAt": ISO8601DateFormatter().string(from: Date()),
                    ],
                ],
                "profile": "# Stub Profile\n- Deterministic UI perf testing",
            ])
            return
        }

        if path == "/api/nodes" {
            sendJSON(conn: conn, object: ["nodes": []])
            return
        }
        if path == "/api/projects" {
            sendJSON(conn: conn, object: ["projects": []])
            return
        }
        if path == "/api/routines" {
            sendJSON(conn: conn, object: ["routines": []])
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
            sendJSON(conn: conn, object: [
                "models": [
                    "gemini-4-neon-medium",
                    "gemini-4-neon-high",
                    "gpt-5.4",
                    "claude-sonnet-4-6",
                ],
            ])
            return
        }

        sendJSON(conn: conn, object: ["ok": true])
    }

    private func makeSettingsDict() -> [String: Any] {
        [
            "defaultHarness": "agy",
            "defaultModel": "gemini-4-neon-medium",
            "harnesses": [
                [
                    "id": "agy",
                    "label": "Antigravity",
                    "defaultModel": "gemini-4-neon-medium",
                    "installed": true,
                    "authStatus": "ready",
                ],
                [
                    "id": "codex",
                    "label": "Codex",
                    "defaultModel": "gpt-5.4",
                    "installed": true,
                    "authStatus": "ready",
                ],
            ],
        ]
    }

    private func makeAllBots() -> [[String: Any]] {
        var out = [makeBotDict(botId: scenario.botId)]
        for eb in scenario.extraBots {
            out.append(makeBotDict(botId: eb.botId))
        }
        return out
    }

    private func makeBotDict(
        botId: String? = nil,
        forceBusy: Bool? = nil,
        startedAtMs: Int64? = nil,
        turnId: String = "live-ui-turn-1"
    ) -> [String: Any] {
        let targetId = botId ?? scenario.botId
        if let eb = scenario.extraBots.first(where: { $0.botId == targetId }) {
            return [
                "id": eb.botId,
                "name": eb.botName,
                "tag": "Research",
                "description": "Secondary bot for session switch hitch testing",
                "avatar": "pebble-2",
                "color": eb.color,
                "harness": "codex",
                "model": "gpt-5.4",
                "permissionMode": "auto",
                "busy": forceBusy ?? false,
                "compacting": false,
                "queued": 0,
            ]
        }

        let isBusy = forceBusy ?? scenario.includeLiveTurn
        var bot: [String: Any] = [
            "id": scenario.botId,
            "name": scenario.botName,
            "tag": "Code",
            "description": "UI test bot for keyboard dismissal & hitch verification",
            "avatar": "pebble-1",
            "color": "#5b8def",
            "harness": "agy",
            "model": "gemini-4-neon-medium",
            "permissionMode": "auto",
            "busy": isBusy,
            "compacting": false,
            "queued": 0,
        ]
        if isBusy {
            let startedMs = startedAtMs ?? liveStartedAtOverrideMs ?? Int64((Date().timeIntervalSince1970 - 5.5) * 1000.0)
            let postedCount = postedMessagesByBot[scenario.botId]?.count ?? 0
            bot["liveTurn"] = [
                "turnId": turnId,
                "sessionId": "sess-ui-1",
                "turn": scenario.messageCount + postedCount + 1,
                "startedAt": startedMs,
                "segmentSeq": 1,
                "interimKind": "thought",
                "interimText": scenario.liveThinkingText,
                "interimOrder": 1,
            ]
        }
        return bot
    }

    private func makeMessages(for targetBotId: String) -> [[String: Any]] {
        let isExtra = scenario.extraBots.first(where: { $0.botId == targetBotId })
        let count = max(isExtra?.messageCount ?? scenario.messageCount, 2)
        let rich = isExtra?.richMarkdown ?? scenario.richMarkdown
        let tailText = isExtra != nil
            ? "Secondary session tail marker for \(isExtra!.botName) bot switch check."
            : scenario.tailUserText
        let includeLive = (isExtra == nil) && scenario.includeLiveTurn

        let baseEpoch = Date().timeIntervalSince1970 - Double(count * 40)
        let iso = ISO8601DateFormatter()
        var out: [[String: Any]] = []

        for idx in 0..<count {
            let isLast = (idx == count - 1)
            let isUser = isLast ? true : (idx % 2 == 0)
            let ts = iso.string(from: Date(timeIntervalSince1970: baseEpoch + Double(idx * 30)))
            let text: String
            if isLast {
                text = tailText
            } else if isUser {
                text = "History user turn \(idx + 1): checking scroll anchor, frame pacing, and layout geometry across viewport transitions."
            } else if rich {
                text = makeRichAssistantMarkdown(turnIndex: idx + 1)
            } else {
                text = "History assistant turn \(idx + 1): verified multi-line response body with enough vertical height to fill the viewport cleanly and confirm top-to-bottom scrolling stays anchored."
            }

            var item: [String: Any] = [
                "id": "msg-\(targetBotId)-hist-\(idx + 1)",
                "botId": targetBotId,
                "sessionId": "sess-\(targetBotId)-1",
                "turn": (idx / 2) + 1,
                "role": isUser ? "user" : "assistant",
                "text": text,
                "createdAt": ts,
            ]
            if !isUser && rich {
                item["tools"] = ["read_file", "grep_search", "run_command"]
                item["durationMs"] = 1850 + (idx * 90)
                item["contextTokens"] = 24000 + (idx * 500)
                item["cacheHitRate"] = 0.82
            }
            if isLast && includeLive {
                item["botReadAt"] = ts
            }
            // Attach a real PNG image to the second-to-last assistant turn if requested
            if scenario.includeImageMessage && isExtra == nil && idx == max(0, count - 2) {
                item["media"] = [
                    [
                        "id": "media-initial-1",
                        "kind": "image",
                        "url": "/api/media/\(scenario.imageName)",
                        "mimeType": "image/png",
                        "name": scenario.imageName,
                        "alt": scenario.imageName,
                        "size": Self.samplePNGData.count,
                    ],
                ]
            }
            out.append(item)
        }
        if isExtra == nil, let tailAssistantText = scenario.tailAssistantText {
            let ts = iso.string(from: Date(timeIntervalSince1970: baseEpoch + Double(count * 30)))
            out.append([
                "id": "msg-\(targetBotId)-tail-assistant",
                "botId": targetBotId,
                "sessionId": "sess-\(targetBotId)-1",
                "turn": (count / 2) + 2,
                "role": "assistant",
                "text": tailAssistantText,
                "createdAt": ts,
            ])
        }
        if isExtra == nil, !scenario.tailCollabMessages.isEmpty {
            for (cIdx, spec) in scenario.tailCollabMessages.enumerated() {
                let ts = iso.string(from: Date(timeIntervalSince1970: baseEpoch + Double((count + 1 + cIdx) * 30)))
                var item: [String: Any] = [
                    "id": spec.id,
                    "botId": targetBotId,
                    "sessionId": "sess-\(targetBotId)-1",
                    "turn": (count / 2) + 3 + cIdx,
                    "role": spec.role,
                    "from": spec.from,
                    "to": spec.to,
                    "text": spec.text,
                    "createdAt": ts,
                ]
                if let dur = spec.durationMs { item["durationMs"] = dur }
                if let cost = spec.costUsd { item["costUsd"] = cost }
                out.append(item)
            }
        }
        if let posted = postedMessagesByBot[targetBotId] {
            out.append(contentsOf: posted)
        }
        return out
    }

    private func makeRichAssistantMarkdown(turnIndex: Int) -> String {
        switch turnIndex % 3 {
        case 0:
            return """
            ### Architecture Audit #\(turnIndex)

            Checked `ChatView`, `MessageBubble`, and `SubBotTimelineCard` invalidation paths under rapid scroll velocity:

            ```swift
            @MainActor
            func measureFrameDelta(prev: CFTimeInterval, now: CFTimeInterval) -> Double {
                let dtMs = max(0, (now - prev) * 1000.0)
                return dtMs > 25.0 ? dtMs - 16.667 : 0
            }
            ```

            - Keep cell height estimation stable during inertial deceleration
            - Avoid redundant `AttributedString` rebuilds on identical markdown hashes
            """
        case 1:
            return """
            #### Telemetry Summary #\(turnIndex)

            | Stage | P50 (ms) | P95 (ms) | Hitch (ms/s) |
            | --- | --- | --- | --- |
            | Keyboard Raise | 16.7 | 18.2 | 0.0 |
            | Tap Blank Dismiss | 16.7 | 22.1 | 1.2 |
            | Sub-agent Card Burst | 16.7 | 24.5 | 2.4 |

            Inline `code` spans and **bold metrics** exercise multi-run TextKit layout caches across repeated reuse cycles.
            """
        default:
            return """
            Verified turn #\(turnIndex) with multi-paragraph prose, `inline_identifier`, and checklist items:
            1. Confirmed viewport inset transitions preserve scroll position.
            2. Confirmed lazy stack reuse avoids synchronous image decode on main thread.
            3. Confirmed tool-call badges render without clipping across 375pt compact screens.
            """
        }
    }

    private func broadcastSSELocked(event: String, payload: [String: Any]) {
        sseSeq += 1
        guard let jsonData = try? JSONSerialization.data(withJSONObject: ["seq": sseSeq, "payload": payload]),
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

    private func sendBinary(conn: NWConnection, data: Data, contentType: String) {
        let header = "HTTP/1.1 200 OK\r\nContent-Type: \(contentType)\r\nContent-Length: \(data.count)\r\nCache-Control: no-cache\r\nConnection: close\r\n\r\n"
        var payload = Data(header.utf8)
        payload.append(data)
        conn.send(content: payload, completion: .contentProcessed { _ in
            conn.cancel()
        })
    }
}
