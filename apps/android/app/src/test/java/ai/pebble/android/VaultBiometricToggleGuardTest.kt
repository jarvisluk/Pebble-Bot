package ai.pebble.android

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
}
