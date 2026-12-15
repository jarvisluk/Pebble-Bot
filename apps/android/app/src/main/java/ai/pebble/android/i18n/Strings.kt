package ai.pebble.android.i18n

import java.util.Locale

object L {
    @Volatile
    var lang: String = systemLang

    val systemLang: String
        get() = if (Locale.getDefault().language.lowercase().startsWith("zh")) "zh-CN" else "en"

    private val pluralPattern = Regex("\\{([A-Za-z0-9_]+)\\|([^|{}]*)\\|([^|{}]*)\\}")

    fun t(key: String, vars: Map<String, Any> = emptyMap()): String {
        var s = (if (lang == "en") enStrings[key] else zhStrings[key]) ?: zhStrings[key] ?: key
        if (vars.isNotEmpty()) {
            if (s.contains('|')) {
                s = pluralPattern.replace(s) { m ->
                    val raw = vars[m.groupValues[1]] ?: return@replace m.value
                    val isOne = when (raw) {
                        is Number -> raw.toDouble() == 1.0
                        else -> raw.toString().toDoubleOrNull() == 1.0
                    }
                    if (isOne) m.groupValues[2] else m.groupValues[3]
                }
            }
            for ((k, v) in vars) {
                s = s.replace("{$k}", v.toString())
            }
        }
        return s
    }
}
