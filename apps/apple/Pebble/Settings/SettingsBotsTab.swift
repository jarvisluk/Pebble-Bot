import SwiftUI

struct SettingsBotsTab: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact

    @State private var query = ""
    @State private var trashLoading = false
    @State private var trashLoaded = false
    @State private var trashBusyId: String? = nil
    @State private var pendingPurgeBot: TrashedBotSummary? = nil

    private var primaryId: String {
        hub.settings?.primaryBotId ?? hub.bots.first(where: { $0.isPrimaryBot })?.id ?? ""
    }

    private var nodeNameById: [String: String] {
        var map: [String: String] = [:]
        for n in hub.nodes {
            let clean = (n.name ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            map[n.id] = clean.isEmpty ? n.id : clean
        }
        return map
    }

    private var harnessTitleById: [String: String] {
        var map: [String: String] = [:]
        for h in hub.settings?.harnesses ?? [] {
            map[h.id] = h.title
        }
        return map
    }

    private var filteredBots: [(offset: Int, bot: BotStatus)] {
        let q = query.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let nodes = nodeNameById
        return Array(hub.bots.enumerated()).compactMap { idx, b in
            if q.isEmpty { return (idx, b) }
            let rawTarget = ((b.projectTarget ?? b.desktopTarget) ?? "").replacingOccurrences(of: "host:", with: "")
            let devName = nodes[rawTarget] ?? rawTarget
            let hay = "\(b.displayName) \(b.id) \(b.tag ?? "") \(b.description ?? "") \(b.model ?? "") \(b.harness ?? "") \(devName)".lowercased()
            return hay.contains(q) ? (idx, b) : nil
        }
    }

    var body: some View {
        Group {
            if router.botsSubTab == .active {
                activeBotsSection
            } else {
                botTrashSection
            }
        }
        .alert(
            hub.t("botTrashPurgeTitle", ["name": pendingPurgeBot?.name ?? ""]),
            isPresented: Binding(get: { pendingPurgeBot != nil }, set: { if !$0 { pendingPurgeBot = nil } })
        ) {
            Button(hub.t("cancel"), role: .cancel) { pendingPurgeBot = nil }
            Button(hub.t("botTrashPurge"), role: .destructive) {
                guard let target = pendingPurgeBot else { return }
                pendingPurgeBot = nil
                trashBusyId = target.id
                Task {
                    try? await hub.purgeTrashedBot(target.id)
                    trashBusyId = nil
                }
            }
        } message: {
            Text(hub.t("botTrashPurgeDesc"))
        }
    }

    @ViewBuilder
    private var activeBotsSection: some View {
        let list = filteredBots
        let nodes = nodeNameById
        let harnesses = harnessTitleById

        Section {
            if hub.bots.count > 3 {
                HubSearchBar(text: $query, placeholder: hub.t("botsSearchPh"))
            }
            if list.isEmpty {
                Text(hub.t("noBotsInSettings")).foregroundStyle(.secondary)
            } else {
                ForEach(list, id: \.bot.id) { idx, bot in
                    let rawModel = (bot.model ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                    let isCustomHarness = isBotCustomHarness(bot, settings: hub.settings)
                    let isCustomModel = bot.modelInherited != true && !rawModel.isEmpty
                    let effectiveH = resolveEffectiveBotHarness(bot, settings: hub.settings)
                    let hLabel = effectiveH.isEmpty ? "" : (harnesses[effectiveH] ?? effectiveH)
                    let effModel = resolveEffectiveBotModel(bot, settings: hub.settings)
                    let engineModelPart: String = {
                        if !isCustomHarness && !isCustomModel {
                            let cur = [hLabel, effModel].filter { !$0.isEmpty }.joined(separator: " · ")
                            return cur.isEmpty ? hub.t("followGlobalDefault") : hub.t("followGlobalCurrent", ["current": cur])
                        }
                        let hPart = hLabel.isEmpty ? "" : (isCustomHarness ? "\(hLabel) (\(hub.t("botCustomHarnessOverride")))" : hLabel)
                        let mPart = isCustomModel ? rawModel : hub.t("botsFollowDefault")
                        return [hPart, mPart].filter { !$0.isEmpty }.joined(separator: " · ")
                    }()
                    let rawTarget = ((bot.projectTarget ?? bot.desktopTarget) ?? "")
                        .replacingOccurrences(of: "host:", with: "")
                        .trimmingCharacters(in: .whitespacesAndNewlines)
                    let devLabel = (!rawTarget.isEmpty && rawTarget != "local") ? (nodes[rawTarget] ?? rawTarget) : ""
                    let metaParts = [engineModelPart, devLabel].filter { !$0.isEmpty }
                    let isPrimary = bot.id == primaryId || bot.isPrimaryBot

                    Button {
                        router.selectSettingsBot(bot.id, compact: compact)
                    } label: {
                        HStack(spacing: 10) {
                            BotAvatar(id: bot.id, size: 28, index: idx, avatar: bot.avatar, color: bot.color)
                            VStack(alignment: .leading, spacing: 2) {
                                HStack(spacing: 6) {
                                    Text(bot.displayName)
                                        .font(AppFont.font(.body, weight: .medium))
                                        .foregroundStyle(p.text)
                                        .lineLimit(1)
                                    if let tag = bot.tag?.trimmingCharacters(in: .whitespacesAndNewlines), !tag.isEmpty {
                                        Text(tag)
                                            .font(AppFont.font(.caption))
                                            .foregroundStyle(p.text2)
                                            .lineLimit(1)
                                    }
                                    if isPrimary {
                                        Text("· \(hub.t("primaryBotLabel"))")
                                            .font(AppFont.font(.caption, weight: .medium))
                                            .foregroundStyle(p.sageInk)
                                            .lineLimit(1)
                                    }
                                }
                                if !metaParts.isEmpty {
                                    Text(metaParts.joined(separator: " · "))
                                        .font(AppFont.font(.caption))
                                        .foregroundStyle(p.mute)
                                        .lineLimit(1)
                                }
                            }
                            Spacer(minLength: 8)
                            Image(systemName: "chevron.right")
                                .font(AppFont.font(.caption, weight: .semibold))
                                .foregroundStyle(p.mute)
                                .accessibilityHidden(true)
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.borderless)
                    .accessibilityIdentifier("settings.bot.\(bot.id)")
                }
            }
            Button {
                router.sheet = .createBot
            } label: {
                Label(hub.t("newBot"), systemImage: "plus")
            }
        } header: {
            Text(hub.t("botsActiveCount", ["n": list.count]))
        }
    }

    private func trashRemainingText(_ remSec: Int) -> String {
        if remSec >= 86400 {
            let days = max(1, (remSec + 86399) / 86400)
            return hub.t("botTrashDaysLeft", ["days": days])
        }
        let hours = max(1, (remSec + 3599) / 3600)
        return hub.t("botTrashHoursLeft", ["hours": hours])
    }

    private var botTrashSection: some View {
        Section {
            if trashLoading && hub.trashedBots.isEmpty {
                HStack(spacing: 8) {
                    ProgressView().controlSize(platformInlineProgressControlSize)
                    Text(hub.t("loading")).font(AppFont.font(.secondary)).foregroundStyle(p.mute)
                }
            } else if hub.trashedBots.isEmpty {
                VStack(alignment: .leading, spacing: 2) {
                    Text(hub.t("botTrashEmpty")).font(AppFont.font(.body)).foregroundStyle(p.text)
                    Text(hub.t("botTrashSubtitle")).font(AppFont.font(.caption)).foregroundStyle(p.mute)
                }
            } else {
                ForEach(hub.trashedBots) { item in
                    HStack(spacing: 10) {
                        BotAvatar(id: item.id, size: 28, avatar: item.avatar, color: item.color)
                        VStack(alignment: .leading, spacing: 2) {
                            Text(item.name).font(AppFont.font(.body)).foregroundStyle(p.text).lineLimit(1)
                            Text("\(item.id) · \(trashRemainingText(item.remainingSec))")
                                .font(AppFont.font(.caption))
                                .foregroundStyle(p.mute)
                                .lineLimit(1)
                        }
                        Spacer(minLength: 8)
                        Button(hub.t("botTrashRestore")) {
                            trashBusyId = item.id
                            Task {
                                _ = try? await hub.restoreTrashedBot(item.id)
                                trashBusyId = nil
                            }
                        }
                        .buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                        .disabled(trashBusyId == item.id)

                        Button(hub.t("botTrashPurge"), role: .destructive) {
                            pendingPurgeBot = item
                        }
                        .buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                        .disabled(trashBusyId == item.id)
                    }
                }
            }
        } header: {
            Text(hub.t("botTrashSection"))
        } footer: {
            if !hub.trashedBots.isEmpty {
                Text(hub.t("botTrashSubtitle")).font(AppFont.font(.caption)).foregroundStyle(p.mute)
            }
        }
        .task {
            guard !trashLoaded else { return }
            let spinnerTask = Task {
                try? await Task.sleep(for: .milliseconds(150))
                if !Task.isCancelled && !trashLoaded { trashLoading = true }
            }
            _ = try? await hub.loadTrashedBots()
            spinnerTask.cancel()
            trashLoaded = true
            trashLoading = false
        }
    }
}
