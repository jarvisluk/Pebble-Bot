import Foundation

@main
enum StreamTelemetryProbeTests {
    private static var passed = 0
    private static var failed = 0

    private static func expect(_ cond: Bool, _ label: String, file: StaticString = #file, line: UInt = #line) {
        if cond {
            passed += 1
        } else {
            failed += 1
            fputs("FAIL [\(label)] (\(file):\(line))\n", stderr)
        }
    }

    private static func expectEqual<T: Equatable>(
        _ actual: T,
        _ expected: T,
        _ label: String,
        file: StaticString = #file,
        line: UInt = #line
    ) {
        if actual == expected {
            passed += 1
        } else {
            failed += 1
            fputs("FAIL [\(label)] (\(file):\(line))\n  expected: \(expected)\n  actual:   \(actual)\n", stderr)
        }
    }

    private static func expectClose(
        _ actual: Double,
        _ expected: Double,
        tol: Double = 0.001,
        _ label: String,
        file: StaticString = #file,
        line: UInt = #line
    ) {
        if abs(actual - expected) <= tol {
            passed += 1
        } else {
            failed += 1
            fputs("FAIL [\(label)] (\(file):\(line))\n  expected: \(expected) ± \(tol)\n  actual:   \(actual)\n", stderr)
        }
    }

    static func main() {
        testDisabledZeroOverhead()
        testEnabledJSONLSchemaAndFlush()
        testRingBufferTruncation()
        testFrameDeltaStats()
        testEnvironmentPlatformFallback()

        if failed > 0 {
            fputs("StreamTelemetryProbeTests: \(passed) passed, \(failed) failed\n", stderr)
            exit(1)
        }
        print("StreamTelemetryProbeTests: \(passed) passed, 0 failed")
    }

    private static func makeTempPath(_ name: String) -> String {
        let dir = FileManager.default.temporaryDirectory
            .appendingPathComponent("pebble-streamlab-probe-tests-\(UUID().uuidString)", isDirectory: true)
        return dir.appendingPathComponent(name).path
    }

    private static func cleanup(_ path: String) {
        let dir = URL(fileURLWithPath: path).deletingLastPathComponent()
        try? FileManager.default.removeItem(at: dir)
    }

    private static func testDisabledZeroOverhead() {
        let p1 = StreamTelemetryProbe.fromEnvironment([:])
        expect(!p1.isEnabled, "empty env disables probe")
        expectEqual(p1.capacity, 0, "disabled probe allocates zero buffer capacity")
        expect(p1.outputPath == nil, "disabled probe has nil outputPath")

        let tempPath = makeTempPath("should-not-exist.jsonl")
        defer { cleanup(tempPath) }

        let p2 = StreamTelemetryProbe(outputPath: "   \n  ")
        expect(!p2.isEnabled, "whitespace outputPath disables probe")
        p2.recordFrame(deltaMs: 16.67, liveChars: 100, liveCharGain: 5)
        p2.recordHandoff(liveChars: 100, blankAfterLive: false, duplicate: false)
        p2.recordAnchor(id: "m1", topPx: 42.0, driftPx: 0.5)
        p2.recordError("boom")
        p2.flushSync()

        let stats = p2.snapshotStats()
        expectEqual(stats.totalRecorded, 0, "disabled probe records zero events")
        expectEqual(stats.bufferedCount, 0, "disabled probe buffers zero events")
        expectEqual(stats.droppedCount, 0, "disabled probe drops zero events")
        expectEqual(stats.frameSampleCount, 0, "disabled probe has zero frame samples")
        expect(!FileManager.default.fileExists(atPath: tempPath), "disabled probe writes no file")
    }

    private static func testEnabledJSONLSchemaAndFlush() {
        let path = makeTempPath("events.jsonl")
        defer { cleanup(path) }

        let env = [
            "PEBBLE_STREAMLAB_TELEMETRY_FILE": path,
            "PEBBLE_STREAMLAB_SCENARIO": "streaming_long_prose",
            "PEBBLE_STREAMLAB_RUN_ID": "run-42",
            "PEBBLE_STREAMLAB_PLATFORM": "macos",
        ]
        let probe = StreamTelemetryProbe.fromEnvironment(env)
        expect(probe.isEnabled, "env enables probe")
        expectEqual(probe.capacity, StreamTelemetryProbe.defaultCapacity, "default ring capacity is 8192")
        expectEqual(probe.scenario, "streaming_long_prose", "reads scenario env")
        expectEqual(probe.runId, "run-42", "reads runId env")
        expectEqual(probe.platform, "macos", "reads platform env")

        probe.recordFrame(deltaMs: 16.67, liveChars: 120, liveCharGain: 12, liveBubbleHeightPx: 88.5, longTaskMs: 4.2)
        probe.recordHandoff(liveChars: 120, blankAfterLive: false, duplicate: true, liveBubbleHeightPx: 90.0)
        probe.recordAnchor(id: "msg-9", topPx: 210.5, driftPx: 1.25)
        probe.recordError("sample-error")
        probe.flushSync()

        guard let raw = try? String(contentsOfFile: path, encoding: .utf8) else {
            expect(false, "output JSONL file exists and is readable")
            return
        }
        let lines = raw.split(separator: "\n").map(String.init)
        expectEqual(lines.count, 4, "writes 4 JSONL lines")

        let requiredKeys: Set<String> = [
            "schema", "platform", "scenario", "runId", "tsMonoMs", "kind",
            "frameDeltaMs", "liveChars", "liveCharGain", "liveBubbleHeightPx",
            "anchorId", "anchorTopPx", "anchorDriftPx", "duplicate",
            "blankAfterLive", "longTaskMs", "meta",
        ]

        for (idx, line) in lines.enumerated() {
            guard let data = line.data(using: .utf8),
                  let obj = (try? JSONSerialization.jsonObject(with: data)) as? [String: Any] else {
                expect(false, "line \(idx) is valid JSON object")
                continue
            }
            let keys = Set(obj.keys)
            expect(requiredKeys.isSubset(of: keys), "line \(idx) contains all schema keys")
            expectEqual(obj["schema"] as? String, "pebble.streamlab.v1", "line \(idx) schema version")
            expectEqual(obj["platform"] as? String, "macos", "line \(idx) platform")
            expectEqual(obj["scenario"] as? String, "streaming_long_prose", "line \(idx) scenario")
            expectEqual(obj["runId"] as? String, "run-42", "line \(idx) runId")
            expect((obj["tsMonoMs"] as? Double ?? -1) >= 0, "line \(idx) tsMonoMs non-negative")
        }

        let decoder = JSONDecoder()
        let decoded = lines.compactMap { try? decoder.decode(StreamTelemetryEvent.self, from: Data($0.utf8)) }
        expectEqual(decoded.count, 4, "all 4 lines decode as StreamTelemetryEvent")
        if decoded.count == 4 {
            expectEqual(decoded[0].kind, "frame", "event 0 kind=frame")
            expectClose(decoded[0].frameDeltaMs, 16.67, "event 0 frameDeltaMs")
            expectEqual(decoded[0].liveChars, 120, "event 0 liveChars")
            expectEqual(decoded[0].liveCharGain, 12, "event 0 liveCharGain")
            expectClose(decoded[0].liveBubbleHeightPx, 88.5, "event 0 liveBubbleHeightPx")
            expectClose(decoded[0].longTaskMs, 4.2, "event 0 longTaskMs")

            expectEqual(decoded[1].kind, "handoff", "event 1 kind=handoff")
            expectEqual(decoded[1].liveChars, 120, "event 1 liveChars")
            expectEqual(decoded[1].blankAfterLive, false, "event 1 blankAfterLive")
            expectEqual(decoded[1].duplicate, true, "event 1 duplicate")

            expectEqual(decoded[2].kind, "anchor", "event 2 kind=anchor")
            expectEqual(decoded[2].anchorId, "msg-9", "event 2 anchorId")
            expectClose(decoded[2].anchorTopPx, 210.5, "event 2 anchorTopPx")
            expectClose(decoded[2].anchorDriftPx, 1.25, "event 2 anchorDriftPx")

            expectEqual(decoded[3].kind, "error", "event 3 kind=error")
            expectEqual(decoded[3].meta["message"], "sample-error", "event 3 error message in meta")
        }

        // Flush empties buffer; second flush appends nothing; new record appends cleanly.
        probe.flushSync()
        probe.recordFrame(deltaMs: 33.33, liveChars: 130, liveCharGain: 10)
        probe.flushSync()

        if let rawAfter = try? String(contentsOfFile: path, encoding: .utf8) {
            let linesAfter = rawAfter.split(separator: "\n")
            expectEqual(linesAfter.count, 5, "subsequent flush appends new event")
        } else {
            expect(false, "re-reads JSONL file after append")
        }
    }

    private static func testRingBufferTruncation() {
        let path = makeTempPath("ring.jsonl")
        defer { cleanup(path) }

        let probe = StreamTelemetryProbe(outputPath: path, scenario: "ring", runId: "r1", platform: "macos", capacity: 5)
        for i in 1...8 {
            probe.recordFrame(deltaMs: Double(i), liveChars: i * 10, liveCharGain: 10)
        }

        let stats = probe.snapshotStats()
        expectEqual(stats.totalRecorded, 8, "totalRecorded tracks all 8 writes")
        expectEqual(stats.bufferedCount, 5, "bufferedCount capped at capacity 5")
        expectEqual(stats.droppedCount, 3, "droppedCount equals overflow 3")

        probe.flushSync()
        guard let raw = try? String(contentsOfFile: path, encoding: .utf8) else {
            expect(false, "ring JSONL exists")
            return
        }
        let decoder = JSONDecoder()
        let events = raw.split(separator: "\n").compactMap {
            try? decoder.decode(StreamTelemetryEvent.self, from: Data(String($0).utf8))
        }
        expectEqual(events.count, 5, "flushes exactly 5 newest events")
        expectEqual(events.map(\.frameDeltaMs), [4, 5, 6, 7, 8], "retains newest entries in FIFO order")
    }

    private static func testFrameDeltaStats() {
        let path = makeTempPath("stats.jsonl")
        defer { cleanup(path) }

        let probe = StreamTelemetryProbe(outputPath: path, scenario: "stats", runId: "r2", platform: "macos", capacity: 64)
        for d in [10.0, 16.0, 16.0, 20.0, 32.0, 40.0] {
            probe.recordFrame(deltaMs: d)
        }
        // Non-frame events should not distort frameDelta stats.
        probe.recordHandoff(liveChars: 50, blankAfterLive: false, duplicate: false)
        probe.recordAnchor(id: "a1", topPx: 0, driftPx: 0)

        let stats = probe.snapshotStats()
        expectEqual(stats.frameSampleCount, 6, "counts only frame samples with positive deltaMs")
        expectClose(stats.minFrameDeltaMs, 10.0, "min frameDeltaMs")
        expectClose(stats.maxFrameDeltaMs, 40.0, "max frameDeltaMs")
        expectClose(stats.avgFrameDeltaMs, 134.0 / 6.0, "avg frameDeltaMs")
        expectClose(stats.p95FrameDeltaMs, 40.0, "p95 frameDeltaMs for 6 samples")

        let probe2 = StreamTelemetryProbe(outputPath: path, scenario: "p95", runId: "r3", platform: "macos", capacity: 64)
        for i in 1...20 {
            probe2.recordFrame(deltaMs: Double(i))
        }
        let s2 = probe2.snapshotStats()
        expectEqual(s2.frameSampleCount, 20, "20 frame samples")
        expectClose(s2.minFrameDeltaMs, 1.0, "min is 1")
        expectClose(s2.maxFrameDeltaMs, 20.0, "max is 20")
        expectClose(s2.avgFrameDeltaMs, 10.5, "avg is 10.5")
        expectClose(s2.p95FrameDeltaMs, 19.0, "p95 of 1..20 is 19")
    }

    private static func testEnvironmentPlatformFallback() {
        let env = ["PEBBLE_STREAMLAB_TELEMETRY_FILE": "/tmp/pebble-streamlab-noop.jsonl"]
        let probe = StreamTelemetryProbe.fromEnvironment(env)
        #if os(macOS)
        expectEqual(probe.platform, "macos", "auto-detects macos platform")
        #else
        expect(probe.platform == "ios" || probe.platform == "ipad", "auto-detects ios/ipad platform")
        #endif
    }
}
