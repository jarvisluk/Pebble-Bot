package ai.pebble.android.data
import ai.pebble.android.BuildConfig; import ai.pebble.android.i18n.L; import androidx.compose.runtime.snapshots.Snapshot; import kotlinx.coroutines.CancellationException; import kotlinx.coroutines.CoroutineScope; import kotlinx.coroutines.Dispatchers; import kotlinx.coroutines.ExperimentalCoroutinesApi; import kotlinx.coroutines.Job; import kotlinx.coroutines.channels.Channel; import kotlinx.coroutines.channels.ChannelResult; import kotlinx.coroutines.delay; import kotlinx.coroutines.ensureActive; import kotlinx.coroutines.isActive; import kotlinx.coroutines.launch; import kotlinx.coroutines.selects.onTimeout; import kotlinx.coroutines.selects.select; import kotlinx.coroutines.suspendCancellableCoroutine; import kotlinx.coroutines.withContext; import kotlin.coroutines.resume; import kotlin.coroutines.resumeWithException; import kotlinx.serialization.json.JsonArray; import kotlinx.serialization.json.JsonElement; import kotlinx.serialization.json.JsonObject; import kotlinx.serialization.json.JsonPrimitive; import kotlinx.serialization.json.decodeFromJsonElement; import kotlinx.serialization.json.jsonObject; import kotlinx.serialization.json.longOrNull; import okhttp3.Call; import okhttp3.ConnectionPool; import okhttp3.Dispatcher; import okhttp3.HttpUrl; import okhttp3.HttpUrl.Companion.toHttpUrlOrNull; import okhttp3.Interceptor; import okhttp3.MediaType.Companion.toMediaType; import okhttp3.MultipartBody; import okhttp3.OkHttpClient; import okhttp3.Request; import okhttp3.RequestBody.Companion.toRequestBody; import okhttp3.Response; import okio.BufferedSource; import java.io.IOException; import java.net.ConnectException; import java.net.SocketTimeoutException; import java.net.URLDecoder
import java.net.URLEncoder; import java.net.UnknownHostException; import java.net.UnknownServiceException; import java.util.concurrent.TimeUnit; import kotlin.math.min
class HubException(override val message: String, val unauthorized: Boolean = false, val status: Int = 0, val isKey: Boolean = false, val code: String = "", val detail: String? = null, val peerId: String? = null, val retryable: Boolean? = null, val retryAfterSec: Int? = null, val conflicts: List<String> = emptyList(), val files: List<String> = emptyList(), val branch: String? = null, val ownerClientId: String = "", val ownerClientName: String = "", val missingMediaIds: List<String> = emptyList(), val rawBodyJson: JsonObject? = null) : Exception(message) {
    companion object {
        const val CODE_AUTH_REVOKED = "auth_revoked"
        const val CODE_PEER_TOKEN_MISMATCH = "peer_token_mismatch"
        const val CODE_TUNNEL_TRANSIENT = "tunnel_transient"
        const val CODE_TUNNEL_TIMEOUT = "tunnel_timeout"
        const val CODE_TUNNEL_UNREACHABLE = "tunnel_unreachable"
        const val CODE_TUNNEL_RELAY_FAILED = "tunnel_relay_failed"
        const val CODE_TUNNEL_BAD_GATEWAY = "tunnel_bad_gateway"
        const val CODE_WARM_ROUTE_AMBIGUOUS = "warm_route_ambiguous"
        const val CODE_WORKSPACE_BOUND_TO_PROJECT = "workspace_bound_to_project"
        fun normalizeCode(raw: String): String {
            val trimmed = raw.trim()
            return if (trimmed == "peer_unauthorized") CODE_PEER_TOKEN_MISMATCH else trimmed
        }
    }
    val isUnsupportedCapability: Boolean
        get() = status == 404 || status == 405 || status == 501 || code == "capability_unsupported"
    val isAttachmentExpired: Boolean
        get() = status == 410 || code == "attachment_expired"
    val isWorkspaceBoundToProject: Boolean
        get() = code == CODE_WORKSPACE_BOUND_TO_PROJECT ||
            (status == 409 && message.contains(CODE_WORKSPACE_BOUND_TO_PROJECT))
    val isPeerTokenMismatch: Boolean
        get() = code == CODE_PEER_TOKEN_MISMATCH || code == "peer_unauthorized"
    val isWarmRouteAmbiguous: Boolean
        get() = code == CODE_WARM_ROUTE_AMBIGUOUS
    val isTunnelTransient: Boolean
        get() = !isWarmRouteAmbiguous && (
            code == CODE_TUNNEL_TRANSIENT ||
                code == CODE_TUNNEL_TIMEOUT ||
                code == CODE_TUNNEL_UNREACHABLE ||
                code == CODE_TUNNEL_RELAY_FAILED ||
                code == CODE_TUNNEL_BAD_GATEWAY ||
                status == 502 || status == 504
            )
    val isAuthRevoked: Boolean
        get() {
            if (code == CODE_AUTH_REVOKED) return true
            if (isPeerTokenMismatch || isTunnelTransient) return false
            // legacy-compat: older backends return 401 with no structured code or legacy invalid_token/missing_token
            return (unauthorized || status == 401) && (code.isEmpty() || code == "unauthorized" || code == "invalid_token" || code == "missing_token")
        }
}
internal data class ParsedHubError(val message: String? = null, val code: String = "", val detail: String? = null, val peerId: String? = null, val retryable: Boolean? = null, val retryAfterSec: Int? = null, val conflicts: List<String> = emptyList(), val files: List<String> = emptyList(), val branch: String? = null, val ownerClientId: String = "", val ownerClientName: String = "", val missingMediaIds: List<String> = emptyList(), val rawBodyJson: JsonObject? = null)
internal fun parseHubErrorDetails(bytes: ByteArray, response: Response? = null): ParsedHubError {
    val headerCode = HubException.normalizeCode(response?.header("X-Pebble-Error-Code").orEmpty())
    val headerPeerId = response?.header("X-Pebble-Peer-Id")?.trim()?.takeIf { it.isNotEmpty() }
    val headerRetryAfterSec = response?.header("Retry-After")?.trim()?.toIntOrNull()?.takeIf { it > 0 }
    val bodyParsed = runCatching {
        val obj = HubJson.parseToJsonElement(String(bytes, Charsets.UTF_8)).jsonObject
        val msg = obj["error"]?.asDisplayString()?.takeIf { it.isNotBlank() }
        val detail = obj["detail"]?.asDisplayString()?.trim()?.takeIf { it.isNotEmpty() }
        val bodyCode = HubException.normalizeCode(obj["code"]?.asDisplayString().orEmpty())
        val bodyPeerId = obj["peerId"]?.asDisplayString()?.trim()?.takeIf { it.isNotEmpty() }
        val retryable = (obj["retryable"] as? JsonPrimitive)?.content?.toBooleanStrictOrNull()
        val bodyRetryAfterSec = (obj["retryAfterSec"] as? JsonPrimitive)?.content?.toDoubleOrNull()?.toInt()?.takeIf { it > 0 }
        val conflicts = obj["conflicts"]?.asStringList()?.filter { it.isNotBlank() }.orEmpty()
        val files = obj["files"]?.asStringList()?.filter { it.isNotBlank() }.orEmpty()
        val branch = obj["branch"]?.asDisplayString()?.trim()?.takeIf { it.isNotEmpty() }
        val ownerClientId = obj["ownerClientId"]?.asDisplayString()?.trim().orEmpty()
        val ownerClientName = obj["ownerClientName"]?.asDisplayString()?.trim().orEmpty()
        val missingMediaIds = obj["missingMediaIds"]?.asStringList()?.filter { it.isNotBlank() }.orEmpty()
        ParsedHubError(message = msg, code = bodyCode, detail = detail, peerId = bodyPeerId, retryable = retryable, retryAfterSec = bodyRetryAfterSec, conflicts = conflicts, files = files, branch = branch, ownerClientId = ownerClientId, ownerClientName = ownerClientName, missingMediaIds = missingMediaIds, rawBodyJson = obj)
    }.getOrDefault(ParsedHubError())
    val effectiveCode = headerCode.ifEmpty { bodyParsed.code }
    val effectivePeerId = headerPeerId ?: bodyParsed.peerId
    val effectiveRetryAfterSec = bodyParsed.retryAfterSec ?: headerRetryAfterSec
    val effectiveRetryable = bodyParsed.retryable ?: when (effectiveCode) {
        HubException.CODE_PEER_TOKEN_MISMATCH,
        HubException.CODE_TUNNEL_TRANSIENT,
        HubException.CODE_TUNNEL_TIMEOUT,
        HubException.CODE_TUNNEL_UNREACHABLE,
        HubException.CODE_TUNNEL_RELAY_FAILED,
        HubException.CODE_TUNNEL_BAD_GATEWAY,
        -> true
        HubException.CODE_AUTH_REVOKED -> false
        else -> null
    }
    return bodyParsed.copy(code = effectiveCode, peerId = effectivePeerId, retryable = effectiveRetryable, retryAfterSec = effectiveRetryAfterSec)
}
internal fun buildHubExceptionFromResponse(status: Int, bytes: ByteArray, response: Response? = null, defaultUnauthorizedMessage: String? = null): HubException {
    val details = parseHubErrorDetails(bytes, response)
    val fallbackMsg = if (status == 401 && defaultUnauthorizedMessage != null) defaultUnauthorizedMessage else "HTTP $status"
    return HubException(
        message = details.message ?: fallbackMsg,
        unauthorized = status == 401,
        status = status,
        code = details.code,
        detail = details.detail,
        peerId = details.peerId,
        retryable = details.retryable,
        retryAfterSec = details.retryAfterSec,
        conflicts = details.conflicts,
        files = details.files,
        branch = details.branch,
        ownerClientId = details.ownerClientId,
        ownerClientName = details.ownerClientName,
        missingMediaIds = details.missingMediaIds,
        rawBodyJson = details.rawBodyJson,
    )
}
fun isIdempotentHttpRequest(method: String, headers: Map<String, String> = emptyMap(), body: Map<String, Any?>? = null): Boolean {
    val upper = method.trim().uppercase()
    if (upper.isEmpty() || upper == "GET" || upper == "HEAD" || upper == "PUT" || upper == "DELETE") return true
    if (upper == "POST") {
        val idem = headers.entries.firstOrNull { it.key.equals("Idempotency-Key", ignoreCase = true) }?.value?.trim()
        if (!idem.isNullOrEmpty()) return true
        val cid = (body?.get("clientMsgId") as? String)?.trim()
        if (!cid.isNullOrEmpty()) return true
    }
    return false
}
fun isRetryableUploadError(error: Throwable): Boolean {
    if (error is CancellationException) return false
    if (error is HubException) {
        if (error.isAuthRevoked) return false
        if (error.isPeerTokenMismatch || error.isTunnelTransient || error.code in setOf("upload_interrupted", "upload_timeout")) return true
        return error.status == 0 || error.status == 408 || error.status == 429 || error.status in 500..599
    }
    return error is IOException
}
fun isRetryableTunnelError(error: Throwable): Boolean {
    if (error is CancellationException) return false
    if (error is HubException) {
        if (error.isAuthRevoked || error.isWarmRouteAmbiguous) return false
        return error.isPeerTokenMismatch || error.isTunnelTransient
    }
    return error is IOException
}
fun isDefinitelyPreExecutionError(error: Throwable): Boolean {
    if (error is HubException) {
        return error.isPeerTokenMismatch
    }
    return error is ConnectException || error is UnknownHostException || error is java.net.NoRouteToHostException
}
fun isWorkspaceBoundToProjectError(error: Throwable): Boolean =
    (error as? HubException)?.isWorkspaceBoundToProject == true
internal fun buildNodeWorkspacesPath(id: String? = null, peerId: String? = null): String {
    val base = if (id.isNullOrEmpty()) {
        "/api/node/workspaces"
    } else {
        "/api/node/workspaces/${encodeURIComponent(id)}"
    }
    val cleanPeer = peerId?.trim().orEmpty()
    return if (cleanPeer.isEmpty()) base else "$base?peerId=${encodeURIComponent(cleanPeer)}"
}
internal fun buildNodeWorkspacePolicyPath(peerId: String? = null): String {
    val base = "/api/node/workspaces/policy"
    val cleanPeer = peerId?.trim().orEmpty()
    return if (cleanPeer.isEmpty()) base else "$base?peerId=${encodeURIComponent(cleanPeer)}"
}
internal fun buildNodeWorkspacePolicyBody(restrictWorkspaces: Boolean): Map<String, Any?> =
    mapOf("restrictWorkspaces" to restrictWorkspaces)
internal fun friendlyRawNetworkErrorKey(raw: String): String? {
    val lower = raw.trim().lowercase()
    if (lower.isEmpty()) return null
    val looksLikeRaceChain = lower.contains("mdns:") ||
        lower.contains("lan:") ||
        lower.contains("wan:") ||
        lower.contains("cgnat:") ||
        lower.contains("tailcat:") ||
        lower.contains("relay:") ||
        lower.contains("all tunnel race candidates failed") ||
        lower.contains("no dialable tunnel candidates") ||
        lower.contains("no valid tunnel race candidates") ||
        lower.contains("host health probe failed:") ||
        lower.contains("host health probe timed out") ||
        lower.contains("tailcat dial udp") ||
        lower.contains("tailcat: server unreachable")
    val looksLikeTimeout = lower.contains("context deadline exceeded") ||
        lower.contains("i/o timeout") ||
        lower.contains("host health probe timed out") ||
        lower.contains("etimedout")
    val looksLikeTransport = lower.contains("connection reset by peer") ||
        lower.contains("broken pipe") ||
        lower.contains("unexpected eof") ||
        lower.contains("connection refused") ||
        lower.contains("no route to host") ||
        lower.contains("network is unreachable")
    if (looksLikeRaceChain) {
        if ((lower.contains("relay:") || lower.contains("tailcat:")) && !looksLikeTimeout) {
            return "netRelayFailed"
        }
        return "netTunnelUnavailable"
    }
    if (looksLikeTimeout) return "netTimeout"
    if (looksLikeTransport) return "netTunnelUnavailable"
    return null
}
fun errText(error: Throwable, fallback: String): String {
    if (error is HubException) {
        if (error.isKey) return L.t(error.message)
        apiErrorCodeToI18nKey(error.code)?.let { key ->
            val localized = L.t(key)
            if (localized != key) return localized
        }
        if (error.code == "upload_timeout" || error.code == HubException.CODE_TUNNEL_TIMEOUT) return L.t("netTimeout")
        if (error.code == HubException.CODE_TUNNEL_RELAY_FAILED) return L.t("netRelayFailed")
        if (error.code == HubException.CODE_TUNNEL_TRANSIENT || error.code == HubException.CODE_TUNNEL_UNREACHABLE) return L.t("netTunnelUnavailable")
        if (error.code == "upload_interrupted" || error.code == HubException.CODE_TUNNEL_BAD_GATEWAY) return L.t("netUnreachable")
        if (!error.unauthorized) {
            friendlyRawNetworkErrorKey(error.message)?.let { return L.t(it) }
        }
        return error.message.ifEmpty { fallback }
    }
    return when (error) {
        is SocketTimeoutException -> L.t("netTimeout")
        is UnknownHostException, is ConnectException -> L.t("netUnreachable")
        is IOException -> {
            val msg = error.message.orEmpty()
            if (msg.contains("timed out", ignoreCase = true) || msg.contains("timeout", ignoreCase = true)) L.t("netTimeout") else fallback
        }
        else -> fallback
    }
}
private val HEX_UPPER = charArrayOf('0', '1', '2', '3', '4', '5', '6', '7', '8', '9', 'A', 'B', 'C', 'D', 'E', 'F')
private val HEX_LOWER = charArrayOf('0', '1', '2', '3', '4', '5', '6', '7', '8', '9', 'a', 'b', 'c', 'd', 'e', 'f')
private fun isUriComponentUnescaped(ch: Char): Boolean =
    (ch in 'A'..'Z') || (ch in 'a'..'z') || (ch in '0'..'9') ||
        ch == '-' || ch == '_' || ch == '.' || ch == '!' || ch == '~' || ch == '*' || ch == '\'' || ch == '(' || ch == ')'
fun encodeURIComponent(s: String): String {
    val len = s.length
    if (len == 0) return ""
    var firstEscape = -1
    for (i in 0 until len) {
        if (!isUriComponentUnescaped(s[i])) {
            firstEscape = i
            break
        }
    }
    if (firstEscape < 0) return s
    val sb = StringBuilder(len + 16)
    if (firstEscape > 0) sb.append(s, 0, firstEscape)
    var i = firstEscape
    while (i < len) {
        val ch = s[i]
        if (isUriComponentUnescaped(ch)) {
            sb.append(ch)
            i += 1
        } else if (ch.code < 0x80) {
            val b = ch.code
            sb.append('%').append(HEX_UPPER[b ushr 4]).append(HEX_UPPER[b and 0x0F])
            i += 1
        } else {
            i += appendNonAsciiPercentEncoded(sb, s, i)
        }
    }
    return sb.toString()
}
private fun appendNonAsciiPercentEncoded(sb: StringBuilder, s: String, i: Int): Int {
    val cp = Character.codePointAt(s, i)
    when {
        cp <= 0x7FF -> {
            appendPercentByte(sb, 0xC0 or (cp ushr 6))
            appendPercentByte(sb, 0x80 or (cp and 0x3F))
        }
        cp in 0xD800..0xDFFF -> {
            appendPercentByte(sb, 0x3F)
        }
        cp <= 0xFFFF -> {
            appendPercentByte(sb, 0xE0 or (cp ushr 12))
            appendPercentByte(sb, 0x80 or ((cp ushr 6) and 0x3F))
            appendPercentByte(sb, 0x80 or (cp and 0x3F))
        }
        else -> {
            appendPercentByte(sb, 0xF0 or (cp ushr 18))
            appendPercentByte(sb, 0x80 or ((cp ushr 12) and 0x3F))
            appendPercentByte(sb, 0x80 or ((cp ushr 6) and 0x3F))
            appendPercentByte(sb, 0x80 or (cp and 0x3F))
        }
    }
    return Character.charCount(cp)
}
private fun appendPercentByte(sb: StringBuilder, b: Int) {
    sb.append('%').append(HEX_UPPER[(b ushr 4) and 0x0F]).append(HEX_UPPER[b and 0x0F])
}
internal fun bytesToHexLower(bytes: ByteArray): String {
    val chars = CharArray(bytes.size * 2)
    for (i in bytes.indices) {
        val v = bytes[i].toInt() and 0xFF
        chars[i * 2] = HEX_LOWER[v ushr 4]
        chars[i * 2 + 1] = HEX_LOWER[v and 0x0F]
    }
    return String(chars)
}
private fun stripLineBreaks(s: String): String = stripLineBreaksFast(s)
internal fun stripLineBreaksFast(s: String): String {
    val trimmed = s.trim()
    val len = trimmed.length
    var firstBr = -1
    for (i in 0 until len) {
        val c = trimmed[i]
        if (c == '\r' || c == '\n') { firstBr = i; break }
    }
    if (firstBr < 0) return trimmed
    val sb = StringBuilder(len - 1)
    if (firstBr > 0) sb.append(trimmed, 0, firstBr)
    for (i in firstBr + 1 until len) {
        val c = trimmed[i]
        if (c != '\r' && c != '\n') sb.append(c)
    }
    return sb.toString()
}
private fun hasHttpProtocol(s: String): Boolean =
    (s.length >= 7 && s.regionMatches(0, "http://", 0, 7, ignoreCase = true)) ||
        (s.length >= 8 && s.regionMatches(0, "https://", 0, 8, ignoreCase = true))
data class NormalizedAddress(val cleanAddress: String, val token: String, val isTailcat: Boolean, val isTailscale: Boolean, val isMesh: Boolean = false, val isInvite: Boolean = false)
fun normalizeAddress(raw: String): NormalizedAddress {
    val trimmed = stripLineBreaks(raw)
    if ((trimmed.length >= 13 && trimmed.regionMatches(0, "pebble://join", 0, 13, ignoreCase = true)) ||
        (trimmed.length >= 13 && trimmed.regionMatches(0, "bothub://join", 0, 13, ignoreCase = true))
    ) {
        return NormalizedAddress(cleanAddress = trimmed, token = "", isTailcat = false, isTailscale = false, isMesh = false, isInvite = true)
    }
    var base = trimmed; var token = ""; val hashIdx = trimmed.indexOf('#')
    if (hashIdx >= 0) {
        base = trimmed.substring(0, hashIdx)
        val n = trimmed.length
        var partStart = hashIdx + 1
        while (partStart <= n) {
            val ampIdx = trimmed.indexOf('&', partStart)
            val partEnd = if (ampIdx >= 0) ampIdx else n
            val eqIdx = trimmed.indexOf('=', partStart).let { if (it in partStart until partEnd) it else -1 }
            val kRaw = if (eqIdx >= 0) trimmed.substring(partStart, eqIdx) else trimmed.substring(partStart, partEnd)
            val k = if (kRaw == "token" || (kRaw.indexOf('%') < 0 && kRaw.indexOf('+') < 0)) kRaw else runCatching { URLDecoder.decode(kRaw, "UTF-8") }.getOrDefault(kRaw)
            if (k == "token") {
                val vRaw = if (eqIdx >= 0) trimmed.substring(eqIdx + 1, partEnd) else ""
                token = if (vRaw.indexOf('%') < 0 && vRaw.indexOf('+') < 0) vRaw.trim() else runCatching { URLDecoder.decode(vRaw.replace("+", "%20"), "UTF-8") }.getOrDefault(vRaw).trim()
                break
            }
            if (ampIdx < 0) break
            partStart = ampIdx + 1
        }
    }
    val s = base.trim()
    if (startsWithMeshScheme(s)) { return NormalizedAddress(cleanAddress = s, token = token, isTailcat = false, isTailscale = false, isMesh = true) }
    if (s.length >= 10 && s.regionMatches(0, "tailcat://", 0, 10, ignoreCase = true)) { return NormalizedAddress(cleanAddress = s, token = token, isTailcat = true, isTailscale = false) }
    if (s.length >= 12 && s.regionMatches(0, "tailscale://", 0, 12, ignoreCase = true)) { return NormalizedAddress(cleanAddress = s, token = token, isTailcat = false, isTailscale = true) }
    if (s.isEmpty()) { return NormalizedAddress(cleanAddress = "", token = token, isTailcat = false, isTailscale = false) }
    var withProto = if (hasHttpProtocol(s)) s else "http://$s"; withProto = withProto.trimEnd('/'); return NormalizedAddress(cleanAddress = withProto, token = token, isTailcat = false, isTailscale = false)
}
fun stripLinkFragment(raw: String): String { val trimmed = stripLineBreaks(raw); val hashIdx = trimmed.indexOf('#'); return (if (hashIdx >= 0) trimmed.substring(0, hashIdx) else trimmed).trim() }
fun maskedPairingLink(baseLink: String): String { val base = stripLinkFragment(baseLink); return if (base.isEmpty()) "" else "$base#token=••••••••" }
fun buildPairingLink(baseLink: String, token: String): String? { val base = stripLinkFragment(baseLink); val tok = token.trim(); if (base.isEmpty() || tok.isEmpty()) return null; return "$base#token=${encodeURIComponent(tok)}" }
private fun isValidDnsLabelRange(host: String, start: Int, end: Int): Boolean {
    val len = end - start
    if (len <= 0 || len > 63) return false
    if (host[start] == '-' || host[end - 1] == '-') return false
    for (i in start until end) {
        val ch = host[i]
        if (ch !in 'a'..'z' && ch !in '0'..'9' && ch != '-') return false
    }
    return true
}
private fun hasAllowedDomainSuffix(host: String, suffixWithLeadingDot: String): Boolean {
    if (host.length <= suffixWithLeadingDot.length || !host.endsWith(suffixWithLeadingDot)) return false
    val prefixEnd = host.length - suffixWithLeadingDot.length
    var labelStart = 0
    for (i in 0 until prefixEnd) {
        if (host[i] == '.') {
            if (!isValidDnsLabelRange(host, labelStart, i)) return false
            labelStart = i + 1
        }
    }
    return isValidDnsLabelRange(host, labelStart, prefixEnd)
}
internal fun parseIpv4Packed(host: String): Long {
    val n = host.length
    if (n < 7 || n > 15) return -1L
    var packed = 0L
    var partCount = 0
    var i = 0
    while (i < n) {
        if (partCount >= 4) return -1L
        val segStart = i
        var valAcc = 0
        while (i < n && host[i] != '.') {
            val ch = host[i]
            if (ch !in '0'..'9') return -1L
            valAcc = valAcc * 10 + (ch - '0')
            i += 1
        }
        val segLen = i - segStart
        if (segLen == 0 || segLen > 3) return -1L
        if (segLen > 1 && host[segStart] == '0') return -1L
        if (valAcc > 255) return -1L
        packed = (packed shl 8) or valAcc.toLong()
        partCount += 1
        if (i < n) {
            if (i == n - 1) return -1L // trailing dot
            i += 1
        }
    }
    return if (partCount == 4) packed else -1L
}
private fun isAllowedCleartextIpv4(b0: Int, b1: Int): Boolean =
    b0 == 127 ||
        b0 == 10 ||
        (b0 == 172 && b1 in 16..31) ||
        (b0 == 192 && b1 == 168) ||
        (b0 == 169 && b1 == 254) ||
        (b0 == 100 && b1 in 64..127)
internal fun parseIpv6Bytes(raw: String): ByteArray? {
    val n = raw.length
    if (n < 2) return null
    val firstColon = raw.indexOf(':')
    if (firstColon < 0) return null
    val doubleColonIdx = raw.indexOf("::", firstColon)
    if (doubleColonIdx >= 0 && raw.indexOf("::", doubleColonIdx + 2) >= 0) return null
    val groups = IntArray(8)
    fun parseSegment(start: Int, end: Int, dst: IntArray, dstOffset: Int, maxGroups: Int): Int {
        if (start >= end) return 0
        var count = 0
        var p = start
        while (true) {
            val nextColon = raw.indexOf(':', p)
            val segEnd = if (nextColon < 0 || nextColon >= end) end else nextColon
            if (segEnd == p) return -1
            var hasDot = false
            for (k in p until segEnd) {
                if (raw[k] == '.') { hasDot = true; break }
            }
            if (hasDot) {
                if (segEnd != end || count + 2 > maxGroups) return -1
                val v4 = parseIpv4Packed(raw.substring(p, segEnd))
                if (v4 < 0L) return -1
                val b0 = ((v4 ushr 24) and 0xFFL).toInt()
                val b1 = ((v4 ushr 16) and 0xFFL).toInt()
                val b2 = ((v4 ushr 8) and 0xFFL).toInt()
                val b3 = (v4 and 0xFFL).toInt()
                dst[dstOffset + count] = (b0 shl 8) or b1
                dst[dstOffset + count + 1] = (b2 shl 8) or b3
                count += 2
            } else {
                val len = segEnd - p
                if (len > 4 || count >= maxGroups) return -1
                var value = 0
                for (k in p until segEnd) {
                    val c = raw[k]
                    val digit = when (c) {
                        in '0'..'9' -> c.code - '0'.code
                        in 'a'..'f' -> c.code - 'a'.code + 10
                        in 'A'..'F' -> c.code - 'A'.code + 10
                        else -> return -1
                    }
                    value = (value shl 4) or digit
                }
                dst[dstOffset + count] = value
                count += 1
            }
            if (segEnd == end) break
            p = segEnd + 1
            if (p == end) return -1
        }
        return count
    }
    if (doubleColonIdx >= 0) {
        val leftCount = parseSegment(0, doubleColonIdx, groups, 0, 8)
        if (leftCount < 0) return null
        val rightTmp = IntArray(8)
        val rightCount = parseSegment(doubleColonIdx + 2, n, rightTmp, 0, 8 - leftCount)
        if (rightCount < 0) return null
        val missing = 8 - (leftCount + rightCount)
        if (missing <= 0) return null
        val rightStart = leftCount + missing
        for (i in 0 until rightCount) groups[rightStart + i] = rightTmp[i]
    } else {
        val total = parseSegment(0, n, groups, 0, 8)
        if (total != 8) return null
    }
    val out = ByteArray(16)
    for (i in 0..7) {
        val g = groups[i]
        out[i * 2] = ((g ushr 8) and 0xFF).toByte()
        out[i * 2 + 1] = (g and 0xFF).toByte()
    }
    return out
}
private const val CLEARTEXT_HOST_CACHE_MAX = 256
private val cleartextHostCache = java.util.concurrent.ConcurrentHashMap<String, Boolean>(64)
internal fun computeCleartextHostAllowed(rawHost: String): Boolean {
    var host = rawHost.trim().lowercase(); if (host.isEmpty()) return false; if (host.startsWith("[") && host.endsWith("]")) { host = host.substring(1, host.length - 1) }; if (host.contains(':') && host.contains('%')) { host = host.substringBefore('%') }; if (!host.contains(':') && host.endsWith('.') && !host.endsWith("..")) { host = host.dropLast(1) }; if (host.isEmpty()) return false
    if (host == "localhost" || hasAllowedDomainSuffix(host, ".localhost") || hasAllowedDomainSuffix(host, ".local") || hasAllowedDomainSuffix(host, ".ts.net")) return true
    val v4 = parseIpv4Packed(host)
    if (v4 >= 0L) return isAllowedCleartextIpv4(((v4 ushr 24) and 0xFFL).toInt(), ((v4 ushr 16) and 0xFFL).toInt())
    if (host.contains(':')) {
        val v6 = parseIpv6Bytes(host) ?: return false; val b0 = v6[0].toInt() and 0xFF; val b1 = v6[1].toInt() and 0xFF; val isLoopback = (0..14).all { v6[it] == 0.toByte() } && v6[15] == 1.toByte(); if (isLoopback) return true; if (b0 == 0xFE && (b1 and 0xC0) == 0x80) return true; if ((b0 and 0xFE) == 0xFC) return true
        val isV4Mapped = (0..9).all { v6[it] == 0.toByte() } &&
            v6[10] == 0xFF.toByte() &&
            v6[11] == 0xFF.toByte()
        if (isV4Mapped) { return isAllowedCleartextIpv4(v6[12].toInt() and 0xFF, v6[13].toInt() and 0xFF) }; return false
    }
    return false
}
internal fun isCleartextHostAllowed(rawHost: String): Boolean {
    cleartextHostCache[rawHost]?.let { return it }
    val allowed = computeCleartextHostAllowed(rawHost)
    if (cleartextHostCache.size >= CLEARTEXT_HOST_CACHE_MAX) cleartextHostCache.clear()
    cleartextHostCache[rawHost] = allowed
    return allowed
}
internal fun isCleartextUrlAllowed(url: HttpUrl): Boolean = url.isHttps || isCleartextHostAllowed(url.host)
internal object CleartextHostPolicyInterceptor : Interceptor {
    override fun intercept(chain: Interceptor.Chain): Response { val req = chain.request(); if (!isCleartextUrlAllowed(req.url)) { throw UnknownServiceException("CLEARTEXT communication to ${req.url.host} not permitted by network security policy") }; return chain.proceed(req) }
}
object SharedHttp {
    private val sharedDispatcher by lazy { Dispatcher().apply { maxRequests = 64; maxRequestsPerHost = 32 } }
    private val sharedPool by lazy { ConnectionPool(16, 60, TimeUnit.SECONDS) }
    private fun baseBuilder(): OkHttpClient.Builder = OkHttpClient.Builder().dispatcher(sharedDispatcher).connectionPool(sharedPool).addInterceptor(CleartextHostPolicyInterceptor).addNetworkInterceptor(CleartextHostPolicyInterceptor)
    val apiClient: OkHttpClient by lazy { baseBuilder().connectTimeout(15, TimeUnit.SECONDS).readTimeout(45, TimeUnit.SECONDS).writeTimeout(45, TimeUnit.SECONDS).build() }
    val sendMessageClient: OkHttpClient by lazy { apiClient.newBuilder().connectTimeout(15, TimeUnit.SECONDS).readTimeout(20, TimeUnit.SECONDS).writeTimeout(20, TimeUnit.SECONDS).callTimeout(20, TimeUnit.SECONDS).build() }
    val uploadClient: OkHttpClient by lazy { apiClient.newBuilder().connectTimeout(20, TimeUnit.SECONDS).writeTimeout(120, TimeUnit.SECONDS).readTimeout(120, TimeUnit.SECONDS).callTimeout(0, TimeUnit.MILLISECONDS).build() }
    val fastClient: OkHttpClient by lazy { apiClient.newBuilder().connectTimeout(3, TimeUnit.SECONDS).readTimeout(4, TimeUnit.SECONDS).writeTimeout(4, TimeUnit.SECONDS).build() }
    val lanProbeClient: OkHttpClient by lazy { apiClient.newBuilder().connectTimeout(1200, TimeUnit.MILLISECONDS).readTimeout(2500, TimeUnit.MILLISECONDS).writeTimeout(2500, TimeUnit.MILLISECONDS).retryOnConnectionFailure(false).build() }
    val longApiClient: OkHttpClient by lazy { apiClient.newBuilder().readTimeout(0, TimeUnit.MILLISECONDS).build() }
    val framePollClient: OkHttpClient by lazy { apiClient.newBuilder().connectTimeout(10, TimeUnit.SECONDS).readTimeout(10, TimeUnit.SECONDS).writeTimeout(10, TimeUnit.SECONDS).build() }
    val sseClient: OkHttpClient by lazy { baseBuilder().connectTimeout(4, TimeUnit.SECONDS).readTimeout(10, TimeUnit.SECONDS).writeTimeout(10, TimeUnit.SECONDS).build() }
    val wsClient: OkHttpClient by lazy { baseBuilder().connectTimeout(15, TimeUnit.SECONDS).readTimeout(0, TimeUnit.MILLISECONDS).pingInterval(15, TimeUnit.SECONDS).build() }
}
private fun sanitizeFallbackToken(s: String): String {
    val tail = s.substringAfterLast('/').substringAfterLast('\\')
    if (tail.isEmpty()) return ""
    var dirty = false
    for (i in 0 until tail.length) {
        val c = tail[i]
        if (!((c in 'a'..'z') || (c in 'A'..'Z') || (c in '0'..'9') || c == '.' || c == '_' || c == '-')) {
            dirty = true; break
        }
    }
    if (!dirty) return tail.trim()
    val sb = StringBuilder(tail.length)
    for (i in 0 until tail.length) {
        val c = tail[i]
        sb.append(if ((c in 'a'..'z') || (c in 'A'..'Z') || (c in '0'..'9') || c == '.' || c == '_' || c == '-') c else '_')
    }
    return sb.toString().trim()
}
internal fun sanitizeTempFileName(raw: String?, fallback: String = "file"): String {
    val base = raw.orEmpty().substringAfterLast('/').substringAfterLast('\\').replace('\u0000', '_').trim()
    if (base.isEmpty() || base == "." || base == ".." || base.all { it == '.' }) {
        val fb = sanitizeFallbackToken(fallback)
        return if (fb.isEmpty() || fb == "." || fb == ".." || fb.all { it == '.' }) "file" else fb
    }
    return base.replace('/', '_').replace('\\', '_')
}
internal data class ResolvedRequestTarget(val url: String, val attachAuth: Boolean)
class ApiClient(
    val base: String,
    val token: String,
    private val beforeRequest: (suspend () -> Unit)? = null,
    private val endpointProvider: (() -> Pair<String, String>)? = null,
    private val endpointIdentityProvider: (() -> String)? = null,
    private val onAuthRevoked: (suspend (HubException) -> Unit)? = null,
    private val onSilentReconnect: (suspend (HubException?) -> Boolean)? = null,
) {
    companion object {
        private val JSON_MEDIA_TYPE = "application/json; charset=utf-8".toMediaType()
        private val OCTET_STREAM_MEDIA_TYPE = "application/octet-stream".toMediaType()
        private val EMPTY_JSON_BODY = "{}".toRequestBody(JSON_MEDIA_TYPE)
        fun attachClientHeaders(builder: Request.Builder): Request.Builder = builder
                .header("X-Pebble-Protocol", CLIENT_PROTOCOL.toString()).header("X-Pebble-Client", "android").header("X-Pebble-App", "pebble").header("X-Pebble-Version", BuildConfig.VERSION_NAME)
        internal fun isSameOrigin(a: HttpUrl, b: HttpUrl): Boolean = a.scheme == b.scheme && a.host == b.host && a.port == b.port
    }
    private val trimmedBase: String = base.trim().trimEnd('/')
    private val baseHttp: HttpUrl? = if (trimmedBase.isEmpty()) null else trimmedBase.toHttpUrlOrNull()
    private fun currentEndpoint(): Triple<String, HttpUrl?, String> {
        val provided = endpointProvider?.invoke() ?: return Triple(trimmedBase, baseHttp, token)
        val liveBase = provided.first.trim().trimEnd('/')
        if (liveBase.isEmpty()) return Triple(trimmedBase, baseHttp, token)
        return Triple(liveBase, liveBase.toHttpUrlOrNull(), provided.second)
    }
    internal fun resolveRequestTarget(path: String, requireSameOrigin: Boolean = false): ResolvedRequestTarget {
        val (curBase, curBaseHttp, _) = currentEndpoint()
        val baseUrl = curBaseHttp ?: throw HubException(L.t("enterValidAddr"))
        val trimmedPath = path.trim()
        if (trimmedPath.isEmpty()) throw HubException(L.t("enterValidAddr"))
        if (trimmedPath.startsWith("http://", ignoreCase = true) || trimmedPath.startsWith("https://", ignoreCase = true)) {
            val targetHttp = trimmedPath.toHttpUrlOrNull() ?: throw HubException(L.t("enterValidAddr"))
            val sameOrigin = isSameOrigin(baseUrl, targetHttp)
            if (requireSameOrigin && !sameOrigin) { throw HubException("Cross-origin URL rejected", status = 403, code = "cross_origin_rejected") }
            return ResolvedRequestTarget(url = targetHttp.toString(), attachAuth = sameOrigin)
        }
        if (trimmedPath.startsWith("//") || trimmedPath.contains("://")) { throw HubException(L.t("enterValidAddr")) }
        val rel = if (trimmedPath.startsWith("/")) trimmedPath else "/$trimmedPath"
        val full = "$curBase$rel"
        val targetHttp = full.toHttpUrlOrNull() ?: throw HubException(L.t("enterValidAddr"))
        val sameOrigin = isSameOrigin(baseUrl, targetHttp)
        if (!sameOrigin) { throw HubException("Cross-origin URL rejected", status = 403, code = "cross_origin_rejected") }
        return ResolvedRequestTarget(url = full, attachAuth = true)
    }
    internal fun buildRequest(path: String, method: String = "GET", body: Map<String, Any?>? = null, headers: Map<String, String> = emptyMap(), requireSameOrigin: Boolean = false): Request {
        val (_, _, curToken) = currentEndpoint()
        val target = resolveRequestTarget(path, requireSameOrigin = requireSameOrigin); val builder = attachClientHeaders(Request.Builder().url(target.url)); headers.forEach { (k, v) -> builder.header(k, v) }; if (headers.keys.none { it.equals("Idempotency-Key", ignoreCase = true) }) { (body?.get("clientMsgId") as? String)?.trim()?.takeIf { it.isNotEmpty() }?.let { builder.header("Idempotency-Key", it) } }; if (curToken.isNotEmpty() && target.attachAuth) { builder.header("Authorization", "Bearer $curToken") }
        val reqBody = if (body != null) { val jsonText = mapToJsonObject(body).toString(); jsonText.toRequestBody(JSON_MEDIA_TYPE) } else if (method == "POST" || method == "PUT" || method == "PATCH") { EMPTY_JSON_BODY } else { null }
        when (method) {
            "GET" -> builder.get()
            "DELETE" -> builder.delete(reqBody)
            else -> builder.method(method, reqBody)
        }
        return builder.build()
    }
    private fun logApiFailure(method: String, path: String, status: Int? = null, error: Throwable? = null, detail: String? = null) {
        if (error is CancellationException) return
        if (status == 401 || status == 304) return
        val cleanPath = path.substringBefore('?')
        if (cleanPath.contains("/api/debug/logs")) return
        if (status != null) {
            val level = if (status >= 500) "error" else "warn"
            val suffix = detail?.trim()?.take(160)?.takeIf { it.isNotEmpty() }?.let { " ($it)" }.orEmpty()
            ClientDiagnosticsLogger.log(level, "api", "$method $cleanPath -> HTTP $status$suffix", mapOf("method" to method, "path" to cleanPath, "status" to status.toString()))
        } else if (error != null) {
            val errMsg = error.message?.trim()?.take(160).orEmpty()
            val summary = if (errMsg.isNotEmpty()) "${error.javaClass.simpleName}: $errMsg" else error.javaClass.simpleName
            ClientDiagnosticsLogger.log("error", "api", "$method $cleanPath network error: $summary", mapOf("method" to method, "path" to cleanPath))
        }
    }
    private suspend fun Call.awaitResponse(): Response = suspendCancellableCoroutine { cont ->
        cont.invokeOnCancellation { runCatching { cancel() } }
        enqueue(object : okhttp3.Callback {
            override fun onFailure(call: Call, e: IOException) {
                if (cont.isActive) cont.resumeWithException(e)
            }
            override fun onResponse(call: Call, response: Response) {
                if (cont.isActive) cont.resume(response) else runCatching { response.close() }
            }
        })
    }
    private suspend fun handleStructuredAuthOrRetry(
        err: HubException,
        bypassGate: Boolean,
        canRetry: Boolean,
        attempt: Int,
        allowCrossHostRetry: Boolean = true,
        endpointBefore: String = "",
    ): Boolean {
        if (err.isAuthRevoked) {
            if (!bypassGate) onAuthRevoked?.invoke(err)
            throw err
        }
        if (!bypassGate && (err.isPeerTokenMismatch || err.isTunnelTransient) && onSilentReconnect != null) {
            val reconnected = onSilentReconnect.invoke(err)
            val endpointAfter = endpointIdentityProvider?.invoke() ?: currentEndpoint().first
            val sameEndpoint = endpointBefore == endpointAfter
            if (attempt == 0 && canRetry && reconnected && (allowCrossHostRetry || sameEndpoint || isDefinitelyPreExecutionError(err))) return true
        }
        throw err
    }
    suspend fun rawBytes(path: String, method: String = "GET", body: Map<String, Any?>? = null, headers: Map<String, String> = emptyMap(), longTimeout: Boolean = false, sendTimeout: Boolean = false, framePollTimeout: Boolean = false, fastTimeout: Boolean = false, lanProbeTimeout: Boolean = false, requireSameOrigin: Boolean = false, bypassGate: Boolean = false): ByteArray =
        withContext(Dispatchers.IO) {
            val effectiveBypass = bypassGate || lanProbeTimeout || fastTimeout
            val canRetry = !effectiveBypass && isIdempotentHttpRequest(method, headers, body)
            val allowCrossHostRetry = !method.trim().equals("POST", ignoreCase = true)
            val httpClient = when {
                lanProbeTimeout -> SharedHttp.lanProbeClient
                fastTimeout -> SharedHttp.fastClient
                framePollTimeout -> SharedHttp.framePollClient
                sendTimeout -> SharedHttp.sendMessageClient
                longTimeout -> SharedHttp.longApiClient
                else -> SharedHttp.apiClient
            }
            for (attempt in 0 until 2) {
                if (!effectiveBypass) {
                    beforeRequest?.invoke()
                }
                val endpointBefore = endpointIdentityProvider?.invoke() ?: currentEndpoint().first
                val request = buildRequest(path, method = method, body = body, headers = headers, requireSameOrigin = requireSameOrigin)
                try {
                    httpClient.newCall(request).awaitResponse().use { resp ->
                        val code = resp.code
                        val bytes = resp.body?.bytes() ?: ByteArray(0)
                        if (code !in 200..299) {
                            val err = buildHubExceptionFromResponse(code, bytes, resp, defaultUnauthorizedMessage = L.t("invalidTokenErr"))
                            if (code != 401) {
                                logApiFailure(method, path, status = code, detail = err.message.ifEmpty { err.code })
                            }
                            if (handleStructuredAuthOrRetry(err, effectiveBypass, canRetry, attempt, allowCrossHostRetry, endpointBefore)) {
                                return@use
                            }
                        }
                        return@withContext bytes
                    }
                } catch (e: Throwable) {
                    if (e !is HubException && e !is CancellationException) {
                        if (attempt == 0 && canRetry && isRetryableTunnelError(e) && onSilentReconnect != null) {
                            if (onSilentReconnect.invoke(null)) {
                                val endpointAfter = endpointIdentityProvider?.invoke() ?: currentEndpoint().first
                                val sameEndpoint = endpointBefore == endpointAfter
                                if (allowCrossHostRetry || sameEndpoint || isDefinitelyPreExecutionError(e)) continue
                            }
                        }
                        logApiFailure(method, path, error = e)
                    }
                    throw e
                }
            }
            throw HubException("request failed")
        }
    suspend fun rawText(path: String, method: String = "GET", body: Map<String, Any?>? = null, headers: Map<String, String> = emptyMap(), longTimeout: Boolean = false, sendTimeout: Boolean = false, framePollTimeout: Boolean = false, fastTimeout: Boolean = false, lanProbeTimeout: Boolean = false): String = withContext(Dispatchers.IO) { String(rawBytes(path, method, body, headers = headers, longTimeout = longTimeout, sendTimeout = sendTimeout, framePollTimeout = framePollTimeout, fastTimeout = fastTimeout, lanProbeTimeout = lanProbeTimeout), Charsets.UTF_8) }
    suspend inline fun <reified T> call(path: String, method: String = "GET", body: Map<String, Any?>? = null, headers: Map<String, String> = emptyMap(), longTimeout: Boolean = false, sendTimeout: Boolean = false, framePollTimeout: Boolean = false, fastTimeout: Boolean = false, lanProbeTimeout: Boolean = false): T = withContext(Dispatchers.IO) { val text = rawText(path, method, body, headers = headers, longTimeout = longTimeout, sendTimeout = sendTimeout, framePollTimeout = framePollTimeout, fastTimeout = fastTimeout, lanProbeTimeout = lanProbeTimeout).ifBlank { "{}" }; HubJson.decodeFromString(text) }
    sealed class MessagesFetchResult {
        data class NotModified(val etag: String) : MessagesFetchResult()
        data class Modified(val messages: List<ChatMessage>, val etag: String, val delta: Boolean = false, val hasMoreBefore: Boolean = false, val hasMoreAfter: Boolean = false, val oldestId: String? = null, val newestId: String? = null) : MessagesFetchResult()
    }
    sealed class BootstrapFetchResult {
        data class NotModified(val etag: String) : BootstrapFetchResult()
        data class Modified(val bootstrap: BootstrapResp, val etag: String) : BootstrapFetchResult()
    }
    suspend fun fetchBootstrapConditional(activeBot: String? = null, messagesLimit: Int = 200, activeBotEtag: String = "", activeBotAfterId: String = "", ifNoneMatch: String = "", fastTimeout: Boolean = false, lanProbeTimeout: Boolean = false): BootstrapFetchResult = withContext(Dispatchers.IO) {
        val params = mutableListOf<String>()
        if (!activeBot.isNullOrBlank()) {
            params.add("activeBot=${encodeURIComponent(activeBot)}")
            params.add("messagesLimit=$messagesLimit")
            if (activeBotEtag.isNotEmpty()) params.add("activeBotEtag=${encodeURIComponent(activeBotEtag)}")
            if (activeBotAfterId.isNotEmpty()) params.add("activeBotAfterId=${encodeURIComponent(activeBotAfterId)}")
        }
        val qs = if (params.isEmpty()) "" else "?" + params.joinToString("&")
        val path = "/api/bootstrap$qs"
        val target = resolveRequestTarget(path)
        val builder = attachClientHeaders(Request.Builder().url(target.url))
        if (token.isNotEmpty() && target.attachAuth) { builder.header("Authorization", "Bearer $token") }
        if (ifNoneMatch.isNotEmpty()) { builder.header("If-None-Match", ifNoneMatch) }
        val request = builder.get().build()
        val httpClient = when {
            lanProbeTimeout -> SharedHttp.lanProbeClient
            fastTimeout -> SharedHttp.fastClient
            else -> SharedHttp.apiClient
        }
        try {
            httpClient.newCall(request).awaitResponse().use { resp ->
                val code = resp.code
                val responseEtag = resp.header("ETag").orEmpty()
                if (code == 304) { return@withContext BootstrapFetchResult.NotModified(etag = responseEtag.ifEmpty { ifNoneMatch }) }
                val bytes = resp.body?.bytes() ?: ByteArray(0)
                if (code !in 200..299) {
                    val err = buildHubExceptionFromResponse(code, bytes, resp, defaultUnauthorizedMessage = L.t("invalidTokenErr"))
                    if (code != 401) logApiFailure("GET", path, status = code, detail = err.message.ifEmpty { err.code })
                    throw err
                }
                val text = String(bytes, Charsets.UTF_8).ifBlank { "{}" }
                BootstrapFetchResult.Modified(bootstrap = HubJson.decodeFromString(text), etag = responseEtag)
            }
        } catch (e: Throwable) {
            if (e !is HubException && e !is CancellationException) {
                logApiFailure("GET", path, error = e)
            }
            throw e
        }
    }
    suspend fun fetchBootstrap(activeBot: String? = null, messagesLimit: Int = 200, activeBotEtag: String = "", activeBotAfterId: String = "", fastTimeout: Boolean = false, lanProbeTimeout: Boolean = false): BootstrapResp =
        (fetchBootstrapConditional(activeBot = activeBot, messagesLimit = messagesLimit, activeBotEtag = activeBotEtag, activeBotAfterId = activeBotAfterId, ifNoneMatch = "", fastTimeout = fastTimeout, lanProbeTimeout = lanProbeTimeout) as BootstrapFetchResult.Modified).bootstrap
    suspend fun fetchMessages(botId: String, limit: Int = 200, etag: String = "", afterId: String = ""): MessagesFetchResult = withContext(Dispatchers.IO) {
        val afterParam = if (afterId.isNotEmpty() && etag.isNotEmpty()) "&afterId=${encodeURIComponent(afterId)}" else ""
        val path = "/api/bots/${encodeURIComponent(botId)}/messages?limit=$limit$afterParam"
        for (attempt in 0 until 2) {
            beforeRequest?.invoke()
            val (_, _, curToken) = currentEndpoint()
            val target = resolveRequestTarget(path)
            val builder = attachClientHeaders(Request.Builder().url(target.url))
            if (curToken.isNotEmpty() && target.attachAuth) { builder.header("Authorization", "Bearer $curToken") }
            if (etag.isNotEmpty()) { builder.header("If-None-Match", etag) }
            val request = builder.get().build()
            try {
                SharedHttp.apiClient.newCall(request).awaitResponse().use { resp ->
                    val code = resp.code
                    val responseEtag = resp.header("ETag").orEmpty()
                    if (code == 304) { return@withContext MessagesFetchResult.NotModified(etag = responseEtag.ifEmpty { etag }) }
                    val bytes = resp.body?.bytes() ?: ByteArray(0)
                    if (code !in 200..299) {
                        val err = buildHubExceptionFromResponse(code, bytes, resp, defaultUnauthorizedMessage = L.t("invalidTokenErr"))
                        if (code != 401) logApiFailure("GET", path, status = code, detail = err.message.ifEmpty { err.code })
                        if (handleStructuredAuthOrRetry(err, bypassGate = false, canRetry = true, attempt = attempt)) {
                            return@use
                        }
                    }
                    val text = String(bytes, Charsets.UTF_8).ifBlank { "{}" }
                    val decoded = HubJson.decodeFromString<MessagesResp>(text)
                    return@withContext MessagesFetchResult.Modified(messages = decoded.messages.orEmpty(), etag = responseEtag, delta = decoded.delta == true, hasMoreBefore = decoded.hasMoreBefore, hasMoreAfter = decoded.hasMoreAfter, oldestId = decoded.oldestId, newestId = decoded.newestId)
                }
            } catch (e: Throwable) {
                if (e !is HubException && e !is CancellationException) {
                    if (attempt == 0 && isRetryableTunnelError(e) && onSilentReconnect != null) {
                        if (onSilentReconnect.invoke(null)) continue
                    }
                    logApiFailure("GET", path, error = e)
                }
                throw e
            }
        }
        throw HubException("request failed")
    }
    suspend fun fetchMessagesPage(
        botId: String,
        limit: Int? = null,
        beforeId: String? = null,
        afterId: String? = null,
        direction: String? = null,
        aroundId: String? = null,
        before: Int? = null,
        after: Int? = null,
    ): MessagesResp = call(
        buildMessagePagePath(
            botId = botId,
            limit = limit,
            beforeId = beforeId,
            afterId = afterId,
            direction = direction,
            aroundId = aroundId,
            before = before,
            after = after,
        ),
    )
    suspend fun markBotRead(
        botId: String,
        lastReadMsgId: String? = null,
        lastReadAt: String? = null,
        unread: Boolean = false,
    ): BotReadPayload {
        val body = buildMap<String, Any?> {
            lastReadMsgId?.trim()?.takeIf { it.isNotEmpty() }?.let { put("lastReadMsgId", it) }
            lastReadAt?.trim()?.takeIf { it.isNotEmpty() }?.let { put("lastReadAt", it) }
            if (unread) put("unread", true)
        }
        return call(
            path = "/api/bots/${encodeURIComponent(botId)}/read",
            method = "PUT",
            body = body,
        )
    }
    suspend fun putPresence(
        clientId: String,
        deviceId: String? = null,
        platform: String = "android",
        activeBotId: String? = null,
        focused: Boolean,
    ): OkResp {
        val body = buildMap<String, Any?> {
            put("clientId", clientId.trim())
            deviceId?.trim()?.takeIf { it.isNotEmpty() }?.let { put("deviceId", it) }
            if (platform.isNotBlank()) put("platform", platform.trim())
            activeBotId?.trim()?.takeIf { it.isNotEmpty() }?.let { put("activeBotId", it) }
            put("focused", focused)
        }
        return call(path = "/api/presence", method = "PUT", body = body, fastTimeout = true)
    }
    suspend fun triggerComposerPrediction(
        botId: String,
        sessionId: String? = null,
    ): ComposerPredictionTriggerResp {
        val cleanBotId = botId.trim()
        val body = buildMap<String, Any?> {
            sessionId?.trim()?.takeIf { it.isNotEmpty() }?.let { put("sessionId", it) }
        }
        return call(
            path = "/api/bots/${encodeURIComponent(cleanBotId)}/composer-prediction/trigger",
            method = "POST",
            body = body,
        )
    }
    suspend fun searchGlobalMessages(
        query: String,
        botId: String? = null,
        before: String? = null,
        limit: Int = 20,
        maxChars: Int = 140,
    ): HistorySearchResp = call(
        globalSearchMessagesPath(
            query = query,
            botId = botId,
            before = before,
            limit = limit,
            maxChars = maxChars,
        ),
    )
    private fun uploadBackoffMs(attempt: Int): Long {
        val exp = min(5_000L, 800L shl attempt.coerceIn(0, 4))
        val jitter = (Math.random() * exp * 0.15).toLong()
        return exp + jitter
    }
    private fun parseReceivedBytes(bytes: ByteArray): Int? = runCatching {
        val obj = HubJson.parseToJsonElement(String(bytes, Charsets.UTF_8)).jsonObject
        (obj["receivedBytes"] as? JsonPrimitive)?.longOrNull?.toInt()
    }.getOrNull()
    private suspend fun tryCheckAttachmentHash(botId: String, sha256Hex: String, filename: String, size: Int): InboundAttachmentResponse? {
        if (sha256Hex.isEmpty() || size <= 0) return null
        val hit = runCatching {
            call<AttachmentHashCheckResponse>("/api/bots/${encodeURIComponent(botId)}/attachments/check", method = "POST", body = mapOf("sha256" to sha256Hex, "filename" to filename, "size" to size))
        }.getOrNull()
        return if (hit?.hit == true) hit.attachment else null
    }
    suspend fun deleteStagedAttachment(botId: String, attachmentId: String) { if (botId.isEmpty() || attachmentId.isEmpty()) return; runCatching { call<OkResp>("/api/bots/${encodeURIComponent(botId)}/attachments/${encodeURIComponent(attachmentId)}", method = "DELETE") } }
    suspend fun uploadAttachmentSmart(botId: String, bytes: ByteArray, filename: String, mimeType: String, onProgress: ((Int) -> Unit)? = null): InboundAttachmentResponse = withContext(Dispatchers.IO) {
        val sha256Hex = bytesToHexLower(java.security.MessageDigest.getInstance("SHA-256").digest(bytes))
        tryCheckAttachmentHash(botId, sha256Hex, filename, bytes.size)?.let {
            onProgress?.invoke(100)
            return@withContext it
        }
        val chunkThreshold = 2 * 1024 * 1024
        val chunkFallbackMinBytes = 256 * 1024
        val maxAttempts = 4
        if (bytes.size > chunkThreshold) {
            return@withContext uploadAttachmentChunked(botId = botId, bytes = bytes, filename = filename, sha256Hex = sha256Hex, onProgress = onProgress)
        }
        val path = "/api/bots/${encodeURIComponent(botId)}/attachments"
        var lastErr: Throwable? = null
        for (attempt in 0 until maxAttempts) {
            kotlinx.coroutines.currentCoroutineContext().ensureActive()
            try {
                val res = uploadAttachment(path, bytes, filename, mimeType, forceCloseConnection = attempt > 0)
                onProgress?.invoke(100)
                return@withContext res
            } catch (e: Throwable) {
                if (e is CancellationException) throw e
                lastErr = e
                if (attempt + 1 >= maxAttempts || !isRetryableUploadError(e)) {
                    logApiFailure("POST", path, status = (e as? HubException)?.status, error = if (e is HubException) null else e, detail = (e as? HubException)?.message)
                    throw e
                }
                tryCheckAttachmentHash(botId, sha256Hex, filename, bytes.size)?.let {
                    onProgress?.invoke(100)
                    return@withContext it
                }
                delay(uploadBackoffMs(attempt))
                if (bytes.size > chunkFallbackMinBytes) {
                    return@withContext uploadAttachmentChunked(botId = botId, bytes = bytes, filename = filename, sha256Hex = sha256Hex, onProgress = onProgress)
                }
            }
        }
        throw lastErr ?: HubException(L.t("uploadFailed"))
    }
    private suspend fun uploadAttachmentChunked(botId: String, bytes: ByteArray, filename: String, sha256Hex: String, onProgress: ((Int) -> Unit)?): InboundAttachmentResponse {
        val base = "/api/bots/${encodeURIComponent(botId)}/attachments/uploads"
        val uploadClient = SharedHttp.uploadClient
        val maxAttempts = 4
        var sessionRestarts = 0
        while (true) {
            kotlinx.coroutines.currentCoroutineContext().ensureActive()
            var initSess: ChunkedUploadSessionResponse? = null
            var initErr: Throwable? = null
            for (attempt in 0 until maxAttempts) {
                kotlinx.coroutines.currentCoroutineContext().ensureActive()
                try {
                    val target = resolveRequestTarget(base, requireSameOrigin = true)
                    val jsonBody = mapToJsonObject(mapOf("filename" to filename, "size" to bytes.size, "sha256" to sha256Hex)).toString().toRequestBody(JSON_MEDIA_TYPE)
                    val reqBuilder = attachClientHeaders(Request.Builder().url(target.url).post(jsonBody))
                    if (attempt > 0) reqBuilder.header("Connection", "close")
                    if (token.isNotEmpty() && target.attachAuth) reqBuilder.header("Authorization", "Bearer $token")
                    uploadClient.newCall(reqBuilder.build()).awaitResponse().use { resp ->
                        val code = resp.code
                        val respBytes = resp.body?.bytes() ?: ByteArray(0)
                        if (code !in 200..299) {
                            val err = buildHubExceptionFromResponse(code, respBytes, resp, defaultUnauthorizedMessage = L.t("invalidTokenErr"))
                            if (err.isAuthRevoked) onAuthRevoked?.invoke(err)
                            else if (err.isPeerTokenMismatch || err.isTunnelTransient) onSilentReconnect?.invoke(err)
                            throw err
                        }
                        initSess = HubJson.decodeFromString(String(respBytes, Charsets.UTF_8))
                    }
                    break
                } catch (e: Throwable) {
                    if (e is CancellationException) throw e
                    initErr = e
                    if (attempt + 1 >= maxAttempts || !isRetryableUploadError(e)) throw e
                    delay(uploadBackoffMs(attempt))
                }
            }
            val session = initSess ?: throw (initErr ?: HubException(L.t("uploadFailed")))
            val uploadId = session.uploadId
            val chunkSize = (session.chunkSize ?: (1 * 1024 * 1024)).coerceAtLeast(256 * 1024)
            var offset = 0
            var restartSession = false
            try {
                while (offset < bytes.size) {
                    kotlinx.coroutines.currentCoroutineContext().ensureActive()
                    val end = minOf(bytes.size, offset + chunkSize)
                    var chunkCommitted = false
                    var lastChunkErr: Throwable? = null
                    for (attempt in 0 until maxAttempts) {
                        kotlinx.coroutines.currentCoroutineContext().ensureActive()
                        try {
                            val target = resolveRequestTarget("$base/${encodeURIComponent(uploadId)}?offset=$offset", requireSameOrigin = true)
                            val reqBuilder = attachClientHeaders(Request.Builder().url(target.url).put(bytes.toRequestBody(OCTET_STREAM_MEDIA_TYPE, offset, end - offset)))
                            if (attempt > 0) reqBuilder.header("Connection", "close")
                            if (token.isNotEmpty() && target.attachAuth) reqBuilder.header("Authorization", "Bearer $token")
                            uploadClient.newCall(reqBuilder.build()).awaitResponse().use { resp ->
                                val code = resp.code
                                val respBytes = resp.body?.bytes() ?: ByteArray(0)
                                if (code == 401) {
                                    val err = buildHubExceptionFromResponse(401, respBytes, resp, defaultUnauthorizedMessage = L.t("invalidTokenErr"))
                                    if (err.isAuthRevoked) onAuthRevoked?.invoke(err)
                                    else if (err.isPeerTokenMismatch || err.isTunnelTransient) onSilentReconnect?.invoke(err)
                                    throw err
                                }
                                if (code == 409) {
                                    val serverOff = parseReceivedBytes(respBytes)
                                    if (serverOff != null && serverOff in 0..bytes.size && serverOff != offset) {
                                        offset = serverOff
                                        onProgress?.invoke(((offset.toLong() * 100L) / bytes.size.toLong()).toInt().coerceAtMost(99))
                                        chunkCommitted = true
                                        return@use
                                    }
                                    val details = parseHubErrorDetails(respBytes)
                                    throw HubException(message = details.message ?: "HTTP $code", status = code, code = details.code)
                                }
                                if (code == 404 && sessionRestarts < 1) {
                                    sessionRestarts += 1
                                    restartSession = true
                                    return@use
                                }
                                if (code !in 200..299) {
                                    val details = parseHubErrorDetails(respBytes)
                                    throw HubException(message = details.message ?: "HTTP $code", status = code, code = details.code)
                                }
                                val serverOff = parseReceivedBytes(respBytes)
                                offset = if (serverOff != null && serverOff >= end && serverOff <= bytes.size) serverOff else end
                                onProgress?.invoke(((offset.toLong() * 100L) / bytes.size.toLong()).toInt().coerceAtMost(99))
                                chunkCommitted = true
                            }
                            if (chunkCommitted || restartSession) break
                        } catch (e: Throwable) {
                            if (e is CancellationException) throw e
                            lastChunkErr = e
                            if (attempt + 1 >= maxAttempts || !isRetryableUploadError(e)) throw e
                            delay(uploadBackoffMs(attempt))
                        }
                    }
                    if (restartSession) break
                    if (!chunkCommitted) throw (lastChunkErr ?: HubException(L.t("uploadFailed")))
                }
                if (restartSession) continue
                var completeErr: Throwable? = null
                for (attempt in 0 until maxAttempts) {
                    kotlinx.coroutines.currentCoroutineContext().ensureActive()
                    try {
                        val target = resolveRequestTarget("$base/${encodeURIComponent(uploadId)}/complete", requireSameOrigin = true)
                        val reqBuilder = attachClientHeaders(Request.Builder().url(target.url).post(EMPTY_JSON_BODY))
                        if (attempt > 0) reqBuilder.header("Connection", "close")
                        if (token.isNotEmpty() && target.attachAuth) reqBuilder.header("Authorization", "Bearer $token")
                        val done = uploadClient.newCall(reqBuilder.build()).awaitResponse().use { resp ->
                            val code = resp.code
                            val respBytes = resp.body?.bytes() ?: ByteArray(0)
                            if (code !in 200..299) {
                                val err = buildHubExceptionFromResponse(code, respBytes, resp, defaultUnauthorizedMessage = L.t("invalidTokenErr"))
                                if (err.isAuthRevoked) onAuthRevoked?.invoke(err)
                                else if (err.isPeerTokenMismatch || err.isTunnelTransient) onSilentReconnect?.invoke(err)
                                throw err
                            }
                            HubJson.decodeFromString<InboundAttachmentResponse>(String(respBytes, Charsets.UTF_8))
                        }
                        onProgress?.invoke(100)
                        return done
                    } catch (e: Throwable) {
                        if (e is CancellationException) throw e
                        completeErr = e
                        tryCheckAttachmentHash(botId, sha256Hex, filename, bytes.size)?.let {
                            onProgress?.invoke(100)
                            return it
                        }
                        if (attempt + 1 >= maxAttempts || !isRetryableUploadError(e)) throw e
                        delay(uploadBackoffMs(attempt))
                    }
                }
                throw (completeErr ?: HubException(L.t("uploadFailed")))
            } catch (e: CancellationException) {
                runCatching { call<OkResp>("$base/${encodeURIComponent(uploadId)}", method = "DELETE") }
                throw e
            } catch (e: Throwable) {
                if (isRetryableUploadError(e)) {
                    tryCheckAttachmentHash(botId, sha256Hex, filename, bytes.size)?.let {
                        onProgress?.invoke(100)
                        return it
                    }
                }
                logApiFailure("POST", "$base/complete", status = (e as? HubException)?.status, error = if (e is HubException) null else e, detail = (e as? HubException)?.message)
                throw e
            }
        }
    }
    suspend fun uploadAttachment(path: String, bytes: ByteArray, filename: String, mimeType: String, forceCloseConnection: Boolean = false): InboundAttachmentResponse = withContext(Dispatchers.IO) {
        beforeRequest?.invoke()
        val (_, _, curToken) = currentEndpoint()
        val target = resolveRequestTarget(path, requireSameOrigin = true); val safeName = filename.replace("\"", "_"); val fileBody = bytes.toRequestBody(mimeType.toMediaType()); val multipart = MultipartBody.Builder().setType(MultipartBody.FORM).addFormDataPart("file", safeName, fileBody).build(); val builder = attachClientHeaders(Request.Builder() .url(target.url) .post(multipart)); if (forceCloseConnection) { builder.header("Connection", "close") }; if (curToken.isNotEmpty() && target.attachAuth) { builder.header("Authorization", "Bearer $curToken") }
        SharedHttp.uploadClient.newCall(builder.build()).awaitResponse().use { resp -> val code = resp.code; val respBytes = resp.body?.bytes() ?: ByteArray(0); if (code !in 200..299) { val err = buildHubExceptionFromResponse(code, respBytes, resp, defaultUnauthorizedMessage = L.t("invalidTokenErr")); if (err.isAuthRevoked) onAuthRevoked?.invoke(err) else if (err.isPeerTokenMismatch || err.isTunnelTransient) onSilentReconnect?.invoke(err); throw err }; HubJson.decodeFromString(String(respBytes, Charsets.UTF_8)) }
    }
    suspend fun transcribeVoice(bytes: ByteArray, filename: String = "dictation.wav", mimeType: String = "audio/wav", language: String = "auto", hotwords: List<String> = emptyList()): VoiceTranscribeResult = withContext(Dispatchers.IO) {
        val target = resolveRequestTarget("/api/voice/transcribe", requireSameOrigin = true)
        val safeName = filename.replace("\"", "_")
        val fileBody = bytes.toRequestBody(mimeType.toMediaType())
        val mp = MultipartBody.Builder()
            .setType(MultipartBody.FORM)
            .addFormDataPart("file", safeName, fileBody)
        val cleanLang = language.trim()
        if (cleanLang.isNotEmpty() && !cleanLang.equals("auto", ignoreCase = true)) {
            mp.addFormDataPart("language", cleanLang)
        }
        val cleanHotwords = hotwords.map { it.trim() }.filter { it.isNotEmpty() }.joinToString(", ")
        if (cleanHotwords.isNotEmpty()) {
            mp.addFormDataPart("hotwords", cleanHotwords)
        }
        val builder = attachClientHeaders(Request.Builder().url(target.url).post(mp.build()))
        if (token.isNotEmpty() && target.attachAuth) {
            builder.header("Authorization", "Bearer $token")
        }
        SharedHttp.uploadClient.newCall(builder.build()).awaitResponse().use { resp ->
            val code = resp.code
            val respBytes = resp.body?.bytes() ?: ByteArray(0)
            if (code !in 200..299) {
                val err = buildHubExceptionFromResponse(code, respBytes, resp, defaultUnauthorizedMessage = L.t("invalidTokenErr"))
                if (err.isAuthRevoked) onAuthRevoked?.invoke(err)
                else if (err.isPeerTokenMismatch || err.isTunnelTransient) onSilentReconnect?.invoke(err)
                throw err
            }
            HubJson.decodeFromString(String(respBytes, Charsets.UTF_8))
        }
    }
    suspend fun listWorkspaceFiles(botId: String, path: String = "", showHidden: Boolean = false): WorkspaceListResult { val params = mutableListOf<String>(); if (path.isNotEmpty()) params.add("path=${encodeURIComponent(path)}"); if (showHidden) params.add("showHidden=1"); val qs = if (params.isEmpty()) "" else "?" + params.joinToString("&"); return call("/api/bots/${encodeURIComponent(botId)}/files$qs") }
    suspend fun readWorkspaceFile(botId: String, path: String, maxBytes: Int? = null): WorkspaceFileContent { val maxParam = if (maxBytes != null && maxBytes > 0) "&maxBytes=$maxBytes" else ""; return call("/api/bots/${encodeURIComponent(botId)}/files/content?path=${encodeURIComponent(path)}$maxParam") }; suspend fun readMediaPreview(mediaUrl: String, name: String? = null, full: Boolean = false): WorkspaceFileContent { val cleanBase = mediaUrl.trim().substringBefore('?').trimEnd('/'); val params = mutableListOf<String>(); if (!name.isNullOrBlank()) params.add("name=${encodeURIComponent(name.trim())}"); if (full) params.add("full=1"); val qs = if (params.isEmpty()) "" else "?" + params.joinToString("&"); return call("$cleanBase/preview$qs") }; suspend fun listPinnedArtifacts(botId: String): List<PinnedArtifact> = call<PinnedArtifactsResp>("/api/bots/${encodeURIComponent(botId)}/pinned-artifacts").artifacts; suspend fun pinArtifact(botId: String, path: String? = null, mediaId: String? = null, filename: String? = null, title: String? = null): PinnedArtifact { val body = mutableMapOf<String, Any>("pinnedBy" to "user"); if (!path.isNullOrBlank()) body["path"] = path.trim(); if (!mediaId.isNullOrBlank()) body["mediaId"] = mediaId.trim(); if (!filename.isNullOrBlank()) body["filename"] = filename.trim(); if (!title.isNullOrBlank()) body["title"] = title.trim(); return call("/api/bots/${encodeURIComponent(botId)}/pinned-artifacts", method = "POST", body = body) }; suspend fun unpinArtifact(botId: String, path: String) { call<OkResp>("/api/bots/${encodeURIComponent(botId)}/pinned-artifacts/unpin", method = "POST", body = mapOf("path" to path)) }; suspend fun issueWorkspaceFileTicket(botId: String, path: String): WorkspaceFileTicketResp = call("/api/bots/${encodeURIComponent(botId)}/files/ticket", method = "POST", body = mapOf("path" to path))
    fun workspaceFileRawUrl(botId: String, path: String, ticket: String, download: Boolean = false): String { val qs = buildString { append("path=").append(encodeURIComponent(path)); append("&ticket=").append(encodeURIComponent(ticket)); if (download) append("&download=1") }; return "$base/api/bots/${encodeURIComponent(botId)}/files/raw?$qs" }
    suspend fun downloadWorkspaceFileToTemp(cacheDir: java.io.File, botId: String, path: String, fileName: String): java.io.File = withContext(Dispatchers.IO) { val tk = issueWorkspaceFileTicket(botId, path); val url = workspaceFileRawUrl(botId, path, tk.ticket, download = true); val bytes = rawBytes(url, requireSameOrigin = true); val destDir = java.io.File(cacheDir, "pebble-files").apply { mkdirs() }; val safeName = sanitizeTempFileName(fileName, fallback = "file"); val dest = java.io.File(destDir, safeName); val destDirCanon = destDir.canonicalPath; val destCanon = dest.canonicalPath; if (!destCanon.startsWith("$destDirCanon${java.io.File.separator}")) { throw IOException("Invalid temp file path") }; dest.writeBytes(bytes); dest }
    sealed class ProjectsFetchResult {
        data class NotModified(val etag: String) : ProjectsFetchResult()
        data class Modified(val projects: List<ProjectView>, val etag: String) : ProjectsFetchResult()
    }
    suspend fun listProjectsConditional(ifNoneMatch: String = ""): ProjectsFetchResult = withContext(Dispatchers.IO) {
        val path = "/api/projects"
        for (attempt in 0 until 2) {
            beforeRequest?.invoke()
            val (_, _, curToken) = currentEndpoint()
            val target = resolveRequestTarget(path)
            val builder = attachClientHeaders(Request.Builder().url(target.url))
            if (curToken.isNotEmpty() && target.attachAuth) { builder.header("Authorization", "Bearer $curToken") }
            if (ifNoneMatch.isNotEmpty()) { builder.header("If-None-Match", ifNoneMatch) }
            val request = builder.get().build()
            try {
                SharedHttp.apiClient.newCall(request).awaitResponse().use { resp ->
                    val code = resp.code
                    val responseEtag = resp.header("ETag").orEmpty()
                    if (code == 304) { return@withContext ProjectsFetchResult.NotModified(etag = responseEtag.ifEmpty { ifNoneMatch }) }
                    val bytes = resp.body?.bytes() ?: ByteArray(0)
                    if (code !in 200..299) {
                        val err = buildHubExceptionFromResponse(code, bytes, resp, defaultUnauthorizedMessage = L.t("invalidTokenErr"))
                        if (code != 401) logApiFailure("GET", path, status = code, detail = err.message.ifEmpty { err.code })
                        if (handleStructuredAuthOrRetry(err, bypassGate = false, canRetry = true, attempt = attempt)) {
                            return@use
                        }
                    }
                    val text = String(bytes, Charsets.UTF_8).ifBlank { "{}" }
                    val decoded = HubJson.decodeFromString<ProjectsResp>(text)
                    return@withContext ProjectsFetchResult.Modified(projects = decoded.projects, etag = responseEtag)
                }
            } catch (e: Throwable) {
                if (e !is HubException && e !is CancellationException) {
                    if (attempt == 0 && isRetryableTunnelError(e) && onSilentReconnect != null) {
                        if (onSilentReconnect.invoke(null)) continue
                    }
                    logApiFailure("GET", path, error = e)
                }
                throw e
            }
        }
        throw HubException("request failed")
    }
    suspend fun listProjects(): ProjectsResp = call("/api/projects"); suspend fun getProject(id: String): ProjectView = call("/api/projects/${encodeURIComponent(id)}"); suspend fun createProject(req: CreateProjectRequest): ProjectView = call("/api/projects", method = "POST", body = req.toBodyMap(), longTimeout = true)
    suspend fun updateProject(id: String, req: UpdateProjectRequest): ProjectView = withContext(Dispatchers.IO) { val text = rawText("/api/projects/${encodeURIComponent(id)}", method = "PATCH", body = req.toBodyMap()).ifBlank { "{}" }; val obj = HubJson.parseToJsonElement(text).jsonObject; if (obj["config"] is JsonObject) { HubJson.decodeFromJsonElement(obj) } else { ProjectView(config = HubJson.decodeFromJsonElement(obj)) } }
    suspend fun deleteProject(id: String, deleteMirror: Boolean = false) { val qs = if (deleteMirror) "?deleteMirror=true" else ""; rawText("/api/projects/${encodeURIComponent(id)}$qs", method = "DELETE") }
    suspend fun attachProject(id: String, req: AttachProjectRequest): ProjectAttachResult = call("/api/projects/${encodeURIComponent(id)}/attach", method = "POST", body = req.toBodyMap(), longTimeout = true); suspend fun checkoutProject(id: String, req: CheckoutProjectRequest): ProjectCheckoutResult = call("/api/projects/${encodeURIComponent(id)}/checkout", method = "POST", body = req.toBodyMap(), longTimeout = true)
    suspend fun syncProject(id: String, req: SyncProjectRequest = SyncProjectRequest()): ProjectSyncResult =
        call("/api/projects/${encodeURIComponent(id)}/sync", method = "POST", body = req.toBodyMap(), longTimeout = true)
    suspend fun getProjectStatus(id: String): ProjectStatus = withContext(Dispatchers.IO) { val text = rawText("/api/projects/${encodeURIComponent(id)}/status").ifBlank { "{}" }; val obj = HubJson.parseToJsonElement(text).jsonObject; val target = (obj["mirror"] as? JsonObject) ?: obj; HubJson.decodeFromJsonElement(target) }
    suspend fun getProjectLog(id: String, ref: String, limit: Int = 20): ProjectLogResp { val params = mutableListOf<String>(); if (ref.isNotBlank()) params.add("ref=${encodeURIComponent(ref)}"); if (limit > 0) params.add("limit=$limit"); val qs = if (params.isEmpty()) "" else "?" + params.joinToString("&"); return call("/api/projects/${encodeURIComponent(id)}/log$qs") }
    suspend fun getProjectDiff(id: String, fromRef: String, toRef: String, maxBytes: Int? = null): ProjectDiffResult { val params = mutableListOf("from=${encodeURIComponent(fromRef)}", "to=${encodeURIComponent(toRef)}"); if (maxBytes != null && maxBytes > 0) params.add("maxBytes=$maxBytes"); return call("/api/projects/${encodeURIComponent(id)}/diff?${params.joinToString("&")}") }
    suspend fun fetchVaultStatus(peerId: String? = null): VaultStatus = call(appendPeerIdParam("/api/vault/status", peerId))
    suspend fun updateVaultConfig(externalAgentEnabled: Boolean? = null, sshAgentSockEnabled: Boolean? = null, peerId: String? = null, ownerAuthHeaders: Map<String, String> = emptyMap()): VaultStatus { val body = buildMap<String, Any?> { externalAgentEnabled?.let { put("externalAgentEnabled", it) }; sshAgentSockEnabled?.let { put("sshAgentSockEnabled", it) } }; return call(appendPeerIdParam("/api/vault/config", peerId), method = "POST", body = body, headers = ownerAuthHeaders) }
    suspend fun installVaultExternalAgent(peerId: String? = null): VaultInstallAgentResult = call(appendPeerIdParam("/api/vault/install-agent", peerId), method = "POST", body = emptyMap())
    suspend fun listVaultItemsWithMeta(kind: String? = null, query: String? = null): VaultItemsResp { val params = mutableListOf<String>(); if (!kind.isNullOrBlank()) params.add("kind=${encodeURIComponent(kind)}"); if (!query.isNullOrBlank()) params.add("q=${encodeURIComponent(query)}"); val qs = if (params.isEmpty()) "" else "?" + params.joinToString("&"); return call("/api/vault/items$qs") }
    suspend fun listVaultItems(kind: String? = null, query: String? = null): List<VaultItemSummary> = listVaultItemsWithMeta(kind, query).items
    suspend fun createVaultItemWithDedup(input: VaultUpsertInput): VaultItemUpsertResp = call("/api/vault/items", method = "POST", body = input.toBodyMap())
    suspend fun createVaultItem(input: VaultUpsertInput): VaultItemSummary = createVaultItemWithDedup(input).item; suspend fun updateVaultItem(id: String, input: VaultUpsertInput): VaultItemSummary = call<VaultItemUpsertResp>("/api/vault/items/${encodeURIComponent(id)}", method = "PATCH", body = input.toBodyMap()).item
    suspend fun deleteVaultItem(id: String) { rawText("/api/vault/items/${encodeURIComponent(id)}", method = "DELETE") }
    suspend fun revealVaultItem(id: String): VaultRevealedItem = call("/api/vault/items/${encodeURIComponent(id)}/reveal", method = "POST", body = emptyMap()); suspend fun fetchVaultOTP(req: VaultOTPRequest): VaultOTPResult = call("/api/vault/otp", method = "POST", body = req.toBodyMap()); suspend fun importVaultItems(req: VaultImportRequest): VaultImportResult = call("/api/vault/import", method = "POST", body = req.toBodyMap(), longTimeout = true); suspend fun fetchVaultImportBrowsers(peerId: String? = null): VaultLocalBrowsersStatus = call(appendPeerIdParam("/api/vault/import/browsers", peerId)); suspend fun importVaultFromBrowser(req: VaultBrowserImportRequest, peerId: String? = null, ownerAuthHeaders: Map<String, String> = emptyMap()): VaultBrowserImportResult = call(appendPeerIdParam("/api/vault/import/browser", peerId), method = "POST", body = req.toBodyMap(), headers = ownerAuthHeaders, longTimeout = true); suspend fun exportVaultItems(req: VaultExportRequest, ownerAuthHeaders: Map<String, String> = emptyMap()): VaultExportResult = call("/api/vault/export", method = "POST", body = req.toBodyMap(), headers = ownerAuthHeaders, longTimeout = true)
    suspend fun scanVaultDuplicates(req: VaultDedupScanRequest = VaultDedupScanRequest()): VaultDedupScanResponse = call("/api/vault/dedup/scan", method = "POST", body = req.toBodyMap(), longTimeout = true)
    suspend fun previewVaultMerge(req: VaultDedupPreviewRequest): VaultDedupPreviewResponse = call("/api/vault/dedup/preview", method = "POST", body = req.toBodyMap())
    suspend fun mergeVaultItems(req: VaultDedupMergeRequest): VaultDedupMergeResponse = call("/api/vault/dedup/merge", method = "POST", body = req.toBodyMap(), longTimeout = true)
    suspend fun listVaultDedupIgnores(): List<VaultDedupIgnorePayload> = call<VaultDedupIgnoresListResp>("/api/vault/dedup/ignores").ignores
    suspend fun ignoreVaultDuplicateGroup(itemIds: List<String>, matchKeyDigest: String? = null): VaultDedupIgnoreResp { val body = buildMap<String, Any?> { put("itemIds", itemIds); matchKeyDigest?.takeIf { it.isNotBlank() }?.let { put("matchKeyDigest", it) } }; return call("/api/vault/dedup/ignores", method = "POST", body = body) }
    suspend fun unignoreVaultDuplicatePair(itemIdA: String, itemIdB: String): VaultDedupUnignoreResp = call("/api/vault/dedup/ignores", method = "DELETE", body = mapOf("itemIdA" to itemIdA, "itemIdB" to itemIdB))
    suspend fun checkVaultDuplicate(input: VaultUpsertInput, revealDiff: Boolean = false): VaultPreWriteCheckResult { val body = input.toBodyMap().toMutableMap(); if (revealDiff) body["revealDiff"] = true; return call("/api/vault/items/check-duplicate", method = "POST", body = body) }
    suspend fun listVaultConflicts(reveal: Boolean = false): VaultConflictsListResp = call(if (reveal) "/api/vault/conflicts?reveal=1" else "/api/vault/conflicts")
    suspend fun getVaultConflict(id: String, reveal: Boolean = false): VaultSyncConflict = call<VaultGetConflictResp>("/api/vault/conflicts/${encodeURIComponent(id)}${if (reveal) "?reveal=1" else ""}").conflict
    suspend fun resolveVaultConflict(id: String, req: VaultResolveConflictRequest): VaultResolveConflictResp = call("/api/vault/conflicts/${encodeURIComponent(id)}/resolve", method = "POST", body = req.toBodyMap(), longTimeout = true)
    suspend fun createBot(req: CreateBotRequest): BotStatus = call("/api/bots", method = "POST", body = req.toBodyMap()); suspend fun updateBot(botId: String, update: BotUpdate): BotStatus = call("/api/bots/${encodeURIComponent(botId)}", method = "PATCH", body = update.toBodyMap()); suspend fun getClusterManifest(): ClusterManifest = call("/api/cluster/manifest"); suspend fun previewClusterJoin(req: ClusterJoinPreviewRequest): ClusterJoinPreviewResponse = call("/api/cluster/join/preview", method = "POST", body = req.toBodyMap(), longTimeout = true); suspend fun joinCluster(req: ClusterJoinRequest): ClusterJoinResponse = call("/api/cluster/join", method = "POST", body = req.toBodyMap(), longTimeout = true); suspend fun getMeshStatus(): MeshStatus = call("/api/mesh/status"); suspend fun leaveMeshNetwork(): MeshLeaveResponse = call("/api/mesh/leave", method = "POST", body = emptyMap())
    suspend fun updateLocalNodePriority(priorityTier: String, priorityWeight: Int? = null): SettingsData { val nodeBody = buildMap<String, Any?> { put("priorityTier", priorityTier.trim()); priorityWeight?.let { put("priorityWeight", it) } }; return call("/api/settings", method = "PUT", body = mapOf("node" to nodeBody)) }
    suspend fun fetchBotPreflight(botId: String): RuntimePreflightResult = call("/api/bots/${encodeURIComponent(botId)}/preflight")
    suspend fun runBotBootstrap(botId: String, setupCommand: String? = null, force: Boolean = true): RuntimeBootstrapResult = call("/api/bots/${encodeURIComponent(botId)}/bootstrap", method = "POST", body = buildMap<String, Any?> { put("force", force); setupCommand?.trim()?.takeIf { it.isNotEmpty() }?.let { put("setupCommand", it) } }, longTimeout = true)
    suspend fun patchNodePriority(nodeId: String, priorityTier: String, priorityWeight: Int? = null): NodeInfo { val body = buildMap<String, Any?> { put("priorityTier", priorityTier.trim()); priorityWeight?.let { put("priorityWeight", it) } }; return call("/api/nodes/${encodeURIComponent(nodeId)}", method = "PATCH", body = body) }
    suspend fun updateDesktopSharing(allowPeerView: Boolean? = null, allowPeerControl: Boolean? = null): SettingsData { val desktopBody = buildMap<String, Any?> { allowPeerView?.let { put("allowPeerView", it) }; allowPeerControl?.let { put("allowPeerControl", it) } }; return call("/api/settings", method = "PUT", body = mapOf("desktop" to desktopBody)) }
    suspend fun listPairedMeshDevices(): List<PairedMeshDevice> = call<PairedMeshDevicesResp>("/api/mesh/devices").devices
    suspend fun revokePairedMeshDevice(deviceId: String, ownerAuthHeaders: Map<String, String> = emptyMap()) {
        rawText("/api/mesh/devices/${encodeURIComponent(deviceId)}", method = "DELETE", headers = ownerAuthHeaders)
    }
    suspend fun removeClusterHost(hostId: String, confirmLocalAuth: Boolean = true, ownerAuthHeaders: Map<String, String> = emptyMap()) {
        try {
            rawText("/api/cluster/hosts/${encodeURIComponent(hostId)}", method = "DELETE", headers = ownerAuthHeaders)
        } catch (err: HubException) {
            if (err.status == 404 || err.status == 405) {
                rawText(
                    "/api/cluster/hosts/remove",
                    method = "POST",
                    body = mapOf("hostId" to hostId, "confirmLocalAuth" to confirmLocalAuth),
                    headers = ownerAuthHeaders,
                )
            } else {
                throw err
            }
        }
    }
    suspend fun reorderMeshDevices(deviceOrder: List<String>, onDemandDevices: List<String>? = null): MeshDeviceScheduleResp { val body = buildMap<String, Any?> { put("deviceOrder", deviceOrder); onDemandDevices?.let { put("onDemandDevices", it) } }; return call("/api/mesh/devices/order", method = "POST", body = body) }
    suspend fun setPeerScheduleMode(peerId: String, scheduleMode: String): MeshDeviceScheduleResp = call("/api/mesh/devices/${encodeURIComponent(peerId)}/schedule", method = "POST", body = mapOf("scheduleMode" to scheduleMode))
    suspend fun fetchNodeWorkspaces(peerId: String? = null): NodeWorkspacesResponse =
        call(buildNodeWorkspacesPath(peerId = peerId))
    suspend fun addNodeWorkspace(path: String, name: String? = null, peerId: String? = null): AddNodeWorkspaceResponse {
        val body = buildMap<String, Any?> {
            put("path", path.trim())
            name?.trim()?.takeIf { it.isNotEmpty() }?.let { put("name", it) }
        }
        return call(buildNodeWorkspacesPath(peerId = peerId), method = "POST", body = body)
    }
    suspend fun removeNodeWorkspace(id: String, peerId: String? = null): RemoveNodeWorkspaceResponse =
        call(buildNodeWorkspacesPath(id = id, peerId = peerId), method = "DELETE")
    suspend fun updateNodeWorkspacePolicy(restrictWorkspaces: Boolean, peerId: String? = null): NodeWorkspacesResponse =
        call(
            buildNodeWorkspacePolicyPath(peerId = peerId),
            method = "PUT",
            body = buildNodeWorkspacePolicyBody(restrictWorkspaces),
        )
    suspend fun updatePeerGates(peer: MeshPeerItem, patch: PeerGatesPatch) {
        val body = patch.toBodyMap(forThinNode = peer.sourceKind == "node")
        rawText(buildPeerGatesPath(peer), method = "PATCH", body = body)
    }
    suspend fun listTerminalTargets(): List<TerminalTarget> { val resp: TerminalTargetsResponse = call("/api/terminals/targets"); return resp.targets.orEmpty() }
    suspend fun listTerminals(botId: String): List<TerminalSession> { val resp: TerminalListResponse = call("/api/bots/${encodeURIComponent(botId)}/terminals"); return resp.terminals.orEmpty() }
    suspend fun createTerminal(botId: String, taskId: String? = null, command: String? = null, target: String? = null): TerminalSession { val body = buildMap<String, Any?> { if (!taskId.isNullOrBlank()) put("taskId", taskId); if (!command.isNullOrBlank()) put("command", command); if (!target.isNullOrBlank()) put("target", target) }; val resp: TerminalSessionEnvelope = call("/api/bots/${encodeURIComponent(botId)}/terminals", method = "POST", body = body); return resp.terminal }
    suspend fun runTerminalCommand(botId: String, command: String, taskId: String? = null, target: String? = null): TerminalSession { val body = buildMap<String, Any?> { put("command", command); if (!taskId.isNullOrBlank()) put("taskId", taskId); if (!target.isNullOrBlank()) put("target", target) }; val resp: TerminalSessionEnvelope = call("/api/bots/${encodeURIComponent(botId)}/terminals/run", method = "POST", body = body); return resp.terminal }
    suspend fun handbackTerminal(termId: String, selection: String = ""): HandbackTerminalResponse { val body = buildMap<String, Any?> { if (selection.isNotBlank()) put("selection", selection) }; return call("/api/terminals/${encodeURIComponent(termId)}/handback", method = "POST", body = body) }
    suspend fun deleteTerminal(termId: String) { rawText("/api/terminals/${encodeURIComponent(termId)}", method = "DELETE") }
    fun terminalWsUrl(termId: String): String {
        val cleanBase = base.trimEnd('/')
        val wsBase = when {
            cleanBase.startsWith("https://", ignoreCase = true) -> "wss://" + cleanBase.substring(8)
            cleanBase.startsWith("http://", ignoreCase = true) -> "ws://" + cleanBase.substring(7)
            else -> cleanBase
        }
        return "$wsBase/api/terminals/${encodeURIComponent(termId)}/ws?proto=${CLIENT_PROTOCOL}"
    }
    suspend fun fetchIntranetServices(force: Boolean = false, peerId: String? = null): IntranetServicesResponse { val base = if (force) "/api/intranet/services?force=1" else "/api/intranet/services"; return call(appendPeerIdParam(base, peerId)) }
    suspend fun createIntranetSession(target: String, port: Int, path: String = "/", url: String? = null): IntranetCreateSessionResponse { val body = buildMap<String, Any?> { put("target", target.trim().ifEmpty { "local" }); put("port", port); if (path.isNotBlank()) put("path", path); if (!url.isNullOrBlank()) put("url", url) }; return call("/api/intranet/sessions", method = "POST", body = body) }
    suspend fun setIntranetPortHidden(port: Int, hidden: Boolean, peerId: String? = null): IntranetHiddenPortsResponse = call(appendPeerIdParam("/api/intranet/hidden-ports", peerId), method = "POST", body = mapOf("port" to port, "hidden" to hidden))
    suspend fun listIntranetForwards(peerId: String? = null): List<IntranetForwardView> = call<IntranetForwardsResponse>(appendPeerIdParam("/api/intranet/forwards", peerId)).forwards.orEmpty()
    suspend fun upsertIntranetForward(id: String? = null, name: String? = null, target: String, remotePort: Int, localPort: Int, enabled: Boolean = true, peerId: String? = null): IntranetForwardMutationResponse { val body = buildMap<String, Any?> { put("target", target); put("remotePort", remotePort); put("localPort", localPort); put("enabled", enabled); if (!id.isNullOrBlank()) put("id", id); if (name != null) put("name", name) }; return call(appendPeerIdParam("/api/intranet/forwards", peerId), method = "POST", body = body) }
    suspend fun deleteIntranetForward(id: String, peerId: String? = null): List<IntranetForwardView> = call<IntranetDeleteForwardResponse>(appendPeerIdParam("/api/intranet/forwards/${encodeURIComponent(id)}", peerId), method = "DELETE").forwards.orEmpty()
    suspend fun updateIntranetAllowPeerAccess(allowPeerAccess: Boolean): SettingsData = call("/api/settings", method = "PUT", body = mapOf("intranet" to mapOf("allowPeerAccess" to allowPeerAccess)))
    fun intranetConnectWsRequest(target: String, port: Int): Request { val cleanTarget = target.trim().ifEmpty { "local" }; val resolved = resolveRequestTarget("/api/intranet/connect?target=${encodeURIComponent(cleanTarget)}&port=$port", requireSameOrigin = true); val builder = attachClientHeaders(Request.Builder().url(resolved.url)); if (token.isNotEmpty() && resolved.attachAuth) { builder.header("Authorization", "Bearer $token") }; return builder.get().build() }
    suspend fun listWakeups(targetKind: String? = null, targetId: String? = null, status: String? = "pending"): List<DeferredWakeup> {
        val params = mutableListOf<String>()
        if (!targetKind.isNullOrBlank()) params.add("targetKind=${encodeURIComponent(targetKind)}")
        if (!targetId.isNullOrBlank()) params.add("targetId=${encodeURIComponent(targetId)}")
        if (!status.isNullOrBlank()) params.add("status=${encodeURIComponent(status)}")
        val qs = if (params.isEmpty()) "" else "?" + params.joinToString("&")
        return call<WakeupsListResp>("/api/wakeups$qs").wakeups
    }
    suspend fun createWakeup(body: Map<String, Any?>): DeferredWakeup =
        call<WakeupEnvelopeResp>("/api/wakeups", method = "POST", body = body).wakeup
    suspend fun fireWakeupNow(id: String): DeferredWakeup =
        call<WakeupEnvelopeResp>("/api/wakeups/${encodeURIComponent(id)}/fire", method = "POST", body = emptyMap()).wakeup
    suspend fun cancelWakeup(id: String): WakeupDeleteResp =
        call<WakeupDeleteResp>("/api/wakeups/${encodeURIComponent(id)}", method = "DELETE")
}
private class TaskChunkAcc(
    val fields: LinkedHashMap<String, JsonElement>,
    val chunk: StringBuilder,
) {
    fun append(obj: JsonObject) {
        val curChunk = obj.strField("chunk")
        if (curChunk.isNotEmpty()) {
            chunk.append(curChunk)
            if (chunk.length > MAX_LIVE_TEXT_CHARS) {
                chunk.delete(0, chunk.length - MAX_LIVE_TEXT_CHARS)
            }
        }
        for ((k, v) in obj) {
            if (k != "chunk") fields[k] = v
        }
    }
    fun build(): JsonObject {
        fields["chunk"] = JsonPrimitive(chunk.toString())
        return JsonObject(fields)
    }
}

private class TurnChunkAcc(
    val turnId: String,
    val segSeq: Long,
    val fields: LinkedHashMap<String, JsonElement>,
    val chunk: StringBuilder,
    var sessionId: String,
    var interimKind: String,
    val interimText: StringBuilder,
    var interimOrder: Long,
    var segments: ArrayList<JsonElement>?,
    var textOffset: Int?,
    var textEndOffset: Int?,
    var interimOffset: Int?,
    var interimEndOffset: Int?,
) {
    fun canCoalesce(obj: JsonObject): Boolean {
        val curChunk = obj.strField("chunk")
        val curInterim = obj.strField("interimText")
        val curTextOff = obj.optNonNegIntField("textOffset")
        val curInterimOff = obj.optNonNegIntField("interimOffset")
        if (curChunk.isNotEmpty()) {
            if ((textOffset == null) != (curTextOff == null)) return false
            val curTextEnd = textEndOffset
            if (curTextOff != null && curTextEnd != null && curTextOff > curTextEnd) return false
        }
        if (curInterim.isEmpty() && curChunk.isNotEmpty() && (interimKind.isEmpty() || interimKind == "prose")) {
            if ((interimOffset == null) != (curInterimOff == null)) return false
            val curIntEnd = interimEndOffset
            if (curInterimOff != null && curIntEnd != null && curInterimOff > curIntEnd) return false
            val curTextEnd = textEndOffset
            if (curTextOff != null && curTextEnd != null && curInterimOff != null && curIntEnd != null) {
                val textOverlap = (curTextEnd - curTextOff).coerceIn(0, curChunk.length)
                val interimOverlap = (curIntEnd - curInterimOff).coerceIn(0, curChunk.length)
                if (textOverlap != interimOverlap) return false
            }
        }
        return true
    }

    fun append(obj: JsonObject) {
        val curChunk = obj.strField("chunk")
        val curTextOff = obj.optNonNegIntField("textOffset")
        val curInterimOff = obj.optNonNegIntField("interimOffset")
        if (curChunk.isNotEmpty()) {
            val tOff = textOffset
            val tEnd = textEndOffset
            if (tOff != null && tEnd != null && curTextOff != null) {
                val incomingEnd = curTextOff + curChunk.length
                if (incomingEnd > tEnd) {
                    val overlap = (tEnd - curTextOff).coerceIn(0, curChunk.length)
                    chunk.append(curChunk, overlap, curChunk.length)
                    textEndOffset = incomingEnd
                    if (chunk.length > MAX_LIVE_TEXT_CHARS) {
                        val drop = chunk.length - MAX_LIVE_TEXT_CHARS
                        chunk.delete(0, drop)
                        textOffset = tOff + drop
                    }
                }
            } else {
                chunk.append(curChunk)
                if (chunk.length > MAX_LIVE_TEXT_CHARS) {
                    chunk.delete(0, chunk.length - MAX_LIVE_TEXT_CHARS)
                }
            }
        }
        val curKind = obj.strField("interimKind")
        if (curKind.isNotEmpty()) interimKind = curKind
        val curInterim = obj.strField("interimText")
        when {
            curInterim.isNotEmpty() -> {
                interimText.setLength(0)
                interimText.append(curInterim)
                interimOffset = curInterimOff
                interimEndOffset = curInterimOff?.let { maxOf(it, curInterim.length) }
            }
            interimText.isNotEmpty() && interimKind == "prose" && curChunk.isNotEmpty() -> {
                val iOff = interimOffset
                val iEnd = interimEndOffset
                if (iOff != null && iEnd != null && curInterimOff != null) {
                    val incomingEnd = curInterimOff + curChunk.length
                    if (incomingEnd > iEnd) {
                        val overlap = (iEnd - curInterimOff).coerceIn(0, curChunk.length)
                        interimText.append(curChunk, overlap, curChunk.length)
                        interimEndOffset = incomingEnd
                        if (interimText.length > MAX_LIVE_TEXT_CHARS) {
                            val drop = interimText.length - MAX_LIVE_TEXT_CHARS
                            interimText.delete(0, drop)
                            interimOffset = iOff + drop
                        }
                    }
                } else {
                    interimText.append(curChunk)
                    if (interimText.length > MAX_LIVE_TEXT_CHARS) {
                        interimText.delete(0, interimText.length - MAX_LIVE_TEXT_CHARS)
                    }
                }
            }
            curChunk.isNotEmpty() && (interimKind.isEmpty() || interimKind == "prose") -> {
                val iEnd = interimEndOffset
                if (interimOffset != null && iEnd != null && curInterimOff != null) {
                    val incomingEnd = curInterimOff + curChunk.length
                    if (incomingEnd > iEnd) interimEndOffset = incomingEnd
                }
            }
        }
        val curSessionId = obj.strField("sessionId")
        if (curSessionId.isNotEmpty()) sessionId = curSessionId
        val curOrder = obj.numField("interimOrder", 0L)
        if (curOrder > interimOrder) interimOrder = curOrder
        for ((k, v) in obj) {
            if (k == "sessionId" || k == "interimKind" || k == "interimText" || k == "interimOrder" || k == "chunk" || k == "segments" || k == "textOffset" || k == "interimOffset") continue
            fields[k] = v
        }
        val curSegs = obj["segments"] as? JsonArray
        if (curSegs != null) {
            val acc = segments
            if (acc == null) {
                segments = ArrayList(curSegs)
            } else {
                acc.addAll(curSegs)
            }
        }
    }
    fun build(): JsonObject {
        if (sessionId.isNotEmpty()) fields["sessionId"] = JsonPrimitive(sessionId)
        if (chunk.isNotEmpty()) fields["chunk"] = JsonPrimitive(chunk.toString())
        if (interimKind.isNotEmpty()) fields["interimKind"] = JsonPrimitive(interimKind)
        if (interimText.isNotEmpty()) fields["interimText"] = JsonPrimitive(interimText.toString())
        if (interimOrder > 0L) fields["interimOrder"] = JsonPrimitive(interimOrder)
        textOffset?.let { fields["textOffset"] = JsonPrimitive(it) } ?: fields.remove("textOffset")
        interimOffset?.let { fields["interimOffset"] = JsonPrimitive(it) } ?: fields.remove("interimOffset")
        segments?.let { fields["segments"] = JsonArray(it) }
        return JsonObject(fields)
    }
}

internal fun coalesceChunkBatch(batch: List<Pair<String, JsonObject>>): List<Pair<String, JsonObject>> {
    if (batch.size <= 1) return batch
    val out = ArrayList<Pair<String, JsonObject>>(batch.size)
    val lastTurnIdxByBot = HashMap<String, Int>()
    val lastTaskIdxById = HashMap<String, Int>()
    var taskAccs: HashMap<Int, TaskChunkAcc>? = null
    var turnAccs: HashMap<Int, TurnChunkAcc>? = null

    for ((ev, obj) in batch) {
        if (ev == "task_chunk") {
            val taskId = obj.strField("taskId")
            val prevIdx = if (taskId.isNotEmpty()) lastTaskIdxById[taskId] else null
            if (prevIdx != null) {
                val accMap = taskAccs ?: HashMap<Int, TaskChunkAcc>().also { taskAccs = it }
                val acc = accMap[prevIdx] ?: run {
                    val prevObj = out[prevIdx].second
                    val fields = LinkedHashMap<String, JsonElement>(prevObj.size + obj.size)
                    fields.putAll(prevObj)
                    val initialChunk = prevObj.strField("chunk")
                    val sb = StringBuilder(initialChunk.length + 64).append(initialChunk)
                    TaskChunkAcc(fields, sb).also { accMap[prevIdx] = it }
                }
                acc.append(obj)
            } else {
                if (taskId.isNotEmpty()) lastTaskIdxById[taskId] = out.size
                out.add(ev to obj)
            }
        } else if (ev == "turn_chunk") {
            val botId = obj.strField("botId")
            val turnId = obj.strField("turnId")
            val segSeq = obj.numField("segmentSeq", 0L)
            val prevIdx = if (botId.isNotEmpty() && turnId.isNotEmpty()) lastTurnIdxByBot[botId] else null
            val existingAcc = if (prevIdx != null) turnAccs?.get(prevIdx) else null
            if (existingAcc != null && existingAcc.turnId == turnId && existingAcc.segSeq == segSeq && existingAcc.canCoalesce(obj)) {
                existingAcc.append(obj)
            } else if (prevIdx != null && existingAcc == null) {
                val prevObj = out[prevIdx].second
                if (prevObj.strField("turnId") == turnId && prevObj.numField("segmentSeq", 0L) == segSeq) {
                    val prevChunk = prevObj.strField("chunk")
                    val prevInterim = prevObj.strField("interimText")
                    val prevTextOff = prevObj.optNonNegIntField("textOffset")
                    val prevInterimOff = prevObj.optNonNegIntField("interimOffset")
                    val prevSegs = prevObj["segments"] as? JsonArray
                    val fields = LinkedHashMap<String, JsonElement>(prevObj.size + obj.size)
                    fields.putAll(prevObj)
                    val acc = TurnChunkAcc(
                        turnId = turnId,
                        segSeq = segSeq,
                        fields = fields,
                        chunk = StringBuilder(prevChunk.length + 64).append(prevChunk),
                        sessionId = prevObj.strField("sessionId"),
                        interimKind = prevObj.strField("interimKind"),
                        interimText = StringBuilder(prevInterim.length + 64).append(prevInterim),
                        interimOrder = prevObj.numField("interimOrder", 0L),
                        segments = prevSegs?.let { ArrayList(it) },
                        textOffset = prevTextOff,
                        textEndOffset = prevTextOff?.let { it + prevChunk.length },
                        interimOffset = prevInterimOff,
                        interimEndOffset = prevInterimOff?.let {
                            if (prevInterim.isNotEmpty()) maxOf(it, prevInterim.length) else it + prevChunk.length
                        },
                    )
                    if (acc.canCoalesce(obj)) {
                        val accMap = turnAccs ?: HashMap<Int, TurnChunkAcc>().also { turnAccs = it }
                        acc.append(obj)
                        accMap[prevIdx] = acc
                    } else {
                        if (botId.isNotEmpty() && turnId.isNotEmpty()) lastTurnIdxByBot[botId] = out.size
                        out.add(ev to obj)
                    }
                } else {
                    if (botId.isNotEmpty() && turnId.isNotEmpty()) lastTurnIdxByBot[botId] = out.size
                    out.add(ev to obj)
                }
            } else {
                if (botId.isNotEmpty() && turnId.isNotEmpty()) lastTurnIdxByBot[botId] = out.size
                out.add(ev to obj)
            }
        } else {
            out.add(ev to obj)
        }
    }
    taskAccs?.forEach { (idx, acc) -> out[idx] = out[idx].first to acc.build() }
    turnAccs?.forEach { (idx, acc) -> out[idx] = out[idx].first to acc.build() }
    return out
}

internal fun coalesceSseEventBatch(batch: List<Pair<String, JsonObject>>): List<Pair<String, JsonObject>> {
    if (batch.size <= 1) return batch
    val out = ArrayList<Pair<String, JsonObject>>(batch.size)
    var chunkRunStart = -1
    var lastBotStatusIdxById: HashMap<String, Int>? = null
    fun flushChunkRun(endExclusive: Int) {
        if (chunkRunStart < 0) return
        val len = endExclusive - chunkRunStart
        if (len == 1) {
            out.add(batch[chunkRunStart])
        } else {
            out.addAll(coalesceChunkBatch(batch.subList(chunkRunStart, endExclusive)))
        }
        chunkRunStart = -1
    }
    for (i in batch.indices) {
        val pair = batch[i]
        val ev = pair.first
        if (ev == "turn_chunk" || ev == "task_chunk") {
            if (chunkRunStart < 0) chunkRunStart = i
            lastBotStatusIdxById?.clear()
            continue
        }
        flushChunkRun(i)
        if (ev == "bot_status") {
            val obj = pair.second
            val id = obj.strField("id")
            if (id.isNotEmpty()) {
                val map = lastBotStatusIdxById ?: HashMap<String, Int>(4).also { lastBotStatusIdxById = it }
                val prevIdx = map[id]
                if (prevIdx != null) {
                    val prevObj = out[prevIdx].second
                    if (prevObj["busy"] == obj["busy"] && prevObj["compacting"] == obj["compacting"]) {
                        out[prevIdx] = pair
                        continue
                    }
                }
                map[id] = out.size
            }
            out.add(pair)
        } else {
            val botId = pair.second.strField("botId").ifEmpty { pair.second.strField("id") }
            if (botId.isNotEmpty()) lastBotStatusIdxById?.remove(botId) else lastBotStatusIdxById?.clear()
            out.add(pair)
        }
    }
    flushChunkRun(batch.size)
    return out
}
private data class QueuedSseFrame(
    val event: String,
    val payload: JsonObject,
    val epoch: String,
    val seq: Long,
)

class EventStream {
    private val lock = Any(); private var job: Job? = null; private var activeCall: Call? = null; private var storedBase: String = ""; private var storedCursor = SseCursorTracker(); @Volatile private var streamGen: Long = 0L
    private fun cursorForBase(base: String): SseCursorTracker = synchronized(lock) { if (storedBase != base) { storedBase = base; storedCursor = SseCursorTracker() }; storedCursor }
    fun seedBootstrapCursor(base: String, eventCursor: String?, eventSeq: Long?) {
        if (eventCursor.isNullOrBlank() && (eventSeq == null || eventSeq <= 0L)) return
        synchronized(lock) {
            if (storedBase != base) {
                storedBase = base
                storedCursor = SseCursorTracker()
            }
            storedCursor.seedFromBootstrap(eventCursor, eventSeq)
        }
    }
    @OptIn(ExperimentalCoroutinesApi::class) fun start(scope: CoroutineScope, base: String, token: String, clientId: String = "", onStatus: (Boolean) -> Unit, onUnauthorized: (HubException?) -> Unit, onResyncNeeded: () -> Unit = {}, onConsecutiveFailure: (Int, Boolean) -> Unit = { _, _ -> }, onEvent: (String, JsonObject) -> Unit) {
        stop(); if (base.isBlank()) return; val myGen = synchronized(lock) { ++streamGen }; val cursor = cursorForBase(base)
        val newJob = scope.launch(Dispatchers.IO) {
            val eventQueue = Channel<QueuedSseFrame>(capacity = 512)
            val dispatchJob = launch(Dispatchers.Default) {
                val pendingChunks = ArrayList<QueuedSseFrame>(24); var flushDeadlineNs = 0L
                suspend fun dispatchFrames(frames: List<QueuedSseFrame>, isChunkOnly: Boolean) {
                    if (frames.isEmpty()) return
                    val fresh = ArrayList<QueuedSseFrame>(frames.size)
                    for (i in frames.indices) {
                        val f = frames[i]
                        if (f.event == "resync_required" || !cursor.isStaleBelowBootstrap(f.epoch, f.seq)) {
                            fresh.add(f)
                        }
                    }
                    if (fresh.isEmpty() || streamGen != myGen) return
                    var allSequenced = true
                    var sharedEpoch: String? = null
                    var maxSeq = 0L
                    for (i in fresh.indices) {
                        val f = fresh[i]
                        if (f.event == "resync_required" || f.seq <= 0L) {
                            allSequenced = false
                            break
                        }
                        if (sharedEpoch == null) {
                            sharedEpoch = f.epoch
                        } else if (sharedEpoch != f.epoch) {
                            allSequenced = false
                            break
                        }
                        if (f.seq > maxSeq) maxSeq = f.seq
                    }
                    val pairs = ArrayList<Pair<String, JsonObject>>(fresh.size)
                    for (i in fresh.indices) {
                        val f = fresh[i]
                        pairs.add(f.event to f.payload)
                    }
                    val coalesced = if (isChunkOnly) coalesceChunkBatch(pairs) else coalesceSseEventBatch(pairs)
                    if (streamGen != myGen || coalesced.isEmpty()) return
                    withContext(Dispatchers.Main) {
                        if (streamGen != myGen) return@withContext
                        if (allSequenced && maxSeq > 0L && cursor.isStaleBelowBootstrap(sharedEpoch.orEmpty(), maxSeq)) {
                            return@withContext
                        }
                        Snapshot.withMutableSnapshot {
                            for ((ev, obj) in coalesced) {
                                onEvent(ev, obj)
                            }
                        }
                    }
                }
                suspend fun flushPendingChunks() {
                    if (pendingChunks.isEmpty()) return
                    val batch = ArrayList(pendingChunks)
                    pendingChunks.clear()
                    flushDeadlineNs = 0L
                    dispatchFrames(batch, isChunkOnly = true)
                }
                while (isActive && streamGen == myGen) {
                    val next = if (pendingChunks.isEmpty()) {
                        eventQueue.receiveCatching().getOrNull() ?: break
                    } else {
                        val remainingMs = ((flushDeadlineNs - System.nanoTime()) / 1_000_000L).coerceAtLeast(1L)
                        var timedOut = false
                        val received = select<ChannelResult<QueuedSseFrame>?> {
                            eventQueue.onReceiveCatching { it }
                            onTimeout(remainingMs) { timedOut = true; null }
                        }
                        if (timedOut) {
                            flushPendingChunks()
                            continue
                        }
                        received?.getOrNull() ?: break
                    }
                    if (streamGen != myGen) break
                    if (next.event == "turn_chunk" || next.event == "task_chunk") {
                        if (pendingChunks.isEmpty()) {
                            flushDeadlineNs = System.nanoTime() + 50_000_000L
                        }
                        pendingChunks.add(next)
                        if (pendingChunks.size >= 24) {
                            flushPendingChunks()
                        }
                    } else {
                        val burst = ArrayList<QueuedSseFrame>(pendingChunks.size + 8)
                        if (pendingChunks.isNotEmpty()) {
                            burst.addAll(pendingChunks)
                            pendingChunks.clear()
                            flushDeadlineNs = 0L
                        }
                        burst.add(next)
                        while (burst.size < 64) {
                            val more = eventQueue.tryReceive().getOrNull() ?: break
                            burst.add(more)
                        }
                        dispatchFrames(burst, isChunkOnly = false)
                    }
                }
                flushPendingChunks()
            }
            try {
                var delayMs = EventStreamReconnectPolicy.INITIAL_DELAY_MS
                var openedCount = 0
                var consecutiveFailures = 0
                while (isActive && streamGen == myGen) {
                    var call: Call? = null
                    var sawReady = false
                    var idleTimedOut = false
                    try {
                        val lastEventId = cursor.lastEventId; val eventPath = buildEventsStreamPath(lastEventId, clientId); val reqBuilder = ApiClient.attachClientHeaders(Request.Builder() .url("$base$eventPath") .header("Accept", "text/event-stream")); if (lastEventId.isNotEmpty()) { reqBuilder.header("Last-Event-ID", lastEventId) }; if (token.isNotEmpty()) { reqBuilder.header("Authorization", "Bearer $token") }; val created = SharedHttp.sseClient.newCall(reqBuilder.build())
                        val registered = synchronized(lock) { if (streamGen == myGen && isActive) { activeCall = created; true } else { false } }
                        if (!registered) { created.cancel(); break }
                        call = created
                        created.execute().use { resp -> val code = resp.code
                            if (code == 401) { val errBytes = runCatching { resp.body?.bytes() ?: ByteArray(0) }.getOrDefault(ByteArray(0)); val err = buildHubExceptionFromResponse(401, errBytes, resp, defaultUnauthorizedMessage = L.t("invalidTokenErr")); if (streamGen == myGen) { withContext(Dispatchers.Main) { onStatus(false); onUnauthorized(err) } }; return@launch }
                            if (code != 200) { throw HubException("HTTP $code", status = code) }; val source = resp.body?.source() ?: throw IOException("empty sse stream")
                            readSseLoop(
                                source = source,
                                cursor = cursor,
                                isStillActive = { isActive && streamGen == myGen },
                                onReady = { sawReady = true; consecutiveFailures = 0; delayMs = EventStreamReconnectPolicy.INITIAL_DELAY_MS; openedCount += 1; if (streamGen == myGen) { withContext(Dispatchers.Main) { onStatus(true); if (openedCount > 1 && lastEventId.isEmpty()) { onResyncNeeded() } } } },
                                onResyncNeeded = { if (streamGen == myGen) { withContext(Dispatchers.Main) { onResyncNeeded() } } },
                                onEvent = { ev, obj, epoch, seq -> if (streamGen == myGen) { eventQueue.send(QueuedSseFrame(ev, obj, epoch, seq)) } },
                            )
                        }
                    } catch (ce: CancellationException) { throw ce } catch (ste: java.net.SocketTimeoutException) { idleTimedOut = true } catch (_: Throwable) {} finally { if (call != null) { synchronized(lock) { if (activeCall === call) { activeCall = null } } } }
                    if (!isActive || streamGen != myGen) break
                    consecutiveFailures = if (sawReady) 1 else consecutiveFailures + 1
                    val failureCount = consecutiveFailures
                    val timedOut = idleTimedOut
                    withContext(Dispatchers.Main) {
                        onStatus(false)
                        onConsecutiveFailure(failureCount, timedOut)
                    }
                    delay(delayMs); delayMs = EventStreamReconnectPolicy.nextDelayMs(delayMs)
                }
            } finally { eventQueue.close(); dispatchJob.cancel() }
        }
        val keep = synchronized(lock) { if (streamGen == myGen) { job = newJob; true } else { false } }
        if (!keep) { newJob.cancel() }
    }
    private suspend fun readSseLoop(source: BufferedSource, cursor: SseCursorTracker, isStillActive: () -> Boolean, onReady: suspend () -> Unit, onResyncNeeded: suspend () -> Unit, onEvent: suspend (String, JsonObject, String, Long) -> Unit) {
        var event = "message"; var eventId = ""
        var singleData: String? = null
        val dataBuilder = StringBuilder(256)
        var hasMultiData = false
        while (isStillActive()) {
            val rawLine = source.readUtf8Line() ?: break
            val line = if (rawLine.endsWith('\r')) rawLine.substring(0, rawLine.length - 1) else rawLine
            when {
                line.isEmpty() -> {
                    if (event == "ready") {
                        onReady()
                    } else if (hasMultiData || singleData != null) {
                        val rawJson = if (hasMultiData) dataBuilder.toString() else singleData!!
                        val obj = runCatching { HubJson.parseToJsonElement(rawJson).jsonObject }.getOrNull()
                        if (obj != null) {
                            val payload = (obj["payload"] as? JsonObject) ?: obj
                            val payloadSeq = (obj["seq"] as? JsonPrimitive)?.longOrNull ?: obj["seq"]?.asDisplayString()?.toLongOrNull()
                            val payloadEpoch = if (event == "resync_required") payload["epoch"]?.asDisplayString() else null
                            val payloadLatestSeq = if (event == "resync_required") ((payload["latestSeq"] as? JsonPrimitive)?.longOrNull ?: payload["latestSeq"]?.asDisplayString()?.toLongOrNull()) else null
                            val action = cursor.observeEvent(event = event, eventId = eventId, payloadSeq = payloadSeq, payloadEpoch = payloadEpoch, payloadLatestSeq = payloadLatestSeq)
                            if (action != SseObserveAction.DROP_STALE) {
                                val resolved = SseCursorTracker.resolveEventCursor(eventId, payloadSeq)
                                onEvent(event, payload, resolved?.first.orEmpty(), resolved?.second ?: 0L)
                                if (action == SseObserveAction.DELIVER_AND_RESYNC) { onResyncNeeded() }
                            }
                        }
                    }
                    event = "message"; eventId = ""; singleData = null; hasMultiData = false; dataBuilder.setLength(0)
                }
                line.startsWith(":") -> Unit
                line.startsWith("id:") -> {
                    var s = 3
                    var e = line.length
                    while (s < e && line[s] <= ' ') s++
                    while (e > s && line[e - 1] <= ' ') e--
                    if (s < e) eventId = line.substring(s, e)
                }
                line.startsWith("event:") -> {
                    var s = 6
                    var e = line.length
                    while (s < e && line[s] <= ' ') s++
                    while (e > s && line[e - 1] <= ' ') e--
                    event = if (s < e) line.substring(s, e) else ""
                }
                line.startsWith("data:") -> {
                    var s = 5
                    val e = line.length
                    while (s < e && line[s] <= ' ') s++
                    if (!hasMultiData && singleData == null) {
                        singleData = line.substring(s, e)
                    } else {
                        if (!hasMultiData) {
                            dataBuilder.append(singleData)
                            singleData = null
                            hasMultiData = true
                        }
                        dataBuilder.append('\n')
                        dataBuilder.append(line, s, e)
                    }
                }
            }
        }
    }
    fun stop() { val prevJob: Job?; val prevCall: Call?; synchronized(lock) { streamGen += 1; prevJob = job; job = null; prevCall = activeCall; activeCall = null }; prevJob?.cancel(); prevCall?.cancel() }
}
