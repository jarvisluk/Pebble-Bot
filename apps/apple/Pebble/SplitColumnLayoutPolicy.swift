import CoreGraphics
import Foundation

enum SplitDragReleaseAction: Equatable, Sendable {
    case collapse
    case snapToMin(CGFloat)
    case snapToMax(CGFloat)
    case settle(CGFloat)
}

struct SplitColumnBounds: Equatable, Sendable {
    let minWidth: CGFloat
    let idealWidth: CGFloat
    let maxWidth: CGFloat
    let collapseThreshold: CGFloat
    let detailMinWidth: CGFloat
    let storageKey: String

    var dragHardMinWidth: CGFloat {
        max(160, min(minWidth, collapseThreshold - 18))
    }

    var dragHardMaxWidth: CGFloat {
        maxWidth + 44
    }

    func effectiveMaxWidth(containerWidth: CGFloat = 0) -> CGFloat {
        guard containerWidth.isFinite, containerWidth > 0, detailMinWidth > 0 else {
            return max(minWidth, maxWidth)
        }
        let available = floor(containerWidth - detailMinWidth)
        return max(minWidth, min(maxWidth, available))
    }

    func clampedWidth(_ raw: CGFloat, containerWidth: CGFloat = 0) -> CGFloat {
        let effMax = effectiveMaxWidth(containerWidth: containerWidth)
        guard raw.isFinite, raw > 0 else {
            return min(effMax, max(minWidth, idealWidth))
        }
        return min(effMax, max(minWidth, round(raw)))
    }

    func resolvedInitialWidth(saved: CGFloat?, containerWidth: CGFloat = 0) -> CGFloat {
        if let saved, saved.isFinite, saved > 0 {
            return clampedWidth(saved, containerWidth: containerWidth)
        }
        return clampedWidth(idealWidth, containerWidth: containerWidth)
    }

    func needsRestCorrection(
        currentWidth: CGFloat,
        containerWidth: CGFloat = 0,
        tolerance: CGFloat = 0.5
    ) -> CGFloat? {
        guard currentWidth.isFinite, currentWidth > 1 else { return nil }
        let effMax = effectiveMaxWidth(containerWidth: containerWidth)
        if currentWidth < minWidth - tolerance {
            return minWidth
        }
        if currentWidth > effMax + tolerance {
            return effMax
        }
        return nil
    }

    func resolveDragRelease(
        width: CGFloat,
        velocity: CGFloat,
        containerWidth: CGFloat = 0
    ) -> SplitDragReleaseAction {
        let effMax = effectiveMaxWidth(containerWidth: containerWidth)
        let fastFlickLeft = velocity < -950 && width < minWidth + 25
        if width <= collapseThreshold || fastFlickLeft {
            return .collapse
        }
        if width < minWidth {
            return .snapToMin(minWidth)
        }
        if width > effMax {
            return .snapToMax(effMax)
        }
        return .settle(clampedWidth(width, containerWidth: containerWidth))
    }
}

enum HubSplitColumnLayout {
    /// Stage split view: left chat sidebar + right Stage detail pane (macOS & iPadOS).
    /// Min 340pt keeps the sidebar toolbar, sub-agent cards, and bottom composer
    /// (`+`, context ring, model name, mic, send) legible without collapsing into icon-only mode.
    static let stageChat = SplitColumnBounds(
        minWidth: 340,
        idealWidth: 360,
        maxWidth: 480,
        collapseThreshold: 240,
        detailMinWidth: 400,
        storageKey: "pebble.mac.splitWidth.stageChat"
    )

    /// Main workspace split view: left Bot list / Settings sidebar + right chat/settings detail pane.
    static let mainSidebar = SplitColumnBounds(
        minWidth: 264,
        idealWidth: 300,
        maxWidth: 420,
        collapseThreshold: 196,
        detailMinWidth: 420,
        storageKey: "pebble.mac.splitWidth.mainSidebar"
    )

    /// Right-side Bot detail inspector column.
    static let inspectorMinWidth: CGFloat = 320
    static let inspectorIdealWidth: CGFloat = 360
    static let inspectorMaxWidth: CGFloat = 440

    /// Fixed left navigation rail inside BotInfoSheet.
    static let botInfoNavWidth: CGFloat = 216
}

final class SplitColumnWidthStore: @unchecked Sendable {
    static let shared = SplitColumnWidthStore()

    private let defaults: UserDefaults

    init(defaults: UserDefaults = .standard) {
        self.defaults = defaults
    }

    func loadWidth(for bounds: SplitColumnBounds, containerWidth: CGFloat = 0) -> CGFloat? {
        guard !bounds.storageKey.isEmpty,
              let num = defaults.object(forKey: bounds.storageKey) as? NSNumber else {
            return nil
        }
        let raw = CGFloat(num.doubleValue)
        guard raw.isFinite, raw > 0 else { return nil }
        return bounds.clampedWidth(raw, containerWidth: containerWidth)
    }

    func saveWidth(_ width: CGFloat, for bounds: SplitColumnBounds, containerWidth: CGFloat = 0) {
        guard !bounds.storageKey.isEmpty, width.isFinite, width > 0 else { return }
        let clamped = bounds.clampedWidth(width, containerWidth: containerWidth)
        defaults.set(Double(clamped), forKey: bounds.storageKey)
    }

    func clearWidth(for bounds: SplitColumnBounds) {
        guard !bounds.storageKey.isEmpty else { return }
        defaults.removeObject(forKey: bounds.storageKey)
    }
}
