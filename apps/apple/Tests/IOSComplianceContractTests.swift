import AppKit
import SwiftUI

func platformColorToHex(_ c: Color) -> String? {
    guard let srgb = NSColor(c).usingColorSpace(.sRGB) else { return nil }
    let r = max(0, min(255, Int(round(srgb.redComponent * 255))))
    let g = max(0, min(255, Int(round(srgb.greenComponent * 255))))
    let b = max(0, min(255, Int(round(srgb.blueComponent * 255))))
    return String(format: "#%02x%02x%02x", r, g, b)
}

@main
enum IOSComplianceContractTests {
    private static var failures = 0

    static func main() {
        verifyPalette(Palette(dark: true), name: "dark")
        verifyPalette(Palette(dark: false), name: "light")

        if botColors.count != 7 {
            fputs("FAIL [botColors.count]: expected 7, got \(botColors.count)\n", stderr)
            failures += 1
        }
        assertWCAG(fg: contrastText("#ffffff"), bg: .white, minRatio: 17.0, label: "contrastText(#ffffff) on white")
        assertWCAG(fg: contrastText("#171717"), bg: Color(hex: "#171717"), minRatio: 17.0, label: "contrastText(#171717) on #171717")

        for (index, hex) in botColors.enumerated() {
            let fg = contrastText(hex)
            let bg = Color(hex: hex)
            assertWCAG(fg: fg, bg: bg, minRatio: 2.9, label: "botColors[\(index)] (\(hex))")
        }

        if failures > 0 {
            fputs("FAILED \(failures) checks\n", stderr)
            exit(1)
        }
        print("OK: IOSComplianceContractTests passed")
    }

    private static func verifyPalette(_ p: Palette, name: String) {
        assertWCAG(fg: p.onAccent, bg: p.accent, minRatio: 4.5, label: "\(name).onAccent on accent")
        assertWCAG(fg: p.text, bg: p.page, minRatio: 4.5, label: "\(name).text on page")
        assertWCAG(fg: p.text, bg: p.card, minRatio: 4.5, label: "\(name).text on card")
        assertWCAG(fg: p.text, bg: p.formCard, minRatio: 4.5, label: "\(name).text on formCard")
        assertWCAG(fg: p.text2, bg: p.page, minRatio: 4.5, label: "\(name).text2 on page")
        assertWCAG(fg: p.text2, bg: p.card, minRatio: 4.5, label: "\(name).text2 on card")
        assertWCAG(fg: p.busyInk, bg: p.s1, minRatio: 4.5, label: "\(name).busyInk on s1")
        assertWCAG(fg: p.busyInk, bg: p.card, minRatio: 4.5, label: "\(name).busyInk on card")
        assertWCAG(fg: p.stageText, bg: p.stagePill, minRatio: 4.5, label: "\(name).stageText on stagePill")
        assertWCAG(fg: p.stageText, bg: p.stage, minRatio: 4.5, label: "\(name).stageText on stage")
        assertWCAG(fg: .white, bg: p.swipePinTint, minRatio: 4.5, label: "\(name).white on swipePinTint")
        assertWCAG(fg: p.danger, bg: p.page, minRatio: 4.5, label: "\(name).danger on page")
        assertWCAG(fg: .white, bg: p.danger, minRatio: 3.0, label: "\(name).white on danger")
    }

    private static func assertWCAG(fg: Color, bg: Color, minRatio: Double, label: String) {
        guard let r = contrastRatio(fg: fg, bg: bg) else {
            fputs("FAIL [\(label)]: unable to extract sRGB components\n", stderr)
            failures += 1
            return
        }
        if r < minRatio {
            fputs(String(format: "FAIL [%@]: contrast %.2f < %.2f\n", label, r, minRatio), stderr)
            failures += 1
        }
    }

    private static func contrastRatio(fg: Color, bg: Color) -> Double? {
        guard let l1 = luminance(fg), let l2 = luminance(bg) else { return nil }
        return (max(l1, l2) + 0.05) / (min(l1, l2) + 0.05)
    }

    private static func luminance(_ c: Color) -> Double? {
        guard let srgb = NSColor(c).usingColorSpace(.sRGB) else { return nil }
        func lin(_ x: Double) -> Double {
            x <= 0.03928 ? x / 12.92 : pow((x + 0.055) / 1.055, 2.4)
        }
        return 0.2126 * lin(srgb.redComponent) + 0.7152 * lin(srgb.greenComponent) + 0.0722 * lin(srgb.blueComponent)
    }
}
