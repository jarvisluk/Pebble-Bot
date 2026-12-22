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
import java.security.MessageDigest

/**
 * Result of downloading, verifying, and staging a signed Android APK update.
 */
sealed class ApkUpdateResult {
    data class ReadyToInstall(val apkFile: File, val sha256: String, val signerFingerprints: Set<String>) : ApkUpdateResult()
    data class PermissionRequired(val settingsIntent: Intent, val apkFile: File) : ApkUpdateResult()
    data class Error(val code: String, val message: String) : ApkUpdateResult()
}

/**
 * In-app signed APK self-updater:
 * 1. Downloads APK over HTTPS to cacheDir/updates/ (following redirects up to 5 hops).
 * 2. Verifies SHA-256 digest against expectedSha256 (when provided).
 * 3. Verifies APK signing certificate SHA-256 fingerprint matches the currently installed package.
 * 4. Checks REQUEST_INSTALL_PACKAGES permission on API 26+ and returns guidance intent if needed.
 * 5. Launches system PackageInstaller via FileProvider ("${packageName}.fileprovider").
 */
object ApkSelfUpdater {
    private const val CONNECT_TIMEOUT_MS = 15_000
    private const val READ_TIMEOUT_MS = 60_000
    private const val MAX_REDIRECTS = 5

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

        val updatesDir = File(context.cacheDir, "updates").apply { mkdirs() }
        val tmpFile = File(updatesDir, "pebble-update-${System.currentTimeMillis()}.apk.tmp")
        val targetFile = File(updatesDir, "pebble-update.apk")

        try {
            val sha256 = downloadHttpsFile(downloadUrl, tmpFile, onProgress)
            if (!expectedSha256.isNullOrBlank()) {
                val want = expectedSha256.trim().lowercase().removePrefix("sha256:")
                if (sha256 != want) {
                    tmpFile.delete()
                    return@withContext ApkUpdateResult.Error("checksum_mismatch", "SHA-256 mismatch (got $sha256).")
                }
            }

            val installedSigs = signingCertFingerprints(context.packageManager, context.packageName)
            val archiveSigs = archiveSigningCertFingerprints(context.packageManager, tmpFile.absolutePath)
            if (installedSigs.isEmpty() || archiveSigs.isEmpty() || installedSigs.intersect(archiveSigs).isEmpty()) {
                tmpFile.delete()
                return@withContext ApkUpdateResult.Error(
                    "signature_invalid",
                    "APK signing certificate does not match the installed application.",
                )
            }

            if (targetFile.exists()) targetFile.delete()
            if (!tmpFile.renameTo(targetFile)) {
                tmpFile.copyTo(targetFile, overwrite = true)
                tmpFile.delete()
            }

            if (!canRequestPackageInstalls(context)) {
                return@withContext ApkUpdateResult.PermissionRequired(buildInstallPermissionIntent(context), targetFile)
            }
            ApkUpdateResult.ReadyToInstall(targetFile, sha256, archiveSigs)
        } catch (t: Throwable) {
            tmpFile.delete()
            ApkUpdateResult.Error("download_failed", t.message ?: "APK download failed.")
        }
    }

    private fun downloadHttpsFile(startUrl: String, dest: File, onProgress: ((Int) -> Unit)?): String {
        var currentUrl = startUrl
        var redirects = 0
        while (true) {
            val conn = (URL(currentUrl).openConnection() as HttpURLConnection).apply {
                instanceFollowRedirects = false
                connectTimeout = CONNECT_TIMEOUT_MS
                readTimeout = READ_TIMEOUT_MS
                requestMethod = "GET"
            }
            try {
                val code = conn.responseCode
                if (code in 300..399) {
                    val loc = conn.getHeaderField("Location") ?: error("Redirect missing Location header")
                    val resolved = URL(URL(currentUrl), loc).toString()
                    if (!resolved.startsWith("https://", ignoreCase = true)) {
                        error("Redirect downgraded away from HTTPS")
                    }
                    if (++redirects > MAX_REDIRECTS) error("Too many redirects")
                    currentUrl = resolved
                    continue
                }
                if (code !in 200..299) error("HTTP $code")
                val total = conn.contentLengthLong
                val digest = MessageDigest.getInstance("SHA-256")
                var written = 0L
                val buf = ByteArray(16 * 1024)
                conn.inputStream.use { input ->
                    FileOutputStream(dest).use { out ->
                        while (true) {
                            val n = input.read(buf)
                            if (n <= 0) break
                            digest.update(buf, 0, n)
                            out.write(buf, 0, n)
                            written += n
                            if (total > 0 && onProgress != null) {
                                onProgress(((written * 100L) / total).toInt().coerceIn(0, 100))
                            }
                        }
                    }
                }
                return digest.digest().joinToString("") { "%02x".format(it) }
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
