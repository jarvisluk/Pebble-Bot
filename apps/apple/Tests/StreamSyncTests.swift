import Foundation; @main
enum StreamSyncTests {
    private static var passed = 0; private static var failed = 0; private static func expect(_ cond: Bool, _ label: String, file: StaticString = #file, line: UInt = #line) { if cond { passed += 1 } else { failed += 1; fputs("FAIL [\(label)] (\(file):\(line))\n", stderr) } }; private static func expectEqual<T: Equatable>(_ actual: T, _ expected: T, _ label: String, file: StaticString = #file, line: UInt = #line) { if actual == expected { passed += 1 } else { failed += 1; fputs("FAIL [\(label)] (\(file):\(line))\n  expected: \(expected)\n  actual:   \(actual)\n", stderr) } }; static func main() { runForegroundResumeTests(); runSSECursorTests(); runConnectionUXPolicyTests(); if failed > 0 { fputs("StreamSyncTests: \(passed) passed, \(failed) failed\n", stderr); exit(1) }; print("StreamSyncTests: \(passed) passed, 0 failed") }
    private static func runForegroundResumeTests() {
        let t0 = Date(timeIntervalSince1970: 1_765_000_000); do { var tracker = ForegroundResumeTracker(); expect(!tracker.record(phase: .active, now: t0), "initial active does not resume"); expect(!tracker.record(phase: .inactive, now: t0.addingTimeInterval(1)), "going inactive does not resume"); expect(!tracker.record(phase: .background, now: t0.addingTimeInterval(2)), "going background does not resume"); expect(!tracker.record(phase: .inactive, now: t0.addingTimeInterval(3)), "returning via inactive does not resume early"); expect(tracker.record(phase: .active, now: t0.addingTimeInterval(3.2)), "iOS background->inactive->active triggers resume"); expect(!tracker.record(phase: .active, now: t0.addingTimeInterval(4)), "subsequent active does not retrigger") }
        do { var tracker = ForegroundResumeTracker(); expect(!tracker.record(phase: .background, now: t0), "direct background sets flag"); expect(tracker.record(phase: .active, now: t0.addingTimeInterval(1)), "direct background->active triggers resume"); expect(!tracker.record(phase: .active, now: t0.addingTimeInterval(2)), "flag cleared after resume") }; do { var tracker = ForegroundResumeTracker(); expect(!tracker.record(phase: .inactive, now: t0), "brief inactive start"); expect(!tracker.record(phase: .active, now: t0.addingTimeInterval(2)), "brief 2s inactive does not trigger resume") }; do { var tracker = ForegroundResumeTracker(); expect(!tracker.record(phase: .inactive, now: t0), "long inactive start"); expect(tracker.record(phase: .active, now: t0.addingTimeInterval(20)), "stale 20s inactive triggers resume"); expect(!tracker.record(phase: .active, now: t0.addingTimeInterval(21)), "stale inactive cleared after resume") }
    }
    private static func runSSECursorTests() {
        do {
            var cursor = SSECursorTracker(); expect(!cursor.observe(event: "bot_status", eventId: "ep1:50", payloadSeq: 50), "initial non-1 seq does not trigger resync"); expectEqual(cursor.lastEventId, "ep1:50", "stores initial eventId"); expectEqual(cursor.lastEpoch, "ep1", "stores initial epoch"); expectEqual(cursor.lastSeq, UInt64(50), "stores initial seq"); expect(!cursor.observe(event: "turn_chunk", eventId: "ep1:51", payloadSeq: 51), "contiguous +1 seq does not trigger resync"); expect(!cursor.observe(event: "message", eventId: "ep1:52", payloadSeq: 52), "second contiguous +1 does not trigger resync"); expect(cursor.observe(event: "bot_status", eventId: "ep1:55", payloadSeq: 55), "skipped seq 52->55 triggers resync"); expectEqual(cursor.lastEventId, "ep1:55", "advances eventId across gap"); expectEqual(cursor.lastSeq, UInt64(55), "advances lastSeq across gap"); expect(cursor.observe(event: "bot_status", eventId: "ep1:3", payloadSeq: 3), "regressed seq 55->3 triggers resync"); expectEqual(cursor.lastSeq, UInt64(3), "updates lastSeq on regression")
            expect(cursor.observe(event: "bot_status", eventId: "ep2:4", payloadSeq: 4), "epoch change triggers resync even with +1 seq"); expectEqual(cursor.lastEpoch, "ep2", "updates lastEpoch on epoch change"); expect(!cursor.observe(event: "resync_required", eventId: "ep3:120", payloadSeq: nil, payloadEpoch: "ep3", payloadLatestSeq: 120), "resync_required itself returns false"); expectEqual(cursor.lastEventId, "ep3:120", "resync_required updates lastEventId"); expectEqual(cursor.lastEpoch, "ep3", "resync_required updates lastEpoch"); expectEqual(cursor.lastSeq, UInt64(120), "resync_required updates lastSeq"); expect(!cursor.observe(event: "bot_status", eventId: "ep3:121", payloadSeq: 121), "next event after resync_required does not false-trigger")
        }
        do { var cursor = SSECursorTracker(); expect(!cursor.observe(event: "resync_required", eventId: "", payloadSeq: nil, payloadEpoch: "ep4", payloadLatestSeq: 0), "resync_required with payload fallback at seq 0"); expectEqual(cursor.lastEventId, "ep4:0", "payload fallback cursor at seq 0"); expect(!cursor.observe(event: "message", eventId: "ep4:1", payloadSeq: 1), "first event after seq 0 resync does not trigger") }
        do {
            var cursor = SSECursorTracker()
            cursor.seedFromBootstrap(eventCursor: "ep9:42", eventSeq: 42)
            expectEqual(cursor.lastEventId, "ep9:42", "bootstrap cursor seeds initial lastEventId")
            expectEqual(cursor.lastEpoch, "ep9", "bootstrap cursor seeds epoch")
            expectEqual(cursor.lastSeq, UInt64(42), "bootstrap cursor seeds seq")
            expect(!cursor.observe(event: "message", eventId: "ep9:43", payloadSeq: 43), "first SSE event after bootstrap cursor does not trigger resync")
        }
        do {
            var cursor = SSECursorTracker()
            cursor.seedFromBootstrap(eventCursor: "ep0:0", eventSeq: 0)
            expectEqual(cursor.lastEventId, "ep0:0", "cold-start bootstrap accepts <epoch>:0 cursor")
            expectEqual(cursor.lastEpoch, "ep0", "cold-start bootstrap stores epoch at seq 0")
            expectEqual(cursor.lastSeq, UInt64(0), "cold-start bootstrap keeps seq 0")
            expect(!cursor.observe(event: "message", eventId: "ep0:1", payloadSeq: 1), "first SSE event after <epoch>:0 does not trigger resync")
            cursor.seedFromBootstrap(eventCursor: "ep0:0", eventSeq: 0)
            expectEqual(cursor.lastEventId, "ep0:1", "stale <epoch>:0 bootstrap does not regress active cursor")
            cursor.seedFromBootstrap(eventCursor: "epNew:0", eventSeq: 0)
            expectEqual(cursor.lastEventId, "epNew:0", "new epoch at seq 0 updates cursor baseline")
        }
        do {
            // Reconnect/resume bootstrap cursor advancement + bootstrap floor replay drop.
            var stored = SSECursorTracker()
            expect(!stored.observe(event: "turn_chunk", eventId: "ep1:100", payloadSeq: 100), "pre-background cursor at ep1:100")
            var liveReader = stored

            // Resume/resync receives bootstrap snapshot at ep1:104.
            stored.seedFromBootstrap(eventCursor: "ep1:104", eventSeq: 104)
            expectEqual(stored.lastEventId, "ep1:104", "resume bootstrap advances stored lastEventId")
            expectEqual(stored.bootstrapFloorEpoch, "ep1", "resume bootstrap records floor epoch")
            expectEqual(stored.bootstrapFloorSeq, UInt64(104), "resume bootstrap records floor seq")

            // Already-running SSE reader syncs the newly seeded bootstrap cursor/floor.
            liveReader.syncBootstrapSeed(from: stored)
            expectEqual(liveReader.lastEventId, "ep1:104", "live reader advances cursor to bootstrap seed")
            expectEqual(liveReader.bootstrapFloorSeq, UInt64(104), "live reader receives bootstrap floor")
            expect(liveReader.isCoveredByBootstrapFloor(event: "turn_chunk", eventId: "ep1:101", payloadSeq: 101), "drops stale replay seq < bootstrapFloorSeq")
            expect(liveReader.isCoveredByBootstrapFloor(event: "bot_status", eventId: "ep1:104", payloadSeq: 104), "drops boundary replay seq == bootstrapFloorSeq")
            expect(!liveReader.isCoveredByBootstrapFloor(event: "ready", eventId: "ep1:101", payloadSeq: 101), "never drops ready frames")
            expect(!liveReader.isCoveredByBootstrapFloor(event: "resync_required", eventId: "ep1:101", payloadSeq: 101), "never drops resync_required frames")
            expect(!liveReader.isCoveredByBootstrapFloor(event: "message", eventId: "ep1:105", payloadSeq: 105), "allows post-bootstrap seq > bootstrapFloorSeq")
            expect(!liveReader.isCoveredByBootstrapFloor(event: "bot_status", eventId: "ep2:1", payloadSeq: 1), "does not drop frames from a different epoch")

            // Observing seq 105 right after dropping 101..104 must NOT false-trigger skip resync.
            expect(!liveReader.observe(event: "message", eventId: "ep1:105", payloadSeq: 105), "seq 105 after floor 104 is contiguous")
            stored.mergeObserved(from: liveReader)
            expectEqual(stored.lastEventId, "ep1:105", "mergeObserved advances stored cursor to 105")
            expectEqual(stored.bootstrapFloorSeq, UInt64(104), "mergeObserved preserves bootstrap floor")

            // Older reader merging back must NOT regress concurrently seeded bootstrap cursor.
            var staleReader = SSECursorTracker()
            _ = staleReader.observe(event: "turn_chunk", eventId: "ep1:102", payloadSeq: 102)
            stored.mergeObserved(from: staleReader)
            expectEqual(stored.lastEventId, "ep1:105", "older reader cannot regress stored cursor")
            expectEqual(stored.bootstrapFloorSeq, UInt64(104), "older reader cannot regress bootstrap floor")

            // Epoch-less seq-only fallback still drops <= floor.
            var seqOnly = SSECursorTracker()
            seqOnly.seedFromBootstrap(eventCursor: nil, eventSeq: 50)
            expect(seqOnly.isCoveredByBootstrapFloor(event: "turn_chunk", eventId: "", payloadSeq: 50), "seq-only floor drops payloadSeq <= 50")
            expect(!seqOnly.isCoveredByBootstrapFloor(event: "turn_chunk", eventId: "", payloadSeq: 51), "seq-only floor allows payloadSeq > 50")
        }
        expectEqual(MessageLoadRetryPolicy.delayNanoseconds(forAttempt: 0), 250_000_000, "retry attempt 0 backoff 250ms")
        expectEqual(MessageLoadRetryPolicy.delayNanoseconds(forAttempt: 1), 750_000_000, "retry attempt 1 backoff 750ms")
        expectEqual(MessageLoadRetryPolicy.delayNanoseconds(forAttempt: 2), 2_000_000_000, "retry attempt 2 backoff 2s")
        expectEqual(MessageLoadRetryPolicy.delayNanoseconds(forAttempt: 3), nil, "retry stops after maxRetries")
        expectEqual(MessageLoadRetryPolicy.delayNanoseconds(forAttempt: -1), nil, "negative attempt returns nil")
        expectEqual(EventStreamReconnectPolicy.initialDelaySeconds, 0.25, "SSE initial reconnect delay 250ms")
        expectEqual(EventStreamReconnectPolicy.nextDelay(after: 0.25), 0.45, "SSE backoff grows 1.8x from 250ms")
        expectEqual(EventStreamReconnectPolicy.nextDelay(after: 10.0), 12.0, "SSE backoff caps at 12s")
    }
    private static func runConnectionUXPolicyTests() {
        expectEqual(ConnectionBannerPolicy.delayMilliseconds(hasCachedContent: false), 800, "cold empty banner delay stays 800ms")
        expectEqual(ConnectionBannerPolicy.delayMilliseconds(hasCachedContent: true), 2_500, "cached content delays connecting banner to 2.5s")
        expectEqual(ConnectionBannerPolicy.silentReconnectGraceMilliseconds(isMeshOrTailcat: false), 2_500, "non-mesh silent reconnect grace stays 2.5s")
        expectEqual(ConnectionBannerPolicy.silentReconnectGraceMilliseconds(isMeshOrTailcat: true), 5_500, "mesh/tailcat silent reconnect grace extends to 5.5s")
        expect(ChatSyncIndicatorPolicy.shouldShowMessageLoader(isSyncingMessages: true, hasMessages: false), "empty thread shows message loader while syncing")
        expect(!ChatSyncIndicatorPolicy.shouldShowMessageLoader(isSyncingMessages: true, hasMessages: true), "loaded thread never shows bottom loading spinner")
        expect(!ChatSyncIndicatorPolicy.shouldShowMessageLoader(isSyncingMessages: false, hasMessages: false), "idle empty thread does not show loader")
        let t0 = Date(timeIntervalSince1970: 1_765_000_000)
        expect(!ForegroundFailoverPolicy.shouldTriggerFailover(consecutiveFailures: 1, isAppActive: true, hasActiveServer: true, isManagedMode: false, lastFailoverAt: nil, now: t0), "single SSE failure does not trigger failover")
        expect(ForegroundFailoverPolicy.shouldTriggerFailover(consecutiveFailures: 1, idleTimedOut: true, isAppActive: true, hasActiveServer: true, isManagedMode: false, lastFailoverAt: nil, now: t0), "single SSE idle timeout triggers fast silent power-off failover")
        expect(ForegroundFailoverPolicy.sseIdleTimeoutSeconds <= 12, "SSE idle timeout stays within fast failover budget")
        expect(ForegroundFailoverPolicy.shouldTriggerFailover(consecutiveFailures: 2, isAppActive: true, hasActiveServer: true, isManagedMode: false, lastFailoverAt: nil, now: t0), "2 consecutive foreground SSE failures trigger silent failover")
        expect(!ForegroundFailoverPolicy.shouldTriggerFailover(consecutiveFailures: 3, isAppActive: false, hasActiveServer: true, isManagedMode: false, lastFailoverAt: nil, now: t0), "backgrounded app does not trigger foreground failover")
        expect(!ForegroundFailoverPolicy.shouldTriggerFailover(consecutiveFailures: 3, isAppActive: true, hasActiveServer: true, isManagedMode: true, lastFailoverAt: nil, now: t0), "managed macOS mode does not trigger mobile failover")
        expect(!ForegroundFailoverPolicy.shouldTriggerFailover(consecutiveFailures: 3, isAppActive: true, hasActiveServer: true, isManagedMode: false, lastFailoverAt: t0, now: t0.addingTimeInterval(3)), "failover respects cooldown window")
        expect(ForegroundFailoverPolicy.shouldTriggerFailover(consecutiveFailures: 3, isAppActive: true, hasActiveServer: true, isManagedMode: false, lastFailoverAt: t0, now: t0.addingTimeInterval(10)), "failover allowed after cooldown expires")
    }
}
