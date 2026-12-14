package ai.pebble.android.ui.settings

import android.graphics.BitmapFactory
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.Image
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
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.FilterQuality
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.ConnState
import ai.pebble.android.data.HubException
import ai.pebble.android.data.MeshInviteRecord
import ai.pebble.android.data.MeshPeerItem
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.buildPairingLink
import ai.pebble.android.data.createMeshInvite
import ai.pebble.android.data.ensureActiveMeshInvite
import ai.pebble.android.data.errText
import ai.pebble.android.data.fetchIntranetServices
import ai.pebble.android.data.fetchMeshInviteQR
import ai.pebble.android.data.maskedPairingLink
import ai.pebble.android.data.setIntranetPortHidden
import ai.pebble.android.data.stripLinkFragment
import ai.pebble.android.data.updateIntranetAllowPeerAccess
import ai.pebble.android.ui.theme.CardDivider
import ai.pebble.android.ui.theme.ConfirmItem
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.PebbleSwitch
import ai.pebble.android.ui.theme.SectionCard
import ai.pebble.android.ui.theme.SectionFooter
import ai.pebble.android.ui.theme.SectionHeader
import ai.pebble.android.ui.theme.StatusIndicator
import ai.pebble.android.ui.theme.TagPill
import ai.pebble.android.ui.theme.copyToClipboard
import ai.pebble.android.ui.theme.pebbleFieldColors
import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun NetworkSettingsTab(
    store: PebbleStore,
    onOpenConnect: () -> Unit,
    onOpenDesktop: (String, String?) -> Unit,
    onOpenBrowser: ((ai.pebble.android.data.IntranetServiceItem) -> Unit)? = null,
    onError: (String) -> Unit,
    onSaved: (String) -> Unit,
    onConfirm: (ConfirmItem) -> Unit,
) {
    val p = LocalPalette.current
    val context = LocalContext.current
    val scope = rememberCoroutineScope()

    var tcTokenIn by remember { mutableStateOf("") }
    var tcTokenVal by remember { mutableStateOf("") }
    var tcTokenShow by remember { mutableStateOf(false) }
    var meshPeers by remember { mutableStateOf<List<MeshPeerItem>>(emptyList()) }
    var harnessScope by remember { mutableStateOf("all") }
    var meshInvite by remember { mutableStateOf<MeshInviteRecord?>(null) }
    var meshInviteQR by remember { mutableStateOf<ByteArray?>(null) }
    var meshInviteBusy by remember { mutableStateOf(false) }
    var meshInviteNowMs by remember { mutableLongStateOf(System.currentTimeMillis()) }
    var meshInvitePairedName by remember { mutableStateOf("") }

    var tsAdvOpen by remember { mutableStateOf(false) }
    var tsHostnameIn by remember { mutableStateOf("") }
    var tsAuthKeyIn by remember { mutableStateOf("") }
    var tsControlUrlIn by remember { mutableStateOf("") }
    var busy by remember { mutableStateOf("") }

    suspend fun ensureMeshInvite(forceNew: Boolean) {
        if (!store.isConnected || meshInviteBusy) return
        meshInviteBusy = true
        onError("")
        try {
            val created = store.ensureActiveMeshInvite(
                requireTailcat = store.tailcat?.state == "ready",
                forceNew = forceNew,
            )
            meshInvite = created
            meshInviteNowMs = System.currentTimeMillis()
            meshInviteQR = store.fetchMeshInviteQR(created)
        } catch (e: Throwable) {
            onError(errText(e, store.t("opFailed")))
        } finally {
            meshInviteBusy = false
        }
    }

    suspend fun loadAll() {
        store.refreshMobileTailscale(includePeers = false)
        if (!store.isConnected) return
        coroutineScope {
            val st = async { runCatching { store.loadSettings() } }
            val ms = async { runCatching { store.refreshMeshStatus() } }
            val n = async { runCatching { store.refreshNodes() } }
            val tc = async { runCatching { store.refreshTailcat() } }
            val ht = async { runCatching { store.refreshHostTailscale() } }
            val cl = async { runCatching { store.refreshClusterStatus() } }
            val cf = async { runCatching { store.refreshSyncConflicts(diff = false) } }
            st.await(); ms.await(); n.await(); tc.await(); ht.await(); cl.await(); cf.await()
        }
        if (tsHostnameIn.isEmpty()) store.hostTailscale?.hostname?.takeIf { it.isNotEmpty() }?.let { tsHostnameIn = it }
        if (tsControlUrlIn.isEmpty()) store.hostTailscale?.controlUrl?.takeIf { it.isNotEmpty() }?.let { tsControlUrlIn = it }
        if (meshInvite == null && !meshInviteBusy) {
            ensureMeshInvite(forceNew = false)
        }
    }

    fun runOp(key: String, failKey: String, op: suspend () -> String?) {
        onError("")
        onSaved("")
        busy = key
        scope.launch {
            try {
                op()?.let(onSaved)
            } catch (e: Throwable) {
                onError(errText(e, store.t(failKey)))
            } finally {
                busy = ""
            }
        }
    }

    fun toggleTokenReveal() {
        if (tcTokenShow) {
            tcTokenShow = false
        } else if (tcTokenVal.isNotEmpty()) {
            tcTokenShow = true
        } else {
            runOp("tc:reveal", "opFailed") {
                val tok = store.revealTailcatToken()
                tcTokenVal = tok
                tcTokenShow = tok.isNotEmpty()
                null
            }
        }
    }

    fun copyFullPairingLink(baseLink: String, busyKey: String) {
        runOp(busyKey, "opFailed") {
            val tok = tcTokenVal.ifEmpty { store.revealTailcatToken() }
            if (tok.isNotEmpty()) tcTokenVal = tok
            val full = buildPairingLink(baseLink, tok)
                ?: throw HubException("copyPairLinkNoToken", isKey = true)
            copyToClipboard(context, full)
            store.t("pairLinkCopied")
        }
    }

    LaunchedEffect(store.activeServerId, store.authToken, store.isConnected) {
        tcTokenVal = ""
        tcTokenShow = false
        loadAll()
    }

    LaunchedEffect(store.tailcat?.state, store.tailcat?.link, store.isConnected) {
        val inv = meshInvite
        if (store.isConnected &&
            store.tailcat?.state == "ready" &&
            inv != null &&
            !inv.effectiveChannels.contains("tailcat") &&
            !meshInviteBusy
        ) {
            ensureMeshInvite(forceNew = true)
        }
    }

    LaunchedEffect(meshInvite?.id) {
        if (meshInvite == null) return@LaunchedEffect
        while (true) {
            meshInviteNowMs = System.currentTimeMillis()
            delay(1000)
        }
    }

    LaunchedEffect(store.lastMeshInviteUsed?.joinedAt) {
        val ev = store.lastMeshInviteUsed ?: return@LaunchedEffect
        meshInvitePairedName = ev.deviceName.trim().ifEmpty { "Device" }
        val inv = meshInvite
        if (inv != null && inv.id == ev.inviteId) {
            if (ev.exhausted || ev.remainingUses <= 0) {
                ensureMeshInvite(forceNew = true)
            } else {
                meshInvite = inv.copy(
                    usedCount = ev.usedCount,
                    maxUses = if (ev.maxUses > 0) ev.maxUses else inv.maxUses,
                )
            }
        }
    }

    LaunchedEffect(store.tailcat?.state, store.hostTailscale?.state, store.isConnected) {
        val tcBusy = store.tailcat?.state == "connecting"
        val tsBusy = store.hostTailscale?.state == "starting" || store.hostTailscale?.state == "needs_login"
        if (!store.isConnected || (!tcBusy && !tsBusy)) return@LaunchedEffect
        while (true) {
            delay(1500)
            if (tcBusy) runCatching { store.refreshTailcat() }
            if (tsBusy) runCatching { store.refreshHostTailscale() }
        }
    }

    val hostColor = when (store.connState) {
        ConnState.CONNECTED -> if (store.online) p.sageInk else p.busyInk
        ConnState.CONNECTING -> p.busyInk
        ConnState.UNAUTHORIZED, ConnState.ERROR -> p.danger
        ConnState.IDLE -> p.mute
    }
    val hostText = when (val s = store.activeServer) {
        null -> store.t("disconnected")
        else -> when (store.connState) {
            ConnState.CONNECTING -> "${s.label} · ${store.t("connectingShort")}"
            ConnState.UNAUTHORIZED -> "${s.label} · ${store.t("needsToken")}"
            ConnState.ERROR -> "${s.label} · ${store.t("connLost")}"
            ConnState.CONNECTED -> if (store.online) s.label else "${s.label} · ${store.t("reconnecting")}"
            ConnState.IDLE -> store.t("disconnected")
        }
    }
    val mobileTsText = when (val t = store.mobileTailscale) {
        null -> store.t("tsNotBound")
        else -> when (t.state) {
            "running" -> t.tailnet ?: store.t("tailcatReady")
            "starting" -> store.t("tsBinding")
            "needs_login" -> store.t("tsNeedsLogin")
            "disabled" -> store.t("tsNotBound")
            else -> t.error?.takeIf { it.isNotEmpty() } ?: store.t("tailcatErr")
        }
    }

    if (store.isConnected) {
        DevicesMatrixCard(
            store = store,
            onOpenDesktop = { onOpenDesktop(it, null) },
            onError = onError,
            onSaved = onSaved,
            onConfirm = onConfirm,
            onPeersUpdated = { meshPeers = it },
            onManageHarnesses = { harnessScope = it },
        )
        DeviceHarnessesCard(
            store = store,
            peers = meshPeers,
            selectedScope = harnessScope,
            onScopeChange = { harnessScope = it },
            onOpenDesktop = { onOpenDesktop(it, null) },
            onError = onError,
            onSaved = onSaved,
        )
        IntranetSettingsSection(
            store = store,
            onOpenBrowser = onOpenBrowser,
            onError = onError,
            onSaved = onSaved,
        )
    }

    SectionHeader(store.t("currentMobileConn"))
    SectionCard {
        Column(
            modifier = Modifier.padding(14.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            val active = store.activeServer
            if (active != null) {
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .clip(PebbleDimens.rowShape)
                        .clickable(onClick = onOpenConnect)
                        .padding(vertical = 4.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Box(modifier = Modifier.size(8.dp).clip(CircleShape).background(hostColor))
                    Text(hostText, color = p.text, fontSize = PebbleFont.body, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f))
                    Text(store.t("switchHost"), color = p.accent, fontSize = PebbleFont.secondary, fontWeight = FontWeight.Medium)
                }
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Text(store.t("connAddr"), color = p.text2, fontSize = PebbleFont.secondary)
                    Text(
                        text = active.address,
                        color = p.text2,
                        fontSize = PebbleFont.secondary,
                        fontFamily = MonoFont,
                        maxLines = 1,
                        overflow = TextOverflow.MiddleEllipsis,
                        textAlign = TextAlign.End,
                        modifier = Modifier.weight(1f),
                    )
                }
                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    StatusIndicator(
                        text = if (store.online) store.t("streamConnected") else store.t("reconnecting"),
                        color = if (store.online) p.sageInk else p.mute,
                    )
                    Text("·", color = p.mute, fontSize = PebbleFont.caption)
                    Text(
                        text = when {
                            store.isTailscale -> store.t("tailscaleE2E")
                            store.isTailcat -> store.t("tailcatE2E")
                            else -> store.t("httpLan")
                        },
                        color = p.text2,
                        fontSize = PebbleFont.caption,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
                if (store.isClientOutdated) {
                    Text(
                        text = store.t(if (store.isClientUpgradeRequired) "clientUpgradeRequired" else "clientUpdateHint"),
                        color = if (store.isClientUpgradeRequired) p.pinkInk else p.text2,
                        fontSize = PebbleFont.secondary,
                    )
                }
            } else {
                Text(store.t("notConnectedHost"), color = p.mute, fontSize = PebbleFont.body)
                Text(
                    text = store.t("manageConn"),
                    color = p.accent,
                    fontSize = PebbleFont.body,
                    fontWeight = FontWeight.Medium,
                    modifier = Modifier.fillMaxWidth().clickable(onClick = onOpenConnect).padding(vertical = 4.dp),
                )
            }

            CardDivider()
            Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                Text(store.t("tsMobileStatus"), color = p.text2, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                Text(
                    text = mobileTsText,
                    color = if (store.mobileTailscale?.state == "running") p.sageInk else p.text2,
                    fontSize = PebbleFont.body,
                )
            }

            if (active != null) {
                CardDivider()
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .clip(PebbleDimens.rowShape)
                        .clickable {
                            val firstTo = store.takeovers.firstOrNull()
                            onOpenDesktop(firstTo?.target ?: "local", firstTo?.botId)
                        }
                        .padding(vertical = 6.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Icon(painterResource(PebbleIcons.DesktopWindows), contentDescription = null, tint = p.accent, modifier = Modifier.size(18.dp))
                    val lbl = if (store.takeovers.isEmpty()) store.t("openHostDesktop") else "${store.t("openHostDesktop")} (${store.takeovers.size})"
                    Text(lbl, color = p.accent, fontSize = PebbleFont.body, fontWeight = FontWeight.Medium)
                }
            }
        }
    }

    if (store.isConnected) {
        val inv = meshInvite
        val expMs = inv?.expiresAtEpochMs
        val remainingSec = if (expMs != null) maxOf(0L, (expMs - meshInviteNowMs) / 1000L).toInt() else 0
        val isExpired = inv != null && expMs != null && remainingSec <= 0
        val tcCurState = store.tailcat?.state ?: "disabled"

        SectionHeader(store.t("meshInviteTitle"))
        SectionCard {
            Column(
                modifier = Modifier.padding(14.dp),
                verticalArrangement = Arrangement.spacedBy(10.dp),
            ) {
                if (inv != null) {
                    QrImageCard(meshInviteQR)

                    FlowRow(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                        verticalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        for (ch in inv.effectiveChannels) {
                            val (label, bg, fg) = when (ch) {
                                "tailcat" -> Triple(store.t("meshInviteChannelTailcat"), p.sage, p.sageInk)
                                "relay" -> Triple(store.t("meshInviteChannelRelay"), p.s2, p.text2)
                                else -> Triple(store.t("meshInviteChannelLan"), p.s2, p.text2)
                            }
                            TagPill(text = label, bg = bg, fg = fg)
                        }
                        if (isExpired) {
                            TagPill(text = store.t("meshInviteExpired"), bg = p.s2, fg = p.danger)
                        } else if (expMs != null) {
                            val mins = remainingSec / 60
                            val secs = remainingSec % 60
                            val timeStr = "%d:%02d".format(mins, secs)
                            TagPill(
                                text = store.t(
                                    "meshInviteCountdown",
                                    mapOf("time" to timeStr, "left" to inv.remainingUses),
                                ),
                                bg = p.s2,
                                fg = p.text2,
                            )
                        }
                    }

                    if (meshInvitePairedName.isNotEmpty()) {
                        Surface(
                            color = p.sage,
                            shape = PebbleDimens.rowShape,
                            modifier = Modifier.fillMaxWidth(),
                        ) {
                            Text(
                                text = store.t("meshInviteJoinedBanner", mapOf("name" to meshInvitePairedName)),
                                color = p.sageInk,
                                fontSize = PebbleFont.secondary,
                                fontWeight = FontWeight.Medium,
                                modifier = Modifier.padding(horizontal = 10.dp, vertical = 6.dp),
                            )
                        }
                    }

                    if (!inv.effectiveChannels.contains("tailcat") && tcCurState != "ready" && tcCurState != "connecting") {
                        Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                            Text(
                                text = store.t("meshInviteLanOnlyHint"),
                                color = p.text2,
                                fontSize = PebbleFont.caption,
                            )
                            OutlinedButton(
                                onClick = {
                                    runOp("tc:toggle", "opFailed") {
                                        val body = mutableMapOf<String, Any?>("enabled" to true)
                                        val tok = tcTokenIn.trim()
                                        if (tok.isNotEmpty()) body["apiToken"] = tok
                                        val res = store.setTailcat(body)
                                        tcTokenIn = ""
                                        res.apiToken?.takeIf { it.isNotEmpty() }?.let { issued ->
                                            tcTokenVal = issued
                                            tcTokenShow = true
                                        }
                                        null
                                    }
                                },
                                enabled = busy != "tc:toggle",
                                contentPadding = PaddingValues(horizontal = 12.dp, vertical = 4.dp),
                            ) {
                                Text(store.t("meshInviteEnableRemote"), color = p.text, fontSize = PebbleFont.secondary)
                            }
                        }
                    }

                    SelectionContainer {
                        Text(
                            text = inv.uri,
                            color = p.text2,
                            fontSize = PebbleFont.caption,
                            fontFamily = MonoFont,
                            maxLines = 2,
                            overflow = TextOverflow.MiddleEllipsis,
                        )
                    }
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(8.dp, Alignment.End),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        OutlinedButton(
                            onClick = { scope.launch { ensureMeshInvite(forceNew = true) } },
                            enabled = !meshInviteBusy,
                        ) {
                            Text(store.t("meshInviteRefresh"), color = p.text, fontSize = PebbleFont.secondary)
                        }
                        Button(
                            onClick = {
                                copyToClipboard(context, inv.uri)
                                onSaved(store.t("meshInviteCopied"))
                            },
                            colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                        ) {
                            Text(store.t("meshInviteCopy"), fontSize = PebbleFont.secondary)
                        }
                    }
                } else {
                    Button(
                        onClick = { scope.launch { ensureMeshInvite(forceNew = false) } },
                        enabled = !meshInviteBusy,
                        colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                    ) {
                        if (meshInviteBusy) {
                            CircularProgressIndicator(modifier = Modifier.size(16.dp), strokeWidth = 2.dp, color = p.onAccent)
                            Spacer(Modifier.size(8.dp))
                        }
                        Text(store.t("meshInviteGenerate"), fontSize = PebbleFont.secondary)
                    }
                }
            }
        }
        SectionFooter(store.t("meshInviteSub"))
    }

    val tcState = store.tailcat?.state ?: "disabled"
    val tcIsOn = tcState == "ready" || tcState == "connecting"
    val hasTok = store.tailcat?.hasToken == true
    val envRef = store.tailcat?.tokenEnvRef.orEmpty()
    val tcStatusPair = when (tcState) {
        "ready" -> store.t("tailcatReady") to p.sageInk
        "connecting" -> store.t("tailcatConnecting") to p.busyInk
        "disabled" -> store.t("tailcatDisabled") to p.text2
        "error" -> (store.tailcat?.error?.takeIf { it.isNotEmpty() } ?: store.t("tailcatErr")) to p.danger
        else -> store.t("tailcatUnknown") to p.text2
    }
    val tcFooter = when (tcState) {
        "ready" -> store.t(if (envRef.isNotEmpty()) "remoteHelpEnvReady" else "remoteHelpReady")
        "connecting" -> store.t("remoteHelpConnecting")
        "error" -> store.tailcat?.error?.takeIf { it.isNotEmpty() } ?: store.t("tailcatErr")
        else -> store.t("remoteHelpOff")
    }

    SectionHeader(store.t("hostRemoteAccess"))
    SectionCard {
        Column(
            modifier = Modifier.padding(14.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Text(store.t("tunnelState"), color = p.text, fontSize = PebbleFont.body)
                Text("·", color = p.mute, fontSize = PebbleFont.body)
                Text(tcStatusPair.first, color = tcStatusPair.second, fontSize = PebbleFont.body, modifier = Modifier.weight(1f), maxLines = 1, overflow = TextOverflow.Ellipsis)
                if (busy == "tc:toggle") {
                    CircularProgressIndicator(modifier = Modifier.size(18.dp), strokeWidth = 2.dp, color = p.accent)
                }
                PebbleSwitch(
                    checked = tcIsOn,
                    enabled = store.isConnected && busy.isEmpty(),
                    onCheckedChange = { next ->
                        if (next) {
                            runOp("tc:toggle", "opFailed") {
                                val body = mutableMapOf<String, Any?>("enabled" to true)
                                val tok = tcTokenIn.trim()
                                if (tok.isNotEmpty()) body["apiToken"] = tok
                                val res = store.setTailcat(body)
                                tcTokenIn = ""
                                res.apiToken?.takeIf { it.isNotEmpty() }?.let { issued ->
                                    tcTokenVal = issued
                                    tcTokenShow = true
                                }
                                null
                            }
                        } else {
                            onConfirm(
                                ConfirmItem(
                                    title = store.t("remoteDisableTitle"),
                                    message = store.t("remoteDisableDesc"),
                                ) {
                                    runOp("tc:toggle", "opFailed") {
                                        store.setTailcat(mapOf("enabled" to false))
                                        null
                                    }
                                },
                            )
                        }
                    },
                )
            }

            if (tcState == "ready") {
                store.tailcat?.link?.takeIf { it.isNotEmpty() }?.let { link ->
                    CardDivider()
                    PairingLinkBlock(
                        store = store,
                        baseLink = link,
                        hasToken = hasTok,
                        envRef = envRef,
                        tokenVal = tcTokenVal,
                        tokenShow = tcTokenShow,
                        busy = busy,
                        busyKey = "tc:copyLink",
                        onToggleReveal = { toggleTokenReveal() },
                        onCopyLink = { copyFullPairingLink(link, "tc:copyLink") },
                    )
                }
            }

            if (!tcIsOn && !hasTok) {
                OutlinedTextField(
                    value = tcTokenIn,
                    onValueChange = { tcTokenIn = it },
                    label = { Text(store.t("accessTokenOptional"), fontSize = PebbleFont.caption) },
                    placeholder = { Text(store.t("accessTokenPh"), fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
                    singleLine = true,
                    textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                    shape = PebbleDimens.rowShape,
                    colors = pebbleFieldColors(),
                    modifier = Modifier.fillMaxWidth(),
                )
            }

            if (hasTok) {
                CardDivider()
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    FlowRow(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                        verticalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        Text(
                            text = store.t(if (envRef.isEmpty()) "accessTokenReusable" else "accessTokenEnv"),
                            color = p.text,
                            fontSize = PebbleFont.body,
                            modifier = Modifier.fillMaxWidth(),
                        )
                        if (envRef.isEmpty()) {
                            OutlinedButton(
                                onClick = { toggleTokenReveal() },
                                enabled = busy != "tc:reveal",
                                contentPadding = PaddingValues(horizontal = 10.dp, vertical = 2.dp),
                            ) {
                                Text(store.t(if (tcTokenShow) "hide" else "show"), fontSize = PebbleFont.caption, color = p.text)
                            }
                            OutlinedButton(
                                onClick = {
                                    runOp("tc:copy", "opFailed") {
                                        val tok = tcTokenVal.ifEmpty { store.revealTailcatToken() }
                                        tcTokenVal = tok
                                        if (tok.isNotEmpty()) {
                                            copyToClipboard(context, tok)
                                            store.t("tokenCopied")
                                        } else {
                                            null
                                        }
                                    }
                                },
                                enabled = busy != "tc:copy",
                                contentPadding = PaddingValues(horizontal = 10.dp, vertical = 2.dp),
                            ) {
                                Text(store.t("copy"), fontSize = PebbleFont.caption, color = p.text)
                            }
                            OutlinedButton(
                                onClick = {
                                    onConfirm(
                                        ConfirmItem(
                                            title = store.t("resetTokenTitle"),
                                            message = store.t("resetTokenDesc"),
                                        ) {
                                            runOp("tc:reset", "opFailed") {
                                                val res = store.setTailcat(mapOf("resetToken" to true))
                                                val issued = res.apiToken.orEmpty()
                                                if (issued.isNotEmpty()) {
                                                    tcTokenVal = issued
                                                    tcTokenShow = true
                                                } else {
                                                    tcTokenVal = ""
                                                    tcTokenShow = false
                                                }
                                                store.t("tokenResetToast")
                                            }
                                        },
                                    )
                                },
                                enabled = busy != "tc:reset",
                                contentPadding = PaddingValues(horizontal = 10.dp, vertical = 2.dp),
                            ) {
                                Text(store.t("resetToken"), fontSize = PebbleFont.caption, color = p.danger)
                            }
                        }
                    }

                    if (envRef.isNotEmpty()) {
                        Text(store.t("accessTokenEnvHint", mapOf("ref" to envRef)), color = p.text2, fontSize = PebbleFont.caption)
                    } else {
                        SelectionContainer {
                            Text(
                                text = if (tcTokenShow && tcTokenVal.isNotEmpty()) tcTokenVal else "•".repeat(24),
                                color = p.text2,
                                fontSize = PebbleFont.caption,
                                fontFamily = MonoFont,
                            )
                        }
                        Text(store.t("accessTokenStandaloneHint"), color = p.text2, fontSize = PebbleFont.caption)
                    }
                }
            }
        }
    }
    SectionFooter(tcFooter)

    val tsState = store.hostTailscale?.state ?: "disabled"
    val tsIsOn = tsState == "running" || tsState == "starting" || tsState == "needs_login"
    val authEnv = store.hostTailscale?.authKeyEnvRef.orEmpty()
    val tsStatusPair = when (tsState) {
        "running" -> (store.hostTailscale?.tailnet ?: store.t("tailcatReady")) to p.sageInk
        "starting" -> store.t("tsBinding") to p.busyInk
        "needs_login" -> store.t("tsNeedsLogin") to p.busyInk
        "disabled" -> store.t("tailcatDisabled") to p.text2
        "error" -> (store.hostTailscale?.error?.takeIf { it.isNotEmpty() } ?: store.t("tailcatErr")) to p.danger
        else -> store.t("tailcatUnknown") to p.text2
    }
    val tsFooter = when (tsState) {
        "running" -> store.t("tsHelpReady", mapOf("tailnet" to (store.hostTailscale?.tailnet ?: "Tailscale")))
        "needs_login" -> store.t("tsHelpLogin")
        "starting" -> store.t("tsHelpStarting")
        "error" -> store.hostTailscale?.error?.takeIf { it.isNotEmpty() } ?: store.t("tailcatErr")
        else -> store.t("tsHelpOff")
    }

    SectionHeader(store.t("tsHostStatus"))
    SectionCard {
        Column(
            modifier = Modifier.padding(14.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Text(store.t("tsNetwork"), color = p.text, fontSize = PebbleFont.body)
                Text("·", color = p.mute, fontSize = PebbleFont.body)
                Text(tsStatusPair.first, color = tsStatusPair.second, fontSize = PebbleFont.body, modifier = Modifier.weight(1f), maxLines = 1, overflow = TextOverflow.Ellipsis)
                if (busy == "ts:toggle") {
                    CircularProgressIndicator(modifier = Modifier.size(18.dp), strokeWidth = 2.dp, color = p.accent)
                }
                PebbleSwitch(
                    checked = tsIsOn,
                    enabled = store.isConnected && busy.isEmpty(),
                    onCheckedChange = { next ->
                        if (next) {
                            runOp("ts:toggle", "opFailed") {
                                val body = mutableMapOf<String, Any?>("enabled" to true)
                                val hn = tsHostnameIn.trim()
                                val cu = tsControlUrlIn.trim()
                                val ak = tsAuthKeyIn.trim()
                                val tok = tcTokenIn.trim()
                                if (hn.isNotEmpty()) body["hostname"] = hn
                                if (cu.isNotEmpty()) body["controlUrl"] = cu
                                if (ak.isNotEmpty()) body["authKey"] = ak
                                if (tok.isNotEmpty()) body["apiToken"] = tok
                                val res = store.setHostTailscale(body)
                                tsAuthKeyIn = ""
                                res.apiToken?.takeIf { it.isNotEmpty() }?.let { issued ->
                                    tcTokenVal = issued
                                    tcTokenShow = true
                                }
                                null
                            }
                        } else {
                            runOp("ts:toggle", "opFailed") {
                                store.setHostTailscale(mapOf("enabled" to false))
                                null
                            }
                        }
                    },
                )
            }

            if (tsState == "needs_login") {
                val auth = store.hostTailscale?.authUrl.orEmpty()
                if (auth.isNotEmpty()) {
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        Button(
                            onClick = { ai.pebble.android.data.openExternalHttpUrl(context, auth) },
                            colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                            contentPadding = PaddingValues(horizontal = 12.dp, vertical = 4.dp),
                        ) {
                            Text(store.t("tsOpenLogin"), fontSize = PebbleFont.secondary)
                        }
                        OutlinedButton(
                            onClick = {
                                copyToClipboard(context, auth)
                                onSaved(store.t("tsLoginUrlCopied"))
                            },
                            contentPadding = PaddingValues(horizontal = 12.dp, vertical = 4.dp),
                        ) {
                            Text(store.t("tsCopyLoginUrl"), fontSize = PebbleFont.secondary, color = p.text)
                        }
                    }
                }
            }

            if (tsState == "running") {
                val dns = store.hostTailscale?.dnsName.orEmpty()
                val ip = store.hostTailscale?.ip.orEmpty()
                val hostDesc = dns.ifEmpty { ip }
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    if (hostDesc.isNotEmpty()) {
                        val suffix = if (dns.isNotEmpty() && ip.isNotEmpty()) " ($ip)" else ""
                        SelectionContainer(modifier = Modifier.weight(1f)) {
                            Text(hostDesc + suffix, color = p.text2, fontSize = PebbleFont.caption, fontFamily = MonoFont)
                        }
                    } else {
                        Spacer(Modifier.weight(1f))
                    }
                    OutlinedButton(
                        onClick = {
                            onConfirm(
                                ConfirmItem(
                                    title = store.t("tsLogoutTitle"),
                                    message = store.t("tsLogoutDesc"),
                                ) {
                                    runOp("ts:logout", "opFailed") {
                                        store.setHostTailscale(mapOf("logout" to true))
                                        null
                                    }
                                },
                            )
                        },
                        enabled = busy != "ts:logout",
                        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 4.dp),
                    ) {
                        Text(store.t("tsLogout"), color = p.danger, fontSize = PebbleFont.secondary)
                    }
                }
                store.hostTailscale?.link?.takeIf { it.isNotEmpty() }?.let { link ->
                    val tsHasTok = store.hostTailscale?.hasToken ?: (store.tailcat?.hasToken == true)
                    val tsEnvRef = store.hostTailscale?.tokenEnvRef ?: store.tailcat?.tokenEnvRef.orEmpty()
                    CardDivider()
                    PairingLinkBlock(
                        store = store,
                        baseLink = link,
                        hasToken = tsHasTok,
                        envRef = tsEnvRef,
                        tokenVal = tcTokenVal,
                        tokenShow = tcTokenShow,
                        busy = busy,
                        busyKey = "ts:copyLink",
                        onToggleReveal = { toggleTokenReveal() },
                        onCopyLink = { copyFullPairingLink(link, "ts:copyLink") },
                    )
                }
            }

            CardDivider()
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .clip(PebbleDimens.rowShape)
                    .clickable { tsAdvOpen = !tsAdvOpen }
                    .padding(vertical = 6.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Text(store.t("tsAdvanced"), color = p.text2, fontSize = PebbleFont.secondary, modifier = Modifier.weight(1f))
                Icon(painterResource(if (tsAdvOpen) PebbleIcons.ExpandLess else PebbleIcons.ExpandMore), contentDescription = null, tint = p.mute)
            }
            AnimatedVisibility(visible = tsAdvOpen) {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    OutlinedTextField(
                        value = tsHostnameIn,
                        onValueChange = { tsHostnameIn = it },
                        label = { Text(store.t("tsHostname"), fontSize = PebbleFont.caption) },
                        placeholder = { Text(store.t("tsHostnamePh"), fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
                        singleLine = true,
                        textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                        shape = PebbleDimens.rowShape,
                        colors = pebbleFieldColors(),
                        modifier = Modifier.fillMaxWidth(),
                    )
                    OutlinedTextField(
                        value = tsAuthKeyIn,
                        onValueChange = { tsAuthKeyIn = it },
                        enabled = authEnv.isEmpty(),
                        visualTransformation = PasswordVisualTransformation(),
                        label = { Text("Auth Key", fontSize = PebbleFont.caption) },
                        placeholder = { Text(store.t("tsAuthKeyPh"), fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
                        singleLine = true,
                        textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                        shape = PebbleDimens.rowShape,
                        colors = pebbleFieldColors(),
                        modifier = Modifier.fillMaxWidth(),
                    )
                    OutlinedTextField(
                        value = tsControlUrlIn,
                        onValueChange = { tsControlUrlIn = it },
                        label = { Text("Control URL", fontSize = PebbleFont.caption) },
                        placeholder = { Text(store.t("tsControlUrlPh"), fontFamily = MonoFont, fontSize = PebbleFont.secondary) },
                        singleLine = true,
                        textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                        shape = PebbleDimens.rowShape,
                        colors = pebbleFieldColors(),
                        modifier = Modifier.fillMaxWidth(),
                    )
                }
            }
        }
    }
    SectionFooter(tsFooter)
}

@Composable
private fun QrImageCard(bytes: ByteArray?) {
    val p = LocalPalette.current
    val bmp = remember(bytes) {
        bytes?.let { BitmapFactory.decodeByteArray(it, 0, it.size)?.asImageBitmap() }
    }
    Row(modifier = Modifier.fillMaxWidth().padding(vertical = 4.dp), horizontalArrangement = Arrangement.Center) {
        Surface(
            color = Color.White,
            shape = RoundedCornerShape(14.dp),
            border = BorderStroke(1.dp, p.s2),
        ) {
            Box(
                modifier = Modifier.size(164.dp).padding(10.dp),
                contentAlignment = Alignment.Center,
            ) {
                if (bmp != null) {
                    Image(
                        bitmap = bmp,
                        contentDescription = null,
                        filterQuality = FilterQuality.None,
                        modifier = Modifier.size(144.dp),
                    )
                } else {
                    CircularProgressIndicator(modifier = Modifier.size(24.dp), strokeWidth = 2.dp, color = p.accent)
                }
            }
        }
    }
}

@Composable
private fun PairingLinkBlock(
    store: PebbleStore,
    baseLink: String,
    hasToken: Boolean,
    envRef: String,
    tokenVal: String,
    tokenShow: Boolean,
    busy: String,
    busyKey: String,
    onToggleReveal: () -> Unit,
    onCopyLink: () -> Unit,
) {
    val p = LocalPalette.current
    val canIncludeToken = hasToken && envRef.isEmpty()
    val revealed = if (canIncludeToken && tokenShow) buildPairingLink(baseLink, tokenVal) else null

    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Text(
                text = store.t(if (canIncludeToken) "pairingLinkTitle" else "tunnelAddressTitle"),
                color = p.text,
                fontSize = PebbleFont.body,
                fontWeight = FontWeight.SemiBold,
            )
            TagPill(
                text = store.t(if (canIncludeToken) "pairingLinkWithToken" else "pairingLinkNoToken"),
                bg = if (canIncludeToken) p.sage else p.s2,
                fg = if (canIncludeToken) p.sageInk else p.text2,
            )
        }

        if (canIncludeToken) {
            if (revealed != null) {
                SelectionContainer {
                    Text(revealed, color = p.text2, fontSize = PebbleFont.caption, fontFamily = MonoFont)
                }
            } else {
                Text(maskedPairingLink(baseLink), color = p.text2, fontSize = PebbleFont.caption, fontFamily = MonoFont)
            }
        } else {
            SelectionContainer {
                Text(stripLinkFragment(baseLink), color = p.text2, fontSize = PebbleFont.caption, fontFamily = MonoFont)
            }
        }

        if (canIncludeToken) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(8.dp, Alignment.End),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                OutlinedButton(
                    onClick = onToggleReveal,
                    enabled = busy != "tc:reveal",
                    contentPadding = PaddingValues(horizontal = 12.dp, vertical = 4.dp),
                ) {
                    Text(store.t(if (tokenShow) "hide" else "show"), fontSize = PebbleFont.secondary, color = p.text)
                }
                Button(
                    onClick = onCopyLink,
                    enabled = busy != busyKey,
                    colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                    contentPadding = PaddingValues(horizontal = 12.dp, vertical = 4.dp),
                ) {
                    Text(store.t("copyPairLink"), fontSize = PebbleFont.secondary)
                }
            }
        } else {
            Text(
                text = if (envRef.isNotEmpty()) {
                    store.t("pairingLinkEnvNote", mapOf("ref" to envRef))
                } else {
                    store.t("pairingLinkNoTokenNote")
                },
                color = p.text2,
                fontSize = PebbleFont.caption,
            )
        }
    }
}


@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun IntranetSettingsSection(
    store: PebbleStore,
    onOpenBrowser: ((ai.pebble.android.data.IntranetServiceItem) -> Unit)?,
    onError: (String) -> Unit,
    onSaved: (String) -> Unit,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    var services by remember { mutableStateOf<List<ai.pebble.android.data.IntranetServiceItem>>(emptyList()) }
    var hiddenPorts by remember { mutableStateOf<List<Int>>(emptyList()) }
    var allowPeerAccess by remember { mutableStateOf(true) }
    var loading by remember { mutableStateOf(false) }
    var savingPolicy by remember { mutableStateOf(false) }

    suspend fun reload(force: Boolean) {
        if (!store.isConnected) return
        loading = true
        runCatching { store.fetchIntranetServices(force = force) }.getOrNull()?.let { res ->
            allowPeerAccess = res.allowPeerAccess ?: store.settings?.intranet?.allowPeerAccess ?: true
            services = res.services.orEmpty()
            hiddenPorts = res.hiddenPorts.orEmpty()
        }
        loading = false
    }

    LaunchedEffect(store.isConnected, store.baseURL, store.authToken) {
        reload(force = false)
    }

    SectionHeader(
        title = store.t("stageOnlineWebServices"),
        trailing = {
            IconButton(
                enabled = !loading,
                onClick = { scope.launch { reload(force = true) } },
            ) {
                Icon(
                    painter = painterResource(PebbleIcons.Refresh),
                    contentDescription = store.t("refresh"),
                    tint = p.text2,
                    modifier = Modifier.size(18.dp),
                )
            }
        },
    )
    SectionCard {
        Column(
            modifier = Modifier.padding(14.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            if (store.serverInfo?.clientSameHost == true) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Text(
                        text = store.t("intranetAllowPeerAccess"),
                        color = p.text,
                        fontSize = PebbleFont.body,
                        modifier = Modifier.weight(1f),
                    )
                    PebbleSwitch(
                        checked = allowPeerAccess,
                        enabled = !savingPolicy,
                        onCheckedChange = { next ->
                            allowPeerAccess = next
                            savingPolicy = true
                            onError("")
                            scope.launch {
                                runCatching {
                                    store.updateIntranetAllowPeerAccess(next)
                                    onSaved(store.t("settingsSaved"))
                                    reload(force = false)
                                }.onFailure { err ->
                                    onError(errText(err, store.t("saveFailed")))
                                }
                                savingPolicy = false
                            }
                        },
                    )
                }
                CardDivider()
            }

            if (services.isEmpty()) {
                Text(
                    text = store.t("intranetNoServices"),
                    color = p.mute,
                    fontSize = PebbleFont.secondary,
                )
            } else {
                services.forEachIndexed { idx, svc ->
                    if (idx > 0) CardDivider()
                    val titleText = svc.title?.takeIf { it.isNotBlank() }
                        ?: svc.process?.takeIf { it.isNotBlank() }
                        ?: "localhost:${svc.port}"
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Column(
                            modifier = Modifier.weight(1f),
                            verticalArrangement = Arrangement.spacedBy(2.dp),
                        ) {
                            Text(
                                text = titleText,
                                color = p.text,
                                fontSize = PebbleFont.body,
                                fontWeight = FontWeight.Medium,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                            Text(
                                text = "${svc.deviceName} · :${svc.port}",
                                color = p.mute,
                                fontSize = PebbleFont.caption,
                                fontFamily = MonoFont,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                        if (onOpenBrowser != null) {
                            OutlinedButton(
                                onClick = { onOpenBrowser(svc) },
                                contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp),
                            ) {
                                Text(
                                    text = store.t("stageOpenAction"),
                                    color = p.text,
                                    fontSize = PebbleFont.secondary,
                                )
                            }
                        }
                    }
                }
            }

            if (hiddenPorts.isNotEmpty()) {
                CardDivider()
                FlowRow(
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                    verticalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    hiddenPorts.forEach { port ->
                        OutlinedButton(
                            onClick = {
                                scope.launch {
                                    runCatching { store.setIntranetPortHidden(port, false) }
                                    reload(force = true)
                                }
                            },
                            contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
                        ) {
                            Text(
                                text = ":$port ×",
                                color = p.text2,
                                fontSize = PebbleFont.caption,
                                fontFamily = MonoFont,
                            )
                        }
                    }
                }
            }
        }
    }
}
