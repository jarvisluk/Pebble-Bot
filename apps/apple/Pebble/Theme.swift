import SwiftUI

extension Color {
    init(hex: String) {
        let (r, g, b) = rgb(hex)
        self.init(.sRGB, red: r / 255, green: g / 255, blue: b / 255, opacity: 1)
    }
}

@inline(__always)
private func hexNibble(_ b: UInt8) -> UInt32? {
    if b >= 0x30 && b <= 0x39 { return UInt32(b - 0x30) }
    if b >= 0x61 && b <= 0x66 { return UInt32(b - 0x61 + 10) }
    if b >= 0x41 && b <= 0x46 { return UInt32(b - 0x41 + 10) }
    return nil
}

private func rgb(_ hex: String) -> (Double, Double, Double) {
    let u = hex.utf8
    var start = u.startIndex
    var end = u.endIndex
    while start < end && u[start] == 0x20 { start = u.index(after: start) }
    while end > start && u[u.index(before: end)] == 0x20 { end = u.index(before: end) }
    if start < end && u[start] == 0x23 { start = u.index(after: start) }
    let len = u.distance(from: start, to: end)
    if len == 6 {
        let i0 = start
        let i1 = u.index(after: i0)
        let i2 = u.index(after: i1)
        let i3 = u.index(after: i2)
        let i4 = u.index(after: i3)
        let i5 = u.index(after: i4)
        guard let n0 = hexNibble(u[i0]), let n1 = hexNibble(u[i1]),
              let n2 = hexNibble(u[i2]), let n3 = hexNibble(u[i3]),
              let n4 = hexNibble(u[i4]), let n5 = hexNibble(u[i5]) else { return (0, 0, 0) }
        return (Double((n0 << 4) | n1), Double((n2 << 4) | n3), Double((n4 << 4) | n5))
    }
    if len == 3 {
        let i0 = start
        let i1 = u.index(after: i0)
        let i2 = u.index(after: i1)
        guard let n0 = hexNibble(u[i0]), let n1 = hexNibble(u[i1]), let n2 = hexNibble(u[i2]) else { return (0, 0, 0) }
        return (Double((n0 << 4) | n0), Double((n1 << 4) | n1), Double((n2 << 4) | n2))
    }
    let s = String(hex[start..<end])
    let v = UInt32(s, radix: 16) ?? 0
    return (Double((v >> 16) & 0xff), Double((v >> 8) & 0xff), Double(v & 0xff))
}

private let hexLowerDigits: [UInt8] = Array("0123456789abcdef".utf8)

func mixHex(_ a: String, _ b: String, _ wa: Double) -> String {
    let x = rgb(a), y = rgb(b)
    let w = max(0, min(1, wa))
    let invW = 1 - w
    let r = max(0, min(255, Int((x.0 * w + y.0 * invW).rounded())))
    let g = max(0, min(255, Int((x.1 * w + y.1 * invW).rounded())))
    let bl = max(0, min(255, Int((x.2 * w + y.2 * invW).rounded())))
    let bytes: [UInt8] = [
        0x23,
        hexLowerDigits[r >> 4], hexLowerDigits[r & 0x0f],
        hexLowerDigits[g >> 4], hexLowerDigits[g & 0x0f],
        hexLowerDigits[bl >> 4], hexLowerDigits[bl & 0x0f]
    ]
    return String(decoding: bytes, as: UTF8.self)
}

@inline(__always)
private func mixColorRGB(_ x: (Double, Double, Double), _ y: (Double, Double, Double), _ wa: Double) -> Color {
    let w = max(0, min(1, wa))
    let invW = 1 - w
    let r = max(0, min(255, (x.0 * w + y.0 * invW).rounded()))
    let g = max(0, min(255, (x.1 * w + y.1 * invW).rounded()))
    let b = max(0, min(255, (x.2 * w + y.2 * invW).rounded()))
    return Color(.sRGB, red: r / 255, green: g / 255, blue: b / 255, opacity: 1)
}

private struct PaletteBotCacheKey: Hashable {
    let dark: Bool
    let hex: String
}
private let paletteColorCacheLock = NSLock()
private var paletteBotColorCache: [PaletteBotCacheKey: (accent: Color, text: Color, soft: Color)] = [:]
private var paletteBotCollabCache: [PaletteBotCacheKey: (bg: Color, ink: Color)] = [:]
private let paletteDarkSoftBaseRGB: (Double, Double, Double) = (20, 20, 22) // #141416
private let paletteDarkCollabBaseRGB: (Double, Double, Double) = (23, 23, 23) // #171717
private let paletteWhiteRGB: (Double, Double, Double) = (255, 255, 255) // #ffffff
private let paletteContrastDarkColor = Color(.sRGB, red: 23 / 255, green: 23 / 255, blue: 23 / 255, opacity: 1)
private let paletteContrastLightColor = Color(.sRGB, red: 1, green: 1, blue: 1, opacity: 1)

func contrastText(_ hex: String) -> Color {
    let c = rgb(hex)
    let lum = (0.2126 * c.0 + 0.7152 * c.1 + 0.0722 * c.2) / 255
    return lum > 0.62 ? paletteContrastDarkColor : paletteContrastLightColor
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
    var quotaOk, quotaOkInk, quotaWarn, quotaWarnInk, quotaLow, quotaLowInk: Color
    var stage, stagePill, stageText, stageMute, stageAccent, swipePinTint, swipeReadTint: Color
    var synKeyword, synString, synNumber, synComment, synFunc, synType, synAttr: Color
    var diffAddBg, diffDelBg, diffHunkBg: Color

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
        quotaOk = Color(hex: dark ? "#7aaa98" : "#5f917e")
        quotaOkInk = Color(hex: dark ? "#8ebaa9" : "#467363")
        quotaWarn = Color(hex: dark ? "#e0a23a" : "#cf922e")
        quotaWarnInk = Color(hex: dark ? "#e0a23a" : "#8c5d14")
        quotaLow = Color(hex: dark ? "#c4605e" : "#b85553")
        quotaLowInk = Color(hex: dark ? "#d47775" : "#9e4240")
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
        swipeReadTint = Color(hex: "#2563eb")
        synKeyword = Color(hex: dark ? "#c4b5fd" : "#7c3aed")
        synString = Color(hex: dark ? "#86efac" : "#15803d")
        synNumber = Color(hex: dark ? "#fcd34d" : "#b45309")
        synComment = Color(hex: dark ? "#9ca3af" : "#6b7280")
        synFunc = Color(hex: dark ? "#93c5fd" : "#1d4ed8")
        synType = Color(hex: dark ? "#5eead4" : "#0f766e")
        synAttr = Color(hex: dark ? "#f9a8d4" : "#be185d")
        diffAddBg = Color(hex: dark ? "#14261c" : "#e6f6ec")
        diffDelBg = Color(hex: dark ? "#2c1616" : "#feecec")
        diffHunkBg = Color(hex: dark ? "#1b2433" : "#e8eef9")
    }

    static let light = Palette(dark: false)
    static let dark = Palette(dark: true)

    static func resolved(dark: Bool) -> Palette {
        dark ? .dark : .light
    }

    func bot(_ id: String, _ index: Int, custom: String? = nil) -> (accent: Color, text: Color, soft: Color) {
        let hex = botColorHex(id, index, custom: custom)
        let key = PaletteBotCacheKey(dark: dark, hex: hex)
        paletteColorCacheLock.lock()
        if let hit = paletteBotColorCache[key] {
            paletteColorCacheLock.unlock()
            return hit
        }
        paletteColorCacheLock.unlock()
        let c = rgb(hex)
        let accent = Color(.sRGB, red: c.0 / 255, green: c.1 / 255, blue: c.2 / 255, opacity: 1)
        let lum = (0.2126 * c.0 + 0.7152 * c.1 + 0.0722 * c.2) / 255
        let textColor = lum > 0.62 ? paletteContrastDarkColor : paletteContrastLightColor
        let soft = dark ? mixColorRGB(c, paletteDarkSoftBaseRGB, 0.34) : mixColorRGB(c, paletteWhiteRGB, 0.24)
        let resolved = (accent, textColor, soft)
        paletteColorCacheLock.lock()
        if paletteBotColorCache.count >= 256 { paletteBotColorCache.removeAll(keepingCapacity: true) }
        paletteBotColorCache[key] = resolved
        paletteColorCacheLock.unlock()
        return resolved
    }

    func botCollab(_ id: String, _ index: Int, custom: String? = nil) -> (bg: Color, ink: Color) {
        let hex = botColorHex(id, index, custom: custom)
        let key = PaletteBotCacheKey(dark: dark, hex: hex)
        paletteColorCacheLock.lock()
        if let hit = paletteBotCollabCache[key] {
            paletteColorCacheLock.unlock()
            return hit
        }
        paletteColorCacheLock.unlock()
        let c = rgb(hex)
        let resolved = (
            bg: dark ? mixColorRGB(c, paletteDarkCollabBaseRGB, 0.28) : mixColorRGB(c, paletteWhiteRGB, 0.16),
            ink: dark ? mixColorRGB(c, paletteWhiteRGB, 0.72) : mixColorRGB(c, paletteDarkCollabBaseRGB, 0.62)
        )
        paletteColorCacheLock.lock()
        if paletteBotCollabCache.count >= 256 { paletteBotCollabCache.removeAll(keepingCapacity: true) }
        paletteBotCollabCache[key] = resolved
        paletteColorCacheLock.unlock()
        return resolved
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
