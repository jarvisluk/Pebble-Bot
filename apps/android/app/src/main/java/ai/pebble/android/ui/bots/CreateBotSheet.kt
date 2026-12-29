package ai.pebble.android.ui.bots
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement; import androidx.compose.foundation.layout.Box; import androidx.compose.foundation.layout.Column; import androidx.compose.foundation.layout.Row; import androidx.compose.foundation.layout.Spacer; import androidx.compose.foundation.layout.WindowInsets; import androidx.compose.foundation.layout.consumeWindowInsets; import androidx.compose.foundation.layout.fillMaxSize; import androidx.compose.foundation.layout.fillMaxWidth; import androidx.compose.foundation.layout.height; import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding; import androidx.compose.foundation.layout.padding; import androidx.compose.foundation.layout.size; import androidx.compose.foundation.layout.widthIn; import androidx.compose.foundation.rememberScrollState; import androidx.compose.foundation.verticalScroll; import androidx.compose.material3.DropdownMenu; import androidx.compose.material3.DropdownMenuItem; import androidx.compose.material3.ExperimentalMaterial3Api; import androidx.compose.material3.Icon; import androidx.compose.material3.IconButton; import androidx.compose.material3.OutlinedTextField; import androidx.compose.material3.Scaffold; import androidx.compose.material3.Text; import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar; import androidx.compose.material3.TopAppBarDefaults; import androidx.compose.runtime.Composable; import androidx.compose.runtime.LaunchedEffect; import androidx.compose.runtime.getValue; import androidx.compose.runtime.mutableStateOf; import androidx.compose.runtime.remember; import androidx.compose.runtime.rememberCoroutineScope; import androidx.compose.runtime.setValue; import androidx.compose.ui.Alignment; import androidx.compose.ui.Modifier; import androidx.compose.ui.draw.clip; import androidx.compose.ui.input.nestedscroll.nestedScroll; import androidx.compose.ui.res.painterResource; import ai.pebble.android.ui.theme.pebbleTopAppBarColors; import androidx.compose.ui.text.TextStyle; import androidx.compose.ui.text.font.FontWeight; import androidx.compose.ui.text.style.TextOverflow; import androidx.compose.ui.unit.dp; import ai.pebble.android.data.CreateBotRequest; import ai.pebble.android.data.PebbleStore; import ai.pebble.android.data.errText; import ai.pebble.android.data.formatFollowGlobalSummary; import ai.pebble.android.ui.settings.HarnessModelInputWithMenu; import ai.pebble.android.ui.settings.installedHarnessList; import ai.pebble.android.ui.theme.BotAppearancePicker; import ai.pebble.android.ui.theme.BotAvatar; import ai.pebble.android.ui.theme.clampBotTagInput; import ai.pebble.android.ui.theme.LoadingContent; import ai.pebble.android.ui.theme.LocalPalette; import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleDimens; import ai.pebble.android.ui.theme.PebbleFont; import ai.pebble.android.ui.theme.PebbleIcons; import ai.pebble.android.ui.theme.PebbleSwitch; import ai.pebble.android.ui.theme.SectionCard; import ai.pebble.android.ui.theme.SectionHeader; import ai.pebble.android.ui.theme.StatusTextBanner; import ai.pebble.android.ui.theme.pebbleFieldColors; import kotlinx.coroutines.launch
internal fun slugifyBotId(s: String): String {
    if (s.isEmpty()) return ""
    val sb = StringBuilder(s.length)
    var pendingDash = false
    for (i in 0 until s.length) {
        val raw = s[i]
        val c = if (raw in 'A'..'Z') (raw.code + 32).toChar() else raw.lowercaseChar()
        val ok = (c in 'a'..'z') || (c in '0'..'9') || c == '_' || c == '-'
        if (ok) {
            if (pendingDash) {
                if (sb.isNotEmpty()) sb.append('-')
                pendingDash = false
            }
            sb.append(c)
        } else {
            pendingDash = true
        }
    }
    var start = 0
    var end = sb.length
    while (start < end && sb[start] == '-') start += 1
    while (end > start && sb[end - 1] == '-') end -= 1
    return if (start >= end) "" else if (start == 0 && end == sb.length) sb.toString() else sb.substring(start, end)
}
internal fun isValidBotId(id: String): Boolean {
    if (id.isEmpty()) return false
    val c0 = id[0]
    if (!((c0 in 'a'..'z') || (c0 in 'A'..'Z') || (c0 in '0'..'9'))) return false
    for (i in 1 until id.length) {
        val c = id[i]
        if (!((c in 'a'..'z') || (c in 'A'..'Z') || (c in '0'..'9') || c == '_' || c == '-')) return false
    }
    return true
}
@OptIn(ExperimentalMaterial3Api::class) @Composable
fun CreateBotSheet(store: PebbleStore, inSheet: Boolean = false, onClose: () -> Unit, onCreated: (String) -> Unit) {
    val p = LocalPalette.current; val scope = rememberCoroutineScope(); var name by remember { mutableStateOf("") }; var botId by remember { mutableStateOf("") }; var idTouched by remember { mutableStateOf(false) }; var tag by remember { mutableStateOf("") }; var desc by remember { mutableStateOf("") }; var avatar by remember { mutableStateOf("") }; var color by remember { mutableStateOf("") }; var harness by remember { mutableStateOf("") }; var permMode by remember { mutableStateOf("") }; var workspaceSandbox by remember { mutableStateOf(false) }; var model by remember { mutableStateOf("") }; var instructions by remember { mutableStateOf("") }; var projectsRestricted by remember { mutableStateOf(false) }; var selectedProjects by remember { mutableStateOf(emptySet<String>()) }; var submitting by remember { mutableStateOf(false) }; var err by remember { mutableStateOf("") }; var permMenuOpen by remember { mutableStateOf(false) }; val harnesses = remember(store.settings?.harnesses) { installedHarnessList(store) }
    val effectiveHarness = harness.ifEmpty { store.settings?.defaultHarness.orEmpty().trim() }.ifEmpty { harnesses.firstOrNull()?.id.orEmpty() }
    val globalFollowSummary = remember(store.settings, store.modelsGeneration, store.langRevision) {
        formatFollowGlobalSummary(store.settings, store.models, store.modelNames, store::t)
    }
    fun slug(s: String): String = slugifyBotId(s)
    LaunchedEffect(Unit) { if (store.settings == null) runCatching { store.loadSettings() }; if (store.isConnected) runCatching { store.refreshProjects() } }; LaunchedEffect(harnesses, harness) { if (harness.isNotEmpty() && harnesses.isNotEmpty() && harnesses.none { it.id == harness }) { harness = ""; model = "" } }; LaunchedEffect(effectiveHarness) { permMode = store.clampBotPermissionModeSelection(permMode, effectiveHarness); if (!store.supportsNativeSandbox(effectiveHarness)) { workspaceSandbox = false }; if (effectiveHarness.isNotEmpty() && store.isConnected && store.models[effectiveHarness].isNullOrEmpty()) { runCatching { store.loadModels(effectiveHarness) } } }
    fun create() {
        err = ""; val n = name.trim(); val id = botId.trim(); if (n.isEmpty()) { err = store.t("fillBotName"); return }; if (!isValidBotId(id)) { err = store.t("idInvalid"); return }; if (harnesses.isEmpty() || (harness.isNotEmpty() && harnesses.none { it.id == harness })) { err = store.t("engineNoInstalled"); return }; val allowedList = if (projectsRestricted && selectedProjects.isNotEmpty()) { selectedProjects.sorted() } else { null }; val sandboxSupported = store.supportsNativeSandbox(effectiveHarness); val request = CreateBotRequest(id = id, name = n, tag = tag.trim().takeIf { it.isNotEmpty() }, description = desc.trim().takeIf { it.isNotEmpty() }, avatar = avatar.takeIf { it.isNotEmpty() }, color = color.takeIf { it.isNotEmpty() }, harness = harness.trim(), model = model.trim(), permissionMode = store.clampBotPermissionModeSelection(permMode, effectiveHarness), workspaceSandbox = if (sandboxSupported && workspaceSandbox) true else null, instructions = instructions.trim().takeIf { it.isNotEmpty() }, allowedProjects = allowedList); submitting = true
        scope.launch { try { val st = store.createBot(request); onCreated(st.id) } catch (e: Throwable) { err = errText(e, store.t("createFailed")); submitting = false } }
    }
    val previewId = botId.ifEmpty { name.ifEmpty { "new" } }; val scrollBehavior = TopAppBarDefaults.pinnedScrollBehavior()
    Scaffold(
        modifier = Modifier.nestedScroll(scrollBehavior.nestedScrollConnection),
        containerColor = p.page,
        topBar = {
            TopAppBar(
                scrollBehavior = scrollBehavior,
                windowInsets = if (inSheet) WindowInsets(0) else TopAppBarDefaults.windowInsets,
                colors = pebbleTopAppBarColors(containerColor = p.page, scrolledContainerColor = p.card),
                navigationIcon = {
                    IconButton(onClick = onClose) { Icon(painterResource(PebbleIcons.Close), contentDescription = store.t("close"), tint = p.text) }
                },
                title = { Text(store.t("newBot"), fontSize = PebbleFont.title, fontWeight = FontWeight.Bold) },
                actions = { TextButton(onClick = { create() }, enabled = !submitting) { LoadingContent(loading = submitting, color = p.accent) { Text(store.t("create"), color = p.accent, fontSize = PebbleFont.body, fontWeight = FontWeight.SemiBold) } } },
            )
        },
    ) { innerPadding -> Box(modifier = Modifier .fillMaxSize() .padding(innerPadding) .consumeWindowInsets(innerPadding) .imePadding(), contentAlignment = Alignment.TopCenter) { Unit;
            Column(modifier = Modifier .widthIn(max = 580.dp) .fillMaxWidth() .verticalScroll(rememberScrollState()) .padding(horizontal = 12.dp, vertical = 8.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) { Unit;
                Box(modifier = Modifier .fillMaxWidth() .padding(vertical = 8.dp), contentAlignment = Alignment.Center) { BotAvatar(id = previewId, size = 68.dp, avatar = avatar, color = color, interactive = true) }
                SectionCard {
                    Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) { Unit;
                        OutlinedTextField(value = name, onValueChange = { name = it; if (!idTouched) botId = slug(it) }, label = { Text(store.t("botName"), fontSize = PebbleFont.secondary) }, placeholder = { Text(store.t("botNameExamplePh")) }, singleLine = true, shape = PebbleDimens.rowShape, colors = pebbleFieldColors(), modifier = Modifier.fillMaxWidth()); OutlinedTextField(value = botId, onValueChange = { idTouched = true; botId = it }, label = { Text("ID", fontSize = PebbleFont.secondary) }, placeholder = { Text(store.t("botIdPh"), fontFamily = MonoFont) }, singleLine = true, textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.body), shape = PebbleDimens.rowShape, colors = pebbleFieldColors(), modifier = Modifier.fillMaxWidth()); OutlinedTextField(value = tag, onValueChange = { tag = clampBotTagInput(it) }, label = { Text(store.t("botTag"), fontSize = PebbleFont.secondary) }, placeholder = { Text(store.t("botTagPh")) }, singleLine = true, shape = PebbleDimens.rowShape, colors = pebbleFieldColors(), modifier = Modifier.fillMaxWidth()); OutlinedTextField(value = desc, onValueChange = { desc = it }, label = { Text(store.t("descOptional"), fontSize = PebbleFont.secondary) }, placeholder = { Text(store.t("botDescCreatePh")) }, singleLine = true, shape = PebbleDimens.rowShape, colors = pebbleFieldColors(), modifier = Modifier.fillMaxWidth())
                    }
                }
                SectionHeader(store.t("appearance"))
                SectionCard { Box(modifier = Modifier.padding(14.dp)) { BotAppearancePicker(botId = previewId, avatar = avatar, color = color, onAvatarChange = { avatar = it }, onColorChange = { color = it }) } }
                SectionCard {
                    Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) { Unit;
                        HarnessModelInputWithMenu(
                            harness = harness,
                            model = model,
                            placeholder = store.t("inheritDefaultPh"),
                            store = store,
                            allowFollowParent = true,
                            followParentLabel = store.t("followGlobalDefault"),
                            followParentSub = globalFollowSummary,
                            onSelect = { nextH, nextM ->
                                harness = nextH.trim()
                                model = nextM.trim()
                            },
                            label = store.t("statModel"),
                            title = store.t("statModel"),
                        )
                        if (harnesses.isEmpty()) {
                            Text(text = store.t("engineNoInstalled"), color = p.mute, fontSize = PebbleFont.caption, modifier = Modifier.padding(horizontal = 4.dp))
                        } else if (harness.isEmpty() && model.isBlank()) {
                            Text(text = store.t("followGlobalHarnessModelHint"), color = p.mute, fontSize = PebbleFont.caption, modifier = Modifier.padding(horizontal = 4.dp))
                        }
                        val supportedModes = store.supportedPermissionModes(effectiveHarness)
                        val selectedPerm = store.clampBotPermissionModeSelection(permMode, effectiveHarness)
                        val globalPerm = store.resolveGlobalPermissionMode(effectiveHarness)
                        val effectivePerm = selectedPerm.ifEmpty { globalPerm }
                        val followGlobalLabel = store.t("permModeFollowGlobal", mapOf("mode" to store.t("permMode_$globalPerm")))
                        if (supportedModes.size <= 1) { val onlyMode = supportedModes.firstOrNull() ?: "auto"; Column(modifier = Modifier.fillMaxWidth().padding(horizontal = 4.dp, vertical = 4.dp), verticalArrangement = Arrangement.spacedBy(2.dp)) { Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) { Text(store.t("permMode"), color = p.text2, fontSize = PebbleFont.body, modifier = Modifier.weight(1f)); Text(store.t("permMode_$onlyMode"), color = p.text2, fontSize = PebbleFont.secondary) }; Text(store.t("permModeUnsupported", mapOf("mode" to store.t("permMode_$onlyMode"))), color = p.mute, fontSize = PebbleFont.caption) } } else { Unit;
                            Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                Box {
                                    Row(
                                        modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp).clip(PebbleDimens.rowShape)
                                            .clickable { permMenuOpen = true }
                                            .padding(horizontal = 4.dp, vertical = 10.dp),
                                        verticalAlignment = Alignment.CenterVertically,
                                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                                    ) {
                                        Text(store.t("permMode"), color = p.text2, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                                        Text(
                                            text = if (selectedPerm.isEmpty()) followGlobalLabel else store.t("permMode_$selectedPerm"),
                                            color = p.text,
                                            fontSize = PebbleFont.body,
                                            fontWeight = FontWeight.Medium,
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis,
                                            modifier = Modifier.widthIn(max = 220.dp),
                                        )
                                        Icon(painterResource(PebbleIcons.ArrowDropDown), contentDescription = null, tint = p.mute)
                                    }
                                    DropdownMenu(expanded = permMenuOpen, onDismissRequest = { permMenuOpen = false }, containerColor = p.card) {
                                        DropdownMenuItem(
                                            text = { Text(followGlobalLabel, color = p.text, fontSize = PebbleFont.body) },
                                            trailingIcon = if (selectedPerm.isEmpty()) {
                                                { Icon(painterResource(PebbleIcons.Check), contentDescription = null, tint = p.accent, modifier = Modifier.size(16.dp)) }
                                            } else { null },
                                            onClick = { permMode = ""; permMenuOpen = false },
                                        )
                                        supportedModes.forEach { m ->
                                            DropdownMenuItem(
                                                text = { Text(store.t("permMode_$m"), color = p.text, fontSize = PebbleFont.body) },
                                                trailingIcon = if (selectedPerm == m) {
                                                    { Icon(painterResource(PebbleIcons.Check), contentDescription = null, tint = p.accent, modifier = Modifier.size(16.dp)) }
                                                } else { null },
                                                onClick = { permMode = m; permMenuOpen = false },
                                            )
                                        }
                                    }
                                }
                                Text(store.t("permDesc_$effectivePerm"), color = p.mute, fontSize = PebbleFont.caption, modifier = Modifier.padding(horizontal = 4.dp))
                            }
                        }
                        val sandboxSupported = store.supportsNativeSandbox(effectiveHarness)
                        Column(modifier = Modifier .fillMaxWidth() .padding(horizontal = 4.dp, vertical = 4.dp), verticalArrangement = Arrangement.spacedBy(2.dp)) { Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) { Text(text = store.t("botWorkspaceSandbox"), color = if (sandboxSupported) p.text2 else p.mute, fontSize = PebbleFont.body, modifier = Modifier.weight(1f)); PebbleSwitch(checked = sandboxSupported && workspaceSandbox, enabled = sandboxSupported, onCheckedChange = { workspaceSandbox = it }) }; Text(text = store.t(if (sandboxSupported) "botWorkspaceSandboxHint" else "botWorkspaceSandboxUnsupported"), color = p.mute, fontSize = PebbleFont.caption) }
                    }
                }
                BotAllowedProjectsSection(store = store, restricted = projectsRestricted, selectedProjectIds = selectedProjects, onToggleUnrestricted = { unrestricted -> if (unrestricted) { projectsRestricted = false; selectedProjects = emptySet() } else { projectsRestricted = true } }, onToggleProject = { projId, checked -> projectsRestricted = true; selectedProjects = if (checked) selectedProjects + projId else selectedProjects - projId }); SectionHeader(store.t("agentsCreateLbl"))
                SectionCard { OutlinedTextField(value = instructions, onValueChange = { instructions = it }, placeholder = { Text(store.t("agentsCreatePh")) }, minLines = 4, maxLines = 12, shape = PebbleDimens.rowShape, colors = pebbleFieldColors(), modifier = Modifier .fillMaxWidth() .padding(14.dp)) }
                if (err.isNotEmpty()) { SectionCard { Box(modifier = Modifier.padding(14.dp)) { StatusTextBanner(text = err, error = true) } } }; Spacer(Modifier.height(16.dp))
            }
        }
    }
}
