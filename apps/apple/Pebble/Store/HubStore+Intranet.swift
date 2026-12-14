import Foundation

struct IntranetDevicePickPrompt: Identifiable, Equatable {
    var id: String { "\(botId):\(port):\(path)" }
    var botId: String
    var port: Int
    var path: String
    var candidates: [IntranetServiceItem]
}

extension HubStore {
    func fetchIntranetServices(force: Bool = false) async throws -> IntranetServicesResponse {
        let res = try await performAPI { try await $0.fetchIntranetServices(force: force) }
        activeIntranetForwards = res.forwards ?? []
        return res
    }

    func createIntranetSession(
        target: String,
        port: Int,
        url: String? = nil,
        path: String? = nil
    ) async throws -> IntranetCreateSessionResponse {
        try await performAPI {
            try await $0.createIntranetSession(target: target, port: port, url: url, path: path)
        }
    }

    func updateIntranetAllowPeerAccess(_ allowed: Bool) async throws -> SettingsData {
        let updated: SettingsData = try await callAPI(
            "/api/settings",
            method: "PUT",
            body: ["intranet": ["allowPeerAccess": allowed]]
        )
        settings = updated
        return updated
    }

    func upsertIntranetForward(
        id: String? = nil,
        name: String? = nil,
        target: String,
        remotePort: Int,
        localPort: Int,
        enabled: Bool = true
    ) async throws -> IntranetForwardMutationResponse {
        let res = try await performAPI {
            try await $0.upsertIntranetForward(
                id: id,
                name: name,
                target: target,
                remotePort: remotePort,
                localPort: localPort,
                enabled: enabled
            )
        }
        if let list = res.forwards {
            activeIntranetForwards = list
        }
        return res
    }

    func deleteIntranetForward(id: String) async throws -> [IntranetForwardView] {
        let res = try await performAPI { try await $0.deleteIntranetForward(id: id) }
        let list = res.forwards ?? []
        activeIntranetForwards = list
        return list
    }

    func setIntranetPortHidden(port: Int, hidden: Bool) async throws -> [Int] {
        let res = try await performAPI { try await $0.setIntranetPortHidden(port: port, hidden: hidden) }
        return res.hiddenPorts ?? []
    }

    func intranetConnectWSRequest(target: String, port: Int) throws -> URLRequest {
        try api.intranetConnectWSRequest(target: target, port: port)
    }

    func normalizeDeviceTargetForIntranet(_ raw: String?) -> String {
        var trimmed = (raw ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return "" }
        if let virtRange = trimmed.range(of: ":virtual", options: [.caseInsensitive]) {
            trimmed = String(trimmed[..<virtRange.lowerBound])
        }
        guard !trimmed.isEmpty else { return "" }
        let selfHostId = (serverInfo?.hostId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmed.caseInsensitiveCompare("local") == .orderedSame {
            return selfHostId.isEmpty ? "local" : "host:\(selfHostId)"
        }
        if trimmed.lowercased().hasPrefix("host:") {
            let hid = String(trimmed.dropFirst(5)).trimmingCharacters(in: .whitespacesAndNewlines)
            return hid.isEmpty ? "" : "host:\(hid)"
        }
        return "host:\(trimmed)"
    }

    func routeLoopbackLink(
        _ parsed: ParsedLoopbackLink,
        botId: String,
        taskId: String?,
        messageRole: String?,
        originHost: String?,
        router: Router
    ) {
        let resolvedBotId = botId.isEmpty ? (router.selected ?? bots.first?.id ?? "") : botId
        guard !resolvedBotId.isEmpty else { return }

        let bot = bots.first(where: { $0.id == resolvedBotId })
        var attributedTarget = ""

        if let tid = taskId?.trimmingCharacters(in: .whitespacesAndNewlines), !tid.isEmpty {
            let task = (tasks[resolvedBotId] ?? []).first(where: { $0.id == tid })
                ?? tasks.values.joined().first(where: { $0.id == tid })
            let rawDev = task?.placement?.targetDeviceId ?? task?.deviceId
            attributedTarget = normalizeDeviceTargetForIntranet(rawDev)
        } else {
            let boundTarget: String = {
                if let pt = bot?.projectTarget?.trimmingCharacters(in: .whitespacesAndNewlines), !pt.isEmpty {
                    return pt
                }
                if let dt = bot?.desktopTarget?.trimmingCharacters(in: .whitespacesAndNewlines), !dt.isEmpty {
                    return dt
                }
                return ""
            }()
            let role = (messageRole ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            if !role.isEmpty && role != "user" {
                let candidate = !boundTarget.isEmpty ? boundTarget : (originHost ?? "")
                attributedTarget = normalizeDeviceTargetForIntranet(candidate)
            } else if !boundTarget.isEmpty {
                attributedTarget = normalizeDeviceTargetForIntranet(boundTarget)
            }
        }

        if !attributedTarget.isEmpty {
            let tab = StageStateOps.browserTab(
                target: attributedTarget,
                port: parsed.port,
                path: parsed.path,
                botId: resolvedBotId,
                defaultTitle: t("stageBrowserTab")
            )
            router.openStage(botId: resolvedBotId, tab: tab, replaceNew: false)
            return
        }

        Task { @MainActor in
            do {
                let res = try await fetchIntranetServices(force: false)
                let matches = (res.services ?? []).filter { $0.port == parsed.port }
                if matches.count > 1 {
                    pendingIntranetPick = IntranetDevicePickPrompt(
                        botId: resolvedBotId,
                        port: parsed.port,
                        path: parsed.path,
                        candidates: matches
                    )
                    return
                }
                let chosen = matches.first
                let fallbackHost = (res.selfHostId ?? serverInfo?.hostId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                let fallbackTarget = fallbackHost.isEmpty ? "local" : "host:\(fallbackHost)"
                let tab = StageStateOps.browserTab(
                    target: chosen?.target ?? fallbackTarget,
                    port: parsed.port,
                    deviceName: chosen?.deviceName ?? res.selfDeviceName,
                    title: chosen?.title,
                    path: parsed.path,
                    botId: resolvedBotId,
                    defaultTitle: t("stageBrowserTab")
                )
                router.openStage(botId: resolvedBotId, tab: tab, replaceNew: false)
            } catch {
                let fallbackHost = (serverInfo?.hostId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                let fallbackTarget = fallbackHost.isEmpty ? "local" : "host:\(fallbackHost)"
                let tab = StageStateOps.browserTab(
                    target: fallbackTarget,
                    port: parsed.port,
                    path: parsed.path,
                    botId: resolvedBotId,
                    defaultTitle: t("stageBrowserTab")
                )
                router.openStage(botId: resolvedBotId, tab: tab, replaceNew: false)
            }
        }
    }
}
