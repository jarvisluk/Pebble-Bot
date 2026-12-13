import SwiftUI
#if os(iOS)
import PhotosUI
#endif
import UniformTypeIdentifiers

struct ChatComposerView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact
    @ScaledMetric(relativeTo: .subheadline) private var fileChipMaxWidth: CGFloat = 180

    var botId: String
    var name: String
    var isBusy: Bool
    var inDesktopSidebar: Bool
    var pal: (accent: Color, text: Color, soft: Color)
    var commands: [SlashCommandItem]
    var pendingDrop: (seq: Int, urls: [URL])?
    @Binding var sendErr: String
    var runtimeOverride: ChatRuntimeOverride? = nil
    var placeholderOverride: String? = nil
    var openSettingsTrigger: Int = 0
    var onCustomSend: ((String, [String]) async throws -> Void)? = nil
    var onCustomStop: (() async throws -> Void)? = nil
    var onCustomUpdateRuntime: (([String: Any]) async throws -> Void)? = nil
    var onWillSend: (() -> Void)? = nil

    @State private var input = ""
    @State private var sending = false
    @State private var mentions: [MentionCandidate] = []
    @State private var mentionTask: Task<Void, Never>?
    @State private var pickerPresentTask: Task<Void, Never>?
    @State private var acDismissed = false
    @State private var pendingAttachments: [PendingAttachment] = []
    @State private var uploadTasks: [String: Task<Void, Never>] = [:]
    @State private var showPhotoPicker = false
    #if os(iOS)
    @State private var selectedPhotoItems: [PhotosPickerItem] = []
    #endif
    @State private var showFileImporter = false
    @State private var showChatSettings = false
    @State private var composerDropTargeted = false
    @State private var clipboardHasAttachments = false
    @State private var focusRequestSeq = 0
    @State private var pendingCursorOffset: Int? = nil
    @State private var sendFeedbackSeq = 0
    @State private var stopFeedbackSeq = 0

    private var currentBot: BotStatus? {
        hub.bots.first(where: { $0.id == botId })
    }

    private var effectiveHarnessId: String {
        let ovHarness = (runtimeOverride?.harness ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !ovHarness.isEmpty { return ovHarness }
        let botHarness = (currentBot?.harness ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return botHarness.isEmpty
            ? (hub.settings?.defaultHarness ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            : botHarness
    }

    private var effectiveRawModel: String {
        if let ov = runtimeOverride {
            let explicit = (ov.modelInherited ? "" : (ov.model ?? "")).trimmingCharacters(in: .whitespacesAndNewlines)
            if !explicit.isEmpty { return explicit }
            let inherited = (ov.model ?? currentBot?.model ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            if !inherited.isEmpty { return inherited }
            return resolveHarnessDefaultModel(effectiveHarnessId, settings: hub.settings)
        }
        guard let bot = currentBot else { return "" }
        return resolveEffectiveBotModel(bot, settings: hub.settings)
    }

    private var compactModelDisplay: (label: String, thinkingLevel: String?) {
        let fallback = hub.t("defaultModelLabel")
        guard currentBot != nil || runtimeOverride != nil else { return (fallback, nil) }
        return splitCompactModelDisplay(
            effectiveRawModel,
            catalogModels: hub.models[effectiveHarnessId],
            displayNames: hub.modelNames[effectiveHarnessId],
            fallback: fallback
        )
    }

    private var ringFillState: ContextFillState? {
        guard runtimeOverride == nil, currentBot != nil else { return nil }
        return computeContextFillState(
            session: currentBot?.session,
            fallbackWindowTokens: hub.effectiveContextWindowTokens(for: botId)
        )
    }

    private var showStop: Bool {
        isBusy
            && input.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            && pendingAttachments.isEmpty
    }

    private var slashQuery: String? {
        guard !acDismissed, input.hasPrefix("/") else { return nil }
        let rest = String(input.dropFirst())
        if rest.contains(where: { $0.isWhitespace }) { return nil }
        return rest
    }

    private var filteredCommands: [SlashCommandItem] {
        guard let q = slashQuery?.lowercased() else { return [] }
        if q.isEmpty { return commands }
        return commands.filter {
            $0.name.lowercased().contains(q) || ($0.description?.lowercased().contains(q) ?? false)
        }
    }

    private var activeMentionRange: (range: Range<String.Index>, query: String)? {
        guard !acDismissed, slashQuery == nil else { return nil }
        guard let atIdx = input.lastIndex(of: "@") else { return nil }
        if atIdx != input.startIndex {
            let prev = input[input.index(before: atIdx)]
            if !prev.isWhitespace { return nil }
        }
        let after = input[input.index(after: atIdx)...]
        if after.contains(where: { $0.isWhitespace }) { return nil }
        return (atIdx..<input.endIndex, String(after))
    }

    var body: some View {
        let readyMediaIds = pendingAttachments.compactMap { (!$0.uploading && $0.error == nil) ? $0.media?.id : nil }
        let hasUploading = pendingAttachments.contains { $0.uploading }
        let hasText = !input.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        let hasContent = hasText || !readyMediaIds.isEmpty
        let showSlashAC = slashQuery != nil && !filteredCommands.isEmpty
        let showMentionAC = activeMentionRange != nil && !mentions.isEmpty

        VStack(spacing: 8) {
            if showSlashAC || showMentionAC {
                ScrollView {
                    LazyVStack(spacing: 2) {
                        if showSlashAC {
                            ForEach(filteredCommands.prefix(12)) { cmd in
                                Button {
                                    let immediate: Set<String> = ["status", "bots", "reset", "compact", "clear", "cost", "context"]
                                    acDismissed = true
                                    input = (immediate.contains(cmd.name) && (cmd.argumentHint ?? "").isEmpty) ? "/\(cmd.name)" : "/\(cmd.name) "
                                    focusRequestSeq += 1
                                } label: {
                                    HStack(spacing: 10) {
                                        VStack(alignment: .leading, spacing: 2) {
                                            Text("/\(cmd.name)" + ((cmd.argumentHint ?? "").isEmpty ? "" : " \(cmd.argumentHint!)"))
                                                .font(AppFont.font(.body, weight: .medium, design: .monospaced))
                                                .foregroundStyle(p.text)
                                            if let d = cmd.description, !d.isEmpty {
                                                Text(d).font(AppFont.font(.caption)).foregroundStyle(p.mute).lineLimit(1)
                                            }
                                        }
                                        Spacer()
                                        Text(sourceLabel(cmd.source))
                                            .font(AppFont.font(.caption, weight: .semibold))
                                            .foregroundStyle(p.text2)
                                            .fixedSize()
                                            .padding(.horizontal, 8).padding(.vertical, 3)
                                            .background(p.s1, in: Capsule())
                                    }
                                    .padding(.horizontal, 12).padding(.vertical, 6)
                                    .frame(maxWidth: .infinity, minHeight: platformMinHitTarget, alignment: .leading)
                                    .contentShape(Rectangle())
                                }
                                .buttonStyle(HubListRowButtonStyle(cornerRadius: 10))
                            }
                        } else if let mRange = activeMentionRange {
                            ForEach(mentions.prefix(12)) { item in
                                Button {
                                    acDismissed = true
                                    input.replaceSubrange(mRange.range, with: "@\(item.value) ")
                                    focusRequestSeq += 1
                                } label: {
                                    HStack(spacing: 10) {
                                        VStack(alignment: .leading, spacing: 2) {
                                            Text(item.kind == "file" ? item.value : "@\(item.value)")
                                                .font(AppFont.font(.body, weight: .medium, design: .monospaced))
                                                .foregroundStyle(p.text)
                                                .lineLimit(1)
                                            if let d = item.description, !d.isEmpty, d != item.value {
                                                Text(d).font(AppFont.font(.caption)).foregroundStyle(p.mute).lineLimit(1)
                                            }
                                        }
                                        Spacer()
                                        Text(mentionLabel(item.kind))
                                            .font(AppFont.font(.caption, weight: .semibold))
                                            .foregroundStyle(p.text2)
                                            .fixedSize()
                                            .padding(.horizontal, 8).padding(.vertical, 3)
                                            .background(p.s1, in: Capsule())
                                    }
                                    .padding(.horizontal, 12).padding(.vertical, 6)
                                    .frame(maxWidth: .infinity, minHeight: platformMinHitTarget, alignment: .leading)
                                    .contentShape(Rectangle())
                                }
                                .buttonStyle(HubListRowButtonStyle(cornerRadius: 10))
                            }
                        }
                    }
                    .padding(6)
                }
                .frame(maxHeight: 220)
                .background(p.card, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
                .overlay(RoundedRectangle(cornerRadius: 16, style: .continuous).stroke(p.s2, lineWidth: 1))
                .shadow(color: .black.opacity(0.12), radius: 12, y: 4)
                .transition(.opacity.combined(with: .move(edge: .bottom)))
            }

            if !pendingAttachments.isEmpty {
                let imageIds = pendingAttachments.filter(\.isImage).map(\.id)
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 8) {
                        ForEach(pendingAttachments) { att in
                            let imgIdx = att.isImage ? ((imageIds.firstIndex(of: att.id) ?? -1) + 1) : 0
                            ZStack(alignment: .topTrailing) {
                                Group {
                                    if att.isImage, let img = att.previewImage {
                                        ZStack(alignment: .bottomLeading) {
                                            Image(platform: img)
                                                .resizable()
                                                .scaledToFill()
                                                .frame(width: 52, height: 52)
                                                .clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
                                                .overlay {
                                                    if att.uploading {
                                                        if let pct = att.progress, pct > 0, pct < 100 {
                                                            Text("\(Int(pct))%")
                                                                .font(AppFont.font(.caption, weight: .semibold))
                                                                .foregroundStyle(Color.white)
                                                                .padding(.horizontal, 4)
                                                                .padding(.vertical, 2)
                                                                .background(Color.black.opacity(0.64), in: RoundedRectangle(cornerRadius: 5, style: .continuous))
                                                        } else {
                                                            ProgressView().controlSize(platformInlineProgressControlSize)
                                                        }
                                                    } else if att.error != nil, att.uploadData != nil {
                                                        Button {
                                                            retryUpload(att.id)
                                                        } label: {
                                                            Image(systemName: "arrow.clockwise.circle.fill")
                                                                .font(AppFont.font(.cardTitle))
                                                                .foregroundStyle(p.danger, p.card)
                                                                .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)
                                                                .contentShape(Circle())
                                                        }
                                                        .buttonStyle(.plain)
                                                        .accessibilityLabel(hub.t("retryUpload"))
                                                        .help(hub.t("retryUpload"))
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
                                            }
                                        }
                                    } else {
                                        HStack(spacing: 6) {
                                            Image(systemName: att.error != nil ? "exclamationmark.triangle.fill" : "doc")
                                                .font(AppFont.font(.secondary))
                                                .foregroundStyle(att.error != nil ? p.danger : p.text2)
                                                .accessibilityHidden(true)
                                            Text(att.name)
                                                .font(AppFont.font(.secondary))
                                                .foregroundStyle(p.text)
                                                .lineLimit(1)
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
                                                Button {
                                                    retryUpload(att.id)
                                                } label: {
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
                                        .padding(.horizontal, 10).padding(.vertical, 8)
                                        .frame(maxWidth: min(fileChipMaxWidth, 260))
                                        .background(p.card, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                                        .accessibilityLabel(att.name)
                                        .accessibilityValue(att.error ?? "")
                                    }
                                }
                                .overlay(
                                    RoundedRectangle(cornerRadius: 12, style: .continuous)
                                        .stroke(att.error != nil ? p.danger : p.s2, lineWidth: 1)
                                )
                                Button {
                                    removePendingAttachment(att.id, imgIdx: imgIdx)
                                } label: {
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
                }
                .transition(.opacity.combined(with: .move(edge: .bottom)))
            }

            composerInputBar(hasContent: hasContent, hasUploading: hasUploading)
        }
        .animation(.easeOut(duration: 0.15), value: showSlashAC || showMentionAC)
        .animation(.easeOut(duration: 0.16), value: pendingAttachments.map(\.id))
        .frame(maxWidth: ChatThreadMetrics.maxContentWidth)
        .padding(.horizontal, ChatThreadMetrics.horizontalPadding(compact: compact, inSidebar: inDesktopSidebar))
        .padding(.top, inDesktopSidebar ? 8 : 6)
        .padding(.bottom, inDesktopSidebar ? 10 : 8)
        .frame(maxWidth: .infinity)
        .task(id: runtimeOverride?.id ?? botId) {
            pickerPresentTask?.cancel()
            pickerPresentTask = nil
            cancelAllUploadTasks()
            pendingAttachments = []
            mentions = []
            acDismissed = false
            showChatSettings = false
            showPhotoPicker = false
            showFileImporter = false
        }
        .onDisappear {
            pickerPresentTask?.cancel()
            pickerPresentTask = nil
            cancelAllUploadTasks()
        }
        .onChange(of: openSettingsTrigger) { _, n in
            if n > 0 {
                acDismissed = true
                showChatSettings = true
            }
        }
        .onChange(of: hub.pendingChatInsert?.seq, initial: true) { _, seq in
            guard onCustomSend == nil else { return }
            guard seq != nil, let insert = hub.pendingChatInsert, !insert.text.isEmpty else { return }
            if let targetBot = insert.botId, !targetBot.isEmpty, targetBot != botId { return }
            let needsSpace = !input.isEmpty && !(input.last?.isWhitespace ?? false)
            input += (needsSpace ? " " : "") + insert.text
            focusRequestSeq += 1
            hub.consumePendingChatInsert(seq: insert.seq)
        }
        .onChange(of: pendingDrop?.seq) { _, _ in
            if let urls = pendingDrop?.urls {
                importFileURLs(urls)
            }
        }
        #if os(iOS)
        .background {
            Color.clear
                .photosPicker(isPresented: $showPhotoPicker, selection: $selectedPhotoItems, maxSelectionCount: 5, matching: .images)
        }
        .onChange(of: selectedPhotoItems) { _, items in
            guard !items.isEmpty else { return }
            let picked = items
            selectedPhotoItems = []
            sendErr = ""
            let ts = Int(Date().timeIntervalSince1970)
            for (idx, item) in picked.enumerated() {
                Task {
                    guard let raw = try? await item.loadTransferable(type: Data.self) else {
                        sendErr = hub.t("uploadFailed")
                        return
                    }
                    let norm = await Task.detached(priority: .userInitiated) {
                        hubNormalizeWebImageData(raw, filename: "photo_\(ts)_\(idx).jpg", mimeType: "image/jpeg")
                    }.value
                    _ = enqueueUpload(data: norm.data, filename: norm.filename, mimeType: norm.mimeType, isImage: true)
                }
            }
        }
        #endif
        .background {
            Color.clear
                .fileImporter(isPresented: $showFileImporter, allowedContentTypes: [.item], allowsMultipleSelection: true) { result in
                    switch result {
                    case .success(let urls):
                        sendErr = ""
                        importFileURLs(urls)
                    case .failure(let err):
                        let nsErr = err as NSError
                        if nsErr.domain != NSCocoaErrorDomain || nsErr.code != NSUserCancelledError {
                            sendErr = errText(err, hub.t("uploadFailed"))
                        }
                    }
                }
        }
        .sensoryFeedback(.impact(weight: .light), trigger: sendFeedbackSeq)
        .sensoryFeedback(.impact(weight: .medium), trigger: stopFeedbackSeq)
    }

    @ViewBuilder
    private func composerInputBar(hasContent: Bool, hasUploading: Bool) -> some View {
        let effectiveHarness = effectiveHarnessId
        let botPerm = hub.clampPermissionMode(runtimeOverride?.permissionMode ?? currentBot?.permissionMode, harnessId: effectiveHarness)

        VStack(spacing: 4) {
            HubComposerTextView(
                text: $input,
                placeholder: placeholderOverride ?? hub.t("msgBotPh", ["name": name]),
                focusTrigger: focusRequestSeq,
                pendingCursorOffset: $pendingCursorOffset,
                canSubmit: { showStop || !hasUploading },
                onSubmit: {
                    if showStop {
                        interrupt()
                    } else {
                        submit()
                    }
                },
                onPasteAttachments: { urls, images, cursor in
                    if !urls.isEmpty { importFileURLs(urls) }
                    if !images.isEmpty { uploadPastedImages(images, atOffset: cursor) }
                }
            )
            .frame(maxWidth: .infinity, alignment: .leading)
            .onChange(of: input) { _, v in
                    acDismissed = false
                    if v.count > 8000 { input = String(v.prefix(8000)) }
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
                    } else {
                        mentions = []
                    }
                }

            HStack(alignment: .center, spacing: 6) {
                Menu {
                    if platformSupportsPhotoPicker {
                        Button {
                            schedulePickerPresentation { showPhotoPicker = true }
                        } label: { Label(hub.t("photoLibrary"), systemImage: "photo") }
                    }
                    Button {
                        schedulePickerPresentation { showFileImporter = true }
                    } label: { Label(hub.t("chooseFile"), systemImage: "doc") }
                    if clipboardHasAttachments {
                        Button { pasteFromClipboard() } label: { Label(hub.t("pasteClipboard"), systemImage: "doc.on.clipboard") }
                    }
                } label: {
                    Image(systemName: "plus")
                        .font(AppFont.font(.cardTitle, weight: .semibold))
                        .frame(width: platformMinHitTarget, height: platformMinHitTarget)
                        .contentShape(Circle())
                }
                .hubBorderlessMenu()
                .menuIndicator(.hidden)
                .composerInlineIconButton(onCard: inDesktopSidebar)
                .help(hub.t(platformSupportsPhotoPicker ? "attachFile" : "macChooseFileOrImage"))
                .accessibilityLabel(hub.t("attachFile"))

                Spacer(minLength: 6)

                if let fill = ringFillState {
                    ContextRingButton(fill: fill, session: currentBot?.session, botId: botId, inSidebar: inDesktopSidebar)
                }

                Button {
                    showChatSettings = true
                } label: {
                    let display = compactModelDisplay
                    HStack(spacing: 6) {
                        if !effectiveHarness.isEmpty {
                            HarnessIconView(id: effectiveHarness, size: 16)
                        }
                        Text(display.label)
                            .font(AppFont.font(.secondary, weight: .medium))
                            .foregroundStyle(p.text)
                            .lineLimit(1)
                            .truncationMode(.tail)
                            .layoutPriority(1)
                        if let lvl = display.thinkingLevel {
                            Text(hub.t("thinkingLevel_\(lvl)"))
                                .font(AppFont.font(.caption, weight: .medium))
                                .foregroundStyle(p.mute)
                                .fixedSize()
                        }
                        if botPerm == "plan" {
                            Text(hub.t("permMode_plan"))
                                .font(AppFont.font(.caption, weight: .medium))
                                .foregroundStyle(p.lilacInk)
                                .padding(.horizontal, 6)
                                .padding(.vertical, 2)
                                .background(p.lilac, in: Capsule())
                                .fixedSize()
                        }
                        Image(systemName: "chevron.down")
                            .font(AppFont.font(.caption, weight: .medium))
                            .foregroundStyle(p.mute)
                    }
                }
                .composerModelTriggerButton(onCard: inDesktopSidebar)
                .help(hub.t("chatSettings"))
                .accessibilityLabel(hub.t("chatSettings"))
                .accessibilityValue(compactModelDisplay.label)
                .accessibilityIdentifier("chat.composer.modelTrigger")
                .task(id: "\(effectiveHarness)|\(effectiveRawModel)") {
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

                Button {
                    showStop ? interrupt() : submit()
                } label: {
                    Image(systemName: showStop ? "stop.fill" : "arrow.up")
                        .font(AppFont.font(showStop ? .secondary : .cardTitle, weight: .bold))
                }
                .composerInlineSendButton(accent: showStop ? p.danger : pal.accent)
                .disabled(!showStop && (!hasContent || hasUploading || sending))
                .keyboardShortcut(.return, modifiers: .command)
                .accessibilityLabel(showStop ? hub.t("stopOutput") : hub.t("sendMsg"))
                .help(showStop ? hub.t("stopOutput") : hub.t("sendMsg"))
                .accessibilityIdentifier("chat.composer.send")
            }
            .dynamicTypeSize(...DynamicTypeSize.xxLarge)
            .padding(.horizontal, 10)
            .padding(.bottom, 8)
        }
        .contentShape(RoundedRectangle(cornerRadius: 24, style: .continuous))
        .onTapGesture { focusRequestSeq += 1 }
        .composerCardSurface(onCard: inDesktopSidebar)
        .hubDropAttachments(isTargeted: $composerDropTargeted) { urls in
            importFileURLs(urls)
        }
        .overlay {
            if composerDropTargeted {
                ZStack {
                    RoundedRectangle(cornerRadius: 24, style: .continuous)
                        .fill(p.card.opacity(0.94))
                    RoundedRectangle(cornerRadius: 24, style: .continuous)
                        .stroke(pal.accent, lineWidth: 1.5)
                    Text(hub.t("dropFilesHint"))
                        .font(AppFont.font(.body, weight: .medium))
                        .foregroundStyle(pal.accent)
                }
                .padding(2)
                .allowsHitTesting(false)
            }
        }
        .hubTrackPasteboardAttachments($clipboardHasAttachments)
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

    private func schedulePickerPresentation(_ present: @escaping @MainActor () -> Void) {
        pickerPresentTask?.cancel()
        pickerPresentTask = Task { @MainActor in
            try? await Task.sleep(for: .milliseconds(160))
            guard !Task.isCancelled else { return }
            present()
        }
    }

    private func pasteFromClipboard() {
        guard let (urls, images) = hubExtractPasteboardAttachments() else { return }
        if !urls.isEmpty { importFileURLs(urls) }
        if !images.isEmpty { uploadPastedImages(images, atOffset: nil) }
    }

    private func uploadPastedImages(_ images: [Data], atOffset: Int?) {
        let ts = Int(Date().timeIntervalSince1970)
        var cursor = atOffset
        for (idx, data) in images.enumerated() {
            let filename = "clipboard-\(ts)\(idx > 0 ? "-\(idx)" : "").png"
            cursor = enqueueUpload(data: data, filename: filename, mimeType: "image/png", isImage: true, atOffset: cursor)
        }
    }

    private func isConnectedToLocalHub() -> Bool {
        guard let host = URL(string: hub.baseURL)?.host?.lowercased() else { return false }
        return host == "127.0.0.1" || host == "localhost" || host == "::1"
    }

    private func workspaceRelativePath(for url: URL) -> String? {
        guard isConnectedToLocalHub(),
              let rawWs = currentBot?.workspace?.trimmingCharacters(in: .whitespacesAndNewlines),
              !rawWs.isEmpty else {
            return nil
        }
        let wsReal = URL(fileURLWithPath: rawWs).resolvingSymlinksInPath().standardizedFileURL.path
        let fileReal = url.resolvingSymlinksInPath().standardizedFileURL.path
        let prefix = wsReal.hasSuffix("/") ? wsReal : wsReal + "/"
        guard fileReal.hasPrefix(prefix) else { return nil }
        let rel = String(fileReal.dropFirst(prefix.count))
        guard !rel.isEmpty, !rel.hasPrefix(".git/"), rel != ".git" else { return nil }
        return rel
    }

    private func importFileURLs(_ urls: [URL]) {
        let tempRoot = FileManager.default.temporaryDirectory.standardizedFileURL.path
        for url in urls {
            if let vals = try? url.resourceValues(forKeys: [.isDirectoryKey]), vals.isDirectory == true {
                let accessed = url.startAccessingSecurityScopedResource()
                var collected: [(URL, String)] = []
                let rootName = url.lastPathComponent
                if let enumerator = FileManager.default.enumerator(
                    at: url,
                    includingPropertiesForKeys: [.isRegularFileKey],
                    options: [.skipsHiddenFiles]
                ) {
                    for case let child as URL in enumerator {
                        if collected.count >= 50 { break }
                        if let rv = try? child.resourceValues(forKeys: [.isRegularFileKey]), rv.isRegularFile == true {
                            let childRel = child.path.replacingOccurrences(of: url.path + "/", with: "")
                            let flatName = "\(rootName)__\(childRel.replacingOccurrences(of: "/", with: "__"))"
                            collected.append((child, flatName))
                        }
                    }
                }
                for (childURL, flatName) in collected {
                    importSingleFileURL(childURL, displayNameOverride: flatName, tempRoot: tempRoot)
                }
                if accessed { url.stopAccessingSecurityScopedResource() }
                continue
            }
            if let relPath = workspaceRelativePath(for: url) {
                let mention = "@\(relPath) "
                if input.isEmpty || input.last?.isWhitespace == true {
                    input += mention
                } else {
                    input += " " + mention
                }
                continue
            }
            importSingleFileURL(url, displayNameOverride: nil, tempRoot: tempRoot)
        }
    }

    private func importSingleFileURL(_ url: URL, displayNameOverride: String?, tempRoot: String) {
        let name = displayNameOverride ?? url.lastPathComponent
        let mime = UTType(filenameExtension: url.pathExtension)?.preferredMIMEType ?? "application/octet-stream"
        let isImg = mime.hasPrefix("image/")
        let maxBytes = Self.maxAttachmentBytes
        let isDropTemp = url.standardizedFileURL.path.hasPrefix(tempRoot)
            && url.deletingLastPathComponent().lastPathComponent.hasPrefix("hub-drop-")
        Task {
            let result: Result<(Data, String, String), Error> = await Task.detached(priority: .userInitiated) {
                let accessed = url.startAccessingSecurityScopedResource()
                defer {
                    if accessed { url.stopAccessingSecurityScopedResource() }
                    if isDropTemp {
                        try? FileManager.default.removeItem(at: url.deletingLastPathComponent())
                    }
                }
                if let vals = try? url.resourceValues(forKeys: [.fileSizeKey]),
                   let size = vals.fileSize,
                   size > maxBytes {
                    return .failure(HubError(message: L.t("uploadFailed")))
                }
                do {
                    let fh = try FileHandle(forReadingFrom: url)
                    defer { try? fh.close() }
                    let raw = try fh.read(upToCount: maxBytes + 1) ?? Data()
                    if raw.count > maxBytes {
                        return .failure(HubError(message: L.t("uploadFailed")))
                    }
                    if isImg {
                        let norm = hubNormalizeWebImageData(raw, filename: name, mimeType: mime)
                        return .success((norm.data, norm.filename, norm.mimeType))
                    }
                    return .success((raw, name, mime))
                } catch {
                    return .failure(error)
                }
            }.value
            switch result {
            case let .success((data, finalName, finalMime)):
                _ = enqueueUpload(data: data, filename: finalName, mimeType: finalMime, isImage: isImg)
            case let .failure(error):
                sendErr = errText(error, hub.t("uploadFailed"))
            }
        }
    }

    @MainActor
    private func cancelAllUploadTasks() {
        for task in uploadTasks.values {
            task.cancel()
        }
        uploadTasks.removeAll()
    }

    @MainActor
    private func removePendingAttachment(_ id: String, imgIdx: Int) {
        if let task = uploadTasks.removeValue(forKey: id) {
            task.cancel()
        }
        if let mediaId = pendingAttachments.first(where: { $0.id == id })?.media?.id {
            let targetBot = botId
            Task {
                await hub.deleteStagedAttachment(targetBot, attachmentId: mediaId)
            }
        }
        if imgIdx > 0 {
            input = removeImageTokenFromDraft(input, removedIndex: imgIdx)
        }
        pendingAttachments.removeAll { $0.id == id }
    }

    @MainActor
    private func retryUpload(_ localId: String) {
        guard let idx = pendingAttachments.firstIndex(where: { $0.id == localId }),
              let data = pendingAttachments[idx].uploadData else { return }
        let filename = pendingAttachments[idx].name
        let mimeType = pendingAttachments[idx].mimeType
        pendingAttachments[idx].uploading = true
        pendingAttachments[idx].progress = 0
        pendingAttachments[idx].error = nil
        startUploadTask(localId: localId, data: data, filename: filename, mimeType: mimeType)
    }

    @MainActor
    private func startUploadTask(localId: String, data: Data, filename: String, mimeType: String) {
        uploadTasks[localId]?.cancel()
        let targetBot = botId
        let task = Task {
            do {
                let res = try await hub.uploadAttachment(targetBot, data: data, filename: filename, mimeType: mimeType) { pct in
                    Task { @MainActor in
                        if let idx = pendingAttachments.firstIndex(where: { $0.id == localId }) {
                            pendingAttachments[idx].progress = pct
                        }
                    }
                }
                guard !Task.isCancelled else { return }
                await MainActor.run {
                    uploadTasks.removeValue(forKey: localId)
                    if let idx = pendingAttachments.firstIndex(where: { $0.id == localId }) {
                        pendingAttachments[idx].media = res.media
                        pendingAttachments[idx].uploading = false
                        pendingAttachments[idx].progress = 100
                        pendingAttachments[idx].error = nil
                    }
                }
            } catch {
                guard !Task.isCancelled else { return }
                await MainActor.run {
                    uploadTasks.removeValue(forKey: localId)
                    if let idx = pendingAttachments.firstIndex(where: { $0.id == localId }) {
                        pendingAttachments[idx].uploading = false
                        pendingAttachments[idx].progress = nil
                        pendingAttachments[idx].error = errText(error, hub.t("uploadFailed"))
                    }
                }
            }
        }
        uploadTasks[localId] = task
    }

    @MainActor
    @discardableResult
    private func enqueueUpload(data: Data, filename: String, mimeType: String, isImage: Bool, atOffset: Int? = nil) -> Int? {
        let localId = UUID().uuidString
        let nextImgIndex = pendingAttachments.filter(\.isImage).count + 1
        pendingAttachments.append(
            PendingAttachment(
                id: localId,
                name: filename,
                isImage: isImage,
                mimeType: mimeType,
                imageData: nil,
                uploadData: data,
                previewImage: nil,
                uploading: true,
                progress: 0
            )
        )
        var nextCursor = atOffset
        if isImage {
            if let atOffset {
                let res = insertImageTokenInDraftWithCursor(input, atUTF16Offset: atOffset, index: nextImgIndex)
                input = res.text
                pendingCursorOffset = res.nextOffset
                nextCursor = res.nextOffset
            } else {
                input = insertImageTokensIntoDraft(input, startIndex: nextImgIndex, count: 1)
                let end = (input as NSString).length
                pendingCursorOffset = end
                nextCursor = end
            }
        }
        if isImage {
            Task {
                let preview = await decodePlatformImage(from: data, maxPixelSize: 160)
                guard let preview else { return }
                await MainActor.run {
                    if let idx = pendingAttachments.firstIndex(where: { $0.id == localId }) {
                        pendingAttachments[idx].previewImage = preview
                    }
                }
            }
        }
        startUploadTask(localId: localId, data: data, filename: filename, mimeType: mimeType)
        return nextCursor
    }

    private func submit() {
        let hasUploading = pendingAttachments.contains { $0.uploading }
        guard !hasUploading, !sending else { return }
        let text = input
        let sentAttachments = pendingAttachments
        let readyMediaIds = sentAttachments.compactMap { (!$0.uploading && $0.error == nil) ? $0.media?.id : nil }
        let hasText = !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        guard hasText || !readyMediaIds.isEmpty else { return }
        input = ""
        pendingAttachments = []
        sendFeedbackSeq += 1
        onWillSend?()
        send(text, mediaIds: readyMediaIds, restore: true, restoreAttachments: sentAttachments)
    }

    private func send(_ raw: String, mediaIds: [String] = [], restore: Bool = false, restoreAttachments: [PendingAttachment] = []) {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty || !mediaIds.isEmpty else { return }
        sendErr = ""
        sending = true
        Task {
            do {
                if let onCustomSend {
                    try await onCustomSend(trimmed, mediaIds)
                } else {
                    try await hub.sendMessage(botId, trimmed, mediaIds: mediaIds)
                }
            } catch {
                let msg = errText(error, hub.t("sendFailed"))
                if !msg.hasSuffix("interrupted") {
                    if restore {
                        if input.isEmpty { input = raw }
                        if pendingAttachments.isEmpty && !restoreAttachments.isEmpty {
                            pendingAttachments = restoreAttachments
                        }
                    }
                    sendErr = msg
                }
            }
            sending = false
        }
    }

    private func interrupt() {
        stopFeedbackSeq += 1
        Task {
            do {
                if let onCustomStop {
                    try await onCustomStop()
                } else {
                    _ = try await hub.interruptBot(botId)
                }
            } catch { sendErr = errText(error, hub.t("stopFailed")) }
        }
    }
}
