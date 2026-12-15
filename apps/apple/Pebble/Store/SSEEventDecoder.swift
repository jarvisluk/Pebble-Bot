import Foundation

struct SSEEnvelope<T: Decodable>: Decodable {
    let seq: UInt64?
    let payload: T

    private enum CodingKeys: String, CodingKey {
        case seq
        case payload
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        seq = try? c.decodeIfPresent(UInt64.self, forKey: .seq)
        if c.contains(.payload) {
            payload = try c.decode(T.self, forKey: .payload)
        } else {
            payload = try T(from: decoder)
        }
    }
}

private struct EmptySSEPayload: Decodable {}

private struct SSEBotIdPayload: Decodable {
    var botId: String?
    var id: String?
}

private struct SSEProjectEventPayload: Decodable {
    var projectId: String?
    var id: String?
    var action: String?
}

private struct SSENodesPayload: Decodable {
    var nodes: [NodeInfo]?
}

private struct SSEItemsPayload<T: Decodable>: Decodable {
    var items: [T]?
}

private struct SSESyncMergedPayload: Decodable {
    var messagesSynced: Int?
    var botIds: [String]?
}

private struct SSEResyncRequiredPayload: Decodable {
    var epoch: String?
    var latestSeq: UInt64?
}

private struct SSERoutineRunPayload: Decodable {
    var botId: String?
    var run: RoutineRun?

    private enum CodingKeys: String, CodingKey {
        case botId
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        botId = try? c.decodeIfPresent(String.self, forKey: .botId)
        run = try? RoutineRun(from: decoder)
    }
}

private struct SSECacheProbePayload: Decodable {
    var job: CacheProbeJob?

    private enum CodingKeys: String, CodingKey {
        case job
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        if c.contains(.job), let wrapped = try? c.decode(CacheProbeJob.self, forKey: .job) {
            job = wrapped
        } else {
            job = try? CacheProbeJob(from: decoder)
        }
    }
}

struct SSEToolUsePayload: Decodable {
    var botId: String?
    var tool: String?
    var seq: Int?
    var createdAt: Int64?
    var turnId: String?
    var sessionId: String?
    var turn: Int?
    var startedAt: Int64?
    var tools: [String]?
    var toolCount: Int?
    var segmentSeq: Int?
    var interimKind: String?
    var interimText: String?
    var segments: [LiveTurnSegment]?
    var plan: LiveTurnPlan?

    private enum CodingKeys: String, CodingKey {
        case botId, tool, seq, createdAt, turnId, sessionId, turn, startedAt
        case tools, toolCount, segmentSeq, interimKind, interimText, segments, plan
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        botId = try? c.decodeIfPresent(String.self, forKey: .botId)
        tool = try? c.decodeIfPresent(String.self, forKey: .tool)
        seq = try? c.decodeIfPresent(Int.self, forKey: .seq)
        createdAt = decodeFlexibleEpochMs(from: c, forKey: .createdAt)
        turnId = try? c.decodeIfPresent(String.self, forKey: .turnId)
        sessionId = try? c.decodeIfPresent(String.self, forKey: .sessionId)
        turn = try? c.decodeIfPresent(Int.self, forKey: .turn)
        startedAt = decodeFlexibleEpochMs(from: c, forKey: .startedAt)
        tools = try? c.decodeIfPresent([String].self, forKey: .tools)
        toolCount = try? c.decodeIfPresent(Int.self, forKey: .toolCount)
        segmentSeq = try? c.decodeIfPresent(Int.self, forKey: .segmentSeq)
        interimKind = try? c.decodeIfPresent(String.self, forKey: .interimKind)
        interimText = try? c.decodeIfPresent(String.self, forKey: .interimText)
        segments = try? c.decodeIfPresent([LiveTurnSegment].self, forKey: .segments)
        if let p = try? c.decodeIfPresent(LiveTurnPlan.self, forKey: .plan), p.total > 0 {
            plan = p
        } else {
            plan = nil
        }
    }
}

struct SSETurnChunkPayload: Decodable {
    var botId: String?
    var chunk: String?
    var segmentSeq: Int?
    var interimKind: String?
    var interimText: String?
    var turnId: String?
    var startedAt: Int64?
    var sessionId: String?
    var turn: Int?

    private enum CodingKeys: String, CodingKey {
        case botId, chunk, segmentSeq, interimKind, interimText, turnId, startedAt, sessionId, turn
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        botId = try? c.decodeIfPresent(String.self, forKey: .botId)
        chunk = try? c.decodeIfPresent(String.self, forKey: .chunk)
        segmentSeq = try? c.decodeIfPresent(Int.self, forKey: .segmentSeq)
        interimKind = try? c.decodeIfPresent(String.self, forKey: .interimKind)
        interimText = try? c.decodeIfPresent(String.self, forKey: .interimText)
        turnId = try? c.decodeIfPresent(String.self, forKey: .turnId)
        startedAt = decodeFlexibleEpochMs(from: c, forKey: .startedAt)
        sessionId = try? c.decodeIfPresent(String.self, forKey: .sessionId)
        turn = try? c.decodeIfPresent(Int.self, forKey: .turn)
    }
}

private struct SSETurnChunkSegmentsOnly: Decodable {
    var segments: [LiveTurnSegment]?
}

struct SSETurnPlanPayload: Decodable {
    var botId: String?
    var turnId: String?
    var sessionId: String?
    var turn: Int?
    var startedAt: Int64?
    var plan: LiveTurnPlan?

    private enum CodingKeys: String, CodingKey {
        case botId, turnId, sessionId, turn, startedAt, plan
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        botId = try? c.decodeIfPresent(String.self, forKey: .botId)
        turnId = try? c.decodeIfPresent(String.self, forKey: .turnId)
        sessionId = try? c.decodeIfPresent(String.self, forKey: .sessionId)
        turn = try? c.decodeIfPresent(Int.self, forKey: .turn)
        startedAt = decodeFlexibleEpochMs(from: c, forKey: .startedAt)
        if let p = try? c.decodeIfPresent(LiveTurnPlan.self, forKey: .plan), p.total > 0 {
            plan = p
        } else {
            plan = nil
        }
    }
}

struct SSETaskChunkPayload: Decodable {
    var taskId: String?
    var chunk: String?
}

struct SSETaskToolUsePayload: Decodable {
    var taskId: String?
    var tool: String?
    var botId: String?
    var tools: [String]?
    var seq: Int64?
    var createdAt: String?

    private enum CodingKeys: String, CodingKey {
        case taskId, tool, botId, tools, seq, createdAt
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        taskId = try? c.decodeIfPresent(String.self, forKey: .taskId)
        tool = try? c.decodeIfPresent(String.self, forKey: .tool)
        botId = try? c.decodeIfPresent(String.self, forKey: .botId)
        tools = try? c.decodeIfPresent([String].self, forKey: .tools)
        seq = try? c.decodeIfPresent(Int64.self, forKey: .seq)
        if let s = try? c.decodeIfPresent(String.self, forKey: .createdAt) {
            let trimmed = s.trimmingCharacters(in: .whitespacesAndNewlines)
            if trimmed.isEmpty {
                createdAt = nil
            } else if let ms = Int64(trimmed), ms > 0 {
                createdAt = formatISO(Date(timeIntervalSince1970: Double(ms) / 1000.0))
            } else {
                createdAt = trimmed
            }
        } else if let ms = decodeFlexibleEpochMs(from: c, forKey: .createdAt), ms > 0 {
            createdAt = formatISO(Date(timeIntervalSince1970: Double(ms) / 1000.0))
        } else {
            createdAt = nil
        }
    }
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
    let seq: UInt64?
    let epoch: String?
    let latestSeq: UInt64?
    let event: DecodedSSEEvent
}

enum SSEEventDecoder {
    private static let segmentsNeedle = Data("\"segments\"".utf8)
    private static let sharedDecoderLock = NSLock()
    private static let sharedDecoder = JSONDecoder()

    static func decodeTurnChunkSegments(from rawData: Data) -> [LiveTurnSegment]? {
        sharedDecoderLock.lock()
        defer { sharedDecoderLock.unlock() }
        return (try? sharedDecoder.decode(SSEEnvelope<SSETurnChunkSegmentsOnly>.self, from: rawData))?.payload.segments
    }

    static func decode(event: String, rawData: Data, decoder: JSONDecoder) -> DecodedSSEFrame? {
        switch event {
        case "message":
            guard let env = try? decoder.decode(SSEEnvelope<ChatMessage>.self, from: rawData) else { return nil }
            guard let bid = env.payload.botId, !bid.isEmpty else {
                return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .ignored)
            }
            return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .message(botId: bid, message: env.payload))
        case "message_updated":
            guard let env = try? decoder.decode(SSEEnvelope<ChatMessage>.self, from: rawData) else { return nil }
            guard let bid = env.payload.botId, !bid.isEmpty else {
                return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .ignored)
            }
            return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .messageUpdated(botId: bid, message: env.payload))
        case "bot_status":
            guard let env = try? decoder.decode(SSEEnvelope<BotStatus>.self, from: rawData) else { return nil }
            return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .botStatus(env.payload))
        case "tool_use":
            guard let env = try? decoder.decode(SSEEnvelope<SSEToolUsePayload>.self, from: rawData) else { return nil }
            return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .toolUse(env.payload))
        case "turn_chunk":
            guard let env = try? decoder.decode(SSEEnvelope<SSETurnChunkPayload>.self, from: rawData) else { return nil }
            let rawSegs: Data? = rawData.range(of: segmentsNeedle) != nil ? rawData : nil
            return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .turnChunk(env.payload, rawSegmentsData: rawSegs))
        case "turn_plan":
            guard let env = try? decoder.decode(SSEEnvelope<SSETurnPlanPayload>.self, from: rawData) else { return nil }
            return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .turnPlan(env.payload))
        case "bot_created":
            guard let env = try? decoder.decode(SSEEnvelope<BotStatus>.self, from: rawData) else { return nil }
            return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .botCreated(env.payload))
        case "bot_deleted":
            guard let env = try? decoder.decode(SSEEnvelope<SSEBotIdPayload>.self, from: rawData) else { return nil }
            if let bid = env.payload.id ?? env.payload.botId, !bid.isEmpty {
                return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .botDeleted(bid))
            }
            return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .ignored)
        case "bot_trash_updated":
            let env = try? decoder.decode(SSEEnvelope<EmptySSEPayload>.self, from: rawData)
            return DecodedSSEFrame(seq: env?.seq, epoch: nil, latestSeq: nil, event: .botTrashUpdated)
        case "nodes_changed":
            guard let env = try? decoder.decode(SSEEnvelope<SSENodesPayload>.self, from: rawData) else { return nil }
            if let list = env.payload.nodes {
                return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .nodesChanged(list))
            }
            return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .ignored)
        case "mesh_join_request":
            guard let env = try? decoder.decode(SSEEnvelope<LANJoinRequestView>.self, from: rawData) else { return nil }
            return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .meshJoinRequest(env.payload))
        case "mesh_join_request_resolved":
            guard let env = try? decoder.decode(SSEEnvelope<SSEBotIdPayload>.self, from: rawData) else { return nil }
            if let id = env.payload.id, !id.isEmpty {
                return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .meshJoinRequestResolved(id))
            }
            return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .ignored)
        case "mesh_invite_used":
            guard let env = try? decoder.decode(SSEEnvelope<MeshInviteUsedEvent>.self, from: rawData) else { return nil }
            return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .meshInviteUsed(env.payload))
        case "projects_changed", "project_updated", "project_synced":
            guard let env = try? decoder.decode(SSEEnvelope<SSEProjectEventPayload>.self, from: rawData) else { return nil }
            let pid = env.payload.projectId ?? env.payload.id ?? ""
            let act = env.payload.action ?? ""
            return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .projectChanged(projectId: pid, action: act))
        case "vault_updated":
            let env = try? decoder.decode(SSEEnvelope<EmptySSEPayload>.self, from: rawData)
            return DecodedSSEFrame(seq: env?.seq, epoch: nil, latestSeq: nil, event: .vaultUpdated)
        case "desktop_target":
            guard let env = try? decoder.decode(SSEEnvelope<ActiveDesktopTarget>.self, from: rawData) else { return nil }
            return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .desktopTarget(env.payload))
        case "stage_open":
            guard let env = try? decoder.decode(SSEEnvelope<StageOpenEvent>.self, from: rawData) else { return nil }
            return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .stageOpen(env.payload))
        case "takeover":
            guard let env = try? decoder.decode(SSEEnvelope<SSEItemsPayload<TakeoverRequest>>.self, from: rawData) else { return nil }
            if let items = env.payload.items {
                return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .takeover(items))
            }
            return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .ignored)
        case "questions":
            guard let env = try? decoder.decode(SSEEnvelope<SSEItemsPayload<PendingQuestion>>.self, from: rawData) else { return nil }
            if let items = env.payload.items {
                return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .questions(items))
            }
            return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .ignored)
        case "secret_requests":
            guard let env = try? decoder.decode(SSEEnvelope<SSEItemsPayload<PendingSecretRequest>>.self, from: rawData) else { return nil }
            if let items = env.payload.items {
                return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .secretRequests(items))
            }
            return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .ignored)
        case "approvals":
            guard let env = try? decoder.decode(SSEEnvelope<SSEItemsPayload<PendingApproval>>.self, from: rawData) else { return nil }
            if let items = env.payload.items {
                return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .approvals(items))
            }
            return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .ignored)
        case "routine_updated":
            guard let env = try? decoder.decode(SSEEnvelope<SSEBotIdPayload>.self, from: rawData) else { return nil }
            if let bid = env.payload.botId, !bid.isEmpty {
                return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .routineUpdated(botId: bid))
            }
            return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .ignored)
        case "routine_run":
            guard let env = try? decoder.decode(SSEEnvelope<SSERoutineRunPayload>.self, from: rawData) else { return nil }
            return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .routineRun(botId: env.payload.botId ?? "", run: env.payload.run))
        case "settings_changed":
            let env = try? decoder.decode(SSEEnvelope<EmptySSEPayload>.self, from: rawData)
            return DecodedSSEFrame(seq: env?.seq, epoch: nil, latestSeq: nil, event: .settingsChanged)
        case "task_created":
            guard let env = try? decoder.decode(SSEEnvelope<BotTask>.self, from: rawData) else { return nil }
            return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .taskCreated(env.payload))
        case "task_updated":
            guard let env = try? decoder.decode(SSEEnvelope<BotTask>.self, from: rawData) else { return nil }
            return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .taskUpdated(env.payload))
        case "task_event":
            guard let env = try? decoder.decode(SSEEnvelope<BotTaskEvent>.self, from: rawData) else { return nil }
            return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .taskEvent(env.payload))
        case "task_completed":
            guard let env = try? decoder.decode(SSEEnvelope<BotTask>.self, from: rawData) else { return nil }
            return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .taskCompleted(env.payload))
        case "task_chunk":
            guard let env = try? decoder.decode(SSEEnvelope<SSETaskChunkPayload>.self, from: rawData) else { return nil }
            if let tid = env.payload.taskId, let ch = env.payload.chunk, !ch.isEmpty {
                return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .taskChunk(taskId: tid, chunk: ch))
            }
            return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .ignored)
        case "task_tool_use":
            guard let env = try? decoder.decode(SSEEnvelope<SSETaskToolUsePayload>.self, from: rawData) else { return nil }
            return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .taskToolUse(env.payload))
        case "ripple_created", "ripple_updated":
            guard let env = try? decoder.decode(SSEEnvelope<Ripple>.self, from: rawData) else { return nil }
            return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .rippleUpdated(env.payload))
        case "ripple_post":
            guard let env = try? decoder.decode(SSEEnvelope<RipplePost>.self, from: rawData) else { return nil }
            return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .ripplePost(env.payload))
        case "update_status":
            guard let env = try? decoder.decode(SSEEnvelope<UpdateStatus>.self, from: rawData) else { return nil }
            return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .updateStatus(env.payload))
        case "local_embed_status":
            guard let env = try? decoder.decode(SSEEnvelope<LocalEmbedStatus>.self, from: rawData) else { return nil }
            return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .localEmbedStatus(env.payload))
        case "cache_probe_updated":
            guard let env = try? decoder.decode(SSEEnvelope<SSECacheProbePayload>.self, from: rawData) else { return nil }
            if let job = env.payload.job {
                return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .cacheProbeUpdated(job))
            }
            return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .ignored)
        case "sync_merged":
            guard let env = try? decoder.decode(SSEEnvelope<SSESyncMergedPayload>.self, from: rawData) else { return nil }
            return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .syncMerged(messagesSynced: env.payload.messagesSynced ?? 0, botIds: env.payload.botIds ?? []))
        case "resync_required":
            guard let env = try? decoder.decode(SSEEnvelope<SSEResyncRequiredPayload>.self, from: rawData) else { return nil }
            return DecodedSSEFrame(seq: env.seq, epoch: env.payload.epoch, latestSeq: env.payload.latestSeq, event: .resyncRequired(epoch: env.payload.epoch, latestSeq: env.payload.latestSeq))
        default:
            guard let env = try? decoder.decode(SSEEnvelope<EmptySSEPayload>.self, from: rawData) else { return nil }
            return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .ignored)
        }
    }
}
