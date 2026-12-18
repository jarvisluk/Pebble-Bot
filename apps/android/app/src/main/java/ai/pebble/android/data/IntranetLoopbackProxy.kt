package ai.pebble.android.data
import okhttp3.Request; import okhttp3.Response; import okhttp3.WebSocket; import okhttp3.WebSocketListener; import okio.ByteString; import okio.ByteString.Companion.toByteString; import java.io.ByteArrayOutputStream; import java.net.InetAddress; import java.net.ServerSocket; import java.net.Socket; import java.util.concurrent.ConcurrentHashMap; import java.util.concurrent.Executors; import java.util.concurrent.atomic.AtomicBoolean
object IntranetLoopbackProxy {
    data class EndpointHandle(val target: String, val remotePort: Int, val localPort: Int) {
        fun urlString(path: String = "/"): String {
            val cleanPath = path.trim().let {
                when {
                    it.isEmpty() -> "/"
                    it.startsWith("/") -> it
                    else -> "/$it"
                }
            }
            val scheme = "http" + "://"; return "${scheme}127.0.0.1:$localPort$cleanPath"
        }
    }
    private class ListenerEntry(val scope: String, val target: String, val remotePort: Int, val serverSocket: ServerSocket, @Volatile var requestFactory: () -> Request) {
        val closed = AtomicBoolean(false); val localPort: Int = serverSocket.localPort; fun close() { if (!closed.compareAndSet(false, true)) return; runCatching { serverSocket.close() } }
    }
    private val entries = ConcurrentHashMap<String, ListenerEntry>(); private val ioPool = Executors.newCachedThreadPool { r -> Thread(r, "pebble-intranet-loopback").apply { isDaemon = true } }; fun acquireEndpoint(scope: String, target: String, remotePort: Int, buildWsRequest: () -> Request): EndpointHandle { val cleanScope = scope.trim(); val cleanTarget = target.trim().ifEmpty { "local" }; val key = "$cleanScope|$cleanTarget|$remotePort"; entries[key]?.takeIf { !it.closed.get() && !it.serverSocket.isClosed }?.let { existing -> existing.requestFactory = buildWsRequest; return EndpointHandle(target = cleanTarget, remotePort = remotePort, localPort = existing.localPort) }; synchronized(this) { entries[key]?.takeIf { !it.closed.get() && !it.serverSocket.isClosed }?.let { existing -> existing.requestFactory = buildWsRequest; return EndpointHandle(target = cleanTarget, remotePort = remotePort, localPort = existing.localPort) }; val server = ServerSocket(0, 64, InetAddress.getByName("127.0.0.1")); val entry = ListenerEntry(scope = cleanScope, target = cleanTarget, remotePort = remotePort, serverSocket = server, requestFactory = buildWsRequest); entries[key] = entry; ioPool.execute { acceptLoop(key, entry) }; return EndpointHandle(target = cleanTarget, remotePort = remotePort, localPort = entry.localPort) } }
    fun closeScope(scope: String) { val cleanScope = scope.trim(); val prefix = "$cleanScope|"; val iter = entries.entries.iterator(); while (iter.hasNext()) { val item = iter.next(); if (item.key.startsWith(prefix)) { iter.remove(); item.value.close() } } }; fun closeAll() { val all = entries.values.toList(); entries.clear(); all.forEach { it.close() } }; private fun acceptLoop(key: String, entry: ListenerEntry) { try { while (!entry.closed.get() && !entry.serverSocket.isClosed) { val client = runCatching { entry.serverSocket.accept() }.getOrNull() ?: break; if (entry.closed.get()) { runCatching { client.close() }; break }; ioPool.execute { bridgeSocket(client, entry) } } } finally { entries.remove(key, entry); entry.close() } }
    private fun bridgeSocket(socket: Socket, entry: ListenerEntry) {
        runCatching { socket.tcpNoDelay = true }
        val lock = Any(); var wsOpen = false; var closed = false; val pendingBeforeOpen = ArrayList<ByteArray>(); var pendingBytes = 0; val maxPendingBytes = 512 * 1024; val request = runCatching { entry.requestFactory() }.getOrElse { runCatching { socket.close() }; return }; lateinit var ws: WebSocket; fun shutdownBoth() { val shouldClose: Boolean; synchronized(lock) { shouldClose = !closed; closed = true; pendingBeforeOpen.clear(); pendingBytes = 0 }; if (shouldClose) { runCatching { ws.close(1000, null) }; runCatching { socket.close() } } }
        ws = SharedHttp.wsClient.newWebSocket(
            request,
            object : WebSocketListener() {
                override fun onOpen(webSocket: WebSocket, response: Response) { val toFlush: List<ByteArray>; synchronized(lock) { if (closed) return; wsOpen = true; toFlush = ArrayList(pendingBeforeOpen); pendingBeforeOpen.clear(); pendingBytes = 0 }; for (chunk in toFlush) { if (!webSocket.send(chunk.toByteString())) { shutdownBoth(); return } } }
                override fun onMessage(webSocket: WebSocket, bytes: ByteString) { ioPool.execute { runCatching { val out = socket.getOutputStream(); out.write(bytes.toByteArray()); out.flush() }.onFailure { shutdownBoth() } } }
                override fun onMessage(webSocket: WebSocket, text: String) { ioPool.execute { runCatching { val out = socket.getOutputStream(); out.write(text.toByteArray(Charsets.UTF_8)); out.flush() }.onFailure { shutdownBoth() } } }
                override fun onClosing(webSocket: WebSocket, code: Int, reason: String) { shutdownBoth() }
                override fun onClosed(webSocket: WebSocket, code: Int, reason: String) { shutdownBoth() }
                override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) { shutdownBoth() }
            },
        )
        fun sendToWs(data: ByteArray, offset: Int = 0, len: Int = data.size - offset): Boolean { if (len <= 0) return true; var sendDirect = false; synchronized(lock) { if (closed) return false; if (wsOpen) { sendDirect = true } else { if (pendingBytes + len > maxPendingBytes) { return false }; val copy = if (offset == 0 && len == data.size) data else data.copyOfRange(offset, offset + len); pendingBeforeOpen.add(copy); pendingBytes += len; return true } }; return if (sendDirect) ws.send(data.toByteString(offset, len)) else true }; try { val input = socket.getInputStream(); val buf = ByteArray(16 * 1024); var headerRewritten = false; val headerBuf = ByteArrayOutputStream(); while (!entry.closed.get() && !socket.isClosed) { val n = input.read(buf); if (n <= 0) break; if (!headerRewritten) { headerBuf.write(buf, 0, n); val combined = headerBuf.toByteArray(); val headerEnd = findHeaderTerminator(combined); if (headerEnd >= 0) { headerRewritten = true; val rewritten = rewriteInitialHttpHeader(raw = combined, headerEnd = headerEnd, localPort = entry.localPort, remotePort = entry.remotePort); if (!sendToWs(rewritten)) break } else if (combined.size >= 16 * 1024) { headerRewritten = true; if (!sendToWs(combined)) break } } else { if (!sendToWs(buf, 0, n)) break } } } catch (_: Throwable) {} finally { shutdownBoth() }
    }
    internal fun findHeaderTerminator(bytes: ByteArray, length: Int = bytes.size): Int {
        val limit = minOf(length, bytes.size) - 4
        var i = 0
        while (i <= limit) {
            if (bytes[i] == '\r'.code.toByte() && bytes[i + 1] == '\n'.code.toByte() && bytes[i + 2] == '\r'.code.toByte() && bytes[i + 3] == '\n'.code.toByte()) {
                return i + 4
            }
            i += 1
        }
        return -1
    }
    internal fun rewriteInitialHttpHeader(raw: ByteArray, headerEnd: Int, localPort: Int, remotePort: Int): ByteArray {
        val safeHeaderEnd = headerEnd.coerceIn(0, raw.size)
        val headerStr = String(raw, 0, safeHeaderEnd, Charsets.ISO_8859_1)
        val targetHost = "localhost:$remotePort"
        val localIpPort = "127.0.0.1:$localPort"
        val localHostPort = "localhost:$localPort"
        val sb = StringBuilder(safeHeaderEnd + 32)
        var lineStart = 0
        var lineIdx = 0
        while (lineStart <= safeHeaderEnd) {
            val crlfIdx = headerStr.indexOf("\r\n", lineStart)
            val lineEnd = if (crlfIdx >= 0) crlfIdx else safeHeaderEnd
            val lineLen = lineEnd - lineStart
            if (lineIdx == 0 || lineLen == 0) {
                sb.append(headerStr, lineStart, lineEnd)
            } else if (lineLen >= 5 && headerStr.regionMatches(lineStart, "host:", 0, 5, ignoreCase = true)) {
                sb.append("Host: ").append(targetHost)
            } else if (
                (lineLen >= 7 && headerStr.regionMatches(lineStart, "origin:", 0, 7, ignoreCase = true)) ||
                (lineLen >= 8 && headerStr.regionMatches(lineStart, "referer:", 0, 8, ignoreCase = true))
            ) {
                appendHeaderLineReplacingLoopback(sb, headerStr, lineStart, lineEnd, localIpPort, localHostPort, targetHost)
            } else {
                sb.append(headerStr, lineStart, lineEnd)
            }
            if (crlfIdx < 0) break
            sb.append("\r\n")
            lineStart = crlfIdx + 2
            lineIdx += 1
        }
        val newHeaderLen = sb.length
        val bodyLen = raw.size - safeHeaderEnd
        val out = ByteArray(newHeaderLen + bodyLen)
        for (i in 0 until newHeaderLen) {
            out[i] = sb[i].code.toByte()
        }
        if (bodyLen > 0) {
            System.arraycopy(raw, safeHeaderEnd, out, newHeaderLen, bodyLen)
        }
        return out
    }
    private fun appendHeaderLineReplacingLoopback(
        sb: StringBuilder,
        src: String,
        start: Int,
        end: Int,
        localIpPort: String,
        localHostPort: String,
        targetHost: String,
    ) {
        val ipLen = localIpPort.length
        val hostLen = localHostPort.length
        var i = start
        var copyFrom = start
        while (i < end) {
            val ch = src[i]
            if (ch == '1' && i + ipLen <= end && src.regionMatches(i, localIpPort, 0, ipLen)) {
                if (i > copyFrom) sb.append(src, copyFrom, i)
                sb.append(targetHost)
                i += ipLen
                copyFrom = i
                continue
            }
            if (ch == 'l' && i + hostLen <= end && src.regionMatches(i, localHostPort, 0, hostLen)) {
                if (i > copyFrom) sb.append(src, copyFrom, i)
                sb.append(targetHost)
                i += hostLen
                copyFrom = i
                continue
            }
            i += 1
        }
        if (copyFrom < end) sb.append(src, copyFrom, end)
    }
}
