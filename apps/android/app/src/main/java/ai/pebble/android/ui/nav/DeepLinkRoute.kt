package ai.pebble.android.ui.nav
import ai.pebble.android.ui.settings.SettingsTab; import okhttp3.HttpUrl.Companion.toHttpUrlOrNull; import java.util.Locale
enum class DeepLinkBotPanel {
    CHAT,
    DETAIL,
    INFO,
    FILES,
    STAGE,
}
sealed interface DeepLinkAction {
    data class Connect(val link: String, val token: String = "", val botId: String? = null, val ephemeral: Boolean = false) : DeepLinkAction
    data class Bot(val botId: String, val panel: DeepLinkBotPanel = DeepLinkBotPanel.CHAT, val stageKind: String? = null, val taskId: String? = null, val rippleId: String? = null, val path: String? = null, val scroll: String? = null) : DeepLinkAction
    data class Settings(val tab: SettingsTab? = null, val sub: String? = null, val host: String? = null, val harness: String? = null, val account: String? = null, val window: String? = null) : DeepLinkAction
    data object CloseSettings : DeepLinkAction
    data object CreateBot : DeepLinkAction
    data class Desktop(val target: String = "local", val botId: String? = null) : DeepLinkAction
    data class Interrupt(val botId: String) : DeepLinkAction
    data object Appearance : DeepLinkAction
}
data class DeepLinkRoute(val action: DeepLinkAction, val theme: String? = null, val lang: String? = null) {
    companion object {
        private val SUPPORTED_SCHEMES = setOf("pebble", "bothub")
        fun parse(raw: String?): DeepLinkRoute? {
            val trimmed = raw?.trim().orEmpty(); if (trimmed.isEmpty()) return null; val schemeSep = trimmed.indexOf("://"); if (schemeSep <= 0) return null; val scheme = trimmed.substring(0, schemeSep).lowercase(Locale.ROOT); if (scheme !in SUPPORTED_SCHEMES) return null; val afterScheme = trimmed.substring(schemeSep + 3); val hashIdx = afterScheme.indexOf('#'); val withoutFragment = if (hashIdx >= 0) afterScheme.substring(0, hashIdx) else afterScheme; val queryIdx = withoutFragment.indexOf('?'); val authorityAndPath = if (queryIdx >= 0) withoutFragment.substring(0, queryIdx) else withoutFragment; val rawQuery = if (queryIdx >= 0) withoutFragment.substring(queryIdx + 1) else ""; val slashIdx = authorityAndPath.indexOf('/'); val rawHost = if (slashIdx >= 0) authorityAndPath.substring(0, slashIdx) else authorityAndPath; val rawPath = if (slashIdx >= 0) authorityAndPath.substring(slashIdx + 1) else ""; val host = percentDecode(rawHost).trim().lowercase(Locale.ROOT); if (host.isEmpty()) return null
            val pathSegments = splitPathSegmentsDecoded(rawPath)
            val query = parseQuery(rawQuery); val theme = parseTheme(query["theme"]); val lang = parseLang(query["lang"])
            val action: DeepLinkAction = when (host) {
                "connect" -> { val link = query["link"]?.trim().orEmpty(); if (link.isEmpty() || !isAllowedConnectLink(link)) return null; val token = query["token"]?.trim().orEmpty(); val botId = query["bot"]?.trim()?.takeIf { it.isNotEmpty() }; val ephemeral = parseEphemeral(query["ephemeral"]); DeepLinkAction.Connect(link = link, token = token, botId = botId, ephemeral = ephemeral) }
                "bot" -> {
                    val botId = pathSegments.firstOrNull()?.trim().orEmpty(); if (botId.isEmpty()) return null; val taskId = query["taskid"]?.trim()?.takeIf { it.isNotEmpty() }; val rippleId = query["rippleid"]?.trim()?.takeIf { it.isNotEmpty() }; val path = query["path"]?.trim()?.takeIf { it.isNotEmpty() }
                    val stageKind = parseStageKind(query["kind"]) ?: when {
                        taskId != null -> "task"; rippleId != null -> "ripple"
                        path != null -> "file"
                        else -> null
                    }
                    val rawPanel = query["panel"]?.trim().orEmpty(); val panel = if (rawPanel.isEmpty() && stageKind != null) { DeepLinkBotPanel.STAGE } else { parseBotPanel(rawPanel) }; val scroll = parseScroll(query["scroll"]); DeepLinkAction.Bot(botId = botId, panel = panel, stageKind = stageKind, taskId = taskId, rippleId = rippleId, path = path, scroll = scroll)
                }
                "settings" -> {
                    val rawSub = query["sub"]?.trim()?.lowercase(Locale.ROOT)?.takeIf { it.isNotEmpty() }
                    val rawHost = (query["host"] ?: query["peer"])?.trim()?.takeIf { it.isNotEmpty() }
                    when (pathSegments.size) {
                        0 -> DeepLinkAction.Settings(tab = null, sub = rawSub, host = rawHost)
                        1 -> {
                            val resolved = resolveSettingsRoute(pathSegments[0], rawSub) ?: return null
                            val (tab, mappedSub) = resolved
                            val acceptQuota = tab == SettingsTab.MODELS && (mappedSub == "usage" || pathSegments[0].trim().lowercase(Locale.ROOT) == "quota")
                            val qHarness = if (acceptQuota) parseQuotaParam(query["harness"], 64) else null
                            val qAccount = if (acceptQuota) parseQuotaParam(query["account"], 160) else null
                            val qWindow = if (acceptQuota) parseQuotaParam(query["window"], 64) else null
                            DeepLinkAction.Settings(tab = tab, sub = mappedSub, host = rawHost, harness = qHarness, account = qAccount, window = qWindow)
                        }
                        else -> return null
                    }
                }; "close-settings" -> DeepLinkAction.CloseSettings; "create-bot" -> DeepLinkAction.CreateBot; "desktop" -> { val target = query["target"]?.trim().orEmpty().ifEmpty { "local" }; val botId = query["bot"]?.trim()?.takeIf { it.isNotEmpty() }; DeepLinkAction.Desktop(target = target, botId = botId) }; "interrupt" -> { val botId = pathSegments.firstOrNull()?.trim().orEmpty(); if (botId.isEmpty()) return null; DeepLinkAction.Interrupt(botId = botId) }
                "appearance" -> DeepLinkAction.Appearance
                else -> return null
            }
            return DeepLinkRoute(action = action, theme = theme, lang = lang)
        }
        fun isAllowedConnectLink(raw: String): Boolean {
            val trimmed = raw.trim(); if (trimmed.isEmpty() || trimmed.any { it.isISOControl() || it.isWhitespace() }) return false; val withoutFragment = trimmed.substringBefore('#'); val lower = withoutFragment.lowercase(Locale.ROOT)
            return when {
                lower.startsWith("http://") || lower.startsWith("https://") -> { val parsed = withoutFragment.toHttpUrlOrNull() ?: return false; parsed.host.isNotBlank() && parsed.username.isEmpty() && parsed.password.isEmpty() }
                lower.startsWith("pebble://mesh/") -> {
                    val rest = withoutFragment.substring("pebble://mesh/".length).substringBefore('?')
                    rest.isNotBlank()
                }
                lower.startsWith("mesh://") -> {
                    val rest = withoutFragment.substring("mesh://".length).substringBefore('?')
                    rest.isNotBlank()
                }
                lower.startsWith("tailcat://") || lower.startsWith("tailscale://") -> {
                    val rest = withoutFragment.substringAfter("://"); val authority = rest.substringBefore('/').substringBefore('?'); authority.isNotBlank() && !authority.contains('@')
                } else -> false
            }
        }
        fun sanitizedConnectDisplayTarget(raw: String): String {
            val noFragment = raw.trim().substringBefore('#').trim()
            val qIdx = noFragment.indexOf('?')
            if (qIdx < 0) return noFragment
            val len = noFragment.length
            val sb = StringBuilder(len)
            sb.append(noFragment, 0, qIdx)
            var wroteQuery = false
            var anyRemoved = false
            var start = qIdx + 1
            while (start <= len) {
                val amp = noFragment.indexOf('&', start)
                val end = if (amp >= 0) amp else len
                if (end > start) {
                    val eq = noFragment.indexOf('=', start).let { if (it in start until end) it else end }
                    val keyRaw = noFragment.substring(start, eq)
                    val key = percentDecode(keyRaw).trim()
                    if (key.equals("token", ignoreCase = true)) {
                        anyRemoved = true
                    } else {
                        sb.append(if (wroteQuery) '&' else '?')
                        sb.append(noFragment, start, end)
                        wroteQuery = true
                    }
                } else {
                    anyRemoved = true
                }
                if (amp < 0) break
                start = amp + 1
            }
            return if (!anyRemoved) noFragment else sb.toString()
        }
        internal fun parseQuery(rawQuery: String): Map<String, String> {
            val len = rawQuery.length
            if (len == 0) return emptyMap()
            val out = LinkedHashMap<String, String>(8)
            var start = 0
            while (start <= len) {
                val amp = rawQuery.indexOf('&', start)
                val end = if (amp >= 0) amp else len
                if (end > start) {
                    val eq = rawQuery.indexOf('=', start).let { if (it in start until end) it else -1 }
                    val keyRaw = if (eq >= 0) rawQuery.substring(start, eq) else rawQuery.substring(start, end)
                    val key = percentDecode(keyRaw).trim().lowercase(Locale.ROOT)
                    if (key.isNotEmpty()) {
                        val valRaw = if (eq >= 0) rawQuery.substring(eq + 1, end) else ""
                        out[key] = percentDecode(valRaw)
                    }
                }
                if (amp < 0) break
                start = amp + 1
            }
            return out
        }
        private fun splitPathSegmentsDecoded(rawPath: String): List<String> {
            val len = rawPath.length
            if (len == 0) return emptyList()
            var out: ArrayList<String>? = null
            var start = 0
            while (start <= len) {
                val slash = rawPath.indexOf('/', start)
                val end = if (slash >= 0) slash else len
                if (end > start) {
                    val seg = percentDecode(rawPath.substring(start, end))
                    val list = out ?: ArrayList<String>(4).also { out = it }
                    list.add(seg)
                }
                if (slash < 0) break
                start = slash + 1
            }
            return out ?: emptyList()
        }
        internal fun parseTheme(raw: String?): String? = when (raw?.trim()?.lowercase(Locale.ROOT)) {
            "dark" -> "dark"; "light" -> "light"
            "system" -> "system"
            else -> null
        }
        internal fun parseLang(raw: String?): String? = when (raw?.trim()?.replace('_', '-')?.lowercase(Locale.ROOT)) {
            "system" -> "system"
            "en" -> "en"
            "zh-cn", "zh-hans", "zh" -> "zh-CN"
            "zh-tw", "zh-hant", "zh-hk", "zh-mo" -> "zh-TW"
            "ja" -> "ja"
            "ko" -> "ko"
            "ru" -> "ru"
            "es" -> "es"
            "fr" -> "fr"
            "de" -> "de"
            else -> null
        }
        internal fun parseBotPanel(raw: String?): DeepLinkBotPanel = when (raw?.trim()?.lowercase(Locale.ROOT)) {
            "detail" -> DeepLinkBotPanel.DETAIL; "info" -> DeepLinkBotPanel.INFO; "files" -> DeepLinkBotPanel.FILES
            "stage" -> DeepLinkBotPanel.STAGE
            else -> DeepLinkBotPanel.CHAT
        }
        internal fun parseEphemeral(raw: String?): Boolean = when (raw?.trim()?.lowercase(Locale.ROOT)) {
            "1", "true" -> true
            else -> false
        }
        internal fun parseStageKind(raw: String?): String? = when (raw?.trim()?.lowercase(Locale.ROOT)) {
            "task" -> "task"; "ripple" -> "ripple"; "file" -> "file"; "files" -> "files"; "desktop" -> "desktop"; "terminal" -> "terminal"
            "new" -> "new"
            else -> null
        }
        internal fun parseScroll(raw: String?): String? = when (raw?.trim()?.lowercase(Locale.ROOT)) {
            "top" -> "top"
            "bottom" -> "bottom"
            else -> null
        }
        internal fun parseSettingsTab(raw: String?): SettingsTab? = when (raw?.trim()?.lowercase(Locale.ROOT)) {
            "local" -> SettingsTab.LOCAL
            "voice" -> SettingsTab.VOICE
            "chat", "general" -> SettingsTab.CHAT
            "models", "quota" -> SettingsTab.MODELS
            "memory", "context" -> SettingsTab.MEMORY
            "bots" -> SettingsTab.BOTS
            "projects" -> SettingsTab.PROJECTS
            "routines" -> SettingsTab.ROUTINES
            "vault" -> SettingsTab.VAULT
            "devices", "remote", "desktop", "system" -> SettingsTab.DEVICES
            "diagnostics", "developer", "dev" -> SettingsTab.DIAGNOSTICS
            else -> null
        }
        internal fun resolveSettingsRoute(rawSlug: String?, rawSub: String?): Pair<SettingsTab, String?>? {
            val slug = rawSlug?.trim()?.lowercase(Locale.ROOT).orEmpty()
            val sub = rawSub?.trim()?.lowercase(Locale.ROOT)?.takeIf { it.isNotEmpty() }
            return when (slug) {
                "local" -> SettingsTab.LOCAL to sub
                "voice" -> SettingsTab.VOICE to sub
                "chat", "general" -> SettingsTab.CHAT to sub
                "models" -> if (sub == "engines") SettingsTab.DEVICES to "node" else SettingsTab.MODELS to sub
                "quota" -> SettingsTab.MODELS to "usage"
                "memory" -> if (sub == "diagnostics" || sub == "probe") SettingsTab.DIAGNOSTICS to "cache" else SettingsTab.MEMORY to sub
                "context" -> if (sub == "diagnostics" || sub == "probe") SettingsTab.DIAGNOSTICS to "cache" else SettingsTab.MEMORY to "context"
                "bots" -> SettingsTab.BOTS to sub
                "projects" -> SettingsTab.PROJECTS to sub
                "routines" -> SettingsTab.ROUTINES to sub
                "vault" -> if (sub == "bridge") SettingsTab.DEVICES to "maintenance" else SettingsTab.VAULT to sub
                "devices" -> SettingsTab.DEVICES to sub
                "diagnostics", "developer", "dev" -> SettingsTab.DIAGNOSTICS to sub
                "system" -> SettingsTab.DEVICES to "maintenance"
                "desktop" -> SettingsTab.DEVICES to "desktop"
                "remote" -> SettingsTab.DEVICES to if (sub == "tunnels" || sub == "network") "network" else "overview"
                else -> null
            }
        }
        internal fun parseQuotaParam(raw: String?, maxLen: Int = 128): String? {
            val trimmed = raw?.trim().orEmpty()
            if (trimmed.isEmpty() || trimmed.length > maxLen) return null
            if (trimmed.any { it.isISOControl() || it.isWhitespace() }) return null
            return trimmed
        }
        internal fun percentDecode(input: String): String {
            val firstPct = input.indexOf('%')
            if (firstPct < 0) return input
            val len = input.length
            var sb: StringBuilder? = null
            var copyFrom = 0
            var i = firstPct
            while (i < len) {
                if (input[i] == '%' && i + 2 < len) {
                    val hi0 = hexDigit(input[i + 1])
                    val lo0 = hexDigit(input[i + 2])
                    if (hi0 >= 0 && lo0 >= 0) {
                        var runEnd = i + 3
                        var count = 1
                        while (runEnd + 2 < len && input[runEnd] == '%' && hexDigit(input[runEnd + 1]) >= 0 && hexDigit(input[runEnd + 2]) >= 0) {
                            runEnd += 3
                            count += 1
                        }
                        val out = sb ?: StringBuilder(len).also { sb = it }
                        if (i > copyFrom) out.append(input, copyFrom, i)
                        val b0 = (hi0 shl 4) or lo0
                        if (count == 1 && b0 < 0x80) {
                            out.append(b0.toChar())
                        } else {
                            val bytes = ByteArray(count)
                            var bi = 0
                            var p = i
                            while (bi < count) {
                                bytes[bi] = ((hexDigit(input[p + 1]) shl 4) or hexDigit(input[p + 2])).toByte()
                                bi += 1
                                p += 3
                            }
                            out.append(String(bytes, Charsets.UTF_8))
                        }
                        i = runEnd
                        copyFrom = runEnd
                        continue
                    }
                }
                i += 1
            }
            val out = sb ?: return input
            if (copyFrom < len) out.append(input, copyFrom, len)
            return out.toString()
        }
        private fun hexDigit(ch: Char): Int = when (ch) {
            in '0'..'9' -> ch - '0'; in 'a'..'f' -> ch - 'a' + 10
            in 'A'..'F' -> ch - 'A' + 10
            else -> -1
        }
    }
}
internal fun shouldPersistDeepLinkAppearance(action: DeepLinkAction, isEphemeralSession: Boolean): Boolean = when (action) {
    is DeepLinkAction.Connect -> !action.ephemeral
    else -> !isEphemeralSession
}
internal fun buildTakeoverDeepLink(target: String, botId: String?): String {
    val resolvedTarget = target.trim().ifEmpty { "local" }; val encodedTarget = java.net.URLEncoder.encode(resolvedTarget, Charsets.UTF_8.name()).replace("+", "%20"); val cleanBotId = botId?.trim().orEmpty()
    if (cleanBotId.isEmpty()) {
        return "pebble://desktop?target=$encodedTarget"
    }
    val encodedBot = java.net.URLEncoder.encode(cleanBotId, Charsets.UTF_8.name()).replace("+", "%20"); return "pebble://desktop?target=$encodedTarget&bot=$encodedBot"
}
