package ai.pebble.android.voice

import kotlinx.coroutines.Dispatchers
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import java.io.ByteArrayInputStream
import java.io.File
import java.io.InputStream
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit

class VoiceModelManagerTest {
    private lateinit var tempRoot: File

    private val testSpec = VoiceModelSpec(
        id = "test-model",
        nameKey = "testModel",
        descKey = "testModelDesc",
        approxSizeMb = 1,
        minRamGb = 0.0,
        minFreeStorageGb = 1.0,
        recommended = true,
        requiresArm64 = false,
        files = listOf(
            VoiceModelFile(filename = "weights.bin", url = "https://example.test/weights.bin", minBytes = 128L),
            VoiceModelFile(filename = "tokens.txt", url = "https://example.test/tokens.txt", minBytes = 32L),
        ),
    )

    private val highRamSpec = testSpec.copy(
        id = "high-ram-model",
        minRamGb = 12.0,
        minFreeStorageGb = 2.0,
    )

    @Before
    fun setUp() {
        tempRoot = kotlin.io.path.createTempDirectory("voice-model-mgr-test").toFile()
    }

    @After
    fun tearDown() {
        tempRoot.deleteRecursively()
    }

    @Test
    fun startDownload_gatesOnInsufficientRam() {
        var downloaderCalled = false
        val mgr = VoiceModelManager(
            modelsRootDir = tempRoot,
            capabilitiesProvider = { DeviceVoiceCapabilities(apiLevel = 34, totalRamGb = 8.0, freeStorageGb = 10.0, isArm64 = true) },
            fileDownloader = { _, _ -> downloaderCalled = true },
            ioDispatcher = Dispatchers.Unconfined,
            catalog = listOf(highRamSpec),
        )

        mgr.startDownload(highRamSpec.id)
        val state = mgr.states.value[highRamSpec.id]
        assertTrue(state is VoiceModelDownloadState.Error)
        val err = state as VoiceModelDownloadState.Error
        assertTrue(err.message.contains("12"))
        assertFalse(downloaderCalled)
    }

    @Test
    fun startDownload_gatesOnLowDiskAndSetsLowDiskGb() {
        var downloaderCalled = false
        val mgr = VoiceModelManager(
            modelsRootDir = tempRoot,
            capabilitiesProvider = { DeviceVoiceCapabilities(apiLevel = 34, totalRamGb = 16.0, freeStorageGb = 0.5, isArm64 = true) },
            fileDownloader = { _, _ -> downloaderCalled = true },
            ioDispatcher = Dispatchers.Unconfined,
            catalog = listOf(testSpec),
        )

        mgr.startDownload(testSpec.id)
        val state = mgr.states.value[testSpec.id]
        assertTrue(state is VoiceModelDownloadState.Error)
        val err = state as VoiceModelDownloadState.Error
        assertEquals(1.0, err.lowDiskGb)
        assertFalse(downloaderCalled)
    }

    @Test
    fun startDownload_multiFileReportsMonotonicProgressAndInstalls() {
        val payloads = mapOf(
            "https://example.test/weights.bin" to ByteArray(256 * 1024) { 1 },
            "https://example.test/tokens.txt" to ByteArray(128 * 1024) { 2 },
        )
        val observed = mutableListOf<Int>()
        lateinit var trackedMgr: VoiceModelManager
        trackedMgr = VoiceModelManager(
            modelsRootDir = tempRoot,
            capabilitiesProvider = { DeviceVoiceCapabilities(apiLevel = 34, totalRamGb = 16.0, freeStorageGb = 10.0, isArm64 = true) },
            fileDownloader = { url, onResponse ->
                val data = payloads.getValue(url)
                val stream = object : InputStream() {
                    private var pos = 0
                    override fun read(): Int = if (pos >= data.size) -1 else data[pos++].toInt() and 0xFF
                    override fun read(b: ByteArray, off: Int, len: Int): Int {
                        val st = trackedMgr.states.value[testSpec.id]
                        if (st is VoiceModelDownloadState.Downloading) {
                            observed.add(st.progressPct)
                        }
                        if (pos >= data.size) return -1
                        val n = minOf(len, 64 * 1024, data.size - pos)
                        System.arraycopy(data, pos, b, off, n)
                        pos += n
                        return n
                    }
                }
                onResponse(data.size.toLong(), stream)
            },
            ioDispatcher = Dispatchers.Unconfined,
            catalog = listOf(testSpec),
        )

        trackedMgr.startDownload(testSpec.id)
        val finalState = trackedMgr.states.value[testSpec.id]
        assertTrue("Expected Installed but got $finalState", finalState is VoiceModelDownloadState.Installed)
        assertTrue(trackedMgr.isModelInstalled(testSpec.id))
        assertFalse(File(tempRoot, ".tmp_${testSpec.id}").exists())

        assertTrue("Expected at least one Downloading progress update", observed.isNotEmpty())
        for (i in 1 until observed.size) {
            assertTrue("Progress must be monotonic non-decreasing: $observed", observed[i] >= observed[i - 1])
        }
    }

    @Test
    fun startDownload_rejectsIncompleteFileBelowMinBytesAndCleansTmp() {
        val mgr = VoiceModelManager(
            modelsRootDir = tempRoot,
            capabilitiesProvider = { DeviceVoiceCapabilities(apiLevel = 34, totalRamGb = 16.0, freeStorageGb = 10.0, isArm64 = true) },
            fileDownloader = { url, onResponse ->
                val data = if (url.endsWith("weights.bin")) ByteArray(10) else ByteArray(64)
                onResponse(data.size.toLong(), ByteArrayInputStream(data))
            },
            ioDispatcher = Dispatchers.Unconfined,
            catalog = listOf(testSpec),
        )

        mgr.startDownload(testSpec.id)
        val state = mgr.states.value[testSpec.id]
        assertTrue(state is VoiceModelDownloadState.Error)
        assertTrue((state as VoiceModelDownloadState.Error).message.contains("incomplete"))
        assertFalse(mgr.isModelInstalled(testSpec.id))
        assertFalse(File(tempRoot, ".tmp_${testSpec.id}").exists())
    }

    @Test
    fun cancelDownload_cleansTempDirAndResetsToIdle() {
        val started = CountDownLatch(1)
        val release = CountDownLatch(1)
        val finished = CountDownLatch(1)

        val mgr = VoiceModelManager(
            modelsRootDir = tempRoot,
            capabilitiesProvider = { DeviceVoiceCapabilities(apiLevel = 34, totalRamGb = 16.0, freeStorageGb = 10.0, isArm64 = true) },
            fileDownloader = { _, onResponse ->
                try {
                    val blockingStream = object : InputStream() {
                        private var emitted = false
                        override fun read(): Int = if (emitted) -1 else { emitted = true; 1 }
                        override fun read(b: ByteArray, off: Int, len: Int): Int {
                            if (!emitted) {
                                emitted = true
                                b[off] = 1
                                return 1
                            }
                            started.countDown()
                            release.await(5, TimeUnit.SECONDS)
                            return -1
                        }
                    }
                    onResponse(1024L, blockingStream)
                } finally {
                    finished.countDown()
                }
            },
            ioDispatcher = Dispatchers.IO,
            catalog = listOf(testSpec),
        )

        mgr.startDownload(testSpec.id)
        assertTrue("Downloader should have started", started.await(5, TimeUnit.SECONDS))

        mgr.cancelDownload(testSpec.id)
        release.countDown()
        assertTrue("Downloader should have stopped", finished.await(2, TimeUnit.SECONDS))

        val tmpDir = File(tempRoot, ".tmp_${testSpec.id}")
        assertEquals(VoiceModelDownloadState.Idle, mgr.states.value[testSpec.id])
        assertFalse(tmpDir.exists())
        assertFalse(mgr.isModelInstalled(testSpec.id))
    }

    @Test
    fun deleteModel_removesInstalledFilesAndResetsStateToIdle() {
        val mgr = VoiceModelManager(
            modelsRootDir = tempRoot,
            capabilitiesProvider = { DeviceVoiceCapabilities(apiLevel = 34, totalRamGb = 16.0, freeStorageGb = 10.0, isArm64 = true) },
            fileDownloader = { url, onResponse ->
                val data = if (url.endsWith("weights.bin")) ByteArray(256) else ByteArray(64)
                onResponse(data.size.toLong(), ByteArrayInputStream(data))
            },
            ioDispatcher = Dispatchers.Unconfined,
            catalog = listOf(testSpec),
        )

        mgr.startDownload(testSpec.id)
        assertTrue(mgr.isModelInstalled(testSpec.id))
        assertTrue(mgr.states.value[testSpec.id] is VoiceModelDownloadState.Installed)

        mgr.deleteModel(testSpec.id)
        assertFalse(mgr.isModelInstalled(testSpec.id))
        assertFalse(mgr.modelDir(testSpec.id).exists())
        assertEquals(VoiceModelDownloadState.Idle, mgr.states.value[testSpec.id])
    }

    @Test
    fun isModelInstalled_detectsMissingOrTruncatedFiles() {
        val mgr = VoiceModelManager(
            modelsRootDir = tempRoot,
            capabilitiesProvider = { DeviceVoiceCapabilities(apiLevel = 34, totalRamGb = 16.0, freeStorageGb = 10.0, isArm64 = true) },
            ioDispatcher = Dispatchers.Unconfined,
            catalog = listOf(testSpec),
        )

        assertFalse(mgr.isModelInstalled(testSpec.id))

        val dir = mgr.modelDir(testSpec.id).apply { mkdirs() }
        // Only one file present
        File(dir, "weights.bin").writeBytes(ByteArray(200))
        assertFalse(mgr.isModelInstalled(testSpec.id))

        // Both files present, second truncated
        File(dir, "tokens.txt").writeBytes(ByteArray(10))
        assertFalse(mgr.isModelInstalled(testSpec.id))

        // Both files meet minBytes
        File(dir, "tokens.txt").writeBytes(ByteArray(32))
        assertTrue(mgr.isModelInstalled(testSpec.id))
    }
}
