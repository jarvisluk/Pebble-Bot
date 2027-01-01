import Foundation; import SwiftUI
extension HubStore {
    private static let draftStoragePrefix = "pebble.chatDrafts.v1."; nonisolated private static let maxPersistedDrafts = 100; static func botDraftKey(_ botId: String) -> String { let trimmed = botId.trimmingCharacters(in: .whitespacesAndNewlines); return trimmed.isEmpty ? "" : "bot:\(trimmed)" }; static func taskDraftKey(_ taskId: String) -> String { let trimmed = taskId.trimmingCharacters(in: .whitespacesAndNewlines); return trimmed.isEmpty ? "" : "task:\(trimmed)" }; static func rippleDraftKey(_ rippleId: String) -> String { let trimmed = rippleId.trimmingCharacters(in: .whitespacesAndNewlines); return trimmed.isEmpty ? "" : "ripple:\(trimmed)" }
    private var activeDraftScope: String {
        if let sid = activeServerId?.trimmingCharacters(in: .whitespacesAndNewlines), !sid.isEmpty { return sid }; let url = baseURL.trimmingCharacters(in: .whitespacesAndNewlines); return url.isEmpty ? "default" : url
    }
    private var draftStorageKey: String { Self.draftStoragePrefix + activeDraftScope }
    func ensureChatDraftsLoaded() {
        let scope = activeDraftScope; guard chatDraftLoadedScope != scope else { return }; chatDraftLoadedScope = scope; chatDraftPersistTask?.cancel(); chatDraftPersistTask = nil; chatDraftAttachments = [:]; chatDraftPendingForwards = [:]; resetComposerSessionsForScopeChange()
        if !ephemeralPrefs, let dict = UserDefaults.standard.dictionary(forKey: draftStorageKey) as? [String: String] {
            chatDrafts = dict.filter { !$0.key.isEmpty && !$0.value.isEmpty }
        } else { chatDrafts = [:] }
        for (key, ch) in draftChannels {
            let next = chatDrafts[key] ?? ""; if ch.rippleText != next { ch.rippleText = next }; if ch.pendingForward != nil { ch.pendingForward = nil }; ch.externalRevision += 1
        }
    }
    func chatDraft(for key: String) -> String {
        guard !key.isEmpty else { return "" }; ensureChatDraftsLoaded(); return chatDrafts[key] ?? ""
    }
    func setChatDraft(_ text: String, for key: String, external: Bool = false) {
        guard !key.isEmpty else { return }; ensureChatDraftsLoaded(); let prev = chatDrafts[key] ?? ""; if prev == text { return }; if text.isEmpty { chatDrafts.removeValue(forKey: key) } else { chatDrafts[key] = text }
        if let ch = draftChannels[key] {
            if key.hasPrefix("ripple:"), ch.rippleText != text { ch.rippleText = text }; if external { ch.externalRevision += 1 }
        }
        scheduleChatDraftPersist()
    }
    func chatDraftBinding(for key: String) -> Binding<String> {
        Binding(
            get: {
                guard !key.isEmpty else { return "" }; return self.draftChannel(key).rippleText
            },
            set: { self.setChatDraft($0, for: key) }
        )
    }
    func chatDraftAttachments(for key: String) -> [PendingAttachment] {
        guard !key.isEmpty else { return [] }; ensureChatDraftsLoaded(); return chatDraftAttachments[key] ?? []
    }
    func setChatDraftAttachments(_ items: [PendingAttachment], for key: String) {
        guard !key.isEmpty else { return }; ensureChatDraftsLoaded(); if items.isEmpty { chatDraftAttachments.removeValue(forKey: key) } else { chatDraftAttachments[key] = items }
    }
    func chatDraftPendingForward(for key: String) -> PendingForward? {
        guard !key.isEmpty else { return nil }; ensureChatDraftsLoaded(); return chatDraftPendingForwards[key]
    }
    func setChatDraftPendingForward(_ forward: PendingForward?, for key: String) {
        guard !key.isEmpty else { return }; ensureChatDraftsLoaded()
        if let forward {
            chatDraftPendingForwards[key] = forward
        } else {
            chatDraftPendingForwards.removeValue(forKey: key)
        }
        if let ch = draftChannels[key], ch.pendingForward != forward {
            ch.pendingForward = forward
        }
    }
    func composerSession(for key: String) -> HubComposerSession {
        ensureChatDraftsLoaded()
        let resolved = key.isEmpty ? "__ephemeral__" : key
        if let existing = composerSessions[resolved] { return existing }
        let created = HubComposerSession()
        if !key.isEmpty, let existingAttachments = chatDraftAttachments[key], !existingAttachments.isEmpty {
            created.pendingAttachments = existingAttachments
        }
        composerSessions[resolved] = created
        return created
    }
    func pruneIdleComposerSessions(keeping activeKey: String? = nil) {
        for (key, session) in composerSessions where key != activeKey && session.isIdleAndEmpty {
            composerSessions.removeValue(forKey: key)
        }
    }
    private func resetComposerSessionsForScopeChange() {
        for session in composerSessions.values {
            session.cancelAllTasks()
            session.pendingAttachments.removeAll()
            session.voicePolishAnchor = nil
        }
        composerSessions.removeAll()
    }
    func clearChatDraft(for key: String) {
        guard !key.isEmpty else { return }; ensureChatDraftsLoaded(); let removedText = chatDrafts.removeValue(forKey: key) != nil; chatDraftAttachments.removeValue(forKey: key); chatDraftPendingForwards.removeValue(forKey: key)
        if let session = composerSessions[key] {
            session.cancelAllTasks()
            session.pendingAttachments.removeAll()
            session.voicePolishAnchor = nil
        }
        if let ch = draftChannels[key] {
            if !ch.rippleText.isEmpty { ch.rippleText = "" }; if ch.pendingForward != nil { ch.pendingForward = nil }; ch.externalRevision += 1
        }
        if removedText { scheduleChatDraftPersist() }
    }
    private func scheduleChatDraftPersist() {
        guard !ephemeralPrefs else { return }; let storageKey = draftStorageKey; let snapshot = chatDrafts; chatDraftPersistTask?.cancel()
        chatDraftPersistTask = Task { @MainActor in
            try? await Task.sleep(nanoseconds: 600_000_000); guard !Task.isCancelled else { return }
            await Task.detached(priority: .utility) {
                Self.writeDraftSnapshot(snapshot, forKey: storageKey)
            }.value
        }
    }
    nonisolated static func writeDraftSnapshot(_ snapshot: [String: String], forKey storageKey: String) {
        let maxChars = PastedTextAttachmentPolicy.draftPersistMaxChars
        let filtered = snapshot.filter { key, value in
            guard !key.isEmpty, !value.isEmpty else { return false }
            return value.utf8.count <= maxChars || value.count <= maxChars
        }
        if filtered.isEmpty { UserDefaults.standard.removeObject(forKey: storageKey); return }; let capped: [String: String]
        if filtered.count > maxPersistedDrafts {
            let keys = filtered.keys.sorted().suffix(maxPersistedDrafts)
            capped = Dictionary(uniqueKeysWithValues: keys.compactMap { k in
                filtered[k].map { (k, $0) }
            })
        } else { capped = filtered }
        UserDefaults.standard.set(capped, forKey: storageKey)
    }

    func startComposerAttachmentUpload(
        botId: String,
        draftKey: String,
        localId: String,
        data: Data,
        filename: String,
        mimeType: String
    ) {
        let session = composerSession(for: draftKey)
        session.uploadTasks[localId]?.cancel()
        session.inFlightUploads[localId]?.cancel()
        let targetBot = botId
        let uploadTask = Task<InboundAttachmentResponse, Error> {
            try await self.uploadAttachment(targetBot, data: data, filename: filename, mimeType: mimeType) { pct in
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
                        if !draftKey.isEmpty { self.setChatDraftAttachments(session.pendingAttachments, for: draftKey) }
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
                        session.pendingAttachments[idx].error = errText(error, self.t("uploadFailed"))
                        if !draftKey.isEmpty { self.setChatDraftAttachments(session.pendingAttachments, for: draftKey) }
                    }
                }
            }
        }
        session.uploadTasks[localId] = task
    }

    func moveComposerImageAttachment(payload: HubComposerImageDragPayload, toTargetBotId targetBotId: String) {
        let trimmedTarget = targetBotId.trimmingCharacters(in: .whitespacesAndNewlines)
        guard payload.canDropOnBot(targetBotId: trimmedTarget),
              let targetBot = bot(for: trimmedTarget) else {
            return
        }
        let sourceSession = composerSession(for: payload.sourceDraftKey)
        guard let sourceAtt = sourceSession.pendingAttachments.first(where: { $0.id == payload.attachmentId }),
              sourceAtt.isImage else {
            return
        }
        if let rawData = (sourceAtt.uploadData?.isEmpty == false ? sourceAtt.uploadData : nil)
            ?? (sourceAtt.imageData?.isEmpty == false ? sourceAtt.imageData : nil) {
            commitComposerImageMove(
                payload: payload,
                targetBot: targetBot,
                rawData: rawData
            )
            return
        }
        guard let remoteURL = sourceAtt.media?.url, !remoteURL.isEmpty else { return }
        Task { @MainActor [weak self] in
            guard let self else { return }
            guard let fetched = try? await self.fetchMediaData(remoteURL), !fetched.isEmpty else { return }
            self.commitComposerImageMove(
                payload: payload,
                targetBot: targetBot,
                rawData: fetched
            )
        }
    }

    private func commitComposerImageMove(
        payload: HubComposerImageDragPayload,
        targetBot: BotStatus,
        rawData: Data
    ) {
        let sourceSession = composerSession(for: payload.sourceDraftKey)
        let targetDraftKey = Self.botDraftKey(targetBot.id)
        let targetSession = composerSession(for: targetDraftKey)

        let sourceItems = sourceSession.pendingAttachments.map {
            HubComposerAttachmentTransferPlanner.StagedDraftItem(
                id: $0.id,
                name: $0.name,
                isImage: $0.isImage,
                mimeType: $0.mimeType,
                hasOriginalData: ($0.uploadData?.isEmpty == false) || ($0.imageData?.isEmpty == false),
                hasRemoteMedia: !($0.media?.url.isEmpty ?? true)
            )
        }
        let targetItems = targetSession.pendingAttachments.map {
            HubComposerAttachmentTransferPlanner.StagedDraftItem(
                id: $0.id,
                name: $0.name,
                isImage: $0.isImage,
                mimeType: $0.mimeType,
                hasOriginalData: ($0.uploadData?.isEmpty == false) || ($0.imageData?.isEmpty == false),
                hasRemoteMedia: !($0.media?.url.isEmpty ?? true)
            )
        }
        guard let plan = HubComposerAttachmentTransferPlanner.planCrossBotMove(
            sourceBotId: payload.sourceBotId,
            sourceDraftKey: payload.sourceDraftKey,
            targetBotId: targetBot.id,
            attachmentId: payload.attachmentId,
            sourceItems: sourceItems,
            targetItems: targetItems,
            sourceDraftText: chatDraft(for: payload.sourceDraftKey),
            targetDraftText: chatDraft(for: targetDraftKey)
        ),
        let sourceAtt = sourceSession.pendingAttachments.first(where: { $0.id == payload.attachmentId }) else {
            return
        }

        // 1. Remove from source session and clean up bot-scoped server staged upload if present.
        sourceSession.cancelTasks(for: sourceAtt.id)
        if let oldMediaId = sourceAtt.media?.id, !oldMediaId.isEmpty {
            let oldBotId = payload.sourceBotId
            Task { await self.deleteStagedAttachment(oldBotId, attachmentId: oldMediaId) }
        }
        sourceSession.pendingAttachments.removeAll { $0.id == sourceAtt.id }
        setChatDraftAttachments(sourceSession.pendingAttachments, for: payload.sourceDraftKey)
        setChatDraft(plan.updatedSourceDraft, for: payload.sourceDraftKey, external: true)

        // 2. Append to target bot composer session and start upload scoped to targetBot.
        let newLocalId = UUID().uuidString
        let preview = sourceAtt.previewImage ?? hubDecodePreviewImageSync(from: rawData, maxPixelSize: 160)
        let movedAttachment = PendingAttachment(
            id: newLocalId,
            name: sourceAtt.name,
            isImage: true,
            mimeType: sourceAtt.mimeType,
            media: nil,
            imageData: sourceAtt.imageData,
            uploadData: rawData,
            previewImage: preview,
            uploading: true,
            progress: 0,
            error: nil
        )
        targetSession.pendingAttachments.append(movedAttachment)
        setChatDraftAttachments(targetSession.pendingAttachments, for: targetDraftKey)
        setChatDraft(plan.updatedTargetDraft, for: targetDraftKey, external: true)
        startComposerAttachmentUpload(
            botId: targetBot.id,
            draftKey: targetDraftKey,
            localId: newLocalId,
            data: rawData,
            filename: sourceAtt.name,
            mimeType: sourceAtt.mimeType
        )
        showToast(t("composerImageMovedToBot", ["name": targetBot.displayName]))
    }
}
