import Foundation
import XCTest

/// Thresholds aligned with Apple WWDC Instruments Animation Hitches guidance
/// (Hitch Time Ratio: < 5 ms/s Good, 5-10 ms/s Acceptable, > 10 ms/s Hitchy).
struct HitchGateThresholds: Codable, Sendable {
    var minAvgFps: Double = 50.0
    var maxP95FrameMs: Double = 25.0
    var maxHitchRateMsPerSec: Double = 10.0
    var maxSingleFrameMs: Double = 80.0
    var maxJankPct: Double = 8.0

    static let standard = HitchGateThresholds()
}

/// Real display-link frame & hitch summary computed from `StreamTelemetryProbe` JSONL
/// (`meta.source == "displayLink"`) sliced to an exact interaction window `[startEpochMs, endEpochMs]`.
struct InteractionHitchReport: Codable, Sendable {
    let scenarioId: String
    let scenarioTitle: String
    let windowDurationSec: Double
    let nominalRefreshHz: Double
    let nominalFrameMs: Double
    let frameCount: Int
    let avgFps: Double
    let minHalfSecFps: Double
    let p50FrameMs: Double
    let p95FrameMs: Double
    let p99FrameMs: Double
    let maxFrameMs: Double
    let droppedFrames: Int
    let jankPct: Double
    let totalHitchMs: Double
    let hitchRateMsPerSec: Double
    let hitchesGt50ms: Int
    let hitchesGt100ms: Int
    let passedThresholds: Bool
    let thresholdViolations: [String]
}

private struct RawTelemetryLine: Decodable {
    let kind: String
    let frameDeltaMs: Double
    let meta: [String: String]?
}

enum FrameHitchAnalyzer {
    /// Parses `StreamTelemetryProbe` JSONL frames whose `meta["source"] == "displayLink"`
    /// and `meta["epochMs"]` fall inside `[startEpochMs, endEpochMs]`.
    static func analyze(
        telemetryFilePath: String,
        scenarioId: String,
        scenarioTitle: String,
        startEpochMs: Double,
        endEpochMs: Double,
        thresholds: HitchGateThresholds = .standard
    ) -> InteractionHitchReport {
        // Wait briefly for the app's background ioQueue auto-flush (fires every ~200ms)
        let waitDeadline = Date().addingTimeInterval(0.65)
        var samples: [(epochMs: Double, dtMs: Double, nominalMs: Double, hitchMs: Double)] = []
        while Date() < waitDeadline {
            samples = readWindowSamples(
                path: telemetryFilePath,
                startEpochMs: startEpochMs,
                endEpochMs: endEpochMs
            )
            if let last = samples.last, last.epochMs >= endEpochMs - 150 {
                break
            }
            Thread.sleep(forTimeInterval: 0.08)
        }
        // Final read after settle
        samples = readWindowSamples(
            path: telemetryFilePath,
            startEpochMs: startEpochMs,
            endEpochMs: endEpochMs
        )

        let windowSec = max(0.001, (endEpochMs - startEpochMs) / 1000.0)
        guard !samples.isEmpty else {
            return InteractionHitchReport(
                scenarioId: scenarioId,
                scenarioTitle: scenarioTitle,
                windowDurationSec: round2(windowSec),
                nominalRefreshHz: 60.0,
                nominalFrameMs: 16.67,
                frameCount: 0,
                avgFps: 0,
                minHalfSecFps: 0,
                p50FrameMs: 0,
                p95FrameMs: 0,
                p99FrameMs: 0,
                maxFrameMs: 0,
                droppedFrames: 0,
                jankPct: 0,
                totalHitchMs: 0,
                hitchRateMsPerSec: 0,
                hitchesGt50ms: 0,
                hitchesGt100ms: 0,
                passedThresholds: false,
                thresholdViolations: ["frameCount=0 (no CADisplayLink samples captured)"]
            )
        }

        let nominalSamples = samples.map(\.nominalMs).sorted()
        let nominalMs = nominalSamples[nominalSamples.count / 2]
        let nominalHz = nominalMs > 0 ? (1000.0 / nominalMs) : 60.0
        let dropThresholdMs = max(nominalMs * 1.5, 22.0)

        let deltas = samples.map(\.dtMs)
        let sortedDeltas = deltas.sorted()
        let totalFrameMs = deltas.reduce(0.0, +)
        let measuredSec = max(0.001, totalFrameMs / 1000.0)
        let avgFps = Double(deltas.count) / measuredSec

        let dropped = deltas.filter { $0 > dropThresholdMs }.count
        let jankCount = deltas.filter { $0 > 25.0 }.count
        let jankPct = (Double(jankCount) * 100.0) / Double(deltas.count)
        let hitchesGt50 = deltas.filter { $0 > 50.0 }.count
        let hitchesGt100 = deltas.filter { $0 > 100.0 }.count

        let totalHitchMs = samples.reduce(0.0) { acc, item in
            let computed = item.dtMs > dropThresholdMs ? max(0.0, item.dtMs - nominalMs) : 0.0
            return acc + max(item.hitchMs, computed)
        }
        let hitchRate = totalHitchMs / measuredSec

        // Worst 0.5s sliding window FPS
        var minHalfSecFps = avgFps
        var left = 0
        for right in 0..<samples.count {
            while left < right && (samples[right].epochMs - samples[left].epochMs) > 500.0 {
                left += 1
            }
            let spanSec = (samples[right].epochMs - samples[left].epochMs) / 1000.0
            if spanSec >= 0.40 && right > left {
                let winFps = Double(right - left) / spanSec
                if winFps < minHalfSecFps { minHalfSecFps = winFps }
            }
        }

        let p50 = percentile(sortedDeltas, 50)
        let p95 = percentile(sortedDeltas, 95)
        let p99 = percentile(sortedDeltas, 99)
        let maxMs = sortedDeltas.last ?? 0

        var violations: [String] = []
        if avgFps < thresholds.minAvgFps {
            violations.append(String(format: "avgFps=%.1f < %.1f", avgFps, thresholds.minAvgFps))
        }
        if p95 > thresholds.maxP95FrameMs {
            violations.append(String(format: "p95FrameMs=%.1f > %.1f", p95, thresholds.maxP95FrameMs))
        }
        if hitchRate > thresholds.maxHitchRateMsPerSec {
            violations.append(String(format: "hitchRate=%.1fms/s > %.1fms/s", hitchRate, thresholds.maxHitchRateMsPerSec))
        }
        if maxMs > thresholds.maxSingleFrameMs {
            violations.append(String(format: "maxFrameMs=%.1f > %.1f", maxMs, thresholds.maxSingleFrameMs))
        }
        if jankPct > thresholds.maxJankPct {
            violations.append(String(format: "jankPct=%.1f%% > %.1f%%", jankPct, thresholds.maxJankPct))
        }

        return InteractionHitchReport(
            scenarioId: scenarioId,
            scenarioTitle: scenarioTitle,
            windowDurationSec: round2(measuredSec),
            nominalRefreshHz: round2(nominalHz),
            nominalFrameMs: round2(nominalMs),
            frameCount: deltas.count,
            avgFps: round2(avgFps),
            minHalfSecFps: round2(minHalfSecFps),
            p50FrameMs: round2(p50),
            p95FrameMs: round2(p95),
            p99FrameMs: round2(p99),
            maxFrameMs: round2(maxMs),
            droppedFrames: dropped,
            jankPct: round2(jankPct),
            totalHitchMs: round2(totalHitchMs),
            hitchRateMsPerSec: round2(hitchRate),
            hitchesGt50ms: hitchesGt50,
            hitchesGt100ms: hitchesGt100,
            passedThresholds: violations.isEmpty,
            thresholdViolations: violations
        )
    }

    private static func readWindowSamples(
        path: String,
        startEpochMs: Double,
        endEpochMs: Double
    ) -> [(epochMs: Double, dtMs: Double, nominalMs: Double, hitchMs: Double)] {
        guard let data = try? Data(contentsOf: URL(fileURLWithPath: path)),
              let text = String(data: data, encoding: .utf8) else {
            return []
        }
        let decoder = JSONDecoder()
        var out: [(Double, Double, Double, Double)] = []
        for rawLine in text.split(separator: "\n") {
            guard let lineData = rawLine.data(using: .utf8),
                  let ev = try? decoder.decode(RawTelemetryLine.self, from: lineData),
                  ev.kind == "frame",
                  ev.frameDeltaMs > 0,
                  let meta = ev.meta,
                  meta["source"] == "displayLink",
                  let epochStr = meta["epochMs"],
                  let epochMs = Double(epochStr) else {
                continue
            }
            if epochMs >= startEpochMs && epochMs <= endEpochMs {
                let nominalMs = meta["nominalMs"].flatMap(Double.init) ?? 16.667
                let hitchMs = meta["hitchMs"].flatMap(Double.init) ?? 0.0
                out.append((epochMs, ev.frameDeltaMs, nominalMs, hitchMs))
            }
        }
        return out
    }

    private static func percentile(_ sorted: [Double], _ pct: Double) -> Double {
        guard !sorted.isEmpty else { return 0 }
        if sorted.count == 1 { return sorted[0] }
        let rank = Double(sorted.count - 1) * (pct / 100.0)
        let lo = Int(floor(rank))
        let hi = Int(ceil(rank))
        if lo == hi { return sorted[lo] }
        let weight = rank - Double(lo)
        return sorted[lo] * (1.0 - weight) + sorted[hi] * weight
    }

    private static func round2(_ v: Double) -> Double {
        (v * 100.0).rounded() / 100.0
    }
}

extension XCTestCase {
    /// Emits machine-parseable `PERF_BASELINE_JSON:` stdout line, attaches full JSON report
    /// to the XCResult bundle, and enforces either `baseline` (capture integrity only) or
    /// `strict` (hard FPS/Hitch threshold gate) assertions.
    func recordAndAssertHitchReport(_ report: InteractionHitchReport) {
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys]
        if let jsonData = try? encoder.encode(report),
           let jsonStr = String(data: jsonData, encoding: .utf8) {
            print("PERF_BASELINE_JSON: \(jsonStr)")
            let attachment = XCTAttachment(data: jsonData, uniformTypeIdentifier: "public.json")
            attachment.name = "\(report.scenarioId)_hitch_metrics.json"
            attachment.lifetime = .keepAlways
            add(attachment)
        }

        let summaryLine = String(
            format: "[%@] %@ | frames=%d dur=%.2fs avgFPS=%.1f min0.5sFPS=%.1f p50=%.1fms p95=%.1fms p99=%.1fms max=%.1fms jank=%.1f%% hitch=%.1fms/s (>50ms:%d >100ms:%d) status=%@",
            report.scenarioId,
            report.scenarioTitle,
            report.frameCount,
            report.windowDurationSec,
            report.avgFps,
            report.minHalfSecFps,
            report.p50FrameMs,
            report.p95FrameMs,
            report.p99FrameMs,
            report.maxFrameMs,
            report.jankPct,
            report.hitchRateMsPerSec,
            report.hitchesGt50ms,
            report.hitchesGt100ms,
            report.passedThresholds ? "PASS" : "BELOW_THRESHOLD(\(report.thresholdViolations.joined(separator: "; ")))"
        )
        print("PERF_SUMMARY: \(summaryLine)")

        // Always assert real CADisplayLink telemetry was actually captured
        XCTAssertGreaterThan(
            report.frameCount,
            5,
            "[\(report.scenarioId)] Expected CADisplayLink display frames to be recorded during interaction window, got \(report.frameCount)"
        )

        let assertMode = (ProcessInfo.processInfo.environment["PEBBLE_PERF_ASSERT_MODE"] ?? "baseline")
            .trimmingCharacters(in: .whitespacesAndNewlines)
            .lowercased()
        if assertMode == "strict" {
            XCTAssertTrue(
                report.passedThresholds,
                "[\(report.scenarioId)] Hitch/FPS threshold violated: \(report.thresholdViolations.joined(separator: ", ")) — \(summaryLine)"
            )
        }
    }
}
