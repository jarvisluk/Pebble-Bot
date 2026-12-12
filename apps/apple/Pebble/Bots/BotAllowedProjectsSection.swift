import SwiftUI

struct BotAllowedProjectsSection: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize

    @Binding var restrictProjects: Bool
    @Binding var selectedProjectIds: Set<String>
    var accent: Color

    @State private var expanded = false

    private struct ProjectChoice: Identifiable {
        var id: String
        var displayName: String
    }

    private var choices: [ProjectChoice] {
        var seen = Set<String>()
        var out: [ProjectChoice] = []
        for item in hub.projects {
            let id = item.config.id.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !id.isEmpty, seen.insert(id).inserted else { continue }
            out.append(ProjectChoice(id: id, displayName: item.config.displayName))
        }
        for id in selectedProjectIds.sorted() where !id.isEmpty && seen.insert(id).inserted {
            out.append(ProjectChoice(id: id, displayName: id))
        }
        return out
    }

    private var summaryText: String {
        if !restrictProjects {
            return hub.t("botAllowedProjectsAll")
        }
        return hub.t("botAllowedProjectsCount", ["n": selectedProjectIds.count])
    }

    var body: some View {
        Section {
            DisclosureGroup(isExpanded: $expanded) {
                VStack(alignment: .leading, spacing: 10) {
                    Toggle(hub.t("botAllowedProjectsSelected"), isOn: $restrictProjects)
                        .tint(p.sageInk)
                        .frame(minHeight: platformIsTouch ? platformMinHitTarget : 0)

                    if restrictProjects {
                        if hub.projectsLoading && choices.isEmpty {
                            ProgressView()
                                .controlSize(platformProgressControlSize)
                        } else if choices.isEmpty {
                            Text(hub.t("botAllowedProjectsEmpty"))
                                .font(AppFont.font(.secondary))
                                .foregroundStyle(p.mute)
                                .fixedSize(horizontal: false, vertical: true)
                        } else {
                            Rectangle().fill(p.s2).frame(height: 0.5)
                            ForEach(Array(choices.enumerated()), id: \.element.id) { idx, proj in
                                if idx > 0 {
                                    Rectangle().fill(p.s2).frame(height: 0.5)
                                }
                                Toggle(isOn: binding(for: proj.id)) {
                                    VStack(alignment: .leading, spacing: 2) {
                                        Text(proj.displayName)
                                            .font(AppFont.font(.body))
                                            .foregroundStyle(p.text)
                                            .lineLimit(dynamicTypeSize.isAccessibilitySize ? 2 : 1)
                                        if proj.displayName != proj.id {
                                            Text(proj.id)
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
                }
                .padding(.top, 8)
            } label: {
                LabeledContent(hub.t("botAllowedProjects")) {
                    Text(summaryText)
                        .foregroundStyle(p.text2)
                        .lineLimit(1)
                }
                .frame(minHeight: platformIsTouch ? platformMinHitTarget : 0, alignment: .leading)
            }
        } footer: {
            Text(hub.t("botAllowedProjectsHint"))
        }
        .task {
            guard hub.isConnected, hub.projectsSupported, hub.projects.isEmpty else { return }
            _ = try? await hub.refreshProjects(quiet: true)
        }
    }

    private func binding(for projectId: String) -> Binding<Bool> {
        Binding(
            get: { selectedProjectIds.contains(projectId) },
            set: { isOn in
                if isOn {
                    selectedProjectIds.insert(projectId)
                } else {
                    selectedProjectIds.remove(projectId)
                }
            }
        )
    }
}
