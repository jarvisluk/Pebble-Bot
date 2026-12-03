package ai.pebble.android.ui.settings

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.CacheProbeJob
import ai.pebble.android.data.CacheWindowProfile
import ai.pebble.android.data.HarnessInfo
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.errText
import ai.pebble.android.data.formatCacheBounds
import ai.pebble.android.data.formatCacheTargetLabel
import ai.pebble.android.data.formatCacheWindowTtl
import ai.pebble.android.ui.theme.CardDivider
import ai.pebble.android.ui.theme.ConfirmItem
import ai.pebble.android.ui.theme.LoadingContent
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.SectionCard
import ai.pebble.android.ui.theme.SectionHeader
import ai.pebble.android.ui.theme.TagPill
import ai.pebble.android.ui.theme.pebbleFieldColors
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun CacheWindowsCard(
    store: PebbleStore,
    harnesses: List<HarnessInfo>,
    installedHarnesses: List<HarnessInfo>,
    defaultHarness: String,
    loadingModelsFor: Set<String>,
    onLoadCandidates: (String, Boolean) -> Unit,
    onError: (String) -> Unit,
    onSaved: (String) -> Unit,
    onConfirm: (ConfirmItem) -> Unit,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()

    val selectableHarnesses = installedHarnesses.ifEmpty { harnesses }
    var probeHarness by remember {
        mutableStateOf(defaultHarness.ifEmpty { selectableHarnesses.firstOrNull()?.id.orEmpty() })
    }
    var probeHarnessTouched by remember { mutableStateOf(false) }
    var probeProvider by remember { mutableStateOf("") }
    var probeModel by remember { mutableStateOf("") }
    var harnessMenuOpen by remember { mutableStateOf(false) }
    var busyKey by remember { mutableStateOf("") }
    var refreshing by remember { mutableStateOf(false) }
    var lastSurfacedErrorKey by remember { mutableStateOf("") }

    LaunchedEffect(defaultHarness, selectableHarnesses) {
        if (!probeHarnessTouched || probeHarness.isEmpty()) {
            val next = defaultHarness.takeIf { it.isNotEmpty() }
                ?: selectableHarnesses.firstOrNull()?.id.orEmpty()
            if (next.isNotEmpty()) probeHarness = next
        }
    }

    LaunchedEffect(store.isConnected) {
        if (store.isConnected) {
            runCatching { store.loadCacheWindows() }
        }
    }

    val hasActiveProbes = store.activeCacheProbes.isNotEmpty()
    LaunchedEffect(store.isConnected, hasActiveProbes) {
        if (!store.isConnected || !hasActiveProbes) return@LaunchedEffect
        while (true) {
            delay(5000)
            runCatching { store.loadCacheWindows() }
        }
    }

    LaunchedEffect(store.lastCacheProbeEvent) {
        val ev = store.lastCacheProbeEvent ?: return@LaunchedEffect
        if (ev.phase == "error" && !ev.error.isNullOrBlank()) {
            val errKey = "${ev.profileKey}:${ev.startedAt}:${ev.error}"
            if (errKey != lastSurfacedErrorKey) {
                lastSurfacedErrorKey = errKey
                onError(ev.error)
            }
        }
    }

    fun startProbe(harness: String, provider: String?, model: String, actionKey: String) {
        val h = harness.trim()
        val m = model.trim()
        if (h.isEmpty() || m.isEmpty()) {
            onError(store.t("cacheProbeModelRequired"))
            return
        }
        onError("")
        onSaved("")
        busyKey = actionKey
        scope.launch {
            try {
                store.startCacheProbe(harness = h, model = m, provider = provider?.trim())
                onSaved(store.t("cacheProbeStarted"))
            } catch (e: Throwable) {
                onError(errText(e, store.t("opFailed")))
            } finally {
                if (busyKey == actionKey) busyKey = ""
            }
        }
    }

    fun stopProbe(profileKey: String) {
        val actionKey = "stop:$profileKey"
        onError("")
        onSaved("")
        busyKey = actionKey
        scope.launch {
            try {
                store.cancelCacheProbe(profileKey)
                runCatching { store.loadCacheWindows() }
                onSaved(store.t("cacheProbeCancelled"))
            } catch (e: Throwable) {
                onError(errText(e, store.t("opFailed")))
            } finally {
                if (busyKey == actionKey) busyKey = ""
            }
        }
    }

    fun deleteProfile(profile: CacheWindowProfile) {
        val target = formatCacheTargetLabel(profile.provider, profile.model)
        onConfirm(
            ConfirmItem(
                title = store.t("cacheProbeResetTitle"),
                message = store.t("cacheProbeResetDesc", mapOf("target" to target)),
                destructive = true,
            ) {
                val actionKey = "del:${profile.profileKey}"
                onError("")
                onSaved("")
                busyKey = actionKey
                scope.launch {
                    try {
                        store.deleteCacheProfile(profile.profileKey)
                        onSaved(store.t("cacheProbeDeleted"))
                    } catch (e: Throwable) {
                        onError(errText(e, store.t("opFailed")))
                    } finally {
                        if (busyKey == actionKey) busyKey = ""
                    }
                }
            },
        )
    }

    val activeByKey = remember(store.activeCacheProbes) {
        store.activeCacheProbes.associateBy { it.profileKey }
    }

    SectionHeader(
        title = store.t("cacheWindowsTitle"),
        trailing = {
            TextButton(
                onClick = {
                    if (!refreshing) {
                        refreshing = true
                        onError("")
                        scope.launch {
                            try {
                                store.loadCacheWindows()
                            } catch (e: Throwable) {
                                onError(errText(e, store.t("opFailed")))
                            } finally {
                                refreshing = false
                            }
                        }
                    }
                },
                enabled = !refreshing && store.isConnected,
                contentPadding = PaddingValues(horizontal = 8.dp, vertical = 2.dp),
            ) {
                LoadingContent(loading = refreshing, color = p.accent) {
                    Text(store.t("refresh"), color = p.accent, fontSize = PebbleFont.secondary)
                }
            }
        },
    )

    SectionCard {
        Column(
            modifier = Modifier.padding(14.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            // Quiet note banner
            Box(
                modifier = Modifier
                    .fillMaxWidth()
                    .clip(PebbleDimens.rowShape)
                    .background(p.s1)
                    .padding(10.dp),
            ) {
                Text(
                    text = store.t("cacheWindowsNote"),
                    color = p.text2,
                    fontSize = PebbleFont.caption,
                )
            }

            // Live active probes
            if (store.activeCacheProbes.isNotEmpty()) {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text(
                        text = store.t("cacheProbeActiveTitle"),
                        color = p.text2,
                        fontSize = PebbleFont.caption,
                        fontWeight = FontWeight.SemiBold,
                    )
                    store.activeCacheProbes.forEach { job ->
                        ActiveProbeRow(
                            store = store,
                            job = job,
                            stopping = busyKey == "stop:${job.profileKey}",
                            onStop = { stopProbe(job.profileKey) },
                        )
                    }
                }
                CardDivider()
            }

            // Known profiles list
            if (store.cacheWindowProfiles.isEmpty()) {
                Text(
                    text = store.t("cacheWindowsEmpty"),
                    color = p.mute,
                    fontSize = PebbleFont.secondary,
                )
            } else {
                Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    store.cacheWindowProfiles.forEachIndexed { idx, prof ->
                        if (idx > 0) CardDivider()
                        val runningJob = activeByKey[prof.profileKey]
                        CacheProfileRow(
                            store = store,
                            profile = prof,
                            runningJob = runningJob,
                            probing = busyKey == "probe:${prof.profileKey}",
                            stopping = busyKey == "stop:${prof.profileKey}",
                            deleting = busyKey == "del:${prof.profileKey}",
                            onProbe = {
                                startProbe(
                                    harness = prof.harness,
                                    provider = prof.provider,
                                    model = prof.model,
                                    actionKey = "probe:${prof.profileKey}",
                                )
                            },
                            onStop = { stopProbe(prof.profileKey) },
                            onReset = { deleteProfile(prof) },
                        )
                    }
                }
            }

            CardDivider()

            // Manual Probe Form
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Text(
                    text = store.t("cacheProbeFormTitle"),
                    color = p.text,
                    fontSize = PebbleFont.body,
                    fontWeight = FontWeight.Medium,
                )

                Box(modifier = Modifier.fillMaxWidth()) {
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .clip(PebbleDimens.rowShape)
                            .clickable(enabled = selectableHarnesses.isNotEmpty()) { harnessMenuOpen = true }
                            .padding(vertical = 8.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Text(
                            text = store.t("cacheProbeHarness"),
                            color = p.text2,
                            fontSize = PebbleFont.body,
                            modifier = Modifier.weight(1f),
                        )
                        Text(
                            text = harnessLabelForSelection(probeHarness, store),
                            color = if (selectableHarnesses.isEmpty()) p.mute else p.text,
                            fontSize = PebbleFont.body,
                            fontWeight = FontWeight.Medium,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                        if (selectableHarnesses.isNotEmpty()) {
                            Icon(
                                painter = painterResource(PebbleIcons.ArrowDropDown),
                                contentDescription = null,
                                tint = p.mute,
                            )
                        }
                    }
                    DropdownMenu(
                        expanded = harnessMenuOpen,
                        onDismissRequest = { harnessMenuOpen = false },
                        containerColor = p.card,
                    ) {
                        selectableHarnesses.forEach { h ->
                            DropdownMenuItem(
                                text = { Text(h.title, color = p.text, fontSize = PebbleFont.body) },
                                onClick = {
                                    harnessMenuOpen = false
                                    if (h.id != probeHarness) {
                                        probeHarness = h.id
                                        probeHarnessTouched = true
                                        if (store.models[h.id].isNullOrEmpty() && store.isConnected) {
                                            onLoadCandidates(h.id, false)
                                        }
                                    }
                                },
                            )
                        }
                    }
                }

                Text(
                    text = store.t("cacheProbeProvider"),
                    color = p.text2,
                    fontSize = PebbleFont.caption,
                )
                OutlinedTextField(
                    value = probeProvider,
                    onValueChange = { probeProvider = it },
                    placeholder = {
                        Text(
                            text = store.t("cacheProbeProviderPh"),
                            fontFamily = MonoFont,
                            fontSize = PebbleFont.secondary,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    },
                    trailingIcon = if (probeProvider.isNotEmpty()) {
                        {
                            IconButton(onClick = { probeProvider = "" }) {
                                Icon(
                                    painter = painterResource(PebbleIcons.Close),
                                    contentDescription = store.t("clear"),
                                    tint = p.mute,
                                    modifier = Modifier.size(16.dp),
                                )
                            }
                        }
                    } else {
                        null
                    },
                    singleLine = true,
                    textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                    shape = PebbleDimens.rowShape,
                    colors = pebbleFieldColors(),
                    modifier = Modifier.fillMaxWidth(),
                )

                Text(
                    text = store.t("cacheProbeModel"),
                    color = p.text2,
                    fontSize = PebbleFont.caption,
                )
                ModelInputWithMenu(
                    value = probeModel,
                    placeholder = store.t("cacheProbeModelPh"),
                    harness = probeHarness,
                    candidates = store.models[probeHarness].orEmpty(),
                    loading = probeHarness in loadingModelsFor,
                    onLoadCandidates = { onLoadCandidates(probeHarness, false) },
                    onRefreshCandidates = { onLoadCandidates(probeHarness, true) },
                    onValueChange = { probeModel = it },
                    store = store,
                    title = store.t("cacheProbeModel"),
                    allowDefault = false,
                )

                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.End,
                ) {
                    val starting = busyKey == "form:probe"
                    Button(
                        onClick = {
                            startProbe(
                                harness = probeHarness,
                                provider = probeProvider,
                                model = probeModel,
                                actionKey = "form:probe",
                            )
                        },
                        enabled = !starting && store.isConnected && probeHarness.isNotBlank() && probeModel.isNotBlank(),
                        colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                    ) {
                        LoadingContent(loading = starting, color = p.onAccent) {
                            Row(verticalAlignment = Alignment.CenterVertically) {
                                Icon(
                                    painter = painterResource(PebbleIcons.PlayArrow),
                                    contentDescription = null,
                                    modifier = Modifier.size(16.dp),
                                )
                                Spacer(Modifier.width(4.dp))
                                Text(store.t("cacheProbeStart"), fontSize = PebbleFont.secondary)
                            }
                        }
                    }
                }
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun ActiveProbeRow(
    store: PebbleStore,
    job: CacheProbeJob,
    stopping: Boolean,
    onStop: () -> Unit,
) {
    val p = LocalPalette.current
    val phaseLabel = localizedProbePhase(store, job.phase)
    val bounds = formatCacheBounds(job.lowerBoundSec, job.upperBoundSec)
    val detailParts = buildList {
        add(phaseLabel)
        if (job.step > 0) add(store.t("cacheProbeStep", mapOf("n" to job.step)))
        if (bounds.isNotEmpty()) add(bounds)
    }.joinToString(" · ")

    Column(
        modifier = Modifier
            .fillMaxWidth()
            .clip(PebbleDimens.rowShape)
            .background(p.s1)
            .padding(10.dp),
        verticalArrangement = Arrangement.spacedBy(6.dp),
    ) {
        FlowRow(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(6.dp),
            verticalArrangement = Arrangement.spacedBy(6.dp),
            itemVerticalAlignment = Alignment.CenterVertically,
        ) {
            CircularProgressIndicator(
                modifier = Modifier.size(14.dp),
                strokeWidth = 2.dp,
                color = p.accent,
            )
            if (job.harness.isNotBlank()) {
                TagPill(text = job.harness, bg = p.card, fg = p.text2)
            }
            Text(
                text = formatCacheTargetLabel(job.provider, job.model),
                color = p.text,
                fontSize = PebbleFont.secondary,
                fontFamily = MonoFont,
                fontWeight = FontWeight.SemiBold,
                maxLines = 2,
                overflow = TextOverflow.Ellipsis,
            )
        }
        Text(
            text = detailParts,
            color = p.text2,
            fontSize = PebbleFont.caption,
        )
        if (!job.message.isNullOrBlank()) {
            Text(
                text = job.message,
                color = p.mute,
                fontSize = PebbleFont.caption,
                maxLines = 2,
                overflow = TextOverflow.Ellipsis,
            )
        }
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.End,
        ) {
            OutlinedButton(
                onClick = onStop,
                enabled = !stopping,
                contentPadding = PaddingValues(horizontal = 12.dp, vertical = 4.dp),
            ) {
                LoadingContent(loading = stopping, color = p.danger) {
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        Icon(
                            painter = painterResource(PebbleIcons.Stop),
                            contentDescription = null,
                            tint = p.danger,
                            modifier = Modifier.size(14.dp),
                        )
                        Spacer(Modifier.width(4.dp))
                        Text(store.t("cacheProbeStop"), color = p.danger, fontSize = PebbleFont.secondary)
                    }
                }
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun CacheProfileRow(
    store: PebbleStore,
    profile: CacheWindowProfile,
    runningJob: CacheProbeJob?,
    probing: Boolean,
    stopping: Boolean,
    deleting: Boolean,
    onProbe: () -> Unit,
    onStop: () -> Unit,
    onReset: () -> Unit,
) {
    val p = LocalPalette.current
    val (statusBg, statusFg) = when (profile.status) {
        "probed" -> p.sage to p.sageInk
        "learning" -> p.s1 to p.text
        "unsupported" -> p.pink to p.pinkInk
        else -> p.s1 to p.mute
    }

    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
        FlowRow(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(6.dp),
            verticalArrangement = Arrangement.spacedBy(6.dp),
            itemVerticalAlignment = Alignment.CenterVertically,
        ) {
            if (profile.harness.isNotBlank()) {
                TagPill(text = profile.harness, bg = p.s1, fg = p.text2)
            }
            TagPill(text = localizedCacheStatus(store, profile.status), bg = statusBg, fg = statusFg)
        }

        Text(
            text = formatCacheTargetLabel(profile.provider, profile.model),
            color = p.text,
            fontSize = PebbleFont.secondary,
            fontFamily = MonoFont,
            fontWeight = FontWeight.SemiBold,
            maxLines = 2,
            overflow = TextOverflow.Ellipsis,
        )

        FlowRow(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(8.dp),
            verticalArrangement = Arrangement.spacedBy(4.dp),
            itemVerticalAlignment = Alignment.CenterVertically,
        ) {
            Text(
                text = formatCacheWindowTtl(profile),
                color = p.text,
                fontSize = PebbleFont.secondary,
                fontFamily = MonoFont,
            )
            Text(
                text = store.t("cacheWindowSamples", mapOf("n" to profile.sampleCount)),
                color = p.mute,
                fontSize = PebbleFont.caption,
            )
        }

        FlowRow(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(8.dp),
            verticalArrangement = Arrangement.spacedBy(6.dp),
            itemVerticalAlignment = Alignment.CenterVertically,
        ) {
            if (runningJob != null) {
                OutlinedButton(
                    onClick = onStop,
                    enabled = !stopping,
                    contentPadding = PaddingValues(horizontal = 12.dp, vertical = 4.dp),
                ) {
                    LoadingContent(loading = stopping, color = p.danger) {
                        Text(store.t("cacheProbeStop"), color = p.danger, fontSize = PebbleFont.secondary)
                    }
                }
            } else {
                OutlinedButton(
                    onClick = onProbe,
                    enabled = !probing && !deleting && store.isConnected,
                    contentPadding = PaddingValues(horizontal = 12.dp, vertical = 4.dp),
                ) {
                    LoadingContent(loading = probing, color = p.accent) {
                        Text(store.t("cacheProbeRowBtn"), color = p.text, fontSize = PebbleFont.secondary)
                    }
                }
                TextButton(
                    onClick = onReset,
                    enabled = !probing && !deleting && store.isConnected,
                    contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
                ) {
                    LoadingContent(loading = deleting, color = p.danger) {
                        Text(store.t("cacheProbeReset"), color = p.danger, fontSize = PebbleFont.secondary)
                    }
                }
            }
        }
    }
}

private fun localizedCacheStatus(store: PebbleStore, status: String): String = when (status) {
    "probed" -> store.t("cacheStatus_probed")
    "learning" -> store.t("cacheStatus_learning")
    "unsupported" -> store.t("cacheStatus_unsupported")
    else -> store.t("cacheStatus_unknown")
}

private fun localizedProbePhase(store: PebbleStore, phase: String): String = when (phase) {
    "smoke" -> store.t("cacheProbePhase_smoke")
    "bracketing" -> store.t("cacheProbePhase_bracketing")
    "binary_search" -> store.t("cacheProbePhase_binary_search")
    "done" -> store.t("cacheProbePhase_done")
    "error" -> store.t("cacheProbePhase_error")
    "cancelled" -> store.t("cacheProbePhase_cancelled")
    else -> phase
}
