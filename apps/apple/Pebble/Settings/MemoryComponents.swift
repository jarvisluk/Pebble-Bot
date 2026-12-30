import SwiftUI
enum MemoryKindConstants {
    static let all = ["fact", "preference", "rule", "lesson", "decision", "reference", "profile", "procedure", "episode"]
    static func parseTags(_ raw: String) -> [String] {
        guard !raw.isEmpty else { return [] }
        var out: [String] = []
        let utf8 = raw.utf8
        var segStart = utf8.startIndex
        let end = utf8.endIndex
        @inline(__always) func appendTrimmed(_ loIn: String.Index, _ hiIn: String.Index) {
            var lo = loIn
            var hi = hiIn
            while lo < hi {
                let b = utf8[lo]
                if b == 0x20 || b == 0x09 || b == 0x0A || b == 0x0D || b == 0x0B || b == 0x0C {
                    lo = utf8.index(after: lo)
                } else if b >= 0x80 {
                    let s = raw[lo..<hi].trimmingCharacters(in: .whitespacesAndNewlines)
                    if !s.isEmpty { out.append(s) }
                    return
                } else {
                    break
                }
            }
            while hi > lo {
                let prev = utf8.index(before: hi)
                let b = utf8[prev]
                if b == 0x20 || b == 0x09 || b == 0x0A || b == 0x0D || b == 0x0B || b == 0x0C {
                    hi = prev
                } else if b >= 0x80 {
                    let s = raw[lo..<hi].trimmingCharacters(in: .whitespacesAndNewlines)
                    if !s.isEmpty { out.append(s) }
                    return
                } else {
                    break
                }
            }
            if lo < hi {
                out.append(String(raw[lo..<hi]))
            }
        }
        var idx = segStart
        while idx < end {
            let b = utf8[idx]
            if b == 0x2C { // ','
                appendTrimmed(segStart, idx)
                idx = utf8.index(after: idx)
                segStart = idx
            } else if b == 0xEF {
                // U+FF0C '，' (UTF-8: EF BC 8C) // i18n:allow-cjk
                let n1 = utf8.index(after: idx)
                if n1 < end && utf8[n1] == 0xBC {
                    let n2 = utf8.index(after: n1)
                    if n2 < end && utf8[n2] == 0x8C {
                        appendTrimmed(segStart, idx)
                        idx = utf8.index(after: n2)
                        segStart = idx
                        continue
                    }
                }
                idx = n1
            } else {
                idx = utf8.index(after: idx)
            }
        }
        if segStart < end {
            appendTrimmed(segStart, end)
        }
        return out
    }
    static func rtrim(_ s: String) -> String {
        var end = s.endIndex
        while end > s.startIndex {
            let prev = s.index(before: end)
            if s[prev].isWhitespace {
                end = prev
            } else {
                break
            }
        }
        return end == s.endIndex ? s : String(s[..<end])
    }
    static func lineCount(_ text: String) -> Int {
        guard !text.isEmpty else { return 0 }
        var end = text.endIndex
        if text.utf8.last == 0x0A {
            end = text.utf8.index(before: end)
            if end > text.utf8.startIndex, text.utf8[text.utf8.index(before: end)] == 0x0D {
                end = text.utf8.index(before: end)
            }
        }
        guard end > text.startIndex else { return 0 }
        var count = 1
        var idx = text.startIndex
        while idx < end {
            if text[idx].isNewline { count += 1 }
            idx = text.index(after: idx)
        }
        return count
    }
}
struct MemoryChipButton: View {
    @Environment(\.palette) private var p; var title: String; var systemImage: String? = nil; var bg: Color? = nil; var fg: Color? = nil; var prominent: Bool = false; var disabled = false; var action: () -> Void
    var body: some View {
        let button = Button(action: action) {
            HStack(spacing: 4) {
                if let systemImage { Image(systemName: systemImage) }
                Text(title).lineLimit(1)
            }.foregroundStyle(disabled ? p.mute : (fg ?? (prominent ? p.onAccent : p.text)))
        }
        .controlSize(platformControlSize).disabled(disabled)
        if prominent {
            button
                .buttonStyle(.borderedProminent).tint(bg ?? p.accent)
        } else {
            button
                .buttonStyle(.bordered).tint(bg ?? p.s1)
        }
    }
}
struct MemoryStatusFilterBar: View {
    @Environment(HubStore.self) private var hub; @Environment(\.palette) private var p; var selection: String; var statuses: [String]; var candidateCount: Int; var onSelect: (String) -> Void
    var body: some View {
        FlowLayout(spacing: 6) {
            ForEach(statuses, id: \.self) { st in
                let active = selection == st; let isCandidate = st == "candidate"; let label = statusLabel(st)
                if active {
                    Button { onSelect(st) } label: { Text(label).lineLimit(1) }
                    .buttonStyle(.borderedProminent).tint(p.accent).hubProminentForeground().controlSize(platformControlSize).accessibilityAddTraits(.isSelected)
                } else {
                    Button { onSelect(st) } label: { Text(label).lineLimit(1) }
                    .buttonStyle(.bordered).tint(isCandidate && candidateCount > 0 ? p.lilacInk : nil).controlSize(platformControlSize)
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
        case "superseded": return hub.t("memStatusSuperseded"); case "archived": return hub.t("memStatusArchived"); case "all": return hub.t("memStatusAll"); default: return st
        }
    }
}
struct MemoryIndexEditorBlock: View {
    @Environment(HubStore.self) private var hub; @Environment(\.palette) private var p
    var title: String; var doc: MemoryIndexDoc?
    @Binding var draft: String; @Binding var touched: Bool; @Binding var expanded: Bool; var loading: Bool; var saving: Bool; var defaultMaxLines: Int = 100; var onReload: () -> Void; var onSave: () -> Void; private var maxLines: Int { let m = doc?.maxLines ?? defaultMaxLines; return m > 0 ? m : defaultMaxLines }; private var currentLines: Int { if !touched, let serverLines = doc?.lines { return serverLines }; return MemoryKindConstants.lineCount(draft) }; private var isDirty: Bool { touched && MemoryKindConstants.rtrim(draft) != MemoryKindConstants.rtrim(doc?.content ?? "") }; private var nearOrOverCap: Bool { currentLines >= maxLines }
    var body: some View {
        DisclosureGroup(isExpanded: $expanded) {
            VStack(alignment: .leading, spacing: 10) {
                if loading && doc == nil { ProgressView().controlSize(platformProgressControlSize) } else {
                    HubMultilineTextEditor(
                        text: Binding(
                            get: { draft },
                            set: {
                                guard $0 != draft else { return }
                                draft = $0
                                touched = true
                            }
                        ),
                        placeholder: hub.t("memIndexPh"),
                        accessibilityLabel: title,
                        monospaced: true,
                        minHeight: 200,
                        maxHeight: 320
                    )
                    if nearOrOverCap { Text(hub.t("memIndexLimitHint")).font(AppFont.font(.caption)).foregroundStyle(p.busyInk).fixedSize(horizontal: false, vertical: true) }
                    if let path = doc?.path, !path.isEmpty { Text(path).font(AppFont.font(.caption, design: .monospaced)).foregroundStyle(.secondary).lineLimit(1).truncationMode(.middle) }
                    FlowLayout(spacing: 8) {
                        MemoryChipButton(title: hub.t("refresh"), systemImage: "arrow.clockwise", disabled: loading || saving, action: onReload)
                        Button(action: onSave) {
                            HubLoadingLabel(loading: saving) { Text(hub.t("save")) }
                        }
                        .buttonStyle(.borderedProminent).tint(p.accent).hubProminentForeground(disabled: !isDirty || saving).controlSize(platformControlSize)
                        .disabled(!isDirty || saving)
                    }
                }
            }.padding(.top, 8)
        } label: {
            HStack(spacing: 8) {
                Text(title).font(AppFont.font(.body, weight: .medium)).foregroundStyle(p.text).lineLimit(1)
                Spacer(minLength: 6)
                Tag(text: hub.t("memIndexLines", ["lines": currentLines, "max": maxLines]), bg: nearOrOverCap ? p.pink : p.s1, fg: nearOrOverCap ? p.pinkInk : p.text2).fixedSize()
            }.frame(minHeight: platformIsTouch ? platformMinHitTarget : 0)
        }
    }
}
struct MemoryEditorFormFields: View {
    @Environment(HubStore.self) private var hub; @Environment(\.palette) private var p; @Binding var title: String; @Binding var kind: String; @Binding var text: String; var tags: Binding<String>? = nil; var why: Binding<String>? = nil; @Binding var pin: Bool; var daily: Binding<Bool>? = nil; var contentPlaceholder: String; var toggleTint: Color? = nil; private var isDaily: Bool { daily?.wrappedValue == true }
    var body: some View {
        let kindOptions = MemoryKindConstants.all.map { ($0, localizedMemoryKind($0, hub: hub)) }
        VStack(alignment: .leading, spacing: 10) {
            if let daily { Toggle(hub.t("memDailyLabel"), isOn: daily).tint(toggleTint ?? p.sageInk) }
            if !isDaily { HubMenuPicker(title: hub.t("memType"), selection: $kind, options: kindOptions); HubFormField(label: hub.t("memTitleLabel")) { TextField(hub.t("memTitleLabel"), text: $title, prompt: Text(hub.t("memTitlePh"))) } }
            HubFormField(label: hub.t("memContentLabel")) { HubMultilineTextEditor(text: $text, placeholder: contentPlaceholder, accessibilityLabel: hub.t("memContentLabel"), minHeight: 96, maxHeight: 200) }
            if !isDaily { if let why { HubFormField(label: hub.t("memWhyLabel")) { HubMultilineTextEditor(text: why, placeholder: hub.t("memWhyPh"), accessibilityLabel: hub.t("memWhyLabel"), minHeight: 68, maxHeight: 132) } }; if let tags { HubFormField(label: hub.t("tagsPh")) { TextField(hub.t("tagsPh"), text: tags, prompt: Text(hub.t("tagsPh"))) } }; Toggle(hub.t("memPinLabel"), isOn: $pin).tint(toggleTint ?? p.sageInk) }
        }
    }
}
