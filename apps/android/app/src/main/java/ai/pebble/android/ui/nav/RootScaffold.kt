package ai.pebble.android.ui.nav

import androidx.activity.compose.BackHandler
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.core.tween
import androidx.compose.animation.expandHorizontally
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.shrinkHorizontally
import androidx.compose.animation.slideInHorizontally
import androidx.compose.animation.slideOutHorizontally
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import ai.pebble.android.data.StageRef
import ai.pebble.android.data.StageTab
import ai.pebble.android.ui.desktop.BotStageState
import ai.pebble.android.ui.desktop.DesktopStreamHub
import ai.pebble.android.ui.desktop.StageStateOps
import androidx.compose.ui.Alignment
import androidx.compose.ui.ExperimentalComposeUiApi
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.ui.input.pointer.PointerEventPass
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.hideFromAccessibility
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.testTagsAsResourceId
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import ai.pebble.android.data.BotStatus
import ai.pebble.android.data.TakeoverRequest
import ai.pebble.android.data.BotTask
import ai.pebble.android.data.ConnState
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.approveLANJoinRequest
import ai.pebble.android.data.rejectLANJoinRequest
import ai.pebble.android.data.Ripple
import ai.pebble.android.data.StageKind
import ai.pebble.android.data.StageOpenEvent
import ai.pebble.android.data.normalizeAddress
import ai.pebble.android.data.shouldShowConnectionGate
import ai.pebble.android.data.stripLinkFragment
import ai.pebble.android.ui.bots.BotDetailScreen
import ai.pebble.android.ui.bots.BotInfoSheet
import ai.pebble.android.ui.bots.BotListScreen
import ai.pebble.android.ui.bots.CreateBotSheet
import ai.pebble.android.ui.chat.ChatScreen
import ai.pebble.android.ui.connect.ConnectScreen
import ai.pebble.android.ui.desktop.DesktopScreen
import ai.pebble.android.ui.settings.ContextSubTab
import ai.pebble.android.ui.settings.MemorySubTab
import ai.pebble.android.ui.settings.VaultSubTab
import ai.pebble.android.ui.settings.SettingsDetailScreen
import ai.pebble.android.ui.settings.SettingsSidebar
import ai.pebble.android.ui.settings.SettingsTab
import ai.pebble.android.ui.theme.LocalIsLifecycleStarted
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleFont
import androidx.compose.ui.res.painterResource
import ai.pebble.android.ui.theme.PebbleIcons
import kotlinx.coroutines.launch

sealed interface SheetRoute {
    data class Connect(val scan: Boolean = false) : SheetRoute
    data object CreateBot : SheetRoute
    data class BotInfo(val botId: String) : SheetRoute
}

data class DesktopPresentation(
    val target: String,
    val botId: String? = null,
    val standalone: Boolean = false,
    val gridMode: Boolean = false,
)

data class ChatScrollRequest(
    val botId: String,
    val position: String,
    val seq: Int,
)

data class DeepLinkAppearance(
    val theme: String? = null,
    val lang: String? = null,
)

class PebbleRouter {
    var selectedBotId by mutableStateOf<String?>(null)
    var pendingBotId by mutableStateOf<String?>(null)
    var pendingChatScroll by mutableStateOf<ChatScrollRequest?>(null)
    private var chatScrollSeq = 0
    var sheet by mutableStateOf<SheetRoute?>(null)
    var detailOpen by mutableStateOf(false)
    var desktop by mutableStateOf<DesktopPresentation?>(null)
    var botStages by mutableStateOf<Map<String, BotStageState>>(emptyMap())
    var translate: (String) -> String = { it }
    var inSettings by mutableStateOf(false)
    var settingsTab by mutableStateOf<SettingsTab?>(null)
    var contextSubTab by mutableStateOf(ContextSubTab.POLICY)
    var memorySubTab by mutableStateOf(MemorySubTab.CONTENT)
    var vaultSubTab by mutableStateOf(VaultSubTab.CREDENTIALS)
    var settingsDirty by mutableStateOf(false)
    var settingsSaving by mutableStateOf(false)
    var requestLeaveSettings by mutableStateOf(false)
    var pendingSettingsTab by mutableStateOf<SettingsTab?>(null)
    var pendingBackToSidebar by mutableStateOf(false)
    private var settingsHandlerOwner: SettingsTab? = null
    var settingsSaveAction: (suspend () -> Boolean)? = null
    var settingsDiscardAction: (() -> Unit)? = null
    var isCompact: Boolean = false
    var pendingDeepLink by mutableStateOf<DeepLinkAction?>(null)
    var pendingDeepLinkAppearance by mutableStateOf<DeepLinkAppearance?>(null)
    var pendingConnect by mutableStateOf<DeepLinkAction.Connect?>(null)
    var pendingConnectAppearance by mutableStateOf<DeepLinkAppearance?>(null)
    var pendingInterrupt by mutableStateOf<DeepLinkAction.Interrupt?>(null)
    var pendingInterruptAppearance by mutableStateOf<DeepLinkAppearance?>(null)
    val desktopStream = DesktopStreamHub()

    fun queuePendingDeepLink(action: DeepLinkAction, theme: String? = null, lang: String? = null) {
        pendingDeepLink = action
        pendingDeepLinkAppearance = if (theme != null || lang != null) DeepLinkAppearance(theme, lang) else null
    }

    fun clearPendingDeepLink() {
        pendingDeepLink = null
        pendingDeepLinkAppearance = null
    }

    fun requestConnectConfirmation(action: DeepLinkAction.Connect, theme: String? = null, lang: String? = null) {
        if (!DeepLinkRoute.isAllowedConnectLink(action.link)) return
        clearPendingDeepLink()
        pendingConnect = action
        pendingConnectAppearance = if (theme != null || lang != null) DeepLinkAppearance(theme, lang) else null
    }

    fun dismissPendingConnect() {
        pendingConnect = null
        pendingConnectAppearance = null
    }

    fun confirmPendingConnectWithAppearance(): Pair<DeepLinkAction.Connect, DeepLinkAppearance?>? {
        val action = pendingConnect ?: return null
        val appearance = pendingConnectAppearance
        pendingConnect = null
        pendingConnectAppearance = null
        action.botId?.let { queueOpenBot(it) }
        return action to appearance
    }

    fun confirmPendingConnect(): DeepLinkAction.Connect? =
        confirmPendingConnectWithAppearance()?.first

    fun requestInterruptConfirmation(action: DeepLinkAction.Interrupt, theme: String? = null, lang: String? = null) {
        pendingInterrupt = action
        pendingInterruptAppearance = if (theme != null || lang != null) DeepLinkAppearance(theme, lang) else null
    }

    fun dismissPendingInterrupt() {
        pendingInterrupt = null
        pendingInterruptAppearance = null
    }

    fun confirmPendingInterruptWithAppearance(): Pair<DeepLinkAction.Interrupt, DeepLinkAppearance?>? {
        val action = pendingInterrupt ?: return null
        val appearance = pendingInterruptAppearance
        pendingInterrupt = null
        pendingInterruptAppearance = null
        return action to appearance
    }

    fun confirmPendingInterrupt(): DeepLinkAction.Interrupt? =
        confirmPendingInterruptWithAppearance()?.first

    fun queueOpenBot(id: String) {
        val trimmed = id.trim()
        if (trimmed.isNotEmpty()) {
            pendingBotId = trimmed
        }
    }

    fun consumePendingBotIfAvailable(bots: List<BotStatus>) {
        val target = pendingBotId?.trim().orEmpty()
        if (target.isEmpty()) return
        if (bots.none { it.id == target }) return
        pendingBotId = null
        openBot(target)
    }

    fun requestChatScroll(botId: String, position: String) {
        val bid = botId.trim()
        val pos = position.trim()
        if (bid.isEmpty() || (pos != "top" && pos != "bottom")) return
        chatScrollSeq += 1
        pendingChatScroll = ChatScrollRequest(botId = bid, position = pos, seq = chatScrollSeq)
    }

    fun openBot(id: String) {
        if (pendingBotId == id) pendingBotId = null
        if (pendingChatScroll?.botId != id) pendingChatScroll = null
        if (sheet is SheetRoute.BotInfo) sheet = null
        leaveSettings()
        selectedBotId = id
        if (desktop != null) {
            if (desktop?.botId != id) {
                desktop = desktop?.copy(botId = id)
            }
            clearUnreadLatestStage(id)
        }
    }

    fun closeBot() {
        detailOpen = false
        selectedBotId = null
        pendingChatScroll = null
    }

    fun openSettings(compact: Boolean) {
        detailOpen = false
        inSettings = true
        settingsTab = if (compact) null else SettingsTab.GENERAL
    }

    fun openSettingsTab(tab: SettingsTab) {
        detailOpen = false
        inSettings = true
        settingsTab = tab
    }

    fun requestSelectSettingsTab(target: SettingsTab) {
        if (target == settingsTab || settingsSaving) return
        if (settingsDirty) {
            pendingSettingsTab = target
        } else {
            settingsTab = target
        }
    }

    fun requestLeaveSettings(toSidebarOnly: Boolean = false) {
        if (settingsSaving) return
        if (settingsDirty) {
            pendingBackToSidebar = toSidebarOnly
            requestLeaveSettings = true
        } else if (toSidebarOnly) {
            leaveSettingsTab()
        } else {
            leaveSettings()
        }
    }

    fun registerSettingsHandlers(
        tab: SettingsTab,
        dirty: Boolean,
        save: suspend () -> Boolean,
        discard: () -> Unit,
    ) {
        settingsHandlerOwner = tab
        settingsDirty = dirty
        settingsSaveAction = save
        settingsDiscardAction = discard
    }

    fun updateSettingsDirty(tab: SettingsTab, dirty: Boolean) {
        if (settingsHandlerOwner != null && settingsHandlerOwner != tab) return
        settingsHandlerOwner = tab
        settingsDirty = dirty
    }

    fun clearSettingsHandlers(tab: SettingsTab) {
        if (settingsHandlerOwner != tab) return
        clearSettingsDirty()
    }

    fun clearSettingsDirty() {
        settingsDirty = false
        settingsSaving = false
        requestLeaveSettings = false
        pendingSettingsTab = null
        pendingBackToSidebar = false
        settingsHandlerOwner = null
        settingsSaveAction = null
        settingsDiscardAction = null
    }

    fun leaveSettingsTab() {
        settingsTab = null
        clearSettingsDirty()
    }

    fun requestSettingsBack(compact: Boolean) {
        requestLeaveSettings(toSidebarOnly = compact && settingsTab != null)
    }

    fun leaveSettings() {
        inSettings = false
        clearSettingsDirty()
    }

    fun hasUnreadLatestStage(botId: String): Boolean =
        !botStages[botId]?.unreadLatestStageId.isNullOrEmpty()

    fun clearUnreadLatestStage(botId: String) {
        val cur = botStages[botId] ?: return
        if (cur.unreadLatestStageId.isNullOrEmpty()) return
        botStages = botStages + (botId to cur.copy(unreadLatestStageId = null))
    }

    fun selectStageTab(botId: String, tabId: String) {
        val st = StageStateOps.ensureNonEmpty(botStages[botId] ?: BotStageState(), newTabTitle = translate("stageNewTab"))
        botStages = botStages + (botId to st.copy(activeTabId = tabId, unreadLatestStageId = null))
    }

    fun closeStageTab(botId: String, tabId: String) {
        val cur = botStages[botId] ?: BotStageState()
        botStages = botStages + (botId to StageStateOps.close(cur, tabId = tabId, newTabTitle = translate("stageNewTab")))
    }

    fun openNewStageTab(botId: String) {
        val cur = botStages[botId] ?: BotStageState()
        val tab = StageStateOps.newTab(title = translate("stageNewTab"))
        botStages = botStages + (botId to StageStateOps.upsert(cur, tab, activate = true))
    }

    fun replaceNewOrOpenStageTab(botId: String, tab: StageTab) {
        val cur = botStages[botId] ?: BotStageState()
        val next = StageStateOps.replaceNewOrOpen(cur, tab).copy(unreadLatestStageId = null)
        botStages = botStages + (botId to next)
    }

    fun replaceStageTab(botId: String, oldTabId: String, tab: StageTab) {
        val cur = botStages[botId] ?: BotStageState()
        val next = StageStateOps.replaceTab(cur, oldTabId, tab).copy(unreadLatestStageId = null)
        botStages = botStages + (botId to next)
    }

    fun stripFileTabs() {
        val updated = mutableMapOf<String, BotStageState>()
        botStages.forEach { (bid, st) ->
            val filtered = st.tabs.filter { it.kind != StageKind.FILES && it.kind != StageKind.FILE }
            if (filtered.size != st.tabs.size) {
                updated[bid] = StageStateOps.ensureNonEmpty(st.copy(tabs = filtered), newTabTitle = translate("stageNewTab"))
            } else {
                updated[bid] = st
            }
        }
        botStages = updated
    }

    fun openStage(botId: String?, tab: StageTab, replaceNew: Boolean = false) {
        val bid = (botId ?: selectedBotId.orEmpty()).trim()
        sheet = null
        leaveSettings()
        detailOpen = false
        val stageKey = bid.ifEmpty { "__global__" }
        if (stageKey != "__global__") {
            val cur = botStages[stageKey] ?: BotStageState()
            val next = (if (replaceNew) StageStateOps.replaceNewOrOpen(cur, tab) else StageStateOps.upsert(cur, tab, activate = true))
                .copy(unreadLatestStageId = null)
            botStages = botStages + (stageKey to next)
            if (selectedBotId != stageKey) {
                selectedBotId = stageKey
            }
        } else {
            val cur = botStages[stageKey] ?: BotStageState()
            val next = if (replaceNew) StageStateOps.replaceNewOrOpen(cur, tab) else StageStateOps.upsert(cur, tab, activate = true)
            botStages = botStages + (stageKey to next)
        }
        val target = if (tab.kind == StageKind.DESKTOP) (tab.target?.ifBlank { "local" } ?: "local") else "local"
        val presBotId = stageKey.takeIf { it != "__global__" }
        if (desktop == null || desktop?.botId != presBotId || tab.kind == StageKind.DESKTOP) {
            desktop = DesktopPresentation(target = target, botId = presBotId)
        }
    }

    fun openStageRef(botId: String?, ref: StageRef) {
        val tab = StageStateOps.tabFromRef(
            ref = ref,
            botId = botId,
            filesTitle = translate("stageFilesTab"),
            desktopTitle = translate("stageDesktopTab"),
            newTabTitle = translate("stageNewTab"),
        )
        openStage(botId = botId, tab = tab, replaceNew = false)
    }

    fun openLatestStage(botId: String, latestStage: StageRef?) {
        if (latestStage != null) {
            openStageRef(botId = botId, ref = latestStage)
            return
        }
        val existing = botStages[botId]
        if (existing != null && existing.tabs.isNotEmpty()) {
            botStages = botStages + (botId to existing.copy(unreadLatestStageId = null))
            sheet = null
            leaveSettings()
            detailOpen = false
            if (selectedBotId != botId) {
                selectedBotId = botId
            }
            if (desktop == null || desktop?.botId != botId) {
                desktop = DesktopPresentation(target = existing.activeTab?.target ?: "local", botId = botId)
            }
            return
        }
        openStage(botId = botId, tab = StageStateOps.newTab(title = translate("stageNewTab")), replaceNew = false)
    }

    fun openDesktop(target: String = "local", botId: String? = null) {
        val resolved = target.trim().ifEmpty { "local" }
        val tab = StageStateOps.desktopTab(target = resolved, title = translate("stageDesktopTab"))
        openStage(botId = botId ?: selectedBotId, tab = tab, replaceNew = false)
    }

    fun openStandaloneDesktop(target: String = "local") {
        val resolved = target.trim().ifEmpty { "local" }
        sheet = null
        leaveSettings()
        detailOpen = false
        desktop = DesktopPresentation(target = resolved, botId = null, standalone = true, gridMode = false)
    }

    fun openStandaloneDesktopGrid() {
        sheet = null
        leaveSettings()
        detailOpen = false
        desktop = DesktopPresentation(target = "local", botId = null, standalone = true, gridMode = true)
    }

    fun openQuickDesktop(store: PebbleStore) {
        val dest = resolveQuickDesktopDestination(
            takeovers = store.takeovers,
            targets = store.desktopTargets,
            activeDesktopTarget = store.activeDesktopTarget.target,
        )
        if (dest.gridMode) {
            openStandaloneDesktopGrid()
        } else {
            openStandaloneDesktop(target = dest.target)
        }
    }

    fun openFiles(botId: String, path: String? = null) {
        val clean = path.orEmpty().trim()
        val tab = if (clean.isEmpty()) {
            StageStateOps.filesTab(title = translate("stageFilesTab"))
        } else {
            StageStateOps.fileTab(path = clean)
        }
        openStage(botId = botId, tab = tab, replaceNew = false)
    }

    fun openTask(botId: String, task: BotTask, replaceNew: Boolean = false) {
        openStage(botId = botId, tab = StageStateOps.taskTab(task), replaceNew = replaceNew)
    }

    fun openTaskById(botId: String, taskId: String, title: String? = null) {
        openStage(
            botId = botId,
            tab = StageStateOps.taskTab(
                taskId = taskId,
                title = title,
                botId = botId,
                defaultTitle = translate("stageTaskTab"),
            ),
            replaceNew = false,
        )
    }

    fun openRipple(botId: String, ripple: Ripple, replaceNew: Boolean = false) {
        openStage(botId = botId, tab = StageStateOps.rippleTab(ripple), replaceNew = replaceNew)
    }

    fun openRippleById(botId: String, rippleId: String, title: String? = null) {
        openStage(
            botId = botId,
            tab = StageStateOps.rippleTab(rippleId = rippleId, title = title, botId = botId, defaultTitle = translate("stageRippleTab")),
            replaceNew = false,
        )
    }

    fun handleStageOpen(ev: StageOpenEvent) {
        val bid = ev.botId?.takeIf { it.isNotBlank() } ?: selectedBotId.orEmpty()
        val tab = StageStateOps.tabFromOpenEvent(
            ev = ev,
            filesTitle = translate("stageFilesTab"),
            desktopTitle = translate("stageDesktopTab"),
            newTabTitle = translate("stageNewTab"),
        )
        val inBotStage = desktop != null && (desktop?.botId == bid || bid.isEmpty())
        val shouldActivate = inBotStage || ev.autoOpen == true
        if (bid.isNotEmpty()) {
            val cur = botStages[bid] ?: BotStageState()
            val next = StageStateOps.upsert(cur, tab, activate = shouldActivate)
                .copy(unreadLatestStageId = if (shouldActivate) null else tab.id)
            botStages = botStages + (bid to next)
        }
        if (inBotStage) {
            if (tab.kind == StageKind.DESKTOP) {
                desktop = DesktopPresentation(target = tab.target ?: "local", botId = bid.ifEmpty { null })
            }
        } else if (ev.autoOpen == true) {
            openStage(botId = bid.ifEmpty { null }, tab = tab, replaceNew = false)
        }
    }

    fun applyDeepLink(
        action: DeepLinkAction,
        compact: Boolean = isCompact,
        latestStageForBot: (String) -> StageRef? = { null },
        taskForBot: (botId: String, taskId: String?) -> BotTask? = { _, _ -> null },
        rippleForBot: (botId: String, rippleId: String?) -> Ripple? = { _, _ -> null },
        desktopTargetForBot: (String) -> String? = { null },
        onOpenTerminal: ((botId: String) -> Unit)? = null,
    ): Boolean {
        when (action) {
            is DeepLinkAction.Bot -> {
                if (pendingBotId == action.botId) pendingBotId = null
                if (action.scroll != null) {
                    requestChatScroll(action.botId, action.scroll)
                } else {
                    pendingChatScroll = null
                }
                when (action.panel) {
                    DeepLinkBotPanel.CHAT -> {
                        leaveSettings()
                        desktop = null
                        sheet = null
                        detailOpen = false
                        selectedBotId = action.botId
                    }
                    DeepLinkBotPanel.DETAIL -> {
                        leaveSettings()
                        desktop = null
                        sheet = null
                        selectedBotId = action.botId
                        detailOpen = true
                    }
                    DeepLinkBotPanel.INFO -> {
                        leaveSettings()
                        desktop = null
                        detailOpen = false
                        selectedBotId = action.botId
                        sheet = SheetRoute.BotInfo(action.botId)
                    }
                    DeepLinkBotPanel.FILES -> {
                        openFiles(action.botId, path = action.path)
                    }
                    DeepLinkBotPanel.STAGE -> {
                        selectedBotId = action.botId
                        when (action.stageKind) {
                            "task" -> {
                                val tid = action.taskId?.trim()?.takeIf { it.isNotEmpty() }
                                val matched = taskForBot(action.botId, tid)
                                when {
                                    matched != null -> openTask(action.botId, matched)
                                    tid != null -> openTaskById(action.botId, tid)
                                    else -> openLatestStage(action.botId, latestStageForBot(action.botId))
                                }
                            }
                            "ripple" -> {
                                val rid = action.rippleId?.trim()?.takeIf { it.isNotEmpty() }
                                val matched = rippleForBot(action.botId, rid)
                                when {
                                    matched != null -> openRipple(action.botId, matched)
                                    rid != null -> openRippleById(action.botId, rid)
                                    else -> openLatestStage(action.botId, latestStageForBot(action.botId))
                                }
                            }
                            "file" -> {
                                val cleanPath = action.path?.trim()?.takeIf { it.isNotEmpty() }
                                openFiles(action.botId, path = cleanPath)
                            }
                            "files" -> {
                                openFiles(action.botId, path = null)
                            }
                            "desktop" -> {
                                val target = desktopTargetForBot(action.botId)?.trim()?.ifEmpty { null } ?: "local"
                                openDesktop(target = target, botId = action.botId)
                            }
                            "terminal" -> {
                                onOpenTerminal?.invoke(action.botId)
                            }
                            "new" -> {
                                val existingNew = botStages[action.botId]?.tabs?.firstOrNull { it.kind == StageKind.NEW }
                                val tab = existingNew ?: StageStateOps.newTab(title = translate("stageNewTab"))
                                openStage(botId = action.botId, tab = tab, replaceNew = false)
                            }
                            else -> {
                                openLatestStage(action.botId, latestStageForBot(action.botId))
                            }
                        }
                    }
                }
                return true
            }
            is DeepLinkAction.Settings -> {
                sheet = null
                desktop = null
                detailOpen = false
                clearSettingsDirty()
                if (action.tab == SettingsTab.CONTEXT && action.sub != null) {
                    ContextSubTab.fromKey(action.sub)?.let { contextSubTab = it }
                }
                if (action.tab == SettingsTab.MEMORY && action.sub != null) {
                    MemorySubTab.fromKey(action.sub)?.let { memorySubTab = it }
                }
                if (action.tab == SettingsTab.VAULT && action.sub != null) {
                    VaultSubTab.fromKey(action.sub)?.let { vaultSubTab = it }
                }
                if (action.tab != null) {
                    inSettings = true
                    settingsTab = action.tab
                } else {
                    openSettings(compact = compact)
                }
                return true
            }
            DeepLinkAction.CloseSettings -> {
                leaveSettings()
                return true
            }
            DeepLinkAction.CreateBot -> {
                leaveSettings()
                desktop = null
                detailOpen = false
                sheet = SheetRoute.CreateBot
                return true
            }
            is DeepLinkAction.Desktop -> {
                openDesktop(target = action.target, botId = action.botId)
                return true
            }
            is DeepLinkAction.Connect,
            is DeepLinkAction.Interrupt,
            DeepLinkAction.Appearance -> return false
        }
    }
}

internal data class QuickDesktopDestination(
    val target: String,
    val gridMode: Boolean = false,
)

internal fun resolveQuickDesktopDestination(
    takeovers: List<TakeoverRequest>,
    targets: List<ai.pebble.android.data.DesktopTarget>,
    activeDesktopTarget: String,
    isSelfControl: (String) -> Boolean = { false },
): QuickDesktopDestination {
    val firstTakeover = takeovers.firstOrNull()
    if (firstTakeover != null) {
        val takeoverTarget = StageStateOps.resolveTakeoverTarget(firstTakeover)
        return QuickDesktopDestination(target = takeoverTarget, gridMode = false)
    }
    if (targets.size > 1) {
        val remoteTargets = targets.filter { !isSelfControl(it.id) }
        return if (remoteTargets.size == 1) {
            QuickDesktopDestination(target = remoteTargets.first().id, gridMode = false)
        } else {
            QuickDesktopDestination(target = "local", gridMode = true)
        }
    }
    val activeTarget = activeDesktopTarget.trim()
    val fallback = targets.firstOrNull()?.id?.trim().orEmpty()
        .ifEmpty { activeTarget }
        .ifEmpty { "local" }
    return QuickDesktopDestination(target = fallback, gridMode = false)
}

internal fun routeIncomingDeepLink(
    route: DeepLinkRoute,
    isConnected: Boolean,
    router: PebbleRouter,
    applyAppearance: (theme: String?, lang: String?) -> Unit,
    dispatchConnected: (DeepLinkAction) -> Unit,
) {
    when (val action = route.action) {
        is DeepLinkAction.Connect -> {
            router.requestConnectConfirmation(action, theme = route.theme, lang = route.lang)
        }
        is DeepLinkAction.Interrupt -> {
            if (isConnected) {
                router.clearPendingDeepLink()
                router.requestInterruptConfirmation(action, theme = route.theme, lang = route.lang)
            } else {
                router.queuePendingDeepLink(action, theme = route.theme, lang = route.lang)
            }
        }
        DeepLinkAction.Appearance -> {
            applyAppearance(route.theme, route.lang)
        }
        else -> {
            applyAppearance(route.theme, route.lang)
            if (isConnected) {
                router.clearPendingDeepLink()
                dispatchConnected(action)
            } else {
                router.queuePendingDeepLink(action)
            }
        }
    }
}

internal fun applyDeepLinkAppearance(
    appearance: DeepLinkAppearance?,
    store: PebbleStore,
    persist: Boolean = !store.isEphemeralSession,
) {
    val theme = appearance?.theme
    val lang = appearance?.lang
    if (theme != null && store.themePref != theme) {
        store.updateThemePref(theme, persist = persist)
    }
    if (lang != null && (store.langPref != lang || ai.pebble.android.i18n.L.lang != store.resolvedLang)) {
        store.updateLangPref(lang, persist = persist)
    }
}

internal fun dispatchConnectedDeepLink(
    action: DeepLinkAction,
    store: PebbleStore,
    router: PebbleRouter,
    appearance: DeepLinkAppearance? = null,
) {
    when (action) {
        is DeepLinkAction.Interrupt -> {
            router.requestInterruptConfirmation(action, theme = appearance?.theme, lang = appearance?.lang)
        }
        is DeepLinkAction.Bot -> {
            if (action.panel == DeepLinkBotPanel.CHAT && store.bots.none { it.id == action.botId }) {
                router.queueOpenBot(action.botId)
                action.scroll?.let { router.requestChatScroll(action.botId, it) }
            } else {
                router.applyDeepLink(
                    action = action,
                    compact = router.isCompact,
                    latestStageForBot = { botId ->
                        store.bots.firstOrNull { it.id == botId }?.latestStage
                    },
                    taskForBot = { botId, taskId ->
                        val list = store.tasks[botId].orEmpty()
                        if (taskId != null) list.firstOrNull { it.id == taskId } else list.firstOrNull()
                    },
                    rippleForBot = { botId, rippleId ->
                        val list = store.ripples[botId].orEmpty()
                        if (rippleId != null) list.firstOrNull { it.id == rippleId } else list.firstOrNull()
                    },
                    desktopTargetForBot = { botId ->
                        store.bots.firstOrNull { it.id == botId }?.desktopTarget
                    },
                    onOpenTerminal = { botId ->
                        store.scope.launch {
                            runCatching {
                                val list = store.api.listTerminals(botId)
                                val term = list.firstOrNull { it.status == "running" }
                                    ?: list.firstOrNull()
                                    ?: store.api.createTerminal(botId)
                                store.terminalsById[term.id] = term
                                router.openStage(
                                    botId = botId,
                                    tab = StageStateOps.terminalTab(term, store.t("stageTerminalTab")),
                                    replaceNew = false,
                                )
                            }
                        }
                    },
                )
            }
        }
        is DeepLinkAction.Desktop -> {
            val resolvedBot = action.botId ?: router.selectedBotId ?: store.bots.firstOrNull()?.id
            router.openDesktop(target = action.target, botId = resolvedBot)
        }
        else -> {
            router.applyDeepLink(
                action = action,
                compact = router.isCompact,
                latestStageForBot = { botId ->
                    store.bots.firstOrNull { it.id == botId }?.latestStage
                },
            )
        }
    }
}

internal fun isCompactViewport(widthDp: Float, heightDp: Float): Boolean =
    widthDp < 600f || heightDp < 480f

internal fun isWideStageViewport(widthDp: Float, heightDp: Float): Boolean =
    widthDp >= 840f && heightDp >= 480f

internal fun isCompactLandscapeViewport(widthDp: Float, heightDp: Float): Boolean =
    heightDp > 0f && heightDp < 480f && widthDp > heightDp

internal fun Modifier.occluded(hidden: Boolean): Modifier =
    if (!hidden) {
        this
    } else {
        this
            .drawWithContent { /* keep subcomposition & layout warm, skip GPU draw */ }
            .pointerInput(Unit) {
                awaitPointerEventScope {
                    while (true) {
                        val event = awaitPointerEvent(PointerEventPass.Initial)
                        event.changes.forEach { it.consume() }
                    }
                }
            }
            .clearAndSetSemantics { hideFromAccessibility() }
    }

@OptIn(ExperimentalMaterial3Api::class, ExperimentalComposeUiApi::class)
@Composable
fun RootScaffold(
    store: PebbleStore,
    router: PebbleRouter,
) {
    val p = LocalPalette.current
    val parentStarted = LocalIsLifecycleStarted.current
    val scope = rememberCoroutineScope()
    val config = LocalConfiguration.current
    val maxWidth = config.screenWidthDp.dp
    val maxHeight = config.screenHeightDp.dp
    val compact = isCompactViewport(maxWidth.value, maxHeight.value)
    val hasInspectorSpace = maxWidth >= 1000.dp
    val sidebarWidth = if (maxWidth >= 1000.dp) 280.dp else 260.dp
    SideEffect {
        router.translate = store::t
        router.isCompact = compact
    }
    val canUseFiles = store.supports("stage.files")
    LaunchedEffect(canUseFiles) {
        if (!canUseFiles) router.stripFileTabs()
    }

    val showGate = shouldShowConnectionGate(
        hasActiveServer = store.activeServer != null,
        connState = store.connState,
    )

    LaunchedEffect(showGate) {
        if (showGate) {
            router.sheet = null
            router.desktop = null
            router.dismissPendingInterrupt()
            router.desktopStream.stopNow()
            router.desktopStream.clearFallbackCache()
            router.closeBot()
        }
    }

    LaunchedEffect(store.pendingStageOpen) {
        val ev = store.pendingStageOpen ?: return@LaunchedEffect
        router.handleStageOpen(ev)
        store.consumePendingStageOpen()
    }

    LaunchedEffect(store.connState, store.bots, router.pendingBotId) {
        if (store.connState == ConnState.CONNECTED) {
            router.consumePendingBotIfAvailable(store.bots)
        }
    }

    LaunchedEffect(store.bots) {
        val sel = router.selectedBotId
        if (sel != null && store.bots.isNotEmpty() && store.bots.none { it.id == sel }) {
            router.closeBot()
        }
    }

    LaunchedEffect(store.isConnected, showGate, router.pendingDeepLink) {
        if (!store.isConnected || showGate) return@LaunchedEffect
        val pending = router.pendingDeepLink ?: return@LaunchedEffect
        val appearance = router.pendingDeepLinkAppearance
        router.clearPendingDeepLink()
        dispatchConnectedDeepLink(pending, store, router, appearance)
    }

    Box(
        modifier = Modifier
            .fillMaxSize()
            .semantics { testTagsAsResourceId = true }
            .background(p.page),
    ) {
        val desktopOpen = router.desktop != null
        val mainLayerStarted = parentStarted && !desktopOpen

        BackHandler(
            enabled = !showGate && (
                desktopOpen ||
                    router.sheet != null ||
                    router.detailOpen ||
                    router.inSettings ||
                    (compact && router.selectedBotId != null)
                ),
        ) {
            when {
                router.desktop != null -> router.desktop = null
                router.sheet != null -> router.sheet = null
                router.detailOpen -> router.detailOpen = false
                router.inSettings -> router.requestSettingsBack(compact)
                compact && router.selectedBotId != null -> router.closeBot()
            }
        }

        if (showGate) {
            ConnectScreen(
                store = store,
                isGate = true,
                startScan = false,
            )
        } else {
            Box(
                modifier = Modifier
                    .fillMaxSize()
                    .occluded(desktopOpen),
            ) {
                CompositionLocalProvider(LocalIsLifecycleStarted provides mainLayerStarted) {
                    if (compact) {
                        val botListHidden = router.inSettings || router.selectedBotId != null
                        Box(modifier = Modifier.fillMaxSize()) {
                            Box(
                                modifier = Modifier
                                    .fillMaxSize()
                                    .occluded(botListHidden),
                            ) {
                                CompositionLocalProvider(LocalIsLifecycleStarted provides (mainLayerStarted && !botListHidden)) {
                                    BotListScreen(
                                        store = store,
                                        selectedBotId = router.selectedBotId,
                                        compact = true,
                                        onSelectBot = { router.openBot(it) },
                                        onDeletedBot = { if (router.selectedBotId == it) router.closeBot() },
                                        onOpenSettings = { router.openSettings(compact = true) },
                                        onOpenRoutines = { router.openSettingsTab(SettingsTab.ROUTINES) },
                                        onOpenDesktop = { target, botId -> router.openDesktop(target, botId = botId) },
                                        onOpenStandaloneDesktop = { target -> router.openStandaloneDesktop(target) },
                                        onOpenStandaloneDesktopGrid = { router.openStandaloneDesktopGrid() },
                                        onOpenConnect = { router.sheet = SheetRoute.Connect(false) },
                                        onCreateBot = { router.sheet = SheetRoute.CreateBot },
                                    )
                                }
                            }
                            when {
                                router.inSettings -> {
                                    val tab = router.settingsTab
                                    if (tab == null) {
                                        SettingsSidebar(
                                            store = store,
                                            compact = true,
                                            selectedTab = null,
                                            onSelectTab = { router.settingsTab = it },
                                            onBack = { router.requestSettingsBack(compact = true) },
                                        )
                                    } else {
                                        SettingsDetailScreen(
                                            store = store,
                                            router = router,
                                            tab = tab,
                                            compact = true,
                                            onBack = { router.requestSettingsBack(compact = true) },
                                            onOpenConnect = { router.sheet = SheetRoute.Connect(false) },
                                            onOpenCreateBot = { router.sheet = SheetRoute.CreateBot },
                                            onOpenDesktop = { target, botId -> router.openDesktop(target, botId = botId) },
                                        )
                                    }
                                }
                                router.selectedBotId != null -> {
                                    val bid = router.selectedBotId!!
                                    Box(modifier = Modifier.fillMaxSize()) {
                                        ChatScreen(
                                            store = store,
                                            botId = bid,
                                            compact = true,
                                            onBack = { router.closeBot() },
                                            onOpenDesktop = { target, targetBotId -> router.openDesktop(target, botId = targetBotId ?: bid) },
                                            onOpenStage = { router.openLatestStage(it, store.bots.firstOrNull { b -> b.id == it }?.latestStage) },
                                            onOpenStageRef = { id, ref -> router.openStageRef(id, ref) },
                                            hasUnreadLatestStage = router.hasUnreadLatestStage(bid),
                                            onToggleDetail = { router.detailOpen = true },
                                            onOpenBotInfo = { router.sheet = SheetRoute.BotInfo(bid) },
                                            scrollRequest = router.pendingChatScroll,
                                        )
                                        AnimatedVisibility(
                                            visible = router.detailOpen,
                                            enter = slideInHorizontally(tween(240)) { it } + fadeIn(tween(180)),
                                            exit = slideOutHorizontally(tween(200)) { it } + fadeOut(tween(160)),
                                            modifier = Modifier.fillMaxSize(),
                                        ) {
                                            BotDetailScreen(
                                                store = store,
                                                botId = bid,
                                                desktopStream = router.desktopStream,
                                                showClose = true,
                                                onClose = { router.detailOpen = false },
                                                onOpenDesktop = { router.openDesktop(it) },
                                                onOpenAllScreens = {
                                                    router.openStage(
                                                        botId = bid,
                                                        tab = StageStateOps.desktopGridTab(title = store.t("stageAllScreens")),
                                                        replaceNew = false,
                                                    )
                                                },
                                                onOpenTask = { router.openTask(bid, it) },
                                            )
                                        }
                                    }
                                }
                            }
                        }
                    } else {
                        val mainWorkspaceHidden = router.inSettings
                        Box(modifier = Modifier.fillMaxSize()) {
                            Box(
                                modifier = Modifier
                                    .fillMaxSize()
                                    .occluded(mainWorkspaceHidden),
                            ) {
                                CompositionLocalProvider(LocalIsLifecycleStarted provides (mainLayerStarted && !mainWorkspaceHidden)) {
                                    Row(modifier = Modifier.fillMaxSize()) {
                                        Box(modifier = Modifier.width(sidebarWidth).fillMaxHeight()) {
                                            BotListScreen(
                                                store = store,
                                                selectedBotId = router.selectedBotId,
                                                compact = false,
                                                onSelectBot = { router.openBot(it) },
                                                onDeletedBot = { if (router.selectedBotId == it) router.closeBot() },
                                                onOpenSettings = { router.openSettings(compact = false) },
                                                onOpenRoutines = { router.openSettingsTab(SettingsTab.ROUTINES) },
                                                onOpenDesktop = { target, botId -> router.openDesktop(target, botId = botId) },
                                                onOpenStandaloneDesktop = { target -> router.openStandaloneDesktop(target) },
                                                onOpenStandaloneDesktopGrid = { router.openStandaloneDesktopGrid() },
                                                onOpenConnect = { router.sheet = SheetRoute.Connect(false) },
                                                onCreateBot = { router.sheet = SheetRoute.CreateBot },
                                            )
                                        }
                                        Box(modifier = Modifier.width(0.5.dp).fillMaxHeight().background(p.s2))
                                        Box(modifier = Modifier.weight(1f).fillMaxHeight()) {
                                            val selId = router.selectedBotId
                                            if (selId != null && store.bots.any { it.id == selId }) {
                                                ChatScreen(
                                                    store = store,
                                                    botId = selId,
                                                    compact = false,
                                                    onOpenDesktop = { target, targetBotId -> router.openDesktop(target, botId = targetBotId ?: selId) },
                                                    onOpenStage = { router.openLatestStage(it, store.bots.firstOrNull { b -> b.id == it }?.latestStage) },
                                                    onOpenStageRef = { id, ref -> router.openStageRef(id, ref) },
                                                    hasUnreadLatestStage = router.hasUnreadLatestStage(selId),
                                                    onToggleDetail = { router.detailOpen = !router.detailOpen },
                                                    onOpenBotInfo = { router.sheet = SheetRoute.BotInfo(selId) },
                                                    scrollRequest = router.pendingChatScroll,
                                                )
                                            } else {
                                                Box(
                                                    modifier = Modifier
                                                        .fillMaxSize()
                                                        .background(p.page),
                                                    contentAlignment = Alignment.Center,
                                                ) {
                                                    Column(
                                                        horizontalAlignment = Alignment.CenterHorizontally,
                                                        verticalArrangement = Arrangement.spacedBy(10.dp),
                                                    ) {
                                                        Icon(painterResource( PebbleIcons.Forum),
                                                            contentDescription = null,
                                                            tint = p.mute,
                                                            modifier = Modifier.size(44.dp),
                                                        )
                                                        val detailHint = when {
                                                            store.bots.isNotEmpty() || store.isConnected -> store.t("selectBotHint")
                                                            store.connState == ConnState.CONNECTING -> store.t("connectingHost")
                                                            else -> store.t("connectHost")
                                                        }
                                                        Text(
                                                            text = detailHint,
                                                            color = p.text2,
                                                            fontSize = PebbleFont.cardTitle,
                                                            fontWeight = FontWeight.Medium,
                                                        )
                                                    }
                                                }
                                            }
                                        }

                                        val selId = router.selectedBotId
                                        val showDockedDetail = hasInspectorSpace && router.detailOpen && selId != null && store.bots.any { it.id == selId }
                                        AnimatedVisibility(
                                            visible = showDockedDetail,
                                            enter = fadeIn(tween(150)),
                                            exit = fadeOut(tween(120)),
                                        ) {
                                            if (selId != null) {
                                                Row(modifier = Modifier.fillMaxHeight()) {
                                                    Box(modifier = Modifier.width(0.5.dp).fillMaxHeight().background(p.s2))
                                                    Box(modifier = Modifier.width(340.dp).fillMaxHeight()) {
                                                        BotDetailScreen(
                                                            store = store,
                                                            botId = selId,
                                                            desktopStream = router.desktopStream,
                                                            showClose = false,
                                                            onClose = { router.detailOpen = false },
                                                            onOpenDesktop = { router.openDesktop(it) },
                                                            onOpenAllScreens = {
                                                                router.openStage(
                                                                    botId = selId,
                                                                    tab = StageStateOps.desktopGridTab(title = store.t("stageAllScreens")),
                                                                    replaceNew = false,
                                                                )
                                                            },
                                                            onOpenTask = { router.openTask(selId, it) },
                                                        )
                                                    }
                                                }
                                            }
                                        }
                                    }
                                }
                            }

                            if (router.inSettings) {
                                Row(modifier = Modifier.fillMaxSize()) {
                                    Box(modifier = Modifier.width(sidebarWidth).fillMaxHeight()) {
                                        SettingsSidebar(
                                            store = store,
                                            compact = false,
                                            selectedTab = router.settingsTab ?: SettingsTab.GENERAL,
                                            onSelectTab = { router.requestSelectSettingsTab(it) },
                                            onBack = { router.requestSettingsBack(compact = false) },
                                        )
                                    }
                                    Box(modifier = Modifier.width(0.5.dp).fillMaxHeight().background(p.s2))
                                    Box(modifier = Modifier.weight(1f).fillMaxHeight()) {
                                        SettingsDetailScreen(
                                            store = store,
                                            router = router,
                                            tab = router.settingsTab ?: SettingsTab.GENERAL,
                                            compact = false,
                                            onBack = { router.requestSettingsBack(compact = false) },
                                            onOpenConnect = { router.sheet = SheetRoute.Connect(false) },
                                            onOpenCreateBot = { router.sheet = SheetRoute.CreateBot },
                                            onOpenDesktop = { target, botId -> router.openDesktop(target, botId = botId) },
                                        )
                                    }
                                }
                            } else {
                                val selId = router.selectedBotId
                                if (!hasInspectorSpace && router.detailOpen && selId != null && store.bots.any { it.id == selId }) {
                                    val detailSheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)
                                    val closeDetailSheet: () -> Unit = {
                                        scope.launch {
                                            runCatching { detailSheetState.hide() }
                                            router.detailOpen = false
                                        }
                                    }
                                    ModalBottomSheet(
                                        onDismissRequest = { router.detailOpen = false },
                                        sheetState = detailSheetState,
                                        containerColor = p.page,
                                    ) {
                                        BotDetailScreen(
                                            store = store,
                                            botId = selId,
                                            desktopStream = router.desktopStream,
                                            showClose = true,
                                            inSheet = true,
                                            onClose = closeDetailSheet,
                                            onOpenDesktop = { router.openDesktop(it) },
                                            onOpenAllScreens = {
                                                router.openStage(
                                                    botId = selId,
                                                    tab = StageStateOps.desktopGridTab(title = store.t("stageAllScreens")),
                                                    replaceNew = false,
                                                )
                                            },
                                            onOpenTask = { router.openTask(selId, it) },
                                        )
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }

        when (val sheet = router.sheet) {
            is SheetRoute.Connect -> {
                val connectSheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)
                ModalBottomSheet(
                    onDismissRequest = { router.sheet = null },
                    sheetState = connectSheetState,
                    containerColor = p.page,
                ) {
                    ConnectScreen(
                        store = store,
                        isGate = false,
                        startScan = sheet.scan,
                        inSheet = true,
                        onClose = {
                            scope.launch {
                                runCatching { connectSheetState.hide() }
                                router.sheet = null
                            }
                        },
                    )
                }
            }
            SheetRoute.CreateBot -> {
                val createSheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)
                ModalBottomSheet(
                    onDismissRequest = { router.sheet = null },
                    sheetState = createSheetState,
                    containerColor = p.page,
                ) {
                    CreateBotSheet(
                        store = store,
                        inSheet = true,
                        onClose = {
                            scope.launch {
                                runCatching { createSheetState.hide() }
                                router.sheet = null
                            }
                        },
                        onCreated = { newId ->
                            scope.launch {
                                runCatching { createSheetState.hide() }
                                router.sheet = null
                                router.openBot(newId)
                            }
                        },
                    )
                }
            }
            is SheetRoute.BotInfo -> {
                val infoSheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)
                ModalBottomSheet(
                    onDismissRequest = { router.sheet = null },
                    sheetState = infoSheetState,
                    containerColor = p.page,
                ) {
                    Box(modifier = Modifier.fillMaxHeight(0.92f)) {
                        BotInfoSheet(
                            store = store,
                            botId = sheet.botId,
                            inSheet = true,
                            onClose = {
                                scope.launch {
                                    runCatching { infoSheetState.hide() }
                                    router.sheet = null
                                }
                            },
                            onDeletedBot = {
                                scope.launch {
                                    runCatching { infoSheetState.hide() }
                                    router.sheet = null
                                    router.closeBot()
                                }
                            },
                            onOpenFiles = {
                                scope.launch {
                                    runCatching { infoSheetState.hide() }
                                    router.sheet = null
                                    router.openFiles(it)
                                }
                            },
                        )
                    }
                }
            }
            null -> Unit
        }

        router.desktop?.let { pres ->
            DesktopScreen(
                store = store,
                router = router,
                initialTarget = pres.target,
                initialBotId = if (pres.standalone) null else (pres.botId ?: router.selectedBotId),
                standalone = pres.standalone,
                initialGridMode = pres.gridMode,
                onClose = { router.desktop = null },
            )
        }

        router.pendingConnect?.let { pending ->
            val displayTarget = DeepLinkRoute.sanitizedConnectDisplayTarget(pending.link).ifEmpty {
                stripLinkFragment(pending.link).ifEmpty {
                    normalizeAddress(pending.link).cleanAddress.ifEmpty { pending.link }
                }
            }
            AlertDialog(
                onDismissRequest = { router.dismissPendingConnect() },
                containerColor = p.card,
                titleContentColor = p.text,
                textContentColor = p.text2,
                title = {
                    Text(
                        text = store.t("connectHost"),
                        fontSize = PebbleFont.title,
                        fontWeight = FontWeight.Bold,
                    )
                },
                text = {
                    Text(
                        text = displayTarget,
                        fontSize = PebbleFont.body,
                        fontFamily = MonoFont,
                    )
                },
                confirmButton = {
                    TextButton(
                        onClick = {
                            val (confirmed, appearance) = router.confirmPendingConnectWithAppearance() ?: return@TextButton
                            val persistAppearance = shouldPersistDeepLinkAppearance(
                                action = confirmed,
                                isEphemeralSession = store.isEphemeralSession,
                            )
                            applyDeepLinkAppearance(appearance, store, persist = persistAppearance)
                            store.scope.launch {
                                runCatching {
                                    store.addAndConnectServer(
                                        label = "",
                                        address = confirmed.link,
                                        token = confirmed.token,
                                        ephemeral = confirmed.ephemeral,
                                    )
                                }
                            }
                        },
                        colors = ButtonDefaults.textButtonColors(contentColor = p.accent),
                    ) {
                        Text(store.t("connect"), fontWeight = FontWeight.SemiBold)
                    }
                },
                dismissButton = {
                    TextButton(onClick = { router.dismissPendingConnect() }) {
                        Text(store.t("cancel"), color = p.text2)
                    }
                },
            )
        }

        router.pendingInterrupt?.let { pending ->
            val botLabel = store.bots.firstOrNull { it.id == pending.botId }?.displayName
                ?.takeIf { it.isNotBlank() } ?: pending.botId
            AlertDialog(
                onDismissRequest = { router.dismissPendingInterrupt() },
                containerColor = p.card,
                titleContentColor = p.text,
                textContentColor = p.text2,
                title = {
                    Text(
                        text = store.t("stopOutput"),
                        fontSize = PebbleFont.title,
                        fontWeight = FontWeight.Bold,
                    )
                },
                text = {
                    Text(
                        text = botLabel,
                        fontSize = PebbleFont.body,
                    )
                },
                confirmButton = {
                    TextButton(
                        onClick = {
                            val (confirmed, appearance) = router.confirmPendingInterruptWithAppearance() ?: return@TextButton
                            applyDeepLinkAppearance(appearance, store)
                            store.scope.launch {
                                runCatching { store.interruptBot(confirmed.botId) }
                            }
                        },
                        colors = ButtonDefaults.textButtonColors(contentColor = p.danger),
                    ) {
                        Text(store.t("confirm"), fontWeight = FontWeight.SemiBold)
                    }
                },
                dismissButton = {
                    TextButton(onClick = { router.dismissPendingInterrupt() }) {
                        Text(store.t("cancel"), color = p.text2)
                    }
                },
            )
        }

        store.lanJoinRequests.firstOrNull()?.let { req ->
            val roleLabel = store.t(if (req.role == "client_only") "meshRoleClientOnly" else "meshRolePeer")
            AlertDialog(
                onDismissRequest = {
                    store.scope.launch { store.rejectLANJoinRequest(req) }
                },
                containerColor = p.card,
                titleContentColor = p.text,
                textContentColor = p.text2,
                title = {
                    Text(
                        text = store.t("lanApproveTitle"),
                        fontSize = PebbleFont.title,
                        fontWeight = FontWeight.Bold,
                    )
                },
                text = {
                    Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                        Text(
                            text = store.t("lanApproveDesc", mapOf("name" to req.name.ifEmpty { "Device" }, "role" to roleLabel)),
                            fontSize = PebbleFont.body,
                        )
                        Text(
                            text = "${store.t("lanJoinCodeLabel")}: ${req.sasCode}",
                            color = p.text,
                            fontSize = PebbleFont.title,
                            fontWeight = FontWeight.Bold,
                        )
                    }
                },
                confirmButton = {
                    TextButton(
                        onClick = {
                            store.scope.launch { store.approveLANJoinRequest(req) }
                        },
                        colors = ButtonDefaults.textButtonColors(contentColor = p.accent),
                    ) {
                        Text(store.t("lanApproveAllow"), fontWeight = FontWeight.SemiBold)
                    }
                },
                dismissButton = {
                    TextButton(
                        onClick = {
                            store.scope.launch { store.rejectLANJoinRequest(req) }
                        },
                        colors = ButtonDefaults.textButtonColors(contentColor = p.danger),
                    ) {
                        Text(store.t("lanApproveReject"))
                    }
                },
            )
        }

        store.pendingIntranetPick?.let { pick ->
            AlertDialog(
                onDismissRequest = { store.pendingIntranetPick = null },
                containerColor = p.card,
                titleContentColor = p.text,
                textContentColor = p.text2,
                title = {
                    Text(
                        text = store.t("intranetPickDeviceTitle", mapOf("port" to pick.port)),
                        fontSize = PebbleFont.title,
                        fontWeight = FontWeight.Bold,
                    )
                },
                text = {
                    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                        pick.services.forEach { svc ->
                            val svcTitle = svc.title?.takeIf { it.isNotBlank() }
                                ?: svc.process?.takeIf { it.isNotBlank() }
                                ?: ":${svc.port}"
                            androidx.compose.material3.OutlinedButton(
                                onClick = {
                                    store.pendingIntranetPick = null
                                    val bid = pick.botId.ifEmpty { router.selectedBotId ?: store.bots.firstOrNull()?.id.orEmpty() }
                                    router.openStage(
                                        botId = bid.ifEmpty { null },
                                        tab = StageStateOps.browserTab(
                                            target = svc.target,
                                            port = svc.port,
                                            deviceName = svc.deviceName,
                                            title = svc.title,
                                            path = pick.path,
                                            botId = bid.ifEmpty { null },
                                            defaultTitle = store.t("stageBrowserTab"),
                                        ),
                                        replaceNew = false,
                                    )
                                },
                                modifier = Modifier
                                    .fillMaxSize()
                                    .padding(vertical = 1.dp)
                                    .then(Modifier.size(width = 320.dp, height = 52.dp)),
                            ) {
                                Text(
                                    text = "${svc.deviceName} · :${svc.port} ($svcTitle)",
                                    color = p.text,
                                    fontSize = PebbleFont.secondary,
                                    fontWeight = FontWeight.SemiBold,
                                    maxLines = 1,
                                )
                            }
                        }
                    }
                },
                confirmButton = {},
                dismissButton = {
                    TextButton(onClick = { store.pendingIntranetPick = null }) {
                        Text(store.t("cancel"), color = p.text2)
                    }
                },
            )
        }
    }
}
