package ai.pebble.android.ui.settings

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.Icon
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.BatchHarnessInstallStatus
import ai.pebble.android.data.HarnessInfo
import ai.pebble.android.data.MeshPeerItem
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.SetupTaskStatus
import ai.pebble.android.data.errText
import ai.pebble.android.ui.theme.CardDivider
import ai.pebble.android.ui.theme.LoadingContent
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.SectionCard
import ai.pebble.android.ui.theme.SectionFooter
import ai.pebble.android.ui.theme.SectionHeader
import ai.pebble.android.ui.theme.TagPill
import ai.pebble.android.ui.theme.copyToClipboard
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun DeviceHarnessesCard(
    store: PebbleStore,
    peers: List<MeshPeerItem>,
    selectedScope: String,
    onScopeChange: (String) -> Unit,
    onOpenDesktop: (String) -> Unit,
    onError: (String) -> Unit,
    onSaved: (String) -> Unit,
) {
    val p = LocalPalette.current
    val context = LocalContext.current
    val scope = rememberCoroutineScope()

    val execPeers = remember(peers) { peers.filter { it.scheduleMode != "client_only" } }
    val onlineExecPeers = remember(execPeers) { execPeers.filter { it.online } }
    val manageableOnlinePeers = remember(execPeers) {
        execPeers.filter { it.online && (it.isSelf || it.sourceKind == "host") }
    }
    val isMultiDevice = execPeers.size >= 2
    val effectiveScope = remember(isMultiDevice, execPeers, selectedScope) {
        when {
            !isMultiDevice -> execPeers.firstOrNull()?.id ?: "self"
            selectedScope == "all" -> "all"
            execPeers.any { it.id == selectedScope } -> selectedScope
            else -> "all"
        }
    }
    val activePeer = remember(effectiveScope, execPeers) {
        if (effectiveScope == "all") null else execPeers.firstOrNull { it.id == effectiveScope }
    }
    val isRemotePeer = activePeer != null && !activePeer.isSelf
    val remoteUnsupported = isRemotePeer && activePeer?.sourceKind != "host"
    val remoteOffline = isRemotePeer && activePeer?.online == false
    val canOpenPeerDesktop = isRemotePeer &&
        activePeer?.desktopTarget?.isNotBlank() == true &&
        activePeer.online &&
        activePeer.compatStatus != "incompatible" &&
        activePeer.allowPeerControl

    var remoteHarnesses by remember { mutableStateOf<List<HarnessInfo>?>(null) }
    var loadingPeer by remember { mutableStateOf(false) }
    var peerErr by remember { mutableStateOf("") }
    var rechecking by remember { mutableStateOf(false) }
    var moreEnginesOpen by remember { mutableStateOf(false) }
    var expandedInstall by remember { mutableStateOf(setOf<String>()) }
    val installTasks = remember { mutableStateMapOf<String, SetupTaskStatus>() }
    val loginTasks = remember { mutableStateMapOf<String, SetupTaskStatus>() }
    val batchTasks = remember { mutableStateMapOf<String, BatchHarnessInstallStatus>() }
    val pollJobs = remember { mutableMapOf<String, Job>() }
    var copiedKey by remember { mutableStateOf("") }

    DisposableEffect(Unit) {
        onDispose {
            pollJobs.values.forEach { it.cancel() }
            pollJobs.clear()
        }
    }

    suspend fun loadRemote(peerId: String, fresh: Boolean) {
        loadingPeer = true
        peerErr = ""
        try {
            val resp = store.loadPeerHarnesses(peerId = peerId, fresh = fresh)
            remoteHarnesses = resp.harnesses
        } catch (e: Throwable) {
            if (e !is CancellationException) {
                peerErr = errText(e, store.t("opFailed"))
                remoteHarnesses = null
            }
        } finally {
            loadingPeer = false
        }
    }

    LaunchedEffect(store.isConnected, effectiveScope, activePeer?.online) {
        peerErr = ""
        if (store.isConnected && store.settings == null) {
            runCatching { store.loadSettings() }
        }
        if (!store.isConnected || !isRemotePeer || activePeer == null || remoteOffline || remoteUnsupported) {
            remoteHarnesses = null
            return@LaunchedEffect
        }
        loadRemote(activePeer.id, fresh = false)
    }

    val baseHarnesses = settingsHarnessList(store)
    val activeSingleHarnesses = remember(isRemotePeer, baseHarnesses, remoteHarnesses, activePeer) {
        if (!isRemotePeer) {
            baseHarnesses
        } else if (remoteHarnesses != null) {
            remoteHarnesses.orEmpty()
        } else if (activePeer != null) {
            val known = activePeer.harnesses.orEmpty().map { it.lowercase() }.toSet()
            baseHarnesses.map { h ->
                val isInst = h.id.lowercase() in known
                h.copy(installed = isInst, authStatus = if (isInst) "ready" else "unknown")
            }
        } else {
            emptyList()
        }
    }

    fun taskKey(scopeId: String, id: String) = "$scopeId:$id"

    fun otherReadyPeerNames(harnessId: String): List<String> {
        val base = baseHarnesses.firstOrNull { it.id == harnessId } ?: return emptyList()
        return base.meshReadyPeers.orEmpty()
            .filter { peer ->
                if (!peer.online) return@filter false
                if (!isRemotePeer && peer.isSelf) return@filter false
                if (activePeer != null && peer.id.equals(activePeer.id, ignoreCase = true)) return@filter false
                true
            }
            .map { it.name }
    }

    fun batchStateLabel(state: String): String = when (state) {
        "running" -> store.t("engineInstalling")
        "done" -> store.t("engineStateDone")
        "already_installed" -> store.t("engineStateAlreadyInstalled")
        "offline" -> store.t("engineStateOffline")
        "unsupported" -> store.t("engineStateUnsupported")
        "error" -> store.t("failed")
        else -> state
    }

    fun startBatchInstall(id: String) {
        onError("")
        onSaved("")
        peerErr = ""
        val key = "batch:$id"
        pollJobs[key]?.cancel()
        pollJobs[key] = scope.launch {
            try {
                var st = store.startHarnessInstallAll(id)
                batchTasks[id] = st
                while (st.results.any { it.state == "running" }) {
                    delay(1500)
                    st = store.getHarnessInstallAllStatus(id)
                    batchTasks[id] = st
                }
                store.resetModelsCache()
                runCatching { store.loadSettings(fresh = true) }
                val label = baseHarnesses.firstOrNull { it.id == id }?.title ?: id
                onSaved(store.t("engineInstallAllDone", mapOf("label" to label)))
            } catch (e: Throwable) {
                if (e !is CancellationException) {
                    onError(errText(e, store.t("opFailed")))
                }
            }
        }
    }

    fun startSingleLogin(id: String) {
        onError("")
        onSaved("")
        peerErr = ""
        val peerId = if (isRemotePeer) activePeer?.id else null
        val scopeId = effectiveScope
        val mKey = taskKey(scopeId, id)
        val pKey = "login:$mKey"
        pollJobs[pKey]?.cancel()
        pollJobs[pKey] = scope.launch {
            try {
                var st = store.startHarnessLogin(id, peerId = peerId)
                loginTasks[mKey] = st
                if (peerId == null) {
                    st.loginUrl?.takeIf { it.isNotEmpty() }?.let { url ->
                        ai.pebble.android.data.openExternalHttpUrl(context, url)
                    }
                }
                while (st.state == "running" && st.authStatus != "ready") {
                    delay(1400)
                    st = store.getHarnessLoginStatus(id, peerId = peerId)
                    loginTasks[mKey] = st
                }
                if (st.state == "done" || st.authStatus == "ready") {
                    store.resetModelsCache()
                    if (peerId != null) loadRemote(peerId, fresh = true)
                    runCatching { store.loadSettings(fresh = true) }
                    onSaved(store.t("engineLoginConfirmed"))
                } else if (st.state == "error" && !st.error.isNullOrEmpty()) {
                    onError(st.error)
                }
            } catch (e: Throwable) {
                if (e !is CancellationException) {
                    onError(errText(e, store.t("opFailed")))
                }
            }
        }
    }

    fun startSingleInstall(id: String) {
        onError("")
        onSaved("")
        peerErr = ""
        val peerId = if (isRemotePeer) activePeer?.id else null
        val scopeId = effectiveScope
        val mKey = taskKey(scopeId, id)
        val pKey = "install:$mKey"
        pollJobs[pKey]?.cancel()
        pollJobs[pKey] = scope.launch {
            try {
                var st = store.startHarnessInstall(id, peerId = peerId)
                installTasks[mKey] = st
                while (st.state == "running") {
                    delay(1200)
                    st = store.getHarnessInstallStatus(id, peerId = peerId)
                    installTasks[mKey] = st
                }
                if (st.state == "done") {
                    store.resetModelsCache()
                    if (peerId != null) loadRemote(peerId, fresh = true)
                    val fresh = store.loadSettings(fresh = true)
                    val h = fresh.harnesses?.firstOrNull { it.id == id }
                    onSaved(store.t("engineInstallDone", mapOf("label" to (h?.title ?: id))))
                    if (peerId == null && h?.requiresLogin == true && h.authStatus == "needs_login") {
                        startSingleLogin(id)
                    }
                } else if (st.state == "error") {
                    expandedInstall = expandedInstall + id
                }
            } catch (e: Throwable) {
                if (e !is CancellationException) {
                    expandedInstall = expandedInstall + id
                    onError(errText(e, store.t("opFailed")))
                }
            }
        }
    }

    @Composable
    fun ManualInstallBlock(h: HarnessInfo, errMsg: String?) {
        val cmd = h.install?.command.orEmpty().trim()
        val urlStr = h.install?.url.orEmpty().trim()
        Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
            if (!errMsg.isNullOrEmpty()) {
                Text(errMsg, color = p.danger, fontSize = PebbleFont.caption)
            }
            val shownCmd = cmd.ifEmpty { store.t("engineManualHint", mapOf("name" to h.title)) }
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Text(
                    text = shownCmd,
                    color = p.text2,
                    fontSize = PebbleFont.caption,
                    fontFamily = MonoFont,
                    modifier = Modifier.weight(1f),
                )
                if (cmd.isNotEmpty()) {
                    OutlinedButton(
                        onClick = {
                            copyToClipboard(context, cmd)
                            copiedKey = "eng-inst-${h.id}"
                            scope.launch {
                                delay(1200)
                                if (copiedKey == "eng-inst-${h.id}") copiedKey = ""
                            }
                        },
                        contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
                    ) {
                        Text(
                            text = if (copiedKey == "eng-inst-${h.id}") store.t("copied") else store.t("copy"),
                            color = p.text,
                            fontSize = PebbleFont.caption,
                        )
                    }
                }
            }
            if (urlStr.isNotEmpty()) {
                TextButton(
                    onClick = { ai.pebble.android.data.openExternalHttpUrl(context, urlStr) },
                    contentPadding = PaddingValues(horizontal = 4.dp, vertical = 2.dp),
                ) {
                    Text(store.t("engineViewDocs"), color = p.accent, fontSize = PebbleFont.secondary)
                }
            }
        }
    }

    @Composable
    fun AllDevicesRow(h: HarnessInfo) {
        val installedPeers = h.meshInstalledPeers.orEmpty()
        val readyPeers = h.meshReadyPeers.orEmpty().filter { it.online }
        val installedIds = installedPeers.map { it.id.lowercase() }.toSet()
        val missingOnline = manageableOnlinePeers.filter { it.id.lowercase() !in installedIds }
        val batch = batchTasks[h.id]
        val running = batch?.results?.any { it.state == "running" } == true
        val isExpanded = h.id in expandedInstall

        val coverageText = if (installedPeers.isNotEmpty()) {
            val countStr = store.t(
                "engineCoverageCount",
                mapOf("installed" to installedPeers.size, "total" to execPeers.size),
            )
            val names = readyPeers.joinToString(", ") { it.name }
            if (names.isEmpty()) countStr else "$countStr · $names"
        } else {
            h.summary?.takeIf { it.isNotEmpty() } ?: store.t("notInstalled")
        }

        val btnTitle = when {
            running -> store.t("engineInstallAllRunning")
            installedPeers.isNotEmpty() && missingOnline.size < manageableOnlinePeers.size ->
                store.t("engineInstallRemainingBtn", mapOf("n" to missingOnline.size))
            else -> store.t("engineInstallAllBtn")
        }

        Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Box(
                    modifier = Modifier
                        .size(7.dp)
                        .clip(CircleShape)
                        .background(
                            when {
                                readyPeers.isNotEmpty() -> p.sageInk
                                installedPeers.isNotEmpty() -> p.danger
                                else -> p.mute.copy(alpha = 0.45f)
                            },
                        ),
                )
                Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    Text(
                        text = h.title,
                        color = p.text,
                        fontSize = PebbleFont.body,
                        fontWeight = FontWeight.SemiBold,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                    Text(
                        text = coverageText,
                        color = p.mute,
                        fontSize = PebbleFont.caption,
                        maxLines = 2,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
                if (h.canAutoInstall == true && missingOnline.isNotEmpty()) {
                    Button(
                        onClick = { startBatchInstall(h.id) },
                        enabled = !running,
                        colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp),
                    ) {
                        if (running) {
                            CircularProgressIndicator(modifier = Modifier.size(14.dp), strokeWidth = 2.dp, color = p.onAccent)
                            Spacer(Modifier.width(6.dp))
                        }
                        Text(btnTitle, fontSize = PebbleFont.secondary)
                    }
                } else if (h.canAutoInstall != true && missingOnline.isNotEmpty()) {
                    OutlinedButton(
                        onClick = {
                            expandedInstall = if (isExpanded) expandedInstall - h.id else expandedInstall + h.id
                        },
                        contentPadding = PaddingValues(horizontal = 10.dp, vertical = 6.dp),
                    ) {
                        Text(
                            text = if (isExpanded) store.t("collapse") else store.t("engineManualInstall"),
                            color = p.text,
                            fontSize = PebbleFont.secondary,
                        )
                    }
                }
            }

            if (batch != null && batch.results.isNotEmpty()) {
                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .clip(RoundedCornerShape(10.dp))
                        .background(p.s1)
                        .padding(10.dp),
                    verticalArrangement = Arrangement.spacedBy(4.dp),
                ) {
                    batch.results.forEach { item ->
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            Text(
                                text = item.peerName,
                                color = p.text,
                                fontSize = PebbleFont.caption,
                                fontWeight = FontWeight.SemiBold,
                            )
                            val stateText = if (!item.error.isNullOrEmpty()) {
                                "${batchStateLabel(item.state)} · ${item.error}"
                            } else {
                                batchStateLabel(item.state)
                            }
                            Text(
                                text = stateText,
                                color = when (item.state) {
                                    "done", "already_installed" -> p.sageInk
                                    "error" -> p.danger
                                    else -> p.text2
                                },
                                fontSize = PebbleFont.caption,
                                textAlign = TextAlign.End,
                                maxLines = 2,
                                overflow = TextOverflow.Ellipsis,
                                modifier = Modifier.weight(1f),
                            )
                        }
                    }
                }
            }

            if (isExpanded) {
                ManualInstallBlock(h, errMsg = null)
            }
        }
    }

    @Composable
    fun SingleInstalledRow(h: HarnessInfo) {
        val mKey = taskKey(effectiveScope, h.id)
        val loginTask = loginTasks[mKey]
        val loggingIn = loginTask?.state == "running"
        val needsLogin = h.requiresLogin == true && h.authStatus != "ready"
        val authReady = h.authStatus == "ready"
        val otherPeers = otherReadyPeerNames(h.id)
        val baseSub = h.summary?.takeIf { it.isNotEmpty() } ?: if (authReady) store.t("engineReady") else h.id
        val subText = if (otherPeers.isEmpty()) {
            baseSub
        } else {
            "$baseSub · ${store.t("engineAlsoOnPeers", mapOf("peers" to otherPeers.joinToString(", ")))}"
        }

        Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Box(
                    modifier = Modifier
                        .size(7.dp)
                        .clip(CircleShape)
                        .background(if (authReady) p.sageInk else if (needsLogin) p.danger else p.mute.copy(alpha = 0.45f)),
                )
                Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                        Text(
                            text = h.title,
                            color = p.text,
                            fontSize = PebbleFont.body,
                            fontWeight = FontWeight.SemiBold,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                        if (needsLogin) {
                            TagPill(store.t("engineNeedsLogin"), p.pink, p.pinkInk)
                        }
                    }
                    Text(
                        text = subText,
                        color = p.mute,
                        fontSize = PebbleFont.caption,
                        maxLines = 2,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
                if (needsLogin && !remoteOffline && !remoteUnsupported) {
                    if (canOpenPeerDesktop && !activePeer?.desktopTarget.isNullOrBlank()) {
                        Button(
                            onClick = { onOpenDesktop(activePeer.desktopTarget) },
                            colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                            contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp),
                        ) {
                            Text(store.t("engineLoginViaDesktop"), fontSize = PebbleFont.secondary)
                        }
                    } else {
                        Button(
                            onClick = { startSingleLogin(h.id) },
                            enabled = !loggingIn,
                            colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                            contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp),
                        ) {
                            if (loggingIn) {
                                CircularProgressIndicator(modifier = Modifier.size(14.dp), strokeWidth = 2.dp, color = p.onAccent)
                                Spacer(Modifier.width(6.dp))
                            }
                            Text(store.t(if (loggingIn) "engineLoggingIn" else "engineLoginBtn"), fontSize = PebbleFont.secondary)
                        }
                    }
                }
            }

            if (loggingIn) {
                FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    loginTask?.loginUrl?.takeIf { it.isNotEmpty() }?.let { url ->
                        OutlinedButton(
                            onClick = { ai.pebble.android.data.openExternalHttpUrl(context, url) },
                            contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
                        ) {
                            Text(store.t("engineOpenLogin"), color = p.text, fontSize = PebbleFont.secondary)
                        }
                    }
                    OutlinedButton(
                        onClick = {
                            val peerId = if (isRemotePeer) activePeer?.id else null
                            scope.launch {
                                runCatching { store.getHarnessLoginStatus(h.id, peerId = peerId) }.onSuccess { st ->
                                    loginTasks[mKey] = st
                                    if (st.state == "done" || st.authStatus == "ready") {
                                        store.resetModelsCache()
                                        if (peerId != null) loadRemote(peerId, fresh = true)
                                        runCatching { store.loadSettings(fresh = true) }
                                        onSaved(store.t("engineLoginConfirmed"))
                                    }
                                }
                            }
                        },
                        contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
                    ) {
                        Text(store.t("engineCheckLogin"), color = p.text, fontSize = PebbleFont.secondary)
                    }
                }
            }

            if (loginTask?.state == "error" && !loginTask.error.isNullOrEmpty()) {
                Text(loginTask.error, color = p.danger, fontSize = PebbleFont.caption)
            }
        }
    }

    @Composable
    fun SingleUninstalledRow(h: HarnessInfo) {
        val mKey = taskKey(effectiveScope, h.id)
        val task = installTasks[mKey]
        val installing = task?.state == "running"
        val isExpanded = h.id in expandedInstall
        val readyOthers = otherReadyPeerNames(h.id)
        val baseSub = h.summary?.takeIf { it.isNotEmpty() } ?: store.t("notInstalled")
        val subText = if (readyOthers.isEmpty()) {
            baseSub
        } else {
            "$baseSub · ${store.t("engineReadyOnPeers", mapOf("peers" to readyOthers.joinToString(", ")))}"
        }
        val canInstallHere = h.canAutoInstall == true && !remoteOffline && !remoteUnsupported

        Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    Text(h.title, color = p.text, fontSize = PebbleFont.body, fontWeight = FontWeight.SemiBold)
                    Text(subText, color = p.mute, fontSize = PebbleFont.caption, maxLines = 2, overflow = TextOverflow.Ellipsis)
                }
                if (canInstallHere) {
                    Button(
                        onClick = { startSingleInstall(h.id) },
                        enabled = !installing,
                        colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp),
                    ) {
                        if (installing) {
                            CircularProgressIndicator(modifier = Modifier.size(14.dp), strokeWidth = 2.dp, color = p.onAccent)
                            Spacer(Modifier.width(6.dp))
                        }
                        Text(store.t(if (installing) "engineInstalling" else "engineInstallBtn"), fontSize = PebbleFont.secondary)
                    }
                } else {
                    OutlinedButton(
                        onClick = {
                            expandedInstall = if (isExpanded) expandedInstall - h.id else expandedInstall + h.id
                        },
                        contentPadding = PaddingValues(horizontal = 10.dp, vertical = 6.dp),
                    ) {
                        Text(
                            text = if (isExpanded) store.t("collapse") else store.t("engineManualInstall"),
                            color = p.text,
                            fontSize = PebbleFont.secondary,
                        )
                    }
                }
            }

            if (isExpanded || task?.state == "error") {
                ManualInstallBlock(h, errMsg = task?.error)
            }
        }
    }

    SectionHeader(
        title = store.t("enginesTitle"),
        trailing = {
            TextButton(
                onClick = {
                    rechecking = true
                    onError("")
                    onSaved("")
                    peerErr = ""
                    scope.launch {
                        try {
                            if (isRemotePeer && activePeer != null && !remoteOffline && !remoteUnsupported) {
                                loadRemote(activePeer.id, fresh = true)
                            }
                            store.loadSettings(fresh = true)
                            store.resetModelsCache()
                            onSaved(store.t("ubRecheckDone"))
                        } catch (e: Throwable) {
                            onError(errText(e, store.t("opFailed")))
                        } finally {
                            rechecking = false
                        }
                    }
                },
                enabled = !rechecking && !remoteOffline,
                contentPadding = PaddingValues(horizontal = 8.dp, vertical = 2.dp),
            ) {
                LoadingContent(loading = rechecking, color = p.accent) {
                    Text(store.t("enginesRecheck"), color = p.accent, fontSize = PebbleFont.secondary)
                }
            }
        },
    )

    SectionCard {
        Column(
            modifier = Modifier.padding(14.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            if (isMultiDevice) {
                var scopeOpen by remember { mutableStateOf(false) }
                val currentLabel = if (effectiveScope == "all") {
                    store.t("engineAllDevicesScope", mapOf("n" to onlineExecPeers.size))
                } else {
                    activePeer?.let { peer ->
                        val tags = listOfNotNull(
                            if (peer.isSelf) store.t("meshThisDeviceBadge") else null,
                            if (!peer.online) store.t("offline") else null,
                        ).joinToString(" · ")
                        if (tags.isEmpty()) peer.name else "${peer.name} ($tags)"
                    } ?: effectiveScope
                }
                Box {
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .heightIn(min = 48.dp)
                            .clip(PebbleDimens.rowShape)
                            .clickable { scopeOpen = true }
                            .padding(vertical = 6.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Text(store.t("engineTargetDeviceLabel"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                        Text(
                            text = currentLabel,
                            color = p.text2,
                            fontSize = PebbleFont.secondary,
                            fontWeight = FontWeight.Medium,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                        Icon(
                            painter = painterResource(PebbleIcons.ExpandMore),
                            contentDescription = null,
                            tint = p.mute,
                            modifier = Modifier.size(16.dp),
                        )
                    }
                    DropdownMenu(expanded = scopeOpen, onDismissRequest = { scopeOpen = false }) {
                        DropdownMenuItem(
                            text = { Text(store.t("engineAllDevicesScope", mapOf("n" to onlineExecPeers.size)), fontSize = PebbleFont.body) },
                            onClick = {
                                scopeOpen = false
                                onScopeChange("all")
                            },
                        )
                        execPeers.forEach { peer ->
                            val tags = listOfNotNull(
                                if (peer.isSelf) store.t("meshThisDeviceBadge") else null,
                                if (!peer.online) store.t("offline") else null,
                            ).joinToString(" · ")
                            val label = if (tags.isEmpty()) peer.name else "${peer.name} ($tags)"
                            DropdownMenuItem(
                                text = { Text(label, fontSize = PebbleFont.body) },
                                onClick = {
                                    scopeOpen = false
                                    onScopeChange(peer.id)
                                },
                            )
                        }
                    }
                }
                CardDivider()
            }

            if (remoteOffline) {
                Text(store.t("engineDeviceOfflineHint"), color = p.mute, fontSize = PebbleFont.caption)
            } else if (remoteUnsupported) {
                Text(store.t("engineDeviceUnsupportedHint"), color = p.mute, fontSize = PebbleFont.caption)
            }
            if (peerErr.isNotEmpty()) {
                Text(peerErr, color = p.danger, fontSize = PebbleFont.caption)
            }

            if (loadingPeer) {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    CircularProgressIndicator(modifier = Modifier.size(16.dp), strokeWidth = 2.dp, color = p.accent)
                    Text(store.t("loading"), color = p.mute, fontSize = PebbleFont.secondary)
                }
            } else if (effectiveScope == "all") {
                val installedAny = baseHarnesses.filter { !it.meshInstalledPeers.isNullOrEmpty() }
                val uninstalledAll = baseHarnesses.filter { it.meshInstalledPeers.isNullOrEmpty() }
                if (installedAny.isEmpty()) {
                    Text(store.t("engineNoInstalled"), color = p.mute, fontSize = PebbleFont.secondary)
                    uninstalledAll.forEachIndexed { idx, h ->
                        if (idx > 0) CardDivider()
                        AllDevicesRow(h)
                    }
                } else {
                    installedAny.forEachIndexed { idx, h ->
                        if (idx > 0) CardDivider()
                        AllDevicesRow(h)
                    }
                    if (uninstalledAll.isNotEmpty()) {
                        CardDivider()
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .heightIn(min = 48.dp)
                                .clip(PebbleDimens.rowShape)
                                .clickable { moreEnginesOpen = !moreEnginesOpen }
                                .padding(vertical = 4.dp),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Text(
                                text = store.t("enginesMoreAvailable", mapOf("n" to uninstalledAll.size)),
                                color = p.text2,
                                fontSize = PebbleFont.secondary,
                                fontWeight = FontWeight.Medium,
                                modifier = Modifier.weight(1f),
                            )
                            Icon(
                                painter = painterResource(if (moreEnginesOpen) PebbleIcons.ExpandLess else PebbleIcons.ExpandMore),
                                contentDescription = null,
                                tint = p.mute,
                                modifier = Modifier.size(18.dp),
                            )
                        }
                        AnimatedVisibility(visible = moreEnginesOpen) {
                            Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
                                uninstalledAll.forEachIndexed { idx, h ->
                                    if (idx > 0) CardDivider()
                                    AllDevicesRow(h)
                                }
                            }
                        }
                    }
                }
            } else {
                val installed = activeSingleHarnesses.filter { it.installed == true }
                val uninstalled = activeSingleHarnesses.filter { it.installed != true }
                if (installed.isEmpty()) {
                    Text(store.t("engineNoInstalled"), color = p.mute, fontSize = PebbleFont.secondary)
                    uninstalled.forEachIndexed { idx, h ->
                        if (idx > 0) CardDivider()
                        SingleUninstalledRow(h)
                    }
                } else {
                    installed.forEachIndexed { idx, h ->
                        if (idx > 0) CardDivider()
                        SingleInstalledRow(h)
                    }
                    if (uninstalled.isNotEmpty()) {
                        CardDivider()
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .heightIn(min = 48.dp)
                                .clip(PebbleDimens.rowShape)
                                .clickable { moreEnginesOpen = !moreEnginesOpen }
                                .padding(vertical = 4.dp),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Text(
                                text = store.t("enginesMoreAvailable", mapOf("n" to uninstalled.size)),
                                color = p.text2,
                                fontSize = PebbleFont.secondary,
                                fontWeight = FontWeight.Medium,
                                modifier = Modifier.weight(1f),
                            )
                            Icon(
                                painter = painterResource(if (moreEnginesOpen) PebbleIcons.ExpandLess else PebbleIcons.ExpandMore),
                                contentDescription = null,
                                tint = p.mute,
                                modifier = Modifier.size(18.dp),
                            )
                        }
                        AnimatedVisibility(visible = moreEnginesOpen) {
                            Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
                                uninstalled.forEachIndexed { idx, h ->
                                    if (idx > 0) CardDivider()
                                    SingleUninstalledRow(h)
                                }
                            }
                        }
                    }
                }
            }
        }
    }
    SectionFooter(store.t("engineMeshOverviewIntro"))
}
