import CoreGraphics
import Foundation

@main
enum SplitColumnLayoutTests {
    private static var passed = 0
    private static var failed = 0

    private static func expectEqual<T: Equatable>(
        _ actual: T,
        _ expected: T,
        _ label: String,
        file: StaticString = #file,
        line: UInt = #line
    ) {
        if actual == expected {
            passed += 1
        } else {
            failed += 1
            fputs("FAIL [\(label)] (\(file):\(line))\n  expected: \(expected)\n  actual:   \(actual)\n", stderr)
        }
    }

    private static func expectTrue(
        _ condition: Bool,
        _ label: String,
        file: StaticString = #file,
        line: UInt = #line
    ) {
        if condition {
            passed += 1
        } else {
            failed += 1
            fputs("FAIL [\(label)] (\(file):\(line))\n", stderr)
        }
    }

    static func main() {
        let stage = HubSplitColumnLayout.stageChat
        let main = HubSplitColumnLayout.mainSidebar

        // 1. Comfortable minimum & default bounds.
        expectTrue(stage.minWidth >= 340, "stage_min_width_comfortable")
        expectTrue(stage.idealWidth >= stage.minWidth, "stage_ideal_ge_min")
        expectTrue(stage.maxWidth > stage.idealWidth, "stage_max_gt_ideal")
        expectTrue(stage.detailMinWidth >= 400, "stage_detail_min_comfortable")
        expectTrue(
            stage.minWidth + stage.detailMinWidth <= MacWindowFramePolicy.minMainSize.width,
            "stage_columns_fit_min_window_width"
        )

        expectTrue(main.minWidth >= 260, "main_min_width_comfortable")
        expectTrue(main.idealWidth >= main.minWidth, "main_ideal_ge_min")
        expectTrue(main.maxWidth > main.idealWidth, "main_max_gt_ideal")
        expectTrue(main.detailMinWidth >= 400, "main_detail_min_comfortable")
        expectTrue(
            main.minWidth + main.detailMinWidth <= MacWindowFramePolicy.minMainSize.width,
            "main_columns_fit_min_window_width"
        )

        // 2. Initial Stage open (clicking a sub-agent card) uses idealWidth = 360pt when no width saved.
        expectEqual(stage.resolvedInitialWidth(saved: nil, containerWidth: 1220), 360, "stage_fresh_initial_width")
        expectEqual(main.resolvedInitialWidth(saved: nil, containerWidth: 1220), 300, "main_fresh_initial_width")

        // 3. Stale narrow cached widths (e.g. 197pt / 203.5pt / 220pt) are always clamped up to minWidth.
        expectEqual(stage.resolvedInitialWidth(saved: 197, containerWidth: 1220), 340, "stage_stale_197_clamped")
        expectEqual(stage.resolvedInitialWidth(saved: 203.5, containerWidth: 1220), 340, "stage_stale_203_clamped")
        expectEqual(stage.resolvedInitialWidth(saved: 280, containerWidth: 1220), 340, "stage_stale_280_clamped")
        expectEqual(main.resolvedInitialWidth(saved: 172, containerWidth: 1220), 264, "main_stale_172_clamped")

        // 4. Tight window container respects detailMinWidth without violating minWidth.
        expectEqual(stage.effectiveMaxWidth(containerWidth: 760), 360, "stage_effective_max_at_760")
        expectEqual(stage.clampedWidth(440, containerWidth: 760), 360, "stage_clamped_at_760_preserves_detail_min")
        expectEqual(stage.clampedWidth(200, containerWidth: 760), 340, "stage_clamped_min_at_760")

        // 5. Non-drag resting layout correction catches AppKit laying out at ~197-203pt.
        expectEqual(stage.needsRestCorrection(currentWidth: 197, containerWidth: 1220), 340, "stage_rest_corrects_197")
        expectEqual(stage.needsRestCorrection(currentWidth: 203.5, containerWidth: 1220), 340, "stage_rest_corrects_203")
        expectEqual(stage.needsRestCorrection(currentWidth: 360, containerWidth: 1220), nil, "stage_rest_accepts_360")
        expectEqual(stage.needsRestCorrection(currentWidth: 520, containerWidth: 1220), 480, "stage_rest_corrects_oversized")
        expectEqual(stage.needsRestCorrection(currentWidth: 0, containerWidth: 1220), nil, "stage_rest_ignores_collapsed_zero")

        // 6. Elastic drag release policy.
        expectEqual(stage.resolveDragRelease(width: 230, velocity: 0, containerWidth: 1220), .collapse, "drag_below_threshold_collapses")
        expectEqual(stage.resolveDragRelease(width: 350, velocity: -1100, containerWidth: 1220), .collapse, "fast_flick_left_collapses")
        expectEqual(stage.resolveDragRelease(width: 290, velocity: 0, containerWidth: 1220), .snapToMin(340), "drag_between_threshold_and_min_rebounds")
        expectEqual(stage.resolveDragRelease(width: 510, velocity: 0, containerWidth: 1220), .snapToMax(480), "drag_above_max_rebounds")
        expectEqual(stage.resolveDragRelease(width: 410, velocity: 0, containerWidth: 1220), .settle(410), "drag_in_range_settles")

        // 7. UserDefaults persistence clamps both legacy narrow writes and reload.
        let suite = "com.jarvislu.pebble.tests.splitWidth.\(UUID().uuidString)"
        let defaults = UserDefaults(suiteName: suite)!
        defer { defaults.removePersistentDomain(forName: suite) }

        let store = SplitColumnWidthStore(defaults: defaults)
        expectEqual(store.loadWidth(for: stage), nil, "initially_empty_store")

        // Simulate corrupted/legacy narrow persisted value in UserDefaults.
        defaults.set(197.0, forKey: stage.storageKey)
        expectEqual(store.loadWidth(for: stage, containerWidth: 1220), 340, "legacy_narrow_defaults_clamped_on_load")

        store.saveWidth(412, for: stage, containerWidth: 1220)
        expectEqual(store.loadWidth(for: stage, containerWidth: 1220), 412, "valid_width_persisted_and_reloaded")
        expectEqual(store.loadWidth(for: stage, containerWidth: 760), 360, "reloaded_width_clamped_to_tight_window")

        store.clearWidth(for: stage)
        expectEqual(store.loadWidth(for: stage), nil, "cleared_width_returns_nil")

        // 8. AdaptiveWidthLayoutPolicy across folded iPhone, iPhone Duo unfolded portrait/landscape, iPad, macOS.
        expectEqual(AdaptiveWidthLayoutPolicy.canShowStageSideBySide(compact: true, verticalCompact: false, availableWidth: 393), false, "folded_iphone_stage_no_side_by_side")
        expectEqual(AdaptiveWidthLayoutPolicy.canShowStageSideBySide(compact: false, verticalCompact: false, availableWidth: 626), false, "duo_unfolded_portrait_626_stage_no_side_by_side")
        expectEqual(AdaptiveWidthLayoutPolicy.canShowStageSideBySide(compact: false, verticalCompact: false, availableWidth: 669), false, "duo_unfolded_portrait_669_stage_no_side_by_side")
        expectEqual(AdaptiveWidthLayoutPolicy.canShowStageSideBySide(compact: false, verticalCompact: false, availableWidth: 759), false, "width_759_stage_no_side_by_side")
        expectEqual(AdaptiveWidthLayoutPolicy.canShowStageSideBySide(compact: false, verticalCompact: false, availableWidth: 760), true, "width_760_stage_side_by_side")
        expectEqual(AdaptiveWidthLayoutPolicy.canShowStageSideBySide(compact: false, verticalCompact: false, availableWidth: 860), true, "duo_unfolded_landscape_860_stage_side_by_side")
        expectEqual(AdaptiveWidthLayoutPolicy.canShowStageSideBySide(compact: false, verticalCompact: true, availableWidth: 852), false, "iphone_landscape_stage_no_side_by_side")

        expectEqual(AdaptiveWidthLayoutPolicy.shouldShowBotInfoInnerRail(compact: true, detailWidth: 393), false, "compact_botinfo_no_inner_rail")
        expectEqual(AdaptiveWidthLayoutPolicy.shouldShowBotInfoInnerRail(compact: false, detailWidth: 380), false, "duo_portrait_split_detail_380_no_inner_rail")
        expectEqual(AdaptiveWidthLayoutPolicy.shouldShowBotInfoInnerRail(compact: false, detailWidth: 669), false, "duo_portrait_full_669_no_inner_rail")
        expectEqual(AdaptiveWidthLayoutPolicy.shouldShowBotInfoInnerRail(compact: false, detailWidth: 676), true, "detail_676_shows_inner_rail")
        expectEqual(AdaptiveWidthLayoutPolicy.shouldShowBotInfoInnerRail(compact: false, detailWidth: 920), true, "ipad_mac_detail_920_shows_inner_rail")

        expectEqual(AdaptiveWidthLayoutPolicy.shouldAutoCollapseMainSidebarForBotInfo(compact: false, containerWidth: 650), true, "duo_portrait_650_botinfo_collapses_outer_sidebar")
        expectEqual(AdaptiveWidthLayoutPolicy.shouldAutoCollapseMainSidebarForBotInfo(compact: false, containerWidth: 860), false, "duo_landscape_860_botinfo_keeps_outer_sidebar")

        // Stage columnVisibility reconciliation: narrow width forces detailOnly and NEVER auto-presents chat sheet.
        expectEqual(
            AdaptiveWidthLayoutPolicy.reconcileStageColumnVisibilityChange(canShowSideBySide: false, isDetailOnly: false, isFullscreen: false),
            StageColumnVisibilityReconciliation(forceDetailOnly: true, shouldAutoPresentChatSheet: false, shouldSaveWidePreference: false),
            "stage_narrow_all_forces_detail_only_without_auto_sheet"
        )
        expectEqual(
            AdaptiveWidthLayoutPolicy.reconcileStageColumnVisibilityChange(canShowSideBySide: false, isDetailOnly: true, isFullscreen: false),
            StageColumnVisibilityReconciliation(forceDetailOnly: false, shouldAutoPresentChatSheet: false, shouldSaveWidePreference: false),
            "stage_narrow_detail_only_never_auto_sheets"
        )
        expectEqual(
            AdaptiveWidthLayoutPolicy.reconcileStageColumnVisibilityChange(canShowSideBySide: true, isDetailOnly: false, isFullscreen: false),
            StageColumnVisibilityReconciliation(forceDetailOnly: false, shouldAutoPresentChatSheet: false, shouldSaveWidePreference: true),
            "stage_wide_saves_visibility_preference"
        )
        expectEqual(
            AdaptiveWidthLayoutPolicy.reconcileStageColumnVisibilityChange(canShowSideBySide: true, isDetailOnly: true, isFullscreen: true),
            StageColumnVisibilityReconciliation(forceDetailOnly: false, shouldAutoPresentChatSheet: false, shouldSaveWidePreference: false),
            "stage_wide_fullscreen_does_not_overwrite_preference"
        )

        // Inspector presentation: iOS/iPadOS (< 980pt) uses native sheet; >= 980pt keeps 3 columns; macOS keeps auto-collapse in 720..<980.
        expectEqual(AdaptiveWidthLayoutPolicy.mainInspectorPresentation(compact: true, containerWidth: 393, preferSheetBelowThreeColumn: true), .sheet, "compact_inspector_uses_sheet")
        expectEqual(AdaptiveWidthLayoutPolicy.mainInspectorPresentation(compact: false, containerWidth: 626, preferSheetBelowThreeColumn: true), .sheet, "duo_portrait_626_inspector_uses_sheet")
        expectEqual(AdaptiveWidthLayoutPolicy.mainInspectorPresentation(compact: false, containerWidth: 669, preferSheetBelowThreeColumn: true), .sheet, "duo_portrait_669_inspector_uses_sheet")
        expectEqual(AdaptiveWidthLayoutPolicy.mainInspectorPresentation(compact: false, containerWidth: 834, preferSheetBelowThreeColumn: true), .sheet, "ipad_portrait_834_inspector_uses_sheet")
        expectEqual(AdaptiveWidthLayoutPolicy.mainInspectorPresentation(compact: false, containerWidth: 860, preferSheetBelowThreeColumn: true), .sheet, "duo_landscape_860_inspector_uses_sheet")
        expectEqual(AdaptiveWidthLayoutPolicy.mainInspectorPresentation(compact: false, containerWidth: 951, preferSheetBelowThreeColumn: true), .sheet, "duo_landscape_951_inspector_uses_sheet")
        expectEqual(AdaptiveWidthLayoutPolicy.mainInspectorPresentation(compact: false, containerWidth: 979, preferSheetBelowThreeColumn: true), .sheet, "touch_979_inspector_uses_sheet")
        expectEqual(AdaptiveWidthLayoutPolicy.mainInspectorPresentation(compact: false, containerWidth: 980, preferSheetBelowThreeColumn: true), .columnKeepSidebar, "touch_980_inspector_keeps_3_columns")
        expectEqual(AdaptiveWidthLayoutPolicy.mainInspectorPresentation(compact: false, containerWidth: 1194, preferSheetBelowThreeColumn: true), .columnKeepSidebar, "ipad_landscape_1194_inspector_keeps_3_columns")
        expectEqual(AdaptiveWidthLayoutPolicy.mainInspectorPresentation(compact: false, containerWidth: 834, preferSheetBelowThreeColumn: false), .columnAutoCollapseSidebar, "mac_834_inspector_auto_collapses_sidebar")
        expectEqual(AdaptiveWidthLayoutPolicy.mainInspectorPresentation(compact: false, containerWidth: 1220, preferSheetBelowThreeColumn: false), .columnKeepSidebar, "mac_1220_inspector_keeps_3_columns")

        // Settings sidebar transition: < 760pt direct settings tab stays/collapses to detailOnly; >= 760pt expands.
        expectEqual(
            AdaptiveWidthLayoutPolicy.settingsSidebarTransition(compact: false, containerWidth: 669, hasSpecificTab: true, currentIsDetailOnly: true),
            .unchanged,
            "duo_portrait_669_settings_keeps_detail_only"
        )
        expectEqual(
            AdaptiveWidthLayoutPolicy.settingsSidebarTransition(compact: false, containerWidth: 669, hasSpecificTab: true, currentIsDetailOnly: false),
            .collapseToDetailOnly,
            "duo_portrait_669_settings_collapses_overlay_sidebar"
        )
        expectEqual(
            AdaptiveWidthLayoutPolicy.settingsSidebarTransition(compact: false, containerWidth: 669, hasSpecificTab: false, currentIsDetailOnly: true),
            .unchanged,
            "duo_portrait_669_settings_no_tab_does_not_force_expand"
        )
        expectEqual(
            AdaptiveWidthLayoutPolicy.settingsSidebarTransition(compact: false, containerWidth: 760, hasSpecificTab: true, currentIsDetailOnly: true),
            .expandToAll,
            "width_760_settings_expands_sidebar"
        )
        expectEqual(
            AdaptiveWidthLayoutPolicy.settingsSidebarTransition(compact: false, containerWidth: 951, hasSpecificTab: true, currentIsDetailOnly: true),
            .expandToAll,
            "duo_landscape_951_settings_expands_sidebar"
        )
        expectEqual(
            AdaptiveWidthLayoutPolicy.settingsSidebarTransition(compact: false, containerWidth: 1220, hasSpecificTab: true, currentIsDetailOnly: false),
            .unchanged,
            "mac_1220_settings_already_all_unchanged"
        )

        // 9. CompactTransitionPolicy fold/unfold route continuity.
        expectEqual(CompactTransitionPolicy.reconcileBotInfoCompactSection(wasCompact: false, isCompact: true, activeBotInfoId: "b1", currentSection: "model", currentCompactSection: nil), "model", "fold_preserves_botinfo_section")
        expectEqual(CompactTransitionPolicy.reconcileSettingsTab(wasCompact: false, isCompact: true, inSettings: true, currentTab: Optional<String>.none, defaultTab: "local"), "local", "fold_preserves_default_settings_tab")
        expectEqual(CompactTransitionPolicy.reconcileSettingsTab(wasCompact: false, isCompact: true, inSettings: true, currentTab: "memory", defaultTab: "local"), "memory", "fold_preserves_active_settings_tab")
        expectEqual(CompactTransitionPolicy.shouldKeepDetailColumnOnFold(wasCompact: false, isCompact: true, selectedBotId: "b1", inSettings: false, botInfoBotId: nil), true, "fold_keeps_active_bot_chat_pushed")
        expectEqual(CompactTransitionPolicy.shouldKeepDetailColumnOnFold(wasCompact: false, isCompact: true, selectedBotId: nil, inSettings: true, botInfoBotId: nil), false, "fold_in_settings_does_not_force_chat_detail")

        // 10. ChatHeaderTitleLayoutPolicy caps leading iOS/iPadOS chat title cleanly across task states.
        let compactIdle375 = ChatHeaderTitleLayoutPolicy.maxWidth(containerWidth: 375, compact: true, hasRunningTasks: false, hasBlockedTasks: false)
        let compactRunning375 = ChatHeaderTitleLayoutPolicy.maxWidth(containerWidth: 375, compact: true, hasRunningTasks: true, hasBlockedTasks: false)
        let compactBlocked375 = ChatHeaderTitleLayoutPolicy.maxWidth(containerWidth: 375, compact: true, hasRunningTasks: false, hasBlockedTasks: true)
        expectTrue(compactIdle375 >= 180, "compact_375_idle_title_cap_generous")
        expectTrue(compactRunning375 < compactIdle375 && compactRunning375 >= 160, "compact_375_running_title_cap_reserves_task_pill")
        expectTrue(compactBlocked375 < compactRunning375 && compactBlocked375 >= 116, "compact_375_blocked_title_cap_reserves_blocked_pill")
        expectEqual(
            ChatHeaderTitleLayoutPolicy.maxWidth(containerWidth: 0, compact: true, hasRunningTasks: false, hasBlockedTasks: false),
            compactIdle375,
            "compact_zero_width_falls_back_to_375"
        )
        let wide768Idle = ChatHeaderTitleLayoutPolicy.maxWidth(containerWidth: 768, compact: false, hasRunningTasks: false, hasBlockedTasks: false)
        let wide460Blocked = ChatHeaderTitleLayoutPolicy.maxWidth(containerWidth: 460, compact: false, hasRunningTasks: false, hasBlockedTasks: true)
        expectEqual(wide768Idle, 420, "wide_768_idle_caps_at_420")
        expectTrue(wide460Blocked >= 140 && wide460Blocked < wide768Idle, "wide_460_blocked_clamps_safely")

        if failed > 0 {
            fputs("SplitColumnLayoutTests: \(passed) passed, \(failed) failed\n", stderr)
            exit(1)
        }
        print("SplitColumnLayoutTests: \(passed) passed, 0 failed")
    }
}
