package ai.pebble.android.ui.desktop

import android.os.Handler
import android.os.Looper
import android.os.SystemClock
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import ai.pebble.android.data.ApiClient
import ai.pebble.android.data.HubJson
import ai.pebble.android.data.SharedHttp
import ai.pebble.android.data.asDisplayString
import ai.pebble.android.data.mapToJsonObject
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.json.doubleOrNull
import kotlinx.serialization.json.intOrNull
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.longOrNull
import okhttp3.Request
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicLong

data class DesktopDisplayMetrics(
    val logicalX: Double = 0.0,
    val logicalY: Double = 0.0,
    val logicalWidth: Double = 0.0,
    val logicalHeight: Double = 0.0,
    val pixelWidth: Double = 0.0,
    val pixelHeight: Double = 0.0,
) {
    fun toStreamMeta(): DesktopStreamMeta? {
        val iw = if (pixelWidth > 0.0) pixelWidth else logicalWidth
        val ih = if (pixelHeight > 0.0) pixelHeight else logicalHeight
        if (iw <= 0.0 || ih <= 0.0) return null
        val lw = if (logicalWidth > 0.0) logicalWidth else iw
        val lh = if (logicalHeight > 0.0) logicalHeight else ih
        return DesktopStreamMeta(
            imageWidth = iw,
            imageHeight = ih,
            logicalX = logicalX,
            logicalY = logicalY,
            logicalWidth = lw,
            logicalHeight = lh,
        )
    }
}

data class DesktopControlPermissions(
    val screenRecording: String = "",
    val accessibility: String = "",
)

data class DesktopControlInputEvent(
    val kind: String,
    val nx: Double? = null,
    val ny: Double? = null,
    val x: Double? = null,
    val y: Double? = null,
    val button: String? = null,
    val clickCount: Int? = null,
    val dx: Double? = null,
    val dy: Double? = null,
    val key: String? = null,
    val code: String? = null,
    val shift: Boolean = false,
    val ctrl: Boolean = false,
    val alt: Boolean = false,
    val meta: Boolean = false,
    val text: String? = null,
) {
    fun toMap(): Map<String, Any?> {
        val out = LinkedHashMap<String, Any?>()
        out["kind"] = kind
        if (nx != null && nx.isFinite()) out["nx"] = nx
        if (ny != null && ny.isFinite()) out["ny"] = ny
        if (x != null && x.isFinite()) out["x"] = x
        if (y != null && y.isFinite()) out["y"] = y
        if (!button.isNullOrEmpty()) out["button"] = button
        if (clickCount != null && clickCount > 0) out["clickCount"] = clickCount
        if (dx != null && dx.isFinite()) out["dx"] = dx
        if (dy != null && dy.isFinite()) out["dy"] = dy
        if (!key.isNullOrEmpty()) out["key"] = key
        if (!code.isNullOrEmpty()) out["code"] = code
        if (shift) out["shift"] = true
        if (ctrl) out["ctrl"] = true
        if (alt) out["alt"] = true
        if (meta) out["meta"] = true
        if (text != null) out["text"] = text
        return out
    }
}

sealed interface DesktopControlMessage {
    data class Hello(
        val target: String,
        val canonicalTarget: String,
        val platform: String,
        val targetState: String,
        val displayMetrics: DesktopDisplayMetrics?,
        val inputEnabled: Boolean,
        val selfControl: Boolean = false,
        val permissions: DesktopControlPermissions,
        val screenOwner: String,
        val screenOwnerClientName: String = "",
    ) : DesktopControlMessage

    data class DisplayMetrics(
        val metrics: DesktopDisplayMetrics,
    ) : DesktopControlMessage

    data class Permissions(
        val permissions: DesktopControlPermissions,
    ) : DesktopControlMessage

    data class InputAck(
        val id: Long,
        val ok: Boolean,
        val code: String,
        val error: String,
        val ownerClientName: String = "",
        val editable: Boolean? = null,
    ) : DesktopControlMessage

    data class TargetState(
        val target: String,
        val state: String,
        val code: String,
        val error: String,
    ) : DesktopControlMessage

    data class ScreenState(
        val target: String,
        val owner: String,
        val ownerClientName: String = "",
    ) : DesktopControlMessage

    data class ClipboardData(
        val id: Long,
        val ok: Boolean,
        val text: String,
        val code: String,
        val error: String,
        val ownerClientName: String = "",
    ) : DesktopControlMessage

    data class Pong(val ts: Long) : DesktopControlMessage

    data class Error(
        val code: String,
        val error: String,
        val retryable: Boolean,
        val ownerClientName: String = "",
    ) : DesktopControlMessage
}

internal fun parseDisplayMetricsObj(obj: JsonObject?): DesktopDisplayMetrics? {
    if (obj == null) return null
    val lw = obj["logicalWidth"]?.jsonPrimitive?.doubleOrNull ?: 0.0
    val lh = obj["logicalHeight"]?.jsonPrimitive?.doubleOrNull ?: 0.0
    val pw = obj["pixelWidth"]?.jsonPrimitive?.doubleOrNull ?: 0.0
    val ph = obj["pixelHeight"]?.jsonPrimitive?.doubleOrNull ?: 0.0
    if (lw <= 0.0 && lh <= 0.0 && pw <= 0.0 && ph <= 0.0) return null
    return DesktopDisplayMetrics(
        logicalX = obj["logicalX"]?.jsonPrimitive?.doubleOrNull ?: 0.0,
        logicalY = obj["logicalY"]?.jsonPrimitive?.doubleOrNull ?: 0.0,
        logicalWidth = lw,
        logicalHeight = lh,
        pixelWidth = pw,
        pixelHeight = ph,
    )
}

internal fun parseControlPermissionsObj(obj: JsonObject?): DesktopControlPermissions {
    if (obj == null) return DesktopControlPermissions()
    return DesktopControlPermissions(
        screenRecording = obj["screenRecording"]?.asDisplayString().orEmpty(),
        accessibility = obj["accessibility"]?.asDisplayString().orEmpty(),
    )
}

fun parseControlTextMessage(text: String): DesktopControlMessage? = runCatching {
    val obj = HubJson.parseToJsonElement(text).jsonObject
    when (obj["type"]?.asDisplayString()?.lowercase()) {
        "hello" -> {
            val metrics = parseDisplayMetricsObj(obj["displayMetrics"] as? JsonObject)
            val perms = parseControlPermissionsObj(obj["permissions"] as? JsonObject)
            val screenObj = obj["screen"] as? JsonObject
            DesktopControlMessage.Hello(
                target = obj["target"]?.asDisplayString().orEmpty(),
                canonicalTarget = obj["canonicalTarget"]?.asDisplayString().orEmpty(),
                platform = obj["platform"]?.asDisplayString().orEmpty(),
                targetState = obj["targetState"]?.asDisplayString().orEmpty(),
                displayMetrics = metrics,
                inputEnabled = obj["inputEnabled"]?.jsonPrimitive?.booleanOrNull ?: true,
                selfControl = obj["selfControl"]?.jsonPrimitive?.booleanOrNull ?: false,
                permissions = perms,
                screenOwner = screenObj?.get("owner")?.asDisplayString().orEmpty(),
                screenOwnerClientName = screenObj?.get("ownerClientName")?.asDisplayString().orEmpty(),
            )
        }
        "display_metrics" -> {
            val metrics = parseDisplayMetricsObj(obj) ?: return@runCatching null
            DesktopControlMessage.DisplayMetrics(metrics)
        }
        "permissions" -> DesktopControlMessage.Permissions(parseControlPermissionsObj(obj))
        "input_ack" -> DesktopControlMessage.InputAck(
            id = obj["id"]?.jsonPrimitive?.longOrNull ?: 0L,
            ok = obj["ok"]?.jsonPrimitive?.booleanOrNull ?: false,
            code = obj["code"]?.asDisplayString().orEmpty(),
            error = obj["error"]?.asDisplayString().orEmpty(),
            ownerClientName = obj["ownerClientName"]?.asDisplayString().orEmpty(),
            editable = obj["editable"]?.jsonPrimitive?.booleanOrNull,
        )
        "target_state" -> DesktopControlMessage.TargetState(
            target = obj["target"]?.asDisplayString().orEmpty(),
            state = obj["state"]?.asDisplayString().orEmpty(),
            code = obj["code"]?.asDisplayString().orEmpty(),
            error = obj["error"]?.asDisplayString().orEmpty(),
        )
        "screen_state" -> DesktopControlMessage.ScreenState(
            target = obj["target"]?.asDisplayString().orEmpty(),
            owner = obj["owner"]?.asDisplayString().orEmpty(),
            ownerClientName = obj["ownerClientName"]?.asDisplayString().orEmpty(),
        )
        "clipboard_data" -> DesktopControlMessage.ClipboardData(
            id = obj["id"]?.jsonPrimitive?.longOrNull ?: 0L,
            ok = obj["ok"]?.jsonPrimitive?.booleanOrNull ?: false,
            text = obj["text"]?.asDisplayString().orEmpty(),
            code = obj["code"]?.asDisplayString().orEmpty(),
            error = obj["error"]?.asDisplayString().orEmpty(),
            ownerClientName = obj["ownerClientName"]?.asDisplayString().orEmpty(),
        )
        "pong" -> DesktopControlMessage.Pong(
            ts = obj["ts"]?.jsonPrimitive?.longOrNull ?: 0L,
        )
        "error" -> DesktopControlMessage.Error(
            code = obj["code"]?.asDisplayString().orEmpty(),
            error = obj["error"]?.asDisplayString().orEmpty(),
            retryable = obj["retryable"]?.jsonPrimitive?.booleanOrNull ?: true,
            ownerClientName = obj["ownerClientName"]?.asDisplayString().orEmpty(),
        )
        else -> null
    }
}.getOrNull()

fun buildControlInputJson(id: Long, event: DesktopControlInputEvent): String =
    mapToJsonObject(
        mapOf(
            "type" to "input",
            "id" to id,
            "event" to event.toMap(),
        ),
    ).toString()

fun buildControlInputMapJson(id: Long, event: Map<String, Any?>): String =
    mapToJsonObject(
        mapOf(
            "type" to "input",
            "id" to id,
            "event" to event,
        ),
    ).toString()

fun buildControlBlurJson(): String = """{"type":"blur"}"""

fun buildControlPingJson(tsMs: Long): String =
    mapToJsonObject(mapOf("type" to "ping", "ts" to tsMs)).toString()

fun buildControlClipboardGetJson(id: Long): String =
    mapToJsonObject(mapOf("type" to "clipboard_get", "id" to id)).toString()

fun buildControlClipboardSetJson(id: Long, text: String): String =
    mapToJsonObject(mapOf("type" to "clipboard_set", "id" to id, "text" to text)).toString()

class DesktopControlClient {
    var connected by mutableStateOf(false)
        private set
    var displayMetrics by mutableStateOf<DesktopDisplayMetrics?>(null)
        private set
    var permissions by mutableStateOf(DesktopControlPermissions())
        private set
    var inputEnabled by mutableStateOf(true)
        private set
    var selfControl by mutableStateOf(false)
        private set
    var targetState by mutableStateOf("")
        private set
    var screenOwner by mutableStateOf("")
        private set
    var screenOwnerClientName by mutableStateOf("")
        private set
    var accessibilityDenied by mutableStateOf(false)
        private set
    var lastClipboardText by mutableStateOf("")
        private set
    var lastClipboardSeq by mutableStateOf(0L)
        private set
    var screenRecordingDenied by mutableStateOf(false)
        private set
    var inputWarningCode by mutableStateOf("")
        private set
    var inputWarningMessage by mutableStateOf("")
        private set
    var controlHolderName by mutableStateOf("")
        private set
    var remotePlatform by mutableStateOf("")
        private set
    var lastAckEditable by mutableStateOf(false)
        private set
    var lastAckEditableSeq by mutableIntStateOf(0)
        private set

    private val mainHandler = Handler(Looper.getMainLooper())
    private val stateLock = Any()
    private val nextInputId = AtomicLong(0L)

    private var ws: WebSocket? = null
    @Volatile
    private var connGen: Long = 0L
    private var activeUrl: String = ""
    private var activeToken: String = ""
    private var wantActive: Boolean = false
    private var backoffIndex: Int = 0
    private var connectedSinceMs: Long = 0L
    private var lastActivityMs: Long = 0L

    private var pendingMove: DesktopControlInputEvent? = null
    private var moveFlushScheduled: Boolean = false
    private var lastMoveSentMs: Long = 0L

    private var connectTimeoutRunnable: Runnable? = null
    private var pingRunnable: Runnable? = null
    private var reconnectRunnable: Runnable? = null

    private val moveFlushRunnable = Runnable {
        val toSend: DesktopControlInputEvent?
        val socket: WebSocket?
        synchronized(stateLock) {
            moveFlushScheduled = false
            toSend = pendingMove
            pendingMove = null
            socket = ws
            if (toSend != null && socket != null) {
                lastMoveSentMs = SystemClock.elapsedRealtime()
            }
        }
        if (toSend != null && socket != null) {
            socket.send(buildControlInputJson(0L, toSend))
        }
    }

    fun sync(url: String?, token: String, active: Boolean) {
        if (!active || url.isNullOrBlank()) {
            disconnect()
            return
        }
        wantActive = true
        val existingWs = synchronized(stateLock) { ws }
        if (existingWs != null && activeUrl == url && activeToken == token) {
            return
        }
        if (activeUrl != url) {
            clearTransientState()
        }
        connect(url, token)
    }

    fun reconnectNow() {
        val url = activeUrl
        val tok = activeToken
        if (!wantActive || url.isBlank()) return
        backoffIndex = 0
        connect(url, tok)
    }

    fun dismissInputWarning() {
        accessibilityDenied = false
        inputWarningCode = ""
        inputWarningMessage = ""
        controlHolderName = ""
        remotePlatform = ""
        lastAckEditable = false
    }

    fun sendMove(event: DesktopControlInputEvent): Boolean {
        var immediateSocket: WebSocket? = null
        var scheduleDelay = -1L
        synchronized(stateLock) {
            val cur = ws ?: return false
            val now = SystemClock.elapsedRealtime()
            val elapsed = now - lastMoveSentMs
            if (!moveFlushScheduled && elapsed >= 16L) {
                pendingMove = null
                lastMoveSentMs = now
                immediateSocket = cur
            } else {
                pendingMove = event
                if (!moveFlushScheduled) {
                    moveFlushScheduled = true
                    scheduleDelay = (16L - elapsed).coerceIn(1L, 16L)
                }
            }
        }
        if (immediateSocket != null) {
            return immediateSocket.send(buildControlInputJson(0L, event))
        }
        if (scheduleDelay >= 0L) {
            mainHandler.postDelayed(moveFlushRunnable, scheduleDelay)
        }
        return true
    }

    fun sendDiscreteInput(event: DesktopControlInputEvent): Long {
        val socket = synchronized(stateLock) {
            if (event.x != null || event.nx != null) {
                pendingMove = null
            }
            ws
        } ?: return -1L
        val id = nextInputId.incrementAndGet()
        val ok = socket.send(buildControlInputJson(id, event))
        return if (ok) id else -1L
    }

    fun sendBlur() {
        val socket = synchronized(stateLock) {
            pendingMove = null
            ws
        } ?: return
        socket.send(buildControlBlurJson())
    }

    fun sendClipboardGet(): Boolean {
        val socket = synchronized(stateLock) { ws } ?: return false
        val id = nextInputId.incrementAndGet()
        return socket.send(buildControlClipboardGetJson(id))
    }

    fun sendClipboardSet(text: String): Boolean {
        val socket = synchronized(stateLock) { ws } ?: return false
        val id = nextInputId.incrementAndGet()
        return socket.send(buildControlClipboardSetJson(id, text))
    }

    fun disconnect() {
        wantActive = false
        cancelTimers()
        mainHandler.removeCallbacks(moveFlushRunnable)
        val prevWs: WebSocket?
        synchronized(stateLock) {
            connGen += 1L
            prevWs = ws
            ws = null
            pendingMove = null
            moveFlushScheduled = false
        }
        prevWs?.cancel()
        activeUrl = ""
        activeToken = ""
        backoffIndex = 0
        connected = false
    }

    fun dispose() {
        disconnect()
        clearTransientState()
    }

    private fun clearTransientState() {
        displayMetrics = null
        permissions = DesktopControlPermissions()
        inputEnabled = true
        selfControl = false
        targetState = ""
        screenOwner = ""
        screenOwnerClientName = ""
        accessibilityDenied = false
        screenRecordingDenied = false
        inputWarningCode = ""
        inputWarningMessage = ""
        controlHolderName = ""
        remotePlatform = ""
        lastAckEditable = false
    }

    private fun cancelTimers() {
        connectTimeoutRunnable?.let { mainHandler.removeCallbacks(it) }
        connectTimeoutRunnable = null
        pingRunnable?.let { mainHandler.removeCallbacks(it) }
        pingRunnable = null
        reconnectRunnable?.let { mainHandler.removeCallbacks(it) }
        reconnectRunnable = null
    }

    private fun connect(url: String, token: String) {
        cancelTimers()
        mainHandler.removeCallbacks(moveFlushRunnable)
        val myGen: Long
        val prevWs: WebSocket?
        synchronized(stateLock) {
            myGen = ++connGen
            prevWs = ws
            ws = null
            pendingMove = null
            moveFlushScheduled = false
        }
        prevWs?.cancel()
        activeUrl = url
        activeToken = token
        connected = false

        val reqBuilder = ApiClient.attachClientHeaders(Request.Builder().url(url))
        if (token.isNotBlank()) {
            reqBuilder.addHeader("Authorization", "Bearer $token")
        }

        val attemptEnded = AtomicBoolean(false)
        val socket = SharedHttp.wsClient.newWebSocket(reqBuilder.build(), object : WebSocketListener() {
            override fun onOpen(webSocket: WebSocket, response: Response) {
                if (connGen != myGen) return
                val now = SystemClock.elapsedRealtime()
                synchronized(stateLock) {
                    if (connGen != myGen) return
                    connectedSinceMs = now
                    lastActivityMs = now
                }
                mainHandler.post {
                    if (connGen != myGen) return@post
                    connectTimeoutRunnable?.let { mainHandler.removeCallbacks(it) }
                    connectTimeoutRunnable = null
                    connected = true
                    startPingLoop(myGen)
                }
            }

            override fun onMessage(webSocket: WebSocket, text: String) {
                if (connGen != myGen) return
                synchronized(stateLock) {
                    if (connGen != myGen) return
                    lastActivityMs = SystemClock.elapsedRealtime()
                }
                val parsed = parseControlTextMessage(text) ?: return
                mainHandler.post {
                    if (connGen != myGen) return@post
                    applyMessage(parsed)
                }
            }

            override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) {
                handleDrop(webSocket, myGen, attemptEnded)
            }

            override fun onClosed(webSocket: WebSocket, code: Int, reason: String) {
                handleDrop(webSocket, myGen, attemptEnded)
            }
        })

        val stillCurrent = synchronized(stateLock) {
            if (connGen == myGen && !attemptEnded.get()) {
                ws = socket
                true
            } else {
                connGen == myGen
            }
        }
        if (!stillCurrent) {
            socket.cancel()
            return
        }

        val timeoutTask = Runnable {
            if (connGen != myGen) return@Runnable
            val isOpen = connected
            if (!isOpen) {
                socket.cancel()
                handleDrop(socket, myGen, attemptEnded)
            }
        }
        connectTimeoutRunnable = timeoutTask
        val connectTimeoutMs = if (url.contains("net=cellular")) 10_000L else DesktopV2Protocol.WS_CONNECT_TIMEOUT_MS
        mainHandler.postDelayed(timeoutTask, connectTimeoutMs)
    }

    private fun startPingLoop(myGen: Long) {
        pingRunnable?.let { mainHandler.removeCallbacks(it) }
        val task = object : Runnable {
            override fun run() {
                if (connGen != myGen) return
                val now = SystemClock.elapsedRealtime()
                val snap = synchronized(stateLock) {
                    if (connGen != myGen || ws == null) {
                        null
                    } else {
                        if (connectedSinceMs > 0L && now - connectedSinceMs >= DesktopV2Protocol.STREAMING_RESET_BACKOFF_MS) {
                            backoffIndex = 0
                        }
                        Triple(ws, lastActivityMs, connectedSinceMs)
                    }
                } ?: return
                val sock = snap.first ?: return
                val idleMs = now - snap.second
                if (idleMs > DesktopV2Protocol.PONG_TIMEOUT_MS) {
                    sock.cancel()
                    handleDrop(sock, myGen, AtomicBoolean(false))
                    return
                }
                sock.send(buildControlPingJson(System.currentTimeMillis()))
                mainHandler.postDelayed(this, DesktopV2Protocol.PING_INTERVAL_MS)
            }
        }
        pingRunnable = task
        mainHandler.postDelayed(task, DesktopV2Protocol.PING_INTERVAL_MS)
    }

    private fun applyMessage(msg: DesktopControlMessage) {
        when (msg) {
            is DesktopControlMessage.Hello -> {
                if (msg.displayMetrics != null) displayMetrics = msg.displayMetrics
                if (msg.platform.isNotEmpty()) remotePlatform = msg.platform
                permissions = msg.permissions
                inputEnabled = msg.inputEnabled
                selfControl = msg.selfControl
                if (msg.targetState.isNotEmpty()) targetState = msg.targetState
                if (msg.screenOwner.isNotEmpty()) screenOwner = msg.screenOwner
                if (msg.screenOwnerClientName.isNotEmpty()) screenOwnerClientName = msg.screenOwnerClientName
                screenRecordingDenied = msg.permissions.screenRecording == "denied" || msg.targetState == "permission_denied"
                if (msg.permissions.accessibility == "denied") {
                    accessibilityDenied = true
                    inputWarningCode = DesktopV2Protocol.ERR_ACCESSIBILITY_DENIED
                } else if (msg.permissions.accessibility == "granted") {
                    accessibilityDenied = false
                    if (inputWarningCode == DesktopV2Protocol.ERR_ACCESSIBILITY_DENIED) {
                        inputWarningCode = ""
                        inputWarningMessage = ""
                    }
                }
                if (msg.selfControl) {
                    inputWarningCode = DesktopV2Protocol.ERR_SELF_CONTROL_BLOCKED
                } else if (!msg.inputEnabled && inputWarningCode.isEmpty()) {
                    inputWarningCode = DesktopV2Protocol.ERR_INPUT_DISABLED
                } else if (msg.inputEnabled && inputWarningCode == DesktopV2Protocol.ERR_INPUT_DISABLED) {
                    inputWarningCode = ""
                    inputWarningMessage = ""
                }
            }
            is DesktopControlMessage.DisplayMetrics -> {
                displayMetrics = msg.metrics
            }
            is DesktopControlMessage.Permissions -> {
                permissions = msg.permissions
                screenRecordingDenied = msg.permissions.screenRecording == "denied"
                if (msg.permissions.accessibility == "denied") {
                    accessibilityDenied = true
                    inputWarningCode = DesktopV2Protocol.ERR_ACCESSIBILITY_DENIED
                } else if (msg.permissions.accessibility == "granted") {
                    accessibilityDenied = false
                    if (inputWarningCode == DesktopV2Protocol.ERR_ACCESSIBILITY_DENIED) {
                        inputWarningCode = ""
                        inputWarningMessage = ""
                    }
                }
            }
            is DesktopControlMessage.InputAck -> {
                if (msg.ok) {
                    if (accessibilityDenied) accessibilityDenied = false
                    if (inputWarningCode != DesktopV2Protocol.ERR_PEER_CONTROL_DISABLED &&
                        (inputWarningCode.isNotEmpty() || inputWarningMessage.isNotEmpty() || controlHolderName.isNotEmpty())
                    ) {
                        inputWarningCode = ""
                        inputWarningMessage = ""
                        controlHolderName = ""
                    }
                    if (msg.editable != null) {
                        lastAckEditable = msg.editable
                        lastAckEditableSeq += 1
                    }
                } else {
                    val code = msg.code.trim().lowercase()
                    if (code == DesktopV2Protocol.ERR_ACCESSIBILITY_DENIED && !accessibilityDenied) {
                        accessibilityDenied = true
                    }
                    if ((code == DesktopV2Protocol.ERR_INPUT_DISABLED || code == DesktopV2Protocol.ERR_SELF_CONTROL_BLOCKED) && inputEnabled) {
                        inputEnabled = false
                    }
                    if (code == DesktopV2Protocol.ERR_SELF_CONTROL_BLOCKED) {
                        selfControl = true
                    }
                    val holder = if (code == DesktopV2Protocol.ERR_CONTROL_HELD) {
                        msg.ownerClientName.ifBlank { screenOwnerClientName }
                    } else {
                        ""
                    }
                    if ((code.isNotEmpty() || msg.error.isNotEmpty()) &&
                        (inputWarningCode != code || inputWarningMessage != msg.error || controlHolderName != holder)
                    ) {
                        inputWarningCode = code
                        inputWarningMessage = msg.error
                        controlHolderName = holder
                    }
                }
            }
            is DesktopControlMessage.TargetState -> {
                ai.pebble.android.data.ClientDiagnosticsLogger.log(
                    if (msg.state == "live") "info" else "warn",
                    "desktop",
                    "control target_state",
                    mapOf("state" to msg.state, "code" to msg.code, "error" to msg.error),
                )
                if (msg.state.isNotEmpty()) targetState = msg.state
                if (msg.state == "permission_denied" || msg.code == DesktopV2Protocol.ERR_SCREEN_RECORDING_DENIED) {
                    screenRecordingDenied = true
                } else if (msg.state == "live") {
                    screenRecordingDenied = false
                }
            }
            is DesktopControlMessage.ScreenState -> {
                screenOwner = msg.owner
                screenOwnerClientName = msg.ownerClientName
                if (inputWarningCode == DesktopV2Protocol.ERR_CONTROL_HELD && msg.ownerClientName.isNotEmpty()) {
                    controlHolderName = msg.ownerClientName
                }
            }
            is DesktopControlMessage.Error -> {
                val code = msg.code.trim().lowercase()
                when (code) {
                    DesktopV2Protocol.ERR_SCREEN_RECORDING_DENIED -> screenRecordingDenied = true
                    DesktopV2Protocol.ERR_ACCESSIBILITY_DENIED -> {
                        accessibilityDenied = true
                        inputWarningCode = code
                        inputWarningMessage = msg.error
                        controlHolderName = ""
                    }
                    DesktopV2Protocol.ERR_CONTROL_HELD -> {
                        inputWarningCode = code
                        inputWarningMessage = msg.error
                        controlHolderName = msg.ownerClientName.ifBlank { screenOwnerClientName }
                    }
                    DesktopV2Protocol.ERR_INPUT_DISABLED,
                    DesktopV2Protocol.ERR_INPUT_OVERLOADED,
                    DesktopV2Protocol.ERR_PEER_CONTROL_DISABLED,
                    -> {
                        inputWarningCode = code
                        inputWarningMessage = msg.error
                        controlHolderName = ""
                    }
                }
            }
            is DesktopControlMessage.ClipboardData -> {
                val code = msg.code.trim().lowercase()
                if (!msg.ok && code == DesktopV2Protocol.ERR_CONTROL_HELD) {
                    inputWarningCode = code
                    inputWarningMessage = msg.error
                    controlHolderName = msg.ownerClientName.ifBlank { screenOwnerClientName }
                } else if (msg.ok && msg.text.isNotEmpty()) {
                    lastClipboardText = msg.text
                    lastClipboardSeq += 1L
                }
            }
            is DesktopControlMessage.Pong,
            -> Unit
        }
    }

    private fun handleDrop(webSocket: WebSocket, myGen: Long, attemptEnded: AtomicBoolean) {
        val now = SystemClock.elapsedRealtime()
        val shouldSchedule: Boolean
        synchronized(stateLock) {
            if (connGen != myGen) return
            attemptEnded.set(true)
            if (ws === webSocket) ws = null
            if (connectedSinceMs > 0L && now - connectedSinceMs >= DesktopV2Protocol.STREAMING_RESET_BACKOFF_MS) {
                backoffIndex = 0
            }
            connectedSinceMs = 0L
            shouldSchedule = wantActive && activeUrl.isNotBlank()
        }
        mainHandler.post {
            if (connGen != myGen) return@post
            connectTimeoutRunnable?.let { mainHandler.removeCallbacks(it) }
            connectTimeoutRunnable = null
            pingRunnable?.let { mainHandler.removeCallbacks(it) }
            pingRunnable = null
            connected = false
            if (shouldSchedule && wantActive && activeUrl.isNotBlank()) {
                val delayMs = DesktopV2Protocol.computeReconnectDelayMs(backoffIndex)
                backoffIndex = (backoffIndex + 1).coerceAtMost(DesktopV2Protocol.RECONNECT_BACKOFF_MS.lastIndex)
                val urlCopy = activeUrl
                val tokCopy = activeToken
                val retry = Runnable {
                    if (connGen != myGen || !wantActive || activeUrl != urlCopy) return@Runnable
                    connect(urlCopy, tokCopy)
                }
                reconnectRunnable?.let { mainHandler.removeCallbacks(it) }
                reconnectRunnable = retry
                mainHandler.postDelayed(retry, delayMs)
            }
        }
    }
}
