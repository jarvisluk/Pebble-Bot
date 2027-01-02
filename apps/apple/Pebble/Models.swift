import Foundation
enum ClientProtocol { static let current = 2 }
struct ServerInfo: Codable, Equatable {
    var protocolVersion: Int; var minClientProtocol: Int?; var minNodeProtocol: Int?
    var minPeerVersion: String? = nil; var minNodeVersion: String? = nil; var minClientVersion: String? = nil
    var version: String?; var commit: String?; var hostId: String?
    var clientSameHost: Bool? = nil
    var capabilities: [String]?
}
struct ModelOptionChoice: Codable, Hashable { var value: String; var label: String? }
struct ModelOptionDescriptor: Codable, Identifiable, Hashable {
    var id: String
    var label: String?
    var kind: String
    var choices: [ModelOptionChoice]?
    var defaultValue: String?

    init(id: String, label: String? = nil, kind: String = "select", choices: [ModelOptionChoice]? = nil, defaultValue: String? = nil) {
        self.id = id
        self.label = label
        self.kind = kind
        self.choices = choices
        self.defaultValue = defaultValue
    }

    enum CodingKeys: String, CodingKey {
        case id, label, kind, choices, options, defaultValue
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        label = try c.decodeIfPresent(String.self, forKey: .label)
        kind = try c.decodeIfPresent(String.self, forKey: .kind) ?? "select"
        let decodedChoices = try c.decodeIfPresent([ModelOptionChoice].self, forKey: .choices)
        let decodedOptions = try c.decodeIfPresent([ModelOptionChoice].self, forKey: .options)
        if let decodedChoices, !decodedChoices.isEmpty {
            choices = decodedChoices
        } else if let decodedOptions, !decodedOptions.isEmpty {
            choices = decodedOptions
        } else {
            choices = decodedChoices ?? decodedOptions
        }
        defaultValue = try c.decodeIfPresent(String.self, forKey: .defaultValue)
    }

    func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(id, forKey: .id)
        try c.encodeIfPresent(label, forKey: .label)
        try c.encode(kind, forKey: .kind)
        try c.encodeIfPresent(choices, forKey: .choices)
        try c.encodeIfPresent(defaultValue, forKey: .defaultValue)
    }
}
struct SessionContextConfig: Codable, Equatable, Hashable {
    var autoRotate: Bool?; var harnessAutoRotate: [String: Bool]? = nil; var recentMessages: Int?; var minRotateTokens: Int?; var seedMaxChars: Int?; var fallbackTtlSec: Int?; var harnessDefaultTtlSec: [String: Int]?; var showContextStats: Bool?; var contextWindowTokens: Int?; var autoCompactThresholdPct: Int?
    var hasAnyField: Bool { autoRotate != nil || !(harnessAutoRotate?.isEmpty ?? true) || recentMessages != nil || minRotateTokens != nil || seedMaxChars != nil || fallbackTtlSec != nil || !(harnessDefaultTtlSec?.isEmpty ?? true) || showContextStats != nil || contextWindowTokens != nil || autoCompactThresholdPct != nil }
}
struct SessionRecord: Codable, Hashable { var id: String? = nil; var sessionId: String? = nil; var turnCount: Int? = nil; var totalCostUsd: Double? = nil; var lastCacheReadTokens: Int? = nil; var lastCacheWriteTokens: Int? = nil; var lastContextTokens: Int? = nil; var lastContextWindowTokens: Int? = nil; var contextWindowTokens: Int? = nil; var lastCacheTouchAt: String? = nil; var effectiveTtlSec: Int? = nil; var effectiveTtlSource: String? = nil; var provider: String? = nil }
struct ContextRotationRecord: Codable, Equatable, Hashable, Identifiable {
    var id: String; var botId: String; var oldSessionId: String?; var newSessionId: String?; var harness: String?; var provider: String?; var model: String?; var reason: String; var ttlSource: String?; var idleSec: Int; var effectiveTtlSec: Int; var hitProb: Double; var prevContextTokens: Int; var seedMessages: Int; var seedChars: Int; var memorySnapshotChars: Int; var estSeedTokens: Int; var actualFirstTurnContextTokens: Int; var savedTokens: Int
    var warmHit: Bool?; var recalledAfter: Bool; var createdAt: String; var completedAt: String?
    init(id: String, botId: String = "", oldSessionId: String? = nil, newSessionId: String? = nil, harness: String? = nil, provider: String? = nil, model: String? = nil, reason: String = "", ttlSource: String? = nil, idleSec: Int = 0, effectiveTtlSec: Int = 0, hitProb: Double = 0, prevContextTokens: Int = 0, seedMessages: Int = 0, seedChars: Int = 0, memorySnapshotChars: Int = 0, estSeedTokens: Int = 0, actualFirstTurnContextTokens: Int = 0, savedTokens: Int = 0, warmHit: Bool? = nil, recalledAfter: Bool = false, createdAt: String = "", completedAt: String? = nil) { self.id = id; self.botId = botId; self.oldSessionId = oldSessionId; self.newSessionId = newSessionId; self.harness = harness; self.provider = provider; self.model = model; self.reason = reason; self.ttlSource = ttlSource; self.idleSec = idleSec; self.effectiveTtlSec = effectiveTtlSec; self.hitProb = hitProb; self.prevContextTokens = prevContextTokens; self.seedMessages = seedMessages; self.seedChars = seedChars; self.memorySnapshotChars = memorySnapshotChars; self.estSeedTokens = estSeedTokens; self.actualFirstTurnContextTokens = actualFirstTurnContextTokens; self.savedTokens = savedTokens; self.warmHit = warmHit; self.recalledAfter = recalledAfter; self.createdAt = createdAt; self.completedAt = completedAt }
    enum CodingKeys: String, CodingKey {
        case id, botId, oldSessionId, newSessionId, harness, provider, model, reason, ttlSource
        case idleSec, effectiveTtlSec, hitProb, prevContextTokens
        case seedMessages, seedChars, memorySnapshotChars, estSeedTokens
        case actualFirstTurnContextTokens, savedTokens, warmHit, recalledAfter, createdAt, completedAt
    }
    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self); if let strId = try? c.decode(String.self, forKey: .id) { id = strId } else if let intId = try? c.decode(Int64.self, forKey: .id) { id = String(intId) } else { id = UUID().uuidString }; botId = (try? c.decodeIfPresent(String.self, forKey: .botId)) ?? ""; oldSessionId = try? c.decodeIfPresent(String.self, forKey: .oldSessionId); newSessionId = try? c.decodeIfPresent(String.self, forKey: .newSessionId); harness = try? c.decodeIfPresent(String.self, forKey: .harness); provider = try? c.decodeIfPresent(String.self, forKey: .provider); model = try? c.decodeIfPresent(String.self, forKey: .model); reason = (try? c.decodeIfPresent(String.self, forKey: .reason)) ?? ""; ttlSource = try? c.decodeIfPresent(String.self, forKey: .ttlSource); idleSec = (try? c.decodeIfPresent(Int.self, forKey: .idleSec)) ?? 0
        effectiveTtlSec = (try? c.decodeIfPresent(Int.self, forKey: .effectiveTtlSec)) ?? 0; hitProb = (try? c.decodeIfPresent(Double.self, forKey: .hitProb)) ?? 0; prevContextTokens = (try? c.decodeIfPresent(Int.self, forKey: .prevContextTokens)) ?? 0; seedMessages = (try? c.decodeIfPresent(Int.self, forKey: .seedMessages)) ?? 0; seedChars = (try? c.decodeIfPresent(Int.self, forKey: .seedChars)) ?? 0; memorySnapshotChars = (try? c.decodeIfPresent(Int.self, forKey: .memorySnapshotChars)) ?? 0; estSeedTokens = (try? c.decodeIfPresent(Int.self, forKey: .estSeedTokens)) ?? 0; actualFirstTurnContextTokens = (try? c.decodeIfPresent(Int.self, forKey: .actualFirstTurnContextTokens)) ?? 0; savedTokens = (try? c.decodeIfPresent(Int.self, forKey: .savedTokens)) ?? 0; warmHit = try? c.decodeIfPresent(Bool.self, forKey: .warmHit); recalledAfter = (try? c.decodeIfPresent(Bool.self, forKey: .recalledAfter)) ?? false
        createdAt = (try? c.decodeIfPresent(String.self, forKey: .createdAt)) ?? ""; completedAt = try? c.decodeIfPresent(String.self, forKey: .completedAt)
    }
    var effectiveNewTokens: Int { actualFirstTurnContextTokens > 0 ? actualFirstTurnContextTokens : estSeedTokens }; var isEstimatedNewTokens: Bool { actualFirstTurnContextTokens <= 0 && estSeedTokens > 0 }
    var effectiveSavedTokens: Int { guard actualFirstTurnContextTokens > 0 else { return 0 }; if savedTokens != 0 { return savedTokens }; if prevContextTokens > 0 { return prevContextTokens - actualFirstTurnContextTokens }; return 0 }
}
struct HarnessCacheEval: Codable, Equatable, Identifiable {
    var id: String { harness }; var harness: String; var firstTurnCount: Int; var avgFirstTurnTokens: Int; var p90FirstTurnTokens: Int; var estBasePromptTokens: Int; var avgFirstTurnDurationMs: Int; var warmTurnCount: Int; var avgCacheHitRate: Double; var passiveEvalCount: Int; var passiveHitRate: Double; var totalCacheReadTokens: Int64; var totalCacheWriteTokens: Int64; var startupHealth: String; var cacheHealth: String; var overallHealth: String
    init(harness: String = "", firstTurnCount: Int = 0, avgFirstTurnTokens: Int = 0, p90FirstTurnTokens: Int = 0, estBasePromptTokens: Int = 0, avgFirstTurnDurationMs: Int = 0, warmTurnCount: Int = 0, avgCacheHitRate: Double = 0, passiveEvalCount: Int = 0, passiveHitRate: Double = 0, totalCacheReadTokens: Int64 = 0, totalCacheWriteTokens: Int64 = 0, startupHealth: String = "no_data", cacheHealth: String = "no_data", overallHealth: String = "no_data") { self.harness = harness; self.firstTurnCount = firstTurnCount; self.avgFirstTurnTokens = avgFirstTurnTokens; self.p90FirstTurnTokens = p90FirstTurnTokens; self.estBasePromptTokens = estBasePromptTokens; self.avgFirstTurnDurationMs = avgFirstTurnDurationMs; self.warmTurnCount = warmTurnCount; self.avgCacheHitRate = avgCacheHitRate; self.passiveEvalCount = passiveEvalCount; self.passiveHitRate = passiveHitRate; self.totalCacheReadTokens = totalCacheReadTokens; self.totalCacheWriteTokens = totalCacheWriteTokens; self.startupHealth = startupHealth; self.cacheHealth = cacheHealth; self.overallHealth = overallHealth }
    enum CodingKeys: String, CodingKey {
        case harness, firstTurnCount, avgFirstTurnTokens, p90FirstTurnTokens
        case estBasePromptTokens, avgFirstTurnDurationMs, warmTurnCount, avgCacheHitRate
        case passiveEvalCount, passiveHitRate, totalCacheReadTokens, totalCacheWriteTokens
        case startupHealth, cacheHealth, overallHealth
    }
    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self); harness = (try? c.decodeIfPresent(String.self, forKey: .harness)) ?? ""; firstTurnCount = (try? c.decodeIfPresent(Int.self, forKey: .firstTurnCount)) ?? 0; avgFirstTurnTokens = (try? c.decodeIfPresent(Int.self, forKey: .avgFirstTurnTokens)) ?? 0; p90FirstTurnTokens = (try? c.decodeIfPresent(Int.self, forKey: .p90FirstTurnTokens)) ?? 0; estBasePromptTokens = (try? c.decodeIfPresent(Int.self, forKey: .estBasePromptTokens)) ?? 0; avgFirstTurnDurationMs = (try? c.decodeIfPresent(Int.self, forKey: .avgFirstTurnDurationMs)) ?? 0; warmTurnCount = (try? c.decodeIfPresent(Int.self, forKey: .warmTurnCount)) ?? 0; avgCacheHitRate = (try? c.decodeIfPresent(Double.self, forKey: .avgCacheHitRate)) ?? 0; passiveEvalCount = (try? c.decodeIfPresent(Int.self, forKey: .passiveEvalCount)) ?? 0; passiveHitRate = (try? c.decodeIfPresent(Double.self, forKey: .passiveHitRate)) ?? 0
        totalCacheReadTokens = (try? c.decodeIfPresent(Int64.self, forKey: .totalCacheReadTokens)) ?? 0; totalCacheWriteTokens = (try? c.decodeIfPresent(Int64.self, forKey: .totalCacheWriteTokens)) ?? 0; startupHealth = (try? c.decodeIfPresent(String.self, forKey: .startupHealth)) ?? "no_data"; cacheHealth = (try? c.decodeIfPresent(String.self, forKey: .cacheHealth)) ?? "no_data"; overallHealth = (try? c.decodeIfPresent(String.self, forKey: .overallHealth)) ?? "no_data"
    }
}
struct ContextRotationDiagnostic: Codable, Equatable, Hashable, Identifiable {
    var code: String; var severity: String; var count: Int; var rate: Double; var tokens: Int; var id: String { code }
    init(code: String = "", severity: String = "info", count: Int = 0, rate: Double = 0, tokens: Int = 0) { self.code = code; self.severity = severity; self.count = count; self.rate = rate; self.tokens = tokens }
    enum CodingKeys: String, CodingKey { case code, severity, count, rate, tokens }
    init(from decoder: Decoder) throws { let c = try decoder.container(keyedBy: CodingKeys.self); code = (try? c.decodeIfPresent(String.self, forKey: .code)) ?? ""; severity = (try? c.decodeIfPresent(String.self, forKey: .severity)) ?? "info"; count = (try? c.decodeIfPresent(Int.self, forKey: .count)) ?? 0; rate = (try? c.decodeIfPresent(Double.self, forKey: .rate)) ?? 0; tokens = (try? c.decodeIfPresent(Int.self, forKey: .tokens)) ?? 0 }
}
struct ContextStatsSummary: Codable, Equatable {
    var days: Int; var botId: String?; var totalCacheHitRate: Double; var cacheHitCount: Int; var cacheEvalCount: Int; var rotationCount: Int; var completedRotationCount: Int; var avgFirstTurnContextTokens: Int; var totalSavedTokens: Int; var platformPromptChars: Int; var platformPromptEstTokens: Int; var harnessEvaluations: [HarnessCacheEval]; var effectiveSavingsRatio: Double; var missedColdTurns: Int; var missedColdTokens: Int; var prematureRotationCount: Int; var warmActionCount: Int; var warmTooLateCount: Int; var warmHitRate: Double; var postRotationRecallCount: Int; var postRotationRecallRate: Double; var negativeSavingsCount: Int; var diagnostics: [ContextRotationDiagnostic]; var recentRotations: [ContextRotationRecord]
    init(days: Int = 30, botId: String? = nil, totalCacheHitRate: Double = 0, cacheHitCount: Int = 0, cacheEvalCount: Int = 0, rotationCount: Int = 0, completedRotationCount: Int = 0, avgFirstTurnContextTokens: Int = 0, totalSavedTokens: Int = 0, platformPromptChars: Int = 0, platformPromptEstTokens: Int = 0, harnessEvaluations: [HarnessCacheEval] = [], effectiveSavingsRatio: Double = 0, missedColdTurns: Int = 0, missedColdTokens: Int = 0, prematureRotationCount: Int = 0, warmActionCount: Int = 0, warmTooLateCount: Int = 0, warmHitRate: Double = 0, postRotationRecallCount: Int = 0, postRotationRecallRate: Double = 0, negativeSavingsCount: Int = 0, diagnostics: [ContextRotationDiagnostic] = [], recentRotations: [ContextRotationRecord] = []) {
        self.days = days; self.botId = botId; self.totalCacheHitRate = totalCacheHitRate; self.cacheHitCount = cacheHitCount; self.cacheEvalCount = cacheEvalCount; self.rotationCount = rotationCount; self.completedRotationCount = completedRotationCount; self.avgFirstTurnContextTokens = avgFirstTurnContextTokens; self.totalSavedTokens = totalSavedTokens; self.platformPromptChars = platformPromptChars; self.platformPromptEstTokens = platformPromptEstTokens; self.harnessEvaluations = harnessEvaluations; self.effectiveSavingsRatio = effectiveSavingsRatio; self.missedColdTurns = missedColdTurns; self.missedColdTokens = missedColdTokens; self.prematureRotationCount = prematureRotationCount; self.warmActionCount = warmActionCount; self.warmTooLateCount = warmTooLateCount; self.warmHitRate = warmHitRate; self.postRotationRecallCount = postRotationRecallCount; self.postRotationRecallRate = postRotationRecallRate
        self.negativeSavingsCount = negativeSavingsCount; self.diagnostics = diagnostics; self.recentRotations = recentRotations
    }
    enum CodingKeys: String, CodingKey {
        case days, botId, totalCacheHitRate, cacheHitCount, cacheEvalCount
        case rotationCount, completedRotationCount, avgFirstTurnContextTokens
        case totalSavedTokens, platformPromptChars, platformPromptEstTokens
        case harnessEvaluations, effectiveSavingsRatio, missedColdTurns, missedColdTokens
        case prematureRotationCount, warmActionCount, warmTooLateCount, warmHitRate
        case postRotationRecallCount, postRotationRecallRate, negativeSavingsCount
        case diagnostics, recentRotations
    }
    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self); days = (try? c.decodeIfPresent(Int.self, forKey: .days)) ?? 30; botId = try? c.decodeIfPresent(String.self, forKey: .botId); totalCacheHitRate = (try? c.decodeIfPresent(Double.self, forKey: .totalCacheHitRate)) ?? 0; cacheHitCount = (try? c.decodeIfPresent(Int.self, forKey: .cacheHitCount)) ?? 0; cacheEvalCount = (try? c.decodeIfPresent(Int.self, forKey: .cacheEvalCount)) ?? 0; rotationCount = (try? c.decodeIfPresent(Int.self, forKey: .rotationCount)) ?? 0; completedRotationCount = (try? c.decodeIfPresent(Int.self, forKey: .completedRotationCount)) ?? 0; avgFirstTurnContextTokens = (try? c.decodeIfPresent(Int.self, forKey: .avgFirstTurnContextTokens)) ?? 0; totalSavedTokens = (try? c.decodeIfPresent(Int.self, forKey: .totalSavedTokens)) ?? 0; platformPromptChars = (try? c.decodeIfPresent(Int.self, forKey: .platformPromptChars)) ?? 0
        platformPromptEstTokens = (try? c.decodeIfPresent(Int.self, forKey: .platformPromptEstTokens)) ?? 0; harnessEvaluations = (try? c.decodeIfPresent([HarnessCacheEval].self, forKey: .harnessEvaluations)) ?? []; effectiveSavingsRatio = (try? c.decodeIfPresent(Double.self, forKey: .effectiveSavingsRatio)) ?? 0; missedColdTurns = (try? c.decodeIfPresent(Int.self, forKey: .missedColdTurns)) ?? 0; missedColdTokens = (try? c.decodeIfPresent(Int.self, forKey: .missedColdTokens)) ?? 0; prematureRotationCount = (try? c.decodeIfPresent(Int.self, forKey: .prematureRotationCount)) ?? 0; warmActionCount = (try? c.decodeIfPresent(Int.self, forKey: .warmActionCount)) ?? 0; warmTooLateCount = (try? c.decodeIfPresent(Int.self, forKey: .warmTooLateCount)) ?? 0; warmHitRate = (try? c.decodeIfPresent(Double.self, forKey: .warmHitRate)) ?? 0; postRotationRecallCount = (try? c.decodeIfPresent(Int.self, forKey: .postRotationRecallCount)) ?? 0
        postRotationRecallRate = (try? c.decodeIfPresent(Double.self, forKey: .postRotationRecallRate)) ?? 0; negativeSavingsCount = (try? c.decodeIfPresent(Int.self, forKey: .negativeSavingsCount)) ?? 0; diagnostics = (try? c.decodeIfPresent([ContextRotationDiagnostic].self, forKey: .diagnostics)) ?? []; recentRotations = (try? c.decodeIfPresent([ContextRotationRecord].self, forKey: .recentRotations)) ?? []
    }
}
private let modelIsoLock = NSLock()
private let modelIsoFracFormatter: ISO8601DateFormatter = { let f = ISO8601DateFormatter(); f.formatOptions = [.withInternetDateTime, .withFractionalSeconds]; return f }()
private let modelIsoPlainFormatter: ISO8601DateFormatter = { let f = ISO8601DateFormatter(); f.formatOptions = [.withInternetDateTime]; return f }()
@inline(__always)
private func rfc3339Digit(_ b: UInt8) -> Int? { guard b >= 48 && b <= 57 else { return nil }; return Int(b - 48) }
@inline(__always)
private func rfc3339Parse2(_ buf: UnsafeBufferPointer<UInt8>, _ i: Int) -> Int? { guard let a = rfc3339Digit(buf[i]), let b = rfc3339Digit(buf[i + 1]) else { return nil }; return a * 10 + b }
@inline(__always)
private func rfc3339Parse4(_ buf: UnsafeBufferPointer<UInt8>, _ i: Int) -> Int? { guard let a = rfc3339Parse2(buf, i), let b = rfc3339Parse2(buf, i + 2) else { return nil }; return a * 100 + b }
@inline(__always)
private func rfc3339DaysFromCivil(year: Int, month: Int, day: Int) -> Int64 {
    var y = year; if month <= 2 { y -= 1 }
    let era = (y >= 0 ? y : y - 399) / 400
    let yoe = y - era * 400
    let mp = month + (month > 2 ? -3 : 9)
    let doy = (153 * mp + 2) / 5 + day - 1
    let doe = yoe * 365 + yoe / 4 - yoe / 100 + doy
    return Int64(era) * 146097 + Int64(doe) - 719468
}
private func parseRFC3339EpochMsBuffer(_ buf: UnsafeBufferPointer<UInt8>) -> Int64? {
    let n = buf.count
    guard n >= 20, buf[4] == 45, buf[7] == 45, (buf[10] == 84 || buf[10] == 116 || buf[10] == 32), buf[13] == 58, buf[16] == 58 else { return nil }
    guard let year = rfc3339Parse4(buf, 0),
          let month = rfc3339Parse2(buf, 5), month >= 1, month <= 12,
          let day = rfc3339Parse2(buf, 8), day >= 1, day <= 31,
          let hour = rfc3339Parse2(buf, 11), hour >= 0, hour <= 23,
          let minute = rfc3339Parse2(buf, 14), minute >= 0, minute <= 59,
          let second = rfc3339Parse2(buf, 17), second >= 0, second <= 60 else { return nil }
    var idx = 19; var millis: Int64 = 0
    if idx < n && buf[idx] == 46 {
        idx += 1; var fracDigits = 0; var scale: Int64 = 100
        while idx < n, let d = rfc3339Digit(buf[idx]) {
            if scale > 0 { millis += Int64(d) * scale; scale /= 10 }
            fracDigits += 1; idx += 1
        }
        guard fracDigits > 0 else { return nil }
    }
    var tzOffsetSec: Int64 = 0; guard idx < n else { return nil }
    if buf[idx] == 90 || buf[idx] == 122 {
        guard idx + 1 == n else { return nil }
    } else if buf[idx] == 43 || buf[idx] == 45 {
        let sign: Int64 = buf[idx] == 43 ? 1 : -1; idx += 1
        if idx + 5 == n, buf[idx + 2] == 58,
           let tzH = rfc3339Parse2(buf, idx), tzH <= 23,
           let tzM = rfc3339Parse2(buf, idx + 3), tzM <= 59 {
            tzOffsetSec = sign * Int64(tzH * 3600 + tzM * 60)
        } else if idx + 4 == n,
                  let tzH = rfc3339Parse2(buf, idx), tzH <= 23,
                  let tzM = rfc3339Parse2(buf, idx + 2), tzM <= 59 {
            tzOffsetSec = sign * Int64(tzH * 3600 + tzM * 60)
        } else {
            return nil
        }
    } else { return nil }
    let days = rfc3339DaysFromCivil(year: year, month: month, day: day)
    let totalSec = days * 86_400 + Int64(hour * 3600 + minute * 60 + min(second, 59)) - tzOffsetSec
    return totalSec * 1000 + millis
}
func parseFastRFC3339EpochMs(_ s: String) -> Int64? {
    if let res = s.utf8.withContiguousStorageIfAvailable({ parseRFC3339EpochMsBuffer($0) }) { return res }
    return Array(s.utf8).withUnsafeBufferPointer { parseRFC3339EpochMsBuffer($0) }
}
func parseFlexibleEpochMsString(_ raw: String) -> Int64? { let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines); guard !trimmed.isEmpty else { return nil }; if let num = Int64(trimmed) { return num }; if let fast = parseFastRFC3339EpochMs(trimmed) { return fast }; modelIsoLock.lock(); let d = modelIsoFracFormatter.date(from: trimmed) ?? modelIsoPlainFormatter.date(from: trimmed); modelIsoLock.unlock(); if let d { return Int64((d.timeIntervalSince1970 * 1000.0).rounded()) }; return nil }
func decodeFlexibleEpochMs<K: CodingKey>(from c: KeyedDecodingContainer<K>, forKey key: K) -> Int64? { if let i = try? c.decodeIfPresent(Int64.self, forKey: key) { return i }; if let d = try? c.decodeIfPresent(Double.self, forKey: key), d.isFinite { return Int64(d.rounded()) }; if let s = try? c.decodeIfPresent(String.self, forKey: key) { return parseFlexibleEpochMsString(s) }; return nil }
struct LiveTurnStep: Codable, Hashable, Identifiable {
    var seq: Int; var kind: String?; var tool: String?; var createdAt: Int64?; var order: Int64?
    var id: Int { seq }
    var createdDate: Date? { guard let createdAt, createdAt > 0 else { return nil }; return Date(timeIntervalSince1970: Double(createdAt) / 1000.0) }
    init(seq: Int, kind: String? = nil, tool: String? = nil, createdAt: Int64? = nil, order: Int64? = nil) { self.seq = seq; self.kind = kind; self.tool = tool; self.createdAt = createdAt; self.order = order }
    enum CodingKeys: String, CodingKey { case seq, kind, tool, createdAt, order }
    init(from decoder: Decoder) throws { let c = try decoder.container(keyedBy: CodingKeys.self); seq = (try? c.decodeIfPresent(Int.self, forKey: .seq)) ?? 0; kind = try? c.decodeIfPresent(String.self, forKey: .kind); tool = try? c.decodeIfPresent(String.self, forKey: .tool); createdAt = decodeFlexibleEpochMs(from: c, forKey: .createdAt); order = try? c.decodeIfPresent(Int64.self, forKey: .order) }
}
struct LiveTurnSegment: Codable, Hashable, Identifiable {
    var seq: Int; var kind: String; var text: String; var createdAt: Int64?; var order: Int64?
    var id: String { "\(seq)-\(kind)" }
    var createdDate: Date? { guard let createdAt, createdAt > 0 else { return nil }; return Date(timeIntervalSince1970: Double(createdAt) / 1000.0) }
    init(seq: Int, kind: String, text: String, createdAt: Int64? = nil, order: Int64? = nil) { self.seq = seq; self.kind = kind; self.text = text; self.createdAt = createdAt; self.order = order }
    enum CodingKeys: String, CodingKey { case seq, kind, text, createdAt, order }
    init(from decoder: Decoder) throws { let c = try decoder.container(keyedBy: CodingKeys.self); seq = (try? c.decodeIfPresent(Int.self, forKey: .seq)) ?? 0; kind = (try? c.decodeIfPresent(String.self, forKey: .kind)) ?? "prose"; text = (try? c.decodeIfPresent(String.self, forKey: .text)) ?? ""; createdAt = decodeFlexibleEpochMs(from: c, forKey: .createdAt); order = try? c.decodeIfPresent(Int64.self, forKey: .order) }
}
struct LiveTurnPlan: Codable, Hashable {
    var done: Int; var total: Int; var current: String?
    init(done: Int, total: Int, current: String? = nil) { self.done = done; self.total = total; self.current = current }
}
struct LiveTurnRetry: Codable, Hashable {
    var attempt: Int; var reason: String?; var delayMs: Int64?
    init(attempt: Int, reason: String? = nil, delayMs: Int64? = nil) { self.attempt = attempt; self.reason = reason; self.delayMs = delayMs }
}
struct LiveTurn: Codable, Hashable {
    var turnId: String; var sessionId: String?; var turn: Int?; var startedAt: Int64?; var afterMessageId: String?; var steps: [LiveTurnStep]?; var tools: [String]?; var toolCount: Int?; var lastTool: String?; var text: String?; var segmentSeq: Int?; var interimKind: String?; var interimText: String?; var interimOrder: Int64?; var segments: [LiveTurnSegment]?; var plan: LiveTurnPlan?; var retry: LiveTurnRetry?; var textOffset: Int?; var interimOffset: Int?
    var startedDate: Date? { guard let startedAt, startedAt > 0 else { return nil }; return Date(timeIntervalSince1970: Double(startedAt) / 1000.0) }
    var sortedSteps: [LiveTurnStep] {
        guard let steps, steps.count > 1 else { return steps ?? [] }
        for i in 1..<steps.count where steps[i].seq < steps[i - 1].seq {
            return steps.sorted { $0.seq < $1.seq }
        }
        return steps
    }
    var sortedSegments: [LiveTurnSegment] {
        guard let segments, segments.count > 1 else { return segments ?? [] }
        for i in 1..<segments.count where segments[i].seq < segments[i - 1].seq {
            return segments.sorted { $0.seq < $1.seq }
        }
        return segments
    }
    init(turnId: String, sessionId: String? = nil, turn: Int? = nil, startedAt: Int64? = nil, afterMessageId: String? = nil, steps: [LiveTurnStep]? = nil, tools: [String]? = nil, toolCount: Int? = nil, lastTool: String? = nil, text: String? = nil, segmentSeq: Int? = nil, interimKind: String? = nil, interimText: String? = nil, interimOrder: Int64? = nil, segments: [LiveTurnSegment]? = nil, plan: LiveTurnPlan? = nil, retry: LiveTurnRetry? = nil, textOffset: Int? = nil, interimOffset: Int? = nil) { self.turnId = turnId; self.sessionId = sessionId; self.turn = turn; self.startedAt = startedAt; self.afterMessageId = afterMessageId; self.steps = steps; self.tools = tools; self.toolCount = toolCount; self.lastTool = lastTool; self.text = text; self.segmentSeq = segmentSeq; self.interimKind = interimKind; self.interimText = interimText; self.interimOrder = interimOrder; self.segments = segments; self.plan = plan; self.retry = retry; self.textOffset = textOffset; self.interimOffset = interimOffset }
    enum CodingKeys: String, CodingKey {
        case turnId, sessionId, turn, startedAt, afterMessageId, steps, tools, toolCount, lastTool, text
        case segmentSeq, interimKind, interimText, interimOrder, segments, plan, retry, textOffset, interimOffset
    }
    init(from decoder: Decoder) throws { let c = try decoder.container(keyedBy: CodingKeys.self); turnId = (try? c.decodeIfPresent(String.self, forKey: .turnId)) ?? ""; sessionId = try? c.decodeIfPresent(String.self, forKey: .sessionId); turn = try? c.decodeIfPresent(Int.self, forKey: .turn); startedAt = decodeFlexibleEpochMs(from: c, forKey: .startedAt); afterMessageId = try? c.decodeIfPresent(String.self, forKey: .afterMessageId); steps = try? c.decodeIfPresent([LiveTurnStep].self, forKey: .steps); tools = try? c.decodeIfPresent([String].self, forKey: .tools); toolCount = try? c.decodeIfPresent(Int.self, forKey: .toolCount); lastTool = try? c.decodeIfPresent(String.self, forKey: .lastTool); text = try? c.decodeIfPresent(String.self, forKey: .text); segmentSeq = try? c.decodeIfPresent(Int.self, forKey: .segmentSeq); interimKind = try? c.decodeIfPresent(String.self, forKey: .interimKind); interimText = try? c.decodeIfPresent(String.self, forKey: .interimText); interimOrder = try? c.decodeIfPresent(Int64.self, forKey: .interimOrder); segments = try? c.decodeIfPresent([LiveTurnSegment].self, forKey: .segments); plan = try? c.decodeIfPresent(LiveTurnPlan.self, forKey: .plan); if let r = try? c.decodeIfPresent(LiveTurnRetry.self, forKey: .retry), r.attempt > 0 { retry = r } else { retry = nil }; textOffset = try? c.decodeIfPresent(Int.self, forKey: .textOffset); interimOffset = try? c.decodeIfPresent(Int.self, forKey: .interimOffset) }
}
struct QueuedItem: Codable, Identifiable, Hashable {
    var id: Int64; var text: String; var preview: String?; var kind: String?; var editable: Bool?; var mode: String; var priority: Int; var source: String?; var fromBotId: String?; var createdAt: String?; var mediaCount: Int?
    var replyTo: MessageReplyTo? = nil
    var forwardedFrom: MessageForwardedFrom? = nil
    var clientMsgId: String? = nil
    var resolvedKind: String { let explicit = (kind ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased(); if !explicit.isEmpty { return explicit }; if !(fromBotId ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { return "bot" }; let src = (source ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased(); if src.hasPrefix("bot:") || src.hasPrefix("bot_reply:") { return "bot" }; if src == "task" || src.hasPrefix("task:") { return "task" }; if src == "ripple" || src.hasPrefix("ripple:") { return "ripple" }; if src == "routine" || src.hasPrefix("routine:") { return "routine" }; if src == "system" || src.hasPrefix("system:") || src == "card" || src.hasPrefix("card:") || src == "terminal" || src.hasPrefix("terminal:") || src == "webhook" || src == "auto_compact" { return "system" }; return "user" }
    var isUserItem: Bool { resolvedKind == "user" }; var isEditable: Bool { editable ?? isUserItem }
}
struct WakeupWaitTarget: Codable, Hashable, Identifiable {
    var kind: String; var id: String; var label: String?; var botId: String?; var done: Bool?
    var targetKey: String { "\(kind):\(id)" }
    var dictionaryValue: [String: Any] {
        var d: [String: Any] = ["kind": kind, "id": id]
        if let label, !label.isEmpty { d["label"] = label }
        if let botId, !botId.isEmpty { d["botId"] = botId }
        return d
    }
}
struct DeferredWakeup: Codable, Identifiable, Hashable {
    var id: String
    var targetKind: String
    var targetId: String
    var waitTargets: [WakeupWaitTarget]?
    var waitMode: String?
    var fireAt: String?
    var timeoutAt: String?
    var prompt: String
    var passSummary: Bool?
    var status: String
    var triggerReason: String?
    var createdByBotId: String?
    var createdByTaskId: String?
    var createdAt: String
    var updatedAt: String?
    var isActivePending: Bool { status == "pending" || status == "ready" }
}
struct WakeupsResp: Decodable { var wakeups: [DeferredWakeup]? }
struct WakeupResp: Decodable { var wakeup: DeferredWakeup }
struct ComposerPrediction: Codable, Hashable, Sendable {
    var botId: String
    var sessionId: String? = nil
    var messageId: String? = nil
    var text: String
    var epoch: UInt64? = nil
    var createdAt: String? = nil
}
struct ComposerPredictionTriggerResponse: Decodable, Equatable, Sendable {
    var status: String? = nil
    var reason: String? = nil
    var prediction: ComposerPrediction? = nil
}
struct BotStatus: Codable, Identifiable, Hashable {
    var id: String; var name: String?; var tag: String?; var description: String?; var avatar: String?; var color: String?; var workspace: String?; var harness: String?; var model: String?; var modelOptions: [String: String]? = nil
    var subagentHarness: String? = nil; var subagentModel: String? = nil
    var isPrimary: Bool? = nil
    var harnessInherited: Bool? = nil
    var modelInherited: Bool?; var privateSessions: Bool?; var desktopTarget: String?; var projectTarget: String?; var browserMode: String?; var permissionMode: String?; var permissionModeInherited: Bool? = nil
    var workspaceSandbox: Bool? = nil
    var coordinatorCanApprove: Bool? = nil
    var effectiveCoordinatorCanApprove: Bool? = nil
    var allowedProjects: [String]?; var envRefs: [String]?; var requiresBins: [String]?; var setupCommand: String?; var archivedSessions: Int?; var busy: Bool?; var activeTaskCount: Int? = nil; var compacting: Bool?; var supportsSteer: Bool?; var queued: Int?; var queueHeld: Bool?; var queuedItems: [QueuedItem]?; var pendingWakeups: [DeferredWakeup]? = nil; var session: SessionRecord?; var sessionContext: SessionContextConfig?; var liveTurn: LiveTurn?; var instructions: String?; var latestStage: StageRef?
    var lastMessage: ChatMessage? = nil
    var composerPrediction: ComposerPrediction? = nil
    var routineErrorCount: Int?
    var unreadCount: Int? = nil
    var lastReadAt: String? = nil
    var lastReadMsgId: String? = nil
    var firstUnreadMsgId: String? = nil
    var manualUnread: Bool? = nil
    var displayName: String { (name ?? "").isEmpty ? id : name! }; var trimmedTag: String { guard let tag, !tag.isEmpty else { return "" }; let u = tag.utf8; if let f = u.first, let l = u.last, f > 0x20 && f < 0x80 && l > 0x20 && l < 0x80 { return tag }; return tag.trimmingCharacters(in: .whitespacesAndNewlines) }; var isPrimaryBot: Bool { isPrimary == true }; var isBusy: Bool { busy ?? false }; var isCompacting: Bool { compacting == true }; var isWorkspaceSandboxEnabled: Bool { workspaceSandbox == true }; var failingRoutineCount: Int { routineErrorCount ?? 0 }
}
struct MessageMedia: Codable, Identifiable, Hashable, Sendable {
    var id: String; var kind: String?; var url: String; var mimeType: String?; var name: String?; var alt: String?; var size: Int64?; var workspacePath: String? = nil
    static let previewableImageExtensions: Set<String> = [
        "png", "jpg", "jpeg", "gif", "webp", "bmp", "avif", "heic", "heif", "ico"
    ]
    var isImage: Bool {
        if kind == "image" { return true }
        if let rawMime = mimeType {
            let base = rawMime.split(separator: ";", maxSplits: 1).first
                .map { String($0).trimmingCharacters(in: .whitespacesAndNewlines).lowercased() } ?? ""
            if base.hasPrefix("image/") && !base.contains("svg") { return true }
        }
        let candidates = [
            name ?? "",
            url.split(separator: "?", maxSplits: 1).first.map(String.init) ?? url,
            id
        ]
        for raw in candidates {
            let clean = raw.split(separator: "#", maxSplits: 1).first.map(String.init) ?? raw
            let ext = (clean as NSString).pathExtension.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
            if !ext.isEmpty && Self.previewableImageExtensions.contains(ext) { return true }
        }
        return false
    }
    var isHTMLAttachment: Bool {
        if isImage { return false }
        let cleanID = id.trimmingCharacters(in: .whitespacesAndNewlines)
        let cleanURL = url.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !cleanID.isEmpty, !cleanID.hasPrefix("pending_"), cleanURL.hasPrefix("/api/media/") else { return false }
        if let rawMime = mimeType {
            let base = rawMime.split(separator: ";", maxSplits: 1).first.map { String($0).trimmingCharacters(in: .whitespacesAndNewlines).lowercased() } ?? ""
            if base == "text/html" || base == "application/xhtml+xml" { return true }
        }
        let candidates = [name ?? "", cleanURL.split(separator: "?", maxSplits: 1).first.map(String.init) ?? cleanURL, cleanID]
        for raw in candidates {
            let lower = raw.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
            if lower.hasSuffix(".html") || lower.hasSuffix(".htm") || lower.hasSuffix(".xhtml") { return true }
        }
        return false
    }
    var isXlsxAttachment: Bool {
        if isImage { return false }
        let cleanID = id.trimmingCharacters(in: .whitespacesAndNewlines)
        let cleanURL = url.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !cleanID.isEmpty, !cleanID.hasPrefix("pending_"), cleanURL.hasPrefix("/api/media/") else { return false }
        if let rawMime = mimeType {
            let base = rawMime.split(separator: ";", maxSplits: 1).first.map { String($0).trimmingCharacters(in: .whitespacesAndNewlines).lowercased() } ?? ""
            if base == "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet" || base == "application/vnd.ms-excel.sheet.macroenabled.12" { return true }
        }
        let candidates = [name ?? "", cleanURL.split(separator: "?", maxSplits: 1).first.map(String.init) ?? cleanURL, cleanID]
        for raw in candidates {
            let lower = raw.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
            if lower.hasSuffix(".xlsx") { return true }
        }
        return false
    }
    var isPreviewableTextAttachment: Bool {
        if isImage || isHTMLAttachment || isXlsxAttachment { return false }
        return PastedTextAttachmentPolicy.isPreviewableTextAttachment(name: name, mimeType: mimeType, isImage: isImage)
    }
    var isMarkdownAttachment: Bool {
        PastedTextAttachmentPolicy.isMarkdownAttachment(name: name, mimeType: mimeType)
    }
    func thumbURL(_ size: Int = 480) -> String { guard url.hasPrefix("/api/media/") else { return url }; let sep = url.contains("?") ? "&" : "?"; return "\(url)\(sep)thumb=\(size)" }
}
struct ChatCardField: Codable, Hashable { var label: String; var value: String; var mono: Bool? }
struct ChatCardOption: Codable, Identifiable, Hashable { var id: String; var label: String; var description: String?; var badge: String? }
struct ChatCardChoice: Codable, Hashable { var value: String; var labelKey: String?; var label: String? }
struct ChatCardSetting: Codable, Hashable, Identifiable {
    var key: String; var target: String?; var scope: String? = nil; var targetName: String? = nil; var control: String?; var labelKey: String?; var label: String?; var harnessKey: String?; var harness: String?; var allowEmpty: Bool?; var min: Int?; var max: Int?; var unit: String?; var choices: [ChatCardChoice]?; var currentValue: JSONValue? = nil; var hasCurrent: Bool? = nil; var value: JSONValue?; var applied: JSONValue?
    var slotKey: String { let t = (target ?? "").trimmingCharacters(in: .whitespacesAndNewlines); let k = key.trimmingCharacters(in: .whitespacesAndNewlines); return t.isEmpty ? k : "\(t)::\(k)" }; var id: String { slotKey }
}
struct ChatCardAction: Codable, Identifiable, Hashable { var id: String; var label: String; var style: String?; var kind: String?; var payload: [String: JSONValue]? = nil }
struct ChatCardItem: Codable, Identifiable, Hashable {
    var id: String; var title: String; var description: String? = nil; var badge: String? = nil; var actions: [ChatCardAction]? = nil; var status: String? = nil; var resolvedActionId: String? = nil; var resolvedActionKind: String? = nil; var resolvedLabel: String? = nil; var resultSummary: String? = nil; var errorText: String? = nil; var resolvedAt: String? = nil
}
struct ChatCard: Codable, Identifiable, Hashable {
    var id: String; var kind: String?; var code: String? = nil; var badge: String?; var scope: String? = nil; var targetHostId: String? = nil; var targetHostName: String? = nil; var title: String; var description: String?; var fields: [ChatCardField]?; var settings: [ChatCardSetting]?; var options: [ChatCardOption]?; var items: [ChatCardItem]? = nil; var selectedOption: String?; var actions: [ChatCardAction]?; var status: String; var revision: Int? = nil; var resolvedActionId: String?; var resolvedLabel: String?; var resolvedReason: String? = nil; var resultSummary: String?; var errorText: String?; var resolvedAt: String?; var wakeOnResolve: Bool?
    var continuePrompt: String?
    var taskId: String? = nil; var taskAlias: String? = nil; var taskTitle: String? = nil; var rippleId: String? = nil
}
enum ActionCardTerminalTone: Equatable, Hashable {
    case positive
    case neutral
    case danger
}
struct ActionCardTerminalState: Equatable, Hashable {
    let key: String
    let tone: ActionCardTerminalTone
}
enum ActionCardTerminalLogic {
    static let taskSystemCardCodes: Set<String> = [
        "task_stalled",
        "task_recovery_confirm",
        "task_recovery_offline",
    ]
    static func isTaskSystemCard(_ card: ChatCard) -> Bool {
        guard let code = card.code?.trimmingCharacters(in: .whitespacesAndNewlines), !code.isEmpty else {
            return false
        }
        return taskSystemCardCodes.contains(code)
    }
    static func resolveTaskAttribution(for card: ChatCard, fallbackTaskTitle: String? = nil) -> String? {
        let alias = (card.taskAlias ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let title = (card.taskTitle ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let fieldTask = (card.fields ?? [])
            .first(where: { $0.label.trimmingCharacters(in: .whitespacesAndNewlines).caseInsensitiveCompare("Task") == .orderedSame })?
            .value.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        let fallback = (fallbackTaskTitle ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let primaryName = !title.isEmpty ? title : (!fieldTask.isEmpty ? fieldTask : fallback)
        if !alias.isEmpty {
            let atAlias = "@\(alias)"
            if primaryName.isEmpty || primaryName.caseInsensitiveCompare(atAlias) == .orderedSame {
                return atAlias
            }
            return "\(atAlias) · \(primaryName)"
        }
        if !primaryName.isEmpty {
            return primaryName
        }
        let tid = (card.taskId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return tid.isEmpty ? nil : tid
    }
    static func resolveTaskCardTerminalState(_ card: ChatCard) -> ActionCardTerminalState? {
        guard isTaskSystemCard(card) else { return nil }
        let st = card.status.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        guard st == "confirmed" || st == "dismissed" else { return nil }
        let rawReason = (card.resolvedReason ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let rawAction = (card.resolvedActionId ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let rawLabel = (card.resolvedLabel ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        for candidate in [rawReason, rawAction, rawLabel] where !candidate.isEmpty {
            if let mapped = mapTaskCardReason(candidate) {
                return mapped
            }
        }
        let summaryLower = (card.resultSummary ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if !summaryLower.isEmpty {
            if summaryLower.contains("auto-stopped") || summaryLower.contains("auto-aborted") {
                return ActionCardTerminalState(key: "cardTaskStallStatusAutoAborted", tone: .danger)
            }
            if summaryLower.contains("resumed") {
                return ActionCardTerminalState(key: "cardTaskStallStatusResumed", tone: .positive)
            }
            if summaryLower.contains("completed") {
                return ActionCardTerminalState(key: "cardTaskStallStatusCompleted", tone: .positive)
            }
            if summaryLower.contains("failed") || summaryLower.contains("quota") {
                return ActionCardTerminalState(key: "cardTaskStallStatusFailed", tone: .danger)
            }
            if summaryLower.contains("re-dispatched") || summaryLower.contains("redispatch") {
                return ActionCardTerminalState(key: "cardTaskStallStatusRedispatched", tone: .positive)
            }
            if summaryLower.contains("continuing to wait") || summaryLower.contains("kept waiting") {
                return ActionCardTerminalState(key: "cardTaskStallStatusKeepWaiting", tone: .positive)
            }
            if summaryLower.contains("stopped") {
                return ActionCardTerminalState(key: "cardTaskStallStatusStopped", tone: .neutral)
            }
        }
        return st == "confirmed"
            ? ActionCardTerminalState(key: "cardStatusConfirmed", tone: .positive)
            : ActionCardTerminalState(key: "cardStatusDismissed", tone: .neutral)
    }
    private static func mapTaskCardReason(_ candidate: String) -> ActionCardTerminalState? {
        switch candidate {
        case "resumed", "resume":
            return ActionCardTerminalState(key: "cardTaskStallStatusResumed", tone: .positive)
        case "completed", "complete":
            return ActionCardTerminalState(key: "cardTaskStallStatusCompleted", tone: .positive)
        case "failed", "fail", "error", "paused_quota", "paused_offline":
            return ActionCardTerminalState(key: "cardTaskStallStatusFailed", tone: .danger)
        case "auto_aborted", "auto-aborted", "auto_stopped", "auto-stopped":
            return ActionCardTerminalState(key: "cardTaskStallStatusAutoAborted", tone: .danger)
        case "keep_waiting", "keep-waiting", "keep waiting", "kept waiting":
            return ActionCardTerminalState(key: "cardTaskStallStatusKeepWaiting", tone: .positive)
        case "stop", "stopped":
            return ActionCardTerminalState(key: "cardTaskStallStatusStopped", tone: .neutral)
        case "redispatch", "redispatched", "re-dispatch", "re-dispatched":
            return ActionCardTerminalState(key: "cardTaskStallStatusRedispatched", tone: .positive)
        case "cancelled", "canceled", "cancel", "dismiss", "dismissed":
            return ActionCardTerminalState(key: "cardStatusDismissed", tone: .neutral)
        default:
            return nil
        }
    }
    static func resolveTaskCardTerminalDetail(
        _ card: ChatCard,
        statusKey: String,
        translate: (String, [String: String]) -> String
    ) -> String? {
        let raw = (card.resultSummary ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        guard !raw.isEmpty else { return nil }
        let resumedPrefix = "Task resumed progress ("
        if raw.hasPrefix(resumedPrefix), raw.hasSuffix(")") {
            let start = raw.index(raw.startIndex, offsetBy: resumedPrefix.count)
            let end = raw.index(before: raw.endIndex)
            let action = String(raw[start..<end]).trimmingCharacters(in: .whitespacesAndNewlines)
            if !action.isEmpty {
                return translate("cardTaskStallDetailResumedAction", ["action": action])
            }
        }
        if raw.caseInsensitiveCompare("Task resumed producing progress") == .orderedSame {
            return translate("cardTaskStallDetailResumed", [:])
        }
        let lower = raw.lowercased()
        switch statusKey {
        case "cardTaskStallStatusCompleted":
            if lower == "task completed" || lower == "completed" || lower == "task turn completed" {
                return nil
            }
        case "cardTaskStallStatusKeepWaiting":
            if lower == "kept waiting" || lower == "continuing to wait" || lower == "keep waiting" {
                return nil
            }
        case "cardTaskStallStatusStopped":
            if lower == "stopped" || lower == "task stopped" || lower == "task cancelled" {
                return nil
            }
        case "cardTaskStallStatusResumed":
            if lower == "resumed" {
                return nil
            }
        case "cardTaskStallStatusFailed":
            if lower == "failed" {
                return nil
            }
        default:
            break
        }
        return raw
    }
}
struct MessageReplyTo: Codable, Hashable, Sendable {
    var messageId: String; var role: String?; var senderName: String?; var excerpt: String?; var quote: String?
    var displayExcerpt: String { let q = (quote ?? "").trimmingCharacters(in: .whitespacesAndNewlines); if !q.isEmpty { return q }; return (excerpt ?? "").trimmingCharacters(in: .whitespacesAndNewlines) }
    var jsonDictionary: [String: Any] { var d: [String: Any] = ["messageId": messageId]; if let role, !role.isEmpty { d["role"] = role }; if let senderName, !senderName.isEmpty { d["senderName"] = senderName }; if let excerpt, !excerpt.isEmpty { d["excerpt"] = excerpt }; if let quote, !quote.isEmpty { d["quote"] = quote }; return d }
}
struct ForwardedMessageItem: Codable, Hashable, Sendable {
    var messageId: String? = nil
    var role: String? = nil
    var senderName: String? = nil
    var createdAt: String? = nil
    var text: String? = nil
    var mediaIds: [String]? = nil
}
struct MessageForwardedFrom: Codable, Hashable, Sendable {
    var botId: String; var botName: String? = nil; var messageId: String = ""; var role: String? = nil; var senderName: String? = nil; var createdAt: String? = nil
    var text: String? = nil; var mediaIds: [String]? = nil; var comment: String? = nil; var hasPayload: Bool? = nil
    var merged: Bool? = nil; var items: [ForwardedMessageItem]? = nil
    var isMerged: Bool { merged == true || !(items?.isEmpty ?? true) }
}
struct PendingForwardItem: Codable, Equatable, Hashable, Sendable {
    var messageId: String
    var role: String
    var senderName: String? = nil
    var createdAt: String? = nil
    var text: String
    var media: [MessageMedia]? = nil
}
struct PendingForward: Codable, Equatable, Hashable, Sendable {
    var sourceBotId: String
    var sourceBotName: String
    var messageId: String
    var messageIds: [String]? = nil
    var role: String
    var senderName: String? = nil
    var createdAt: String? = nil
    var text: String
    var media: [MessageMedia]? = nil
    var merged: Bool? = nil
    var items: [PendingForwardItem]? = nil
    var isMerged: Bool { merged == true || !(items?.isEmpty ?? true) }
}
struct ResolvedMergedForwardItem: Equatable, Sendable {
    var item: ForwardedMessageItem
    var media: [MessageMedia]
}
struct ForwardedMessageParts: Equatable, Sendable {
    var isStructured: Bool
    var isMerged: Bool = false
    var mergedItems: [ResolvedMergedForwardItem] = []
    var forwardedText: String
    var forwardedMedia: [MessageMedia]
    var commentText: String
    var commentMedia: [MessageMedia]
}
enum MessageForwardLogic {
    @inline(__always)
    private static func isASCIIWhitespaceOrNewline(_ b: UInt8) -> Bool {
        b == 0x20 || (b >= 0x09 && b <= 0x0D)
    }

    @inline(__always)
    static func fastTrimWhitespace(_ s: String) -> String {
        let utf8 = s.utf8
        guard !utf8.isEmpty else { return s }
        var start = utf8.startIndex
        var end = utf8.endIndex
        let first = utf8[start]
        let last = utf8[utf8.index(before: end)]
        let firstIsWS = first < 0x80
            ? isASCIIWhitespaceOrNewline(first)
            : s.unicodeScalars[start].properties.isWhitespace
        let lastIsWS = last < 0x80
            ? isASCIIWhitespaceOrNewline(last)
            : s.unicodeScalars[s.unicodeScalars.index(before: end)].properties.isWhitespace
        if !firstIsWS && !lastIsWS { return s }
        while start < end {
            let b = utf8[start]
            if b < 0x80 {
                if isASCIIWhitespaceOrNewline(b) { start = utf8.index(after: start) } else { break }
            } else {
                return s.trimmingCharacters(in: .whitespacesAndNewlines)
            }
        }
        if start == end { return "" }
        while end > start {
            let prev = utf8.index(before: end)
            let b = utf8[prev]
            if b < 0x80 {
                if isASCIIWhitespaceOrNewline(b) { end = prev } else { break }
            } else {
                return s.trimmingCharacters(in: .whitespacesAndNewlines)
            }
        }
        return String(s[start..<end])
    }

    @inline(__always)
    static func hasNonWhitespace(_ s: String) -> Bool {
        let utf8 = s.utf8
        guard !utf8.isEmpty else { return false }
        var i = utf8.startIndex
        while i < utf8.endIndex {
            let b = utf8[i]
            if b < 0x80 {
                if !isASCIIWhitespaceOrNewline(b) { return true }
                i = utf8.index(after: i)
            } else {
                if !s.unicodeScalars[i].properties.isWhitespace { return true }
                i = s.unicodeScalars.index(after: i)
            }
        }
        return false
    }

    /// Single-pass line-collapsing preview snippet with early exit at `maxLen + 1` characters.
    /// Equivalent to normalizing CRLF/CR to LF, trimming each line, dropping empty lines,
    /// joining with `" "`, and truncating with `"…"`.
    static func previewSnippet(_ text: String, maxLen: Int = 220) -> String {
        guard !text.isEmpty, maxLen > 0 else { return "" }
        var out = ""
        out.reserveCapacity(min(text.utf8.count, maxLen + 4))
        var outCount = 0
        var needSpace = false
        var lineStart = text.startIndex
        let end = text.endIndex

        @inline(__always)
        func isWSOrNL(_ ch: Character) -> Bool {
            ch.isWhitespace || ch.isNewline
        }

        while lineStart < end {
            var lineEnd = lineStart
            while lineEnd < end && text[lineEnd] != "\n" && text[lineEnd] != "\r" && text[lineEnd] != "\r\n" {
                lineEnd = text.index(after: lineEnd)
            }
            var tStart = lineStart
            while tStart < lineEnd && isWSOrNL(text[tStart]) {
                tStart = text.index(after: tStart)
            }
            if tStart < lineEnd {
                var tEnd = lineEnd
                while tEnd > tStart {
                    let prev = text.index(before: tEnd)
                    if isWSOrNL(text[prev]) { tEnd = prev } else { break }
                }
                if needSpace {
                    if outCount == maxLen {
                        out.append("…")
                        return out
                    }
                    out.append(" ")
                    outCount += 1
                }
                var idx = tStart
                while idx < tEnd {
                    if outCount == maxLen {
                        out.append("…")
                        return out
                    }
                    out.append(text[idx])
                    outCount += 1
                    idx = text.index(after: idx)
                }
                needSpace = true
            }
            if lineEnd < end {
                lineStart = text.index(after: lineEnd)
            } else {
                break
            }
        }
        return out
    }

    static func buildPendingForward(
        sourceBotId: String,
        sourceBotName: String,
        message: ChatMessage
    ) -> PendingForward {
        let cleanBotId = sourceBotId.trimmingCharacters(in: .whitespacesAndNewlines)
        let cleanBotName = sourceBotName.trimmingCharacters(in: .whitespacesAndNewlines)
        let normalizedBotName = cleanBotName.isEmpty ? cleanBotId : cleanBotName
        let cleanRole = message.role.trimmingCharacters(in: .whitespacesAndNewlines)
        let role = cleanRole.isEmpty ? "assistant" : cleanRole
        let senderName = role.lowercased() == "user" ? "user" : normalizedBotName
        let trimmedText = message.body.trimmingCharacters(in: .whitespacesAndNewlines)
        let media = (message.media?.isEmpty == false) ? message.media : nil
        return PendingForward(
            sourceBotId: cleanBotId,
            sourceBotName: normalizedBotName,
            messageId: message.id,
            role: role,
            senderName: senderName,
            createdAt: message.createdAt,
            text: trimmedText,
            media: media
        )
    }

    static let maxMultiSelectMessages = 50

    static func resolveMergedItemSpeaker(
        _ item: ForwardedMessageItem,
        botName: String,
        youLabel: String
    ) -> String {
        if (item.role ?? "").lowercased() == "user" { return youLabel }
        let explicit = fastTrimWhitespace(item.senderName ?? "")
        if !explicit.isEmpty && explicit.lowercased() != "user" { return explicit }
        return botName.isEmpty ? "Bot" : botName
    }

    static func buildMergedPendingForward(
        sourceBotId: String,
        sourceBotName: String,
        messages: [ChatMessage],
        youLabel: String,
        attachmentFallback: String
    ) -> PendingForward {
        let cleanBotId = sourceBotId.trimmingCharacters(in: .whitespacesAndNewlines)
        let cleanBotName = sourceBotName.trimmingCharacters(in: .whitespacesAndNewlines)
        let normalizedBotName = cleanBotName.isEmpty ? cleanBotId : cleanBotName
        var items: [PendingForwardItem] = []
        items.reserveCapacity(messages.count)
        var messageIds: [String] = []
        messageIds.reserveCapacity(messages.count)
        var allMedia: [MessageMedia] = []
        var previewLines: [String] = []

        for m in messages {
            let cleanRole = m.role.trimmingCharacters(in: .whitespacesAndNewlines)
            let role = cleanRole.isEmpty ? "assistant" : cleanRole
            let senderName = role.lowercased() == "user" ? "user" : normalizedBotName
            let trimmedText = m.body.trimmingCharacters(in: .whitespacesAndNewlines)
            let media = (m.media?.isEmpty == false) ? m.media : nil
            if let media { allMedia.append(contentsOf: media) }
            messageIds.append(m.id)
            items.append(PendingForwardItem(
                messageId: m.id,
                role: role,
                senderName: senderName,
                createdAt: m.createdAt,
                text: trimmedText,
                media: media
            ))
            if previewLines.count < 3 {
                let speaker = role.lowercased() == "user" ? youLabel : normalizedBotName
                let snippet = previewSnippet(trimmedText, maxLen: 80)
                let resolved = snippet.isEmpty ? (media != nil ? attachmentFallback : "") : snippet
                if !resolved.isEmpty {
                    previewLines.append("\(speaker): \(resolved)")
                }
            }
        }
        return PendingForward(
            sourceBotId: cleanBotId,
            sourceBotName: normalizedBotName,
            messageId: items.first?.messageId ?? "",
            messageIds: messageIds,
            role: "merged",
            senderName: normalizedBotName,
            createdAt: items.first?.createdAt,
            text: previewLines.joined(separator: "\n"),
            media: allMedia.isEmpty ? nil : allMedia,
            merged: true,
            items: items
        )
    }

    static func formatSelectedMessagesForCopy(
        messages: [ChatMessage],
        botName: String,
        youLabel: String,
        attachmentFallback: String
    ) -> String {
        let resolvedBot = botName.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? "Bot" : botName.trimmingCharacters(in: .whitespacesAndNewlines)
        var blocks: [String] = []
        blocks.reserveCapacity(messages.count)
        for m in messages {
            let speaker = m.role.lowercased() == "user" ? youLabel : resolvedBot
            var body = m.body.trimmingCharacters(in: .whitespacesAndNewlines)
            if body.isEmpty, let media = m.media, !media.isEmpty {
                let names = media.compactMap { ($0.name ?? "").trimmingCharacters(in: .whitespacesAndNewlines) }.filter { !$0.isEmpty }
                body = names.isEmpty ? attachmentFallback : "[\(names.joined(separator: ", "))]"
            }
            guard !body.isEmpty else { continue }
            if body.contains("\n") {
                blocks.append("\(speaker):\n\(body)")
            } else {
                blocks.append("\(speaker): \(body)")
            }
        }
        return blocks.joined(separator: "\n\n")
    }

    static func toggleMultiSelectRange(
        selectableIds: [String],
        selectedIds: Set<String>,
        clickedId: String,
        anchorId: String?,
        shiftPressed: Bool,
        maxCount: Int = maxMultiSelectMessages
    ) -> (next: Set<String>, anchorId: String, hitLimit: Bool) {
        var next = selectedIds
        var hitLimit = false
        if shiftPressed, let anchorId, anchorId != clickedId,
           let aIdx = selectableIds.firstIndex(of: anchorId),
           let bIdx = selectableIds.firstIndex(of: clickedId) {
            let lo = min(aIdx, bIdx)
            let hi = max(aIdx, bIdx)
            for idx in lo...hi {
                let id = selectableIds[idx]
                if !next.contains(id) {
                    if next.count >= maxCount {
                        hitLimit = true
                        break
                    }
                    next.insert(id)
                }
            }
            return (next, clickedId, hitLimit)
        }
        if next.contains(clickedId) {
            next.remove(clickedId)
        } else if next.count >= maxCount {
            hitLimit = true
        } else {
            next.insert(clickedId)
        }
        return (next, clickedId, hitLimit)
    }

    static func resolveForwardedMessageParts(_ msg: ChatMessage) -> ForwardedMessageParts {
        guard let fwd = msg.forwardedFrom, fwd.hasPayload == true || fwd.isMerged else {
            return ForwardedMessageParts(
                isStructured: false,
                isMerged: false,
                mergedItems: [],
                forwardedText: "",
                forwardedMedia: [],
                commentText: "",
                commentMedia: []
            )
        }
        let forwardedText = fastTrimWhitespace(fwd.text ?? "")
        let commentText = fastTrimWhitespace(fwd.comment ?? "")
        let allMedia = msg.media ?? []
        let merged = fwd.isMerged && !(fwd.items?.isEmpty ?? true)

        var mediaById: [String: MessageMedia] = [:]
        if !allMedia.isEmpty {
            mediaById.reserveCapacity(allMedia.count)
            for m in allMedia { mediaById[m.id] = m }
        }

        var fwdIdSet = Set<String>()
        if let rawIds = fwd.mediaIds {
            for raw in rawIds {
                let t = fastTrimWhitespace(raw)
                if !t.isEmpty { fwdIdSet.insert(t) }
            }
        }

        var mergedItems: [ResolvedMergedForwardItem] = []
        if merged, let rawItems = fwd.items {
            mergedItems.reserveCapacity(rawItems.count)
            for it in rawItems {
                var itemMedia: [MessageMedia] = []
                if let mids = it.mediaIds {
                    for raw in mids {
                        let t = fastTrimWhitespace(raw)
                        if t.isEmpty { continue }
                        fwdIdSet.insert(t)
                        if let found = mediaById[t] { itemMedia.append(found) }
                    }
                }
                mergedItems.append(ResolvedMergedForwardItem(item: it, media: itemMedia))
            }
        }

        guard !allMedia.isEmpty else {
            return ForwardedMessageParts(
                isStructured: true,
                isMerged: merged,
                mergedItems: mergedItems,
                forwardedText: forwardedText,
                forwardedMedia: [],
                commentText: commentText,
                commentMedia: []
            )
        }
        guard !fwdIdSet.isEmpty else {
            return ForwardedMessageParts(
                isStructured: true,
                isMerged: merged,
                mergedItems: mergedItems,
                forwardedText: forwardedText,
                forwardedMedia: [],
                commentText: commentText,
                commentMedia: allMedia
            )
        }
        var forwardedMedia: [MessageMedia] = []
        var commentMedia: [MessageMedia] = []
        forwardedMedia.reserveCapacity(min(allMedia.count, fwdIdSet.count))
        for item in allMedia {
            if fwdIdSet.contains(item.id) {
                forwardedMedia.append(item)
            } else {
                commentMedia.append(item)
            }
        }
        return ForwardedMessageParts(
            isStructured: true,
            isMerged: merged,
            mergedItems: mergedItems,
            forwardedText: forwardedText,
            forwardedMedia: forwardedMedia,
            commentText: commentText,
            commentMedia: commentMedia
        )
    }
}
struct ForwardMessageResp: Codable {
    var ok: Bool?; var async: Bool?; var accepted: Bool?; var targetBotId: String?; var messageId: String?; var clientMsgId: String?; var appliedMode: String?; var queueItemId: Int64?; var deduplicated: Bool? = nil; var mediaCount: Int?; var forwardedFrom: MessageForwardedFrom?
}
struct NextStepOption: Codable, Hashable, Identifiable {
    var id: String; var label: String; var description: String?; var prompt: String; var style: String?
}
struct NextStepCard: Codable, Hashable {
    var title: String?; var options: [NextStepOption]; var selectedOptionId: String?; var selectedLabel: String?; var selectedAt: String?
}
enum MessageSendStatus: String, Codable, Hashable, Sendable {
    case sending
    case failed
    case acceptedQueued = "accepted_queued"
    case acceptedDurablePending = "accepted_durable_pending"

    var isAccepted: Bool {
        self == .acceptedQueued || self == .acceptedDurablePending
    }
}
struct ModelFallbackInfo: Codable, Hashable, Sendable {
    var fromHarness: String? = nil
    var fromModel: String? = nil
    var fromDisplayName: String? = nil
    var toHarness: String? = nil
    var toModel: String? = nil
    var toDisplayName: String? = nil
    var tier: String? = nil
    var routineName: String? = nil
    var hasContent: Bool {
        !(fromModel ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ||
        !(fromDisplayName ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ||
        !(toModel ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ||
        !(toDisplayName ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ||
        !(fromHarness ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ||
        !(toHarness ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ||
        !(tier ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }
}
struct LocalizedNotice: Codable, Hashable, Sendable {
    var code: String
    var params: [String: String]? = nil
}
struct ChatMessage: Codable, Identifiable, Hashable {
    var id: String; var botId: String?; var sessionId: String?; var turn: Int?; var role: String; var from: String?; var to: String?; var text: String?; var media: [MessageMedia]?; var stage: StageRef?
    var card: ChatCard? = nil; var replyTo: MessageReplyTo? = nil; var forwardedFrom: MessageForwardedFrom? = nil; var nextSteps: NextStepCard? = nil
    var createdAt: String?; var tools: [String]?; var durationMs: Double?; var generationDurationMs: Double? = nil; var costUsd: Double?
    var outputTokens: Int? = nil
    var contextTokens: Int?; var cacheReadTokens: Int?; var cacheWriteTokens: Int?; var cacheHitRate: Double?; var coldReason: String? = nil; var rotation: ContextRotationRecord?
    var steered: Bool? = nil; var botReadAt: String? = nil; var originHost: String? = nil
    var clientMsgId: String? = nil; var sendStatus: MessageSendStatus? = nil; var sendError: String? = nil; var appliedMode: String? = nil; var queueItemId: Int64? = nil
    var taskId: String? = nil; var modelFallback: ModelFallbackInfo? = nil; var notice: LocalizedNotice? = nil; var interrupted: Bool? = nil; var interruptedReason: String? = nil
    var body: String { text ?? "" }
    var isLocalOutboxPlaceholder: Bool { sendStatus != nil || id.hasPrefix("local_") }
    var isForwardable: Bool {
        guard sendStatus == nil, !isLocalOutboxPlaceholder else { return false }
        guard role == "user" || role == "assistant" else { return false }
        if forwardedFrom?.isMerged == true { return false }
        if !(media?.isEmpty ?? true) { return true }
        return MessageForwardLogic.hasNonWhitespace(body)
    }
}
struct MemoryItem: Codable, Identifiable, Hashable {
    var id: String; var path: String?; var scope: String?; var botId: String?; var kind: String?; var title: String?; var text: String?; var snippet: String?; var why: String?; var tags: [String]?; var status: String?; var pin: Bool?; var confidence: Double?; var validFrom: String?; var validUntil: String?; var supersededBy: String?; var sourceSession: String?; var sourceAuthor: String?; var origin: String?; var score: Double?; var createdAt: String?
    var updatedAt: String?
    var effectiveStatus: String { let s = (status ?? "").trimmingCharacters(in: .whitespacesAndNewlines); return s.isEmpty ? "active" : s }; var isPinned: Bool { pin == true }
    var displayBody: String { let t = (text ?? "").trimmingCharacters(in: .whitespacesAndNewlines); if !t.isEmpty { return t }; return (snippet ?? "").trimmingCharacters(in: .whitespacesAndNewlines) }
    var visibleTags: [String] { (tags ?? []).filter { !$0.isEmpty && !$0.hasPrefix("bot:") } }
}
struct MemoryMagpieStatus: Codable, Hashable { var installed: Bool?; var hasLegacyItems: Bool?; var legacyCount: Int?; var injectedHarnesses: [String]? }
struct MemoryCounts: Codable, Hashable { var total: Int?; var active: Int?; var candidate: Int?; var superseded: Int?; var archived: Int?; var global: Int?; var bot: Int?; var project: Int?; var scopeAll: Int?; var scopeGlobal: Int?; var scopeBot: Int? }
struct LocalEmbedModelInfo: Codable, Identifiable, Equatable, Hashable {
    var id: String; var name: String?; var filename: String?; var sizeBytes: Int64?; var dims: Int?; var contextLen: Int?; var recommended: Bool?; var installed: Bool?; var active: Bool?
    var displayName: String { let n = (name ?? "").trimmingCharacters(in: .whitespacesAndNewlines); return n.isEmpty ? id : n }
}
struct LocalEmbedInstallState: Codable, Equatable, Hashable { var active: Bool?; var modelId: String?; var stage: String?; var bytesDone: Int64?; var bytesTotal: Int64?; var error: String? }
struct LocalEmbedStatus: Codable, Equatable, Hashable { var supported: Bool?; var platform: String?; var runtimeTag: String?; var runtimeInstalled: Bool?; var runtimeBytes: Int64?; var running: Bool?; var runningModel: String?; var idleTimeoutSec: Int?; var install: LocalEmbedInstallState?; var models: [LocalEmbedModelInfo]? }
struct LocalEmbedActionResp: Codable { var ok: Bool?; var cancelled: Bool?; var stopped: Bool?; var status: LocalEmbedStatus?; var error: String? }
struct MeshEmbedPeerInfo: Codable, Hashable, Identifiable {
    var peerId: String; var name: String; var isLocal: Bool?; var warm: Bool?; var models: [String]?
    var onBattery: Bool? = nil; var hasDiscreteGpu: Bool? = nil; var gpuName: String? = nil; var computeScore: Int? = nil
    var id: String { peerId }
}
struct MemorySemanticStatus: Codable, Hashable {
    var enabled: Bool?; var provider: String?; var modelReady: Bool?; var indexReady: Bool?; var active: Bool?; var model: String?; var embeddedChunks: Int?; var totalChunks: Int?; var error: String?; var local: LocalEmbedStatus?; var routePeerId: String?; var routePeerName: String?; var routeIsLocal: Bool?; var preferredHost: String? = nil; var ownerHostId: String? = nil; var ownerHostName: String? = nil; var recommendedHostId: String? = nil; var sharedVectorsReused: Int? = nil; var meshPeers: [MeshEmbedPeerInfo]?
    var isEffectiveReady: Bool { active == true || (enabled == true && modelReady == true) }; var isWaitingForProvider: Bool { enabled == true && !isEffectiveReady }
    var remoteMeshPeers: [MeshEmbedPeerInfo] { (meshPeers ?? []).filter { $0.isLocal != true && !($0.models ?? []).isEmpty } }
    func remotePeers(forModel modelId: String) -> [MeshEmbedPeerInfo] { let want = modelId.trimmingCharacters(in: .whitespacesAndNewlines).lowercased(); guard !want.isEmpty else { return [] }; return remoteMeshPeers.filter { peer in (peer.models ?? []).contains { $0.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() == want } } }
    func isBuiltinModelSelected(_ modelId: String) -> Bool {
        guard enabled == true,
              (provider ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased() == "local"
        else { return false }
        return (model ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
            == modelId.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    }
    func installedDeviceLabels(forModel modelId: String, localReady: Bool, thisDeviceLabel: String) -> [String] {
        let want = modelId.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        var out: [String] = []
        for peer in (meshPeers ?? []) {
            let hasModel = (peer.models ?? []).contains { $0.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() == want }
            guard hasModel else { continue }
            let label = (peer.name.isEmpty ? peer.peerId : peer.name).trimmingCharacters(in: .whitespacesAndNewlines)
            if !label.isEmpty && !out.contains(label) { out.append(label) }
        }
        let fallback = thisDeviceLabel.trimmingCharacters(in: .whitespacesAndNewlines)
        if localReady && !fallback.isEmpty && !out.contains(fallback) { out.insert(fallback, at: 0) }
        return out
    }
}
struct MemoryList: Codable { var backend: String?; var installed: Bool?; var available: Bool?; var error: String?; var magpie: MemoryMagpieStatus?; var semantic: MemorySemanticStatus?; var counts: MemoryCounts?; var items: [MemoryItem]? }
struct MemoryIndexDoc: Codable, Hashable { var ok: Bool?; var path: String?; var content: String?; var lines: Int?; var maxLines: Int? }
struct MemoryDreamConfig: Codable, Equatable, Hashable { var enabled: Bool?; var dailyAt: String?; var model: String?; var minNewMessages: Int? }
struct MemoryEmbeddingConfig: Codable, Equatable, Hashable { var enabled: Bool?; var provider: String?; var localModel: String?; var preferredHost: String? = nil; var ownerHostId: String? = nil; var idleTimeoutSec: Int?; var mirrorUrl: String?; var baseUrl: String?; var apiKey: String?; var hasApiKey: Bool?; var apiKeySynced: Bool? = nil; var apiKeyEnvRef: String?; var model: String? }
struct MemoryConfig: Codable, Equatable, Hashable { var enabled: Bool?; var coexistence: String?; var snapshotMaxChars: Int?; var disableClaudeAutoMemory: Bool?; var dream: MemoryDreamConfig?; var embedding: MemoryEmbeddingConfig? }
struct MemoryDreamRecord: Codable, Identifiable, Hashable {
    var botId: String?; var date: String?; var path: String?; var summary: String?; var updatedAt: String?
    var id: String { "\(botId ?? "global")|\(date ?? "")|\(path ?? "")|\(updatedAt ?? "")" }
    enum CodingKeys: String, CodingKey { case botId, date, path, summary, updatedAt }
}
struct MemoryStatusResp: Codable { var backend: String?; var config: MemoryConfig?; var docCount: Int?; var chunkCount: Int?; var counts: MemoryCounts?; var semantic: MemorySemanticStatus?; var localEmbed: LocalEmbedStatus?; var magpie: MemoryMagpieStatus?; var recentDreams: [MemoryDreamRecord]? }
struct MemoryDreamResp: Codable { var ok: Bool?; var botId: String?; var path: String?; var summary: String?; var error: String? }
struct MemoryReindexResp: Codable { var ok: Bool?; var docsIndexed: Int?; var chunksIndexed: Int?; var docCount: Int?; var chunkCount: Int?; var error: String? }
struct MemoryImportResp: Codable { var ok: Bool?; var imported: Int?; var skipped: Int?; var total: Int?; var error: String? }
struct MemoryImportDiffCounts: Codable { var parsed: Int; var add: Int; var duplicate: Int; var blocked: Int; var mergeSkip: Int? }
struct MemoryImportCandidate: Codable, Identifiable {
    var index: Int
    var kind: String
    var title: String
    var text: String
    var why: String?
    var tags: [String]?
    var action: String
    var reason: String?
    var secretKind: String?
    var secretField: String?
    var matchesId: String?
    var matchesPin: Bool?
    var id: String { "\(index)-\(title)" }
}
struct MemoryImportPreviewResp: Codable {
    var ok: Bool?
    var source: String?
    var strategy: String?
    var scope: String?
    var botId: String?
    var parseMode: String?
    var warnings: [String]?
    var counts: MemoryImportDiffCounts?
    var items: [MemoryImportCandidate]?
    var protectedRef: Bool?
}
struct MemoryImportCommitResp: Codable {
    var ok: Bool?
    var snapshotId: String?
    var source: String?
    var strategy: String?
    var strategyUsed: String?
    var fallbackUsed: Bool?
    var fallbackReason: String?
    var imported: Int?
    var skipped: Int?
    var blocked: Int?
    var warnings: [String]?
    var counts: MemoryImportDiffCounts?
}
struct MemoryImportRollbackResp: Codable {
    var ok: Bool?
    var snapshotId: String?
    var removed: Int?
}
enum PermissionModes {
    static let canonical: [String] = ["auto", "ask", "plan"]
    static func normalize(_ raw: String?) -> String { let cur = (raw ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased(); switch cur { case "auto", "ask", "plan": return cur; case "edit": return "ask"; default: return "" } }
    static func sanitizeList(_ raw: [String]?) -> [String] { guard let raw, !raw.isEmpty else { return canonical }; var seen: Set<String> = []; for item in raw { let mode = normalize(item); if !mode.isEmpty { seen.insert(mode) } }; guard !seen.isEmpty else { return canonical }; return canonical.filter { seen.contains($0) } }
    static func clamp(_ raw: String?, availableModes: [String] = canonical) -> String {
        let modes = availableModes.isEmpty ? canonical : availableModes
        let cur = normalize(raw)
        if !cur.isEmpty && modes.contains(cur) { return cur }
        return modes.contains("auto") ? "auto" : (modes.first ?? "auto")
    }
    static func clampBotSelection(_ raw: String?, availableModes: [String] = canonical) -> String {
        let trimmed = (raw ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmed.isEmpty { return "" }
        return clamp(trimmed, availableModes: availableModes)
    }
    static func resolveExplicitBotMode(permissionMode: String?, inherited: Bool?) -> String {
        if inherited == true { return "" }
        return normalize(permissionMode)
    }
    static func resolveExplicitBotMode(for bot: BotStatus?) -> String {
        guard let bot else { return "" }
        return resolveExplicitBotMode(permissionMode: bot.permissionMode, inherited: bot.permissionModeInherited)
    }
    static func resolveGlobalMode(defaultPermissionMode: String?, availableModes: [String] = canonical, fallbackMode: String? = nil) -> String {
        let candidate = (defaultPermissionMode ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let chosen = candidate.isEmpty ? (fallbackMode ?? "auto") : candidate
        return clamp(chosen, availableModes: availableModes)
    }
    static func resolveEffectiveBotMode(permissionMode: String?, inherited: Bool?, defaultPermissionMode: String?, availableModes: [String] = canonical) -> String {
        if inherited == true {
            return resolveGlobalMode(defaultPermissionMode: defaultPermissionMode, availableModes: availableModes, fallbackMode: permissionMode)
        }
        let explicit = normalize(permissionMode)
        if !explicit.isEmpty {
            return clamp(explicit, availableModes: availableModes)
        }
        return resolveGlobalMode(defaultPermissionMode: defaultPermissionMode, availableModes: availableModes)
    }
    static func resolveEffectiveBotMode(for bot: BotStatus?, defaultPermissionMode: String?, availableModes: [String] = canonical) -> String {
        guard let bot else {
            return resolveGlobalMode(defaultPermissionMode: defaultPermissionMode, availableModes: availableModes)
        }
        return resolveEffectiveBotMode(permissionMode: bot.permissionMode, inherited: bot.permissionModeInherited, defaultPermissionMode: defaultPermissionMode, availableModes: availableModes)
    }
}
struct PermissionCapabilities: Codable, Hashable {
    var modes: [String]?; var interactiveApproval: Bool?; var supportsAllowAlways: Bool?
    var supportsNativeSandbox: Bool? = nil
}
struct HarnessInstallInfo: Codable, Hashable { var command: String?; var url: String? }
struct HarnessPeerRef: Codable, Identifiable, Hashable { var id: String; var name: String; var isSelf: Bool?; var online: Bool }
struct CustomHarnessConfig: Codable, Identifiable, Equatable, Hashable, Sendable {
    var id: String
    var label: String? = nil
    var command: String
    var args: [String]? = nil
    var env: [String: String]? = nil
    var configDirFlag: String? = nil
    var configDir: String? = nil
    var defaultModels: [String]? = nil
    var summary: String? = nil
    var displayTitle: String {
        let trimmed = (label ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? id : trimmed
    }
}
struct HarnessInfo: Codable, Identifiable, Hashable {
    var id: String; var label: String?; var defaultModel: String?; var installed: Bool?; var binaryPath: String?; var authStatus: String?; var authDetail: String?; var requiresLogin: Bool?; var canAutoInstall: Bool?; var category: String?; var summary: String?; var supportsCompact: Bool?; var install: HarnessInstallInfo?; var permissions: PermissionCapabilities?; var modelOptions: [ModelOptionDescriptor]? = nil
    var custom: Bool? = nil
    var permissionCapabilities: PermissionCapabilities? = nil; var meshReadyPeers: [HarnessPeerRef]? = nil; var meshInstalledPeers: [HarnessPeerRef]? = nil; var title: String { (label ?? "").isEmpty ? id : label! }; var isAvailableInMesh: Bool { installed == true || !(meshInstalledPeers ?? []).isEmpty }; var supportedModes: [String] { PermissionModes.sanitizeList(permissions?.modes ?? permissionCapabilities?.modes) }; var supportsNativeSandbox: Bool { (permissions?.supportsNativeSandbox ?? permissionCapabilities?.supportsNativeSandbox) == true }
}
struct PeerHarnessesResponse: Codable { var peerId: String?; var harnesses: [HarnessInfo]? }
struct PeerHarnessInstallResult: Codable, Identifiable {
    var peerId: String; var peerName: String; var isSelf: Bool?; var online: Bool; var state: String; var error: String?; var logs: [String]?
    var id: String { peerId }
}
struct BatchHarnessInstallStatus: Codable { var target: String; var results: [PeerHarnessInstallResult] }
struct SetupTaskStatus: Codable { var target: String; var kind: String; var state: String; var logs: [String]?; var error: String?; var loginUrl: String?; var authStatus: String?; var authDetail: String? }
struct MeshReadyHarnessSummary: Codable, Equatable, Identifiable { var id: String; var label: String; var peers: [HarnessPeerRef]? }
struct OnboardingInfo: Codable { var completed: Bool?; var needsSetup: Bool?; var meshInitialized: Bool?; var localSetupCompleted: Bool?; var needsLocalSetup: Bool?; var installedHarnesses: [String]?; var meshReadyHarnesses: [MeshReadyHarnessSummary]?; var recommendedTier: String?; var deviceName: String?; var priorityTier: String?; var meshId: String? }
enum NodePriorityTiers {
    static let ordered: [String] = ["primary", "standard", "on_demand", "client_only"]
    static func normalize(_ raw: String?) -> String { let cur = (raw ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased(); switch cur { case "primary", "standard", "on_demand", "client_only": return cur; default: return "standard" } }
    static func labelKey(_ raw: String?) -> String { switch normalize(raw) { case "primary": return "nodePriorityPrimary"; case "on_demand": return "nodePriorityOnDemand"; case "client_only": return "nodePriorityClientOnly"; default: return "nodePriorityStandard" } }
    static func descKey(_ raw: String?) -> String { switch normalize(raw) { case "primary": return "nodePriorityPrimaryDesc"; case "on_demand": return "nodePriorityOnDemandDesc"; case "client_only": return "nodePriorityClientOnlyDesc"; default: return "nodePriorityStandardDesc" } }
}
struct NodeSettingsSnapshot: Codable, Equatable, Hashable {
    var id: String? = nil
    var name: String? = nil
    var priorityTier: String? = nil
    var priorityWeight: Int? = nil
    var restrictWorkspaces: Bool? = nil
    var permissions: [String]? = nil
    var permissionsExplicit: Bool? = nil
    var maxPermissionMode: String? = nil
}
struct HostDesktopSettings: Codable, Equatable, Hashable { var allowPeerView: Bool? = nil; var allowPeerControl: Bool? = nil }
struct HostIntranetSettings: Codable, Equatable, Hashable { var allowPeerAccess: Bool? = nil }
struct HostLocalEmbedSettings: Codable, Equatable, Hashable {
    var enabled: Bool? = nil
    var baseUrl: String? = nil
    var model: String? = nil
    var hasApiKey: Bool? = nil
    var apiKey: String? = nil
    var clearApiKey: Bool? = nil
    var apiKeyEnvRef: String? = nil
    var idleTimeoutSec: Int? = nil
    var mirrorUrl: String? = nil
    var configured: Bool? = nil
    var active: Bool? = nil
}
struct HostLocalASRSettings: Codable, Equatable, Hashable {
    var enabled: Bool? = nil
    var baseUrl: String? = nil
    var model: String? = nil
    var hasApiKey: Bool? = nil
    var apiKey: String? = nil
    var clearApiKey: Bool? = nil
    var apiKeyEnvRef: String? = nil
    var idleTimeoutSec: Int? = nil
    var mirrorUrl: String? = nil
    var configured: Bool? = nil
    var active: Bool? = nil
}
struct HostSettingsResponse: Codable, Equatable {
    var hostId: String? = nil
    var isSelf: Bool? = nil
    var online: Bool? = nil
    var name: String? = nil
    var node: NodeSettingsSnapshot? = nil
    var desktop: HostDesktopSettings? = nil
    var intranet: HostIntranetSettings? = nil
    var localEmbedPrefs: HostLocalEmbedSettings? = nil
    var localEmbed: HostLocalEmbedSettings? = nil
    var localAsrPrefs: HostLocalASRSettings? = nil
    var localAsr: HostLocalASRSettings? = nil
    var memory: MemoryConfig? = nil
    var version: String? = nil
    var commit: String? = nil
    var os: String? = nil
    var arch: String? = nil
    var effectiveName: String { (node?.name ?? name ?? "").trimmingCharacters(in: .whitespacesAndNewlines) }
    var effectivePriorityTier: String { NodePriorityTiers.normalize(node?.priorityTier) }
    var effectivePriorityWeight: Int { node?.priorityWeight ?? 100 }
    var effectiveAllowPeerView: Bool { desktop?.allowPeerView ?? true }
    var effectiveAllowPeerControl: Bool { desktop?.allowPeerControl ?? effectiveAllowPeerView }
    var effectiveAllowPeerAccess: Bool { intranet?.allowPeerAccess ?? true }
    var effectiveEmbedIdleTimeoutSec: Int { localEmbed?.idleTimeoutSec ?? localEmbedPrefs?.idleTimeoutSec ?? memory?.embedding?.idleTimeoutSec ?? 300 }
    var effectiveEmbedMirrorUrl: String { localEmbed?.mirrorUrl ?? localEmbedPrefs?.mirrorUrl ?? memory?.embedding?.mirrorUrl ?? "" }
    var effectiveAsrIdleTimeoutSec: Int { localAsr?.idleTimeoutSec ?? localAsrPrefs?.idleTimeoutSec ?? 300 }
    var effectiveAsrMirrorUrl: String { localAsr?.mirrorUrl ?? localAsrPrefs?.mirrorUrl ?? "" }
}
struct HostSettingsPatch: Codable, Equatable {
    var node: NodeSettingsSnapshot? = nil
    var desktop: HostDesktopSettings? = nil
    var intranet: HostIntranetSettings? = nil
    var localEmbedPrefs: HostLocalEmbedSettings? = nil
    var localEmbed: HostLocalEmbedSettings? = nil
    var localAsrPrefs: HostLocalASRSettings? = nil
    var localAsr: HostLocalASRSettings? = nil
    init(node: NodeSettingsSnapshot? = nil, desktop: HostDesktopSettings? = nil, intranet: HostIntranetSettings? = nil, localEmbed: HostLocalEmbedSettings? = nil, localEmbedPrefs: HostLocalEmbedSettings? = nil, localAsr: HostLocalASRSettings? = nil, localAsrPrefs: HostLocalASRSettings? = nil) {
        self.node = node
        self.desktop = desktop
        self.intranet = intranet
        self.localEmbed = localEmbed
        self.localEmbedPrefs = localEmbedPrefs ?? localEmbed
        self.localAsr = localAsr
        self.localAsrPrefs = localAsrPrefs
    }
}
struct IPv6DirectWarning: Codable, Equatable, Hashable, Identifiable {
    var code: String
    var severity: String?
    var summary: String
    var detail: String?
    var fixCommand: String?
    var id: String { "\(code)|\(summary)" }
}
struct MeshStatus: Codable, Equatable, Hashable {
    var enabled: Bool; var peerId: String; var listenAddrs: [String]; var relayAddr: String?; var connectedPeers: [String]; var eventLogCount: Int64; var error: String?; var ipv6DirectWarnings: [IPv6DirectWarning]
    init(enabled: Bool = false, peerId: String = "", listenAddrs: [String] = [], relayAddr: String? = nil, connectedPeers: [String] = [], eventLogCount: Int64 = 0, error: String? = nil, ipv6DirectWarnings: [IPv6DirectWarning] = []) { self.enabled = enabled; self.peerId = peerId; self.listenAddrs = listenAddrs; self.relayAddr = relayAddr; self.connectedPeers = connectedPeers; self.eventLogCount = eventLogCount; self.error = error; self.ipv6DirectWarnings = ipv6DirectWarnings }
    enum CodingKeys: String, CodingKey { case enabled, peerId, listenAddrs, relayAddr, connectedPeers, eventLogCount, error, ipv6DirectWarnings }
    init(from decoder: Decoder) throws { let c = try decoder.container(keyedBy: CodingKeys.self); enabled = (try? c.decodeIfPresent(Bool.self, forKey: .enabled)) ?? false; peerId = (try? c.decodeIfPresent(String.self, forKey: .peerId)) ?? ""; listenAddrs = (try? c.decodeIfPresent([String].self, forKey: .listenAddrs)) ?? []; relayAddr = try? c.decodeIfPresent(String.self, forKey: .relayAddr); connectedPeers = (try? c.decodeIfPresent([String].self, forKey: .connectedPeers)) ?? []; eventLogCount = (try? c.decodeIfPresent(Int64.self, forKey: .eventLogCount)) ?? 0; error = try? c.decodeIfPresent(String.self, forKey: .error); ipv6DirectWarnings = (try? c.decodeIfPresent([IPv6DirectWarning].self, forKey: .ipv6DirectWarnings)) ?? [] }
}
struct MeshLeaveResponse: Codable { var ok: Bool?; var roleState: String?; var disconnectedPeers: Int?; var removedSyncPeers: Int?; var removedNodes: Int?; var removedMobileClients: Int?; var revokedInvites: Int?; var clearedJoinRequests: Int?; var mesh: MeshStatus? }
struct DesktopSharingSettings: Codable, Equatable, Hashable { var allowPeerView: Bool; var allowPeerControl: Bool }
struct TrashedBotSummary: Codable, Identifiable, Hashable { var id: String; var name: String; var tag: String?; var description: String?; var avatar: String?; var color: String?; var harness: String?; var model: String?; var workspace: String?; var privateSessions: Bool?; var deletedAt: String; var expiresAt: String; var deletedBy: String?; var remainingSec: Int }
struct TrashedBotsResp: Codable { var bots: [TrashedBotSummary]?; var retentionDays: Int? }
struct BackgroundModelConfig: Codable, Equatable { var provider: String?; var harness: String?; var model: String?; var baseUrl: String?; var hasApiKey: Bool?; var apiKeySynced: Bool? = nil; var apiKeyEnvRef: String?; var configured: Bool?; var effectiveLabel: String?; var legacyDreamModel: String? }
struct BackgroundModelTestResp: Codable { var ok: Bool; var provider: String?; var harness: String?; var model: String?; var reply: String?; var latencyMs: Int?; var error: String? }
struct UIModeNodeOverride: Codable, Equatable {
    var mode: String? = nil
    var chatDetail: String? = nil
    var chatFlags: [String: Bool]? = nil
    var categories: [String: Bool]? = nil
    var updatedAt: String? = nil
}
struct UIModeConfig: Codable, Equatable {
    var mode: String? = nil
    var chatDetail: String? = nil
    var chatFlags: [String: Bool]? = nil
    var categories: [String: Bool]? = nil
    var nodeOverrides: [String: UIModeNodeOverride]? = nil
    var explicitlyChosen: Bool? = nil
    var legacyAutoDetected: Bool? = nil
    var updatedAt: String? = nil
    var updatedBy: String? = nil
}
struct LocalChatDetailPref: Codable, Equatable {
    var chatDetail: String
    var chatFlags: [String: Bool]? = nil
    var baseGlobalUpdatedAt: String = ""
}

enum LocalChatDetailStore {
    static let storageKey = "pebble.chatDetail.local.v1"

    static func load(defaults: UserDefaults = .standard) -> LocalChatDetailPref? {
        guard let data = defaults.data(forKey: storageKey),
              let pref = decodeSharedJSON(LocalChatDetailPref.self, from: data),
              ResolvedUIMode.allChatDetailLevels.contains(pref.chatDetail) else {
            return nil
        }
        return pref
    }

    static func save(_ pref: LocalChatDetailPref, defaults: UserDefaults = .standard) {
        if let data = encodeSharedJSON(pref) {
            defaults.set(data, forKey: storageKey)
        }
    }

    static func clear(defaults: UserDefaults = .standard) {
        defaults.removeObject(forKey: storageKey)
    }
}

struct ResolvedUIMode: Codable, Equatable {
    var mode: String
    var showDeveloperSettings: Bool
    var chatDetail: String
    var chatFlags: [String: Bool]
    var chatCustom: Bool
    var categories: [String: Bool]
    var isOverridden: Bool
    var legacyAutoDetected: Bool
    var globalUpdatedAt: String?
    var isLocalOverride: Bool

    static let allChatDetailLevels: [String] = ["minimal", "compact", "standard", "detailed"]

    static let allChatDetailFlags: [String] = ["tools", "thinking", "subagents", "usageMetrics", "contextCache", "devChips"]

    static let allCategories: [String] = [
        "chat",
        "aiSafety",
        "usageCost",
        "memoryEngine",
        "devicesNet",
        "toolsRoutines",
        "devDiag",
    ]

    static func presetChatFlags(for level: String) -> [String: Bool] {
        switch level {
        case "minimal":
            return ["tools": false, "thinking": false, "subagents": false, "usageMetrics": false, "contextCache": false, "devChips": false]
        case "standard":
            return ["tools": true, "thinking": true, "subagents": true, "usageMetrics": true, "contextCache": true, "devChips": false]
        case "detailed":
            return ["tools": true, "thinking": true, "subagents": true, "usageMetrics": true, "contextCache": true, "devChips": true]
        default: // compact
            return ["tools": true, "thinking": false, "subagents": true, "usageMetrics": false, "contextCache": false, "devChips": false]
        }
    }

    static func isGlobalTimestampNewer(_ serverUpdatedAt: String, than baseGlobalUpdatedAt: String) -> Bool {
        let srv = serverUpdatedAt.trimmingCharacters(in: .whitespacesAndNewlines)
        let base = baseGlobalUpdatedAt.trimmingCharacters(in: .whitespacesAndNewlines)
        if srv.isEmpty { return false }
        if base.isEmpty { return true }
        if srv == base { return false }
        func parseTimestamp(_ raw: String) -> (TimeInterval, String)? {
            let fracPart: String = {
                if let dot = raw.firstIndex(of: ".") {
                    let after = raw[raw.index(after: dot)...]
                    let digits = after.prefix { $0.isNumber }
                    return String(digits).padding(toLength: 9, withPad: "0", startingAt: 0)
                }
                return "000000000"
            }()
            modelIsoLock.lock()
            let d = modelIsoFracFormatter.date(from: raw) ?? modelIsoPlainFormatter.date(from: raw)
            modelIsoLock.unlock()
            if let d {
                return (floor(d.timeIntervalSince1970), fracPart)
            }
            return nil
        }
        if let s = parseTimestamp(srv), let b = parseTimestamp(base) {
            if s.0 != b.0 { return s.0 > b.0 }
            return s.1 > b.1
        }
        return srv > base
    }

    func applyingLocalOverride(_ pref: LocalChatDetailPref?) -> ResolvedUIMode {
        guard let pref, Self.allChatDetailLevels.contains(pref.chatDetail) else { return self }
        let serverAt = (globalUpdatedAt ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if Self.isGlobalTimestampNewer(serverAt, than: pref.baseGlobalUpdatedAt) {
            return self
        }
        var nextFlags = Self.presetChatFlags(for: pref.chatDetail)
        if let overrides = pref.chatFlags {
            for k in Self.allChatDetailFlags {
                if let v = overrides[k] { nextFlags[k] = v }
            }
        }
        let preset = Self.presetChatFlags(for: pref.chatDetail)
        let custom = Self.allChatDetailFlags.contains { nextFlags[$0] != preset[$0] }
        var nextCats = categories
        nextCats["usageCost"] = (nextFlags["usageMetrics"] == true) || (nextFlags["contextCache"] == true)
        nextCats["chat"] = nextFlags["devChips"] == true
        return ResolvedUIMode(
            mode: mode,
            showDeveloperSettings: showDeveloperSettings,
            chatDetail: pref.chatDetail,
            chatFlags: nextFlags,
            chatCustom: custom,
            categories: nextCats,
            isOverridden: isOverridden,
            legacyAutoDetected: legacyAutoDetected,
            globalUpdatedAt: globalUpdatedAt,
            isLocalOverride: true
        )
    }

    static let focusDefault = ResolvedUIMode(
        mode: "focus",
        showDeveloperSettings: false,
        chatDetail: "compact",
        chatFlags: presetChatFlags(for: "compact"),
        chatCustom: false,
        categories: Dictionary(uniqueKeysWithValues: allCategories.map { ($0, false) }),
        isOverridden: false,
        legacyAutoDetected: false,
        globalUpdatedAt: nil,
        isLocalOverride: false
    )

    func enabled(_ key: String) -> Bool {
        categories[key] == true
    }

    func chatFlag(_ key: String) -> Bool {
        if let v = chatFlags[key] { return v }
        return Self.presetChatFlags(for: chatDetail)[key] ?? false
    }

    init(
        mode: String = "focus",
        showDeveloperSettings: Bool? = nil,
        chatDetail: String? = nil,
        chatFlags: [String: Bool]? = nil,
        chatCustom: Bool = false,
        categories: [String: Bool] = [:],
        isOverridden: Bool = false,
        legacyAutoDetected: Bool = false,
        globalUpdatedAt: String? = nil,
        isLocalOverride: Bool = false
    ) {
        self.mode = mode
        let resolvedDetail = chatDetail ?? (mode == "developer" ? "detailed" : "compact")
        self.chatDetail = resolvedDetail
        self.chatFlags = chatFlags ?? Self.presetChatFlags(for: resolvedDetail)
        self.chatCustom = chatCustom
        self.categories = categories
        self.showDeveloperSettings = showDeveloperSettings ?? (mode == "developer" || categories["devDiag"] == true)
        self.isOverridden = isOverridden
        self.legacyAutoDetected = legacyAutoDetected
        self.globalUpdatedAt = globalUpdatedAt
        self.isLocalOverride = isLocalOverride
    }

    enum CodingKeys: String, CodingKey {
        case mode, showDeveloperSettings, chatDetail, chatFlags, chatCustom, categories, isOverridden, legacyAutoDetected, globalUpdatedAt
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        let decodedMode = (try? c.decodeIfPresent(String.self, forKey: .mode)) ?? "focus"
        let decodedCats = (try? c.decodeIfPresent([String: Bool].self, forKey: .categories)) ?? [:]
        let decodedDetail = (try? c.decodeIfPresent(String.self, forKey: .chatDetail)) ?? (decodedMode == "developer" ? "detailed" : "compact")
        mode = decodedMode
        categories = decodedCats
        chatDetail = decodedDetail
        if let f = try? c.decodeIfPresent([String: Bool].self, forKey: .chatFlags), !f.isEmpty {
            chatFlags = f
        } else {
            var fallback = Self.presetChatFlags(for: decodedDetail)
            if let u = decodedCats["usageCost"] {
                fallback["usageMetrics"] = u
                fallback["contextCache"] = u
            }
            if let ch = decodedCats["chat"] {
                fallback["devChips"] = ch
            }
            chatFlags = fallback
        }
        chatCustom = (try? c.decodeIfPresent(Bool.self, forKey: .chatCustom)) ?? false
        showDeveloperSettings = (try? c.decodeIfPresent(Bool.self, forKey: .showDeveloperSettings)) ?? (decodedMode == "developer" || decodedCats["devDiag"] == true)
        isOverridden = (try? c.decodeIfPresent(Bool.self, forKey: .isOverridden)) ?? false
        legacyAutoDetected = (try? c.decodeIfPresent(Bool.self, forKey: .legacyAutoDetected)) ?? false
        globalUpdatedAt = try? c.decodeIfPresent(String.self, forKey: .globalUpdatedAt)
        isLocalOverride = false
    }
}
struct RoutineTimezoneCount: Codable, Hashable {
    var timezone: String
    var count: Int
    var utcOffsetSec: Int
}
struct RoutineTimezoneSummary: Codable, Hashable {
    var totalClockRoutines: Int = 0
    var inheritCount: Int = 0
    var pinned: [RoutineTimezoneCount]? = nil
    var defaultTimezoneOffsetSec: Int = 0
}
struct SharedUserMDStats: Codable, Equatable {
    var chars: Int?
    var recommendedMax: Int?
    var estimatedTokens: Int?
    var overLimit: Bool?
}
struct SettingsData: Codable {
    var primaryBotId: String?
    var pinnedBots: [String]? = nil; var pinnedBotsUpdatedAt: String? = nil
    var onboarding: OnboardingInfo?; var desktopHarness: String?; var desktopModel: String?
    var subagentHarness: String? = nil; var subagentModel: String? = nil
    var backgroundModel: BackgroundModelConfig? = nil
    var voicePolishModel: VoicePolishModelConfig? = nil
    var voiceAsr: VoiceASRConfig? = nil
    var voicePrefs: VoicePrefsConfig? = nil
    var defaultHarness: String?; var defaultPermissionMode: String?; var coordinatorCanApprove: Bool? = nil; var defaultRunningSendMode: String?; var defaultTimezone: String? = nil; var defaultTimezoneUpdatedAt: String? = nil; var routineTimezones: RoutineTimezoneSummary? = nil; var strictHarnessIsolation: Bool?; var composerPredictionsEnabled: Bool? = nil; var defaultModel: String?; var defaultModels: [String: String]?; var sharedUserMd: String?; var sharedUserMdStats: SharedUserMDStats? = nil; var harnesses: [HarnessInfo]?; var customHarnesses: [CustomHarnessConfig]? = nil; var memory: MemoryConfig?; var sessionContext: SessionContextConfig?
    var uiMode: UIModeConfig? = nil; var resolvedUiMode: ResolvedUIMode? = nil
    var node: NodeSettingsSnapshot? = nil; var desktop: DesktopSharingSettings? = nil; var intranet: IntranetSettingsSnapshot? = nil; var mesh: MeshStatus? = nil
}
struct TailcatStatus: Codable { var state: String?; var link: String?; var error: String?; var hasToken: Bool?; var tokenEnvRef: String?; var apiToken: String? }
struct TailscalePeer: Codable, Identifiable, Hashable { var id: String; var hostname: String; var dnsName: String?; var ip: String?; var os: String?; var address: String; var online: Bool; var isBotHub: Bool }
struct MobileTailscaleStatus: Codable { var state: String; var authUrl: String?; var hostname: String?; var dnsName: String?; var ip: String?; var tailnet: String?; var account: String?; var link: String?; var error: String?; var peers: [TailscalePeer]? }
struct HostTailscaleStatus: Codable { var mode: String?; var installed: Bool?; var enabled: Bool?; var state: String?; var authUrl: String?; var hostname: String?; var dnsName: String?; var ip: String?; var tailnet: String?; var account: String?; var link: String?; var installUrl: String?; var controlUrl: String?; var error: String?; var hasToken: Bool?; var tokenEnvRef: String?; var apiToken: String?; var authKeyEnvRef: String? }
struct NodeHarnessInfo: Codable, Hashable, Identifiable {
    var kind: String; var label: String?; var installed: Bool?; var authStatus: String?; var authDetail: String?; var permissionCapabilities: PermissionCapabilities?
    var id: String { kind }; var title: String { (label ?? "").isEmpty ? kind : label! }
}
struct NodeWorkspace: Codable, Hashable, Identifiable { var id: String; var name: String; var path: String; var isGit: Bool?; var defaultBranch: String?; var projectId: String?; var syncEnabled: Bool?; var autoFastForward: String?; var shadowWip: Bool?; var rootCommit: String?; var canonicalOrigin: String?; var displayPath: String? = nil; var exists: Bool? = nil }
struct NodeAuthorizedWorkspace: Codable, Hashable, Identifiable {
    var id: String
    var name: String
    var path: String
    var displayPath: String? = nil
    var projectId: String? = nil
    var exists: Bool? = nil

    var listIdentity: String {
        let trimmedId = id.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmedId.isEmpty ? path : trimmedId
    }
    var displayLabel: String {
        let dp = (displayPath ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return dp.isEmpty ? path : dp
    }
    var isSyncedProject: Bool {
        !(projectId ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }
    var isMissing: Bool {
        exists == false
    }

    init(
        id: String,
        name: String = "",
        path: String,
        displayPath: String? = nil,
        projectId: String? = nil,
        exists: Bool? = nil
    ) {
        self.id = id
        self.name = name
        self.path = path
        self.displayPath = displayPath
        self.projectId = projectId
        self.exists = exists
    }

    init(from ws: NodeWorkspace) {
        self.id = ws.id
        self.name = ws.name
        self.path = ws.path
        self.displayPath = ws.displayPath
        self.projectId = ws.projectId
        self.exists = ws.exists
    }

    enum CodingKeys: String, CodingKey {
        case id, name, path, displayPath, projectId, exists
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = (try? c.decodeIfPresent(String.self, forKey: .id)) ?? ""
        name = (try? c.decodeIfPresent(String.self, forKey: .name)) ?? ""
        path = (try? c.decodeIfPresent(String.self, forKey: .path)) ?? ""
        displayPath = try? c.decodeIfPresent(String.self, forKey: .displayPath)
        projectId = try? c.decodeIfPresent(String.self, forKey: .projectId)
        exists = try? c.decodeIfPresent(Bool.self, forKey: .exists)
    }
}
struct NodeWorkspacesResponse: Codable, Equatable {
    var homeDir: String? = nil
    var workspaces: [NodeAuthorizedWorkspace]
    var restrictWorkspaces: Bool? = nil

    enum CodingKeys: String, CodingKey { case homeDir, workspaces, restrictWorkspaces }

    init(homeDir: String? = nil, workspaces: [NodeAuthorizedWorkspace] = [], restrictWorkspaces: Bool? = nil) {
        self.homeDir = homeDir
        self.workspaces = workspaces
        self.restrictWorkspaces = restrictWorkspaces
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        homeDir = try? c.decodeIfPresent(String.self, forKey: .homeDir)
        workspaces = (try? c.decodeIfPresent([NodeAuthorizedWorkspace].self, forKey: .workspaces)) ?? []
        restrictWorkspaces = try? c.decodeIfPresent(Bool.self, forKey: .restrictWorkspaces)
    }
}
struct NodeWorkspaceAddResponse: Codable, Equatable {
    var workspace: NodeAuthorizedWorkspace? = nil
    var workspaces: [NodeAuthorizedWorkspace]? = nil
    var restrictWorkspaces: Bool? = nil
}
struct NodeWorkspaceRemoveResponse: Codable, Equatable {
    var ok: Bool? = nil
    var workspaces: [NodeAuthorizedWorkspace]? = nil
    var restrictWorkspaces: Bool? = nil
}
func workspacePathBasename(_ rawPath: String) -> String {
    var clean = rawPath
    while clean.hasSuffix("/") || clean.hasSuffix("\\") {
        clean.removeLast()
    }
    if let idx = clean.lastIndex(where: { $0 == "/" || $0 == "\\" }) {
        return String(clean[clean.index(after: idx)...])
    }
    return clean
}
struct NodeInfo: Codable, Identifiable, Hashable {
    var id: String; var name: String?; var os: String?; var arch: String?; var hostname: String?; var homeDir: String?; var permissions: [String]?; var protocolVersion: Int?; var capabilities: [String]?; var version: String?
    var installKind: String? = nil; var selfUpdateSupported: Bool? = nil; var updateState: String? = nil; var compatStatus: String? = nil; var compatReason: String? = nil; var requiredVersion: String? = nil
    var connected: Bool?; var reconnecting: Bool?; var transport: String?; var lastSeenAt: String?; var harnesses: [NodeHarnessInfo]?; var workspaces: [NodeWorkspace]?; var restrictWorkspaces: Bool? = nil; var maxPermissionMode: String?; var activeTaskIds: [String]?
    var priorityTier: String? = nil; var priorityWeight: Int? = nil; var activeTaskCount: Int? = nil; var onBattery: Bool? = nil; var rttMs: Int? = nil; var isOutdated: Bool { (protocolVersion ?? 1) < ClientProtocol.current }
}
struct ScreenState: Codable, Hashable { var target: String?; var owner: String?; var ownerClientId: String?; var ownerClientName: String?; var botId: String?; var botName: String?; var taskId: String?; var originHostId: String?; var since: String? }
struct TakeoverRequest: Codable, Identifiable, Hashable { var id: String; var target: String?; var targetName: String? = nil; var botId: String?; var botName: String?; var taskId: String?; var deviceId: String?; var reason: String?; var app: String?; var createdAt: String? }
struct DesktopTarget: Codable, Identifiable, Hashable {
    var id: String; var canonicalId: String?; var name: String?; var local: Bool?
    var isSelf: Bool? = nil; var selfControl: Bool? = nil
    var hostId: String?; var slot: String?; var os: String?; var arch: String?; var supported: Bool?; var virtual: Bool?; var virtualSupported: Bool?
    var allowPeerView: Bool? = nil; var allowPeerControl: Bool? = nil
    var protocolVersion: Int?; var outdated: Bool?; var powerState: String?; var backend: String?; var screen: ScreenState?
}
struct DesktopFrame: Codable { var jpegBase64: String; var imageWidth: Double?; var imageHeight: Double?; var logicalX: Double?; var logicalY: Double?; var logicalWidth: Double?; var logicalHeight: Double? }
struct DesktopStatus: Codable { var screenRecording: String?; var accessibility: String?; var virtual: Bool? = nil; var powerState: String? = nil }
struct DesktopState: Codable {
    var target: String? = nil; var isSelf: Bool? = nil; var allowPeerView: Bool? = nil; var allowPeerControl: Bool? = nil
    var screen: ScreenState?; var takeovers: [TakeoverRequest]?; var status: DesktopStatus?
    var virtualScreens: [DesktopMachineVirtualScreen]? = nil
}
struct FallbackHost: Codable, Hashable { var label: String?; var address: String; var token: String? }
struct ServerProfile: Codable, Identifiable, Hashable { var id: String; var label: String; var address: String; var token: String; var standbyAddress: String?; var standbyToken: String?; var fallbackHosts: [FallbackHost]? }
struct RoutineRun: Codable, Identifiable, Hashable { var id: String; var routineId: String?; var routineName: String?; var trigger: String?; var status: String?; var delivery: String?; var harness: String?; var model: String?; var output: String?; var liveText: String?; var error: String?; var durationMs: Double?; var costUsd: Double?; var inputTokens: Int?; var outputTokens: Int?; var startedAt: String?; var finishedAt: String?; var modelFallback: ModelFallbackInfo? = nil }
struct RoutineWatchState: Codable, Hashable { var botId: String?; var routineId: String?; var lastHash: String?; var lastExitCode: Int?; var lastCheckedAt: String?; var lastTriggeredAt: String? }
struct WorkloadLeaseView: Codable, Hashable {
    var key: String
    var botId: String?
    var ownerHostId: String
    var ownerHostName: String?
    var pid: Int?
    var summary: String?
    var state: String
    var updatedAt: String?
    var expiresAt: String?
    var displayHost: String { let n = (ownerHostName ?? "").trimmingCharacters(in: .whitespacesAndNewlines); return n.isEmpty ? ownerHostId : n }
}
struct RuntimePreflightResult: Codable, Hashable {
    var ready: Bool
    var missingBins: [String]?
    var missingEnvRefs: [String]?
    var bootstrapPending: Bool?
    var effectiveSetupCommand: String?
    var workspaceBinDirs: [String]?
    var checkedAt: String?
}
struct RuntimeBootstrapResult: Codable, Hashable {
    var botId: String?
    var ran: Bool
    var cached: Bool
    var skipped: Bool?
    var command: String?
    var fingerprint: String?
    var output: String?
    var durationMs: Int64?
    var completedAt: String?
}
struct RoutinePortabilityIssue: Codable, Hashable {
    var code: String
    var field: String
    var severity: String
    var match: String?
    var message: String
}
struct RoutineItem: Codable, Identifiable, Hashable {
    var id: String; var botId: String?; var botName: String?; var name: String?; var everyMinutes: Int?; var dailyAt: String?; var cron: String?; var runAt: String?; var timezone: String?; var webhookTrigger: Bool?; var webhookPath: String?; var webhookSecretSet: Bool?; var webhookUrl: String?; var watchCommand: String?; var watchTimeoutSec: Int?; var prompt: String?; var harness: String?; var model: String?; var mainDelivery: String?
    var permissionMode: String?; var targetDevice: String?; var targetDeviceName: String?; var targetDeviceOffline: Bool?; var failoverPolicy: String?; var portabilityWarnings: [RoutinePortabilityIssue]?; var envRefs: [String]?; var requiresBins: [String]?; var setupCommand: String?; var workloadKey: String?; var activeWorkload: WorkloadLeaseView?; var onError: String?; var enabled: Bool?; var running: Bool?; var nextRunAt: String?; var lastRun: RoutineRun?; var watchState: RoutineWatchState?; var hasActiveError: Bool?; var errorAcked: Bool?; var errorAckedAt: String?
    var isRawError: Bool { if running == true { return false }; if lastRun?.status == "error" { return true }; let hasWatch = !(watchCommand ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty; return hasWatch && (watchState?.lastExitCode ?? 0) != 0 }
    var isErrorActive: Bool { if let hasActiveError { return hasActiveError }; return isRawError && errorAcked != true }
    var isErrorAcked: Bool { errorAcked == true }
    var isTargetOffline: Bool { enabled == true && running != true && targetDeviceOffline == true && (failoverPolicy ?? "auto") != "auto" }
    var latestTaskId: String? { guard let rid = lastRun?.id, rid.hasPrefix("tsk_") else { return nil }; return rid }
}
enum RoutineTriggerMode: String, CaseIterable {
    case interval, daily, cron, once, webhook
    var supportsTimezone: Bool { self == .daily || self == .cron || self == .once }; var supportsWatch: Bool { self != .webhook }
    static func detect(from rt: RoutineItem?) -> RoutineTriggerMode { let hasEvery = (rt?.everyMinutes ?? 0) > 0; let hasDaily = !(rt?.dailyAt ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty; let hasCron = !(rt?.cron ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty; let hasRunAt = !(rt?.runAt ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty; if hasCron { return .cron }; if hasDaily && !hasEvery { return .daily }; if hasRunAt && !hasEvery { return .once }; if !hasEvery && !hasDaily && !hasRunAt && rt?.webhookTrigger == true { return .webhook }; return .interval }
}
struct RoutineTemplate: Identifiable, Hashable, Sendable {
    let id: String
    let cron: String
    let symbol: String
    let nameKey: String
    let descKey: String
    let promptKey: String

    static let builtIn: [RoutineTemplate] = [
        RoutineTemplate(
            id: "daily_branch_cleanup",
            cron: "0 21 * * *",
            symbol: "arrow.triangle.branch",
            nameKey: "rtTplDailyBranchCleanupName",
            descKey: "rtTplDailyBranchCleanupSummary",
            promptKey: "rtTplDailyBranchCleanupPrompt"
        ),
        RoutineTemplate(
            id: "cross_bot_reconcile",
            cron: "30 12,20 * * *",
            symbol: "checklist",
            nameKey: "rtTplCrossBotReconcileName",
            descKey: "rtTplCrossBotReconcileSummary",
            promptKey: "rtTplCrossBotReconcilePrompt"
        ),
        RoutineTemplate(
            id: "fleet_health_sentinel",
            cron: "0 */2 * * *",
            symbol: "heart.text.square",
            nameKey: "rtTplFleetHealthSentinelName",
            descKey: "rtTplFleetHealthSentinelSummary",
            promptKey: "rtTplFleetHealthSentinelPrompt"
        ),
        RoutineTemplate(
            id: "morning_briefing",
            cron: "30 8 * * 1-5",
            symbol: "sun.horizon",
            nameKey: "rtTplMorningBriefingName",
            descKey: "rtTplMorningBriefingSummary",
            promptKey: "rtTplMorningBriefingPrompt"
        ),
    ]
}
struct RoutineFormDraft {
    var name = ""; var mode: RoutineTriggerMode = .interval; var every = "60"; var daily = "09:00"; var cron = "0 9 * * 1-5"; var runAt = ""; var timezone = ""; var watchCommand = ""; var watchTimeoutSec = "30"; var webhookTrigger = false; var secret = ""; var secretSet = false; var clearSecret = false; var webhookUrl = ""; var delivery = "receipt"; var permMode = ""; var targetDevice = ""; var failoverPolicy = "auto"; var envRefs: [String] = []; var requiresBinsText = ""; var setupCommand = ""; var workloadKey = ""; var onError = "notify"; var harness = ""; var model = ""; var prompt = ""; var enabled = true
    static func from(_ rt: RoutineItem?) -> RoutineFormDraft {
        let hasEvery = (rt?.everyMinutes ?? 0) > 0; let dailyTrimmed = (rt?.dailyAt ?? "").trimmingCharacters(in: .whitespacesAndNewlines); let cronTrimmed = (rt?.cron ?? "").trimmingCharacters(in: .whitespacesAndNewlines); let runAtTrimmed = (rt?.runAt ?? "").trimmingCharacters(in: .whitespacesAndNewlines); let mode = RoutineTriggerMode.detect(from: rt); let perm = (rt?.permissionMode == "auto" || rt?.permissionMode == "plan") ? (rt?.permissionMode ?? "") : ""; let rawTargetDev = (rt?.targetDevice ?? "").trimmingCharacters(in: .whitespacesAndNewlines); let rawFailover = (rt?.failoverPolicy ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased(); let failover = rawFailover == "primary_only" ? "primary_only" : "auto"; let rawOnErr = (rt?.onError ?? "").trimmingCharacters(in: .whitespacesAndNewlines); let onErr = (rawOnErr == "triage" || rawOnErr == "auto_heal") ? rawOnErr : "notify"; let timeout = (rt?.watchTimeoutSec ?? 0) > 0 ? "\(rt!.watchTimeoutSec!)" : "30"
        return RoutineFormDraft(name: rt?.name ?? "", mode: mode, every: hasEvery ? "\(rt!.everyMinutes!)" : "60", daily: dailyTrimmed.isEmpty ? "09:00" : dailyTrimmed, cron: cronTrimmed.isEmpty ? "0 9 * * 1-5" : cronTrimmed, runAt: runAtTrimmed, timezone: (rt?.timezone ?? "").trimmingCharacters(in: .whitespacesAndNewlines), watchCommand: rt?.watchCommand ?? "", watchTimeoutSec: timeout, webhookTrigger: rt?.webhookTrigger == true || mode == .webhook, secret: "", secretSet: rt?.webhookSecretSet ?? false, clearSecret: false, webhookUrl: rt?.webhookUrl ?? "", delivery: rt?.mainDelivery ?? "receipt", permMode: perm, targetDevice: rawTargetDev, failoverPolicy: failover, envRefs: normalizeVaultEnvRefs(rt?.envRefs ?? []), requiresBinsText: formatRequiredBinsCSV(rt?.requiresBins ?? []), setupCommand: (rt?.setupCommand ?? "").trimmingCharacters(in: .whitespacesAndNewlines), workloadKey: (rt?.workloadKey ?? "").trimmingCharacters(in: .whitespacesAndNewlines), onError: onErr, harness: (rt?.harness ?? "").trimmingCharacters(in: .whitespacesAndNewlines), model: (rt?.model ?? "").trimmingCharacters(in: .whitespacesAndNewlines), prompt: rt?.prompt ?? "", enabled: rt?.enabled ?? true)
    }
    mutating func applyTemplate(_ template: RoutineTemplate, name: String, prompt: String) {
        self.name = name
        self.mode = .cron
        self.cron = template.cron
        self.webhookTrigger = false
        self.prompt = prompt
    }
    func matchesTemplate(_ template: RoutineTemplate, name: String, prompt: String) -> Bool {
        self.name == name && self.prompt == prompt && self.mode == .cron && self.cron == template.cron
    }
    mutating func resetTemplateFields() {
        self.name = ""
        self.mode = .interval
        self.every = "60"
        self.daily = "09:00"
        self.cron = "0 9 * * 1-5"
        self.runAt = ""
        self.prompt = ""
    }
    static func isASCIITimeHHMM(_ s: String) -> Bool {
        let u = s.utf8
        guard u.count == 5 else { return false }
        var idx = u.startIndex
        let b0 = u[idx]; idx = u.index(after: idx)
        let b1 = u[idx]; idx = u.index(after: idx)
        let b2 = u[idx]; idx = u.index(after: idx)
        let b3 = u[idx]; idx = u.index(after: idx)
        let b4 = u[idx]
        return b0 >= 48 && b0 <= 57 && b1 >= 48 && b1 <= 57 && b2 == 58 && b3 >= 48 && b3 <= 57 && b4 >= 48 && b4 <= 57
    }
    static func isAllASCIIDigits(_ s: String) -> Bool {
        let u = s.utf8
        guard !u.isEmpty else { return false }
        for b in u where b < 48 || b > 57 { return false }
        return true
    }
    func buildPayload() -> (body: [String: Any]?, errorKey: String?) {
        let n = name.trimmingCharacters(in: .whitespacesAndNewlines); let pr = prompt.trimmingCharacters(in: .whitespacesAndNewlines); if n.isEmpty { return (nil, "rtNameRequired") }; if pr.isEmpty { return (nil, "rtPromptRequired") }; let everyMinutes = mode == .interval ? (Int(every.trimmingCharacters(in: .whitespacesAndNewlines)) ?? 0) : 0; let dailyAt = mode == .daily ? daily.trimmingCharacters(in: .whitespacesAndNewlines) : ""; let cronExpr = mode == .cron ? cron.trimmingCharacters(in: .whitespacesAndNewlines) : ""; let runAtVal = mode == .once ? runAt.trimmingCharacters(in: .whitespacesAndNewlines) : ""; let timezoneVal = mode.supportsTimezone ? timezone.trimmingCharacters(in: .whitespacesAndNewlines) : ""; let watchCmdVal = mode.supportsWatch ? watchCommand.trimmingCharacters(in: .whitespacesAndNewlines) : ""; if mode == .interval && everyMinutes <= 0 { return (nil, "rtEveryPositive") }
        if mode == .daily && !Self.isASCIITimeHHMM(dailyAt) { return (nil, "rtTimeFormatErr") }; if mode == .cron && cronExpr.isEmpty { return (nil, "rtCronRequired") }; if mode == .once && runAtVal.isEmpty { return (nil, "rtRunAtRequired") }; var watchTimeoutVal = 0
        if !watchCmdVal.isEmpty {
            let rawTimeout = watchTimeoutSec.trimmingCharacters(in: .whitespacesAndNewlines)
            if !rawTimeout.isEmpty {
                guard Self.isAllASCIIDigits(rawTimeout),
                      let parsed = Int(rawTimeout),
                      (1...300).contains(parsed) else { return (nil, "rtWatchTimeoutRange") }
                watchTimeoutVal = parsed
            }
        }
        var body: [String: Any] = ["name": n, "everyMinutes": everyMinutes, "dailyAt": dailyAt, "cron": cronExpr, "runAt": runAtVal, "timezone": timezoneVal, "webhookTrigger": mode == .webhook ? true : webhookTrigger, "webhookUrl": webhookUrl.trimmingCharacters(in: .whitespacesAndNewlines), "watchCommand": watchCmdVal, "watchTimeoutSec": watchTimeoutVal, "prompt": pr, "harness": harness.trimmingCharacters(in: .whitespacesAndNewlines), "model": model.trimmingCharacters(in: .whitespacesAndNewlines), "mainDelivery": delivery, "permissionMode": permMode, "targetDevice": targetDevice.trimmingCharacters(in: .whitespacesAndNewlines), "failoverPolicy": failoverPolicy, "envRefs": normalizeVaultEnvRefs(envRefs), "requiresBins": parseRequiredBinsCSV(requiresBinsText), "setupCommand": setupCommand.trimmingCharacters(in: .whitespacesAndNewlines), "workloadKey": workloadKey.trimmingCharacters(in: .whitespacesAndNewlines), "onError": onError, "enabled": enabled]; let sec = secret.trimmingCharacters(in: .whitespacesAndNewlines); if clearSecret { body["clearWebhookSecret"] = true } else if !sec.isEmpty { body["webhookSecret"] = sec }; return (body, nil)
    }
    mutating func setTargetDevice(_ next: String) {
        let prev = targetDevice.trimmingCharacters(in: .whitespacesAndNewlines)
        let trimmed = next.trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmed.isEmpty {
            failoverPolicy = "auto"
        } else if prev.isEmpty {
            failoverPolicy = "primary_only"
        }
        targetDevice = next
    }
    var hasPortabilityRisk: Bool {
        hasRoutinePortabilityRisk(
            watchCommand: mode.supportsWatch ? watchCommand : "",
            setupCommand: setupCommand,
            prompt: prompt,
            targetDevice: targetDevice,
            failoverPolicy: failoverPolicy
        )
    }
}
private let routineLocalHomePathRegex = try? NSRegularExpression(
    pattern: #"(?:^|[\s"'=:(,`])(?:~/|\$HOME/|\$\{HOME\}/|/Users/[A-Za-z0-9._-]+/|/home/[A-Za-z0-9._-]+/|/root/|[A-Za-z]:[\\/]+Users[\\/]|%USERPROFILE%[\\/])"#,
    options: [.caseInsensitive]
)
private let routineShellSSHRegex = try? NSRegularExpression(
    pattern: #"(?:^|[;&|(\s"'`])(?:exec\s+|/usr/bin/)?ssh\s+(?:-[A-Za-z0-9]|[^\s"'`;|&]+)"#
)
private let routinePromptSSHRegex = try? NSRegularExpression(
    pattern: #"(?:^|[`"'(&;|]|\bexec\s+)\s*ssh\s+(?:-[A-Za-z0-9]|[^\s`"']+@|[a-zA-Z0-9._-]+\s+[^\s`"']+)"#
)
func isRoutineHardPinned(targetDevice: String, failoverPolicy: String) -> Bool {
    var td = targetDevice.trimmingCharacters(in: .whitespacesAndNewlines)
    let lower = td.lowercased()
    if lower.hasPrefix("host:") { td = String(td.dropFirst(5)).trimmingCharacters(in: .whitespacesAndNewlines) }
    else if lower.hasPrefix("node:") { td = String(td.dropFirst(5)).trimmingCharacters(in: .whitespacesAndNewlines) }
    guard !td.isEmpty, td.lowercased() != "auto" else { return false }
    return failoverPolicy.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() != "auto"
}
private func regexMatches(_ regex: NSRegularExpression?, in text: String) -> Bool {
    guard let regex, !text.isEmpty else { return false }
    let range = NSRange(text.startIndex..<text.endIndex, in: text)
    return regex.firstMatch(in: text, range: range) != nil
}
func hasRoutinePortabilityRisk(watchCommand: String, setupCommand: String, prompt: String, targetDevice: String, failoverPolicy: String) -> Bool {
    if isRoutineHardPinned(targetDevice: targetDevice, failoverPolicy: failoverPolicy) { return false }
    let watch = watchCommand.trimmingCharacters(in: .whitespacesAndNewlines)
    let setup = setupCommand.trimmingCharacters(in: .whitespacesAndNewlines)
    let pr = prompt.trimmingCharacters(in: .whitespacesAndNewlines)
    if regexMatches(routineLocalHomePathRegex, in: watch) || regexMatches(routineShellSSHRegex, in: watch) { return true }
    if regexMatches(routineLocalHomePathRegex, in: setup) || regexMatches(routineShellSSHRegex, in: setup) { return true }
    if regexMatches(routineLocalHomePathRegex, in: pr) || regexMatches(routinePromptSSHRegex, in: pr) { return true }
    return false
}
func normalizeRequiredBins(_ bins: [String]) -> [String] {
    var out: [String] = []
    var seen = Set<String>()
    for raw in bins {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty, seen.insert(trimmed).inserted else { continue }
        out.append(trimmed)
    }
    return out
}
func parseRequiredBinsCSV(_ raw: String) -> [String] {
    guard !raw.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { return [] }
    return normalizeRequiredBins(raw.split(separator: ",").map(String.init))
}
func formatRequiredBinsCSV(_ bins: [String]) -> String {
    normalizeRequiredBins(bins).joined(separator: ", ")
}
func normalizeVaultEnvRefs(_ refs: [String]) -> [String] {
    var out: [String] = []
    var seen = Set<String>()
    for raw in refs {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty, seen.insert(trimmed).inserted else { continue }
        out.append(trimmed)
    }
    return out
}
struct BotsResp: Decodable {
    var bots: [BotStatus]?; var server: ServerInfo?
    var botPreviewsIncluded: Bool? = nil
}
struct BotReadPayload: Codable, Equatable, Hashable {
    var botId: String
    var lastReadAt: String? = nil
    var lastReadMsgId: String? = nil
    var firstUnreadMsgId: String? = nil
    var unreadCount: Int = 0
    var manualUnread: Bool? = nil

    init(
        botId: String,
        lastReadAt: String? = nil,
        lastReadMsgId: String? = nil,
        firstUnreadMsgId: String? = nil,
        unreadCount: Int = 0,
        manualUnread: Bool? = nil
    ) {
        self.botId = botId
        self.lastReadAt = lastReadAt
        self.lastReadMsgId = lastReadMsgId
        self.firstUnreadMsgId = firstUnreadMsgId
        self.unreadCount = max(0, unreadCount)
        self.manualUnread = manualUnread
    }

    enum CodingKeys: String, CodingKey {
        case botId, lastReadAt, lastReadMsgId, firstUnreadMsgId, unreadCount, manualUnread
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        botId = (try? c.decodeIfPresent(String.self, forKey: .botId)) ?? ""
        lastReadAt = try? c.decodeIfPresent(String.self, forKey: .lastReadAt)
        lastReadMsgId = try? c.decodeIfPresent(String.self, forKey: .lastReadMsgId)
        firstUnreadMsgId = try? c.decodeIfPresent(String.self, forKey: .firstUnreadMsgId)
        unreadCount = max(0, (try? c.decodeIfPresent(Int.self, forKey: .unreadCount)) ?? 0)
        manualUnread = try? c.decodeIfPresent(Bool.self, forKey: .manualUnread)
    }

    var effectiveUnreadBadgeCount: Int {
        if unreadCount > 0 { return unreadCount }
        return manualUnread == true ? 1 : 0
    }
}
struct MessagesResp: Decodable {
    var messages: [ChatMessage]?
    var delta: Bool? = nil
    var afterId: String? = nil
    var hasMoreBefore: Bool? = nil
    var hasMoreAfter: Bool? = nil
    var oldestId: String? = nil
    var newestId: String? = nil
    var anchorFound: Bool? = nil
}
struct BootstrapResp: Decodable {
    var bots: [BotStatus]? = nil
    var server: ServerInfo? = nil
    var botPreviewsIncluded: Bool? = nil
    var tasksByBot: [String: [BotTask]]? = nil
    var ripplesByBot: [String: [Ripple]]? = nil
    var settings: SettingsData? = nil
    var nodes: [NodeInfo]? = nil
    var takeovers: [TakeoverRequest]? = nil
    var desktopTargets: TargetsResp? = nil
    var questions: [PendingQuestion]? = nil
    var secrets: [PendingSecretRequest]? = nil
    var approvals: [PendingApproval]? = nil
    var tailcat: TailcatStatus? = nil
    var tailscale: HostTailscaleStatus? = nil
    var update: UpdateStatus? = nil
    var lanJoinRequests: [LANJoinRequestView]? = nil
    var systemAlerts: [SystemAlert]? = nil
    var activeBotId: String? = nil
    var activeMessages: [ChatMessage]? = nil
    var activeMessagesEtag: String? = nil
    var activeMessagesNotModified: Bool? = nil
    var activeMessagesDelta: Bool? = nil
    var activeMessagesHasMoreBefore: Bool? = nil
    var directMeshLink: String? = nil
    var meshEntryLinks: [String]? = nil
    var canUpgradeDeviceToken: Bool? = nil
    var eventSeq: UInt64? = nil
    var eventCursor: String? = nil
}
struct UpgradeDeviceTokenResp: Decodable {
    var ok: Bool?
    var alreadyUpgraded: Bool?
    var token: String?
    var tokenId: String?
}
struct NodesResp: Decodable { var nodes: [NodeInfo]? }
struct TakeoversResp: Decodable { var ok: Bool?; var items: [TakeoverRequest]? }
enum JSONValue: Codable, Hashable {
    case string(String)
    case number(Double)
    case bool(Bool)
    case array([JSONValue])
    case object([String: JSONValue])
    case null
    init(from decoder: Decoder) throws {
        let c = try decoder.singleValueContainer()
        if c.decodeNil() { self = .null }
        else if let b = try? c.decode(Bool.self) { self = .bool(b) }
        else if let n = try? c.decode(Double.self) { self = .number(n) }
        else if let s = try? c.decode(String.self) { self = .string(s) }
        else if let a = try? c.decode([JSONValue].self) { self = .array(a) }
        else if let o = try? c.decode([String: JSONValue].self) { self = .object(o) }
        else { self = .null }
    }
    func encode(to encoder: Encoder) throws { var c = encoder.singleValueContainer(); switch self { case .string(let s): try c.encode(s); case .number(let n): try c.encode(n); case .bool(let b): try c.encode(b); case .array(let a): try c.encode(a); case .object(let o): try c.encode(o); case .null: try c.encodeNil() } }
    var stringValue: String? { switch self { case .string(let s): return s; case .number(let n): return n.truncatingRemainder(dividingBy: 1) == 0 ? String(Int(n)) : String(n); case .bool(let b): return b ? "true" : "false"; default: return nil } }
    var boolValue: Bool? { if case .bool(let b) = self { return b }; return nil }
    var stringArrayValue: [String]? { if case .array(let a) = self { return a.compactMap(\.stringValue) }; return nil }
    var intValue: Int? { switch self { case .number(let n): return n.isFinite ? Int(n) : nil; case .string(let s): return Int(s.trimmingCharacters(in: .whitespacesAndNewlines)); default: return nil } }
    var anyValue: Any { switch self { case .string(let s): return s; case .number(let n): if n.isFinite && n.truncatingRemainder(dividingBy: 1) == 0 { return Int(n) }; return n; case .bool(let b): return b; case .array(let a): return a.map(\.anyValue); case .object(let o): return o.mapValues(\.anyValue); case .null: return NSNull() } }
}
struct QuestionOption: Codable, Hashable { var value: String; var label: String?; var description: String? }
struct QuestionField: Codable, Hashable {
    var key: String; var title: String?; var description: String?; var type: String; var required: Bool?; var placeholder: String?
    var `default`: JSONValue?
    var options: [QuestionOption]?; var custom: Bool?
}
struct PendingQuestion: Codable, Identifiable, Hashable { var id: String; var botId: String; var botName: String?; var taskId: String?; var taskAlias: String?; var taskTitle: String?; var rippleId: String?; var deviceId: String?; var title: String?; var fields: [QuestionField]; var createdAt: String? }
struct QuestionsResp: Decodable { var ok: Bool?; var items: [PendingQuestion]? }
struct SecretFieldSpec: Codable, Identifiable, Hashable {
    var name: String; var label: String; var kind: String?; var secret: Bool?; var placeholder: String?; var value: String? = nil; var defaultValue: String? = nil; var required: Bool; var id: String { name }
    var isMasked: Bool {
        switch (kind ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased() {
        case "username", "email", "text": return false
        default: return secret ?? true
        }
    }
    var canPrefill: Bool {
        if isMasked || secret == true { return false }
        switch (kind ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased() {
        case "password", "otp", "token": return false
        default: break
        }
        switch name.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() {
        case "password", "passwd", "passphrase", "pwd", "secret", "token", "otp", "totp", "pin", "cvv", "cvc",
             "api_key", "apikey", "access_token", "refresh_token", "private_key", "privatekey", "client_secret":
            return false
        default:
            return true
        }
    }
    var isAccountField: Bool {
        guard canPrefill else { return false }
        let k = (kind ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if k == "username" || k == "email" { return true }
        switch name.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() {
        case "username", "user", "account", "email", "login": return true
        default: return false
        }
    }
    var prefillValue: String? {
        guard canPrefill else { return nil }
        if let v = value?.trimmingCharacters(in: .whitespacesAndNewlines), !v.isEmpty { return v }
        if let dv = defaultValue?.trimmingCharacters(in: .whitespacesAndNewlines), !dv.isEmpty { return dv }
        return nil
    }
}
struct VaultApprovalCandidate: Codable, Hashable, Identifiable {
    var itemId: String
    var title: String
    var kind: String? = nil
    var subkind: String? = nil
    var host: String? = nil
    var url: String? = nil
    var username: String? = nil
    var hasOtp: Bool? = nil
    var id: String { itemId }
}
struct SecretProviderMatch: Codable, Identifiable, Hashable {
    var provider: String; var itemId: String; var title: String; var username: String?; var vault: String?
    var id: String { "\(provider):\(itemId)" }
}
struct PendingSecretRequest: Codable, Identifiable, Hashable {
    var id: String; var botId: String; var botName: String?; var taskId: String?; var taskAlias: String?; var taskTitle: String?; var rippleId: String?; var nodeId: String?; var nodeName: String?; var label: String; var reason: String?; var preset: String?; var delivery: String; var url: String?; var host: String?; var placeholder: String?; var multiline: Bool?; var fields: [SecretFieldSpec]?; var canTakeover: Bool?
    var mode: String? = nil
    var vaultCandidates: [VaultApprovalCandidate]? = nil
    var providerMatches: [SecretProviderMatch]?
    var vaultSave: String? = nil
    var defaultSaveToVault: Bool? = nil
    var ttlSec: Int?; var timeoutSec: Int?; var expiresAt: String?; var createdAt: String?
    var defaultProviderMatchUsername: String? {
        guard let matches = providerMatches, !matches.isEmpty else { return nil }
        if let vaultMatch = matches.first(where: {
            $0.provider.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() == "vault"
                && !($0.username ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        }), let user = vaultMatch.username?.trimmingCharacters(in: .whitespacesAndNewlines), !user.isEmpty {
            return user
        }
        for match in matches {
            if let user = match.username?.trimmingCharacters(in: .whitespacesAndNewlines), !user.isEmpty {
                return user
            }
        }
        return nil
    }
    func initialFieldValues() -> [String: String] {
        guard let fields, !fields.isEmpty else { return [:] }
        var out: [String: String] = [:]
        for f in fields {
            if let prefill = f.prefillValue { out[f.name] = prefill }
        }
        if let matchUser = defaultProviderMatchUsername,
           let accountField = fields.first(where: { $0.isAccountField }),
           (out[accountField.name] ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            out[accountField.name] = matchUser
        }
        return out
    }
    func canSubmit(singleValue: String, fieldValues: [String: String]) -> Bool {
        if let fields, !fields.isEmpty {
            return fields.allSatisfy { f in
                !f.required || !(fieldValues[f.name] ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            }
        }
        return !singleValue.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }
}
struct SecretsResp: Decodable { var ok: Bool?; var items: [PendingSecretRequest]? }
struct PermissionOption: Codable, Identifiable, Hashable {
    var id: String
    var kind: String
    var label: String
    var description: String?

    init(id: String, kind: String, label: String = "", description: String? = nil) {
        self.id = id
        self.kind = kind
        self.label = label
        self.description = description
    }

    enum CodingKeys: String, CodingKey { case id, kind, label, description }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = (try? c.decodeIfPresent(String.self, forKey: .id)) ?? ""
        kind = (try? c.decodeIfPresent(String.self, forKey: .kind)) ?? ""
        label = (try? c.decodeIfPresent(String.self, forKey: .label)) ?? ""
        description = try? c.decodeIfPresent(String.self, forKey: .description)
    }
}
struct WorkspaceAuthDetails: Equatable, Hashable {
    var deviceId: String
    var deviceName: String
    var path: String
    var taskTitle: String
    var taskSummary: String

    var hasDisplayContent: Bool {
        !deviceName.isEmpty || !path.isEmpty || !taskTitle.isEmpty || !taskSummary.isEmpty
    }
}
struct UpdateApprovalDetails: Equatable, Hashable {
    var hostLabel: String
    var hostPlatform: String
    var currentVersion: String
    var targetVersion: String
    var versionChange: String
    var source: String
    var sourceDetail: String
    var localPath: String
    var installPath: String
    var installKind: String
    var sha256: String
    var requester: String

    var hasTechnicalDetails: Bool {
        !source.isEmpty || !sourceDetail.isEmpty || !localPath.isEmpty || !installPath.isEmpty || !sha256.isEmpty || !requester.isEmpty
    }
}
struct ResolvedApprovalActions: Equatable {
    var isUpdate: Bool = false
    var allowOnceLabel: String
    var allowAlwaysLabel: String
    var rejectLabel: String
    var immediateLabel: String = ""
    var allowOnceOpt: PermissionOption?
    var allowAlwaysOpt: PermissionOption?
    var immediateOpt: PermissionOption?
    var rejectOpt: PermissionOption?
    var showAllowAlways: Bool
}
private let prettySortedEncoderLock = NSLock()
private let prettySortedEncoder: JSONEncoder = { let e = JSONEncoder(); e.outputFormatting = [.prettyPrinted, .sortedKeys]; return e }()
struct PendingApproval: Codable, Identifiable, Hashable {
    var id: String; var botId: String; var botName: String?; var taskId: String?; var taskAlias: String?; var taskTitle: String?; var rippleId: String?; var deviceId: String?; var toolName: String; var kind: String?; var title: String?; var summary: String?; var rawInput: [String: JSONValue]?; var rawInputText: String?; var options: [PermissionOption]?; var mode: String?; var createdAt: String?; var expiresAt: String?

    init(
        id: String,
        botId: String,
        botName: String? = nil,
        taskId: String? = nil,
        taskAlias: String? = nil,
        taskTitle: String? = nil,
        rippleId: String? = nil,
        deviceId: String? = nil,
        toolName: String,
        kind: String? = nil,
        title: String? = nil,
        summary: String? = nil,
        rawInput: [String: JSONValue]? = nil,
        rawInputText: String? = nil,
        options: [PermissionOption]? = nil,
        mode: String? = nil,
        createdAt: String? = nil,
        expiresAt: String? = nil
    ) {
        self.id = id
        self.botId = botId
        self.botName = botName
        self.taskId = taskId
        self.taskAlias = taskAlias
        self.taskTitle = taskTitle
        self.rippleId = rippleId
        self.deviceId = deviceId
        self.toolName = toolName
        self.kind = kind
        self.title = title
        self.summary = summary
        self.rawInput = rawInput
        self.rawInputText = rawInputText
        self.options = options
        self.mode = mode
        self.createdAt = createdAt
        self.expiresAt = expiresAt
    }

    enum CodingKeys: String, CodingKey {
        case id, botId, botName, taskId, taskAlias, taskTitle, rippleId, deviceId
        case toolName, kind, title, summary, rawInput, options, mode, createdAt, expiresAt
    }

    private static func parseRawInputJSONObject(_ text: String) -> [String: JSONValue]? {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty, let data = trimmed.data(using: .utf8) else { return nil }
        return decodeSharedJSON([String: JSONValue].self, from: data)
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        botId = try c.decode(String.self, forKey: .botId)
        botName = try? c.decodeIfPresent(String.self, forKey: .botName)
        taskId = try? c.decodeIfPresent(String.self, forKey: .taskId)
        taskAlias = try? c.decodeIfPresent(String.self, forKey: .taskAlias)
        taskTitle = try? c.decodeIfPresent(String.self, forKey: .taskTitle)
        rippleId = try? c.decodeIfPresent(String.self, forKey: .rippleId)
        deviceId = try? c.decodeIfPresent(String.self, forKey: .deviceId)
        toolName = (try? c.decodeIfPresent(String.self, forKey: .toolName)) ?? ""
        kind = try? c.decodeIfPresent(String.self, forKey: .kind)
        title = try? c.decodeIfPresent(String.self, forKey: .title)
        summary = try? c.decodeIfPresent(String.self, forKey: .summary)
        options = try? c.decodeIfPresent([PermissionOption].self, forKey: .options)
        mode = try? c.decodeIfPresent(String.self, forKey: .mode)
        createdAt = try? c.decodeIfPresent(String.self, forKey: .createdAt)
        expiresAt = try? c.decodeIfPresent(String.self, forKey: .expiresAt)

        if let dict = try? c.decodeIfPresent([String: JSONValue].self, forKey: .rawInput) {
            rawInput = dict
            rawInputText = nil
        } else if let str = try? c.decodeIfPresent(String.self, forKey: .rawInput) {
            let trimmed = str.trimmingCharacters(in: .whitespacesAndNewlines)
            if let parsed = Self.parseRawInputJSONObject(trimmed) {
                rawInput = parsed
                rawInputText = nil
            } else {
                rawInput = nil
                rawInputText = trimmed.isEmpty ? nil : trimmed
            }
        } else {
            rawInput = nil
            rawInputText = nil
        }
    }

    func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(id, forKey: .id)
        try c.encode(botId, forKey: .botId)
        try c.encodeIfPresent(botName, forKey: .botName)
        try c.encodeIfPresent(taskId, forKey: .taskId)
        try c.encodeIfPresent(taskAlias, forKey: .taskAlias)
        try c.encodeIfPresent(taskTitle, forKey: .taskTitle)
        try c.encodeIfPresent(rippleId, forKey: .rippleId)
        try c.encodeIfPresent(deviceId, forKey: .deviceId)
        try c.encode(toolName, forKey: .toolName)
        try c.encodeIfPresent(kind, forKey: .kind)
        try c.encodeIfPresent(title, forKey: .title)
        try c.encodeIfPresent(summary, forKey: .summary)
        if let rawInput {
            try c.encode(rawInput, forKey: .rawInput)
        } else if let rawInputText {
            try c.encode(rawInputText, forKey: .rawInput)
        }
        try c.encodeIfPresent(options, forKey: .options)
        try c.encodeIfPresent(mode, forKey: .mode)
        try c.encodeIfPresent(createdAt, forKey: .createdAt)
        try c.encodeIfPresent(expiresAt, forKey: .expiresAt)
    }

    var isWorkspaceAuth: Bool {
        kind == "workspace_auth"
    }

    var isUpdateApproval: Bool {
        let k = (kind ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let t = toolName.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        return k == "update" || t == "pebble.update.apply"
    }

    var isHighRiskApproval: Bool {
        if isUpdateApproval { return true }
        let k = (kind ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        return k == "shell"
    }

    var parsedRawInputObject: [String: JSONValue]? {
        if let rawInput, !rawInput.isEmpty { return rawInput }
        if let rawInputText, let parsed = Self.parseRawInputJSONObject(rawInputText), !parsed.isEmpty {
            return parsed
        }
        return nil
    }

    var workspaceAuthDetails: WorkspaceAuthDetails? {
        guard isWorkspaceAuth else { return nil }
        let obj = parsedRawInputObject
        func readString(_ key: String) -> String {
            guard case .string(let value)? = obj?[key] else { return "" }
            return value.trimmingCharacters(in: .whitespacesAndNewlines)
        }
        let rawDevId = readString("deviceId")
        let fallbackDevId = (deviceId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let resolvedDeviceId = rawDevId.isEmpty ? fallbackDevId : rawDevId
        let rawDevName = readString("deviceName")
        let resolvedDeviceName = rawDevName.isEmpty ? resolvedDeviceId : rawDevName
        let resolvedPath = readString("path")
        let rawTaskTitle = readString("taskTitle")
        let fallbackTaskTitle = (taskTitle ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let resolvedTaskTitle = rawTaskTitle.isEmpty ? fallbackTaskTitle : rawTaskTitle
        let resolvedTaskSummary = readString("taskSummary")
        return WorkspaceAuthDetails(
            deviceId: resolvedDeviceId,
            deviceName: resolvedDeviceName,
            path: resolvedPath,
            taskTitle: resolvedTaskTitle,
            taskSummary: resolvedTaskSummary
        )
    }

    var updateApprovalDetails: UpdateApprovalDetails? {
        guard isUpdateApproval else { return nil }
        let obj = parsedRawInputObject
        func readString(_ key: String) -> String {
            guard case .string(let value)? = obj?[key] else { return "" }
            return value.trimmingCharacters(in: .whitespacesAndNewlines)
        }
        let hostName = readString("hostName")
        let hostId = readString("hostId")
        let fallbackHost = (deviceId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let hostLabel = !hostName.isEmpty ? hostName : (!hostId.isEmpty ? hostId : fallbackHost)
        let hostPlatform = readString("hostPlatform")
        let currentVersion = readString("currentVersion")
        let targetVersion = readString("targetVersion")
        let versionChange: String = {
            if !currentVersion.isEmpty && !targetVersion.isEmpty {
                return "\(currentVersion) -> \(targetVersion)"
            }
            return !targetVersion.isEmpty ? targetVersion : currentVersion
        }()
        let source = readString("source")
        let sourceDetail = readString("sourceDetail")
        let localPath = readString("localPath")
        let installPath = readString("installPath")
        let installKind = readString("installKind")
        let sha256 = readString("sha256")
        let reqBot = readString("requestedByBot")
        let reqTask = readString("requestedByTask")
        let requester = [reqBot, reqTask].filter { !$0.isEmpty }.joined(separator: " / ")
        return UpdateApprovalDetails(
            hostLabel: hostLabel,
            hostPlatform: hostPlatform,
            currentVersion: currentVersion,
            targetVersion: targetVersion,
            versionChange: versionChange,
            source: source,
            sourceDetail: sourceDetail,
            localPath: localPath,
            installPath: installPath,
            installKind: installKind,
            sha256: sha256,
            requester: requester
        )
    }

    func resolvedActions(translate: (String) -> String) -> ResolvedApprovalActions {
        let opts = options ?? []
        let rejectOpt = opts.first(where: { $0.kind == "reject" })

        if isUpdateApproval {
            let gracefulOpt = opts.first(where: { $0.id == "upgrade_graceful" })
                ?? opts.first(where: { $0.kind == "allow_once" && $0.id != "upgrade_immediate" })
            let immediateOpt = opts.first(where: { $0.id == "upgrade_immediate" })
                ?? opts.first(where: { $0.kind == "allow_once" && $0.id != gracefulOpt?.id })
            return ResolvedApprovalActions(
                isUpdate: true,
                allowOnceLabel: translate("approvalUpgradeGraceful"),
                allowAlwaysLabel: "",
                rejectLabel: translate("approvalReject"),
                immediateLabel: translate("approvalUpgradeImmediate"),
                allowOnceOpt: gracefulOpt,
                allowAlwaysOpt: nil,
                immediateOpt: immediateOpt,
                rejectOpt: rejectOpt,
                showAllowAlways: false
            )
        }

        let allowOnceOpt = opts.first(where: { $0.kind == "allow_once" })
        let allowAlwaysOpt = opts.first(where: { $0.kind == "allow_always" })
        let showAllowAlways = allowAlwaysOpt != nil || (isWorkspaceAuth && opts.isEmpty)

        if isWorkspaceAuth {
            return ResolvedApprovalActions(
                isUpdate: false,
                allowOnceLabel: translate("approvalWorkspaceAllowOnce"),
                allowAlwaysLabel: translate("approvalWorkspaceAllowAlways"),
                rejectLabel: translate("approvalReject"),
                allowOnceOpt: allowOnceOpt,
                allowAlwaysOpt: allowAlwaysOpt,
                rejectOpt: rejectOpt,
                showAllowAlways: showAllowAlways
            )
        }

        func localizeStandardLabel(_ raw: String?, fallbackKey: String) -> String {
            let trimmed = (raw ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            guard !trimmed.isEmpty else { return translate(fallbackKey) }
            switch trimmed.lowercased() {
            case "allow once", "allow", "approve", "approve once", "allow this time":
                return translate("approvalAllowOnce")
            case "allow always", "always allow", "always", "allow for session", "allow session":
                return translate("approvalAllowAlways")
            case "reject", "deny", "decline", "cancel":
                return translate("approvalReject")
            default:
                return trimmed
            }
        }
        return ResolvedApprovalActions(
            isUpdate: false,
            allowOnceLabel: localizeStandardLabel(allowOnceOpt?.label, fallbackKey: "approvalAllowOnce"),
            allowAlwaysLabel: localizeStandardLabel(allowAlwaysOpt?.label, fallbackKey: "approvalAllowAlways"),
            rejectLabel: localizeStandardLabel(rejectOpt?.label, fallbackKey: "approvalReject"),
            allowOnceOpt: allowOnceOpt,
            allowAlwaysOpt: allowAlwaysOpt,
            rejectOpt: rejectOpt,
            showAllowAlways: showAllowAlways
        )
    }

    var rawInputPretty: String? {
        if let dict = parsedRawInputObject, !dict.isEmpty {
            prettySortedEncoderLock.lock()
            let data = try? prettySortedEncoder.encode(dict)
            prettySortedEncoderLock.unlock()
            if let data { return String(data: data, encoding: .utf8) }
        }
        if let rawInputText {
            let trimmed = rawInputText.trimmingCharacters(in: .whitespacesAndNewlines)
            if !trimmed.isEmpty { return trimmed }
        }
        return nil
    }
}
struct ApprovalsResp: Decodable { var ok: Bool?; var items: [PendingApproval]? }
struct RoutinesResp: Decodable { var routines: [RoutineItem]? }
struct RunsResp: Decodable { var runs: [RoutineRun]? }
struct TaskPlacementView: Codable, Equatable, Hashable {
    var mode: String; var agentHostId: String? = nil; var agentHostName: String? = nil; var targetDeviceId: String? = nil; var targetDeviceName: String? = nil; var reason: String? = nil
    var isSplit: Bool { switch mode { case "split_git_sync", "split_remote_shell", "split_remote_tools": return true; default: return false } }
    var modeLabelKey: String? { switch mode { case "local_same_peer": return "taskRoutingLocalSamePeer"; case "remote_same_peer": return "taskRoutingRemoteSamePeer"; case "split_git_sync": return "taskRoutingSplitGitSync"; case "split_remote_shell": return "taskRoutingSplitRemoteShell"; case "split_remote_tools": return "taskRoutingSplitRemoteTools"; default: return nil } }
}
struct TaskRoutingInfo: Equatable, Hashable {
    var mode: String; var modeLabel: String; var summary: String?; var agentHost: String?; var targetDevice: String?; var isSplit: Bool; var isRemote: Bool
    static func resolve(placement: TaskPlacementView?, nodes: [NodeInfo], translate: (String, [String: Any]) -> String) -> TaskRoutingInfo? {
        guard let placement else { return nil }; let mode = placement.mode.trimmingCharacters(in: .whitespacesAndNewlines); guard !mode.isEmpty else { return nil }
        let modeLabel: String = { if let key = placement.modeLabelKey { let localized = translate(key, [:]); if localized != key { return localized } }; return mode }()
        func resolvePeer(name: String?, id: String?) -> String? {
            let trimmedName = (name ?? "").trimmingCharacters(in: .whitespacesAndNewlines); if !trimmedName.isEmpty { return trimmedName }; let trimmedId = (id ?? "").trimmingCharacters(in: .whitespacesAndNewlines); guard !trimmedId.isEmpty else { return nil }; if trimmedId == "local" { let loc = translate("taskDeviceLocal", [:]); return loc == "taskDeviceLocal" ? trimmedId : loc }
            if let match = nodes.first(where: { $0.id == trimmedId }),
               let nodeName = match.name?.trimmingCharacters(in: .whitespacesAndNewlines),
               !nodeName.isEmpty { return nodeName }
            return trimmedId
        }
        let host = resolvePeer(name: placement.agentHostName, id: placement.agentHostId); let target = resolvePeer(name: placement.targetDeviceName, id: placement.targetDeviceId); let isSplit = placement.isSplit; let isRemote = isSplit || mode == "remote_same_peer"
        let summary: String? = { guard isSplit, let host, let target, !host.isEmpty, !target.isEmpty else { return nil }; return translate("taskRoutingSplitSummary", ["host": host, "target": target]) }()
        return TaskRoutingInfo(mode: mode, modeLabel: modeLabel, summary: summary, agentHost: host, targetDevice: target, isSplit: isSplit, isRemote: isRemote)
    }
}
struct PermissionClampInfo: Codable, Equatable, Hashable {
    var requestedMode: String
    var effectiveMode: String
    var ceilingMode: String? = nil
    var deviceId: String? = nil
    var deviceName: String? = nil
    var reason: String? = nil

    static func parse(from payload: JSONValue?) -> PermissionClampInfo? {
        guard case let .object(dict) = payload else { return nil }
        let requested = (dict["requestedMode"]?.stringValue ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let effective = (dict["effectiveMode"]?.stringValue ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        guard !requested.isEmpty, !effective.isEmpty else { return nil }
        func opt(_ key: String) -> String? {
            let s = (dict[key]?.stringValue ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            return s.isEmpty ? nil : s
        }
        return PermissionClampInfo(
            requestedMode: requested,
            effectiveMode: effective,
            ceilingMode: opt("ceilingMode"),
            deviceId: opt("deviceId"),
            deviceName: opt("deviceName"),
            reason: opt("reason")
        )
    }

    var isParentCeiling: Bool {
        (reason ?? "").trimmingCharacters(in: .whitespacesAndNewlines) == "parent_task_ceiling"
    }

    var displayDeviceLabel: String {
        let name = (deviceName ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !name.isEmpty { return name }
        let devId = (deviceId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return devId.isEmpty ? "device" : devId
    }
}
struct TaskStallAlertView: Codable, Hashable {
    var cardId: String
    var status: String
    var reason: String? = nil
    var label: String? = nil
    var summary: String? = nil
    var taskTitle: String? = nil
    var createdAt: String? = nil
    var resolvedAt: String? = nil
}
struct WorktreeSyncStatus: Codable, Hashable {
    var state: String? = nil; var source: String? = nil; var originHostId: String? = nil; var originHostName: String? = nil; var originOffline: Bool? = nil; var syncedAt: String? = nil; var headSha: String? = nil; var snapshotSha: String? = nil; var hasUncommittedWip: Bool? = nil; var mayHaveUnsyncedTail: Bool? = nil; var warningCode: String? = nil; var warning: String? = nil
}
struct BotTask: Codable, Identifiable, Hashable {
    var id: String; var botId: String; var kind: String; var title: String?; var prompt: String; var status: String; var deviceId: String?
    var placement: TaskPlacementView? = nil
    var harness: String?; var model: String?; var permissionMode: String?; var permissionClamp: PermissionClampInfo? = nil; var statusReason: LocalizedNotice? = nil; var workdir: String?; var workspaceId: String?; var isolation: String?; var worktreeBranch: String?; var branch: String?; var baseRef: String?; var worktreePath: String?; var checkpointRef: String?; var delivery: String?; var dependsOn: [String]?; var parentTaskId: String?; var rippleId: String?; var alias: String?; var role: String?; var groupName: String?
    var lastReadSeq: Int64?; var forkedFrom: String?; var routineId: String?; var routineName: String?; var trigger: String?; var slotKey: String?; var runtimeSessionId: String?; var output: String?; var liveText: String?; var error: String?; var tools: [String]?; var durationMs: Double?; var costUsd: Double?; var inputTokens: Int?; var outputTokens: Int?; var createdAt: String?; var startedAt: String?; var finishedAt: String?
    var injectedAt: String?; var lastProgressAt: String? = nil; var currentAction: String? = nil; var stalledAt: String? = nil; var stallAlertCardId: String? = nil; var stallAlert: TaskStallAlertView? = nil; var recoveryState: String? = nil; var recoverySummary: String? = nil; var pendingSummary: Bool? = nil; var supportsSteer: Bool?; var queued: Int?; var queueHeld: Bool?; var queuedItems: [QueuedItem]?; var appliedMode: String?; var queueItemId: Int64?; var deduplicated: Bool? = nil
    var lastContextTokens: Int? = nil; var lastContextWindowTokens: Int? = nil; var contextWindowTokens: Int? = nil
    var replyToBotId: String? = nil; var replyDelivery: String? = nil
    var projectId: String? = nil; var targetBranch: String? = nil; var landToMain: Bool? = nil; var dependsOnAliases: [String]? = nil; var waitingOnDeps: [String]? = nil
    var worktreeSync: WorktreeSyncStatus? = nil
    var originHost: String? = nil
    private static func stripTaskDisplayWrappers(_ raw: String) -> String {
        var s = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !s.isEmpty else { return "" }
        let bracketPrefixes = ["[message from ", "[message from bot", "[user-facing handoff from ", "[user-facing handoff note:", "[async reply from ", "[reply from ", "[routine notification:", "[scheduled routine:", "[task completed:", "[task failed:", "[task cancelled:", "[coalesced task completions", "[deferred wakeup", "[system note:", "[cross-bot routing", "[cross-bot handoff", "[coordinator action:", "[coordinator note:", "[previous session handoff note]", "[session handoff", "[supplemental project context]"]
        let plainPrefixes = ["message from bot", "user-facing handoff from bot", "async reply from bot", "reply from bot"]
        for _ in 0..<8 where !s.isEmpty {
            let lower = s.lowercased()
            if lower.hasPrefix("[pebble platform instructions]"), let range = lower.range(of: "[/pebble platform instructions]") {
                s = String(s[range.upperBound...]).trimmingCharacters(in: .whitespacesAndNewlines); continue
            }
            if lower.hasPrefix("<pebble_memory_snapshot"), let range = lower.range(of: "</pebble_memory_snapshot>") {
                s = String(s[range.upperBound...]).trimmingCharacters(in: .whitespacesAndNewlines); continue
            }
            if s.hasPrefix("["), bracketPrefixes.contains(where: { lower.hasPrefix($0) }), let end = s.firstIndex(of: "]") {
                var rest = String(s[s.index(after: end)...]).trimmingCharacters(in: .whitespacesAndNewlines)
                while let first = rest.first, ":-\u{FF1A}\u{2014}\u{2013}|".contains(first) { rest = String(rest.dropFirst()).trimmingCharacters(in: .whitespaces) }
                s = rest; continue
            }
            if let pfx = plainPrefixes.first(where: { lower.hasPrefix($0) }) {
                var rest = String(s.dropFirst(pfx.count))
                if rest.hasPrefix(":") {
                    let afterColon = rest.dropFirst()
                    let identEnd = afterColon.firstIndex(where: { !($0.isLetter || $0.isNumber || $0 == "_" || $0 == "-" || $0 == ".") }) ?? afterColon.endIndex
                    rest = String(afterColon[identEnd...])
                }
                let trimmedRest = rest.trimmingCharacters(in: .whitespaces)
                if rest.isEmpty || rest.hasPrefix("\n") || rest.hasPrefix("\r") || trimmedRest.isEmpty || (trimmedRest.first.map { ":-\u{FF1A}\u{2014}\u{2013}|".contains($0) } ?? false) {
                    var cleaned = trimmedRest
                    while let first = cleaned.first, ":-\u{FF1A}\u{2014}\u{2013}|".contains(first) { cleaned = String(cleaned.dropFirst()).trimmingCharacters(in: .whitespacesAndNewlines) }
                    s = cleaned; continue
                }
            }
            break
        }
        return s.trimmingCharacters(in: .whitespacesAndNewlines)
    }
    var displayTitle: String {
        let rawTitle = (title ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let cleanedTitle = Self.stripTaskDisplayWrappers(rawTitle)
        if !cleanedTitle.isEmpty { let line = cleanedTitle.split(separator: "\n", maxSplits: 1).first.map { String($0).trimmingCharacters(in: .whitespacesAndNewlines) } ?? cleanedTitle; if !line.isEmpty { return line.count > 64 ? String(line.prefix(64)) + "…" : line } }
        let rn = (routineName ?? "").trimmingCharacters(in: .whitespacesAndNewlines); if !rn.isEmpty { return rn }
        let cleanedPrompt = Self.stripTaskDisplayWrappers(prompt)
        let line = cleanedPrompt.split(separator: "\n", maxSplits: 1).first.map { String($0).trimmingCharacters(in: .whitespacesAndNewlines) } ?? (rawTitle.isEmpty ? id : rawTitle)
        let resolved = line.isEmpty ? (rawTitle.isEmpty ? id : rawTitle) : line
        return resolved.count > 64 ? String(resolved.prefix(64)) + "…" : resolved
    }
    var isCrossBotCollab: Bool { !(replyToBotId ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }
    var isStalled: Bool { status == "running" && !(stalledAt ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }
    var isPendingSummary: Bool { status == "completed" && pendingSummary == true }
    var isWaitingOnDeps: Bool { status == "queued" && (currentAction == "waiting_deps" || !(waitingOnDeps ?? []).isEmpty) }
    var isTerminal: Bool { status == "completed" || status == "failed" || status == "cancelled" }; var isWaiting: Bool { status == "waiting_approval" || status == "waiting_question" || status == "waiting_secret" || status == "waiting_takeover" || status == "waiting_confirm" || status == "paused_quota" || status == "paused_offline" }; var isStandingBy: Bool { status == "waiting" }; var isActive: Bool { !isTerminal }
    var canAcceptMessages: Bool { let k = kind.trimmingCharacters(in: .whitespacesAndNewlines); if k == "desktop" { return isActive }; if k.isEmpty || k == "worker" { return status != "cancelled" }; return false }
    var effectiveWorktreeBranch: String? { if let wb = worktreeBranch?.trimmingCharacters(in: .whitespacesAndNewlines), !wb.isEmpty { return wb }; if let b = branch?.trimmingCharacters(in: .whitespacesAndNewlines), !b.isEmpty { return b }; return nil }
}
struct BotTaskEvent: Codable, Identifiable, Hashable {
    var seq: Int64; var taskId: String; var botId: String; var eventType: String; var payload: JSONValue?; var createdAt: String?
    var id: Int64 { seq }
}
struct TasksResp: Decodable { var tasks: [BotTask]? }
struct TaskEventsResp: Decodable { var events: [BotTaskEvent]? }
struct TaskDiffFile: Codable, Hashable, Identifiable {
    var path: String; var status: String?; var additions: Int?; var deletions: Int?; var binary: Bool?
    var id: String { path }
}
struct TaskDiffResult: Codable, Hashable { var taskId: String; var branch: String?; var worktreePath: String?; var checkpointRef: String?; var files: [TaskDiffFile]; var patch: String; var truncated: Bool?; var worktreeSync: WorktreeSyncStatus? = nil }
struct TaskRollbackResult: Codable, Hashable { var taskId: String; var rolledBack: Bool; var removedWorktree: Bool?; var branch: String?; var worktreePath: String? }
struct TaskLandResult: Codable, Hashable { var taskId: String; var landed: Bool; var clean: Bool?; var branch: String?; var targetBranch: String?; var commitSha: String?; var appliedFiles: [String]?; var conflicts: [String]?; var removedWorktree: Bool?; var error: String?; var worktreeSync: WorktreeSyncStatus? = nil }
struct Ripple: Codable, Identifiable, Hashable {
    var id: String; var botId: String; var title: String?; var goal: String?; var status: String; var workdir: String?; var repoRoot: String?; var targetBranch: String?; var targetWorktreePath: String?; var setupCmd: String?; var coordinatorReadSeq: Int64?; var maxTurns: Int?; var totalTurns: Int?; var totalCostUsd: Double?; var stallTimeoutSec: Int?; var postCount: Int?; var activeCount: Int?; var waitingCount: Int?; var pausedCount: Int?
    var retiredCount: Int?; var latestPost: RipplePost?; var members: [BotTask]?; var createdAt: String?; var updatedAt: String?; var finishedAt: String?
    var projectId: String? = nil; var landToMain: Bool? = nil; var waitingDepsCount: Int? = nil
    var displayTitle: String { let t = (title ?? "").trimmingCharacters(in: .whitespacesAndNewlines); if !t.isEmpty { return t }; let g = (goal ?? "").trimmingCharacters(in: .whitespacesAndNewlines); if !g.isEmpty { let line = g.split(separator: "\n", maxSplits: 1).first.map(String.init) ?? g; return line.count > 48 ? String(line.prefix(48)) + "…" : line }; return id }
    var isActive: Bool { status == "active" || status == "paused" }
}
struct RipplePost: Codable, Identifiable, Hashable {
    var seq: Int64; var rippleId: String; var botId: String?; var authorKind: String; var authorId: String?; var authorAlias: String?; var kind: String?; var body: String; var mentions: [String]?; var hop: Int?; var createdAt: String?
    var id: Int64 { seq }
}
struct RipplesResp: Decodable { var ripples: [Ripple]? }
struct RipplePostsResp: Decodable { var posts: [RipplePost]? }
struct RippleMembersResp: Decodable { var members: [BotTask]? }
struct ModelsResp: Decodable { var models: [String]?; var modelNames: [String: String]? }
struct TextResp: Decodable { var text: String?; var notice: LocalizedNotice? = nil; var accepted: Bool? = nil; var messageId: String? = nil; var clientMsgId: String? = nil; var appliedMode: String?; var queueItemId: Int64?; var deduplicated: Bool? = nil }
struct TaskQueueUpdateResp: Decodable { var task: BotTask }
struct InterruptResp: Decodable { var interrupted: Bool? }
struct OkResp: Decodable { var ok: Bool?; var output: String?; var error: String? }
struct ActiveDesktopTarget: Codable, Equatable { var target: String; var name: String?; var temporary: Bool; var expiresAt: String? }
struct DesktopMachineVirtualScreen: Codable, Identifiable, Hashable { var id: String; var canonicalId: String?; var slot: String?; var name: String?; var powerState: String?; var boundBotIds: [String]?; var screen: ScreenState? }
enum DesktopTargetHelpers {
    static func isVirtualTarget(_ raw: String) -> Bool {
        let lower = raw.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        return lower.hasPrefix("virtual:") || lower.contains(":virtual:")
    }
    static func extractVirtualSlot(_ raw: String) -> String {
        let clean = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        let lower = clean.lowercased()
        if lower.hasPrefix("virtual:") {
            return String(clean.dropFirst("virtual:".count)).trimmingCharacters(in: .whitespacesAndNewlines)
        }
        if let range = lower.range(of: ":virtual:") {
            let suffixStart = clean.index(clean.startIndex, offsetBy: lower.distance(from: lower.startIndex, to: range.upperBound))
            return String(clean[suffixStart...]).trimmingCharacters(in: .whitespacesAndNewlines)
        }
        return ""
    }
    static func stripVirtualTarget(_ raw: String, localFallback: String = "local") -> String {
        let clean = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !clean.isEmpty else { return localFallback }
        let lower = clean.lowercased()
        if lower.hasPrefix("virtual:") || lower.hasPrefix("local:virtual:") {
            return localFallback
        }
        if let range = lower.range(of: ":virtual:") {
            let prefixEnd = clean.index(clean.startIndex, offsetBy: lower.distance(from: lower.startIndex, to: range.lowerBound))
            let base = String(clean[..<prefixEnd]).trimmingCharacters(in: .whitespacesAndNewlines)
            if base.isEmpty || base.lowercased() == "local" { return localFallback }
            return base
        }
        return clean
    }
    static func filterPhysicalTargets(_ targets: [DesktopTarget]) -> [DesktopTarget] {
        targets.filter { $0.virtual != true && !isVirtualTarget($0.id) }
    }
    static func isActiveVirtualPowerState(_ raw: String?) -> Bool {
        let ps = (raw ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        return ps == "running" || ps == "frozen"
    }
    static func filterActiveVirtualScreens(_ items: [DesktopMachineVirtualScreen]?) -> [DesktopMachineVirtualScreen] {
        guard let items, !items.isEmpty else { return [] }
        var out: [DesktopMachineVirtualScreen] = []
        var seen: Set<String> = []
        for item in items {
            guard isActiveVirtualPowerState(item.powerState) else { continue }
            let key = (item.slot ?? item.id).trimmingCharacters(in: .whitespacesAndNewlines)
            guard !key.isEmpty, seen.insert(key).inserted else { continue }
            out.append(item)
        }
        return out
    }
    static func resolveBasePhysicalTarget(_ raw: String, targets: [DesktopTarget], selfHostId: String) -> String {
        let physical = filterPhysicalTargets(targets)
        let localMatch = physical.first(where: { $0.local == true }) ?? targets.first(where: { $0.local == true })
        let cleanSelf = selfHostId.trimmingCharacters(in: .whitespacesAndNewlines)
        let localFallback = localMatch?.id ?? (cleanSelf.isEmpty ? "local" : "host:\(cleanSelf)")
        let stripped = stripVirtualTarget(raw, localFallback: localFallback)
        if stripped.lowercased() == "local" { return localFallback }
        let lower = stripped.lowercased()
        let bare: String = if lower.hasPrefix("host:") {
            String(stripped.dropFirst(5))
        } else if lower.hasPrefix("node:") {
            String(stripped.dropFirst(5))
        } else {
            stripped
        }
        if let exact = physical.first(where: { tr in
            tr.id == stripped ||
            tr.canonicalId == stripped ||
            tr.id == bare ||
            tr.id == "host:\(bare)" ||
            tr.canonicalId == "host:\(bare)" ||
            tr.canonicalId == "node:\(bare)"
        }) {
            return exact.id
        }
        if !cleanSelf.isEmpty && bare == cleanSelf {
            return localFallback
        }
        return stripped
    }
    static func findMachine(for target: String, machines: [DesktopMachine], selfHostId: String) -> DesktopMachine? {
        guard !machines.isEmpty else { return nil }
        let cleanSelf = selfHostId.trimmingCharacters(in: .whitespacesAndNewlines)
        let localFallback = cleanSelf.isEmpty ? "local" : "host:\(cleanSelf)"
        let base = stripVirtualTarget(target, localFallback: localFallback)
        let lower = base.lowercased()
        let bare: String = if lower.hasPrefix("host:") {
            String(base.dropFirst(5))
        } else if lower.hasPrefix("node:") {
            String(base.dropFirst(5))
        } else {
            base
        }
        for m in machines {
            let candidates = [m.primaryTargetId, m.machineId, m.canonicalId, m.hostId, m.nodeId]
                .compactMap { $0?.trimmingCharacters(in: .whitespacesAndNewlines) }
                .filter { !$0.isEmpty }
            if candidates.contains(base) || candidates.contains(bare) || candidates.contains("host:\(bare)") || candidates.contains("node:\(bare)") {
                return m
            }
        }
        if lower == "local" {
            return machines.first
        }
        return nil
    }
}
struct DesktopMachine: Decodable, Identifiable, Hashable {
    var machineId: String; var kind: String?; var hostId: String?; var nodeId: String?; var priority: Int?; var roleState: String?; var name: String?; var os: String?; var arch: String?; var online: Bool?; var powerState: String?; var capabilities: [String]?; var primaryTargetId: String?; var canonicalId: String?
    var selfControl: Bool? = nil
    var boundBotIds: [String]?; var screen: ScreenState?; var virtualScreens: [DesktopMachineVirtualScreen]?
    var id: String { primaryTargetId ?? machineId }; var displayName: String { (name ?? "").isEmpty ? id : name! }
}
struct TargetsResp: Decodable { var clusterActiveHostId: String?; var clientSameHost: Bool?; var machines: [DesktopMachine]?; var targets: [DesktopTarget]?; var activeTarget: ActiveDesktopTarget?; var takeovers: [TakeoverRequest]? }
struct ClusterBotBadge: Decodable, Identifiable, Hashable { var id: String; var name: String?; var avatar: String?; var color: String? }
struct ClusterHostView: Decodable, Identifiable, Hashable {
    var hostId: String; var name: String; var os: String?; var arch: String?
    var version: String? = nil; var commit: String? = nil; var installKind: String? = nil; var minPeerVersion: String? = nil; var updateState: String? = nil; var selfBundleSupported: Bool? = nil; var compatStatus: String? = nil; var compatReason: String? = nil; var requiredVersion: String? = nil
    var priority: Int; var rank: Int; var isSelf: Bool; var roleState: String; var online: Bool; var lastSyncAt: String?; var allowPeerView: Bool?; var allowPeerControl: Bool?
    var allowPeerIntranet: Bool? = nil; var priorityTier: String? = nil; var priorityWeight: Int? = nil; var restrictWorkspaces: Bool? = nil; var permissions: [String]? = nil; var maxPermissionMode: String? = nil
    var activeBots: [ClusterBotBadge]?
    var id: String { hostId }
}
struct ClusterNodeView: Decodable, Identifiable, Hashable {
    var id: String; var name: String?; var os: String?; var arch: String?
    var version: String? = nil; var installKind: String? = nil; var selfUpdateSupported: Bool? = nil; var updateState: String? = nil; var compatStatus: String? = nil; var compatReason: String? = nil; var requiredVersion: String? = nil; var online: Bool; var priorityTier: String? = nil; var priorityWeight: Int? = nil; var activeTaskCount: Int? = nil; var onBattery: Bool? = nil; var rttMs: Int? = nil
    var permissions: [String]?; var workspaces: [NodeWorkspace]?; var restrictWorkspaces: Bool? = nil; var maxPermissionMode: String?; var activeBots: [ClusterBotBadge]?
    var displayName: String { (name ?? "").isEmpty ? id : name! }
}
struct ClusterMobileView: Decodable, Identifiable, Hashable {
    var deviceId: String; var name: String; var platform: String; var connectedHost: String?; var lastSeenAt: String?
    var id: String { deviceId }
}
struct SyncConflictDetail: Decodable, Identifiable, Hashable {
    var conflictId: String; var path: String; var localHost: String?; var remoteHost: String?; var winnerHost: String? = nil; var conflictHost: String? = nil; var conflictPath: String; var status: String; var resolution: String?; var resolvedBy: String? = nil; var createdAt: String; var localPreview: String?; var conflictPreview: String?; var localMissing: Bool? = nil; var conflictMissing: Bool? = nil
    var id: String { conflictId }
}
struct SyncConflictsResp: Decodable { var items: [SyncConflictDetail]? }
struct MeshPeerItem: Decodable, Identifiable, Hashable {
    var id: String; var name: String; var isSelf: Bool; var isClientDevice: Bool? = nil
    var online: Bool; var os: String?; var arch: String?
    var version: String? = nil; var commit: String? = nil; var installKind: String? = nil; var minPeerVersion: String? = nil; var updateState: String? = nil; var selfBundleSupported: Bool? = nil; var compatStatus: String? = nil; var compatReason: String? = nil; var requiredVersion: String? = nil; var scheduleMode: String; var scheduleRank: Int; var priorityTier: String? = nil; var priorityWeight: Int? = nil; var onBattery: Bool? = nil; var activeTaskCount: Int? = nil; var rttMs: Int? = nil; var allowPeerView: Bool? = nil; var allowPeerControl: Bool? = nil; var allowPeerIntranet: Bool? = nil; var desktopTarget: String? = nil; var sourceKind: String? = nil; var canRemove: Bool? = nil; var workspaces: [NodeWorkspace]? = nil; var restrictWorkspaces: Bool? = nil; var harnesses: [String]? = nil; var embeddingModels: [String]? = nil; var embeddingWarm: Bool? = nil; var asrModels: [String]? = nil; var asrWarm: Bool? = nil; var cpuCores: Int? = nil; var memoryGb: Int? = nil; var hasDiscreteGpu: Bool? = nil; var gpuName: String? = nil; var gpuMemoryGb: Int? = nil; var computeScore: Int? = nil; var recommendedModelHost: Bool? = nil; var permissions: [String]? = nil; var maxPermissionMode: String? = nil; var activeBots: [ClusterBotBadge]? = nil
    var isHostDevice: Bool { scheduleMode != "client_only" }
    var canEditWorkspaces: Bool { isHostDevice && (isSelf || online) }
    var fallbackAuthorizedWorkspaces: [NodeAuthorizedWorkspace] { (workspaces ?? []).map(NodeAuthorizedWorkspace.init(from:)) }
    var lastSyncAt: String? = nil
}
struct MeshDeviceScheduleResp: Decodable { var ok: Bool?; var deviceOrder: [String]; var onDemandDevices: [String]; var updatedAt: String? }
struct PairedMeshDevice: Codable, Identifiable, Hashable {
    var id: String
    var peerId: String? = nil
    var name: String? = nil
    var deviceName: String? = nil
    var platform: String? = nil
    var scopes: [String]? = nil
    var createdAt: String? = nil
    var revoked: Bool? = nil
    var connected: Bool? = nil
    var displayName: String {
        let dn = (deviceName ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !dn.isEmpty { return dn }
        let n = (name ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return n.isEmpty ? id : n
    }
}
struct PairedMeshDevicesResp: Decodable { var devices: [PairedMeshDevice]? }
struct PrimaryHostOfflineAlert: Codable, Equatable, Hashable, Identifiable, Sendable {
    var hostId: String
    var hostName: String
    var offlineSince: String
    var alertedAt: String
    var durationSec: Int64? = nil
    var priorityTier: String? = nil
    var id: String { hostId }
}
struct SystemAlertActionTarget: Codable, Equatable, Hashable, Sendable {
    var kind: String = "settings"
    var tab: String = "devices"
    var subTab: String? = nil
    var deepLink: String? = nil
}
struct SystemAlertMeta: Codable, Equatable, Hashable, Sendable {
    var projectId: String? = nil
    var projectName: String? = nil
    var branches: [String]? = nil
    var failures: Int? = nil
    var accountKey: String? = nil
    var harnessId: String? = nil
    var bucketId: String? = nil
    var level: String? = nil
    var remainingPercent: Int? = nil
    var pausedTasks: Int? = nil
    var count: Int? = nil
    var paths: [String]? = nil
    var titles: [String]? = nil
    var fromVersion: String? = nil
    var toVersion: String? = nil
    var reason: String? = nil
}
struct SystemAlert: Codable, Equatable, Hashable, Identifiable, Sendable {
    var id: String
    var code: String
    var severity: String = "warning"
    var title: String? = nil
    var message: String? = nil
    var occurredAt: String? = nil
    var count: Int? = nil
    var fingerprint: String? = nil
    var dismissible: Bool? = nil
    var meta: SystemAlertMeta? = nil
    var actionTarget: SystemAlertActionTarget? = nil
}
struct SystemAlertsResp: Decodable {
    var alerts: [SystemAlert]? = nil
}
struct ClusterStatus: Decodable, Equatable {
    var selfHostId: String; var activeHostId: String; var roleState: String; var recommendedModelHostId: String? = nil; var version: String? = nil; var minPeerVersion: String? = nil; var minNodeVersion: String? = nil; var minClientVersion: String? = nil; var offline: Bool?; var hosts: [ClusterHostView]; var nodes: [ClusterNodeView]; var peers: [MeshPeerItem]? = nil; var deviceOrder: [String]? = nil; var onDemandDevices: [String]? = nil; var deviceOrderUpdatedAt: String? = nil
    var mobileClients: [ClusterMobileView]; var conflicts: [SyncConflictDetail]?; var lastMergeSummary: String?; var lastMergedAt: String?
    var offlinePrimaryHosts: [PrimaryHostOfflineAlert]? = nil
    var mesh: MeshStatus? = nil
}
struct ClusterManifestHost: Codable, Identifiable, Hashable {
    var hostId: String; var name: String?; var os: String?; var arch: String?; var priority: Int?; var url: String?; var addresses: [String]?; var pubKey: String?
    var id: String { hostId }
}
struct ClusterManifest: Codable, Equatable, Hashable { var clusterId: String?; var epoch: Int64?; var prevHash: String?; var rootPubKey: String?; var updatedAt: String?; var hosts: [ClusterManifestHost]?; var revokedHostIds: [String]?; var signature: String? }
struct BotMergeItem: Codable, Identifiable, Hashable {
    var botId: String; var classification: String; var localName: String?; var remoteName: String?; var localDescription: String?; var remoteDescription: String?; var localScheduleCount: Int?; var remoteScheduleCount: Int?; var remoteUpdatedAt: String?; var suggestedRenameId: String?; var defaultStrategy: String?; var strategyOptions: [String]?; var diffFields: [String]?
    var id: String { botId }
    var displayName: String { let r = (remoteName ?? "").trimmingCharacters(in: .whitespacesAndNewlines); if !r.isEmpty { return r }; let l = (localName ?? "").trimmingCharacters(in: .whitespacesAndNewlines); if !l.isEmpty { return l }; return botId }
    var isCollision: Bool { classification == "collision" || !(strategyOptions ?? []).isEmpty }
}
struct ProjectMergeItem: Codable, Identifiable, Hashable {
    var projectId: String; var localProjectId: String?; var remoteProjectId: String?; var classification: String; var localName: String?; var remoteName: String?; var localRootCommit: String?; var remoteRootCommit: String?; var suggestion: String?; var suggestedRenameId: String?; var defaultStrategy: String?; var strategyOptions: [String]?
    var id: String { "\(projectId)|\(localProjectId ?? "")|\(remoteProjectId ?? "")|\(classification)" }
    var resolutionKey: String { if let rid = remoteProjectId?.trimmingCharacters(in: .whitespacesAndNewlines), !rid.isEmpty { return rid }; return projectId }
    var displayName: String { let r = (remoteName ?? "").trimmingCharacters(in: .whitespacesAndNewlines); if !r.isEmpty { return r }; let l = (localName ?? "").trimmingCharacters(in: .whitespacesAndNewlines); if !l.isEmpty { return l }; return projectId }
    var isCollision: Bool { classification == "id_collision_different_repo" || classification == "same_repo_different_id" || !(strategyOptions ?? []).isEmpty }
}
struct JoinMergeSummary: Codable, Equatable, Hashable {
    var botsAddFromRemote: Int; var botsKeepLocalOnly: Int; var botsIdentical: Int; var botsCollision: Int; var projectsAddFromRemote: Int; var projectsKeepLocalOnly: Int; var projectsIdentical: Int; var projectsUpdateFromRemote: Int; var projectsIdCollisionDifferentRepo: Int; var projectsSameRepoDifferentId: Int; var requiresResolution: Bool
    init(botsAddFromRemote: Int = 0, botsKeepLocalOnly: Int = 0, botsIdentical: Int = 0, botsCollision: Int = 0, projectsAddFromRemote: Int = 0, projectsKeepLocalOnly: Int = 0, projectsIdentical: Int = 0, projectsUpdateFromRemote: Int = 0, projectsIdCollisionDifferentRepo: Int = 0, projectsSameRepoDifferentId: Int = 0, requiresResolution: Bool = false) { self.botsAddFromRemote = botsAddFromRemote; self.botsKeepLocalOnly = botsKeepLocalOnly; self.botsIdentical = botsIdentical; self.botsCollision = botsCollision; self.projectsAddFromRemote = projectsAddFromRemote; self.projectsKeepLocalOnly = projectsKeepLocalOnly; self.projectsIdentical = projectsIdentical; self.projectsUpdateFromRemote = projectsUpdateFromRemote; self.projectsIdCollisionDifferentRepo = projectsIdCollisionDifferentRepo; self.projectsSameRepoDifferentId = projectsSameRepoDifferentId; self.requiresResolution = requiresResolution }
    enum CodingKeys: String, CodingKey {
        case botsAddFromRemote, botsKeepLocalOnly, botsIdentical, botsCollision
        case projectsAddFromRemote, projectsKeepLocalOnly, projectsIdentical
        case projectsUpdateFromRemote, projectsIdCollisionDifferentRepo, projectsSameRepoDifferentId
        case requiresResolution
    }
    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self); botsAddFromRemote = (try? c.decodeIfPresent(Int.self, forKey: .botsAddFromRemote)) ?? 0; botsKeepLocalOnly = (try? c.decodeIfPresent(Int.self, forKey: .botsKeepLocalOnly)) ?? 0; botsIdentical = (try? c.decodeIfPresent(Int.self, forKey: .botsIdentical)) ?? 0; botsCollision = (try? c.decodeIfPresent(Int.self, forKey: .botsCollision)) ?? 0; projectsAddFromRemote = (try? c.decodeIfPresent(Int.self, forKey: .projectsAddFromRemote)) ?? 0; projectsKeepLocalOnly = (try? c.decodeIfPresent(Int.self, forKey: .projectsKeepLocalOnly)) ?? 0; projectsIdentical = (try? c.decodeIfPresent(Int.self, forKey: .projectsIdentical)) ?? 0; projectsUpdateFromRemote = (try? c.decodeIfPresent(Int.self, forKey: .projectsUpdateFromRemote)) ?? 0; projectsIdCollisionDifferentRepo = (try? c.decodeIfPresent(Int.self, forKey: .projectsIdCollisionDifferentRepo)) ?? 0
        projectsSameRepoDifferentId = (try? c.decodeIfPresent(Int.self, forKey: .projectsSameRepoDifferentId)) ?? 0; requiresResolution = (try? c.decodeIfPresent(Bool.self, forKey: .requiresResolution)) ?? false
    }
    var totalNew: Int { botsAddFromRemote + projectsAddFromRemote + projectsUpdateFromRemote }; var totalLocalOnly: Int { botsKeepLocalOnly + projectsKeepLocalOnly }; var totalIdentical: Int { botsIdentical + projectsIdentical }; var totalConflicts: Int { botsCollision + projectsIdCollisionDifferentRepo + projectsSameRepoDifferentId }
}
struct JoinMergePlan: Codable, Equatable, Hashable {
    var localHostId: String; var remoteHostId: String?; var generatedAt: String?; var bots: [BotMergeItem]; var projects: [ProjectMergeItem]; var summary: JoinMergeSummary
    enum CodingKeys: String, CodingKey { case localHostId, remoteHostId, generatedAt, bots, projects, summary }
    init(localHostId: String = "", remoteHostId: String? = nil, generatedAt: String? = nil, bots: [BotMergeItem] = [], projects: [ProjectMergeItem] = [], summary: JoinMergeSummary = JoinMergeSummary()) { self.localHostId = localHostId; self.remoteHostId = remoteHostId; self.generatedAt = generatedAt; self.bots = bots; self.projects = projects; self.summary = summary }
    init(from decoder: Decoder) throws { let c = try decoder.container(keyedBy: CodingKeys.self); localHostId = (try? c.decodeIfPresent(String.self, forKey: .localHostId)) ?? ""; remoteHostId = try? c.decodeIfPresent(String.self, forKey: .remoteHostId); generatedAt = try? c.decodeIfPresent(String.self, forKey: .generatedAt); bots = (try? c.decodeIfPresent([BotMergeItem].self, forKey: .bots)) ?? []; projects = (try? c.decodeIfPresent([ProjectMergeItem].self, forKey: .projects)) ?? []; summary = (try? c.decodeIfPresent(JoinMergeSummary.self, forKey: .summary)) ?? JoinMergeSummary() }
}
struct JoinResolutionChoice: Codable, Equatable, Hashable { var strategy: String; var newId: String? }
struct ClusterJoinPreviewRequest: Encodable { var peerUrl: String; var peerToken: String?; var peerId: String?; var peerLabel: String? }
struct ClusterJoinRequest: Encodable { var peerUrl: String; var peerToken: String?; var peerId: String?; var peerLabel: String?; var priority: Int?; var botResolutions: [String: JoinResolutionChoice]?; var projectResolutions: [String: JoinResolutionChoice]? }
struct ClusterJoinPreviewResponse: Decodable {
    var ok: Bool?; var dryRun: Bool?; var remoteHostId: String?
    var remoteVersion: String? = nil; var remoteMinPeerVersion: String? = nil; var compatStatus: String? = nil; var compatReason: String? = nil; var requiredVersion: String? = nil
    var plan: JoinMergePlan; var remoteManifest: ClusterManifest?
}
struct ClusterJoinPeerInfo: Decodable { var id: String?; var label: String?; var url: String?; var priority: Int? }
struct ClusterJoinAppliedResult: Decodable { var changed: Bool?; var added: [String]?; var updated: [String]?; var deleted: [String]?; var skippedBots: [String]? }
struct ClusterSyncSummary: Decodable { var direction: String?; var peerUrl: String?; var portableBots: Int?; var configChanged: Bool?; var filesChecked: Int?; var filesSynced: Int?; var messagesSynced: Int?; var sessionsSynced: Int?; var routineRunsSynced: Int?; var conflicts: [String]?; var completedAt: String? }
struct ClusterJoinResponse: Decodable { var ok: Bool?; var peer: ClusterJoinPeerInfo?; var plan: JoinMergePlan?; var applied: ClusterJoinAppliedResult?; var pull: ClusterSyncSummary?; var push: ClusterSyncSummary?; var manifest: ClusterManifest? }
struct ActiveTargetResp: Decodable { var activeTarget: ActiveDesktopTarget? }
struct Empty: Decodable {}
struct SlashCommandItem: Codable, Hashable, Identifiable {
    var name: String; var description: String?; var argumentHint: String?; var source: String?
    var id: String { "\(source ?? "h"):\(name)" }
}
struct MentionCandidate: Codable, Hashable, Identifiable {
    var kind: String; var value: String; var label: String; var description: String?
    var id: String { "\(kind):\(value)" }
}
struct InboundAttachmentResponse: Codable { var media: MessageMedia; var workspacePath: String?; var deduplicated: Bool? }
struct AttachmentHashCheckResponse: Decodable { var hit: Bool; var attachment: InboundAttachmentResponse? }
struct ChunkedUploadSessionResponse: Decodable { var uploadId: String; var chunkSize: Int?; var receivedBytes: Int? }
struct PendingAttachment: Identifiable {
    var id: String; var name: String; var isImage: Bool; var mimeType: String = "application/octet-stream"
    var media: MessageMedia?; var imageData: Data?
    var uploadData: Data? = nil; var previewImage: PlatformImage? = nil; var uploading = true; var progress: Double? = nil
    var error: String?
    var inFlightUploadTask: Task<InboundAttachmentResponse, Error>? = nil
    var pastedText: String? = nil
    var charCount: Int? = nil
    var lineCount: Int? = nil
    var isPreviewableTextAttachment: Bool {
        if pastedText != nil { return true }
        return PastedTextAttachmentPolicy.isPreviewableTextAttachment(name: name, mimeType: mimeType, isImage: isImage)
    }
    var isMarkdownAttachment: Bool {
        PastedTextAttachmentPolicy.isMarkdownAttachment(name: name, mimeType: mimeType)
    }
}
enum ImageGallerySourceKind: String, Hashable, Sendable {
    case messageMedia
    case markdownInline
    case composerStaged
}
struct ImageGalleryItem: Identifiable, Hashable {
    var id: String
    var sourceKind: ImageGallerySourceKind
    var url: String?
    var thumbURL: String?
    var localData: Data?
    var localPreviewImage: PlatformImage?
    var fileName: String
    var mimeType: String?
    var alt: String?
    var requiresAuth: Bool
    var mediaId: String?
    var messageId: String?
    var canForward: Bool
    static func == (lhs: ImageGalleryItem, rhs: ImageGalleryItem) -> Bool {
        lhs.id == rhs.id && lhs.url == rhs.url && lhs.fileName == rhs.fileName && lhs.canForward == rhs.canForward
    }
    func hash(into hasher: inout Hasher) {
        hasher.combine(id)
        hasher.combine(url)
    }
}
struct ImageGalleryPresentation: Identifiable {
    let id = UUID()
    var items: [ImageGalleryItem]
    var initialIndex: Int
    var onForwardMessage: ((String) -> Void)?
}
enum ImageGalleryBuilder {
    static let minZoomScale: Double = 1.0
    static let maxZoomScale: Double = 5.0

    static func clampZoomScale(_ scale: Double) -> Double {
        guard scale.isFinite else { return minZoomScale }
        return min(maxZoomScale, max(minZoomScale, scale))
    }

    static func clampPanOffset(
        dx: Double,
        dy: Double,
        scale: Double,
        viewportWidth: Double,
        viewportHeight: Double,
        contentWidth: Double,
        contentHeight: Double
    ) -> (dx: Double, dy: Double) {
        let clampedScale = clampZoomScale(scale)
        guard clampedScale > minZoomScale,
              dx.isFinite, dy.isFinite,
              viewportWidth.isFinite, viewportHeight.isFinite,
              contentWidth.isFinite, contentHeight.isFinite else {
            return (0, 0)
        }
        let maxX = max(0, (contentWidth * clampedScale - viewportWidth) / 2.0)
        let maxY = max(0, (contentHeight * clampedScale - viewportHeight) / 2.0)
        return (
            min(maxX, max(-maxX, dx)),
            min(maxY, max(-maxY, dy))
        )
    }

    static func clampedIndex(_ index: Int, count: Int) -> Int {
        guard count > 0 else { return 0 }
        return min(max(0, index), count - 1)
    }

    static func isSafeMarkdownImageURL(_ raw: String) -> Bool {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return false }
        let lower = trimmed.lowercased()
        if lower.hasPrefix("http://") || lower.hasPrefix("https://") { return true }
        if trimmed.hasPrefix("/api/media/") && !trimmed.contains("..") { return true }
        return false
    }
    static func deriveFileName(url: String?, name: String?, fallback: String) -> String {
        if let name {
            let trimmed = name.trimmingCharacters(in: .whitespacesAndNewlines)
            if !trimmed.isEmpty { return trimmed }
        }
        if let url {
            let stripped = url.split(separator: "?", maxSplits: 1).first.map(String.init) ?? url
            let noHash = stripped.split(separator: "#", maxSplits: 1).first.map(String.init) ?? stripped
            let last = (noHash as NSString).lastPathComponent
            if !last.isEmpty && last != "media" {
                let decoded = last.removingPercentEncoding ?? last
                if !decoded.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { return decoded }
            }
        }
        return fallback
    }
    static func extractMarkdownImages(from text: String) -> [(url: String, alt: String)] {
        guard !text.isEmpty else { return [] }
        let bytes = Array(text.utf8)
        let n = bytes.count
        // Fast bail-out if "![" (0x21 0x5B) never appears anywhere in the buffer.
        var hasMarker = false
        if n >= 2 {
            var p = 0
            while p + 1 < n {
                if bytes[p] == 0x21 && bytes[p + 1] == 0x5B { hasMarker = true; break }
                p += 1
            }
        }
        guard hasMarker else { return [] }

        var out: [(url: String, alt: String)] = []
        var inFence = false
        var fenceByte: UInt8 = 0x60 // '`'
        var fenceLen = 0
        var lineStart = 0

        while lineStart < n {
            var lineEnd = lineStart
            while lineEnd < n && bytes[lineEnd] != 0x0A && bytes[lineEnd] != 0x0D {
                lineEnd += 1
            }
            var contentStart = lineStart
            while contentStart < lineEnd && (bytes[contentStart] == 0x20 || bytes[contentStart] == 0x09) {
                contentStart += 1
            }
            if !inFence {
                if contentStart < lineEnd {
                    let b = bytes[contentStart]
                    if b == 0x60 || b == 0x7E { // '`' or '~'
                        var count = 0
                        while contentStart + count < lineEnd && bytes[contentStart + count] == b { count += 1 }
                        if count >= 3 {
                            inFence = true
                            fenceByte = b
                            fenceLen = count
                            lineStart = lineEnd
                            if lineStart < n && bytes[lineStart] == 0x0D { lineStart += 1 }
                            if lineStart < n && bytes[lineStart] == 0x0A { lineStart += 1 }
                            continue
                        }
                    }
                }
            } else {
                var count = 0
                while contentStart + count < lineEnd && bytes[contentStart + count] == fenceByte { count += 1 }
                if count >= fenceLen {
                    var rest = contentStart + count
                    while rest < lineEnd && (bytes[rest] == 0x20 || bytes[rest] == 0x09) { rest += 1 }
                    if rest == lineEnd {
                        inFence = false
                    }
                }
                lineStart = lineEnd
                if lineStart < n && bytes[lineStart] == 0x0D { lineStart += 1 }
                if lineStart < n && bytes[lineStart] == 0x0A { lineStart += 1 }
                continue
            }

            // Fast path: scan line bytes for "![" before doing any inline parsing or String allocation.
            var lineHasMarker = false
            var scan = contentStart
            while scan + 1 < lineEnd {
                if bytes[scan] == 0x21 && bytes[scan + 1] == 0x5B { lineHasMarker = true; break }
                scan += 1
            }
            if lineHasMarker {
                // Record max closing tick length per run only if unclosed backtick scans could happen.
                var i = contentStart
                var unmatchedTickLengths = Set<Int>()
                while i < lineEnd {
                    let ch = bytes[i]
                    if ch == 0x60 { // '`'
                        var ticks = 0
                        while i + ticks < lineEnd && bytes[i + ticks] == 0x60 { ticks += 1 }
                        if unmatchedTickLengths.contains(ticks) {
                            i += ticks
                            continue
                        }
                        var k = i + ticks
                        var foundEnd = -1
                        while k + ticks <= lineEnd {
                            if bytes[k] == 0x60 {
                                var run = 0
                                while k + run < lineEnd && bytes[k + run] == 0x60 { run += 1 }
                                if run == ticks {
                                    foundEnd = k + ticks
                                    break
                                }
                                k += run
                            } else {
                                k += 1
                            }
                        }
                        if foundEnd != -1 {
                            i = foundEnd
                        } else {
                            unmatchedTickLengths.insert(ticks)
                            i += ticks
                        }
                        continue
                    }
                    if ch == 0x21, i + 1 < lineEnd, bytes[i + 1] == 0x5B { // "!["
                        var closeB = -1
                        var k = i + 2
                        while k < lineEnd {
                            if bytes[k] == 0x5D { closeB = k; break } // ']'
                            k += 1
                        }
                        if closeB != -1, closeB + 1 < lineEnd, bytes[closeB + 1] == 0x28 { // '('
                            var depth = 0
                            var closeP = -1
                            var pIdx = closeB + 1
                            while pIdx < lineEnd {
                                if bytes[pIdx] == 0x5C && pIdx + 1 < lineEnd { pIdx += 2; continue } // '\\'
                                if bytes[pIdx] == 0x28 { depth += 1 }
                                else if bytes[pIdx] == 0x29 { // ')'
                                    depth -= 1
                                    if depth == 0 { closeP = pIdx; break }
                                }
                                pIdx += 1
                            }
                            if closeP != -1 {
                                let alt = String(decoding: bytes[(i + 2)..<closeB], as: UTF8.self)
                                    .trimmingCharacters(in: .whitespacesAndNewlines)
                                var rawTarget = String(decoding: bytes[(closeB + 2)..<closeP], as: UTF8.self)
                                    .trimmingCharacters(in: .whitespacesAndNewlines)
                                if let spaceRange = rawTarget.range(of: " \"") ?? rawTarget.range(of: " '") {
                                    rawTarget = String(rawTarget[..<spaceRange.lowerBound]).trimmingCharacters(in: .whitespacesAndNewlines)
                                }
                                if rawTarget.hasPrefix("<") && rawTarget.hasSuffix(">") && rawTarget.count >= 2 {
                                    rawTarget = String(rawTarget.dropFirst().dropLast()).trimmingCharacters(in: .whitespacesAndNewlines)
                                }
                                if isSafeMarkdownImageURL(rawTarget) {
                                    out.append((url: rawTarget, alt: alt))
                                }
                                i = closeP + 1
                                continue
                            }
                        }
                    }
                    i += 1
                }
            }

            lineStart = lineEnd
            if lineStart < n && bytes[lineStart] == 0x0D { lineStart += 1 }
            if lineStart < n && bytes[lineStart] == 0x0A { lineStart += 1 }
        }
        return out
    }
    static func item(from media: MessageMedia, messageId: String? = nil, canForward: Bool = false, index: Int = 0, fallbackName: String) -> ImageGalleryItem {
        let cleanURL = media.url.trimmingCharacters(in: .whitespacesAndNewlines)
        let keyPart = media.id.isEmpty ? "\(index)" : media.id
        let itemID = messageId.map { "media:\($0):\(keyPart)" } ?? "media:\(keyPart)"
        let requiresAuth = cleanURL.hasPrefix("/")
        return ImageGalleryItem(
            id: itemID,
            sourceKind: .messageMedia,
            url: cleanURL,
            thumbURL: requiresAuth ? media.thumbURL(480) : nil,
            localData: nil,
            localPreviewImage: nil,
            fileName: deriveFileName(url: cleanURL, name: media.name, fallback: fallbackName),
            mimeType: media.mimeType,
            alt: media.alt ?? media.name,
            requiresAuth: requiresAuth,
            mediaId: media.id.isEmpty ? nil : media.id,
            messageId: messageId,
            canForward: canForward && messageId != nil
        )
    }
    static func build(messages: [ChatMessage], allowForward: Bool, fallbackName: String) -> [ImageGalleryItem] {
        var out: [ImageGalleryItem] = []
        for msg in messages {
            let canForward = allowForward && msg.isForwardable
            if let mediaList = msg.media, !mediaList.isEmpty {
                for (idx, m) in mediaList.enumerated() where m.isImage && !m.url.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                    out.append(item(from: m, messageId: msg.id, canForward: canForward, index: idx, fallbackName: fallbackName))
                }
            }
            let body = msg.body
            if body.contains("![") {
                let mdImgs = extractMarkdownImages(from: body)
                for (idx, img) in mdImgs.enumerated() {
                    let requiresAuth = img.url.hasPrefix("/")
                    out.append(ImageGalleryItem(
                        id: "md:\(msg.id):\(idx)",
                        sourceKind: .markdownInline,
                        url: img.url,
                        thumbURL: requiresAuth ? "\(img.url)\(img.url.contains("?") ? "&" : "?")thumb=480" : nil,
                        localData: nil,
                        localPreviewImage: nil,
                        fileName: deriveFileName(url: img.url, name: nil, fallback: img.alt.isEmpty ? fallbackName : img.alt),
                        mimeType: nil,
                        alt: img.alt.isEmpty ? nil : img.alt,
                        requiresAuth: requiresAuth,
                        mediaId: nil,
                        messageId: msg.id,
                        canForward: canForward
                    ))
                }
            }
        }
        return out
    }
    static func build(pendingAttachments: [PendingAttachment], fallbackName: String) -> [ImageGalleryItem] {
        var out: [ImageGalleryItem] = []
        for att in pendingAttachments {
            let isImg = att.isImage || (att.media?.isImage == true)
            guard isImg else { continue }
            let url = att.media?.url.trimmingCharacters(in: .whitespacesAndNewlines)
            let data = att.uploadData ?? att.imageData
            guard data != nil || att.previewImage != nil || (url != nil && !(url?.isEmpty ?? true)) else { continue }
            out.append(ImageGalleryItem(
                id: "staged:\(att.id)",
                sourceKind: .composerStaged,
                url: (url?.isEmpty == false) ? url : nil,
                thumbURL: nil,
                localData: data,
                localPreviewImage: att.previewImage,
                fileName: deriveFileName(url: url, name: att.name, fallback: fallbackName),
                mimeType: att.mimeType,
                alt: att.name,
                requiresAuth: url?.hasPrefix("/") ?? false,
                mediaId: att.media?.id,
                messageId: nil,
                canForward: false
            ))
        }
        return out
    }
    static func index(in items: [ImageGalleryItem], for media: MessageMedia, messageId: String? = nil) -> Int? {
        if let messageId, !media.id.isEmpty,
           let idx = items.firstIndex(where: { $0.messageId == messageId && $0.mediaId == media.id }) {
            return idx
        }
        if !media.id.isEmpty,
           let idx = items.firstIndex(where: { $0.mediaId == media.id }) {
            return idx
        }
        if let messageId, !media.url.isEmpty,
           let idx = items.firstIndex(where: { $0.messageId == messageId && $0.url == media.url }) {
            return idx
        }
        if !media.url.isEmpty,
           let idx = items.firstIndex(where: { $0.url == media.url }) {
            return idx
        }
        return nil
    }
    static func index(in items: [ImageGalleryItem], forURL url: String, messageId: String? = nil) -> Int? {
        if let messageId,
           let idx = items.firstIndex(where: { $0.messageId == messageId && $0.url == url }) {
            return idx
        }
        return items.firstIndex(where: { $0.url == url })
    }
}
enum ImageGalleryCachePolicy {
    static let defaultWindowRadius = 1
    static let defaultMaxRawCacheBytes = 48 * 1024 * 1024

    static func retainedItemIDs(items: [ImageGalleryItem], currentIndex: Int, radius: Int = defaultWindowRadius) -> Set<String> {
        guard !items.isEmpty else { return [] }
        let clamped = ImageGalleryBuilder.clampedIndex(currentIndex, count: items.count)
        let r = max(0, radius)
        let lower = max(0, clamped - r)
        let upper = min(items.count - 1, clamped + r)
        var keep = Set<String>()
        keep.reserveCapacity(upper - lower + 1)
        for i in lower...upper {
            keep.insert(items[i].id)
        }
        return keep
    }

    static func evictLoadStates<T>(_ states: inout [String: T], items: [ImageGalleryItem], currentIndex: Int, radius: Int = defaultWindowRadius) {
        let keep = retainedItemIDs(items: items, currentIndex: currentIndex, radius: radius)
        states = states.filter { keep.contains($0.key) }
    }

    static func evictRawDataCache(
        _ cache: inout [String: Data],
        items: [ImageGalleryItem],
        currentIndex: Int,
        radius: Int = defaultWindowRadius,
        maxBytes: Int = defaultMaxRawCacheBytes
    ) {
        guard !items.isEmpty else {
            cache.removeAll()
            return
        }
        let clamped = ImageGalleryBuilder.clampedIndex(currentIndex, count: items.count)
        let keep = retainedItemIDs(items: items, currentIndex: clamped, radius: radius)
        cache = cache.filter { keep.contains($0.key) }
        guard maxBytes >= 0 else { return }
        var totalBytes = cache.values.reduce(0) { $0 + $1.count }
        if totalBytes <= maxBytes { return }

        // Evict farthest non-current entries first so the active image stays ready when possible.
        let currentID = items[clamped].id
        var distanceByID: [String: Int] = [:]
        for (idx, item) in items.enumerated() where cache[item.id] != nil && item.id != currentID {
            distanceByID[item.id] = abs(idx - clamped)
        }
        let candidates = distanceByID.sorted { lhs, rhs in
            if lhs.value != rhs.value { return lhs.value > rhs.value }
            return lhs.key < rhs.key
        }
        for (id, _) in candidates where totalBytes > maxBytes {
            if let removed = cache.removeValue(forKey: id) {
                totalBytes -= removed.count
            }
        }
    }
}
struct CommandsResp: Decodable { var commands: [SlashCommandItem]? }
struct MentionsResp: Decodable { var items: [MentionCandidate]? }
struct DesktopPermissionItem: Decodable, Identifiable, Hashable { var id: String; var name: String; var description: String; var status: String; var canPrompt: Bool?; var canOpenSettings: Bool?; var needsRestart: Bool? }
struct DesktopPermissionsResp: Decodable { var target: String?; var platform: String?; var items: [DesktopPermissionItem]?; var needsRestart: Bool?; var translocated: Bool?; var bundlePath: String? }
struct DesktopPermissionRequestResp: Decodable { var ok: Bool?; var prompted: Bool?; var openedSettings: Bool?; var reset: Bool?; var needsRestart: Bool?; var item: DesktopPermissionItem?; var items: [DesktopPermissionItem]? }
private let sharedAnyDecoderLock = NSLock(); private let sharedAnyDecoder = JSONDecoder()
private let sharedAnyEncoderLock = NSLock(); private let sharedAnyEncoder = JSONEncoder()
private func decodeSharedJSON<T: Decodable>(_ type: T.Type, from data: Data) -> T? {
    sharedAnyDecoderLock.lock(); defer { sharedAnyDecoderLock.unlock() }
    return try? sharedAnyDecoder.decode(type, from: data)
}
private func encodeSharedJSON<T: Encodable>(_ value: T) -> Data? {
    sharedAnyEncoderLock.lock(); defer { sharedAnyEncoderLock.unlock() }
    return try? sharedAnyEncoder.encode(value)
}
func decodeAny<T: Decodable>(_ obj: Any, as: T.Type = T.self) -> T? {
    guard JSONSerialization.isValidJSONObject(obj),
          let data = try? JSONSerialization.data(withJSONObject: obj) else { return nil }
    return decodeSharedJSON(T.self, from: data)
}
struct WorkspaceFileEntry: Decodable, Identifiable, Hashable {
    var name: String; var path: String; var isDir: Bool; var isSymlink: Bool?; var isShared: Bool?; var size: Int64; var modTime: String; var mimeType: String?
    var id: String { path }
}
struct WorkspaceListResult: Decodable { var botId: String; var path: String; var parent: String; var entries: [WorkspaceFileEntry]; var truncated: Bool? }
struct WorkspaceFileContent: Decodable { var botId: String; var path: String; var name: String; var size: Int64; var modTime: String; var mimeType: String; var kind: String; var language: String?; var content: String?; var truncated: Bool? }
struct XlsxSheet: Decodable, Hashable, Sendable { var name: String; var rows: [[String]]; var totalRows: Int; var totalCols: Int; var truncated: Bool? }
struct XlsxWorkbook: Decodable, Hashable, Sendable { var sheets: [XlsxSheet]; var sheetCount: Int; var truncated: Bool? }
struct PinnedArtifact: Codable, Identifiable, Hashable, Sendable {
    var botId: String
    var path: String
    var title: String?
    var mimeType: String?
    var pinnedBy: String?
    var pinnedAt: String?
    var updatedAt: String
    var deleted: Bool?
    var originHost: String?
    var fileModTime: String?
    var fileSize: Int64?
    var missing: Bool?
    var id: String { "\(botId)|\(path)" }
    var displayTitle: String {
        let t = (title ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !t.isEmpty { return t }
        return (path as NSString).lastPathComponent
    }
}
struct PinnedArtifactsResp: Decodable, Sendable { var botId: String; var artifacts: [PinnedArtifact] }
struct WorkspaceFileTicketResp: Decodable { var ticket: String; var path: String; var expiresIn: Int }
enum StageKind: String, Codable, Hashable {
    case new
    case files
    case file
    case desktop
    case desktopGrid = "desktop_grid"
    case task
    case ripple
    case terminal
    case browser
    case artifact
    case mcpApp = "mcp-app"
    init(rawOrUnknown raw: String?) { let clean = (raw ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased(); self = StageKind(rawValue: clean) ?? .artifact }
}
struct StageRef: Codable, Hashable, Identifiable {
    var id: String?; var kind: String; var title: String?; var subtitle: String?; var path: String?; var url: String?; var resourceUri: String?; var target: String?; var taskId: String?; var rippleId: String?; var terminalId: String?; var closable: Bool?; var createdAt: String?
    var resolvedId: String { if let id, !id.isEmpty { return id }; if let path, !path.isEmpty { return "\(kind):\(path)" }; if let target, !target.isEmpty { return "\(kind):\(target)" }; if let taskId, !taskId.isEmpty { return "\(kind):\(taskId)" }; if let rippleId, !rippleId.isEmpty { return "\(kind):\(rippleId)" }; if let terminalId, !terminalId.isEmpty { return "\(kind):\(terminalId)" }; return kind }
    var resolvedKind: StageKind { if kind == "files", let path, !path.isEmpty { return .file }; return StageKind(rawOrUnknown: kind) }
}
struct StageTab: Identifiable, Hashable {
    var id: String; var kind: StageKind; var rawKind: String; var title: String; var subtitle: String?; var botId: String?; var path: String?; var url: String?; var resourceUri: String?; var target: String?; var taskId: String?; var rippleId: String?; var terminalId: String?
    var closable: Bool = true
    var isMediaFile: Bool { kind == .file && (url?.trimmingCharacters(in: .whitespacesAndNewlines).hasPrefix("/api/media/") ?? false) }
}
struct StageOpenEvent: Decodable, Equatable { var id: String?; var kind: String; var title: String?; var subtitle: String?; var botId: String?; var path: String?; var url: String?; var resourceUri: String?; var target: String?; var taskId: String?; var rippleId: String?; var terminalId: String?; var closable: Bool?; var autoOpen: Bool?; var createdAt: String? }
struct TerminalSession: Codable, Hashable, Identifiable { var id: String; var botId: String; var taskId: String?; var title: String; var target: String; var targetName: String?; var cwd: String; var shell: String; var status: String; var disconnectReason: String? = nil; var exitCode: Int?; var cols: Int; var rows: Int; var createdAt: String; var lastActivityAt: String }
struct TerminalTarget: Codable, Hashable, Identifiable { var id: String; var name: String; var local: Bool?; var hostId: String?; var os: String?; var arch: String?; var online: Bool; var kind: String? }
struct TerminalTargetsResponse: Decodable { var targets: [TerminalTarget]? }
struct TerminalSessionEnvelope: Decodable { var terminal: TerminalSession }
struct TerminalListResponse: Decodable { var terminals: [TerminalSession]? }
struct HandbackTerminalResponse: Decodable { var terminalId: String; var botId: String; var taskId: String?; var lineCount: Int; var truncated: Bool?; var wokeBot: Bool }
struct PendingChatInsert: Equatable { var seq: Int; var text: String; var botId: String? = nil }
struct UpdateConfig: Codable, Equatable {
    var autoCheck: Bool; var autoApply: Bool? = nil; var autoFollowPeers: Bool? = nil
    var interval: String; var channel: String; var proxy: String?
    var effectiveAutoApply: Bool { autoApply ?? true }
    var effectiveAutoFollowPeers: Bool { autoFollowPeers ?? true }
}
struct UpdateCompatInfo: Codable, Equatable { var minClientVersion: String?; var minHubVersion: String?; var hardGate: Bool? }
struct UpdateReleaseInfo: Codable, Equatable {
    var version: String; var tag: String; var name: String?; var url: String; var notes: String?; var publishedAt: String?; var prerelease: Bool?
    var build: Int64? = nil; var minClientVersion: String? = nil; var compat: UpdateCompatInfo? = nil; var rolloutPercent: Int? = nil; var yanked: Bool? = nil
}
struct UpdateDrainStatus: Codable, Equatable {
    var activeTurns: Int; var queuedTurns: Int; var activeTasks: Int; var pendingInputs: Int; var startedAt: String?; var idleSeconds: Int?
    var total: Int { activeTurns + queuedTurns + activeTasks }
}
struct UpdateStatus: Codable, Equatable {
    var currentVersion: String; var state: String; var hasUpdate: Bool; var latest: UpdateReleaseInfo?; var checkedAt: String?; var error: String?; var errorCode: String?; var config: UpdateConfig; var selfUpdateSupported: Bool?; var selfUpdateReason: String?; var installKind: String?; var targetVersion: String?
    var sourcePeer: String? = nil
    var localSource: Bool?; var progress: Int?; var drain: UpdateDrainStatus?
    var rolledBackFrom: String? = nil; var rollbackReason: String? = nil
    var approvalId: String? = nil; var approvalBotId: String? = nil; var approvalTaskId: String? = nil
    var hostId: String? = nil; var hostName: String? = nil; var applyMode: String? = nil
    var isApplying: Bool { state == "downloading" || state == "verifying" || state == "waiting_idle" || state == "draining" || state == "restarting" }
    var activeJobCount: Int { drain?.total ?? 0 }
    func formattedPhaseText(translate: (String, [String: Any]) -> String) -> String {
        let ver = (targetVersion ?? latest?.version ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let verLabel = ver.isEmpty ? "Pebble" : ver
        switch state {
        case "downloading":
            return translate("updateBarDownloading", ["version": verLabel, "pct": progress ?? 0])
        case "verifying":
            return translate("updateBarVerifying", ["version": verLabel])
        case "draining":
            let active = activeJobCount
            return active > 0
                ? translate("updateBarDrainingCount", ["count": active])
                : translate("updateBarDrainingZero", [:])
        case "waiting_idle":
            let active = activeJobCount
            return active > 0
                ? translate("updateBarDrainingCount", ["count": active])
                : translate("updateBarWaitingIdle", ["version": verLabel])
        case "restarting":
            return translate("updateBarRestarting", ["version": verLabel])
        default:
            return translate("updateBarWaitingIdle", ["version": verLabel])
        }
    }
}
struct CacheWindowProfile: Codable, Identifiable, Hashable {
    var profileKey: String; var harness: String; var provider: String?; var model: String; var status: String?; var lowerBoundSec: Int?; var upperBoundSec: Int?; var estimatedTtlSec: Int?; var confidence: Double?; var sampleCount: Int?; var lastProbedAt: String?; var lastObservedAt: String?; var updatedAt: String?
    var id: String { profileKey }; var effectiveStatus: String { let s = (status ?? "").trimmingCharacters(in: .whitespacesAndNewlines); return s.isEmpty ? "unknown" : s }
    var displayTarget: String { let prov = (provider ?? "").trimmingCharacters(in: .whitespacesAndNewlines); return prov.isEmpty ? model : "\(prov) / \(model)" }
}
struct CacheProbeJob: Codable, Identifiable, Hashable {
    var profileKey: String; var harness: String; var provider: String?; var model: String; var phase: String?; var step: Int?; var lowerBoundSec: Int?; var upperBoundSec: Int?; var startedAt: String?; var message: String?; var error: String?
    var id: String { profileKey }; var effectivePhase: String { let p = (phase ?? "").trimmingCharacters(in: .whitespacesAndNewlines); return p.isEmpty ? "smoke" : p }; var isTerminal: Bool { let p = effectivePhase; return p == "done" || p == "error" || p == "cancelled" }
    var displayTarget: String { let prov = (provider ?? "").trimmingCharacters(in: .whitespacesAndNewlines); return prov.isEmpty ? model : "\(prov) / \(model)" }
}
struct CacheWindowsResponse: Decodable { var profiles: [CacheWindowProfile]?; var activeProbes: [CacheProbeJob]? }
struct CacheProbeCancelResp: Decodable { var cancelled: Bool? }
struct CacheProfileDeleteResp: Decodable { var deleted: Bool? }
struct ProjectRelay: Codable, Hashable {
    var mode: String?; var url: String?; var refNamespace: String?; var credEnvVar: String?
    var effectiveMode: String { let m = (mode ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased(); return m == "external" ? "external" : "hub_mirror" }
    var effectiveRefNamespace: String { let ns = (refNamespace ?? "").trimmingCharacters(in: .whitespacesAndNewlines); return ns.isEmpty ? "refs/nodes" : ns }
}
struct ProjectUpstream: Codable, Hashable {
    var url: String; var mirrorFetch: Bool?; var intervalSec: Int?; var credEnvVar: String?
    var shouldMirrorFetch: Bool { !url.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && (mirrorFetch ?? true) }
    var effectiveIntervalSec: Int { guard let v = intervalSec, v > 0 else { return 300 }; return v }
}
struct ProjectSyncPolicy: Codable, Hashable {
    var autoPush: Bool?; var autoFetch: Bool?; var intervalSec: Int?; var shadowWip: Bool?; var autoFastForward: String?
    var isAutoPush: Bool { autoPush ?? true }; var isAutoFetch: Bool { autoFetch ?? true }; var isShadowWip: Bool { shadowWip ?? false }
    var effectiveIntervalSec: Int { guard let v = intervalSec, v > 0 else { return 60 }; return v }
    var effectiveAutoFastForward: String { switch (autoFastForward ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased() { case "off": return "off"; case "non_current": return "non_current"; case "clean_current": return "clean_current"; default: return "clean_current" } }
}
struct ProjectConfig: Codable, Hashable, Identifiable {
    var id: String; var name: String?; var description: String?; var defaultBranch: String?; var rootCommit: String?; var canonicalOrigin: String?; var relay: ProjectRelay?; var upstream: ProjectUpstream?; var sync: ProjectSyncPolicy?; var createdAt: String?; var updatedAt: String?
    var displayName: String { let trimmed = (name ?? "").trimmingCharacters(in: .whitespacesAndNewlines); return trimmed.isEmpty ? id : trimmed }
    var effectiveRelay: ProjectRelay { relay ?? ProjectRelay(mode: "hub_mirror", url: nil, refNamespace: "refs/nodes", credEnvVar: nil) }
    var effectiveSync: ProjectSyncPolicy { sync ?? ProjectSyncPolicy(autoPush: true, autoFetch: true, intervalSec: 60, shadowWip: false, autoFastForward: "clean_current") }; var hasUpstream: Bool { !(upstream?.url ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }
}
struct ProjectMount: Codable, Hashable, Identifiable {
    var nodeId: String; var nodeName: String?; var online: Bool?; var workspaceId: String?; var path: String; var currentBranch: String?; var dirty: Bool?; var syncEnabled: Bool?; var lastSyncAt: String?; var lastError: String?
    var id: String { "\(nodeId)|\(workspaceId ?? "")|\(path)" }; var displayNodeName: String { let trimmed = (nodeName ?? "").trimmingCharacters(in: .whitespacesAndNewlines); return trimmed.isEmpty ? nodeId : trimmed }; var isOnline: Bool { online ?? false }; var isSyncEnabled: Bool { syncEnabled ?? true }
}
struct ProjectBranchRef: Codable, Hashable, Identifiable {
    var name: String; var fullRef: String; var sha: String; var shortSha: String; var author: String?; var subject: String?; var committedAt: String?
    var id: String { fullRef }
    var displayShortSha: String { if !shortSha.isEmpty { return shortSha }; return String(sha.prefix(7)) }
}
struct ProjectNodeMirrorState: Codable, Hashable, Identifiable {
    var nodeId: String; var branches: [ProjectBranchRef]?; var tags: [ProjectBranchRef]?; var wipRefs: [ProjectBranchRef]?; var updatedAt: String?
    var id: String { nodeId }
}
struct ProjectUpstreamMirrorState: Codable, Hashable { var url: String?; var defaultBranch: String?; var branches: [ProjectBranchRef]?; var tags: [ProjectBranchRef]?; var updatedAt: String? }
struct ProjectNodeStatus: Codable, Hashable, Identifiable {
    var nodeId: String; var fullRef: String; var sha: String; var shortSha: String; var ahead: Int; var behind: Int; var status: String; var committedAt: String?
    var id: String { "\(nodeId)|\(fullRef)" }
    var displayShortSha: String { if !shortSha.isEmpty { return shortSha }; return String(sha.prefix(7)) }
}
struct ProjectBranchComparison: Codable, Hashable, Identifiable {
    var branch: String; var baselineRef: String; var baselineName: String; var baselineSha: String; var diverged: Bool; var nodes: [ProjectNodeStatus]?
    var id: String { branch }
}
struct ProjectStatus: Codable, Hashable, Identifiable {
    var projectId: String; var exists: Bool; var defaultBranch: String?; var rootCommit: String?; var updatedAt: String?; var upstream: ProjectUpstreamMirrorState?; var nodes: [ProjectNodeMirrorState]?; var comparisons: [ProjectBranchComparison]?
    var id: String { projectId }
    var hasDivergedBranches: Bool { (comparisons ?? []).contains(where: { $0.diverged }) }
    var inspectableRefs: [(ref: String, label: String)] { var out: [(String, String)] = []; var seen = Set<String>(); func add(_ ref: String, _ label: String) { let trimmed = ref.trimmingCharacters(in: .whitespacesAndNewlines); guard !trimmed.isEmpty, seen.insert(trimmed).inserted else { return }; out.append((trimmed, label)) }; if let up = upstream { for b in up.branches ?? [] { add(b.fullRef, "upstream/\(b.name)") }; for t in up.tags ?? [] { add(t.fullRef, "upstream/tag/\(t.name)") } }; for n in nodes ?? [] { for b in n.branches ?? [] { add(b.fullRef, "\(n.nodeId)/\(b.name)") }; for w in n.wipRefs ?? [] { add(w.fullRef, "\(n.nodeId)/wip/\(w.name)") }; for t in n.tags ?? [] { add(t.fullRef, "\(n.nodeId)/tag/\(t.name)") } }; return out }
}
struct ProjectItem: Codable, Hashable, Identifiable {
    var config: ProjectConfig; var mounts: [ProjectMount]?; var mirror: ProjectStatus?
    var id: String { config.id }; var mountList: [ProjectMount] { mounts ?? [] }
    var lastSyncAt: String? { var bestDate: Date?; var bestRaw: String?; let candidates = mountList.compactMap(\.lastSyncAt) + [mirror?.updatedAt, mirror?.upstream?.updatedAt].compactMap { $0 }; for raw in candidates where !raw.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { if let d = parseISO(raw) { if bestDate == nil || d > bestDate! { bestDate = d; bestRaw = raw } } else if bestRaw == nil { bestRaw = raw } }; return bestRaw }
    func overallStatus(mirrorOverride: ProjectStatus? = nil) -> String { let st = mirrorOverride ?? mirror; if mountList.contains(where: { !($0.lastError ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }) { return "error" }; let comps = st?.comparisons ?? []; if comps.contains(where: { $0.diverged }) { return "diverged" }; let nodeStatuses = comps.flatMap { $0.nodes ?? [] }.map(\.status); if nodeStatuses.contains("diverged") { return "diverged" }; if nodeStatuses.contains("ahead") { return "ahead" }; if nodeStatuses.contains("behind") { return "behind" }; if !mountList.isEmpty && mountList.allSatisfy({ !$0.isOnline }) { return "offline" }; if !comps.isEmpty || !(st?.nodes ?? []).isEmpty || !(st?.upstream?.branches ?? []).isEmpty { return "synced" }; return mountList.isEmpty ? "offline" : "synced" }
}
struct ProjectsListResponse: Decodable { var projects: [ProjectItem]? }
struct ProjectInitialMount: Codable, Hashable { var nodeId: String; var workspaceId: String?; var path: String }
struct ProjectCreateRequest: Encodable { var id: String; var name: String?; var description: String?; var defaultBranch: String?; var relay: ProjectRelay?; var upstream: ProjectUpstream?; var sync: ProjectSyncPolicy?; var initialMount: ProjectInitialMount? }
struct ProjectUpdateRequest: Encodable { var name: String?; var description: String?; var defaultBranch: String?; var relay: ProjectRelay?; var upstream: ProjectUpstream?; var sync: ProjectSyncPolicy? }
struct ProjectAttachRequest: Encodable { var nodeId: String; var workspaceId: String?; var path: String; var syncEnabled: Bool?; var autoFastForward: String?; var shadowWip: Bool? }
struct ProjectCheckoutRequest: Encodable { var nodeId: String; var targetDir: String; var workspaceName: String?; var fromRef: String?; var branch: String?; var allowUpstream: Bool?; var registerWorkspace: Bool? }
struct ProjectSyncRequest: Encodable {
    var nodeIds: [String]?; var direction: String?; var fetchUpstream: Bool?; var autoFastForward: String?
    init(nodeIds: [String]? = nil, direction: String? = "both", fetchUpstream: Bool? = true, autoFastForward: String? = nil) { self.nodeIds = nodeIds; self.direction = direction; self.fetchUpstream = fetchUpstream; self.autoFastForward = autoFastForward }
}
struct ProjectUpstreamFetchResult: Codable, Hashable { var projectId: String?; var upstreamUrl: String?; var defaultBranch: String?; var rootCommit: String?; var branchCount: Int?; var tagCount: Int?; var changed: Bool?; var updatedAt: String? }
struct ProjectFastForwardAction: Codable, Hashable { var branch: String; var fromSha: String; var toSha: String; var source: String }
struct ProjectPushResult: Codable, Hashable { var pushed: Bool?; var deferred: Bool?; var busyOp: String?; var refsDigest: String?; var pushedRefs: [String]?; var wipRef: String?; var wipSkippedSensitive: Int?; var rootCommit: String? }
struct ProjectFetchResult: Codable, Hashable { var fetched: Bool?; var deferred: Bool?; var busyOp: String?; var updatedRefs: [String]?; var fastForwarded: [ProjectFastForwardAction]?; var skippedFf: [String]? }
struct ProjectNodeSyncResult: Codable, Hashable, Identifiable {
    var nodeId: String; var ok: Bool; var push: ProjectPushResult?; var fetch: ProjectFetchResult?; var error: String?; var code: String?
    var id: String { nodeId }
}
struct ProjectSyncResponse: Codable, Hashable { var projectId: String?; var upstream: ProjectUpstreamFetchResult?; var nodes: [ProjectNodeSyncResult]? }
struct ProjectCheckoutResult: Codable, Hashable { var targetDir: String?; var clonedFrom: String?; var originUrl: String?; var relayUrl: String?; var currentBranch: String?; var headSha: String?; var rootCommit: String?; var workspaceId: String? }
struct ProjectLogEntry: Codable, Hashable, Identifiable {
    var sha: String; var shortSha: String; var author: String; var email: String?; var date: String; var subject: String; var id: String { sha }
    var displayShortSha: String { if !shortSha.isEmpty { return shortSha }; return String(sha.prefix(7)) }
}
struct ProjectLogResponse: Codable, Hashable { var projectId: String?; var ref: String?; var commits: [ProjectLogEntry]? }
struct ProjectDiffFile: Codable, Hashable, Identifiable {
    var path: String; var status: String?; var additions: Int?; var deletions: Int?
    var id: String { path }
}
struct ProjectDiffResult: Codable, Hashable { var projectId: String?; var fromRef: String?; var toRef: String?; var files: [ProjectDiffFile]?; var patch: String?; var truncated: Bool? }
func slugifyProjectID(_ raw: String) -> String {
    func buildSlug(_ buf: UnsafeBufferPointer<UInt8>) -> String {
        var lo = 0
        var hi = buf.count
        while lo < hi {
            let b = buf[lo]
            if b == 0x20 || b == 0x09 || b == 0x0A || b == 0x0D || b == 0x0B || b == 0x0C { lo &+= 1 } else { break }
        }
        while hi > lo {
            let b = buf[hi &- 1]
            if b == 0x20 || b == 0x09 || b == 0x0A || b == 0x0D || b == 0x0B || b == 0x0C { hi &-= 1 } else { break }
        }
        guard lo < hi else { return "" }
        // Strip leading path/URL prefix after last '/' (or ':' if no usable '/' before end)
        var lastSlash = -1
        var lastColon = -1
        var i = hi &- 1
        while i >= lo {
            let b = buf[i]
            if b == 0x2F && lastSlash < 0 { lastSlash = i }
            else if b == 0x3A && lastColon < 0 { lastColon = i }
            if lastSlash >= 0 && (lastSlash + 1 < hi || lastColon >= 0) { break }
            i &-= 1
        }
        if lastSlash >= 0 && lastSlash + 1 < hi {
            lo = lastSlash + 1
        } else if lastColon >= 0 && lastColon + 1 < hi {
            lo = lastColon + 1
        }
        // Strip trailing ".git" case-insensitively
        if hi - lo >= 4,
           buf[hi - 4] == 0x2E,
           (buf[hi - 3] | 0x20) == 0x67,
           (buf[hi - 2] | 0x20) == 0x69,
           (buf[hi - 1] | 0x20) == 0x74 {
            hi -= 4
        }
        var out: [UInt8] = []
        out.reserveCapacity(min(64, hi - lo))
        var prevDash = false
        var p = lo
        while p < hi {
            let b = buf[p]
            if b >= 0x41 && b <= 0x5A {
                out.append(b &+ 32); prevDash = false
            } else if (b >= 0x61 && b <= 0x7A) || (b >= 0x30 && b <= 0x39) {
                out.append(b); prevDash = false
            } else {
                // Skip non-ASCII UTF-8 continuation bytes so one multi-byte char emits at most one '-'
                if (b & 0xC0) != 0x80 && !out.isEmpty && !prevDash {
                    out.append(0x2D); prevDash = true
                }
            }
            if out.count >= 64 { break }
            p &+= 1
        }
        var sLo = 0
        var sHi = out.count
        while sLo < sHi && (out[sLo] == 0x2D || out[sLo] == 0x5F || out[sLo] == 0x2E) { sLo &+= 1 }
        while sHi > sLo && (out[sHi &- 1] == 0x2D || out[sHi &- 1] == 0x5F || out[sHi &- 1] == 0x2E) { sHi &-= 1 }
        guard sLo < sHi else { return "" }
        return String(decoding: out[sLo..<sHi], as: UTF8.self)
    }
    if let fast = raw.utf8.withContiguousStorageIfAvailable(buildSlug) {
        return fast
    }
    return Array(raw.utf8).withUnsafeBufferPointer(buildSlug)
}
struct VaultSecretPayload: Codable, Hashable {
    var password: String? = nil; var env: [String: String]? = nil; var privateKey: String? = nil; var passphrase: String? = nil; var totpSecret: String? = nil; var customFields: [String: String]? = nil; var note: String? = nil
    var passkeyPrivateKey: String? = nil; var recoveryCodes: [String]? = nil; var otpType: String? = nil; var otpCounter: UInt64? = nil; var otpAlgorithm: String? = nil; var otpDigits: Int? = nil; var otpPeriod: Int? = nil
}
struct VaultItemSummary: Codable, Identifiable, Hashable, Sendable {
    var id: String; var kind: String; var subkind: String?; var title: String; var subtitle: String?; var url: String?; var hosts: [String]?; var username: String?; var envKeys: [String]?; var customFieldKeys: [String]? = nil; var sshPublicKey: String?; var sshFingerprint: String?; var sshAlgorithm: String?; var sshHost: String?; var sshPort: Int?; var targetNodeId: String?; var tags: [String]?; var autoApprove: Bool; var allowedBots: [String]?; var hasTotp: Bool; var hasNote: Bool
    var passkeyRpId: String? = nil; var passkeyRpName: String? = nil; var passkeyCredentialId: String? = nil; var passkeyUserHandle: String? = nil; var passkeyUserDisplayName: String? = nil; var passkeyAlgorithm: Int? = nil; var passkeySignCount: UInt32? = nil; var passkeyTransports: [String]? = nil; var passkeyBackupEligible: Bool? = nil; var passkeyBackupState: Bool? = nil
    var otpType: String? = nil; var otpCounter: UInt64? = nil; var hasRecoveryCodes: Bool? = nil; var externalSource: String? = nil
    var keyId: String?; var pqProtected: Bool?; var originHost: String?; var originPeerId: String?; var lastUsedAt: String?; var lastUsedBy: String?; var usageCount: Int?; var createdAt: String?; var updatedAt: String?
}
struct VaultRevealedItem: Codable, Hashable {
    var item: VaultItemSummary
    var secret: VaultSecretPayload
    var totpCode: String?
    var totpNextCode: String? = nil
    var totpRemainingSec: Int?
    var otpType: String? = nil

    var normalizedOtpType: String {
        let raw = (otpType ?? secret.otpType ?? item.otpType ?? "totp")
            .trimmingCharacters(in: .whitespacesAndNewlines)
            .lowercased()
        return raw.isEmpty ? "totp" : raw
    }

    var isHotp: Bool { normalizedOtpType == "hotp" }

    var isTimeBasedOtp: Bool {
        (item.hasTotp || !(totpCode ?? "").isEmpty) && !isHotp
    }

    var resolvedOtpPeriod: Int { max(1, secret.otpPeriod ?? 30) }

    var resolvedOtpCounter: UInt64 { max(item.otpCounter ?? 0, secret.otpCounter ?? 0) }

    func applyingOTPResult(_ result: VaultOTPResult, advancedCounter: Bool) -> VaultRevealedItem {
        var updated = self
        let rawType = (result.otpType ?? otpType ?? secret.otpType ?? item.otpType ?? "totp")
            .trimmingCharacters(in: .whitespacesAndNewlines)
            .lowercased()
        let resolvedType = rawType.isEmpty ? "totp" : rawType
        updated.otpType = resolvedType
        updated.item.otpType = resolvedType
        updated.secret.otpType = resolvedType
        if resolvedType == "hotp" && advancedCounter {
            if let nextCode = result.nextCode, !nextCode.isEmpty {
                updated.totpCode = nextCode
                updated.totpNextCode = nil
                let nextCounter = (result.counter ?? resolvedOtpCounter) &+ 1
                updated.item.otpCounter = nextCounter
                updated.secret.otpCounter = nextCounter
            } else {
                updated.totpCode = result.code
                updated.totpNextCode = result.nextCode
                let nextCounter = result.counter ?? (resolvedOtpCounter &+ 1)
                updated.item.otpCounter = nextCounter
                updated.secret.otpCounter = nextCounter
            }
            updated.totpRemainingSec = nil
        } else {
            updated.totpCode = result.code
            updated.totpNextCode = result.nextCode
            updated.totpRemainingSec = result.remainingSec
            if let period = result.period, period > 0 {
                updated.secret.otpPeriod = period
            }
            if resolvedType == "hotp", let counter = result.counter {
                updated.item.otpCounter = counter
                updated.secret.otpCounter = counter
            }
        }
        return updated
    }
}
struct VaultOTPRequest: Encodable, Hashable, Sendable {
    var itemId: String? = nil
    var url: String? = nil
    var domain: String? = nil
    var username: String? = nil
    var advanceCounter: Bool? = nil
}
struct VaultOTPResult: Codable, Hashable, Sendable {
    var itemId: String? = nil
    var title: String? = nil
    var otpType: String? = nil
    var code: String
    var nextCode: String? = nil
    var remainingSec: Int? = nil
    var period: Int? = nil
    var counter: UInt64? = nil
    var recoveryCodesCount: Int? = nil
}
struct VaultOTPCountdownAnchor: Equatable, Hashable, Sendable {
    var initialRemainingSec: Int
    var period: Int
    var fetchedAtSeconds: TimeInterval
    var retryAfterSeconds: TimeInterval? = nil

    init(
        initialRemainingSec: Int,
        period: Int = 30,
        fetchedAtSeconds: TimeInterval,
        retryAfterSeconds: TimeInterval? = nil
    ) {
        self.initialRemainingSec = max(0, initialRemainingSec)
        self.period = max(1, period)
        self.fetchedAtSeconds = fetchedAtSeconds
        self.retryAfterSeconds = retryAfterSeconds
    }

    func remainingSeconds(at nowSeconds: TimeInterval) -> Int {
        if nowSeconds < fetchedAtSeconds {
            return 0
        }
        let elapsed = Int(floor(nowSeconds - fetchedAtSeconds))
        return max(0, initialRemainingSec - elapsed)
    }

    func progress(at nowSeconds: TimeInterval) -> Double {
        let rem = remainingSeconds(at: nowSeconds)
        return min(1.0, max(0.0, Double(rem) / Double(max(1, period))))
    }

    func needsRefresh(at nowSeconds: TimeInterval) -> Bool {
        guard remainingSeconds(at: nowSeconds) <= 0 else { return false }
        if let retryAfterSeconds, nowSeconds < retryAfterSeconds {
            return false
        }
        return true
    }
}
struct VaultAuditEntry: Codable, Identifiable, Hashable { var id: Int64; var itemId: String; var itemTitle: String; var actorKind: String; var actorId: String; var callerCwd: String?; var action: String; var createdAt: String }
struct VaultStatus: Codable, Hashable { var unlocked: Bool; var suite: String; var activeKeyId: String; var keyCount: Int; var kemPublicFingerprint: String; var totalItems: Int; var systemKeyCount: Int; var sshKeyCount: Int; var websiteLoginCount: Int; var passkeyCount: Int? = nil; var personalInfoCount: Int? = nil; var externalAgentEnabled: Bool; var externalAgentTokenPath: String?; var sshAgentSockEnabled: Bool; var sshAgentSockPath: String?; var pendingConflictCount: Int? = nil; var recentAudit: [VaultAuditEntry]? }
struct VaultConflictVersionView: Codable, Hashable, Sendable {
    var revision: String
    var originHost: String? = nil
    var originPeerId: String? = nil
    var updatedAt: String
    var deletedAt: String? = nil
    var isDeleted: Bool? = nil
    var isLocalOrigin: Bool? = nil
    var summary: VaultItemSummary
}
struct VaultSyncConflict: Codable, Hashable, Identifiable, Sendable {
    var id: String { conflictId }
    var conflictId: String
    var itemId: String
    var kind: String
    var subkind: String? = nil
    var title: String
    var baseRevision: String? = nil
    var detectedAt: String
    var localVersion: VaultConflictVersionView
    var remoteVersion: VaultConflictVersionView
    var conflictFields: [String]? = nil
    var fieldDiffs: [VaultFieldDiff]? = nil
}
struct VaultConflictsListResponse: Decodable {
    var conflicts: [VaultSyncConflict]?
    var pendingConflictCount: Int?
}
struct VaultGetConflictResponse: Decodable {
    var conflict: VaultSyncConflict
}
struct VaultResolveConflictRequest: Encodable {
    var strategy: String
    var keepRevision: String? = nil
    var fieldSelections: [String: String]? = nil
    var copyTitle: String? = nil
}
struct VaultResolveConflictResult: Decodable {
    var conflictId: String
    var itemId: String
    var strategy: String
    var resolvedItem: VaultItemSummary?
    var deleted: Bool?
    var copyItem: VaultItemSummary?
    var mergedFields: [String]?
}
struct VaultResolveConflictResponse: Decodable {
    var ok: Bool?
    var result: VaultResolveConflictResult
    var pendingConflictCount: Int?
}
struct VaultConfigPatch: Encodable { var externalAgentEnabled: Bool?; var sshAgentSockEnabled: Bool? }
struct VaultInstallAgentResult: Codable, Hashable { var skillPath: String; var tokenPath: String; var mcpCommand: String; var mcpConfigJson: String }
struct VaultUpsertInput: Encodable {
    var kind: String; var subkind: String? = nil; var title: String; var url: String? = nil; var hosts: [String]? = nil; var username: String? = nil; var password: String? = nil; var env: [String: String]? = nil; var generateSsh: Bool? = nil; var privateKey: String? = nil; var passphrase: String? = nil; var sshHost: String? = nil; var sshPort: Int? = nil; var totpSecret: String? = nil; var otpType: String? = nil; var otpCounter: UInt64? = nil; var otpAlgorithm: String? = nil; var otpDigits: Int? = nil; var otpPeriod: Int? = nil; var recoveryCodes: [String]? = nil
    var generatePasskey: Bool? = nil; var passkeyRpId: String? = nil; var passkeyRpName: String? = nil; var passkeyCredentialId: String? = nil; var passkeyUserHandle: String? = nil; var passkeyUserDisplayName: String? = nil; var passkeyAlgorithm: Int? = nil; var passkeySignCount: UInt32? = nil; var passkeyTransports: [String]? = nil; var passkeyBackupEligible: Bool? = nil; var passkeyBackupState: Bool? = nil; var passkeyPrivateKey: String? = nil; var externalSource: String? = nil
    var customFields: [String: String]? = nil; var note: String? = nil; var targetNodeId: String? = nil; var tags: [String]? = nil; var autoApprove: Bool? = nil; var allowedBots: [String]? = nil
    var checkDuplicate: Bool? = nil; var dedupMode: String? = nil; var dedupTargetId: String? = nil
}
struct VaultImportRequest: Encodable { var format: String? = nil; var source: String? = nil; var content: String; var filename: String? = nil; var passphrase: String? = nil; var keyPassphrase: String? = nil; var title: String? = nil; var targetNodeId: String? = nil; var dotEnvMode: String? = nil; var selectedKeys: [String]? = nil; var onConflict: String? = nil; var autoApprove: Bool? = nil; var dryRun: Bool? = nil }
struct VaultImportPreviewItem: Codable, Hashable { var title: String; var kind: String; var subkind: String? = nil; var subtitle: String? = nil; var envKeys: [String]? = nil; var conflict: Bool; var existingId: String? = nil; var matchStatus: String? = nil; var conflictReason: String? = nil; var mergedFields: [String]? = nil }
struct VaultImportResult: Codable, Hashable { var detectedFormat: String; var dryRun: Bool; var total: Int; var added: Int; var updated: Int; var skipped: Int; var conflicts: Int; var identical: Int? = nil; var enriched: Int? = nil; var availableKeys: [String]? = nil; var preview: [VaultImportPreviewItem]? = nil }
struct VaultBrowserProfile: Codable, Hashable, Identifiable { var browser: String; var profileId: String; var displayName: String; var hasLoginData: Bool; var id: String { "\(browser):\(profileId)" } }
struct VaultBrowserAvailability: Codable, Hashable, Identifiable { var browser: String; var displayName: String; var installed: Bool; var profiles: [VaultBrowserProfile]; var keychainHint: String? = nil; var id: String { browser } }
struct VaultLocalBrowsersStatus: Codable, Hashable { var supported: Bool; var os: String; var browsers: [VaultBrowserAvailability] }
struct VaultBrowserImportRequest: Encodable { var browser: String; var profileId: String? = nil; var onConflict: String? = nil; var autoApprove: Bool? = nil; var dryRun: Bool? = nil }
struct VaultBrowserImportResult: Codable, Hashable {
    var detectedFormat: String; var dryRun: Bool; var total: Int; var added: Int; var updated: Int; var skipped: Int; var conflicts: Int; var identical: Int? = nil; var enriched: Int? = nil; var availableKeys: [String]? = nil; var preview: [VaultImportPreviewItem]? = nil
    var browser: String; var profileId: String; var profileName: String; var scannedRows: Int; var decryptedRows: Int; var skippedEmpty: Int; var decryptFailed: Int; var appBoundSkipped: Int
    var asImportResult: VaultImportResult {
        VaultImportResult(detectedFormat: detectedFormat, dryRun: dryRun, total: total, added: added, updated: updated, skipped: skipped, conflicts: conflicts, identical: identical, enriched: enriched, availableKeys: availableKeys, preview: preview)
    }
}
struct VaultExportRequest: Encodable { var format: String; var mode: String? = nil; var passphrase: String? = nil; var itemIds: [String]? = nil }
struct VaultExportResult: Codable, Hashable { var filename: String; var mimeType: String; var format: String; var mode: String?; var count: Int; var content: String }
struct VaultItemsListResponse: Decodable {
    var items: [VaultItemSummary]?
    var protectedItemIds: [String: String]?
    var boundRefCounts: [String: Int]?
}
struct VaultItemUpsertResponse: Decodable {
    var ok: Bool?
    var reused: Bool? = nil
    var dedupMode: String? = nil
    var item: VaultItemSummary
}
struct VaultSystemConfigRef: Codable, Hashable, Sendable {
    var slot: String
    var labelKey: String? = nil
    var itemId: String? = nil
    var fromId: String? = nil
    var toId: String? = nil
}
struct VaultBotRef: Codable, Hashable, Sendable {
    var botId: String
    var botName: String? = nil
    var itemId: String? = nil
    var fromId: String? = nil
    var toId: String? = nil
}
struct VaultRoutineRef: Codable, Hashable, Sendable {
    var botId: String
    var botName: String? = nil
    var routineId: String
    var routineName: String? = nil
    var itemId: String? = nil
    var fromId: String? = nil
    var toId: String? = nil
}
struct VaultCustomHarnessRef: Codable, Hashable, Sendable {
    var harnessId: String
    var label: String? = nil
    var itemId: String? = nil
    var fromId: String? = nil
    var toId: String? = nil
}
struct VaultRefMigrationSummary: Codable, Hashable, Sendable {
    var totalRefs: Int = 0
    var systemConfigs: [VaultSystemConfigRef]? = nil
    var bots: [VaultBotRef]? = nil
    var routines: [VaultRoutineRef]? = nil
    var customHarnesses: [VaultCustomHarnessRef]? = nil
    var trashedBots: Int? = nil
    var pendingSecrets: Int? = nil
    var intraVaultRefs: Int? = nil
}
struct VaultFieldDiff: Codable, Hashable, Identifiable, Sendable {
    var id: String { field }
    var field: String
    var sensitive: Bool = false
    var conflict: Bool = false
    var valuesByItemId: [String: String]? = nil
    var mergedPreview: String? = nil
    var defaultSource: String? = nil
}
struct VaultDedupGroup: Codable, Hashable, Identifiable, Sendable {
    var id: String { groupId }
    var groupId: String
    var kind: String
    var subkind: String? = nil
    var matchKeyDigest: String
    var matchReason: String
    var severity: String
    var subStatus: String
    var tier: String
    var recommendedWinnerId: String
    var protectedItemIds: [String]? = nil
    var systemManagedSlot: String? = nil
    var items: [VaultItemSummary]
    var conflictFields: [String]? = nil
    var enrichableFields: [String]? = nil
    var fieldDiffs: [VaultFieldDiff]? = nil
    var refUsageByItemId: [String: Int]? = nil
    var refMigrations: VaultRefMigrationSummary? = nil
}
struct VaultDedupIgnorePayload: Codable, Hashable, Identifiable, Sendable {
    var id: String { "\(itemIdMin):\(itemIdMax)" }
    var schemaVersion: Int? = nil
    var itemIdMin: String
    var itemIdMax: String
    var kind: String? = nil
    var matchKeyDigest: String? = nil
    var createdAt: String? = nil
}
struct VaultDedupScanSummary: Codable, Hashable, Sendable {
    var totalScanned: Int = 0
    var totalGroups: Int = 0
    var safeGroups: Int = 0
    var conflictGroups: Int = 0
    var ignoredCount: Int = 0
    var reducibleItems: Int = 0
}
struct VaultDedupScanRequest: Encodable, Sendable {
    var kind: String? = nil
    var includeIgnored: Bool? = nil
}
struct VaultDedupScanResponse: Codable, Hashable, Sendable {
    var summary: VaultDedupScanSummary
    var safeGroups: [VaultDedupGroup]? = nil
    var conflictGroups: [VaultDedupGroup]? = nil
    var groups: [VaultDedupGroup]? = nil
    var ignoredPairs: [VaultDedupIgnorePayload]? = nil
}
struct VaultDedupMergePlanInput: Encodable, Sendable {
    var itemIds: [String]? = nil
    var winnerId: String? = nil
    var keepId: String? = nil
    var mergeIds: [String]? = nil
    var fieldSelections: [String: String]? = nil
    var fieldChoices: [String: String]? = nil
    var titleOverride: String? = nil
    var noteOverride: String? = nil
}
struct VaultDedupPreviewRequest: Encodable, Sendable {
    var mode: String? = nil
    var groupIds: [String]? = nil
    var plans: [VaultDedupMergePlanInput]? = nil
    var itemIds: [String]? = nil
    var winnerId: String? = nil
    var keepId: String? = nil
    var mergeIds: [String]? = nil
    var fieldSelections: [String: String]? = nil
    var fieldChoices: [String: String]? = nil
    var titleOverride: String? = nil
    var noteOverride: String? = nil
    var revealSecrets: Bool? = nil
    var confirmSystemManagedSameSlot: Bool? = nil
}
struct VaultMergeWarning: Codable, Hashable, Identifiable, Sendable {
    var id: String { code }
    var code: String
    var message: String
    var itemIds: [String]? = nil
}
struct VaultMergePlanPreview: Codable, Hashable, Sendable {
    var groupId: String? = nil
    var kind: String
    var subkind: String? = nil
    var winnerId: String
    var loserIds: [String]? = nil
    var hasUnresolvedConflict: Bool = false
    var unresolvedFields: [String]? = nil
    var fieldDiffs: [VaultFieldDiff]? = nil
    var resultSummary: VaultItemSummary
    var refMigrations: VaultRefMigrationSummary? = nil
    var systemManagedSlot: String? = nil
}
struct VaultDedupPreviewResponse: Codable, Hashable, Sendable {
    var groups: [VaultMergePlanPreview]? = nil
    var totalMergedGroups: Int = 0
    var totalRemovedItems: Int = 0
    var refMigrations: VaultRefMigrationSummary? = nil
    var warnings: [VaultMergeWarning]? = nil
}
struct VaultDedupMergeRequest: Encodable, Sendable {
    var mode: String? = nil
    var groupIds: [String]? = nil
    var plans: [VaultDedupMergePlanInput]? = nil
    var itemIds: [String]? = nil
    var winnerId: String? = nil
    var keepId: String? = nil
    var mergeIds: [String]? = nil
    var fieldSelections: [String: String]? = nil
    var fieldChoices: [String: String]? = nil
    var titleOverride: String? = nil
    var noteOverride: String? = nil
    var confirmSystemManagedSameSlot: Bool? = nil
}
struct VaultDedupMergeResponse: Codable, Hashable, Sendable {
    var ok: Bool? = nil
    var mergedGroups: Int = 0
    var eliminatedItems: Int = 0
    var removedItemIds: [String]? = nil
    var replacedMap: [String: String]? = nil
    var winners: [VaultItemSummary]? = nil
    var skippedGroups: [String]? = nil
    var internalRefsUpdated: [String]? = nil
    var refMigrations: VaultRefMigrationSummary? = nil
    var sshConfigSynced: Bool? = nil
    var sshConfigSyncAvailable: Bool? = nil
}
struct VaultDedupIgnoreRequest: Encodable, Sendable {
    var itemIds: [String]
    var matchKeyDigest: String? = nil
}
struct VaultDedupIgnoreResponse: Decodable, Sendable {
    var ok: Bool? = nil
    var ignoredPairs: Int? = nil
    var ignores: [VaultDedupIgnorePayload]? = nil
}
struct VaultDedupUnignoreRequest: Encodable, Sendable {
    var itemIdA: String
    var itemIdB: String
}
struct VaultDedupUnignoreResponse: Decodable, Sendable {
    var ok: Bool? = nil
    var removed: Int? = nil
}
struct VaultPreWriteCandidate: Codable, Hashable, Sendable {
    var existing: VaultItemSummary
    var matchStatus: String
    var matchReason: String
    var matchKeyDigest: String? = nil
    var conflictFields: [String]? = nil
    var enrichableFields: [String]? = nil
    var fieldDiffs: [VaultFieldDiff]? = nil
}
struct VaultPreWriteCheckResult: Codable, Hashable, Sendable {
    var hasDuplicate: Bool = false
    var matchStatus: String? = nil
    var recommendedAction: String? = nil
    var candidates: [VaultPreWriteCandidate]? = nil
}
struct VaultDuplicateDetectedPayload: Codable, Equatable, Hashable, Sendable {
    var code: String? = nil
    var error: String? = nil
    var matchStatus: String
    var recommendedAction: String
    var candidates: [VaultPreWriteCandidate]
}
struct IntranetSettingsSnapshot: Codable, Equatable, Hashable { var allowPeerAccess: Bool }
struct IntranetServiceItem: Codable, Identifiable, Equatable, Hashable { var id: String; var target: String; var deviceName: String; var isSelf: Bool? = nil; var port: Int; var title: String? = nil; var process: String? = nil; var scheme: String? = nil; var url: String? = nil }
struct IntranetForwardView: Codable, Identifiable, Equatable, Hashable { var id: String; var name: String? = nil; var target: String; var deviceName: String? = nil; var remotePort: Int; var localPort: Int; var enabled: Bool; var status: String; var code: String? = nil; var error: String? = nil; var localUrl: String? = nil; var activeConns: Int? = nil }
struct IntranetBrowserSession: Codable, Equatable, Hashable { var id: String; var target: String; var deviceName: String? = nil; var remotePort: Int; var localPort: Int; var url: String }
struct IntranetSuggestedPort: Codable, Equatable, Hashable { var port: Int; var title: String? = nil; var process: String? = nil; var scheme: String? = nil }
struct IntranetServicesResponse: Decodable, Equatable { var selfHostId: String? = nil; var selfDeviceName: String? = nil; var allowPeerAccess: Bool? = nil; var hiddenPorts: [Int]? = nil; var services: [IntranetServiceItem]? = nil; var forwards: [IntranetForwardView]? = nil }
struct IntranetCreateSessionResponse: Decodable, Equatable { var session: IntranetBrowserSession; var target: String; var deviceName: String? = nil; var isSelf: Bool? = nil; var reachable: Bool; var code: String? = nil; var suggestedPorts: [IntranetSuggestedPort]? = nil }
struct IntranetForwardMutationResponse: Decodable, Equatable { var forward: IntranetForwardView? = nil; var forwards: [IntranetForwardView]? = nil }
struct IntranetDeleteForwardResponse: Decodable, Equatable { var deleted: Bool? = nil; var forwards: [IntranetForwardView]? = nil }
struct IntranetHiddenPortsResponse: Decodable, Equatable { var ok: Bool? = nil; var hiddenPorts: [Int]? = nil }
struct ParsedLoopbackLink: Equatable, Hashable { var port: Int; var path: String; var url: String }
@inline(__always)
private func isLoopbackASCIIWhitespace(_ b: UInt8) -> Bool {
    b == 0x20 || (b >= 0x09 && b <= 0x0D)
}

@inline(__always)
private func isLoopbackSafeURLByte(_ b: UInt8) -> Bool {
    // Printable ASCII excluding characters that URL(string:)/URLComponents reject or re-encode.
    guard b > 0x20 && b < 0x7F else { return false }
    switch b {
    case 0x22 /* " */, 0x25 /* % */, 0x3C /* < */, 0x3E /* > */,
         0x5C /* \ */, 0x5E /* ^ */, 0x60 /* ` */,
         0x7B /* { */, 0x7C /* | */, 0x7D /* } */:
        return false
    default:
        return true
    }
}

private func parseLoopbackHttpLinkSlow(_ rawHref: String) -> ParsedLoopbackLink? {
    let trimmed = rawHref.trimmingCharacters(in: .whitespacesAndNewlines)
    guard !trimmed.isEmpty,
          let url = URL(string: trimmed),
          let comps = URLComponents(url: url, resolvingAgainstBaseURL: false) else { return nil }
    let scheme = (comps.scheme ?? "").lowercased(); guard scheme == "http" || scheme == "https" else { return nil }; let host = (comps.host ?? "").lowercased(); guard host == "localhost" || host == "127.0.0.1" || host == "::1" else { return nil }; guard let port = comps.port, (1...65535).contains(port) else { return nil }; var path = comps.percentEncodedPath.isEmpty ? "/" : comps.percentEncodedPath; if !path.hasPrefix("/") { path = "/" + path }; if let q = comps.percentEncodedQuery, !q.isEmpty { path += "?" + q }
    if let f = comps.percentEncodedFragment, !f.isEmpty { path += "#" + f }
    let httpPrefix = "http" + "://"; return ParsedLoopbackLink(port: port, path: path, url: "\(httpPrefix)localhost:\(port)\(path)")
}

func parseLoopbackHttpLink(_ rawHref: String) -> ParsedLoopbackLink? {
    let u = rawHref.utf8
    var start = u.startIndex
    var end = u.endIndex
    while start < end && isLoopbackASCIIWhitespace(u[start]) {
        start = u.index(after: start)
    }
    while end > start {
        let prev = u.index(before: end)
        if isLoopbackASCIIWhitespace(u[prev]) {
            end = prev
        } else {
            break
        }
    }
    guard start < end else { return nil }
    if u[start] >= 0x80 || u[u.index(before: end)] >= 0x80 {
        return parseLoopbackHttpLinkSlow(rawHref)
    }

    // Match "http://" or "https://" case-insensitively.
    @inline(__always)
    func lower(_ b: UInt8) -> UInt8 { (b >= 0x41 && b <= 0x5A) ? (b &+ 0x20) : b }

    var idx = start
    guard idx < end && lower(u[idx]) == 0x68 /* h */ else { return nil }; idx = u.index(after: idx)
    guard idx < end && lower(u[idx]) == 0x74 /* t */ else { return nil }; idx = u.index(after: idx)
    guard idx < end && lower(u[idx]) == 0x74 /* t */ else { return nil }; idx = u.index(after: idx)
    guard idx < end && lower(u[idx]) == 0x70 /* p */ else { return nil }; idx = u.index(after: idx)
    if idx < end && lower(u[idx]) == 0x73 /* s */ { idx = u.index(after: idx) }
    guard idx < end && u[idx] == 0x3A /* : */ else { return nil }; idx = u.index(after: idx)
    guard idx < end && u[idx] == 0x2F /* / */ else { return nil }; idx = u.index(after: idx)
    guard idx < end && u[idx] == 0x2F /* / */ else { return nil }; idx = u.index(after: idx)

    let hostStart = idx
    var hostMatched = false
    if hostStart < end {
        let b0 = lower(u[hostStart])
        if b0 == 0x6C /* l */ {
            // "localhost" (9 bytes)
            let target: (UInt8, UInt8, UInt8, UInt8, UInt8, UInt8, UInt8, UInt8, UInt8) = (0x6C, 0x6F, 0x63, 0x61, 0x6C, 0x68, 0x6F, 0x73, 0x74)
            var p = hostStart
            if p < end && lower(u[p]) == target.0 { p = u.index(after: p)
            if p < end && lower(u[p]) == target.1 { p = u.index(after: p)
            if p < end && lower(u[p]) == target.2 { p = u.index(after: p)
            if p < end && lower(u[p]) == target.3 { p = u.index(after: p)
            if p < end && lower(u[p]) == target.4 { p = u.index(after: p)
            if p < end && lower(u[p]) == target.5 { p = u.index(after: p)
            if p < end && lower(u[p]) == target.6 { p = u.index(after: p)
            if p < end && lower(u[p]) == target.7 { p = u.index(after: p)
            if p < end && lower(u[p]) == target.8 { p = u.index(after: p); idx = p; hostMatched = true } } } } } } } } }
        } else if b0 == 0x31 /* 1 */ {
            // "127.0.0.1" (9 bytes)
            var p = hostStart
            if p < end && u[p] == 0x31 { p = u.index(after: p)
            if p < end && u[p] == 0x32 { p = u.index(after: p)
            if p < end && u[p] == 0x37 { p = u.index(after: p)
            if p < end && u[p] == 0x2E { p = u.index(after: p)
            if p < end && u[p] == 0x30 { p = u.index(after: p)
            if p < end && u[p] == 0x2E { p = u.index(after: p)
            if p < end && u[p] == 0x30 { p = u.index(after: p)
            if p < end && u[p] == 0x2E { p = u.index(after: p)
            if p < end && u[p] == 0x31 { p = u.index(after: p); idx = p; hostMatched = true } } } } } } } } }
        } else if b0 == 0x5B /* [ */ {
            // "[::1]" (5 bytes)
            var p = hostStart
            if p < end && u[p] == 0x5B { p = u.index(after: p)
            if p < end && u[p] == 0x3A { p = u.index(after: p)
            if p < end && u[p] == 0x3A { p = u.index(after: p)
            if p < end && u[p] == 0x31 { p = u.index(after: p)
            if p < end && u[p] == 0x5D { p = u.index(after: p); idx = p; hostMatched = true } } } } }
        }
    }

    if !hostMatched {
        // Check if userinfo '@' exists before path/query/fragment; if not, definitely not loopback.
        var scan = hostStart
        while scan < end {
            let b = u[scan]
            if b == 0x40 /* @ */ { return parseLoopbackHttpLinkSlow(rawHref) }
            if b == 0x2F || b == 0x3F || b == 0x23 { return nil }
            scan = u.index(after: scan)
        }
        return nil
    }

    // Require ":<port>" immediately after loopback host.
    guard idx < end && u[idx] == 0x3A /* : */ else { return nil }
    idx = u.index(after: idx)
    var port = 0
    var digits = 0
    while idx < end {
        let b = u[idx]
        if b >= 0x30 && b <= 0x39 {
            port = port * 10 + Int(b - 0x30)
            digits += 1
            if digits > 5 || port > 65535 { return nil }
            idx = u.index(after: idx)
        } else {
            break
        }
    }
    guard digits > 0 && port >= 1 && port <= 65535 else { return nil }

    // Validate remainder starts with end, '/', '?', or '#'.
    let restStart = idx
    if restStart < end {
        let first = u[restStart]
        if first != 0x2F && first != 0x3F && first != 0x23 {
            if first == 0x40 /* @ */ { return parseLoopbackHttpLinkSlow(rawHref) }
            return nil
        }
    }

    // Scan remainder for safe ASCII URL bytes and locate '?' and '#'.
    var qIdx: String.Index? = nil
    var fIdx: String.Index? = nil
    var scan = restStart
    while scan < end {
        let b = u[scan]
        if !isLoopbackSafeURLByte(b) {
            return parseLoopbackHttpLinkSlow(rawHref)
        }
        if b == 0x3F /* ? */ && qIdx == nil && fIdx == nil {
            qIdx = scan
        } else if b == 0x23 /* # */ {
            if fIdx != nil { return parseLoopbackHttpLinkSlow(rawHref) }
            fIdx = scan
        }
        scan = u.index(after: scan)
    }

    let pathEnd = qIdx ?? fIdx ?? end
    let hasEmptyQuery: Bool = {
        guard let q = qIdx else { return false }
        let qStart = u.index(after: q)
        let qEnd = fIdx ?? end
        return qStart == qEnd
    }()
    let hasEmptyFrag: Bool = {
        guard let f = fIdx else { return false }
        return u.index(after: f) == end
    }()

    let path: String
    if restStart == end {
        path = "/"
    } else if u[restStart] == 0x2F && !hasEmptyQuery && !hasEmptyFrag {
        path = String(rawHref[restStart..<end])
    } else {
        var built = ""
        built.reserveCapacity(u.distance(from: restStart, to: end) + 1)
        if restStart == pathEnd {
            built.append("/")
        } else {
            if u[restStart] != 0x2F { built.append("/") }
            built.append(contentsOf: rawHref[restStart..<pathEnd])
        }
        if let q = qIdx, !hasEmptyQuery {
            let qEnd = fIdx ?? end
            built.append(contentsOf: rawHref[q..<qEnd])
        }
        if let f = fIdx, !hasEmptyFrag {
            built.append(contentsOf: rawHref[f..<end])
        }
        path = built
    }

    let httpPrefix = "http" + "://"
    return ParsedLoopbackLink(port: port, path: path, url: "\(httpPrefix)localhost:\(port)\(path)")
}

struct QuotaHistoryPoint: Codable, Hashable {
    var ts: String
    var remainingPercent: Double
}

struct QuotaBucket: Codable, Identifiable, Hashable {
    var id: String
    var label: String
    var window: String? = nil
    var windowMinutes: Int? = nil
    var usedPercent: Double? = nil
    var remainingPercent: Double? = nil
    var resetAt: String? = nil
    var disabled: Bool? = nil
    var note: String? = nil
    var syntheticReset: Bool? = nil
    var history: [QuotaHistoryPoint]? = nil
}

struct QuotaGroup: Codable, Identifiable, Hashable {
    var id: String? = nil
    var name: String
    var description: String? = nil
    var buckets: [QuotaBucket]
    var stableId: String { id ?? name }
}

struct QuotaCreditBalance: Codable, Hashable {
    var currency: String? = nil
    var balance: Double? = nil
    var used: Double? = nil
    var limit: Double? = nil
    var unlimited: Bool? = nil
    var hasCredits: Bool? = nil
    var displayValue: String? = nil
}

struct HarnessQuota: Codable, Identifiable, Hashable {
    var harnessId: String
    var label: String
    var installed: Bool
    var authStatus: String? = nil
    var status: String
    var errorCode: String? = nil
    var error: String? = nil
    var source: String? = nil
    var plan: String? = nil
    var account: String? = nil
    var groups: [QuotaGroup]? = nil
    var credits: QuotaCreditBalance? = nil
    var fetchedAt: String? = nil
    var cached: Bool? = nil
    var peerId: String? = nil
    var peerName: String? = nil
    var id: String { harnessId }
}

struct HarnessQuotasResp: Codable, Hashable {
    var peerId: String? = nil
    var peerName: String? = nil
    var fetchedAt: String
    var quotas: [HarnessQuota]
    var accountAliases: [String: String]? = nil
}
