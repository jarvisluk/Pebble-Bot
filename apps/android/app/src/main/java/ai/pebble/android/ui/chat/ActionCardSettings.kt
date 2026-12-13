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

fun buildInitialCardSettingValues(items: List<ChatCardSetting>): Map<String, Any?> {
    val out = LinkedHashMap<String, Any?>(items.size)
    for (item in items) {
        val control = item.control ?: "text"
        val raw = item.value
        out[item.slotKey] = when (control) {
            "bool" -> raw?.asBoolValue() ?: false
            "int" -> (raw as? JsonPrimitive)?.intOrNull ?: raw?.asDisplayString()?.toIntOrNull() ?: ""
            "harnesses", "projects" -> raw?.asStringList().orEmpty()
            else -> raw?.asDisplayString().orEmpty()
        }
    }
    return out
}

fun formatAppliedCardSettingsSummary(items: List<ChatCardSetting>, store: PebbleStore): String {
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
    fun valueFor(item: ChatCardSetting): String {
        val v = item.applied ?: item.value
        val ctrl = item.control ?: "text"
        if (ctrl == "bool") {
            return if (v?.asBoolValue() == true) store.t("cardBoolOn") else store.t("cardBoolOff")
        }
        if (ctrl == "enum") {
            val s = v?.asDisplayString()?.trim().orEmpty()
            val ch = item.choices.orEmpty().firstOrNull { it.value == s }
            if (ch != null) {
                val lk = ch.labelKey?.trim().orEmpty()
                if (lk.isNotEmpty()) {
                    val loc = store.t(lk)
                    if (loc.isNotEmpty() && loc != lk) return loc
                }
                if (!ch.label.isNullOrBlank()) return ch.label.trim()
            }
            return s
        }
        if (ctrl == "harness") {
            val s = v?.asDisplayString()?.trim().orEmpty()
            if (s.isEmpty()) {
                return if (item.key == "desktop.harness") store.t("deskWorkerFollowBot") else store.t("cardSettingFollowDefault")
            }
            return harnessDisplayLabel(s, store)
        }
        if (ctrl == "int") {
            val s = v?.asDisplayString()?.trim().orEmpty()
            val unit = item.unit?.trim().orEmpty()
            return if (unit.isNotEmpty() && s.isNotEmpty()) "$s$unit" else s
        }
        val list = v?.asStringList()
        if (list != null) {
            val clean = list.map { it.trim() }.filter { it.isNotEmpty() }
            return if (clean.isEmpty()) store.t("botProjectTargetNone") else clean.joinToString(", ")
        }
        val s = v?.asDisplayString()?.trim().orEmpty()
        if (s.isEmpty()) return store.t("cardSettingFollowDefault")
        val first = s.lineSequence().firstOrNull()?.trim().orEmpty()
        return if (first.length > 48) first.take(48) + "…" else first
    }

    if (items.size == 2) {
        val k0 = items[0].key
        val k1 = items[1].key
        if ((k0 == "desktop.harness" && k1 == "desktop.model") ||
            (k0 == "defaults.harness" && k1 == "defaults.model") ||
            (k0 == "bot.harness" && k1 == "bot.model")
        ) {
            val h = (items[0].applied ?: items[0].value)?.asDisplayString()?.trim().orEmpty()
            val m = (items[1].applied ?: items[1].value)?.asDisplayString()?.trim().orEmpty()
            if (h.isNotEmpty() && m.isNotEmpty()) return "${harnessDisplayLabel(h, store)} / $m"
            if (m.isNotEmpty()) return m
            if (h.isNotEmpty()) return harnessDisplayLabel(h, store)
        }
    }
    return items.joinToString(" · ") { "${labelFor(it)}: ${valueFor(it)}" }
}

private fun cardSettingValuesMatch(draft: Any?, recommended: JsonElement?, control: String): Boolean {
    return when (control) {
        "bool" -> (draft as? Boolean ?: false) == (recommended?.asBoolValue() ?: false)
        "harnesses", "projects" -> {
            val a = (draft as? List<*>).orEmpty().map { it.toString().trim() }.filter { it.isNotEmpty() }
            val b = recommended?.asStringList().orEmpty().map { it.trim() }.filter { it.isNotEmpty() }
            a == b
        }
        "int" -> {
            val a = (draft as? Number)?.toInt() ?: draft?.toString()?.trim()?.toIntOrNull()
            val b = (recommended as? JsonPrimitive)?.intOrNull ?: recommended?.asDisplayString()?.trim()?.toIntOrNull()
            if (a != null && b != null) a == b else draft?.toString()?.trim().orEmpty() == recommended?.asDisplayString()?.trim().orEmpty()
        }
        else -> draft?.toString()?.trim().orEmpty() == recommended?.asDisplayString()?.trim().orEmpty()
    }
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
    val fieldBg = if (inSidebar) p.card else p.s1
    var loadingModelsFor by remember { mutableStateOf<Set<String>>(emptySet()) }

    val allHarnesses = remember(store.settings?.harnesses) { settingsHarnessList(store) }
    val installed = remember(store.settings?.harnesses) {
        installedHarnessList(store).ifEmpty { allHarnesses }
    }
    val defHarness = store.settings?.defaultHarness?.takeIf { it.isNotBlank() } ?: installed.firstOrNull()?.id.orEmpty()
    val orderedGlobal = remember(installed, defHarness, store.models, store.modelsGeneration) {
        orderedGlobalHarnesses(installed, defHarness, store.models)
    }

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

    Column(
        modifier = Modifier.fillMaxWidth().padding(top = 2.dp),
        verticalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        items.forEach { item ->
            val slot = item.slotKey
            val curVal = values[slot]
            val control = item.control ?: "text"
            val label = labelFor(item)
            val isRec = cardSettingValuesMatch(curVal, item.value, control)

            when (control) {
                "bool" -> {
                    val checked = curVal as? Boolean ?: false
                    Row(
                        modifier = Modifier.fillMaxWidth().defaultMinSize(minHeight = 48.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Row(
                            modifier = Modifier.weight(1f),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(6.dp),
                        ) {
                            Text(
                                text = label,
                                color = p.text,
                                fontSize = PebbleFont.secondary,
                                fontWeight = FontWeight.Medium,
                            )
                            if (isRec) {
                                Text(
                                    text = store.t("cardRecommendedTag"),
                                    color = p.sageInk,
                                    fontSize = PebbleFont.caption,
                                    fontWeight = FontWeight.Medium,
                                )
                            }
                        }
                        PebbleSwitch(
                            checked = checked,
                            enabled = !disabled,
                            onCheckedChange = { onChange(slot, it) },
                        )
                    }
                }

                "harness" -> {
                    val cur = curVal?.toString().orEmpty()
                    val emptyLabel = if (item.key == "desktop.harness") {
                        store.t("deskWorkerFollowBot")
                    } else {
                        store.t("cardSettingFollowDefault")
                    }
                    val opts = buildList {
                        if (item.allowEmpty == true) add("" to emptyLabel)
                        installed.forEach { add(it.id to it.title) }
                    }
                    val display = if (cur.isEmpty()) emptyLabel else harnessLabelForSelection(cur, store)
                    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                        SettingRowHeader(label = label, isRecommended = isRec, recText = store.t("cardRecommendedTag"))
                        CardDropdownField(
                            valueLabel = display,
                            isPlaceholder = cur.isEmpty(),
                            options = opts,
                            disabled = disabled,
                            background = fieldBg,
                            onSelect = { next ->
                                onChange(slot, next)
                                if (next.isNotEmpty()) loadModelsFor(next)
                            },
                        )
                    }
                }

                "model" -> {
                    val cur = curVal?.toString().orEmpty()
                    val effHarness = effectiveHarnessFor(item)
                    val placeholder = if (item.allowEmpty == false) store.t("model") else store.t("rtModelPh")
                    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                        SettingRowHeader(label = label, isRecommended = isRec, recText = store.t("cardRecommendedTag"))
                        if (effHarness.isEmpty()) {
                            GlobalModelInputWithMenu(
                                value = cur,
                                placeholder = placeholder,
                                harnesses = orderedGlobal,
                                defaultHarness = defHarness,
                                harnessLabel = { harnessDisplayLabel(it, store) },
                                modelsByHarness = store.models,
                                loadingHarnesses = loadingModelsFor,
                                onLoadHarness = { loadModelsFor(it) },
                                onRefreshHarness = { loadModelsFor(it, force = true) },
                                onRefreshAll = { installed.forEach { loadModelsFor(it.id, force = true) } },
                                onValueChange = { if (!disabled) onChange(slot, it) },
                                store = store,
                                title = label,
                                allowDefault = item.allowEmpty != false,
                                accentColor = accentColor,
                            )
                        } else {
                            ModelInputWithMenu(
                                value = cur,
                                placeholder = placeholder,
                                harness = effHarness,
                                candidates = store.models[effHarness].orEmpty(),
                                loading = effHarness in loadingModelsFor,
                                onLoadCandidates = { loadModelsFor(effHarness) },
                                onRefreshCandidates = { loadModelsFor(effHarness, force = true) },
                                onValueChange = { if (!disabled) onChange(slot, it) },
                                store = store,
                                title = label,
                                allowDefault = item.allowEmpty != false,
                                accentColor = accentColor,
                            )
                        }
                    }
                }

                "enum" -> {
                    val cur = curVal?.toString().orEmpty()
                    val opts = item.choices.orEmpty().map { it.value to choiceLabel(it) }
                    val display = opts.firstOrNull { it.first == cur }?.second ?: cur
                    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                        SettingRowHeader(label = label, isRecommended = isRec, recText = store.t("cardRecommendedTag"))
                        CardDropdownField(
                            valueLabel = display,
                            isPlaceholder = cur.isEmpty(),
                            options = opts,
                            disabled = disabled,
                            background = fieldBg,
                            onSelect = { onChange(slot, it) },
                        )
                    }
                }

                "desktop_target" -> {
                    val cur = curVal?.toString().orEmpty()
                    val opts = buildList {
                        add("" to store.t("cardDesktopTargetDefault"))
                        store.desktopTargets.forEach { tr ->
                            val nm = if (tr.id == "local") store.t("localDesktopName") else tr.name?.takeIf { it.isNotBlank() } ?: tr.id
                            add(tr.id to nm)
                        }
                    }
                    val display = opts.firstOrNull { it.first == cur }?.second ?: cur
                    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                        SettingRowHeader(label = label, isRecommended = isRec, recText = store.t("cardRecommendedTag"))
                        CardDropdownField(
                            valueLabel = display,
                            isPlaceholder = cur.isEmpty(),
                            options = opts,
                            disabled = disabled,
                            background = fieldBg,
                            onSelect = { onChange(slot, it) },
                        )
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
                        SettingRowHeader(label = label, isRecommended = isRec, recText = store.t("cardRecommendedTag"))
                        CardDropdownField(
                            valueLabel = display,
                            isPlaceholder = cur.isEmpty(),
                            options = opts,
                            disabled = disabled,
                            background = fieldBg,
                            onSelect = { onChange(slot, it) },
                        )
                    }
                }

                "harnesses", "projects" -> {
                    val selected = (curVal as? List<*>).orEmpty().map { it.toString().trim() }.filter { it.isNotEmpty() }
                    val baseOpts = if (control == "harnesses") {
                        if (item.key.endsWith("autoCompactHarnesses")) compactHarnessOptions else allHarnesses.map { it.id to it.title }
                    } else {
                        store.projects.map { it.id to it.config.name.ifBlank { it.id } }
                    }
                    val merged = buildList {
                        val seen = mutableSetOf<String>()
                        baseOpts.forEach { if (seen.add(it.first)) add(it) }
                        selected.forEach { if (seen.add(it)) add(it to it) }
                    }
                    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                        SettingRowHeader(label = label, isRecommended = isRec, recText = store.t("cardRecommendedTag"))
                        FlowRow(
                            modifier = Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.spacedBy(6.dp),
                            verticalArrangement = Arrangement.spacedBy(4.dp),
                        ) {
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
                                        {
                                            Icon(
                                                painter = painterResource(PebbleIcons.Check),
                                                contentDescription = null,
                                                modifier = Modifier.size(FilterChipDefaults.IconSize),
                                            )
                                        }
                                    } else {
                                        null
                                    },
                                    colors = FilterChipDefaults.filterChipColors(
                                        selectedContainerColor = accentColor,
                                        selectedLabelColor = onAccentColor,
                                        selectedLeadingIconColor = onAccentColor,
                                    ),
                                )
                            }
                        }
                    }
                }

                "int" -> {
                    val rawStr = curVal?.toString().orEmpty()
                    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                        SettingRowHeader(label = label, isRecommended = isRec, recText = store.t("cardRecommendedTag"))
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(6.dp),
                        ) {
                            OutlinedTextField(
                                value = rawStr,
                                onValueChange = { txt ->
                                    val n = txt.trim().toIntOrNull()
                                    onChange(slot, n ?: txt)
                                },
                                enabled = !disabled,
                                singleLine = true,
                                keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                                textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                                shape = FieldShape,
                                colors = pebbleFieldColors(),
                                modifier = Modifier.weight(1f),
                            )
                            item.unit?.takeIf { it.isNotBlank() }?.let { unit ->
                                Text(text = unit, color = p.mute, fontSize = PebbleFont.caption)
                            }
                        }
                    }
                }

                "textarea" -> {
                    val str = curVal?.toString().orEmpty()
                    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                        SettingRowHeader(label = label, isRecommended = isRec, recText = store.t("cardRecommendedTag"))
                        OutlinedTextField(
                            value = str,
                            onValueChange = { onChange(slot, it) },
                            enabled = !disabled,
                            minLines = 3,
                            maxLines = 6,
                            textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.secondary),
                            shape = FieldShape,
                            colors = pebbleFieldColors(),
                            modifier = Modifier.fillMaxWidth(),
                        )
                    }
                }

                else -> {
                    val str = curVal?.toString().orEmpty()
                    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                        SettingRowHeader(label = label, isRecommended = isRec, recText = store.t("cardRecommendedTag"))
                        OutlinedTextField(
                            value = str,
                            onValueChange = { onChange(slot, it) },
                            enabled = !disabled,
                            singleLine = true,
                            textStyle = TextStyle(
                                fontFamily = if (control == "time") MonoFont else null,
                                fontSize = PebbleFont.secondary,
                            ),
                            shape = FieldShape,
                            colors = pebbleFieldColors(),
                            modifier = Modifier.fillMaxWidth(),
                        )
                    }
                }
            }
        }
    }
}

@Composable
private fun SettingRowHeader(label: String, isRecommended: Boolean, recText: String) {
    val p = LocalPalette.current
    Row(
        modifier = Modifier.fillMaxWidth().padding(horizontal = 2.dp),
        horizontalArrangement = Arrangement.spacedBy(8.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text(
            text = label,
            color = p.text2,
            fontSize = PebbleFont.caption,
            fontWeight = FontWeight.Medium,
            modifier = Modifier.weight(1f),
        )
        if (isRecommended) {
            Text(
                text = recText,
                color = p.sageInk,
                fontSize = PebbleFont.caption,
                fontWeight = FontWeight.Medium,
            )
        }
    }
}

@Composable
private fun CardDropdownField(
    valueLabel: String,
    isPlaceholder: Boolean,
    options: List<Pair<String, String>>,
    disabled: Boolean,
    background: Color,
    onSelect: (String) -> Unit,
) {
    val p = LocalPalette.current
    var expanded by remember { mutableStateOf(false) }
    Box(modifier = Modifier.fillMaxWidth()) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .defaultMinSize(minHeight = 48.dp)
                .clip(PebbleDimens.rowShape)
                .background(background)
                .clickable(enabled = !disabled && options.isNotEmpty()) { expanded = true }
                .padding(horizontal = 12.dp, vertical = 8.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            Text(
                text = valueLabel,
                color = if (isPlaceholder) p.text2 else p.text,
                fontSize = PebbleFont.secondary,
                fontWeight = FontWeight.Medium,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f),
            )
            Icon(
                painter = painterResource(PebbleIcons.ArrowDropDown),
                contentDescription = null,
                tint = p.mute,
            )
        }
        DropdownMenu(
            expanded = expanded,
            onDismissRequest = { expanded = false },
            containerColor = p.card,
        ) {
            options.forEach { (optVal, optLabel) ->
                DropdownMenuItem(
                    text = { Text(optLabel, color = p.text, fontSize = PebbleFont.body) },
                    onClick = {
                        expanded = false
                        onSelect(optVal)
                    },
                )
            }
        }
    }
}
