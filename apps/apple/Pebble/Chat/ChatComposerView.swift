import SwiftUI; import UniformTypeIdentifiers
struct ChatComposerView: View {
    @Environment(HubStore.self) private var hub; @Environment(Router.self) private var router; @Environment(\.palette) private var p; @Environment(\.hubCompact) private var compact
    var botId: String; var name: String; var isBusy: Bool; var inDesktopSidebar: Bool; var pal: BotPalette; var commands: [SlashCommandItem]; var pendingDrop: (seq: Int, urls: [URL])?
    @Binding var sendErr: String
    @Binding var replyTo: MessageReplyTo?
    var runtimeOverride: ChatRuntimeOverride? = nil; var draftKeyOverride: String? = nil; var placeholderOverride: String? = nil; var openSettingsTrigger: Int = 0; var supportsSteerOverride: Bool? = nil; var queuedCountOverride: Int? = nil; var queueHeldOverride: Bool? = nil; var queuedItemsOverride: [QueuedItem]? = nil; var wakeupTargetKind: String = "bot"; var wakeupTargetId: String? = nil; var contextTokensOverride: Int? = nil; var contextWindowTokensOverride: Int? = nil; var onCustomCompact: (() async throws -> Void)? = nil; var allowRotate: Bool = true; var onCustomSend: ((String, [String], String?) async throws -> Void)? = nil; var onCustomSendAttachments: ((String, [PendingAttachment], String?) -> Void)? = nil; var onCustomStop: (() async throws -> Void)? = nil; var onCustomResumeQueue: (() async throws -> Void)? = nil; var onCustomSteerQueueItem: ((Int64) async throws -> Void)? = nil; var onCustomEditQueueItem: ((Int64, String) async throws -> Void)? = nil; var onCustomDeleteQueueItem: ((Int64) async throws -> Void)? = nil; var onCustomUpdateRuntime: (([String: Any]) async throws -> Void)? = nil; var onWillSend: (() -> Void)? = nil; @State private var input = ""; @State private var hydratedDraftKey = ""; @State private var sending = false
    @State private var mentions: [MentionCandidate] = []
    @State private var mentionTask: Task<Void, Never>?
    @State private var acDismissed = false; @State private var activeSheet: ComposerSheetRoute? = nil; @State private var showChatSettings = false; @State private var composerDropTargeted = false; @State private var focusRequestSeq = 0; @State private var pendingCursorOffset: Int? = nil; @State private var sendFeedbackSeq = 0; @State private var stopFeedbackSeq = 0; @State private var stopGuardActive = false
    @State private var stopGuardTask: Task<Void, Never>?
    @State private var draftSyncTask: Task<Void, Never>?
    @State private var commandModifierHeld = false
    @State private var voiceFeedbackSeq = 0
    @State private var voiceHoldActive = false
    @State private var selectedImageAttachmentId: String? = nil
    @State private var isComposing = false
    @AppStorage("pebble.composerPredBgHintDismissed") private var bgModelHintDismissed = false
    private var composerSession: HubComposerSession { hub.composerSession(for: resolvedDraftKey) }
    private var pendingAttachments: [PendingAttachment] {
        get { composerSession.pendingAttachments }
        nonmutating set { composerSession.pendingAttachments = newValue }
    }
    private var loadTasks: [String: Task<Void, Never>] {
        get { composerSession.loadTasks }
        nonmutating set { composerSession.loadTasks = newValue }
    }
    private var uploadTasks: [String: Task<Void, Never>] {
        get { composerSession.uploadTasks }
        nonmutating set { composerSession.uploadTasks = newValue }
    }
    private var inFlightUploads: [String: Task<InboundAttachmentResponse, Error>] {
        get { composerSession.inFlightUploads }
        nonmutating set { composerSession.inFlightUploads = newValue }
    }
    private var voiceController: VoiceInputController { composerSession.voiceController }
    private var voicePolishAnchor: VoiceDraftPolishAnchor? {
        get { composerSession.voicePolishAnchor }
        nonmutating set { composerSession.voicePolishAnchor = newValue }
    }
    init(
        botId: String, name: String, isBusy: Bool, inDesktopSidebar: Bool, pal: BotPalette, commands: [SlashCommandItem], pendingDrop: (seq: Int, urls: [URL])?, sendErr: Binding<String>, replyTo: Binding<MessageReplyTo?> = .constant(nil), runtimeOverride: ChatRuntimeOverride? = nil, draftKeyOverride: String? = nil, placeholderOverride: String? = nil, openSettingsTrigger: Int = 0, supportsSteerOverride: Bool? = nil, queuedCountOverride: Int? = nil, queueHeldOverride: Bool? = nil, queuedItemsOverride: [QueuedItem]? = nil, wakeupTargetKind: String = "bot", wakeupTargetId: String? = nil, contextTokensOverride: Int? = nil, contextWindowTokensOverride: Int? = nil, onCustomCompact: (() async throws -> Void)? = nil, allowRotate: Bool = true, onCustomSend: ((String, [String], String?) async throws -> Void)? = nil, onCustomSendAttachments: ((String, [PendingAttachment], String?) -> Void)? = nil, onCustomStop: (() async throws -> Void)? = nil, onCustomResumeQueue: (() async throws -> Void)? = nil, onCustomSteerQueueItem: ((Int64) async throws -> Void)? = nil, onCustomEditQueueItem: ((Int64, String) async throws -> Void)? = nil, onCustomDeleteQueueItem: ((Int64) async throws -> Void)? = nil,
        onCustomUpdateRuntime: (([String: Any]) async throws -> Void)? = nil, onWillSend: (() -> Void)? = nil
    ) {
        self.botId = botId; self.name = name; self.isBusy = isBusy; self.inDesktopSidebar = inDesktopSidebar; self.pal = pal; self.commands = commands; self.pendingDrop = pendingDrop; self._sendErr = sendErr; self._replyTo = replyTo; self.runtimeOverride = runtimeOverride; self.draftKeyOverride = draftKeyOverride; self.placeholderOverride = placeholderOverride; self.openSettingsTrigger = openSettingsTrigger; self.supportsSteerOverride = supportsSteerOverride; self.queuedCountOverride = queuedCountOverride; self.queueHeldOverride = queueHeldOverride; self.queuedItemsOverride = queuedItemsOverride; self.wakeupTargetKind = wakeupTargetKind; self.wakeupTargetId = wakeupTargetId; self.contextTokensOverride = contextTokensOverride; self.contextWindowTokensOverride = contextWindowTokensOverride; self.onCustomCompact = onCustomCompact; self.allowRotate = allowRotate; self.onCustomSend = onCustomSend; self.onCustomSendAttachments = onCustomSendAttachments; self.onCustomStop = onCustomStop; self.onCustomResumeQueue = onCustomResumeQueue; self.onCustomSteerQueueItem = onCustomSteerQueueItem; self.onCustomEditQueueItem = onCustomEditQueueItem; self.onCustomDeleteQueueItem = onCustomDeleteQueueItem; self.onCustomUpdateRuntime = onCustomUpdateRuntime
        self.onWillSend = onWillSend
    }
    private var resolvedDraftKey: String {
        if let override = draftKeyOverride, !override.isEmpty { return override }
        return HubStore.botDraftKey(botId)
    }
    private var supportsPendingForward: Bool {
        onCustomSend == nil && onCustomSendAttachments == nil
    }
    private var pendingForward: PendingForward? {
        guard supportsPendingForward, !resolvedDraftKey.isEmpty else { return nil }
        return hub.draftChannel(resolvedDraftKey).pendingForward
    }
    private func clearPendingForward() {
        guard !resolvedDraftKey.isEmpty else { return }
        hub.setChatDraftPendingForward(nil, for: resolvedDraftKey)
    }
    private var effectiveSupportsSteer: Bool { supportsSteerOverride ?? (currentBot?.supportsSteer == true) }; private var effectiveQueuedItems: [QueuedItem] { queuedItemsOverride ?? (currentBot?.queuedItems ?? []) }; private var effectiveQueuedCount: Int { queuedCountOverride ?? (currentBot?.queued ?? effectiveQueuedItems.count) }; private var effectiveQueueHeld: Bool { queueHeldOverride ?? (currentBot?.queueHeld == true) }; private var defaultRunningSendMode: String { hub.settings?.defaultRunningSendMode == "queue" ? "queue" : "steer" }
    private static let immediateHubSlashCommands: Set<String> = ["status", "new", "reset", "clear", "bots", "mode", "project", "ripple"]
    private var isSlashDraft: Bool {
        guard pendingForward == nil else { return false }
        let u = input.utf8
        for b in u {
            if b == 0x20 || b == 0x09 { continue }
            return b == 0x2F // '/'
        }
        return false
    }
    static func isImmediateSlashCommandText(_ raw: String) -> Bool {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard trimmed.hasPrefix("/") else { return false }
        let rest = trimmed.dropFirst()
        let cmd = rest.prefix(while: { !$0.isWhitespace }).lowercased()
        guard !cmd.isEmpty, immediateHubSlashCommands.contains(cmd) else { return false }
        if cmd == "new" {
            let remainder = rest.dropFirst(cmd.count).trimmingCharacters(in: .whitespacesAndNewlines)
            return remainder.isEmpty
        }
        return true
    }
    private var isImmediateSlashDraft: Bool {
        guard pendingForward == nil else { return false }
        return Self.isImmediateSlashCommandText(input)
    }
    private var hasNonWhitespaceInput: Bool {
        for b in input.utf8 {
            if b != 0x20 && b != 0x09 && b != 0x0A && b != 0x0D { return true }
        }
        return false
    }
    private var effectiveRunningMode: String {
        if isSlashDraft { return "queue" }
        if commandModifierHeld { return defaultRunningSendMode == "steer" ? "queue" : "steer" }
        return defaultRunningSendMode
    }
    private var showResume: Bool { !isBusy && effectiveQueueHeld && !hasNonWhitespaceInput && pendingAttachments.isEmpty && pendingForward == nil && (effectiveQueuedCount > 0 || !effectiveQueuedItems.isEmpty) }
    private var currentBot: BotStatus? {
        hub.bot(for: botId)
    }
    private var effectiveHarnessId: String {
        let ovHarness = (runtimeOverride?.harness ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !ovHarness.isEmpty { return ovHarness }
        return resolveEffectiveBotHarness(currentBot, settings: hub.settings)
    }
    private var effectiveRawModel: String {
        if let ov = runtimeOverride {
            let explicit = (ov.modelInherited ? "" : (ov.model ?? "")).trimmingCharacters(in: .whitespacesAndNewlines)
            if !explicit.isEmpty { return explicit }
            let inherited = (ov.model ?? currentBot?.model ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            if !inherited.isEmpty { return inherited }
            return resolveHarnessDefaultModel(effectiveHarnessId, settings: hub.settings)
        }
        guard let bot = currentBot else { return "" }; return resolveEffectiveBotModel(bot, settings: hub.settings)
    }
    private var compactModelDisplay: (label: String, thinkingLevel: String?) {
        let fallback = hub.t("defaultModelLabel"); guard currentBot != nil || runtimeOverride != nil else { return (fallback, nil) }; return hub.cachedCompactModelDisplay(rawModel: effectiveRawModel, harnessId: effectiveHarnessId, fallback: fallback)
    }
    private var ringFillState: ContextFillState? {
        let fallbackWindow = hub.effectiveContextWindowTokens(for: botId)
        if runtimeOverride != nil {
            let resolvedWindow = (contextWindowTokensOverride ?? 0) > 0 ? contextWindowTokensOverride! : (fallbackWindow > 0 ? fallbackWindow : defaultContextWindowTokens)
            if let fill = computeContextFillState(usedTokens: contextTokensOverride, windowTokens: resolvedWindow, fallbackWindowTokens: fallbackWindow) { return fill }
            return ContextFillState(usedTokens: 0, windowTokens: resolvedWindow, pct: 0, fillRatio: 0, level: .normal)
        }
        guard currentBot != nil else { return nil }
        if let fill = computeContextFillState(session: currentBot?.session, fallbackWindowTokens: fallbackWindow) { return fill }
        let window = currentBot?.session?.contextWindowTokens.flatMap { $0 > 0 ? $0 : nil } ?? (fallbackWindow > 0 ? fallbackWindow : defaultContextWindowTokens)
        return ContextFillState(usedTokens: 0, windowTokens: window, pct: 0, fillRatio: 0, level: .normal)
    }
    private var showStop: Bool { isBusy && !hasNonWhitespaceInput && pendingAttachments.isEmpty && pendingForward == nil }
    private var slashQuery: String? {
        guard !acDismissed, input.hasPrefix("/"), input.utf8.count <= 128 else { return nil }; let rest = String(input.dropFirst())
        if rest.contains(where: { $0.isWhitespace }) { return nil }
        return rest
    }
    private func filteredCommands(for query: String?) -> [SlashCommandItem] {
        guard let rawQ = query else { return [] }
        if rawQ.isEmpty { return commands }
        let q = rawQ.lowercased()
        return commands.filter { fastCaseInsensitiveContains($0.name, lowerNeedle: q) || ($0.description.map { fastCaseInsensitiveContains($0, lowerNeedle: q) } ?? false) }
    }
    private func activeMentionRange(slashQuery: String?) -> (range: Range<String.Index>, query: String)? {
        guard !acDismissed, slashQuery == nil else { return nil }
        return PastedTextAttachmentPolicy.activeMentionRange(in: input)
    }
    private var activeMentionRange: (range: Range<String.Index>, query: String)? {
        activeMentionRange(slashQuery: slashQuery)
    }
    private var resolvedAutocompleteMode: ComposerAutocompleteMode? {
        let currentSlashQuery = slashQuery
        let matchedCommands = filteredCommands(for: currentSlashQuery)
        if currentSlashQuery != nil && !matchedCommands.isEmpty {
            return .slash(Array(matchedCommands.prefix(12)))
        }
        if let mRange = activeMentionRange(slashQuery: currentSlashQuery), !mentions.isEmpty {
            return .mention(mRange.range, Array(mentions.prefix(12)))
        }
        return nil
    }
    var body: some View {
        let uploadSnapshots = pendingAttachments.map(attachmentUploadSnapshot)
        let hasBlockingLoad = HubComposerAttachmentUploadGate.hasBlockingLoad(uploadSnapshots)
        let sendableCount = HubComposerAttachmentUploadGate.sendableAttachmentCount(uploadSnapshots)
        let activePendingForward = pendingForward
        let hasContent = hasNonWhitespaceInput || sendableCount > 0 || activePendingForward != nil
        let hPad = ChatThreadMetrics.horizontalPadding(compact: compact, inSidebar: inDesktopSidebar)

        VStack(spacing: 8) {
            if let autocompleteMode = resolvedAutocompleteMode {
                ComposerAutocompleteOverlay(
                    mode: autocompleteMode,
                    onSelectCommand: { selectSlashCommand($0) },
                    onSelectMention: { item, range in selectMention(item, in: range) }
                )
                .transition(.opacity)
            }
            if !pendingAttachments.isEmpty {
                ComposerPendingAttachmentsBar(
                    attachments: pendingAttachments,
                    selectedImageId: selectedImageAttachmentId,
                    onSelectImage: { selectPendingImageAttachment($0) },
                    onOpenImageGallery: { openStagedImageGallery(selectedId: $0) },
                    onCopyImage: { copyPendingImageAttachment($0) },
                    onCutImage: { att, imgIdx in cutPendingImageAttachment(att, imgIdx: imgIdx) },
                    onMakeImageDragProvider: { makeComposerImageDragProvider(for: $0) },
                    onPreviewTextAttachment: { activeSheet = .attachmentPreview($0) },
                    onRetryUpload: { retryUpload($0) },
                    onRemoveAttachment: { id, imgIdx in removePendingAttachment(id, imgIdx: imgIdx) }
                )
                .transition(.opacity)
            }
            ComposerReferencePreviewSlot(
                pendingForward: activePendingForward,
                replyTo: replyTo,
                botName: name,
                accentColor: pal.ink,
                onCancelForward: {
                    withAnimation(.easeOut(duration: 0.14)) { clearPendingForward() }
                },
                onCancelReply: {
                    withAnimation(.easeOut(duration: 0.14)) { replyTo = nil }
                }
            )
            ComposerVoiceOverlaySlot(
                voiceController: voiceController,
                accent: pal.accent,
                accentText: pal.text,
                errorDisplayMessage: { voiceErrorDisplayMessage($0) },
                onOpenSettings: { openVoiceSystemSettings() },
                onRetryPending: { Task { await retryPendingVoiceDictation() } },
                onSwitchEnginePending: { Task { await switchEngineAndRetryVoiceDictation() } },
                onDiscardPending: { voiceController.discardPendingRecording() },
                onCancel: { Task { await voiceController.cancel() } },
                onDone: { Task { await commitVoiceDictation() } }
            )
            if showBgModelHint {
                ComposerBgModelHintBanner(onDismiss: { bgModelHintDismissed = true })
                    .transition(.opacity)
            }
            composerInputCard(hasContent: hasContent, hasUploading: hasBlockingLoad)
        }
        .frame(maxWidth: ChatThreadMetrics.maxContentWidth)
        .padding(EdgeInsets(
            top: inDesktopSidebar ? 8 : 6,
            leading: hPad,
            bottom: inDesktopSidebar ? 10 : 8,
            trailing: hPad
        ))
        .frame(maxWidth: .infinity)
        .modifier(ComposerInteractionModifier(
            sendFeedbackSeq: sendFeedbackSeq,
            stopFeedbackSeq: stopFeedbackSeq,
            voiceFeedbackSeq: voiceFeedbackSeq,
            commandModifierHeld: $commandModifierHeld,
            selectedImageAttachmentId: selectedImageAttachmentId,
            validImageAttachmentIds: pendingAttachments.filter(\.isImage).map(\.id),
            hasModalOverlay: { router.imageGallery != nil || router.sheet != nil || activeSheet != nil || showChatSettings },
            onCopySelectedImage: { id in
                if let att = pendingAttachments.first(where: { $0.id == id && $0.isImage }) {
                    copyPendingImageAttachment(att)
                }
            },
            onCutSelectedImage: { id in
                cutPendingImageAttachmentById(id)
            },
            onClearSelectedImage: {
                if selectedImageAttachmentId != nil { selectedImageAttachmentId = nil }
            },
            onEscape: { handleEscapeKey() }
        ))
        .modifier(ComposerLifecycleModifier(
            resolvedDraftKey: resolvedDraftKey,
            input: input,
            composerEmptyForPrediction: reportsLiveComposerEmptiness ? isComposerEmptyForPrediction : nil,
            replyTo: replyTo,
            activePendingForward: activePendingForward,
            openSettingsTrigger: openSettingsTrigger,
            pendingDropSeq: pendingDrop?.seq,
            showStop: showStop,
            onHydrateDraft: { hydrateDraftForCurrentKey() },
            onInputChanged: { handleInputChanged($0) },
            onComposerEmptyChanged: { handleComposerEmptyChanged($0) },
            onExternalDraftChanged: { handleExternalDraftChanged() },
            onFocusRequested: { focusRequestSeq += 1 },
            onOpenSettingsTriggered: {
                acDismissed = true
                showChatSettings = true
            },
            onPendingChatInsertChanged: { handlePendingChatInsert($0) },
            onPendingDropChanged: {
                if let urls = pendingDrop?.urls { importFileURLs(urls) }
            },
            onShowStopChanged: { wasStop, isNowStop in
                handleShowStopChanged(wasStop: wasStop, isNowStop: isNowStop)
            },
            onDisappearCleanup: { handleDisappear() }
        ))
        .sheet(item: $activeSheet) { route in
            ComposerSheetContent(
                route: route,
                botId: botId,
                wakeupTargetKind: wakeupTargetKind,
                wakeupTargetId: wakeupTargetId,
                inputText: input,
                pendingAttachments: pendingAttachments,
                onRevertAttachment: { att in
                    revertPendingAttachmentToInput(att)
                    activeSheet = nil
                },
                onRemoveAttachment: { id in
                    removePendingAttachment(id, imgIdx: 0)
                    activeSheet = nil
                },
                onWakeupScheduled: {
                    if !input.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                        input = ""
                        hub.setChatDraft("", for: resolvedDraftKey)
                    }
                }
            )
            .environment(\.palette, p)
            .environment(\.colorScheme, p.dark ? .dark : .light)
            .environment(\.hubCompact, compact)
            .hubSheetFrame(width: route.sheetWidth, height: route.sheetHeight)
        }
    }
    private func selectSlashCommand(_ cmd: SlashCommandItem) {
        let immediate: Set<String> = ["status", "bots", "reset", "new", "compact", "clear", "cost", "context"]
        acDismissed = true
        input = (immediate.contains(cmd.name) && (cmd.argumentHint ?? "").isEmpty) ? "/\(cmd.name)" : "/\(cmd.name) "
        focusRequestSeq += 1
    }
    private func selectMention(_ item: MentionCandidate, in range: Range<String.Index>) {
        acDismissed = true
        input.replaceSubrange(range, with: "@\(item.value) ")
        focusRequestSeq += 1
    }
    private func handleEscapeKey() -> KeyPress.Result {
        if isComposing {
            return .ignored
        }
        if voiceController.isBusy {
            Task { await voiceController.cancel() }
            return .handled
        }
        if selectedImageAttachmentId != nil {
            selectedImageAttachmentId = nil
            return .handled
        }
        if pendingForward != nil {
            clearPendingForward()
            return .handled
        }
        if replyTo != nil {
            replyTo = nil
            return .handled
        }
        if !activeGhostPrediction.isEmpty {
            dismissGhostPrediction()
            return .handled
        }
        return .ignored
    }
    @MainActor
    private func hydrateDraftForCurrentKey() {
        draftSyncTask?.cancel()
        draftSyncTask = nil
        mentionTask?.cancel()
        mentionTask = nil
        stopGuardTask?.cancel()
        stopGuardTask = nil
        if stopGuardActive { stopGuardActive = false }
        if pendingCursorOffset != nil { pendingCursorOffset = nil }
        if composerDropTargeted { composerDropTargeted = false }
        if !hydratedDraftKey.isEmpty, hydratedDraftKey != resolvedDraftKey {
            hub.setChatDraft(input, for: hydratedDraftKey)
            let prevSession = hub.composerSession(for: hydratedDraftKey)
            hub.setChatDraftAttachments(prevSession.pendingAttachments, for: hydratedDraftKey)
            if reportsLiveComposerEmptiness, hydratedDraftKey.hasPrefix("bot:") {
                hub.clearComposerLiveInputState(for: String(hydratedDraftKey.dropFirst(4)))
            }
        }
        let key = resolvedDraftKey
        hydratedDraftKey = ""
        let nextInput = hub.chatDraft(for: key)
        if input != nextInput { input = nextInput }
        let session = hub.composerSession(for: key)
        if session.pendingAttachments.isEmpty {
            let storedAttachments = hub.chatDraftAttachments(for: key)
            if !storedAttachments.isEmpty { session.pendingAttachments = storedAttachments }
        }
        hydratedDraftKey = key
        reconcileRestoredPendingAttachments()
        if reportsLiveComposerEmptiness {
            hub.setComposerLiveInputEmpty(isComposerEmptyForPrediction, for: botId)
        }
        if !mentions.isEmpty { mentions = [] }
        if acDismissed { acDismissed = false }
        if supportsPendingForward && hub.chatDraftPendingForward(for: key) != nil { focusRequestSeq += 1 }
        if showChatSettings { showChatSettings = false }
        if activeSheet != nil { activeSheet = nil }
        if selectedImageAttachmentId != nil { selectedImageAttachmentId = nil }
        if isComposing { isComposing = false }
        voiceController.prewarmIfAuthorized()
    }
    private func handleInputChanged(_ next: String) {
        acDismissed = false
        mentionTask?.cancel()
        if let m = activeMentionRange {
            let q = m.query
            let targetBot = botId
            mentionTask = Task {
                try? await Task.sleep(nanoseconds: 120_000_000)
                guard !Task.isCancelled else { return }
                if let items = try? await hub.fetchMentions(targetBot, query: q) {
                    guard !Task.isCancelled else { return }
                    await MainActor.run { mentions = items }
                }
            }
        } else if !mentions.isEmpty {
            mentions = []
        }
        guard hydratedDraftKey == resolvedDraftKey, !resolvedDraftKey.isEmpty else { return }
        let key = resolvedDraftKey
        draftSyncTask?.cancel()
        if next.isEmpty {
            draftSyncTask = nil
            hub.setChatDraft("", for: key)
        } else {
            draftSyncTask = Task { @MainActor in
                try? await Task.sleep(for: .milliseconds(450))
                guard !Task.isCancelled, hydratedDraftKey == key else { return }
                draftSyncTask = nil
                hub.setChatDraft(next, for: key)
            }
        }
    }
    private func handleExternalDraftChanged() {
        guard hydratedDraftKey == resolvedDraftKey, draftSyncTask == nil else { return }
        let val = hub.chatDraft(for: resolvedDraftKey)
        if input != val { input = val }
    }
    private func handlePendingChatInsert(_ seq: Int?) {
        guard onCustomSend == nil && onCustomSendAttachments == nil else { return }
        guard seq != nil, let insert = hub.pendingChatInsert, !insert.text.isEmpty else { return }
        if let targetBot = insert.botId, !targetBot.isEmpty, targetBot != botId { return }
        let needsSpace = !input.isEmpty && !(input.last?.isWhitespace ?? false)
        input += (needsSpace ? " " : "") + insert.text
        focusRequestSeq += 1
        hub.consumePendingChatInsert(seq: insert.seq)
    }
    private func handleShowStopChanged(wasStop: Bool, isNowStop: Bool) {
        stopGuardTask?.cancel()
        if isNowStop && !wasStop {
            stopGuardActive = true
            stopGuardTask = Task { @MainActor in
                try? await Task.sleep(for: .milliseconds(500))
                if !Task.isCancelled { stopGuardActive = false }
            }
        } else if !isNowStop {
            stopGuardActive = false
        }
    }
    private func handleDisappear() {
        draftSyncTask?.cancel()
        draftSyncTask = nil
        mentionTask?.cancel()
        mentionTask = nil
        stopGuardTask?.cancel()
        stopGuardTask = nil
        if hydratedDraftKey == resolvedDraftKey, !resolvedDraftKey.isEmpty {
            hub.setChatDraft(input, for: resolvedDraftKey)
            hub.setChatDraftAttachments(pendingAttachments, for: resolvedDraftKey)
        }
        if reportsLiveComposerEmptiness {
            hub.clearComposerLiveInputState(for: botId)
        }
        if selectedImageAttachmentId != nil { selectedImageAttachmentId = nil }
        if isComposing { isComposing = false }
        voiceHoldActive = false
    }
    private var reportsLiveComposerEmptiness: Bool {
        onCustomSend == nil && onCustomSendAttachments == nil && runtimeOverride == nil
    }
    private var isComposerEmptyForPrediction: Bool {
        input.isEmpty && !isComposing && pendingAttachments.isEmpty && pendingForward == nil && !voiceController.isBusy
    }
    private func handleComposerEmptyChanged(_ isEmpty: Bool) {
        guard reportsLiveComposerEmptiness, hydratedDraftKey == resolvedDraftKey else { return }
        hub.setComposerLiveInputEmpty(isEmpty, for: botId)
    }
    private func openStagedImageGallery(selectedId: String) {
        let fallback = hub.t("imageAltFallback")
        let gallery = ImageGalleryBuilder.build(pendingAttachments: pendingAttachments, fallbackName: fallback)
        guard !gallery.isEmpty else { return }
        let idx = gallery.firstIndex(where: { $0.id == "staged:\(selectedId)" }) ?? 0
        router.imageGallery = ImageGalleryPresentation(items: gallery, initialIndex: idx, onForwardMessage: nil)
    }
    private var activeGhostPrediction: String {
        guard onCustomSend == nil, onCustomSendAttachments == nil, runtimeOverride == nil, pendingForward == nil else { return "" }
        let enabled = hub.settings?.composerPredictionsEnabled ?? true
        let latest = ComposerPredictionLogic.findLatestVisibleMessage(hub.msgs[botId])
        let pendingInteraction = ComposerPredictionLogic.hasPendingInteraction(
            botId: botId,
            sessionId: ComposerPredictionLogic.resolveSessionId(bot: currentBot, fallbackSessionId: latest?.sessionId),
            messages: hub.msgs[botId],
            latestVisibleMessage: latest,
            approvals: hub.approvals,
            questions: hub.questions,
            secrets: hub.secrets,
            takeovers: hub.takeovers
        )
        return ComposerPredictionLogic.resolve(
            enabled: enabled,
            bot: currentBot,
            draft: input,
            isComposing: isComposing,
            attachmentCount: pendingAttachments.count,
            isBusy: isBusy,
            queuedCount: effectiveQueuedCount,
            voiceBusy: voiceController.isBusy,
            hasPendingInteraction: pendingInteraction,
            latestVisibleMessage: latest
        )
    }
    private var showBgModelHint: Bool {
        let allow = onCustomSend == nil && onCustomSendAttachments == nil && runtimeOverride == nil
        let latest = allow ? ComposerPredictionLogic.findLatestVisibleMessage(hub.msgs[botId]) : nil
        return ComposerPredictionLogic.shouldShowBackgroundModelHint(
            allowComposerPrediction: allow,
            settings: hub.settings,
            bot: currentBot,
            draft: input,
            isComposing: isComposing,
            attachmentCount: pendingAttachments.count,
            isBusy: isBusy,
            queuedCount: effectiveQueuedCount,
            voiceBusy: voiceController.isBusy,
            pendingForward: pendingForward != nil,
            latestVisibleMessage: latest,
            dismissed: bgModelHintDismissed
        )
    }
    private func acceptGhostPrediction() {
        let ghost = activeGhostPrediction
        guard !ghost.isEmpty else { return }
        acDismissed = false
        input = ghost
        pendingCursorOffset = (ghost as NSString).length
        focusRequestSeq += 1
    }
    private func dismissGhostPrediction() {
        guard !activeGhostPrediction.isEmpty else { return }
        hub.dismissComposerPrediction(botId)
    }
    private func handleTextSubmit(altModifier: Bool) {
        if showStop {
            if !stopGuardActive { interrupt() }
        } else if showResume {
            resumeQueue()
        } else if isBusy && !isImmediateSlashDraft {
            let flipped = altModifier || commandModifierHeld
            let mode = isSlashDraft
                ? "queue"
                : (flipped ? (defaultRunningSendMode == "steer" ? "queue" : "steer") : defaultRunningSendMode)
            submit(mode: mode)
        } else {
            submit()
        }
    }
    private func handleUnfocusedLongPressStart() {
        guard !voiceController.isBusy else { return }
        voiceHoldActive = true
        voiceFeedbackSeq &+= 1
        configureVoiceHandlers()
        if let startTask = voiceController.beginStart(hotwords: mergedVoiceHotwords(), mode: .holdToTalk) {
            Task {
                await startTask.value
                if !voiceController.isBusy {
                    voiceHoldActive = false
                }
            }
        } else {
            voiceHoldActive = false
        }
    }
    private func handleUnfocusedLongPressDrag(_ dy: CGFloat) {
        guard voiceHoldActive else { return }
        voiceController.isCancelPending = dy < -60
    }
    private func handleUnfocusedLongPressEnd(dy: CGFloat, gestureCancelled: Bool) {
        guard voiceHoldActive else { return }
        voiceHoldActive = false
        let shouldCancel = gestureCancelled || dy < -60 || voiceController.isCancelPending
        if shouldCancel {
            Task {
                let wasBusy = voiceController.isBusy
                await voiceController.cancel()
                if wasBusy {
                    hub.showToast(hub.t("voiceCancelled"))
                }
            }
        } else {
            Task {
                await commitVoiceDictation()
            }
        }
    }
    private func handleVoicePressStart() {
        guard !voiceController.isBusy else { return }
        voiceFeedbackSeq &+= 1
        configureVoiceHandlers()
        voiceController.beginStart(hotwords: mergedVoiceHotwords(), mode: .holdToTalk)
    }
    private func handleVoicePromoteToHold() {
        voiceFeedbackSeq &+= 1
        voiceController.promoteToHoldMode()
    }
    private func handleVoiceTapLocked() {
        voiceController.promoteToLockedMode()
    }
    private func handleVoiceTapStop() {
        Task {
            if voiceController.isRecording || voiceController.isStarting {
                await commitVoiceDictation()
            } else if !voiceController.isBusy {
                voiceFeedbackSeq &+= 1
                configureVoiceHandlers()
                await voiceController.start(hotwords: mergedVoiceHotwords(), mode: .lockedTap)
            }
        }
    }
    private func handleVoiceHoldEnd(shouldCancel: Bool) {
        Task {
            if shouldCancel {
                let wasBusy = voiceController.isBusy
                await voiceController.cancel()
                if wasBusy {
                    hub.showToast(hub.t("voiceCancelled"))
                }
            } else {
                await commitVoiceDictation()
            }
        }
    }
    private func composerInputCard(hasContent: Bool, hasUploading: Bool) -> ComposerInputCardView {
        let placeholder = pendingForward != nil
            ? hub.t("msgForwardCommentPh")
            : (placeholderOverride ?? hub.t("msgBotPh", ["name": name]))
        return ComposerInputCardView(
            botId: botId,
            isBusy: isBusy,
            inDesktopSidebar: inDesktopSidebar,
            pal: pal,
            placeholder: placeholder,
            focusRequestSeq: focusRequestSeq,
            ghostPrediction: activeGhostPrediction,
            runtimeOverride: runtimeOverride,
            currentBot: currentBot,
            effectiveHarness: effectiveHarnessId,
            effectiveRawModel: effectiveRawModel,
            compactModelDisplay: compactModelDisplay,
            ringFillState: ringFillState,
            allowRotate: allowRotate,
            hasContent: hasContent,
            hasUploading: hasUploading,
            sending: sending,
            showStop: showStop,
            stopGuardActive: stopGuardActive,
            showResume: showResume,
            isSlashDraft: isSlashDraft,
            isImmediateSlashDraft: isImmediateSlashDraft,
            effectiveRunningMode: effectiveRunningMode,
            effectiveSupportsSteer: effectiveSupportsSteer,
            voiceController: voiceController,
            input: $input,
            pendingCursorOffset: $pendingCursorOffset,
            sendErr: $sendErr,
            showChatSettings: $showChatSettings,
            composerDropTargeted: $composerDropTargeted,
            onCustomCompact: onCustomCompact,
            onCustomUpdateRuntime: onCustomUpdateRuntime,
            onAcceptGhostPrediction: { acceptGhostPrediction() },
            onDismissGhostPrediction: { dismissGhostPrediction() },
            canSubmit: { showStop || showResume || !hasUploading },
            onTextSubmit: { handleTextSubmit(altModifier: $0) },
            onPasteAttachments: { urls, images, cursor in
                if !urls.isEmpty { importFileURLs(urls) }
                if !images.isEmpty { uploadPastedImages(images, atOffset: cursor) }
            },
            onPasteText: { handlePastedText($0) },
            onMarkedTextChange: { marked in
                if isComposing != marked { isComposing = marked }
            },
            onTextInputFocused: {
                if selectedImageAttachmentId != nil { selectedImageAttachmentId = nil }
            },
            isUnfocusedLongPressEnabled: {
                VoiceSettings.shared.unfocusedLongPressEnabled && !voiceController.isBusy
            },
            onUnfocusedLongPressStart: { handleUnfocusedLongPressStart() },
            onUnfocusedLongPressDrag: { handleUnfocusedLongPressDrag($0) },
            onUnfocusedLongPressEnd: { dy, cancelled in
                handleUnfocusedLongPressEnd(dy: dy, gestureCancelled: cancelled)
            },
            onPickPhotos: { anchor in
                if !sendErr.isEmpty { sendErr = "" }
                hubPresentPhotoPicker(
                    from: anchor,
                    maxSelectionCount: 5,
                    onStarted: { placeholders in beginPickedPhotoPlaceholders(placeholders) },
                    onItemReady: { localId, photo, preview in
                        completeLoadedAttachment(localId: localId, data: photo.data, filename: photo.filename, mimeType: photo.mimeType, preview: preview)
                    },
                    onItemFailed: { localId, msg in failLoadedAttachment(localId: localId, message: msg) },
                    onError: { msg in sendErr = msg }
                )
            },
            onTakePhoto: { anchor in
                if !sendErr.isEmpty { sendErr = "" }
                hubPresentCameraPicker(
                    from: anchor,
                    onStarted: { placeholders in beginPickedPhotoPlaceholders(placeholders) },
                    onItemReady: { localId, photo, preview in
                        completeLoadedAttachment(localId: localId, data: photo.data, filename: photo.filename, mimeType: photo.mimeType, preview: preview)
                    },
                    onItemFailed: { localId, msg in failLoadedAttachment(localId: localId, message: msg) },
                    onError: { msg in sendErr = msg }
                )
            },
            onPickFiles: { anchor in
                if !sendErr.isEmpty { sendErr = "" }
                hubPresentFilePicker(from: anchor, allowsMultipleSelection: true) { urls in
                    importFileURLs(urls)
                } onError: { msg in sendErr = msg }
            },
            onPasteClipboard: { pasteFromClipboard() },
            onScheduleWakeup: { activeSheet = .wakeup },
            onRecentPhotosStarted: { placeholders in
                if !sendErr.isEmpty { sendErr = "" }
                beginPickedPhotoPlaceholders(placeholders)
            },
            onRecentPhotoReady: { localId, photo, preview in
                completeLoadedAttachment(localId: localId, data: photo.data, filename: photo.filename, mimeType: photo.mimeType, preview: preview)
            },
            onRecentPhotoFailed: { localId, msg in
                failLoadedAttachment(localId: localId, message: msg)
            },
            onVoicePressStart: { handleVoicePressStart() },
            onVoicePromoteToHold: { handleVoicePromoteToHold() },
            onVoiceTapLocked: { handleVoiceTapLocked() },
            onVoiceTapStop: { handleVoiceTapStop() },
            onVoiceHoldEnd: { handleVoiceHoldEnd(shouldCancel: $0) },
            onInterrupt: { interrupt() },
            onResumeQueue: { resumeQueue() },
            onSubmit: { submit(mode: $0) },
            onImportFileURLs: { importFileURLs($0) }
        )
    }
    private static let maxAttachmentBytes = 50 * 1024 * 1024
    @MainActor private func syncDraftAttachments() {
        guard hydratedDraftKey == resolvedDraftKey, !resolvedDraftKey.isEmpty else { return }
        hub.setChatDraftAttachments(pendingAttachments, for: resolvedDraftKey)
    }
    @MainActor
    private func handlePastedText(_ plainText: String) -> Bool {
        if plainText.utf8.count > PastedTextAttachmentPolicy.maxTextAttachmentBytes {
            sendErr = hub.t("messageTooLarge")
            return true
        }
        guard PastedTextAttachmentPolicy.shouldConvertPastedText(plainText, currentDraftLength: input.count) else {
            return false
        }
        let format = PastedTextAttachmentPolicy.detectPastedTextFormat(plainText)
        let existingNames = Set(pendingAttachments.map(\.name))
        let filename = PastedTextAttachmentPolicy.buildPastedTextFileName(
            plainText,
            format: format,
            existingNames: existingNames
        )
        let data = Data(plainText.utf8)
        let charCount = plainText.count
        let lineCount = PastedTextAttachmentPolicy.countTextLines(plainText)
        let localId = UUID().uuidString
        let att = PendingAttachment(
            id: localId,
            name: filename,
            isImage: false,
            mimeType: format.mimeType,
            imageData: nil,
            uploadData: data,
            previewImage: nil,
            uploading: true,
            progress: 0,
            error: nil,
            pastedText: plainText,
            charCount: charCount,
            lineCount: lineCount
        )
        pendingAttachments.append(att)
        sendErr = ""
        syncDraftAttachments()
        startUploadTask(localId: localId, data: data, filename: filename, mimeType: format.mimeType)
        return true
    }
    @MainActor
    private func revertPendingAttachmentToInput(_ att: PendingAttachment) {
        let text: String? = att.pastedText ?? att.uploadData.flatMap { String(data: $0, encoding: .utf8) }
        guard let text, !text.isEmpty else { return }
        let merged = PastedTextAttachmentPolicy.mergeRevertedTextIntoDraft(existingDraft: input, revertedText: text)
        input = merged
        pendingCursorOffset = (merged as NSString).length
        removePendingAttachment(att.id, imgIdx: 0)
        focusRequestSeq += 1
    }
    @MainActor
    private func pasteFromClipboard() {
        if let (urls, images) = hubExtractPasteboardAttachments() {
            if !urls.isEmpty { importFileURLs(urls) }
            if !images.isEmpty { uploadPastedImages(images, atOffset: nil) }
            return
        }
        if let plain = hubReadPasteboardPlainText(), !plain.isEmpty {
            if !handlePastedText(plain) {
                input += plain
                focusRequestSeq += 1
            }
        }
    }
    private func uploadPastedImages(_ images: [HubPasteboardImageInput], atOffset: Int?) {
        let ts = Int(Date().timeIntervalSince1970); var cursor = atOffset
        for (idx, imageInput) in images.enumerated() {
            let base = "clipboard-\(ts)\(idx > 0 ? "-\(idx)" : "")"; let localId = UUID().uuidString; cursor = enqueuePlaceholder(localId: localId, filename: "\(base).png", mimeType: "image/png", isImage: true, atOffset: cursor)
            let loadTask = Task {
                let normalized = await Task.detached(priority: .userInitiated) { hubNormalizePasteboardImage(imageInput, filenameBase: base) }.value; guard !Task.isCancelled else { return }
                await MainActor.run {
                    loadTasks.removeValue(forKey: localId)
                    if let normalized { completeLoadedAttachment(localId: localId, data: normalized.data, filename: normalized.filename, mimeType: normalized.mimeType, preview: normalized.preview) } else { failLoadedAttachment(localId: localId, message: hub.t("uploadFailed")) }
                }
            }
            loadTasks[localId] = loadTask
        }
    }
    private func isConnectedToLocalHub() -> Bool {
        guard let host = URL(string: hub.baseURL)?.host?.lowercased() else { return false }; return host == "127.0.0.1" || host == "localhost" || host == "::1"
    }
    private func workspaceRelativePath(for url: URL) -> String? {
        guard isConnectedToLocalHub(),
              let rawWs = currentBot?.workspace?.trimmingCharacters(in: .whitespacesAndNewlines),
              !rawWs.isEmpty else { return nil }
        let wsReal = URL(fileURLWithPath: rawWs).resolvingSymlinksInPath().standardizedFileURL.path; let fileReal = url.resolvingSymlinksInPath().standardizedFileURL.path; let prefix = wsReal.hasSuffix("/") ? wsReal : wsReal + "/"; guard fileReal.hasPrefix(prefix) else { return nil }; let rel = String(fileReal.dropFirst(prefix.count)); guard !rel.isEmpty, !rel.hasPrefix(".git/"), rel != ".git" else { return nil }; return rel
    }
    private func importFileURLs(_ urls: [URL]) {
        let tempRoot = FileManager.default.temporaryDirectory.standardizedFileURL.path
        for url in urls {
            let accessed = url.startAccessingSecurityScopedResource(); let isDir = (try? url.resourceValues(forKeys: [.isDirectoryKey]))?.isDirectory == true
            if isDir {
                var collected: [(URL, String)] = []; let rootName = url.lastPathComponent
                if let enumerator = FileManager.default.enumerator(at: url, includingPropertiesForKeys: [.isRegularFileKey], options: [.skipsHiddenFiles]) {
                    for case let child as URL in enumerator {
                        if collected.count >= 50 { break }
                        if let rv = try? child.resourceValues(forKeys: [.isRegularFileKey]), rv.isRegularFile == true {
                            let childRel = child.path.replacingOccurrences(of: url.path + "/", with: ""); let flatName = "\(rootName)__\(childRel.replacingOccurrences(of: "/", with: "__"))"
                            collected.append((child, flatName))
                        }
                    }
                }
                if accessed { url.stopAccessingSecurityScopedResource() }
                for (childURL, flatName) in collected { importSingleFileURL(childURL, displayNameOverride: flatName, tempRoot: tempRoot) }
                continue
            }
            if accessed { url.stopAccessingSecurityScopedResource() }
            if let relPath = workspaceRelativePath(for: url) {
                let mention = "@\(relPath) "
                if input.isEmpty || input.last?.isWhitespace == true { input += mention } else { input += " " + mention }
                continue
            }
            importSingleFileURL(url, displayNameOverride: nil, tempRoot: tempRoot)
        }
    }
    private func importSingleFileURL(_ url: URL, displayNameOverride: String?, tempRoot: String) {
        let name = displayNameOverride ?? url.lastPathComponent; let mime = UTType(filenameExtension: url.pathExtension)?.preferredMIMEType ?? "application/octet-stream"; let isImg = mime.hasPrefix("image/"); let maxBytes = Self.maxAttachmentBytes; let isDropTemp = url.standardizedFileURL.path.hasPrefix(tempRoot) && url.deletingLastPathComponent().lastPathComponent.hasPrefix("hub-drop-"); let localId = UUID().uuidString; _ = enqueuePlaceholder(localId: localId, filename: name, mimeType: mime, isImage: isImg)
        let loadTask = Task {
            let result: Result<(Data, String, String, PlatformImage?), Error> = await Task.detached(priority: .userInitiated) {
                let accessed = url.startAccessingSecurityScopedResource()
                defer {
                    if accessed { url.stopAccessingSecurityScopedResource() }
                    if isDropTemp { try? FileManager.default.removeItem(at: url.deletingLastPathComponent()) }
                }
                do {
                    let raw = try hubCoordinatedReadBoundedFile(url: url, maxBytes: maxBytes)
                    if isImg { let norm = hubNormalizeWebImageData(raw, filename: name, mimeType: mime); let preview = hubDecodePreviewImageSync(from: norm.data, maxPixelSize: 160); return .success((norm.data, norm.filename, norm.mimeType, preview)) }
                    return .success((raw, name, mime, nil))
                } catch HubAttachmentReadError.tooLarge { return .failure(HubError(message: L.t("uploadFailed"))) } catch { return .failure(error) }
            }.value
            guard !Task.isCancelled else { return }
            await MainActor.run {
                loadTasks.removeValue(forKey: localId)
                switch result {
                case let .success((data, finalName, finalMime, preview)): completeLoadedAttachment(localId: localId, data: data, filename: finalName, mimeType: finalMime, preview: preview)
                case let .failure(error): failLoadedAttachment(localId: localId, message: errText(error, hub.t("uploadFailed")))
                }
            }
        }
        loadTasks[localId] = loadTask
    }
    private func attachmentUploadSnapshot(_ att: PendingAttachment) -> HubAttachmentUploadSnapshot {
        HubAttachmentUploadSnapshot(uploading: att.uploading, hasMedia: att.media != nil, hasUploadData: att.uploadData != nil, hasError: att.error != nil)
    }
    @MainActor private func reconcileRestoredPendingAttachments() {
        let session = composerSession
        var didMutate = false
        var toResume: [(localId: String, data: Data, filename: String, mimeType: String)] = []
        for idx in session.pendingAttachments.indices {
            let att = session.pendingAttachments[idx]
            if session.hasActivePipeline(for: att.id) {
                continue
            }
            switch HubComposerAttachmentUploadGate.reconcileRestored(attachmentUploadSnapshot(att)) {
            case .keepAsIs:
                break
            case .markReady:
                session.pendingAttachments[idx].uploading = false
                session.pendingAttachments[idx].progress = 100
                session.pendingAttachments[idx].error = nil
                didMutate = true
            case .resumeUpload:
                if let data = att.uploadData {
                    session.pendingAttachments[idx].uploading = true
                    session.pendingAttachments[idx].progress = 0
                    session.pendingAttachments[idx].error = nil
                    didMutate = true
                    toResume.append((att.id, data, att.name, att.mimeType))
                }
            case .markFailed:
                session.pendingAttachments[idx].uploading = false
                session.pendingAttachments[idx].progress = nil
                session.pendingAttachments[idx].error = hub.t("uploadFailed")
                didMutate = true
            }
        }
        if didMutate { syncDraftAttachments() }
        for item in toResume {
            startUploadTask(localId: item.localId, data: item.data, filename: item.filename, mimeType: item.mimeType)
        }
    }
    @MainActor private func cancelAllUploadTasks() {
        for task in loadTasks.values { task.cancel() }
        loadTasks.removeAll()
        for task in uploadTasks.values { task.cancel() }
        uploadTasks.removeAll()
        for task in inFlightUploads.values { task.cancel() }
        inFlightUploads.removeAll()
    }
    @MainActor private func removePendingAttachment(_ id: String, imgIdx: Int) {
        if let loadTask = loadTasks.removeValue(forKey: id) { loadTask.cancel() }
        if let task = uploadTasks.removeValue(forKey: id) { task.cancel() }
        if let inflight = inFlightUploads.removeValue(forKey: id) { inflight.cancel() }
        if let mediaId = pendingAttachments.first(where: { $0.id == id })?.media?.id {
            let targetBot = botId; Task { await hub.deleteStagedAttachment(targetBot, attachmentId: mediaId) }
        }
        if imgIdx > 0 { input = removeImageTokenFromDraft(input, removedIndex: imgIdx) }
        pendingAttachments.removeAll { $0.id == id }
        if selectedImageAttachmentId == id { selectedImageAttachmentId = nil }
        if case let .attachmentPreview(cur) = activeSheet, cur.id == id { activeSheet = nil }
        syncDraftAttachments()
    }
    @MainActor private func selectPendingImageAttachment(_ id: String) {
        selectedImageAttachmentId = id
        platformResignTextInputFocus()
    }
    @MainActor private func resolveLocalOriginalImageData(for att: PendingAttachment) -> Data? {
        if let data = att.uploadData, !data.isEmpty { return data }
        if let data = att.imageData, !data.isEmpty { return data }
        return nil
    }
    @MainActor private func copyPendingImageAttachment(_ att: PendingAttachment) {
        guard att.isImage else { return }
        if let data = resolveLocalOriginalImageData(for: att) {
            let ok = platformCopyImageToClipboard(image: nil, data: data, mimeType: att.mimeType, filename: att.name)
            hub.showToast(hub.t(ok ? "imgPreviewCopied" : "imgPreviewCopyFailed"))
            return
        }
        guard let remoteURL = att.media?.url, !remoteURL.isEmpty else {
            hub.showToast(hub.t("imgPreviewCopyFailed"))
            return
        }
        let mimeType = att.mimeType
        let filename = att.name
        let store = hub
        Task { @MainActor in
            let fetched = try? await store.fetchMediaData(remoteURL)
            let ok = platformCopyImageToClipboard(image: nil, data: fetched, mimeType: mimeType, filename: filename)
            store.showToast(store.t(ok ? "imgPreviewCopied" : "imgPreviewCopyFailed"))
        }
    }
    @MainActor private func cutPendingImageAttachment(_ att: PendingAttachment, imgIdx: Int) {
        guard att.isImage else { return }
        if let data = resolveLocalOriginalImageData(for: att) {
            let ok = platformCopyImageToClipboard(image: nil, data: data, mimeType: att.mimeType, filename: att.name)
            if ok {
                let liveImgIdx = currentImageIndex(for: att.id) ?? imgIdx
                removePendingAttachment(att.id, imgIdx: liveImgIdx)
                hub.showToast(hub.t("composerImageCut"))
            } else {
                hub.showToast(hub.t("composerImageCutFailed"))
            }
            return
        }
        guard let remoteURL = att.media?.url, !remoteURL.isEmpty else {
            hub.showToast(hub.t("composerImageCutFailed"))
            return
        }
        let attId = att.id
        let mimeType = att.mimeType
        let filename = att.name
        let store = hub
        Task { @MainActor in
            let fetched = try? await store.fetchMediaData(remoteURL)
            let ok = platformCopyImageToClipboard(image: nil, data: fetched, mimeType: mimeType, filename: filename)
            if ok {
                if let liveImgIdx = currentImageIndex(for: attId) {
                    removePendingAttachment(attId, imgIdx: liveImgIdx)
                }
                store.showToast(store.t("composerImageCut"))
            } else {
                store.showToast(store.t("composerImageCutFailed"))
            }
        }
    }
    @MainActor private func cutPendingImageAttachmentById(_ id: String) {
        guard let att = pendingAttachments.first(where: { $0.id == id && $0.isImage }),
              let imgIdx = currentImageIndex(for: id) else { return }
        cutPendingImageAttachment(att, imgIdx: imgIdx)
    }
    @MainActor private func currentImageIndex(for attachmentId: String) -> Int? {
        var idx = 0
        for item in pendingAttachments where item.isImage {
            idx += 1
            if item.id == attachmentId { return idx }
        }
        return nil
    }
    @MainActor private func makeComposerImageDragProvider(for att: PendingAttachment) -> NSItemProvider {
        if draftSyncTask != nil {
            draftSyncTask?.cancel()
            draftSyncTask = nil
            if hydratedDraftKey == resolvedDraftKey, !resolvedDraftKey.isEmpty {
                hub.setChatDraft(input, for: resolvedDraftKey)
            }
        }
        let payload = HubComposerImageDragPayload(
            sourceBotId: botId,
            sourceDraftKey: resolvedDraftKey,
            attachmentId: att.id,
            filename: att.name,
            mimeType: att.mimeType
        )
        return hubMakeComposerImageDragProvider(
            payload: payload,
            imageData: resolveLocalOriginalImageData(for: att),
            previewImage: att.previewImage
        )
    }
    @MainActor private func retryUpload(_ localId: String) {
        guard let idx = pendingAttachments.firstIndex(where: { $0.id == localId }),
              let data = pendingAttachments[idx].uploadData else { return }
        let filename = pendingAttachments[idx].name; let mimeType = pendingAttachments[idx].mimeType
        pendingAttachments[idx].uploading = true
        pendingAttachments[idx].progress = 0
        pendingAttachments[idx].error = nil
        syncDraftAttachments()
        startUploadTask(localId: localId, data: data, filename: filename, mimeType: mimeType)
    }
    @MainActor private func startUploadTask(localId: String, data: Data, filename: String, mimeType: String) {
        hub.startComposerAttachmentUpload(
            botId: botId,
            draftKey: resolvedDraftKey,
            localId: localId,
            data: data,
            filename: filename,
            mimeType: mimeType
        )
    }
    @MainActor private func beginPickedPhotoPlaceholders(_ placeholders: [HubPickedPhotoPlaceholder]) {
        guard !placeholders.isEmpty else { return }; let startImgIndex = pendingAttachments.filter(\.isImage).count + 1
        for placeholder in placeholders {
            pendingAttachments.append(PendingAttachment(id: placeholder.localId, name: placeholder.filename, isImage: true, mimeType: "image/jpeg", imageData: nil, uploadData: nil, previewImage: nil, uploading: true, progress: nil))
        }
        input = insertImageTokensIntoDraft(input, startIndex: startImgIndex, count: placeholders.count); pendingCursorOffset = (input as NSString).length
        syncDraftAttachments()
    }
    @MainActor @discardableResult
    private func enqueuePlaceholder(localId: String, filename: String, mimeType: String, isImage: Bool, atOffset: Int? = nil) -> Int? {
        let nextImgIndex = pendingAttachments.filter(\.isImage).count + 1
        pendingAttachments.append(PendingAttachment(id: localId, name: filename, isImage: isImage, mimeType: mimeType, imageData: nil, uploadData: nil, previewImage: nil, uploading: true, progress: nil))
        var nextCursor = atOffset
        if isImage {
            if let atOffset {
                let res = insertImageTokenInDraftWithCursor(input, atUTF16Offset: atOffset, index: nextImgIndex); input = res.text; pendingCursorOffset = res.nextOffset
                nextCursor = res.nextOffset
            } else { input = insertImageTokensIntoDraft(input, startIndex: nextImgIndex, count: 1); let end = (input as NSString).length; pendingCursorOffset = end; nextCursor = end }
        }
        syncDraftAttachments()
        return nextCursor
    }
    @MainActor private func completeLoadedAttachment(localId: String, data: Data, filename: String, mimeType: String, preview: PlatformImage?) {
        guard let idx = pendingAttachments.firstIndex(where: { $0.id == localId }) else { return }
        pendingAttachments[idx].name = filename
        pendingAttachments[idx].mimeType = mimeType
        pendingAttachments[idx].uploadData = data
        if let preview { pendingAttachments[idx].previewImage = preview }
        pendingAttachments[idx].uploading = true
        pendingAttachments[idx].progress = 0
        pendingAttachments[idx].error = nil
        syncDraftAttachments()
        startUploadTask(localId: localId, data: data, filename: filename, mimeType: mimeType)
    }
    @MainActor private func failLoadedAttachment(localId: String, message: String) {
        if let idx = pendingAttachments.firstIndex(where: { $0.id == localId }) {
            pendingAttachments[idx].uploading = false
            pendingAttachments[idx].progress = nil
            pendingAttachments[idx].error = message
            syncDraftAttachments()
        }
        sendErr = message
    }
    private func submit(mode: String? = nil) {
        let uploadSnapshots = pendingAttachments.map(attachmentUploadSnapshot)
        let hasBlockingLoad = HubComposerAttachmentUploadGate.hasBlockingLoad(uploadSnapshots)
        guard !hasBlockingLoad, !sending else { return }
        let text = input
        var sentIds = Set<String>()
        var sentAttachments: [PendingAttachment] = []
        for att in pendingAttachments {
            guard att.error == nil, att.media != nil || (att.uploadData != nil && !(att.uploadData!.isEmpty)) else { continue }
            var copy = att
            if copy.media == nil, let inflight = inFlightUploads.removeValue(forKey: att.id) {
                uploadTasks.removeValue(forKey: att.id)
                copy.inFlightUploadTask = inflight
            }
            sentAttachments.append(copy)
            sentIds.insert(att.id)
        }
        let readyMediaIds = sentAttachments.compactMap { $0.media?.id }
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        let sentForward = pendingForward
        guard !trimmed.isEmpty || !sentAttachments.isEmpty || sentForward != nil else { return }
        let resolvedMode: String? = isBusy ? (mode ?? effectiveRunningMode) : nil
        let sentReply = sentForward != nil ? nil : replyTo
        draftSyncTask?.cancel()
        draftSyncTask = nil
        voicePolishAnchor = nil
        voiceController.cancelBackgroundPolish()
        input = ""
        pendingAttachments.removeAll { sentIds.contains($0.id) }
        if let sel = selectedImageAttachmentId, sentIds.contains(sel) { selectedImageAttachmentId = nil }
        if case let .attachmentPreview(cur) = activeSheet, sentIds.contains(cur.id) { activeSheet = nil }
        if sentReply != nil { replyTo = nil }
        if sentForward != nil { clearPendingForward() }
        sendErr = ""
        if !resolvedDraftKey.isEmpty { hub.setChatDraft("", for: resolvedDraftKey) }
        syncDraftAttachments()
        sendFeedbackSeq += 1
        onWillSend?()
        if let onCustomSendAttachments {
            onCustomSendAttachments(trimmed, sentAttachments, resolvedMode)
            return
        }
        if let onCustomSend {
            sendCustom(text, trimmed: trimmed, mediaIds: readyMediaIds, mode: resolvedMode, restoreAttachments: sentAttachments, handler: onCustomSend)
            return
        }
        hub.sendBotMessageWithOutbox(
            botId: botId,
            text: trimmed,
            attachments: sentAttachments,
            mode: resolvedMode,
            replyTo: sentReply,
            forward: sentForward
        )
    }
    private func sendCustom(_ raw: String, trimmed: String, mediaIds: [String] = [], mode: String? = nil, restoreAttachments: [PendingAttachment] = [], handler: @escaping (String, [String], String?) async throws -> Void) {
        sendErr = ""; sending = true
        Task {
            do {
                try await handler(trimmed, mediaIds, mode)
            } catch {
                let msg = errText(error, hub.t("sendFailed"))
                if !msg.hasSuffix("interrupted") {
                    if input.isEmpty { input = raw }
                    if pendingAttachments.isEmpty && !restoreAttachments.isEmpty {
                        pendingAttachments = restoreAttachments
                        syncDraftAttachments()
                    }
                    sendErr = msg
                }
            }
            sending = false
        }
    }
    private func resumeQueue() {
        sendErr = ""
        Task {
            do {
                if let onCustomResumeQueue { try await onCustomResumeQueue() } else { try await hub.resumeBotQueue(botId) }
            } catch { sendErr = errText(error, hub.t("sendFailed")) }
        }
    }
    private func interrupt() {
        stopFeedbackSeq += 1
        Task {
            do {
                if let onCustomStop { try await onCustomStop() } else { _ = try await hub.interruptBot(botId) }
            } catch { sendErr = errText(error, hub.t("stopFailed")) }
        }
    }
    private func voiceHotwords() -> [String] {
        var words: [String] = []
        let trimmedName = name.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmedName.isEmpty { words.append(trimmedName) }
        if let ws = currentBot?.workspace?.trimmingCharacters(in: .whitespacesAndNewlines), !ws.isEmpty {
            let last = URL(fileURLWithPath: ws).lastPathComponent
            if !last.isEmpty { words.append(last) }
        }
        return words
    }
    private func mergedVoiceHotwords() -> [String] {
        VoiceSettings.mergeHotwords(
            custom: VoiceSettings.shared.customVocabularyTerms,
            contextual: voiceHotwords()
        )
    }
    @MainActor private func configureVoiceHandlers() {
        voiceController.isCustomApiConfigured = {
            guard let asr = hub.settings?.voiceAsr else { return false }
            if let avail = asr.available { return avail }
            return asr.configured == true
        }
        voiceController.isCustomApiHostOffline = {
            hub.settings?.voiceAsr?.hostOffline == true
        }
        voiceController.isCustomApiConfiguredForSwitch = {
            hub.settings?.voiceAsr?.configured == true
        }
        voiceController.customApiTranscribeHandler = { [hub, voiceController] data, filename, mimeType, language, hotwords in
            do {
                let res = try await hub.transcribeVoiceAudio(
                    data: data,
                    filename: filename,
                    mimeType: mimeType,
                    language: language,
                    hotwords: hotwords
                )
                if res.fallbackUsed == true, let peerName = res.routePeerName, !peerName.isEmpty {
                    await MainActor.run {
                        voiceController.backupHostNoticePeer = peerName
                    }
                }
                return res.text
            } catch let hubErr as HubError {
                throw VoiceASRTransportError(
                    code: hubErr.code,
                    status: hubErr.status,
                    message: hubErr.message
                )
            }
        }
    }
    @MainActor private func makeVoiceCommitCallbacks() -> (
        onRawReady: @MainActor (String) -> Void,
        onPolished: @MainActor (String, String) -> Void
    ) {
        voiceController.polishHandler = { text, language, hotwords in
            let effectiveHotwords = VoiceSettings.mergeHotwords(
                custom: VoiceSettings.shared.customVocabularyTerms,
                contextual: hotwords.isEmpty ? voiceHotwords() : hotwords
            )
            return try await hub.polishVoiceTranscript(text: text, language: language, hotwords: effectiveHotwords).text
        }
        let draftKey = resolvedDraftKey
        let store = hub
        let session = composerSession
        let onRawReady: @MainActor (String) -> Void = { rawText in
            let baseInput = input.isEmpty ? store.chatDraft(for: draftKey) : input
            let needsSpace = !baseInput.isEmpty && !(baseInput.last?.isWhitespace ?? false)
            let prefix = needsSpace ? " " : ""
            let insertOffset = ((baseInput + prefix) as NSString).length
            let updated = baseInput + prefix + rawText
            input = updated
            if !draftKey.isEmpty { store.setChatDraft(updated, for: draftKey, external: true) }
            session.voicePolishAnchor = VoiceDraftPolishAnchor(insertionStartOffset: insertOffset, rawText: rawText)
            if VoiceSettings.shared.autoSendAfterDictate && !session.pendingAttachments.contains(where: \.uploading) {
                submit()
            } else if !platformIsTouch {
                focusRequestSeq += 1
            }
        }
        let onPolished: @MainActor (String, String) -> Void = { rawText, polishedText in
            guard let anchor = session.voicePolishAnchor, anchor.rawText == rawText else { return }
            let currentDraft = !draftKey.isEmpty ? store.chatDraft(for: draftKey) : input
            let targetDraft = currentDraft.isEmpty ? input : currentDraft
            if let updated = VoiceDraftPolishAnchor.applyReplacement(
                draft: targetDraft,
                anchor: anchor,
                polishedText: polishedText
            ) {
                input = updated
                if !draftKey.isEmpty { store.setChatDraft(updated, for: draftKey, external: true) }
                session.voicePolishAnchor = nil
            }
        }
        return (onRawReady, onPolished)
    }
    @MainActor private func commitVoiceDictation() async {
        configureVoiceHandlers()
        let callbacks = makeVoiceCommitCallbacks()
        await voiceController.stopAndCommitStreaming(
            onRawReady: callbacks.onRawReady,
            onPolished: callbacks.onPolished
        )
        if voiceController.polishFallbackNoticeVisible {
            hub.showToast(hub.t("voicePolishFallbackNotice"))
        }
    }
    @MainActor private func retryPendingVoiceDictation() async {
        configureVoiceHandlers()
        let callbacks = makeVoiceCommitCallbacks()
        await voiceController.retryPendingRecording(
            onRawReady: callbacks.onRawReady,
            onPolished: callbacks.onPolished
        )
    }
    @MainActor private func switchEngineAndRetryVoiceDictation() async {
        configureVoiceHandlers()
        let callbacks = makeVoiceCommitCallbacks()
        await voiceController.switchEngineAndRetryPending(
            onRawReady: callbacks.onRawReady,
            onPolished: callbacks.onPolished
        )
    }
    private func voiceErrorDisplayMessage(_ raw: String) -> String {
        if voiceController.lastPermissionErrorIsMic {
            return hub.t("voicePermissionRequired")
        }
        if voiceController.lastPermissionErrorIsSpeech {
            return hub.t("voiceSpeechPermissionRequired")
        }
        if let kind = voiceController.lastErrorKind {
            return hub.t(kind.i18nKey)
        }
        return hub.t("voiceErrGeneric")
    }
    private func openVoiceSystemSettings() {
        platformOpenVoicePrivacySettings()
    }
}

private enum ComposerSheetRoute: Identifiable {
    case attachmentPreview(PendingAttachment)
    case wakeup

    var id: String {
        switch self {
        case let .attachmentPreview(att): return "attachment:\(att.id)"
        case .wakeup: return "wakeup"
        }
    }

    var sheetWidth: CGFloat {
        switch self {
        case .attachmentPreview: return 680
        case .wakeup: return 500
        }
    }

    var sheetHeight: CGFloat { 560 }
}

private struct ComposerSheetContent: View {
    let route: ComposerSheetRoute
    let botId: String
    let wakeupTargetKind: String
    let wakeupTargetId: String?
    let inputText: String
    let pendingAttachments: [PendingAttachment]
    let onRevertAttachment: (PendingAttachment) -> Void
    let onRemoveAttachment: (String) -> Void
    let onWakeupScheduled: () -> Void

    var body: some View {
        switch route {
        case let .attachmentPreview(att):
            let liveAtt = pendingAttachments.first(where: { $0.id == att.id }) ?? att
            TextAttachmentPreviewSheet(
                mode: .staged(
                    liveAtt,
                    currentDraftLength: inputText.count,
                    onRevert: { onRevertAttachment(liveAtt) },
                    onRemove: { onRemoveAttachment(liveAtt.id) }
                )
            )
        case .wakeup:
            WakeupSheetView(
                targetKind: wakeupTargetKind,
                targetId: wakeupTargetId ?? botId,
                currentBotId: botId,
                initialPrompt: inputText.trimmingCharacters(in: .whitespacesAndNewlines),
                onScheduled: onWakeupScheduled
            )
        }
    }
}

private struct ComposerInteractionModifier: ViewModifier {
    let sendFeedbackSeq: Int
    let stopFeedbackSeq: Int
    let voiceFeedbackSeq: Int
    @Binding var commandModifierHeld: Bool
    let selectedImageAttachmentId: String?
    let validImageAttachmentIds: [String]
    let hasModalOverlay: () -> Bool
    let onCopySelectedImage: (String) -> Void
    let onCutSelectedImage: (String) -> Void
    let onClearSelectedImage: () -> Void
    let onEscape: () -> KeyPress.Result

    func body(content: Content) -> some View {
        content
            .onKeyPress(.escape) { onEscape() }
            .sensoryFeedback(.impact(weight: .light), trigger: sendFeedbackSeq)
            .sensoryFeedback(.impact(weight: .medium), trigger: stopFeedbackSeq)
            .sensoryFeedback(.impact(weight: .medium), trigger: voiceFeedbackSeq)
            .hubTrackCommandModifier($commandModifierHeld)
            .hubComposerImageShortcuts(
                selectedAttachmentId: selectedImageAttachmentId,
                validImageAttachmentIds: validImageAttachmentIds,
                hasModalOverlay: hasModalOverlay,
                onCopy: onCopySelectedImage,
                onCut: onCutSelectedImage,
                onClearSelection: onClearSelectedImage
            )
    }
}

private struct ComposerLifecycleModifier: ViewModifier {
    @Environment(HubStore.self) private var hub
    let resolvedDraftKey: String
    let input: String
    let composerEmptyForPrediction: Bool?
    let replyTo: MessageReplyTo?
    let activePendingForward: PendingForward?
    let openSettingsTrigger: Int
    let pendingDropSeq: Int?
    let showStop: Bool
    let onHydrateDraft: @MainActor () -> Void
    let onInputChanged: (String) -> Void
    let onComposerEmptyChanged: (Bool) -> Void
    let onExternalDraftChanged: () -> Void
    let onFocusRequested: () -> Void
    let onOpenSettingsTriggered: () -> Void
    let onPendingChatInsertChanged: (Int?) -> Void
    let onPendingDropChanged: () -> Void
    let onShowStopChanged: (Bool, Bool) -> Void
    let onDisappearCleanup: () -> Void

    func body(content: Content) -> some View {
        content
            .task(id: resolvedDraftKey) {
                onHydrateDraft()
            }
            .onChange(of: input) { _, next in
                onInputChanged(next)
            }
            .onChange(of: composerEmptyForPrediction, initial: true) { _, next in
                if let next { onComposerEmptyChanged(next) }
            }
            .onChange(of: hub.draftChannel(resolvedDraftKey).externalRevision) { _, _ in
                onExternalDraftChanged()
            }
            .onChange(of: replyTo) { _, next in
                if next != nil { onFocusRequested() }
            }
            .onChange(of: activePendingForward) { _, next in
                if next != nil { onFocusRequested() }
            }
            .onChange(of: openSettingsTrigger) { _, n in
                if n > 0 { onOpenSettingsTriggered() }
            }
            .onChange(of: hub.pendingChatInsert?.seq, initial: true) { _, seq in
                onPendingChatInsertChanged(seq)
            }
            .onChange(of: pendingDropSeq) { _, _ in
                onPendingDropChanged()
            }
            .onChange(of: showStop) { wasStop, isNowStop in
                onShowStopChanged(wasStop, isNowStop)
            }
            .onDisappear {
                onDisappearCleanup()
            }
    }
}

private enum ComposerAutocompleteMode {
    case slash([SlashCommandItem])
    case mention(Range<String.Index>, [MentionCandidate])
}

private struct ComposerAutocompleteOverlay: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    let mode: ComposerAutocompleteMode
    let onSelectCommand: (SlashCommandItem) -> Void
    let onSelectMention: (MentionCandidate, Range<String.Index>) -> Void

    var body: some View {
        ScrollView {
            LazyVStack(spacing: 2) {
                switch mode {
                case let .slash(commands):
                    ForEach(commands) { cmd in
                        ComposerSlashCommandRow(
                            cmd: cmd,
                            sourceLabel: sourceLabel(cmd.source),
                            onSelect: { onSelectCommand(cmd) }
                        )
                    }
                case let .mention(range, visibleMentions):
                    let collabMentions = visibleMentions.filter { $0.kind != "file" }
                    let fileMentions = visibleMentions.filter { $0.kind == "file" }
                    if !collabMentions.isEmpty {
                        Text(hub.t("mentionGroupCollab"))
                            .font(AppFont.font(.caption, weight: .semibold))
                            .foregroundStyle(p.mute)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .padding(.horizontal, 12)
                            .padding(.top, 6)
                            .padding(.bottom, 2)
                        ForEach(collabMentions) { item in
                            ComposerMentionRow(
                                title: "@\(item.value)",
                                description: item.description,
                                rawValue: item.value,
                                badge: "\(mentionLabel(item.kind)) · \(hub.t("mentionActionCollab"))",
                                onSelect: { onSelectMention(item, range) }
                            )
                        }
                    }
                    if !fileMentions.isEmpty {
                        if !collabMentions.isEmpty {
                            Divider().padding(.horizontal, 10).padding(.vertical, 4)
                        }
                        Text(hub.t("mentionGroupFiles"))
                            .font(AppFont.font(.caption, weight: .semibold))
                            .foregroundStyle(p.mute)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .padding(.horizontal, 12)
                            .padding(.top, 4)
                            .padding(.bottom, 2)
                        ForEach(fileMentions) { item in
                            ComposerMentionRow(
                                title: item.value,
                                description: item.description,
                                rawValue: item.value,
                                badge: hub.t("mentionActionFile"),
                                onSelect: { onSelectMention(item, range) }
                            )
                        }
                    }
                }
            }
            .padding(6)
        }
        .frame(maxHeight: 220)
        .background(
            RoundedRectangle(cornerRadius: 16, style: .continuous)
                .fill(p.card)
                .shadow(color: .black.opacity(0.12), radius: 12, y: 4)
        )
        .overlay(
            RoundedRectangle(cornerRadius: 16, style: .continuous)
                .stroke(p.s2, lineWidth: 1)
        )
    }

    private func sourceLabel(_ source: String?) -> String {
        switch source {
        case "hub": return hub.t("cmdSourceHub")
        case "skill": return hub.t("cmdSourceSkill")
        case "workflow": return hub.t("cmdSourceWorkflow")
        default: return hub.t("cmdSourceHarness")
        }
    }

    private func mentionLabel(_ kind: String) -> String {
        switch kind {
        case "bot": return hub.t("mentionBot")
        case "agent": return hub.t("mentionAgent")
        default: return hub.t("mentionFile")
        }
    }
}

private struct ComposerSlashCommandRow: View {
    @Environment(\.palette) private var p

    let cmd: SlashCommandItem
    let sourceLabel: String
    let onSelect: () -> Void

    var body: some View {
        Button(action: onSelect) {
            HStack(spacing: 10) {
                VStack(alignment: .leading, spacing: 2) {
                    Text("/\(cmd.name)" + ((cmd.argumentHint ?? "").isEmpty ? "" : " \(cmd.argumentHint!)"))
                        .font(AppFont.font(.body, weight: .medium, design: .monospaced))
                        .foregroundStyle(p.text)
                    if let d = cmd.description, !d.isEmpty {
                        Text(d)
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                            .lineLimit(1)
                    }
                }
                Spacer()
                Text(sourceLabel)
                    .font(AppFont.font(.caption, weight: .semibold))
                    .foregroundStyle(p.text2)
                    .fixedSize()
                    .padding(.horizontal, 8)
                    .padding(.vertical, 3)
                    .background(p.s1, in: Capsule())
            }
            .padding(.horizontal, 12)
            .padding(.vertical, 6)
            .frame(maxWidth: .infinity, minHeight: platformMinHitTarget, alignment: .leading)
            .contentShape(Rectangle())
        }
        .buttonStyle(HubListRowButtonStyle(cornerRadius: 10))
    }
}

private struct ComposerMentionRow: View {
    @Environment(\.palette) private var p

    let title: String
    let description: String?
    let rawValue: String
    let badge: String
    let onSelect: () -> Void

    var body: some View {
        Button(action: onSelect) {
            HStack(spacing: 10) {
                VStack(alignment: .leading, spacing: 2) {
                    Text(title)
                        .font(AppFont.font(.body, weight: .medium, design: .monospaced))
                        .foregroundStyle(p.text)
                        .lineLimit(1)
                    if let d = description, !d.isEmpty, d != rawValue {
                        Text(d)
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                            .lineLimit(1)
                    }
                }
                Spacer()
                Text(badge)
                    .font(AppFont.font(.caption, weight: .semibold))
                    .foregroundStyle(p.text2)
                    .fixedSize()
                    .padding(.horizontal, 8)
                    .padding(.vertical, 3)
                    .background(p.s1, in: Capsule())
            }
            .padding(.horizontal, 12)
            .padding(.vertical, 6)
            .frame(maxWidth: .infinity, minHeight: platformMinHitTarget, alignment: .leading)
            .contentShape(Rectangle())
        }
        .buttonStyle(HubListRowButtonStyle(cornerRadius: 10))
    }
}

private struct ComposerPendingAttachmentsBar: View {
    let attachments: [PendingAttachment]
    let selectedImageId: String?
    let onSelectImage: (String) -> Void
    let onOpenImageGallery: (String) -> Void
    let onCopyImage: (PendingAttachment) -> Void
    let onCutImage: (PendingAttachment, Int) -> Void
    let onMakeImageDragProvider: (PendingAttachment) -> NSItemProvider
    let onPreviewTextAttachment: (PendingAttachment) -> Void
    let onRetryUpload: (String) -> Void
    let onRemoveAttachment: (String, Int) -> Void

    var body: some View {
        let imageIds = attachments.filter(\.isImage).map(\.id)
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 8) {
                ForEach(attachments) { att in
                    let imgIdx = att.isImage ? ((imageIds.firstIndex(of: att.id) ?? -1) + 1) : 0
                    ComposerPendingAttachmentChip(
                        att: att,
                        imgIdx: imgIdx,
                        isSelected: att.isImage && selectedImageId == att.id,
                        onSelectImage: { onSelectImage(att.id) },
                        onOpenImageGallery: { onOpenImageGallery(att.id) },
                        onCopyImage: { onCopyImage(att) },
                        onCutImage: { onCutImage(att, imgIdx) },
                        onMakeImageDragProvider: { onMakeImageDragProvider(att) },
                        onPreviewTextAttachment: { onPreviewTextAttachment(att) },
                        onRetryUpload: { onRetryUpload(att.id) },
                        onRemove: { onRemoveAttachment(att.id, imgIdx) }
                    )
                }
            }
        }
    }
}

private struct ComposerPendingAttachmentChip: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    let att: PendingAttachment
    let imgIdx: Int
    let isSelected: Bool
    let onSelectImage: () -> Void
    let onOpenImageGallery: () -> Void
    let onCopyImage: () -> Void
    let onCutImage: () -> Void
    let onMakeImageDragProvider: () -> NSItemProvider
    let onPreviewTextAttachment: () -> Void
    let onRetryUpload: () -> Void
    let onRemove: () -> Void

    var body: some View {
        let borderColor: Color = att.error != nil ? p.danger : (isSelected ? p.accent : p.s2)
        let borderWidth: CGFloat = isSelected ? 2 : 1
        ZStack(alignment: .topTrailing) {
            Group {
                if att.isImage {
                    ComposerPendingImageChip(
                        att: att,
                        imgIdx: imgIdx,
                        isSelected: isSelected,
                        onSelect: onSelectImage,
                        onOpenGallery: onOpenImageGallery,
                        onCopy: onCopyImage,
                        onCut: onCutImage,
                        onMakeDragProvider: onMakeImageDragProvider,
                        onRetryUpload: onRetryUpload
                    )
                } else {
                    ComposerPendingFileChip(
                        att: att,
                        onPreview: onPreviewTextAttachment,
                        onRetryUpload: onRetryUpload
                    )
                }
            }
            .overlay(
                RoundedRectangle(cornerRadius: 12, style: .continuous)
                    .stroke(borderColor, lineWidth: borderWidth)
            )
            Button(action: onRemove) {
                Image(systemName: "xmark.circle.fill")
                    .font(AppFont.font(.cardTitle))
                    .foregroundStyle(p.text, p.card)
                    .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)
                    .contentShape(Circle())
            }
            .buttonStyle(.plain)
            .padding(platformIsTouch ? -10 : -4)
            .offset(x: 6, y: -6)
            .accessibilityLabel(hub.t("removeBtn"))
            .help(hub.t("removeBtn"))
        }
        .padding(.top, 10)
        .padding(.trailing, 10)
    }
}

private struct ComposerImageDragModifier: ViewModifier {
    let enabled: Bool
    let makeProvider: () -> NSItemProvider

    func body(content: Content) -> some View {
        if enabled {
            content.onDrag { makeProvider() }
        } else {
            content
        }
    }
}

private struct ComposerPendingImageChip: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    let att: PendingAttachment
    let imgIdx: Int
    let isSelected: Bool
    let onSelect: () -> Void
    let onOpenGallery: () -> Void
    let onCopy: () -> Void
    let onCut: () -> Void
    let onMakeDragProvider: () -> NSItemProvider
    let onRetryUpload: () -> Void

    private var hasOriginalImageSource: Bool {
        (att.uploadData?.isEmpty == false)
            || (att.imageData?.isEmpty == false)
            || !(att.media?.url.isEmpty ?? true)
    }

    var body: some View {
        ZStack(alignment: .bottomLeading) {
            Button {
                if platformIsTouch || isSelected {
                    onOpenGallery()
                } else {
                    onSelect()
                }
            } label: {
                Group {
                    if let img = att.previewImage {
                        Image(platform: img).resizable().scaledToFill()
                    } else {
                        p.s1
                    }
                }
                .frame(width: 52, height: 52)
                .clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
            }
            .buttonStyle(.plain)
            .disabled(att.previewImage == nil && !hasOriginalImageSource)
            .accessibilityLabel(att.name)
            .accessibilityHint(hub.t("imgPreviewTitle"))
            .accessibilityAddTraits(isSelected ? [.isSelected] : [])
            .help(hub.t("imgPreviewTitle"))
            .overlay {
                if att.uploading {
                    ZStack {
                        Color.black.opacity(0.45)
                        if let pct = att.progress, pct > 0, pct < 100 {
                            Text("\(Int(pct))%")
                                .font(AppFont.font(.caption, weight: .semibold))
                                .foregroundStyle(Color.white)
                                .padding(.horizontal, 4)
                                .padding(.vertical, 2)
                                .background(Color.black.opacity(0.64), in: RoundedRectangle(cornerRadius: 5, style: .continuous))
                        } else {
                            ProgressView()
                                .controlSize(platformInlineProgressControlSize)
                                .tint(.white)
                        }
                    }
                    .clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
                    .allowsHitTesting(false)
                } else if att.error != nil, att.uploadData != nil {
                    Button(action: onRetryUpload) {
                        Image(systemName: "arrow.clockwise.circle.fill")
                            .font(AppFont.font(.cardTitle))
                            .foregroundStyle(p.danger, p.card)
                            .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)
                            .contentShape(Circle())
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel(hub.t("retryUpload"))
                    .help(hub.t("retryUpload"))
                } else if att.error != nil {
                    Image(systemName: "exclamationmark.triangle.fill")
                        .font(AppFont.font(.secondary))
                        .foregroundStyle(p.danger)
                        .accessibilityHidden(true)
                        .allowsHitTesting(false)
                }
            }
            if imgIdx > 0 {
                Text("#\(imgIdx)")
                    .font(AppFont.font(.caption, weight: .semibold))
                    .foregroundStyle(Color.white)
                    .padding(.horizontal, 4)
                    .padding(.vertical, 1)
                    .background(Color.black.opacity(0.64), in: RoundedRectangle(cornerRadius: 5, style: .continuous))
                    .padding(3)
                    .allowsHitTesting(false)
            }
        }
        .contentShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
        .contextMenu {
            Button {
                onCopy()
            } label: {
                Label(hub.t("imgPreviewCopy"), systemImage: "doc.on.doc")
            }
            .disabled(!hasOriginalImageSource)
            Button {
                onCut()
            } label: {
                Label(hub.t("composerCutImage"), systemImage: "scissors")
            }
            .disabled(!hasOriginalImageSource)
        }
        .modifier(ComposerImageDragModifier(enabled: hasOriginalImageSource, makeProvider: onMakeDragProvider))
    }
}

private struct ComposerPendingFileChip: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @ScaledMetric(relativeTo: .subheadline) private var fileChipMaxWidth: CGFloat = 180

    let att: PendingAttachment
    let onPreview: () -> Void
    let onRetryUpload: () -> Void

    var body: some View {
        let isPreviewableText = att.isPreviewableTextAttachment && (att.pastedText != nil || att.uploadData != nil)
        let chipMeta = compactAttachmentMeta(for: att)
        let docIcon = att.error != nil ? "exclamationmark.triangle.fill" : (att.isMarkdownAttachment ? "doc.richtext" : (isPreviewableText ? "doc.text" : "doc"))
        HStack(spacing: 6) {
            if isPreviewableText {
                Button(action: onPreview) {
                    HStack(spacing: 6) {
                        Image(systemName: docIcon)
                            .font(AppFont.font(.secondary))
                            .foregroundStyle(att.error != nil ? p.danger : p.text2)
                            .accessibilityHidden(true)
                        VStack(alignment: .leading, spacing: 1) {
                            Text(att.name)
                                .font(AppFont.font(.secondary, weight: .medium))
                                .foregroundStyle(p.text)
                                .lineLimit(1)
                                .truncationMode(.middle)
                            if let chipMeta {
                                Text(chipMeta)
                                    .font(AppFont.font(.caption))
                                    .foregroundStyle(p.mute)
                                    .lineLimit(1)
                            }
                        }
                    }
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel(att.name)
                .accessibilityValue(att.error ?? (chipMeta ?? ""))
                .accessibilityHint(hub.t("attachmentPreview"))
                .help(hub.t("attachmentPreview"))
            } else {
                Image(systemName: docIcon)
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(att.error != nil ? p.danger : p.text2)
                    .accessibilityHidden(true)
                Text(att.name)
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.text)
                    .lineLimit(1)
            }
            if att.uploading {
                if let pct = att.progress, pct > 0, pct < 100 {
                    Text("\(Int(pct))%")
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.text2)
                        .monospacedDigit()
                } else {
                    ProgressView().controlSize(platformInlineProgressControlSize)
                }
            } else if att.error != nil, att.uploadData != nil {
                Button(action: onRetryUpload) {
                    Image(systemName: "arrow.clockwise")
                        .font(AppFont.font(.secondary, weight: .semibold))
                        .foregroundStyle(p.danger)
                        .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)
                        .contentShape(Circle())
                }
                .buttonStyle(.plain)
                .padding(platformIsTouch ? -10 : -4)
                .accessibilityLabel(hub.t("retryUpload"))
                .help(hub.t("retryUpload"))
            }
        }
        .padding(.horizontal, 10)
        .padding(.vertical, 6)
        .frame(minHeight: platformMinHitTarget)
        .frame(maxWidth: min(fileChipMaxWidth + 40, 260))
        .background(p.card, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
    }

    private func compactAttachmentMeta(for att: PendingAttachment) -> String? {
        let badge = att.isMarkdownAttachment ? PastedTextFormat.markdown.badgeLabel : (att.pastedText != nil ? PastedTextFormat.plainText.badgeLabel : nil)
        if let chars = att.charCount, chars > 0 {
            let compactChars = PastedTextAttachmentPolicy.formatCompactCharCount(chars)
            return badge.map { "\($0) · \(compactChars)" } ?? compactChars
        }
        if let bytes = att.uploadData?.count, bytes > 0 {
            let size = fastFormatByteCount(Int64(bytes))
            return badge.map { "\($0) · \(size)" } ?? size
        }
        return badge
    }
}

private struct ComposerReferencePreviewSlot: View {
    let pendingForward: PendingForward?
    let replyTo: MessageReplyTo?
    let botName: String
    let accentColor: Color
    let onCancelForward: () -> Void
    let onCancelReply: () -> Void

    var body: some View {
        if let fwd = pendingForward {
            ComposerForwardPreviewBar(
                forward: fwd,
                accentColor: accentColor,
                onCancel: onCancelForward
            )
            .transition(.opacity)
        } else if let reply = replyTo {
            ComposerReplyPreviewBar(
                reply: reply,
                botName: botName,
                accentColor: accentColor,
                onCancel: onCancelReply
            )
            .transition(.opacity)
        }
    }
}

private struct ComposerBgModelHintBanner: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact

    let onDismiss: () -> Void

    var body: some View {
        HStack(alignment: .center, spacing: 8) {
            Text(hub.t("composerPredictionComposerHint"))
                .font(AppFont.font(.caption))
                .foregroundStyle(p.text2)
                .lineLimit(2)
                .fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 4)
            Button(hub.t("bgModelOpenModelsSettings")) {
                router.modelsSubTab = .routing
                router.openSettingsTab(.models, compact: compact)
            }
            .buttonStyle(.bordered)
            .controlSize(platformControlSize)
            .accessibilityIdentifier("chat.composer.bgModelHintOpen")
            Button(action: onDismiss) {
                Image(systemName: "xmark")
                    .font(AppFont.font(.caption, weight: .semibold))
                    .foregroundStyle(p.mute)
                    .hubTouchTarget()
            }
            .buttonStyle(.plain)
            .accessibilityLabel(hub.t("composerPredictionHintDismiss"))
            .help(hub.t("composerPredictionHintDismiss"))
            .accessibilityIdentifier("chat.composer.bgModelHintDismiss")
        }
        .padding(.horizontal, 12)
        .padding(.vertical, 6)
        .background(p.s1, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
        .overlay(RoundedRectangle(cornerRadius: 12, style: .continuous).stroke(p.s2, lineWidth: 1))
        .accessibilityIdentifier("chat.composer.bgModelHint")
    }
}

private struct ComposerInputCardView: View {
    @Environment(HubStore.self) private var hub

    let botId: String
    let isBusy: Bool
    let inDesktopSidebar: Bool
    let pal: BotPalette
    let placeholder: String
    let focusRequestSeq: Int
    let ghostPrediction: String
    let runtimeOverride: ChatRuntimeOverride?
    let currentBot: BotStatus?
    let effectiveHarness: String
    let effectiveRawModel: String
    let compactModelDisplay: (label: String, thinkingLevel: String?)
    let ringFillState: ContextFillState?
    let allowRotate: Bool
    let hasContent: Bool
    let hasUploading: Bool
    let sending: Bool
    let showStop: Bool
    let stopGuardActive: Bool
    let showResume: Bool
    let isSlashDraft: Bool
    let isImmediateSlashDraft: Bool
    let effectiveRunningMode: String
    let effectiveSupportsSteer: Bool
    let voiceController: VoiceInputController

    @Binding var input: String
    @Binding var pendingCursorOffset: Int?
    @Binding var sendErr: String
    @Binding var showChatSettings: Bool
    @Binding var composerDropTargeted: Bool

    let onCustomCompact: (() async throws -> Void)?
    let onCustomUpdateRuntime: (([String: Any]) async throws -> Void)?
    let onAcceptGhostPrediction: () -> Void
    let onDismissGhostPrediction: () -> Void
    let canSubmit: () -> Bool
    let onTextSubmit: (Bool) -> Void
    let onPasteAttachments: ([URL], [HubPasteboardImageInput], Int?) -> Void
    let onPasteText: (String) -> Bool
    let onMarkedTextChange: (Bool) -> Void
    let onTextInputFocused: () -> Void
    let isUnfocusedLongPressEnabled: () -> Bool
    let onUnfocusedLongPressStart: () -> Void
    let onUnfocusedLongPressDrag: (CGFloat) -> Void
    let onUnfocusedLongPressEnd: (CGFloat, Bool) -> Void
    let onPickPhotos: @MainActor (HubPickerAnchor) -> Void
    let onTakePhoto: @MainActor (HubPickerAnchor) -> Void
    let onPickFiles: @MainActor (HubPickerAnchor) -> Void
    let onPasteClipboard: @MainActor () -> Void
    let onScheduleWakeup: @MainActor () -> Void
    let onRecentPhotosStarted: @MainActor ([HubPickedPhotoPlaceholder]) -> Void
    let onRecentPhotoReady: @MainActor (String, HubPickedPhoto, PlatformImage?) -> Void
    let onRecentPhotoFailed: @MainActor (String, String) -> Void
    let onVoicePressStart: () -> Void
    let onVoicePromoteToHold: () -> Void
    let onVoiceTapLocked: () -> Void
    let onVoiceTapStop: () -> Void
    let onVoiceHoldEnd: (Bool) -> Void
    let onInterrupt: () -> Void
    let onResumeQueue: () -> Void
    let onSubmit: (String?) -> Void
    let onImportFileURLs: ([URL]) -> Void

    var body: some View {
        VStack(spacing: 4) {
            HubComposerTextView(
                text: $input,
                placeholder: placeholder,
                focusTrigger: focusRequestSeq,
                pendingCursorOffset: $pendingCursorOffset,
                ghostPrediction: ghostPrediction,
                ghostAcceptLabel: hub.t("composerPredictionAccept"),
                ghostDismissLabel: hub.t("composerPredictionDismiss"),
                onAcceptGhostPrediction: ghostPrediction.isEmpty ? nil : onAcceptGhostPrediction,
                onDismissGhostPrediction: ghostPrediction.isEmpty ? nil : onDismissGhostPrediction,
                canSubmit: canSubmit,
                onSubmit: onTextSubmit,
                onPasteAttachments: onPasteAttachments,
                onPasteText: onPasteText,
                onMarkedTextChange: onMarkedTextChange,
                onFocusChange: { focused in
                    if focused { onTextInputFocused() }
                },
                isUnfocusedLongPressEnabled: isUnfocusedLongPressEnabled,
                onUnfocusedLongPressStart: onUnfocusedLongPressStart,
                onUnfocusedLongPressDrag: onUnfocusedLongPressDrag,
                onUnfocusedLongPressEnd: onUnfocusedLongPressEnd
            )
            .frame(maxWidth: .infinity, alignment: .leading)
            .contentShape(Rectangle())

            ComposerActionToolbar(
                botId: botId,
                isBusy: isBusy,
                inDesktopSidebar: inDesktopSidebar,
                pal: pal,
                runtimeOverride: runtimeOverride,
                currentBot: currentBot,
                effectiveHarness: effectiveHarness,
                effectiveRawModel: effectiveRawModel,
                compactModelDisplay: compactModelDisplay,
                ringFillState: ringFillState,
                allowRotate: allowRotate,
                hasContent: hasContent,
                hasUploading: hasUploading,
                sending: sending,
                showStop: showStop,
                stopGuardActive: stopGuardActive,
                showResume: showResume,
                isSlashDraft: isSlashDraft,
                isImmediateSlashDraft: isImmediateSlashDraft,
                effectiveRunningMode: effectiveRunningMode,
                effectiveSupportsSteer: effectiveSupportsSteer,
                voiceController: voiceController,
                sendErr: $sendErr,
                showChatSettings: $showChatSettings,
                onCustomCompact: onCustomCompact,
                onCustomUpdateRuntime: onCustomUpdateRuntime,
                onPickPhotos: onPickPhotos,
                onTakePhoto: onTakePhoto,
                onPickFiles: onPickFiles,
                onPasteClipboard: onPasteClipboard,
                onScheduleWakeup: onScheduleWakeup,
                onRecentPhotosStarted: onRecentPhotosStarted,
                onRecentPhotoReady: onRecentPhotoReady,
                onRecentPhotoFailed: onRecentPhotoFailed,
                onVoicePressStart: onVoicePressStart,
                onVoicePromoteToHold: onVoicePromoteToHold,
                onVoiceTapLocked: onVoiceTapLocked,
                onVoiceTapStop: onVoiceTapStop,
                onVoiceHoldEnd: onVoiceHoldEnd,
                onInterrupt: onInterrupt,
                onResumeQueue: onResumeQueue,
                onSubmit: onSubmit
            )
        }
        .composerCardSurface(onCard: inDesktopSidebar)
        .hubDropAttachments(isTargeted: $composerDropTargeted, onDrop: onImportFileURLs)
        .overlay {
            ComposerDropTargetOverlay(isTargeted: composerDropTargeted, accentColor: pal.ink)
        }
    }
}

private struct ComposerDropTargetOverlay: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    let isTargeted: Bool
    let accentColor: Color

    var body: some View {
        if isTargeted {
            ZStack {
                RoundedRectangle(cornerRadius: 24, style: .continuous).fill(p.card.opacity(0.94))
                RoundedRectangle(cornerRadius: 24, style: .continuous).stroke(accentColor, lineWidth: 1.5)
                Text(hub.t("dropFilesHint"))
                    .font(AppFont.font(.body, weight: .medium))
                    .foregroundStyle(accentColor)
            }
            .padding(2)
            .allowsHitTesting(false)
        }
    }
}

private struct ComposerActionToolbar: View {
    @Environment(HubStore.self) private var hub

    let botId: String
    let isBusy: Bool
    let inDesktopSidebar: Bool
    let pal: BotPalette
    let runtimeOverride: ChatRuntimeOverride?
    let currentBot: BotStatus?
    let effectiveHarness: String
    let effectiveRawModel: String
    let compactModelDisplay: (label: String, thinkingLevel: String?)
    let ringFillState: ContextFillState?
    let allowRotate: Bool
    let hasContent: Bool
    let hasUploading: Bool
    let sending: Bool
    let showStop: Bool
    let stopGuardActive: Bool
    let showResume: Bool
    let isSlashDraft: Bool
    let isImmediateSlashDraft: Bool
    let effectiveRunningMode: String
    let effectiveSupportsSteer: Bool
    let voiceController: VoiceInputController

    @Binding var sendErr: String
    @Binding var showChatSettings: Bool

    let onCustomCompact: (() async throws -> Void)?
    let onCustomUpdateRuntime: (([String: Any]) async throws -> Void)?
    let onPickPhotos: @MainActor (HubPickerAnchor) -> Void
    let onTakePhoto: @MainActor (HubPickerAnchor) -> Void
    let onPickFiles: @MainActor (HubPickerAnchor) -> Void
    let onPasteClipboard: @MainActor () -> Void
    let onScheduleWakeup: @MainActor () -> Void
    let onRecentPhotosStarted: @MainActor ([HubPickedPhotoPlaceholder]) -> Void
    let onRecentPhotoReady: @MainActor (String, HubPickedPhoto, PlatformImage?) -> Void
    let onRecentPhotoFailed: @MainActor (String, String) -> Void
    let onVoicePressStart: () -> Void
    let onVoicePromoteToHold: () -> Void
    let onVoiceTapLocked: () -> Void
    let onVoiceTapStop: () -> Void
    let onVoiceHoldEnd: (Bool) -> Void
    let onInterrupt: () -> Void
    let onResumeQueue: () -> Void
    let onSubmit: (String?) -> Void

    var body: some View {
        HStack(alignment: .center, spacing: 6) {
            HubAttachmentMenuButton(
                inDesktopSidebar: inDesktopSidebar,
                accentColor: pal.accent,
                accentTextColor: pal.text,
                attachLabel: hub.t("composerMoreActions"),
                helpLabel: hub.t("composerMoreActions"),
                photosCardLabel: hub.t("attachPhotosCard"),
                cameraCardLabel: hub.t("attachCameraCard"),
                fileShortLabel: hub.t("fileAltFallback"),
                chooseFileLabel: hub.t("chooseFile"),
                chooseFileDesc: hub.t("chooseFileDesc"),
                pasteClipboardLabel: hub.t("pasteClipboard"),
                pasteClipboardDesc: hub.t("pasteClipboardDesc"),
                wakeupShortLabel: hub.t("wakeupConfirm"),
                wakeupLabel: hub.t("wakeupMenuLabel"),
                wakeupDesc: hub.t("wakeupMenuDesc"),
                onPickPhotos: onPickPhotos,
                onTakePhoto: onTakePhoto,
                onPickFiles: onPickFiles,
                onPasteClipboard: onPasteClipboard,
                onScheduleWakeup: onScheduleWakeup,
                onRecentPhotosStarted: onRecentPhotosStarted,
                onRecentPhotoReady: onRecentPhotoReady,
                onRecentPhotoFailed: onRecentPhotoFailed
            )
            Spacer(minLength: 6)
            if hub.resolvedUIMode.chatFlag("contextCache"), let fill = ringFillState {
                ContextRingButton(
                    fill: fill,
                    session: runtimeOverride == nil ? currentBot?.session : nil,
                    botId: botId,
                    inSidebar: inDesktopSidebar,
                    isBusyOverride: runtimeOverride != nil ? isBusy : nil,
                    onCustomCompact: onCustomCompact,
                    allowRotate: runtimeOverride == nil && allowRotate
                )
            }
            ComposerModelTriggerButton(
                botId: botId,
                inDesktopSidebar: inDesktopSidebar,
                runtimeOverride: runtimeOverride,
                currentBot: currentBot,
                effectiveHarness: effectiveHarness,
                effectiveRawModel: effectiveRawModel,
                compactModelDisplay: compactModelDisplay,
                sendErr: $sendErr,
                showChatSettings: $showChatSettings,
                onCustomUpdateRuntime: onCustomUpdateRuntime
            )
            ComposerVoiceButton(
                voiceController: voiceController,
                accent: pal.accent,
                onPressStart: onVoicePressStart,
                onPromoteToHold: onVoicePromoteToHold,
                onTapLocked: onVoiceTapLocked,
                onTapStop: onVoiceTapStop,
                onHoldEnd: onVoiceHoldEnd
            )
            ComposerSendActionButton(
                isBusy: isBusy,
                hasContent: hasContent,
                hasUploading: hasUploading,
                sending: sending,
                showStop: showStop,
                stopGuardActive: stopGuardActive,
                showResume: showResume,
                isSlashDraft: isSlashDraft,
                isImmediateSlashDraft: isImmediateSlashDraft,
                effectiveRunningMode: effectiveRunningMode,
                effectiveSupportsSteer: effectiveSupportsSteer,
                accent: pal.accent,
                onInterrupt: onInterrupt,
                onResumeQueue: onResumeQueue,
                onSubmit: onSubmit
            )
        }
        .dynamicTypeSize(...DynamicTypeSize.xxLarge)
        .padding(.horizontal, 10)
        .padding(.bottom, 8)
    }
}

private struct ComposerModelTriggerButton: View {
    private struct ModelLoadTaskKey: Equatable {
        let harness: String
        let rawModel: String
    }

    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact

    let botId: String
    let inDesktopSidebar: Bool
    let runtimeOverride: ChatRuntimeOverride?
    let currentBot: BotStatus?
    let effectiveHarness: String
    let effectiveRawModel: String
    let compactModelDisplay: (label: String, thinkingLevel: String?)
    @Binding var sendErr: String
    @Binding var showChatSettings: Bool
    let onCustomUpdateRuntime: (([String: Any]) async throws -> Void)?

    var body: some View {
        let botPerm: String = {
            if let ov = runtimeOverride {
                return hub.clampPermissionMode(ov.permissionMode, harnessId: effectiveHarness)
            }
            return hub.resolveEffectiveBotPermissionMode(currentBot, harnessId: effectiveHarness)
        }()
        let activeThinkingLabel = resolveComposerThinkingLabel(
            compactThinkingLevel: compactModelDisplay.thinkingLevel,
            modelOptions: currentBot?.modelOptions,
            descriptors: hub.harnessInfo(effectiveHarness)?.modelOptions,
            translate: { hub.t($0) }
        )
        let fullModelLabel = compactModelDisplay.label
        let shortModelLabel = formatCompactModelLabelWithLogo(fullModelLabel, harnessId: effectiveHarness)
        let hasShortModelLabel = shortModelLabel != fullModelLabel
        let preferShortModelLabel = hasShortModelLabel && (compact || inDesktopSidebar)
        let primaryModelLabel = preferShortModelLabel ? shortModelLabel : fullModelLabel
        let compactNoThinkingLabel = hasShortModelLabel ? shortModelLabel : fullModelLabel
        let modelHelpText = [fullModelLabel, activeThinkingLabel].compactMap { $0 }.joined(separator: " · ")
        let defaultPerm = hub.resolveGlobalPermissionMode(
            harnessId: effectiveHarness,
            fallbackMode: runtimeOverride?.permissionMode ?? currentBot?.permissionMode
        )
        let isPermModeInherited = runtimeOverride == nil && currentBot != nil && hub.resolveExplicitBotPermissionMode(currentBot).isEmpty
        let showNonDefaultPerm = botPerm == "plan" || (!isPermModeInherited && botPerm != defaultPerm) || (botPerm == "ask" && defaultPerm != "ask")

        Button {
            showChatSettings = true
        } label: {
            ViewThatFits(in: .horizontal) {
                ComposerModelTriggerLabelRow(
                    effectiveHarness: effectiveHarness,
                    modelLabel: primaryModelLabel,
                    thinkingLabel: activeThinkingLabel,
                    botPerm: botPerm,
                    showNonDefaultPerm: showNonDefaultPerm
                )
                if !preferShortModelLabel && hasShortModelLabel {
                    ComposerModelTriggerLabelRow(
                        effectiveHarness: effectiveHarness,
                        modelLabel: shortModelLabel,
                        thinkingLabel: activeThinkingLabel,
                        botPerm: botPerm,
                        showNonDefaultPerm: showNonDefaultPerm
                    )
                }
                if activeThinkingLabel != nil {
                    ComposerModelTriggerLabelRow(
                        effectiveHarness: effectiveHarness,
                        modelLabel: compactNoThinkingLabel,
                        thinkingLabel: nil,
                        botPerm: botPerm,
                        showNonDefaultPerm: showNonDefaultPerm
                    )
                }
                Group {
                    if !effectiveHarness.isEmpty {
                        HarnessIconView(id: effectiveHarness, size: 16)
                    } else {
                        Image(systemName: "cpu")
                            .font(AppFont.font(.secondary, weight: .medium))
                            .accessibilityHidden(true)
                    }
                }
            }
        }
        .composerModelTriggerButton(onCard: inDesktopSidebar)
        .help(modelHelpText.isEmpty ? hub.t("chatSettings") : modelHelpText)
        .accessibilityLabel(hub.t("chatSettings"))
        .accessibilityValue(modelHelpText.isEmpty ? fullModelLabel : modelHelpText)
        .accessibilityIdentifier("chat.composer.modelTrigger")
        .task(id: ModelLoadTaskKey(harness: effectiveHarness, rawModel: effectiveRawModel)) {
            guard hub.isConnected,
                  !effectiveHarness.isEmpty,
                  !effectiveRawModel.isEmpty,
                  (hub.models[effectiveHarness] ?? []).isEmpty else { return }
            _ = try? await hub.loadModels(effectiveHarness)
        }
        .popover(isPresented: $showChatSettings, arrowEdge: .bottom) {
            ChatSettingsSheet(
                botId: botId,
                sendErr: $sendErr,
                runtimeOverride: runtimeOverride,
                onCustomSave: onCustomUpdateRuntime
            )
            .environment(\.palette, p)
            .environment(\.colorScheme, p.dark ? .dark : .light)
            .environment(\.hubCompact, compact)
            .presentationCompactAdaptation(.sheet)
        }
    }
}

private struct ComposerModelTriggerLabelRow: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    let effectiveHarness: String
    let modelLabel: String
    let thinkingLabel: String?
    let botPerm: String
    let showNonDefaultPerm: Bool

    var body: some View {
        HStack(spacing: 6) {
            if !effectiveHarness.isEmpty {
                HarnessIconView(id: effectiveHarness, size: 16)
            }
            Text(modelLabel)
                .font(AppFont.font(.secondary, weight: .medium))
                .foregroundStyle(p.text)
                .fixedSize()
            if let lvlLabel = thinkingLabel {
                Text(lvlLabel)
                    .font(AppFont.font(.caption, weight: .medium))
                    .foregroundStyle(p.mute)
                    .fixedSize()
            }
            if showNonDefaultPerm {
                Text(hub.t("permMode_\(botPerm)"))
                    .font(AppFont.font(.caption, weight: .medium))
                    .foregroundStyle(botPerm == "plan" ? p.lilacInk : p.text2)
                    .padding(.horizontal, 6)
                    .padding(.vertical, 2)
                    .background(botPerm == "plan" ? p.lilac : p.s1, in: Capsule())
                    .fixedSize()
            }
            Image(systemName: "chevron.down")
                .font(AppFont.font(.caption, weight: .medium))
                .foregroundStyle(p.mute)
                .accessibilityHidden(true)
        }
    }
}

private struct ComposerSendActionButton: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    let isBusy: Bool
    let hasContent: Bool
    let hasUploading: Bool
    let sending: Bool
    let showStop: Bool
    let stopGuardActive: Bool
    let showResume: Bool
    let isSlashDraft: Bool
    let isImmediateSlashDraft: Bool
    let effectiveRunningMode: String
    let effectiveSupportsSteer: Bool
    let accent: Color
    let onInterrupt: () -> Void
    let onResumeQueue: () -> Void
    let onSubmit: (String?) -> Void

    var body: some View {
        let runningWithContent = isBusy && hasContent && !isImmediateSlashDraft
        let canFlipMode = runningWithContent && !isSlashDraft
        let sendModeIcon: String = {
            if showStop { return "stop.fill" }
            if showResume { return "play.fill" }
            if runningWithContent && effectiveRunningMode == "queue" { return "text.badge.plus" }
            return "arrow.up"
        }()
        let sendAccent: Color = {
            if showStop { return p.danger }
            if runningWithContent && effectiveRunningMode == "queue" { return p.text2 }
            return accent
        }()
        let sendLabel: String = {
            if showStop { return hub.t("stopOutput") }
            if showResume { return hub.t("sendResume") }
            if runningWithContent {
                if effectiveRunningMode == "queue" { return hub.t("sendQueue") }
                return effectiveSupportsSteer ? hub.t("sendSteer") : hub.t("sendSteerQueuedFront")
            }
            return hub.t("sendMsg")
        }()
        let sendHelp: String = {
            if !canFlipMode { return sendLabel }
            let opp = effectiveRunningMode == "queue"
                ? hub.t("runningSendModeSteer")
                : hub.t("runningSendModeQueue")
            return "\(sendLabel) · \(hub.t("steerModifierHint", ["mode": opp]))"
        }()

        Button {
            if showStop {
                if !stopGuardActive { onInterrupt() }
            } else if showResume {
                onResumeQueue()
            } else if runningWithContent {
                onSubmit(effectiveRunningMode)
            } else {
                onSubmit(nil)
            }
        } label: {
            Image(systemName: sendModeIcon)
                .font(AppFont.font(showStop || showResume ? .secondary : .cardTitle, weight: .bold))
                .accessibilityHidden(true)
        }
        .composerInlineSendButton(accent: sendAccent)
        .disabled(showStop ? stopGuardActive : !(showResume || (hasContent && !hasUploading && !sending)))
        .keyboardShortcut(.return, modifiers: .command)
        .accessibilityLabel(sendLabel)
        .help(sendHelp)
        .accessibilityIdentifier("chat.composer.send")
        .contextMenu {
            if canFlipMode {
                Button { onSubmit("steer") } label: {
                    Label(effectiveSupportsSteer ? hub.t("sendSteer") : hub.t("sendSteerQueuedFront"), systemImage: "arrow.up")
                }
                Button { onSubmit("queue") } label: {
                    Label(hub.t("sendQueue"), systemImage: "text.badge.plus")
                }
            }
        }
    }
}

private struct ComposerVoiceOverlaySlot: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    let voiceController: VoiceInputController
    let accent: Color
    let accentText: Color
    let errorDisplayMessage: (String) -> String
    let onOpenSettings: () -> Void
    let onRetryPending: () -> Void
    let onSwitchEnginePending: () -> Void
    let onDiscardPending: () -> Void
    let onCancel: () -> Void
    let onDone: () -> Void

    var body: some View {
        if case .error(let errMsg) = voiceController.state {
            VStack(alignment: .leading, spacing: 8) {
                HStack(spacing: 8) {
                    Image(systemName: "mic.slash.fill")
                        .font(AppFont.font(.secondary))
                        .foregroundStyle(p.danger)
                        .accessibilityHidden(true)
                    VStack(alignment: .leading, spacing: 2) {
                        Text(errorDisplayMessage(errMsg))
                            .font(AppFont.font(.caption, weight: .semibold))
                            .foregroundStyle(p.text)
                            .lineLimit(2)
                        if let pending = voiceController.pendingRecording {
                            Text(hub.t("voiceRecordingSavedRetryHint", ["duration": VoiceASRErrorClassifier.formatDuration(pending.durationSec)]))
                                .font(AppFont.font(.caption))
                                .foregroundStyle(p.text2)
                                .lineLimit(2)
                        }
                    }
                    Spacer(minLength: 4)
                    if voiceController.lastPermissionErrorIsMic || voiceController.lastPermissionErrorIsSpeech {
                        Button(hub.t("voiceOpenSettings"), action: onOpenSettings)
                            .font(AppFont.font(.caption, weight: .semibold))
                            .buttonStyle(.borderless)
                            .accessibilityLabel(hub.t("voiceOpenSettings"))
                            .help(hub.t("voiceOpenSettings"))
                    }
                    if voiceController.pendingRecording == nil {
                        Button {
                            voiceController.dismissError()
                        } label: {
                            Image(systemName: "xmark.circle.fill")
                                .foregroundStyle(p.mute)
                                .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)
                                .contentShape(Rectangle())
                                .accessibilityHidden(true)
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel(hub.t("cancel"))
                        .help(hub.t("cancel"))
                    }
                }
                if voiceController.pendingRecording != nil {
                    HStack(spacing: 8) {
                        Button(hub.t("voiceRetry"), action: onRetryPending)
                            .font(AppFont.font(.caption, weight: .semibold))
                            .buttonStyle(.borderedProminent)
                            .tint(accent)
                            .hubProminentForeground()
                            .controlSize(platformControlSize)
                            .accessibilityIdentifier("voice.error.retryButton")
                        if voiceController.canSwitchEngineForPending {
                            let switchKey = voiceController.targetSwitchEngineForPending == .system
                                ? "voiceSwitchToSystem"
                                : "voiceSwitchToHosted"
                            Button(hub.t(switchKey), action: onSwitchEnginePending)
                                .font(AppFont.font(.caption, weight: .medium))
                                .buttonStyle(.bordered)
                                .controlSize(platformControlSize)
                                .accessibilityIdentifier("voice.error.switchEngineButton")
                        }
                        Spacer(minLength: 4)
                        Button(hub.t("voiceDiscardRecording"), role: .destructive, action: onDiscardPending)
                            .font(AppFont.font(.caption, weight: .medium))
                            .buttonStyle(.bordered)
                            .controlSize(platformControlSize)
                            .accessibilityIdentifier("voice.error.discardButton")
                    }
                }
            }
            .padding(.horizontal, 12)
            .padding(.vertical, 8)
            .background(p.card, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
            .overlay(RoundedRectangle(cornerRadius: 14, style: .continuous).stroke(p.danger.opacity(0.45), lineWidth: 1))
            .transition(.opacity)
        } else if voiceController.isBusy || voiceController.isPolishingInBackground || voiceController.fallbackNoticeVisible || voiceController.polishFallbackNoticeVisible || (voiceController.backupHostNoticePeer?.isEmpty == false) {
            VoiceRecordingBarView(
                controller: voiceController,
                accent: accent,
                accentText: accentText,
                onCancel: onCancel,
                onDone: onDone
            )
            .transition(.opacity)
        }
    }
}

private struct ComposerVoiceButton: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    let voiceController: VoiceInputController
    let accent: Color
    let onPressStart: () -> Void
    let onPromoteToHold: () -> Void
    let onTapLocked: () -> Void
    let onTapStop: () -> Void
    let onHoldEnd: (Bool) -> Void

    @State private var gestureMachine = VoiceHoldGestureStateMachine()
    @State private var holdTimerTask: Task<Void, Never>?
    @GestureState private var isGesturePressed = false

    var body: some View {
        let recording = voiceController.isRecording
        Image(systemName: recording ? "waveform" : "mic")
            .font(AppFont.font(.secondary, weight: .semibold))
            .foregroundStyle(recording ? accent : p.text2)
            .frame(width: 28, height: 28)
            .background(
                Circle().fill(recording ? accent.opacity(0.14) : Color.clear)
            )
            .opacity(isGesturePressed && !recording ? 0.72 : 1.0)
            .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)
            .contentShape(Circle())
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(hub.t("voiceBtnAccessibility"))
            .accessibilityAddTraits(.isButton)
            .accessibilityAction { onTapStop() }
            .help(hub.t("voiceHoldHint"))
            .accessibilityIdentifier("chat.composer.voice")
            .highPriorityGesture(
                DragGesture(minimumDistance: 0, coordinateSpace: .global)
                    .updating($isGesturePressed) { _, state, _ in
                        state = true
                    }
                    .onChanged { value in
                        let action = gestureMachine.handleDragChanged(
                            translationX: Double(value.translation.width),
                            translationY: Double(value.translation.height),
                            canStartHold: !voiceController.isBusy
                        )
                        handleGestureAction(action)
                    }
                    .onEnded { value in
                        holdTimerTask?.cancel()
                        holdTimerTask = nil
                        let action = gestureMachine.handleDragEnded(
                            translationX: Double(value.translation.width),
                            translationY: Double(value.translation.height)
                        )
                        handleGestureAction(action)
                    }
            )
            .onChange(of: isGesturePressed) { wasPressed, isNowPressed in
                guard wasPressed, !isNowPressed else { return }
                Task { @MainActor in
                    // If onEnded already completed synchronously on release, gestureMachine is .idle.
                    // Otherwise the system interrupted/cancelled the gesture before onEnded fired.
                    guard !isGesturePressed, gestureMachine.isPressingOrHolding else { return }
                    holdTimerTask?.cancel()
                    holdTimerTask = nil
                    let action = gestureMachine.handleGestureInterrupted()
                    handleGestureAction(action)
                }
            }
            .onDisappear {
                holdTimerTask?.cancel()
                holdTimerTask = nil
                if gestureMachine.isPressingOrHolding && voiceController.recordingMode != .lockedTap {
                    let action = gestureMachine.handleGestureInterrupted()
                    handleGestureAction(action)
                }
            }
    }

    @MainActor
    private func handleGestureAction(_ action: VoiceHoldGestureStateMachine.Action) {
        switch action {
        case .none, .cancelled:
            break
        case .pressStarted(let pressId):
            // Start audio capture IMMEDIATELY on touch-down (0ms delay)!
            onPressStart()
            holdTimerTask?.cancel()
            holdTimerTask = Task { @MainActor in
                try? await Task.sleep(for: .milliseconds(VoiceHoldGestureStateMachine.defaultHoldDurationMs))
                guard !Task.isCancelled else { return }
                holdTimerTask = nil
                let fired = gestureMachine.handleHoldTimerFired(
                    pressId: pressId,
                    canStartHold: voiceController.isBusy
                )
                handleGestureAction(fired)
            }
        case .promotedToHold(let isCancelPending):
            onPromoteToHold()
            if voiceController.isCancelPending != isCancelPending {
                voiceController.isCancelPending = isCancelPending
            }
        case .cancelPendingChanged(let isCancelPending):
            if voiceController.isCancelPending != isCancelPending {
                voiceController.isCancelPending = isCancelPending
            }
        case .tapLocked:
            onTapLocked()
        case .tapStop:
            onTapStop()
        case .holdEnded(let shouldCancel):
            if voiceController.isCancelPending {
                voiceController.isCancelPending = false
            }
            onHoldEnd(shouldCancel)
        }
    }
}
