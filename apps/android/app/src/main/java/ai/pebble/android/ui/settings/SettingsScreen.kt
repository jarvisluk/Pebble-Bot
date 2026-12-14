package ai.pebble.android.ui.settings

import androidx.annotation.DrawableRes
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.consumeWindowInsets
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.material3.TopAppBarDefaults
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.derivedStateOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.input.nestedscroll.nestedScroll
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import ai.pebble.android.ui.theme.pebbleTopAppBarColors
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.totalRoutineErrors
import ai.pebble.android.ui.nav.PebbleRouter
import ai.pebble.android.ui.theme.CardDivider
import ai.pebble.android.ui.theme.ConfirmAlertDialog
import ai.pebble.android.ui.theme.ConfirmItem
import ai.pebble.android.ui.theme.LoadingContent
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.SectionCard
import ai.pebble.android.ui.theme.SectionHeader
import ai.pebble.android.ui.theme.StatusTextBanner
import ai.pebble.android.ui.theme.TagPill
import kotlinx.coroutines.launch

enum class SettingsGroup(val titleKey: String, val tabs: List<SettingsTab>) {
    APP("settingsGroupApp", listOf(SettingsTab.GENERAL)),
    AGENT("settingsGroupAgent", listOf(SettingsTab.MODELS, SettingsTab.CONTEXT, SettingsTab.MEMORY)),
    WORKSPACE("settingsGroupWorkspace", listOf(SettingsTab.PROJECTS, SettingsTab.VAULT, SettingsTab.ROUTINES, SettingsTab.DESKTOP, SettingsTab.REMOTE)),
}

enum class ContextSubTab(val key: String) {
    POLICY("policy"),
    DIAGNOSTICS("diagnostics");

    companion object {
        fun fromKey(raw: String): ContextSubTab? = entries.firstOrNull { it.key == raw }
    }
}

enum class MemorySubTab(val key: String) {
    CONTENT("content"),
    ENGINE("engine");

    companion object {
        fun fromKey(raw: String): MemorySubTab? = entries.firstOrNull { it.key == raw }
    }
}

enum class VaultSubTab(val key: String) {
    CREDENTIALS("credentials"),
    BRIDGE("bridge");

    companion object {
        fun fromKey(raw: String): VaultSubTab? = entries.firstOrNull { it.key == raw }
    }
}

enum class SettingsTab(val titleKey: String, @DrawableRes val icon: Int) {
    GENERAL("tabGeneral", PebbleIcons.Settings),
    MODELS("tabModels", PebbleIcons.Memory),
    CONTEXT("tabContext", PebbleIcons.Tune),
    MEMORY("tabMemory", PebbleIcons.Psychology),
    ROUTINES("tabRoutines", PebbleIcons.Schedule),
    DESKTOP("tabDesktop", PebbleIcons.DesktopWindows),
    PROJECTS("tabProjects", PebbleIcons.FolderShared),
    VAULT("tabVault", PebbleIcons.VpnKey),
    REMOTE("tabRemote", PebbleIcons.Devices),
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun SettingsSidebar(
    store: PebbleStore,
    compact: Boolean,
    selectedTab: SettingsTab?,
    onSelectTab: (SettingsTab) -> Unit,
    onBack: () -> Unit,
) {
    val p = LocalPalette.current
    val baseColor = if (compact) p.page else p.card
    val scrollBehavior = TopAppBarDefaults.pinnedScrollBehavior()

    Column(
        modifier = Modifier
            .fillMaxSize()
            .background(baseColor)
            .nestedScroll(scrollBehavior.nestedScrollConnection),
    ) {
        TopAppBar(
            scrollBehavior = scrollBehavior,
            colors = pebbleTopAppBarColors(containerColor = baseColor),
            navigationIcon = {
                IconButton(onClick = onBack) {
                    Icon(painterResource(PebbleIcons.ArrowBack), contentDescription = store.t("backToChat"), tint = p.text)
                }
            },
            title = {
                Text(store.t("settings"), fontSize = PebbleFont.title, fontWeight = FontWeight.Bold)
            },
        )

        Column(
            modifier = Modifier
                .fillMaxSize()
                .verticalScroll(rememberScrollState())
                .navigationBarsPadding()
                .padding(horizontal = 12.dp, vertical = 8.dp),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            SettingsGroup.entries.forEach { group ->
                SectionHeader(store.t(group.titleKey))
                if (compact) {
                    SectionCard {
                        group.tabs.forEachIndexed { idx, tab ->
                            if (idx > 0) CardDivider()
                            Row(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .clip(PebbleDimens.rowShape)
                                    .clickable { onSelectTab(tab) }
                                    .padding(horizontal = 16.dp, vertical = 14.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(12.dp),
                            ) {
                                Icon(painterResource(tab.icon), contentDescription = null, tint = p.text2, modifier = Modifier.size(20.dp))
                                Text(
                                    text = store.t(tab.titleKey),
                                    color = p.text,
                                    fontSize = PebbleFont.body,
                                    fontWeight = FontWeight.Normal,
                                    modifier = Modifier.weight(1f),
                                )
                                if (tab == SettingsTab.ROUTINES && store.totalRoutineErrors > 0) {
                                    TagPill(text = "${store.totalRoutineErrors}", bg = p.pink, fg = p.pinkInk)
                                }
                                Icon(painterResource(PebbleIcons.ChevronRight), contentDescription = null, tint = p.mute, modifier = Modifier.size(18.dp))
                            }
                        }
                    }
                } else {
                    Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                        group.tabs.forEach { tab ->
                            val active = selectedTab == tab
                            Row(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .clip(PebbleDimens.rowShape)
                                    .background(if (active) p.sel else androidx.compose.ui.graphics.Color.Transparent)
                                    .clickable { onSelectTab(tab) }
                                    .padding(horizontal = 14.dp, vertical = 12.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(12.dp),
                            ) {
                                Icon(painterResource(tab.icon), contentDescription = null, tint = if (active) p.text else p.text2, modifier = Modifier.size(20.dp))
                                Text(
                                    text = store.t(tab.titleKey),
                                    color = if (active) p.text else p.text2,
                                    fontSize = PebbleFont.cardTitle,
                                    fontWeight = if (active) FontWeight.SemiBold else FontWeight.Medium,
                                    modifier = Modifier.weight(1f),
                                )
                                if (tab == SettingsTab.ROUTINES && store.totalRoutineErrors > 0) {
                                    TagPill(text = "${store.totalRoutineErrors}", bg = p.pink, fg = p.pinkInk)
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun SettingsDetailScreen(
    store: PebbleStore,
    router: PebbleRouter,
    tab: SettingsTab,
    compact: Boolean,
    onBack: () -> Unit,
    onOpenConnect: () -> Unit,
    onOpenCreateBot: () -> Unit,
    onOpenDesktop: (String, String?) -> Unit,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    val scrollState = rememberScrollState()

    var saving by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf("") }
    var saved by remember { mutableStateOf("") }
    var confirm by remember { mutableStateOf<ConfirmItem?>(null) }
    var saveErrorDialog by remember { mutableStateOf<String?>(null) }

    var showUnsavedAlert by remember { mutableStateOf(false) }
    var alertTargetTab by remember { mutableStateOf<SettingsTab?>(null) }
    var alertLeaveRequested by remember { mutableStateOf(false) }
    var alertToSidebarOnly by remember { mutableStateOf(false) }

    fun clearUnsavedPrompt() {
        showUnsavedAlert = false
        alertTargetTab = null
        alertLeaveRequested = false
        alertToSidebarOnly = false
        router.requestLeaveSettings = false
        router.pendingSettingsTab = null
        router.pendingBackToSidebar = false
    }

    suspend fun runSaveAction(): Boolean {
        saving = true
        router.settingsSaving = true
        return try {
            router.settingsSaveAction?.invoke() ?: true
        } finally {
            saving = false
            router.settingsSaving = false
        }
    }

    suspend fun showSaveError() {
        saveErrorDialog = error.trim().ifEmpty { store.t("saveFailed") }
        scrollState.animateScrollTo(0)
    }

    LaunchedEffect(tab) {
        error = ""
        saved = ""
        saveErrorDialog = null
        scrollState.scrollTo(0)
    }

    DisposableEffect(Unit) {
        onDispose { router.clearSettingsDirty() }
    }

    LaunchedEffect(router.requestLeaveSettings) {
        if (router.requestLeaveSettings) {
            val toSidebar = router.pendingBackToSidebar
            router.requestLeaveSettings = false
            router.pendingBackToSidebar = false
            if (saving) return@LaunchedEffect
            alertToSidebarOnly = toSidebar
            alertLeaveRequested = true
            alertTargetTab = null
            showUnsavedAlert = true
        }
    }

    LaunchedEffect(router.pendingSettingsTab) {
        val next = router.pendingSettingsTab ?: return@LaunchedEffect
        router.pendingSettingsTab = null
        if (saving) return@LaunchedEffect
        alertTargetTab = next
        alertLeaveRequested = false
        alertToSidebarOnly = false
        showUnsavedAlert = true
    }

    ConfirmAlertDialog(item = confirm, onDismiss = { confirm = null })

    saveErrorDialog?.let { errMsg ->
        AlertDialog(
            onDismissRequest = { saveErrorDialog = null },
            containerColor = p.card,
            title = { Text(store.t("saveFailed"), color = p.text, fontSize = PebbleFont.title, fontWeight = FontWeight.Bold) },
            text = { Text(errMsg, color = p.text2, fontSize = PebbleFont.body) },
            confirmButton = {
                TextButton(onClick = { saveErrorDialog = null }) {
                    Text(store.t("close"), color = p.accent, fontSize = PebbleFont.body, fontWeight = FontWeight.SemiBold)
                }
            },
        )
    }

    if (showUnsavedAlert) {
        AlertDialog(
            onDismissRequest = { clearUnsavedPrompt() },
            containerColor = p.card,
            title = { Text(store.t("unsavedTitle"), color = p.text, fontSize = PebbleFont.title, fontWeight = FontWeight.Bold) },
            text = { Text(store.t("unsavedDesc"), color = p.text2, fontSize = PebbleFont.body) },
            confirmButton = {
                val target = alertTargetTab
                val leaving = alertLeaveRequested
                val sidebarOnly = alertToSidebarOnly
                TextButton(
                    enabled = !saving,
                    onClick = {
                        if (saving) return@TextButton
                        clearUnsavedPrompt()
                        scope.launch {
                            val ok = runSaveAction()
                            if (!ok) {
                                showSaveError()
                                return@launch
                            }
                            if (target != null) {
                                router.settingsTab = target
                            } else if (leaving) {
                                if (sidebarOnly) {
                                    router.settingsDirty = false
                                    router.settingsTab = null
                                } else {
                                    router.leaveSettings()
                                }
                            }
                        }
                    },
                ) {
                    Text(
                        text = store.t(if (target != null) "saveAndSwitch" else "saveAndLeave"),
                        color = p.accent,
                        fontSize = PebbleFont.body,
                        fontWeight = FontWeight.SemiBold,
                    )
                }
            },
            dismissButton = {
                val target = alertTargetTab
                val leaving = alertLeaveRequested
                val sidebarOnly = alertToSidebarOnly
                Row {
                    TextButton(onClick = {
                        clearUnsavedPrompt()
                        router.settingsDiscardAction?.invoke()
                        router.settingsDirty = false
                        if (target != null) {
                            router.settingsTab = target
                        } else if (leaving) {
                            if (sidebarOnly) {
                                router.settingsTab = null
                            } else {
                                router.leaveSettings()
                            }
                        }
                    }) {
                        Text(store.t("discardChanges"), color = p.danger, fontSize = PebbleFont.body)
                    }
                    TextButton(onClick = { clearUnsavedPrompt() }) {
                        Text(store.t("cancel"), color = p.text2, fontSize = PebbleFont.body)
                    }
                }
            },
        )
    }

    val detailScrollBehavior = TopAppBarDefaults.pinnedScrollBehavior()
    val detailScrolled by remember(scrollState) { derivedStateOf { scrollState.value > 0 } }
    LaunchedEffect(tab, detailScrolled) {
        if (!detailScrolled) {
            detailScrollBehavior.state.contentOffset = 0f
        }
    }

    Scaffold(
        modifier = Modifier.nestedScroll(detailScrollBehavior.nestedScrollConnection),
        containerColor = p.page,
        topBar = {
            TopAppBar(
                scrollBehavior = detailScrollBehavior,
                colors = pebbleTopAppBarColors(containerColor = p.page, scrolledContainerColor = p.card),
                navigationIcon = {
                    if (compact) {
                        IconButton(onClick = onBack, enabled = !saving) {
                            Icon(painterResource(PebbleIcons.ArrowBack), contentDescription = store.t("back"), tint = p.text)
                        }
                    }
                },
                title = {
                    Text(store.t(tab.titleKey), fontSize = PebbleFont.title, fontWeight = FontWeight.Bold)
                },
                actions = {
                    if ((tab == SettingsTab.MODELS || (tab == SettingsTab.CONTEXT && (router.contextSubTab == ContextSubTab.POLICY || router.settingsDirty))) && store.isConnected) {
                        TextButton(
                            onClick = {
                                if (saving) return@TextButton
                                scope.launch {
                                    val ok = runSaveAction()
                                    if (!ok) showSaveError()
                                }
                            },
                            enabled = router.settingsDirty && !saving,
                        ) {
                            LoadingContent(loading = saving, color = p.accent) {
                                Text(
                                    text = store.t("save"),
                                    color = if (router.settingsDirty) p.accent else p.mute,
                                    fontSize = PebbleFont.body,
                                    fontWeight = FontWeight.SemiBold,
                                )
                            }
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
                    .widthIn(max = 680.dp)
                    .fillMaxWidth()
                    .verticalScroll(scrollState)
                    .padding(horizontal = 16.dp, vertical = 8.dp),
                verticalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                if (error.isNotEmpty()) {
                    Box(modifier = Modifier.padding(horizontal = 14.dp, vertical = 4.dp)) { StatusTextBanner(error, error = true) }
                }
                if (saved.isNotEmpty()) {
                    Box(modifier = Modifier.padding(horizontal = 14.dp, vertical = 4.dp)) { StatusTextBanner(saved, error = false) }
                }

                key(tab) {
                    when (tab) {
                        SettingsTab.GENERAL -> GeneralSettingsTab(store = store)
                        SettingsTab.MODELS -> ModelsSettingsTab(
                            store = store,
                            router = router,
                            onOpenCreateBot = onOpenCreateBot,
                            onError = { error = it },
                            onSaved = { saved = it },
                        )
                        SettingsTab.CONTEXT -> ContextSettingsTab(
                            store = store,
                            router = router,
                            saving = saving,
                            onSavingChange = { saving = it },
                            onError = { error = it },
                            onSaved = { saved = it },
                            onConfirm = { confirm = it },
                        )
                        SettingsTab.MEMORY -> MemorySettingsTab(
                            store = store,
                            router = router,
                            onError = { error = it },
                            onSaved = { saved = it },
                            onConfirm = { confirm = it },
                        )
                        SettingsTab.ROUTINES -> RoutinesSettingsTab(
                            store = store,
                            router = router,
                            onError = { error = it },
                            onSaved = { saved = it },
                            onConfirm = { confirm = it },
                        )
                        SettingsTab.DESKTOP -> DesktopSettingsTab(
                            store = store,
                            router = router,
                            onOpenDesktop = { onOpenDesktop(it, null) },
                            onError = { error = it },
                            onSaved = { saved = it },
                        )
                        SettingsTab.PROJECTS -> ProjectsSettingsTab(
                            store = store,
                            onError = { error = it },
                            onSaved = { saved = it },
                        )
                        SettingsTab.VAULT -> VaultSettingsTab(
                            store = store,
                            router = router,
                            onError = { error = it },
                            onSaved = { saved = it },
                            onConfirm = { confirm = it },
                        )
                        SettingsTab.REMOTE -> NetworkSettingsTab(
                            store = store,
                            onOpenConnect = onOpenConnect,
                            onOpenDesktop = onOpenDesktop,
                            onOpenBrowser = { svc ->
                                val bid = router.selectedBotId ?: store.bots.firstOrNull()?.id
                                router.openStage(
                                    botId = bid,
                                    tab = ai.pebble.android.ui.desktop.StageStateOps.browserTab(
                                        target = svc.target,
                                        port = svc.port,
                                        deviceName = svc.deviceName,
                                        title = svc.title,
                                        path = "/",
                                        botId = bid,
                                        defaultTitle = store.t("stageBrowserTab"),
                                    ),
                                    replaceNew = false,
                                )
                            },
                            onError = { error = it },
                            onSaved = { saved = it },
                            onConfirm = { confirm = it },
                        )
                    }
                }

                Spacer(Modifier.height(16.dp))
            }
        }
    }
}
