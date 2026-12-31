import CoreGraphics
import Foundation
import XCTest
@testable import Pebble

@MainActor
final class IPhoneDuoAdaptationXCTests: XCTestCase {
    func testAdaptiveWidthLayoutPolicyForUnfoldedPortraitAndLandscape() {
        // iPhone Duo unfolded portrait (626-669pt): avoid cramped side-by-side Stage,
        // collapse BotInfo inner rail & outer sidebar, and present Inspector as sheet.
        for width in [CGFloat(626), CGFloat(650), CGFloat(669)] {
            XCTAssertFalse(
                AdaptiveWidthLayoutPolicy.canShowStageSideBySide(compact: false, verticalCompact: false, availableWidth: width),
                "width \(width) must collapse Stage chat sidebar"
            )
            XCTAssertFalse(
                AdaptiveWidthLayoutPolicy.shouldShowBotInfoInnerRail(compact: false, detailWidth: width),
                "width \(width) must hide BotInfo 216pt inner rail"
            )
            XCTAssertTrue(
                AdaptiveWidthLayoutPolicy.shouldAutoCollapseMainSidebarForBotInfo(compact: false, containerWidth: width),
                "width \(width) must collapse outer sidebar when entering BotInfo"
            )
            XCTAssertEqual(
                AdaptiveWidthLayoutPolicy.mainInspectorPresentation(compact: false, containerWidth: width, preferSheetBelowThreeColumn: true),
                .sheet,
                "width \(width) must present Inspector as sheet to avoid crushing chat"
            )
            XCTAssertEqual(
                AdaptiveWidthLayoutPolicy.settingsSidebarTransition(compact: false, containerWidth: width, hasSpecificTab: true, currentIsDetailOnly: true),
                .unchanged,
                "width \(width) must keep .detailOnly when entering a specific settings tab"
            )
            XCTAssertEqual(
                AdaptiveWidthLayoutPolicy.settingsSidebarTransition(compact: false, containerWidth: width, hasSpecificTab: true, currentIsDetailOnly: false),
                .collapseToDetailOnly,
                "width \(width) must collapse overlay sidebar when entering a specific settings tab"
            )
        }

        // Narrow Stage (< 760pt) enforces detailOnly and never auto-presents chat sheet.
        let narrowStageDecision = AdaptiveWidthLayoutPolicy.reconcileStageColumnVisibilityChange(
            canShowSideBySide: false,
            isDetailOnly: false,
            isFullscreen: false
        )
        XCTAssertTrue(narrowStageDecision.forceDetailOnly)
        XCTAssertFalse(narrowStageDecision.shouldAutoPresentChatSheet)
        XCTAssertFalse(narrowStageDecision.shouldSaveWidePreference)

        // iPhone Duo unfolded landscape (~860-951pt) & iPad Pro 11 portrait (834pt):
        // Stage side-by-side restored; touch Inspector uses native sheet below 980pt to avoid 3-column clipping.
        XCTAssertTrue(AdaptiveWidthLayoutPolicy.canShowStageSideBySide(compact: false, verticalCompact: false, availableWidth: 860))
        XCTAssertEqual(AdaptiveWidthLayoutPolicy.mainInspectorPresentation(compact: false, containerWidth: 834, preferSheetBelowThreeColumn: true), .sheet)
        XCTAssertEqual(AdaptiveWidthLayoutPolicy.mainInspectorPresentation(compact: false, containerWidth: 951, preferSheetBelowThreeColumn: true), .sheet)
        XCTAssertEqual(AdaptiveWidthLayoutPolicy.mainInspectorPresentation(compact: false, containerWidth: 860, preferSheetBelowThreeColumn: false), .columnAutoCollapseSidebar)
        XCTAssertEqual(
            AdaptiveWidthLayoutPolicy.settingsSidebarTransition(compact: false, containerWidth: 951, hasSpecificTab: true, currentIsDetailOnly: true),
            .expandToAll
        )

        // iPad landscape / macOS (>= 980pt): full 3-column layout preserved unchanged.
        XCTAssertTrue(AdaptiveWidthLayoutPolicy.canShowStageSideBySide(compact: false, verticalCompact: false, availableWidth: 1194))
        XCTAssertTrue(AdaptiveWidthLayoutPolicy.shouldShowBotInfoInnerRail(compact: false, detailWidth: 894))
        XCTAssertEqual(AdaptiveWidthLayoutPolicy.mainInspectorPresentation(compact: false, containerWidth: 1194, preferSheetBelowThreeColumn: true), .columnKeepSidebar)
        XCTAssertEqual(AdaptiveWidthLayoutPolicy.mainInspectorPresentation(compact: false, containerWidth: 1220, preferSheetBelowThreeColumn: false), .columnKeepSidebar)
    }

    func testReenteringOpenBotInfoForSameBotPreservesDraftAndDirtyState() {
        let router = Router(persistSelectedBot: false)
        router.openBotInfo("bot-alpha", section: .model)

        let draft = router.botInfoDraft(for: "bot-alpha")
        draft.hydrated = true
        draft.editName = "Assistant Custom"
        draft.editDesc = "Preserved description"
        router.botInfoDirty = true

        // Re-entering openBotInfo for the same bot (e.g. deep link switching theme/lang) must NOT clear draft or section.
        router.openBotInfo("bot-alpha")
        XCTAssertEqual(router.botInfoBotId, "bot-alpha")
        XCTAssertEqual(router.botInfoSection, .model)
        XCTAssertTrue(router.botInfoDirty)
        XCTAssertTrue(router.botInfoDraft(for: "bot-alpha").hydrated)
        XCTAssertEqual(router.botInfoDraft(for: "bot-alpha").editName, "Assistant Custom")
        XCTAssertEqual(router.botInfoDraft(for: "bot-alpha").editDesc, "Preserved description")

        // Same for openBotInfoFromSettings on the same bot.
        router.openBotInfoFromSettings("bot-alpha", compact: false)
        XCTAssertEqual(router.botInfoBotId, "bot-alpha")
        XCTAssertTrue(router.botInfoDirty)
        XCTAssertTrue(router.botInfoDraft(for: "bot-alpha").hydrated)
        XCTAssertEqual(router.botInfoDraft(for: "bot-alpha").editName, "Assistant Custom")

        // Switching to a different bot clears both the previous bot's draft and the new bot's stale draft.
        let staleBetaDraft = router.botInfoDraft(for: "bot-beta")
        staleBetaDraft.hydrated = true
        staleBetaDraft.editName = "Stale Beta"
        router.openBotInfo("bot-beta", section: .overview)
        XCTAssertEqual(router.botInfoBotId, "bot-beta")
        XCTAssertEqual(router.botInfoSection, .overview)
        XCTAssertFalse(router.botInfoDirty)
        XCTAssertFalse(router.botInfoDraft(for: "bot-alpha").hydrated)
        XCTAssertFalse(router.botInfoDraft(for: "bot-beta").hydrated)
        XCTAssertEqual(router.botInfoDraft(for: "bot-beta").editName, "")
    }

    func testChatInteractionStateSurvivesViewRemountAcrossFoldUnfold() {
        let router = Router(persistSelectedBot: false)
        let stateBeforeFold = router.chatInteractionState(for: "bot-alpha")
        stateBeforeFold.replyingTo = MessageReplyTo(messageId: "msg-42", role: "assistant", senderName: "bot-alpha", excerpt: "Hello world", quote: nil)
        stateBeforeFold.multiSelectMode = true
        stateBeforeFold.selectedMessageIds = ["msg-40", "msg-41", "msg-42"]
        stateBeforeFold.selectAnchorId = "msg-40"
        stateBeforeFold.searchPresented = true
        stateBeforeFold.searchQuery = "deploy"
        stateBeforeFold.searchPhase = .done
        stateBeforeFold.lastSearchedQuery = "deploy"
        stateBeforeFold.searchCurrent = 1
        stateBeforeFold.searchResultsVisible = false

        // Simulating RootCompactWorkspaceView <-> RootWideWorkspaceView swap for same botId
        let stateAfterUnfold = router.chatInteractionState(for: "bot-alpha")
        XCTAssertTrue(stateBeforeFold === stateAfterUnfold)
        XCTAssertEqual(stateAfterUnfold.replyingTo?.messageId, "msg-42")
        XCTAssertTrue(stateAfterUnfold.multiSelectMode)
        XCTAssertEqual(stateAfterUnfold.selectedMessageIds, ["msg-40", "msg-41", "msg-42"])
        XCTAssertEqual(stateAfterUnfold.selectAnchorId, "msg-40")
        XCTAssertTrue(stateAfterUnfold.searchPresented)
        XCTAssertEqual(stateAfterUnfold.searchQuery, "deploy")
        XCTAssertEqual(stateAfterUnfold.searchPhase, .done)
        XCTAssertEqual(stateAfterUnfold.searchCurrent, 1)
        XCTAssertFalse(stateAfterUnfold.searchResultsVisible)
    }

    func testComposerSessionPreservesVoiceControllerAndActiveUploadPipelineAcrossRemount() {
        let store = HubStore(autoConnect: false, managedMode: false, ephemeralPrefs: true)
        let key = HubStore.botDraftKey("bot-alpha")
        let sessionBefore = store.composerSession(for: key)
        let vcBefore = sessionBefore.voiceController

        let attachment = PendingAttachment(
            id: "att-1",
            name: "photo.png",
            isImage: true,
            mimeType: "image/png",
            imageData: nil,
            uploadData: Data([0x89, 0x50, 0x4E, 0x47]),
            previewImage: nil,
            uploading: true,
            progress: 42,
            error: nil
        )
        sessionBefore.pendingAttachments = [attachment]
        let dummyUpload = Task<Void, Never> { try? await Task.sleep(for: .seconds(10)) }
        sessionBefore.uploadTasks[attachment.id] = dummyUpload
        defer { dummyUpload.cancel() }

        // Pruning idle sessions must never touch an active upload/voice session.
        store.pruneIdleComposerSessions(keeping: nil)

        let sessionAfter = store.composerSession(for: key)
        XCTAssertTrue(sessionBefore === sessionAfter)
        XCTAssertTrue(sessionAfter.voiceController === vcBefore)
        XCTAssertEqual(sessionAfter.pendingAttachments.count, 1)
        XCTAssertEqual(sessionAfter.pendingAttachments.first?.progress, 42)
        XCTAssertTrue(sessionAfter.hasActivePipeline(for: attachment.id))
    }

    func testBotInfoAndSettingsDraftsSurviveFoldUnfoldAndClearOnExplicitClose() {
        let router = Router(persistSelectedBot: false)
        router.openBotInfo("bot-alpha", section: .model)

        let botDraft = router.botInfoDraft(for: "bot-alpha")
        botDraft.hydrated = true
        botDraft.editName = "Unsaved Duo Name"
        botDraft.editInst = "Custom instructions draft"
        router.botInfoDirty = true

        // Fold transition reconciles compact section without discarding draft
        let reconciledSection = CompactTransitionPolicy.reconcileBotInfoCompactSection(
            wasCompact: false,
            isCompact: true,
            activeBotInfoId: router.botInfoBotId,
            currentSection: router.botInfoSection,
            currentCompactSection: router.botInfoCompactSection
        )
        XCTAssertEqual(reconciledSection, .model)
        XCTAssertEqual(router.botInfoDraft(for: "bot-alpha").editName, "Unsaved Duo Name")
        XCTAssertEqual(router.botInfoDraft(for: "bot-alpha").editInst, "Custom instructions draft")

        // Explicit close clears the draft
        router.closeBotInfo()
        XCTAssertFalse(router.botInfoDraft(for: "bot-alpha").hydrated)
        XCTAssertEqual(router.botInfoDraft(for: "bot-alpha").editName, "")

        // Settings drafts persist while inSettings remains true and clear on leaveSettings()
        router.openSettingsTab(.memory, compact: false)
        router.settingsDrafts.memory.userMd = "Unsaved USER.md draft"
        router.settingsDrafts.memory.userMdTouched = true
        router.settingsDrafts.context.scRecentMessages = "24"
        router.settingsDrafts.context.scTouched = true
        router.settingsDrafts.models.bgBaseUrl = "https://example.invalid/v1"
        router.settingsDrafts.models.bgTouched = true

        let reconciledTab = CompactTransitionPolicy.reconcileSettingsTab(
            wasCompact: false,
            isCompact: true,
            inSettings: router.inSettings,
            currentTab: router.settingsTab,
            defaultTab: .local
        )
        XCTAssertEqual(reconciledTab, .memory)
        XCTAssertEqual(router.settingsDrafts.memory.userMd, "Unsaved USER.md draft")
        XCTAssertEqual(router.settingsDrafts.context.scRecentMessages, "24")
        XCTAssertEqual(router.settingsDrafts.models.bgBaseUrl, "https://example.invalid/v1")

        router.leaveSettings()
        XCTAssertFalse(router.settingsDrafts.memory.userMdTouched)
        XCTAssertFalse(router.settingsDrafts.context.scTouched)
        XCTAssertFalse(router.settingsDrafts.models.bgTouched)
    }

    func testKeyboardAvoidanceGeometryForIPhoneDuoSplitAndFloatingKeyboard() {
        let duoPortrait = CGRect(x: 0, y: 0, width: 650, height: 860)
        let floatingKb = CGRect(x: 165, y: 500, width: 320, height: 270)
        let dockedKb = CGRect(x: 0, y: 540, width: 650, height: 320)

        XCTAssertFalse(KeyboardDockGeometry.isDockedFullWidth(keyboardFrameInWindow: floatingKb, windowBounds: duoPortrait))
        XCTAssertEqual(KeyboardDockGeometry.dockedOverlapHeight(keyboardFrameInWindow: floatingKb, windowBounds: duoPortrait), 0)
        XCTAssertFalse(KeyboardDockGeometry.shouldAvoidKeyboard(keyboardFrameInWindow: floatingKb, windowBounds: duoPortrait))
        XCTAssertEqual(
            KeyboardDockGeometry.effectiveDesktopKeyboardBottomInset(showAccessoryBar: true, isDockedFullWidth: false, softKeyboardVisibleHeight: 270),
            56
        )

        XCTAssertTrue(KeyboardDockGeometry.isDockedFullWidth(keyboardFrameInWindow: dockedKb, windowBounds: duoPortrait))
        XCTAssertEqual(KeyboardDockGeometry.dockedOverlapHeight(keyboardFrameInWindow: dockedKb, windowBounds: duoPortrait), 320)
        XCTAssertTrue(KeyboardDockGeometry.shouldAvoidKeyboard(keyboardFrameInWindow: dockedKb, windowBounds: duoPortrait))
        XCTAssertEqual(
            KeyboardDockGeometry.effectiveDesktopKeyboardBottomInset(showAccessoryBar: true, isDockedFullWidth: true, softKeyboardVisibleHeight: 320),
            376
        )
    }
}
