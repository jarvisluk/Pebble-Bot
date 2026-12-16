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
    val action: suspend () -> T,
)

private sealed interface RaceOutcome<out T> {
    data class Success<T>(val id: String, val value: T) : RaceOutcome<T>
    data class Failure(val id: String, val error: Throwable, val abortImmediately: Boolean) : RaceOutcome<Nothing>
}

object EndpointRacer {
    const val DEFAULT_LAN_STAGGER_MS: Long = 150L
    const val DEFAULT_DIRECT_TIMEOUT_MS: Int = 1200

    fun isAbortImmediatelyError(error: Throwable): Boolean {
        val hub = error as? HubException
        if (hub != null && (hub.unauthorized || hub.status == 401)) return true
        val msg = error.message.orEmpty().lowercase()
        return msg.contains("invalid_or_expired_invite")
    }

    suspend fun <T> race(
        candidates: List<RaceCandidate<T>>,
        staggerMs: Long = DEFAULT_LAN_STAGGER_MS,
        shouldAbortImmediately: (Throwable) -> Boolean = ::isAbortImmediatelyError,
    ): T {
        require(candidates.isNotEmpty()) { "No candidates to race" }
        if (candidates.size == 1) {
            return candidates[0].action()
        }

        val lanCandidates = candidates.filter { it.isLanLocal }
        val remoteCandidates = candidates.filter { !it.isLanLocal }
        val parentCtx = currentCoroutineContext()
        val workersJob = Job(parentCtx[Job])
        val workersScope = CoroutineScope(parentCtx + workersJob)
        val channel = Channel<RaceOutcome<T>>(Channel.UNLIMITED)
        val lanDone = CompletableDeferred<Unit>()
        if (lanCandidates.isEmpty()) {
            lanDone.complete(Unit)
        }
        val remainingLan = AtomicInteger(lanCandidates.size)

        fun launchCandidate(cand: RaceCandidate<T>, countLan: Boolean) {
            workersScope.launch {
                try {
                    val result = cand.action()
                    channel.trySend(RaceOutcome.Success(cand.id, result))
                } catch (ce: CancellationException) {
                    throw ce
                } catch (t: Throwable) {
                    if (countLan && remainingLan.decrementAndGet() == 0) {
                        lanDone.complete(Unit)
                    }
                    channel.trySend(RaceOutcome.Failure(cand.id, t, shouldAbortImmediately(t)))
                }
            }
        }

        try {
            for (cand in lanCandidates) {
                launchCandidate(cand, countLan = true)
            }
            if (remoteCandidates.isNotEmpty()) {
                workersScope.launch {
                    if (lanCandidates.isNotEmpty() && staggerMs > 0L) {
                        withTimeoutOrNull(staggerMs) { lanDone.await() }
                    }
                    for (cand in remoteCandidates) {
                        launchCandidate(cand, countLan = false)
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
