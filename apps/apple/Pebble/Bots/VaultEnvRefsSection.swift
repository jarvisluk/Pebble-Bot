import SwiftUI

struct VaultEnvRefsSection: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize
    @Binding var selectedRefs: [String]
    @State private var expanded = false

    private struct EnvChoice: Identifiable {
        var id: String
        var title: String
        var subtitle: String
    }

    private var normalizedSelected: [String] {
        normalizeVaultEnvRefs(selectedRefs)
    }

    private var choices: [EnvChoice] {
        var seen = Set<String>()
        var out: [EnvChoice] = []
        for item in hub.vaultItems where item.kind == "system_key" && (item.subkind ?? "") == "api_env" {
            let id = item.id.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !id.isEmpty, seen.insert(id).inserted else { continue }
            let keys = (item.envKeys ?? []).joined(separator: ", ")
            let title = item.title.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? id : item.title
            out.append(EnvChoice(id: id, title: title, subtitle: keys))
        }
        for ref in normalizedSelected where seen.insert(ref).inserted {
            out.append(EnvChoice(id: ref, title: ref, subtitle: ""))
        }
        return out
    }

    private var summaryText: String {
        let count = normalizedSelected.count
        if count == 0 { return "0" }
        return hub.t("envRefsCount", ["n": count])
    }

    var body: some View {
        Section {
            DisclosureGroup(isExpanded: $expanded) {
                VStack(alignment: .leading, spacing: 10) {
                    if hub.vaultLoading && choices.isEmpty {
                        ProgressView().controlSize(platformProgressControlSize)
                    } else if choices.isEmpty {
                        Text(hub.t("envRefsEmpty"))
                            .font(AppFont.font(.secondary))
                            .foregroundStyle(p.mute)
                            .fixedSize(horizontal: false, vertical: true)
                    } else {
                        ForEach(Array(choices.enumerated()), id: \.element.id) { idx, item in
                            if idx > 0 { Rectangle().fill(p.s2).frame(height: 0.5) }
                            Toggle(isOn: binding(for: item.id)) {
                                VStack(alignment: .leading, spacing: 2) {
                                    Text(item.title)
                                        .font(AppFont.font(.body))
                                        .foregroundStyle(p.text)
                                        .lineLimit(dynamicTypeSize.isAccessibilitySize ? 2 : 1)
                                    if !item.subtitle.isEmpty {
                                        Text(item.subtitle)
                                            .font(AppFont.font(.caption, design: .monospaced))
                                            .foregroundStyle(p.mute)
                                            .lineLimit(dynamicTypeSize.isAccessibilitySize ? 2 : 1)
                                    }
                                }
                            }
                            .tint(p.sageInk)
                            .frame(minHeight: platformIsTouch ? platformMinHitTarget : 0)
                        }
                    }
                }
                .padding(.top, 8)
            } label: {
                LabeledContent(hub.t("envRefsLabel")) {
                    Text(summaryText).foregroundStyle(p.text2).lineLimit(1)
                }
                .frame(minHeight: platformIsTouch ? platformMinHitTarget : 0, alignment: .leading)
            }
        } footer: {
            Text(hub.t("envRefsHint"))
        }
        .task {
            guard hub.isConnected, hub.vaultSupported, hub.vaultItems.isEmpty else { return }
            await hub.refreshVault(quiet: true)
        }
    }

    private func binding(for refId: String) -> Binding<Bool> {
        Binding(
            get: { normalizedSelected.contains(refId) },
            set: { isOn in
                var cur = normalizedSelected
                if isOn {
                    if !cur.contains(refId) { cur.append(refId) }
                } else {
                    cur.removeAll { $0 == refId }
                }
                selectedRefs = cur
            }
        )
    }
}
