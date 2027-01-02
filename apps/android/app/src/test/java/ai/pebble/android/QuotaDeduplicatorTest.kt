package ai.pebble.android

import ai.pebble.android.data.HarnessQuota
import ai.pebble.android.data.HarnessQuotasResp
import ai.pebble.android.data.QuotaBucket
import ai.pebble.android.data.QuotaCreditBalance
import ai.pebble.android.data.QuotaGroup
import ai.pebble.android.data.QuotaHistoryPoint
import ai.pebble.android.ui.settings.QuotaBottomIssue
import ai.pebble.android.ui.settings.QuotaMachineTarget
import ai.pebble.android.ui.settings.QuotaNodeInput
import ai.pebble.android.ui.settings.computeQuotaCycleCurve
import ai.pebble.android.ui.settings.deduplicateQuotas
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.time.Instant

class QuotaDeduplicatorTest {
    private val hostA = QuotaMachineTarget(peerId = "peer-macbook", name = "MacBook Pro")
    private val hostB = QuotaMachineTarget(peerId = "peer-mini", name = "Mac mini")
    private val hostC = QuotaMachineTarget(peerId = "peer-linux", name = "Predator")

    private fun bucket(
        id: String = "5h",
        label: String = "5-hour",
        rem: Double = 80.0,
        resetAt: String? = "2026-12-31T15:00:00Z",
        syntheticReset: Boolean = false,
        history: List<QuotaHistoryPoint>? = null,
    ) = QuotaBucket(
        id = id,
        label = label,
        window = "5h",
        windowMinutes = 300,
        usedPercent = 100.0 - rem,
        remainingPercent = rem,
        resetAt = resetAt,
        syntheticReset = syntheticReset,
        history = history,
    )

    private fun quota(
        harnessId: String,
        label: String = harnessId,
        status: String = "ok",
        account: String? = null,
        plan: String? = null,
        fetchedAt: String? = "2026-12-31T12:00:00Z",
        groups: List<QuotaGroup>? = listOf(QuotaGroup(id = "default", name = "Default", buckets = listOf(bucket()))),
        credits: QuotaCreditBalance? = null,
        error: String? = null,
    ) = HarnessQuota(
        harnessId = harnessId,
        label = label,
        installed = true,
        status = status,
        account = account,
        plan = plan,
        fetchedAt = fetchedAt,
        groups = groups,
        credits = credits,
        error = error,
    )

    @Test
    fun deduplicatesAgyAndCodexByCaseInsensitiveAccount() {
        val nodes = listOf(
            QuotaNodeInput(
                machine = hostA,
                resp = HarnessQuotasResp(
                    peerId = hostA.peerId,
                    fetchedAt = "2026-12-31T12:00:00Z",
                    quotas = listOf(
                        quota(
                            harnessId = "codex",
                            label = "Codex",
                            account = "Alice@Example.com",
                            plan = "plus",
                            fetchedAt = "2026-12-31T12:00:00Z",
                            groups = listOf(QuotaGroup(id = "g1", name = "Rate", buckets = listOf(bucket(rem = 72.0)))),
                        ),
                        quota(
                            harnessId = "agy",
                            label = "Antigravity",
                            account = "alice@example.com",
                            fetchedAt = "2026-12-31T12:05:00Z",
                            groups = listOf(QuotaGroup(id = "g1", name = "Models", buckets = listOf(bucket(rem = 60.0)))),
                        ),
                    ),
                ),
            ),
            QuotaNodeInput(
                machine = hostB,
                resp = HarnessQuotasResp(
                    peerId = hostB.peerId,
                    fetchedAt = "2026-12-31T12:10:00Z",
                    quotas = listOf(
                        quota(
                            harnessId = "codex",
                            label = "Codex",
                            account = "alice@example.com",
                            plan = "plus",
                            fetchedAt = "2026-12-31T12:10:00Z",
                            groups = listOf(QuotaGroup(id = "g1", name = "Rate", buckets = listOf(bucket(rem = 65.0)))),
                        ),
                        quota(
                            harnessId = "agy",
                            label = "Antigravity",
                            account = "ALICE@EXAMPLE.COM",
                            fetchedAt = "2026-12-31T12:01:00Z",
                            groups = listOf(QuotaGroup(id = "g1", name = "Models", buckets = listOf(bucket(rem = 70.0)))),
                        ),
                        quota(
                            harnessId = "codex",
                            label = "Codex",
                            account = "bob@example.com",
                            fetchedAt = "2026-12-31T12:08:00Z",
                            groups = listOf(QuotaGroup(id = "g1", name = "Rate", buckets = listOf(bucket(rem = 95.0)))),
                        ),
                    ),
                ),
            ),
        )

        val view = deduplicateQuotas(nodes)
        assertEquals(3, view.cards.size)
        assertTrue(view.bottomIssues.isEmpty())

        val codexAlice = view.cards.first { it.harnessId == "codex" && it.displayAccount.equals("alice@example.com", ignoreCase = true) }
        assertEquals(2, codexAlice.sourceHosts.size)
        assertNull(codexAlice.unaliasedHostName)
        assertEquals(65.0, codexAlice.groups.first().buckets.first().remainingPercent!!, 1e-6)

        val agyAlice = view.cards.first { it.harnessId == "agy" }
        assertEquals(2, agyAlice.sourceHosts.size)
        assertEquals(60.0, agyAlice.groups.first().buckets.first().remainingPercent!!, 1e-6)

        val codexBob = view.cards.first { it.harnessId == "codex" && it.displayAccount == "bob@example.com" }
        assertEquals(1, codexBob.sourceHosts.size)
    }

    @Test
    fun deduplicatesGrokByTeamId() {
        val nodes = listOf(
            QuotaNodeInput(
                machine = hostA,
                resp = HarnessQuotasResp(
                    peerId = hostA.peerId,
                    fetchedAt = "2026-12-31T12:00:00Z",
                    quotas = listOf(
                        quota(
                            harnessId = "grok",
                            label = "Grok",
                            account = "team:Team-Alpha",
                            fetchedAt = "2026-12-31T12:00:00Z",
                            groups = emptyList(),
                            credits = QuotaCreditBalance(currency = "USD", balance = 42.5),
                        ),
                    ),
                ),
            ),
            QuotaNodeInput(
                machine = hostB,
                resp = HarnessQuotasResp(
                    peerId = hostB.peerId,
                    fetchedAt = "2026-12-31T12:12:00Z",
                    quotas = listOf(
                        quota(
                            harnessId = "grok",
                            label = "Grok",
                            account = "team:team-alpha",
                            fetchedAt = "2026-12-31T12:12:00Z",
                            groups = emptyList(),
                            credits = QuotaCreditBalance(currency = "USD", balance = 39.25),
                        ),
                    ),
                ),
            ),
        )

        val view = deduplicateQuotas(nodes)
        assertEquals(1, view.cards.size)
        val grokCard = view.cards.single()
        assertEquals(2, grokCard.sourceHosts.size)
        assertEquals(39.25, grokCard.credits!!.balance!!, 1e-6)
        assertTrue(view.aliasTargets.isEmpty())
    }

    @Test
    fun keepsUnaliasedNoEmailEnginesSeparateAndMergesMatchingAliases() {
        val nodes = listOf(
            QuotaNodeInput(
                machine = hostA,
                resp = HarnessQuotasResp(
                    peerId = hostA.peerId,
                    fetchedAt = "2026-12-31T12:00:00Z",
                    quotas = listOf(
                        quota(
                            harnessId = "claude",
                            label = "Claude",
                            account = "",
                            fetchedAt = "2026-12-31T12:00:00Z",
                            groups = listOf(QuotaGroup(id = "default", name = "Default", buckets = listOf(bucket(rem = 70.0)))),
                        ),
                        quota(
                            harnessId = "dsh",
                            label = "DeepSeek",
                            account = null,
                            fetchedAt = "2026-12-31T12:00:00Z",
                            groups = emptyList(),
                            credits = QuotaCreditBalance(currency = "CNY", balance = 88.0),
                        ),
                    ),
                ),
            ),
            QuotaNodeInput(
                machine = hostB,
                resp = HarnessQuotasResp(
                    peerId = hostB.peerId,
                    fetchedAt = "2026-12-31T12:05:00Z",
                    quotas = listOf(
                        quota(
                            harnessId = "claude",
                            label = "Claude",
                            account = "",
                            fetchedAt = "2026-12-31T12:05:00Z",
                            groups = listOf(QuotaGroup(id = "default", name = "Default", buckets = listOf(bucket(rem = 55.0)))),
                        ),
                        quota(
                            harnessId = "dsh",
                            label = "DeepSeek",
                            account = "",
                            fetchedAt = "2026-12-31T12:05:00Z",
                            groups = emptyList(),
                            credits = QuotaCreditBalance(currency = "CNY", balance = 86.5),
                        ),
                    ),
                ),
            ),
        )

        val unaliased = deduplicateQuotas(nodes, accountAliases = emptyMap())
        assertEquals(4, unaliased.cards.size)
        val claudeCards = unaliased.cards.filter { it.harnessId == "claude" }
        assertEquals(2, claudeCards.size)
        assertEquals(setOf("MacBook Pro", "Mac mini"), claudeCards.map { it.unaliasedHostName }.toSet())
        val dshCards = unaliased.cards.filter { it.harnessId == "dsh" }
        assertEquals(2, dshCards.size)
        assertEquals(4, unaliased.aliasTargets.size)

        val aliased = deduplicateQuotas(
            nodes,
            accountAliases = mapOf(
                "${hostA.peerId}:claude" to "Work Max",
                "${hostB.peerId}:claude" to "work max",
                "${hostA.peerId}:dsh" to "Main API",
                "${hostB.peerId}:dsh" to "Main API",
            ),
        )
        assertEquals(2, aliased.cards.size)
        val mergedClaude = aliased.cards.first { it.harnessId == "claude" }
        assertEquals(2, mergedClaude.sourceHosts.size)
        assertNull(mergedClaude.unaliasedHostName)
        assertTrue(mergedClaude.displayAccount.equals("Work Max", ignoreCase = true))
        assertEquals(55.0, mergedClaude.groups.first().buckets.first().remainingPercent!!, 1e-6)

        val mergedDsh = aliased.cards.first { it.harnessId == "dsh" }
        assertEquals(2, mergedDsh.sourceHosts.size)
        assertEquals("Main API", mergedDsh.displayAccount)
        assertEquals(86.5, mergedDsh.credits!!.balance!!, 1e-6)
    }

    @Test
    fun prefersNonSyntheticResetOverNewerSyntheticResetAndMergesMultiHostHistory() {
        val resetAt = "2026-12-31T15:00:00Z"
        val nodes = listOf(
            QuotaNodeInput(
                machine = hostA,
                resp = HarnessQuotasResp(
                    peerId = hostA.peerId,
                    fetchedAt = "2026-12-31T12:20:00Z",
                    quotas = listOf(
                        quota(
                            harnessId = "claude",
                            label = "Claude",
                            fetchedAt = "2026-12-31T12:20:00Z",
                            groups = listOf(
                                QuotaGroup(
                                    id = "default",
                                    name = "Default",
                                    buckets = listOf(
                                        bucket(
                                            rem = 64.0,
                                            resetAt = resetAt,
                                            syntheticReset = false,
                                            history = listOf(
                                                QuotaHistoryPoint("2026-12-31T10:30:00Z", 90.0),
                                                QuotaHistoryPoint("2026-12-31T11:30:00Z", 76.0),
                                                QuotaHistoryPoint("2026-12-31T12:20:00Z", 64.0),
                                            ),
                                        ),
                                    ),
                                ),
                            ),
                        ),
                    ),
                ),
            ),
            QuotaNodeInput(
                machine = hostB,
                resp = HarnessQuotasResp(
                    peerId = hostB.peerId,
                    fetchedAt = "2026-12-31T12:30:00Z",
                    quotas = listOf(
                        quota(
                            harnessId = "claude",
                            label = "Claude",
                            fetchedAt = "2026-12-31T12:30:00Z",
                            groups = listOf(
                                QuotaGroup(
                                    id = "default",
                                    name = "Default",
                                    buckets = listOf(
                                        bucket(
                                            rem = 100.0,
                                            resetAt = "",
                                            syntheticReset = true,
                                            history = null,
                                        ),
                                    ),
                                ),
                            ),
                        ),
                    ),
                ),
            ),
            QuotaNodeInput(
                machine = hostC,
                resp = HarnessQuotasResp(
                    peerId = hostC.peerId,
                    fetchedAt = "2026-12-31T12:10:00Z",
                    quotas = listOf(
                        quota(
                            harnessId = "claude",
                            label = "Claude",
                            fetchedAt = "2026-12-31T12:10:00Z",
                            groups = listOf(
                                QuotaGroup(
                                    id = "default",
                                    name = "Default",
                                    buckets = listOf(
                                        bucket(
                                            rem = 68.0,
                                            resetAt = resetAt,
                                            syntheticReset = false,
                                            history = listOf(
                                                QuotaHistoryPoint("2026-12-31T11:00:00Z", 82.0),
                                                QuotaHistoryPoint("2026-12-31T11:30:00Z", 78.0),
                                                QuotaHistoryPoint("2026-12-31T12:10:00Z", 68.0),
                                            ),
                                        ),
                                    ),
                                ),
                            ),
                        ),
                    ),
                ),
            ),
        )

        val aliases = mapOf(
            "${hostA.peerId}:claude" to "Shared Claude",
            "${hostB.peerId}:claude" to "Shared Claude",
            "${hostC.peerId}:claude" to "Shared Claude",
        )
        val view = deduplicateQuotas(nodes, accountAliases = aliases)
        assertEquals(1, view.cards.size)
        val mergedBucket = view.cards.single().groups.single().buckets.single()
        assertFalse(mergedBucket.syntheticReset)
        assertEquals(64.0, mergedBucket.remainingPercent!!, 1e-6)
        assertEquals(resetAt, mergedBucket.resetAt)

        val mergedHistory = mergedBucket.history!!
        assertEquals(
            listOf(
                "2026-12-31T10:30:00Z",
                "2026-12-31T11:00:00Z",
                "2026-12-31T11:30:00Z",
                "2026-12-31T12:10:00Z",
                "2026-12-31T12:20:00Z",
            ),
            mergedHistory.map { it.ts },
        )
        // Same timestamp 11:30:00Z keeps lower remainingPercent (76.0 vs 78.0)
        assertEquals(76.0, mergedHistory[2].remainingPercent, 1e-6)

        val curve = computeQuotaCycleCurve(
            history = mergedHistory,
            rem = mergedBucket.remainingPercent ?: 0.0,
            resetAt = Instant.parse(resetAt),
            windowSec = 300.0 * 60.0,
            now = Instant.parse("2026-12-31T12:30:00Z"),
        )
        assertTrue(curve.points.size >= 5)
        for (i in 1 until curve.points.size) {
            assertTrue("curve must stay non-increasing", curve.points[i].y <= curve.points[i - 1].y)
        }
    }

    @Test
    fun routesPartialIssuesToHealthyCardsAndUnattributedOrNodeErrorsToBottom() {
        val nodes = listOf(
            QuotaNodeInput(
                machine = hostA,
                resp = HarnessQuotasResp(
                    peerId = hostA.peerId,
                    fetchedAt = "2026-12-31T12:00:00Z",
                    quotas = listOf(
                        quota(harnessId = "codex", label = "Codex", status = "ok", account = "alice@example.com"),
                    ),
                ),
            ),
            QuotaNodeInput(
                machine = hostB,
                resp = HarnessQuotasResp(
                    peerId = hostB.peerId,
                    fetchedAt = "2026-12-31T12:05:00Z",
                    quotas = listOf(
                        quota(
                            harnessId = "codex",
                            label = "Codex",
                            status = "needs_login",
                            account = "alice@example.com",
                            groups = emptyList(),
                        ),
                        quota(
                            harnessId = "claude",
                            label = "Claude",
                            status = "needs_login",
                            account = "",
                            groups = emptyList(),
                        ),
                        quota(
                            harnessId = "agy",
                            label = "Antigravity",
                            status = "error",
                            account = "charlie@example.com",
                            groups = emptyList(),
                            error = "rate limited",
                        ),
                    ),
                ),
            ),
            QuotaNodeInput(
                machine = hostC,
                resp = null,
                error = "connection refused",
            ),
        )

        val view = deduplicateQuotas(nodes)
        assertEquals(1, view.cards.size)
        val codexCard = view.cards.single()
        assertEquals("codex", codexCard.harnessId)
        assertEquals(1, codexCard.partialIssues.size)
        assertEquals(hostB.name, codexCard.partialIssues.single().hostName)
        assertEquals("needs_login", codexCard.partialIssues.single().status)

        // Bottom issues should have: Predator (HostError), Mac mini Claude (unattributed needs_login), Mac mini Agy (no healthy card)
        assertEquals(3, view.bottomIssues.size)
        assertTrue(view.bottomIssues.any { it is QuotaBottomIssue.HostError && it.hostName == "Predator" && it.error == "connection refused" })
        assertTrue(view.bottomIssues.any { it is QuotaBottomIssue.EngineIssue && it.harnessId == "claude" && it.account == null && it.status == "needs_login" })
        assertTrue(view.bottomIssues.any { it is QuotaBottomIssue.EngineIssue && it.harnessId == "agy" && it.account == "charlie@example.com" && it.error == "rate limited" })
        // Alice's codex partial issue must NOT be duplicated in bottomIssues
        assertFalse(view.bottomIssues.any { it is QuotaBottomIssue.EngineIssue && it.harnessId == "codex" })
    }

    @Test
    fun attachesAliasedHostIssueToHealthyCardAndDropsPriorCycleHistory() {
        val curReset = "2026-12-31T15:00:00Z"
        val prevReset = "2026-12-31T10:00:00Z"
        val nodes = listOf(
            QuotaNodeInput(
                machine = hostA,
                resp = HarnessQuotasResp(
                    peerId = hostA.peerId,
                    fetchedAt = "2026-12-31T12:15:00Z",
                    quotas = listOf(
                        quota(
                            harnessId = "claude",
                            label = "Claude",
                            fetchedAt = "2026-12-31T12:15:00Z",
                            groups = listOf(
                                QuotaGroup(
                                    id = "default",
                                    name = "Default",
                                    buckets = listOf(
                                        bucket(
                                            rem = 85.0,
                                            resetAt = curReset,
                                            history = listOf(
                                                QuotaHistoryPoint("2026-12-31T10:30:00Z", 95.0),
                                                QuotaHistoryPoint("2026-12-31T12:15:00Z", 85.0),
                                            ),
                                        ),
                                    ),
                                ),
                            ),
                        ),
                    ),
                ),
            ),
            QuotaNodeInput(
                machine = hostB,
                resp = HarnessQuotasResp(
                    peerId = hostB.peerId,
                    fetchedAt = "2026-12-31T09:50:00Z",
                    quotas = listOf(
                        quota(
                            harnessId = "claude",
                            label = "Claude",
                            fetchedAt = "2026-12-31T09:50:00Z",
                            groups = listOf(
                                QuotaGroup(
                                    id = "default",
                                    name = "Default",
                                    buckets = listOf(
                                        bucket(
                                            rem = 12.0,
                                            resetAt = prevReset,
                                            history = listOf(
                                                QuotaHistoryPoint("2026-12-31T09:00:00Z", 25.0),
                                                QuotaHistoryPoint("2026-12-31T09:50:00Z", 12.0),
                                            ),
                                        ),
                                    ),
                                ),
                            ),
                        ),
                    ),
                ),
            ),
            QuotaNodeInput(
                machine = hostC,
                resp = HarnessQuotasResp(
                    peerId = hostC.peerId,
                    fetchedAt = "2026-12-31T12:20:00Z",
                    quotas = listOf(
                        quota(
                            harnessId = "claude",
                            label = "Claude",
                            status = "error",
                            groups = emptyList(),
                            error = "token expired",
                        ),
                    ),
                ),
            ),
        )

        val aliases = mapOf(
            "${hostA.peerId}:claude" to "Work",
            "${hostB.peerId}:claude" to "Work",
            "${hostC.peerId}:claude" to "Work",
        )
        val view = deduplicateQuotas(nodes, accountAliases = aliases)
        assertEquals(1, view.cards.size)
        assertTrue(view.bottomIssues.isEmpty())

        val card = view.cards.single()
        assertEquals(1, card.partialIssues.size)
        assertEquals("Predator", card.partialIssues.single().hostName)
        assertEquals("token expired", card.partialIssues.single().error)

        val mergedBucket = card.groups.single().buckets.single()
        assertEquals(85.0, mergedBucket.remainingPercent!!, 1e-6)
        assertEquals(
            listOf("2026-12-31T10:30:00Z", "2026-12-31T12:15:00Z"),
            mergedBucket.history!!.map { it.ts },
        )
    }

    @Test
    fun rejectsSecretLikeTokensFromDedupAndDisplay() {
        val nodes = listOf(
            QuotaNodeInput(
                machine = hostA,
                resp = HarnessQuotasResp(
                    peerId = hostA.peerId,
                    fetchedAt = "2026-12-31T12:00:00Z",
                    quotas = listOf(quota(harnessId = "codex", label = "Codex", account = "sk-proj-secret-12345")),
                ),
            ),
            QuotaNodeInput(
                machine = hostB,
                resp = HarnessQuotasResp(
                    peerId = hostB.peerId,
                    fetchedAt = "2026-12-31T12:05:00Z",
                    quotas = listOf(quota(harnessId = "codex", label = "Codex", account = "sk-proj-secret-12345")),
                ),
            ),
        )

        val view = deduplicateQuotas(nodes)
        assertEquals(2, view.cards.size)
        assertTrue(view.cards.all { it.displayAccount.isEmpty() && !it.unaliasedHostName.isNullOrBlank() })
    }

    @Test
    fun autoDeduplicatesClaudeByEmailNormalizesHostPrefixAliasesAndRejectsAizaKey() {
        val nodes = listOf(
            QuotaNodeInput(
                machine = QuotaMachineTarget(peerId = "host:peer-macbook", name = "MacBook Pro"),
                resp = HarnessQuotasResp(
                    peerId = "host:peer-macbook",
                    fetchedAt = "2027-01-02T12:00:00Z",
                    quotas = listOf(
                        quota(harnessId = "claude", label = "Claude Code", account = "Dev@Example.COM", fetchedAt = "2027-01-02T12:00:00Z"),
                        quota(harnessId = "dsh", label = "DeepSeek", account = "", groups = emptyList(), credits = QuotaCreditBalance(currency = "CNY", balance = 50.0)),
                        quota(harnessId = "agy", label = "Antigravity CLI", account = "AIzaSyFakeKey123"),
                    ),
                ),
            ),
            QuotaNodeInput(
                machine = hostB,
                resp = HarnessQuotasResp(
                    peerId = hostB.peerId,
                    fetchedAt = "2027-01-02T12:05:00Z",
                    quotas = listOf(
                        quota(harnessId = "claude", label = "Claude Code", account = "dev@example.com", fetchedAt = "2027-01-02T12:05:00Z"),
                        quota(harnessId = "dsh", label = "DeepSeek", account = "", groups = emptyList(), credits = QuotaCreditBalance(currency = "CNY", balance = 48.0)),
                    ),
                ),
            ),
            QuotaNodeInput(
                machine = hostC,
                resp = HarnessQuotasResp(
                    peerId = hostC.peerId,
                    fetchedAt = "2027-01-02T12:06:00Z",
                    quotas = listOf(
                        quota(harnessId = "claude", label = "Claude Code", account = "other@example.com", fetchedAt = "2027-01-02T12:06:00Z"),
                    ),
                ),
            ),
        )

        val view = deduplicateQuotas(
            nodes,
            accountAliases = mapOf(
                "peer-macbook:dsh" to "Org DeepSeek",
                "host:${hostB.peerId}:dsh" to "org deepseek",
            ),
        )
        // 2 claude cards (dev@example.com merged + other@example.com separate), 1 merged dsh card, 1 unattributed agy fallback
        assertEquals(4, view.cards.size)
        val devClaude = view.cards.first { it.harnessId == "claude" && it.displayAccount.equals("dev@example.com", ignoreCase = true) }
        assertEquals(2, devClaude.sourceHosts.size)
        val dshCard = view.cards.first { it.harnessId == "dsh" }
        assertEquals(2, dshCard.sourceHosts.size)
        val agyCard = view.cards.first { it.harnessId == "agy" }
        assertTrue(agyCard.displayAccount.isEmpty())
        assertEquals("MacBook Pro", agyCard.unaliasedHostName)
    }
}
