package ai.pebble.android.ui.desktop

import android.annotation.SuppressLint
import android.graphics.Bitmap
import android.net.Uri
import android.view.ViewGroup
import android.webkit.WebResourceRequest
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import ai.pebble.android.data.HubException
import ai.pebble.android.data.IntranetCreateSessionResponse
import ai.pebble.android.data.IntranetForwardView
import ai.pebble.android.data.IntranetLoopbackProxy
import ai.pebble.android.data.IntranetServiceItem
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.StageTab
import ai.pebble.android.data.createIntranetSession
import ai.pebble.android.data.deviceDisplayNameForIntranet
import ai.pebble.android.data.fetchIntranetServices
import ai.pebble.android.data.openExternalHttpUrl
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.pebbleFieldColors
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch

@OptIn(ExperimentalLayoutApi::class)
@SuppressLint("SetJavaScriptEnabled")
@Composable
internal fun StageBrowserView(
    store: PebbleStore,
    tab: StageTab,
    isActive: BoolAliases = true,
    onSwitchService: (target: String, port: Int, deviceName: String?, title: String?, path: String) -> Unit,
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current
    val context = LocalContext.current
    val focusManager = LocalFocusManager.current
    val scope = rememberCoroutineScope()

    val (port, initialParsedPath) = remember(tab.id, tab.url, tab.path) {
        StageStateOps.parseBrowserPortAndPath(tab)
    }
    val target = remember(tab.target) {
        tab.target?.trim().orEmpty().ifEmpty { "local" }
    }

    var sessionState by remember(target, port) { mutableStateOf<IntranetCreateSessionResponse?>(null) }
    var services by remember { mutableStateOf<List<IntranetServiceItem>>(emptyList()) }
    var forwards by remember { mutableStateOf<List<IntranetForwardView>>(emptyList()) }
    var loading by remember(target, port) { mutableStateOf(true) }
    var errCode by remember(target, port) { mutableStateOf("") }
    var pathInput by remember(target, port, initialParsedPath) { mutableStateOf(initialParsedPath) }
    var activePath by remember(target, port, initialParsedPath) { mutableStateOf(initialParsedPath) }
    var proxyEndpoint by remember(target, port) { mutableStateOf<IntranetLoopbackProxy.EndpointHandle?>(null) }

    var webViewRef by remember { mutableStateOf<WebView?>(null) }
    var lastLoadedUrl by remember(target, port) { mutableStateOf("") }
    var canGoBack by remember { mutableStateOf(false) }
    var canGoForward by remember { mutableStateOf(false) }
    var switcherOpen by remember { mutableStateOf(false) }

    val deviceName = remember(sessionState, services, target, store.clusterStatus, store.nodes, store.langRevision) {
        sessionState?.deviceName?.takeIf { it.isNotBlank() }
            ?: services.firstOrNull { it.target == target }?.deviceName?.takeIf { it.isNotBlank() }
            ?: store.deviceDisplayNameForIntranet(target)
    }
    val isSelf = sessionState?.isSelf ?: (target == "local")

    val resolvedLoadUrl = remember(sessionState, proxyEndpoint, activePath, store.serverInfo?.clientSameHost) {
        if (sessionState?.reachable != true) {
            null
        } else {
            val cleanPath = StageStateOps.normalizeBrowserPath(activePath)
            if (store.serverInfo?.clientSameHost == true && !sessionState?.session?.url.isNullOrBlank()) {
                replaceProxyUrlPath(sessionState!!.session.url, cleanPath)
            } else {
                proxyEndpoint?.urlString(cleanPath)
                    ?: sessionState?.session?.url?.takeIf { it.isNotBlank() }?.let { replaceProxyUrlPath(it, cleanPath) }
            }
        }
    }
    val reachable = sessionState?.reachable == true && !resolvedLoadUrl.isNullOrEmpty()

    val activeForward = remember(forwards, sessionState, target, port) {
        val normTarget = sessionState?.target ?: target
        forwards.firstOrNull { fwd ->
            fwd.enabled &&
                fwd.status == "listening" &&
                fwd.remotePort == port &&
                (fwd.target == normTarget || fwd.target == target)
        }
    }

    val externalBrowserUrl = remember(store.serverInfo?.clientSameHost, isSelf, port, activeForward, sessionState, activePath) {
        if (store.serverInfo?.clientSameHost != true) {
            null
        } else {
            val cleanPath = StageStateOps.normalizeBrowserPath(activePath)
            val httpPrefix = "http" + "://"
            when {
                isSelf && port > 0 -> "${httpPrefix}localhost:$port$cleanPath"
                (activeForward?.localPort ?: 0) > 0 -> "${httpPrefix}127.0.0.1:${activeForward!!.localPort}$cleanPath"
                !sessionState?.session?.url.isNullOrBlank() -> replaceProxyUrlPath(sessionState!!.session.url, cleanPath)
                else -> null
            }
        }
    }

    val suggestedAlternatives = remember(sessionState, port) {
        sessionState?.suggestedPorts.orEmpty().filter { it.port > 0 && it.port != port }
    }

    suspend fun loadDiscovery(force: Boolean) {
        runCatching { store.fetchIntranetServices(force = force) }.getOrNull()?.let { res ->
            services = res.services.orEmpty()
            forwards = res.forwards.orEmpty()
        }
    }

    suspend fun ensureSession(silent: Boolean, forceNavigate: Boolean = false) {
        if (port <= 0) {
            loading = false
            return
        }
        if (!silent) loading = true
        try {
            val res = store.createIntranetSession(target = target, port = port, path = activePath)
            val wasReachable = sessionState?.reachable == true
            sessionState = res
            errCode = if (res.reachable) "" else (res.code ?: "port_unreachable")
            if (res.reachable) {
                val targetUrl = if (store.serverInfo?.clientSameHost != true) {
                    val normTarget = res.target
                    val ep = IntranetLoopbackProxy.acquireEndpoint(
                        scope = store.baseURL,
                        target = normTarget,
                        remotePort = port,
                    ) {
                        store.api.intranetConnectWsRequest(target = normTarget, port = port)
                    }
                    proxyEndpoint = ep
                    ep.urlString(activePath)
                } else {
                    replaceProxyUrlPath(res.session.url, activePath)
                }
                if (forceNavigate || !wasReachable || lastLoadedUrl != targetUrl) {
                    lastLoadedUrl = targetUrl
                    webViewRef?.loadUrl(targetUrl)
                }
            }
        } catch (e: HubException) {
            errCode = e.code.ifEmpty { "error" }
        } catch (_: Throwable) {
            errCode = "error"
        } finally {
            if (!silent) loading = false
        }
    }

    fun handleReload() {
        scope.launch {
            ensureSession(silent = false, forceNavigate = false)
            loadDiscovery(force = true)
            if (sessionState?.reachable == true) {
                webViewRef?.reload()
            }
        }
    }

    LaunchedEffect(target, port, initialParsedPath, store.baseURL) {
        pathInput = initialParsedPath
        activePath = initialParsedPath
        ensureSession(silent = false, forceNavigate = true)
        loadDiscovery(force = false)
    }

    LaunchedEffect(isActive, reachable, errCode, target, port) {
        if (!isActive || reachable) return@LaunchedEffect
        if (errCode == "intranet_disabled" || errCode == "port_blocked") return@LaunchedEffect
        while (this.isActive) {
            delay(2500L)
            ensureSession(silent = true, forceNavigate = true)
        }
    }

    DisposableEffect(Unit) {
        onDispose {
            webViewRef?.let { wv ->
                runCatching {
                    wv.stopLoading()
                    wv.destroy()
                }
            }
            webViewRef = null
        }
    }

    Column(
        modifier = modifier
            .fillMaxSize()
            .background(p.page),
    ) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .background(p.card)
                .padding(horizontal = 6.dp, vertical = 4.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(4.dp),
        ) {
            IconButton(
                onClick = { webViewRef?.goBack() },
                enabled = canGoBack,
            ) {
                Icon(
                    painter = painterResource(PebbleIcons.ArrowBackIosNew),
                    contentDescription = store.t("stageBrowserBack"),
                    tint = if (canGoBack) p.text else p.mute,
                    modifier = Modifier.size(18.dp),
                )
            }

            IconButton(
                onClick = { webViewRef?.goForward() },
                enabled = canGoForward,
            ) {
                Icon(
                    painter = painterResource(PebbleIcons.ChevronRight),
                    contentDescription = store.t("stageBrowserForward"),
                    tint = if (canGoForward) p.text else p.mute,
                    modifier = Modifier.size(20.dp),
                )
            }

            IconButton(onClick = ::handleReload) {
                Icon(
                    painter = painterResource(PebbleIcons.Refresh),
                    contentDescription = store.t("stageBrowserReload"),
                    tint = p.text2,
                    modifier = Modifier.size(18.dp),
                )
            }

            Box {
                OutlinedButton(
                    onClick = { switcherOpen = true },
                    modifier = Modifier.heightIn(min = 48.dp),
                    contentPadding = PaddingValues(horizontal = 10.dp, vertical = 6.dp),
                ) {
                    Box(
                        modifier = Modifier
                            .size(6.dp)
                            .clip(CircleShape)
                            .background(if (reachable) p.sageInk else p.busyInk),
                    )
                    Spacer(Modifier.width(6.dp))
                    Text(
                        text = deviceName,
                        color = p.text,
                        fontSize = PebbleFont.caption,
                        fontWeight = FontWeight.SemiBold,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.widthIn(max = 110.dp),
                    )
                    Text(
                        text = ":$port",
                        color = p.text2,
                        fontSize = PebbleFont.caption,
                        fontFamily = MonoFont,
                        maxLines = 1,
                    )
                    Icon(
                        painter = painterResource(PebbleIcons.ArrowDropDown),
                        contentDescription = null,
                        tint = p.mute,
                        modifier = Modifier.size(18.dp),
                    )
                }

                DropdownMenu(
                    expanded = switcherOpen,
                    onDismissRequest = { switcherOpen = false },
                    modifier = Modifier.background(p.card),
                ) {
                    if (services.isEmpty()) {
                        DropdownMenuItem(
                            text = {
                                Text(
                                    text = store.t("intranetNoServices"),
                                    color = p.mute,
                                    fontSize = PebbleFont.secondary,
                                )
                            },
                            enabled = false,
                            onClick = {},
                        )
                    } else {
                        services.forEach { svc ->
                            val isCurrent = svc.port == port && (svc.target == target || svc.target == sessionState?.target)
                            val labelTitle = svc.title?.takeIf { it.isNotBlank() }
                                ?: svc.process?.takeIf { it.isNotBlank() }
                                ?: "localhost:${svc.port}"
                            DropdownMenuItem(
                                text = {
                                    Text(
                                        text = "${svc.deviceName} :${svc.port} · $labelTitle",
                                        color = p.text,
                                        fontSize = PebbleFont.secondary,
                                        fontWeight = if (isCurrent) FontWeight.SemiBold else FontWeight.Normal,
                                    )
                                },
                                leadingIcon = {
                                    Icon(
                                        painter = painterResource(if (isCurrent) PebbleIcons.Check else PebbleIcons.Public),
                                        contentDescription = null,
                                        tint = if (isCurrent) p.accent else p.text2,
                                        modifier = Modifier.size(18.dp),
                                    )
                                },
                                onClick = {
                                    switcherOpen = false
                                    onSwitchService(svc.target, svc.port, svc.deviceName, svc.title, "/")
                                },
                            )
                        }
                    }
                    HorizontalDivider(color = p.s2, thickness = 0.5.dp)
                    DropdownMenuItem(
                        text = {
                            Text(
                                text = store.t("refresh"),
                                color = p.text,
                                fontSize = PebbleFont.secondary,
                            )
                        },
                        leadingIcon = {
                            Icon(
                                painter = painterResource(PebbleIcons.Refresh),
                                contentDescription = null,
                                tint = p.text2,
                                modifier = Modifier.size(18.dp),
                            )
                        },
                        onClick = {
                            switcherOpen = false
                            scope.launch { loadDiscovery(force = true) }
                        },
                    )
                }
            }

            OutlinedTextField(
                value = pathInput,
                onValueChange = { pathInput = it },
                placeholder = {
                    Text(
                        text = store.t("stagePathInputPh"),
                        fontFamily = MonoFont,
                        fontSize = PebbleFont.caption,
                    )
                },
                singleLine = true,
                textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.caption),
                shape = PebbleDimens.rowShape,
                colors = pebbleFieldColors(),
                keyboardOptions = KeyboardOptions(imeAction = ImeAction.Go),
                keyboardActions = KeyboardActions(
                    onGo = {
                        focusManager.clearFocus()
                        val norm = StageStateOps.normalizeBrowserPath(pathInput)
                        pathInput = norm
                        activePath = norm
                        resolvedLoadUrl?.let { base ->
                            val nextUrl = if (proxyEndpoint != null && store.serverInfo?.clientSameHost != true) {
                                proxyEndpoint!!.urlString(norm)
                            } else {
                                replaceProxyUrlPath(base, norm)
                            }
                            lastLoadedUrl = nextUrl
                            webViewRef?.loadUrl(nextUrl)
                        }
                    },
                ),
                modifier = Modifier
                    .weight(1f)
                    .heightIn(min = 48.dp),
            )

            if (externalBrowserUrl != null) {
                IconButton(
                    onClick = { openExternalHttpUrl(context, externalBrowserUrl) },
                ) {
                    Icon(
                        painter = painterResource(PebbleIcons.ArrowOutward),
                        contentDescription = store.t("stageBrowserOpenExternal"),
                        tint = p.text2,
                        modifier = Modifier.size(18.dp),
                    )
                }
            }
        }

        HorizontalDivider(color = p.s2, thickness = 0.5.dp)

        Box(modifier = Modifier.weight(1f).fillMaxSize()) {
            AndroidView(
                modifier = Modifier
                    .fillMaxSize()
                    .alpha(if (reachable) 1f else 0f),
                factory = { ctx ->
                    WebView(ctx).apply {
                        layoutParams = ViewGroup.LayoutParams(
                            ViewGroup.LayoutParams.MATCH_PARENT,
                            ViewGroup.LayoutParams.MATCH_PARENT,
                        )
                        settings.javaScriptEnabled = true
                        settings.domStorageEnabled = true
                        settings.databaseEnabled = true
                        settings.allowFileAccess = false
                        settings.allowContentAccess = false
                        settings.useWideViewPort = true
                        settings.loadWithOverviewMode = true
                        settings.builtInZoomControls = true
                        settings.displayZoomControls = false
                        settings.mixedContentMode = WebSettings.MIXED_CONTENT_COMPATIBILITY_MODE

                        webViewClient = object : WebViewClient() {
                            override fun shouldOverrideUrlLoading(
                                view: WebView?,
                                request: WebResourceRequest?,
                            ): Boolean {
                                val reqUri = request?.url ?: return false
                                val host = reqUri.host?.lowercase().orEmpty()
                                val isLocalBridge = host == "127.0.0.1" || host == "localhost"
                                val hubHost = runCatching { Uri.parse(store.baseURL).host?.lowercase().orEmpty() }.getOrDefault("")
                                if (isLocalBridge || (hubHost.isNotEmpty() && host == hubHost)) {
                                    return false
                                }
                                val scheme = reqUri.scheme?.lowercase().orEmpty()
                                if (scheme == "http" || scheme == "https") {
                                    openExternalHttpUrl(context, reqUri.toString())
                                    return true
                                }
                                return true
                            }

                            override fun onPageStarted(view: WebView?, url: String?, favicon: Bitmap?) {
                                super.onPageStarted(view, url, favicon)
                                canGoBack = view?.canGoBack() == true
                                canGoForward = view?.canGoForward() == true
                            }

                            override fun onPageFinished(view: WebView?, url: String?) {
                                super.onPageFinished(view, url)
                                canGoBack = view?.canGoBack() == true
                                canGoForward = view?.canGoForward() == true
                                url?.let { loaded ->
                                    extractRelativePath(loaded)?.let { rel ->
                                        pathInput = rel
                                    }
                                }
                            }
                        }

                        webViewRef = this
                        resolvedLoadUrl?.let { url ->
                            lastLoadedUrl = url
                            loadUrl(url)
                        }
                    }
                },
                update = { wv ->
                    if (isActive) {
                        wv.onResume()
                    } else {
                        wv.onPause()
                    }
                    val nextUrl = resolvedLoadUrl
                    if (!nextUrl.isNullOrEmpty() && lastLoadedUrl != nextUrl) {
                        lastLoadedUrl = nextUrl
                        wv.loadUrl(nextUrl)
                    }
                },
            )

            if (!reachable) {
                Box(
                    modifier = Modifier
                        .fillMaxSize()
                        .background(p.card)
                        .padding(24.dp),
                    contentAlignment = Alignment.Center,
                ) {
                    Column(
                        modifier = Modifier.widthIn(max = 420.dp),
                        horizontalAlignment = Alignment.CenterHorizontally,
                        verticalArrangement = Arrangement.spacedBy(14.dp),
                    ) {
                        Icon(
                            painter = painterResource(PebbleIcons.Public),
                            contentDescription = null,
                            tint = p.mute,
                            modifier = Modifier.size(34.dp),
                        )

                        when (errCode) {
                            "intranet_disabled" -> {
                                Text(
                                    text = store.t("stageBrowserDisabledTitle", mapOf("device" to deviceName)),
                                    color = p.text,
                                    fontSize = PebbleFont.cardTitle,
                                    fontWeight = FontWeight.Bold,
                                    textAlign = TextAlign.Center,
                                )
                                Text(
                                    text = store.t("stageBrowserDisabledDesc", mapOf("device" to deviceName)),
                                    color = p.text2,
                                    fontSize = PebbleFont.secondary,
                                    textAlign = TextAlign.Center,
                                )
                            }
                            "peer_offline" -> {
                                Text(
                                    text = store.t("stageBrowserOfflineTitle", mapOf("device" to deviceName)),
                                    color = p.text,
                                    fontSize = PebbleFont.cardTitle,
                                    fontWeight = FontWeight.Bold,
                                    textAlign = TextAlign.Center,
                                )
                                Text(
                                    text = store.t("stageBrowserWaitingDesc"),
                                    color = p.text2,
                                    fontSize = PebbleFont.secondary,
                                    textAlign = TextAlign.Center,
                                )
                            }
                            else -> {
                                Row(
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                ) {
                                    CircularProgressIndicator(
                                        modifier = Modifier.size(18.dp),
                                        strokeWidth = 2.dp,
                                        color = p.accent,
                                    )
                                    Text(
                                        text = if (loading) {
                                            store.t("loading")
                                        } else {
                                            store.t(
                                                "stageBrowserWaitingTitle",
                                                mapOf("device" to deviceName, "port" to port),
                                            )
                                        },
                                        color = p.text,
                                        fontSize = PebbleFont.cardTitle,
                                        fontWeight = FontWeight.Bold,
                                        textAlign = TextAlign.Center,
                                    )
                                }
                                Text(
                                    text = store.t("stageBrowserWaitingDesc"),
                                    color = p.text2,
                                    fontSize = PebbleFont.secondary,
                                    textAlign = TextAlign.Center,
                                )

                                if (suggestedAlternatives.isNotEmpty()) {
                                    val firstAlt = suggestedAlternatives.first()
                                    Column(
                                        modifier = Modifier
                                            .fillMaxWidth()
                                            .clip(RoundedCornerShape(12.dp))
                                            .background(p.s1)
                                            .padding(12.dp),
                                        horizontalAlignment = Alignment.CenterHorizontally,
                                        verticalArrangement = Arrangement.spacedBy(10.dp),
                                    ) {
                                        Text(
                                            text = store.t(
                                                "stageBrowserPortMovedHint",
                                                mapOf("port" to firstAlt.port, "device" to deviceName),
                                            ),
                                            color = p.text2,
                                            fontSize = PebbleFont.caption,
                                            textAlign = TextAlign.Center,
                                        )
                                        FlowRow(
                                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                                            verticalArrangement = Arrangement.spacedBy(8.dp),
                                        ) {
                                            suggestedAlternatives.take(4).forEach { alt ->
                                                val suffix = alt.title?.takeIf { it.isNotBlank() }?.let { " · $it" }.orEmpty()
                                                Button(
                                                    onClick = {
                                                        onSwitchService(
                                                            sessionState?.target ?: target,
                                                            alt.port,
                                                            deviceName,
                                                            alt.title,
                                                            "/",
                                                        )
                                                    },
                                                    modifier = Modifier.heightIn(min = 48.dp),
                                                    colors = ButtonDefaults.buttonColors(
                                                        containerColor = p.accent,
                                                        contentColor = p.onAccent,
                                                    ),
                                                ) {
                                                    Text(
                                                        text = store.t("stageBrowserSwitchPort", mapOf("port" to alt.port)) + suffix,
                                                        fontSize = PebbleFont.secondary,
                                                        fontWeight = FontWeight.SemiBold,
                                                    )
                                                }
                                            }
                                        }
                                    }
                                }
                            }
                        }

                        OutlinedButton(
                            onClick = ::handleReload,
                            modifier = Modifier.heightIn(min = 48.dp),
                        ) {
                            Text(
                                text = store.t("stageBrowserReload"),
                                color = p.text,
                                fontSize = PebbleFont.secondary,
                            )
                        }
                    }
                }
            }
        }
    }
}

private typealias BoolAliases = Boolean

private fun extractRelativePath(loadedUrl: String): String? = runCatching {
    val parsed = java.net.URI(loadedUrl)
    val rawPath = parsed.rawPath?.takeIf { it.isNotEmpty() } ?: "/"
    val rawQuery = parsed.rawQuery?.split('&')
        ?.filterNot { it.startsWith("__pebble_ticket=") }
        ?.joinToString("&")
        .orEmpty()
    buildString {
        append(if (rawPath.startsWith("/")) rawPath else "/$rawPath")
        if (rawQuery.isNotEmpty()) append("?").append(rawQuery)
        parsed.rawFragment?.takeIf { it.isNotEmpty() }?.let { append("#").append(it) }
    }
}.getOrNull()

private fun replaceProxyUrlPath(baseProxyUrl: String, nextPath: String): String = runCatching {
    val cleanPath = StageStateOps.normalizeBrowserPath(nextPath)
    val base = java.net.URI(baseProxyUrl)
    val ticket = base.rawQuery?.split('&')
        ?.firstOrNull { it.startsWith("__pebble_ticket=") }
    val origin = java.net.URI(base.scheme, null, base.host, base.port, null, null, null)
    val resolved = origin.resolve(cleanPath)
    if (ticket.isNullOrEmpty()) {
        resolved.toString()
    } else {
        val existingQuery = resolved.rawQuery.orEmpty()
        val combinedQuery = when {
            existingQuery.contains("__pebble_ticket=") -> existingQuery
            existingQuery.isEmpty() -> ticket
            else -> "$existingQuery&$ticket"
        }
        java.net.URI(
            resolved.scheme,
            resolved.userInfo,
            resolved.host,
            resolved.port,
            resolved.path,
            null,
            null,
        ).toString() + "?$combinedQuery" + (resolved.rawFragment?.let { "#$it" } ?: "")
    }
}.getOrDefault(baseProxyUrl)
