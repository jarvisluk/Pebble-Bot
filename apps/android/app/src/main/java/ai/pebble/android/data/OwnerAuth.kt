package ai.pebble.android.data

import ai.pebble.android.R
import ai.pebble.android.i18n.L
import ai.pebble.android.ui.bots.localizedResourceContext
import android.app.KeyguardManager
import android.content.Context
import android.hardware.biometrics.BiometricManager
import android.hardware.biometrics.BiometricPrompt
import android.os.Build
import android.os.CancellationSignal
import androidx.annotation.StringRes
import androidx.compose.runtime.Immutable
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.TimeoutCancellationException
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.coroutines.withContext
import kotlinx.serialization.Serializable
import java.security.SecureRandom
import java.time.Instant
import java.util.concurrent.atomic.AtomicBoolean
import javax.crypto.Mac
import javax.crypto.spec.SecretKeySpec
import kotlin.coroutines.resume

/**
 * Plan A (On-Device Local Owner Auth) wire contract constants aligned with
 * `pebble-kit/pairing/owner_auth_http.go` and `internal/channel/owner_auth.go`.
 */
object OwnerAuthProtocol {
    const val HEADER_OWNER_PIN = "X-Pebble-Owner-PIN"
    const val HEADER_MODE = "X-Pebble-Owner-Auth-Mode"
    const val HEADER_METHOD = "X-Pebble-Owner-Auth-Method"
    const val HEADER_VERIFIED_AT = "X-Pebble-Owner-Auth-Verified-At"
    const val HEADER_NONCE = "X-Pebble-Owner-Auth-Nonce"
    const val HEADER_ACTION = "X-Pebble-Owner-Auth-Action"
    const val HEADER_PROOF = "X-Pebble-Owner-Auth-Proof"

    const val MODE_ON_DEVICE = "on_device"
    const val METHOD_ANDROID_BIOMETRIC = "android_biometric"
    const val METHOD_ANDROID_DEVICE_CREDENTIAL = "android_device_credential"

    const val ACTION_MESH_JOIN_APPROVE = "mesh_join_approve"
    const val ACTION_MESH_DEVICE_REVOKE = "mesh_device_revoke"
    const val ACTION_CLUSTER_HOST_REMOVE = "cluster_host_remove"
    const val ACTION_VAULT_CONFIG = "vault_config"
    const val ACTION_VAULT_EXPORT = "vault_export"
    const val ACTION_VAULT_BROWSER_IMPORT = "vault_browser_import"

    const val CODE_CANCELLED = "owner_auth_cancelled"
    const val CODE_TIMEOUT = "owner_auth_timeout"
    const val CODE_FAILED = "owner_auth_failed"
    const val CODE_UNAVAILABLE = "owner_auth_unavailable"
    const val CODE_LOCKED = "owner_auth_locked"
    const val CODE_PIN_REQUIRED = "owner_auth_pin_required"
    const val CODE_INVALID_PIN = "owner_auth_invalid_pin"
    const val CODE_DEVICE_VERIFICATION_REQUIRED = "owner_auth_device_verification_required"
    const val CODE_UNTRUSTED_CALLER = "owner_auth_untrusted_caller"

    const val REQUEST_TIMEOUT_MS = 25_000L

    val ALL_ERROR_CODES: Set<String> = setOf(
        CODE_CANCELLED,
        CODE_TIMEOUT,
        CODE_FAILED,
        CODE_UNAVAILABLE,
        CODE_LOCKED,
        CODE_PIN_REQUIRED,
        CODE_INVALID_PIN,
        CODE_DEVICE_VERIFICATION_REQUIRED,
        CODE_UNTRUSTED_CALLER,
    )

    private val secureRandom = SecureRandom()

    fun generateNonce(byteCount: Int = 16): String {
        val bytes = ByteArray(byteCount)
        secureRandom.nextBytes(bytes)
        return bytesToLowerHexFast(bytes)
    }

    /**
     * Computes the canonical HMAC-SHA256 hex proof matching Go's
     * `pairing.ComputeOnDeviceOwnerAuthProof`.
     */
    fun computeOnDeviceProof(
        secret: String,
        deviceId: String,
        action: String,
        method: String,
        verifiedAtEpochSec: Long,
        nonce: String,
    ): String {
        val payload = buildString(128) {
            append("pebble-owner-auth-v1\n")
            append(deviceId.trim())
            append('\n')
            append(action.trim().lowercase())
            append('\n')
            append(method.trim().lowercase())
            append('\n')
            append(verifiedAtEpochSec)
            append('\n')
            append(nonce.trim())
        }
        val mac = Mac.getInstance("HmacSHA256")
        mac.init(SecretKeySpec(secret.toByteArray(Charsets.UTF_8), "HmacSHA256"))
        return bytesToLowerHexFast(mac.doFinal(payload.toByteArray(Charsets.UTF_8)))
    }

    fun isPinFallbackCode(code: String): Boolean =
        code == CODE_PIN_REQUIRED || code == CODE_INVALID_PIN

    fun isOwnerAuthCode(code: String): Boolean = code in ALL_ERROR_CODES
}

@Immutable
@Serializable
data class PairedMeshDevice(
    val id: String,
    val peerId: String = "",
    val name: String = "",
    val deviceName: String = "",
    val platform: String = "",
    val scopes: List<String> = emptyList(),
    val createdAt: String = "",
    val revoked: Boolean = false,
    val connected: Boolean = false,
) {
    val displayLabel: String
        get() = deviceName.trim().ifEmpty { name.trim().ifEmpty { id } }
}

@Serializable
internal data class PairedMeshDevicesResp(
    val devices: List<PairedMeshDevice> = emptyList(),
)

sealed interface OwnerAuthCredentials {
    fun toHeaders(): Map<String, String>

    data class OnDevice(
        val action: String,
        val method: String = OwnerAuthProtocol.METHOD_ANDROID_BIOMETRIC,
        val verifiedAtEpochSec: Long = Instant.now().epochSecond,
        val nonce: String = OwnerAuthProtocol.generateNonce(),
        val proofHex: String = "",
    ) : OwnerAuthCredentials {
        override fun toHeaders(): Map<String, String> = buildMap {
            put(OwnerAuthProtocol.HEADER_MODE, OwnerAuthProtocol.MODE_ON_DEVICE)
            put(OwnerAuthProtocol.HEADER_METHOD, method.trim().lowercase())
            put(OwnerAuthProtocol.HEADER_VERIFIED_AT, Instant.ofEpochSecond(verifiedAtEpochSec).toString())
            val cleanAction = action.trim().lowercase()
            if (cleanAction.isNotEmpty()) {
                put(OwnerAuthProtocol.HEADER_ACTION, cleanAction)
            }
            val cleanNonce = nonce.trim()
            if (cleanNonce.isNotEmpty()) {
                put(OwnerAuthProtocol.HEADER_NONCE, cleanNonce)
            }
            val cleanProof = proofHex.trim().lowercase()
            if (cleanProof.isNotEmpty()) {
                put(OwnerAuthProtocol.HEADER_PROOF, cleanProof)
            }
        }

        companion object {
            fun create(
                action: String,
                method: String = OwnerAuthProtocol.METHOD_ANDROID_BIOMETRIC,
                verifiedAtEpochSec: Long = Instant.now().epochSecond,
                nonce: String = OwnerAuthProtocol.generateNonce(),
                signingSecret: String? = null,
                signingDeviceId: String? = null,
            ): OnDevice {
                val cleanSecret = signingSecret?.trim().orEmpty()
                val cleanDeviceId = signingDeviceId?.trim().orEmpty()
                val proof = if (cleanSecret.isNotEmpty() && cleanDeviceId.isNotEmpty()) {
                    OwnerAuthProtocol.computeOnDeviceProof(
                        secret = cleanSecret,
                        deviceId = cleanDeviceId,
                        action = action,
                        method = method,
                        verifiedAtEpochSec = verifiedAtEpochSec,
                        nonce = nonce,
                    )
                } else {
                    ""
                }
                return OnDevice(
                    action = action,
                    method = method,
                    verifiedAtEpochSec = verifiedAtEpochSec,
                    nonce = nonce,
                    proofHex = proof,
                )
            }
        }
    }

    data class HostPin(val pin: String) : OwnerAuthCredentials {
        override fun toHeaders(): Map<String, String> {
            val clean = pin.trim()
            return if (clean.isEmpty()) emptyMap() else mapOf(OwnerAuthProtocol.HEADER_OWNER_PIN to clean)
        }
    }
}

sealed interface OwnerAuthLocalResult {
    data class Verified(val credentials: OwnerAuthCredentials.OnDevice) : OwnerAuthLocalResult
    data object Cancelled : OwnerAuthLocalResult
    data class Unavailable(val detail: String = "") : OwnerAuthLocalResult
    data class Locked(val detail: String = "") : OwnerAuthLocalResult
    data class Failed(val detail: String = "") : OwnerAuthLocalResult
}

fun interface LocalOwnerAuthenticator {
    suspend fun authenticate(
        action: String,
        title: String,
        subtitle: String,
        cancelLabel: String,
    ): OwnerAuthLocalResult
}

/**
 * Native Android BiometricPrompt authenticator for Plan A sensitive actions.
 * Supports `BIOMETRIC_STRONG | BIOMETRIC_WEAK | DEVICE_CREDENTIAL` on API 30+,
 * `setDeviceCredentialAllowed(true)` on API 29, and biometric prompt on API 28.
 * Never hangs: cancellation immediately cancels the system prompt and resumes cleanly.
 */
object OwnerAuthPromptHelper {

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

    private const val BIOMETRIC_ERROR_NEGATIVE_BUTTON_CODE = 13

    internal fun classifyBiometricError(errorCode: Int, errString: String): OwnerAuthLocalResult = when (errorCode) {
        BiometricPrompt.BIOMETRIC_ERROR_USER_CANCELED,
        BiometricPrompt.BIOMETRIC_ERROR_CANCELED,
        BIOMETRIC_ERROR_NEGATIVE_BUTTON_CODE,
        -> OwnerAuthLocalResult.Cancelled

        BiometricPrompt.BIOMETRIC_ERROR_LOCKOUT,
        BiometricPrompt.BIOMETRIC_ERROR_LOCKOUT_PERMANENT,
        -> OwnerAuthLocalResult.Locked(errString)

        BiometricPrompt.BIOMETRIC_ERROR_NO_BIOMETRICS,
        BiometricPrompt.BIOMETRIC_ERROR_NO_DEVICE_CREDENTIAL,
        BiometricPrompt.BIOMETRIC_ERROR_HW_NOT_PRESENT,
        BiometricPrompt.BIOMETRIC_ERROR_HW_UNAVAILABLE,
        -> OwnerAuthLocalResult.Unavailable(errString)

        else -> OwnerAuthLocalResult.Failed(errString)
    }

    internal fun resolveAuthMethod(authenticationType: Int?): String =
        if (
            Build.VERSION.SDK_INT >= Build.VERSION_CODES.R &&
            authenticationType == BiometricPrompt.AUTHENTICATION_RESULT_TYPE_DEVICE_CREDENTIAL
        ) {
            OwnerAuthProtocol.METHOD_ANDROID_DEVICE_CREDENTIAL
        } else {
            OwnerAuthProtocol.METHOD_ANDROID_BIOMETRIC
        }

    suspend fun authenticateOnDevice(
        context: Context,
        action: String,
        title: String,
        subtitle: String,
        cancelLabel: String,
        clockEpochSec: () -> Long = { Instant.now().epochSecond },
        nonceGenerator: () -> String = { OwnerAuthProtocol.generateNonce() },
    ): OwnerAuthLocalResult = withContext<OwnerAuthLocalResult>(Dispatchers.Main.immediate) {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.P) {
            return@withContext OwnerAuthLocalResult.Unavailable()
        }
        if (!isAvailable(context)) {
            return@withContext OwnerAuthLocalResult.Unavailable()
        }
        suspendCancellableCoroutine { cont ->
            val finished = AtomicBoolean(false)
            fun complete(result: OwnerAuthLocalResult) {
                if (finished.compareAndSet(false, true) && cont.isActive) {
                    cont.resume(result)
                }
            }

            val executor = context.mainExecutor
            val cancellationSignal = CancellationSignal()
            cont.invokeOnCancellation {
                finished.set(true)
                runCatching { cancellationSignal.cancel() }
            }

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
                builder.setNegativeButton(cancelLabel.ifBlank { L.t("cancel") }, executor) { _, _ ->
                    complete(OwnerAuthLocalResult.Cancelled)
                }
            }

            runCatching {
                val prompt = builder.build()
                prompt.authenticate(
                    cancellationSignal,
                    executor,
                    object : BiometricPrompt.AuthenticationCallback() {
                        override fun onAuthenticationSucceeded(result: BiometricPrompt.AuthenticationResult) {
                            VaultBiometricSessionCache.markUnlocked()
                            val authType = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
                                result.authenticationType
                            } else {
                                null
                            }
                            val method = resolveAuthMethod(authType)
                            val creds = OwnerAuthCredentials.OnDevice.create(
                                action = action,
                                method = method,
                                verifiedAtEpochSec = clockEpochSec(),
                                nonce = nonceGenerator(),
                            )
                            complete(OwnerAuthLocalResult.Verified(creds))
                        }

                        override fun onAuthenticationError(errorCode: Int, errString: CharSequence) {
                            complete(classifyBiometricError(errorCode, errString.toString()))
                        }

                        override fun onAuthenticationFailed() {
                            // System prompt remains visible for retry.
                        }
                    },
                )
            }.onFailure { err ->
                complete(OwnerAuthLocalResult.Unavailable(err.message.orEmpty()))
            }
        }
    }

    fun defaultAuthenticator(context: Context): LocalOwnerAuthenticator =
        LocalOwnerAuthenticator { action, title, subtitle, cancelLabel ->
            authenticateOnDevice(
                context = context,
                action = action,
                title = title,
                subtitle = subtitle,
                cancelLabel = cancelLabel,
            )
        }
}

object OwnerAuthStrings {
    @StringRes
    fun errorCodeStringRes(code: String): Int? = when (code.trim()) {
        OwnerAuthProtocol.CODE_CANCELLED -> R.string.owner_auth_cancelled
        OwnerAuthProtocol.CODE_TIMEOUT -> R.string.owner_auth_timeout
        OwnerAuthProtocol.CODE_FAILED -> R.string.owner_auth_failed
        OwnerAuthProtocol.CODE_UNAVAILABLE -> R.string.owner_auth_unavailable
        OwnerAuthProtocol.CODE_LOCKED -> R.string.owner_auth_locked
        OwnerAuthProtocol.CODE_PIN_REQUIRED -> R.string.owner_auth_pin_required
        OwnerAuthProtocol.CODE_INVALID_PIN -> R.string.owner_auth_invalid_pin
        OwnerAuthProtocol.CODE_DEVICE_VERIFICATION_REQUIRED -> R.string.owner_auth_device_verification_required
        OwnerAuthProtocol.CODE_UNTRUSTED_CALLER -> R.string.owner_auth_untrusted_caller
        else -> null
    }

    fun formatRetryAfter(seconds: Int): String {
        val clamped = seconds.coerceAtLeast(1)
        val mins = clamped / 60
        val secs = clamped % 60
        return when {
            mins > 0 && secs == 0 -> "${mins}m"
            mins > 0 -> "${mins}m ${secs}s"
            else -> "${clamped}s"
        }
    }

    fun resolve(context: Context, lang: String, @StringRes resId: Int, vararg formatArgs: Any): String {
        val resCtx = localizedResourceContext(context, lang)
        return if (formatArgs.isEmpty()) {
            resCtx.getString(resId)
        } else {
            resCtx.getString(resId, *formatArgs)
        }
    }

    fun errorMessageForCode(
        context: Context,
        lang: String,
        code: String,
        retryAfterSec: Int? = null,
    ): String? {
        val normalized = code.trim()
        if (normalized == OwnerAuthProtocol.CODE_LOCKED && retryAfterSec != null && retryAfterSec > 0) {
            return resolve(context, lang, R.string.owner_auth_locked_retry, formatRetryAfter(retryAfterSec))
        }
        val resId = errorCodeStringRes(normalized) ?: return null
        return resolve(context, lang, resId)
    }

    fun errorMessageForLocalResult(context: Context, lang: String, result: OwnerAuthLocalResult): String = when (result) {
        is OwnerAuthLocalResult.Verified -> ""
        OwnerAuthLocalResult.Cancelled -> resolve(context, lang, R.string.owner_auth_cancelled)
        is OwnerAuthLocalResult.Unavailable -> resolve(context, lang, R.string.owner_auth_unavailable)
        is OwnerAuthLocalResult.Locked -> resolve(context, lang, R.string.owner_auth_locked)
        is OwnerAuthLocalResult.Failed -> resolve(context, lang, R.string.owner_auth_failed)
    }

    fun errorMessageForThrowable(
        context: Context,
        lang: String,
        err: Throwable,
        fallback: String,
    ): String {
        if (err is TimeoutCancellationException) {
            return resolve(context, lang, R.string.owner_auth_timeout)
        }
        if (err is HubException) {
            errorMessageForCode(context, lang, err.code, err.retryAfterSec)?.let { return it }
        }
        return errText(err, fallback)
    }
}

sealed interface OwnerAuthExecutionResult<out T> {
    data class Success<T>(val value: T) : OwnerAuthExecutionResult<T>
    data class NeedsPinFallback(val message: String, val fromUnavailableDevice: Boolean) : OwnerAuthExecutionResult<Nothing>
    data class Failed(val message: String, val code: String = "") : OwnerAuthExecutionResult<Nothing>
}

/**
 * Pure, testable Plan A orchestration:
 * 1) Runs local BiometricPrompt / device-credential verification first.
 * 2) Sends the sensitive request with `X-Pebble-Owner-Auth-*` headers (NEVER asks for PIN on success).
 * 3) On local Unavailable or server `owner_auth_pin_required`/`owner_auth_invalid_pin`, returns
 *    `NeedsPinFallback` so UI can show the host PIN fallback dialog.
 * 4) On cancel, failure, lockout, timeout, or cancellation, resets cleanly and returns localized error.
 */
suspend fun <T> executeWithPlanAOwnerAuth(
    action: String,
    title: String,
    subtitle: String,
    cancelLabel: String,
    authenticator: LocalOwnerAuthenticator,
    localErrorMessage: (OwnerAuthLocalResult) -> String,
    throwableErrorMessage: (Throwable) -> String,
    block: suspend (ownerAuthHeaders: Map<String, String>) -> T,
): OwnerAuthExecutionResult<T> {
    val localResult = try {
        authenticator.authenticate(
            action = action,
            title = title,
            subtitle = subtitle,
            cancelLabel = cancelLabel,
        )
    } catch (ce: CancellationException) {
        throw ce
    } catch (t: Throwable) {
        return OwnerAuthExecutionResult.Failed(
            message = throwableErrorMessage(t),
            code = OwnerAuthProtocol.CODE_FAILED,
        )
    }

    val creds = when (localResult) {
        is OwnerAuthLocalResult.Verified -> localResult.credentials
        OwnerAuthLocalResult.Cancelled -> return OwnerAuthExecutionResult.Failed(
            message = localErrorMessage(localResult),
            code = OwnerAuthProtocol.CODE_CANCELLED,
        )
        is OwnerAuthLocalResult.Unavailable -> return OwnerAuthExecutionResult.NeedsPinFallback(
            message = localErrorMessage(localResult),
            fromUnavailableDevice = true,
        )
        is OwnerAuthLocalResult.Locked -> return OwnerAuthExecutionResult.Failed(
            message = localErrorMessage(localResult),
            code = OwnerAuthProtocol.CODE_LOCKED,
        )
        is OwnerAuthLocalResult.Failed -> return OwnerAuthExecutionResult.Failed(
            message = localErrorMessage(localResult),
            code = OwnerAuthProtocol.CODE_FAILED,
        )
    }

    return try {
        val value = block(creds.toHeaders())
        OwnerAuthExecutionResult.Success(value)
    } catch (ce: CancellationException) {
        if (ce is TimeoutCancellationException) {
            OwnerAuthExecutionResult.Failed(
                message = throwableErrorMessage(ce),
                code = OwnerAuthProtocol.CODE_TIMEOUT,
            )
        } else {
            throw ce
        }
    } catch (t: Throwable) {
        val code = (t as? HubException)?.code.orEmpty()
        val msg = throwableErrorMessage(t)
        if (OwnerAuthProtocol.isPinFallbackCode(code)) {
            OwnerAuthExecutionResult.NeedsPinFallback(
                message = msg,
                fromUnavailableDevice = false,
            )
        } else {
            OwnerAuthExecutionResult.Failed(message = msg, code = code)
        }
    }
}

/**
 * Pure state machine for the Mesh Join Request approval dialog preventing loading hangs
 * on timeout, cancellation, error, or request expiration.
 */
data class MeshJoinApprovalDialogState(
    val requestId: String,
    val remainingSeconds: Int = 90,
    val isVerifyingOwner: Boolean = false,
    val isSubmitting: Boolean = false,
    val isExpired: Boolean = false,
    val errorMessage: String = "",
    val showPinFallback: Boolean = false,
    val pinError: String = "",
) {
    val isBusy: Boolean get() = isVerifyingOwner || isSubmitting
    val canApprove: Boolean get() = !isBusy && !isExpired
    val canDismiss: Boolean get() = true

    fun onTick(nextRemainingSeconds: Int, expiredMessage: String): MeshJoinApprovalDialogState {
        val clamped = nextRemainingSeconds.coerceAtLeast(0)
        return if (clamped <= 0) {
            copy(
                remainingSeconds = 0,
                isVerifyingOwner = false,
                isSubmitting = false,
                isExpired = true,
                showPinFallback = false,
                pinError = "",
                errorMessage = expiredMessage,
            )
        } else {
            copy(remainingSeconds = clamped)
        }
    }

    fun onStartLocalVerification(): MeshJoinApprovalDialogState =
        if (isExpired) this else copy(
            isVerifyingOwner = true,
            isSubmitting = false,
            errorMessage = "",
            pinError = "",
        )

    fun onStartSubmitting(): MeshJoinApprovalDialogState =
        if (isExpired) this else copy(
            isVerifyingOwner = false,
            isSubmitting = true,
            errorMessage = "",
        )

    fun onNeedsPinFallback(message: String): MeshJoinApprovalDialogState =
        if (isExpired) {
            copy(isVerifyingOwner = false, isSubmitting = false, showPinFallback = false)
        } else {
            copy(
                isVerifyingOwner = false,
                isSubmitting = false,
                showPinFallback = true,
                pinError = message,
                errorMessage = message,
            )
        }

    fun onFailure(message: String, keepPinDialogOpen: Boolean = false): MeshJoinApprovalDialogState =
        copy(
            isVerifyingOwner = false,
            isSubmitting = false,
            errorMessage = message,
            showPinFallback = keepPinDialogOpen && !isExpired,
            pinError = if (keepPinDialogOpen && !isExpired) message else "",
        )

    fun onCancelled(): MeshJoinApprovalDialogState =
        copy(
            isVerifyingOwner = false,
            isSubmitting = false,
        )

    fun onDismissPinDialog(): MeshJoinApprovalDialogState =
        copy(
            showPinFallback = false,
            pinError = "",
            isVerifyingOwner = false,
            isSubmitting = false,
        )
}
