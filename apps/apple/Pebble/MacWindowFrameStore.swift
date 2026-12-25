import CoreGraphics
import Foundation

struct SavedWindowFrame: Codable, Equatable, Sendable {
    var x: Double
    var y: Double
    var width: Double
    var height: Double

    init(x: Double, y: Double, width: Double, height: Double) {
        self.x = x
        self.y = y
        self.width = width
        self.height = height
    }

    init(rect: CGRect) {
        self.x = Double(round(rect.origin.x))
        self.y = Double(round(rect.origin.y))
        self.width = Double(round(rect.size.width))
        self.height = Double(round(rect.size.height))
    }

    var rect: CGRect {
        CGRect(x: x, y: y, width: width, height: height)
    }

    var isValid: Bool {
        x.isFinite && y.isFinite && width.isFinite && height.isFinite && width > 0 && height > 0
    }
}

struct ResolvedWindowFrame: Equatable, Sendable {
    var frame: CGRect
    var shouldCenter: Bool
}

enum MacWindowFramePolicy {
    static let defaultMainSize = CGSize(width: 1220, height: 780)
    static let regressionMainSize = CGSize(width: 1280, height: 800)
    static let minMainSize = CGSize(width: 760, height: 540)

    static let defaultStandaloneDesktopSize = CGSize(width: 1280, height: 720)
    static let minStandaloneDesktopSize = CGSize(width: 320, height: 240)

    static func normalizeHostKey(_ rawKey: String) -> String {
        let trimmed = rawKey.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        return trimmed.isEmpty ? "local" : trimmed
    }

    static func isValidFrame(_ rect: CGRect, minSize: CGSize) -> Bool {
        guard rect.origin.x.isFinite,
              rect.origin.y.isFinite,
              rect.size.width.isFinite,
              rect.size.height.isFinite else { return false }
        let minValidW = max(120, min(minSize.width, 200))
        let minValidH = max(120, min(minSize.height, 200))
        return rect.size.width >= minValidW && rect.size.height >= minValidH
    }

    static func shouldPersistFrame(
        isFullScreen: Bool,
        isMiniaturized: Bool,
        isApplyingProgrammaticFrame: Bool,
        isEphemeral: Bool
    ) -> Bool {
        !isFullScreen && !isMiniaturized && !isApplyingProgrammaticFrame && !isEphemeral
    }

    static func clampedSize(_ size: CGSize, minSize: CGSize, in visibleFrame: CGRect) -> CGSize {
        let maxW = max(1, floor(visibleFrame.width))
        let maxH = max(1, floor(visibleFrame.height))
        let effMinW = min(max(1, minSize.width), maxW)
        let effMinH = min(max(1, minSize.height), maxH)
        let w = min(maxW, max(effMinW, round(size.width)))
        let h = min(maxH, max(effMinH, round(size.height)))
        return CGSize(width: w, height: h)
    }

    static func centeredFrame(size: CGSize, minSize: CGSize, in visibleFrame: CGRect) -> CGRect {
        let clamped = clampedSize(size, minSize: minSize, in: visibleFrame)
        let x = round(visibleFrame.minX + (visibleFrame.width - clamped.width) / 2.0)
        let y = round(visibleFrame.minY + (visibleFrame.height - clamped.height) / 2.0)
        return CGRect(x: x, y: y, width: clamped.width, height: clamped.height)
    }

    /// Resolves the window frame to apply on open/reopen, safely clamping saved bounds to the
    /// best matching connected screen (or centering on the fallback screen if the display was
    /// disconnected or no valid saved frame exists).
    static func resolveFrame(
        saved: CGRect?,
        defaultSize: CGSize,
        minSize: CGSize,
        availableVisibleFrames: [CGRect],
        fallbackVisibleFrame: CGRect
    ) -> ResolvedWindowFrame {
        let validScreens = availableVisibleFrames.filter {
            $0.origin.x.isFinite && $0.origin.y.isFinite && $0.width > 0 && $0.height > 0
        }
        let fallback: CGRect = {
            if fallbackVisibleFrame.origin.x.isFinite,
               fallbackVisibleFrame.origin.y.isFinite,
               fallbackVisibleFrame.width > 0,
               fallbackVisibleFrame.height > 0 {
                return fallbackVisibleFrame
            }
            return validScreens.first ?? CGRect(x: 0, y: 0, width: 1440, height: 900)
        }()

        guard let saved, isValidFrame(saved, minSize: minSize) else {
            return ResolvedWindowFrame(
                frame: centeredFrame(size: defaultSize, minSize: minSize, in: fallback),
                shouldCenter: true
            )
        }

        var bestScreen: CGRect?
        var bestArea: CGFloat = 0
        for screen in validScreens {
            let inter = saved.intersection(screen)
            if !inter.isNull && !inter.isEmpty {
                let area = inter.width * inter.height
                if area > bestArea {
                    bestArea = area
                    bestScreen = screen
                }
            }
        }

        if let target = bestScreen {
            let clamped = clampedSize(saved.size, minSize: minSize, in: target)
            let maxOriginX = max(target.minX, target.maxX - clamped.width)
            let maxOriginY = max(target.minY, target.maxY - clamped.height)
            let clampedX = min(max(round(saved.origin.x), target.minX), maxOriginX)
            let clampedY = min(max(round(saved.origin.y), target.minY), maxOriginY)
            return ResolvedWindowFrame(
                frame: CGRect(x: clampedX, y: clampedY, width: clamped.width, height: clamped.height),
                shouldCenter: false
            )
        }

        // Saved display is no longer connected: keep the user's preferred size (clamped) centered on fallback.
        return ResolvedWindowFrame(
            frame: centeredFrame(size: saved.size, minSize: minSize, in: fallback),
            shouldCenter: false
        )
    }
}

final class MacWindowFrameStore: @unchecked Sendable {
    static let shared = MacWindowFrameStore()

    private let defaults: UserDefaults
    private let mainFrameKey: String
    private let standaloneFramePrefix: String
    private let selectedBotKey: String

    init(
        defaults: UserDefaults = .standard,
        mainFrameKey: String = "pebble.mac.mainWindowFrame",
        standaloneFramePrefix: String = "pebble.desktop.windowFrame",
        selectedBotKey: String = "pebble.lastSelectedBotId"
    ) {
        self.defaults = defaults
        self.mainFrameKey = mainFrameKey
        self.standaloneFramePrefix = standaloneFramePrefix
        self.selectedBotKey = selectedBotKey
    }

    func loadMainFrame() -> CGRect? {
        loadRect(forKey: mainFrameKey)
    }

    func saveMainFrame(_ rect: CGRect) {
        saveRect(rect, forKey: mainFrameKey, minSize: MacWindowFramePolicy.minMainSize)
    }

    func clearMainFrame() {
        defaults.removeObject(forKey: mainFrameKey)
    }

    func loadStandaloneFrame(forHost hostKey: String) -> CGRect? {
        loadRect(forKey: standaloneKey(forHost: hostKey))
    }

    func saveStandaloneFrame(_ rect: CGRect, forHost hostKey: String) {
        saveRect(rect, forKey: standaloneKey(forHost: hostKey), minSize: MacWindowFramePolicy.minStandaloneDesktopSize)
    }

    func clearStandaloneFrame(forHost hostKey: String) {
        defaults.removeObject(forKey: standaloneKey(forHost: hostKey))
    }

    func loadLastSelectedBotId() -> String? {
        guard let raw = defaults.string(forKey: selectedBotKey)?
            .trimmingCharacters(in: .whitespacesAndNewlines),
              !raw.isEmpty else { return nil }
        return raw
    }

    func saveLastSelectedBotId(_ botId: String?) {
        let trimmed = (botId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmed.isEmpty {
            defaults.removeObject(forKey: selectedBotKey)
        } else {
            defaults.set(trimmed, forKey: selectedBotKey)
        }
    }

    private func standaloneKey(forHost hostKey: String) -> String {
        "\(standaloneFramePrefix).\(MacWindowFramePolicy.normalizeHostKey(hostKey))"
    }

    private func loadRect(forKey key: String) -> CGRect? {
        guard let dict = defaults.dictionary(forKey: key),
              let x = dict["x"] as? Double,
              let y = dict["y"] as? Double,
              let w = dict["width"] as? Double,
              let h = dict["height"] as? Double else {
            return nil
        }
        let saved = SavedWindowFrame(x: x, y: y, width: w, height: h)
        return saved.isValid ? saved.rect : nil
    }

    private func saveRect(_ rect: CGRect, forKey key: String, minSize: CGSize) {
        guard MacWindowFramePolicy.isValidFrame(rect, minSize: minSize) else { return }
        let saved = SavedWindowFrame(rect: rect)
        defaults.set(
            [
                "x": saved.x,
                "y": saved.y,
                "width": saved.width,
                "height": saved.height,
            ],
            forKey: key
        )
    }
}
