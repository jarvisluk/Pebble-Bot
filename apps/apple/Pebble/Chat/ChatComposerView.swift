import SwiftUI; import UniformTypeIdentifiers
struct ChatComposerView: View {
    private struct ModelLoadTaskKey: Equatable { let harness: String; let rawModel: String }
    @Environment(HubStore.self) private var hub; @Environment(Router.self) private var router; @Environment(\.palette) private var p; @Environment(\.hubCompact) private var compact
    @ScaledMetric(relativeTo: .subheadline) private var fileChipMaxWidth: CGFloat = 180
    var botId: String; var name: String; var isBusy: Bool; var inDesktopSidebar: Bool; var pal: BotPalette; var commands: [SlashCommandItem]; var pendingDrop: (seq: Int, urls: [URL])?
    @Binding var sendErr: String
    @Binding var replyTo: MessageReplyTo?
    var runtimeOverride: ChatRuntimeOverride? = nil; var draftKeyOverride: String? = nil; var placeholderOverride: String? = nil; var openSettingsTrigger: Int = 0; var supportsSteerOverride: Bool? = nil; var queuedCountOverride: Int? = nil; var queueHeldOverride: Bool? = nil; var queuedItemsOverride: [QueuedItem]? = nil; var wakeupTargetKind: String = "bot"; var wakeupTargetId: String? = nil; var contextTokensOverride: Int? = nil; var contextWindowTokensOverride: Int? = nil; var onCustomCompact: (() async throws -> Void)? = nil; var allowRotate: Bool = true; var onCustomSend: ((String, [String], String?) async throws -> Void)? = nil; var onCustomSendAttachments: ((String, [PendingAttachment], String?) -> Void)? = nil; var onCustomStop: (() async throws -> Void)? = nil; var onCustomResumeQueue: (() async throws -> Void)? = nil; var onCustomSteerQueueItem: ((Int64) async throws -> Void)? = nil; var onCustomEditQueueItem: ((Int64, String) async throws -> Void)? = nil; var onCustomDeleteQueueItem: ((Int64) async throws -> Void)? = nil; var onCustomUpdateRuntime: (([String: Any]) async throws -> Void)? = nil; var onWillSend: (() -> Void)? = nil; @State private var input = ""; @State private var hydratedDraftKey = ""; @State private var sending = false
    @State private var mentions: [MentionCandidate] = []
    @State private var mentionTask: Task<Void, Never>?
    @State private var acDismissed = false; @State private var previewingPendingAttachment: PendingAttachment? = nil; @State private var showChatSettings = false; @State private var showWakeupSheet = false; @State private var composerDropTargeted = false; @State private var focusRequestSeq = 0; @State private var pendingCursorOffset: Int? = nil; @State private var sendFeedbackSeq = 0; @State private var stopFeedbackSeq = 0; @State private var stopGuardActive = false
    @State private var stopGuardTask: Task<Void, Never>?
    @State private var draftSyncTask: Task<Void, Never>?
    @State private var commandModifierHeld = false
    @State private var voiceFeedbackSeq = 0
    @State private var voiceHoldActive = false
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
    var body: some View {
        let uploadSnapshots = pendingAttachments.map(attachmentUploadSnapshot); let hasBlockingLoad = HubComposerAttachmentUploadGate.hasBlockingLoad(uploadSnapshots); let sendableCount = HubComposerAttachmentUploadGate.sendableAttachmentCount(uploadSnapshots); let hasText = hasNonWhitespaceInput; let activePendingForward = pendingForward; let hasContent = hasText || sendableCount > 0 || activePendingForward != nil; let currentSlashQuery = slashQuery; let matchedCommands = filteredCommands(for: currentSlashQuery); let currentMentionRange = activeMentionRange(slashQuery: currentSlashQuery); let showSlashAC = currentSlashQuery != nil && !matchedCommands.isEmpty; let showMentionAC = currentMentionRange != nil && !mentions.isEmpty
        VStack(spacing: 8) {
            if showSlashAC || showMentionAC {
                ScrollView {
                    LazyVStack(spacing: 2) {
                        if showSlashAC {
                            ForEach(matchedCommands.prefix(12)) { cmd in
                                Button {
                                    let immediate: Set<String> = ["status", "bots", "reset", "new", "compact", "clear", "cost", "context"]; acDismissed = true; input = (immediate.contains(cmd.name) && (cmd.argumentHint ?? "").isEmpty) ? "/\(cmd.name)" : "/\(cmd.name) "
                                    focusRequestSeq += 1
                                } label: {
                                    HStack(spacing: 10) {
                                        VStack(alignment: .leading, spacing: 2) {
                                            Text("/\(cmd.name)" + ((cmd.argumentHint ?? "").isEmpty ? "" : " \(cmd.argumentHint!)")).font(AppFont.font(.body, weight: .medium, design: .monospaced)).foregroundStyle(p.text)
                                            if let d = cmd.description, !d.isEmpty { Text(d).font(AppFont.font(.caption)).foregroundStyle(p.mute).lineLimit(1) }
                                        }
                                        Spacer()
                                        Text(sourceLabel(cmd.source)).font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(p.text2).fixedSize().padding(.horizontal, 8).padding(.vertical, 3).background(p.s1, in: Capsule())
                                    }.padding(.horizontal, 12).padding(.vertical, 6).frame(maxWidth: .infinity, minHeight: platformMinHitTarget, alignment: .leading).contentShape(Rectangle())
                                }.buttonStyle(HubListRowButtonStyle(cornerRadius: 10))
                            }
                        } else if let mRange = currentMentionRange {
                            let visibleMentions = Array(mentions.prefix(12))
                            let collabMentions = visibleMentions.filter { $0.kind != "file" }
                            let fileMentions = visibleMentions.filter { $0.kind == "file" }
                            if !collabMentions.isEmpty {
                                Text(hub.t("mentionGroupCollab"))
                                    .font(AppFont.font(.caption, weight: .semibold))
                                    .foregroundStyle(p.mute)
                                    .frame(maxWidth: .infinity, alignment: .leading)
                                    .padding(.horizontal, 12).padding(.top, 6).padding(.bottom, 2)
                                ForEach(collabMentions) { item in
                                    Button {
                                        acDismissed = true
                                        input.replaceSubrange(mRange.range, with: "@\(item.value) ")
                                        focusRequestSeq += 1
                                    } label: {
                                        HStack(spacing: 10) {
                                            VStack(alignment: .leading, spacing: 2) {
                                                Text("@\(item.value)").font(AppFont.font(.body, weight: .medium, design: .monospaced)).foregroundStyle(p.text).lineLimit(1)
                                                if let d = item.description, !d.isEmpty, d != item.value { Text(d).font(AppFont.font(.caption)).foregroundStyle(p.mute).lineLimit(1) }
                                            }
                                            Spacer()
                                            Text("\(mentionLabel(item.kind)) · \(hub.t("mentionActionCollab"))").font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(p.text2).fixedSize().padding(.horizontal, 8).padding(.vertical, 3).background(p.s1, in: Capsule())
                                        }.padding(.horizontal, 12).padding(.vertical, 6).frame(maxWidth: .infinity, minHeight: platformMinHitTarget, alignment: .leading).contentShape(Rectangle())
                                    }.buttonStyle(HubListRowButtonStyle(cornerRadius: 10))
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
                                    .padding(.horizontal, 12).padding(.top, 4).padding(.bottom, 2)
                                ForEach(fileMentions) { item in
                                    Button {
                                        acDismissed = true
                                        input.replaceSubrange(mRange.range, with: "@\(item.value) ")
                                        focusRequestSeq += 1
                                    } label: {
                                        HStack(spacing: 10) {
                                            VStack(alignment: .leading, spacing: 2) {
                                                Text(item.value).font(AppFont.font(.body, weight: .medium, design: .monospaced)).foregroundStyle(p.text).lineLimit(1)
                                                if let d = item.description, !d.isEmpty, d != item.value { Text(d).font(AppFont.font(.caption)).foregroundStyle(p.mute).lineLimit(1) }
                                            }
                                            Spacer()
                                            Text(hub.t("mentionActionFile")).font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(p.text2).fixedSize().padding(.horizontal, 8).padding(.vertical, 3).background(p.s1, in: Capsule())
                                        }.padding(.horizontal, 12).padding(.vertical, 6).frame(maxWidth: .infinity, minHeight: platformMinHitTarget, alignment: .leading).contentShape(Rectangle())
                                    }.buttonStyle(HubListRowButtonStyle(cornerRadius: 10))
                                }
                            }
                        }
                    }.padding(6)
                }.frame(maxHeight: 220).background(RoundedRectangle(cornerRadius: 16, style: .continuous).fill(p.card).shadow(color: .black.opacity(0.12), radius: 12, y: 4)).overlay(RoundedRectangle(cornerRadius: 16, style: .continuous).stroke(p.s2, lineWidth: 1)).transition(.opacity)
            }
            if !pendingAttachments.isEmpty {
                let imageIds = pendingAttachments.filter(\.isImage).map(\.id)
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 8) {
                        ForEach(pendingAttachments) { att in
                            let imgIdx = att.isImage ? ((imageIds.firstIndex(of: att.id) ?? -1) + 1) : 0
                            ZStack(alignment: .topTrailing) {
                                Group {
                                    if att.isImage {
                                        ZStack(alignment: .bottomLeading) {
                                            Button {
                                                openStagedImageGallery(selectedId: att.id)
                                            } label: {
                                                Group {
                                                    if let img = att.previewImage { Image(platform: img).resizable().scaledToFill() } else { p.s1 }
                                                }.frame(width: 52, height: 52).clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
                                            }
                                            .buttonStyle(.plain)
                                            .disabled(att.previewImage == nil && att.uploadData == nil && att.imageData == nil && (att.media?.url.isEmpty ?? true))
                                            .accessibilityLabel(att.name)
                                            .accessibilityHint(hub.t("imgPreviewTitle"))
                                            .help(hub.t("imgPreviewTitle"))
                                            .overlay {
                                                if att.uploading {
                                                    ZStack {
                                                        Color.black.opacity(0.45)
                                                        if let pct = att.progress, pct > 0, pct < 100 { Text("\(Int(pct))%").font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(Color.white).padding(.horizontal, 4).padding(.vertical, 2).background(Color.black.opacity(0.64), in: RoundedRectangle(cornerRadius: 5, style: .continuous)) } else {
                                                            ProgressView().controlSize(platformInlineProgressControlSize).tint(.white)
                                                        }
                                                    }.clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous)).allowsHitTesting(false)
                                                } else if att.error != nil, att.uploadData != nil {
                                                    Button { retryUpload(att.id) } label: { Image(systemName: "arrow.clockwise.circle.fill").font(AppFont.font(.cardTitle)).foregroundStyle(p.danger, p.card).frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget).contentShape(Circle()) }
                                                    .buttonStyle(.plain)
                                                    .accessibilityLabel(hub.t("retryUpload")).help(hub.t("retryUpload"))
                                                } else if att.error != nil { Image(systemName: "exclamationmark.triangle.fill").font(AppFont.font(.secondary)).foregroundStyle(p.danger).accessibilityHidden(true).allowsHitTesting(false) }
                                            }
                                            if imgIdx > 0 {
                                                Text("#\(imgIdx)").font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(Color.white).padding(.horizontal, 4).padding(.vertical, 1).background(Color.black.opacity(0.64), in: RoundedRectangle(cornerRadius: 5, style: .continuous)).padding(3).allowsHitTesting(false)
                                            }
                                        }
                                    } else {
                                        let isPreviewableText = att.isPreviewableTextAttachment && (att.pastedText != nil || att.uploadData != nil)
                                        let chipMeta = compactAttachmentMeta(for: att)
                                        let docIcon = att.error != nil ? "exclamationmark.triangle.fill" : (att.isMarkdownAttachment ? "doc.richtext" : (isPreviewableText ? "doc.text" : "doc"))
                                        HStack(spacing: 6) {
                                            if isPreviewableText {
                                                Button {
                                                    previewingPendingAttachment = att
                                                } label: {
                                                    HStack(spacing: 6) {
                                                        Image(systemName: docIcon).font(AppFont.font(.secondary)).foregroundStyle(att.error != nil ? p.danger : p.text2).accessibilityHidden(true)
                                                        VStack(alignment: .leading, spacing: 1) {
                                                            Text(att.name).font(AppFont.font(.secondary, weight: .medium)).foregroundStyle(p.text).lineLimit(1).truncationMode(.middle)
                                                            if let chipMeta {
                                                                Text(chipMeta).font(AppFont.font(.caption)).foregroundStyle(p.mute).lineLimit(1)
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
                                                Image(systemName: docIcon).font(AppFont.font(.secondary)).foregroundStyle(att.error != nil ? p.danger : p.text2).accessibilityHidden(true)
                                                Text(att.name).font(AppFont.font(.secondary)).foregroundStyle(p.text).lineLimit(1)
                                            }
                                            if att.uploading {
                                                if let pct = att.progress, pct > 0, pct < 100 { Text("\(Int(pct))%").font(AppFont.font(.caption)).foregroundStyle(p.text2).monospacedDigit() } else {
                                                    ProgressView().controlSize(platformInlineProgressControlSize)
                                                }
                                            } else if att.error != nil, att.uploadData != nil {
                                                Button { retryUpload(att.id) } label: { Image(systemName: "arrow.clockwise").font(AppFont.font(.secondary, weight: .semibold)).foregroundStyle(p.danger).frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget).contentShape(Circle()) }
                                                .buttonStyle(.plain)
                                                .padding(platformIsTouch ? -10 : -4).accessibilityLabel(hub.t("retryUpload")).help(hub.t("retryUpload"))
                                            }
                                        }.padding(.horizontal, 10).padding(.vertical, 6).frame(minHeight: platformMinHitTarget).frame(maxWidth: min(fileChipMaxWidth + 40, 260)).background(p.card, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                                    }
                                }.overlay(RoundedRectangle(cornerRadius: 12, style: .continuous) .stroke(att.error != nil ? p.danger : p.s2, lineWidth: 1))
                                Button { removePendingAttachment(att.id, imgIdx: imgIdx) } label: { Image(systemName: "xmark.circle.fill").font(AppFont.font(.cardTitle)).foregroundStyle(p.text, p.card).frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget).contentShape(Circle()) }
                                .buttonStyle(.plain)
                                .padding(platformIsTouch ? -10 : -4).offset(x: 6, y: -6).accessibilityLabel(hub.t("removeBtn")).help(hub.t("removeBtn"))
                            }.padding(.top, 10).padding(.trailing, 10)
                        }
                    }
                }.transition(.opacity)
            }
            if let fwd = activePendingForward {
                ComposerForwardPreviewBar(
                    forward: fwd,
                    accentColor: pal.ink,
                    onCancel: {
                        withAnimation(.easeOut(duration: 0.14)) { clearPendingForward() }
                    }
                ).transition(.opacity)
            } else if let reply = replyTo {
                ComposerReplyPreviewBar(
                    reply: reply,
                    botName: name,
                    accentColor: pal.ink,
                    onCancel: {
                        withAnimation(.easeOut(duration: 0.14)) { replyTo = nil }
                    }
                ).transition(.opacity)
            }
            ComposerVoiceOverlaySlot(
                voiceController: voiceController,
                accent: pal.accent,
                accentText: pal.text,
                errorDisplayMessage: { voiceErrorDisplayMessage($0) },
                onOpenSettings: { openVoiceSystemSettings() },
                onCancel: { Task { await voiceController.cancel() } },
                onDone: { Task { await commitVoiceDictation() } }
            )
            if showBgModelHint {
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
                    Button {
                        bgModelHintDismissed = true
                    } label: {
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
                .transition(.opacity)
            }
            composerInputBar(hasContent: hasContent, hasUploading: hasBlockingLoad)
        }.onChange(of: replyTo) { _, next in
            if next != nil { focusRequestSeq += 1 }
        }.onChange(of: activePendingForward) { _, next in
            if next != nil { focusRequestSeq += 1 }
        }
        .onKeyPress(.escape) {
            if voiceController.isBusy { Task { await voiceController.cancel() }; return .handled }
            if pendingForward != nil { clearPendingForward(); return .handled }
            if replyTo != nil { replyTo = nil; return .handled }
            if !activeGhostPrediction.isEmpty { dismissGhostPrediction(); return .handled }
            return .ignored
        }.frame(maxWidth: ChatThreadMetrics.maxContentWidth).padding(.horizontal, ChatThreadMetrics.horizontalPadding(compact: compact, inSidebar: inDesktopSidebar)).padding(.top, inDesktopSidebar ? 8 : 6).padding(.bottom, inDesktopSidebar ? 10 : 8).frame(maxWidth: .infinity)
        .task(id: resolvedDraftKey) {
            draftSyncTask?.cancel()
            draftSyncTask = nil
            stopGuardTask?.cancel()
            stopGuardTask = nil; if stopGuardActive { stopGuardActive = false }; if pendingCursorOffset != nil { pendingCursorOffset = nil }; if composerDropTargeted { composerDropTargeted = false }
            if !hydratedDraftKey.isEmpty, hydratedDraftKey != resolvedDraftKey {
                hub.setChatDraft(input, for: hydratedDraftKey)
                let prevSession = hub.composerSession(for: hydratedDraftKey)
                hub.setChatDraftAttachments(prevSession.pendingAttachments, for: hydratedDraftKey)
            }
            let key = resolvedDraftKey; hydratedDraftKey = ""; let nextInput = hub.chatDraft(for: key); if input != nextInput { input = nextInput }
            let session = hub.composerSession(for: key)
            if session.pendingAttachments.isEmpty {
                let storedAttachments = hub.chatDraftAttachments(for: key)
                if !storedAttachments.isEmpty { session.pendingAttachments = storedAttachments }
            }
            hydratedDraftKey = key; reconcileRestoredPendingAttachments(); if !mentions.isEmpty { mentions = [] }; if acDismissed { acDismissed = false }
            if supportsPendingForward && hub.chatDraftPendingForward(for: key) != nil { focusRequestSeq += 1 }
            if showChatSettings { showChatSettings = false }
            if previewingPendingAttachment != nil { previewingPendingAttachment = nil }
            voiceController.prewarmIfAuthorized()
        }.onChange(of: input) { _, next in
            guard hydratedDraftKey == resolvedDraftKey, !resolvedDraftKey.isEmpty else { return }; let key = resolvedDraftKey
            draftSyncTask?.cancel()
            if next.isEmpty {
                draftSyncTask = nil
                hub.setChatDraft("", for: key)
            } else {
                draftSyncTask = Task { @MainActor in
                    try? await Task.sleep(for: .milliseconds(450))
                    guard !Task.isCancelled, hydratedDraftKey == key else { return }; draftSyncTask = nil
                    hub.setChatDraft(next, for: key)
                }
            }
        }.onChange(of: hub.draftChannel(resolvedDraftKey).externalRevision) { _, _ in
            guard hydratedDraftKey == resolvedDraftKey, draftSyncTask == nil else { return }; let val = hub.chatDraft(for: resolvedDraftKey)
            if input != val { input = val }
        }
        .onDisappear {
            draftSyncTask?.cancel()
            draftSyncTask = nil
            if hydratedDraftKey == resolvedDraftKey, !resolvedDraftKey.isEmpty {
                hub.setChatDraft(input, for: resolvedDraftKey)
                hub.setChatDraftAttachments(pendingAttachments, for: resolvedDraftKey)
            }
        }.onChange(of: openSettingsTrigger) { _, n in
            if n > 0 { acDismissed = true; showChatSettings = true }
        }.onChange(of: hub.pendingChatInsert?.seq, initial: true) { _, seq in
            guard onCustomSend == nil && onCustomSendAttachments == nil else { return }; guard seq != nil, let insert = hub.pendingChatInsert, !insert.text.isEmpty else { return }
            if let targetBot = insert.botId, !targetBot.isEmpty, targetBot != botId { return }
            let needsSpace = !input.isEmpty && !(input.last?.isWhitespace ?? false); input += (needsSpace ? " " : "") + insert.text; focusRequestSeq += 1
            hub.consumePendingChatInsert(seq: insert.seq)
        }.onChange(of: pendingDrop?.seq) { _, _ in
            if let urls = pendingDrop?.urls { importFileURLs(urls) }
        }.sensoryFeedback(.impact(weight: .light), trigger: sendFeedbackSeq).sensoryFeedback(.impact(weight: .medium), trigger: stopFeedbackSeq).hubTrackCommandModifier($commandModifierHeld).onChange(of: showStop) { wasStop, isNowStop in
            stopGuardTask?.cancel()
            if isNowStop && !wasStop {
                stopGuardActive = true
                stopGuardTask = Task { @MainActor in
                    try? await Task.sleep(for: .milliseconds(500))
                    if !Task.isCancelled { stopGuardActive = false }
                }
            } else if !isNowStop { stopGuardActive = false }
        }
        .onDisappear {
            stopGuardTask?.cancel()
            voiceHoldActive = false
        }
        .sensoryFeedback(.impact(weight: .medium), trigger: voiceFeedbackSeq)
        .sheet(item: $previewingPendingAttachment) { att in
            let liveAtt = pendingAttachments.first(where: { $0.id == att.id }) ?? att
            TextAttachmentPreviewSheet(
                mode: .staged(
                    liveAtt,
                    currentDraftLength: input.count,
                    onRevert: {
                        revertPendingAttachmentToInput(liveAtt)
                        previewingPendingAttachment = nil
                    },
                    onRemove: {
                        removePendingAttachment(liveAtt.id, imgIdx: 0)
                        previewingPendingAttachment = nil
                    }
                )
            )
            .environment(\.palette, p)
            .environment(\.colorScheme, p.dark ? .dark : .light)
            .environment(\.hubCompact, compact)
            .hubSheetFrame(width: 680, height: 560)
        }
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
        return ComposerPredictionLogic.resolve(
            enabled: enabled,
            bot: currentBot,
            draft: input,
            attachmentCount: pendingAttachments.count,
            isBusy: isBusy,
            queuedCount: effectiveQueuedCount,
            voiceBusy: voiceController.isBusy,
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
    @ViewBuilder private func composerInputBar(hasContent: Bool, hasUploading: Bool) -> some View {
        let effectiveHarness = effectiveHarnessId
        let botPerm: String = {
            if let ov = runtimeOverride {
                return hub.clampPermissionMode(ov.permissionMode, harnessId: effectiveHarness)
            }
            return hub.resolveEffectiveBotPermissionMode(currentBot, harnessId: effectiveHarness)
        }()
        let ghost = activeGhostPrediction
        VStack(spacing: 4) {
            HubComposerTextView(
                text: $input,
                placeholder: pendingForward != nil ? hub.t("msgForwardCommentPh") : (placeholderOverride ?? hub.t("msgBotPh", ["name": name])),
                focusTrigger: focusRequestSeq,
                pendingCursorOffset: $pendingCursorOffset,
                ghostPrediction: ghost,
                ghostAcceptLabel: hub.t("composerPredictionAccept"),
                ghostDismissLabel: hub.t("composerPredictionDismiss"),
                onAcceptGhostPrediction: ghost.isEmpty ? nil : { acceptGhostPrediction() },
                onDismissGhostPrediction: ghost.isEmpty ? nil : { dismissGhostPrediction() },
                canSubmit: { showStop || showResume || !hasUploading },
                onSubmit: { altModifier in
                    if showStop {
                        if !stopGuardActive { interrupt() }
                    } else if showResume { resumeQueue() } else if isBusy && !isImmediateSlashDraft {
                        let flipped = altModifier || commandModifierHeld
                        let mode = isSlashDraft
                            ? "queue"
                            : (flipped ? (defaultRunningSendMode == "steer" ? "queue" : "steer") : defaultRunningSendMode)
                        submit(mode: mode)
                    } else { submit() }
                },
                onPasteAttachments: { urls, images, cursor in
                    if !urls.isEmpty { importFileURLs(urls) }
                    if !images.isEmpty { uploadPastedImages(images, atOffset: cursor) }
                },
                onPasteText: { plainText in
                    handlePastedText(plainText)
                },
                isUnfocusedLongPressEnabled: {
                    VoiceSettings.shared.unfocusedLongPressEnabled && !voiceController.isBusy
                },
                onUnfocusedLongPressStart: {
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
                },
                onUnfocusedLongPressDrag: { dy in
                    guard voiceHoldActive else { return }
                    voiceController.isCancelPending = dy < -60
                },
                onUnfocusedLongPressEnd: { dy, gestureCancelled in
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
            ).frame(maxWidth: .infinity, alignment: .leading).contentShape(Rectangle())
            .onChange(of: input) { _, _ in
                    acDismissed = false
                    mentionTask?.cancel()
                    if let m = activeMentionRange {
                        let q = m.query
                        mentionTask = Task {
                            try? await Task.sleep(nanoseconds: 120_000_000)
                            guard !Task.isCancelled else { return }
                            if let items = try? await hub.fetchMentions(botId, query: q) {
                                await MainActor.run { mentions = items }
                            }
                        }
                    } else { mentions = [] }
                }
            HStack(alignment: .center, spacing: 6) {
                HubAttachmentMenuButton(
                    inDesktopSidebar: inDesktopSidebar,
                    accentColor: pal.accent,
                    accentTextColor: pal.text,
                    attachLabel: hub.t("composerMoreActions"),
                    helpLabel: hub.t("composerMoreActions"),
                    photosCardLabel: hub.t("attachPhotosCard"),
                    cameraCardLabel: hub.t("attachCameraCard"),
                    chooseFileLabel: hub.t("chooseFile"),
                    chooseFileDesc: hub.t("chooseFileDesc"),
                    pasteClipboardLabel: hub.t("pasteClipboard"),
                    pasteClipboardDesc: hub.t("pasteClipboardDesc"),
                    wakeupLabel: hub.t("wakeupMenuLabel"),
                    wakeupDesc: hub.t("wakeupMenuDesc"),
                    onPickPhotos: { anchor in
                        if !sendErr.isEmpty { sendErr = "" }
                        hubPresentPhotoPicker(from: anchor, maxSelectionCount: 5, onStarted: { placeholders in beginPickedPhotoPlaceholders(placeholders) }, onItemReady: { localId, photo, preview in completeLoadedAttachment(localId: localId, data: photo.data, filename: photo.filename, mimeType: photo.mimeType, preview: preview) }, onItemFailed: { localId, msg in failLoadedAttachment(localId: localId, message: msg) }, onError: { msg in sendErr = msg })
                    },
                    onTakePhoto: { anchor in
                        if !sendErr.isEmpty { sendErr = "" }
                        hubPresentCameraPicker(from: anchor, onStarted: { placeholders in beginPickedPhotoPlaceholders(placeholders) }, onItemReady: { localId, photo, preview in completeLoadedAttachment(localId: localId, data: photo.data, filename: photo.filename, mimeType: photo.mimeType, preview: preview) }, onItemFailed: { localId, msg in failLoadedAttachment(localId: localId, message: msg) }, onError: { msg in sendErr = msg })
                    },
                    onPickFiles: { anchor in
                        if !sendErr.isEmpty { sendErr = "" }
                        hubPresentFilePicker(from: anchor, allowsMultipleSelection: true) { urls in importFileURLs(urls) } onError: { msg in sendErr = msg }
                    },
                    onPasteClipboard: { pasteFromClipboard() },
                    onScheduleWakeup: { showWakeupSheet = true },
                    onRecentPhotosStarted: { placeholders in
                        if !sendErr.isEmpty { sendErr = "" }
                        beginPickedPhotoPlaceholders(placeholders)
                    },
                    onRecentPhotoReady: { localId, photo, preview in
                        completeLoadedAttachment(localId: localId, data: photo.data, filename: photo.filename, mimeType: photo.mimeType, preview: preview)
                    },
                    onRecentPhotoFailed: { localId, msg in
                        failLoadedAttachment(localId: localId, message: msg)
                    }
                )
                .sheet(isPresented: $showWakeupSheet) {
                    WakeupSheetView(
                        targetKind: wakeupTargetKind,
                        targetId: wakeupTargetId ?? botId,
                        currentBotId: botId,
                        initialPrompt: input.trimmingCharacters(in: .whitespacesAndNewlines),
                        onScheduled: {
                            if !input.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                                input = ""
                                hub.setChatDraft("", for: resolvedDraftKey)
                            }
                        }
                    )
                    .environment(\.palette, p)
                    .environment(\.colorScheme, p.dark ? .dark : .light)
                    .environment(\.hubCompact, compact)
                    .hubSheetFrame(width: 500, height: 560)
                }
                Spacer(minLength: 6)
                if hub.resolvedUIMode.chatFlag("contextCache"), let fill = ringFillState { ContextRingButton(fill: fill, session: runtimeOverride == nil ? currentBot?.session : nil, botId: botId, inSidebar: inDesktopSidebar, isBusyOverride: runtimeOverride != nil ? isBusy : nil, onCustomCompact: onCustomCompact, allowRotate: runtimeOverride == nil && allowRotate) }
                let modelDisplay = compactModelDisplay
                let activeThinkingLabel = resolveComposerThinkingLabel(
                    compactThinkingLevel: modelDisplay.thinkingLevel,
                    modelOptions: currentBot?.modelOptions,
                    descriptors: hub.harnessInfo(effectiveHarness)?.modelOptions,
                    translate: { hub.t($0) }
                )
                let fullModelLabel = modelDisplay.label
                let shortModelLabel = formatCompactModelLabelWithLogo(fullModelLabel, harnessId: effectiveHarness)
                let hasShortModelLabel = shortModelLabel != fullModelLabel
                let preferShortModelLabel = hasShortModelLabel && (compact || inDesktopSidebar)
                let primaryModelLabel = preferShortModelLabel ? shortModelLabel : fullModelLabel
                let compactNoThinkingLabel = hasShortModelLabel ? shortModelLabel : fullModelLabel
                let modelHelpText = [fullModelLabel, activeThinkingLabel].compactMap { $0 }.joined(separator: " · ")
                let defaultPerm = hub.resolveGlobalPermissionMode(harnessId: effectiveHarness, fallbackMode: runtimeOverride?.permissionMode ?? currentBot?.permissionMode)
                let isPermModeInherited = runtimeOverride == nil && currentBot != nil && hub.resolveExplicitBotPermissionMode(currentBot).isEmpty
                let showNonDefaultPerm = botPerm == "plan" || (!isPermModeInherited && botPerm != defaultPerm) || (botPerm == "ask" && defaultPerm != "ask")
                Button { showChatSettings = true } label: {
                    ViewThatFits(in: .horizontal) {
                        HStack(spacing: 6) {
                            if !effectiveHarness.isEmpty { HarnessIconView(id: effectiveHarness, size: 16) }
                            Text(primaryModelLabel).font(AppFont.font(.secondary, weight: .medium)).foregroundStyle(p.text).fixedSize()
                            if let lvlLabel = activeThinkingLabel { Text(lvlLabel).font(AppFont.font(.caption, weight: .medium)).foregroundStyle(p.mute).fixedSize() }
                            if showNonDefaultPerm { Text(hub.t("permMode_\(botPerm)")).font(AppFont.font(.caption, weight: .medium)).foregroundStyle(botPerm == "plan" ? p.lilacInk : p.text2).padding(.horizontal, 6).padding(.vertical, 2).background(botPerm == "plan" ? p.lilac : p.s1, in: Capsule()).fixedSize() }
                            Image(systemName: "chevron.down").font(AppFont.font(.caption, weight: .medium)).foregroundStyle(p.mute).accessibilityHidden(true)
                        }
                        if !preferShortModelLabel && hasShortModelLabel {
                            HStack(spacing: 6) {
                                if !effectiveHarness.isEmpty { HarnessIconView(id: effectiveHarness, size: 16) }
                                Text(shortModelLabel).font(AppFont.font(.secondary, weight: .medium)).foregroundStyle(p.text).fixedSize()
                                if let lvlLabel = activeThinkingLabel { Text(lvlLabel).font(AppFont.font(.caption, weight: .medium)).foregroundStyle(p.mute).fixedSize() }
                                if showNonDefaultPerm { Text(hub.t("permMode_\(botPerm)")).font(AppFont.font(.caption, weight: .medium)).foregroundStyle(botPerm == "plan" ? p.lilacInk : p.text2).padding(.horizontal, 6).padding(.vertical, 2).background(botPerm == "plan" ? p.lilac : p.s1, in: Capsule()).fixedSize() }
                                Image(systemName: "chevron.down").font(AppFont.font(.caption, weight: .medium)).foregroundStyle(p.mute).accessibilityHidden(true)
                            }
                        }
                        if activeThinkingLabel != nil {
                            HStack(spacing: 6) {
                                if !effectiveHarness.isEmpty { HarnessIconView(id: effectiveHarness, size: 16) }
                                Text(compactNoThinkingLabel).font(AppFont.font(.secondary, weight: .medium)).foregroundStyle(p.text).fixedSize()
                                if showNonDefaultPerm { Text(hub.t("permMode_\(botPerm)")).font(AppFont.font(.caption, weight: .medium)).foregroundStyle(botPerm == "plan" ? p.lilacInk : p.text2).padding(.horizontal, 6).padding(.vertical, 2).background(botPerm == "plan" ? p.lilac : p.s1, in: Capsule()).fixedSize() }
                                Image(systemName: "chevron.down").font(AppFont.font(.caption, weight: .medium)).foregroundStyle(p.mute).accessibilityHidden(true)
                            }
                        }
                        Group {
                            if !effectiveHarness.isEmpty {
                                HarnessIconView(id: effectiveHarness, size: 16)
                            } else {
                                Image(systemName: "cpu").font(AppFont.font(.secondary, weight: .medium)).accessibilityHidden(true)
                            }
                        }
                    }
                }.composerModelTriggerButton(onCard: inDesktopSidebar).help(modelHelpText.isEmpty ? hub.t("chatSettings") : modelHelpText).accessibilityLabel(hub.t("chatSettings")).accessibilityValue(modelHelpText.isEmpty ? fullModelLabel : modelHelpText).accessibilityIdentifier("chat.composer.modelTrigger")
                .task(id: ModelLoadTaskKey(harness: effectiveHarness, rawModel: effectiveRawModel)) {
                    guard hub.isConnected,
                          !effectiveHarness.isEmpty,
                          !effectiveRawModel.isEmpty,
                          (hub.models[effectiveHarness] ?? []).isEmpty else { return }
                    _ = try? await hub.loadModels(effectiveHarness)
                }
                .popover(isPresented: $showChatSettings, arrowEdge: .bottom) {
                    ChatSettingsSheet(botId: botId, sendErr: $sendErr, runtimeOverride: runtimeOverride, onCustomSave: onCustomUpdateRuntime).environment(\.palette, p).environment(\.colorScheme, p.dark ? .dark : .light).environment(\.hubCompact, compact)
                        .presentationCompactAdaptation(.sheet)
                }
                let runningWithContent = isBusy && hasContent && !isImmediateSlashDraft; let canFlipMode = runningWithContent && !isSlashDraft
                let sendModeIcon: String = {
                    if showStop { return "stop.fill" }
                    if showResume { return "play.fill" }
                    if runningWithContent && effectiveRunningMode == "queue" { return "text.badge.plus" }
                    return "arrow.up"
                }()
                let sendAccent: Color = {
                    if showStop { return p.danger }
                    if runningWithContent && effectiveRunningMode == "queue" { return p.text2 }
                    return pal.accent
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
                ComposerVoiceButton(
                    voiceController: voiceController,
                    accent: pal.accent,
                    onPressStart: {
                        guard !voiceController.isBusy else { return }
                        voiceFeedbackSeq &+= 1
                        configureVoiceHandlers()
                        voiceController.beginStart(hotwords: mergedVoiceHotwords(), mode: .holdToTalk)
                    },
                    onPromoteToHold: {
                        voiceFeedbackSeq &+= 1
                        voiceController.promoteToHoldMode()
                    },
                    onTapLocked: {
                        voiceController.promoteToLockedMode()
                    },
                    onTapStop: {
                        Task {
                            if voiceController.isRecording || voiceController.isStarting {
                                await commitVoiceDictation()
                            } else if !voiceController.isBusy {
                                voiceFeedbackSeq &+= 1
                                configureVoiceHandlers()
                                await voiceController.start(hotwords: mergedVoiceHotwords(), mode: .lockedTap)
                            }
                        }
                    },
                    onHoldEnd: { shouldCancel in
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
                )
                Button {
                    if showStop {
                        if !stopGuardActive { interrupt() }
                    } else if showResume { resumeQueue() } else if runningWithContent { submit(mode: effectiveRunningMode) } else { submit() }
                } label: { Image(systemName: sendModeIcon).font(AppFont.font(showStop || showResume ? .secondary : .cardTitle, weight: .bold)).accessibilityHidden(true) }.composerInlineSendButton(accent: sendAccent).disabled(showStop ? stopGuardActive : !(showResume || (hasContent && !hasUploading && !sending))).keyboardShortcut(.return, modifiers: .command).accessibilityLabel(sendLabel).help(sendHelp).accessibilityIdentifier("chat.composer.send")
                .contextMenu {
                    if canFlipMode {
                        Button { submit(mode: "steer") } label: { Label(effectiveSupportsSteer ? hub.t("sendSteer") : hub.t("sendSteerQueuedFront"), systemImage: "arrow.up") }
                        Button { submit(mode: "queue") } label: { Label(hub.t("sendQueue"), systemImage: "text.badge.plus") }
                    }
                }
            }.dynamicTypeSize(...DynamicTypeSize.xxLarge).padding(.horizontal, 10).padding(.bottom, 8)
        }.composerCardSurface(onCard: inDesktopSidebar).hubDropAttachments(isTargeted: $composerDropTargeted) { urls in importFileURLs(urls) }
        .overlay {
            if composerDropTargeted {
                ZStack {
                    RoundedRectangle(cornerRadius: 24, style: .continuous).fill(p.card.opacity(0.94))
                    RoundedRectangle(cornerRadius: 24, style: .continuous).stroke(pal.ink, lineWidth: 1.5)
                    Text(hub.t("dropFilesHint")).font(AppFont.font(.body, weight: .medium)).foregroundStyle(pal.ink)
                }.padding(2).allowsHitTesting(false)
            }
        }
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
    private static let maxAttachmentBytes = 50 * 1024 * 1024
    @MainActor private func syncDraftAttachments() {
        guard hydratedDraftKey == resolvedDraftKey, !resolvedDraftKey.isEmpty else { return }
        hub.setChatDraftAttachments(pendingAttachments, for: resolvedDraftKey)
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
        if previewingPendingAttachment?.id == id { previewingPendingAttachment = nil }
        syncDraftAttachments()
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
        let session = composerSession
        let draftKey = resolvedDraftKey
        let store = hub
        session.uploadTasks[localId]?.cancel()
        session.inFlightUploads[localId]?.cancel()
        let targetBot = botId
        let uploadTask = Task<InboundAttachmentResponse, Error> {
            try await store.uploadAttachment(targetBot, data: data, filename: filename, mimeType: mimeType) { pct in
                Task { @MainActor in
                    if let idx = session.pendingAttachments.firstIndex(where: { $0.id == localId }) {
                        let prev = session.pendingAttachments[idx].progress ?? -10
                        if abs(pct - prev) >= 2.0 || pct >= 99.0 { session.pendingAttachments[idx].progress = pct }
                    }
                }
            }
        }
        session.inFlightUploads[localId] = uploadTask
        let task = Task {
            do {
                let res = try await uploadTask.value
                guard !Task.isCancelled else { return }
                await MainActor.run {
                    session.uploadTasks.removeValue(forKey: localId)
                    session.inFlightUploads.removeValue(forKey: localId)
                    if let idx = session.pendingAttachments.firstIndex(where: { $0.id == localId }) {
                        session.pendingAttachments[idx].media = res.media
                        session.pendingAttachments[idx].uploading = false
                        session.pendingAttachments[idx].progress = 100
                        session.pendingAttachments[idx].error = nil
                        if !draftKey.isEmpty { store.setChatDraftAttachments(session.pendingAttachments, for: draftKey) }
                    }
                }
            } catch {
                guard !Task.isCancelled else { return }
                await MainActor.run {
                    session.uploadTasks.removeValue(forKey: localId)
                    session.inFlightUploads.removeValue(forKey: localId)
                    if let idx = session.pendingAttachments.firstIndex(where: { $0.id == localId }) {
                        session.pendingAttachments[idx].uploading = false
                        session.pendingAttachments[idx].progress = nil
                        session.pendingAttachments[idx].error = errText(error, store.t("uploadFailed"))
                        if !draftKey.isEmpty { store.setChatDraftAttachments(session.pendingAttachments, for: draftKey) }
                    }
                }
            }
        }
        session.uploadTasks[localId] = task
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
        if let cur = previewingPendingAttachment, sentIds.contains(cur.id) { previewingPendingAttachment = nil }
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
        voiceController.customApiTranscribeHandler = { [hub] data, filename, mimeType, language, hotwords in
            let res = try await hub.transcribeVoiceAudio(
                data: data,
                filename: filename,
                mimeType: mimeType,
                language: language,
                hotwords: hotwords
            )
            return res.text
        }
    }
    @MainActor private func commitVoiceDictation() async {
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
        await voiceController.stopAndCommitStreaming(
            onRawReady: { rawText in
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
            },
            onPolished: { rawText, polishedText in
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
        )
        if voiceController.polishFallbackNoticeVisible {
            hub.showToast(hub.t("voicePolishFallbackNotice"))
        }
    }
    private func voiceErrorDisplayMessage(_ raw: String) -> String {
        if voiceController.lastPermissionErrorIsMic {
            return hub.t("voicePermissionRequired")
        }
        if voiceController.lastPermissionErrorIsSpeech {
            return hub.t("voiceSpeechPermissionRequired")
        }
        return raw
    }
    private func openVoiceSystemSettings() {
        platformOpenVoicePrivacySettings()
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
    let onCancel: () -> Void
    let onDone: () -> Void

    var body: some View {
        if case .error(let errMsg) = voiceController.state {
            HStack(spacing: 8) {
                Image(systemName: "mic.slash.fill")
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.danger)
                    .accessibilityHidden(true)
                Text(errorDisplayMessage(errMsg))
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.text2)
                    .lineLimit(2)
                Spacer(minLength: 4)
                if voiceController.lastPermissionErrorIsMic || voiceController.lastPermissionErrorIsSpeech {
                    Button(hub.t("voiceOpenSettings"), action: onOpenSettings)
                        .font(AppFont.font(.caption, weight: .semibold))
                        .buttonStyle(.borderless)
                }
                Button {
                    voiceController.dismissError()
                } label: {
                    Image(systemName: "xmark.circle.fill")
                        .foregroundStyle(p.mute)
                        .accessibilityHidden(true)
                }
                .buttonStyle(.plain)
                .accessibilityLabel(hub.t("cancel"))
                .help(hub.t("cancel"))
            }
            .padding(.horizontal, 12)
            .padding(.vertical, 8)
            .background(p.card, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
            .overlay(RoundedRectangle(cornerRadius: 14, style: .continuous).stroke(p.danger.opacity(0.45), lineWidth: 1))
            .transition(.opacity)
        } else if voiceController.isBusy || voiceController.isPolishingInBackground || voiceController.fallbackNoticeVisible || voiceController.polishFallbackNoticeVisible {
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
