import SwiftUI

private enum ProjectInspectMode: String, Hashable {
    case log
    case diff
}

struct ProjectHistoryDiffSheet: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    var item: ProjectItem
    var status: ProjectStatus?
    var onClose: () -> Void

    @State private var mode: ProjectInspectMode = .log
    @State private var selectedRef = ""
    @State private var commitLimit = 20
    @State private var commits: [ProjectLogEntry] = []
    @State private var logLoading = false
    @State private var logError = ""

    @State private var fromRef = ""
    @State private var toRef = ""
    @State private var diffResult: ProjectDiffResult? = nil
    @State private var diffLoading = false
    @State private var diffError = ""

    @State private var copiedNote = ""
    @State private var copyFeedbackSeq = 0

    private var refOptions: [(String, String)] {
        (status ?? hub.projectStatus(for: item.id))?.inspectableRefs ?? []
    }

    var body: some View {
        HubSheetScaffold(
            title: "\(item.config.displayName) · \(hub.t(mode == .log ? "projectHistoryTitle" : "projectDiffTitle"))",
            closeTitle: hub.t("close"),
            onClose: onClose
        ) {
            Form {
                if !copiedNote.isEmpty {
                    Section {
                        StatusText(text: copiedNote, error: false)
                    }
                }

                if mode == .log {
                    logControlsSection
                    logListSection
                } else {
                    diffControlsSection
                    diffContentSection
                }
            }
            .hubForm()
            .hubSafeAreaBar(edge: .top, fadeColor: p.page) {
                HubSegmentedPicker(
                    selection: $mode,
                    options: [
                        (.log, hub.t("projectHistoryTitle")),
                        (.diff, hub.t("projectDiffTitle")),
                    ]
                )
                .padding(.horizontal, 16)
                .padding(.vertical, 8)
            }
        }
        .task(id: item.id) {
            if status == nil {
                _ = try? await hub.refreshProjectStatus(id: item.id)
            }
            seedDefaultRefs()
            if !selectedRef.isEmpty {
                await loadLog()
            }
        }
        .onChange(of: selectedRef) { _, newRef in
            guard mode == .log, !newRef.isEmpty else { return }
            Task { await loadLog() }
        }
        .onChange(of: commitLimit) { _, _ in
            guard mode == .log, !selectedRef.isEmpty else { return }
            Task { await loadLog() }
        }
        .onChange(of: mode) { _, nextMode in
            copiedNote = ""
            if nextMode == .diff, diffResult == nil, !fromRef.isEmpty, !toRef.isEmpty {
                Task { await loadDiff() }
            } else if nextMode == .log, commits.isEmpty, !selectedRef.isEmpty {
                Task { await loadLog() }
            }
        }
        .sensoryFeedback(.success, trigger: copyFeedbackSeq)
    }

    private var logControlsSection: some View {
        Section {
            if !refOptions.isEmpty {
                HubMenuPicker(
                    title: hub.t("projectHistoryRefLabel"),
                    selection: $selectedRef,
                    options: refOptions
                )
            } else {
                HubFormField(label: hub.t("projectHistoryRefLabel")) {
                    TextField(hub.t("projectCheckoutRefPh"), text: $selectedRef)
                        .monoInput()
                }
            }

            HubMenuPicker(
                title: hub.t("projectHistoryCountLabel"),
                selection: $commitLimit,
                options: [
                    (20, hub.t("projectHistoryLimitLabel", ["n": 20])),
                    (50, hub.t("projectHistoryLimitLabel", ["n": 50])),
                    (100, hub.t("projectHistoryLimitLabel", ["n": 100])),
                ]
            )

            FlowLayout(spacing: 8) {
                Button {
                    Task { await loadLog() }
                } label: {
                    HubLoadingLabel(loading: logLoading) {
                        Label(hub.t("refresh"), systemImage: "arrow.clockwise")
                    }
                }
                .buttonStyle(.bordered)
                .controlSize(platformControlSize)
                .disabled(logLoading || selectedRef.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)

                if !selectedRef.isEmpty {
                    Button {
                        copyToClipboard(selectedRef)
                        copyFeedbackSeq += 1
                        copiedNote = hub.t("projectRefCopied")
                    } label: {
                        Label(hub.t("projectCopyRef"), systemImage: "doc.on.doc")
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                }
            }
        }
    }

    private var logListSection: some View {
        Section {
            if !logError.isEmpty {
                StatusText(text: logError)
            } else if logLoading && commits.isEmpty {
                HStack(spacing: 8) {
                    ProgressView().controlSize(platformInlineProgressControlSize)
                    Text(hub.t("loading"))
                        .font(AppFont.font(.secondary))
                        .foregroundStyle(p.mute)
                }
            } else if commits.isEmpty {
                Text(hub.t("projectHistoryEmpty"))
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.mute)
            } else {
                ForEach(commits) { commit in
                    VStack(alignment: .leading, spacing: 5) {
                        HStack(alignment: .top, spacing: 8) {
                            Text(commit.subject)
                                .font(AppFont.font(.body, weight: .medium))
                                .foregroundStyle(p.text)
                                .fixedSize(horizontal: false, vertical: true)
                            Spacer(minLength: 8)
                            Button {
                                copyToClipboard(commit.sha)
                                copyFeedbackSeq += 1
                                copiedNote = hub.t("projectShaCopied")
                            } label: {
                                Text(commit.displayShortSha)
                                    .font(AppFont.font(.caption, design: .monospaced))
                            }
                            .buttonStyle(.bordered)
                            .controlSize(platformControlSize)
                            .accessibilityLabel(hub.t("projectCopySha"))
                        }

                        HStack(spacing: 8) {
                            Text(commit.author)
                                .font(AppFont.font(.caption))
                                .foregroundStyle(p.text2)
                                .lineLimit(1)
                            Spacer()
                            let stamp = formatStamp(commit.date)
                            Text(stamp.isEmpty ? commit.date : stamp)
                                .font(AppFont.font(.caption))
                                .foregroundStyle(p.mute)
                        }
                    }
                    .padding(.vertical, 2)
                }
            }
        }
    }

    private var diffControlsSection: some View {
        Section {
            if !refOptions.isEmpty {
                HubMenuPicker(
                    title: hub.t("projectDiffFromLabel"),
                    selection: $fromRef,
                    options: refOptions
                )
                HubMenuPicker(
                    title: hub.t("projectDiffToLabel"),
                    selection: $toRef,
                    options: refOptions
                )
            } else {
                HubFormField(label: hub.t("projectDiffFromLabel")) {
                    TextField(hub.t("projectCheckoutRefPh"), text: $fromRef)
                        .monoInput()
                }
                HubFormField(label: hub.t("projectDiffToLabel")) {
                    TextField(hub.t("projectCheckoutRefPh"), text: $toRef)
                        .monoInput()
                }
            }

            FlowLayout(spacing: 8) {
                let diffDisabled = diffLoading
                    || fromRef.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                    || toRef.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                Button {
                    Task { await loadDiff() }
                } label: {
                    HubLoadingLabel(loading: diffLoading) {
                        Label(hub.t("projectDiffTitle"), systemImage: "arrow.left.arrow.right")
                    }
                }
                .buttonStyle(.borderedProminent)
                .tint(p.accent)
                .hubProminentForeground(disabled: diffDisabled)
                .controlSize(platformControlSize)
                .disabled(diffDisabled)

                Button {
                    let oldFrom = fromRef
                    fromRef = toRef
                    toRef = oldFrom
                    if !fromRef.isEmpty && !toRef.isEmpty {
                        Task { await loadDiff() }
                    }
                } label: {
                    Image(systemName: "arrow.up.arrow.down")
                }
                .buttonStyle(.bordered)
                .controlSize(platformControlSize)
                .accessibilityLabel(hub.t("projectSwapRefs"))
                .help(hub.t("projectSwapRefs"))
                .disabled(fromRef.isEmpty && toRef.isEmpty)
            }
        }
    }

    private var diffContentSection: some View {
        Section {
            if !diffError.isEmpty {
                StatusText(text: diffError)
            } else if diffLoading && diffResult == nil {
                HStack(spacing: 8) {
                    ProgressView().controlSize(platformInlineProgressControlSize)
                    Text(hub.t("loading"))
                        .font(AppFont.font(.secondary))
                        .foregroundStyle(p.mute)
                }
            } else if let diff = diffResult {
                let files = diff.files ?? []
                let patch = diff.patch ?? ""
                if files.isEmpty && patch.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                    Text(hub.t("projectDiffEmpty"))
                        .font(AppFont.font(.secondary))
                        .foregroundStyle(p.mute)
                } else {
                    if diff.truncated == true {
                        Label(hub.t("projectDiffTruncated"), systemImage: "exclamationmark.triangle.fill")
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.busyInk)
                    }

                    if !files.isEmpty {
                        VStack(alignment: .leading, spacing: 6) {
                            Text(hub.t("projectDiffFilesChanged", ["n": files.count]))
                                .font(AppFont.font(.caption, weight: .semibold))
                                .foregroundStyle(p.mute)

                            ForEach(files) { file in
                                HStack(spacing: 8) {
                                    if let st = file.status, !st.isEmpty {
                                        Tag(text: st, bg: p.s1, fg: p.text2)
                                    }
                                    Text(file.path)
                                        .font(AppFont.font(.caption, design: .monospaced))
                                        .foregroundStyle(p.text)
                                        .lineLimit(1)
                                        .truncationMode(.middle)
                                    Spacer(minLength: 6)
                                    HStack(spacing: 4) {
                                        if let add = file.additions, add > 0 {
                                            Text("+\(add)")
                                                .font(AppFont.font(.caption, design: .monospaced))
                                                .foregroundStyle(p.sageInk)
                                        }
                                        if let del = file.deletions, del > 0 {
                                            Text("-\(del)")
                                                .font(AppFont.font(.caption, design: .monospaced))
                                                .foregroundStyle(p.pinkInk)
                                        }
                                    }
                                }
                            }
                        }
                    }

                    if !patch.isEmpty {
                        ScrollView(.horizontal) {
                            LazyVStack(alignment: .leading, spacing: 1) {
                                ForEach(Array(patch.components(separatedBy: "\n").enumerated()), id: \.offset) { _, line in
                                    Text(line.isEmpty ? " " : line)
                                        .font(AppFont.font(.caption, design: .monospaced))
                                        .foregroundStyle(diffLineColor(line))
                                        .textSelection(.enabled)
                                        .frame(maxWidth: .infinity, alignment: .leading)
                                }
                            }
                            .padding(10)
                        }
                        .background(p.s1, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                    }
                }
            } else {
                Text(hub.t("projectDiffEmpty"))
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.mute)
            }
        }
    }

    private func diffLineColor(_ line: String) -> Color {
        if line.hasPrefix("+") && !line.hasPrefix("+++") {
            return p.sageInk
        }
        if line.hasPrefix("-") && !line.hasPrefix("---") {
            return p.pinkInk
        }
        if line.hasPrefix("@@") {
            return p.lilacInk
        }
        return p.text
    }

    private func seedDefaultRefs() {
        let refs = refOptions
        if selectedRef.isEmpty, let first = refs.first?.0 {
            selectedRef = first
        }
        if fromRef.isEmpty, let first = refs.first?.0 {
            fromRef = first
        }
        if toRef.isEmpty {
            if refs.count >= 2 {
                toRef = refs[1].0
            } else if let first = refs.first?.0 {
                toRef = first
            }
        }
    }

    private func loadLog() async {
        let target = selectedRef.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !target.isEmpty else { return }
        logError = ""
        logLoading = true
        defer { logLoading = false }
        do {
            let resp = try await hub.fetchProjectLog(id: item.id, ref: target, limit: commitLimit)
            commits = resp.commits ?? []
        } catch {
            logError = hub.projectErrorMessage(error)
        }
    }

    private func loadDiff() async {
        let f = fromRef.trimmingCharacters(in: .whitespacesAndNewlines)
        let t = toRef.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !f.isEmpty, !t.isEmpty else { return }
        diffError = ""
        diffLoading = true
        defer { diffLoading = false }
        do {
            diffResult = try await hub.fetchProjectDiff(id: item.id, from: f, to: t)
        } catch {
            diffError = hub.projectErrorMessage(error)
        }
    }
}
