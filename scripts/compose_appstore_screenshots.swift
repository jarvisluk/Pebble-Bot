import AppKit
import CoreGraphics
import Foundation
import ImageIO
import UniformTypeIdentifiers

// ============================================================================
// Pebble Desktop App Store & Showcase Asset Composer — Scheme 1 (Locked)
// - Notion-style Monumental Bleed Minimal (#FFFFFF / #FAFAFA quiet monochrome)
// - Official 7 curated pebble-kit presets (exact PebbleCore.swift geometry,
//   zero random seeds, canonical resting pose, zero mood distortion)
// - Unified 1–2 word ALL CAPS Eyebrow + left-aligned 1-line Headline & Subtitle
// - 0° upright authentic Apple official hardware frames (~88% wide bottom-bleed;
//   P3 / T3 flipped to top-bleed device + bottom typography for visual rhythm)
// - True bilingual separation (zh-Hans + en-US, 17 slides × 2 = 34 RGB PNGs)
// ============================================================================

// MARK: - Official PebbleCore Geometry (Exact Port from pebble-kit/PebbleCore.swift)

let pebbleLegacySeeds: [String: String] = [
    "pebble-1": "pebble-v6",
    "pebble-2": "pebble-v37",
    "pebble-3": "pebble-v30",
    "pebble-4": "pebble-v11",
    "pebble-5": "pebble-v21",
    "pebble-6": "pebble-v17",
    "pebble-7": "pebble-v15",
]

let pebblePaletteHex: [String: UInt32] = [
    "pebble-1": 0x5B8BB5,
    "pebble-2": 0x7AAA98,
    "pebble-3": 0xD9774B,
    "pebble-4": 0x9A7BC0,
    "pebble-5": 0x7FA14A,
    "pebble-6": 0xE0A23A,
    "pebble-7": 0xC4605E,
]

func pebbleHash(_ s: String) -> UInt32 {
    var h: UInt32 = 2166136261
    for c in s.unicodeScalars {
        h = (h ^ c.value) &* 16777619
    }
    return h
}

struct PebbleRandom {
    private var a: UInt32
    init(seed: UInt32) { a = seed }
    mutating func next() -> Double {
        a = a &+ 0x6d2b79f5
        var t = a
        t = (t ^ (t >> 15)) &* (t | 1)
        t ^= t &+ ((t ^ (t >> 7)) &* (t | 61))
        return Double(t ^ (t >> 14)) / 4294967296.0
    }
}

enum PebbleShape {
    static func radius(_ n: Int) -> Double {
        switch n {
        case 4: return 49
        case 5: return 46
        default: return 45
        }
    }
    static let radialJitter = 0.7
    static let angleJitter = 0.45
    static let maxAspect = 1.25
    static let area = 4223.0
    static let curveSteps = 16
}

struct PebblePoint { var x: Double; var y: Double }
struct PebbleCorner { var ax: Double; var ay: Double; var vx: Double; var vy: Double; var bx: Double; var by: Double }
struct PebbleEye { var x: Double; var y: Double; var width: Double; var height: Double; var rx: Double; var cx: Double; var cy: Double; var lean: Double }
struct PebbleParams {
    var n: Int
    var outline: [PebblePoint]
    var corner: Double
    var tilt: Double
    var side: Double
}
struct PebbleFrame {
    var corners: [PebbleCorner]
    var bodyRotDeg: Double
    var eyes: [PebbleEye]
}

func pebbleLerp(_ a: Double, _ b: Double, _ t: Double) -> Double { a + (b - a) * t }

func pickSides(_ q: Double) -> Int {
    if q < 0.6 { return 4 }
    if q < 0.85 { return 5 }
    return 6
}

func smoothCorner(_ n: Int, _ corner: Double) -> Double {
    if n == 5 { return corner + (0.5 - corner) * 0.6 }
    if n == 6 { return 0.5 }
    return corner
}

func cornersOf(_ v: [PebblePoint], _ c: Double) -> [PebbleCorner] {
    let n = v.count
    return v.indices.map { i in
        let p = v[i]
        let prev = v[(i - 1 + n) % n]
        let next = v[(i + 1) % n]
        return PebbleCorner(
            ax: p.x + (prev.x - p.x) * c,
            ay: p.y + (prev.y - p.y) * c,
            vx: p.x, vy: p.y,
            bx: p.x + (next.x - p.x) * c,
            by: p.y + (next.y - p.y) * c
        )
    }
}

func curvePoints(_ v: [PebblePoint], _ c: Double) -> [PebblePoint] {
    let steps = PebbleShape.curveSteps
    var pts: [PebblePoint] = []
    pts.reserveCapacity(v.count * steps)
    for q in cornersOf(v, c) {
        for k in 0..<steps {
            let t = Double(k) / Double(steps)
            let u = 1 - t
            pts.append(PebblePoint(
                x: u * u * q.ax + 2 * u * t * q.vx + t * t * q.bx,
                y: u * u * q.ay + 2 * u * t * q.vy + t * t * q.by
            ))
        }
    }
    return pts
}

func moments(_ pts: [PebblePoint]) -> (area: Double, cx: Double, cy: Double) {
    var a = 0.0; var cx = 0.0; var cy = 0.0
    for i in pts.indices {
        let p0 = pts[i]
        let p1 = pts[(i + 1) % pts.count]
        let c = p0.x * p1.y - p1.x * p0.y
        a += c
        cx += (p0.x + p1.x) * c
        cy += (p0.y + p1.y) * c
    }
    return (abs(a / 2), cx / (3 * a), cy / (3 * a))
}

func baseOutline(_ n: Int, _ verts: [(s: Double, d: Double)], _ rot0: Double, _ sx: Double, _ corner: Double) -> [PebblePoint] {
    var v = verts.enumerated().map { i, vert -> PebblePoint in
        let a = rot0 + (Double(i) / Double(n)) * Double.pi * 2 + vert.d * PebbleShape.angleJitter
        let r = PebbleShape.radius(n) * (1 + (vert.s - 1) * PebbleShape.radialJitter)
        return PebblePoint(x: cos(a) * r * sx, y: (sin(a) * r) / sx)
    }
    let pts = curvePoints(v, corner)
    let xs = pts.map(\.x); let ys = pts.map(\.y)
    let w = (xs.max() ?? 0) - (xs.min() ?? 0)
    let h = (ys.max() ?? 0) - (ys.min() ?? 0)
    let limit = PebbleShape.maxAspect
    if w > h * limit {
        let k = (h * limit) / w
        v = v.map { PebblePoint(x: $0.x * k, y: $0.y) }
    } else if h > w * limit {
        let k = (w * limit) / h
        v = v.map { PebblePoint(x: $0.x, y: $0.y * k) }
    }
    let m = moments(curvePoints(v, corner))
    let k = (PebbleShape.area / m.area).squareRoot()
    return v.map { PebblePoint(x: ($0.x - m.cx) * k, y: ($0.y - m.cy) * k) }
}

func pebbleParams(preset: String) -> PebbleParams {
    let seedKey = pebbleLegacySeeds[preset] ?? "pebble-v6"
    var r = PebbleRandom(seed: pebbleHash(seedKey))
    let n = pickSides(r.next())
    var verts: [(s: Double, d: Double)] = []
    verts.reserveCapacity(n)
    for _ in 0..<n {
        let s = 0.86 + r.next() * 0.24
        let d = (r.next() - 0.5) * 0.35
        _ = r.next()
        verts.append((s, d))
    }
    _ = r.next()
    let sign: Double = r.next() < 0.5 ? -1 : 1
    let tilt = (sign * pebbleLerp(6, 12, r.next())) / 57.3
    _ = r.next()
    let rot0 = Double.pi / 2 - Double.pi / Double(n)
    let sx = pebbleLerp(0.92, 1.1, r.next())
    let corner = smoothCorner(n, pebbleLerp(0.34, 0.45, r.next()))
    let outline = baseOutline(n, verts, rot0, sx, corner)
    return PebbleParams(n: n, outline: outline, corner: corner, tilt: tilt, side: -sign)
}

/// Canonical undistorted resting frame (exact PebbleCore.swift resting pose).
func pebbleRestingFrame(preset: String) -> PebbleFrame {
    let p = pebbleParams(preset: preset)
    let v = p.outline.map { PebblePoint(x: 50 + $0.x, y: 50 + $0.y) }
    let w = 5.0
    let h = 9.5
    let gap = 19.0
    let lean = -p.side * 14.0
    let ex = 50.0 + p.side * 3.0
    let ey = 47.0
    func mkEye(_ cx: Double, _ cy: Double) -> PebbleEye {
        PebbleEye(x: cx - w, y: cy - h, width: w * 2, height: h * 2, rx: min(w, h), cx: cx, cy: cy, lean: lean)
    }
    return PebbleFrame(
        corners: cornersOf(v, p.corner),
        bodyRotDeg: p.tilt * 57.3,
        eyes: [mkEye(ex - gap / 2, ey), mkEye(ex + gap / 2, ey)]
    )
}

func drawOfficialPebblePreset(in cg: CGContext, preset: String, rect: CGRect, dropShadow: Bool = true) {
    let frame = pebbleRestingFrame(preset: preset)
    let baseHex = pebblePaletteHex[preset] ?? 0x5B8BB5
    let baseColor = colorFromHex(baseHex)
    let topColor = blendColor(baseColor, with: .white, fraction: 0.14)
    let bottomColor = blendColor(baseColor, with: .black, fraction: 0.10)

    cg.saveGState()
    cg.translateBy(x: rect.minX, y: rect.minY)
    cg.scaleBy(x: rect.width / 100.0, y: rect.height / 100.0)

    if dropShadow {
        cg.setShadow(
            offset: CGSize(width: 0, height: -4),
            blur: 10,
            color: NSColor(srgbRed: 0.08, green: 0.10, blue: 0.14, alpha: 0.16).cgColor
        )
    }

    // Body rotated by canonical bodyRotDeg around (50, 50)
    cg.saveGState()
    cg.translateBy(x: 50, y: 50)
    cg.rotate(by: CGFloat(frame.bodyRotDeg) * .pi / 180.0)
    cg.translateBy(x: -50, y: -50)

    let body = CGMutablePath()
    for (i, q) in frame.corners.enumerated() {
        let a = CGPoint(x: q.ax, y: q.ay)
        if i == 0 { body.move(to: a) } else { body.addLine(to: a) }
        body.addQuadCurve(to: CGPoint(x: q.bx, y: q.by), control: CGPoint(x: q.vx, y: q.vy))
    }
    body.closeSubpath()

    cg.saveGState()
    cg.addPath(body)
    cg.setFillColor(baseColor.cgColor)
    cg.fillPath()
    cg.restoreGState()

    cg.saveGState()
    cg.setShadow(offset: .zero, blur: 0, color: nil)
    cg.addPath(body)
    cg.clip()
    let cs = CGColorSpace(name: CGColorSpace.sRGB) ?? CGColorSpaceCreateDeviceRGB()
    if let grad = CGGradient(
        colorsSpace: cs,
        colors: [topColor.cgColor, baseColor.cgColor, bottomColor.cgColor] as CFArray,
        locations: [0.0, 0.55, 1.0]
    ) {
        cg.drawLinearGradient(grad, start: CGPoint(x: 15, y: 12), end: CGPoint(x: 85, y: 88), options: [])
    }
    cg.restoreGState()
    cg.restoreGState()

    // Canonical pill eyes (#1C1917)
    cg.setShadow(offset: .zero, blur: 0, color: nil)
    let eyeColor = NSColor(srgbRed: 0x1C / 255.0, green: 0x19 / 255.0, blue: 0x17 / 255.0, alpha: 0.94).cgColor
    for eye in frame.eyes {
        cg.saveGState()
        cg.translateBy(x: CGFloat(eye.cx), y: CGFloat(eye.cy))
        cg.rotate(by: CGFloat(eye.lean) * .pi / 180.0)
        let r = CGRect(x: -eye.width / 2, y: -eye.height / 2, width: eye.width, height: eye.height)
        let cr = CGFloat(min(eye.rx, eye.width / 2, eye.height / 2))
        let eyePath = CGPath(roundedRect: r, cornerWidth: cr, cornerHeight: cr, transform: nil)
        cg.addPath(eyePath)
        cg.setFillColor(eyeColor)
        cg.fillPath()
        cg.restoreGState()
    }
    cg.restoreGState()
}

// MARK: - Locked Final Bilingual Copy Specs (Red/Blue Reviewed)

struct SlideSpec {
    let fileName: String
    let preset: String
    let eyebrow: String
    let titleZH: String
    let subZH: String
    let titleEN: String
    let subEN: String
    let flippedTopDevice: Bool
}

let iphoneSpecs: [SlideSpec] = [
    SlideSpec(
        fileName: "01_orchestrator.png",
        preset: "pebble-1",
        eyebrow: "PEBBLE HUB",
        titleZH: "随身指挥 AI 编程",
        subZH: "直连你的 Mac，调度 Claude 与 Codex",
        titleEN: "Command your Mac agents.",
        subEN: "Drive Claude Code & Codex, zero proxy.",
        flippedTopDevice: false
    ),
    SlideSpec(
        fileName: "02_ripples.png",
        preset: "pebble-2",
        eyebrow: "PARALLEL RIPPLES",
        titleZH: "多分支并发改代码",
        subZH: "隔离 Git Worktree 并发，审完即合入",
        titleEN: "Run agents in parallel.",
        subEN: "Isolated Git worktrees, zero conflicts.",
        flippedTopDevice: false
    ),
    SlideSpec(
        fileName: "03_stage.png",
        preset: "pebble-4",
        eyebrow: "LIVE STAGE",
        titleZH: "代码改动随手审阅",
        subZH: "直看源码、Diff 与终端，逐行把关",
        titleEN: "Review every diff live.",
        subEN: "Inspect files, diffs, and host shell.",
        flippedTopDevice: true
    ),
    SlideSpec(
        fileName: "04_vault.png",
        preset: "pebble-3",
        eyebrow: "PEBBLE VAULT",
        titleZH: "密钥永不进提示词",
        subZH: "后量子 Vault 隔离托管，按需安全注入",
        titleEN: "Secrets never enter prompts.",
        subEN: "Post-quantum vault injects scoped keys.",
        flippedTopDevice: false
    ),
    SlideSpec(
        fileName: "05_memory_mesh.png",
        preset: "pebble-5",
        eyebrow: "ENCRYPTED MESH",
        titleZH: "免公网直连开发机",
        subZH: "免端口 QUIC 直连，同步主机 Markdown",
        titleEN: "Direct mesh. Host memory.",
        subEN: "Port-free QUIC syncs Markdown context.",
        flippedTopDevice: false
    ),
]

let ipadSpecs: [SlideSpec] = [
    SlideSpec(
        fileName: "01_orchestrator.png",
        preset: "pebble-1",
        eyebrow: "PEBBLE HUB",
        titleZH: "一屏总控十款工具",
        subZH: "连接 Mac 与 Linux 主机，登录态留本机",
        titleEN: "One console. Ten agents.",
        subEN: "Logins stay on your Mac or Linux host.",
        flippedTopDevice: false
    ),
    SlideSpec(
        fileName: "02_ripples.png",
        preset: "pebble-2",
        eyebrow: "PARALLEL RIPPLES",
        titleZH: "并行看板一目了然",
        subZH: "多条 Git Worktree 并发，同屏审阅合入",
        titleEN: "Parallel tasks. One board.",
        subEN: "Plan, build, and verify in worktrees.",
        flippedTopDevice: false
    ),
    SlideSpec(
        fileName: "03_stage.png",
        preset: "pebble-4",
        eyebrow: "LIVE STAGE",
        titleZH: "对话与代码同屏",
        subZH: "左栏发指令，右栏实时审源码与 Diff",
        titleEN: "Chat beside your code.",
        subEN: "Split view for files, diffs, and shell.",
        flippedTopDevice: true
    ),
    SlideSpec(
        fileName: "04_vault.png",
        preset: "pebble-3",
        eyebrow: "PEBBLE VAULT",
        titleZH: "凭据隔离零剪贴板",
        subZH: "加密托管密钥、SSH 与 TOTP 动态码",
        titleEN: "Sealed keys. Zero leaks.",
        subEN: "Protect API keys, SSH, and TOTP codes.",
        flippedTopDevice: false
    ),
    SlideSpec(
        fileName: "05_memory_mesh.png",
        preset: "pebble-5",
        eyebrow: "ENCRYPTED MESH",
        titleZH: "项目记忆留存主机",
        subZH: "Markdown 沉淀决策，QUIC 私网同步",
        titleEN: "Context stays on host.",
        subEN: "Local Markdown over private QUIC mesh.",
        flippedTopDevice: false
    ),
]

struct ComboSpec {
    let fileName: String
    let ipadScene: String
    let iphoneScene: String
    let preset: String
    let eyebrow: String
    let titleZH: String
    let subZH: String
    let titleEN: String
    let subEN: String
    let mirrored: Bool
}

let comboSpecs: [ComboSpec] = [
    ComboSpec(
        fileName: "01_ecosystem_mesh.png",
        ipadScene: "01_orchestrator.png",
        iphoneScene: "02_ripples.png",
        preset: "pebble-6",
        eyebrow: "APPLE NATIVE",
        titleZH: "原生双端默契分工",
        subZH: "iPad 全局调度主机，iPhone 随身盯进度",
        titleEN: "Native across Apple.",
        subEN: "Steer on iPad, track tasks on iPhone.",
        mirrored: false
    ),
    ComboSpec(
        fileName: "02_stream_and_vault.png",
        ipadScene: "03_stage.png",
        iphoneScene: "04_vault.png",
        preset: "pebble-3",
        eyebrow: "PEBBLE VAULT",
        titleZH: "双端共守加密凭据",
        subZH: "iPad 审阅 Diff，iPhone 随身护密钥",
        titleEN: "Shared vault. Sealed tight.",
        subEN: "Review on iPad, guard keys on iPhone.",
        mirrored: true
    ),
    ComboSpec(
        fileName: "03_terminal_and_pairing.png",
        ipadScene: "02_ripples.png",
        iphoneScene: "05_memory_mesh.png",
        preset: "pebble-7",
        eyebrow: "ENCRYPTED MESH",
        titleZH: "离开工位不断连",
        subZH: "QUIC 免端口直连，手机平板随时接力",
        titleEN: "Leave your desk connected.",
        subEN: "Hand off sessions over port-free QUIC.",
        mirrored: false
    ),
]

let macosSpecs: [SlideSpec] = [
    SlideSpec(
        fileName: "01_orchestrator.png",
        preset: "pebble-1",
        eyebrow: "MAC HOST",
        titleZH: "一机统领十款工具",
        subZH: "直驱 Claude Code、Codex 与 OpenCode",
        titleEN: "One Mac. Ten CLIs.",
        subEN: "Run Claude Code & Codex, zero proxy.",
        flippedTopDevice: false
    ),
    SlideSpec(
        fileName: "02_stage.png",
        preset: "pebble-4",
        eyebrow: "LIVE STAGE",
        titleZH: "分屏专注深度开发",
        subZH: "左栏指挥智能体，右栏审 Diff 开终端",
        titleEN: "Deep focus. Split screen.",
        subEN: "Chat, inspect diffs, and run terminals.",
        flippedTopDevice: false
    ),
    SlideSpec(
        fileName: "03_ripples.png",
        preset: "pebble-6",
        eyebrow: "MAC HOST",
        titleZH: "常驻菜单栏并发跑",
        subZH: "多条 Git Worktree 并行，后台静默待命",
        titleEN: "Parallel work. Always ready.",
        subEN: "Menu bar host for isolated worktrees.",
        flippedTopDevice: false
    ),
    SlideSpec(
        fileName: "04_vault.png",
        preset: "pebble-7",
        eyebrow: "ENCRYPTED MESH",
        titleZH: "密钥隔离免开端口",
        subZH: "后量子 Vault 护凭据，QUIC 跨机直连",
        titleEN: "Post-quantum. Zero ports.",
        subEN: "Scoped vault keys over private QUIC.",
        flippedTopDevice: false
    ),
]

let locales = ["en-US", "zh-Hans"]

// MARK: - Color, Font & IO Utilities

func colorFromHex(_ hex: UInt32, alpha: CGFloat = 1.0) -> NSColor {
    let r = CGFloat((hex >> 16) & 0xFF) / 255.0
    let g = CGFloat((hex >> 8) & 0xFF) / 255.0
    let b = CGFloat(hex & 0xFF) / 255.0
    return NSColor(srgbRed: r, green: g, blue: b, alpha: alpha)
}

func blendColor(_ a: NSColor, with b: NSColor, fraction: CGFloat) -> NSColor {
    let ca = a.usingColorSpace(.sRGB) ?? a
    let cb = b.usingColorSpace(.sRGB) ?? b
    return NSColor(
        srgbRed: ca.redComponent + (cb.redComponent - ca.redComponent) * fraction,
        green: ca.greenComponent + (cb.greenComponent - ca.greenComponent) * fraction,
        blue: ca.blueComponent + (cb.blueComponent - ca.blueComponent) * fraction,
        alpha: ca.alphaComponent + (cb.alphaComponent - ca.alphaComponent) * fraction
    )
}

func font(size: CGFloat, weight: NSFont.Weight, isZH: Bool) -> NSFont {
    if isZH {
        let name: String
        switch weight {
        case .bold, .heavy, .black: name = "PingFangSC-Semibold"
        case .semibold, .medium: name = "PingFangSC-Medium"
        default: name = "PingFangSC-Regular"
        }
        if let f = NSFont(name: name, size: size) { return f }
    }
    return NSFont.systemFont(ofSize: size, weight: weight)
}

func loadCGImage(at url: URL) -> CGImage? {
    guard let src = CGImageSourceCreateWithURL(url as CFURL, nil) else { return nil }
    return CGImageSourceCreateImageAtIndex(src, 0, nil)
}

func saveOpaqueRGBPNG(_ cgImage: CGImage, to url: URL) throws {
    let w = cgImage.width
    let h = cgImage.height
    let cs = CGColorSpace(name: CGColorSpace.sRGB) ?? CGColorSpaceCreateDeviceRGB()
    guard let ctx = CGContext(
        data: nil, width: w, height: h, bitsPerComponent: 8, bytesPerRow: w * 4,
        space: cs, bitmapInfo: CGImageAlphaInfo.noneSkipLast.rawValue
    ) else {
        throw NSError(domain: "Composer", code: 1, userInfo: [NSLocalizedDescriptionKey: "Failed to create RGB context"])
    }
    ctx.draw(cgImage, in: CGRect(x: 0, y: 0, width: w, height: h))
    guard let opaqueImage = ctx.makeImage() else {
        throw NSError(domain: "Composer", code: 2, userInfo: [NSLocalizedDescriptionKey: "Failed to make opaque image"])
    }
    try FileManager.default.createDirectory(at: url.deletingLastPathComponent(), withIntermediateDirectories: true)
    guard let dest = CGImageDestinationCreateWithURL(url as CFURL, UTType.png.identifier as CFString, 1, nil) else {
        throw NSError(domain: "Composer", code: 3, userInfo: [NSLocalizedDescriptionKey: "Failed to create PNG destination"])
    }
    CGImageDestinationAddImage(dest, opaqueImage, nil)
    guard CGImageDestinationFinalize(dest) else {
        throw NSError(domain: "Composer", code: 4, userInfo: [NSLocalizedDescriptionKey: "Failed to finalize PNG"])
    }
}

func drawFlippedText(in cg: CGContext, _ text: String, rect: CGRect, attrs: [NSAttributedString.Key: Any]) {
    cg.saveGState()
    cg.translateBy(x: 0, y: rect.minY + rect.maxY)
    cg.scaleBy(x: 1, y: -1)
    let nsRect = CGRect(x: rect.minX, y: rect.minY, width: rect.width, height: rect.height)
    (text as NSString).draw(with: nsRect, options: [.usesLineFragmentOrigin, .usesFontLeading], attributes: attrs)
    cg.restoreGState()
}

/// Pure quiet monochrome Scheme 1 backdrop:
/// - Light (App Store & light web): #FFFFFF -> #F7F7F8
/// - Dark  (Dark-mode website showcase): #18181B -> #0E0E10
var isDarkCanvasMode = false

func drawScheme1Backdrop(in cg: CGContext, W: CGFloat, H: CGFloat) {
    let cs = CGColorSpace(name: CGColorSpace.sRGB) ?? CGColorSpaceCreateDeviceRGB()
    if isDarkCanvasMode {
        colorFromHex(0x131316).setFill()
        cg.fill(CGRect(x: 0, y: 0, width: W, height: H))
        let colors: [CGColor] = [
            colorFromHex(0x18181B).cgColor,
            colorFromHex(0x131316).cgColor,
            colorFromHex(0x0E0E10).cgColor,
        ]
        if let grad = CGGradient(colorsSpace: cs, colors: colors as CFArray, locations: [0.0, 0.55, 1.0]) {
            cg.drawLinearGradient(grad, start: .zero, end: CGPoint(x: 0, y: H), options: [.drawsBeforeStartLocation, .drawsAfterEndLocation])
        }
    } else {
        NSColor.white.setFill()
        cg.fill(CGRect(x: 0, y: 0, width: W, height: H))
        let colors: [CGColor] = [
            colorFromHex(0xFFFFFF).cgColor,
            colorFromHex(0xFCFCFD).cgColor,
            colorFromHex(0xF7F7F8).cgColor,
        ]
        if let grad = CGGradient(colorsSpace: cs, colors: colors as CFArray, locations: [0.0, 0.55, 1.0]) {
            cg.drawLinearGradient(grad, start: .zero, end: CGPoint(x: 0, y: H), options: [.drawsBeforeStartLocation, .drawsAfterEndLocation])
        }
    }
}

/// Fits a single-line string cleanly within maxWidth by stepping down font size if needed.
func fittedSingleLineAttrs(
    text: String,
    maxWidth: CGFloat,
    preferredSize: CGFloat,
    minSize: CGFloat,
    weight: NSFont.Weight,
    isZH: Bool,
    color: NSColor,
    kern: CGFloat
) -> ([NSAttributedString.Key: Any], CGSize) {
    let style = NSMutableParagraphStyle()
    style.alignment = .left
    style.lineBreakMode = .byClipping

    var sz = preferredSize
    while sz >= minSize {
        let attrs: [NSAttributedString.Key: Any] = [
            .font: font(size: sz, weight: weight, isZH: isZH),
            .foregroundColor: color,
            .paragraphStyle: style,
            .kern: kern,
        ]
        let measured = (text as NSString).size(withAttributes: attrs)
        if measured.width <= maxWidth {
            return (attrs, measured)
        }
        sz -= 2
    }
    let fallbackAttrs: [NSAttributedString.Key: Any] = [
        .font: font(size: minSize, weight: weight, isZH: isZH),
        .foregroundColor: color,
        .paragraphStyle: style,
        .kern: kern,
    ]
    return (fallbackAttrs, (text as NSString).size(withAttributes: fallbackAttrs))
}

/// Scheme 1 Monumental Minimal Copy Block:
/// Prominent borderless Official Pebble Preset + crisp ALL CAPS Eyebrow (zero pill/capsule box),
/// followed by left-aligned single-line high-impact Headline + quiet gray Subtitle.
@discardableResult
func drawScheme1CopyBlock(
    in cg: CGContext,
    x: CGFloat,
    y: CGFloat,
    maxWidth: CGFloat,
    preset: String,
    eyebrow: String,
    title: String,
    subtitle: String,
    isZH: Bool,
    badgeIconSize: CGFloat,
    eyebrowSize: CGFloat,
    titleSize: CGFloat,
    subSize: CGFloat
) -> CGFloat {
    // 1. Borderless Prominent Official Pebble Preset + Clean ALL CAPS Eyebrow
    let iconRect = CGRect(x: x - badgeIconSize * 0.06, y: y, width: badgeIconSize, height: badgeIconSize)
    drawOfficialPebblePreset(in: cg, preset: preset, rect: iconRect, dropShadow: true)

    let eyebrowAttrs: [NSAttributedString.Key: Any] = [
        .font: font(size: eyebrowSize, weight: .semibold, isZH: false),
        .foregroundColor: colorFromHex(isDarkCanvasMode ? 0x9CA3AF : 0x6B7280),
        .kern: 2.6,
    ]
    let eyeSz = (eyebrow as NSString).size(withAttributes: eyebrowAttrs)
    drawFlippedText(
        in: cg,
        eyebrow,
        rect: CGRect(
            x: iconRect.maxX + 18,
            y: iconRect.midY - eyeSz.height / 2 + 1,
            width: eyeSz.width + 10,
            height: eyeSz.height + 4
        ),
        attrs: eyebrowAttrs
    )

    // 2. Crisp Single-Line Headline
    let (titleAttrs, titleSz) = fittedSingleLineAttrs(
        text: title,
        maxWidth: maxWidth,
        preferredSize: titleSize,
        minSize: titleSize * 0.72,
        weight: .bold,
        isZH: isZH,
        color: colorFromHex(isDarkCanvasMode ? 0xF3F1EE : 0x111111),
        kern: isZH ? 0.5 : -2.0
    )
    let titleY = iconRect.maxY + 18
    let titleRect = CGRect(x: x, y: titleY, width: maxWidth, height: ceil(titleSz.height) + 8)
    drawFlippedText(in: cg, title, rect: titleRect, attrs: titleAttrs)

    // 3. Quiet Single-Line Subtitle
    let (subAttrs, subSz) = fittedSingleLineAttrs(
        text: subtitle,
        maxWidth: maxWidth,
        preferredSize: subSize,
        minSize: subSize * 0.78,
        weight: .regular,
        isZH: isZH,
        color: colorFromHex(isDarkCanvasMode ? 0x948E88 : 0x6B7280),
        kern: isZH ? 0.2 : -0.3
    )
    let subY = titleRect.maxY + 14
    let subRect = CGRect(x: x, y: subY, width: maxWidth, height: ceil(subSz.height) + 8)
    drawFlippedText(in: cg, subtitle, rect: subRect, attrs: subAttrs)

    return subRect.maxY
}

// MARK: - Authentic 0° Upright Official Apple Design Resources 4K Hardware Bezels

let bezelDir = URL(fileURLWithPath: FileManager.default.currentDirectoryPath).appendingPathComponent("docs/appstore/bezels")

let officialIPhoneBezelURL = bezelDir.appendingPathComponent("iphone-18-pro-silver-portrait.png")
let officialIPhoneBezelCG: CGImage? = loadCGImage(at: officialIPhoneBezelURL)

let officialIPadBezelURL = bezelDir.appendingPathComponent("ipad-pro-11-m5-silver-landscape.png")
let officialIPadBezelCG: CGImage? = loadCGImage(at: officialIPadBezelURL)

let officialMacBookProBezelURL = bezelDir.appendingPathComponent("macbook-pro-16-m5-silver.png")
let officialMacBookProBezelCG: CGImage? = loadCGImage(at: officialMacBookProBezelURL)

func drawAppleIPhonePro(in cg: CGContext, rawCG: CGImage, outerRect: CGRect, shadowScale: CGFloat = 1.0) {
    precondition(rawCG.height > rawCG.width, "iPhone Pro raw screenshot must be portrait, got \(rawCG.width)x\(rawCG.height)")
    cg.saveGState()
    // Exact transparent screen hole in Apple Design Resources iPhone 18 Pro Silver Portrait (1350x2760):
    // x=72..1277 (w=1206, 0.05333), y=69..2690 (h=2622, 0.02500), w=0.89333, h=0.95000
    // Slight 0.002 bleed tucked cleanly under the black bezel border
    let screenRect = CGRect(
        x: outerRect.minX + outerRect.width * 0.0513,
        y: outerRect.minY + outerRect.height * 0.0235,
        width: outerRect.width * 0.8974,
        height: outerRect.height * 0.9530
    )
    let screenCorner = outerRect.width * 0.130

    // 1. Draw raw iPhone screenshot clipped cleanly behind the bezel
    cg.saveGState()
    let clip = NSBezierPath(roundedRect: screenRect, xRadius: screenCorner, yRadius: screenCorner)
    clip.addClip()
    cg.translateBy(x: 0, y: screenRect.minY + screenRect.maxY)
    cg.scaleBy(x: 1, y: -1)
    cg.draw(rawCG, in: screenRect)
    cg.restoreGState()

    // 2. Composite Apple's authentic photorealistic iPhone hardware bezel PNG (incl. Dynamic Island)
    if let bezelCG = officialIPhoneBezelCG {
        cg.saveGState()
        cg.setShadow(
            offset: CGSize(width: 0, height: -22 * shadowScale),
            blur: 52 * shadowScale,
            color: NSColor(srgbRed: 0.06, green: 0.07, blue: 0.10, alpha: 0.16).cgColor
        )
        cg.translateBy(x: 0, y: outerRect.minY + outerRect.maxY)
        cg.scaleBy(x: 1, y: -1)
        cg.draw(bezelCG, in: outerRect)
        cg.restoreGState()
    }
    cg.restoreGState()
}

func drawAppleIPad11Landscape(in cg: CGContext, rawCG: CGImage, outerRect: CGRect, shadowScale: CGFloat = 1.0) {
    precondition(rawCG.width > rawCG.height, "iPad Pro 11\" Landscape raw screenshot must be landscape (2420x1668), got \(rawCG.width)x\(rawCG.height)")
    cg.saveGState()
    // Exact transparent screen hole in Apple Design Resources iPad Pro (M5) 11" Silver Landscape (2640x1880):
    // x=110..2529 (w=2420, 0.04167..0.95833), y=106..1773 (h=1668, 0.05638..0.94362)
    // Slight 0.0015 bleed tucked cleanly under the black bezel border
    let screenRect = CGRect(
        x: outerRect.minX + outerRect.width * 0.0402,
        y: outerRect.minY + outerRect.height * 0.0548,
        width: outerRect.width * 0.9196,
        height: outerRect.height * 0.8902
    )
    let screenCorner = outerRect.height * 0.032

    // 1. Draw raw iPad Pro 11" (M5) Landscape screenshot clipped cleanly behind the bezel
    cg.saveGState()
    let clip = NSBezierPath(roundedRect: screenRect, xRadius: screenCorner, yRadius: screenCorner)
    clip.addClip()
    cg.translateBy(x: 0, y: screenRect.minY + screenRect.maxY)
    cg.scaleBy(x: 1, y: -1)
    cg.draw(rawCG, in: screenRect)
    cg.restoreGState()

    // 2. Composite Apple's authentic 4K photorealistic iPad Pro (M5) 11" Silver hardware bezel PNG on top
    if let bezelCG = officialIPadBezelCG {
        cg.saveGState()
        cg.setShadow(
            offset: CGSize(width: 0, height: -24 * shadowScale),
            blur: 56 * shadowScale,
            color: NSColor(srgbRed: 0.06, green: 0.07, blue: 0.10, alpha: 0.16).cgColor
        )
        cg.translateBy(x: 0, y: outerRect.minY + outerRect.maxY)
        cg.scaleBy(x: 1, y: -1)
        cg.draw(bezelCG, in: outerRect)
        cg.restoreGState()
    }
    cg.restoreGState()
}

func drawAppleMacBookPro(in cg: CGContext, rawCG: CGImage, outerRect: CGRect) {
    let cs = CGColorSpace(name: CGColorSpace.sRGB) ?? CGColorSpaceCreateDeviceRGB()

    // Exact transparent screen hole in Apple Design Resources MacBook Pro M5 16-inch Silver (4260x2840):
    // x=402..3857 (w=3456, 0.09437), y=367..2536 (h=2170, 0.12923), w=0.81127, h=0.76408
    // Slight 0.0018 bleed tucked cleanly under the black display bezel
    let screenRect = CGRect(
        x: outerRect.minX + outerRect.width * 0.0926,
        y: outerRect.minY + outerRect.height * 0.1275,
        width: outerRect.width * 0.8148,
        height: outerRect.height * 0.7675
    )

    // 1. Draw subtle desktop wallpaper + real native macOS window behind the real bezel cutout
    cg.saveGState()
    let screenClip = NSBezierPath(roundedRect: screenRect, xRadius: outerRect.width * 0.010, yRadius: outerRect.width * 0.010)
    screenClip.addClip()

    if let wallGrad = CGGradient(
        colorsSpace: cs,
        colors: (isDarkCanvasMode ? [
            colorFromHex(0x1E2026).cgColor,
            colorFromHex(0x17181D).cgColor,
            colorFromHex(0x131418).cgColor,
        ] : [
            colorFromHex(0xF4F4F6).cgColor,
            colorFromHex(0xE8E9ED).cgColor,
            colorFromHex(0xF1F1F4).cgColor,
        ]) as CFArray,
        locations: [0.0, 0.55, 1.0]
    ) {
        cg.drawLinearGradient(wallGrad, start: CGPoint(x: screenRect.minX, y: screenRect.minY), end: CGPoint(x: screenRect.maxX, y: screenRect.maxY), options: [])
    }

    // Subtle macOS menu bar strip tucked behind the real Apple hardware notch
    let menuH = screenRect.height * 0.034
    (isDarkCanvasMode ? colorFromHex(0x22232A, alpha: 0.84) : NSColor.white.withAlphaComponent(0.78)).setFill()
    cg.fill(CGRect(x: screenRect.minX, y: screenRect.minY, width: screenRect.width, height: menuH))

    let padX = screenRect.width * 0.032
    let padTop = menuH + screenRect.height * 0.026
    let padBottom = screenRect.height * 0.036
    let maxWinW = screenRect.width - padX * 2
    let maxWinH = screenRect.height - padTop - padBottom
    let rawAspect = CGFloat(rawCG.width) / CGFloat(rawCG.height)
    var winW = maxWinW
    var winH = winW / rawAspect
    if winH > maxWinH {
        winH = maxWinH
        winW = winH * rawAspect
    }
    let winRect = CGRect(
        x: screenRect.midX - winW / 2,
        y: screenRect.minY + padTop + (maxWinH - winH) / 2,
        width: winW,
        height: winH
    )
    cg.saveGState()
    cg.setShadow(offset: CGSize(width: 0, height: -14), blur: 32, color: NSColor.black.withAlphaComponent(0.18).cgColor)
    let winClip = NSBezierPath(roundedRect: winRect, xRadius: winW * 0.012, yRadius: winW * 0.012)
    winClip.addClip()
    cg.translateBy(x: 0, y: winRect.minY + winRect.maxY)
    cg.scaleBy(x: 1, y: -1)
    cg.draw(rawCG, in: winRect)
    cg.restoreGState()
    cg.restoreGState()

    // 2. Composite Apple's authentic photorealistic MacBook Pro 16" (M3) hardware bezel PNG on top
    if let bezelCG = officialMacBookProBezelCG {
        cg.saveGState()
        cg.setShadow(
            offset: CGSize(width: 0, height: -20),
            blur: 48,
            color: NSColor(srgbRed: 0.06, green: 0.07, blue: 0.10, alpha: 0.14).cgColor
        )
        cg.translateBy(x: 0, y: outerRect.minY + outerRect.maxY)
        cg.scaleBy(x: 1, y: -1)
        cg.draw(bezelCG, in: outerRect)
        cg.restoreGState()
    }
}

func makeCanvas(width: Int, height: Int, draw: (CGContext, CGFloat, CGFloat) -> Void) throws -> CGImage {
    let W = CGFloat(width)
    let H = CGFloat(height)
    let rep = NSBitmapImageRep(
        bitmapDataPlanes: nil, pixelsWide: width, pixelsHigh: height,
        bitsPerSample: 8, samplesPerPixel: 4, hasAlpha: true, isPlanar: false,
        colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0
    )!
    rep.size = NSSize(width: W, height: H)
    NSGraphicsContext.saveGraphicsState()
    guard let nsCtx = NSGraphicsContext(bitmapImageRep: rep) else {
        throw NSError(domain: "Composer", code: 11, userInfo: [NSLocalizedDescriptionKey: "Failed to create NSGraphicsContext"])
    }
    NSGraphicsContext.current = nsCtx
    let cg = nsCtx.cgContext
    cg.interpolationQuality = .high
    cg.translateBy(x: 0, y: H)
    cg.scaleBy(x: 1, y: -1)
    draw(cg, W, H)
    NSGraphicsContext.restoreGraphicsState()
    guard let img = rep.cgImage else {
        throw NSError(domain: "Composer", code: 12, userInfo: [NSLocalizedDescriptionKey: "Failed to extract CGImage"])
    }
    return img
}

// MARK: - Batch Compose All 34 Bilingual Assets

let args = CommandLine.arguments
let baseDir = args.count > 1 && !args[1].hasPrefix("--")
    ? URL(fileURLWithPath: args[1])
    : URL(fileURLWithPath: FileManager.default.currentDirectoryPath).appendingPathComponent("docs/appstore/screenshots")

var outBaseDir = baseDir
if let darkIdx = args.firstIndex(of: "--dark-out"), darkIdx + 1 < args.count {
    isDarkCanvasMode = true
    outBaseDir = URL(fileURLWithPath: args[darkIdx + 1])
}

func resolveRawURL(baseDir: URL, relPath: String) -> URL {
    if isDarkCanvasMode {
        let darkCandidate = baseDir.appendingPathComponent("raw-dark/\(relPath)")
        if FileManager.default.fileExists(atPath: darkCandidate.path) {
            return darkCandidate
        }
    }
    return baseDir.appendingPathComponent("raw/\(relPath)")
}

var rendered = 0

for locale in locales {
    let isZH = locale.hasPrefix("zh")

    // =========================================================================
    // 1. iPhone 18 Pro (1320 × 2868) — 5 Slides (P3 Flipped Top-Bleed)
    // =========================================================================
    for spec in iphoneSpecs {
        let rawURL = resolveRawURL(baseDir: baseDir, relPath: "\(locale)/iphone-pro/\(spec.fileName)")
        guard let rawCG = loadCGImage(at: rawURL) else { continue }
        let outURL = outBaseDir.appendingPathComponent("\(locale)/iphone-pro/\(spec.fileName)")
        let title = isZH ? spec.titleZH : spec.titleEN
        let sub = isZH ? spec.subZH : spec.subEN
        let phoneAspect: CGFloat = 1350.0 / 2760.0

        let img = try makeCanvas(width: 1320, height: 2868) { cg, W, H in
            drawScheme1Backdrop(in: cg, W: W, H: H)
            let padX: CGFloat = 86

            if spec.flippedTopDevice {
                // P3: Monumental 85%-wide top-bleed phone + balanced bottom quiet typography
                let phoneW = W * 0.85
                let phoneH = phoneW / phoneAspect
                let phoneY: CGFloat = -148
                drawAppleIPhonePro(in: cg, rawCG: rawCG, outerRect: CGRect(x: (W - phoneW) / 2, y: phoneY, width: phoneW, height: phoneH))

                let copyY = phoneY + phoneH + 58
                drawScheme1CopyBlock(
                    in: cg, x: padX, y: copyY, maxWidth: W - padX * 2,
                    preset: spec.preset, eyebrow: spec.eyebrow, title: title, subtitle: sub, isZH: isZH,
                    badgeIconSize: 108, eyebrowSize: 26,
                    titleSize: isZH ? 88 : 84, subSize: isZH ? 36 : 36
                )
            } else {
                // P1, P2, P4, P5: Top quiet typography + 89%-wide bottom-bleed phone
                let copyBottom = drawScheme1CopyBlock(
                    in: cg, x: padX, y: 108, maxWidth: W - padX * 2,
                    preset: spec.preset, eyebrow: spec.eyebrow, title: title, subtitle: sub, isZH: isZH,
                    badgeIconSize: 108, eyebrowSize: 26,
                    titleSize: isZH ? 88 : 84, subSize: isZH ? 36 : 36
                )
                let phoneW = W * 0.89
                let phoneH = phoneW / phoneAspect
                let phoneY = copyBottom + 78
                drawAppleIPhonePro(in: cg, rawCG: rawCG, outerRect: CGRect(x: (W - phoneW) / 2, y: phoneY, width: phoneW, height: phoneH))
            }
        }
        try saveOpaqueRGBPNG(img, to: outURL)
        rendered += 1
    }

    // =========================================================================
    // 2. iPad Pro 11-inch Landscape (2752 × 2064) — 5 Slides (T3 Flipped Top-Bleed)
    // =========================================================================
    for spec in ipadSpecs {
        let rawURL = resolveRawURL(baseDir: baseDir, relPath: "\(locale)/ipad-11-landscape/\(spec.fileName)")
        guard let rawCG = loadCGImage(at: rawURL) else { continue }
        let outURL = outBaseDir.appendingPathComponent("\(locale)/ipad-11-landscape/\(spec.fileName)")
        let title = isZH ? spec.titleZH : spec.titleEN
        let sub = isZH ? spec.subZH : spec.subEN
        let padAspect: CGFloat = 2640.0 / 1880.0

        let img = try makeCanvas(width: 2752, height: 2064) { cg, W, H in
            drawScheme1Backdrop(in: cg, W: W, H: H)
            let padX: CGFloat = 152

            if spec.flippedTopDevice {
                // T3: Monumental 85%-wide top-bleed iPad + bottom quiet typography
                let padW = W * 0.85
                let padH = padW / padAspect
                let padY: CGFloat = -196
                drawAppleIPad11Landscape(in: cg, rawCG: rawCG, outerRect: CGRect(x: (W - padW) / 2, y: padY, width: padW, height: padH))

                let copyY = max(padY + padH + 54, H - 392)
                drawScheme1CopyBlock(
                    in: cg, x: padX, y: copyY, maxWidth: W - padX * 2,
                    preset: spec.preset, eyebrow: spec.eyebrow, title: title, subtitle: sub, isZH: isZH,
                    badgeIconSize: 104, eyebrowSize: 25,
                    titleSize: isZH ? 84 : 84, subSize: isZH ? 36 : 36
                )
            } else {
                // T1, T2, T4, T5: Top quiet typography + 87%-wide bottom-bleed iPad
                let copyBottom = drawScheme1CopyBlock(
                    in: cg, x: padX, y: 78, maxWidth: W - padX * 2,
                    preset: spec.preset, eyebrow: spec.eyebrow, title: title, subtitle: sub, isZH: isZH,
                    badgeIconSize: 104, eyebrowSize: 25,
                    titleSize: isZH ? 84 : 84, subSize: isZH ? 36 : 36
                )
                let padW = W * 0.87
                let padH = padW / padAspect
                let padY = copyBottom + 58
                drawAppleIPad11Landscape(in: cg, rawCG: rawCG, outerRect: CGRect(x: (W - padW) / 2, y: padY, width: padW, height: padH))
            }
        }
        try saveOpaqueRGBPNG(img, to: outURL)
        rendered += 1
    }

    // =========================================================================
    // 3. Multi-Device Combo (2752 × 2064) — 3 Slides (iPad Pro 11" + iPhone 18 Pro)
    // =========================================================================
    for spec in comboSpecs {
        let ipadURL = resolveRawURL(baseDir: baseDir, relPath: "\(locale)/ipad-11-landscape/\(spec.ipadScene)")
        let iphoneURL = resolveRawURL(baseDir: baseDir, relPath: "\(locale)/iphone-pro/\(spec.iphoneScene)")
        guard let ipadCG = loadCGImage(at: ipadURL), let iphoneCG = loadCGImage(at: iphoneURL) else { continue }
        let outURL = outBaseDir.appendingPathComponent("\(locale)/combo/\(spec.fileName)")
        let title = isZH ? spec.titleZH : spec.titleEN
        let sub = isZH ? spec.subZH : spec.subEN
        let padAspect: CGFloat = 2640.0 / 1880.0
        let phoneAspect: CGFloat = 1350.0 / 2760.0

        let img = try makeCanvas(width: 2752, height: 2064) { cg, W, H in
            drawScheme1Backdrop(in: cg, W: W, H: H)
            let padX: CGFloat = 152
            let copyBottom = drawScheme1CopyBlock(
                in: cg, x: padX, y: 78, maxWidth: W - padX * 2,
                preset: spec.preset, eyebrow: spec.eyebrow, title: title, subtitle: sub, isZH: isZH,
                badgeIconSize: 104, eyebrowSize: 25,
                titleSize: isZH ? 84 : 84, subSize: isZH ? 36 : 36
            )

            // Monumental bottom-bleed iPad + overlapping upright iPhone Pro
            let padW: CGFloat = 2160
            let padH = padW / padAspect
            let padY = copyBottom + 60

            let phoneW: CGFloat = 760
            let phoneH = phoneW / phoneAspect
            let phoneY = padY + 96

            if spec.mirrored {
                drawAppleIPad11Landscape(in: cg, rawCG: ipadCG, outerRect: CGRect(x: W - padW - 140, y: padY, width: padW, height: padH))
                drawAppleIPhonePro(in: cg, rawCG: iphoneCG, outerRect: CGRect(x: 152, y: phoneY, width: phoneW, height: phoneH), shadowScale: 1.15)
            } else {
                drawAppleIPad11Landscape(in: cg, rawCG: ipadCG, outerRect: CGRect(x: 140, y: padY, width: padW, height: padH))
                drawAppleIPhonePro(in: cg, rawCG: iphoneCG, outerRect: CGRect(x: W - phoneW - 152, y: phoneY, width: phoneW, height: phoneH), shadowScale: 1.15)
            }
        }
        try saveOpaqueRGBPNG(img, to: outURL)
        rendered += 1
    }

    // =========================================================================
    // 4. macOS Native App (2880 × 1800) — 4 Slides (MacBook Pro)
    // =========================================================================
    for spec in macosSpecs {
        let rawURL = resolveRawURL(baseDir: baseDir, relPath: "\(locale)/macos/\(spec.fileName)")
        guard let rawCG = loadCGImage(at: rawURL) else { continue }
        let outURL = outBaseDir.appendingPathComponent("\(locale)/macos/\(spec.fileName)")
        let title = isZH ? spec.titleZH : spec.titleEN
        let sub = isZH ? spec.subZH : spec.subEN
        let bezelAspect: CGFloat = 4260.0 / 2840.0

        let img = try makeCanvas(width: 2880, height: 1800) { cg, W, H in
            drawScheme1Backdrop(in: cg, W: W, H: H)
            let padX: CGFloat = 160
            let copyBottom = drawScheme1CopyBlock(
                in: cg, x: padX, y: 72, maxWidth: W - padX * 2,
                preset: spec.preset, eyebrow: spec.eyebrow, title: title, subtitle: sub, isZH: isZH,
                badgeIconSize: 96, eyebrowSize: 24,
                titleSize: isZH ? 80 : 80, subSize: isZH ? 34 : 34
            )

            // Authentic Apple Design Resources 4K MacBook Pro 16" (M5) Silver frame
            // Compensate for 248px (8.732%) top transparent padding so lid sits cleanly below copy
            let lidTopY = copyBottom + 32
            let availVisibleH = H - lidTopY - 30
            let bezelH = availVisibleH / 0.9056
            let bezelW = bezelH * bezelAspect
            let outerY = lidTopY - bezelH * 0.08732
            drawAppleMacBookPro(in: cg, rawCG: rawCG, outerRect: CGRect(x: (W - bezelW) / 2, y: outerY, width: bezelW, height: bezelH))
        }
        try saveOpaqueRGBPNG(img, to: outURL)
        rendered += 1
    }
}

print("ALL DONE: \(rendered) Scheme-1 Apple-framed Pebble showcase assets composed.")
