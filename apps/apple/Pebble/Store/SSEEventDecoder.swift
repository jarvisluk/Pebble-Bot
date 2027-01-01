import Foundation
struct SSEEnvelope<T: Decodable>: Decodable {
    let seq: UInt64?; let payload: T
    private enum CodingKeys: String, CodingKey {
        case seq
        case payload
    }
    init(from decoder: Decoder) throws { let c = try decoder.container(keyedBy: CodingKeys.self); seq = try? c.decodeIfPresent(UInt64.self, forKey: .seq); if c.contains(.payload) { payload = try c.decode(T.self, forKey: .payload) } else { payload = try T(from: decoder) } }
}
private struct EmptySSEPayload: Decodable {}
private struct SSEBotIdPayload: Decodable {
    var botId: String?; var id: String?
}
private struct SSEProjectEventPayload: Decodable {
    var projectId: String?; var id: String?; var action: String?
}
private struct SSENodesPayload: Decodable { var nodes: [NodeInfo]? }; private struct SSEItemsPayload<T: Decodable>: Decodable { var items: [T]? }
private struct SSESyncMergedPayload: Decodable {
    var messagesSynced: Int?; var botIds: [String]?
}
private struct SSEResyncRequiredPayload: Decodable {
    var epoch: String?; var latestSeq: UInt64?
}
private struct SSERoutineRunPayload: Decodable {
    var botId: String?; var run: RoutineRun?
    private enum CodingKeys: String, CodingKey { case botId }
    init(from decoder: Decoder) throws { let c = try decoder.container(keyedBy: CodingKeys.self); botId = try? c.decodeIfPresent(String.self, forKey: .botId); run = try? RoutineRun(from: decoder) }
}
private struct SSECacheProbePayload: Decodable {
    var job: CacheProbeJob?
    private enum CodingKeys: String, CodingKey { case job }
    init(from decoder: Decoder) throws { let c = try decoder.container(keyedBy: CodingKeys.self); if c.contains(.job), let wrapped = try? c.decode(CacheProbeJob.self, forKey: .job) { job = wrapped } else { job = try? CacheProbeJob(from: decoder) } }
}
struct SSEToolUsePayload: Decodable {
    var botId: String?; var tool: String?; var seq: Int?; var order: Int64?; var createdAt: Int64?; var turnId: String?; var sessionId: String?; var turn: Int?; var startedAt: Int64?; var afterMessageId: String?; var tools: [String]?; var toolCount: Int?; var segmentSeq: Int?; var interimKind: String?; var interimText: String?; var interimOrder: Int64?; var segments: [LiveTurnSegment]?; var plan: LiveTurnPlan?; var textOffset: Int?; var interimOffset: Int?
    init(botId: String? = nil, tool: String? = nil, seq: Int? = nil, order: Int64? = nil, createdAt: Int64? = nil, turnId: String? = nil, sessionId: String? = nil, turn: Int? = nil, startedAt: Int64? = nil, afterMessageId: String? = nil, tools: [String]? = nil, toolCount: Int? = nil, segmentSeq: Int? = nil, interimKind: String? = nil, interimText: String? = nil, interimOrder: Int64? = nil, segments: [LiveTurnSegment]? = nil, plan: LiveTurnPlan? = nil, textOffset: Int? = nil, interimOffset: Int? = nil) {
        self.botId = botId; self.tool = tool; self.seq = seq; self.order = order; self.createdAt = createdAt; self.turnId = turnId; self.sessionId = sessionId; self.turn = turn; self.startedAt = startedAt; self.afterMessageId = afterMessageId; self.tools = tools; self.toolCount = toolCount; self.segmentSeq = segmentSeq; self.interimKind = interimKind; self.interimText = interimText; self.interimOrder = interimOrder; self.segments = segments; self.plan = plan; self.textOffset = textOffset; self.interimOffset = interimOffset
    }
    private enum CodingKeys: String, CodingKey {
        case botId, tool, seq, order, createdAt, turnId, sessionId, turn, startedAt, afterMessageId
        case tools, toolCount, segmentSeq, interimKind, interimText, interimOrder, segments, plan, textOffset, interimOffset
    }
    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self); botId = try? c.decodeIfPresent(String.self, forKey: .botId); tool = try? c.decodeIfPresent(String.self, forKey: .tool); seq = try? c.decodeIfPresent(Int.self, forKey: .seq); order = try? c.decodeIfPresent(Int64.self, forKey: .order); createdAt = decodeFlexibleEpochMs(from: c, forKey: .createdAt); turnId = try? c.decodeIfPresent(String.self, forKey: .turnId); sessionId = try? c.decodeIfPresent(String.self, forKey: .sessionId); turn = try? c.decodeIfPresent(Int.self, forKey: .turn); startedAt = decodeFlexibleEpochMs(from: c, forKey: .startedAt); afterMessageId = try? c.decodeIfPresent(String.self, forKey: .afterMessageId); tools = try? c.decodeIfPresent([String].self, forKey: .tools); toolCount = try? c.decodeIfPresent(Int.self, forKey: .toolCount); segmentSeq = try? c.decodeIfPresent(Int.self, forKey: .segmentSeq); interimKind = try? c.decodeIfPresent(String.self, forKey: .interimKind); interimText = try? c.decodeIfPresent(String.self, forKey: .interimText); interimOrder = try? c.decodeIfPresent(Int64.self, forKey: .interimOrder)
        segments = try? c.decodeIfPresent([LiveTurnSegment].self, forKey: .segments); if let p = try? c.decodeIfPresent(LiveTurnPlan.self, forKey: .plan), p.total > 0 { plan = p } else { plan = nil }
        textOffset = try? c.decodeIfPresent(Int.self, forKey: .textOffset); interimOffset = try? c.decodeIfPresent(Int.self, forKey: .interimOffset)
    }
}
struct SSETurnChunkPayload: Decodable {
    var botId: String?; var chunk: String?; var segmentSeq: Int?; var interimKind: String?; var interimText: String?; var interimOrder: Int64?; var turnId: String?; var startedAt: Int64?; var afterMessageId: String?; var sessionId: String?; var turn: Int?; var textOffset: Int?; var interimOffset: Int?
    private enum CodingKeys: String, CodingKey { case botId, chunk, segmentSeq, interimKind, interimText, interimOrder, turnId, startedAt, afterMessageId, sessionId, turn, textOffset, interimOffset }
    init(botId: String? = nil, chunk: String? = nil, segmentSeq: Int? = nil, interimKind: String? = nil, interimText: String? = nil, interimOrder: Int64? = nil, turnId: String? = nil, startedAt: Int64? = nil, afterMessageId: String? = nil, sessionId: String? = nil, turn: Int? = nil, textOffset: Int? = nil, interimOffset: Int? = nil) {
        self.botId = botId; self.chunk = chunk; self.segmentSeq = segmentSeq; self.interimKind = interimKind; self.interimText = interimText; self.interimOrder = interimOrder; self.turnId = turnId; self.startedAt = startedAt; self.afterMessageId = afterMessageId; self.sessionId = sessionId; self.turn = turn; self.textOffset = textOffset; self.interimOffset = interimOffset
    }
    init(from decoder: Decoder) throws { let c = try decoder.container(keyedBy: CodingKeys.self); botId = try? c.decodeIfPresent(String.self, forKey: .botId); chunk = try? c.decodeIfPresent(String.self, forKey: .chunk); segmentSeq = try? c.decodeIfPresent(Int.self, forKey: .segmentSeq); interimKind = try? c.decodeIfPresent(String.self, forKey: .interimKind); interimText = try? c.decodeIfPresent(String.self, forKey: .interimText); interimOrder = try? c.decodeIfPresent(Int64.self, forKey: .interimOrder); turnId = try? c.decodeIfPresent(String.self, forKey: .turnId); startedAt = decodeFlexibleEpochMs(from: c, forKey: .startedAt); afterMessageId = try? c.decodeIfPresent(String.self, forKey: .afterMessageId); sessionId = try? c.decodeIfPresent(String.self, forKey: .sessionId); turn = try? c.decodeIfPresent(Int.self, forKey: .turn); textOffset = try? c.decodeIfPresent(Int.self, forKey: .textOffset); interimOffset = try? c.decodeIfPresent(Int.self, forKey: .interimOffset) }
}
private struct SSETurnChunkSegmentsOnly: Decodable { var segments: [LiveTurnSegment]? }
struct SSETurnPlanPayload: Decodable {
    var botId: String?; var turnId: String?; var sessionId: String?; var turn: Int?; var startedAt: Int64?; var afterMessageId: String?; var plan: LiveTurnPlan?
    private enum CodingKeys: String, CodingKey { case botId, turnId, sessionId, turn, startedAt, afterMessageId, plan }
    init(from decoder: Decoder) throws { let c = try decoder.container(keyedBy: CodingKeys.self); botId = try? c.decodeIfPresent(String.self, forKey: .botId); turnId = try? c.decodeIfPresent(String.self, forKey: .turnId); sessionId = try? c.decodeIfPresent(String.self, forKey: .sessionId); turn = try? c.decodeIfPresent(Int.self, forKey: .turn); startedAt = decodeFlexibleEpochMs(from: c, forKey: .startedAt); afterMessageId = try? c.decodeIfPresent(String.self, forKey: .afterMessageId); if let p = try? c.decodeIfPresent(LiveTurnPlan.self, forKey: .plan), p.total > 0 { plan = p } else { plan = nil } }
}
struct SSETurnRetryPayload: Decodable {
    var botId: String?; var turnId: String?; var sessionId: String?; var turn: Int?; var startedAt: Int64?; var afterMessageId: String?; var retry: LiveTurnRetry?
    private enum CodingKeys: String, CodingKey { case botId, turnId, sessionId, turn, startedAt, afterMessageId, retry }
    init(from decoder: Decoder) throws { let c = try decoder.container(keyedBy: CodingKeys.self); botId = try? c.decodeIfPresent(String.self, forKey: .botId); turnId = try? c.decodeIfPresent(String.self, forKey: .turnId); sessionId = try? c.decodeIfPresent(String.self, forKey: .sessionId); turn = try? c.decodeIfPresent(Int.self, forKey: .turn); startedAt = decodeFlexibleEpochMs(from: c, forKey: .startedAt); afterMessageId = try? c.decodeIfPresent(String.self, forKey: .afterMessageId); if let r = try? c.decodeIfPresent(LiveTurnRetry.self, forKey: .retry), r.attempt > 0 { retry = r } else { retry = nil } }
}
struct SSETurnSteeredPayload: Decodable {
    var botId: String?; var taskId: String?; var messageId: String?; var sessionId: String?; var turn: Int?; var turnId: String?; var afterMessageId: String?; var startedAt: Int64?
    private enum CodingKeys: String, CodingKey { case botId, taskId, messageId, sessionId, turn, turnId, afterMessageId, startedAt }
    init(botId: String? = nil, taskId: String? = nil, messageId: String? = nil, sessionId: String? = nil, turn: Int? = nil, turnId: String? = nil, afterMessageId: String? = nil, startedAt: Int64? = nil) {
        self.botId = botId; self.taskId = taskId; self.messageId = messageId; self.sessionId = sessionId; self.turn = turn; self.turnId = turnId; self.afterMessageId = afterMessageId; self.startedAt = startedAt
    }
    init(from decoder: Decoder) throws { let c = try decoder.container(keyedBy: CodingKeys.self); botId = try? c.decodeIfPresent(String.self, forKey: .botId); taskId = try? c.decodeIfPresent(String.self, forKey: .taskId); messageId = try? c.decodeIfPresent(String.self, forKey: .messageId); sessionId = try? c.decodeIfPresent(String.self, forKey: .sessionId); turn = try? c.decodeIfPresent(Int.self, forKey: .turn); turnId = try? c.decodeIfPresent(String.self, forKey: .turnId); afterMessageId = try? c.decodeIfPresent(String.self, forKey: .afterMessageId); startedAt = decodeFlexibleEpochMs(from: c, forKey: .startedAt) }
}
struct SSETaskChunkPayload: Decodable {
    var taskId: String?; var chunk: String?
}
struct SSETaskToolUsePayload: Decodable {
    var taskId: String?; var tool: String?; var botId: String?; var tools: [String]?; var seq: Int64?; var createdAt: String?
    init(taskId: String? = nil, tool: String? = nil, botId: String? = nil, tools: [String]? = nil, seq: Int64? = nil, createdAt: String? = nil) {
        self.taskId = taskId; self.tool = tool; self.botId = botId; self.tools = tools; self.seq = seq; self.createdAt = createdAt
    }
    private enum CodingKeys: String, CodingKey { case taskId, tool, botId, tools, seq, createdAt }
    init(from decoder: Decoder) throws { let c = try decoder.container(keyedBy: CodingKeys.self); taskId = try? c.decodeIfPresent(String.self, forKey: .taskId); tool = try? c.decodeIfPresent(String.self, forKey: .tool); botId = try? c.decodeIfPresent(String.self, forKey: .botId); tools = try? c.decodeIfPresent([String].self, forKey: .tools); seq = try? c.decodeIfPresent(Int64.self, forKey: .seq); if let s = try? c.decodeIfPresent(String.self, forKey: .createdAt) { let trimmed = fastTrimWhitespace(s); if trimmed.isEmpty { createdAt = nil } else if let ms = Int64(trimmed), ms > 0 { createdAt = formatISO(Date(timeIntervalSince1970: Double(ms) / 1000.0)) } else { createdAt = trimmed } } else if let ms = decodeFlexibleEpochMs(from: c, forKey: .createdAt), ms > 0 { createdAt = formatISO(Date(timeIntervalSince1970: Double(ms) / 1000.0)) } else { createdAt = nil } }
}
struct SSEWakeupUpdatedPayload: Decodable {
    var targetKind: String?; var targetId: String?; var wakeups: [DeferredWakeup]?
}
struct SSELiveUsagePayload: Decodable {
    var botId: String?
    var turnId: String?
    var sessionId: String?
    var turn: Int?
    var session: SessionRecord?
    var contextTokens: Int?
    var contextWindowTokens: Int?
}
enum DecodedSSEEvent {
    case message(botId: String, message: ChatMessage)
    case messageUpdated(botId: String, message: ChatMessage)
    case botStatus(BotStatus)
    case botRead(BotReadPayload)
    case botPinnedArtifacts(PinnedArtifactsResp)
    case composerPrediction(ComposerPrediction)
    case liveUsage(SSELiveUsagePayload)
    case toolUse(SSEToolUsePayload)
    case turnChunk(SSETurnChunkPayload, rawSegmentsData: Data?)
    case turnPlan(SSETurnPlanPayload)
    case turnRetry(SSETurnRetryPayload)
    case turnSteered(SSETurnSteeredPayload)
    case botCreated(BotStatus)
    case botDeleted(String)
    case botTrashUpdated
    case nodesChanged([NodeInfo])
    case meshJoinRequest(LANJoinRequestView)
    case meshJoinRequestResolved(String)
    case meshInviteUsed(MeshInviteUsedEvent)
    case projectChanged(projectId: String, action: String)
    case vaultUpdated
    case desktopTarget(ActiveDesktopTarget)
    case stageOpen(StageOpenEvent)
    case terminalUpdated(TerminalSession)
    case terminalClosed(TerminalSession)
    case meshDeviceRevoked(String)
    case takeover([TakeoverRequest])
    case questions([PendingQuestion])
    case secretRequests([PendingSecretRequest])
    case approvals([PendingApproval])
    case routineUpdated(botId: String)
    case routineRun(botId: String, run: RoutineRun?)
    case settingsChanged
    case clusterStatusChanged
    case primaryHostOfflineAlerts([PrimaryHostOfflineAlert])
    case systemAlerts([SystemAlert])
    case taskCreated(BotTask)
    case taskUpdated(BotTask)
    case taskEvent(BotTaskEvent)
    case taskCompleted(BotTask)
    case taskChunk(taskId: String, chunk: String)
    case taskToolUse(SSETaskToolUsePayload)
    case rippleUpdated(Ripple)
    case ripplePost(RipplePost)
    case updateStatus(UpdateStatus)
    case localEmbedStatus(LocalEmbedStatus)
    case cacheProbeUpdated(CacheProbeJob)
    case syncMerged(messagesSynced: Int, botIds: [String])
    case resyncRequired(epoch: String?, latestSeq: UInt64?)
    case wakeupUpdated(targetKind: String, targetId: String, wakeups: [DeferredWakeup])
    case ignored
}
struct DecodedSSEFrame {
    let seq: UInt64?; let epoch: String?; let latestSeq: UInt64?; let event: DecodedSSEEvent
}
enum SSEEventDecoder {
    private static let segmentsNeedleBytes: [UInt8] = Array("\"segments\"".utf8)
    private static let sharedDecoderLock = NSLock()
    private static let sharedDecoder = JSONDecoder()

    private static func hasSegmentsKey(_ rawData: Data) -> Bool {
        let needleLen = segmentsNeedleBytes.count
        guard rawData.count >= needleLen else { return false }
        return rawData.withUnsafeBytes { rawBuf in
            guard let base = rawBuf.baseAddress else { return false }
            return segmentsNeedleBytes.withUnsafeBytes { needleBuf in
                guard let needleBase = needleBuf.baseAddress else { return false }
                return memmem(base, rawBuf.count, needleBase, needleLen) != nil
            }
        }
    }

    /// Fast zero-JSONDecoder UTF-8 scanner for high-frequency `task_chunk` SSE frames.
    /// Supports both flat (`{"seq":N,"taskId":"...","chunk":"..."}`) and wrapped
    /// (`{"seq":N,"payload":{"taskId":"...","chunk":"..."}}`) shapes. Returns `nil` on
    /// `\uXXXX` escapes, nested structures, or malformed JSON so callers fall back to `JSONDecoder`.
    static func fastDecodeTaskChunk(from rawData: Data) -> DecodedSSEFrame? {
        rawData.withUnsafeBytes { buf -> DecodedSSEFrame? in
            let n = buf.count
            guard n >= 2, let ptr = buf.bindMemory(to: UInt8.self).baseAddress else { return nil }
            var i = 0
            @inline(__always) func skipWS() {
                while i < n {
                    let b = ptr[i]
                    if b == 0x20 || b == 0x0A || b == 0x0D || b == 0x09 { i &+= 1 } else { break }
                }
            }
            @inline(__always) func parseString() -> String? {
                guard i < n, ptr[i] == 0x22 else { return nil }
                i &+= 1
                let start = i
                var hasEscape = false
                while i < n {
                    let b = ptr[i]
                    if b == 0x22 { // '"'
                        let end = i
                        i &+= 1
                        if !hasEscape {
                            return String(decoding: UnsafeBufferPointer(start: ptr + start, count: end - start), as: UTF8.self)
                        }
                        var out: [UInt8] = []
                        out.reserveCapacity(end - start)
                        var j = start
                        while j < end {
                            let c = ptr[j]
                            if c == 0x5C { // '\\'
                                j &+= 1
                                guard j < end else { return nil }
                                switch ptr[j] {
                                case 0x22: out.append(0x22)
                                case 0x5C: out.append(0x5C)
                                case 0x2F: out.append(0x2F)
                                case 0x6E: out.append(0x0A)
                                case 0x72: out.append(0x0D)
                                case 0x74: out.append(0x09)
                                case 0x62: out.append(0x08)
                                case 0x66: out.append(0x0C)
                                default: return nil // e.g. \uXXXX -> fallback to JSONDecoder
                                }
                            } else {
                                out.append(c)
                            }
                            j &+= 1
                        }
                        return String(decoding: out, as: UTF8.self)
                    } else if b == 0x5C {
                        hasEscape = true
                        i &+= 2
                        if i > n { return nil }
                    } else if b < 0x20 {
                        return nil
                    } else {
                        i &+= 1
                    }
                }
                return nil
            }
            @inline(__always) func parseUInt64() -> UInt64? {
                guard i < n else { return nil }
                let start = i
                var v: UInt64 = 0
                while i < n {
                    let b = ptr[i]
                    if b >= 0x30 && b <= 0x39 {
                        let (m, o1) = v.multipliedReportingOverflow(by: 10)
                        if o1 { return nil }
                        let (a, o2) = m.addingReportingOverflow(UInt64(b &- 0x30))
                        if o2 { return nil }
                        v = a
                        i &+= 1
                    } else {
                        break
                    }
                }
                guard i > start else { return nil }
                if i < n, (ptr[i] == 0x2E || ptr[i] == 0x65 || ptr[i] == 0x45) { return nil }
                return v
            }
            @inline(__always) func skipSimpleValue() -> Bool {
                skipWS()
                guard i < n else { return false }
                let b = ptr[i]
                if b == 0x22 { return parseString() != nil }
                if b == 0x7B || b == 0x5B { return false } // nested object/array -> fallback
                let start = i
                while i < n {
                    let c = ptr[i]
                    if c == 0x2C || c == 0x7D || c == 0x20 || c == 0x0A || c == 0x0D || c == 0x09 { break }
                    i &+= 1
                }
                return i > start
            }
            @inline(__always) func keyEquals(_ start: Int, _ len: Int, _ target: StaticString) -> Bool {
                guard len == target.utf8CodeUnitCount else { return false }
                return memcmp(ptr + start, target.utf8Start, len) == 0
            }
            func parseTaskChunkObject(allowEnvelope: Bool, seq: inout UInt64?, taskId: inout String?, chunk: inout String?, sawPayload: inout Bool) -> Bool {
                skipWS()
                guard i < n, ptr[i] == 0x7B else { return false }
                i &+= 1
                skipWS()
                if i < n, ptr[i] == 0x7D { i &+= 1; return true }
                while i < n {
                    skipWS()
                    guard i < n, ptr[i] == 0x22 else { return false }
                    i &+= 1
                    let keyStart = i
                    while i < n && ptr[i] != 0x22 {
                        if ptr[i] == 0x5C { return false }
                        i &+= 1
                    }
                    guard i < n else { return false }
                    let keyLen = i - keyStart
                    i &+= 1
                    skipWS()
                    guard i < n, ptr[i] == 0x3A else { return false }
                    i &+= 1
                    skipWS()
                    if allowEnvelope && keyEquals(keyStart, keyLen, "seq") {
                        guard let parsedSeq = parseUInt64() else { return false }
                        seq = parsedSeq
                    } else if allowEnvelope && keyEquals(keyStart, keyLen, "payload") {
                        sawPayload = true
                        var pTaskId: String? = nil
                        var pChunk: String? = nil
                        var dummySeq: UInt64? = nil
                        var dummyPayload = false
                        guard parseTaskChunkObject(allowEnvelope: false, seq: &dummySeq, taskId: &pTaskId, chunk: &pChunk, sawPayload: &dummyPayload) else { return false }
                        taskId = pTaskId
                        chunk = pChunk
                    } else if keyEquals(keyStart, keyLen, "taskId") {
                        if i < n && ptr[i] == 0x6E { // null
                            guard i + 4 <= n && memcmp(ptr + i, "null", 4) == 0 else { return false }
                            i &+= 4
                            if !sawPayload { taskId = nil }
                        } else {
                            guard let s = parseString() else { return false }
                            if !sawPayload { taskId = s }
                        }
                    } else if keyEquals(keyStart, keyLen, "chunk") {
                        if i < n && ptr[i] == 0x6E { // null
                            guard i + 4 <= n && memcmp(ptr + i, "null", 4) == 0 else { return false }
                            i &+= 4
                            if !sawPayload { chunk = nil }
                        } else {
                            guard let s = parseString() else { return false }
                            if !sawPayload { chunk = s }
                        }
                    } else {
                        guard skipSimpleValue() else { return false }
                    }
                    skipWS()
                    guard i < n else { return false }
                    if ptr[i] == 0x2C { i &+= 1; continue }
                    if ptr[i] == 0x7D { i &+= 1; return true }
                    return false
                }
                return false
            }

            var seq: UInt64? = nil
            var taskId: String? = nil
            var chunk: String? = nil
            var sawPayload = false
            guard parseTaskChunkObject(allowEnvelope: true, seq: &seq, taskId: &taskId, chunk: &chunk, sawPayload: &sawPayload) else { return nil }
            skipWS()
            guard i == n else { return nil }
            if let tid = taskId, let ch = chunk, !ch.isEmpty {
                return DecodedSSEFrame(seq: seq, epoch: nil, latestSeq: nil, event: .taskChunk(taskId: tid, chunk: ch))
            }
            return DecodedSSEFrame(seq: seq, epoch: nil, latestSeq: nil, event: .ignored)
        }
    }

    /// Fast zero-JSONDecoder UTF-8 scanner for high-frequency `turn_chunk` SSE frames.
    /// Supports both flat and wrapped (`"payload":{...}`) shapes and detects `"segments"` in
    /// the same single pass. Returns `nil` on `\uXXXX` escapes, non-integer `startedAt`, or
    /// malformed JSON so callers fall back to `JSONDecoder` with identical semantics.
    static func fastDecodeTurnChunk(from rawData: Data) -> DecodedSSEFrame? {
        rawData.withUnsafeBytes { buf -> DecodedSSEFrame? in
            let n = buf.count
            guard n >= 2, let ptr = buf.bindMemory(to: UInt8.self).baseAddress else { return nil }
            var i = 0
            @inline(__always) func skipWS() {
                while i < n {
                    let b = ptr[i]
                    if b == 0x20 || b == 0x0A || b == 0x0D || b == 0x09 { i &+= 1 } else { break }
                }
            }
            @inline(__always) func parseNull() -> Bool {
                guard i + 4 <= n && memcmp(ptr + i, "null", 4) == 0 else { return false }
                i &+= 4
                return true
            }
            @inline(__always) func parseString() -> String? {
                guard i < n, ptr[i] == 0x22 else { return nil }
                i &+= 1
                let start = i
                var hasEscape = false
                while i < n {
                    let b = ptr[i]
                    if b == 0x22 {
                        let end = i
                        i &+= 1
                        if !hasEscape {
                            return String(decoding: UnsafeBufferPointer(start: ptr + start, count: end - start), as: UTF8.self)
                        }
                        var out: [UInt8] = []
                        out.reserveCapacity(end - start)
                        var j = start
                        while j < end {
                            let c = ptr[j]
                            if c == 0x5C {
                                j &+= 1
                                guard j < end else { return nil }
                                switch ptr[j] {
                                case 0x22: out.append(0x22)
                                case 0x5C: out.append(0x5C)
                                case 0x2F: out.append(0x2F)
                                case 0x6E: out.append(0x0A)
                                case 0x72: out.append(0x0D)
                                case 0x74: out.append(0x09)
                                case 0x62: out.append(0x08)
                                case 0x66: out.append(0x0C)
                                default: return nil
                                }
                            } else {
                                out.append(c)
                            }
                            j &+= 1
                        }
                        return String(decoding: out, as: UTF8.self)
                    } else if b == 0x5C {
                        hasEscape = true
                        i &+= 2
                        if i > n { return nil }
                    } else if b < 0x20 {
                        return nil
                    } else {
                        i &+= 1
                    }
                }
                return nil
            }
            @inline(__always) func parseUInt64() -> UInt64? {
                guard i < n else { return nil }
                let start = i
                var v: UInt64 = 0
                while i < n {
                    let b = ptr[i]
                    if b >= 0x30 && b <= 0x39 {
                        let (m, o1) = v.multipliedReportingOverflow(by: 10)
                        if o1 { return nil }
                        let (a, o2) = m.addingReportingOverflow(UInt64(b &- 0x30))
                        if o2 { return nil }
                        v = a
                        i &+= 1
                    } else {
                        break
                    }
                }
                guard i > start else { return nil }
                if i < n, (ptr[i] == 0x2E || ptr[i] == 0x65 || ptr[i] == 0x45) { return nil }
                return v
            }
            @inline(__always) func parseInt64() -> Int64? {
                guard i < n else { return nil }
                var neg = false
                if ptr[i] == 0x2D { neg = true; i &+= 1 }
                guard let mag = parseUInt64() else { return nil }
                if neg {
                    if mag > UInt64(Int64.max) + 1 { return nil }
                    return mag == UInt64(Int64.max) + 1 ? Int64.min : -Int64(mag)
                }
                if mag > UInt64(Int64.max) { return nil }
                return Int64(mag)
            }
            func skipJSONValue(depth: Int = 0) -> Bool {
                guard depth < 16 else { return false }
                skipWS()
                guard i < n else { return false }
                let b = ptr[i]
                if b == 0x22 {
                    i &+= 1
                    while i < n {
                        let c = ptr[i]
                        if c == 0x22 { i &+= 1; return true }
                        if c == 0x5C { i &+= 2; if i > n { return false } }
                        else if c < 0x20 { return false }
                        else { i &+= 1 }
                    }
                    return false
                }
                if b == 0x7B || b == 0x5B {
                    let closeByte: UInt8 = (b == 0x7B) ? 0x7D : 0x5D
                    i &+= 1
                    skipWS()
                    if i < n && ptr[i] == closeByte { i &+= 1; return true }
                    while i < n {
                        if b == 0x7B {
                            skipWS()
                            guard i < n && ptr[i] == 0x22 else { return false }
                            guard skipJSONValue(depth: depth + 1) else { return false }
                            skipWS()
                            guard i < n && ptr[i] == 0x3A else { return false }
                            i &+= 1
                        }
                        guard skipJSONValue(depth: depth + 1) else { return false }
                        skipWS()
                        guard i < n else { return false }
                        if ptr[i] == 0x2C { i &+= 1; continue }
                        if ptr[i] == closeByte { i &+= 1; return true }
                        return false
                    }
                    return false
                }
                let start = i
                while i < n {
                    let c = ptr[i]
                    if c == 0x2C || c == 0x7D || c == 0x5D || c == 0x20 || c == 0x0A || c == 0x0D || c == 0x09 { break }
                    i &+= 1
                }
                return i > start
            }
            @inline(__always) func keyEquals(_ start: Int, _ len: Int, _ target: StaticString) -> Bool {
                guard len == target.utf8CodeUnitCount else { return false }
                return memcmp(ptr + start, target.utf8Start, len) == 0
            }

            var seq: UInt64? = nil
            var payload = SSETurnChunkPayload()
            var sawPayload = false
            var sawSegments = false

            func parseObject(allowEnvelope: Bool, out: inout SSETurnChunkPayload) -> Bool {
                skipWS()
                guard i < n, ptr[i] == 0x7B else { return false }
                i &+= 1
                skipWS()
                if i < n, ptr[i] == 0x7D { i &+= 1; return true }
                while i < n {
                    skipWS()
                    guard i < n, ptr[i] == 0x22 else { return false }
                    i &+= 1
                    let keyStart = i
                    while i < n && ptr[i] != 0x22 {
                        if ptr[i] == 0x5C { return false }
                        i &+= 1
                    }
                    guard i < n else { return false }
                    let keyLen = i - keyStart
                    i &+= 1
                    skipWS()
                    guard i < n, ptr[i] == 0x3A else { return false }
                    i &+= 1
                    skipWS()
                    guard i < n else { return false }

                    if allowEnvelope && keyEquals(keyStart, keyLen, "seq") {
                        if ptr[i] == 0x6E { guard parseNull() else { return false }; seq = nil }
                        else { guard let v = parseUInt64() else { return false }; seq = v }
                    } else if allowEnvelope && keyEquals(keyStart, keyLen, "payload") {
                        sawPayload = true
                        var inner = SSETurnChunkPayload()
                        guard parseObject(allowEnvelope: false, out: &inner) else { return false }
                        out = inner
                    } else if keyEquals(keyStart, keyLen, "segments") {
                        sawSegments = true
                        guard skipJSONValue() else { return false }
                    } else if keyEquals(keyStart, keyLen, "botId") {
                        if ptr[i] == 0x6E { guard parseNull() else { return false }; if !sawPayload || !allowEnvelope { out.botId = nil } }
                        else { guard let s = parseString() else { return false }; if !sawPayload || !allowEnvelope { out.botId = s } }
                    } else if keyEquals(keyStart, keyLen, "chunk") {
                        if ptr[i] == 0x6E { guard parseNull() else { return false }; if !sawPayload || !allowEnvelope { out.chunk = nil } }
                        else { guard let s = parseString() else { return false }; if !sawPayload || !allowEnvelope { out.chunk = s } }
                    } else if keyEquals(keyStart, keyLen, "turnId") {
                        if ptr[i] == 0x6E { guard parseNull() else { return false }; if !sawPayload || !allowEnvelope { out.turnId = nil } }
                        else { guard let s = parseString() else { return false }; if !sawPayload || !allowEnvelope { out.turnId = s } }
                    } else if keyEquals(keyStart, keyLen, "sessionId") {
                        if ptr[i] == 0x6E { guard parseNull() else { return false }; if !sawPayload || !allowEnvelope { out.sessionId = nil } }
                        else { guard let s = parseString() else { return false }; if !sawPayload || !allowEnvelope { out.sessionId = s } }
                    } else if keyEquals(keyStart, keyLen, "interimKind") {
                        if ptr[i] == 0x6E { guard parseNull() else { return false }; if !sawPayload || !allowEnvelope { out.interimKind = nil } }
                        else { guard let s = parseString() else { return false }; if !sawPayload || !allowEnvelope { out.interimKind = s } }
                    } else if keyEquals(keyStart, keyLen, "interimText") {
                        if ptr[i] == 0x6E { guard parseNull() else { return false }; if !sawPayload || !allowEnvelope { out.interimText = nil } }
                        else { guard let s = parseString() else { return false }; if !sawPayload || !allowEnvelope { out.interimText = s } }
                    } else if keyEquals(keyStart, keyLen, "segmentSeq") {
                        if ptr[i] == 0x6E { guard parseNull() else { return false }; if !sawPayload || !allowEnvelope { out.segmentSeq = nil } }
                        else { guard let v = parseInt64(), let iv = Int(exactly: v) else { return false }; if !sawPayload || !allowEnvelope { out.segmentSeq = iv } }
                    } else if keyEquals(keyStart, keyLen, "turn") {
                        if ptr[i] == 0x6E { guard parseNull() else { return false }; if !sawPayload || !allowEnvelope { out.turn = nil } }
                        else { guard let v = parseInt64(), let iv = Int(exactly: v) else { return false }; if !sawPayload || !allowEnvelope { out.turn = iv } }
                    } else if keyEquals(keyStart, keyLen, "interimOrder") {
                        if ptr[i] == 0x6E { guard parseNull() else { return false }; if !sawPayload || !allowEnvelope { out.interimOrder = nil } }
                        else { guard let v = parseInt64() else { return false }; if !sawPayload || !allowEnvelope { out.interimOrder = v } }
                    } else if keyEquals(keyStart, keyLen, "startedAt") {
                        if ptr[i] == 0x6E { guard parseNull() else { return false }; if !sawPayload || !allowEnvelope { out.startedAt = nil } }
                        else {
                            guard let v = parseInt64() else { return false }
                            if !sawPayload || !allowEnvelope { out.startedAt = v > 0 ? v : nil }
                        }
                    } else if keyEquals(keyStart, keyLen, "afterMessageId") {
                        if ptr[i] == 0x6E { guard parseNull() else { return false }; if !sawPayload || !allowEnvelope { out.afterMessageId = nil } }
                        else { guard let s = parseString() else { return false }; if !sawPayload || !allowEnvelope { out.afterMessageId = s } }
                    } else if keyEquals(keyStart, keyLen, "textOffset") {
                        if ptr[i] == 0x6E { guard parseNull() else { return false }; if !sawPayload || !allowEnvelope { out.textOffset = nil } }
                        else { guard let v = parseInt64(), let iv = Int(exactly: v) else { return false }; if !sawPayload || !allowEnvelope { out.textOffset = iv } }
                    } else if keyEquals(keyStart, keyLen, "interimOffset") {
                        if ptr[i] == 0x6E { guard parseNull() else { return false }; if !sawPayload || !allowEnvelope { out.interimOffset = nil } }
                        else { guard let v = parseInt64(), let iv = Int(exactly: v) else { return false }; if !sawPayload || !allowEnvelope { out.interimOffset = iv } }
                    } else {
                        guard skipJSONValue() else { return false }
                    }

                    skipWS()
                    guard i < n else { return false }
                    if ptr[i] == 0x2C { i &+= 1; continue }
                    if ptr[i] == 0x7D { i &+= 1; return true }
                    return false
                }
                return false
            }

            guard parseObject(allowEnvelope: true, out: &payload) else { return nil }
            skipWS()
            guard i == n else { return nil }
            return DecodedSSEFrame(seq: seq, epoch: nil, latestSeq: nil, event: .turnChunk(payload, rawSegmentsData: sawSegments ? rawData : nil))
        }
    }
    static func decodeTurnChunkSegments(from rawData: Data) -> [LiveTurnSegment]? { sharedDecoderLock.lock(); defer { sharedDecoderLock.unlock() }; return (try? sharedDecoder.decode(SSEEnvelope<SSETurnChunkSegmentsOnly>.self, from: rawData))?.payload.segments }

    /// Zero-JSONDecoder UTF-8 fast path for `tool_use` SSE frames (falls back to JSONDecoder if `segments` or `plan` is present).
    static func fastDecodeToolUse(from rawData: Data) -> DecodedSSEFrame? {
        rawData.withUnsafeBytes { rawBuf -> DecodedSSEFrame? in
            guard let ptr = rawBuf.bindMemory(to: UInt8.self).baseAddress else { return nil }
            let n = rawBuf.count
            var i = 0
            @inline(__always) func skipWS() {
                while i < n {
                    let b = ptr[i]
                    if b == 0x20 || b == 0x09 || b == 0x0A || b == 0x0D { i &+= 1 } else { break }
                }
            }
            @inline(__always) func parseNull() -> Bool {
                guard i &+ 4 <= n, ptr[i] == 0x6E, ptr[i &+ 1] == 0x75, ptr[i &+ 2] == 0x6C, ptr[i &+ 3] == 0x6C else { return false }
                i &+= 4; return true
            }
            @inline(__always) func parseString() -> String? {
                guard i < n, ptr[i] == 0x22 else { return nil }
                i &+= 1
                let start = i
                var hasEscape = false
                var closed = false
                while i < n {
                    let b = ptr[i]
                    if b == 0x22 {
                        let end = i
                        i &+= 1
                        if !hasEscape {
                            return String(decoding: UnsafeBufferPointer(start: ptr + start, count: end - start), as: UTF8.self)
                        }
                        closed = true
                        break
                    }
                    if b == 0x5C { hasEscape = true; i &+= 2; if i > n { return nil }; continue }
                    if b < 0x20 { return nil }
                    i &+= 1
                }
                guard closed && hasEscape else { return nil }
                let end = i - 1
                var out: [UInt8] = []
                out.reserveCapacity(end - start)
                var p = start
                while p < end {
                    let b = ptr[p]
                    if b == 0x5C {
                        p &+= 1
                        guard p < end else { return nil }
                        switch ptr[p] {
                        case 0x22: out.append(0x22)
                        case 0x5C: out.append(0x5C)
                        case 0x2F: out.append(0x2F)
                        case 0x62: out.append(0x08)
                        case 0x66: out.append(0x0C)
                        case 0x6E: out.append(0x0A)
                        case 0x72: out.append(0x0D)
                        case 0x74: out.append(0x09)
                        default: return nil
                        }
                        p &+= 1
                    } else {
                        out.append(b)
                        p &+= 1
                    }
                }
                return String(decoding: out, as: UTF8.self)
            }
            @inline(__always) func parseUInt64() -> UInt64? {
                guard i < n else { return nil }
                let b0 = ptr[i]
                guard b0 >= 0x30 && b0 <= 0x39 else { return nil }
                var val: UInt64 = UInt64(b0 &- 0x30)
                i &+= 1
                while i < n {
                    let b = ptr[i]
                    if b >= 0x30 && b <= 0x39 {
                        let (mul, o1) = val.multipliedReportingOverflow(by: 10)
                        let (add, o2) = mul.addingReportingOverflow(UInt64(b &- 0x30))
                        if o1 || o2 { return nil }
                        val = add
                        i &+= 1
                    } else if b == 0x2E || b == 0x65 || b == 0x45 {
                        return nil
                    } else {
                        break
                    }
                }
                return val
            }
            @inline(__always) func parseInt64() -> Int64? {
                guard i < n else { return nil }
                var neg = false
                if ptr[i] == 0x2D { neg = true; i &+= 1 }
                guard let u = parseUInt64() else { return nil }
                if neg {
                    if u == UInt64(Int64.max) &+ 1 { return Int64.min }
                    guard u <= UInt64(Int64.max) else { return nil }
                    return -Int64(u)
                }
                guard u <= UInt64(Int64.max) else { return nil }
                return Int64(u)
            }
            @inline(__always) func parseStringArray() -> [String]? {
                guard i < n, ptr[i] == 0x5B else { return nil }
                i &+= 1
                skipWS()
                var arr: [String] = []
                if i < n && ptr[i] == 0x5D { i &+= 1; return arr }
                arr.reserveCapacity(8)
                while i < n {
                    skipWS()
                    guard let s = parseString() else { return nil }
                    arr.append(s)
                    skipWS()
                    guard i < n else { return nil }
                    if ptr[i] == 0x2C { i &+= 1; continue }
                    if ptr[i] == 0x5D { i &+= 1; return arr }
                    return nil
                }
                return nil
            }
            func skipJSONValue(depth: Int = 0) -> Bool {
                guard depth < 8 else { return false }
                skipWS()
                guard i < n else { return false }
                let b = ptr[i]
                if b == 0x22 { return parseString() != nil }
                if b == 0x7B {
                    i &+= 1; skipWS()
                    if i < n && ptr[i] == 0x7D { i &+= 1; return true }
                    while i < n {
                        skipWS(); guard parseString() != nil else { return false }
                        skipWS(); guard i < n && ptr[i] == 0x3A else { return false }; i &+= 1
                        guard skipJSONValue(depth: depth + 1) else { return false }
                        skipWS(); guard i < n else { return false }
                        if ptr[i] == 0x2C { i &+= 1; continue }
                        if ptr[i] == 0x7D { i &+= 1; return true }
                        return false
                    }
                    return false
                }
                if b == 0x5B {
                    i &+= 1; skipWS()
                    if i < n && ptr[i] == 0x5D { i &+= 1; return true }
                    while i < n {
                        guard skipJSONValue(depth: depth + 1) else { return false }
                        skipWS(); guard i < n else { return false }
                        if ptr[i] == 0x2C { i &+= 1; continue }
                        if ptr[i] == 0x5D { i &+= 1; return true }
                        return false
                    }
                    return false
                }
                if b == 0x74 { guard i &+ 4 <= n, ptr[i &+ 1] == 0x72, ptr[i &+ 2] == 0x75, ptr[i &+ 3] == 0x65 else { return false }; i &+= 4; return true }
                if b == 0x66 { guard i &+ 5 <= n, ptr[i &+ 1] == 0x61, ptr[i &+ 2] == 0x6C, ptr[i &+ 3] == 0x73, ptr[i &+ 4] == 0x65 else { return false }; i &+= 5; return true }
                if b == 0x6E { return parseNull() }
                if b == 0x2D || (b >= 0x30 && b <= 0x39) {
                    i &+= 1
                    while i < n {
                        let c = ptr[i]
                        if (c >= 0x30 && c <= 0x39) || c == 0x2E || c == 0x65 || c == 0x45 || c == 0x2B || c == 0x2D { i &+= 1 } else { break }
                    }
                    return true
                }
                return false
            }
            @inline(__always) func keyEquals(_ start: Int, _ len: Int, _ target: StaticString) -> Bool {
                guard len == target.utf8CodeUnitCount else { return false }
                return memcmp(ptr + start, target.utf8Start, len) == 0
            }
            @inline(__always) func parseFlexEpochMs() -> (ok: Bool, value: Int64?) {
                if ptr[i] == 0x6E { return (parseNull(), nil) }
                if ptr[i] == 0x22 {
                    guard let s = parseString() else { return (false, nil) }
                    return (true, parseFlexibleEpochMsString(s))
                }
                if let v = parseInt64() { return (true, v) }
                return (false, nil)
            }

            var envSeq: UInt64? = nil
            var payload = SSEToolUsePayload()
            var sawPayload = false

            func parseObject(allowEnvelope: Bool, out: inout SSEToolUsePayload) -> Bool {
                skipWS()
                guard i < n, ptr[i] == 0x7B else { return false }
                i &+= 1
                skipWS()
                if i < n && ptr[i] == 0x7D { i &+= 1; return true }
                while i < n {
                    skipWS()
                    guard i < n, ptr[i] == 0x22 else { return false }
                    let keyStart = i &+ 1
                    var keyEnd = keyStart
                    while keyEnd < n && ptr[keyEnd] != 0x22 {
                        if ptr[keyEnd] == 0x5C { return false }
                        keyEnd &+= 1
                    }
                    guard keyEnd < n else { return false }
                    let keyLen = keyEnd - keyStart
                    i = keyEnd &+ 1
                    skipWS()
                    guard i < n, ptr[i] == 0x3A else { return false }
                    i &+= 1
                    skipWS()
                    guard i < n else { return false }

                    if allowEnvelope && keyEquals(keyStart, keyLen, "payload") {
                        var inner = SSEToolUsePayload()
                        guard parseObject(allowEnvelope: false, out: &inner) else { return false }
                        out = inner
                        sawPayload = true
                    } else if keyEquals(keyStart, keyLen, "segments") || keyEquals(keyStart, keyLen, "plan") {
                        if ptr[i] == 0x6E {
                            guard parseNull() else { return false }
                        } else {
                            return false // fallback to JSONDecoder for nested segments/plan
                        }
                    } else if keyEquals(keyStart, keyLen, "seq") {
                        if ptr[i] == 0x6E {
                            guard parseNull() else { return false }
                        } else if allowEnvelope {
                            guard let v = parseInt64() else { return false }
                            if v >= 0 { envSeq = UInt64(v) }
                            if !sawPayload, let iv = Int(exactly: v) { out.seq = iv }
                        } else {
                            guard let v = parseInt64(), let iv = Int(exactly: v) else { return false }
                            out.seq = iv
                        }
                    } else if keyEquals(keyStart, keyLen, "botId") {
                        if ptr[i] == 0x6E { guard parseNull() else { return false }; if !sawPayload || !allowEnvelope { out.botId = nil } }
                        else { guard let s = parseString() else { return false }; if !sawPayload || !allowEnvelope { out.botId = s } }
                    } else if keyEquals(keyStart, keyLen, "tool") {
                        if ptr[i] == 0x6E { guard parseNull() else { return false }; if !sawPayload || !allowEnvelope { out.tool = nil } }
                        else { guard let s = parseString() else { return false }; if !sawPayload || !allowEnvelope { out.tool = s } }
                    } else if keyEquals(keyStart, keyLen, "turnId") {
                        if ptr[i] == 0x6E { guard parseNull() else { return false }; if !sawPayload || !allowEnvelope { out.turnId = nil } }
                        else { guard let s = parseString() else { return false }; if !sawPayload || !allowEnvelope { out.turnId = s } }
                    } else if keyEquals(keyStart, keyLen, "sessionId") {
                        if ptr[i] == 0x6E { guard parseNull() else { return false }; if !sawPayload || !allowEnvelope { out.sessionId = nil } }
                        else { guard let s = parseString() else { return false }; if !sawPayload || !allowEnvelope { out.sessionId = s } }
                    } else if keyEquals(keyStart, keyLen, "interimKind") {
                        if ptr[i] == 0x6E { guard parseNull() else { return false }; if !sawPayload || !allowEnvelope { out.interimKind = nil } }
                        else { guard let s = parseString() else { return false }; if !sawPayload || !allowEnvelope { out.interimKind = s } }
                    } else if keyEquals(keyStart, keyLen, "interimText") {
                        if ptr[i] == 0x6E { guard parseNull() else { return false }; if !sawPayload || !allowEnvelope { out.interimText = nil } }
                        else { guard let s = parseString() else { return false }; if !sawPayload || !allowEnvelope { out.interimText = s } }
                    } else if keyEquals(keyStart, keyLen, "tools") {
                        if ptr[i] == 0x6E { guard parseNull() else { return false }; if !sawPayload || !allowEnvelope { out.tools = nil } }
                        else { guard let arr = parseStringArray() else { return false }; if !sawPayload || !allowEnvelope { out.tools = arr } }
                    } else if keyEquals(keyStart, keyLen, "order") {
                        if ptr[i] == 0x6E { guard parseNull() else { return false }; if !sawPayload || !allowEnvelope { out.order = nil } }
                        else { guard let v = parseInt64() else { return false }; if !sawPayload || !allowEnvelope { out.order = v } }
                    } else if keyEquals(keyStart, keyLen, "turn") {
                        if ptr[i] == 0x6E { guard parseNull() else { return false }; if !sawPayload || !allowEnvelope { out.turn = nil } }
                        else { guard let v = parseInt64(), let iv = Int(exactly: v) else { return false }; if !sawPayload || !allowEnvelope { out.turn = iv } }
                    } else if keyEquals(keyStart, keyLen, "toolCount") {
                        if ptr[i] == 0x6E { guard parseNull() else { return false }; if !sawPayload || !allowEnvelope { out.toolCount = nil } }
                        else { guard let v = parseInt64(), let iv = Int(exactly: v) else { return false }; if !sawPayload || !allowEnvelope { out.toolCount = iv } }
                    } else if keyEquals(keyStart, keyLen, "segmentSeq") {
                        if ptr[i] == 0x6E { guard parseNull() else { return false }; if !sawPayload || !allowEnvelope { out.segmentSeq = nil } }
                        else { guard let v = parseInt64(), let iv = Int(exactly: v) else { return false }; if !sawPayload || !allowEnvelope { out.segmentSeq = iv } }
                    } else if keyEquals(keyStart, keyLen, "interimOrder") {
                        if ptr[i] == 0x6E { guard parseNull() else { return false }; if !sawPayload || !allowEnvelope { out.interimOrder = nil } }
                        else { guard let v = parseInt64() else { return false }; if !sawPayload || !allowEnvelope { out.interimOrder = v } }
                    } else if keyEquals(keyStart, keyLen, "createdAt") {
                        let parsed = parseFlexEpochMs()
                        guard parsed.ok else { return false }
                        if !sawPayload || !allowEnvelope { out.createdAt = parsed.value }
                    } else if keyEquals(keyStart, keyLen, "startedAt") {
                        let parsed = parseFlexEpochMs()
                        guard parsed.ok else { return false }
                        if !sawPayload || !allowEnvelope { out.startedAt = parsed.value }
                    } else if keyEquals(keyStart, keyLen, "afterMessageId") {
                        if ptr[i] == 0x6E { guard parseNull() else { return false }; if !sawPayload || !allowEnvelope { out.afterMessageId = nil } }
                        else { guard let s = parseString() else { return false }; if !sawPayload || !allowEnvelope { out.afterMessageId = s } }
                    } else if keyEquals(keyStart, keyLen, "textOffset") {
                        if ptr[i] == 0x6E { guard parseNull() else { return false }; if !sawPayload || !allowEnvelope { out.textOffset = nil } }
                        else { guard let v = parseInt64(), let iv = Int(exactly: v) else { return false }; if !sawPayload || !allowEnvelope { out.textOffset = iv } }
                    } else if keyEquals(keyStart, keyLen, "interimOffset") {
                        if ptr[i] == 0x6E { guard parseNull() else { return false }; if !sawPayload || !allowEnvelope { out.interimOffset = nil } }
                        else { guard let v = parseInt64(), let iv = Int(exactly: v) else { return false }; if !sawPayload || !allowEnvelope { out.interimOffset = iv } }
                    } else {
                        guard skipJSONValue() else { return false }
                    }

                    skipWS()
                    guard i < n else { return false }
                    if ptr[i] == 0x2C { i &+= 1; continue }
                    if ptr[i] == 0x7D { i &+= 1; return true }
                    return false
                }
                return false
            }

            guard parseObject(allowEnvelope: true, out: &payload) else { return nil }
            skipWS()
            guard i == n else { return nil }
            return DecodedSSEFrame(seq: envSeq, epoch: nil, latestSeq: nil, event: .toolUse(payload))
        }
    }

    /// Zero-JSONDecoder UTF-8 fast path for `task_tool_use` SSE frames.
    static func fastDecodeTaskToolUse(from rawData: Data) -> DecodedSSEFrame? {
        rawData.withUnsafeBytes { rawBuf -> DecodedSSEFrame? in
            guard let ptr = rawBuf.bindMemory(to: UInt8.self).baseAddress else { return nil }
            let n = rawBuf.count
            var i = 0
            @inline(__always) func skipWS() {
                while i < n {
                    let b = ptr[i]
                    if b == 0x20 || b == 0x09 || b == 0x0A || b == 0x0D { i &+= 1 } else { break }
                }
            }
            @inline(__always) func parseNull() -> Bool {
                guard i &+ 4 <= n, ptr[i] == 0x6E, ptr[i &+ 1] == 0x75, ptr[i &+ 2] == 0x6C, ptr[i &+ 3] == 0x6C else { return false }
                i &+= 4; return true
            }
            @inline(__always) func parseString() -> String? {
                guard i < n, ptr[i] == 0x22 else { return nil }
                i &+= 1
                let start = i
                var hasEscape = false
                var closed = false
                while i < n {
                    let b = ptr[i]
                    if b == 0x22 {
                        let end = i
                        i &+= 1
                        if !hasEscape {
                            return String(decoding: UnsafeBufferPointer(start: ptr + start, count: end - start), as: UTF8.self)
                        }
                        closed = true
                        break
                    }
                    if b == 0x5C { hasEscape = true; i &+= 2; if i > n { return nil }; continue }
                    if b < 0x20 { return nil }
                    i &+= 1
                }
                guard closed && hasEscape else { return nil }
                let end = i - 1
                var out: [UInt8] = []
                out.reserveCapacity(end - start)
                var p = start
                while p < end {
                    let b = ptr[p]
                    if b == 0x5C {
                        p &+= 1
                        guard p < end else { return nil }
                        switch ptr[p] {
                        case 0x22: out.append(0x22)
                        case 0x5C: out.append(0x5C)
                        case 0x2F: out.append(0x2F)
                        case 0x62: out.append(0x08)
                        case 0x66: out.append(0x0C)
                        case 0x6E: out.append(0x0A)
                        case 0x72: out.append(0x0D)
                        case 0x74: out.append(0x09)
                        default: return nil
                        }
                        p &+= 1
                    } else {
                        out.append(b)
                        p &+= 1
                    }
                }
                return String(decoding: out, as: UTF8.self)
            }
            @inline(__always) func parseUInt64() -> UInt64? {
                guard i < n else { return nil }
                let b0 = ptr[i]
                guard b0 >= 0x30 && b0 <= 0x39 else { return nil }
                var val: UInt64 = UInt64(b0 &- 0x30)
                i &+= 1
                while i < n {
                    let b = ptr[i]
                    if b >= 0x30 && b <= 0x39 {
                        let (mul, o1) = val.multipliedReportingOverflow(by: 10)
                        let (add, o2) = mul.addingReportingOverflow(UInt64(b &- 0x30))
                        if o1 || o2 { return nil }
                        val = add
                        i &+= 1
                    } else if b == 0x2E || b == 0x65 || b == 0x45 {
                        return nil
                    } else {
                        break
                    }
                }
                return val
            }
            @inline(__always) func parseInt64() -> Int64? {
                guard i < n else { return nil }
                var neg = false
                if ptr[i] == 0x2D { neg = true; i &+= 1 }
                guard let u = parseUInt64() else { return nil }
                if neg {
                    if u == UInt64(Int64.max) &+ 1 { return Int64.min }
                    guard u <= UInt64(Int64.max) else { return nil }
                    return -Int64(u)
                }
                guard u <= UInt64(Int64.max) else { return nil }
                return Int64(u)
            }
            @inline(__always) func parseStringArray() -> [String]? {
                guard i < n, ptr[i] == 0x5B else { return nil }
                i &+= 1
                skipWS()
                var arr: [String] = []
                if i < n && ptr[i] == 0x5D { i &+= 1; return arr }
                arr.reserveCapacity(8)
                while i < n {
                    skipWS()
                    guard let s = parseString() else { return nil }
                    arr.append(s)
                    skipWS()
                    guard i < n else { return nil }
                    if ptr[i] == 0x2C { i &+= 1; continue }
                    if ptr[i] == 0x5D { i &+= 1; return arr }
                    return nil
                }
                return nil
            }
            func skipJSONValue(depth: Int = 0) -> Bool {
                guard depth < 8 else { return false }
                skipWS()
                guard i < n else { return false }
                let b = ptr[i]
                if b == 0x22 { return parseString() != nil }
                if b == 0x7B {
                    i &+= 1; skipWS()
                    if i < n && ptr[i] == 0x7D { i &+= 1; return true }
                    while i < n {
                        skipWS(); guard parseString() != nil else { return false }
                        skipWS(); guard i < n && ptr[i] == 0x3A else { return false }; i &+= 1
                        guard skipJSONValue(depth: depth + 1) else { return false }
                        skipWS(); guard i < n else { return false }
                        if ptr[i] == 0x2C { i &+= 1; continue }
                        if ptr[i] == 0x7D { i &+= 1; return true }
                        return false
                    }
                    return false
                }
                if b == 0x5B {
                    i &+= 1; skipWS()
                    if i < n && ptr[i] == 0x5D { i &+= 1; return true }
                    while i < n {
                        guard skipJSONValue(depth: depth + 1) else { return false }
                        skipWS(); guard i < n else { return false }
                        if ptr[i] == 0x2C { i &+= 1; continue }
                        if ptr[i] == 0x5D { i &+= 1; return true }
                        return false
                    }
                    return false
                }
                if b == 0x74 { guard i &+ 4 <= n, ptr[i &+ 1] == 0x72, ptr[i &+ 2] == 0x75, ptr[i &+ 3] == 0x65 else { return false }; i &+= 4; return true }
                if b == 0x66 { guard i &+ 5 <= n, ptr[i &+ 1] == 0x61, ptr[i &+ 2] == 0x6C, ptr[i &+ 3] == 0x73, ptr[i &+ 4] == 0x65 else { return false }; i &+= 5; return true }
                if b == 0x6E { return parseNull() }
                if b == 0x2D || (b >= 0x30 && b <= 0x39) {
                    i &+= 1
                    while i < n {
                        let c = ptr[i]
                        if (c >= 0x30 && c <= 0x39) || c == 0x2E || c == 0x65 || c == 0x45 || c == 0x2B || c == 0x2D { i &+= 1 } else { break }
                    }
                    return true
                }
                return false
            }
            @inline(__always) func keyEquals(_ start: Int, _ len: Int, _ target: StaticString) -> Bool {
                guard len == target.utf8CodeUnitCount else { return false }
                return memcmp(ptr + start, target.utf8Start, len) == 0
            }

            var envSeq: UInt64? = nil
            var payload = SSETaskToolUsePayload()
            var sawPayload = false

            func parseObject(allowEnvelope: Bool, out: inout SSETaskToolUsePayload) -> Bool {
                skipWS()
                guard i < n, ptr[i] == 0x7B else { return false }
                i &+= 1
                skipWS()
                if i < n && ptr[i] == 0x7D { i &+= 1; return true }
                while i < n {
                    skipWS()
                    guard i < n, ptr[i] == 0x22 else { return false }
                    let keyStart = i &+ 1
                    var keyEnd = keyStart
                    while keyEnd < n && ptr[keyEnd] != 0x22 {
                        if ptr[keyEnd] == 0x5C { return false }
                        keyEnd &+= 1
                    }
                    guard keyEnd < n else { return false }
                    let keyLen = keyEnd - keyStart
                    i = keyEnd &+ 1
                    skipWS()
                    guard i < n, ptr[i] == 0x3A else { return false }
                    i &+= 1
                    skipWS()
                    guard i < n else { return false }

                    if allowEnvelope && keyEquals(keyStart, keyLen, "payload") {
                        var inner = SSETaskToolUsePayload()
                        guard parseObject(allowEnvelope: false, out: &inner) else { return false }
                        out = inner
                        sawPayload = true
                    } else if keyEquals(keyStart, keyLen, "seq") {
                        if ptr[i] == 0x6E {
                            guard parseNull() else { return false }
                        } else if allowEnvelope {
                            guard let v = parseInt64() else { return false }
                            if v >= 0 { envSeq = UInt64(v) }
                            if !sawPayload { out.seq = v }
                        } else {
                            guard let v = parseInt64() else { return false }
                            out.seq = v
                        }
                    } else if keyEquals(keyStart, keyLen, "taskId") {
                        if ptr[i] == 0x6E { guard parseNull() else { return false }; if !sawPayload || !allowEnvelope { out.taskId = nil } }
                        else { guard let s = parseString() else { return false }; if !sawPayload || !allowEnvelope { out.taskId = s } }
                    } else if keyEquals(keyStart, keyLen, "tool") {
                        if ptr[i] == 0x6E { guard parseNull() else { return false }; if !sawPayload || !allowEnvelope { out.tool = nil } }
                        else { guard let s = parseString() else { return false }; if !sawPayload || !allowEnvelope { out.tool = s } }
                    } else if keyEquals(keyStart, keyLen, "botId") {
                        if ptr[i] == 0x6E { guard parseNull() else { return false }; if !sawPayload || !allowEnvelope { out.botId = nil } }
                        else { guard let s = parseString() else { return false }; if !sawPayload || !allowEnvelope { out.botId = s } }
                    } else if keyEquals(keyStart, keyLen, "tools") {
                        if ptr[i] == 0x6E { guard parseNull() else { return false }; if !sawPayload || !allowEnvelope { out.tools = nil } }
                        else { guard let arr = parseStringArray() else { return false }; if !sawPayload || !allowEnvelope { out.tools = arr } }
                    } else if keyEquals(keyStart, keyLen, "createdAt") {
                        if ptr[i] == 0x6E {
                            guard parseNull() else { return false }
                            if !sawPayload || !allowEnvelope { out.createdAt = nil }
                        } else if ptr[i] == 0x22 {
                            guard let s = parseString() else { return false }
                            let trimmed = fastTrimWhitespace(s)
                            let resolved: String?
                            if trimmed.isEmpty { resolved = nil }
                            else if let ms = Int64(trimmed), ms > 0 { resolved = formatISO(Date(timeIntervalSince1970: Double(ms) / 1000.0)) }
                            else { resolved = trimmed }
                            if !sawPayload || !allowEnvelope { out.createdAt = resolved }
                        } else {
                            guard let ms = parseInt64() else { return false }
                            let resolved = ms > 0 ? formatISO(Date(timeIntervalSince1970: Double(ms) / 1000.0)) : nil
                            if !sawPayload || !allowEnvelope { out.createdAt = resolved }
                        }
                    } else {
                        guard skipJSONValue() else { return false }
                    }

                    skipWS()
                    guard i < n else { return false }
                    if ptr[i] == 0x2C { i &+= 1; continue }
                    if ptr[i] == 0x7D { i &+= 1; return true }
                    return false
                }
                return false
            }

            guard parseObject(allowEnvelope: true, out: &payload) else { return nil }
            skipWS()
            guard i == n else { return nil }
            return DecodedSSEFrame(seq: envSeq, epoch: nil, latestSeq: nil, event: .taskToolUse(payload))
        }
    }

    /// Each event branch decodes in its own `@inline(never)` leaf frame so Debug (`-Onone`)
    /// builds do not merge all 38 `SSEEnvelope<T>` stack slots into one >512 KB frame on
    /// Swift Concurrency cooperative worker threads (which causes SIGBUS in `___chkstk_darwin`).
    @inline(never)
    private static func decodeFrame<T: Decodable>(
        _ type: T.Type,
        from rawData: Data,
        using decoder: JSONDecoder,
        build: (SSEEnvelope<T>) -> DecodedSSEFrame
    ) -> DecodedSSEFrame? {
        guard let env = try? decoder.decode(SSEEnvelope<T>.self, from: rawData) else { return nil }
        return build(env)
    }

    @inline(never)
    private static func decodeOptionalEmpty(
        from rawData: Data,
        using decoder: JSONDecoder,
        event: DecodedSSEEvent
    ) -> DecodedSSEFrame {
        let env = try? decoder.decode(SSEEnvelope<EmptySSEPayload>.self, from: rawData)
        return DecodedSSEFrame(seq: env?.seq, epoch: nil, latestSeq: nil, event: event)
    }

    @inline(never)
    private static func decodeMessageOrBot(event: String, rawData: Data, decoder: JSONDecoder) -> DecodedSSEFrame? {
        switch event {
        case "message":
            return decodeFrame(ChatMessage.self, from: rawData, using: decoder) { env in
                guard let bid = env.payload.botId, !bid.isEmpty else { return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .ignored) }
                return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .message(botId: bid, message: env.payload))
            }
        case "message_updated":
            return decodeFrame(ChatMessage.self, from: rawData, using: decoder) { env in
                guard let bid = env.payload.botId, !bid.isEmpty else { return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .ignored) }
                return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .messageUpdated(botId: bid, message: env.payload))
            }
        case "bot_status":
            return decodeFrame(BotStatus.self, from: rawData, using: decoder) { env in
                DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .botStatus(env.payload))
            }
        case "bot_read":
            return decodeFrame(BotReadPayload.self, from: rawData, using: decoder) { env in
                guard !env.payload.botId.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
                    return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .ignored)
                }
                return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .botRead(env.payload))
            }
        case "bot_pinned_artifacts":
            return decodeFrame(PinnedArtifactsResp.self, from: rawData, using: decoder) { env in
                guard !env.payload.botId.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
                    return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .ignored)
                }
                return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .botPinnedArtifacts(env.payload))
            }
        case "composer_prediction":
            return decodeFrame(ComposerPrediction.self, from: rawData, using: decoder) { env in
                DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .composerPrediction(env.payload))
            }
        case "live_usage":
            return decodeFrame(SSELiveUsagePayload.self, from: rawData, using: decoder) { env in
                DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .liveUsage(env.payload))
            }
        case "tool_use":
            if let fast = fastDecodeToolUse(from: rawData) {
                return fast
            }
            return decodeFrame(SSEToolUsePayload.self, from: rawData, using: decoder) { env in
                DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .toolUse(env.payload))
            }
        case "turn_chunk":
            if let fast = fastDecodeTurnChunk(from: rawData) {
                return fast
            }
            return decodeFrame(SSETurnChunkPayload.self, from: rawData, using: decoder) { env in
                let rawSegs: Data? = hasSegmentsKey(rawData) ? rawData : nil
                return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .turnChunk(env.payload, rawSegmentsData: rawSegs))
            }
        case "turn_plan":
            return decodeFrame(SSETurnPlanPayload.self, from: rawData, using: decoder) { env in
                DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .turnPlan(env.payload))
            }
        case "turn_retry":
            return decodeFrame(SSETurnRetryPayload.self, from: rawData, using: decoder) { env in
                DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .turnRetry(env.payload))
            }
        case "turn_steered":
            return decodeFrame(SSETurnSteeredPayload.self, from: rawData, using: decoder) { env in
                DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .turnSteered(env.payload))
            }
        case "bot_created":
            return decodeFrame(BotStatus.self, from: rawData, using: decoder) { env in
                DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .botCreated(env.payload))
            }
        case "bot_deleted":
            return decodeFrame(SSEBotIdPayload.self, from: rawData, using: decoder) { env in
                if let bid = env.payload.id ?? env.payload.botId, !bid.isEmpty {
                    return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .botDeleted(bid))
                }
                return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .ignored)
            }
        case "bot_trash_updated":
            return decodeOptionalEmpty(from: rawData, using: decoder, event: .botTrashUpdated)
        default:
            return nil
        }
    }

    @inline(never)
    private static func decodeMeshAndWorkspace(event: String, rawData: Data, decoder: JSONDecoder) -> DecodedSSEFrame? {
        switch event {
        case "nodes_changed":
            return decodeFrame(SSENodesPayload.self, from: rawData, using: decoder) { env in
                if let list = env.payload.nodes { return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .nodesChanged(list)) }
                return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .ignored)
            }
        case "mesh_join_request":
            return decodeFrame(LANJoinRequestView.self, from: rawData, using: decoder) { env in
                DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .meshJoinRequest(env.payload))
            }
        case "mesh_join_request_resolved":
            return decodeFrame(SSEBotIdPayload.self, from: rawData, using: decoder) { env in
                if let id = env.payload.id, !id.isEmpty { return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .meshJoinRequestResolved(id)) }
                return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .ignored)
            }
        case "mesh_invite_used":
            return decodeFrame(MeshInviteUsedEvent.self, from: rawData, using: decoder) { env in
                DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .meshInviteUsed(env.payload))
            }
        case "projects_changed", "project_updated", "project_synced":
            return decodeFrame(SSEProjectEventPayload.self, from: rawData, using: decoder) { env in
                let pid = env.payload.projectId ?? env.payload.id ?? ""
                let act = env.payload.action ?? ""
                return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .projectChanged(projectId: pid, action: act))
            }
        case "vault_updated":
            return decodeOptionalEmpty(from: rawData, using: decoder, event: .vaultUpdated)
        case "desktop_target":
            return decodeFrame(ActiveDesktopTarget.self, from: rawData, using: decoder) { env in
                DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .desktopTarget(env.payload))
            }
        case "stage_open":
            return decodeFrame(StageOpenEvent.self, from: rawData, using: decoder) { env in
                DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .stageOpen(env.payload))
            }
        case "terminal_updated":
            return decodeFrame(TerminalSession.self, from: rawData, using: decoder) { env in
                DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .terminalUpdated(env.payload))
            }
        case "terminal_closed":
            return decodeFrame(TerminalSession.self, from: rawData, using: decoder) { env in
                DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .terminalClosed(env.payload))
            }
        case "mesh_device_revoked":
            struct DeviceIDPayload: Decodable { let id: String? }
            return decodeFrame(DeviceIDPayload.self, from: rawData, using: decoder) { env in
                DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .meshDeviceRevoked(env.payload.id ?? ""))
            }
        case "takeover":
            return decodeFrame(SSEItemsPayload<TakeoverRequest>.self, from: rawData, using: decoder) { env in
                DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .takeover(env.payload.items ?? []))
            }
        case "questions":
            return decodeFrame(SSEItemsPayload<PendingQuestion>.self, from: rawData, using: decoder) { env in
                DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .questions(env.payload.items ?? []))
            }
        case "secret_requests":
            return decodeFrame(SSEItemsPayload<PendingSecretRequest>.self, from: rawData, using: decoder) { env in
                DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .secretRequests(env.payload.items ?? []))
            }
        case "approvals":
            return decodeFrame(SSEItemsPayload<PendingApproval>.self, from: rawData, using: decoder) { env in
                DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .approvals(env.payload.items ?? []))
            }
        default:
            return nil
        }
    }

    @inline(never)
    private static func decodeWorkflowAndTasks(event: String, rawData: Data, decoder: JSONDecoder) -> DecodedSSEFrame? {
        switch event {
        case "routine_updated":
            return decodeFrame(SSEBotIdPayload.self, from: rawData, using: decoder) { env in
                if let bid = env.payload.botId, !bid.isEmpty { return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .routineUpdated(botId: bid)) }
                return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .ignored)
            }
        case "routine_run":
            return decodeFrame(SSERoutineRunPayload.self, from: rawData, using: decoder) { env in
                DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .routineRun(botId: env.payload.botId ?? "", run: env.payload.run))
            }
        case "settings_changed":
            return decodeOptionalEmpty(from: rawData, using: decoder, event: .settingsChanged)
        case "cluster_status", "cluster_handback", "sync_conflict_resolved":
            return decodeOptionalEmpty(from: rawData, using: decoder, event: .clusterStatusChanged)
        case "primary_host_offline_alerts":
            struct AlertsPayload: Decodable { var alerts: [PrimaryHostOfflineAlert]? }
            return decodeFrame(AlertsPayload.self, from: rawData, using: decoder) { env in
                DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .primaryHostOfflineAlerts(env.payload.alerts ?? []))
            }
        case "system_alerts":
            struct SystemAlertsPayload: Decodable { var alerts: [SystemAlert]? }
            return decodeFrame(SystemAlertsPayload.self, from: rawData, using: decoder) { env in
                DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .systemAlerts(env.payload.alerts ?? []))
            }
        case "task_created":
            return decodeFrame(BotTask.self, from: rawData, using: decoder) { env in
                DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .taskCreated(env.payload))
            }
        case "task_updated":
            return decodeFrame(BotTask.self, from: rawData, using: decoder) { env in
                DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .taskUpdated(env.payload))
            }
        case "task_event":
            return decodeFrame(BotTaskEvent.self, from: rawData, using: decoder) { env in
                DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .taskEvent(env.payload))
            }
        case "task_completed":
            return decodeFrame(BotTask.self, from: rawData, using: decoder) { env in
                DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .taskCompleted(env.payload))
            }
        case "task_chunk":
            if let fast = fastDecodeTaskChunk(from: rawData) {
                return fast
            }
            return decodeFrame(SSETaskChunkPayload.self, from: rawData, using: decoder) { env in
                if let tid = env.payload.taskId, let ch = env.payload.chunk, !ch.isEmpty {
                    return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .taskChunk(taskId: tid, chunk: ch))
                }
                return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .ignored)
            }
        case "task_tool_use":
            if let fast = fastDecodeTaskToolUse(from: rawData) {
                return fast
            }
            return decodeFrame(SSETaskToolUsePayload.self, from: rawData, using: decoder) { env in
                DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .taskToolUse(env.payload))
            }
        case "ripple_created", "ripple_updated":
            return decodeFrame(Ripple.self, from: rawData, using: decoder) { env in
                DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .rippleUpdated(env.payload))
            }
        case "ripple_post":
            return decodeFrame(RipplePost.self, from: rawData, using: decoder) { env in
                DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .ripplePost(env.payload))
            }
        case "wakeup_updated":
            return decodeFrame(SSEWakeupUpdatedPayload.self, from: rawData, using: decoder) { env in
                let kind = fastTrimWhitespace(env.payload.targetKind ?? "")
                let tid = fastTrimWhitespace(env.payload.targetId ?? "")
                guard !kind.isEmpty, !tid.isEmpty else {
                    return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .ignored)
                }
                return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .wakeupUpdated(targetKind: kind, targetId: tid, wakeups: env.payload.wakeups ?? []))
            }
        default:
            return nil
        }
    }

    @inline(never)
    private static func decodeSystemEvents(event: String, rawData: Data, decoder: JSONDecoder) -> DecodedSSEFrame? {
        switch event {
        case "update_status":
            return decodeFrame(UpdateStatus.self, from: rawData, using: decoder) { env in
                DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .updateStatus(env.payload))
            }
        case "local_embed_status":
            return decodeFrame(LocalEmbedStatus.self, from: rawData, using: decoder) { env in
                DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .localEmbedStatus(env.payload))
            }
        case "cache_probe_updated":
            return decodeFrame(SSECacheProbePayload.self, from: rawData, using: decoder) { env in
                if let job = env.payload.job { return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .cacheProbeUpdated(job)) }
                return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .ignored)
            }
        case "sync_merged":
            return decodeFrame(SSESyncMergedPayload.self, from: rawData, using: decoder) { env in
                DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .syncMerged(messagesSynced: env.payload.messagesSynced ?? 0, botIds: env.payload.botIds ?? []))
            }
        case "resync_required":
            return decodeFrame(SSEResyncRequiredPayload.self, from: rawData, using: decoder) { env in
                DecodedSSEFrame(seq: env.seq, epoch: env.payload.epoch, latestSeq: env.payload.latestSeq, event: .resyncRequired(epoch: env.payload.epoch, latestSeq: env.payload.latestSeq))
            }
        default:
            return decodeFrame(EmptySSEPayload.self, from: rawData, using: decoder) { env in
                DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .ignored)
            }
        }
    }

    static func decode(event: String, rawData: Data, decoder: JSONDecoder) -> DecodedSSEFrame? {
        switch event {
        case "message", "message_updated", "bot_status", "bot_read", "bot_pinned_artifacts", "composer_prediction", "live_usage", "tool_use", "turn_chunk", "turn_plan", "turn_retry", "turn_steered", "bot_created", "bot_deleted", "bot_trash_updated":
            return decodeMessageOrBot(event: event, rawData: rawData, decoder: decoder)
        case "nodes_changed", "mesh_join_request", "mesh_join_request_resolved", "mesh_invite_used", "mesh_device_revoked", "projects_changed", "project_updated", "project_synced", "vault_updated", "desktop_target", "stage_open", "terminal_updated", "terminal_closed", "takeover", "questions", "secret_requests", "approvals":
            return decodeMeshAndWorkspace(event: event, rawData: rawData, decoder: decoder)
        case "routine_updated", "routine_run", "settings_changed", "cluster_status", "cluster_handback", "sync_conflict_resolved", "primary_host_offline_alerts", "system_alerts", "task_created", "task_updated", "task_event", "task_completed", "task_chunk", "task_tool_use", "ripple_created", "ripple_updated", "ripple_post", "wakeup_updated":
            return decodeWorkflowAndTasks(event: event, rawData: rawData, decoder: decoder)
        default:
            return decodeSystemEvents(event: event, rawData: rawData, decoder: decoder)
        }
    }

    /// Coalesces consecutive high-frequency SSE events (`turn_chunk`, `task_chunk`, `bot_status`)
    /// within a single parsed chunk before hopping to `@MainActor`, preserving causal order for
    /// all intervening events and OR-ing `needsResync` flags.
    static func coalesceDecodedEvents(_ items: [(event: DecodedSSEEvent, needsResync: Bool)]) -> [(event: DecodedSSEEvent, needsResync: Bool)] {
        guard items.count > 1 else { return items }
        var out: [(event: DecodedSSEEvent, needsResync: Bool)] = []
        out.reserveCapacity(items.count)
        for item in items {
            switch item.event {
            case let .turnChunk(curPayload, curSegs):
                if curSegs == nil,
                   (curPayload.interimText ?? "").isEmpty,
                   ((curPayload.interimKind ?? "").isEmpty || curPayload.interimKind == "prose"),
                   let curBot = curPayload.botId, !curBot.isEmpty,
                   let curTurn = curPayload.turnId, !curTurn.isEmpty,
                   let lastIdx = out.indices.last,
                   case let .turnChunk(prevPayload, prevSegs) = out[lastIdx].event,
                   prevSegs == nil,
                   (prevPayload.interimText ?? "").isEmpty,
                   ((prevPayload.interimKind ?? "").isEmpty || prevPayload.interimKind == "prose"),
                   prevPayload.botId == curBot,
                   prevPayload.turnId == curTurn,
                   (prevPayload.segmentSeq ?? 0) == (curPayload.segmentSeq ?? 0),
                   ((prevPayload.textOffset == nil && curPayload.textOffset == nil) || (prevPayload.textOffset != nil && curPayload.textOffset != nil && prevPayload.textOffset! >= 0 && curPayload.textOffset! >= 0 && prevPayload.textOffset! + (prevPayload.chunk?.utf16.count ?? 0) == curPayload.textOffset!)),
                   ((prevPayload.interimOffset == nil && curPayload.interimOffset == nil) || (prevPayload.interimOffset != nil && curPayload.interimOffset != nil && prevPayload.interimOffset! >= 0 && curPayload.interimOffset! >= 0 && prevPayload.interimOffset! + (prevPayload.chunk?.utf16.count ?? 0) == curPayload.interimOffset!)) {
                    var prevItem = out.removeLast()
                    let prevNeedsResync = prevItem.needsResync
                    if case .turnChunk(var merged, _) = prevItem.event {
                        prevItem.event = .ignored
                        if let ch = curPayload.chunk, !ch.isEmpty {
                            if var existing = merged.chunk {
                                merged.chunk = nil
                                existing.append(ch)
                                merged.chunk = existing
                            } else {
                                merged.chunk = ch
                            }
                        }
                        if (merged.startedAt ?? 0) <= 0, let s = curPayload.startedAt, s > 0 { merged.startedAt = s }
                        if let aid = curPayload.afterMessageId, !aid.isEmpty { merged.afterMessageId = aid }
                        if (merged.sessionId ?? "").isEmpty, let sid = curPayload.sessionId, !sid.isEmpty { merged.sessionId = sid }
                        if (merged.turn ?? 0) <= 0, let t = curPayload.turn, t > 0 { merged.turn = t }
                        if let k = curPayload.interimKind, !k.isEmpty { merged.interimKind = k }
                        if let o = curPayload.interimOrder, o > (merged.interimOrder ?? 0) { merged.interimOrder = o }
                        out.append((event: .turnChunk(merged, rawSegmentsData: nil), needsResync: prevNeedsResync || item.needsResync))
                        continue
                    }
                    out.append(prevItem)
                }
            case let .taskChunk(curTaskId, curChunk):
                if !curTaskId.isEmpty,
                   let lastIdx = out.indices.last,
                   case let .taskChunk(prevTaskId, _) = out[lastIdx].event,
                   prevTaskId == curTaskId {
                    var prevItem = out.removeLast()
                    let prevNeedsResync = prevItem.needsResync
                    if case .taskChunk(_, var mergedChunk) = prevItem.event {
                        prevItem.event = .ignored
                        mergedChunk.append(curChunk)
                        out.append((event: .taskChunk(taskId: curTaskId, chunk: mergedChunk), needsResync: prevNeedsResync || item.needsResync))
                        continue
                    }
                    out.append(prevItem)
                }
            case let .botStatus(curStatus):
                if !curStatus.id.isEmpty,
                   let lastIdx = out.indices.last,
                   case let .botStatus(prevStatus) = out[lastIdx].event,
                   prevStatus.id == curStatus.id,
                   prevStatus.busy == curStatus.busy,
                   prevStatus.compacting == curStatus.compacting {
                    out[lastIdx] = (event: .botStatus(curStatus), needsResync: out[lastIdx].needsResync || item.needsResync)
                    continue
                }
            case let .botRead(curRead):
                if !curRead.botId.isEmpty,
                   let lastIdx = out.indices.last,
                   case let .botRead(prevRead) = out[lastIdx].event,
                   prevRead.botId == curRead.botId {
                    out[lastIdx] = (event: .botRead(curRead), needsResync: out[lastIdx].needsResync || item.needsResync)
                    continue
                }
            default:
                break
            }
            out.append(item)
        }
        return out
    }
}

enum SharedJSONCodec {
    private static let lock = NSLock()
    private static var decoderPool: [JSONDecoder] = []
    private static var encoderPool: [JSONEncoder] = []
    private static let maxPoolSize = 4

    static func decode<T: Decodable>(_ type: T.Type, from data: Data) throws -> T {
        lock.lock()
        let decoder = decoderPool.popLast() ?? JSONDecoder()
        lock.unlock()
        defer {
            lock.lock()
            if decoderPool.count < maxPoolSize { decoderPool.append(decoder) }
            lock.unlock()
        }
        return try decoder.decode(type, from: data)
    }

    static func encode<T: Encodable>(_ value: T) throws -> Data {
        lock.lock()
        let encoder = encoderPool.popLast() ?? JSONEncoder()
        lock.unlock()
        defer {
            lock.lock()
            if encoderPool.count < maxPoolSize { encoderPool.append(encoder) }
            lock.unlock()
        }
        return try encoder.encode(value)
    }
}

/// Chunked, byte-level SSE frame parser that avoids per-byte async iteration and
/// String<->Data UTF-8 round-trips for `data:` lines.
struct SSEFrameParser {
    private var lineBuf: [UInt8] = []
    private var event: String = "message"
    private var eventId: String = ""
    private var dataBuf = Data()
    private var hasData = false

    init() {
        lineBuf.reserveCapacity(512)
        dataBuf.reserveCapacity(2048)
    }

    mutating func feed(_ chunk: Data, onFrame: (_ event: String, _ eventId: String, _ data: Data, _ hasData: Bool) -> Void) {
        chunk.withUnsafeBytes { rawBuf in
            guard let base = rawBuf.bindMemory(to: UInt8.self).baseAddress else { return }
            let count = rawBuf.count
            var start = 0
            while start < count {
                let nl: Int
                if let hit = memchr(base + start, 0x0A, count - start) {
                    nl = base.distance(to: UnsafePointer(hit.assumingMemoryBound(to: UInt8.self)))
                } else {
                    nl = count
                }
                if nl < count {
                    if lineBuf.isEmpty {
                        processLine(base: base + start, length: nl - start, onFrame: onFrame)
                    } else {
                        if nl > start {
                            lineBuf.append(contentsOf: UnsafeBufferPointer(start: base + start, count: nl - start))
                        }
                        lineBuf.withUnsafeBufferPointer { buf in
                            if let ptr = buf.baseAddress {
                                processLine(base: ptr, length: buf.count, onFrame: onFrame)
                            } else {
                                processEmptyLine(onFrame: onFrame)
                            }
                        }
                        lineBuf.removeAll(keepingCapacity: true)
                    }
                    start = nl &+ 1
                } else {
                    if count > start {
                        lineBuf.append(contentsOf: UnsafeBufferPointer(start: base + start, count: count - start))
                    }
                    break
                }
            }
        }
    }

    private mutating func processEmptyLine(onFrame: (_ event: String, _ eventId: String, _ data: Data, _ hasData: Bool) -> Void) {
        if event == "ready" || hasData {
            onFrame(event, eventId, dataBuf, hasData)
        }
        event = "message"
        eventId = ""
        dataBuf.removeAll(keepingCapacity: true)
        hasData = false
    }

    private mutating func processLine(base: UnsafePointer<UInt8>, length: Int, onFrame: (_ event: String, _ eventId: String, _ data: Data, _ hasData: Bool) -> Void) {
        var len = length
        if len > 0 && base[len - 1] == 0x0D { len -= 1 }
        if len == 0 {
            processEmptyLine(onFrame: onFrame)
            return
        }
        let b0 = base[0]
        if b0 == 0x3A { // ":"
            return
        }
        // "data:" (0x64 0x61 0x74 0x61 0x3A)
        if len >= 5 && b0 == 0x64 && base[1] == 0x61 && base[2] == 0x74 && base[3] == 0x61 && base[4] == 0x3A {
            var pos = 5
            while pos < len && base[pos] == 0x20 { pos &+= 1 }
            if hasData {
                dataBuf.append(0x0A)
            }
            if pos < len {
                dataBuf.append(base + pos, count: len - pos)
            }
            hasData = true
            return
        }
        // "event:" (0x65 0x76 0x65 0x6E 0x74 0x3A)
        if len >= 6 && b0 == 0x65 && base[1] == 0x76 && base[2] == 0x65 && base[3] == 0x6E && base[4] == 0x74 && base[5] == 0x3A {
            event = Self.internEventName(base: base + 6, length: len - 6)
            return
        }
        // "id:" (0x69 0x64 0x3A)
        if len >= 3 && b0 == 0x69 && base[1] == 0x64 && base[2] == 0x3A {
            let rawId = Self.trimmedUTF8(base: base + 3, length: len - 3)
            if !rawId.isEmpty { eventId = rawId }
            return
        }
    }

    @inline(__always)
    private static func bytesEqual(_ base: UnsafePointer<UInt8>, _ len: Int, _ target: StaticString) -> Bool {
        len == target.utf8CodeUnitCount && memcmp(base, target.utf8Start, len) == 0
    }

    /// Interns hot SSE event names directly from raw UTF-8 bytes without allocating a new String.
    @inline(__always)
    private static func internEventName(base: UnsafePointer<UInt8>, length: Int) -> String {
        var start = 0
        var end = length
        while start < end && (base[start] == 0x20 || base[start] == 0x09) { start &+= 1 }
        while end > start && (base[end - 1] == 0x20 || base[end - 1] == 0x09) { end -= 1 }
        let len = end - start
        guard len > 0 else { return "" }
        let p = base + start
        switch len {
        case 5:
            if bytesEqual(p, 5, "ready") { return "ready" }
        case 7:
            if bytesEqual(p, 7, "message") { return "message" }
        case 8:
            if bytesEqual(p, 8, "tool_use") { return "tool_use" }
            if bytesEqual(p, 8, "takeover") { return "takeover" }
            if bytesEqual(p, 8, "bot_read") { return "bot_read" }
        case 9:
            if bytesEqual(p, 9, "turn_plan") { return "turn_plan" }
            if bytesEqual(p, 9, "approvals") { return "approvals" }
            if bytesEqual(p, 9, "questions") { return "questions" }
        case 10:
            if bytesEqual(p, 10, "turn_chunk") { return "turn_chunk" }
            if bytesEqual(p, 10, "turn_retry") { return "turn_retry" }
            if bytesEqual(p, 10, "task_chunk") { return "task_chunk" }
            if bytesEqual(p, 10, "bot_status") { return "bot_status" }
            if bytesEqual(p, 10, "task_event") { return "task_event" }
        case 12:
            if bytesEqual(p, 12, "task_updated") { return "task_updated" }
            if bytesEqual(p, 12, "task_created") { return "task_created" }
            if bytesEqual(p, 12, "turn_steered") { return "turn_steered" }
        case 13:
            if bytesEqual(p, 13, "task_tool_use") { return "task_tool_use" }
        case 14:
            if bytesEqual(p, 14, "task_completed") { return "task_completed" }
        case 15:
            if bytesEqual(p, 15, "message_updated") { return "message_updated" }
        case 19:
            if bytesEqual(p, 19, "composer_prediction") { return "composer_prediction" }
        default:
            break
        }
        return String(decoding: UnsafeBufferPointer(start: p, count: len), as: UTF8.self)
    }

    @inline(__always)
    private static func trimmedUTF8(base: UnsafePointer<UInt8>, length: Int) -> String {
        var start = 0
        var end = length
        while start < end && (base[start] == 0x20 || base[start] == 0x09) { start &+= 1 }
        while end > start && (base[end - 1] == 0x20 || base[end - 1] == 0x09) { end -= 1 }
        guard end > start else { return "" }
        return String(decoding: UnsafeBufferPointer(start: base + start, count: end - start), as: UTF8.self)
    }
}
