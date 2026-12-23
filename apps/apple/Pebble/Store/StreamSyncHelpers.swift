import Foundation
enum AppLifecyclePhase {
    case active
    case inactive
    case background
}
struct ForegroundResumeTracker {
    private(set) var didEnterBackground = false; private(set) var inactiveSince: Date? = nil
    mutating func record(phase: AppLifecyclePhase, now: Date = Date(), staleInactiveThreshold: TimeInterval = 5) -> Bool { switch phase { case .background: didEnterBackground = true; inactiveSince = nil; return false; case .inactive: if inactiveSince == nil { inactiveSince = now }; return false; case .active: let staleInactive = inactiveSince.map { now.timeIntervalSince($0) >= staleInactiveThreshold } ?? false; let shouldResume = didEnterBackground || staleInactive; didEnterBackground = false; inactiveSince = nil; return shouldResume } }
}
struct SSECursorTracker {
    private(set) var lastEventId: String = ""; private(set) var lastEpoch: String = ""; private(set) var lastSeq: UInt64 = 0

    @inline(__always)
    private static func isASCIIWhitespace(_ b: UInt8) -> Bool {
        b == 0x20 || b == 0x09 || b == 0x0A || b == 0x0D || b == 0x0B || b == 0x0C
    }

    private static func trimCursorSlice(_ raw: String) -> Substring {
        let utf8 = raw.utf8
        guard let first = utf8.first, let last = utf8.last else { return raw[...] }
        if first >= 0x21 && first < 0x80 && last >= 0x21 && last < 0x80 {
            return raw[...]
        }
        var lo = utf8.startIndex
        var hi = utf8.endIndex
        while lo < hi {
            let b = utf8[lo]
            if b >= 0x80 { return raw.trimmingCharacters(in: .whitespacesAndNewlines)[...] }
            if !isASCIIWhitespace(b) { break }
            lo = utf8.index(after: lo)
        }
        while hi > lo {
            let prev = utf8.index(before: hi)
            let b = utf8[prev]
            if b >= 0x80 { return raw.trimmingCharacters(in: .whitespacesAndNewlines)[...] }
            if !isASCIIWhitespace(b) { break }
            hi = prev
        }
        return raw[lo..<hi]
    }

    private static func parseDecimalUInt64(_ slice: Substring) -> UInt64? {
        let utf8 = slice.utf8
        guard !utf8.isEmpty else { return nil }
        var idx = utf8.startIndex
        let end = utf8.endIndex
        if utf8[idx] == 0x2B { // '+'
            idx = utf8.index(after: idx)
            guard idx < end else { return nil }
        }
        var value: UInt64 = 0
        while idx < end {
            let b = utf8[idx]
            guard b >= 0x30 && b <= 0x39 else { return nil }
            let (mul, o1) = value.multipliedReportingOverflow(by: 10)
            if o1 { return nil }
            let (add, o2) = mul.addingReportingOverflow(UInt64(b &- 0x30))
            if o2 { return nil }
            value = add
            idx = utf8.index(after: idx)
        }
        return value
    }

    private static func parseCursorSlice(_ s: Substring) -> (epoch: Substring, seq: UInt64)? {
        guard !s.isEmpty else { return nil }
        let utf8 = s.utf8
        var idx = utf8.startIndex
        let end = utf8.endIndex
        while idx < end {
            if utf8[idx] == 0x3A { // ':'
                let epoch = s[..<idx]
                let afterColon = utf8.index(after: idx)
                let seqPart = s[afterColon..<end]
                guard !epoch.isEmpty, !seqPart.isEmpty,
                      let seq = parseDecimalUInt64(seqPart) else { return nil }
                return (epoch, seq)
            }
            idx = utf8.index(after: idx)
        }
        guard let seq = parseDecimalUInt64(s) else { return nil }
        return (s[end..<end], seq)
    }

    static func parseCursor(_ raw: String) -> (epoch: String, seq: UInt64)? {
        let trimmed = trimCursorSlice(raw)
        guard let parsed = parseCursorSlice(trimmed) else { return nil }
        return (parsed.epoch.isEmpty ? "" : String(parsed.epoch), parsed.seq)
    }

    mutating func observe(event: String, eventId: String, payloadSeq: UInt64?, payloadEpoch: String? = nil, payloadLatestSeq: UInt64? = nil) -> Bool {
        let trimmedIdSlice = Self.trimCursorSlice(eventId)
        if event == "resync_required" {
            if let parsed = Self.parseCursorSlice(trimmedIdSlice) {
                lastEventId = String(trimmedIdSlice)
                if !parsed.epoch.isEmpty && lastEpoch != parsed.epoch { lastEpoch = String(parsed.epoch) }
                lastSeq = parsed.seq
            } else if let latest = payloadLatestSeq {
                let cleanEpoch = Self.trimCursorSlice(payloadEpoch ?? "")
                if !cleanEpoch.isEmpty {
                    let epochStr = String(cleanEpoch)
                    lastEpoch = epochStr
                    lastEventId = "\(epochStr):\(latest)"
                    lastSeq = latest
                } else if latest > 0 {
                    lastEventId = "\(latest)"
                    lastSeq = latest
                }
            }
            return false
        }
        if !trimmedIdSlice.isEmpty {
            guard let parsed = Self.parseCursorSlice(trimmedIdSlice), parsed.seq > 0 else { return false }
            let epochChanged = !parsed.epoch.isEmpty && !lastEpoch.isEmpty && lastEpoch != parsed.epoch
            let regressed = lastSeq > 0 && parsed.seq < lastSeq
            let skipped = lastSeq > 0 && parsed.seq > lastSeq + 1
            let needsResync = epochChanged || regressed || skipped
            lastEventId = String(trimmedIdSlice)
            if !parsed.epoch.isEmpty && lastEpoch != parsed.epoch { lastEpoch = String(parsed.epoch) }
            lastSeq = parsed.seq
            return needsResync
        }
        guard let payloadSeq, payloadSeq > 0 else { return false }
        let regressed = lastSeq > 0 && payloadSeq < lastSeq
        let skipped = lastSeq > 0 && payloadSeq > lastSeq + 1
        let needsResync = regressed || skipped
        lastEventId = "\(payloadSeq)"
        lastSeq = payloadSeq
        return needsResync
    }
}
enum MessageLoadRetryPolicy {
    static let maxRetries = 3
    static let delaysNanoseconds: [UInt64] = [250_000_000, 750_000_000, 2_000_000_000]
    static func delayNanoseconds(forAttempt attempt: Int) -> UInt64? {
        guard attempt >= 0, attempt < maxRetries, attempt < delaysNanoseconds.count else { return nil }
        return delaysNanoseconds[attempt]
    }
}
enum EventStreamReconnectPolicy {
    static let initialDelaySeconds: TimeInterval = 0.25
    static let backoffMultiplier: Double = 1.8
    static let maxDelaySeconds: TimeInterval = 12.0
    static func nextDelay(after current: TimeInterval) -> TimeInterval {
        min(max(current, initialDelaySeconds) * backoffMultiplier, maxDelaySeconds)
    }
}
enum ConnectionBannerPolicy {
    static let emptyContentDelayMs: Int64 = 800
    static let cachedContentDelayMs: Int64 = 2_500
    static let silentReconnectGraceMs: Int64 = 2_500
    static let meshSilentReconnectGraceMs: Int64 = 5_500
    static func delayMilliseconds(hasCachedContent: Bool) -> Int64 {
        hasCachedContent ? cachedContentDelayMs : emptyContentDelayMs
    }
    static func silentReconnectGraceMilliseconds(isMeshOrTailcat: Bool) -> Int64 {
        isMeshOrTailcat ? meshSilentReconnectGraceMs : silentReconnectGraceMs
    }
}
enum ChatSyncIndicatorPolicy {
    static let emptyLoadDelayMs: Int64 = 400
    static func shouldShowMessageLoader(isSyncingMessages: Bool, hasMessages: Bool) -> Bool {
        !hasMessages && isSyncingMessages
    }
}
enum ForegroundFailoverPolicy {
    static let sseConsecutiveFailureThreshold = 2
    static let failoverCooldownSeconds: TimeInterval = 8
    static func shouldTriggerFailover(
        consecutiveFailures: Int,
        isAppActive: Bool,
        hasActiveServer: Bool,
        isManagedMode: Bool,
        lastFailoverAt: Date?,
        now: Date = Date()
    ) -> Bool {
        guard isAppActive, hasActiveServer, !isManagedMode else { return false }
        guard consecutiveFailures >= sseConsecutiveFailureThreshold else { return false }
        if let lastFailoverAt, now.timeIntervalSince(lastFailoverAt) < failoverCooldownSeconds {
            return false
        }
        return true
    }
}
