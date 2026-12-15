package ai.pebble.android.ui.chat

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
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
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.BotStatus
import ai.pebble.android.data.HarnessInfo
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.errText
import ai.pebble.android.ui.settings.ModelPickerSheet
import ai.pebble.android.ui.settings.installedHarnessList
import ai.pebble.android.ui.theme.BotAccent
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.PebbleSwitch
import kotlinx.coroutines.launch

internal fun buildChatSettingsPatch(
    currentHarness: String,
    currentExplicitModel: String,
    currentPermMode: String,
    nextHarness: String,
    nextModel: String,
    nextPermMode: String,
    currentWorkspaceSandbox: Boolean = false,
    nextWorkspaceSandbox: Boolean = currentWorkspaceSandbox,
): Map<String, Any?> {
    val payload = mutableMapOf<String, Any?>()
    val hCur = currentHarness.trim()
    val hNext = nextHarness.trim()
    val mCur = currentExplicitModel.trim()
    val mNext = nextModel.trim()
    val pCur = currentPermMode.trim()
    val pNext = nextPermMode.trim()
    if (hNext.isNotEmpty() && hNext != hCur) { payload["harness"] = hNext }
    if (mNext != mCur) { payload["model"] = mNext }
    if (pNext.isNotEmpty() && pNext != pCur) { payload["permissionMode"] = pNext }
    if (nextWorkspaceSandbox != currentWorkspaceSandbox) { payload["workspaceSandbox"] = nextWorkspaceSandbox }
    return payload
}

@Composable
internal fun ChatSettingsSheet(
    store: PebbleStore,
    botId: String,
    bot: BotStatus?,
    pal: BotAccent,
    onDismiss: () -> Unit,
    onCustomSave: (suspend (Map<String, Any?>) -> Unit)? = null,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    val initialHarness = remember(botId) {
        bot?.harness.orEmpty().trim().ifEmpty { store.settings?.defaultHarness.orEmpty().trim() }
    }
    val initialExplicitModel = remember(botId) {
        if (bot?.modelInherited == true) "" else bot?.model.orEmpty().trim()
    }
    val initialPermMode = remember(botId) { store.clampPermissionMode(bot?.permissionMode, initialHarness) }
    val initialWorkspaceSandbox = remember(botId) { bot?.workspaceSandbox == true }

    var draftHarness by remember(botId) { mutableStateOf(initialHarness) }
    var draftModel by remember(botId) { mutableStateOf(initialExplicitModel) }
    var draftPermMode by remember(botId) { mutableStateOf(initialPermMode) }
    var draftWorkspaceSandbox by remember(botId) { mutableStateOf(initialWorkspaceSandbox) }
    var saving by remember(botId) { mutableStateOf(false) }
    var err by remember(botId) { mutableStateOf("") }
    var permMenuOpen by remember(botId) { mutableStateOf(false) }

    LaunchedEffect(Unit) {
        if (store.settings == null) runCatching { store.loadSettings() }
    }
    LaunchedEffect(store.settings) {
        if (draftHarness.isEmpty()) {
            val resolved = bot?.harness.orEmpty().trim()
                .ifEmpty { store.settings?.defaultHarness.orEmpty().trim() }
                .ifEmpty { installedHarnessList(store).firstOrNull()?.id.orEmpty() }
            if (resolved.isNotEmpty()) {
                draftHarness = resolved
                draftPermMode = store.clampPermissionMode(draftPermMode, resolved)
            }
        }
    }

    val installed = remember(store.settings?.harnesses) { installedHarnessList(store) }
    val harnesses = remember(installed, store.settings?.harnesses, initialHarness, draftHarness) {
        buildList {
            val seen = mutableSetOf<String>()
            fun addUnique(h: HarnessInfo) { if (h.id.isNotEmpty() && seen.add(h.id)) add(h) }
            val topId = initialHarness.ifEmpty { draftHarness }
            if (topId.isNotEmpty()) {
                val topInfo = installed.firstOrNull { it.id == topId }
                    ?: store.settings?.harnesses?.firstOrNull { it.id == topId }
                    ?: HarnessInfo(id = topId, label = topId)
                addUnique(topInfo)
            }
            installed.forEach(::addUnique)
        }
    }

    val supportedModes = store.supportedPermissionModes(draftHarness)
    val effectiveDraftPerm = store.clampPermissionMode(draftPermMode, draftHarness)
    val showSandboxOption = onCustomSave == null
    val sandboxSupported = store.supportsNativeSandbox(draftHarness)
    val effectiveDraftSandbox = if (sandboxSupported) draftWorkspaceSandbox else false

    val currentBotHarness = bot?.harness.orEmpty().trim()
    val currentBotExplicitModel = if (bot?.modelInherited == true) "" else bot?.model.orEmpty().trim()
    val currentBotPermMode = store.clampPermissionMode(bot?.permissionMode, currentBotHarness.ifEmpty { draftHarness })
    val currentBotWorkspaceSandbox = bot?.workspaceSandbox == true

    val pendingPatch = buildChatSettingsPatch(
        currentHarness = currentBotHarness,
        currentExplicitModel = currentBotExplicitModel,
        currentPermMode = currentBotPermMode,
        nextHarness = draftHarness,
        nextModel = draftModel,
        nextPermMode = effectiveDraftPerm,
        currentWorkspaceSandbox = currentBotWorkspaceSandbox,
        nextWorkspaceSandbox = if (showSandboxOption) effectiveDraftSandbox else currentBotWorkspaceSandbox,
    )
    val hasChanges = pendingPatch.isNotEmpty()

    fun save() {
        if (saving) return
        if (pendingPatch.isEmpty()) { onDismiss(); return }
        err = ""
        saving = true
        scope.launch {
            try {
                if (onCustomSave != null) {
                    onCustomSave(pendingPatch)
                } else {
                    store.updateBot(botId, pendingPatch)
                }
                onDismiss()
            } catch (e: Throwable) {
                err = errText(e, store.t("updateFailed"))
            } finally {
                saving = false
            }
        }
    }

    val optionsSlot: (@Composable () -> Unit)? = if (supportedModes.size > 1 || showSandboxOption) {
        {
            if (supportedModes.size > 1) {
                Row(
                    modifier = Modifier.fillMaxWidth().padding(start = 16.dp, end = 6.dp, top = 4.dp, bottom = 4.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Text(text = store.t("permMode"), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                    Box {
                        TextButton(onClick = { permMenuOpen = true }, contentPadding = PaddingValues(horizontal = 8.dp, vertical = 4.dp)) {
                            Text(
                                text = store.t("permMode_$effectiveDraftPerm"),
                                color = if (effectiveDraftPerm == "plan") p.lilacInk else p.text2,
                                fontSize = PebbleFont.secondary,
                                fontWeight = FontWeight.Medium,
                            )
                            Spacer(Modifier.width(2.dp))
                            Icon(painter = painterResource(PebbleIcons.ExpandMore), contentDescription = store.t("permMode"), tint = p.mute, modifier = Modifier.size(16.dp))
                        }
                        DropdownMenu(expanded = permMenuOpen, onDismissRequest = { permMenuOpen = false }, containerColor = p.card) {
                            supportedModes.forEach { mode ->
                                val active = effectiveDraftPerm == mode
                                DropdownMenuItem(
                                    text = {
                                        Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                            Text(text = store.t("permMode_$mode"), color = p.text, fontSize = PebbleFont.body, fontWeight = if (active) FontWeight.SemiBold else FontWeight.Normal)
                                            Text(text = store.t("permDesc_$mode"), color = p.mute, fontSize = PebbleFont.caption, maxLines = 2, overflow = TextOverflow.Ellipsis)
                                        }
                                    },
                                    trailingIcon = if (active) {
                                        { Icon(painter = painterResource(PebbleIcons.Check), contentDescription = null, tint = pal.accent, modifier = Modifier.size(16.dp)) }
                                    } else { null },
                                    onClick = { draftPermMode = mode; permMenuOpen = false },
                                )
                            }
                        }
                    }
                }
            }
            if (showSandboxOption) {
                if (supportedModes.size > 1) {
                    HorizontalDivider(modifier = Modifier.padding(horizontal = 16.dp), thickness = 0.5.dp, color = p.s2)
                }
                Row(
                    modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 10.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(12.dp),
                ) {
                    Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                        Text(text = store.t("botWorkspaceSandbox"), color = if (sandboxSupported) p.text else p.mute, fontSize = PebbleFont.body)
                        Text(text = store.t(if (sandboxSupported) "botWorkspaceSandboxHint" else "botWorkspaceSandboxUnsupported"), color = p.mute, fontSize = PebbleFont.caption)
                    }
                    PebbleSwitch(checked = effectiveDraftSandbox, enabled = sandboxSupported, onCheckedChange = { draftWorkspaceSandbox = it })
                }
            }
        }
    } else {
        null
    }

    ModelPickerSheet(
        store = store,
        title = store.t("chatSettings"),
        harnesses = harnesses,
        initialHarness = initialHarness,
        currentModel = initialExplicitModel,
        allowDefault = true,
        unifiedHarnessMode = true,
        accentColor = pal.accent,
        loading = saving,
        externalError = err,
        autoDismiss = false,
        hasExternalChanges = hasChanges,
        doneTestTag = "chatSettings.done",
        searchTestTag = "chatSettings.search",
        onDismiss = onDismiss,
        onDraftChange = { nextH, nextM ->
            draftHarness = nextH
            draftModel = nextM
            draftPermMode = store.clampPermissionMode(draftPermMode, nextH)
            if (!store.supportsNativeSandbox(nextH)) draftWorkspaceSandbox = false
        },
        onSelectHarnessModel = { _, _ -> save() },
        headerOptions = optionsSlot,
    )
}
