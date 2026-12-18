package ai.pebble.android.data

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.launch
import kotlinx.coroutines.withTimeoutOrNull
import java.util.concurrent.atomic.AtomicInteger

enum class PairingPhase {
    IDLE,
    SCAN_CAPTURED,
    CONNECTING,
    VERIFYING,
    LOADING_WORKSPACE,
}

fun pairingPhaseSubtitleKey(phase: PairingPhase): String = when (phase) {
    PairingPhase.IDLE -> ""
    PairingPhase.SCAN_CAPTURED -> "pairingPhasePreparing"
    PairingPhase.CONNECTING -> "pairingPhaseConnecting"
    PairingPhase.VERIFYING -> "pairingPhaseVerifying"
    PairingPhase.LOADING_WORKSPACE -> "pairingPhaseLoading"
}

data class RaceCandidate<T>(
    val id: String,
    val isLanLocal: Boolean,
    val isCachedWinner: Boolean = false,
    val action: suspend () -> T,
)

private sealed interface RaceOutcome<out T> {
    data class Success<T>(val id: String, val value: T) : RaceOutcome<T>
    data class Failure(val id: String, val error: Throwable, val abortImmediately: Boolean) : RaceOutcome<Nothing>
}

object EndpointRacer {
    const val DEFAULT_CACHED_HEAD_START_MS: Long = 25L
    const val DEFAULT_LAN_STAGGER_MS: Long = 60L
    const val DEFAULT_DIRECT_TIMEOUT_MS: Int = 500

    fun isAbortImmediatelyError(error: Throwable): Boolean {
        val hub = error as? HubException
        if (hub != null && (hub.unauthorized || hub.status == 401)) return true
        val msg = error.message.orEmpty().lowercase()
        return msg.contains("invalid_or_expired_invite")
    }

    suspend fun <T> race(
        candidates: List<RaceCandidate<T>>,
        staggerMs: Long = DEFAULT_LAN_STAGGER_MS,
        cachedHeadStartMs: Long = DEFAULT_CACHED_HEAD_START_MS,
        shouldAbortImmediately: (Throwable) -> Boolean = ::isAbortImmediatelyError,
    ): T {
        require(candidates.isNotEmpty()) { "No candidates to race" }
        if (candidates.size == 1) {
            return candidates[0].action()
        }

        val cachedCandidates = candidates.filter { it.isCachedWinner }
        val lanCandidates = candidates.filter { !it.isCachedWinner && it.isLanLocal }
        val remoteCandidates = candidates.filter { !it.isCachedWinner && !it.isLanLocal }
        val parentCtx = currentCoroutineContext()
        val workersJob = Job(parentCtx[Job])
        val workersScope = CoroutineScope(parentCtx + workersJob)
        val channel = Channel<RaceOutcome<T>>(Channel.UNLIMITED)

        val cachedDone = CompletableDeferred<Unit>()
        if (cachedCandidates.isEmpty()) cachedDone.complete(Unit)
        val remainingCached = AtomicInteger(cachedCandidates.size)

        val lanDone = CompletableDeferred<Unit>()
        if (lanCandidates.isEmpty()) lanDone.complete(Unit)
        val remainingLan = AtomicInteger(lanCandidates.size)

        fun launchCandidate(cand: RaceCandidate<T>, tier: Int) {
            workersScope.launch {
                try {
                    val result = cand.action()
                    channel.trySend(RaceOutcome.Success(cand.id, result))
                } catch (ce: CancellationException) {
                    throw ce
                } catch (t: Throwable) {
                    if (tier == 0 && remainingCached.decrementAndGet() == 0) {
                        cachedDone.complete(Unit)
                    } else if (tier == 1 && remainingLan.decrementAndGet() == 0) {
                        lanDone.complete(Unit)
                    }
                    channel.trySend(RaceOutcome.Failure(cand.id, t, shouldAbortImmediately(t)))
                }
            }
        }

        try {
            // Tier 0: last-known-good cached LAN winner starts at 0ms.
            for (cand in cachedCandidates) {
                launchCandidate(cand, tier = 0)
            }

            // Tier 1: parallel LAN direct / Bonjour peers start after brief cached head-start
            // (or immediately if Tier 0 is empty / fails early).
            if (lanCandidates.isNotEmpty()) {
                if (cachedCandidates.isEmpty() || cachedHeadStartMs <= 0L) {
                    for (cand in lanCandidates) {
                        launchCandidate(cand, tier = 1)
                    }
                } else {
                    workersScope.launch {
                        withTimeoutOrNull(cachedHeadStartMs) { cachedDone.await() }
                        for (cand in lanCandidates) {
                            launchCandidate(cand, tier = 1)
                        }
                    }
                }
            }

            // Tier 2: remote/relay fallbacks start after cached+LAN stagger (or immediately when earlier tiers fail).
            if (remoteCandidates.isNotEmpty()) {
                workersScope.launch {
                    if (cachedCandidates.isNotEmpty() && cachedHeadStartMs > 0L) {
                        withTimeoutOrNull(cachedHeadStartMs) { cachedDone.await() }
                    }
                    if ((lanCandidates.isNotEmpty() || cachedCandidates.isNotEmpty()) && staggerMs > 0L) {
                        if (lanCandidates.isNotEmpty()) {
                            withTimeoutOrNull(staggerMs) { lanDone.await() }
                        } else {
                            withTimeoutOrNull(staggerMs) { cachedDone.await() }
                        }
                    }
                    for (cand in remoteCandidates) {
                        launchCandidate(cand, tier = 2)
                    }
                }
            }

            var remaining = candidates.size
            var bestError: Throwable? = null
            while (remaining > 0) {
                when (val outcome = channel.receive()) {
                    is RaceOutcome.Success -> {
                        workersJob.cancel()
                        return outcome.value
                    }
                    is RaceOutcome.Failure -> {
                        if (outcome.abortImmediately) {
                            workersJob.cancel()
                            throw outcome.error
                        }
                        if (bestError == null || (outcome.error is HubException && bestError !is HubException)) {
                            bestError = outcome.error
                        }
                        remaining -= 1
                    }
                }
            }
            throw bestError ?: HubException("connFailed", isKey = true)
        } finally {
            workersJob.cancel()
            channel.close()
        }
    }
}
