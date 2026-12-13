import SwiftUI
import UIKit

enum PebbleBrand {
    static let brandHex = "#7aaa98"
    static let eyeHex = "#1c1917"
    static let paletteHexes = [
        "#d9774b", "#e0a23a", "#7fa14a", brandHex, "#5b8bb5", "#9a7bc0", "#c4605e",
    ]

    private static let botAvatarKinds = Set([
        "blob", "pebble-1", "pebble-2", "pebble-3", "pebble-4", "pebble-5", "pebble-6", "pebble-7",
    ])

    private static let legacyAvatarMap: [String: String] = [
        "squircle": "pebble-1",
        "cat": "pebble-2",
        "bear": "pebble-3",
        "cloud": "pebble-4",
        "ghost": "pebble-5",
        "star": "pebble-6",
        "sprout": "pebble-7",
    ]

    private static let variantSeeds: [String: String] = [
        "pebble-1": "pebble-v6",
        "pebble-2": "pebble-v1",
        "pebble-3": "pebble-v30",
        "pebble-4": "pebble-v11",
        "pebble-5": "pebble-v21",
        "pebble-6": "pebble-v17",
        "pebble-7": "pebble-v15",
    ]

    static func fnv1a(_ s: String) -> UInt32 {
        var h: UInt32 = 2166136261
        for u in s.utf16 {
            h = (h ^ UInt32(u)) &* 16777619
        }
        return h
    }

    static func normalizeHex(_ raw: String?) -> String? {
        let clean = (raw ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        guard clean.count == 7, clean.hasPrefix("#") else { return nil }
        let hexDigits = CharacterSet(charactersIn: "0123456789abcdef")
        guard clean.dropFirst().unicodeScalars.allSatisfy({ hexDigits.contains($0) }) else { return nil }
        return clean
    }

    static func resolvedBotHex(botId: String?, customColor: String?) -> String {
        if let custom = normalizeHex(customColor) {
            return custom
        }
        let id = (botId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        guard !id.isEmpty else { return brandHex }
        let h = fnv1a(id)
        return paletteHexes[Int(h % UInt32(paletteHexes.count))]
    }

    static func normalizeAvatar(_ raw: String?) -> String {
        let s = (raw ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if s.isEmpty || s == "blob" { return "blob" }
        if let mapped = legacyAvatarMap[s] { return mapped }
        return botAvatarKinds.contains(s) ? s : "blob"
    }

    static func resolveSeed(botId: String?, avatar: String?) -> String {
        let kind = normalizeAvatar(avatar)
        if kind != "blob", let seed = variantSeeds[kind] {
            return seed
        }
        let id = (botId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return id.isEmpty ? "?" : id
    }

    static func rgb(_ hex: String) -> (Double, Double, Double) {
        var s = hex.trimmingCharacters(in: .whitespaces)
        if s.hasPrefix("#") { s.removeFirst() }
        if s.count == 3 { s = s.map { "\($0)\($0)" }.joined() }
        let v = UInt32(s, radix: 16) ?? 0
        return (Double((v >> 16) & 0xff), Double((v >> 8) & 0xff), Double(v & 0xff))
    }

    static func color(_ hex: String) -> Color {
        let (r, g, b) = rgb(hex)
        return Color(.sRGB, red: r / 255, green: g / 255, blue: b / 255, opacity: 1)
    }

    static func uiColor(_ hex: String, alpha: CGFloat = 1) -> UIColor {
        let (r, g, b) = rgb(hex)
        return UIColor(red: r / 255, green: g / 255, blue: b / 255, alpha: alpha)
    }

    static func contrastInk(for hex: String) -> Color {
        let (r, g, b) = rgb(hex)
        let lum = (0.2126 * r + 0.7152 * g + 0.0722 * b) / 255.0
        return color(lum > 0.62 ? "#171717" : "#ffffff")
    }

    static var adaptiveCardTint: Color {
        Color(UIColor { traits in
            if traits.userInterfaceStyle == .dark {
                return uiColor("#171717", alpha: 0.94)
            }
            return uiColor("#ffffff", alpha: 0.95)
        })
    }
}

struct PebbleSurfaceTokens {
    let dark: Bool

    var text: Color { PebbleBrand.color(dark ? "#f3f1ee" : "#171717") }
    var text2: Color { PebbleBrand.color(dark ? "#ccc7c1" : "#52525b") }
    var mute: Color { PebbleBrand.color(dark ? "#948e88" : "#8e8e98") }
    var card: Color { PebbleBrand.color(dark ? "#171717" : "#ffffff") }
    var s1: Color { PebbleBrand.color(dark ? "#232323" : "#ededef") }
    var s2: Color { PebbleBrand.color(dark ? "#303030" : "#e2e2e7") }
    var busy: Color { PebbleBrand.color(dark ? "#ff9f0a" : "#f59e0b") }
    var busyInk: Color { PebbleBrand.color(dark ? "#ff9f0a" : "#92400e") }
    var danger: Color { PebbleBrand.color(dark ? "#ff453a" : "#dc2626") }
    var pink: Color { PebbleBrand.color(dark ? "#2c1616" : "#feecec") }
    var pinkInk: Color { PebbleBrand.color(dark ? "#ff6961" : "#dc2626") }
    var sage: Color { PebbleBrand.color(dark ? "#14261c" : "#e6f6ec") }
    var sageInk: Color { PebbleBrand.color(dark ? "#30d158" : "#16a34a") }
    var busySoft: Color { PebbleBrand.color(dark ? "#2b2113" : "#fef3dc") }
    var eye: Color { PebbleBrand.color(PebbleBrand.eyeHex) }
}

private struct PebbleMulberry32 {
    private var a: UInt32
    init(seed: UInt32) { self.a = seed }
    mutating func next() -> Double {
        a = a &+ 0x6d2b79f5
        var t = a
        t = (t ^ (t >> 15)) &* (t | 1)
        t ^= t &+ ((t ^ (t >> 7)) &* (t | 61))
        let out = t ^ (t >> 14)
        return Double(out) / 4294967296.0
    }
}

private struct PebbleVertSpec {
    let s: Double
    let d: Double
}

private struct PebbleShapeSpec {
    let n: Int
    let verts: [PebbleVertSpec]
    let rot0: Double
    let tiltDeg: Double
    let sx: Double
    let corner: Double
    let side: Double
    let lookX: Double
    let lookY: Double

    static func build(seed: String) -> PebbleShapeSpec {
        let key = seed.isEmpty ? "?" : seed
        var r = PebbleMulberry32(seed: PebbleBrand.fnv1a(key))
        let q = r.next()
        let n = q < 0.6 ? 4 : (q < 0.85 ? 5 : 6)
        var verts: [PebbleVertSpec] = []
        verts.reserveCapacity(n)
        for _ in 0..<n {
            let s = 0.86 + r.next() * 0.24
            let d = (r.next() - 0.5) * 0.35
            _ = r.next() // phase
            verts.append(PebbleVertSpec(s: s, d: d))
        }
        _ = r.next()
        let sign: Double = r.next() < 0.5 ? -1 : 1
        let tiltDeg = sign * (6.0 + 6.0 * r.next())
        _ = r.next()
        let sx = 0.95 + 0.13 * r.next()
        let corner = 0.36 + 0.08 * r.next()
        let side = -sign

        var lookR = PebbleMulberry32(seed: PebbleBrand.fnv1a(key + "#l") ^ 2654435761)
        let r1 = lookR.next()
        let r2 = lookR.next()
        let r3 = lookR.next()
        let lx = side * (3.0 + r1 * 5.0) - (r2 < 0.2 ? side * 6.5 : 0.0)
        let ly = -1.5 + r3 * 3.0

        return PebbleShapeSpec(
            n: n,
            verts: verts,
            rot0: .pi / 2.0 - .pi / Double(n),
            tiltDeg: tiltDeg,
            sx: sx,
            corner: corner,
            side: side,
            lookX: lx,
            lookY: ly
        )
    }

    func bodyPath(in rect: CGRect) -> Path {
        let sideLen = min(rect.width, rect.height)
        let k = sideLen / 100.0
        let circ: Double = switch n {
        case 3: 54
        case 4: 49
        case 5: 46
        default: 45
        }
        let asym = 0.35
        var rawPts: [CGPoint] = []
        rawPts.reserveCapacity(n)
        var minX = Double.infinity, maxX = -Double.infinity
        var minY = Double.infinity, maxY = -Double.infinity
        for i in 0..<n {
            let v = verts[i]
            let a = rot0 + (Double(i) / Double(n)) * .pi * 2.0 + v.d * asym * 0.5
            let rr = circ * (1.0 + (v.s - 1.0) * asym)
            let px = cos(a) * rr * sx
            let py = sin(a) * rr / sx
            minX = min(minX, px); maxX = max(maxX, px)
            minY = min(minY, py); maxY = max(maxY, py)
            rawPts.append(CGPoint(x: px, y: py))
        }
        let ox = 50.0 - (minX + maxX) / 2.0
        let oy = 50.0 - (minY + maxY) / 2.0
        let originX = rect.midX - sideLen / 2.0
        let originY = rect.midY - sideLen / 2.0
        let pts = rawPts.map {
            CGPoint(x: originX + ($0.x + ox) * k, y: originY + ($0.y + oy) * k)
        }

        let c = CGFloat(min(0.5, corner))
        func cut(_ a: CGPoint, _ b: CGPoint) -> CGPoint {
            CGPoint(x: a.x + (b.x - a.x) * c, y: a.y + (b.y - a.y) * c)
        }
        var path = Path()
        for i in 0..<n {
            let prev = pts[(i - 1 + n) % n]
            let curr = pts[i]
            let next = pts[(i + 1) % n]
            let p1 = cut(curr, prev)
            let p2 = cut(curr, next)
            if i == 0 {
                path.move(to: p1)
            } else {
                path.addLine(to: p1)
            }
            path.addQuadCurve(to: p2, control: curr)
        }
        path.closeSubpath()

        let center = CGPoint(x: rect.midX, y: rect.midY)
        let rad = CGFloat(tiltDeg * .pi / 180.0)
        var t = CGAffineTransform(translationX: center.x, y: center.y)
        t = t.rotated(by: rad)
        t = t.translatedBy(x: -center.x, y: -center.y)
        return path.applying(t)
    }

    func eyesPath(in rect: CGRect, compact: Bool) -> Path {
        let sideLen = min(rect.width, rect.height)
        let k = sideLen / 100.0
        let originX = rect.midX - sideLen / 2.0
        let originY = rect.midY - sideLen / 2.0

        let ew = compact ? 5.8 : 5.0
        let eh = compact ? 10.6 : 9.5
        let gap = compact ? 20.5 : 19.0
        let lean = CGFloat(-side * 14.0 * .pi / 180.0)
        let ex = 50.0 + (compact ? lookX * 0.55 : lookX)
        let ey = 47.0 + (compact ? 0.0 : lookY)
        let rx = min(ew, eh)

        var combined = Path()
        for cx in [ex - gap / 2.0, ex + gap / 2.0] {
            let center = CGPoint(x: originX + cx * k, y: originY + ey * k)
            let pill = Path(
                roundedRect: CGRect(
                    x: -ew * k,
                    y: -eh * k,
                    width: ew * 2.0 * k,
                    height: eh * 2.0 * k
                ),
                cornerRadius: rx * k
            )
            var t = CGAffineTransform(translationX: center.x, y: center.y)
            t = t.rotated(by: lean)
            combined.addPath(pill.applying(t))
        }
        return combined
    }
}

private struct ParametricPebbleBody: Shape {
    let spec: PebbleShapeSpec
    func path(in rect: CGRect) -> Path { spec.bodyPath(in: rect) }
}

private struct ParametricPebbleEyes: Shape {
    let spec: PebbleShapeSpec
    let compact: Bool
    func path(in rect: CGRect) -> Path { spec.eyesPath(in: rect, compact: compact) }
}

/// Iconic Pebble brand silhouette (matches `favicon.svg` / `AppIcon` geometry).
private struct BrandPebbleSilhouette: Shape {
    func path(in rect: CGRect) -> Path {
        let side = min(rect.width, rect.height)
        let k = side / 100.0
        let ox = rect.midX - side / 2.0
        let oy = rect.midY - side / 2.0
        func pt(_ x: Double, _ y: Double) -> CGPoint {
            CGPoint(x: ox + x * k, y: oy + y * k)
        }
        var p = Path()
        p.move(to: pt(85.73, 56.25))
        p.addQuadCurve(to: pt(56.79, 83.63), control: pt(85.43, 83.23))
        p.addLine(to: pt(42.47, 83.83))
        p.addQuadCurve(to: pt(14.47, 57.25), control: pt(13.82, 84.23))
        p.addLine(to: pt(14.79, 43.76))
        p.addQuadCurve(to: pt(43.73, 16.37), control: pt(15.44, 16.77))
        p.addLine(to: pt(57.88, 16.17))
        p.addQuadCurve(to: pt(85.88, 42.75), control: pt(86.18, 15.77))
        p.closeSubpath()

        let c = CGPoint(x: rect.midX, y: rect.midY)
        var t = CGAffineTransform(translationX: c.x, y: c.y)
        t = t.scaledBy(x: 1.12, y: 1.12)
        t = t.rotated(by: CGFloat(-8.0 * .pi / 180.0))
        t = t.translatedBy(x: -c.x, y: -c.y)
        return p.applying(t)
    }
}

private struct BrandPebbleEyes: Shape {
    let compact: Bool
    func path(in rect: CGRect) -> Path {
        let side = min(rect.width, rect.height)
        let k = side / 100.0
        let ox = rect.midX - side / 2.0
        let oy = rect.midY - side / 2.0
        let ew = compact ? 5.6 : 5.0
        let eh = compact ? 10.2 : 9.5
        let rad = CGFloat(-14.0 * .pi / 180.0)
        var combined = Path()
        for cx in [45.0, 64.0] {
            let center = CGPoint(x: ox + cx * k, y: oy + 46.0 * k)
            let pill = Path(
                roundedRect: CGRect(x: -ew * k, y: -eh * k, width: ew * 2.0 * k, height: eh * 2.0 * k),
                cornerRadius: ew * k
            )
            var t = CGAffineTransform(translationX: center.x, y: center.y)
            t = t.rotated(by: rad)
            combined.addPath(pill.applying(t))
        }
        let c = CGPoint(x: rect.midX, y: rect.midY)
        var scaleT = CGAffineTransform(translationX: c.x, y: c.y)
        scaleT = scaleT.scaledBy(x: 1.12, y: 1.12)
        scaleT = scaleT.translatedBy(x: -c.x, y: -c.y)
        return combined.applying(scaleT)
    }
}

/// Parametric Bot Pebble Avatar (or Pebble celadon mascot for Remote Desktop) — zero circular backing.
struct PebbleActivityAvatar: View {
    @Environment(\.isLuminanceReduced) private var isLuminanceReduced

    let kind: String
    let botId: String?
    let botAvatar: String?
    let botColorHex: String
    let phase: String
    let size: CGFloat
    let compact: Bool
    let badgeRingColor: Color?

    private var showBadge: Bool {
        badgeRingColor != nil && !compact
    }

    var body: some View {
        ZStack {
            if kind == "desktop" {
                BrandPebbleSilhouette()
                    .fill(PebbleBrand.color(PebbleBrand.brandHex).opacity(isLuminanceReduced ? 0.78 : 1.0))
                BrandPebbleEyes(compact: compact)
                    .fill(PebbleBrand.color(PebbleBrand.eyeHex))
            } else {
                let seed = PebbleBrand.resolveSeed(botId: botId, avatar: botAvatar)
                let spec = PebbleShapeSpec.build(seed: seed)
                ParametricPebbleBody(spec: spec)
                    .fill(PebbleBrand.color(botColorHex).opacity(isLuminanceReduced ? 0.78 : 1.0))
                ParametricPebbleEyes(spec: spec, compact: compact)
                    .fill(PebbleBrand.color(PebbleBrand.eyeHex))
            }
        }
        .frame(width: size, height: size)
        .overlay(alignment: .bottomTrailing) {
            if showBadge, let ring = badgeRingColor {
                phaseBadge(ring: ring)
                    .offset(x: 2, y: 2)
            }
        }
        .accessibilityHidden(true)
    }

    @ViewBuilder
    private func phaseBadge(ring: Color) -> some View {
        let dotSize = max(10, (size * 0.30).rounded())
        let iconBadgeSize = max(14, (size * 0.40).rounded())
        if kind == "desktop" || phase == "takeover" {
            let bg = phase == "completed" ? PebbleBrand.color("#16a34a") : PebbleBrand.color("#f59e0b")
            let sym = phase == "completed" ? "checkmark" : "display"
            ZStack {
                Circle().fill(bg)
                Image(systemName: sym)
                    .font(.system(size: iconBadgeSize * 0.54, weight: .bold))
                    .foregroundStyle(.white)
            }
            .frame(width: iconBadgeSize, height: iconBadgeSize)
            .overlay(Circle().stroke(ring, lineWidth: 2))
        } else {
            switch phase {
            case "approval":
                ZStack {
                    Circle().fill(PebbleBrand.color("#f59e0b"))
                    Image(systemName: "checkmark.shield.fill")
                        .font(.system(size: iconBadgeSize * 0.56, weight: .bold))
                        .foregroundStyle(.white)
                }
                .frame(width: iconBadgeSize, height: iconBadgeSize)
                .overlay(Circle().stroke(ring, lineWidth: 2))
            case "completed":
                ZStack {
                    Circle().fill(PebbleBrand.color("#16a34a"))
                    Image(systemName: "checkmark")
                        .font(.system(size: iconBadgeSize * 0.52, weight: .bold))
                        .foregroundStyle(.white)
                }
                .frame(width: iconBadgeSize, height: iconBadgeSize)
                .overlay(Circle().stroke(ring, lineWidth: 2))
            case "error":
                ZStack {
                    Circle().fill(PebbleBrand.color("#dc2626"))
                    Image(systemName: "exclamationmark")
                        .font(.system(size: iconBadgeSize * 0.56, weight: .bold))
                        .foregroundStyle(.white)
                }
                .frame(width: iconBadgeSize, height: iconBadgeSize)
                .overlay(Circle().stroke(ring, lineWidth: 2))
            default:
                Circle()
                    .fill(PebbleBrand.color("#f59e0b"))
                    .frame(width: dotSize, height: dotSize)
                    .overlay(Circle().stroke(ring, lineWidth: 2))
            }
        }
    }
}

struct PebbleActivityAvatarCluster: View {
    struct Entry: Identifiable {
        let id: String
        let botId: String?
        let botAvatar: String?
        let botColorHex: String
    }

    let entries: [Entry]
    let size: CGFloat
    let overlap: CGFloat
    let maxVisible: Int

    var body: some View {
        let visible = Array(entries.prefix(maxVisible))
        HStack(spacing: -overlap) {
            ForEach(Array(visible.enumerated()), id: \.element.id) { idx, item in
                PebbleActivityAvatar(
                    kind: "bot",
                    botId: item.botId,
                    botAvatar: item.botAvatar,
                    botColorHex: item.botColorHex,
                    phase: "running",
                    size: size,
                    compact: true,
                    badgeRingColor: nil
                )
                .zIndex(Double(visible.count - idx))
            }
        }
        .accessibilityHidden(true)
    }
}
