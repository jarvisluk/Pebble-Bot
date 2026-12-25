package ai.pebble.android.voice

data class VoiceModelFile(
    val filename: String,
    val url: String,
    val minBytes: Long = 1L,
)

data class VoiceModelSpec(
    val id: String,
    val nameKey: String,
    val descKey: String,
    val approxSizeMb: Int,
    val minRamGb: Double,
    val minFreeStorageGb: Double,
    val recommended: Boolean,
    val requiresArm64: Boolean,
    val files: List<VoiceModelFile>,
)

sealed interface VoiceModelAvailability {
    data object Available : VoiceModelAvailability
    data class UnsupportedRam(val minRamGb: Double) : VoiceModelAvailability
    data class LowDisk(val minFreeStorageGb: Double) : VoiceModelAvailability
}

object VoiceModelCatalog {
    const val SENSE_VOICE_ID = "sensevoice-small-int8"
    const val QWEN3_ASR_06B_ID = "qwen3-asr-0.6b-q4"

    val SENSE_VOICE_SMALL_INT8 = VoiceModelSpec(
        id = SENSE_VOICE_ID,
        nameKey = "voiceModelSenseVoice",
        descKey = "voiceModelSenseVoiceDesc",
        approxSizeMb = 200,
        minRamGb = 0.0,
        minFreeStorageGb = 1.0,
        recommended = true,
        requiresArm64 = true,
        files = listOf(
            VoiceModelFile(
                filename = "model.int8.onnx",
                url = "https://huggingface.co/csukuangfj/sherpa-onnx-sense-voice-zh-en-ja-ko-yue-2024-07-17/resolve/main/model.int8.onnx",
                minBytes = 10_000_000L,
            ),
            VoiceModelFile(
                filename = "tokens.txt",
                url = "https://huggingface.co/csukuangfj/sherpa-onnx-sense-voice-zh-en-ja-ko-yue-2024-07-17/resolve/main/tokens.txt",
                minBytes = 1_000L,
            ),
        ),
    )

    val QWEN3_ASR_06B_Q4 = VoiceModelSpec(
        id = QWEN3_ASR_06B_ID,
        nameKey = "voiceModelQwen06bOnnx",
        descKey = "voiceModelQwen06bOnnxDesc",
        approxSizeMb = 500,
        minRamGb = 12.0,
        minFreeStorageGb = 2.0,
        recommended = false,
        requiresArm64 = true,
        files = listOf(
            VoiceModelFile(
                filename = "model_q4.onnx",
                url = "https://huggingface.co/onnx-community/Qwen3-ASR-0.6B/resolve/main/onnx/model_q4.onnx",
                minBytes = 50_000_000L,
            ),
            VoiceModelFile(
                filename = "tokenizer.json",
                url = "https://huggingface.co/onnx-community/Qwen3-ASR-0.6B/resolve/main/tokenizer.json",
                minBytes = 1_000L,
            ),
        ),
    )

    val ALL: List<VoiceModelSpec> = listOf(
        SENSE_VOICE_SMALL_INT8,
        QWEN3_ASR_06B_Q4,
    )

    fun findById(id: String): VoiceModelSpec? = ALL.firstOrNull { it.id == id }

    fun evaluateAvailability(
        spec: VoiceModelSpec,
        capabilities: DeviceVoiceCapabilities,
    ): VoiceModelAvailability {
        if (spec.minRamGb > 0.0 && capabilities.totalRamGb < spec.minRamGb) {
            return VoiceModelAvailability.UnsupportedRam(spec.minRamGb)
        }
        if (capabilities.freeStorageGb < spec.minFreeStorageGb) {
            return VoiceModelAvailability.LowDisk(spec.minFreeStorageGb)
        }
        return VoiceModelAvailability.Available
    }

    fun formatRequiredStorageGb(value: Double): String {
        val rounded = value.toInt()
        return if (value == rounded.toDouble()) rounded.toString() else "%.1f".format(value)
    }
}
