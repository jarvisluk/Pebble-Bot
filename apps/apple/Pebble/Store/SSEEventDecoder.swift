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
    var botId: String?; var tool: String?; var seq: Int?; var order: Int64?; var createdAt: Int64?; var turnId: String?; var sessionId: String?; var turn: Int?; var startedAt: Int64?; var tools: [String]?; var toolCount: Int?; var segmentSeq: Int?; var interimKind: String?; var interimText: String?; var interimOrder: Int64?; var segments: [LiveTurnSegment]?; var plan: LiveTurnPlan?
    private enum CodingKeys: String, CodingKey {
        case botId, tool, seq, order, createdAt, turnId, sessionId, turn, startedAt
        case tools, toolCount, segmentSeq, interimKind, interimText, interimOrder, segments, plan
    }
    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self); botId = try? c.decodeIfPresent(String.self, forKey: .botId); tool = try? c.decodeIfPresent(String.self, forKey: .tool); seq = try? c.decodeIfPresent(Int.self, forKey: .seq); order = try? c.decodeIfPresent(Int64.self, forKey: .order); createdAt = decodeFlexibleEpochMs(from: c, forKey: .createdAt); turnId = try? c.decodeIfPresent(String.self, forKey: .turnId); sessionId = try? c.decodeIfPresent(String.self, forKey: .sessionId); turn = try? c.decodeIfPresent(Int.self, forKey: .turn); startedAt = decodeFlexibleEpochMs(from: c, forKey: .startedAt); tools = try? c.decodeIfPresent([String].self, forKey: .tools); toolCount = try? c.decodeIfPresent(Int.self, forKey: .toolCount); segmentSeq = try? c.decodeIfPresent(Int.self, forKey: .segmentSeq); interimKind = try? c.decodeIfPresent(String.self, forKey: .interimKind); interimText = try? c.decodeIfPresent(String.self, forKey: .interimText); interimOrder = try? c.decodeIfPresent(Int64.self, forKey: .interimOrder)
        segments = try? c.decodeIfPresent([LiveTurnSegment].self, forKey: .segments); if let p = try? c.decodeIfPresent(LiveTurnPlan.self, forKey: .plan), p.total > 0 { plan = p } else { plan = nil }
    }
}
struct SSETurnChunkPayload: Decodable {
    var botId: String?; var chunk: String?; var segmentSeq: Int?; var interimKind: String?; var interimText: String?; var interimOrder: Int64?; var turnId: String?; var startedAt: Int64?; var sessionId: String?; var turn: Int?
    private enum CodingKeys: String, CodingKey { case botId, chunk, segmentSeq, interimKind, interimText, interimOrder, turnId, startedAt, sessionId, turn }
    init(from decoder: Decoder) throws { let c = try decoder.container(keyedBy: CodingKeys.self); botId = try? c.decodeIfPresent(String.self, forKey: .botId); chunk = try? c.decodeIfPresent(String.self, forKey: .chunk); segmentSeq = try? c.decodeIfPresent(Int.self, forKey: .segmentSeq); interimKind = try? c.decodeIfPresent(String.self, forKey: .interimKind); interimText = try? c.decodeIfPresent(String.self, forKey: .interimText); interimOrder = try? c.decodeIfPresent(Int64.self, forKey: .interimOrder); turnId = try? c.decodeIfPresent(String.self, forKey: .turnId); startedAt = decodeFlexibleEpochMs(from: c, forKey: .startedAt); sessionId = try? c.decodeIfPresent(String.self, forKey: .sessionId); turn = try? c.decodeIfPresent(Int.self, forKey: .turn) }
}
private struct SSETurnChunkSegmentsOnly: Decodable { var segments: [LiveTurnSegment]? }
struct SSETurnPlanPayload: Decodable {
    var botId: String?; var turnId: String?; var sessionId: String?; var turn: Int?; var startedAt: Int64?; var plan: LiveTurnPlan?
    private enum CodingKeys: String, CodingKey { case botId, turnId, sessionId, turn, startedAt, plan }
    init(from decoder: Decoder) throws { let c = try decoder.container(keyedBy: CodingKeys.self); botId = try? c.decodeIfPresent(String.self, forKey: .botId); turnId = try? c.decodeIfPresent(String.self, forKey: .turnId); sessionId = try? c.decodeIfPresent(String.self, forKey: .sessionId); turn = try? c.decodeIfPresent(Int.self, forKey: .turn); startedAt = decodeFlexibleEpochMs(from: c, forKey: .startedAt); if let p = try? c.decodeIfPresent(LiveTurnPlan.self, forKey: .plan), p.total > 0 { plan = p } else { plan = nil } }
}
struct SSETaskChunkPayload: Decodable {
    var taskId: String?; var chunk: String?
}
struct SSETaskToolUsePayload: Decodable {
    var taskId: String?; var tool: String?; var botId: String?; var tools: [String]?; var seq: Int64?; var createdAt: String?
    private enum CodingKeys: String, CodingKey { case taskId, tool, botId, tools, seq, createdAt }
    init(from decoder: Decoder) throws { let c = try decoder.container(keyedBy: CodingKeys.self); taskId = try? c.decodeIfPresent(String.self, forKey: .taskId); tool = try? c.decodeIfPresent(String.self, forKey: .tool); botId = try? c.decodeIfPresent(String.self, forKey: .botId); tools = try? c.decodeIfPresent([String].self, forKey: .tools); seq = try? c.decodeIfPresent(Int64.self, forKey: .seq); if let s = try? c.decodeIfPresent(String.self, forKey: .createdAt) { let trimmed = s.trimmingCharacters(in: .whitespacesAndNewlines); if trimmed.isEmpty { createdAt = nil } else if let ms = Int64(trimmed), ms > 0 { createdAt = formatISO(Date(timeIntervalSince1970: Double(ms) / 1000.0)) } else { createdAt = trimmed } } else if let ms = decodeFlexibleEpochMs(from: c, forKey: .createdAt), ms > 0 { createdAt = formatISO(Date(timeIntervalSince1970: Double(ms) / 1000.0)) } else { createdAt = nil } }
}
enum DecodedSSEEvent {
    case message(botId: String, message: ChatMessage)
    case messageUpdated(botId: String, message: ChatMessage)
    case botStatus(BotStatus)
    case toolUse(SSEToolUsePayload)
    case turnChunk(SSETurnChunkPayload, rawSegmentsData: Data?)
    case turnPlan(SSETurnPlanPayload)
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
    case takeover([TakeoverRequest])
    case questions([PendingQuestion])
    case secretRequests([PendingSecretRequest])
    case approvals([PendingApproval])
    case routineUpdated(botId: String)
    case routineRun(botId: String, run: RoutineRun?)
    case settingsChanged
    case clusterStatusChanged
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
    case ignored
}
struct DecodedSSEFrame {
    let seq: UInt64?; let epoch: String?; let latestSeq: UInt64?; let event: DecodedSSEEvent
}
enum SSEEventDecoder {
    private static let segmentsNeedle = Data("\"segments\"".utf8); private static let sharedDecoderLock = NSLock(); private static let sharedDecoder = JSONDecoder()
    static func decodeTurnChunkSegments(from rawData: Data) -> [LiveTurnSegment]? { sharedDecoderLock.lock(); defer { sharedDecoderLock.unlock() }; return (try? sharedDecoder.decode(SSEEnvelope<SSETurnChunkSegmentsOnly>.self, from: rawData))?.payload.segments }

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
        case "tool_use":
            return decodeFrame(SSEToolUsePayload.self, from: rawData, using: decoder) { env in
                DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .toolUse(env.payload))
            }
        case "turn_chunk":
            return decodeFrame(SSETurnChunkPayload.self, from: rawData, using: decoder) { env in
                let rawSegs: Data? = rawData.range(of: segmentsNeedle) != nil ? rawData : nil
                return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .turnChunk(env.payload, rawSegmentsData: rawSegs))
            }
        case "turn_plan":
            return decodeFrame(SSETurnPlanPayload.self, from: rawData, using: decoder) { env in
                DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .turnPlan(env.payload))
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
        case "takeover":
            return decodeFrame(SSEItemsPayload<TakeoverRequest>.self, from: rawData, using: decoder) { env in
                if let items = env.payload.items { return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .takeover(items)) }
                return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .ignored)
            }
        case "questions":
            return decodeFrame(SSEItemsPayload<PendingQuestion>.self, from: rawData, using: decoder) { env in
                if let items = env.payload.items { return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .questions(items)) }
                return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .ignored)
            }
        case "secret_requests":
            return decodeFrame(SSEItemsPayload<PendingSecretRequest>.self, from: rawData, using: decoder) { env in
                if let items = env.payload.items { return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .secretRequests(items)) }
                return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .ignored)
            }
        case "approvals":
            return decodeFrame(SSEItemsPayload<PendingApproval>.self, from: rawData, using: decoder) { env in
                if let items = env.payload.items { return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .approvals(items)) }
                return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .ignored)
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
            return decodeFrame(SSETaskChunkPayload.self, from: rawData, using: decoder) { env in
                if let tid = env.payload.taskId, let ch = env.payload.chunk, !ch.isEmpty {
                    return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .taskChunk(taskId: tid, chunk: ch))
                }
                return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .ignored)
            }
        case "task_tool_use":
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
        case "message", "message_updated", "bot_status", "tool_use", "turn_chunk", "turn_plan", "bot_created", "bot_deleted", "bot_trash_updated":
            return decodeMessageOrBot(event: event, rawData: rawData, decoder: decoder)
        case "nodes_changed", "mesh_join_request", "mesh_join_request_resolved", "mesh_invite_used", "projects_changed", "project_updated", "project_synced", "vault_updated", "desktop_target", "stage_open", "takeover", "questions", "secret_requests", "approvals":
            return decodeMeshAndWorkspace(event: event, rawData: rawData, decoder: decoder)
        case "routine_updated", "routine_run", "settings_changed", "cluster_status", "cluster_handback", "sync_conflict_resolved", "task_created", "task_updated", "task_event", "task_completed", "task_chunk", "task_tool_use", "ripple_created", "ripple_updated", "ripple_post":
            return decodeWorkflowAndTasks(event: event, rawData: rawData, decoder: decoder)
        default:
            return decodeSystemEvents(event: event, rawData: rawData, decoder: decoder)
        }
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
            event = Self.trimmedUTF8(base: base + 6, length: len - 6)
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
    private static func trimmedUTF8(base: UnsafePointer<UInt8>, length: Int) -> String {
        var start = 0
        var end = length
        while start < end && (base[start] == 0x20 || base[start] == 0x09) { start &+= 1 }
        while end > start && (base[end - 1] == 0x20 || base[end - 1] == 0x09) { end -= 1 }
        guard end > start else { return "" }
        return String(decoding: UnsafeBufferPointer(start: base + start, count: end - start), as: UTF8.self)
    }
}
