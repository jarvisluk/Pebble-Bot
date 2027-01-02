import Foundation; import Observation
import SwiftUI
#if os(macOS)
import AppKit
#endif
@MainActor @Observable
final class HubStore {
    var ephemeralPrefs: Bool = false
    var themePref: String { didSet { let normalized = normalizeThemePref(themePref); if themePref != normalized { themePref = normalized; return }; if !ephemeralPrefs { UserDefaults.standard.set(themePref, forKey: "bothub.theme") }; PlatformAppearance.shared.apply(themePref: themePref) } }
    var langPref: String {
        didSet {
            if !ephemeralPrefs { UserDefaults.standard.set(langPref, forKey: "bothub.lang") }
            L.lang = lang
            #if os(iOS)
            if !ephemeralPrefs { PebbleSharedStore.setPreferredLang(langPref == "system" ? "system" : lang) }
            #endif
        }
    }
    var tsBound: Bool { didSet { if !ephemeralPrefs { UserDefaults.standard.set(tsBound, forKey: "bothub.tsBound") } } }
    var tsControlUrl: String { didSet { if !ephemeralPrefs { UserDefaults.standard.set(tsControlUrl, forKey: "bothub.tsControlUrl") } } }
    var showMenuBarIcon: Bool { didSet { if !ephemeralPrefs { UserDefaults.standard.set(showMenuBarIcon, forKey: "pebble.mac.showMenuBar") } } }
    var vaultBiometricLockEnabled: Bool { didSet { if !ephemeralPrefs { UserDefaults.standard.set(vaultBiometricLockEnabled, forKey: "bothub.vaultBiometricLockEnabled") }; if !vaultBiometricLockEnabled { VaultBiometricGuard.invalidateSession() } } }
    var servers: [ServerProfile] = []
    var activeServerId: String?
    var ephemeralServer: ServerProfile? = nil; var connState: ConnState = .idle; var connError = ""; var baseURL = ""; var authToken = ""; var isTailcat = false; var isTailscale = false; var online = false
    var bots: [BotStatus] = [] {
        didSet {
            botsRevision &+= 1
            #if os(iOS)
            if bots.count != oldValue.count || zip(bots, oldValue).contains(where: { $0.id != $1.id || $0.name != $1.name || $0.avatar != $1.avatar || $0.color != $1.color }) { syncNotificationBotCache() }
            #endif
        }
    }
    var trashedBots: [TrashedBotSummary] = []; var msgs: [String: [ChatMessage]] = [:]; @ObservationIgnored var liveMessageIds: [String: Set<String>] = [:]; var messageSyncSeq: [String: Int] = [:]; var loadingMessageBots: Set<String> = []
    var messageWindows: [String: ChatMessageWindowState] = [:]
    var botReadStates: [String: BotReadStateSnapshot] = [:]
    var last: [String: ChatMessage] = [:] { didSet { lastRevision &+= 1 } }
    var unread: [String: Int] = [:] { didSet { if unread != oldValue { syncAppBadge() } } }
    var isAppActive = true {
        didSet {
            if isAppActive && !oldValue {
                refreshDetectedTimezone()
            }
            if isAppActive != oldValue {
                refreshPresence()
                if isAppActive {
                    scheduleComposerPredictionTrigger(debounceMs: ComposerPredictionLogic.onDemandDebounceMs, resetHold: true)
                } else {
                    cancelPendingComposerPredictionTrigger()
                }
            }
        }
    }
    var detectedTimezone: String = TimeZone.autoupdatingCurrent.identifier
    var detectedTimezoneOffsetSec: Int = TimeZone.autoupdatingCurrent.secondsFromGMT()
    var dismissedTimezonePairs: Set<String> = []
    var timezoneSwitching: Bool = false
    @ObservationIgnored private var timezoneObserver: NSObjectProtocol? = nil
    @ObservationIgnored var isMainWindowOpen = true {
        didSet {
            if isMainWindowOpen != oldValue {
                refreshPresence()
                if isMainWindowOpen {
                    scheduleComposerPredictionTrigger(debounceMs: ComposerPredictionLogic.onDemandDebounceMs, resetHold: true)
                } else {
                    cancelPendingComposerPredictionTrigger()
                }
            }
        }
    }
    @ObservationIgnored var tools: [String: String] = [:]
    @ObservationIgnored var composerPredEpochs: [String: UInt64] = [:]
    @ObservationIgnored var composerPredTriggerTracker = ComposerPredictionTriggerTracker()
    @ObservationIgnored var composerPredDebounceTask: Task<Void, Never>? = nil
    @ObservationIgnored var composerPredDebounceToken: UUID? = nil
    @ObservationIgnored var composerPredHoldUntil: ContinuousClock.Instant? = nil
    @ObservationIgnored var composerPredRequestTasks: [String: (UUID, Task<Void, Never>)] = [:]
    @ObservationIgnored var composerLiveEmptyByBot: [String: Bool] = [:]
    var settings: SettingsData?
    var localChatDetailPref: LocalChatDetailPref? = LocalChatDetailStore.load()
    var botListLayout: BotListLayoutState = BotListLayoutState.load()
    var botSortMode: BotSortMode = BotSortMode(rawValue: UserDefaults.standard.string(forKey: "bothub_bot_sort_mode") ?? "") ?? .recent {
        didSet {
            if !ephemeralPrefs, botSortMode != oldValue {
                UserDefaults.standard.set(botSortMode.rawValue, forKey: "bothub_bot_sort_mode")
            }
        }
    }
    var pinnedBotIds: [String] = UserDefaults.standard.stringArray(forKey: BotListLayoutState.pinnedDefaultsKey) ?? [] {
        didSet {
            if botListLayout.pinnedIds != pinnedBotIds {
                var next = botListLayout
                next.pinnedIds = pinnedBotIds
                botListLayout = next
            }
        }
    }
    var meshStatus: MeshStatus? = nil; var clusterStatus: ClusterStatus? = nil; var liveOfflinePrimaryHosts: [PrimaryHostOfflineAlert]? = nil; var systemAlerts: [SystemAlert] = []; var localEmbedStatus: LocalEmbedStatus? = nil; var cacheWindowProfiles: [CacheWindowProfile] = []; var activeCacheProbes: [CacheProbeJob] = []
    var effectiveOfflinePrimaryHosts: [PrimaryHostOfflineAlert] { liveOfflinePrimaryHosts ?? clusterStatus?.offlinePrimaryHosts ?? [] }
    var contextStats: ContextStatsSummary?
    var models: [String: [String]] = [:] { didSet { groupedModelsCache.removeAll(keepingCapacity: true); compactModelDisplayCache.removeAll(keepingCapacity: true) } }
    var modelNames: [String: [String: String]] = [:] { didSet { compactModelDisplayCache.removeAll(keepingCapacity: true) } }
    var modelsGeneration = 0; var nodes: [NodeInfo] = [] { didSet { nodesRevision &+= 1 } }; var terminalsById: [String: TerminalSession] = [:]; var terminalTargets: [TerminalTarget] = []; var activeIntranetForwards: [IntranetForwardView] = []; var pendingIntranetPick: IntranetDevicePickPrompt? = nil; var projects: [ProjectItem] = []; var projectStatuses: [String: ProjectStatus] = [:]; var projectsLoading = false; var projectsSyncingIds: Set<String> = []; var projectsSyncingAll = false
    var vaultStatus: VaultStatus?
    var vaultItems: [VaultItemSummary] = []; var vaultSyncConflicts: [VaultSyncConflict] = []; var vaultProtectedItemIds: [String: String] = [:]; var vaultBoundRefCounts: [String: Int] = [:]; var vaultLoading = false; var vaultRefreshSeq: Int = 0
    var tailcat: TailcatStatus?; var mobileTailscale: MobileTailscaleStatus?; var hostTailscale: HostTailscaleStatus?
    var tsBinding = false
    @ObservationIgnored var tsAuthBrowser = TailscaleAuthBrowserCoordinator()
    @ObservationIgnored var tsAuthBrowserConfigured = false
    @ObservationIgnored var tsAuthWatchTask: Task<Void, Never>? = nil
    var takeovers: [TakeoverRequest] = [] { didSet { attentionRevision &+= 1; if takeovers.count != oldValue.count { syncAppBadge() } } }
    var questions: [PendingQuestion] = [] { didSet { attentionRevision &+= 1; if questions.count != oldValue.count { syncAppBadge() } } }
    var secrets: [PendingSecretRequest] = [] { didSet { attentionRevision &+= 1; if secrets.count != oldValue.count { syncAppBadge() } } }
    var approvals: [PendingApproval] = [] { didSet { attentionRevision &+= 1; if approvals.count != oldValue.count { syncAppBadge() } } }
    var desktopTargets: [DesktopTarget] = [] { didSet { desktopTargetsRevision &+= 1 } }; var desktopMachines: [DesktopMachine] = []; var physicalDesktopTargets: [DesktopTarget] { DesktopTargetHelpers.filterPhysicalTargets(desktopTargets) }; var lanJoinRequests: [LANJoinRequestView] = []; var lastMeshInviteUsed: MeshInviteUsedEvent? = nil; var pendingOwnerPINPrompt: OwnerPINPromptState? = nil; @ObservationIgnored var ownerPINContinuation: CheckedContinuation<String?, Never>? = nil; var clusterActiveHostId: String = ""; var desktopClientSameHost: Bool? = nil; var activeDesktopTarget = ActiveDesktopTarget(target: "local", name: nil, temporary: false, expiresAt: nil); var usingStandby = false; var managedMode = false; var managedStatusText = ""
    var serverInfo: ServerInfo?
    var unsupportedCaps: Set<String> = []; var dismissedCompatProto = 0; var dismissedCompatClientVer = ""
    var updateStatus: UpdateStatus?
    var appleDistributionChannel: AppleDistributionChannel = platformAppleDistributionChannel
    var appStorePublishedVersion: String? = nil
    @ObservationIgnored var distributionChannelResolved = false
    @ObservationIgnored var lastAppStoreLookupFailedAt: TimeInterval = 0
    @ObservationIgnored var appStoreLookupTask: Task<Void, Never>? = nil
    var updateChecking = false; var dismissedUpdateVersion = ""; var routines: [String: [RoutineItem]] = [:]; var tasks: [String: [BotTask]] = [:] { didSet { tasksRevision &+= 1 } }; var pinnedArtifacts: [String: [PinnedArtifact]] = [:]; var wakeupsByTarget: [String: [DeferredWakeup]] = [:]
    @ObservationIgnored var taskEvents: [String: [BotTaskEvent]] = [:]
    @ObservationIgnored var taskTools: [String: String] = [:]
    @ObservationIgnored var taskStreamText: [String: String] = [:]
    var taskUnsequencedToolTick: [String: Int] = [:]; var taskFetchedMaxSeq: [String: Int64] = [:]
    @ObservationIgnored var liveTurns: [String: LiveTurn] = [:]
    var expandedLiveTurnIds: Set<String> = []; var expandedAgentReplyIds: Set<String> = []; var expandedBubbleIds: Set<String> = []; var ripples: [String: [Ripple]] = [:] { didSet { ripplesRevision &+= 1 } }; var ripplePosts: [String: [RipplePost]] = [:]; var rippleEventSeq: [String: Int] = [:]; var rippleFetchedMaxSeq: [String: Int64] = [:]
    var pendingStageOpen: StageOpenEvent?; var pendingClosedTerminalId: String? = nil; var pendingChatInsert: PendingChatInsert?
    @ObservationIgnored var clusterStatusRefreshTask: Task<Void, Never>? = nil
    @ObservationIgnored var lastClusterStatusRefreshAt: TimeInterval = 0
    var toastMessage: String = ""
    var toastActionLabel: String = ""
    @ObservationIgnored var toastAction: (() -> Void)? = nil
    @ObservationIgnored var chatDrafts: [String: String] = [:]
    @ObservationIgnored var chatDraftAttachments: [String: [PendingAttachment]] = [:]
    @ObservationIgnored var chatDraftPendingForwards: [String: PendingForward] = [:]
    @ObservationIgnored var composerSessions: [String: HubComposerSession] = [:]
    @ObservationIgnored var botLiveChannels: [String: BotLiveChannel] = [:]
    @ObservationIgnored var taskLiveChannels: [String: TaskLiveChannel] = [:]
    @ObservationIgnored var botTaskSummaryChannels: [String: BotTaskSummaryChannel] = [:]
    @ObservationIgnored var tasksById: [String: BotTask] = [:]
    @ObservationIgnored var draftChannels: [String: DraftChannel] = [:]
    @ObservationIgnored var groupedModelsCache: [String: [GroupedModel]] = [:]
    @ObservationIgnored var modelCatalogRowsCache: [String: [ModelCatalogRow]] = [:]
    @ObservationIgnored var modelCatalogIndexCache: [String: ModelCatalogIndex] = [:]
    @ObservationIgnored var compactModelDisplayCache: [String: (label: String, thinkingLevel: String?)] = [:]
    @ObservationIgnored var botsRevision: UInt64 = 0
    @ObservationIgnored var lastRevision: UInt64 = 0
    @ObservationIgnored var attentionRevision: UInt64 = 0
    @ObservationIgnored var nodesRevision: UInt64 = 0
    @ObservationIgnored var desktopTargetsRevision: UInt64 = 0
    @ObservationIgnored var tasksRevision: UInt64 = 0
    @ObservationIgnored var ripplesRevision: UInt64 = 0
    @ObservationIgnored let derivedCache = HubDerivedCacheStore()
    @ObservationIgnored var chatDraftPersistTask: Task<Void, Never>? = nil
    @ObservationIgnored var chatDraftLoadedScope: String = ""
    @ObservationIgnored var toastClearTask: Task<Void, Never>? = nil
    @ObservationIgnored var onManagedSwitchMode: (() async -> Void)? = nil
    @ObservationIgnored var onManagedRetry: (() async -> Void)? = nil
    @ObservationIgnored private var silentReconnectDepth: Int = 0
    @ObservationIgnored private var silentReconnectWaiters: [UUID: CheckedContinuation<Void, Never>] = [:]
    @ObservationIgnored private var inFlightSilentReconnectTask: Task<Bool, Never>? = nil
    func beginSilentReconnectGate() {
        silentReconnectDepth += 1
    }
    func endSilentReconnectGate() {
        silentReconnectDepth = max(0, silentReconnectDepth - 1)
        guard silentReconnectDepth == 0 else { return }
        let waiters = silentReconnectWaiters
        silentReconnectWaiters.removeAll()
        for (_, cont) in waiters { cont.resume() }
    }
    func runSilentReconnectOnce(error: HubError? = nil) async -> Bool {
        if let existing = inFlightSilentReconnectTask {
            return await existing.value
        }
        let task = Task<Bool, Never> { @MainActor [weak self] in
            guard let self else { return false }
            self.beginSilentReconnectGate()
            defer {
                self.inFlightSilentReconnectTask = nil
                self.endSilentReconnectGate()
            }
            if let error, (error.isPeerTokenMismatch || error.unauthorized),
               let active = self.activeServer, !self.ephemeralPrefs, !active.id.isEmpty,
               let offendingPeer = Self.extractUnauthorizedPeerShortID(from: error) {
                ProfileRouteHintsStore.shared.demotePeer(profileId: active.id, peerId: offendingPeer)
            }
            await self.reconnect(silent: true)
            return self.isConnected && !self.baseURL.isEmpty
        }
        inFlightSilentReconnectTask = task
        return await task.value
    }
    func waitForSilentReconnectIfNeeded(timeout: TimeInterval = 7.0) async {
        guard silentReconnectDepth > 0 else { return }
        let id = UUID()
        let timeoutTask = Task { @MainActor [weak self] in
            try? await Task.sleep(nanoseconds: UInt64(max(0.1, timeout) * 1_000_000_000))
            guard let self, let cont = self.silentReconnectWaiters.removeValue(forKey: id) else { return }
            cont.resume()
        }
        await withTaskCancellationHandler {
            await withCheckedContinuation { (cont: CheckedContinuation<Void, Never>) in
                if silentReconnectDepth == 0 {
                    cont.resume()
                } else {
                    silentReconnectWaiters[id] = cont
                }
            }
        } onCancel: {
            Task { @MainActor [weak self] in
                guard let self, let cont = self.silentReconnectWaiters.removeValue(forKey: id) else { return }
                cont.resume()
            }
        }
        timeoutTask.cancel()
    }
    @ObservationIgnored var activeChat: String? {
        didSet {
            if let oldValue, oldValue != activeChat {
                cancelMessageRetry(for: oldValue)
            }
            if oldValue != activeChat {
                refreshPresence()
            }
        }
    }
    @ObservationIgnored let presenceClientId: String = "apple-\(UUID().uuidString.lowercased())"
    @ObservationIgnored var presenceLastSentState: PresenceStateSnapshot? = nil
    @ObservationIgnored var presenceLastSentAt: TimeInterval? = nil
    @ObservationIgnored var presenceHeartbeatTask: Task<Void, Never>? = nil
    @ObservationIgnored var markReadTasks: [String: Task<Void, Never>] = [:]
    @ObservationIgnored var markReadTaskGen: [String: UInt64] = [:]
    @ObservationIgnored var markReadPendingRollbacks: [String: PendingMarkReadRollback] = [:]
    @ObservationIgnored var lastReportedReadMsgId: [String: String] = [:]
    @ObservationIgnored var isChatAtBottom: [String: Bool] = [:]
    @ObservationIgnored var isMainChatOccludedByStage: Bool = false
    @ObservationIgnored var messageWindowGen: [String: Int] = [:]
    @ObservationIgnored var connSeq = 0
    @ObservationIgnored var lastSilentFailoverAt: Date? = nil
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
    @ObservationIgnored let mediaCache: NSCache<NSString, NSData> = {
        let c = NSCache<NSString, NSData>()
        c.countLimit = 48
        c.totalCostLimit = 24 * 1024 * 1024
        return c
    }()
    @ObservationIgnored let chatCache = ChatHistoryCache()
    @ObservationIgnored let messageOutbox = MessageOutboxStore()
    var botOutbox: [String: [OutboxEntry]] = [:]
    var taskOutbox: [String: [OutboxEntry]] = [:]
    @ObservationIgnored var inFlightOutboxIds: Set<String> = []
    @ObservationIgnored var inFlightOutboxUploads: [String: Task<InboundAttachmentResponse, Error>] = [:]
    @ObservationIgnored var outboxReconcileTasks: [String: Task<Void, Never>] = [:]
    @ObservationIgnored var activeCacheScope: String? = nil
    @ObservationIgnored var hydratedMessageBots: Set<String> = []
    @ObservationIgnored var syncedMessageBots: Set<String> = []
    @ObservationIgnored var messageGapBots: Set<String> = []
    @ObservationIgnored var messageEtags: [String: String] = [:]
    @ObservationIgnored var bootstrapEtag: String = ""
    @ObservationIgnored var projectsEtag: String = ""
    @ObservationIgnored var messageRetryTasks: [String: Task<Void, Never>] = [:]
    @ObservationIgnored var messageRetryTaskTokens: [String: UUID] = [:]
    @ObservationIgnored var messageUpdateSeq: Int = 0
    @ObservationIgnored var messageUpdatedVer: [String: Int] = [:]
    @ObservationIgnored var sseGen: Int = 0
    @ObservationIgnored var resyncInFlight = false
    @ObservationIgnored var resyncPending = false
    @ObservationIgnored var resumeInFlight = false
    @ObservationIgnored var resumePending = false
    @ObservationIgnored var persistCacheTasks: [String: Task<Void, Never>] = [:]
    @ObservationIgnored var persistBotSnapshotTask: Task<Void, Never>? = nil
    @ObservationIgnored var chatCacheHydrationTask: Task<Void, Never>? = nil
    @ObservationIgnored var pendingTurnChunks: [String: PendingTurnChunkBatch] = [:]
    @ObservationIgnored var turnChunkFlushTask: Task<Void, Never>? = nil
    @ObservationIgnored var lastTurnChunkFlushAt: TimeInterval = 0
    @ObservationIgnored var liveTurnHandoffTasks: [String: Task<Void, Never>] = [:]
    @ObservationIgnored var pendingTaskChunks: [String: String] = [:]
    @ObservationIgnored var taskChunkFlushTask: Task<Void, Never>? = nil
    @ObservationIgnored var lastTaskChunkFlushAt: TimeInterval = 0
    @ObservationIgnored var lastSyncMergedRefreshAt: TimeInterval = 0
    @ObservationIgnored var syncMergedRefreshTask: Task<Void, Never>? = nil
    #if os(iOS)
    @ObservationIgnored private var lastCachedNotificationProfiles: [PebbleNotificationBotProfile] = []
    private func syncNotificationBotCache() { guard !ephemeralPrefs else { return }; let profiles = bots.enumerated().map { idx, bot in PebbleNotificationBotProfile(id: bot.id, name: bot.displayName, avatar: normalizePebbleAvatar(bot.avatar), color: botColorHex(bot.id, idx, custom: bot.color), index: idx) }; guard profiles != lastCachedNotificationProfiles else { return }; lastCachedNotificationProfiles = profiles; PebbleNotificationBotCache.save(profiles) }
    #endif
    private static let explicitOptInCaps: Set<String> = [
        "desktop.v2",
        "desktop.v2_hevc",
        "desktop.v2_remote_video",
        "chat.client_msg_id_echo",
        "chat.live_turn_anchor",
        "chat.message_pagination",
        "chat.read_sync",
        "chat.global_search",
    ]
    func supports(_ cap: String) -> Bool { if unsupportedCaps.contains(cap) { return false }; if let info = serverInfo { return info.capabilities?.contains(cap) ?? false }; if Self.explicitOptInCaps.contains(cap) { return false }; return true }
    var serverSupportsClientMsgIDEcho: Bool { supports("chat.client_msg_id_echo") }
    var serverSupportsLiveTurnAnchor: Bool { supports("chat.live_turn_anchor") }
    var serverSupportsMessagePagination: Bool { supports("chat.message_pagination") }
    var serverSupportsReadSync: Bool { supports("chat.read_sync") }
    var serverSupportsGlobalSearch: Bool { supports("chat.global_search") }
    func markUnsupported(_ cap: String) { unsupportedCaps.insert(cap) }
    private var clientUpdateEvaluation: ClientUpdateEvaluation {
        ClientUpdatePolicy.evaluate(
            channel: appleDistributionChannel,
            currentVersion: platformCurrentShortVersion,
            clientProtocol: ClientProtocol.current,
            serverInfo: serverInfo,
            updateStatus: updateStatus,
            appStorePublishedVersion: appStorePublishedVersion,
            dismissedCompatProto: dismissedCompatProto,
            dismissedCompatClientVer: dismissedCompatClientVer
        )
    }
    var requiredMinClientVersion: String { clientUpdateEvaluation.requiredMinClientVersion }
    var isClientHardGatedByUpdate: Bool { clientUpdateEvaluation.isClientHardGatedByUpdate }
    var clientUpdateTargetVersion: String { clientUpdateEvaluation.clientUpdateTargetVersion }
    var clientUpdateAction: ClientUpdateAction? { clientUpdateEvaluation.action }
    var isClientOutdated: Bool { clientUpdateEvaluation.isClientOutdated }
    var isClientUpgradeRequired: Bool { clientUpdateEvaluation.isClientUpgradeRequired }
    var showCompatBanner: Bool { clientUpdateEvaluation.showCompatBanner }
    var compatBannerText: String {
        switch clientUpdateEvaluation.bannerReason {
        case .hardCompatGate(let minVer):
            return t("updateCompatHard", ["version": minVer])
        case .protocolUpgradeRequired:
            return t("clientUpgradeRequired")
        case .softCompatGate(let minVer):
            return t("updateCompatSoft", ["version": minVer])
        case .clientUpdateAvailable(let targetVer):
            return t("clientUpdateNewerAvailable", ["version": targetVer])
        case .protocolNewerOnServer:
            return t("clientUpdateHint")
        case .protocolOlderOnServer:
            let sv = serverInfo?.version ?? "?"
            return t("serverVersionMismatchHint", ["client": platformCurrentShortVersion, "server": sv])
        case .none:
            return ""
        }
    }
    func dismissCompatBanner() {
        let targetVer = clientUpdateTargetVersion
        if !targetVer.isEmpty { dismissedCompatClientVer = targetVer }
        if let proto = serverInfo?.protocolVersion, proto != ClientProtocol.current { dismissedCompatProto = proto } else { dismissedCompatProto = -1 }
    }
    func refreshDistributionChannelAndStoreVersion(force: Bool = false) async {
        guard !ephemeralPrefs else { return }
        if !distributionChannelResolved {
            let resolvedEnv = await platformResolveStoreKitEnvironment()
            distributionChannelResolved = true
            let nextChannel = detectPlatformAppleDistributionChannel(storeKitEnvironment: resolvedEnv)
            if appleDistributionChannel != nextChannel {
                appleDistributionChannel = nextChannel
            }
        }
        guard appleDistributionChannel == .appStore else {
            if appStorePublishedVersion != nil { appStorePublishedVersion = nil }
            return
        }
        if !force {
            let now = Date().timeIntervalSince1970
            if lastAppStoreLookupFailedAt > 0 && (now - lastAppStoreLookupFailedAt) < AppStoreVersionLookup.errorRetryCooldown {
                return
            }
        }
        guard appStoreLookupTask == nil else { return }
        let task = Task<Void, Never> { [weak self] in
            let outcome = await AppStoreVersionLookup.fetchPublishedVersion(force: force)
            await MainActor.run {
                guard let self else { return }
                self.appStoreLookupTask = nil
                guard self.appleDistributionChannel == .appStore else {
                    self.appStorePublishedVersion = nil
                    return
                }
                switch outcome {
                case .published(let ver):
                    self.lastAppStoreLookupFailedAt = 0
                    if self.appStorePublishedVersion != ver { self.appStorePublishedVersion = ver }
                case .notPublished:
                    self.lastAppStoreLookupFailedAt = 0
                    if self.appStorePublishedVersion != nil { self.appStorePublishedVersion = nil }
                case .failed:
                    self.lastAppStoreLookupFailedAt = Date().timeIntervalSince1970
                }
            }
        }
        appStoreLookupTask = task
        await task.value
    }
    var effectiveHasUpdate: Bool { guard let st = updateStatus else { return false }; if st.hasUpdate { return true }; if let ver = st.latest?.version, !ver.isEmpty, !st.currentVersion.isEmpty { return isSemVerNewer(ver, than: st.currentVersion) }; return false }
    var showUpdateBanner: Bool {
        guard !isClientUpgradeRequired,
              effectiveHasUpdate,
              let ver = updateStatus?.latest?.version, !ver.isEmpty else { return false }
        return dismissedUpdateVersion != ver
    }
    func dismissUpdateBanner() { guard let ver = updateStatus?.latest?.version, !ver.isEmpty else { return }; dismissedUpdateVersion = ver; if !ephemeralPrefs { UserDefaults.standard.set(ver, forKey: "pebble.dismissedUpdate") } }
    func refreshDetectedTimezone() {
        NSTimeZone.resetSystemTimeZone()
        let tz = TimeZone.current
        let id = tz.identifier.trimmingCharacters(in: .whitespacesAndNewlines)
        let off = tz.secondsFromGMT()
        if detectedTimezone != id { detectedTimezone = id }
        if detectedTimezoneOffsetSec != off { detectedTimezoneOffsetSec = off }
    }
    var activeTravelTimezoneChange: (from: String, to: String)? {
        travelTimezoneChange(
            defaultTimezone: settings?.defaultTimezone,
            detectedTimezone: detectedTimezone,
            dismissedPairs: dismissedTimezonePairs
        )
    }
    func dismissTravelTimezone(from: String, to: String) {
        let key = travelTimezonePairKey(from: from, to: to)
        var next = dismissedTimezonePairs
        next.insert(key)
        dismissedTimezonePairs = next
        if !ephemeralPrefs {
            let trimmed = Array(next).sorted().suffix(50)
            UserDefaults.standard.set(Array(trimmed), forKey: "pebble.tz.dismissedPairs")
        }
    }
    static func isLocalDesktopTarget(_ target: String, selfHostId: String = "", clusterActiveHostId: String = "") -> Bool { DesktopTargetResolver.isLocal(target: target, selfHostId: selfHostId, clusterActiveHostId: clusterActiveHostId) }
    func isLocalDesktopTarget(_ target: String) -> Bool { DesktopTargetResolver.isLocal(target: target, targets: cachedDesktopTargetDescriptors(), selfHostId: serverInfo?.hostId ?? "", clusterActiveHostId: clusterActiveHostId) }
    var effectiveClientSameHost: Bool? { desktopClientSameHost ?? serverInfo?.clientSameHost }
    var selfDeviceDisplayName: String {
        let selfId = (serverInfo?.hostId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !selfId.isEmpty {
            if let n = node(for: selfId)?.name?.trimmingCharacters(in: .whitespacesAndNewlines), !n.isEmpty { return n }
            if let h = clusterStatus?.hosts.first(where: { $0.hostId == selfId })?.name.trimmingCharacters(in: .whitespacesAndNewlines), !h.isEmpty { return h }
            if let p = clusterStatus?.peers?.first(where: { $0.id == selfId })?.name.trimmingCharacters(in: .whitespacesAndNewlines), !p.isEmpty { return p }
        }
        if let n = settings?.node?.name?.trimmingCharacters(in: .whitespacesAndNewlines), !n.isEmpty { return n }
        return selfId
    }
    var defaultDesktopTargetId: String {
        let selfId = (serverInfo?.hostId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if let matched = desktopTargets.first(where: { $0.isSelf == true || $0.local == true }) { return matched.id }
        if !selfId.isEmpty { return "host:\(selfId)" }
        return desktopTargets.first?.id ?? "local"
    }
    func desktopTargetDisplayName(_ target: DesktopTarget) -> String {
        let raw = (target.name ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !raw.isEmpty && raw != "This Device" { return raw }
        if target.id == "local" || target.local == true || target.isSelf == true {
            let selfName = selfDeviceDisplayName
            if !selfName.isEmpty { return selfName }
        }
        return target.id.hasPrefix("host:") ? String(target.id.dropFirst(5)) : target.id
    }
    func isThisDevicePeer(_ peer: MeshPeerItem) -> Bool { if let explicit = peer.isClientDevice { return explicit }; guard platformCanHostLocalDesktop else { return false }; let ident = PlatformDesktopIdentityStore.shared.snapshot(); if !ident.hostId.isEmpty, peer.id.caseInsensitiveCompare(ident.hostId) == .orderedSame { return true }; if !ident.nodeId.isEmpty, peer.id.caseInsensitiveCompare(ident.nodeId) == .orderedSame { return true }; if peer.isSelf { return effectiveClientSameHost ?? (managedMode ? !managedIsRemote : DesktopTargetResolver.isLoopbackURL(baseURL)) }; return false }
    func isSelfControlDesktopTarget(_ target: String) -> Bool { let ident = PlatformDesktopIdentityStore.shared.snapshot(); return DesktopTargetResolver.isSelfControl(target: target, targets: cachedDesktopTargetDescriptors(), selfHostId: serverInfo?.hostId ?? "", clusterActiveHostId: clusterActiveHostId, canHostLocalDesktop: platformCanHostLocalDesktop, clientSameHost: effectiveClientSameHost, managedLocal: managedMode && !managedIsRemote, managedRemote: managedMode && managedIsRemote, baseURL: baseURL, localClientHostId: ident.hostId, localClientNodeId: ident.nodeId) }
    init(autoConnect: Bool = true, managedMode: Bool = false, ephemeralPrefs: Bool = false, initialThemePref: String? = nil, initialLangPref: String? = nil) {
        self.managedMode = managedMode; self.ephemeralPrefs = ephemeralPrefs; let d = UserDefaults.standard; themePref = normalizeThemePref(initialThemePref ?? d.string(forKey: "bothub.theme")); langPref = initialLangPref ?? d.string(forKey: "bothub.lang") ?? "system"; tsBound = d.bool(forKey: "bothub.tsBound"); tsControlUrl = d.string(forKey: "bothub.tsControlUrl") ?? ""; showMenuBarIcon = d.object(forKey: "pebble.mac.showMenuBar") as? Bool ?? true; vaultBiometricLockEnabled = ephemeralPrefs ? false : PebbleVaultLockDefaults.resolve(defaults: d, key: "bothub.vaultBiometricLockEnabled"); dismissedUpdateVersion = d.string(forKey: "pebble.dismissedUpdate") ?? ""
        if !ephemeralPrefs, let savedTzPairs = d.stringArray(forKey: "pebble.tz.dismissedPairs") {
            dismissedTimezonePairs = Set(savedTzPairs)
        }
        refreshDetectedTimezone()
        timezoneObserver = NotificationCenter.default.addObserver(forName: .NSSystemTimeZoneDidChange, object: nil, queue: .main) { [weak self] _ in
            Task { @MainActor in self?.refreshDetectedTimezone() }
        }
        PlatformAppearance.shared.apply(themePref: themePref)
        L.lang = lang
        #if os(iOS)
        if !ephemeralPrefs {
            let initialSharedLang = langPref == "system" ? "system" : lang
            Task.detached(priority: .utility) { PebbleSharedStore.setPreferredLang(initialSharedLang) }
        }
        #endif
        if managedMode && !ephemeralPrefs { let env = ProcessInfo.processInfo.environment; let customDataDir = !(env["PEBBLE_DATA_DIR"] ?? "").isEmpty || !(env["BOT_HUB_DATA_DIR"] ?? "").isEmpty; if !customDataDir, let savedScope = d.string(forKey: "pebble.mac.lastCacheScope"), !savedScope.isEmpty { prehydrateCachedScope(savedScope) }; if !customDataDir, let savedMode = d.string(forKey: "pebble.mac.lastMode"), !savedMode.isEmpty { connState = .connecting } }
        if !ephemeralPrefs {
            Task { [weak self] in await self?.refreshDistributionChannelAndStoreVersion() }
        }
        if autoConnect { if let data = SecureStore.read("servers"), let list = try? SharedJSONCodec.decode([ServerProfile].self, from: data) { servers = list }; let savedActive = UserDefaults.standard.string(forKey: "bothub.active"); let target = servers.first { $0.id == savedActive } ?? servers.first; activeServerId = target?.id; if platformSupportsEmbeddedTailscale && tsBound { Task { _ = await Tunnel.tailscaleStart(controlUrl: tsControlUrl); await refreshMobileTailscale(includePeers: false) } }; if let target { if !ephemeralPrefs { prehydrateCachedScope("profile:\(target.id)") }; connState = .connecting; Task { await connectProfile(target) } } }
    }
    var lang: String { L.isSupportedLang(langPref) ? langPref : L.systemLang }; func t(_ key: String, _ vars: [String: Any] = [:]) -> String { _ = lang; return L.t(key, vars) }; var activeServer: ServerProfile? { ephemeralServer ?? servers.first { $0.id == activeServerId } }; var api: APIClient { APIClient(base: baseURL, token: authToken) }; var isConnected: Bool { connState == .connected }; var showContextStatsInChat: Bool { resolvedUIMode.chatFlag("contextCache") }
    func showContextStatsInChat(for botId: String?, override: SessionContextConfig? = nil) -> Bool { resolvedUIMode.chatFlag("contextCache") }
    func effectiveFallbackTtlSec(for botId: String?, override: SessionContextConfig? = nil) -> Int { if let v = override?.fallbackTtlSec, v > 0 { return v }; if let botId, let v = bot(for: botId)?.sessionContext?.fallbackTtlSec, v > 0 { return v }; if let v = settings?.sessionContext?.fallbackTtlSec, v > 0 { return v }; return 300 }
    func effectiveContextWindowTokens(for botId: String?, override: SessionContextConfig? = nil) -> Int { if let v = override?.contextWindowTokens, v > 0 { return v }; if let botId, let v = bot(for: botId)?.sessionContext?.contextWindowTokens, v > 0 { return v }; if let v = settings?.sessionContext?.contextWindowTokens, v > 0 { return v }; return defaultContextWindowTokens }
    func normalizeEndpointURL(_ raw: String) -> String {
        var s = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        while s.hasSuffix("/") { s.removeLast() }
        return s
    }
    private func currentEndpointIdentity() -> (base: String, hostId: String) {
        (
            base: normalizeEndpointURL(baseURL),
            hostId: (serverInfo?.hostId ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        )
    }
    func performAPI<T>(idempotent: Bool = false, allowCrossHostRetry: Bool = true, bypassGate: Bool = false, _ op: (APIClient) async throws -> T) async throws -> T {
        if !bypassGate {
            await waitForSilentReconnectIfNeeded()
        }
        let usedClient = api
        guard !usedClient.base.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
            throw CancellationError()
        }
        let endpointBefore = currentEndpointIdentity()
        do {
            return try await op(usedClient)
        } catch let err as HubError where err.unauthorized || err.isPeerTokenMismatch || err.isTunnelTransient {
            if err.isAuthRevoked {
                if (managedMode || !authToken.isEmpty) && usedClient.token != authToken {
                    do { return try await op(api) } catch let retryErr as HubError where retryErr.unauthorized {
                        handleRuntimeUnauthorized(seq: connSeq, usedToken: authToken, error: retryErr)
                        throw retryErr
                    }
                }
                #if os(macOS)
                if !ephemeralPrefs && managedMode {
                    if !DesktopHostManager.shared.ready && DesktopHostManager.shared.isStarting {
                        _ = await DesktopHostManager.shared.waitUntilReady(maxWaitMs: 3000)
                    }
                    if DesktopHostManager.shared.ready {
                        await DesktopHostManager.shared.refreshStatus(forceTokenRefresh: true)
                        let snap = DesktopHostManager.shared.snapshot
                        let snapURL = normalizeEndpointURL(snap.activeUrl)
                        let curURL = normalizeEndpointURL(baseURL)
                        if !snapURL.isEmpty, snapURL == curURL, snap.activeToken != usedClient.token {
                            if authToken != snap.activeToken {
                                authToken = snap.activeToken
                                PushManager.shared.configureConnection(base: curURL, token: snap.activeToken)
                                startStream(curURL, snap.activeToken)
                            }
                            do { return try await op(api) } catch let retryErr as HubError where retryErr.unauthorized {
                                online = false; connState = .unauthorized; connError = L.t("needsToken"); stream.stop(); throw retryErr
                            }
                        }
                    }
                }
                #endif
                handleRuntimeUnauthorized(seq: connSeq, usedToken: usedClient.token, error: err)
                throw err
            }
            if !bypassGate && (err.isPeerTokenMismatch || err.isTunnelTransient) && (managedMode || activeServer != nil) {
                let reconnected = await runSilentReconnectOnce(error: err)
                let endpointAfter = currentEndpointIdentity()
                let sameEndpoint = endpointBefore.base == endpointAfter.base && endpointBefore.hostId == endpointAfter.hostId
                if idempotent && reconnected && isConnected && !baseURL.isEmpty && (allowCrossHostRetry || sameEndpoint || isDefinitelyPreExecutionError(err)) {
                    return try await op(api)
                }
            }
            throw err
        } catch {
            if !bypassGate && idempotent && isRetryableTunnelError(error) && (managedMode || activeServer != nil) {
                let reconnected = await runSilentReconnectOnce(error: error as? HubError)
                let endpointAfter = currentEndpointIdentity()
                let sameEndpoint = endpointBefore.base == endpointAfter.base && endpointBefore.hostId == endpointAfter.hostId
                if reconnected && isConnected && !baseURL.isEmpty && (allowCrossHostRetry || sameEndpoint || isDefinitelyPreExecutionError(error)) {
                    return try await op(api)
                }
            }
            throw error
        }
    }
    func callAPI<T: Decodable>(_ path: String, method: String = "GET", body: [String: Any]? = nil, headers: [String: String]? = nil, timeout: TimeInterval = 45, as: T.Type = T.self) async throws -> T {
        let idempotent = isIdempotentHTTPRequest(method: method, headers: headers, body: body)
        let allowCrossHostRetry = method.trimmingCharacters(in: .whitespacesAndNewlines).uppercased() != "POST"
        do {
            return try await performAPI(idempotent: idempotent, allowCrossHostRetry: allowCrossHostRetry) { try await $0.call(path, method: method, body: body, headers: headers, timeout: timeout, as: T.self) }
        } catch {
            if !isCancellationError(error) && !path.hasPrefix("/api/debug/logs") {
                var fields: [String: String] = ["method": method, "path": String(path.prefix(160))]
                if let he = error as? HubError {
                    if he.status > 0 { fields["status"] = "\(he.status)" }
                    if !he.code.isEmpty { fields["code"] = he.code }
                }
                ClientDiagnosticsLogger.shared.log("error", category: "api", error.localizedDescription, fields: fields)
            }
            throw error
        }
    }
    func rawAPI(_ path: String, method: String = "GET", body: [String: Any]? = nil, headers: [String: String]? = nil, timeout: TimeInterval = 45, requireSameOrigin: Bool = false) async throws -> Data {
        let idempotent = isIdempotentHTTPRequest(method: method, headers: headers, body: body)
        let allowCrossHostRetry = method.trimmingCharacters(in: .whitespacesAndNewlines).uppercased() != "POST"
        return try await performAPI(idempotent: idempotent, allowCrossHostRetry: allowCrossHostRetry) { try await $0.raw(path, method: method, body: body, headers: headers, timeout: timeout, requireSameOrigin: requireSameOrigin) }
    }
    func persistServers() { guard !ephemeralPrefs else { return }; SecureStore.write("servers", try? SharedJSONCodec.encode(servers)); UserDefaults.standard.set(activeServerId, forKey: "bothub.active") }
}
