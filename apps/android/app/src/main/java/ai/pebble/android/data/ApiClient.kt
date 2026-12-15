package ai.pebble.android.data

import ai.pebble.android.BuildConfig
import ai.pebble.android.i18n.L
import androidx.compose.runtime.snapshots.Snapshot
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.Job
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.channels.ChannelResult
import kotlinx.coroutines.delay
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.selects.onTimeout
import kotlinx.coroutines.selects.select
import kotlinx.coroutines.withContext
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.decodeFromJsonElement
import kotlinx.serialization.json.jsonObject
import okhttp3.Call
import okhttp3.HttpUrl
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull
import okhttp3.Interceptor
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.MultipartBody
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.Response
import okio.BufferedSource
import java.io.IOException
import java.net.ConnectException
import java.net.SocketTimeoutException
import java.net.URLDecoder
import java.net.URLEncoder
import java.net.UnknownHostException
import java.net.UnknownServiceException
import java.util.concurrent.TimeUnit
import kotlin.math.min

class HubException(
    override val message: String,
    val unauthorized: Boolean = false,
    val status: Int = 0,
    val isKey: Boolean = false,
    val code: String = "",
    val conflicts: List<String> = emptyList(),
    val files: List<String> = emptyList(),
    val branch: String? = null,
    val ownerClientId: String = "",
    val ownerClientName: String = "",
) : Exception(message) {
    val isUnsupportedCapability: Boolean
        get() = status == 404 || status == 405 || status == 501 || code == "capability_unsupported"
}

internal data class ParsedHubError(
    val message: String? = null,
    val code: String = "",
    val conflicts: List<String> = emptyList(),
    val files: List<String> = emptyList(),
    val branch: String? = null,
    val ownerClientId: String = "",
    val ownerClientName: String = "",
)

internal fun parseHubErrorDetails(bytes: ByteArray): ParsedHubError = runCatching {
    val obj = HubJson.parseToJsonElement(String(bytes, Charsets.UTF_8)).jsonObject
    val msg = obj["error"]?.asDisplayString()?.takeIf { it.isNotBlank() }
    val code = obj["code"]?.asDisplayString()?.trim().orEmpty()
    val conflicts = obj["conflicts"]?.asStringList()?.filter { it.isNotBlank() }.orEmpty()
    val files = obj["files"]?.asStringList()?.filter { it.isNotBlank() }.orEmpty()
    val branch = obj["branch"]?.asDisplayString()?.trim()?.takeIf { it.isNotEmpty() }
    val ownerClientId = obj["ownerClientId"]?.asDisplayString()?.trim().orEmpty()
    val ownerClientName = obj["ownerClientName"]?.asDisplayString()?.trim().orEmpty()
    ParsedHubError(
        message = msg,
        code = code,
        conflicts = conflicts,
        files = files,
        branch = branch,
        ownerClientId = ownerClientId,
        ownerClientName = ownerClientName,
    )
}.getOrDefault(ParsedHubError())

fun errText(error: Throwable, fallback: String): String {
    if (error is HubException) {
        if (error.isKey) return L.t(error.message)
        return error.message.ifEmpty { fallback }
    }
    return when (error) {
        is SocketTimeoutException -> L.t("netTimeout")
        is UnknownHostException, is ConnectException -> L.t("netUnreachable")
        is IOException -> {
            val msg = error.message.orEmpty()
            if (msg.contains("timed out", ignoreCase = true)) L.t("netTimeout") else fallback
        }
        else -> fallback
    }
}

fun encodeURIComponent(s: String): String =
    URLEncoder.encode(s, "UTF-8")
        .replace("+", "%20")
        .replace("%21", "!")
        .replace("%27", "'")
        .replace("%28", "(")
        .replace("%29", ")")
        .replace("%7E", "~")

data class NormalizedAddress(
    val cleanAddress: String,
    val token: String,
    val isTailcat: Boolean,
    val isTailscale: Boolean,
    val isMesh: Boolean = false,
    val isInvite: Boolean = false,
)

fun normalizeAddress(raw: String): NormalizedAddress {
    val trimmed = raw.trim().replace(Regex("[\\r\\n]+"), "")
    val lowerRaw = trimmed.lowercase()
    if (lowerRaw.startsWith("pebble://join") || lowerRaw.startsWith("bothub://join")) {
        return NormalizedAddress(
            cleanAddress = trimmed,
            token = "",
            isTailcat = false,
            isTailscale = false,
            isMesh = false,
            isInvite = true,
        )
    }
    var base = trimmed
    var token = ""
    val hashIdx = trimmed.indexOf('#')
    if (hashIdx >= 0) {
        base = trimmed.substring(0, hashIdx)
        val frag = trimmed.substring(hashIdx + 1)
        for (part in frag.split('&')) {
            val eq = part.indexOf('=')
            val kRaw = if (eq >= 0) part.substring(0, eq) else part
            val vRaw = if (eq >= 0) part.substring(eq + 1) else ""
            val k = runCatching { URLDecoder.decode(kRaw, "UTF-8") }.getOrDefault(kRaw)
            if (k == "token") {
                token = runCatching {
                    URLDecoder.decode(vRaw.replace("+", "%20"), "UTF-8")
                }.getOrDefault(vRaw).trim()
                break
            }
        }
    }
    val s = base.trim()
    val lower = s.lowercase()
    if (lower.startsWith("mesh://")) {
        return NormalizedAddress(cleanAddress = s, token = token, isTailcat = false, isTailscale = false, isMesh = true)
    }
    if (lower.startsWith("tailcat://")) {
        return NormalizedAddress(cleanAddress = s, token = token, isTailcat = true, isTailscale = false)
    }
    if (lower.startsWith("tailscale://")) {
        return NormalizedAddress(cleanAddress = s, token = token, isTailcat = false, isTailscale = true)
    }
    if (s.isEmpty()) {
        return NormalizedAddress(cleanAddress = "", token = token, isTailcat = false, isTailscale = false)
    }
    val hasProto = Regex("^https?://", RegexOption.IGNORE_CASE).containsMatchIn(s)
    var withProto = if (hasProto) s else "http://$s"
    withProto = withProto.trimEnd('/')
    return NormalizedAddress(cleanAddress = withProto, token = token, isTailcat = false, isTailscale = false)
}

fun stripLinkFragment(raw: String): String {
    val trimmed = raw.trim().replace(Regex("[\\r\\n]+"), "")
    val hashIdx = trimmed.indexOf('#')
    return (if (hashIdx >= 0) trimmed.substring(0, hashIdx) else trimmed).trim()
}

fun maskedPairingLink(baseLink: String): String {
    val base = stripLinkFragment(baseLink)
    return if (base.isEmpty()) "" else "$base#token=••••••••"
}

fun buildPairingLink(baseLink: String, token: String): String? {
    val base = stripLinkFragment(baseLink)
    val tok = token.trim()
    if (base.isEmpty() || tok.isEmpty()) return null
    return "$base#token=${encodeURIComponent(tok)}"
}

private fun isValidDnsLabel(label: String): Boolean {
    if (label.isEmpty() || label.length > 63) return false
    if (label.first() == '-' || label.last() == '-') return false
    return label.all { ch -> ch in 'a'..'z' || ch in '0'..'9' || ch == '-' }
}

private fun hasAllowedDomainSuffix(host: String, suffixLabels: List<String>): Boolean {
    val labels = host.split('.')
    if (labels.size <= suffixLabels.size) return false
    val suffixStart = labels.size - suffixLabels.size
    for (i in suffixLabels.indices) {
        if (labels[suffixStart + i] != suffixLabels[i]) return false
    }
    return labels.all(::isValidDnsLabel)
}

private fun parseIpv4Octets(host: String): IntArray? {
    val parts = host.split('.')
    if (parts.size != 4) return null
    val out = IntArray(4)
    for (i in 0..3) {
        val seg = parts[i]
        if (seg.isEmpty() || seg.length > 3) return null
        if (seg.length > 1 && seg[0] == '0') return null
        if (!seg.all { it in '0'..'9' }) return null
        val v = seg.toIntOrNull() ?: return null
        if (v !in 0..255) return null
        out[i] = v
    }
    return out
}

private fun isAllowedCleartextIpv4(b0: Int, b1: Int): Boolean =
    b0 == 127 ||
        b0 == 10 ||
        (b0 == 172 && b1 in 16..31) ||
        (b0 == 192 && b1 == 168) ||
        (b0 == 169 && b1 == 254) ||
        (b0 == 100 && b1 in 64..127)

private fun parseIpv6Bytes(raw: String): ByteArray? {
    if (!raw.contains(':')) return null
    val doubleColonIdx = raw.indexOf("::")
    if (doubleColonIdx >= 0 && raw.indexOf("::", doubleColonIdx + 2) >= 0) return null

    fun parseGroups(segment: String): List<Int>? {
        if (segment.isEmpty()) return emptyList()
        val parts = segment.split(':')
        val groups = ArrayList<Int>(parts.size + 1)
        for (i in parts.indices) {
            val part = parts[i]
            if (part.contains('.')) {
                if (i != parts.lastIndex) return null
                val v4 = parseIpv4Octets(part) ?: return null
                groups.add((v4[0] shl 8) or v4[1])
                groups.add((v4[2] shl 8) or v4[3])
            } else {
                if (part.isEmpty() || part.length > 4) return null
                val value = part.toIntOrNull(16) ?: return null
                if (value !in 0..0xFFFF) return null
                groups.add(value)
            }
        }
        return groups
    }

    val fullGroups: List<Int> = if (doubleColonIdx >= 0) {
        val left = parseGroups(raw.substring(0, doubleColonIdx)) ?: return null
        val right = parseGroups(raw.substring(doubleColonIdx + 2)) ?: return null
        val missing = 8 - (left.size + right.size)
        if (missing <= 0) return null
        ArrayList<Int>(8).apply {
            addAll(left)
            repeat(missing) { add(0) }
            addAll(right)
        }
    } else {
        val all = parseGroups(raw) ?: return null
        if (all.size != 8) return null
        all
    }

    val out = ByteArray(16)
    for (i in 0..7) {
        val g = fullGroups[i]
        out[i * 2] = ((g ushr 8) and 0xFF).toByte()
        out[i * 2 + 1] = (g and 0xFF).toByte()
    }
    return out
}

internal fun isCleartextHostAllowed(rawHost: String): Boolean {
    var host = rawHost.trim().lowercase()
    if (host.isEmpty()) return false
    if (host.startsWith("[") && host.endsWith("]")) {
        host = host.substring(1, host.length - 1)
    }
    if (host.contains(':') && host.contains('%')) {
        host = host.substringBefore('%')
    }
    if (!host.contains(':') && host.endsWith('.') && !host.endsWith("..")) {
        host = host.dropLast(1)
    }
    if (host.isEmpty()) return false

    if (host == "localhost" || hasAllowedDomainSuffix(host, listOf("localhost"))) return true
    if (hasAllowedDomainSuffix(host, listOf("local"))) return true
    if (hasAllowedDomainSuffix(host, listOf("ts", "net"))) return true

    parseIpv4Octets(host)?.let { v4 ->
        return isAllowedCleartextIpv4(v4[0], v4[1])
    }

    if (host.contains(':')) {
        val v6 = parseIpv6Bytes(host) ?: return false
        val b0 = v6[0].toInt() and 0xFF
        val b1 = v6[1].toInt() and 0xFF
        val isLoopback = (0..14).all { v6[it] == 0.toByte() } && v6[15] == 1.toByte()
        if (isLoopback) return true
        if (b0 == 0xFE && (b1 and 0xC0) == 0x80) return true
        if ((b0 and 0xFE) == 0xFC) return true
        val isV4Mapped = (0..9).all { v6[it] == 0.toByte() } &&
            v6[10] == 0xFF.toByte() &&
            v6[11] == 0xFF.toByte()
        if (isV4Mapped) {
            return isAllowedCleartextIpv4(v6[12].toInt() and 0xFF, v6[13].toInt() and 0xFF)
        }
        return false
    }

    return false
}

internal fun isCleartextUrlAllowed(url: HttpUrl): Boolean =
    url.isHttps || isCleartextHostAllowed(url.host)

internal object CleartextHostPolicyInterceptor : Interceptor {
    override fun intercept(chain: Interceptor.Chain): Response {
        val req = chain.request()
        if (!isCleartextUrlAllowed(req.url)) {
            throw UnknownServiceException(
                "CLEARTEXT communication to ${req.url.host} not permitted by network security policy",
            )
        }
        return chain.proceed(req)
    }
}

object SharedHttp {
    private fun baseBuilder(): OkHttpClient.Builder = OkHttpClient.Builder()
        .addInterceptor(CleartextHostPolicyInterceptor)
        .addNetworkInterceptor(CleartextHostPolicyInterceptor)

    val apiClient: OkHttpClient = baseBuilder()
        .connectTimeout(15, TimeUnit.SECONDS)
        .readTimeout(45, TimeUnit.SECONDS)
        .writeTimeout(45, TimeUnit.SECONDS)
        .build()

    val longApiClient: OkHttpClient = apiClient.newBuilder()
        .readTimeout(0, TimeUnit.MILLISECONDS)
        .build()

    val framePollClient: OkHttpClient = apiClient.newBuilder()
        .connectTimeout(10, TimeUnit.SECONDS)
        .readTimeout(10, TimeUnit.SECONDS)
        .writeTimeout(10, TimeUnit.SECONDS)
        .build()

    val sseClient: OkHttpClient = baseBuilder()
        .connectTimeout(15, TimeUnit.SECONDS)
        .readTimeout(45, TimeUnit.SECONDS)
        .writeTimeout(15, TimeUnit.SECONDS)
        .build()

    val wsClient: OkHttpClient = baseBuilder()
        .connectTimeout(15, TimeUnit.SECONDS)
        .readTimeout(0, TimeUnit.MILLISECONDS)
        .pingInterval(15, TimeUnit.SECONDS)
        .build()
}

internal fun sanitizeTempFileName(raw: String?, fallback: String = "file"): String {
    val base = raw.orEmpty()
        .substringAfterLast('/')
        .substringAfterLast('\\')
        .replace('\u0000', '_')
        .trim()
    if (base.isEmpty() || base == "." || base == ".." || base.all { it == '.' }) {
        val fb = fallback
            .substringAfterLast('/')
            .substringAfterLast('\\')
            .replace('\u0000', '_')
            .replace(Regex("[^a-zA-Z0-9._-]"), "_")
            .trim()
        return if (fb.isEmpty() || fb == "." || fb == ".." || fb.all { it == '.' }) "file" else fb
    }
    return base.replace('/', '_').replace('\\', '_')
}

internal data class ResolvedRequestTarget(
    val url: String,
    val attachAuth: Boolean,
)

class ApiClient(
    val base: String,
    val token: String,
) {
    companion object {
        fun attachClientHeaders(builder: Request.Builder): Request.Builder =
            builder
                .header("X-Pebble-Protocol", CLIENT_PROTOCOL.toString())
                .header("X-Pebble-Client", "android")
                .header("X-Pebble-Version", BuildConfig.VERSION_NAME)

        internal fun isSameOrigin(a: HttpUrl, b: HttpUrl): Boolean =
            a.scheme == b.scheme && a.host == b.host && a.port == b.port
    }

    internal fun resolveRequestTarget(path: String, requireSameOrigin: Boolean = false): ResolvedRequestTarget {
        val trimmedBase = base.trim().trimEnd('/')
        if (trimmedBase.isEmpty()) throw HubException(L.t("enterValidAddr"))
        val baseHttp = trimmedBase.toHttpUrlOrNull() ?: throw HubException(L.t("enterValidAddr"))
        val trimmedPath = path.trim()
        if (trimmedPath.isEmpty()) throw HubException(L.t("enterValidAddr"))

        val lower = trimmedPath.lowercase()
        if (lower.startsWith("http://") || lower.startsWith("https://")) {
            val targetHttp = trimmedPath.toHttpUrlOrNull() ?: throw HubException(L.t("enterValidAddr"))
            val sameOrigin = isSameOrigin(baseHttp, targetHttp)
            if (requireSameOrigin && !sameOrigin) {
                throw HubException("Cross-origin URL rejected", status = 403, code = "cross_origin_rejected")
            }
            return ResolvedRequestTarget(url = targetHttp.toString(), attachAuth = sameOrigin)
        }
        if (trimmedPath.startsWith("//") || trimmedPath.contains("://")) {
            throw HubException(L.t("enterValidAddr"))
        }
        val rel = if (trimmedPath.startsWith("/")) trimmedPath else "/$trimmedPath"
        val full = "$trimmedBase$rel"
        val targetHttp = full.toHttpUrlOrNull() ?: throw HubException(L.t("enterValidAddr"))
        val sameOrigin = isSameOrigin(baseHttp, targetHttp)
        if (!sameOrigin) {
            throw HubException("Cross-origin URL rejected", status = 403, code = "cross_origin_rejected")
        }
        return ResolvedRequestTarget(url = full, attachAuth = true)
    }

    internal fun buildRequest(
        path: String,
        method: String = "GET",
        body: Map<String, Any?>? = null,
        requireSameOrigin: Boolean = false,
    ): Request {
        val target = resolveRequestTarget(path, requireSameOrigin = requireSameOrigin)
        val builder = attachClientHeaders(Request.Builder().url(target.url))
        if (token.isNotEmpty() && target.attachAuth) {
            builder.header("Authorization", "Bearer $token")
        }
        val reqBody = if (body != null) {
            val jsonText = mapToJsonObject(body).toString()
            jsonText.toRequestBody("application/json; charset=utf-8".toMediaType())
        } else if (method == "POST" || method == "PUT" || method == "PATCH") {
            "{}".toRequestBody("application/json; charset=utf-8".toMediaType())
        } else {
            null
        }
        when (method) {
            "GET" -> builder.get()
            "DELETE" -> builder.delete(reqBody)
            else -> builder.method(method, reqBody)
        }
        return builder.build()
    }

    suspend fun rawBytes(
        path: String,
        method: String = "GET",
        body: Map<String, Any?>? = null,
        longTimeout: Boolean = false,
        framePollTimeout: Boolean = false,
        requireSameOrigin: Boolean = false,
    ): ByteArray =
        withContext(Dispatchers.IO) {
            val request = buildRequest(path, method = method, body = body, requireSameOrigin = requireSameOrigin)
            val httpClient = when {
                framePollTimeout -> SharedHttp.framePollClient
                longTimeout -> SharedHttp.longApiClient
                else -> SharedHttp.apiClient
            }
            httpClient.newCall(request).execute().use { resp ->
                val code = resp.code
                val bytes = resp.body?.bytes() ?: ByteArray(0)
                if (code == 401) {
                    throw HubException(L.t("invalidTokenErr"), unauthorized = true, status = 401)
                }
                if (code !in 200..299) {
                    val details = parseHubErrorDetails(bytes)
                    throw HubException(
                        message = details.message ?: "HTTP $code",
                        status = code,
                        code = details.code,
                        conflicts = details.conflicts,
                        files = details.files,
                        branch = details.branch,
                        ownerClientId = details.ownerClientId,
                        ownerClientName = details.ownerClientName,
                    )
                }
                bytes
            }
        }

    suspend fun rawText(
        path: String,
        method: String = "GET",
        body: Map<String, Any?>? = null,
        longTimeout: Boolean = false,
        framePollTimeout: Boolean = false,
    ): String = withContext(Dispatchers.IO) {
        String(rawBytes(path, method, body, longTimeout = longTimeout, framePollTimeout = framePollTimeout), Charsets.UTF_8)
    }

    suspend inline fun <reified T> call(
        path: String,
        method: String = "GET",
        body: Map<String, Any?>? = null,
        longTimeout: Boolean = false,
        framePollTimeout: Boolean = false,
    ): T = withContext(Dispatchers.IO) {
        val text = rawText(path, method, body, longTimeout = longTimeout, framePollTimeout = framePollTimeout).ifBlank { "{}" }
        HubJson.decodeFromString(text)
    }

    sealed class MessagesFetchResult {
        data class NotModified(val etag: String) : MessagesFetchResult()
        data class Modified(val messages: List<ChatMessage>, val etag: String) : MessagesFetchResult()
    }

    suspend fun fetchMessages(
        botId: String,
        limit: Int = 200,
        etag: String = "",
    ): MessagesFetchResult = withContext(Dispatchers.IO) {
        val path = "/api/bots/${encodeURIComponent(botId)}/messages?limit=$limit"
        val target = resolveRequestTarget(path)
        val builder = attachClientHeaders(Request.Builder().url(target.url))
        if (token.isNotEmpty() && target.attachAuth) {
            builder.header("Authorization", "Bearer $token")
        }
        if (etag.isNotEmpty()) {
            builder.header("If-None-Match", etag)
        }
        val request = builder.get().build()
        SharedHttp.apiClient.newCall(request).execute().use { resp ->
            val code = resp.code
            if (code == 401) {
                throw HubException(L.t("invalidTokenErr"), unauthorized = true, status = 401)
            }
            val responseEtag = resp.header("ETag").orEmpty()
            if (code == 304) {
                return@withContext MessagesFetchResult.NotModified(
                    etag = responseEtag.ifEmpty { etag },
                )
            }
            val bytes = resp.body?.bytes() ?: ByteArray(0)
            if (code !in 200..299) {
                val details = parseHubErrorDetails(bytes)
                throw HubException(
                    message = details.message ?: "HTTP $code",
                    status = code,
                    code = details.code,
                    conflicts = details.conflicts,
                    files = details.files,
                    branch = details.branch,
                )
            }
            val text = String(bytes, Charsets.UTF_8).ifBlank { "{}" }
            val decoded = HubJson.decodeFromString<MessagesResp>(text)
            MessagesFetchResult.Modified(
                messages = decoded.messages.orEmpty(),
                etag = responseEtag,
            )
        }
    }

    suspend fun deleteStagedAttachment(botId: String, attachmentId: String) {
        if (botId.isEmpty() || attachmentId.isEmpty()) return
        runCatching {
            call<OkResp>(
                "/api/bots/${encodeURIComponent(botId)}/attachments/${encodeURIComponent(attachmentId)}",
                method = "DELETE",
            )
        }
    }

    suspend fun uploadAttachmentSmart(
        botId: String,
        bytes: ByteArray,
        filename: String,
        mimeType: String,
        onProgress: ((Int) -> Unit)? = null,
    ): InboundAttachmentResponse = withContext(Dispatchers.IO) {
        val sha256Hex = java.security.MessageDigest.getInstance("SHA-256")
            .digest(bytes)
            .joinToString("") { "%02x".format(it) }

        if (bytes.isNotEmpty()) {
            val hit = runCatching {
                call<AttachmentHashCheckResponse>(
                    "/api/bots/${encodeURIComponent(botId)}/attachments/check",
                    method = "POST",
                    body = mapOf(
                        "sha256" to sha256Hex,
                        "filename" to filename,
                        "size" to bytes.size,
                    ),
                )
            }.getOrNull()
            if (hit?.hit == true && hit.attachment != null) {
                onProgress?.invoke(100)
                return@withContext hit.attachment
            }
        }

        val chunkThreshold = 8 * 1024 * 1024
        if (bytes.size > chunkThreshold) {
            return@withContext uploadAttachmentChunked(
                botId = botId,
                bytes = bytes,
                filename = filename,
                sha256Hex = sha256Hex,
                onProgress = onProgress,
            )
        }
        val res = uploadAttachment("/api/bots/${encodeURIComponent(botId)}/attachments", bytes, filename, mimeType)
        onProgress?.invoke(100)
        res
    }

    private suspend fun uploadAttachmentChunked(
        botId: String,
        bytes: ByteArray,
        filename: String,
        sha256Hex: String,
        onProgress: ((Int) -> Unit)?,
    ): InboundAttachmentResponse {
        val base = "/api/bots/${encodeURIComponent(botId)}/attachments/uploads"
        val initSess = call<ChunkedUploadSessionResponse>(
            base,
            method = "POST",
            body = mapOf(
                "filename" to filename,
                "size" to bytes.size,
                "sha256" to sha256Hex,
            ),
        )
        val uploadId = initSess.uploadId
        val chunkSize = (initSess.chunkSize ?: (4 * 1024 * 1024)).coerceAtLeast(256 * 1024)
        var offset = 0
        val uploadClient = SharedHttp.apiClient.newBuilder()
            .writeTimeout(60, TimeUnit.SECONDS)
            .readTimeout(60, TimeUnit.SECONDS)
            .build()
        try {
            while (offset < bytes.size) {
                kotlinx.coroutines.currentCoroutineContext().ensureActive()
                val end = minOf(bytes.size, offset + chunkSize)
                val slice = bytes.copyOfRange(offset, end)
                val target = resolveRequestTarget("$base/${encodeURIComponent(uploadId)}?offset=$offset", requireSameOrigin = true)
                val reqBuilder = attachClientHeaders(
                    Request.Builder()
                        .url(target.url)
                        .put(slice.toRequestBody("application/octet-stream".toMediaType())),
                )
                if (token.isNotEmpty() && target.attachAuth) {
                    reqBuilder.header("Authorization", "Bearer $token")
                }
                uploadClient.newCall(reqBuilder.build()).execute().use { resp ->
                    val code = resp.code
                    val respBytes = resp.body?.bytes() ?: ByteArray(0)
                    if (code == 401) {
                        throw HubException(L.t("invalidTokenErr"), unauthorized = true, status = 401)
                    }
                    if (code !in 200..299) {
                        val details = parseHubErrorDetails(respBytes)
                        throw HubException(message = details.message ?: "HTTP $code", status = code, code = details.code)
                    }
                }
                offset = end
                onProgress?.invoke(((offset.toLong() * 100L) / bytes.size.toLong()).toInt().coerceAtMost(99))
            }
            val done = call<InboundAttachmentResponse>(
                "$base/${encodeURIComponent(uploadId)}/complete",
                method = "POST",
                body = emptyMap<String, Any>(),
            )
            onProgress?.invoke(100)
            return done
        } catch (e: kotlinx.coroutines.CancellationException) {
            runCatching {
                call<OkResp>("$base/${encodeURIComponent(uploadId)}", method = "DELETE")
            }
            throw e
        }
    }

    suspend fun uploadAttachment(
        path: String,
        bytes: ByteArray,
        filename: String,
        mimeType: String,
    ): InboundAttachmentResponse = withContext(Dispatchers.IO) {
        val target = resolveRequestTarget(path, requireSameOrigin = true)
        val safeName = filename.replace("\"", "_")
        val fileBody = bytes.toRequestBody(mimeType.toMediaType())
        val multipart = MultipartBody.Builder()
            .setType(MultipartBody.FORM)
            .addFormDataPart("file", safeName, fileBody)
            .build()
        val builder = attachClientHeaders(
            Request.Builder()
                .url(target.url)
                .post(multipart),
        )
        if (token.isNotEmpty() && target.attachAuth) {
            builder.header("Authorization", "Bearer $token")
        }
        val uploadClient = SharedHttp.apiClient.newBuilder()
            .writeTimeout(60, TimeUnit.SECONDS)
            .readTimeout(60, TimeUnit.SECONDS)
            .build()
        uploadClient.newCall(builder.build()).execute().use { resp ->
            val code = resp.code
            val respBytes = resp.body?.bytes() ?: ByteArray(0)
            if (code == 401) {
                throw HubException(L.t("invalidTokenErr"), unauthorized = true, status = 401)
            }
            if (code !in 200..299) {
                val details = parseHubErrorDetails(respBytes)
                throw HubException(
                    message = details.message ?: "HTTP $code",
                    status = code,
                    code = details.code,
                    conflicts = details.conflicts,
                    files = details.files,
                    branch = details.branch,
                )
            }
            HubJson.decodeFromString(String(respBytes, Charsets.UTF_8))
        }
    }

    suspend fun listWorkspaceFiles(botId: String, path: String = "", showHidden: Boolean = false): WorkspaceListResult {
        val params = mutableListOf<String>()
        if (path.isNotEmpty()) params.add("path=${encodeURIComponent(path)}")
        if (showHidden) params.add("showHidden=1")
        val qs = if (params.isEmpty()) "" else "?" + params.joinToString("&")
        return call("/api/bots/${encodeURIComponent(botId)}/files$qs")
    }

    suspend fun readWorkspaceFile(botId: String, path: String): WorkspaceFileContent =
        call("/api/bots/${encodeURIComponent(botId)}/files/content?path=${encodeURIComponent(path)}")

    suspend fun issueWorkspaceFileTicket(botId: String, path: String): WorkspaceFileTicketResp =
        call("/api/bots/${encodeURIComponent(botId)}/files/ticket", method = "POST", body = mapOf("path" to path))

    fun workspaceFileRawUrl(botId: String, path: String, ticket: String, download: Boolean = false): String {
        val qs = buildString {
            append("path=").append(encodeURIComponent(path))
            append("&ticket=").append(encodeURIComponent(ticket))
            if (download) append("&download=1")
        }
        return "$base/api/bots/${encodeURIComponent(botId)}/files/raw?$qs"
    }

    suspend fun downloadWorkspaceFileToTemp(
        cacheDir: java.io.File,
        botId: String,
        path: String,
        fileName: String,
    ): java.io.File = withContext(Dispatchers.IO) {
        val tk = issueWorkspaceFileTicket(botId, path)
        val url = workspaceFileRawUrl(botId, path, tk.ticket, download = true)
        val bytes = rawBytes(url, requireSameOrigin = true)
        val destDir = java.io.File(cacheDir, "pebble-files").apply { mkdirs() }
        val safeName = sanitizeTempFileName(fileName, fallback = "file")
        val dest = java.io.File(destDir, safeName)
        val destDirCanon = destDir.canonicalPath
        val destCanon = dest.canonicalPath
        if (!destCanon.startsWith("$destDirCanon${java.io.File.separator}")) {
            throw IOException("Invalid temp file path")
        }
        dest.writeBytes(bytes)
        dest
    }

    suspend fun listProjects(): ProjectsResp = call("/api/projects")

    suspend fun getProject(id: String): ProjectView =
        call("/api/projects/${encodeURIComponent(id)}")

    suspend fun createProject(req: CreateProjectRequest): ProjectView =
        call("/api/projects", method = "POST", body = req.toBodyMap(), longTimeout = true)

    suspend fun updateProject(id: String, req: UpdateProjectRequest): ProjectView = withContext(Dispatchers.IO) {
        val text = rawText(
            "/api/projects/${encodeURIComponent(id)}",
            method = "PATCH",
            body = req.toBodyMap(),
        ).ifBlank { "{}" }
        val obj = HubJson.parseToJsonElement(text).jsonObject
        if (obj["config"] is JsonObject) {
            HubJson.decodeFromJsonElement(obj)
        } else {
            ProjectView(config = HubJson.decodeFromJsonElement(obj))
        }
    }

    suspend fun deleteProject(id: String, deleteMirror: Boolean = false) {
        val qs = if (deleteMirror) "?deleteMirror=true" else ""
        rawText("/api/projects/${encodeURIComponent(id)}$qs", method = "DELETE")
    }

    suspend fun attachProject(id: String, req: AttachProjectRequest): ProjectAttachResult =
        call(
            "/api/projects/${encodeURIComponent(id)}/attach",
            method = "POST",
            body = req.toBodyMap(),
            longTimeout = true,
        )

    suspend fun checkoutProject(id: String, req: CheckoutProjectRequest): ProjectCheckoutResult =
        call(
            "/api/projects/${encodeURIComponent(id)}/checkout",
            method = "POST",
            body = req.toBodyMap(),
            longTimeout = true,
        )

    suspend fun syncProject(id: String, req: SyncProjectRequest = SyncProjectRequest()): ProjectSyncResult =
        call(
            "/api/projects/${encodeURIComponent(id)}/sync",
            method = "POST",
            body = req.toBodyMap(),
            longTimeout = true,
        )

    suspend fun getProjectStatus(id: String): ProjectStatus = withContext(Dispatchers.IO) {
        val text = rawText("/api/projects/${encodeURIComponent(id)}/status").ifBlank { "{}" }
        val obj = HubJson.parseToJsonElement(text).jsonObject
        val target = (obj["mirror"] as? JsonObject) ?: obj
        HubJson.decodeFromJsonElement(target)
    }

    suspend fun getProjectLog(id: String, ref: String, limit: Int = 20): ProjectLogResp {
        val params = mutableListOf<String>()
        if (ref.isNotBlank()) params.add("ref=${encodeURIComponent(ref)}")
        if (limit > 0) params.add("limit=$limit")
        val qs = if (params.isEmpty()) "" else "?" + params.joinToString("&")
        return call("/api/projects/${encodeURIComponent(id)}/log$qs")
    }

    suspend fun getProjectDiff(
        id: String,
        fromRef: String,
        toRef: String,
        maxBytes: Int? = null,
    ): ProjectDiffResult {
        val params = mutableListOf(
            "from=${encodeURIComponent(fromRef)}",
            "to=${encodeURIComponent(toRef)}",
        )
        if (maxBytes != null && maxBytes > 0) params.add("maxBytes=$maxBytes")
        return call("/api/projects/${encodeURIComponent(id)}/diff?${params.joinToString("&")}")
    }

    suspend fun fetchVaultStatus(): VaultStatus = call("/api/vault/status")

    suspend fun updateVaultConfig(
        externalAgentEnabled: Boolean? = null,
        sshAgentSockEnabled: Boolean? = null,
    ): VaultStatus {
        val body = buildMap<String, Any?> {
            externalAgentEnabled?.let { put("externalAgentEnabled", it) }
            sshAgentSockEnabled?.let { put("sshAgentSockEnabled", it) }
        }
        return call("/api/vault/config", method = "POST", body = body)
    }

    suspend fun installVaultExternalAgent(): VaultInstallAgentResult =
        call("/api/vault/install-agent", method = "POST", body = emptyMap())

    suspend fun listVaultItems(kind: String? = null, query: String? = null): List<VaultItemSummary> {
        val params = mutableListOf<String>()
        if (!kind.isNullOrBlank()) params.add("kind=${encodeURIComponent(kind)}")
        if (!query.isNullOrBlank()) params.add("q=${encodeURIComponent(query)}")
        val qs = if (params.isEmpty()) "" else "?" + params.joinToString("&")
        return call<VaultItemsResp>("/api/vault/items$qs").items
    }

    suspend fun createVaultItem(input: VaultUpsertInput): VaultItemSummary =
        call<VaultItemUpsertResp>("/api/vault/items", method = "POST", body = input.toBodyMap()).item

    suspend fun updateVaultItem(id: String, input: VaultUpsertInput): VaultItemSummary =
        call<VaultItemUpsertResp>(
            "/api/vault/items/${encodeURIComponent(id)}",
            method = "PATCH",
            body = input.toBodyMap(),
        ).item

    suspend fun deleteVaultItem(id: String) {
        rawText("/api/vault/items/${encodeURIComponent(id)}", method = "DELETE")
    }

    suspend fun revealVaultItem(id: String): VaultRevealedItem =
        call("/api/vault/items/${encodeURIComponent(id)}/reveal", method = "POST", body = emptyMap())

    suspend fun importVaultItems(req: VaultImportRequest): VaultImportResult =
        call("/api/vault/import", method = "POST", body = req.toBodyMap(), longTimeout = true)

    suspend fun exportVaultItems(req: VaultExportRequest): VaultExportResult =
        call("/api/vault/export", method = "POST", body = req.toBodyMap(), longTimeout = true)

    suspend fun createBot(req: CreateBotRequest): BotStatus =
        call("/api/bots", method = "POST", body = req.toBodyMap())

    suspend fun updateBot(botId: String, update: BotUpdate): BotStatus =
        call("/api/bots/${encodeURIComponent(botId)}", method = "PATCH", body = update.toBodyMap())

    suspend fun getClusterManifest(): ClusterManifest =
        call("/api/cluster/manifest")

    suspend fun previewClusterJoin(req: ClusterJoinPreviewRequest): ClusterJoinPreviewResponse =
        call("/api/cluster/join/preview", method = "POST", body = req.toBodyMap(), longTimeout = true)

    suspend fun joinCluster(req: ClusterJoinRequest): ClusterJoinResponse =
        call("/api/cluster/join", method = "POST", body = req.toBodyMap(), longTimeout = true)

    suspend fun getMeshStatus(): MeshStatus =
        call("/api/mesh/status")

    suspend fun updateLocalNodePriority(priorityTier: String, priorityWeight: Int? = null): SettingsData {
        val nodeBody = buildMap<String, Any?> {
            put("priorityTier", priorityTier.trim())
            priorityWeight?.let { put("priorityWeight", it) }
        }
        return call("/api/settings", method = "PUT", body = mapOf("node" to nodeBody))
    }

    suspend fun patchNodePriority(nodeId: String, priorityTier: String, priorityWeight: Int? = null): NodeInfo {
        val body = buildMap<String, Any?> {
            put("priorityTier", priorityTier.trim())
            priorityWeight?.let { put("priorityWeight", it) }
        }
        return call("/api/nodes/${encodeURIComponent(nodeId)}", method = "PATCH", body = body)
    }

    suspend fun updateDesktopSharing(allowPeerView: Boolean? = null, allowPeerControl: Boolean? = null): SettingsData {
        val desktopBody = buildMap<String, Any?> {
            allowPeerView?.let { put("allowPeerView", it) }
            allowPeerControl?.let { put("allowPeerControl", it) }
        }
        return call("/api/settings", method = "PUT", body = mapOf("desktop" to desktopBody))
    }

    suspend fun reorderMeshDevices(deviceOrder: List<String>, onDemandDevices: List<String>? = null): MeshDeviceScheduleResp {
        val body = buildMap<String, Any?> {
            put("deviceOrder", deviceOrder)
            onDemandDevices?.let { put("onDemandDevices", it) }
        }
        return call("/api/mesh/devices/order", method = "POST", body = body)
    }

    suspend fun setPeerScheduleMode(peerId: String, scheduleMode: String): MeshDeviceScheduleResp =
        call(
            "/api/mesh/devices/${encodeURIComponent(peerId)}/schedule",
            method = "POST",
            body = mapOf("scheduleMode" to scheduleMode),
        )

    suspend fun listTerminalTargets(): List<TerminalTarget> {
        val resp: TerminalTargetsResponse = call("/api/terminals/targets")
        return resp.targets.orEmpty()
    }

    suspend fun listTerminals(botId: String): List<TerminalSession> {
        val resp: TerminalListResponse = call("/api/bots/${encodeURIComponent(botId)}/terminals")
        return resp.terminals.orEmpty()
    }

    suspend fun createTerminal(
        botId: String,
        taskId: String? = null,
        command: String? = null,
        target: String? = null,
    ): TerminalSession {
        val body = buildMap<String, Any?> {
            if (!taskId.isNullOrBlank()) put("taskId", taskId)
            if (!command.isNullOrBlank()) put("command", command)
            if (!target.isNullOrBlank()) put("target", target)
        }
        val resp: TerminalSessionEnvelope = call("/api/bots/${encodeURIComponent(botId)}/terminals", method = "POST", body = body)
        return resp.terminal
    }

    suspend fun runTerminalCommand(botId: String, command: String, taskId: String? = null): TerminalSession {
        val body = buildMap<String, Any?> {
            put("command", command)
            if (!taskId.isNullOrBlank()) put("taskId", taskId)
        }
        val resp: TerminalSessionEnvelope = call("/api/bots/${encodeURIComponent(botId)}/terminals/run", method = "POST", body = body)
        return resp.terminal
    }

    suspend fun handbackTerminal(termId: String, selection: String = ""): HandbackTerminalResponse {
        val body = buildMap<String, Any?> {
            if (selection.isNotBlank()) put("selection", selection)
        }
        return call("/api/terminals/${encodeURIComponent(termId)}/handback", method = "POST", body = body)
    }

    suspend fun deleteTerminal(termId: String) {
        rawText("/api/terminals/${encodeURIComponent(termId)}", method = "DELETE")
    }

    fun terminalWsUrl(termId: String): String {
        val cleanBase = base.trimEnd('/')
        val wsBase = when {
            cleanBase.startsWith("https://", ignoreCase = true) -> "wss://" + cleanBase.substring(8)
            cleanBase.startsWith("http://", ignoreCase = true) -> "ws://" + cleanBase.substring(7)
            else -> cleanBase
        }
        return "$wsBase/api/terminals/${encodeURIComponent(termId)}/ws?proto=${CLIENT_PROTOCOL}"
    }

    suspend fun fetchIntranetServices(force: Boolean = false): IntranetServicesResponse {
        val qs = if (force) "?force=1" else ""
        return call("/api/intranet/services$qs")
    }

    suspend fun createIntranetSession(
        target: String,
        port: Int,
        path: String = "/",
        url: String? = null,
    ): IntranetCreateSessionResponse {
        val body = buildMap<String, Any?> {
            put("target", target.trim().ifEmpty { "local" })
            put("port", port)
            if (path.isNotBlank()) put("path", path)
            if (!url.isNullOrBlank()) put("url", url)
        }
        return call("/api/intranet/sessions", method = "POST", body = body)
    }

    suspend fun setIntranetPortHidden(port: Int, hidden: Boolean): IntranetHiddenPortsResponse =
        call(
            "/api/intranet/hidden-ports",
            method = "POST",
            body = mapOf("port" to port, "hidden" to hidden),
        )

    suspend fun updateIntranetAllowPeerAccess(allowPeerAccess: Boolean): SettingsData =
        call(
            "/api/settings",
            method = "PUT",
            body = mapOf("intranet" to mapOf("allowPeerAccess" to allowPeerAccess)),
        )

    fun intranetConnectWsRequest(target: String, port: Int): Request {
        val cleanTarget = target.trim().ifEmpty { "local" }
        val resolved = resolveRequestTarget(
            "/api/intranet/connect?target=${encodeURIComponent(cleanTarget)}&port=$port",
            requireSameOrigin = true,
        )
        val builder = attachClientHeaders(Request.Builder().url(resolved.url))
        if (token.isNotEmpty() && resolved.attachAuth) {
            builder.header("Authorization", "Bearer $token")
        }
        return builder.get().build()
    }
}

internal fun coalesceChunkBatch(batch: List<Pair<String, JsonObject>>): List<Pair<String, JsonObject>> {
    if (batch.size <= 1) return batch
    val out = ArrayList<Pair<String, JsonObject>>(batch.size)
    val lastTurnIdxByBot = HashMap<String, Int>()
    val lastTaskIdxById = HashMap<String, Int>()

    for ((ev, obj) in batch) {
        if (ev == "task_chunk") {
            val taskId = obj.strField("taskId")
            val prevIdx = if (taskId.isNotEmpty()) lastTaskIdxById[taskId] else null
            if (prevIdx != null) {
                val prevObj = out[prevIdx].second
                val mergedChunk = (prevObj.strField("chunk") + obj.strField("chunk")).takeLast(MAX_LIVE_TEXT_CHARS)
                val fields = LinkedHashMap<String, JsonElement>(prevObj.size + obj.size)
                fields.putAll(prevObj)
                fields.putAll(obj)
                fields["chunk"] = JsonPrimitive(mergedChunk)
                out[prevIdx] = ev to JsonObject(fields)
            } else {
                if (taskId.isNotEmpty()) lastTaskIdxById[taskId] = out.size
                out.add(ev to obj)
            }
        } else if (ev == "turn_chunk") {
            val botId = obj.strField("botId")
            val turnId = obj.strField("turnId")
            val segSeq = obj.numField("segmentSeq", 0L)
            val prevIdx = if (botId.isNotEmpty() && turnId.isNotEmpty()) lastTurnIdxByBot[botId] else null
            val prevObj = if (prevIdx != null) out[prevIdx].second else null
            if (prevIdx != null && prevObj != null &&
                prevObj.strField("turnId") == turnId &&
                prevObj.numField("segmentSeq", 0L) == segSeq
            ) {
                val prevChunk = prevObj.strField("chunk")
                val curChunk = obj.strField("chunk")
                val mergedChunk = (prevChunk + curChunk).takeLast(MAX_LIVE_TEXT_CHARS)
                val prevKind = prevObj.strField("interimKind")
                val curKind = obj.strField("interimKind")
                val mergedKind = curKind.ifEmpty { prevKind }
                val prevInterim = prevObj.strField("interimText")
                val curInterim = obj.strField("interimText")
                val mergedInterim = when {
                    curInterim.isNotEmpty() -> curInterim
                    prevInterim.isNotEmpty() && mergedKind == "prose" && curChunk.isNotEmpty() ->
                        (prevInterim + curChunk).take(MAX_LIVE_TEXT_CHARS)
                    else -> prevInterim
                }
                val fields = LinkedHashMap<String, JsonElement>(prevObj.size + obj.size)
                fields.putAll(prevObj)
                for ((k, v) in obj) {
                    if (k == "sessionId" || k == "interimKind" || k == "interimText" || k == "chunk") continue
                    fields[k] = v
                }
                val sessionId = obj.strField("sessionId").ifEmpty { prevObj.strField("sessionId") }
                if (sessionId.isNotEmpty()) fields["sessionId"] = JsonPrimitive(sessionId)
                if (mergedChunk.isNotEmpty()) fields["chunk"] = JsonPrimitive(mergedChunk)
                if (mergedKind.isNotEmpty()) fields["interimKind"] = JsonPrimitive(mergedKind)
                if (mergedInterim.isNotEmpty()) fields["interimText"] = JsonPrimitive(mergedInterim)
                val prevSegs = prevObj["segments"] as? JsonArray
                val curSegs = obj["segments"] as? JsonArray
                if (prevSegs != null && curSegs != null) {
                    fields["segments"] = JsonArray(prevSegs + curSegs)
                } else if (curSegs != null) {
                    fields["segments"] = curSegs
                } else if (prevSegs != null) {
                    fields["segments"] = prevSegs
                }
                out[prevIdx] = ev to JsonObject(fields)
            } else {
                if (botId.isNotEmpty() && turnId.isNotEmpty()) lastTurnIdxByBot[botId] = out.size
                out.add(ev to obj)
            }
        } else {
            out.add(ev to obj)
        }
    }
    return out
}

class EventStream {
    private val lock = Any()
    private var job: Job? = null
    private var activeCall: Call? = null
    private var storedBase: String = ""
    private var storedCursor = SseCursorTracker()
    @Volatile
    private var streamGen: Long = 0L

    private fun cursorForBase(base: String): SseCursorTracker = synchronized(lock) {
        if (storedBase != base) {
            storedBase = base
            storedCursor = SseCursorTracker()
        }
        storedCursor
    }

    @OptIn(ExperimentalCoroutinesApi::class)
    fun start(
        scope: CoroutineScope,
        base: String,
        token: String,
        onStatus: (Boolean) -> Unit,
        onUnauthorized: () -> Unit,
        onResyncNeeded: () -> Unit = {},
        onEvent: (String, JsonObject) -> Unit,
    ) {
        stop()
        if (base.isBlank()) return
        val myGen = synchronized(lock) { ++streamGen }
        val cursor = cursorForBase(base)
        val newJob = scope.launch(Dispatchers.IO) {
            val eventQueue = Channel<Pair<String, JsonObject>>(capacity = 512)
            val dispatchJob = launch(Dispatchers.Default) {
                val pendingChunks = ArrayList<Pair<String, JsonObject>>()
                var flushDeadlineNs = 0L

                suspend fun flushPendingChunks() {
                    if (pendingChunks.isEmpty()) return
                    val coalesced = coalesceChunkBatch(pendingChunks)
                    pendingChunks.clear()
                    flushDeadlineNs = 0L
                    if (streamGen != myGen || coalesced.isEmpty()) return
                    withContext(Dispatchers.Main) {
                        if (streamGen != myGen) return@withContext
                        Snapshot.withMutableSnapshot {
                            for ((ev, obj) in coalesced) {
                                onEvent(ev, obj)
                            }
                        }
                    }
                }

                while (isActive && streamGen == myGen) {
                    val next = if (pendingChunks.isEmpty()) {
                        eventQueue.receiveCatching().getOrNull() ?: break
                    } else {
                        val remainingMs = ((flushDeadlineNs - System.nanoTime()) / 1_000_000L).coerceAtLeast(1L)
                        var timedOut = false
                        val received = select<ChannelResult<Pair<String, JsonObject>>?> {
                            eventQueue.onReceiveCatching { it }
                            onTimeout(remainingMs) {
                                timedOut = true
                                null
                            }
                        }
                        if (timedOut) {
                            flushPendingChunks()
                            continue
                        }
                        received?.getOrNull() ?: break
                    }
                    val (ev, obj) = next
                    if (streamGen != myGen) break
                    if (ev == "turn_chunk" || ev == "task_chunk") {
                        if (pendingChunks.isEmpty()) {
                            flushDeadlineNs = System.nanoTime() + 50_000_000L
                        }
                        pendingChunks.add(ev to obj)
                        if (pendingChunks.size >= 24) {
                            flushPendingChunks()
                        }
                    } else {
                        val coalesced = if (pendingChunks.isNotEmpty()) {
                            coalesceChunkBatch(pendingChunks).also {
                                pendingChunks.clear()
                                flushDeadlineNs = 0L
                            }
                        } else {
                            emptyList()
                        }
                        if (streamGen != myGen) break
                        withContext(Dispatchers.Main) {
                            if (streamGen != myGen) return@withContext
                            Snapshot.withMutableSnapshot {
                                for ((cev, cobj) in coalesced) {
                                    onEvent(cev, cobj)
                                }
                                onEvent(ev, obj)
                            }
                        }
                    }
                }
                flushPendingChunks()
            }

            try {
                var delayMs = 1000L
                var openedCount = 0
                while (isActive && streamGen == myGen) {
                    var call: Call? = null
                    try {
                        val lastEventId = cursor.lastEventId
                        val eventPath = if (lastEventId.isNotEmpty()) "/api/events?since=${encodeURIComponent(lastEventId)}" else "/api/events"
                        val reqBuilder = ApiClient.attachClientHeaders(
                            Request.Builder()
                                .url("$base$eventPath")
                                .header("Accept", "text/event-stream"),
                        )
                        if (lastEventId.isNotEmpty()) {
                            reqBuilder.header("Last-Event-ID", lastEventId)
                        }
                        if (token.isNotEmpty()) {
                            reqBuilder.header("Authorization", "Bearer $token")
                        }
                        val created = SharedHttp.sseClient.newCall(reqBuilder.build())
                        val registered = synchronized(lock) {
                            if (streamGen == myGen && isActive) {
                                activeCall = created
                                true
                            } else {
                                false
                            }
                        }
                        if (!registered) {
                            created.cancel()
                            break
                        }
                        call = created
                        created.execute().use { resp ->
                            val code = resp.code
                            if (code == 401) {
                                if (streamGen == myGen) {
                                    withContext(Dispatchers.Main) {
                                        onStatus(false)
                                        onUnauthorized()
                                    }
                                }
                                return@launch
                            }
                            if (code != 200) {
                                throw HubException("HTTP $code", status = code)
                            }
                            val source = resp.body?.source() ?: throw IOException("empty sse stream")
                            readSseLoop(
                                source = source,
                                cursor = cursor,
                                isStillActive = { isActive && streamGen == myGen },
                                onReady = {
                                    delayMs = 1000L
                                    openedCount += 1
                                    if (streamGen == myGen) {
                                        withContext(Dispatchers.Main) {
                                            onStatus(true)
                                            if (openedCount > 1 && lastEventId.isEmpty()) {
                                                onResyncNeeded()
                                            }
                                        }
                                    }
                                },
                                onResyncNeeded = {
                                    if (streamGen == myGen) {
                                        withContext(Dispatchers.Main) { onResyncNeeded() }
                                    }
                                },
                                onEvent = { ev, obj ->
                                    if (streamGen == myGen) {
                                        eventQueue.send(ev to obj)
                                    }
                                },
                            )
                        }
                    } catch (ce: CancellationException) {
                        throw ce
                    } catch (_: Throwable) {
                    } finally {
                        if (call != null) {
                            synchronized(lock) {
                                if (activeCall === call) {
                                    activeCall = null
                                }
                            }
                        }
                    }
                    if (!isActive || streamGen != myGen) break
                    withContext(Dispatchers.Main) { onStatus(false) }
                    delay(delayMs)
                    delayMs = min((delayMs * 1.8).toLong(), 12_000L)
                }
            } finally {
                eventQueue.close()
                dispatchJob.cancel()
            }
        }
        val keep = synchronized(lock) {
            if (streamGen == myGen) {
                job = newJob
                true
            } else {
                false
            }
        }
        if (!keep) {
            newJob.cancel()
        }
    }

    private suspend fun readSseLoop(
        source: BufferedSource,
        cursor: SseCursorTracker,
        isStillActive: () -> Boolean,
        onReady: suspend () -> Unit,
        onResyncNeeded: suspend () -> Unit,
        onEvent: suspend (String, JsonObject) -> Unit,
    ) {
        var event = "message"
        var eventId = ""
        val dataLines = mutableListOf<String>()
        while (isStillActive()) {
            val rawLine = source.readUtf8Line() ?: break
            val line = rawLine.removeSuffix("\r")
            when {
                line.isEmpty() -> {
                    if (event == "ready") {
                        onReady()
                    } else if (dataLines.isNotEmpty()) {
                        val rawJson = dataLines.joinToString("\n")
                        val obj = runCatching { HubJson.parseToJsonElement(rawJson).jsonObject }.getOrNull()
                        if (obj != null) {
                            val payload = (obj["payload"] as? JsonObject) ?: obj
                            val payloadSeq = obj["seq"]?.asDisplayString()?.toLongOrNull()
                            val payloadEpoch = if (event == "resync_required") payload["epoch"]?.asDisplayString() else null
                            val payloadLatestSeq = if (event == "resync_required") payload["latestSeq"]?.asDisplayString()?.toLongOrNull() else null
                            val needsResync = cursor.observe(
                                event = event,
                                eventId = eventId,
                                payloadSeq = payloadSeq,
                                payloadEpoch = payloadEpoch,
                                payloadLatestSeq = payloadLatestSeq,
                            )
                            onEvent(event, payload)
                            if (needsResync) {
                                onResyncNeeded()
                            }
                        }
                    }
                    event = "message"
                    eventId = ""
                    dataLines.clear()
                }
                line.startsWith(":") -> Unit
                line.startsWith("id:") -> {
                    val raw = line.substring(3).trim()
                    if (raw.isNotEmpty()) eventId = raw
                }
                line.startsWith("event:") -> {
                    event = line.substring(6).trim()
                }
                line.startsWith("data:") -> {
                    dataLines.add(line.substring(5).trimStart())
                }
            }
        }
    }

    fun stop() {
        val prevJob: Job?
        val prevCall: Call?
        synchronized(lock) {
            streamGen += 1
            prevJob = job
            job = null
            prevCall = activeCall
            activeCall = null
        }
        prevJob?.cancel()
        prevCall?.cancel()
    }
}
