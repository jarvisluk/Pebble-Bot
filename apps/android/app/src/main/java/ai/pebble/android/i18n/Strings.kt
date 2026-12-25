package ai.pebble.android.i18n

import java.util.Locale
import java.util.concurrent.ConcurrentHashMap
import kotlin.math.abs
import kotlin.math.floor

object L {
    val supportedLangs: List<String> = listOf("en", "zh-CN", "zh-TW", "ja", "ko", "ru", "es", "fr", "de")
    private val supportedLangSet: Set<String> = supportedLangs.toSet()

    private val dictsByLang: Map<String, Map<String, String>> = mapOf(
        "en" to enStrings,
        "zh-CN" to zhStrings,
        "zh-TW" to zhTWStrings,
        "ja" to jaStrings,
        "ko" to koStrings,
        "ru" to ruStrings,
        "es" to esStrings,
        "fr" to frStrings,
        "de" to deStrings,
    )

    fun isSupportedLang(raw: String?): Boolean = raw != null && raw in supportedLangSet

    fun normalizeLangTag(raw: String?): String? {
        if (raw.isNullOrBlank()) return null
        val norm = raw.trim().replace('_', '-').lowercase(Locale.ROOT)
        if (norm == "zh" || norm.startsWith("zh-")) {
            val parts = norm.split('-')
            if (parts.any { it == "hant" || it == "tw" || it == "hk" || it == "mo" }) {
                return "zh-TW"
            }
            return "zh-CN"
        }
        return when (norm.substringBefore('-')) {
            "en" -> "en"
            "ja" -> "ja"
            "ko" -> "ko"
            "ru" -> "ru"
            "es" -> "es"
            "fr" -> "fr"
            "de" -> "de"
            else -> null
        }
    }

    fun resolveSystemLang(locale: Locale = Locale.getDefault()): String {
        val tag = locale.toLanguageTag()
        normalizeLangTag(tag)?.let { return it }
        val lang = locale.language.lowercase(Locale.ROOT)
        if (lang == "zh") {
            val script = locale.script.lowercase(Locale.ROOT)
            val country = locale.country.lowercase(Locale.ROOT)
            if (script == "hant" || country == "tw" || country == "hk" || country == "mo") {
                return "zh-TW"
            }
            return "zh-CN"
        }
        return normalizeLangTag(lang) ?: "en"
    }

    private data class ActiveLocale(val lang: String, val dict: Map<String, String>)
    @Volatile private var activeLocale: ActiveLocale = systemLang.let { ActiveLocale(it, dictsByLang[it] ?: enStrings) }
    var lang: String
        get() = activeLocale.lang
        set(value) {
            activeLocale = ActiveLocale(value, dictsByLang[value] ?: enStrings)
        }
    val systemLang: String
        get() = resolveSystemLang(Locale.getDefault())

    private enum class PluralCategory { ONE, FEW, MANY, OTHER }

    private fun pluralCategory(value: Double?, langCode: String): PluralCategory {
        if (value == null || !value.isFinite()) return PluralCategory.OTHER
        if (langCode == "ru") {
            val absVal = abs(value)
            if (floor(absVal) != absVal) return PluralCategory.OTHER
            val i = absVal.toLong()
            val mod10 = i % 10L
            val mod100 = i % 100L
            return when {
                mod10 == 1L && mod100 != 11L -> PluralCategory.ONE
                mod10 in 2L..4L && mod100 !in 12L..14L -> PluralCategory.FEW
                else -> PluralCategory.MANY
            }
        }
        if (langCode == "fr") {
            val absVal = abs(value)
            return if (absVal >= 0.0 && absVal < 2.0) PluralCategory.ONE else PluralCategory.OTHER
        }
        return if (value == 1.0) PluralCategory.ONE else PluralCategory.OTHER
    }

    private fun toDoubleOrNull(raw: Any): Double? = when (raw) {
        is Int -> raw.toDouble()
        is Long -> raw.toDouble()
        is Number -> raw.toDouble()
        else -> raw.toString().toDoubleOrNull()
    }

    private sealed interface TemplatePart {
        data class Literal(val text: String) : TemplatePart
        data class Var(val key: String, val raw: String) : TemplatePart
        data class Plural2(val key: String, val one: String, val other: String, val raw: String) : TemplatePart
        data class Plural4(
            val key: String,
            val one: String,
            val few: String,
            val many: String,
            val other: String,
            val raw: String,
        ) : TemplatePart
    }

    private class CompiledTemplate(val parts: Array<TemplatePart>?, val extraLenHint: Int)
    private const val MAX_TEMPLATE_CACHE = 4096
    private val templateCache = ConcurrentHashMap<String, CompiledTemplate>(256)

    private fun isIdentChar(ch: Char): Boolean =
        (ch in 'A'..'Z') || (ch in 'a'..'z') || (ch in '0'..'9') || ch == '_'

    private fun compileTemplate(src: String): CompiledTemplate {
        val openFirst = src.indexOf('{')
        if (openFirst < 0) return CompiledTemplate(null, 0)
        val n = src.length
        val parts = ArrayList<TemplatePart>(6)
        var litStart = 0
        var i = openFirst
        var varSlots = 0
        while (i < n) {
            val open = src.indexOf('{', i)
            if (open < 0) break
            var close = -1
            var j = open + 1
            while (j < n) {
                val c = src[j]
                if (c == '}') { close = j; break }
                if (c == '{') break
                j += 1
            }
            if (close < 0) {
                i = open + 1
                continue
            }
            if (open > litStart) {
                parts.add(TemplatePart.Literal(src.substring(litStart, open)))
            }
            val raw = src.substring(open, close + 1)
            val pipe1 = src.indexOf('|', open + 1)
            if (pipe1 in (open + 1) until close) {
                var validKey = pipe1 > open + 1
                var k = open + 1
                while (validKey && k < pipe1) {
                    if (!isIdentChar(src[k])) validKey = false
                    k += 1
                }
                if (validKey) {
                    val forms = src.substring(pipe1 + 1, close).split('|')
                    val pluralPart: TemplatePart? = when (forms.size) {
                        2 -> TemplatePart.Plural2(
                            key = src.substring(open + 1, pipe1),
                            one = forms[0],
                            other = forms[1],
                            raw = raw,
                        )
                        4 -> TemplatePart.Plural4(
                            key = src.substring(open + 1, pipe1),
                            one = forms[0],
                            few = forms[1],
                            many = forms[2],
                            other = forms[3],
                            raw = raw,
                        )
                        else -> null
                    }
                    if (pluralPart != null) {
                        parts.add(pluralPart)
                        varSlots += 1
                        litStart = close + 1
                        i = close + 1
                        continue
                    }
                }
            }
            val key = src.substring(open + 1, close)
            parts.add(TemplatePart.Var(key, raw))
            varSlots += 1
            litStart = close + 1
            i = close + 1
        }
        if (varSlots == 0) return CompiledTemplate(null, 0)
        if (litStart < n) {
            parts.add(TemplatePart.Literal(src.substring(litStart, n)))
        }
        return CompiledTemplate(parts.toTypedArray(), varSlots * 8)
    }

    private fun getCompiled(src: String): CompiledTemplate {
        templateCache[src]?.let { return it }
        val compiled = compileTemplate(src)
        if (templateCache.size >= MAX_TEMPLATE_CACHE) {
            templateCache.clear()
        }
        templateCache[src] = compiled
        return compiled
    }

    fun t(key: String, vars: Map<String, Any> = emptyMap()): String {
        val locale = activeLocale
        val activeLang = locale.lang
        val s = locale.dict[key] ?: enStrings[key] ?: zhStrings[key] ?: key
        if (vars.isEmpty()) return s
        val compiled = getCompiled(s)
        val parts = compiled.parts ?: return s
        val sb = StringBuilder(s.length + compiled.extraLenHint)
        for (part in parts) {
            when (part) {
                is TemplatePart.Literal -> sb.append(part.text)
                is TemplatePart.Var -> {
                    val v = vars[part.key]
                    if (v != null) sb.append(v) else sb.append(part.raw)
                }
                is TemplatePart.Plural2 -> {
                    val raw = vars[part.key]
                    if (raw == null) {
                        sb.append(part.raw)
                    } else {
                        val cat = pluralCategory(toDoubleOrNull(raw), activeLang)
                        sb.append(if (cat == PluralCategory.ONE) part.one else part.other)
                    }
                }
                is TemplatePart.Plural4 -> {
                    val raw = vars[part.key]
                    if (raw == null) {
                        sb.append(part.raw)
                    } else {
                        when (pluralCategory(toDoubleOrNull(raw), activeLang)) {
                            PluralCategory.ONE -> sb.append(part.one)
                            PluralCategory.FEW -> sb.append(part.few)
                            PluralCategory.MANY -> sb.append(part.many)
                            PluralCategory.OTHER -> sb.append(part.other)
                        }
                    }
                }
            }
        }
        return sb.toString()
    }
}
