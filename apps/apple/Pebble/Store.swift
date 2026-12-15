import Foundation
import Observation
import SwiftUI
#if os(macOS)
import AppKit
#endif

@MainActor
@Observable
final class HubStore {
    var ephemeralPrefs: Bool = false
    var themePref: String {
        didSet {
            let normalized = normalizeThemePref(themePref)
            if themePref != normalized {
                themePref = normalized
                return
            }
            if !ephemeralPrefs {
                UserDefaults.standard.set(themePref, forKey: "bothub.theme")
            }
            PlatformAppearance.shared.apply(themePref: themePref)
        }
    }
    var langPref: String {
        didSet {
            if !ephemeralPrefs {
                UserDefaults.standard.set(langPref, forKey: "bothub.lang")
            }
            L.lang = lang
            #if os(iOS)
            if !ephemeralPrefs {
                PebbleSharedStore.setPreferredLang(lang)
            }
            #endif
        }
    }
    var tsBound: Bool {
        didSet {
            if !ephemeralPrefs {
                UserDefaults.standard.set(tsBound, forKey: "bothub.tsBound")
            }
        }
    }
    var tsControlUrl: String {
        didSet {
            if !ephemeralPrefs {
                UserDefaults.standard.set(tsControlUrl, forKey: "bothub.tsControlUrl")
            }
        }
    }
    var showMenuBarIcon: Bool {
        didSet {
            if !ephemeralPrefs {
                UserDefaults.standard.set(showMenuBarIcon, forKey: "pebble.mac.showMenuBar")
            }
        }
    }

    var servers: [ServerProfile] = []
    var activeServerId: String?
    var ephemeralServer: ServerProfile? = nil
    var connState: ConnState = .idle
    var connError = ""
    var baseURL = ""
    var authToken = ""
    var isTailcat = false
    var isTailscale = false
    var online = false

    var bots: [BotStatus] = [] {
        didSet {
            botsRevision &+= 1
            #if os(iOS)
            if bots.count != oldValue.count || zip(bots, oldValue).contains(where: {
                $0.id != $1.id || $0.name != $1.name || $0.avatar != $1.avatar || $0.color != $1.color
            }) {
                syncNotificationBotCache()
            }
            #endif
        }
    }
    var trashedBots: [TrashedBotSummary] = []
    var msgs: [String: [ChatMessage]] = [:]
    var messageSyncSeq: [String: Int] = [:]
    var loadingMessageBots: Set<String> = []
    var last: [String: ChatMessage] = [:] {
        didSet {
            lastRevision &+= 1
        }
    }
    var unread: [String: Int] = [:] {
        didSet {
            if unread != oldValue { syncAppBadge() }
        }
    }
    var isAppActive = true
    @ObservationIgnored var tools: [String: String] = [:]
    var settings: SettingsData?
    var pinnedBotIds: [String] = UserDefaults.standard.stringArray(forKey: BotListLayoutState.pinnedDefaultsKey) ?? []
    var meshStatus: MeshStatus? = nil
    var localEmbedStatus: LocalEmbedStatus? = nil
    var cacheWindowProfiles: [CacheWindowProfile] = []
    var activeCacheProbes: [CacheProbeJob] = []
    var contextStats: ContextStatsSummary?
    var models: [String: [String]] = [:] {
        didSet {
            groupedModelsCache.removeAll(keepingCapacity: true)
            compactModelDisplayCache.removeAll(keepingCapacity: true)
        }
    }
    var modelNames: [String: [String: String]] = [:] {
        didSet {
            compactModelDisplayCache.removeAll(keepingCapacity: true)
        }
    }
    var modelsGeneration = 0
    var nodes: [NodeInfo] = []
    var terminalsById: [String: TerminalSession] = [:]
    var terminalTargets: [TerminalTarget] = []
    var activeIntranetForwards: [IntranetForwardView] = []
    var pendingIntranetPick: IntranetDevicePickPrompt? = nil
    var projects: [ProjectItem] = []
    var projectStatuses: [String: ProjectStatus] = [:]
    var projectsLoading = false
    var projectsSyncingIds: Set<String> = []
    var projectsSyncingAll = false
    var vaultStatus: VaultStatus?
    var vaultItems: [VaultItemSummary] = []
    var vaultLoading = false
    var vaultRefreshSeq: Int = 0
    var tailcat: TailcatStatus?
    var mobileTailscale: MobileTailscaleStatus?
    var hostTailscale: HostTailscaleStatus?
    var tsBinding = false
    var takeovers: [TakeoverRequest] = [] {
        didSet {
            attentionRevision &+= 1
            if takeovers.count != oldValue.count { syncAppBadge() }
        }
    }
    var questions: [PendingQuestion] = [] {
        didSet {
            attentionRevision &+= 1
            if questions.count != oldValue.count { syncAppBadge() }
        }
    }
    var secrets: [PendingSecretRequest] = [] {
        didSet {
            attentionRevision &+= 1
            if secrets.count != oldValue.count { syncAppBadge() }
        }
    }
    var approvals: [PendingApproval] = [] {
        didSet {
            attentionRevision &+= 1
            if approvals.count != oldValue.count { syncAppBadge() }
        }
    }
    var desktopTargets: [DesktopTarget] = []
    var lanJoinRequests: [LANJoinRequestView] = []
    var lastMeshInviteUsed: MeshInviteUsedEvent? = nil
    var clusterActiveHostId: String = ""
    var desktopClientSameHost: Bool? = nil
    var activeDesktopTarget = ActiveDesktopTarget(target: "local", name: nil, temporary: false, expiresAt: nil)
    var usingStandby = false
    var managedMode = false
    var managedStatusText = ""
    var serverInfo: ServerInfo?
    var unsupportedCaps: Set<String> = []
    var dismissedCompatProto = 0
    var updateStatus: UpdateStatus?
    var updateChecking = false
    var dismissedUpdateVersion = ""
    var routines: [String: [RoutineItem]] = [:]
    var tasks: [String: [BotTask]] = [:]
    @ObservationIgnored var taskEvents: [String: [BotTaskEvent]] = [:]
    @ObservationIgnored var taskTools: [String: String] = [:]
    @ObservationIgnored var taskStreamText: [String: String] = [:]
    var taskUnsequencedToolTick: [String: Int] = [:]
    var taskFetchedMaxSeq: [String: Int64] = [:]
    @ObservationIgnored var liveTurns: [String: LiveTurn] = [:]
    var expandedLiveTurnIds: Set<String> = []
    var expandedAgentReplyIds: Set<String> = []
    var ripples: [String: [Ripple]] = [:]
    var ripplePosts: [String: [RipplePost]] = [:]
    var rippleEventSeq: [String: Int] = [:]
    var rippleFetchedMaxSeq: [String: Int64] = [:]
    var pendingStageOpen: StageOpenEvent?
    var pendingChatInsert: PendingChatInsert?
    var toastMessage: String = ""
    @ObservationIgnored var chatDrafts: [String: String] = [:]
    @ObservationIgnored var chatDraftAttachments: [String: [PendingAttachment]] = [:]
    @ObservationIgnored var botLiveChannels: [String: BotLiveChannel] = [:]
    @ObservationIgnored var taskLiveChannels: [String: TaskLiveChannel] = [:]
    @ObservationIgnored var draftChannels: [String: DraftChannel] = [:]
    @ObservationIgnored var groupedModelsCache: [String: [GroupedModel]] = [:]
    @ObservationIgnored var compactModelDisplayCache: [String: (label: String, thinkingLevel: String?)] = [:]
    @ObservationIgnored var botsRevision: UInt64 = 0
    @ObservationIgnored var lastRevision: UInt64 = 0
    @ObservationIgnored var attentionRevision: UInt64 = 0
    @ObservationIgnored let derivedCache = HubDerivedCacheStore()

    @ObservationIgnored var chatDraftPersistTask: Task<Void, Never>? = nil
    @ObservationIgnored var chatDraftLoadedScope: String = ""
    @ObservationIgnored var toastClearTask: Task<Void, Never>? = nil
    @ObservationIgnored var onManagedSwitchMode: (() async -> Void)? = nil
    @ObservationIgnored var onManagedRetry: (() async -> Void)? = nil

    @ObservationIgnored var activeChat: String?
    @ObservationIgnored var connSeq = 0
    @ObservationIgnored var managedIsRemote = false
    @ObservationIgnored let stream = EventStream()
    @ObservationIgnored let desktopStream = DesktopStreamHub()
    @ObservationIgnored var modelLoadTasks: [String: (UUID, Task<[String], Error>)] = [:]
    @ObservationIgnored var pendingPinnedSync: [String]? = nil
    @ObservationIgnored var pinnedSyncTask: Task<Void, Never>? = nil
    @ObservationIgnored var pinnedSyncTaskID: UUID? = nil
    @ObservationIgnored var messageLoadSeq: [String: Int] = [:]
    @ObservationIgnored var taskLoadSeq: [String: Int] = [:]
    @ObservationIgnored var rippleLoadSeq: [String: Int] = [:]
    @ObservationIgnored let mediaCache = NSCache<NSString, NSData>()
    @ObservationIgnored let chatCache = ChatHistoryCache()
    @ObservationIgnored var activeCacheScope: String? = nil
    @ObservationIgnored var hydratedMessageBots: Set<String> = []
    @ObservationIgnored var syncedMessageBots: Set<String> = []
    @ObservationIgnored var messageEtags: [String: String] = [:]
    @ObservationIgnored var messageUpdateSeq: Int = 0
    @ObservationIgnored var messageUpdatedVer: [String: Int] = [:]
    @ObservationIgnored var sseGen: Int = 0
    @ObservationIgnored var resyncInFlight = false
    @ObservationIgnored var resyncPending = false
    @ObservationIgnored var persistCacheTasks: [String: Task<Void, Never>] = [:]
    @ObservationIgnored var persistBotSnapshotTask: Task<Void, Never>? = nil
    @ObservationIgnored var pendingTurnChunks: [String: PendingTurnChunkBatch] = [:]
    @ObservationIgnored var turnChunkFlushTask: Task<Void, Never>? = nil
    @ObservationIgnored var pendingTaskChunks: [String: String] = [:]
    @ObservationIgnored var taskChunkFlushTask: Task<Void, Never>? = nil
    #if os(iOS)
    @ObservationIgnored private var lastCachedNotificationProfiles: [PebbleNotificationBotProfile] = []

    private func syncNotificationBotCache() {
        guard !ephemeralPrefs else { return }
        let profiles = bots.enumerated().map { idx, bot in
            PebbleNotificationBotProfile(
                id: bot.id,
                name: bot.displayName,
                avatar: normalizePebbleAvatar(bot.avatar),
                color: botColorHex(bot.id, idx, custom: bot.color),
                index: idx
            )
        }
        guard profiles != lastCachedNotificationProfiles else { return }
        lastCachedNotificationProfiles = profiles
        PebbleNotificationBotCache.save(profiles)
    }
    #endif

    private static let explicitOptInCaps: Set<String> = [
        "desktop.v2",
        "desktop.v2_hevc",
        "desktop.v2_remote_video",
    ]

    func supports(_ cap: String) -> Bool {
        if unsupportedCaps.contains(cap) { return false }
        if let info = serverInfo {
            return info.capabilities?.contains(cap) ?? false
        }
        if Self.explicitOptInCaps.contains(cap) {
            return false
        }
        return true
    }

    func markUnsupported(_ cap: String) {
        unsupportedCaps.insert(cap)
    }

    var isClientOutdated: Bool {
        (serverInfo?.protocolVersion ?? 0) > ClientProtocol.current
    }

    var isClientUpgradeRequired: Bool {
        (serverInfo?.minClientProtocol ?? 1) > ClientProtocol.current
    }

    var showCompatBanner: Bool {
        guard let info = serverInfo, info.protocolVersion > ClientProtocol.current else { return false }
        return isClientUpgradeRequired || dismissedCompatProto != info.protocolVersion
    }

    func dismissCompatBanner() {
        if let proto = serverInfo?.protocolVersion {
            dismissedCompatProto = proto
        }
    }

    var effectiveHasUpdate: Bool {
        guard let st = updateStatus else { return false }
        if st.hasUpdate { return true }
        if let ver = st.latest?.version, !ver.isEmpty {
            return isSemVerNewer(ver, than: platformCurrentShortVersion)
        }
        return false
    }

    var showUpdateBanner: Bool {
        guard !isClientUpgradeRequired,
              effectiveHasUpdate,
              let ver = updateStatus?.latest?.version, !ver.isEmpty else { return false }
        return dismissedUpdateVersion != ver
    }

    func dismissUpdateBanner() {
        guard let ver = updateStatus?.latest?.version, !ver.isEmpty else { return }
        dismissedUpdateVersion = ver
        if !ephemeralPrefs {
            UserDefaults.standard.set(ver, forKey: "pebble.dismissedUpdate")
        }
    }

    static func isLocalDesktopTarget(
        _ target: String,
        selfHostId: String = "",
        clusterActiveHostId: String = ""
    ) -> Bool {
        DesktopTargetResolver.isLocal(
            target: target,
            selfHostId: selfHostId,
            clusterActiveHostId: clusterActiveHostId
        )
    }

    func isLocalDesktopTarget(_ target: String) -> Bool {
        let descriptors = desktopTargets.map {
            DesktopTargetDescriptor(
                id: $0.id,
                canonicalId: $0.canonicalId,
                local: $0.local,
                virtual: $0.virtual,
                selfControl: $0.selfControl
            )
        }
        return DesktopTargetResolver.isLocal(
            target: target,
            targets: descriptors,
            selfHostId: serverInfo?.hostId ?? "",
            clusterActiveHostId: clusterActiveHostId
        )
    }

    var effectiveClientSameHost: Bool? {
        desktopClientSameHost ?? serverInfo?.clientSameHost
    }

    func desktopTargetDisplayName(_ target: DesktopTarget) -> String {
        let raw = (target.name ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !raw.isEmpty && raw != "This Device" {
            return raw
        }
        return target.id == "local" ? t("localDesktopName") : target.id
    }

    func isThisDevicePeer(_ peer: MeshPeerItem) -> Bool {
        if let explicit = peer.isClientDevice {
            return explicit
        }
        guard platformCanHostLocalDesktop else {
            return false
        }
        let ident = PlatformDesktopIdentityStore.shared.snapshot()
        if !ident.hostId.isEmpty, peer.id.caseInsensitiveCompare(ident.hostId) == .orderedSame {
            return true
        }
        if !ident.nodeId.isEmpty, peer.id.caseInsensitiveCompare(ident.nodeId) == .orderedSame {
            return true
        }
        if peer.isSelf {
            return effectiveClientSameHost ?? (managedMode ? !managedIsRemote : DesktopTargetResolver.isLoopbackURL(baseURL))
        }
        return false
    }

    func isSelfControlDesktopTarget(_ target: String) -> Bool {
        let descriptors = desktopTargets.map {
            DesktopTargetDescriptor(
                id: $0.id,
                canonicalId: $0.canonicalId,
                local: $0.local,
                virtual: $0.virtual,
                selfControl: $0.selfControl
            )
        }
        let ident = PlatformDesktopIdentityStore.shared.snapshot()
        return DesktopTargetResolver.isSelfControl(
            target: target,
            targets: descriptors,
            selfHostId: serverInfo?.hostId ?? "",
            clusterActiveHostId: clusterActiveHostId,
            canHostLocalDesktop: platformCanHostLocalDesktop,
            clientSameHost: effectiveClientSameHost,
            managedLocal: managedMode && !managedIsRemote,
            managedRemote: managedMode && managedIsRemote,
            baseURL: baseURL,
            localClientHostId: ident.hostId,
            localClientNodeId: ident.nodeId
        )
    }

    init(
        autoConnect: Bool = true,
        managedMode: Bool = false,
        ephemeralPrefs: Bool = false,
        initialThemePref: String? = nil,
        initialLangPref: String? = nil
    ) {
        self.managedMode = managedMode
        self.ephemeralPrefs = ephemeralPrefs
        let d = UserDefaults.standard
        themePref = normalizeThemePref(initialThemePref ?? d.string(forKey: "bothub.theme"))
        langPref = initialLangPref ?? d.string(forKey: "bothub.lang") ?? "system"
        tsBound = d.bool(forKey: "bothub.tsBound")
        tsControlUrl = d.string(forKey: "bothub.tsControlUrl") ?? ""
        showMenuBarIcon = d.object(forKey: "pebble.mac.showMenuBar") as? Bool ?? true
        dismissedUpdateVersion = d.string(forKey: "pebble.dismissedUpdate") ?? ""
        PlatformAppearance.shared.apply(themePref: themePref)
        L.lang = lang
        #if os(iOS)
        if !ephemeralPrefs {
            PebbleSharedStore.setPreferredLang(lang)
        }
        #endif
        if managedMode && !ephemeralPrefs {
            let env = ProcessInfo.processInfo.environment
            let customDataDir = !(env["PEBBLE_DATA_DIR"] ?? "").isEmpty || !(env["BOT_HUB_DATA_DIR"] ?? "").isEmpty
            if !customDataDir, let savedScope = d.string(forKey: "pebble.mac.lastCacheScope"), !savedScope.isEmpty {
                prehydrateCachedScope(savedScope)
            }
            if !customDataDir, let savedMode = d.string(forKey: "pebble.mac.lastMode"), !savedMode.isEmpty {
                connState = .connecting
            }
        }
        if autoConnect {
            if let data = SecureStore.read("servers"), let list = try? JSONDecoder().decode([ServerProfile].self, from: data) {
                servers = list
            }
            let savedActive = UserDefaults.standard.string(forKey: "bothub.active")
            let target = servers.first { $0.id == savedActive } ?? servers.first
            activeServerId = target?.id
            if tsBound {
                Task {
                    _ = await Tunnel.tailscaleStart(controlUrl: tsControlUrl)
                    await refreshMobileTailscale(includePeers: true)
                }
            }
            if let target {
                if !ephemeralPrefs {
                    prehydrateCachedScope("profile:\(target.id)")
                }
                connState = .connecting
                Task { await connectProfile(target) }
            }
        }
    }

    var lang: String { langPref == "zh-CN" || langPref == "en" ? langPref : L.systemLang }

    func t(_ key: String, _ vars: [String: Any] = [:]) -> String {
        _ = lang
        return L.t(key, vars)
    }

    var activeServer: ServerProfile? { ephemeralServer ?? servers.first { $0.id == activeServerId } }
    var api: APIClient { APIClient(base: baseURL, token: authToken) }
    var isConnected: Bool { connState == .connected }
    var showContextStatsInChat: Bool { settings?.sessionContext?.showContextStats == true }

    func showContextStatsInChat(for botId: String?, override: SessionContextConfig? = nil) -> Bool {
        if let v = override?.showContextStats { return v }
        if let botId, let v = bots.first(where: { $0.id == botId })?.sessionContext?.showContextStats {
            return v
        }
        return showContextStatsInChat
    }

    func effectiveFallbackTtlSec(for botId: String?, override: SessionContextConfig? = nil) -> Int {
        if let v = override?.fallbackTtlSec, v > 0 { return v }
        if let botId, let v = bots.first(where: { $0.id == botId })?.sessionContext?.fallbackTtlSec, v > 0 {
            return v
        }
        if let v = settings?.sessionContext?.fallbackTtlSec, v > 0 { return v }
        return 300
    }

    func effectiveContextWindowTokens(for botId: String?, override: SessionContextConfig? = nil) -> Int {
        if let v = override?.contextWindowTokens, v > 0 { return v }
        if let botId, let v = bots.first(where: { $0.id == botId })?.sessionContext?.contextWindowTokens, v > 0 {
            return v
        }
        if let v = settings?.sessionContext?.contextWindowTokens, v > 0 { return v }
        return defaultContextWindowTokens
    }

    func normalizeEndpointURL(_ raw: String) -> String {
        raw.trimmingCharacters(in: .whitespacesAndNewlines)
            .replacingOccurrences(of: "/+$", with: "", options: .regularExpression)
    }

    func performAPI<T>(_ op: (APIClient) async throws -> T) async throws -> T {
        let usedClient = api
        do {
            return try await op(usedClient)
        } catch let err as HubError where err.unauthorized {
            #if os(macOS)
            if !ephemeralPrefs && managedMode && DesktopHostManager.shared.ready {
                await DesktopHostManager.shared.refreshStatus()
                let snap = DesktopHostManager.shared.snapshot
                let snapURL = normalizeEndpointURL(snap.activeUrl)
                if !snapURL.isEmpty, snapURL == baseURL, snap.activeToken != usedClient.token {
                    if authToken != snap.activeToken {
                        authToken = snap.activeToken
                        PushManager.shared.configureConnection(base: baseURL, token: snap.activeToken)
                        startStream(baseURL, snap.activeToken)
                    }
                    do {
                        return try await op(api)
                    } catch let retryErr as HubError where retryErr.unauthorized {
                        online = false
                        connState = .unauthorized
                        connError = L.t("needsToken")
                        stream.stop()
                        throw retryErr
                    }
                }
            }
            #endif
            online = false
            connState = .unauthorized
            connError = L.t("needsToken")
            stream.stop()
            throw err
        }
    }

    func callAPI<T: Decodable>(_ path: String, method: String = "GET", body: [String: Any]? = nil, timeout: TimeInterval = 45, as: T.Type = T.self) async throws -> T {
        try await performAPI { try await $0.call(path, method: method, body: body, timeout: timeout, as: T.self) }
    }

    func rawAPI(_ path: String, method: String = "GET", body: [String: Any]? = nil, timeout: TimeInterval = 45, requireSameOrigin: Bool = false) async throws -> Data {
        try await performAPI { try await $0.raw(path, method: method, body: body, timeout: timeout, requireSameOrigin: requireSameOrigin) }
    }

    func persistServers() {
        guard !ephemeralPrefs else { return }
        SecureStore.write("servers", try? JSONEncoder().encode(servers))
        UserDefaults.standard.set(activeServerId, forKey: "bothub.active")
    }
}
