package ai.pebble.android.data
import ai.pebble.android.i18n.L; import androidx.compose.runtime.Immutable; import java.time.Duration; import java.time.Instant; import java.time.LocalDate; import java.time.ZoneId; import java.time.format.DateTimeFormatter; import java.util.Locale; import kotlin.math.roundToInt
enum class ConnState { IDLE, CONNECTING, CONNECTED, UNAUTHORIZED, ERROR }
enum class BotSortMode(val raw: String) { RECENT("recent"), MANUAL("manual") }
fun resolveDefaultModel(g: String, h: String, defaultHarness: String = ""): String { if (g.isEmpty()) return ""; val hh = h.trim(); if (g.contains("/")) { return if (hh.isEmpty() || hh == "opencode" || hh == "pi") g else "" }; val dh = defaultHarness.trim(); if (dh.isNotEmpty() && hh.isNotEmpty() && dh != hh) return ""; return g }
internal fun stripModelDateSuffix(s: String): String {
    val n = s.length
    if (n < 9 || s[n - 9] != '-') return s
    for (i in (n - 8) until n) {
        val c = s[i]
        if (c < '0' || c > '9') return s
    }
    return s.substring(0, n - 9)
}
fun resolveExplicitBotHarness(bot: BotStatus?): String {
    if (bot == null || bot.harnessInherited == true) return ""
    return fastTrim(bot.harness.orEmpty())
}
fun resolveEffectiveBotHarness(bot: BotStatus?, settings: SettingsData?): String {
    if (bot == null) return fastTrim(settings?.defaultHarness.orEmpty())
    val explicit = resolveExplicitBotHarness(bot)
    if (explicit.isNotEmpty()) return explicit
    return fastTrim(settings?.defaultHarness.orEmpty()).ifEmpty { fastTrim(bot.harness.orEmpty()) }
}
fun isBotCustomHarness(bot: BotStatus?, settings: SettingsData?): Boolean {
    if (bot == null) return false
    if (bot.harnessInherited != null) return !bot.harnessInherited
    val h = fastTrim(bot.harness.orEmpty())
    val dh = fastTrim(settings?.defaultHarness.orEmpty())
    return h.isNotEmpty() && dh.isNotEmpty() && h != dh
}
fun isBotOverridingGlobalEngineOrModel(bot: BotStatus?, settings: SettingsData?): Boolean {
    if (bot == null) return false
    val customModel = bot.modelInherited != true && fastTrim(bot.model.orEmpty()).isNotEmpty()
    return isBotCustomHarness(bot, settings) || customModel
}
data class GlobalDefaultModelPatch(
    val defaultHarness: String,
    val defaultModel: String,
    val defaultModelsPatch: Map<String, String>,
)
fun buildGlobalDefaultModelPatch(harnessId: String, modelId: String): GlobalDefaultModelPatch {
    val h = fastTrim(harnessId)
    val m = fastTrim(modelId)
    return GlobalDefaultModelPatch(
        defaultHarness = h,
        defaultModel = m,
        defaultModelsPatch = if (h.isNotEmpty()) mapOf(h to m) else emptyMap(),
    )
}
fun formatFollowGlobalSummary(
    settings: SettingsData?,
    models: Map<String, List<String>> = emptyMap(),
    modelNames: Map<String, Map<String, String>> = emptyMap(),
    t: (String) -> String = { L.t(it) },
): String {
    val dh = fastTrim(settings?.defaultHarness.orEmpty())
        .ifEmpty { settings?.harnesses.orEmpty().firstOrNull { it.isAvailableInMesh }?.id.orEmpty().trim() }
    if (dh.isEmpty()) return ""
    val hInfo = settings?.harnesses.orEmpty().firstOrNull { it.id == dh }
    val hLabel = fastTrim(hInfo?.title.orEmpty()).ifEmpty { dh }
    val defModel = resolveHarnessDefaultModel(dh, settings)
    if (defModel.isEmpty()) return hLabel
    val mSummary = formatCompactModelSummary(defModel, models[dh], modelNames[dh], fallback = defModel, t = t)
    return if (mSummary.isNotEmpty()) "$hLabel · $mSummary" else hLabel
}
fun resolveHarnessDefaultModel(harness: String, settings: SettingsData?): String { val h = harness.trim(); val perHarness = if (h.isNotEmpty()) settings?.defaultModels?.get(h).orEmpty().trim() else ""; if (perHarness.isNotEmpty()) return perHarness; val global = resolveDefaultModel(settings?.defaultModel.orEmpty().trim(), h, settings?.defaultHarness.orEmpty().trim()); if (global.isNotEmpty()) return global; val harnessInfo = if (h.isNotEmpty()) settings?.harnesses?.firstOrNull { it.id == h } else null; return harnessInfo?.defaultModel.orEmpty().trim() }
fun resolveEffectiveBotModel(bot: BotStatus?, settings: SettingsData?): String {
    if (bot == null) return ""
    val explicit = if (bot.modelInherited == true) "" else fastTrim(bot.model.orEmpty())
    if (explicit.isNotEmpty()) return explicit
    val harness = resolveEffectiveBotHarness(bot, settings)
    val fromSettings = resolveHarnessDefaultModel(harness, settings)
    if (fromSettings.isNotEmpty()) return fromSettings
    return fastTrim(bot.model.orEmpty())
}
fun resolveEffectiveHarnessDefaultModel(harness: String, settings: SettingsData?, fallbackModel: String = ""): String {
    val harnessDef = resolveHarnessDefaultModel(harness, settings)
    if (harnessDef.isNotEmpty()) return harnessDef
    return fallbackModel.trim()
}
fun resolveActiveThinkingMatch(
    draftHarness: String,
    draftModel: String,
    orderedHarnesses: List<HarnessInfo>,
    allowDefault: Boolean,
    unifiedHarnessMode: Boolean,
    defaultModelRaw: String,
    settings: SettingsData?,
    catalogIndexFor: (String) -> ModelCatalogIndex,
): MatchedModelVariant? {
    val cleanHarness = fastTrim(draftHarness)
    val cleanModel = fastTrim(draftModel)
    val target = when {
        cleanModel.isNotEmpty() -> cleanModel
        allowDefault && unifiedHarnessMode && cleanHarness.isNotEmpty() ->
            resolveHarnessDefaultModel(cleanHarness, settings).ifEmpty { fastTrim(defaultModelRaw) }
        allowDefault -> fastTrim(defaultModelRaw)
        else -> ""
    }
    if (target.isEmpty()) return null
    if (cleanHarness.isNotEmpty()) {
        val hit = catalogIndexFor(cleanHarness).match(target)
        if (hit != null) return if (hit.group.hasVariants) hit else null
        if (unifiedHarnessMode) return null
    }
    for (i in 0 until orderedHarnesses.size) {
        val h = orderedHarnesses[i]
        if (h.id == cleanHarness) continue
        val hit = catalogIndexFor(h.id).match(target)
        if (hit != null && hit.group.hasVariants) return hit
    }
    return null
}
fun formatCompactModelName(rawModel: String, fallback: String): String { val trimmed = fastTrim(rawModel); if (trimmed.isEmpty()) return fallback; val slashIdx = trimmed.lastIndexOf('/'); val withoutProvider = if (slashIdx >= 0) { fastTrim(trimmed.substring(slashIdx + 1)).ifEmpty { trimmed } } else { trimmed }; val stripped = fastTrim(stripModelDateSuffix(withoutProvider)); return stripped.ifEmpty { fallback } }
enum class ModelLogoVendor {
    GOOGLE,
    ANTHROPIC,
    OPENAI,
    DEEPSEEK,
    XAI,
    QWEN,
    KIMI,
    GLM,
    MINIMAX,
    META,
    MISTRAL,
}
private class ModelVendorPrefixSpec(
    val vendor: ModelLogoVendor,
    val routeTokens: List<String>,
    val prefixes: List<String>,
)
private val HARNESS_LOGO_VENDORS: Map<String, ModelLogoVendor> = mapOf(
    "agy" to ModelLogoVendor.GOOGLE,
    "claude" to ModelLogoVendor.ANTHROPIC,
    "codex" to ModelLogoVendor.OPENAI,
    "dsh" to ModelLogoVendor.DEEPSEEK,
    "grok" to ModelLogoVendor.XAI,
)
private val MODEL_VENDOR_PREFIX_SPECS: List<ModelVendorPrefixSpec> = listOf(
    ModelVendorPrefixSpec(ModelLogoVendor.GOOGLE, listOf("google", "google-ai", "google-vertex", "vertex", "gemini", "antigravity", "agy"), listOf("google ai", "google", "gemini")),
    ModelVendorPrefixSpec(ModelLogoVendor.ANTHROPIC, listOf("anthropic", "claude"), listOf("anthropic", "claude")),
    ModelVendorPrefixSpec(ModelLogoVendor.OPENAI, listOf("openai", "chatgpt", "codex"), listOf("openai", "chatgpt")),
    ModelVendorPrefixSpec(ModelLogoVendor.DEEPSEEK, listOf("deepseek", "deepseek-ai", "dsh"), listOf("deepseek ai", "deepseek")),
    ModelVendorPrefixSpec(ModelLogoVendor.XAI, listOf("xai", "x-ai", "grok"), listOf("xai", "x-ai", "grok")),
    ModelVendorPrefixSpec(ModelLogoVendor.QWEN, listOf("qwen", "alibaba", "dashscope", "aliyun"), listOf("alibaba", "qwen")),
    ModelVendorPrefixSpec(ModelLogoVendor.KIMI, listOf("kimi", "moonshot", "moonshotai", "moonshot-ai"), listOf("moonshotai", "moonshot ai", "moonshot", "kimi")),
    ModelVendorPrefixSpec(ModelLogoVendor.GLM, listOf("glm", "zhipu", "zhipuai", "z-ai", "zai", "bigmodel"), listOf("zhipuai", "zhipu ai", "zhipu", "z.ai", "z-ai", "glm")),
    ModelVendorPrefixSpec(ModelLogoVendor.MINIMAX, listOf("minimax", "minimax-ai"), listOf("minimax ai", "minimax")),
    ModelVendorPrefixSpec(ModelLogoVendor.META, listOf("meta", "meta-llama", "llama"), listOf("meta", "llama")),
    ModelVendorPrefixSpec(ModelLogoVendor.MISTRAL, listOf("mistral", "mistralai"), listOf("mistralai", "mistral ai", "mistral")),
)
private val MODEL_VENDOR_SPEC_BY_ID: Map<ModelLogoVendor, ModelVendorPrefixSpec> = MODEL_VENDOR_PREFIX_SPECS.associateBy { it.vendor }
fun resolveHarnessLogoVendor(harnessId: String?): ModelLogoVendor? {
    val key = asciiLowercase(fastTrim(harnessId.orEmpty()))
    if (key.isEmpty()) return null
    return HARNESS_LOGO_VENDORS[key]
}
private fun isModelPrefixSeparator(c: Char): Boolean = c == ' ' || c == '-' || c == '_' || c == ':' || c == '/'
private fun isSafeCompactModelRemainder(candidate: String): Boolean {
    var core = fastTrim(candidate)
    if (core.isEmpty()) return false
    while (core.endsWith(')')) {
        val openIdx = core.lastIndexOf('(')
        if (openIdx < 0) break
        core = fastTrim(core.substring(0, openIdx))
    }
    if (core.isEmpty()) return false
    var letters = 0
    var digits = 0
    var hasDigitDotDigit = false
    val len = core.length
    for (i in 0 until len) {
        val c = core[i]
        when {
            c in 'A'..'Z' || c in 'a'..'z' -> letters += 1
            c in '0'..'9' -> digits += 1
            c == '.' && i > 0 && i + 1 < len -> {
                if (core[i - 1] in '0'..'9' && core[i + 1] in '0'..'9') {
                    hasDigitDotDigit = true
                }
            }
            c.code >= 0x80 && c.isLetter() -> letters += 1
        }
    }
    if (letters + digits < 2) return false
    if (letters == 0) return hasDigitDotDigit
    return true
}
private fun matchModelPrefixAtStart(text: String, lower: String, prefix: String): String? {
    val pLen = prefix.length
    if (text.length < pLen || !lower.startsWith(prefix)) return null
    if (text.length == pLen) return ""
    val nextChar = text[pLen]
    if (!isModelPrefixSeparator(nextChar) && nextChar !in '0'..'9') return null
    var idx = pLen
    while (idx < text.length && isModelPrefixSeparator(text[idx])) {
        idx += 1
    }
    return fastTrim(text.substring(idx))
}
private fun findModelVendorByRouteSegments(
    segments: List<String>,
    restrictedSpec: ModelVendorPrefixSpec?,
): ModelVendorPrefixSpec? {
    val candidates = if (restrictedSpec != null) listOf(restrictedSpec) else MODEL_VENDOR_PREFIX_SPECS
    for (i in 0 until candidates.size) {
        val spec = candidates[i]
        for (j in 0 until segments.size) {
            if (segments[j] in spec.routeTokens) return spec
        }
    }
    return null
}
private fun findModelVendorByLabelPrefix(
    text: String,
    restrictedSpec: ModelVendorPrefixSpec?,
): ModelVendorPrefixSpec? {
    val lower = asciiLowercase(text)
    val candidates = if (restrictedSpec != null) listOf(restrictedSpec) else MODEL_VENDOR_PREFIX_SPECS
    for (i in 0 until candidates.size) {
        val spec = candidates[i]
        for (j in 0 until spec.prefixes.size) {
            if (matchModelPrefixAtStart(text, lower, spec.prefixes[j]) != null) return spec
        }
    }
    return null
}
fun formatCompactModelLabelWithLogo(rawOrLabel: String?, harnessId: String?): String {
    val vendor = resolveHarnessLogoVendor(harnessId) ?: return fastTrim(rawOrLabel.orEmpty())
    return formatCompactModelLabelWithLogo(rawOrLabel, hasVendorLogo = true, logoVendor = vendor)
}
fun formatCompactModelLabelWithLogo(
    rawOrLabel: String?,
    hasVendorLogo: Boolean,
    logoVendor: ModelLogoVendor? = null,
): String {
    val trimmed = fastTrim(rawOrLabel.orEmpty())
    if (trimmed.isEmpty()) return ""
    var activeSpec: ModelVendorPrefixSpec? = logoVendor?.let { MODEL_VENDOR_SPEC_BY_ID[it] }
    val allowed = if (logoVendor != null) activeSpec != null else hasVendorLogo
    if (!allowed) return trimmed

    var current = trimmed
    if (current.contains('/')) {
        val (prefix, tail) = splitModelRoutePrefix(current)
        if (prefix.isNotEmpty() && tail.isNotEmpty()) {
            val segments = prefix.split('/').map { asciiLowercase(fastTrim(it)) }.filter { it.isNotEmpty() }
            val matched = findModelVendorByRouteSegments(segments, activeSpec) ?: findModelVendorByLabelPrefix(tail, activeSpec)
            if (matched != null) {
                activeSpec = matched
                val normalizedTail = if (tail.contains(' ')) tail else humanizeModelSlug(tail)
                if (isSafeCompactModelRemainder(normalizedTail)) {
                    current = normalizedTail
                }
            }
        }
    }

    for (pass in 0 until 3) {
        val lower = asciiLowercase(current)
        val candidates = if (activeSpec != null) listOf(activeSpec) else MODEL_VENDOR_PREFIX_SPECS
        var stripped = false
        for (i in 0 until candidates.size) {
            val spec = candidates[i]
            for (j in 0 until spec.prefixes.size) {
                val remainder = matchModelPrefixAtStart(current, lower, spec.prefixes[j]) ?: continue
                if (isSafeCompactModelRemainder(remainder)) {
                    activeSpec = spec
                    current = remainder
                    stripped = true
                }
                break
            }
            if (stripped) break
        }
        if (!stripped) break
    }
    return current
}
val THINKING_LEVEL_ORDER = listOf("off", "minimal", "low", "medium", "high", "xhigh", "max"); private val THINKING_LEVEL_DEFAULT_PREFERENCE = listOf("high", "medium", "low", "xhigh", "max", "minimal", "off")
@Immutable data class ModelVariant(val level: String, val modelId: String)
@Immutable data class GroupedModel(val id: String, val hasVariants: Boolean, val variants: List<ModelVariant>, val defaultModelId: String)
@Immutable data class MatchedModelVariant(val group: GroupedModel, val variant: ModelVariant)
@Immutable data class CompactModelDisplay(val label: String, val thinkingLevel: String?)
@Immutable data class ModelCatalogRow(val group: GroupedModel, val displayName: String, val routePrefix: String, val searchHaystack: String)
@Immutable class ModelCatalogIndex(
    val groups: List<GroupedModel>,
    val rows: List<ModelCatalogRow>,
    val byModelId: Map<String, MatchedModelVariant>,
    val groupIdByModelId: Map<String, String>,
    val exactLowerNames: Set<String>,
    val compactDisplayByModelId: Map<String, CompactModelDisplay> = emptyMap(),
) {
    companion object {
        val EMPTY = ModelCatalogIndex(emptyList(), emptyList(), emptyMap(), emptyMap(), emptySet(), emptyMap())
    }
    fun match(rawModel: String?): MatchedModelVariant? {
        if (rawModel.isNullOrEmpty() || byModelId.isEmpty()) return null
        val target = fastTrim(rawModel)
        if (target.isEmpty()) return null
        return byModelId[target]
    }
    fun selectedGroupId(rawModel: String?): String? {
        if (rawModel.isNullOrEmpty()) return null
        val target = fastTrim(rawModel)
        if (target.isEmpty()) return null
        return groupIdByModelId[target] ?: target
    }
    fun matchesExact(lowerQuery: String): Boolean {
        if (lowerQuery.isEmpty() || exactLowerNames.isEmpty()) return false
        return lowerQuery in exactLowerNames
    }
    fun filterRows(lowerQuery: String): List<ModelCatalogRow> {
        if (lowerQuery.isEmpty() || rows.isEmpty()) return rows
        val out = ArrayList<ModelCatalogRow>()
        for (i in 0 until rows.size) {
            val row = rows[i]
            if (row.searchHaystack.contains(lowerQuery)) out.add(row)
        }
        return out
    }
}
private fun fastTrim(s: String): String {
    val len = s.length
    if (len == 0) return s
    if (s[0] > ' ' && s[len - 1] > ' ') return s
    return s.trim()
}
internal fun asciiLowercase(s: String): String {
    val len = s.length
    var i = 0
    while (i < len) {
        val c = s[i]
        if (c >= '\u0080') return s.lowercase(Locale.ROOT)
        if (c in 'A'..'Z') {
            val chars = CharArray(len)
            s.toCharArray(chars, 0, 0, i)
            chars[i] = (c.code + 32).toChar()
            var j = i + 1
            while (j < len) {
                val cj = s[j]
                if (cj >= '\u0080') return s.lowercase(Locale.ROOT)
                chars[j] = if (cj in 'A'..'Z') (cj.code + 32).toChar() else cj
                j += 1
            }
            return String(chars)
        }
        i += 1
    }
    return s
}
private const val FAST_CACHE_SLOTS = 16
private class GroupedCacheSlot(
    val modelsRef: java.lang.ref.WeakReference<List<String>>,
    val value: List<GroupedModel>,
)
private class CatalogCacheSlot(
    val modelsRef: java.lang.ref.WeakReference<List<String>>,
    val namesRef: java.lang.ref.WeakReference<Map<String, String>>,
    val value: ModelCatalogIndex,
)
private val groupedFastSlots = java.util.concurrent.atomic.AtomicReferenceArray<GroupedCacheSlot?>(FAST_CACHE_SLOTS)
private val groupedFastCursor = java.util.concurrent.atomic.AtomicInteger(0)
private val catalogFastSlots = java.util.concurrent.atomic.AtomicReferenceArray<CatalogCacheSlot?>(FAST_CACHE_SLOTS)
private val catalogFastCursor = java.util.concurrent.atomic.AtomicInteger(0)
private val modelCacheLock = Any()
private val groupedVariantsCache = java.util.WeakHashMap<List<String>, List<GroupedModel>>()
private val catalogIndexCache = java.util.WeakHashMap<List<String>, java.util.WeakHashMap<Map<String, String>, ModelCatalogIndex>>()
private val emptyNamesKey: Map<String, String> = emptyMap()
private fun matchThinkingLevel(s: String, start: Int, len: Int): String? = when (len) {
    3 -> when {
        s.regionMatches(start, "off", 0, 3, ignoreCase = true) -> "off"
        s.regionMatches(start, "low", 0, 3, ignoreCase = true) -> "low"
        s.regionMatches(start, "max", 0, 3, ignoreCase = true) -> "max"
        else -> null
    }
    4 -> if (s.regionMatches(start, "high", 0, 4, ignoreCase = true)) "high" else null
    5 -> if (s.regionMatches(start, "xhigh", 0, 5, ignoreCase = true)) "xhigh" else null
    6 -> if (s.regionMatches(start, "medium", 0, 6, ignoreCase = true)) "medium" else null
    7 -> if (s.regionMatches(start, "minimal", 0, 7, ignoreCase = true)) "minimal" else null
    else -> null
}
private fun findThinkingSeparator(s: String): Int {
    val len = s.length
    val minIdx = maxOf(1, len - 8)
    var i = len - 1
    while (i >= minIdx) {
        val c = s[i]
        if (c == '-' || c == ':') return i
        i -= 1
    }
    return -1
}
fun splitThinkingLevelSuffix(rawModel: String?): Pair<String, String>? {
    if (rawModel.isNullOrEmpty()) return null
    val s = fastTrim(rawModel)
    val len = s.length
    if (len < 5) return null
    val sepIdx = findThinkingSeparator(s)
    if (sepIdx <= 0 || sepIdx >= len - 1 || s[sepIdx - 1] == '/') return null
    val level = matchThinkingLevel(s, sepIdx + 1, len - sepIdx - 1) ?: return null
    return s.substring(0, sepIdx) to level
}
fun groupModelVariants(rawModels: List<String>?): List<GroupedModel> {
    if (rawModels.isNullOrEmpty()) return emptyList()
    for (slotIdx in 0 until FAST_CACHE_SLOTS) {
        val slot = groupedFastSlots.get(slotIdx) ?: continue
        if (slot.modelsRef.get() === rawModels) return slot.value
    }
    synchronized(modelCacheLock) {
        groupedVariantsCache[rawModels]?.let { cached ->
            val pos = groupedFastCursor.getAndIncrement() and (FAST_CACHE_SLOTS - 1)
            groupedFastSlots.set(pos, GroupedCacheSlot(java.lang.ref.WeakReference(rawModels), cached))
            return cached
        }
    }
    val out = groupModelVariantsUncached(rawModels)
    synchronized(modelCacheLock) { groupedVariantsCache[rawModels] = out }
    val pos = groupedFastCursor.getAndIncrement() and (FAST_CACHE_SLOTS - 1)
    groupedFastSlots.set(pos, GroupedCacheSlot(java.lang.ref.WeakReference(rawModels), out))
    return out
}
internal fun groupModelVariantsUncached(rawModels: List<String>?): List<GroupedModel> {
    if (rawModels.isNullOrEmpty()) return emptyList()
    val rawSize = rawModels.size
    val unique = ArrayList<String>(rawSize)
    val seen = HashSet<String>((rawSize * 4) / 3 + 2)
    for (i in 0 until rawSize) {
        val id = fastTrim(rawModels[i])
        if (id.isNotEmpty() && seen.add(id)) unique.add(id)
    }
    val uniqueSize = unique.size
    if (uniqueSize == 0) return emptyList()
    val baseByIdx = arrayOfNulls<String>(uniqueSize)
    val suffixedByBase = HashMap<String, MutableMap<String, String>>(uniqueSize / 2 + 4)
    val firstRawByBase = HashMap<String, String>(uniqueSize / 2 + 4)
    for (i in 0 until uniqueSize) {
        val id = unique[i]
        val len = id.length
        if (len < 5) continue
        val sepIdx = findThinkingSeparator(id)
        if (sepIdx <= 0 || sepIdx >= len - 1 || id[sepIdx - 1] == '/') continue
        val level = matchThinkingLevel(id, sepIdx + 1, len - sepIdx - 1) ?: continue
        val base = id.substring(0, sepIdx)
        baseByIdx[i] = base
        val levelMap = suffixedByBase.getOrPut(base) {
            firstRawByBase[base] = id
            HashMap(8)
        }
        levelMap.putIfAbsent(level, id)
    }
    val mergedBases = HashSet<String>(suffixedByBase.size + 2)
    for ((base, map) in suffixedByBase) {
        if (map.size >= 2) mergedBases.add(base)
    }
    val out = ArrayList<GroupedModel>(uniqueSize)
    val emittedBases = HashSet<String>(mergedBases.size * 2 + 2)
    for (i in 0 until uniqueSize) {
        val id = unique[i]
        val splitBase = baseByIdx[i]
        val mergedBase = when {
            mergedBases.isNotEmpty() && id in mergedBases -> id
            splitBase != null && splitBase in mergedBases -> splitBase
            else -> null
        }
        if (mergedBase != null) {
            if (!emittedBases.add(mergedBase)) continue
            val levelMap = suffixedByBase[mergedBase]!!
            val variants = ArrayList<ModelVariant>(levelMap.size + 1)
            if (mergedBase in seen) {
                variants.add(ModelVariant(level = "", modelId = mergedBase))
            }
            for (j in 0 until THINKING_LEVEL_ORDER.size) {
                val lvl = THINKING_LEVEL_ORDER[j]
                val modelId = levelMap[lvl]
                if (modelId != null) variants.add(ModelVariant(level = lvl, modelId = modelId))
            }
            var defaultId = firstRawByBase[mergedBase] ?: variants.firstOrNull()?.modelId ?: mergedBase
            for (j in 0 until THINKING_LEVEL_DEFAULT_PREFERENCE.size) {
                val hit = levelMap[THINKING_LEVEL_DEFAULT_PREFERENCE[j]]
                if (hit != null) {
                    defaultId = hit
                    break
                }
            }
            out.add(GroupedModel(id = mergedBase, hasVariants = true, variants = variants, defaultModelId = defaultId))
            continue
        }
        out.add(GroupedModel(id = id, hasVariants = false, variants = listOf(ModelVariant(level = "", modelId = id)), defaultModelId = id))
    }
    return out
}
fun getModelCatalogIndex(rawModels: List<String>?, displayNames: Map<String, String>? = null): ModelCatalogIndex {
    if (rawModels.isNullOrEmpty()) return ModelCatalogIndex.EMPTY
    val namesKey = displayNames ?: emptyNamesKey
    for (slotIdx in 0 until FAST_CACHE_SLOTS) {
        val slot = catalogFastSlots.get(slotIdx) ?: continue
        if (slot.modelsRef.get() === rawModels && slot.namesRef.get() === namesKey) return slot.value
    }
    synchronized(modelCacheLock) {
        catalogIndexCache[rawModels]?.get(namesKey)?.let { cached ->
            val pos = catalogFastCursor.getAndIncrement() and (FAST_CACHE_SLOTS - 1)
            catalogFastSlots.set(pos, CatalogCacheSlot(java.lang.ref.WeakReference(rawModels), java.lang.ref.WeakReference(namesKey), cached))
            return cached
        }
    }
    val groups = groupModelVariants(rawModels)
    if (groups.isEmpty()) return ModelCatalogIndex.EMPTY
    val idx = buildModelCatalogIndexUncached(groups, displayNames)
    synchronized(modelCacheLock) {
        catalogIndexCache.getOrPut(rawModels) { java.util.WeakHashMap() }[namesKey] = idx
    }
    val pos = catalogFastCursor.getAndIncrement() and (FAST_CACHE_SLOTS - 1)
    catalogFastSlots.set(pos, CatalogCacheSlot(java.lang.ref.WeakReference(rawModels), java.lang.ref.WeakReference(namesKey), idx))
    return idx
}
internal fun buildModelCatalogIndexUncached(groups: List<GroupedModel>, displayNames: Map<String, String>? = null): ModelCatalogIndex {
    val gSize = groups.size
    if (gSize == 0) return ModelCatalogIndex.EMPTY
    val rows = ArrayList<ModelCatalogRow>(gSize)
    val byModelId = HashMap<String, MatchedModelVariant>(gSize * 3 + 4)
    val groupIdByModelId = HashMap<String, String>(gSize * 3 + 4)
    val exactLowerNames = HashSet<String>(gSize * 4 + 4)
    val compactDisplayByModelId = HashMap<String, CompactModelDisplay>(gSize * 3 + 4)
    val haystackSb = StringBuilder(128)
    for (gi in 0 until gSize) {
        val group = groups[gi]
        val displayName = resolveGroupDisplayName(group, displayNames)
        val routePrefix = splitModelRoutePrefix(group.id).first
        val lowerGroupId = asciiLowercase(group.id)
        val lowerDisplayName = asciiLowercase(displayName)
        exactLowerNames.add(lowerGroupId)
        if (lowerDisplayName.isNotEmpty()) exactLowerNames.add(lowerDisplayName)
        haystackSb.setLength(0)
        haystackSb.append(lowerGroupId).append('\n').append(lowerDisplayName)
        val variants = group.variants
        val singletonDisplay = if (!group.hasVariants && displayName.isNotEmpty()) CompactModelDisplay(displayName, null) else null
        for (vi in 0 until variants.size) {
            val v = variants[vi]
            val lowerVId = if (v.modelId == group.id) lowerGroupId else asciiLowercase(v.modelId)
            if (v.modelId != group.id) {
                haystackSb.append('\n').append(lowerVId)
            }
            exactLowerNames.add(lowerVId)
            byModelId.putIfAbsent(v.modelId, MatchedModelVariant(group, v))
            groupIdByModelId.putIfAbsent(v.modelId, group.id)
            if (group.hasVariants && v.level.isNotEmpty()) {
                if (displayName.isNotEmpty()) {
                    compactDisplayByModelId.putIfAbsent(v.modelId, CompactModelDisplay(displayName, v.level))
                }
            } else if (singletonDisplay != null) {
                compactDisplayByModelId.putIfAbsent(v.modelId, singletonDisplay)
            }
        }
        if (!byModelId.containsKey(group.id)) {
            val def = variants.firstOrNull { it.modelId == group.defaultModelId } ?: variants.first()
            byModelId[group.id] = MatchedModelVariant(group, def)
            if (group.hasVariants && def.level.isNotEmpty() && displayName.isNotEmpty()) {
                compactDisplayByModelId.putIfAbsent(group.id, CompactModelDisplay(displayName, def.level))
            }
        }
        groupIdByModelId.putIfAbsent(group.id, group.id)
        rows.add(ModelCatalogRow(group, displayName, routePrefix, haystackSb.toString()))
    }
    return ModelCatalogIndex(groups, rows, byModelId, groupIdByModelId, exactLowerNames, compactDisplayByModelId)
}
fun findGroupedModel(groups: List<GroupedModel>, rawModel: String?): MatchedModelVariant? { val target = fastTrim(rawModel.orEmpty()); if (target.isEmpty()) return null; for (i in 0 until groups.size) { val group = groups[i]; val variant = group.variants.firstOrNull { it.modelId == target }; if (variant != null) return MatchedModelVariant(group, variant) }; for (i in 0 until groups.size) { val group = groups[i]; if (group.id == target) { val def = group.variants.firstOrNull { it.modelId == group.defaultModelId } ?: group.variants.first(); return MatchedModelVariant(group, def) } }; return null }
fun pickModelVariant(group: GroupedModel, preferredLevel: String?, query: String = ""): String {
    if (!group.hasVariants) return group.defaultModelId
    val q = asciiLowercase(fastTrim(query))
    if (q.isNotEmpty()) {
        val groupHasQuery = asciiLowercase(group.id).contains(q)
        if (!groupHasQuery) {
            var matchedId: String? = null
            var matchCount = 0
            for (i in 0 until group.variants.size) {
                val v = group.variants[i]
                if (asciiLowercase(v.modelId).contains(q)) {
                    matchedId = v.modelId
                    matchCount += 1
                    if (matchCount > 1) break
                }
            }
            if (matchCount == 1 && matchedId != null) return matchedId
        }
    }
    if (!preferredLevel.isNullOrEmpty()) {
        for (i in 0 until group.variants.size) {
            val v = group.variants[i]
            if (v.level == preferredLevel) return v.modelId
        }
    }
    return group.defaultModelId
}
fun splitCompactModelDisplay(rawModel: String?, catalogModels: List<String>?, fallback: String, displayNames: Map<String, String>? = null): CompactModelDisplay {
    val trimmed = fastTrim(rawModel.orEmpty())
    if (trimmed.isEmpty()) return CompactModelDisplay(fallback, null)
    var matchedInCatalog = false
    if (!catalogModels.isNullOrEmpty()) {
        val index = getModelCatalogIndex(catalogModels, displayNames)
        index.compactDisplayByModelId[trimmed]?.let { return it }
        val matched = index.match(trimmed)
        if (matched != null) {
            matchedInCatalog = true
            if (matched.group.hasVariants && matched.variant.level.isNotEmpty()) {
                val label = resolveGroupDisplayName(matched.group, displayNames).ifEmpty { fallback }
                return CompactModelDisplay(label = label, thinkingLevel = matched.variant.level)
            }
            val label = resolveGroupDisplayName(matched.group, displayNames).ifEmpty { fallback }
            return CompactModelDisplay(label = label, thinkingLevel = null)
        }
    }
    if (!matchedInCatalog) {
        val directName = displayNames?.get(trimmed)?.let(::fastTrim).orEmpty()
        val unmatchedSuffix = splitUnmatchedThinkingSuffix(trimmed)
        if (unmatchedSuffix != null) {
            val label = if (directName.isNotEmpty()) {
                stripParenthesizedThinkingLevel(directName)
            } else {
                formatModelDisplayName(unmatchedSuffix.first, displayNames, stripThinking = true)
            }.ifEmpty { fallback }
            return CompactModelDisplay(label = label, thinkingLevel = unmatchedSuffix.second)
        }
        if (directName.isNotEmpty()) {
            val paren = extractParenthesizedThinkingLevel(directName)
            if (paren != null && paren.second != "default") {
                return CompactModelDisplay(label = paren.first.ifEmpty { fallback }, thinkingLevel = paren.second)
            }
        }
    }
    val label = formatModelDisplayName(trimmed, displayNames, stripThinking = false).ifEmpty { fallback }
    return CompactModelDisplay(label, null)
}
fun formatCompactModelSummary(rawModel: String?, catalogModels: List<String>?, displayNames: Map<String, String>? = null, fallback: String = "", t: (String) -> String = { L.t(it) }): String { val split = splitCompactModelDisplay(rawModel, catalogModels, fallback, displayNames); val lvl = split.thinkingLevel; return if (!lvl.isNullOrEmpty()) { "${split.label} · ${formatThinkingLevelLabel(lvl, translate = t)}" } else { split.label } }
data class ResolvedModelCatalog(val catalog: List<String>, val displayNames: Map<String, String>?, val matchedHarnessId: String?)
fun resolveCatalogForModel(rawModel: String?, harness: String?, harnesses: List<HarnessInfo>, models: Map<String, List<String>>, modelNames: Map<String, Map<String, String>>): ResolvedModelCatalog { val h = fastTrim(harness.orEmpty()); if (h.isNotEmpty()) { return ResolvedModelCatalog(catalog = models[h].orEmpty(), displayNames = modelNames[h], matchedHarnessId = h) }; val trimmed = fastTrim(rawModel.orEmpty()); if (trimmed.isNotEmpty()) { for (i in 0 until harnesses.size) { val info = harnesses[i]; val cat = models[info.id].orEmpty(); if (cat.isNotEmpty() && getModelCatalogIndex(cat, modelNames[info.id]).match(trimmed) != null) { return ResolvedModelCatalog(catalog = cat, displayNames = modelNames[info.id], matchedHarnessId = info.id) } } }; val first = harnesses.firstOrNull(); return if (first != null) { ResolvedModelCatalog(catalog = models[first.id].orEmpty(), displayNames = modelNames[first.id], matchedHarnessId = first.id) } else { ResolvedModelCatalog(emptyList(), null, null) } }
private val modelBrandTokens = mapOf("gpt" to "GPT", "oss" to "OSS", "glm" to "GLM", "deepseek" to "DeepSeek", "minimax" to "MiniMax", "chatgpt" to "ChatGPT", "openai" to "OpenAI", "ai" to "AI", "it" to "IT", "vl" to "VL", "o1" to "o1", "o3" to "o3", "o4" to "o4", "xhigh" to "Extra")
private val THINKING_OPTION_ID_SET = setOf("effort", "reasoningeffort", "reasoning_effort", "thought_level", "thinking", "thinking_level", "variant")
private val THINKING_OPTION_PREFERRED_KEYS = arrayOf("effort", "thought_level", "reasoning_effort", "reasoningeffort", "thinking_level", "thinking", "variant")

fun isThinkingOptionIdCanonical(id: String?): Boolean {
    if (id.isNullOrBlank()) return false
    return asciiLowercase(fastTrim(id)) in THINKING_OPTION_ID_SET
}

fun normalizeThinkingLevel(raw: String?): String? {
    if (raw.isNullOrBlank()) return null
    val trimmed = fastTrim(raw)
    if (trimmed.isEmpty()) return null
    val sb = StringBuilder(trimmed.length)
    var prevSep = false
    for (i in 0 until trimmed.length) {
        val ch = trimmed[i]
        if (ch.isWhitespace() || ch == '-' || ch == '_') {
            if (!prevSep && sb.isNotEmpty()) {
                sb.append('_')
                prevSep = true
            }
        } else {
            sb.append(if (ch in 'A'..'Z') (ch.code or 0x20).toChar() else ch.lowercaseChar())
            prevSep = false
        }
    }
    if (sb.isNotEmpty() && sb[sb.length - 1] == '_') sb.setLength(sb.length - 1)
    return when (sb.toString()) {
        "off", "none", "disabled", "false", "0" -> "off"
        "auto", "adaptive" -> "auto"
        "default" -> "default"
        "minimal", "min", "lowest" -> "minimal"
        "low" -> "low"
        "medium", "med", "moderate", "normal", "standard" -> "medium"
        "high" -> "high"
        "xhigh", "extra_high", "extrahigh", "extra", "x_high", "very_high", "veryhigh" -> "xhigh"
        "max", "maximum", "highest", "ultra" -> "max"
        else -> null
    }
}

fun formatThinkingLevelLabel(
    raw: String?,
    fallbackLabel: String? = null,
    translate: (String) -> String = { L.t(it) },
): String {
    val trimmed = fastTrim(raw.orEmpty())
    val norm = normalizeThinkingLevel(trimmed) ?: normalizeThinkingLevel(fallbackLabel)
    if (norm != null) {
        return if (norm == "default") translate("defaultModelLabel") else translate("thinkingLevel_$norm")
    }
    val fb = fastTrim(fallbackLabel.orEmpty())
    return fb.ifEmpty { trimmed }
}

fun resolveActiveThinkingOption(
    modelOptions: Map<String, String>?,
    descriptors: List<ModelOptionDescriptor>? = null,
): String? {
    if (modelOptions.isNullOrEmpty()) return null
    if (!descriptors.isNullOrEmpty()) {
        for (i in 0 until descriptors.size) {
            val d = descriptors[i]
            if (!isThinkingOptionIdCanonical(d.id)) continue
            val direct = modelOptions[d.id]?.let(::fastTrim)
            if (!direct.isNullOrEmpty()) return direct
            val targetLow = asciiLowercase(fastTrim(d.id))
            for ((k, v) in modelOptions) {
                if (asciiLowercase(fastTrim(k)) == targetLow) {
                    val tv = fastTrim(v)
                    if (tv.isNotEmpty()) return tv
                }
            }
        }
    }
    for (pk in THINKING_OPTION_PREFERRED_KEYS) {
        val direct = modelOptions[pk]?.let(::fastTrim)
        if (!direct.isNullOrEmpty()) return direct
    }
    for (pk in THINKING_OPTION_PREFERRED_KEYS) {
        for ((k, v) in modelOptions) {
            if (asciiLowercase(fastTrim(k)) == pk) {
                val tv = fastTrim(v)
                if (tv.isNotEmpty()) return tv
            }
        }
    }
    return null
}

fun resolveMatchedOptionChoice(
    curVal: String,
    choices: List<ModelOptionChoice>,
    isThinking: Boolean,
): ModelOptionChoice? {
    val trimmed = fastTrim(curVal)
    if (trimmed.isEmpty() || choices.isEmpty()) return null
    choices.firstOrNull { it.value == trimmed }?.let { return it }
    choices.firstOrNull { fastTrim(it.value).equals(trimmed, ignoreCase = true) }?.let { return it }
    if (isThinking) {
        val norm = normalizeThinkingLevel(trimmed)
        if (norm != null) {
            choices.firstOrNull { (normalizeThinkingLevel(it.value) ?: normalizeThinkingLevel(it.label)) == norm }?.let { return it }
        }
    }
    return null
}

fun extractParenthesizedThinkingLevel(label: String): Pair<String, String>? {
    val s = fastTrim(label)
    val len = s.length
    if (len < 5 || s[len - 1] != ')') return null
    val openIdx = s.lastIndexOf('(', len - 2)
    if (openIdx <= 0) return null
    val inside = s.substring(openIdx + 1, len - 1)
    if (inside.length < 2 || inside.length > 20) return null
    val level = normalizeThinkingLevel(inside) ?: return null
    var end = openIdx
    while (end > 0 && s[end - 1].isWhitespace()) end -= 1
    if (end <= 0) return null
    return s.substring(0, end) to level
}

private fun splitUnmatchedThinkingSuffix(rawModel: String): Pair<String, String>? {
    val s = fastTrim(rawModel)
    if (s.length < 4) return null
    val lower = asciiLowercase(s)
    val compoundSuffixes = arrayOf("-extra-high", "-extra_high", "-very-high", "-very_high")
    for (suf in compoundSuffixes) {
        if (lower.endsWith(suf) && s.length > suf.length) {
            val base = fastTrim(s.substring(0, s.length - suf.length))
            if (base.isNotEmpty() && !base.endsWith("/")) return base to "xhigh"
        }
    }
    val colonIdx = s.lastIndexOf(':')
    if (colonIdx > 0 && colonIdx < s.length - 1 && s[colonIdx - 1] != '/') {
        val norm = normalizeThinkingLevel(s.substring(colonIdx + 1))
        if (norm != null && norm != "default") {
            val base = fastTrim(s.substring(0, colonIdx))
            if (base.isNotEmpty()) return base to norm
        }
    }
    val dashIdx = s.lastIndexOf('-')
    if (dashIdx > 0 && dashIdx < s.length - 1 && s[dashIdx - 1] != '/') {
        val rawSuf = asciiLowercase(s.substring(dashIdx + 1))
        // Avoid false positives on dash-suffixed model names like qwen-max / deepseek-v4.1-flash-max / router-auto.
        val allowedDash = rawSuf == "off" || rawSuf == "none" || rawSuf == "minimal" ||
            rawSuf == "low" || rawSuf == "medium" || rawSuf == "high" ||
            rawSuf == "xhigh" || rawSuf == "extra_high" || rawSuf == "extrahigh"
        if (allowedDash) {
            val norm = normalizeThinkingLevel(rawSuf)
            val base = fastTrim(s.substring(0, dashIdx))
            if (norm != null && base.isNotEmpty()) return base to norm
        }
    }
    return null
}

fun stripParenthesizedThinkingLevel(label: String): String {
    val s = fastTrim(label)
    return extractParenthesizedThinkingLevel(s)?.first ?: s
}
private fun isSizeToken(tok: String): Boolean {
    val n = tok.length
    if (n < 2) return false
    val last = tok[n - 1]
    if (last != 'b' && last != 'B' && last != 'k' && last != 'K' && last != 'm' && last != 'M' && last != 't' && last != 'T') return false
    var i = 0
    val limit = n - 1
    if (tok[0] !in '0'..'9') return false
    while (i < limit && tok[i] in '0'..'9') i += 1
    if (i == limit) return true
    if (tok[i] != '.') return false
    i += 1
    if (i >= limit) return false
    while (i < limit) {
        if (tok[i] !in '0'..'9') return false
        i += 1
    }
    return true
}
private fun isVersionPrefixToken(tok: String): Boolean {
    val n = tok.length
    if (n < 2) return false
    val c0 = tok[0]
    if (c0 != 'v' && c0 != 'V' && c0 != 'm' && c0 != 'M' && c0 != 'r' && c0 != 'R' && c0 != 'k' && c0 != 'K') return false
    var i = 1
    if (tok[i] !in '0'..'9') return false
    while (i < n && tok[i] in '0'..'9') i += 1
    while (i < n) {
        if (tok[i] != '.') return false
        i += 1
        if (i >= n || tok[i] !in '0'..'9') return false
        while (i < n && tok[i] in '0'..'9') i += 1
    }
    return true
}
private fun isShortIntRange(s: String, start: Int, end: Int): Boolean {
    val len = end - start
    if (len != 1 && len != 2) return false
    if (s[start] !in '0'..'9') return false
    return len == 1 || s[start + 1] in '0'..'9'
}
private fun formatModelToken(tok: String, low: String): String {
    modelBrandTokens[low]?.let { return it }
    if (isSizeToken(tok)) {
        val last = tok[tok.length - 1]
        return if (last in 'a'..'z') tok.substring(0, tok.length - 1) + last.uppercaseChar() else tok
    }
    if (isVersionPrefixToken(tok)) {
        val c0 = tok[0]
        return if (c0 in 'a'..'z') c0.uppercaseChar() + tok.substring(1) else tok
    }
    for (k in 0 until tok.length) {
        if (tok[k].isUpperCase()) return tok
    }
    val c0 = tok[0]
    return if (c0 in 'a'..'z') c0.uppercaseChar() + tok.substring(1) else tok.substring(0, 1).uppercase(Locale.ROOT) + tok.substring(1)
}
fun splitModelRoutePrefix(rawModel: String?): Pair<String, String> { val s = fastTrim(rawModel.orEmpty()); val slashIdx = s.lastIndexOf('/'); if (slashIdx <= 0 || slashIdx >= s.length - 1) return "" to s; return fastTrim(s.substring(0, slashIdx)) to fastTrim(s.substring(slashIdx + 1)) }
private const val HUMANIZE_CACHE_MAX = 2048
private val humanizeModelSlugCache = java.util.concurrent.ConcurrentHashMap<String, String>(512)
fun humanizeModelSlug(rawModel: String?): String {
    if (rawModel.isNullOrEmpty()) return ""
    humanizeModelSlugCache[rawModel]?.let { return it }
    val computed = humanizeModelSlugUncached(rawModel)
    if (humanizeModelSlugCache.size >= HUMANIZE_CACHE_MAX) {
        humanizeModelSlugCache.clear()
    }
    humanizeModelSlugCache[rawModel] = computed
    return computed
}
internal fun humanizeModelSlugUncached(rawModel: String?): String {
    val (_, tail) = splitModelRoutePrefix(rawModel); if (tail.isEmpty()) return ""; var core = fastTrim(stripModelDateSuffix(tail)); var ctxSuffix = ""; val atIdx = core.indexOf('@')
    if (atIdx > 0 && atIdx < core.length - 1) { ctxSuffix = fastTrim(core.substring(atIdx + 1)); core = fastTrim(core.substring(0, atIdx)) }
    val coreLen = core.length
    var pos = 0
    while (pos < coreLen && (core[pos] == '-' || core[pos] == '_')) pos += 1
    if (pos >= coreLen) return tail
    val sb = StringBuilder(coreLen + ctxSuffix.length + 4)
    var prevLow = ""
    while (pos < coreLen) {
        val tokStart = pos
        while (pos < coreLen && core[pos] != '-' && core[pos] != '_') pos += 1
        val tokEnd = pos
        while (pos < coreLen && (core[pos] == '-' || core[pos] == '_')) pos += 1
        var tok = core.substring(tokStart, tokEnd)
        val low = asciiLowercase(tok)
        var merged = false
        if (isShortIntRange(core, tokStart, tokEnd) && prevLow != "gpt" && prevLow != "glm" && pos < coreLen) {
            var nextEnd = pos
            while (nextEnd < coreLen && core[nextEnd] != '-' && core[nextEnd] != '_') nextEnd += 1
            if (isShortIntRange(core, pos, nextEnd)) {
                tok = "$tok.${core.substring(pos, nextEnd)}"
                merged = true
                pos = nextEnd
                while (pos < coreLen && (core[pos] == '-' || core[pos] == '_')) pos += 1
            }
        }
        val formatted = if (merged) tok else formatModelToken(tok, low)
        if (sb.isEmpty()) {
            sb.append(formatted)
        } else if (
            (prevLow == "gpt" && (tok[0].isDigit() || low == "oss")) ||
            (prevLow == "glm" && tok[0].isDigit()) ||
            ((prevLow == "o1" || prevLow == "o3" || prevLow == "o4") && (low == "mini" || low == "pro"))
        ) {
            sb.append('-').append(formatted)
        } else {
            sb.append(' ').append(formatted)
        }
        prevLow = low
    }
    if (ctxSuffix.isNotEmpty()) { sb.append(" (").append(ctxSuffix.uppercase(Locale.ROOT)).append(')') }
    return sb.toString().ifEmpty { tail }
}
fun formatModelDisplayName(rawModel: String?, displayNames: Map<String, String>? = null, stripThinking: Boolean = false): String { val trimmed = fastTrim(rawModel.orEmpty()); if (trimmed.isEmpty()) return ""; val direct = displayNames?.get(trimmed)?.let(::fastTrim); if (!direct.isNullOrEmpty()) { return if (stripThinking) stripParenthesizedThinkingLevel(direct) else direct }; return humanizeModelSlug(trimmed) }
fun formatModelFallbackNotice(
    info: ModelFallbackInfo?,
    harnesses: List<HarnessInfo> = emptyList(),
    models: Map<String, List<String>> = emptyMap(),
    modelNames: Map<String, Map<String, String>> = emptyMap(),
    includeRoutineName: Boolean = false,
    t: (String, Map<String, Any>) -> String,
): String {
    if (info == null || !info.hasContent) return ""
    fun resolveSide(explicitDisplay: String?, rawModel: String?, rawHarness: String?): Pair<String, String?> {
        val direct = fastTrim(explicitDisplay.orEmpty())
        val model = fastTrim(rawModel.orEmpty())
        val harness = fastTrim(rawHarness.orEmpty())
        val catalog = if (harness.isNotEmpty()) models[harness] else null
        val names = if (harness.isNotEmpty()) modelNames[harness] else null
        if (direct.isNotEmpty()) {
            val level = if (model.isNotEmpty()) splitCompactModelDisplay(model, catalog, "", names).thinkingLevel else null
            return direct to level
        }
        if (model.isEmpty()) return "" to null
        val split = splitCompactModelDisplay(model, catalog, model, names)
        return split.label.ifEmpty { model } to split.thinkingLevel
    }
    fun harnessTitle(raw: String?): String {
        val key = fastTrim(raw.orEmpty())
        if (key.isEmpty()) return ""
        val found = harnesses.firstOrNull { it.id.equals(key, ignoreCase = true) }
        return found?.title?.trim()?.takeIf { it.isNotEmpty() } ?: key
    }
    val (fromBase, fromLevel) = resolveSide(info.fromDisplayName, info.fromModel, info.fromHarness)
    val (toBase, toLevel) = resolveSide(info.toDisplayName, info.toModel, info.toHarness)
    var fromLabel = fromBase
    var toLabel = toBase
    if (fromLabel.isNotEmpty() && toLabel.isNotEmpty() && fromLabel.equals(toLabel, ignoreCase = true)) {
        if (fromLevel != toLevel) {
            if (!fromLevel.isNullOrEmpty()) {
                fromLabel = "$fromLabel (${formatThinkingLevelLabel(fromLevel, translate = { t(it, emptyMap()) })})"
            }
            if (!toLevel.isNullOrEmpty()) {
                toLabel = "$toLabel (${formatThinkingLevelLabel(toLevel, translate = { t(it, emptyMap()) })})"
            }
        }
        if (fromLabel.equals(toLabel, ignoreCase = true)) {
            val fh = harnessTitle(info.fromHarness)
            val th = harnessTitle(info.toHarness)
            if (fh.isNotEmpty() && th.isNotEmpty() && !fh.equals(th, ignoreCase = true)) {
                fromLabel = "$fromLabel ($fh)"
                toLabel = "$toLabel ($th)"
            }
        }
    }
    val body = when {
        fromLabel.isNotEmpty() && toLabel.isNotEmpty() -> t("msgModelFallback", mapOf("from" to fromLabel, "to" to toLabel))
        toLabel.isNotEmpty() -> t("msgModelFallbackTo", mapOf("to" to toLabel))
        else -> t("msgModelFallbackDefault", emptyMap())
    }
    val routineName = if (includeRoutineName) fastTrim(info.routineName.orEmpty()) else ""
    return if (routineName.isNotEmpty()) "$routineName · $body" else body
}
fun resolveGroupDisplayName(group: GroupedModel, displayNames: Map<String, String>? = null): String { if (displayNames != null) { val direct = displayNames[group.id]?.let(::fastTrim); if (!direct.isNullOrEmpty()) { return if (group.hasVariants) stripParenthesizedThinkingLevel(direct) else direct }; if (group.hasVariants) { val defName = displayNames[group.defaultModelId]?.let(::fastTrim); if (!defName.isNullOrEmpty()) return stripParenthesizedThinkingLevel(defName); for (i in 0 until group.variants.size) { val vn = displayNames[group.variants[i].modelId]?.let(::fastTrim); if (!vn.isNullOrEmpty()) return stripParenthesizedThinkingLevel(vn) } } }; return humanizeModelSlug(group.id) }
private const val FORMAT_CACHE_MAX = 256; private const val INSTANT_CACHE_MAX = 512; private val isoInstantCache = java.util.concurrent.ConcurrentHashMap<String, Instant>(INSTANT_CACHE_MAX); private val clockTimeCache = object : LinkedHashMap<String, String>(FORMAT_CACHE_MAX, 0.75f, true) { override fun removeEldestEntry(eldest: MutableMap.MutableEntry<String, String>?): Boolean = size > FORMAT_CACHE_MAX }; private val shortTimeCache = object : LinkedHashMap<String, String>(FORMAT_CACHE_MAX, 0.75f, true) { override fun removeEldestEntry(eldest: MutableMap.MutableEntry<String, String>?): Boolean = size > FORMAT_CACHE_MAX }; private val stampTimeCache = object : LinkedHashMap<String, String>(FORMAT_CACHE_MAX, 0.75f, true) { override fun removeEldestEntry(eldest: MutableMap.MutableEntry<String, String>?): Boolean = size > FORMAT_CACHE_MAX }; private val plainPreviewCache = object : LinkedHashMap<String, String>(FORMAT_CACHE_MAX, 0.75f, true) { override fun removeEldestEntry(eldest: MutableMap.MutableEntry<String, String>?): Boolean = size > FORMAT_CACHE_MAX }
private var shortTimeLang = ""; private var shortTimeZoneId = ""; private var shortTimeEpochDay = Long.MIN_VALUE
private var stampTimeLang = ""; private var stampTimeZoneId = ""; private var stampTimeEpochDay = Long.MIN_VALUE
private var clockTimeLang = ""; private var clockTimeZoneId = ""
private fun asciiDigit(c: Char): Int = if (c in '0'..'9') c - '0' else -1
private fun parse2Digits(s: String, idx: Int): Int {
    val d0 = asciiDigit(s[idx]); val d1 = asciiDigit(s[idx + 1])
    return if (d0 < 0 || d1 < 0) -1 else d0 * 10 + d1
}
private fun parse4Digits(s: String, idx: Int): Int {
    val d0 = asciiDigit(s[idx]); val d1 = asciiDigit(s[idx + 1]); val d2 = asciiDigit(s[idx + 2]); val d3 = asciiDigit(s[idx + 3])
    return if (d0 < 0 || d1 < 0 || d2 < 0 || d3 < 0) -1 else d0 * 1000 + d1 * 100 + d2 * 10 + d3
}
private fun daysInIsoMonth(year: Int, month: Int): Int = when (month) {
    1, 3, 5, 7, 8, 10, 12 -> 31
    4, 6, 9, 11 -> 30
    2 -> if ((year % 4 == 0 && year % 100 != 0) || year % 400 == 0) 29 else 28
    else -> 0
}
internal fun parseIsoInstantFast(s: String): Instant? {
    val len = s.length
    if (len < 20) return null
    if (s[4] != '-' || s[7] != '-' || (s[10] != 'T' && s[10] != 't') || s[13] != ':' || s[16] != ':') return null
    val year = parse4Digits(s, 0); if (year < 0) return null
    val month = parse2Digits(s, 5); if (month !in 1..12) return null
    val day = parse2Digits(s, 8); if (day < 1 || day > daysInIsoMonth(year, month)) return null
    val hour = parse2Digits(s, 11); if (hour !in 0..23) return null
    val minute = parse2Digits(s, 14); if (minute !in 0..59) return null
    val second = parse2Digits(s, 17); if (second !in 0..59) return null
    var idx = 19
    var nano = 0
    if (idx < len && s[idx] == '.') {
        idx += 1
        var digits = 0
        var mul = 100_000_000
        while (idx < len) {
            val d = asciiDigit(s[idx])
            if (d < 0) break
            if (digits >= 9) return null
            nano += d * mul
            mul /= 10
            digits += 1
            idx += 1
        }
        if (digits == 0) return null
    }
    if (idx >= len) return null
    val tzChar = s[idx]
    val offsetSec: Int
    if ((tzChar == 'Z' || tzChar == 'z') && idx + 1 == len) {
        offsetSec = 0
    } else if ((tzChar == '+' || tzChar == '-') && idx + 6 == len && s[idx + 3] == ':') {
        val offH = parse2Digits(s, idx + 1)
        val offM = parse2Digits(s, idx + 4)
        if (offH !in 0..18 || offM !in 0..59) return null
        val mag = offH * 3600 + offM * 60
        if (mag > 18 * 3600) return null
        offsetSec = if (tzChar == '-') -mag else mag
    } else {
        return null
    }
    val y = if (month <= 2) year - 1 else year
    val era = if (y >= 0) y / 400 else (y - 399) / 400
    val yoe = y - era * 400
    val mp = if (month > 2) month - 3 else month + 9
    val doy = (153 * mp + 2) / 5 + day - 1
    val doe = yoe * 365 + yoe / 4 - yoe / 100 + doy
    val epochDay = era.toLong() * 146097L + doe.toLong() - 719468L
    val epochSec = epochDay * 86400L + hour * 3600L + minute * 60L + second - offsetSec
    return Instant.ofEpochSecond(epochSec, nano.toLong())
}
fun parseIsoInstant(s: String?): Instant? { if (s.isNullOrBlank()) return null; isoInstantCache[s]?.let { return it }; val parsed = parseIsoInstantFast(s) ?: runCatching { Instant.parse(s) }.getOrNull() ?: return null; if (isoInstantCache.size >= INSTANT_CACHE_MAX) { isoInstantCache.clear() }; isoInstantCache[s] = parsed; return parsed }
private fun formatHhMm(instant: Instant, zone: ZoneId = ZoneId.systemDefault()): String {
    val zdt = instant.atZone(zone)
    val h = zdt.hour
    val m = zdt.minute
    if (L.lang == "en") {
        val am = h < 12
        val h12 = when {
            h == 0 -> 12
            h > 12 -> h - 12
            else -> h
        }
        return buildString(8) {
            append(h12)
            append(':')
            if (m < 10) append('0')
            append(m)
            append(if (am) " AM" else " PM")
        }
    }
    return buildString(5) {
        if (h < 10) append('0')
        append(h)
        append(':')
        if (m < 10) append('0')
        append(m)
    }
}
private data class CachedDayClock(val sampleWallMs: Long, val zone: ZoneId, val today: LocalDate, val epochDay: Long)
@Volatile private var cachedDayClock: CachedDayClock? = null
private fun currentDayClock(): CachedDayClock {
    val nowMs = System.currentTimeMillis()
    val zone = ZoneId.systemDefault()
    val prev = cachedDayClock
    if (prev != null && prev.zone == zone && nowMs >= prev.sampleWallMs && nowMs - prev.sampleWallMs < 1_000L) {
        return prev
    }
    val today = Instant.ofEpochMilli(nowMs).atZone(zone).toLocalDate()
    return CachedDayClock(nowMs, zone, today, today.toEpochDay()).also { cachedDayClock = it }
}
fun formatShortTime(iso: String?): String {
    if (iso.isNullOrBlank()) return ""; val clk = currentDayClock(); val zone = clk.zone; val today = clk.today; val lang = L.lang; val zoneId = zone.id; val epochDay = clk.epochDay
    synchronized(shortTimeCache) {
        if (shortTimeLang != lang || shortTimeZoneId != zoneId || shortTimeEpochDay != epochDay) {
            shortTimeCache.clear(); shortTimeLang = lang; shortTimeZoneId = zoneId; shortTimeEpochDay = epochDay
        } else {
            shortTimeCache[iso]?.let { return it }
        }
    }
    val inst = parseIsoInstant(iso) ?: return ""; val date = inst.atZone(zone).toLocalDate()
    val out = when {
        date == today -> formatHhMm(inst, zone)
        date == today.minusDays(1) -> L.t("yesterday")
        else -> "${date.monthValue}/${date.dayOfMonth}"
    }
    synchronized(shortTimeCache) {
        if (shortTimeLang == lang && shortTimeZoneId == zoneId && shortTimeEpochDay == epochDay) {
            shortTimeCache[iso] = out
        }
    }
    return out
}
fun formatStamp(iso: String?): String {
    if (iso.isNullOrBlank()) return ""; val clk = currentDayClock(); val zone = clk.zone; val today = clk.today; val lang = L.lang; val zoneId = zone.id; val epochDay = clk.epochDay
    synchronized(stampTimeCache) {
        if (stampTimeLang != lang || stampTimeZoneId != zoneId || stampTimeEpochDay != epochDay) {
            stampTimeCache.clear(); stampTimeLang = lang; stampTimeZoneId = zoneId; stampTimeEpochDay = epochDay
        } else {
            stampTimeCache[iso]?.let { return it }
        }
    }
    val inst = parseIsoInstant(iso) ?: return ""; val date = inst.atZone(zone).toLocalDate(); val t = formatHhMm(inst, zone)
    val out = when {
        date == today -> "${L.t("today")} $t"
        date == today.minusDays(1) -> "${L.t("yesterday")} $t"
        lang == "zh-CN" || lang == "zh-TW" -> "${date.monthValue}月${date.dayOfMonth}日 $t" // i18n:allow-cjk
        lang == "de" -> "${date.dayOfMonth}.${date.monthValue}. $t"
        lang == "ru" -> "${date.dayOfMonth}.${date.monthValue} $t"
        lang == "es" || lang == "fr" -> "${date.dayOfMonth}/${date.monthValue} $t"
        else -> "${date.monthValue}/${date.dayOfMonth} $t"
    }
    synchronized(stampTimeCache) {
        if (stampTimeLang == lang && stampTimeZoneId == zoneId && stampTimeEpochDay == epochDay) {
            stampTimeCache[iso] = out
        }
    }
    return out
}
fun formatClockTime(iso: String?): String {
    if (iso.isNullOrBlank()) return ""; val zone = ZoneId.systemDefault(); val lang = L.lang; val zoneId = zone.id
    synchronized(clockTimeCache) {
        if (clockTimeLang != lang || clockTimeZoneId != zoneId) {
            clockTimeCache.clear(); clockTimeLang = lang; clockTimeZoneId = zoneId
        } else {
            clockTimeCache[iso]?.let { return it }
        }
    }
    val inst = parseIsoInstant(iso) ?: return ""; val out = formatHhMm(inst, zone)
    synchronized(clockTimeCache) {
        if (clockTimeLang == lang && clockTimeZoneId == zoneId) {
            clockTimeCache[iso] = out
        }
    }
    return out
}
private fun isPreviewMdChar(c: Char): Boolean = c == '#' || c == '>' || c == '*' || c == '`' || c == '_' || c == '[' || c == ']'
private fun isRegexWhitespace(c: Char): Boolean = c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\u000B' || c == '\u000C'
private fun stripMdAndCollapseWhitespace(s: String): String {
    val len = s.length
    if (len == 0) return ""
    var needsTransform = false
    var prevWs = false
    var i = 0
    while (i < len) {
        val c = s[i]
        if (isPreviewMdChar(c) || (c != ' ' && isRegexWhitespace(c)) || (c == ' ' && (prevWs || i == 0 || i == len - 1)) || (c.isWhitespace() && (i == 0 || i == len - 1))) {
            needsTransform = true
            break
        }
        prevWs = c == ' '
        i += 1
    }
    if (!needsTransform) return s
    val sb = StringBuilder(len)
    var pendingSpace = false
    var j = 0
    while (j < len) {
        val c = s[j]
        if (isPreviewMdChar(c)) {
            j += 1
            continue
        }
        if (isRegexWhitespace(c)) {
            if (sb.isNotEmpty()) pendingSpace = true
        } else {
            if (pendingSpace) {
                sb.append(' ')
                pendingSpace = false
            }
            sb.append(c)
        }
        j += 1
    }
    if (sb.isEmpty()) return ""
    val first = sb[0]
    val last = sb[sb.length - 1]
    return if (first.isWhitespace() || last.isWhitespace()) sb.toString().trim() else sb.toString()
}
internal fun formatTenths(value: Double, suffix: String = "", trimPointZero: Boolean = false): String {
    val tenths = if (value >= 0.0) kotlin.math.floor(value * 10.0 + 0.5).toLong() else -kotlin.math.floor(-value * 10.0 + 0.5).toLong()
    val whole = tenths / 10L
    val frac = kotlin.math.abs(tenths % 10L)
    if (trimPointZero && frac == 0L) return if (suffix.isEmpty()) whole.toString() else "$whole$suffix"
    return buildString(12) {
        if (tenths < 0L && whole == 0L) append('-')
        append(whole).append('.').append(frac)
        if (suffix.isNotEmpty()) append(suffix)
    }
}
internal fun formatFixed2(value: Double): String {
    if (!value.isFinite() || kotlin.math.abs(value) >= 1e15) {
        return String.format(Locale.US, "%.2f", value)
    }
    val neg = value < 0.0
    val absVal = if (neg) -value else value
    val scaled = kotlin.math.floor(absVal * 100.0 + 0.5).toLong()
    val whole = scaled / 100L
    val frac = (scaled % 100L).toInt()
    return buildString(12) {
        if (neg && scaled != 0L) append('-')
        append(whole)
        append('.')
        append(((frac / 10) % 10 + '0'.code).toChar())
        append((frac % 10 + '0'.code).toChar())
    }
}
fun formatCostUsd(cost: Double): String {
    if (!cost.isFinite() || kotlin.math.abs(cost) >= 1e14) {
        return String.format(Locale.US, "$%.4f", cost)
    }
    val neg = cost < 0.0
    val absVal = if (neg) -cost else cost
    val scaled = kotlin.math.floor(absVal * 10_000.0 + 0.5).toLong()
    val whole = scaled / 10_000L
    val frac = (scaled % 10_000L).toInt()
    return buildString(12) {
        append('$')
        if (neg && scaled != 0L) append('-')
        append(whole)
        append('.')
        append(((frac / 1000) % 10 + '0'.code).toChar())
        append(((frac / 100) % 10 + '0'.code).toChar())
        append(((frac / 10) % 10 + '0'.code).toChar())
        append((frac % 10 + '0'.code).toChar())
    }
}
fun formatByteSize(bytes: Long, includeGb: Boolean = false): String = when {
    bytes <= 0L -> ""
    bytes < 1024L -> "$bytes B"
    bytes < 1024L * 1024L -> formatTenths(bytes / 1024.0, suffix = " KB")
    !includeGb || bytes < 1024L * 1024L * 1024L -> formatTenths(bytes / (1024.0 * 1024.0), suffix = " MB")
    else -> formatTenths(bytes / (1024.0 * 1024.0 * 1024.0), suffix = " GB")
}
private fun isPreviewRegexWs(c: Char): Boolean = c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\u000B' || c == '\u000C'
private fun matchPreviewLinkCloseParen(s: String, start: Int, n: Int): Int {
    if (start >= n) return -1
    if (s[start] == '<') {
        var q = start + 1
        while (q < n && s[q] != '>' && s[q] != '\n') q += 1
        return if (q > start + 1 && q + 1 < n && s[q] == '>' && s[q + 1] == ')') q + 1 else -1
    }
    if (s[start] == ')' || isPreviewRegexWs(s[start])) return -1
    var q = start
    while (q < n && s[q] != ')' && !isPreviewRegexWs(s[q])) q += 1
    if (q < n && s[q] == ')') return q
    if (q < n && isPreviewRegexWs(s[q])) {
        while (q < n && isPreviewRegexWs(s[q])) q += 1
        if (q < n && s[q] == '"') {
            q += 1
            while (q < n && s[q] != '"') q += 1
            if (q + 1 < n && s[q] == '"' && s[q + 1] == ')') return q + 1
        }
    }
    return -1
}
internal fun plainPreviewFast(s: String, codeTag: String): String {
    val n = s.length
    if (n == 0) return ""
    val hasCode = s.contains("```")
    val hasLink = s.contains("](")
    if (!hasCode && !hasLink) return stripMdAndCollapseWhitespace(s)
    val sb = StringBuilder(n.coerceAtMost(256))
    var pendingSpace = false
    fun appendStrippedRange(src: String, start: Int, end: Int) {
        var j = start
        while (j < end) {
            val c = src[j]
            if (c == '#' || c == '>' || c == '*' || c == '`' || c == '_' || c == '[' || c == ']') {
                j += 1
                continue
            }
            if (c.isWhitespace()) {
                if (sb.isNotEmpty()) pendingSpace = true
            } else {
                if (pendingSpace) {
                    sb.append(' ')
                    pendingSpace = false
                }
                sb.append(c)
            }
            j += 1
        }
    }
    var i = 0
    while (i < n) {
        val c = s[i]
        if (hasCode && c == '`' && i + 2 < n && s[i + 1] == '`' && s[i + 2] == '`') {
            val close = s.indexOf("```", i + 3)
            if (close >= 0) {
                appendStrippedRange(codeTag, 0, codeTag.length)
                i = close + 3
                continue
            }
        }
        if (hasLink && c == '[') {
            val closeB = s.indexOf(']', i + 1)
            if (closeB > i + 1 && closeB + 2 < n && s[closeB + 1] == '(') {
                val closeP = matchPreviewLinkCloseParen(s, closeB + 2, n)
                if (closeP >= 0) {
                    var hasFenceInside = false
                    if (hasCode) {
                        val f = s.indexOf("```", i + 1)
                        if (f >= 0 && f + 2 < closeB) hasFenceInside = true
                    }
                    if (!hasFenceInside) {
                        appendStrippedRange(s, i + 1, closeB)
                        i = closeP + 1
                        continue
                    }
                }
            }
        }
        if (c == '#' || c == '>' || c == '*' || c == '`' || c == '_' || c == '[' || c == ']') {
            i += 1
            continue
        }
        if (c.isWhitespace()) {
            if (sb.isNotEmpty()) pendingSpace = true
        } else {
            if (pendingSpace) {
                sb.append(' ')
                pendingSpace = false
            }
            sb.append(c)
        }
        i += 1
    }
    if (sb.isEmpty()) return ""
    val first = sb[0]
    val last = sb[sb.length - 1]
    return if (first.isWhitespace() || last.isWhitespace()) sb.toString().trim() else sb.toString()
}
fun plainPreview(s: String): String {
    if (s.isEmpty()) return ""
    val hasCode = s.contains("```")
    val hasLink = s.contains("](")
    if (!hasCode && !hasLink) return stripMdAndCollapseWhitespace(s)
    val cacheKey = if (s.length <= 4096) "${L.lang}|$s" else null
    if (cacheKey != null) { synchronized(plainPreviewCache) { plainPreviewCache[cacheKey]?.let { return it } } }
    val trimmed = plainPreviewFast(s, L.t("codeTag"))
    if (cacheKey != null) { synchronized(plainPreviewCache) { plainPreviewCache[cacheKey] = trimmed } }
    return trimmed
}
fun formatLastMessagePreview(msg: ChatMessage, t: (String) -> String): String = when (msg.role) { "card" -> { val c = msg.card; if (c != null) "${t("cardPreviewPrefix")}${c.title}".trim() else msg.body }; "stage" -> { val st = msg.stage; val label = st?.title?.takeIf { it.isNotBlank() } ?: st?.path?.substringAfterLast('/')?.takeIf { it.isNotBlank() } ?: t("stageLatestTab"); "${t("stageCardSubmitted")}: $label" }; "agent_reply" -> { val snippet = plainPreview(msg.body); val label = t("agentReplyLabel"); if (snippet.isNotEmpty()) "$label: $snippet" else label } else -> { val prefix = if (msg.role == "user") t("youPrefix") else ""; val txt = plainPreview(msg.body); val display = if (txt.isEmpty() && !msg.media.isNullOrEmpty()) "[${t("attachments")}]" else txt; "$prefix$display" } }
fun countToolCalls(tools: List<String>?): Int { if (tools.isNullOrEmpty()) return 0; var total = 0; for (item in tools) { val idx = item.lastIndexOf('\u00d7'); val n = if (idx >= 0) item.substring(idx + 1).toIntOrNull() else null; total += if (n != null && n > 0) n else 1 }; return total }
fun formatDurationMs(ms: Double?): String { if (ms == null || ms <= 0.0) return ""; val sec = ms / 1000.0; if (sec < 60.0) return formatTenths(sec, suffix = "s"); var mins = (sec / 60.0).toInt(); var rem = (sec % 60.0).roundToInt(); if (rem == 60) { mins += 1; rem = 0 }; return "${mins}m ${rem}s" }
fun formatTokenSpeed(outputTokens: Int?, durationMs: Double?, generationDurationMs: Double? = null): String { val effectiveMs = if (generationDurationMs != null && generationDurationMs > 0.0) generationDurationMs else durationMs; if (outputTokens == null || outputTokens <= 0 || effectiveMs == null || effectiveMs <= 0.0) return ""; val tps = outputTokens.toDouble() / (effectiveMs / 1000.0); if (!tps.isFinite() || tps < 0.1) return ""; return if (tps >= 100.0) { tps.roundToInt().toString() } else { formatTenths(tps) } }
fun formatCacheDurationSec(sec: Int): String { if (sec <= 0) return ""; if (sec < 60) return "${sec}s"; val mins = sec / 60; val rem = sec % 60; return if (rem == 0) "${mins}m" else "${mins}m ${rem}s" }
fun formatCacheBounds(lowerSec: Int, upperSec: Int): String = when {
    lowerSec > 0 && upperSec > 0 -> "${lowerSec}\u2013${upperSec}s"; lowerSec > 0 -> "\u2265${lowerSec}s"
    upperSec > 0 -> "\u2264${upperSec}s"
    else -> ""
}
fun formatCacheWindowTtl(profile: CacheWindowProfile): String {
    if (profile.status == "unsupported") return "\u2014"; val est = formatCacheDurationSec(profile.estimatedTtlSec); val bounds = formatCacheBounds(profile.lowerBoundSec, profile.upperBoundSec)
    return when {
        est.isNotEmpty() && bounds.isNotEmpty() -> "~$est ($bounds)"; est.isNotEmpty() -> "~$est"
        bounds.isNotEmpty() -> bounds
        else -> "\u2014"
    }
}
fun formatCacheTargetLabel(provider: String, model: String): String {
    val p = provider.trim(); val m = model.trim()
    return when {
        p.isNotEmpty() && m.isNotEmpty() -> "$p / $m"; m.isNotEmpty() -> m
        p.isNotEmpty() -> p
        else -> "\u2014"
    }
}
fun formatCompactTokens(tokens: Int): String { if (tokens <= 0) return "0"; if (tokens < 1_000) return "$tokens"; if (tokens < 100_000) return formatTenths(tokens / 1_000.0, suffix = "K", trimPointZero = true); if (tokens < 1_000_000) return "${(tokens / 1_000.0).roundToInt()}K"; return formatTenths(tokens / 1_000_000.0, suffix = "M", trimPointZero = true) }
fun formatPercent(rate: Double): String { val pct = if (rate > 1.0) { rate.roundToInt().coerceIn(0, 100) } else { (rate.coerceIn(0.0, 1.0) * 100.0).roundToInt() }; return "$pct%" }
fun ContextRotationRecord.effectiveNewContextTokens(): Int = if (actualFirstTurnContextTokens > 0) actualFirstTurnContextTokens else estSeedTokens
fun ContextRotationRecord.effectiveSavedTokens(): Int { if (actualFirstTurnContextTokens <= 0) return 0; if (savedTokens != 0) return savedTokens; return if (prevContextTokens > 0) prevContextTokens - actualFirstTurnContextTokens else 0 }
const val DEFAULT_CONTEXT_WINDOW_TOKENS = 200_000; const val MIN_CONTEXT_WINDOW_TOKENS = 16_000; const val MAX_CONTEXT_WINDOW_TOKENS = 4_000_000; const val DEFAULT_AUTO_COMPACT_THRESHOLD_PCT = 75; const val MIN_AUTO_COMPACT_THRESHOLD_PCT = 50; const val MAX_AUTO_COMPACT_THRESHOLD_PCT = 95
enum class ContextFillLevel { NORMAL, WARN, HIGH }
@androidx.compose.runtime.Immutable data class ContextFillState(val usedTokens: Int, val windowTokens: Int, val pct: Int, val fillRatio: Float, val level: ContextFillLevel)
fun computeContextFillState(session: SessionRecord?, fallbackWindowTokens: Int = DEFAULT_CONTEXT_WINDOW_TOKENS): ContextFillState? {
    val used = session?.lastContextTokens ?: 0; if (used <= 0) return null; val window = session?.contextWindowTokens?.takeIf { it > 0 } ?: fallbackWindowTokens.takeIf { it > 0 } ?: DEFAULT_CONTEXT_WINDOW_TOKENS; val pct = ((used.toDouble() / window.toDouble()) * 100.0).roundToInt(); val fillRatio = (used.toFloat() / window.toFloat()).coerceIn(0f, 1f)
    val level = when {
        pct >= 80 -> ContextFillLevel.HIGH
        pct >= 65 -> ContextFillLevel.WARN
        else -> ContextFillLevel.NORMAL
    }
    return ContextFillState(usedTokens = used, windowTokens = window, pct = pct, fillRatio = fillRatio, level = level)
}
@androidx.compose.runtime.Immutable data class ContextThermalInfo(val contextTokens: Int, val isHot: Boolean, val idleSec: Long, val ttlSec: Int)
fun computeContextThermal(session: SessionRecord?, fallbackTtlSec: Int = 300, now: Instant = Instant.now()): ContextThermalInfo? { val ctxTokens = session?.lastContextTokens ?: 0; if (ctxTokens <= 0) return null; val ttl = (session?.effectiveTtlSec?.takeIf { it > 0 } ?: fallbackTtlSec).coerceAtLeast(1); val touchAt = parseIsoInstant(session?.lastCacheTouchAt); val idleSec = if (touchAt != null) { Duration.between(touchAt, now).seconds.coerceAtLeast(0L) } else { Long.MAX_VALUE }; val isHot = touchAt != null && idleSec < ttl.toLong(); return ContextThermalInfo(contextTokens = ctxTokens, isHot = isHot, idleSec = idleSec, ttlSec = ttl) }
fun localizedRotationReason(t: (String) -> String, reason: String): String {
    val clean = reason.trim().lowercase(Locale.US)
    return when (clean) {
        "cache_expired", "ttl_expired", "cold_cache" -> t("ctxRotReason_cache_expired"); "low_hit_prob", "cost_optimal_uncertain_zone", "cost_saving" -> t("ctxRotReason_low_hit_prob"); "warm_bloat_cost" -> t("ctxReasonWarmBloat"); "warm_window_limit" -> t("ctxReasonWarmWindowLimit"); "context_limit", "context_limit_fallback", "context_full", "max_tokens" -> t("ctxRotReason_context_limit"); "auto_compact" -> t("ctxRotReason_auto_compact"); "manual" -> t("ctxRotReason_manual"); "auto" -> t("ctxRotReason_auto"); "checkpoint_session" -> t("ctxRotationReason_checkpoint_session"); "pebble_compact" -> t("ctxRotationReason_pebble_compact"); "cold_turn_compact" -> t("ctxRotationReason_cold_turn_compact"); "model_switched" -> t("ctxRotationReason_model_switched"); "harness_switched" -> t("ctxRotationReason_harness_switched"); "cross_host_superseded" -> t("ctxRotationReason_cross_host_superseded")
        "" -> t("ctxRotCleanStart")
        else -> reason.trim().replace('_', ' ')
    }
}
fun localizedTtlSource(t: (String) -> String, source: String): String? {
    return when (source.trim().lowercase(Locale.US)) {
        "response_1h" -> t("ctxTtlSourceResponse1h"); "manual" -> t("ctxTtlSourceManual"); "probed" -> t("ctxTtlSourceProbed"); "learned" -> t("ctxTtlSourceLearned"); "prior" -> t("ctxTtlSourcePrior")
        "fallback" -> t("ctxTtlSourceFallback")
        else -> null
    }
}
fun localizedContextDiagnostic(t: (String, Map<String, Any>) -> String, diag: ContextRotationDiagnostic): String {
    val pct = (diag.rate.coerceIn(0.0, 1.0) * 100.0).toInt()
    return when (diag.code) {
        "warm_too_late" -> t("ctxDiagWarmTooLate", mapOf("count" to diag.count, "pct" to pct)); "premature_rotations" -> t("ctxDiagPremature", mapOf("count" to diag.count)); "missed_cold_turns" -> t("ctxDiagMissedCold", mapOf("count" to diag.count, "tokens" to formatCompactTokens(diag.tokens))); "negative_savings" -> t("ctxDiagNegativeSavings", mapOf("count" to diag.count)); "high_recall_after_rotate" -> t("ctxDiagHighRecall", mapOf("count" to diag.count, "pct" to pct))
        "healthy" -> t("ctxDiagHealthy", emptyMap())
        else -> diag.code
    }
}
fun applyContextRotationToSession(session: SessionRecord?, rotation: ContextRotationRecord?): SessionRecord? {
    val rot = rotation ?: return session
    val explicitId = session?.id.orEmpty().trim()
    val curId = explicitId.ifEmpty { session?.sessionId.orEmpty().trim() }
    val oldId = rot.oldSessionId.trim()
    val newId = rot.newSessionId.trim()
    if (explicitId.isNotEmpty() && oldId.isNotEmpty() && curId != oldId && (newId.isEmpty() || curId != newId)) {
        return session
    }
    val reason = rot.reason.trim().lowercase(Locale.US)
    val actual = rot.actualFirstTurnContextTokens
    val est = rot.estSeedTokens
    val switchedSession = newId.isNotEmpty() && newId != oldId
    if (switchedSession && curId == newId && actual <= 0 && (session?.lastContextTokens ?: 0) > 0) {
        return session
    }
    if (actual > 0) {
        val base = session ?: SessionRecord()
        return base.copy(
            id = newId.ifEmpty { session?.id ?: oldId.ifEmpty { null } },
            sessionId = newId.ifEmpty { session?.sessionId ?: oldId.ifEmpty { null } },
            turnCount = if (switchedSession) 1 else session?.turnCount,
            lastContextTokens = actual,
            lastCacheTouchAt = null,
        )
    }
    if (reason == "auto_compact") {
        val base = session ?: return null
        return base.copy(
            lastContextTokens = 0,
            lastCacheTouchAt = null,
        )
    }
    if (reason != "manual" && est > 0) {
        val base = session ?: SessionRecord()
        return base.copy(
            id = newId.ifEmpty { session?.id },
            sessionId = newId.ifEmpty { session?.sessionId },
            turnCount = if (switchedSession) 0 else session?.turnCount,
            lastContextTokens = est,
            lastCacheTouchAt = null,
        )
    }
    if (switchedSession) {
        val base = session ?: SessionRecord()
        return base.copy(
            id = newId,
            sessionId = newId,
            turnCount = 0,
            lastContextTokens = 0,
            lastCacheTouchAt = null,
        )
    }
    return null
}
