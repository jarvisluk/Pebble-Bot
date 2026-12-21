import Foundation

struct QuotaChartPoint: Equatable {
    let x: Double
    let y: Double
}

struct QuotaCycleCurve: Equatable {
    let cycleStart: Date
    let cycleEnd: Date
    let elapsedSec: Double
    let elapsedFrac: Double
    let remainingCycleSec: Double
    let points: [QuotaChartPoint]
}

private let quotaResetJumpPct: Double = 1.5
private let quotaFutureClockSkewSec: Double = 300

func computeQuotaCycleCurve(
    history: [QuotaHistoryPoint]?,
    rem: Double,
    resetAt: Date?,
    windowSec: Double,
    now: Date
) -> QuotaCycleCurve {
    struct ParsedPt {
        let dt: Date
        let pct: Double
    }

    var parsed: [ParsedPt] = []
    var outOfOrder = false
    if let history, !history.isEmpty {
        parsed.reserveCapacity(history.count)
        for h in history {
            guard let dt = parseISO(h.ts), !h.remainingPercent.isNaN else { continue }
            let pct = max(0, min(100, h.remainingPercent))
            if let prev = parsed.last, dt < prev.dt {
                outOfOrder = true
            }
            parsed.append(ParsedPt(dt: dt, pct: pct))
        }
    }
    if outOfOrder {
        parsed.sort { $0.dt < $1.dt }
    }

    var clean: [ParsedPt] = []
    if !parsed.isEmpty {
        var cutIdx = 0
        var minSinceCut = parsed[0].pct
        for i in 1..<parsed.count {
            let cur = parsed[i].pct
            let prev = parsed[i - 1].pct
            if cur - prev >= quotaResetJumpPct || cur - minSinceCut >= quotaResetJumpPct {
                cutIdx = i
                minSinceCut = cur
            } else if cur < minSinceCut {
                minSinceCut = cur
            }
        }
        let sliced = Array(parsed[cutIdx...])
        let minHist = sliced.map(\.pct).min() ?? rem
        let lastHist = sliced.last?.pct ?? rem
        if rem - lastHist < quotaResetJumpPct && rem - minHist < quotaResetJumpPct {
            clean = sliced
        }
    }

    let cycleEnd: Date
    if let resetAt {
        cycleEnd = resetAt
    } else {
        let minAllowed = now.addingTimeInterval(-windowSec)
        let maxAllowed = now.addingTimeInterval(quotaFutureClockSkewSec)
        clean = clean.filter { $0.dt >= minAllowed && $0.dt <= maxAllowed }
        if rem >= 99.9 {
            cycleEnd = now.addingTimeInterval(windowSec)
        } else if let firstDt = clean.first?.dt, firstDt < now {
            let midStart = now.addingTimeInterval(-windowSec * 0.5)
            let inferredStart = max(minAllowed, min(firstDt, midStart))
            cycleEnd = inferredStart.addingTimeInterval(windowSec)
        } else {
            cycleEnd = now.addingTimeInterval(windowSec * 0.5)
        }
    }
    let cycleStart = cycleEnd.addingTimeInterval(-windowSec)
    let elapsedSec = max(windowSec * 0.02, min(windowSec, now.timeIntervalSince(cycleStart)))
    let elapsedFrac = max(0.02, min(1.0, elapsedSec / windowSec))
    let remainingCycleSec = max(0, cycleEnd.timeIntervalSince(now))

    let maxSampleDate = now.addingTimeInterval(quotaFutureClockSkewSec)
    var pts: [QuotaChartPoint] = [QuotaChartPoint(x: 0, y: 100)]
    for h in clean {
        if h.dt < cycleStart || h.dt > maxSampleDate { continue }
        let rawFx = h.dt.timeIntervalSince(cycleStart) / windowSec
        if rawFx < 0 { continue }
        let fx = max(0.005, min(elapsedFrac, rawFx))
        if let prev = pts.last {
            let fy = min(prev.y, max(rem, h.pct))
            if fx - prev.x >= 0.005 || abs(fy - prev.y) >= 0.5 {
                pts.append(QuotaChartPoint(x: fx, y: fy))
            }
        }
    }
    if let last = pts.last {
        if pts.count == 1 || abs(elapsedFrac - last.x) > 0.005 || abs(rem - last.y) > 0.2 {
            pts.append(QuotaChartPoint(x: elapsedFrac, y: rem))
        } else {
            pts[pts.count - 1] = QuotaChartPoint(x: elapsedFrac, y: rem)
        }
    }

    return QuotaCycleCurve(
        cycleStart: cycleStart,
        cycleEnd: cycleEnd,
        elapsedSec: elapsedSec,
        elapsedFrac: elapsedFrac,
        remainingCycleSec: remainingCycleSec,
        points: pts
    )
}
