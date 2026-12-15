import SwiftUI
import UIKit

enum PebbleBrand {
    static let brandHex = "#7aaa98"
    static let eyeHex = "#1c1917"
    static let paletteHexes = [
        "#d9774b", "#e0a23a", "#7fa14a", brandHex, "#5b8bb5", "#9a7bc0", "#c4605e",
    ]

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
        let h = pebbleHash(id)
        return paletteHexes[Int(h % UInt32(paletteHexes.count))]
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

private func pebbleGlyphTransform(in rect: CGRect) -> CGAffineTransform {
    let side = min(rect.width, rect.height)
    let k = side / 100.0
    return CGAffineTransform(translationX: rect.midX - side / 2.0, y: rect.midY - side / 2.0).scaledBy(x: k, y: k)
}

private struct ParametricPebbleBody: Shape {
    let frame: PebbleFrame
    func path(in rect: CGRect) -> Path {
        let rad = frame.bodyRotDeg * .pi / 180.0
        let rotate = CGAffineTransform(translationX: 50, y: 50).rotated(by: rad).translatedBy(x: -50, y: -50)
        return Path(pebblePath(frame.corners, transform: rotate.concatenating(pebbleGlyphTransform(in: rect))))
    }
}

private struct ParametricPebbleEyes: Shape {
    let frame: PebbleFrame
    let compact: Bool
    func path(in rect: CGRect) -> Path {
        let t = pebbleGlyphTransform(in: rect)
        let eyes = compact ? compactEyes() : frame.eyes
        var combined = Path()
        for e in eyes {
            combined.addPath(Path(pebbleEyePath(e, transform: t)))
        }
        return combined
    }

    private func compactEyes() -> [PebbleEye] {
        guard frame.eyes.count == 2 else { return frame.eyes }
        let mid = (frame.eyes[0].cx + frame.eyes[1].cx) / 2.0
        let ex = 50.0 + (mid - 50.0) * 0.55
        let gap = 20.5
        return [ex - gap / 2.0, ex + gap / 2.0].map { cx in
            var e = frame.eyes[0]
            e.width *= 1.16
            e.height *= 10.6 / 9.5
            e.rx = min(e.width, e.height) / 2.0
            e.cx = cx
            e.x = cx - e.width / 2.0
            e.y = e.cy - e.height / 2.0
            return e
        }
    }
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
                let id = (botId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                let frame = pebbleFrame(pebbleParams(resolvePebbleSeed(id: id, avatar: botAvatar)), t: 0, busy: false)
                ParametricPebbleBody(frame: frame)
                    .fill(PebbleBrand.color(botColorHex).opacity(isLuminanceReduced ? 0.78 : 1.0))
                ParametricPebbleEyes(frame: frame, compact: compact)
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
