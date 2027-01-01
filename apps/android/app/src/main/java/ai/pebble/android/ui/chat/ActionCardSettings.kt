package ai.pebble.android.ui.chat

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.defaultMinSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.FilterChip
import androidx.compose.material3.FilterChipDefaults
import androidx.compose.material3.Icon
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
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
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.ChatCard
import ai.pebble.android.data.ChatCardChoice
import ai.pebble.android.data.ChatCardSetting
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.asBoolValue
import ai.pebble.android.data.asDisplayString
import ai.pebble.android.data.asStringList
import ai.pebble.android.ui.settings.GlobalModelInputWithMenu
import ai.pebble.android.ui.settings.ModelInputWithMenu
import ai.pebble.android.ui.settings.harnessDisplayLabel
import ai.pebble.android.ui.settings.harnessLabelForSelection
import ai.pebble.android.ui.settings.installedHarnessList
import ai.pebble.android.ui.settings.orderedGlobalHarnesses
import ai.pebble.android.ui.settings.settingsHarnessList
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.PebbleSwitch
import ai.pebble.android.ui.theme.pebbleFieldColors
import kotlinx.coroutines.launch
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.intOrNull

private val FieldShape = RoundedCornerShape(10.dp)

private val NodePermissionOptions = listOf(
    "agent" to "permAgent",
    "exec" to "permExec",
    "files" to "permFiles",
    "desktop" to "permDesktop",
)

fun resolveCardScopeLabel(card: ChatCard, store: PebbleStore): String? {
    val scope = card.scope?.trim()?.lowercase().orEmpty()
    val hostName = (card.targetHostName ?: card.targetHostId)?.trim().orEmpty()
    return when {
        scope == "host" && hostName.isNotEmpty() -> store.t("cardScopeHost", mapOf("name" to hostName))
        scope == "global" -> store.t("cardScopeGlobal")
        scope == "bot" -> {
            val botTarget = card.settings.orEmpty()
                .mapNotNull { (it.targetName ?: it.target)?.trim()?.takeIf { s -> s.isNotEmpty() } }
                .firstOrNull()
            botTarget?.let { store.t("cardScopeBot", mapOf("name" to it)) }
        }
        scope == "mixed" -> store.t("cardScopeMixed")
        hostName.isNotEmpty() -> store.t("cardScopeHost", mapOf("name" to hostName))
        else -> null
    }
}

fun buildInitialCardSettingValues(items: List<ChatCardSetting>): Map<String, Any?> {
    val out = LinkedHashMap<String, Any?>(items.size)
    for (item in items) {
        val control = item.control ?: "text"
        val raw = item.value
        out[item.slotKey] = when (control) {
            "bool" -> raw?.asBoolValue() ?: false
            "int" -> (raw as? JsonPrimitive)?.intOrNull ?: raw?.asDisplayString()?.toIntOrNull() ?: ""
            "harnesses", "projects", "permissions" -> raw?.asStringList().orEmpty()
            else -> raw?.asDisplayString().orEmpty()
        }
    }
    return out
}

private fun formatCardSettingAnyValue(
    item: ChatCardSetting,
    raw: Any?,
    store: PebbleStore,
    emptyFallbackKey: String = "cardSettingFollowDefault",
): String {
    val ctrl = item.control ?: "text"
    if (ctrl == "bool") {
        val b = when (raw) {
            is Boolean -> raw
            is JsonElement -> raw.asBoolValue() == true
            else -> raw?.toString()?.equals("true", ignoreCase = true) == true
        }
        return if (b) store.t("cardBoolOn") else store.t("cardBoolOff")
    }
    if (ctrl == "enum") {
        val s = when (raw) {
            is JsonElement -> raw.asDisplayString()?.trim().orEmpty()
            else -> raw?.toString()?.trim().orEmpty()
        }
        val ch = item.choices.orEmpty().firstOrNull { it.value == s }
        if (ch != null) {
            val lk = ch.labelKey?.trim().orEmpty()
            if (lk.isNotEmpty()) {
                val loc = store.t(lk)
                if (loc.isNotEmpty() && loc != lk) return loc
            }
            if (!ch.label.isNullOrBlank()) return ch.label.trim()
        }
        return s.ifEmpty { store.t(emptyFallbackKey) }
    }
    if (ctrl == "harness") {
        val s = when (raw) {
            is JsonElement -> raw.asDisplayString()?.trim().orEmpty()
            else -> raw?.toString()?.trim().orEmpty()
        }
        if (s.isEmpty()) {
            return if (item.key == "desktop.harness") store.t("deskWorkerFollowBot") else store.t(emptyFallbackKey)
        }
        return harnessDisplayLabel(s, store)
    }
    if (ctrl == "int") {
        val s = when (raw) {
            is JsonElement -> raw.asDisplayString()?.trim().orEmpty()
            else -> raw?.toString()?.trim().orEmpty()
        }
        if (s.isEmpty()) return store.t(emptyFallbackKey)
        val unit = item.unit?.trim().orEmpty()
        return if (unit.isNotEmpty()) "$s$unit" else s
    }
    val list = when (raw) {
        is JsonElement -> raw.asStringList()
        is List<*> -> raw.mapNotNull { it?.toString()?.trim()?.takeIf { s -> s.isNotEmpty() } }
        else -> null
    }
    if (list != null) {
        val clean = list.map { it.trim() }.filter { it.isNotEmpty() }
        if (clean.isEmpty()) return store.t("botProjectTargetNone")
        if (ctrl == "permissions") {
            return clean.joinToString(", ") { id ->
                val spec = NodePermissionOptions.firstOrNull { it.first == id }
                if (spec != null) store.t(spec.second) else id
            }
        }
        return clean.joinToString(", ")
    }
    val s = when (raw) {
        is JsonElement -> raw.asDisplayString()?.trim().orEmpty()
        else -> raw?.toString()?.trim().orEmpty()
    }
    if (s.isEmpty()) return store.t(emptyFallbackKey)
    val first = s.lineSequence().firstOrNull()?.trim().orEmpty()
    return if (first.length > 40) first.take(40) + "…" else first
}

fun formatAppliedCardSettingsSummary(items: List<ChatCardSetting>, store: PebbleStore, scopeLabel: String? = null): String {
    if (items.isEmpty()) return ""
    fun labelFor(item: ChatCardSetting): String {
        val explicit = item.label?.trim().orEmpty()
        if (explicit.isNotEmpty()) return explicit
        val key = item.labelKey?.trim().orEmpty()
        if (key.isNotEmpty()) {
            val loc = store.t(key)
            if (loc.isNotEmpty() && loc != key) return loc
        }
        return item.key
    }
    val prefix = scopeLabel?.trim()?.takeIf { it.isNotEmpty() }?.let { "[$it] " }.orEmpty()
    if (items.size == 2) {
        val k0 = items[0].key
        val k1 = items[1].key
        if ((k0 == "desktop.harness" && k1 == "desktop.model") || (k0 == "defaults.harness" && k1 == "defaults.model") || (k0 == "bot.harness" && k1 == "bot.model")) {
            val h = (items[0].applied ?: items[0].value)?.asDisplayString()?.trim().orEmpty()
            val m = (items[1].applied ?: items[1].value)?.asDisplayString()?.trim().orEmpty()
            if (h.isNotEmpty() && m.isNotEmpty()) return "$prefix${harnessDisplayLabel(h, store)} / $m"
            if (m.isNotEmpty()) return "$prefix$m"
            if (h.isNotEmpty()) return "$prefix${harnessDisplayLabel(h, store)}"
        }
    }
    return prefix + items.joinToString(" · ") { "${labelFor(it)}: ${formatCardSettingAnyValue(it, it.applied ?: it.value, store)}" }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun ActionCardSettingsSection(
    store: PebbleStore,
    items: List<ChatCardSetting>,
    values: Map<String, Any?>,
    disabled: Boolean,
    inSidebar: Boolean,
    accentColor: Color,
    onAccentColor: Color,
    onChange: (String, Any?) -> Unit,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    val fieldBg = p.s1
    var loadingModelsFor by remember { mutableStateOf<Set<String>>(emptySet()) }
    val allHarnesses = remember(store.settings?.harnesses) { settingsHarnessList(store) }
    val installed = remember(store.settings?.harnesses) { installedHarnessList(store).ifEmpty { allHarnesses } }
    val defHarness = store.settings?.defaultHarness?.takeIf { it.isNotBlank() } ?: installed.firstOrNull()?.id.orEmpty()
    val orderedGlobal = remember(installed, defHarness, store.models, store.modelsGeneration) { orderedGlobalHarnesses(installed, defHarness, store.models) }
    val needsDesktopTargets = remember(items) { items.any { it.control == "desktop_target" } }
    val needsProjects = remember(items) { items.any { it.control == "project_target" || it.control == "projects" } }

    fun loadModelsFor(h: String, force: Boolean = false) {
        val key = h.trim()
        if (key.isEmpty()) return
        if (!force && !store.models[key].isNullOrEmpty()) return
        scope.launch {
            loadingModelsFor = loadingModelsFor + key
            try {
                runCatching { store.loadModels(key, force) }
            } finally {
                loadingModelsFor = loadingModelsFor - key
            }
        }
    }

    LaunchedEffect(items, store.isConnected) {
        if (!store.isConnected) return@LaunchedEffect
        if (store.settings == null) runCatching { store.loadSettings() }
        if (needsDesktopTargets && store.desktopTargets.isEmpty()) runCatching { store.refreshDesktopTargets() }
        if (needsProjects && store.projects.isEmpty()) runCatching { store.refreshProjects() }
    }

    val compactHarnessOptions = remember(allHarnesses) {
        val hasFlag = allHarnesses.any { it.supportsCompact != null }
        val seen = mutableSetOf<String>()
        buildList {
            for (h in allHarnesses) {
                val id = h.id.trim().lowercase()
                if (id.isEmpty()) continue
                if (hasFlag && h.supportsCompact != true) continue
                if (seen.add(id)) add(id to h.title)
            }
        }
    }

    fun labelFor(item: ChatCardSetting): String {
        val explicit = item.label?.trim().orEmpty()
        if (explicit.isNotEmpty()) return explicit
        val key = item.labelKey?.trim().orEmpty()
        if (key.isNotEmpty()) {
            val localized = store.t(key)
            if (localized.isNotEmpty() && localized != key) return localized
        }
        return item.key
    }

    fun choiceLabel(ch: ChatCardChoice): String {
        val key = ch.labelKey?.trim().orEmpty()
        if (key.isNotEmpty()) {
            val localized = store.t(key)
            if (localized.isNotEmpty() && localized != key) return localized
        }
        return ch.label?.trim().takeIf { !it.isNullOrEmpty() } ?: ch.value
    }

    fun diffTextFor(item: ChatCardSetting, nextVal: Any?): String? {
        if (item.hasCurrent != true) return null
        val before = formatCardSettingAnyValue(item, item.currentValue, store, "cardSettingNotSet")
        val after = formatCardSettingAnyValue(item, nextVal, store, "cardSettingNotSet")
        return if (before == after) {
            store.t("cardSettingCurrentPrefix", mapOf("value" to before))
        } else {
            store.t("cardSettingDiff", mapOf("before" to before, "after" to after))
        }
    }

    fun effectiveHarnessFor(item: ChatCardSetting): String {
        val hKey = item.harnessKey?.trim().orEmpty()
        if (hKey.isNotEmpty()) {
            val target = item.target?.trim().orEmpty()
            val sibSlot = if (target.isEmpty()) hKey else "$target::$hKey"
            val sib = values[sibSlot] ?: values[hKey]
            if (sib is String) return sib.trim()
        }
        return item.harness?.trim().orEmpty()
    }

    fun handleHarnessChanged(item: ChatCardSetting, slot: String, next: String) {
        onChange(slot, next)
        val effHarness = next.trim().ifEmpty { store.settings?.defaultHarness.orEmpty().trim() }
        if (effHarness.isNotEmpty()) loadModelsFor(effHarness)
        val target = item.target?.trim().orEmpty()
        items.forEach { it ->
            if (it.control == "model" && it.harnessKey == item.key && it.target?.trim().orEmpty() == target) {
                val mSlot = it.slotKey
                if (!values[mSlot]?.toString().isNullOrEmpty()) onChange(mSlot, "")
            }
        }
        if (item.key == "bot.harness") {
            val permItem = items.firstOrNull { it.key == "bot.permissionMode" && it.target?.trim().orEmpty() == target }
            if (permItem != null) {
                val permSlot = permItem.slotKey
                val curMode = values[permSlot]?.toString().orEmpty()
                val allowsFollowGlobal = permItem.allowEmpty == true || permItem.choices.orEmpty().any { it.value.isEmpty() }
                val clamped = if (allowsFollowGlobal) store.clampBotPermissionModeSelection(curMode, effHarness) else store.clampPermissionMode(curMode, effHarness)
                if (clamped != curMode) onChange(permSlot, clamped)
            }
            val sbItem = items.firstOrNull { it.key == "bot.workspaceSandbox" && it.target?.trim().orEmpty() == target }
            if (sbItem != null && !store.supportsNativeSandbox(effHarness)) {
                val sbSlot = sbItem.slotKey
                if (values[sbSlot] == true) onChange(sbSlot, false)
            }
        }
    }

    Column(modifier = Modifier.fillMaxWidth().padding(top = 2.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
        items.forEach { item ->
            val slot = item.slotKey
            val curVal = values[slot]
            val control = item.control ?: "text"
            val label = labelFor(item)
            val diff = diffTextFor(item, curVal)

            when (control) {
                "bool" -> {
                    val isSandbox = item.key == "bot.workspaceSandbox"
                    val linkedH = if (isSandbox) effectiveHarnessFor(item) else ""
                    val sandboxAllowed = !isSandbox || linkedH.isEmpty() || store.supportsNativeSandbox(linkedH)
                    val checked = sandboxAllowed && (curVal as? Boolean ?: false)
                    Row(
                        modifier = Modifier.fillMaxWidth().defaultMinSize(minHeight = 48.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            Text(text = label, color = if (sandboxAllowed) p.text else p.mute, fontSize = PebbleFont.secondary, fontWeight = FontWeight.Medium)
                            if (diff != null) {
                                Text(text = diff, color = p.mute, fontSize = PebbleFont.caption, fontFamily = MonoFont)
                            }
                        }
                        PebbleSwitch(checked = checked, enabled = !disabled && sandboxAllowed, onCheckedChange = { onChange(slot, it) })
                    }
                }
                "harness" -> {
                    val cur = curVal?.toString().orEmpty()
                    val emptyLabel = if (item.key == "desktop.harness") store.t("deskWorkerFollowBot") else store.t("cardSettingFollowDefault")
                    val opts = buildList {
                        if (item.allowEmpty == true) add("" to emptyLabel)
                        installed.forEach { add(it.id to it.title) }
                    }
                    val display = if (cur.isEmpty()) emptyLabel else harnessLabelForSelection(cur, store)
                    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                        SettingRowHeader(label = label, diff = diff)
                        CardDropdownField(valueLabel = display, isPlaceholder = cur.isEmpty(), options = opts, disabled = disabled, background = fieldBg, onSelect = { next -> handleHarnessChanged(item, slot, next) })
                    }
                }
                "model" -> {
                    val cur = curVal?.toString().orEmpty()
                    val effHarness = effectiveHarnessFor(item)
                    val placeholder = if (item.allowEmpty == false) store.t("model") else store.t("rtModelPh")
                    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                        SettingRowHeader(label = label, diff = diff)
                        if (effHarness.isEmpty()) {
                            GlobalModelInputWithMenu(value = cur, placeholder = placeholder, harnesses = orderedGlobal, defaultHarness = defHarness, harnessLabel = { harnessDisplayLabel(it, store) }, modelsByHarness = store.models, loadingHarnesses = loadingModelsFor, onLoadHarness = { loadModelsFor(it) }, onRefreshHarness = { loadModelsFor(it, force = true) }, onRefreshAll = { installed.forEach { loadModelsFor(it.id, force = true) } }, onValueChange = { if (!disabled) onChange(slot, it) }, store = store, title = label, allowDefault = item.allowEmpty != false, accentColor = accentColor)
                        } else {
                            ModelInputWithMenu(value = cur, placeholder = placeholder, harness = effHarness, candidates = store.models[effHarness].orEmpty(), loading = effHarness in loadingModelsFor, onLoadCandidates = { loadModelsFor(effHarness) }, onRefreshCandidates = { loadModelsFor(effHarness, force = true) }, onValueChange = { if (!disabled) onChange(slot, it) }, store = store, title = label, allowDefault = item.allowEmpty != false, accentColor = accentColor)
                        }
                    }
                }
                "enum" -> {
                    val rawCur = curVal?.toString().orEmpty()
                    val baseCur = if (item.key == "bot.browserMode" && rawCur.isBlank()) "auto" else rawCur
                    val linkedH = if (item.key == "bot.permissionMode") effectiveHarnessFor(item) else ""
                    val supportedPermModes = if (item.key == "bot.permissionMode" && linkedH.isNotEmpty()) store.supportedPermissionModes(linkedH) else emptyList()
                    val allowsFollowGlobal = item.key == "bot.permissionMode" && (item.allowEmpty == true || item.choices.orEmpty().any { it.value.isEmpty() })
                    val choices = if (item.key == "bot.permissionMode" && linkedH.isNotEmpty()) {
                        item.choices.orEmpty().filter { (allowsFollowGlobal && it.value.isEmpty()) || it.value in supportedPermModes }
                    } else {
                        item.choices.orEmpty()
                    }
                    val cur = if (item.key == "bot.permissionMode" && linkedH.isNotEmpty()) {
                        if (allowsFollowGlobal) store.clampBotPermissionModeSelection(baseCur, linkedH) else store.clampPermissionMode(baseCur, linkedH)
                    } else {
                        baseCur
                    }
                    val locked = item.key == "bot.permissionMode" && linkedH.isNotEmpty() && supportedPermModes.size <= 1
                    val opts = choices.map { it.value to choiceLabel(it) }
                    val display = opts.firstOrNull { it.first == cur }?.second ?: cur
                    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                        SettingRowHeader(label = label, diff = diff)
                        CardDropdownField(valueLabel = display, isPlaceholder = cur.isEmpty(), options = opts, disabled = disabled || locked, background = fieldBg, onSelect = { onChange(slot, it) })
                    }
                }
                "desktop_target" -> {
                    val cur = curVal?.toString().orEmpty()
                    val botId = item.target?.trim().orEmpty()
                    val seen = mutableSetOf("")
                    val opts = buildList {
                        add("" to store.t("deskBindDefault"))
                        store.desktopTargets.forEach { tr ->
                            val nm = store.desktopTargetDisplayName(tr)
                            if (seen.add(tr.id)) add(tr.id to nm)
                            if (tr.virtual != true && tr.virtualSupported == true && botId.isNotEmpty()) {
                                val rvId = if (tr.id == "local") "virtual:$botId" else "${tr.id}:virtual:$botId"
                                if (seen.add(rvId)) add(rvId to store.t("deskBindRemoteVirtual", mapOf("name" to nm)))
                            }
                        }
                        if (cur.isNotEmpty() && seen.add(cur)) add(cur to cur)
                    }
                    val display = opts.firstOrNull { it.first == cur }?.second ?: cur
                    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                        SettingRowHeader(label = label, diff = diff)
                        CardDropdownField(valueLabel = display, isPlaceholder = cur.isEmpty(), options = opts, disabled = disabled, background = fieldBg, onSelect = { onChange(slot, it) })
                    }
                }
                "project_target" -> {
                    val cur = curVal?.toString().orEmpty()
                    val seen = mutableSetOf("")
                    val opts = buildList {
                        add("" to store.t("botProjectTargetNone"))
                        store.projects.forEach { proj ->
                            val pid = proj.id
                            val pname = proj.config.name.ifBlank { pid }
                            if (seen.add(pid)) add(pid to pname)
                            proj.mounts.forEach { m ->
                                val v = "$pid@${m.nodeId}"
                                if (seen.add(v)) {
                                    val nodeName = m.nodeName.ifBlank { m.nodeId }
                                    add(v to "$pname @ $nodeName")
                                }
                            }
                        }
                        if (cur.isNotEmpty() && seen.add(cur)) add(cur to cur)
                    }
                    val display = opts.firstOrNull { it.first == cur }?.second ?: cur
                    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                        SettingRowHeader(label = label, diff = diff)
                        CardDropdownField(valueLabel = display, isPlaceholder = cur.isEmpty(), options = opts, disabled = disabled, background = fieldBg, onSelect = { onChange(slot, it) })
                    }
                }
                "harnesses", "projects", "permissions" -> {
                    val selected = (curVal as? List<*>).orEmpty().map { it.toString().trim() }.filter { it.isNotEmpty() }
                    val baseOpts = when (control) {
                        "harnesses" -> if (item.key.endsWith("autoCompactHarnesses")) compactHarnessOptions else allHarnesses.map { it.id to it.title }
                        "permissions" -> NodePermissionOptions.map { it.first to store.t(it.second) }
                        else -> store.projects.map { it.id to it.config.name.ifBlank { it.id } }
                    }
                    val merged = buildList {
                        val seen = mutableSetOf<String>()
                        baseOpts.forEach { if (seen.add(it.first)) add(it) }
                        selected.forEach { if (seen.add(it)) add(it to it) }
                    }
                    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                        SettingRowHeader(label = label, diff = diff)
                        FlowRow(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                            merged.forEach { (id, chipLabel) ->
                                val isOn = id in selected
                                FilterChip(
                                    selected = isOn,
                                    enabled = !disabled,
                                    onClick = {
                                        val next = if (isOn) selected.filterNot { it == id } else selected + id
                                        onChange(slot, next)
                                    },
                                    label = { Text(text = chipLabel, fontSize = PebbleFont.secondary) },
                                    leadingIcon = if (isOn) {
                                        { Icon(painter = painterResource(PebbleIcons.Check), contentDescription = null, modifier = Modifier.size(FilterChipDefaults.IconSize)) }
                                    } else {
                                        null
                                    },
                                    colors = FilterChipDefaults.filterChipColors(selectedContainerColor = accentColor, selectedLabelColor = onAccentColor, selectedLeadingIconColor = onAccentColor),
                                )
                            }
                        }
                    }
                }
                "int" -> {
                    val rawStr = curVal?.toString().orEmpty()
                    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                        SettingRowHeader(label = label, diff = diff)
                        Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                            OutlinedTextField(value = rawStr, onValueChange = { txt -> val n = txt.trim().toIntOrNull(); onChange(slot, n ?: txt) }, enabled = !disabled, singleLine = true, keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number), textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary), shape = FieldShape, colors = pebbleFieldColors(), modifier = Modifier.weight(1f))
                            item.unit?.takeIf { it.isNotBlank() }?.let { unit -> Text(text = unit, color = p.mute, fontSize = PebbleFont.caption) }
                        }
                    }
                }
                "textarea" -> {
                    val str = curVal?.toString().orEmpty()
                    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                        SettingRowHeader(label = label, diff = diff)
                        OutlinedTextField(value = str, onValueChange = { onChange(slot, it) }, enabled = !disabled, minLines = 3, maxLines = 6, textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary), shape = FieldShape, colors = pebbleFieldColors(), modifier = Modifier.fillMaxWidth())
                    }
                }
                else -> {
                    val str = curVal?.toString().orEmpty()
                    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                        SettingRowHeader(label = label, diff = diff)
                        OutlinedTextField(value = str, onValueChange = { onChange(slot, it) }, enabled = !disabled, singleLine = true, textStyle = TextStyle(fontFamily = if (control == "time") MonoFont else null, fontSize = PebbleFont.secondary), shape = FieldShape, colors = pebbleFieldColors(), modifier = Modifier.fillMaxWidth())
                    }
                }
            }
        }
    }
}

@Composable
private fun SettingRowHeader(label: String, diff: String? = null) {
    val p = LocalPalette.current
    Column(modifier = Modifier.fillMaxWidth().padding(horizontal = 2.dp), verticalArrangement = Arrangement.spacedBy(2.dp)) {
        Text(text = label, color = p.text2, fontSize = PebbleFont.caption, fontWeight = FontWeight.Medium)
        if (diff != null) {
            Text(text = diff, color = p.mute, fontSize = PebbleFont.caption, fontFamily = MonoFont)
        }
    }
}

@Composable
private fun CardDropdownField(valueLabel: String, isPlaceholder: Boolean, options: List<Pair<String, String>>, disabled: Boolean, background: Color, onSelect: (String) -> Unit) {
    val p = LocalPalette.current
    var expanded by remember { mutableStateOf(false) }
    Box(modifier = Modifier.fillMaxWidth()) {
        Row(
            modifier = Modifier.fillMaxWidth().defaultMinSize(minHeight = 48.dp).clip(PebbleDimens.rowShape).background(background)
                .clickable(enabled = !disabled && options.isNotEmpty()) { expanded = true }
                .padding(horizontal = 12.dp, vertical = 8.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            Text(text = valueLabel, color = if (disabled) p.mute else if (isPlaceholder) p.text2 else p.text, fontSize = PebbleFont.secondary, fontWeight = FontWeight.Medium, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f))
            if (!disabled) {
                Icon(painter = painterResource(PebbleIcons.ArrowDropDown), contentDescription = null, tint = p.mute)
            }
        }
        DropdownMenu(expanded = expanded, onDismissRequest = { expanded = false }, containerColor = p.card) {
            options.forEach { (optVal, optLabel) ->
                DropdownMenuItem(text = { Text(optLabel, color = p.text, fontSize = PebbleFont.body) }, onClick = { expanded = false; onSelect(optVal) })
            }
        }
    }
}
