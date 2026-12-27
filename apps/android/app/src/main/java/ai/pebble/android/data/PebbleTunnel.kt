package ai.pebble.android.data
import android.content.Context; import bothub.tunnel.BothubTunnelModule; import kotlinx.coroutines.Dispatchers; import kotlinx.coroutines.withContext; import kotlinx.serialization.encodeToString; import java.io.File
data class TunnelEndpoint(val url: String, val token: String, val matchedLink: String = "")
object PebbleTunnel {
    internal fun tunnelError(message: String): HubException {
        val lower = message.lowercase()
        val is401 = lower.contains("race health probe unauthorized status 401")
        val is403 = lower.contains("race health probe unauthorized status 403")
        return if (is401 || is403) {
            HubException(message, unauthorized = true, status = if (is401) 401 else 403)
        } else {
            HubException(message)
        }
    }
    suspend fun start(link: String, token: String): TunnelEndpoint = withContext(Dispatchers.IO) { val raw = BothubTunnelModule.nativeStartTunnel(link, token); val parsed = runCatching { HubJson.decodeFromString<TunnelStartResp>(raw) }.getOrNull(); val err = parsed?.error; if (!err.isNullOrBlank()) { throw tunnelError(err) }; val url = parsed?.url; if (url.isNullOrBlank()) { throw HubException("connFailed", isKey = true) }; TunnelEndpoint(url = url, token = parsed.token.orEmpty(), matchedLink = parsed.matchedLink.orEmpty()) }
    suspend fun startRace(candidates: List<TunnelRaceCandidate>, defaultToken: String, directTimeoutMs: Int = 1000, staggerMs: Int = 150, directOnly: Boolean = false, onCellular: Boolean = false, probePath: String = "", primaryPeerId: String = ""): TunnelEndpoint = withContext(Dispatchers.IO) {
        val spec = HubJson.encodeToString(TunnelRaceSpec(candidates = candidates, directTimeoutMs = directTimeoutMs, staggerMs = staggerMs, directOnly = directOnly, onCellular = onCellular, probePath = probePath, primaryPeerId = primaryPeerId))
        start(spec, defaultToken)
    }
    suspend fun stop() = withContext(Dispatchers.IO) { runCatching { BothubTunnelModule.nativeStopTunnel() } }
    suspend fun notifyNetworkChanged() = withContext(Dispatchers.IO) { runCatching { BothubTunnelModule.nativeNotifyNetworkChanged() } }
    private fun defaultTailscaleDir(context: Context): String { val dir = File(context.filesDir, "tsnet"); if (!dir.exists()) dir.mkdirs(); return dir.absolutePath }
    suspend fun tailscaleStart(context: Context, hostname: String = "", controlUrl: String = "", authKey: String = ""): MobileTailscaleStatus = withContext(Dispatchers.IO) {
        val dir = defaultTailscaleDir(context)
        val raw = runCatching { BothubTunnelModule.nativeTailscaleStart(dir, hostname, controlUrl, authKey) }
            .getOrElse { return@withContext MobileTailscaleStatus(state = "error", error = it.message ?: "start failed") }
        runCatching { HubJson.decodeFromString<MobileTailscaleStatus>(raw) }
            .getOrElse { MobileTailscaleStatus(state = "error", error = "decode failed") }
    }
    suspend fun tailscaleStatus(includePeers: Boolean = false): MobileTailscaleStatus = withContext(Dispatchers.IO) {
        val raw = runCatching { BothubTunnelModule.nativeTailscaleStatus(includePeers) }
            .getOrNull() ?: return@withContext MobileTailscaleStatus(state = "disabled")
        runCatching { HubJson.decodeFromString<MobileTailscaleStatus>(raw) }
            .getOrElse { MobileTailscaleStatus(state = "disabled") }
    }
    suspend fun tailscaleLogout(): MobileTailscaleStatus = withContext(Dispatchers.IO) {
        val raw = runCatching { BothubTunnelModule.nativeTailscaleLogout() }
            .getOrNull() ?: return@withContext MobileTailscaleStatus(state = "disabled")
        runCatching { HubJson.decodeFromString<MobileTailscaleStatus>(raw) }
            .getOrElse { MobileTailscaleStatus(state = "disabled") }
    }
}
