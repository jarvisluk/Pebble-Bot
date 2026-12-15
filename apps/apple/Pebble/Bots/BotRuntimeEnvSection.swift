import SwiftUI

struct BotRuntimeEnvSection: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    var botId: String
    @Binding var requiresBinsText: String
    @Binding var setupCommand: String
    @State private var expanded = false
    @State private var preflight: RuntimePreflightResult?
    @State private var bootstrapping = false
    @State private var bootErr = ""
    @State private var bootDone = false

    private var statusSummary: (text: String, color: Color)? {
        guard let pf = preflight else { return nil }
        if pf.ready { return (hub.t("runtimePreflightReady"), p.sageInk) }
        if let missing = pf.missingBins, !missing.isEmpty {
            return (hub.t("runtimePreflightMissingBins", ["bins": missing.joined(separator: ", ")]), p.danger)
        }
        if let missing = pf.missingEnvRefs, !missing.isEmpty {
            return (hub.t("runtimePreflightMissingEnv", ["refs": missing.joined(separator: ", ")]), p.danger)
        }
        return (hub.t("runtimePreflightBootstrapPending"), p.busyInk)
    }

    private var canBootstrap: Bool {
        !setupCommand.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || !(preflight?.effectiveSetupCommand ?? "").isEmpty
    }

    var body: some View {
        Section {
            DisclosureGroup(isExpanded: $expanded) {
                VStack(alignment: .leading, spacing: 10) {
                    HubFormField(label: hub.t("rtRequiresBins")) {
                        TextField(hub.t("rtRequiresBins"), text: $requiresBinsText, prompt: Text(hub.t("rtRequiresBinsPh"))).monoInput()
                    }
                    Rectangle().fill(p.s2).frame(height: 0.5)
                    HubFormField(label: hub.t("rtSetupCommand")) {
                        TextField(hub.t("rtSetupCommand"), text: $setupCommand, prompt: Text(hub.t("rtSetupCommandPh"))).monoInput()
                    }
                    if canBootstrap {
                        HStack(spacing: 8) {
                            Button {
                                runBootstrap()
                            } label: {
                                if bootstrapping {
                                    HStack(spacing: 6) {
                                        ProgressView().controlSize(platformProgressControlSize)
                                        Text(hub.t("runtimeBootstrapRunning"))
                                    }
                                } else {
                                    Text(hub.t("runtimeBootstrapBtn"))
                                }
                            }
                            .buttonStyle(.bordered)
                            .controlSize(platformControlSize)
                            .disabled(bootstrapping)
                            if bootDone {
                                Text(hub.t("runtimeBootstrapDone"))
                                    .font(AppFont.font(.caption, weight: .medium))
                                    .foregroundStyle(p.sageInk)
                            }
                        }
                    }
                    if !bootErr.isEmpty {
                        StatusText(text: bootErr)
                    }
                }
                .padding(.top, 8)
            } label: {
                LabeledContent(hub.t("runtimeEnvTitle")) {
                    if let st = statusSummary {
                        Text(st.text).font(AppFont.font(.caption, weight: .medium)).foregroundStyle(st.color).lineLimit(1)
                    }
                }
                .frame(minHeight: platformIsTouch ? platformMinHitTarget : 0, alignment: .leading)
            }
        } footer: {
            Text(hub.t("runtimeEnvHint"))
        }
        .task(id: botId) {
            await loadPreflight()
        }
    }

    private func loadPreflight() async {
        guard hub.isConnected, !botId.isEmpty else { return }
        if let pf = try? await hub.fetchBotPreflight(botId) {
            preflight = pf
        }
    }

    private func runBootstrap() {
        guard !bootstrapping else { return }
        bootstrapping = true
        bootErr = ""
        bootDone = false
        let cmd = setupCommand.trimmingCharacters(in: .whitespacesAndNewlines)
        Task {
            do {
                _ = try await hub.runBotBootstrap(botId, setupCommand: cmd.isEmpty ? nil : cmd, force: true)
                bootDone = true
                await loadPreflight()
            } catch {
                bootErr = errText(error, hub.t("opFailed"))
            }
            bootstrapping = false
        }
    }
}
