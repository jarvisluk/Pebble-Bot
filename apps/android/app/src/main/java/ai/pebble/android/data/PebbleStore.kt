package ai.pebble.android.data
import android.content.Context; import android.net.ConnectivityManager; import android.net.Network; import android.net.NetworkCapabilities; import android.util.Log; import androidx.compose.runtime.getValue; import androidx.compose.runtime.mutableIntStateOf; import androidx.compose.runtime.mutableStateMapOf; import androidx.compose.runtime.mutableStateOf; import androidx.compose.runtime.setValue; import ai.pebble.android.i18n.L; import ai.pebble.android.notify.BotActivityService; import ai.pebble.android.notify.NotificationHelper; import kotlinx.coroutines.CompletableDeferred; import kotlinx.coroutines.CoroutineExceptionHandler; import kotlinx.coroutines.CoroutineScope; import kotlinx.coroutines.Deferred; import kotlinx.coroutines.Dispatchers; import kotlinx.coroutines.Job; import kotlinx.coroutines.SupervisorJob; import kotlinx.coroutines.delay; import kotlinx.coroutines.launch; import kotlinx.coroutines.withContext; import kotlinx.coroutines.withTimeoutOrNull; import kotlinx.serialization.encodeToString; import java.io.File; import java.util.concurrent.ConcurrentHashMap
internal class BotLookupIndex {
    @Volatile private var cachedBots: List<BotStatus> = emptyList()
    @Volatile private var cachedIndex: Map<String, Int> = emptyMap()

    fun indexMap(bots: List<BotStatus>): Map<String, Int> {
        if (bots === cachedBots) return cachedIndex
        if (bots.isEmpty()) {
            cachedBots = bots
            cachedIndex = emptyMap()
            return emptyMap()
        }
        val map = HashMap<String, Int>(bots.size * 2)
        for (i in bots.indices) {
            val id = bots[i].id
            if (!map.containsKey(id)) map[id] = i
        }
        cachedBots = bots
        cachedIndex = map
        return map
    }

    fun indexOf(bots: List<BotStatus>, botId: String): Int {
        if (botId.isEmpty() || bots.isEmpty()) return -1
        return indexMap(bots)[botId] ?: -1
    }

    fun get(bots: List<BotStatus>, botId: String): BotStatus? {
        val idx = indexOf(bots, botId)
        return if (idx >= 0 && idx < bots.size) bots[idx] else null
    }
}
class PebbleStore(context: Context) {
    internal val appContext = context.applicationContext
    fun showToast(message: String) { if (message.isBlank()) return; scope.launch { runCatching { android.widget.Toast.makeText(appContext, message, android.widget.Toast.LENGTH_SHORT).show() } } }
    internal val prefs = appContext.getSharedPreferences("pebble_prefs", Context.MODE_PRIVATE); private val secureStore = SecureStore(appContext)
    private val scopeExceptionHandler = CoroutineExceptionHandler { _, err ->
        runCatching { Log.e("PebbleStore", "Unhandled coroutine exception", err) }
        runCatching {
            ClientDiagnosticsLogger.log(
                level = "error",
                category = "ui",
                message = "Unhandled coroutine exception: ${err.javaClass.simpleName}: ${err.message.orEmpty().take(240)}",
                fields = mapOf("exception" to err.javaClass.name),
            )
        }
    }
    internal val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate + scopeExceptionHandler); internal val stream = EventStream(); internal val chatCache = ChatHistoryCache(File(appContext.cacheDir, "chat_history")); internal val outboxStore = MessageOutboxStore(File(appContext.filesDir, "message_outbox.json"), File(appContext.cacheDir, "failed-attachments")); internal val outboxBotEntries = mutableListOf<OutboxBotEntry>(); internal val outboxTaskEntries = mutableListOf<OutboxTaskEntry>(); internal val inFlightOutboxClientIds = HashSet<String>(); internal val inFlightAttachmentUploads = java.util.concurrent.ConcurrentHashMap<String, kotlinx.coroutines.Deferred<InboundAttachmentResponse>>(); internal val mediaCache = LinkedHashMap<String, ByteArray>(64, 0.75f, true); internal var mediaCacheBytes = 0L; var themePref by mutableStateOf(prefs.getString("pebble.theme", "system") ?: "system")
        internal set
    var langPref by mutableStateOf(prefs.getString("pebble.lang", "system") ?: "system")
        internal set
    var tsBound by mutableStateOf(prefs.getBoolean("pebble.tsBound", false))
        internal set
    var tsControlUrl by mutableStateOf(prefs.getString("pebble.tsControlUrl", "") ?: "")
        internal set
    var sortMode by mutableStateOf(BotSortMode.entries.firstOrNull { it.raw == prefs.getString("pebble.sortMode", "recent") } ?: BotSortMode.RECENT)
        internal set
    var botListLayout by mutableStateOf(loadBotListLayout())
        internal set
    var pinnedIds by mutableStateOf(botListLayout.pinnedIds)
        internal set
    var manualOrder by mutableStateOf(botListLayout.flattenedManualBotIds())
        internal set
    var langRevision by mutableIntStateOf(0)
        internal set
    var unboxPermsDone by mutableStateOf(prefs.getBoolean("pebble.unboxPermsDone", false))
        internal set
    var vaultBiometricLockEnabled by mutableStateOf(prefs.getBoolean("pebble.vaultBiometricLockEnabled", true))
        internal set
    fun setVaultBiometricLockEnabled(enabled: Boolean) {
        vaultBiometricLockEnabled = enabled
        prefs.edit().putBoolean("pebble.vaultBiometricLockEnabled", enabled).apply()
        if (!enabled) {
            VaultBiometricSessionCache.invalidate()
        }
    }
    var servers by mutableStateOf<List<ServerProfile>>(emptyList())
        internal set
    var activeServerId by mutableStateOf<String?>(prefs.getString("pebble.activeServer", null))
        internal set
    var ephemeralServer by mutableStateOf<ServerProfile?>(null)
        internal set
    var connState by mutableStateOf(ConnState.IDLE)
        internal set
    var connError by mutableStateOf("")
        internal set
    var baseURL by mutableStateOf("")
        internal set
    var authToken by mutableStateOf("")
        internal set
    var isTailcat by mutableStateOf(false)
        internal set
    var isTailscale by mutableStateOf(false)
        internal set
    var online by mutableStateOf(false)
        internal set
    var usingStandby by mutableStateOf(false)
        internal set
    var bots by mutableStateOf<List<BotStatus>>(emptyList()); var trashedBots by mutableStateOf<List<TrashedBotSummary>>(emptyList())
        internal set
    private val botLookup = BotLookupIndex()
    fun botIndexOf(botId: String): Int = botLookup.indexOf(bots, botId)
    fun botById(botId: String): BotStatus? = botLookup.get(bots, botId)
    fun botIndexMap(): Map<String, Int> = botLookup.indexMap(bots)
    val msgs = KeyedStateMap<List<ChatMessage>>(); val messageWindows = KeyedStateMap<MessageWindowState>(); val detachedNewCount = KeyedStateMap<Int>(); val botReadStates = KeyedStateMap<BotUnreadState>(); internal val messageWindowGen = mutableMapOf<String, Int>(); internal val readReportJobs = mutableMapOf<String, Job>(); internal val lastReportedReadMsgIds = mutableMapOf<String, String>(); internal var presenceHeartbeatJob: Job? = null; internal var presenceSendJob: Job? = null; internal var lastSentPresence: PresenceSnapshot? = null; internal val presenceClientId: String = "android_${java.util.UUID.randomUUID().toString().lowercase()}"; internal val presenceDeviceId: String = prefs.getString("pebble.presenceDeviceId", null)?.takeIf { it.isNotBlank() } ?: java.util.UUID.randomUUID().toString().lowercase().also { prefs.edit().putString("pebble.presenceDeviceId", it).apply() }; internal val liveMessageIds = HashMap<String, MutableSet<String>>(); val messageSyncSeq = KeyedStateMap<Int>(); var loadingMessageBots by mutableStateOf<Set<String>>(emptySet())
        internal set
    val last = KeyedStateMap<ChatMessage>(); val unread = KeyedStateMap<Int>(); val tools = KeyedStateMap<String>(); val liveTurns = KeyedStateMap<LiveTurn>(); val expandedReplyKeys = KeyedStateMap<Boolean>(); val expandedBubbleIds = KeyedStateMap<Boolean>(); val chatDrafts = ConcurrentHashMap<String, String>(); internal val chatDraftResetNonce = KeyedStateMap<Int>(); internal var chatDraftScopeNonce by mutableIntStateOf(0); internal val chatDraftAttachments = mutableMapOf<String, MutableList<PendingAttachment>>(); internal val chatDraftPendingForwards = KeyedStateMap<PendingForward>(); internal var chatDraftLoadedScope: String = ""; internal var chatDraftPersistJob: Job? = null; var settings by mutableStateOf<SettingsData?>(null); var localChatDetailPref by mutableStateOf<LocalChatDetailPref?>(loadLocalChatDetailPrefFromPrefs(prefs))
        internal set
    var cacheWindowProfiles by mutableStateOf<List<CacheWindowProfile>>(emptyList())
        internal set
    var activeCacheProbes by mutableStateOf<List<CacheProbeJob>>(emptyList())
        internal set
    var lastCacheProbeEvent by mutableStateOf<CacheProbeJob?>(null)
        internal set
    var contextStats by mutableStateOf<ContextStatsSummary?>(null)
        internal set
    var localEmbedStatus by mutableStateOf<LocalEmbedStatus?>(null)
        internal set
    val models = mutableStateMapOf<String, List<String>>(); val modelNames = mutableStateMapOf<String, Map<String, String>>(); var modelsGeneration by mutableIntStateOf(0)
        internal set
    internal val composerPredEpochs = mutableMapOf<String, Long>()
    internal val composerPredTrigger = ComposerPredictionTriggerController()
    var nodes by mutableStateOf<List<NodeInfo>>(emptyList())
        internal set
    val terminalsById = mutableStateMapOf<String, TerminalSession>(); var terminalTargets by mutableStateOf<List<TerminalTarget>>(emptyList())
        internal set
    var projects by mutableStateOf<List<ProjectView>>(emptyList())
        internal set
    val projectStatuses = mutableStateMapOf<String, ProjectStatus>(); var projectsLoading by mutableStateOf(false)
        internal set
    var projectsBusy by mutableStateOf<Set<String>>(emptySet())
        internal set
    var vaultStatus by mutableStateOf<VaultStatus?>(null)
        internal set
    var vaultItems by mutableStateOf<List<VaultItemSummary>>(emptyList())
    var vaultSyncConflicts by mutableStateOf<List<VaultSyncConflict>>(emptyList())
        internal set
    var vaultProtectedItemIds by mutableStateOf<Map<String, String>>(emptyMap())
        internal set
    var vaultBoundRefCounts by mutableStateOf<Map<String, Int>>(emptyMap())
        internal set
    var vaultLoading by mutableStateOf(false)
        internal set
    var vaultRefreshSeq by mutableIntStateOf(0)
        internal set
    var tailcat by mutableStateOf<TailcatStatus?>(null)
        internal set
    var mobileTailscale by mutableStateOf<MobileTailscaleStatus?>(null)
        internal set
    var hostTailscale by mutableStateOf<HostTailscaleStatus?>(null)
        internal set
    var tsBinding by mutableStateOf(false)
        internal set
    var takeovers by mutableStateOf<List<TakeoverRequest>>(emptyList())
        internal set
    var questions by mutableStateOf<List<PendingQuestion>>(emptyList()); var secrets by mutableStateOf<List<PendingSecretRequest>>(emptyList())
        internal set
    var approvals by mutableStateOf<List<PendingApproval>>(emptyList())
        internal set
    var desktopTargets by mutableStateOf<List<DesktopTarget>>(emptyList())
        internal set
    var desktopMachines by mutableStateOf<List<DesktopMachine>>(emptyList())
        internal set
    val physicalDesktopTargets: List<DesktopTarget>
        get() = DesktopTargetHelpers.filterPhysicalTargets(desktopTargets)
    var clusterStatus by mutableStateOf<ClusterStatus?>(null)
        internal set
    var liveOfflinePrimaryHosts by mutableStateOf<List<PrimaryHostOfflineAlert>?>(null)
        internal set
    val effectiveOfflinePrimaryHosts: List<PrimaryHostOfflineAlert>
        get() = liveOfflinePrimaryHosts ?: clusterStatus?.offlinePrimaryHosts.orEmpty()
    var systemAlerts by mutableStateOf<List<SystemAlert>>(emptyList())
        internal set
    suspend fun dismissSystemAlert(id: String) {
        val clean = id.trim()
        if (clean.isEmpty()) return
        systemAlerts = systemAlerts.filterNot { it.id == clean }
        val resp = runCatching {
            api.call<SystemAlertsResp>(
                "/api/system/alerts/${encodeURIComponent(clean)}/dismiss",
                method = "POST",
                body = emptyMap<String, Any?>(),
            )
        }.getOrNull()
        resp?.alerts?.let { systemAlerts = it }
    }
    var meshStatus by mutableStateOf<MeshStatus?>(null)
        internal set
    var lanJoinRequests by mutableStateOf<List<LANJoinRequestView>>(emptyList())
        internal set
    var pairedMeshDevices by mutableStateOf<List<PairedMeshDevice>>(emptyList())
        internal set
    var lastMeshInviteUsed by mutableStateOf<MeshInviteUsedEvent?>(null)
        internal set
    var syncConflicts by mutableStateOf<List<SyncConflictDetail>>(emptyList())
        internal set
    var activeDesktopTarget by mutableStateOf(ActiveDesktopTarget(target = "local"))
        internal set
    var serverInfo by mutableStateOf<ServerInfo?>(null)
        internal set
    var unsupportedCaps by mutableStateOf<Set<String>>(emptySet())
        internal set
    var dismissedCompatProto by mutableIntStateOf(0)
        internal set
    var updateStatus by mutableStateOf<UpdateStatus?>(null)
        internal set
    var updateChecking by mutableStateOf(false)
        internal set
    var dismissedUpdateVersion by mutableStateOf(prefs.getString("pebble.dismissedUpdate", "").orEmpty())
        internal set
    var detectedTimezone by mutableStateOf(java.util.TimeZone.getDefault().id.trim())
        internal set
    var detectedTimezoneOffsetSec by mutableIntStateOf(java.util.TimeZone.getDefault().getOffset(System.currentTimeMillis()) / 1000)
        internal set
    var dismissedTimezonePairs by mutableStateOf<Set<String>>(prefs.getStringSet("pebble.tz.dismissedPairs", emptySet())?.toSet() ?: emptySet())
        internal set
    var timezoneSwitching by mutableStateOf(false)
        internal set
    var clientApkUpdateState by mutableStateOf<ClientApkUpdateState>(ClientApkUpdateState.Idle)
        internal set
    internal var clientApkUpdateJob: Job? = null
    var dismissedClientApkVersion by mutableStateOf(prefs.getString("pebble.dismissedClientApkUpdate", "").orEmpty())
        internal set
    val routines = mutableStateMapOf<String, List<RoutineItem>>(); val pinnedArtifacts = mutableStateMapOf<String, List<PinnedArtifact>>(); val tasks = KeyedStateMap<List<BotTask>>(); val taskEvents = KeyedStateMap<List<BotTaskEvent>>(); val botOutbox = KeyedStateMap<List<OutboxBotEntry>>(); val taskOutbox = KeyedStateMap<List<OutboxTaskEntry>>(); internal val taskFetchedSeq = mutableMapOf<String, Long>(); val taskTools = KeyedStateMap<String>(); val taskToolSeq = KeyedStateMap<Int>(); val taskStreamText = KeyedStateMap<String>(); val ripples = KeyedStateMap<List<Ripple>>(); val ripplePosts = KeyedStateMap<List<RipplePost>>(); val failedRipplePosts = KeyedStateMap<List<FailedRipplePost>>(); val rippleEventSeq = KeyedStateMap<Int>(); val wakeups = KeyedStateMap<List<DeferredWakeup>>(); var pendingStageOpen by mutableStateOf<StageOpenEvent?>(null); var pendingClosedTerminalId by mutableStateOf<String?>(null)
        internal set
    var pendingChatInsert by mutableStateOf<PendingChatInsert?>(null)
        internal set
    var pendingIntranetPick by mutableStateOf<PendingIntranetDevicePick?>(null)
        internal set
    internal var pendingPinnedSync: List<String>? = null; internal var pinnedSyncJob: Job? = null; internal var pinnedSyncRunToken = 0L; fun supports(cap: String): Boolean = Companion.supportsCapability(cap, serverInfo = serverInfo, unsupportedCaps = unsupportedCaps)
    val serverSupportsClientMsgIDEcho: Boolean get() = supports("chat.client_msg_id_echo")
    val serverSupportsLiveTurnAnchor: Boolean get() = supports("chat.live_turn_anchor")
    val serverSupportsMessagePagination: Boolean get() = supports(CAP_CHAT_MESSAGE_PAGINATION)
    val serverSupportsReadSync: Boolean get() = supports(CAP_CHAT_READ_SYNC)
    val serverSupportsGlobalSearch: Boolean get() = supports(CAP_CHAT_GLOBAL_SEARCH)
    fun markUnsupported(cap: String) { if (cap !in unsupportedCaps) { unsupportedCaps = unsupportedCaps + cap } }
    val isClientOutdated: Boolean
        get() = (serverInfo?.protocolVersion ?: 0) > CLIENT_PROTOCOL
    val isClientUpgradeRequired: Boolean
        get() = (serverInfo?.minClientProtocol ?: 1) > CLIENT_PROTOCOL
    val isVersionMismatched: Boolean
        get() {
            val sv = serverInfo?.version?.trim().orEmpty()
            val cv = ai.pebble.android.BuildConfig.VERSION_NAME.trim()
            if (sv.isEmpty() || cv.isEmpty()) return false
            val sParts = sv.split('.')
            val cParts = cv.split('.')
            return sParts.size >= 2 && cParts.size >= 2 && (sParts[0] != cParts[0] || sParts[1] != cParts[1])
        }
    val showCompatBanner: Boolean
        get() {
            val info = serverInfo ?: return false
            if (info.protocolVersion > CLIENT_PROTOCOL) return isClientUpgradeRequired || dismissedCompatProto != info.protocolVersion
            if (info.protocolVersion in 1 until CLIENT_PROTOCOL) return dismissedCompatProto != info.protocolVersion
            return false
        }
    val compatBannerText: String
        get() = when {
            isClientUpgradeRequired -> t("clientUpgradeRequired")
            isClientOutdated -> t("clientUpdateHint")
            else -> t("serverVersionMismatchHint", mapOf("client" to ai.pebble.android.BuildConfig.VERSION_NAME, "server" to (serverInfo?.version ?: "?")))
        }
    fun dismissCompatBanner() {
        val proto = serverInfo?.protocolVersion
        dismissedCompatProto = if (proto != null && proto != CLIENT_PROTOCOL) proto else -1
    }
    val effectiveHasUpdate: Boolean
        get() { val st = updateStatus ?: return false; if (st.hasUpdate) return true; val ver = st.latest?.version.orEmpty(); val cur = st.currentVersion.trim(); return ver.isNotEmpty() && cur.isNotEmpty() && isSemVerNewer(ver, cur) }
    val showUpdateBanner: Boolean
        get() { if (isClientUpgradeRequired || !effectiveHasUpdate) return false; val ver = updateStatus?.latest?.version.orEmpty(); return ver.isNotEmpty() && dismissedUpdateVersion != ver }
    fun dismissUpdateBanner() { val ver = updateStatus?.latest?.version.orEmpty(); if (ver.isEmpty()) return; dismissedUpdateVersion = ver; if (!isEphemeralSession) { prefs.edit().putString("pebble.dismissedUpdate", ver).apply() } }
    fun refreshDetectedTimezone() {
        val tz = java.util.TimeZone.getDefault()
        val id = tz.id.trim()
        val offsetSec = tz.getOffset(System.currentTimeMillis()) / 1000
        if (detectedTimezone != id) detectedTimezone = id
        if (detectedTimezoneOffsetSec != offsetSec) detectedTimezoneOffsetSec = offsetSec
    }
    val activeTravelTimezoneChange: Pair<String, String>?
        get() = travelTimezoneChange(
            defaultTimezone = settings?.defaultTimezone,
            detectedTimezone = detectedTimezone,
            dismissedPairs = dismissedTimezonePairs,
        )
    fun dismissTravelTimezone(from: String, to: String) {
        val next = dismissedTimezonePairs + travelTimezonePairKey(from, to)
        dismissedTimezonePairs = next
        if (!isEphemeralSession) {
            val capped = next.sorted().takeLast(50).toSet()
            prefs.edit().putStringSet("pebble.tz.dismissedPairs", capped).apply()
        }
    }
    val latestClientUpdateVersion: String
        get() = Companion.resolvePublishedClientUpdateVersion(
            currentVersion = ai.pebble.android.BuildConfig.VERSION_NAME,
            updateStatus = updateStatus,
        )
    val hasClientApkUpdate: Boolean
        get() = latestClientUpdateVersion.isNotEmpty()
    val showClientApkBanner: Boolean
        get() {
            if (showCompatBanner) return false
            return when (clientApkUpdateState) {
                is ClientApkUpdateState.Downloading,
                is ClientApkUpdateState.ReadyToInstall,
                is ClientApkUpdateState.PermissionRequired,
                is ClientApkUpdateState.Error -> true
                is ClientApkUpdateState.Idle -> {
                    val ver = latestClientUpdateVersion
                    ver.isNotEmpty() && dismissedClientApkVersion != ver
                }
            }
        }
    fun dismissClientApkBanner() {
        val ver = latestClientUpdateVersion
        if (ver.isNotEmpty()) {
            dismissedClientApkVersion = ver
            if (!isEphemeralSession) {
                prefs.edit().putString("pebble.dismissedClientApkUpdate", ver).apply()
            }
        }
        if (clientApkUpdateState is ClientApkUpdateState.Error) {
            clientApkUpdateState = ClientApkUpdateState.Idle
        }
    }
    val effectiveSelfHostId: String
        get() = serverInfo?.hostId?.trim()?.takeIf { it.isNotEmpty() } ?: clusterStatus?.selfHostId?.trim()?.takeIf { it.isNotEmpty() } ?: clusterStatus?.activeHostId?.trim()?.takeIf { it.isNotEmpty() } ?: ""
    val effectiveSelfDeviceName: String
        get() {
            val sid = effectiveSelfHostId
            return nodes.firstOrNull { sid.isNotEmpty() && it.id == sid }?.name?.trim()?.takeIf { it.isNotEmpty() }
                ?: clusterStatus?.hosts.orEmpty().firstOrNull { it.isSelf || (sid.isNotEmpty() && it.hostId == sid) }?.name?.trim()?.takeIf { it.isNotEmpty() }
                ?: clusterStatus?.peers.orEmpty().firstOrNull { it.isSelf || (sid.isNotEmpty() && it.id == sid) }?.name?.trim()?.takeIf { it.isNotEmpty() }
                ?: settings?.node?.name?.trim()?.takeIf { it.isNotEmpty() }
                ?: activeServer?.label?.trim()?.takeIf { it.isNotEmpty() }
                ?: sid
        }
    val effectiveSelfDesktopTarget: String
        get() = effectiveSelfHostId.takeIf { it.isNotEmpty() }?.let { "host:$it" } ?: "local"
    fun isLocalDesktopTarget(target: String): Boolean = Companion.isLocalDesktopTarget(target = target, selfHostId = effectiveSelfHostId, targets = desktopTargets)
    fun desktopTargetDisplayName(target: DesktopTarget): String { val raw = target.name?.trim().orEmpty(); if (raw.isNotEmpty() && raw != "This Device") { return raw }; return if (target.id == "local") effectiveSelfDeviceName.ifEmpty { target.id } else target.id }
    companion object {
        internal val DEFAULT_ACTIVE_CHAT_OWNER = Any(); fun isSemVerNewer(candidate: String, current: String): Boolean = isSemVerNewerImpl(candidate, current)
        fun resolvePublishedClientUpdateVersion(currentVersion: String, updateStatus: UpdateStatus?): String {
            val current = currentVersion.trim()
            if (current.isEmpty()) return ""
            val latest = updateStatus?.latest ?: return ""
            if (latest.yanked == true) return ""
            val tag = latest.tag.trim()
            if (!tag.startsWith("v", ignoreCase = true)) return ""
            val candidate = latest.version.trim().ifEmpty { tag.drop(1).trim() }
            return if (candidate.isNotEmpty() && isSemVerNewer(candidate, current)) candidate else ""
        }
        fun supportsCapability(cap: String, serverInfo: ServerInfo?, unsupportedCaps: Set<String> = emptySet()): Boolean { if (cap in unsupportedCaps) return false; if (serverInfo != null) { return serverInfo.capabilities?.contains(cap) == true }; if (cap == "desktop.v2" || cap.startsWith("desktop.v2_") || cap == "chat.client_msg_id_echo" || cap == "chat.live_turn_anchor" || cap == CAP_CHAT_MESSAGE_PAGINATION || cap == CAP_CHAT_READ_SYNC || cap == CAP_CHAT_GLOBAL_SEARCH) { return false }; return true }
        fun isLocalDesktopTarget(target: String, selfHostId: String? = null, targets: List<DesktopTarget> = emptyList()): Boolean { val trimmed = target.trim(); if (trimmed.isEmpty() || trimmed == "local" || trimmed.startsWith("virtual:") || trimmed.startsWith("local:virtual:")) { return true }; val matched = targets.firstOrNull { it.id == trimmed }; if (matched?.local != null) { return matched.local }; val hostId = selfHostId?.trim().orEmpty(); if (hostId.isNotEmpty()) { val canonicalHost = "host:$hostId"; if (trimmed == canonicalHost || trimmed.startsWith("$canonicalHost:virtual:")) { return true } }; return false }
    }
    var onOpenExternalUrl: ((String) -> Unit)? = null; internal var activeChat by mutableStateOf<String?>(null); internal val activeChatOwners = LinkedHashMap<Any, String>(); internal var connSeq = 0; internal var inForeground by mutableStateOf(false); internal val botSteps = mutableMapOf<String, Int>(); internal val activeBusyBots = mutableSetOf<String>(); internal val cloneActivity = CloneActivityTracker(); internal val botNotifThrottle = ActivityNotificationThrottle(); internal val botNotifFlushJobs = mutableMapOf<String, Job>(); internal val pendingNotifCloneTaskIds = mutableMapOf<String, String>(); internal val activeTakeoverIds = mutableSetOf<String>(); internal val activeApprovalIds = mutableSetOf<String>(); internal val pendingNotificationInterrupts = LinkedHashSet<String>(); internal var initialConnectJob: Job? = null; internal val modelLoadJobs = mutableMapOf<String, Deferred<List<String>>>(); internal val messageLoadSeq = mutableMapOf<String, Int>(); internal val taskLoadSeq = mutableMapOf<String, Int>(); internal val rippleLoadSeq = mutableMapOf<String, Int>(); internal val commandsCache = mutableMapOf<String, Pair<Long, List<SlashCommandItem>>>(); internal val commandLoadJobs = mutableMapOf<String, Deferred<List<SlashCommandItem>>>(); internal val taskLoadJobs = mutableMapOf<String, Deferred<List<BotTask>>>(); internal val tasksFetchedAtMs = mutableMapOf<String, Long>(); internal val rippleLoadJobs = mutableMapOf<String, Deferred<List<Ripple>>>(); internal val ripplesFetchedAtMs = mutableMapOf<String, Long>(); internal var activeCacheScope: String? = null; internal val hydratedMessageBots = mutableSetOf<String>(); internal val syncedMessageBots = mutableSetOf<String>()
    internal val messageEtags = mutableMapOf<String, String>(); internal var bootstrapEtag = ""; internal var projectsEtag = ""; internal var messageUpdateSeq = 0; internal val messageUpdatedVer = mutableMapOf<String, Int>(); internal var sseGen = 0; internal var resyncInFlight = false; internal var resyncPending = false; internal var resumeInFlight = false; internal var resumePending = false; internal var lastSilentFailoverAtMs = 0L; internal val messageRetryJobs = mutableMapOf<String, Job>(); internal val liveTurnHandoffJobs = mutableMapOf<String, Job>(); internal var lastSyncMergedRefreshMs = 0L; internal var syncMergedRefreshJob: Job? = null; internal var lastSettingsRefreshMs = 0L; internal var settingsRefreshJob: Job? = null; internal var lastClusterStatusRefreshMs = 0L; internal var clusterStatusRefreshJob: Job? = null; internal val persistCacheJobs = mutableMapOf<String, Job>(); internal var persistBotSnapshotJob: Job? = null; private var lastNetworkTransport: String = ""; private var networkSwitchJob: Job? = null
    init {
        L.lang = resolvedLang
        loadOutboxOnStartup()
        val savedActiveId = activeServerId
        if (savedActiveId != null) {
            // Avoid flashing the Connect gate while AndroidKeyStore decrypts server profiles off the main thread.
            prehydrateCachedScope("profile:$savedActiveId")
            connState = ConnState.CONNECTING
        }
        initialConnectJob = scope.launch {
            val loadedServers = withContext(Dispatchers.IO) {
                val savedJson = secureStore.read("servers")
                if (!savedJson.isNullOrBlank()) {
                    runCatching { HubJson.decodeFromString<List<ServerProfile>>(savedJson) }.getOrDefault(emptyList())
                } else {
                    emptyList()
                }
            }
            if (servers.isEmpty() && loadedServers.isNotEmpty()) {
                servers = loadedServers
            }
            val currentList = servers
            val target = currentList.firstOrNull { it.id == activeServerId } ?: currentList.firstOrNull()
            if (target == null) {
                if (activeServerId != null && ephemeralServer == null && connState == ConnState.CONNECTING) {
                    activeServerId = null
                    connState = ConnState.IDLE
                }
                return@launch
            }
            if (activeServerId != target.id) {
                activeServerId = target.id
                prehydrateCachedScope("profile:${target.id}")
            }
            if (connState != ConnState.CONNECTED) {
                connState = ConnState.CONNECTING
            }
            if (tsBound) {
                scope.launch { runCatching { PebbleTunnel.tailscaleStart(appContext, controlUrl = tsControlUrl); refreshMobileTailscale(includePeers = false) } }
            }
            connectProfile(target)
        }
        scope.launch(Dispatchers.Default) { registerNetworkSwitchMonitor() }
    }
    internal class NetworkSwitchTracker {
        @Volatile private var lastTransport: String = ""
        fun seed(initial: String) {
            synchronized(this) { lastTransport = initial }
        }
        fun onLost() {
            synchronized(this) { lastTransport = "none" }
        }
        fun observe(next: String): Boolean = synchronized(this) {
            if (lastTransport.isEmpty()) {
                lastTransport = next
                return false
            }
            if (next == "none") {
                lastTransport = "none"
                return false
            }
            if (next == lastTransport) return false
            lastTransport = next
            return true
        }
    }
    private val networkSwitchTracker = NetworkSwitchTracker()
    private fun classifyNetworkTransport(caps: NetworkCapabilities?): String = when {
        caps == null -> "none"
        caps.hasTransport(NetworkCapabilities.TRANSPORT_ETHERNET) -> "ethernet"
        caps.hasTransport(NetworkCapabilities.TRANSPORT_WIFI) -> "wifi"
        caps.hasTransport(NetworkCapabilities.TRANSPORT_CELLULAR) -> "cellular"
        else -> "other"
    }
    private fun registerNetworkSwitchMonitor() {
        runCatching {
            val cm = appContext.getSystemService(Context.CONNECTIVITY_SERVICE) as? ConnectivityManager ?: return
            val initial = classifyNetworkTransport(cm.getNetworkCapabilities(cm.activeNetwork))
            lastNetworkTransport = initial
            networkSwitchTracker.seed(initial)
            cm.registerDefaultNetworkCallback(object : ConnectivityManager.NetworkCallback() {
                override fun onLost(network: Network) {
                    lastNetworkTransport = "none"
                    networkSwitchTracker.onLost()
                }
                override fun onCapabilitiesChanged(network: Network, networkCapabilities: NetworkCapabilities) {
                    val next = classifyNetworkTransport(networkCapabilities)
                    if (!networkSwitchTracker.observe(next)) return
                    lastNetworkTransport = next
                    scope.launch {
                        if (activeServer == null) return@launch
                        networkSwitchJob?.cancel()
                        networkSwitchJob = scope.launch {
                            delay(250L)
                            if (activeServer == null) return@launch
                            PebbleTunnel.notifyNetworkChanged()
                            if (!inForeground) return@launch
                            if (connState == ConnState.CONNECTED && baseURL.isNotEmpty()) {
                                resume()
                            } else if (connState == ConnState.ERROR) {
                                reconnect()
                            }
                        }
                    }
                }
            })
        }
    }
    val resolvedLang: String
        get() = if (L.isSupportedLang(langPref)) langPref else L.systemLang
    fun t(key: String, vars: Map<String, Any> = emptyMap()): String {
        @Suppress("UNUSED_VARIABLE") val rev = langRevision
        return L.t(key, vars)
    }
    val isEphemeralSession: Boolean
        get() = ephemeralServer != null
    val activeServer: ServerProfile?
        get() = resolveActiveServer(ephemeralServer, servers, activeServerId)
    private val silentReconnectGateLock = Any()
    private var silentReconnectDepth: Int = 0
    private var silentReconnectDeferred: CompletableDeferred<Unit>? = null
    private var inFlightSilentReconnect: CompletableDeferred<Boolean>? = null

    internal fun beginSilentReconnectGate() {
        synchronized(silentReconnectGateLock) {
            silentReconnectDepth += 1
            if (silentReconnectDeferred == null || silentReconnectDeferred?.isCompleted == true) {
                silentReconnectDeferred = CompletableDeferred()
            }
        }
    }

    internal fun endSilentReconnectGate() {
        val toComplete: CompletableDeferred<Unit>? = synchronized(silentReconnectGateLock) {
            if (silentReconnectDepth > 0) silentReconnectDepth -= 1
            if (silentReconnectDepth == 0) {
                val d = silentReconnectDeferred
                silentReconnectDeferred = null
                d
            } else {
                null
            }
        }
        toComplete?.complete(Unit)
    }

    internal suspend fun waitForSilentReconnectIfNeeded(timeoutMs: Long = 7_000L) {
        val deferred = synchronized(silentReconnectGateLock) {
            if (silentReconnectDepth > 0) silentReconnectDeferred else null
        } ?: return
        withTimeoutOrNull(timeoutMs) { deferred.await() }
    }

    internal suspend fun runSilentReconnectOnce(error: HubException? = null): Boolean {
        val (deferred, isOwner) = synchronized(silentReconnectGateLock) {
            val existing = inFlightSilentReconnect
            if (existing != null) {
                existing to false
            } else {
                val created = CompletableDeferred<Boolean>()
                inFlightSilentReconnect = created
                created to true
            }
        }
        if (!isOwner) return deferred.await()
        return withContext(Dispatchers.Main) {
            beginSilentReconnectGate()
            try {
                val activeCur = activeServer
                if (error != null && (error.isPeerTokenMismatch || error.unauthorized) && activeCur != null && !isEphemeralSession) {
                    extractUnauthorizedPeerShortId(error)?.let { offendingPeer ->
                        ProfileRouteHintsStore.forPrefs(prefs).demotePeer(activeCur.id, offendingPeer)
                    }
                }
                reconnect(silent = true)
                val ok = isConnected && baseURL.isNotEmpty()
                deferred.complete(ok)
                ok
            } catch (t: Throwable) {
                deferred.complete(false)
                if (t is kotlinx.coroutines.CancellationException) throw t
                false
            } finally {
                synchronized(silentReconnectGateLock) {
                    if (inFlightSilentReconnect === deferred) {
                        inFlightSilentReconnect = null
                    }
                }
                endSilentReconnectGate()
            }
        }
    }

    internal fun handleRuntimeUnauthorized(seq: Int, usedToken: String, error: HubException? = null) {
        if (seq != connSeq) return
        if (authToken.isNotBlank() && usedToken != authToken) {
            if (baseURL.isNotEmpty()) {
                startStream(baseURL, authToken)
            }
            return
        }
        if (error != null && error.isAuthRevoked) {
            online = false
            stream.stop()
            connState = ConnState.UNAUTHORIZED
            connError = L.t("needsToken")
            clearActiveNotificationsAndService()
            return
        }
        val activeCur = activeServer
        if (!isEphemeralSession && activeCur != null) {
            online = false
            stream.stop()
            ClientDiagnosticsLogger.log("warn", "conn", "runtime peer mismatch / transient 401 on paired profile, triggering single-flight silent reconnect")
            scope.launch {
                if (seq != connSeq) return@launch
                runSilentReconnectOnce(error)
            }
            return
        }
        online = false
        stream.stop()
        connState = ConnState.UNAUTHORIZED
        connError = L.t("needsToken")
        clearActiveNotificationsAndService()
    }

    private var cachedApi: ApiClient? = null
    private var cachedApiUrl: String = ""
    private var cachedApiToken: String = ""
    val api: ApiClient
        get() {
            val url = baseURL
            val tok = authToken
            val existing = cachedApi
            if (existing != null && cachedApiUrl == url && cachedApiToken == tok) return existing
            return ApiClient(
                base = url,
                token = tok,
                beforeRequest = { waitForSilentReconnectIfNeeded() },
                endpointProvider = { baseURL to authToken },
                endpointIdentityProvider = { "${baseURL.trim().trimEnd('/')}|${(serverInfo?.hostId ?: "").trim().lowercase()}" },
                onAuthRevoked = { err ->
                    withContext(Dispatchers.Main) {
                        handleRuntimeUnauthorized(seq = connSeq, usedToken = tok, error = err)
                    }
                },
                onSilentReconnect = { err ->
                    if (activeServer != null && !isEphemeralSession) {
                        runSilentReconnectOnce(err)
                    } else {
                        false
                    }
                },
            ).also {
                cachedApi = it
                cachedApiUrl = url
                cachedApiToken = tok
            }
        }
    val isConnected: Boolean
        get() = connState == ConnState.CONNECTED
    val showContextStatsInChat: Boolean
        get() = ChatDetailVisibility.showContextCache(resolvedUIMode)
    fun showContextStatsInChatFor(botId: String?, override: SessionContextConfig? = null): Boolean = ChatDetailVisibility.showContextCache(resolvedUIMode)
    fun effectiveFallbackTtlSecFor(botId: String?, override: SessionContextConfig? = null): Int { override?.fallbackTtlSec?.takeIf { it > 0 }?.let { return it }; if (botId != null) { botById(botId)?.sessionContext?.fallbackTtlSec?.takeIf { it > 0 }?.let { return it } }; return settings?.sessionContext?.fallbackTtlSec?.takeIf { it > 0 } ?: 300 }
    fun effectiveContextWindowTokensFor(botId: String?, override: SessionContextConfig? = null): Int { override?.contextWindowTokens?.takeIf { it > 0 }?.let { return it }; if (botId != null) { botById(botId)?.sessionContext?.contextWindowTokens?.takeIf { it > 0 }?.let { return it } }; return settings?.sessionContext?.contextWindowTokens?.takeIf { it > 0 } ?: DEFAULT_CONTEXT_WINDOW_TOKENS }
    fun updateThemePref(value: String, persist: Boolean = !isEphemeralSession) { themePref = value; if (persist) { prefs.edit().putString("pebble.theme", value).apply() } }
    fun updateLangPref(value: String, persist: Boolean = !isEphemeralSession) { langPref = value; if (persist) { prefs.edit().putString("pebble.lang", value).apply() }; L.lang = resolvedLang; langRevision += 1; NotificationHelper.ensureChannels(appContext) }
    fun markUnboxPermsDone() { unboxPermsDone = true; if (!isEphemeralSession) { prefs.edit().putBoolean("pebble.unboxPermsDone", true).apply() } }
    fun updateSortMode(mode: BotSortMode) { sortMode = mode; prefs.edit().putString("pebble.sortMode", mode.raw).apply() }
    fun resolveBotList(query: String = ""): ResolvedBotList {
        val mode = sortMode
        val currentBots = bots
        val timestamps = if (mode == BotSortMode.RECENT) {
            buildMap<String, String>(currentBots.size) {
                for (b in currentBots) {
                    val ts = last[b.id]?.createdAt ?: b.lastMessage?.createdAt
                    if (!ts.isNullOrEmpty()) put(b.id, ts)
                }
            }
        } else {
            emptyMap()
        }
        return botListLayout.resolve(bots = currentBots, lastTimestamps = timestamps, sortMode = mode, query = query)
    }
    fun orderedBotItems(query: String = ""): List<ResolvedBotItem> = resolveBotList(query).flattenedItems()
    fun orderedBots(query: String = ""): List<BotStatus> = resolveBotList(query).flattenedBots()
    fun togglePin(id: String) { updateBotListLayout(botListLayout.togglePin(id)) }
    fun moveManualOrder(newOrder: List<String>) { updateBotListLayout(botListLayout.copy(entries = newOrder.map { BotManualEntry.bot(it) })) }
    fun reorderPinned(draggedId: String, targetId: String) { val next = botListLayout.reorderPinned(draggedId, targetId, bots.map { it.id }); if (next != botListLayout) updateBotListLayout(next) }
    fun createBotGroup(name: String, initialBotId: String? = null): String? { val (next, id) = botListLayout.createGroup(name, initialBotId, bots.map { it.id }); if (id != null) { updateBotListLayout(next); if (sortMode != BotSortMode.MANUAL) updateSortMode(BotSortMode.MANUAL) }; return id }
    fun renameBotGroup(groupId: String, name: String) { val next = botListLayout.renameGroup(groupId, name); if (next != botListLayout) updateBotListLayout(next) }
    fun dissolveBotGroup(groupId: String) { val next = botListLayout.dissolveGroup(groupId); if (next != botListLayout) updateBotListLayout(next) }
    fun toggleBotGroupCollapsed(groupId: String) { val next = botListLayout.toggleGroupCollapsed(groupId); if (next != botListLayout) updateBotListLayout(next) }
    fun moveBotToGroup(botId: String, groupId: String?) { val next = botListLayout.moveBotToGroup(botId, groupId, bots.map { it.id }); if (next != botListLayout) { updateBotListLayout(next); if (groupId != null && sortMode != BotSortMode.MANUAL) updateSortMode(BotSortMode.MANUAL) } }
    fun reorderManualBot(draggedId: String, targetBotId: String) { val next = botListLayout.reorderManualBot(draggedId, targetBotId, bots.map { it.id }); if (next != botListLayout) updateBotListLayout(next) }
    fun reorderManualGroup(draggedGroupId: String, targetEntry: BotManualEntry) { val next = botListLayout.reorderManualGroup(draggedGroupId, targetEntry, bots.map { it.id }); if (next != botListLayout) updateBotListLayout(next) }
    private fun loadBotListLayout(): BotListLayoutState { val pinned = loadStringList("pebble.pinned"); val groupsRaw = prefs.getString("pebble.botGroups", null); val groups = if (groupsRaw != null) { runCatching { HubJson.decodeFromString<List<BotGroup>>(groupsRaw) }.getOrDefault(emptyList()) } else { emptyList() }; val entriesRaw = prefs.getString("pebble.manualEntries", null); val entries = if (entriesRaw != null) { runCatching { HubJson.decodeFromString<List<BotManualEntry>>(entriesRaw) }.getOrDefault(emptyList()) } else { loadStringList("pebble.manualOrder").map { BotManualEntry.bot(it) } }; return BotListLayoutState(pinnedIds = pinned, groups = groups, entries = entries) }
    private var botListLayoutPersistJob: Job? = null
    internal fun applyLocalBotListLayout(next: BotListLayoutState, persist: Boolean = !isEphemeralSession) {
        botListLayout = next
        pinnedIds = next.pinnedIds
        val flattened = next.flattenedManualBotIds()
        manualOrder = flattened
        if (persist) {
            botListLayoutPersistJob?.cancel()
            botListLayoutPersistJob = scope.launch {
                delay(150L)
                val encoded = withContext(Dispatchers.Default) {
                    arrayOf(
                        HubJson.encodeToString(next.pinnedIds),
                        HubJson.encodeToString(next.groups),
                        HubJson.encodeToString(next.entries),
                        HubJson.encodeToString(flattened),
                    )
                }
                prefs.edit()
                    .putString("pebble.pinned", encoded[0])
                    .putString("pebble.botGroups", encoded[1])
                    .putString("pebble.manualEntries", encoded[2])
                    .putString("pebble.manualOrder", encoded[3])
                    .apply()
            }
        }
    }
    private fun updateBotListLayout(next: BotListLayoutState) { val pinnedChanged = next.pinnedIds != botListLayout.pinnedIds; applyLocalBotListLayout(next); if (pinnedChanged) { syncPinnedBotsToServer(next.pinnedIds) } }
    private fun loadStringList(key: String): List<String> { val raw = prefs.getString(key, null) ?: return emptyList(); return runCatching { HubJson.decodeFromString<List<String>>(raw) }.getOrDefault(emptyList()) }
    private fun saveStringList(key: String, list: List<String>) { prefs.edit().putString(key, HubJson.encodeToString(list)).apply() }
    internal fun persistServers() { if (isEphemeralSession) return; secureStore.write("servers", HubJson.encodeToString(servers)); prefs.edit().putString("pebble.activeServer", activeServerId).apply() }
    fun onForegroundChanged(foreground: Boolean) { val wasBg = !inForeground; inForeground = foreground; if (!foreground) { composerPredTrigger.onForegroundLost() }; syncPresenceImpl(force = true); if (foreground) { if (wasBg && connState == ConnState.CONNECTED && baseURL.isNotEmpty() && activeServer != null) { scope.launch { resume() } }; for (bid in cloneActivity.activeBotIds()) { botNotifFlushJobs.remove(bid)?.cancel(); pendingNotifCloneTaskIds.remove(bid); botNotifThrottle.clear(bid); NotificationHelper.cancelBotActivity(appContext, bid) }; BotActivityService.stop(appContext) } else { flushPendingCachePersists(); trimMemory(aggressive = false); syncBackgroundService(); if (isConnected) { for (bid in cloneActivity.activeBotIds()) { syncBotActivityNotification(bid, immediate = true) } } } }
    fun trimMemory(aggressive: Boolean = false) {
        flushPendingCachePersists()
        synchronized(mediaCache) {
            mediaCache.clear()
            mediaCacheBytes = 0L
        }
        ai.pebble.android.ui.chat.clearAuthMediaCache()
        ai.pebble.android.notify.BotNotificationAvatar.clearCache()
        ai.pebble.android.ui.desktop.SyntaxHighlighter.clearCache()
        ai.pebble.android.ui.chat.MarkdownParser.clearCache()
        ai.pebble.android.ui.chat.clearInlineMarkdownCache()
        ai.pebble.android.ui.chat.clearChatErrorCache()
        if (!aggressive) return
        val busyIds = bots.asSequence().filter { it.isBusy || it.compacting }.map { it.id }.toHashSet()
        val keepId = activeChat
        val evictIds = msgs.keys.filter { bid -> bid != keepId && bid !in busyIds }
        for (bid in evictIds) {
            msgs.remove(bid)
            messageWindows.remove(bid)
            detachedNewCount.remove(bid)
            messageWindowGen.remove(bid)
            msgIdCache.remove(bid)
            liveMessageIds.remove(bid)
            hydratedMessageBots.remove(bid)
            syncedMessageBots.remove(bid)
            messageEtags.remove(bid)
        }
    }
    fun onActivityResumed() { inForeground = true; refreshDetectedTimezone(); BotActivityService.stop(appContext); syncPresenceImpl() }
    internal fun activeActivityBotNames(): List<String> { val activeIds = cloneActivity.activeBotIds(); return bots.filter { it.isBusy || it.id in activeIds }.map { it.displayName } }
    fun prepareBackgroundServiceForPause() { val busyNames = activeActivityBotNames(); if (isConnected && busyNames.isNotEmpty()) { BotActivityService.start(appContext, busyNames) } }
    internal fun clearActiveNotificationsAndService() { val botIds = (activeBusyBots + cloneActivity.activeBotIds() + bots.map { it.id }).toSet(); botNotifFlushJobs.values.forEach { it.cancel() }; botNotifFlushJobs.clear(); pendingNotifCloneTaskIds.clear(); botNotifThrottle.clearAll(); NotificationHelper.cancelAllActiveNotifications(context = appContext, botIds = botIds, takeoverIds = activeTakeoverIds.toList(), approvalIds = activeApprovalIds.toList()); activeBusyBots.clear(); cloneActivity.clear(); botSteps.clear(); activeTakeoverIds.clear(); activeApprovalIds.clear(); pendingNotificationInterrupts.clear(); BotActivityService.stop(appContext) }
    suspend fun interruptBotWhenReady(botId: String, timeoutMs: Long = 8_000L) { val trimmed = botId.trim(); if (trimmed.isEmpty()) return; if (isConnected && baseURL.isNotEmpty()) { pendingNotificationInterrupts.remove(trimmed); runCatching { interruptBot(trimmed) }; return }; pendingNotificationInterrupts.add(trimmed); val server = activeServer; if (server == null) { pendingNotificationInterrupts.remove(trimmed); return }; val activeJob = initialConnectJob; val jobToAwait = when { activeJob != null && activeJob.isActive -> activeJob; connState != ConnState.UNAUTHORIZED -> { scope.launch { connectProfile(server) }.also { initialConnectJob = it } } else -> null }; if (jobToAwait != null) { withTimeoutOrNull(timeoutMs) { jobToAwait.join() } }; if (isConnected && baseURL.isNotEmpty() && pendingNotificationInterrupts.remove(trimmed)) { runCatching { interruptBot(trimmed) } } }
    internal fun drainPendingNotificationInterrupts() { if (!isConnected || baseURL.isEmpty() || pendingNotificationInterrupts.isEmpty()) return; val queued = pendingNotificationInterrupts.toList(); pendingNotificationInterrupts.clear(); for (botId in queued) { scope.launch { runCatching { interruptBot(botId) } } } }
    fun setActiveChat(botId: String?, owner: Any = DEFAULT_ACTIVE_CHAT_OWNER) { activeChatOwners.remove(owner); if (botId != null) { activeChatOwners[owner] = botId; prehydrateBotFromCacheSync(botId); if (!serverSupportsReadSync) { unread.remove(botId) } }; activeChat = activeChatOwners.values.lastOrNull(); syncPresenceImpl() }
    fun clearActiveChatIf(botId: String, owner: Any? = null) { if (owner != null) { if (activeChatOwners[owner] == botId) { activeChatOwners.remove(owner) } } else { val it = activeChatOwners.entries.iterator(); while (it.hasNext()) { if (it.next().value == botId) { it.remove() } } }; activeChat = activeChatOwners.values.lastOrNull(); syncPresenceImpl() }
    fun cachedCommands(botId: String): List<SlashCommandItem> = commandsCache[botId]?.second.orEmpty(); fun toggleUnread(id: String) = toggleUnreadImpl(id)
    fun scheduleMarkBotRead(botId: String, lastReadMsgId: String? = null, immediate: Boolean = false) = scheduleMarkBotReadImpl(botId, lastReadMsgId, immediate)
    internal fun removeBotState(id: String) {
        bots = bots.filterNot { it.id == id }; composerPredEpochs.remove(id); composerPredTrigger.onBotRemoved(id); msgs.remove(id); messageWindows.remove(id); detachedNewCount.remove(id); messageWindowGen.remove(id); botReadStates.remove(id); readReportJobs.remove(id)?.cancel(); lastReportedReadMsgIds.remove(id); msgIdCache.remove(id); liveMessageIds.remove(id); messageSyncSeq.remove(id); if (id in loadingMessageBots) loadingMessageBots = loadingMessageBots - id; last.remove(id); unread.remove(id); tools.remove(id); cancelPersistJob(id); hydratedMessageBots.remove(id); syncedMessageBots.remove(id); messageEtags.remove(id); commandsCache.remove(id); commandLoadJobs.remove(id)?.cancel(); taskLoadJobs.remove(id)?.cancel(); tasksFetchedAtMs.remove(id); rippleLoadJobs.remove(id)?.cancel(); ripplesFetchedAtMs.remove(id); val scopeKey = activeCacheScope
        if (!isEphemeralSession && !scopeKey.isNullOrEmpty()) { scope.launch { chatCache.deleteBot(scopeKey, id) }; scheduleBotSnapshotPersist() }
        botNotifFlushJobs.remove(id)?.cancel(); pendingNotifCloneTaskIds.remove(id); botNotifThrottle.clear(id)
        botSteps.remove(id); activeBusyBots.remove(id); cloneActivity.removeBot(id)
        liveTurnHandoffJobs.remove(id)?.cancel()
        liveTurns.remove(id)?.turnId?.takeIf { it.isNotEmpty() }?.let { tid -> expandedReplyKeys.remove(tid); clearLiveProseExpandedKeysForTurn(expandedBubbleIds, tid) }
        expandedReplyKeys.remove("live_$id")
        clearLiveProseExpandedKeysForTurn(expandedBubbleIds, "live_$id")
        tasks.remove(id)?.forEach { t -> taskEvents.remove(t.id); taskOutbox.remove(t.id); taskFetchedSeq.remove(t.id); taskTools.remove(t.id); taskToolSeq.remove(t.id); taskStreamText.remove(t.id); expandedReplyKeys.remove("task_live_${t.id}"); clearLiveProseExpandedKeysForTurn(expandedBubbleIds, "task_live_${t.id}") }
        ripples.remove(id)?.forEach { r -> ripplePosts.remove(r.id); failedRipplePosts.remove(r.id); rippleEventSeq.remove(r.id) }
        removeBotOutboxForBot(id)
    }
    private val msgIdCache = HashMap<String, Pair<List<ChatMessage>, HashSet<String>>>()
    internal fun setBotMessagesDirect(botId: String, messages: List<ChatMessage>) {
        val idSet = HashSet<String>(maxOf(16, messages.size * 2)).apply {
            for (i in messages.indices) add(messages[i].id)
        }
        msgIdCache[botId] = messages to idSet
        msgs[botId] = messages
    }
    internal fun pushIncoming(botId: String, msg: ChatMessage) {
        if (shouldSuppressLiveAppend(messageWindows[botId]) && !isSyntheticLocalMessage(msg)) {
            if (msg.id.isNotEmpty()) liveMessageIds.getOrPut(botId) { HashSet() }.add(msg.id)
            resolveBotOutboxForIncomingMessage(botId, msg, matchedClientMsgId = msg.clientMsgId?.trim()?.takeIf { it.isNotEmpty() })
            if (msg.role != "system" && msg.role != "context_rotation" && msg.role != "agent_reply" && msg.role != "internal") {
                val prevLast = last[botId]
                val curLastMs = parseIsoInstant(prevLast?.createdAt)?.toEpochMilli()
                val inMs = parseIsoInstant(msg.createdAt)?.toEpochMilli()
                val existingLastIsNewer = curLastMs != null && inMs != null && curLastMs > inMs
                if (!existingLastIsNewer) { last[botId] = msg; scheduleBotSnapshotPersist() }
                detachedNewCount[botId] = (detachedNewCount[botId] ?: 0) + 1
                if (activeChat != botId) {
                    if (!serverSupportsReadSync) {
                        unread[botId] = (unread[botId] ?: 0) + 1
                    } else if (isVisibleUnreadRole(msg.role)) {
                        val curRead = botReadStates[botId] ?: BotUnreadState()
                        val nextRead = applyIncomingMessageToReadState(curRead, msg)
                        if (nextRead != curRead) {
                            botReadStates[botId] = nextRead
                            unread[botId] = nextRead.effectiveBadgeCount
                        }
                    }
                }
                if (msg.role == "assistant") {
                    val from = msg.from.orEmpty().trim().lowercase()
                    val isAutomatedReceipt = from.startsWith("routine:") || from.startsWith("task:") || from.startsWith("schedule") || from.startsWith("webhook")
                    val shouldNotify = (!inForeground || activeChat != botId) && (isAutomatedReceipt || botId !in activeBusyBots)
                    if (shouldNotify) { val botIdx = botIndexOf(botId); val botObj = bots.getOrNull(botIdx); val botName = botObj?.displayName ?: botId; val preview = plainPreview(msg.body); val body = preview.ifEmpty { L.t("newMessage") }; NotificationHelper.showBotMessageAlert(context = appContext, id = msg.id.ifEmpty { "$botId:${System.currentTimeMillis()}" }, botId = botId, title = botName, body = body, botName = botName, botAvatar = botObj?.avatar, botColor = botObj?.color, botIndex = botIdx) }
                }
            }
            return
        }
        val list = msgs[botId].orEmpty()
        if (msg.id.isNotEmpty() && liveMessageIds[botId]?.contains(msg.id) == true) return
        val incomingClientId = if (isSyntheticLocalMessage(msg)) "" else msg.clientMsgId?.trim().orEmpty()
        val idSet: HashSet<String>? = if (list.isNotEmpty()) {
            val cached = msgIdCache[botId]
            val set = if (cached != null && cached.first === list) {
                cached.second
            } else {
                HashSet<String>(maxOf(16, list.size * 2)).apply {
                    for (i in list.indices) add(list[i].id)
                }
            }
            val existingIdx = when {
                set.contains(msg.id) -> list.indexOfLast { it.id == msg.id }
                incomingClientId.isNotEmpty() -> list.indexOfLast {
                    !isSyntheticLocalMessage(it) && it.clientMsgId?.trim() == incomingClientId
                }
                else -> -1
            }
            if (existingIdx >= 0) {
                val isCrossHostClientDup = list[existingIdx].id != msg.id
                val rawMerged = mergeMessageUpdate(list[existingIdx], msg)
                val merged = if (isCrossHostClientDup) {
                    rawMerged.copy(
                        id = list[existingIdx].id,
                        createdAt = list[existingIdx].createdAt,
                        originHost = list[existingIdx].originHost,
                    )
                } else {
                    rawMerged
                }
                val dupIdx = findMatchingLocalPlaceholderIndex(list, merged, serverSupportsClientMsgIDEcho = serverSupportsClientMsgIDEcho)
                val hasDistinctDup = dupIdx >= 0 && dupIdx != existingIdx
                val dupCid = if (hasDistinctDup) normalizedLocalClientMsgId(list[dupIdx]) else null
                val changed = (merged != list[existingIdx]) || hasDistinctDup
                if (changed) {
                    val next = ArrayList<ChatMessage>(list.size)
                    for (i in list.indices) {
                        if (i == existingIdx) next.add(merged)
                        else if (hasDistinctDup && i == dupIdx) continue
                        else next.add(list[i])
                    }
                    setBotMessagesDirect(botId, next)
                    messageEtags.remove(botId)
                    scheduleBotCachePersist(botId)
                } else if (cached == null || cached.first !== list) {
                    msgIdCache[botId] = list to set
                }
                if (!isSyntheticLocalMessage(merged)) {
                    if (merged.id.isNotEmpty()) liveMessageIds.getOrPut(botId) { HashSet() }.add(merged.id)
                    if (msg.id.isNotEmpty()) liveMessageIds.getOrPut(botId) { HashSet() }.add(msg.id)
                    resolveBotOutboxForIncomingMessage(botId, merged, matchedClientMsgId = dupCid)
                    if (last[botId]?.id == merged.id && last[botId] != merged) {
                        last[botId] = merged
                        scheduleBotSnapshotPersist()
                    }
                }
                return
            }
            set
        } else {
            null
        }
        val inMs = parseIsoInstant(msg.createdAt)?.toEpochMilli()
        val reconcileRes = reconcileIncomingMessageWithLocal(list, msg, serverSupportsClientMsgIDEcho = serverSupportsClientMsgIDEcho)
        val didReplaceLocal = reconcileRes.replaced
        val tailMsg = list.lastOrNull()
        val tailMs = parseIsoInstant(tailMsg?.createdAt)?.toEpochMilli()
        val next: List<ChatMessage> = if (didReplaceLocal) {
            reconcileRes.messages
        } else {
            if (inMs != null && tailMs != null && inMs < tailMs) { val mutable = ArrayList<ChatMessage>(list.size + 1).apply { addAll(list) }; var idx = mutable.size; while (idx > 0) { val prevMs = parseIsoInstant(mutable[idx - 1].createdAt)?.toEpochMilli(); if (prevMs != null && prevMs <= inMs) break; idx -= 1 }; mutable.add(idx, msg); mutable } else { ArrayList<ChatMessage>(list.size + 1).apply { addAll(list); add(msg) } }
        }
        val nextIdSet = if (didReplaceLocal) {
            HashSet<String>(maxOf(16, next.size * 2)).apply { for (i in next.indices) add(next[i].id) }
        } else {
            (idSet ?: HashSet(16)).also { it.add(msg.id) }
        }
        msgIdCache[botId] = next to nextIdSet
        if (msg.id.isNotEmpty() && !isSyntheticLocalMessage(msg)) { liveMessageIds.getOrPut(botId) { HashSet() }.add(msg.id) }
        msgs[botId] = next
        if (!isSyntheticLocalMessage(msg)) {
            resolveBotOutboxForIncomingMessage(botId, msg, matchedClientMsgId = reconcileRes.matchedClientMsgId)
            messageEtags.remove(botId); scheduleBotCachePersist(botId)
        }
        if (msg.role == "context_rotation" && msg.rotation != null) {
            val idx = botIndexOf(botId)
            if (idx >= 0) {
                val cur = bots[idx]
                val nextSess = applyContextRotationToSession(cur.session, msg.rotation)
                if (cur.session != nextSess) {
                    val updated = bots.toMutableList()
                    updated[idx] = cur.copy(session = nextSess)
                    bots = updated
                    scheduleBotSnapshotPersist()
                }
            }
        }
        if (msg.role != "system" && msg.role != "context_rotation" && msg.role != "agent_reply" && msg.role != "internal") {
            val prevLast = last[botId]
            val curLastMs = if (prevLast != null && tailMsg != null && prevLast.id == tailMsg.id) tailMs else parseIsoInstant(prevLast?.createdAt)?.toEpochMilli()
            val existingLastIsNewer = curLastMs != null && inMs != null && curLastMs > inMs
            if (!existingLastIsNewer) { last[botId] = msg; if (!isSyntheticLocalMessage(msg)) { scheduleBotSnapshotPersist() } }
            if (activeChat != botId) {
                if (!serverSupportsReadSync) {
                    unread[botId] = (unread[botId] ?: 0) + 1
                } else if (!isSyntheticLocalMessage(msg) && isVisibleUnreadRole(msg.role)) {
                    val curRead = botReadStates[botId] ?: BotUnreadState()
                    val nextRead = applyIncomingMessageToReadState(curRead, msg)
                    if (nextRead != curRead) {
                        botReadStates[botId] = nextRead
                        unread[botId] = nextRead.effectiveBadgeCount
                    }
                }
            }
            if (msg.role == "assistant") {
                val from = msg.from.orEmpty().trim().lowercase()
                val isAutomatedReceipt = from.startsWith("routine:") ||
                    from.startsWith("task:") ||
                    from.startsWith("schedule") ||
                    from.startsWith("webhook")
                val shouldNotify = (!inForeground || activeChat != botId) &&
                    (isAutomatedReceipt || botId !in activeBusyBots)
                if (shouldNotify) { val botIdx = botIndexOf(botId); val botObj = bots.getOrNull(botIdx); val botName = botObj?.displayName ?: botId; val preview = plainPreview(msg.body); val body = preview.ifEmpty { L.t("newMessage") }; NotificationHelper.showBotMessageAlert(context = appContext, id = msg.id.ifEmpty { "$botId:${System.currentTimeMillis()}" }, botId = botId, title = botName, body = body, botName = botName, botAvatar = botObj?.avatar, botColor = botObj?.color, botIndex = botIdx) }
            }
        }
    }
    internal fun updateIncoming(botId: String, msg: ChatMessage) {
        markMessageUpdated(msg.id)
        val existing = msgs[botId]
        var changed = false
        if (existing != null) {
            val cached = msgIdCache[botId]
            val idx = if (cached != null && cached.first === existing && !cached.second.contains(msg.id)) {
                -1
            } else {
                existing.indexOfLast { it.id == msg.id }
            }
            if (idx >= 0) {
                val merged = mergeMessageUpdate(existing[idx], msg)
                if (merged != existing[idx]) {
                    val next = ArrayList<ChatMessage>(existing.size).apply { addAll(existing) }
                    next[idx] = merged
                    if (cached != null && cached.first === existing) {
                        msgIdCache[botId] = next to cached.second
                    }
                    msgs[botId] = next
                    if (last[botId]?.id == msg.id) { last[botId] = merged }
                    changed = true
                }
            } else if (last[botId]?.id == msg.id) {
                val prevLast = last[botId]!!
                val merged = mergeMessageUpdate(prevLast, msg)
                if (merged != prevLast) {
                    last[botId] = merged
                    changed = true
                }
            }
        } else if (last[botId]?.id == msg.id) {
            val prevLast = last[botId]!!
            val merged = mergeMessageUpdate(prevLast, msg)
            if (merged != prevLast) {
                last[botId] = merged
                changed = true
            }
        }
        if (changed) {
            messageEtags.remove(botId)
            scheduleBotCachePersist(botId)
        }
    }
    internal fun upsertBot(st: BotStatus) { val reconciled = reconcileBotComposerPrediction(st, composerPredEpochs); val current = bots; val idx = botLookup.indexOf(current, reconciled.id); if (idx >= 0 && current[idx] == reconciled) return; val list = current.toMutableList(); if (idx >= 0) list[idx] = reconciled else list.add(reconciled); bots = list }
    internal fun startStream(url: String, tok: String) = startStreamImpl(url, tok); internal fun syncBackgroundService() = syncBackgroundServiceImpl(); suspend fun connectProfile(profile: ServerProfile, silent: Boolean = false, onPhase: ((PairingPhase) -> Unit)? = null) = connectProfileImpl(profile, silent = silent, onPhase = onPhase); suspend fun cancelPendingConnect() = cancelPendingConnectImpl(); suspend fun resume() = resumeImpl(); suspend fun addAndConnectServer(label: String, address: String, token: String, standbyAddress: String? = null, standbyToken: String? = null, ephemeral: Boolean = false, onPhase: ((PairingPhase) -> Unit)? = null) = addAndConnectServerImpl(label, address, token, standbyAddress, standbyToken, ephemeral, onPhase = onPhase); suspend fun connectEphemeralServer(address: String, token: String = "", label: String = "") = connectEphemeralServerImpl(label, address, token); suspend fun selectServer(id: String) = selectServerImpl(id); suspend fun removeServer(id: String) = removeServerImpl(id); suspend fun reconnect(silent: Boolean = false) = reconnectImpl(silent = silent); suspend fun refreshBots() = refreshBotsImpl(); suspend fun loadMessages(botId: String, force: Boolean = false) = loadMessagesImpl(botId, force); suspend fun loadMessagesWithRetry(botId: String, force: Boolean = false) = loadMessagesWithRetryImpl(botId, force); suspend fun loadCollabMessages(botId: String, peerId: String, limit: Int = 200) : List<ChatMessage> = loadCollabMessagesImpl(botId, peerId, limit); suspend fun fetchMediaBytes(path: String) : ByteArray = fetchMediaBytesImpl(path); suspend fun fetchCommands(botId: String, force: Boolean = false) : List<SlashCommandItem> = fetchCommandsImpl(botId, force); suspend fun fetchMentions(botId: String, query: String) : List<MentionCandidate> = fetchMentionsImpl(botId, query)
    suspend fun searchHistory(botId: String, query: String) : List<HistoryHit> = searchHistoryImpl(botId, query); suspend fun searchGlobalMessages(query: String, botId: String? = null, before: String? = null, limit: Int = 20, maxChars: Int = 140): HistorySearchResp = searchGlobalMessagesImpl(query, botId, before, limit, maxChars); suspend fun loadOlderMessages(botId: String): Int = loadOlderMessagesImpl(botId); suspend fun loadNewerMessages(botId: String): Int = loadNewerMessagesImpl(botId); suspend fun loadMessagesAround(botId: String, messageId: String, before: Int = DEFAULT_AROUND_WINDOW_HALF, after: Int = DEFAULT_AROUND_WINDOW_HALF): Boolean = loadMessagesAroundImpl(botId, messageId, before, after); suspend fun jumpBackToLatestWindow(botId: String) = jumpBackToLatestWindowImpl(botId); suspend fun uploadAttachment(botId: String, bytes: ByteArray, filename: String, mimeType: String, onProgress: ((Int) -> Unit)? = null): InboundAttachmentResponse = uploadAttachmentImpl(botId, bytes, filename, mimeType, onProgress); suspend fun deleteStagedAttachment(botId: String, attachmentId: String) = deleteStagedAttachmentImpl(botId, attachmentId); suspend fun sendMessage(botId: String, text: String, mediaIds: List<String> = emptyList(), mode: String? = null, replyTo: MessageReplyTo? = null, clientMsgId: String? = null): String? = sendMessageImpl(botId, text, mediaIds, mode, replyTo, clientMsgId); suspend fun forwardMessage(sourceBotId: String, messageId: String, targetBotId: String, note: String? = null, mediaIds: List<String> = emptyList(), mode: String? = null, clientMsgId: String? = null): ForwardMessageResp = forwardMessageImpl(sourceBotId, messageId, targetBotId, note, mediaIds, mode, clientMsgId); fun submitChatMessage(botId: String, text: String, attachments: List<PendingAttachment> = emptyList(), mode: String? = null, replyTo: MessageReplyTo? = null, pendingForward: PendingForward? = null): String? = submitChatMessageImpl(botId, text, attachments, mode, replyTo, pendingForward); fun retryFailedMessage(botId: String, clientMsgId: String) = retryFailedMessageImpl(botId, clientMsgId); fun deleteFailedMessage(botId: String, clientMsgId: String) = deleteFailedMessageImpl(botId, clientMsgId); suspend fun deleteBotQueueItem(botId: String, itemId: Long) = deleteBotQueueItemImpl(botId, itemId); suspend fun updateBotQueueItem(botId: String, itemId: Long, text: String) = updateBotQueueItemImpl(botId, itemId, text); suspend fun steerBotQueueItem(botId: String, itemId: Long): String? = steerBotQueueItemImpl(botId, itemId); suspend fun resumeBotQueue(botId: String) = resumeBotQueueImpl(botId); suspend fun interruptBot(botId: String) : Boolean = interruptBotImpl(botId); suspend fun resetBot(botId: String) = resetBotImpl(botId); suspend fun rotateBot(botId: String) = rotateBotImpl(botId); suspend fun botDetail(botId: String) : BotStatus = botDetailImpl(botId); suspend fun createBot(body: Map<String, Any?>) : BotStatus = createBotImpl(body); suspend fun createBot(req: CreateBotRequest) : BotStatus = createBotImpl(req)
    suspend fun updateBot(botId: String, body: Map<String, Any?>) : BotStatus = updateBotImpl(botId, body); suspend fun updateBot(botId: String, update: BotUpdate) : BotStatus = updateBotImpl(botId, update); suspend fun fetchBotPreflight(botId: String): RuntimePreflightResult = api.fetchBotPreflight(botId); suspend fun runBotBootstrap(botId: String, setupCommand: String? = null, force: Boolean = true): RuntimeBootstrapResult = api.runBotBootstrap(botId, setupCommand, force); suspend fun updateBotAllowedProjects(botId: String, allowedProjects: List<String>) : BotStatus = updateBotAllowedProjectsImpl(botId, allowedProjects); suspend fun deleteBot(botId: String) = deleteBotImpl(botId); suspend fun loadTrashedBots(): List<TrashedBotSummary> = loadTrashedBotsImpl(); suspend fun restoreTrashedBot(botId: String): BotStatus = restoreTrashedBotImpl(botId); suspend fun purgeTrashedBot(botId: String) = purgeTrashedBotImpl(botId); suspend fun fetchMemories(scope: String, botId: String? = null, query: String = "", kind: String = "", tags: String = "", status: String = "", limit: Int = 50): MemoryList = fetchMemoriesImpl(scope, botId, query, kind, tags, status, limit); suspend fun saveMemory(body: Map<String, Any?>): MemorySaveResp = saveMemoryImpl(body); suspend fun patchMemory(id: String, body: Map<String, Any?>): MemoryPatchResp = patchMemoryImpl(id, body); suspend fun deleteMemory(id: String, hard: Boolean = false, dismiss: Boolean = false) = deleteMemoryImpl(id, hard, dismiss); suspend fun fetchMemoryIndex(scope: String? = null, botId: String? = null): MemoryIndexDoc = fetchMemoryIndexImpl(scope, botId)
    suspend fun saveMemoryIndex(content: String, scope: String? = null, botId: String? = null): MemoryIndexDoc = saveMemoryIndexImpl(content, scope, botId); suspend fun fetchMemoryStatus(botId: String? = null): MemoryStatusResp = fetchMemoryStatusImpl(botId); suspend fun runMemoryDream(botId: String? = null): MemoryDreamRunResp = runMemoryDreamImpl(botId); suspend fun reindexMemory(): MemoryReindexResp = reindexMemoryImpl(); suspend fun importMagpieMemory(mode: String, botId: String? = null): MemoryImportResp = importMagpieMemoryImpl(mode, botId)
suspend fun previewMemoryImport(raw: String, source: String, strategy: String, scope: String = "global", botId: String? = null): MemoryImportPreviewResp = previewMemoryImportImpl(raw, source, strategy, scope, botId)
suspend fun commitMemoryImport(raw: String, source: String, strategy: String, scope: String = "global", botId: String? = null): MemoryImportCommitResp = commitMemoryImportImpl(raw, source, strategy, scope, botId)
suspend fun rollbackMemoryImport(snapshotId: String): MemoryImportRollbackResp = rollbackMemoryImportImpl(snapshotId); suspend fun saveMemoryConfig(memory: Map<String, Any?>): SettingsData = saveMemoryConfigImpl(memory); suspend fun fetchLocalEmbedStatus(peerId: String? = null): LocalEmbedStatus = fetchLocalEmbedStatusImpl(peerId); suspend fun installLocalEmbed(modelId: String, mirrorUrl: String = "", activate: Boolean = true, peerId: String? = null): LocalEmbedStatus = installLocalEmbedImpl(modelId, mirrorUrl, activate, peerId); suspend fun cancelLocalEmbedInstall(peerId: String? = null): LocalEmbedActionResp = cancelLocalEmbedInstallImpl(peerId); suspend fun uninstallLocalEmbed(modelId: String, removeRuntime: Boolean = false, peerId: String? = null): LocalEmbedStatus = uninstallLocalEmbedImpl(modelId, removeRuntime, peerId); suspend fun stopLocalEmbedServer(peerId: String? = null): LocalEmbedActionResp = stopLocalEmbedServerImpl(peerId); suspend fun fetchLocalASRStatus(peerId: String? = null): LocalASRStatus = fetchLocalASRStatusImpl(peerId); suspend fun installLocalASR(modelId: String, mirrorUrl: String = "", activate: Boolean = true, peerId: String? = null): LocalASRStatus = installLocalASRImpl(modelId, mirrorUrl, activate, peerId); suspend fun cancelLocalASRInstall(peerId: String? = null): LocalASRActionResp = cancelLocalASRInstallImpl(peerId); suspend fun uninstallLocalASR(modelId: String, removeRuntime: Boolean = false, peerId: String? = null): LocalASRStatus = uninstallLocalASRImpl(modelId, removeRuntime, peerId); suspend fun stopLocalASRServer(peerId: String? = null): LocalASRActionResp = stopLocalASRServerImpl(peerId); suspend fun fetchRoutines(botId: String) : List<RoutineItem> = fetchRoutinesImpl(botId); suspend fun fetchAllRoutines() : List<RoutineItem> = fetchAllRoutinesImpl()
    suspend fun createRoutine(botId: String, body: Map<String, Any?>) = createRoutineImpl(botId, body); suspend fun updateRoutine(botId: String, rid: String, body: Map<String, Any?>) = updateRoutineImpl(botId, rid, body); suspend fun deleteRoutine(botId: String, rid: String) = deleteRoutineImpl(botId, rid); suspend fun runRoutine(botId: String, rid: String) = runRoutineImpl(botId, rid); suspend fun ackRoutineError(botId: String, rid: String, clear: Boolean = false) = ackRoutineErrorImpl(botId, rid, clear); suspend fun ackAllRoutineErrors(botId: String) = ackAllRoutineErrorsImpl(botId); suspend fun fetchRoutineRuns(botId: String, rid: String, limit: Int = 6) : List<RoutineRun> = fetchRoutineRunsImpl(botId, rid, limit); fun upsertBotTask(task: BotTask) = upsertBotTaskImpl(task); suspend fun fetchBotTasks(botId: String, kind: String? = null, status: String? = null, limit: Int = 50): List<BotTask> = fetchBotTasksImpl(botId, kind, status, limit); suspend fun spawnBotTask(botId: String, title: String? = null, prompt: String, kind: String = "worker", deviceId: String = "local", harness: String? = null, model: String? = null, permissionMode: String? = null, workdir: String? = null, delivery: String = "receipt"): BotTask = spawnBotTaskImpl(botId, title, prompt, kind, deviceId, harness, model, permissionMode, workdir, delivery)
    suspend fun fetchTaskEvents(taskId: String, afterSeq: Long = 0L, limit: Int = 200): List<BotTaskEvent> =
        fetchTaskEventsImpl(taskId, afterSeq, limit)
    suspend fun sendToTask(taskId: String, message: String, mediaIds: List<String> = emptyList(), mode: String? = null, clientMsgId: String? = null): BotTask =
        sendToTaskImpl(taskId, message, mediaIds, mode, clientMsgId)
    fun submitTaskMessage(botId: String, taskId: String, text: String, attachments: List<PendingAttachment> = emptyList(), mode: String? = null): String? =
        submitTaskMessageImpl(botId, taskId, text, attachments, mode)
    fun retryFailedTaskMessage(taskId: String, clientMsgId: String) = retryFailedTaskMessageImpl(taskId, clientMsgId)
    fun deleteFailedTaskMessage(taskId: String, clientMsgId: String) = deleteFailedTaskMessageImpl(taskId, clientMsgId)
    fun submitRipplePost(rippleId: String, body: String, onSuccess: (() -> Unit)? = null) = submitRipplePostImpl(rippleId, body, onSuccess)
    fun retryFailedRipplePost(rippleId: String, failedId: String, onSuccess: (() -> Unit)? = null) = retryFailedRipplePostImpl(rippleId, failedId, onSuccess)
    fun deleteFailedRipplePost(rippleId: String, failedId: String) = deleteFailedRipplePostImpl(rippleId, failedId)
    suspend fun deleteTaskQueueItem(taskId: String, itemId: Long): BotTask = deleteTaskQueueItemImpl(taskId, itemId); suspend fun updateTaskQueueItem(taskId: String, itemId: Long, text: String): BotTask = updateTaskQueueItemImpl(taskId, itemId, text); suspend fun steerTaskQueueItem(taskId: String, itemId: Long): BotTask = steerTaskQueueItemImpl(taskId, itemId); suspend fun resumeTaskQueue(taskId: String): BotTask = resumeTaskQueueImpl(taskId); suspend fun updateTask(taskId: String, patch: Map<String, Any?>): BotTask = updateTaskImpl(taskId, patch); suspend fun cancelTask(taskId: String): BotTask = cancelTaskImpl(taskId); suspend fun keepWaitingTask(taskId: String): BotTask = keepWaitingTaskImpl(taskId); suspend fun redispatchTask(taskId: String): BotTask = redispatchTaskImpl(taskId); suspend fun resumeInterruptedTask(taskId: String): BotTask = resumeInterruptedTaskImpl(taskId); suspend fun fetchTaskDiff(taskId: String): TaskDiffResult = fetchTaskDiffImpl(taskId)
    suspend fun rollbackTask(taskId: String, removeWorktree: Boolean = false): TaskRollbackResult =
        rollbackTaskImpl(taskId, removeWorktree)
    suspend fun landTask(taskId: String, removeWorktree: Boolean = false): TaskLandResult =
        landTaskImpl(taskId, removeWorktree)
    fun upsertRipple(ripple: Ripple) = upsertRippleImpl(ripple)
    suspend fun fetchBotRipples(botId: String, status: String? = null, limit: Int = 30): List<Ripple> =
        fetchBotRipplesImpl(botId, status, limit)
    suspend fun fetchRipple(rippleId: String): Ripple = fetchRippleImpl(rippleId); suspend fun updateRipple(rippleId: String, title: String? = null, status: String? = null, cleanupWorktrees: Boolean? = null): Ripple = updateRippleImpl(rippleId, title, status, cleanupWorktrees); suspend fun addRippleMembers(rippleId: String, body: Map<String, Any?>): List<BotTask> = addRippleMembersImpl(rippleId, body)
    suspend fun fetchRipplePosts(rippleId: String, afterSeq: Long = 0L, limit: Int = 300): List<RipplePost> =
        fetchRipplePostsImpl(rippleId, afterSeq, limit)
    suspend fun postRippleBoard(rippleId: String, body: String, authorKind: String = "user", authorAlias: String = "user"): RipplePost = postRippleBoardImpl(rippleId, body, authorKind, authorAlias); suspend fun switchRippleMemberModel(rippleId: String, alias: String, harness: String? = null, model: String? = null, reason: String? = null): BotTask = switchRippleMemberModelImpl(rippleId, alias, harness, model, reason)
    suspend fun landRippleMember(rippleId: String, alias: String, removeWorktree: Boolean = false): TaskLandResult =
        landRippleMemberImpl(rippleId, alias, removeWorktree)
    suspend fun retireRippleMember(rippleId: String, alias: String, force: Boolean = false): BotTask =
        retireRippleMemberImpl(rippleId, alias, force)
    suspend fun loadSettings(fresh: Boolean = false) : SettingsData = loadSettingsImpl(fresh); val resolvedUIMode: ResolvedUIMode get() = resolvedUIModeImpl; val visibleSettingsTabs: Set<String> get() = visibleSettingsTabsImpl; fun setLocalChatDetail(level: String, flags: Map<String, Boolean>? = null) = setLocalChatDetailImpl(level, flags); fun clearLocalChatDetail() = clearLocalChatDetailImpl(); suspend fun saveUIMode(next: UIModeConfig): SettingsData = saveUIModeImpl(next); suspend fun loadModels(harness: String, force: Boolean = false) : List<String> = loadModelsImpl(harness, force); fun resetModelsCache() = resetModelsCacheImpl(); suspend fun saveModelsSettings(changed: Boolean, defaultHarness: String? = null, defaultPermissionMode: String? = null, coordinatorCanApprove: Boolean? = null, defaultModel: String? = null, defaultModelsPatch: Map<String, String>? = null, subagentHarness: String? = null, subagentModel: String? = null, sessionContext: Map<String, Any?>? = null, backgroundModel: Map<String, Any?>? = null, botUpdates: List<BotModelUpdatePatch>) = saveModelsSettingsImpl(changed, defaultHarness, defaultPermissionMode, coordinatorCanApprove, defaultModel, defaultModelsPatch, subagentHarness, subagentModel, sessionContext, backgroundModel, botUpdates); suspend fun setSubagentWorker(harness: String, model: String) = setSubagentWorkerImpl(harness, model); suspend fun testBackgroundModel(body: Map<String, Any?>): BackgroundModelTestResp = testBackgroundModelImpl(body); suspend fun saveSettings(patch: Map<String, Any?>): SettingsData = saveSettingsImpl(patch); suspend fun testVoicePolishModel(override: Map<String, Any?>? = null): BackgroundModelTestResp = testVoicePolishModelImpl(override); suspend fun polishVoiceTranscript(text: String, language: String, hotwords: List<String>): VoicePolishResult = polishVoiceTranscriptImpl(text, language, hotwords); suspend fun testVoiceASR(override: Map<String, Any?>? = null, peerId: String? = null): VoiceASRTestResp = testVoiceASRImpl(override, peerId); suspend fun transcribeVoiceAudio(bytes: ByteArray, filename: String = "dictation.wav", mimeType: String = "audio/wav", language: String = "auto", hotwords: List<String> = emptyList()): VoiceTranscribeResult = transcribeVoiceAudioImpl(bytes, filename, mimeType, language, hotwords); suspend fun setDefaultRunningSendMode(mode: String) = setDefaultRunningSendModeImpl(mode); suspend fun setDefaultTimezone(tz: String, migrateFrom: String? = null, syncPinnedRoutines: String? = null): SettingsData = setDefaultTimezoneImpl(tz, migrateFrom, syncPinnedRoutines); suspend fun setStrictHarnessIsolation(enabled: Boolean) = setStrictHarnessIsolationImpl(enabled); suspend fun setComposerPredictionsEnabled(enabled: Boolean) = setComposerPredictionsEnabledImpl(enabled); fun dismissComposerPrediction(botId: String) = dismissComposerPredictionImpl(botId); fun evaluateComposerPredictionTrigger(owner: Any, botId: String, isChatVisible: Boolean, bot: BotStatus?, draftEmpty: Boolean, attachmentCount: Int, pendingForward: Boolean, running: Boolean, queuedCount: Int, voiceActive: Boolean, latestVisibleMessage: ChatMessage?) = evaluateComposerPredictionTriggerImpl(owner = owner, botId = botId, isChatVisible = isChatVisible, bot = bot, draftEmpty = draftEmpty, attachmentCount = attachmentCount, pendingForward = pendingForward, running = running, queuedCount = queuedCount, voiceActive = voiceActive, latestVisibleMessage = latestVisibleMessage); fun onComposerPredictionChatDisposed(owner: Any, botId: String) = onComposerPredictionChatDisposedImpl(owner = owner, botId = botId); suspend fun setPrimaryBot(botId: String) = setPrimaryBotImpl(botId)
    suspend fun saveSessionContext(autoRotate: Boolean, recentMessages: Int, minRotateTokens: Int, seedMaxChars: Int, fallbackTtlSec: Int, showContextStats: Boolean = false, contextWindowTokens: Int = 0, autoCompactThresholdPct: Int = DEFAULT_AUTO_COMPACT_THRESHOLD_PCT) = saveSessionContextImpl(autoRotate = autoRotate, recentMessages = recentMessages, minRotateTokens = minRotateTokens, seedMaxChars = seedMaxChars, fallbackTtlSec = fallbackTtlSec, showContextStats = showContextStats, contextWindowTokens = contextWindowTokens, autoCompactThresholdPct = autoCompactThresholdPct); suspend fun saveSessionContextPatch(patch: Map<String, Any?>) = saveSessionContextPatchImpl(patch); suspend fun loadContextStats(botId: String? = null, days: Int = 30, limit: Int = 20): ContextStatsSummary = loadContextStatsImpl(botId, days, limit); suspend fun loadContextReceipts(botId: String, limit: Int = 20): ContextReceiptsResponse = loadContextReceiptsImpl(botId, limit); suspend fun loadHostSettings(peerId: String? = null): HostSettingsResponse = loadHostSettingsImpl(peerId); suspend fun patchHostSettings(peerId: String? = null, patch: HostSettingsPatch): HostSettingsResponse = patchHostSettingsImpl(peerId, patch); suspend fun loadCacheWindows(): CacheWindowsResponse = loadCacheWindowsImpl(); suspend fun startCacheProbe(harness: String, model: String, provider: String? = null, botId: String? = null): CacheProbeJob = startCacheProbeImpl(harness, model, provider, botId); suspend fun cancelCacheProbe(profileKey: String): Boolean = cancelCacheProbeImpl(profileKey); suspend fun deleteCacheProfile(profileKey: String): Boolean = deleteCacheProfileImpl(profileKey); suspend fun saveSharedUserMd(content: String) = saveSharedUserMdImpl(content)
    suspend fun loadPeerHarnesses(peerId: String? = null, fresh: Boolean = false): PeerHarnessesResponse =
        loadPeerHarnessesImpl(peerId, fresh)
    suspend fun startHarnessInstall(harness: String, peerId: String? = null): SetupTaskStatus =
        startHarnessInstallImpl(harness, peerId)
    suspend fun getHarnessInstallStatus(harness: String, peerId: String? = null): SetupTaskStatus =
        getHarnessInstallStatusImpl(harness, peerId)
    suspend fun startHarnessInstallAll(harness: String): BatchHarnessInstallStatus = startHarnessInstallAllImpl(harness); suspend fun getHarnessInstallAllStatus(harness: String): BatchHarnessInstallStatus = getHarnessInstallAllStatusImpl(harness)
    suspend fun startHarnessLogin(harness: String, peerId: String? = null): SetupTaskStatus =
        startHarnessLoginImpl(harness, peerId)
    suspend fun getHarnessLoginStatus(harness: String, peerId: String? = null): SetupTaskStatus =
        getHarnessLoginStatusImpl(harness, peerId)
    suspend fun setDesktopWorker(harness: String, model: String) = setDesktopWorkerImpl(harness, model); suspend fun updateDesktopSharing(allowPeerView: Boolean? = null, allowPeerControl: Boolean? = null): SettingsData = updateDesktopSharingImpl(allowPeerView, allowPeerControl)
    suspend fun updateLocalNodePriority(priorityTier: String, priorityWeight: Int? = null): SettingsData =
        updateLocalNodePriorityImpl(priorityTier, priorityWeight)
    suspend fun refreshNodes() = refreshNodesImpl()
    suspend fun updateNodePriority(nodeId: String, priorityTier: String, priorityWeight: Int? = null): NodeInfo? =
        updateNodePriorityImpl(nodeId, priorityTier, priorityWeight)
    suspend fun fetchNodeWorkspaces(peerId: String? = null): NodeWorkspacesResponse =
        fetchNodeWorkspacesImpl(peerId = peerId)
    suspend fun addNodeWorkspace(path: String, name: String? = null, peerId: String? = null): AddNodeWorkspaceResponse =
        addNodeWorkspaceImpl(path = path, name = name, peerId = peerId)
    suspend fun removeNodeWorkspace(id: String, peerId: String? = null): RemoveNodeWorkspaceResponse =
        removeNodeWorkspaceImpl(id = id, peerId = peerId)
    suspend fun updateNodeWorkspacePolicy(restrictWorkspaces: Boolean, peerId: String? = null): NodeWorkspacesResponse =
        updateNodeWorkspacePolicyImpl(restrictWorkspaces = restrictWorkspaces, peerId = peerId)
    suspend fun refreshMeshStatus(): MeshStatus? = refreshMeshStatusImpl(); suspend fun refreshProjects(): List<ProjectView> = refreshProjectsImpl(); suspend fun refreshProject(id: String): ProjectView = refreshProjectImpl(id); suspend fun createProject(req: CreateProjectRequest): ProjectView = createProjectImpl(req); suspend fun updateProject(id: String, req: UpdateProjectRequest): ProjectView = updateProjectImpl(id, req); suspend fun deleteProject(id: String, deleteMirror: Boolean = false) = deleteProjectImpl(id, deleteMirror); suspend fun attachProject(id: String, req: AttachProjectRequest): ProjectAttachResult = attachProjectImpl(id, req); suspend fun checkoutProject(id: String, req: CheckoutProjectRequest): ProjectCheckoutResult = checkoutProjectImpl(id, req); suspend fun syncProject(id: String, req: SyncProjectRequest = SyncProjectRequest()): ProjectSyncResult = syncProjectImpl(id, req); suspend fun syncAllProjects(): Pair<Int, Int> = syncAllProjectsImpl(); suspend fun fetchProjectStatus(id: String): ProjectStatus = fetchProjectStatusImpl(id); suspend fun fetchProjectLog(id: String, ref: String, limit: Int = 20): ProjectLogResp = fetchProjectLogImpl(id, ref, limit); suspend fun fetchProjectDiff(id: String, fromRef: String, toRef: String, maxBytes: Int? = null): ProjectDiffResult = fetchProjectDiffImpl(id, fromRef, toRef, maxBytes)
    fun projectErrorText(error: Throwable, fallbackKey: String = "projectErrGeneric"): String =
        projectErrorTextImpl(error, fallbackKey)
    suspend fun refreshVault(quiet: Boolean = false) = refreshVaultImpl(quiet); suspend fun fetchVaultStatus(peerId: String? = null): VaultStatus = fetchVaultStatusImpl(peerId); suspend fun updateVaultConfig(externalAgentEnabled: Boolean? = null, sshAgentSockEnabled: Boolean? = null, peerId: String? = null, ownerAuthHeaders: Map<String, String> = emptyMap()): VaultStatus = updateVaultConfigImpl(externalAgentEnabled, sshAgentSockEnabled, peerId, ownerAuthHeaders); suspend fun installVaultExternalAgent(peerId: String? = null): VaultInstallAgentResult = installVaultExternalAgentImpl(peerId); suspend fun createVaultItem(input: VaultUpsertInput): VaultItemSummary = createVaultItemImpl(input); suspend fun createVaultItemWithDedup(input: VaultUpsertInput): VaultItemUpsertResp = createVaultItemWithDedupImpl(input); suspend fun updateVaultItem(id: String, input: VaultUpsertInput): VaultItemSummary = updateVaultItemImpl(id, input); suspend fun deleteVaultItem(id: String) = deleteVaultItemImpl(id); suspend fun revealVaultItem(id: String): VaultRevealedItem = revealVaultItemImpl(id); suspend fun fetchVaultOTP(itemId: String, advanceCounter: Boolean = false): VaultOTPResult = fetchVaultOTPImpl(itemId, advanceCounter); suspend fun importVaultItems(req: VaultImportRequest): VaultImportResult = importVaultItemsImpl(req); suspend fun fetchVaultImportBrowsers(peerId: String? = null): VaultLocalBrowsersStatus = fetchVaultImportBrowsersImpl(peerId); suspend fun importVaultFromBrowser(req: VaultBrowserImportRequest, peerId: String? = null, ownerAuthHeaders: Map<String, String> = emptyMap()): VaultBrowserImportResult = importVaultFromBrowserImpl(req, peerId, ownerAuthHeaders); suspend fun exportVaultItems(req: VaultExportRequest, ownerAuthHeaders: Map<String, String> = emptyMap()): VaultExportResult = exportVaultItemsImpl(req, ownerAuthHeaders); suspend fun scanVaultDuplicates(req: VaultDedupScanRequest = VaultDedupScanRequest()): VaultDedupScanResponse = scanVaultDuplicatesImpl(req); suspend fun previewVaultMerge(req: VaultDedupPreviewRequest): VaultDedupPreviewResponse = previewVaultMergeImpl(req); suspend fun mergeVaultItems(req: VaultDedupMergeRequest): VaultDedupMergeResponse = mergeVaultItemsImpl(req); suspend fun ignoreVaultDuplicateGroup(itemIds: List<String>, matchKeyDigest: String? = null): VaultDedupIgnoreResp = ignoreVaultDuplicateGroupImpl(itemIds, matchKeyDigest); suspend fun unignoreVaultDuplicatePair(itemIdA: String, itemIdB: String): VaultDedupUnignoreResp = unignoreVaultDuplicatePairImpl(itemIdA, itemIdB); suspend fun checkVaultDuplicate(input: VaultUpsertInput, revealDiff: Boolean = false): VaultPreWriteCheckResult = checkVaultDuplicateImpl(input, revealDiff); suspend fun listVaultConflicts(reveal: Boolean = false): List<VaultSyncConflict> = listVaultConflictsImpl(reveal); suspend fun resolveVaultConflict(id: String, req: VaultResolveConflictRequest): VaultResolveConflictResp = resolveVaultConflictImpl(id, req); suspend fun fetchTailcat(peerId: String? = null): TailcatStatus = fetchTailcatImpl(peerId); suspend fun refreshTailcat(peerId: String? = null) = refreshTailcatImpl(peerId); suspend fun revealTailcatToken(peerId: String? = null) : String = revealTailcatTokenImpl(peerId); suspend fun setTailcat(body: Map<String, Any?>, peerId: String? = null) : TailcatStatus = setTailcatImpl(body, peerId); suspend fun fetchTailcatQR(peerId: String? = null): ByteArray = fetchTailcatQRImpl(peerId); suspend fun fetchHostTailscale(peerId: String? = null): HostTailscaleStatus = fetchHostTailscaleImpl(peerId); suspend fun refreshHostTailscale(peerId: String? = null) = refreshHostTailscaleImpl(peerId); suspend fun setHostTailscale(body: Map<String, Any?>, peerId: String? = null): HostTailscaleStatus = setHostTailscaleImpl(body, peerId); suspend fun fetchHostTailscaleQR(peerId: String? = null): ByteArray = fetchHostTailscaleQRImpl(peerId)
    suspend fun refreshMobileTailscale(includePeers: Boolean = true) = refreshMobileTailscaleImpl(includePeers); suspend fun bindTailscale(authKey: String = "", controlUrl: String = "") = bindTailscaleImpl(authKey, controlUrl); suspend fun logoutTailscale() = logoutTailscaleImpl(); suspend fun refreshDesktopTargets() : List<DesktopTarget> = refreshDesktopTargetsImpl()
    suspend fun refreshTerminalTargets(): List<TerminalTarget> { val items = api.listTerminalTargets(); terminalTargets = items; return items }
    suspend fun fetchDesktopDirectory(): TargetsResp = fetchDesktopDirectoryImpl(); suspend fun wakeDesktopTarget(target: String) = wakeDesktopTargetImpl(target); suspend fun reportViewerFocus(clientId: String, botId: String? = null, mode: String = "single", target: String? = null, targets: List<String>? = null, name: String? = null, clear: Boolean = false) = reportViewerFocusImpl(clientId, botId, mode, target, targets, name, clear); fun makeDesktopGridWsUrl(): String? = makeDesktopGridWsUrlImpl(); suspend fun fetchClusterStatus(): ClusterStatus = fetchClusterStatusImpl(); suspend fun refreshClusterStatus(): ClusterStatus = fetchClusterStatusImpl(); suspend fun previewClusterJoin(req: ClusterJoinPreviewRequest): ClusterJoinPreviewResponse = previewClusterJoinImpl(req); suspend fun joinCluster(req: ClusterJoinRequest): ClusterJoinResponse = joinClusterImpl(req); suspend fun reorderClusterHosts(hostIds: List<String>) = reorderClusterHostsImpl(hostIds); suspend fun reorderMeshDevices(deviceOrder: List<String>, onDemandDevices: List<String>? = null): MeshDeviceScheduleResp = reorderMeshDevicesImpl(deviceOrder, onDemandDevices); suspend fun setPeerScheduleMode(peerId: String, scheduleMode: String): MeshDeviceScheduleResp = setPeerScheduleModeImpl(peerId, scheduleMode); suspend fun updatePeerGates(peer: MeshPeerItem, patch: PeerGatesPatch) = updatePeerGatesImpl(peer, patch); suspend fun removeClusterHost(hostId: String, confirmLocalAuth: Boolean = true, ownerAuthHeaders: Map<String, String> = emptyMap()) = removeClusterHostImpl(hostId, confirmLocalAuth, ownerAuthHeaders); suspend fun syncClusterNow() = syncClusterNowImpl()
    suspend fun fetchSyncConflicts(diff: Boolean = true): List<SyncConflictDetail> = fetchSyncConflictsImpl(diff); suspend fun refreshSyncConflicts(diff: Boolean = true): List<SyncConflictDetail> = fetchSyncConflictsImpl(diff); suspend fun resolveSyncConflict(id: String, action: String) = resolveSyncConflictImpl(id, action); suspend fun setActiveDesktopTarget(target: String) = setActiveDesktopTargetImpl(target); suspend fun fetchDesktopState(target: String) : DesktopState = fetchDesktopStateImpl(target); suspend fun fetchDesktopPermissions(target: String) : DesktopPermissionsResp = fetchDesktopPermissionsImpl(target); suspend fun requestDesktopPermission(target: String, permission: String, openSettings: Boolean = false, reset: Boolean = false) : DesktopPermissionRequestResp = requestDesktopPermissionImpl(target, permission, openSettings, reset); suspend fun fetchDesktopFrame(target: String, maxDim: Int = 1280, quality: Int = 72) : DesktopFrame = fetchDesktopFrameImpl(target, maxDim, quality); fun isCellularNetwork(): Boolean = isCellularNetworkImpl(); fun makeDesktopWsUrl(target: String, preset: String? = null, codec: String = "hevc") : String? = makeDesktopWsUrlImpl(target, preset, codec); fun makeDesktopV2VideoWsUrl(target: String, codec: String = "auto", preset: String? = null, maxWidth: Int = 0, maxHeight: Int = 0, cellular: Boolean = false, fps: Int = 0) : String? = makeDesktopV2VideoWsUrlImpl(target, codec, preset, maxWidth, maxHeight, cellular, fps)
    fun makeDesktopV2ControlWsUrl(target: String, clientId: String? = null) : String? =
        makeDesktopV2ControlWsUrlImpl(target, clientId)
    suspend fun sendDesktopInput(body: Map<String, Any?>) = sendDesktopInputImpl(body); suspend fun resolveTakeover(id: String) = resolveTakeoverImpl(id); suspend fun cancelTakeover(id: String) = cancelTakeoverImpl(id); suspend fun replyQuestion(id: String, answers: Map<String, Any?>, cancelled: Boolean) = replyQuestionImpl(id, answers, cancelled); suspend fun respondSecret(id: String, action: String, value: String? = null, values: Map<String, String>? = null, provider: String? = null, itemId: String? = null, saveToVault: Boolean? = null, vaultConflictAction: String? = null, vaultConflictTargetId: String? = null) = respondSecretImpl(id, action, value, values, provider, itemId, saveToVault, vaultConflictAction, vaultConflictTargetId); fun harnessInfo(id: String?) : HarnessInfo? = harnessInfoImpl(id); fun supportsNativeSandbox(harnessId: String?): Boolean = supportsNativeSandboxImpl(harnessId); fun supportedPermissionModes(harnessId: String?) : List<String> = supportedPermissionModesImpl(harnessId); fun clampPermissionMode(raw: String?, harnessId: String?) : String = clampPermissionModeImpl(raw, harnessId); fun resolveExplicitBotPermissionMode(bot: BotStatus?) : String = resolveExplicitBotPermissionModeImpl(bot); fun resolveGlobalPermissionMode(harnessId: String? = null, fallbackMode: String? = null) : String = resolveGlobalPermissionModeImpl(harnessId, fallbackMode); fun clampBotPermissionModeSelection(raw: String?, harnessId: String?) : String = clampBotPermissionModeSelectionImpl(raw, harnessId); fun resolveEffectiveBotPermissionMode(bot: BotStatus?, harnessId: String? = resolveEffectiveBotHarness(bot, settings)) : String = resolveEffectiveBotPermissionModeImpl(bot, harnessId); fun permissionModeLabel(raw: String?) : String? = permissionModeLabelImpl(raw); suspend fun replyApproval(id: String, decision: String, optionId: String? = null, reason: String? = null) = replyApprovalImpl(id, decision, optionId, reason); suspend fun respondCard(cardId: String, actionId: String, selectedOption: String? = null, values: Map<String, Any?>? = null, itemId: String? = null) = respondCardImpl(cardId, actionId, selectedOption, values, itemId); suspend fun selectNextStep(botId: String, messageId: String, optionId: String): Boolean = selectNextStepImpl(botId, messageId, optionId)
    fun wakeupKey(targetKind: String, targetId: String): String = "$targetKind:$targetId"
    fun pendingWakeupsFor(targetKind: String, targetId: String, fallback: List<DeferredWakeup>? = null): List<DeferredWakeup> {
        val key = wakeupKey(targetKind, targetId)
        val raw = wakeups[key] ?: fallback ?: if (targetKind == "bot") botById(targetId)?.pendingWakeups.orEmpty() else emptyList()
        return filterPendingWakeups(raw)
    }
    fun pendingWakeupCountFor(targetKind: String, targetId: String, fallback: List<DeferredWakeup>? = null): Int {
        val key = wakeupKey(targetKind, targetId)
        val raw = wakeups[key] ?: fallback ?: if (targetKind == "bot") botById(targetId)?.pendingWakeups.orEmpty() else emptyList()
        if (raw.isEmpty()) return 0
        var count = 0
        for (item in raw) {
            if (item.status.isBlank() || item.status == "pending") count++
        }
        return count
    }
    internal fun applyWakeupsUpdate(targetKind: String, targetId: String, list: List<DeferredWakeup>) {
        if (targetKind.isBlank() || targetId.isBlank()) return
        val pending = filterPendingWakeups(list)
        val wk = wakeupKey(targetKind, targetId)
        if (wakeups[wk] != pending) wakeups[wk] = pending
        if (targetKind == "bot") {
            val bot = botById(targetId)
            if (bot != null && bot.pendingWakeups != pending) {
                upsertBot(bot.copy(pendingWakeups = pending))
            }
        }
    }
    suspend fun loadWakeups(targetKind: String, targetId: String, status: String = "pending"): List<DeferredWakeup> = loadWakeupsImpl(targetKind, targetId, status)
    suspend fun createWakeup(targetKind: String, targetId: String, waitTargets: List<WakeupWaitTarget> = emptyList(), waitMode: String = "all", fireAt: String? = null, timeoutAt: String? = null, prompt: String, passSummary: Boolean = true): DeferredWakeup = createWakeupImpl(targetKind, targetId, waitTargets, waitMode, fireAt, timeoutAt, prompt, passSummary)
    suspend fun fireWakeupNow(id: String, targetKind: String? = null, targetId: String? = null): DeferredWakeup = fireWakeupNowImpl(id, targetKind, targetId)
    suspend fun cancelWakeup(id: String, targetKind: String? = null, targetId: String? = null) = cancelWakeupImpl(id, targetKind, targetId)
    suspend fun listWorkspaceFiles(botId: String, path: String = "", showHidden: Boolean = false): WorkspaceListResult = listWorkspaceFilesImpl(botId, path, showHidden); suspend fun readWorkspaceFile(botId: String, path: String, maxBytes: Int? = null): WorkspaceFileContent = readWorkspaceFileImpl(botId, path, maxBytes); suspend fun readMediaPreview(mediaUrl: String, name: String? = null, full: Boolean = false): WorkspaceFileContent = readMediaPreviewImpl(mediaUrl, name, full); suspend fun fetchPinnedArtifacts(botId: String): List<PinnedArtifact> = fetchPinnedArtifactsImpl(botId); suspend fun pinArtifact(botId: String, path: String? = null, mediaId: String? = null, filename: String? = null, title: String? = null): PinnedArtifact = pinArtifactImpl(botId, path, mediaId, filename, title); suspend fun unpinArtifact(botId: String, path: String) = unpinArtifactImpl(botId, path); fun isArtifactPinned(botId: String, path: String): Boolean = pinnedArtifacts[botId]?.any { it.path == path } == true; suspend fun workspaceFileImageURL(botId: String, path: String) : String = workspaceFileImageURLImpl(botId, path); suspend fun workspaceFileRawURL(botId: String, path: String, download: Boolean = false): String = workspaceFileRawURLImpl(botId, path, download); suspend fun downloadWorkspaceFileToTemp(botId: String, path: String, fileName: String) : java.io.File = downloadWorkspaceFileToTempImpl(botId, path, fileName); fun insertIntoChat(text: String, botId: String? = null) = insertIntoChatImpl(text, botId); fun consumePendingChatInsert(seq: Int) = consumePendingChatInsertImpl(seq); fun consumePendingStageOpen() = consumePendingStageOpenImpl(); suspend fun fetchUpdateStatus(peerId: String? = null): UpdateStatus = fetchUpdateStatusImpl(peerId); suspend fun refreshUpdateStatus(peerId: String? = null) = refreshUpdateStatusImpl(peerId); suspend fun checkForUpdates(peerId: String? = null): UpdateStatus? = checkForUpdatesImpl(peerId); suspend fun applyUpdate(fromPeer: String? = null, mode: String? = null, peerId: String? = null): UpdateStatus? = applyUpdateImpl(fromPeer, mode, peerId); suspend fun restartUpdateNow(peerId: String? = null): UpdateStatus? = restartUpdateNowImpl(peerId); suspend fun cancelUpdate(peerId: String? = null): UpdateStatus? = cancelUpdateImpl(peerId); suspend fun saveUpdateConfig(autoCheck: Boolean? = null, autoApply: Boolean? = null, autoFollowPeers: Boolean? = null, interval: String? = null, channel: String? = null, proxy: String? = null, peerId: String? = null): UpdateStatus? = saveUpdateConfigImpl(autoCheck, autoApply, autoFollowPeers, interval, channel, proxy, peerId)
    fun downloadClientApkUpdate(context: android.content.Context, version: String = latestClientUpdateVersion, httpsFallbackUrl: String? = null, expectedSha256: String? = null) = downloadClientApkUpdateImpl(context, version, httpsFallbackUrl, expectedSha256)
    fun maybeAutoDownloadClientApkUpdate(context: android.content.Context) = maybeAutoDownloadClientApkUpdateImpl(context)
    fun refreshClientApkInstallPermission(context: android.content.Context) = refreshClientApkInstallPermissionImpl(context)
}
