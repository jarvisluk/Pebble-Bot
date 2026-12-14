package ai.pebble.android.ui.bots

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.consumeWindowInsets
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.material3.TopAppBarDefaults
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
import androidx.compose.ui.input.nestedscroll.nestedScroll
import androidx.compose.ui.res.painterResource
import ai.pebble.android.ui.theme.pebbleTopAppBarColors
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.CreateBotRequest
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.errText
import ai.pebble.android.data.resolveDefaultModel
import ai.pebble.android.ui.settings.ModelInputWithMenu
import ai.pebble.android.ui.settings.harnessLabelForSelection
import ai.pebble.android.ui.settings.installedHarnessList
import ai.pebble.android.ui.theme.BotAppearancePicker
import ai.pebble.android.ui.theme.BotAvatar
import ai.pebble.android.ui.theme.clampBotTagInput
import ai.pebble.android.ui.theme.LoadingContent
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.PebbleSwitch
import ai.pebble.android.ui.theme.SectionCard
import ai.pebble.android.ui.theme.SectionHeader
import ai.pebble.android.ui.theme.StatusTextBanner
import ai.pebble.android.ui.theme.pebbleFieldColors
import kotlinx.coroutines.launch

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun CreateBotSheet(
    store: PebbleStore,
    inSheet: Boolean = false,
    onClose: () -> Unit,
    onCreated: (String) -> Unit,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()

    var name by remember { mutableStateOf("") }
    var botId by remember { mutableStateOf("") }
    var idTouched by remember { mutableStateOf(false) }
    var tag by remember { mutableStateOf("") }
    var desc by remember { mutableStateOf("") }
    var avatar by remember { mutableStateOf("") }
    var color by remember { mutableStateOf("") }
    var harness by remember { mutableStateOf("") }
    var harnessTouched by remember { mutableStateOf(false) }
    var permMode by remember { mutableStateOf("auto") }
    var permModeTouched by remember { mutableStateOf(false) }
    var workspaceSandbox by remember { mutableStateOf(false) }
    var model by remember { mutableStateOf("") }
    var loadingModelsFor by remember { mutableStateOf(setOf<String>()) }
    var instructions by remember { mutableStateOf("") }
    var projectsRestricted by remember { mutableStateOf(false) }
    var selectedProjects by remember { mutableStateOf(emptySet<String>()) }
    var submitting by remember { mutableStateOf(false) }
    var err by remember { mutableStateOf("") }

    var harnessMenuOpen by remember { mutableStateOf(false) }
    var permMenuOpen by remember { mutableStateOf(false) }

    val harnesses = remember(store.settings?.harnesses) {
        installedHarnessList(store)
    }

    fun slug(s: String): String =
        s.lowercase()
            .replace(Regex("[^a-z0-9_-]+"), "-")
            .replace(Regex("^-+|-+$"), "")

    fun loadCands(target: String, force: Boolean = false) {
        if (target.isEmpty()) return
        if (!force && target in loadingModelsFor) return
        loadingModelsFor = loadingModelsFor + target
        scope.launch {
            runCatching { store.loadModels(target, force = force) }
            loadingModelsFor = loadingModelsFor - target
        }
    }

    LaunchedEffect(Unit) {
        if (store.settings == null) runCatching { store.loadSettings() }
        if (store.isConnected) runCatching { store.refreshProjects() }
    }

    LaunchedEffect(harnesses, store.settings?.defaultHarness, store.settings?.defaultPermissionMode) {
        if (!harnessTouched) {
            val preferred = store.settings?.defaultHarness.orEmpty()
            harness = if (preferred.isNotEmpty() && harnesses.any { it.id == preferred }) {
                preferred
            } else {
                harnesses.firstOrNull()?.id.orEmpty()
            }
        }
        if (!permModeTouched) {
            val fallback = store.settings?.defaultPermissionMode ?: "auto"
            permMode = store.clampPermissionMode(fallback, harness)
        }
    }

    LaunchedEffect(harness, store.isConnected, store.modelsGeneration) {
        if (store.isConnected && store.models[harness].isNullOrEmpty()) {
            loadCands(harness)
        }
        permMode = store.clampPermissionMode(permMode, harness)
        if (!store.supportsNativeSandbox(harness)) {
            workspaceSandbox = false
        }
    }

    fun create() {
        err = ""
        val n = name.trim()
        val id = botId.trim()
        if (n.isEmpty()) {
            err = store.t("fillBotName")
            return
        }
        if (!Regex("^[a-zA-Z0-9][a-zA-Z0-9_-]*$").matches(id)) {
            err = store.t("idInvalid")
            return
        }
        if (harness.isEmpty() || harnesses.none { it.id == harness }) {
            err = store.t("engineNoInstalled")
            return
        }
        val allowedList = if (projectsRestricted && selectedProjects.isNotEmpty()) {
            selectedProjects.sorted()
        } else {
            null
        }
        val sandboxSupported = store.supportsNativeSandbox(harness)
        val request = CreateBotRequest(
            id = id,
            name = n,
            tag = tag.trim().takeIf { it.isNotEmpty() },
            description = desc.trim().takeIf { it.isNotEmpty() },
            avatar = avatar.takeIf { it.isNotEmpty() },
            color = color.takeIf { it.isNotEmpty() },
            harness = harness,
            model = model.trim().takeIf { it.isNotEmpty() },
            permissionMode = store.clampPermissionMode(permMode, harness),
            workspaceSandbox = if (sandboxSupported && workspaceSandbox) true else null,
            instructions = instructions.trim().takeIf { it.isNotEmpty() },
            allowedProjects = allowedList,
        )

        submitting = true
        scope.launch {
            try {
                val st = store.createBot(request)
                onCreated(st.id)
            } catch (e: Throwable) {
                err = errText(e, store.t("createFailed"))
                submitting = false
            }
        }
    }

    val previewId = botId.ifEmpty { name.ifEmpty { "new" } }
    val per = store.settings?.defaultModels?.get(harness).orEmpty().trim()
    val ph = per.ifEmpty { resolveDefaultModel(store.settings?.defaultModel.orEmpty(), harness, store.settings?.defaultHarness.orEmpty()) }
    val cands = store.models[harness].orEmpty()

    val scrollBehavior = TopAppBarDefaults.pinnedScrollBehavior()

    Scaffold(
        modifier = Modifier.nestedScroll(scrollBehavior.nestedScrollConnection),
        containerColor = p.page,
        topBar = {
            TopAppBar(
                scrollBehavior = scrollBehavior,
                windowInsets = if (inSheet) WindowInsets(0) else TopAppBarDefaults.windowInsets,
                colors = pebbleTopAppBarColors(containerColor = p.page, scrolledContainerColor = p.card),
                navigationIcon = {
                    IconButton(onClick = onClose) {
                        Icon(painterResource(PebbleIcons.Close), contentDescription = store.t("close"), tint = p.text)
                    }
                },
                title = {
                    Text(store.t("newBot"), fontSize = PebbleFont.title, fontWeight = FontWeight.Bold)
                },
                actions = {
                    TextButton(onClick = { create() }, enabled = !submitting) {
                        LoadingContent(loading = submitting, color = p.accent) {
                            Text(store.t("create"), color = p.accent, fontSize = PebbleFont.body, fontWeight = FontWeight.SemiBold)
                        }
                    }
                },
            )
        },
    ) { innerPadding ->
        Box(
            modifier = Modifier
                .fillMaxSize()
                .padding(innerPadding)
                .consumeWindowInsets(innerPadding)
                .imePadding(),
            contentAlignment = Alignment.TopCenter,
        ) {
            Column(
                modifier = Modifier
                    .widthIn(max = 580.dp)
                    .fillMaxWidth()
                    .verticalScroll(rememberScrollState())
                    .padding(horizontal = 12.dp, vertical = 8.dp),
                verticalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                Box(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(vertical = 8.dp),
                    contentAlignment = Alignment.Center,
                ) {
                    BotAvatar(id = previewId, size = 68.dp, avatar = avatar, color = color, interactive = true)
                }

                SectionCard {
                    Column(
                        modifier = Modifier.padding(14.dp),
                        verticalArrangement = Arrangement.spacedBy(10.dp),
                    ) {
                        OutlinedTextField(
                            value = name,
                            onValueChange = {
                                name = it
                                if (!idTouched) botId = slug(it)
                            },
                            label = { Text(store.t("botName"), fontSize = PebbleFont.secondary) },
                            placeholder = { Text(store.t("botNameExamplePh")) },
                            singleLine = true,
                            shape = PebbleDimens.rowShape,
                            colors = pebbleFieldColors(),
                            modifier = Modifier.fillMaxWidth(),
                        )
                        OutlinedTextField(
                            value = botId,
                            onValueChange = {
                                idTouched = true
                                botId = it
                            },
                            label = { Text("ID", fontSize = PebbleFont.secondary) },
                            placeholder = { Text(store.t("botIdPh"), fontFamily = MonoFont) },
                            singleLine = true,
                            textStyle = TextStyle(fontFamily = MonoFont, fontSize = PebbleFont.body),
                            shape = PebbleDimens.rowShape,
                            colors = pebbleFieldColors(),
                            modifier = Modifier.fillMaxWidth(),
                        )
                        OutlinedTextField(
                            value = tag,
                            onValueChange = { tag = clampBotTagInput(it) },
                            label = { Text(store.t("botTag"), fontSize = PebbleFont.secondary) },
                            placeholder = { Text(store.t("botTagPh")) },
                            singleLine = true,
                            shape = PebbleDimens.rowShape,
                            colors = pebbleFieldColors(),
                            modifier = Modifier.fillMaxWidth(),
                        )
                        OutlinedTextField(
                            value = desc,
                            onValueChange = { desc = it },
                            label = { Text(store.t("descOptional"), fontSize = PebbleFont.secondary) },
                            placeholder = { Text(store.t("botDescCreatePh")) },
                            singleLine = true,
                            shape = PebbleDimens.rowShape,
                            colors = pebbleFieldColors(),
                            modifier = Modifier.fillMaxWidth(),
                        )
                    }
                }

                SectionHeader(store.t("appearance"))
                SectionCard {
                    Box(modifier = Modifier.padding(14.dp)) {
                        BotAppearancePicker(
                            botId = previewId,
                            avatar = avatar,
                            color = color,
                            onAvatarChange = { avatar = it },
                            onColorChange = { color = it },
                        )
                    }
                }

                SectionCard {
                    Column(
                        modifier = Modifier.padding(14.dp),
                        verticalArrangement = Arrangement.spacedBy(10.dp),
                    ) {
                        Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            Box {
                                Row(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .clip(PebbleDimens.rowShape)
                                        .clickable(enabled = harnesses.isNotEmpty()) { harnessMenuOpen = true }
                                        .padding(horizontal = 4.dp, vertical = 10.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                ) {
                                    Text(store.t("harnessBackend"), color = p.text2, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                                    Text(
                                        text = harnessLabelForSelection(harness, store),
                                        color = if (harnesses.isEmpty()) p.mute else p.text,
                                        fontSize = PebbleFont.body,
                                        fontWeight = FontWeight.Medium,
                                    )
                                    if (harnesses.isNotEmpty()) {
                                        Icon(painterResource(PebbleIcons.ArrowDropDown), contentDescription = null, tint = p.mute)
                                    }
                                }
                                DropdownMenu(
                                    expanded = harnessMenuOpen,
                                    onDismissRequest = { harnessMenuOpen = false },
                                    containerColor = p.card,
                                ) {
                                    harnesses.forEach { h ->
                                        DropdownMenuItem(
                                            text = { Text(h.title, color = p.text) },
                                            onClick = {
                                                if (h.id != harness) {
                                                    harness = h.id
                                                    harnessTouched = true
                                                    model = ""
                                                }
                                                harnessMenuOpen = false
                                            },
                                        )
                                    }
                                }
                            }
                            if (harnesses.isEmpty()) {
                                Text(
                                    text = store.t("engineNoInstalled"),
                                    color = p.mute,
                                    fontSize = PebbleFont.caption,
                                    modifier = Modifier.padding(horizontal = 4.dp),
                                )
                            }
                        }

                        val supportedModes = store.supportedPermissionModes(harness)
                        val activePerm = store.clampPermissionMode(permMode, harness)
                        if (supportedModes.size <= 1) {
                            val onlyMode = supportedModes.firstOrNull() ?: "auto"
                            Column(
                                modifier = Modifier.fillMaxWidth().padding(horizontal = 4.dp, vertical = 4.dp),
                                verticalArrangement = Arrangement.spacedBy(2.dp),
                            ) {
                                Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                                    Text(store.t("permMode"), color = p.text2, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                                    Text(store.t("permMode_$onlyMode"), color = p.text2, fontSize = PebbleFont.secondary)
                                }
                                Text(
                                    store.t("permModeUnsupported", mapOf("mode" to store.t("permMode_$onlyMode"))),
                                    color = p.mute,
                                    fontSize = PebbleFont.caption,
                                )
                            }
                        } else {
                            Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                Box {
                                    Row(
                                        modifier = Modifier
                                            .fillMaxWidth()
                                            .clip(PebbleDimens.rowShape)
                                            .clickable { permMenuOpen = true }
                                            .padding(horizontal = 4.dp, vertical = 10.dp),
                                        verticalAlignment = Alignment.CenterVertically,
                                    ) {
                                        Text(store.t("permMode"), color = p.text2, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                                        Text(
                                            text = store.t("permMode_$activePerm"),
                                            color = p.text,
                                            fontSize = PebbleFont.body,
                                            fontWeight = FontWeight.Medium,
                                        )
                                        Icon(painterResource(PebbleIcons.ArrowDropDown), contentDescription = null, tint = p.mute)
                                    }
                                    DropdownMenu(
                                        expanded = permMenuOpen,
                                        onDismissRequest = { permMenuOpen = false },
                                        containerColor = p.card,
                                    ) {
                                        supportedModes.forEach { m ->
                                            DropdownMenuItem(
                                                text = { Text(store.t("permMode_$m"), color = p.text) },
                                                onClick = {
                                                    permMode = m
                                                    permModeTouched = true
                                                    permMenuOpen = false
                                                },
                                            )
                                        }
                                    }
                                }
                                Text(
                                    store.t("permDesc_$activePerm"),
                                    color = p.mute,
                                    fontSize = PebbleFont.caption,
                                    modifier = Modifier.padding(horizontal = 4.dp),
                                )
                            }
                        }

                        val sandboxSupported = store.supportsNativeSandbox(harness)
                        Column(
                            modifier = Modifier
                                .fillMaxWidth()
                                .padding(horizontal = 4.dp, vertical = 4.dp),
                            verticalArrangement = Arrangement.spacedBy(2.dp),
                        ) {
                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(12.dp),
                            ) {
                                Text(
                                    text = store.t("botWorkspaceSandbox"),
                                    color = if (sandboxSupported) p.text2 else p.mute,
                                    fontSize = PebbleFont.body,
                                    modifier = Modifier.weight(1f),
                                )
                                PebbleSwitch(
                                    checked = sandboxSupported && workspaceSandbox,
                                    enabled = sandboxSupported,
                                    onCheckedChange = { workspaceSandbox = it },
                                )
                            }
                            Text(
                                text = store.t(if (sandboxSupported) "botWorkspaceSandboxHint" else "botWorkspaceSandboxUnsupported"),
                                color = p.mute,
                                fontSize = PebbleFont.caption,
                            )
                        }

                        ModelInputWithMenu(
                            value = model,
                            placeholder = store.t("inheritDefaultPh"),
                            harness = harness,
                            candidates = cands,
                            loading = harness in loadingModelsFor,
                            onLoadCandidates = { loadCands(harness) },
                            onRefreshCandidates = { loadCands(harness, force = true) },
                            onValueChange = { model = it },
                            store = store,
                            label = store.t("modelOptional"),
                            resolvedDefaultModel = ph,
                        )
                    }
                }

                BotAllowedProjectsSection(
                    store = store,
                    restricted = projectsRestricted,
                    selectedProjectIds = selectedProjects,
                    onToggleUnrestricted = { unrestricted ->
                        if (unrestricted) {
                            projectsRestricted = false
                            selectedProjects = emptySet()
                        } else {
                            projectsRestricted = true
                        }
                    },
                    onToggleProject = { projId, checked ->
                        projectsRestricted = true
                        selectedProjects = if (checked) selectedProjects + projId else selectedProjects - projId
                    },
                )

                SectionHeader(store.t("agentsCreateLbl"))
                SectionCard {
                    OutlinedTextField(
                        value = instructions,
                        onValueChange = { instructions = it },
                        placeholder = { Text(store.t("agentsCreatePh")) },
                        minLines = 4,
                        maxLines = 12,
                        shape = PebbleDimens.rowShape,
                        colors = pebbleFieldColors(),
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(14.dp),
                    )
                }

                if (err.isNotEmpty()) {
                    SectionCard {
                        Box(modifier = Modifier.padding(14.dp)) {
                            StatusTextBanner(text = err, error = true)
                        }
                    }
                }

                Spacer(Modifier.height(16.dp))
            }
        }
    }
}
