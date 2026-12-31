package ai.pebble.android

import ai.pebble.android.data.ApiClient
import ai.pebble.android.data.HubException
import ai.pebble.android.data.LocalOwnerAuthenticator
import ai.pebble.android.data.MeshJoinApprovalDialogState
import ai.pebble.android.data.OwnerAuthCredentials
import ai.pebble.android.data.OwnerAuthExecutionResult
import ai.pebble.android.data.OwnerAuthLocalResult
import ai.pebble.android.data.OwnerAuthPromptHelper
import ai.pebble.android.data.OwnerAuthProtocol
import ai.pebble.android.data.OwnerAuthStrings
import ai.pebble.android.data.buildHubExceptionFromResponse
import ai.pebble.android.data.executeWithPlanAOwnerAuth
import android.hardware.biometrics.BiometricPrompt
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.TimeoutCancellationException
import kotlinx.coroutines.test.runTest
import kotlinx.coroutines.withTimeout
import okhttp3.Protocol
import okhttp3.Request
import okhttp3.Response
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.time.Instant

class OwnerAuthPlanATest {

    @Test
    fun onDeviceHeadersIncludeExactWireFieldsAndOptionalHmacProof() {
        val verifiedEpoch = Instant.parse("2026-12-31T12:00:00Z").epochSecond
        val unsigned = OwnerAuthCredentials.OnDevice.create(
            action = OwnerAuthProtocol.ACTION_MESH_JOIN_APPROVE,
            method = OwnerAuthProtocol.METHOD_ANDROID_BIOMETRIC,
            verifiedAtEpochSec = verifiedEpoch,
            nonce = "0123456789abcdef0123456789abcdef",
        )
        val unsignedHeaders = unsigned.toHeaders()
        assertEquals("on_device", unsignedHeaders[OwnerAuthProtocol.HEADER_MODE])
        assertEquals("android_biometric", unsignedHeaders[OwnerAuthProtocol.HEADER_METHOD])
        assertEquals("2026-12-31T12:00:00Z", unsignedHeaders[OwnerAuthProtocol.HEADER_VERIFIED_AT])
        assertEquals("mesh_join_approve", unsignedHeaders[OwnerAuthProtocol.HEADER_ACTION])
        assertEquals("0123456789abcdef0123456789abcdef", unsignedHeaders[OwnerAuthProtocol.HEADER_NONCE])
        assertFalse(unsignedHeaders.containsKey(OwnerAuthProtocol.HEADER_PROOF))
        assertFalse(unsignedHeaders.containsKey(OwnerAuthProtocol.HEADER_OWNER_PIN))

        val signed = OwnerAuthCredentials.OnDevice.create(
            action = OwnerAuthProtocol.ACTION_VAULT_EXPORT,
            method = OwnerAuthProtocol.METHOD_ANDROID_DEVICE_CREDENTIAL,
            verifiedAtEpochSec = verifiedEpoch,
            nonce = "nonce-plan-a-1234",
            signingSecret = "pbd_test_secret_token",
            signingDeviceId = "dt_android_01",
        )
        val signedHeaders = signed.toHeaders()
        assertEquals("android_device_credential", signedHeaders[OwnerAuthProtocol.HEADER_METHOD])
        assertEquals("vault_export", signedHeaders[OwnerAuthProtocol.HEADER_ACTION])
        val proof = signedHeaders[OwnerAuthProtocol.HEADER_PROOF]
        assertNotNull(proof)
        assertEquals(64, proof!!.length)
        assertEquals(
            OwnerAuthProtocol.computeOnDeviceProof(
                secret = "pbd_test_secret_token",
                deviceId = "dt_android_01",
                action = "vault_export",
                method = "android_device_credential",
                verifiedAtEpochSec = verifiedEpoch,
                nonce = "nonce-plan-a-1234",
            ),
            proof,
        )
    }

    @Test
    fun apiClientInjectsPlanAHeadersAcrossAllSensitiveEndpoints() {
        val client = ApiClient(base = "http://127.0.0.1:3789", token = "pbd_paired_token")
        val verifiedEpoch = Instant.parse("2026-12-31T12:05:00Z").epochSecond

        val cases = listOf(
            Triple("POST", "/api/mesh/join-requests/req-1/approve", OwnerAuthProtocol.ACTION_MESH_JOIN_APPROVE),
            Triple("DELETE", "/api/mesh/devices/dev-2", OwnerAuthProtocol.ACTION_MESH_DEVICE_REVOKE),
            Triple("DELETE", "/api/cluster/hosts/host-3", OwnerAuthProtocol.ACTION_CLUSTER_HOST_REMOVE),
            Triple("POST", "/api/vault/config", OwnerAuthProtocol.ACTION_VAULT_CONFIG),
            Triple("POST", "/api/vault/export", OwnerAuthProtocol.ACTION_VAULT_EXPORT),
        )

        for ((method, path, action) in cases) {
            val headers = OwnerAuthCredentials.OnDevice.create(
                action = action,
                method = OwnerAuthProtocol.METHOD_ANDROID_BIOMETRIC,
                verifiedAtEpochSec = verifiedEpoch,
                nonce = "nonce-$action",
            ).toHeaders()

            val req = client.buildRequest(
                path = path,
                method = method,
                body = if (method == "POST") mapOf("format" to "cxf") else null,
                headers = headers,
            )
            assertEquals("Bearer pbd_paired_token", req.header("Authorization"))
            assertEquals("on_device", req.header(OwnerAuthProtocol.HEADER_MODE))
            assertEquals("android_biometric", req.header(OwnerAuthProtocol.HEADER_METHOD))
            assertEquals("2026-12-31T12:05:00Z", req.header(OwnerAuthProtocol.HEADER_VERIFIED_AT))
            assertEquals(action, req.header(OwnerAuthProtocol.HEADER_ACTION))
            assertEquals("nonce-$action", req.header(OwnerAuthProtocol.HEADER_NONCE))
            assertNull(req.header(OwnerAuthProtocol.HEADER_OWNER_PIN))
        }

        val pinReq = client.buildRequest(
            path = "/api/vault/export",
            method = "POST",
            body = mapOf("format" to "cxf"),
            headers = OwnerAuthCredentials.HostPin("654321").toHeaders(),
        )
        assertEquals("654321", pinReq.header(OwnerAuthProtocol.HEADER_OWNER_PIN))
        assertNull(pinReq.header(OwnerAuthProtocol.HEADER_MODE))
    }

    @Test
    fun parsesLockedErrorCodeAndRetryAfterFromJsonAndHeader() {
        val dummyReq = Request.Builder().url("http://127.0.0.1:3789/api/vault/export").build()
        val respWithHeader = Response.Builder()
            .request(dummyReq)
            .protocol(Protocol.HTTP_1_1)
            .code(403)
            .message("Forbidden")
            .header("X-Pebble-Error-Code", OwnerAuthProtocol.CODE_LOCKED)
            .header("Retry-After", "900")
            .build()

        val errFromJson = buildHubExceptionFromResponse(
            status = 403,
            bytes = """{"error":"owner authentication locked","code":"owner_auth_locked","retryAfterSec":840}""".toByteArray(),
            response = respWithHeader,
        )
        assertEquals(OwnerAuthProtocol.CODE_LOCKED, errFromJson.code)
        assertEquals(840, errFromJson.retryAfterSec)

        val errFromHeaderOnly = buildHubExceptionFromResponse(
            status = 403,
            bytes = """{"error":"owner authentication locked","code":"owner_auth_locked"}""".toByteArray(),
            response = respWithHeader,
        )
        assertEquals(OwnerAuthProtocol.CODE_LOCKED, errFromHeaderOnly.code)
        assertEquals(900, errFromHeaderOnly.retryAfterSec)
        assertEquals("15m", OwnerAuthStrings.formatRetryAfter(900))
        assertEquals("1m 30s", OwnerAuthStrings.formatRetryAfter(90))
        assertEquals("45s", OwnerAuthStrings.formatRetryAfter(45))
    }

    @Test
    fun executeWithPlanAOwnerAuthSucceedsWithoutPinPromptWhenBiometricPasses() = runTest {
        var sentHeaders: Map<String, String> = emptyMap()
        val creds = OwnerAuthCredentials.OnDevice.create(
            action = OwnerAuthProtocol.ACTION_CLUSTER_HOST_REMOVE,
            method = OwnerAuthProtocol.METHOD_ANDROID_BIOMETRIC,
            verifiedAtEpochSec = 1_798_700_000L,
            nonce = "abc123",
        )
        val result = executeWithPlanAOwnerAuth(
            action = OwnerAuthProtocol.ACTION_CLUSTER_HOST_REMOVE,
            title = "Verify",
            subtitle = "Remove host",
            cancelLabel = "Cancel",
            authenticator = LocalOwnerAuthenticator { _, _, _, _ -> OwnerAuthLocalResult.Verified(creds) },
            localErrorMessage = { "local-err" },
            throwableErrorMessage = { it.message ?: "err" },
        ) { headers ->
            sentHeaders = headers
            "removed"
        }

        assertTrue(result is OwnerAuthExecutionResult.Success)
        assertEquals("removed", (result as OwnerAuthExecutionResult.Success).value)
        assertEquals("on_device", sentHeaders[OwnerAuthProtocol.HEADER_MODE])
        assertEquals("cluster_host_remove", sentHeaders[OwnerAuthProtocol.HEADER_ACTION])
        assertFalse(sentHeaders.containsKey(OwnerAuthProtocol.HEADER_OWNER_PIN))
    }

    @Test
    fun executeWithPlanAOwnerAuthHandlesCancelUnavailablePinFallbackLockedAndTimeout() = runTest {
        var networkCalls = 0

        val cancelled = executeWithPlanAOwnerAuth(
            action = OwnerAuthProtocol.ACTION_VAULT_CONFIG,
            title = "Verify",
            subtitle = "Config",
            cancelLabel = "Cancel",
            authenticator = LocalOwnerAuthenticator { _, _, _, _ -> OwnerAuthLocalResult.Cancelled },
            localErrorMessage = { "cancelled-msg" },
            throwableErrorMessage = { "err" },
        ) {
            networkCalls++
            Unit
        }
        assertEquals(0, networkCalls)
        assertTrue(cancelled is OwnerAuthExecutionResult.Failed)
        assertEquals(OwnerAuthProtocol.CODE_CANCELLED, (cancelled as OwnerAuthExecutionResult.Failed).code)

        val unavailable = executeWithPlanAOwnerAuth(
            action = OwnerAuthProtocol.ACTION_VAULT_CONFIG,
            title = "Verify",
            subtitle = "Config",
            cancelLabel = "Cancel",
            authenticator = LocalOwnerAuthenticator { _, _, _, _ -> OwnerAuthLocalResult.Unavailable() },
            localErrorMessage = { "unavailable-msg" },
            throwableErrorMessage = { "err" },
        ) {
            networkCalls++
            Unit
        }
        assertEquals(0, networkCalls)
        assertTrue(unavailable is OwnerAuthExecutionResult.NeedsPinFallback)
        assertTrue((unavailable as OwnerAuthExecutionResult.NeedsPinFallback).fromUnavailableDevice)

        val creds = OwnerAuthCredentials.OnDevice.create(
            action = OwnerAuthProtocol.ACTION_VAULT_EXPORT,
            verifiedAtEpochSec = 1_798_700_000L,
            nonce = "n1",
        )
        val serverNeedsPin = executeWithPlanAOwnerAuth(
            action = OwnerAuthProtocol.ACTION_VAULT_EXPORT,
            title = "Verify",
            subtitle = "Export",
            cancelLabel = "Cancel",
            authenticator = LocalOwnerAuthenticator { _, _, _, _ -> OwnerAuthLocalResult.Verified(creds) },
            localErrorMessage = { "local-err" },
            throwableErrorMessage = { "pin-required-msg" },
        ) {
            throw HubException("PIN required", status = 403, code = OwnerAuthProtocol.CODE_PIN_REQUIRED)
        }
        assertTrue(serverNeedsPin is OwnerAuthExecutionResult.NeedsPinFallback)
        assertFalse((serverNeedsPin as OwnerAuthExecutionResult.NeedsPinFallback).fromUnavailableDevice)

        val serverLocked = executeWithPlanAOwnerAuth(
            action = OwnerAuthProtocol.ACTION_VAULT_EXPORT,
            title = "Verify",
            subtitle = "Export",
            cancelLabel = "Cancel",
            authenticator = LocalOwnerAuthenticator { _, _, _, _ -> OwnerAuthLocalResult.Verified(creds) },
            localErrorMessage = { "local-err" },
            throwableErrorMessage = { "locked-msg" },
        ) {
            throw HubException("Locked", status = 403, code = OwnerAuthProtocol.CODE_LOCKED, retryAfterSec = 600)
        }
        assertTrue(serverLocked is OwnerAuthExecutionResult.Failed)
        assertEquals(OwnerAuthProtocol.CODE_LOCKED, (serverLocked as OwnerAuthExecutionResult.Failed).code)

        val timedOut = executeWithPlanAOwnerAuth(
            action = OwnerAuthProtocol.ACTION_MESH_DEVICE_REVOKE,
            title = "Verify",
            subtitle = "Revoke",
            cancelLabel = "Cancel",
            authenticator = LocalOwnerAuthenticator { _, _, _, _ -> OwnerAuthLocalResult.Verified(creds) },
            localErrorMessage = { "local-err" },
            throwableErrorMessage = { if (it is TimeoutCancellationException) "timeout-msg" else "other" },
        ) {
            withTimeout(1L) {
                kotlinx.coroutines.delay(500L)
            }
        }
        assertTrue(timedOut is OwnerAuthExecutionResult.Failed)
        assertEquals(OwnerAuthProtocol.CODE_TIMEOUT, (timedOut as OwnerAuthExecutionResult.Failed).code)
        assertEquals("timeout-msg", timedOut.message)
    }

    @Test
    fun executeWithPlanAOwnerAuthPropagatesExternalCancellation() = runTest {
        var caughtCancellation = false
        try {
            executeWithPlanAOwnerAuth(
                action = OwnerAuthProtocol.ACTION_MESH_JOIN_APPROVE,
                title = "Verify",
                subtitle = "Approve",
                cancelLabel = "Cancel",
                authenticator = LocalOwnerAuthenticator { _, _, _, _ -> throw CancellationException("parent cancelled") },
                localErrorMessage = { "local" },
                throwableErrorMessage = { "err" },
            ) { Unit }
        } catch (_: CancellationException) {
            caughtCancellation = true
        }
        assertTrue(caughtCancellation)
    }

    @Test
    fun joinApprovalDialogStateRecoversCleanlyFromErrorsCancellationAndExpiry() {
        var state = MeshJoinApprovalDialogState(requestId = "req-42", remainingSeconds = 20)
        assertTrue(state.canApprove)
        assertTrue(state.canDismiss)
        assertFalse(state.isBusy)

        // Start local biometric verification -> busy, cannot double-submit, still dismissible.
        state = state.onStartLocalVerification()
        assertTrue(state.isVerifyingOwner)
        assertTrue(state.isBusy)
        assertFalse(state.canApprove)
        assertTrue(state.canDismiss)

        // Cancellation resets loading state immediately.
        state = state.onCancelled()
        assertFalse(state.isBusy)
        assertTrue(state.canApprove)

        // Move to submitting -> server returns failure -> resets busy and displays error.
        state = state.onStartSubmitting()
        assertTrue(state.isSubmitting)
        assertTrue(state.isBusy)
        state = state.onFailure("Owner authentication timed out.")
        assertFalse(state.isBusy)
        assertEquals("Owner authentication timed out.", state.errorMessage)
        assertTrue(state.canApprove)

        // Open PIN fallback -> request expires while submitting -> immediately unblocks, closes PIN dialog, enables dismiss.
        state = state.onNeedsPinFallback("Host PIN required")
        assertTrue(state.showPinFallback)
        state = state.onStartSubmitting()
        assertTrue(state.isSubmitting)
        state = state.onTick(0, "This join request has expired.")
        assertTrue(state.isExpired)
        assertFalse(state.isBusy)
        assertFalse(state.isSubmitting)
        assertFalse(state.isVerifyingOwner)
        assertFalse(state.showPinFallback)
        assertFalse(state.canApprove)
        assertTrue(state.canDismiss)
        assertEquals("This join request has expired.", state.errorMessage)
    }

    @Test
    fun biometricErrorCodesClassifyIntoStructuredOwnerAuthResults() {
        assertEquals(
            OwnerAuthLocalResult.Cancelled,
            OwnerAuthPromptHelper.classifyBiometricError(BiometricPrompt.BIOMETRIC_ERROR_USER_CANCELED, ""),
        )
        assertEquals(
            OwnerAuthLocalResult.Cancelled,
            OwnerAuthPromptHelper.classifyBiometricError(BiometricPrompt.BIOMETRIC_ERROR_CANCELED, ""),
        )
        assertEquals(
            OwnerAuthLocalResult.Cancelled,
            OwnerAuthPromptHelper.classifyBiometricError(13, ""),
        )
        assertTrue(
            OwnerAuthPromptHelper.classifyBiometricError(BiometricPrompt.BIOMETRIC_ERROR_LOCKOUT, "locked")
                is OwnerAuthLocalResult.Locked,
        )
        assertTrue(
            OwnerAuthPromptHelper.classifyBiometricError(BiometricPrompt.BIOMETRIC_ERROR_NO_BIOMETRICS, "none")
                is OwnerAuthLocalResult.Unavailable,
        )
        assertTrue(
            OwnerAuthPromptHelper.classifyBiometricError(BiometricPrompt.BIOMETRIC_ERROR_NO_DEVICE_CREDENTIAL, "none")
                is OwnerAuthLocalResult.Unavailable,
        )
        assertTrue(
            OwnerAuthPromptHelper.classifyBiometricError(BiometricPrompt.BIOMETRIC_ERROR_TIMEOUT, "timeout")
                is OwnerAuthLocalResult.Failed,
        )
    }
}
