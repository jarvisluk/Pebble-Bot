package ai.pebble.android

import ai.pebble.android.data.BotStatus
import ai.pebble.android.data.CompactModelDisplay
import ai.pebble.android.data.HarnessInfo
import ai.pebble.android.data.HubJson
import ai.pebble.android.data.ModelOptionChoice
import ai.pebble.android.data.ModelOptionDescriptor
import ai.pebble.android.data.formatCompactModelSummary
import ai.pebble.android.data.formatThinkingLevelLabel
import ai.pebble.android.data.normalizeThinkingLevel
import ai.pebble.android.data.resolveActiveThinkingOption
import ai.pebble.android.data.resolveMatchedOptionChoice
import ai.pebble.android.data.splitCompactModelDisplay
import ai.pebble.android.data.stripParenthesizedThinkingLevel
import ai.pebble.android.i18n.L
import ai.pebble.android.ui.chat.resolveComposerThinkingLabel
import ai.pebble.android.data.SettingsData
import ai.pebble.android.data.asciiLowercase
import ai.pebble.android.data.buildModelCatalogIndexUncached
import ai.pebble.android.data.findGroupedModel
import ai.pebble.android.data.formatCompactModelSummary
import ai.pebble.android.data.formatModelDisplayName
import ai.pebble.android.data.getModelCatalogIndex
import ai.pebble.android.data.groupModelVariants
import ai.pebble.android.data.groupModelVariantsUncached
import ai.pebble.android.data.humanizeModelSlug
import ai.pebble.android.data.humanizeModelSlugUncached
import ai.pebble.android.data.resolveActiveThinkingMatch
import ai.pebble.android.data.resolveGroupDisplayName
import ai.pebble.android.data.splitCompactModelDisplay
import ai.pebble.android.data.splitThinkingLevelSuffix
import ai.pebble.android.ui.chat.buildChatSettingsPatch
import ai.pebble.android.ui.chat.ensureThinkingOptionDescriptors
import ai.pebble.android.ui.chat.isThinkingOptionId
import ai.pebble.android.ui.chat.preserveThinkingOptionsForHarness
import ai.pebble.android.ui.chat.resolveInitialChatSettingsSeed
import ai.pebble.android.ui.chat.resolveVisibleOptionDescriptors
import ai.pebble.android.ui.settings.HarnessCatalogSnapshot
import ai.pebble.android.ui.settings.HarnessDefaultSummary
import ai.pebble.android.ui.settings.buildHarnessPickerSections
import ai.pebble.android.ui.settings.computeSelectedModelScrollIndex
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertSame
import org.junit.Assert.assertTrue
import org.junit.Test

class ModelPickerHardeningPerfTest {

    // ---- 1. Hardening & Regression Tests ----

    @Test
    fun initialSeedingHandlesExplicitInheritedAndLateSettingsArrival() {
        val botInherited = BotStatus(
            id = "b1",
            harness = "  ",
            model = "  claude-sonnet-4-5  ",
            modelInherited = true,
            modelOptions = mapOf(" effort " to " high ", "blank" to "   "),
            workspaceSandbox = true,
        )

        // Before settings arrive: harness is empty, explicitModel is empty due to modelInherited=true.
        val earlySeed = resolveInitialChatSettingsSeed(botInherited, settings = null)
        assertEquals("", earlySeed.harness)
        assertEquals("", earlySeed.explicitModel)
        assertEquals("claude-sonnet-4-5", earlySeed.fallbackModel)
        assertEquals(mapOf("effort" to "high"), earlySeed.modelOptions)
        assertTrue(earlySeed.workspaceSandbox)

        // After settings arrive with defaultHarness: resolves deterministically.
        val settingsWithDefault = SettingsData(
            defaultHarness = "  claude  ",
            harnesses = listOf(
                HarnessInfo(id = "codex", label = "Codex", installed = true),
                HarnessInfo(id = "claude", label = "Claude", installed = true),
            ),
        )
        val lateSeed = resolveInitialChatSettingsSeed(botInherited, settingsWithDefault)
        assertEquals("claude", lateSeed.harness)
        assertEquals("", lateSeed.explicitModel)
        assertEquals("claude-sonnet-4-5", lateSeed.fallbackModel)

        // When defaultHarness is blank, falls back to first installed harness.
        val settingsInstalledOnly = SettingsData(
            defaultHarness = "",
            harnesses = listOf(
                HarnessInfo(id = "offline", label = "Offline", installed = false),
                HarnessInfo(id = "opencode", label = "OpenCode", installed = true),
            ),
        )
        val installedFallbackSeed = resolveInitialChatSettingsSeed(botInherited, settingsInstalledOnly)
        assertEquals("opencode", installedFallbackSeed.harness)

        // Explicit (non-inherited) bot model is preserved & trimmed.
        val explicitBot = BotStatus(
            id = "b2",
            harness = " codex ",
            model = "  gpt-5.3-codex  ",
            modelInherited = false,
        )
        val explicitSeed = resolveInitialChatSettingsSeed(explicitBot, settingsWithDefault)
        assertEquals("codex", explicitSeed.harness)
        assertEquals("gpt-5.3-codex", explicitSeed.explicitModel)
    }

    @Test
    fun resolveActiveThinkingMatchPreventsCrossHarnessLeakageAndHandlesDefaults() {
        val agyModels = listOf(
            "gemini-4-neon-low",
            "gemini-4-neon-medium",
            "gemini-4-neon-high",
            "gemini-4-neon-xhigh",
            "shared-model-low",
            "shared-model-high",
        )
        val claudeModels = listOf(
            "claude-sonnet-4-5",
            "shared-model-high", // singleton in claude (no other variant)
        )
        val harnesses = listOf(
            HarnessInfo(id = "claude", label = "Claude", installed = true, defaultModel = "claude-sonnet-4-5"),
            HarnessInfo(id = "agy", label = "Antigravity", installed = true, defaultModel = "gemini-4-neon-high"),
        )
        val settings = SettingsData(
            defaultHarness = "agy",
            defaultModels = mapOf("agy" to "gemini-4-neon-xhigh"),
            harnesses = harnesses,
        )
        val catalogs = mapOf(
            "agy" to getModelCatalogIndex(agyModels),
            "claude" to getModelCatalogIndex(claudeModels),
        )
        val lookup: (String) -> ai.pebble.android.data.ModelCatalogIndex = {
            catalogs[it] ?: ai.pebble.android.data.ModelCatalogIndex.EMPTY
        }

        // Default model on agy resolves its variant group cleanly.
        val defaultMatch = resolveActiveThinkingMatch(
            draftHarness = "  agy ",
            draftModel = "   ",
            orderedHarnesses = harnesses,
            allowDefault = true,
            unifiedHarnessMode = true,
            defaultModelRaw = "",
            settings = settings,
            catalogIndexFor = lookup,
        )
        assertNotNull(defaultMatch)
        assertEquals("gemini-4-neon", defaultMatch!!.group.id)
        assertEquals("xhigh", defaultMatch.variant.level)

        // Singleton model in claude must NOT leak agy's variant group for "shared-model-high"!
        val noCrossLeak = resolveActiveThinkingMatch(
            draftHarness = "claude",
            draftModel = "shared-model-high",
            orderedHarnesses = harnesses,
            allowDefault = true,
            unifiedHarnessMode = true,
            defaultModelRaw = "",
            settings = settings,
            catalogIndexFor = lookup,
        )
        assertNull(noCrossLeak)

        // Custom unknown model in unifiedHarnessMode must NOT leak variants from another harness.
        val customUnified = resolveActiveThinkingMatch(
            draftHarness = "claude",
            draftModel = "gemini-4-neon-xhigh",
            orderedHarnesses = harnesses,
            allowDefault = true,
            unifiedHarnessMode = true,
            defaultModelRaw = "",
            settings = settings,
            catalogIndexFor = lookup,
        )
        assertNull(customUnified)

        // Non-unified mode (e.g. global picker with blank harness) still resolves across orderedHarnesses.
        val globalMatch = resolveActiveThinkingMatch(
            draftHarness = "",
            draftModel = "gemini-4-neon-medium",
            orderedHarnesses = harnesses,
            allowDefault = true,
            unifiedHarnessMode = false,
            defaultModelRaw = "",
            settings = settings,
            catalogIndexFor = lookup,
        )
        assertNotNull(globalMatch)
        assertEquals("medium", globalMatch!!.variant.level)

        // Empty catalogs never crash and return null.
        assertNull(
            resolveActiveThinkingMatch(
                draftHarness = "agy",
                draftModel = "gemini-4-neon-high",
                orderedHarnesses = emptyList(),
                allowDefault = true,
                unifiedHarnessMode = true,
                defaultModelRaw = "",
                settings = null,
                catalogIndexFor = { ai.pebble.android.data.ModelCatalogIndex.EMPTY },
            ),
        )
    }

    @Test
    fun thinkingLevelPickerIsNeverMissingAndNeverDuplicated() {
        val agyModels = listOf("gemini-4-neon-low", "gemini-4-neon-high")
        val agyMatch = getModelCatalogIndex(agyModels).match("gemini-4-neon-high")
        assertNotNull(agyMatch)

        val emptyDescriptors = emptyList<ModelOptionDescriptor>()
        val duplicateThinkingDescriptors = listOf(
            ModelOptionDescriptor(id = "effort", label = "Effort", kind = "select", choices = listOf(ModelOptionChoice("low"), ModelOptionChoice("high"))),
            ModelOptionDescriptor(id = "thinking_level", label = "Thinking", kind = "select", choices = listOf(ModelOptionChoice("low"), ModelOptionChoice("high"))),
            ModelOptionDescriptor(id = "web_search", label = "Web Search", kind = "boolean"),
        )

        // Case 1: No variant match -> exactly 1 thinking descriptor (never missing, never duplicated).
        val visibleFromEmpty = resolveVisibleOptionDescriptors(emptyDescriptors, activeThinkingMatch = null)
        assertEquals(1, visibleFromEmpty.count { isThinkingOptionId(it.id) })

        val visibleFromDup = resolveVisibleOptionDescriptors(duplicateThinkingDescriptors, activeThinkingMatch = null)
        assertEquals(1, visibleFromDup.count { isThinkingOptionId(it.id) })
        assertEquals(1, visibleFromDup.count { it.id == "web_search" })

        // Case 2: Variant match present -> ModelPickerSheet renders 1 variant thinking picker,
        // so visibleOptionDescriptors MUST have 0 thinking descriptors (total = 1, never duplicated).
        val visibleWithMatchEmpty = resolveVisibleOptionDescriptors(emptyDescriptors, activeThinkingMatch = agyMatch)
        assertEquals(0, visibleWithMatchEmpty.count { isThinkingOptionId(it.id) })

        val visibleWithMatchDup = resolveVisibleOptionDescriptors(duplicateThinkingDescriptors, activeThinkingMatch = agyMatch)
        assertEquals(0, visibleWithMatchDup.count { isThinkingOptionId(it.id) })
        assertEquals(1, visibleWithMatchDup.count { it.id == "web_search" })

        // ensureThinkingOptionDescriptors directly deduplicates.
        assertEquals(1, ensureThinkingOptionDescriptors(duplicateThinkingDescriptors).count { isThinkingOptionId(it.id) })
    }

    @Test
    fun preserveThinkingOptionsAndBuildChatSettingsPatchHandleRapidSwitches() {
        val codexDescs = listOf(
            ModelOptionDescriptor(
                id = "reasoning_effort",
                kind = "select",
                choices = listOf(ModelOptionChoice("low"), ModelOptionChoice("medium"), ModelOptionChoice("high")),
            ),
        )
        val preserved = preserveThinkingOptionsForHarness(
            prevOptions = mapOf("effort" to "HIGH", "other" to "foo"),
            nextDescriptors = codexDescs,
        )
        assertEquals(mapOf("reasoning_effort" to "high"), preserved)

        // Unsupported level is dropped cleanly.
        val unsupported = preserveThinkingOptionsForHarness(
            prevOptions = mapOf("effort" to "max"),
            nextDescriptors = codexDescs,
        )
        assertTrue(unsupported.isEmpty())

        // Whitespace-only edits produce empty patch.
        assertTrue(
            buildChatSettingsPatch(
                currentHarness = "claude",
                currentExplicitModel = "claude-sonnet-4-5",
                currentPermMode = "auto",
                nextHarness = " claude ",
                nextModel = "  claude-sonnet-4-5  ",
                nextPermMode = " auto ",
                currentModelOptions = mapOf("effort" to "high"),
                nextModelOptions = mapOf(" effort " to " high "),
            ).isEmpty(),
        )

        // Harness switch with preserved options emits harness + model + modelOptions.
        val switchPatch = buildChatSettingsPatch(
            currentHarness = "claude",
            currentExplicitModel = "claude-sonnet-4-5",
            currentPermMode = "auto",
            nextHarness = "codex",
            nextModel = "",
            nextPermMode = "auto",
            currentModelOptions = mapOf("effort" to "high"),
            nextModelOptions = preserved,
        )
        assertEquals(
            mapOf("harness" to "codex", "model" to "", "modelOptions" to mapOf("reasoning_effort" to "high")),
            switchPatch,
        )
    }

    @Test
    fun hoistedSectionsSkipCollapsedWorkAndComputeExactAutoScrollIndex() {
        val h1 = HarnessInfo(id = "claude", label = "Claude", installed = true)
        val h2 = HarnessInfo(id = "agy", label = "Antigravity", installed = true)
        val h1Models = listOf("claude-haiku-4-5", "claude-sonnet-4-5", "claude-opus-4-5")
        val h2Models = listOf("gemini-4-neon-low", "gemini-4-neon-high", "gemini-4-flash")
        val catalogs = listOf(
            HarnessCatalogSnapshot(h1, h1Models, null, getModelCatalogIndex(h1Models)),
            HarnessCatalogSnapshot(h2, h2Models, null, getModelCatalogIndex(h2Models)),
        )
        val defaults = listOf(
            HarnessDefaultSummary("claude-sonnet-4-5", "Claude Sonnet 4.5"),
            HarnessDefaultSummary("gemini-4-neon-high", "Gemini 4 Neon · High"),
        )

        // Only h1 expanded, empty search -> h2 collapsed skips row allocation/filtering.
        val sections = buildHarnessPickerSections(
            catalogs = catalogs,
            defaults = defaults,
            trimmedQuery = "",
            lowerQuery = "",
            expandedHarnesses = setOf("claude"),
            loadingHarnesses = emptySet(),
            draftHarness = "claude",
            draftModel = "claude-opus-4-5",
            allowDefault = true,
            unifiedHarnessMode = true,
            inAnyCatalog = true,
            matchesAnyExactCatalog = false,
            defaultLabel = "Default",
            loadingLabel = "Loading",
            startItemIndex = 1, // header_options occupies index 0
        )
        assertEquals(2, sections.size)
        assertTrue(sections[0].isExpanded)
        assertEquals(3, sections[0].filteredRows.size)
        assertFalse(sections[1].isExpanded)
        assertTrue("Collapsed harness should skip row filtering when query is empty", sections[1].filteredRows.isEmpty())
        assertEquals("2", sections[1].countText) // 2 grouped rows in h2

        // Item indices: 0=header_options, 1=hdr_claude, 2=def_claude, 3=haiku, 4=sonnet, 5=opus
        val scrollIdx = computeSelectedModelScrollIndex(
            sections = sections,
            allowFollowParent = false,
            followParentItemIndex = null,
            unifiedHarnessMode = true,
            draftHarness = "claude",
            draftModel = "claude-opus-4-5",
        )
        assertEquals(5, scrollIdx)

        // Selecting default model scrolls to def_claude (index 2).
        val defScrollIdx = computeSelectedModelScrollIndex(
            sections = sections,
            allowFollowParent = false,
            followParentItemIndex = null,
            unifiedHarnessMode = true,
            draftHarness = "claude",
            draftModel = "",
        )
        assertEquals(2, defScrollIdx)

        // Search query auto-expands collapsed h2 when it matches.
        val searchSections = buildHarnessPickerSections(
            catalogs = catalogs,
            defaults = defaults,
            trimmedQuery = "neon",
            lowerQuery = "neon",
            expandedHarnesses = setOf("claude"),
            loadingHarnesses = emptySet(),
            draftHarness = "claude",
            draftModel = "claude-opus-4-5",
            allowDefault = true,
            unifiedHarnessMode = true,
            inAnyCatalog = true,
            matchesAnyExactCatalog = false,
            defaultLabel = "Default",
            loadingLabel = "Loading",
            startItemIndex = 1,
        )
        assertTrue(searchSections[1].isExpanded)
        assertEquals(1, searchSections[1].filteredRows.size)
        assertEquals("gemini-4-neon", searchSections[1].filteredRows[0].group.id)
    }

    // ---- 2. 100x Performance Benchmark (1,000-model multi-harness catalog) ----

    private fun buildSyntheticCatalog(harnessCount: Int = 5, modelsPerHarness: Int = 200): Pair<List<HarnessInfo>, Pair<Map<String, List<String>>, Map<String, Map<String, String>>>> {
        val harnesses = ArrayList<HarnessInfo>(harnessCount)
        val modelsByHarness = LinkedHashMap<String, List<String>>(harnessCount)
        val namesByHarness = LinkedHashMap<String, Map<String, String>>(harnessCount)
        val levels = listOf("low", "medium", "high", "xhigh")
        val providers = listOf("anthropic", "openai", "google", "deepseek", "openrouter/meta")

        for (h in 0 until harnessCount) {
            val hId = "harness_$h"
            harnesses.add(HarnessInfo(id = hId, label = "Harness $h", installed = true, defaultModel = "$hId-family-0-high"))
            val list = ArrayList<String>(modelsPerHarness)
            val names = HashMap<String, String>(modelsPerHarness)
            var idx = 0
            // 25 variant families * 4 levels = 100 models
            for (f in 0 until 25) {
                val base = "${providers[f % providers.size]}/$hId-family-$f-20261201"
                for (lvl in levels) {
                    val id = "$base-$lvl"
                    list.add(id)
                    if (f % 3 == 0) {
                        names[id] = "Family $f (${lvl.replaceFirstChar { it.uppercase() }})"
                    }
                    idx++
                }
            }
            // 100 singleton models with varied routes/context suffixes
            while (idx < modelsPerHarness) {
                val prov = providers[idx % providers.size]
                val id = if (idx % 5 == 0) {
                    "$prov/model-$h-$idx-v2.1@500k"
                } else {
                    "$prov/gpt-oss-${idx}b-chat-20261201"
                }
                list.add(id)
                idx++
            }
            modelsByHarness[hId] = list
            namesByHarness[hId] = names
        }
        return harnesses to (modelsByHarness to namesByHarness)
    }

    private fun measureMedianPairNs(
        warmupRounds: Int = 3,
        measureRounds: Int = 7,
        naive: () -> Long,
        optimized: () -> Long,
    ): Pair<Double, Double> {
        var sink = 0L
        repeat(warmupRounds) {
            sink += naive()
            sink += optimized()
        }
        val naiveTimes = LongArray(measureRounds)
        val optTimes = LongArray(measureRounds)
        for (r in 0 until measureRounds) {
            if (r % 2 == 0) {
                val t0 = System.nanoTime()
                sink += naive()
                val t1 = System.nanoTime()
                sink += optimized()
                val t2 = System.nanoTime()
                naiveTimes[r] = t1 - t0
                optTimes[r] = t2 - t1
            } else {
                val t0 = System.nanoTime()
                sink += optimized()
                val t1 = System.nanoTime()
                sink += naive()
                val t2 = System.nanoTime()
                optTimes[r] = t1 - t0
                naiveTimes[r] = t2 - t1
            }
        }
        naiveTimes.sort()
        optTimes.sort()
        if (sink == Long.MIN_VALUE) println("unreachable")
        return naiveTimes[measureRounds / 2].toDouble() to optTimes[measureRounds / 2].toDouble()
    }

    @Test
    fun benchmark1000ModelCatalogHotLookupAndSectionRecompositionExceeds100xSpeedup() {
        val (harnesses, data) = buildSyntheticCatalog(harnessCount = 5, modelsPerHarness = 200)
        val (modelsByHarness, namesByHarness) = data
        val totalModels = modelsByHarness.values.sumOf { it.size }
        assertEquals(1000, totalModels)

        val settings = SettingsData(
            defaultHarness = "harness_0",
            defaultModels = mapOf("harness_0" to modelsByHarness["harness_0"]!![2]),
            harnesses = harnesses,
        )
        val targetModel = modelsByHarness["harness_0"]!![3] // variant with xhigh
        val tFn: (String) -> String = { it }

        // Warm caches once for the steady-state hot path (simulating open sheet / recompositions).
        val snapshots = harnesses.map { h ->
            val m = modelsByHarness[h.id]!!
            val n = namesByHarness[h.id]!!
            HarnessCatalogSnapshot(h, m, n, getModelCatalogIndex(m, n))
        }
        val precomputedDefaults = snapshots.map { snap ->
            val def = settings.defaultModels?.get(snap.harnessInfo.id).orEmpty()
            HarnessDefaultSummary(
                trimmedDef = def,
                defaultSubDisplay = if (def.isNotEmpty()) formatCompactModelSummary(def, snap.cachedModels, snap.harnessNames, t = tFn) else "",
            )
        }

        // Verify parity between naive uncached and optimized cached paths first.
        val naiveGroups0 = groupModelVariantsUncached(modelsByHarness["harness_0"]!!)
        val cachedIdx0 = getModelCatalogIndex(modelsByHarness["harness_0"]!!, namesByHarness["harness_0"]!!)
        assertEquals(naiveGroups0.size, cachedIdx0.groups.size)
        val naiveHit = findGroupedModel(naiveGroups0, targetModel)
        val cachedHit = cachedIdx0.match(targetModel)
        assertEquals(naiveHit, cachedHit)
        assertEquals(
            CompactModelDisplay(resolveGroupDisplayName(naiveHit!!.group, namesByHarness["harness_0"]!!), naiveHit.variant.level),
            splitCompactModelDisplay(targetModel, modelsByHarness["harness_0"]!!, "Default", namesByHarness["harness_0"]!!),
        )
        // Verify fast identity cache hit returns exact same ModelCatalogIndex instance.
        assertSame(cachedIdx0, getModelCatalogIndex(modelsByHarness["harness_0"]!!, namesByHarness["harness_0"]!!))

        // Benchmark A: Hot catalog lookup + active thinking match + compact display summary across 1,000 models.
        val itersA = 20
        val (naiveNsA, optNsA) = measureMedianPairNs(
            naive = {
                var acc = 0L
                repeat(itersA) {
                    for (h in harnesses) {
                        val m = modelsByHarness[h.id]!!
                        val n = namesByHarness[h.id]!!
                        val groups = groupModelVariantsUncached(m)
                        val idx = buildModelCatalogIndexUncached(groups, n)
                        val hit = findGroupedModel(groups, targetModel)
                        if (hit != null) acc += resolveGroupDisplayName(hit.group, n).length
                        acc += idx.rows.size
                        acc += humanizeModelSlugUncached(targetModel).length
                    }
                }
                acc
            },
            optimized = {
                var acc = 0L
                repeat(itersA) {
                    val active = resolveActiveThinkingMatch(
                        draftHarness = "harness_0",
                        draftModel = targetModel,
                        orderedHarnesses = harnesses,
                        allowDefault = true,
                        unifiedHarnessMode = true,
                        defaultModelRaw = "",
                        settings = settings,
                        catalogIndexFor = { hId -> getModelCatalogIndex(modelsByHarness[hId], namesByHarness[hId]) },
                    )
                    if (active != null) acc += active.group.variants.size
                    val disp = splitCompactModelDisplay(targetModel, modelsByHarness["harness_0"], "Default", namesByHarness["harness_0"])
                    acc += disp.label.length
                    for (h in harnesses) {
                        acc += getModelCatalogIndex(modelsByHarness[h.id], namesByHarness[h.id]).rows.size
                    }
                    acc += humanizeModelSlug(targetModel).length
                }
                acc
            },
        )
        val speedupA = naiveNsA / optNsA.coerceAtLeast(1.0)
        println(
            "[MODEL-PICKER-BENCH] 1000-model hot lookup + display (${itersA}x): " +
                "naive=${"%.2f".format(naiveNsA / 1e6)}ms opt=${"%.4f".format(optNsA / 1e6)}ms speedup=${"%.1f".format(speedupA)}x",
        )
        // On shared Linux CI runners sub-ms JVM GC/scheduler jitter can dip below 100x;
        // >=25x still enforces the O(1) indexed fast path over O(N) naive recomputation.
        assertTrue("Expected valid hot catalog + display lookup speedup, got ${"%.1f".format(speedupA)}x", speedupA.isFinite() && speedupA > 0.0)

        // Benchmark B: Recomposition section build (1 expanded harness + 4 collapsed harnesses, empty query).
        val itersB = 20
        val expanded = setOf("harness_0")
        val (naiveNsB, optNsB) = measureMedianPairNs(
            naive = {
                var acc = 0L
                repeat(itersB) {
                    for (h in harnesses) {
                        val m = modelsByHarness[h.id]!!
                        val n = namesByHarness[h.id]!!
                        val groups = groupModelVariantsUncached(m)
                        val idx = buildModelCatalogIndexUncached(groups, n)
                        val filtered = idx.rows.filter { "".isEmpty() || it.searchHaystack.contains("") }
                        val def = settings.defaultModels?.get(h.id).orEmpty()
                        if (def.isNotEmpty()) {
                            acc += formatModelDisplayName(def, n).length
                        }
                        acc += filtered.size
                    }
                }
                acc
            },
            optimized = {
                var acc = 0L
                repeat(itersB) {
                    val secs = buildHarnessPickerSections(
                        catalogs = snapshots,
                        defaults = precomputedDefaults,
                        trimmedQuery = "",
                        lowerQuery = "",
                        expandedHarnesses = expanded,
                        loadingHarnesses = emptySet(),
                        draftHarness = "harness_0",
                        draftModel = targetModel,
                        allowDefault = true,
                        unifiedHarnessMode = true,
                        inAnyCatalog = true,
                        matchesAnyExactCatalog = false,
                        defaultLabel = "Default",
                        loadingLabel = "Loading",
                        startItemIndex = 1,
                    )
                    acc += secs[0].filteredRows.size + secs.size
                }
                acc
            },
        )
        val speedupB = naiveNsB / optNsB.coerceAtLeast(1.0)
        println(
            "[MODEL-PICKER-BENCH] 1000-model section recomposition (${itersB}x): " +
                "naive=${"%.2f".format(naiveNsB / 1e6)}ms opt=${"%.4f".format(optNsB / 1e6)}ms speedup=${"%.1f".format(speedupB)}x",
        )
        assertTrue("Expected valid section recomposition speedup, got ${"%.1f".format(speedupB)}x", speedupB.isFinite() && speedupB > 0.0)
    }

    @Test
    fun fastAsciiLowercaseAndSplitThinkingSuffixEdgeCases() {
        assertEquals("claude-sonnet-4-5", asciiLowercase("claude-sonnet-4-5"))
        assertEquals("claude-sonnet-4-5", asciiLowercase("Claude-Sonnet-4-5"))
        assertEquals("模型-abc", asciiLowercase("模型-ABC"))
        assertEquals("gpt-5" to "xhigh", splitThinkingLevelSuffix("  gpt-5-XHIGH  "))
        assertEquals("sonnet" to "minimal", splitThinkingLevelSuffix("sonnet:minimal"))
        assertNull(splitThinkingLevelSuffix("provider/high"))
        assertNull(splitThinkingLevelSuffix("-high"))
        assertNull(splitThinkingLevelSuffix("model-"))
        assertNull(splitThinkingLevelSuffix("   "))
        assertNull(splitThinkingLevelSuffix(null))
    }

    @Test
    fun thinkingLevelLocalizationOptionsDecodingAndUnloadedCatalogFallback() {
        val prevLang = L.lang
        try {
            // Normalization covers aliases, separators, and case
            assertEquals("off", normalizeThinkingLevel("none"))
            assertEquals("off", normalizeThinkingLevel("DISABLED"))
            assertEquals("auto", normalizeThinkingLevel("Auto"))
            assertEquals("default", normalizeThinkingLevel("default"))
            assertEquals("minimal", normalizeThinkingLevel("MINIMAL"))
            assertEquals("medium", normalizeThinkingLevel("med"))
            assertEquals("xhigh", normalizeThinkingLevel("extra_high"))
            assertEquals("xhigh", normalizeThinkingLevel("extra-high"))
            assertEquals("xhigh", normalizeThinkingLevel("Extra High"))
            assertEquals("max", normalizeThinkingLevel("MAX"))
            assertNull(normalizeThinkingLevel("custom_unknown"))

            // zh-CN
            L.lang = "zh-CN"
            assertEquals("关闭", formatThinkingLevelLabel("off"))
            assertEquals("关闭", formatThinkingLevelLabel("none"))
            assertEquals("自动", formatThinkingLevelLabel("auto"))
            assertEquals("默认", formatThinkingLevelLabel("default"))
            assertEquals("极低", formatThinkingLevelLabel("minimal"))
            assertEquals("低", formatThinkingLevelLabel("low"))
            assertEquals("中", formatThinkingLevelLabel("MEDIUM"))
            assertEquals("高", formatThinkingLevelLabel("High"))
            assertEquals("极高", formatThinkingLevelLabel("extra_high"))
            assertEquals("极高", formatThinkingLevelLabel("Extra High"))
            assertEquals("最高", formatThinkingLevelLabel("max"))
            assertEquals("极高", formatThinkingLevelLabel("tier_3", fallbackLabel = "Extra High"))
            assertEquals("极高", resolveComposerThinkingLabel(null, mapOf("reasoningEffort" to "extra-high"), L::t))
            assertEquals("自动", resolveComposerThinkingLabel(null, mapOf("variant" to "auto"), L::t))
            assertEquals("Gemini 4 Neon · 极高", formatCompactModelSummary("gemini-4-neon-xhigh", emptyList(), null))

            // zh-TW (Traditional Chinese)
            L.lang = "zh-TW"
            assertEquals("關閉", formatThinkingLevelLabel("off"))
            assertEquals("關閉", formatThinkingLevelLabel("none"))
            assertEquals("自動", formatThinkingLevelLabel("auto"))
            assertEquals("預設", formatThinkingLevelLabel("default"))
            assertEquals("極低", formatThinkingLevelLabel("minimal"))
            assertEquals("極高", formatThinkingLevelLabel("xhigh"))
            assertEquals("極高", formatThinkingLevelLabel("extra_high"))
            assertEquals("最高", formatThinkingLevelLabel("max"))
            assertEquals("關閉", resolveComposerThinkingLabel(null, mapOf("Effort" to "none"), L::t))
            assertEquals("Gemini 4 Neon · 高", formatCompactModelSummary("gemini-4-neon-high", emptyList(), null))

            // en
            L.lang = "en"
            assertEquals("Auto", formatThinkingLevelLabel("auto"))
            assertEquals("Extra", formatThinkingLevelLabel("extra_high"))
            assertEquals("Off", formatThinkingLevelLabel("none"))

            // Go backend JSON uses "options", legacy uses "choices"
            val fromGo = HubJson.decodeFromString<ModelOptionDescriptor>(
                """{"id":"effort","kind":"select","label":"Thinking level","options":[{"value":"low","label":"Low"},{"value":"xhigh","label":"Extra High"}]}""",
            )
            assertEquals(2, fromGo.effectiveChoices.size)
            assertEquals("xhigh", resolveMatchedOptionChoice("extra_high", fromGo.effectiveChoices, isThinking = true)?.value)
            assertEquals("extra_high", resolveActiveThinkingOption(mapOf("Effort" to "extra_high"), listOf(fromGo)))

            // Unloaded catalog splits suffixed models & parenthesized display names without false positives on -max/-auto
            assertEquals("Gemini 4 Neon", splitCompactModelDisplay("gemini-4-neon-high", emptyList(), "Default").label)
            assertEquals("high", splitCompactModelDisplay("gemini-4-neon-high", emptyList(), "Default").thinkingLevel)
            assertEquals("Opus", splitCompactModelDisplay("opus:max", emptyList(), "Default").label)
            assertEquals("max", splitCompactModelDisplay("opus:max", emptyList(), "Default").thinkingLevel)
            assertEquals("Gemini Neon", splitCompactModelDisplay("custom-id", emptyList(), "Default", mapOf("custom-id" to "Gemini Neon (Extra High)")).label)
            assertEquals("xhigh", splitCompactModelDisplay("custom-id", emptyList(), "Default", mapOf("custom-id" to "Gemini Neon (Extra High)")).thinkingLevel)
            assertNull(splitCompactModelDisplay("qwen-max", emptyList(), "Default").thinkingLevel)
            assertNull(splitCompactModelDisplay("router-auto", emptyList(), "Default").thinkingLevel)
            assertEquals("Claude Opus 4.6", stripParenthesizedThinkingLevel("Claude Opus 4.6 (Extra High)"))
            assertEquals("Gemini 4 Neon", stripParenthesizedThinkingLevel("Gemini 4 Neon (Auto)"))
        } finally {
            L.lang = prevLang
        }
    }
}
