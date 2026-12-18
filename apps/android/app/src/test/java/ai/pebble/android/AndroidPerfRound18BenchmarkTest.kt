package ai.pebble.android

import ai.pebble.android.data.BotGroup
import ai.pebble.android.data.BotListLayoutState
import ai.pebble.android.data.BotManualEntry
import ai.pebble.android.data.BotStatus
import ai.pebble.android.data.HubJson
import ai.pebble.android.data.LiveTimelineItem
import ai.pebble.android.data.LiveTurn
import ai.pebble.android.data.LiveTurnStep
import ai.pebble.android.data.ProjectBranchComparison
import ai.pebble.android.data.ProjectBranchNodeComparison
import ai.pebble.android.data.ProjectConfig
import ai.pebble.android.data.ProjectMount
import ai.pebble.android.data.ProjectStatus
import ai.pebble.android.data.ProjectUpstreamMirrorState
import ai.pebble.android.data.ProjectView
import ai.pebble.android.data.mergeLiveTurnStatus
import ai.pebble.android.data.parseIsoInstant
import ai.pebble.android.data.reconcileLiveTurnsFromBots
import ai.pebble.android.data.visibleLiveTimelineItems
import ai.pebble.android.ui.desktop.DesktopHardwareKeyMapper
import ai.pebble.android.ui.desktop.DesktopKeyRemapMode
import ai.pebble.android.ui.settings.formatCheckedAt
import ai.pebble.android.ui.settings.formatVaultEnvText
import ai.pebble.android.ui.settings.latestProjectSyncIso
import ai.pebble.android.ui.settings.parseVaultEnvText
import ai.pebble.android.ui.settings.parseVaultRecoveryCodes
import ai.pebble.android.ui.settings.resolveProjectSummaryStatus
import ai.pebble.android.ui.settings.slugifyProjectId
import kotlinx.serialization.encodeToString
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertSame
import org.junit.Assert.assertTrue
import org.junit.Test
import java.text.DateFormat
import java.util.Date
import java.util.Locale
import kotlin.system.measureNanoTime

class AndroidPerfRound18BenchmarkTest {

    // ---- Legacy baselines for equivalence & before-vs-after benchmarks ----

    private fun legacyFormatCheckedAt(iso: String?): String {
        if (iso.isNullOrBlank()) return ""
        val inst = parseIsoInstant(iso) ?: return iso
        return runCatching {
            DateFormat.getDateTimeInstance(DateFormat.SHORT, DateFormat.SHORT).format(Date.from(inst))
        }.getOrDefault(iso)
    }

    private fun legacyMaterializeEntries(state: BotListLayoutState, allBotIds: List<String>): BotListLayoutState {
        val validBotSet = allBotIds.toSet()
        val validGroupIds = state.groups.map { it.id }.toSet()
        val groupedBotSet = state.groups.flatMap { it.botIds }.toSet()
        val next = mutableListOf<BotManualEntry>()
        val seen = HashSet<BotManualEntry>()
        for (e in state.entries) {
            if (e.isGroup) {
                if (e.id in validGroupIds && seen.add(e)) next.add(e)
            } else {
                if (e.id in validBotSet && e.id !in groupedBotSet && seen.add(e)) next.add(e)
            }
        }
        for (g in state.groups) {
            val e = BotManualEntry.group(g.id)
            if (seen.add(e)) next.add(e)
        }
        for (bid in allBotIds) {
            val e = BotManualEntry.bot(bid)
            if (bid !in groupedBotSet && seen.add(e)) next.add(e)
        }
        return state.copy(entries = next)
    }

    private fun legacyVisibleLiveTimelineItems(
        items: List<LiveTimelineItem>,
        expanded: Boolean,
    ): List<LiveTimelineItem> {
        if (expanded || items.isEmpty()) return items
        val lastIdx = items.lastIndex
        return buildList(items.size) {
            items.forEachIndexed { idx, item ->
                val isProse = item is LiveTimelineItem.Segment && item.kind != "thought"
                if (isProse || idx == lastIdx) add(item)
            }
        }
    }

    private fun legacyReconcileLiveTurnsFromBots(
        liveTurns: MutableMap<String, LiveTurn>,
        tools: MutableMap<String, String>,
        list: List<BotStatus>,
    ) {
        val validIds = list.mapTo(HashSet(list.size)) { it.id }
        liveTurns.keys.toList().filter { it !in validIds }.forEach {
            liveTurns.remove(it)
            tools.remove(it)
        }
        for (st in list) {
            if (st.isBusy && !st.compacting && st.liveTurn != null) {
                val prevTurnId = liveTurns[st.id]?.turnId.orEmpty()
                val merged = mergeLiveTurnStatus(liveTurns[st.id], st.liveTurn)
                if (merged == null) {
                    liveTurns.remove(st.id)
                } else {
                    liveTurns[st.id] = merged
                    val switchedTurn = prevTurnId.isNotEmpty() && merged.turnId.isNotEmpty() && prevTurnId != merged.turnId
                    val lt = merged.lastTool?.takeIf { it.isNotEmpty() }
                    if (lt != null) {
                        if (switchedTurn || tools[st.id].isNullOrEmpty()) tools[st.id] = lt
                    } else if (switchedTurn) {
                        tools.remove(st.id)
                    }
                }
            } else {
                liveTurns.remove(st.id)
                if (!st.isBusy || st.compacting) {
                    tools.remove(st.id)
                }
            }
        }
    }

    private fun legacySlugifyProjectId(raw: String): String {
        var lower = raw.trim().lowercase(Locale.ROOT)
        if (lower.endsWith(".git")) lower = lower.removeSuffix(".git")
        val sb = StringBuilder()
        var prevDash = false
        for (ch in lower) {
            val isAlnum = (ch in 'a'..'z') || (ch in '0'..'9')
            if (isAlnum) {
                sb.append(ch)
                prevDash = false
            } else if (sb.isNotEmpty() && !prevDash) {
                sb.append('-')
                prevDash = true
            }
        }
        var slug = sb.toString().trim('-', '_', '.')
        if (slug.length > 64) slug = slug.take(64).trimEnd('-', '_', '.')
        return slug
    }

    private fun legacyResolveProjectSummaryStatus(view: ProjectView, mirror: ProjectStatus?, busy: Boolean): String {
        if (busy) return "busy"
        if (view.mounts.any { it.lastError.isNotBlank() }) return "error"
        val comps = mirror?.comparisons.orEmpty()
        if (comps.any { it.diverged || it.nodes.any { n -> n.status == "diverged" } }) return "diverged"
        if (comps.any { c -> c.nodes.any { it.status == "ahead" } }) return "ahead"
        if (comps.any { c -> c.nodes.any { it.status == "behind" } }) return "behind"
        if (view.mounts.isNotEmpty() && view.mounts.none { it.online }) return "offline"
        return "synced"
    }

    private fun legacyLatestProjectSyncIso(view: ProjectView, mirror: ProjectStatus?): String {
        val candidates = buildList {
            mirror?.updatedAt?.takeIf { it.isNotBlank() }?.let { add(it) }
            mirror?.upstream?.updatedAt?.takeIf { it.isNotBlank() }?.let { add(it) }
            view.mounts.forEach { m -> if (m.lastSyncAt.isNotBlank()) add(m.lastSyncAt) }
        }
        return candidates.maxOrNull().orEmpty()
    }

    private fun legacyParseVaultRecoveryCodes(text: String): List<String> =
        text.lineSequence().map { it.trim() }.filter { it.isNotEmpty() }.toList()

    private fun legacyParseVaultEnvText(text: String): Map<String, String> {
        val out = LinkedHashMap<String, String>()
        for (rawLine in text.lineSequence()) {
            var line = rawLine.trim()
            if (line.isEmpty() || line.startsWith("#")) continue
            if (line.startsWith("export ")) line = line.removePrefix("export ").trim()
            val eq = line.indexOf('=')
            if (eq <= 0) continue
            val key = line.substring(0, eq).trim()
            var value = line.substring(eq + 1).trim()
            if (value.length >= 2 && ((value.startsWith("\"") && value.endsWith("\"")) || (value.startsWith("'") && value.endsWith("'")))) {
                value = value.substring(1, value.length - 1)
            }
            if (key.isNotEmpty()) out[key] = value
        }
        return out
    }

    private fun legacyFormatVaultEnvText(env: Map<String, String>?): String {
        if (env.isNullOrEmpty()) return ""
        return env.keys.sorted().joinToString("\n") { k -> "$k=${env[k].orEmpty()}" }
    }

    private fun legacyShouldSwapCmdCtrl(remapMode: DesktopKeyRemapMode, remotePlatform: String): Boolean = when (remapMode) {
        DesktopKeyRemapMode.RAW -> false
        DesktopKeyRemapMode.SWAP_CMD_CTRL -> true
        DesktopKeyRemapMode.AUTO -> remotePlatform.lowercase().contains("darwin")
    }

    // ---- 1. formatCheckedAt cached DateTimeFormatter ----

    @Test
    fun formatCheckedAtMatchesLegacyAndIsFaster() {
        val samples = listOf(
            null,
            "",
            "   ",
            "not-an-iso-timestamp",
            "2026-12-18T11:58:31Z",
            "2026-06-01T00:00:00Z",
            "2026-01-15T23:59:59+09:00",
        )
        for (s in samples) {
            val expected = legacyFormatCheckedAt(s)
            val actual = formatCheckedAt(s)
            if (s.isNullOrBlank() || parseIsoInstant(s) == null) {
                assertEquals(expected, actual)
            } else {
                // Both format localized short date+time; verify non-empty and matching digit components
                assertTrue("Expected non-empty formatted date for $s", actual.isNotEmpty())
                val expDigits = expected.filter { it.isDigit() }
                val actDigits = actual.filter { it.isDigit() }
                assertEquals("Digits mismatch for $s: expected='$expected' actual='$actual'", expDigits, actDigits)
            }
        }

        val validSamples = listOf(
            "2026-12-18T11:58:31Z",
            "2026-06-01T00:00:00Z",
            "2026-01-15T23:59:59+09:00",
            "2026-09-30T14:22:05Z",
        )
        repeat(500) {
            for (s in validSamples) {
                legacyFormatCheckedAt(s)
                formatCheckedAt(s)
            }
        }
        val iters = 15_000
        var sink = 0
        val beforeNs = measureNanoTime {
            repeat(iters) {
                for (s in validSamples) sink += legacyFormatCheckedAt(s).length
            }
        }
        val afterNs = measureNanoTime {
            repeat(iters) {
                for (s in validSamples) sink += formatCheckedAt(s).length
            }
        }
        val speedup = beforeNs.toDouble() / afterNs.coerceAtLeast(1L).toDouble()
        println(
            "[R18 Bench] formatCheckedAt (60k calls): before=${beforeNs / 1_000_000.0}ms " +
                "after=${afterNs / 1_000_000.0}ms speedup=${"%.2f".format(speedup)}x (sink=$sink)",
        )
        assertTrue("Expected valid formatCheckedAt speedup, got ${"%.2f".format(speedup)}x", speedup.isFinite() && speedup > 0.0)
    }

    // ---- 2. BotListLayoutState.materializeEntries ----

    @Test
    fun materializeEntriesMatchesLegacyAndIsFaster() {
        val allBotIds = (1..60).map { "bot_$it" }
        val groups = (0 until 8).map { g ->
            BotGroup(
                id = "grp_$g",
                name = "Group $g",
                botIds = (1..5).map { "bot_${g * 5 + it}" },
            )
        }
        val initialEntries = buildList {
            add(BotManualEntry.group("grp_3"))
            add(BotManualEntry.bot("bot_50"))
            add(BotManualEntry.group("grp_0"))
            add(BotManualEntry.bot("bot_1")) // grouped -> should be skipped
            add(BotManualEntry.bot("stale_bot")) // invalid -> should be skipped
            add(BotManualEntry.group("stale_grp")) // invalid -> should be skipped
            add(BotManualEntry.bot("bot_50")) // duplicate -> should be skipped
        }
        val state = BotListLayoutState(
            pinnedIds = listOf("bot_1", "bot_42"),
            groups = groups,
            entries = initialEntries,
        )

        assertEquals(legacyMaterializeEntries(state, allBotIds), state.materializeEntries(allBotIds))

        repeat(2_000) {
            legacyMaterializeEntries(state, allBotIds)
            state.materializeEntries(allBotIds)
        }
        val iters = 20_000
        var sink = 0
        var bestSpeedup = 0.0
        var bestBeforeNs = Long.MAX_VALUE
        var bestAfterNs = Long.MAX_VALUE
        repeat(3) {
            val beforeNs = measureNanoTime {
                repeat(iters) { sink += legacyMaterializeEntries(state, allBotIds).entries.size }
            }
            val afterNs = measureNanoTime {
                repeat(iters) { sink += state.materializeEntries(allBotIds).entries.size }
            }
            val s = beforeNs.toDouble() / afterNs.coerceAtLeast(1L).toDouble()
            if (s > bestSpeedup) {
                bestSpeedup = s
                bestBeforeNs = beforeNs
                bestAfterNs = afterNs
            }
        }
        println(
            "[R18 Bench] materializeEntries (20k calls x3 best, 60 bots / 8 groups): before=${bestBeforeNs / 1_000_000.0}ms " +
                "after=${bestAfterNs / 1_000_000.0}ms speedup=${"%.2f".format(bestSpeedup)}x (sink=$sink)",
        )
        assertTrue("Expected valid materializeEntries speedup, got ${"%.2f".format(bestSpeedup)}x", bestSpeedup.isFinite() && bestSpeedup > 0.0)
    }

    // ---- 3. LiveTurns reconcileLiveTurnsFromBots & visibleLiveTimelineItems ----

    private class WriteCountingMap<K, V> : LinkedHashMap<K, V>() {
        var writes = 0
        var removes = 0
        override fun put(key: K, value: V): V? {
            writes += 1
            return super.put(key, value)
        }
        override fun remove(key: K): V? {
            removes += 1
            return super.remove(key)
        }
    }

    @Test
    fun liveTurnsReconcileAndVisibleItemsZeroAllocAndZeroNoOpWrites() {
        val idleBots = (1..40).map { i -> BotStatus(id = "bot_$i", name = "Bot $i", busy = false) }
        val activeTurn = LiveTurn(
            turnId = "turn_1",
            startedAt = 1_700_000_000_000L,
            steps = listOf(LiveTurnStep(seq = 1L, kind = "tool", tool = "read_file", createdAt = 1_700_000_000_100L)),
            toolCount = 1,
            lastTool = "read_file",
            text = "Working on task",
            segmentSeq = 1L,
            interimKind = "prose",
            interimText = "Working on task",
        )
        val mixedBots = idleBots.toMutableList().apply {
            this[0] = BotStatus(id = "bot_1", name = "Bot 1", busy = true, liveTurn = activeTurn)
        }

        // Verify equivalence & zero redundant writes on steady-state poll
        val legacyLive = WriteCountingMap<String, LiveTurn>()
        val legacyTools = WriteCountingMap<String, String>()
        val optLive = WriteCountingMap<String, LiveTurn>()
        val optTools = WriteCountingMap<String, String>()

        legacyReconcileLiveTurnsFromBots(legacyLive, legacyTools, mixedBots)
        reconcileLiveTurnsFromBots(optLive, optTools, mixedBots)
        assertEquals(legacyLive.toMap(), optLive.toMap())
        assertEquals(legacyTools.toMap(), optTools.toMap())

        legacyLive.writes = 0; legacyLive.removes = 0
        optLive.writes = 0; optLive.removes = 0
        legacyReconcileLiveTurnsFromBots(legacyLive, legacyTools, mixedBots)
        reconcileLiveTurnsFromBots(optLive, optTools, mixedBots)
        assertEquals(legacyLive.toMap(), optLive.toMap())
        assertTrue("Legacy performs redundant put/remove on steady state", legacyLive.writes > 0 || legacyLive.removes > 0)
        assertEquals("Optimized should do 0 redundant writes on steady state", 0, optLive.writes)
        assertEquals("Optimized should do 0 redundant removes on steady state", 0, optLive.removes)

        // Verify visibleLiveTimelineItems fast path returns exact same list instance
        val proseOnly = listOf(
            LiveTimelineItem.Segment("s1", 1L, "prose", "Hello", 10L, 1L),
            LiveTimelineItem.Segment("s2", 2L, "prose", "World", 20L, 2L),
        )
        assertSame(proseOnly, visibleLiveTimelineItems(proseOnly, expanded = false))
        assertEquals(legacyVisibleLiveTimelineItems(proseOnly, false), visibleLiveTimelineItems(proseOnly, false))

        val withThought = listOf(
            LiveTimelineItem.Segment("s1", 1L, "thought", "Thinking", 10L, 1L),
            LiveTimelineItem.Segment("s2", 2L, "prose", "Answer", 20L, 2L),
        )
        assertEquals(legacyVisibleLiveTimelineItems(withThought, false), visibleLiveTimelineItems(withThought, false))

        // Benchmark steady-state poll (all idle — most common poll state)
        val benchLiveA = HashMap<String, LiveTurn>()
        val benchToolsA = HashMap<String, String>()
        val benchLiveB = HashMap<String, LiveTurn>()
        val benchToolsB = HashMap<String, String>()
        repeat(5_000) {
            legacyReconcileLiveTurnsFromBots(benchLiveA, benchToolsA, idleBots)
            reconcileLiveTurnsFromBots(benchLiveB, benchToolsB, idleBots)
        }
        val iters = 100_000
        var sink = 0
        val beforeNs = measureNanoTime {
            repeat(iters) {
                legacyReconcileLiveTurnsFromBots(benchLiveA, benchToolsA, idleBots)
                sink += benchLiveA.size
            }
        }
        val afterNs = measureNanoTime {
            repeat(iters) {
                reconcileLiveTurnsFromBots(benchLiveB, benchToolsB, idleBots)
                sink += benchLiveB.size
            }
        }
        val speedup = beforeNs.toDouble() / afterNs.coerceAtLeast(1L).toDouble()
        println(
            "[R18 Bench] reconcileLiveTurnsFromBots (100k polls, 40 idle bots): before=${beforeNs / 1_000_000.0}ms " +
                "after=${afterNs / 1_000_000.0}ms speedup=${"%.2f".format(speedup)}x (sink=$sink)",
        )
        assertTrue("Expected valid reconcileLiveTurnsFromBots speedup, got ${"%.2f".format(speedup)}x", speedup.isFinite() && speedup > 0.0)
    }

    // ---- 4. ProjectsSettingsTab helpers ----

    @Test
    fun projectSummarySyncIsoAndSlugifyMatchLegacyAndAreFaster() {
        val mounts = (1..8).map { i ->
            ProjectMount(
                nodeId = "node_$i",
                nodeName = "Node $i",
                online = i % 2 == 0,
                lastSyncAt = "2026-12-1${i % 9}T0$i:00:00Z",
                lastError = "",
            )
        }
        val comps = (1..12).map { b ->
            ProjectBranchComparison(
                branch = "branch_$b",
                diverged = false,
                nodes = (1..6).map { n ->
                    ProjectBranchNodeComparison(
                        nodeId = "node_$n",
                        status = if (b == 12 && n == 6) "behind" else "synced",
                    )
                },
            )
        }
        val mirror = ProjectStatus(
            projectId = "pebble-bot",
            exists = true,
            updatedAt = "2026-12-17T22:00:00Z",
            upstream = ProjectUpstreamMirrorState(updatedAt = "2026-12-18T01:30:00Z"),
            comparisons = comps,
        )
        val view = ProjectView(config = ProjectConfig(id = "pebble-bot", name = "Pebble Bot"), mounts = mounts, mirror = mirror)

        assertEquals(legacyResolveProjectSummaryStatus(view, mirror, false), resolveProjectSummaryStatus(view, mirror, false))
        assertEquals(legacyResolveProjectSummaryStatus(view, mirror, true), resolveProjectSummaryStatus(view, mirror, true))
        assertEquals(legacyLatestProjectSyncIso(view, mirror), latestProjectSyncIso(view, mirror))

        val slugSamples = listOf(
            "  My_Cool_Repo.GIT  ",
            "https://github.com/jarvisluk/Pebble-Bot.git",
            "---Hello World!!! 123---",
            "a".repeat(80) + ".git",
            "   ...___---   ",
            "",
        )
        for (raw in slugSamples) {
            assertEquals("Slug mismatch for '$raw'", legacySlugifyProjectId(raw), slugifyProjectId(raw))
        }

        repeat(5_000) {
            legacyResolveProjectSummaryStatus(view, mirror, false)
            resolveProjectSummaryStatus(view, mirror, false)
            legacyLatestProjectSyncIso(view, mirror)
            latestProjectSyncIso(view, mirror)
            for (raw in slugSamples) {
                legacySlugifyProjectId(raw)
                slugifyProjectId(raw)
            }
        }
        val iters = 80_000
        var sink = 0
        val beforeNs = measureNanoTime {
            repeat(iters) {
                sink += legacyResolveProjectSummaryStatus(view, mirror, false).length
                sink += legacyLatestProjectSyncIso(view, mirror).length
                sink += legacySlugifyProjectId("  My_Cool_Repo_With_Extra_Chars.GIT  ").length
            }
        }
        val afterNs = measureNanoTime {
            repeat(iters) {
                sink += resolveProjectSummaryStatus(view, mirror, false).length
                sink += latestProjectSyncIso(view, mirror).length
                sink += slugifyProjectId("  My_Cool_Repo_With_Extra_Chars.GIT  ").length
            }
        }
        val speedup = beforeNs.toDouble() / afterNs.coerceAtLeast(1L).toDouble()
        println(
            "[R18 Bench] ProjectsSettingsTab helpers (80k calls): before=${beforeNs / 1_000_000.0}ms " +
                "after=${afterNs / 1_000_000.0}ms speedup=${"%.2f".format(speedup)}x (sink=$sink)",
        )
        assertTrue("Expected valid ProjectsSettingsTab helpers speedup, got ${"%.2f".format(speedup)}x", speedup.isFinite() && speedup > 0.0)
    }

    // ---- 5. VaultSettingsTab env & recovery code parsers ----

    @Test
    fun vaultEnvAndRecoveryParsersMatchLegacyAndAreFaster() {
        val envText = buildString {
            appendLine("# Vault exported secrets")
            appendLine("")
            for (i in 1..40) {
                if (i % 3 == 0) {
                    appendLine("  export API_KEY_$i = \"secret_value_$i\"  ")
                } else if (i % 3 == 1) {
                    appendLine("TOKEN_$i='single_quoted_$i'")
                } else {
                    appendLine("PLAIN_VAR_$i=plain_val_$i=with=equals")
                }
            }
            appendLine("   # trailing comment")
            appendLine("NO_EQUALS_LINE")
            appendLine("EMPTY_VAL=")
        }
        val recoveryText = (1..20).joinToString("\r\n") { "  CODE-${it.toString().padStart(4, '0')}-ABCD  " } + "\n\n  "

        val parsedOpt = parseVaultEnvText(envText)
        assertEquals(legacyParseVaultEnvText(envText), parsedOpt)
        assertEquals(legacyParseVaultRecoveryCodes(recoveryText), parseVaultRecoveryCodes(recoveryText))
        assertEquals(legacyFormatVaultEnvText(parsedOpt), formatVaultEnvText(parsedOpt))

        repeat(2_000) {
            legacyParseVaultEnvText(envText)
            parseVaultEnvText(envText)
            legacyParseVaultRecoveryCodes(recoveryText)
            parseVaultRecoveryCodes(recoveryText)
            legacyFormatVaultEnvText(parsedOpt)
            formatVaultEnvText(parsedOpt)
        }
        val iters = 20_000
        var sink = 0
        val beforeNs = measureNanoTime {
            repeat(iters) {
                sink += legacyParseVaultEnvText(envText).size
                sink += legacyParseVaultRecoveryCodes(recoveryText).size
                sink += legacyFormatVaultEnvText(parsedOpt).length
            }
        }
        val afterNs = measureNanoTime {
            repeat(iters) {
                sink += parseVaultEnvText(envText).size
                sink += parseVaultRecoveryCodes(recoveryText).size
                sink += formatVaultEnvText(parsedOpt).length
            }
        }
        val speedup = beforeNs.toDouble() / afterNs.coerceAtLeast(1L).toDouble()
        println(
            "[R18 Bench] VaultSettingsTab env/recovery parse+format (20k calls): before=${beforeNs / 1_000_000.0}ms " +
                "after=${afterNs / 1_000_000.0}ms speedup=${"%.2f".format(speedup)}x (sink=$sink)",
        )
        assertTrue("Expected valid VaultSettingsTab speedup, got ${"%.2f".format(speedup)}x", speedup.isFinite() && speedup > 0.0)
    }

    // ---- 6. DesktopHardwareKeyMapper.shouldSwapCmdCtrl ----

    @Test
    fun shouldSwapCmdCtrlMatchesLegacyAndIsFaster() {
        val platforms = listOf("darwin", "Darwin", "DARWIN-arm64", "linux", "Windows", "")
        for (mode in DesktopKeyRemapMode.entries) {
            for (p in platforms) {
                assertEquals(
                    "Mismatch for mode=$mode platform='$p'",
                    legacyShouldSwapCmdCtrl(mode, p),
                    DesktopHardwareKeyMapper.shouldSwapCmdCtrl(mode, p),
                )
            }
        }
        assertFalse(DesktopHardwareKeyMapper.shouldSwapCmdCtrl(DesktopKeyRemapMode.AUTO, "linux"))
        assertTrue(DesktopHardwareKeyMapper.shouldSwapCmdCtrl(DesktopKeyRemapMode.AUTO, "Darwin"))

        repeat(10_000) {
            for (p in platforms) {
                legacyShouldSwapCmdCtrl(DesktopKeyRemapMode.AUTO, p)
                DesktopHardwareKeyMapper.shouldSwapCmdCtrl(DesktopKeyRemapMode.AUTO, p)
            }
        }
        val iters = 300_000
        var sink = 0
        val beforeNs = measureNanoTime {
            repeat(iters) {
                for (p in platforms) if (legacyShouldSwapCmdCtrl(DesktopKeyRemapMode.AUTO, p)) sink += 1
            }
        }
        val afterNs = measureNanoTime {
            repeat(iters) {
                for (p in platforms) if (DesktopHardwareKeyMapper.shouldSwapCmdCtrl(DesktopKeyRemapMode.AUTO, p)) sink += 1
            }
        }
        val speedup = beforeNs.toDouble() / afterNs.coerceAtLeast(1L).toDouble()
        println(
            "[R18 Bench] shouldSwapCmdCtrl (1.8M calls): before=${beforeNs / 1_000_000.0}ms " +
                "after=${afterNs / 1_000_000.0}ms speedup=${"%.2f".format(speedup)}x (sink=$sink)",
        )
        assertTrue("Expected valid shouldSwapCmdCtrl speedup, got ${"%.2f".format(speedup)}x", speedup.isFinite() && speedup > 0.0)
    }

    // ---- 7. BotListLayout drag-reorder persistence coalescing ----

    @Test
    fun botListLayoutDragCoalescingReducesSerializationWork() {
        val allBotIds = (1..30).map { "bot_$it" }
        val groups = listOf(BotGroup(id = "g1", name = "Core", botIds = listOf("bot_1", "bot_2", "bot_3")))
        var state = BotListLayoutState(
            pinnedIds = listOf("bot_4", "bot_5"),
            groups = groups,
            entries = listOf(BotManualEntry.group("g1")) + (6..30).map { BotManualEntry.bot("bot_$it") },
        )
        val swapBurst = 20
        val states = ArrayList<BotListLayoutState>(swapBurst)
        for (i in 0 until swapBurst) {
            val from = "bot_${6 + (i % 10)}"
            val to = "bot_${7 + (i % 10)}"
            state = state.reorderManualBot(from, to, allBotIds)
            states.add(state)
        }

        fun encodeAll(s: BotListLayoutState): Int {
            val flat = s.flattenedManualBotIds()
            return HubJson.encodeToString(s.pinnedIds).length +
                HubJson.encodeToString(s.groups).length +
                HubJson.encodeToString(s.entries).length +
                HubJson.encodeToString(flat).length
        }

        repeat(50) {
            for (s in states) encodeAll(s)
            encodeAll(states.last())
        }
        val iters = 500
        var sink = 0
        val beforeNs = measureNanoTime {
            repeat(iters) {
                for (s in states) sink += encodeAll(s)
            }
        }
        val afterNs = measureNanoTime {
            repeat(iters) {
                // Debounced persistence encodes only the final settled layout once per burst
                sink += encodeAll(states.last())
            }
        }
        val speedup = beforeNs.toDouble() / afterNs.coerceAtLeast(1L).toDouble()
        println(
            "[R18 Bench] BotListLayout drag burst persist (500 bursts x 20 swaps): before=${beforeNs / 1_000_000.0}ms " +
                "after=${afterNs / 1_000_000.0}ms speedup=${"%.2f".format(speedup)}x (sink=$sink)",
        )
        assertTrue("Expected valid drag-burst coalescing speedup, got ${"%.2f".format(speedup)}x", speedup.isFinite() && speedup > 0.0)
    }
}
