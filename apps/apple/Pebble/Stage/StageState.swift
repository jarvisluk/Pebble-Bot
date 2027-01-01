import Foundation
struct BotStageState: Equatable {
    var tabs: [StageTab] = []; var activeTabId: String = ""; var unreadLatestStageId: String? = nil; var activeTab: StageTab? { tabs.first(where: { $0.id == activeTabId }) ?? tabs.first }
}
struct ChatTakeoverBannerModel: Equatable {
    let headerTitle: String
    let wideTitle: String
    let deviceInfo: String
    let reason: String
    let canExpand: Bool
    let showExpandedDetails: Bool
    let showExpandedDeviceInfo: Bool
    let showReason: Bool
    let showHeaderActions: Bool
    let showHeaderCancel: Bool
    let showExpandedActions: Bool
}
struct FullscreenMediaPreviewPresentation: Identifiable, Equatable {
    let id: String
    let botId: String
    let title: String
    let url: String
    init(botId: String, media: MessageMedia) {
        let cleanURL = media.url.trimmingCharacters(in: .whitespacesAndNewlines)
        let rawName = (media.name ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let urlPath = cleanURL.split(separator: "?", maxSplits: 1).first.map(String.init) ?? cleanURL
        let base = StageStateOps.basename(of: urlPath)
        let displayName = rawName.isEmpty ? (base.isEmpty ? media.id : base) : rawName
        self.id = "\(botId):\(media.id)"
        self.botId = botId
        self.title = displayName
        self.url = cleanURL
    }
}
enum StageStateOps {
    private static let slashCharSet = CharacterSet(charactersIn: "/")
    static func basename(of rawPath: String?) -> String { let clean = (rawPath ?? "").trimmingCharacters(in: slashCharSet); guard !clean.isEmpty else { return "" }; return (clean as NSString).lastPathComponent }; static func symbolName(for kind: StageKind, rawKind: String = "") -> String { switch kind { case .files: return "folder"; case .file: return "doc.text"; case .desktop: return "display"; case .desktopGrid: return "square.grid.2x2"; case .task: return "checklist"; case .ripple: return "point.3.connected.trianglepath.dotted"; case .terminal: return "terminal"; case .browser: return "globe"; case .artifact: return "chevron.left.forwardslash.chevron.right"; case .mcpApp: return "puzzlepiece.extension"; case .new: return "plus.square" } }
    static func newTab(title: String) -> StageTab { StageTab(id: "new:\(UUID().uuidString.prefix(8))", kind: .new, rawKind: StageKind.new.rawValue, title: title, closable: true) }; static func filesTab(title: String, path: String? = nil) -> StageTab { let clean = (path ?? "").trimmingCharacters(in: .whitespacesAndNewlines); return StageTab(id: "files", kind: .files, rawKind: StageKind.files.rawValue, title: title, path: clean.isEmpty ? nil : clean, closable: true) }; static func fileTab(path: String, title: String? = nil) -> StageTab { let clean = path.trimmingCharacters(in: .whitespacesAndNewlines); let base = basename(of: clean); let resolvedTitle = (title ?? "").trimmingCharacters(in: .whitespacesAndNewlines); return StageTab(id: "file:\(clean)", kind: .file, rawKind: StageKind.file.rawValue, title: resolvedTitle.isEmpty ? (base.isEmpty ? clean : base) : resolvedTitle, subtitle: clean.isEmpty ? nil : clean, path: clean, closable: true) }; static func mediaFileTab(media: MessageMedia, botId: String? = nil) -> StageTab { let cleanURL = media.url.trimmingCharacters(in: .whitespacesAndNewlines); let rawName = (media.name ?? "").trimmingCharacters(in: .whitespacesAndNewlines); let urlPath = cleanURL.split(separator: "?", maxSplits: 1).first.map(String.init) ?? cleanURL; let base = basename(of: urlPath); let displayName = rawName.isEmpty ? (base.isEmpty ? media.id : base) : rawName; return StageTab(id: "media:\(media.id)", kind: .file, rawKind: StageKind.file.rawValue, title: displayName, subtitle: nil, botId: botId, path: displayName, url: cleanURL, closable: true) }; static func desktopGridTab(title: String) -> StageTab { StageTab(id: "desktop_grid", kind: .desktopGrid, rawKind: StageKind.desktopGrid.rawValue, title: title, closable: true) }
    static func shouldUseFullscreenMediaPreview(compact: Bool, verticalIsCompact: Bool = false) -> Bool { compact || verticalIsCompact }
    static func desktopTab(target: String = "local", title: String) -> StageTab { let resolved = target.trimmingCharacters(in: .whitespacesAndNewlines); let dest = resolved.isEmpty ? "local" : resolved; return StageTab(id: dest == "local" ? "desktop" : "desktop:\(dest)", kind: .desktop, rawKind: StageKind.desktop.rawValue, title: title, subtitle: dest == "local" ? nil : dest, target: dest, closable: true) }
    static func resolveTakeoverTarget(takeover: TakeoverRequest?, task: BotTask? = nil) -> String {
        let candidates: [String?] = [takeover?.target, takeover?.deviceId, task?.placement?.targetDeviceId, task?.deviceId]
        for raw in candidates {
            let trimmed = (raw ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            if !trimmed.isEmpty && trimmed.caseInsensitiveCompare("local") != .orderedSame {
                return trimmed
            }
        }
        return "local"
    }
    static func resolveTakeoverActionTarget(
        payload: [String: JSONValue]?,
        takeover: TakeoverRequest? = nil,
        task: BotTask? = nil,
        desktopTargets: [DesktopTarget] = [],
        selfHostId: String = ""
    ) -> String {
        let rawTarget = payload?["target"]?.stringValue?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        let rawDeviceId = payload?["deviceId"]?.stringValue?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        let rawOriginHostId = payload?["originHostId"]?.stringValue?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        let isLocalTarget = rawTarget.isEmpty || rawTarget.caseInsensitiveCompare("local") == .orderedSame
        if !isLocalTarget {
            let lowerTarget = rawTarget.lowercased()
            let isLocalVirtual = lowerTarget.hasPrefix("local:virtual:") || lowerTarget.hasPrefix("virtual:")
            if isLocalVirtual, !rawOriginHostId.isEmpty, rawOriginHostId.caseInsensitiveCompare("local") != .orderedSame {
                let normOrigin = canonicalTakeoverTargetKey(rawOriginHostId)
                let normSelf = canonicalTakeoverTargetKey(selfHostId)
                if normSelf.isEmpty || normOrigin != normSelf {
                    let suffix = lowerTarget.hasPrefix("local:virtual:")
                        ? String(rawTarget.dropFirst("local".count))
                        : ":\(rawTarget)"
                    return "host:\(normOrigin)\(suffix)"
                }
            }
            return rawTarget
        }
        if !rawDeviceId.isEmpty && rawDeviceId.caseInsensitiveCompare("local") != .orderedSame {
            return rawDeviceId
        }
        if !rawOriginHostId.isEmpty && rawOriginHostId.caseInsensitiveCompare("local") != .orderedSame {
            let lowerOrigin = rawOriginHostId.lowercased()
            if lowerOrigin.hasPrefix("host:") || lowerOrigin.hasPrefix("node:") {
                return rawOriginHostId
            }
            let normOrigin = canonicalTakeoverTargetKey(rawOriginHostId)
            if let matched = desktopTargets.first(where: { dt in
                if canonicalTakeoverTargetKey(dt.id) == normOrigin { return true }
                if let cid = dt.canonicalId, canonicalTakeoverTargetKey(cid) == normOrigin { return true }
                if let hid = dt.hostId, canonicalTakeoverTargetKey(hid) == normOrigin { return true }
                return false
            }) {
                return matched.id
            }
            let normSelf = canonicalTakeoverTargetKey(selfHostId)
            if !normSelf.isEmpty && normOrigin == normSelf {
                return "local"
            }
            return "host:\(rawOriginHostId)"
        }
        return resolveTakeoverTarget(takeover: takeover, task: task)
    }
    static func resolveTakeoverPayloadDeviceName(
        payload: [String: JSONValue]?,
        takeover: TakeoverRequest? = nil,
        task: BotTask? = nil,
        desktopTargets: [DesktopTarget] = [],
        nodes: [NodeInfo] = [],
        selfDeviceName: String = "",
        selfHostId: String = ""
    ) -> String {
        if let explicit = payload?["targetName"]?.stringValue?.trimmingCharacters(in: .whitespacesAndNewlines), !explicit.isEmpty {
            return explicit
        }
        let resolvedTarget = resolveTakeoverActionTarget(payload: payload, takeover: takeover, task: task, desktopTargets: desktopTargets, selfHostId: selfHostId)
        let synthetic = TakeoverRequest(id: "", target: resolvedTarget, targetName: takeover?.targetName, botId: takeover?.botId, botName: takeover?.botName, taskId: takeover?.taskId, deviceId: payload?["deviceId"]?.stringValue ?? takeover?.deviceId, reason: nil, app: nil, createdAt: nil)
        return resolveTakeoverDeviceName(takeover: synthetic, task: task, desktopTargets: desktopTargets, nodes: nodes, selfDeviceName: selfDeviceName)
    }
    static func isLongTakeoverReason(_ reason: String) -> Bool {
        if reason.count > 160 { return true }
        var newlines = 0
        for ch in reason where ch == "\n" {
            newlines += 1
            if newlines >= 3 { return true }
        }
        return false
    }
    static func selectChatBannerTakeover(takeovers: [TakeoverRequest], botId: String) -> TakeoverRequest? {
        guard !takeovers.isEmpty else { return nil }
        let bid = botId.trimmingCharacters(in: .whitespacesAndNewlines)
        if !bid.isEmpty, let matched = takeovers.first(where: { ($0.botId ?? "").trimmingCharacters(in: .whitespacesAndNewlines) == bid }) {
            return matched
        }
        return takeovers.first
    }
    static func isTaskCoveredByTopTakeover(
        task: BotTask,
        topTakeover: TakeoverRequest?,
        allTakeovers: [TakeoverRequest],
        botId: String
    ) -> Bool {
        guard let topTakeover, task.status == "waiting_takeover" else { return false }
        let topTaskId = (topTakeover.taskId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !topTaskId.isEmpty {
            return topTaskId == task.id
        }
        let topBotId = (topTakeover.botId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let rawTaskBotId = task.botId.trimmingCharacters(in: .whitespacesAndNewlines)
        let taskBotId = rawTaskBotId.isEmpty ? botId.trimmingCharacters(in: .whitespacesAndNewlines) : rawTaskBotId
        if !topBotId.isEmpty && !taskBotId.isEmpty && topBotId != taskBotId {
            return false
        }
        let ownedByOther = allTakeovers.contains { item in
            item.id != topTakeover.id && (item.taskId ?? "").trimmingCharacters(in: .whitespacesAndNewlines) == task.id
        }
        return !ownedByOther
    }
    static func visibleBlockedTasksForDock(
        blockedTasks: [BotTask],
        takeovers: [TakeoverRequest],
        botId: String
    ) -> [BotTask] {
        guard !blockedTasks.isEmpty else { return blockedTasks }
        let cleanBotId = botId.trimmingCharacters(in: .whitespacesAndNewlines)
        let effectiveBotId = cleanBotId.isEmpty ? blockedTasks[0].botId.trimmingCharacters(in: .whitespacesAndNewlines) : cleanBotId
        guard let topTakeover = selectChatBannerTakeover(takeovers: takeovers, botId: effectiveBotId) else {
            return blockedTasks
        }
        return blockedTasks.filter { !isTaskCoveredByTopTakeover(task: $0, topTakeover: topTakeover, allTakeovers: takeovers, botId: effectiveBotId) }
    }
    static func buildChatTakeoverBannerModel(
        titleBase: String,
        deviceName: String?,
        botName: String?,
        takeoverBotId: String?,
        activeBotId: String?,
        reason: String?,
        compact: Bool,
        expanded: Bool
    ) -> ChatTakeoverBannerModel {
        let cleanTitle = titleBase.trimmingCharacters(in: .whitespacesAndNewlines)
        let cleanDevice = (deviceName ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let cleanBot = (botName ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let showBotSuffix = !cleanBot.isEmpty && (takeoverBotId ?? "").trimmingCharacters(in: .whitespacesAndNewlines) != (activeBotId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        var deviceParts: [String] = []
        if !cleanDevice.isEmpty { deviceParts.append(cleanDevice) }
        if showBotSuffix && cleanBot != cleanDevice { deviceParts.append(cleanBot) }
        let deviceInfo = deviceParts.joined(separator: " · ")
        let wideTitle = [cleanTitle.isEmpty ? nil : cleanTitle, deviceInfo.isEmpty ? nil : deviceInfo].compactMap { $0 }.joined(separator: " · ")
        let cleanReason = (reason ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let canExpand = compact || !cleanReason.isEmpty || !deviceInfo.isEmpty
        let showExpandedDetails = expanded && canExpand
        return ChatTakeoverBannerModel(
            headerTitle: compact ? cleanTitle : wideTitle,
            wideTitle: wideTitle,
            deviceInfo: deviceInfo,
            reason: cleanReason,
            canExpand: canExpand,
            showExpandedDetails: showExpandedDetails,
            showExpandedDeviceInfo: showExpandedDetails && compact && !deviceInfo.isEmpty,
            showReason: showExpandedDetails && !cleanReason.isEmpty,
            showHeaderActions: !compact || !showExpandedDetails,
            showHeaderCancel: !compact,
            showExpandedActions: compact && showExpandedDetails
        )
    }
    static func canonicalTakeoverTargetKey(_ raw: String?) -> String {
        let trimmed = (raw ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmed.isEmpty { return "local" }
        let lower = trimmed.lowercased()
        if lower == "local" { return "local" }
        if lower.hasPrefix("host:") {
            let rest = String(lower.dropFirst(5)).trimmingCharacters(in: .whitespacesAndNewlines)
            return rest.isEmpty ? "local" : rest
        }
        if lower.hasPrefix("node:") {
            let rest = String(lower.dropFirst(5)).trimmingCharacters(in: .whitespacesAndNewlines)
            return rest.isEmpty ? "local" : rest
        }
        return lower
    }
    private static func takeoverTargetAliases(for raw: String?, desktopTargets: [DesktopTarget], selfHostId: String) -> Set<String> {
        var set = Set<String>()
        let trimmed = (raw ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let norm = canonicalTakeoverTargetKey(trimmed)
        set.insert(norm)
        if !trimmed.isEmpty { set.insert(trimmed.lowercased()) }
        let cleanSelf = canonicalTakeoverTargetKey(selfHostId)
        if !cleanSelf.isEmpty && cleanSelf != "local" {
            if norm == "local" { set.insert(cleanSelf) }
            if norm == cleanSelf { set.insert("local") }
        }
        for dt in desktopTargets {
            var dtKeys = Set<String>()
            let idNorm = canonicalTakeoverTargetKey(dt.id)
            if !idNorm.isEmpty { dtKeys.insert(idNorm); dtKeys.insert(dt.id.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()) }
            if let cid = dt.canonicalId?.trimmingCharacters(in: .whitespacesAndNewlines), !cid.isEmpty {
                dtKeys.insert(canonicalTakeoverTargetKey(cid))
                dtKeys.insert(cid.lowercased())
            }
            if let hid = dt.hostId?.trimmingCharacters(in: .whitespacesAndNewlines), !hid.isEmpty {
                dtKeys.insert(canonicalTakeoverTargetKey(hid))
                dtKeys.insert(hid.lowercased())
            }
            if dt.local == true || dt.isSelf == true {
                dtKeys.insert("local")
                if !cleanSelf.isEmpty && cleanSelf != "local" { dtKeys.insert(cleanSelf) }
            }
            if !set.isDisjoint(with: dtKeys) {
                set.formUnion(dtKeys)
            }
        }
        return set
    }
    static func matchesTakeoverTarget(_ lhs: String?, _ rhs: String?, desktopTargets: [DesktopTarget] = [], selfHostId: String = "") -> Bool {
        let a = canonicalTakeoverTargetKey(lhs)
        let b = canonicalTakeoverTargetKey(rhs)
        if a == b { return true }
        let aAliases = takeoverTargetAliases(for: lhs, desktopTargets: desktopTargets, selfHostId: selfHostId)
        let bAliases = takeoverTargetAliases(for: rhs, desktopTargets: desktopTargets, selfHostId: selfHostId)
        return !aAliases.isDisjoint(with: bAliases)
    }
    static func resolveTakeoverDeviceName(
        takeover: TakeoverRequest?,
        task: BotTask? = nil,
        desktopTargets: [DesktopTarget] = [],
        nodes: [NodeInfo] = [],
        selfDeviceName: String = ""
    ) -> String {
        if let explicit = takeover?.targetName?.trimmingCharacters(in: .whitespacesAndNewlines), !explicit.isEmpty {
            return explicit
        }
        let resolvedTarget = resolveTakeoverTarget(takeover: takeover, task: task)
        let normTarget = canonicalTakeoverTargetKey(resolvedTarget)
        let cleanSelfName = selfDeviceName.trimmingCharacters(in: .whitespacesAndNewlines)
        if let dt = desktopTargets.first(where: { dt in
            if normTarget == "local" {
                return dt.local == true || dt.isSelf == true || canonicalTakeoverTargetKey(dt.id) == "local"
            }
            if canonicalTakeoverTargetKey(dt.id) == normTarget { return true }
            if let cid = dt.canonicalId, canonicalTakeoverTargetKey(cid) == normTarget { return true }
            if let hid = dt.hostId, canonicalTakeoverTargetKey(hid) == normTarget { return true }
            return false
        }) {
            let dtName = (dt.name ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            if !dtName.isEmpty && dtName != "This Device" { return dtName }
            if (dt.local == true || dt.isSelf == true), !cleanSelfName.isEmpty { return cleanSelfName }
        }
        if normTarget != "local", let node = nodes.first(where: { n in
            canonicalTakeoverTargetKey(n.id) == normTarget
        }), let nodeName = node.name?.trimmingCharacters(in: .whitespacesAndNewlines), !nodeName.isEmpty {
            return nodeName
        }
        if let placementName = task?.placement?.targetDeviceName?.trimmingCharacters(in: .whitespacesAndNewlines), !placementName.isEmpty {
            return placementName
        }
        if normTarget == "local" {
            return cleanSelfName
        }
        if resolvedTarget.lowercased().hasPrefix("host:") {
            return String(resolvedTarget.dropFirst(5))
        }
        if resolvedTarget.lowercased().hasPrefix("node:") {
            return String(resolvedTarget.dropFirst(5))
        }
        return resolvedTarget
    }
    static func taskTab(task: BotTask) -> StageTab { let sub = [task.kind, (task.deviceId ?? "").isEmpty || task.deviceId == "local" ? nil : task.deviceId].compactMap { $0 }.joined(separator: " · "); return StageTab(id: "task:\(task.id)", kind: .task, rawKind: StageKind.task.rawValue, title: task.displayTitle, subtitle: sub.isEmpty ? nil : sub, botId: task.botId, taskId: task.id, closable: true) }
    static func taskTab(taskId: String, title: String?, botId: String?, defaultTitle: String) -> StageTab { let cleanTitle = (title ?? "").trimmingCharacters(in: .whitespacesAndNewlines); return StageTab(id: "task:\(taskId)", kind: .task, rawKind: StageKind.task.rawValue, title: cleanTitle.isEmpty ? defaultTitle : cleanTitle, botId: botId, taskId: taskId, closable: true) }; static func rippleTab(ripple: Ripple) -> StageTab { StageTab(id: "ripple:\(ripple.id)", kind: .ripple, rawKind: StageKind.ripple.rawValue, title: ripple.displayTitle, subtitle: ripple.status, botId: ripple.botId, rippleId: ripple.id, closable: true) }; static func rippleTab(rippleId: String, title: String?, botId: String?, defaultTitle: String) -> StageTab { let cleanTitle = (title ?? "").trimmingCharacters(in: .whitespacesAndNewlines); return StageTab(id: "ripple:\(rippleId)", kind: .ripple, rawKind: StageKind.ripple.rawValue, title: cleanTitle.isEmpty ? defaultTitle : cleanTitle, botId: botId, rippleId: rippleId, closable: true) }
    static func terminalTab(session: TerminalSession, defaultTitle: String) -> StageTab { let cleanTitle = session.title.trimmingCharacters(in: .whitespacesAndNewlines); let targetSub = (session.targetName?.isEmpty == false ? session.targetName! : session.target); return StageTab(id: "terminal:\(session.id)", kind: .terminal, rawKind: StageKind.terminal.rawValue, title: cleanTitle.isEmpty ? defaultTitle : cleanTitle, subtitle: session.target == "local" ? nil : targetSub, botId: session.botId, target: session.target, taskId: session.taskId, terminalId: session.id, closable: true) }; static func normalizeBrowserPath(_ rawPath: String?) -> String { let trimmed = (rawPath ?? "").trimmingCharacters(in: .whitespacesAndNewlines); if trimmed.isEmpty { return "/" }; return trimmed.hasPrefix("/") ? trimmed : "/\(trimmed)" }
    static func parseBrowserPortAndPath(_ tab: StageTab) -> (port: Int, path: String) { if let rawURL = tab.url?.trimmingCharacters(in: .whitespacesAndNewlines), !rawURL.isEmpty { if let loopback = parseLoopbackHttpLink(rawURL) { return (loopback.port, loopback.path) }; if let url = URL(string: rawURL), let comps = URLComponents(url: url, resolvingAgainstBaseURL: false), let p = comps.port, (1...65535).contains(p) { var path = comps.percentEncodedPath.isEmpty ? "/" : comps.percentEncodedPath; if !path.hasPrefix("/") { path = "/" + path }; if let q = comps.percentEncodedQuery, !q.isEmpty { path += "?" + q }; if let f = comps.percentEncodedFragment, !f.isEmpty { path += "#" + f }; return (p, path) } }; let parts = tab.id.split(separator: ":"); if parts.count >= 2, let lastPart = parts.last, let p = Int(lastPart), (1...65535).contains(p) { return (p, normalizeBrowserPath(tab.path)) }; return (0, normalizeBrowserPath(tab.path)) }
    static func browserTab(target: String, port: Int, deviceName: String? = nil, title: String? = nil, path: String? = nil, botId: String? = nil, defaultTitle: String) -> StageTab {
        let trimmedTarget = target.trimmingCharacters(in: .whitespacesAndNewlines); let resolvedTarget = trimmedTarget.isEmpty ? "local" : trimmedTarget; let cleanPath = normalizeBrowserPath(path); let cleanTitle = (title ?? "").trimmingCharacters(in: .whitespacesAndNewlines); let cleanDevice = (deviceName ?? "").trimmingCharacters(in: .whitespacesAndNewlines); let displayTitle: String = { if !cleanTitle.isEmpty { return cleanTitle }; if !cleanDevice.isEmpty { return "\(cleanDevice) :\(port)" }; return port > 0 ? ":\(port)" : defaultTitle }(); let subtitle = !cleanDevice.isEmpty
            ? "\(cleanDevice) · localhost:\(port)"
            : (resolvedTarget == "local" ? "localhost:\(port)" : "\(resolvedTarget) · :\(port)")
        let httpPrefix = "http" + "://"; return StageTab(id: "browser:\(resolvedTarget):\(port)", kind: .browser, rawKind: StageKind.browser.rawValue, title: displayTitle, subtitle: subtitle, botId: botId, path: cleanPath, url: "\(httpPrefix)localhost:\(port)\(cleanPath)", target: resolvedTarget, closable: true)
    }
    static func tab(from ref: StageRef, botId: String? = nil, filesTitle: String, desktopTitle: String, newTabTitle: String) -> StageTab {
        let kind = ref.resolvedKind
        switch kind {
        case .file: let cleanPath = (ref.path ?? "").trimmingCharacters(in: .whitespacesAndNewlines); let cleanURL = (ref.url ?? "").trimmingCharacters(in: .whitespacesAndNewlines); let base = basename(of: cleanPath); let rawTitle = (ref.title ?? "").trimmingCharacters(in: .whitespacesAndNewlines); let rawSub = (ref.subtitle ?? "").trimmingCharacters(in: .whitespacesAndNewlines); return StageTab(id: (ref.id ?? "").isEmpty ? (cleanURL.hasPrefix("/api/media/") ? "media:\(cleanPath)" : "file:\(cleanPath)") : ref.id!, kind: .file, rawKind: ref.kind, title: rawTitle.isEmpty ? (base.isEmpty ? "file" : base) : rawTitle, subtitle: rawSub.isEmpty ? (cleanPath.isEmpty ? nil : cleanPath) : rawSub, botId: botId, path: cleanPath, url: cleanURL.isEmpty ? nil : cleanURL, closable: ref.closable ?? true); case .files: let cleanPath = (ref.path ?? "").trimmingCharacters(in: .whitespacesAndNewlines); let base = basename(of: cleanPath); let rawTitle = (ref.title ?? "").trimmingCharacters(in: .whitespacesAndNewlines); let rawSub = (ref.subtitle ?? "").trimmingCharacters(in: .whitespacesAndNewlines); return StageTab(id: (ref.id ?? "").isEmpty ? "files" : ref.id!, kind: .files, rawKind: ref.kind, title: rawTitle.isEmpty ? (base.isEmpty ? filesTitle : base) : rawTitle, subtitle: rawSub.isEmpty ? (cleanPath.isEmpty ? nil : cleanPath) : rawSub, botId: botId, path: cleanPath.isEmpty ? nil : cleanPath, closable: ref.closable ?? true); case .desktopGrid: let rawTitle = (ref.title ?? "").trimmingCharacters(in: .whitespacesAndNewlines); return desktopGridTab(title: rawTitle.isEmpty ? L.t("stageAllScreens") : rawTitle)
        case .desktop: let target = (ref.target ?? "").trimmingCharacters(in: .whitespacesAndNewlines); let dest = target.isEmpty ? "local" : target; let rawTitle = (ref.title ?? "").trimmingCharacters(in: .whitespacesAndNewlines); let rawSub = (ref.subtitle ?? "").trimmingCharacters(in: .whitespacesAndNewlines); return StageTab(id: (ref.id ?? "").isEmpty ? (dest == "local" ? "desktop" : "desktop:\(dest)") : ref.id!, kind: .desktop, rawKind: ref.kind, title: rawTitle.isEmpty ? desktopTitle : rawTitle, subtitle: rawSub.isEmpty ? (dest == "local" ? nil : dest) : rawSub, botId: botId, target: dest, closable: ref.closable ?? true); case .new: let rawTitle = (ref.title ?? "").trimmingCharacters(in: .whitespacesAndNewlines); return newTab(title: rawTitle.isEmpty ? newTabTitle : rawTitle)
        case .task: let rawId = (ref.id ?? "").trimmingCharacters(in: .whitespacesAndNewlines); let resolvedTaskId: String = { if let tid = ref.taskId?.trimmingCharacters(in: .whitespacesAndNewlines), !tid.isEmpty { return tid }; if rawId.hasPrefix("task:") { return String(rawId.dropFirst(5)) }; return rawId }(); let rawTitle = (ref.title ?? "").trimmingCharacters(in: .whitespacesAndNewlines); let rawSub = (ref.subtitle ?? "").trimmingCharacters(in: .whitespacesAndNewlines); return StageTab(id: rawId.isEmpty ? "task:\(resolvedTaskId)" : rawId, kind: .task, rawKind: ref.kind, title: rawTitle.isEmpty ? (resolvedTaskId.isEmpty ? "Task" : resolvedTaskId) : rawTitle, subtitle: rawSub.isEmpty ? nil : rawSub, botId: botId, taskId: resolvedTaskId.isEmpty ? nil : resolvedTaskId, closable: ref.closable ?? true)
        case .ripple: let rawId = (ref.id ?? "").trimmingCharacters(in: .whitespacesAndNewlines); let resolvedRippleId: String = { if let rid = ref.rippleId?.trimmingCharacters(in: .whitespacesAndNewlines), !rid.isEmpty { return rid }; if rawId.hasPrefix("ripple:") { return String(rawId.dropFirst(7)) }; return rawId }(); let rawTitle = (ref.title ?? "").trimmingCharacters(in: .whitespacesAndNewlines); let rawSub = (ref.subtitle ?? "").trimmingCharacters(in: .whitespacesAndNewlines); return StageTab(id: rawId.isEmpty ? "ripple:\(resolvedRippleId)" : rawId, kind: .ripple, rawKind: ref.kind, title: rawTitle.isEmpty ? (resolvedRippleId.isEmpty ? L.t("stageRippleTab") : resolvedRippleId) : rawTitle, subtitle: rawSub.isEmpty ? nil : rawSub, botId: botId, rippleId: resolvedRippleId.isEmpty ? nil : resolvedRippleId, closable: ref.closable ?? true)
        case .terminal: let rawId = (ref.id ?? "").trimmingCharacters(in: .whitespacesAndNewlines); let resolvedTermId: String = { if let tid = ref.terminalId?.trimmingCharacters(in: .whitespacesAndNewlines), !tid.isEmpty { return tid }; if rawId.hasPrefix("terminal:") { return String(rawId.dropFirst(9)) }; return rawId }(); let rawTitle = (ref.title ?? "").trimmingCharacters(in: .whitespacesAndNewlines); let rawSub = (ref.subtitle ?? "").trimmingCharacters(in: .whitespacesAndNewlines); return StageTab(id: rawId.isEmpty ? "terminal:\(resolvedTermId)" : rawId, kind: .terminal, rawKind: ref.kind, title: rawTitle.isEmpty ? L.t("stageTerminalTab") : rawTitle, subtitle: rawSub.isEmpty ? nil : rawSub, botId: botId, target: ref.target ?? "local", taskId: ref.taskId, terminalId: resolvedTermId.isEmpty ? nil : resolvedTermId, closable: ref.closable ?? true)
        case .browser:
            if let rawURL = ref.url?.trimmingCharacters(in: .whitespacesAndNewlines), let loopback = parseLoopbackHttpLink(rawURL) { let resolvedTarget = (ref.target ?? "").trimmingCharacters(in: .whitespacesAndNewlines); let rawTitle = (ref.title ?? "").trimmingCharacters(in: .whitespacesAndNewlines); var built = browserTab(target: resolvedTarget.isEmpty ? "local" : resolvedTarget, port: loopback.port, title: rawTitle.isEmpty ? nil : rawTitle, path: loopback.path, botId: botId, defaultTitle: L.t("stageBrowserTab")); built.closable = ref.closable ?? true; return built }; let rawTitle = (ref.title ?? "").trimmingCharacters(in: .whitespacesAndNewlines); let rawSub = (ref.subtitle ?? "").trimmingCharacters(in: .whitespacesAndNewlines); let fallbackSub = ref.url ?? ref.resourceUri; return StageTab(id: ref.resolvedId, kind: kind, rawKind: ref.kind, title: rawTitle.isEmpty ? L.t("stageBrowserTab") : rawTitle, subtitle: rawSub.isEmpty ? fallbackSub : rawSub, botId: botId, path: ref.path, url: ref.url, resourceUri: ref.resourceUri, target: ref.target, closable: ref.closable ?? true)
        case .artifact, .mcpApp: let rawTitle = (ref.title ?? "").trimmingCharacters(in: .whitespacesAndNewlines); let rawSub = (ref.subtitle ?? "").trimmingCharacters(in: .whitespacesAndNewlines); let fallbackSub = ref.url ?? ref.resourceUri; return StageTab(id: ref.resolvedId, kind: kind, rawKind: ref.kind, title: rawTitle.isEmpty ? ref.kind : rawTitle, subtitle: rawSub.isEmpty ? fallbackSub : rawSub, botId: botId, path: ref.path, url: ref.url, resourceUri: ref.resourceUri, target: ref.target, closable: ref.closable ?? true)
        }
    }
    static func tab(from ev: StageOpenEvent, filesTitle: String, desktopTitle: String, newTabTitle: String) -> StageTab { let ref = StageRef(id: ev.id, kind: ev.kind, title: ev.title, subtitle: ev.subtitle, path: ev.path, url: ev.url, resourceUri: ev.resourceUri, target: ev.target, taskId: ev.taskId, rippleId: ev.rippleId, closable: ev.closable, createdAt: ev.createdAt); return tab(from: ref, botId: ev.botId, filesTitle: filesTitle, desktopTitle: desktopTitle, newTabTitle: newTabTitle) }; static func upsert(_ state: BotStageState, tab: StageTab, activate: Bool = true) -> BotStageState { var next = state; if let idx = next.tabs.firstIndex(where: { $0.id == tab.id }) { next.tabs[idx] = tab } else { next.tabs.append(tab) }; if activate || next.activeTabId.isEmpty { next.activeTabId = tab.id }; return next }
    static func replaceNewOrOpen(_ state: BotStageState, tab: StageTab) -> BotStageState { guard let active = state.activeTab, active.kind == .new else { return upsert(state, tab: tab, activate: true) }; var next = state; if let existingIdx = next.tabs.firstIndex(where: { $0.id == tab.id }) { next.tabs[existingIdx] = tab; next.tabs.removeAll { $0.id == active.id }; next.activeTabId = tab.id; return next }; if let newIdx = next.tabs.firstIndex(where: { $0.id == active.id }) { next.tabs[newIdx] = tab; next.activeTabId = tab.id; return next }; return upsert(state, tab: tab, activate: true) }; static func close(_ state: BotStageState, tabId: String, newTabTitle: String) -> BotStageState { guard let idx = state.tabs.firstIndex(where: { $0.id == tabId }) else { return state }; var next = state; next.tabs.remove(at: idx); if next.tabs.isEmpty { let fresh = newTab(title: newTabTitle); next.tabs = [fresh]; next.activeTabId = fresh.id; return next }; if next.activeTabId == tabId { let pick = min(idx, next.tabs.count - 1); next.activeTabId = next.tabs[pick].id }; return next }
    static func replaceTab(_ state: BotStageState, oldTabId: String, with nextTab: StageTab) -> BotStageState {
        var next = state
        if let existingIdx = next.tabs.firstIndex(where: { $0.id == nextTab.id }), nextTab.id != oldTabId {
            next.tabs[existingIdx] = nextTab
            next.tabs.removeAll { $0.id == oldTabId }
            if next.activeTabId == oldTabId { next.activeTabId = nextTab.id }
            return next
        }
        if let idx = next.tabs.firstIndex(where: { $0.id == oldTabId }) {
            next.tabs[idx] = nextTab
            if next.activeTabId == oldTabId { next.activeTabId = nextTab.id }
            return next
        }
        return upsert(state, tab: nextTab, activate: true)
    }; static func ensureNonEmpty(_ state: BotStageState, newTabTitle: String) -> BotStageState { if state.tabs.isEmpty { var next = state; let fresh = newTab(title: newTabTitle); next.tabs = [fresh]; next.activeTabId = fresh.id; return next }; if !state.tabs.contains(where: { $0.id == state.activeTabId }) { var next = state; next.activeTabId = state.tabs[0].id; return next }; return state }
}
enum DesktopFullscreenMode: Equatable, Sendable { case none; case page; case display }; enum DesktopFullscreenAction: Equatable, Sendable { case togglePage; case toggleDisplay; case systemFullscreenChanged(Bool); case landscapeChanged(Bool); case reset }; enum DesktopFullscreenWindowEffect: Equatable, Sendable { case none; case enterSystemFullscreen; case exitSystemFullscreen }; struct DesktopFullscreenState: Equatable, Sendable { var mode: DesktopFullscreenMode = .none; var enteredSystemByStage: Bool = false; var pendingModeAfterSystemExit: DesktopFullscreenMode? = nil; var autoEnteredByLandscape: Bool = false; var dismissedLandscapeAuto: Bool = false }; struct DesktopFullscreenTransition: Equatable, Sendable { var next: DesktopFullscreenState; var effect: DesktopFullscreenWindowEffect }
enum DesktopFullscreenReducer {
    static func reduce(state: DesktopFullscreenState, action: DesktopFullscreenAction, supportsDisplay: Bool, windowIsSystemFullscreen: Bool, inCompactLandscape: Bool = false) -> DesktopFullscreenTransition {
        switch action {
        case .togglePage: switch state.mode { case .none: return DesktopFullscreenTransition(next: DesktopFullscreenState(mode: .page), effect: .none); case .page: return DesktopFullscreenTransition(next: DesktopFullscreenState(mode: .none, dismissedLandscapeAuto: inCompactLandscape), effect: .none); case .display: if state.enteredSystemByStage && windowIsSystemFullscreen { return DesktopFullscreenTransition(next: DesktopFullscreenState(mode: .page, enteredSystemByStage: false, pendingModeAfterSystemExit: .page), effect: .exitSystemFullscreen) }; return DesktopFullscreenTransition(next: DesktopFullscreenState(mode: .page), effect: .none) }; case .toggleDisplay: guard supportsDisplay else { return reduce(state: state, action: .togglePage, supportsDisplay: false, windowIsSystemFullscreen: windowIsSystemFullscreen, inCompactLandscape: inCompactLandscape) }; if state.mode == .display { let shouldExit = state.enteredSystemByStage && windowIsSystemFullscreen; return DesktopFullscreenTransition(next: DesktopFullscreenState(mode: .none), effect: shouldExit ? .exitSystemFullscreen : .none) }; if windowIsSystemFullscreen { return DesktopFullscreenTransition(next: DesktopFullscreenState(mode: .display, enteredSystemByStage: false), effect: .none) }; return DesktopFullscreenTransition(next: DesktopFullscreenState(mode: .display, enteredSystemByStage: true), effect: .enterSystemFullscreen)
        case let .landscapeChanged(isCompactLandscapeDesktop): if isCompactLandscapeDesktop { if state.mode == .none && !state.dismissedLandscapeAuto { return DesktopFullscreenTransition(next: DesktopFullscreenState(mode: .page, autoEnteredByLandscape: true, dismissedLandscapeAuto: false), effect: .none) }; return DesktopFullscreenTransition(next: state, effect: .none) }; var next = state; next.dismissedLandscapeAuto = false; if next.mode == .page && next.autoEnteredByLandscape { next.mode = .none; next.autoEnteredByLandscape = false }; return DesktopFullscreenTransition(next: next, effect: .none); case let .systemFullscreenChanged(isSystem): if !isSystem { if let pending = state.pendingModeAfterSystemExit { return DesktopFullscreenTransition(next: DesktopFullscreenState(mode: pending), effect: .none) }; if state.mode == .display { return DesktopFullscreenTransition(next: DesktopFullscreenState(mode: .none), effect: .none) }; var next = state; next.enteredSystemByStage = false; return DesktopFullscreenTransition(next: next, effect: .none) }; return DesktopFullscreenTransition(next: state, effect: .none); case .reset: let shouldExit = state.enteredSystemByStage && windowIsSystemFullscreen; return DesktopFullscreenTransition(next: DesktopFullscreenState(mode: .none), effect: shouldExit ? .exitSystemFullscreen : .none)
        }
    }
}
