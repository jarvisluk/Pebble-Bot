import Foundation

enum AppLifecyclePhase {
    case active
    case inactive
    case background
}

struct ForegroundResumeTracker {
    private(set) var didEnterBackground = false
    private(set) var inactiveSince: Date? = nil

    mutating func record(
        phase: AppLifecyclePhase,
        now: Date = Date(),
        staleInactiveThreshold: TimeInterval = 15
    ) -> Bool {
        switch phase {
        case .background:
            didEnterBackground = true
            inactiveSince = nil
            return false
        case .inactive:
            if inactiveSince == nil {
                inactiveSince = now
            }
            return false
        case .active:
            let staleInactive = inactiveSince.map { now.timeIntervalSince($0) >= staleInactiveThreshold } ?? false
            let shouldResume = didEnterBackground || staleInactive
            didEnterBackground = false
            inactiveSince = nil
            return shouldResume
        }
    }
}

struct SSECursorTracker {
    private(set) var lastEventId: String = ""
    private(set) var lastEpoch: String = ""
    private(set) var lastSeq: UInt64 = 0

    static func parseCursor(_ raw: String) -> (epoch: String, seq: UInt64)? {
        let s = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !s.isEmpty else { return nil }
        if let sep = s.firstIndex(of: ":") {
            let epoch = String(s[..<sep])
            let seqPart = String(s[s.index(after: sep)...])
            guard !epoch.isEmpty, !seqPart.isEmpty, !epoch.contains(":"),
                  let seq = UInt64(seqPart) else {
                return nil
            }
            return (epoch, seq)
        }
        guard let seq = UInt64(s) else { return nil }
        return ("", seq)
    }

    mutating func observe(
        event: String,
        eventId: String,
        payloadSeq: UInt64?,
        payloadEpoch: String? = nil,
        payloadLatestSeq: UInt64? = nil
    ) -> Bool {
        let trimmedId = eventId.trimmingCharacters(in: .whitespacesAndNewlines)
        if event == "resync_required" {
            if let parsed = Self.parseCursor(trimmedId) {
                lastEventId = trimmedId
                if !parsed.epoch.isEmpty {
                    lastEpoch = parsed.epoch
                }
                lastSeq = parsed.seq
            } else if let latest = payloadLatestSeq {
                let cleanEpoch = (payloadEpoch ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                if !cleanEpoch.isEmpty {
                    lastEpoch = cleanEpoch
                    lastEventId = "\(cleanEpoch):\(latest)"
                    lastSeq = latest
                } else if latest > 0 {
                    lastEventId = "\(latest)"
                    lastSeq = latest
                }
            }
            return false
        }

        let rawId: String = {
            if !trimmedId.isEmpty { return trimmedId }
            if let payloadSeq, payloadSeq > 0 { return "\(payloadSeq)" }
            return ""
        }()
        guard !rawId.isEmpty, let parsed = Self.parseCursor(rawId), parsed.seq > 0 else {
            return false
        }

        let epochChanged = !parsed.epoch.isEmpty && !lastEpoch.isEmpty && parsed.epoch != lastEpoch
        let regressed = lastSeq > 0 && parsed.seq < lastSeq
        let skipped = lastSeq > 0 && parsed.seq > lastSeq + 1
        let needsResync = epochChanged || regressed || skipped

        lastEventId = rawId
        if !parsed.epoch.isEmpty {
            lastEpoch = parsed.epoch
        }
        lastSeq = parsed.seq
        return needsResync
    }
}
