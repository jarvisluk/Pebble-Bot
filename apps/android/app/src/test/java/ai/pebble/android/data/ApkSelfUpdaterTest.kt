package ai.pebble.android.data

import java.io.File
import java.security.MessageDigest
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
            "https://github.com/jarvisluk/Pebble-Bot/releases/download/v0.3.42/Pebble-Android-0.3.42-arm64-v8a.apk",
            candidates[1].url,
        )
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
}
