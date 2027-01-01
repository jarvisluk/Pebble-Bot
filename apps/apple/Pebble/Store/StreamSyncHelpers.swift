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
    private(set) var bootstrapFloorEpoch: String = ""; private(set) var bootstrapFloorSeq: UInt64 = 0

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

    /// Returns true when an incoming SSE frame is already covered by a bootstrap snapshot
    /// (`seq <= bootstrapFloorSeq` within the same epoch, or unscoped when epoch is absent),
    /// so stale replay frames cannot resurrect already-finished turns or stale busy states.
    func isCoveredByBootstrapFloor(event: String, eventId: String, payloadSeq: UInt64?) -> Bool {
        if event == "ready" || event == "resync_required" { return false }
        guard bootstrapFloorSeq > 0 else { return false }
        let trimmedIdSlice = Self.trimCursorSlice(eventId)
        let evEpoch: Substring
        let evSeq: UInt64
        if !trimmedIdSlice.isEmpty, let parsed = Self.parseCursorSlice(trimmedIdSlice), parsed.seq > 0 {
            evEpoch = parsed.epoch
            evSeq = parsed.seq
        } else if let pSeq = payloadSeq, pSeq > 0 {
            evEpoch = trimmedIdSlice[trimmedIdSlice.endIndex..<trimmedIdSlice.endIndex]
            evSeq = pSeq
        } else {
            return false
        }
        if !bootstrapFloorEpoch.isEmpty && !evEpoch.isEmpty && bootstrapFloorEpoch != evEpoch {
            return false
        }
        return evSeq <= bootstrapFloorSeq
    }

    mutating func observe(event: String, eventId: String, payloadSeq: UInt64?, payloadEpoch: String? = nil, payloadLatestSeq: UInt64? = nil) -> Bool {
        let trimmedIdSlice = Self.trimCursorSlice(eventId)
        if event == "resync_required" {
            if let parsed = Self.parseCursorSlice(trimmedIdSlice) {
                lastEventId = String(trimmedIdSlice)
                if !parsed.epoch.isEmpty && lastEpoch != parsed.epoch {
                    let nextEpoch = String(parsed.epoch)
                    lastEpoch = nextEpoch
                    if !bootstrapFloorEpoch.isEmpty && bootstrapFloorEpoch != nextEpoch {
                        bootstrapFloorEpoch = nextEpoch
                        bootstrapFloorSeq = 0
                    }
                }
                lastSeq = parsed.seq
            } else if let latest = payloadLatestSeq {
                let cleanEpoch = Self.trimCursorSlice(payloadEpoch ?? "")
                if !cleanEpoch.isEmpty {
                    let epochStr = String(cleanEpoch)
                    if !bootstrapFloorEpoch.isEmpty && bootstrapFloorEpoch != epochStr {
                        bootstrapFloorEpoch = epochStr
                        bootstrapFloorSeq = 0
                    }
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

    mutating func seedFromBootstrap(eventCursor: String?, eventSeq: UInt64?) {
        let trimmed = Self.trimCursorSlice(eventCursor ?? "")
        if !trimmed.isEmpty, let parsed = Self.parseCursorSlice(trimmed) {
            let epochStr = parsed.epoch.isEmpty ? "" : String(parsed.epoch)
            let epochChanged = !epochStr.isEmpty && !lastEpoch.isEmpty && lastEpoch != epochStr
            let hasEpochZero = !epochStr.isEmpty && parsed.seq == 0 && lastEventId.isEmpty && lastSeq == 0
            let hasPositive = parsed.seq > 0 && (lastSeq == 0 || epochChanged || (!epochStr.isEmpty && lastEpoch.isEmpty) || parsed.seq > lastSeq)
            let epochSwitchedAtZero = epochChanged && parsed.seq == 0
            if hasPositive || hasEpochZero || epochSwitchedAtZero {
                lastEventId = String(trimmed)
                if !epochStr.isEmpty { lastEpoch = epochStr }
                lastSeq = parsed.seq
            }
            if !epochStr.isEmpty {
                if bootstrapFloorEpoch != epochStr {
                    bootstrapFloorEpoch = epochStr
                    bootstrapFloorSeq = parsed.seq
                } else if parsed.seq > bootstrapFloorSeq {
                    bootstrapFloorSeq = parsed.seq
                }
            } else if parsed.seq > bootstrapFloorSeq {
                bootstrapFloorSeq = parsed.seq
            }
            return
        }
        if let seq = eventSeq, seq > 0 {
            if lastSeq == 0 || seq > lastSeq {
                lastEventId = lastEpoch.isEmpty ? "\(seq)" : "\(lastEpoch):\(seq)"
                lastSeq = seq
            }
            if seq > bootstrapFloorSeq {
                bootstrapFloorSeq = seq
                if bootstrapFloorEpoch.isEmpty && !lastEpoch.isEmpty {
                    bootstrapFloorEpoch = lastEpoch
                }
            }
        }
    }

    /// Pulls any newer bootstrap floor/cursor seeded concurrently on `EventStream`
    /// into a live SSE reader's local cursor without regressing an already-ahead stream.
    mutating func syncBootstrapSeed(from stored: SSECursorTracker) {
        guard stored.bootstrapFloorSeq > 0 || !stored.bootstrapFloorEpoch.isEmpty else { return }
        if !stored.bootstrapFloorEpoch.isEmpty && bootstrapFloorEpoch != stored.bootstrapFloorEpoch {
            bootstrapFloorEpoch = stored.bootstrapFloorEpoch
            bootstrapFloorSeq = stored.bootstrapFloorSeq
            if !stored.lastEventId.isEmpty {
                lastEventId = stored.lastEventId
                lastEpoch = stored.lastEpoch
                lastSeq = stored.lastSeq
            }
            return
        }
        if stored.bootstrapFloorSeq > bootstrapFloorSeq {
            bootstrapFloorSeq = stored.bootstrapFloorSeq
            if bootstrapFloorEpoch.isEmpty && !stored.bootstrapFloorEpoch.isEmpty {
                bootstrapFloorEpoch = stored.bootstrapFloorEpoch
            }
        }
        let sameOrEmptyEpoch = lastEpoch.isEmpty || stored.lastEpoch.isEmpty || lastEpoch == stored.lastEpoch
        if sameOrEmptyEpoch && stored.lastSeq > lastSeq && !stored.lastEventId.isEmpty {
            lastEventId = stored.lastEventId
            if !stored.lastEpoch.isEmpty { lastEpoch = stored.lastEpoch }
            lastSeq = stored.lastSeq
        }
    }

    /// Merges an SSE reader's observed cursor back into the shared stored cursor
    /// while preserving any concurrently seeded newer bootstrap cursor/floor.
    mutating func mergeObserved(from observed: SSECursorTracker) {
        if !observed.lastEpoch.isEmpty && !lastEpoch.isEmpty && observed.lastEpoch != lastEpoch {
            // Keep the newer bootstrap epoch if stored has a bootstrap floor on a different epoch.
            if !bootstrapFloorEpoch.isEmpty && bootstrapFloorEpoch == lastEpoch && observed.bootstrapFloorEpoch != bootstrapFloorEpoch {
                return
            }
            lastEventId = observed.lastEventId
            lastEpoch = observed.lastEpoch
            lastSeq = observed.lastSeq
            if !observed.bootstrapFloorEpoch.isEmpty {
                bootstrapFloorEpoch = observed.bootstrapFloorEpoch
                bootstrapFloorSeq = observed.bootstrapFloorSeq
            }
            return
        }
        if observed.lastSeq > lastSeq || (lastEventId.isEmpty && !observed.lastEventId.isEmpty) {
            lastEventId = observed.lastEventId
            if !observed.lastEpoch.isEmpty { lastEpoch = observed.lastEpoch }
            lastSeq = observed.lastSeq
        }
        if observed.bootstrapFloorSeq > bootstrapFloorSeq && (bootstrapFloorEpoch.isEmpty || observed.bootstrapFloorEpoch.isEmpty || bootstrapFloorEpoch == observed.bootstrapFloorEpoch) {
            bootstrapFloorSeq = observed.bootstrapFloorSeq
            if bootstrapFloorEpoch.isEmpty && !observed.bootstrapFloorEpoch.isEmpty {
                bootstrapFloorEpoch = observed.bootstrapFloorEpoch
            }
        }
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
    static let sseIdleTimeoutSeconds: TimeInterval = 10
    static let failoverCooldownSeconds: TimeInterval = 6
    static func shouldTriggerFailover(
        consecutiveFailures: Int,
        idleTimedOut: Bool = false,
        isAppActive: Bool,
        hasActiveServer: Bool,
        isManagedMode: Bool,
        lastFailoverAt: Date?,
        now: Date = Date()
    ) -> Bool {
        guard isAppActive, hasActiveServer, !isManagedMode else { return false }
        let threshold = idleTimedOut ? 1 : sseConsecutiveFailureThreshold
        guard consecutiveFailures >= threshold else { return false }
        if let lastFailoverAt, now.timeIntervalSince(lastFailoverAt) < failoverCooldownSeconds {
            return false
        }
        return true
    }
}

/// Unified v2 per-profile route hints record (`pebble.routeHints.v2`).
/// Replaces the 4 legacy route tables (`pebble.lanRouteWinners.v1`, `pebble.directMeshHints.v1`,
/// `pebble.meshEntryHints.v1`, and runtime `ServerProfile.fallbackHosts` writeback).
struct ProfileRouteWinner: Codable, Equatable, Sendable {
    var endpoint: String
    var isStandby: Bool
    var isTunnel: Bool
    var savedAt: TimeInterval

    init(endpoint: String, isStandby: Bool, isTunnel: Bool, savedAt: TimeInterval = Date().timeIntervalSince1970) {
        self.endpoint = endpoint
        self.isStandby = isStandby
        self.isTunnel = isTunnel
        self.savedAt = savedAt
    }
}

struct ProfileRouteHintRecord: Codable, Equatable, Sendable {
    var profileId: String
    var winner: ProfileRouteWinner?
    var directMeshLink: String?
    var meshEntryLinks: [String]
    var tailscaleLink: String?
    var demotedPeers: [String: TimeInterval]
    var updatedAt: TimeInterval

    init(
        profileId: String,
        winner: ProfileRouteWinner? = nil,
        directMeshLink: String? = nil,
        meshEntryLinks: [String] = [],
        tailscaleLink: String? = nil,
        demotedPeers: [String: TimeInterval] = [:],
        updatedAt: TimeInterval = Date().timeIntervalSince1970
    ) {
        self.profileId = profileId
        self.winner = winner
        self.directMeshLink = directMeshLink
        self.meshEntryLinks = meshEntryLinks
        self.tailscaleLink = tailscaleLink
        self.demotedPeers = demotedPeers
        self.updatedAt = updatedAt
    }
}

final class ProfileRouteHintsStore: @unchecked Sendable {
    static let shared = ProfileRouteHintsStore()
    static let defaultsKeyV2 = "pebble.routeHints.v2"
    static let legacyWinnersKeyV1 = "pebble.lanRouteWinners.v1"
    static let legacyDirectMeshHintsKeyV1 = "pebble.directMeshHints.v1"
    static let legacyMeshEntryHintsKeyV1 = "pebble.meshEntryHints.v1"
    static let defaultTTL: TimeInterval = 24 * 3600
    static let defaultMaxProfiles = 16
    static let defaultMaxMeshLinks = 8
    static let defaultDemoteCooldownSec: TimeInterval = 120

    private struct LegacyCachedEndpointRoute: Codable {
        let endpoint: String
        let isStandby: Bool
        let isTunnel: Bool
        let savedAt: TimeInterval
    }

    private let lock = NSLock()
    private let defaultsKey: String
    private let userDefaults: UserDefaults
    private let ttl: TimeInterval
    private let maxProfiles: Int
    private var loaded = false
    private var records: [String: ProfileRouteHintRecord] = [:]

    init(
        defaultsKey: String = ProfileRouteHintsStore.defaultsKeyV2,
        userDefaults: UserDefaults = .standard,
        ttl: TimeInterval = ProfileRouteHintsStore.defaultTTL,
        maxProfiles: Int = ProfileRouteHintsStore.defaultMaxProfiles
    ) {
        self.defaultsKey = defaultsKey
        self.userDefaults = userDefaults
        self.ttl = ttl
        self.maxProfiles = max(1, maxProfiles)
    }

    private static func extractPeerID(from rawLink: String) -> String? {
        let lower = rawLink.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let prefix: String
        if lower.hasPrefix("pebble://mesh/") {
            prefix = "pebble://mesh/"
        } else if lower.hasPrefix("mesh://") {
            prefix = "mesh://"
        } else {
            return nil
        }
        let rest = lower.dropFirst(prefix.count)
        let end = rest.firstIndex { $0 == "@" || $0 == "?" || $0 == "#" || $0 == "/" } ?? rest.endIndex
        let pid = String(rest[..<end])
        return pid.isEmpty ? nil : pid
    }

    private static func isMeshLink(_ raw: String) -> Bool {
        let lower = raw.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        return lower.hasPrefix("pebble://mesh/") || lower.hasPrefix("mesh://")
    }

    private static func peerMatches(_ candidatePeer: String, target: String) -> Bool {
        let a = candidatePeer.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let b = target.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        guard !a.isEmpty, !b.isEmpty else { return false }
        return a == b || a.hasPrefix(b) || b.hasPrefix(a)
    }

    private static let codecLock = NSLock()
    private static let sharedDecoder = JSONDecoder()
    private static let sharedEncoder = JSONEncoder()

    private func ensureLoadedLocked() {
        guard !loaded else { return }
        loaded = true
        guard let data = userDefaults.data(forKey: defaultsKey) else {
            records = [:]
            return
        }
        Self.codecLock.lock()
        let decoded = try? Self.sharedDecoder.decode([String: ProfileRouteHintRecord].self, from: data)
        Self.codecLock.unlock()
        records = decoded ?? [:]
    }

    private func persistLocked() {
        if records.isEmpty {
            userDefaults.removeObject(forKey: defaultsKey)
            return
        }
        if records.count > maxProfiles {
            let sorted = records.sorted { $0.value.updatedAt > $1.value.updatedAt }.map(\.key)
            for staleKey in sorted.dropFirst(maxProfiles) {
                records.removeValue(forKey: staleKey)
            }
        }
        Self.codecLock.lock()
        let data = try? Self.sharedEncoder.encode(records)
        Self.codecLock.unlock()
        if let data {
            userDefaults.set(data, forKey: defaultsKey)
        }
    }

    private func migrateLegacyLocked(profileId: String, legacyHintKey: String, legacyDirectKey: String, now: TimeInterval) -> ProfileRouteHintRecord? {
        guard !legacyHintKey.isEmpty || !legacyDirectKey.isEmpty else { return nil }
        var winner: ProfileRouteWinner? = nil
        var directLink: String? = nil
        var meshLinks: [String] = []
        var latestSavedAt: TimeInterval = 0

        if !legacyHintKey.isEmpty,
           let wData = userDefaults.data(forKey: Self.legacyWinnersKeyV1),
           let wMap: [String: LegacyCachedEndpointRoute] = {
               Self.codecLock.lock(); defer { Self.codecLock.unlock() }
               return try? Self.sharedDecoder.decode([String: LegacyCachedEndpointRoute].self, from: wData)
           }(),
           let w = wMap[legacyHintKey],
           (ttl <= 0 || (now - w.savedAt) <= ttl) {
            winner = ProfileRouteWinner(endpoint: w.endpoint, isStandby: w.isStandby, isTunnel: w.isTunnel, savedAt: w.savedAt)
            latestSavedAt = max(latestSavedAt, w.savedAt)
        }

        if let directMap = userDefaults.dictionary(forKey: Self.legacyDirectMeshHintsKeyV1) {
            for key in [legacyDirectKey, legacyHintKey] where !key.isEmpty && directLink == nil {
                guard let entry = directMap[key] else { continue }
                if let timed = entry as? [String: Any] {
                    let savedAt = (timed["savedAt"] as? NSNumber)?.doubleValue ?? now
                    if ttl > 0 && (now - savedAt) > ttl { continue }
                    if let l = timed["link"] as? String, Self.isMeshLink(l) {
                        directLink = l
                        latestSavedAt = max(latestSavedAt, savedAt)
                    }
                } else if let legacy = entry as? String, Self.isMeshLink(legacy) {
                    directLink = legacy
                    latestSavedAt = max(latestSavedAt, now)
                }
            }
        }

        if !legacyHintKey.isEmpty,
           let meshMap = userDefaults.dictionary(forKey: Self.legacyMeshEntryHintsKeyV1),
           let entry = meshMap[legacyHintKey] {
            if let timed = entry as? [String: Any] {
                let savedAt = (timed["savedAt"] as? NSNumber)?.doubleValue ?? now
                if ttl <= 0 || (now - savedAt) <= ttl {
                    meshLinks = (timed["links"] as? [String] ?? []).filter { Self.isMeshLink($0) }
                    latestSavedAt = max(latestSavedAt, savedAt)
                }
            } else if let legacy = entry as? [String] {
                meshLinks = legacy.filter { Self.isMeshLink($0) }
                latestSavedAt = max(latestSavedAt, now)
            }
        }

        guard winner != nil || directLink != nil || !meshLinks.isEmpty else { return nil }
        let rec = ProfileRouteHintRecord(
            profileId: profileId,
            winner: winner,
            directMeshLink: directLink,
            meshEntryLinks: Array(meshLinks.prefix(Self.defaultMaxMeshLinks)),
            demotedPeers: [:],
            updatedAt: latestSavedAt > 0 ? latestSavedAt : now
        )
        records[profileId] = rec
        persistLocked()
        return rec
    }

    func load(
        profileId: String,
        legacyHintKey: String = "",
        legacyDirectKey: String = "",
        now: TimeInterval = Date().timeIntervalSince1970
    ) -> ProfileRouteHintRecord? {
        let pid = profileId.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !pid.isEmpty else { return nil }
        lock.lock()
        defer { lock.unlock() }
        ensureLoadedLocked()
        var rec: ProfileRouteHintRecord?
        if let existing = records[pid] {
            rec = existing
        } else {
            rec = migrateLegacyLocked(profileId: pid, legacyHintKey: legacyHintKey, legacyDirectKey: legacyDirectKey, now: now)
        }
        guard var current = rec else { return nil }
        if ttl > 0, (now - current.updatedAt) > ttl {
            records.removeValue(forKey: pid)
            persistLocked()
            return nil
        }
        let prunedDemoted = current.demotedPeers.filter { $0.value > now }
        if prunedDemoted.count != current.demotedPeers.count {
            current.demotedPeers = prunedDemoted
            records[pid] = current
            persistLocked()
        }
        return current
    }

    func recordWinner(
        profileId: String,
        endpoint: String,
        isStandby: Bool,
        isTunnel: Bool,
        now: TimeInterval = Date().timeIntervalSince1970
    ) {
        let pid = profileId.trimmingCharacters(in: .whitespacesAndNewlines)
        let ep = endpoint.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !pid.isEmpty, !ep.isEmpty else { return }
        lock.lock()
        defer { lock.unlock() }
        ensureLoadedLocked()
        var rec = records[pid] ?? ProfileRouteHintRecord(profileId: pid, updatedAt: now)
        if let existing = rec.winner,
           existing.endpoint == ep,
           existing.isStandby == isStandby,
           existing.isTunnel == isTunnel,
           (now - existing.savedAt) < 30 {
            return
        }
        rec.winner = ProfileRouteWinner(endpoint: ep, isStandby: isStandby, isTunnel: isTunnel, savedAt: now)
        if let winPeer = Self.extractPeerID(from: ep) {
            for k in Array(rec.demotedPeers.keys) where Self.peerMatches(k, target: winPeer) {
                rec.demotedPeers.removeValue(forKey: k)
            }
        }
        rec.updatedAt = now
        records[pid] = rec
        persistLocked()
    }

    func invalidateWinner(profileId: String, now: TimeInterval = Date().timeIntervalSince1970) {
        let pid = profileId.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !pid.isEmpty else { return }
        lock.lock()
        defer { lock.unlock() }
        ensureLoadedLocked()
        guard var rec = records[pid], rec.winner != nil else { return }
        rec.winner = nil
        rec.updatedAt = now
        records[pid] = rec
        persistLocked()
    }

    func saveMeshHints(
        profileId: String,
        links: [String]?,
        directMeshLink: String?,
        now: TimeInterval = Date().timeIntervalSince1970
    ) {
        let pid = profileId.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !pid.isEmpty else { return }
        var cleanedLinks: [String] = []
        for item in (links ?? []) {
            let s = item.trimmingCharacters(in: .whitespacesAndNewlines)
            if Self.isMeshLink(s), !cleanedLinks.contains(s) {
                cleanedLinks.append(s)
                if cleanedLinks.count >= Self.defaultMaxMeshLinks { break }
            }
        }
        let cleanedDirect: String? = {
            guard let d = directMeshLink?.trimmingCharacters(in: .whitespacesAndNewlines), Self.isMeshLink(d) else { return nil }
            return d
        }()
        guard !cleanedLinks.isEmpty || cleanedDirect != nil else { return }
        lock.lock()
        defer { lock.unlock() }
        ensureLoadedLocked()
        var rec = records[pid] ?? ProfileRouteHintRecord(profileId: pid, updatedAt: now)
        let nextLinks: [String]
        if !cleanedLinks.isEmpty {
            nextLinks = cleanedLinks
        } else if !rec.meshEntryLinks.isEmpty {
            nextLinks = rec.meshEntryLinks
        } else if let d = cleanedDirect {
            nextLinks = [d]
        } else {
            nextLinks = []
        }
        let nextDirect = cleanedDirect ?? rec.directMeshLink
        if rec.meshEntryLinks == nextLinks && rec.directMeshLink == nextDirect && (now - rec.updatedAt) < 30 {
            return
        }
        rec.meshEntryLinks = nextLinks
        rec.directMeshLink = nextDirect
        rec.updatedAt = now
        records[pid] = rec
        persistLocked()
    }

    func saveTailscaleLink(
        profileId: String,
        link: String?,
        now: TimeInterval = Date().timeIntervalSince1970
    ) {
        let pid = profileId.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !pid.isEmpty else { return }
        let cleaned: String? = {
            let s = (link ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            guard !s.isEmpty, s.lowercased().hasPrefix("tailscale://") else { return nil }
            return s
        }()
        lock.lock()
        defer { lock.unlock() }
        ensureLoadedLocked()
        var rec = records[pid] ?? ProfileRouteHintRecord(profileId: pid, updatedAt: now)
        if rec.tailscaleLink == cleaned && (now - rec.updatedAt) < 30 {
            return
        }
        rec.tailscaleLink = cleaned
        rec.updatedAt = now
        records[pid] = rec
        persistLocked()
    }

    func promoteMeshLink(
        profileId: String,
        matchedLink: String,
        now: TimeInterval = Date().timeIntervalSince1970
    ) {
        let pid = profileId.trimmingCharacters(in: .whitespacesAndNewlines)
        let clean = matchedLink.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !pid.isEmpty, Self.isMeshLink(clean) else { return }
        lock.lock()
        defer { lock.unlock() }
        ensureLoadedLocked()
        var rec = records[pid] ?? ProfileRouteHintRecord(profileId: pid, updatedAt: now)
        var cur = rec.meshEntryLinks.filter { $0 != clean }
        cur.insert(clean, at: 0)
        if cur.count > Self.defaultMaxMeshLinks {
            cur = Array(cur.prefix(Self.defaultMaxMeshLinks))
        }
        var nextDemoted = rec.demotedPeers
        if let matchedPeer = Self.extractPeerID(from: clean) {
            for k in Array(nextDemoted.keys) where Self.peerMatches(k, target: matchedPeer) {
                nextDemoted.removeValue(forKey: k)
            }
        }
        if rec.meshEntryLinks == cur && rec.demotedPeers == nextDemoted && (now - rec.updatedAt) < 30 {
            return
        }
        rec.meshEntryLinks = cur
        rec.demotedPeers = nextDemoted
        rec.updatedAt = now
        records[pid] = rec
        persistLocked()
    }

    func demotePeer(
        profileId: String,
        peerId: String,
        cooldownSec: TimeInterval = ProfileRouteHintsStore.defaultDemoteCooldownSec,
        now: TimeInterval = Date().timeIntervalSince1970
    ) {
        let pid = profileId.trimmingCharacters(in: .whitespacesAndNewlines)
        let targetPeer = peerId.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        guard !pid.isEmpty, !targetPeer.isEmpty else { return }
        lock.lock()
        defer { lock.unlock() }
        ensureLoadedLocked()
        var rec = records[pid] ?? ProfileRouteHintRecord(profileId: pid, updatedAt: now)
        rec.demotedPeers[targetPeer] = now + max(1, cooldownSec)
        if let w = rec.winner, let winPeer = Self.extractPeerID(from: w.endpoint), Self.peerMatches(winPeer, target: targetPeer) {
            rec.winner = nil
        }
        if rec.meshEntryLinks.count > 1 {
            var kept: [String] = []
            var demoted: [String] = []
            for link in rec.meshEntryLinks {
                if let lp = Self.extractPeerID(from: link), Self.peerMatches(lp, target: targetPeer) {
                    demoted.append(link)
                } else {
                    kept.append(link)
                }
            }
            if !demoted.isEmpty && !kept.isEmpty {
                rec.meshEntryLinks = kept + demoted
            }
        }
        rec.updatedAt = now
        records[pid] = rec
        persistLocked()
    }

    func orderedMeshLinks(
        profileId: String,
        legacyHintKey: String = "",
        legacyDirectKey: String = "",
        now: TimeInterval = Date().timeIntervalSince1970
    ) -> [String] {
        guard let rec = load(profileId: profileId, legacyHintKey: legacyHintKey, legacyDirectKey: legacyDirectKey, now: now) else {
            return []
        }
        var active: [String] = []
        var demoted: [String] = []
        var seen = Set<String>()
        func add(_ raw: String?) {
            guard let s = raw?.trimmingCharacters(in: .whitespacesAndNewlines), !s.isEmpty, Self.isMeshLink(s), seen.insert(s).inserted else { return }
            if let lp = Self.extractPeerID(from: s),
               rec.demotedPeers.contains(where: { Self.peerMatches(lp, target: $0.key) && $0.value > now }) {
                demoted.append(s)
            } else {
                active.append(s)
            }
        }
        for link in rec.meshEntryLinks { add(link) }
        add(rec.directMeshLink)
        return active + demoted
    }

    func clearAll() {
        lock.lock()
        defer { lock.unlock() }
        loaded = true
        records.removeAll(keepingCapacity: false)
        userDefaults.removeObject(forKey: defaultsKey)
    }
}
