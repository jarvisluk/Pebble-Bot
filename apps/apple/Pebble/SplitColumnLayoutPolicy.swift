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

enum MainInspectorPresentation: Equatable, Sendable {
    case sheet
    case columnAutoCollapseSidebar
    case columnKeepSidebar
}

struct StageColumnVisibilityReconciliation: Equatable, Sendable {
    let forceDetailOnly: Bool
    let shouldAutoPresentChatSheet: Bool
    let shouldSaveWidePreference: Bool
}

enum SettingsSidebarTransition: Equatable, Sendable {
    case expandToAll
    case collapseToDetailOnly
    case unchanged
}

/// Width-driven adaptive layout thresholds for medium viewports (e.g. unfolded portrait
/// foldables ~626–669pt and iPad Split View windows) without hardcoding device idioms.
enum AdaptiveWidthLayoutPolicy {
    /// Minimum container width required for side-by-side Stage (chat sidebar >= 340pt + Stage >= 400pt).
    static let stageSideBySideMinWidth: CGFloat = 760

    /// Minimum readable form width inside BotInfoSheet when the 216pt inner rail is visible.
    static let botInfoFormMinWidth: CGFloat = 460
    static let botInfoInnerRailMinDetailWidth: CGFloat = HubSplitColumnLayout.botInfoNavWidth + botInfoFormMinWidth

    /// Outer sidebar auto-collapses when entering BotInfoSheet below this total window width
    /// so the form gets full unfolded-portrait width (~626–669pt) instead of 360–405pt.
    static let botInfoKeepOuterSidebarMinWidth: CGFloat = 760

    /// Minimum container width required for side-by-side Settings sidebar + detail without
    /// the sidebar floating as an overlay on top of the detail pane.
    static let settingsKeepSidebarMinWidth: CGFloat = 760

    /// Below 720pt (chat 400pt + inspector 320pt), present Inspector as a sheet overlay so chat is never crushed.
    static let mainInspectorSheetMaxWidth: CGFloat = 720

    /// Below 980pt (sidebar 264pt + chat 400pt + inspector 320pt), auto-collapse left sidebar on macOS
    /// or present Inspector as a native sheet on touch viewports (iOS/iPadOS) to avoid 3-column overflow.
    static let mainThreeColumnMinWidth: CGFloat = 980

    /// Minimum width for two-column remote desktop grid tiles.
    static let desktopGridTwoColumnMinWidth: CGFloat = 560

    static func canShowStageSideBySide(
        compact: Bool,
        verticalCompact: Bool,
        availableWidth: CGFloat
    ) -> Bool {
        guard !compact, !verticalCompact else { return false }
        guard availableWidth.isFinite, availableWidth > 0 else { return true }
        return availableWidth >= stageSideBySideMinWidth
    }

    static func reconcileStageColumnVisibilityChange(
        canShowSideBySide: Bool,
        isDetailOnly: Bool,
        isFullscreen: Bool
    ) -> StageColumnVisibilityReconciliation {
        if !canShowSideBySide {
            return StageColumnVisibilityReconciliation(
                forceDetailOnly: !isDetailOnly,
                shouldAutoPresentChatSheet: false,
                shouldSaveWidePreference: false
            )
        }
        return StageColumnVisibilityReconciliation(
            forceDetailOnly: false,
            shouldAutoPresentChatSheet: false,
            shouldSaveWidePreference: !isFullscreen
        )
    }

    static func shouldShowBotInfoInnerRail(
        compact: Bool,
        detailWidth: CGFloat
    ) -> Bool {
        guard !compact else { return false }
        guard detailWidth.isFinite, detailWidth > 0 else { return true }
        return detailWidth >= botInfoInnerRailMinDetailWidth
    }

    static func shouldAutoCollapseMainSidebarForBotInfo(
        compact: Bool,
        containerWidth: CGFloat
    ) -> Bool {
        guard !compact else { return false }
        guard containerWidth.isFinite, containerWidth > 0 else { return false }
        return containerWidth < botInfoKeepOuterSidebarMinWidth
    }

    static func settingsSidebarTransition(
        compact: Bool,
        containerWidth: CGFloat,
        hasSpecificTab: Bool,
        currentIsDetailOnly: Bool
    ) -> SettingsSidebarTransition {
        guard !compact else { return .unchanged }
        let knownWidth = containerWidth.isFinite && containerWidth > 0
        if knownWidth && containerWidth < settingsKeepSidebarMinWidth {
            return hasSpecificTab && !currentIsDetailOnly ? .collapseToDetailOnly : .unchanged
        }
        return currentIsDetailOnly ? .expandToAll : .unchanged
    }

    static func mainInspectorPresentation(
        compact: Bool,
        containerWidth: CGFloat,
        preferSheetBelowThreeColumn: Bool = true
    ) -> MainInspectorPresentation {
        if compact { return .sheet }
        guard containerWidth.isFinite, containerWidth > 0 else { return .columnKeepSidebar }
        if preferSheetBelowThreeColumn {
            return containerWidth < mainThreeColumnMinWidth ? .sheet : .columnKeepSidebar
        }
        if containerWidth < mainInspectorSheetMaxWidth {
            return .sheet
        }
        if containerWidth < mainThreeColumnMinWidth {
            return .columnAutoCollapseSidebar
        }
        return .columnKeepSidebar
    }

    static func shouldShowDesktopGridTwoColumns(
        compact: Bool,
        availableWidth: CGFloat
    ) -> Bool {
        guard !compact else { return false }
        guard availableWidth.isFinite, availableWidth > 0 else { return true }
        return availableWidth >= desktopGridTwoColumnMinWidth
    }
}

enum CompactTransitionPolicy {
    /// When folding from regular (`!compact`) to compact (`compact`) while viewing BotInfo,
    /// preserve the active section in `botInfoCompactSection` instead of dropping back to the section list.
    static func reconcileBotInfoCompactSection<Section: Equatable>(
        wasCompact: Bool,
        isCompact: Bool,
        activeBotInfoId: String?,
        currentSection: Section,
        currentCompactSection: Section?
    ) -> Section? {
        guard activeBotInfoId != nil else { return nil }
        if !wasCompact && isCompact {
            return currentCompactSection ?? currentSection
        }
        return currentCompactSection
    }

    /// When folding from regular to compact (or unfolding) while viewing Settings, keep the active tab open
    /// (falling back to `defaultTab` just like the wide split view does when `settingsTab == nil`).
    static func reconcileSettingsTab<Tab: Equatable>(
        wasCompact: Bool,
        isCompact: Bool,
        inSettings: Bool,
        currentTab: Tab?,
        defaultTab: Tab
    ) -> Tab? {
        guard inSettings else { return currentTab }
        if !wasCompact && isCompact {
            return currentTab ?? defaultTab
        }
        if wasCompact && !isCompact {
            return currentTab ?? defaultTab
        }
        return currentTab
    }

    /// When folding from regular to compact while actively viewing a Bot chat or BotInfo,
    /// keep the detail column pushed on the compact NavigationStack instead of popping back to the Bot list.
    static func shouldKeepDetailColumnOnFold(
        wasCompact: Bool,
        isCompact: Bool,
        selectedBotId: String?,
        inSettings: Bool,
        botInfoBotId: String?
    ) -> Bool {
        guard !wasCompact && isCompact else { return false }
        if botInfoBotId != nil { return true }
        if !inSettings, let selectedBotId, !selectedBotId.isEmpty { return true }
        return false
    }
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

enum ChatHeaderTitleLayoutPolicy {
    /// Computes the maximum width for the leading-aligned iOS/iPadOS chat header title pill
    /// so long bot names tail-truncate cleanly without squeezing trailing toolbar buttons or task pills.
    static func maxWidth(
        containerWidth: CGFloat,
        compact: Bool,
        hasRunningTasks: Bool,
        hasBlockedTasks: Bool
    ) -> CGFloat {
        let width = (containerWidth.isFinite && containerWidth > 0) ? containerWidth : (compact ? 375 : 700)
        if compact {
            let leadingReserve: CGFloat = 68
            let trailingReserve: CGFloat = hasBlockedTasks ? 178 : (hasRunningTasks ? 140 : 116)
            return max(116, floor(width - leadingReserve - trailingReserve))
        }
        let leadingReserve: CGFloat = 72
        let trailingReserve: CGFloat = hasBlockedTasks ? 284 : (hasRunningTasks ? 246 : 216)
        return max(140, min(420, floor(width - leadingReserve - trailingReserve)))
    }
}
