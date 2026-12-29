import Foundation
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
struct BotPalette: Equatable {
    let accent: Color
    let text: Color
    let bubbleBg: Color
    let bubbleText: Color
    let soft: Color
    let collabBg: Color
    let ink: Color
}
private let paletteColorCacheLock = NSLock()
private var paletteBotColorCache: [PaletteBotCacheKey: BotPalette] = [:]
private let paletteContrastDarkColor = Color(.sRGB, red: 23 / 255, green: 23 / 255, blue: 23 / 255, opacity: 1)
private let paletteContrastLightColor = Color(.sRGB, red: 1, green: 1, blue: 1, opacity: 1)

@inline(__always)
private func srgbChannelToLinear(_ c: Double) -> Double {
    let v = c / 255.0
    return v <= 0.04045 ? v / 12.92 : pow((v + 0.055) / 1.055, 2.4)
}

@inline(__always)
private func linearChannelToSrgbByte(_ c: Double) -> Double {
    let v = max(0.0, min(1.0, c))
    let s = v <= 0.0031308 ? 12.92 * v : 1.055 * pow(v, 1.0 / 2.4) - 0.055
    return max(0.0, min(255.0, (s * 255.0).rounded()))
}

private func wcagRelativeLuminance(_ c: (Double, Double, Double)) -> Double {
    0.2126 * srgbChannelToLinear(c.0) + 0.7152 * srgbChannelToLinear(c.1) + 0.0722 * srgbChannelToLinear(c.2)
}

private func wcagContrastRatioRGB(_ a: (Double, Double, Double), _ b: (Double, Double, Double)) -> Double {
    let l1 = wcagRelativeLuminance(a)
    let l2 = wcagRelativeLuminance(b)
    return (max(l1, l2) + 0.05) / (min(l1, l2) + 0.05)
}

private func rgbToOklch(_ c: (Double, Double, Double)) -> (L: Double, C: Double, H: Double) {
    let rl = srgbChannelToLinear(c.0)
    let gl = srgbChannelToLinear(c.1)
    let bl = srgbChannelToLinear(c.2)
    let l = 0.4122214708 * rl + 0.5363325363 * gl + 0.0514459929 * bl
    let m = 0.2119034982 * rl + 0.6806995451 * gl + 0.1073969566 * bl
    let s = 0.0883024619 * rl + 0.2817188376 * gl + 0.6299787005 * bl
    let l_ = cbrt(l)
    let m_ = cbrt(m)
    let s_ = cbrt(s)
    let L = 0.2104542553 * l_ + 0.7936177850 * m_ - 0.0040720468 * s_
    let a = 1.9779984951 * l_ - 2.4285922050 * m_ + 0.4505937099 * s_
    let b = 0.0259040371 * l_ + 0.7827717662 * m_ - 0.8086757660 * s_
    let C = hypot(a, b)
    var H = atan2(b, a) * 180.0 / Double.pi
    if H < 0 { H += 360.0 }
    return (L, C, H)
}

private func oklchToLinearRGB(_ L: Double, _ C: Double, _ H: Double) -> (Double, Double, Double) {
    let rad = H * Double.pi / 180.0
    let a = C * cos(rad)
    let b = C * sin(rad)
    let l_ = L + 0.3963377774 * a + 0.2158037573 * b
    let m_ = L - 0.1055613458 * a - 0.0638541728 * b
    let s_ = L - 0.0894841775 * a - 1.2914855480 * b
    let l = l_ * l_ * l_
    let m = m_ * m_ * m_
    let s = s_ * s_ * s_
    let rl = +4.0767416621 * l - 3.3077115913 * m + 0.2309699292 * s
    let gl = -1.2684380046 * l + 2.6097574011 * m - 0.3413193965 * s
    let bl = -0.0041960863 * l - 0.7034186147 * m + 1.7076147010 * s
    return (rl, gl, bl)
}

private func inSrgbGamut(_ lin: (Double, Double, Double)) -> Bool {
    lin.0 >= -0.0005 && lin.0 <= 1.0005 && lin.1 >= -0.0005 && lin.1 <= 1.0005 && lin.2 >= -0.0005 && lin.2 <= 1.0005
}

private func oklchToRGBGamut(_ L: Double, _ C: Double, _ H: Double) -> (Double, Double, Double) {
    var lin = oklchToLinearRGB(L, C, H)
    if !inSrgbGamut(lin) {
        var lo = 0.0
        var hi = C
        for _ in 0..<18 {
            let mid = (lo + hi) * 0.5
            let cand = oklchToLinearRGB(L, mid, H)
            if inSrgbGamut(cand) { lo = mid } else { hi = mid }
        }
        lin = oklchToLinearRGB(L, lo, H)
    }
    return (linearChannelToSrgbByte(lin.0), linearChannelToSrgbByte(lin.1), linearChannelToSrgbByte(lin.2))
}

@inline(__always)
private func colorFromRGB(_ c: (Double, Double, Double)) -> Color {
    Color(.sRGB, red: c.0 / 255.0, green: c.1 / 255.0, blue: c.2 / 255.0, opacity: 1)
}

func deriveBotPaletteHex(_ hex: String, dark: Bool) -> (accent: String, text: String, bubbleBg: String, bubbleText: String, soft: String, collabBg: String, ink: String) {
    let raw = rgb(hex)
    let oklch = rgbToOklch(raw)
    let L = oklch.L, C = oklch.C, H = oklch.H
    let chromatic = C > 0.02
    let white: (Double, Double, Double) = (255, 255, 255)
    let darkInk: (Double, Double, Double) = (23, 23, 23)

    func toHex(_ c: (Double, Double, Double)) -> String {
        let r = max(0, min(255, Int(c.0.rounded())))
        let g = max(0, min(255, Int(c.1.rounded())))
        let b = max(0, min(255, Int(c.2.rounded())))
        let bytes: [UInt8] = [
            0x23,
            hexLowerDigits[r >> 4], hexLowerDigits[r & 0x0f],
            hexLowerDigits[g >> 4], hexLowerDigits[g & 0x0f],
            hexLowerDigits[b >> 4], hexLowerDigits[b & 0x0f]
        ]
        return String(decoding: bytes, as: UTF8.self)
    }

    if dark {
        let bC = chromatic ? min(C, 0.16) : C
        let bL = min(max(L * 0.90, 0.46), 0.58)
        var bubbleRGB = oklchToRGBGamut(bL, bC, H)
        if wcagContrastRatioRGB(bubbleRGB, white) < 4.6 {
            var lo = 0.26
            var hi = bL
            for _ in 0..<18 {
                let mid = (lo + hi) * 0.5
                let cand = oklchToRGBGamut(mid, bC, H)
                if wcagContrastRatioRGB(cand, white) >= 4.6 { lo = mid } else { hi = mid }
            }
            bubbleRGB = oklchToRGBGamut(lo, bC, H)
        }
        let dsC = chromatic ? min(max(C * 0.40, 0.026), 0.056) : C * 0.3
        let softRGB = oklchToRGBGamut(0.285, dsC, H)
        let dcBgC = chromatic ? min(max(C * 0.36, 0.024), 0.052) : C * 0.3
        let collabBgRGB = oklchToRGBGamut(0.265, dcBgC, H)
        let dcInkC = chromatic ? min(max(C * 0.90, 0.055), 0.140) : C * 0.4
        var collabInkRGB = oklchToRGBGamut(0.79, dcInkC, H)
        if wcagContrastRatioRGB(collabInkRGB, collabBgRGB) < 5.8 {
            var lo = 0.79
            var hi = 0.96
            for _ in 0..<16 {
                let mid = (lo + hi) * 0.5
                let cand = oklchToRGBGamut(mid, dcInkC, H)
                if wcagContrastRatioRGB(cand, collabBgRGB) >= 5.8 { hi = mid } else { lo = mid }
            }
            collabInkRGB = oklchToRGBGamut(hi, dcInkC, H)
        }
        let bHex = toHex(bubbleRGB)
        return (bHex, "#ffffff", bHex, "#ffffff", toHex(softRGB), toHex(collabBgRGB), toHex(collabInkRGB))
    } else {
        let accentRGB = L > 0.88 ? oklchToRGBGamut(0.82, min(C, 0.16), H) : raw
        let onAccentHex = wcagRelativeLuminance(accentRGB) > 0.30 ? "#171717" : "#ffffff"
        let lbC = chromatic ? min(max(C * 0.34, 0.022), 0.052) : C * 0.25
        let bubbleRGB = oklchToRGBGamut(0.918, lbC, H)
        let lcBgC = chromatic ? min(max(C * 0.26, 0.018), 0.038) : C * 0.25
        let collabBgRGB = oklchToRGBGamut(0.945, lcBgC, H)
        let lcInkC = chromatic ? min(max(C * 0.85, 0.055), 0.135) : C * 0.4
        var collabInkRGB = oklchToRGBGamut(0.46, lcInkC, H)
        if wcagContrastRatioRGB(collabInkRGB, collabBgRGB) < 5.5 {
            var lo = 0.22
            var hi = 0.46
            for _ in 0..<16 {
                let mid = (lo + hi) * 0.5
                let cand = oklchToRGBGamut(mid, lcInkC, H)
                if wcagContrastRatioRGB(cand, collabBgRGB) >= 5.5 { lo = mid } else { hi = mid }
            }
            collabInkRGB = oklchToRGBGamut(lo, lcInkC, H)
        }
        let bHex = toHex(bubbleRGB)
        return (toHex(accentRGB), onAccentHex, bHex, toHex(darkInk), bHex, toHex(collabBgRGB), toHex(collabInkRGB))
    }
}

func contrastText(_ hex: String) -> Color {
    wcagRelativeLuminance(rgb(hex)) > 0.30 ? paletteContrastDarkColor : paletteContrastLightColor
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
    var pink, pinkInk, lilac, lilacInk, sage, sageInk, busy, busyInk, onBusy, danger, eye: Color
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
        onBusy = Color(hex: "#171717")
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

    func bot(_ id: String, _ index: Int, custom: String? = nil) -> BotPalette {
        let hex = botColorHex(id, index, custom: custom)
        let key = PaletteBotCacheKey(dark: dark, hex: hex)
        paletteColorCacheLock.lock()
        if let hit = paletteBotColorCache[key] {
            paletteColorCacheLock.unlock()
            return hit
        }
        paletteColorCacheLock.unlock()
        let derived = deriveBotPaletteHex(hex, dark: dark)
        let resolved = BotPalette(
            accent: Color(hex: derived.accent),
            text: Color(hex: derived.text),
            bubbleBg: Color(hex: derived.bubbleBg),
            bubbleText: Color(hex: derived.bubbleText),
            soft: Color(hex: derived.soft),
            collabBg: Color(hex: derived.collabBg),
            ink: Color(hex: derived.ink)
        )
        paletteColorCacheLock.lock()
        if paletteBotColorCache.count >= 256 { paletteBotColorCache.removeAll(keepingCapacity: true) }
        paletteBotColorCache[key] = resolved
        paletteColorCacheLock.unlock()
        return resolved
    }

    func botCollab(_ id: String, _ index: Int, custom: String? = nil) -> (bg: Color, ink: Color) {
        let pal = bot(id, index, custom: custom)
        return (bg: pal.collabBg, ink: pal.ink)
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
