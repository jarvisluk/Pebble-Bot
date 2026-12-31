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
import androidx.compose.ui.platform.LocalWindowInfo
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.compose.LocalLifecycleOwner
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

import java.util.concurrent.atomic.AtomicBoolean

internal const val TERMINAL_COALESCE_WINDOW_MS: Long = 16L
internal const val TERMINAL_COALESCE_MAX_CHARS: Int = 64 * 1024

internal class TerminalOutputCoalescer(
    private val flushThresholdChars: Int = TERMINAL_COALESCE_MAX_CHARS,
) {
    private val lock = Any()
    private val chunks = ArrayList<String>(16)
    private var bufferedChars = 0

    fun enqueue(base64Chunk: String): Boolean {
        if (base64Chunk.isEmpty()) return false
        val clean = if (base64Chunk.indexOf('\'') < 0) base64Chunk else base64Chunk.replace("'", "")
        if (clean.isEmpty()) return false
        synchronized(lock) {
            chunks.add(clean)
            bufferedChars += clean.length
            return bufferedChars >= flushThresholdChars
        }
    }

    fun drainJsBatch(): String? {
        val batch: List<String>
        val totalChars: Int
        synchronized(lock) {
            if (chunks.isEmpty()) return null
            batch = ArrayList(chunks)
            totalChars = bufferedChars
            chunks.clear()
            bufferedChars = 0
        }
        return buildTerminalWriteBatchJs(batch, totalChars)
    }

    fun clear() {
        synchronized(lock) {
            chunks.clear()
            bufferedChars = 0
        }
    }

    fun pendingChunkCount(): Int = synchronized(lock) { chunks.size }
    fun pendingChars(): Int = synchronized(lock) { bufferedChars }
}

internal fun buildTerminalWriteBatchJs(chunks: List<String>, totalCharsHint: Int = 0): String? {
    if (chunks.isEmpty()) return null
    if (chunks.size == 1) {
        val single = chunks[0]
        val sb = StringBuilder(single.length + 64)
        sb.append("window.__pebbleTerm && window.__pebbleTerm.writeBase64('")
        sb.append(single)
        sb.append("');")
        return sb.toString()
    }
    val est = (if (totalCharsHint > 0) totalCharsHint else chunks.sumOf { it.length }) + chunks.size * 18 + 64
    val sb = StringBuilder(est)
    sb.append("window.__pebbleTerm && (function(t){")
    for (i in 0 until chunks.size) {
        sb.append("t.writeBase64('")
        sb.append(chunks[i])
        sb.append("');")
    }
    sb.append("})(window.__pebbleTerm);")
    return sb.toString()
}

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

internal const val TERMINAL_CLEAR_JSON = "{\"type\":\"clear\"}"

internal fun buildTerminalInputJson(data: String): String = buildString(data.length + 32) {
    append("{\"type\":\"input\",\"data\":")
    appendJsonQuoted(this, data)
    append('}')
}

internal fun buildTerminalResizeJson(cols: Int, rows: Int): String =
    "{\"type\":\"resize\",\"cols\":$cols,\"rows\":$rows}"

internal sealed interface TerminalWsMessage {
    data class Output(val data: String) : TerminalWsMessage
    data class Exit(val exitCode: Int) : TerminalWsMessage
    data class Disconnected(val reason: String) : TerminalWsMessage
}

internal sealed interface TerminalJsBridgeMessage {
    data class Ready(val cols: Int, val rows: Int) : TerminalJsBridgeMessage
    data class Input(val data: String) : TerminalJsBridgeMessage
    data class Resize(val cols: Int, val rows: Int) : TerminalJsBridgeMessage
    data object PasteRequest : TerminalJsBridgeMessage
    data class Copy(val data: String) : TerminalJsBridgeMessage
}

private fun skipJsonWs(s: String, start: Int): Int {
    var i = start
    val n = s.length
    while (i < n) {
        val c = s[i]
        if (c != ' ' && c != '\t' && c != '\r' && c != '\n') break
        i += 1
    }
    return i
}

private fun readJsonStringEnd(s: String, openQuoteIdx: Int): Int {
    val n = s.length
    var i = openQuoteIdx + 1
    while (i < n) {
        val c = s[i]
        if (c == '"') return i
        if (c == '\\') {
            i += 2
            continue
        }
        i += 1
    }
    return -1
}

private fun decodeJsonStringRange(s: String, openQuoteIdx: Int, closeQuoteIdx: Int): String {
    var firstSlash = -1
    var i = openQuoteIdx + 1
    while (i < closeQuoteIdx) {
        if (s[i] == '\\') {
            firstSlash = i
            break
        }
        i += 1
    }
    if (firstSlash < 0) return s.substring(openQuoteIdx + 1, closeQuoteIdx)
    val sb = StringBuilder(closeQuoteIdx - openQuoteIdx - 1)
    if (firstSlash > openQuoteIdx + 1) sb.append(s, openQuoteIdx + 1, firstSlash)
    var k = firstSlash
    while (k < closeQuoteIdx) {
        val c = s[k]
        if (c == '\\' && k + 1 < closeQuoteIdx) {
            when (val esc = s[k + 1]) {
                '"' -> { sb.append('"'); k += 2 }
                '\\' -> { sb.append('\\'); k += 2 }
                '/' -> { sb.append('/'); k += 2 }
                'b' -> { sb.append('\b'); k += 2 }
                'f' -> { sb.append('\u000C'); k += 2 }
                'n' -> { sb.append('\n'); k += 2 }
                'r' -> { sb.append('\r'); k += 2 }
                't' -> { sb.append('\t'); k += 2 }
                'u' -> {
                    if (k + 5 < closeQuoteIdx) {
                        var code = 0
                        var ok = true
                        for (d in 2..5) {
                            val ch = s[k + d]
                            val nib = when (ch) {
                                in '0'..'9' -> ch - '0'
                                in 'a'..'f' -> ch - 'a' + 10
                                in 'A'..'F' -> ch - 'A' + 10
                                else -> { ok = false; 0 }
                            }
                            if (!ok) break
                            code = (code shl 4) or nib
                        }
                        if (ok) {
                            sb.append(code.toChar())
                            k += 6
                        } else {
                            sb.append(esc)
                            k += 2
                        }
                    } else {
                        sb.append(esc)
                        k += 2
                    }
                }
                else -> { sb.append(esc); k += 2 }
            }
        } else {
            sb.append(c)
            k += 1
        }
    }
    return sb.toString()
}

private fun skipJsonValue(s: String, start: Int): Int {
    val n = s.length
    val i = skipJsonWs(s, start)
    if (i >= n) return -1
    return when (s[i]) {
        '"' -> {
            val end = readJsonStringEnd(s, i)
            if (end < 0) -1 else end + 1
        }
        '{', '[' -> {
            var depth = 0
            var k = i
            while (k < n) {
                when (s[k]) {
                    '"' -> {
                        val end = readJsonStringEnd(s, k)
                        if (end < 0) return -1
                        k = end + 1
                        continue
                    }
                    '{', '[' -> depth += 1
                    '}', ']' -> {
                        depth -= 1
                        if (depth == 0) return k + 1
                    }
                }
                k += 1
            }
            -1
        }
        else -> {
            var k = i
            while (k < n) {
                val c = s[k]
                if (c == ',' || c == '}' || c == ']' || c == ' ' || c == '\t' || c == '\r' || c == '\n') break
                k += 1
            }
            if (k == i) -1 else k
        }
    }
}

private fun parseJsonIntOrNull(s: String, start: Int, end: Int): Int? {
    if (start >= end) return null
    var i = start
    var neg = false
    if (s[i] == '-') {
        neg = true
        i += 1
        if (i >= end) return null
    }
    var acc = 0L
    var digits = 0
    while (i < end) {
        val c = s[i]
        if (c in '0'..'9') {
            acc = acc * 10L + (c - '0')
            digits += 1
            if (digits > 10) return null
            i += 1
        } else if (c == '.' || c == 'e' || c == 'E') {
            return s.substring(start, end).toDoubleOrNull()?.toInt()
        } else {
            return null
        }
    }
    val signed = if (neg) -acc else acc
    return if (signed in Int.MIN_VALUE.toLong()..Int.MAX_VALUE.toLong()) signed.toInt() else null
}

private inline fun scanFlatJsonObject(
    raw: String,
    onField: (keyStart: Int, keyEnd: Int, valStart: Int, valEnd: Int, isString: Boolean) -> Unit,
): Boolean {
    val n = raw.length
    var i = skipJsonWs(raw, 0)
    if (i >= n || raw[i] != '{') return false
    i = skipJsonWs(raw, i + 1)
    if (i >= n) return false
    if (raw[i] == '}') return true
    while (i < n) {
        if (raw[i] != '"') return false
        val keyClose = readJsonStringEnd(raw, i)
        if (keyClose < 0) return false
        val keyStart = i + 1
        i = skipJsonWs(raw, keyClose + 1)
        if (i >= n || raw[i] != ':') return false
        val valStart = skipJsonWs(raw, i + 1)
        if (valStart >= n) return false
        val isStr = raw[valStart] == '"'
        val valEnd = skipJsonValue(raw, valStart)
        if (valEnd < 0) return false
        onField(keyStart, keyClose, valStart, valEnd, isStr)
        i = skipJsonWs(raw, valEnd)
        if (i >= n) return false
        when (raw[i]) {
            ',' -> i = skipJsonWs(raw, i + 1)
            '}' -> return true
            else -> return false
        }
    }
    return false
}

private fun keyEquals(s: String, start: Int, end: Int, literal: String): Boolean {
    val len = literal.length
    return end - start == len && s.regionMatches(start, literal, 0, len)
}

internal fun parseTerminalWsMessage(text: String): TerminalWsMessage? {
    var type: String? = null
    var data: String? = null
    var reason: String? = null
    var exitCode: Int? = null
    val ok = scanFlatJsonObject(text) { ks, ke, vs, ve, isStr ->
        when {
            isStr && keyEquals(text, ks, ke, "type") -> type = decodeJsonStringRange(text, vs, ve - 1)
            isStr && keyEquals(text, ks, ke, "data") -> data = decodeJsonStringRange(text, vs, ve - 1)
            isStr && keyEquals(text, ks, ke, "reason") -> reason = decodeJsonStringRange(text, vs, ve - 1)
            !isStr && keyEquals(text, ks, ke, "exitCode") -> exitCode = parseJsonIntOrNull(text, vs, ve)
        }
    }
    if (!ok) return null
    return when (type) {
        "output" -> {
            val d = data
            if (!d.isNullOrEmpty()) TerminalWsMessage.Output(d) else null
        }
        "disconnected" -> TerminalWsMessage.Disconnected(reason?.takeIf { it.isNotBlank() } ?: "host_offline")
        "exit" -> TerminalWsMessage.Exit(exitCode ?: 0)
        else -> null
    }
}

internal fun parseTerminalJsBridgeMessage(raw: String): TerminalJsBridgeMessage? {
    var type: String? = null
    var data: String? = null
    var cols: Int? = null
    var rows: Int? = null
    val ok = scanFlatJsonObject(raw) { ks, ke, vs, ve, isStr ->
        when {
            isStr && keyEquals(raw, ks, ke, "type") -> type = decodeJsonStringRange(raw, vs, ve - 1)
            isStr && keyEquals(raw, ks, ke, "data") -> data = decodeJsonStringRange(raw, vs, ve - 1)
            !isStr && keyEquals(raw, ks, ke, "cols") -> cols = parseJsonIntOrNull(raw, vs, ve)
            !isStr && keyEquals(raw, ks, ke, "rows") -> rows = parseJsonIntOrNull(raw, vs, ve)
        }
    }
    if (!ok) return null
    return when (type) {
        "ready" -> TerminalJsBridgeMessage.Ready(cols = cols ?: 80, rows = rows ?: 24)
        "input" -> {
            val d = data
            if (!d.isNullOrEmpty()) TerminalJsBridgeMessage.Input(d) else null
        }
        "resize" -> TerminalJsBridgeMessage.Resize(cols = cols ?: 0, rows = rows ?: 0)
        "pasteRequest" -> TerminalJsBridgeMessage.PasteRequest
        "copy" -> {
            val d = data
            if (!d.isNullOrEmpty()) TerminalJsBridgeMessage.Copy(d) else null
        }
        else -> null
    }
}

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
    val isWindowFocused = LocalWindowInfo.current.isWindowFocused
    val lifecycleOwner = LocalLifecycleOwner.current
    var terminalHasFocus by remember(terminalId) { mutableStateOf(false) }
    val shouldShowTerminalKeyBar = DesktopSoftKeyboardPolicy.shouldShowAccessoryBar(
        isReadOnly = !isActive,
        isWindowFocused = isWindowFocused,
        isImeVisible = imeVisible,
        isInputOwned = terminalHasFocus,
    )
    val session = store.terminalsById[terminalId]

    var targetMenuExpanded by remember { mutableStateOf(false) }
    var contextMenuExpanded by remember(terminalId) { mutableStateOf(false) }
    var connected by remember(terminalId) { mutableStateOf(false) }
    var exitCode by remember(terminalId) {
        mutableStateOf(if (session?.status == "exited") (session.exitCode ?: 0) else null)
    }
    var disconnectReason by remember(terminalId) {
        mutableStateOf(if (session?.status == "disconnected") (session.disconnectReason ?: "host_offline") else "")
    }
    LaunchedEffect(session?.status, session?.exitCode, session?.disconnectReason) {
        when (session?.status) {
            "disconnected" -> {
                exitCode = null
                disconnectReason = session.disconnectReason?.takeIf { it.isNotBlank() } ?: "host_offline"
            }
            "exited" -> {
                disconnectReason = ""
                exitCode = session.exitCode ?: 0
            }
        }
    }
    var handingBack by remember(terminalId) { mutableStateOf(false) }
    var reconnectSeq by remember(terminalId) { mutableStateOf(0) }
    var webReady by remember(terminalId) { mutableStateOf(false) }
    val outputCoalescer = remember(terminalId) { TerminalOutputCoalescer() }
    val flushScheduled = remember(terminalId) { AtomicBoolean(false) }
    var lastCols by remember(terminalId) { mutableStateOf(80) }
    var lastRows by remember(terminalId) { mutableStateOf(24) }
    var webViewRef by remember(terminalId) { mutableStateOf<WebView?>(null) }
    var socketRef by remember(terminalId) { mutableStateOf<WebSocket?>(null) }

    fun sendRawJson(payload: String) {
        socketRef?.send(payload)
    }

    fun flushCoalescedOutputOnMain() {
        flushScheduled.set(false)
        if (!webReady) return
        val wv = webViewRef ?: return
        val js = outputCoalescer.drainJsBatch() ?: return
        wv.evaluateJavascript(js, null)
    }

    val flushOutputRunnable = remember(terminalId) { Runnable { flushCoalescedOutputOnMain() } }

    fun enqueueTerminalOutput(b64: String) {
        val hitThreshold = outputCoalescer.enqueue(b64)
        if (hitThreshold) {
            if (flushScheduled.compareAndSet(false, true)) {
                mainHandler.post(flushOutputRunnable)
            } else {
                mainHandler.removeCallbacks(flushOutputRunnable)
                mainHandler.post(flushOutputRunnable)
            }
        } else if (flushScheduled.compareAndSet(false, true)) {
            mainHandler.postDelayed(flushOutputRunnable, TERMINAL_COALESCE_WINDOW_MS)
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
        terminalHasFocus = false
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

    DisposableEffect(lifecycleOwner) {
        val obs = LifecycleEventObserver { _, event ->
            if (event == Lifecycle.Event.ON_PAUSE || event == Lifecycle.Event.ON_STOP) {
                hideKeyboard()
            }
        }
        lifecycleOwner.lifecycle.addObserver(obs)
        onDispose { lifecycleOwner.lifecycle.removeObserver(obs) }
    }

    fun sendInput(seq: String) {
        sendRawJson(buildTerminalInputJson(seq))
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
                sendRawJson(buildTerminalInputJson(normalized))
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
        sendRawJson(TERMINAL_CLEAR_JSON)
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
                        webSocket.send(buildTerminalResizeJson(lastCols, lastRows))
                    }
                }

                override fun onMessage(webSocket: WebSocket, text: String) {
                    when (val msg = parseTerminalWsMessage(text)) {
                        is TerminalWsMessage.Output -> enqueueTerminalOutput(msg.data)
                        is TerminalWsMessage.Disconnected -> mainHandler.post {
                            exitCode = null
                            disconnectReason = msg.reason
                            connected = false
                        }
                        is TerminalWsMessage.Exit -> mainHandler.post {
                            disconnectReason = ""
                            exitCode = msg.exitCode
                        }
                        null -> Unit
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
            mainHandler.removeCallbacks(flushOutputRunnable)
            flushScheduled.set(false)
            outputCoalescer.clear()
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

    val currentTargetId = session?.target?.takeIf { it.isNotBlank() } ?: store.effectiveSelfDesktopTarget
    val targetOptions = remember(store.terminalTargets, currentTargetId, session?.targetName, store.langRevision, store.serverInfo, store.clusterStatus) {
        val fallbackId = store.effectiveSelfDesktopTarget
        val base = store.terminalTargets.ifEmpty {
            listOf(
                TerminalTarget(
                    id = fallbackId,
                    name = store.effectiveSelfDeviceName.ifEmpty { fallbackId },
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
                local = store.isLocalDesktopTarget(currentTargetId),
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
                                val itemTitle = item.displayName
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
                val isDisconnected = disconnectReason.isNotEmpty() || session?.status == "disconnected"
                val discLabel = if (disconnectReason == "host_offline" || session?.disconnectReason == "host_offline") {
                    store.t("terminalHostOffline")
                } else {
                    store.t("terminalDisconnected")
                }
                if (isDisconnected) {
                    Text(
                        text = discLabel,
                        color = p.danger,
                        fontSize = PebbleFont.caption,
                        maxLines = 1,
                    )
                } else if (exitCode != null) {
                    Text(
                        text = store.t("terminalExited", mapOf("code" to exitCode.toString())),
                        color = p.mute,
                        fontSize = PebbleFont.caption,
                        maxLines = 1,
                    )
                } else if (!connected) {
                    Text(
                        text = store.t("terminalDisconnected"),
                        color = p.mute,
                        fontSize = PebbleFont.caption,
                        maxLines = 1,
                    )
                }
            }
            val needsReconnect = (!connected || disconnectReason.isNotEmpty() || session?.status == "disconnected") && exitCode == null
            if (needsReconnect) {
                TextButton(
                    onClick = {
                        if ((disconnectReason.isNotEmpty() || session?.status == "disconnected") && onSelectTarget != null) {
                            onSelectTarget(currentTargetId)
                        } else {
                            disconnectReason = ""
                            reconnectSeq += 1
                        }
                    },
                ) {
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
                            setOnFocusChangeListener { _, hasFocus ->
                                mainHandler.post { terminalHasFocus = hasFocus }
                            }
                            webViewClient = WebViewClient()
                            addJavascriptInterface(
                                TerminalJsBridge { raw ->
                                    when (val msg = parseTerminalJsBridgeMessage(raw)) {
                                        is TerminalJsBridgeMessage.Ready -> mainHandler.post {
                                            webReady = true
                                            val c = msg.cols
                                            val r = msg.rows
                                            if (c > 0 && r > 0) {
                                                lastCols = c
                                                lastRows = r
                                            }
                                            if (outputCoalescer.pendingChunkCount() > 0) {
                                                mainHandler.removeCallbacks(flushOutputRunnable)
                                                flushCoalescedOutputOnMain()
                                            }
                                            if (connected) {
                                                sendRawJson(buildTerminalResizeJson(lastCols, lastRows))
                                            }
                                        }
                                        is TerminalJsBridgeMessage.Input -> {
                                            sendRawJson(buildTerminalInputJson(msg.data))
                                        }
                                        is TerminalJsBridgeMessage.Resize -> {
                                            val c = msg.cols
                                            val r = msg.rows
                                            if (c > 0 && r > 0) {
                                                mainHandler.post {
                                                    lastCols = c
                                                    lastRows = r
                                                }
                                                sendRawJson(buildTerminalResizeJson(c, r))
                                            }
                                        }
                                        TerminalJsBridgeMessage.PasteRequest -> pasteFromClipboard()
                                        is TerminalJsBridgeMessage.Copy -> {
                                            mainHandler.post {
                                                copyToClipboard(context, msg.data)
                                                store.showToast(store.t("copied"))
                                            }
                                        }
                                        null -> Unit
                                    }
                                },
                                "PebbleTerm",
                            )
                            loadUrl("file:///android_asset/terminal-embed.html")
                            webViewRef = this
                        }
                    },
                    onRelease = { wv ->
                        terminalHasFocus = false
                        if (webViewRef === wv) webViewRef = null
                        wv.setOnFocusChangeListener(null)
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
        if (shouldShowTerminalKeyBar) {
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
                    hideKeyboard()
                },
            ) {
                Icon(
                    painter = painterResource(PebbleIcons.KeyboardArrowDown),
                    contentDescription = store.t("terminalHideKeyboard"),
                    tint = p.stageText,
                    modifier = Modifier.size(20.dp),
                )
            }
        }
        }
    }
}
