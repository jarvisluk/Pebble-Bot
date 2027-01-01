package ai.pebble.android.ui.desktop

import android.os.Handler
import android.os.Looper
import android.os.SystemClock
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import ai.pebble.android.data.ApiClient
import ai.pebble.android.data.HubJson
import ai.pebble.android.data.SharedHttp
import ai.pebble.android.data.asDisplayString
import ai.pebble.android.data.mapToJsonObject
import kotlinx.serialization.json.JsonArray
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

@Immutable
data class DesktopDisplayInfo(
    val id: String,
    val name: String = "",
    val width: Int = 0,
    val height: Int = 0,
    val logicalWidth: Int = 0,
    val logicalHeight: Int = 0,
    val scale: Double = 1.0,
    val primary: Boolean = false,
)

@Immutable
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

@Immutable
data class DesktopControlPermissions(val screenRecording: String = "", val accessibility: String = "")

@Immutable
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
    val scrollUnit: String? = null,
    val key: String? = null,
    val code: String? = null,
    val shift: Boolean = false,
    val ctrl: Boolean = false,
    val alt: Boolean = false,
    val meta: Boolean = false,
    val text: String? = null,
    val relative: Boolean = false,
    val gesture: String? = null,
    val scale: Double? = null,
    val phase: String? = null,
    val momentumPhase: String? = null,
    val pressure: Double? = null,
    val tiltX: Double? = null,
    val tiltY: Double? = null,
    val pointerType: String? = null,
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
        if (!scrollUnit.isNullOrEmpty()) out["scrollUnit"] = scrollUnit
        if (!key.isNullOrEmpty()) out["key"] = key
        if (!code.isNullOrEmpty()) out["code"] = code
        if (shift) out["shift"] = true
        if (ctrl) out["ctrl"] = true
        if (alt) out["alt"] = true
        if (meta) out["meta"] = true
        if (text != null) out["text"] = text
        if (relative) out["relative"] = true
        if (!gesture.isNullOrEmpty()) out["gesture"] = gesture
        if (scale != null && scale.isFinite()) out["scale"] = scale
        if (!phase.isNullOrEmpty()) out["phase"] = phase
        if (!momentumPhase.isNullOrEmpty()) out["momentumPhase"] = momentumPhase
        if (pressure != null && pressure.isFinite()) out["pressure"] = pressure
        if (tiltX != null && tiltX.isFinite()) out["tiltX"] = tiltX
        if (tiltY != null && tiltY.isFinite()) out["tiltY"] = tiltY
        if (!pointerType.isNullOrEmpty()) out["pointerType"] = pointerType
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
        val displays: List<DesktopDisplayInfo> = emptyList(),
        val activeDisplayId: String = "",
        val curtain: Boolean = false,
        val lockOnDisconnect: Boolean = false,
        val viewOnly: Boolean? = null,
    ) : DesktopControlMessage

    data class ControlRole(val viewOnly: Boolean, val reason: String = "") : DesktopControlMessage

    data class DisplayMetrics(
        val metrics: DesktopDisplayMetrics,
        val displays: List<DesktopDisplayInfo> = emptyList(),
        val activeDisplayId: String = "",
    ) : DesktopControlMessage
    data class Displays(val displays: List<DesktopDisplayInfo>, val activeDisplayId: String = "") : DesktopControlMessage
    data class CursorShape(val shape: String) : DesktopControlMessage
    data class SessionOptions(val curtain: Boolean? = null, val lockOnDisconnect: Boolean? = null) : DesktopControlMessage
    data class Permissions(val permissions: DesktopControlPermissions) : DesktopControlMessage
    data class InputAck(
        val id: Long,
        val ok: Boolean,
        val code: String,
        val error: String,
        val ownerClientName: String = "",
        val editable: Boolean? = null,
    ) : DesktopControlMessage
    data class FocusEditable(val id: Long = 0L, val editable: Boolean) : DesktopControlMessage

    data class TargetState(val target: String, val state: String, val code: String, val error: String) : DesktopControlMessage
    data class ScreenState(
        val target: String,
        val owner: String,
        val ownerClientName: String = "",
        val curtainActive: Boolean? = null,
    ) : DesktopControlMessage
    data class ClipboardData(
        val id: Long,
        val ok: Boolean,
        val text: String,
        val code: String,
        val error: String,
        val ownerClientName: String = "",
        val mime: String = "text/plain",
        val imageBase64: String = "",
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

internal fun parseDisplaysArray(arr: JsonArray?): List<DesktopDisplayInfo> {
    if (arr == null || arr.isEmpty()) return emptyList()
    val out = ArrayList<DesktopDisplayInfo>(arr.size)
    for (elem in arr) {
        val item = elem as? JsonObject ?: continue
        val id = item["id"]?.asDisplayString().orEmpty().trim()
        if (id.isEmpty()) continue
        out.add(
            DesktopDisplayInfo(
                id = id,
                name = item["name"]?.asDisplayString().orEmpty().trim(),
                width = item["width"]?.jsonPrimitive?.intOrNull
                    ?: item["pixelWidth"]?.jsonPrimitive?.intOrNull ?: 0,
                height = item["height"]?.jsonPrimitive?.intOrNull
                    ?: item["pixelHeight"]?.jsonPrimitive?.intOrNull ?: 0,
                logicalWidth = item["logicalWidth"]?.jsonPrimitive?.intOrNull ?: 0,
                logicalHeight = item["logicalHeight"]?.jsonPrimitive?.intOrNull ?: 0,
                scale = item["scale"]?.jsonPrimitive?.doubleOrNull ?: 1.0,
                primary = item["primary"]?.jsonPrimitive?.booleanOrNull
                    ?: item["isPrimary"]?.jsonPrimitive?.booleanOrNull ?: false,
            ),
        )
    }
    return out
}

internal fun parseControlPermissionsObj(obj: JsonObject?): DesktopControlPermissions {
    if (obj == null) return DesktopControlPermissions()
    return DesktopControlPermissions(
        screenRecording = obj["screenRecording"]?.asDisplayString().orEmpty(),
        accessibility = obj["accessibility"]?.asDisplayString().orEmpty(),
    )
}

private fun skipJsonWs(s: String, from: Int, end: Int): Int {
    var i = from
    while (i < end) {
        val c = s[i]
        if (c != ' ' && c != '\t' && c != '\n' && c != '\r') break
        i++
    }
    return i
}

internal fun normalizeAsciiLowerTrimmed(raw: String, fallback: String = ""): String {
    val n = raw.length
    if (n == 0) return fallback
    var needsChange = raw[0] <= ' ' || raw[n - 1] <= ' '
    if (!needsChange) {
        for (i in 0 until n) {
            val c = raw[i]
            if (c in 'A'..'Z') {
                needsChange = true
                break
            }
        }
    }
    if (!needsChange) return raw
    return raw.trim().lowercase().ifEmpty { fallback }
}

private fun kindMatchesMouseUp(raw: String): Boolean {
    val n = raw.length
    if (n == 0) return false
    if (raw[0] <= ' ' || raw[n - 1] <= ' ') {
        val k = raw.trim()
        return k.equals("up", ignoreCase = true) ||
            k.equals("mouse_up", ignoreCase = true) ||
            k.equals("mouseup", ignoreCase = true)
    }
    return when (n) {
        2 -> raw.equals("up", ignoreCase = true)
        7 -> raw.equals("mouseup", ignoreCase = true)
        8 -> raw.equals("mouse_up", ignoreCase = true)
        else -> false
    }
}

private fun kindMatchesMouseDown(raw: String): Boolean {
    val n = raw.length
    if (n == 0) return false
    if (raw[0] <= ' ' || raw[n - 1] <= ' ') {
        val k = raw.trim()
        return k.equals("down", ignoreCase = true) ||
            k.equals("mouse_down", ignoreCase = true) ||
            k.equals("mousedown", ignoreCase = true)
    }
    return when (n) {
        4 -> raw.equals("down", ignoreCase = true)
        9 -> raw.equals("mousedown", ignoreCase = true)
        10 -> raw.equals("mouse_down", ignoreCase = true)
        else -> false
    }
}

internal fun tryParseHotControlMessage(text: String): DesktopControlMessage? {
    val n = text.length
    if (n < 14 || text.indexOf('\\') >= 0) return null
    var i = skipJsonWs(text, 0, n)
    if (i >= n || text[i] != '{') return null
    var end = n
    while (end > i && (text[end - 1] == ' ' || text[end - 1] == '\t' || text[end - 1] == '\n' || text[end - 1] == '\r')) end--
    if (end <= i + 1 || text[end - 1] != '}') return null
    val limit = end - 1
    i++
    var typeStr: String? = null
    var idVal = 0L
    var okVal = false
    var tsVal = 0L
    var codeVal = ""
    var errorVal = ""
    var ownerClientNameVal = ""
    var editableVal: Boolean? = null
    var shapeVal: String? = null
    var cursorVal: String? = null
    while (true) {
        i = skipJsonWs(text, i, limit)
        if (i >= limit) break
        if (text[i] != '"') return null
        val keyStart = i + 1
        val keyEnd = text.indexOf('"', keyStart)
        if (keyEnd < 0 || keyEnd >= limit) return null
        i = skipJsonWs(text, keyEnd + 1, limit)
        if (i >= limit || text[i] != ':') return null
        i = skipJsonWs(text, i + 1, limit)
        if (i >= limit) return null
        val keyLen = keyEnd - keyStart
        val vc = text[i]
        var strVal: String? = null
        var boolVal: Boolean? = null
        var longVal: Long? = null
        when {
            vc == '"' -> {
                val vs = i + 1
                val ve = text.indexOf('"', vs)
                if (ve < 0 || ve >= limit) return null
                strVal = text.substring(vs, ve)
                i = ve + 1
            }
            vc == 't' && i + 4 <= limit && text.regionMatches(i, "true", 0, 4) -> {
                boolVal = true; i += 4
            }
            vc == 'f' && i + 5 <= limit && text.regionMatches(i, "false", 0, 5) -> {
                boolVal = false; i += 5
            }
            vc == 'n' && i + 4 <= limit && text.regionMatches(i, "null", 0, 4) -> {
                i += 4
            }
            vc == '-' || (vc in '0'..'9') -> {
                val neg = vc == '-'
                if (neg) i++
                if (i >= limit || text[i] !in '0'..'9') return null
                var acc = 0L
                while (i < limit) {
                    val d = text[i]
                    if (d in '0'..'9') {
                        acc = acc * 10L + (d - '0')
                        i++
                    } else if (d == '.' || d == 'e' || d == 'E') {
                        return null
                    } else {
                        break
                    }
                }
                longVal = if (neg) -acc else acc
            }
            else -> return null
        }
        when (keyLen) {
            2 -> when {
                text.regionMatches(keyStart, "id", 0, 2) -> if (longVal != null) idVal = longVal
                text.regionMatches(keyStart, "ok", 0, 2) -> if (boolVal != null) okVal = boolVal
                text.regionMatches(keyStart, "ts", 0, 2) -> if (longVal != null) tsVal = longVal
            }
            4 -> when {
                text.regionMatches(keyStart, "type", 0, 4) -> {
                    val t = strVal ?: return null
                    typeStr = when {
                        t.equals("input_ack", ignoreCase = true) -> "input_ack"
                        t.equals("focus_editable", ignoreCase = true) -> "focus_editable"
                        t.equals("pong", ignoreCase = true) -> "pong"
                        t.equals("cursor_shape", ignoreCase = true) -> "cursor_shape"
                        else -> return null
                    }
                }
                text.regionMatches(keyStart, "code", 0, 4) -> {
                    codeVal = strVal ?: boolVal?.toString() ?: longVal?.toString() ?: ""
                }
            }
            5 -> when {
                text.regionMatches(keyStart, "error", 0, 5) -> {
                    errorVal = strVal ?: boolVal?.toString() ?: longVal?.toString() ?: ""
                }
                text.regionMatches(keyStart, "shape", 0, 5) -> {
                    shapeVal = strVal ?: boolVal?.toString() ?: longVal?.toString()
                }
            }
            6 -> if (text.regionMatches(keyStart, "cursor", 0, 6)) {
                cursorVal = strVal ?: boolVal?.toString() ?: longVal?.toString()
            }
            8 -> if (text.regionMatches(keyStart, "editable", 0, 8)) {
                editableVal = boolVal
            }
            15 -> if (text.regionMatches(keyStart, "ownerClientName", 0, 15)) {
                ownerClientNameVal = strVal ?: boolVal?.toString() ?: longVal?.toString() ?: ""
            }
        }
        i = skipJsonWs(text, i, limit)
        if (i >= limit) break
        if (text[i] != ',') return null
        i++
    }
    return when (typeStr) {
        "input_ack" -> DesktopControlMessage.InputAck(
            id = idVal,
            ok = okVal,
            code = codeVal,
            error = errorVal,
            ownerClientName = ownerClientNameVal,
            editable = editableVal,
        )
        "focus_editable" -> editableVal?.let { DesktopControlMessage.FocusEditable(id = idVal, editable = it) }
        "pong" -> DesktopControlMessage.Pong(ts = tsVal)
        "cursor_shape" -> DesktopControlMessage.CursorShape(
            shape = normalizeAsciiLowerTrimmed(shapeVal ?: cursorVal ?: "default", fallback = "default"),
        )
        else -> null
    }
}

fun parseControlTextMessage(text: String): DesktopControlMessage? =
    tryParseHotControlMessage(text) ?: runCatching {
    val obj = HubJson.parseToJsonElement(text).jsonObject
    when (obj["type"]?.asDisplayString()?.lowercase()) {
        "hello" -> {
            val metrics = parseDisplayMetricsObj(obj["displayMetrics"] as? JsonObject)
            val perms = parseControlPermissionsObj(obj["permissions"] as? JsonObject)
            val screenObj = obj["screen"] as? JsonObject
            val displays = parseDisplaysArray(obj["displays"] as? JsonArray)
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
                displays = displays,
                activeDisplayId = obj["activeDisplayId"]?.asDisplayString().orEmpty(),
                curtain = obj["curtainActive"]?.jsonPrimitive?.booleanOrNull
                    ?: screenObj?.get("curtainActive")?.jsonPrimitive?.booleanOrNull
                    ?: obj["curtainEnabled"]?.jsonPrimitive?.booleanOrNull
                    ?: obj["curtain"]?.jsonPrimitive?.booleanOrNull
                    ?: false,
                lockOnDisconnect = obj["lockOnDisconnect"]?.jsonPrimitive?.booleanOrNull ?: false,
                viewOnly = obj["viewOnly"]?.jsonPrimitive?.booleanOrNull
                    ?: obj["role"]?.asDisplayString()?.lowercase()?.let { it == "view_only" },
            )
        }
        "control_role" -> {
            val roleStr = obj["role"]?.asDisplayString()?.lowercase().orEmpty()
            val isVO = obj["viewOnly"]?.jsonPrimitive?.booleanOrNull ?: (roleStr == "view_only")
            val reason = obj["reason"]?.asDisplayString().orEmpty()
            DesktopControlMessage.ControlRole(viewOnly = isVO, reason = reason)
        }
        "display_metrics" -> {
            val metrics = parseDisplayMetricsObj(obj) ?: return@runCatching null
            val displays = parseDisplaysArray(obj["displays"] as? JsonArray)
            val activeId = obj["activeDisplayId"]?.asDisplayString().orEmpty()
            DesktopControlMessage.DisplayMetrics(
                metrics = metrics,
                displays = displays,
                activeDisplayId = activeId,
            )
        }
        "displays", "display_list", "display_changed" -> {
            val displays = parseDisplaysArray(obj["displays"] as? JsonArray)
            val activeId = obj["activeDisplayId"]?.asDisplayString()
                ?: obj["displayId"]?.asDisplayString().orEmpty()
            DesktopControlMessage.Displays(displays = displays, activeDisplayId = activeId)
        }
        "cursor_shape" -> {
            val shape = obj["shape"]?.asDisplayString()
                ?: obj["cursor"]?.asDisplayString()
                ?: "default"
            DesktopControlMessage.CursorShape(shape = shape.trim().lowercase().ifEmpty { "default" })
        }
        "session_options", "curtain", "curtain_state" -> {
            val curtain = obj["curtainActive"]?.jsonPrimitive?.booleanOrNull
                ?: obj["curtain"]?.jsonPrimitive?.booleanOrNull
                ?: obj["enabled"]?.jsonPrimitive?.booleanOrNull
            val lockOnDisconnect = obj["lockOnDisconnect"]?.jsonPrimitive?.booleanOrNull
            DesktopControlMessage.SessionOptions(curtain = curtain, lockOnDisconnect = lockOnDisconnect)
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
        "focus_editable" -> obj["editable"]?.jsonPrimitive?.booleanOrNull?.let {
            DesktopControlMessage.FocusEditable(
                id = obj["id"]?.jsonPrimitive?.longOrNull ?: 0L,
                editable = it,
            )
        }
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
            curtainActive = obj["curtainActive"]?.jsonPrimitive?.booleanOrNull
                ?: obj["curtainEnabled"]?.jsonPrimitive?.booleanOrNull,
        )
        "clipboard_data" -> {
            val mime = obj["mime"]?.asDisplayString()?.trim().orEmpty().ifEmpty { "text/plain" }
            val imgB64 = obj["imageBase64"]?.asDisplayString().orEmpty()
            DesktopControlMessage.ClipboardData(
                id = obj["id"]?.jsonPrimitive?.longOrNull ?: 0L,
                ok = obj["ok"]?.jsonPrimitive?.booleanOrNull ?: true,
                text = obj["text"]?.asDisplayString().orEmpty(),
                code = obj["code"]?.asDisplayString().orEmpty(),
                error = obj["error"]?.asDisplayString().orEmpty(),
                ownerClientName = obj["ownerClientName"]?.asDisplayString().orEmpty(),
                mime = mime,
                imageBase64 = imgB64,
            )
        }
        "pong" -> DesktopControlMessage.Pong(ts = obj["ts"]?.jsonPrimitive?.longOrNull ?: 0L)
        "error" -> DesktopControlMessage.Error(
            code = obj["code"]?.asDisplayString().orEmpty(),
            error = obj["error"]?.asDisplayString().orEmpty(),
            retryable = obj["retryable"]?.jsonPrimitive?.booleanOrNull ?: true,
            ownerClientName = obj["ownerClientName"]?.asDisplayString().orEmpty(),
        )
        else -> null
    }
}.getOrNull()

internal fun appendJsonQuoted(sb: StringBuilder, value: String) {
    sb.append('"')
    for (i in value.indices) {
        when (val c = value[i]) {
            '"' -> sb.append("\\\"")
            '\\' -> sb.append("\\\\")
            '\b' -> sb.append("\\b")
            '\u000C' -> sb.append("\\f")
            '\n' -> sb.append("\\n")
            '\r' -> sb.append("\\r")
            '\t' -> sb.append("\\t")
            else -> {
                val code = c.code
                if (code < 0x20) {
                    sb.append("\\u00")
                    val hex = "0123456789abcdef"
                    sb.append(hex[(code ushr 4) and 0xF])
                    sb.append(hex[code and 0xF])
                } else {
                    sb.append(c)
                }
            }
        }
    }
    sb.append('"')
}

fun buildControlInputJson(id: Long, event: DesktopControlInputEvent): String = buildString(128) {
    append("{\"type\":\"input\",\"id\":").append(id).append(",\"event\":{\"kind\":")
    appendJsonQuoted(this, event.kind)
    val nx = event.nx
    if (nx != null && nx.isFinite()) append(",\"nx\":").append(nx)
    val ny = event.ny
    if (ny != null && ny.isFinite()) append(",\"ny\":").append(ny)
    val x = event.x
    if (x != null && x.isFinite()) append(",\"x\":").append(x)
    val y = event.y
    if (y != null && y.isFinite()) append(",\"y\":").append(y)
    if (!event.button.isNullOrEmpty()) {
        append(",\"button\":")
        appendJsonQuoted(this, event.button)
    }
    val clickCount = event.clickCount
    if (clickCount != null && clickCount > 0) append(",\"clickCount\":").append(clickCount)
    val dx = event.dx
    if (dx != null && dx.isFinite()) append(",\"dx\":").append(dx)
    val dy = event.dy
    if (dy != null && dy.isFinite()) append(",\"dy\":").append(dy)
    if (!event.scrollUnit.isNullOrEmpty()) {
        append(",\"scrollUnit\":")
        appendJsonQuoted(this, event.scrollUnit)
    }
    if (!event.key.isNullOrEmpty()) {
        append(",\"key\":")
        appendJsonQuoted(this, event.key)
    }
    if (!event.code.isNullOrEmpty()) {
        append(",\"code\":")
        appendJsonQuoted(this, event.code)
    }
    if (event.shift) append(",\"shift\":true")
    if (event.ctrl) append(",\"ctrl\":true")
    if (event.alt) append(",\"alt\":true")
    if (event.meta) append(",\"meta\":true")
    if (event.text != null) {
        append(",\"text\":")
        appendJsonQuoted(this, event.text)
    }
    if (event.relative) append(",\"relative\":true")
    if (!event.gesture.isNullOrEmpty()) {
        append(",\"gesture\":")
        appendJsonQuoted(this, event.gesture)
    }
    val scale = event.scale
    if (scale != null && scale.isFinite()) append(",\"scale\":").append(scale)
    if (!event.phase.isNullOrEmpty()) {
        append(",\"phase\":")
        appendJsonQuoted(this, event.phase)
    }
    if (!event.momentumPhase.isNullOrEmpty()) {
        append(",\"momentumPhase\":")
        appendJsonQuoted(this, event.momentumPhase)
    }
    val pressure = event.pressure
    if (pressure != null && pressure.isFinite()) append(",\"pressure\":").append(pressure)
    val tiltX = event.tiltX
    if (tiltX != null && tiltX.isFinite()) append(",\"tiltX\":").append(tiltX)
    val tiltY = event.tiltY
    if (tiltY != null && tiltY.isFinite()) append(",\"tiltY\":").append(tiltY)
    if (!event.pointerType.isNullOrEmpty()) {
        append(",\"pointerType\":")
        appendJsonQuoted(this, event.pointerType)
    }
    append("}}")
}

fun buildControlInputMapJson(id: Long, event: Map<String, Any?>): String =
    mapToJsonObject(mapOf("type" to "input", "id" to id, "event" to event)).toString()

fun buildControlBlurJson(): String = DesktopControlJsonCore.buildBlurJson()

fun buildControlPingJson(tsMs: Long): String = DesktopControlJsonCore.buildPingJson(tsMs)

fun buildControlClipboardGetJson(id: Long): String = DesktopControlJsonCore.buildClipboardGetJson(id)

fun buildControlClipboardSetJson(
    id: Long,
    text: String = "",
    mime: String = "text/plain",
    imageBase64: String = "",
): String = buildString(64 + text.length + imageBase64.length) {
    append("{\"type\":\"clipboard_set\",\"id\":").append(id)
    if (mime == "image/png" && imageBase64.isNotEmpty()) {
        append(",\"mime\":\"image/png\",\"imageBase64\":")
        appendJsonQuoted(this, imageBase64)
        if (text.isNotEmpty()) {
            append(",\"text\":")
            appendJsonQuoted(this, text)
        }
    } else {
        append(",\"text\":")
        appendJsonQuoted(this, text)
        if (mime.isNotEmpty() && mime != "text/plain") {
            append(",\"mime\":")
            appendJsonQuoted(this, mime)
        }
    }
    append('}')
}

fun buildControlSwitchDisplayJson(id: Long, displayId: String): String =
    DesktopControlJsonCore.buildSwitchDisplayJson(id, displayId)

fun buildControlResizeDisplayJson(id: Long, width: Int, height: Int, scale: Double): String =
    DesktopControlJsonCore.buildResizeDisplayJson(id, width, height, scale)

fun buildControlCurtainJson(id: Long, enabled: Boolean): String =
    DesktopControlJsonCore.buildCurtainJson(id, enabled)

fun buildControlSessionOptionsJson(id: Long, lockOnDisconnect: Boolean): String =
    DesktopControlJsonCore.buildSessionOptionsJson(id, lockOnDisconnect)

fun buildControlWakeUnlockJson(id: Long): String =
    DesktopControlJsonCore.buildWakeUnlockJson(id)

fun buildControlTypeTextJson(id: Long, text: String): String =
    DesktopControlJsonCore.buildTypeTextJson(id, text)

fun buildControlReleaseAllJson(id: Long): String =
    DesktopControlJsonCore.buildReleaseAllJson(id)

fun buildControlRefreshStreamJson(id: Long): String =
    DesktopControlJsonCore.buildRefreshStreamJson(id)

fun computeControlRttMs(pongTs: Long, nowMs: Long = System.currentTimeMillis()): Int? =
    DesktopControlJsonCore.computeRttMs(pongTs, nowMs)

class DesktopControlClient {
    var connected by mutableStateOf(false)
        private set
    var displayMetrics by mutableStateOf<DesktopDisplayMetrics?>(null)
        private set
    var displays by mutableStateOf<List<DesktopDisplayInfo>>(emptyList())
        private set
    var activeDisplayId by mutableStateOf("")
        private set
    var cursorShape by mutableStateOf("default")
        private set
    var curtainEnabled by mutableStateOf(false)
        private set
    var lockOnDisconnect by mutableStateOf(false)
        private set
    var permissions by mutableStateOf(DesktopControlPermissions())
        private set
    var inputEnabled by mutableStateOf(true)
        private set
    var selfControl by mutableStateOf(false)
        private set
    var serverViewOnly by mutableStateOf(false)
        private set
    var controlTakenOver by mutableStateOf(false)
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
    var lastClipboardMime by mutableStateOf("text/plain")
        private set
    var lastClipboardImageBase64 by mutableStateOf("")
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
    var rttMs by mutableStateOf<Int?>(null)
        private set

    private val mainHandler = Handler(Looper.getMainLooper())
    private val stateLock = Any()
    private val nextInputId = AtomicLong(0L)
    private var ws: WebSocket? = null
    @Volatile private var connGen: Long = 0L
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
    private val pingTracker = DesktopPingRttTracker()
    private val pendingInputSentAt = HashMap<Long, Pair<Long, String>>()
    private var lastInputRttLogMs: Long = 0L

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
                val prev = pendingMove
                pendingMove = if (event.relative && prev != null && prev.relative) {
                    event.copy(
                        dx = (prev.dx ?: 0.0) + (event.dx ?: 0.0),
                        dy = (prev.dy ?: 0.0) + (event.dy ?: 0.0),
                    )
                } else {
                    event
                }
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

    internal enum class PendingMoveAction { FLUSH_BEFORE, DROP, KEEP }

    internal companion object {
        fun pendingMoveActionForDiscrete(event: DesktopControlInputEvent): PendingMoveAction {
            if (kindMatchesMouseUp(event.kind)) return PendingMoveAction.FLUSH_BEFORE
            val hasCoord = event.x != null || event.nx != null
            return if (!hasCoord) PendingMoveAction.FLUSH_BEFORE else PendingMoveAction.DROP
        }
    }

    fun sendDiscreteInput(event: DesktopControlInputEvent): Long {
        val action = pendingMoveActionForDiscrete(event)
        val isDown = kindMatchesMouseDown(event.kind)
        var moveToFlush: DesktopControlInputEvent? = null
        var cancelScheduled = false
        val socket = synchronized(stateLock) {
            val cur = ws ?: return -1L
            when (action) {
                PendingMoveAction.FLUSH_BEFORE -> {
                    moveToFlush = pendingMove
                    pendingMove = null
                    if (moveFlushScheduled) {
                        moveFlushScheduled = false
                        cancelScheduled = true
                    }
                    if (moveToFlush != null) {
                        lastMoveSentMs = SystemClock.elapsedRealtime()
                    }
                }
                PendingMoveAction.DROP -> {
                    pendingMove = null
                    if (moveFlushScheduled) {
                        moveFlushScheduled = false
                        cancelScheduled = true
                    }
                    if (isDown) {
                        lastMoveSentMs = 0L
                    }
                }
                PendingMoveAction.KEEP -> Unit
            }
            cur
        }
        if (cancelScheduled) {
            mainHandler.removeCallbacks(moveFlushRunnable)
        }
        if (moveToFlush != null) {
            socket.send(buildControlInputJson(0L, moveToFlush!!))
        }
        val id = nextInputId.incrementAndGet()
        synchronized(stateLock) {
            if (pendingInputSentAt.size >= 64) {
                pendingInputSentAt.clear()
            }
            pendingInputSentAt[id] = SystemClock.elapsedRealtime() to event.kind
        }
        val ok = socket.send(buildControlInputJson(id, event))
        return if (ok) id else -1L
    }

    fun sendBlur() {
        mainHandler.removeCallbacks(moveFlushRunnable)
        val socket = synchronized(stateLock) {
            pendingMove = null
            moveFlushScheduled = false
            ws
        } ?: return
        socket.send(buildControlBlurJson())
    }

    fun releaseAndBlur(releaseEvents: List<DesktopControlInputEvent>) {
        mainHandler.removeCallbacks(moveFlushRunnable)
        val socket = synchronized(stateLock) {
            pendingMove = null
            moveFlushScheduled = false
            ws
        } ?: return
        for (ev in releaseEvents) {
            val id = nextInputId.incrementAndGet()
            socket.send(buildControlInputJson(id, ev))
        }
        socket.send(buildControlBlurJson())
    }

    fun sendClipboardGet(): Boolean {
        val socket = synchronized(stateLock) { ws } ?: return false
        val id = nextInputId.incrementAndGet()
        return socket.send(buildControlClipboardGetJson(id))
    }

    fun sendClipboardSet(text: String = "", mime: String = "text/plain", imageBase64: String = ""): Boolean {
        val socket = synchronized(stateLock) { ws } ?: return false
        val id = nextInputId.incrementAndGet()
        return socket.send(buildControlClipboardSetJson(id, text = text, mime = mime, imageBase64 = imageBase64))
    }

    fun sendSwitchDisplay(displayId: String): Boolean {
        val socket = synchronized(stateLock) { ws } ?: return false
        val id = nextInputId.incrementAndGet()
        activeDisplayId = displayId
        return socket.send(buildControlSwitchDisplayJson(id, displayId))
    }

    fun sendResizeDisplay(width: Int, height: Int, scale: Double): Boolean {
        val socket = synchronized(stateLock) { ws } ?: return false
        val id = nextInputId.incrementAndGet()
        return socket.send(buildControlResizeDisplayJson(id, width = width, height = height, scale = scale))
    }

    fun sendCurtain(enabled: Boolean): Boolean {
        val socket = synchronized(stateLock) { ws } ?: return false
        val id = nextInputId.incrementAndGet()
        curtainEnabled = enabled
        return socket.send(buildControlCurtainJson(id, enabled))
    }

    fun sendSessionOptions(lockOnDisconnect: Boolean): Boolean {
        val socket = synchronized(stateLock) { ws } ?: return false
        val id = nextInputId.incrementAndGet()
        this.lockOnDisconnect = lockOnDisconnect
        return socket.send(buildControlSessionOptionsJson(id, lockOnDisconnect))
    }

    fun sendWakeUnlock(): Boolean {
        val socket = synchronized(stateLock) { ws } ?: return false
        val id = nextInputId.incrementAndGet()
        return socket.send(buildControlWakeUnlockJson(id))
    }

    fun sendTypeText(text: String): Long {
        if (text.isEmpty()) return -1L
        val socket = synchronized(stateLock) { ws } ?: return -1L
        val id = nextInputId.incrementAndGet()
        return if (socket.send(buildControlTypeTextJson(id, text))) id else -1L
    }

    fun sendReleaseAll(): Long {
        mainHandler.removeCallbacks(moveFlushRunnable)
        val socket = synchronized(stateLock) {
            pendingMove = null
            moveFlushScheduled = false
            ws
        } ?: return -1L
        val id = nextInputId.incrementAndGet()
        return if (socket.send(buildControlReleaseAllJson(id))) id else -1L
    }

    fun sendRefreshStream(): Long {
        val socket = synchronized(stateLock) { ws } ?: return -1L
        val id = nextInputId.incrementAndGet()
        return if (socket.send(buildControlRefreshStreamJson(id))) id else -1L
    }

    fun sendTakeOverControl(): Boolean {
        val socket = synchronized(stateLock) { ws } ?: return false
        controlTakenOver = false
        val id = nextInputId.incrementAndGet()
        return socket.send("""{"type":"take_over_control","id":$id}""")
    }

    fun sendViewOnly(enabled: Boolean): Boolean {
        val socket = synchronized(stateLock) { ws } ?: return false
        if (!enabled) controlTakenOver = false
        val id = nextInputId.incrementAndGet()
        return socket.send("""{"type":"view_only","id":$id,"enabled":$enabled}""")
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
            pendingInputSentAt.clear()
            pingTracker.reset()
        }
        if (prevWs != null) {
            SharedHttp.wsClient.dispatcher.executorService.execute { prevWs.cancel() }
        }
        activeUrl = ""
        activeToken = ""
        backoffIndex = 0
        connected = false
        rttMs = null
    }

    fun dispose() {
        disconnect()
        clearTransientState()
    }

    private fun clearTransientState() {
        displayMetrics = null
        displays = emptyList()
        activeDisplayId = ""
        cursorShape = "default"
        curtainEnabled = false
        lockOnDisconnect = false
        permissions = DesktopControlPermissions()
        inputEnabled = true
        selfControl = false
        serverViewOnly = false
        controlTakenOver = false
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
        rttMs = null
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
            pendingInputSentAt.clear()
            pingTracker.reset()
        }
        if (prevWs != null) {
            SharedHttp.wsClient.dispatcher.executorService.execute { prevWs.cancel() }
        }
        activeUrl = url
        activeToken = token
        connected = false
        rttMs = null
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
                    val ping = synchronized(stateLock) {
                        pingTracker.nextPing(
                            nowMonoMs = SystemClock.elapsedRealtime(),
                            wallMs = System.currentTimeMillis(),
                        )
                    }
                    webSocket.send(ping.payload)
                    startPingLoop(myGen)
                }
            }

            override fun onMessage(webSocket: WebSocket, text: String) {
                if (connGen != myGen) return
                val nowMono = SystemClock.elapsedRealtime()
                synchronized(stateLock) {
                    if (connGen != myGen) return
                    lastActivityMs = nowMono
                }
                if (DesktopV2WireCore.parsePongFast(text) != null) {
                    val measured = synchronized(stateLock) {
                        if (connGen != myGen) return
                        pingTracker.handlePong(
                            raw = text,
                            nowMonoMs = nowMono,
                            wallMs = System.currentTimeMillis(),
                        )
                    }
                    if (measured != null) {
                        mainHandler.post {
                            if (connGen != myGen) return@post
                            rttMs = measured
                        }
                    }
                    return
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
                val ping = synchronized(stateLock) {
                    if (connGen != myGen || ws !== sock) null
                    else pingTracker.nextPing(nowMonoMs = now, wallMs = System.currentTimeMillis())
                } ?: return
                sock.send(ping.payload)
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
                if (msg.displays.isNotEmpty()) displays = msg.displays
                if (msg.activeDisplayId.isNotEmpty()) activeDisplayId = msg.activeDisplayId
                curtainEnabled = msg.curtain
                lockOnDisconnect = msg.lockOnDisconnect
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
                if (msg.viewOnly != null) {
                    serverViewOnly = msg.viewOnly
                    if (!msg.viewOnly) controlTakenOver = false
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
            is DesktopControlMessage.ControlRole -> {
                serverViewOnly = msg.viewOnly
                controlTakenOver = msg.viewOnly && msg.reason == "taken_over"
            }
            is DesktopControlMessage.DisplayMetrics -> {
                displayMetrics = msg.metrics
                if (msg.displays.isNotEmpty()) displays = msg.displays
                if (msg.activeDisplayId.isNotEmpty()) activeDisplayId = msg.activeDisplayId
            }
            is DesktopControlMessage.Displays -> {
                if (msg.displays.isNotEmpty()) displays = msg.displays
                if (msg.activeDisplayId.isNotEmpty()) activeDisplayId = msg.activeDisplayId
            }
            is DesktopControlMessage.CursorShape -> {
                cursorShape = msg.shape
            }
            is DesktopControlMessage.SessionOptions -> {
                msg.curtain?.let { curtainEnabled = it }
                msg.lockOnDisconnect?.let { lockOnDisconnect = it }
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
                val sent = synchronized(stateLock) { pendingInputSentAt.remove(msg.id) }
                if (sent != null) {
                    val nowMs = SystemClock.elapsedRealtime()
                    val rttMs = (nowMs - sent.first).coerceAtLeast(0L)
                    if (rttMs >= 120L && nowMs - lastInputRttLogMs >= 2_000L) {
                        lastInputRttLogMs = nowMs
                        ai.pebble.android.data.ClientDiagnosticsLogger.log(
                            "warn",
                            "perf",
                            "desktop_input_rtt ${sent.second} (${rttMs}ms)",
                            mapOf("kind" to sent.second, "rttMs" to rttMs.toString(), "ok" to msg.ok.toString()),
                        )
                    }
                }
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
                    val code = normalizeAsciiLowerTrimmed(msg.code)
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
            is DesktopControlMessage.FocusEditable -> {
                lastAckEditable = msg.editable
                lastAckEditableSeq += 1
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
                msg.curtainActive?.let { curtainEnabled = it }
                if (inputWarningCode == DesktopV2Protocol.ERR_CONTROL_HELD && msg.ownerClientName.isNotEmpty()) {
                    controlHolderName = msg.ownerClientName
                }
            }
            is DesktopControlMessage.Error -> {
                val code = normalizeAsciiLowerTrimmed(msg.code)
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
                val code = normalizeAsciiLowerTrimmed(msg.code)
                if (!msg.ok && code == DesktopV2Protocol.ERR_CONTROL_HELD) {
                    inputWarningCode = code
                    inputWarningMessage = msg.error
                    controlHolderName = msg.ownerClientName.ifBlank { screenOwnerClientName }
                } else if (msg.ok && (msg.text.isNotEmpty() || msg.imageBase64.isNotEmpty())) {
                    lastClipboardMime = msg.mime
                    lastClipboardText = msg.text
                    lastClipboardImageBase64 = msg.imageBase64
                    lastClipboardSeq += 1L
                }
            }
            is DesktopControlMessage.Pong -> Unit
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
