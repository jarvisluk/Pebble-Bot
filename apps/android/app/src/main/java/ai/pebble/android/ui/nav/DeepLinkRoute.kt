package ai.pebble.android.ui.nav

import ai.pebble.android.ui.settings.SettingsTab
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull
import java.io.ByteArrayOutputStream
import java.util.Locale

enum class DeepLinkBotPanel {
    CHAT,
    DETAIL,
    INFO,
    FILES,
    STAGE,
}

sealed interface DeepLinkAction {
    data class Connect(
        val link: String,
        val token: String = "",
        val botId: String? = null,
        val ephemeral: Boolean = false,
    ) : DeepLinkAction

    data class Bot(
        val botId: String,
        val panel: DeepLinkBotPanel = DeepLinkBotPanel.CHAT,
        val stageKind: String? = null,
        val taskId: String? = null,
        val rippleId: String? = null,
        val path: String? = null,
        val scroll: String? = null,
    ) : DeepLinkAction

    data class Settings(
        val tab: SettingsTab? = null,
        val sub: String? = null,
    ) : DeepLinkAction

    data object CloseSettings : DeepLinkAction

    data object CreateBot : DeepLinkAction

    data class Desktop(
        val target: String = "local",
        val botId: String? = null,
    ) : DeepLinkAction

    data class Interrupt(
        val botId: String,
    ) : DeepLinkAction

    data object Appearance : DeepLinkAction
}

data class DeepLinkRoute(
    val action: DeepLinkAction,
    val theme: String? = null,
    val lang: String? = null,
) {
    companion object {
        private val SUPPORTED_SCHEMES = setOf("pebble", "bothub")

        fun parse(raw: String?): DeepLinkRoute? {
            val trimmed = raw?.trim().orEmpty()
            if (trimmed.isEmpty()) return null

            val schemeSep = trimmed.indexOf("://")
            if (schemeSep <= 0) return null
            val scheme = trimmed.substring(0, schemeSep).lowercase(Locale.ROOT)
            if (scheme !in SUPPORTED_SCHEMES) return null

            val afterScheme = trimmed.substring(schemeSep + 3)
            val hashIdx = afterScheme.indexOf('#')
            val withoutFragment = if (hashIdx >= 0) afterScheme.substring(0, hashIdx) else afterScheme

            val queryIdx = withoutFragment.indexOf('?')
            val authorityAndPath = if (queryIdx >= 0) withoutFragment.substring(0, queryIdx) else withoutFragment
            val rawQuery = if (queryIdx >= 0) withoutFragment.substring(queryIdx + 1) else ""

            val slashIdx = authorityAndPath.indexOf('/')
            val rawHost = if (slashIdx >= 0) authorityAndPath.substring(0, slashIdx) else authorityAndPath
            val rawPath = if (slashIdx >= 0) authorityAndPath.substring(slashIdx + 1) else ""

            val host = percentDecode(rawHost).trim().lowercase(Locale.ROOT)
            if (host.isEmpty()) return null

            val pathSegments = rawPath
                .split('/')
                .filter { it.isNotEmpty() }
                .map { percentDecode(it) }

            val query = parseQuery(rawQuery)
            val theme = parseTheme(query["theme"])
            val lang = parseLang(query["lang"])

            val action: DeepLinkAction = when (host) {
                "connect" -> {
                    val link = query["link"]?.trim().orEmpty()
                    if (link.isEmpty() || !isAllowedConnectLink(link)) return null
                    val token = query["token"]?.trim().orEmpty()
                    val botId = query["bot"]?.trim()?.takeIf { it.isNotEmpty() }
                    val ephemeral = parseEphemeral(query["ephemeral"])
                    DeepLinkAction.Connect(link = link, token = token, botId = botId, ephemeral = ephemeral)
                }
                "bot" -> {
                    val botId = pathSegments.firstOrNull()?.trim().orEmpty()
                    if (botId.isEmpty()) return null
                    val taskId = query["taskid"]?.trim()?.takeIf { it.isNotEmpty() }
                    val rippleId = query["rippleid"]?.trim()?.takeIf { it.isNotEmpty() }
                    val path = query["path"]?.trim()?.takeIf { it.isNotEmpty() }
                    val stageKind = parseStageKind(query["kind"]) ?: when {
                        taskId != null -> "task"
                        rippleId != null -> "ripple"
                        path != null -> "file"
                        else -> null
                    }
                    val rawPanel = query["panel"]?.trim().orEmpty()
                    val panel = if (rawPanel.isEmpty() && stageKind != null) {
                        DeepLinkBotPanel.STAGE
                    } else {
                        parseBotPanel(rawPanel)
                    }
                    val scroll = parseScroll(query["scroll"])
                    DeepLinkAction.Bot(
                        botId = botId,
                        panel = panel,
                        stageKind = stageKind,
                        taskId = taskId,
                        rippleId = rippleId,
                        path = path,
                        scroll = scroll,
                    )
                }
                "settings" -> {
                    val sub = query["sub"]?.trim()?.lowercase()?.takeIf { it.isNotEmpty() }
                    when (pathSegments.size) {
                        0 -> DeepLinkAction.Settings(tab = null, sub = sub)
                        1 -> {
                            val tab = parseSettingsTab(pathSegments[0]) ?: return null
                            DeepLinkAction.Settings(tab = tab, sub = sub)
                        }
                        else -> return null
                    }
                }
                "close-settings" -> DeepLinkAction.CloseSettings
                "create-bot" -> DeepLinkAction.CreateBot
                "desktop" -> {
                    val target = query["target"]?.trim().orEmpty().ifEmpty { "local" }
                    val botId = query["bot"]?.trim()?.takeIf { it.isNotEmpty() }
                    DeepLinkAction.Desktop(target = target, botId = botId)
                }
                "interrupt" -> {
                    val botId = pathSegments.firstOrNull()?.trim().orEmpty()
                    if (botId.isEmpty()) return null
                    DeepLinkAction.Interrupt(botId = botId)
                }
                "appearance" -> DeepLinkAction.Appearance
                else -> return null
            }

            return DeepLinkRoute(
                action = action,
                theme = theme,
                lang = lang,
            )
        }

        fun isAllowedConnectLink(raw: String): Boolean {
            val trimmed = raw.trim()
            if (trimmed.isEmpty() || trimmed.any { it.isISOControl() || it.isWhitespace() }) return false
            val withoutFragment = trimmed.substringBefore('#')
            val lower = withoutFragment.lowercase(Locale.ROOT)
            return when {
                lower.startsWith("http://") || lower.startsWith("https://") -> {
                    val parsed = withoutFragment.toHttpUrlOrNull() ?: return false
                    parsed.host.isNotBlank() && parsed.username.isEmpty() && parsed.password.isEmpty()
                }
                lower.startsWith("tailcat://") || lower.startsWith("tailscale://") -> {
                    val rest = withoutFragment.substringAfter("://")
                    val authority = rest.substringBefore('/').substringBefore('?')
                    authority.isNotBlank() && !authority.contains('@')
                }
                else -> false
            }
        }

        fun sanitizedConnectDisplayTarget(raw: String): String {
            val noFragment = raw.trim().substringBefore('#').trim()
            val qIdx = noFragment.indexOf('?')
            if (qIdx < 0) return noFragment
            val basePart = noFragment.substring(0, qIdx)
            val keptParams = noFragment.substring(qIdx + 1)
                .split('&')
                .filter { part ->
                    if (part.isEmpty()) return@filter false
                    val key = percentDecode(part.substringBefore('=')).trim().lowercase(Locale.ROOT)
                    key != "token"
                }
            return if (keptParams.isEmpty()) basePart else "$basePart?${keptParams.joinToString("&")}"
        }

        internal fun parseQuery(rawQuery: String): Map<String, String> {
            if (rawQuery.isEmpty()) return emptyMap()
            val out = LinkedHashMap<String, String>()
            for (part in rawQuery.split('&')) {
                if (part.isEmpty()) continue
                val eq = part.indexOf('=')
                val keyRaw = if (eq >= 0) part.substring(0, eq) else part
                val valRaw = if (eq >= 0) part.substring(eq + 1) else ""
                val key = percentDecode(keyRaw).trim().lowercase(Locale.ROOT)
                if (key.isEmpty()) continue
                out[key] = percentDecode(valRaw)
            }
            return out
        }

        internal fun parseTheme(raw: String?): String? = when (raw?.trim()?.lowercase(Locale.ROOT)) {
            "dark" -> "dark"
            "light" -> "light"
            "system" -> "system"
            else -> null
        }

        internal fun parseLang(raw: String?): String? = when (raw?.trim()?.lowercase(Locale.ROOT)) {
            "zh-cn", "zh_cn", "zh" -> "zh-CN"
            "en" -> "en"
            "system" -> "system"
            else -> null
        }

        internal fun parseBotPanel(raw: String?): DeepLinkBotPanel = when (raw?.trim()?.lowercase(Locale.ROOT)) {
            "detail" -> DeepLinkBotPanel.DETAIL
            "info" -> DeepLinkBotPanel.INFO
            "files" -> DeepLinkBotPanel.FILES
            "stage" -> DeepLinkBotPanel.STAGE
            else -> DeepLinkBotPanel.CHAT
        }

        internal fun parseEphemeral(raw: String?): Boolean = when (raw?.trim()?.lowercase(Locale.ROOT)) {
            "1", "true" -> true
            else -> false
        }

        internal fun parseStageKind(raw: String?): String? = when (raw?.trim()?.lowercase(Locale.ROOT)) {
            "task" -> "task"
            "ripple" -> "ripple"
            "file" -> "file"
            "files" -> "files"
            "desktop" -> "desktop"
            "terminal" -> "terminal"
            "new" -> "new"
            else -> null
        }

        internal fun parseScroll(raw: String?): String? = when (raw?.trim()?.lowercase(Locale.ROOT)) {
            "top" -> "top"
            "bottom" -> "bottom"
            else -> null
        }

        internal fun parseSettingsTab(raw: String?): SettingsTab? = when (raw?.trim()?.lowercase(Locale.ROOT)) {
            "general" -> SettingsTab.GENERAL
            "models" -> SettingsTab.MODELS
            "context" -> SettingsTab.CONTEXT
            "memory" -> SettingsTab.MEMORY
            "routines" -> SettingsTab.ROUTINES
            "desktop" -> SettingsTab.DESKTOP
            "projects" -> SettingsTab.PROJECTS
            "vault" -> SettingsTab.VAULT
            "remote" -> SettingsTab.REMOTE
            else -> null
        }

        internal fun percentDecode(input: String): String {
            if (!input.contains('%')) return input
            val out = ByteArrayOutputStream(input.length)
            var i = 0
            while (i < input.length) {
                val ch = input[i]
                if (ch == '%' && i + 2 < input.length) {
                    val hi = hexDigit(input[i + 1])
                    val lo = hexDigit(input[i + 2])
                    if (hi >= 0 && lo >= 0) {
                        out.write((hi shl 4) or lo)
                        i += 3
                        continue
                    }
                }
                if (ch.code < 0x80) {
                    out.write(ch.code)
                    i += 1
                } else {
                    val cp = Character.codePointAt(input, i)
                    val count = Character.charCount(cp)
                    out.write(input.substring(i, i + count).toByteArray(Charsets.UTF_8))
                    i += count
                }
            }
            return out.toString(Charsets.UTF_8.name())
        }

        private fun hexDigit(ch: Char): Int = when (ch) {
            in '0'..'9' -> ch - '0'
            in 'a'..'f' -> ch - 'a' + 10
            in 'A'..'F' -> ch - 'A' + 10
            else -> -1
        }
    }
}

internal fun shouldPersistDeepLinkAppearance(
    action: DeepLinkAction,
    isEphemeralSession: Boolean,
): Boolean = when (action) {
    is DeepLinkAction.Connect -> !action.ephemeral
    else -> !isEphemeralSession
}

internal fun buildTakeoverDeepLink(target: String, botId: String?): String {
    val resolvedTarget = target.trim().ifEmpty { "local" }
    val encodedTarget = java.net.URLEncoder.encode(resolvedTarget, Charsets.UTF_8.name()).replace("+", "%20")
    val cleanBotId = botId?.trim().orEmpty()
    if (cleanBotId.isEmpty()) {
        return "pebble://desktop?target=$encodedTarget"
    }
    val encodedBot = java.net.URLEncoder.encode(cleanBotId, Charsets.UTF_8.name()).replace("+", "%20")
    return "pebble://desktop?target=$encodedTarget&bot=$encodedBot"
}
