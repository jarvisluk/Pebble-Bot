package ai.pebble.android.ui.chat
import android.content.Context; import android.graphics.BitmapFactory; import android.net.Uri; import android.provider.OpenableColumns; import androidx.activity.compose.rememberLauncherForActivityResult; import androidx.activity.result.PickVisualMediaRequest; import androidx.activity.result.contract.ActivityResultContracts; import androidx.compose.foundation.Image; import androidx.compose.foundation.background; import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll; import androidx.compose.foundation.layout.Arrangement; import androidx.compose.foundation.layout.Box; import androidx.compose.foundation.layout.Column; import androidx.compose.foundation.layout.PaddingValues; import androidx.compose.foundation.layout.Row; import androidx.compose.foundation.layout.Spacer; import androidx.compose.foundation.layout.WindowInsets; import androidx.compose.foundation.layout.fillMaxSize; import androidx.compose.foundation.layout.fillMaxWidth; import androidx.compose.foundation.layout.height; import androidx.compose.foundation.layout.heightIn; import androidx.compose.foundation.layout.ime; import androidx.compose.foundation.layout.navigationBars; import androidx.compose.foundation.layout.padding; import androidx.compose.foundation.layout.size; import androidx.compose.foundation.layout.union; import androidx.compose.foundation.layout.widthIn; import androidx.compose.foundation.layout.windowInsetsPadding; import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed; import androidx.compose.foundation.lazy.rememberLazyListState; import androidx.compose.foundation.rememberScrollState; import androidx.compose.foundation.shape.CircleShape; import androidx.compose.foundation.shape.RoundedCornerShape; import androidx.compose.material3.Badge; import androidx.compose.material3.BadgedBox; import androidx.compose.material3.Button; import androidx.compose.material3.ButtonDefaults; import androidx.compose.material3.CircularProgressIndicator; import androidx.compose.material3.DropdownMenu; import androidx.compose.material3.DropdownMenuItem; import androidx.compose.material3.ExperimentalMaterial3Api; import androidx.compose.material3.HorizontalDivider; import androidx.compose.material3.Icon; import androidx.compose.material3.IconButton; import androidx.compose.material3.ModalBottomSheet; import androidx.compose.material3.OutlinedButton; import androidx.compose.material3.Surface
import androidx.compose.material3.Text; import androidx.compose.material3.TextButton; import androidx.compose.material3.TopAppBar; import androidx.compose.material3.TopAppBarDefaults; import androidx.compose.material3.TopAppBarScrollBehavior; import ai.pebble.android.ui.theme.pebbleTopAppBarColors; import androidx.compose.material3.rememberModalBottomSheetState; import androidx.compose.runtime.Composable; import androidx.compose.runtime.DisposableEffect; import androidx.compose.runtime.LaunchedEffect; import androidx.compose.runtime.derivedStateOf; import androidx.compose.runtime.getValue; import androidx.compose.runtime.mutableLongStateOf; import androidx.compose.runtime.mutableStateListOf; import androidx.compose.runtime.mutableStateOf; import androidx.compose.runtime.remember; import androidx.compose.runtime.rememberCoroutineScope; import androidx.compose.runtime.setValue; import androidx.compose.ui.Alignment; import androidx.compose.ui.Modifier; import androidx.compose.ui.draw.clip; import androidx.compose.ui.draw.shadow; import androidx.compose.ui.graphics.Color; import androidx.compose.ui.graphics.SolidColor; import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.layout.ContentScale; import androidx.compose.ui.platform.LocalContext; import androidx.compose.ui.text.TextStyle; import androidx.compose.ui.text.font.FontWeight; import androidx.compose.ui.text.style.TextAlign; import androidx.compose.ui.text.style.TextOverflow; import androidx.compose.ui.unit.dp; import androidx.compose.ui.unit.sp; import ai.pebble.android.data.ChatMessage; import ai.pebble.android.data.ConnState; import ai.pebble.android.data.ContextThermalInfo; import ai.pebble.android.data.MentionCandidate; import ai.pebble.android.data.MessageMedia; import ai.pebble.android.data.PebbleStore; import ai.pebble.android.ui.desktop.StageStateOps; import ai.pebble.android.data.PendingAttachment; import ai.pebble.android.data.SessionRecord; import ai.pebble.android.data.SlashCommandItem; import ai.pebble.android.data.computeContextThermal; import ai.pebble.android.data.errText; import ai.pebble.android.data.formatCompactTokens; import ai.pebble.android.data.formatStamp; import ai.pebble.android.data.parseIsoInstant; import ai.pebble.android.ui.theme.BotAccent; import ai.pebble.android.ui.desktop.StageBotDropdownMenu
import ai.pebble.android.ui.bots.PrimaryHostOfflineBanner
import ai.pebble.android.ui.bots.SystemAlertsBanner
import ai.pebble.android.ui.bots.TravelTimezoneBanner
import ai.pebble.android.ui.theme.AdaptiveBannerRow; import ai.pebble.android.ui.theme.BotAvatar; import ai.pebble.android.ui.theme.BotTagBadge; import ai.pebble.android.ui.theme.PebbleFont; import ai.pebble.android.ui.theme.LocalPalette; import ai.pebble.android.ui.theme.MonoFont; import ai.pebble.android.ui.theme.PebbleDimens; import ai.pebble.android.ui.theme.StatusTextBanner; import ai.pebble.android.ui.theme.TagPill; import ai.pebble.android.ui.theme.pebbleMoodFor; import ai.pebble.android.ui.theme.scaledIconDp; import androidx.compose.ui.semantics.Role; import kotlinx.coroutines.Dispatchers; import kotlinx.coroutines.Job; import kotlinx.coroutines.delay; import kotlinx.coroutines.launch; import kotlinx.coroutines.withContext; import java.time.Duration; import java.time.Instant; import java.util.UUID; import androidx.compose.ui.res.painterResource; import ai.pebble.android.ui.theme.PebbleIcons
internal data class ChatTakeoverBannerModel(
    val headerTitle: String,
    val wideTitle: String,
    val deviceInfo: String,
    val reason: String,
    val canExpand: Boolean,
    val showExpandedDetails: Boolean,
    val showExpandedDeviceInfo: Boolean,
    val showReason: Boolean,
    val showHeaderActions: Boolean,
    val showHeaderCancel: Boolean,
    val showExpandedActions: Boolean,
)
internal fun resolveChatTakeoverBannerModel(
    titleBase: String,
    deviceName: String?,
    botName: String?,
    takeoverBotId: String?,
    activeBotId: String?,
    reason: String?,
    compact: Boolean,
    expanded: Boolean,
): ChatTakeoverBannerModel {
    val cleanTitle = titleBase.trim()
    val cleanDevice = deviceName.orEmpty().trim()
    val cleanBot = botName.orEmpty().trim()
    val showBotSuffix = cleanBot.isNotEmpty() && takeoverBotId.orEmpty().trim() != activeBotId.orEmpty().trim()
    val deviceParts = listOfNotNull(
        cleanDevice.takeIf { it.isNotEmpty() },
        if (showBotSuffix && cleanBot != cleanDevice) cleanBot else null,
    )
    val deviceInfo = deviceParts.joinToString(" · ")
    val wideTitle = listOfNotNull(cleanTitle.takeIf { it.isNotEmpty() }, deviceInfo.takeIf { it.isNotEmpty() }).joinToString(" · ")
    val cleanReason = reason.orEmpty().trim()
    val canExpand = compact || cleanReason.isNotEmpty() || deviceInfo.isNotEmpty()
    val showExpandedDetails = expanded && canExpand
    return ChatTakeoverBannerModel(
        headerTitle = if (compact) cleanTitle else wideTitle,
        wideTitle = wideTitle,
        deviceInfo = deviceInfo,
        reason = cleanReason,
        canExpand = canExpand,
        showExpandedDetails = showExpandedDetails,
        showExpandedDeviceInfo = showExpandedDetails && compact && deviceInfo.isNotEmpty(),
        showReason = showExpandedDetails && cleanReason.isNotEmpty(),
        showHeaderActions = !compact || !showExpandedDetails,
        showHeaderCancel = !compact,
        showExpandedActions = compact && showExpandedDetails,
    )
}
@Composable fun rememberContextThermal(session: SessionRecord?, fallbackTtlSec: Int): ContextThermalInfo? { var tick by remember(session?.lastCacheTouchAt, session?.lastContextTokens, session?.effectiveTtlSec, fallbackTtlSec) { mutableLongStateOf(System.currentTimeMillis()) }; val info = computeContextThermal(session = session, fallbackTtlSec = fallbackTtlSec, now = Instant.ofEpochMilli(tick)); LaunchedEffect(session?.lastCacheTouchAt, session?.effectiveTtlSec, fallbackTtlSec, info?.isHot) { if (info?.isHot != true) return@LaunchedEffect; while (true) { val cur = computeContextThermal(session = session, fallbackTtlSec = fallbackTtlSec, now = Instant.now()); if (cur == null || !cur.isHot) { tick = System.currentTimeMillis(); break }; val remainSec = (cur.ttlSec.toLong() - cur.idleSec).coerceAtLeast(1L); delay(minOf(remainSec + 1L, 15L) * 1000L); tick = System.currentTimeMillis() } }; return info }; fun formatThermalPillLabel(store: PebbleStore, thermal: ContextThermalInfo): String { val state = store.t(if (thermal.isHot) "ctxThermalHot" else "ctxThermalCold"); return "${formatCompactTokens(thermal.contextTokens)} \u00b7 $state" }
@OptIn(ExperimentalMaterial3Api::class) @Composable
internal fun ChatTopBar(store: PebbleStore, botId: String, bot: ai.pebble.android.data.BotStatus?, index: Int, botName: String, compact: Boolean, inDesktopSidebar: Boolean, onBack: (() -> Unit)?, onOpenDesktop: (String, String?) -> Unit, onOpenStage: (String) -> Unit, hasUnreadLatestStage: Boolean = false, onToggleDetail: (() -> Unit)?, onOpenBotInfo: (() -> Unit)?, onSelectBot: ((String) -> Unit)?, onCloseSidebar: (() -> Unit)?, scrollBehavior: TopAppBarScrollBehavior? = null, onOpenSearch: (() -> Unit)? = null) {
    val p = LocalPalette.current; var botSwitcherOpen by remember { mutableStateOf(false) }; var moreMenuOpen by remember { mutableStateOf(false) }; val subSummary = subBotHeaderSummary(store.tasks[botId].orEmpty()); val waitingHuman = store.takeovers.any { it.botId == botId } || store.secrets.any { it.botId == botId } || store.approvals.any { it.botId == botId } || store.questions.any { it.botId == botId }; val mainWorking = bot?.isBusy == true || bot?.compacting == true; val headerMood by remember(store, botId, waitingHuman, mainWorking) { derivedStateOf { when { waitingHuman -> "wait"; mainWorking -> { val liveTurn = store.liveTurns[botId]; val activeTool = liveTurn?.lastTool.orEmpty().ifEmpty { store.tools[botId].orEmpty() }; pebbleMoodFor(activeTool, liveTurn?.interimKind, false) }; else -> "" } } }; fun openBotDesktop() { val activeTo = store.takeovers.firstOrNull { it.botId == botId } ?: store.takeovers.firstOrNull(); val matchedTask = activeTo?.taskId?.takeIf { it.isNotBlank() }?.let { tid -> activeTo.botId?.let { bid -> store.tasks[bid]?.firstOrNull { it.id == tid } } ?: store.tasks.values.firstNotNullOfOrNull { list -> list.firstOrNull { it.id == tid } } }; val toTarget = if (activeTo != null) { StageStateOps.resolveTakeoverTarget(activeTo, matchedTask) } else { bot?.desktopTarget?.takeIf { it.isNotEmpty() } ?: store.activeDesktopTarget.target.takeIf { it.isNotEmpty() } ?: "local" }; onOpenDesktop(toTarget, activeTo?.botId ?: botId) }
    if (inDesktopSidebar) {
        Row(modifier = Modifier .fillMaxWidth() .padding(horizontal = 16.dp, vertical = 12.dp), verticalAlignment = Alignment.CenterVertically) { Unit;
            Box {
                val canSwitchBot = onSelectBot != null && store.bots.isNotEmpty()
                Row(
                    modifier = Modifier.clip(RoundedCornerShape(10.dp))
                        .then(if (canSwitchBot) Modifier.clickable { botSwitcherOpen = true } else Modifier)
                        .padding(vertical = 2.dp, horizontal = 2.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) { BotAvatar(id = botId, size = 24.dp, index = index, avatar = bot?.avatar, color = bot?.color, busy = mainWorking, mood = headerMood, subBotBusyCount = subSummary.totalLiveCount, subBotWaiting = subSummary.blockedCount > 0, interactive = !canSwitchBot); Row(modifier = Modifier.weight(1f, fill = false), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) { Text(text = botName, color = p.text, fontSize = PebbleFont.cardTitle, fontWeight = FontWeight.SemiBold, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f, fill = false)); val botTag = bot?.trimmedTag.orEmpty(); if (botTag.isNotEmpty()) { BotTagBadge(tag = botTag) } }; if (canSwitchBot) { Icon(painterResource(PebbleIcons.KeyboardArrowDown), contentDescription = null, tint = p.mute, modifier = Modifier.size(16.dp)) } }
                StageBotDropdownMenu(store = store, selectedBotId = botId, expanded = botSwitcherOpen, onDismissRequest = { botSwitcherOpen = false }, onSelectBot = { nextId -> onSelectBot?.invoke(nextId) })
            }
            Spacer(Modifier.weight(1f))
            if (onCloseSidebar != null) {
                IconButton(onClick = onCloseSidebar) { Icon(painterResource(PebbleIcons.Close), contentDescription = store.t("close"), tint = p.text, modifier = Modifier.size(18.dp)) }
            }
        }
        HorizontalDivider(thickness = 0.5.dp, color = p.s2)
    } else {
        TopAppBar(
            scrollBehavior = scrollBehavior,
            colors = pebbleTopAppBarColors(containerColor = p.page, scrolledContainerColor = p.card),
            navigationIcon = {
                if (compact && onBack != null) {
                    IconButton(onClick = onBack) { Icon(painterResource(PebbleIcons.ArrowBack), contentDescription = store.t("back"), tint = p.text) }
                }
            },
            title = {
                Row(
                    modifier = Modifier.clip(RoundedCornerShape(10.dp))
                        .then(if (onOpenBotInfo != null) Modifier.clickable { onOpenBotInfo() } else Modifier)
                        .padding(vertical = 4.dp, horizontal = 2.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) { BotAvatar(id = botId, size = 28.dp, index = index, avatar = bot?.avatar, color = bot?.color, busy = mainWorking, mood = headerMood, subBotBusyCount = subSummary.totalLiveCount, subBotWaiting = subSummary.blockedCount > 0, interactive = onOpenBotInfo == null); Text(text = botName, fontSize = if (compact) PebbleFont.cardTitle else PebbleFont.title, fontWeight = FontWeight.Bold, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f, fill = false)); val topBotTag = bot?.trimmedTag.orEmpty(); if (topBotTag.isNotEmpty()) { BotTagBadge(tag = topBotTag) } }
            },
            actions = {
                val stageDesc = when {
                    subSummary.blockedCount > 0 -> "${store.t("stageOpenWorkspace")} · ${store.t("subBotBlockedCount", mapOf("n" to subSummary.blockedCount))}"
                    subSummary.runningCount > 0 -> "${store.t("stageOpenWorkspace")} · ${store.t("subBotRunningCount", mapOf("n" to subSummary.runningCount))}"
                    else -> store.t(if (bot?.latestStage != null) "stageLatestTab" else "stageOpenWorkspace")
                }
                if (subSummary.blockedCount > 0 || subSummary.runningCount > 0) { val isBlocked = subSummary.blockedCount > 0; TextButton(onClick = { onOpenStage(botId) }, contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp), colors = ButtonDefaults.textButtonColors( containerColor = if (isBlocked) p.busy.copy(alpha = 0.16f) else p.s1, contentColor = if (isBlocked) p.busyInk else p.text )) { Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(5.dp)) { Icon(painter = painterResource(PebbleIcons.WebAsset), contentDescription = stageDesc, tint = if (isBlocked) p.busyInk else p.text, modifier = Modifier.size(18.dp)); Box(modifier = Modifier .size(6.dp) .clip(CircleShape) .background(if (isBlocked) p.busy else p.sageInk)); Text(text = if (isBlocked) { store.t("subBotBlockedCount", mapOf("n" to subSummary.blockedCount)) } else { "${subSummary.runningCount}" }, color = if (isBlocked) p.busyInk else p.text, fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold, maxLines = 1) } } } else { Unit;
                    IconButton(onClick = { onOpenStage(botId) }) { BadgedBox(badge = { if (hasUnreadLatestStage) { Badge(containerColor = p.busy) } }) { Icon(painter = painterResource(PebbleIcons.WebAsset), contentDescription = stageDesc, tint = p.text) } }
                }
                if (compact) {
                    if (store.takeovers.isNotEmpty()) {
                        IconButton(onClick = { openBotDesktop() }) { BadgedBox(badge = { Badge(containerColor = p.busy) }) { Icon(painter = painterResource(PebbleIcons.DesktopWindows), contentDescription = store.t("remoteDesktop"), tint = p.text) } }
                    }
                    Box {
                        IconButton(onClick = { moreMenuOpen = true }) { Icon(painter = painterResource(PebbleIcons.MoreVert), contentDescription = store.t("moreActions"), tint = p.text) }
                        DropdownMenu(expanded = moreMenuOpen, onDismissRequest = { moreMenuOpen = false }, containerColor = p.card) {
                            if (onOpenSearch != null) { DropdownMenuItem(text = { Text(store.t("chatSearch"), color = p.text) }, leadingIcon = { Icon(painter = painterResource(PebbleIcons.Search), contentDescription = null, tint = p.text2) }, onClick = { moreMenuOpen = false; onOpenSearch() }) }; DropdownMenuItem(text = { Text(store.t("remoteDesktop"), color = p.text) }, leadingIcon = { Icon(painter = painterResource(PebbleIcons.DesktopWindows), contentDescription = null, tint = if (store.takeovers.isEmpty()) p.text2 else p.busyInk) }, onClick = { moreMenuOpen = false; openBotDesktop() }); if (onToggleDetail != null) { DropdownMenuItem(text = { Text(store.t("rightPanelTitle"), color = p.text) }, leadingIcon = { Icon(painter = painterResource(PebbleIcons.FormatListBulleted), contentDescription = null, tint = p.text2) }, onClick = { moreMenuOpen = false; onToggleDetail() }) }; if (onOpenBotInfo != null) { DropdownMenuItem(text = { Text(store.t("botDetails"), color = p.text) }, leadingIcon = { Icon(painter = painterResource(PebbleIcons.Tune), contentDescription = null, tint = p.text2) }, onClick = { moreMenuOpen = false; onOpenBotInfo() }) }
                        }
                    }
                } else {
                    if (onOpenSearch != null) {
                        IconButton(onClick = onOpenSearch) { Icon(painterResource(PebbleIcons.Search), contentDescription = store.t("chatSearch"), tint = p.text) }
                    }
                    IconButton(onClick = { openBotDesktop() }) { BadgedBox(badge = { if (store.takeovers.isNotEmpty()) { Badge(containerColor = p.busy) } }) { Icon(painter = painterResource(PebbleIcons.DesktopWindows), contentDescription = store.t("remoteDesktop"), tint = p.text) } }
                    if (onToggleDetail != null) {
                        IconButton(onClick = onToggleDetail) { Icon(painterResource(PebbleIcons.FormatListBulleted), contentDescription = store.t("rightPanelTitle"), tint = p.text) }
                    }
                }
            },
        )
    }
}
@Composable internal fun ChatStatusBanners(store: PebbleStore, pal: ai.pebble.android.ui.theme.BotAccent, botId: String = "", compact: Boolean = false, inDesktopSidebar: Boolean, onOpenDesktop: (String, String?) -> Unit, onOpenSystemAlert: ((ai.pebble.android.data.SystemAlert) -> Unit)? = null) {
    val p = LocalPalette.current; val scope = rememberCoroutineScope(); var showDelayedConnecting by remember { mutableStateOf(false) }; LaunchedEffect(store.connState == ConnState.CONNECTING, store.bots.isEmpty()) { if (store.connState != ConnState.CONNECTING) { showDelayedConnecting = false; return@LaunchedEffect }; delay(if (store.bots.isNotEmpty()) 2500L else 800L); if (store.connState == ConnState.CONNECTING) showDelayedConnecting = true }
    if (compact && !inDesktopSidebar && (store.connState == ConnState.ERROR || (store.connState == ConnState.CONNECTING && showDelayedConnecting))) {
        val isErr = store.connState == ConnState.ERROR
        AdaptiveBannerRow(
            modifier = Modifier.background(if (isErr) p.pink else p.s1).padding(horizontal = 16.dp, vertical = 6.dp),
            content = {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    if (!isErr) { CircularProgressIndicator(modifier = Modifier.size(14.dp), strokeWidth = 2.dp, color = p.text2) }
                    Text(text = if (isErr) store.connError.ifEmpty { store.t("connFailed") } else store.t("connectingHost"), color = if (isErr) p.pinkInk else p.text2, fontSize = PebbleFont.secondary, fontWeight = if (isErr) FontWeight.Medium else FontWeight.Normal, maxLines = 2, overflow = TextOverflow.Ellipsis)
                }
            },
            actions = {
                if (isErr) {
                    TextButton(onClick = { scope.launch { store.reconnect() } }, contentPadding = PaddingValues(horizontal = 8.dp)) {
                        Text(store.t("retry"), fontSize = PebbleFont.secondary, color = p.pinkInk, fontWeight = FontWeight.SemiBold, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                    }
                }
            },
        )
    }
    if (!inDesktopSidebar && store.usingStandby) {
        AdaptiveBannerRow(
            modifier = Modifier.background(p.s1).padding(horizontal = 16.dp, vertical = 6.dp),
            content = {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    Icon(painterResource(PebbleIcons.SyncProblem), contentDescription = null, tint = p.text2, modifier = Modifier.size(16.dp))
                    Text(store.t("standbyActiveBanner"), color = p.text, fontSize = PebbleFont.secondary, maxLines = 3, overflow = TextOverflow.Ellipsis)
                }
            },
            actions = {
                TextButton(onClick = { scope.launch { store.reconnect() } }, contentPadding = PaddingValues(horizontal = 8.dp)) {
                    Text(store.t("retryPrimary"), fontSize = PebbleFont.secondary, color = p.accent, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                }
            },
        )
    }
    if (!inDesktopSidebar && store.activeDesktopTarget.temporary) {
        AdaptiveBannerRow(
            modifier = Modifier.background(p.s1).padding(horizontal = 16.dp, vertical = 6.dp),
            horizontalSpacing = 6.dp,
            content = {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    Icon(painterResource(PebbleIcons.Computer), contentDescription = null, tint = p.text2, modifier = Modifier.size(16.dp))
                    Text(text = store.t("tempDesktopBanner", mapOf("name" to (store.activeDesktopTarget.name ?: store.activeDesktopTarget.target))), color = p.text, fontSize = PebbleFont.secondary, maxLines = 2, overflow = TextOverflow.Ellipsis)
                }
            },
            actions = {
                TextButton(onClick = { onOpenDesktop(store.activeDesktopTarget.target, botId) }, contentPadding = PaddingValues(horizontal = 6.dp)) {
                    Text(store.t("desktopShort"), fontSize = PebbleFont.secondary, color = p.accent, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                }
                TextButton(onClick = { scope.launch { runCatching { store.setActiveDesktopTarget("local") } } }, contentPadding = PaddingValues(horizontal = 6.dp)) {
                    Text(store.t("switchBackLocal"), fontSize = PebbleFont.secondary, color = p.accent, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                }
            },
        )
    }
    if (!inDesktopSidebar && store.effectiveOfflinePrimaryHosts.isNotEmpty()) {
        Column(modifier = Modifier.fillMaxWidth().background(p.card).padding(horizontal = 16.dp, vertical = 8.dp)) {
            PrimaryHostOfflineBanner(store = store, embeddedInCard = true)
        }
    }
    if (!inDesktopSidebar && store.systemAlerts.isNotEmpty()) {
        Column(modifier = Modifier.fillMaxWidth().background(p.card).padding(horizontal = 16.dp, vertical = 8.dp)) {
            SystemAlertsBanner(store = store, embeddedInCard = true, onOpenAlert = onOpenSystemAlert)
        }
    }
    if (!inDesktopSidebar && store.activeTravelTimezoneChange != null) {
        Column(modifier = Modifier.fillMaxWidth().background(p.card).padding(horizontal = 16.dp, vertical = 10.dp)) {
            TravelTimezoneBanner(store = store, embeddedInCard = true)
        }
    }
    val to = selectChatBannerTakeover(store.takeovers, botId)
    if (to != null) {
        val matchedTask = to.taskId?.takeIf { it.isNotBlank() }?.let { tid ->
            to.botId?.let { bid -> store.tasks[bid]?.firstOrNull { it.id == tid } }
                ?: store.tasks.values.firstNotNullOfOrNull { list -> list.firstOrNull { it.id == tid } }
        }
        val takeoverTarget = StageStateOps.resolveTakeoverTarget(to, matchedTask)
        val deviceName = StageStateOps.resolveTakeoverDeviceName(
            takeover = to,
            task = matchedTask,
            desktopTargets = store.desktopTargets,
            nodes = store.nodes,
            selfDeviceName = store.effectiveSelfDeviceName,
        )
        val isCompactTakeover = compact || inDesktopSidebar
        var expanded by remember(to.id, botId) { mutableStateOf(false) }
        val model = resolveChatTakeoverBannerModel(
            titleBase = store.t("takeoverTitle"),
            deviceName = deviceName,
            botName = to.botName,
            takeoverBotId = to.botId,
            activeBotId = botId,
            reason = to.reason,
            compact = isCompactTakeover,
            expanded = expanded,
        )
        val iconSize = scaledIconDp(16.dp)
        Column(modifier = Modifier.fillMaxWidth().background(p.card)) {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(horizontal = 12.dp, vertical = 4.dp),
                verticalArrangement = Arrangement.spacedBy(4.dp),
            ) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    val toggleLabel = store.t(if (model.showExpandedDetails) "collapse" else "expand")
                    Row(
                        modifier = Modifier
                            .weight(1f)
                            .heightIn(min = 48.dp)
                            .clip(RoundedCornerShape(8.dp))
                            .then(
                                if (model.canExpand) {
                                    Modifier.clickable(
                                        role = Role.Button,
                                        onClickLabel = toggleLabel,
                                    ) { expanded = !expanded }
                                } else {
                                    Modifier
                                },
                            )
                            .padding(horizontal = 4.dp, vertical = 4.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        Icon(
                            painter = painterResource(PebbleIcons.PanTool),
                            contentDescription = null,
                            tint = p.busyInk,
                            modifier = Modifier.size(iconSize),
                        )
                        Text(
                            text = model.headerTitle,
                            color = p.text,
                            fontSize = PebbleFont.secondary,
                            fontWeight = FontWeight.SemiBold,
                            maxLines = if (model.showExpandedDetails) Int.MAX_VALUE else 1,
                            overflow = if (model.showExpandedDetails) TextOverflow.Clip else TextOverflow.Ellipsis,
                            modifier = Modifier.weight(1f, fill = false),
                        )
                        if (model.canExpand) {
                            Icon(
                                painter = painterResource(if (model.showExpandedDetails) PebbleIcons.ExpandLess else PebbleIcons.ExpandMore),
                                contentDescription = null,
                                tint = p.mute,
                                modifier = Modifier.size(iconSize),
                            )
                        }
                    }
                    if (model.showHeaderActions) {
                        Row(
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(6.dp),
                        ) {
                            if (model.showHeaderCancel) {
                                TextButton(
                                    onClick = { expanded = false; scope.launch { runCatching { store.cancelTakeover(to.id) } } },
                                    modifier = Modifier.heightIn(min = 48.dp),
                                    contentPadding = PaddingValues(horizontal = 8.dp),
                                ) {
                                    Text(store.t("cancel"), fontSize = PebbleFont.secondary, color = p.text2, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                                }
                            }
                            OutlinedButton(
                                onClick = { scope.launch { runCatching { store.resolveTakeover(to.id) } } },
                                contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
                            ) {
                                Text(store.t("resumeShort"), fontSize = PebbleFont.secondary, color = p.text, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                            }
                            Button(
                                onClick = { onOpenDesktop(takeoverTarget, to.botId) },
                                colors = ButtonDefaults.buttonColors(containerColor = p.busy, contentColor = p.onBusy),
                                contentPadding = PaddingValues(horizontal = 12.dp, vertical = 4.dp),
                            ) {
                                Text(store.t("subBotHandleAction"), fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                            }
                        }
                    }
                }
                if (model.showExpandedDetails) {
                    if (model.showExpandedDeviceInfo || model.showReason) {
                        Column(
                            modifier = Modifier
                                .fillMaxWidth()
                                .padding(
                                    start = if (isCompactTakeover) 4.dp else iconSize + 10.dp,
                                    end = 4.dp,
                                    bottom = if (model.showExpandedActions) 2.dp else 4.dp,
                                ),
                            verticalArrangement = Arrangement.spacedBy(4.dp),
                        ) {
                            if (model.showExpandedDeviceInfo) {
                                Text(
                                    text = model.deviceInfo,
                                    color = p.text2,
                                    fontSize = PebbleFont.caption,
                                    fontWeight = FontWeight.SemiBold,
                                )
                            }
                            if (model.showReason) {
                                Text(
                                    text = model.reason,
                                    color = p.text2,
                                    fontSize = PebbleFont.secondary,
                                    lineHeight = PebbleFont.secondary * 1.4f,
                                )
                            }
                        }
                    }
                    if (model.showExpandedActions) {
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .padding(top = 2.dp, bottom = 2.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(6.dp, Alignment.End),
                        ) {
                            TextButton(
                                onClick = { expanded = false; scope.launch { runCatching { store.cancelTakeover(to.id) } } },
                                modifier = Modifier.heightIn(min = 48.dp),
                                contentPadding = PaddingValues(horizontal = 8.dp),
                            ) {
                                Text(store.t("cancel"), fontSize = PebbleFont.secondary, color = p.text2, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                            }
                            OutlinedButton(
                                onClick = { scope.launch { runCatching { store.resolveTakeover(to.id) } } },
                                contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
                            ) {
                                Text(store.t("resumeShort"), fontSize = PebbleFont.secondary, color = p.text, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                            }
                            Button(
                                onClick = { onOpenDesktop(takeoverTarget, to.botId) },
                                colors = ButtonDefaults.buttonColors(containerColor = p.busy, contentColor = p.onBusy),
                                contentPadding = PaddingValues(horizontal = 12.dp, vertical = 4.dp),
                            ) {
                                Text(store.t("subBotHandleAction"), fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                            }
                        }
                    }
                }
            }
            HorizontalDivider(thickness = 0.5.dp, color = p.s2)
        }
    }
}
