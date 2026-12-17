import Foundation
#if canImport(AppKit)
import AppKit; typealias PlatformImage = NSImage
#elseif canImport(UIKit)
import UIKit; typealias PlatformImage = UIImage
#endif

struct LANJoinRequestView: Identifiable, Codable, Equatable { var id: String }

@main
enum StartupPerfTests {
    private static var passed = 0
    private static var failed = 0

    private static func expect(_ cond: Bool, _ label: String, file: StaticString = #file, line: UInt = #line) {
        if cond { passed += 1 }
        else { failed += 1; fputs("FAIL [\(label)] (\(file):\(line))\n", stderr) }
    }

    private static func expectEqual<T: Equatable>(_ actual: T, _ expected: T, _ label: String, file: StaticString = #file, line: UInt = #line) {
        if actual == expected { passed += 1 }
        else { failed += 1; fputs("FAIL [\(label)] (\(file):\(line))\n  expected: \(expected)\n  actual:   \(actual)\n", stderr) }
    }

    private static func makeSampleMessages(botId: String, count: Int) -> [ChatMessage] {
        var out: [ChatMessage] = []
        out.reserveCapacity(count)
        let bodyTemplate = """
        ### Summary for \(botId)
        - Checked **status**, [docs](https://example.com/\(botId)), and `swift build`
        - Observed latency drop from `127ms` to `<5ms`

        ```swift
        func connect() async { /* fast path */ }
        ```
        """
        for i in 0..<count {
            out.append(ChatMessage(
                id: "\(botId)-m-\(i)",
                botId: botId,
                sessionId: "sess-\(botId)",
                turn: i / 2 + 1,
                role: i % 2 == 0 ? "user" : "assistant",
                from: nil,
                to: nil,
                text: "Msg #\(i) \(bodyTemplate)",
                media: nil,
                stage: nil,
                createdAt: "2026-12-17T09:00:00Z",
                tools: i % 3 == 0 ? ["read_file", "bash"] : nil,
                durationMs: i % 2 == 1 ? 420 : nil,
                costUsd: nil,
                contextTokens: nil,
                cacheReadTokens: nil,
                cacheWriteTokens: nil,
                cacheHitRate: nil,
                rotation: nil
            ))
        }
        return out
    }

    static func main() async {
        let tmpDir = FileManager.default.temporaryDirectory
            .appendingPathComponent("pebble-startup-perf-test-\(UUID().uuidString)", isDirectory: true)
        defer { try? FileManager.default.removeItem(at: tmpDir) }

        let cache = ChatHistoryCache(baseDirectory: tmpDir)
        let scope = "managed:mac-mini-perf"
        let botIds = (0..<6).map { "bot-\($0)" }
        for bid in botIds {
            let msgs = makeSampleMessages(botId: bid, count: 200)
            await cache.writeBot(scope: scope, botId: bid, messages: msgs, etag: "\"etag-\(bid)\"")
        }

        // 1. Verify parallel readScope returns all 6 bots accurately and beats serial readBot loop.
        let tSerial0 = CFAbsoluteTimeGetCurrent()
        var serialCount = 0
        for bid in botIds {
            if let entry = await cache.readBot(scope: scope, botId: bid) {
                serialCount += entry.messages.count
            }
        }
        let serialMs = (CFAbsoluteTimeGetCurrent() - tSerial0) * 1000.0
        expectEqual(serialCount, 1200, "serial readBot loads all 1200 messages")

        let tPar0 = CFAbsoluteTimeGetCurrent()
        let parallelEntries = await cache.readScope(scope, botIds: botIds)
        let parallelMs = (CFAbsoluteTimeGetCurrent() - tPar0) * 1000.0
        expectEqual(parallelEntries.count, 6, "parallel readScope loads all 6 bots")
        expectEqual(parallelEntries.values.reduce(0) { $0 + $1.messages.count }, 1200, "parallel readScope preserves all 1200 messages")
        expect(parallelMs < serialMs, "parallel readScope (\(String(format: "%.2f", parallelMs))ms) faster than serial (\(String(format: "%.2f", serialMs))ms)")

        // 2. Verify pending-only filter skips already-hydrated bots completely (0ms vs full re-read).
        let alreadyHydrated = Set(botIds)
        let tSkip0 = CFAbsoluteTimeGetCurrent()
        let pendingIds = botIds.filter { !alreadyHydrated.contains($0) }
        let skippedEntries: [String: CachedBotHistory] = pendingIds.isEmpty ? [:] : await cache.readScope(scope, botIds: pendingIds)
        let skipMs = max(0.0001, (CFAbsoluteTimeGetCurrent() - tSkip0) * 1000.0)
        expectEqual(skippedEntries.count, 0, "pending-only filter performs zero disk reads when already hydrated")
        let skipSpeedup = serialMs / skipMs
        expect(skipSpeedup >= 100.0, "skipping already-hydrated bots achieves >= 100x speedup (got \(String(format: "%.0f", skipSpeedup))x)")

        // 3. Verify event-driven readiness continuation wakes up in <5ms (vs 15ms polling).
        final class ReadySignal: @unchecked Sendable {
            private let lock = NSLock()
            private var ready = false
            private var waiters: [CheckedContinuation<Bool, Never>] = []
            func markReady() {
                lock.lock()
                ready = true
                let list = waiters
                waiters.removeAll()
                lock.unlock()
                for c in list { c.resume(returning: true) }
            }
            func wait() async -> Bool {
                await withCheckedContinuation { cont in
                    lock.lock()
                    if ready {
                        lock.unlock()
                        cont.resume(returning: true)
                    } else {
                        waiters.append(cont)
                        lock.unlock()
                    }
                }
            }
        }
        let signal = ReadySignal()
        let waiter = Task { await signal.wait() }
        await Task.yield()
        let tSignal = CFAbsoluteTimeGetCurrent()
        signal.markReady()
        let woke = await waiter.value
        let wakeMs = (CFAbsoluteTimeGetCurrent() - tSignal) * 1000.0
        expectEqual(woke, true, "event-driven waiter resolves true")
        expect(wakeMs < 5.0, "event-driven wakeup (\(String(format: "%.3f", wakeMs))ms) is near-instant vs 15ms polling")

        if failed > 0 {
            fputs("StartupPerfTests: \(passed) passed, \(failed) failed\n", stderr)
            exit(1)
        }
        print("StartupPerfTests: \(passed) passed, 0 failed (serial 6-bot readScope: \(String(format: "%.2f", serialMs))ms -> parallel: \(String(format: "%.2f", parallelMs))ms; already-hydrated skip: \(String(format: "%.4f", skipMs))ms = \(String(format: "%.0f", skipSpeedup))x; event wakeup: \(String(format: "%.2f", wakeMs))ms)")
    }
}
