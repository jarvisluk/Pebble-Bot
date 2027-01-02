package ai.pebble.android.data

import android.content.Context
import android.content.Intent
import android.content.pm.PackageInfo
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import android.provider.Settings
import androidx.core.content.FileProvider
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import java.io.File
import java.io.FileOutputStream
import java.net.HttpURLConnection
import java.net.URL
import java.net.URLEncoder
import java.security.MessageDigest

/**
 * Result of downloading, verifying, and staging a signed Android APK update.
 */
sealed class ApkUpdateResult {
    data class ReadyToInstall(
        val apkFile: File,
        val sha256: String,
        val signerFingerprints: Set<String>,
        val source: String = "https",
        val version: String = "",
    ) : ApkUpdateResult()
    data class PermissionRequired(val settingsIntent: Intent, val apkFile: File) : ApkUpdateResult()
    data class Error(val code: String, val message: String) : ApkUpdateResult()
}

internal data class ApkDownloadCandidate(
    val url: String,
    val source: String,
    val attachAuth: Boolean,
    val allowHttp: Boolean,
)

internal data class DownloadedApk(
    val sha256: String,
    val headerSha256: String,
    val source: String,
    val version: String,
)

/**
 * In-app signed APK self-updater:
 * 1. Tries authenticated Mesh Host artifact endpoint first (when connected), then falls back to HTTPS GitHub Releases.
 * 2. Verifies SHA-256 digest against expectedSha256 or X-Pebble-Update-SHA256 header (when provided).
 * 3. ALWAYS verifies APK signing certificate SHA-256 fingerprint matches the currently installed package.
 * 4. Checks REQUEST_INSTALL_PACKAGES permission on API 26+ and returns guidance intent if needed.
 * 5. Launches system PackageInstaller via FileProvider ("${packageName}.fileprovider").
 */
object ApkSelfUpdater {
    private const val CONNECT_TIMEOUT_MS = 15_000
    private const val READ_TIMEOUT_MS = 60_000
    private const val MAX_REDIRECTS = 5
    private const val GITHUB_RELEASES_DOWNLOAD_BASE = "https://github.com/jarvisluk/Pebble-Bot/releases/download"

    fun pickAndroidAbi(supportedAbis: Array<String>? = Build.SUPPORTED_ABIS): String {
        val abis = supportedAbis?.map { it.trim().lowercase() }?.filter { it.isNotEmpty() }.orEmpty()
        return when {
            "arm64-v8a" in abis -> "arm64-v8a"
            "armeabi-v7a" in abis -> "armeabi-v7a"
            "x86_64" in abis -> "x86_64"
            else -> "universal"
        }
    }

    internal fun normalizeVersion(raw: String): String =
        raw.trim().removePrefix("v").removePrefix("V")

    internal fun normalizeSha256(raw: String?): String =
        raw?.trim()?.lowercase()?.removePrefix("sha256:")?.takeIf { it.isNotEmpty() }.orEmpty()

    internal fun isAllowedMeshUrl(rawUrl: String): Boolean {
        val trimmed = rawUrl.trim()
        if (trimmed.isEmpty()) return false
        val parsed = runCatching { URL(trimmed) }.getOrNull() ?: return false
        val scheme = parsed.protocol.lowercase()
        return (scheme == "http" || scheme == "https") && !parsed.host.isNullOrBlank()
    }

    internal fun buildMeshArtifactUrl(
        hostBaseUrl: String,
        version: String,
        abi: String = pickAndroidAbi(),
    ): String? {
        val cleanBase = hostBaseUrl.trim().trimEnd('/')
        val cleanVer = normalizeVersion(version)
        val cleanAbi = abi.trim().lowercase().ifEmpty { "universal" }
        if (cleanBase.isEmpty() || cleanVer.isEmpty() || !isAllowedMeshUrl(cleanBase)) return null
        val qVer = URLEncoder.encode(cleanVer, "UTF-8")
        val qAbi = URLEncoder.encode(cleanAbi, "UTF-8")
        return "$cleanBase/api/update/release-artifact?version=$qVer&os=android&arch=$qAbi&kind=apk"
    }

    internal fun buildHttpsFallbackUrl(
        version: String,
        @Suppress("UNUSED_PARAMETER") abi: String = pickAndroidAbi(),
    ): String? {
        val cleanVer = normalizeVersion(version)
        if (cleanVer.isEmpty()) return null
        return "$GITHUB_RELEASES_DOWNLOAD_BASE/v$cleanVer/Pebble_${cleanVer}_android.apk"
    }

    internal fun resolveDownloadCandidates(
        hostBaseUrl: String,
        version: String,
        abi: String = pickAndroidAbi(),
        httpsFallbackUrl: String? = null,
    ): List<ApkDownloadCandidate> = buildList {
        buildMeshArtifactUrl(hostBaseUrl, version, abi)?.let { meshUrl ->
            add(ApkDownloadCandidate(url = meshUrl, source = "mesh", attachAuth = true, allowHttp = true))
        }
        val explicitHttps = httpsFallbackUrl?.trim()?.takeIf { it.startsWith("https://", ignoreCase = true) }
        val fallback = explicitHttps ?: buildHttpsFallbackUrl(version, abi)
        if (!fallback.isNullOrBlank()) {
            add(ApkDownloadCandidate(url = fallback, source = "https", attachAuth = false, allowHttp = false))
        }
    }

    fun canRequestPackageInstalls(context: Context): Boolean =
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            context.packageManager.canRequestPackageInstalls()
        } else {
            true
        }

    fun buildInstallPermissionIntent(context: Context): Intent =
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            Intent(Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES, Uri.parse("package:${context.packageName}"))
                .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        } else {
            Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, Uri.parse("package:${context.packageName}"))
                .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        }

    fun buildInstallIntent(context: Context, apkFile: File): Intent {
        val uri = FileProvider.getUriForFile(context, "${context.packageName}.fileprovider", apkFile)
        return Intent(Intent.ACTION_VIEW).apply {
            setDataAndType(uri, "application/vnd.android.package-archive")
            addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
            addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        }
    }

    fun launchInstall(context: Context, apkFile: File): Boolean =
        runCatching {
            context.startActivity(buildInstallIntent(context, apkFile))
            true
        }.getOrDefault(false)

    suspend fun downloadAndVerify(
        context: Context,
        downloadUrl: String,
        expectedSha256: String? = null,
        onProgress: ((Int) -> Unit)? = null,
    ): ApkUpdateResult = withContext(Dispatchers.IO) {
        val uri = runCatching { Uri.parse(downloadUrl) }.getOrNull()
        if (uri == null || uri.scheme?.lowercase() != "https") {
            return@withContext ApkUpdateResult.Error("insecure_url", "APK download URL must use HTTPS.")
        }
        downloadAndVerifySingleCandidate(
            context = context,
            candidate = ApkDownloadCandidate(url = downloadUrl, source = "https", attachAuth = false, allowHttp = false),
            authToken = "",
            version = "",
            expectedSha256 = expectedSha256,
            onProgress = onProgress,
        )
    }

    suspend fun downloadAndVerifyFromMeshOrHttps(
        context: Context,
        hostBaseUrl: String,
        authToken: String,
        version: String,
        abi: String = pickAndroidAbi(),
        httpsFallbackUrl: String? = null,
        expectedSha256: String? = null,
        onProgress: ((Int) -> Unit)? = null,
    ): ApkUpdateResult = withContext(Dispatchers.IO) {
        val candidates = resolveDownloadCandidates(
            hostBaseUrl = hostBaseUrl,
            version = version,
            abi = abi,
            httpsFallbackUrl = httpsFallbackUrl,
        )
        if (candidates.isEmpty()) {
            return@withContext ApkUpdateResult.Error("no_source", "No valid APK download source available.")
        }

        var lastError: ApkUpdateResult.Error? = null
        for (candidate in candidates) {
            val result = downloadAndVerifySingleCandidate(
                context = context,
                candidate = candidate,
                authToken = authToken,
                version = normalizeVersion(version),
                expectedSha256 = expectedSha256,
                onProgress = onProgress,
            )
            when (result) {
                is ApkUpdateResult.ReadyToInstall, is ApkUpdateResult.PermissionRequired -> return@withContext result
                is ApkUpdateResult.Error -> lastError = result
            }
        }
        lastError ?: ApkUpdateResult.Error("download_failed", "APK download failed.")
    }

    private const val STREAM_BUFFER_BYTES = 128 * 1024
    private val HEX_CHARS = "0123456789abcdef".toCharArray()
    private val SAFE_APK_VERSION_REGEX = Regex("[^A-Za-z0-9._-]")

    internal fun bytesToHex(bytes: ByteArray): String {
        val out = CharArray(bytes.size * 2)
        for (i in bytes.indices) {
            val v = bytes[i].toInt() and 0xFF
            out[i * 2] = HEX_CHARS[v ushr 4]
            out[i * 2 + 1] = HEX_CHARS[v and 0x0F]
        }
        return String(out)
    }

    internal fun sha256OfFile(file: File): String {
        val digest = MessageDigest.getInstance("SHA-256")
        val buf = ByteArray(STREAM_BUFFER_BYTES)
        file.inputStream().use { input ->
            while (true) {
                val n = input.read(buf)
                if (n <= 0) break
                digest.update(buf, 0, n)
            }
        }
        return bytesToHex(digest.digest())
    }

    internal fun stagedApkFile(updatesDir: File, version: String): File {
        val cleanVer = normalizeVersion(version).replace(SAFE_APK_VERSION_REGEX, "_")
        return if (cleanVer.isNotEmpty()) File(updatesDir, "$cleanVer.apk") else File(updatesDir, "pebble-update.apk")
    }

    internal fun partApkFile(updatesDir: File, version: String): File =
        File(updatesDir, "${stagedApkFile(updatesDir, version).name}.part")

    internal fun cleanupOldUpdates(updatesDir: File, keepVersion: String) {
        val keepApkName = stagedApkFile(updatesDir, keepVersion).name
        val keepPartName = "$keepApkName.part"
        val entries = updatesDir.listFiles() ?: return
        for (file in entries) {
            if (!file.isFile) continue
            val name = file.name
            if (name == keepApkName || name == keepPartName) continue
            if (name.endsWith(".apk") || name.endsWith(".part") || name.endsWith(".tmp")) {
                file.delete()
            }
        }
    }

    internal fun parseContentRangeTotal(contentRange: String?): Long? {
        if (contentRange.isNullOrBlank()) return null
        val slash = contentRange.lastIndexOf('/')
        if (slash < 0 || slash + 1 >= contentRange.length) return null
        val totalStr = contentRange.substring(slash + 1).trim()
        return if (totalStr == "*") null else totalStr.toLongOrNull()?.takeIf { it > 0L }
    }

    internal fun findVerifiedStagedApk(updatesDir: File, version: String, expectedSha256: String?): Pair<File, String>? {
        val wantSha = normalizeSha256(expectedSha256)
        if (wantSha.isEmpty()) return null
        val staged = stagedApkFile(updatesDir, version)
        if (!staged.isFile || staged.length() <= 0L) return null
        val actual = runCatching { sha256OfFile(staged) }.getOrNull() ?: return null
        return if (actual == wantSha) staged to actual else null
    }

    private fun downloadAndVerifySingleCandidate(
        context: Context,
        candidate: ApkDownloadCandidate,
        authToken: String,
        version: String,
        expectedSha256: String?,
        onProgress: ((Int) -> Unit)?,
    ): ApkUpdateResult {
        val updatesDir = File(context.cacheDir, "updates").apply { mkdirs() }
        val cleanVer = normalizeVersion(version)
        val wantExpectedSha = normalizeSha256(expectedSha256)
        cleanupOldUpdates(updatesDir, cleanVer)
        val targetFile = stagedApkFile(updatesDir, cleanVer)

        // Fast cache hit: if <version>.apk is already staged on disk and matches expectedSha256,
        // skip downloading completely and go straight to signature verification & install prompt.
        findVerifiedStagedApk(updatesDir, cleanVer, wantExpectedSha)?.let { (cachedFile, cachedSha) ->
            val installedSigs = signingCertFingerprints(context.packageManager, context.packageName)
            val archiveSigs = archiveSigningCertFingerprints(context.packageManager, cachedFile.absolutePath)
            if (installedSigs.isNotEmpty() && archiveSigs.isNotEmpty() && installedSigs.intersect(archiveSigs).isNotEmpty()) {
                onProgress?.invoke(100)
                if (!canRequestPackageInstalls(context)) {
                    return ApkUpdateResult.PermissionRequired(buildInstallPermissionIntent(context), cachedFile)
                }
                return ApkUpdateResult.ReadyToInstall(
                    apkFile = cachedFile,
                    sha256 = cachedSha,
                    signerFingerprints = archiveSigs,
                    source = "cache",
                    version = cleanVer,
                )
            }
            cachedFile.delete()
        }

        val partFile = partApkFile(updatesDir, cleanVer)

        return try {
            val downloaded = downloadFile(
                startUrl = candidate.url,
                dest = partFile,
                authToken = if (candidate.attachAuth) authToken else "",
                allowHttp = candidate.allowHttp,
                defaultSource = candidate.source,
                defaultVersion = cleanVer,
                ifNoneMatchSha = wantExpectedSha,
                existingTarget = targetFile,
                onProgress = onProgress,
            )
            val wantSha = wantExpectedSha.ifEmpty { downloaded.headerSha256 }
            if (wantSha.isNotEmpty() && downloaded.sha256 != wantSha) {
                partFile.delete()
                return ApkUpdateResult.Error("checksum_mismatch", "SHA-256 mismatch (got ${downloaded.sha256}).")
            }

            val apkToVerify = if (downloaded.source == "cache" && targetFile.isFile) targetFile else partFile
            val installedSigs = signingCertFingerprints(context.packageManager, context.packageName)
            val archiveSigs = archiveSigningCertFingerprints(context.packageManager, apkToVerify.absolutePath)
            if (installedSigs.isEmpty() || archiveSigs.isEmpty() || installedSigs.intersect(archiveSigs).isEmpty()) {
                apkToVerify.delete()
                return ApkUpdateResult.Error(
                    "signature_invalid",
                    "APK signing certificate does not match the installed application.",
                )
            }

            if (apkToVerify != targetFile) {
                if (targetFile.exists()) targetFile.delete()
                if (!partFile.renameTo(targetFile)) {
                    partFile.copyTo(targetFile, overwrite = true)
                    partFile.delete()
                }
            }

            if (!canRequestPackageInstalls(context)) {
                return ApkUpdateResult.PermissionRequired(buildInstallPermissionIntent(context), targetFile)
            }
            ApkUpdateResult.ReadyToInstall(
                apkFile = targetFile,
                sha256 = downloaded.sha256,
                signerFingerprints = archiveSigs,
                source = downloaded.source,
                version = downloaded.version,
            )
        } catch (t: Throwable) {
            // Preserve .part file on transient network errors so the next attempt can resume via HTTP Range.
            ApkUpdateResult.Error("download_failed", t.message ?: "APK download failed.")
        }
    }

    internal fun downloadFile(
        startUrl: String,
        dest: File,
        authToken: String,
        allowHttp: Boolean,
        defaultSource: String,
        defaultVersion: String,
        ifNoneMatchSha: String = "",
        existingTarget: File? = null,
        onProgress: ((Int) -> Unit)?,
    ): DownloadedApk {
        var currentUrl = startUrl
        var redirects = 0
        var attachAuth = authToken.isNotBlank()
        var rangeOffset = if (dest.isFile && dest.length() > 0L) dest.length() else 0L
        var retriedRange416 = false
        while (true) {
            val conn = (URL(currentUrl).openConnection() as HttpURLConnection).apply {
                instanceFollowRedirects = false
                connectTimeout = CONNECT_TIMEOUT_MS
                readTimeout = READ_TIMEOUT_MS
                requestMethod = "GET"
                if (attachAuth) {
                    setRequestProperty("Authorization", "Bearer ${authToken.trim()}")
                }
                if (ifNoneMatchSha.isNotEmpty() && rangeOffset <= 0L) {
                    setRequestProperty("If-None-Match", "\"$ifNoneMatchSha\"")
                }
                if (rangeOffset > 0L) {
                    setRequestProperty("Range", "bytes=$rangeOffset-")
                    if (ifNoneMatchSha.isNotEmpty()) {
                        setRequestProperty("If-Range", "\"$ifNoneMatchSha\"")
                    }
                }
            }
            try {
                val code = conn.responseCode
                if (code == HttpURLConnection.HTTP_NOT_MODIFIED && ifNoneMatchSha.isNotEmpty() && existingTarget != null && existingTarget.isFile) {
                    onProgress?.invoke(100)
                    return DownloadedApk(
                        sha256 = ifNoneMatchSha,
                        headerSha256 = ifNoneMatchSha,
                        source = "cache",
                        version = defaultVersion,
                    )
                }
                if (code == 416 && rangeOffset > 0L && !retriedRange416) {
                    dest.delete()
                    rangeOffset = 0L
                    retriedRange416 = true
                    continue
                }
                if (code in 300..399) {
                    val loc = conn.getHeaderField("Location") ?: error("Redirect missing Location header")
                    val resolvedUrl = URL(URL(currentUrl), loc)
                    val resolved = resolvedUrl.toString()
                    val scheme = resolvedUrl.protocol.lowercase()
                    if (!allowHttp && scheme != "https") {
                        error("Redirect downgraded away from HTTPS")
                    }
                    if (allowHttp && scheme != "http" && scheme != "https") {
                        error("Redirect used unsupported scheme")
                    }
                    if (resolvedUrl.host != URL(currentUrl).host || resolvedUrl.port != URL(currentUrl).port) {
                        attachAuth = false
                    }
                    if (++redirects > MAX_REDIRECTS) error("Too many redirects")
                    currentUrl = resolved
                    continue
                }
                if (code !in 200..299) error("HTTP $code")
                val headerSha256 = normalizeSha256(conn.getHeaderField("X-Pebble-Update-SHA256"))
                val headerSource = conn.getHeaderField("X-Pebble-Update-Source")?.trim()?.takeIf { it.isNotEmpty() } ?: defaultSource
                val headerVersion = conn.getHeaderField("X-Pebble-Update-Version")?.trim()?.let { normalizeVersion(it) }?.takeIf { it.isNotEmpty() } ?: defaultVersion
                val isPartial = code == HttpURLConnection.HTTP_PARTIAL && rangeOffset > 0L
                val total = if (isPartial) {
                    parseContentRangeTotal(conn.getHeaderField("Content-Range"))
                        ?: conn.contentLengthLong.takeIf { it > 0L }?.let { it + rangeOffset }
                        ?: -1L
                } else {
                    conn.contentLengthLong
                }
                var written = if (isPartial) rangeOffset else 0L
                val digest = if (!isPartial) MessageDigest.getInstance("SHA-256") else null
                val buf = ByteArray(STREAM_BUFFER_BYTES)
                conn.inputStream.use { input ->
                    FileOutputStream(dest, isPartial).use { out ->
                        while (true) {
                            val n = input.read(buf)
                            if (n <= 0) break
                            digest?.update(buf, 0, n)
                            out.write(buf, 0, n)
                            written += n
                            if (total > 0 && onProgress != null) {
                                onProgress(((written * 100L) / total).toInt().coerceIn(0, 100))
                            }
                        }
                    }
                }
                val finalSha = if (digest != null) bytesToHex(digest.digest()) else sha256OfFile(dest)
                return DownloadedApk(
                    sha256 = finalSha,
                    headerSha256 = headerSha256,
                    source = headerSource,
                    version = headerVersion,
                )
            } finally {
                conn.disconnect()
            }
        }
    }

    @Suppress("DEPRECATION")
    private fun signingCertFingerprints(pm: PackageManager, packageName: String): Set<String> {
        val info: PackageInfo = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.P) {
            pm.getPackageInfo(packageName, PackageManager.GET_SIGNING_CERTIFICATES)
        } else {
            pm.getPackageInfo(packageName, PackageManager.GET_SIGNATURES)
        }
        return extractCertFingerprints(info)
    }

    @Suppress("DEPRECATION")
    private fun archiveSigningCertFingerprints(pm: PackageManager, apkPath: String): Set<String> {
        val info: PackageInfo? = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.P) {
            pm.getPackageArchiveInfo(apkPath, PackageManager.GET_SIGNING_CERTIFICATES)
        } else {
            pm.getPackageArchiveInfo(apkPath, PackageManager.GET_SIGNATURES)
        }
        return if (info != null) extractCertFingerprints(info) else emptySet()
    }

    @Suppress("DEPRECATION")
    private fun extractCertFingerprints(info: PackageInfo): Set<String> {
        val sigs = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.P) {
            val signingInfo = info.signingInfo ?: return emptySet()
            if (signingInfo.hasMultipleSigners()) {
                signingInfo.apkContentsSigners
            } else {
                signingInfo.signingCertificateHistory
            }
        } else {
            info.signatures ?: return emptySet()
        }
        return sigs.map { sig ->
            MessageDigest.getInstance("SHA-256").digest(sig.toByteArray()).joinToString("") { "%02x".format(it) }
        }.toSet()
    }
}
