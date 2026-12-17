package ai.pebble.android.ui.desktop

import android.annotation.SuppressLint
import android.content.Context
import android.os.Handler
import android.os.Looper
import android.util.Base64
import android.view.KeyEvent
import android.view.ViewGroup
import android.view.inputmethod.InputMethodManager
import android.webkit.JavascriptInterface
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient
import androidx.compose.foundation.background
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.ime
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalSoftwareKeyboardController
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import ai.pebble.android.data.ApiClient
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.SharedHttp
import ai.pebble.android.data.TerminalTarget
import ai.pebble.android.data.errText
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.copyToClipboard
import ai.pebble.android.ui.theme.readClipboardText
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import okhttp3.Request
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import org.json.JSONObject
import org.json.JSONTokener

private class TerminalJsBridge(private val onMessage: (String) -> Unit) {
    @JavascriptInterface
    fun postMessage(raw: String) {
        onMessage(raw)
    }
}

private class TerminalWebView(
    context: Context,
    private val onPasteRequest: () -> Unit,
    private val onCopyRequest: () -> Unit,
    private val onLongPress: () -> Unit,
) : WebView(context) {
    init {
        isFocusable = true
        isFocusableInTouchMode = true
        isLongClickable = true
        setOnLongClickListener {
            onLongPress()
            true
        }
    }

    override fun dispatchKeyEvent(event: KeyEvent): Boolean {
        val code = event.keyCode
        val isPasteKey = code == KeyEvent.KEYCODE_PASTE ||
            ((event.isCtrlPressed || event.isMetaPressed) && !event.isAltPressed && code == KeyEvent.KEYCODE_V)
        if (isPasteKey) {
            if (event.action == KeyEvent.ACTION_DOWN) {
                onPasteRequest()
            }
            return true
        }
        val isCopyKey = code == KeyEvent.KEYCODE_COPY ||
            (((event.isCtrlPressed && event.isShiftPressed) || (event.isMetaPressed && !event.isCtrlPressed)) &&
                !event.isAltPressed && code == KeyEvent.KEYCODE_C)
        if (isCopyKey) {
            if (event.action == KeyEvent.ACTION_DOWN) {
                onCopyRequest()
            }
            return true
        }
        return super.dispatchKeyEvent(event)
    }
}

private fun decodeJsString(raw: String?): String = runCatching {
    if (raw != null && raw.startsWith("\"") && raw.endsWith("\"")) {
        JSONTokener(raw).nextValue() as? String ?: ""
    } else {
        ""
    }
}.getOrDefault("")

@SuppressLint("SetJavaScriptEnabled")
@Composable
internal fun StageTerminalView(
    store: PebbleStore,
    terminalId: String,
    isActive: Boolean,
    switchingTarget: Boolean = false,
    onSelectTarget: ((String) -> Unit)? = null,
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current
    val context = LocalContext.current
    val density = LocalDensity.current
    val scope = rememberCoroutineScope()
    val mainHandler = remember { Handler(Looper.getMainLooper()) }
    val keyboardController = LocalSoftwareKeyboardController.current
    val imeBottomPx = WindowInsets.ime.getBottom(density)
    val imeVisible = imeBottomPx > 0
    val session = store.terminalsById[terminalId]

    var targetMenuExpanded by remember { mutableStateOf(false) }
    var contextMenuExpanded by remember(terminalId) { mutableStateOf(false) }
    var connected by remember(terminalId) { mutableStateOf(false) }
    var exitCode by remember(terminalId) {
        mutableStateOf(if (session?.status == "exited") (session.exitCode ?: 0) else null)
    }
    var handingBack by remember(terminalId) { mutableStateOf(false) }
    var reconnectSeq by remember(terminalId) { mutableStateOf(0) }
    var webReady by remember(terminalId) { mutableStateOf(false) }
    val pendingChunks = remember(terminalId) { mutableListOf<String>() }
    var lastCols by remember(terminalId) { mutableStateOf(80) }
    var lastRows by remember(terminalId) { mutableStateOf(24) }
    var webViewRef by remember(terminalId) { mutableStateOf<WebView?>(null) }
    var socketRef by remember(terminalId) { mutableStateOf<WebSocket?>(null) }

    fun sendJson(obj: JSONObject) {
        socketRef?.send(obj.toString())
    }

    fun writeBase64ToWeb(b64: String) {
        val clean = b64.replace("'", "")
        mainHandler.post {
            webViewRef?.evaluateJavascript(
                "window.__pebbleTerm && window.__pebbleTerm.writeBase64('$clean');",
                null,
            )
        }
    }

    fun focusTerminal(showKeyboard: Boolean = false) {
        mainHandler.post {
            val wv = webViewRef ?: return@post
            wv.requestFocus()
            wv.evaluateJavascript("window.__pebbleTerm && window.__pebbleTerm.focus();", null)
            if (showKeyboard) {
                keyboardController?.show()
                val imm = context.getSystemService(Context.INPUT_METHOD_SERVICE) as? InputMethodManager
                imm?.showSoftInput(wv, InputMethodManager.SHOW_IMPLICIT)
            }
        }
    }

    fun hideKeyboard() {
        mainHandler.post {
            val wv = webViewRef
            wv?.evaluateJavascript("window.__pebbleTerm && window.__pebbleTerm.blur();", null)
            wv?.clearFocus()
            keyboardController?.hide()
            if (wv != null) {
                val imm = context.getSystemService(Context.INPUT_METHOD_SERVICE) as? InputMethodManager
                imm?.hideSoftInputFromWindow(wv.windowToken, 0)
            }
        }
    }

    fun sendInput(seq: String) {
        sendJson(JSONObject().put("type", "input").put("data", seq))
        focusTerminal(showKeyboard = false)
    }

    fun pasteFromClipboard() {
        mainHandler.post {
            val text = readClipboardText(context)
            if (text.isEmpty()) {
                store.showToast(store.t("clipboardEmpty"))
                return@post
            }
            val wv = webViewRef
            if (wv != null && webReady) {
                val b64 = Base64.encodeToString(text.toByteArray(Charsets.UTF_8), Base64.NO_WRAP)
                    .replace("'", "")
                wv.requestFocus()
                wv.evaluateJavascript(
                    "window.__pebbleTerm && window.__pebbleTerm.pasteBase64('$b64');",
                    null,
                )
            } else {
                val normalized = text.replace("\r\n", "\r").replace("\n", "\r")
                sendJson(JSONObject().put("type", "input").put("data", normalized))
            }
        }
    }

    fun copyFromTerminal() {
        mainHandler.post {
            val wv = webViewRef
            if (wv == null || !webReady) {
                store.showToast(store.t("terminalNothingToCopy"))
                return@post
            }
            wv.evaluateJavascript("window.__pebbleTerm ? window.__pebbleTerm.getCopyText() : ''") { raw ->
                val text = decodeJsString(raw)
                if (text.isNotEmpty()) {
                    copyToClipboard(context, text)
                    wv.evaluateJavascript("window.__pebbleTerm && window.__pebbleTerm.clearSelection();", null)
                    store.showToast(store.t("copied"))
                } else {
                    store.showToast(store.t("terminalNothingToCopy"))
                }
            }
        }
    }

    fun clearTerminal() {
        sendJson(JSONObject().put("type", "clear"))
        mainHandler.post {
            webViewRef?.evaluateJavascript("window.__pebbleTerm && window.__pebbleTerm.clear();", null)
        }
    }

    DisposableEffect(terminalId, reconnectSeq, store.baseURL, store.authToken) {
        val wsUrl = store.api.terminalWsUrl(terminalId)
        val reqBuilder = ApiClient.attachClientHeaders(Request.Builder().url(wsUrl))
        if (store.authToken.isNotEmpty()) {
            reqBuilder.header("Authorization", "Bearer ${store.authToken}")
        }
        val socket = SharedHttp.wsClient.newWebSocket(
            reqBuilder.build(),
            object : WebSocketListener() {
                override fun onOpen(webSocket: WebSocket, response: Response) {
                    mainHandler.post {
                        connected = true
                        webSocket.send(
                            JSONObject()
                                .put("type", "resize")
                                .put("cols", lastCols)
                                .put("rows", lastRows)
                                .toString(),
                        )
                    }
                }

                override fun onMessage(webSocket: WebSocket, text: String) {
                    val obj = runCatching { JSONObject(text) }.getOrNull() ?: return
                    when (obj.optString("type")) {
                        "output" -> {
                            val b64 = obj.optString("data")
                            if (b64.isNotEmpty()) {
                                mainHandler.post {
                                    if (webReady) {
                                        writeBase64ToWeb(b64)
                                    } else {
                                        pendingChunks.add(b64)
                                    }
                                }
                            }
                        }
                        "exit" -> {
                            val code = obj.optInt("exitCode", 0)
                            mainHandler.post { exitCode = code }
                        }
                    }
                }

                override fun onClosed(webSocket: WebSocket, code: Int, reason: String) {
                    mainHandler.post { connected = false }
                }

                override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) {
                    mainHandler.post { connected = false }
                }
            },
        )
        socketRef = socket
        onDispose {
            if (socketRef === socket) socketRef = null
            socket.close(1000, "")
            connected = false
        }
    }

    LaunchedEffect(isActive, webReady) {
        if (isActive) {
            if (webReady) {
                webViewRef?.evaluateJavascript(
                    "window.__pebbleTerm && (window.__pebbleTerm.setActive(true), window.__pebbleTerm.fit());",
                    null,
                )
            }
        } else {
            webViewRef?.evaluateJavascript(
                "window.__pebbleTerm && window.__pebbleTerm.setActive(false);",
                null,
            )
            hideKeyboard()
        }
    }

    LaunchedEffect(imeBottomPx, isActive, webReady) {
        if (isActive && webReady) {
            delay(80)
            webViewRef?.evaluateJavascript("window.__pebbleTerm && window.__pebbleTerm.fit();", null)
        }
    }

    LaunchedEffect(Unit) {
        runCatching { store.refreshTerminalTargets() }
    }

    val currentTargetId = session?.target?.takeIf { it.isNotBlank() } ?: "local"
    val targetOptions = remember(store.terminalTargets, currentTargetId, session?.targetName, store.langRevision) {
        val base = store.terminalTargets.ifEmpty {
            listOf(
                TerminalTarget(
                    id = "local",
                    name = store.t("terminalTargetLocal"),
                    local = true,
                    kind = "local",
                    online = true,
                ),
            )
        }
        if (base.any { it.id == currentTargetId }) {
            base
        } else {
            base + TerminalTarget(
                id = currentTargetId,
                name = session?.targetName?.takeIf { it.isNotBlank() } ?: currentTargetId,
                local = currentTargetId == "local",
                kind = "remote",
                online = true,
            )
        }
    }
    val currentTargetLabel = targetOptions.firstOrNull { it.id == currentTargetId }?.displayName
        ?: session?.targetName?.takeIf { it.isNotBlank() }
        ?: currentTargetId
    val cwdText = session?.cwd?.takeIf { it.isNotBlank() }.orEmpty()
    val isLive = connected && exitCode == null

    Column(
        modifier = modifier
            .fillMaxSize()
            .background(p.stage),
    ) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .background(p.card)
                .padding(start = 12.dp, end = 4.dp, top = 2.dp, bottom = 2.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Row(
                modifier = Modifier.weight(1f),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                Box(
                    modifier = Modifier
                        .size(6.dp)
                        .clip(CircleShape)
                        .background(if (isLive) p.sageInk else p.mute),
                )
                if (onSelectTarget != null) {
                    Box {
                        TextButton(
                            enabled = !switchingTarget,
                            onClick = { targetMenuExpanded = true },
                            modifier = Modifier.heightIn(min = 48.dp),
                        ) {
                            Text(
                                text = if (switchingTarget) store.t("terminalSwitchingTarget") else currentTargetLabel,
                                color = p.text,
                                fontFamily = MonoFont,
                                fontSize = PebbleFont.caption,
                                fontWeight = FontWeight.Medium,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                            Icon(
                                painter = painterResource(PebbleIcons.ArrowDropDown),
                                contentDescription = store.t("terminalTargetLabel"),
                                tint = p.mute,
                                modifier = Modifier.size(16.dp),
                            )
                        }
                        DropdownMenu(
                            expanded = targetMenuExpanded,
                            onDismissRequest = { targetMenuExpanded = false },
                        ) {
                            targetOptions.forEach { item ->
                                val isCurrent = item.id == currentTargetId
                                val itemTitle = if (item.local) {
                                    "${item.displayName} (${store.t("terminalTargetLocal")})"
                                } else {
                                    item.displayName
                                }
                                DropdownMenuItem(
                                    text = {
                                        Text(
                                            text = itemTitle,
                                            color = if (item.online || isCurrent) p.text else p.mute,
                                            fontSize = PebbleFont.body,
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis,
                                        )
                                    },
                                    enabled = item.online || isCurrent,
                                    trailingIcon = if (isCurrent) {
                                        {
                                            Icon(
                                                painter = painterResource(PebbleIcons.Check),
                                                contentDescription = null,
                                                tint = p.accent,
                                                modifier = Modifier.size(16.dp),
                                            )
                                        }
                                    } else {
                                        null
                                    },
                                    onClick = {
                                        targetMenuExpanded = false
                                        if (!isCurrent && !switchingTarget) {
                                            onSelectTarget(item.id)
                                        }
                                    },
                                )
                            }
                        }
                    }
                } else {
                    Text(
                        text = currentTargetLabel,
                        color = p.text,
                        fontFamily = MonoFont,
                        fontSize = PebbleFont.caption,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
                if (cwdText.isNotEmpty()) {
                    Text(
                        text = cwdText,
                        color = p.mute,
                        fontFamily = MonoFont,
                        fontSize = PebbleFont.caption,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.weight(1f, fill = false),
                    )
                }
                exitCode?.let { code ->
                    Text(
                        text = store.t("terminalExited", mapOf("code" to code.toString())),
                        color = p.mute,
                        fontSize = PebbleFont.caption,
                        maxLines = 1,
                    )
                }
            }
            if (!connected && exitCode == null) {
                TextButton(onClick = { reconnectSeq += 1 }) {
                    Text(
                        text = store.t("terminalReconnect"),
                        fontSize = PebbleFont.caption,
                        fontWeight = FontWeight.SemiBold,
                    )
                }
            }
            FilledTonalButton(
                enabled = !handingBack,
                onClick = {
                    if (handingBack) return@FilledTonalButton
                    handingBack = true
                    val wv = webViewRef
                    val submitHandback: (String) -> Unit = { sel ->
                        scope.launch {
                            try {
                                store.api.handbackTerminal(terminalId, sel)
                                store.showToast(store.t("terminalHandbackDone"))
                            } catch (e: Exception) {
                                store.showToast(errText(e, store.t("terminalCreateFailed")))
                            } finally {
                                handingBack = false
                            }
                        }
                    }
                    if (wv != null && webReady) {
                        wv.evaluateJavascript("window.__pebbleTerm ? window.__pebbleTerm.getSelection() : ''") { raw ->
                            submitHandback(decodeJsString(raw))
                        }
                    } else {
                        submitHandback("")
                    }
                },
            ) {
                Text(
                    text = store.t("terminalHandback"),
                    fontSize = PebbleFont.caption,
                    fontWeight = FontWeight.SemiBold,
                )
            }
            IconButton(onClick = { clearTerminal() }) {
                Icon(
                    painter = painterResource(PebbleIcons.DeleteOutline),
                    contentDescription = store.t("terminalClear"),
                    tint = p.mute,
                )
            }
        }
        HorizontalDivider(thickness = 1.dp, color = p.s2)
        key(terminalId) {
            Box(
                modifier = Modifier
                    .weight(1f)
                    .fillMaxWidth()
                    .background(p.stage),
            ) {
                AndroidView(
                    modifier = Modifier.fillMaxSize(),
                    factory = { ctx ->
                        TerminalWebView(
                            context = ctx,
                            onPasteRequest = { pasteFromClipboard() },
                            onCopyRequest = { copyFromTerminal() },
                            onLongPress = { mainHandler.post { contextMenuExpanded = true } },
                        ).apply {
                            layoutParams = ViewGroup.LayoutParams(
                                ViewGroup.LayoutParams.MATCH_PARENT,
                                ViewGroup.LayoutParams.MATCH_PARENT,
                            )
                            settings.javaScriptEnabled = true
                            settings.domStorageEnabled = false
                            settings.cacheMode = WebSettings.LOAD_NO_CACHE
                            webViewClient = WebViewClient()
                            addJavascriptInterface(
                                TerminalJsBridge { raw ->
                                    val obj = runCatching { JSONObject(raw) }.getOrNull() ?: return@TerminalJsBridge
                                    when (obj.optString("type")) {
                                        "ready" -> mainHandler.post {
                                            webReady = true
                                            val c = obj.optInt("cols", 80)
                                            val r = obj.optInt("rows", 24)
                                            if (c > 0 && r > 0) {
                                                lastCols = c
                                                lastRows = r
                                            }
                                            if (pendingChunks.isNotEmpty()) {
                                                val queued = pendingChunks.toList()
                                                pendingChunks.clear()
                                                queued.forEach { writeBase64ToWeb(it) }
                                            }
                                            if (connected) {
                                                sendJson(
                                                    JSONObject()
                                                        .put("type", "resize")
                                                        .put("cols", lastCols)
                                                        .put("rows", lastRows),
                                                )
                                            }
                                        }
                                        "input" -> {
                                            val data = obj.optString("data")
                                            if (data.isNotEmpty()) {
                                                sendJson(JSONObject().put("type", "input").put("data", data))
                                            }
                                        }
                                        "resize" -> {
                                            val c = obj.optInt("cols", 0)
                                            val r = obj.optInt("rows", 0)
                                            if (c > 0 && r > 0) {
                                                mainHandler.post {
                                                    lastCols = c
                                                    lastRows = r
                                                }
                                                sendJson(
                                                    JSONObject()
                                                        .put("type", "resize")
                                                        .put("cols", c)
                                                        .put("rows", r),
                                                )
                                            }
                                        }
                                        "pasteRequest" -> pasteFromClipboard()
                                        "copy" -> {
                                            val data = obj.optString("data")
                                            if (data.isNotEmpty()) {
                                                mainHandler.post {
                                                    copyToClipboard(context, data)
                                                    store.showToast(store.t("copied"))
                                                }
                                            }
                                        }
                                    }
                                },
                                "PebbleTerm",
                            )
                            loadUrl("file:///android_asset/terminal-embed.html")
                            webViewRef = this
                        }
                    },
                    onRelease = { wv ->
                        if (webViewRef === wv) webViewRef = null
                        wv.removeJavascriptInterface("PebbleTerm")
                        wv.destroy()
                    },
                )
                DropdownMenu(
                    expanded = contextMenuExpanded,
                    onDismissRequest = { contextMenuExpanded = false },
                ) {
                    DropdownMenuItem(
                        text = { Text(text = store.t("terminalPaste"), fontSize = PebbleFont.body) },
                        onClick = {
                            contextMenuExpanded = false
                            pasteFromClipboard()
                        },
                    )
                    DropdownMenuItem(
                        text = { Text(text = store.t("terminalCopy"), fontSize = PebbleFont.body) },
                        onClick = {
                            contextMenuExpanded = false
                            copyFromTerminal()
                        },
                    )
                    DropdownMenuItem(
                        text = { Text(text = store.t("terminalSelectAll"), fontSize = PebbleFont.body) },
                        onClick = {
                            contextMenuExpanded = false
                            mainHandler.post {
                                webViewRef?.evaluateJavascript(
                                    "window.__pebbleTerm && window.__pebbleTerm.selectAll();",
                                    null,
                                )
                            }
                        },
                    )
                    DropdownMenuItem(
                        text = { Text(text = store.t("terminalClear"), fontSize = PebbleFont.body) },
                        onClick = {
                            contextMenuExpanded = false
                            clearTerminal()
                        },
                    )
                }
            }
        }
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .background(p.stagePill)
                .padding(horizontal = 6.dp, vertical = 4.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Row(
                modifier = Modifier
                    .weight(1f)
                    .horizontalScroll(rememberScrollState()),
                horizontalArrangement = Arrangement.spacedBy(4.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                val keyBtnMod = Modifier
                    .widthIn(min = 44.dp)
                    .heightIn(min = 44.dp)
                    .clip(RoundedCornerShape(8.dp))
                val keyPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp)

                TextButton(
                    onClick = { pasteFromClipboard() },
                    contentPadding = keyPadding,
                    modifier = keyBtnMod,
                ) {
                    Text(
                        text = store.t("terminalPaste"),
                        color = p.stageText,
                        fontFamily = MonoFont,
                        fontSize = PebbleFont.caption,
                        fontWeight = FontWeight.SemiBold,
                    )
                }
                TextButton(
                    onClick = { copyFromTerminal() },
                    contentPadding = keyPadding,
                    modifier = keyBtnMod,
                ) {
                    Text(
                        text = store.t("terminalCopy"),
                        color = p.stageText,
                        fontFamily = MonoFont,
                        fontSize = PebbleFont.caption,
                        fontWeight = FontWeight.SemiBold,
                    )
                }
                listOf(
                    "Ctrl+C" to "\u0003",
                    "Tab" to "\t",
                    "Esc" to "\u001B",
                    "↑" to "\u001B[A",
                    "↓" to "\u001B[B",
                    "←" to "\u001B[D",
                    "→" to "\u001B[C",
                    "Ctrl+D" to "\u0004",
                    "Ctrl+L" to "\u000C",
                    "Ctrl+Z" to "\u001A",
                ).forEach { (label, seq) ->
                    TextButton(
                        onClick = { sendInput(seq) },
                        contentPadding = keyPadding,
                        modifier = keyBtnMod,
                    ) {
                        Text(
                            text = label,
                            color = p.stageText,
                            fontFamily = MonoFont,
                            fontSize = PebbleFont.caption,
                            fontWeight = FontWeight.SemiBold,
                        )
                    }
                }
            }
            IconButton(
                onClick = {
                    if (imeVisible) {
                        hideKeyboard()
                    } else {
                        focusTerminal(showKeyboard = true)
                    }
                },
            ) {
                Icon(
                    painter = painterResource(
                        if (imeVisible) PebbleIcons.KeyboardArrowDown else PebbleIcons.Keyboard,
                    ),
                    contentDescription = store.t(
                        if (imeVisible) "terminalHideKeyboard" else "terminalShowKeyboard",
                    ),
                    tint = p.stageText,
                    modifier = Modifier.size(20.dp),
                )
            }
        }
    }
}
