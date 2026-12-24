package ai.pebble.android

import ai.pebble.android.data.VaultAccessGate
import ai.pebble.android.data.VaultBiometricSessionCache
import ai.pebble.android.data.VaultBiometricToggleGuard
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class VaultBiometricToggleGuardTest {

    @Test
    fun successfulAuthenticationCommitsBothEnableAndDisable() {
        val guard = VaultBiometricToggleGuard()
        var persisted = false
        var cancelCount = 0

        val startedEnable = guard.requestToggle(
            currentValue = persisted,
            targetValue = true,
            authenticate = { onSuccess, _ -> onSuccess() },
            onCommit = { persisted = it },
            onCancelled = { cancelCount++ },
        )
        assertTrue(startedEnable)
        assertTrue(persisted)
        assertEquals(0, cancelCount)
        assertFalse(guard.isAuthenticating)

        val startedDisable = guard.requestToggle(
            currentValue = persisted,
            targetValue = false,
            authenticate = { onSuccess, _ -> onSuccess() },
            onCommit = { persisted = it },
            onCancelled = { cancelCount++ },
        )
        assertTrue(startedDisable)
        assertFalse(persisted)
        assertEquals(0, cancelCount)
    }

    @Test
    fun cancelledAuthenticationLeavesPersistedStateUnchanged() {
        val guard = VaultBiometricToggleGuard()
        var persisted = true
        var lastError = ""

        val started = guard.requestToggle(
            currentValue = persisted,
            targetValue = false,
            authenticate = { _, onError -> onError("User cancelled") },
            onCommit = { persisted = it },
            onCancelled = { lastError = it },
        )
        assertTrue(started)
        assertTrue(persisted)
        assertEquals("User cancelled", lastError)
        assertFalse(guard.isAuthenticating)
    }

    @Test
    fun concurrentToggleWhileAuthenticatingIsIgnored() {
        val guard = VaultBiometricToggleGuard()
        var persisted = false
        var authCalls = 0
        var pendingSuccess: (() -> Unit)? = null

        val first = guard.requestToggle(
            currentValue = persisted,
            targetValue = true,
            authenticate = { onSuccess, _ ->
                authCalls++
                pendingSuccess = onSuccess
            },
            onCommit = { persisted = it },
            onCancelled = {},
        )
        assertTrue(first)
        assertTrue(guard.isAuthenticating)

        val second = guard.requestToggle(
            currentValue = persisted,
            targetValue = true,
            authenticate = { _, _ -> authCalls++ },
            onCommit = { persisted = it },
            onCancelled = {},
        )
        assertFalse(second)
        assertEquals(1, authCalls)

        pendingSuccess?.invoke()
        assertTrue(persisted)
        assertFalse(guard.isAuthenticating)
    }

    @Test
    fun sessionCacheExpiresAndInvalidates() {
        var now = 1_000L
        VaultBiometricSessionCache.clockMs = { now }
        VaultBiometricSessionCache.invalidate()
        assertFalse(VaultBiometricSessionCache.isUnlocked())

        VaultBiometricSessionCache.markUnlocked(ttlMs = 60_000L, nowMs = now)
        assertTrue(VaultBiometricSessionCache.isUnlocked(now + 30_000L))
        assertFalse(VaultBiometricSessionCache.isUnlocked(now + 60_000L))

        VaultBiometricSessionCache.markUnlocked(ttlMs = 60_000L, nowMs = now)
        VaultBiometricSessionCache.invalidate()
        assertFalse(VaultBiometricSessionCache.isUnlocked(now + 1_000L))
        VaultBiometricSessionCache.clockMs = { System.currentTimeMillis() }
    }

    @Test
    fun accessGateAutoPromptsOnceStaysLockedOnCancelAndRearmsAfterBackground() {
        val gate = VaultAccessGate(lockEnabled = true, isSessionUnlocked = false)
        assertFalse(gate.isUnlocked)
        assertFalse(gate.hasAutoPromptedCurrentLock)

        var prompts = 0
        var pendingError: ((String) -> Unit)? = null

        val firstStarted = gate.requestAutoUnlock(
            lockEnabled = true,
            isSessionUnlocked = false,
            authenticate = { _, onError ->
                prompts++
                pendingError = onError
            },
        )
        assertTrue(firstStarted)
        assertTrue(gate.isAuthenticating)
        assertTrue(gate.hasAutoPromptedCurrentLock)
        assertEquals(1, prompts)

        // Overlapping auto-prompt while system dialog is active is dropped.
        val overlapping = gate.requestAutoUnlock(
            lockEnabled = true,
            isSessionUnlocked = false,
            authenticate = { _, _ -> prompts++ },
        )
        assertFalse(overlapping)
        assertEquals(1, prompts)

        // Background callback while prompt is in flight does not reset state.
        gate.handleAppBackgrounded()
        assertTrue(gate.isAuthenticating)

        // User cancels prompt -> stays locked on retry screen without looping.
        pendingError?.invoke("User cancelled")
        assertFalse(gate.isAuthenticating)
        assertFalse(gate.isUnlocked)
        assertTrue(gate.hasAttemptedVerification)
        assertTrue(gate.hasAutoPromptedCurrentLock)
        assertEquals("User cancelled", gate.authError)

        val repeatAfterCancel = gate.requestAutoUnlock(
            lockEnabled = true,
            isSessionUnlocked = false,
            authenticate = { onSuccess, _ ->
                prompts++
                onSuccess()
            },
        )
        assertFalse(repeatAfterCancel)
        assertEquals(1, prompts)

        // Manual retry succeeds and unlocks.
        val manualRetry = gate.requestManualUnlock(
            lockEnabled = true,
            isSessionUnlocked = false,
            authenticate = { onSuccess, _ ->
                prompts++
                onSuccess()
            },
        )
        assertTrue(manualRetry)
        assertTrue(gate.isUnlocked)
        assertFalse(gate.hasAutoPromptedCurrentLock)
        assertEquals("", gate.authError)
        assertEquals(2, prompts)

        // App moves to background -> relocks and re-arms one-shot auto prompt.
        gate.handleAppBackgrounded()
        assertFalse(gate.isUnlocked)
        assertFalse(gate.hasAutoPromptedCurrentLock)
        assertFalse(gate.hasAttemptedVerification)

        val foregroundResume = gate.requestAutoUnlock(
            lockEnabled = true,
            isSessionUnlocked = false,
            authenticate = { onSuccess, _ ->
                prompts++
                onSuccess()
            },
        )
        assertTrue(foregroundResume)
        assertTrue(gate.isUnlocked)
        assertEquals(3, prompts)
    }
}
