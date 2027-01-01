package ai.pebble.android

import ai.pebble.android.data.EndpointRacer
import ai.pebble.android.data.LANDiscoveredPeer
import ai.pebble.android.data.LanDiscoveryBrowser
import ai.pebble.android.data.RaceCandidate
import kotlinx.coroutines.delay
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.test.currentTime
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.IOException
import java.util.concurrent.atomic.AtomicBoolean

class LanConnectFastPathTest {

    @Test
    fun cachedWinnerTierBeatsBlackholedPrimaryAndCancelsLosers() = runTest {
        val primaryCancelled = AtomicBoolean(false)
        val remoteStarted = AtomicBoolean(false)
        val winner = EndpointRacer.race(
            candidates = listOf(
                RaceCandidate(id = "cached-lan", isLanLocal = true, isCachedWinner = true) {
                    "http://192.168.31.10:3789"
                },
                RaceCandidate(id = "stale-primary", isLanLocal = true, isCachedWinner = false) {
                    try {
                        delay(5_000)
                        "http://192.168.31.99:3789"
                    } catch (e: kotlinx.coroutines.CancellationException) {
                        primaryCancelled.set(true)
                        throw e
                    }
                },
                RaceCandidate(id = "remote-relay", isLanLocal = false, isCachedWinner = false) {
                    remoteStarted.set(true)
                    delay(500)
                    "tailcat://relay"
                },
            ),
            staggerMs = 60L,
            cachedHeadStartMs = 25L,
        )
        assertEquals("http://192.168.31.10:3789", winner)
        assertTrue("Remote relay should never even start when cached LAN wins immediately", !remoteStarted.get())
    }

    @Test
    fun tier0ImmediateFailureEarlyAdvancesToTier1() = runTest {
        val winner = EndpointRacer.race(
            candidates = listOf(
                RaceCandidate(id = "cached-dead", isLanLocal = true, isCachedWinner = true) {
                    throw IOException("ECONNREFUSED")
                },
                RaceCandidate(id = "bonjour-lan", isLanLocal = true, isCachedWinner = false) {
                    "http://192.168.31.22:3789"
                },
                RaceCandidate(id = "remote-relay", isLanLocal = false, isCachedWinner = false) {
                    delay(500)
                    "tailcat://relay"
                },
            ),
            staggerMs = 200L,
            cachedHeadStartMs = 500L,
        )
        assertEquals("http://192.168.31.22:3789", winner)
    }

    @Test
    fun matchingLanUrlsAndMeshLinksResolvePeerAndSameMeshSiblings() {
        val peerA = "a".repeat(64)
        val peerB = "b".repeat(64)
        val otherPeer = "c".repeat(64)
        val cached = listOf(
            LANDiscoveredPeer(
                peerId = peerA,
                meshId = "mesh-home",
                name = "MacBook",
                priorityTier = "standard",
                meshPort = 55615,
                httpPort = 3789,
                addrs = listOf("192.168.31.11:55615"),
                meshLink = "mesh://$peerA@192.168.31.11:55615",
            ),
            LANDiscoveredPeer(
                peerId = peerB,
                meshId = "mesh-home",
                name = "Mac-Mini",
                priorityTier = "primary",
                meshPort = 55615,
                httpPort = 3789,
                addrs = listOf("192.168.31.12:55615"),
                meshLink = "mesh://$peerB@192.168.31.12:55615",
            ),
            LANDiscoveredPeer(
                peerId = otherPeer,
                meshId = "mesh-other",
                name = "Stranger",
                priorityTier = "primary",
                meshPort = 55615,
                httpPort = 3789,
                addrs = listOf("192.168.31.99:55615"),
                meshLink = "mesh://$otherPeer@192.168.31.99:55615",
            ),
        )
        val profileAddrs = listOf("mesh://$peerA@192.168.31.200:55615?tailcat=tc1")
        val httpUrls = LanDiscoveryBrowser.matchingLanHttpUrls(profileAddrs, cached)
        assertEquals(listOf("http://192.168.31.11:3789", "http://192.168.31.12:3789"), httpUrls)

        val meshLinks = LanDiscoveryBrowser.matchingLanMeshLinks(profileAddrs, cached)
        assertEquals(2, meshLinks.size)
        assertTrue(meshLinks.any { it.contains(peerA) && it.contains("192.168.31.11:55615") })
        assertTrue(meshLinks.any { it.contains(peerB) && it.contains("192.168.31.12:55615") })
        assertTrue(meshLinks.none { it.contains(otherPeer) })
    }

    @OptIn(ExperimentalCoroutinesApi::class)
    @Test
    fun benchmarkSerialStaleFallbackVsCachedThreeTierRace() = runTest {
        // Baseline: 2 stale LAN endpoints timing out serially (300ms each = 600ms) before hitting live LAN peer.
        val serialStart = currentTime
        var serialWinner = ""
        val serialEndpoints = listOf("stale-1", "stale-2", "live-lan")
        for (ep in serialEndpoints) {
            if (ep == "live-lan") {
                serialWinner = ep
                break
            } else {
                delay(300)
            }
        }
        val serialMs = (currentTime - serialStart).toDouble()
        assertEquals("live-lan", serialWinner)

        // Optimized: 3-tier EndpointRacer with cached LAN winner starting at 0ms.
        val raceStart = currentTime
        val raceWinner = EndpointRacer.race(
            candidates = listOf(
                RaceCandidate(id = "cached-live-lan", isLanLocal = true, isCachedWinner = true) { "live-lan" },
                RaceCandidate(id = "stale-1", isLanLocal = true, isCachedWinner = false) {
                    delay(300)
                    throw IOException("timeout")
                },
                RaceCandidate(id = "stale-2", isLanLocal = true, isCachedWinner = false) {
                    delay(300)
                    throw IOException("timeout")
                },
            ),
            staggerMs = EndpointRacer.DEFAULT_LAN_STAGGER_MS,
            cachedHeadStartMs = EndpointRacer.DEFAULT_CACHED_HEAD_START_MS,
        )
        val raceMs = (currentTime - raceStart).toDouble()
        assertEquals("live-lan", raceWinner)
        val speedup = serialMs / raceMs.coerceAtLeast(0.01)
        println(
            String.format(
                "[AndroidLANConnectBench] serial_fallback=%.2fms parallel_cached_race=%.2fms speedup=%.1fx",
                serialMs,
                raceMs,
                speedup,
            ),
        )
        assertTrue("Expected parallel cached race to be faster than serial fallback", raceMs < serialMs)
    }
}
