import SwiftUI

enum MemoryKindConstants {
    static let all = ["fact", "preference", "rule", "decision", "reference", "profile", "procedure", "episode"]

    static func parseTags(_ raw: String) -> [String] {
        raw.components(separatedBy: CharacterSet(charactersIn: ",，")) // i18n:allow-cjk
            .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
            .filter { !$0.isEmpty }
    }

    static func rtrim(_ s: String) -> String {
        s.replacingOccurrences(of: "\\s+$", with: "", options: .regularExpression)
    }
}

struct MemoryChipButton: View {
    @Environment(\.palette) private var p
    var title: String
    var systemImage: String? = nil
    var bg: Color? = nil
    var fg: Color? = nil
    var prominent: Bool = false
    var disabled = false
    var action: () -> Void

    var body: some View {
        let button = Button(action: action) {
            HStack(spacing: 4) {
                if let systemImage {
                    Image(systemName: systemImage)
                }
                Text(title)
                    .lineLimit(1)
            }
            .foregroundStyle(disabled ? p.mute : (fg ?? (prominent ? p.onAccent : p.text)))
        }
        .controlSize(platformControlSize)
        .disabled(disabled)

        if prominent {
            button
                .buttonStyle(.borderedProminent)
                .tint(bg ?? p.accent)
        } else {
            button
                .buttonStyle(.bordered)
                .tint(bg ?? p.s1)
        }
    }
}

struct MemoryStatusFilterBar: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    var selection: String
    var statuses: [String]
    var candidateCount: Int
    var onSelect: (String) -> Void

    var body: some View {
        FlowLayout(spacing: 6) {
            ForEach(statuses, id: \.self) { st in
                let active = selection == st
                let isCandidate = st == "candidate"
                let label = statusLabel(st)
                if active {
                    Button {
                        onSelect(st)
                    } label: {
                        Text(label).lineLimit(1)
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(p.accent)
                    .hubProminentForeground()
                    .controlSize(platformControlSize)
                    .accessibilityAddTraits(.isSelected)
                } else {
                    Button {
                        onSelect(st)
                    } label: {
                        Text(label).lineLimit(1)
                    }
                    .buttonStyle(.bordered)
                    .tint(isCandidate && candidateCount > 0 ? p.lilacInk : nil)
                    .controlSize(platformControlSize)
                }
            }
        }
    }

    private func statusLabel(_ st: String) -> String {
        switch st {
        case "active": return hub.t("memStatusActive")
        case "candidate":
            return candidateCount > 0
                ? hub.t("memStatusCandidateCount", ["n": candidateCount])
                : hub.t("memStatusCandidate")
        case "superseded": return hub.t("memStatusSuperseded")
        case "archived": return hub.t("memStatusArchived")
        case "all": return hub.t("memStatusAll")
        default: return st
        }
    }
}

struct MemoryIndexEditorBlock: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    var title: String
    var doc: MemoryIndexDoc?
    @Binding var draft: String
    @Binding var touched: Bool
    @Binding var expanded: Bool
    var loading: Bool
    var saving: Bool
    var defaultMaxLines: Int = 100
    var onReload: () -> Void
    var onSave: () -> Void

    private var maxLines: Int {
        let m = doc?.maxLines ?? defaultMaxLines
        return m > 0 ? m : defaultMaxLines
    }

    private var currentLines: Int {
        if !touched, let serverLines = doc?.lines {
            return serverLines
        }
        if draft.isEmpty { return 0 }
        let stripped = draft.replacingOccurrences(of: "\\r?\\n$", with: "", options: .regularExpression)
        if stripped.isEmpty { return 0 }
        return stripped.split(omittingEmptySubsequences: false, whereSeparator: \.isNewline).count
    }

    private var isDirty: Bool {
        touched && MemoryKindConstants.rtrim(draft) != MemoryKindConstants.rtrim(doc?.content ?? "")
    }

    private var nearOrOverCap: Bool {
        currentLines >= maxLines
    }

    var body: some View {
        DisclosureGroup(isExpanded: $expanded) {
            VStack(alignment: .leading, spacing: 10) {
                if loading && doc == nil {
                    ProgressView().controlSize(platformProgressControlSize)
                } else {
                    TextField(
                        title,
                        text: Binding(
                            get: { draft },
                            set: {
                                guard $0 != draft else { return }
                                draft = $0
                                touched = true
                            }
                        ),
                        prompt: Text(hub.t("memIndexPh")),
                        axis: .vertical
                    )
                    .lineLimit(5...18)
                    .monoInput()
                    .labelsHidden()
                    .padding(.horizontal, 10)
                    .padding(.vertical, 8)
                    .background(p.s1, in: RoundedRectangle(cornerRadius: 10, style: .continuous))

                    if nearOrOverCap {
                        Text(hub.t("memIndexLimitHint"))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.busyInk)
                            .fixedSize(horizontal: false, vertical: true)
                    }

                    if let path = doc?.path, !path.isEmpty {
                        Text(path)
                            .font(AppFont.font(.caption, design: .monospaced))
                            .foregroundStyle(.secondary)
                            .lineLimit(1)
                            .truncationMode(.middle)
                    }

                    FlowLayout(spacing: 8) {
                        MemoryChipButton(
                            title: hub.t("refresh"),
                            systemImage: "arrow.clockwise",
                            disabled: loading || saving,
                            action: onReload
                        )
                        Button(action: onSave) {
                            HubLoadingLabel(loading: saving) { Text(hub.t("save")) }
                        }
                        .buttonStyle(.borderedProminent)
                        .tint(p.accent)
                        .hubProminentForeground(disabled: !isDirty || saving)
                        .controlSize(platformControlSize)
                        .disabled(!isDirty || saving)
                    }
                }
            }
            .padding(.top, 8)
        } label: {
            HStack(spacing: 8) {
                Text(title)
                    .font(AppFont.font(.body, weight: .medium))
                    .foregroundStyle(p.text)
                    .lineLimit(1)
                Spacer(minLength: 6)
                Tag(
                    text: hub.t("memIndexLines", ["lines": currentLines, "max": maxLines]),
                    bg: nearOrOverCap ? p.pink : p.s1,
                    fg: nearOrOverCap ? p.pinkInk : p.text2
                )
                .fixedSize()
            }
            .frame(minHeight: platformIsTouch ? platformMinHitTarget : 0)
        }
    }
}

struct MemoryEditorFormFields: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    @Binding var title: String
    @Binding var kind: String
    @Binding var text: String
    var tags: Binding<String>? = nil
    var why: Binding<String>? = nil
    @Binding var pin: Bool
    var daily: Binding<Bool>? = nil
    var contentPlaceholder: String
    var toggleTint: Color? = nil

    private var isDaily: Bool { daily?.wrappedValue == true }

    var body: some View {
        let kindOptions = MemoryKindConstants.all.map { ($0, localizedMemoryKind($0, hub: hub)) }
        VStack(alignment: .leading, spacing: 10) {
            if let daily {
                Toggle(hub.t("memDailyLabel"), isOn: daily)
                    .tint(toggleTint ?? p.sageInk)
            }

            if !isDaily {
                HubMenuPicker(title: hub.t("memType"), selection: $kind, options: kindOptions)

                HubFormField(label: hub.t("memTitleLabel")) {
                    TextField(hub.t("memTitleLabel"), text: $title, prompt: Text(hub.t("memTitlePh")))
                        .padding(.horizontal, 10)
                        .padding(.vertical, 7)
                        .frame(minHeight: platformIsTouch ? platformMinHitTarget : 0)
                        .background(p.s1, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                }
            }

            HubFormField(label: hub.t("memContentLabel")) {
                TextField(hub.t("memContentLabel"), text: $text, prompt: Text(contentPlaceholder), axis: .vertical)
                    .lineLimit(2...8)
                    .padding(.horizontal, 10)
                    .padding(.vertical, 7)
                    .frame(minHeight: platformIsTouch ? platformMinHitTarget : 0)
                    .background(p.s1, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
            }

            if !isDaily {
                if let why {
                    HubFormField(label: hub.t("memWhyLabel")) {
                        TextField(hub.t("memWhyLabel"), text: why, prompt: Text(hub.t("memWhyPh")), axis: .vertical)
                            .lineLimit(1...4)
                            .padding(.horizontal, 10)
                            .padding(.vertical, 7)
                            .frame(minHeight: platformIsTouch ? platformMinHitTarget : 0)
                            .background(p.s1, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                    }
                }

                if let tags {
                    HubFormField(label: hub.t("tagsPh")) {
                        TextField(hub.t("tagsPh"), text: tags, prompt: Text(hub.t("tagsPh")))
                            .padding(.horizontal, 10)
                            .padding(.vertical, 7)
                            .frame(minHeight: platformIsTouch ? platformMinHitTarget : 0)
                            .background(p.s1, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                    }
                }

                Toggle(hub.t("memPinLabel"), isOn: $pin)
                    .tint(toggleTint ?? p.sageInk)
            }
        }
    }
}
