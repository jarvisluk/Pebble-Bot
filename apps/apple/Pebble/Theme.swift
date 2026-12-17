import SwiftUI

extension Color {
    init(hex: String) {
        let (r, g, b) = rgb(hex)
        self.init(.sRGB, red: r / 255, green: g / 255, blue: b / 255, opacity: 1)
    }
}

private func rgb(_ hex: String) -> (Double, Double, Double) {
    var s = hex.trimmingCharacters(in: .whitespaces)
    if s.hasPrefix("#") { s.removeFirst() }
    if s.count == 3 { s = s.map { "\($0)\($0)" }.joined() }
    let v = UInt32(s, radix: 16) ?? 0
    return (Double((v >> 16) & 0xff), Double((v >> 8) & 0xff), Double(v & 0xff))
}

func mixHex(_ a: String, _ b: String, _ wa: Double) -> String {
    let x = rgb(a), y = rgb(b)
    let w = max(0, min(1, wa))
    func ch(_ p: Double, _ q: Double) -> String { String(format: "%02x", Int((p * w + q * (1 - w)).rounded())) }
    return "#\(ch(x.0, y.0))\(ch(x.1, y.1))\(ch(x.2, y.2))"
}

func contrastText(_ hex: String) -> Color {
    let c = rgb(hex)
    let lum = (0.2126 * c.0 + 0.7152 * c.1 + 0.0722 * c.2) / 255
    return Color(hex: lum > 0.62 ? "#171717" : "#ffffff")
}

let pebbleColor = "#7aaa98"
let botColors = ["#d9774b", "#e0a23a", "#7fa14a", pebbleColor, "#5b8bb5", "#9a7bc0", "#c4605e"]

func normalizeBotHex(_ s: String?) -> String? {
    guard let raw = s, !raw.isEmpty else { return nil }
    let clean = raw.trimmingCharacters(in: .whitespacesAndNewlines)
    let utf8 = clean.utf8
    guard utf8.count == 7, utf8[utf8.startIndex] == 0x23 /* # */ else { return nil }
    var hasUpper = false
    var idx = utf8.index(after: utf8.startIndex)
    while idx < utf8.endIndex {
        let b = utf8[idx]
        if (b >= 0x30 && b <= 0x39) || (b >= 0x61 && b <= 0x66) {
            // 0-9, a-f
        } else if b >= 0x41 && b <= 0x46 {
            hasUpper = true
        } else {
            return nil
        }
        idx = utf8.index(after: idx)
    }
    return hasUpper ? clean.lowercased() : clean
}

func colorToHex(_ c: Color) -> String? {
    platformColorToHex(c)
}

func botColorHex(_ id: String, _ index: Int = -1, custom: String? = nil) -> String {
    if let c = normalizeBotHex(custom) { return c }
    let h = pebbleHash(id.isEmpty ? "?" : id)
    return botColors[index >= 0 ? index % botColors.count : Int(h % UInt32(botColors.count))]
}

struct Palette {
    var dark: Bool
    var page, card, float, formCard, s1, s2, s3, text, text2, mute: Color
    var accent, onAccent, accentSoft, sel, segmentThumb: Color
    var pink, pinkInk, lilac, lilacInk, sage, sageInk, busy, busyInk, danger, eye: Color
    var stage, stagePill, stageText, stageMute, stageAccent, swipePinTint: Color

    init(dark: Bool) {
        self.dark = dark
        self.accent = Color(hex: dark ? "#f3f1ee" : "#171717")
        onAccent = dark ? Color(hex: "#171717") : Color(hex: "#ffffff")
        page = Color(hex: dark ? "#000000" : "#ffffff")
        card = Color(hex: dark ? "#171717" : "#f6f6f7")
        float = dark ? card : Color(hex: "#ffffff")
        formCard = dark ? Color(hex: "#1c1c1e") : card
        s1 = Color(hex: dark ? "#232323" : "#ededef")
        s2 = Color(hex: dark ? "#303030" : "#e2e2e7")
        s3 = Color(hex: dark ? "#404040" : "#d1d1d8")
        text = Color(hex: dark ? "#f3f1ee" : "#171717")
        text2 = Color(hex: dark ? "#ccc7c1" : "#52525b")
        mute = Color(hex: dark ? "#948e88" : "#8e8e98")
        accentSoft = Color(hex: dark ? "#2a2a2a" : "#e6e6eb")
        sel = Color(hex: dark ? "#262626" : "#e6e6eb")
        segmentThumb = dark ? Color(hex: "#525256") : Color(hex: "#ffffff")
        pink = Color(hex: dark ? "#2c1616" : "#feecec")
        pinkInk = Color(hex: dark ? "#ff6961" : "#dc2626")
        lilac = Color(hex: dark ? "#24203a" : "#ebe7fe")
        lilacInk = Color(hex: dark ? "#b7aaf5" : "#6a55c9")
        sage = Color(hex: dark ? "#14261c" : "#e6f6ec")
        sageInk = Color(hex: dark ? "#30d158" : "#16a34a")
        busy = Color(hex: dark ? "#ff9f0a" : "#f59e0b")
        busyInk = dark ? Color(hex: "#ff9f0a") : Color(hex: "#92400e")
        danger = Color(hex: dark ? "#ff453a" : "#dc2626")
        eye = Color(hex: "#1c1917")
        stage = dark ? Color(hex: "#050505") : Color(hex: "#111110")
        stagePill = dark ? Color(hex: "#232323") : Color(hex: "#1f1d1b")
        stageText = Color(hex: "#f3f1ee")
        stageMute = dark ? Color(hex: "#9b958f") : Color(hex: "#a6a09a")
        stageAccent = Color(hex: "#5a8ec8")
        swipePinTint = dark ? Color(hex: "#3a3a3c") : Color(hex: "#171717")
    }

    static let light = Palette(dark: false)
    static let dark = Palette(dark: true)

    static func resolved(dark: Bool) -> Palette {
        dark ? .dark : .light
    }

    func bot(_ id: String, _ index: Int, custom: String? = nil) -> (accent: Color, text: Color, soft: Color) {
        let hex = botColorHex(id, index, custom: custom)
        let softHex = dark ? mixHex(hex, "#141416", 0.34) : mixHex(hex, "#ffffff", 0.24)
        return (Color(hex: hex), contrastText(hex), Color(hex: softHex))
    }

    func botCollab(_ id: String, _ index: Int, custom: String? = nil) -> (bg: Color, ink: Color) {
        let hex = botColorHex(id, index, custom: custom)
        return (
            bg: Color(hex: dark ? mixHex(hex, "#171717", 0.28) : mixHex(hex, "#ffffff", 0.16)),
            ink: Color(hex: dark ? mixHex(hex, "#ffffff", 0.72) : mixHex(hex, "#171717", 0.62))
        )
    }
}

private struct PaletteKey: EnvironmentKey {
    static let defaultValue = Palette.light
}

extension EnvironmentValues {
    var palette: Palette {
        get { self[PaletteKey.self] }
        set { self[PaletteKey.self] = newValue }
    }
}
