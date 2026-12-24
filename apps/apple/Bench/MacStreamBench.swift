#if os(macOS)
import AppKit
import Foundation
import QuartzCore
import SwiftUI

// MARK: - CLI Options

private struct BenchOptions {
    var outDir: String = "/tmp/pebble-macos-stream-bench"
    var theme: String = "dark"
    var lang: String = "zh-CN"
    var width: CGFloat = 940
    var height: CGFloat = 780
    var chunkIntervalMs: Int = 28
    var skipVisualPass: Bool = false
    var skipFpsPass: Bool = false
    var label: String = "run"

    static func parse(_ args: [String]) -> BenchOptions {
        var opts = BenchOptions()
        var i = 1
        while i < args.count {
            let arg = args[i]
            func nextVal() -> String? {
                guard i + 1 < args.count else { return nil }
                i += 1
                return args[i]
            }
            switch arg {
            case "--out":
                if let v = nextVal() { opts.outDir = v }
            case "--theme":
                if let v = nextVal() { opts.theme = v }
            case "--lang":
                if let v = nextVal() { opts.lang = v }
            case "--width":
                if let v = nextVal(), let n = Double(v) { opts.width = CGFloat(n) }
            case "--height":
                if let v = nextVal(), let n = Double(v) { opts.height = CGFloat(n) }
            case "--chunk-ms":
                if let v = nextVal(), let n = Int(v) { opts.chunkIntervalMs = max(8, n) }
            case "--label":
                if let v = nextVal() { opts.label = v }
            case "--skip-visual":
                opts.skipVisualPass = true
            case "--skip-fps":
                opts.skipFpsPass = true
            default:
                break
            }
            i += 1
        }
        return opts
    }
}

// MARK: - Telemetry & Report Models

private struct TextViewAnomaly: Codable {
    let checkpoint: String
    let textLength: Int
    let preview: String
    let boundsWidth: Double
    let boundsHeight: Double
    let usedWidth: Double
    let usedHeight: Double
    let containerWidth: Double
    let overflowHeight: Double
    let overflowWidth: Double
    let appliedKeyLength: Int
    let kind: String
}

private struct CheckpointAudit: Codable {
    let name: String
    let progressPct: Double
    let screenshotFile: String?
    let liveTextViewCount: Int
    let maxLiveTextHeight: Double
    let maxLiveTextWidth: Double
    let clippingCount: Int
    let maxOverflowHeight: Double
    let maxOverflowWidth: Double
    let scrollDocHeight: Double
    let scrollVisibleMaxY: Double
    let scrollDistToBottom: Double
    let anomalies: [TextViewAnomaly]
}

private struct FpsMetrics: Codable {
    let nominalRefreshHz: Double
    let nominalFrameMs: Double
    let durationSec: Double
    let totalFrames: Int
    let avgFps: Double
    let minWindowFps: Double
    let p50FrameMs: Double
    let p95FrameMs: Double
    let p99FrameMs: Double
    let maxFrameMs: Double
    let droppedFrames: Int
    let droppedFramePct: Double
    let framesOver16_7ms: Int
    let framesOver33_3ms: Int
    let framesOver50ms: Int
    let framesOver100ms: Int
    let periodicAuditSamples: Int
    let periodicClippingSamples: Int
    let periodicMaxOverflowHeight: Double
    let periodicMaxOverflowWidth: Double
    let heightShrinkEvents: Int
    let maxScrollDistToBottom: Double
}

private struct BenchReport: Codable {
    let label: String
    let timestamp: String
    let macOSVersion: String
    let theme: String
    let windowWidth: Double
    let windowHeight: Double
    let backingScaleFactor: Double
    let visualCheckpoints: [CheckpointAudit]
    let totalCheckpointClips: Int
    let fpsPass: FpsMetrics?
}

// MARK: - DisplayLink FPS Sampler

@MainActor
private final class DisplayLinkSampler: NSObject {
    private var link: CADisplayLink?
    private var timestamps: [CFTimeInterval] = []
    private var nominalDuration: CFTimeInterval = 1.0 / 60.0
    private var active = false

    func start(on window: NSWindow) {
        stop()
        timestamps.removeAll(keepingCapacity: true)
        timestamps.reserveCapacity(4096)
        active = true
        let dl = window.displayLink(target: self, selector: #selector(onDisplayLink(_:)))
        dl.add(to: .main, forMode: .common)
        self.link = dl
    }

    @objc private func onDisplayLink(_ sender: CADisplayLink) {
        guard active else { return }
        if sender.duration > 0.001 && sender.duration < 0.1 {
            nominalDuration = sender.duration
        }
        timestamps.append(sender.timestamp)
    }

    func stop() {
        active = false
        link?.invalidate()
        link = nil
    }

    func summarize(
        periodicSamples: Int,
        periodicClips: Int,
        periodicMaxOverflowH: Double,
        periodicMaxOverflowW: Double,
        heightShrinkEvents: Int,
        maxScrollDist: Double
    ) -> FpsMetrics {
        let nomMs = nominalDuration * 1000.0
        let nomHz = nominalDuration > 0 ? (1.0 / nominalDuration) : 60.0
        guard timestamps.count >= 2 else {
            return FpsMetrics(
                nominalRefreshHz: nomHz,
                nominalFrameMs: nomMs,
                durationSec: 0,
                totalFrames: timestamps.count,
                avgFps: 0,
                minWindowFps: 0,
                p50FrameMs: 0,
                p95FrameMs: 0,
                p99FrameMs: 0,
                maxFrameMs: 0,
                droppedFrames: 0,
                droppedFramePct: 0,
                framesOver16_7ms: 0,
                framesOver33_3ms: 0,
                framesOver50ms: 0,
                framesOver100ms: 0,
                periodicAuditSamples: periodicSamples,
                periodicClippingSamples: periodicClips,
                periodicMaxOverflowHeight: periodicMaxOverflowH,
                periodicMaxOverflowWidth: periodicMaxOverflowW,
                heightShrinkEvents: heightShrinkEvents,
                maxScrollDistToBottom: maxScrollDist
            )
        }

        let duration = max(0.001, timestamps.last! - timestamps.first!)
        var deltas: [Double] = []
        deltas.reserveCapacity(timestamps.count - 1)
        var dropped = 0
        var over16 = 0
        var over33 = 0
        var over50 = 0
        var over100 = 0
        let dropThresholdMs = max(nomMs * 1.5, 22.0)

        for idx in 1..<timestamps.count {
            let dtMs = max(0, (timestamps[idx] - timestamps[idx - 1]) * 1000.0)
            deltas.append(dtMs)
            if dtMs > dropThresholdMs { dropped += 1 }
            if dtMs > 16.7 { over16 += 1 }
            if dtMs > 33.3 { over33 += 1 }
            if dtMs > 50.0 { over50 += 1 }
            if dtMs > 100.0 { over100 += 1 }
        }

        let sorted = deltas.sorted()
        func percentile(_ p: Double) -> Double {
            guard !sorted.isEmpty else { return 0 }
            let idx = min(sorted.count - 1, max(0, Int(ceil(p * Double(sorted.count))) - 1))
            return sorted[idx]
        }

        // Compute worst 0.5s sliding window FPS
        var minWinFps = Double(deltas.count) / duration
        var left = 0
        for right in 0..<timestamps.count {
            while left < right && (timestamps[right] - timestamps[left]) > 0.5 {
                left += 1
            }
            let span = timestamps[right] - timestamps[left]
            if span >= 0.45 {
                let winFps = Double(right - left) / span
                if winFps < minWinFps { minWinFps = winFps }
            }
        }

        let avgFps = Double(deltas.count) / duration
        let droppedPct = deltas.isEmpty ? 0 : (Double(dropped) * 100.0 / Double(deltas.count))

        return FpsMetrics(
            nominalRefreshHz: nomHz,
            nominalFrameMs: nomMs,
            durationSec: duration,
            totalFrames: deltas.count,
            avgFps: avgFps,
            minWindowFps: minWinFps,
            p50FrameMs: percentile(0.50),
            p95FrameMs: percentile(0.95),
            p99FrameMs: percentile(0.99),
            maxFrameMs: sorted.last ?? 0,
            droppedFrames: dropped,
            droppedFramePct: droppedPct,
            framesOver16_7ms: over16,
            framesOver33_3ms: over33,
            framesOver50ms: over50,
            framesOver100ms: over100,
            periodicAuditSamples: periodicSamples,
            periodicClippingSamples: periodicClips,
            periodicMaxOverflowHeight: periodicMaxOverflowH,
            periodicMaxOverflowWidth: periodicMaxOverflowW,
            heightShrinkEvents: heightShrinkEvents,
            maxScrollDistToBottom: maxScrollDist
        )
    }
}

// MARK: - Streaming Scenario Script

private enum StreamStep {
    case thought(seq: Int, text: String)
    case tool(seq: Int, name: String)
    case proseChunk(segSeq: Int, delta: String, archivePrevSeg: LiveTurnSegment?)
    case pauseMs(Int)
}

private struct BenchScenarioFixture: Codable {
    let thoughtText: String
    let planStep1: String
    let planStep2: String
    let planFps: String
    let histUser1: String
    let histAssistant1: String
    let histUser2: String
    let segment1Text: String
    let segment2Text: String

    static func load(customPath: String? = nil) -> BenchScenarioFixture {
        let candidateURLs: [URL] = [
            customPath.map { URL(fileURLWithPath: $0) },
            Bundle.main.url(forResource: "stream_scenario_zh", withExtension: "json"),
            URL(fileURLWithPath: "apps/apple/Bench/stream_scenario_zh.json"),
        ].compactMap { $0 }

        for url in candidateURLs {
            if let data = try? Data(contentsOf: url),
               let decoded = try? JSONDecoder().decode(BenchScenarioFixture.self, from: data) {
                return decoded
            }
        }
        return BenchScenarioFixture(
            thoughtText: "Comparing macOS and iOS MarkdownText and HubMacSelectableTextView layout lifecycles...",
            planStep1: "Compare macOS TextKit layout and streaming pacing",
            planStep2: "Verify post-fix screenshots and FPS",
            planFps: "Pure FPS sampling pass",
            histUser1: "Please investigate macOS streaming rendering issues.",
            histAssistant1: "Setting up a real macOS streaming backtest harness with CADisplayLink FPS sampling and continuous screenshots.",
            histUser2: "Start the streaming backtest now.",
            segment1Text: "### 1. macOS Streaming Analysis\n\nComparing `iOS` and `macOS` rendering pipelines.\n\n```swift\nlet ok = true\n```",
            segment2Text: "### 2. Fix Summary\n\n1. Sync text before measuring.\n2. Guard `textContainer` width."
        )
    }
}

private struct BenchScenario {
    static let botId = "bench-macos-stream"
    static let fixture: BenchScenarioFixture = BenchScenarioFixture.load()
    static var segment1Text: String { fixture.segment1Text }
    static var segment2Text: String { fixture.segment2Text }

    static func historicalMessages() -> [ChatMessage] {
        [
            ChatMessage(
                id: "hist-u1",
                botId: botId,
                sessionId: "bench-sess",
                turn: 1,
                role: "user",
                from: "user",
                to: nil,
                text: fixture.histUser1,
                media: nil,
                stage: nil,
                createdAt: "2026-12-24T14:50:00Z",
                tools: nil,
                durationMs: nil,
                costUsd: nil,
                contextTokens: nil,
                cacheReadTokens: nil,
                cacheWriteTokens: nil,
                cacheHitRate: nil,
                rotation: nil,
                botReadAt: "2026-12-24T14:50:01Z"
            ),
            ChatMessage(
                id: "hist-a1",
                botId: botId,
                sessionId: "bench-sess",
                turn: 1,
                role: "assistant",
                from: "assistant",
                to: nil,
                text: fixture.histAssistant1,
                media: nil,
                stage: nil,
                createdAt: "2026-12-24T14:50:12Z",
                tools: ["read_file", "grep_search"],
                durationMs: 2450,
                costUsd: 0.012,
                contextTokens: 28400,
                cacheReadTokens: 21000,
                cacheWriteTokens: 1200,
                cacheHitRate: 0.74,
                rotation: nil
            ),
            ChatMessage(
                id: "hist-u2",
                botId: botId,
                sessionId: "bench-sess",
                turn: 2,
                role: "user",
                from: "user",
                to: nil,
                text: fixture.histUser2,
                media: nil,
                stage: nil,
                createdAt: "2026-12-24T14:55:00Z",
                tools: nil,
                durationMs: nil,
                costUsd: nil,
                contextTokens: nil,
                cacheReadTokens: nil,
                cacheWriteTokens: nil,
                cacheHitRate: nil,
                rotation: nil,
                botReadAt: "2026-12-24T14:55:01Z"
            ),
        ]
    }

    static func splitIntoTokenChunks(_ text: String) -> [String] {
        var chunks: [String] = []
        var idx = text.startIndex
        var step = 0
        while idx < text.endIndex {
            // Vary chunk length between 4 and 14 characters to mimic real SSE LLM token bursts
            let size = 4 + ((step * 7 + 3) % 11)
            let end = text.index(idx, offsetBy: size, limitedBy: text.endIndex) ?? text.endIndex
            chunks.append(String(text[idx..<end]))
            idx = end
            step += 1
        }
        return chunks
    }
}

// MARK: - View Hierarchy Inspector & Window Capture

@MainActor
private enum BenchInspector {
    static func collectTextViews(in root: NSView) -> [HubSelectableNSTextView] {
        var out: [HubSelectableNSTextView] = []
        func walk(_ v: NSView) {
            if let tv = v as? HubSelectableNSTextView {
                out.append(tv)
            }
            for sub in v.subviews { walk(sub) }
        }
        walk(root)
        return out
    }

    static func findPrimaryScrollView(in root: NSView) -> NSScrollView? {
        var best: NSScrollView?
        var bestArea: CGFloat = 0
        func walk(_ v: NSView) {
            if let sv = v as? NSScrollView {
                let area = sv.bounds.width * sv.bounds.height
                if area > bestArea {
                    bestArea = area
                    best = sv
                }
            }
            for sub in v.subviews { walk(sub) }
        }
        walk(root)
        return best
    }

    static func audit(window: NSWindow, checkpoint: String, progressPct: Double, screenshotFile: String?) -> CheckpointAudit {
        guard let root = window.contentView else {
            return CheckpointAudit(
                name: checkpoint,
                progressPct: progressPct,
                screenshotFile: screenshotFile,
                liveTextViewCount: 0,
                maxLiveTextHeight: 0,
                maxLiveTextWidth: 0,
                clippingCount: 0,
                maxOverflowHeight: 0,
                maxOverflowWidth: 0,
                scrollDocHeight: 0,
                scrollVisibleMaxY: 0,
                scrollDistToBottom: 0,
                anomalies: []
            )
        }

        let tvs = collectTextViews(in: root)
        var maxH: Double = 0
        var maxW: Double = 0
        var clipCount = 0
        var maxOverH: Double = 0
        var maxOverW: Double = 0
        var anomalies: [TextViewAnomaly] = []

        for tv in tvs {
            let b = tv.bounds
            let len = tv.textStorage?.length ?? 0
            if Double(b.height) > maxH { maxH = Double(b.height) }
            if Double(b.width) > maxW { maxW = Double(b.width) }
            guard len > 0, let lm = tv.layoutManager, let tc = tv.textContainer else { continue }
            // Inspect actual usedRect at the text view's CURRENT containerSize (without mutating!)
            let used = lm.usedRect(for: tc)
            let overH = Double(used.height - b.height)
            let overW = Double(used.width - b.width)
            let containerDiff = abs(Double(tc.containerSize.width - b.width))
            let collapsed = (b.width < 8 || b.height < 8)
            let keyLen = tv.appliedRenderKey?.textLength ?? -1

            var kind: String? = nil
            if collapsed {
                kind = "collapsed_frame"
            } else if overH > 2.5 {
                kind = "vertical_clip"
            } else if overW > 3.0 {
                kind = "horizontal_clip"
            } else if keyLen >= 0 && keyLen != len {
                kind = "key_length_mismatch"
            } else if used.height > 26 && containerDiff > 4.0 {
                kind = "container_width_mismatch"
            }

            if let kind {
                clipCount += 1
                if overH > maxOverH { maxOverH = overH }
                if overW > maxOverW { maxOverW = overW }
                let rawStr = tv.textStorage?.string ?? ""
                let preview = String(rawStr.prefix(48)).replacingOccurrences(of: "\n", with: "\\n")
                anomalies.append(TextViewAnomaly(
                    checkpoint: checkpoint,
                    textLength: len,
                    preview: preview,
                    boundsWidth: Double(b.width),
                    boundsHeight: Double(b.height),
                    usedWidth: Double(used.width),
                    usedHeight: Double(used.height),
                    containerWidth: Double(tc.containerSize.width),
                    overflowHeight: overH,
                    overflowWidth: overW,
                    appliedKeyLength: keyLen,
                    kind: kind
                ))
            }
        }

        var docH: Double = 0
        var visMaxY: Double = 0
        var distBottom: Double = 0
        if let sv = findPrimaryScrollView(in: root), let doc = sv.documentView {
            let vis = sv.documentVisibleRect
            let bottomInset = Double(sv.contentInsets.bottom)
            docH = Double(doc.bounds.height)
            if doc.isFlipped {
                visMaxY = Double(vis.maxY)
                distBottom = max(0, docH - (visMaxY - bottomInset))
            } else {
                visMaxY = Double(doc.bounds.height - vis.minY)
                distBottom = max(0, Double(vis.minY) + bottomInset)
            }
        }

        return CheckpointAudit(
            name: checkpoint,
            progressPct: progressPct,
            screenshotFile: screenshotFile,
            liveTextViewCount: tvs.count,
            maxLiveTextHeight: maxH,
            maxLiveTextWidth: maxW,
            clippingCount: clipCount,
            maxOverflowHeight: maxOverH,
            maxOverflowWidth: maxOverW,
            scrollDocHeight: docH,
            scrollVisibleMaxY: visMaxY,
            scrollDistToBottom: distBottom,
            anomalies: anomalies
        )
    }

    static func captureWindowPNG(window: NSWindow, isDark: Bool, to path: String) -> Bool {
        guard let contentView = window.contentView else { return false }
        let bounds = contentView.bounds
        guard bounds.width > 0, bounds.height > 0 else { return false }

        contentView.wantsLayer = true
        window.displayIfNeeded()

        guard let layer = contentView.layer else { return false }
        let scale: CGFloat = max(2.0, window.backingScaleFactor)
        let pxW = max(1, Int((bounds.width * scale).rounded()))
        let pxH = max(1, Int((bounds.height * scale).rounded()))

        guard let ctx = CGContext(
            data: nil,
            width: pxW,
            height: pxH,
            bitsPerComponent: 8,
            bytesPerRow: 0,
            space: CGColorSpaceCreateDeviceRGB(),
            bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue
        ) else {
            return false
        }

        // macOS 26/27 Liquid Glass scroll pockets inject CABackdropLayer / CAPortalLayer / VisualEffect
        // sublayers that render solid white under offscreen CALayer.render(in:). Temporarily hide only
        // those backdrop layers during the snapshot and restore immediately in the same transaction.
        var hiddenLayers: [CALayer] = []
        var savedMasks: [(CALayer, CALayer)] = []
        func sanitize(_ l: CALayer) {
            let cls = NSStringFromClass(type(of: l))
            if cls.contains("Backdrop") || cls.contains("Portal") || cls.contains("VisualEffect") {
                if !l.isHidden {
                    l.isHidden = true
                    hiddenLayers.append(l)
                }
            }
            if let m = l.mask, l.bounds.height > 150 {
                savedMasks.append((l, m))
                l.mask = nil
            }
            for sub in l.sublayers ?? [] { sanitize(sub) }
        }

        CATransaction.begin()
        CATransaction.setDisableActions(true)
        sanitize(layer)

        let bg = isDark
            ? CGColor(red: 0.08, green: 0.08, blue: 0.09, alpha: 1.0)
            : CGColor(red: 0.97, green: 0.97, blue: 0.98, alpha: 1.0)
        ctx.setFillColor(bg)
        ctx.fill(CGRect(x: 0, y: 0, width: pxW, height: pxH))

        if layer.isGeometryFlipped || contentView.isFlipped {
            ctx.translateBy(x: 0, y: CGFloat(pxH))
            ctx.scaleBy(x: scale, y: -scale)
        } else {
            ctx.scaleBy(x: scale, y: scale)
        }

        layer.render(in: ctx)

        for l in hiddenLayers { l.isHidden = false }
        for (l, m) in savedMasks { l.mask = m }
        CATransaction.commit()

        guard let cgImg = ctx.makeImage() else { return false }
        let rep = NSBitmapImageRep(cgImage: cgImg)
        guard let data = rep.representation(using: .png, properties: [:]) else {
            return false
        }
        do {
            try data.write(to: URL(fileURLWithPath: path), options: .atomic)
            return true
        } catch {
            fputs("[bench] failed writing PNG \(path): \(error)\n", stderr)
            return false
        }
    }
}

// MARK: - Bench Host SwiftUI Wrapper

private struct BenchChatHostView: View {
    let hub: HubStore
    let router: Router
    let botId: String
    let isDark: Bool

    var body: some View {
        let palette = Palette.resolved(dark: isDark)
        let scheme: ColorScheme = isDark ? .dark : .light
        NavigationStack {
            ChatView(botId: botId)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .tint(palette.accent)
        .buttonBorderShape(.capsule)
        .font(AppFont.font(.body))
        .environment(\.palette, palette)
        .environment(\.hubCompact, false)
        .environment(\.hubWindowVisible, true)
        .environment(\.colorScheme, scheme)
        .environment(hub)
        .environment(router)
    }
}

// MARK: - Main Bench Runner

@MainActor
private final class BenchController: NSObject, NSApplicationDelegate {
    private let opts: BenchOptions
    private var window: NSWindow?
    private var hub: HubStore!
    private var router: Router!

    init(opts: BenchOptions) {
        self.opts = opts
        super.init()
    }

    func applicationDidFinishLaunching(_ notification: Notification) {
        NSApp.setActivationPolicy(.regular)

        let fm = FileManager.default
        try? fm.createDirectory(atPath: opts.outDir, withIntermediateDirectories: true)

        let isDark = (opts.theme.lowercased() != "light")
        hub = HubStore(
            autoConnect: false,
            managedMode: false,
            ephemeralPrefs: true,
            initialThemePref: isDark ? "dark" : "light",
            initialLangPref: opts.lang
        )
        router = Router()

        seedInitialState(turnNum: 2)

        let hostView = NSHostingView(rootView: BenchChatHostView(
            hub: hub,
            router: router,
            botId: BenchScenario.botId,
            isDark: isDark
        ))

        let screenFrame = NSScreen.main?.visibleFrame ?? NSRect(x: 80, y: 80, width: 1440, height: 900)
        let originX = screenFrame.minX + max(20, (screenFrame.width - opts.width) / 2)
        let originY = screenFrame.minY + max(20, (screenFrame.height - opts.height) / 2)
        let win = NSWindow(
            contentRect: NSRect(x: originX, y: originY, width: opts.width, height: opts.height),
            styleMask: [.titled, .closable, .resizable, .miniaturizable],
            backing: .buffered,
            defer: false
        )
        win.title = "Pebble macOS Stream Bench (\(opts.label))"
        win.appearance = NSAppearance(named: isDark ? .darkAqua : .aqua)
        win.contentView = hostView
        win.isReleasedWhenClosed = false
        win.makeKeyAndOrderFront(nil)
        NSApp.activate(ignoringOtherApps: true)
        self.window = win

        Task { @MainActor in
            await self.runAllPasses()
        }
    }

    private func seedInitialState(turnNum: Int) {
        let botId = BenchScenario.botId
        let bot = BotStatus(
            id: botId,
            name: "Pebble Bench",
            tag: "macOS",
            description: "macOS streaming backtest",
            avatar: "pebble",
            color: "#3B82F6",
            workspace: nil,
            harness: "codex",
            model: "gpt-5.4",
            modelInherited: false,
            privateSessions: false,
            desktopTarget: nil,
            projectTarget: nil,
            browserMode: nil,
            permissionMode: nil,
            allowedProjects: nil,
            envRefs: nil,
            requiresBins: nil,
            setupCommand: nil,
            archivedSessions: 0,
            busy: false,
            compacting: false,
            supportsSteer: true,
            queued: 0,
            queueHeld: false,
            queuedItems: nil,
            session: nil,
            sessionContext: nil,
            liveTurn: nil,
            instructions: nil,
            latestStage: nil
        )
        hub.bots = [bot]
        hub.connState = .connected
        hub.online = false
        hub.msgs[botId] = BenchScenario.historicalMessages()
        hub.removeLiveTurn(botId)
        hub.setBotTool(botId, nil)
        hub.expandedLiveTurnIds.removeAll()
        router.selected = botId
        _ = turnNum
    }

    private func setBotBusy(_ busy: Bool) {
        if !hub.bots.isEmpty {
            var b = hub.bots[0]
            b.busy = busy
            hub.bots[0] = b
        }
    }

    private func runAllPasses() async {
        guard let win = window else {
            NSApp.terminate(nil)
            return
        }

        // Let initial ChatView layout and bottom scroll settle
        try? await Task.sleep(for: .milliseconds(600))
        win.displayIfNeeded()

        var visualAudits: [CheckpointAudit] = []
        if !opts.skipVisualPass {
            visualAudits = await runVisualStreamingPass(window: win)
        }

        var fpsMetrics: FpsMetrics? = nil
        if !opts.skipFpsPass {
            seedInitialState(turnNum: 3)
            try? await Task.sleep(for: .milliseconds(450))
            fpsMetrics = await runPureFpsPass(window: win)
        }

        let totalClips = visualAudits.reduce(0) { $0 + $1.clippingCount }
        let iso = ISO8601DateFormatter().string(from: Date())
        let report = BenchReport(
            label: opts.label,
            timestamp: iso,
            macOSVersion: ProcessInfo.processInfo.operatingSystemVersionString,
            theme: opts.theme,
            windowWidth: Double(win.contentView?.bounds.width ?? opts.width),
            windowHeight: Double(win.contentView?.bounds.height ?? opts.height),
            backingScaleFactor: Double(win.backingScaleFactor),
            visualCheckpoints: visualAudits,
            totalCheckpointClips: totalClips,
            fpsPass: fpsMetrics
        )

        writeReport(report)
        NSApp.terminate(nil)
    }

    private func runVisualStreamingPass(window: NSWindow) async -> [CheckpointAudit] {
        let botId = BenchScenario.botId
        let turnId = "bench-turn-visual"
        let startedAt = Int64(Date().timeIntervalSince1970 * 1000)
        var audits: [CheckpointAudit] = []

        func captureCheckpoint(_ name: String, pct: Double) {
            let file = "\(name).png"
            let path = (opts.outDir as NSString).appendingPathComponent(file)
            let isDark = (opts.theme.lowercased() != "light")
            // Flush current frame display first so audit inspects the exact post-layout/post-sizeThatFits
            // state that the user sees on screen, then capture the PNG.
            window.displayIfNeeded()
            let audit = BenchInspector.audit(window: window, checkpoint: name, progressPct: pct, screenshotFile: file)
            _ = BenchInspector.captureWindowPNG(window: window, isDark: isDark, to: path)
            audits.append(audit)
        }

        setBotBusy(true)

        // Phase 1: Thought + Tool burst
        var live = LiveTurn(
            turnId: turnId,
            sessionId: "bench-sess",
            turn: 2,
            startedAt: startedAt,
            steps: [LiveTurnStep(seq: 1, kind: "tool", tool: "read_file:PlatformMarkdownSelection.swift", createdAt: startedAt + 10, order: 1)],
            tools: ["read_file:PlatformMarkdownSelection.swift"],
            toolCount: 1,
            lastTool: "read_file:PlatformMarkdownSelection.swift",
            text: nil,
            segmentSeq: 1,
            interimKind: "thought",
            interimText: BenchScenario.fixture.thoughtText,
            interimOrder: 2,
            segments: nil,
            plan: LiveTurnPlan(done: 1, total: 4, current: BenchScenario.fixture.planStep1)
        )
        hub.setLiveTurn(botId, live)
        hub.setBotTool(botId, "read_file:PlatformMarkdownSelection.swift")
        try? await Task.sleep(for: .milliseconds(220))
        captureCheckpoint("00_start", pct: 0)

        // Add 2 more tool steps before prose starts
        live.steps?.append(LiveTurnStep(seq: 2, kind: "tool", tool: "grep_search:sizeThatFits", createdAt: startedAt + 80, order: 3))
        live.steps?.append(LiveTurnStep(seq: 3, kind: "tool", tool: "read_file:LiveTurnCardView.swift", createdAt: startedAt + 140, order: 4))
        live.tools = ["read_file:PlatformMarkdownSelection.swift", "grep_search:sizeThatFits", "read_file:LiveTurnCardView.swift"]
        live.toolCount = 3
        live.lastTool = "read_file:LiveTurnCardView.swift"
        let archivedThought = LiveTurnSegment(seq: 1, kind: "thought", text: live.interimText ?? "", createdAt: startedAt + 20, order: 2)
        live.segments = [archivedThought]
        live.segmentSeq = 2
        live.interimKind = "prose"
        live.interimOrder = 5
        live.interimText = ""
        hub.setLiveTurn(botId, live)
        try? await Task.sleep(for: .milliseconds(80))

        // Phase 2 & 3: Stream Segment 1 (headings + Chinese paragraphs + inline code + Swift code block + table + quote)
        let chunks1 = BenchScenario.splitIntoTokenChunks(BenchScenario.segment1Text)
        let chunks2 = BenchScenario.splitIntoTokenChunks(BenchScenario.segment2Text)
        let totalChunks = chunks1.count + chunks2.count

        var acc1 = ""
        var sentCount = 0
        var captured10 = false
        var captured25 = false
        var captured40 = false
        var captured50 = false

        for chunk in chunks1 {
            acc1 += chunk
            sentCount += 1
            live.interimText = acc1
            live.text = acc1
            hub.setLiveTurn(botId, live)
            try? await Task.sleep(for: .milliseconds(opts.chunkIntervalMs))

            let pct = Double(sentCount) * 100.0 / Double(totalChunks)
            if !captured10 && pct >= 10 {
                captured10 = true
                captureCheckpoint("01_10pct", pct: pct)
            } else if !captured25 && pct >= 25 {
                captured25 = true
                captureCheckpoint("02_25pct", pct: pct)
            } else if !captured40 && pct >= 40 {
                captured40 = true
                captureCheckpoint("03_40pct", pct: pct)
            } else if !captured50 && pct >= 55 {
                captured50 = true
                captureCheckpoint("04_50pct", pct: pct)
            }
        }

        // Wait briefly for StreamDripPacer to catch up on segment 1
        try? await Task.sleep(for: .milliseconds(350))

        // Phase 4: Tool burst splitting Segment 1 and Segment 2
        let archivedSeg1 = LiveTurnSegment(seq: 2, kind: "prose", text: acc1, createdAt: startedAt + 2000, order: 5)
        live.segments = [archivedThought, archivedSeg1]
        live.steps?.append(LiveTurnStep(seq: 4, kind: "tool", tool: "run_command:swiftc macos-stream-bench", createdAt: startedAt + 2200, order: 6))
        live.steps?.append(LiveTurnStep(seq: 5, kind: "tool", tool: "edit_file:PlatformMarkdownSelection.swift", createdAt: startedAt + 2400, order: 7))
        live.toolCount = 5
        live.lastTool = "edit_file:PlatformMarkdownSelection.swift"
        live.plan = LiveTurnPlan(done: 3, total: 4, current: BenchScenario.fixture.planStep2)
        live.segmentSeq = 3
        live.interimKind = "prose"
        live.interimOrder = 8
        live.interimText = ""
        hub.setLiveTurn(botId, live)
        hub.setBotTool(botId, "edit_file:PlatformMarkdownSelection.swift")
        try? await Task.sleep(for: .milliseconds(160))

        // Phase 5: Stream Segment 2 (numbered list + task list + bash code block + conclusion)
        var acc2 = ""
        var captured75 = false
        var burstCaptured = 0

        for chunk in chunks2 {
            acc2 += chunk
            sentCount += 1
            live.interimText = acc2
            live.text = acc1 + "\n\n" + acc2
            hub.setLiveTurn(botId, live)
            try? await Task.sleep(for: .milliseconds(opts.chunkIntervalMs))

            let pct = Double(sentCount) * 100.0 / Double(totalChunks)
            if !captured75 && pct >= 75 {
                captured75 = true
                captureCheckpoint("05_75pct", pct: pct)
            } else if pct >= 82 && burstCaptured < 4 && (sentCount % 4 == 0) {
                captureCheckpoint("06_burst_\(burstCaptured)", pct: pct)
                burstCaptured += 1
            }
        }

        // Let StreamDripPacer finish dripping 100% of the final tokens while STILL in LiveTurnCardView!
        // This explicitly exposes any final-chunk stuck-height clipping bug.
        try? await Task.sleep(for: .milliseconds(1000))
        captureCheckpoint("07_done_live", pct: 100)

        // Phase 6: Finalize into settled assistant MessageBubble
        let finalMsg = ChatMessage(
            id: "bench-final-visual",
            botId: botId,
            sessionId: "bench-sess",
            turn: 2,
            role: "assistant",
            from: "assistant",
            to: nil,
            text: acc1 + "\n\n" + acc2,
            media: nil,
            stage: nil,
            createdAt: "2026-12-24T14:56:00Z",
            tools: live.tools,
            durationMs: 4200,
            costUsd: 0.028,
            outputTokens: 640,
            contextTokens: 32500,
            cacheReadTokens: 24000,
            cacheWriteTokens: 1500,
            cacheHitRate: 0.78,
            rotation: nil
        )
        hub.removeLiveTurn(botId)
        hub.setBotTool(botId, nil)
        setBotBusy(false)
        hub.pushIncoming(botId, finalMsg)
        try? await Task.sleep(for: .milliseconds(450))
        captureCheckpoint("08_done_final", pct: 100)

        return audits
    }

    private func runPureFpsPass(window: NSWindow) async -> FpsMetrics {
        let botId = BenchScenario.botId
        let turnId = "bench-turn-fps"
        let startedAt = Int64(Date().timeIntervalSince1970 * 1000)

        let sampler = DisplayLinkSampler()
        var periodicSamples = 0
        var periodicClips = 0
        var maxOverH: Double = 0
        var maxOverW: Double = 0
        var prevMaxTextH: Double = 0
        var heightShrinkEvents = 0
        var maxScrollDist: Double = 0

        func sampleGeometry(_ tag: String) {
            let audit = BenchInspector.audit(window: window, checkpoint: tag, progressPct: 0, screenshotFile: nil)
            periodicSamples += 1
            if audit.clippingCount > 0 { periodicClips += 1 }
            if audit.maxOverflowHeight > maxOverH { maxOverH = audit.maxOverflowHeight }
            if audit.maxOverflowWidth > maxOverW { maxOverW = audit.maxOverflowWidth }
            if audit.scrollDistToBottom > maxScrollDist { maxScrollDist = audit.scrollDistToBottom }
            if prevMaxTextH > 20 && audit.maxLiveTextHeight > 0 && audit.maxLiveTextHeight + 6.0 < prevMaxTextH {
                heightShrinkEvents += 1
            }
            if audit.maxLiveTextHeight > prevMaxTextH {
                prevMaxTextH = audit.maxLiveTextHeight
            }
        }

        setBotBusy(true)
        sampler.start(on: window)

        var live = LiveTurn(
            turnId: turnId,
            sessionId: "bench-sess",
            turn: 3,
            startedAt: startedAt,
            steps: [
                LiveTurnStep(seq: 1, kind: "tool", tool: "read_file:PlatformMarkdownSelection.swift", createdAt: startedAt + 10, order: 1),
                LiveTurnStep(seq: 2, kind: "tool", tool: "grep_search:sizeThatFits", createdAt: startedAt + 30, order: 2),
            ],
            tools: ["read_file:PlatformMarkdownSelection.swift", "grep_search:sizeThatFits"],
            toolCount: 2,
            lastTool: "grep_search:sizeThatFits",
            text: nil,
            segmentSeq: 1,
            interimKind: "prose",
            interimText: "",
            interimOrder: 3,
            segments: nil,
            plan: LiveTurnPlan(done: 1, total: 3, current: BenchScenario.fixture.planFps)
        )
        hub.setLiveTurn(botId, live)

        let chunks1 = BenchScenario.splitIntoTokenChunks(BenchScenario.segment1Text)
        let chunks2 = BenchScenario.splitIntoTokenChunks(BenchScenario.segment2Text)

        var acc1 = ""
        for (idx, chunk) in chunks1.enumerated() {
            acc1 += chunk
            live.interimText = acc1
            live.text = acc1
            hub.setLiveTurn(botId, live)
            try? await Task.sleep(for: .milliseconds(opts.chunkIntervalMs))
            if idx % 6 == 0 { sampleGeometry("fps-seg1-\(idx)") }
        }

        try? await Task.sleep(for: .milliseconds(250))
        sampleGeometry("fps-seg1-end")

        // Tool burst + Segment 2
        let archived1 = LiveTurnSegment(seq: 1, kind: "prose", text: acc1, createdAt: startedAt + 2000, order: 3)
        live.segments = [archived1]
        live.steps?.append(LiveTurnStep(seq: 3, kind: "tool", tool: "run_command:go test ./internal/nativecheck", createdAt: startedAt + 2100, order: 4))
        live.toolCount = 3
        live.lastTool = "run_command:go test ./internal/nativecheck"
        live.segmentSeq = 2
        live.interimKind = "prose"
        live.interimOrder = 5
        live.interimText = ""
        hub.setLiveTurn(botId, live)
        prevMaxTextH = 0

        var acc2 = ""
        for (idx, chunk) in chunks2.enumerated() {
            acc2 += chunk
            live.interimText = acc2
            live.text = acc1 + "\n\n" + acc2
            hub.setLiveTurn(botId, live)
            try? await Task.sleep(for: .milliseconds(opts.chunkIntervalMs))
            if idx % 6 == 0 { sampleGeometry("fps-seg2-\(idx)") }
        }

        try? await Task.sleep(for: .milliseconds(450))
        sampleGeometry("fps-seg2-end")

        sampler.stop()
        hub.removeLiveTurn(botId)
        setBotBusy(false)

        return sampler.summarize(
            periodicSamples: periodicSamples,
            periodicClips: periodicClips,
            periodicMaxOverflowH: maxOverH,
            periodicMaxOverflowW: maxOverW,
            heightShrinkEvents: heightShrinkEvents,
            maxScrollDist: maxScrollDist
        )
    }

    private func writeReport(_ report: BenchReport) {
        let jsonPath = (opts.outDir as NSString).appendingPathComponent("report.json")
        let txtPath = (opts.outDir as NSString).appendingPathComponent("report.txt")

        let encoder = JSONEncoder()
        encoder.outputFormatting = [.prettyPrinted, .sortedKeys]
        if let data = try? encoder.encode(report) {
            try? data.write(to: URL(fileURLWithPath: jsonPath), options: .atomic)
        }

        var lines: [String] = []
        lines.append("=== Pebble macOS Streaming Rendering Backtest (\(report.label)) ===")
        lines.append("macOS: \(report.macOSVersion) | Theme: \(report.theme) | Window: \(Int(report.windowWidth))x\(Int(report.windowHeight)) @\(String(format: "%.1f", report.backingScaleFactor))x")
        lines.append("")
        lines.append("--- Visual Checkpoints (\(report.visualCheckpoints.count)) ---")
        for cp in report.visualCheckpoints {
            let clipFlag = cp.clippingCount > 0 ? "CLIP(\(cp.clippingCount), maxOverH=\(String(format: "%.1f", cp.maxOverflowHeight))pt, maxOverW=\(String(format: "%.1f", cp.maxOverflowWidth))pt)" : "OK"
            lines.append(String(
                format: "  %-14s %5.1f%% | textViews=%d maxH=%6.1f | scrollDistBottom=%5.1f | %s",
                (cp.name as NSString).utf8String!,
                cp.progressPct,
                cp.liveTextViewCount,
                cp.maxLiveTextHeight,
                cp.scrollDistToBottom,
                (clipFlag as NSString).utf8String!
            ))
            for a in cp.anomalies {
                lines.append("    ! [\(a.kind)] len=\(a.textLength) keyLen=\(a.appliedKeyLength) bounds=\(Int(a.boundsWidth))x\(Int(a.boundsHeight)) used=\(Int(a.usedWidth))x\(Int(a.usedHeight)) containerW=\(Int(a.containerWidth)) overH=\(String(format: "%.1f", a.overflowHeight)) overW=\(String(format: "%.1f", a.overflowWidth)) preview=\"\(a.preview)\"")
            }
        }
        lines.append("Total checkpoint clipping/layout anomalies: \(report.totalCheckpointClips)")
        if let fps = report.fpsPass {
            lines.append("")
            lines.append("--- Pure Streaming FPS Pass (CADisplayLink) ---")
            lines.append(String(format: "  Nominal Refresh:   %.1f Hz (%.2f ms/frame)", fps.nominalRefreshHz, fps.nominalFrameMs))
            lines.append(String(format: "  Duration / Frames: %.2f s / %d frames", fps.durationSec, fps.totalFrames))
            lines.append(String(format: "  Avg FPS:           %.2f fps", fps.avgFps))
            lines.append(String(format: "  Min 500ms FPS:     %.2f fps", fps.minWindowFps))
            lines.append(String(format: "  Frame Time (ms):   P50=%.2f | P95=%.2f | P99=%.2f | Max=%.2f", fps.p50FrameMs, fps.p95FrameMs, fps.p99FrameMs, fps.maxFrameMs))
            lines.append(String(format: "  Dropped Frames:    %d (%.2f%%)", fps.droppedFrames, fps.droppedFramePct))
            lines.append(String(format: "  Main-Thread Hitch: >16.7ms=%d | >33.3ms=%d | >50ms=%d | >100ms=%d", fps.framesOver16_7ms, fps.framesOver33_3ms, fps.framesOver50ms, fps.framesOver100ms))
            lines.append(String(format: "  Periodic Layout:   samples=%d | clipped=%d | maxOverH=%.1fpt | maxOverW=%.1fpt | shrinkEvents=%d | maxScrollDist=%.1fpt", fps.periodicAuditSamples, fps.periodicClippingSamples, fps.periodicMaxOverflowHeight, fps.periodicMaxOverflowWidth, fps.heightShrinkEvents, fps.maxScrollDistToBottom))
        }

        let summary = lines.joined(separator: "\n") + "\n"
        try? summary.write(toFile: txtPath, atomically: true, encoding: .utf8)
        print(summary)
    }
}

@main
enum MacStreamBenchMain {
    @MainActor
    static func main() {
        let opts = BenchOptions.parse(CommandLine.arguments)
        let app = NSApplication.shared
        let delegate = BenchController(opts: opts)
        app.delegate = delegate
        app.run()
    }
}
#endif
