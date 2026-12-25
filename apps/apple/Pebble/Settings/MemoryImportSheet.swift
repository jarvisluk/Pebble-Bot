import SwiftUI

struct MemoryImportSheet: View {
    @Environment(HubStore.self) var hub
    @Environment(\.dismiss) var dismiss
    @Environment(\.palette) var p
    @Environment(\.hubCompact) var compact

    var onMutated: () async -> Void
    var onToast: (String) -> Void

    @State private var step = 1
    @State private var source = "chatgpt"
    @State private var strategy = "append"
    @State private var raw = ""
    @State private var preview: MemoryImportPreviewResp?
    @State private var commitRes: MemoryImportCommitResp?
    @State private var busy = false
    @State private var err = ""

    private var sourceOptions: [(String, String)] {
        [
            ("chatgpt", hub.t("memImportSourceChatgpt")),
            ("claude", hub.t("memImportSourceClaude")),
            ("gemini", hub.t("memImportSourceGemini")),
            ("other", hub.t("memImportSourceOther")),
        ]
    }

    private var strategyOptions: [(String, String)] {
        [
            ("append", hub.t("memImportStrategyAppend")),
            ("merge", hub.t("memImportStrategyMerge")),
        ]
    }

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 14) {
                    HubOptionGrid(
                        selection: Binding(
                            get: { "\(step)" },
                            set: { next in
                                if let v = Int(next), v != 3 || preview != nil || commitRes != nil {
                                    step = v
                                }
                            }
                        ),
                        options: [
                            ("1", hub.t("memImportStep1")),
                            ("2", hub.t("memImportStep2")),
                            ("3", hub.t("memImportStep3")),
                        ],
                        columns: compact ? 2 : 3
                    )

                    Text(hub.t("memImportSafetyNote"))
                        .font(AppFont.font(.secondary))
                        .foregroundStyle(.secondary)

                    if step == 1 {
                        step1View
                    } else if step == 2 {
                        step2View
                    } else {
                        step3View
                    }

                    if !err.isEmpty {
                        Text(err)
                            .font(AppFont.font(.secondary))
                            .foregroundStyle(p.danger)
                    }
                }
                .padding(16)
            }
            .navigationTitle(hub.t("memImportTitle"))
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button(hub.t("close")) { dismiss() }
                }
            }
        }
    }

    private var step1View: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text(hub.t("memImportPromptTemplate"))
                .font(AppFont.font(.secondary, design: .monospaced))
                .foregroundStyle(p.text)
                .textSelection(.enabled)
                .padding(12)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(p.card)
                .clipShape(RoundedRectangle(cornerRadius: 10))

            HStack(spacing: 10) {
                Button {
                    copyToClipboard(hub.t("memImportPromptTemplate"))
                    onToast(hub.t("memImportPromptCopied"))
                } label: {
                    Text(hub.t("memImportCopyPrompt"))
                }
                .buttonStyle(.borderedProminent)
                .tint(p.accent)
                .hubProminentForeground(disabled: false)

                Button(hub.t("memImportNextBtn")) {
                    step = 2
                }
                .buttonStyle(.bordered)
                Spacer()
            }
        }
    }

    private var step2View: some View {
        VStack(alignment: .leading, spacing: 12) {
            HubOptionGrid(selection: $source, options: sourceOptions, columns: compact ? 2 : 4)
            HubOptionGrid(selection: $strategy, options: strategyOptions, columns: compact ? 1 : 2)

            Text(hub.t(strategy == "append" ? "memImportStrategyAppendDesc" : "memImportStrategyMergeDesc"))
                .font(AppFont.font(.secondary))
                .foregroundStyle(.secondary)

            Text(hub.t("memImportPasteLabel"))
                .font(AppFont.font(.secondary, weight: .semibold))
                .foregroundStyle(p.text)

            HubMultilineTextEditor(
                text: $raw,
                placeholder: hub.t("memImportPastePh"),
                accessibilityLabel: hub.t("memImportPasteLabel"),
                monospaced: true,
                minHeight: 160,
                maxHeight: 260
            )

            HStack(spacing: 10) {
                Button(hub.t("memImportBackBtn")) {
                    step = 1
                }
                .buttonStyle(.bordered)
                .disabled(busy)

                Button {
                    Task { await runPreview() }
                } label: {
                    HubLoadingLabel(loading: busy) {
                        Text(hub.t("memImportPreviewBtn"))
                    }
                }
                .buttonStyle(.borderedProminent)
                .tint(p.accent)
                .hubProminentForeground(disabled: busy)
                .disabled(busy)
                Spacer()
            }
        }
    }

    private var step3View: some View {
        VStack(alignment: .leading, spacing: 12) {
            if let counts = preview?.counts {
                Text(hub.t("memImportSummary", [
                    "parsed": counts.parsed,
                    "add": counts.add,
                    "duplicate": counts.duplicate,
                    "blocked": counts.blocked,
                ]))
                .font(AppFont.font(.secondary))
                .foregroundStyle(.secondary)
            }

            if commitRes?.fallbackUsed == true {
                Text(hub.t("memImportFallbackHint"))
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.danger)
            }

            if let c = commitRes {
                VStack(alignment: .leading, spacing: 4) {
                    Text(hub.t("memImportCommitted", [
                        "imported": c.imported ?? 0,
                        "skipped": c.skipped ?? 0,
                        "blocked": c.blocked ?? 0,
                    ]))
                    .font(AppFont.font(.body, weight: .semibold))
                    .foregroundStyle(p.sageInk)
                    if let snap = c.snapshotId, !snap.isEmpty {
                        Text(hub.t("memImportSnapshotLabel", ["id": snap]))
                            .font(AppFont.font(.caption, design: .monospaced))
                            .foregroundStyle(.secondary)
                    }
                }
            }

            let items = preview?.items ?? []
            if items.isEmpty {
                Text(hub.t("memImportNoItemsToImport"))
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(.secondary)
            } else {
                VStack(alignment: .leading, spacing: 8) {
                    ForEach(items) { it in
                        VStack(alignment: .leading, spacing: 4) {
                            HStack {
                                Text("[\(localizedMemoryKind(it.kind, hub: hub))] \(it.title)")
                                    .font(AppFont.font(.secondary, weight: .semibold))
                                    .foregroundStyle(p.text)
                                Spacer()
                                let labelKey = it.action == "add" ? "memImportStatusAdd" : (it.action == "blocked" ? "memImportStatusBlocked" : "memImportStatusDuplicate")
                                let badgeColor: Color = it.action == "add" ? p.sageInk : (it.action == "blocked" ? p.danger : .secondary)
                                let badgeText = (it.action == "blocked" && !(it.secretKind ?? "").isEmpty)
                                    ? "\(hub.t(labelKey)) (\(it.secretKind ?? ""))"
                                    : hub.t(labelKey)
                                Text(badgeText)
                                    .font(AppFont.font(.caption, weight: .medium))
                                    .foregroundStyle(badgeColor)
                            }
                            Text(it.action == "blocked" ? hub.t("memImportBlockedHint") : it.text)
                                .font(AppFont.font(.caption))
                                .foregroundStyle(.secondary)
                                .lineLimit(3)
                        }
                        .padding(10)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .background(p.card)
                        .clipShape(RoundedRectangle(cornerRadius: 8))
                    }
                }
            }

            HStack(spacing: 10) {
                if commitRes == nil {
                    Button(hub.t("memImportBackBtn")) {
                        step = 2
                    }
                    .buttonStyle(.bordered)
                    .disabled(busy)

                    Button {
                        Task { await runCommit() }
                    } label: {
                        HubLoadingLabel(loading: busy) {
                            Text(hub.t("memImportCommitBtn"))
                        }
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(p.accent)
                    .hubProminentForeground(disabled: busy || (preview?.counts?.add ?? 0) == 0)
                    .disabled(busy || (preview?.counts?.add ?? 0) == 0)
                } else {
                    if let snap = commitRes?.snapshotId, !snap.isEmpty {
                        Button(hub.t("memImportRollbackBtn")) {
                            Task { await runRollback(snap) }
                        }
                        .buttonStyle(.bordered)
                        .disabled(busy)
                    }
                    Button(hub.t("memImportDoneBtn")) {
                        dismiss()
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(p.accent)
                    .hubProminentForeground(disabled: false)
                }
                Spacer()
            }
        }
    }

    private func runPreview() async {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else {
            err = hub.t("memImportEmptyErr")
            return
        }
        busy = true
        err = ""
        commitRes = nil
        defer { busy = false }
        do {
            preview = try await hub.previewMemoryImport(raw: trimmed, source: source, strategy: strategy, scope: "global")
            step = 3
        } catch {
            err = errText(error, hub.t("opFailed"))
        }
    }

    private func runCommit() async {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        busy = true
        err = ""
        defer { busy = false }
        do {
            let res = try await hub.commitMemoryImport(raw: trimmed, source: source, strategy: strategy, scope: "global")
            commitRes = res
            onToast(hub.t("memImportCommitted", [
                "imported": res.imported ?? 0,
                "skipped": res.skipped ?? 0,
                "blocked": res.blocked ?? 0,
            ]))
            await onMutated()
        } catch {
            err = errText(error, hub.t("opFailed"))
        }
    }

    private func runRollback(_ snapshotId: String) async {
        busy = true
        err = ""
        defer { busy = false }
        do {
            let res = try await hub.rollbackMemoryImport(snapshotId: snapshotId)
            commitRes = nil
            preview = nil
            step = 2
            onToast(hub.t("memImportRolledBack", ["removed": res.removed ?? 0]))
            await onMutated()
        } catch {
            err = errText(error, hub.t("opFailed"))
        }
    }
}
