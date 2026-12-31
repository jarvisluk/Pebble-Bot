import Foundation
import Observation
import SwiftUI

/// Per-chat UI interaction state lifted out of `ChatView` so fold/unfold/split-resize
/// transitions never wipe active reply quotes, multi-select checkboxes, or in-chat search.
@MainActor @Observable
final class ChatInteractionState {
    var replyingTo: MessageReplyTo? = nil
    var multiSelectMode: Bool = false
    var selectedMessageIds: Set<String> = []
    var selectAnchorId: String? = nil

    var searchQuery: String = ""
    var searchPresented: Bool = false
    var searchHits: [ChatHistoryHit] = []
    var searchPhase: ChatSearchPhase = .idle
    var searchCurrent: Int = -1
    var searchResultsVisible: Bool = true
    @ObservationIgnored var lastSearchedQuery: String = ""

    var hasPreservableState: Bool {
        replyingTo != nil
            || multiSelectMode
            || !selectedMessageIds.isEmpty
            || searchPresented
            || !searchQuery.isEmpty
    }

    func clearMultiSelect() {
        if multiSelectMode { multiSelectMode = false }
        if !selectedMessageIds.isEmpty { selectedMessageIds.removeAll() }
        if selectAnchorId != nil { selectAnchorId = nil }
    }

    func resetSearch() {
        if !searchQuery.isEmpty { searchQuery = "" }
        if searchPresented { searchPresented = false }
        if !searchHits.isEmpty { searchHits = [] }
        if searchPhase != .idle { searchPhase = .idle }
        if searchCurrent != -1 { searchCurrent = -1 }
        if !searchResultsVisible { searchResultsVisible = true }
        lastSearchedQuery = ""
    }

    func clearAll() {
        replyingTo = nil
        clearMultiSelect()
        resetSearch()
    }
}

/// Per-draft-key composer runtime session lifted out of `ChatComposerView` into `HubStore`
/// so active voice recordings, pending attachments, and in-flight upload/load tasks survive
/// fold/unfold/split-resize view tree swaps without interruption.
@MainActor @Observable
final class HubComposerSession {
    var pendingAttachments: [PendingAttachment] = []
    var voicePolishAnchor: VoiceDraftPolishAnchor? = nil
    @ObservationIgnored private var _voiceController: VoiceInputController? = nil
    @ObservationIgnored var loadTasks: [String: Task<Void, Never>] = [:]
    @ObservationIgnored var uploadTasks: [String: Task<Void, Never>] = [:]
    @ObservationIgnored var inFlightUploads: [String: Task<InboundAttachmentResponse, Error>] = [:]

    var voiceController: VoiceInputController {
        if let existing = _voiceController { return existing }
        let created = VoiceInputController()
        _voiceController = created
        return created
    }

    var hasInitializedVoiceController: Bool { _voiceController != nil }

    var hasActiveVoice: Bool {
        guard let vc = _voiceController else { return false }
        return vc.isBusy || vc.isPolishingInBackground
    }

    var hasActiveTasks: Bool {
        !loadTasks.isEmpty || !uploadTasks.isEmpty || !inFlightUploads.isEmpty
    }

    var isIdleAndEmpty: Bool {
        pendingAttachments.isEmpty && voicePolishAnchor == nil && !hasActiveTasks && !hasActiveVoice
    }

    func hasActivePipeline(for localId: String) -> Bool {
        loadTasks[localId] != nil || uploadTasks[localId] != nil || inFlightUploads[localId] != nil
    }

    func cancelTasks(for localId: String) {
        if let t = loadTasks.removeValue(forKey: localId) { t.cancel() }
        if let t = uploadTasks.removeValue(forKey: localId) { t.cancel() }
        if let t = inFlightUploads.removeValue(forKey: localId) { t.cancel() }
    }

    func cancelAllTasks() {
        for task in loadTasks.values { task.cancel() }
        loadTasks.removeAll()
        for task in uploadTasks.values { task.cancel() }
        uploadTasks.removeAll()
        for task in inFlightUploads.values { task.cancel() }
        inFlightUploads.removeAll()
    }
}

/// Unsaved form draft for `BotInfoSheet`, keyed by `botId` in `Router`, so edits survive
/// fold/unfold/split-resize transitions and section layout switches.
@MainActor @Observable
final class BotInfoFormDraft {
    var hydrated = false
    var detail: BotStatus? = nil
    var editName = ""
    var editTag = ""
    var editDesc = ""
    var editAvatar = ""
    var editColor = ""
    var appearOpen = false
    var editHarness = ""
    var editModel = ""
    var editModelOptions: [String: String] = [:]
    var editSubagentHarness = ""
    var editSubagentModel = ""
    var editInst = ""
    var editPrivate = false
    var editDesktopTarget = ""
    var editProjectTarget = ""
    var editBrowserMode = ""
    var editPermMode = ""
    var editWorkspaceSandbox = false
    var editCoordCanApprove = ""
    var editRecentMessages = ""
    var editRestrictProjects = false
    var editAllowedProjects: Set<String> = []
    var editEnvRefs: [String] = []
    var editRequiresBins = ""
    var editSetupCommand = ""

    func reset() {
        hydrated = false
        detail = nil
        editName = ""
        editTag = ""
        editDesc = ""
        editAvatar = ""
        editColor = ""
        appearOpen = false
        editHarness = ""
        editModel = ""
        editModelOptions = [:]
        editSubagentHarness = ""
        editSubagentModel = ""
        editInst = ""
        editPrivate = false
        editDesktopTarget = ""
        editProjectTarget = ""
        editBrowserMode = ""
        editPermMode = ""
        editWorkspaceSandbox = false
        editCoordCanApprove = ""
        editRecentMessages = ""
        editRestrictProjects = false
        editAllowedProjects = []
        editEnvRefs = []
        editRequiresBins = ""
        editSetupCommand = ""
    }
}

/// Unsaved Settings tab drafts stored on `Router` so edits in Context, Memory, and Models
/// survive fold/unfold/split-resize view tree transitions.
@MainActor @Observable
final class SettingsContextDraft {
    var scAutoRotate = false
    var scShowContextStats = false
    var scRecentMessages = "16"
    var scMinRotateTokens = "24000"
    var scSeedMaxChars = "28000"
    var scFallbackTtlSec = "300"
    var scContextWindowTokens = ""
    var scAutoCompactThresholdPct = "\(defaultAutoCompactThresholdPct)"
    var scTouched = false
    var showAdvanced = false

    func reset() {
        scAutoRotate = false
        scShowContextStats = false
        scRecentMessages = "16"
        scMinRotateTokens = "24000"
        scSeedMaxChars = "28000"
        scFallbackTtlSec = "300"
        scContextWindowTokens = ""
        scAutoCompactThresholdPct = "\(defaultAutoCompactThresholdPct)"
        scTouched = false
        showAdvanced = false
    }
}

@MainActor @Observable
final class SettingsMemoryDraft {
    var userMd = ""
    var userMdTouched = false
    var indexDoc: MemoryIndexDoc? = nil
    var indexDraft = ""
    var indexTouched = false
    var indexExpanded = false

    var cfgEnabled = true
    var cfgCoexistence = "auto"
    var cfgDisableClaudeAuto = true
    var cfgDreamEnabled = true
    var cfgDreamDailyAt = "03:00"
    var cfgDreamMinMsgs = ""
    var cfgEmbedMode = "off"
    var cfgEmbedLocalModel = "embeddinggemma-300m"
    var cfgEmbedPreferredHost = ""
    var cfgEmbedBaseUrl = ""
    var cfgEmbedApiKey = ""
    var cfgEmbedApiKeyTouched = false
    var cfgEmbedModel = ""
    var cfgTouched = false
    var embedExpanded = false
    var advExpanded = false

    var memAdd = false
    var addTitle = ""
    var addKind = "fact"
    var addText = ""
    var addWhy = ""
    var addTags = ""
    var addPin = false
    var editingId: String? = nil
    var editTitle = ""
    var editKind = "fact"
    var editText = ""
    var editWhy = ""
    var editTags = ""
    var editPin = false

    func reset() {
        userMd = ""
        userMdTouched = false
        indexDoc = nil
        indexDraft = ""
        indexTouched = false
        indexExpanded = false
        cfgEnabled = true
        cfgCoexistence = "auto"
        cfgDisableClaudeAuto = true
        cfgDreamEnabled = true
        cfgDreamDailyAt = "03:00"
        cfgDreamMinMsgs = ""
        cfgEmbedMode = "off"
        cfgEmbedLocalModel = "embeddinggemma-300m"
        cfgEmbedPreferredHost = ""
        cfgEmbedBaseUrl = ""
        cfgEmbedApiKey = ""
        cfgEmbedApiKeyTouched = false
        cfgEmbedModel = ""
        cfgTouched = false
        embedExpanded = false
        advExpanded = false
        memAdd = false
        addTitle = ""
        addKind = "fact"
        addText = ""
        addWhy = ""
        addTags = ""
        addPin = false
        editingId = nil
        editTitle = ""
        editKind = "fact"
        editText = ""
        editWhy = ""
        editTags = ""
        editPin = false
    }
}

@MainActor @Observable
final class SettingsModelsDraft {
    var bgProvider = "harness"
    var bgHarness = ""
    var bgModel = ""
    var bgBaseUrl = ""
    var bgApiKey = ""
    var bgClearApiKey = false
    var bgTouched = false

    var asrProvider = "custom"
    var asrLocalModel = "whisper-large-v3-turbo-q5"
    var asrPreferredHost = ""
    var asrBaseUrl = ""
    var asrModel = ""
    var asrApiKey = ""
    var asrClearApiKey = false
    var asrTouched = false

    var vpMode = "followBg"
    var vpProvider = "harness"
    var vpHarness = ""
    var vpModel = ""
    var vpBaseUrl = ""
    var vpApiKey = ""
    var vpClearApiKey = false
    var vpTouched = false

    func reset() {
        bgProvider = "harness"
        bgHarness = ""
        bgModel = ""
        bgBaseUrl = ""
        bgApiKey = ""
        bgClearApiKey = false
        bgTouched = false
        asrProvider = "custom"
        asrLocalModel = "whisper-large-v3-turbo-q5"
        asrPreferredHost = ""
        asrBaseUrl = ""
        asrModel = ""
        asrApiKey = ""
        asrClearApiKey = false
        asrTouched = false
        vpMode = "followBg"
        vpProvider = "harness"
        vpHarness = ""
        vpModel = ""
        vpBaseUrl = ""
        vpApiKey = ""
        vpClearApiKey = false
        vpTouched = false
    }
}

@MainActor @Observable
final class SettingsFormDrafts {
    let context = SettingsContextDraft()
    let memory = SettingsMemoryDraft()
    let models = SettingsModelsDraft()

    func resetAll() {
        context.reset()
        memory.reset()
        models.reset()
    }
}
