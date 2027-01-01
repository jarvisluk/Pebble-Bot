package ai.pebble.android

import ai.pebble.android.data.EndpointRacer
import ai.pebble.android.data.HubException
import ai.pebble.android.data.HubJson
import ai.pebble.android.data.LANDiscoveredPeer
import ai.pebble.android.data.LANMeshGroup
import ai.pebble.android.data.MeshJoinBootstrap
import ai.pebble.android.data.cleanDiscoveredHostName
import ai.pebble.android.data.resolvedDiscoveredHostName
import ai.pebble.android.data.PairingDirection
import ai.pebble.android.data.PairingNodeContext
import ai.pebble.android.data.PairingPhase
import ai.pebble.android.data.PairingPreflight
import ai.pebble.android.data.PairingPreflightErrorCode
import ai.pebble.android.data.ParsedMeshInvite
import ai.pebble.android.data.PullPreflightOptions
import ai.pebble.android.data.RaceCandidate
import ai.pebble.android.data.buildInviteCandidateLinks
import ai.pebble.android.data.buildInviteRaceCandidates
import ai.pebble.android.data.hasDualPathMeshLink
import ai.pebble.android.data.isPrivateLanHost
import ai.pebble.android.data.isStaleJoinRequestError
import ai.pebble.android.data.orderInviteAddrs
import ai.pebble.android.data.pairingPhaseSubtitleKey
import ai.pebble.android.data.resolvePairingDirection
import ai.pebble.android.i18n.L
import ai.pebble.android.ui.connect.PairingScreenState
import ai.pebble.android.ui.connect.isValidPairingQr
import ai.pebble.android.ui.connect.transitionOnCancelPairing
import ai.pebble.android.ui.connect.transitionOnScannedQr
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.currentTime
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.IOException
import java.util.concurrent.atomic.AtomicBoolean

class PairingFastPathTest {

    @Test
    fun qrValidationAcceptsAllPebbleSchemesIncludingInviteAndMesh() {
        assertTrue(isValidPairingQr("pebble://join?p=peer123&t=tok&a=192.168.31.86:55615&tc=abc"))
        assertTrue(isValidPairingQr("  PEBBLE://JOIN?p=peer123&t=tok  "))
        assertTrue(isValidPairingQr("bothub://join?p=peer123&t=tok"))
        assertTrue(isValidPairingQr("mesh://peer123@192.168.1.10:55615?tailcat=abc"))
        assertTrue(isValidPairingQr("tailcat://connect/abc?port=3789#token=xyz"))
        assertTrue(isValidPairingQr("tailscale://my-mac:3789"))
        assertTrue(isValidPairingQr("http://192.168.1.10:3789#token=xyz"))
        assertTrue(isValidPairingQr("https://hub.example.com#token=xyz"))

        assertFalse(isValidPairingQr(""))
        assertFalse(isValidPairingQr("pebble://unknown"))
        assertFalse(isValidPairingQr("wifi:S:MySSID;P:pass;;"))
        assertFalse(isValidPairingQr("not-a-url"))
    }

    @Test
    fun scannedQrTransitionsUiImmediatelyToPairingStateAndSupportsCancel() {
        val initial = PairingScreenState(scanning = true, submitting = false, phase = PairingPhase.IDLE)
        val inviteUrl = "pebble://join?p=peer123&t=enroll-tok&a=192.168.31.86:55615&tc=node1"

        val afterValid = transitionOnScannedQr(initial, inviteUrl, invalidQrMessage = "Invalid QR")
        assertFalse("Camera should close immediately on valid QR", afterValid.scanning)
        assertTrue("Submitting/pairing card should appear immediately (0ms)", afterValid.submitting)
        assertEquals(PairingPhase.SCAN_CAPTURED, afterValid.phase)
        assertEquals(inviteUrl, afterValid.address)
        assertEquals("", afterValid.error)

        val afterCancel = transitionOnCancelPairing(afterValid)
        assertFalse(afterCancel.submitting)
        assertEquals(PairingPhase.IDLE, afterCancel.phase)
        assertEquals("", afterCancel.error)

        val afterInvalid = transitionOnScannedQr(initial, "https-not-valid", invalidQrMessage = "Invalid QR")
        assertTrue("Camera stays open on invalid QR", afterInvalid.scanning)
        assertFalse(afterInvalid.submitting)
        assertEquals(PairingPhase.IDLE, afterInvalid.phase)
        assertEquals("Invalid QR", afterInvalid.error)
    }

    @Test
    fun pairingPhaseLocalizedStringsExistInBothEnAndZh() {
        val prevLang = L.lang
        try {
            val phases = listOf(
                PairingPhase.SCAN_CAPTURED,
                PairingPhase.CONNECTING,
                PairingPhase.VERIFYING,
                PairingPhase.LOADING_WORKSPACE,
            )
            for (lang in listOf("en", "zh-CN")) {
                L.lang = lang
                assertNotEquals("pairingInProgress", L.t("pairingInProgress"))
                assertTrue(L.t("pairingInProgress").isNotBlank())
                for (phase in phases) {
                    val key = pairingPhaseSubtitleKey(phase)
                    assertTrue(key.isNotEmpty())
                    val text = L.t(key)
                    assertNotEquals(key, text)
                    assertTrue(text.isNotBlank())
                }
            }
        } finally {
            L.lang = prevLang
        }
    }

    @Test
    fun cellularAwareInviteOrderingSkipsPrivateLanWhenPublicOrRemoteExists() {
        assertTrue(isPrivateLanHost("192.168.31.86:55615"))
        assertTrue(isPrivateLanHost("10.0.0.5:55615"))
        assertTrue(isPrivateLanHost("172.16.4.2:55615"))
        assertTrue(isPrivateLanHost("mac-mini.local:55615"))
        assertTrue(isPrivateLanHost("[fe80::1]:55615"))
        assertFalse(isPrivateLanHost("[2409:8a55:2010:1::1]:55615"))
        assertFalse(isPrivateLanHost("203.0.113.10:55615"))

        val invite = ParsedMeshInvite(
            peerId = "12D3KooWTestPeer",
            enrollToken = "tok123",
            addrs = listOf(
                "192.168.31.86:55615",
                "192.168.31.186:55615",
                "[2409:8a55:2010:1::1]:55615",
            ),
            relay = "relay.pebble.example:443",
            tailcat = "tc-node-1",
            name = "Mac Mini",
        )

        val cellularLinks = buildInviteCandidateLinks(invite, onPureCellular = true)
        assertTrue("Public IPv6 should be first on cellular", cellularLinks.first().contains("[2409:8a55:2010:1::1]:55615"))
        assertTrue("Private LAN IPv4s should be omitted on pure cellular", cellularLinks.none { it.contains("192.168.") })
        assertTrue("Underlay mesh link should be included", cellularLinks.any { it.startsWith("pebble://mesh/12D3KooWTestPeer?") })
        assertTrue("Tailcat fallback should be included", cellularLinks.any { it.startsWith("tailcat://connect/tc-node-1") })

        val wifiLinks = buildInviteCandidateLinks(invite, onPureCellular = false)
        assertTrue("Private LAN IPv4 should be first on Wi-Fi", wifiLinks.first().contains("192.168.31.86:55615"))
        assertTrue("Public IPv6 should also be present on Wi-Fi", wifiLinks.any { it.contains("[2409:8a55:2010:1::1]:55615") })
        assertEquals(wifiLinks.size, buildInviteRaceCandidates(invite, onPureCellular = false).size)

        val lanOnlyOrdered = orderInviteAddrs(
            addrs = listOf("192.168.1.5:55615"),
            onPureCellular = true,
            hasRemoteFallback = false,
        )
        assertEquals(listOf("192.168.1.5:55615"), lanOnlyOrdered)

        assertTrue(hasDualPathMeshLink("mesh://peer1@192.168.1.5:55615?tailcat=abc"))
        assertFalse(hasDualPathMeshLink("mesh://peer1@192.168.1.5:55615"))
    }

    @OptIn(ExperimentalCoroutinesApi::class)
    @Test
    fun parallelRaceWinsInRelayLatencyAndCancelsBlackholedLan() = runTest {
        val lanCancelled = AtomicBoolean(false)
        val startMs = currentTime
        val winner = EndpointRacer.race(
            candidates = listOf(
                RaceCandidate(id = "lan-blackhole", isLanLocal = true) {
                    try {
                        delay(5_000L)
                        "lan"
                    } catch (ce: CancellationException) {
                        lanCancelled.set(true)
                        throw ce
                    }
                },
                RaceCandidate(id = "relay-fast", isLanLocal = false) {
                    delay(40L)
                    "relay"
                },
            ),
            staggerMs = 100L,
        )
        val elapsedMs = currentTime - startMs

        assertEquals("relay", winner)
        assertTrue("Expected parallel race to finish in < 1000ms, took ${elapsedMs}ms", elapsedMs < 1_000L)
        runCurrent()
        assertTrue("Losing blackholed LAN attempt must be cancelled immediately", lanCancelled.get())
    }

    @OptIn(ExperimentalCoroutinesApi::class)
    @Test
    fun parallelRaceWakesRemoteImmediatelyWhenLanFailsFast() = runTest {
        val startMs = currentTime
        val winner = EndpointRacer.race(
            candidates = listOf(
                RaceCandidate(id = "lan-refused", isLanLocal = true) {
                    delay(10L)
                    throw IOException("ECONNREFUSED")
                },
                RaceCandidate(id = "relay-ok", isLanLocal = false) {
                    delay(30L)
                    "relay"
                },
            ),
            staggerMs = 1_500L,
        )
        val elapsedMs = currentTime - startMs

        assertEquals("relay", winner)
        assertTrue("Remote should start immediately after LAN fast-fails without waiting 1500ms stagger, took ${elapsedMs}ms", elapsedMs < 500L)
    }

    @OptIn(ExperimentalCoroutinesApi::class)
    @Test
    fun parallelRaceAbortsImmediatelyOnUnauthorizedAndCancelsLosers() = runTest {
        val slowCancelled = AtomicBoolean(false)
        val startMs = currentTime
        var caught: Throwable? = null
        try {
            EndpointRacer.race(
                candidates = listOf(
                    RaceCandidate(id = "lan-slow", isLanLocal = true) {
                        try {
                            delay(5_000L)
                            "lan"
                        } catch (ce: CancellationException) {
                            slowCancelled.set(true)
                            throw ce
                        }
                    },
                    RaceCandidate(id = "relay-401", isLanLocal = false) {
                        delay(20L)
                        throw HubException("invalid_or_expired_invite", unauthorized = true, status = 401)
                    },
                ),
                staggerMs = 50L,
            )
        } catch (t: Throwable) {
            caught = t
        }
        val elapsedMs = currentTime - startMs

        assertTrue(caught is HubException && caught.unauthorized)
        assertTrue("Expected fast-fail < 500ms, took ${elapsedMs}ms", elapsedMs < 500L)
        runCurrent()
        assertTrue("Slow candidate must be cancelled on 401 abort", slowCancelled.get())
    }

    @OptIn(ExperimentalCoroutinesApi::class)
    @Test
    fun outerCancellationCancelsAllInFlightCandidates() = runTest {
        val cand1Started = kotlinx.coroutines.CompletableDeferred<Unit>()
        val cand2Started = kotlinx.coroutines.CompletableDeferred<Unit>()
        val cand1Cancelled = AtomicBoolean(false)
        val cand2Cancelled = AtomicBoolean(false)
        val job = launch {
            EndpointRacer.race(
                candidates = listOf(
                    RaceCandidate(id = "c1", isLanLocal = true) {
                        try {
                            cand1Started.complete(Unit)
                            delay(10_000L)
                            "1"
                        } catch (ce: CancellationException) {
                            cand1Cancelled.set(true)
                            throw ce
                        }
                    },
                    RaceCandidate(id = "c2", isLanLocal = false) {
                        try {
                            cand2Started.complete(Unit)
                            delay(10_000L)
                            "2"
                        } catch (ce: CancellationException) {
                            cand2Cancelled.set(true)
                            throw ce
                        }
                    },
                ),
                staggerMs = 10L,
            )
        }
        runCurrent()
        cand1Started.await()
        advanceTimeBy(10L)
        runCurrent()
        cand2Started.await()
        job.cancel()
        job.join()
        assertTrue(cand1Cancelled.get())
        assertTrue(cand2Cancelled.get())
    }

    @Test
    fun lanDiscoveryHostnameSanitizationStripsPeerIdTailsAndLocalSuffix() {
        assertEquals("predator", cleanDiscoveredHostName("predator-a0c1-5d43350874"))
        assertEquals("predator", cleanDiscoveredHostName("predator-a0c1-5d43350874.local."))
        assertEquals("Mac-Mini", cleanDiscoveredHostName("Mac-Mini.local."))
        assertEquals("Mac-Mini", cleanDiscoveredHostName("Mac-Mini.local"))
        assertEquals("workstation", cleanDiscoveredHostName("workstation-5d43350874"))
        assertEquals("mac-mini-2", cleanDiscoveredHostName("mac-mini-2"))
        assertEquals(
            "Mac Mini",
            resolvedDiscoveredHostName(
                mapOf("name" to "Mac Mini", "hostname" to "mac-mini.local"),
                fallback = "predator-a0c1-5d43350874",
            ),
        )
        assertEquals(
            "predator",
            resolvedDiscoveredHostName(
                mapOf("hostname" to "predator-a0c1-5d43350874.local."),
                fallback = "fallback-0000-11223344",
            ),
        )
    }

    @Test
    fun lanMeshGroupCandidateLinksAndBootstrapPeersIncludeAllMachines() {
        val p1 = LANDiscoveredPeer(
            peerId = "peer1",
            meshId = "mesh-1",
            name = "predator-a0c1-5d43350874",
            priorityTier = "primary",
            meshPort = 3789,
            addrs = listOf("192.168.31.13:3789", "192.168.31.14:3789"),
            meshLink = "mesh://peer1@192.168.31.13:3789",
        )
        val p2 = LANDiscoveredPeer(
            peerId = "peer2",
            meshId = "mesh-1",
            name = "Mac-Mini.local",
            priorityTier = "standard",
            meshPort = 3789,
            addrs = listOf("192.168.31.20:3789"),
            meshLink = "mesh://peer2@192.168.31.20:3789",
        )
        assertEquals("predator", p1.displayName)
        assertEquals("Mac-Mini", p2.displayName)
        val group = LANMeshGroup(meshId = "mesh-1", primaryPeer = p1, peers = listOf(p1, p2))
        val links = group.candidateMeshLinks()
        assertEquals(2, links.size)
        assertTrue(links[0].contains("192.168.31.13:3789") && links[0].contains("192.168.31.14"))
        assertEquals("pebble://mesh/peer2@192.168.31.20:3789", links[1])

        val bs = HubJson.decodeFromString<MeshJoinBootstrap>(
            """{"meshId":"mesh-1","meshLink":"mesh://peer1@192.168.31.13:3789","peers":[{"peerId":"peer2","name":"Mac Mini","link":"mesh://peer2@192.168.31.20:3789","online":true},{"peerId":"peer3","name":"MacBook","link":"mesh://peer3@192.168.31.21:3789","online":true}]}"""
        )
        assertEquals(2, bs.peers.size)
        assertEquals("mesh://peer2@192.168.31.20:3789", bs.peers[0].link)
        assertEquals("mesh://peer3@192.168.31.21:3789", bs.peers[1].link)
    }

    @Test
    fun pairingDirectionResolvesAllFourCases() {
        assertEquals(PairingDirection.SAME_MESH, resolvePairingDirection("mesh-a", 2, "mesh-a", 2))
        assertEquals(PairingDirection.JOIN_TARGET, resolvePairingDirection("", 0, "mesh-b", 1))
        assertEquals(PairingDirection.JOIN_TARGET, resolvePairingDirection("mesh-a", 1, "mesh-b", 3))
        assertEquals(PairingDirection.PULL_TARGET, resolvePairingDirection("mesh-a", 2, "mesh-b", 1))
        assertEquals(PairingDirection.CHOOSE, resolvePairingDirection("mesh-a", 2, "mesh-b", 3))
        assertEquals(PairingDirection.CHOOSE, resolvePairingDirection("", 3, "mesh-b", 1))
        assertEquals(PairingDirection.CHOOSE, resolvePairingDirection("mesh-a", 3, "default", 1))
    }

    @Test
    fun pairingPreflightCircuitBreakerEnforcesHardGates() {
        val localMulti = PairingNodeContext(peerId = "peer-local", meshId = "a1b2c3d4e5f6", meshName = "Main", meshSize = 3, peerCount = 2, pebbleLinked = true)
        val standaloneHost = PairingNodeContext(peerId = "peer-win", meshId = "f6e5d4c3b2a1", meshName = "WinPC", meshSize = 1, peerCount = 0, pebbleLinked = false)
        val healthyPeer = PairingNodeContext(peerId = "peer-mac", meshId = "112233445566", meshName = "Mac", meshSize = 2, peerCount = 1, pebbleLinked = true)
        val freshPebble = PairingNodeContext(peerId = "peer-new", meshId = "665544332211", meshName = "NewMac", meshSize = 1, peerCount = 0, pebbleLinked = true)

        assertEquals(PairingDirection.JOIN_TARGET, resolvePairingDirection(localMulti, standaloneHost))
        val standaloneErr = PairingPreflight.validatePullEnroll(localMulti, standaloneHost)
        assertEquals(PairingPreflightErrorCode.STANDALONE_PULL_UNSUPPORTED, standaloneErr?.code)

        assertEquals(PairingDirection.CHOOSE, resolvePairingDirection(localMulti, healthyPeer))
        val nonEmptyErr = PairingPreflight.validatePullEnroll(localMulti, healthyPeer)
        assertEquals(PairingPreflightErrorCode.NON_EMPTY_MESH_SWITCH_BLOCKED, nonEmptyErr?.code)
        assertEquals(true, nonEmptyErr?.requireConfirmation)
        assertEquals(null, PairingPreflight.validatePullEnroll(localMulti, healthyPeer, PullPreflightOptions(allowReplaceNonEmptyMesh = true)))

        assertEquals(PairingDirection.PULL_TARGET, resolvePairingDirection(localMulti, freshPebble))
        assertEquals(null, PairingPreflight.validatePullEnroll(localMulti, freshPebble))

        val selfErr = PairingPreflight.validatePullEnroll(localMulti, localMulti.copy(meshId = "998877665544"))
        assertEquals(PairingPreflightErrorCode.SELF_PAIRING_BLOCKED, selfErr?.code)

        assertFalse(isStaleJoinRequestError(HubException("blocked", status = 409, code = "non_empty_mesh_switch_blocked")))
        assertTrue(isStaleJoinRequestError(HubException("expired", status = 409, code = "join_request_expired")))
        assertTrue(isStaleJoinRequestError(HubException("legacy conflict", status = 409, code = "")))
    }
}
