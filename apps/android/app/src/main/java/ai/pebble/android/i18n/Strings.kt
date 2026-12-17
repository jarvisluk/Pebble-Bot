package ai.pebble.android.i18n
import java.util.Locale
import java.util.concurrent.ConcurrentHashMap
object L {
    @Volatile var lang: String = systemLang
    val systemLang: String
        get() = if (Locale.getDefault().language.lowercase().startsWith("zh")) "zh-CN" else "en"
    private sealed interface TemplatePart {
        data class Literal(val text: String) : TemplatePart
        data class Var(val key: String, val raw: String) : TemplatePart
        data class Plural(val key: String, val one: String, val other: String, val raw: String) : TemplatePart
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
                val pipe2 = src.indexOf('|', pipe1 + 1)
                val pipe3 = if (pipe2 in (pipe1 + 1) until close) src.indexOf('|', pipe2 + 1) else -1
                if (pipe2 in (pipe1 + 1) until close && (pipe3 < 0 || pipe3 > close)) {
                    var validKey = pipe1 > open + 1
                    var k = open + 1
                    while (validKey && k < pipe1) {
                        if (!isIdentChar(src[k])) validKey = false
                        k += 1
                    }
                    if (validKey) {
                        parts.add(
                            TemplatePart.Plural(
                                key = src.substring(open + 1, pipe1),
                                one = src.substring(pipe1 + 1, pipe2),
                                other = src.substring(pipe2 + 1, close),
                                raw = raw,
                            ),
                        )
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
        val s = (if (lang == "en") enStrings[key] else zhStrings[key]) ?: zhStrings[key] ?: key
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
                is TemplatePart.Plural -> {
                    val raw = vars[part.key]
                    if (raw == null) {
                        sb.append(part.raw)
                    } else {
                        val isOne = when (raw) {
                            is Int -> raw == 1
                            is Long -> raw == 1L
                            is Number -> raw.toDouble() == 1.0
                            else -> raw.toString().toDoubleOrNull() == 1.0
                        }
                        sb.append(if (isOne) part.one else part.other)
                    }
                }
            }
        }
        return sb.toString()
    }
}
