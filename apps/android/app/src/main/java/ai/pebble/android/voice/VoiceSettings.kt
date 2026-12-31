package ai.pebble.android.voice

import android.app.ActivityManager
import android.content.Context
import android.content.SharedPreferences
import android.os.Build
import android.os.StatFs
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import java.util.Locale

enum class VoiceEngineMode(val storageKey: String) {
    SYSTEM("system"),
    LOCAL("local"),
    CUSTOM_API("customApi");

    companion object {
        fun fromStorage(raw: String?): VoiceEngineMode =
            entries.firstOrNull { it.storageKey.equals(raw, ignoreCase = true) } ?: SYSTEM
    }
}

enum class VoiceLanguage(val storageKey: String, val bcp47Tag: String?) {
    AUTO("auto", null),
    ZH("zh", "zh-CN"),
    EN("en", "en-US");

    companion object {
        fun fromStorage(raw: String?): VoiceLanguage =
            entries.firstOrNull { it.storageKey.equals(raw, ignoreCase = true) } ?: AUTO
    }
}

data class VoiceSettings(
    val engineMode: VoiceEngineMode = VoiceEngineMode.SYSTEM,
    val selectedLocalModelId: String = VoiceModelCatalog.SENSE_VOICE_ID,
    val language: VoiceLanguage = VoiceLanguage.AUTO,
    val autoFallbackToSystem: Boolean = true,
    val unfocusedLongPressEnabled: Boolean = true,
    val autoSendAfterDictate: Boolean = false,
    val polishEnabled: Boolean = false,
    val customVocabularyRaw: String = "",
)

const val MAX_CUSTOM_VOCABULARY_TERMS = 64
const val MAX_CUSTOM_VOCABULARY_TERM_LENGTH = 80

private val CUSTOM_VOCABULARY_DELIMITERS = charArrayOf('\n', '\r', ',', '，', '、', ';', '；') // i18n:allow-cjk (CJK punctuation delimiters)

fun parseCustomVocabularyTerms(raw: String): List<String> {
    if (raw.isBlank()) return emptyList()
    val seen = HashSet<String>()
    val out = ArrayList<String>()
    for (part in raw.split(*CUSTOM_VOCABULARY_DELIMITERS)) {
        val trimmed = part.trim()
        if (trimmed.isEmpty()) continue
        val term = if (trimmed.length > MAX_CUSTOM_VOCABULARY_TERM_LENGTH) {
            trimmed.substring(0, MAX_CUSTOM_VOCABULARY_TERM_LENGTH).trim()
        } else {
            trimmed
        }
        if (term.isEmpty()) continue
        if (seen.add(term.lowercase(Locale.ROOT))) {
            out.add(term)
            if (out.size >= MAX_CUSTOM_VOCABULARY_TERMS) break
        }
    }
    return out
}

fun VoiceSettings.customVocabularyTerms(): List<String> = parseCustomVocabularyTerms(customVocabularyRaw)

fun mergeVoiceHotwords(custom: List<String>, contextual: List<String>): List<String> {
    if (custom.isEmpty() && contextual.isEmpty()) return emptyList()
    val seen = HashSet<String>()
    val out = ArrayList<String>()
    for (raw in custom + contextual) {
        val trimmed = raw.trim()
        if (trimmed.isEmpty()) continue
        val term = if (trimmed.length > MAX_CUSTOM_VOCABULARY_TERM_LENGTH) {
            trimmed.substring(0, MAX_CUSTOM_VOCABULARY_TERM_LENGTH).trim()
        } else {
            trimmed
        }
        if (term.isEmpty()) continue
        if (seen.add(term.lowercase(Locale.ROOT))) {
            out.add(term)
            if (out.size >= MAX_CUSTOM_VOCABULARY_TERMS) break
        }
    }
    return out
}

data class DeviceVoiceCapabilities(
    val apiLevel: Int,
    val totalRamGb: Double,
    val freeStorageGb: Double,
    val isArm64: Boolean,
) {
    companion object {
        private const val BYTES_PER_GB = 1024.0 * 1024.0 * 1024.0

        fun detect(context: Context): DeviceVoiceCapabilities {
            val appCtx = context.applicationContext
            val totalRamGb = runCatching {
                val am = appCtx.getSystemService(Context.ACTIVITY_SERVICE) as? ActivityManager
                val memInfo = ActivityManager.MemoryInfo()
                am?.getMemoryInfo(memInfo)
                memInfo.totalMem / BYTES_PER_GB
            }.getOrDefault(0.0)

            val freeStorageGb = runCatching {
                val stat = StatFs(appCtx.filesDir.absolutePath)
                stat.availableBytes / BYTES_PER_GB
            }.getOrDefault(0.0)

            val isArm64 = Build.SUPPORTED_ABIS.any { it.equals("arm64-v8a", ignoreCase = true) }
            return DeviceVoiceCapabilities(
                apiLevel = Build.VERSION.SDK_INT,
                totalRamGb = totalRamGb,
                freeStorageGb = freeStorageGb,
                isArm64 = isArm64,
            )
        }
    }
}

object VoiceSettingsKeys {
    const val ENGINE_MODE = "pebble.voice.engineMode"
    const val SELECTED_MODEL_ID = "pebble.voice.selectedLocalModelId"
    const val LANGUAGE = "pebble.voice.language"
    const val AUTO_FALLBACK = "pebble.voice.autoFallbackToSystem"
    const val UNFOCUSED_LONG_PRESS = "pebble.voice.unfocusedLongPressEnabled"
    const val AUTO_SEND = "pebble.voice.autoSendAfterDictate"
    const val POLISH_ENABLED = "pebble.voice.polishEnabled"
    const val CUSTOM_VOCABULARY = "pebble.voice.customVocabulary"
}

class VoiceSettingsStore(private val prefs: SharedPreferences) {
    private val _settings = MutableStateFlow(loadFromPrefs(prefs))
    val settings: StateFlow<VoiceSettings> = _settings.asStateFlow()

    val current: VoiceSettings
        get() = _settings.value

    fun reload() {
        _settings.value = loadFromPrefs(prefs)
    }

    fun save(next: VoiceSettings) {
        _settings.value = next
        saveToPrefs(prefs, next)
    }

    fun update(transform: (VoiceSettings) -> VoiceSettings) {
        save(transform(_settings.value))
    }

    fun applySyncedPrefs(synced: ai.pebble.android.data.VoicePrefsConfig) {
        val cur = _settings.value
        var next = cur
        synced.language?.trim()?.lowercase()?.takeIf { it.isNotEmpty() }?.let { raw ->
            val parsed = VoiceLanguage.fromStorage(raw)
            if (next.language != parsed) next = next.copy(language = parsed)
        }
        synced.polishEnabled?.let { enabled ->
            if (next.polishEnabled != enabled) next = next.copy(polishEnabled = enabled)
        }
        synced.customVocabulary?.let { incoming ->
            val normIncoming = parseCustomVocabularyTerms(incoming.joinToString("\n"))
            if (next.customVocabularyTerms() != normIncoming) {
                next = next.copy(customVocabularyRaw = normIncoming.joinToString("\n"))
            }
        }
        if (next != cur) {
            save(next)
        }
    }

    companion object {
        const val PREFS_NAME = "pebble_prefs"

        fun fromContext(context: Context): VoiceSettingsStore {
            val prefs = context.applicationContext.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
            return VoiceSettingsStore(prefs)
        }

        fun loadFromPrefs(prefs: SharedPreferences): VoiceSettings {
            val engine = VoiceEngineMode.fromStorage(prefs.getString(VoiceSettingsKeys.ENGINE_MODE, null))
            val modelId = prefs.getString(VoiceSettingsKeys.SELECTED_MODEL_ID, null)
                ?.trim()
                ?.takeIf { id -> VoiceModelCatalog.findById(id) != null }
                ?: VoiceModelCatalog.SENSE_VOICE_ID
            val lang = VoiceLanguage.fromStorage(prefs.getString(VoiceSettingsKeys.LANGUAGE, null))
            val autoFallback = prefs.getBoolean(VoiceSettingsKeys.AUTO_FALLBACK, true)
            val unfocusedLongPress = prefs.getBoolean(VoiceSettingsKeys.UNFOCUSED_LONG_PRESS, true)
            val autoSend = prefs.getBoolean(VoiceSettingsKeys.AUTO_SEND, false)
            val polishEnabled = prefs.getBoolean(VoiceSettingsKeys.POLISH_ENABLED, false)
            val customVocabularyRaw = prefs.getString(VoiceSettingsKeys.CUSTOM_VOCABULARY, "").orEmpty()
            return VoiceSettings(
                engineMode = engine,
                selectedLocalModelId = modelId,
                language = lang,
                autoFallbackToSystem = autoFallback,
                unfocusedLongPressEnabled = unfocusedLongPress,
                autoSendAfterDictate = autoSend,
                polishEnabled = polishEnabled,
                customVocabularyRaw = customVocabularyRaw,
            )
        }

        fun saveToPrefs(prefs: SharedPreferences, settings: VoiceSettings) {
            prefs.edit()
                .putString(VoiceSettingsKeys.ENGINE_MODE, settings.engineMode.storageKey)
                .putString(VoiceSettingsKeys.SELECTED_MODEL_ID, settings.selectedLocalModelId)
                .putString(VoiceSettingsKeys.LANGUAGE, settings.language.storageKey)
                .putBoolean(VoiceSettingsKeys.AUTO_FALLBACK, settings.autoFallbackToSystem)
                .putBoolean(VoiceSettingsKeys.UNFOCUSED_LONG_PRESS, settings.unfocusedLongPressEnabled)
                .putBoolean(VoiceSettingsKeys.AUTO_SEND, settings.autoSendAfterDictate)
                .putBoolean(VoiceSettingsKeys.POLISH_ENABLED, settings.polishEnabled)
                .putString(VoiceSettingsKeys.CUSTOM_VOCABULARY, settings.customVocabularyRaw)
                .apply()
        }
    }
}
