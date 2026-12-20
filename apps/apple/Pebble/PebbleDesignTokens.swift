// GENERATED FROM pebble-kit/design/tokens.json
// DO NOT EDIT DIRECTLY — run python3 design/generate.py (or ./scripts/sync-design.sh) to update.

import SwiftUI

public enum PebbleDesignTokens {
    public struct RGBColor: Sendable, Equatable {
        public let hex: String
        public let red: Double
        public let green: Double
        public let blue: Double

        public init(hex: String, red: Double, green: Double, blue: Double) {
            self.hex = hex
            self.red = red
            self.green = green
            self.blue = blue
        }

        public var swiftUIColor: Color {
            Color(red: red, green: green, blue: blue)
        }
    }

    public enum LightColors {
        public static let page = RGBColor(hex: "#ffffff", red: 255 / 255.0, green: 255 / 255.0, blue: 255 / 255.0)
        public static let card = RGBColor(hex: "#f6f6f7", red: 246 / 255.0, green: 246 / 255.0, blue: 247 / 255.0)
        public static let formCard = RGBColor(hex: "#ffffff", red: 255 / 255.0, green: 255 / 255.0, blue: 255 / 255.0)
        public static let float = RGBColor(hex: "#ffffff", red: 255 / 255.0, green: 255 / 255.0, blue: 255 / 255.0)
        public static let s1 = RGBColor(hex: "#ededef", red: 237 / 255.0, green: 237 / 255.0, blue: 239 / 255.0)
        public static let s2 = RGBColor(hex: "#e2e2e7", red: 226 / 255.0, green: 226 / 255.0, blue: 231 / 255.0)
        public static let s3 = RGBColor(hex: "#d1d1d8", red: 209 / 255.0, green: 209 / 255.0, blue: 216 / 255.0)
        public static let text = RGBColor(hex: "#171717", red: 23 / 255.0, green: 23 / 255.0, blue: 23 / 255.0)
        public static let text2 = RGBColor(hex: "#4a4a52", red: 74 / 255.0, green: 74 / 255.0, blue: 82 / 255.0)
        public static let mute = RGBColor(hex: "#63636e", red: 99 / 255.0, green: 99 / 255.0, blue: 110 / 255.0)
        public static let accent = RGBColor(hex: "#171717", red: 23 / 255.0, green: 23 / 255.0, blue: 23 / 255.0)
        public static let accentText = RGBColor(hex: "#ffffff", red: 255 / 255.0, green: 255 / 255.0, blue: 255 / 255.0)
        public static let accentSoft = RGBColor(hex: "#e6e6eb", red: 230 / 255.0, green: 230 / 255.0, blue: 235 / 255.0)
        public static let sel = RGBColor(hex: "#e6e6eb", red: 230 / 255.0, green: 230 / 255.0, blue: 235 / 255.0)
        public static let danger = RGBColor(hex: "#b91c1c", red: 185 / 255.0, green: 28 / 255.0, blue: 28 / 255.0)
        public static let pink = RGBColor(hex: "#fde8e8", red: 253 / 255.0, green: 232 / 255.0, blue: 232 / 255.0)
        public static let pinkInk = RGBColor(hex: "#b91c1c", red: 185 / 255.0, green: 28 / 255.0, blue: 28 / 255.0)
        public static let lilac = RGBColor(hex: "#ede9fe", red: 237 / 255.0, green: 233 / 255.0, blue: 254 / 255.0)
        public static let lilacInk = RGBColor(hex: "#6d28d9", red: 109 / 255.0, green: 40 / 255.0, blue: 217 / 255.0)
        public static let sage = RGBColor(hex: "#dcfce7", red: 220 / 255.0, green: 252 / 255.0, blue: 231 / 255.0)
        public static let sageInk = RGBColor(hex: "#15803d", red: 21 / 255.0, green: 128 / 255.0, blue: 61 / 255.0)
        public static let busy = RGBColor(hex: "#d97706", red: 217 / 255.0, green: 119 / 255.0, blue: 6 / 255.0)
        public static let busyInk = RGBColor(hex: "#b45309", red: 180 / 255.0, green: 83 / 255.0, blue: 9 / 255.0)
        public static let swThumb = RGBColor(hex: "#ffffff", red: 255 / 255.0, green: 255 / 255.0, blue: 255 / 255.0)
        public static let qrBg = RGBColor(hex: "#ffffff", red: 255 / 255.0, green: 255 / 255.0, blue: 255 / 255.0)
        public static let eye = RGBColor(hex: "#1c1917", red: 28 / 255.0, green: 25 / 255.0, blue: 23 / 255.0)
        public static let stage = RGBColor(hex: "#111110", red: 17 / 255.0, green: 17 / 255.0, blue: 16 / 255.0)
        public static let stagePill = RGBColor(hex: "#1f1d1b", red: 31 / 255.0, green: 29 / 255.0, blue: 27 / 255.0)
        public static let stageText = RGBColor(hex: "#f3f1ee", red: 243 / 255.0, green: 241 / 255.0, blue: 238 / 255.0)
        public static let stageMute = RGBColor(hex: "#a39d97", red: 163 / 255.0, green: 157 / 255.0, blue: 151 / 255.0)
        public static let stageOk = RGBColor(hex: "#22c55e", red: 34 / 255.0, green: 197 / 255.0, blue: 94 / 255.0)
        public static let stageConnect = RGBColor(hex: "#5a8ec8", red: 90 / 255.0, green: 142 / 255.0, blue: 200 / 255.0)
        public static let stageDangerBg = RGBColor(hex: "#3b1212", red: 59 / 255.0, green: 18 / 255.0, blue: 18 / 255.0)
        public static let stageDangerInk = RGBColor(hex: "#fecaca", red: 254 / 255.0, green: 202 / 255.0, blue: 202 / 255.0)
    }

    public enum DarkColors {
        public static let page = RGBColor(hex: "#000000", red: 0 / 255.0, green: 0 / 255.0, blue: 0 / 255.0)
        public static let card = RGBColor(hex: "#171717", red: 23 / 255.0, green: 23 / 255.0, blue: 23 / 255.0)
        public static let formCard = RGBColor(hex: "#1c1c1e", red: 28 / 255.0, green: 28 / 255.0, blue: 30 / 255.0)
        public static let float = RGBColor(hex: "#1c1c1e", red: 28 / 255.0, green: 28 / 255.0, blue: 30 / 255.0)
        public static let s1 = RGBColor(hex: "#232323", red: 35 / 255.0, green: 35 / 255.0, blue: 35 / 255.0)
        public static let s2 = RGBColor(hex: "#303030", red: 48 / 255.0, green: 48 / 255.0, blue: 48 / 255.0)
        public static let s3 = RGBColor(hex: "#404040", red: 64 / 255.0, green: 64 / 255.0, blue: 64 / 255.0)
        public static let text = RGBColor(hex: "#f3f1ee", red: 243 / 255.0, green: 241 / 255.0, blue: 238 / 255.0)
        public static let text2 = RGBColor(hex: "#ccc7c1", red: 204 / 255.0, green: 199 / 255.0, blue: 193 / 255.0)
        public static let mute = RGBColor(hex: "#a39d97", red: 163 / 255.0, green: 157 / 255.0, blue: 151 / 255.0)
        public static let accent = RGBColor(hex: "#f3f1ee", red: 243 / 255.0, green: 241 / 255.0, blue: 238 / 255.0)
        public static let accentText = RGBColor(hex: "#171717", red: 23 / 255.0, green: 23 / 255.0, blue: 23 / 255.0)
        public static let accentSoft = RGBColor(hex: "#2a2a2a", red: 42 / 255.0, green: 42 / 255.0, blue: 42 / 255.0)
        public static let sel = RGBColor(hex: "#262626", red: 38 / 255.0, green: 38 / 255.0, blue: 38 / 255.0)
        public static let danger = RGBColor(hex: "#ff6961", red: 255 / 255.0, green: 105 / 255.0, blue: 97 / 255.0)
        public static let pink = RGBColor(hex: "#2c1616", red: 44 / 255.0, green: 22 / 255.0, blue: 22 / 255.0)
        public static let pinkInk = RGBColor(hex: "#ff6961", red: 255 / 255.0, green: 105 / 255.0, blue: 97 / 255.0)
        public static let lilac = RGBColor(hex: "#24203a", red: 36 / 255.0, green: 32 / 255.0, blue: 58 / 255.0)
        public static let lilacInk = RGBColor(hex: "#b7aaf5", red: 183 / 255.0, green: 170 / 255.0, blue: 245 / 255.0)
        public static let sage = RGBColor(hex: "#14261c", red: 20 / 255.0, green: 38 / 255.0, blue: 28 / 255.0)
        public static let sageInk = RGBColor(hex: "#30d158", red: 48 / 255.0, green: 209 / 255.0, blue: 88 / 255.0)
        public static let busy = RGBColor(hex: "#ff9f0a", red: 255 / 255.0, green: 159 / 255.0, blue: 10 / 255.0)
        public static let busyInk = RGBColor(hex: "#ff9f0a", red: 255 / 255.0, green: 159 / 255.0, blue: 10 / 255.0)
        public static let swThumb = RGBColor(hex: "#f3f1ee", red: 243 / 255.0, green: 241 / 255.0, blue: 238 / 255.0)
        public static let qrBg = RGBColor(hex: "#ffffff", red: 255 / 255.0, green: 255 / 255.0, blue: 255 / 255.0)
        public static let eye = RGBColor(hex: "#1c1917", red: 28 / 255.0, green: 25 / 255.0, blue: 23 / 255.0)
        public static let stage = RGBColor(hex: "#050505", red: 5 / 255.0, green: 5 / 255.0, blue: 5 / 255.0)
        public static let stagePill = RGBColor(hex: "#232323", red: 35 / 255.0, green: 35 / 255.0, blue: 35 / 255.0)
        public static let stageText = RGBColor(hex: "#f3f1ee", red: 243 / 255.0, green: 241 / 255.0, blue: 238 / 255.0)
        public static let stageMute = RGBColor(hex: "#9b958f", red: 155 / 255.0, green: 149 / 255.0, blue: 143 / 255.0)
        public static let stageOk = RGBColor(hex: "#30d158", red: 48 / 255.0, green: 209 / 255.0, blue: 88 / 255.0)
        public static let stageConnect = RGBColor(hex: "#7cb0e4", red: 124 / 255.0, green: 176 / 255.0, blue: 228 / 255.0)
        public static let stageDangerBg = RGBColor(hex: "#2c1616", red: 44 / 255.0, green: 22 / 255.0, blue: 22 / 255.0)
        public static let stageDangerInk = RGBColor(hex: "#ff6961", red: 255 / 255.0, green: 105 / 255.0, blue: 97 / 255.0)
    }

    public enum Typography {
        public static let xsSize: CGFloat = 12
        public static let xsLineHeightScale: CGFloat = 1.35
        public static let smSize: CGFloat = 13
        public static let smLineHeightScale: CGFloat = 1.4
        public static let baseSize: CGFloat = 14
        public static let baseLineHeightScale: CGFloat = 1.43
        public static let mdSize: CGFloat = 15
        public static let mdLineHeightScale: CGFloat = 1.45
        public static let bodySize: CGFloat = 16
        public static let bodyLineHeightScale: CGFloat = 1.5
        public static let lgSize: CGFloat = 17
        public static let lgLineHeightScale: CGFloat = 1.4
        public static let xlSize: CGFloat = 20
        public static let xlLineHeightScale: CGFloat = 1.3
        public static let heroSize: CGFloat = 22
        public static let heroLineHeightScale: CGFloat = 1.27
    }

    public enum Spacing {
        public static let xs: CGFloat = 4
        public static let sm: CGFloat = 8
        public static let md: CGFloat = 12
        public static let lg: CGFloat = 16
        public static let xl: CGFloat = 24
        public static let xxl: CGFloat = 32
        public static let barHeight: CGFloat = 48
    }

    public enum Radii {
        public static let sm: CGFloat = 8
        public static let row: CGFloat = 12
        public static let md: CGFloat = 16
        public static let bubble: CGFloat = 20
        public static let card: CGFloat = 24
        public static let pill: CGFloat = 9999
    }

    public enum Elevation {
        public static let hairlineBorderWidth: CGFloat = 1
        public static let borderLightAlpha: Double = 0.08
        public static let borderDarkAlpha: Double = 0.12
        public static let glassBlurRadius: CGFloat = 20
        public static let glassLightFillAlpha: Double = 0.72
        public static let glassDarkFillAlpha: Double = 0.64
        public static let glassHighlightStrokeAlpha: Double = 0.18
        public static let shadowSubtleY: CGFloat = 2
        public static let shadowSubtleBlur: CGFloat = 8
        public static let shadowFloatingY: CGFloat = 8
        public static let shadowFloatingBlur: CGFloat = 24
    }

    public enum ZIndex {
        public static let base: Double = 0
        public static let sticky: Double = 20
        public static let overlay: Double = 40
        public static let toast: Double = 60
    }
}
