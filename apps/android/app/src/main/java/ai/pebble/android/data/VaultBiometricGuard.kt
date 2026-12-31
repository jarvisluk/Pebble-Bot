package ai.pebble.android.data

import android.app.KeyguardManager
import android.content.Context
import android.hardware.biometrics.BiometricManager
import android.hardware.biometrics.BiometricPrompt
import android.os.Build
import android.os.CancellationSignal

/**
 * Session-level Vault biometric unlock cache with a 5-minute validity window.
 * Automatically invalidated when the app moves to background (`MainActivity.onStop`).
 */
object VaultBiometricSessionCache {
    const val DEFAULT_TTL_MS: Long = 5L * 60L * 1000L

    @Volatile
    private var unlockedUntilMs: Long = 0L

    internal var clockMs: () -> Long = { System.currentTimeMillis() }

    fun isUnlocked(nowMs: Long = clockMs()): Boolean = unlockedUntilMs > nowMs

    fun markUnlocked(ttlMs: Long = DEFAULT_TTL_MS, nowMs: Long = clockMs()) {
        unlockedUntilMs = nowMs + ttlMs.coerceAtLeast(0L)
    }

    fun invalidate() {
        unlockedUntilMs = 0L
    }

    fun remainingMs(nowMs: Long = clockMs()): Long =
        (unlockedUntilMs - nowMs).coerceAtLeast(0L)
}

/**
 * Serializes biometric / device-credential confirmation before persisting a Vault security toggle.
 * Never mutates state until authentication succeeds, ignores no-op writes, and drops overlapping
 * requests while a system prompt is already active.
 */
class VaultBiometricToggleGuard {
    var isAuthenticating: Boolean = false
        private set

    fun requestToggle(
        currentValue: Boolean,
        targetValue: Boolean,
        authenticate: (onSuccess: () -> Unit, onError: (String) -> Unit) -> Unit,
        onCommit: (Boolean) -> Unit,
        onCancelled: (String) -> Unit,
    ): Boolean {
        if (targetValue == currentValue || isAuthenticating) {
            return false
        }
        isAuthenticating = true
        authenticate(
            {
                isAuthenticating = false
                onCommit(targetValue)
            },
            { err ->
                isAuthenticating = false
                onCancelled(err)
            },
        )
        return true
    }
}

/**
 * Serializes entry & foreground Vault biometric unlock prompts.
 * - Automatically prompts at most once per lock cycle so cancel/failure never loops.
 * - Drops overlapping requests while a system BiometricPrompt is already active.
 * - Re-arms automatically when the app moves to background (`handleAppBackgrounded` / `lock`).
 */
class VaultAccessGate(
    lockEnabled: Boolean = true,
    isSessionUnlocked: Boolean = false,
) {
    var isUnlocked: Boolean = !lockEnabled || isSessionUnlocked
        private set
    var isAuthenticating: Boolean = false
        private set
    var hasAttemptedVerification: Boolean = false
        private set
    var hasAutoPromptedCurrentLock: Boolean = false
        private set
    var authError: String = ""
        private set

    fun syncLockState(lockEnabled: Boolean, isSessionUnlocked: Boolean) {
        if (!lockEnabled || isSessionUnlocked) {
            isUnlocked = true
            authError = ""
            hasAutoPromptedCurrentLock = false
        } else if (!isAuthenticating) {
            isUnlocked = false
        }
    }

    fun handleAppBackgrounded() {
        if (isAuthenticating) return
        lock()
    }

    fun lock() {
        isUnlocked = false
        hasAutoPromptedCurrentLock = false
        hasAttemptedVerification = false
        authError = ""
    }

    fun requestAutoUnlock(
        lockEnabled: Boolean,
        isSessionUnlocked: Boolean,
        authenticate: (onSuccess: () -> Unit, onError: (String) -> Unit) -> Unit,
        onStateChanged: () -> Unit = {},
    ): Boolean {
        if (!lockEnabled || isSessionUnlocked) {
            isUnlocked = true
            authError = ""
            hasAutoPromptedCurrentLock = false
            onStateChanged()
            return false
        }
        if (isUnlocked || isAuthenticating || hasAutoPromptedCurrentLock) {
            return false
        }
        hasAutoPromptedCurrentLock = true
        return startUnlock(authenticate, onStateChanged)
    }

    fun requestManualUnlock(
        lockEnabled: Boolean,
        isSessionUnlocked: Boolean,
        authenticate: (onSuccess: () -> Unit, onError: (String) -> Unit) -> Unit,
        onStateChanged: () -> Unit = {},
    ): Boolean {
        if (!lockEnabled || isSessionUnlocked) {
            isUnlocked = true
            authError = ""
            hasAutoPromptedCurrentLock = false
            onStateChanged()
            return false
        }
        if (isAuthenticating) {
            return false
        }
        hasAutoPromptedCurrentLock = true
        return startUnlock(authenticate, onStateChanged)
    }

    private fun startUnlock(
        authenticate: (onSuccess: () -> Unit, onError: (String) -> Unit) -> Unit,
        onStateChanged: () -> Unit,
    ): Boolean {
        isAuthenticating = true
        authError = ""
        onStateChanged()
        authenticate(
            {
                isAuthenticating = false
                hasAttemptedVerification = true
                isUnlocked = true
                hasAutoPromptedCurrentLock = false
                authError = ""
                onStateChanged()
            },
            { err ->
                isAuthenticating = false
                hasAttemptedVerification = true
                isUnlocked = false
                authError = err
                onStateChanged()
            },
        )
        return true
    }
}

/**
 * Native Android BiometricPrompt helper (API 28+) with zero extra Gradle dependencies.
 * Fails closed when biometrics/device credentials are not enrolled or unavailable.
 */
object VaultBiometricAuthHelper {

    fun isAvailable(context: Context): Boolean {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.P) return false
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            val bm = context.getSystemService(BiometricManager::class.java) ?: return false
            val res = bm.canAuthenticate(
                BiometricManager.Authenticators.BIOMETRIC_STRONG or
                    BiometricManager.Authenticators.BIOMETRIC_WEAK or
                    BiometricManager.Authenticators.DEVICE_CREDENTIAL,
            )
            return res == BiometricManager.BIOMETRIC_SUCCESS
        }
        if (Build.VERSION.SDK_INT == Build.VERSION_CODES.Q) {
            val km = context.getSystemService(Context.KEYGUARD_SERVICE) as? KeyguardManager
            if (km?.isDeviceSecure == true) return true
            val bm = context.getSystemService(BiometricManager::class.java)
            @Suppress("DEPRECATION")
            return bm?.canAuthenticate() == BiometricManager.BIOMETRIC_SUCCESS
        }
        return true
    }

    fun authenticateIfNeeded(
        context: Context,
        requireLock: Boolean,
        title: String,
        subtitle: String,
        onSuccess: () -> Unit,
        onError: (String) -> Unit,
    ) {
        if (!requireLock || VaultBiometricSessionCache.isUnlocked()) {
            onSuccess()
            return
        }
        authenticate(
            context = context,
            title = title,
            subtitle = subtitle,
            onSuccess = onSuccess,
            onError = onError,
        )
    }

    fun authenticate(
        context: Context,
        title: String,
        subtitle: String,
        onSuccess: () -> Unit,
        onError: (String) -> Unit,
    ) {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.P) {
            onError("Device owner authentication is unavailable on this Android version")
            return
        }
        if (!isAvailable(context)) {
            onError("Device lock screen or biometric authentication is not configured")
            return
        }
        val executor = context.mainExecutor
        val cancellationSignal = CancellationSignal()
        val builder = BiometricPrompt.Builder(context)
            .setTitle(title)
            .setSubtitle(subtitle)

        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            builder.setAllowedAuthenticators(
                BiometricManager.Authenticators.BIOMETRIC_STRONG or
                    BiometricManager.Authenticators.BIOMETRIC_WEAK or
                    BiometricManager.Authenticators.DEVICE_CREDENTIAL,
            )
        } else if (Build.VERSION.SDK_INT == Build.VERSION_CODES.Q) {
            @Suppress("DEPRECATION")
            builder.setDeviceCredentialAllowed(true)
        } else {
            builder.setNegativeButton("Cancel", executor) { _, _ ->
                onError("Authentication cancelled")
            }
        }

        val prompt = builder.build()
        runCatching {
            prompt.authenticate(
                cancellationSignal,
                executor,
                object : BiometricPrompt.AuthenticationCallback() {
                    override fun onAuthenticationSucceeded(result: BiometricPrompt.AuthenticationResult) {
                        VaultBiometricSessionCache.markUnlocked()
                        onSuccess()
                    }

                    override fun onAuthenticationError(errorCode: Int, errString: CharSequence) {
                        onError(errString.toString().ifBlank { "Biometric authentication failed" })
                    }

                    override fun onAuthenticationFailed() {
                        // System prompt remains visible and lets the user retry.
                    }
                },
            )
        }.onFailure { err ->
            onError(err.message ?: "Biometric authentication unavailable")
        }
    }
}
