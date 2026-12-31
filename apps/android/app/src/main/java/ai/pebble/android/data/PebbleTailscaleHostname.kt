package ai.pebble.android.data

import android.content.Context
import android.os.Build
import android.provider.Settings
import java.text.Normalizer

object PebbleTailscaleHostname {
    const val MAX_LENGTH = 63
    const val DEFAULT_PREFIX = "pebble"
    const val DEFAULT_FALLBACK = "pebble-android"

    private val genericNames = setOf(
        "",
        "android",
        "phone",
        "tablet",
        "device",
        "mobile",
        "generic",
        "emulator",
        "sdk",
        "localhost",
        "localhost-localdomain",
        "localdomain",
        "ip6-localhost",
        "ip6-loopback",
        "127-0-0-1",
        "unknown",
    )

    private val combiningMarksRegex = Regex("\\p{InCombiningDiacriticalMarks}+")

    fun resolve(context: Context): String {
        val deviceName = runCatching {
            Settings.Global.getString(context.contentResolver, Settings.Global.DEVICE_NAME)
        }.getOrNull()
        return build(
            deviceName = deviceName,
            manufacturer = Build.MANUFACTURER,
            model = Build.MODEL,
        )
    }

    fun build(deviceName: String?, manufacturer: String?, model: String?): String {
        val modelSlug = buildModelSlug(manufacturer = manufacturer, model = model)
        val trimmedName = trimLocalDomainSuffix(deviceName.orEmpty())
        if (trimmedName.isEmpty()) {
            return finalizeWithPrefix(modelSlug)
        }

        val cleanedPossessive = stripPossessiveSuffix(trimmedName)
        val decomposed = Normalizer.normalize(cleanedPossessive, Normalizer.Form.NFD)
        val withoutDiacritics = combiningMarksRegex.replace(decomposed, "")
        val hasLostNonAscii = withoutDiacritics.any { ch -> ch.code > 0x7F && !ch.isWhitespace() }
        val candidateSlug = sanitizeDNSLabel(withoutDiacritics)

        if (!hasLostNonAscii) {
            return if (candidateSlug.isNotEmpty() && !isGenericOrPlaceholder(candidateSlug)) {
                finalizeWithPrefix(candidateSlug)
            } else {
                finalizeWithPrefix(modelSlug)
            }
        }

        val baseSlug = if (candidateSlug.isNotEmpty() && !isGenericOrPlaceholder(candidateSlug)) {
            candidateSlug
        } else {
            modelSlug
        }
        val suffix = stableShortHash(trimmedName)
        return finalizeWithPrefixAndSuffix(baseSlug, suffix)
    }

    fun normalizeExplicit(raw: String?, fallback: String = DEFAULT_FALLBACK): String {
        val cleaned = trimLocalDomainSuffix(raw.orEmpty())
        val slug = truncateDNSLabel(sanitizeDNSLabel(cleaned), MAX_LENGTH)
        if (isPlaceholderLabel(slug)) {
            return fallback
        }
        return slug
    }

    fun sanitizeDNSLabel(raw: String): String {
        val lower = raw.trim().lowercase()
        val sb = StringBuilder(minOf(lower.length, MAX_LENGTH))
        var prevDash = false
        for (ch in lower) {
            if ((ch in 'a'..'z') || (ch in '0'..'9')) {
                sb.append(ch)
                prevDash = false
            } else if (!prevDash && sb.isNotEmpty()) {
                sb.append('-')
                prevDash = true
            }
        }
        while (sb.isNotEmpty() && sb[sb.length - 1] == '-') {
            sb.setLength(sb.length - 1)
        }
        return sb.toString()
    }

    fun stableShortHash(raw: String): String {
        var hash = 0x811c9dc5u
        for (b in raw.toByteArray(Charsets.UTF_8)) {
            hash = hash xor (b.toUInt() and 0xFFu)
            hash *= 0x01000193u
        }
        return (hash and 0xFFFFu).toString(16).padStart(4, '0')
    }

    private fun buildModelSlug(manufacturer: String?, model: String?): String {
        val cleanModel = trimLocalDomainSuffix(model.orEmpty())
        val cleanMfg = trimLocalDomainSuffix(manufacturer.orEmpty())
        val modelSlug = sanitizeDNSLabel(stripDiacritics(cleanModel))
        val mfgSlug = sanitizeDNSLabel(stripDiacritics(cleanMfg))

        if (modelSlug.isNotEmpty() && !isGenericOrPlaceholder(modelSlug)) {
            val modelLooksLikeBareCode = !cleanModel.contains(' ') &&
                mfgSlug.isNotEmpty() &&
                !isGenericOrPlaceholder(mfgSlug) &&
                !modelSlug.startsWith(mfgSlug)
            if (modelLooksLikeBareCode) {
                return sanitizeDNSLabel("$mfgSlug-$modelSlug")
            }
            return modelSlug
        }
        if (mfgSlug.isNotEmpty() && !isGenericOrPlaceholder(mfgSlug)) {
            return mfgSlug
        }
        return "android"
    }

    private fun finalizeWithPrefix(slug: String): String {
        val cleaned = sanitizeDNSLabel(slug)
        if (isPlaceholderLabel(cleaned)) return DEFAULT_FALLBACK
        val prefixed = if (cleaned == DEFAULT_PREFIX || cleaned.startsWith("$DEFAULT_PREFIX-")) {
            cleaned
        } else {
            "$DEFAULT_PREFIX-$cleaned"
        }
        val truncated = truncateDNSLabel(prefixed, MAX_LENGTH)
        return if (isPlaceholderLabel(truncated)) DEFAULT_FALLBACK else truncated
    }

    private fun finalizeWithPrefixAndSuffix(baseSlug: String, suffix: String): String {
        val cleanedBase = sanitizeDNSLabel(baseSlug).ifEmpty { "android" }
        val prefixedBase = if (cleanedBase == DEFAULT_PREFIX || cleanedBase.startsWith("$DEFAULT_PREFIX-")) {
            cleanedBase
        } else {
            "$DEFAULT_PREFIX-$cleanedBase"
        }
        val maxBaseLen = (MAX_LENGTH - suffix.length - 1).coerceAtLeast(1)
        val trimmedBase = truncateDNSLabel(prefixedBase, maxBaseLen)
        val combined = "$trimmedBase-$suffix"
        val truncated = truncateDNSLabel(combined, MAX_LENGTH)
        return if (isPlaceholderLabel(truncated)) DEFAULT_FALLBACK else truncated
    }

    private fun stripDiacritics(raw: String): String {
        val decomposed = Normalizer.normalize(raw, Normalizer.Form.NFD)
        return combiningMarksRegex.replace(decomposed, "")
    }

    private fun stripPossessiveSuffix(raw: String): String {
        var out = raw
        for (ap in listOf("'", "\u2019")) {
            out = out.replace("${ap}s ", " ", ignoreCase = true)
            if (out.lowercase().endsWith("${ap}s")) {
                out = out.dropLast(2)
            }
            out = out.replace(ap, "")
        }
        return out
    }

    private fun trimLocalDomainSuffix(raw: String): String {
        val trimmed = raw.trim()
        val lower = trimmed.lowercase()
        for (suf in listOf(".localdomain", ".local")) {
            if (lower.endsWith(suf)) {
                return trimmed.dropLast(suf.length)
            }
        }
        return trimmed
    }

    private fun truncateDNSLabel(label: String, maxLen: Int): String {
        if (label.length <= maxLen) return label
        return label.substring(0, maxLen).trimEnd('-')
    }

    private fun isPlaceholderLabel(label: String): Boolean {
        if (label.isEmpty()) return true
        return when (label) {
            "localhost", "localhost-localdomain", "localdomain", "ip6-localhost", "ip6-loopback", "127-0-0-1", "unknown" -> true
            else -> label.endsWith("-localhost")
        }
    }

    private fun isGenericOrPlaceholder(label: String): Boolean =
        isPlaceholderLabel(label) || label in genericNames
}
