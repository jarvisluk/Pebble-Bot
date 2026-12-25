package ai.pebble.android.voice

import android.content.Context
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.launch
import okhttp3.OkHttpClient
import okhttp3.Request
import java.io.File
import java.io.FileOutputStream
import java.io.InputStream
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.TimeUnit

sealed interface VoiceModelDownloadState {
    data object Idle : VoiceModelDownloadState
    data class Downloading(
        val progressPct: Int,
        val bytesDownloaded: Long,
        val totalBytes: Long,
    ) : VoiceModelDownloadState
    data class Installed(val dirPath: String, val sizeBytes: Long) : VoiceModelDownloadState
    data class Error(val message: String, val lowDiskGb: Double? = null) : VoiceModelDownloadState
}

class VoiceModelManager(
    private val modelsRootDir: File,
    private val capabilitiesProvider: () -> DeviceVoiceCapabilities,
    private val httpClient: OkHttpClient = defaultHttpClient(),
    private val fileDownloader: ((url: String, onResponse: (contentLength: Long, input: InputStream) -> Unit) -> Unit)? = null,
    private val ioDispatcher: CoroutineDispatcher = Dispatchers.IO,
    private val catalog: List<VoiceModelSpec> = VoiceModelCatalog.ALL,
) {
    private val scope = CoroutineScope(SupervisorJob() + ioDispatcher)
    private val activeJobs = ConcurrentHashMap<String, Job>()
    private val _states = MutableStateFlow<Map<String, VoiceModelDownloadState>>(emptyMap())
    val states: StateFlow<Map<String, VoiceModelDownloadState>> = _states.asStateFlow()

    init {
        refreshInstalledStates()
    }

    private fun findSpec(modelId: String): VoiceModelSpec? = catalog.firstOrNull { it.id == modelId }

    fun modelDir(modelId: String): File = File(modelsRootDir, modelId)

    fun isModelInstalled(modelId: String): Boolean {
        val spec = findSpec(modelId) ?: return false
        val dir = modelDir(modelId)
        if (!dir.isDirectory) return false
        return spec.files.all { fileSpec ->
            val f = File(dir, fileSpec.filename)
            f.isFile && f.length() >= fileSpec.minBytes
        }
    }

    fun installedSizeBytes(modelId: String): Long {
        val dir = modelDir(modelId)
        if (!dir.isDirectory) return 0L
        return dir.walkTopDown().filter { it.isFile }.sumOf { it.length() }
    }

    fun refreshInstalledStates() {
        val next = _states.value.toMutableMap()
        for (spec in catalog) {
            if (activeJobs.containsKey(spec.id)) continue
            next[spec.id] = if (isModelInstalled(spec.id)) {
                VoiceModelDownloadState.Installed(
                    dirPath = modelDir(spec.id).absolutePath,
                    sizeBytes = installedSizeBytes(spec.id),
                )
            } else {
                VoiceModelDownloadState.Idle
            }
        }
        _states.value = next
    }

    fun startDownload(modelId: String) {
        val spec = findSpec(modelId) ?: return
        if (activeJobs.containsKey(modelId)) return

        val caps = capabilitiesProvider()
        when (val avail = VoiceModelCatalog.evaluateAvailability(spec, caps)) {
            is VoiceModelAvailability.UnsupportedRam -> {
                updateState(
                    modelId,
                    VoiceModelDownloadState.Error(
                        message = "Requires at least ${avail.minRamGb.toInt()} GB RAM",
                    ),
                )
                return
            }
            is VoiceModelAvailability.LowDisk -> {
                updateState(
                    modelId,
                    VoiceModelDownloadState.Error(
                        message = "Need at least ${VoiceModelCatalog.formatRequiredStorageGb(avail.minFreeStorageGb)} GB free storage",
                        lowDiskGb = avail.minFreeStorageGb,
                    ),
                )
                return
            }
            VoiceModelAvailability.Available -> Unit
        }

        updateState(modelId, VoiceModelDownloadState.Downloading(0, 0L, spec.approxSizeMb * 1024L * 1024L))
        val job = scope.launch(start = CoroutineStart.LAZY) {
            val targetDir = modelDir(modelId)
            val tmpDir = File(modelsRootDir, ".tmp_$modelId")
            try {
                if (tmpDir.exists()) tmpDir.deleteRecursively()
                if (!tmpDir.mkdirs()) {
                    throw IllegalStateException("Cannot create temp directory for $modelId")
                }

                val totalEstimatedBytes = spec.approxSizeMb * 1024L * 1024L
                var downloadedSoFar = 0L

                for (fileSpec in spec.files) {
                    val downloadBlock: (contentLength: Long, input: InputStream) -> Unit = { contentLen, input ->
                        val effectiveTotal = if (contentLen > 0L) {
                            maxOf(totalEstimatedBytes, downloadedSoFar + contentLen)
                        } else {
                            totalEstimatedBytes
                        }

                        val destFile = File(tmpDir, fileSpec.filename)
                        input.use { stream ->
                            FileOutputStream(destFile).use { output ->
                                val buf = ByteArray(64 * 1024)
                                var lastReportedPct = -1
                                while (true) {
                                    if (!activeJobs.containsKey(modelId)) {
                                        throw CancellationException("Download cancelled")
                                    }
                                    val read = stream.read(buf)
                                    if (!activeJobs.containsKey(modelId)) {
                                        throw CancellationException("Download cancelled")
                                    }
                                    if (read <= 0) break
                                    output.write(buf, 0, read)
                                    downloadedSoFar += read
                                    val pct = ((downloadedSoFar * 100L) / effectiveTotal.coerceAtLeast(1L))
                                        .toInt()
                                        .coerceIn(0, 99)
                                    if (pct != lastReportedPct) {
                                        lastReportedPct = pct
                                        updateState(
                                            modelId,
                                            VoiceModelDownloadState.Downloading(
                                                progressPct = pct,
                                                bytesDownloaded = downloadedSoFar,
                                                totalBytes = effectiveTotal,
                                            ),
                                        )
                                    }
                                }
                                output.flush()
                            }
                        }

                        if (destFile.length() < fileSpec.minBytes) {
                            throw IllegalStateException("Downloaded file ${fileSpec.filename} is incomplete (${destFile.length()} bytes)")
                        }
                    }

                    val customDownloader = fileDownloader
                    if (customDownloader != null) {
                        customDownloader(fileSpec.url, downloadBlock)
                    } else {
                        val req = Request.Builder().url(fileSpec.url).get().build()
                        val call = httpClient.newCall(req)
                        call.execute().use { resp ->
                            if (!resp.isSuccessful) {
                                throw IllegalStateException("Download failed (HTTP ${resp.code}) for ${fileSpec.filename}")
                            }
                            val body = resp.body ?: throw IllegalStateException("Empty body for ${fileSpec.filename}")
                            downloadBlock(body.contentLength(), body.byteStream())
                        }
                    }
                }

                if (targetDir.exists()) targetDir.deleteRecursively()
                targetDir.parentFile?.mkdirs()
                if (!tmpDir.renameTo(targetDir)) {
                    tmpDir.copyRecursively(targetDir, overwrite = true)
                    tmpDir.deleteRecursively()
                }

                updateState(
                    modelId,
                    VoiceModelDownloadState.Installed(
                        dirPath = targetDir.absolutePath,
                        sizeBytes = installedSizeBytes(modelId),
                    ),
                )
            } catch (ce: CancellationException) {
                tmpDir.deleteRecursively()
                updateState(modelId, VoiceModelDownloadState.Idle)
                throw ce
            } catch (t: Throwable) {
                tmpDir.deleteRecursively()
                if (!activeJobs.containsKey(modelId)) {
                    updateState(modelId, VoiceModelDownloadState.Idle)
                } else {
                    updateState(
                        modelId,
                        VoiceModelDownloadState.Error(t.message ?: "Download failed"),
                    )
                }
            } finally {
                activeJobs.remove(modelId)
            }
        }
        activeJobs[modelId] = job
        job.start()
    }

    fun cancelDownload(modelId: String) {
        val job = activeJobs.remove(modelId)
        job?.cancel()
        File(modelsRootDir, ".tmp_$modelId").deleteRecursively()
        if (!isModelInstalled(modelId)) {
            updateState(modelId, VoiceModelDownloadState.Idle)
        }
    }

    fun deleteModel(modelId: String) {
        cancelDownload(modelId)
        val dir = modelDir(modelId)
        if (dir.exists()) {
            dir.deleteRecursively()
        }
        updateState(modelId, VoiceModelDownloadState.Idle)
    }

    private fun updateState(modelId: String, state: VoiceModelDownloadState) {
        val next = _states.value.toMutableMap()
        next[modelId] = state
        _states.value = next
    }

    companion object {
        fun fromContext(context: Context): VoiceModelManager {
            val appCtx = context.applicationContext
            return VoiceModelManager(
                modelsRootDir = File(appCtx.filesDir, "voice_models"),
                capabilitiesProvider = { DeviceVoiceCapabilities.detect(appCtx) },
            )
        }

        private fun defaultHttpClient(): OkHttpClient =
            OkHttpClient.Builder()
                .connectTimeout(20, TimeUnit.SECONDS)
                .readTimeout(120, TimeUnit.SECONDS)
                .followRedirects(true)
                .followSslRedirects(true)
                .build()
    }
}
