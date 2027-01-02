package ai.pebble.android.data

import com.sun.net.httpserver.HttpServer
import java.io.File
import java.net.InetSocketAddress
import java.security.MessageDigest
import java.util.concurrent.atomic.AtomicInteger
import java.util.concurrent.atomic.AtomicReference
import kotlinx.serialization.json.Json
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class ApkSelfUpdaterTest {

    @Test
    fun pickAndroidAbiPrefersArm64ThenArmV7ThenX8664ThenUniversal() {
        assertEquals("arm64-v8a", ApkSelfUpdater.pickAndroidAbi(arrayOf("armeabi-v7a", "arm64-v8a", "x86_64")))
        assertEquals("armeabi-v7a", ApkSelfUpdater.pickAndroidAbi(arrayOf("x86_64", "armeabi-v7a")))
        assertEquals("x86_64", ApkSelfUpdater.pickAndroidAbi(arrayOf("x86", "x86_64")))
        assertEquals("universal", ApkSelfUpdater.pickAndroidAbi(arrayOf("x86", "mips")))
        assertEquals("universal", ApkSelfUpdater.pickAndroidAbi(emptyArray()))
        assertEquals("universal", ApkSelfUpdater.pickAndroidAbi(null))
    }

    @Test
    fun normalizeHelpersHandlePrefixesAndWhitespace() {
        assertEquals("0.3.42", ApkSelfUpdater.normalizeVersion("  v0.3.42  "))
        assertEquals("0.3.42", ApkSelfUpdater.normalizeVersion("V0.3.42"))
        assertEquals("abc123", ApkSelfUpdater.normalizeSha256("  SHA256:AbC123  "))
        assertEquals("", ApkSelfUpdater.normalizeSha256("   "))
        assertEquals("", ApkSelfUpdater.normalizeSha256(null))
    }

    @Test
    fun buildMeshArtifactUrlValidatesSchemeAndEncodesParams() {
        assertEquals(
            "http://192.168.1.10:3789/api/update/release-artifact?version=0.3.42&os=android&arch=arm64-v8a&kind=apk",
            ApkSelfUpdater.buildMeshArtifactUrl("http://192.168.1.10:3789/", "v0.3.42", "arm64-v8a"),
        )
        assertEquals(
            "https://hub.example.com/api/update/release-artifact?version=0.3.42&os=android&arch=universal&kind=apk",
            ApkSelfUpdater.buildMeshArtifactUrl("https://hub.example.com", "0.3.42", ""),
        )
        assertNull(ApkSelfUpdater.buildMeshArtifactUrl("", "0.3.42", "arm64-v8a"))
        assertNull(ApkSelfUpdater.buildMeshArtifactUrl("ftp://192.168.1.10", "0.3.42", "arm64-v8a"))
        assertNull(ApkSelfUpdater.buildMeshArtifactUrl("http://192.168.1.10:3789", "   ", "arm64-v8a"))
    }

    @Test
    fun resolveDownloadCandidatesOrdersMeshFirstThenHttpsFallback() {
        val candidates = ApkSelfUpdater.resolveDownloadCandidates(
            hostBaseUrl = "http://192.168.1.10:3789",
            version = "v0.3.42",
            abi = "arm64-v8a",
        )
        assertEquals(2, candidates.size)
        assertEquals("mesh", candidates[0].source)
        assertTrue(candidates[0].attachAuth)
        assertTrue(candidates[0].allowHttp)
        assertTrue(candidates[0].url.startsWith("http://192.168.1.10:3789/api/update/release-artifact?"))

        assertEquals("https", candidates[1].source)
        assertFalse(candidates[1].attachAuth)
        assertFalse(candidates[1].allowHttp)
        assertEquals(
            "https://github.com/jarvisluk/Pebble-Bot/releases/download/v0.3.42/Pebble_0.3.42_android.apk",
            candidates[1].url,
        )
    }

    @Test
    fun resolvePublishedClientUpdateVersionIgnoresUnpublishedYankedAndOlderReleases() {
        assertEquals("", PebbleStore.resolvePublishedClientUpdateVersion("0.3.79", null))

        val older = UpdateStatus(
            currentVersion = "0.4.0",
            hasUpdate = false,
            latest = UpdateReleaseInfo(version = "0.3.70", tag = "v0.3.70"),
        )
        assertEquals("", PebbleStore.resolvePublishedClientUpdateVersion("0.3.79", older))

        val equal = UpdateStatus(
            currentVersion = "0.3.79",
            hasUpdate = false,
            latest = UpdateReleaseInfo(version = "0.3.79", tag = "v0.3.79"),
        )
        assertEquals("", PebbleStore.resolvePublishedClientUpdateVersion("0.3.79", equal))

        val yanked = UpdateStatus(
            currentVersion = "0.3.79",
            hasUpdate = true,
            latest = UpdateReleaseInfo(version = "0.4.0", tag = "v0.4.0", yanked = true),
        )
        assertEquals("", PebbleStore.resolvePublishedClientUpdateVersion("0.3.79", yanked))

        val untagged = UpdateStatus(
            currentVersion = "0.3.79",
            hasUpdate = true,
            latest = UpdateReleaseInfo(version = "0.4.0", tag = ""),
        )
        assertEquals("", PebbleStore.resolvePublishedClientUpdateVersion("0.3.79", untagged))

        val published = UpdateStatus(
            currentVersion = "0.3.79",
            hasUpdate = true,
            latest = UpdateReleaseInfo(version = "0.4.0", tag = "v0.4.0"),
        )
        assertEquals("0.4.0", PebbleStore.resolvePublishedClientUpdateVersion("0.3.79", published))
    }

    @Test
    fun resolveDownloadCandidatesPrefersExplicitHttpsFallbackAndIgnoresInsecureFallback() {
        val explicit = ApkSelfUpdater.resolveDownloadCandidates(
            hostBaseUrl = "",
            version = "0.3.42",
            abi = "arm64-v8a",
            httpsFallbackUrl = "https://cdn.example.com/pebble.apk",
        )
        assertEquals(1, explicit.size)
        assertEquals("https://cdn.example.com/pebble.apk", explicit[0].url)

        val rejectedHttp = ApkSelfUpdater.resolveDownloadCandidates(
            hostBaseUrl = "",
            version = "0.3.42",
            abi = "arm64-v8a",
            httpsFallbackUrl = "http://cdn.example.com/pebble.apk",
        )
        assertEquals(1, rejectedHttp.size)
        assertTrue(rejectedHttp[0].url.startsWith("https://github.com/"))
    }

    @Test
    fun findVerifiedStagedApkHitsCacheOnlyWhenShaMatches() {
        val tmpDir = kotlin.io.path.createTempDirectory("pebble-apk-cache-test").toFile()
        try {
            val payload = "fake-signed-apk-v0.5.0".toByteArray()
            val expectedSha = ApkSelfUpdater.bytesToHex(
                MessageDigest.getInstance("SHA-256").digest(payload),
            )
            val staged = ApkSelfUpdater.stagedApkFile(tmpDir, "v0.5.0")
            assertEquals("0.5.0.apk", staged.name)
            staged.writeBytes(payload)

            val hit = ApkSelfUpdater.findVerifiedStagedApk(tmpDir, "v0.5.0", "SHA256:$expectedSha")
            assertNotNull(hit)
            assertEquals(staged.absolutePath, hit!!.first.absolutePath)
            assertEquals(expectedSha, hit.second)

            assertNull(ApkSelfUpdater.findVerifiedStagedApk(tmpDir, "0.5.0", "0".repeat(64)))
            assertNull(ApkSelfUpdater.findVerifiedStagedApk(tmpDir, "0.5.0", ""))
            assertNull(ApkSelfUpdater.findVerifiedStagedApk(tmpDir, "0.9.9", expectedSha))
        } finally {
            tmpDir.deleteRecursively()
        }
    }

    @Test
    fun stagedAndPartApkFileSanitizeBoundaryCharacters() {
        val tmpDir = kotlin.io.path.createTempDirectory("pebble-apk-name-test").toFile()
        try {
            assertEquals("0.5.0.apk", ApkSelfUpdater.stagedApkFile(tmpDir, "  v0.5.0  ").name)
            assertEquals("0.5.0.apk.part", ApkSelfUpdater.partApkFile(tmpDir, "V0.5.0").name)
            assertEquals("pebble-update.apk", ApkSelfUpdater.stagedApkFile(tmpDir, "   ").name)
            assertEquals("pebble-update.apk.part", ApkSelfUpdater.partApkFile(tmpDir, "").name)
            assertEquals(".._.._1.2.3-beta_1.apk", ApkSelfUpdater.stagedApkFile(tmpDir, "v../../1.2.3-beta+1").name)
            assertEquals(".._.._1.2.3-beta_1.apk.part", ApkSelfUpdater.partApkFile(tmpDir, "v../../1.2.3-beta+1").name)
            assertEquals("1.0_rc_2_x.apk", ApkSelfUpdater.stagedApkFile(tmpDir, "1.0 rc:2/x").name)
        } finally {
            tmpDir.deleteRecursively()
        }
    }

    @Test
    fun cleanupOldUpdatesRemovesStaleApksAndTempFiles() {
        val tmpDir = kotlin.io.path.createTempDirectory("pebble-apk-cleanup-test").toFile()
        try {
            val oldApk = File(tmpDir, "0.4.0.apk").apply { writeText("old") }
            val oldPart = File(tmpDir, "0.4.0.apk.part").apply { writeText("old-part") }
            val staleTmp = File(tmpDir, "pebble-update-123.apk.tmp").apply { writeText("tmp") }
            val keepApk = File(tmpDir, "0.5.0.apk").apply { writeText("keep") }
            val keepPart = File(tmpDir, "0.5.0.apk.part").apply { writeText("keep-part") }
            val unrelated = File(tmpDir, "notes.txt").apply { writeText("keep-unrelated") }

            ApkSelfUpdater.cleanupOldUpdates(tmpDir, "v0.5.0")

            assertFalse(oldApk.exists())
            assertFalse(oldPart.exists())
            assertFalse(staleTmp.exists())
            assertTrue(keepApk.exists())
            assertTrue(keepPart.exists())
            assertTrue(unrelated.exists())

            // Boundary characters in keepVersion match sanitized apk/part filenames.
            val sanitizedKeep = File(tmpDir, "1.0_beta_1.apk").apply { writeText("sanitized") }
            val sanitizedPart = File(tmpDir, "1.0_beta_1.apk.part").apply { writeText("sanitized-part") }
            ApkSelfUpdater.cleanupOldUpdates(tmpDir, "v1.0+beta:1")
            assertFalse(keepApk.exists())
            assertFalse(keepPart.exists())
            assertTrue(sanitizedKeep.exists())
            assertTrue(sanitizedPart.exists())
            assertTrue(unrelated.exists())
        } finally {
            tmpDir.deleteRecursively()
        }
    }

    @Test
    fun downloadFileResumesPartialContentAndHandles200And416() {
        val tmpDir = kotlin.io.path.createTempDirectory("pebble-apk-resume-test").toFile()
        val fullPayload = "0123456789abcdefghijklmnopqrstuvwxyz".toByteArray()
        val fullSha = ApkSelfUpdater.bytesToHex(MessageDigest.getInstance("SHA-256").digest(fullPayload))
        val lastRange = AtomicReference<String?>(null)
        val requests = AtomicInteger(0)

        val server = HttpServer.create(InetSocketAddress("127.0.0.1", 0), 0)
        server.createContext("/resume.apk") { exchange ->
            requests.incrementAndGet()
            val range = exchange.requestHeaders.getFirst("Range")
            lastRange.set(range)
            if (range != null && range.startsWith("bytes=")) {
                val start = range.removePrefix("bytes=").substringBefore("-").toInt()
                val slice = fullPayload.copyOfRange(start, fullPayload.size)
                exchange.responseHeaders.add("Content-Range", "bytes $start-${fullPayload.size - 1}/${fullPayload.size}")
                exchange.sendResponseHeaders(206, slice.size.toLong())
                exchange.responseBody.use { it.write(slice) }
            } else {
                exchange.sendResponseHeaders(200, fullPayload.size.toLong())
                exchange.responseBody.use { it.write(fullPayload) }
            }
        }
        server.createContext("/full200.apk") { exchange ->
            exchange.sendResponseHeaders(200, fullPayload.size.toLong())
            exchange.responseBody.use { it.write(fullPayload) }
        }
        val hits416 = AtomicInteger(0)
        server.createContext("/range416.apk") { exchange ->
            val n = hits416.incrementAndGet()
            if (n == 1) {
                exchange.sendResponseHeaders(416, -1)
                exchange.close()
            } else {
                exchange.sendResponseHeaders(200, fullPayload.size.toLong())
                exchange.responseBody.use { it.write(fullPayload) }
            }
        }
        server.start()

        try {
            val base = "http://127.0.0.1:${server.address.port}"

            // 1. 206 Partial Content resume appends and verifies full SHA-256.
            val part206 = ApkSelfUpdater.partApkFile(tmpDir, "0.5.0")
            part206.writeBytes(fullPayload.copyOfRange(0, 10))
            val res206 = ApkSelfUpdater.downloadFile(
                startUrl = "$base/resume.apk",
                dest = part206,
                authToken = "",
                allowHttp = true,
                defaultSource = "mesh",
                defaultVersion = "0.5.0",
                ifNoneMatchSha = fullSha,
                onProgress = null,
            )
            assertEquals("bytes=10-", lastRange.get())
            assertEquals(fullSha, res206.sha256)
            assertEquals(String(fullPayload), part206.readText())

            // 2. 200 OK cleanly truncates existing .part and writes from byte 0.
            val part200 = ApkSelfUpdater.partApkFile(tmpDir, "0.6.0")
            part200.writeText("stale-partial-garbage")
            val res200 = ApkSelfUpdater.downloadFile(
                startUrl = "$base/full200.apk",
                dest = part200,
                authToken = "",
                allowHttp = true,
                defaultSource = "mesh",
                defaultVersion = "0.6.0",
                onProgress = null,
            )
            assertEquals(fullSha, res200.sha256)
            assertEquals(String(fullPayload), part200.readText())

            // 3. 416 Range Not Satisfiable truncates and retries from byte 0.
            val part416 = ApkSelfUpdater.partApkFile(tmpDir, "0.7.0")
            part416.writeBytes(ByteArray(fullPayload.size + 50))
            val res416 = ApkSelfUpdater.downloadFile(
                startUrl = "$base/range416.apk",
                dest = part416,
                authToken = "",
                allowHttp = true,
                defaultSource = "mesh",
                defaultVersion = "0.7.0",
                onProgress = null,
            )
            assertEquals(2, hits416.get())
            assertEquals(fullSha, res416.sha256)
            assertEquals(String(fullPayload), part416.readText())
        } finally {
            server.stop(0)
            tmpDir.deleteRecursively()
        }
    }

    @Test
    fun updateConfigDefaultsAndExplicitFalsePreserved() {
        val json = Json { ignoreUnknownKeys = true }

        // Default constructor turns autoCheck, autoApply, and autoFollowPeers on.
        val def = UpdateConfig()
        assertTrue(def.autoCheck)
        assertTrue(def.autoApply)
        assertTrue(def.autoFollowPeers)

        // Legacy payload omitting boolean switches defaults all of them to true.
        val legacy = json.decodeFromString(UpdateConfig.serializer(), """{"interval":"6h","channel":"stable"}""")
        assertTrue(legacy.autoCheck)
        assertTrue(legacy.autoApply)
        assertTrue(legacy.autoFollowPeers)

        // Explicit false values are strictly preserved.
        val explicitOff = json.decodeFromString(
            UpdateConfig.serializer(),
            """{"autoCheck":false,"autoApply":false,"autoFollowPeers":false,"interval":"6h","channel":"stable"}""",
        )
        assertFalse(explicitOff.autoCheck)
        assertFalse(explicitOff.autoApply)
        assertFalse(explicitOff.autoFollowPeers)
    }
}
